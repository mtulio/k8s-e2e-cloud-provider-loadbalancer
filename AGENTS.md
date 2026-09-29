# AGENTS.md

Contract for AI agents and human contributors working in this repository.
Read this before changing anything. If a change would violate an invariant in
[Invariants](#invariants), stop and say so rather than working around it.

## The one question this repo answers

> Does a cloud load balancer honour backend readiness in both directions, and how
> long does health-state propagation take?

Concretely, on AWS today: an NLB routes new TCP connections to a kube-apiserver
target whose port is open but whose `/readyz` has not yet returned 200, while
healthy targets exist (`OCPBUGS-86789`). The reverse direction — the LB keeps
routing to a backend after it goes unready — was characterised in a 2021–2022
shutdown-propagation study and is scenario family 5.2 here.

This is a **measurement lab**, not a conformance suite. Its output is evidence:
a timeline, a report, a verdict, and an aggregated table. A change that makes a
spec pass more often but measures less is a regression.

## Repo map

```text
cmd/lb-health-agent/     workload binary: serve | client | aggregator | ctl
cmd/lb-e2e-tests-ext/    openshift-tests-extension entry point
pkg/provider/            the cloud seam; pkg/provider/aws is the only implementation
pkg/lbtest/              provider-agnostic engine: workload, timeline, report, verdict
pkg/clientutil/          kube/openshift clients, topology, region, framework init
test/e2e/                the Ginkgo specs (one file per scenario family)
hack/aggregate-results.py  summarises a directory of run reports
hack/sanitize-scan.sh      the pre-share scan (see Safety)
docs/timing-model.md     the t0–t10 model — canonical, read this one
docs/implementation-plans/ versioned plans of record; lineage continues from v20
```

`docs/architecture.md`, `docs/test-cases.md` and `docs/provider-interface.md`
are **not written yet** (v28 Phase 5). Some agent and skill definitions already
point at them; until they land, fall back to `docs/timing-model.md`, this file,
and the code.

**Dependency direction, enforced by review:**
`test/e2e → {pkg/lbtest, pkg/provider/…}` and `pkg/provider/aws → pkg/lbtest`.
`pkg/lbtest` imports no cloud SDK, ever. That is what makes a second provider
possible.

## Commands

```bash
make build            # both binaries
make unit             # plain Go unit tests            (offline)
make dry-run          # build the spec tree, run nothing (offline)
make spec-names       # the spec names, sorted          (offline)
make lint             # go vet + gofmt -l
make image image-push # publish the workload agent

export KUBECONFIG=… LB_HEALTH_AGENT_IMAGE=quay.io/<user>/lb-health-agent:latest
make test                                    # the live suite (billable!)
make test LABEL_FILTER='scenario:5.5-sdk-multi-kas-tls-ctl'

python3 hack/aggregate-results.py results --prefix nlb-case14-plan28 [--full|--markdown]
./hack/sanitize-scan.sh                      # before anything leaves the machine
```

Spec discovery is offline by design — no kubeconfig, no cluster, no network.
Spec names are the contract between the run commands, the docs and the
aggregator, so checking them must stay free. See
[the v28 plan](docs/implementation-plans/v28-extract-standalone-provider-agnostic.md).

## Invariants

Breaking one of these silently invalidates evidence. That is worse than a
failing build, because nobody notices.

1. **The t0–t10 timing model is canonical.** `TransitionTimeline` in
   [pkg/lbtest/timeline.go](pkg/lbtest/timeline.go), described in
   `docs/timing-model.md`. The report, both verdict builders and
   `hack/aggregate-results.py` all speak in these t-values. Adding a milestone
   means updating all four.

2. **`Pre_readyz_reqs` is the primary signal** — requests the LB routed to a
   backend between its port reopening (t7.3) and its readiness endpoint
   returning 200 (t8).

3. **The overlap rule.** *A run only proves something if the backend's TCP
   recovery overlaps the LB's health-propagation window.* With no overlap,
   `Pre_readyz_reqs=0` is `INCONCLUSIVE`, **not** a pass. v25 measured
   `T_route_stop` between 1m21s and 1m53s against a fixed ~1m53s TCP reopen —
   the same configuration both reproduces and does not reproduce, depending on
   where the two windows land.

4. **In-place `ctl` restart, not pod delete.** SIGUSR1 → readyz-false, SIGUSR2 →
   exit → kubelet restart, ~1–2s. Pod delete leaves the port closed for 2–3
   minutes, which *hides the bug*: 0 versus 204 pre-readyz requests on the same
   cluster (v23/v24). **The single most important methodological finding in this
   repo.** A scenario that switches to pod delete is measuring something else.

5. **Never cross-compare across cross-zone or tuning-profile settings.** v26:
   case 11 (cross-zone off) and case 12 (on) are not comparable. The SDK-created
   LB must enable cross-zone to match a real control-plane LB.

6. **Result-file naming:** `nlb-case{N}-plan{V}[.P]-{DRAIN}_{REG}_v{REV}.txt`,
   parsed by `FILENAME_META_RE` in `hack/aggregate-results.py`. Changing it
   silently breaks aggregation — the files still parse, they just land in the
   wrong bucket.

7. **Spec names are an interface.** `make spec-names` before and after a
   refactor must be identical unless the change is *about* renaming. The run
   commands in `docs/test-cases.md` and the OTE `run-test` filters both depend
   on them.

## Workflow

1. **Record the decision first.** Write `docs/implementation-plans/vNN-<slug>.md`
   using the established template (status → problem → design → what it
   invalidates → implementation → run → extract → pass criteria → lineage) and
   add its row to the lineage index. Use the `lb-plan` skill. A sweep whose
   rationale was never written down cannot be interpreted six months later.
2. **Implement** the scenario or provider change (`lb-scenario` skill).
3. **Build and publish the agent image** if the workload changed.
4. **Run the sweep** (`lb-run-sweep` skill), teeing into `results/`.
5. **Aggregate and interpret** (`lb-analyze` skill).
6. **Gate G4 — mandatory.** Before any result is shared or written into a plan,
   `kube-test-engineer` and `cloud-provider-engineer` review the report and the
   aggregated table and state whether the run demonstrates the behaviour or is
   `INCONCLUSIVE`. See [Quality gates](#quality-gates).
7. **Sanitize** (`lb-sanitize` skill) before anything leaves the machine.

## Quality gates

Two read-only reviewer agents in `.claude/agents/`. They produce findings with
`BLOCKING` / `ADVISORY` severity; **no phase advances with an unresolved
`BLOCKING` finding**. They review, they do not edit — fixes go back to
`scenario-author` / `provider-author`.

| Gate | After | Reviewer |
|---|---|---|
| G1 | provider-interface extraction | `cloud-provider-engineer` |
| G2 | scenario revival / any new scenario | `kube-test-engineer` |
| G3 | documentation claims | both |
| G4 | **every live sweep**, on the real report | both |

G4 is the one that matters long-term: it is the difference between "the suite
passed" and "the run demonstrated something".

## Safety

- **Every scenario creates real, billable cloud resources** — a load balancer, a
  backend pool, and a firewall rule. `DeferCleanup` is mandatory and must delete
  all three, using a cleanup context rather than the (possibly cancelled) spec
  context. An aborted sweep can leak; check the account afterwards.
- Some specs observe for 600s. A matrix multiplies that. Estimate wall-clock and
  cost before launching a sweep, and say the number out loud.
- **Never commit `results/`.** It is gitignored; keep it that way.
- Run `./hack/sanitize-scan.sh` before sharing a diff, a log bundle or a report.
  Do not put account IDs, ARNs with account fields, instance/VPC/subnet/SG IDs,
  LB DNS names, concrete cluster names, internal tracker keys or personal
  attribution into this repo. Measured numbers, timings, request counts and
  public API attribute names are fine — those are our own observations against
  documented APIs.
- `OCPBUGS-86789` is public and stays.

# Plan v28: Extract into a standalone, provider-agnostic project

**Status:** In progress
**Depends on:** v19 (SDK-managed LB), v23/v24 (in-place `ctl` restart), v25 (drain
sweep), v26 (cross-zone), v27 (tuning matrix)
**Supersedes:** nothing — this is a move, not a change in method

## Problem

The whole health-transition investigation lives on a branch of an unrelated project's
test-extension module. Three things are wrong with that:

1. **Wrong home.** This is a load-balancer behaviour lab, not operator testing. It was
   grafted onto that module only because the module already had a working
   `k8s.io/kubernetes/test/e2e/framework` setup.
2. **Stranded.** The branch will never merge, so the work is one `git gc` away from
   being unreproducible, and nobody can re-test the behaviour later without resurrecting
   a branch of someone else's repo.
3. **Falsely provider-specific.** The question — *does the load balancer honour backend
   readiness in both directions, and how long does propagation take?* — applies to every
   provider that fronts Services or the API server with an external LB. The scenarios,
   the timing model, the report and the verdict logic are already provider-neutral; only
   LB lifecycle, health observation, firewall ingress and attribute tuning are not.

There is a fourth, subtler problem. The pass criteria are ambiguous today. The scenario
body carries a comment asking, in effect, *"do we really need to fail here when
non-zero? The goal is to collect data, not to fail at this time."* That is a reasonable
stance for an investigation and a bad one for a suite meant to outlive it. Moving the
code is the moment to settle it.

## Design

A new repository, `k8s-e2e-cloud-provider-loadbalancer` (module
`github.com/mtulio/k8s-e2e-cloud-provider-loadbalancer`), with fresh history.

**Named for the measurement, not the cloud.** AWS is the only implementation in this
move, but it sits behind interfaces from day one so the second provider validates the
seam rather than forcing a rewrite.

**Runnable two ways from the same specs:** plain Ginkgo (`go test ./test/e2e`) for local
work, and openshift-tests-extension for CI. The `k8s.io/kubernetes/test/e2e/framework`
dependency stays — it is what both entry points share, and it works fine outside the
OpenShift test harness given the right init.

### The provider seam

Derived from what the scenarios actually call today, not designed up front. In
particular, `HealthObserver` is *discovered*: two near-identical implementations
(target-group polling and Classic-LB polling) already exist, which is the evidence that
the shape is right.

```go
type Provider interface {
    Name() string
    DiscoverInfra(ctx context.Context, cs clientset.Interface) (Infra, error)
    EnsureBackendIngress(ctx context.Context, infra Infra, port int32) (func(context.Context), error)
    CreateLoadBalancer(ctx context.Context, infra Infra, spec LBSpec) (LoadBalancer, error)
}

type LoadBalancer interface {
    Endpoint() string
    Observer(interval time.Duration) HealthObserver
    DescribeForReport(ctx context.Context) []ConfigSection
    ApplyTuning(ctx context.Context, p TuningProfile) error
    Delete(ctx context.Context)
}

type HealthObserver interface {
    Start(ctx context.Context); Stop()
    PollOnce(ctx context.Context) (TargetSnapshot, error)
    WaitForAllHealthy(ctx context.Context, minHealthy int, timeout time.Duration) error
    Events() []HealthEvent
    Snapshots() []TargetSnapshot
}
```

`LBSpec` carries the health-check spec, the cross-zone flag (v26) and a `TuningProfile`.
`TuningProfile` expresses the v27 matrix in neutral terms — drain timeout, terminate on
drain, unhealthy drain interval, terminate on unhealthy, preserve client IP, plus a
provider-specific escape hatch — and the AWS implementation maps those onto the concrete
target-group attribute names.

Provider selection: `LB_E2E_PROVIDER`, defaulting to detection from the Node
`providerID`. Scenarios that need an AWS-only capability carry `Label("provider:aws")`
and skip with a clear message elsewhere.

### Sequencing: two commits, in this order

1. **Lift and shift.** Copies with import rewrites and a file split, no behaviour change.
2. **Interface extraction.** Move the AWS bodies behind the seam.

Mixing them would make any breakage impossible to attribute. The acceptance test for the
second commit is that `ginkgo --dry-run` emits *the same spec names* as after the first.

## What this invalidates

Nothing measured. This is a port; the timing model, the verdict arithmetic and the
tuning profiles are carried over unchanged in the first commit.

Two things do change for anyone re-running old commands:

- **The spec name prefix** becomes `[cloud-provider-lb-e2e] health-transition`. The old
  prefix claimed the specs belonged to a cloud-provider conformance suite they were
  never part of. Every `run-test` / `-ginkgo.focus` string from v20–v27 has to be
  rewritten.
- **The workload image env var** becomes `LB_HEALTH_AGENT_IMAGE` (the old name is
  accepted as a fallback), and the in-image binary path changes.

If the verdict work below lands in this cycle, reports gain a third outcome state, so
old reports and new reports differ in format — the aggregator must handle both.

## Implementation

### Phase 0 — scaffold
- [x] `git init`, module path, Apache-2.0 LICENSE, `.gitignore` (`results/` never
      committed).
- [x] `go.mod` seeded from the origin module; drop the unused upstream cloud-provider
      suite import; no `vendor/` (104 MB is not worth carrying — `make vendor` exists for
      anyone who needs a hermetic build).
- [x] `Makefile`, `README.md`.
- [x] This plan and the lineage index, so the repo is never without a plan of record.

### Phase 1 — lift and shift (commit 1)
- [x] Workload binary → `cmd/lb-health-agent/` (rename binary path, env var, and the
      Dockerfile builder image).
- [x] HTTP client + record types → `pkg/lbtest/`; observers → `pkg/provider/aws/`.
- [x] SDK LB lifecycle + AWS client helpers → `pkg/provider/aws/{nlb,client}.go`.
- [x] TLS cert helper and `ctl` exec → `pkg/lbtest/{tls,restart}.go`.
- [x] Cluster/region/topology helpers → `pkg/clientutil/` (leave the cloud-config,
      dual-stack and hosted-control-plane helpers behind — unused here).
- [x] `aggregate-results.py` → `hack/`.
- [x] Split the 4,945-line scenario file by concern: spec roots and the two live
      Contexts into `test/e2e/`, workload deployment into `pkg/lbtest/workload.go`,
      timeline/report/verdict into their own files. Keep function bodies
      byte-identical where possible so the diff is reviewable.
- [x] Rename the spec prefix; update run commands in the docs and skills in the same
      commit.
- [x] Drop the superseded standalone health-server command.

Two deviations from a pure lift-and-shift were forced by the package split, both
behaviour-preserving:

- `BuildReport` no longer calls the AWS describe helper itself. The engine may not
  import a cloud SDK, so the caller populates the configuration snapshot and hands it
  over. Phase 2 turns that into `LoadBalancer.DescribeForReport()`.
- `WaitForLBDeletion` moved to `pkg/provider/aws` rather than the engine — it is a
  cloud API call, not a measurement.

Two Phase 4 items were pulled forward, because the Phase 1 acceptance check
(`ginkgo --dry-run`) needs a test entry point to run at all: `test/e2e/suite_test.go`
and `cmd/lb-e2e-tests-ext/`. See Phase 4.

Result: `go build`, `go vet` and `gofmt -l` clean; **38 specs** (11 drain-sweep +
27 tuning-matrix) discovered identically by both entry points. Spec names are unchanged
from the origin apart from the new prefix; the list is captured for the Phase 2 diff via
`make spec-names`.

### Phase 2 — interface extraction (commit 2)
- [ ] `pkg/provider` as above; AWS bodies moved behind it.
- [ ] `TuningProfile` replaces the AWS-shaped patch struct; attribute names live only in
      `pkg/provider/aws/tuning.go`.
- [ ] Report configuration sections become provider-supplied, so no cloud SDK type
      reaches the report path.
- [ ] **Gate G1** — `cloud-provider-engineer` reviews for lost provider fidelity.

### Phase 3 — revive the historical scenarios
Roughly nine scenario families are commented out in the origin file. Bring them back as
real, labelled specs, one file per family.

Expect two classes of compile break, both from later plans changing signatures under
dormant callers: the LB-creation and tuning helpers now take a tuning argument, and the
client deployment and timeline helpers grew options. Fix by giving each revived scenario
an explicit `TuningProfile` matching what that variant documented, rather than
re-introducing overloads.

Label everything (`scenario:…`, `restart:…`, `lb:…`, `provider:…`, `legacy`) so the
default run stays the live pair and the revived set is opt-in.
- [ ] **Gate G2** — `kube-test-engineer` reviews verdict semantics, cleanup, flakiness
      and spec hygiene across the revived set.

### Phase 4 — two entry points
Pulled forward into Phase 1 (the dry-run acceptance check needs them), except the
Makefile additions that only matter once the legacy set exists.
- [x] `cmd/lb-e2e-tests-ext/` — extension name `cloud-provider-lb`, suites
      `lb/health/{primary,legacy}`.
- [x] `test/e2e/suite_test.go` — `TestMain` + `RunSpecs`, sharing the framework init via
      `pkg/clientutil/frameworkinit.go`.
- [x] Makefile targets: `build`, `image`, `test`, `unit`, `dry-run`, `spec-names`,
      `lint`, `aggregate`.
- [x] **Spec discovery is offline.** `-ginkgo.dry-run` and the extension's `list`/`info`
      need no kubeconfig, no cluster and no network.

  Worth recording, because the first implementation got this wrong and required a
  readable kubeconfig for `make dry-run`. It does not:
  `framework.AfterReadingAllFlags` already tolerates an empty `KubeConfig` and falls
  back to a default host, so the only real blocker was our own region lookup — which
  calls the cluster's Infrastructure object with a 60s timeout. `InitFrameworkOffline`
  skips it. Both entry points branch on `clientutil.SpecDiscoveryOnly(os.Args)`, which
  is unit-tested (`-ginkgo.dry-run=false` must *not* count as discovery).

  This matters beyond convenience: spec names are the contract between the run
  commands, the docs and the aggregator, and the Phase 2 acceptance check is a diff of
  that list. A check that needs cluster credentials is a check that gets skipped.
  Measured: `lb-e2e-tests-ext list -o names` with `KUBECONFIG` unset returns 38 specs
  in 0.03s.

### Phase 5 — documentation
- [x] `docs/timing-model.md` — one canonical copy of the model, the metric formulas, the
      overlap rule and the three-state outcome. Pulled forward with Phase 7: five skill
      and agent definitions tell their reader to consult it first, so the scaffold does
      not function without it. It also records the known verdict gap
      (`BuildVerdict55` prints `[OK]` for both the genuine-pass and the no-overlap case)
      as a standing `BLOCKING` finding, rather than leaving it implicit in the code.
- [ ] `docs/architecture.md`, `docs/test-cases.md`, and `docs/provider-interface.md`
      with a "how to add a provider" checklist. The latter two depend on Phase 2 and
      Phase 3 output; `AGENTS.md` notes they are pending so the references are not
      silently dangling.
- [ ] **Gate G3** — both reviewers check that no documented claim outruns the code or
      the data.

### Phase 6 — sanitization (blocking, before the first commit)
Not ported: the raw run logs, the earlier study archive, and the pre-v20 plan documents.
Over every ported file, remove account identifiers, resource ARNs and IDs, load-balancer
DNS names, concrete cluster names, personal addresses and individual attribution;
describe the provider's internal LB architecture by behaviour rather than by its internal
name; replace non-public tracker keys with a description. Measured numbers, timings and
public API attribute names stay — those are our own observations against documented APIs.
The public bug reference is kept, since it is why the repo exists.

`hack/sanitize-scan.sh` is the gate. It carries the patterns and the reasoning for
each one (including why a bare `arn:aws:<service>` prefix in code is fine and why
`go.sum` is excluded), so the patterns live in exactly one place and the script is the
only file allowed to name them.

```
hack/sanitize-scan.sh          # whole repo
hack/sanitize-scan.sh results  # or one directory, before sharing a log bundle
```

- [x] The scan returns clean before the first commit. Re-run before every commit and
      before anything leaves the machine; this is what the `lb-sanitize` skill wraps.

### Phase 7 — AI-SDLC scaffold

**Moved ahead of Phase 2.** As originally ordered this phase came last, but Gate G1
fires after Phase 2 and G2 after Phase 3 — both needing reviewer agents that Phase 7
had not yet created. The gates were unrunnable in plan order. Building the scaffold
first makes them real; doing it afterwards would have meant reviewing the seam
retroactively, which is how a gate becomes a formality.

- [x] `AGENTS.md`: the question the repo answers, the repo map, the commands, the seam,
      the invariants (timing model, primary signal, overlap rule, restart method,
      filename convention, never cross-compare across cross-zone or tuning settings,
      spec names as an interface), the workflow, and the safety rules (cleanup is
      mandatory; `results/` is never committed; sanitize before sharing).
- [x] `.skills/`: `lb-plan`, `lb-scenario`, `lb-run-sweep`, `lb-analyze`, `lb-sanitize`,
      reachable from `.claude/skills` via symlink.
- [x] `.claude/agents/`: two read-only reviewers (`kube-test-engineer`,
      `cloud-provider-engineer`) and four workers (`scenario-author`, `provider-author`,
      `results-analyst`, `evidence-sanitizer`).
- [x] `.claude/settings.json`: allow the offline checks and read-only cloud
      introspection; **ask** for anything that spends money or leaves the machine
      (`make test`, image push, `run-test`, commit, push); **deny** mutating cloud calls
      and `git add results`.

The reviewer definitions are written against the real code, not the plan's prose — the
verdict gap below is cited at its actual location so the first G1/G2 run has somewhere
concrete to start.

## Quality gates

Two read-only reviewer agents, both Go-literate, both emitting `BLOCKING` / `ADVISORY`
findings. No phase advances with an unresolved `BLOCKING` finding. They review; they do
not edit.

| Gate | After | Reviewer |
|---|---|---|
| G1 | Phase 2 | `cloud-provider-engineer` — did the seam lose provider fidelity? |
| G2 | Phase 3 | `kube-test-engineer` — verdict semantics, cleanup, flakiness, spec hygiene |
| G3 | Phase 5 | both — are the documented claims supported? |
| G4 | live run | both, on the real report and the aggregated table |

G4 is the one that matters long-term: after every future sweep, both reviewers read the
report and the aggregated table and state whether the runs support the conclusion being
drawn, or whether the run was inconclusive. `AGENTS.md` makes that mandatory before any
result is shared or written into a plan here.

The first expected `BLOCKING` finding is already known: the verdict is two-state today
(`PASS` / `BUG`), but v25 showed a third case exists — no overlap between the routing
window and TCP recovery — which currently reports as a pass. It should report
`INCONCLUSIVE`.

## Run

Nothing new to run for the migration itself beyond the verification below. The first
real sweep in the new repo uses case number 14 and plan version 28:

```bash
export KUBECONFIG=… LB_HEALTH_AGENT_IMAGE=quay.io/<user>/lb-health-agent:latest
go test ./test/e2e -timeout 60m -ginkgo.focus='drain 30s' \
  | tee results/nlb-case14-plan28-30s_<region>_v1.txt
./bin/lb-e2e-tests-ext run-test "…and drain 30s…" \
  | tee -a results/nlb-case14-plan28-30s_<region>_v1.txt
python3 hack/aggregate-results.py results --prefix nlb-case14-plan28
```

## Verification

1. `go build ./... && go vet ./... && gofmt -l .` clean.
2. `make dry-run` lists the live drain-sweep specs, the tuning-matrix specs and every
   revived legacy spec, with the expected names and labels. Run it after Phase 1 and
   again after Phase 2 and diff the spec-name lists — they must be identical.
3. No cloud SDK import reaches `test/` or `pkg/lbtest/`.
4. `make ext && ./bin/lb-e2e-tests-ext list` discovers the same specs; `info` shows both
   suites.
5. Image builds and pushes.
6. A live run through **both** entry points produces a report with the expected drain
   setting, a ~1–2s container restart, and a verdict line. Confirm afterwards that the
   load balancer, its backend pool and the firewall rule are gone.
7. The aggregator parses the new report format.
8. **Gate G4** — both reviewers state in writing whether the run demonstrates the
   behaviour, and whether the suite is sound enough to trust. Their findings are the
   acceptance record for this plan.
9. The sanitization scan returns nothing.

## Pass criteria

- Both entry points run the same specs against a real cluster and produce a report.
- The provider seam holds: no cloud SDK types in the engine or the specs.
- Every historical scenario is a real, labelled, dry-runnable spec again.
- The repo carries its own plan lineage, invariants and review mechanism, so the
  investigation can be resumed later without the original branch.
- No account-identifying or non-public material in the history.

## Plan lineage

| Version | Topic |
|---|---|
| v25 | 30s short drain; drain sweep; draining state does not protect |
| v26 | Cross-zone enabled — earlier results not comparable |
| v27 | Target-group tuning matrix × drain sweep; no profile closes the gap |
| **v28** | **Extract into a standalone, provider-agnostic project** |

# k8s-e2e-cloud-provider-loadbalancer

End-to-end tests that measure **how a cloud load balancer propagates backend health
state**, in both directions:

- **Unready → still routed.** How long does the LB keep sending new connections to a
  backend after it stops passing its health check?
- **Not-yet-ready → already routed.** Does the LB send new connections to a backend whose
  port is open but whose readiness endpoint has not yet returned 200?

The second direction is the behaviour tracked in
[OCPBUGS-86789](https://issues.redhat.com/browse/OCPBUGS-86789): on AWS, a Network Load
Balancer routes new TCP connections to a kube-apiserver target that is listening but not
yet ready, while healthy targets exist. The first direction was characterised in an
earlier (2021–2022) shutdown-propagation study.

Neither question is AWS-specific. Any provider that puts an external load balancer in
front of `type: LoadBalancer` Services or the API server has the same class of
behaviour, so the suite is built around the measurement and keeps the cloud behind an
interface (`pkg/provider`). AWS is the only implementation today.

## Status

Early: the code is being extracted from a research branch into this repo. See
[docs/implementation-plans/](docs/implementation-plans/) for the plan of record and the
decision lineage that produced the current design.

## How it runs

The suite runs two ways from the same specs:

| Entry point | Command | Use |
|---|---|---|
| Plain Ginkgo | `make test` | Local development against any cluster |
| [openshift-tests-extension](https://github.com/openshift-eng/openshift-tests-extension) | `make ext && ./bin/lb-e2e-tests-ext run-suite lb/health/primary` | CI / OpenShift test harness |

A scenario deploys a small workload — a health-serving DaemonSet on the backend nodes, an
in-cluster client fleet, and an aggregator — provisions a load balancer *outside* the
cloud-controller-manager so the test controls the health-check configuration exactly,
drives a backend through a ready → unready → ready transition, and reconstructs a
timeline (`t0`–`t10`) from per-request records and LB health-state polls.

The primary signal is `Pre_readyz_reqs`: requests the load balancer routed to a backend
between the moment its port reopened and the moment its readiness endpoint returned 200.

**A run only proves something if the backend's TCP recovery overlaps the LB's health
propagation window.** With no overlap, `Pre_readyz_reqs=0` is `INCONCLUSIVE`, not a pass.
See `docs/timing-model.md`.

## Requirements

- A running Kubernetes/OpenShift cluster on a supported provider, with admin credentials.
- Cloud credentials in the ambient environment (the suite creates real load balancers).
- A published image of the workload agent (`make image image-push`).

```bash
export KUBECONFIG=/path/to/kubeconfig
export LB_HEALTH_AGENT_IMAGE=quay.io/<user>/lb-health-agent:latest
make test
```

> **Cost and cleanup:** every scenario creates real, billable cloud resources (a load
> balancer, a backend pool, and a firewall rule). Cleanup is registered up front, but an
> aborted run can leak — check your account after interrupting a sweep.

### Without a cluster

`make dry-run` builds the whole spec tree and runs nothing — the cheap check that a new
or revived scenario still produces a valid spec. `make spec-names` prints the spec names
as the run commands, the docs and the aggregator see them; diff two of those across a
refactor to prove a change only moved code.

Neither needs a cluster, a kubeconfig or a network. Spec names are plain strings
assembled when Ginkgo builds the tree, so enumerating them is an offline operation:

```bash
unset KUBECONFIG
make dry-run
make spec-names | wc -l
./bin/lb-e2e-tests-ext list -o names     # the OTE path, also offline
```

Both entry points detect a discovery-only invocation (`-ginkgo.dry-run`, or the
extension's `list` / `info`) and initialise the e2e framework without a kubeconfig.
Anything that actually touches a cluster then fails, which is the point. `make test` is
the target that requires `KUBECONFIG`, and it says so when it is missing.

`make unit` runs the (few) plain Go unit tests, also offline.

## Layout

```text
cmd/lb-health-agent/     workload binary: serve | client | aggregator | ctl
cmd/lb-e2e-tests-ext/    openshift-tests-extension entry point
pkg/provider/            the cloud seam; pkg/provider/aws is the only implementation
pkg/lbtest/              provider-agnostic engine: workload, timeline, report, verdict
pkg/clientutil/          kube/openshift clients, topology, region
test/e2e/                the Ginkgo specs
hack/aggregate-results.py  summarises a directory of run reports
docs/                    architecture, timing model, test cases, provider interface
docs/implementation-plans/ versioned plans of record (lineage continues from v20)
```

## Contributing with AI assistance

This repo is set up for AI-assisted development: [AGENTS.md](AGENTS.md) states the
invariants an agent must not break, `.skills/` holds the task workflows, and
`.claude/agents/` defines the reviewer agents that gate changes and result
interpretation. Read AGENTS.md before making changes by hand too — the invariants are
about the validity of the measurement, not about style.

## License

Apache-2.0. See [LICENSE](LICENSE).

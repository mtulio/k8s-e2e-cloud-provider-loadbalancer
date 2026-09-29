---
name: lb-run-sweep
description: Build, publish and run a matrix of live measurement runs against a real cluster, saving results under the naming convention the aggregator parses. Use when executing a plan's Run section.
---

# Run a sweep

> **This creates real, billable cloud resources** — a load balancer, a backend
> pool and a firewall rule per spec, some observing for 600s. Estimate the
> wall-clock and the cost, state the number, and get the user's go-ahead before
> launching. An aborted sweep can leak.

## 1. Prepare

```bash
make lint && make unit && make dry-run     # never sweep on a red tree
make image image-push                      # only if the workload agent changed

export KUBECONFIG=/path/to/kubeconfig
export LB_HEALTH_AGENT_IMAGE=quay.io/<user>/lb-health-agent:latest
mkdir -p results                           # gitignored; keep it that way
```

Confirm the plan of record exists and says what this sweep is for
(`lb-plan` skill). If it does not, stop and write it first.

## 2. Name the results correctly

```text
nlb-case{N}-plan{V}[.P]-{DRAIN}_{REG}_v{REV}.txt
```

`N` case number, `V` plan version, `.P` optional profile variant, `DRAIN` the
observation window with its unit (`30s`), `REG` a short region tag, `REV`
revision. Parsed by `FILENAME_META_RE` in `hack/aggregate-results.py`.

**A misnamed file still parses — it just lands in the wrong bucket, or vanishes
from the table.** This is the most dangerous quiet failure in the workflow
(invariant 6). Check the names before aggregating.

## 3. Run

One variant at a time, teed to a file:

```bash
make test LABEL_FILTER='scenario:5.5-sdk-multi-kas-tls-ctl' \
  GINKGO_FLAGS="-ginkgo.focus='drain 30s'" \
  2>&1 | tee results/nlb-case14-plan28-30s_use1_v1.txt
```

The OTE path must produce a comparable report:

```bash
./bin/lb-e2e-tests-ext run-test "<exact spec name>" 2>&1 | tee -a results/…
```

Keep the whole matrix on one cluster where possible. Do not mix cross-zone
settings, tuning profiles or restart methods within a comparison group
(invariants 4 and 5) — if the sweep spans them, they are separate groups and
must be named so the aggregator keeps them apart.

Repeat each variant. v25 showed the same configuration both reproducing and not
reproducing; one run per variant supports no conclusion.

## 4. After

- Confirm in the cloud console that the LB, target group and firewall rule are
  gone. A leak is a cleanup regression — report it.
- Aggregate and interpret with the `lb-analyze` skill.
- **Gate G4 is mandatory** before any result is shared or written into a plan:
  `kube-test-engineer` and `cloud-provider-engineer` both review.
- Run `./hack/sanitize-scan.sh` before anything leaves the machine. Never commit
  `results/`.

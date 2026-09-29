---
name: lb-scenario
description: Add or modify a Ginkgo measurement scenario in test/e2e. Use when implementing a new test case, reviving a historical scenario, or changing how a scenario drives the backend.
---

# Add or modify a scenario

Read `AGENTS.md` and `docs/timing-model.md` first. Scenarios orchestrate; the
measurement lives in `pkg/lbtest`.

## Where things go

| Concern | Location |
|---|---|
| Ginkgo `Describe`/`Context`, labels, cleanup | `test/e2e/scenario_<family>.go` |
| Timeline, report, verdict, workload deployment | `pkg/lbtest/` |
| Anything cloud-specific | `pkg/provider/<cloud>/` |

One file per scenario family. Register it from the `Describe` root in
`test/e2e/suite.go`.

## Checklist

- [ ] Reuses the existing engine helpers rather than re-deriving timing.
- [ ] No cloud SDK import in `test/e2e/` or `pkg/lbtest/`. Provider-only
      capabilities get a `Label("provider:…")` plus a runtime skip with a clear
      message.
- [ ] Labels: `scenario:…`, `restart:…`, `lb:…`, `provider:…`, and `legacy` for
      revived historical scenarios.
- [ ] `DeferCleanup` deletes the LB, backend pool, firewall rule, both
      DaemonSets, the aggregator and the ConfigMap — on every path, including
      early `Skip` and panic, using a cleanup context rather than the spec
      context.
- [ ] Uses the in-place `ctl` restart. Pod delete hides the bug (invariant 4);
      if you need it, comment why.
- [ ] Table-driven Contexts bind the loop variable inside the iteration.
- [ ] Observation windows are justified, not copied.

## Verify offline

```bash
make lint && make unit && make dry-run
make spec-names > /tmp/after.txt   # diff against before
```

A refactor must not change spec names (invariant 7) — the run commands in
`docs/test-cases.md` and the OTE `run-test` filters depend on them. A new
scenario adds names and changes none.

## Then

Update `docs/test-cases.md` with the case, its run command and what it
measures. Send the change to `kube-test-engineer` (Gate G2) before running it
against a cluster. Do not run `make test` on your own initiative — it creates
real, billable resources.

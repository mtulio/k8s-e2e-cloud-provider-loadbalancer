---
name: lb-analyze
description: Aggregate and interpret run reports — apply the overlap rule, separate PASS from INCONCLUSIVE, produce the summary table. Use after a sweep, before drawing any conclusion.
---

# Analyse results

Read `docs/timing-model.md` first. The aggregator produces a table; **it does
not decide what the table means.** That is this skill.

## 1. Aggregate

```bash
python3 hack/aggregate-results.py results --prefix nlb-case14-plan28
python3 hack/aggregate-results.py results --prefix nlb-case14-plan28 --full
python3 hack/aggregate-results.py results --prefix nlb-case14-plan28 --markdown
```

Check the run count against the number of files you expect. A filename that
does not match the convention is silently absent from the table (invariant 6);
that gap looks exactly like a clean result.

## 2. Apply the overlap rule — before reading any verdict

Per invariant 3: **a run only proves something if the backend's TCP recovery
overlapped the LB's health-propagation window.** Compare when the LB stopped
routing to the target against when the backend's port reopened.

- Windows overlapped, pre-readyz requests > 0 → `BUG` (reproduced).
- Windows overlapped, pre-readyz requests = 0 → `PASS` (genuine).
- **No overlap → `INCONCLUSIVE`**, whatever the verdict line says.

The verdict builder currently prints `[OK]` for the third case as well as the
second. Until that is fixed, classify by hand and say that you did.

v25: `T_route_stop` ranged 1m21s–1m53s against a fixed ~1m53s TCP reopen. The
same configuration lands on both sides of that boundary, which is why per-run
classification is not optional.

## 3. Group before comparing

Never aggregate across different cross-zone settings, tuning profiles or
restart methods (invariants 4 and 5). Report them as separate groups. v26 is the
precedent: two cases were compared that were never comparable.

## 4. Report

- The summary table.
- Counts of `BUG` / `PASS` / `INCONCLUSIVE` per comparable group.
- Sample size and spread per variant. A single run supports nothing.
- A plain statement of what the sweep demonstrates — **and what it does not**.
- Any unparsed filenames.

Then Gate G4: `kube-test-engineer` and `cloud-provider-engineer` review the
report and this table before the conclusion goes into a plan. An honest
`INCONCLUSIVE` is the right answer more often than it is comfortable.

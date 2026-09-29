---
name: lb-plan
description: Author the next versioned plan of record under docs/implementation-plans. Use when starting a new investigation direction, changing methodology, or recording why a sweep is about to be run.
---

# Write the next plan of record

Every change of direction in this repo is recorded as a numbered plan before it
is implemented. The lineage runs from v20; the plans v20–v27 predate this
repository and are summarised in the lineage index.

A sweep whose rationale was never written down cannot be interpreted six months
later. That is the entire reason this skill exists.

## Steps

1. Read `docs/implementation-plans/README.md` — the lineage index — and take the
   next version number. Read the most recent plan for the house style.
2. Create `docs/implementation-plans/vNN-<short-slug>.md` using the template
   below.
3. Add a row to the lineage index: version, one-line summary, link.
4. Set the status to `In progress`, and update it to `Implemented` or
   `Superseded by vNN` when that becomes true. A plan is never deleted — a
   superseded plan is part of the record.

## Template

```markdown
# vNN — <title>

**Status:** In progress | Implemented | Superseded by vNN

## Problem
What is not known, or what the previous plan got wrong.

## Design
The approach, and why this one. Name the alternatives rejected.

## What this invalidates
Which earlier results are no longer comparable, and why. Be specific — this
section is what stops someone averaging across incomparable runs later.
(See invariant 5 in AGENTS.md; v26 is the precedent.)

## Implementation
Files, scenarios, tuning profiles. Checkboxes.

## Run
The exact commands, the result filenames produced, and the estimated
wall-clock and cost.

## Extract
Which metrics answer the question, and how they will be aggregated.

## Pass criteria
What outcome would confirm the hypothesis, what would refute it, and — this
one is mandatory — **what outcome would be inconclusive**.

## Lineage
| Version | Summary |
|---|---|
```

## Rules

- The **pass criteria must include the inconclusive case**. Per invariant 3, a
  run without overlap between TCP recovery and health propagation proves
  nothing; a plan that cannot express that will produce a false conclusion.
- State what the plan invalidates. Silence here is how incomparable runs get
  averaged together.
- Sanitize as you write: no account IDs, infra identifiers, concrete cluster
  names or personal attribution. Measured numbers are fine and expected.
- Estimate the cost of the sweep the plan authorises, in the plan.

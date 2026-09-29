# Implementation plans

This directory holds the **plans of record** for this project. Every non-trivial change —
a new scenario, a change to the timing model, a new provider, a change to what counts as
a pass — gets a numbered plan here *before* the code, and the plan is updated to
`Implemented` once it lands.

Numbering is a single continuous lineage. Versions **v1–v27** predate this repository:
they were written during the original investigation on a branch of another project and
are **not** ported verbatim, because they contain account-identifying and non-public
material. Their surviving content is distilled below. **v28 is the first plan authored
here.**

## Plan shape

Follow the shape the lineage established:

```text
# Plan vNN: <title>

**Status:** Draft | In progress | Implemented | Superseded by vNN
**Depends on:** <earlier plans this builds on>

## Problem            what is wrong or unknown today
## Design             the change, and why this shape
## What this invalidates   earlier results that are no longer comparable
## Implementation     checklist against real files
## Run                exact commands, including result-file names
## Extract            what to pull out of the run for the report
## Pass criteria      what makes this plan done
## Plan lineage       table of the immediately relevant predecessors
```

The **"What this invalidates"** section is not optional. Several times in this lineage a
configuration change (cross-zone in v26 most notably) made every previous number
non-comparable, and the cost of not saying so up front is a wrong conclusion drawn from a
mixed table.

## Index

| Version | Topic | Plan |
|---|---|---|
| v1–v4 | Initial framing of the health-transition measurement; early iterations, fully superseded | not ported |
| v5 | Host the suite inside the cloud-controller-manager operator's test extension | not ported |
| v6 | MVP: single client, single backend, one transition | not ported |
| v7 | The `t0`–`t10` timing model — still the backbone of every report | not ported |
| v8 | Target the control-plane nodes specifically, not arbitrary workers | not ported |
| v9 | Parallel client workers, to raise request rate | not ported |
| v10 | Per-server verdict instead of an aggregate pass/fail | not ported |
| v11 | Load-balancer / target-group attribute tuning as a variable | not ported |
| v12 | `hostNetwork` backends, to remove the pod-network hop from the measurement | not ported |
| v13 | Standalone runnable suite (first attempt to decouple from the host project) | not ported |
| v14 | In-cluster client, replacing the external client | not ported |
| v15 | Aggregator pod: collect per-request records centrally | not ported |
| v16 | Unified workload binary (`serve`/`client`/`aggregator`/`ctl`) | not ported |
| v17 | Classic LB comparison scenario | not ported |
| v18 | Classic LB results | not ported |
| v19 | SDK-managed load balancer, created outside the cloud-controller-manager | not ported |
| v20 | Backend as a DaemonSet with a controlled rollout | not ported |
| v21 | Multi-client DaemonSet | not ported |
| v22 | TLS traffic + HTTPS health check, late-connection case | not ported |
| v23 | In-place `ctl` restart instead of pod delete | not ported |
| v24 | kube-apiserver-shaped TLS backend + `ctl` restart, 90s drain | not ported |
| v25 | 30s short drain; multi-cluster drain sweep | not ported |
| v26 | Cross-zone load balancing on the SDK-created LB, to match a real control-plane LB | not ported |
| v27 | Target-group tuning matrix × drain sweep | not ported |
| **v28** | **Extract into this standalone, provider-agnostic repository** | [v28-extract-standalone-provider-agnostic.md](v28-extract-standalone-provider-agnostic.md) |

## Decisions from v1–v27 that must survive

These are the conclusions that shape the current code. Breaking one of them silently
invalidates results, so they are also listed as invariants in [AGENTS.md](../../AGENTS.md).

### Measurement method

- **The `t0`–`t10` timing model (v7)** is the common language of every scenario, the
  report and the aggregator. `t5` readiness endpoint starts failing → `t6` LB marks the
  backend unhealthy → `t7` last request routed to it → `t7.1` restart triggered →
  `t7.3` TCP listener back up → `t7.4` first request routed *before* readiness →
  `t8` readiness endpoint returns 200 → `t9` LB marks it healthy → `t10` first request
  routed after recovery. `docs/timing-model.md` is the canonical definition.
- **`Pre_readyz_reqs` is the primary signal** — requests routed in the `t7.3`→`t8`
  window.
- **The overlap rule.** A reproduction requires the backend's TCP recovery to happen
  *during* the LB's health propagation window. If the LB finished propagating before the
  port reopened, `Pre_readyz_reqs=0` proves nothing; that run is **INCONCLUSIVE**, not a
  pass. This is the single easiest way to draw a wrong conclusion from this suite.
- **Load matters (v9, v20, v21).** A single external client under-measures badly, partly
  because of source-IP stickiness in the LB's flow hashing. The design settled on a
  client DaemonSet producing roughly 320 req/s; a lower rate widens the gap between "not
  routed" and "not observed".
- **`hostNetwork` backends on control-plane nodes (v8, v12)** — the measurement is about
  the LB-to-node path, so the pod network is deliberately removed from it.
- **TLS end to end (v22).** The workload speaks TLS and the health check is HTTPS on the
  same port, because the handshake is part of the path being measured.

### The restart mechanism — the most important methodological finding

- **In-place restart (v23, v24) versus pod delete.** The `ctl` subcommand drives the
  backend through `SIGUSR1` (readiness goes false, connections drain) then `SIGUSR2`
  (process exits, the kubelet restarts the container in ~1–2s). Deleting the pod instead
  leaves the port closed for two to three minutes — far longer than health propagation —
  so the recovery never overlaps the propagation window and **the bug does not appear**:
  the same cluster produced `Pre_readyz_reqs=0` with pod delete and 204 with an in-place
  restart. Any scenario that uses pod delete is measuring something else.

### What the tuning experiments concluded

- **Drain length (v25).** A 30s drain reproduces reliably. At 90s and above it becomes a
  propagation lottery: the observed route-stop time varies between roughly 1m21s and
  1m53s against a near-fixed ~1m53s TCP reopen, so whether the windows overlap is close
  to a coin flip.
- **Draining state does not protect (v25).** An engineering review during that iteration
  concluded there is no target-group configuration that closes the gap. The v27 matrix
  then tested it: drain 30s / 90s / disabled-with-connection-termination, crossed with
  the drain sweep, and **no profile eliminated pre-readiness routing.**
- **Cross-zone (v26).** The SDK-created load balancer must enable cross-zone load
  balancing to match a real control-plane LB. Results from before that change (cross-zone
  off) and after (on) are **not comparable** — do not put them in the same table.

### Conventions that tooling depends on

- **Result filenames:** `nlb-case{N}-plan{V}[.P]-{DRAIN}_{REG}_v{REV}.txt`.
  `hack/aggregate-results.py` parses this; changing it silently breaks aggregation.
- **Spec names are an interface.** Run commands and the aggregator both match on them, so
  renaming a spec is a breaking change that has to be made in the docs and the skills at
  the same time.
- **Raw run outputs are never committed.** They live in `results/`, which is gitignored,
  and are sanitized before being shared.

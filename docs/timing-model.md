# The t0–t10 timing model

The canonical description of what this suite measures. `TransitionTimeline` in
[pkg/lbtest/timeline.go](../pkg/lbtest/timeline.go), the report builder, both
verdict builders and `hack/aggregate-results.py` all speak in these t-values.
Adding or changing a milestone means updating all four.

The model originates in a 2021–2022 shutdown-propagation study (the t0–t8 path)
and was extended with restart-phase milestones (t7.1–t7.4) for OCPBUGS-86789.

## Milestones

A zero timestamp means the milestone was not observed.

### Registration — t0–t4, captured during setup

| t | Meaning |
|---|---|
| `t0` | deployment created, pods scheduling |
| `t1` | deployment ready, all pods running |
| `t2` | load balancer provisioned, endpoint assigned |
| `t3` | all backend targets healthy — health check passed *and* propagated |
| `t4` | first client request received; routing is established |

### Shutdown — the original propagation path

| t | Meaning |
|---|---|
| `t5` | readiness endpoint signalled to return 503 |
| `t6` | first observer event showing the target unhealthy |
| `t7` | **last** client request routed to the target after t5 |

`t5 → t7` is the window in which the LB kept sending traffic to a backend that
had already declared itself unready. That is the reverse-direction question.

### Restart — scenario family 5.5 only, zero for 5.2

| t | Meaning |
|---|---|
| `t7.1` | restart triggered |
| `t7.3` | the backend's TCP port is open again |
| `t7.4` | first request served before readiness returned 200 — **the bug** |

### Startup

| t | Meaning |
|---|---|
| `t8` | readiness endpoint returns 200 again |
| `t9` | first observer event showing the target healthy after t8 |
| `t10` | first client request routed to the target after t9 |

## Derived metrics

As emitted in the `HEALTH TRANSITION REPORT` and parsed by the aggregator:

| Metric | Formula | Expectation | Meaning |
|---|---|---|---|
| `T_deploy_ready` | t1−t0 | | pods scheduled and running |
| `T_nlb_provision` | t2−t0 | | LB provisioned |
| `T_tg_initial_healthy` | t3−t0 | | all targets healthy |
| `T_first_request` | t4−t3 | seconds | first routed request |
| `T_tg_unhealthy` | t6−t5 | ~20s | health check detects unhealthy |
| `T_route_stop` | t7−t5 | < shutdown delay | **how long the LB kept routing to an unready backend** |
| `Unhealthy_reqs` | count | 0 ideal | requests served after readyz→503 |
| `Late_conn_reqs` | count | 0 ideal | requests after 80% of the shutdown delay |
| `T_container_restart` | t7.3−t7.1 | seconds | in-place ctl restart: signal → TCP up |
| `T_pod_restart` | t7.3−t7.1 | minutes | pod delete variant — see below |
| `Pre_readyz_reqs` | count | 0 | **primary signal**: requests routed between TCP reopen and readyz→200 |
| `T_tg_healthy` | t9−t8 | ~20s | health check detects healthy |
| `T_route_start` | t10−t8 | 20–120s | first request after readyz→200 |
| `T_total_cycle` | t10−t5 | | the full transition |

## The overlap rule

**A run only proves something if the backend's TCP recovery overlaps the LB's
health-propagation window.**

The bug is only reachable when the backend's port reopens (t7.3) *while* the LB
still considers the target routable — that is, before the t5→t7 propagation
window has closed. If the backend comes back after the LB has already stopped
routing to it, no request can arrive early, and `Pre_readyz_reqs = 0` says
nothing about whether the LB would have honoured readiness.

So the outcome is three-state, not two:

| Overlap | `Pre_readyz_reqs` | Outcome |
|---|---|---|
| yes | > 0 | `BUG` — reproduced |
| yes | 0 | `PASS` — genuine |
| **no** | 0 | **`INCONCLUSIVE`** — the run proves nothing |

v25 measured `T_route_stop` between 1m21s and 1m53s against a fixed ~1m53s TCP
reopen. The same configuration lands on both sides of that boundary from run to
run, which is why every run must be classified individually and why a single
run of a variant supports no conclusion.

> **Known gap.** `BuildVerdict55` currently prints `[OK] No pre-readyz routing
> detected` for both of the zero rows above — it does not test for overlap.
> Until that is fixed, classify by hand when analysing (see the `lb-analyze`
> skill). This is a standing `BLOCKING` finding for `kube-test-engineer`.

## Why the restart method decides what you measure

`T_container_restart` versus `T_pod_restart` is not a detail.

- **In-place ctl restart** — SIGUSR1 sets readyz false, SIGUSR2 exits and the
  kubelet restarts the container. The port is back in **~1–2s**, comfortably
  inside the propagation window. Overlap happens; the bug is reachable.
- **Pod delete** — the port stays closed for **2–3 minutes**, far longer than
  propagation. By the time the backend returns, the LB has long stopped routing
  to it. No overlap, so no early request is even possible.

Measured on the same cluster: **0 pre-readyz requests via pod delete, 204 via
in-place restart.** Pod delete does not show that the LB behaves correctly — it
shows that the experiment was unable to test the question. This is the single
most important methodological finding in the repository (v23/v24), and it is
the concrete reason the overlap rule exists.

## Noise suppression

Two heuristics in [pkg/lbtest/verdict.go](../pkg/lbtest/verdict.go) discard
single-request signals as artefacts of the restart race:
`effectivePreReadyzBugCount` (a lone pre-readyz request) and
`effectiveRestartUnhealthyCount`. The report marks when this happens. Treat a
suppressed single request as *suspicious but unproven*, not as zero — and note
that repeated single-request runs across a sweep are themselves a signal.

## Comparability

Never compare runs across different cross-zone settings, tuning profiles or
restart methods. v26 is the precedent: cases 11 (cross-zone off) and 12 (on)
were compared and were never comparable. Group first, then aggregate.

package lbtest

import (
	"fmt"
	"strings"
	"time"
)

// TransitionTimeline captures all timing milestones of the health-transition
// state machine: the t0–t10 model from a 2021–2022 shutdown-propagation study,
// extended with restart-phase timers (t7.1–t7.4) for OCPBUGS-86789.
//
// docs/timing-model.md is the canonical description; the report, the verdict
// and hack/aggregate-results.py all speak in these t-values.
//
// A zero time.Time means the milestone was not observed.
type TransitionTimeline struct {
	// Initial registration phase (t0-t4, captured during setup)
	T0 time.Time // deployment created (pods scheduling)
	T1 time.Time // deployment ready (all pods Running)
	T2 time.Time // NLB provisioned (LB DNS assigned)
	T3 time.Time // all TG targets healthy (HC passed + propagated)
	T4 time.Time // first client request received (NLB routing established)

	// Shutdown phase (the original shutdown-propagation path)
	T5 time.Time // readyz→503 signal sent
	T6 time.Time // first observer event: target unhealthy
	T7 time.Time // last client request routed to target after t5

	// Restart phase (Scenario 5.5 only; zero for 5.2)
	T71 time.Time // pod delete sent
	T73 time.Time // new pod TCP up (from X-Server-Start-Time header)
	T74 time.Time // first pre-readyz request from new pod (BUG if present)

	// Startup phase
	T8  time.Time // readyz→200 (from X-First-Readyz-Time header or admin signal)
	T9  time.Time // first observer event: target healthy after t8
	T10 time.Time // first client request to target after t9

	// Counters
	UnhealthyReqCount   int // requests served by target between t5 and t7
	PreReadyzReqCount   int // requests with X-Server-State: pre-readyz
	LateConnectionCount int // requests to target after 80% of KASShutdownDelay and before/at t7

	// Identity
	TargetPod  string
	TargetNode string
	NewPod     string

	// PodNodeMap maps pod names to the node they run on, used for
	// displaying node identity alongside pod names in the report.
	PodNodeMap map[string]string
}

// isUnhealthyState returns true for any unhealthy TG state, including
// "unhealthy.draining" which occurs when connection_termination.enabled=false
// (CAPA fix / OCPBUGS-55626).
func isUnhealthyState(state string) bool {
	return strings.HasPrefix(state, "unhealthy")
}

func parseServerStartTime(raw string) (time.Time, bool) {
	if raw == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t, err = time.Parse(time.RFC3339, raw)
	}
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

func isRestartProcess(r RequestRecord, restartAt time.Time) bool {
	start, ok := parseServerStartTime(r.ServerStartTime)
	if !ok {
		return r.Timestamp.After(restartAt)
	}
	return start.After(restartAt) || start.Equal(restartAt)
}

// ComputeTimeline builds the full timing model for Scenario 5.5 from raw
// client records and observer events. See TransitionTimeline for the t-value
// definitions.
//
// Pass inPlaceRestart=true when the target pod is restarted in-place via
// ctl (same ServerID/POD_NAME); t71 must be the ctl restart time, after t5.
func ComputeTimeline(
	oldPod string,
	knownServers map[string]bool,
	t5, t71 time.Time,
	records []RequestRecord,
	events []HealthEvent,
	inPlaceRestart ...bool,
) TransitionTimeline {
	inPlace := len(inPlaceRestart) > 0 && inPlaceRestart[0]
	tl := TransitionTimeline{T5: t5, T71: t71}

	// t6: first observer event showing a target transitioning healthy→unhealthy
	// AFTER t5 (when we signaled readyz→503). Excludes initial→unhealthy which
	// are nodes that never had local pods and failed HC from the start.
	for _, e := range events {
		if e.Timestamp.Before(t5) {
			continue
		}
		if isUnhealthyState(e.State) && e.PrevState == "healthy" {
			tl.T6 = e.Timestamp
			break
		}
	}

	// t7: last request served by the target during graceful shutdown (t5→t71).
	// Each request after readyz→503 counts as an "unhealthy" request.
	shutdownEnd := time.Time{}
	if inPlace && t71.After(t5) {
		shutdownEnd = t71
	}
	lateThreshold := t5.Add(time.Duration(float64(KASShutdownDelay) * 0.8))
	for _, r := range records {
		if r.Timestamp.Before(t5) {
			continue
		}
		if !shutdownEnd.IsZero() && !r.Timestamp.Before(shutdownEnd) {
			continue
		}
		if r.ServerID == oldPod {
			tl.T7 = r.Timestamp
			tl.UnhealthyReqCount++
			if r.Timestamp.After(lateThreshold) {
				tl.LateConnectionCount++
			}
		}
	}

	if inPlace {
		tl.NewPod = oldPod
		for _, r := range records {
			if r.ServerID != oldPod || !isRestartProcess(r, t71) {
				continue
			}
			if start, ok := parseServerStartTime(r.ServerStartTime); ok {
				if tl.T73.IsZero() || start.Before(tl.T73) {
					tl.T73 = start
				}
			} else if tl.T73.IsZero() {
				tl.T73 = r.Timestamp
			}
			if r.IsNonReadyReq {
				tl.PreReadyzReqCount++
				if tl.T74.IsZero() {
					tl.T74 = r.Timestamp
				}
			}
			if tl.T8.IsZero() && r.ServerState == "ready" && r.FirstReadyzTime != "never" && r.FirstReadyzTime != "" {
				if parsed, err := time.Parse(time.RFC3339Nano, r.FirstReadyzTime); err == nil {
					tl.T8 = parsed.UTC()
				}
			}
			if tl.T10.IsZero() && r.ServerState == "ready" {
				tl.T10 = r.Timestamp
			}
		}
	} else {
		// Identify the new pod: first ServerID not in knownServers, after t7.1
		for _, r := range records {
			if r.ServerID == "" || knownServers[r.ServerID] || r.Timestamp.Before(t71) {
				continue
			}
			tl.NewPod = r.ServerID
			break
		}

		for _, r := range records {
			if r.ServerID != tl.NewPod || r.Timestamp.Before(t71) {
				continue
			}
			if start, ok := parseServerStartTime(r.ServerStartTime); ok {
				if tl.T73.IsZero() || start.Before(tl.T73) {
					tl.T73 = start
				}
			} else if tl.T73.IsZero() {
				tl.T73 = r.Timestamp
			}
			if r.IsNonReadyReq {
				tl.PreReadyzReqCount++
				if tl.T74.IsZero() {
					tl.T74 = r.Timestamp
				}
			}
			if tl.T8.IsZero() && r.ServerState == "ready" && r.FirstReadyzTime != "never" && r.FirstReadyzTime != "" {
				if parsed, err := time.Parse(time.RFC3339Nano, r.FirstReadyzTime); err == nil {
					tl.T8 = parsed.UTC()
				}
			}
			if tl.T10.IsZero() && r.ServerState == "ready" {
				tl.T10 = r.Timestamp
			}
		}
	}

	// t9: first observer healthy event AFTER t71 (pod restart), not after t8
	// (t8 may be wrong or zero). Look for the healthy transition that corresponds
	// to the new pod coming online.
	for _, e := range events {
		if e.Timestamp.Before(t71) {
			continue
		}
		if e.State == "healthy" && (isUnhealthyState(e.PrevState) || e.PrevState == "initial") {
			tl.T9 = e.Timestamp
			break
		}
	}

	return tl
}

// ComputeTimeline52 builds the timing model for Scenario 5.2 (no restart).
// The target pod stays alive; we signal readyz→503, observe shutdown propagation,
// then signal readyz→200 and observe recovery.
func ComputeTimeline52(
	targetPod string,
	t5, t8 time.Time,
	records []RequestRecord,
	events []HealthEvent,
) TransitionTimeline {
	tl := TransitionTimeline{T5: t5, T8: t8}

	// t6: first observer event showing a target going unhealthy AFTER t5.
	// Only match healthy→unhealthy transitions (not initial→unhealthy which
	// are nodes that never passed HC, e.g. nodes without local pods).
	for _, e := range events {
		if e.Timestamp.Before(t5) {
			continue
		}
		if isUnhealthyState(e.State) && e.PrevState == "healthy" {
			tl.T6 = e.Timestamp
			break
		}
	}

	// t7: last request served by the target pod after t5 and before t8.
	// Each such request is "unhealthy" because readyz was 503.
	for _, r := range records {
		if r.Timestamp.Before(t5) || r.Timestamp.After(t8) {
			continue
		}
		if r.ServerID == targetPod {
			tl.T7 = r.Timestamp
			tl.UnhealthyReqCount++
		}
	}

	// t9: first observer event showing a target going healthy AFTER t8.
	// Match unhealthy→healthy (recovery after we signaled readyz→200).
	for _, e := range events {
		if e.Timestamp.Before(t8) {
			continue
		}
		if e.State == "healthy" && isUnhealthyState(e.PrevState) {
			tl.T9 = e.Timestamp
			break
		}
	}

	// t10: first request to the target pod after recovery (after t9 if known,
	// otherwise after t8).
	searchAfter := t8
	if !tl.T9.IsZero() {
		searchAfter = tl.T9
	}
	for _, r := range records {
		if r.Timestamp.Before(searchAfter) {
			continue
		}
		if r.ServerID == targetPod {
			tl.T10 = r.Timestamp
			break
		}
	}

	return tl
}

// ─── Report (single block, no per-line logger timestamps) ───────────────────

// fmtT formats a time in UTC to avoid timezone mismatches between the
// test binary (local TZ) and containers (UTC). All timestamps in the
// report use UTC for consistent comparison.
func fmtT(t time.Time) string {
	if t.IsZero() {
		return "N/A"
	}
	return t.UTC().Format(time.RFC3339)
}

func fmtDelta(base, t time.Time) string {
	if t.IsZero() || base.IsZero() {
		return ""
	}
	return fmt.Sprintf("[+%s]", t.Sub(base).Truncate(time.Millisecond))
}

func fmtDur(a, b time.Time) string {
	if a.IsZero() || b.IsZero() {
		return "N/A"
	}
	return b.Sub(a).Truncate(time.Millisecond).String()
}

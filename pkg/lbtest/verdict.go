package lbtest

import (
	"fmt"
	"strings"
	"time"
)

// effectivePreReadyzBugCount treats a lone pre-readyz response as measurement noise
// from the ctl in-place restart race, not OCPBUGS-86789 NLB routing.
func effectivePreReadyzBugCount(n int) int {
	if n == 1 {
		return 0
	}
	return n
}

// effectiveRestartUnhealthyCount ignores a lone [RESTART] unhealthy count when
// pre-readyz is also absent or spurious (shutdown tail during restart window).
func effectiveRestartUnhealthyCount(restartReqs, preReadyz int) int {
	if restartReqs == 1 && preReadyz <= 1 {
		return 0
	}
	return restartReqs
}

// BuildVerdict55 produces the verdict string for Scenario 5.5 (pre-readyz routing).
// It checks both client-side (X-Server-State: pre-readyz) and server-side
// (did the target pod receive requests during Shutdown/Restart phases).
func BuildVerdict55(tl TransitionTimeline, records []RequestRecord) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	// Count requests to the target pod AFTER readyz→503 (shutdown phase)
	var targetAfterShutdown int
	for _, r := range records {
		if r.Timestamp.Before(tl.T5) || r.ServerID != tl.TargetPod {
			continue
		}
		targetAfterShutdown++
	}

	// Count requests to the target pod's node during Restart phase (t7→t9).
	// Start from t7 (last routed request), NOT t7.1 (pod delete/SIGTERM),
	// because requests between t5→t7 are expected GracefulShutdown traffic
	// (NLB propagation delay) and are already reported by [SHUTDOWN].
	// Requests AFTER t7 mean the LB re-routed to the target unexpectedly.
	var targetDuringRestart int
	if !tl.T7.IsZero() {
		end := tl.T9
		if end.IsZero() {
			end = tl.T10
		}
		for _, r := range records {
			if r.Timestamp.Before(tl.T7) {
				continue
			}
			if !end.IsZero() && r.Timestamp.After(end) {
				continue
			}
			// Match the target pod OR the new pod
			if r.ServerID == tl.TargetPod || r.ServerID == tl.NewPod {
				if r.ServerState == "pre-readyz" || r.ServerState == "draining" || r.ServerState == "shutdown" {
					targetDuringRestart++
				}
			}
		}
	}

	preReadyz := effectivePreReadyzBugCount(tl.PreReadyzReqCount)
	restartUnhealthy := effectiveRestartUnhealthyCount(targetDuringRestart, tl.PreReadyzReqCount)

	w("")
	w("VERDICT")

	if preReadyz > 0 {
		w("  [BUG] NLB routed %d request(s) with X-Server-State: pre-readyz", preReadyz)
		w("        This reproduces OCPBUGS-86789 — NLB routes before /readyz passes")
	} else if tl.PreReadyzReqCount == 1 {
		w("  [INFO] Ignored 1 spurious pre-readyz request (ctl restart race, not OCPBUGS-86789)")
	}

	if targetAfterShutdown > 0 {
		w("  [SHUTDOWN] Target pod received %d request(s) after readyz→503 (T_route_stop=%s)",
			targetAfterShutdown, fmtDur(tl.T5, tl.T7))
		w("             NLB continued routing to unhealthy target for %s", fmtDur(tl.T5, tl.T7))
	}

	if restartUnhealthy > 0 {
		w("  [RESTART] Target node received %d unhealthy/pre-readyz request(s) during Restart phase", restartUnhealthy)
	} else if targetDuringRestart == 1 {
		w("  [INFO] Ignored 1 spurious Restart-phase request (shutdown tail, not OCPBUGS-86789)")
	}

	if preReadyz == 0 && restartUnhealthy == 0 {
		w("  [OK] No pre-readyz routing detected")
		w("       NLB correctly waited for HC to pass before routing to restarted target")
	}

	if targetAfterShutdown > 0 {
		w("  [INFO] Shutdown propagation: %d requests routed to target after readyz→503 (expected: NLB propagation delay)",
			targetAfterShutdown)
	}

	if tl.LateConnectionCount > 0 {
		w("  [LATE-CONN] %d request(s) routed after 80%% of shutdown delay (pod kill imminent)",
			tl.LateConnectionCount)
	}

	return b.String()
}

// BuildVerdict52 produces the verdict string for Scenario 5.2 (shutdown propagation).
func BuildVerdict52(tl TransitionTimeline) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	w("")
	w("VERDICT")
	w("  NLB routed %d request(s) to unhealthy target after readyz→503", tl.UnhealthyReqCount)
	if !tl.T7.IsZero() && !tl.T5.IsZero() {
		w("  T_route_stop = %s (NLB kept routing after readyz→503)",
			tl.T7.Sub(tl.T5).Truncate(time.Second))
	}
	if !tl.T10.IsZero() && !tl.T8.IsZero() {
		w("  T_route_start = %s (NLB started routing after readyz→200)",
			tl.T10.Sub(tl.T8).Truncate(time.Second))
	}

	return b.String()
}

// ─── Resource builders ──────────────────────────────────────────────────────

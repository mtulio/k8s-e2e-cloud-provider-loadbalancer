package lbtest

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// ServiceConfig records test metadata and AWS resource identifiers for the report.
// AWS configuration snapshots (Describe* output) are populated at report time via
// populateAWSReportConfig — not from parsed test intent.
type ServiceConfig struct {
	ServiceAnnotations map[string]string // e2e / Kubernetes Service intent (not AWS API)
	TGARN              string
	TGTargetType       string
	LBARN              string
	LBDNS              string

	// AWS API snapshots (populated in BuildReport by populateAWSReportConfig).
	AWSLoadBalancer      []ConfigAttribute
	AWSLoadBalancerAttrs []ConfigAttribute
	AWSTargetGroup       []ConfigAttribute
	AWSTargetGroupAttrs  []ConfigAttribute

	// Environment summary
	Region   string
	Platform string // e.g., "AWS"
	Topology string // e.g., "HighlyAvailable"
}

// timelineEntry is a single row in the unified chronological timeline.
type timelineEntry struct {
	t     time.Time
	label string
	delta string
}

func ConfigKV(key, value string) ConfigAttribute {
	return ConfigAttribute{Key: key, Value: value}
}

func writeConfigSection(w func(format string, args ...any), title string, entries []ConfigAttribute) {
	if len(entries) == 0 {
		return
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })
	w("  --- %s ---", title)
	for _, e := range entries {
		if e.Key == "" {
			continue
		}
		w("  %s: %s", e.Key, e.Value)
	}
	w("")
}

func writeE2ETestMetadata(w func(format string, args ...any), annotations map[string]string) {
	w("E2E TEST METADATA")
	if len(annotations) == 0 {
		w("  (none)")
		return
	}
	keys := make([]string, 0, len(annotations))
	for k := range annotations {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := annotations[k]
		if strings.HasPrefix(k, "service.beta.kubernetes.io/") {
			short := strings.TrimPrefix(k, "service.beta.kubernetes.io/")
			w("  k8s/%s: %s", short, v)
			continue
		}
		w("  e2e/%s: %s", k, v)
	}
}

// ─── Admin API via K8s API server proxy ─────────────────────────────────────

func BuildReport(
	scenario string,
	tl TransitionTimeline,
	cfg ServiceConfig,
	replicas int32,
	startupDelay, shutdownDelay time.Duration,
	records []RequestRecord,
	events []HealthEvent,
	snapshots []TargetSnapshot,
) string {
	// cfg arrives fully populated: the caller asks the provider for its
	// configuration snapshot (AWS: Describe* output) and hands it over as
	// []ConfigAttribute. This package renders whatever it is given and never
	// talks to a cloud API.
	//
	// TODO(v28 Phase 2): ConfigSection replaces the four fixed AWS* fields.

	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	sep := "═══════════════════════════════════════════════════════════════════════════"

	w(sep)
	w("HEALTH TRANSITION REPORT — Scenario %s", scenario)
	w(sep)

	// ── Environment ──
	w("")
	w("ENVIRONMENT")
	w("  Platform:       %s", cfg.Platform)
	w("  Region:         %s", cfg.Region)
	w("  Topology:       %s", cfg.Topology)

	// ── Identity ──
	w("")
	w("TARGET")
	w("  Pod:            %s", tl.TargetPod)
	w("  Node:           %s", tl.TargetNode)
	if tl.NewPod != "" {
		w("  New Pod:        %s", tl.NewPod)
	}

	// ── Test params ──
	w("")
	w("TEST PARAMETERS")
	w("  Replicas:       %d", replicas)
	w("  Startup Delay:  %s", startupDelay)
	if shutdownDelay > 0 {
		w("  Shutdown Delay: %s", shutdownDelay)
	}
	w("  Client Interval: %s (%d parallel workers)", DefaultClientInterval, DefaultClientWorkers)

	// ── E2E test metadata (intent — not AWS API) ──
	w("")
	writeE2ETestMetadata(w, cfg.ServiceAnnotations)

	// ── AWS infrastructure snapshot (Describe* APIs at report time) ──
	w("")
	w("LOAD BALANCER CONFIGURATION (AWS API)")
	if len(cfg.AWSLoadBalancer) == 0 {
		if cfg.LBDNS != "" {
			w("  load_balancer.dns_name: %s", cfg.LBDNS)
		}
		if cfg.LBARN != "" {
			w("  load_balancer.identifier: %s", cfg.LBARN)
		}
		if cfg.TGTargetType != "" {
			w("  target_type: %s", cfg.TGTargetType)
		}
		w("  note: ELBv2 Describe* snapshot unavailable (Classic Load Balancer or discovery failed)")
		w("")
	} else {
		writeConfigSection(w, "DescribeLoadBalancers", cfg.AWSLoadBalancer)
		writeConfigSection(w, "DescribeLoadBalancerAttributes", cfg.AWSLoadBalancerAttrs)
		writeConfigSection(w, "DescribeTargetGroups", cfg.AWSTargetGroup)
		writeConfigSection(w, "DescribeTargetGroupAttributes", cfg.AWSTargetGroupAttrs)
	}

	// ── Timing table ──
	w("")
	w("TIMING TABLE")
	w("%-25s %-14s %-14s %s", "Metric", "Value", "Expected", "Description")
	w("%-25s %-14s %-14s %s", strings.Repeat("─", 25), strings.Repeat("─", 14), strings.Repeat("─", 14), strings.Repeat("─", 30))
	w("%-25s %-14s %-14s %s", "T_deploy_ready", fmtDur(tl.T0, tl.T1), "", "t1-t0: pods scheduled + running")
	w("%-25s %-14s %-14s %s", "T_nlb_provision", fmtDur(tl.T0, tl.T2), "", "t2-t0: NLB provisioned")
	w("%-25s %-14s %-14s %s", "T_tg_initial_healthy", fmtDur(tl.T0, tl.T3), "", "t3-t0: all TG targets healthy")
	w("%-25s %-14s %-14s %s", "T_first_request", fmtDur(tl.T3, tl.T4), "seconds", "t4-t3: first routed request")
	w("%-25s %-14s %-14s %s", "", "", "", "")
	w("%-25s %-14s %-14s %s", "T_tg_unhealthy", fmtDur(tl.T5, tl.T6), "~20s", "t6-t5: HC detect unhealthy")
	w("%-25s %-14s %-14s %s", "T_route_stop", fmtDur(tl.T5, tl.T7), "<shutdown-delay", "t7-t5: last req after readyz→503")
	w("%-25s %-14d %-14s %s", "Unhealthy_reqs", tl.UnhealthyReqCount, "0 ideal", "requests to target after readyz→503")
	w("%-25s %-14d %-14s %s", "Late_conn_reqs", tl.LateConnectionCount, "0 ideal", "requests after 80% shutdown delay")
	if !tl.T71.IsZero() {
		restartMetric := "T_pod_restart"
		restartDesc := "t7.3-t7.1: pod kill→TCP up"
		if cfg.ServiceAnnotations["restart-mode"] == "ctl-in-place" {
			restartMetric = "T_container_restart"
			restartDesc = "t7.3-t7.1: ctl SIGUSR2→TCP up (same pod)"
		}
		w("%-25s %-14s %-14s %s", restartMetric, fmtDur(tl.T71, tl.T73), "seconds", restartDesc)
		preReadyz := effectivePreReadyzBugCount(tl.PreReadyzReqCount)
		preReadyzDesc := "requests before readyz→200 (BUG)"
		if tl.PreReadyzReqCount == 1 && preReadyz == 0 {
			preReadyzDesc = "spurious single req ignored (ctl restart race)"
		}
		w("%-25s %-14d %-14s %s", "Pre_readyz_reqs", preReadyz, "0", preReadyzDesc)
	}
	w("%-25s %-14s %-14s %s", "T_tg_healthy", fmtDur(tl.T8, tl.T9), "~20s", "t9-t8: HC detect healthy")
	w("%-25s %-14s %-14s %s", "T_route_start", fmtDur(tl.T8, tl.T10), "20-120s", "t10-t8: first req after readyz→200")
	w("%-25s %-14s %-14s %s", "T_total_cycle", fmtDur(tl.T5, tl.T10), "", "t10-t5: full cycle")

	// ── Request statistics ──
	// Compute overall and per-phase request counts from client records.
	var totalReqs, reqs2xx, reqs4xx, reqs5xx, reqsErr int
	for _, r := range records {
		totalReqs++
		switch {
		case r.Error != "":
			reqsErr++
		case r.HTTPStatus >= 200 && r.HTTPStatus < 300:
			reqs2xx++
		case r.HTTPStatus >= 400 && r.HTTPStatus < 500:
			reqs4xx++
		case r.HTTPStatus >= 500:
			reqs5xx++
		}
	}

	// Compute average req/s across the full test duration (t3→last record)
	var avgReqsPerSec float64
	var testDuration time.Duration
	if len(records) > 1 {
		testDuration = records[len(records)-1].Timestamp.Sub(records[0].Timestamp)
		if testDuration > 0 {
			avgReqsPerSec = float64(totalReqs) / testDuration.Seconds()
		}
	}

	w("")
	w("REQUEST STATISTICS")
	w("  Total:    %d", totalReqs)
	w("  2xx:      %d", reqs2xx)
	w("  4xx:      %d", reqs4xx)
	w("  5xx:      %d", reqs5xx)
	w("  Errors:   %d (connection/timeout failures)", reqsErr)
	w("  Duration: %s", testDuration.Truncate(time.Second))
	w("  Avg rate: %.1f req/s", avgReqsPerSec)

	// Print unique error messages (deduplicated) to help diagnose routing issues.
	if reqsErr > 0 {
		errCounts := make(map[string]int)
		for _, r := range records {
			if r.Error != "" {
				errCounts[r.Error]++
			}
		}
		w("")
		w("  ERROR SAMPLES (%d unique):", len(errCounts))
		shown := 0
		for msg, count := range errCounts {
			if shown >= 5 {
				w("    ... and %d more unique errors", len(errCounts)-shown)
				break
			}
			// Truncate very long error messages.
			display := msg
			if len(display) > 200 {
				display = display[:200] + "..."
			}
			w("    [%dx] %s", count, display)
			shown++
		}
	}

	// ── Per-phase request breakdown ──
	// Phases are defined by the timeline milestones:
	//   Warmup:           t3→t5  (all targets healthy, steady-state traffic)
	//   GracefulShutdown: t5→t7  (SIGTERM received, readyz→503, NLB still routing)
	//   Restart:          t7→t9  (NLB stopped routing, pod terminated, new pod starting)
	//   Recovery:         t9→end (new target healthy, traffic flowing)
	// For Scenario 5.2 (no restart): GracefulShutdown=t5→t8, Recovery=t8→end
	type phaseStats struct {
		name                   string
		from, to               time.Time
		total, ok, err, preRdz int
	}
	var phases []phaseStats

	classifyPhase := func(name string, from, to time.Time) phaseStats {
		ps := phaseStats{name: name, from: from, to: to}
		for _, r := range records {
			if (!from.IsZero() && r.Timestamp.Before(from)) || (!to.IsZero() && r.Timestamp.After(to)) {
				continue
			}
			ps.total++
			if r.Error != "" {
				ps.err++
			} else if r.HTTPStatus >= 200 && r.HTTPStatus < 300 {
				ps.ok++
			}
			if r.IsNonReadyReq {
				ps.preRdz++
			}
		}
		return ps
	}

	// Warmup: t3 (all healthy) → t5 (readyz→503).  Includes steady state.
	phases = append(phases, classifyPhase("Warmup (t3→t5)", tl.T3, tl.T5))

	if !tl.T71.IsZero() {
		// Scenario 5.5: has restart phase
		phases = append(phases, classifyPhase("GracefulShutdown (t5→t7)", tl.T5, tl.T7))
		phases = append(phases, classifyPhase("Restart (t7→t9)", tl.T7, tl.T9))
		phases = append(phases, classifyPhase("Recovery (t9→end)", tl.T9, time.Time{}))
	} else {
		// Scenario 5.2: no restart
		phases = append(phases, classifyPhase("GracefulShutdown (t5→t8)", tl.T5, tl.T8))
		phases = append(phases, classifyPhase("Recovery (t8→end)", tl.T8, time.Time{}))
	}

	w("")
	w("REQUEST BREAKDOWN BY PHASE")
	w("%-25s %10s %8s %8s %8s %8s %10s", "Phase", "Duration", "Total", "2xx", "Errors", "PreRdz", "Avg req/s")
	w("%-25s %10s %8s %8s %8s %8s %10s", strings.Repeat("─", 25), strings.Repeat("─", 10), strings.Repeat("─", 8), strings.Repeat("─", 8), strings.Repeat("─", 8), strings.Repeat("─", 8), strings.Repeat("─", 10))
	for _, ps := range phases {
		dur := "N/A"
		rps := "N/A"
		var phaseDur time.Duration
		if !ps.from.IsZero() && !ps.to.IsZero() {
			phaseDur = ps.to.Sub(ps.from)
		} else if !ps.from.IsZero() && len(records) > 0 {
			// Open-ended phase (→end): use last record timestamp
			phaseDur = records[len(records)-1].Timestamp.Sub(ps.from)
		}
		if phaseDur > 0 {
			dur = phaseDur.Truncate(time.Second).String()
			rps = fmt.Sprintf("%.1f", float64(ps.total)/phaseDur.Seconds())
		}
		w("%-25s %10s %8d %8d %8d %8d %10s", ps.name, dur, ps.total, ps.ok, ps.err, ps.preRdz, rps)
	}

	// ── Per-server request distribution by phase ──
	// Shows how many requests each backend (ServerID/pod) received in each phase.
	// This is the key metric for detecting routing anomalies: if the target pod
	// receives requests during Restart (after deletion), that's the NLB bug.
	// Collect unique server IDs across all records
	serverSet := make(map[string]bool)
	for _, r := range records {
		if r.ServerID != "" {
			serverSet[r.ServerID] = true
		}
	}
	var serverIDs []string
	for id := range serverSet {
		serverIDs = append(serverIDs, id)
	}
	sort.Strings(serverIDs)

	if len(serverIDs) > 0 {
		// Build per-server per-phase counts
		type serverPhaseCount struct {
			total, preRdz int
		}
		// phaseServerCounts[phaseIdx][serverID] = counts
		phaseServerCounts := make([]map[string]serverPhaseCount, len(phases))
		for i, ps := range phases {
			phaseServerCounts[i] = make(map[string]serverPhaseCount)
			for _, r := range records {
				if r.ServerID == "" {
					continue
				}
				if (!ps.from.IsZero() && r.Timestamp.Before(ps.from)) || (!ps.to.IsZero() && r.Timestamp.After(ps.to)) {
					continue
				}
				sc := phaseServerCounts[i][r.ServerID]
				sc.total++
				if r.IsNonReadyReq {
					sc.preRdz++
				}
				phaseServerCounts[i][r.ServerID] = sc
			}
		}

		w("")
		w("PER-SERVER REQUEST DISTRIBUTION BY PHASE")

		// Annotate server IDs with their role and node name.
		// Format: "pod-name (node-name) ← TARGET"
		serverLabel := func(id string) string {
			node := ""
			if tl.PodNodeMap != nil {
				node = tl.PodNodeMap[id]
			}
			role := ""
			switch id {
			case tl.TargetPod:
				role = " ← TARGET"
			case tl.NewPod:
				role = " ← NEW"
			}
			if node != "" {
				return fmt.Sprintf("%s (%s)%s", id, node, role)
			}
			return id + role
		}

		// Print a sub-table per phase showing each server's request count
		for i, ps := range phases {
			dur := "N/A"
			if !ps.from.IsZero() && !ps.to.IsZero() {
				dur = ps.to.Sub(ps.from).Truncate(time.Second).String()
			} else if !ps.from.IsZero() && len(records) > 0 {
				dur = records[len(records)-1].Timestamp.Sub(ps.from).Truncate(time.Second).String()
			}
			w("  %s (%s):", ps.name, dur)
			for _, sid := range serverIDs {
				sc := phaseServerCounts[i][sid]
				if sc.total == 0 {
					continue
				}
				preRdzNote := ""
				if sc.preRdz > 0 {
					preRdzNote = fmt.Sprintf("  ← %d pre-readyz!", sc.preRdz)
				}
				w("    %-50s  reqs=%d%s", serverLabel(sid), sc.total, preRdzNote)
			}
		}
	}

	// ── Unified chronological timeline ──
	w("")
	w("TIMELINE")
	w("%-27s %-28s %s", "Time", "Event", "Delta")
	w("%-27s %-28s %s", strings.Repeat("─", 27), strings.Repeat("─", 28), strings.Repeat("─", 20))

	var entries []timelineEntry

	addEntry := func(t time.Time, label, delta string) {
		if !t.IsZero() {
			entries = append(entries, timelineEntry{t: t, label: label, delta: delta})
		}
	}

	// Initial registration milestones (t0-t4)
	addEntry(tl.T0, "t0  deploy created", "")
	addEntry(tl.T1, "t1  pods ready", fmtDelta(tl.T0, tl.T1))
	addEntry(tl.T2, "t2  NLB provisioned", fmtDelta(tl.T0, tl.T2))
	addEntry(tl.T3, "t3  TG all healthy", fmtDelta(tl.T0, tl.T3))
	addEntry(tl.T4, "t4  first request", fmtDelta(tl.T3, tl.T4))

	// Shutdown/restart milestones (t5-t10)
	addEntry(tl.T5, "t5  readyz→503", "")
	addEntry(tl.T6, "t6  TG unhealthy", fmtDelta(tl.T5, tl.T6))
	addEntry(tl.T7, "t7  last routed req", fmtDelta(tl.T5, tl.T7))
	t71Label := "t7.1 pod deleted (SIGTERM sent)"
	if cfg.ServiceAnnotations["restart-mode"] == "ctl-in-place" {
		t71Label = "t7.1 ctl restart (SIGUSR2, container exit)"
	}
	addEntry(tl.T71, t71Label, fmtDelta(tl.T5, tl.T71))
	addEntry(tl.T73, "t7.3 TCP up", fmtDelta(tl.T71, tl.T73))
	if !tl.T74.IsZero() {
		t74Label := "t7.4 pre-readyz req ← BUG"
		if effectivePreReadyzBugCount(tl.PreReadyzReqCount) == 0 && tl.PreReadyzReqCount == 1 {
			t74Label = "t7.4 pre-readyz req (spurious, ignored)"
		}
		addEntry(tl.T74, t74Label, fmtDelta(tl.T73, tl.T74))
	}
	addEntry(tl.T8, "t8  readyz→200", fmtDelta(tl.T5, tl.T8))
	addEntry(tl.T9, "t9  TG healthy", fmtDelta(tl.T8, tl.T9))
	addEntry(tl.T10, "t10 first routed req", fmtDelta(tl.T8, tl.T10))

	// TG health events
	for _, e := range events {
		addEntry(e.Timestamp,
			fmt.Sprintf("TG  %s→%s", e.PrevState, e.State),
			fmt.Sprintf("target=%s", e.TargetID))
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].t.Before(entries[j].t) })

	for _, e := range entries {
		w("%-27s %-28s %s", fmtT(e.t), e.label, e.delta)
	}

	// ── Snapshot summary ──
	if len(snapshots) > 0 {
		first := snapshots[0]
		last := snapshots[len(snapshots)-1]
		w("")
		w("TG SNAPSHOTS (%d polls, %s duration)", len(snapshots),
			last.Timestamp.Sub(first.Timestamp).Truncate(time.Second))
		w("  first: %s  healthy=%d unhealthy=%d initial=%d",
			fmtT(first.Timestamp), first.HealthyCount, first.UnhealthyCount, first.InitialCount)
		w("  last:  %s  healthy=%d unhealthy=%d initial=%d",
			fmtT(last.Timestamp), last.HealthyCount, last.UnhealthyCount, last.InitialCount)
	}

	w(sep)
	return b.String()
}

// ─── Resource builders ──────────────────────────────────────────────────────

// ─── Verdict builders ───────────────────────────────────────────────────────

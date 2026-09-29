// Package lbtest is the provider-agnostic engine behind the load-balancer
// health-transition scenarios: the workload it deploys, the restart mechanism it
// drives, and the timeline, report and verdict it computes from what was observed.
//
// Nothing in this package may import a cloud SDK. Providers live under
// pkg/provider and hand their observations to this package as plain values.
package lbtest

import "time"

// HealthEvent records a backend health state transition observed from the cloud
// load balancer's health API.
type HealthEvent struct {
	Timestamp  time.Time
	TargetID   string
	TargetPort int32
	State      string
	PrevState  string
	Reason     string
}

// RequestRecord captures a single HTTP request through the load balancer,
// including connection-level timing from httptrace and server-reported state
// headers.
type RequestRecord struct {
	Timestamp       time.Time
	TargetIP        string
	TCPDialDuration time.Duration
	HTTPStatus      int
	ServerState     string
	ServerID        string
	ServerStartTime string
	FirstReadyzTime string
	IsNonReadyReq   bool
	Error           string
}

// TargetSnapshot captures the full backend-pool health state at a single poll
// instant. Used for the per-second timeline output.
type TargetSnapshot struct {
	Timestamp      time.Time
	HealthyCount   int
	UnhealthyCount int
	InitialCount   int
	DrainingCount  int
	Targets        map[string]string // targetID -> health state
}

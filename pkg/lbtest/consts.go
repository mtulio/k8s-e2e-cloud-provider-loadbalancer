package lbtest

import "time"

const (
	// HealthserverPort is the port the backend agent binds on the node IP via
	// hostNetwork. Chosen to avoid conflicts with existing services on
	// control-plane nodes (verified via netstat). Echoes 6443 (KAS port).
	HealthserverPort = 19443

	// AggregatorPort is the port the aggregator listens on (worker node).
	AggregatorPort = 8090

	// ClientPort is the port the in-cluster client serves metrics/records on.
	ClientPort = 8080

	// KASShutdownDelay matches the kube-apiserver shutdown-delay-duration (135s
	// graceful + margin), simulating how long the API server keeps serving after
	// /readyz→503 before the process exits. The cluster default is 135s; the
	// margin covers health-check propagation.
	KASShutdownDelay = 192 * time.Second

	// DefaultClientInterval controls how often each worker sends requests
	// through the load balancer. Each worker fires independently on its own
	// ticker. With DisableKeepAlives (new TCP per request), each worker creates
	// one outbound connection at a time. Too many workers with short intervals
	// can exhaust ephemeral ports and starve API calls. With the in-cluster
	// client (~1-5ms RTT to the load balancer), higher concurrency is safe.
	// 16 workers at 50ms = ~320 req/s at 1ms RTT, ~160 req/s at 5ms RTT. Port
	// exhaustion is not a concern because the client runs inside the cluster on
	// a worker node, not from an external machine competing with API calls.
	DefaultClientInterval = 50 * time.Millisecond
	DefaultClientWorkers  = 16
)

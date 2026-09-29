package aws

// KASPatch is the set of load-balancer and target-group attributes a scenario puts
// under test. It is named for its origin: the values that make an SDK-created NLB
// behave like the kube-apiserver's NLB, which is the configuration OCPBUGS-86789 is
// about. Scenarios vary these to ask "is there any setting that closes the gap?".
//
// The answer so far, from the v27 matrix, is no.
//
// TODO(v28 Phase 2): this becomes the provider-neutral TuningProfile, and the
// attribute-name mapping stays here.
type KASPatch struct {
	// LBCrossZoneEnabled sets load_balancing.cross_zone.enabled on the load balancer.
	// Must be true to match a real control-plane LB — see v26. Results taken with
	// this off are not comparable with results taken with it on.
	LBCrossZoneEnabled bool

	// TGDeregDelayTimeoutSec sets deregistration_delay.timeout_seconds.
	TGDeregDelayTimeoutSec int

	// TGDeregConnectTermEnabled sets deregistration_delay.connection_termination.enabled.
	TGDeregConnectTermEnabled bool

	// TGPreserveClientIPEnabled sets preserve_client_ip.enabled. With this on, the
	// load balancer's flow hashing makes a single client sticky to one target, which
	// under-measures routing spread — see v21.
	TGPreserveClientIPEnabled bool

	// TGHealthStateUnhealthyConnTermEnabled sets
	// target_health_state.unhealthy.connection_termination.enabled. The kube-apiserver
	// target group sets this false, so the LB does not immediately cut connections to
	// an unhealthy target (the AWS default is true).
	TGHealthStateUnhealthyConnTermEnabled bool

	// TGHealthStateUnhealthyDrainIntervalSec sets
	// target_health_state.unhealthy.draining_interval_seconds. The kube-apiserver
	// target group uses 300s (the AWS default is 0).
	TGHealthStateUnhealthyDrainIntervalSec int
}

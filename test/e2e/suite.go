// Package e2e holds the Ginkgo specs. It is the only package that knows about
// scenarios; the measurement engine lives in pkg/lbtest and everything
// cloud-specific in pkg/provider/<cloud>.
package e2e

import (
	"os"
	"time"

	. "github.com/onsi/ginkgo/v2"
	"k8s.io/kubernetes/test/e2e/framework"
	admissionapi "k8s.io/pod-security-admission/api"
)

const (
	// envHealthAgentImage is the container image for the unified workload binary
	// (lb-health-agent). Used for all three roles (serve, client, aggregator).
	envHealthAgentImage = "LB_HEALTH_AGENT_IMAGE"

	// envHealthAgentImageLegacy is the name the same variable had while this
	// suite lived in cluster-cloud-controller-manager-operator. Honoured as a
	// fallback so existing run scripts keep working.
	envHealthAgentImageLegacy = "HEALTHSERVER_IMAGE"

	// healthTransitionTestPrefix is the Describe text every spec name starts
	// with. Run commands and hack/aggregate-results.py both match on it, so
	// changing it is a breaking change for the tooling and the docs.
	healthTransitionTestPrefix = "[cloud-provider-lb-e2e] health-transition"

	// postHealthyObserve is how long we continue observing after all targets
	// become healthy (both initial setup and post-restart). 90s gives enough
	// time to confirm stable routing while keeping test duration reasonable.
	postHealthyObserve = 90 * time.Second

	// shutdownDrainObserve90sec is how long we wait after the backend pool
	// reports unhealthy before triggering the in-place container restart (ctl).
	// Allows the load balancer to finish routing to the draining target (t7)
	// before TCP goes down briefly. 90s is the legacy timing, and v25 showed it
	// is a propagation lottery rather than a reliable repro.
	shutdownDrainObserve90sec = 90 * time.Second

	// shutdownDrainObserve30sec — validated primary drain (~55s to TCP up after
	// t5). This is the variant that reproduces OCPBUGS-86789 reliably.
	shutdownDrainObserve30sec = 30 * time.Second

	// Additional drain durations for the propagation sweep.
	shutdownDrainObserve15sec  = 15 * time.Second
	shutdownDrainObserve60sec  = 60 * time.Second
	shutdownDrainObserve129sec = 129 * time.Second // kube-apiserver shutdown-delay-duration
	shutdownDrainObserve150sec = 150 * time.Second
	shutdownDrainObserve180sec = 180 * time.Second
	shutdownDrainObserve210sec = 210 * time.Second
	shutdownDrainObserve240sec = 240 * time.Second
	shutdownDrainObserve300sec = 300 * time.Second
	shutdownDrainObserve600sec = 600 * time.Second
)

var _ = Describe(healthTransitionTestPrefix, func() {
	f := framework.NewDefaultFramework("cloud-provider-lb")
	f.NamespacePodSecurityEnforceLevel = admissionapi.LevelPrivileged

	// Scenarios live in their own files and register themselves here, so the
	// Describe body stays a table of contents rather than a 2,400-line closure.
	registerKASTLSCtlDrainSweep(f)
	registerKASPatchMatrix(f)
})

// healthAgentImage returns the workload image, honouring the legacy variable
// name. Empty means the caller should Skip.
func healthAgentImage() string {
	if img := os.Getenv(envHealthAgentImage); img != "" {
		return img
	}
	return os.Getenv(envHealthAgentImageLegacy)
}

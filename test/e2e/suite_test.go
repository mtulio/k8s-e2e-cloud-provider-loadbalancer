package e2e

import (
	"fmt"
	"os"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/mtulio/k8s-e2e-cloud-provider-loadbalancer/pkg/clientutil"
)

// TestMain wires the e2e framework so the suite runs under plain `go test`,
// with no openshift-tests or OTE binary involved:
//
//	KUBECONFIG=… LB_HEALTH_AGENT_IMAGE=… \
//	  go test ./test/e2e -timeout 90m -args -ginkgo.focus='drain 30s'
//
// With -ginkgo.dry-run it enumerates specs offline — no kubeconfig, no cluster,
// no network. That is the cheap check that every scenario still builds a valid
// spec tree, and it runs anywhere.
func TestMain(m *testing.M) {
	if clientutil.SpecDiscoveryOnly(os.Args) {
		clientutil.InitFrameworkOffline()
		os.Exit(m.Run())
	}

	if err := clientutil.InitFramework(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize test framework: %v\n", err)
		os.Exit(1)
	}
	if err := clientutil.InitFrameworkForRun(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize test run: %v\n", err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func TestE2E(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "cloud-provider-lb-e2e")
}

package clientutil

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
	corev1 "k8s.io/api/core/v1"
	kclientset "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/kubernetes/test/e2e/framework"
)

// testContext is the global framework test context.
var testContext = &framework.TestContext

// RegionFromEnv returns the AWS region from the environment, validating that the
// value looks like a real region. CI frequently exports a lease identifier
// rather than a region in these variables, so an unrecognised value is ignored
// and the cluster's Infrastructure object is consulted instead.
//
// TODO(v29): provider-specific; moves behind the provider seam once a second
// provider exists.
func RegionFromEnv() string {
	for _, env := range []string{"LEASED_RESOURCE", "AWS_REGION", "AWS_DEFAULT_REGION"} {
		if v := os.Getenv(env); AWSRegionPattern.MatchString(v) {
			log.Infof("Using region from %s: %s", env, v)
			if err := os.Setenv("AWS_REGION", v); err != nil {
				log.Warnf("Failed to set AWS_REGION from %s: %v", env, err)
				return ""
			}
			return v
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	region, err := GetRegionFromInfrastructure(ctx)
	if err != nil {
		log.Warnf("Failed to get region from Infrastructure: %v", err)
		return ""
	}
	log.Infof("Using region from Infrastructure object: %s", region)
	if err := os.Setenv("AWS_REGION", region); err != nil {
		log.Warnf("Failed to set AWS_REGION from Infrastructure: %v", err)
		return ""
	}
	return region
}

// setTestContextDefaults fills in the parts of the framework test context that
// do not depend on a cluster. Shared by the online and offline paths.
func setTestContextDefaults() {
	// "local" is what openshift-tests-extension supports here; the suite does
	// not use provider-specific framework helpers.
	testContext.Provider = "local"

	testContext.KubectlPath = "kubectl"
	testContext.DeleteNamespace = os.Getenv("DELETE_NAMESPACE") != "false"
	testContext.AllowedNotReadyNodes = -1
	testContext.MinStartupPods = -1
	testContext.MaxNodesToGather = 0
	testContext.VerifyServiceAccount = true
	testContext.DumpLogsOnFailure = true

	// "debian" is assumed when unset, which is wrong for the node images this
	// suite runs against.
	testContext.NodeOSDistro = "custom"
	testContext.MasterOSDistro = "custom"
}

// InitFramework configures the e2e framework test context for a real run. It is
// what lets the suite run outside `openshift-tests`, and it is shared by both
// entry points: the OTE binary (cmd/lb-e2e-tests-ext) and plain
// `go test ./test/e2e`.
//
// It must be called exactly once, before Ginkgo builds the spec tree —
// framework.AfterReadingAllFlags cannot be called twice ("cannot clone suite
// after tree has been built"). For spec discovery, call InitFrameworkOffline
// instead; calling both is the "cannot clone suite" bug.
func InitFramework() error {
	if len(os.Getenv("KUBECONFIG")) == 0 {
		return fmt.Errorf("KUBECONFIG is empty. Set the KUBECONFIG environment variable")
	}

	setTestContextDefaults()
	testContext.KubeConfig = os.Getenv("KUBECONFIG")

	if region := RegionFromEnv(); len(region) > 0 {
		testContext.CloudConfig = framework.CloudConfig{Region: region}
	}

	clientConfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{
			ExplicitPath: testContext.KubeConfig,
		},
		&clientcmd.ConfigOverrides{},
	)
	cfg, err := clientConfig.ClientConfig()
	if err != nil {
		return fmt.Errorf("failed to get client config: %w", err)
	}
	testContext.Host = cfg.Host

	framework.AfterReadingAllFlags(testContext)

	return nil
}

// InitFrameworkOffline configures just enough of the framework to build the
// Ginkgo spec tree, with no kubeconfig and no network.
//
// Spec names are plain strings assembled when the tree is built, so listing
// them should not require a cluster — and does not: framework.AfterReadingAllFlags
// falls back to a default host when no kubeconfig is set. Use this for
// --dry-run and for the extension's list/info commands. Anything that actually
// touches a cluster will fail, which is the point.
func InitFrameworkOffline() {
	setTestContextDefaults()

	// Deliberately not set: KubeConfig and CloudConfig.Region. Resolving the
	// region means an API call to the cluster's Infrastructure object, and
	// discovery must not depend on one.

	// Host is set to a reserved-TLD placeholder for two reasons. It short-circuits
	// framework.AfterReadingAllFlags' "no kubeconfig" branch, which probes for an
	// in-cluster config and then logs a warning — on stdout, which would corrupt
	// `list -o names` for anything parsing it. And it replaces that branch's
	// fallback of 127.0.0.1:6443, which on a developer machine running kind or
	// minikube is a real cluster that discovery has no business reaching.
	// RFC 2606 guarantees .invalid never resolves, so a stray dial fails loudly.
	testContext.Host = "https://spec-discovery.invalid:6443"

	framework.AfterReadingAllFlags(testContext)
}

// SpecDiscoveryOnly reports whether this process was asked only to enumerate
// specs rather than run them, in which case the framework can be initialised
// offline. It recognises Ginkgo's --dry-run in any of its spellings, and the
// extension subcommands that do not execute tests.
func SpecDiscoveryOnly(args []string) bool {
	discoveryOnlyCommands := map[string]bool{
		"list":        true,
		"list-suites": true,
		"info":        true,
		"images":      true,
		"help":        true,
	}

	for i, arg := range args {
		if i == 1 && discoveryOnlyCommands[arg] {
			return true
		}

		flag := strings.TrimLeft(arg, "-")
		name, value, hasValue := strings.Cut(flag, "=")
		if name != "ginkgo.dry-run" && name != "dry-run" {
			continue
		}
		// `-ginkgo.dry-run` and `-ginkgo.dry-run=true` mean yes;
		// `-ginkgo.dry-run=false` means no.
		if !hasValue || value != "false" {
			return true
		}
	}
	return false
}

// InitFrameworkForRun does the per-run setup: artifact/report directories and
// the namespace factory. Safe to call once per test process, after InitFramework.
func InitFrameworkForRun() error {
	if ad := os.Getenv("ARTIFACT_DIR"); len(strings.TrimSpace(ad)) == 0 {
		if err := os.Setenv("ARTIFACT_DIR", filepath.Join(os.TempDir(), "artifacts")); err != nil {
			return fmt.Errorf("unable to set ARTIFACT_DIR: %w", err)
		}
	}

	if testDir := strings.TrimSpace(os.Getenv("TEST_JUNIT_DIR")); testDir != "" {
		testContext.ReportDir = testDir
	}

	testContext.CreateTestingNS = func(ctx context.Context, baseName string, c kclientset.Interface, labels map[string]string) (*corev1.Namespace, error) {
		return framework.CreateTestingNS(ctx, baseName, c, labels)
	}

	return nil
}

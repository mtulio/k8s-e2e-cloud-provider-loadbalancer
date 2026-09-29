// Package clientutil holds the small amount of cluster plumbing the suite needs:
// API clients, control-plane topology detection, and region discovery.
package clientutil

import (
	"context"
	"fmt"
	"regexp"

	configv1 "github.com/openshift/api/config/v1"
	configv1client "github.com/openshift/client-go/config/clientset/versioned/typed/config/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clientset "k8s.io/client-go/kubernetes"
	"k8s.io/kubernetes/test/e2e/framework"
)

// AWSRegionPattern matches valid AWS region names across all partitions:
// standard (us-east-1), China (cn-northwest-1), GovCloud (us-gov-west-1),
// European Sovereign Cloud (eusc-de-east-1), and ISO/ISOB (us-isob-east-1).
var AWSRegionPattern = regexp.MustCompile(`^[a-z]{2,4}(?:-[a-z0-9]+)+-\d+$`)

// GetOcClient returns an OpenShift config/v1 API client (Infrastructures, FeatureGates, ...).
func GetOcClient(ctx context.Context) (*configv1client.ConfigV1Client, error) {
	restConfig, err := framework.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to load kubeconfig: %w", err)
	}
	configClient, err := configv1client.NewForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to openshift client: %w", err)
	}

	return configClient, nil
}

// GetKubeClient returns a core Kubernetes client (Pods, ConfigMaps, Services, ...).
func GetKubeClient(ctx context.Context) (clientset.Interface, error) {
	restConfig, err := framework.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to load kubeconfig: %w", err)
	}
	cs, err := clientset.NewForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to kube clientset: %w", err)
	}

	return cs, nil
}

// GetRegionFromInfrastructure reads the AWS region from the cluster's
// Infrastructure resource (status.platformStatus.aws.region).
//
// TODO(v29): region discovery is provider-specific and should move behind the
// provider seam once a second provider exists.
func GetRegionFromInfrastructure(ctx context.Context) (string, error) {
	oc, err := GetOcClient(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to create config client: %w", err)
	}
	infra, err := oc.Infrastructures().Get(ctx, "cluster", metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("failed to get Infrastructure: %w", err)
	}
	if infra.Status.PlatformStatus == nil || infra.Status.PlatformStatus.AWS == nil {
		return "", fmt.Errorf("Infrastructure platformStatus.aws is nil")
	}
	region := infra.Status.PlatformStatus.AWS.Region
	if region == "" {
		return "", fmt.Errorf("Infrastructure platformStatus.aws.region is empty")
	}
	return region, nil
}

// IsExternalTopology reports whether the cluster's control plane runs outside the
// cluster (a hosted control plane). These scenarios need in-cluster control-plane
// nodes to place the backend workload on, so they do not apply there.
func IsExternalTopology(ctx context.Context) (bool, error) {
	oc, err := GetOcClient(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to create config client: %w", err)
	}

	infra, err := oc.Infrastructures().Get(ctx, "cluster", metav1.GetOptions{})
	if err != nil {
		return false, fmt.Errorf("failed to get Infrastructure 'cluster': %w", err)
	}

	isExternal := infra.Status.ControlPlaneTopology == configv1.ExternalTopologyMode
	framework.Logf("Cluster control plane topology: %s (external: %v)", infra.Status.ControlPlaneTopology, isExternal)
	return isExternal, nil
}

package e2e

import (
	"context"
	"fmt"
	"strings"
	"time"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	. "github.com/onsi/ginkgo/v2"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	clientset "k8s.io/client-go/kubernetes"
	"k8s.io/kubernetes/test/e2e/framework"

	"github.com/mtulio/k8s-e2e-cloud-provider-loadbalancer/pkg/clientutil"
	"github.com/mtulio/k8s-e2e-cloud-provider-loadbalancer/pkg/lbtest"
	awsprovider "github.com/mtulio/k8s-e2e-cloud-provider-loadbalancer/pkg/provider/aws"
)

// setupHealthTransition creates the healthserver Deployment and NLB Service,
// discovers the TG, fetches TG config, and waits for ALL TG targets to be
// healthy before returning. Pods are scheduled on master/control-plane nodes
// to match KAS topology. The NLB targets only master nodes via the
// target-node-labels annotation. Cross-zone load balancing is enabled.
func setupHealthTransition(
	ctx context.Context,
	cs clientset.Interface,
	ns *v1.Namespace,
	deployName, svcName, image string,
	replicas int32,
	startupDelay time.Duration,
) (lbDNS string, observer *awsprovider.Observer, cfg lbtest.ServiceConfig, setupTimes lbtest.TransitionTimeline, clientPodName string) {

	// Deploy the aggregator first — servers and client will connect to it.
	// The aggregator runs on a worker node with normal networking.
	By("deploying aggregator pod + service on worker node")
	aggregatorURL := lbtest.DeployAggregator(ctx, cs, ns.Name, image)
	framework.Logf("[aggregator] ready at %s", aggregatorURL)

	// Grant the default SA in this namespace permission to use hostNetwork
	// via the OpenShift hostnetwork-v2 SCC. Required because the healthserver
	// pod uses hostNetwork: true to match KAS static pod behavior.
	By("granting privileged SCC to default service account")
	lbtest.GrantHostNetworkSCC(ctx, cs, ns.Name)

	// t0: deployment created — pods begin scheduling on master nodes
	By("creating healthserver Deployment (scheduled on master nodes, hostNetwork)")
	deploy := lbtest.BuildHealthserverDeployment(ns.Name, deployName, replicas, startupDelay, image, aggregatorURL)
	setupTimes.T0 = time.Now()
	_, err := cs.AppsV1().Deployments(ns.Name).Create(ctx, deploy, metav1.CreateOptions{})
	framework.ExpectNoError(err, "create deployment")

	By("creating NLB Service (master-only targets, cross-zone, /readyz HC)")
	svc := lbtest.BuildHealthTransitionService(ns.Name, svcName, deployName)
	_, err = cs.CoreV1().Services(ns.Name).Create(ctx, svc, metav1.CreateOptions{})
	framework.ExpectNoError(err, "create service")
	cfg.ServiceAnnotations = svc.Annotations

	// Populate environment summary from the cluster's Infrastructure resource
	cfg.Platform = "AWS"
	if region, rErr := clientutil.GetRegionFromInfrastructure(ctx); rErr == nil {
		cfg.Region = region
	}
	if isExternal, tErr := clientutil.IsExternalTopology(ctx); tErr == nil {
		if isExternal {
			cfg.Topology = "External (HyperShift)"
		} else {
			cfg.Topology = "HighlyAvailable"
		}
	}

	DeferCleanup(func(cleanupCtx context.Context) {
		framework.Logf("cleaning up health transition resources")
		// Clean up all pods/deployments/services created by the test.
		// Order: delete NLB service first (triggers LB deletion), then
		// pods, then wait for LB to be fully removed from AWS.
		_ = cs.CoreV1().Services(ns.Name).Delete(cleanupCtx, svcName, metav1.DeleteOptions{})
		_ = cs.AppsV1().Deployments(ns.Name).Delete(cleanupCtx, deployName, metav1.DeleteOptions{})
		_ = cs.CoreV1().Pods(ns.Name).Delete(cleanupCtx, "healthtest-aggregator", metav1.DeleteOptions{})
		_ = cs.CoreV1().Services(ns.Name).Delete(cleanupCtx, "healthtest-aggregator", metav1.DeleteOptions{})
		_ = cs.CoreV1().Pods(ns.Name).Delete(cleanupCtx, "healthtest-client", metav1.DeleteOptions{})
		if lbDNS != "" {
			awsprovider.WaitForLBDeletion(cleanupCtx, lbDNS)
		}
	})

	By("waiting for Deployment rollout")
	err = wait.PollUntilContextTimeout(ctx, 5*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		d, err := cs.AppsV1().Deployments(ns.Name).Get(ctx, deployName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		framework.Logf("deployment ready replicas: %d/%d", d.Status.ReadyReplicas, replicas)
		return d.Status.ReadyReplicas >= replicas, nil
	})
	framework.ExpectNoError(err, "deployment rollout")
	// t1: all pods running (startup-delay may still be in progress)
	setupTimes.T1 = time.Now()

	By("waiting for NLB provisioning")
	err = wait.PollUntilContextTimeout(ctx, 10*time.Second, 10*time.Minute, true, func(ctx context.Context) (bool, error) {
		s, err := cs.CoreV1().Services(ns.Name).Get(ctx, svcName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		if len(s.Status.LoadBalancer.Ingress) > 0 {
			lbDNS = s.Status.LoadBalancer.Ingress[0].Hostname
			return lbDNS != "", nil
		}
		return false, nil
	})
	framework.ExpectNoError(err, "NLB provisioning")
	// t2: NLB provisioned, DNS assigned
	setupTimes.T2 = time.Now()
	cfg.LBDNS = lbDNS

	By("discovering NLB and target group in AWS")
	elbClient, err := awsprovider.NewELBv2Client(ctx)
	framework.ExpectNoError(err, "create ELB client")

	foundLB, err := awsprovider.GetLoadBalancerFromDNSName(ctx, elbClient, lbDNS)
	framework.ExpectNoError(err, "find NLB")
	cfg.LBARN = awssdk.ToString(foundLB.LoadBalancerArn)

	observer = awsprovider.NewObserver(elbClient, 1*time.Second)
	err = observer.DiscoverTargetGroup(ctx, cfg.LBARN)
	framework.ExpectNoError(err, "discover target group")
	cfg.TGARN = observer.TargetGroupARN()
	cfg.TGTargetType = observer.TargetType()

	// Wait for ALL registered TG targets to be healthy (not just N replicas).
	// With master-only node targeting, this should be exactly 3 targets.
	// Previously we waited for minHealthy=replicas which could pass with
	// worker-node targets while master-node targets were still "initial".
	By("waiting for ALL TG targets to become healthy")
	err = waitForAllTGTargetsHealthy(ctx, observer, 10*time.Minute)
	framework.ExpectNoError(err, "all TG targets healthy")
	// t3: all TG targets healthy — HC passed and propagated through the LB data plane
	setupTimes.T3 = time.Now()

	// Deploy in-cluster client on a worker node. The client sends requests
	// to the NLB with ~1ms RTT (vs ~430ms from external), achieving much
	// higher throughput for better detection coverage.
	By("deploying in-cluster client on worker node")
	clientPodName = lbtest.DeployInClusterClient(ctx, cs, ns.Name, image, lbDNS, aggregatorURL,
		lbtest.DefaultClientWorkers, lbtest.DefaultClientInterval)

	return lbDNS, observer, cfg, setupTimes, clientPodName
}

// setupHealthTransitionCLB creates the same infrastructure as setupHealthTransition
// but uses a Classic Load Balancer instead of NLB. The CLB observer uses the
// ELB v1 DescribeInstanceHealth API. Everything else (healthserver deployment,
// aggregator, in-cluster client) is identical.
func setupHealthTransitionCLB(
	ctx context.Context,
	cs clientset.Interface,
	ns *v1.Namespace,
	deployName, svcName, image string,
	replicas int32,
	startupDelay time.Duration,
) (lbDNS string, clbObserver *awsprovider.CLBObserver, cfg lbtest.ServiceConfig, setupTimes lbtest.TransitionTimeline, clientPodName string) {

	// Deploy aggregator first
	By("deploying aggregator pod + service on worker node")
	aggregatorURL := lbtest.DeployAggregator(ctx, cs, ns.Name, image)
	framework.Logf("[aggregator] ready at %s", aggregatorURL)

	// SCC for hostNetwork
	By("granting privileged SCC to default service account")
	lbtest.GrantHostNetworkSCC(ctx, cs, ns.Name)

	// Healthserver deployment (same as NLB)
	By("creating healthserver Deployment (scheduled on master nodes, hostNetwork)")
	deploy := lbtest.BuildHealthserverDeployment(ns.Name, deployName, replicas, startupDelay, image, aggregatorURL)
	setupTimes.T0 = time.Now()
	_, err := cs.AppsV1().Deployments(ns.Name).Create(ctx, deploy, metav1.CreateOptions{})
	framework.ExpectNoError(err, "create deployment")

	// CLB Service (no nlb annotation = CLB default)
	By("creating CLB Service (master-only targets, cross-zone, /readyz HC)")
	svc := lbtest.BuildHealthTransitionServiceCLB(ns.Name, svcName, deployName)
	_, err = cs.CoreV1().Services(ns.Name).Create(ctx, svc, metav1.CreateOptions{})
	framework.ExpectNoError(err, "create CLB service")
	cfg.ServiceAnnotations = svc.Annotations

	cfg.Platform = "AWS"
	if region, rErr := clientutil.GetRegionFromInfrastructure(ctx); rErr == nil {
		cfg.Region = region
	}
	if isExternal, tErr := clientutil.IsExternalTopology(ctx); tErr == nil {
		if isExternal {
			cfg.Topology = "External (HyperShift)"
		} else {
			cfg.Topology = "HighlyAvailable"
		}
	}

	DeferCleanup(func(cleanupCtx context.Context) {
		framework.Logf("cleaning up CLB health transition resources")
		_ = cs.CoreV1().Services(ns.Name).Delete(cleanupCtx, svcName, metav1.DeleteOptions{})
		_ = cs.AppsV1().Deployments(ns.Name).Delete(cleanupCtx, deployName, metav1.DeleteOptions{})
		_ = cs.CoreV1().Pods(ns.Name).Delete(cleanupCtx, "healthtest-aggregator", metav1.DeleteOptions{})
		_ = cs.CoreV1().Services(ns.Name).Delete(cleanupCtx, "healthtest-aggregator", metav1.DeleteOptions{})
		_ = cs.CoreV1().Pods(ns.Name).Delete(cleanupCtx, "healthtest-client", metav1.DeleteOptions{})
		if lbDNS != "" {
			// CLB deletion is handled by cloud-provider-aws when the Service is deleted
			awsprovider.WaitForLBDeletion(cleanupCtx, lbDNS)
		}
	})

	// Wait for deployment
	By("waiting for Deployment rollout")
	err = wait.PollUntilContextTimeout(ctx, 5*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		d, err := cs.AppsV1().Deployments(ns.Name).Get(ctx, deployName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		framework.Logf("deployment ready replicas: %d/%d", d.Status.ReadyReplicas, replicas)
		return d.Status.ReadyReplicas >= replicas, nil
	})
	framework.ExpectNoError(err, "deployment rollout")
	setupTimes.T1 = time.Now()

	// Wait for CLB provisioning
	By("waiting for CLB provisioning")
	err = wait.PollUntilContextTimeout(ctx, 10*time.Second, 10*time.Minute, true, func(ctx context.Context) (bool, error) {
		s, err := cs.CoreV1().Services(ns.Name).Get(ctx, svcName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		if len(s.Status.LoadBalancer.Ingress) > 0 {
			lbDNS = s.Status.LoadBalancer.Ingress[0].Hostname
			return lbDNS != "", nil
		}
		return false, nil
	})
	framework.ExpectNoError(err, "CLB provisioning")
	setupTimes.T2 = time.Now()
	cfg.LBDNS = lbDNS

	// Discover CLB by DNS name
	By("discovering CLB by DNS name")
	elbClient, err := awsprovider.NewCLBClient(ctx)
	framework.ExpectNoError(err, "create CLB client")

	lbName, err := awsprovider.GetCLBByDNSNameWithRetry(ctx, elbClient, lbDNS)
	framework.ExpectNoError(err, "find CLB")
	cfg.LBARN = lbName // CLB uses name, not ARN
	cfg.TGTargetType = "instance (CLB)"

	// Create CLB observer
	clbObserver = awsprovider.NewCLBObserver(elbClient, lbName, 1*time.Second)

	// Wait for all instances healthy
	By("waiting for ALL CLB instances to become healthy")
	err = wait.PollUntilContextTimeout(ctx, 5*time.Second, 10*time.Minute, true, func(ctx context.Context) (bool, error) {
		snap, pollErr := clbObserver.PollOnce(ctx)
		if pollErr != nil {
			return false, nil
		}
		total := snap.HealthyCount + snap.UnhealthyCount + snap.InitialCount
		allHealthy := total > 0 && snap.UnhealthyCount == 0 && snap.InitialCount == 0
		if time.Now().Second()%10 == 0 {
			var details []string
			for id, state := range snap.Targets {
				details = append(details, fmt.Sprintf("%s=%s", id, state))
			}
			framework.Logf("[clb-wait] healthy=%d unhealthy=%d initial=%d total=%d | %s",
				snap.HealthyCount, snap.UnhealthyCount, snap.InitialCount, total,
				strings.Join(details, ", "))
		}
		if allHealthy {
			framework.Logf("[clb-wait] all %d instances healthy", snap.HealthyCount)
		}
		return allHealthy, nil
	})
	framework.ExpectNoError(err, "all CLB instances healthy")
	setupTimes.T3 = time.Now()

	// Deploy in-cluster client
	By("deploying in-cluster client on worker node")
	clientPodName = lbtest.DeployInClusterClient(ctx, cs, ns.Name, image, lbDNS, aggregatorURL,
		lbtest.DefaultClientWorkers, lbtest.DefaultClientInterval)

	return lbDNS, clbObserver, cfg, setupTimes, clientPodName
}

// waitForAllTGTargetsHealthy polls DescribeTargetHealth directly (via
// observer.PollOnce) until every registered target reports healthy.
// Logs per-target state every 10s so the operator can see convergence.
// This works both during setup (observer not started) and during the test
// (observer running — PollOnce is independent of the background loop).
func waitForAllTGTargetsHealthy(ctx context.Context, observer *awsprovider.Observer, timeout time.Duration) error {
	lastLog := time.Time{}
	return wait.PollUntilContextTimeout(ctx, 5*time.Second, timeout, true, func(ctx context.Context) (bool, error) {
		snap, err := observer.PollOnce(ctx)
		if err != nil {
			framework.Logf("[tg-wait] poll error: %v", err)
			return false, nil
		}

		total := snap.HealthyCount + snap.UnhealthyCount + snap.InitialCount + snap.DrainingCount
		allHealthy := total > 0 && snap.UnhealthyCount == 0 && snap.InitialCount == 0 && snap.DrainingCount == 0

		// Log every 10s or on state change, showing per-target detail
		if time.Since(lastLog) >= 10*time.Second || allHealthy {
			var details []string
			for id, state := range snap.Targets {
				details = append(details, fmt.Sprintf("%s=%s", id, state))
			}
			framework.Logf("[tg-wait] healthy=%d unhealthy=%d initial=%d total=%d | %s",
				snap.HealthyCount, snap.UnhealthyCount, snap.InitialCount, total,
				strings.Join(details, ", "))
			lastLog = time.Now()
		}

		if allHealthy {
			framework.Logf("[tg-wait] all %d targets healthy", snap.HealthyCount)
		}
		return allHealthy, nil
	})
}

// waitForTGUnhealthy blocks until at least one TG target reports unhealthy.
// This ensures the NLB HC has detected the failure before we start waiting
// for recovery. Without this, waitForAllTGTargetsHealthy may return
// immediately if called before the HC threshold is met.
func waitForTGUnhealthy(ctx context.Context, observer *awsprovider.Observer, timeout time.Duration) {
	_ = wait.PollUntilContextTimeout(ctx, 2*time.Second, timeout, true, func(ctx context.Context) (bool, error) {
		snap, err := observer.PollOnce(ctx)
		if err != nil {
			return false, nil
		}
		if snap.UnhealthyCount > 0 {
			framework.Logf("[tg-wait] detected %d unhealthy target(s)", snap.UnhealthyCount)
			return true, nil
		}
		return false, nil
	})
}

// waitForCLBUnhealthy blocks until at least one CLB instance reports OutOfService.
func waitForCLBUnhealthy(ctx context.Context, observer *awsprovider.CLBObserver, timeout time.Duration) {
	_ = wait.PollUntilContextTimeout(ctx, 2*time.Second, timeout, true, func(ctx context.Context) (bool, error) {
		snap, err := observer.PollOnce(ctx)
		if err != nil {
			return false, nil
		}
		if snap.UnhealthyCount > 0 {
			framework.Logf("[clb-wait] detected %d unhealthy instance(s)", snap.UnhealthyCount)
			return true, nil
		}
		return false, nil
	})
}

// startTGSnapshotPusher starts a goroutine that pushes TG health snapshots
// to the aggregator every 2 seconds. This runs the observer's PollOnce and
// sends the result to the aggregator so all TG state changes are captured
// in the aggregator's timeline. Returns a cancel function to stop the goroutine.
func startTGSnapshotPusher(ctx context.Context, cs clientset.Interface, namespace string, observer *awsprovider.Observer) context.CancelFunc {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				snap, err := observer.PollOnce(ctx)
				if err != nil {
					continue
				}
				lbtest.PushSnapshotToAggregator(ctx, cs, namespace, snap)
			}
		}
	}()
	return cancel
}

// startCLBSnapshotPusher pushes CLB health snapshots to the aggregator every 2s.
func startCLBSnapshotPusher(ctx context.Context, cs clientset.Interface, namespace string, observer *awsprovider.CLBObserver) context.CancelFunc {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				snap, err := observer.PollOnce(ctx)
				if err != nil {
					continue
				}
				lbtest.PushSnapshotToAggregator(ctx, cs, namespace, snap)
			}
		}
	}()
	return cancel
}

// populateAWSReportConfig fills cfg.AWS* slices from ELBv2/EC2 Describe* APIs.
// Called at report time so the dump reflects live AWS state (including post-test
// ModifyTargetGroupAttributes such as CAPA or KAS attrs).
func populateAWSReportConfig(ctx context.Context, cfg *lbtest.ServiceConfig) {
	if cfg.LBARN == "" || !strings.HasPrefix(cfg.LBARN, "arn:aws:elasticloadbalancing") {
		return
	}

	elbClient, err := awsprovider.NewELBv2Client(ctx)
	if err != nil {
		framework.Logf("WARNING: populateAWSReportConfig: ELB client: %v", err)
		return
	}

	lbOut, err := elbClient.DescribeLoadBalancers(ctx, &elbv2.DescribeLoadBalancersInput{
		LoadBalancerArns: []string{cfg.LBARN},
	})
	if err != nil || len(lbOut.LoadBalancers) == 0 {
		framework.Logf("WARNING: populateAWSReportConfig: DescribeLoadBalancers: %v", err)
		return
	}
	lb := lbOut.LoadBalancers[0]

	cfg.AWSLoadBalancer = append(cfg.AWSLoadBalancer,
		lbtest.ConfigKV("load_balancer.arn", awssdk.ToString(lb.LoadBalancerArn)),
		lbtest.ConfigKV("load_balancer.dns_name", awssdk.ToString(lb.DNSName)),
		lbtest.ConfigKV("load_balancer.name", awssdk.ToString(lb.LoadBalancerName)),
		lbtest.ConfigKV("load_balancer.type", string(lb.Type)),
		lbtest.ConfigKV("load_balancer.scheme", string(lb.Scheme)),
		lbtest.ConfigKV("load_balancer.ip_address_type", string(lb.IpAddressType)),
		lbtest.ConfigKV("load_balancer.vpc_id", awssdk.ToString(lb.VpcId)),
		lbtest.ConfigKV("load_balancer.state", string(lb.State.Code)),
	)
	if lb.CreatedTime != nil {
		cfg.AWSLoadBalancer = append(cfg.AWSLoadBalancer,
			lbtest.ConfigKV("load_balancer.created_time", lb.CreatedTime.UTC().Format(time.RFC3339)),
		)
	}

	for _, az := range lb.AvailabilityZones {
		zone := awssdk.ToString(az.ZoneName)
		subnetID := awssdk.ToString(az.SubnetId)
		cfg.AWSLoadBalancer = append(cfg.AWSLoadBalancer,
			lbtest.ConfigKV(fmt.Sprintf("load_balancer.availability_zone.%s.subnet_id", zone), subnetID),
		)
		if len(az.LoadBalancerAddresses) > 0 {
			var addrs []string
			for _, addr := range az.LoadBalancerAddresses {
				addrs = append(addrs, awssdk.ToString(addr.IpAddress))
			}
			cfg.AWSLoadBalancer = append(cfg.AWSLoadBalancer,
				lbtest.ConfigKV(fmt.Sprintf("load_balancer.availability_zone.%s.load_balancer_addresses", zone),
					strings.Join(addrs, ",")),
			)
		}
	}

	sgIDs := append([]string(nil), lb.SecurityGroups...)
	if len(sgIDs) > 0 {
		cfg.AWSLoadBalancer = append(cfg.AWSLoadBalancer,
			lbtest.ConfigKV("load_balancer.security_groups", strings.Join(sgIDs, ",")),
		)
	}

	attrOut, err := elbClient.DescribeLoadBalancerAttributes(ctx, &elbv2.DescribeLoadBalancerAttributesInput{
		LoadBalancerArn: awssdk.String(cfg.LBARN),
	})
	if err != nil {
		framework.Logf("WARNING: populateAWSReportConfig: DescribeLoadBalancerAttributes: %v", err)
	} else {
		for _, a := range attrOut.Attributes {
			cfg.AWSLoadBalancerAttrs = append(cfg.AWSLoadBalancerAttrs,
				lbtest.ConfigKV(awssdk.ToString(a.Key), awssdk.ToString(a.Value)),
			)
		}
	}

	tgARN := cfg.TGARN
	if tgARN == "" {
		tgOut, tgErr := elbClient.DescribeTargetGroups(ctx, &elbv2.DescribeTargetGroupsInput{
			LoadBalancerArn: awssdk.String(cfg.LBARN),
		})
		if tgErr != nil || len(tgOut.TargetGroups) == 0 {
			framework.Logf("WARNING: populateAWSReportConfig: discover TG: %v", tgErr)
			return
		}
		tgARN = awssdk.ToString(tgOut.TargetGroups[0].TargetGroupArn)
	}

	tgOut, err := elbClient.DescribeTargetGroups(ctx, &elbv2.DescribeTargetGroupsInput{
		TargetGroupArns: []string{tgARN},
	})
	if err != nil || len(tgOut.TargetGroups) == 0 {
		framework.Logf("WARNING: populateAWSReportConfig: DescribeTargetGroups: %v", err)
	} else {
		tg := tgOut.TargetGroups[0]
		cfg.AWSTargetGroup = append(cfg.AWSTargetGroup,
			lbtest.ConfigKV("target_group.arn", awssdk.ToString(tg.TargetGroupArn)),
			lbtest.ConfigKV("target_group.name", awssdk.ToString(tg.TargetGroupName)),
			lbtest.ConfigKV("target_group.protocol", string(tg.Protocol)),
			lbtest.ConfigKV("target_group.port", fmt.Sprintf("%d", awssdk.ToInt32(tg.Port))),
			lbtest.ConfigKV("target_group.vpc_id", awssdk.ToString(tg.VpcId)),
			lbtest.ConfigKV("target_group.target_type", string(tg.TargetType)),
			lbtest.ConfigKV("target_group.health_check.enabled", fmt.Sprintf("%t", awssdk.ToBool(tg.HealthCheckEnabled))),
			lbtest.ConfigKV("target_group.health_check.protocol", string(tg.HealthCheckProtocol)),
			lbtest.ConfigKV("target_group.health_check.port", awssdk.ToString(tg.HealthCheckPort)),
			lbtest.ConfigKV("target_group.health_check.path", awssdk.ToString(tg.HealthCheckPath)),
			lbtest.ConfigKV("target_group.health_check.interval_seconds", fmt.Sprintf("%d", awssdk.ToInt32(tg.HealthCheckIntervalSeconds))),
			lbtest.ConfigKV("target_group.health_check.healthy_threshold", fmt.Sprintf("%d", awssdk.ToInt32(tg.HealthyThresholdCount))),
			lbtest.ConfigKV("target_group.health_check.unhealthy_threshold", fmt.Sprintf("%d", awssdk.ToInt32(tg.UnhealthyThresholdCount))),
		)
		if tg.Matcher != nil && tg.Matcher.HttpCode != nil {
			cfg.AWSTargetGroup = append(cfg.AWSTargetGroup,
				lbtest.ConfigKV("target_group.health_check.matcher.http_code", awssdk.ToString(tg.Matcher.HttpCode)),
			)
		}
	}

	tgAttrOut, err := elbClient.DescribeTargetGroupAttributes(ctx, &elbv2.DescribeTargetGroupAttributesInput{
		TargetGroupArn: awssdk.String(tgARN),
	})
	if err != nil {
		framework.Logf("WARNING: populateAWSReportConfig: DescribeTargetGroupAttributes: %v", err)
	} else {
		for _, a := range tgAttrOut.Attributes {
			cfg.AWSTargetGroupAttrs = append(cfg.AWSTargetGroupAttrs,
				lbtest.ConfigKV(awssdk.ToString(a.Key), awssdk.ToString(a.Value)),
			)
		}
	}
}

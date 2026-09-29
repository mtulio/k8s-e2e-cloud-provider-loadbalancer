package e2e

import (
	"context"
	"fmt"
	"time"

	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clientset "k8s.io/client-go/kubernetes"
	"k8s.io/kubernetes/test/e2e/framework"

	"github.com/mtulio/k8s-e2e-cloud-provider-loadbalancer/pkg/clientutil"
	"github.com/mtulio/k8s-e2e-cloud-provider-loadbalancer/pkg/lbtest"
	awsprovider "github.com/mtulio/k8s-e2e-cloud-provider-loadbalancer/pkg/provider/aws"
)

// runSDKMultiKasTLSCtlDrainTest runs 5.5-SDK-multi-kas-tls-ctl with a configurable
// post-unhealthy drain before ctl in-place restart.
func runSDKMultiKasTLSCtlDrainTest(
	ctx context.Context,
	f *framework.Framework,
	cs clientset.Interface,
	ns *v1.Namespace,
	drainObserve time.Duration,
	drainLabel string,
	kasPatch *awsprovider.KASPatch,
) {
	image := healthAgentImage()
	if image == "" {
		Skip(fmt.Sprintf("%s not set", envHealthAgentImage))
	}

	var replicas int32
	startupDelay := 60 * time.Second
	shutdownDelay := lbtest.KASShutdownDelay
	deployName := "healthserver"
	clientDSName := "healthtest-client"

	var sdkNLB *awsprovider.SDKManagedNLB
	var sgRuleID string
	var masterSGID string
	DeferCleanup(func(cleanupCtx context.Context) {
		framework.Logf("cleaning up SDK-multi-kas-tls-ctl (drain %s) test resources", drainLabel)
		if sdkNLB != nil {
			elbC, err := awsprovider.NewELBv2Client(cleanupCtx)
			if err == nil {
				ec2C, ec2Err := awsprovider.NewEC2Client(cleanupCtx)
				if ec2Err != nil {
					framework.Logf("WARNING: failed to create EC2 client for NLB cleanup: %v", ec2Err)
				}
				awsprovider.DeleteSDKManagedNLB(cleanupCtx, elbC, ec2C, sdkNLB)
			}
		}
		if sgRuleID != "" && masterSGID != "" {
			ec2C, err := awsprovider.NewEC2Client(cleanupCtx)
			if err == nil {
				awsprovider.RemoveSGIngressRule(cleanupCtx, ec2C, masterSGID, sgRuleID)
			}
		}
		_ = cs.AppsV1().DaemonSets(ns.Name).Delete(cleanupCtx, deployName, metav1.DeleteOptions{})
		_ = cs.AppsV1().DaemonSets(ns.Name).Delete(cleanupCtx, clientDSName, metav1.DeleteOptions{})
		_ = cs.CoreV1().Pods(ns.Name).Delete(cleanupCtx, "healthtest-aggregator", metav1.DeleteOptions{})
		_ = cs.CoreV1().Services(ns.Name).Delete(cleanupCtx, "healthtest-aggregator", metav1.DeleteOptions{})
		_ = cs.CoreV1().ConfigMaps(ns.Name).Delete(cleanupCtx, lbtest.TLSConfigMapName, metav1.DeleteOptions{})
	})

	By("deploying aggregator pod + service on worker node")
	aggregatorURL := lbtest.DeployAggregator(ctx, cs, ns.Name, image)

	By("granting privileged SCC to default service account")
	lbtest.GrantHostNetworkSCC(ctx, cs, ns.Name)

	By("creating TLS cert ConfigMap for healthserver")
	err := lbtest.EnsureTLSConfigMap(ctx, cs, ns.Name)
	framework.ExpectNoError(err, "create TLS configmap")

	By("creating healthserver DaemonSet with TLS (scheduled on master nodes, hostNetwork)")
	ds := lbtest.BuildHealthserverDaemonSetTLS(ns.Name, deployName, startupDelay, image, aggregatorURL)
	var setupTimes lbtest.TransitionTimeline
	setupTimes.T0 = time.Now()
	_, err = cs.AppsV1().DaemonSets(ns.Name).Create(ctx, ds, metav1.CreateOptions{})
	framework.ExpectNoError(err, "create daemonset")

	By("waiting for DaemonSet rollout")
	replicas, err = lbtest.WaitForDaemonSetReady(ctx, cs, ns.Name, deployName, 5*time.Minute)
	framework.ExpectNoError(err, "daemonset rollout")
	setupTimes.T1 = time.Now()

	By("discovering cluster infrastructure (VPC, subnets, master instances, SG)")
	ec2Client, err := awsprovider.NewEC2Client(ctx)
	framework.ExpectNoError(err, "create EC2 client")
	elbClient, err := awsprovider.NewELBv2Client(ctx)
	framework.ExpectNoError(err, "create ELB client")

	infra, err := awsprovider.DiscoverClusterInfra(ctx, cs, ec2Client)
	framework.ExpectNoError(err, "discover cluster infrastructure")

	By(fmt.Sprintf("adding SG inbound rule for TCP %d on master SG %s", lbtest.HealthserverPort, infra.MasterSGID))
	masterSGID = infra.MasterSGID
	sgRuleID, err = awsprovider.AddSGIngressRule(ctx, ec2Client, infra.MasterSGID, int32(lbtest.HealthserverPort))
	framework.ExpectNoError(err, "add SG inbound rule")

	By("creating SDK-managed NLB with instance:19443 targets and HTTPS HC")
	sdkNLB, err = awsprovider.CreateSDKManagedNLB(ctx, elbClient, ec2Client, infra, int32(lbtest.HealthserverPort), kasPatch, awsprovider.SDKNLBCreateOpts{
		HealthCheckProtocol: elbv2types.ProtocolEnumHttps,
	})
	framework.ExpectNoError(err, "create SDK-managed NLB")
	sdkNLB.SGID = masterSGID
	sdkNLB.SGRuleID = sgRuleID
	setupTimes.T2 = time.Now()

	// TODO move set TG before create NLB, after create TG
	By("applying KAS-equivalent TG attributes (conn_term=false, draining=300s, preserve_client_ip=false)")
	err = awsprovider.SetTGKASAttributes(ctx, elbClient, sdkNLB.TGARN, kasPatch)
	framework.ExpectNoError(err, "set KAS TG attributes")

	observer := awsprovider.NewObserver(elbClient, 1*time.Second)
	err = observer.DiscoverTargetGroup(ctx, sdkNLB.NLBARN)
	framework.ExpectNoError(err, "discover target group")

	By("waiting for ALL SDK NLB targets to become healthy")
	err = waitForAllTGTargetsHealthy(ctx, observer, 10*time.Minute)
	framework.ExpectNoError(err, "all SDK NLB targets healthy")
	setupTimes.T3 = time.Now()

	/*
		Generate traffic to the load balancer.
	*/

	By("deploying client DaemonSet on worker nodes (TLS to NLB, one pod per worker)")
	clientPodNames := lbtest.DeployClientDaemonSet(ctx, cs, ns.Name, image, sdkNLB.NLBDNS, aggregatorURL,
		lbtest.DefaultClientWorkers, lbtest.DefaultClientInterval, true)

	svcCfg := lbtest.ServiceConfig{
		LBDNS:        sdkNLB.NLBDNS,
		LBARN:        sdkNLB.NLBARN,
		TGARN:        observer.TargetGroupARN(),
		TGTargetType: observer.TargetType(),
		Platform:     "AWS",
		ServiceAnnotations: map[string]string{
			"sdk-managed":              "true",
			"client-mode":              "multi-client-daemonset",
			"restart-mode":             "ctl-in-place",
			"preserve_client_ip":       "false",
			"connection_termination":   "false",
			"draining_interval":        "300",
			"tls":                      "true",
			"hc-protocol":              "HTTPS",
			"shutdown-drain-observe":   drainObserve.String(),
			"target-port":              fmt.Sprintf("%d", lbtest.HealthserverPort),
			"traffic-port":             fmt.Sprintf("%d", lbtest.HealthserverPort),
			"hc-port":                  fmt.Sprintf("%d", lbtest.HealthserverPort),
			"same-port-traffic-and-hc": "true",
		},
	}
	if region, rErr := clientutil.GetRegionFromInfrastructure(ctx); rErr == nil {
		svcCfg.Region = region
	}
	if isExternal, tErr := clientutil.IsExternalTopology(ctx); tErr == nil {
		if isExternal {
			svcCfg.Topology = "External (HyperShift)"
		} else {
			svcCfg.Topology = "HighlyAvailable"
		}
	}
	observer.Start(ctx)
	stopTGPush := startTGSnapshotPusher(ctx, cs, ns.Name, observer)
	defer func() { stopTGPush(); observer.Stop() }()

	By(fmt.Sprintf("verifying steady state for %s", postHealthyObserve))
	time.Sleep(postHealthyObserve)

	steadyRecords := lbtest.FetchMergedClientRecords(ctx, cs, ns.Name, clientPodNames)
	steadyNonReady := 0
	for _, r := range steadyRecords {
		if r.IsNonReadyReq {
			steadyNonReady++
		}
	}
	// do we really need to fail here when non-zero? Goal is to collect data not fail at this time.
	Expect(steadyNonReady).To(Equal(0), "pre-readyz responses during steady state")

	/*
		START rollout simulation
	*/

	By("listing pods to identify target for rollout simulation")
	pods, err := cs.CoreV1().Pods(ns.Name).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("app=%s", deployName),
	})
	framework.ExpectNoError(err, "list healthserver pods")
	Expect(len(pods.Items)).To(BeNumerically(">=", int(replicas)))

	knownServers := make(map[string]bool)
	for _, p := range pods.Items {
		knownServers[p.Name] = true
	}
	targetPod := pods.Items[0].Name
	targetNode := pods.Items[0].Spec.NodeName

	restartBaseline, err := lbtest.GetContainerRestartCount(ctx, f, ns.Name, targetPod)
	framework.ExpectNoError(err, "read baseline container restart count")

	By("signaling target via ctl readyz-false (t5 — SIGUSR1, single backend)")
	t5 := time.Now()
	err = lbtest.ExecCtl(ctx, f, ns.Name, targetPod, "readyz-false")
	framework.ExpectNoError(err, "ctl readyz-false")

	By("waiting for TG to detect unhealthy target")
	waitForTGUnhealthy(ctx, observer, 3*time.Minute)

	By(fmt.Sprintf("observing shutdown drain for %s before in-place restart", drainObserve))
	time.Sleep(drainObserve)

	By("restarting healthserver in-place via ctl restart (t7.1 — SIGUSR2)")
	t71 := time.Now()
	err = lbtest.ExecCtl(ctx, f, ns.Name, targetPod, "restart")
	framework.ExpectNoError(err, "ctl restart")

	By("waiting for container restart")
	err = lbtest.WaitForContainerRestart(ctx, f, ns.Name, targetPod, restartBaseline)
	framework.ExpectNoError(err, "container restarted")

	By("waiting for restarted target to become healthy")
	err = waitForAllTGTargetsHealthy(ctx, observer, 10*time.Minute)
	framework.ExpectNoError(err, "restarted target healthy")

	/*
		END rollout simulation
	*/

	By(fmt.Sprintf("observing post-recovery traffic for %s", postHealthyObserve))
	time.Sleep(postHealthyObserve)

	/*
		AGGREGATE results
	*/

	allRecords := lbtest.FetchMergedClientRecords(ctx, cs, ns.Name, clientPodNames)
	allEvents := observer.Events()

	tl := lbtest.ComputeTimeline(targetPod, knownServers, t5, t71, allRecords, allEvents, true)
	tl.T0 = setupTimes.T0
	tl.T1 = setupTimes.T1
	tl.T2 = setupTimes.T2
	tl.T3 = setupTimes.T3
	for _, r := range steadyRecords {
		if r.Error == "" && r.HTTPStatus > 0 {
			tl.T4 = r.Timestamp
			break
		}
	}
	tl.TargetPod = targetPod
	tl.TargetNode = targetNode
	tl.NewPod = targetPod

	report := lbtest.BuildReport(fmt.Sprintf(
		"5.5-SDK-multi-kas-tls-ctl drain %s (Multi-Client + KAS TG + TLS + ctl in-place restart / OCPBUGS-86789)",
		drainLabel),
		tl, svcCfg, replicas, startupDelay, shutdownDelay,
		allRecords, allEvents, observer.Snapshots())
	report += lbtest.BuildVerdict55(tl, allRecords)
	framework.Logf("\n%s", report)
}

// ─── Setup helper ───────────────────────────────────────────────────────────

// registerKASTLSCtlDrainSweep declares the primary drain sweep: KAS-equivalent
// target-group attributes, TLS traffic with an HTTPS health check, and a
// ctl-driven in-place container restart. The drain duration is the independent
// variable — it decides whether backend TCP recovery overlaps the load
// balancer's health propagation window, which is what the repro needs.
func registerKASTLSCtlDrainSweep(f *framework.Framework) {
	Context("SDK-managed NLB pre-readyz routing, multi-client KAS-config TLS ctl restart (OCPBUGS-86789)", func() {
		for _, tc := range []struct {
			observe time.Duration
			label   string
		}{
			{shutdownDrainObserve15sec, "15s"},
			{shutdownDrainObserve30sec, "30s"},
			{shutdownDrainObserve60sec, "60s"},
			{shutdownDrainObserve90sec, "90s"},
			{shutdownDrainObserve129sec, "129s"},
			{shutdownDrainObserve150sec, "150s"},
			{shutdownDrainObserve180sec, "180s"},
			{shutdownDrainObserve210sec, "210s"},
			{shutdownDrainObserve240sec, "240s"},
			{shutdownDrainObserve300sec, "300s"},
			{shutdownDrainObserve600sec, "600s"},
		} {
			tc := tc
			It(fmt.Sprintf("should not route to pre-readyz targets "+
				"with KAS TG attributes, TLS traffic, HTTPS HC, ctl-driven in-place container restart, and drain %s", tc.label),
				Label("scenario:5.5-sdk-multi-kas-tls-ctl", "restart:ctl", "lb:nlb", "provider:aws"),
				func(ctx context.Context) {
					// Default KAS configuration; the patch matrix below explores variants.
					runSDKMultiKasTLSCtlDrainTest(ctx, f, f.ClientSet, f.Namespace, tc.observe, tc.label, &awsprovider.KASPatch{
						LBCrossZoneEnabled:                     true,
						TGDeregDelayTimeoutSec:                 300,
						TGDeregConnectTermEnabled:              false,
						TGPreserveClientIPEnabled:              false,
						TGHealthStateUnhealthyConnTermEnabled:  false,
						TGHealthStateUnhealthyDrainIntervalSec: 300,
					})
				})
		}
	})
}

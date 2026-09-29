package e2e

import (
	"context"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	"k8s.io/kubernetes/test/e2e/framework"

	awsprovider "github.com/mtulio/k8s-e2e-cloud-provider-loadbalancer/pkg/provider/aws"
)

// registerKASPatchMatrix declares the v27 tuning matrix: the same scenario as the
// drain sweep, but crossing drain duration with load-balancer / target-group
// attribute profiles. The question it answers is "is there any backend-pool
// setting that closes the gap?" — and the answer, across the whole matrix so
// far, is no.
//
// Results from this matrix are only comparable with each other when cross-zone
// is the same; see the v26 note in docs/implementation-plans/README.md.
func registerKASPatchMatrix(f *framework.Framework) {
	Context("SDK-managed NLB pre-readyz routing, multi-client KAS-patch TLS ctl restart (OCPBUGS-86789)", func() {
		// variant: lower unhealthy draining interval to 30s (300s baseline)
		kPatchDraining30 := awsprovider.KASPatch{
			LBCrossZoneEnabled:                     true,
			TGPreserveClientIPEnabled:              false,
			TGDeregDelayTimeoutSec:                 30,
			TGDeregConnectTermEnabled:              false,
			TGHealthStateUnhealthyDrainIntervalSec: 30,
			TGHealthStateUnhealthyConnTermEnabled:  false,
		}
		// variant: lower unhealthy draining interval to 90s (300s baseline)
		kPatchDraining90 := awsprovider.KASPatch{
			LBCrossZoneEnabled:                     true,
			TGPreserveClientIPEnabled:              false,
			TGDeregDelayTimeoutSec:                 90,
			TGDeregConnectTermEnabled:              false,
			TGHealthStateUnhealthyDrainIntervalSec: 90,
			TGHealthStateUnhealthyConnTermEnabled:  false,
		}
		// variant: disable draining, enable connection termination
		kPatchDrainingDisabled := awsprovider.KASPatch{
			LBCrossZoneEnabled:                     true,
			TGPreserveClientIPEnabled:              false,
			TGDeregDelayTimeoutSec:                 0,
			TGDeregConnectTermEnabled:              true,
			TGHealthStateUnhealthyDrainIntervalSec: 0,
			TGHealthStateUnhealthyConnTermEnabled:  true,
		}

		for _, tc := range []struct {
			observe  time.Duration
			label    string
			kasPatch awsprovider.KASPatch
		}{
			{shutdownDrainObserve30sec, "30s", kPatchDraining30},
			{shutdownDrainObserve30sec, "30s", kPatchDraining90},
			{shutdownDrainObserve30sec, "30s", kPatchDrainingDisabled},
			{shutdownDrainObserve60sec, "60s", kPatchDraining30},
			{shutdownDrainObserve60sec, "60s", kPatchDraining90},
			{shutdownDrainObserve60sec, "60s", kPatchDrainingDisabled},
			{shutdownDrainObserve90sec, "90s", kPatchDraining30},
			{shutdownDrainObserve90sec, "90s", kPatchDraining90},
			{shutdownDrainObserve90sec, "90s", kPatchDrainingDisabled},
			{shutdownDrainObserve129sec, "129s", kPatchDraining30},
			{shutdownDrainObserve129sec, "129s", kPatchDraining90},
			{shutdownDrainObserve129sec, "129s", kPatchDrainingDisabled},
			{shutdownDrainObserve150sec, "150s", kPatchDraining30},
			{shutdownDrainObserve150sec, "150s", kPatchDraining90},
			{shutdownDrainObserve150sec, "150s", kPatchDrainingDisabled},
			{shutdownDrainObserve180sec, "180s", kPatchDraining30},
			{shutdownDrainObserve180sec, "180s", kPatchDraining90},
			{shutdownDrainObserve180sec, "180s", kPatchDrainingDisabled},
			{shutdownDrainObserve210sec, "210s", kPatchDraining30},
			{shutdownDrainObserve210sec, "210s", kPatchDraining90},
			{shutdownDrainObserve210sec, "210s", kPatchDrainingDisabled},
			{shutdownDrainObserve240sec, "240s", kPatchDraining30},
			{shutdownDrainObserve240sec, "240s", kPatchDraining90},
			{shutdownDrainObserve240sec, "240s", kPatchDrainingDisabled},
			{shutdownDrainObserve300sec, "300s", kPatchDraining30},
			{shutdownDrainObserve300sec, "300s", kPatchDraining90},
			{shutdownDrainObserve300sec, "300s", kPatchDrainingDisabled},
		} {
			tc := tc
			It(fmt.Sprintf("should not route to pre-readyz targets "+
				"drain %s, patch "+
				"lbCrossZone=%v "+
				"tgDesDelay=%d "+
				"tgDesConnTerm=%v "+
				"tgPreserveCIP=%v "+
				"tgUnhealthyDelay=%d "+
				"tgUnhealthyConnTerm=%v", tc.label,
				tc.kasPatch.LBCrossZoneEnabled,
				tc.kasPatch.TGDeregDelayTimeoutSec,
				tc.kasPatch.TGDeregConnectTermEnabled,
				tc.kasPatch.TGPreserveClientIPEnabled,
				tc.kasPatch.TGHealthStateUnhealthyDrainIntervalSec,
				tc.kasPatch.TGHealthStateUnhealthyConnTermEnabled,
			),
				Label("scenario:5.5-sdk-multi-kas-tls-ctl-patch", "restart:ctl", "lb:nlb", "provider:aws"),
				func(ctx context.Context) {
					runSDKMultiKasTLSCtlDrainTest(ctx, f, f.ClientSet, f.Namespace, tc.observe, tc.label, &tc.kasPatch)
				})
		}
	})
}

package lbtest

import (
	"context"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/kubernetes/test/e2e/framework"
	e2epod "k8s.io/kubernetes/test/e2e/framework/pod"
)

// agentBinaryPath is where the workload image places the agent binary.
const agentBinaryPath = "/lb-health-agent"

// ExecCtl runs `lb-health-agent ctl <command>` inside the named backend pod.
// Signals are delivered to PID 1 in the pod — never through the load balancer.
//
// This is what makes the in-place restart possible (SIGUSR1 → readyz-false,
// SIGUSR2 → exit → kubelet restart, ~1–2s). A pod delete instead leaves the port
// closed for minutes, which hides the behaviour under test entirely — see the
// v23/v24 finding in docs/implementation-plans/README.md.
func ExecCtl(ctx context.Context, f *framework.Framework, namespace, podName, command string) error {
	stdout, stderr, err := e2epod.ExecCommandInContainerWithFullOutput(
		f, podName, "healthserver",
		agentBinaryPath, "ctl", command,
	)
	if err != nil {
		return fmt.Errorf("ctl %s on pod %s: %w (stdout=%q stderr=%q)", command, podName, err, stdout, stderr)
	}
	framework.Logf("[ctl] %s on pod %s: stdout=%q", command, podName, stdout)
	return nil
}

// GetContainerRestartCount reads the backend container's restart count.
func GetContainerRestartCount(ctx context.Context, f *framework.Framework, namespace, podName string) (int32, error) {
	pod, err := f.ClientSet.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
	if err != nil {
		return 0, err
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name == "healthserver" {
			return cs.RestartCount, nil
		}
	}
	return 0, fmt.Errorf("healthserver container status not found in pod %s", podName)
}

// WaitForContainerRestart waits until the backend container restart count
// increases after `ctl restart` (SIGUSR2 → process exit → kubelet restart).
func WaitForContainerRestart(ctx context.Context, f *framework.Framework, namespace, podName string, baseline int32) error {
	return wait.PollUntilContextTimeout(ctx, 2*time.Second, 3*time.Minute, true, func(ctx context.Context) (bool, error) {
		count, err := GetContainerRestartCount(ctx, f, namespace, podName)
		if err != nil {
			framework.Logf("[ctl] waiting for container restart: %v", err)
			return false, nil
		}
		framework.Logf("[ctl] container restart count: %d (baseline %d)", count, baseline)
		return count > baseline, nil
	})
}

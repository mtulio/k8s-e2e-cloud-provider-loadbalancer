package lbtest

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/wait"
	clientset "k8s.io/client-go/kubernetes"
	"k8s.io/kubernetes/test/e2e/framework"
)

// BuildHealthserverDeployment creates a Deployment spec that schedules pods on
// master/control-plane nodes to match KAS topology. Includes tolerations for
// both master and control-plane taints, and topologySpreadConstraints to
// distribute pods across nodes.
func BuildHealthserverDeployment(namespace, name string, replicas int32, startupDelay time.Duration, image string, aggregatorURL ...string) *appsv1.Deployment {
	labels := map[string]string{"app": name}
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: v1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: v1.PodSpec{
					// hostNetwork: pod binds directly on the node's network
					// interface, exactly like KAS static pods. The NLB health
					// check hits nodeIP:19443/readyz directly — no kube-proxy
					// mediation. This is essential for reproducing OCPBUGS-86789.
					HostNetwork: true,
					DNSPolicy:   v1.DNSClusterFirstWithHostNet,
					// Schedule on control-plane nodes to match KAS topology.
					// OCP 5.x uses control-plane; OCP 4.x has both labels.
					NodeSelector: map[string]string{
						"node-role.kubernetes.io/control-plane": "",
					},
					// terminationGracePeriodSeconds matches KAS
					// shutdown-delay-duration. After SIGTERM, the healthserver
					// sets readyz→503 and keeps serving for this duration.
					TerminationGracePeriodSeconds: ptrInt64(int64(KASShutdownDelay.Seconds())),
					// Tolerate master and control-plane taints
					Tolerations: []v1.Toleration{
						{Key: "node-role.kubernetes.io/master", Operator: v1.TolerationOpExists, Effect: v1.TaintEffectNoSchedule},
						{Key: "node-role.kubernetes.io/control-plane", Operator: v1.TolerationOpExists, Effect: v1.TaintEffectNoSchedule},
					},
					TopologySpreadConstraints: []v1.TopologySpreadConstraint{{
						MaxSkew:           1,
						TopologyKey:       "kubernetes.io/hostname",
						WhenUnsatisfiable: v1.ScheduleAnyway,
						LabelSelector:     &metav1.LabelSelector{MatchLabels: labels},
					}},
					Containers: []v1.Container{{
						Name:  "healthserver",
						Image: image,
						Args: func() []string {
							// Use the unified binary with "serve" subcommand.
							// If aggregatorURL is provided, pass it so the server
							// pushes lifecycle events to the aggregator.
							args := []string{
								"serve",
								fmt.Sprintf("--port=%d", HealthserverPort),
								fmt.Sprintf("--startup-delay=%s", startupDelay),
							}
							if len(aggregatorURL) > 0 && aggregatorURL[0] != "" {
								args = append(args, fmt.Sprintf("--aggregator=%s", aggregatorURL[0]))
							}
							return args
						}(),
						Ports: []v1.ContainerPort{{
							Name:          "http",
							ContainerPort: HealthserverPort,
							HostPort:      HealthserverPort,
						}},
						// SecurityContext: let OpenShift assign the UID from the
						// namespace range. The privileged SCC handles hostNetwork.
						SecurityContext: &v1.SecurityContext{
							AllowPrivilegeEscalation: ptrBool(false),
							Capabilities: &v1.Capabilities{
								Drop: []v1.Capability{"ALL"},
							},
							SeccompProfile: &v1.SeccompProfile{
								Type: v1.SeccompProfileTypeRuntimeDefault,
							},
						},
						Env: []v1.EnvVar{
							{
								Name: "POD_NAME",
								ValueFrom: &v1.EnvVarSource{
									FieldRef: &v1.ObjectFieldSelector{FieldPath: "metadata.name"},
								},
							},
							{
								// POD_IP is used to register with the aggregator
								// using the real node IP (hostNetwork pod).
								Name: "POD_IP",
								ValueFrom: &v1.EnvVarSource{
									FieldRef: &v1.ObjectFieldSelector{FieldPath: "status.podIP"},
								},
							},
						},
					}},
				},
			},
		},
	}
}

// BuildHealthserverDaemonSet creates a DaemonSet spec with the same pod
// template as BuildHealthserverDeployment. A DaemonSet guarantees one pod per
// matching node and same-node replacement on pod deletion, which matches KAS
// static pod rollout behavior for NLB health transition testing.
func BuildHealthserverDaemonSet(namespace, name string, startupDelay time.Duration, image string, aggregatorURL ...string) *appsv1.DaemonSet {
	labels := map[string]string{"app": name}
	return &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: v1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: v1.PodSpec{
					HostNetwork: true,
					DNSPolicy:   v1.DNSClusterFirstWithHostNet,
					NodeSelector: map[string]string{
						"node-role.kubernetes.io/control-plane": "",
					},
					TerminationGracePeriodSeconds: ptrInt64(int64(KASShutdownDelay.Seconds())),
					Tolerations: []v1.Toleration{
						{Key: "node-role.kubernetes.io/master", Operator: v1.TolerationOpExists, Effect: v1.TaintEffectNoSchedule},
						{Key: "node-role.kubernetes.io/control-plane", Operator: v1.TolerationOpExists, Effect: v1.TaintEffectNoSchedule},
					},
					Containers: []v1.Container{{
						Name:  "healthserver",
						Image: image,
						Args: func() []string {
							args := []string{
								"serve",
								fmt.Sprintf("--port=%d", HealthserverPort),
								fmt.Sprintf("--startup-delay=%s", startupDelay),
							}
							if len(aggregatorURL) > 0 && aggregatorURL[0] != "" {
								args = append(args, fmt.Sprintf("--aggregator=%s", aggregatorURL[0]))
							}
							return args
						}(),
						Ports: []v1.ContainerPort{{
							Name:          "http",
							ContainerPort: HealthserverPort,
							HostPort:      HealthserverPort,
						}},
						SecurityContext: &v1.SecurityContext{
							AllowPrivilegeEscalation: ptrBool(false),
							Capabilities: &v1.Capabilities{
								Drop: []v1.Capability{"ALL"},
							},
							SeccompProfile: &v1.SeccompProfile{
								Type: v1.SeccompProfileTypeRuntimeDefault,
							},
						},
						Env: []v1.EnvVar{
							{
								Name: "POD_NAME",
								ValueFrom: &v1.EnvVarSource{
									FieldRef: &v1.ObjectFieldSelector{FieldPath: "metadata.name"},
								},
							},
							{
								Name: "POD_IP",
								ValueFrom: &v1.EnvVarSource{
									FieldRef: &v1.ObjectFieldSelector{FieldPath: "status.podIP"},
								},
							},
						},
					}},
				},
			},
		},
	}
}

// BuildHealthserverDaemonSetTLS is like BuildHealthserverDaemonSet but serves
// traffic and /readyz over TLS using a mounted self-signed cert (KAS-like).
func BuildHealthserverDaemonSetTLS(namespace, name string, startupDelay time.Duration, image, aggregatorURL string) *appsv1.DaemonSet {
	ds := BuildHealthserverDaemonSet(namespace, name, startupDelay, image, aggregatorURL)
	c := &ds.Spec.Template.Spec.Containers[0]
	c.Args = append(c.Args,
		"--tls",
		fmt.Sprintf("--tls-cert=%s/%s", healthserverTLSMountPath, healthserverTLSCertFile),
		fmt.Sprintf("--tls-key=%s/%s", healthserverTLSMountPath, healthserverTLSKeyFile),
	)
	c.VolumeMounts = append(c.VolumeMounts, v1.VolumeMount{
		Name:      "healthserver-tls",
		MountPath: healthserverTLSMountPath,
		ReadOnly:  true,
	})
	ds.Spec.Template.Spec.Volumes = append(ds.Spec.Template.Spec.Volumes, v1.Volume{
		Name: "healthserver-tls",
		VolumeSource: v1.VolumeSource{
			ConfigMap: &v1.ConfigMapVolumeSource{
				LocalObjectReference: v1.LocalObjectReference{Name: TLSConfigMapName},
			},
		},
	})
	return ds
}

// WaitForDaemonSetReady polls the DaemonSet status until NumberReady equals
// DesiredNumberScheduled (and DesiredNumberScheduled > 0), or the timeout
// is reached. Returns the DesiredNumberScheduled count.
func WaitForDaemonSetReady(ctx context.Context, cs clientset.Interface, namespace, name string, timeout time.Duration) (int32, error) {
	var desired int32
	err := wait.PollUntilContextTimeout(ctx, 5*time.Second, timeout, true, func(ctx context.Context) (bool, error) {
		ds, err := cs.AppsV1().DaemonSets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		desired = ds.Status.DesiredNumberScheduled
		framework.Logf("daemonset ready: %d/%d", ds.Status.NumberReady, desired)
		return desired > 0 && ds.Status.NumberReady == desired, nil
	})
	return desired, err
}

// BuildHealthTransitionService creates a Service spec for an NLB that:
// - Targets only master/control-plane nodes (target-node-labels annotation)
// - Enables cross-zone load balancing for HA
// - Uses HTTP /readyz health check with 10s interval and threshold=2
// - Uses externalTrafficPolicy: Local for per-node health tracking
func BuildHealthTransitionService(namespace, name, deployName string) *v1.Service {
	return &v1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Annotations: map[string]string{
				"service.beta.kubernetes.io/aws-load-balancer-type":                              "nlb",
				"service.beta.kubernetes.io/aws-load-balancer-target-node-labels":                "node-role.kubernetes.io/control-plane=",
				"service.beta.kubernetes.io/aws-load-balancer-cross-zone-load-balancing-enabled": "true",
				"service.beta.kubernetes.io/aws-load-balancer-healthcheck-protocol":              "HTTP",
				"service.beta.kubernetes.io/aws-load-balancer-healthcheck-path":                  "/readyz",
				"service.beta.kubernetes.io/aws-load-balancer-healthcheck-port":                  fmt.Sprintf("%d", HealthserverPort),
				"service.beta.kubernetes.io/aws-load-balancer-healthcheck-interval":              "10",
				"service.beta.kubernetes.io/aws-load-balancer-healthcheck-healthy-threshold":     "2",
				"service.beta.kubernetes.io/aws-load-balancer-healthcheck-unhealthy-threshold":   "2",
			},
		},
		Spec: v1.ServiceSpec{
			Type:                  v1.ServiceTypeLoadBalancer,
			ExternalTrafficPolicy: v1.ServiceExternalTrafficPolicyLocal,
			Selector:              map[string]string{"app": deployName},
			Ports: []v1.ServicePort{{
				Name:       "http",
				Protocol:   v1.ProtocolTCP,
				Port:       int32(HealthserverPort),
				TargetPort: intstr.FromInt(HealthserverPort),
			}},
		},
	}
}

// BuildHealthTransitionServiceCLB creates a Service for a Classic Load Balancer.
// CLB is the default when no aws-load-balancer-type annotation is set.
// HC annotations are set to match the NLB test for fair comparison:
// HTTP /readyz on port 19443, interval=10s, threshold=2/2.
func BuildHealthTransitionServiceCLB(namespace, name, deployName string) *v1.Service {
	return &v1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Annotations: map[string]string{
				// NO aws-load-balancer-type annotation = CLB (default)
				"service.beta.kubernetes.io/aws-load-balancer-target-node-labels":                "node-role.kubernetes.io/control-plane=",
				"service.beta.kubernetes.io/aws-load-balancer-cross-zone-load-balancing-enabled": "true",
				"service.beta.kubernetes.io/aws-load-balancer-healthcheck-protocol":              "HTTP",
				"service.beta.kubernetes.io/aws-load-balancer-healthcheck-path":                  "/readyz",
				"service.beta.kubernetes.io/aws-load-balancer-healthcheck-port":                  fmt.Sprintf("%d", HealthserverPort),
				"service.beta.kubernetes.io/aws-load-balancer-healthcheck-interval":              "10",
				"service.beta.kubernetes.io/aws-load-balancer-healthcheck-healthy-threshold":     "2",
				// CLB default unhealthy threshold is 6 — set to 2 for fair comparison with NLB
				"service.beta.kubernetes.io/aws-load-balancer-healthcheck-unhealthy-threshold": "2",
			},
		},
		Spec: v1.ServiceSpec{
			Type:                  v1.ServiceTypeLoadBalancer,
			ExternalTrafficPolicy: v1.ServiceExternalTrafficPolicyLocal,
			Selector:              map[string]string{"app": deployName},
			Ports: []v1.ServicePort{{
				Name:       "http",
				Protocol:   v1.ProtocolTCP,
				Port:       int32(HealthserverPort),
				TargetPort: intstr.FromInt(HealthserverPort),
			}},
		},
	}
}

// GrantHostNetworkSCC creates a RoleBinding that grants the default service
// account in the given namespace access to the privileged SCC. This is
// required on OpenShift for pods with hostNetwork: true. The privileged SCC
// allows hostNetwork, hostPort, and any UID — matching what static pods
// (like KAS) use on control-plane nodes.
func GrantHostNetworkSCC(ctx context.Context, cs clientset.Interface, namespace string) {
	rbName := "healthserver-privileged"
	rb := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{
			Name:      rbName,
			Namespace: namespace,
		},
		Subjects: []rbacv1.Subject{{
			Kind:      "ServiceAccount",
			Name:      "default",
			Namespace: namespace,
		}},
		RoleRef: rbacv1.RoleRef{
			APIGroup: "rbac.authorization.k8s.io",
			Kind:     "ClusterRole",
			Name:     "system:openshift:scc:privileged",
		},
	}
	_, err := cs.RbacV1().RoleBindings(namespace).Create(ctx, rb, metav1.CreateOptions{})
	framework.ExpectNoError(err, "grant privileged SCC to default SA")
}

// ─── In-cluster aggregator + client deployment ─────────────────────────────

// DeployAggregator creates a Pod and ClusterIP Service for the aggregator
// on a worker node. Returns the service DNS name for other pods to connect.
func DeployAggregator(ctx context.Context, cs clientset.Interface, namespace, image string) string {
	svcName := "healthtest-aggregator"
	podName := "healthtest-aggregator"

	// Pod
	pod := &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      podName,
			Namespace: namespace,
			Labels:    map[string]string{"app": "healthtest-aggregator"},
		},
		Spec: v1.PodSpec{
			Containers: []v1.Container{{
				Name:  "aggregator",
				Image: image,
				Args:  []string{"aggregator", fmt.Sprintf("--port=%d", AggregatorPort), "--scrape-interval=1s"},
				Ports: []v1.ContainerPort{{
					Name:          "http",
					ContainerPort: int32(AggregatorPort),
				}},
				ReadinessProbe: &v1.Probe{
					ProbeHandler: v1.ProbeHandler{
						HTTPGet: &v1.HTTPGetAction{
							Path: "/healthz",
							Port: intstr.FromInt(AggregatorPort),
						},
					},
					PeriodSeconds: 2,
				},
			}},
		},
	}
	_, err := cs.CoreV1().Pods(namespace).Create(ctx, pod, metav1.CreateOptions{})
	framework.ExpectNoError(err, "create aggregator pod")

	// ClusterIP Service so servers and client can reach the aggregator by DNS
	svc := &v1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      svcName,
			Namespace: namespace,
		},
		Spec: v1.ServiceSpec{
			Selector: map[string]string{"app": "healthtest-aggregator"},
			Ports: []v1.ServicePort{{
				Port:       int32(AggregatorPort),
				TargetPort: intstr.FromInt(AggregatorPort),
			}},
		},
	}
	_, err = cs.CoreV1().Services(namespace).Create(ctx, svc, metav1.CreateOptions{})
	framework.ExpectNoError(err, "create aggregator service")

	// Wait for aggregator pod ready
	err = wait.PollUntilContextTimeout(ctx, 2*time.Second, 2*time.Minute, true, func(ctx context.Context) (bool, error) {
		p, err := cs.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		for _, c := range p.Status.Conditions {
			if c.Type == v1.PodReady && c.Status == v1.ConditionTrue {
				return true, nil
			}
		}
		return false, nil
	})
	framework.ExpectNoError(err, "aggregator pod ready")

	// Return the in-cluster DNS name for the aggregator service
	return fmt.Sprintf("http://%s.%s.svc:%d", svcName, namespace, AggregatorPort)
}

// DeployInClusterClient creates a Pod on a worker node that sends HTTP
// requests to the NLB. Returns the pod name for result fetching.
func DeployInClusterClient(ctx context.Context, cs clientset.Interface, namespace, image, nlbDNS, aggregatorURL string, workers int, interval time.Duration) string {
	podName := "healthtest-client"

	pod := &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      podName,
			Namespace: namespace,
			Labels:    map[string]string{"app": "healthtest-client"},
		},
		Spec: v1.PodSpec{
			// Schedule on worker nodes (NOT control-plane)
			Affinity: &v1.Affinity{
				NodeAffinity: &v1.NodeAffinity{
					RequiredDuringSchedulingIgnoredDuringExecution: &v1.NodeSelector{
						NodeSelectorTerms: []v1.NodeSelectorTerm{{
							MatchExpressions: []v1.NodeSelectorRequirement{{
								Key:      "node-role.kubernetes.io/worker",
								Operator: v1.NodeSelectorOpExists,
							}},
						}},
					},
				},
			},
			Containers: []v1.Container{{
				Name:  "client",
				Image: image,
				// POD_IP is used by the client to register with the
				// aggregator using its real pod IP (not localhost).
				Env: []v1.EnvVar{{
					Name: "POD_IP",
					ValueFrom: &v1.EnvVarSource{
						FieldRef: &v1.ObjectFieldSelector{FieldPath: "status.podIP"},
					},
				}},
				Args: []string{
					"client",
					fmt.Sprintf("--url=http://%s:%d/", nlbDNS, HealthserverPort),
					fmt.Sprintf("--workers=%d", workers),
					fmt.Sprintf("--interval=%s", interval),
					fmt.Sprintf("--port=%d", ClientPort),
					fmt.Sprintf("--aggregator=%s", aggregatorURL),
				},
				Ports: []v1.ContainerPort{{
					Name:          "http",
					ContainerPort: int32(ClientPort),
				}},
				ReadinessProbe: &v1.Probe{
					ProbeHandler: v1.ProbeHandler{
						HTTPGet: &v1.HTTPGetAction{
							Path: "/healthz",
							Port: intstr.FromInt(ClientPort),
						},
					},
					PeriodSeconds: 2,
				},
			}},
		},
	}
	_, err := cs.CoreV1().Pods(namespace).Create(ctx, pod, metav1.CreateOptions{})
	framework.ExpectNoError(err, "create client pod")

	// Wait for client pod ready (starts sending requests immediately)
	err = wait.PollUntilContextTimeout(ctx, 2*time.Second, 2*time.Minute, true, func(ctx context.Context) (bool, error) {
		p, err := cs.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		for _, c := range p.Status.Conditions {
			if c.Type == v1.PodReady && c.Status == v1.ConditionTrue {
				return true, nil
			}
		}
		return false, nil
	})
	framework.ExpectNoError(err, "client pod ready")
	framework.Logf("[client-pod] started on worker node, sending requests to NLB")

	return podName
}

// DeployClientDaemonSet creates a DaemonSet of client pods, one per worker
// node. Because each pod has a different source IP, the NLB distributes
// traffic across all targets even with preserve_client_ip.enabled=true.
// Returns the list of pod names created by the DaemonSet.
// Pass useTLS=true to use https:// against the NLB with --tls-insecure.
func DeployClientDaemonSet(ctx context.Context, cs clientset.Interface, namespace, image, nlbDNS, aggregatorURL string, workers int, interval time.Duration, useTLS ...bool) []string {
	dsName := "healthtest-client"
	labels := map[string]string{"app": dsName}

	scheme := "http"
	if len(useTLS) > 0 && useTLS[0] {
		scheme = "https"
	}
	clientArgs := []string{
		"client",
		fmt.Sprintf("--url=%s://%s:%d/", scheme, nlbDNS, HealthserverPort),
		fmt.Sprintf("--workers=%d", workers),
		fmt.Sprintf("--interval=%s", interval),
		fmt.Sprintf("--port=%d", ClientPort),
		fmt.Sprintf("--aggregator=%s", aggregatorURL),
	}
	if scheme == "https" {
		clientArgs = append(clientArgs, "--tls-insecure")
	}

	ds := &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{Name: dsName, Namespace: namespace},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: v1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: v1.PodSpec{
					// Worker nodes only — do not land on control-plane.
					NodeSelector: map[string]string{"node-role.kubernetes.io/worker": ""},
					Containers: []v1.Container{{
						Name:  "client",
						Image: image,
						Env: []v1.EnvVar{{
							Name: "POD_IP",
							ValueFrom: &v1.EnvVarSource{
								FieldRef: &v1.ObjectFieldSelector{FieldPath: "status.podIP"},
							},
						}},
						Args: clientArgs,
						Ports: []v1.ContainerPort{{
							Name:          "http",
							ContainerPort: int32(ClientPort),
						}},
						ReadinessProbe: &v1.Probe{
							ProbeHandler: v1.ProbeHandler{
								HTTPGet: &v1.HTTPGetAction{
									Path: "/healthz",
									Port: intstr.FromInt(ClientPort),
								},
							},
							PeriodSeconds: 2,
						},
					}},
				},
			},
		},
	}

	_, err := cs.AppsV1().DaemonSets(namespace).Create(ctx, ds, metav1.CreateOptions{})
	framework.ExpectNoError(err, "create client DaemonSet")

	// Wait for all pods ready.
	var podNames []string
	err = wait.PollUntilContextTimeout(ctx, 3*time.Second, 3*time.Minute, true, func(ctx context.Context) (bool, error) {
		d, err := cs.AppsV1().DaemonSets(namespace).Get(ctx, dsName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		framework.Logf("[client-ds] ready: %d/%d", d.Status.NumberReady, d.Status.DesiredNumberScheduled)
		if d.Status.DesiredNumberScheduled == 0 || d.Status.NumberReady < d.Status.DesiredNumberScheduled {
			return false, nil
		}
		// Collect pod names.
		pods, err := cs.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
			LabelSelector: fmt.Sprintf("app=%s", dsName),
		})
		if err != nil {
			return false, nil
		}
		podNames = nil
		for _, p := range pods.Items {
			if p.DeletionTimestamp == nil {
				podNames = append(podNames, p.Name)
			}
		}
		return true, nil
	})
	framework.ExpectNoError(err, "client DaemonSet ready")
	framework.Logf("[client-ds] %d client pods ready on worker nodes: %v", len(podNames), podNames)
	return podNames
}

// FetchMergedClientRecords fetches records from all client pods and merges
// them into a single slice sorted by timestamp. Use this when multiple client
// pods (DaemonSet) are deployed; each pod tracks only its own requests.
func FetchMergedClientRecords(ctx context.Context, cs clientset.Interface, namespace string, podNames []string) []RequestRecord {
	var merged []RequestRecord
	for _, pod := range podNames {
		recs := FetchClientRecords(ctx, cs, namespace, pod)
		framework.Logf("[client-ds] fetched %d records from %s", len(recs), pod)
		merged = append(merged, recs...)
	}
	sort.Slice(merged, func(i, j int) bool {
		return merged[i].Timestamp.Before(merged[j].Timestamp)
	})
	framework.Logf("[client-ds] merged %d total records from %d pods", len(merged), len(podNames))
	return merged
}

// FetchClientRecords retrieves all request records from the in-cluster
// client pod via the K8s API server proxy. The client pod runs on a worker
// node with normal networking, so the API proxy works.
func FetchClientRecords(ctx context.Context, cs clientset.Interface, namespace, clientPodName string) []RequestRecord {
	result := cs.CoreV1().RESTClient().Get().
		AbsPath(fmt.Sprintf("/api/v1/namespaces/%s/pods/%s:%d/proxy/records", namespace, clientPodName, ClientPort)).
		Timeout(30 * time.Second).
		Do(ctx)
	if err := result.Error(); err != nil {
		framework.Logf("warning: failed to fetch client records: %v", err)
		return nil
	}
	raw, err := result.Raw()
	if err != nil {
		framework.Logf("warning: failed to read client records: %v", err)
		return nil
	}

	// The client returns ClientRecord (types from the unified binary).
	// Map to RequestRecord for compatibility with existing analysis.
	type clientRecord struct {
		Timestamp       time.Time `json:"timestamp"`
		TargetIP        string    `json:"target_ip"`
		TCPDialDuration int64     `json:"tcp_dial_ms"`
		HTTPStatus      int       `json:"http_status"`
		ServerState     string    `json:"server_state"`
		ServerID        string    `json:"server_id"`
		ServerStartTime string    `json:"server_start_time"`
		FirstReadyzTime string    `json:"first_readyz_time"`
		IsNonReadyReq   bool      `json:"is_non_ready_req"`
		Error           string    `json:"error,omitempty"`
	}
	var crs []clientRecord
	if err := json.Unmarshal(raw, &crs); err != nil {
		framework.Logf("warning: failed to parse client records: %v", err)
		return nil
	}

	records := make([]RequestRecord, len(crs))
	for i, cr := range crs {
		records[i] = RequestRecord{
			Timestamp:       cr.Timestamp,
			TargetIP:        cr.TargetIP,
			TCPDialDuration: time.Duration(cr.TCPDialDuration) * time.Millisecond,
			HTTPStatus:      cr.HTTPStatus,
			ServerState:     cr.ServerState,
			ServerID:        cr.ServerID,
			ServerStartTime: cr.ServerStartTime,
			FirstReadyzTime: cr.FirstReadyzTime,
			IsNonReadyReq:   cr.IsNonReadyReq,
			Error:           cr.Error,
		}
	}
	framework.Logf("[client-pod] fetched %d records from in-cluster client", len(records))
	return records
}

// PushSnapshotToAggregator sends a TG health snapshot to the aggregator
// via K8s API proxy. Non-blocking — errors are logged but don't fail the test.
func PushSnapshotToAggregator(ctx context.Context, cs clientset.Interface, namespace string, snap TargetSnapshot) {
	payload := struct {
		Timestamp      time.Time         `json:"timestamp"`
		Targets        map[string]string `json:"targets"`
		HealthyCount   int               `json:"healthy_count"`
		UnhealthyCount int               `json:"unhealthy_count"`
		InitialCount   int               `json:"initial_count"`
	}{
		Timestamp:      snap.Timestamp,
		Targets:        snap.Targets,
		HealthyCount:   snap.HealthyCount,
		UnhealthyCount: snap.UnhealthyCount,
		InitialCount:   snap.InitialCount,
	}
	data, _ := json.Marshal(payload)
	cs.CoreV1().RESTClient().Post().
		AbsPath(fmt.Sprintf("/api/v1/namespaces/%s/pods/healthtest-aggregator:%d/proxy/tg-snapshot", namespace, AggregatorPort)).
		Body(data).
		Do(ctx)
}

// FetchAggregatorTimeline retrieves the merged event timeline from the aggregator.
func FetchAggregatorTimeline(ctx context.Context, cs clientset.Interface, namespace string) []map[string]interface{} {
	result := cs.CoreV1().RESTClient().Get().
		AbsPath(fmt.Sprintf("/api/v1/namespaces/%s/pods/healthtest-aggregator:%d/proxy/timeline", namespace, AggregatorPort)).
		Timeout(30 * time.Second).
		Do(ctx)
	raw, _ := result.Raw()
	var timeline []map[string]interface{}
	json.Unmarshal(raw, &timeline)
	return timeline
}

// ─── CLB (Classic Load Balancer) support ────────────────────────────────────

// SendAdminSignal sends a readyz control signal to a healthserver pod via
// the K8s API server pod proxy. With hostNetwork: true, the pod listens on
// the node's IP on HealthserverPort. The API server proxy connects to
// podIP:port which equals nodeIP:port — this requires the API server to be
// able to reach the node on that port (same-node for control-plane pods).
func SendAdminSignal(ctx context.Context, cs clientset.Interface, namespace, podName string, ready bool) error {
	readyStr := "false"
	if ready {
		readyStr = "true"
	}
	result := cs.CoreV1().RESTClient().Post().
		AbsPath(fmt.Sprintf("/api/v1/namespaces/%s/pods/%s:%d/proxy/admin/readyz", namespace, podName, HealthserverPort)).
		Param("ready", readyStr).
		Timeout(30 * time.Second).
		Do(ctx)
	if err := result.Error(); err != nil {
		return fmt.Errorf("admin signal ready=%s to %s: %w", readyStr, podName, err)
	}
	framework.Logf("[admin] sent readyz=%s to pod %s", readyStr, podName)
	return nil
}

// ─── Pod lifecycle helpers ──────────────────────────────────────────────────

func WaitForNewPod(ctx context.Context, cs clientset.Interface, namespace, deployName, oldPodName string) string {
	var newPod string
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 3*time.Minute, true, func(ctx context.Context) (bool, error) {
		pods, err := cs.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
			LabelSelector: fmt.Sprintf("app=%s", deployName),
		})
		if err != nil {
			return false, nil
		}
		for i := range pods.Items {
			p := &pods.Items[i]
			if p.Name == oldPodName || p.DeletionTimestamp != nil {
				continue
			}
			if p.Status.Phase == v1.PodRunning {
				newPod = p.Name
				return true, nil
			}
		}
		return false, nil
	})
	framework.ExpectNoError(err, "wait for replacement pod")
	return newPod
}

// WaitForNewPodFromSet waits for a Running pod whose name is NOT in knownPods.
// Use this instead of WaitForNewPod when the workload is a DaemonSet: unlike a
// Deployment, the other DaemonSet pods are already Running and share the same
// label, so WaitForNewPod would immediately return one of them.
func WaitForNewPodFromSet(ctx context.Context, cs clientset.Interface, namespace, deployName string, knownPods map[string]bool) string {
	var newPod string
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 10*time.Minute, true, func(ctx context.Context) (bool, error) {
		pods, err := cs.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
			LabelSelector: fmt.Sprintf("app=%s", deployName),
		})
		if err != nil {
			return false, nil
		}
		for i := range pods.Items {
			p := &pods.Items[i]
			if knownPods[p.Name] || p.DeletionTimestamp != nil {
				continue
			}
			if p.Status.Phase == v1.PodRunning {
				newPod = p.Name
				return true, nil
			}
		}
		return false, nil
	})
	framework.ExpectNoError(err, "wait for replacement pod (from known set)")
	return newPod
}

// ─── Timeline computation ───────────────────────────────────────────────────

func ptrBool(b bool) *bool { return &b }

func ptrInt64(i int64) *int64 { return &i }

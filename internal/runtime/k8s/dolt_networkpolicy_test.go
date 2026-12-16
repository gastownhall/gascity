package k8s

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/yaml"

	"github.com/gastownhall/gascity/internal/runtime"
)

// These tests prove the shipped policy's shape and label selection. Network
// enforcement, client identity, probes and port-forward require separate proof.
func TestDoltNetworkPolicy(t *testing.T) {
	t.Run("object", func(t *testing.T) {
		policy := readDoltPolicy(t)
		var statefulSet appsv1.StatefulSet
		decodeDoltPolicyFile(t, "k8s/dolt-statefulset.yaml", &statefulSet)
		var service corev1.Service
		decodeDoltPolicyFile(t, "k8s/dolt-service.yaml", &service)
		if policy.APIVersion != "networking.k8s.io/v1" || policy.Kind != "NetworkPolicy" {
			t.Errorf("policy type = %s %s, want networking.k8s.io/v1 NetworkPolicy", policy.APIVersion, policy.Kind)
		}
		if policy.Namespace != "gc" || policy.Namespace != statefulSet.Namespace || policy.Namespace != service.Namespace {
			t.Errorf("policy/StatefulSet/Service namespaces = %q/%q/%q, want gc", policy.Namespace, statefulSet.Namespace, service.Namespace)
		}
	})

	t.Run("destination", func(t *testing.T) {
		policy := readDoltPolicy(t)
		if !reflect.DeepEqual(policy.Spec.PodSelector.MatchLabels, map[string]string{"app": "dolt"}) || len(policy.Spec.PodSelector.MatchExpressions) != 0 {
			t.Errorf("destination selector = %#v, want only matchLabels app: dolt", policy.Spec.PodSelector)
		}
		var statefulSet appsv1.StatefulSet
		decodeDoltPolicyFile(t, "k8s/dolt-statefulset.yaml", &statefulSet)
		var mail appsv1.Deployment
		decodeDoltPolicyFile(t, "k8s/mcp-mail-deployment.yaml", &mail)
		agent := doltPolicyAgentPod(t)
		selector := doltPolicySelector(t, policy.Spec.PodSelector)
		for _, tc := range []struct {
			name   string
			labels map[string]string
			want   bool
		}{
			{"dolt", statefulSet.Spec.Template.Labels, true},
			{"agent", agent.Labels, false},
			{"mcp-mail", mail.Spec.Template.Labels, false},
			{"object-metadata-only", map[string]string{"app.kubernetes.io/part-of": "gas-city"}, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := selector.Matches(labels.Set(tc.labels)); got != tc.want {
					t.Errorf("destination matches pod labels %v = %v, want %v", tc.labels, got, tc.want)
				}
			})
		}
	})

	t.Run("ingress", func(t *testing.T) {
		policy := readDoltPolicy(t)
		if !reflect.DeepEqual(policy.Spec.PolicyTypes, []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}) || len(policy.Spec.Egress) != 0 {
			t.Errorf("policyTypes = %v, egress = %#v, want only Ingress and no egress rules", policy.Spec.PolicyTypes, policy.Spec.Egress)
		}
		if len(policy.Spec.Ingress) != 1 {
			t.Fatalf("ingress rules = %d, want exactly 1", len(policy.Spec.Ingress))
		}
		protocol := corev1.ProtocolTCP
		port := intstr.FromInt32(3307)
		want := []networkingv1.NetworkPolicyPort{{Protocol: &protocol, Port: &port}}
		if got := policy.Spec.Ingress[0].Ports; !reflect.DeepEqual(got, want) {
			t.Fatalf("ingress ports = %#v, want exactly TCP 3307 with no range", got)
		}
		var statefulSet appsv1.StatefulSet
		decodeDoltPolicyFile(t, "k8s/dolt-statefulset.yaml", &statefulSet)
		var service corev1.Service
		decodeDoltPolicyFile(t, "k8s/dolt-service.yaml", &service)
		var containerPorts []corev1.ContainerPort
		for _, container := range statefulSet.Spec.Template.Spec.Containers {
			if container.Name == "dolt" {
				containerPorts = container.Ports
			}
		}
		if len(containerPorts) != 1 || containerPorts[0].ContainerPort != port.IntVal || containerPorts[0].Protocol != protocol {
			t.Errorf("Dolt container ports = %#v, want the policy's TCP 3307", containerPorts)
		}
		if len(service.Spec.Ports) != 1 || service.Spec.Ports[0].Port != port.IntVal || service.Spec.Ports[0].Protocol != protocol {
			t.Errorf("Dolt Service ports = %#v, want the policy's TCP 3307", service.Spec.Ports)
		}
	})

	t.Run("peers", func(t *testing.T) {
		policy := readDoltPolicy(t)
		peers := doltPolicyPeers(t, policy)
		if len(peers) != 3 {
			t.Fatalf("from peers = %d, want exactly 3 nonempty pod-only selectors", len(peers))
		}
		seen := make(map[string]int)
		for i, peer := range peers {
			if peer.PodSelector == nil || peer.NamespaceSelector != nil || peer.IPBlock != nil {
				t.Errorf("peer %d = %#v, want only a podSelector without namespaceSelector or ipBlock", i, peer)
				continue
			}
			selector := peer.PodSelector
			if len(selector.MatchLabels) != 1 || len(selector.MatchExpressions) != 0 {
				t.Errorf("peer %d selector = %#v, want exactly one matchLabels entry and no matchExpressions", i, selector)
			}
			for key, value := range selector.MatchLabels {
				seen[key+"="+value]++
			}
		}
		want := map[string]int{"app=gc-agent": 1, "app=gc-controller": 1, "gc/component=beads-runner": 1}
		if !reflect.DeepEqual(seen, want) {
			t.Errorf("source selectors = %v, want exactly %v", seen, want)
		}
	})

	t.Run("sources", func(t *testing.T) {
		policy := readDoltPolicy(t)
		peers := doltPolicyPeers(t, policy)
		agent := doltPolicyAgentPod(t)
		var mail appsv1.Deployment
		decodeDoltPolicyFile(t, "k8s/mcp-mail-deployment.yaml", &mail)
		controllerScript := doltPolicyReadFile(t, "session-scripts/gc-controller-k8s")
		controllerLabel := regexp.MustCompile(`(?s)metadata:\s*\{[^}]*labels:\s*\{\s*app:\s*"([^"]+)"\s*\}`).FindSubmatch(controllerScript)
		if len(controllerLabel) != 2 || string(controllerLabel[1]) != "gc-controller" {
			t.Fatalf("controller pod template no longer pins app: gc-controller: match %q", controllerLabel)
		}
		runnerScript := doltPolicyReadFile(t, "beads-scripts/gc-beads-k8s")
		runnerLabelObject := regexp.MustCompile(`(?s)metadata:\s*\{[^}]*labels:\s*(\{[^}]*\})`).FindSubmatch(runnerScript)
		if len(runnerLabelObject) != 2 {
			t.Fatal("beads runner pod template labels not found")
		}
		var runnerLabels map[string]string
		if err := json.Unmarshal(runnerLabelObject[1], &runnerLabels); err != nil {
			t.Fatalf("decode beads runner pod labels: %v", err)
		}
		if runnerLabels["gc/component"] != "beads-runner" {
			t.Fatalf("beads-scripts/gc-beads-k8s pod template no longer pins gc/component: beads-runner: labels %v", runnerLabels)
		}
		for _, tc := range []struct {
			name   string
			labels map[string]string
			want   int
		}{
			{"agent", agent.Labels, 1},
			{"controller", map[string]string{"app": string(controllerLabel[1])}, 1},
			{"mcp-mail", mail.Spec.Template.Labels, 0},
			{"beads-runner", runnerLabels, 1},
			{"managed-by-only", map[string]string{"app.kubernetes.io/managed-by": "gascity"}, 0},
			{"unlabelled", nil, 0},
			{"unrelated", map[string]string{"app": "maintenance"}, 0},
			{"object-metadata-only", map[string]string{"app.kubernetes.io/part-of": "gas-city"}, 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				matches := 0
				for _, peer := range peers {
					if peer.PodSelector != nil && doltPolicySelector(t, *peer.PodSelector).Matches(labels.Set(tc.labels)) {
						matches++
					}
				}
				if matches != tc.want {
					t.Errorf("pod labels %v match %d source peers, want %d", tc.labels, matches, tc.want)
				}
			})
		}
	})
}

func doltPolicyReadFile(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join(filepath.Dir(controllerScriptPath(t)), "..", filepath.FromSlash(name))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read shipped %s: %v", name, err)
	}
	return data
}

func decodeDoltPolicyFile(t *testing.T, name string, into any) {
	t.Helper()
	reader := yaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(doltPolicyReadFile(t, name))))
	document, err := reader.Read()
	if err != nil {
		t.Fatalf("decode shipped %s: %v", name, err)
	}
	var raw json.RawMessage
	if err := yaml.UnmarshalStrict(document, &raw); err != nil {
		t.Fatalf("decode shipped %s YAML: %v", name, err)
	}
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		t.Fatalf("shipped %s has no object", name)
	}
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if err := strict.Decode(into); err != nil {
		t.Fatalf("decode shipped %s object: %v", name, err)
	}
	if _, err := reader.Read(); !errors.Is(err, io.EOF) {
		t.Fatalf("shipped %s must contain exactly one object; second decode error = %v", name, err)
	}
}

func readDoltPolicy(t *testing.T) networkingv1.NetworkPolicy {
	t.Helper()
	var policy networkingv1.NetworkPolicy
	decodeDoltPolicyFile(t, "k8s/dolt-networkpolicy.yaml", &policy)
	return policy
}

func doltPolicyAgentPod(t *testing.T) *corev1.Pod {
	t.Helper()
	pod, err := buildPod("networkpolicy-test", runtime.Config{Command: "/bin/bash"}, newProviderWithOps(newFakeK8sOps()))
	if err != nil {
		t.Fatalf("build agent pod: %v", err)
	}
	return pod
}

func doltPolicySelector(t *testing.T, selector metav1.LabelSelector) labels.Selector {
	t.Helper()
	parsed, err := metav1.LabelSelectorAsSelector(&selector)
	if err != nil {
		t.Fatalf("invalid pod selector %#v: %v", selector, err)
	}
	return parsed
}

func doltPolicyPeers(t *testing.T, policy networkingv1.NetworkPolicy) []networkingv1.NetworkPolicyPeer {
	t.Helper()
	if len(policy.Spec.Ingress) != 1 {
		t.Fatalf("ingress rules = %d, want exactly 1 before evaluating peers", len(policy.Spec.Ingress))
	}
	return policy.Spec.Ingress[0].From
}

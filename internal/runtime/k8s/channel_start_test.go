package k8s

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kuberuntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/boxchannel"
	"github.com/gastownhall/gascity/internal/testutil"
)

// Embedding realK8sOps retains its production Secret writer while the existing
// execInPod port substitutes only the SPDY setup operations. No real cluster
// or new production interface is needed to observe resource ordering.
type channelStartOps struct {
	*realK8sOps
	failAt     string
	failure    error
	cancel     context.CancelFunc
	execs      []fakeCall
	tmuxProbes int
	cleanupErr error
	setupDone  chan struct{}
	beforeExec func()
	afterSetup func(context.Context)
}

func (o *channelStartOps) execInPod(ctx context.Context, pod, container string, argv []string, _ io.Reader) (string, error) {
	if o.beforeExec != nil {
		o.beforeExec()
	}
	o.execs = append(o.execs, fakeCall{method: "execInPod", pod: pod, container: container, cmd: slices.Clone(argv)})
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if o.failAt == "staging" && container == "stage" && len(argv) > 0 && argv[0] != "true" {
		return "", o.failure
	}
	if o.failAt == "workspace readiness" && len(argv) > 0 && argv[0] == "touch" {
		return "", o.failure
	}
	if slices.Equal(argv, []string{"tmux", "has-session", "-t", "main"}) {
		o.tmuxProbes++
		if o.failAt == "post-start liveness" && o.tmuxProbes > 1 {
			return "", o.failure
		}
	}
	if o.failAt == "caller canceled after setup" && len(argv) > 1 && argv[0] == "tmux" && argv[1] == "pipe-pane" {
		o.cancel()
	}
	if o.setupDone != nil && len(argv) > 1 && argv[0] == "tmux" && argv[1] == "pipe-pane" {
		select {
		case o.setupDone <- struct{}{}:
		default:
		}
		if o.afterSetup != nil {
			o.afterSetup(ctx)
		}
	}
	return "", nil
}

func TestChannelWindowWithoutHubDoesNotBoundLegacyStart(t *testing.T) {
	client := k8sfake.NewClientset()
	client.PrependReactor("create", "pods", func(action clienttesting.Action) (bool, kuberuntime.Object, error) {
		pod := action.(clienttesting.CreateAction).GetObject().(*corev1.Pod)
		pod.Status.Phase = corev1.PodRunning
		return false, nil, nil
	})
	ops := &channelStartOps{realK8sOps: &realK8sOps{clientset: client, namespace: "test-ns"}}
	p := newProviderWithOps(ops)
	WithChannelFirstConnectionTimeout(time.Nanosecond)(p)
	if err := p.Start(t.Context(), "legacy", runtime.Config{Command: "sample"}); err != nil {
		t.Fatalf("a window with no bound hub changed legacy Start: %v", err)
	}
	for _, action := range client.Actions() {
		if action.GetResource().Resource == "secrets" {
			t.Fatal("window-only configuration enabled a channel Secret")
		}
	}
}

func TestChannelWindowIgnoresExistingLegacyPod(t *testing.T) {
	pod := verifierPod()
	pod.Name, pod.Labels["gc-session"], pod.Status.Phase = "legacy", "legacy", corev1.PodRunning
	delete(pod.Annotations, "gc-launch-id")
	client := k8sfake.NewClientset(&pod)
	ops := &channelStartOps{realK8sOps: &realK8sOps{clientset: client, namespace: "test-ns"}}
	p := newProviderWithOps(ops)
	// No facade method may be called: this already-running legacy pod is
	// recognized through SPDY before any new-launch channel machinery.
	WithChannelHub(&boxchannel.Hub{})(p)
	WithChannelFirstConnectionTimeout(time.Nanosecond)(p)
	if err := p.Start(t.Context(), "legacy", runtime.Config{Command: "sample"}); !errors.Is(err, runtime.ErrSessionExists) {
		t.Fatalf("window changed the existing legacy pod's result: %v", err)
	}
}

func (o *channelStartOps) deletePod(ctx context.Context, name string, grace int64) error {
	if ctx.Err() != nil {
		o.cleanupErr = errors.New("cleanup reused the canceled Start context")
	}
	return o.realK8sOps.deletePod(ctx, name, grace)
}

func TestChannelStartFailureCleansOnlyItsLaunchResources(t *testing.T) {
	for _, phase := range []string{
		"Secret creation", "pod creation", "owner update", "pod failed", "workspace readiness",
		"staging", "post-start liveness", "caller canceled after setup",
	} {
		t.Run(phase, func(t *testing.T) {
			hub, _ := channelLaunchHub(t)
			client := k8sfake.NewClientset()
			failure := errors.New("injected Start boundary failure")
			ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
			defer cancel()
			ops := &channelStartOps{realK8sOps: &realK8sOps{clientset: client, namespace: "test-ns"}, failAt: phase, failure: failure, cancel: cancel}
			client.PrependReactor("create", "pods", func(action clienttesting.Action) (bool, kuberuntime.Object, error) {
				if phase == "pod creation" {
					return true, nil, failure
				}
				pod := action.(clienttesting.CreateAction).GetObject().(*corev1.Pod)
				pod.UID = "created-pod-uid"
				pod.Status.Phase = corev1.PodRunning
				if phase == "pod failed" {
					pod.Status.Phase = corev1.PodFailed
				}
				pod.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: "stage", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}
				return false, nil, nil
			})
			if phase == "Secret creation" {
				client.PrependReactor("create", "secrets", func(clienttesting.Action) (bool, kuberuntime.Object, error) {
					return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "launch", failure)
				})
			}
			if phase == "owner update" {
				client.PrependReactor("update", "secrets", func(clienttesting.Action) (bool, kuberuntime.Object, error) {
					return true, nil, failure
				})
			}
			p := newProviderWithOps(ops)
			WithChannelHub(hub)(p)
			cfg := runtime.Config{Command: "sample"}
			if phase == "staging" {
				cfg.WorkDir = t.TempDir()
			}
			if phase == "post-start liveness" {
				cfg.ProcessNames = []string{"sample"}
			}
			err := p.Start(ctx, "city/session", cfg)
			if err == nil {
				t.Fatal("injected Start failure reported success")
			}
			switch phase {
			case "Secret creation":
				if !apierrors.IsForbidden(err) {
					t.Fatalf("Start did not preserve the injected Secret refusal: %v", err)
				}
			case "pod failed":
				if !strings.Contains(err.Error(), "pod "+SanitizeName("city/session")+" failed") {
					t.Fatalf("Start did not observe the failed pod phase: %v", err)
				}
			case "caller canceled after setup":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("Start did not preserve cancellation after setup: %v", err)
				}
			default:
				if !errors.Is(err, failure) {
					t.Fatalf("Start did not reach its injected %s failure: %v", phase, err)
				}
			}
			if ops.cleanupErr != nil {
				t.Fatal(ops.cleanupErr)
			}
			var created *corev1.Secret
			var podCreates, podDeletes, secretDeletes int
			for _, action := range client.Actions() {
				switch {
				case action.Matches("create", "secrets"):
					created = action.(clienttesting.CreateAction).GetObject().(*corev1.Secret)
				case action.Matches("create", "pods"):
					podCreates++
				case action.Matches("delete", "pods"):
					podDeletes++
				case action.Matches("delete", "secrets"):
					secretDeletes++
					if created == nil || action.(clienttesting.DeleteAction).GetName() != created.Name {
						t.Fatal("Start cleanup targeted another launch's Secret")
					}
				}
				if action.GetResource().Resource == "secrets" && !slices.Contains([]string{"create", "update", "delete"}, action.GetVerb()) {
					t.Fatalf("Start cleanup expanded Secret permissions: %s", action.GetVerb())
				}
			}
			if created == nil {
				t.Fatal("enabled Start never attempted its derived-key Secret")
			}
			if phase == "Secret creation" {
				if podCreates != 0 || podDeletes != 0 {
					t.Fatal("definite Secret create refusal still created or deleted a pod")
				}
				return
			}
			wantPodDeletes := 1
			if phase == "pod creation" {
				wantPodDeletes = 0
			}
			if podCreates != 1 || podDeletes != wantPodDeletes || secretDeletes != 1 {
				t.Fatalf("cleanup after %s = pod creates/deletes %d/%d, Secret deletes %d", phase, podCreates, podDeletes, secretDeletes)
			}
		})
	}
}

func TestChannelStartAssignsPodOwnerAfterUIDBeforeSetup(t *testing.T) {
	hub, _ := channelLaunchHub(t)
	client := k8sfake.NewClientset()
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	ops := &channelStartOps{realK8sOps: &realK8sOps{clientset: client, namespace: "test-ns"}, cancel: cancel, failAt: "workspace readiness", failure: errors.New("injected setup failure")}
	client.PrependReactor("create", "pods", func(action clienttesting.Action) (bool, kuberuntime.Object, error) {
		pod := action.(clienttesting.CreateAction).GetObject().(*corev1.Pod)
		pod.UID, pod.Status.Phase = "created-pod-uid", corev1.PodRunning
		return false, nil, nil
	})
	p := newProviderWithOps(ops)
	WithChannelHub(hub)(p)
	ops.beforeExec = func() {
		var updated bool
		for _, action := range client.Actions() {
			updated = updated || action.Matches("update", "secrets")
		}
		if !updated {
			t.Error("SPDY setup began before the launch Secret owner update")
		}
	}
	if err := p.Start(ctx, "city/session", runtime.Config{Command: "sample"}); !errors.Is(err, ops.failure) {
		t.Fatalf("Start did not reach its injected post-creation setup failure: %v", err)
	}
	var owner *metav1.OwnerReference
	var podCreated bool
	for _, action := range client.Actions() {
		if action.Matches("create", "pods") {
			podCreated = true
		}
		if action.Matches("update", "secrets") {
			if !podCreated {
				t.Fatal("Secret owner updated before pod creation")
			}
			secret := action.(clienttesting.UpdateAction).GetObject().(*corev1.Secret)
			if len(secret.OwnerReferences) != 1 {
				t.Fatal("launch Secret does not have exactly one pod owner")
			}
			ownerCopy := secret.OwnerReferences[0]
			owner = &ownerCopy
		}
	}
	if owner == nil || owner.APIVersion != "v1" || owner.Kind != "Pod" || owner.Name != SanitizeName("city/session") || owner.UID != "created-pod-uid" {
		t.Fatalf("Secret owner does not identify the API-created pod: %+v", owner)
	}
	if owner.BlockOwnerDeletion != nil && *owner.BlockOwnerDeletion {
		t.Fatal("Secret ownership requires forbidden pods/finalizers permission")
	}
	if len(ops.execs) == 0 {
		t.Fatal("owner assertion never reached the setup boundary")
	}
}

func TestChannelStopDeletesThePodLaunchSecretWithoutReadingSecrets(t *testing.T) {
	pod := verifierPod()
	pod.Status.Phase = corev1.PodRunning
	pod.Labels["gc-session"] = SanitizeLabel("city/session")
	// Discover the writer's actual naming contract instead of inventing a
	// second naming helper in the test or granting list/get permission.
	launched, secret, _, _ := captureChannelLaunch(t, "city/session", runtime.Config{Command: "sample"}, PodSecurityConfig{})
	pod.Name, pod.Annotations = launched.Name, launched.Annotations
	client := k8sfake.NewClientset(&pod, secret.DeepCopy())
	p := newProviderWithOps(&realK8sOps{clientset: client, namespace: "test-ns"})
	if err := p.Stop("city/session"); err != nil {
		t.Fatal(err)
	}
	var deletes int
	for _, action := range client.Actions() {
		if action.GetResource().Resource != "secrets" {
			continue
		}
		if !action.Matches("delete", "secrets") || action.GetNamespace() != "test-ns" {
			t.Fatalf("Stop read or enumerated Secrets: %s", action.GetVerb())
		}
		if action.(clienttesting.DeleteAction).GetName() != secret.Name {
			t.Fatal("Stop deleted a different launch's Secret")
		}
		deletes++
	}
	if deletes != 1 {
		t.Fatalf("Stop Secret deletes = %d, want exactly one", deletes)
	}
	if strings.Contains(secret.Name, "/") {
		t.Fatal("raw session escaped into the resource name")
	}
}

//go:build integration

package k8s

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	kuberuntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/boxchannel"
	"github.com/gastownhall/gascity/internal/testutil"
)

type channelStartedLaunch struct {
	pod    *corev1.Pod
	secret *corev1.Secret
}

type channelStartRig struct {
	provider *Provider
	ops      *channelStartOps
	client   *k8sfake.Clientset
	channel  *channelAdapterRig
	launch   channelStartedLaunch
	done     <-chan error
	ctx      context.Context
	cancel   context.CancelFunc
}

func newChannelStartRig(t *testing.T) *channelStartRig {
	t.Helper()
	return newChannelStartRigWithOptions(t, nil)
}

func newChannelStartRigWithOptions(t *testing.T, mutate func(*channelStartOps), options ...Option) *channelStartRig {
	t.Helper()
	return newChannelStartRigUnder(t, t.Context(), mutate, options...)
}

func newChannelStartRigUnder(t *testing.T, parent context.Context, mutate func(*channelStartOps), options ...Option) *channelStartRig {
	t.Helper()
	client := k8sfake.NewClientset()
	created := make(chan channelStartedLaunch, 1)
	var secret *corev1.Secret
	client.PrependReactor("create", "secrets", func(action clienttesting.Action) (bool, kuberuntime.Object, error) {
		secret = action.(clienttesting.CreateAction).GetObject().(*corev1.Secret).DeepCopy()
		return false, nil, nil
	})
	client.PrependReactor("create", "pods", func(action clienttesting.Action) (bool, kuberuntime.Object, error) {
		pod := action.(clienttesting.CreateAction).GetObject().(*corev1.Pod)
		pod.UID, pod.Status.Phase = "created-pod-uid", corev1.PodRunning
		created <- channelStartedLaunch{pod: pod.DeepCopy(), secret: secret}
		return false, nil, nil
	})
	ops := &channelStartOps{realK8sOps: &realK8sOps{clientset: client, namespace: "test-ns"}, setupDone: make(chan struct{}, 1)}
	p := newProviderWithOps(ops)
	if mutate != nil {
		mutate(ops)
	}
	channel := newChannelAdapterRig(t, func(c *boxchannel.HubConfig) { c.VerifyPod = p.verifyChannelPod })
	WithChannelHub(channel.hub)(p)
	for _, option := range options {
		option(p)
	}
	ctx, cancel := context.WithTimeout(parent, testutil.GoroutineRaceTimeout)
	done := make(chan error, 1)
	go func() {
		done <- p.Start(ctx, "city/session", runtime.Config{Command: "sample 'quoted value'\n-- -leading"})
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Error("Start retained its readiness waiter after the caller ended")
		}
	})
	var launch channelStartedLaunch
	select {
	case launch = <-created:
	case err := <-done:
		t.Fatalf("enabled Start ended before creating its pod: %v", err)
	case <-ctx.Done():
		t.Fatal("enabled Start never created its pod")
	}
	if launch.secret == nil {
		t.Fatal("Start created the pod before its launch Secret")
	}
	select {
	case <-ops.setupDone:
	case err := <-done:
		t.Fatalf("Start ended before its SPDY setup boundary: %v", err)
	case <-ctx.Done():
		t.Fatal("Start did not complete its SPDY setup")
	}
	return &channelStartRig{provider: p, ops: ops, client: client, channel: channel, launch: launch, done: done, ctx: ctx, cancel: cancel}
}

func TestChannelStartUnsetWindowPreservesTheOuterDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	rig := newChannelStartRigUnder(t, ctx, nil)
	select {
	case err := <-rig.done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("unset window lost the outer deadline cause: %v", err)
		}
		if strings.Contains(err.Error(), "did not connect within") {
			t.Fatalf("outer deadline was presented as a first-connection window: %v", err)
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("unset-window Start ignored its caller's deadline")
	}
}

func TestChannelStartCallerCancellationKeepsW3WithoutWindowText(t *testing.T) {
	for _, window := range []time.Duration{0, -time.Second, time.Minute} {
		t.Run(window.String(), func(t *testing.T) {
			rig := newChannelStartRigWithOptions(t, nil, WithChannelFirstConnectionTimeout(window))
			rig.cancel()
			select {
			case err := <-rig.done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("caller cancellation lost the W3 context cause: %v", err)
				}
				if strings.Contains(err.Error(), "did not connect within") {
					t.Fatalf("caller cancellation was presented as a window expiry: %v", err)
				}
			case <-time.After(testutil.GoroutineRaceTimeout):
				t.Fatal("Start did not release its caller-canceled readiness wait")
			}
		})
	}
}

func TestChannelStartConfiguredWindowReturnsActionableCauseAndCleansUp(t *testing.T) {
	rig := newChannelStartRigWithOptions(t, nil, WithChannelFirstConnectionTimeout(80*time.Millisecond))
	select {
	case err := <-rig.done:
		if err == nil {
			t.Fatal("first connection timeout reported success")
		}
		for _, text := range []string{"80ms", "egress", "image"} {
			if !strings.Contains(err.Error(), text) {
				t.Errorf("first connection timeout omits %q: %v", text, err)
			}
		}
		if rig.ctx.Err() != nil {
			t.Fatal("Start used its caller watchdog instead of the configured first-connection window")
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("configured first-connection window did not bound Start")
	}
	var pods, secrets int
	for _, action := range rig.client.Actions() {
		if action.Matches("delete", "pods") {
			pods++
		}
		if action.Matches("delete", "secrets") {
			secrets++
		}
	}
	if pods != 1 || secrets != 1 || rig.ops.cleanupErr != nil {
		t.Fatalf("readiness timeout cleanup = pod %d, Secret %d, error %v", pods, secrets, rig.ops.cleanupErr)
	}
}

func TestChannelStartTimeoutPrefersCurrentPodCauses(t *testing.T) {
	for _, row := range []struct {
		name   string
		status corev1.PodStatus
		want   []string
	}{
		{"terminated", corev1.PodStatus{Phase: corev1.PodFailed, ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137, Message: "fixture memory limit"}}}}}, []string{"OOMKilled", "137", "fixture memory limit"}},
		{"waiting", corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{{Name: "agent", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "fixture missing image"}}}}}, []string{"ImagePullBackOff", "fixture missing image"}},
		{"unschedulable", corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: "Unschedulable", Message: "fixture no matching nodes"}}}, []string{"Unschedulable", "fixture no matching nodes"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			rig := newChannelStartRigWithOptions(t, func(setup *channelStartOps) {
				setup.afterSetup = func(context.Context) {
					client := setup.clientset.(*k8sfake.Clientset)
					resource := schema.GroupVersionResource{Version: "v1", Resource: "pods"}
					object, err := client.Tracker().Get(resource, "test-ns", SanitizeName("city/session"))
					if err != nil {
						t.Error(err)
						return
					}
					pod := object.(*corev1.Pod).DeepCopy()
					pod.Status = row.status
					if err := client.Tracker().Update(resource, pod, "test-ns"); err != nil {
						t.Error(err)
					}
				}
			}, WithChannelFirstConnectionTimeout(80*time.Millisecond))
			select {
			case err := <-rig.done:
				if err == nil {
					t.Fatal("Start reported success for a terminated box that never connected")
				}
				for _, text := range row.want {
					if err == nil || !strings.Contains(err.Error(), text) {
						t.Errorf("Start did not prefer the current pod cause %q: %v", text, err)
					}
				}
				if rig.ctx.Err() != nil {
					t.Fatal("pod reason was observed only after the caller watchdog expired")
				}
			case <-time.After(testutil.GoroutineRaceTimeout):
				t.Fatal("terminated box did not end its first-connection wait")
			}
		})
	}
}

func assertChannelStartStillWaiting(t *testing.T, rig *channelStartRig, stage string) {
	t.Helper()
	// This short window is a negative readiness assertion, not a goroutine
	// startup watchdog. The setup/protocol facts were observed first.
	select {
	case err := <-rig.done:
		t.Fatalf("Start finished at %s before its own authenticated proc.exec declaration: %v", stage, err)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestChannelStartWaitsForAuthenticationAndItsOwnProtocol(t *testing.T) {
	rig := newChannelStartRig(t)
	assertChannelStartStillWaiting(t, rig, "SPDY setup only")
	pod := rig.launch.pod
	message := channelAdmissionHello{
		Session: pod.Labels["gc-session"], LaunchID: pod.Annotations["gc-launch-id"], PodName: pod.Name, PodUID: string(pod.UID),
		BootID: strings.Repeat("cd", 16), BoxVersion: "p2", NonceB: bytes.Repeat([]byte{0x42}, 32),
	}
	peer := channelAdmissionPeerFromData(t, rig.channel, message, rig.launch.secret.Data)
	protocolID := peer.prove(t)
	assertChannelStartStillWaiting(t, rig, "authenticated, protocol withheld")
	peer.answer(t, protocolID, []byte(`{"version":0,"capabilities":["proc.exec"],"locality":"remote"}`))
	select {
	case err := <-rig.done:
		if err != nil {
			t.Fatalf("Start rejected its authenticated, declared box: %v", err)
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("Start did not observe its box's protocol declaration")
	}
	for _, call := range rig.ops.execs {
		if call.container != "agent" && call.container != "stage" {
			t.Fatalf("Start changed the SPDY setup container: %+v", call)
		}
	}
	for _, action := range rig.client.Actions() {
		if action.GetResource().Resource == "secrets" && action.GetVerb() != "create" && action.GetVerb() != "update" {
			t.Fatalf("successful Start read/enumerated or prematurely deleted Secrets: %s", action.GetVerb())
		}
	}
}

func TestChannelStartActualSecretMountBootsTheRealBox(t *testing.T) {
	ready := make(chan struct{})
	rig := newChannelStartRigWithOptions(t, func(ops *channelStartOps) {
		ops.afterSetup = func(ctx context.Context) {
			select {
			case <-ready:
			case <-ctx.Done():
			}
		}
	}, WithChannelFirstConnectionTimeout(80*time.Millisecond))
	pod := rig.launch.pod
	rig.channel.boxFromData(t, rig.launch.secret.Data, pod.Labels["gc-session"], pod.Annotations["gc-launch-id"], pod.Name, string(pod.UID))
	close(ready)
	select {
	case err := <-rig.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("actual mounted Secret did not satisfy Start readiness")
	}
	// This timer is the assertion's subject: a ready launch stays usable
	// after its completed first-connection window would have expired.
	windowExpired := time.NewTimer(160 * time.Millisecond)
	defer windowExpired.Stop()
	select {
	case <-windowExpired.C:
	case <-rig.ctx.Done():
		t.Fatal("completed Start's caller ended before the window assertion")
	}
	out, code, err := rig.provider.Exec(t.Context(), "city/session", []string{"/bin/sh", "-c", "printf 'mounted\\000\\377'"})
	if err != nil || code != 0 || string(out) != "mounted\x00\xff" {
		t.Fatalf("provider-written Secret/real box round trip = %q, %d, %v", out, code, err)
	}
	// A steady Exec added no SPDY operation after the Start trace was sealed.
	for _, call := range rig.ops.execs {
		if len(call.cmd) >= 3 && strings.Contains(call.cmd[2], "mounted") {
			t.Fatal("post-start operation bypassed the authenticated box")
		}
	}
}

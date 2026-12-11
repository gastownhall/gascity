//go:build integration

package k8s

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	kuberuntime "k8s.io/apimachinery/pkg/runtime"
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
}

func newChannelStartRig(t *testing.T) *channelStartRig {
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
	channel := newChannelAdapterRig(t, func(c *boxchannel.HubConfig) { c.VerifyPod = p.verifyChannelPod })
	WithChannelHub(channel.hub)(p)
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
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
	return &channelStartRig{provider: p, ops: ops, client: client, channel: channel, launch: launch, done: done}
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
	rig := newChannelStartRig(t)
	pod := rig.launch.pod
	rig.channel.boxFromData(t, rig.launch.secret.Data, pod.Labels["gc-session"], pod.Annotations["gc-launch-id"], pod.Name, string(pod.UID))
	select {
	case err := <-rig.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("actual mounted Secret did not satisfy Start readiness")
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

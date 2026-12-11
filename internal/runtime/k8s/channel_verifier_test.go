package k8s

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8sfake "k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

	"github.com/gastownhall/gascity/internal/testutil"
)

const verifierLaunchID = "00112233445566778899aabbccddeeff"

func verifierPod() corev1.Pod {
	pod := informerPod("pod-probe", corev1.PodPending)
	pod.Annotations = map[string]string{"gc-launch-id": verifierLaunchID}
	return pod
}

// TestChannelVerifierUsesExactIdentityAndOneConfirmation owns C18's real
// direct-GET boundary with an independently seeded informer. The cache never
// authorizes admission. Pending is intentional: hello can precede Running.
func TestChannelVerifierUsesExactIdentityAndOneConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name          string
		cached        func(*corev1.Pod)
		direct        func(*corev1.Pod)
		getErr        error
		wantOK        bool
		cacheIsAbsent bool
	}{
		{name: "matching cached identity", wantOK: true},
		{name: "cache misses new pod", cacheIsAbsent: true, wantOK: true},
		{name: "hello beats UID event", cached: func(p *corev1.Pod) { p.UID = "old-uid" }, wantOK: true},
		{name: "hello beats launch event", cached: func(p *corev1.Pod) { p.Annotations["gc-launch-id"] = strings.Repeat("ab", 16) }, wantOK: true},
		{name: "cached session ignored", cached: func(p *corev1.Pod) { p.Labels["gc-session"] = "other-session" }, wantOK: true},
		{name: "stale positive cache after recreation", direct: func(p *corev1.Pod) {
			p.UID = "replacement-uid"
			p.Annotations["gc-launch-id"] = strings.Repeat("ab", 16)
		}},
		{name: "wrong direct UID", direct: func(p *corev1.Pod) { p.UID = "other-uid" }},
		{name: "superseded direct launch", direct: func(p *corev1.Pod) { p.Annotations["gc-launch-id"] = strings.Repeat("ab", 16) }},
		{name: "direct session ignored", direct: func(p *corev1.Pod) { p.Labels["gc-session"] = "other-session" }, wantOK: true},
		{name: "direct launch marker missing", direct: func(p *corev1.Pod) { delete(p.Annotations, "gc-launch-id") }},
		{name: "deleted pod absent cache", cacheIsAbsent: true, getErr: apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "pod-probe")},
		{name: "deleted pod positive cache", getErr: apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "pod-probe")},
		{name: "terminating exact pod", direct: func(p *corev1.Pod) { now := metav1.Now(); p.DeletionTimestamp = &now }},
		{name: "API unavailable", getErr: errors.New("injected pod GET outage")},
		{name: "forbidden", getErr: apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "pod-probe", errors.New("denied"))},
		{name: "deadline", getErr: context.DeadlineExceeded},
		{name: "canceled", getErr: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current, cached := verifierPod(), verifierPod()
			if tc.cached != nil {
				tc.cached(&cached)
			}
			if tc.direct != nil {
				tc.direct(&current)
			}
			var pods []corev1.Pod
			if !tc.cacheIsAbsent {
				pods = append(pods, cached)
			}
			p, fake, _, _ := informerProvider(t, pods...)
			fake.pods["pod-probe"] = current.DeepCopy()
			fake.getErr = tc.getErr
			ok, err := p.verifyChannelPod(t.Context(), "pod-probe", "pod-probe-uid", verifierLaunchID)
			wantErr := tc.getErr != nil && !apierrors.IsNotFound(tc.getErr)
			if ok != tc.wantOK || (err != nil) != wantErr {
				t.Errorf("pod verification = %t, %v; want admitted=%t", ok, err, tc.wantOK)
			}
			if wantErr && !errors.Is(err, tc.getErr) {
				t.Errorf("pod lookup cause = %v, want wrapped %v", err, tc.getErr)
			}
			if got := countInformerCalls(fake, "getPod"); got != 1 {
				t.Errorf("consistent GETs = %d, want exactly one", got)
			}
			if countInformerCalls(fake, "listPods") != 0 || countInformerCalls(fake, "execInPod") != 0 {
				t.Errorf("hello verification used LIST/exec instead of its single GET: %#v", fake.calls)
			}
		})
	}
}

// TestChannelVerifierDoesNotReadInformerReadiness keeps the verifier separate
// from the hub's pre-verification PodSynced gate (C18 sections 2 and 5h).
func TestChannelVerifierDoesNotReadInformerReadiness(t *testing.T) {
	for _, state := range []string{"absent", "unsynced", "stopped"} {
		t.Run(state, func(t *testing.T) {
			ctx, cancel := informerContext(t)
			defer cancel()
			fake := newFakeK8sOps()
			current := verifierPod()
			fake.pods[current.Name] = current.DeepCopy()
			p := newProviderWithOps(fake)
			if state != "absent" {
				source := newInformerSource(t, current)
				if state == "unsynced" {
					source.gate = make(chan struct{})
				}
				cache := newPodInformerRegistry().acquire(ctx, "context-a", "test-ns", source.listWatch())
				p.usePodInformer(cache)
				if state == "stopped" {
					syncInformer(ctx, t, cache)
					cancel()
					stopWait, endWait := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
					defer endWait()
					select {
					case <-cache.done():
					case <-stopWait.Done():
						t.Fatal("informer did not stop")
					}
				}
			}
			ok, err := p.verifyChannelPod(t.Context(), current.Name, string(current.UID), verifierLaunchID)
			if !ok || err != nil {
				t.Errorf("bare verifier with %s cache = %t, %v; want matching direct identity", state, ok, err)
			}
			if gets := countInformerCalls(fake, "getPod"); gets != 1 {
				t.Errorf("bare verifier with unusable cache made %d GETs, want one", gets)
			}
		})
	}
}

type cancelingChannelLookup struct {
	*fakeK8sOps
	entered chan struct{}
}

func (f *cancelingChannelLookup) getPod(ctx context.Context, name string) (*corev1.Pod, error) {
	f.calls = append(f.calls, fakeCall{method: "getPod", pod: name})
	select {
	case f.entered <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestChannelVerifierPodLookupHonorsHandshakeCancellation bounds the direct
// lookup on an attacker-supplied identity by the caller's handshake context.
func TestChannelVerifierPodLookupHonorsHandshakeCancellation(t *testing.T) {
	p, fake, _, _ := informerProvider(t)
	lookup := &cancelingChannelLookup{fakeK8sOps: fake, entered: make(chan struct{}, 1)}
	p.ops = lookup
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	watchdog, stop := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer stop()
	done := make(chan error, 1)
	go func() {
		ok, err := p.verifyChannelPod(ctx, "pod-probe", "pod-probe-uid", verifierLaunchID)
		if ok {
			done <- errors.New("canceled verification admitted the pod")
			return
		}
		done <- err
	}()
	select {
	case <-lookup.entered:
	case err := <-done:
		t.Fatalf("verifier did not reach its bounded confirmation: %v", err)
	case <-watchdog.Done():
		t.Fatal("verifier did not reach its pod lookup")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("canceled confirmation = %v, want context cancellation", err)
		}
	case <-watchdog.Done():
		t.Fatal("attacker-selected identity held verification after handshake cancellation")
	}
	if gets := countInformerCalls(fake, "getPod"); gets != 1 {
		t.Errorf("canceled lookup retried: %d GETs", gets)
	}
}

// TestChannelVerifierUsesConsistentGetOptions owns the real client adapter,
// so a fake-ops spy cannot hide a ResourceVersion="0" cache read.
func TestChannelVerifierUsesConsistentGetOptions(t *testing.T) {
	pod := verifierPod()
	client := k8sfake.NewClientset(&pod)
	p := newProviderWithOps(&realK8sOps{clientset: client, namespace: pod.Namespace})
	if ok, err := p.verifyChannelPod(t.Context(), pod.Name, string(pod.UID), verifierLaunchID); !ok || err != nil {
		t.Fatalf("matching API identity = %t, %v", ok, err)
	}
	actions := client.Actions()
	if len(actions) != 1 {
		t.Fatalf("hello actions = %#v; want exactly one GET", actions)
	}
	get, ok := actions[0].(clienttesting.GetActionImpl)
	if !ok || get.GetVerb() != "get" || get.GetResource().Resource != "pods" || get.GetName() != pod.Name || !reflect.DeepEqual(get.GetGetOptions(), metav1.GetOptions{}) {
		t.Errorf("consistent GET = %#v; want pod name and empty GetOptions", actions[0])
	}
}

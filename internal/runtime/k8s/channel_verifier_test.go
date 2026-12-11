package k8s

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/gastownhall/gascity/internal/testutil"
)

const verifierLaunchID = "00112233445566778899aabbccddeeff"

func verifierPod() corev1.Pod {
	pod := informerPod("pod-probe", corev1.PodPending)
	pod.Annotations = map[string]string{"gc-launch-id": verifierLaunchID}
	return pod
}

// TestChannelVerifierUsesExactIdentityAndOneConfirmation owns C18's real
// informer/accessor-to-direct-GET boundary, rather than substituting a fake
// core verifier. Pending is intentional: hello can precede the Running event.
func TestChannelVerifierUsesExactIdentityAndOneConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name          string
		cached        func(*corev1.Pod)
		direct        func(*corev1.Pod)
		getErr        error
		wantOK        bool
		wantGets      int
		cacheIsAbsent bool
	}{
		{name: "matching cached identity", wantOK: true},
		{name: "cache misses new pod", cacheIsAbsent: true, wantOK: true, wantGets: 1},
		{name: "hello beats UID event", cached: func(p *corev1.Pod) { p.UID = "old-uid" }, wantOK: true, wantGets: 1},
		{name: "hello beats launch event", cached: func(p *corev1.Pod) { p.Annotations["gc-launch-id"] = strings.Repeat("ab", 16) }, wantOK: true, wantGets: 1},
		{name: "cached session mismatch", cached: func(p *corev1.Pod) { p.Labels["gc-session"] = "other-session" }, wantOK: true, wantGets: 1},
		{name: "wrong direct name", cacheIsAbsent: true, direct: func(p *corev1.Pod) { p.Name = "other-pod" }, wantGets: 1},
		{name: "wrong direct UID", cacheIsAbsent: true, direct: func(p *corev1.Pod) { p.UID = "other-uid" }, wantGets: 1},
		{name: "superseded direct launch", cacheIsAbsent: true, direct: func(p *corev1.Pod) { p.Annotations["gc-launch-id"] = strings.Repeat("ab", 16) }, wantGets: 1},
		{name: "direct session mismatch", cacheIsAbsent: true, direct: func(p *corev1.Pod) { p.Labels["gc-session"] = "other-session" }, wantGets: 1},
		{name: "direct launch marker missing", cacheIsAbsent: true, direct: func(p *corev1.Pod) { delete(p.Annotations, "gc-launch-id") }, wantGets: 1},
		{name: "deleted pod", cacheIsAbsent: true, getErr: apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "pod-probe"), wantGets: 1},
		{name: "terminating pod", cacheIsAbsent: true, direct: func(p *corev1.Pod) { now := metav1.Now(); p.DeletionTimestamp = &now }, wantGets: 1},
		{name: "API unavailable", cacheIsAbsent: true, getErr: errors.New("injected pod GET outage"), wantGets: 1},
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
			ok, err := p.verifyChannelPod(t.Context(), "probe", "pod-probe", "pod-probe-uid", verifierLaunchID)
			if ok != tc.wantOK || (tc.wantOK && err != nil) {
				t.Errorf("pod verification = %t, %v; want admitted=%t", ok, err, tc.wantOK)
			}
			if tc.getErr != nil && !errors.Is(err, tc.getErr) {
				t.Errorf("pod lookup cause = %v, want wrapped %v", err, tc.getErr)
			}
			if got := countInformerCalls(fake, "getPod"); got != tc.wantGets {
				t.Errorf("direct confirmations = %d, want %d", got, tc.wantGets)
			}
			if countInformerCalls(fake, "listPods") != 0 || countInformerCalls(fake, "execInPod") != 0 {
				t.Errorf("hello verification used LIST/exec instead of its single GET: %#v", fake.calls)
			}
		})
	}
}

// TestChannelVerifierRefusesUnusableCacheDespiteMatchingDirectPod prevents
// direct confirmation from bypassing informer admission readiness.
func TestChannelVerifierRefusesUnusableCacheDespiteMatchingDirectPod(t *testing.T) {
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
			ok, err := p.verifyChannelPod(t.Context(), "probe", current.Name, string(current.UID), verifierLaunchID)
			if ok || err == nil || !strings.Contains(err.Error(), "pod_cache_unsynced") {
				t.Errorf("%s cache verification = %t, %v; want pod_cache_unsynced refusal", state, ok, err)
			}
			if gets := countInformerCalls(fake, "getPod"); gets != 1 {
				t.Errorf("unusable-cache direct confirmations = %d, want one without bypassing sync", gets)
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
		ok, err := p.verifyChannelPod(ctx, "probe", "pod-probe", "pod-probe-uid", verifierLaunchID)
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

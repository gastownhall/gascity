package k8s

import (
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/testutil"
)

// The binding is what lets a hub exist before the provider it answers for.
// Until a provider that reads the shared pod cache is bound, the hub's gate
// stays closed and its verifier refuses.
func TestChannelBindingRefusesUntilACacheBackedProviderIsBound(t *testing.T) {
	b := NewChannelBinding()
	if b.PodSynced() {
		t.Fatal("an unbound binding reported a synced pod cache")
	}
	if ok, err := b.VerifyPod(t.Context(), "pod", "uid", verifierLaunchID); ok || err == nil {
		t.Fatalf("an unbound binding verified a pod: ok=%v err=%v", ok, err)
	}

	// A provider that reads the API server directly is not the controller's:
	// it carries the hub for routing but never becomes the gate.
	direct := newProviderWithOps(newFakeK8sOps())
	b.Option(nil)(direct)
	if b.PodSynced() {
		t.Fatal("a provider without the shared pod cache opened the gate")
	}

	p, _, _, _ := informerProvider(t)
	b.Option(nil)(p)
	if !b.PodSynced() {
		t.Fatal("a synced cache-backed provider did not open the gate")
	}
	// The verifier is the provider's: an absent pod is refused.
	if ok, _ := b.VerifyPod(t.Context(), "absent", "uid", verifierLaunchID); ok {
		t.Fatal("an absent pod was admitted")
	}

	// A provider built later without the cache must not displace the bound one.
	b.Option(nil)(direct)
	if !b.PodSynced() {
		t.Fatal("a cache-less provider unbound the controller's provider")
	}
}

func TestChannelBindingGateClosesWhenTheCacheStops(t *testing.T) {
	ctx, cancel := informerContext(t)
	defer cancel()
	source := newInformerSource(t)
	cache := newPodInformerRegistry().acquire(ctx, "context-a", "test-ns", source.listWatch())
	syncInformer(ctx, t, cache)
	p := newProviderWithOps(newFakeK8sOps())
	p.usePodInformer(cache)
	b := NewChannelBinding()
	b.Option(nil)(p)
	if !b.PodSynced() {
		t.Fatal("gate closed on a synced cache")
	}
	cancel()
	wait, endWait := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer endWait()
	select {
	case <-cache.done():
	case <-wait.Done():
		t.Fatal("informer did not stop")
	}
	if b.PodSynced() {
		t.Fatal("gate stayed open on a stopped cache")
	}
}

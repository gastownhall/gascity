package k8s

import (
	"context"
	"errors"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/cache"
)

// EnablePodInformer opts this process into pod observation for ctx's lifetime.
// Compile-only declaration for the ga-32wgpy6x RED suite; the builder supplies
// the implementation and the controller wiring before GREEN.
func EnablePodInformer(_ context.Context) {}

var podInformerListWatcher = func(_ *realK8sOps) cache.ListerWatcher { return nil }

type (
	podInformerRegistry struct{}
	podInformer         struct{}
)

func newPodInformerRegistry() *podInformerRegistry { return &podInformerRegistry{} }

func (*podInformerRegistry) acquire(_ context.Context, _, _ string, _ cache.ListerWatcher) *podInformer {
	return &podInformer{}
}

func (*podInformer) waitForSync(_ context.Context) error {
	return errors.New("pod informer is not implemented")
}

func (*podInformer) done() <-chan struct{} { return nil }

func (*podInformer) fallbackCounts() map[string]uint64 { return nil }

func (*podInformer) pod(_ string) (*corev1.Pod, bool) { return nil, false }

func (*Provider) usePodInformer(_ *podInformer) {}

func (*Provider) podInformer() *podInformer { return nil }

func (*Provider) sessionPods(_ context.Context, _, _ string) ([]corev1.Pod, error) {
	return nil, errors.New("pod informer is not implemented")
}

package k8s

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kuberuntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/tools/cache"
)

// podInformerSelector is the one label selector the shared informer lists and
// watches: every pod this provider creates carries a gc-session label, so an
// existence selector keeps unrelated namespace pods out of the cache.
const podInformerSelector = "gc-session"

// Fallback reasons. Each reason is counted on every direct read it causes and
// logged once per informer.
const (
	fallbackNotSynced   = "not-synced"
	fallbackStopped     = "stopped"
	fallbackUnsupported = "unsupported-selector"
)

// podInformerKey identifies one shared cache: pods in one namespace of one
// kubeconfig context.
type podInformerKey struct{ context, namespace string }

// podInformerRegistry holds at most one live informer per (context, namespace),
// so every provider in the process shares a single LIST and WATCH.
type podInformerRegistry struct {
	mu        sync.Mutex
	informers map[podInformerKey]*podInformer
}

func newPodInformerRegistry() *podInformerRegistry {
	return &podInformerRegistry{informers: make(map[podInformerKey]*podInformer)}
}

// acquire returns the live informer for (kubeContext, namespace), starting one
// from lw when none exists or the previous one has stopped. The informer runs
// until ctx is canceled; a later caller's lw is ignored while one is live.
func (r *podInformerRegistry) acquire(ctx context.Context, kubeContext, namespace string, lw cache.ListerWatcher) *podInformer {
	key := podInformerKey{context: kubeContext, namespace: namespace}
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing := r.informers[key]; existing != nil && !existing.stopped() {
		return existing
	}
	c := startPodInformer(ctx, lw)
	r.informers[key] = c
	return c
}

// podInformer is a namespaced, synced-or-not view of session pods. Its
// accessors never block; a caller that finds it unusable reads the API server
// directly and the informer counts that fallback.
type podInformer struct {
	store      cache.Store
	controller cache.Controller
	doneCh     chan struct{}
	source     *scopedPodSource

	mu        sync.Mutex
	fallbacks map[string]uint64
	logged    map[string]bool
}

func startPodInformer(ctx context.Context, lw cache.ListerWatcher) *podInformer {
	source := &scopedPodSource{inner: cache.ToListerWatcherWithContext(lw)}
	store, controller := cache.NewInformerWithOptions(cache.InformerOptions{
		ListerWatcher: source,
		ObjectType:    &corev1.Pod{},
		Handler:       cache.ResourceEventHandlerFuncs{},
		ResyncPeriod:  0,
		Transform:     stripManagedFields,
	})
	c := &podInformer{
		store:      store,
		controller: controller,
		doneCh:     make(chan struct{}),
		source:     source,
		fallbacks:  make(map[string]uint64),
		logged:     make(map[string]bool),
	}
	go func() {
		defer close(c.doneCh)
		controller.RunWithContext(ctx)
	}()
	return c
}

// stripManagedFields drops server-side-apply bookkeeping, the bulk of a pod's
// size, which no reader of the cache uses.
func stripManagedFields(obj any) (any, error) {
	if pod, ok := obj.(*corev1.Pod); ok {
		pod.ManagedFields = nil
	}
	return obj, nil
}

// scopedPodSource pins every LIST and WATCH to the informer's label selector
// and opts out of streamed initial lists, so the source sees exactly one LIST
// followed by one WATCH. It remembers the last LIST failure for diagnostics.
type scopedPodSource struct {
	inner cache.ListerWatcherWithContext

	mu      sync.Mutex
	lastErr error
}

// IsWatchListSemanticsUnSupported makes client-go use LIST then WATCH.
func (*scopedPodSource) IsWatchListSemanticsUnSupported() bool { return true }

func (s *scopedPodSource) scope(opts metav1.ListOptions) metav1.ListOptions {
	opts.LabelSelector = podInformerSelector
	opts.FieldSelector = ""
	return opts
}

func (s *scopedPodSource) ListWithContext(ctx context.Context, opts metav1.ListOptions) (kuberuntime.Object, error) {
	list, err := s.inner.ListWithContext(ctx, s.scope(opts))
	s.mu.Lock()
	s.lastErr = err
	s.mu.Unlock()
	return list, err
}

func (s *scopedPodSource) WatchWithContext(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error) {
	return s.inner.WatchWithContext(ctx, s.scope(opts))
}

func (s *scopedPodSource) List(opts metav1.ListOptions) (kuberuntime.Object, error) {
	return s.ListWithContext(context.Background(), opts)
}

func (s *scopedPodSource) Watch(opts metav1.ListOptions) (watch.Interface, error) {
	return s.WatchWithContext(context.Background(), opts)
}

func (s *scopedPodSource) listErr() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

// done is closed once the informer has stopped.
func (c *podInformer) done() <-chan struct{} { return c.doneCh }

func (c *podInformer) stopped() bool {
	select {
	case <-c.doneCh:
		return true
	default:
		return false
	}
}

// waitForSync blocks until the initial LIST has populated the cache, ctx ends,
// or the informer stops.
func (c *podInformer) waitForSync(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-c.doneCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	if !cache.WaitForCacheSync(ctx.Done(), c.controller.HasSynced) {
		if err := c.source.listErr(); err != nil {
			return fmt.Errorf("pod informer did not sync: %w", err)
		}
		return errors.New("pod informer did not sync")
	}
	return nil
}

// pod returns a copy of the cached pod with that name. The copy carries every
// field the cache keeps (name, UID, phase, deletion timestamp, container
// statuses with waiting reason and message for init and app containers,
// conditions, labels and annotations); managed fields are never cached.
func (c *podInformer) pod(name string) (*corev1.Pod, bool) {
	for _, obj := range c.store.List() {
		if pod, ok := obj.(*corev1.Pod); ok && pod.Name == name {
			return pod.DeepCopy(), true
		}
	}
	return nil, false
}

// fallbackCounts reports, per reason, how many reads bypassed the cache.
func (c *podInformer) fallbackCounts() map[string]uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]uint64, len(c.fallbacks))
	for reason, n := range c.fallbacks {
		out[reason] = n
	}
	return out
}

// noteFallback counts one direct read and logs its reason the first time.
func (c *podInformer) noteFallback(reason string, log io.Writer) {
	c.mu.Lock()
	c.fallbacks[reason]++
	first := !c.logged[reason]
	c.logged[reason] = true
	c.mu.Unlock()
	if !first || log == nil {
		return
	}
	detail := ""
	if reason == fallbackNotSynced {
		if err := c.source.listErr(); err != nil {
			detail = fmt.Sprintf(" (last list error %q)", err.Error())
		}
	}
	fmt.Fprintf(log, "gc: k8s pod informer %s%s; reading pods directly\n", reason, detail) //nolint:errcheck // best-effort diagnostics
}

// supportedPodSelector reports whether the cache can answer selector and
// field, and returns the match it implies. Only gc-session=<label>,
// app=gc-agent and the status.phase=Running field are served.
func supportedPodSelector(selector, field string) (label, value string, running, ok bool) {
	switch field {
	case "":
	case "status.phase=Running":
		running = true
	default:
		return "", "", false, false
	}
	label, value, found := strings.Cut(selector, "=")
	if !found || value == "" || strings.ContainsAny(value, " ,()!=") {
		return "", "", false, false
	}
	switch label {
	case "gc-session":
	case "app":
		if value != "gc-agent" {
			return "", "", false, false
		}
	default:
		return "", "", false, false
	}
	return label, value, running, true
}

// list serves selector and field from the cache, sorted by pod name and
// deep-copied. ok is false, with the reason, when the cache cannot answer.
func (c *podInformer) list(selector, field string) (pods []corev1.Pod, reason string, ok bool) {
	label, value, running, supported := supportedPodSelector(selector, field)
	if !supported {
		return nil, fallbackUnsupported, false
	}
	if c.stopped() {
		return nil, fallbackStopped, false
	}
	if !c.controller.HasSynced() {
		return nil, fallbackNotSynced, false
	}
	for _, obj := range c.store.List() {
		pod, isPod := obj.(*corev1.Pod)
		if !isPod || pod.Labels[label] != value {
			continue
		}
		if running && pod.Status.Phase != corev1.PodRunning {
			continue
		}
		pods = append(pods, *pod.DeepCopy())
	}
	sort.Slice(pods, func(i, j int) bool { return pods[i].Name < pods[j].Name })
	return pods, "", true
}

// usePodInformer routes this provider's session-pod observations through c.
func (p *Provider) usePodInformer(c *podInformer) { p.informer = c }

// podInformer returns the informer serving this provider, or nil when the
// provider reads the API server directly.
func (p *Provider) podInformer() *podInformer { return p.informer }

// sessionPods lists pods for selector and field. A cache-served empty answer
// is confirmed with one direct list.
func (p *Provider) sessionPods(ctx context.Context, selector, field string) ([]corev1.Pod, error) {
	return p.servePods(ctx, selector, field, func(pods []corev1.Pod) bool { return len(pods) > 0 })
}

// servePods answers from the pod informer when it is usable. positive says
// whether the cached pods answer the caller's question; when they do not, one
// direct list confirms the negative before the caller acts on it. An unusable
// informer or an unsupported selector falls back to a counted direct list.
func (p *Provider) servePods(ctx context.Context, selector, field string, positive func([]corev1.Pod) bool) ([]corev1.Pod, error) {
	c := p.informer
	if c == nil {
		return p.ops.listPods(ctx, selector, field)
	}
	pods, reason, ok := c.list(selector, field)
	if !ok {
		c.noteFallback(reason, p.stderr)
		return p.ops.listPods(ctx, selector, field)
	}
	if positive(pods) {
		return pods, nil
	}
	return p.ops.listPods(ctx, selector, field)
}

// processPodInformers is the process-level opt-in: only a controller enables
// it, so CLI helpers and pollers never start a LIST/WATCH. Several opt-ins
// (one per city a supervisor runs) share one registry whose lifetime is the
// union of theirs: the informers stop when the last opt-in context ends.
var processPodInformers struct {
	mu       sync.Mutex
	active   int
	ctx      context.Context
	cancel   context.CancelFunc
	registry *podInformerRegistry
}

// EnablePodInformer opts this process into shared pod informers until ctx
// ends. Providers constructed while any opt-in is live attach one informer per
// (context, namespace); once every opt-in has ended the informers stop and
// reads go direct.
func EnablePodInformer(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	processPodInformers.mu.Lock()
	if processPodInformers.active == 0 {
		processPodInformers.ctx, processPodInformers.cancel = context.WithCancel(context.Background())
		processPodInformers.registry = newPodInformerRegistry()
	}
	processPodInformers.active++
	processPodInformers.mu.Unlock()
	context.AfterFunc(ctx, releasePodInformerOptIn)
}

func releasePodInformerOptIn() {
	processPodInformers.mu.Lock()
	defer processPodInformers.mu.Unlock()
	processPodInformers.active--
	if processPodInformers.active == 0 {
		processPodInformers.cancel()
		processPodInformers.ctx, processPodInformers.cancel, processPodInformers.registry = nil, nil, nil
	}
}

// attachPodInformer gives p the shared informer for its (context, namespace)
// while a controller opt-in is live.
func attachPodInformer(p *Provider, ops *realK8sOps) {
	processPodInformers.mu.Lock()
	defer processPodInformers.mu.Unlock()
	if processPodInformers.registry == nil {
		return
	}
	p.informer = processPodInformers.registry.acquire(processPodInformers.ctx, p.k8sContext, p.namespace, podInformerListWatcher(ops))
}

// podInformerListWatcher builds the namespaced pod source for ops. Tests
// replace it to avoid a cluster.
var podInformerListWatcher = func(ops *realK8sOps) cache.ListerWatcher {
	pods := ops.clientset.CoreV1().Pods(ops.namespace)
	return &cache.ListWatch{
		ListWithContextFunc: func(ctx context.Context, opts metav1.ListOptions) (kuberuntime.Object, error) {
			return pods.List(ctx, opts)
		},
		WatchFuncWithContext: func(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error) {
			return pods.Watch(ctx, opts)
		},
	}
}

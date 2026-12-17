package k8s

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kuberuntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/tools/cache"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/testutil"
)

// informerSource controls the initial LIST and watch events without a cluster
// or fake clientset. All goroutine observations use channels or cache barriers.
type informerSource struct {
	mu             sync.Mutex
	lists, watches int
	items          []corev1.Pod
	listErr        error
	gate           <-chan struct{}
	listed         chan struct{}
	watched        chan struct{}
	watcher        *watch.RaceFreeFakeWatcher
	options        []metav1.ListOptions
}

func newInformerSource(t *testing.T, pods ...corev1.Pod) *informerSource {
	t.Helper()
	s := &informerSource{items: pods, listed: make(chan struct{}, 100), watched: make(chan struct{}, 100), watcher: watch.NewRaceFreeFake()}
	t.Cleanup(s.watcher.Stop)
	return s
}

func (s *informerSource) listWatch() cache.ListerWatcher {
	return &cache.ListWatch{
		ListWithContextFunc: func(ctx context.Context, opts metav1.ListOptions) (kuberuntime.Object, error) {
			s.mu.Lock()
			s.lists++
			s.options = append(s.options, opts)
			s.mu.Unlock()
			select {
			case s.listed <- struct{}{}:
			default:
			}
			if s.gate != nil {
				select {
				case <-s.gate:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if s.listErr != nil {
				return nil, s.listErr
			}
			return &corev1.PodList{ListMeta: metav1.ListMeta{ResourceVersion: "1"}, Items: s.items}, nil
		},
		WatchFuncWithContext: func(_ context.Context, opts metav1.ListOptions) (watch.Interface, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.watches++
			s.options = append(s.options, opts)
			s.watched <- struct{}{}
			return s.watcher, nil
		},
	}
}

func (s *informerSource) counts() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lists, s.watches
}

func informerContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
	t.Cleanup(cancel)
	return ctx, cancel
}

func informerPod(name string, phase corev1.PodPhase) corev1.Pod {
	return corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: "test-ns", UID: types.UID(name + "-uid"), ResourceVersion: "1",
			Labels: map[string]string{"app": "gc-agent", "gc-session": "probe"},
		},
		Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: "agent", Env: []corev1.EnvVar{{Name: "GC_SESSION_ID", Value: "session-probe"}}}}},
		Status: corev1.PodStatus{Phase: phase},
	}
}

func syncInformer(ctx context.Context, t *testing.T, c *podInformer) {
	t.Helper()
	if err := c.waitForSync(ctx); err != nil {
		t.Fatalf("initial pod informer sync: %v", err)
	}
}

func informerProvider(t *testing.T, pods ...corev1.Pod) (*Provider, *fakeK8sOps, *podInformer, *informerSource) {
	t.Helper()
	ctx, _ := informerContext(t)
	s := newInformerSource(t, pods...)
	c := newPodInformerRegistry().acquire(ctx, "context-a", "test-ns", s.listWatch())
	f := newFakeK8sOps()
	p := newProviderWithOps(f)
	p.usePodInformer(c)
	syncInformer(ctx, t, c)
	awaitInformerWatch(ctx, t, s)
	return p, f, c, s
}

func awaitInformerWatch(ctx context.Context, t *testing.T, s *informerSource) {
	t.Helper()
	select {
	case <-s.watched:
	case <-ctx.Done():
		t.Fatal("informer did not start its WATCH")
	}
}

func countInformerCalls(f *fakeK8sOps, method string) int {
	n := 0
	for _, call := range f.calls {
		if call.method == method {
			n++
		}
	}
	return n
}

func TestPodInformerSteadyStateSessionOperations(t *testing.T) {
	p, f, _, source := informerProvider(t, informerPod("pod-probe", corev1.PodRunning))
	f.pods["pod-probe"] = ptrInformerPod(informerPod("pod-probe", corev1.PodRunning))
	for i := 0; i < 50; i++ {
		switch i % 8 {
		case 0:
			got, err := p.ObserveLivenessWithError("probe", []string{"worker"})
			if err != nil || !got.Running || !got.Alive {
				t.Fatalf("liveness = %+v, %v", got, err)
			}
		case 1:
			if !p.ProcessAlive("probe", []string{"worker"}) {
				t.Fatal("cached live process reported absent")
			}
		case 2:
			got, err := p.GetMeta("probe", "GC_SESSION_ID")
			if err != nil || got != "session-probe" {
				t.Fatalf("identity = %q, %v", got, err)
			}
		case 3:
			if !p.IsRunning("probe") {
				t.Fatal("cached running session reported absent")
			}
		case 4:
			if err := p.SetMeta("probe", "TEST_KEY", "value"); err != nil {
				t.Fatal(err)
			}
		case 5:
			if _, err := p.Peek("probe", 10); err != nil {
				t.Fatal(err)
			}
		case 6:
			if err := p.Nudge("probe", runtime.TextContent("hello")); err != nil {
				t.Fatal(err)
			}
		case 7:
			if _, code, err := p.Exec(context.Background(), "probe", []string{"true"}); err != nil || code != 0 {
				t.Fatalf("exec = %d, %v", code, err)
			}
		}
	}
	for _, method := range []string{"listPods", "getPod"} {
		if got := countInformerCalls(f, method); got != 0 {
			t.Errorf("50 synced operations made %d direct %s calls, want 0", got, method)
		}
	}
	if lists, watches := source.counts(); lists != 1 || watches != 1 {
		t.Errorf("LIST/WATCH = %d/%d, want 1/1", lists, watches)
	}
}

func ptrInformerPod(p corev1.Pod) *corev1.Pod { return &p }

func TestPodInformerSharesContextAndNamespace(t *testing.T) {
	ctx, _ := informerContext(t)
	r := newPodInformerRegistry()
	a := newInformerSource(t, informerPod("pod-probe", corev1.PodRunning))
	b := newInformerSource(t)
	first := r.acquire(ctx, "context-a", "test-ns", a.listWatch())
	second := r.acquire(ctx, "context-a", "test-ns", b.listWatch())
	syncInformer(ctx, t, first)
	syncInformer(ctx, t, second)
	awaitInformerWatch(ctx, t, a)
	for _, c := range []*podInformer{first, second} {
		p := newProviderWithOps(newFakeK8sOps())
		p.usePodInformer(c)
		if !p.IsRunning("probe") {
			t.Fatal("a shared provider did not see the cached pod")
		}
	}
	if l, w := a.counts(); l != 1 || w != 1 {
		t.Errorf("shared source = %d/%d, want 1/1", l, w)
	}
	if l, w := b.counts(); l != 0 || w != 0 {
		t.Errorf("duplicate source = %d/%d, want 0/0", l, w)
	}
	for _, key := range []struct{ context, namespace string }{{"context-a", "other-ns"}, {"context-b", "test-ns"}} {
		s := newInformerSource(t)
		syncInformer(ctx, t, r.acquire(ctx, key.context, key.namespace, s.listWatch()))
		awaitInformerWatch(ctx, t, s)
		if l, w := s.counts(); l != 1 || w != 1 {
			t.Errorf("independent key %+v = %d/%d, want 1/1", key, l, w)
		}
	}
	// The informer must remain namespaced, exist-label scoped and unfiltered
	// by phase so pending pods and their failure details remain available.
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, opts := range a.options {
		if opts.LabelSelector != "gc-session" || opts.FieldSelector != "" {
			t.Errorf("informer selectors = %q/%q, want gc-session/empty", opts.LabelSelector, opts.FieldSelector)
		}
	}
}

// Exercise the shipped constructors as well as the injected registry. This
// catches an opt-in that never reaches realK8sOps, or a registry accidentally
// allocated afresh for each raw/seam-backed provider.
func TestPodInformerOptInReachesProductionConstructors(t *testing.T) {
	clearSchedulingEnv(t)
	clearDoltAndCityEnv(t)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	t.Setenv("GC_K8S_CONTEXT", "context-a")
	t.Setenv("GC_K8S_NAMESPACE", "test-ns")
	ctx, cancel := informerContext(t)
	pod := informerPod("pod-probe", corev1.PodRunning)
	firstSource, otherSource := newInformerSource(t, pod), newInformerSource(t, pod)
	oldSource := podInformerListWatcher
	t.Cleanup(func() { podInformerListWatcher = oldSource })
	podInformerListWatcher = func(ops *realK8sOps) cache.ListerWatcher {
		switch ops.namespace {
		case "test-ns":
			return firstSource.listWatch()
		case "other-ns":
			return otherSource.listWatch()
		default:
			t.Errorf("unexpected informer namespace %q", ops.namespace)
			return firstSource.listWatch()
		}
	}
	// Building a real client does not contact this deliberately unreachable
	// endpoint. LIST/WATCH uses the injected source; direct operations use the
	// same recording fake as the provider's existing tests.
	kubeconfig := "apiVersion: v1\nkind: Config\nclusters:\n- name: fixture\n  cluster:\n    server: https://k8s-fixture.invalid\ncontexts:\n- name: context-a\n  context:\n    cluster: fixture\ncurrent-context: context-a\n"
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(path, []byte(kubeconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
	cli, err := NewProvider()
	if err != nil {
		t.Fatal(err)
	}
	if cli.podInformer() != nil {
		t.Fatal("CLI constructor attached an informer without opt-in")
	}
	if l, w := firstSource.counts(); l != 0 || w != 0 {
		t.Fatalf("CLI constructor started observation: LIST/WATCH %d/%d", l, w)
	}
	cliOps := newFakeK8sOps()
	cliOps.pods[pod.Name] = pod.DeepCopy()
	cli.ops = cliOps
	if got, err := cli.GetMeta("probe", "GC_SESSION_ID"); err != nil || got != "session-probe" {
		t.Fatalf("direct CLI identity = %q, %v", got, err)
	}
	if got := countInformerCalls(cliOps, "listPods"); got != 1 {
		t.Errorf("CLI direct lists = %d, want 1", got)
	}
	EnablePodInformer(ctx)
	first, err := NewProvider()
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := NewSeamBackedWithConfig(PodSecurityConfig{}, nil, nil, WithCityName("fixture-city"))
	if err != nil {
		t.Fatal(err)
	}
	second := wrapped.(*seamBackedProvider).raw
	for _, p := range []*Provider{first, second} {
		if p.podInformer() == nil {
			t.Fatal("opted-in production constructor did not attach a pod informer")
		}
		syncInformer(ctx, t, p.podInformer())
	}
	awaitInformerWatch(ctx, t, firstSource)
	if first.podInformer() != second.podInformer() {
		t.Fatal("raw and seam-backed constructors did not share their informer")
	}
	if l, w := firstSource.counts(); l != 1 || w != 1 {
		t.Errorf("shared constructor LIST/WATCH = %d/%d, want 1/1", l, w)
	}
	for _, p := range []*Provider{first, second} {
		p.ops = newFakeK8sOps() // direct source has no pod; only the cache can answer.
		if got, err := p.GetMeta("probe", "GC_SESSION_ID"); err != nil || got != "session-probe" {
			t.Fatalf("cached identity = %q, %v", got, err)
		}
		if got := countInformerCalls(p.ops.(*fakeK8sOps), "listPods"); got != 0 {
			t.Errorf("synced constructor read added %d direct LISTs, want 0", got)
		}
	}
	t.Setenv("GC_K8S_NAMESPACE", "other-ns")
	third, err := NewProvider()
	if err != nil {
		t.Fatal(err)
	}
	if third.podInformer() == nil {
		t.Fatal("second namespace did not attach an informer")
	}
	syncInformer(ctx, t, third.podInformer())
	awaitInformerWatch(ctx, t, otherSource)
	if third.podInformer() == first.podInformer() {
		t.Fatal("different namespaces shared a cache")
	}
	if l, w := otherSource.counts(); l != 1 || w != 1 {
		t.Errorf("other namespace LIST/WATCH = %d/%d, want 1/1", l, w)
	}
	cancel()
	for _, c := range []*podInformer{first.podInformer(), third.podInformer()} {
		awaitInformerDone(t, c.done())
	}
	first.ops = cliOps
	cliOps.calls = nil
	if got, err := first.GetMeta("probe", "GC_SESSION_ID"); err != nil || got != "session-probe" {
		t.Fatalf("post-cancel direct identity = %q, %v", got, err)
	}
	if got := countInformerCalls(cliOps, "listPods"); got != 1 {
		t.Errorf("post-stop direct lists = %d, want 1", got)
	}
}

func TestPodInformerSortsAndFiltersPods(t *testing.T) {
	other := informerPod("pod-other", corev1.PodRunning)
	other.Labels["gc-session"] = "other"
	p, _, c, source := informerProvider(t, informerPod("pod-z", corev1.PodRunning), informerPod("pod-pending", corev1.PodPending), other)
	a := informerPod("pod-a", corev1.PodRunning)
	source.watcher.Add(&a)
	ctx, _ := informerContext(t)
	if !cache.WaitForCacheSync(ctx.Done(), func() bool { _, ok := c.pod(a.Name); return ok }) {
		t.Fatal("out-of-order watch event did not reach cache")
	}
	for _, tc := range []struct {
		selector, field string
		want            []string
	}{
		{"gc-session=probe", "status.phase=Running", []string{"pod-a", "pod-z"}},
		{"gc-session=probe", "", []string{"pod-a", "pod-pending", "pod-z"}},
		{"app=gc-agent", "status.phase=Running", []string{"pod-a", "pod-other", "pod-z"}},
	} {
		pods, err := p.sessionPods(context.Background(), tc.selector, tc.field)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, pod := range pods {
			got = append(got, pod.Name)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s/%s = %v, want %v", tc.selector, tc.field, got, tc.want)
		}
	}
}

func TestPodInformerConfirmsNegativesDirectly(t *testing.T) {
	for _, state := range []string{"empty", "pending", "running"} {
		for _, op := range []string{"liveness", "process", "identity", "running", "metadata"} {
			t.Run(state+"/"+op, func(t *testing.T) {
				var pods []corev1.Pod
				if state != "empty" {
					phase := corev1.PodPending
					if state == "running" {
						phase = corev1.PodRunning
					}
					pods = []corev1.Pod{informerPod("cached", phase)}
				}
				p, f, _, _ := informerProvider(t, pods...)
				f.pods["live"] = ptrInformerPod(informerPod("live", corev1.PodRunning))
				f.pods["live"].Spec.Containers[0].Env[0].Value = "direct-session"
				wantPod, wantIdentity := "live", "direct-session"
				if state == "running" {
					wantPod, wantIdentity = "cached", "session-probe"
				}
				switch op {
				case "liveness":
					got, err := p.ObserveLivenessWithError("probe", nil)
					if err != nil || !got.Running {
						t.Fatalf("liveness = %+v, %v", got, err)
					}
				case "process":
					if !p.ProcessAlive("probe", []string{"worker"}) {
						t.Fatal("false process absence")
					}
				case "identity":
					got, err := p.GetMeta("probe", "GC_SESSION_ID")
					if err != nil || got != wantIdentity {
						t.Fatalf("identity = %q, %v, want %q", got, err, wantIdentity)
					}
				case "running":
					if !p.IsRunning("probe") {
						t.Fatal("false session absence")
					}
				case "metadata":
					if err := p.SetMeta("probe", "TEST_KEY", "value"); err != nil {
						t.Fatal(err)
					}
					if countInformerCalls(f, "execInPod") != 1 {
						t.Fatal("metadata did not reach a pod")
					}
				}
				want := 1
				if state == "running" {
					want = 0
				}
				if got := countInformerCalls(f, "listPods"); got != want {
					t.Errorf("direct lists = %d, want %d", got, want)
				}
				for _, call := range f.calls {
					if call.method == "execInPod" && call.pod != wantPod {
						t.Errorf("exec pod = %q, want %q", call.pod, wantPod)
					}
				}
			})
		}
	}
}

// A cached running pod whose agent container status says it is not running
// makes probeTmuxLiveness answer a definitive negative without exec, so a
// lagging watch must not decide it: liveness confirms it with one direct list.
func TestPodInformerConfirmsStaleContainerStatusDirectly(t *testing.T) {
	for _, stale := range []struct {
		name  string
		state corev1.ContainerState
	}{
		{"terminated", corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1}}},
		{"waiting", corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}},
	} {
		for _, outcome := range []string{"recovered", "confirmation-fails", "really-crashed"} {
			t.Run(stale.name+"/"+outcome, func(t *testing.T) {
				cached := informerPod("cached", corev1.PodRunning)
				cached.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "agent", State: stale.state}}
				p, f, _, _ := informerProvider(t, cached)
				direct := informerPod("cached", corev1.PodRunning)
				switch outcome {
				case "recovered":
					direct.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "agent", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}
				case "confirmation-fails":
					f.listErr = errors.New("apiserver unavailable")
				case "really-crashed":
					direct.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "agent", State: stale.state}}
				}
				f.pods["cached"] = &direct
				got, err := p.ObserveLivenessWithError("probe", nil)
				switch outcome {
				case "recovered":
					if err != nil || !got.Running {
						t.Fatalf("liveness = %+v, %v, want running from the direct list", got, err)
					}
					execs := 0
					for _, call := range f.calls {
						if call.method == "execInPod" {
							execs++
							if call.pod != "cached" {
								t.Errorf("exec pod = %q, want cached", call.pod)
							}
						}
					}
					if execs == 0 {
						t.Error("recovered pod was not probed by exec")
					}
				case "confirmation-fails":
					if !errors.Is(err, runtime.ErrRuntimeUnavailable) || !errors.Is(err, f.listErr) {
						t.Fatalf("confirmation error = %v, want unavailable and original cause", err)
					}
				case "really-crashed":
					if err != nil || got != (runtime.Liveness{}) {
						t.Fatalf("liveness = %+v, %v, want definitive stopped", got, err)
					}
				}
				if n := countInformerCalls(f, "listPods"); n != 1 {
					t.Errorf("direct lists = %d, want 1", n)
				}
			})
		}
	}
}

func TestPodInformerNegativeReadFailureIsUncertain(t *testing.T) {
	p, f, _, _ := informerProvider(t)
	f.listErr = errors.New("apiserver unavailable")
	_, err := p.ObserveLivenessWithError("probe", nil)
	if !errors.Is(err, runtime.ErrRuntimeUnavailable) || !errors.Is(err, f.listErr) {
		t.Fatalf("negative confirmation error = %v, want unavailable and original cause", err)
	}
	if got := countInformerCalls(f, "listPods"); got != 1 {
		t.Errorf("confirmation lists = %d, want 1", got)
	}
}

func TestPodInformerUnusableFallsBackAndCounts(t *testing.T) {
	for _, state := range []string{"not-synced", "initial-sync-failed", "stopped"} {
		t.Run(state, func(t *testing.T) {
			ctx, cancel := informerContext(t)
			s := newInformerSource(t)
			if state == "not-synced" {
				s.gate = make(chan struct{})
			}
			if state == "initial-sync-failed" {
				s.listErr = errors.New("list forbidden")
			}
			c := newPodInformerRegistry().acquire(ctx, "context-a", "test-ns", s.listWatch())
			if state == "stopped" {
				syncInformer(ctx, t, c)
				cancel()
				awaitInformerDone(t, c.done())
			} else {
				select {
				case <-s.listed:
				case <-ctx.Done():
					t.Fatal("initial LIST never attempted")
				}
			}
			f := newFakeK8sOps()
			f.pods["live"] = ptrInformerPod(informerPod("live", corev1.PodRunning))
			p := newProviderWithOps(f)
			var log informerLog
			p.stderr = &log
			p.usePodInformer(c)
			for i := 0; i < 2; i++ {
				got, err := p.ObserveLivenessWithError("probe", nil)
				if err != nil || !got.Running {
					t.Fatalf("fallback = %+v, %v, want direct live pod", got, err)
				}
			}
			if got := countInformerCalls(f, "listPods"); got != 2 {
				t.Errorf("fallback lists = %d, want 2", got)
			}
			assertInformerFallback(t, c, &log, 2)
		})
	}
}

type informerLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *informerLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}
func (l *informerLog) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.buf.String() }

func assertInformerFallback(t *testing.T, c *podInformer, log *informerLog, want uint64) {
	t.Helper()
	var got uint64
	for _, n := range c.fallbackCounts() {
		got += n
	}
	if got != want {
		t.Errorf("fallback count = %d, want %d", got, want)
	}
	if got := strings.Count(strings.TrimSpace(log.String()), "\n") + 1; strings.TrimSpace(log.String()) == "" || got != 1 {
		t.Errorf("fallback logs = %q, want one nonempty once-per-reason line", log.String())
	}
}

func TestPodInformerUnsupportedSelectorsFallBack(t *testing.T) {
	for _, tc := range []struct{ selector, field string }{
		{"gc-session in (probe)", ""},
		{"app=other", ""},
		{"", ""},
		{"gc-session!=probe", ""},
		{"gc-session=probe,other=value", ""},
		{"gc-session=probe", "metadata.name=live"},
		{"gc-session=probe", "status.phase=Pending"},
	} {
		t.Run(tc.selector+"/"+tc.field, func(t *testing.T) {
			p, f, c, _ := informerProvider(t, informerPod("cached", corev1.PodRunning))
			var log informerLog
			p.stderr = &log
			for i := 0; i < 2; i++ {
				if _, err := p.sessionPods(context.Background(), tc.selector, tc.field); err != nil {
					t.Fatal(err)
				}
			}
			if got := countInformerCalls(f, "listPods"); got != 2 {
				t.Errorf("unsupported selector direct lists = %d, want 2", got)
			}
			assertInformerFallback(t, c, &log, 2)
		})
	}
}

func TestPodInformerDestructiveAndCompleteListingsStayDirect(t *testing.T) {
	for _, op := range []string{"start", "stop", "list-running"} {
		t.Run(op, func(t *testing.T) {
			p, f, _, _ := informerProvider(t, informerPod("cached-only", corev1.PodRunning))
			addAgedRunningPod(f, "apiserver-live", "probe")
			switch op {
			case "start":
				if err := p.Start(context.Background(), "probe", runtime.Config{Command: "true"}); !errors.Is(err, runtime.ErrSessionExists) {
					t.Fatalf("Start = %v, want existing direct pod", err)
				}
			case "stop":
				if err := p.Stop("probe"); err != nil {
					t.Fatal(err)
				}
				if got := deletedPods(f); !reflect.DeepEqual(got, []string{"apiserver-live"}) {
					t.Fatalf("deleted %v, want direct pod only", got)
				}
			case "list-running":
				got, err := p.ListRunning("")
				if err != nil || !reflect.DeepEqual(got, []string{"probe"}) {
					t.Fatalf("ListRunning = %v, %v", got, err)
				}
				if !p.ListRunningComplete() {
					t.Fatal("direct listing lost completeness attestation")
				}
			}
			if got := countInformerCalls(f, "listPods"); got != 1 {
				t.Errorf("direct lists = %d, want 1", got)
			}
		})
	}
}

func awaitInformerDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("informer did not stop with its context")
	}
}

func TestPodInformerCancellationStopsAndFallsBack(t *testing.T) {
	ctx, cancel := informerContext(t)
	s := newInformerSource(t, informerPod("cached-only", corev1.PodRunning))
	c := newPodInformerRegistry().acquire(ctx, "context-a", "test-ns", s.listWatch())
	syncInformer(ctx, t, c)
	f := newFakeK8sOps()
	f.pods["live"] = ptrInformerPod(informerPod("live", corev1.PodRunning))
	p := newProviderWithOps(f)
	p.usePodInformer(c)
	cancel()
	awaitInformerDone(t, c.done())
	if !p.IsRunning("probe") {
		t.Fatal("stopped informer hid the direct running pod")
	}
	if got := countInformerCalls(f, "listPods"); got != 1 {
		t.Errorf("after cancellation direct lists = %d, want 1", got)
	}
}

func TestPodInformerAccessorPreservesFailureFacts(t *testing.T) {
	pod := informerPod("bad-image", corev1.PodPending)
	stamp := metav1.NewTime(time.Unix(123, 0))
	pod.DeletionTimestamp = &stamp
	pod.Annotations = map[string]string{"gc-launch-id": "launch-probe"}
	pod.ManagedFields = []metav1.ManagedFieldsEntry{{Manager: "fixture"}}
	pod.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: "init", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ErrImagePull", Message: "init image unavailable"}}}}
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "agent", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "manifest unknown"}}}}
	pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: "Unschedulable", Message: "no matching nodes"}}
	_, _, c, _ := informerProvider(t, pod)
	got, ok := c.pod(pod.Name)
	if !ok || got == nil {
		t.Fatal("cached pending pod is not readable")
	}
	want := pod.DeepCopy()
	want.ManagedFields = nil
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("accessor = %#v, want pod facts with only managedFields stripped: %#v", got, want)
	}
	got.Annotations["gc-launch-id"] = "caller-mutated"
	again, ok := c.pod(pod.Name)
	if !ok || again.Annotations["gc-launch-id"] != "launch-probe" {
		t.Fatal("caller mutated cached pod facts")
	}
}

// A supervisor opts in once per city it runs. Their informers are one shared
// set whose lifetime is the union of the opt-ins: ending all but the last
// leaves the cache serving, ending the last stops it so reads go direct, and a
// later opt-in starts a fresh informer instead of reviving the stopped one.
// Each opt-in is ended by calling the release that EnablePodInformer schedules
// for the end of its context, so the count changes on this goroutine and
// nothing here waits for elapsed time.
func TestPodInformerOptInsShareOneRegistryUntilTheLastEnds(t *testing.T) {
	ctx, _ := informerContext(t)
	current := newInformerSource(t, informerPod("pod-probe", corev1.PodRunning))
	oldSource := podInformerListWatcher
	t.Cleanup(func() { podInformerListWatcher = oldSource })
	podInformerListWatcher = func(*realK8sOps) cache.ListerWatcher { return current.listWatch() }
	// Leave no opt-in behind when an assertion below ends the test early.
	t.Cleanup(func() {
		for {
			processPodInformers.mu.Lock()
			active := processPodInformers.active
			processPodInformers.mu.Unlock()
			if active == 0 {
				return
			}
			releasePodInformerOptIn()
		}
	})
	attach := func() *Provider {
		p := newProviderWithOps(newFakeK8sOps())
		attachPodInformer(p, nil)
		return p
	}
	state := func() (active int, live, registered bool) {
		processPodInformers.mu.Lock()
		defer processPodInformers.mu.Unlock()
		live = processPodInformers.ctx != nil && processPodInformers.ctx.Err() == nil
		return processPodInformers.active, live, processPodInformers.registry != nil
	}

	// A context that never ends keeps each opt-in's own release from firing.
	EnablePodInformer(context.Background())
	first := attach()
	EnablePodInformer(context.Background())
	second := attach()
	shared := first.podInformer()
	if shared == nil || second.podInformer() != shared {
		t.Fatal("two opt-ins did not share one informer")
	}
	syncInformer(ctx, t, shared)
	awaitInformerWatch(ctx, t, current)
	if l, w := current.counts(); l != 1 || w != 1 {
		t.Errorf("two opt-ins LIST/WATCH = %d/%d, want 1/1", l, w)
	}

	releasePodInformerOptIn() // the first opt-in ends
	if active, live, registered := state(); active != 1 || !live || !registered {
		t.Fatalf("after the first opt-in ended: active=%d live=%t registered=%t, want 1 true true", active, live, registered)
	}
	direct := newFakeK8sOps() // no pod: only the cache can answer
	second.ops = direct
	if !second.IsRunning("probe") {
		t.Fatal("the cache stopped serving while an opt-in was still live")
	}
	if got := countInformerCalls(direct, "listPods"); got != 0 {
		t.Errorf("reads while an opt-in was live added %d direct LISTs, want 0", got)
	}

	releasePodInformerOptIn() // the last opt-in ends
	if active, live, registered := state(); active != 0 || live || registered {
		t.Fatalf("after the last opt-in ended: active=%d live=%t registered=%t, want 0 false false", active, live, registered)
	}
	awaitInformerDone(t, shared.done())
	direct = newFakeK8sOps()
	direct.pods["live"] = ptrInformerPod(informerPod("live", corev1.PodRunning))
	second.ops = direct
	if !second.IsRunning("probe") {
		t.Fatal("a stopped informer hid the direct running pod")
	}
	if got := countInformerCalls(direct, "listPods"); got != 1 {
		t.Errorf("reads after the last opt-in ended = %d direct LISTs, want 1", got)
	}

	current = newInformerSource(t, informerPod("pod-probe", corev1.PodRunning))
	EnablePodInformer(context.Background())
	third := attach().podInformer()
	if third == nil || third == shared || third.stopped() {
		t.Fatal("a later opt-in did not start a fresh informer")
	}
	syncInformer(ctx, t, third)
	releasePodInformerOptIn()
	awaitInformerDone(t, third.done())
}

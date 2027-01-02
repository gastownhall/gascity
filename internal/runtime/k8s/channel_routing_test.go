package k8s

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/gastownhall/gascity/internal/runtime"
)

// These tests exercise the provider entry points, including the paths that
// intentionally discard an exec error. An unavailable channel must never turn
// any of those best-effort paths into an apiserver exec.
type channelSiteResult struct {
	output     string
	code       int
	positive   bool
	definitive bool
	err        error
}

type channelSiteCase struct {
	name       string
	argv       [][]string
	invoke     func(*Provider, *corev1.Pod) channelSiteResult
	legacy     channelSiteResult
	typedError bool
}

func channelSteadySites() []channelSiteCase {
	return []channelSiteCase{
		{
			name: "IsRunning", argv: [][]string{{"tmux", "has-session", "-t", "main"}},
			invoke: func(p *Provider, _ *corev1.Pod) channelSiteResult {
				return channelSiteResult{positive: p.IsRunning("city/session")}
			}, legacy: channelSiteResult{positive: true},
		},
		{
			name: "ObserveLivenessWithError", argv: [][]string{{"tmux", "has-session", "-t", "main"}, {"pgrep", "-f", "sample-process"}},
			invoke: func(p *Provider, _ *corev1.Pod) channelSiteResult {
				live, err := p.ObserveLivenessWithError("city/session", []string{"sample-process"})
				return channelSiteResult{positive: live.Running && live.Alive, err: err}
			}, legacy: channelSiteResult{positive: true}, typedError: true,
		},
		{
			name: "IsAttached", argv: [][]string{{"tmux", "display-message", "-t", "main", "-p", "#{session_attached}"}},
			invoke: func(p *Provider, _ *corev1.Pod) channelSiteResult {
				return channelSiteResult{positive: p.IsAttached("city/session")}
			}, legacy: channelSiteResult{positive: true},
		},
		{
			name: "ProcessAlive", argv: [][]string{{"pgrep", "-f", "sample-process"}},
			invoke: func(p *Provider, _ *corev1.Pod) channelSiteResult {
				return channelSiteResult{positive: p.ProcessAlive("city/session", []string{"sample-process"})}
			}, legacy: channelSiteResult{positive: true},
		},
		{
			name: "SetMeta", argv: [][]string{{"tmux", "set-environment", "-t", "main", "EXAMPLE", "value with 'quotes'\n--"}},
			invoke: func(p *Provider, _ *corev1.Pod) channelSiteResult {
				return channelSiteResult{err: p.SetMeta("city/session", "EXAMPLE", "value with 'quotes'\n--")}
			},
		},
		{
			name: "GetMeta", argv: [][]string{{"tmux", "show-environment", "-t", "main", "EXAMPLE"}},
			invoke: func(p *Provider, _ *corev1.Pod) channelSiteResult {
				out, err := p.GetMeta("city/session", "EXAMPLE")
				return channelSiteResult{output: out, err: err}
			}, legacy: channelSiteResult{output: "value"},
		},
		{
			name: "getPodIdentityMeta", argv: [][]string{{"tmux", "show-environment", "-t", "main", "GC_SESSION_ID"}},
			invoke: func(p *Provider, _ *corev1.Pod) channelSiteResult {
				out, err := p.getPodIdentityMeta(context.Background(), "city/session", "GC_SESSION_ID")
				return channelSiteResult{output: out, err: err}
			}, legacy: channelSiteResult{output: "identity"}, typedError: true,
		},
		{
			name: "RemoveMeta", argv: [][]string{{"tmux", "set-environment", "-t", "main", "-u", "EXAMPLE"}},
			invoke: func(p *Provider, _ *corev1.Pod) channelSiteResult {
				return channelSiteResult{err: p.RemoveMeta("city/session", "EXAMPLE")}
			},
		},
		{
			name: "probeTmuxLiveness", argv: [][]string{{"tmux", "has-session", "-t", "main"}},
			invoke: func(p *Provider, pod *corev1.Pod) channelSiteResult {
				alive, definitive, err := p.probeTmuxLiveness(context.Background(), pod)
				return channelSiteResult{positive: alive, definitive: definitive, err: err}
			}, legacy: channelSiteResult{positive: true, definitive: true}, typedError: true,
		},
		{
			name: "Exec", argv: [][]string{{"printf", "%s", "'quoted'\n--\x00\xff"}},
			invoke: func(p *Provider, _ *corev1.Pod) channelSiteResult {
				out, code, err := p.Exec(context.Background(), "city/session", []string{"printf", "%s", "'quoted'\n--\x00\xff"})
				return channelSiteResult{output: string(out), code: code, err: err}
			}, legacy: channelSiteResult{output: "raw\x00\xff\n"}, typedError: true,
		},
	}
}

func channelRoutingFixture() (*Provider, *fakeK8sOps, *corev1.Pod) {
	fake := newFakeK8sOps()
	addRunningPod(fake, "pod-session", SanitizeLabel("city/session"))
	pod := fake.pods["pod-session"]
	pod.Annotations = map[string]string{"gc-session-name": "city/session"}
	fake.setExecResult(pod.Name, []string{"tmux", "display-message", "-t", "main", "-p", "#{session_attached}"}, "1\n", nil)
	fake.setExecResult(pod.Name, []string{"tmux", "show-environment", "-t", "main", "EXAMPLE"}, "EXAMPLE=value\n", nil)
	fake.setExecResult(pod.Name, []string{"tmux", "show-environment", "-t", "main", "GC_SESSION_ID"}, "GC_SESSION_ID=identity\n", nil)
	fake.setExecResult(pod.Name, []string{"printf", "%s", "'quoted'\n--\x00\xff"}, "raw\x00\xff\n", nil)
	return newProviderWithOps(fake), fake, pod
}

// TestChannelLegacySteadySiteCalls owns T15: every legacy site's full fake
// call trace stays the same when the transport selector is introduced.
func TestChannelLegacySteadySiteCalls(t *testing.T) {
	for _, tc := range channelSteadySites() {
		t.Run(tc.name, func(t *testing.T) {
			p, fake, pod := channelRoutingFixture()
			if got := tc.invoke(p, pod); !reflect.DeepEqual(got, tc.legacy) {
				t.Errorf("legacy result = %#v, want %#v", got, tc.legacy)
			}
			var want []fakeCall
			if tc.name != "probeTmuxLiveness" {
				want = append(want, fakeCall{method: "listPods", selector: "gc-session=city-session"})
			}
			for _, argv := range tc.argv {
				want = append(want, fakeCall{method: "execInPod", pod: pod.Name, container: "agent", cmd: argv})
			}
			if !reflect.DeepEqual(fake.calls, want) {
				t.Errorf("legacy trace = %#v, want %#v", fake.calls, want)
			}
		})
	}
}

// TestChannelPodWithoutHubNeverUsesSPDY owns the no-hub branch of T16/T20.
// No endpoint or controller opt-in is needed to recognize an existing pod's
// launch marker. This also covers a one-shot CLI and a disabled controller.
func TestChannelPodWithoutHubNeverUsesSPDY(t *testing.T) {
	for _, tc := range channelSteadySites() {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, fake, pod := channelRoutingFixture()
				pod.Annotations["gc-launch-id"] = "00112233445566778899aabbccddeeff"
				before := time.Now()
				got := tc.invoke(p, pod)
				if elapsed := time.Since(before); elapsed != 0 {
					t.Errorf("steady-state operation waited %s for a channel; want immediate unavailability", elapsed)
				}
				if got.positive || got.definitive || got.output != "" {
					t.Errorf("unavailable channel became a positive/definitive result: %#v", got)
				}
				if tc.typedError && !errors.Is(got.err, runtime.ErrRuntimeUnavailable) {
					t.Errorf("error = %v, want ErrRuntimeUnavailable", got.err)
				}
				if tc.name == "Exec" {
					if got.code != -1 {
						t.Errorf("unavailable Exec code = %d, want -1", got.code)
					}
					if got.err == nil || !strings.Contains(got.err.Error(), "controller") {
						t.Errorf("no-hub error = %v, want actionable controller guidance", got.err)
					}
				}
				for _, call := range fake.calls {
					if call.method == "execInPod" {
						t.Errorf("channel-backed %s fell back to SPDY: %q", tc.name, call.cmd)
					}
				}
				if countInformerCalls(fake, "listPods") > 1 || countInformerCalls(fake, "getPod") != 0 {
					t.Errorf("transport selection added a pod lookup: %#v", fake.calls)
				}
			})
		})
	}
}

// TestChannelPodIdentityFromSpecDoesNotNeedConnection preserves the spec-first
// identity read when a channel is unavailable.
func TestChannelPodIdentityFromSpecDoesNotNeedConnection(t *testing.T) {
	p, fake, pod := channelRoutingFixture()
	pod.Annotations["gc-launch-id"] = "00112233445566778899aabbccddeeff"
	pod.Spec.Containers = []corev1.Container{{Name: "agent", Env: []corev1.EnvVar{{Name: "GC_SESSION_ID", Value: "persisted-identity"}}}}
	got, err := p.GetMeta("city/session", "GC_SESSION_ID")
	if err != nil || got != "persisted-identity" {
		t.Fatalf("spec identity = %q, %v; want persisted-identity without a hub", got, err)
	}
	if countInformerCalls(fake, "execInPod") != 0 {
		t.Fatal("pod-spec identity attempted a transport operation")
	}
}

// TestChannelMalformedLaunchAnnotationCannotEnableLegacyFallback keeps a
// damaged channel marker from silently re-enabling pods/exec.
func TestChannelMalformedLaunchAnnotationCannotEnableLegacyFallback(t *testing.T) {
	for _, launchID := range []string{"", "not-a-launch", "00112233445566778899AABBCCDDEEFF"} {
		t.Run("launch="+launchID, func(t *testing.T) {
			p, fake, pod := channelRoutingFixture()
			pod.Annotations["gc-launch-id"] = launchID
			_, code, err := p.Exec(t.Context(), "city/session", []string{"true"})
			if !errors.Is(err, runtime.ErrRuntimeUnavailable) || code != -1 {
				t.Errorf("malformed launch result = code %d, %v; want unavailable", code, err)
			}
			if countInformerCalls(fake, "execInPod") != 0 {
				t.Fatal("malformed channel annotation selected legacy SPDY")
			}
		})
	}
}

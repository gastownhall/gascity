package k8s

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	execerr "k8s.io/client-go/util/exec"

	"github.com/gastownhall/gascity/internal/runtime"
)

func activityReadCommand() []string {
	return []string{"tmux", "list-windows", "-t", tmuxSession, "-F", "#{window_activity}"}
}

func activityObservationProvider() (*Provider, *fakeK8sOps) {
	f := newFakeK8sOps()
	addRunningPod(f, "worker", "worker")
	p := newProviderWithOps(f)
	prior := time.Unix(1709000000, 0)
	echo := prior.Add(time.Minute)
	p.pokes.Begin("worker", prior)(echo, echo)
	p.now = func() time.Time { return echo.Add(runtime.PokeGrace + time.Second) }
	return p, f
}

func assertActivityUnavailable(t *testing.T, p runtime.Provider, cause error) {
	t.Helper()
	got, err := p.GetLastActivity("worker")
	if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Errorf("GetLastActivity error = %v, want ErrRuntimeUnavailable", err)
	}
	if !got.IsZero() {
		t.Errorf("failed activity read = %v, want zero without a poke-discount baseline", got)
	}
	if cause != nil && !errors.Is(err, cause) {
		t.Errorf("GetLastActivity error = %v, want original read cause %v", err, cause)
	}
}

// TestGetLastActivity_ExecTransportFailureIsUnavailable preserves uncertainty
// despite an earlier known poke baseline.
func TestGetLastActivity_ExecTransportFailureIsUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"transport", errors.New("activity exec transport failed")},
		{"deadline", context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, f := activityObservationProvider()
			f.setExecResult("worker", activityReadCommand(), "", tc.err)
			assertActivityUnavailable(t, p, tc.err)
		})
	}
}

// TestGetLastActivity_NonZeroTmuxExitIsUnavailable distinguishes an executed
// but failed tmux read from confirmed pod absence.
func TestGetLastActivity_NonZeroTmuxExitIsUnavailable(t *testing.T) {
	p, f := activityObservationProvider()
	f.setExecResult("worker", activityReadCommand(), "", execerr.CodeExitError{Err: errors.New("tmux session not found"), Code: 1})
	assertActivityUnavailable(t, p, nil)
}

// TestGetLastActivity_UnparseableOutputIsUnavailable rejects an unanswered or
// partially malformed activity clock rather than reporting idle success.
func TestGetLastActivity_UnparseableOutputIsUnavailable(t *testing.T) {
	for _, tc := range []struct{ name, output string }{
		{"empty", ""},
		{"malformed", "not-a-timestamp\n"},
		{"partially malformed", "1709300000\nbroken\n"},
		{"no timestamp", "0\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, f := activityObservationProvider()
			f.setExecResult("worker", activityReadCommand(), tc.output, nil)
			assertActivityUnavailable(t, p, nil)
		})
	}
}

// TestGetLastActivity_ListFailureIsUnavailable keeps a failed inventory read
// separate from a directly confirmed missing pod.
func TestGetLastActivity_ListFailureIsUnavailable(t *testing.T) {
	p, f := activityObservationProvider()
	f.listErr = errors.New("activity inventory unavailable")
	assertActivityUnavailable(t, p, f.listErr)
}

// TestGetLastActivity_NoPodStillZeroNil preserves the existing absent/non-running
// pod contract so a genuinely gone runtime does not become an activity hold.
func TestGetLastActivity_NoPodStillZeroNil(t *testing.T) {
	for _, state := range []string{"missing", "pending", "failed"} {
		t.Run(state, func(t *testing.T) {
			f := newFakeK8sOps()
			if state != "missing" {
				addRunningPod(f, "worker", "worker")
				f.pods["worker"].Status.Phase = corev1.PodPending
				if state == "failed" {
					f.pods["worker"].Status.Phase = corev1.PodFailed
				}
			}
			got, err := newProviderWithOps(f).GetLastActivity("worker")
			if err != nil || !got.IsZero() {
				t.Errorf("no running pod activity = (%v, %v), want zero,nil", got, err)
			}
			if got := countInformerCalls(f, "execInPod"); got != 0 {
				t.Errorf("no running pod caused %d execs, want 0", got)
			}
		})
	}
}

// TestGetLastActivity_NormalReadUnchanged keeps the newest answered window time.
func TestGetLastActivity_NormalReadUnchanged(t *testing.T) {
	p, f := activityObservationProvider()
	f.setExecResult("worker", activityReadCommand(), "1709300000\n1709400000\n", nil)
	got, err := p.GetLastActivity("worker")
	if err != nil || !got.Equal(time.Unix(1709400000, 0)) {
		t.Errorf("normal activity = (%v, %v), want newest window timestamp", got, err)
	}
}

// TestGetLastActivity_PokeReadFailureRemainsBestEffort keeps raw activity
// failures from preventing delivery through the unchanged poke path.
func TestGetLastActivity_PokeReadFailureRemainsBestEffort(t *testing.T) {
	p, f := activityObservationProvider()
	f.setExecResult("worker", activityReadCommand(), "", errors.New("activity read unavailable"))
	if err := p.Nudge("worker", runtime.TextContent("wake")); err != nil {
		t.Fatalf("Nudge with failed raw activity reads = %v, want best-effort input delivery", err)
	}
	sent := false
	for _, call := range f.calls {
		if call.method == "execInPod" && strings.Contains(strings.Join(call.cmd, " "), "send-keys") {
			sent = true
		}
	}
	if !sent {
		t.Error("Nudge silently skipped its send-keys after the activity read failed")
	}
}

// TestSeamBackedGetLastActivityPreservesError exercises the production-shaped
// wrapper independently of the raw provider's activity implementation.
func TestSeamBackedGetLastActivityPreservesError(t *testing.T) {
	raw, f := activityObservationProvider()
	cause := errors.New("seam activity exec transport failed")
	f.setExecResult("worker", activityReadCommand(), "", cause)
	sp := &seamBackedProvider{Provider: runtime.NewProviderFromSeams(raw.Seams()), raw: raw}
	assertActivityUnavailable(t, sp, cause)
}

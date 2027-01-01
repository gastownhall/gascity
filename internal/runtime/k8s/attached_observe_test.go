package k8s

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	execerr "k8s.io/client-go/util/exec"

	"github.com/gastownhall/gascity/internal/runtime"
)

func attachmentDisplayCommand() []string {
	return []string{"tmux", "display-message", "-t", tmuxSession, "-p", "#{session_attached}"}
}

func attachmentProvider() (*Provider, *fakeK8sOps) {
	f := newFakeK8sOps()
	addRunningPod(f, "worker", "worker")
	return newProviderWithOps(f), f
}

func assertAttachmentAnswer(t *testing.T, attached bool, err error, wantAttached bool, wantErr error, wantHold bool) {
	t.Helper()
	if attached != wantAttached {
		t.Errorf("attached = %v, want %v", attached, wantAttached)
	}
	if !errors.Is(err, wantErr) {
		t.Errorf("attachment error = %v, want %v", err, wantErr)
	}
	if got := runtime.AttachProbeHolds(attached, err); got != wantHold {
		t.Errorf("AttachProbeHolds(%v, %v) = %v, want %v", attached, err, got, wantHold)
	}
}

func assertAttachmentExec(t *testing.T, f *fakeK8sOps, pod string, want int) {
	t.Helper()
	if got := countInformerCalls(f, "execInPod"); got != want {
		t.Errorf("attachment exec attempts = %d, want %d", got, want)
	}
	for _, call := range f.calls {
		if call.method == "execInPod" && (call.pod != pod || call.container != "agent" || !reflect.DeepEqual(call.cmd, attachmentDisplayCommand())) {
			t.Errorf("attachment exec = pod %q container %q command %q, want one tmux attachment display in agent of %q", call.pod, call.container, call.cmd, pod)
		}
	}
}

// TestIsAttachedWithError_ClientAttached preserves the positive tmux answer.
func TestIsAttachedWithError_ClientAttached(t *testing.T) {
	p, f := attachmentProvider()
	f.setExecResult("worker", attachmentDisplayCommand(), " \n1\t", nil)
	attached, err := runtime.IsAttachedWithError(p, "worker")
	assertAttachmentAnswer(t, attached, err, true, nil, true)
	assertAttachmentExec(t, f, "worker", 1)
}

// TestIsAttachedWithError_NoClientIsConfirmedDetached preserves an answered zero.
func TestIsAttachedWithError_NoClientIsConfirmedDetached(t *testing.T) {
	p, f := attachmentProvider()
	f.setExecResult("worker", attachmentDisplayCommand(), "\t0\n", nil)
	attached, err := runtime.IsAttachedWithError(p, "worker")
	assertAttachmentAnswer(t, attached, err, false, nil, false)
	assertAttachmentExec(t, f, "worker", 1)
}

// TestIsAttachedWithError_SeveralClientsIsAttached reads session_attached as
// the client count it is, so a second client never reads as detached.
func TestIsAttachedWithError_SeveralClientsIsAttached(t *testing.T) {
	p, f := attachmentProvider()
	f.setExecResult("worker", attachmentDisplayCommand(), "2\n", nil)
	attached, err := runtime.IsAttachedWithError(p, "worker")
	assertAttachmentAnswer(t, attached, err, true, nil, true)
	assertAttachmentExec(t, f, "worker", 1)
}

// TestIsAttachedWithError_EmptyAnswerIsConfirmedDetached reads tmux's answer
// for a missing target, exit 0 and an empty expansion, as no client attached.
func TestIsAttachedWithError_EmptyAnswerIsConfirmedDetached(t *testing.T) {
	for _, output := range []string{"", "\n"} {
		t.Run(fmt.Sprintf("%q", output), func(t *testing.T) {
			p, f := attachmentProvider()
			f.setExecResult("worker", attachmentDisplayCommand(), output, nil)
			attached, err := runtime.IsAttachedWithError(p, "worker")
			assertAttachmentAnswer(t, attached, err, false, nil, false)
			assertAttachmentExec(t, f, "worker", 1)
		})
	}
}

// TestIsAttachedWithError_UnreadableAnswerIsUnavailable holds on a successful
// exec whose output is not a client count.
func TestIsAttachedWithError_UnreadableAnswerIsUnavailable(t *testing.T) {
	for _, output := range []string{"attached", "-1"} {
		t.Run(fmt.Sprintf("%q", output), func(t *testing.T) {
			p, f := attachmentProvider()
			f.setExecResult("worker", attachmentDisplayCommand(), output, nil)
			attached, err := runtime.IsAttachedWithError(p, "worker")
			assertAttachmentAnswer(t, attached, err, false, runtime.ErrRuntimeUnavailable, true)
			assertAttachmentExec(t, f, "worker", 1)
		})
	}
}

// TestIsAttachedWithError_NoTmuxSessionExitIsConfirmedDetached distinguishes a
// definitive command exit from a failed transport.
func TestIsAttachedWithError_NoTmuxSessionExitIsConfirmedDetached(t *testing.T) {
	p, f := attachmentProvider()
	f.setExecResult("worker", attachmentDisplayCommand(), "", execerr.CodeExitError{Err: errors.New("no tmux session"), Code: 1})
	attached, err := runtime.IsAttachedWithError(p, "worker")
	assertAttachmentAnswer(t, attached, err, false, nil, false)
	assertAttachmentExec(t, f, "worker", 1)
}

// TestIsAttachedWithError_PodNotRunningIsConfirmedDetached covers a pod that
// exists but has no running agent to attach to.
func TestIsAttachedWithError_PodNotRunningIsConfirmedDetached(t *testing.T) {
	for _, state := range []string{"pending", "terminating"} {
		t.Run(state, func(t *testing.T) {
			p, f := attachmentProvider()
			if state == "pending" {
				f.pods["worker"].Status.Phase = corev1.PodPending
			} else {
				f.pods["worker"].DeletionTimestamp = &metav1.Time{Time: time.Now()}
			}
			attached, err := runtime.IsAttachedWithError(p, "worker")
			assertAttachmentAnswer(t, attached, err, false, nil, false)
			assertAttachmentExec(t, f, "", 0)
		})
	}
}

// TestIsAttachedWithError_NoPodIsNotFound keeps confirmed absence distinguishable.
func TestIsAttachedWithError_NoPodIsNotFound(t *testing.T) {
	f := newFakeK8sOps()
	attached, err := runtime.IsAttachedWithError(newProviderWithOps(f), "worker")
	assertAttachmentAnswer(t, attached, err, false, runtime.ErrSessionNotFound, false)
	if got := countInformerCalls(f, "listPods"); got != 1 {
		t.Errorf("direct lists = %d, want 1", got)
	}
	assertAttachmentExec(t, f, "", 0)
}

// TestIsAttachedWithError_ListFailureIsUnavailable must not turn an unreadable
// inventory into the confirmed-absence exception of AttachProbeHolds.
func TestIsAttachedWithError_ListFailureIsUnavailable(t *testing.T) {
	p, f := attachmentProvider()
	f.listErr = errors.New("inventory not found: API transport unavailable")
	attached, err := runtime.IsAttachedWithError(p, "worker")
	assertAttachmentAnswer(t, attached, err, false, runtime.ErrRuntimeUnavailable, true)
	if !errors.Is(err, f.listErr) {
		t.Errorf("attachment error = %v, want original list cause", err)
	}
	if errors.Is(err, runtime.ErrSessionNotFound) {
		t.Error("unreadable inventory was classified as session not found")
	}
	assertAttachmentExec(t, f, "", 0)
}

type attachmentUnfinishedExit struct{ execerr.CodeExitError }

func (attachmentUnfinishedExit) Exited() bool { return false }

// TestIsAttachedWithError_ExecTransportFailureIsUnavailable holds on unanswered
// execs and makes exactly one attempt, without the liveness probe's retry.
func TestIsAttachedWithError_ExecTransportFailureIsUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"transport", errors.New("exec transport not found")},
		{"deadline", context.DeadlineExceeded},
		{"unfinished exit", attachmentUnfinishedExit{execerr.CodeExitError{Err: errors.New("exec did not exit"), Code: 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, f := attachmentProvider()
			f.setExecResult("worker", attachmentDisplayCommand(), "", tc.err)
			attached, err := runtime.IsAttachedWithError(p, "worker")
			assertAttachmentAnswer(t, attached, err, false, runtime.ErrRuntimeUnavailable, true)
			if !errors.Is(err, tc.err) {
				t.Errorf("attachment error = %v, want original exec cause %v", err, tc.err)
			}
			assertAttachmentExec(t, f, "worker", 1)
		})
	}
}

// TestIsAttachedWithError_ContainerNotRunningIsConfirmedDetached needs no tmux
// exec once the direct inventory confirms the agent container is stopped.
func TestIsAttachedWithError_ContainerNotRunningIsConfirmedDetached(t *testing.T) {
	for _, state := range []string{"waiting", "terminated"} {
		t.Run(state, func(t *testing.T) {
			p, f := attachmentProvider()
			f.pods["worker"].Status.ContainerStatuses = attachmentContainerState(state)
			f.setExecResult("worker", attachmentDisplayCommand(), "1", nil)
			attached, err := runtime.IsAttachedWithError(p, "worker")
			assertAttachmentAnswer(t, attached, err, false, nil, false)
			assertAttachmentExec(t, f, "", 0)
		})
	}
}

func attachmentContainerState(state string) []corev1.ContainerStatus {
	status := corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}
	if state == "terminated" {
		status = corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1}}
	}
	return []corev1.ContainerStatus{{Name: "agent", State: status}}
}

type attachmentContextOps struct {
	*fakeK8sOps
	listContext context.Context
	execContext context.Context
}

func (o *attachmentContextOps) listPods(ctx context.Context, selector, field string) ([]corev1.Pod, error) {
	o.listContext = ctx
	return o.fakeK8sOps.listPods(ctx, selector, field)
}

func (o *attachmentContextOps) execInPod(ctx context.Context, pod, container string, cmd []string, stdin io.Reader) (string, error) {
	o.execContext = ctx
	return o.fakeK8sOps.execInPod(ctx, pod, container, cmd, stdin)
}

// TestIsAttachedWithError_ExecContextIsBounded inspects the actual operation
// contexts; it never waits for a timeout or introduces a test timeout value.
func TestIsAttachedWithError_ExecContextIsBounded(t *testing.T) {
	f := newFakeK8sOps()
	addRunningPod(f, "worker", "worker")
	f.setExecResult("worker", attachmentDisplayCommand(), "0", nil)
	ops := &attachmentContextOps{fakeK8sOps: f}
	before := time.Now()
	attached, err := runtime.IsAttachedWithError(newProviderWithOps(ops), "worker")
	after := time.Now()
	assertAttachmentAnswer(t, attached, err, false, nil, false)
	var first time.Time
	for name, ctx := range map[string]context.Context{"list": ops.listContext, "exec": ops.execContext} {
		if ctx == nil {
			t.Errorf("%s context was not observed", name)
			continue
		}
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Errorf("%s context has no deadline", name)
			continue
		}
		if !deadline.After(before) || deadline.After(after.Add(livenessObservationTimeout)) {
			t.Errorf("%s deadline %v is not bounded by existing livenessObservationTimeout", name, deadline)
		}
		if !first.IsZero() && !deadline.Equal(first) {
			t.Errorf("list and exec use different deadlines: %v and %v", first, deadline)
		}
		first = deadline
	}
	assertAttachmentExec(t, f, "worker", 1)
}

// TestIsAttachedWithError_CachedNegativesAreConfirmed prevents stale inventory
// and container status from authorizing a false detached observation.
func TestIsAttachedWithError_CachedNegativesAreConfirmed(t *testing.T) {
	for _, cachedState := range []string{"missing", "waiting", "terminated"} {
		for _, outcome := range []string{"attached", "list failure", "confirmed negative"} {
			t.Run(cachedState+"/"+outcome, func(t *testing.T) {
				var cached []corev1.Pod
				if cachedState != "missing" {
					pod := informerPod("cached", corev1.PodRunning)
					pod.Status.ContainerStatuses = attachmentContainerState(cachedState)
					cached = append(cached, pod)
				}
				p, f, _, _ := informerProvider(t, cached...)
				var wantErr error
				switch {
				case outcome == "attached":
					direct := informerPod("direct", corev1.PodRunning)
					direct.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "agent", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}
					f.pods["direct"] = &direct
					f.setExecResult("direct", attachmentDisplayCommand(), "1", nil)
				case outcome == "list failure":
					f.listErr = errors.New("direct inventory unavailable")
					wantErr = runtime.ErrRuntimeUnavailable
				case cachedState == "missing":
					wantErr = runtime.ErrSessionNotFound
				default:
					direct := informerPod("direct", corev1.PodRunning)
					direct.Status.ContainerStatuses = attachmentContainerState(cachedState)
					f.pods["direct"] = &direct
				}
				attached, err := runtime.IsAttachedWithError(p, "probe")
				assertAttachmentAnswer(t, attached, err, outcome == "attached", wantErr, outcome != "confirmed negative")
				if got := countInformerCalls(f, "listPods"); got != 1 {
					t.Errorf("cached negative made %d direct lists, want exactly 1", got)
				}
				wantExec := 0
				if outcome == "attached" {
					wantExec = 1
				}
				assertAttachmentExec(t, f, "direct", wantExec)
			})
		}
	}
}

// TestIsAttachedWithError_CachedRunningPodNeedsNoDirectList keeps the positive
// cache path while making a fresh attachment display exec.
func TestIsAttachedWithError_CachedRunningPodNeedsNoDirectList(t *testing.T) {
	p, f, _, _ := informerProvider(t, informerPod("cached", corev1.PodRunning))
	f.setExecResult("cached", attachmentDisplayCommand(), "0", nil)
	attached, err := runtime.IsAttachedWithError(p, "probe")
	assertAttachmentAnswer(t, attached, err, false, nil, false)
	if got := countInformerCalls(f, "listPods"); got != 0 {
		t.Errorf("cached positive made %d direct lists, want 0", got)
	}
	assertAttachmentExec(t, f, "cached", 1)
}

// TestSeamBackedIsAttachedWithErrorPassthrough tests the production wrapper's
// error-bearing entry point independently of the raw provider's method.
func TestSeamBackedIsAttachedWithErrorPassthrough(t *testing.T) {
	raw, f := attachmentProvider()
	cause := errors.New("attachment transport unavailable")
	f.setExecResult("worker", attachmentDisplayCommand(), "", cause)
	sp := &seamBackedProvider{Provider: runtime.NewProviderFromSeams(raw.Seams()), raw: raw}
	attached, err := runtime.IsAttachedWithError(sp, "worker")
	assertAttachmentAnswer(t, attached, err, false, runtime.ErrRuntimeUnavailable, true)
	if !errors.Is(err, cause) {
		t.Errorf("seam-backed attachment error = %v, want original transport cause", err)
	}
	assertAttachmentExec(t, f, "worker", 1)
}

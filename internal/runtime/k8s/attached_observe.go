package k8s

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	execerr "k8s.io/client-go/util/exec"

	"github.com/gastownhall/gascity/internal/runtime"
)

var _ runtime.AttachmentObserverWithError = (*Provider)(nil)

// IsAttachedWithError reports whether a client is attached to the session's
// tmux session, without collapsing an unanswered Kubernetes API or pod-exec
// read into "not attached". A session with no pod wraps
// [runtime.ErrSessionNotFound]; a read that could not answer wraps
// [runtime.ErrRuntimeUnavailable]. A pod whose agent is not running, and a
// display command that exits non-zero or prints nothing, have no client
// attached.
func (p *Provider) IsAttachedWithError(name string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), livenessObservationTimeout)
	defer cancel()

	// Only a running pod whose agent container is not known to be stopped is
	// taken from the cache; every other cached answer is confirmed directly.
	pods, err := p.servePods(ctx, "gc-session="+SanitizeLabel(name), "", func(pods []corev1.Pod) bool {
		pod := firstRunningPod(pods)
		if pod == nil {
			return false
		}
		running, known := agentContainerRunning(pod)
		return running || !known
	})
	if err != nil {
		return false, fmt.Errorf("observing k8s session %q attachment: listing pods: %w: %w", name, runtime.ErrRuntimeUnavailable, err)
	}
	if len(pods) == 0 {
		return false, fmt.Errorf("observing k8s session %q attachment: no pod: %w", name, runtime.ErrSessionNotFound)
	}
	pod := firstRunningPod(pods)
	if pod == nil {
		return false, nil
	}
	if running, known := agentContainerRunning(pod); known && !running {
		return false, nil
	}

	output, err := p.ops.execInPod(ctx, pod.Name, "agent",
		[]string{"tmux", "display-message", "-t", tmuxSession, "-p", "#{session_attached}"}, nil)
	if err != nil {
		var exitErr execerr.ExitError
		if errors.As(err, &exitErr) && exitErr.Exited() {
			return false, nil
		}
		return false, fmt.Errorf("observing k8s session %q attachment: tmux probe: %w: %w", name, runtime.ErrRuntimeUnavailable, err)
	}
	// tmux exits 0 with an empty expansion when the target session is gone.
	count := strings.TrimSpace(output)
	if count == "" {
		return false, nil
	}
	// session_attached is the number of attached clients.
	clients, err := strconv.ParseUint(count, 10, 0)
	if err != nil {
		return false, fmt.Errorf("observing k8s session %q attachment: reading client count: %w: %w", name, runtime.ErrRuntimeUnavailable, err)
	}
	return clients > 0, nil
}

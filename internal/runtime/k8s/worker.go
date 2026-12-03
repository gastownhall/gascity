package k8s

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/guard"
)

// workerTmuxTimeout bounds one in-Pod tmux command, and workerTmuxWaitDelay is
// how long after the kill the command may hold its output pipes open. They are
// the bounds the tmux provider uses for its own commands.
const (
	workerTmuxTimeout   = 30 * time.Second
	workerTmuxWaitDelay = 2 * time.Second
)

// WorkerProvider is the runtime provider gc uses inside a generated agent Pod.
//
// Those Pods hold no Kubernetes credentials, and the controller owns every
// session lifecycle, so the guard refuses lifecycle operations. Session
// metadata is the exception: it lives in the Pod's own tmux environment, the
// same one Provider reads and writes through pod exec. A worker can therefore
// signal the controller, for example with a drain acknowledgement, using only
// its local tmux server. Only the Pod's own session can be addressed.
type WorkerProvider struct {
	*guard.Provider
	session string
	tmux    func(args ...string) (string, error)
}

var _ runtime.Provider = (*WorkerProvider)(nil)

// NewWorkerProvider returns the provider for the session this Pod runs.
func NewWorkerProvider() *WorkerProvider {
	return &WorkerProvider{
		Provider: guard.New(),
		session:  strings.TrimSpace(os.Getenv("GC_SESSION_NAME")),
		tmux: func(args ...string) (string, error) {
			return runWorkerTmux("tmux", workerTmuxTimeout, args...)
		},
	}
}

// runWorkerTmux runs one tmux command under a deadline. A command that runs
// out of time returns an error wrapping runtime.ErrRuntimeUnavailable: a
// wedged tmux server fails the call, and says nothing about whether the
// session exists.
func runWorkerTmux(bin string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = workerTmuxWaitDelay
	out, err := cmd.Output()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return string(out), fmt.Errorf("tmux %s timed out after %s: %w: %w", strings.Join(args, " "), timeout, runtime.ErrRuntimeUnavailable, ctxErr)
	}
	return string(out), err
}

// workerMetaError wraps a failed tmux metadata command. A timeout keeps its
// runtime.ErrRuntimeUnavailable identity; any other failure means the Pod's
// tmux session is not there.
func workerMetaError(action, key string, err error) error {
	if errors.Is(err, runtime.ErrRuntimeUnavailable) {
		return fmt.Errorf("%s k8s worker metadata %s: %w", action, key, err)
	}
	return fmt.Errorf("%s k8s worker metadata %s: %w: %w", action, key, runtime.ErrSessionNotFound, err)
}

// own accepts the session's controller-side name and its in-Pod tmux name. A
// command run inside the Pod resolves itself through tmux, so it asks for "main".
func (p *WorkerProvider) own(name string) error {
	if p.session == "" || (name != p.session && name != tmuxSession) {
		return fmt.Errorf("k8s worker %q cannot address session %q: %w", p.session, name, guard.ErrControllerOwnedRuntime)
	}
	return nil
}

// IsRunning reports whether name is this Pod's live session.
func (p *WorkerProvider) IsRunning(name string) bool {
	if p.own(name) != nil {
		return false
	}
	_, err := p.tmux("has-session", "-t", tmuxSession)
	return err == nil
}

// SetMeta writes a metadata value to this Pod's tmux environment.
func (p *WorkerProvider) SetMeta(name, key, value string) error {
	if err := p.own(name); err != nil {
		return err
	}
	if _, err := p.tmux("set-environment", "-t", tmuxSession, key, value); err != nil {
		return workerMetaError("setting", key, err)
	}
	return nil
}

// GetMeta reads a metadata value from this Pod's tmux environment. An unset
// key reads as empty.
func (p *WorkerProvider) GetMeta(name, key string) (string, error) {
	if err := p.own(name); err != nil {
		return "", err
	}
	if _, err := p.tmux("has-session", "-t", tmuxSession); err != nil {
		return "", workerMetaError("reading", key, err)
	}
	output, err := p.tmux("show-environment", "-t", tmuxSession, key)
	if errors.Is(err, runtime.ErrRuntimeUnavailable) {
		return "", workerMetaError("reading", key, err)
	}
	if err != nil {
		return "", nil //nolint:nilerr // tmux reports an unknown variable as an error.
	}
	if _, val, ok := strings.Cut(strings.TrimSpace(output), "="); ok {
		return val, nil
	}
	return "", nil
}

// RemoveMeta removes a metadata value from this Pod's tmux environment.
func (p *WorkerProvider) RemoveMeta(name, key string) error {
	if err := p.own(name); err != nil {
		return err
	}
	if _, err := p.tmux("set-environment", "-t", tmuxSession, "-u", key); err != nil {
		return workerMetaError("removing", key, err)
	}
	return nil
}

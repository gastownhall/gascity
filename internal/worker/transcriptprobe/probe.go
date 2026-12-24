// Package transcriptprobe asks a provider's transcript_probe_command where a
// start will keep its conversation, and decides whether the start may resume.
//
// A provider command may be a wrapper that picks its config home at launch.
// gc composes the resume before the wrapper runs, so only the wrapper's own
// probe command knows which transcript root the launch will use. Every path
// that composes a resume for such a provider asks through [Ask]: the
// reconcilers when they prepare a start or a relaunch, and the worker handle
// when a session command starts a runtime.
package transcriptprobe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/processenv"
	"github.com/gastownhall/gascity/internal/runtime/setupcmd"
	"github.com/gastownhall/gascity/internal/worker/transcript"
)

const (
	// SessionKeyEnv is the variable that hands the probe command the stored
	// session key.
	SessionKeyEnv = "GC_PROBE_SESSION_KEY"

	// DefaultTimeout bounds one run of a probe command.
	DefaultTimeout = 5 * time.Second

	// outputLimit bounds the answer a probe command may print.
	outputLimit = 256 << 10
)

// Request is one question about one start attempt. Callers ask again for
// every attempt and keep no answer between attempts, outside every lock that
// a running session needs.
type Request struct {
	// Command is the provider's transcript_probe_command.
	Command string
	// WorkDir and Env are the launch's own.
	WorkDir string
	Env     map[string]string
	// Provider is the provider family whose transcript layout the root holds.
	Provider string
	// SessionKey is the stored key the start would resume. It must not be
	// empty: a start without one has nothing to ask about.
	SessionKey string
	// Timeout replaces DefaultTimeout when it is positive.
	Timeout time.Duration
}

// Answer is what a start does with its stored session key.
type Answer struct {
	// Root is the one transcript root the launch uses, empty when the probe
	// failed.
	Root string
	// Present reports that Root holds the key's transcript, so the start
	// resumes. Otherwise it starts fresh.
	Present bool
	// OldTranscript is the transcript the fresh start leaves behind, when the
	// probe command named one.
	OldTranscript string
	// Env is added to the launch. It is part of no config fingerprint, and
	// its values are never logged.
	Env map[string]string
	// Err is why the probe gave no usable answer. It never fails the start.
	// Its text holds nothing the command printed.
	Err error
	// Warning is a part of the answer gc ignored, for the log.
	Warning string
}

// reply is the JSON a probe command prints. Unknown fields are ignored.
type reply struct {
	TranscriptRoot string            `json:"transcript_root"`
	TranscriptPath string            `json:"transcript_path"`
	Env            map[string]string `json:"env"`
}

// Ask runs req.Command and answers for one start. A command that fails, times
// out or prints a bad answer is an Answer with Err set, which starts fresh. An
// ended ctx is the only error: the caller's start is over, so it must change
// nothing.
func Ask(ctx context.Context, req Request) (Answer, error) {
	if strings.TrimSpace(req.SessionKey) == "" {
		return Answer{}, errors.New("transcript probe: no session key to ask about")
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	env := maps.Clone(req.Env)
	if env == nil {
		env = make(map[string]string, 2)
	}
	env[SessionKeyEnv] = req.SessionKey
	if req.WorkDir != "" {
		env["GC_DIR"] = req.WorkDir
	}
	out, err := setupcmd.Output(ctx, req.Command, env, setupcmd.Options{Timeout: timeout}, outputLimit)
	if ctx.Err() != nil {
		return Answer{}, fmt.Errorf("transcript probe: %w", context.Cause(ctx))
	}
	if err != nil {
		return Answer{Err: failureCause(err, timeout)}, nil
	}
	return parse(out, req), nil
}

// failureCause names why the command gave no answer, without its output.
func failureCause(err error, timeout time.Duration) error {
	var exit *exec.ExitError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("it timed out after %s", timeout)
	case errors.Is(err, setupcmd.ErrOutputTooLarge):
		return fmt.Errorf("it printed more than %d bytes", outputLimit)
	case errors.As(err, &exit):
		return fmt.Errorf("it failed: %s", exit.ProcessState)
	}
	return fmt.Errorf("it could not run: %w", err)
}

// parse reads the command's answer. A JSON decode error is not repeated,
// because its text can quote the document, which holds the env values.
func parse(out []byte, req Request) Answer {
	var r reply
	if err := json.Unmarshal(out, &r); err != nil {
		return Answer{Err: errors.New("it printed no valid JSON answer")}
	}
	if !filepath.IsAbs(r.TranscriptRoot) {
		return Answer{Err: errors.New("its transcript_root is not an absolute path")}
	}
	for name, value := range r.Env {
		if name == "" || strings.ContainsAny(name, "=\x00") || strings.ContainsRune(value, 0) {
			return Answer{Err: errors.New("its env holds a name or value no process can be given")}
		}
	}
	if !transcript.HasKeyedLookup(req.Provider) {
		return Answer{Err: fmt.Errorf("gc cannot look up a %q transcript by its session key", req.Provider)}
	}
	a := Answer{Root: filepath.Clean(r.TranscriptRoot), Env: launchEnv(r.Env)}
	a.Present = Holds(a.Root, req.Provider, req.WorkDir, req.SessionKey)
	switch path := r.TranscriptPath; {
	case path == "" || a.Present:
	case !filepath.IsAbs(path) || strings.ContainsFunc(path, unicode.IsControl):
		a.Warning = "its transcript_path is not an absolute path on one line, so the agent is not told of it"
	default:
		a.OldTranscript = path
	}
	return a
}

// launchEnv is the part of a probe's env a launch takes. gc owns the GC_ names
// and the names it withholds from every agent.
func launchEnv(env map[string]string) map[string]string {
	out := make(map[string]string, len(env))
	for name, value := range env {
		if strings.HasPrefix(name, "GC_") || processenv.IsControllerOnlyEnv(name) {
			continue
		}
		out[name] = value
	}
	return out
}

// Holds reports whether root itself holds sessionKey's transcript. Some
// provider readers also search their default roots, so a transcript found
// outside root does not count.
func Holds(root, provider, workDir, sessionKey string) bool {
	path := transcript.DiscoverKeyedPath([]string{root}, provider, workDir, sessionKey)
	return path != "" && pathutil.PathWithin(root, path)
}

// RetiresKey reports whether the start must drop its stored key and open its
// conversation under a new one. A key that never started a conversation
// (committed is false) can still name the new one. Every other key could be
// resumed later in the home that holds its old conversation, in place of the
// new one. A failed probe leaves that unknown. A provider with no
// session-id flag would resume any key it is handed.
func (a Answer) RetiresKey(committed, hasSessionIDFlag bool) bool {
	return !a.Present && (a.Err != nil || a.OldTranscript != "" || committed || !hasSessionIDFlag)
}

// StartContext is the line that tells a fresh start's agent where its old
// conversation is, empty when there is nothing to tell.
func (a Answer) StartContext() string {
	if a.OldTranscript == "" {
		return ""
	}
	return "The transcript of your previous conversation is at " + a.OldTranscript + " (read only)."
}

// LogLine is what the log records of the answer for the named session, empty
// when there is nothing to record.
func (a Answer) LogLine(session string) string {
	switch {
	case a.Err != nil:
		return fmt.Sprintf("session %s: transcript_probe_command: %v; starting fresh", session, a.Err)
	case a.Warning != "":
		return fmt.Sprintf("session %s: transcript_probe_command: %s", session, a.Warning)
	}
	return ""
}

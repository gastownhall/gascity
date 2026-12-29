package dashboardbff

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/searchpath"
)

// Output caps and concurrency, mirroring the BFF's exec-core.ts contract.
const (
	maxBytes      = 100 << 10 // default per-call stdout cap (100 KB)
	maxConcurrent = 4         // simultaneous subprocesses

	gitLogTimeout = 10 * time.Second
	bdPingTimeout = 15 * time.Second
	gitLogRecentN = "200"
)

// execErrKind classifies why a sandboxed subprocess failed.
type execErrKind int

const (
	execErrValidation execErrKind = iota
	execErrTimeout
	execErrSpawn
)

type execError struct {
	msg  string
	kind execErrKind
}

func (e *execError) Error() string { return e.msg }

func validationErr(msg string) error { return &execError{msg: msg, kind: execErrValidation} }

// execResult is the outcome of a sandboxed subprocess.
type execResult struct {
	exitCode  int
	stdout    string
	stderr    string
	truncated bool
	duration  time.Duration
}

// execRunner bounds subprocess concurrency with a semaphore (MAX_CONCURRENT in
// the BFF) and runs every command shell-free under a clean environment.
type execRunner struct {
	sem           chan struct{}
	bdPingTimeout time.Duration
}

func newExecRunner() *execRunner {
	return &execRunner{sem: make(chan struct{}, maxConcurrent), bdPingTimeout: bdPingTimeout}
}

// run executes cmd with positional args (never a shell string), under a clean
// environment, capping stdout at capBytes (killing the process on overflow)
// and bounding wall-clock time. It returns an *execError on validation,
// timeout, or spawn failure; a non-zero exit code is reported in the result,
// not as an error.
func (r *execRunner) run(ctx context.Context, cmd string, args []string, timeout time.Duration, capBytes int) (*execResult, error) {
	if capBytes <= 0 {
		capBytes = maxBytes
	}
	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-ctx.Done():
		return nil, &execError{msg: "exec canceled before start", kind: execErrSpawn}
	}

	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	c := exec.CommandContext(cctx, cmd, args...)
	c.Env = cleanEnv()
	stdout := &cappedBuffer{limit: capBytes, onOverflow: cancel}
	stderr := &cappedBuffer{limit: maxBytes}
	c.Stdout = stdout
	c.Stderr = stderr

	runErr := c.Run()
	dur := time.Since(start)

	if cctx.Err() == context.DeadlineExceeded && !stdout.truncated {
		return nil, &execError{msg: "exec timed out", kind: execErrTimeout}
	}
	// runErr != nil keeps this off a child that completed successfully before
	// the cancel landed: its stdout is whole, and callers like
	// localToolVersions memoize probe results (error rows included) for
	// localToolsTTL.
	if runErr != nil && cctx.Err() == context.Canceled && !stdout.truncated {
		return nil, &execError{msg: "exec canceled", kind: execErrSpawn}
	}

	exitCode := 0
	if runErr != nil {
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			exitCode = ee.ExitCode()
		} else if !stdout.truncated {
			// A kill triggered by our own overflow cancel surfaces as a
			// non-ExitError; treat that as a (truncated) success, not a spawn
			// failure. Any other non-exit error is a genuine spawn problem.
			return nil, &execError{msg: "spawn failed: " + runErr.Error(), kind: execErrSpawn}
		}
	}
	return &execResult{
		exitCode:  exitCode,
		stdout:    stdout.String(),
		stderr:    stderr.String(),
		truncated: stdout.truncated,
		duration:  dur,
	}, nil
}

// cappedBuffer accumulates output up to limit bytes, then marks itself
// truncated and (once) invokes onOverflow to stop the producer. It always
// reports the full write length so the child's pipe never blocks on a short
// write.
type cappedBuffer struct {
	limit      int
	buf        bytes.Buffer
	truncated  bool
	onOverflow func()
	fired      bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		b.markTruncated()
		return len(p), nil
	}
	if len(p) > remaining {
		b.buf.Write(p[:remaining])
		b.markTruncated()
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *cappedBuffer) markTruncated() {
	b.truncated = true
	if b.onOverflow != nil && !b.fired {
		b.fired = true
		b.onOverflow()
	}
}

func (b *cappedBuffer) String() string { return b.buf.String() }

// cleanEnv builds the minimal environment passed to every subprocess. No host
// environment is inherited; PATH/HOME/LANG are assigned intentionally. PATH is
// ADMIN_PATH when set, otherwise the deterministic searchpath order of
// cleanEnvPath, recomputed per spawn so a user-managed dir created after
// startup is found. That order is built from the raw HOME: the child's /tmp
// HOME fallback never contributes search dirs.
//
// GITHUB_TOKEN is deliberately NOT forwarded: none of the dashboard's probes
// (git log/diff, Beads connectivity, version probes) need it, and leaking it
// into a git invocation whose cwd is
// request-influenced would be needless credential exposure (least privilege).
// The GIT_* settings neutralize attacker-authored repo config in a probed cwd
// — no transport protocols and no terminal credential prompt — so a hostile
// repo cannot drive an out-of-band helper that inherits this environment.
//
// The Beads connectivity probe (`bd ping`) is an authenticated request on a
// Beads Cloud rig. It carries bd's personal-remote opt-out
// (beads.BDPersonalRemotesOptOutEnv) like every bd gc starts: under the
// operator's real HOME, bd would otherwise send the user's saved login for the
// rig's URL instead of the credential ladder the city uses.
func cleanEnv() []string {
	home := os.Getenv("HOME")
	path := cleanEnvPath(os.Getenv("ADMIN_PATH"), home, runtime.GOOS)
	if home == "" {
		home = "/tmp"
	}
	return []string{
		"PATH=" + path,
		"HOME=" + home,
		"LANG=C.UTF-8",
		"NO_COLOR=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ALLOW_PROTOCOL=none",
		beads.BDPersonalRemotesOptOutEnv + "=1",
	}
}

// cleanEnvBasePath is the fixed system base of the subprocess search path.
const cleanEnvBasePath = "/usr/local/bin:/usr/bin:/bin"

// cleanEnvPath returns the subprocess PATH: adminPath verbatim when set
// (operator override), otherwise a deterministic, user-aware search order
// built from cleanEnvBasePath. An empty home adds no home-derived entries.
// The ambient process PATH is never consulted.
func cleanEnvPath(adminPath, home, goos string) string {
	if adminPath != "" {
		return adminPath
	}
	return searchpath.ExpandPath(home, goos, cleanEnvBasePath)
}

// Terminal-output sanitizer, ported from exec.ts. Strips OSC sequences, CSI
// sequences (full ECMA-48 grammar), C0/DEL/C1 control bytes, and all 12 Unicode
// bidi/RTL controls from CVE-2021-42574, BEFORE any subprocess output reaches
// the browser. csiRE matches the complete `ESC [ params intermediates final`
// form (final byte 0x40-0x7e), so SGR and every other CSI sequence is removed
// whole; NO_COLOR=1 already suppresses color, so there is nothing to preserve,
// and ctrlRE is the backstop for any residual ESC.
var (
	oscRE  = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	csiRE  = regexp.MustCompile(`\x1b\[[\x30-\x3f]*[\x20-\x2f]*[@-~]`)
	ctrlRE = regexp.MustCompile(`[\x00-\x08\x0b-\x1f\x7f-\x9f]`)
	bidiRE = regexp.MustCompile(`[\x{061c}\x{200e}\x{200f}\x{202a}-\x{202e}\x{2066}-\x{2069}]`)
)

func sanitizeTerminalOutput(s string) string {
	s = oscRE.ReplaceAllString(s, "")
	s = csiRE.ReplaceAllString(s, "")
	s = ctrlRE.ReplaceAllString(s, "")
	s = bidiRE.ReplaceAllString(s, "")
	return s
}

// isValidHostPath reports whether p is a safe absolute host path: absolute,
// NUL-free, with no ".." traversal segment. Ported from lib/hostPath.ts; this
// is the single gate for any supervisor-reported path consumed by a
// subprocess or os.Stat.
func isValidHostPath(p string) bool {
	if p == "" || !strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

const gitPretty = "--pretty=format:%H%x09%h%x09%an%x09%aI%x09%D%x09%s"

// gitHardeningArgs are prepended (before the subcommand) to every git
// invocation so attacker-authored repo config in a request-influenced cwd
// cannot drive an external-transport helper, an fsmonitor daemon, or a hook.
var gitHardeningArgs = []string{
	"-c", "protocol.ext.allow=never",
	"-c", "core.fsmonitor=false",
	"-c", "core.hooksPath=/dev/null",
}

// gitArgs assembles a hardened `git -c … -C <cwd> <args…>` argv.
func gitArgs(cwd string, args ...string) []string {
	full := append([]string{}, gitHardeningArgs...)
	full = append(full, "-C", cwd)
	return append(full, args...)
}

// gitLogViews is the hardcoded enum of `git log` invocations. The operator can
// only pick a view name; arbitrary git arguments can never reach the server.
var gitLogViews = map[string][]string{
	"recent-main": {"log", gitPretty, "-n", gitLogRecentN, "origin/main"},
	"recent-all":  {"log", gitPretty, "-n", gitLogRecentN, "--branches", "--remotes"},
	"today":       {"log", gitPretty, "--since=24.hours.ago", "--branches", "--remotes"},
	"this-week":   {"log", gitPretty, "--since=7.days.ago", "--branches", "--remotes"},
}

func gitRepoPath() string {
	if p := os.Getenv("ADMIN_GIT_REPO"); p != "" {
		return p
	}
	return os.Getenv("HOME")
}

// execGitLog runs a whitelisted `git log` view against the dashboard host repo.
func (r *execRunner) execGitLog(ctx context.Context, view string) (*execResult, error) {
	args, ok := gitLogViews[view]
	if !ok {
		return nil, validationErr("unknown git view")
	}
	return r.run(ctx, "git", gitArgs(gitRepoPath(), args...), gitLogTimeout, maxBytes)
}

// execBdPing runs Beads' provider-neutral connectivity probe against a rig
// store. Ping is supported by embedded, direct-server, and proxied-server
// stores alike. It is read-only of the store — it resolves the store and
// executes one bounded query — but it is not a passive observation: on bd
// v1.3.0-rc.2 every ordinary command short-circuits to the UOW provider
// (cmd/bd/main.go:1758-1791), so pinging a proxied scope whose proxy is
// stopped STARTS that proxy and its Dolt child. What bounds that is the
// sampler's own gate, not shutdown ordering: refresh abandons the tick when a
// city's status read fails, so a city that has been stopped is never reached
// by the probe fan-out. Do not weaken that early return believing teardown
// order protects this — the supervisor hosting the sampler serves every
// registered city and outlives any one city's `gc stop`, and that stop closes
// workspace-service proxies before it stops sessions rather than last. A ping
// already in flight while a city's proxies close can re-warm one; that window
// is bounded by context cancellation and the 5-minute probe cadence. Do not
// pass --readonly: the proxied-server provider owns its read-only policy and
// rejects that flag in the RC.
func (r *execRunner) execBdPing(ctx context.Context, beadsPath string) (*execResult, error) {
	if !isValidHostPath(beadsPath) || !strings.HasSuffix(beadsPath, "/.beads") {
		return nil, validationErr("invalid beads store path")
	}
	timeout := r.bdPingTimeout
	if timeout <= 0 {
		timeout = bdPingTimeout
	}
	return r.run(ctx, "bd", []string{"ping", "--db", beadsPath, "--json"}, timeout, maxBytes)
}

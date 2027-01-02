package beads

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/telemetry"
	"github.com/steveyegge/beads/issueops"
)

const (
	bdParentProjectionPollInterval = 50 * time.Millisecond
	bdTxProjectionTimeout          = 5 * time.Second
)

// CommandRunner executes a command in the given directory and returns stdout bytes.
// The dir argument sets the working directory; name and args specify the command.
// A runner must be safe for concurrent use: a two-tier List calls it from two
// goroutines at once (see listTierPair).
type CommandRunner func(dir, name string, args ...string) ([]byte, error)

var (
	bdCommandTimeout = 120 * time.Second
	// bdReadCommandTimeout bounds bd read-only subcommands (count, list,
	// ready, show, sql, stats, version). Default matches bdCommandTimeout to preserve
	// pre-bounded behavior; lowered in follow-up work after slow read
	// paths are identified.
	bdReadCommandTimeout = 120 * time.Second
	// bdGraphApplyCommandTimeout bounds atomic graph creation below callers'
	// outer command budgets so transient Dolt stalls can retry or fall back.
	bdGraphApplyCommandTimeout = 45 * time.Second
	// bdQueryCommandTimeout bounds the `bd query` subcommand, which reads the
	// ephemeral (wisp) tier. gc reload and gc doctor run a sequence of these
	// ephemeral/order-run reads; under the 120s general timeout an
	// intermittently slow child blocked those commands for minutes (#3191).
	// A bound well below that lets the runner kill the slow child quickly so
	// the tier-merge degrades to the durable tier and the lookups continue
	// instead of blocking. Normal ephemeral reads return in ~2s.
	bdQueryCommandTimeout = 30 * time.Second
	// bdSlowTelemetryThreshold is fixed in production via telemetry.BDSlowThreshold:
	// high enough to avoid normal bd list calls, but below the wrapper timeout.
	bdSlowTelemetryThreshold = telemetry.BDSlowThreshold
)

// ExecCommandRunner returns a CommandRunner that uses os/exec to run commands.
// Captures stdout for parsing and stderr for error diagnostics.
// When the command is "bd", records telemetry (duration, status, output).
func ExecCommandRunner() CommandRunner {
	return ExecCommandRunnerWithEnv(nil)
}

// ExecCommandRunnerWithEnv returns a CommandRunner that uses os/exec and
// applies the provided environment overrides. Explicit keys replace any
// inherited values from the parent process.
func ExecCommandRunnerWithEnv(env map[string]string) CommandRunner {
	return execCommandRunnerWithEnv(context.Background(), env, false)
}

// ExecCommandRunnerWithEnvWithoutAmbientBeads returns a CommandRunner whose
// inherited environment excludes the complete BEADS_* namespace before the
// explicit overrides are applied. Hosted workspace bindings use this so a
// parent-shell variable added by a newer beads release cannot repoint the
// selected workspace or replace its credential command.
func ExecCommandRunnerWithEnvWithoutAmbientBeads(env map[string]string) CommandRunner {
	return execCommandRunnerWithEnv(context.Background(), env, true)
}

// ExecCommandRunnerWithEnvContext is like ExecCommandRunnerWithEnv but binds
// every command it runs to ctx, so each command exits at the sooner of ctx's
// deadline and the per-command bd timeout. Callers with a short best-effort
// budget (for example the claim-time gc.current_run_id decoration) use this so a
// slow or stuck bd child cannot outlast that budget.
func ExecCommandRunnerWithEnvContext(ctx context.Context, env map[string]string) CommandRunner {
	return execCommandRunnerWithEnv(ctx, env, false)
}

// ExecCommandRunnerWithEnvContextWithoutAmbientBeads is the context-bound
// form of ExecCommandRunnerWithEnvWithoutAmbientBeads.
func ExecCommandRunnerWithEnvContextWithoutAmbientBeads(ctx context.Context, env map[string]string) CommandRunner {
	return execCommandRunnerWithEnv(ctx, env, true)
}

func execCommandRunnerWithEnv(parent context.Context, env map[string]string, withoutAmbientBeads bool) CommandRunner {
	return execCommandRunner(parent, env, withoutAmbientBeads, processEnvSnapshotExcludingNativeDoltOpen)
}

// ExecCommandRunnerWithExactEnvContext is like ExecCommandRunnerWithEnvContext,
// but replaces the child environment instead of layering overrides onto the
// parent process. Use it when env is a complete, already-scrubbed projection
// (e.g. the hook-claim query env from mergeRuntimeEnv). This is a stronger
// invariant than the WithoutAmbientBeads pair, which strips only BEADS_*:
// here the mutation runs in exactly the environment the query ran in.
func ExecCommandRunnerWithExactEnvContext(ctx context.Context, env map[string]string) CommandRunner {
	return execCommandRunner(ctx, env, false, func() []string { return nil })
}

func execCommandRunner(parent context.Context, env map[string]string, withoutAmbientBeads bool, baseEnvFn func() []string) CommandRunner {
	return func(dir, name string, args ...string) ([]byte, error) {
		baseEnv := baseEnvFn()
		execName := name
		if name == "bd" {
			pinned, _ := effectiveEnvValue(baseEnv, env, "BD_BIN")
			if pinned = strings.TrimSpace(pinned); filepath.IsAbs(pinned) {
				execName = pinned
			}
		}
		start := time.Now()
		trace := newBDExecTrace(start, dir, name, args)
		trace("start", nil)

		timeout := bdCommandTimeoutFor(name, args)
		ctx, cancel := context.WithTimeout(parent, timeout)
		defer cancel()

		if name == "bd" {
			bdArgs := append([]string(nil), args...)
			agentID := bdTelemetryAgentID(env)
			slowTimer := time.AfterFunc(bdSlowTelemetryThreshold, func() {
				telemetry.RecordBDSlow(ctx, bdArgs, dir, agentID)
			})
			defer slowTimer.Stop()
		}

		cmd := exec.CommandContext(ctx, execName, args...)
		if err := execenv.CheckBatchFileArgs(cmd); err != nil {
			trace("refused", err)
			return nil, fmt.Errorf("running %s: %w", name, err)
		}
		cmd.WaitDelay = 2 * time.Second
		prepareCommandForTimeout(cmd)
		cmd.Dir = dir
		cmd.Cancel = func() error {
			return killCommandTree(cmd)
		}
		overrides := env
		if withoutAmbientBeads {
			baseEnv = envWithoutPrefix(baseEnv, beadsEnvPrefix)
			overrides = maps.Clone(env)
			for key, value := range overrides {
				if strings.HasPrefix(key, beadsEnvPrefix) && value == "" {
					delete(overrides, key)
				}
			}
		}
		cmd.Env = execEnvFor(name, baseEnv, overrides, func() bool {
			return bdReadsStandardOTELEnv(ctx, execName)
		})
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()

		recordBDExecTelemetry(name, dir, args, start, out, stderr.String(), err)

		status, traceErr, resultErr := classifyBDExecResult(
			parent, ctx, name, timeout, start, out, stderr.String(), err)
		trace(status, traceErr)
		return out, resultErr
	}
}

// effectiveEnvValue returns the value a child process receives after explicit
// runner overrides replace the inherited process environment. Reading BD_BIN
// through the same merge contract keeps executable selection aligned with the
// environment passed to bd itself.
func effectiveEnvValue(baseEnv []string, overrides map[string]string, key string) (string, bool) {
	if value, ok := overrides[key]; ok {
		return value, true
	}
	prefix := key + "="
	for i := len(baseEnv) - 1; i >= 0; i-- {
		if strings.HasPrefix(baseEnv[i], prefix) {
			return strings.TrimPrefix(baseEnv[i], prefix), true
		}
	}
	return "", false
}

// newBDExecTrace returns the legacy line-format trace callback for one command
// invocation. It is a no-op when GC_BD_TRACE is unset, or when GC_BD_TRACE_JSON
// has claimed tracing (the structured JSONL trace in bdtrace.go) so the two
// formats never interleave incompatible records when an operator points both
// env vars at the same file. The returned callback appends one
// "status=… dur=… cmd=… err=…" line per call.
func newBDExecTrace(start time.Time, dir, name string, args []string) func(status string, err error) {
	if strings.TrimSpace(os.Getenv("GC_BD_TRACE_JSON")) != "" {
		return func(string, error) {}
	}
	path := strings.TrimSpace(os.Getenv("GC_BD_TRACE"))
	if path == "" {
		return func(string, error) {}
	}
	return func(status string, err error) {
		f, openErr := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if openErr != nil {
			return
		}
		defer f.Close() //nolint:errcheck // best-effort trace log
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		fmt.Fprintf(f, "%s status=%s dur=%s dir=%s cmd=%s args=%q err=%q\n", //nolint:errcheck // best-effort trace log
			time.Now().UTC().Format(time.RFC3339Nano), status, time.Since(start), dir, name, args, msg)
	}
}

// recordBDExecTelemetry emits the structured JSONL trace (bdtrace.go) and the
// telemetry RecordBDCall for a completed "bd" invocation; it is a no-op for any
// other command. The trace exit code is the child's exit status, or -1 when the
// failure was not an *exec.ExitError (for example a context kill or a spawn
// failure). It is independent of the legacy line-format trace (gated by
// GC_BD_TRACE_JSON, not GC_BD_TRACE).
func recordBDExecTelemetry(name, dir string, args []string, start time.Time, out []byte, stderr string, err error) {
	if name != "bd" {
		return
	}
	traceExit := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			traceExit = exitErr.ExitCode()
		} else {
			traceExit = -1
		}
	}
	TraceBDCall("go:bdstore.runner", dir, args, start, traceExit, err)
	telemetry.RecordBDCall(context.Background(),
		args, float64(time.Since(start).Milliseconds()),
		err, out, stderr)
}

// classifyBDExecResult maps a finished invocation to its legacy trace status,
// the error to trace, and the error to return to the caller. The trace error
// and the returned error differ only where the returned error is enriched with
// stderr/stdout detail that the historical status-level trace line omits, so
// the line-format trace stays compatible with prior releases. bd writes
// structured errors to stdout (JSON envelope) under --json while stderr is
// often empty, so the generic-error path surfaces whichever stream has content
// rather than a bare "exit status 1".
func classifyBDExecResult(parent, ctx context.Context, name string, timeout time.Duration, start time.Time, out []byte, stderr string, runErr error) (status string, traceErr, resultErr error) {
	if runErr == nil && name == "bd" && bdOutputIndicatesSilentFallback(stderr) {
		fallbackErr := fmt.Errorf("%w: %s", ErrBDSilentFallback, strings.TrimSpace(stderr))
		return "error", fallbackErr, fallbackErr
	}
	if ctx.Err() == context.DeadlineExceeded {
		timeoutErr := bdExecTimeoutError(parent, timeout, start)
		if stderr != "" {
			return "timeout", timeoutErr, fmt.Errorf("%w: %s", timeoutErr, stderr)
		}
		return "timeout", timeoutErr, timeoutErr
	}
	if runErr != nil {
		if detail := bdFailureDetail(name, out, stderr); detail != "" {
			return "error", runErr, fmt.Errorf("%w: %s", runErr, detail)
		}
	}
	return "done", runErr, runErr
}

// bdFailureDetail composes the operator-facing detail for a failed invocation
// out of the two streams bd splits its output across.
//
// bd writes unrelated startup notices to stderr BEFORE the command runs — the
// BD_OTEL_* deprecation warning is the live example — so on a bd that both nags
// and fails, stderr's FIRST line is the nag and the line saying what actually
// broke sits below it. Every single-line render of the wrapped error (the cache
// problem tile, `gc status`, a journal grep) then shows the nag. That is how a
// permanently failing `bd sql ready projection` on maintainer-city read as a
// telemetry warning for a night while the controller starved.
//
// So the detail leads with bd's own Error:/Hint: lines (cmd/bd/errors.go) and
// keeps everything else verbatim, in order, after them. NOTHING is dropped.
//
// One shape leads with the stdout --json error envelope instead: stderr that
// holds nothing but "warning:" lines (bdStderrOnlyWarnings) while stdout
// carries an envelope stderr does not already repeat. That is a command that
// warned and then failed with its envelope — a multi-id `bd dep list` that
// skipped unknown ids and then stopped at a refusal from bd serve, possibly
// after the BD_OTEL_* nag. The envelope says what ended the command, so it
// goes first and the warnings follow it. When stderr holds any other line, the
// detail is hoisted stderr alone, as before: `bd show --json` on a lookup that
// failed writes the real cause ("Error fetching <id>: ...") to stderr and a
// constant "no issues found matching the provided IDs" envelope to stdout, and
// leading with that envelope would read a failed lookup as a confirmed miss.
// Every other shape — a single line, stderr that already leads with the
// error, stderr with no bd error line, empty stderr, a non-bd command —
// composes byte-for-byte what it composed before this envelope rule.
//
// bd's .beads/.env notices (isBdEnvFileNotice) go last, after whatever says
// what failed, and do not count as stderr when choosing between the streams.
// bd v1.3.3 and later print one on every command for each key outside their
// .beads/.env allowlist. v1.3.3 also refused the GT_ROOT line every rig `gc rig
// add` creates carries there (v1.3.4 admits GT_ROOT again), and any other key a
// user puts in that file still draws the notice. If those lines counted, a --json failure bd reports only on stdout (bd close, dep
// list, label add) would lose its envelope: the error text would hold just the
// notices, and the text classifiers (isBdNotFound, isBdTransientWriteError)
// would stop recognizing it.
func bdFailureDetail(name string, out []byte, stderr string) string {
	detail := strings.TrimSpace(stderr)
	if name != "bd" {
		return detail
	}
	detail, notices := splitBdEnvFileNotices(detail)
	envelope := bdStdoutErrorDetail(out)
	switch {
	case detail == "":
		// bd writes structured errors to stdout under --json while stderr is
		// often empty.
		detail = envelope
	case envelope != "" && !strings.Contains(detail, envelope) && bdStderrOnlyWarnings(detail):
		// stderr holds only warnings, so the stdout envelope is what ended
		// the command. A multi-id `bd dep list` that stops at a refusal (a
		// 401 or a 429 from bd serve) has already warned about each id it
		// skipped, so stderr reads "no issue found matching ... (skipped)"
		// while the envelope says why the command failed. A stderr with any
		// other line says what failed itself and takes the default case.
		detail = envelope + "\n" + hoistBdErrorLines(detail)
	default:
		detail = hoistBdErrorLines(detail)
	}
	switch {
	case notices == "":
		return detail
	case detail == "":
		return notices
	default:
		return detail + "\n" + notices
	}
}

// bdStderrOnlyWarnings reports whether every non-blank line of stderr is a
// bd "warning:" line (any case), the shape of bd's per-id skip warnings and
// its startup nags. An empty stderr counts too, though bdFailureDetail
// handles that case before asking.
func bdStderrOnlyWarnings(stderr string) bool {
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(strings.ToLower(line), "warning:") {
			return false
		}
	}
	return true
}

// isBdEnvFileNotice reports whether line is the notice bd (v1.3.3 and later,
// gastownhall/beads#7879) prints to stderr for a .beads/.env key outside its
// allowlist: "beads: ignoring <KEY> from .beads/.env (<reason>)". bd prints it
// before the command runs and ignores the key, so the line says nothing about
// why a command failed.
func isBdEnvFileNotice(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, "beads: ignoring ") && strings.Contains(trimmed, " from .beads/.env (")
}

// splitBdEnvFileNotices separates bd's .beads/.env notices from the rest of
// detail, each part keeping its lines in their original order. Detail without
// a notice comes back unchanged.
func splitBdEnvFileNotices(detail string) (rest, notices string) {
	if !strings.Contains(detail, " from .beads/.env (") {
		return detail, ""
	}
	var kept, moved []string
	for _, line := range strings.Split(detail, "\n") {
		if isBdEnvFileNotice(line) {
			moved = append(moved, line)
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n")), strings.Join(moved, "\n")
}

// bdErrorLinePrefixes are the prefixes bd stamps on the lines that say what
// failed (cmd/bd/errors.go: HandleError, HandleErrorWithHint).
var bdErrorLinePrefixes = []string{"Error:", "Fatal:", "Hint:"}

func hoistBdErrorLines(detail string) string {
	lines := strings.Split(detail, "\n")
	if len(lines) < 2 || isBdErrorLine(lines[0]) {
		return detail
	}
	leading := make([]string, 0, len(lines))
	trailing := make([]string, 0, len(lines))
	for _, line := range lines {
		if isBdErrorLine(line) {
			leading = append(leading, line)
			continue
		}
		trailing = append(trailing, line)
	}
	if len(leading) == 0 {
		return detail
	}
	return strings.Join(append(leading, trailing...), "\n")
}

func isBdErrorLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	for _, prefix := range bdErrorLinePrefixes {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

// bdExecTimeoutError formats the deadline error after the per-command context
// expired, attributed to whichever budget actually won the race. ctx's
// effective deadline is min(parent deadline, start+timeout): when the caller's
// parent deadline is the binding one (for example the short claim-time
// gc.current_run_id write budget), it reports that effective budget so the
// failure is not misreported as the much larger per-command bd timeout; when
// the per-command timer wins, it reports that timeout unchanged.
//
// The result wraps ErrBDCommandTimeout while keeping the "timed out after ..."
// text unchanged, because IsTimeoutError and other substring classifiers
// match on it.
func bdExecTimeoutError(parent context.Context, timeout time.Duration, start time.Time) error {
	if deadline, ok := parent.Deadline(); ok && deadline.Before(start.Add(timeout)) {
		budget := deadline.Sub(start)
		if budget < 0 {
			budget = 0
		}
		return bdCommandTimeoutError{msg: fmt.Sprintf("timed out after %s (caller deadline)", budget.Round(time.Millisecond))}
	}
	return bdCommandTimeoutError{msg: fmt.Sprintf("timed out after %s", timeout)}
}

// bdCommandTimeoutError is the exec runner's deadline error: its text names
// the budget that fired and it unwraps to ErrBDCommandTimeout.
type bdCommandTimeoutError struct {
	msg string
}

func (e bdCommandTimeoutError) Error() string { return e.msg }

func (e bdCommandTimeoutError) Unwrap() error { return ErrBDCommandTimeout }

func bdTelemetryAgentID(env map[string]string) string {
	for _, key := range []string{"GC_ALIAS", "GC_AGENT"} {
		if env != nil {
			if value := strings.TrimSpace(env[key]); value != "" {
				return value
			}
		}
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	return ""
}

func bdCommandTimeoutFor(name string, args []string) time.Duration {
	if name != "bd" || len(args) == 0 {
		return bdCommandTimeout
	}
	if len(args) >= 2 && args[0] == "create" && args[1] == "--graph" {
		return bdGraphApplyCommandTimeout
	}
	switch args[0] {
	case "count", "list", "ready", "show", "sql", "stats", "version":
		return bdReadCommandTimeout
	case "query":
		return bdQueryCommandTimeout
	default:
		return bdCommandTimeout
	}
}

// bdStdoutErrorDetail extracts a human-readable error description from
// bd's JSON error envelope on stdout. bd writes structured errors as
// {"error": "...", "schema_version": N} on stdout when invoked with
// --json, while stderr is often empty. Returns "" when the output does
// not look like a bd error envelope so callers can fall through.
func bdStdoutErrorDetail(out []byte) string {
	trimmed := bytes.TrimSpace(extractJSON(out))
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ""
	}
	var env struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return ""
	}
	return strings.TrimSpace(env.Error)
}

const (
	bdSilentFallbackMarkerImport  = "auto-importing"
	bdSilentFallbackMarkerEmptyDB = "into empty database"
)

func bdOutputIndicatesSilentFallback(s string) bool {
	lower := strings.ToLower(s)
	return strings.Contains(lower, bdSilentFallbackMarkerImport) &&
		strings.Contains(lower, bdSilentFallbackMarkerEmptyDB)
}

// PurgeRunnerFunc executes a bd purge command with custom dir and env.
// Unlike CommandRunner, this supports environment variable manipulation
// needed by bd purge (BEADS_DIR override).
type PurgeRunnerFunc func(dir string, env []string, args ...string) ([]byte, error)

// PurgeResult holds the outcome of a bd purge operation.
type PurgeResult struct {
	Purged int
}

// BdStore implements Store by shelling out to the bd CLI (beads v0.55.1+).
// It delegates all persistence to bd's embedded Dolt database.
type BdStore struct {
	dir         string          // city root directory (where .beads/ lives)
	runner      CommandRunner   // injectable for testing
	purgeRunner PurgeRunnerFunc // injectable for testing; nil uses exec default
	idPrefix    string          // bead ID prefix owned by this store, without trailing "-"

	listSkipLabelsEnabled bool // whether bd list may receive --skip-labels

	// beforeTx runs as each Tx begins; see WithBdStoreBeforeTx.
	beforeTx func()

	// relocatedClasses names the coordination classes this ledger does not
	// serve. Empty on every city that keeps all classes on one store, which is
	// what makes the SQL guard inert there. See bdsql_relocation.go.
	relocatedClasses []RelocatedClass

	// txProjectionTimeout bounds a staged Tx's wait for an update to read
	// back (waitForUpdateProjection). Zero means bdTxProjectionTimeout; tests
	// shorten it.
	txProjectionTimeout time.Duration

	readyProjectionMu      sync.Mutex
	readyProjectionChecked bool
	readyProjectionEnabled bool
	// readyProjectionDoorValue names which bd verb fills this scope's
	// is_blocked column: `bd sql` where the backend implements it, `bd blocked`
	// where it does not. See bdstore_ready_projection.go.
	readyProjectionDoorValue readyProjectionDoor
	// readyProjectionVersionErr memoizes the ErrReadyProjectionUnsupported this
	// store owes every later caller when the bd on PATH predates the is_blocked
	// projection. Store-local rather than scope-latched: the bd binary is a
	// property of the process, not of the ledger. See bdstore_ready_projection.go.
	readyProjectionVersionErr error
	// readyProjectionScope memoizes, per SCOPE PATH, the verdict that this
	// ledger cannot serve the ready projection at all. Shared with every other
	// store rooted at the same directory, because cmd/gc rebuilds a store per
	// request and the control dispatcher rebuilds one every few seconds. See
	// bdstore_ready_projection.go.
	readyProjectionScope *readyProjectionScopeGuard

	// condReleaseLatchedUnsupported records that this bd rejected the
	// conditional-release flags, so ReleaseIfCurrent and UpdateIfAssignment
	// refuse with a typed error for the rest of the process without paying a
	// failed subprocess each time (bdstore_conditional_release.go).
	condReleaseMu                 sync.Mutex
	condReleaseLatchedUnsupported bool

	// Conditional-write (ConditionalWriter) capability state, populated lazily on
	// the first conditional write (bdstore_conditional.go). condWriteProbed/
	// condWriteCapable memoize the four-verb --if-revision probe; condWriteLatched
	// records a runtime unsupported response and is authoritative over the probe.
	condWriteMu      sync.Mutex
	condWriteProbed  bool
	condWriteCapable bool
	condWriteLatched bool
	// condWriteProbeErr memoizes a probe SUBPROCESS failure (bd missing or
	// broken) so incapable-because-broken stays distinguishable from
	// incapable-because-old on every later capability answer.
	condWriteProbeErr error
	// condWriteHTTPScope records that the probe found an http (`bd connect`)
	// scope, where conditional writes are never offered
	// (bdHTTPScopeConditionalWritesReason).
	condWriteHTTPScope bool

	// condWritesStamp carries the factory-stamped beads.conditional_writes
	// mode plus the once-per-store degrade latch, under its own mutex
	// (disjoint from condWriteMu's capability state; no nesting).
	condWritesStamp

	// unreadStore memoizes, per SCOPE PATH, whether an empty whole-ledger read
	// from this scope can be believed while a second bead database sits unread
	// in its .beads/. Shared with every other store rooted at the same
	// directory, because the API builds a throwaway store per request. See
	// unread_store_notice.go.
	unreadStore *unreadStoreGuard
	// noticeSink redirects operator notices away from stderr; nil is stderr.
	noticeSink io.Writer

	// inlineDeps records whether bd's list JSON has been seen to carry each
	// row's dependency edges beside it, which is what lets a CachingStore over
	// this store serve down-deps and complete-ready reads from the snapshot.
	// See bdstore_inline_deps.go.
	inlineDeps inlineDependencyProjection

	localStrings *localSidecar // clone-local data; see Store.SetLocalString
}

const (
	bdTransientWriteAttempts = 3
	bdTransientReadAttempts  = 3
)

var (
	_ ConditionalAssignmentReleaser = (*BdStore)(nil)
	_ ConditionalAssigneeTransferer = (*BdStore)(nil)
)

// BdStoreOption configures optional bd CLI behavior for a BdStore.
type BdStoreOption func(*BdStore)

// WithBdStoreListSkipLabels controls whether List may pass --skip-labels to bd.
// Keep disabled unless the caller has opted into bd 1.0.5-compatible CLI
// semantics; bd 1.0.4 rejects the flag.
func WithBdStoreListSkipLabels(enabled bool) BdStoreOption {
	return func(s *BdStore) {
		s.listSkipLabelsEnabled = enabled
	}
}

// WithBdStoreBeforeTx registers fn to run each time Tx begins, before the
// callback reads anything. A caller whose runner answers repeated bd reads from
// a memo drops that memo here, so a transaction stages its writes against the
// beads as the ledger holds them now rather than as an earlier read saw them.
func WithBdStoreBeforeTx(fn func()) BdStoreOption {
	return func(s *BdStore) {
		s.beforeTx = fn
	}
}

// WithBdStoreRelocatedClasses declares the coordination classes this store's bd
// ledger no longer serves, so its SQL-backed reads stop believing the empty
// result bd hands back for beads it cannot see: a read scoped to one bead
// refuses, and a read over a set of them drops the ones that moved and answers
// about the rest. See bdsql_relocation.go for why bd cannot detect this itself.
//
// A city that relocates nothing passes no classes and the guard cannot fire.
func WithBdStoreRelocatedClasses(classes ...RelocatedClass) BdStoreOption {
	return func(s *BdStore) {
		s.relocatedClasses = append(s.relocatedClasses, classes...)
	}
}

// guardRelocatedClassIDs returns a refusal when any of ids belongs to a class
// this store's ledger does not serve. It is the precondition of every
// id-scoped, SQL-backed BdStore read and write whose answer is ABOUT the ids it
// was given — a CAS on one bead, say. A read that answers about a SET of ids
// partitions instead (see fetchReadyProjection): refusing a whole batch because
// one member moved would throw away a correct answer about all the others.
func (s *BdStore) guardRelocatedClassIDs(op string, ids ...string) error {
	if s == nil || len(s.relocatedClasses) == 0 {
		return nil
	}
	return RelocatedClassRefusal(op, relocatedClassesForIDs(s.relocatedClasses, ids...))
}

// relocatedClassesForID reports the relocated classes owning a single id, for
// the callers that partition a batch rather than refuse it.
func (s *BdStore) relocatedClassesForID(id string) []RelocatedClass {
	if s == nil || len(s.relocatedClasses) == 0 {
		return nil
	}
	return relocatedClassesForIDs(s.relocatedClasses, id)
}

// NewBdStore creates a BdStore rooted at dir using the given runner.
func NewBdStore(dir string, runner CommandRunner, opts ...BdStoreOption) *BdStore {
	return NewBdStoreWithPrefix(dir, runner, "", opts...)
}

// NewBdStoreWithPrefix creates a BdStore with an explicit owned bead ID prefix.
func NewBdStoreWithPrefix(dir string, runner CommandRunner, idPrefix string, opts ...BdStoreOption) *BdStore {
	s := &BdStore{
		dir:                  dir,
		runner:               runner,
		idPrefix:             normalizeIDPrefix(idPrefix),
		unreadStore:          guardForScope(dir),
		readyProjectionScope: readyProjectionGuardForScope(dir),
		localStrings:         newLocalSidecar(bdLocalSidecarPath(dir)),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// bdLocalSidecarPath returns the path of the clone-local sidecar file for a
// BdStore rooted at dir, or "" (in-memory-only) if dir is unset.
func bdLocalSidecarPath(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, ".beads", "local-strings.json")
}

// IDPrefix returns the bead ID prefix owned by this store, without trailing "-".
func (s *BdStore) IDPrefix() string {
	if s == nil {
		return ""
	}
	return s.idPrefix
}

// Dir returns the root directory this store was constructed with (where
// .beads/ lives). Callers that need to build an equivalent throwaway store
// bound to a different context (e.g. a per-request scoped clone) use this
// to target the same backend without a second, parallel way to track it.
func (s *BdStore) Dir() string {
	if s == nil {
		return ""
	}
	return s.dir
}

// ListSkipLabelsEnabled reports whether this store may ask bd list to skip
// label hydration.
func (s *BdStore) ListSkipLabelsEnabled() bool {
	return s != nil && s.listSkipLabelsEnabled
}

// Init initializes a beads database via bd init --server. This is an admin
// operation on BdStore directly, not part of the Store interface (MemStore/
// FileStore don't need it). If host is non-empty, --server-host (and
// optionally --server-port) are added to connect to a remote dolt server.
func (s *BdStore) Init(prefix, host, port string) error {
	args := []string{"init", "--server", "-p", prefix, "--skip-hooks"}
	if host != "" {
		args = append(args, "--server-host", host)
	}
	if port != "" {
		args = append(args, "--server-port", port)
	}
	_, err := s.runner(s.dir, "bd", args...)
	if err != nil {
		return fmt.Errorf("bd init: %w", err)
	}
	return nil
}

// ConfigSet sets a bd config key/value pair via bd config set.
func (s *BdStore) ConfigSet(key, value string) error {
	_, err := s.runner(s.dir, "bd", "config", "set", key, value)
	if err != nil {
		return fmt.Errorf("bd config set: %w", err)
	}
	return nil
}

// SetPurgeRunner overrides the default exec-based purge implementation.
// Used in tests to inject a fake runner.
func (s *BdStore) SetPurgeRunner(fn PurgeRunnerFunc) {
	s.purgeRunner = fn
}

// Purge runs "bd purge" to remove closed ephemeral beads from the given
// beads directory. Uses a 60-second timeout as a safety circuit breaker.
// The beadsDir is the .beads/ directory path; bd runs from its parent.
// A real purge passes --force: without it bd purge only previews and exits
// non-zero when anything matches. A dry run passes --dry-run and never
// --force.
func (s *BdStore) Purge(beadsDir string, dryRun bool) (PurgeResult, error) {
	args := []string{"purge", "--json"}
	if dryRun {
		args = append(args, "--dry-run")
	} else {
		args = append(args, "--force")
	}

	dir := filepath.Dir(beadsDir)
	// Route through the shared bd exec env policy (auto-backup opt-out and
	// any other bd-only env normalization) like every other bd exec; the
	// BEADS_DIR override replaces any inherited value. execPurge runs the bd
	// on PATH, so that is the binary the OTEL env translation probes.
	env := execEnvFor("bd", processEnvSnapshotExcludingNativeDoltOpen(), map[string]string{"BEADS_DIR": beadsDir}, func() bool {
		return bdReadsStandardOTELEnv(context.Background(), "bd")
	})

	var out []byte
	var err error
	if s.purgeRunner != nil {
		out, err = s.purgeRunner(dir, env, args...)
	} else {
		out, err = execPurge(dir, env, args)
	}
	if err != nil {
		return PurgeResult{}, fmt.Errorf("bd purge: %w", err)
	}

	// Parse JSON output to get purged count.
	jsonBytes := extractJSON(out)
	var result struct {
		PurgedCount *int `json:"purged_count"`
	}
	if err := json.Unmarshal(jsonBytes, &result); err != nil {
		return PurgeResult{}, fmt.Errorf("bd purge: unexpected output format: %s", strings.TrimSpace(string(out)))
	}

	purged := 0
	if result.PurgedCount != nil {
		purged = *result.PurgedCount
	}
	return PurgeResult{Purged: purged}, nil
}

// execPurge runs bd purge via exec.CommandContext with a 60-second timeout.
// env must already be the final child env built by execEnvFor (see Purge).
func execPurge(dir string, env, args []string) ([]byte, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "bd", args...)
	cmd.Dir = dir
	cmd.Env = env

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	traceExit := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			traceExit = exitErr.ExitCode()
		} else {
			traceExit = -1
		}
	}
	TraceBDCall("go:bdstore.execPurge", dir, args, start, traceExit, err)
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("timed out after 60s")
	}
	if err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = strings.TrimSpace(stdout.String())
		}
		return nil, fmt.Errorf("%w (%s)", err, errMsg)
	}
	return stdout.Bytes(), nil
}

// extractJSON finds the first JSON value (object or array) in raw output
// that may contain non-JSON preamble (warnings, debug lines).
func extractJSON(data []byte) []byte {
	objStart := bytes.IndexByte(data, '{')
	arrStart := bytes.IndexByte(data, '[')

	switch {
	case objStart >= 0 && arrStart >= 0:
		if arrStart < objStart {
			return data[arrStart:]
		}
		return data[objStart:]
	case objStart >= 0:
		return data[objStart:]
	case arrStart >= 0:
		return data[arrStart:]
	default:
		return data
	}
}

// truncateRawOutput returns a trimmed slice of bd CLI output suitable for
// embedding in error messages. Limits to maxBytes to keep error strings
// bounded, marking truncation explicitly so the reader knows there's more.
func truncateRawOutput(data []byte, maxBytes int) string {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) <= maxBytes {
		return string(trimmed)
	}
	return string(trimmed[:maxBytes]) + "...(truncated)"
}

// bdAutoBackupOptOutEnvKey disables bd's PersistentPostRun auto-backup (the
// hardcoded "backup_export" Dolt remote synced into <root>/.beads/backup on
// nearly every bd invocation, with no retention). A stuck-looping
// backup_export sync was the root cause of the 2026-06-08 town-wide wedge
// (ga-0eq), and the unrotated archives reached 210GB on one dev store
// (ga-yfbs28). gc's projected envs already opt out (cmd/gc applyBdAutoBackupOptOut);
// injecting it here covers every other runner-spawned bd call — hook claim,
// store bridge, t3bridge, libstore, provider lifecycle — current and future.
const bdAutoBackupOptOutEnvKey = "BD_BACKUP_ENABLED"

// Legacy and current bd OTEL env var names. bd v1.2.0, v1.2.1 and v1.3.0+
// deprecate the legacy BD_OTEL_METRICS_URL / BD_OTEL_LOGS_URL names in favor
// of the standard OTEL_EXPORTER_OTLP_*_ENDPOINT names gated by
// BD_OTEL_ENABLED=true, and log a stderr deprecation warning on every
// invocation that still carries a legacy name; older bd reads only the legacy
// names.
//
// gc's own telemetry (SetProcessOTELAttrs and OTELEnvMap,
// internal/telemetry/subprocess.go) emits BD_OTEL_ENABLED=true plus the
// standard OTEL_EXPORTER_OTLP_METRICS_ENDPOINT /
// OTEL_EXPORTER_OTLP_LOGS_ENDPOINT names, and no legacy names. The standard
// names are deliberately visible to every OTel-aware child gc spawns, not
// only bd, and they overwrite any per-signal endpoint already present in gc's
// process environment.
//
// translateBdLegacyOTELEnv therefore only translates legacy names that come
// from the user or the inherited environment, scoped to the "bd" exec.
const (
	bdLegacyOTELMetricsURLKey = "BD_OTEL_METRICS_URL"
	bdLegacyOTELLogsURLKey    = "BD_OTEL_LOGS_URL"
	bdLegacyOTELStdoutKey     = "BD_OTEL_STDOUT"
	bdOTELEnabledEnvKey       = "BD_OTEL_ENABLED"
	bdOTELMetricsEndpointKey  = "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT"
	bdOTELLogsEndpointKey     = "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"
)

// execEnvFor assembles the child environment for a runner exec. For bd
// commands the auto-backup opt-out is injected as a baseline, replacing any
// value inherited from the parent process (matching the unconditional
// projected-env opt-out policy); an explicit per-call override still wins
// because mergeEnv applies overrides last. The merged bd environment then has
// its legacy BD_OTEL_* telemetry names translated (translateBdLegacyOTELEnv),
// so inherited and override-supplied names are treated alike;
// readsStandardOTEL is consulted only when there is something to translate.
// Non-bd commands (e.g. direct dolt queries) are otherwise passed through
// untouched.
//
// Whatever the child, its env never carries bd's migrate consent
// (WithoutBDMigrateConsentEnv): a script this runner starts runs bd too.
func execEnvFor(name string, baseEnv []string, overrides map[string]string, readsStandardOTEL func() bool) []string {
	if name != "bd" {
		return WithoutBDAmbientRemotes(WithoutBDMigrateConsentEnv(mergeEnv(baseEnv, overrides)))
	}
	baseEnv = append(envWithout(baseEnv, bdAutoBackupOptOutEnvKey), bdAutoBackupOptOutEnvKey+"=false")
	return WithoutBDAmbientRemotes(WithoutBDMigrateConsentEnv(translateBdLegacyOTELEnv(mergeEnv(baseEnv, overrides), readsStandardOTEL)))
}

// translateBdLegacyOTELEnv rewrites the legacy BD_OTEL_METRICS_URL /
// BD_OTEL_LOGS_URL names, which gc's own telemetry no longer emits but which a
// user or the inherited environment may still set, into the names a
// current bd reads, scoped to this bd child's environment only. It applies the
// same mapping bd itself applies at startup, so the bd exports exactly as it
// would have, minus the deprecation warning:
//
//   - each legacy URL replaces its own signal's OTEL_EXPORTER_OTLP_*_ENDPOINT
//     (the legacy name wins, as in bd), and the other signal's endpoint is
//     left alone;
//   - BD_OTEL_ENABLED is set to true, because a legacy URL enables bd's
//     telemetry whatever BD_OTEL_ENABLED says.
//
// environ is returned unchanged when neither legacy URL is set (so a bd child
// with no telemetry configured never gains BD_OTEL_ENABLED=true), when
// BD_OTEL_STDOUT is true (bd's console-exporter mapping is left to bd), and
// when readsStandardOTEL reports a bd that reads only the legacy names, whose
// export would otherwise stop.
func translateBdLegacyOTELEnv(environ []string, readsStandardOTEL func() bool) []string {
	metricsURL := lastEnvValue(environ, bdLegacyOTELMetricsURLKey)
	logsURL := lastEnvValue(environ, bdLegacyOTELLogsURLKey)
	if metricsURL == "" && logsURL == "" {
		return environ
	}
	if strings.EqualFold(lastEnvValue(environ, bdLegacyOTELStdoutKey), "true") || !readsStandardOTEL() {
		return environ
	}
	out := envWithout(environ, bdLegacyOTELMetricsURLKey)
	out = envWithout(out, bdLegacyOTELLogsURLKey)
	out = envWithout(out, bdOTELEnabledEnvKey)
	out = append(out, bdOTELEnabledEnvKey+"=true")
	if metricsURL != "" {
		out = append(envWithout(out, bdOTELMetricsEndpointKey), bdOTELMetricsEndpointKey+"="+metricsURL)
	}
	if logsURL != "" {
		out = append(envWithout(out, bdOTELLogsEndpointKey), bdOTELLogsEndpointKey+"="+logsURL)
	}
	return out
}

// lastEnvValue returns the value of the last entry for key in environ, or ""
// if key is absent. Scanning from the end matches the "later entries win"
// convention the rest of this file's env helpers already follow.
func lastEnvValue(environ []string, key string) string {
	prefix := key + "="
	for i := len(environ) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(environ[i], prefix); ok {
			return v
		}
	}
	return ""
}

// envWithout returns a copy of environ with all entries for the given key removed.
func envWithout(environ []string, key string) []string {
	prefix := key + "="
	out := make([]string, 0, len(environ))
	for _, e := range environ {
		if !strings.HasPrefix(e, prefix) {
			out = append(out, e)
		}
	}
	return out
}

// envWithoutPrefix returns a copy of environ without variables whose names
// begin with prefix. Matching stops at the first '=' so a value containing the
// prefix is never mistaken for a variable name.
func envWithoutPrefix(environ []string, prefix string) []string {
	out := make([]string, 0, len(environ))
	for _, entry := range environ {
		key, _, ok := strings.Cut(entry, "=")
		if ok && strings.HasPrefix(key, prefix) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func mergeEnv(environ []string, overrides map[string]string) []string {
	if len(overrides) == 0 {
		return append([]string(nil), environ...)
	}
	keys := make([]string, 0, len(overrides))
	for key := range overrides {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := append([]string(nil), environ...)
	for _, key := range keys {
		out = envWithout(out, key)
		out = append(out, key+"="+overrides[key])
	}
	return out
}

// StringMap is a map[string]string that tolerates non-string JSON values
// (booleans, numbers) by coercing them to their string representation.
// This prevents bd CLI's type-inference from breaking metadata deserialization
// (e.g., bd stores "true" as JSON boolean true, "42" as JSON number 42).
type StringMap map[string]string

// UnmarshalJSON implements json.Unmarshaler for StringMap.
func (m *StringMap) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	result := make(map[string]string, len(raw))
	for k, v := range raw {
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			result[k] = s
			continue
		}
		// Coerce non-string values to their JSON text representation
		// (e.g., true → "true", 42 → "42").
		result[k] = strings.TrimSpace(string(v))
	}
	*m = result
	return nil
}

// bdRevision is bd's signed optimistic-concurrency token at the JSON edge.
// Current bd emits a decimal string; older supported versions emitted a JSON
// integer. Both forms parse directly to int64 without passing through float64.
type bdRevision int64

// UnmarshalJSON accepts current decimal-string and legacy integer revisions.
func (r *bdRevision) UnmarshalJSON(data []byte) error {
	token := bytes.TrimSpace(data)
	if len(token) == 0 {
		return errors.New("bd revision is empty")
	}
	// A JSON null revision means the row has no recorded token yet (legacy rows,
	// or a backend that has not minted one). Decode it as the zero token — the
	// same "no revision" sentinel a never-mutated bead carries — rather than
	// failing the whole issue decode on strconv.ParseInt("null").
	if string(token) == "null" {
		*r = 0
		return nil
	}

	decimal := string(token)
	if token[0] == '"' {
		if err := json.Unmarshal(token, &decimal); err != nil {
			return fmt.Errorf("decoding bd revision string: %w", err)
		}
	}
	value, err := strconv.ParseInt(decimal, 10, 64)
	if err != nil {
		return fmt.Errorf("decoding bd revision %q: %w", decimal, err)
	}
	*r = bdRevision(value)
	return nil
}

// bdIssue is the JSON shape returned by bd CLI commands. We decode only the
// fields Gas City cares about; all others are silently ignored.
type bdIssue struct {
	ID           string       `json:"id"`
	Title        string       `json:"title"`
	Status       string       `json:"status"`
	IssueType    string       `json:"issue_type"`
	Priority     *int         `json:"priority,omitempty"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
	Assignee     string       `json:"assignee"`
	From         string       `json:"from"`
	ParentID     string       `json:"parent"`
	Ref          string       `json:"ref"`
	Needs        []string     `json:"needs"`
	Description  string       `json:"description"`
	Labels       []string     `json:"labels"`
	Metadata     StringMap    `json:"metadata,omitempty"`
	Dependencies []bdIssueDep `json:"dependencies,omitempty"`
	// DependencyCount is bd's own count of this row's BLOCKING edges,
	// projected from the same dependency table and the same query as
	// Dependencies. It is the control that turns "bd carried edges inline"
	// into a falsifiable claim — see bdstore_inline_deps.go. A pointer so a bd
	// that omits the field stays distinguishable from one reporting zero.
	DependencyCount *int         `json:"dependency_count,omitempty"`
	Ephemeral       bool         `json:"ephemeral,omitempty"`
	NoHistory       bool         `json:"no_history,omitempty"`
	DeferUntil      *time.Time   `json:"defer_until,omitempty"`
	IsBlocked       optionalBool `json:"is_blocked,omitempty"`
	// CloseReason is bd's close_reason column: the --reason given to bd close.
	CloseReason string `json:"close_reason,omitempty"`
	// Revision carries bd's optimistic-concurrency token for ConditionalWriter.
	// Older bd versions omit it, so it decodes to 0; toBead stamps it onto the
	// otherwise json:"-" Bead.Revision field.
	Revision bdRevision `json:"revision,omitempty"`
}

type bdIssueDep struct {
	IssueID        string `json:"issue_id"`
	DependsOnID    string `json:"depends_on_id"`
	Type           string `json:"type"`
	ID             string `json:"id"`
	DependencyType string `json:"dependency_type"`
}

// PartialResultError indicates that a list-style bd command returned at least
// one usable entry but could not produce a complete result because some entries
// failed to parse or one underlying tier failed. The successful entries are
// still returned alongside this error; callers that can surface partial data
// may proceed with those rows, while callers that require a complete picture
// should treat this as a hard failure.
type PartialResultError struct {
	// Op identifies the bd subcommand that produced the partial result
	// (e.g. "bd list", "bd ready").
	Op string
	// Err wraps the joined per-entry parse errors from parseIssuesTolerant.
	Err error
}

// Error reports the operation and underlying parse failures.
func (e *PartialResultError) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("%s: %v", e.Op, e.Err)
}

// Unwrap returns the joined parse error so errors.Is / errors.As traversal
// continues into the underlying causes.
func (e *PartialResultError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// IsPartialResult reports whether err wraps a PartialResultError.
func IsPartialResult(err error) bool {
	var partial *PartialResultError
	return errors.As(err, &partial)
}

// IsIssueTypeRefused reports whether err is a store refusing a bead type its
// type registry does not define. bd validates a list's --type, like a
// create's, against the store's built-in and custom types and answers
// `invalid issue type "<type>"`; a store gc does not serve (an adopted rig
// store, until gc's types are registered) keeps bd's own registry. The
// refusal proves the store holds no row of that type, since bd creates none.
func IsIssueTypeRefused(err error) bool {
	return err != nil && strings.Contains(err.Error(), "invalid issue type")
}

// IsTimeoutError reports whether err was caused by a store/bd query exceeding
// its time budget — a per-command bd exec timeout (bdExecTimeoutError, "timed
// out after ...") or a context deadline. It deliberately excludes cancellation
// (context.Canceled) and genuine store-read failures (parse errors, connection
// resets, "read failed"): those are not contention signals. Callers use it to
// tell a query that merely ran out of time under store contention — safe to
// relax for idempotent work — apart from an error that must be treated as a
// hard failure. Message matching is required because bd exec timeouts are
// formatted strings that do not wrap the context.DeadlineExceeded sentinel
// (bdExecTimeoutError, and the second formatter in execPurge).
//
// SCOPE WARNING — substring-based, and safe only where a false positive is
// harmless. The current caller (isGateContentionTimeout) relaxes a gate for
// orders whose re-run is a no-op by contract, so a wrong "yes" costs a
// duplicate dispatch and nothing more. On any path where timeout-versus-hard-
// failure carries real weight, do not use this: a genuine outage whose message
// happens to embed "deadline exceeded" would be misread as contention, and a
// parse failure carries up to 200 bytes of raw bd output (bead titles) that the
// caller does not control.
//
// It also matches on the flattened text of an errors.Join, so a chain mixing a
// timeout with a hard failure reports true. That is deliberate for this caller:
// the only join that reaches the gate carrying a timeout leaf is
// mergeListTierResults, which fires only when BOTH list tiers fail — maximal
// contention, where relaxing an idempotent gate is exactly the intended
// behavior. Do not generalize that reasoning to another call site. Tightening
// this to "every leaf must be timeout-shaped" would fail an idempotent gate
// CLOSED under the worst contention there is, restoring the vp-gprv starvation;
// TestIsTimeoutError and TestGateFailClosed pin the mixed-chain outcome in both
// directions so that regression cannot land silently.
//
// This is the fourth transient-error classifier in the tree, each with an
// overlapping but deliberately different needle set. Keep them in sync only
// where the semantics genuinely match:
//   - isBdAmbiguousWriteError (this file) — write-path ambiguity; a broader
//     connection-error set, because a half-applied write must be retried on
//     transport faults this function ignores.
//   - isTransientWorkQueryFailure (internal/dispatch/control.go) and
//     isTransientGraphApplyError (internal/molecule/graph_apply.go) — both gate
//     on an operation marker before matching needles, which bounds the text
//     they can misread. This function has no such gate.
func IsTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "timed out after") ||
		strings.Contains(msg, "deadline exceeded")
}

// parseIssuesTolerant unmarshals bd list output, skipping any entries that
// fail to parse (e.g. corrupt metadata with non-string values). bd 1.0.4 emits
// a top-level array; bd 1.0.5 may emit an object envelope with an issues array.
// This prevents a single bad bead from breaking all list operations.
func parseIssuesTolerant(data []byte) ([]bdIssue, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	raw, err := bdListIssueRows(data)
	if err != nil {
		// Include a snippet of the raw bd output so the failure surface is
		// diagnosable. Historical case (gascity #1726): bd returned the
		// literal string "None" and the unwrapped error was the opaque
		// "invalid character 'N' looking for beginning of value" with no
		// hint that the offending byte was a Python None text.
		return nil, fmt.Errorf("parsing JSON: raw=%q: %w", truncateRawOutput(data, 200), err)
	}
	result := make([]bdIssue, 0, len(raw))
	var parseErr error
	for _, r := range raw {
		var issue bdIssue
		if err := json.Unmarshal(r, &issue); err != nil {
			var peek struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(r, &peek)
			if peek.ID == "" {
				peek.ID = "<unknown>"
			}
			parseErr = errors.Join(parseErr, fmt.Errorf("%s: %w", peek.ID, err))
			continue
		}
		result = append(result, issue)
	}
	if parseErr != nil {
		skipped := len(raw) - len(result)
		beadNoun := "beads"
		if skipped == 1 {
			beadNoun = "bead"
		}
		return result, fmt.Errorf("skipped %d corrupt %s: %w", skipped, beadNoun, parseErr)
	}
	return result, nil
}

func bdListIssueRows(data []byte) ([]json.RawMessage, error) {
	var raw []json.RawMessage
	arrayErr := json.Unmarshal(data, &raw)
	if arrayErr == nil {
		return raw, nil
	}

	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, arrayErr
	}
	rawIssues, ok := envelope["issues"]
	if !ok {
		return nil, fmt.Errorf("JSON object missing issues field")
	}
	if err := json.Unmarshal(rawIssues, &raw); err != nil {
		return nil, fmt.Errorf("issues field: %w", err)
	}
	return raw, nil
}

// toBead converts a bdIssue to a Gas City Bead. CreatedAt is truncated to
// second precision because dolt stores timestamps at second granularity —
// bd create may return sub-second precision that bd show then truncates.
func (b *bdIssue) toBead() Bead {
	from := b.From
	if from == "" && b.Metadata != nil {
		from = b.Metadata["from"]
	}
	deps := b.normalizedDependencies()
	parentID := b.ParentID
	if parentID == "" {
		for _, dep := range deps {
			if dep.IssueID == b.ID && dep.Type == "parent-child" {
				parentID = dep.DependsOnID
				break
			}
		}
	}
	status, indefinitelyDeferred := normalizedBdReadState(b.Status)
	return Bead{
		ID:                   b.ID,
		Title:                b.Title,
		Status:               status,
		Type:                 b.IssueType,
		Priority:             cloneIntPtr(b.Priority),
		CreatedAt:            b.CreatedAt.Truncate(time.Second),
		UpdatedAt:            b.UpdatedAt.Truncate(time.Second),
		Assignee:             b.Assignee,
		From:                 from,
		ParentID:             parentID,
		Ref:                  b.Ref,
		Needs:                b.Needs,
		Description:          b.Description,
		Labels:               b.Labels,
		Metadata:             b.Metadata,
		Dependencies:         deps,
		Ephemeral:            b.Ephemeral,
		NoHistory:            b.NoHistory,
		DeferUntil:           cloneTimePtr(b.DeferUntil),
		IsBlocked:            b.IsBlocked.ptr(),
		CloseReason:          bdCloseReason(status, b.CloseReason),
		IndefinitelyDeferred: indefinitelyDeferred,
		SourceStatus:         b.Status,
		Revision:             int64(b.Revision),
	}
}

// bdCloseReason reads bd's close_reason for a bead in its normalized status. bd
// clears the column on reopen, but a row that is not closed has no close
// reason whatever the column still holds.
func bdCloseReason(status, reason string) string {
	if status != "closed" {
		return ""
	}
	return reason
}

func (b *bdIssue) normalizedDependencies() []Dep {
	if len(b.Dependencies) == 0 {
		return nil
	}
	deps := make([]Dep, 0, len(b.Dependencies))
	for _, raw := range b.Dependencies {
		issueID := strings.TrimSpace(raw.IssueID)
		if issueID == "" && raw.ID != "" {
			issueID = b.ID
		}
		dependsOnID := strings.TrimSpace(raw.DependsOnID)
		if dependsOnID == "" {
			dependsOnID = strings.TrimSpace(raw.ID)
		}
		depType := strings.TrimSpace(raw.Type)
		if depType == "" {
			depType = strings.TrimSpace(raw.DependencyType)
		}
		if issueID == "" || dependsOnID == "" {
			continue
		}
		if depType == "" {
			depType = "blocks"
		}
		deps = append(deps, Dep{
			IssueID:     issueID,
			DependsOnID: dependsOnID,
			Type:        depType,
		})
	}
	return deps
}

// isBdNotFound returns true if the error from bd CLI indicates a "not found" condition.
// bd uses several phrasings: "no issue found", "issue not found", "not found" on
// stderr, and the plural "no issues found matching the provided IDs" in its
// stdout --json error envelope. The plural form matters because
// classifyBDExecResult falls back to the stdout envelope when stderr is empty,
// which bd's --json error path increasingly is (see classifyBDExecResult); the
// contract corpus pins this exact phrasing.
//
// A request that never got an answer about the bead is not a miss, whatever
// its text says: a credential helper that is not installed fails with the
// shell's "...: not found", an expired helper session with "session not
// found", and a refused key with "api key not found". Those failures, and
// every request-level refusal (isBdRequestRefusal), are excluded before the
// substring match.
func isBdNotFound(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if isBdRequestRefusal(err) {
		return false
	}
	return strings.Contains(msg, "not found") ||
		strings.Contains(msg, "no issue found") ||
		strings.Contains(msg, "no issues found")
}

// bdRequestNeverAnsweredMarkers are the phrasings, lowercased, of a bd HTTP
// request that never reached the store or never got its answer: the
// credential command failing (bd's own HTTP token command or the Dolt
// credential command), bd failing to authorize the request or to refresh its
// credential after a 401, and bd failing to reach the server at all. bd's wire
// client names the server "bd serve" or, for a BDP service, "BDP service".
var bdRequestNeverAnsweredMarkers = []string{
	"credential command failed",
	"refreshing the credential for bd serve at",
	"refreshing the credential for the bdp service at",
	"authorizing the request to bd serve at",
	"cannot reach bd serve at",
	"cannot reach bdp service at",
}

// bdRequestNeverAnswered reports whether msg, already lowercased, is a bd
// request that never got an answer from the store (see
// bdRequestNeverAnsweredMarkers). Such a failure says nothing about the bead,
// so it is never a miss, and it is a request-level failure the same request
// split per id would earn again.
func bdRequestNeverAnswered(msg string) bool {
	for _, m := range bdRequestNeverAnsweredMarkers {
		if strings.Contains(msg, m) {
			return true
		}
	}
	return false
}

// isBdNoIssueMatch reports whether err is bd's own "no issue(s) found"
// answer, the narrow subset of isBdBeadNotFound that proves a lookup matched
// nothing rather than failed. A transport failure never qualifies, even when
// its text carries that wording: bd may not have answered at all, which is
// the same rule classifyConditionalWriteResult applies to writes.
func isBdNoIssueMatch(err error) bool {
	if !isBdBeadNotFound(err) || isBdAmbiguousWriteError(err) {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no issue found") || strings.Contains(msg, "no issues found")
}

// bdInfraNotFoundMarkers are "not found" phrasings that describe the bd
// binary, the Dolt server, or the workspace — not a missing bead. They
// appear when bd cannot run or its database is mid-restart, which says
// nothing about whether a given bead exists.
var bdInfraNotFoundMarkers = []string{
	"executable file not found",
	"command not found",
	"exec: \"bd\"",
	"exec: bd",
	"database not found",
	"database path not found",
	"table not found",
	"column not found",
	"workspace not found",
	"branch not found",
	"page not found",
	"no such file or directory",
}

// isBdBeadNotFound reports whether err is bd saying the requested bead does
// not exist, as opposed to isBdNotFound's loose "not found anywhere in the
// text" match, which also fires on infrastructure failures (a missing bd
// binary, a Dolt "database not found" during a server restart). Get uses it
// so only a bead-level miss becomes ErrNotFound.
func isBdBeadNotFound(err error) bool {
	if !isBdNotFound(err) {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range bdInfraNotFoundMarkers {
		if strings.Contains(msg, marker) {
			return false
		}
	}
	return true
}

// bdRequestRefusalMarkers are the phrasings of a store refusing the request
// itself rather than answering about the ids in it: bd serve's credential and
// rate-limit answers (wire.ProblemError renders "<op>: bd serve at <url>
// answered <status> <code>: <detail>"), the rate-limit codes in their
// envelopes, and a command canceled or out of time before it got its answer.
var bdRequestRefusalMarkers = []string{
	"answered 401",
	"answered 403",
	"answered 407",
	"answered 429",
	"rate_limited",
	"too many requests",
	"context canceled",
	"context deadline exceeded",
}

// bdServerErrorStatus matches a 5xx answer in wire.ProblemError's rendering
// ("... answered 503 DB_UNAVAILABLE ...").
var bdServerErrorStatus = regexp.MustCompile(`\banswered 5[0-9][0-9]\b`)

// isBdRequestRefusal reports whether err is a failure of the request itself
// rather than an answer about the ids in it. It is the set at which bd's
// multi-id `bd dep list` stops instead of skipping to the next id: bd serve
// refusing the request (a 401, 403, 407 or 429) or failing it (any 5xx), the
// request never reaching the store or never getting its answer
// (bdRequestNeverAnswered: an unreachable server, a failed credential
// command), and a canceled or expired command. The same request split into
// one bd process per id goes to the same store with the same credential and
// fails the same way each time, so a caller with a per-id fallback must not
// take it on this error.
func isBdRequestRefusal(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range bdRequestRefusalMarkers {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return bdServerErrorStatus.MatchString(msg) || bdRequestNeverAnswered(msg)
}

// IsBdRequestFailure reports whether err, from a read of a bd-served store,
// is a failure of the request itself rather than an answer about the ids in
// it (isBdRequestRefusal): bd serve refusing the request (a 401, 403, 407 or
// 429) or failing it (any 5xx), the request never reaching the store or
// never getting its answer (an unreachable server, a failed credential
// command), or a canceled or expired command. Such a failure proves nothing
// about whether the store holds a bead, so a caller that acts on absence must
// not take it for one.
func IsBdRequestFailure(err error) bool {
	return isBdRequestRefusal(err)
}

// isBdOperationUnsupported reports whether err is bd telling us a backend
// does not implement the attempted operation at all (e.g. the Postgres
// backend's "IssueRelations" gap behind `bd dep list`, ga-7i7ts) as opposed
// to a transient or data-shaped failure. Callers with a same-information
// fallback, or for whom "no answer" safely means "no evidence", should
// degrade instead of failing outright.
func isBdOperationUnsupported(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "not supported")
}

// isBdNotFoundEnvelope reports whether bd's --json stdout is its not-found
// error envelope ({"error": "no issues found matching the provided IDs"}).
// bd show prints that one constant sentence whenever no requested ID
// resolved, whatever the per-ID cause: a missing bead, but equally a rejected
// token, an unreachable bd serve, or a lookup that failed against Dolt. It
// proves only that bd show resolved nothing, never that the bead is absent.
// Against a remote bd serve (BEADS_SERVER_URL) it is still the only sign of a
// miss, because stderr carries just an unrelated "not served over HTTP" line,
// so Get takes it as a trigger to confirm absence (bdShowMissError).
func isBdNotFoundEnvelope(out []byte) bool {
	detail := bdStdoutErrorDetail(out)
	return detail != "" && isBdBeadNotFound(errors.New(detail))
}

// ErrNotBeadID marks a BdStore answer for a string it never addresses as a
// bead id (IsBdIDSelector), such as a rig-qualified session name, given
// without running bd. It always comes wrapped with ErrNotFound: a read of
// such a string answers not found, as bd 1.4 did for a name, and a write
// refused with it wrote nothing.
var ErrNotBeadID = errors.New("not a bead id")

// IsBdIDSelector reports whether BdStore addresses id as a bead id. bd and gc
// never mint an id holding '/' or '@', or one starting with '-': bd mints
// <prefix>-<hash> ids, with ".N" for a child ("bd-a3f8e9", "bd-a3f8e9.1"),
// from a [a-z][a-z0-9-]* prefix and a base36 hash. bd does accept such an id
// given explicitly (`bd create --id tst-a/b`), but BdStore never addresses
// one as a bead id, because bd does not read it back as one:
//
//   - From bd 1.5, bd show reads a selector holding '/' as a path rather
//     than a bead id, so it never resolves one as a bd ID and refuses it
//     where the path does not resolve. It reads one holding '@' ("ID@REV")
//     as a revision pin and refuses a pinned read of a bd ID. bd 1.4
//     answered "not found" for a name of either shape.
//   - A dash-led id not preceded by "--" reaches bd as a flag, not as an
//     id. BdStore puts "--" before its ids (withBdIDs), but an id it
//     answered for would travel on to argv it does not build.
//
// The strings gc does ask about in these shapes are names: rig-qualified
// session names and aliases ("rig/agent.name"). So such a string never
// reaches bd as a positional id: a read answers it ErrNotFound, and a write
// refuses it with ErrNotBeadID, which also wraps ErrNotFound, so a caller
// that handled bd 1.4's not-found answer to the write handles the refusal the
// same way. The check is deliberately not a positive ID grammar, which would
// have to track every id shape bd accepts (child ids, hyphenated prefixes).
func IsBdIDSelector(id string) bool {
	if strings.HasPrefix(id, "-") {
		return false
	}
	return isBdIDOperand(id)
}

// isBdIDOperand reports whether bd reads id as a bd ID when it follows "--":
// there a leading '-' is literal, but bd 1.5 still reads a selector holding
// '/' as a path rather than a bead id, and one holding '@' as a revision pin
// (IsBdIDSelector).
func isBdIDOperand(id string) bool {
	if strings.Contains(id, "/") {
		return false
	}
	if strings.Contains(id, "@") {
		return false
	}
	return true
}

// errNotBeadID is the ErrNotBeadID error for id under op.
func errNotBeadID(op, id string) error {
	return fmt.Errorf("%s: %q is %w: %w", op, id, ErrNotBeadID, ErrNotFound)
}

// refuseNonBdIDs returns an ErrNotBeadID error naming the first of ids that
// BdStore never addresses as a bead id (IsBdIDSelector), or nil. Every BdStore
// write that hands bd one id positionally calls it before running bd.
func refuseNonBdIDs(op string, ids ...string) error {
	for _, id := range ids {
		if !IsBdIDSelector(id) {
			return errNotBeadID(op, id)
		}
	}
	return nil
}

// splitBdIDSelectors splits ids into the bead ids (IsBdIDSelector), in order,
// and an ErrNotBeadID error naming each other one (nil when there are none).
// A batch write runs bd for the bead ids and reports the rest as refused, so
// one such id cannot stall a batch drawn from the store.
func splitBdIDSelectors(op string, ids []string) ([]string, error) {
	kept := make([]string, 0, len(ids))
	var refused []error
	for _, id := range ids {
		if IsBdIDSelector(id) {
			kept = append(kept, id)
			continue
		}
		refused = append(refused, errNotBeadID(op, id))
	}
	return kept, errors.Join(refused...)
}

// withBdIDs appends ids to a bd argv after "--", so bd reads each as an
// operand, never a flag. Every flag must already be in args.
func withBdIDs(args []string, ids ...string) []string {
	out := append(slices.Clone(args), "--")
	return append(out, ids...)
}

// bdIDSelectors returns the ids that are bead ids (IsBdIDSelector), in order.
// A batch read runs bd for these only and answers the rest as absent, without
// asking bd about them.
func bdIDSelectors(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if IsBdIDSelector(id) {
			out = append(out, id)
		}
	}
	return out
}

// isExactIDQueryable reports whether id can travel verbatim as the quoted
// value of an exact `id="<id>"` bd query clause. bd's query lexer copies a
// quoted string through as is, so the clause carries the forms that reach bd
// besides plain bead IDs: child bead IDs ("ga-abc.1") and runtime session
// names ("rig--pack__agent"). Slash-qualified names ("rig/agent.name") never
// get this far: Get answers them ErrNotFound without running bd
// (IsBdIDSelector).
// The literal cannot carry a '"', which ends it, or a '\', which starts an
// escape. The lexer also reads one byte at a time, so a non-ASCII byte would
// come back re-encoded as a different ID. Such IDs are refused, along with
// control characters, which no ID contains, leaving absence unproven rather
// than confirmed for an ID bd was never asked about. quoteBdQueryValue
// escapes '"' and '\' for List's wisp filters; Get refuses them instead, so
// a confirmed absence never rests on bd's escape handling. A trailing '*'
// turns the clause into a prefix match, whose empty answer still proves the
// exact ID absent.
func isExactIDQueryable(id string) bool {
	if id == "" {
		return false
	}
	for i := 0; i < len(id); i++ {
		if c := id[i]; c < ' ' || c > '~' || c == '"' || c == '\\' {
			return false
		}
	}
	return true
}

// isBdClaimConflictMessage reports whether bd refused a claim because of the
// bead's own state: another actor holds it, or it is not claimable (closed,
// deferred or blocked since the caller read it). bd prints a status refusal
// as beads' ErrNotClaimable sentinel followed by the status, on both its
// direct and proxied-server update paths. From bd 1.5 a claim of an issue
// with a live local blocker is refused too, as ErrClaimBlocked's text
// ("cannot claim blocked issue: <id> is blocked by [<blockers>]");
// bdClaimBlockedRefusalText spells that text out. The beads 1.4.x library
// had no such sentinel; the beads 1.5 library gc links now exports it as
// issueops.ErrClaimBlocked, with the same text. Every one of these refusals
// wrote nothing.
func isBdClaimConflictMessage(msg string) bool {
	msg = strings.ToLower(msg)
	return strings.Contains(msg, "already assigned") ||
		strings.Contains(msg, "already claimed") ||
		strings.Contains(msg, "claimed by") ||
		strings.Contains(msg, "claim conflict") ||
		strings.Contains(msg, strings.ToLower(issueops.ErrNotClaimable.Error())) ||
		strings.Contains(msg, bdClaimBlockedRefusalText)
}

// bdClaimBlockedRefusalText is bd 1.5's ErrClaimBlocked text, lowercased: the
// lifecycle's refusal to claim an issue that still has a live local blocker
// (beads issueops/errors.go). bd 1.4 never prints it.
const bdClaimBlockedRefusalText = "cannot claim blocked issue"

// IsBdClaimConflictText reports whether text is bd's refusal of a claim
// because of the bead's own state (isBdClaimConflictMessage). It is exported
// for the `gc bd update --claim` passthrough, which reads bd's output rather
// than going through BdStore.Claim.
func IsBdClaimConflictText(text string) bool {
	return isBdClaimConflictMessage(text)
}

// mapBdStatus maps bd's statuses to Gas City's 3. bd uses: open,
// in_progress, blocked, review, testing, closed. Gas City uses:
// open, in_progress, closed.
func mapBdStatus(s string) string {
	switch s {
	case "closed":
		return "closed"
	case "in_progress":
		return "in_progress"
	default:
		return "open"
	}
}

// normalizedBdReadState preserves bd's status-based deferral after richer bd
// statuses collapse to Gas City's three-state model. bd's deferred status is a
// deferral in its own right, dated or not: defer_until only says when bd's own
// sweep may lift the deferral, and gc honors the lift once the store records
// it. bd's ready query filters on the raw status, so a row the store still
// records deferred is never served, whatever its date (#6207).
func normalizedBdReadState(status string) (string, bool) {
	return mapBdStatus(status), status == "deferred"
}

type optionalBool struct {
	set   bool
	value bool
}

func (b *optionalBool) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		*b = optionalBool{}
		return nil
	}
	var boolValue bool
	if err := json.Unmarshal(data, &boolValue); err == nil {
		b.set = true
		b.value = boolValue
		return nil
	}
	var intValue int
	if err := json.Unmarshal(data, &intValue); err == nil {
		b.set = true
		b.value = intValue != 0
		return nil
	}
	var stringValue string
	if err := json.Unmarshal(data, &stringValue); err == nil {
		switch strings.ToLower(strings.TrimSpace(stringValue)) {
		case "1", "t", "true", "y", "yes":
			b.set = true
			b.value = true
			return nil
		case "0", "f", "false", "n", "no":
			b.set = true
			b.value = false
			return nil
		}
	}
	return fmt.Errorf("invalid bool value %q", string(data))
}

func (b optionalBool) ptr() *bool {
	if !b.set {
		return nil
	}
	return cloneBoolPtr(&b.value)
}

// Create persists a new bead via bd create.
func (s *BdStore) Create(b Bead) (Bead, error) {
	noteSessionCreate(b)
	return s.CreateWithStorage(b, StorageDefault)
}

// CreateWithStorage persists a new bead via bd create using a storage tier
// selected by policy middleware.
func (s *BdStore) CreateWithStorage(b Bead, storage StorageClass) (Bead, error) {
	if err := bdSplitSafeLabels(b.Labels); err != nil {
		return Bead{}, fmt.Errorf("bd create: %w", err)
	}
	effectiveEphemeral, effectiveNoHistory, err := effectiveStorageFlags(b, storage)
	if err != nil {
		return Bead{}, fmt.Errorf("bd create: %w", err)
	}
	if effectiveEphemeral && effectiveNoHistory {
		return Bead{}, fmt.Errorf("bd create: ephemeral and no-history storage are mutually exclusive")
	}
	typ := b.Type
	if typ == "" {
		typ = "task"
	}
	// The title travels as --title=<title>, never positionally: bd reads a
	// positional title that starts with '-' as a flag (a bare "-C" would also
	// take the next argument as its value). Every supported bd takes --title.
	args := []string{"create", "--json", "--title=" + b.Title, "-t", typ}
	hasStableID := false
	if id := strings.TrimSpace(b.ID); id != "" {
		args = append(args, "--id", id)
		hasStableID = true
	}
	if b.Priority != nil {
		args = append(args, "--priority", strconv.Itoa(*b.Priority))
	}
	if b.Description != "" {
		args = append(args, "--description", b.Description)
	}
	if b.Assignee != "" {
		args = append(args, "--assignee", b.Assignee)
	}
	if len(b.Needs) > 0 {
		args = append(args, "--deps", strings.Join(b.Needs, ","))
	}
	if len(b.Labels) > 0 {
		args = append(args, "--labels", strings.Join(b.Labels, ","))
	}
	if b.ParentID != "" {
		args = append(args, "--parent", b.ParentID)
	}
	if effectiveEphemeral {
		args = append(args, "--ephemeral")
	}
	if effectiveNoHistory {
		args = append(args, "--no-history")
	}
	if b.DeferUntil != nil {
		args = append(args, "--defer", b.DeferUntil.Format(time.RFC3339))
	}
	metadata := maps.Clone(b.Metadata)
	if b.From != "" {
		if metadata == nil {
			metadata = make(map[string]string, 1)
		}
		if metadata["from"] == "" {
			metadata["from"] = b.From
		}
	}
	if len(metadata) > 0 {
		metaJSON, err := json.Marshal(metadata)
		if err != nil {
			return Bead{}, fmt.Errorf("bd create: marshaling metadata: %w", err)
		}
		args = append(args, "--metadata", string(metaJSON))
	}
	out, err := s.runBDTransientCreateOutput(hasStableID, args...)
	if err != nil {
		return Bead{}, fmt.Errorf("bd create: %w", err)
	}
	var issue bdIssue
	if err := json.Unmarshal(extractJSON(out), &issue); err != nil {
		return Bead{}, fmt.Errorf("bd create: parsing JSON: %w", err)
	}
	created := issue.toBead()
	if created.Assignee == "" {
		created.Assignee = b.Assignee
	}
	if created.From == "" {
		created.From = b.From
	}
	if created.Priority == nil && b.Priority != nil {
		created.Priority = cloneIntPtr(b.Priority)
	}
	if len(metadata) > 0 {
		if created.Metadata == nil {
			created.Metadata = maps.Clone(metadata)
		}
	}
	if effectiveEphemeral {
		created.Ephemeral = true
	}
	if effectiveNoHistory {
		created.NoHistory = true
	}
	return created, nil
}

func effectiveStorageFlags(b Bead, storage StorageClass) (ephemeral bool, noHistory bool, err error) {
	switch storage {
	case StorageDefault:
		return b.Ephemeral, b.NoHistory, nil
	case StorageHistory:
		return false, false, nil
	case StorageNoHistory:
		return false, true, nil
	case StorageEphemeral:
		return true, false, nil
	default:
		return false, false, fmt.Errorf("unknown storage class %q", storage)
	}
}

// readsBySubprocess reports that Get forks bd, so a CachingStore bounds the
// event check it runs on the event watcher's goroutine (checkEvent).
func (s *BdStore) readsBySubprocess() bool { return true }

// Get retrieves a bead by ID via bd show.
//
// A string BdStore never addresses as a bead id (IsBdIDSelector), such as a
// rig-qualified session name, is answered ErrNotFound without running bd.
// Session resolution asks Get about such names before it falls back to name
// and alias lookup, and it falls back only on ErrNotFound; bd 1.5's show would
// refuse the name as a path or a revision pin instead.
func (s *BdStore) Get(id string) (Bead, error) {
	if !IsBdIDSelector(id) {
		return Bead{}, fmt.Errorf("getting bead %q: %w: %w", id, ErrNotBeadID, ErrNotFound)
	}
	// Read via the transient-retry wrapper so a Get that races a managed-Dolt
	// restart (SIGKILL + port rebind) recovers instead of surfacing a one-shot
	// "invalid connection"/"i/o timeout" transport error. The runner performs a
	// single recover-and-retry per call; the wrapper's outer attempts give the
	// rebind enough total time to complete under CI load, matching every other
	// BdStore read/write path (ga-gellq1).
	out, err := s.runBDTransientRead(withBdIDs([]string{"show", "--json"}, id)...)
	if err != nil {
		// Only a bead-level miss may become ErrNotFound. Callers treat
		// ErrNotFound as "confirmed absent" (the process-table orphan sweep
		// SIGTERMs a live runtime on it), so an infrastructure failure whose
		// text happens to say "not found" must surface as itself. bd's
		// not-found envelope only admits the failure to the checks below;
		// bdShowMissError must still confirm it before it is ErrNotFound.
		if !isBdBeadNotFound(err) && !isBdNotFoundEnvelope(out) {
			return Bead{}, fmt.Errorf("getting bead %q: %w", id, err)
		}
		// bd show only queries the issues table; ephemeral beads live in the
		// wisps table and are invisible to it. Fall back to bd query with
		// ephemeral=true and id=<id> so Get succeeds for wisp-tier beads
		// (e.g. auto-handoff mail created by gc handoff --auto). Only IDs
		// that look like bead IDs are eligible: callers also pass through
		// non-bead names (e.g. runtime session names), which must not leak
		// into a supplemental wisp query. Slash-qualified names were already
		// answered above, without running bd.
		if isWispQueryableID(id) {
			wisps, queryErr := s.getEphemeralByID(id)
			for _, b := range wisps {
				if b.ID == id {
					return b, nil
				}
			}
			if queryErr != nil {
				// The issues tier missed but the wisp tier could not be read,
				// so absence is unproven; callers treat ErrNotFound as a
				// definitive answer.
				return Bead{}, fmt.Errorf("getting bead %q: querying wisp tier: %w", id, queryErr)
			}
		}
		return Bead{}, s.bdShowMissError(id, err)
	}
	var issues []bdIssue
	if err := json.Unmarshal(extractJSON(out), &issues); err != nil {
		return Bead{}, fmt.Errorf("bd show: parsing JSON: %w", err)
	}
	if len(issues) == 0 {
		return Bead{}, fmt.Errorf("getting bead %q: %w", id, ErrNotFound)
	}
	bead := issues[0].toBead()
	// Guard against bd's fuzzy/substring ID resolution silently returning a
	// different bead than requested (gascity#gcy-g4o). bd may resolve a short
	// ID like "gcy-dv7" to an unrelated bead whose ID contains "dv7" as a
	// substring (e.g. "gcy-wisp-dv78"). Since gc always passes full bead IDs,
	// a mismatch means the requested bead does not exist in this store.
	if bead.ID != id {
		// bd resolved a DIFFERENT bead (substring collision): the requested ID
		// does not exist in this store but bd silently matched another one.
		// Return ErrIDCollision so mutation guards can distinguish this from a
		// plain absent bead. ErrIDCollision wraps ErrNotFound so existing
		// errors.Is(err, ErrNotFound) callers remain unaffected.
		return Bead{}, fmt.Errorf("getting bead %q (resolved to %q): %w", id, bead.ID, ErrIDCollision)
	}
	return bead, nil
}

// bdShowMissError is Get's verdict on a bd show failure that read as a miss
// and that the wisp fallback could not answer. A miss on stderr names the
// requested bead, so it is ErrNotFound as is. bd's not-found envelope alone
// cannot tell a missing bead from a failed lookup (isBdNotFoundEnvelope), so
// absence must be confirmed by an exact-ID bd query that succeeds with no
// rows. That query is unqualified and may match wisps too, which is why it
// runs only after the wisp fallback has had its chance at the bead. Any other
// outcome (an ID the
// query cannot carry, a query error, a row, unparseable output) leaves
// absence unproven and returns the bd show error.
func (s *BdStore) bdShowMissError(id string, showErr error) error {
	if isBdBeadNotFound(showErr) {
		return fmt.Errorf("getting bead %q: %w", id, ErrNotFound)
	}
	unproven := fmt.Errorf("getting bead %q: %w", id, showErr)
	if !isExactIDQueryable(id) {
		return unproven
	}
	// isExactIDQueryable admits only printable ASCII without '"' or '\',
	// which strconv.Quote leaves unescaped, so this is exactly id="<id>".
	out, err := s.runBDTransientRead("query", "--json", "id="+strconv.Quote(id), "--all", "--limit", "1")
	if err != nil {
		return fmt.Errorf("%w (confirming absence: bd query: %w)", unproven, err)
	}
	rows, err := bdListIssueRows(extractJSON(out))
	if err != nil {
		return fmt.Errorf("%w (confirming absence: parsing bd query: %w)", unproven, err)
	}
	if len(rows) > 0 {
		return unproven
	}
	return fmt.Errorf("getting bead %q: %w (bd show: %w)", id, ErrNotFound, showErr)
}

// ErrBdSplitMetadataKey refuses a metadata key containing "=": bd's
// --set-metadata splits key=value on the first "=", so "wait_hold=true"
// would write key wait_hold, and any "a=b" would overwrite key a.
var ErrBdSplitMetadataKey = errors.New(`bd metadata key contains "="`)

// bdSplitSafeKeys refuses, before any bd call, a metadata key bd would
// split (ErrBdSplitMetadataKey). bd create takes metadata as JSON, which
// does not split.
func bdSplitSafeKeys(meta map[string]string) error {
	for k := range meta {
		if strings.Contains(k, "=") {
			return fmt.Errorf("%w: %q", ErrBdSplitMetadataKey, k)
		}
	}
	return nil
}

// ErrBdSplitLabel refuses a label that fails beadmeta.ValidLabel: bd reads
// --add-label, --remove-label and create's --labels as CSV records, so
// "note,gc:session" would add gc:session, and '"gc:session"' or
// "gc:session\n" would match it.
var ErrBdSplitLabel = errors.New("bd label does not read back as itself from one CSV record")

// bdSplitSafeLabels refuses, before any bd call, a label bd would split,
// unquote or trim (ErrBdSplitLabel).
func bdSplitSafeLabels(lists ...[]string) error {
	for _, labels := range lists {
		for _, l := range labels {
			if !beadmeta.ValidLabel(l) {
				return fmt.Errorf("%w: %q", ErrBdSplitLabel, l)
			}
		}
	}
	return nil
}

// bdSplitSafeUpdate is bdSplitSafeKeys and bdSplitSafeLabels for opts.
func bdSplitSafeUpdate(opts UpdateOpts) error {
	unset := make(map[string]string, len(opts.UnsetMetadata))
	for _, key := range opts.UnsetMetadata {
		unset[key] = ""
	}
	return errors.Join(bdSplitSafeKeys(opts.Metadata), bdSplitSafeKeys(unset), bdSplitSafeLabels(opts.Labels, opts.RemoveLabels))
}

// bdUnsetMetadataArgs renders opts.UnsetMetadata as bd's repeatable
// `--unset-metadata <key>` flags. bd applies them after every
// --set-metadata, which is UpdateOpts.UnsetMetadata's contract too.
func bdUnsetMetadataArgs(keys []string) []string {
	args := make([]string, 0, 2*len(keys))
	for _, key := range keys {
		args = append(args, "--unset-metadata", key)
	}
	return args
}

// bdUpdateArgs builds the `bd update` argv for opts: the field flags, then
// extra (guard flags such as --if-revision), then "--" and id (withBdIDs).
// ok is false when opts sets no field (the empty-update no-op that bd itself
// rejects). It is shared by the unconditional Update, the fenced and guarded
// variants and UpdateReporting, so a new UpdateOpts field is wired into every
// path from one place.
// Its callers refuse a split metadata key first (bdSplitSafeKeys).
func bdUpdateArgs(id string, opts UpdateOpts, extra ...string) (args []string, ok bool) {
	fields := bdUpdateFlags(opts)
	if len(fields) == 0 {
		return nil, false
	}
	args = append([]string{"update", "--json"}, fields...)
	args = append(args, extra...)
	return withBdIDs(args, id), true
}

// bdUpdateFlags fans each field opts sets to its `bd update` flag.
func bdUpdateFlags(opts UpdateOpts) []string {
	var args []string
	if opts.Title != nil {
		args = append(args, "--title", *opts.Title)
	}
	if opts.Status != nil {
		args = append(args, "--status", *opts.Status)
	}
	if opts.Type != nil {
		args = append(args, "--type", *opts.Type)
	}
	if opts.Priority != nil {
		args = append(args, "--priority", strconv.Itoa(*opts.Priority))
	}
	if opts.Description != nil {
		args = append(args, "--description", *opts.Description)
	}
	if opts.ParentID != nil {
		args = append(args, "--parent", *opts.ParentID)
	}
	if opts.Assignee != nil {
		args = append(args, "--assignee", *opts.Assignee)
	}
	if len(opts.Metadata) > 0 {
		keys := make([]string, 0, len(opts.Metadata))
		for k := range opts.Metadata {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			args = append(args, "--set-metadata", k+"="+opts.Metadata[k])
		}
	}
	args = append(args, bdUnsetMetadataArgs(opts.UnsetMetadata)...)
	for _, l := range opts.Labels {
		args = append(args, "--add-label", l)
	}
	for _, l := range opts.RemoveLabels {
		args = append(args, "--remove-label", l)
	}
	return args
}

// Update modifies fields of an existing bead via bd update.
func (s *BdStore) Update(id string, opts UpdateOpts) error {
	if err := refuseNonBdIDs("updating bead", id); err != nil {
		return err
	}
	noteSessionKeysByID(s.Get, id, opts.Metadata)
	if err := bdSplitSafeUpdate(opts); err != nil {
		return err
	}
	args, ok := bdUpdateArgs(id, opts)
	// No fields to update — no-op (bd errors on empty update).
	if !ok {
		return nil
	}
	// Internal store callers supply canonical full IDs; the exact-ID collision
	// guard lives at the CLI/API entry points (cmd_bd.go, huma_handlers_beads.go)
	// where user-typed short IDs originate (gcy-g4o).
	err := s.runBDTransientWrite(args...)
	if err != nil {
		if isBdNotFound(err) {
			return fmt.Errorf("updating bead %q: %w", id, ErrNotFound)
		}
		return fmt.Errorf("updating bead %q: %w", id, err)
	}
	return nil
}

// ReleaseIfCurrent clears an in-progress assignment only when the bead still
// has the expected assignee.
//
// It runs bd's native conditional-release verb, which evaluates both
// preconditions server-side and reports a failed one as exit 13 having written
// nothing (bdstore_conditional_release.go). A bd predating the flags
// (beads#5008, first shipped in a tested release as bd 1.3.0, the supported
// floor) gets an error wrapping ErrConditionalReleaseUnsupported. Callers treat
// ErrConditionalReleaseUnsupported as "take a conditional recheck fallback"
// (see cmd/gc releasePoolAssignmentIfCurrent), which is why the verb path never
// returns it for a precondition miss.
//
// id must be a canonical full bead ID, the same requirement Update documents.
// bd's resolver prefix/substring-matches an id with no exact hit, and the
// preconditions are then evaluated against whatever it resolved, so the verb
// path verifies the id names exactly one existing bead before it mutates
// anything and returns an error wrapping ErrIDCollision when bd resolved a
// different one (gcy-g4o).
//
// On a city that relocated a coordination class off this ledger, an id in that
// class is refused outright before bd runs (bdsql_relocation.go); a city that
// relocated nothing cannot reach that branch.
func (s *BdStore) ReleaseIfCurrent(id, expectedAssignee string) (bool, error) {
	if err := refuseNonBdIDs("bd release-if-current", id); err != nil {
		return false, err
	}
	// A bead this ledger does not hold would reach a false "not held" verdict:
	// the verb resolves nothing and reports exactly that, and every caller reads
	// it as "someone else holds it" and backs off. Worse, bd's resolver
	// prefix-matches an id with no exact hit, so a blind ledger can answer with a
	// DIFFERENT bead's row instead of nothing at all. Refuse before bd runs.
	if err := s.guardRelocatedClassIDs("release-if-current "+id, id); err != nil {
		return false, err
	}
	if s.conditionalReleaseUnsupported() {
		return false, errBdLacksConditionalRelease()
	}
	released, handled, err := s.releaseIfCurrentViaBdVerb(id, expectedAssignee)
	if !handled {
		s.latchConditionalReleaseUnsupported()
		return false, errBdLacksConditionalRelease()
	}
	if err != nil {
		return false, fmt.Errorf("bd release-if-current: %w", err)
	}
	return released, nil
}

func isBdSQLUnsupportedInEmbeddedMode(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "bd sql") &&
		strings.Contains(msg, "not yet supported") &&
		strings.Contains(msg, "embedded mode")
}

// Claim atomically claims an open bead through bd update --claim.
//
// It returns ok=false with a nil error when bd refuses the claim because of
// the bead's own state: another actor holds it, its status is not claimable,
// or (from bd 1.5) it still has a live local blocker. That is the conflict
// verdict SQLiteStore.Claim and NativeDoltStore.Claim return for the first two;
// neither refuses a blocked claim (they claim it), a difference that comes
// from bd's own policy. The caller controls the claim actor through the
// store's CommandRunner environment, typically BEADS_ACTOR.
func (s *BdStore) Claim(id string) (Bead, bool, error) {
	if err := refuseNonBdIDs("claiming bead", id); err != nil {
		return Bead{}, false, err
	}
	out, err := s.runBDTransientWriteOutput(withBdIDs([]string{"update", "--claim", "--json"}, id)...)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if isBdClaimConflictMessage(msg) || isBdClaimConflictMessage(err.Error()) {
			return Bead{}, false, nil
		}
		if isBdNotFound(err) {
			return Bead{}, false, fmt.Errorf("claiming bead %q: %w", id, ErrNotFound)
		}
		if msg != "" {
			return Bead{}, false, fmt.Errorf("claiming bead %q: %w: %s", id, err, msg)
		}
		return Bead{}, false, fmt.Errorf("claiming bead %q: %w", id, err)
	}
	claimed, err := parseBDMutationBead("bd claim", out)
	if err != nil {
		return Bead{}, false, fmt.Errorf("claiming bead %q: %w", id, err)
	}
	return claimed, true, nil
}

// ReclaimStale attempts a scoped stale-lease reclaim for exactly the given
// bead ID via `bd reclaim --id <id> --json`. It reports whether a reclaim
// happened and, if so, the previous owner. Staleness itself is decided
// entirely by bd's own lease-TTL machinery -- this method makes no judgment
// call of its own (ga-7rj87d NFR3), so it deliberately never passes
// --older-than and relies on bd's own default grace window.
func (s *BdStore) ReclaimStale(id string) (bool, string, error) {
	out, err := s.runBDTransientWriteOutput("reclaim", "--id", id, "--json")
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if isBdNotFound(err) {
			return false, "", fmt.Errorf("reclaiming bead %q: %w", id, ErrNotFound)
		}
		if msg != "" {
			return false, "", fmt.Errorf("reclaiming bead %q: %w: %s", id, err, msg)
		}
		return false, "", fmt.Errorf("reclaiming bead %q: %w", id, err)
	}
	var result struct {
		Reclaimed []struct {
			ID            string `json:"id"`
			PreviousOwner string `json:"previous_owner"`
		} `json:"reclaimed"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(extractJSON(out), &result); err != nil {
		return false, "", fmt.Errorf("reclaiming bead %q: parsing JSON: %w", id, err)
	}
	for _, r := range result.Reclaimed {
		if r.ID == id {
			return true, r.PreviousOwner, nil
		}
	}
	return false, "", nil
}

func parseBDMutationBead(op string, out []byte) (Bead, error) {
	issues, parseErr := parseIssuesTolerant(extractJSON(out))
	if parseErr == nil && len(issues) > 0 {
		return issues[0].toBead(), nil
	}
	var issue bdIssue
	if err := json.Unmarshal(extractJSON(out), &issue); err == nil && strings.TrimSpace(issue.ID) != "" {
		return issue.toBead(), nil
	}
	if parseErr != nil {
		return Bead{}, fmt.Errorf("%s: parsing JSON: %w", op, parseErr)
	}
	return Bead{}, fmt.Errorf("%s returned no bead", op)
}

// UpdateAll modifies the same fields on multiple beads via one bd update
// invocation. It is intended for controller hot paths that need the semantics
// of bd update, not bd close, across a batch of known bead IDs.
func (s *BdStore) UpdateAll(ids []string, opts UpdateOpts) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	if err := bdSplitSafeUpdate(opts); err != nil {
		return 0, err
	}
	fields := bdUpdateFlags(opts)
	if len(fields) == 0 {
		return 0, nil
	}
	// An id BdStore never addresses as a bead id is refused alone; the rest
	// are updated.
	kept, refused := splitBdIDSelectors("batch updating beads", ids)
	if len(kept) == 0 {
		return 0, refused
	}
	args := withBdIDs(append([]string{"update", "--json"}, fields...), kept...)
	if err := s.runBDTransientWrite(args...); err != nil {
		if isBdNotFound(err) {
			return 0, errors.Join(fmt.Errorf("batch updating beads %v: %w", kept, ErrNotFound), refused)
		}
		return 0, errors.Join(fmt.Errorf("batch updating beads %v: %w", kept, err), refused)
	}
	return len(kept), refused
}

// WaitForParentProjection blocks until bd's parent-child listing projection
// reflects a successful reparent from oldParentID to newParentID for id.
func (s *BdStore) WaitForParentProjection(ctx context.Context, id, oldParentID, newParentID string) error {
	return awaitParentProjection(ctx, parentProjectionReads{get: s.Get, matches: s.parentProjectionMatches}, id, oldParentID, newParentID)
}

func (s *BdStore) parentProjectionMatches(ctx context.Context, id, oldParentID, newParentID string, ephemeral bool) (bool, error) {
	tier := TierIssues
	if ephemeral {
		// An ephemeral child lives in the wisp tier, which bd list never returns.
		tier = TierBoth
	}
	if oldParentID != "" {
		oldChildren, err := s.List(ListQuery{ParentID: oldParentID, TierMode: tier, IncludeClosed: true})
		if err != nil {
			return false, fmt.Errorf("listing old parent %q children: %w", oldParentID, err)
		}
		if beadSliceContains(oldChildren, id) {
			return false, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("%w: %w", errParentProjectionCutShort, err)
	}
	if newParentID != "" {
		newChildren, err := s.List(ListQuery{ParentID: newParentID, TierMode: tier, IncludeClosed: true})
		if err != nil {
			return false, fmt.Errorf("listing new parent %q children: %w", newParentID, err)
		}
		if !beadSliceContains(newChildren, id) {
			return false, nil
		}
	}
	return true, nil
}

func beadSliceContains(items []Bead, id string) bool {
	for _, item := range items {
		if item.ID == id {
			return true
		}
	}
	return false
}

// SetMetadata sets a key-value metadata pair on a bead via bd update.
func (s *BdStore) SetMetadata(id, key, value string) error {
	if err := refuseNonBdIDs("setting metadata", id); err != nil {
		return err
	}
	if err := bdSplitSafeKeys(map[string]string{key: value}); err != nil {
		return err
	}
	noteSessionKeysByID(s.Get, id, map[string]string{key: value})
	err := s.runBDTransientWrite(withBdIDs([]string{
		"update", "--json",
		"--set-metadata", key + "=" + value,
	}, id)...)
	if err != nil {
		if isBdNotFound(err) {
			return fmt.Errorf("setting metadata on %q: %w", id, ErrNotFound)
		}
		return fmt.Errorf("setting metadata on %q: %w", id, err)
	}
	return nil
}

// SetMetadataBatch sets multiple key-value metadata pairs on a bead via
// sequential bd update calls. Note: not truly atomic for external stores,
// but each individual call is idempotent.
func (s *BdStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if err := refuseNonBdIDs("setting metadata", id); err != nil {
		return err
	}
	noteSessionKeysByID(s.Get, id, kvs)
	if len(kvs) == 0 {
		return nil
	}
	if err := bdSplitSafeKeys(kvs); err != nil {
		return err
	}
	args := []string{"update", "--json"}
	keys := make([]string, 0, len(kvs))
	for k := range kvs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--set-metadata", k+"="+kvs[k])
	}
	err := s.runBDTransientWrite(withBdIDs(args, id)...)
	if err != nil {
		if isBdNotFound(err) {
			return fmt.Errorf("setting metadata on %q: %w", id, ErrNotFound)
		}
		return fmt.Errorf("setting metadata on %q: %w", id, err)
	}
	return nil
}

// SetLocalString sets a clone-local string value for a bead. See
// Store.SetLocalString. Persisted to a sidecar JSON file under this store's
// .beads/ directory rather than routed through the bd subprocess: unlike
// SetMetadata, this never invokes bd and so never touches Dolt sync or bd's
// on_update hook. Does not validate that id refers to an existing bead — see
// the interface doc comment for why.
func (s *BdStore) SetLocalString(id, key, value string) error {
	if err := s.localStrings.Set(id, key, value); err != nil {
		return fmt.Errorf("setting local string on %q: %w", id, err)
	}
	return nil
}

// GetLocalString returns the clone-local string value for a bead. See
// Store.GetLocalString.
func (s *BdStore) GetLocalString(id, key string) (string, error) {
	value, err := s.localStrings.Get(id, key)
	if err != nil {
		return "", fmt.Errorf("getting local string on %q: %w", id, err)
	}
	return value, nil
}

// Tx executes fn against a staged BdStore transaction. BdStore reads each bead
// on first touch, applies callback writes to that snapshot, and reasserts the
// staged fields when fn returns; concurrent edits to the same bead fields made
// during the callback may be overwritten.
func (s *BdStore) Tx(_ string, fn func(Tx) error) error {
	if fn == nil {
		return errors.New("beads tx: nil callback")
	}
	if s.beforeTx != nil {
		s.beforeTx()
	}
	tx := newBdStoreTx(s)
	if err := fn(tx); err != nil {
		return err
	}
	return tx.apply()
}

type bdStoreTx struct {
	store *BdStore
	items map[string]*bdStoreTxItem
	order []string
}

type bdStoreTxItem struct {
	original Bead
	current  Bead
	touched  bdStoreTxTouched
	updated  bool
	closed   bool
}

type bdStoreTxTouched struct {
	title       bool
	status      bool
	beadType    bool
	priority    bool
	description bool
	parentID    bool
	assignee    bool
}

func newBdStoreTx(store *BdStore) *bdStoreTx {
	return &bdStoreTx{
		store: store,
		items: make(map[string]*bdStoreTxItem),
	}
}

func (tx *bdStoreTx) item(id string) (*bdStoreTxItem, error) {
	if item, ok := tx.items[id]; ok {
		return item, nil
	}
	// Every staged write is replayed as a bd update or close of id.
	if err := refuseNonBdIDs("bd store transaction", id); err != nil {
		return nil, err
	}
	bead, err := tx.store.Get(id)
	if err != nil {
		return nil, err
	}
	item := &bdStoreTxItem{
		original: snapshotBdStoreTxBead(bead),
		current:  bead,
	}
	tx.items[id] = item
	tx.order = append(tx.order, id)
	return item, nil
}

// Create persists a bead immediately. The bd CLI has no multi-statement
// transaction, so a create cannot be staged: subsequent staged writes in the
// same Tx may reference the new bead's ID, which only exists after creation.
// This matches the Store.Tx contract for stores without native transactions.
func (tx *bdStoreTx) Create(b Bead) (Bead, error) {
	return tx.store.Create(b)
}

func (tx *bdStoreTx) Update(id string, opts UpdateOpts) error {
	// A staged Tx re-emits the whole post-mutation metadata map as sets
	// (preservedUpdateOpts), which cannot express a removal.
	if err := refuseUnsetMetadata("bd store transaction update "+id, opts); err != nil {
		return err
	}
	if !hasUpdateOpts(opts) {
		return nil
	}
	item, err := tx.item(id)
	if err != nil {
		return err
	}
	item.current = applyUpdateOptsToBead(item.current, opts)
	item.touched.note(opts)
	item.updated = true
	return nil
}

func (tx *bdStoreTx) SetMetadataBatch(id string, kvs map[string]string) error {
	if len(kvs) == 0 {
		return nil
	}
	return tx.Update(id, UpdateOpts{Metadata: kvs})
}

func (tx *bdStoreTx) Close(id string) error {
	item, err := tx.item(id)
	if err != nil {
		return err
	}
	setBeadStatus(&item.current, "closed")
	item.closed = true
	return nil
}

func (tx *bdStoreTx) apply() error {
	for _, id := range tx.order {
		item := tx.items[id]
		if item.closed {
			if item.updated {
				opts := item.preservedUpdateOpts(false)
				if hasUpdateOpts(opts) {
					if err := tx.store.Update(id, opts); err != nil {
						return err
					}
					if err := tx.store.waitForUpdateProjection(id, opts); err != nil {
						return err
					}
				}
			}
			if err := tx.store.close(id, strings.TrimSpace(item.current.Metadata["close_reason"])); err != nil {
				return err
			}
			if !item.updated {
				continue
			}
			opts := item.preservedUpdateOpts(true)
			if hasUpdateOpts(opts) {
				if err := tx.store.Update(id, opts); err != nil {
					return err
				}
				if err := tx.store.waitForUpdateProjection(id, opts); err != nil {
					return err
				}
			}
			continue
		}
		opts := item.preservedUpdateOpts(true)
		if !hasUpdateOpts(opts) {
			continue
		}
		if err := tx.store.Update(id, opts); err != nil {
			return err
		}
	}
	return nil
}

// waitForUpdateProjection polls id until a read shows opts, so the staged
// Tx's next write (bd close, or the post-close re-assert) acts on the row the
// previous update left: bd update can clobber unspecified fields in
// dolt-server mode, and a read can lag the write. It runs after bd exited 0 on
// the update, reporting it committed, so on timeout only the read-back is
// missing: the error wraps ErrWriteUnconfirmed. The bound is internal
// (txProjectionTimeout, else bdTxProjectionTimeout); Store.Tx carries no
// caller context.
func (s *BdStore) waitForUpdateProjection(id string, opts UpdateOpts) error {
	timeout := s.txProjectionTimeout
	if timeout <= 0 {
		timeout = bdTxProjectionTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	ticker := time.NewTicker(bdParentProjectionPollInterval)
	defer ticker.Stop()

	var lastErr error
	for {
		current, err := s.Get(id)
		if err == nil {
			if updateProjectionMatches(current, opts) {
				return nil
			}
			lastErr = nil
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			// bd exited 0 on the update, reporting it committed: only the
			// read-back is missing. Report that, not a failed write, so a
			// caller re-reads instead of answering "failed" for a write that
			// landed.
			if lastErr != nil {
				return fmt.Errorf("updating bead %q: %w: waiting for tx update projection: %w (last check error: %w)", id, ErrWriteUnconfirmed, ctx.Err(), lastErr)
			}
			return fmt.Errorf("updating bead %q: %w: waiting for tx update projection: %w", id, ErrWriteUnconfirmed, ctx.Err())
		case <-ticker.C:
		}
	}
}

func updateProjectionMatches(current Bead, opts UpdateOpts) bool {
	if opts.Title != nil && current.Title != *opts.Title {
		return false
	}
	if opts.Status != nil && current.Status != *opts.Status {
		return false
	}
	if opts.Type != nil && current.Type != *opts.Type {
		return false
	}
	if opts.Priority != nil {
		if current.Priority == nil || *current.Priority != *opts.Priority {
			return false
		}
	}
	if opts.Description != nil && current.Description != *opts.Description {
		return false
	}
	if opts.ParentID != nil && current.ParentID != *opts.ParentID {
		return false
	}
	if opts.Assignee != nil && current.Assignee != *opts.Assignee {
		return false
	}
	for key, value := range opts.Metadata {
		if current.Metadata[key] != value {
			return false
		}
	}
	for _, label := range opts.Labels {
		if !bdStoreStringSliceContains(current.Labels, label) {
			return false
		}
	}
	for _, label := range opts.RemoveLabels {
		if bdStoreStringSliceContains(current.Labels, label) {
			return false
		}
	}
	return true
}

func bdStoreStringSliceContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func (item *bdStoreTxItem) preservedUpdateOpts(includeStatus bool) UpdateOpts {
	current := item.current
	opts := UpdateOpts{}
	if current.Title != "" || item.touched.title {
		opts.Title = &current.Title
	}
	if includeStatus && (current.Status != "" || item.touched.status) {
		opts.Status = &current.Status
	}
	if current.Type != "" || item.touched.beadType {
		opts.Type = &current.Type
	}
	if current.Priority != nil || item.touched.priority {
		opts.Priority = cloneIntPtr(current.Priority)
	}
	if current.Description != "" || item.touched.description {
		opts.Description = &current.Description
	}
	if current.ParentID != "" || item.touched.parentID {
		opts.ParentID = &current.ParentID
	}
	if current.Assignee != "" || item.touched.assignee {
		opts.Assignee = &current.Assignee
	}
	if len(current.Metadata) > 0 {
		opts.Metadata = maps.Clone(current.Metadata)
	}
	// bd update can clobber unspecified fields in dolt-server mode, so labels
	// are re-emitted as a full post-mutation set for staged Tx applies.
	opts.Labels = append([]string(nil), current.Labels...)
	opts.RemoveLabels = removedLabels(item.original.Labels, current.Labels)
	return opts
}

func snapshotBdStoreTxBead(bead Bead) Bead {
	bead.Metadata = maps.Clone(bead.Metadata)
	bead.Labels = append([]string(nil), bead.Labels...)
	return bead
}

func (t *bdStoreTxTouched) note(opts UpdateOpts) {
	t.title = t.title || opts.Title != nil
	t.status = t.status || opts.Status != nil
	t.beadType = t.beadType || opts.Type != nil
	t.priority = t.priority || opts.Priority != nil
	t.description = t.description || opts.Description != nil
	t.parentID = t.parentID || opts.ParentID != nil
	t.assignee = t.assignee || opts.Assignee != nil
}

func hasUpdateOpts(opts UpdateOpts) bool {
	return opts.Title != nil ||
		opts.Status != nil ||
		opts.Type != nil ||
		opts.Priority != nil ||
		opts.Description != nil ||
		opts.ParentID != nil ||
		opts.Assignee != nil ||
		len(opts.Metadata) > 0 ||
		len(opts.UnsetMetadata) > 0 ||
		len(opts.Labels) > 0 ||
		len(opts.RemoveLabels) > 0
}

func removedLabels(original, current []string) []string {
	if len(original) == 0 {
		return nil
	}
	kept := make(map[string]struct{}, len(current))
	for _, label := range current {
		kept[label] = struct{}{}
	}
	var removed []string
	for _, label := range original {
		if _, ok := kept[label]; !ok {
			removed = append(removed, label)
		}
	}
	return removed
}

func (s *BdStore) runBDTransientWrite(args ...string) error {
	_, err := s.runBDTransientWriteOutput(args...)
	return err
}

func (s *BdStore) runBDTransientWriteOutput(args ...string) ([]byte, error) {
	return s.runBDTransientWriteOutputWhen(isBdTransientWriteError, args...)
}

func (s *BdStore) runBDTransientCreateOutput(hasStableID bool, args ...string) ([]byte, error) {
	return s.runBDTransientWriteOutputWhen(func(err error) bool {
		if !isBdTransientWriteError(err) {
			return false
		}
		return hasStableID || !isBdAmbiguousWriteError(err)
	}, args...)
}

// runBDTransientReleaseOutput runs an assignment-guarded write (the
// --if-status/--if-assignee update behind UpdateIfAssignment), retrying
// ordinary serialization conflicts but never replaying an ambiguous write.
// Unlike a create there is no stable id to make the write idempotent: the
// guard matches on status+assignee, so replaying one that may already have
// committed could stomp a same-assignee reclaim that landed in between. Same
// ambiguity guard as an id-less create. ReleaseIfCurrent's bd verb has the
// same hazard but does not use this runner yet: releaseIfCurrentViaBdVerb
// still runs through runBDTransientWriteOutput (ga-7ryjc6).
func (s *BdStore) runBDTransientReleaseOutput(args ...string) ([]byte, error) {
	return s.runBDTransientWriteOutputWhen(func(err error) bool {
		return isBdTransientWriteError(err) && !isBdAmbiguousWriteError(err)
	}, args...)
}

func (s *BdStore) runBDTransientWriteOutputWhen(shouldRetry func(error) bool, args ...string) ([]byte, error) {
	var err error
	var out []byte
	operation, id := bdWriteTarget(args)
	args = s.bdTransientWriteArgs(args)
	for attempt := 1; attempt <= bdTransientWriteAttempts; attempt++ {
		out, err = s.runner(s.dir, "bd", args...)
		if err == nil || !shouldRetry(err) || attempt == bdTransientWriteAttempts {
			recordWriteBudget(operation, id, attempt, bdTransientWriteAttempts, err, err != nil && shouldRetry(err))
			return out, err
		}
		time.Sleep(time.Duration(attempt) * 25 * time.Millisecond)
	}
	return out, err
}

// bdWriteTarget names the store verb and the bead a bd write command targets,
// for write-conflict telemetry. The verb is args[0]; the bead is the first
// positional argument after it, skipping flags and the values of the flags
// that take one. It is empty for a verb whose first positional argument is not
// a bead (an import file, a sub-command) and for a command with no
// positional argument. A multi-bead close names its first bead.
func bdWriteTarget(args []string) (operation, id string) {
	if len(args) == 0 {
		return "", ""
	}
	operation = args[0]
	switch operation {
	case "update", "close", "reopen", "delete", "reclaim", "dep":
	default:
		return operation, ""
	}
	rest := args[1:]
	if operation == "dep" && len(rest) > 0 {
		rest = rest[1:] // dep add|remove <issue> ...
	}
	// BdStore passes its ids after "--" (withBdIDs): the bead is the first.
	if i := slices.Index(rest, "--"); i >= 0 {
		if i+1 < len(rest) {
			return operation, rest[i+1]
		}
		return operation, ""
	}
	for i := 0; i < len(rest); i++ {
		switch a := rest[i]; {
		case a == "--id" && i+1 < len(rest):
			return operation, rest[i+1]
		case a == "--reason" || a == "-r" || strings.HasPrefix(a, "--set-") ||
			a == "--status" || a == "--assignee" || a == "--add-label" || a == "--remove-label":
			i++ // flag value
		case strings.HasPrefix(a, "-"):
		default:
			return operation, a
		}
	}
	return operation, ""
}

// runBDTransientRead runs a read-only bd command, retrying on transient Dolt
// connection errors (invalid connection, broken pipe, etc.). Reads are
// idempotent so no stable-ID guard is needed; isBdReadRetryableError decides.
// A read whose own exec budget expired (ErrBDCommandTimeout) is returned, not
// retried: a server silent for the whole budget gains nothing from another
// full-length attempt, and retrying multiplies the read's worst-case latency.
func (s *BdStore) runBDTransientRead(args ...string) ([]byte, error) {
	var (
		out []byte
		err error
	)
	for attempt := 1; attempt <= bdTransientReadAttempts; attempt++ {
		out, err = s.runner(s.dir, "bd", args...)
		if err == nil || !isBdReadRetryableError(err) || attempt == bdTransientReadAttempts {
			return out, err
		}
		time.Sleep(time.Duration(attempt) * 50 * time.Millisecond)
	}
	return out, err
}

func (s *BdStore) bdTransientWriteArgs(args []string) []string {
	if !s.isDoltliteBackend() {
		return args
	}
	out := []string{"--dolt-auto-commit", "off"}
	out = append(out, args...)
	return out
}

func (s *BdStore) isDoltliteBackend() bool {
	metaPath := filepath.Join(s.dir, ".beads", "metadata.json")
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return false
	}
	ok, err := metadataDeclaresDoltlite(data)
	if err != nil {
		return false
	}
	return ok
}

func metadataDeclaresDoltlite(data []byte) (bool, error) {
	var meta struct {
		Backend  string `json:"backend"`
		Database string `json:"database"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return false, err
	}
	return isDoltliteMetadata(meta.Backend, meta.Database), nil
}

func isDoltliteMetadata(backend, database string) bool {
	return strings.EqualFold(strings.TrimSpace(backend), "doltlite") ||
		strings.EqualFold(strings.TrimSpace(database), "doltlite")
}

func isBdTransientWriteError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "Error 1213 (40001): serialization failure") ||
		strings.Contains(msg, "this transaction conflicts with a committed transaction") ||
		strings.Contains(msg, "failed to prepare catalog") ||
		isBdSqliteBusyError(msg) ||
		isBdAmbiguousWriteError(err)
}

// isBdSqliteBusyError reports whether msg carries an explicit sqlite
// busy/locked result-code marker ("database is locked (5) (SQLITE_BUSY)"
// and friends) — the sqlite analog of a Dolt serialization failure: the
// write lost a lock race without applying, so it is safe to retry. Only
// the unambiguous SQLITE_BUSY / SQLITE_LOCKED code markers match. bd's
// sqlite driver (modernc.org/sqlite) always appends the code marker, so
// this loses no real coverage, while bare "database is locked" phrasings
// stay excluded on purpose: Dolt's embedded mode emits "database is
// locked by another dolt process" for a persistent lock-file condition
// that a bounded retry cannot clear and must keep failing fast.
func isBdSqliteBusyError(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "sqlite_busy") ||
		strings.Contains(lower, "sqlite_locked")
}

// isBdReadRetryableError reports whether a failed read is worth retrying: a
// transport fault from isBdAmbiguousWriteError, except the exec runner's own
// deadline (ErrBDCommandTimeout). Timeout text that bd itself reported, such
// as a dial deadline against a restarting Dolt, does not carry the sentinel
// and stays retryable.
func isBdReadRetryableError(err error) bool {
	return isBdAmbiguousWriteError(err) && !errors.Is(err, ErrBDCommandTimeout)
}

func isBdAmbiguousWriteError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "i/o timeout") ||
		strings.Contains(msg, "invalid connection") ||
		strings.Contains(msg, "bad connection") ||
		strings.Contains(msg, "connection reset") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "timed out after") ||
		strings.Contains(msg, "deadline exceeded")
}

// Ping verifies the bd binary is accessible by running a no-op command.
func (s *BdStore) Ping() error {
	_, err := s.runner(s.dir, "bd", "list", "--json", "--limit", "0")
	if err != nil {
		return fmt.Errorf("bd store ping: %w", err)
	}
	return nil
}

// CloseAll closes multiple beads in batch and sets metadata on each.
// Idempotent: closing an already-closed bead returns nil.
//
// Forwards metadata["close_reason"] as the --reason argument to bd close,
// so callers can satisfy validators like validation.on-close=error (which
// rejects close calls without an explicit --reason of >=20 characters).
// Whitespace is trimmed; an empty or whitespace-only value is treated as
// absent and no --reason flag is added, preserving backward compatibility
// for callers that don't pre-stamp a reason. The same map is also written
// via SetMetadataBatch on each bead before close, so the reason is persisted
// in the bead's metadata as well as forwarded to bd. If batch close falls
// back to per-id closes, the same shared reason is forwarded to every
// fallback close.
func (s *BdStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	// An id BdStore never addresses as a bead id is refused alone, before any
	// bd runs, and the rest are closed, so one such id cannot stall the batch.
	// The metadata pre-write covers exactly the ids it closes.
	ids, refused := splitBdIDSelectors("closing beads", ids)
	for _, id := range ids {
		noteSessionKeysByID(s.Get, id, metadata)
	}
	if len(ids) == 0 {
		return 0, refused
	}

	// Set metadata on all beads first (before closing, since some stores
	// prevent metadata writes on closed beads).
	if len(metadata) > 0 {
		if err := s.setMetadataBatchAll(ids, metadata); err != nil {
			return 0, errors.Join(err, refused)
		}
	}

	// Batch close: bd close [--reason "..."] -- id1 id2 id3 ...
	reason := strings.TrimSpace(metadata["close_reason"])
	args := bdCloseArgs(reason, ids)
	err := s.runBDTransientWrite(args...)
	if err != nil {
		// Fall back to individual closes on batch failure.
		closed := 0
		var fallbackErr error
		for _, id := range ids {
			if closeErr := s.close(id, reason); closeErr == nil {
				closed++
			} else {
				fallbackErr = errors.Join(fallbackErr, closeErr)
			}
		}
		if fallbackErr != nil {
			return closed, errors.Join(fmt.Errorf("bd close batch: %w", err), fallbackErr, refused)
		}
		return closed, refused
	}
	return len(ids), refused
}

func (s *BdStore) setMetadataBatchAll(ids []string, kvs map[string]string) error {
	if len(ids) == 0 || len(kvs) == 0 {
		return nil
	}
	if err := refuseNonBdIDs("setting metadata", ids...); err != nil {
		return err
	}
	if err := bdSplitSafeKeys(kvs); err != nil {
		return err
	}
	args := []string{"update", "--json"}
	keys := make([]string, 0, len(kvs))
	for k := range kvs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--set-metadata", k+"="+kvs[k])
	}
	err := s.runBDTransientWrite(withBdIDs(args, ids...)...)
	if err == nil {
		return nil
	}
	if isBdNotFound(err) {
		if len(ids) == 1 {
			return fmt.Errorf("setting metadata on %q: %w", ids[0], ErrNotFound)
		}
		return fmt.Errorf("setting metadata on %d beads: %w", len(ids), ErrNotFound)
	}
	if len(ids) == 1 {
		return fmt.Errorf("setting metadata on %q: %w", ids[0], err)
	}
	return fmt.Errorf("setting metadata on %d beads: %w", len(ids), err)
}

// CloseAllWithReason closes multiple beads with one reasoned bd close command
// without pre-writing metadata on each bead.
func (s *BdStore) CloseAllWithReason(ids []string, reason string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	// An id BdStore never addresses as a bead id is refused alone; the rest
	// are closed.
	ids, refused := splitBdIDSelectors("closing beads", ids)
	if len(ids) == 0 {
		return 0, refused
	}
	reason = strings.TrimSpace(reason)
	err := s.runBDTransientWrite(bdCloseArgs(reason, ids)...)
	if err != nil {
		closed := 0
		var fallbackErr error
		for _, id := range ids {
			if closeErr := s.close(id, reason); closeErr == nil {
				closed++
			} else {
				fallbackErr = errors.Join(fallbackErr, closeErr)
			}
		}
		if fallbackErr != nil {
			return closed, errors.Join(fmt.Errorf("bd close batch: %w", err), fallbackErr, refused)
		}
		return closed, refused
	}
	return len(ids), refused
}

// Close sets a bead's status to closed via bd close. If the bead already has
// metadata.close_reason, the trimmed value is forwarded as bd close --reason.
// Idempotent: closing an already-closed bead returns nil.
//
// Reads metadata.close_reason from the bead (set by callers like the
// session reconciler or convoy autoclose via SetMetadata or
// SetMetadataBatch before invoking Close) and forwards it as the
// --reason argument to bd close. Without this, bd assigns its default
// reason "Closed", silently discarding caller intent and (when the city
// runs with validation.on-close=error) failing the close outright.
//
// Callers are responsible for providing a reason that satisfies any
// configured validator — e.g. bd's validation.on-close=error rejects
// reasons under 20 characters. This function does not pad or rewrite
// the supplied reason; it forwards what the caller set, or omits
// --reason entirely when no metadata is set.
func (s *BdStore) Close(id string) error {
	reason := ""
	if b, err := s.Get(id); err == nil {
		reason = strings.TrimSpace(b.Metadata["close_reason"])
	}
	return s.close(id, reason)
}

// CloseWithReason closes a bead with an explicit reason without first reading
// the bead metadata. Callers that need close_reason persisted for audit trails
// should write metadata before calling this method.
func (s *BdStore) CloseWithReason(id, reason string) error {
	return s.close(id, strings.TrimSpace(reason))
}

// bdCloseArgs builds the `bd close` argv: its flags, then extra (guard flags
// such as --if-revision), then "--" and ids (withBdIDs).
func bdCloseArgs(reason string, ids []string, extra ...string) []string {
	args := []string{"close", "--force", "--json"}
	if reason != "" {
		args = append(args, "--reason", reason)
	}
	args = append(args, extra...)
	return withBdIDs(args, ids...)
}

func (s *BdStore) close(id, reason string) error {
	// Close, CloseWithReason, the staged Tx and CloseAll's per-id fallback all
	// close through here, so the refusal guards each of them.
	if err := refuseNonBdIDs("closing bead", id); err != nil {
		return err
	}
	// Internal callers supply canonical full IDs; exact-ID guard lives at the
	// CLI/API entry points (gcy-g4o).
	err := s.runBDTransientWrite(bdCloseArgs(reason, []string{id})...)
	if err != nil {
		// Some bd error paths collapse to a bare exit status without a helpful
		// not-found string. Re-read the bead to distinguish "already closed" from
		// true not-found and map both cases deterministically.
		if b, getErr := s.Get(id); getErr == nil && b.Status == "closed" {
			return nil
		} else if getErr != nil && (isBdNotFound(err) || errors.Is(getErr, ErrNotFound)) {
			return fmt.Errorf("closing bead %q: %w", id, ErrNotFound)
		}
		return fmt.Errorf("closing bead %q: %w", id, err)
	}
	// Honesty guard: bd close can exit 0 yet leave the bead un-closed when an
	// import-revert race (gastownhall/beads#3948) rolls the committed close
	// back to open after the CLI has already returned. Trust the store, not the
	// exit code — re-read and confirm the status landed. A failed re-read is
	// not positive evidence of a revert, so we keep trusting the reported
	// success in that case rather than masking it with a synthetic failure.
	if b, getErr := s.Get(id); getErr == nil && b.Status != "closed" {
		return fmt.Errorf("closing bead %q: bd close exited 0 but status is %q, not closed; suspected gastownhall/beads#3948 import-revert race", id, b.Status)
	}
	return nil
}

// Reopen sets a closed bead's status to open via bd reopen.
func (s *BdStore) Reopen(id string) error {
	if err := refuseNonBdIDs("reopening bead", id); err != nil {
		return err
	}
	// bd reopen clears its close_reason column but not metadata.close_reason,
	// which Close forwards as --reason; clear it first (staleCloseReasonToClear)
	// so a later close without a reason does not report the old one.
	if b, err := s.Get(id); err == nil && staleCloseReasonToClear(b) {
		if err := s.SetMetadata(id, closeReasonMetadataKey, ""); err != nil {
			return fmt.Errorf("reopening bead %q: clearing close_reason: %w", id, err)
		}
	}
	err := s.runBDTransientWrite(withBdIDs([]string{"reopen", "--json"}, id)...)
	if err != nil {
		if isBdNotFound(err) {
			return fmt.Errorf("reopening bead %q: %w", id, ErrNotFound)
		}
		return fmt.Errorf("reopening bead %q: %w", id, err)
	}
	return nil
}

// Delete permanently removes a bead from the store via bd delete.
func (s *BdStore) Delete(id string) error {
	if err := refuseNonBdIDs("deleting bead", id); err != nil {
		return err
	}
	// Internal callers supply canonical full IDs; exact-ID guard lives at the
	// CLI/API entry points (gcy-g4o).
	err := s.runBDTransientWrite(withBdIDs([]string{"delete", "--force", "--json"}, id)...)
	if err != nil {
		if isBdNotFound(err) {
			return fmt.Errorf("deleting bead %q: %w", id, ErrNotFound)
		}
		return fmt.Errorf("deleting bead %q: %w", id, err)
	}
	if sidecarErr := s.localStrings.DeleteBead(id); sidecarErr != nil {
		return fmt.Errorf("deleting bead %q: cleaning up local strings: %w", id, sidecarErr)
	}
	return nil
}

// bdDeleteBatchChunk bounds how many ids ride on a single `bd delete`
// invocation so a large closure stays within command-line argument limits.
const bdDeleteBatchChunk = 256

// DeleteBatch removes exactly the given beads with batched `bd delete … --force`
// calls. `--force` deletes the listed ids and orphans external dependents — it
// removes every dependency link touching each deleted bead (any type, both
// directions) and leaves beads that merely depend on them alive, matching the
// per-bead Delete path (BdStore.Delete also uses `--force`). It is
// deliberately NOT `--cascade`, which would recursively delete dependent issues
// outside the collected closure. --force tolerates ids that are already gone,
// and ids are chunked to respect command-line limits. DeleteBatch is the
// batched counterpart to Delete that lets the wisp GC tear down a molecule
// closure with a handful of subprocesses instead of one per bead and edge. It
// satisfies BatchDeleter.
//
// Each chunk is a separate committed `bd delete` subprocess, so a later chunk
// can fail after earlier chunks are durably gone. On such a partial failure it
// returns a *BatchDeleteError carrying the ids from the fully-committed earlier
// chunks, letting a caching layer reconcile exactly those instead of treating
// the whole batch as untouched.
func (s *BdStore) DeleteBatch(ids []string) error {
	// An id BdStore never addresses as a bead id is refused alone, before any
	// bd runs, and the rest are deleted; the refusal comes back as a
	// *BatchDeleteError naming every id that was deleted.
	ids, refused := splitBdIDSelectors("batch delete", ids)
	for start := 0; start < len(ids); start += bdDeleteBatchChunk {
		end := start + bdDeleteBatchChunk
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		args := withBdIDs([]string{"delete", "--force"}, chunk...)
		if err := s.runBDTransientWrite(args...); err != nil {
			return &BatchDeleteError{
				Committed: append([]string(nil), ids[:start]...),
				Err:       errors.Join(fmt.Errorf("batch delete of %d bead(s): %w", len(chunk), err), refused),
			}
		}
	}
	if refused != nil {
		return &BatchDeleteError{Committed: append([]string(nil), ids...), Err: refused}
	}
	return nil
}

// List returns beads matching the query via bd list and bd query.
func (s *BdStore) List(query ListQuery) ([]Bead, error) {
	if !query.HasFilter() && !query.AllowScan {
		return nil, fmt.Errorf("bd list: %w", ErrQueryRequiresScan)
	}

	found, err := s.listByTier(query)
	// An unfiltered scan that came back empty is the one List shape whose
	// emptiness is a claim about the STORE rather than about a predicate, so it
	// is the only one that can reach the unread-store notice. The result is
	// returned unchanged either way — see unread_store_notice.go for why this
	// never becomes a refusal.
	if err == nil && len(found) == 0 && listReadIsWholeLedger(query) {
		s.noticeIfStoreCannotSeeItsLedger("bd list")
	}
	return found, err
}

// listByTier runs the query against bd. It is the body List wraps, so the
// empty-result notice has exactly one place to sit across all three tier modes.
func (s *BdStore) listByTier(query ListQuery) ([]Bead, error) {
	switch query.TierMode {
	case TierWisps:
		return s.listWispsTier(query)
	case TierBoth:
		return s.listBothTiers(query)
	}
	return s.listViaBDList(query)
}

func (s *BdStore) listViaBDList(query ListQuery) ([]Bead, error) {
	// Two or more Assignees has no single bd-list flag to carry it (--assignee
	// takes one value): bdServerQueryForAssignees falls back to an unpredicated
	// scan of every row of the type for bdListRequiresClientLimit to force
	// unbounded, which a route like "rig/agent" with two spellings turns into
	// a full-type scan on every read (GH#7794). Fan out to one predicated read
	// per distinct assignee instead: the set nativeListFanOutAssignees picks
	// for NativeDoltStore's plan, where an empty entry ("unassigned", which
	// --assignee cannot say) keeps the scan.
	//
	// That narrows this bd list leg only. TierWisps and TierBoth also read
	// listEphemeral's bd query leg, which has no assignee clause for two or
	// more assignees and still reads every ephemeral row the query's other
	// filters match. GH#7794 stays open for that leg, and mail is ephemeral,
	// so a multi-route inbox read still pays it. TierWisps keeps the scan on
	// this leg too; that is a conservative scope choice, not a necessity, as
	// its bd list leg could fan out the same way.
	if query.TierMode != TierWisps && len(query.Assignees) >= 2 {
		if assignees := nativeListFanOutAssignees(query); assignees != nil {
			return s.listViaBDListFannedOutByAssignee(query, assignees)
		}
	}
	result, partialErr, err := s.fetchViaBDList(query)
	if err != nil {
		return nil, err
	}
	filtered := applyListQuery(result, query)
	if partialErr != nil {
		if len(filtered) == 0 {
			return nil, fmt.Errorf("bd list: %w", partialErr.Err)
		}
		// Surface partial-parse outcomes so callers can distinguish a complete
		// list from one that silently dropped entries. Treating a partial list
		// as authoritative has driven a runaway cache-reconcile loop in the
		// past (synthesizing bead.closed for beads that were merely dropped
		// by parseIssuesTolerant).
		return filtered, partialErr
	}
	return filtered, nil
}

// bdListAssigneeFanOutLimit bounds how many of listViaBDListFannedOutByAssignee's
// per-assignee bd list reads run at once. A session's own inbox reads three
// routes (id, alias, session name), which fit in one round; a mailbox with a
// long alias history reads more, and the bound keeps that read from forking
// one bd subprocess per route at once.
const bdListAssigneeFanOutLimit = 4

// listViaBDListFannedOutByAssignee serves a List query with two or more
// Assignees as one independently-predicated `bd list --assignee=X` read per
// entry of assignees, the distinct set listViaBDList picked, instead of the
// unpredicated full-type scan bdServerQueryForAssignees falls back to
// (GH#7794). Each read reuses fetchViaBDList with a single Assignee, so every
// other filter keeps the exact bd-side semantics it already has for one
// assignee; Limit is forced to 0 on each so applyListQuery below — the only
// place that can limit correctly across assignees — sees every candidate row
// from every one of them, the same unbounded-fetch discipline
// bdListRequiresClientLimit already applies to the single full-scan read this
// replaces.
//
// A FANNED-OUT READ IS SEVERAL SNAPSHOTS, as NativeListPlan says of the
// native store's: a bead whose assignee moves between two of the reads can be
// seen by both or by neither. The rows are unioned by ID, keeping the first
// copy, and a caller that needs one instant's answer passes a singular
// Assignee.
//
// bd list answers in bd's default listing order — priority ascending, then
// created_at descending, then id (beads' sqlbuild.OrderByForColumns with no
// sort key) — which sortBeadsNativeListDefaultOrder reproduces for
// NativeDoltStore's union. For SortDefault this union is put back into that
// order too, so a Limit keeps the prefix the single scan would have kept;
// applyListQuery applies an explicit Sort. bd v1.0.4 orders its issues rows
// and its wisps rows separately, issues rows first, so there that holds for a
// read answered from one table, as every --type=message read is.
//
// A hard error from any one read fails the whole List and discards the rows
// the other reads returned, as a hard error fails the single scan and
// NativeDoltStore's fan-out.
//
// The reads run concurrently, at most bdListAssigneeFanOutLimit at once: each
// is its own bd subprocess round trip, and a session's own inbox reads three
// routes on every mail hook and prime, so read in series they cost those
// hooks two extra round trips each (ga-59slarrd). Like listTierPair's two
// halves, they share the store's CommandRunner. Their results are combined in
// assignees' order whatever order they finish in, so the copy a union keeps,
// the error a failed List reports and the partial-result error stay those of
// the first read in that order.
func (s *BdStore) listViaBDListFannedOutByAssignee(query ListQuery, assignees []string) ([]Bead, error) {
	type assigneeRead struct {
		rows    []Bead
		partial *PartialResultError
		err     error
	}
	reads := make([]assigneeRead, len(assignees))
	slots := make(chan struct{}, bdListAssigneeFanOutLimit)
	var wg sync.WaitGroup
	for i, assignee := range assignees {
		single := query
		single.Assignees = nil
		single.Assignee = assignee
		single.Limit = 0
		wg.Add(1)
		slots <- struct{}{}
		go func(read *assigneeRead) {
			defer wg.Done()
			defer func() { <-slots }()
			read.rows, read.partial, read.err = s.fetchViaBDList(single)
		}(&reads[i])
	}
	wg.Wait()
	var (
		merged  []Bead
		partial *PartialResultError
	)
	seen := make(map[string]bool)
	for _, read := range reads {
		if read.err != nil {
			return nil, read.err
		}
		for _, row := range read.rows {
			if seen[row.ID] {
				continue
			}
			seen[row.ID] = true
			merged = append(merged, row)
		}
		if read.partial != nil && partial == nil {
			partial = read.partial
		}
	}
	if query.Sort == SortDefault {
		sortBeadsNativeListDefaultOrder(merged)
	}
	filtered := applyListQuery(merged, query)
	if partial != nil {
		if len(filtered) == 0 {
			return nil, fmt.Errorf("bd list: %w", partial.Err)
		}
		return filtered, partial
	}
	return filtered, nil
}

// fetchViaBDList runs `bd list` for query and returns the raw rows (before
// applyListQuery's client-side filter/sort/limit) plus a partial-parse error
// if parseIssuesTolerant dropped any. Split out of listViaBDList so the
// assignee fan-out above can combine several independently-predicated reads'
// raw rows before a single applyListQuery pass runs over all of them,
// instead of each read sorting and limiting on its own.
func (s *BdStore) fetchViaBDList(query ListQuery) ([]Bead, *PartialResultError, error) {
	serverQuery, clientFilteredAssignees := bdServerQueryForAssignees(query)
	limit := serverQuery.Limit
	if bdListRequiresClientLimit(query, serverQuery, clientFilteredAssignees) {
		limit = 0
	}
	args := []string{"list", "--json"}
	if serverQuery.Label != "" {
		args = append(args, "--label="+serverQuery.Label)
	}
	if serverQuery.Assignee != "" {
		args = append(args, "--assignee="+serverQuery.Assignee)
	}
	if serverQuery.Status != "" {
		args = append(args, "--status="+serverQuery.Status)
	}
	if serverQuery.Type != "" {
		args = append(args, "--type="+serverQuery.Type)
	}
	if serverQuery.IncludeClosed || serverQuery.Status == "closed" {
		args = append(args, "--all")
	}
	if !serverQuery.CreatedBefore.IsZero() {
		args = append(args, "--created-before", serverQuery.CreatedBefore.Format(time.RFC3339Nano))
	}
	args = append(args, "--include-infra", "--include-gates")
	if bdListShouldIncludeTemplates(query) {
		args = append(args, "--include-templates")
	}
	args = append(args, bdListSortArgs(serverQuery, limit)...)
	args = append(args, "--limit", fmt.Sprintf("%d", limit))
	if serverQuery.ParentID != "" {
		args = append(args, "--parent", serverQuery.ParentID)
	}
	if len(serverQuery.Metadata) > 0 {
		keys := make([]string, 0, len(serverQuery.Metadata))
		for k := range serverQuery.Metadata {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			args = append(args, "--metadata-field", k+"="+serverQuery.Metadata[k])
		}
	}
	if query.SkipLabels && serverQuery.Label == "" && s.listSkipLabelsEnabled {
		args = append(args, "--skip-labels")
	}

	out, err := s.runBDTransientRead(args...)
	if err != nil {
		return nil, nil, fmt.Errorf("bd list: %w", err)
	}
	issues, parseErr := parseIssuesTolerant(extractJSON(out))
	// Latched from what bd RETURNED, before applyListQuery: a store that
	// answered with rows is the populated one, whatever this query's filters
	// then reduce that to.
	s.noteServerRows(len(issues))
	result := make([]Bead, len(issues))
	for i := range issues {
		result[i] = issues[i].toBead()
	}
	s.noteInlineDependencyProjection(issues, result)
	// The caller's applyListQuery cuts the metadata filter exactly; a row
	// outside the --metadata-field pairs this read sent is the server
	// ignoring them, and is reported once.
	s.noteServerFilterDrops(countOutsideMetadata(result, serverQuery.Metadata), serverQuery.Metadata, false)
	if parseErr != nil {
		return result, &PartialResultError{Op: "bd list", Err: parseErr}, nil
	}
	return result, nil, nil
}

// bdListSortArgs returns the bd list ordering flags for a bounded read. bd
// orders priority-first by default, so a bare --limit on a created-desc query
// keeps the N best-priority rows, not the N newest; ask bd for created_at DESC
// so its page is the newest population. Only a caller that opted into a
// backing limit reaches here with one (see bdListRequiresClientLimit).
func bdListSortArgs(serverQuery ListQuery, limit int) []string {
	if limit > 0 && serverQuery.Sort == SortCreatedDesc {
		return []string{"--sort", "created"}
	}
	return nil
}

func bdListRequiresClientLimit(query, serverQuery ListQuery, clientFilteredAssignees bool) bool {
	// TierWisps always merges two independently-fetched legs (this bd-list
	// leg plus the ephemeral leg in listWispsTier) and needs full candidates
	// from both to union/dedupe/sort/limit correctly; TierIssues is the only
	// tier reaching this function that reads a single, self-contained result
	// set, so only it is eligible for a bd-side limit below.
	if query.TierMode == TierWisps {
		return true
	}
	if serverQuery.Sort == SortCreatedAsc || clientFilteredAssignees {
		return true
	}
	if len(serverQuery.Metadata) > 0 || !serverQuery.CreatedBefore.IsZero() || !serverQuery.UpdatedBefore.IsZero() {
		return true
	}
	// bd list exposes no compound (created_at, id) seek flag; the boundary is
	// resolved Go-side (identical tie-break to the in-memory sort), so a
	// bd-side limit would cut rows before that filter runs — fetch unbounded
	// and let applyListQuery filter then limit.
	if serverQuery.SeekAfter != nil {
		return true
	}
	// IDs is a Go-side-only residual filter (see ListQuery.Matches): bd list
	// has no --id flag, so a bd-side limit could truncate before the
	// matching IDs are even fetched.
	if len(serverQuery.IDs) > 0 {
		return true
	}
	// A bounded created-desc read is exact only when Go cuts it: bd list breaks
	// created_at ties by id ASC where the canonical order (and cursor
	// continuation) breaks them by id DESC, so a bd-side limit can drop the
	// larger-id ties at the boundary. Only a caller that opted into a bounded
	// newest-by-created_at sample (AllowBackingCreatedLimit) takes the bd-side
	// limit, as the native stores do (nativeCreatedLimitPushdown).
	if serverQuery.Sort == SortCreatedDesc && !serverQuery.AllowBackingCreatedLimit {
		return true
	}
	return false
}

func bdListShouldIncludeTemplates(query ListQuery) bool {
	return query.TierMode == TierWisps || (query.TierMode == TierBoth && query.Type != "message")
}

func bdServerQueryForAssignees(query ListQuery) (ListQuery, bool) {
	serverQuery := query
	if query.Assignee != "" {
		return serverQuery, false
	}
	switch len(query.Assignees) {
	case 0:
		return serverQuery, false
	case 1:
		serverQuery.Assignee = query.Assignees[0]
		serverQuery.Assignees = nil
		return serverQuery, false
	default:
		serverQuery.Assignees = nil
		serverQuery.AllowScan = true
		return serverQuery, true
	}
}

func (s *BdStore) listWispsTier(query ListQuery) ([]Bead, error) {
	listQ := query
	listQ.TierMode = TierWisps
	ephemeralQ := query
	ephemeralQ.TierMode = TierWisps
	pair := s.listTierPair(listQ, ephemeralQ)
	return mergeListTierResults(query, "bd list wisps tier", pair.list, pair.listErr, pair.ephemeral, pair.ephemeralErr)
}

// tierPairResult is what listTierPair read from each tier.
type tierPairResult struct {
	list         []Bead
	listErr      error
	ephemeral    []Bead
	ephemeralErr error
}

// listTierPair reads one two-tier List's two halves at once: listQ through
// bd list and ephemeralQ through bd query. They are independent reads, each its
// own bd subprocess, so read one after the other a two-tier List costs every
// caller two bd round trips in series instead of one (ga-3js1ayv). Both halves
// call the store's CommandRunner, so the two reads can run it concurrently.
func (s *BdStore) listTierPair(listQ, ephemeralQ ListQuery) tierPairResult {
	var r tierPairResult
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.ephemeral, r.ephemeralErr = s.listEphemeral(ephemeralQ)
	}()
	r.list, r.listErr = s.listViaBDList(listQ)
	<-done
	return r
}

// listEphemeral reads only ephemeral rows using `bd query "ephemeral=true AND
// <filters>"`. The installed bd list surface does not expose ephemeral rows, so
// TierWisps and TierBoth must union this path with bd list results.
func (s *BdStore) listEphemeral(query ListQuery) ([]Bead, error) {
	serverQuery, clientFilteredAssignees := bdServerQueryForAssignees(query)
	clauses := []string{"ephemeral=true"}
	serverFilteredOnly := !clientFilteredAssignees
	clauses, serverFilteredOnly = appendBdQueryClause(clauses, serverFilteredOnly, "label", serverQuery.Label)
	clauses, serverFilteredOnly = appendBdQueryClause(clauses, serverFilteredOnly, "status", serverQuery.Status)
	clauses, serverFilteredOnly = appendBdQueryClause(clauses, serverFilteredOnly, "type", serverQuery.Type)
	clauses, serverFilteredOnly = appendBdQueryClause(clauses, serverFilteredOnly, "assignee", serverQuery.Assignee)
	clauses, serverFilteredOnly = appendBdQueryClause(clauses, serverFilteredOnly, "parent", serverQuery.ParentID)
	// Metadata narrows the read only; applyListQuery below still applies
	// every metadata filter, and canApplyWispsServerLimit keeps the limit
	// client-side whenever one is set.
	clauses = appendBdQueryMetadataClauses(clauses, serverQuery.Metadata)

	args := []string{"query", "--json", strings.Join(clauses, " AND ")}
	if serverQuery.IncludeClosed || serverQuery.Status == "closed" {
		args = append(args, "--all")
	}
	wispsLimit := 0
	if query.Limit > 0 && serverFilteredOnly && canApplyWispsServerLimit(query) {
		wispsLimit = query.Limit
	}
	args = append(args, "--limit", strconv.Itoa(wispsLimit))

	// #3288: route the wisp `bd query` through the retried/deadline-bounded
	// transient-read path (as listViaBDList already does) so BOTH subprocesses
	// inside listWispsTier are bounded — a bare s.runner call here would be the
	// one unretried read on the hot tier-merge path.
	out, err := s.runBDTransientRead(args...)
	if err != nil {
		if isBdQueryUnsupported(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("bd query (wisps): %w", err)
	}
	issues, parseErr := parseIssuesTolerant(extractJSON(out))
	s.noteServerRows(len(issues))
	result := make([]Bead, len(issues))
	for i := range issues {
		result[i] = issues[i].toBead()
		result[i].Ephemeral = true
		result[i].NoHistory = false
	}
	s.noteInlineDependencyProjection(issues, result)
	filtered := applyListQuery(result, query)
	if parseErr != nil {
		if len(filtered) > 0 {
			return filtered, &PartialResultError{Op: "bd query", Err: parseErr}
		}
		return filtered, fmt.Errorf("bd query: %w", parseErr)
	}
	return filtered, nil
}

// getEphemeralByID looks up a single wisp-tier bead by exact ID using bd query.
// bd show does not expose the wisps table, so this is the fallback for Get.
// isWispQueryableID reports whether id is safe to interpolate into a bd query
// clause as a bead ID: non-empty, ASCII letters/digits/hyphens only. Session
// names ("rig/agent.name") and other non-bead identifiers are excluded so the
// wisp-tier Get fallback never issues supplemental queries for them.
func isWispQueryableID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
		default:
			return false
		}
	}
	return true
}

func (s *BdStore) getEphemeralByID(id string) ([]Bead, error) {
	clause := "ephemeral=true AND id=" + id
	args := []string{"query", "--json", clause, "--all", "--limit", "1"}
	// Get surfaces this query's errors, so retry transient connection
	// failures like the bd show that precedes it.
	out, err := s.runBDTransientRead(args...)
	if err != nil {
		// bd answering "no issue found" is a definitive miss. Match it only
		// here, on the command's own failure: a parse error below embeds raw
		// output, which can contain that text without meaning it.
		if isBdQueryUnsupported(err) || isBdNoIssueMatch(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("bd query (wisp by id): %w", err)
	}
	issues, parseErr := parseIssuesTolerant(extractJSON(out))
	result := make([]Bead, len(issues))
	for i := range issues {
		result[i] = issues[i].toBead()
		result[i].Ephemeral = true
	}
	if parseErr != nil {
		return result, fmt.Errorf("bd query (wisp by id): %w", parseErr)
	}
	return result, nil
}

func isBdQueryUnsupported(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "unknown subcommand \"query\"") ||
		strings.Contains(text, "unknown command \"query\"") ||
		strings.Contains(text, "unknown subcommand query") ||
		strings.Contains(text, "unknown command query")
}

// canApplyWispsServerLimit reports whether the wisp-leg bd query may carry the
// caller's limit. That query sends no --sort, so bd cuts its page in its own
// order (priority ASC, created_at DESC, id ASC), a valid prefix only for
// SortDefault. Under SortCreatedDesc a newer row of lower priority, or the
// larger id of a created_at tie, falls outside bd's page, so a created-desc
// read fetches every predicated row and Go cuts the canonical (created_at
// DESC, id DESC) prefix.
func canApplyWispsServerLimit(query ListQuery) bool {
	// SeekAfter: the compound (created_at, id) boundary is resolved Go-side
	// (identical tie-break to the in-memory sort), not via a bd query flag, so
	// a bd-side limit would cut rows before that filter runs — same class as
	// CreatedBefore. So are IDs, as bdListRequiresClientLimit has it for bd list.
	return query.Sort == SortDefault &&
		query.CreatedBefore.IsZero() &&
		query.UpdatedBefore.IsZero() &&
		len(query.Metadata) == 0 &&
		len(query.IDs) == 0 &&
		query.SeekAfter == nil
}

// appendBdQueryClause adds field=value to a bd query expression. A value
// outside the bare-token set goes in as a quoted string; dropping it would
// leave the read unpredicated on that field (route spellings like "rig/agent"
// are what mail reads filter on). Two kinds of value stay client-side filters
// and mark the read as not server-filtered only: none/null, which bd reads as
// "unset", and any value with a byte outside printable ASCII, which bd's
// lexer reads byte by byte into a different string, quoted or bare.
func appendBdQueryClause(clauses []string, serverFilteredOnly bool, field, value string) ([]string, bool) {
	if value == "" {
		return clauses, serverFilteredOnly
	}
	if isBdQueryEmptinessValue(value) || !isPrintableASCII(value) {
		return clauses, false
	}
	if !isBareBdQueryValue(value) {
		value = quoteBdQueryValue(value)
	}
	return append(clauses, field+"="+value), serverFilteredOnly
}

// appendBdQueryMetadataClauses adds a metadata.<key>="<value>" clause for each
// filter bd query evaluates exactly like matchesMetadata on every supported
// bd. bd compares JSON_UNQUOTE(JSON_EXTRACT(metadata, key)) = value, so a
// pushed clause never drops a row the client filter keeps. The others stay
// client-side only:
//   - an empty value, which the client filter matches against a missing key;
//   - a key outside [a-z_][a-z0-9_.]*: bd v1.0.4 lowercases the key and
//     rejects '/' in a query identifier;
//   - a value outside printable ASCII: bd's lexer reads quoted strings a
//     byte at a time;
//   - a value starting with '{' or '[': the client sees an object or array
//     as bd's indented output text, which Dolt's comparison text differs
//     from in whitespace.
func appendBdQueryMetadataClauses(clauses []string, metadata map[string]string) []string {
	keys := make([]string, 0, len(metadata))
	for k, v := range metadata {
		if isPortableBdQueryMetadataKey(k) && isPortableBdQueryMetadataValue(v) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		clauses = append(clauses, "metadata."+k+"="+quoteBdQueryValue(metadata[k]))
	}
	return clauses
}

func isPortableBdQueryMetadataKey(key string) bool {
	if key == "" {
		return false
	}
	for i, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r == '_':
		case i > 0 && (r >= '0' && r <= '9' || r == '.'):
		default:
			return false
		}
	}
	return true
}

func isPortableBdQueryMetadataValue(value string) bool {
	return value != "" && value[0] != '{' && value[0] != '[' && isPrintableASCII(value)
}

// isBdQueryEmptinessValue reports whether bd's query DSL reads value as the
// "unset" sentinel (assignee=none, label=null) rather than as a literal.
func isBdQueryEmptinessValue(value string) bool {
	return strings.EqualFold(value, "none") || strings.EqualFold(value, "null")
}

// isPrintableASCII reports whether every byte of value is in ' '..'~'.
func isPrintableASCII(value string) bool {
	for i := 0; i < len(value); i++ {
		if c := value[i]; c < ' ' || c > '~' {
			return false
		}
	}
	return true
}

// quoteBdQueryValue renders value as a bd query DSL string literal: double
// quotes, with backslash and double quote escaped the way bd's lexer reads
// them back. Get's isExactIDQueryable refuses those two bytes rather than
// escaping them, so its proof of absence never rests on this round trip.
func quoteBdQueryValue(value string) string {
	var sb strings.Builder
	sb.Grow(len(value) + 2)
	sb.WriteByte('"')
	for i := 0; i < len(value); i++ {
		if value[i] == '"' || value[i] == '\\' {
			sb.WriteByte('\\')
		}
		sb.WriteByte(value[i])
	}
	sb.WriteByte('"')
	return sb.String()
}

func isBareBdQueryValue(value string) bool {
	upper := strings.ToUpper(value)
	if upper == "AND" || upper == "OR" || upper == "NOT" {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == ':' || r == '.':
		default:
			return false
		}
	}
	return true
}

func (s *BdStore) listBothTiers(query ListQuery) ([]Bead, error) {
	listQ := query
	listQ.TierMode = TierBoth
	ephemeralQ := query
	ephemeralQ.TierMode = TierWisps
	pair := s.listTierPair(listQ, ephemeralQ)
	return mergeListTierResults(query, "bd list both tiers", pair.list, pair.listErr, pair.ephemeral, pair.ephemeralErr)
}

func mergeListTierResults(query ListQuery, op string, primary []Bead, primaryErr error, ephemeral []Bead, ephemeralErr error) ([]Bead, error) {
	if primaryErr != nil && ephemeralErr != nil {
		return nil, errors.Join(primaryErr, ephemeralErr)
	}

	merged := make([]Bead, 0, len(primary)+len(ephemeral))
	seen := make(map[string]int, len(primary)+len(ephemeral))
	add := func(b Bead) {
		if idx, ok := seen[b.ID]; ok {
			if b.Ephemeral && !merged[idx].Ephemeral {
				merged[idx] = b
			}
			return
		}
		seen[b.ID] = len(merged)
		merged = append(merged, b)
	}
	for _, b := range primary {
		add(b)
	}
	for _, b := range ephemeral {
		add(b)
	}
	sortBeadsForQuery(merged, query.Sort)
	if query.Limit > 0 && len(merged) > query.Limit {
		merged = merged[:query.Limit]
	}

	switch {
	case primaryErr != nil:
		if len(merged) > 0 {
			return merged, &PartialResultError{Op: op, Err: fmt.Errorf("bd list: %w", primaryErr)}
		}
		return merged, fmt.Errorf("%s: bd list: %w", op, primaryErr)
	case ephemeralErr != nil:
		if len(merged) > 0 {
			return merged, &PartialResultError{Op: op, Err: fmt.Errorf("bd query: %w", ephemeralErr)}
		}
		return merged, fmt.Errorf("%s: bd query: %w", op, ephemeralErr)
	default:
		return merged, nil
	}
}

// ListOpen returns non-closed beads via bd list. Pass a status to filter further.
func (s *BdStore) ListOpen(status ...string) ([]Bead, error) {
	query := ListQuery{AllowScan: true}
	if len(status) > 0 {
		query.Status = status[0]
	}
	return s.List(query)
}

// ListByLabel returns beads matching an exact label via bd list --label.
// Limit controls max results (0 = unlimited). Results are ordered by bd's
// default sort (newest first). Pass IncludeClosed to include closed beads.
func (s *BdStore) ListByLabel(label string, limit int, opts ...QueryOpt) ([]Bead, error) {
	return s.List(ListQuery{
		Label:         label,
		Limit:         limit,
		IncludeClosed: HasOpt(opts, IncludeClosed),
		Sort:          SortCreatedDesc,
		TierMode:      TierModeFromOpts(opts),
	})
}

// ListByAssignee returns beads assigned to the given agent with the specified
// status via bd list --assignee --status. Limit controls max results (0 = unlimited).
func (s *BdStore) ListByAssignee(assignee, status string, limit int) ([]Bead, error) {
	return s.List(ListQuery{
		Assignee: assignee,
		Status:   status,
		Limit:    limit,
		Sort:     SortCreatedDesc,
	})
}

// ListByMetadata returns beads matching all given metadata key=value filters.
// Limit controls max results (0 = unlimited). Results use bd's default order.
// Pass IncludeClosed to include closed beads.
func (s *BdStore) ListByMetadata(filters map[string]string, limit int, opts ...QueryOpt) ([]Bead, error) {
	return s.List(ListQuery{
		Metadata:      filters,
		Limit:         limit,
		IncludeClosed: HasOpt(opts, IncludeClosed),
		Sort:          SortCreatedDesc,
		TierMode:      TierModeFromOpts(opts),
	})
}

// Children returns beads whose ParentID matches the given ID. Pass
// IncludeClosed to include closed children.
func (s *BdStore) Children(parentID string, opts ...QueryOpt) ([]Bead, error) {
	return s.List(ListQuery{
		ParentID:      parentID,
		IncludeClosed: HasOpt(opts, IncludeClosed),
		Sort:          SortCreatedAsc,
	})
}

// Ready returns open ready beads via bd ready, including ephemeral rows for
// wisp-aware tier modes.
func (s *BdStore) Ready(query ...ReadyQuery) ([]Bead, error) {
	q := readyQueryFromArgs(query)
	includeEphemeral := q.TierMode == TierBoth || q.TierMode == TierWisps
	args := bdReadyArgs(q, includeEphemeral)
	out, err := s.runBDTransientRead(args...)
	if err != nil {
		return nil, fmt.Errorf("bd ready: %w", err)
	}
	issues, parseErr := parseIssuesTolerant(extractJSON(out))
	// Same latch as List, and for the same reason: the tier, assignee and limit
	// filters below can empty a frontier bd answered with rows, and that says
	// nothing about which database answered.
	s.noteServerRows(len(issues))
	allBeads := make([]Bead, len(issues))
	for i := range issues {
		allBeads[i] = issues[i].toBead()
	}
	// Witness dependency-inlining from this store's own unfiltered rows too,
	// not just List()'s: the work-outcome veto below, like the cache, relies
	// on the same latch to decide whether candidates' own edges are
	// trustworthy.
	s.noteInlineDependencyProjection(issues, allBeads)
	candidates := make([]Bead, 0, len(issues))
	now := time.Now().UTC()
	for _, bead := range allBeads {
		if !IsReadyCandidateForTier(bead, now, q.TierMode) {
			continue
		}
		if q.Assignee != "" && bead.Assignee != q.Assignee {
			continue
		}
		// The advisory predicates are not sent to bd (bdReadyArgs), so they
		// are applied here, before the limit, and a drop is not a server
		// defect to report.
		if !readyPushedPredicatesMatch(bead, q.Unassigned, q.MetadataEquals) {
			continue
		}
		candidates = append(candidates, bead)
	}
	// The gc.work_outcome=blocked veto, before the limit. Each candidate is
	// judged with what its own row says about its edges: rows vouch on bd's own
	// Dolt engine (listingScopeCarriesEdges) or once this store has seen its
	// listing carry edges inline (listIncludesCompleteDependencies), and every
	// other candidate's edges are read (withholdByWorkOutcome). This is the
	// judgement `gc hook --claim` applies to the rows its work query printed.
	// A candidate whose verdict could not be read is withheld, and only it: the
	// rest are served with a partial result.
	rows := listingRowsFrom(issues, s.listingScopeCarriesEdges() || s.listIncludesCompleteDependencies())
	result, unjudgedErr := s.withholdByWorkOutcome(candidates, rows)
	if unjudgedErr != nil {
		unjudgedErr = fmt.Errorf("checking blocking dependency outcomes: %w", unjudgedErr)
	}
	if q.Limit > 0 && len(result) > q.Limit {
		result = result[:q.Limit]
	}
	if incomplete := errors.Join(parseErr, unjudgedErr); incomplete != nil {
		if len(result) == 0 {
			return nil, fmt.Errorf("bd ready: %w", incomplete)
		}
		return result, &PartialResultError{Op: "bd ready", Err: incomplete}
	}
	if len(result) == 0 && readyReadIsWholeFrontier(q) {
		s.noticeIfStoreCannotSeeItsLedger("bd ready")
	}
	return result, nil
}

// filterReadyByWorkOutcome removes candidates whose blocking dependencies are
// closed but recorded gc.work_outcome=blocked. bd's own "bd ready" answer only
// checks status==closed, so it does not know that a blocked-outcome close
// should not satisfy a blocking dependency.
//
// This is a NARROW override on top of an already-authoritative verdict, not
// a from-scratch recompute of blocking status: candidates arrived here
// because bd's own "bd ready" already decided they are not blocked, and bd's
// gating can be more nuanced than a flat "target must be closed" check (e.g.
// a waits-for gate that opens through bd-native state independent of the
// target's status — see bdReadyDisagreementLedger's bd-gate-open). So this
// only vetoes a candidate when a blocking dependency IS closed (satisfying
// bd's own check) yet recorded gc.work_outcome=blocked, a signal bd's binary
// cannot see. It never re-blocks on a dependency bd already looked at and
// offered the candidate despite — that would silently override bd's answer
// instead of narrowly extending it. DependencySatisfied (the canonical rule)
// is for stores with no prior bd verdict to layer onto; it is deliberately
// NOT reused here for that reason. Ready's own veto (withholdByWorkOutcome)
// is the same override.
//
// This one is the cache's (vetoReadyProjectionWorkOutcomes), over rows the
// cache holds, which carry no testimony of their own about their edges. Their
// Dependencies field is used once this store has witnessed bd projecting
// complete dependency data inline onto list/ready rows
// (listIncludesCompleteDependencies), at zero extra subprocess cost. Otherwise
// this check is skipped: candidates pass through unfiltered rather than paying
// for an extra "bd dep list" subprocess call. That is safe because the same
// witness is what the cache's readiness answers need (depsComplete), so
// without it the cache declines every readiness read and takes the live Ready,
// which judges every candidate. A ledger with no dependencies at all (a common
// case) can never become witnessed, and forcing a live fetch in that case would
// defeat the whole point of the witnessing mechanism (see bdstore_inline_deps.go's
// "adds ZERO subprocesses" design note and TestCachingStoreBdPrimeAndReconcileSkipFullDepScan,
// which pins the zero-dep-scan invariant this fallback used to violate). A
// candidate whose blockers could not be read fails the whole filter: the
// projection's cycle keeps its rows without the column (ga-2h0q6q).
//
// The blocker-status lookup itself (blockerStatuses) still costs a real
// subprocess call, unlike the dependency edges above — but a targeted one:
// see blockerStatuses for why this must never go through List/bd list
// (ga-ntr7gn).
func (s *BdStore) filterReadyByWorkOutcome(candidates []Bead) ([]Bead, error) {
	if len(candidates) == 0 {
		return candidates, nil
	}
	if !s.listIncludesCompleteDependencies() {
		return candidates, nil
	}
	depsByID := make(map[string][]Dep, len(candidates))
	for _, c := range candidates {
		depsByID[c.ID] = c.Dependencies
	}
	vetoedBy, unjudged := s.workOutcomeJudgement(depsByID)
	if err := firstWorkOutcomeError(unjudged); err != nil {
		return nil, err
	}
	if len(vetoedBy) == 0 {
		return candidates, nil
	}
	result := make([]Bead, 0, len(candidates))
	for _, c := range candidates {
		if _, vetoed := vetoedBy[c.ID]; !vetoed {
			result = append(result, c)
		}
	}
	return result, nil
}

// firstWorkOutcomeError is the error of the lowest id in unjudged, or nil.
func firstWorkOutcomeError(unjudged map[string]error) error {
	ids := make([]string, 0, len(unjudged))
	for id := range unjudged {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		return unjudged[id]
	}
	return nil
}

// workOutcomeJudgement is the gc.work_outcome=blocked veto itself, shared by
// filterReadyByWorkOutcome and ReadyWorkOutcomeVerdicts. Given each
// candidate's dependency edges, it maps every candidate the veto withholds to
// the first blocker, in its edge order, that withholds it: a dependency of a
// ready-blocking type (IsReadyBlockingDependencyType: blocks, waits-for and
// conditional-blocks alike) whose target is closed with the readiness work
// outcome blocked (ReadinessWorkOutcome). The judged edges' targets cost one
// blocker lookup (blockerStatuses) for every candidate together, and
// none when no candidate has a judged edge.
//
// A candidate is left unjudged, with why, when the lookup could not confirm a
// blocker of one of its judged edges and no confirmed blocker withholds it; a
// lookup that failed outright leaves every candidate with a judged edge
// unjudged. A candidate with no judged edge is never unjudged.
//
// A ':'-holding target whose bd prefix is not its dependent's
// (BlockingTargetIsExternalLiteral: an "external:" ref, or a typed literal
// such as "discovered-from:<id>" stored as a blocks target) is one bd
// files as external and never blocks on, so bd's verdict never judged it
// closed and the veto has nothing to extend. It is not looked up, and
// vetoes nothing, as an absent blocker vetoes nothing: sent to bd show it
// would read as absent at best, and at worst fail the whole lookup, and
// with it every Ready, on each read. A same-prefix target is looked up
// whatever it holds: bd accepts an explicit id with a ':'. A target holding
// '/' or '@' (isBdIDOperand) gets the same treatment from the lookup, which
// never hands it to bd show.
func (s *BdStore) workOutcomeJudgement(depsByID map[string][]Dep) (withheld map[string]string, unjudged map[string]error) {
	judged := func(dependentID string, d Dep) bool {
		return IsReadyBlockingDependencyType(d.Type) && !BlockingTargetIsExternalLiteral(dependentID, d.DependsOnID)
	}
	blockerIDSet := make(map[string]bool)
	for id, deps := range depsByID {
		for _, d := range deps {
			if judged(id, d) {
				blockerIDSet[d.DependsOnID] = true
			}
		}
	}
	withheld, unjudged = map[string]string{}, map[string]error{}
	if len(blockerIDSet) == 0 {
		return withheld, unjudged
	}
	blockerIDs := make([]string, 0, len(blockerIDSet))
	for id := range blockerIDSet {
		blockerIDs = append(blockerIDs, id)
	}
	slices.Sort(blockerIDs)
	statusByID, workOutcomeByID, unread, err := s.blockerStatuses(blockerIDs)
	if err != nil {
		err = fmt.Errorf("checking blocking dependency outcomes: fetching blockers: %w", err)
	}
	for id, deps := range depsByID {
		var pending error
		for _, d := range deps {
			if !judged(id, d) {
				continue
			}
			if err != nil {
				pending = err
				break
			}
			if statusByID[d.DependsOnID] == "closed" && workOutcomeByID[d.DependsOnID] == beadmeta.WorkOutcomeBlocked {
				withheld[id] = d.DependsOnID
				pending = nil
				break
			}
			if failure := unread[d.DependsOnID]; failure != nil && pending == nil {
				pending = fmt.Errorf("checking blocking dependency outcomes: blocker %s: %w", d.DependsOnID, failure)
			}
		}
		if pending != nil {
			unjudged[id] = pending
		}
	}
	return withheld, unjudged
}

// blockerStatuses looks up status and gc.work_outcome for ids via a single
// batched "bd show" call, the same command Get uses for one ID at a time.
// This must not go through List: List filters IDs Go-side only (see
// bdListRequiresClientLimit), so an IDs-filtered List fetches unbounded — here
// "every closed bead in both tiers of the whole ledger", once per federated
// leg with a blocking dependency — and that dominated gc ready's wall clock
// (ga-ntr7gn). bd show resolves exactly the requested IDs instead, in one call.
//
// bd show only queries the issues table, so a blocking dependency on a
// wisp/ephemeral-tier bead is never in its reply. Nor is an omitted ID
// evidence that the issues table lacks it: bd show skips an ID whose own fetch
// failed (printing the error to stderr) and still exits 0 when any other ID
// resolves, and a failure carrying only bd's not-found envelope (a remote bd
// serve, or a lookup that failed against Dolt; see isBdNotFoundEnvelope) proves
// nothing either. Every ID bd show did not return is therefore confirmed with
// the unqualified exact-ID bd query bdShowMissError uses, which covers
// issues-table omissions. That form is not relied on to reach the wisp tier:
// an ID it does not return is confirmed again with the explicit
// "ephemeral=true AND id=…" clause getEphemeralByID uses. Both quote the ID,
// so they also reach the dotted child IDs molecule steps carry ("ga-abc.1").
// Two or more such IDs are confirmed together, by the same two queries with
// their clauses OR'd (confirmBlockersTogether), so a lookup costs at most two
// confirmation requests however many blockers bd show left out; a bd that
// refuses the OR'd clause has each ID confirmed on its own as before.
// Only a bead-level miss from both queries (isBdNoIssueMatch,
// isBdBeadNotFound, or on the wisp leg isBdQueryUnsupported) or an empty
// result counts as absent, and a blocker absent from both tiers is the
// no-evidence-of-blocking degrade filterReadyByWorkOutcome documents. A lookup
// that failed proves nothing about the blocker, and serving the dependent on
// it would fail the gc.work_outcome=blocked veto open. So unread names each
// blocker whose own lookup failed, with why: an ID no exact query can carry
// (ErrWorkOutcomeUnjudgeable), a confirmation that failed for it (bd or its
// database unreachable, a query bd does not support, an undecodable reply), or
// a batched confirmation that failed for every blocker it named. err is a
// lookup that failed outright, bd show itself, which leaves every blocker
// unread. The veto then withholds exactly the candidates those failures leave
// unjudged (workOutcomeJudgement).
//
// The ids follow "--", so one that begins with "-" reaches bd as an argument,
// not as a flag. So unlike the other BdStore reads, this one does look up a
// blocker id starting with '-': after "--" bd reads it literally. A blocker id
// holding '/' or '@' (isBdIDOperand) is not looked up at all: bd 1.5's show
// reads it as a path or a revision pin even after "--", and refuses a "/"
// selector mixed with bd IDs, so one such edge would fail the whole lookup,
// and with it every Ready, on each read. It is absent and vetoes nothing, the
// treatment filterReadyByWorkOutcome gives a target bd files as external.
func (s *BdStore) blockerStatuses(ids []string) (statusByID, workOutcomeByID map[string]string, unread map[string]error, err error) {
	statusByID = make(map[string]string, len(ids))
	workOutcomeByID = make(map[string]string, len(ids))
	unread = make(map[string]error)
	found := make(map[string]bool, len(ids))

	// A blocker id bd 1.5 does not read as a bd ID is absent, never asked.
	operands := make([]string, 0, len(ids))
	for _, id := range ids {
		if isBdIDOperand(id) {
			operands = append(operands, id)
		}
	}
	ids = operands
	if len(ids) == 0 {
		return statusByID, workOutcomeByID, unread, nil
	}
	args := withBdIDs([]string{"show", "--json"}, ids...)
	out, showErr := s.runBDTransientRead(args...)
	switch {
	case showErr == nil:
		issues, parseErr := parseIssuesTolerant(extractJSON(out))
		if parseErr != nil {
			return nil, nil, nil, fmt.Errorf("bd show (blockers): %w", parseErr)
		}
		for _, issue := range issues {
			b := issue.toBead()
			statusByID[b.ID] = b.Status
			workOutcomeByID[b.ID] = ReadinessWorkOutcome(b.Metadata)
			found[b.ID] = true
		}
	case isBdBeadNotFound(showErr):
		// bd show resolved none of the requested IDs; each is confirmed below.
		// An infrastructure failure whose text merely says "not found" is not
		// this case: it takes the default arm.
	case isBdNotFoundEnvelope(out):
		// bd show resolved nothing, but the envelope alone does not prove the
		// issues table lacks these IDs; each is confirmed below.
	default:
		return nil, nil, nil, fmt.Errorf("bd show (blockers): %w", showErr)
	}

	record := func(b Bead) {
		statusByID[b.ID] = b.Status
		workOutcomeByID[b.ID] = ReadinessWorkOutcome(b.Metadata)
		found[b.ID] = true
	}
	var missing []string
	for _, id := range ids {
		if found[id] {
			continue
		}
		if !isExactIDQueryable(id) {
			unread[id] = fmt.Errorf("blocker %q cannot be looked up: no exact bd query can carry its ID: %w", id, ErrWorkOutcomeUnjudgeable)
			continue
		}
		missing = append(missing, id)
	}
	// Several blockers bd show left out are confirmed together, two requests
	// however many there are (confirmBlockersTogether). One keeps its own
	// exact queries below, as does a batch whose clause bd refuses.
	if len(missing) > 1 {
		confirmed, err := s.confirmBlockersTogether(missing)
		if err == nil {
			for _, b := range confirmed {
				record(b)
			}
			return statusByID, workOutcomeByID, unread, nil
		}
		if !errors.Is(err, errBlockerQueryBatchRefused) {
			for _, id := range missing {
				unread[id] = err
			}
			return statusByID, workOutcomeByID, unread, nil
		}
	}
	for _, id := range missing {
		// isExactIDQueryable admits only printable ASCII without '"' or '\',
		// which strconv.Quote leaves unescaped, so this is exactly id="<id>".
		quoted := strconv.Quote(id)
		b, ok, err := s.confirmBlocker(id, "id="+quoted, "bd query", false)
		if err != nil {
			unread[id] = err
			continue
		}
		if !ok {
			b, ok, err = s.confirmBlocker(id, "ephemeral=true AND id="+quoted, "bd query (wisp tier)", true)
			if err != nil {
				unread[id] = err
				continue
			}
			b.Ephemeral = true
		}
		if ok {
			record(b)
		}
	}
	return statusByID, workOutcomeByID, unread, nil
}

// confirmBlocker runs one exact-ID bd query leg of blockerStatuses for id
// with the given query clause and reports the row whose ID is id, if any. A
// bead-level miss (isBdNoIssueMatch, isBdBeadNotFound, and isBdQueryUnsupported
// when missUnsupported is set) or an empty result is a miss; any other failure,
// including an undecodable reply, is an error naming the blocker and leg.
func (s *BdStore) confirmBlocker(id, clause, leg string, missUnsupported bool) (Bead, bool, error) {
	out, err := s.runBDTransientRead("query", "--json", clause, "--all", "--limit", "1")
	if err != nil {
		if isBdNoIssueMatch(err) || isBdBeadNotFound(err) || (missUnsupported && isBdQueryUnsupported(err)) {
			return Bead{}, false, nil
		}
		return Bead{}, false, fmt.Errorf("confirming blocker %q: %s: %w", id, leg, err)
	}
	issues, parseErr := parseIssuesTolerant(extractJSON(out))
	if parseErr != nil {
		return Bead{}, false, fmt.Errorf("confirming blocker %q: %s: %w", id, leg, parseErr)
	}
	for _, issue := range issues {
		if b := issue.toBead(); b.ID == id {
			return b, true, nil
		}
	}
	return Bead{}, false, nil
}

func bdReadyArgs(q ReadyQuery, includeEphemeral bool) []string {
	args := []string{"ready", "--json"}
	if includeEphemeral {
		args = append(args, "--include-ephemeral")
	}
	if q.Assignee != "" {
		args = append(args, "--assignee", q.Assignee)
	}
	args = append(args, "--limit", "0")
	return args
}

// crossStoreDependencyError reports a non-nil error when issueID and
// dependsOnID carry different, well-formed bead-ID prefixes -- i.e. they
// belong to different stores. gc bd dep add has no cross-store dependency
// model: such a pair must fail loudly instead of silently no-oping.
//
// The parent-child short-circuit immediately below in DepAdd must stay ABOVE
// this guard: internal/molecule/molecule.go sets a step bead's ParentID to the
// foreign parent at create time, so the cross-store attaches in that file
// short-circuit on an already-matching ParentID and never reach here.
// Reordering the two blocks would refuse every cross-store molecule attach.
//
// This guard covers the DepAdd path only. Create still forwards b.Needs to
// bd create --deps without a prefix check, so the same logical cross-prefix
// edge is refused on one path and accepted on the other.
func (s *BdStore) crossStoreDependencyError(issueID, dependsOnID string) error {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(dependsOnID)), "external:") {
		return nil
	}
	sourcePrefix := beadIDPrefix(issueID)
	if sourcePrefix == "" {
		sourcePrefix = normalizeIDPrefix(s.idPrefix)
	}
	targetPrefix := beadIDPrefix(dependsOnID)
	if sourcePrefix == "" || targetPrefix == "" || sourcePrefix == targetPrefix {
		return nil
	}
	return fmt.Errorf("cross-store dependency: %s (store %q) cannot depend on %s (store %q): cross-store dependencies are not supported", issueID, sourcePrefix, dependsOnID, targetPrefix)
}

// DepAdd records a dependency via bd dep add.
func (s *BdStore) DepAdd(issueID, dependsOnID, depType string) error {
	if err := refuseNonBdIDs("adding dep", depEndpointIDs(issueID, dependsOnID)...); err != nil {
		return err
	}
	if depType == "parent-child" {
		bead, err := s.Get(issueID)
		if err == nil && bead.ParentID == dependsOnID {
			return nil
		}
	}
	if err := s.crossStoreDependencyError(issueID, dependsOnID); err != nil {
		return err
	}
	err := s.runBDTransientWrite(withBdIDs([]string{"dep", "add", "--type", depType}, issueID, dependsOnID)...)
	if err != nil {
		return fmt.Errorf("adding dep %s→%s: %w", issueID, dependsOnID, err)
	}
	return nil
}

// DepRemove removes a dependency via bd dep remove.
func (s *BdStore) DepRemove(issueID, dependsOnID string) error {
	if err := refuseNonBdIDs("removing dep", depEndpointIDs(issueID, dependsOnID)...); err != nil {
		return err
	}
	err := s.runBDTransientWrite(withBdIDs([]string{"dep", "remove"}, issueID, dependsOnID)...)
	if err != nil {
		return fmt.Errorf("removing dep %s→%s: %w", issueID, dependsOnID, err)
	}
	return nil
}

// depEndpointIDs returns the dependency endpoints bd dep add/remove resolves
// as bead ids: issueID always, and dependsOnID unless it is an "external:"
// reference, which bd stores as given.
func depEndpointIDs(issueID, dependsOnID string) []string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(dependsOnID)), "external:") {
		return []string{issueID}
	}
	return []string{issueID, dependsOnID}
}

// bdDepIssue is the JSON shape returned by bd dep list --json.
// It's a bdIssue with an added dependency_type field.
type bdDepIssue struct {
	bdIssue
	DepType string `json:"dependency_type"`
}

// DepList returns dependencies via bd dep list --json.
func (s *BdStore) DepList(id, direction string) ([]Dep, error) {
	if !IsBdIDSelector(id) {
		// BdStore never addresses it as a bead id: no edges, the answer below
		// gives a bead bd does not find.
		return nil, nil
	}
	args := []string{"dep", "list", "--json"}
	if direction == "up" {
		args = append(args, "--direction=up")
	}
	out, err := s.runBDTransientRead(withBdIDs(args, id)...)
	if err != nil {
		// Empty dep list may return error on some bd versions.
		if isBdNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("listing deps for %q: %w", id, err)
	}
	extracted := extractJSON(out)
	if len(extracted) == 0 || string(extracted) == "[]" {
		return nil, nil
	}
	var depIssues []bdDepIssue
	if err := json.Unmarshal(extracted, &depIssues); err != nil {
		return nil, fmt.Errorf("bd dep list: parsing JSON: %w", err)
	}
	result := make([]Dep, len(depIssues))
	for i, di := range depIssues {
		depType := di.DepType
		if depType == "" {
			depType = "blocks"
		}
		switch direction {
		case "up":
			// "up" query on id: returned issues depend on id.
			result[i] = Dep{IssueID: di.ID, DependsOnID: id, Type: depType}
		default:
			// "down" query on id: id depends on returned issues.
			result[i] = Dep{IssueID: id, DependsOnID: di.ID, Type: depType}
		}
	}
	return result, nil
}

// DepListBatch fetches "down" deps for multiple issue IDs in a single bd
// subprocess call. Returns a map from issue ID to its deps.
//
// The answer is bd's raw dependency records, for one anchor as for many, so an
// edge whose target has no row in this database — a dangling edge, or one to
// another store — is in it. bd picks its output shape by how many ids it is
// handed: several print the records, but one prints the depended-on beads'
// rows, a join that drops exactly those edges. A lone anchor is therefore
// named twice, which bd answers with the records shape (bd itself suggests
// `bd dep list <id> <id>` for the raw edges); a record that a repeated anchor
// yields twice is kept once. An anchor's edges never depend on how many
// anchors were asked about.
//
// Output that is not dependency records fails the read. bd before v1.3
// answers a multi-id call with the rows instead when its batched read fails or
// an anchor does not resolve; read as records those rows carry no anchor, and
// filing their edges under "" would report every anchor as edge-free.
//
// A backend that does not implement the read at all — the bd/Postgres backend
// answers `operation "IssueRelations" not supported by the postgres backend`
// (measured on maintainer-city, ga-7i7ts) — is reported with
// ErrDepListBatchUnsupported and no map, never as an empty map. An empty map
// reads to every caller as "these anchors have no edges": close ordering would
// drop its blockers and the scope-skip walk would see no dependencies. The
// sentinel sends each caller to its per-anchor reads, exactly as a wrapper
// without the batch does.
func (s *BdStore) DepListBatch(ids []string) (map[string][]Dep, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	// An anchor BdStore never addresses as a bead id reads as edge-free; bd
	// is asked about the rest.
	if ids = bdIDSelectors(ids); len(ids) == 0 {
		return make(map[string][]Dep), nil
	}
	anchors := ids
	if len(ids) == 1 {
		anchors = []string{ids[0], ids[0]}
	}
	out, err := s.runBDTransientRead(withBdIDs([]string{"dep", "list", "--json"}, anchors...)...)
	if err != nil {
		// No not-found mapping: anchors always name at least two ids, and bd's
		// multi-id dep list skips an id it cannot resolve (with a stderr
		// warning) rather than failing. A failure is the request failing, and
		// its text may still carry those warnings, so a not-found match on it
		// would read a refused request as "no anchor has edges".
		// Unsupported is checked first: a backend that does not implement
		// the read may say so inside a 5xx, and that answer must still take
		// the per-anchor fallback rather than read as a refusal.
		if isBdOperationUnsupported(err) {
			return nil, fmt.Errorf("batch dep list: %w: %w", ErrDepListBatchUnsupported, err)
		}
		if isBdRequestRefusal(err) {
			return nil, fmt.Errorf("batch dep list: %w: %w", ErrDepListBatchRefused, err)
		}
		return nil, fmt.Errorf("batch dep list: %w", err)
	}
	extracted := extractJSON(out)
	if len(extracted) == 0 || string(extracted) == "[]" {
		return make(map[string][]Dep), nil
	}
	// Batch bd dep list returns raw dependency records:
	// [{"issue_id":"ga-1","depends_on_id":"ga-2","type":"blocks"}, ...]
	var records []struct {
		IssueID     string `json:"issue_id"`
		DependsOnID string `json:"depends_on_id"`
		Type        string `json:"type"`
	}
	if err := json.Unmarshal(extracted, &records); err != nil {
		return nil, fmt.Errorf("batch dep list: parsing JSON: %w", err)
	}
	result := make(map[string][]Dep, len(ids))
	seen := make(map[Dep]bool, len(records))
	for _, r := range records {
		if r.IssueID == "" || r.DependsOnID == "" {
			return nil, errors.New("batch dep list: bd printed a row that is not a dependency record (no issue_id or depends_on_id)")
		}
		depType := r.Type
		if depType == "" {
			depType = "blocks"
		}
		dep := Dep{IssueID: r.IssueID, DependsOnID: r.DependsOnID, Type: depType}
		if seen[dep] {
			continue
		}
		seen[dep] = true
		result[r.IssueID] = append(result[r.IssueID], dep)
	}
	return result, nil
}

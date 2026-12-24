package runtimecontract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionexec "github.com/gastownhall/gascity/internal/runtime/exec"
	"github.com/gastownhall/gascity/internal/runtime/runtimecontract/privatecity"
)

// Options tune a conformance run. The zero value is CI-ready.
type Options struct {
	// SessionPrefix prefixes every session name the run creates, so a run
	// never collides with real sessions. Default: a unique generated prefix.
	SessionPrefix string
	// Command is sent in start configs; real backends need one that stays
	// alive across the round-trip. Default: "sleep 300".
	Command string
	// WorkDir is sent in start configs. Default: os.TempDir().
	WorkDir string
	// OpTimeout bounds each op invocation. Default: 30s.
	OpTimeout time.Duration
	// StartTimeout bounds the start op. Default: 120s.
	StartTimeout time.Duration

	// ownWorkDir is a fresh temp work dir Run created and must remove.
	ownWorkDir string

	// readWindow, when positive, stands in for OpTimeout as the cap on the
	// idle read window (opsPeekShows). Only this package's tests set it, to
	// shorten that window without also bounding the handshake and the ops
	// around it.
	readWindow time.Duration
}

func (o *Options) applyDefaults() {
	if o.SessionPrefix == "" {
		o.SessionPrefix = fmt.Sprintf("gc-rpp-conf-%d", time.Now().UnixNano())
	}
	if o.Command == "" {
		o.Command = "sleep 300"
	}
	// A fresh empty work dir, not the shared os.TempDir(): a runtime that
	// materializes the work_dir into the session must not be handed the whole
	// system temp tree (full of unrelated files, sockets, etc.).
	if o.WorkDir == "" {
		if d, err := os.MkdirTemp("", "gc-rpp-workdir-"); err == nil {
			o.WorkDir = d
			o.ownWorkDir = d
		} else {
			o.WorkDir = os.TempDir()
		}
	}
	if o.OpTimeout <= 0 {
		o.OpTimeout = 30 * time.Second
	}
	if o.StartTimeout <= 0 {
		o.StartTimeout = 120 * time.Second
	}
}

// Run validates the executable against the full conformance catalog and
// returns a per-requirement report. Every op runs in a city, as gc's own ops
// do: the inherited GC_EXEC_CITY_NAME and GC_EXEC_CITY_PATH when
// GC_EXEC_CITY_PATH is set, otherwise a private city removed when Run
// returns. Every private city the run makes, its own and its probes', is
// sent server-stop before it is removed when the executable declares
// server-lifecycle (a failed one is a Warning). It returns an error only
// when the run cannot start at all (executable not resolvable, or no
// private city can be made); contract violations are recorded as failed
// results, never as errors.
//
// Run emits exactly one [Result] per [Catalog] requirement, in catalog
// order (enforced by TestRunCoversEveryCatalogRequirement).
func Run(ctx context.Context, executable string, opts Options) (Report, error) {
	return run(ctx, executable, opts, nil)
}

// run is Run, probing only the requirements selected reports true for
// (every one when it is nil) and recording the rest as skipped.
func run(ctx context.Context, executable string, opts Options, selected func(Code) bool) (Report, error) {
	path, err := exec.LookPath(executable)
	if err != nil {
		return Report{}, fmt.Errorf("resolving executable %q: %w", executable, err)
	}
	opts.applyDefaults()
	if opts.ownWorkDir != "" {
		defer func() { _ = os.RemoveAll(opts.ownWorkDir) }()
	}
	r := &runner{path: path, opts: opts}
	report := Report{Executable: path}
	if !privatecity.Inherited() {
		city, removeCity, err := privatecity.New(privateCityPrefix)
		if err != nil {
			return Report{}, fmt.Errorf("running %s outside a city: %w", executable, err)
		}
		defer removeCity()
		r.city = city
	}

	// Resolve the handshake once; capability-gated probes consult it.
	report.Protocol = r.handshake(ctx)
	report.V2Missing = sessionexec.V2ProfileGaps(report.Protocol)

	for _, req := range catalog {
		if selected != nil && !selected(req.Code) {
			report.record(req, StatusSkip, "not selected")
			continue
		}
		probe, ok := probes[req.Code]
		if !ok {
			report.record(req, StatusFail, "no probe registered for this requirement (runtimecontract bug)")
			continue
		}
		status, detail := probe(ctx, r, report.Protocol)
		if status == StatusFail && advisory(req.Group) {
			detail = "advisory, does not gate v2_ready: " + detail
		}
		report.record(req, status, detail)
		if status == StatusFail && !advisory(req.Group) {
			report.V2Failed = append(report.V2Failed, req.Code)
		}
	}
	report.V2Ready = len(report.V2Missing) == 0 && len(report.V2Failed) == 0
	if r.city != nil {
		endServer(ctx, r, report.Protocol, nil)
	}
	report.Warnings = r.warnings
	return report, nil
}

// runner drives one executable across a conformance run.
type runner struct {
	path string
	opts Options
	// city is the env of the private city every op runs in; nil means every
	// op runs in the city the run inherited. An op's own city keys replace
	// it.
	city    []string
	counter int
	// warnings collect the run's Report.Warnings.
	warnings []string
}

// nextName returns a fresh, unique session name for a probe.
func (r *runner) nextName() string {
	r.counter++
	return fmt.Sprintf("%s-%d", r.opts.SessionPrefix, r.counter)
}

// outcome is one op invocation's observable result.
type outcome struct {
	stdout      string
	unsupported bool  // exit 2 — op not implemented
	err         error // any failure other than exit 2 (stderr included)
	exitCode    int   // the op's process exit code (0 on success; set for non-2 exit errors)
	// failedStdout is a failed op's raw stdout: an exit 80's outcome line
	// under input-outcome, untrimmed so gc's stdout cap reads on what the
	// pack printed (sessionexec.ReadExit80Outcome).
	failedStdout string
}

func (o outcome) ok() bool { return o.err == nil && !o.unsupported }

// op invokes the executable with the op timeout and no stdin. Ops that send
// a payload (start, and the metadata/signaling groups as they land) call
// opTimeout directly.
func (r *runner) op(ctx context.Context, args ...string) outcome {
	return r.opTimeout(ctx, r.opts.OpTimeout, nil, args...)
}

func (r *runner) opTimeout(ctx context.Context, timeout time.Duration, stdin []byte, args ...string) outcome {
	return r.opEnv(ctx, timeout, nil, stdin, args...)
}

// opEnv is opTimeout with the run's private city, then env, added to the
// executable's environment (GC_EXEC_CITY_PATH, GC_RPP_FAULT for the observe
// group). The last value of a key wins, so the city keys of a probe's own
// city replace the run's, while other keys, a fault among them, add to it.
func (r *runner) opEnv(ctx context.Context, timeout time.Duration, env []string, stdin []byte, args ...string) outcome {
	var cmdEnv []string
	if r.city != nil || env != nil {
		// Read before the op's deadline, so the read is not the op's. During
		// a native store open it is the environment as the open found it.
		cmdEnv = append(append(execenv.Environ(), r.city...), env...)
	}
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(opCtx, r.path, args...)
	cmd.Env = cmdEnv
	// Force pipe closure shortly after the deadline even when grandchild
	// processes hold them open: a conformance run reports a hang, not
	// inherits it.
	cmd.WaitDelay = 2 * time.Second

	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}

	err := cmd.Run()
	if err != nil {
		var exitErr *exec.ExitError
		isExit := errors.As(err, &exitErr)
		if isExit && exitErr.ExitCode() == 2 {
			return outcome{unsupported: true}
		}
		msg := strings.TrimSpace(stderr.String())
		switch {
		case ctx.Err() != nil:
			msg = strings.TrimSpace("canceled: " + msg)
		case errors.Is(opCtx.Err(), context.DeadlineExceeded):
			msg = strings.TrimSpace(fmt.Sprintf("timed out after %s %s", timeout, msg))
		case msg == "":
			msg = err.Error()
		}
		res := outcome{err: fmt.Errorf("%s: %s", strings.Join(args, " "), msg), failedStdout: stdout.String()}
		if isExit {
			res.exitCode = exitErr.ExitCode()
		}
		return res
	}
	return outcome{stdout: strings.TrimRight(stdout.String(), "\n")}
}

// start sends a start config for name and returns the raw outcome.
func (r *runner) start(ctx context.Context, name string) outcome {
	return r.startIn(ctx, nil, name)
}

// startIn is start with env added to the executable's environment (a
// city's GC_EXEC_CITY_NAME and GC_EXEC_CITY_PATH).
func (r *runner) startIn(ctx context.Context, env []string, name string) outcome {
	cfg, _ := json.Marshal(struct {
		WorkDir string `json:"work_dir,omitempty"`
		Command string `json:"command,omitempty"`
	}{WorkDir: r.opts.WorkDir, Command: r.opts.Command})
	return r.opEnv(ctx, r.opts.StartTimeout, env, cfg, "start", name)
}

func (r *runner) startCommand(ctx context.Context, name, command string) outcome {
	cfg, _ := json.Marshal(struct {
		WorkDir string `json:"work_dir,omitempty"`
		Command string `json:"command,omitempty"`
	}{WorkDir: r.opts.WorkDir, Command: command})
	return r.opTimeout(ctx, r.opts.StartTimeout, cfg, "start", name)
}

// provision sends a provision config for name and returns the raw outcome.
// provision mirrors start's payload but is the box-without-agent half of the
// un-weld: it creates a reachable box without launching the agent (exit 2 =
// the optional op is unimplemented). freshOnly marks the config fresh_only,
// as gc's fresh start (createFresh) sends it.
func (r *runner) provision(ctx context.Context, name string, freshOnly bool) outcome {
	cfg, _ := json.Marshal(struct {
		WorkDir   string `json:"work_dir,omitempty"`
		Command   string `json:"command,omitempty"`
		FreshOnly bool   `json:"fresh_only,omitempty"`
	}{WorkDir: r.opts.WorkDir, Command: r.opts.Command, FreshOnly: freshOnly})
	return r.opTimeout(ctx, r.opts.StartTimeout, cfg, "provision", name)
}

// stop stops name and returns the raw outcome.
func (r *runner) stop(ctx context.Context, name string) outcome {
	return r.op(ctx, "stop", name)
}

// isRunning runs is-running and returns the trimmed stdout plus outcome.
func (r *runner) isRunning(ctx context.Context, name string) outcome {
	return r.op(ctx, "is-running", name)
}

func (r *runner) peek(ctx context.Context, name string, lines int) outcome {
	return r.op(ctx, "peek", name, fmt.Sprint(lines))
}

// execOp runs a command in the box via the RPP exec op: the command rides
// stdin, combined output comes back on stdout, and the op's exit code is the
// command's exit code (exit 2 = exec unimplemented).
func (r *runner) execOp(ctx context.Context, name, command string) outcome {
	return r.opTimeout(ctx, r.opts.OpTimeout, []byte(command), "exec", name)
}

// handshake runs the protocol op and parses the result. Absent (exit 2) is
// the documented v0/no-capability floor.
func (r *runner) handshake(ctx context.Context) runtime.ProtocolInfo {
	res := r.op(ctx, "protocol")
	if res.unsupported || res.err != nil || strings.TrimSpace(res.stdout) == "" {
		return runtime.ProtocolInfo{}
	}
	var info runtime.ProtocolInfo
	if err := json.Unmarshal([]byte(res.stdout), &info); err != nil {
		return runtime.ProtocolInfo{}
	}
	return info
}

//go:build integration

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/shellquote"
	workertest "github.com/gastownhall/gascity/internal/worker/workertest"
	"github.com/gastownhall/gascity/test/tmuxtest"
)

// phase2RealTransportBound and phase2RealTransportMarkerBound gate a real
// tmux session start (ctx timeout, post-start file polling, and the
// StartElapsed proof below). WC-TRANSPORT-001 proves real transport
// delivery, not startup speed, so these are hang detectors, not latency
// assertions — reuse this package's existing hangBudget (ga-cv2tf0) rather
// than a bespoke deadline sized for an idle box. See
// TestPhase2RealTransportBoundsStayAHangDetector for the guard and
// TESTING.md's "Test deadline rule" for why a sub-floor fixed value here is
// a CI reliability defect, not just tightness.
const (
	phase2RealTransportBound       = hangBudget
	phase2RealTransportMarkerBound = hangBudget
)

func TestPhase2WorkerCoreRealTransportProof(t *testing.T) {
	tmuxtest.RequireTmux(t)
	reporter := newPhase2Reporter(t, "phase2-real-transport")

	for _, tc := range selectedPhase2ProviderCases(t) {
		tc := tc
		t.Run(string(tc.profileID), func(t *testing.T) {
			tp := resolvePhase2Template(t, tc)
			materialized := templateParamsToConfig(tp)
			reporter.Require(t, startupRuntimeConfigMaterializationResult(tc, tp, materialized))

			run := launchPhase2RealTransportSession(t, tc, materialized)
			reporter.Require(t, phase2RealTransportResult(tc, run))
		})
	}
}

// phase2ObservedNudgeText is the nudge TEXT a provider received, with the
// submit keystrokes stripped.
//
// This proof is about delivery of the configured nudge, not about how the
// carrier submits it. Since upstream #4706 a codex pane's submit sequence is
// Escape then Enter (nudgeSubmitKeySequences), so the ESC byte lands on the
// provider's stdin right behind the text and a whitespace-only trim leaves
// "nudge-codex\x1b" — a keystroke, not content. Strip the ASCII control bytes
// the submit sequence can contribute; a nudge body never legitimately carries a
// bare ESC.
func phase2ObservedNudgeText(observed string) string {
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(observed), "\x1b\r\n"))
}

type phase2RealTransportRun struct {
	Transport                string
	SocketName               string
	SessionName              string
	ProviderPath             string
	StartedPath              string
	InputPath                string
	SessionOriginPath        string
	StartupDeliveredPath     string
	StartupPromptPath        string
	AutonomousPath           string
	ErrorStage               string
	Error                    string
	ExpectedInput            string
	ObservedInput            string
	ExpectedSessionOrigin    string
	ObservedSessionOrigin    string
	ExpectedStartupDelivered string
	ObservedStartupDelivered string
	ExpectedStartupPrompt    string
	ObservedStartupPrompt    string
	ObservedProvider         string
	Started                  bool
	AutonomousStarted        bool
	RunningAfterInput        bool
	StartElapsed             time.Duration
}

func launchPhase2RealTransportSession(t *testing.T, tc phase2ProviderCase, materialized runtime.Config) phase2RealTransportRun {
	t.Helper()

	guard := tmuxtest.NewGuard(t)
	dir := t.TempDir()
	startedPath := filepath.Join(dir, "started.txt")
	providerPath := filepath.Join(dir, "provider.txt")
	inputPath := filepath.Join(dir, "input.txt")
	sessionOriginPath := filepath.Join(dir, "session-origin.txt")
	startupDeliveredPath := filepath.Join(dir, "startup-delivered.txt")
	startupPromptPath := filepath.Join(dir, "startup-prompt.txt")
	expectedPromptPath := filepath.Join(dir, "expected-startup-prompt.txt")
	autonomousPath := filepath.Join(dir, "autonomous.txt")
	stopPath := filepath.Join(dir, "stop.txt")
	sessionName := guard.SessionName("phase2-" + tc.family)
	expectedStartupPrompt, promptErr := singleShellArgValue(materialized.PromptSuffix)
	if promptErr != nil {
		return phase2RealTransportRun{
			Transport:                "tmux",
			SocketName:               guard.SocketName(),
			SessionName:              sessionName,
			ProviderPath:             providerPath,
			StartedPath:              startedPath,
			InputPath:                inputPath,
			SessionOriginPath:        sessionOriginPath,
			StartupDeliveredPath:     startupDeliveredPath,
			StartupPromptPath:        startupPromptPath,
			AutonomousPath:           autonomousPath,
			ErrorStage:               "prompt_suffix_parse",
			Error:                    promptErr.Error(),
			ExpectedInput:            materialized.Nudge,
			ExpectedSessionOrigin:    materialized.Env["GC_SESSION_ORIGIN"],
			ExpectedStartupDelivered: materialized.Env[startupPromptDeliveredEnv],
			ExpectedStartupPrompt:    expectedStartupPrompt,
		}
	}
	// A Codex session that launches with a prompt takes its nudge in that
	// prompt, so nothing is typed into the turn the prompt starts.
	expectedInput := materialized.Nudge
	if tc.family == "codex" && expectedStartupPrompt != "" && materialized.Nudge != "" {
		expectedStartupPrompt += "\n\n" + materialized.Nudge
		expectedInput = ""
	}
	if err := os.WriteFile(expectedPromptPath, []byte(expectedStartupPrompt), 0o644); err != nil {
		return phase2RealTransportRun{
			Transport:                "tmux",
			SocketName:               guard.SocketName(),
			SessionName:              sessionName,
			ProviderPath:             providerPath,
			StartedPath:              startedPath,
			InputPath:                inputPath,
			SessionOriginPath:        sessionOriginPath,
			StartupDeliveredPath:     startupDeliveredPath,
			StartupPromptPath:        startupPromptPath,
			AutonomousPath:           autonomousPath,
			ErrorStage:               "expected_prompt_write",
			Error:                    err.Error(),
			ExpectedInput:            expectedInput,
			ExpectedSessionOrigin:    materialized.Env["GC_SESSION_ORIGIN"],
			ExpectedStartupDelivered: materialized.Env[startupPromptDeliveredEnv],
			ExpectedStartupPrompt:    expectedStartupPrompt,
		}
	}

	sp, err := newSessionProviderForCityByName(nil, "", config.SessionConfig{
		Socket:             guard.SocketName(),
		SetupTimeout:       "3s",
		NudgeReadyTimeout:  "2s",
		NudgeRetryInterval: "50ms",
		NudgeLockTimeout:   "2s",
	}, guard.CityName(), dir)
	if err != nil {
		return phase2RealTransportRun{
			Transport:                "tmux",
			SocketName:               guard.SocketName(),
			SessionName:              sessionName,
			ProviderPath:             providerPath,
			StartedPath:              startedPath,
			InputPath:                inputPath,
			SessionOriginPath:        sessionOriginPath,
			StartupDeliveredPath:     startupDeliveredPath,
			StartupPromptPath:        startupPromptPath,
			AutonomousPath:           autonomousPath,
			ErrorStage:               "provider",
			Error:                    err.Error(),
			ExpectedInput:            expectedInput,
			ExpectedSessionOrigin:    materialized.Env["GC_SESSION_ORIGIN"],
			ExpectedStartupDelivered: materialized.Env[startupPromptDeliveredEnv],
			ExpectedStartupPrompt:    expectedStartupPrompt,
		}
	}

	t.Cleanup(func() {
		_ = os.WriteFile(stopPath, []byte("stop\n"), 0o644)
		_ = sp.Stop(sessionName)
	})

	script := strings.Join([]string{
		`set -eu`,
		`printf "%s\n" "$GC_PROVIDER" > "$GC_REAL_TRANSPORT_PROVIDER_PATH"`,
		`printf "%s" "${GC_SESSION_ORIGIN:-}" > "$GC_REAL_TRANSPORT_SESSION_ORIGIN_PATH"`,
		`printf "%s" "${GC_STARTUP_PROMPT_DELIVERED:-}" > "$GC_REAL_TRANSPORT_STARTUP_DELIVERED_PATH"`,
		`printf "started\n" > "$GC_REAL_TRANSPORT_STARTED_PATH"`,
		`case "${GC_REAL_TRANSPORT_STARTUP_PROMPT_SOURCE:-none}" in flag) printf "%s" "${1:-}" > "$GC_REAL_TRANSPORT_STARTUP_PROMPT_PATH" ;; arg) printf "%s" "$0" > "$GC_REAL_TRANSPORT_STARTUP_PROMPT_PATH" ;; *) : > "$GC_REAL_TRANSPORT_STARTUP_PROMPT_PATH" ;; esac`,
		`if cmp -s "$GC_REAL_TRANSPORT_STARTUP_PROMPT_PATH" "$GC_REAL_TRANSPORT_EXPECTED_PROMPT_PATH"; then printf "launch-prompt\n" > "$GC_REAL_TRANSPORT_AUTONOMOUS_PATH"; fi`,
		`: > "$GC_REAL_TRANSPORT_INPUT_PATH"`,
		`i=0; input_lines="${GC_REAL_TRANSPORT_INPUT_LINES:-1}"; while [ "$i" -lt "$input_lines" ]; do IFS= read -r line; if [ "$i" -gt 0 ]; then printf "\n" >> "$GC_REAL_TRANSPORT_INPUT_PATH"; fi; printf "%s" "$line" >> "$GC_REAL_TRANSPORT_INPUT_PATH"; i=$((i + 1)); done`,
		`while [ ! -f "$GC_REAL_TRANSPORT_STOP_PATH" ]; do sleep 0.05; done`,
	}, "; ")

	cfg := materialized
	cfg.WorkDir = dir
	cfg.Command = "sh -c " + shellquote.Quote(script)
	cfg.ReadyPromptPrefix = ""
	cfg.ReadyDelayMs = 100
	cfg.ProcessNames = nil
	cfg.EmitsPermissionWarning = false
	cfg.PreStart = nil
	cfg.SessionSetup = nil
	cfg.SessionSetupScript = ""
	cfg.SessionLive = nil
	cfg.Env = copyRuntimeEnv(materialized.Env)
	cfg.Env["GC_DIR"] = dir
	cfg.Env["GC_PROVIDER"] = tc.family
	cfg.Env["GC_REAL_TRANSPORT_PROVIDER_PATH"] = providerPath
	cfg.Env["GC_REAL_TRANSPORT_STARTED_PATH"] = startedPath
	cfg.Env["GC_REAL_TRANSPORT_INPUT_PATH"] = inputPath
	cfg.Env["GC_REAL_TRANSPORT_SESSION_ORIGIN_PATH"] = sessionOriginPath
	cfg.Env["GC_REAL_TRANSPORT_STARTUP_DELIVERED_PATH"] = startupDeliveredPath
	cfg.Env["GC_REAL_TRANSPORT_STARTUP_PROMPT_PATH"] = startupPromptPath
	cfg.Env["GC_REAL_TRANSPORT_EXPECTED_PROMPT_PATH"] = expectedPromptPath
	cfg.Env["GC_REAL_TRANSPORT_AUTONOMOUS_PATH"] = autonomousPath
	cfg.Env["GC_REAL_TRANSPORT_STOP_PATH"] = stopPath
	cfg.Env["GC_REAL_TRANSPORT_INPUT_LINES"] = strconv.Itoa(runtimeInputLineCount(expectedInput))
	if cfg.PromptFlag != "" {
		cfg.Env["GC_REAL_TRANSPORT_STARTUP_PROMPT_SOURCE"] = "flag"
	} else if cfg.PromptSuffix != "" {
		cfg.Env["GC_REAL_TRANSPORT_STARTUP_PROMPT_SOURCE"] = "arg"
	}

	ctx, cancel := context.WithTimeout(context.Background(), phase2RealTransportBound)
	defer cancel()

	start := time.Now()
	if err := sp.Start(ctx, sessionName, cfg); err != nil {
		return phase2RealTransportRun{
			Transport:                "tmux",
			SocketName:               guard.SocketName(),
			SessionName:              sessionName,
			ProviderPath:             providerPath,
			StartedPath:              startedPath,
			InputPath:                inputPath,
			SessionOriginPath:        sessionOriginPath,
			StartupDeliveredPath:     startupDeliveredPath,
			StartupPromptPath:        startupPromptPath,
			AutonomousPath:           autonomousPath,
			ErrorStage:               "start",
			Error:                    err.Error(),
			ExpectedInput:            expectedInput,
			ExpectedSessionOrigin:    materialized.Env["GC_SESSION_ORIGIN"],
			ExpectedStartupDelivered: materialized.Env[startupPromptDeliveredEnv],
			ExpectedStartupPrompt:    expectedStartupPrompt,
			StartElapsed:             time.Since(start),
		}
	}
	startElapsed := time.Since(start)

	observedStartupPrompt, startupPromptErr := waitForPhase2FileText(startupPromptPath, phase2RealTransportBound)
	autonomousStarted := waitForPhase2FileExists(autonomousPath, phase2RealTransportMarkerBound)
	observedInput, inputErr := waitForPhase2FileText(inputPath, phase2RealTransportBound)
	observedProvider, providerErr := waitForPhase2FileText(providerPath, phase2RealTransportBound)
	observedSessionOrigin, sessionOriginErr := waitForPhase2FileText(sessionOriginPath, phase2RealTransportBound)
	observedStartupDelivered, startupDeliveredErr := waitForPhase2FileText(startupDeliveredPath, phase2RealTransportBound)
	_, startedErr := os.Stat(startedPath)

	errorStage := ""
	errorDetail := ""
	switch {
	case startupPromptErr != nil:
		errorStage = "startup_prompt_wait"
		errorDetail = startupPromptErr.Error()
	case inputErr != nil:
		errorStage = "input_wait"
		errorDetail = inputErr.Error()
	case providerErr != nil:
		errorStage = "provider_marker_wait"
		errorDetail = providerErr.Error()
	case sessionOriginErr != nil:
		errorStage = "session_origin_wait"
		errorDetail = sessionOriginErr.Error()
	case startupDeliveredErr != nil:
		errorStage = "startup_delivered_wait"
		errorDetail = startupDeliveredErr.Error()
	}

	return phase2RealTransportRun{
		Transport:                "tmux",
		SocketName:               guard.SocketName(),
		SessionName:              sessionName,
		ProviderPath:             providerPath,
		StartedPath:              startedPath,
		InputPath:                inputPath,
		SessionOriginPath:        sessionOriginPath,
		StartupDeliveredPath:     startupDeliveredPath,
		StartupPromptPath:        startupPromptPath,
		AutonomousPath:           autonomousPath,
		ErrorStage:               errorStage,
		Error:                    errorDetail,
		ExpectedInput:            expectedInput,
		ObservedInput:            phase2ObservedNudgeText(observedInput),
		ExpectedSessionOrigin:    materialized.Env["GC_SESSION_ORIGIN"],
		ObservedSessionOrigin:    strings.TrimSpace(observedSessionOrigin),
		ExpectedStartupDelivered: materialized.Env[startupPromptDeliveredEnv],
		ObservedStartupDelivered: strings.TrimSpace(observedStartupDelivered),
		ExpectedStartupPrompt:    expectedStartupPrompt,
		ObservedStartupPrompt:    observedStartupPrompt,
		ObservedProvider:         strings.TrimSpace(observedProvider),
		Started:                  startedErr == nil,
		AutonomousStarted:        autonomousStarted,
		RunningAfterInput:        sp.IsRunning(sessionName),
		StartElapsed:             startElapsed,
	}
}

func runtimeInputLineCount(input string) int {
	if input == "" {
		return 0
	}
	return strings.Count(input, "\n") + 1
}

func phase2RealTransportResult(tc phase2ProviderCase, run phase2RealTransportRun) workertest.Result {
	evidence := map[string]string{
		"family":                     tc.family,
		"profile":                    string(tc.profileID),
		"transport":                  run.Transport,
		"socket_name":                run.SocketName,
		"session_name":               run.SessionName,
		"started_path":               run.StartedPath,
		"provider_path":              run.ProviderPath,
		"input_path":                 run.InputPath,
		"session_origin_path":        run.SessionOriginPath,
		"startup_delivered_path":     run.StartupDeliveredPath,
		"startup_prompt_path":        run.StartupPromptPath,
		"autonomous_path":            run.AutonomousPath,
		"error_stage":                run.ErrorStage,
		"error":                      run.Error,
		"expected_input":             run.ExpectedInput,
		"observed_input":             run.ObservedInput,
		"expected_session_origin":    run.ExpectedSessionOrigin,
		"observed_session_origin":    run.ObservedSessionOrigin,
		"expected_startup_delivered": run.ExpectedStartupDelivered,
		"observed_startup_delivered": run.ObservedStartupDelivered,
		"expected_startup_prompt":    run.ExpectedStartupPrompt,
		"observed_startup_prompt":    run.ObservedStartupPrompt,
		"observed_provider":          run.ObservedProvider,
		"autonomous_started":         fmt.Sprintf("%t", run.AutonomousStarted),
		"running_after_input":        fmt.Sprintf("%t", run.RunningAfterInput),
		"start_elapsed":              run.StartElapsed.String(),
	}
	switch {
	case run.ErrorStage != "":
		return workertest.Fail(tc.profileID, workertest.RequirementRealTransportProof,
			fmt.Sprintf("%s failed: %s", run.ErrorStage, run.Error)).WithEvidence(evidence)
	case run.Transport != "tmux":
		return workertest.Fail(tc.profileID, workertest.RequirementRealTransportProof,
			fmt.Sprintf("transport = %q, want tmux", run.Transport)).WithEvidence(evidence)
	case !run.Started:
		return workertest.Fail(tc.profileID, workertest.RequirementRealTransportProof,
			"production runtime launch did not execute the started marker").WithEvidence(evidence)
	case run.ObservedProvider != tc.family:
		return workertest.Fail(tc.profileID, workertest.RequirementRealTransportProof,
			fmt.Sprintf("GC_PROVIDER = %q, want %q", run.ObservedProvider, tc.family)).WithEvidence(evidence)
	case run.ExpectedSessionOrigin != "" && run.ObservedSessionOrigin != run.ExpectedSessionOrigin:
		return workertest.Fail(tc.profileID, workertest.RequirementRealTransportProof,
			fmt.Sprintf("GC_SESSION_ORIGIN = %q, want %q", run.ObservedSessionOrigin, run.ExpectedSessionOrigin)).WithEvidence(evidence)
	case run.ExpectedStartupDelivered != "" && run.ObservedStartupDelivered != run.ExpectedStartupDelivered:
		return workertest.Fail(tc.profileID, workertest.RequirementRealTransportProof,
			fmt.Sprintf("%s = %q, want %q", startupPromptDeliveredEnv, run.ObservedStartupDelivered, run.ExpectedStartupDelivered)).WithEvidence(evidence)
	case run.ObservedStartupPrompt != run.ExpectedStartupPrompt:
		return workertest.Fail(tc.profileID, workertest.RequirementRealTransportProof,
			fmt.Sprintf("startup prompt = %q, want %q", run.ObservedStartupPrompt, run.ExpectedStartupPrompt)).WithEvidence(evidence)
	case !run.AutonomousStarted:
		return workertest.Fail(tc.profileID, workertest.RequirementRealTransportProof,
			"command-line startup prompt did not match expected payload before nudge").WithEvidence(evidence)
	case run.ObservedInput != run.ExpectedInput:
		return workertest.Fail(tc.profileID, workertest.RequirementRealTransportProof,
			fmt.Sprintf("nudge input = %q, want %q", run.ObservedInput, run.ExpectedInput)).WithEvidence(evidence)
	case !run.RunningAfterInput:
		return workertest.Fail(tc.profileID, workertest.RequirementRealTransportProof,
			"session was not running after initial input delivery").WithEvidence(evidence)
	case run.StartElapsed > phase2RealTransportBound:
		return workertest.Fail(tc.profileID, workertest.RequirementRealTransportProof,
			fmt.Sprintf("startup elapsed = %s, want <= %s", run.StartElapsed, phase2RealTransportBound)).WithEvidence(evidence)
	default:
		return workertest.Pass(tc.profileID, workertest.RequirementRealTransportProof,
			"production tmux runtime launched and delivered the startup prompt and nudge deterministically").WithEvidence(evidence)
	}
}

func copyRuntimeEnv(input map[string]string) map[string]string {
	out := make(map[string]string, len(input)+6)
	for key, value := range input {
		out[key] = value
	}
	return out
}

func waitForPhase2FileText(path string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil {
			return string(data), nil
		}
		lastErr = err
		time.Sleep(25 * time.Millisecond)
	}
	return "", fmt.Errorf("timed out waiting for %s: %w", path, lastErr)
}

func waitForPhase2FileExists(path string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return false
}

//go:build unix

package core

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestCoreWorkerPromptsEscalateToConfiguredRecipient runs each core worker
// prompt's shipped BLOCKED command against a fake gc and pins that it mails
// $GC_ESCALATION_RECIPIENT with --notify, as escalate.sh does, so a
// configured triage agent is woken instead of the mail landing in the
// sessionless human inbox. Unset and empty both fall back to human, for which
// --notify is a no-op. The section must not leave the recipient to the
// model's judgment or hide the command behind a template action.
func TestCoreWorkerPromptsEscalateToConfiguredRecipient(t *testing.T) {
	cases := []struct {
		name string
		env  []string
		want string
	}{
		{name: "set", env: []string{"GC_ESCALATION_RECIPIENT=triage-agent"}, want: "triage-agent"},
		{name: "qualified", env: []string{"GC_ESCALATION_RECIPIENT=myrig/triage"}, want: "myrig/triage"},
		{name: "spaces", env: []string{"GC_ESCALATION_RECIPIENT=ops desk"}, want: "ops desk"},
		{name: "unset", want: "human"},
		{name: "empty", env: []string{"GC_ESCALATION_RECIPIENT="}, want: "human"},
	}
	sections := make(map[string]string, len(coreWorkerPrompts))
	for _, path := range coreWorkerPrompts {
		t.Run(path, func(t *testing.T) {
			data, err := fs.ReadFile(PackFS, path)
			if err != nil {
				t.Fatalf("reading %s: %v", path, err)
			}
			section := promptSection(t, string(data), "Escalation")
			sections[path] = section
			for _, banned := range []string{"gc mail send human", "mail that instead", "coordinator", "{{"} {
				if strings.Contains(section, banned) {
					t.Errorf("Escalation section contains %q; routing must come from GC_ESCALATION_RECIPIENT and render verbatim:\n%s", banned, section)
				}
			}
			for _, want := range []string{"GC_ESCALATION_RECIPIENT", "`human`"} {
				if !strings.Contains(section, want) {
					t.Errorf("Escalation section does not name %q:\n%s", want, section)
				}
			}
			block := singleBashBlock(t, section)
			scriptPath := filepath.Join(t.TempDir(), "escalation-block.sh")
			if err := os.WriteFile(scriptPath, []byte(block), 0o644); err != nil {
				t.Fatalf("write escalation block: %v", err)
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					binDir, _ := fakeGCBin(t, `printf '%s\n' "$@" > "$ARGV_LOG"`)
					argvPath := filepath.Join(t.TempDir(), "argv")
					out, err := runPackScript(t, scriptPath, binDir, escalationEnvKeys,
						append(tc.env, "ARGV_LOG="+argvPath))
					if err != nil {
						t.Fatalf("escalation block failed: %v\n%s", err, out)
					}
					logged, err := os.ReadFile(argvPath)
					if err != nil {
						t.Fatalf("escalation block never ran gc: %v\n%s", err, out)
					}
					got := strings.Split(strings.TrimSuffix(string(logged), "\n"), "\n")
					want := []string{
						"mail", "send", tc.want, "--notify",
						"-s", "BLOCKED: Brief description", "-m", "Details of the issue",
					}
					if !reflect.DeepEqual(got, want) {
						t.Errorf("gc argv = %q, want %q", got, want)
					}
				})
			}
		})
	}
	// graph-worker.md is not a template and cannot share a fragment, so the
	// two copies are pinned identical to keep them from drifting.
	if first, second := sections[coreWorkerPrompts[0]], sections[coreWorkerPrompts[1]]; first != second {
		t.Errorf("Escalation sections differ:\n%s:\n%s\n%s:\n%s",
			coreWorkerPrompts[0], first, coreWorkerPrompts[1], second)
	}
}

// TestMolDoWorkClosesOnlyItsVerifiedClaimedStep runs the do-work step's close
// block in a session shell, where GC_BEAD_ID is never exported (issue #7991).
// The block must close the step `gc hook current --id-only` names once it has
// verified that step is this session's in-progress do-work step and not the
// work bead, and must exit non-zero, closing nothing, whenever it cannot.
func TestMolDoWorkClosesOnlyItsVerifiedClaimedStep(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	block := molDoWorkCloseStepBlock(t)
	scriptPath := filepath.Join(t.TempDir(), "close-step.sh")
	if err := os.WriteFile(scriptPath, []byte(block), 0o644); err != nil {
		t.Fatalf("write close-step block: %v", err)
	}
	good := closeStepCase{hookOut: "ga-step", convoy: closeStepConvoy, show: closeStepClaimed, wantClose: true}
	with := func(name string, edit func(*closeStepCase)) closeStepCase {
		c := good
		c.name = name
		edit(&c)
		return c
	}
	claimed := func(fields string) string {
		return `[{"id":"ga-step",` + fields + `}]`
	}
	cases := []closeStepCase{
		with("AC-1 assignee is the session id", func(*closeStepCase) {}),
		with("AC-1 assignee is the session name", func(c *closeStepCase) {
			c.show = claimed(`"status":"in_progress","assignee":"rig--polecat-1","metadata":{"gc.step_ref":"mol-do-work.do-work"}`)
		}),
		with("AC-1 assignee is the alias", func(c *closeStepCase) {
			c.env = []string{"GC_ALIAS=rig/polecat"}
			c.show = claimed(`"status":"in_progress","assignee":"rig/polecat","metadata":{"gc.step_ref":"mol-do-work.do-work"}`)
		}),
		with("AC-1 GC_BEAD_ID names another bead", func(c *closeStepCase) {
			c.env = []string{"GC_BEAD_ID=ga-other"}
		}),
		with("AC-1 bd show prints an object", func(c *closeStepCase) {
			c.show = strings.TrimSuffix(strings.TrimPrefix(closeStepClaimed, "["), "]")
		}),
		with("AC-2 hook current fails", func(c *closeStepCase) {
			c.hookOut, c.hookRC, c.wantClose = "", 1, false
		}),
		with("AC-2 hook current prints nothing", func(c *closeStepCase) {
			c.hookOut, c.wantClose = "", false
		}),
		with("AC-2 hook current prints nothing while GC_BEAD_ID is set", func(c *closeStepCase) {
			c.hookOut, c.wantClose = "", false
			c.env = []string{"GC_BEAD_ID=ga-step"}
		}),
		with("AC-3 step is closed", func(c *closeStepCase) {
			c.show, c.wantClose, c.wantNamed = claimed(`"status":"closed","assignee":"gcg-session-me","metadata":{"gc.step_ref":"mol-do-work.do-work"}`), false, "ga-step"
		}),
		with("AC-3 step is open", func(c *closeStepCase) {
			c.show, c.wantClose, c.wantNamed = claimed(`"status":"open","assignee":"gcg-session-me","metadata":{"gc.step_ref":"mol-do-work.do-work"}`), false, "ga-step"
		}),
		with("AC-3 step belongs to another session", func(c *closeStepCase) {
			c.show, c.wantClose, c.wantNamed = claimed(`"status":"in_progress","assignee":"gcg-session-other","metadata":{"gc.step_ref":"mol-do-work.do-work"}`), false, "ga-step"
		}),
		with("AC-3 step is unassigned and no alias is set", func(c *closeStepCase) {
			c.show, c.wantClose, c.wantNamed = claimed(`"status":"in_progress","assignee":"","metadata":{"gc.step_ref":"mol-do-work.do-work"}`), false, "ga-step"
		}),
		with("AC-3 step is the drain step", func(c *closeStepCase) {
			c.show, c.wantClose, c.wantNamed = claimed(`"status":"in_progress","assignee":"gcg-session-me","metadata":{"gc.step_ref":"mol-do-work.drain"}`), false, "ga-step"
		}),
		with("AC-3 step has no step ref", func(c *closeStepCase) {
			c.show, c.wantClose, c.wantNamed = claimed(`"status":"in_progress","assignee":"gcg-session-me","metadata":{}`), false, "ga-step"
		}),
		with("AC-3 step ref only ends in the do-work ref", func(c *closeStepCase) {
			c.show, c.wantClose, c.wantNamed = claimed(`"status":"in_progress","assignee":"gcg-session-me","metadata":{"gc.step_ref":"x.mol-do-work.do-work"}`), false, "ga-step"
		}),
		with("AC-3 hook names the work bead", func(c *closeStepCase) {
			c.hookOut, c.wantClose, c.wantNamed = "ga-work", false, "ga-work"
			c.show = `[{"id":"ga-work","status":"in_progress","assignee":"gcg-session-me","metadata":{"gc.step_ref":"mol-do-work.do-work"}}]`
		}),
		with("AC-4 convoy read fails", func(c *closeStepCase) {
			c.convoy, c.wantClose = "", false
		}),
		with("AC-4 convoy has two children", func(c *closeStepCase) {
			c.convoy, c.wantClose, c.wantNamed = `{"children":[{"id":"ga-work"},{"id":"ga-more"}]}`, false, "cv-1"
		}),
		with("AC-4 convoy has no children", func(c *closeStepCase) {
			c.convoy, c.wantClose, c.wantNamed = `{"children":[]}`, false, "cv-1"
		}),
		with("AC-4 bd show fails", func(c *closeStepCase) {
			c.show, c.wantClose = "", false
		}),
		with("AC-4 closing update fails", func(c *closeStepCase) {
			c.updateRC, c.wantClose = 1, false
		}),
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			binDir, logPath := fakeGCBin(t, tc.fakeGC())
			if err := os.WriteFile(logPath, nil, 0o644); err != nil {
				t.Fatalf("create gc log: %v", err)
			}
			env := append([]string{"GC_SESSION_ID=gcg-session-me", "GC_SESSION_NAME=rig--polecat-1"}, tc.env...)
			out, runErr := runPackScript(t, scriptPath, binDir, closeStepEnvKeys, env)
			data, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatalf("read gc log: %v", err)
			}
			logged := string(data)
			var updates []string
			for _, line := range strings.Split(logged, "\n") {
				if strings.HasPrefix(line, "gc bd update ") {
					updates = append(updates, line)
				}
			}
			if strings.Contains(logged, "ga-other") {
				t.Errorf("block named the GC_BEAD_ID bead ga-other:\n%s", logged)
			}
			if tc.wantClose {
				if runErr != nil {
					t.Fatalf("block failed: %v\noutput:\n%s\ngc calls:\n%s", runErr, out, logged)
				}
				want := []string{"gc bd update ga-step --set-metadata gc.outcome=pass --status=closed"}
				if strings.Join(updates, "\n") != strings.Join(want, "\n") {
					t.Fatalf("updates = %q, want %q\noutput:\n%s", updates, want, out)
				}
				return
			}
			if runErr == nil {
				t.Fatalf("block exited 0 without a verified claimed step\noutput:\n%s\ngc calls:\n%s", out, logged)
			}
			if tc.updateRC == 0 && len(updates) != 0 {
				t.Fatalf("block issued updates %q without a verified claimed step\noutput:\n%s", updates, out)
			}
			if strings.TrimSpace(out) == "" {
				t.Fatal("block failed without a diagnostic")
			}
			if !strings.Contains(out, tc.wantNamed) {
				t.Fatalf("diagnostic does not name %s:\n%s", tc.wantNamed, out)
			}
		})
	}
}

// molDoWorkDrainBlock is the drain step's bash block, as a session shell
// runs it.
func molDoWorkDrainBlock(t *testing.T) string {
	t.Helper()
	step := formulaStep(t, readFormula(t, "mol-do-work.toml"), "drain")
	open := strings.Index(step, "```bash\n")
	if open < 0 {
		t.Fatal("drain step has no bash block")
	}
	body := step[open+len("```bash\n"):]
	end := strings.Index(body, "```")
	if end < 0 {
		t.Fatal("drain bash block is unterminated")
	}
	return body[:end]
}

// Kills a drain that falls back on GC_TRIGGER_BEAD_ID: a shell that still
// carries a foreign id there (an older gc exported the frozen demand stamp)
// must never resolve, close or drain-ack through it. With no current claim
// the drain fails loudly; with one, it closes the claim's own drain step
// (gastownhall/gascity#5738).
func TestMolDoWorkDrainNeverFallsBackToTriggerBeadID(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	scriptPath := filepath.Join(t.TempDir(), "drain.sh")
	if err := os.WriteFile(scriptPath, []byte(molDoWorkDrainBlock(t)), 0o644); err != nil {
		t.Fatalf("write drain block: %v", err)
	}
	// Every read answers, so only the chain decides which bead is named.
	const fakeGC = `case "$*" in
"hook current --id-only") printf '%s\n' "$FAKE_HOOK_CURRENT" ;;
"bd show ga-foreign --json") printf '%s\n' '[{"id":"ga-foreign","status":"in_progress","metadata":{"gc.root_bead_id":"ga-foreign-root"}}]' ;;
"bd show ga-dowork --json") printf '%s\n' '[{"id":"ga-dowork","status":"closed","metadata":{"gc.step_ref":"mol-do-work.do-work","gc.root_bead_id":"ga-root"}}]' ;;
"ready --json --limit=2 --include-ephemeral --metadata-field gc.root_bead_id=ga-root "*) printf '%s\n' '[{"id":"ga-drain"}]' ;;
"ready --json --limit=2 --include-ephemeral --metadata-field gc.root_bead_id=ga-foreign-root "*) printf '%s\n' '[{"id":"ga-foreign-drain"}]' ;;
"bd update "*|"runtime drain-ack") ;;
*) echo "unexpected gc command: $*" >&2; exit 64 ;;
esac
`
	skip := map[string]struct{}{"GC_BEAD_ID": {}, "GC_TRIGGER_BEAD_ID": {}, "FAKE_HOOK_CURRENT": {}}
	for _, c := range []struct {
		name, hookCurrent string
		wantDrained       bool
	}{
		{"no current claim", "", false},
		{"current claim names the do-work step", "ga-dowork", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			binDir, logPath := fakeGCBin(t, fakeGC)
			if err := os.WriteFile(logPath, nil, 0o644); err != nil {
				t.Fatalf("create gc log: %v", err)
			}
			out, runErr := runPackScript(t, scriptPath, binDir, skip, []string{"GC_TRIGGER_BEAD_ID=ga-foreign", "FAKE_HOOK_CURRENT=" + c.hookCurrent})
			data, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatalf("read gc log: %v", err)
			}
			logged := string(data)
			if strings.Contains(logged, "ga-foreign") {
				t.Fatalf("drain consulted the foreign trigger id:\n%s\noutput:\n%s", logged, out)
			}
			if !c.wantDrained {
				if runErr == nil {
					t.Fatalf("drain exited 0 with no current claim\noutput:\n%s\ngc calls:\n%s", out, logged)
				}
				if !strings.Contains(out, "no startup bead id to fall back on") {
					t.Fatalf("diagnostic = %q, want the no-startup-bead failure", out)
				}
				if strings.Contains(logged, "gc bd update") || strings.Contains(logged, "gc runtime drain-ack") {
					t.Fatalf("drain closed or acked with no current claim:\n%s", logged)
				}
				return
			}
			if runErr != nil {
				t.Fatalf("drain failed: %v\noutput:\n%s\ngc calls:\n%s", runErr, out, logged)
			}
			for _, want := range []string{"gc bd update ga-drain --set-metadata gc.outcome=pass --status=closed", "gc runtime drain-ack"} {
				if !strings.Contains(logged, want) {
					t.Fatalf("gc calls missing %q:\n%s", want, logged)
				}
			}
		})
	}
}

// TestNotificationStatePersists runs each real notification script with jq and
// an isolated gc fake. Empty state must become a usable delivery ledger even
// on jq 1.6, whose -e accepts empty input.
func TestNotificationStatePersists(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available; notification scripts require it")
	}
	scripts := []struct {
		name, key, delivery string
		loudFailure         bool
	}{
		{"cascade-nudge-on-blocker-close", "ga-blk|ga-dep", "gc session nudge worker-1 ", false},
		{"nudge-on-route", "ga-job|worker-1", "gc session nudge worker-1 ", false},
		{"notify-on-human-gate-creation", "ga-gate", "gc mail send worker-1 ", true},
		{"renudge-stale-human-gates", "ga-gate", "gc mail send worker-1 ", true},
	}
	const fake = `
case "$1 $2 $3" in
  'rig list --json') printf '%s\n' '{"rigs":[]}' ;;
  'session list --json') printf '%s\n' '{"sessions":[]}' ;;
  'events --since 1h')
    [ "$NOTIFICATION_TEST_MODE" = no-input ] || printf '{"seq":%s,"type":"bead.updated","payload":{"id":"ga-job","metadata":{"gc.routed_to":"worker-1"}}}\n' "$NOTIFICATION_TEST_SEQ" ;;
  'events --type bead.closed')
    [ "$NOTIFICATION_TEST_MODE" = no-input ] || printf '%s\n' '{"type":"bead.closed","payload":{"bead":{"id":"ga-blk","status":"closed"}}}' ;;
  'events --type bead.created')
    [ "$NOTIFICATION_TEST_MODE" = no-input ] || printf '%s\n' '{"type":"bead.created","payload":{"bead":{"id":"ga-gate","issue_type":"gate"}}}' ;;
  'bd dep list')
    case "$4" in
      ga-blk) printf '%s\n' '[{"id":"ga-dep","status":"open","assignee":"worker-1"}]' ;;
      ga-dep) printf '%s\n' '[{"id":"ga-blk","status":"closed"}]' ;;
      *) exit 97 ;;
    esac ;;
  'ready --status open') printf '%s\n' '[]' ;;
  'bd gate list')
    if [ "$NOTIFICATION_TEST_MODE" = no-input ]; then
      printf '%s\n' '[]'
    else
      printf '%s\n' '[{"id":"ga-gate","status":"open","await_type":"human","created_at":"2020-01-01T00:00:00Z"}]'
    fi ;;
  'bd show ga-gate')
    printf '%s\n' '[{"id":"ga-gate","status":"open","await_type":"human","assignee":"worker-1","title":"Fixture gate"}]' ;;
  'session nudge worker-1'|'mail send worker-1')
    [ "$NOTIFICATION_TEST_MODE" != fail ] ;;
  *) printf 'unexpected gc call: %s\n' "$*" >&2; exit 97 ;;
esac
`
	// Drop inherited city, state and trace settings before using the fake gc.
	skipEnv := map[string]struct{}{"NOTIFICATION_TEST_MODE": {}, "NOTIFICATION_TEST_SEQ": {}}
	for _, entry := range os.Environ() {
		if key, _, ok := strings.Cut(entry, "="); ok && strings.HasPrefix(key, "GC_") {
			skipEnv[key] = struct{}{}
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, script := range scripts {
		t.Run(script.name, func(t *testing.T) {
			states := []struct {
				name, initial            string
				missing, retained, retry bool
			}{
				{name: "missing", missing: true},
				{name: "empty"},
				{name: "newlines", initial: "\n\n"},
				{name: "whitespace", initial: " \t\n"},
				{name: "malformed", initial: "{oops"},
				{name: "null", initial: "null"},
				{name: "array", initial: "[]"},
				{name: "scalar", initial: `"bad"`},
				{name: "populated", initial: `{"keep":"` + now + `"}`, retained: true},
				{name: "failed delivery retries", retry: true},
			}
			for _, state := range states {
				t.Run(state.name, func(t *testing.T) {
					binDir, logPath := fakeGCBin(t, fake)
					stateDir := t.TempDir()
					statePath := filepath.Join(stateDir, script.name+"-state.json")
					if !state.missing {
						if err := os.WriteFile(statePath, []byte(state.initial), 0o644); err != nil {
							t.Fatal(err)
						}
					}
					modes := []string{"normal", "normal", "no-input"}
					if state.retry {
						modes = []string{"fail", "normal", "normal", "no-input"}
					}
					for run, mode := range modes {
						out, err := runPackScript(t, "assets/scripts/"+script.name+".sh", binDir, skipEnv,
							[]string{
								"GC_PACK_STATE_DIR=" + stateDir, "NOTIFICATION_TEST_MODE=" + mode,
								"NOTIFICATION_TEST_SEQ=" + strconv.Itoa(run+1),
							})
						wantError := mode == "fail" && script.loudFailure
						if (err != nil) != wantError {
							t.Fatalf("run %d: error = %v, want error %v\n%s", run, err, wantError, out)
						}
						data, err := os.ReadFile(statePath)
						if err != nil {
							t.Fatal(err)
						}
						var ledger map[string]string
						if err := json.Unmarshal(data, &ledger); err != nil {
							t.Fatalf("invalid ledger: %v\n%s", err, data)
						}
						_, recorded := ledger[script.key]
						if recorded != (mode != "fail") {
							t.Fatalf("mode %s: recorded = %v\n%s", mode, recorded, data)
						}
						if recorded {
							if _, err := time.Parse(time.RFC3339, ledger[script.key]); err != nil {
								t.Fatalf("missing timestamp: %v\n%s", err, data)
							}
						}
						if state.retained && ledger["keep"] != now {
							t.Fatalf("unrelated entry changed: %s", data)
						}
						logged, err := os.ReadFile(logPath)
						if err != nil {
							t.Fatal(err)
						}
						wantAttempts := 1
						if state.retry && run > 0 {
							wantAttempts = 2
						}
						if count := strings.Count(string(logged), script.delivery); count != wantAttempts {
							t.Fatalf("run %d: attempts = %d, want %d\n%s", run, count, wantAttempts, logged)
						}
					}
				})
			}
		})
	}
}

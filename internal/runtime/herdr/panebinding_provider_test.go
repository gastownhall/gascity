package herdr

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// ── provider-level pane-binding behavior against a fake herdr 0.7.5 ──────────
//
// The fake herdr is a shell script modeling the ≥0.7.5 contract: `agent start`
// launches a supported kind into an existing shell pane and registers the
// name; the name exists only while the agent runs (state file "registered");
// raw commands are typed into the pane and never register anything. State
// files drive the scenario (registered / pane_gone / busy / name_taken /
// agent_blocked, plus the startup-delivery verdicts prompt_stalled /
// prompt_stalled_echo / prompt_times_out / prompt_blocked / prompt_not_ready_once /
// prompt_not_ready_always / prompt_not_ready_times and wait_times_out, and
// enter_rejects_not_ready for a turn typed ahead of the TUI, and
// marker_above_held_turn for a not-ready line drawn above a turn still in the
// box; hang for a herdr that never answers; and the startup-dialog screens of
// startup_dialogs_test.go), a "screen" file that `pane read` returns when no
// startup-dialog screen applies, and
// calls.log records every verb so
// tests can assert what was — and crucially was NOT — issued (the spawn storm
// was one placement per reconcile tick). Like herdr, an `agent wait` that does
// not name blocked holds while the agent is blocked on a dialog, until the
// caller's ctx ends it: a test that can put a blocked agent in front of such a
// wait gives Start a deadline.

var paneBindSession int64

// newFakeHerdrProvider builds a Provider whose client shells out to a fake
// herdr script. Returns the provider and the state dir.
func newFakeHerdrProvider(t *testing.T) (*Provider, string) {
	t.Helper()
	session := fmt.Sprintf("gctest-pb-%d-%d", os.Getpid(), atomic.AddInt64(&paneBindSession, 1))
	return newFakeHerdrProviderForSession(t, session)
}

// newFakeHerdrProviderForSession is newFakeHerdrProvider with caller-supplied
// session naming, for callers (e.g. kindpath_live_test.go) that must exercise
// their own generated names rather than this file's own sequence.
func newFakeHerdrProviderForSession(t *testing.T, session string) (*Provider, string) {
	t.Helper()
	state := t.TempDir()
	makeWaitHold(t, state)
	metaDir := t.TempDir()
	script := filepath.Join(t.TempDir(), "herdr")
	fake := `#!/bin/sh
STATE='` + state + `'
METADIR='` + metaDir + `'
shift 2
printf '%s\n' "$*" >> "$STATE/calls.log"
# hang: a herdr CLI that never answers, so it runs until it is killed.
if [ -e "$STATE/hang" ]; then exec sleep 3600; fi
# herdr ≥0.8.2 reads an agent on the untrusted trust dialog as blocked, unless
# the scenario has it read that dialog as idle (dialog_reads_idle).
blocked() { [ -e "$STATE/trust_dialog" ] && [ ! -e "$STATE/trusted" ] && [ ! -e "$STATE/dialog_reads_idle" ]; }
# Real herdr reports a failed verb as the bare envelope on stderr with a
# non-zero exit. prompt_error_stdout answers with the typed envelope on stdout
# instead, and prompt_error_decorated quotes the envelope inside diagnostic
# text ahead of a different error.
prompt_error() {
  if [ -e "$STATE/prompt_error_decorated" ]; then
    printf 'invalid argument: %s\n' "$1" >&2
    printf '%s\n' '{"error":{"code":"invalid_args","message":"invalid prompt argument"}}' >&2
    exit 1
  fi
  if [ -e "$STATE/prompt_error_stdout" ]; then
    printf '%s' "$1"
    return
  fi
  printf '%s' "$1" >&2
  exit 1
}
case "$1_$2" in
agent_get)
  if [ ! -e "$STATE/registered" ]; then
    printf '%s' '{"error":{"code":"agent_not_found","message":"agent target not found"}}'
  elif [ -e "$STATE/agent_blocked" ] || blocked; then
    printf '%s' '{"result":{"agent":{"name":"'"$3"'","pane_id":"%5","tab_id":"t1","workspace_id":"w1","agent_status":"blocked"}}}'
  else
    printf '%s' '{"result":{"agent":{"name":"'"$3"'","pane_id":"%5","tab_id":"t1","workspace_id":"w1","agent_status":"idle"}}}'
  fi ;;
agent_list)
  if [ -e "$STATE/agents.json" ]; then
    cat "$STATE/agents.json"
  else
    printf '%s' '{"result":{"agents":[]}}'
  fi ;;
agent_start)
  if [ -e "$STATE/name_taken" ]; then
    # A concurrent Start won the name and its agent is live: herdr rejects the
    # launch, agent get then resolves the live holder and its pane probes
    # busy, so resolveAgentNameTaken adopts instead of reaping.
    : > "$STATE/registered"
    : > "$STATE/busy"
    printf '%s' '{"error":{"code":"agent_name_taken","message":"agent name already registered"}}'
  elif [ -e "$STATE/pane_busy_once" ]; then
    # A fresh pane's shell can still be sourcing rc files when herdr's own
    # availability check runs: unlike agent_name_taken above, herdr reports
    # this by exiting non-zero with the error on stderr (an untyped shape —
    # ga-iwanrj). Fires once so the retry's second attempt lands below.
    rm -f "$STATE/pane_busy_once"
    echo '{"error":{"code":"agent_pane_busy","message":"agent target pane %5 is not an available shell"}}' >&2
    exit 1
  elif [ -e "$STATE/start_not_ready_unregistered" ]; then
    # agent_not_ready with no agent left registered on the pane.
    echo '{"error":{"code":"agent_not_ready","message":"agent '"$3"' is blocked during startup and is not ready for prompts"}}' >&2
    exit 1
  else
    : > "$STATE/agent_started"
    : > "$STATE/registered"
    if [ -e "$METADIR/$3/GC_SESSION_ID" ]; then : > "$STATE/meta_seeded_before_launch"; fi
    if [ -e "$METADIR/$3/GC_HERDR_PANE_ID" ]; then : > "$STATE/bound_before_launch"; fi
    if blocked; then
      # herdr ≥0.8.2: detection reads the new agent as blocked on its startup
      # dialog, so the launch exits 1 with agent_not_ready on stderr and the
      # agent stays registered on the pane.
      : > "$STATE/started_blocked"
      echo '{"error":{"code":"agent_not_ready","message":"agent '"$3"' is blocked during startup and is not ready for prompts"}}' >&2
      exit 1
    fi
    printf '%s' '{"result":{"agent":{"name":"'"$3"'","pane_id":"%5","tab_id":"t1","workspace_id":"w1","agent_status":"idle"}}}'
  fi ;;
agent_wait)
  if [ ! -e "$STATE/registered" ]; then
    printf '%s' '{"error":{"code":"agent_not_found","message":"agent target not found"}}'
  elif [ -e "$STATE/wait_times_out" ]; then
    printf '%s' '{"error":{"code":"timeout","message":"timed out waiting for agent status"}}'
  elif [ -e "$STATE/enter_rejects_not_ready" ] && case "$*" in *"--until idle"*) false ;; *) true ;; esac; then
    # The agent is idle from launch on and a rejected submit leaves it idle:
    # only the readiness wait settles.
    printf '%s' '{"error":{"code":"timeout","message":"timed out waiting for agent status"}}'
  elif [ -e "$STATE/marker_above_held_turn" ] && case "$*" in *"--until idle"*) false ;; *) true ;; esac; then
    # The turn never leaves the box: only the readiness wait settles.
    printf '%s' '{"error":{"code":"timeout","message":"timed out waiting for agent status"}}'
  elif [ -p "$STATE/agent_wait_entered" ]; then
    # A boot that never idles: tell the test the wait is in flight, then hold
    # it until the caller's ctx kills it. Builtins only, so no child outlives
    # the kill.
    printf x > "$STATE/agent_wait_entered"
    read -r held < "$STATE/agent_wait_entered"
  elif blocked; then
    # herdr matches only the states a wait names. A wait that does not name
    # blocked holds while the agent sits on its dialog, until its bound or the
    # caller's ctx ends it; Start's deadline is the shorter, so this holds
    # until the ctx kills it (nothing writes wait_hold).
    case "$*" in
      *"--until blocked"*)
        printf '%s' '{"result":{"agent":{"name":"'"$3"'","agent_status":"blocked"}}}' ;;
      *)
        read -r held < "$STATE/wait_hold" ;;
    esac
  else
    # late_trust_dialog: the agent idles at its prompt first and then draws
    # the trust dialog.
    if [ -e "$STATE/late_trust_dialog" ]; then : > "$STATE/trust_dialog"; fi
    printf '%s' '{"result":{"agent":{"name":"'"$3"'","agent_status":"idle"}}}'
  fi ;;
agent_prompt)
  if [ ! -e "$STATE/registered" ]; then
    printf '%s' '{"error":{"code":"agent_not_found","message":"agent target not found"}}'
  elif [ -e "$STATE/enter_rejects_not_ready" ] && [ ! -e "$STATE/rejected_on_enter" ]; then
    # Typed before the agent's TUI was up: nothing on screen changes.
    printf '%s' '{"error":{"code":"agent_prompt_stalled","message":"no state change observed after submission"}}'
  elif [ -e "$STATE/marker_above_held_turn" ]; then
    # The TUI comes up drawing a not-ready line from its resumed history above
    # a composer that still holds the typed turn, whose CR and Enters it lost:
    # no rejection, the turn is in the box. The file says when: 0 at the first
    # prompt's stall, N at the Nth Enter.
    printf '%s' "$4" > "$STATE/typed"
    if [ "$(cat "$STATE/marker_above_held_turn")" = 0 ] && [ ! -e "$STATE/held_turn_drawn" ]; then
      printf '%s\n%s%s\n' '` + fakeNotReadyLine + `' '` + fakeComposer + `' "$4" >> "$STATE/screen"
      : > "$STATE/held_turn_drawn"
    fi
    printf '%s' '{"error":{"code":"agent_prompt_stalled","message":"no state change observed after submission"}}'
  elif [ -e "$STATE/prompt_not_ready_once" ] || [ -e "$STATE/prompt_not_ready_always" ]; then
    # The agent consumed the submit, printed a not-ready line and stayed idle:
    # herdr sees the same unchanged state as a swallowed CR, but the input box
    # is empty. _once lets the next prompt through.
    rm -f "$STATE/prompt_not_ready_once"
    printf '%s' '` + fakeRejectedScreen + `' >> "$STATE/screen"
    printf '%s' '{"error":{"code":"agent_prompt_stalled","message":"no state change observed after submission"}}'
  elif [ -e "$STATE/prompt_not_ready_times" ] && [ "$(cat "$STATE/prompt_not_ready_times")" -gt 0 ]; then
    # Rejects as not ready as many times as the file says, then lets prompts
    # through: an agent that takes a while to become ready.
    echo $(( $(cat "$STATE/prompt_not_ready_times") - 1 )) > "$STATE/prompt_not_ready_times"
    printf '%s' '` + fakeRejectedScreen + `' >> "$STATE/screen"
    printf '%s' '{"error":{"code":"agent_prompt_stalled","message":"no state change observed after submission"}}'
  elif blocked; then
    # herdr ≥0.8.2 refuses a prompt to an agent waiting at a dialog and sends
    # no text or Enter.
    echo '{"error":{"code":"agent_blocked","message":"agent is waiting at a dialog"}}' >&2
    exit 1
  elif [ -e "$STATE/prompt_stalled" ]; then
    # No state change inside herdr's fixed 5000ms window: the submit CR never
    # reached the TUI and the text sits unsubmitted in an idle input box.
    prompt_error '{"error":{"code":"agent_prompt_stalled","message":"no state change observed after submission"}}'
  elif [ -e "$STATE/prompt_stalled_echo" ]; then
    # A swallowed CR whose typed text stays on screen in the input box.
    printf '%s\n' "$4" >> "$STATE/screen"
    printf '%s' '{"error":{"code":"agent_prompt_stalled","message":"no state change observed after submission"}}'
  elif [ -e "$STATE/prompt_times_out" ]; then
    # The state-change gate passed (the CR landed) but no --until state was
    # observed before --timeout. herdr only reports this when --timeout
    # exceeds its 5000ms window; a shorter one masks the stall as a timeout.
    prompt_error '{"error":{"code":"timeout","message":"timed out waiting for agent status"}}'
  elif [ -e "$STATE/prompt_blocked" ]; then
    # The first turn opened a confirmation dialog. herdr matches only the
    # requested --until states, so this settles iff the caller asked for
    # blocked; otherwise the caller waits out its bound.
    case "$*" in
      *"--until blocked"*)
        : > "$STATE/prompted"
        printf '%s' '{"result":{"agent":{"name":"'"$3"'","agent_status":"blocked"}}}' ;;
      *)
        printf '%s' '{"error":{"code":"timeout","message":"timed out waiting for agent status"}}' ;;
    esac
  else
    : > "$STATE/prompted"
    printf '%s' '{"result":{"type":"agent_prompted"}}'
  fi ;;
pane_run)
  case "$4" in "unset HISTFILE"*) exit 0 ;; esac
  : > "$STATE/busy"
  printf '%s' "$4" | sed -e 's|^exec /bin/sh -c ||' -e "s/^'//" -e "s/'\$//" > "$STATE/rawcmd"
  exit 0 ;;
pane_process-info)
  if [ -e "$STATE/pane_gone" ]; then
    printf '%s' '{"error":{"code":"pane_not_found","message":"pane not found"}}'
  elif [ -e "$STATE/rawcmd" ]; then
    printf '%s' '{"result":{"process_info":{"shell_pid":4242,"foreground_processes":[{"pid":4242,"name":"bash","argv":["/bin/sh","-c","'"$(cat "$STATE/rawcmd")"'"]}]}}}'
  elif [ -e "$STATE/busy" ]; then
    printf '%s' '{"result":{"process_info":{"shell_pid":4242,"foreground_processes":[{"pid":4243,"name":"claude"}]}}}'
  else
    printf '%s' '{"result":{"process_info":{"shell_pid":4242,"foreground_processes":[{"pid":4242,"name":"zsh"}]}}}'
  fi ;;
workspace_list)
  : > "$STATE/placement_attempted"
  printf '%s' '{"result":{"workspaces":[]}}' ;;
workspace_create)
  printf '%s' '{"result":{"workspace":{"workspace_id":"w1"},"tab":{"tab_id":"t1"},"root_pane":{"pane_id":"%5"}}}' ;;
tab_list)
  if [ -e "$STATE/stale_tabs" ]; then
    printf '%s' '{"result":{"tabs":[{"tab_id":"t-old1","label":"witness"},{"tab_id":"t-old2","label":"witness"},{"tab_id":"t-other","label":"deacon"}]}}'
  else
    printf '%s' '{"result":{"tabs":[]}}'
  fi ;;
tab_create)
  printf '%s' '{"result":{"tab":{"tab_id":"t1"},"root_pane":{"pane_id":"%5"}}}' ;;
pane_get)
  if [ -e "$STATE/pane_no_tab" ]; then
    printf '%s' '{"result":{"pane":{"pane_id":"'"$3"'","workspace_id":"w1"}}}'
  else
    printf '%s' '{"result":{"pane":{"pane_id":"'"$3"'","tab_id":"t1","workspace_id":"w1"}}}'
  fi ;;
tab_focus)
  printf '%s' '{"result":{"tab":{"tab_id":"'"$3"'","focused":true}}}' ;;
pane_read)
  # Startup-dialog screens (startup_dialogs_test.go): the trust dialog holds
  # until an enter lands; trust_stuck pins the cursor on "No, exit" and
  # ignores movement keys. exit_dialog holds the frame the test wrote until an
  # enter lands, and that answer ends the agent: its pane's shell, which
  # outlives it, is back at its prompt (agent_exited). ready_prompt shows the
  # agent's input prompt. pane read is a raw verb, so frames print verbatim.
  if [ -e "$STATE/pane_read_fails" ]; then
    echo '{"error":{"code":"pane_not_found","message":"pane not found"}}' >&2
    exit 1
  elif [ -p "$STATE/pane_read_entered" ]; then
    # Tell the test this read is in flight, then hold it until Start's ctx
    # kills it. Builtins only, so no child outlives the kill.
    printf x > "$STATE/pane_read_entered"
    read -r held < "$STATE/pane_read_entered"
  elif [ -e "$STATE/agent_exited" ]; then
    printf '%s\n' 'user@host:~/work$'
  elif [ -e "$STATE/exit_dialog" ]; then
    cat "$STATE/exit_dialog"
  elif [ -e "$STATE/trust_dialog" ] && [ ! -e "$STATE/trusted" ]; then
    if [ -e "$STATE/trust_stuck" ]; then
      printf '%s\n' 'Quick safety check: Is this a project you created or one you trust?' '' '  1. Yes, I trust this folder' '❯ 2. No, exit'
    else
      printf '%s\n' 'Quick safety check: Is this a project you created or one you trust?' '' '❯ 1. Yes, I trust this folder' '  2. No, exit'
    fi
  elif [ -e "$STATE/trust_dialog" ] || [ -e "$STATE/late_trust_dialog" ] || [ -e "$STATE/ready_prompt" ]; then
    printf '%s\n' '❯ '
  elif [ -e "$STATE/screen" ]; then
    cat "$STATE/screen"
  else
    printf '%s' '` + fakeIdleScreen + `'
  fi ;;
pane_send-keys)
  # enter_rejects_not_ready: the TUI came up holding the typed-ahead turn, and
  # the Enter numbered in the file submits it while the agent is not ready,
  # which consumes it and prints the not-ready line.
  if [ -e "$STATE/enter_rejects_not_ready" ]; then
    printf '.' >> "$STATE/enters"
    if [ $(( $(wc -c < "$STATE/enters") )) -eq "$(cat "$STATE/enter_rejects_not_ready")" ]; then
      printf '%s' '` + fakeRejectedScreen + `' >> "$STATE/screen"
      : > "$STATE/rejected_on_enter"
    fi
  fi
  # marker_above_held_turn: see agent_prompt; the Enter is lost.
  if [ -e "$STATE/marker_above_held_turn" ]; then
    printf '.' >> "$STATE/enters"
    if [ $(( $(wc -c < "$STATE/enters") )) -eq "$(cat "$STATE/marker_above_held_turn")" ]; then
      printf '%s\n%s%s\n' '` + fakeNotReadyLine + `' '` + fakeComposer + `' "$(cat "$STATE/typed")" >> "$STATE/screen"
    fi
  fi
  case " $* " in
    *" enter "*)
      if [ -e "$STATE/trust_dialog" ]; then : > "$STATE/trusted"; fi
      if [ -e "$STATE/exit_dialog" ]; then rm -f "$STATE/registered"; : > "$STATE/agent_exited"; fi ;;
  esac
  exit 0 ;;
*)
  exit 0 ;;
esac
`
	if err := os.WriteFile(script, []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	p := New(session, metaDir, t.TempDir(), time.Second, time.Second)
	p.c.bin = script
	if goruntime.GOOS == "windows" {
		p.c.bin = newGoFakeHerdr(t, fakeHerdrSpec{Mode: "provider", State: state, MetaDir: metaDir})
		// herdr names its Windows pipe after the socket path, and the pipe
		// namespace is machine-wide: a path under the real config directory
		// would serve, or dial, the pipe of a real session by that name.
		p.c.sockPath = filepath.Join(t.TempDir(), "herdr.sock")
	}
	// The paste fallback's settle delay guards a real paste racing a real
	// submit; against a shell script there is no race, and the production 1s
	// would be per-test wall-clock the resource census cannot see (it counts
	// only time.Sleep written directly in a _test.go).
	p.c.settleDelay = time.Millisecond
	// The not-ready retry delay waits for a real agent to finish loading;
	// against a fake there is nothing to wait for.
	p.c.rejectDelay = time.Millisecond
	return p, state
}

// fakeCalls returns the verbs the fake herdr recorded.
func fakeCalls(t *testing.T, state string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(state, "calls.log"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(b)
}

func setState(t *testing.T, state, flag string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(state, flag), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedShellRoot(t *testing.T, p *Provider, name string, pid int, start string) {
	t.Helper()
	bindTestPane(t, p, name, bindModeShell)
	for key, value := range map[string]string{
		metaBoundName: name, metaBoundShellPID: strconv.Itoa(pid), metaBoundShellID: start,
	} {
		if err := p.SetMeta(name, key, value); err != nil {
			t.Fatal(err)
		}
	}
}

func sidecarFiles(t *testing.T, p *Provider) map[string]string {
	t.Helper()
	dir := filepath.Join(p.metaDir, sanitize("fixture"))
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string)
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = string(data)
	}
	return files
}

func TestProcessAliveIgnoresRestoredShell(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pid    int
		wanted []string
		want   bool
	}{
		{"mismatch_without_names", 4100, nil, false},
		{"mismatch_matching_foreground", 4100, []string{"zsh"}, false},
		{"owned", 4242, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newFakeHerdrProvider(t)
			seedShellRoot(t, p, "fixture", tc.pid, "born")
			stubProcessIdentity(t, func(int) (string, error) { return "born", nil })
			if got := p.ProcessAlive("fixture", tc.wanted); got != tc.want {
				t.Errorf("ProcessAlive = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestProviderRestoredShellIsNotRunning(t *testing.T) {
	for _, tc := range []struct {
		name, storedStart string
		pid               int
	}{
		{"different_pid", "born", 4100},
		{"reused_pid", "previous-birth", 4242},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, state := newFakeHerdrProvider(t)
			seedShellRoot(t, p, "fixture", tc.pid, tc.storedStart)
			stubProcessIdentity(t, func(pid int) (string, error) {
				if tc.name == "reused_pid" && pid != 4242 {
					t.Errorf("identity read for PID %d, want 4242", pid)
				}
				return "born", nil // different_pid deliberately answers the stored start for EVERY pid.
			})
			before := sidecarFiles(t, p)
			if p.IsRunning("fixture") {
				t.Error("restored shell adopted as running")
			}
			names, err := p.ListRunning("fixture")
			if err != nil || slices.Contains(names, "fixture") {
				t.Errorf("ListRunning = %v, %v; restored shell must be absent", names, err)
			}
			if got := p.ObserveLiveness("fixture", nil); got != (runtime.Liveness{}) {
				t.Errorf("ObserveLiveness = %+v, want zero", got)
			}
			if got, err := runtime.ObserveLivenessWithError(p, "fixture", nil); err != nil || got != (runtime.Liveness{}) {
				t.Errorf("worker observation = %+v, %v; want zero, nil", got, err)
			}
			if after := sidecarFiles(t, p); !maps.Equal(before, after) {
				t.Errorf("observation changed sidecar: before=%v after=%v", before, after)
			}
			if calls := fakeCalls(t, state); strings.Contains(calls, " close ") || strings.Contains(calls, "kill") {
				t.Errorf("observation performed destructive action:\n%s", calls)
			}
		})
	}
}

func TestProviderLiveRawRootStaysRunning(t *testing.T) {
	for _, flag := range []string{"idle", "rawcmd"} {
		t.Run(flag, func(t *testing.T) {
			p, state := newFakeHerdrProvider(t)
			seedShellRoot(t, p, "fixture", 4242, "born")
			stubProcessIdentity(t, func(int) (string, error) { return "born", nil })
			if flag == "rawcmd" {
				setState(t, state, flag)
			}
			if !p.IsRunning("fixture") || !p.ProcessAlive("fixture", nil) {
				t.Error("valid Raw root is not running/alive")
			}
			if names, err := p.ListRunning("fixture"); err != nil || !slices.Contains(names, "fixture") {
				t.Errorf("ListRunning = %v, %v; want fixture", names, err)
			}
			if got := p.ObserveLiveness("fixture", nil); !got.Running || !got.Alive {
				t.Errorf("ObserveLiveness = %+v, want running and alive", got)
			}
		})
	}
	t.Run("probe_result_is_exactly_what_it_was", func(t *testing.T) {
		p, state := newFakeHerdrProvider(t)
		for _, tc := range []struct {
			flag string
			want paneProbe
			pid  int
		}{
			{"", paneProbe{Exists: true}, 4242},
			{"busy", paneProbe{Exists: true, Busy: true}, 4242},
			{"rawcmd", paneProbe{Exists: true}, 4242},
			{"pane_gone", paneProbe{}, 0},
		} {
			if tc.flag != "" {
				setState(t, state, tc.flag)
			}
			if got, err := p.probePane(context.Background(), "%5"); err != nil || got != tc.want {
				t.Errorf("%s probe = %+v, %v; want %+v, nil", tc.flag, got, err, tc.want)
			}
			got, pid, err := p.probePaneRoot(context.Background(), "%5")
			if err != nil || got != tc.want || pid != tc.pid {
				t.Errorf("%s root probe = %+v, %d, %v; want %+v, %d, nil", tc.flag, got, pid, err, tc.want, tc.pid)
			}
		}
	})
}

func TestProviderRootIdentityUnknown(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	seedShellRoot(t, p, "fixture", 4242, "born")
	stubProcessIdentity(t, func(int) (string, error) { return "", errors.New("identity denied") })
	before := sidecarFiles(t, p)
	if p.IsRunning("fixture") {
		t.Error("unknown root identity reported as running")
	}
	err := p.start(context.Background(), "fixture", runtime.Config{})
	if !errors.Is(err, runtime.ErrRuntimeUnavailable) || !errors.Is(err, errRootIdentityUnknown) {
		t.Errorf("start = %v; want unavailable AND unknown root identity", err)
	}
	for _, forbidden := range []string{"tab close", "tab create", "workspace create", "pane run", "agent start"} {
		if calls := fakeCalls(t, state); strings.Contains(calls, forbidden) {
			t.Errorf("unknown identity issued %q:\n%s", forbidden, calls)
		}
	}
	if after := sidecarFiles(t, p); !maps.Equal(before, after) {
		t.Errorf("unknown identity changed sidecar: before=%v after=%v", before, after)
	}
}

func TestProviderMissingIdentityKeepsLegacyVerdict(t *testing.T) {
	for _, tc := range []struct{ name, pid, start string }{
		{"none", "", ""}, {"pid_only", "4242", ""}, {"start_only", "", "born"}, {"unparseable_pid", "not-a-pid", "born"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newFakeHerdrProvider(t)
			bindTestPane(t, p, "fixture", bindModeShell)
			for key, value := range map[string]string{metaBoundShellPID: tc.pid, metaBoundShellID: tc.start} {
				if err := p.SetMeta("fixture", key, value); err != nil {
					t.Fatal(err)
				}
			}
			stubProcessIdentity(t, func(int) (string, error) {
				t.Error("unverified pair consulted the host identity")
				return "", errors.New("unexpected identity read")
			})
			before := sidecarFiles(t, p)
			if !p.IsRunning("fixture") {
				t.Error("legacy shell binding stopped being running")
			}
			if err := p.start(context.Background(), "fixture", runtime.Config{}); !errors.Is(err, runtime.ErrSessionExists) {
				t.Errorf("start = %v, want ErrSessionExists", err)
			}
			if !maps.Equal(before, sidecarFiles(t, p)) {
				t.Error("legacy observation backfilled or changed identity")
			}
		})
	}
}

func TestStartReplacesRestoredShellPane(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	seedShellRoot(t, p, "gastown__witness", 4100, "born")
	stubProcessIdentity(t, func(int) (string, error) { return "born", nil })
	setState(t, state, "stale_tabs")
	rewriteFake(t, p,
		"workspace_list)\n  : > \"$STATE/placement_attempted\"\n  printf '%s' '{\"result\":{\"workspaces\":[]}}' ;;",
		"workspace_list)\n  printf '%s' '{\"result\":{\"workspaces\":[{\"workspace_id\":\"w1\",\"label\":\"gastown\"}]}}' ;;")
	if err := p.start(context.Background(), "gastown__witness", runtime.Config{Command: "claude"}); err != nil {
		t.Fatalf("start restored binding = %v; want real replacement", err)
	}
	calls := fakeCalls(t, state)
	for _, want := range []string{"tab close t-old1", "tab create", "agent start"} {
		if !strings.Contains(calls, want) {
			t.Errorf("replacement missing %q:\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "tab close t-other") {
		t.Errorf("replacement closed another session's tab:\n%s", calls)
	}
}

// listenHerdrSocket plants a live unix listener at the session's socket path so
// ConfigureServer's serverAlive dial succeeds without launching a real server.
// On Windows it serves the named pipe herdr would serve that path on instead,
// which needs no directory, so none is made or removed there.
// Must resolve the path through p.c.socketPath() itself, not a hand-rolled
// reconstruction — a second copy of that logic silently drifts from the real
// one (ga-nqlb8q: it did, once socketPath() started honoring XDG_CONFIG_HOME).
func listenHerdrSocket(t *testing.T, p *Provider) {
	t.Helper()
	sock := p.c.socketPath()
	if goruntime.GOOS == "windows" {
		l, err := listenHerdrEndpoint(sock)
		if err != nil {
			t.Fatal(err)
		}
		acceptAndClose(l)
		t.Cleanup(func() { _ = l.Close() })
		return
	}
	if err := os.MkdirAll(filepath.Dir(sock), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = l.Close()
		_ = os.RemoveAll(filepath.Dir(sock))
	})
}

// bindTestPane seeds the sidecar with the binding Start would have persisted
// (the fake herdr always reports pane "%5").
func bindTestPane(t *testing.T, p *Provider, name, mode string) {
	t.Helper()
	if err := p.SetMeta(name, metaBoundPane, "%5"); err != nil {
		t.Fatal(err)
	}
	if err := p.SetMeta(name, metaBoundMode, mode); err != nil {
		t.Fatal(err)
	}
}

// The storm-killer: with no registry name but the bound pane busy running the
// agent, IsRunning must stay true so the reconciler never re-issues Start.
func TestIsRunningSurvivesNameClearViaPaneBinding(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	setState(t, state, "busy")
	bindTestPane(t, p, "gastown__witness", bindModeAgent)
	if !p.IsRunning("gastown__witness") {
		t.Fatal("IsRunning = false for a live agent whose name herdr cleared; this is the spawn-storm trigger")
	}
}

// Without a binding, an unregistered name is a genuinely absent session.
func TestIsRunningFalseWhenNameClearedAndNoBinding(t *testing.T) {
	p, _ := newFakeHerdrProvider(t)
	if p.IsRunning("gastown__witness") {
		t.Fatal("IsRunning = true with no live name and no pane binding")
	}
}

// An exited agent — pane back at its bare shell prompt — is NOT running, so
// the reconciler can restart it; a bare-shell session in the same pane state
// IS running (the shell is the session).
func TestIsRunningModeAwareAtShellPrompt(t *testing.T) {
	p, _ := newFakeHerdrProvider(t)
	bindTestPane(t, p, "gastown__witness", bindModeAgent)
	if p.IsRunning("gastown__witness") {
		t.Fatal("IsRunning = true for an exited agent (pane at shell prompt); restarts would never happen")
	}
	bindTestPane(t, p, "gastown__shellsess", bindModeShell)
	if !p.IsRunning("gastown__shellsess") {
		t.Fatal("IsRunning = false for a bare-shell session whose pane exists")
	}
}

// Start on a live-but-unregistered session must return ErrSessionExists
// WITHOUT touching placement: each wrongful placement leaked a pane, which is
// the unbounded shell storm.
func TestStartReturnsSessionExistsWithoutPlacementWhenNameCleared(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	listenHerdrSocket(t, p)
	setState(t, state, "busy")
	bindTestPane(t, p, "gastown__witness", bindModeAgent)

	err := p.Start(context.Background(), "gastown__witness", runtime.Config{})
	if !errors.Is(err, runtime.ErrSessionExists) {
		t.Fatalf("Start = %v; want ErrSessionExists", err)
	}
	calls := fakeCalls(t, state)
	if strings.Contains(calls, "workspace") || strings.Contains(calls, "agent start") {
		t.Fatalf("Start touched placement/spawn for a live session (the storm):\n%s", calls)
	}
}

// A clean claude command takes the ≥0.7.5 kind-launch path: placement creates
// the shell pane (with cwd baked in), `agent start --kind claude --pane`
// launches into it, and the binding + agent mode are persisted.
func TestStartKindPathRegistersAndPersistsBinding(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	listenHerdrSocket(t, p)

	cfg := runtime.Config{
		Command: "claude --dangerously-skip-permissions",
		Env:     map[string]string{"GC_SESSION_ID": "sess-1", "GC_INSTANCE_TOKEN": "tok-1"},
	}
	if err := p.Start(context.Background(), "gastown__witness", cfg); err != nil {
		t.Fatalf("Start: %v", err)
	}
	calls := fakeCalls(t, state)
	if !strings.Contains(calls, "agent start gastown__witness --kind claude --pane %5") {
		t.Fatalf("Start did not kind-launch into the placed pane:\n%s", calls)
	}
	// The kind launch blocks for seconds (readiness wait + TUI detection), so
	// the identity sidecar AND a provisional pane binding must exist BEFORE
	// the launch: reconcile ticks that fire mid-boot read them, and an
	// unseeded sidecar makes the ownership check roll the fresh runtime back
	// ("live runtime belongs to another session").
	if _, err := os.Stat(filepath.Join(state, "meta_seeded_before_launch")); err != nil {
		t.Error("GC_SESSION_ID was not in the sidecar before the agent launch")
	}
	if _, err := os.Stat(filepath.Join(state, "bound_before_launch")); err != nil {
		t.Error("pane binding was not persisted before the agent launch")
	}
	if got, _ := p.GetMeta("gastown__witness", metaBoundPane); got != "%5" {
		t.Fatalf("bound pane after Start = %q; want %%5", got)
	}
	if got, _ := p.GetMeta("gastown__witness", metaBoundMode); got != bindModeAgent {
		t.Fatalf("bound mode after Start = %q; want %q", got, bindModeAgent)
	}
}

// ga-iwanrj: herdr's agent_pane_busy rejection (a fresh pane's shell still
// sourcing rc files) arrives via a non-zero exit, an error shape the retry
// guard at provider.go:198 could not see through herdrErrorCode alone. Start
// must retry the launch rather than surface the rejection.
func TestStartRetriesAgentStartOnNonZeroExitPaneBusy(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	listenHerdrSocket(t, p)
	setState(t, state, "pane_busy_once")

	if err := p.Start(context.Background(), "gastown__witness", runtime.Config{Command: "claude"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	calls := fakeCalls(t, state)
	if got := strings.Count(calls, "agent start gastown__witness --kind claude --pane %5"); got != 2 {
		t.Fatalf("agent start attempts = %d; want 2 (one agent_pane_busy rejection, one retry that succeeds):\n%s", got, calls)
	}
}

// A non-kind command is exec'd through the pane shell (raw path): no herdr
// agent registration, shell mode persisted, pane still the session handle.
func TestStartRawPathExecsThroughPaneShell(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	listenHerdrSocket(t, p)

	cfg := runtime.Config{Command: "python3 worker.py --queue main"}
	if err := p.Start(context.Background(), "gastown__worker", cfg); err != nil {
		t.Fatalf("Start: %v", err)
	}
	calls := fakeCalls(t, state)
	if !rawLaunchTyped(calls) {
		t.Fatalf("Start did not exec the raw command through the pane shell:\n%s", calls)
	}
	if strings.Contains(calls, "agent start") {
		t.Fatalf("raw command must not attempt a kind launch:\n%s", calls)
	}
	if got, _ := p.GetMeta("gastown__worker", metaBoundMode); got != bindModeShell {
		t.Fatalf("bound mode after raw Start = %q; want %q", got, bindModeShell)
	}
}

// gc session names carrying uppercase rig names must launch under their
// mapped herdr agent name (herdr ≥0.7.5 rejects them verbatim with
// invalid_agent_name — a hot retry loop found live), while the sidecar keeps
// the exact gc name for enumeration.
func TestStartMapsSessionNameToValidHerdrName(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	listenHerdrSocket(t, p)

	if err := p.Start(context.Background(), "Indigo--anthony", runtime.Config{Command: "claude"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	calls := fakeCalls(t, state)
	if !strings.Contains(calls, "agent start indigo--anthony --kind claude") {
		t.Fatalf("Start did not use the mapped herdr agent name:\n%s", calls)
	}
	if strings.Contains(calls, "agent start Indigo--anthony") {
		t.Fatalf("Start used the raw gc name herdr rejects:\n%s", calls)
	}
	if got, _ := p.GetMeta("Indigo--anthony", metaBoundName); got != "Indigo--anthony" {
		t.Fatalf("sidecar name = %q; want the exact gc name", got)
	}
	// Liveness and enumeration still key on the gc name.
	if !p.IsRunning("Indigo--anthony") {
		t.Fatal("IsRunning(gc name) = false for the running mapped agent")
	}
	if names, err := p.ListRunning("Indigo"); err != nil || len(names) != 1 || names[0] != "Indigo--anthony" {
		t.Fatalf("ListRunning = %v, %v; want [Indigo--anthony]", names, err)
	}
}

// Placement must recycle EVERY stale tab carrying the session's label, not
// just the first: reconciler churn can leave several behind, and a survivor
// lingers forever (its shell pane with it).
func TestStartRecyclesAllStaleTabs(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	listenHerdrSocket(t, p)
	setState(t, state, "stale_tabs")
	// An existing workspace forces the findTab path (workspace list must hit).
	oldWorkspaceList := "workspace_list)\n  : > \"$STATE/placement_attempted\"\n  printf '%s' '{\"result\":{\"workspaces\":[]}}' ;;"
	newWorkspaceList := "workspace_list)\n  printf '%s' '{\"result\":{\"workspaces\":[{\"workspace_id\":\"w1\",\"label\":\"gastown\"}]}}' ;;"
	rewriteFake(t, p, oldWorkspaceList, newWorkspaceList)

	if err := p.Start(context.Background(), "gastown__witness", runtime.Config{Command: "claude"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	calls := fakeCalls(t, state)
	for _, tab := range []string{"tab close t-old1", "tab close t-old2"} {
		if !strings.Contains(calls, tab) {
			t.Errorf("stale duplicate not recycled (%s missing):\n%s", tab, calls)
		}
	}
	if strings.Contains(calls, "tab close t-other") {
		t.Errorf("closed another session's tab:\n%s", calls)
	}
}

// rewriteFake patches the fake herdr script in place.
func rewriteFake(t *testing.T, p *Provider, old, replacement string) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		rewriteGoFake(t, p, old, replacement)
		return
	}
	b, err := os.ReadFile(p.c.bin)
	if err != nil {
		t.Fatal(err)
	}
	patched := strings.Replace(string(b), old, replacement, 1)
	if patched == string(b) {
		t.Fatalf("fake script pattern not found:\n%s", old)
	}
	if err := os.WriteFile(p.c.bin, []byte(patched), 0o755); err != nil {
		t.Fatal(err)
	}
}

// Stop must still close the pane via the sidecar binding when no registry
// name exists (the earlier "sleep leak": name lost ⇒ pane never found ⇒
// closePane never issued ⇒ panes piled up), even for an exited agent whose
// pane idles at a prompt — and clear the sidecar.
func TestStopClosesPaneViaBindingWhenNameCleared(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	bindTestPane(t, p, "gastown__witness", bindModeAgent)

	if err := p.Stop("gastown__witness"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if calls := fakeCalls(t, state); !strings.Contains(calls, "pane close %5") {
		t.Fatalf("Stop never closed the bound pane:\n%s", calls)
	}
	if got, _ := p.GetMeta("gastown__witness", metaBoundPane); got != "" {
		t.Fatalf("binding survived Stop: %q", got)
	}
}

// ObserveLiveness is the fast path every liveness consumer actually reads; it
// must fall back to the bound pane too, or the reconciler still sees
// Running=false each tick and drives Start.
func TestObserveLivenessFallsBackToBoundPane(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	setState(t, state, "busy")
	bindTestPane(t, p, "gastown__witness", bindModeAgent)

	if got := p.ObserveLiveness("gastown__witness", nil); !got.Running || !got.Alive {
		t.Fatalf("ObserveLiveness = %+v; want Running=true Alive=true via bound pane", got)
	}

	// Pane confirmed gone: liveness zero and the stale binding is cleared so a
	// recycled pane id can never resurrect a dead session.
	setState(t, state, "pane_gone")
	if got := p.ObserveLiveness("gastown__witness", nil); got.Running || got.Alive {
		t.Fatalf("ObserveLiveness = %+v for a gone pane; want zero", got)
	}
	if got, _ := p.GetMeta("gastown__witness", metaBoundPane); got != "" {
		t.Fatalf("confirmed-gone binding survived: %q", got)
	}
}

// An exited agent (pane at bare prompt, agent mode) reads as not running so
// the reconciler restarts it.
func TestObserveLivenessExitedAgentReadsDead(t *testing.T) {
	p, _ := newFakeHerdrProvider(t)
	bindTestPane(t, p, "gastown__witness", bindModeAgent)
	if got := p.ObserveLiveness("gastown__witness", nil); got.Running || got.Alive {
		t.Fatalf("ObserveLiveness = %+v for an exited agent; want zero", got)
	}
}

// ListRunning must see sessions that herdr's registry does not: raw shell
// sessions never register an agent, so listing by registry alone hides them
// from every session-enumeration consumer (orphan detection, gc ls).
func TestListRunningIncludesUnregisteredBoundSessions(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	setState(t, state, "busy")
	for _, name := range []string{"gastown__worker-1", "gastown__worker-2", "other__worker"} {
		bindTestPane(t, p, name, bindModeShell)
		if err := p.SetMeta(name, metaBoundName, name); err != nil {
			t.Fatal(err)
		}
	}
	got, err := p.ListRunning("gastown__")
	if err != nil {
		t.Fatalf("ListRunning: %v", err)
	}
	want := map[string]bool{"gastown__worker-1": true, "gastown__worker-2": true}
	if len(got) != len(want) {
		t.Fatalf("ListRunning = %v; want exactly %v", got, want)
	}
	for _, n := range got {
		if !want[n] {
			t.Fatalf("ListRunning = %v; unexpected %q", got, n)
		}
	}
}

// ListRunning lists sessions, and a registry entry with no registered name is
// not one: it is a pane herdr detected an agent in. Listing it under its kind
// invented a session the startup adoption barrier then adopted on every
// supervisor start. Bound sessions still list through their bindings, and a
// foreign agent registered under its own name still lists under it.
func TestListRunningOmitsUnnamedRegistryEntries(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	setState(t, state, "busy")
	for _, name := range []string{"alpha", "beta"} {
		bindTestPane(t, p, name, bindModeShell)
		if err := p.SetMeta(name, metaBoundName, name); err != nil {
			t.Fatal(err)
		}
	}
	agents := `{"result":{"agents":[` +
		`{"agent":"opencode","pane_id":"w3:p1","agent_status":"working"},` +
		`{"agent":"opencode","name":"` + herdrAgentName("alpha") + `","pane_id":"w1:p1","agent_status":"working"},` +
		`{"agent":"opencode","name":"` + herdrAgentName("beta") + `","pane_id":"w2:p1","agent_status":"working"},` +
		`{"agent":"claude","name":"manual-1","pane_id":"w4:p1","agent_status":"idle"}]}}`
	if err := os.WriteFile(filepath.Join(state, "agents.json"), []byte(agents), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := p.ListRunning("")
	if err != nil {
		t.Fatalf("ListRunning: %v", err)
	}
	want := map[string]bool{"alpha": true, "beta": true, "manual-1": true}
	if len(got) != len(want) {
		t.Fatalf("ListRunning(\"\") = %q; want exactly alpha, beta, manual-1", got)
	}
	for _, n := range got {
		if !want[n] {
			t.Fatalf("ListRunning(\"\") = %q; unexpected %q", got, n)
		}
	}

	got, err = p.ListRunning("op")
	if err != nil || len(got) != 0 {
		t.Fatalf("ListRunning(\"op\") = %q, %v; want empty: no session is named like the kind", got, err)
	}
}

// A bound session whose pane is gone must not be listed (and is pruned).
func TestListRunningSkipsGonePanes(t *testing.T) {
	p, state := newFakeHerdrProvider(t)
	setState(t, state, "pane_gone")
	bindTestPane(t, p, "gastown__worker-1", bindModeShell)
	if err := p.SetMeta("gastown__worker-1", metaBoundName, "gastown__worker-1"); err != nil {
		t.Fatal(err)
	}
	got, err := p.ListRunning("gastown__")
	if err != nil || len(got) != 0 {
		t.Fatalf("ListRunning = %v, %v; want empty", got, err)
	}
}

// Restoration precedes launch; every other pane input remains significant.
func callsWithoutRestoration(calls string) string {
	var kept []string
	for _, line := range strings.Split(calls, "\n") {
		fields := strings.SplitN(line, " ", 4)
		if len(fields) == 4 && fields[0] == "pane" && fields[1] == "run" && strings.HasPrefix(fields[3], "unset HISTFILE") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

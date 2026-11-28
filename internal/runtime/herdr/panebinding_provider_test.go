package herdr

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	goruntime "runtime"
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
// box; pane_run_fails for a raw launch herdr rejects; pane_close_fails /
// pane_close_gone and tab_close_fails / tab_close_gone for a close herdr
// cannot make or answers is already done; hang for a herdr that never answers; and the startup-dialog screens of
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
  if [ -e "$STATE/pane_run_fails" ]; then
    echo '{"error":{"code":"internal_error","message":"pane run failed"}}' >&2
    exit 1
  fi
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
pane_close)
  # pane_close_fails: herdr cannot close the pane; pane_close_gone: the pane
  # is already gone by the close.
  if [ -e "$STATE/pane_close_fails" ]; then
    echo '{"error":{"code":"internal_error","message":"pane close failed"}}' >&2
    exit 1
  elif [ -e "$STATE/pane_close_gone" ]; then
    echo '{"error":{"code":"pane_not_found","message":"pane not found"}}' >&2
    exit 1
  fi
  # The agent dies with its pane.
  rm -f "$STATE/registered" "$STATE/busy"
  exit 0 ;;
tab_close)
  # tab_close_fails / tab_close_gone: as pane_close, for the tab.
  if [ -e "$STATE/tab_close_fails" ]; then
    echo '{"error":{"code":"internal_error","message":"tab close failed"}}' >&2
    exit 1
  elif [ -e "$STATE/tab_close_gone" ]; then
    echo '{"error":{"code":"tab_not_found","message":"tab not found"}}' >&2
    exit 1
  fi
  exit 0 ;;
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
	// Closing a failed Start's placement takes two fake verbs, not seconds.
	p.failedStartCleanupTimeout = 5 * time.Second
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

// A Start that fails after placing its tab closes the pane and the tab it
// placed and leaves the session absent. Each reconcile tick re-Starts a session
// whose Start failed, so a placement left behind is one more agentless shell
// pane per tick (#4914, the unbounded pane spawn).
func TestStartFailedLaunchClosesPlacement(t *testing.T) {
	for _, tc := range []struct {
		name     string
		flag     string
		cmd      string
		wantCode string // herdr's code on the returned error; "" checks only that Start failed
	}{
		{"kind launch rejected with no agent registered", "start_not_ready_unregistered", "claude", "agent_not_ready"},
		{"raw launch rejected", "pane_run_fails", "sleep 3600", "internal_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, state := newFakeHerdrProvider(t)
			listenHerdrSocket(t, p)
			setState(t, state, tc.flag)
			const name = "gastown__worker"

			err := p.Start(context.Background(), name, runtime.Config{Command: tc.cmd, Nudge: "do work"})
			if err == nil {
				t.Fatal("test setup: Start succeeded, want the launch to fail")
			}
			if got := herdrCodeAnyShape(err); got != tc.wantCode {
				t.Fatalf("Start = %v (code %q), want the launch failure %q unchanged", err, got, tc.wantCode)
			}
			assertFailedStartClosedPlacement(t, p, state, name)
		})
	}
}

// assertFailedStartClosedPlacement checks a failed Start's teardown: after the
// launch, the fake recorded `pane close %5` and then `tab close t1`, the
// session reads absent, and the sidecar holds no pane binding.
func assertFailedStartClosedPlacement(t *testing.T, p *Provider, state, name string) {
	t.Helper()
	calls := fakeCalls(t, state)
	launch := strings.LastIndex(calls, "agent start")
	if raw := strings.LastIndex(calls, "pane run"); raw > launch {
		launch = raw
	}
	paneClose := strings.Index(calls, "pane close %5")
	tabClose := strings.Index(calls, "tab close t1")
	if launch < 0 || paneClose < launch || tabClose < paneClose {
		t.Fatalf("failed Start did not close its placed pane %%5 and then its tab t1 after the launch:\n%s", calls)
	}
	if p.IsRunning(name) {
		t.Fatal("IsRunning = true after a failed Start; the reconciler reads it as a started session")
	}
	if pane, _ := p.GetMeta(name, metaBoundPane); pane != "" {
		t.Fatalf("sidecar still binds pane %q after a failed Start", pane)
	}
}

// A Start that fails before it places anything has no placement to tear down:
// a Start for a session already running returns ErrSessionExists, and a
// pre_start or placement failure fails Start, each without closing a pane or
// tab, and the running session's binding is left as it was.
func TestStartExistingSessionLeavesItUntouched(t *testing.T) {
	const name = "gastown__worker"
	t.Run("session already running", func(t *testing.T) {
		p, state := newFakeHerdrProvider(t)
		listenHerdrSocket(t, p)
		setState(t, state, "busy")
		bindTestPane(t, p, name, bindModeAgent)

		err := p.Start(context.Background(), name, runtime.Config{Command: "claude"})
		if !errors.Is(err, runtime.ErrSessionExists) {
			t.Fatalf("Start = %v, want runtime.ErrSessionExists", err)
		}
		assertNoPlacementClosed(t, state)
		if pane, _ := p.GetMeta(name, metaBoundPane); pane != "%5" {
			t.Fatalf("binding = %q after Start of a running session, want %%5", pane)
		}
	})
	t.Run("pre_start fails", func(t *testing.T) {
		if goruntime.GOOS == "windows" {
			t.Skip("pre_start runs through /bin/sh")
		}
		p, state := newFakeHerdrProvider(t)
		listenHerdrSocket(t, p)

		err := p.Start(context.Background(), name, runtime.Config{Command: "claude", PreStart: []string{"exit 3"}})
		if err == nil {
			t.Fatal("Start succeeded, want the pre_start failure")
		}
		assertNoPlacementClosed(t, state)
	})
	t.Run("placement fails", func(t *testing.T) {
		if goruntime.GOOS == "windows" {
			t.Skip("the Go fake herdr has no failing workspace create")
		}
		p, state := newFakeHerdrProvider(t)
		listenHerdrSocket(t, p)
		rewriteFake(t, p,
			"workspace_create)\n  printf '%s' '{\"result\":{\"workspace\":{\"workspace_id\":\"w1\"},\"tab\":{\"tab_id\":\"t1\"},\"root_pane\":{\"pane_id\":\"%5\"}}}' ;;",
			"workspace_create)\n  echo '{\"error\":{\"code\":\"internal_error\",\"message\":\"workspace create failed\"}}' >&2\n  exit 1 ;;")

		if err := p.Start(context.Background(), name, runtime.Config{Command: "claude"}); err == nil {
			t.Fatal("Start succeeded, want the placement failure")
		}
		assertNoPlacementClosed(t, state)
	})
}

// assertNoPlacementClosed fails if the fake recorded any pane or tab close.
func assertNoPlacementClosed(t *testing.T, state string) {
	t.Helper()
	calls := fakeCalls(t, state)
	if strings.Contains(calls, "pane close") || strings.Contains(calls, "tab close") {
		t.Fatalf("a Start that placed nothing closed a pane or tab:\n%s", calls)
	}
}

// A failed Start whose own teardown cannot close its pane returns both
// failures and cuts its sidecar back to the pane binding, marked as an agent
// launch, so a later Stop still finds and closes the pane. Nothing else the
// Start wrote survives: its seeded identity would have the start path take the
// pane for the session's started runtime, and a raw session's bindModeShell
// binding would read the pane's bare shell as the session running, so a retry
// would get ErrSessionExists. A pane herdr answers is already gone is closed.
func TestStartFailedCleanupKeepsBinding(t *testing.T) {
	const name = "gastown__worker"
	identity := map[string]string{"GC_SESSION_ID": "gc-1", "GC_INSTANCE_TOKEN": "tok-1", "GC_RUNTIME_EPOCH": "3"}
	for _, tc := range []struct {
		name, flag, cmd, launchFailure string
	}{
		{"kind launch, pane close fails", "start_not_ready_unregistered", "claude", "agent_not_ready"},
		{"raw launch, pane close fails", "pane_run_fails", "sleep 3600", "pane run failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, state := newFakeHerdrProvider(t)
			listenHerdrSocket(t, p)
			setState(t, state, tc.flag)
			setState(t, state, "pane_close_fails")

			err := p.Start(context.Background(), name, runtime.Config{Command: tc.cmd, Nudge: "do work", Env: identity})
			if err == nil {
				t.Fatal("test setup: Start succeeded, want the launch to fail")
			}
			for _, want := range []string{tc.launchFailure, "closing placement of failed start", "pane close failed"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Start error %q does not carry %q", err, want)
				}
			}
			if pane, _ := p.GetMeta(name, metaBoundPane); pane != "%5" {
				t.Fatalf("binding = %q after a teardown that could not close its pane, want %%5 kept for Stop", pane)
			}
			if mode, _ := p.GetMeta(name, metaBoundMode); mode != bindModeAgent {
				t.Errorf("binding mode = %q after the failed Start, want %q, under which the pane's bare shell is not the session", mode, bindModeAgent)
			}
			for key := range identity {
				if v, _ := p.GetMeta(name, key); v != "" {
					t.Errorf("sidecar keeps %s = %q after the failed Start; the start path would take the pane for the session's started runtime", key, v)
				}
			}
			if p.IsRunning(name) {
				t.Error("IsRunning = true after the failed Start; a retry would get ErrSessionExists")
			}
			if l := p.ObserveLiveness(name, nil); l.Running {
				t.Errorf("ObserveLiveness = %+v after the failed Start, want not running", l)
			}

			if err := os.Remove(filepath.Join(state, "pane_close_fails")); err != nil {
				t.Fatal(err)
			}
			before := strings.Count(fakeCalls(t, state), "pane close %5")
			if err := p.Stop(name); err != nil {
				t.Fatalf("Stop: %v", err)
			}
			if after := strings.Count(fakeCalls(t, state), "pane close %5"); after <= before {
				t.Fatalf("Stop did not close the kept pane %%5:\n%s", fakeCalls(t, state))
			}
			if pane, _ := p.GetMeta(name, metaBoundPane); pane != "" {
				t.Fatalf("binding = %q after Stop, want it cleared", pane)
			}
		})
	}
	t.Run("pane already gone", func(t *testing.T) {
		p, state := newFakeHerdrProvider(t)
		listenHerdrSocket(t, p)
		setState(t, state, "start_not_ready_unregistered")
		setState(t, state, "pane_close_gone")

		err := p.Start(context.Background(), name, runtime.Config{Command: "claude", Nudge: "do work"})
		if herdrCodeAnyShape(err) != "agent_not_ready" || strings.Contains(fmt.Sprint(err), "closing placement") {
			t.Fatalf("Start = %v, want only the agent_not_ready launch failure", err)
		}
		if pane, _ := p.GetMeta(name, metaBoundPane); pane != "" {
			t.Fatalf("binding = %q after a teardown whose pane was already gone, want it cleared", pane)
		}
	})
}

// A stale same-label tab that herdr cannot close fails placement instead of
// stacking a fresh tab beside it on every retry; a stale tab herdr answers is
// already gone is recycled as usual.
func TestStartRecycleCloseFailureFailsPlacement(t *testing.T) {
	const name = "gastown__witness"
	existingWorkspace := func(t *testing.T, p *Provider) {
		t.Helper()
		rewriteFake(t, p,
			"workspace_list)\n  : > \"$STATE/placement_attempted\"\n  printf '%s' '{\"result\":{\"workspaces\":[]}}' ;;",
			"workspace_list)\n  printf '%s' '{\"result\":{\"workspaces\":[{\"workspace_id\":\"w1\",\"label\":\"gastown\"}]}}' ;;")
	}
	t.Run("stale tab close fails", func(t *testing.T) {
		p, state := newFakeHerdrProvider(t)
		listenHerdrSocket(t, p)
		setState(t, state, "stale_tabs")
		setState(t, state, "tab_close_fails")
		existingWorkspace(t, p)

		err := p.Start(context.Background(), name, runtime.Config{Command: "claude"})
		if err == nil || !strings.Contains(err.Error(), "t-old1") {
			t.Fatalf("Start = %v, want a placement failure naming the stale tab t-old1", err)
		}
		if calls := fakeCalls(t, state); strings.Contains(calls, "tab create") {
			t.Fatalf("Start created a tab beside the stale one it could not close:\n%s", calls)
		}
	})
	t.Run("stale tab already gone", func(t *testing.T) {
		p, state := newFakeHerdrProvider(t)
		listenHerdrSocket(t, p)
		setState(t, state, "stale_tabs")
		setState(t, state, "tab_close_gone")
		existingWorkspace(t, p)

		if err := p.Start(context.Background(), name, runtime.Config{Command: "claude"}); err != nil {
			t.Fatalf("Start: %v", err)
		}
		if calls := fakeCalls(t, state); !strings.Contains(calls, "tab create") {
			t.Fatalf("Start did not create its tab after the stale one was already gone:\n%s", calls)
		}
	})
}

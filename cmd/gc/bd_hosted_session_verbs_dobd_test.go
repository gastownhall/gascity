package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// hostedPassthroughFakeBd is an http workspace's bd for the doBd-level tests.
// It appends every argv to @LOG@ and keeps work-1's status and holder under
// @STATE@, so the guarded claim, the close and every read see one row. bd's
// own claim and native heartbeat fail here, as the hosted gateway's actor
// stamping makes them fail for a session-held bead.
const hostedPassthroughFakeBd = `#!/bin/sh
printf '%s\n' "$*" >> "@LOG@"
dir="@STATE@"
st=$(cat "$dir/status")
as=$(cat "$dir/assignee")
row() {
  printf '[{"id":"work-1","title":"work","status":"%s","issue_type":"task","assignee":"%s"%s}]\n' "$st" "$as" "$1"
}
case "$1" in
show)
  for a in "$@"; do
    if [ "$a" = "--include-dependents" ]; then
      row ',"revision":"-3819021935081927","dependent_count":0'
      exit 0
    fi
  done
  row ''
  ;;
update)
  shift
  set_st=""; set_as=""; if_st=""; if_as=""; guard_as=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --claim) echo "stamped claim: the holder would be usr_d38developer" >&2; exit 1 ;;
      --status) set_st="$2"; shift 2 ;;
      --assignee) set_as="$2"; shift 2 ;;
      --if-status) if_st="$2"; shift 2 ;;
      --if-assignee) if_as="$2"; guard_as=1; shift 2 ;;
      *) shift ;;
    esac
  done
  if [ -n "$if_st" ] && [ "$if_st" != "$st" ]; then echo "precondition failed" >&2; exit 13; fi
  if [ "$guard_as" = 1 ] && [ "$if_as" != "$as" ]; then echo "precondition failed" >&2; exit 13; fi
  if [ -n "$set_st" ]; then st="$set_st"; printf '%s' "$st" > "$dir/status"; fi
  if [ -n "$set_as" ]; then as="$set_as"; printf '%s' "$as" > "$dir/assignee"; fi
  row ''
  ;;
heartbeat)
  echo "heartbeat refused: actor usr_d38developer does not hold work-1" >&2
  exit 1
  ;;
close)
  printf 'closed' > "$dir/status"
  st=closed
  row ''
  ;;
query)
  printf '[]\n'
  ;;
*)
  echo "fake bd: unexpected: $*" >&2
  exit 2
  ;;
esac
`

// hostedPassthroughCity is a `bd connect`ed city whose bd is
// hostedPassthroughFakeBd with work-1 at status and assignee. It returns the
// argv log and the state directory.
func hostedPassthroughCity(t *testing.T, status, assignee string) (logPath, stateDir string) {
	t.Helper()
	return hostedFakeBdCity(t, hostedPassthroughFakeBd, map[string]string{"status": status, "assignee": assignee})
}

// hostedFakeBdCity is a `bd connect`ed city whose bd on PATH is script, with
// @LOG@ and @STATE@ replaced by the argv log and a state directory seeded
// from state (one file per entry). It returns the log and the state
// directory.
func hostedFakeBdCity(t *testing.T, script string, state map[string]string) (logPath, stateDir string) {
	t.Helper()
	clearInheritedBeadsEnv(t)
	origCityFlag, origRigFlag, origProbe := cityFlag, rigFlag, bdBeadExists
	t.Cleanup(func() { cityFlag, rigFlag, bdBeadExists = origCityFlag, origRigFlag, origProbe })
	cityFlag, rigFlag = "", ""
	bdBeadExists = func(string, *config.City, execStoreTarget, string) bool { return false }

	city := t.TempDir()
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"http-city\"\nprefix = \"work\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeHTTPScopeMetadata(t, city)
	if err := os.WriteFile(filepath.Join(city, ".beads", "http_target.json"), []byte(httpCitySidecar), 0o600); err != nil {
		t.Fatal(err)
	}
	if !scopeSelectsHTTPBackend(city) {
		t.Fatal("the test city is not an http scope")
	}

	binDir := t.TempDir()
	stateDir = t.TempDir()
	logPath = filepath.Join(binDir, "log")
	script = strings.NewReplacer("@LOG@", logPath, "@STATE@", stateDir).Replace(script)
	if err := os.WriteFile(filepath.Join(binDir, "bd"), []byte(script), 0o755); err != nil { //nolint:gosec // test fixture must be executable
		t.Fatal(err)
	}
	for name, value := range state {
		if err := os.WriteFile(filepath.Join(stateDir, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GC_CITY_PATH", city)
	return logPath, stateDir
}

// actAs sets the gc process environment of one caller: a session (its
// GC_SESSION_ID and BEADS_ACTOR) or, with an empty session id, a human.
func actAs(t *testing.T, s hostedSession) {
	t.Helper()
	t.Setenv("GC_SESSION_ID", s.sessionID)
	t.Setenv("BEADS_ACTOR", s.actor)
}

func hostedPassthroughState(t *testing.T, stateDir string) (status, assignee string) {
	t.Helper()
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(stateDir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	return read("status"), read("assignee")
}

func hostedPassthroughLog(t *testing.T, logPath string) []string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func logHasVerb(lines []string, verb string) bool {
	for _, line := range lines {
		if line == verb || strings.HasPrefix(line, verb+" ") {
			return true
		}
	}
	return false
}

// TestGcBdOnAnHTTPScopeServesTheSessionsClaimHeartbeatAndClose runs the
// mol-do-work lane through doBd itself: on an http scope a session's
// `gc bd update <id> --claim` is the guarded assignment (bd never sees
// --claim), its heartbeat is answered from the holder (bd's holder-fenced
// heartbeat is never sent), and its close reaches bd forced and fenced on the
// revision gc read.
func TestGcBdOnAnHTTPScopeServesTheSessionsClaimHeartbeatAndClose(t *testing.T) {
	logPath, stateDir := hostedPassthroughCity(t, "open", "")
	actAs(t, hostedA)

	var stdout, stderr bytes.Buffer
	if code := doBd([]string{"update", "work-1", "--claim"}, &stdout, &stderr); code != 0 {
		t.Fatalf("gc bd update --claim = %d, want 0; stderr:\n%s", code, stderr.String())
	}
	if status, assignee := hostedPassthroughState(t, stateDir); status != "in_progress" || assignee != hostedAgentA {
		t.Fatalf("work-1 after the claim = %s/%s, want in_progress/%s", status, assignee, hostedAgentA)
	}
	if lines := hostedPassthroughLog(t, logPath); strings.Contains(strings.Join(lines, "\n"), "--claim") {
		t.Fatalf("bd was sent --claim on an http scope:\n%s", strings.Join(lines, "\n"))
	}

	stdout.Reset()
	stderr.Reset()
	if code := doBd([]string{"heartbeat", "work-1"}, &stdout, &stderr); code != 0 {
		t.Fatalf("gc bd heartbeat = %d, want 0; stderr:\n%s", code, stderr.String())
	}
	if lines := hostedPassthroughLog(t, logPath); logHasVerb(lines, "heartbeat") {
		t.Fatalf("bd's holder-fenced heartbeat was sent:\n%s", strings.Join(lines, "\n"))
	}

	stdout.Reset()
	stderr.Reset()
	if code := doBd([]string{"close", "work-1", "--reason", "Done: shipped"}, &stdout, &stderr); code != 0 {
		t.Fatalf("gc bd close = %d, want 0; stderr:\n%s", code, stderr.String())
	}
	lines := hostedPassthroughLog(t, logPath)
	if want := "close --force --if-revision=-3819021935081927 work-1 --reason Done: shipped"; !slices.Contains(lines, want) {
		t.Fatalf("bd close argv not the fenced own close %q:\n%s", want, strings.Join(lines, "\n"))
	}
}

// TestGcBdOnAnHTTPScopeRefusesTheStampedClaimLanes drives doBd on an http
// scope: a session's ready --claim, close --claim-next, close --continue and
// the spellings gc cannot judge never reach bd, and work-1 is left as it was.
func TestGcBdOnAnHTTPScopeRefusesTheStampedClaimLanes(t *testing.T) {
	for _, args := range [][]string{
		{"ready", "--claim", "--json"},
		{"close", "work-1", "--claim-next"},
		{"close", "work-1", "--continue"},
		{"done", "work-1"},
		{"hb", "work-1"},
		{"--json", "close", "work-1"},
	} {
		logPath, stateDir := hostedPassthroughCity(t, "in_progress", hostedAgentA)
		actAs(t, hostedA)
		var stdout, stderr bytes.Buffer
		if code := doBd(args, &stdout, &stderr); code != 1 {
			t.Fatalf("gc bd %v = %d, want 1; stderr:\n%s", args, code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "refusing this command on an http beads scope") {
			t.Fatalf("gc bd %v stderr = %q, want the http-scope refusal", args, stderr.String())
		}
		lines := hostedPassthroughLog(t, logPath)
		for _, verb := range []string{"ready", "close", "done", "hb", "--json"} {
			if logHasVerb(lines, verb) {
				t.Fatalf("gc bd %v reached bd as %s:\n%s", args, verb, strings.Join(lines, "\n"))
			}
		}
		if status, assignee := hostedPassthroughState(t, stateDir); status != "in_progress" || assignee != hostedAgentA {
			t.Fatalf("work-1 after gc bd %v = %s/%s, want in_progress/%s", args, status, assignee, hostedAgentA)
		}
	}
}

// TestGcBdOnAnHTTPScopeLeavesOtherCallersClosesToBd: another agent's close
// and a human's close of the same session-held bead reach bd as typed, so the
// server's assignee fence (or the human's own authority) decides them.
func TestGcBdOnAnHTTPScopeLeavesOtherCallersClosesToBd(t *testing.T) {
	for _, caller := range []hostedSession{hostedB, {actor: "julian"}} {
		logPath, _ := hostedPassthroughCity(t, "in_progress", hostedAgentA)
		actAs(t, caller)
		var stdout, stderr bytes.Buffer
		_ = doBd([]string{"close", "work-1"}, &stdout, &stderr)
		lines := hostedPassthroughLog(t, logPath)
		if !slices.Contains(lines, "close work-1") || strings.Contains(strings.Join(lines, "\n"), "--force") {
			t.Fatalf("%+v: bd close argv was rewritten, want `close work-1` as typed:\n%s", caller, strings.Join(lines, "\n"))
		}
	}
}

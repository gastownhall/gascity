package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// hostedStampingGatewayFakeBd is the bd of a `bd connect`ed workspace whose
// writes cross the Beads Cloud gateway's actor stamping (beads-team-server
// internal/v0gw/stamp.go, StampOn) before they reach the serve:
//
//   - the top-level `actor` of every write is overwritten with the verified
//     subject of the token (@SUBJECT@), whatever BEADS_ACTOR the agent runs
//     under;
//   - nested members pass through unchanged, so an update's `patch.assignee`
//     (`--assignee`) and its guards (`--if-status`, `--if-assignee`) reach the
//     serve as the agent sent them.
//
// The serve side keeps one row (work-1) under @STATE@: status, assignee,
// revision (bumped by every landed write) and closed_by. Its close rule is the
// strictest a stamped close meets: an unforced close of an in_progress row is
// refused unless the row's assignee is the (stamped) actor; a close carrying
// --if-revision lands only on that revision (exit 13, nothing written,
// otherwise). Every write appends what the serve received to @STATE@/wire as
// "<op> actor=<actor> patch.assignee=<assignee>".
const hostedStampingGatewayFakeBd = `#!/bin/sh
printf '%s\n' "$*" >> "@LOG@"
dir="@STATE@"
subject="@SUBJECT@"
st=$(cat "$dir/status")
as=$(cat "$dir/assignee")
rev=$(cat "$dir/revision")
row() {
  printf '[{"id":"work-1","title":"work","status":"%s","issue_type":"task","assignee":"%s"%s}]\n' "$st" "$as" "$1"
}
landed() {
  rev=$((rev + 1))
  printf '%s' "$rev" > "$dir/revision"
}
case "$1" in
show)
  for a in "$@"; do
    if [ "$a" = "--include-dependents" ]; then
      row ',"revision":'"$rev"',"dependent_count":0'
      exit 0
    fi
  done
  row ''
  ;;
update)
  shift
  set_st=""; set_as=""; if_st=""; if_as=""; guard_as=0; claim=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --claim) claim=1; shift ;;
      --status) set_st="$2"; shift 2 ;;
      --assignee) set_as="$2"; shift 2 ;;
      --if-status) if_st="$2"; shift 2 ;;
      --if-assignee) if_as="$2"; guard_as=1; shift 2 ;;
      *) shift ;;
    esac
  done
  if [ "$claim" = 1 ]; then
    # bd's own claim names its holder with the top-level actor: stamped.
    printf 'claim actor=%s patch.assignee=\n' "$subject" >> "$dir/wire"
    st=in_progress; as="$subject"
    printf '%s' "$st" > "$dir/status"; printf '%s' "$as" > "$dir/assignee"
    landed
    row ''
    exit 0
  fi
  printf 'update actor=%s patch.assignee=%s\n' "$subject" "$set_as" >> "$dir/wire"
  if [ -n "$if_st" ] && [ "$if_st" != "$st" ]; then echo "precondition failed" >&2; exit 13; fi
  if [ "$guard_as" = 1 ] && [ "$if_as" != "$as" ]; then echo "precondition failed" >&2; exit 13; fi
  if [ -n "$set_st" ]; then st="$set_st"; printf '%s' "$st" > "$dir/status"; fi
  if [ -n "$set_as" ]; then as="$set_as"; printf '%s' "$as" > "$dir/assignee"; fi
  landed
  row ''
  ;;
close)
  shift
  force=0; if_rev=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --force) force=1; shift ;;
      --if-revision=*) if_rev="${1#--if-revision=}"; shift ;;
      --reason) shift 2 ;;
      *) shift ;;
    esac
  done
  printf 'close actor=%s patch.assignee=\n' "$subject" >> "$dir/wire"
  if [ -n "$if_rev" ] && [ "$if_rev" != "$rev" ]; then echo "precondition failed" >&2; exit 13; fi
  if [ "$force" = 0 ] && [ "$st" = in_progress ] && [ "$as" != "$subject" ]; then
    echo "Error: work-1 is claimed by $as (actor $subject)" >&2
    exit 1
  fi
  st=closed
  printf '%s' "$st" > "$dir/status"; printf '%s' "$subject" > "$dir/closed_by"
  landed
  row ''
  ;;
heartbeat)
  echo "heartbeat refused: actor $subject does not hold work-1" >&2
  exit 1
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

func hostedStampingGatewayCity(t *testing.T) (logPath, stateDir string) {
	t.Helper()
	script := strings.ReplaceAll(hostedStampingGatewayFakeBd, "@SUBJECT@", hostedDeveloper)
	return hostedFakeBdCity(t, script, map[string]string{
		"status":    "open",
		"assignee":  "",
		"revision":  "7",
		"closed_by": "",
		"wire":      "",
	})
}

func hostedStateFile(t *testing.T, stateDir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(stateDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

// TestGcBdSessionClosesItsOwnGuardedClaimThroughTheStampingGateway is the
// #10101 item 1 pre-release check at the gc command level: on a `bd connect`ed
// city behind a gateway that stamps the top-level actor with the token's
// subject but leaves patch.assignee alone, a session claims a bead with
// `gc bd update --claim` (the guarded assignment) and then closes it with
// `gc bd close`. The claim keeps the session as the holder while the write is
// attributed to the verified subject, and the session's own close lands.
// bd's own unforced close of the same bead is refused by the stamped fence,
// which is why gc forces and fences it.
func TestGcBdSessionClosesItsOwnGuardedClaimThroughTheStampingGateway(t *testing.T) {
	logPath, stateDir := hostedStampingGatewayCity(t)
	actAs(t, hostedA)

	var stdout, stderr bytes.Buffer
	if code := doBd([]string{"update", "work-1", "--claim"}, &stdout, &stderr); code != 0 {
		t.Fatalf("gc bd update --claim = %d, want 0; stderr:\n%s", code, stderr.String())
	}
	if status, assignee := hostedStateFile(t, stateDir, "status"), hostedStateFile(t, stateDir, "assignee"); status != "in_progress" || assignee != hostedAgentA {
		t.Fatalf("work-1 after the claim = %s/%q, want in_progress held by %s", status, assignee, hostedAgentA)
	}
	wire := strings.Split(hostedStateFile(t, stateDir, "wire"), "\n")
	if want := "update actor=" + hostedDeveloper + " patch.assignee=" + hostedAgentA; !slices.Contains(wire, want) {
		t.Fatalf("the serve did not receive the guarded assignment %q (stamped actor, session in the patch):\n%s", want, strings.Join(wire, "\n"))
	}
	if slices.ContainsFunc(wire, func(line string) bool { return strings.HasPrefix(line, "claim ") }) {
		t.Fatalf("a stamped bd claim reached the serve:\n%s", strings.Join(wire, "\n"))
	}

	stdout.Reset()
	stderr.Reset()
	if code := doBd([]string{"close", "work-1", "--reason", "Done: shipped"}, &stdout, &stderr); code != 0 {
		t.Fatalf("gc bd close of the session's own bead = %d, want 0; stderr:\n%s", code, stderr.String())
	}
	lines := hostedPassthroughLog(t, logPath)
	if want := "close --force --if-revision=8 work-1 --reason Done: shipped"; !slices.Contains(lines, want) {
		t.Fatalf("bd close argv is not the forced own close fenced on the revision gc read (%q):\n%s", want, strings.Join(lines, "\n"))
	}
	if got := hostedStateFile(t, stateDir, "status"); got != "closed" {
		t.Fatalf("work-1 after the session's close = %s, want closed", got)
	}
	if got := hostedStateFile(t, stateDir, "assignee"); got != hostedAgentA {
		t.Fatalf("work-1 holder after the close = %q, want %s kept", got, hostedAgentA)
	}
	if got := hostedStateFile(t, stateDir, "closed_by"); got != hostedDeveloper {
		t.Fatalf("work-1 closed_by = %q, want the verified subject %s", got, hostedDeveloper)
	}
}

// TestStampingGatewayRefusesTheSessionsUnforcedOwnClose pins the control the
// check above relies on: when the session declines gc's forced close
// (`--force=false`), its own close reaches bd unforced, and through the
// stamping gateway the serve's fence (the stamped actor is not the holder)
// refuses it and writes nothing.
func TestStampingGatewayRefusesTheSessionsUnforcedOwnClose(t *testing.T) {
	logPath, stateDir := hostedStampingGatewayCity(t)
	for name, value := range map[string]string{"status": "in_progress", "assignee": hostedAgentA} {
		if err := os.WriteFile(filepath.Join(stateDir, name), []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	actAs(t, hostedA)
	var stdout, stderr bytes.Buffer
	if code := doBd([]string{"close", "work-1", "--force=false"}, &stdout, &stderr); code == 0 {
		t.Fatalf("the session's unforced own close passed through the stamping gateway; stderr:\n%s", stderr.String())
	}
	if lines := hostedPassthroughLog(t, logPath); !slices.Contains(lines, "close work-1 --force=false") {
		t.Fatalf("bd close argv was rewritten, want `close work-1 --force=false` as typed:\n%s", strings.Join(lines, "\n"))
	}
	if got := hostedStateFile(t, stateDir, "status"); got != "in_progress" {
		t.Fatalf("work-1 = %s after the refused close, want in_progress", got)
	}
	if got := hostedStateFile(t, stateDir, "closed_by"); got != "" {
		t.Fatalf("work-1 closed_by = %q after the refused close, want empty", got)
	}
}

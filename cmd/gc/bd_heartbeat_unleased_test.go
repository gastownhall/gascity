package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/steveyegge/beads/issueops"
)

// cellHeartbeatRefusal is what bd 1.4.x prints for `bd heartbeat <id>` in a
// `bd connect` workspace whose server does not advertise issues.heartbeat, as
// a Beads Cloud cell does not. Captured from bd 1.4.0 against bd serve behind
// a proxy that withholds the capabilities a cell lacks.
const cellHeartbeatRefusal = `Error: heartbeat demo-abc: bd serve at http://127.0.0.1:53235 (bd_version 1.4.2) does not advertise capability "issues.heartbeat", which heartbeatIssue requires`

// enterpriseHeartbeatRefusal is the Enterprise bd build's refusal of the same
// heartbeat: it classifies the command against the server's advertised
// capabilities before it dials, in the shape it uses for `bd blocked`.
const enterpriseHeartbeatRefusal = `Error: bd heartbeat requires server capability "issues.heartbeat"; bd serve at http://127.0.0.1:53235 (bd_version 1.4.2) does not advertise it — upgrade the server or run in a local workspace`

// heartbeatCellBdScript is a fake bd for a cell: `heartbeat` fails with the
// refusal above (or with HEARTBEAT_ERR when set), and `show` answers the bead
// SHOW_JSON describes. Every call is appended to CALL_LOG.
const heartbeatCellBdScript = `#!/bin/sh
printf '%s\n' "$*" >> "${CALL_LOG}"
case "$1" in
  heartbeat)
    if [ -n "${HEARTBEAT_OK}" ]; then
      echo "✓ Heartbeat $2 — t (lease refreshed)"
      exit 0
    fi
    if [ -n "${HEARTBEAT_ERR}" ]; then
      echo "${HEARTBEAT_ERR}" >&2
    else
      echo "Error: heartbeat $2: bd serve at http://127.0.0.1:53235 (bd_version 1.4.2) does not advertise capability \"issues.heartbeat\", which heartbeatIssue requires" >&2
    fi
    exit 1
    ;;
  show)
    if [ -n "${SHOW_MISSING}" ]; then
      echo "Error: no issue found matching \"$3\"" >&2
      exit 1
    fi
    printf '%s\n' "${SHOW_JSON}"
    exit 0
    ;;
esac
exit 0
`

func heartbeatCellSetup(t *testing.T, showJSON string) (callLog string) {
	t.Helper()
	silentFallbackTestSetup(t, heartbeatCellBdScript)
	callLog = filepath.Join(t.TempDir(), "bd-calls.log")
	t.Setenv("CALL_LOG", callLog)
	t.Setenv("SHOW_JSON", showJSON)
	t.Setenv("BD_ACTOR", "")
	return callLog
}

func heartbeatBdCalls(t *testing.T, callLog string) string {
	t.Helper()
	data, err := os.ReadFile(callLog)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func TestGcBdHeartbeatChecksTheClaimWhenTheServerKeepsNoLease(t *testing.T) {
	callLog := heartbeatCellSetup(t, `[{"id":"demo-abc","title":"Fix the parser","status":"in_progress","issue_type":"task","assignee":"rig/worker"}]`)
	t.Setenv("BEADS_ACTOR", "rig/worker")

	var stdout, stderr bytes.Buffer
	if got := doBd([]string{"heartbeat", "demo-abc"}, &stdout, &stderr); got != 0 {
		t.Fatalf("doBd(heartbeat) = %d, want 0; stdout=%q stderr=%q", got, stdout.String(), stderr.String())
	}
	if out := stdout.String(); !strings.Contains(out, "demo-abc") || !strings.Contains(out, "claim held") {
		t.Fatalf("stdout = %q, want a heartbeat line saying the claim is held", out)
	}
	if strings.Contains(stderr.String(), "Error:") || strings.Contains(stdout.String(), "Error:") {
		t.Fatalf("stdout=%q stderr=%q: a heartbeat answered by the claim check must not print bd's refusal as an error", stdout.String(), stderr.String())
	}
	calls := heartbeatBdCalls(t, callLog)
	if !strings.Contains(calls, "heartbeat demo-abc") || !strings.Contains(calls, "show") {
		t.Fatalf("bd calls = %q, want the heartbeat and then a read of the bead", calls)
	}
	assertOnlyHeartbeatAndReads(t, calls)
}

// assertOnlyHeartbeatAndReads pins that the claim check wrote nothing: every
// bd call is the heartbeat itself or a read.
func assertOnlyHeartbeatAndReads(t *testing.T, calls string) {
	t.Helper()
	for _, call := range strings.Split(strings.TrimSpace(calls), "\n") {
		verb, _, _ := strings.Cut(call, " ")
		switch verb {
		case "heartbeat", "show", "query", "list":
		default:
			t.Fatalf("bd call %q: the claim check must only read; all calls = %q", call, calls)
		}
	}
}

func TestGcBdHeartbeatFailsWhenTheClaimIsGone(t *testing.T) {
	for _, tc := range []struct {
		name, showJSON, want string
	}{
		{
			name:     "reopened",
			showJSON: `[{"id":"demo-abc","title":"t","status":"open","issue_type":"task","assignee":""}]`,
			want:     `status is "open"`,
		},
		{
			name:     "in progress with no assignee",
			showJSON: `[{"id":"demo-abc","title":"t","status":"in_progress","issue_type":"task","assignee":""}]`,
			want:     "it is unassigned",
		},
		{
			// rig__worker folds to rig_worker, not to rig/worker.
			name:     "a spelling that folds differently",
			showJSON: `[{"id":"demo-abc","title":"t","status":"in_progress","issue_type":"task","assignee":"rig__worker"}]`,
			want:     `"rig__worker"`,
		},
		{
			name:     "another worker holds it",
			showJSON: `[{"id":"demo-abc","title":"t","status":"in_progress","issue_type":"task","assignee":"rig/other"}]`,
			want:     `"rig/other"`,
		},
		{
			name:     "closed",
			showJSON: `[{"id":"demo-abc","title":"t","status":"closed","issue_type":"task","assignee":"rig/worker"}]`,
			want:     `status is "closed"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callLog := heartbeatCellSetup(t, tc.showJSON)
			t.Setenv("BEADS_ACTOR", "rig/worker")

			var stdout, stderr bytes.Buffer
			if got := doBd([]string{"heartbeat", "demo-abc"}, &stdout, &stderr); got == 0 {
				t.Fatalf("doBd(heartbeat) = 0, want a failure: the claim is gone; stdout=%q", stdout.String())
			}
			if msg := stderr.String(); !strings.Contains(msg, "no longer yours") || !strings.Contains(msg, tc.want) {
				t.Fatalf("stderr = %q, want it to say the claim is no longer yours and %s", msg, tc.want)
			}
			assertOnlyHeartbeatAndReads(t, heartbeatBdCalls(t, callLog))
		})
	}
}

func TestGcBdHeartbeatFailsWhenTheBeadIsGone(t *testing.T) {
	callLog := heartbeatCellSetup(t, "")
	t.Setenv("BEADS_ACTOR", "rig/worker")
	t.Setenv("SHOW_MISSING", "1")

	var stdout, stderr bytes.Buffer
	if got := doBd([]string{"heartbeat", "demo-abc"}, &stdout, &stderr); got == 0 {
		t.Fatalf("doBd(heartbeat) = 0, want a failure for a bead that no longer exists; stdout=%q", stdout.String())
	}
	if msg := stderr.String(); !strings.Contains(msg, "demo-abc") || !strings.Contains(msg, "no longer exists") {
		t.Fatalf("stderr = %q, want it to say the bead no longer exists", msg)
	}
	assertOnlyHeartbeatAndReads(t, heartbeatBdCalls(t, callLog))
}

// TestGcBdHeartbeatAnswersTheEnterpriseRefusal pins the Enterprise bd build's
// refusal, which names the capability as a requirement of the command rather
// than of the handshake: it is the same missing capability, so it gets the
// same claim check.
func TestGcBdHeartbeatAnswersTheEnterpriseRefusal(t *testing.T) {
	callLog := heartbeatCellSetup(t, `[{"id":"demo-abc","title":"Fix the parser","status":"in_progress","issue_type":"task","assignee":"rig/worker"}]`)
	t.Setenv("BEADS_ACTOR", "rig/worker")
	t.Setenv("HEARTBEAT_ERR", enterpriseHeartbeatRefusal)

	var stdout, stderr bytes.Buffer
	if got := doBd([]string{"heartbeat", "demo-abc"}, &stdout, &stderr); got != 0 {
		t.Fatalf("doBd(heartbeat) = %d, want 0; stdout=%q stderr=%q", got, stdout.String(), stderr.String())
	}
	if out := stdout.String(); !strings.Contains(out, "claim held") {
		t.Fatalf("stdout = %q, want a heartbeat line saying the claim is held", out)
	}
	assertOnlyHeartbeatAndReads(t, heartbeatBdCalls(t, callLog))
}

// TestGcBdHeartbeatKeepsTheRefusalWithoutAnExplicitActor pins that the claim
// check runs only when the caller's actor is explicit: past BEADS_ACTOR and
// BD_ACTOR, bd falls back to git and $USER, which gc does not reproduce, so
// it cannot tell whose claim the bead holds.
func TestGcBdHeartbeatKeepsTheRefusalWithoutAnExplicitActor(t *testing.T) {
	callLog := heartbeatCellSetup(t, `[{"id":"demo-abc","title":"t","status":"in_progress","issue_type":"task","assignee":"rig/worker"}]`)
	t.Setenv("BEADS_ACTOR", "")

	var stdout, stderr bytes.Buffer
	if got := doBd([]string{"heartbeat", "demo-abc"}, &stdout, &stderr); got != 1 {
		t.Fatalf("doBd(heartbeat) = %d, want bd's exit 1", got)
	}
	if msg := stderr.String(); !strings.Contains(msg, `does not advertise capability "issues.heartbeat"`) {
		t.Fatalf("stderr = %q, want bd's refusal passed through", msg)
	}
	if calls := heartbeatBdCalls(t, callLog); strings.Count(calls, "heartbeat demo-abc") != 1 {
		t.Fatalf("bd calls = %q, want the one heartbeat", calls)
	}
}

func TestGcBdHeartbeatKeepsOtherHeartbeatFailures(t *testing.T) {
	heartbeatCellSetup(t, `[{"id":"demo-abc","title":"t","status":"in_progress","issue_type":"task","assignee":"rig/worker"}]`)
	t.Setenv("BEADS_ACTOR", "rig/worker")
	t.Setenv("HEARTBEAT_ERR", "Error: heartbeat demo-abc: issue already claimed by rig/other")

	var stdout, stderr bytes.Buffer
	if got := doBd([]string{"heartbeat", "demo-abc"}, &stdout, &stderr); got != 1 {
		t.Fatalf("doBd(heartbeat) = %d, want bd's exit 1", got)
	}
	if msg := stderr.String(); !strings.Contains(msg, "issue already claimed by rig/other") {
		t.Fatalf("stderr = %q, want bd's own failure passed through", msg)
	}
	if strings.Contains(stdout.String(), "claim held") {
		t.Fatalf("stdout = %q: only a missing heartbeat capability is answered by the claim check", stdout.String())
	}
}

func TestGcBdHeartbeatPassesASuccessfulHeartbeatThrough(t *testing.T) {
	heartbeatCellSetup(t, "")
	t.Setenv("BEADS_ACTOR", "rig/worker")
	t.Setenv("HEARTBEAT_OK", "1")

	var stdout, stderr bytes.Buffer
	if got := doBd([]string{"heartbeat", "demo-abc"}, &stdout, &stderr); got != 0 {
		t.Fatalf("doBd(heartbeat) = %d, want 0; stderr=%q", got, stderr.String())
	}
	if out := stdout.String(); !strings.Contains(out, "(lease refreshed)") {
		t.Fatalf("stdout = %q, want bd's own heartbeat line", out)
	}
}

func TestBdHeartbeatCapabilityRefused(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{text: cellHeartbeatRefusal, want: true},
		{text: `Error: heartbeat demo-abc: operation "Heartbeater.Heartbeat" not supported by the http backend (capability "issues.heartbeat" not advertised by bd serve at http://h:1)`, want: true},
		{text: `{"error": "heartbeat demo-abc: bd serve at http://h:1 (bd_version 1.4.2) does not advertise capability \"issues.heartbeat\", which heartbeatIssue requires"}`, want: true},
		{text: enterpriseHeartbeatRefusal, want: true},
		{text: `Error: bd blocked requires server capability "issues.blocked"; bd serve at http://h:1 (bd_version 1.4.2) does not advertise it`, want: false},
		{text: "Error: heartbeat demo-abc: issue already claimed by rig/other", want: false},
		{text: "Error: heartbeat demo-abc: lease expired", want: false},
		{text: `Error: bd serve at http://h:1 (bd_version 1.4.2) does not advertise capability "issues.batchApply", which applyBatch requires`, want: false},
	} {
		if got := bdHeartbeatCapabilityRefused(tc.text); got != tc.want {
			t.Errorf("bdHeartbeatCapabilityRefused(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}

type heartbeatReaderStub struct {
	bead  beads.Bead
	err   error
	reads int
}

func (r *heartbeatReaderStub) Get(string) (beads.Bead, error) {
	r.reads++
	return r.bead, r.err
}

// TestCheckUnleasedHeartbeatReadsTheTypedRefusal pins the store-shaped check
// an in-process heartbeat calls with the beads library's typed refusal: the
// http client's *wire.CapabilityError unwraps to an issueops.ErrUnsupported
// naming issues.heartbeat.
func TestCheckUnleasedHeartbeatReadsTheTypedRefusal(t *testing.T) {
	typed := fmt.Errorf("heartbeat demo-abc: %w", &issueops.ErrUnsupported{Op: "heartbeatIssue", Backend: "http", Capability: "issues.heartbeat"})
	held := beads.Bead{ID: "demo-abc", Title: "t", Status: "in_progress", Assignee: "rig/worker"}

	reader := &heartbeatReaderStub{bead: held}
	claim, handled := checkUnleasedHeartbeat(reader, "demo-abc", "rig/worker", typed)
	if !handled || !claim.held || reader.reads != 1 {
		t.Fatalf("claim = %+v handled=%v reads=%d, want a held claim from one read", claim, handled, reader.reads)
	}

	for _, tc := range []struct {
		name    string
		refusal error
		actor   string
	}{
		{name: "another capability", refusal: &issueops.ErrUnsupported{Op: "applyBatch", Backend: "http", Capability: "issues.batchApply"}, actor: "rig/worker"},
		{name: "a lost claim", refusal: errors.New("heartbeat demo-abc: issue already claimed by rig/other"), actor: "rig/worker"},
		{name: "no actor", refusal: typed, actor: " "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &heartbeatReaderStub{bead: held}
			if _, handled := checkUnleasedHeartbeat(reader, "demo-abc", tc.actor, tc.refusal); handled || reader.reads != 0 {
				t.Fatalf("handled=%v reads=%d, want the refusal left to the caller without a read", handled, reader.reads)
			}
		})
	}

	reader = &heartbeatReaderStub{err: errors.New("503 Service Unavailable")}
	claim, handled = checkUnleasedHeartbeat(reader, "demo-abc", "rig/worker", typed)
	if !handled || claim.held || claim.readErr == nil {
		t.Fatalf("claim = %+v handled=%v, want an unheld claim carrying the read error", claim, handled)
	}
	var stdout, stderr bytes.Buffer
	if code := writeHeartbeatClaim(claim, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "503 Service Unavailable") {
		t.Fatalf("writeHeartbeatClaim = %d stderr=%q, want exit 1 naming the read failure", code, stderr.String())
	}
}

// TestGcBdHeartbeatHoldsAClaimSpelledAnotherWay pins bd's ownership rule:
// spellings that fold to the same canonical actor (config.CanonicalActor)
// name the same holder, so rig--worker's claim is rig/worker's.
func TestGcBdHeartbeatHoldsAClaimSpelledAnotherWay(t *testing.T) {
	for _, tc := range []struct{ assignee, actor string }{
		{assignee: "rig--worker", actor: "rig/worker"},
		{assignee: "city__worker", actor: "city.worker"},
	} {
		t.Run(tc.assignee, func(t *testing.T) {
			heartbeatCellSetup(t, `[{"id":"demo-abc","title":"t","status":"in_progress","issue_type":"task","assignee":"`+tc.assignee+`"}]`)
			t.Setenv("BEADS_ACTOR", tc.actor)

			var stdout, stderr bytes.Buffer
			if got := doBd([]string{"heartbeat", "demo-abc"}, &stdout, &stderr); got != 0 {
				t.Fatalf("doBd(heartbeat) = %d, want 0: %q holds %q's claim; stderr=%q", got, tc.actor, tc.assignee, stderr.String())
			}
		})
	}
}

// TestGcBdHeartbeatPrefersBEADSActorOverBDActor pins bd's precedence when
// both variables are set: BEADS_ACTOR names the actor, and BD_ACTOR is only
// its deprecated fallback.
func TestGcBdHeartbeatPrefersBEADSActorOverBDActor(t *testing.T) {
	for _, tc := range []struct {
		name, assignee string
		want           int
	}{
		{name: "BEADS_ACTOR holds the claim", assignee: "rig/worker", want: 0},
		{name: "only BD_ACTOR holds the claim", assignee: "rig/other", want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			heartbeatCellSetup(t, `[{"id":"demo-abc","title":"t","status":"in_progress","issue_type":"task","assignee":"`+tc.assignee+`"}]`)
			t.Setenv("BEADS_ACTOR", "rig/worker")
			t.Setenv("BD_ACTOR", "rig/other")

			var stdout, stderr bytes.Buffer
			if got := doBd([]string{"heartbeat", "demo-abc"}, &stdout, &stderr); got != tc.want {
				t.Fatalf("doBd(heartbeat) = %d, want %d: BEADS_ACTOR (rig/worker) names the caller, not BD_ACTOR; stderr=%q", got, tc.want, stderr.String())
			}
		})
	}
}

// TestGcBdHeartbeatReadsTheDeprecatedBDActor pins the actor fallback bd
// itself uses after BEADS_ACTOR.
func TestGcBdHeartbeatReadsTheDeprecatedBDActor(t *testing.T) {
	heartbeatCellSetup(t, `[{"id":"demo-abc","title":"t","status":"in_progress","issue_type":"task","assignee":"rig/worker"}]`)
	t.Setenv("BEADS_ACTOR", "")
	t.Setenv("BD_ACTOR", "rig/worker")

	var stdout, stderr bytes.Buffer
	if got := doBd([]string{"heartbeat", "demo-abc"}, &stdout, &stderr); got != 0 {
		t.Fatalf("doBd(heartbeat) = %d, want 0 with BD_ACTOR naming the holder; stderr=%q", got, stderr.String())
	}
}

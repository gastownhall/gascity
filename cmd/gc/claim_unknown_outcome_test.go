package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/storebinding"
)

// lostAnswer502 is how bd 1.4.2 reports a claim a Beads Cloud gateway applied
// but could not confirm: the cell may have committed the write, and the
// gateway's answer says so. Captured from bd 1.4.2 against bd serve behind a
// proxy that applies the claim and then answers 502 outcome_unknown.
const lostAnswer502 = `Error updating work-1: updateIssue: bd serve at http://127.0.0.1:60909 answered 502 outcome_unknown: the gateway could not confirm the write; it may have been applied`

func TestSettleFailedHookClaim(t *testing.T) {
	claimErr := fmt.Errorf("claiming bead %q: exit status 1: %s", "work-1", lostAnswer502)
	row := func(status, assignee string) beads.Bead {
		return beads.Bead{ID: "work-1", Title: "t", Status: status, Assignee: assignee}
	}
	for _, tc := range []struct {
		name      string
		claimErr  error
		read      beads.Bead
		readErr   error
		wantOK    bool
		wantBead  bool
		wantErr   error // errors.Is target; nil means no error
		wantReads int
		actor     string // the claim's actor; worker-1 when empty
	}{
		{name: "the claim landed", claimErr: claimErr, read: row("in_progress", "worker-1"), wantOK: true, wantBead: true, wantReads: 1},
		{name: "another worker has it in progress", claimErr: claimErr, read: row("in_progress", "worker-2"), wantBead: true, wantReads: 1},
		// The hook matches exactly: a claim of its own that landed reads back
		// verbatim, so a holder under a spelling bd folds alike is another
		// name, and the claim was lost to it.
		{name: "a spelling bd folds alike holds it", claimErr: claimErr, read: row("in_progress", "rig--worker"), wantBead: true, wantReads: 1, actor: "rig/worker"},
		{name: "it is closed", claimErr: claimErr, read: row("closed", ""), wantBead: true, wantReads: 1},
		{name: "it is still unclaimed", claimErr: claimErr, read: row("open", ""), wantErr: claimErr, wantReads: 1},
		{name: "it is assigned but not claimed", claimErr: claimErr, read: row("open", "worker-1"), wantErr: claimErr, wantReads: 1},
		{name: "it is assigned to another name, as a claim pool's is", claimErr: claimErr, read: row("open", "pool-alias"), wantErr: claimErr, wantReads: 1},
		{name: "it is in progress for nobody", claimErr: claimErr, read: row("in_progress", ""), wantErr: claimErr, wantReads: 1},
		{name: "it is gone", claimErr: claimErr, readErr: fmt.Errorf("getting bead: %w", beads.ErrNotFound), wantErr: beads.ErrNotFound, wantReads: 1},
		{name: "it cannot be read back", claimErr: claimErr, readErr: errors.New("bd serve answered 503 unavailable"), wantErr: errHookClaimUnresolved, wantReads: 1},
		{name: "the bead is not in this store", claimErr: fmt.Errorf("claiming bead %q: %w", "work-1", beads.ErrNotFound), wantErr: beads.ErrNotFound},
		{name: "the binding refused the claim", claimErr: fmt.Errorf("claim: %w", storebinding.ErrBeadsAdapterCapability), wantErr: storebinding.ErrBeadsAdapterCapability},
		{name: "the id is an unclaimable wisp", claimErr: fmt.Errorf("claim: %w", beads.ErrWispNotClaimable), wantErr: beads.ErrWispNotClaimable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := 0
			get := func(id string) (beads.Bead, error) {
				reads++
				if id != "work-1" {
					t.Fatalf("read %q, want work-1", id)
				}
				return tc.read, tc.readErr
			}
			actor := tc.actor
			if actor == "" {
				actor = "worker-1"
			}
			got, ok, err := settleFailedHookClaim("work-1", actor, tc.claimErr, get)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (err %v)", ok, tc.wantOK, err)
			}
			if tc.wantErr == nil && err != nil || tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.readErr != nil && errors.Is(tc.readErr, beads.ErrNotFound) {
				if !errors.Is(err, tc.claimErr) {
					t.Fatalf("err = %v, want the claim's own error kept beside the read's not-found", err)
				}
				if errors.Is(err, errHookClaimUnresolved) {
					t.Fatalf("err = %v: a bead the read-back proves absent is no unknown outcome", err)
				}
			}
			if tc.wantBead != (got.ID == "work-1") {
				t.Fatalf("bead = %+v, want the row returned: %v", got, tc.wantBead)
			}
			if reads != tc.wantReads {
				t.Fatalf("reads = %d, want %d", reads, tc.wantReads)
			}
		})
	}
}

// fakeClaimBd is a bd for the hook's claim mutation over a cell whose gateway
// loses some answers. A claim of an id in lost lands (the row becomes
// in_progress for the claim's actor) and then fails with the gateway's 502; a
// claim of any other id lands and answers. show answers the row, or fails with
// showErr.
type fakeClaimBd struct {
	t       *testing.T
	mu      sync.Mutex
	rows    map[string]beads.Bead
	lost    map[string]bool
	noLand  map[string]bool
	showErr error
	calls   []string
}

func (f *fakeClaimBd) install() {
	original := hookClaimCommandRunnerWithEnvContext
	f.t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = original })
	hookClaimCommandRunnerWithEnvContext = func(_ context.Context, env map[string]string) beads.CommandRunner {
		actor := env["BEADS_ACTOR"]
		return func(_ string, name string, args ...string) ([]byte, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.calls = append(f.calls, name+" "+strings.Join(args, " "))
			switch {
			case name == "bd" && len(args) == 5 && args[0] == "update" && args[1] == "--claim" && args[3] == "--":
				id := args[4]
				row := f.rows[id]
				if !f.noLand[id] {
					row.Status, row.Assignee = "in_progress", actor
					f.rows[id] = row
				}
				if f.lost[id] || f.noLand[id] {
					return []byte(`{"error":"1 of 1 issues failed to update","schema_version":1}`), errors.New("exit status 1: " + strings.ReplaceAll(lostAnswer502, "work-1", id))
				}
				return json.Marshal([]map[string]any{bdIssueJSON(row)})
			case name == "bd" && len(args) == 4 && args[0] == "show" && args[1] == "--json" && args[2] == "--":
				if f.showErr != nil {
					return nil, f.showErr
				}
				return json.Marshal([]map[string]any{bdIssueJSON(f.rows[args[3]])})
			default:
				// Stamping and the other best-effort writes after a claim.
				return nil, errors.New("fake bd: not modeled")
			}
		}
	}
}

func bdIssueJSON(b beads.Bead) map[string]any {
	return map[string]any{
		"id": b.ID, "title": b.Title, "status": b.Status, "issue_type": "task",
		"assignee": b.Assignee, "created_at": "2026-12-26T00:00:00Z",
		"metadata": map[string]string{"gc.routed_to": "worker"},
	}
}

func (f *fakeClaimBd) claimCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, call := range f.calls {
		if strings.HasPrefix(call, "bd update ") && strings.Contains(call, " --claim") {
			out = append(out, call)
		}
	}
	return out
}

func routedCandidates(t *testing.T, beadsIn ...beads.Bead) func(string, string) (string, error) {
	t.Helper()
	out, err := json.Marshal(beadsIn)
	if err != nil {
		t.Fatal(err)
	}
	return func(string, string) (string, error) { return string(out), nil }
}

func openRouted(id, assignee string) beads.Bead {
	return beads.Bead{ID: id, Title: "work " + id, Status: "open", Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker"}}
}

// TestHookClaimWithBdStoreAdoptsAClaimThatLandedButAnswered502 is the store
// half of the hazard: bd reports the claim as failed, the row says it landed.
func TestHookClaimWithBdStoreAdoptsAClaimThatLandedButAnswered502(t *testing.T) {
	bd := &fakeClaimBd{t: t, rows: map[string]beads.Bead{"work-1": openRouted("work-1", "")}, lost: map[string]bool{"work-1": true}}
	bd.install()

	claimed, ok, err := hookClaimWithBdStore(context.Background(), "/rig", nil, "work-1", "worker-1")
	if err != nil || !ok {
		t.Fatalf("hookClaimWithBdStore = (%+v, %v, %v), want the landed claim as ours", claimed, ok, err)
	}
	if claimed.Status != "in_progress" || claimed.Assignee != "worker-1" {
		t.Fatalf("claimed = %+v, want the row read back: in_progress for worker-1", claimed)
	}
	if want := []string{"bd update --claim --json -- work-1", "bd show --json -- work-1"}; !reflect.DeepEqual(bd.calls, want) {
		t.Fatalf("bd calls = %q, want one claim (never replayed) and one read %q", bd.calls, want)
	}
}

func TestDoHookClaimAdoptsARoutedClaimThatLandedButAnswered502(t *testing.T) {
	bd := &fakeClaimBd{t: t, rows: map[string]beads.Bead{
		"work-1": openRouted("work-1", ""), "work-2": openRouted("work-2", ""),
	}, lost: map[string]bool{"work-1": true}}
	bd.install()
	var claimFailed []string
	drained := false
	ops := hookClaimOps{
		Runner:            routedCandidates(t, openRouted("work-1", ""), openRouted("work-2", "")),
		DrainAck:          func(io.Writer) error { drained = true; return nil },
		EmitClaimFailed:   func(beadID string, _ hookClaimOptions, _ error) { claimFailed = append(claimFailed, beadID) },
		EmitClaimRejected: func(string, string, string) {},
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", "/rig", hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		DrainAck:           true,
		JSON:               true,
	}, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim = %d, want 0; stderr=%s", code, stderr.String())
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s\nstderr: %s", err, stdout.String(), stderr.String())
	}
	if result.Action != "work" || result.BeadID != "work-1" {
		t.Fatalf("result = %+v, want work on work-1, the bead the lost answer claimed", result)
	}
	if got := bd.claimCalls(); !reflect.DeepEqual(got, []string{"bd update --claim --json -- work-1"}) {
		t.Fatalf("claims = %q, want work-1 only: the session holds it, so it must not claim work-2 as well", got)
	}
	if drained || len(claimFailed) != 0 || strings.Contains(stderr.String(), "skipping") {
		t.Fatalf("drained=%v claim_failed=%q stderr=%q: a claim that landed is not a failed claim", drained, claimFailed, stderr.String())
	}
}

func TestDoHookClaimReadyAssignmentAdoptsAPromotionThatLandedButAnswered502(t *testing.T) {
	bd := &fakeClaimBd{t: t, rows: map[string]beads.Bead{"work-1": openRouted("work-1", "worker-1")}, lost: map[string]bool{"work-1": true}}
	bd.install()
	ops := hookClaimOps{
		Runner:            routedCandidates(t, openRouted("work-1", "worker-1")),
		DrainAck:          func(io.Writer) error { return nil },
		EmitClaimFailed:   func(string, hookClaimOptions, error) {},
		EmitClaimRejected: func(string, string, string) {},
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", "/rig", hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim = %d, want 0; stderr=%s", code, stderr.String())
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s\nstderr: %s", err, stdout.String(), stderr.String())
	}
	if result.Action != "work" || result.BeadID != "work-1" || result.Reason != "ready_assignment" {
		t.Fatalf("result = %+v, want the ready assignment work-1 handed out", result)
	}
}

// TestDoHookClaimStopsWhenAFailedClaimCannotBeReadBack pins the fail-closed
// arm: the claim may have landed and nobody can say, so the hook neither
// claims another bead nor drains.
func TestDoHookClaimStopsWhenAFailedClaimCannotBeReadBack(t *testing.T) {
	bd := &fakeClaimBd{t: t, rows: map[string]beads.Bead{
		"work-1": openRouted("work-1", ""), "work-2": openRouted("work-2", ""),
	}, lost: map[string]bool{"work-1": true}, showErr: errors.New("exit status 1: getIssue: bd serve at http://127.0.0.1:60909 answered 503 unavailable")}
	bd.install()
	var claimFailed []string
	drained := false
	ops := hookClaimOps{
		Runner:            routedCandidates(t, openRouted("work-1", ""), openRouted("work-2", "")),
		DrainAck:          func(io.Writer) error { drained = true; return nil },
		EmitClaimFailed:   func(beadID string, _ hookClaimOptions, _ error) { claimFailed = append(claimFailed, beadID) },
		EmitClaimRejected: func(string, string, string) {},
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", "/rig", hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		DrainAck:           true,
		JSON:               true,
	}, ops, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doHookClaim = %d, want 1; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if got := bd.claimCalls(); !reflect.DeepEqual(got, []string{"bd update --claim --json -- work-1"}) {
		t.Fatalf("claims = %q, want work-1 only: work-1 may be this session's now", got)
	}
	if drained || stdout.Len() != 0 {
		t.Fatalf("drained=%v stdout=%q: an unresolved claim must not drain", drained, stdout.String())
	}
	if msg := stderr.String(); !strings.Contains(msg, "claim outcome unknown") || !strings.Contains(msg, "stopping without claiming other work") {
		t.Fatalf("stderr = %q, want it to say the outcome is unknown and the hook stopped", msg)
	}
	if !reflect.DeepEqual(claimFailed, []string{"work-1"}) {
		t.Fatalf("claim_failed = %q, want work-1 recorded for the claim-loop guard", claimFailed)
	}
}

// TestDoHookClaimStillSkipsAClaimThatDidNotLand pins that settling changes
// nothing for a claim that really failed: it is skipped and the next
// candidate is claimed, as before.
func TestDoHookClaimStillSkipsAClaimThatDidNotLand(t *testing.T) {
	bd := &fakeClaimBd{t: t, rows: map[string]beads.Bead{
		"work-1": openRouted("work-1", ""), "work-2": openRouted("work-2", ""),
	}, noLand: map[string]bool{"work-1": true}}
	bd.install()
	var claimFailed []string
	ops := hookClaimOps{
		Runner:            routedCandidates(t, openRouted("work-1", ""), openRouted("work-2", "")),
		DrainAck:          func(io.Writer) error { return nil },
		EmitClaimFailed:   func(beadID string, _ hookClaimOptions, _ error) { claimFailed = append(claimFailed, beadID) },
		EmitClaimRejected: func(string, string, string) {},
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", "/rig", hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim = %d, want 0; stderr=%s", code, stderr.String())
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s\nstderr: %s", err, stdout.String(), stderr.String())
	}
	if result.Action != "work" || result.BeadID != "work-2" {
		t.Fatalf("result = %+v, want work-2 after work-1's claim failed", result)
	}
	if !reflect.DeepEqual(claimFailed, []string{"work-1"}) || !strings.Contains(stderr.String(), "skipping work-1") {
		t.Fatalf("claim_failed=%q stderr=%q, want work-1 skipped and recorded", claimFailed, stderr.String())
	}
}

// TestDoHookClaimSkipsABeadTheReadBackProvesAbsent pins the routed tier's
// answer to a claim that failed with a miss gc does not recognize (a remote
// store's wire 404) when the read-back finds no such bead either: the bead is
// held nowhere here, so it is skipped and the next one claimed. Reading it as
// an unknown outcome would stop the seat on every such bead.
func TestDoHookClaimSkipsABeadTheReadBackProvesAbsent(t *testing.T) {
	const wireMiss = "exit status 1: Error: claimIssue: bd serve at https://bdserve.example.test:30635 answered 404 not_found: no issue or wisp with that id"
	var claims []string
	original := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = original })
	hookClaimCommandRunnerWithEnvContext = func(_ context.Context, env map[string]string) beads.CommandRunner {
		return func(_ string, name string, args ...string) ([]byte, error) {
			cmd := strings.Join(args, " ")
			switch {
			case name == "bd" && cmd == "update --claim --json -- work-1":
				claims = append(claims, cmd)
				return nil, errors.New(wireMiss)
			case name == "bd" && cmd == "update --claim --json -- work-2":
				claims = append(claims, cmd)
				row := openRouted("work-2", "")
				row.Status, row.Assignee = "in_progress", env["BEADS_ACTOR"]
				return json.Marshal([]map[string]any{bdIssueJSON(row)})
			case name == "bd" && cmd == "show --json -- work-1":
				return []byte(`{"error": "no issues found matching the provided IDs", "schema_version": 1}`), errors.New("exit status 1: Issue work-1 not found")
			case name == "bd" && strings.HasPrefix(cmd, "query --json ephemeral=true AND id=work-1"):
				return []byte("[]"), nil
			case name == "bd" && cmd == "show --json -- work-2":
				row := openRouted("work-2", "")
				row.Status, row.Assignee = "in_progress", "worker-1"
				return json.Marshal([]map[string]any{bdIssueJSON(row)})
			default:
				return nil, errors.New("fake bd: not modeled")
			}
		}
	}
	var claimFailed []string
	ops := hookClaimOps{
		Runner:            routedCandidates(t, openRouted("work-1", ""), openRouted("work-2", "")),
		DrainAck:          func(io.Writer) error { return nil },
		EmitClaimFailed:   func(beadID string, _ hookClaimOptions, _ error) { claimFailed = append(claimFailed, beadID) },
		EmitClaimRejected: func(string, string, string) {},
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", "/rig", hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim = %d, want 0; stderr=%s", code, stderr.String())
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s\nstderr: %s", err, stdout.String(), stderr.String())
	}
	if result.Action != "work" || result.BeadID != "work-2" {
		t.Fatalf("result = %+v, want work-2 after work-1 was proved absent", result)
	}
	if want := []string{"update --claim --json -- work-1", "update --claim --json -- work-2"}; !reflect.DeepEqual(claims, want) {
		t.Fatalf("claims = %q, want %q", claims, want)
	}
	if strings.Contains(stderr.String(), "claim outcome unknown") || !reflect.DeepEqual(claimFailed, []string{"work-1"}) {
		t.Fatalf("claim_failed=%q stderr=%q, want work-1 skipped as a failed claim, not an unknown outcome", claimFailed, stderr.String())
	}
}

// claimCellBdScript is a fake bd for `gc bd update <id> --claim` on a cell
// whose gateway loses the answer: the claim fails with CLAIM_ERR (by default
// the gateway's 502), writing its --json failure to stderr as bd does, or
// succeeds with CLAIM_OK, printing CLAIM_STDERR on stderr; show answers
// SHOW_JSON, or fails with SHOW_ERR, or reports no such issue with
// SHOW_MISSING. Every call is appended to CALL_LOG.
const claimCellBdScript = `#!/bin/sh
printf '%s\n' "$*" >> "${CALL_LOG}"
case "$1" in
  update)
    if [ -n "${CLAIM_OK}" ]; then
      [ -n "${CLAIM_STDERR}" ] && echo "${CLAIM_STDERR}" >&2
      echo "✓ Updated issue: $2 — t"
      exit 0
    fi
    msg="${CLAIM_ERR:-updateIssue: bd serve at http://127.0.0.1:60909 answered 502 outcome_unknown: the gateway could not confirm the write; it may have been applied}"
    echo "Error updating $2: $msg" >&2
    case " $* " in
      *" --json "*) printf '{"error":"1 of 1 issues failed to update","failed":[{"id":"%s","error":"updating issue: %s"}],"schema_version":1}\n' "$2" "$msg" >&2 ;;
    esac
    exit 1
    ;;
  show)
    if [ -n "${SHOW_ERR}" ]; then
      echo "${SHOW_ERR}" >&2
      exit 1
    fi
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

func claimCellSetup(t *testing.T, showJSON string) (callLog string) {
	t.Helper()
	silentFallbackTestSetup(t, claimCellBdScript)
	callLog = filepath.Join(t.TempDir(), "bd-calls.log")
	t.Setenv("CALL_LOG", callLog)
	t.Setenv("SHOW_JSON", showJSON)
	t.Setenv("BD_ACTOR", "")
	return callLog
}

// claimReadsAfterTheClaim is the bd calls that follow the claim itself in
// callLog: the write guard may read the bead before the claim runs.
func claimReadsAfterTheClaim(t *testing.T, callLog string) []string {
	t.Helper()
	data, err := os.ReadFile(callLog)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var after []string
	seen := false
	for _, call := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.HasPrefix(call, "update ") {
			seen = true
			continue
		}
		if seen {
			after = append(after, call)
		}
	}
	return after
}

const heldClaimRow = `[{"id":"demo-abc","title":"Fix the parser","status":"in_progress","issue_type":"task","assignee":"rig/worker"}]`

func TestGcBdClaimAnswersAClaimThatLandedButAnswered502(t *testing.T) {
	for _, jsonOut := range []bool{false, true} {
		t.Run(fmt.Sprintf("json=%v", jsonOut), func(t *testing.T) {
			callLog := claimCellSetup(t, heldClaimRow)
			t.Setenv("BEADS_ACTOR", "rig/worker")
			args := []string{"update", "demo-abc", "--claim"}
			if jsonOut {
				args = append(args, "--json")
			}

			var stdout, stderr bytes.Buffer
			if got := doBd(args, &stdout, &stderr); got != 0 {
				t.Fatalf("doBd(%q) = %d, want 0: the claim landed; stdout=%q stderr=%q", args, got, stdout.String(), stderr.String())
			}
			if msg := stderr.String(); !strings.Contains(msg, "the claim landed") || !strings.Contains(msg, "502 outcome_unknown") {
				t.Fatalf("stderr = %q, want a note that bd's 502 hid a claim that landed", msg)
			}
			if strings.Contains(stdout.String(), "failed to update") || strings.Contains(stderr.String(), "failed to update") {
				t.Fatalf("stdout=%q stderr=%q: bd's failure must not be replayed for a claim that landed", stdout.String(), stderr.String())
			}
			if jsonOut {
				var got []beads.Bead
				if err := json.Unmarshal(stdout.Bytes(), &got); err != nil || len(got) != 1 || got[0].ID != "demo-abc" || got[0].Assignee != "rig/worker" {
					t.Fatalf("stdout = %q (%v), want the claimed bead as JSON", stdout.String(), err)
				}
			} else if out := stdout.String(); !strings.Contains(out, "Updated issue: demo-abc") {
				t.Fatalf("stdout = %q, want bd's own success line", out)
			}
			if reads := claimReadsAfterTheClaim(t, callLog); len(reads) != 1 || !strings.HasPrefix(reads[0], "show ") {
				t.Fatalf("bd calls after the claim = %q, want one read and no second claim", reads)
			}
		})
	}
}

// TestGcBdClaimAnswersALandedClaimUnderAFoldedSpelling pins the passthrough's
// match on bd's fold: bd answers a claim of a row already in progress under a
// spelling that folds to the caller's as held, without writing it, and so
// does the passthrough when bd's answer was lost. The unleased heartbeat
// check judges the holder the same way, so a claim and its heartbeat agree.
func TestGcBdClaimAnswersALandedClaimUnderAFoldedSpelling(t *testing.T) {
	for _, tc := range []struct{ assignee, actor string }{
		{assignee: "rig--worker", actor: "rig/worker"},
		{assignee: "city__worker", actor: "city.worker"},
	} {
		t.Run(tc.assignee, func(t *testing.T) {
			claimCellSetup(t, `[{"id":"demo-abc","title":"t","status":"in_progress","issue_type":"task","assignee":"`+tc.assignee+`"}]`)
			t.Setenv("BEADS_ACTOR", tc.actor)

			var stdout, stderr bytes.Buffer
			if got := doBd([]string{"update", "demo-abc", "--claim"}, &stdout, &stderr); got != 0 {
				t.Fatalf("doBd(claim) = %d, want 0: %q holds %q's claim as bd judges it; stderr=%q", got, tc.actor, tc.assignee, stderr.String())
			}
			if msg := stderr.String(); !strings.Contains(msg, "the claim landed") || !strings.Contains(msg, tc.assignee) {
				t.Fatalf("stderr = %q, want a note naming the holder %q", msg, tc.assignee)
			}
		})
	}
}

// TestGcBdClaimKeepsBdsStderrForTheSilentFallbackCheck pins that buffering a
// claim's output still feeds bd's stderr to the passthrough's silent-fallback
// scan: a claim bd reports as done while it fell back to an empty on-disk
// database wrote nothing, and must not exit 0.
func TestGcBdClaimKeepsBdsStderrForTheSilentFallbackCheck(t *testing.T) {
	claimCellSetup(t, heldClaimRow)
	t.Setenv("BEADS_ACTOR", "rig/worker")
	t.Setenv("CLAIM_OK", "1")
	t.Setenv("CLAIM_STDERR", "auto-importing 220929 bytes from .beads/issues.jsonl into empty database... auto-imported 123 issues")

	var stdout, stderr bytes.Buffer
	if got := doBd([]string{"update", "demo-abc", "--claim"}, &stdout, &stderr); got != bdSilentFallbackExitCode {
		t.Fatalf("doBd(claim) = %d, want %d for a claim that fell back to an empty database; stderr=%q", got, bdSilentFallbackExitCode, stderr.String())
	}
}

func TestGcBdClaimReplaysAFailureTheRowDoesNotContradict(t *testing.T) {
	for _, tc := range []struct {
		name, showJSON, claimErr, showErr, actor string
		showMissing                              bool
		wantReads                                int
		wantNote                                 bool
	}{
		{name: "still unclaimed", showJSON: `[{"id":"demo-abc","title":"t","status":"open","issue_type":"task","assignee":""}]`, actor: "rig/worker", wantReads: 1},
		{name: "another worker holds it", showJSON: `[{"id":"demo-abc","title":"t","status":"in_progress","issue_type":"task","assignee":"rig/other"}]`, actor: "rig/worker", wantReads: 1},
		// rig__worker folds to rig_worker, the encoding of rig.worker: another
		// name, even to bd.
		{name: "a spelling bd folds differently is not the caller's", showJSON: `[{"id":"demo-abc","title":"t","status":"in_progress","issue_type":"task","assignee":"rig__worker"}]`, actor: "rig/worker", wantReads: 1},
		// bd's fold keeps letter case: Rig/worker is another actor.
		{name: "a holder spelled in another case is not the caller", showJSON: `[{"id":"demo-abc","title":"t","status":"in_progress","issue_type":"task","assignee":"Rig/worker"}]`, actor: "rig/worker", wantReads: 1},
		// Assigned but not claimed, as mol-do-work's convoy child can be:
		// the claim did not land, whoever the row names.
		{name: "assigned to the caller but not in progress", showJSON: `[{"id":"demo-abc","title":"t","status":"open","issue_type":"task","assignee":"rig/worker"}]`, actor: "rig/worker", wantReads: 1},
		{name: "bd refused the claim by the bead's state", showJSON: heldClaimRow, claimErr: "updateIssue: bd serve at http://127.0.0.1:60909 answered 409 already_claimed: issue is claimed by another actor", actor: "rig/worker"},
		{name: "bd 1.5 refused the claim of a blocked issue", showJSON: heldClaimRow, claimErr: "cannot claim blocked issue: demo-abc is blocked by [demo-xyz] (use --force to override)", actor: "rig/worker"},
		{name: "no actor to check the claim for", showJSON: heldClaimRow},
		{name: "the read fails", showErr: "Error: getIssue: bd serve at http://127.0.0.1:60909 answered 503 unavailable", actor: "rig/worker", wantReads: 1, wantNote: true},
		// The store's exact read asks the wisp plane too before it reports a miss.
		{name: "the bead is gone", showMissing: true, actor: "rig/worker", wantReads: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callLog := claimCellSetup(t, tc.showJSON)
			t.Setenv("BEADS_ACTOR", tc.actor)
			t.Setenv("CLAIM_ERR", tc.claimErr)
			t.Setenv("SHOW_ERR", tc.showErr)
			if tc.showMissing {
				t.Setenv("SHOW_MISSING", "1")
			}

			var stdout, stderr bytes.Buffer
			if got := doBd([]string{"update", "demo-abc", "--claim"}, &stdout, &stderr); got != 1 {
				t.Fatalf("doBd(claim) = %d, want bd's exit 1; stdout=%q stderr=%q", got, stdout.String(), stderr.String())
			}
			if msg := stderr.String(); !strings.Contains(msg, "Error updating demo-abc") || strings.Contains(msg, "the claim landed") {
				t.Fatalf("stderr = %q, want bd's own failure replayed", msg)
			}
			if got := strings.Contains(stderr.String(), "may still have landed"); got != tc.wantNote {
				t.Fatalf("stderr = %q: a note that the claim may still have landed = %v, want %v", stderr.String(), got, tc.wantNote)
			}
			if reads := claimReadsAfterTheClaim(t, callLog); len(reads) != tc.wantReads {
				t.Fatalf("bd calls after the claim = %q, want %d reads", reads, tc.wantReads)
			}
		})
	}
}

func TestGcBdClaimSettlesOnlyAPlainClaim(t *testing.T) {
	for _, tc := range []struct {
		args []string
		ok   bool
	}{
		{args: []string{"update", "demo-abc", "--claim"}, ok: true},
		{args: []string{"update", "--claim", "demo-abc", "--json"}, ok: true},
		{args: []string{"update", "demo-abc", "--claim", "--status", "in_progress"}},
		{args: []string{"update", "demo-abc", "demo-def", "--claim"}},
		{args: []string{"update", "demo-abc", "--claim=true"}},
		{args: []string{"update", "demo-abc", "--claim", "--set-metadata", "k=v"}},
		{args: []string{"update", "demo-abc"}},
		{args: []string{"close", "demo-abc", "--claim"}},
		{args: []string{"update", "demo-abc", "--status", "in_progress"}},
		{args: []string{"update", "demo-abc", "--assignee", "rig/worker"}},
	} {
		if _, _, ok := bdClaimPassthrough(tc.args); ok != tc.ok {
			t.Errorf("bdClaimPassthrough(%q) = %v, want %v", tc.args, ok, tc.ok)
		}
	}

	callLog := claimCellSetup(t, heldClaimRow)
	t.Setenv("BEADS_ACTOR", "rig/worker")
	var stdout, stderr bytes.Buffer
	if got := doBd([]string{"update", "demo-abc", "--claim", "--status", "in_progress"}, &stdout, &stderr); got != 1 {
		t.Fatalf("doBd(claim plus a field) = %d, want bd's exit 1: a read of the assignee cannot confirm the other field", got)
	}
	if reads := claimReadsAfterTheClaim(t, callLog); len(reads) != 0 {
		t.Fatalf("bd calls after the claim = %q, want none", reads)
	}
}

func TestGcBdClaimPassesASuccessfulClaimThrough(t *testing.T) {
	callLog := claimCellSetup(t, heldClaimRow)
	t.Setenv("BEADS_ACTOR", "rig/worker")
	t.Setenv("CLAIM_OK", "1")

	var stdout, stderr bytes.Buffer
	if got := doBd([]string{"update", "demo-abc", "--claim"}, &stdout, &stderr); got != 0 {
		t.Fatalf("doBd(claim) = %d, want 0; stderr=%q", got, stderr.String())
	}
	if out := stdout.String(); out != "✓ Updated issue: demo-abc — t\n" {
		t.Fatalf("stdout = %q, want bd's own line, unchanged", out)
	}
	if reads := claimReadsAfterTheClaim(t, callLog); len(reads) != 0 {
		t.Fatalf("bd calls after the claim = %q, want none for a claim bd confirmed", reads)
	}
}

// lostAnswerGraph is a class binding whose claim lands and then reports an
// error, the in-process shape of a lost answer.
type lostAnswerGraph struct {
	storebinding.GraphStore
	claimErr  error
	getErr    error
	skipClaim bool // the write fails before it lands
}

func (g lostAnswerGraph) Claim(id, assignee string) (beads.Bead, bool, error) {
	if g.skipClaim {
		return beads.Bead{}, false, g.claimErr
	}
	if _, _, err := g.GraphStore.Claim(id, assignee); err != nil {
		return beads.Bead{}, false, err
	}
	return beads.Bead{}, false, g.claimErr
}

func (g lostAnswerGraph) Get(id string) (beads.Bead, error) {
	if g.getErr != nil {
		return beads.Bead{}, g.getErr
	}
	return g.GraphStore.Get(id)
}

func TestBdByIDClaimAnswersAClaimThatLandedButErrored(t *testing.T) {
	store := newClaimRouteClassStore(t)
	mintClaimRouteBead(t, store, "gcg-c01", nil)
	graph, err := storebinding.NewBeadsGraphStore(store)
	if err != nil {
		t.Fatal(err)
	}
	lost := lostAnswerGraph{GraphStore: graph, claimErr: errors.New("i/o timeout")}

	var stdout, stderr bytes.Buffer
	if code := doBdByIDClaim(lost, "gcg-c01", "rig/worker", true, "the graph binding", &stdout, &stderr); code != 0 {
		t.Fatalf("doBdByIDClaim = %d, want 0: the claim landed; stderr=%q", code, stderr.String())
	}
	var got []beads.Bead
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil || len(got) != 1 || got[0].Assignee != "rig/worker" || got[0].Status != "in_progress" {
		t.Fatalf("stdout = %q (%v), want the claimed bead", stdout.String(), err)
	}
	if !strings.Contains(stderr.String(), "the claim landed") {
		t.Fatalf("stderr = %q, want a note that the error hid a claim that landed", stderr.String())
	}

	// A failed claim whose row shows it did not land is a failure, whatever
	// the row says otherwise: an open bead, one another worker holds, or one
	// held under a spelling bd folds alike. The by-id door matches exactly,
	// as SQLiteStore's same-owner re-claim does, so bd's fold does not apply.
	for _, tc := range []struct{ id, holder string }{{id: "gcg-c03"}, {id: "gcg-c04", holder: "rig/other"}, {id: "gcg-c06", holder: "rig--worker"}} {
		mintClaimRouteBead(t, store, tc.id, nil)
		if tc.holder != "" {
			if _, ok, err := graph.Claim(tc.id, tc.holder); err != nil || !ok {
				t.Fatalf("seeding %s held by %s: ok=%v err=%v", tc.id, tc.holder, ok, err)
			}
		}
		notLanded := lostAnswerGraph{GraphStore: graph, claimErr: errors.New("i/o timeout"), skipClaim: true}
		stdout.Reset()
		stderr.Reset()
		if code := doBdByIDClaim(notLanded, tc.id, "rig/worker", true, "the graph binding", &stdout, &stderr); code != 1 {
			t.Fatalf("doBdByIDClaim(%s) = %d, want 1: the claim did not land; stdout=%q", tc.id, code, stdout.String())
		}
		if stdout.Len() != 0 || strings.Contains(stderr.String(), "the claim landed") || strings.Contains(stderr.String(), "may still have landed") {
			t.Fatalf("stdout=%q stderr=%q, want only the claim's own failure", stdout.String(), stderr.String())
		}
	}

	// A bead that is gone gets the claim's failure and no note.
	gone := lostAnswerGraph{GraphStore: graph, claimErr: errors.New("i/o timeout"), skipClaim: true, getErr: fmt.Errorf("getting bead: %w", beads.ErrNotFound)}
	stdout.Reset()
	stderr.Reset()
	if code := doBdByIDClaim(gone, "gcg-c05", "rig/worker", false, "the graph binding", &stdout, &stderr); code != 1 {
		t.Fatalf("doBdByIDClaim(gone) = %d, want 1", code)
	}
	if strings.Contains(stderr.String(), "may still have landed") {
		t.Fatalf("stderr = %q: a bead that is gone cannot hold a claim that landed", stderr.String())
	}

	// A read that fails too leaves the outcome unknown, and says so.
	mintClaimRouteBead(t, store, "gcg-c02", nil)
	unknown := lostAnswerGraph{GraphStore: graph, claimErr: errors.New("i/o timeout"), getErr: errors.New("database is locked")}
	stdout.Reset()
	stderr.Reset()
	if code := doBdByIDClaim(unknown, "gcg-c02", "rig/worker", false, "the graph binding", &stdout, &stderr); code != 1 {
		t.Fatalf("doBdByIDClaim = %d, want 1 when the claim cannot be confirmed", code)
	}
	if !strings.Contains(stderr.String(), "may still have landed") {
		t.Fatalf("stderr = %q, want a note that the claim may still have landed", stderr.String())
	}
}

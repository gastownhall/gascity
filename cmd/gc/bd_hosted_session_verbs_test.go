package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// D38 on `gc bd`: a session's claim, heartbeat and close of its own bead on an
// http scope (a Beads Cloud project behind the stamping gateway), and the
// refusal of every other server claim and every spelling gc cannot judge.

const (
	hostedAgentA    = "city/worker-1"
	hostedAgentB    = "city/worker-2"
	hostedSessionA  = "gc-sess-a"
	hostedSessionB  = "gc-sess-b"
	hostedDeveloper = "usr_d38developer"
	hostedCloseID   = "work-1"
)

// hostedSession is one agent of a local city: its GC_SESSION_ID and the
// BEADS_ACTOR its bd child runs under.
type hostedSession struct {
	sessionID string
	actor     string
}

var (
	hostedA = hostedSession{sessionID: hostedSessionA, actor: hostedAgentA}
	hostedB = hostedSession{sessionID: hostedSessionB, actor: hostedAgentB}
)

func (s hostedSession) getenv(key string) string {
	if key == "GC_SESSION_ID" {
		return s.sessionID
	}
	return ""
}

// hostedVerbHarness runs bdHostedSessionVerb for one agent over a stamping bd
// (the gateway's rule: --claim is stored under the developer's subject, a
// guarded assignment keeps the session) and a show seam.
type hostedVerbHarness struct {
	t     *testing.T
	bd    *stampingBd
	store *beads.BdStore
	show  func(args ...string) ([]byte, error)
}

func newHostedVerbHarness(t *testing.T, rows map[string]*stampedBdRow) *hostedVerbHarness {
	t.Helper()
	bd := &stampingBd{subject: hostedDeveloper, rows: rows}
	scope := hostedHookScope(t)
	return &hostedVerbHarness{t: t, bd: bd, store: beads.NewBdStore(scope, bd.run)}
}

func (h *hostedVerbHarness) run(agent hostedSession, remote bool, args ...string) (bdHostedSessionResult, string, string) {
	h.t.Helper()
	var stdout, stderr bytes.Buffer
	result := bdHostedSessionVerb(args, bdHostedSessionDeps{
		remote:   remote,
		getenv:   agent.getenv,
		actor:    agent.actor,
		store:    func() bdHostedSessionStore { return h.store },
		showJSON: h.show,
	}, &stdout, &stderr)
	return result, stdout.String(), stderr.String()
}

func TestBdHostedSessionVerbLeavesLocalScopesAndHumansToBd(t *testing.T) {
	h := newHostedVerbHarness(t, map[string]*stampedBdRow{
		"work-1": {ID: "work-1", Status: "open"},
	})
	human := hostedSession{actor: "julian"}
	for _, tc := range []struct {
		name   string
		agent  hostedSession
		remote bool
		args   []string
	}{
		{"local scope claim", hostedA, false, []string{"update", "work-1", "--claim"}},
		{"local scope heartbeat", hostedA, false, []string{"heartbeat", "work-1"}},
		{"local scope close", hostedA, false, []string{"close", "work-1"}},
		{"human claim", human, true, []string{"update", "work-1", "--claim"}},
		{"human close", human, true, []string{"close", "work-1"}},
		{"other verb", hostedA, true, []string{"show", "work-1"}},
		{"update without claim", hostedA, true, []string{"update", "work-1", "--status", "open"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, stdout, stderr := h.run(tc.agent, tc.remote, tc.args...)
			if result.served || !reflect.DeepEqual(result.args, tc.args) {
				t.Fatalf("result = %+v (stdout %q, stderr %q), want args %v passed to bd unchanged", result, stdout, stderr, tc.args)
			}
		})
	}
	if row := h.bd.snapshot("work-1"); row.Status != "open" || row.Assignee != "" {
		t.Fatalf("work-1 = %+v, want untouched", row)
	}
}

// TestBdHostedClaimKeepsTheSessionAsHolder: two agents run
// `gc bd update <id> --claim` on one bead. The first wins under its own
// identity, the second loses, and the server's stamped claim is never sent.
func TestBdHostedClaimKeepsTheSessionAsHolder(t *testing.T) {
	h := newHostedVerbHarness(t, map[string]*stampedBdRow{
		"work-1": {ID: "work-1", Status: "open"},
	})

	result, stdout, stderr := h.run(hostedA, true, "update", "work-1", "--claim", "--json")
	if !result.served || result.code != 0 {
		t.Fatalf("agent A's claim = %+v (stderr %q), want served, exit 0", result, stderr)
	}
	var printed []beads.Bead
	if err := json.Unmarshal([]byte(stdout), &printed); err != nil || len(printed) != 1 || printed[0].Assignee != hostedAgentA {
		t.Fatalf("agent A's claim printed %q (%v), want the row held by %s", stdout, err, hostedAgentA)
	}
	if row := h.bd.snapshot("work-1"); row.Status != "in_progress" || row.Assignee != hostedAgentA {
		t.Fatalf("work-1 after A's claim = %+v, want in_progress for %s", row, hostedAgentA)
	}

	// Idempotent re-claim by A.
	if again, _, stderr := h.run(hostedA, true, "update", "work-1", "--claim"); !again.served || again.code != 0 {
		t.Fatalf("agent A's re-claim = %+v (stderr %q), want exit 0", again, stderr)
	}

	lost, _, stderr := h.run(hostedB, true, "update", "work-1", "--claim")
	if !lost.served || lost.code != 1 || !strings.Contains(stderr, hostedAgentA) {
		t.Fatalf("agent B's claim = %+v (stderr %q), want exit 1 naming holder %s", lost, stderr, hostedAgentA)
	}
	if row := h.bd.snapshot("work-1"); row.Assignee != hostedAgentA {
		t.Fatalf("work-1 after B's claim = %+v, want still held by %s", row, hostedAgentA)
	}
	if h.bd.claims != 0 {
		t.Fatalf("bd update --claim reached the hosted scope %d times, want none", h.bd.claims)
	}
}

// TestBdHostedClaimOfABeadSlungToTheSessionBeadID claims a bead the router
// assigned to the session bead id while the bd child acts as the session name.
func TestBdHostedClaimOfABeadSlungToTheSessionBeadID(t *testing.T) {
	h := newHostedVerbHarness(t, map[string]*stampedBdRow{
		"work-1": {ID: "work-1", Status: "open", Assignee: hostedSessionA},
	})
	result, _, stderr := h.run(hostedA, true, "update", "work-1", "--claim")
	if !result.served || result.code != 0 {
		t.Fatalf("claim = %+v (stderr %q), want exit 0", result, stderr)
	}
	if row := h.bd.snapshot("work-1"); row.Status != "in_progress" || row.Assignee != hostedSessionA {
		t.Fatalf("work-1 = %+v, want in_progress for %s", row, hostedSessionA)
	}
	other, _, _ := h.run(hostedB, true, "update", "work-1", "--claim")
	if other.code != 1 {
		t.Fatalf("agent B's claim of A's slung bead = %+v, want exit 1", other)
	}
}

func TestBdHostedClaimBundledWithOtherWritesIsRefused(t *testing.T) {
	h := newHostedVerbHarness(t, map[string]*stampedBdRow{
		"work-1": {ID: "work-1", Status: "open"},
	})
	for _, args := range [][]string{
		{"update", "work-1", "--claim", "--notes", "x"},
		{"update", "work-1", "--claim", "--status", "in_progress"},
		{"update", "work-1", "work-2", "--claim"},
		{"update", "work-1", "--claim", "--actor", hostedAgentA},
		{"update", "work-1", "--claim=true"},
		{"update", "--claim"},
		// cobra still runs update's claim behind a leading global flag, so
		// these are bd's server claim and must not reach bd.
		{"--actor", hostedAgentA, "update", "work-1", "--claim"},
		{"-q", "update", "work-1", "--claim"},
		{"--claim", "update", "work-1"},
		// cobra skips the token after a flag the root does not know, so it
		// still runs update's claim here.
		{"--title", "x", "update", "work-1", "--claim"},
		// --title takes the "--" as its value, so --claim is still a flag.
		{"update", "work-1", "--title", "--", "--claim"},
		// gc does not honor "--" here: it cannot tell a terminator from a
		// value flag's value without bd's command tree, so it refuses.
		{"update", "work-1", "--", "--claim"},
	} {
		result, _, stderr := h.run(hostedA, true, args...)
		if !result.served || result.code != 1 || !strings.Contains(stderr, "refusing") || !strings.Contains(stderr, "Nothing was") {
			t.Fatalf("%v = %+v (stderr %q), want refused before bd", args, result, stderr)
		}
	}
	if row := h.bd.snapshot("work-1"); row.Status != "open" || h.bd.claims != 0 {
		t.Fatalf("work-1 = %+v, claims %d; want untouched", row, h.bd.claims)
	}

	// A --claim token that is another flag's value is not a claim, to bd or
	// to gc: the update goes to bd unchanged.
	for _, args := range [][]string{
		{"update", "work-1", "--title", "--claim"},
		{"--json", "update", "work-1", "--title", "--claim"},
	} {
		if result, _, stderr := h.run(hostedA, true, args...); result.served || !reflect.DeepEqual(result.args, args) {
			t.Fatalf("%v = %+v (stderr %q), want it left to bd unchanged", args, result, stderr)
		}
	}
}

// TestBdHostedClaimAcceptsTheScopeAndJSONFlagsAheadOfTheVerb: -C/--directory
// names the scope gc already resolved, and --json the output, so a claim
// spelled with them first is still the guarded assignment, never bd's claim.
func TestBdHostedClaimAcceptsTheScopeAndJSONFlagsAheadOfTheVerb(t *testing.T) {
	for _, args := range [][]string{
		{"-C", "/city/rig", "update", "work-1", "--claim"},
		{"--directory=/city/rig", "update", "work-1", "--claim"},
		{"--json", "update", "work-1", "--claim"},
		{"--json", "-C", "/city/rig", "update", "work-1", "--claim"},
	} {
		h := newHostedVerbHarness(t, map[string]*stampedBdRow{
			"work-1": {ID: "work-1", Status: "open"},
		})
		result, stdout, stderr := h.run(hostedA, true, args...)
		if !result.served || result.code != 0 {
			t.Fatalf("%v = %+v (stderr %q), want the guarded claim served", args, result, stderr)
		}
		if row := h.bd.snapshot("work-1"); row.Status != "in_progress" || row.Assignee != hostedAgentA || h.bd.claims != 0 {
			t.Fatalf("%v: work-1 = %+v, stamped claims %d; want in_progress for %s and no --claim sent", args, row, h.bd.claims, hostedAgentA)
		}
		var printed []beads.Bead
		jsonErr := json.Unmarshal([]byte(stdout), &printed)
		if wantJSON := args[0] == "--json"; wantJSON != (jsonErr == nil) {
			t.Fatalf("%v printed %q (json error %v), want JSON output %v", args, stdout, jsonErr, wantJSON)
		}
	}
}

// TestBdHostedVerbsWithoutAStore: a claim gc cannot serve is refused rather
// than sent as the server's stamped claim; a heartbeat is left to bd, whose
// holder fence refuses it there.
func TestBdHostedVerbsWithoutAStore(t *testing.T) {
	run := func(args ...string) (bdHostedSessionResult, string) {
		var stdout, stderr bytes.Buffer
		result := bdHostedSessionVerb(args, bdHostedSessionDeps{
			remote: true,
			getenv: hostedA.getenv,
			actor:  hostedA.actor,
			store:  func() bdHostedSessionStore { return nil },
		}, &stdout, &stderr)
		return result, stderr.String()
	}
	if result, stderr := run("update", "work-1", "--claim"); !result.served || result.code != 1 || !strings.Contains(stderr, "Nothing was claimed") {
		t.Fatalf("claim without a store = %+v (stderr %q), want refused", result, stderr)
	}
	if result, _ := run("heartbeat", "work-1"); result.served || !reflect.DeepEqual(result.args, []string{"heartbeat", "work-1"}) {
		t.Fatalf("heartbeat without a store = %+v, want it left to bd", result)
	}
}

func TestBdHostedHeartbeatIsHolderChecked(t *testing.T) {
	h := newHostedVerbHarness(t, map[string]*stampedBdRow{
		"held-by-a":    {ID: "held-by-a", Status: "in_progress", Assignee: hostedAgentA},
		"held-by-sess": {ID: "held-by-sess", Status: "in_progress", Assignee: hostedSessionA},
		"stamped":      {ID: "stamped", Status: "in_progress", Assignee: hostedDeveloper},
		"closed":       {ID: "closed", Status: "closed", Assignee: hostedAgentA},
	})
	for _, tc := range []struct {
		agent hostedSession
		id    string
		code  int
	}{
		{hostedA, "held-by-a", 0},
		{hostedA, "held-by-sess", 0},
		{hostedB, "held-by-a", 1},
		{hostedA, "stamped", 1},
		{hostedA, "closed", 1},
		{hostedA, "missing", 1},
	} {
		result, stdout, stderr := h.run(tc.agent, true, "heartbeat", tc.id)
		if !result.served || result.code != tc.code {
			t.Fatalf("%s heartbeat %s = %+v (stdout %q, stderr %q), want served exit %d", tc.agent.actor, tc.id, result, stdout, stderr, tc.code)
		}
		if tc.code == 0 && !strings.Contains(stdout, "Heartbeat "+tc.id) {
			t.Fatalf("heartbeat %s stdout = %q, want the heartbeat line", tc.id, stdout)
		}
	}
}

// hostedCloseShow answers `bd show <id> --json --include-dependents
// --brief-deps` with row, recording the argv.
func hostedCloseShow(t *testing.T, row map[string]any) (func(args ...string) ([]byte, error), *[]string) {
	t.Helper()
	var seen []string
	return func(args ...string) ([]byte, error) {
		seen = append([]string(nil), args...)
		return json.Marshal([]map[string]any{row})
	}, &seen
}

func hostedOwnCloseRow() map[string]any {
	return map[string]any{
		"id":              hostedCloseID,
		"status":          "in_progress",
		"issue_type":      "task",
		"assignee":        hostedSessionA,
		"revision":        "7311",
		"dependent_count": 0,
		"dependencies": []map[string]any{
			{"id": "mol-1", "status": "open", "dependency_type": "parent-child"},
			{"id": "dep-done", "status": "closed", "dependency_type": "blocks"},
		},
	}
}

func TestBdHostedOwnCloseIsForcedUnderTheRevisionFence(t *testing.T) {
	h := newHostedVerbHarness(t, nil)
	show, seen := hostedCloseShow(t, hostedOwnCloseRow())
	h.show = show
	args := []string{"close", "work-1", "--reason", "Done: shipped"}
	result, _, stderr := h.run(hostedA, true, args...)
	want := []string{"close", "--force", "--if-revision=7311", "work-1", "--reason", "Done: shipped"}
	if result.served || !reflect.DeepEqual(result.args, want) {
		t.Fatalf("own close = %+v (stderr %q), want bd args %v", result, stderr, want)
	}
	if !reflect.DeepEqual(*seen, []string{"work-1", "--json", "--include-dependents", "--brief-deps"}) {
		t.Fatalf("show argv = %v", *seen)
	}
	if !strings.Contains(stderr, "as its holder "+hostedSessionA) {
		t.Fatalf("stderr = %q, want the holder disclosed", stderr)
	}
	if !reflect.DeepEqual(args, []string{"close", "work-1", "--reason", "Done: shipped"}) {
		t.Fatalf("caller argv mutated: %v", args)
	}

	// A numeric revision (an older bd) is carried as its decimal spelling.
	row := hostedOwnCloseRow()
	row["revision"] = 42
	h.show, _ = hostedCloseShow(t, row)
	result, _, _ = h.run(hostedA, true, "close", "work-1")
	if want := []string{"close", "--force", "--if-revision=42", "work-1"}; !reflect.DeepEqual(result.args, want) {
		t.Fatalf("numeric revision close args = %v, want %v", result.args, want)
	}

	// A token spans the whole int64 range, so it can be negative: it rides
	// inline, where pflag cannot read it as a flag of its own.
	row = hostedOwnCloseRow()
	row["revision"] = "-3819021935081927"
	h.show, _ = hostedCloseShow(t, row)
	result, _, _ = h.run(hostedA, true, "close", "work-1", "-r", "x")
	if want := []string{"close", "--force", "--if-revision=-3819021935081927", "work-1", "-r", "x"}; !reflect.DeepEqual(result.args, want) {
		t.Fatalf("negative revision close args = %v, want %v", result.args, want)
	}

	// The fence goes right after the verb, so a value flag the caller left
	// dangling cannot take --force as its value; bd reports the missing value.
	h.show, _ = hostedCloseShow(t, hostedOwnCloseRow())
	result, _, _ = h.run(hostedA, true, "close", "work-1", "--reason")
	if want := []string{"close", "--force", "--if-revision=7311", "work-1", "--reason"}; !reflect.DeepEqual(result.args, want) {
		t.Fatalf("dangling --reason close args = %v, want %v", result.args, want)
	}
}

// TestBdHostedCloseStaysUnforcedOutsideTheOwnClaimCase covers every condition
// under which gc leaves the close to bd's unforced close (and so the server's
// refusal): another holder, and every policy --force would waive.
func TestBdHostedCloseStaysUnforcedOutsideTheOwnClaimCase(t *testing.T) {
	mutate := func(f func(map[string]any)) map[string]any {
		row := hostedOwnCloseRow()
		f(row)
		return row
	}
	cases := []struct {
		name  string
		agent hostedSession
		args  []string
		row   map[string]any
	}{
		{"another agent", hostedB, nil, nil},
		{"stamped holder", hostedA, nil, mutate(func(r map[string]any) { r["assignee"] = hostedDeveloper })},
		{"unassigned", hostedA, nil, mutate(func(r map[string]any) { r["assignee"] = "" })},
		{"already closed", hostedA, nil, mutate(func(r map[string]any) { r["status"] = "closed" })},
		{"pinned column", hostedA, nil, mutate(func(r map[string]any) { r["pinned"] = true })},
		{"pinned status", hostedA, nil, mutate(func(r map[string]any) { r["status"] = "pinned" })},
		{"template", hostedA, nil, mutate(func(r map[string]any) { r["is_template"] = true })},
		{"gate", hostedA, nil, mutate(func(r map[string]any) { r["issue_type"] = "gate" })},
		{"gated", hostedA, nil, mutate(func(r map[string]any) { r["gated_by"] = []map[string]any{{"id": "g-1"}} })},
		{"blocked", hostedA, nil, mutate(func(r map[string]any) { r["is_blocked"] = true })},
		{"open blocker", hostedA, nil, mutate(func(r map[string]any) {
			r["dependencies"] = []map[string]any{{"id": "b-1", "status": "open", "dependency_type": "blocks"}}
		})},
		{"open waits-for", hostedA, nil, mutate(func(r map[string]any) {
			r["dependencies"] = []map[string]any{{"id": "b-1", "status": "in_progress", "dependency_type": "waits-for"}}
		})},
		{"open child", hostedA, nil, mutate(func(r map[string]any) {
			r["dependent_count"] = 1
			r["dependents"] = []map[string]any{{"id": "c-1", "status": "open", "dependency_type": "parent-child"}}
		})},
		{"dependents not streamed", hostedA, nil, mutate(func(r map[string]any) { r["dependent_count"] = 2 })},
		{"no dependent count", hostedA, nil, mutate(func(r map[string]any) { delete(r, "dependent_count") })},
		{"no revision", hostedA, nil, mutate(func(r map[string]any) { delete(r, "revision") })},
		{"other id", hostedA, nil, mutate(func(r map[string]any) { r["id"] = "work-2" })},
		{"already forced", hostedA, []string{"close", "work-1", "--force"}, nil},
		{"already forced, short inline", hostedA, []string{"close", "work-1", "-f=true"}, nil},
		{"force declined", hostedA, []string{"close", "work-1", "--force=false"}, nil},
		{"already fenced", hostedA, []string{"close", "work-1", "--if-revision", "9"}, nil},
		{"suggest-next", hostedA, []string{"close", "work-1", "--suggest-next"}, nil},
		{"suggest-next inline", hostedA, []string{"close", "work-1", "--suggest-next=true"}, nil},
		{"batch", hostedA, []string{"close", "work-1", "work-2"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHostedVerbHarness(t, nil)
			row := tc.row
			if row == nil {
				row = hostedOwnCloseRow()
			}
			h.show, _ = hostedCloseShow(t, row)
			args := tc.args
			if args == nil {
				args = []string{"close", "work-1"}
			}
			result, _, stderr := h.run(tc.agent, true, args...)
			if result.served || !reflect.DeepEqual(result.args, args) {
				t.Fatalf("close = %+v (stderr %q), want %v left to bd unchanged", result, stderr, args)
			}
		})
	}

	t.Run("show fails", func(t *testing.T) {
		h := newHostedVerbHarness(t, nil)
		h.show = func(...string) ([]byte, error) { return nil, errors.New("bd show: unknown flag: --brief-deps") }
		args := []string{"close", "work-1"}
		if result, _, _ := h.run(hostedA, true, args...); result.served || !reflect.DeepEqual(result.args, args) {
			t.Fatalf("close with a failed read = %+v, want bd's unforced close", result)
		}
	})
}

// TestBdHostedStampedClaimLanesAreRefusedForASession: bd's other claims
// (ready --claim, close --claim-next, close --continue's auto-claim of the next
// step) are sent by bd as the server's claim, which the gateway stamps with the
// developer's subject. For a session on an http scope gc refuses them, names
// the guarded replacement, and sends nothing. Without bd's command tree on this
// line, every token that spells one of those flags counts wherever it sits, so
// a value flag's value cannot hide a claim, and a spelling that might not claim
// is refused too (fail closed).
func TestBdHostedStampedClaimLanesAreRefusedForASession(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		hint string
	}{
		{"ready --claim", []string{"ready", "--claim"}, "gc hook --claim"},
		{"ready --claim --json with filters", []string{"ready", "--label", "role=worker", "--claim", "--json"}, "gc bd update <id> --claim"},
		{"ready --claim=true", []string{"ready", "--claim=true"}, "gc hook --claim"},
		{"ready --claim=false", []string{"ready", "--claim=false"}, "gc hook --claim"},
		{"ready --claim after --", []string{"ready", "--", "--claim"}, "gc hook --claim"},
		{"-- taken as --label's value", []string{"ready", "--label", "--", "--claim"}, "gc hook --claim"},
		{"--claim as --label's value", []string{"ready", "--label", "--claim"}, "gc hook --claim"},
		{"ready --claim --help", []string{"ready", "--claim", "--help"}, "gc hook --claim"},
		{"close --claim-next", []string{"close", "work-1", "--claim-next"}, "gc hook --claim"},
		{"close --claim-next batch", []string{"close", "work-1", "work-2", "--claim-next", "--reason", "done"}, "gc hook --claim"},
		{"close --claim-next forced", []string{"close", "work-1", "--force", "--claim-next"}, "gc hook --claim"},
		{"close --claim-next=false", []string{"close", "work-1", "--claim-next=false"}, "gc hook --claim"},
		{"close --continue", []string{"close", "work-1", "--continue"}, "gc bd ready --mol <molecule>"},
		{"close --continue --no-auto", []string{"close", "work-1", "--continue", "--no-auto"}, "gc bd ready --mol <molecule>"},
		{"close --continue=false", []string{"close", "work-1", "--continue=false", "--force"}, "gc bd ready --mol <molecule>"},
		{"--no-auto taken as --reason's value", []string{"close", "work-1", "--reason", "--no-auto", "--continue"}, "gc bd ready --mol <molecule>"},
		{"-- taken as -r's value", []string{"close", "work-1", "-r", "--", "--continue"}, "gc bd ready --mol <molecule>"},
		{"--continue as --reason's value", []string{"close", "work-1", "--reason", "--continue"}, "gc bd ready --mol <molecule>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHostedVerbHarness(t, map[string]*stampedBdRow{
				"work-1": {ID: "work-1", Status: "in_progress", Assignee: hostedAgentA},
			})
			showCalls := 0
			h.show = func(...string) ([]byte, error) { showCalls++; return nil, errors.New("not read") }
			result, stdout, stderr := h.run(hostedA, true, tc.args...)
			if !result.served || result.code != 1 {
				t.Fatalf("%v = %+v (stdout %q, stderr %q), want refused with exit 1", tc.args, result, stdout, stderr)
			}
			if !strings.Contains(stderr, "refusing") || !strings.Contains(stderr, tc.hint) || !strings.Contains(stderr, "Nothing was closed or claimed") {
				t.Fatalf("refusal stderr = %q, want a refusal naming %q", stderr, tc.hint)
			}
			if strings.Count(stderr, "\n") != 1 {
				t.Fatalf("refusal stderr = %q, want one line", stderr)
			}
			if stdout != "" || showCalls != 0 {
				t.Fatalf("refusal wrote stdout %q / read show %d times, want neither", stdout, showCalls)
			}
			if row := h.bd.snapshot("work-1"); row.Status != "in_progress" || row.Assignee != hostedAgentA {
				t.Fatalf("work-1 = %+v, want untouched", row)
			}
		})
	}
}

// TestBdHostedSpellingsGcCannotJudgeAreRefusedForASession: bd's `done` and
// `hb` aliases, and a flag ahead of the verb on an argv that spells a close, a
// heartbeat or a claim flag, run the same commands under bd but would pass by
// every guard gc keys on the verb at argv[0]. On this line gc has no mirror of
// bd's command tree to respell them, so for a session on an http scope it
// refuses them and names the plain spelling.
func TestBdHostedSpellingsGcCannotJudgeAreRefusedForASession(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		hint string
	}{
		{"done", []string{"done", "work-1"}, "gc bd close <id>"},
		{"done --continue", []string{"done", "work-1", "--continue"}, "gc bd close <id>"},
		{"done --continue --no-auto", []string{"done", "work-1", "--continue", "--no-auto"}, "gc bd close <id>"},
		{"hb", []string{"hb", "work-1"}, "gc bd heartbeat <id>"},
		{"--json close", []string{"--json", "close", "work-1"}, "gc bd <verb> <id> [flags]"},
		{"--json close batch", []string{"--json", "close", "work-1", "work-2"}, "gc bd <verb> <id> [flags]"},
		{"-q heartbeat", []string{"-q", "heartbeat", "work-1"}, "gc bd <verb> <id> [flags]"},
		{"--json hb", []string{"--json", "hb", "work-1"}, "gc bd <verb> <id> [flags]"},
		{"-C close", []string{"-C", "/city/rig", "close", "work-1"}, "gc bd <verb> <id> [flags]"},
		{"global flag first, ready --claim", []string{"--actor", "x", "ready", "--claim"}, "gc bd <verb> <id> [flags]"},
		{"--json ready --claim", []string{"--json", "ready", "--claim"}, "gc bd <verb> <id> [flags]"},
		{"inline --claim ahead of ready", []string{"--claim=true", "ready"}, "gc bd <verb> <id> [flags]"},
		{"inline --continue ahead of close", []string{"--continue=true", "close", "work-1"}, "gc bd <verb> <id> [flags]"},
		{"close's --reason ahead of the verb", []string{"--reason", "x", "close", "work-1"}, "gc bd <verb> <id> [flags]"},
		{"-q close --claim-next", []string{"-q", "close", "work-1", "--claim-next"}, "gc bd <verb> <id> [flags]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHostedVerbHarness(t, map[string]*stampedBdRow{
				"work-1": {ID: "work-1", Status: "in_progress", Assignee: hostedAgentA},
			})
			showCalls := 0
			h.show = func(...string) ([]byte, error) { showCalls++; return nil, errors.New("not read") }
			result, stdout, stderr := h.run(hostedA, true, tc.args...)
			if !result.served || result.code != 1 {
				t.Fatalf("%v = %+v (stdout %q, stderr %q), want refused with exit 1", tc.args, result, stdout, stderr)
			}
			if !strings.Contains(stderr, "refusing") || !strings.Contains(stderr, tc.hint) || !strings.Contains(stderr, "Nothing was sent to bd") {
				t.Fatalf("refusal stderr = %q, want a refusal naming %q", stderr, tc.hint)
			}
			if stdout != "" || showCalls != 0 {
				t.Fatalf("refusal wrote stdout %q / read show %d times, want neither", stdout, showCalls)
			}
			if row := h.bd.snapshot("work-1"); row.Status != "in_progress" || row.Assignee != hostedAgentA {
				t.Fatalf("work-1 = %+v, want untouched", row)
			}
		})
	}
}

// TestBdHostedStampedClaimLanesStayBdsOutsideASessionsClaim: a non-http
// scope, a human, a ready without --claim, a leading flag on a verb gc does
// not guard, and a claim-looking value on a verb that cannot claim keep bd's
// own behavior.
func TestBdHostedStampedClaimLanesStayBdsOutsideASessionsClaim(t *testing.T) {
	human := hostedSession{actor: "julian"}
	for _, tc := range []struct {
		name   string
		agent  hostedSession
		remote bool
		args   []string
	}{
		{"local ready --claim", hostedA, false, []string{"ready", "--claim"}},
		{"local close --claim-next", hostedA, false, []string{"close", "work-1", "--claim-next"}},
		{"local close --continue", hostedA, false, []string{"close", "work-1", "--continue"}},
		{"local done", hostedA, false, []string{"done", "work-1"}},
		{"local hb", hostedA, false, []string{"hb", "work-1"}},
		{"local --json close", hostedA, false, []string{"--json", "close", "work-1"}},
		{"human ready --claim", human, true, []string{"ready", "--claim"}},
		{"human close --claim-next", human, true, []string{"close", "work-1", "--claim-next"}},
		{"human close --continue", human, true, []string{"close", "work-1", "--continue"}},
		{"human done", human, true, []string{"done", "work-1"}},
		{"ready", hostedA, true, []string{"ready", "--json"}},
		{"--json list", hostedA, true, []string{"--json", "list", "--status", "open"}},
		{"-q show", hostedA, true, []string{"-q", "show", "work-1"}},
		{"--claim-next as --title's value", hostedA, true, []string{"create", "--title", "--claim-next"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHostedVerbHarness(t, nil)
			h.show = func(...string) ([]byte, error) { return nil, errors.New("not read") }
			result, stdout, stderr := h.run(tc.agent, tc.remote, tc.args...)
			if result.served || !reflect.DeepEqual(result.args, tc.args) {
				t.Fatalf("result = %+v (stdout %q, stderr %q), want args %v passed to bd unchanged", result, stdout, stderr, tc.args)
			}
		})
	}
}

func TestSessionOwnIdentities(t *testing.T) {
	if own := sessionOwnIdentities(hostedSession{}.getenv, "someone"); own != nil {
		t.Fatalf("no session: own = %v, want nil", own)
	}
	own := sessionOwnIdentities(hostedA.getenv, " "+hostedAgentA+" ")
	if !own[hostedSessionA] || !own[hostedAgentA] || len(own) != 2 {
		t.Fatalf("own = %v, want session id and actor", own)
	}
}

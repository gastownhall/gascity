package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/storebinding"
)

func TestHookClaimWithBdStoreReloadsCanonicalBeadAfterPartialMutation(t *testing.T) {
	originalRunner := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = originalRunner })

	// The row the work query observed: open, unassigned, revision 7, carrying
	// the routing and workflow identity the fence pins.
	observedRow := `{"id":"work-1","status":"open","assignee":"","revision":7,"metadata":{"gc.routed_to":"rig/worker","gc.root_bead_id":"root-1","gc.continuation_group":"review"}}`
	// The canonical post-claim row the final read answers with. The fenced
	// write's own stdout is deliberately partial — the claim's answer is the
	// re-read, never the write's reply.
	canonicalRow := `{"id":"work-1","status":"in_progress","assignee":"worker-1","revision":8,"metadata":{"gc.routed_to":"rig/worker","gc.root_bead_id":"root-1","gc.continuation_group":"review","gc.claim_generation":"1","gc.session_id":"sess-1"}}`

	var calls [][]string
	shows := 0
	hookClaimCommandRunnerWithEnvContext = func(_ context.Context, _ map[string]string) beads.CommandRunner {
		return func(_ string, name string, args ...string) ([]byte, error) {
			if name != "bd" {
				t.Fatalf("command name = %q, want bd", name)
			}
			calls = append(calls, append([]string(nil), args...))
			switch {
			case len(args) == 2 && args[1] == "--help":
				// The conditional-write capability probe: one bd verb --help per
				// probe verb, each advertising --if-revision.
				return []byte("  --if-revision N   update only while revision is N\n"), nil
			case args[0] == "show":
				shows++
				if shows == 1 {
					// The observation read the fence matches.
					return []byte(`[` + observedRow + `]`), nil
				}
				// Every later read (the session-key note read inside the fenced
				// update, and the canonical post-claim readback) answers the
				// committed row.
				return []byte(`[` + canonicalRow + `]`), nil
			case args[0] == "update":
				return []byte(`[{"id":"work-1"}]`), nil
			default:
				t.Fatalf("unexpected bd args: %#v", args)
				return nil, nil
			}
		}
	}

	req := hookClaimRequest{
		Observed: beads.Bead{
			ID:       "work-1",
			Status:   "open",
			Assignee: "",
			Revision: 7,
			Metadata: map[string]string{
				"gc.routed_to":          "rig/worker",
				"gc.root_bead_id":       "root-1",
				"gc.continuation_group": "review",
			},
		},
		Actor:    "worker-1",
		Identity: map[string]string{"gc.session_id": "sess-1"},
	}
	claimed, ok, err := hookClaimWithBdStore(context.Background(), "/rig", nil, req)
	if err != nil {
		t.Fatalf("hookClaimWithBdStore: %v", err)
	}
	if !ok {
		t.Fatal("hookClaimWithBdStore ok = false, want true")
	}
	if claimed.Metadata["gc.root_bead_id"] != "root-1" || claimed.Metadata["gc.continuation_group"] != "review" {
		t.Fatalf("claimed metadata = %#v, want canonical root and continuation group", claimed.Metadata)
	}
	if claimed.Status != "in_progress" || claimed.Assignee != "worker-1" || claimed.Metadata[beadmeta.ClaimGenerationMetadataKey] != "1" {
		t.Fatalf("claimed = status %q assignee %q generation %q, want in_progress/worker-1/1", claimed.Status, claimed.Assignee, claimed.Metadata[beadmeta.ClaimGenerationMetadataKey])
	}
	if shows < 2 {
		t.Fatalf("bd show ran %d times, want the observation read and the canonical post-claim read", shows)
	}
	// The claim's last store interaction is the canonical re-read: the answer
	// the caller receives is what the ledger holds, never the fenced write's
	// own partial stdout.
	if last := calls[len(calls)-1]; last[0] != "show" {
		t.Fatalf("last bd call = %q, want the canonical post-claim read", last)
	}
	// One fenced update commits the whole claim: status, assignee, identity and
	// the generation bump together, fenced on revision 7 — and never bd's own
	// --claim, whose unfenced two-write shape is exactly what #8960 removed.
	var update []string
	for _, c := range calls {
		// The capability probe (bd update --help) is a read, not the claim.
		isProbe := len(c) > 1 && c[1] == "--help"
		if c[0] == "update" && !isProbe {
			if update != nil {
				t.Fatalf("bd update ran twice: %#v / %#v", update, c)
			}
			update = c
		}
	}
	if update == nil {
		t.Fatal("bd update never ran, want exactly one fenced claim write")
	}
	joined := strings.Join(update, " ")
	for _, want := range []string{"work-1", "in_progress", "worker-1", "gc.claim_generation=1", "gc.session_id=sess-1", "--if-revision 7"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("fenced claim write = %q, want it to carry %q", joined, want)
		}
	}
	if strings.Contains(joined, "--claim") {
		t.Fatalf("fenced claim write = %q, want no bd --claim on the fenced path", joined)
	}
}

func TestDoHookClaimStopsAfterCommittedClaimReadbackFailure(t *testing.T) {
	runner := func(string, string) (string, error) {
		return `[
			{"id":"work-1","status":"open","metadata":{"gc.routed_to":"worker"}},
			{"id":"work-2","status":"open","metadata":{"gc.routed_to":"worker"}}
		]`, nil
	}
	var attempts []string
	drained := false
	ops := hookClaimOps{
		Runner: runner,
		Claim: hookClaimByID(func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			attempts = append(attempts, beadID)
			return beads.Bead{ID: beadID, Assignee: assignee}, true, errors.New("canonical read failed")
		}),
		DrainAck: func(io.Writer) error {
			drained = true
			return nil
		},
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", "/rig", hookClaimOptions{
		Assignee:     "worker-1",
		RouteTargets: []string{"worker"},
		DrainAck:     true,
		JSON:         true,
	}, ops, &stdout, &stderr)

	if code != 1 {
		t.Fatalf("doHookClaim = %d, want 1", code)
	}
	if got := strings.Join(attempts, ","); got != "work-1" {
		t.Fatalf("claim attempts = %q, want only committed work-1", got)
	}
	if drained {
		t.Fatal("drain acknowledged after committed claim readback failure")
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "claimed work-1 but loading canonical bead failed") {
		t.Fatalf("stderr = %q, want committed-claim diagnostic", stderr.String())
	}
}

func TestDoHookClaimUsesSelectedStoreContextForMutationAndContinuation(t *testing.T) {
	var claimedDir string
	var claimedEnv []string
	var listedDir string
	var listedEnv []string
	var assignedDir string
	var assignedEnv []string
	var assignedBead string

	storeDir := "rig-store"
	storeEnv := []string{"BEADS_DIR=rig-store", "GC_RIG_ROOT=rig-root"}
	candidates := []beads.Bead{{
		ID:       "bead-1",
		Status:   "open",
		Metadata: map[string]string{"gc.kind": "workflow", "gc.run_target": "route-1", "gc.root_bead_id": "root-1", "gc.continuation_group": "group-a"},
	}}
	output, err := json.Marshal(candidates)
	if err != nil {
		t.Fatalf("marshal candidates: %v", err)
	}

	ops := hookClaimOps{
		Runner: func(string, string) (string, error) { return string(output), nil },
		Claim: hookClaimByID(func(_ context.Context, dir string, env []string, beadID, assignee string) (beads.Bead, bool, error) {
			claimedDir = dir
			claimedEnv = append([]string(nil), env...)
			return beads.Bead{ID: beadID, Assignee: assignee, Status: "in_progress", Metadata: candidates[0].Metadata}, true, nil
		}),
		ListContinuation: func(_ context.Context, dir string, env []string, rootID, group string) ([]beads.Bead, error) {
			listedDir = dir
			listedEnv = append([]string(nil), env...)
			if rootID != "root-1" || group != "group-a" {
				t.Fatalf("continuation lookup = (%q, %q), want (root-1, group-a)", rootID, group)
			}
			return []beads.Bead{{ID: "sib-1", Status: "open", Metadata: candidates[0].Metadata}}, nil
		},
		AssignContinuation: func(_ context.Context, dir string, env []string, beadID, assignee string) error {
			assignedDir = dir
			assignedEnv = append([]string(nil), env...)
			assignedBead = beadID
			if assignee != "worker-1" {
				t.Fatalf("assignee = %q, want worker-1", assignee)
			}
			return nil
		},
		DrainAck:                 func(io.Writer) error { return nil },
		EnqueueContinuationNudge: func(string, string, io.Writer) {},
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", storeDir, hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"route-1"},
		Env:                storeEnv,
		JSON:               true,
	}, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim() = %d, want 0; stderr=%s", code, stderr.String())
	}
	if claimedDir != storeDir {
		t.Fatalf("claimedDir = %q, want %q", claimedDir, storeDir)
	}
	if listedDir != storeDir {
		t.Fatalf("listedDir = %q, want %q", listedDir, storeDir)
	}
	if assignedDir != storeDir {
		t.Fatalf("assignedDir = %q, want %q", assignedDir, storeDir)
	}
	if !reflect.DeepEqual(claimedEnv, storeEnv) {
		t.Fatalf("claimedEnv = %#v, want %#v", claimedEnv, storeEnv)
	}
	if !reflect.DeepEqual(listedEnv, storeEnv) {
		t.Fatalf("listedEnv = %#v, want %#v", listedEnv, storeEnv)
	}
	if !reflect.DeepEqual(assignedEnv, storeEnv) {
		t.Fatalf("assignedEnv = %#v, want %#v", assignedEnv, storeEnv)
	}
	if assignedBead != "sib-1" {
		t.Fatalf("assignedBead = %q, want sib-1", assignedBead)
	}
}

func TestHookClaimEnvMapUsesOnlyTheQueryEnvironment(t *testing.T) {
	t.Setenv("BEADS_DOLT_SERVER_HOST", "ambient-dolt.example.com")
	t.Setenv("BEADS_DOLT_SERVER_DATABASE", "ambient_database")
	t.Setenv("BEADS_DOLT_SERVER_TLS", "1")
	t.Setenv("BEADS_POSTGRES_HOST", "ambient-postgres.example.com")

	got := hookClaimEnvMap([]string{
		"BEADS_DOLT_SERVER_PORT=30778",
		"BEADS_POSTGRES_PORT=5432",
	}, "/rig", "worker")

	if value, ok := got["BEADS_DOLT_SERVER_HOST"]; ok {
		t.Fatalf("BEADS_DOLT_SERVER_HOST = %q, want absent ambient value", value)
	}
	if value, ok := got["BEADS_POSTGRES_HOST"]; ok {
		t.Fatalf("BEADS_POSTGRES_HOST = %q, want absent ambient value", value)
	}
	if value, ok := got["BEADS_DOLT_SERVER_DATABASE"]; ok {
		t.Fatalf("BEADS_DOLT_SERVER_DATABASE = %q, want absent ambient value", value)
	}
	if value, ok := got["BEADS_DOLT_SERVER_TLS"]; ok {
		t.Fatalf("BEADS_DOLT_SERVER_TLS = %q, want absent ambient value", value)
	}
	if got["BEADS_DOLT_SERVER_PORT"] != "30778" {
		t.Fatalf("BEADS_DOLT_SERVER_PORT = %q, want 30778", got["BEADS_DOLT_SERVER_PORT"])
	}
	if got["BEADS_POSTGRES_PORT"] != "5432" {
		t.Fatalf("BEADS_POSTGRES_PORT = %q, want 5432", got["BEADS_POSTGRES_PORT"])
	}
}

// TestHookClaimRunnerIsTheExactEnvRunner pins the wiring at the top of this
// file. Every other test in the package replaces
// hookClaimCommandRunnerWithEnvContext with a stub, so reverting it to the
// layered ExecCommandRunnerWithEnvContext would silently restore #5142
// (ambient BEADS_DOLT_* / BEADS_POSTGRES_* selectors reappearing in the claim
// mutation) with the suite still green.
func TestHookClaimRunnerIsTheExactEnvRunner(t *testing.T) {
	got := reflect.ValueOf(hookClaimCommandRunnerWithEnvContext).Pointer()
	want := reflect.ValueOf(beads.ExecCommandRunnerWithExactEnvContext).Pointer()
	if got != want {
		t.Fatal("hookClaimCommandRunnerWithEnvContext must be beads.ExecCommandRunnerWithExactEnvContext; " +
			"the layered runner re-admits ambient store selectors into the claim mutation (#5142)")
	}
}

// TestDoHookClaimSkipsBlockedRoutedHeadAndClaimsReadyBehindIt guards the
// widened-routed-tier fix: a routed tier's oldest candidate can be
// is_blocked (e.g. gated on a PR), and the hook must fall through to a
// Ready routed bead behind it rather than idle-exiting on the blocked head.
func TestDoHookClaimSkipsBlockedRoutedHeadAndClaimsReadyBehindIt(t *testing.T) {
	candidates := []beads.Bead{
		{ID: "blocked-head", Status: "open", IsBlocked: boolPtr(true), Metadata: map[string]string{"gc.routed_to": "route-1"}},
		{ID: "ready-behind", Status: "open", Metadata: map[string]string{"gc.routed_to": "route-1"}},
	}
	output, err := json.Marshal(candidates)
	if err != nil {
		t.Fatalf("marshal candidates: %v", err)
	}

	var claimedBead string
	ops := hookClaimOps{
		Runner: func(string, string) (string, error) { return string(output), nil },
		Claim: hookClaimByID(func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			claimedBead = beadID
			return beads.Bead{ID: beadID, Assignee: assignee, Status: "in_progress"}, true, nil
		}),
		DrainAck: func(io.Writer) error { return nil },
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", ".", hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"route-1"},
		JSON:               true,
	}, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim() = %d, want 0; stderr=%s", code, stderr.String())
	}
	if claimedBead != "ready-behind" {
		t.Fatalf("claimedBead = %q, want ready-behind (blocked-head must be skipped)", claimedBead)
	}
}

func TestPreassignHookContinuationGroupPinsSiblingsToSessionID(t *testing.T) {
	tests := []struct {
		name         string
		opts         hookClaimOptions
		wantAssignee string
	}{{
		// The pin means "run this on THIS session". Only the session bead ID is an
		// identity the consumers agree on: ComputeAwakeSet matches it, and the
		// session's own re-poll queries $GC_SESSION_ID. The runtime slot label in
		// Assignee matches neither.
		name:         "session id wins over the runtime slot label",
		opts:         hookClaimOptions{Assignee: "gascity--gc__implementation-worker-5-pool", SessionID: "gcs-session-74f608f2"},
		wantAssignee: "gcs-session-74f608f2",
	}, {
		name:         "blank session id falls back to the claim assignee",
		opts:         hookClaimOptions{Assignee: "worker-1", SessionID: "   "},
		wantAssignee: "worker-1",
	}}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			claimed := beads.Bead{
				ID:       "work-1",
				Status:   "in_progress",
				Metadata: map[string]string{"gc.kind": "workflow", "gc.root_bead_id": "root-1", "gc.continuation_group": "group-a", "gc.run_target": "route-1"},
			}
			var gotAssignees []string
			opts := tc.opts
			opts.RouteTargets = []string{"route-1"}
			ops := hookClaimOps{
				ListContinuation: func(_ context.Context, _ string, _ []string, rootID, group string) ([]beads.Bead, error) {
					if rootID != "root-1" || group != "group-a" {
						t.Fatalf("continuation lookup = (%q, %q), want (root-1, group-a)", rootID, group)
					}
					return []beads.Bead{
						{ID: "sib-1", Status: "open", Metadata: claimed.Metadata},
						{ID: "sib-2", Status: "open", Metadata: claimed.Metadata},
					}, nil
				},
				AssignContinuation: func(_ context.Context, _ string, _ []string, _, assignee string) error {
					gotAssignees = append(gotAssignees, assignee)
					return nil
				},
			}

			assigned, err := preassignHookContinuationGroup(claimed, opts, ops, ".")
			if err != nil {
				t.Fatalf("preassignHookContinuationGroup() error = %v", err)
			}
			if want := []string{"sib-1", "sib-2"}; !reflect.DeepEqual(assigned, want) {
				t.Fatalf("assigned = %#v, want %#v", assigned, want)
			}
			want := []string{tc.wantAssignee, tc.wantAssignee}
			if !reflect.DeepEqual(gotAssignees, want) {
				t.Fatalf("pinned assignees = %#v, want %#v", gotAssignees, want)
			}
		})
	}
}

// TestDoHookClaimReclaimsStaleAssigneeAndClaimsSameCycle covers ga-7rj87d
// FR1/FR2/FR3: a route-matched candidate whose only claim-eligibility
// failure is an existing Assignee gets a scoped reclaim attempt, and a
// successful reclaim is retried as a normal claim in the SAME hook cycle.
func TestDoHookClaimReclaimsStaleAssigneeAndClaimsSameCycle(t *testing.T) {
	runner := func(string, string) (string, error) {
		return `[{"id":"work-1","assignee":"dead-worker","metadata":{"gc.routed_to":"worker"}}]`, nil
	}
	var reclaimCalls []string
	var claimCalls []string
	ops := hookClaimOps{
		Runner: runner,
		ReclaimStale: func(_ context.Context, _ string, _ []string, beadID string) (bool, string, error) {
			reclaimCalls = append(reclaimCalls, beadID)
			return true, "dead-worker", nil
		},
		Claim: hookClaimByID(func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			claimCalls = append(claimCalls, beadID)
			return beads.Bead{ID: beadID, Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker"}}, true, nil
		}),
		DrainAck: func(io.Writer) error { return nil },
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", ".", hookClaimOptions{
		Assignee:               "worker-1",
		RouteTargets:           []string{"worker"},
		AutoReclaimStaleClaims: true,
		JSON:                   true,
	}, ops, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("doHookClaim() = %d, want 0; stderr=%s", code, stderr.String())
	}
	if got := strings.Join(reclaimCalls, ","); got != "work-1" {
		t.Fatalf("reclaim calls = %q, want scoped to work-1 only (FR2)", got)
	}
	if got := strings.Join(claimCalls, ","); got != "work-1" {
		t.Fatalf("claim calls = %q, want claim retried on work-1 in the same cycle (FR3)", got)
	}
}

// TestDoHookClaimLeavesCandidateUntouchedWhenNothingReclaimed covers
// ga-7rj87d FR4: when the scoped reclaim reports nothing reclaimed, the
// candidate must be left untouched (no claim attempt) and the hook
// continues — current behavior for an unreclaimable stale candidate.
func TestDoHookClaimLeavesCandidateUntouchedWhenNothingReclaimed(t *testing.T) {
	runner := func(string, string) (string, error) {
		return `[{"id":"work-1","assignee":"live-worker","metadata":{"gc.routed_to":"worker"}}]`, nil
	}
	var reclaimCalls []string
	claimCalled := false
	ops := hookClaimOps{
		Runner: runner,
		ReclaimStale: func(_ context.Context, _ string, _ []string, beadID string) (bool, string, error) {
			reclaimCalls = append(reclaimCalls, beadID)
			return false, "", nil
		},
		Claim: hookClaimByID(func(_ context.Context, _ string, _ []string, _, _ string) (beads.Bead, bool, error) {
			claimCalled = true
			return beads.Bead{}, false, nil
		}),
		DrainAck: func(io.Writer) error { return nil },
	}

	var stdout, stderr bytes.Buffer
	doHookClaim("query", ".", hookClaimOptions{
		Assignee:               "worker-1",
		RouteTargets:           []string{"worker"},
		AutoReclaimStaleClaims: true,
		JSON:                   true,
	}, ops, &stdout, &stderr)

	if len(reclaimCalls) != 1 || reclaimCalls[0] != "work-1" {
		t.Fatalf("reclaim calls = %v, want exactly one scoped attempt on work-1", reclaimCalls)
	}
	if claimCalled {
		t.Fatal("Claim should not be attempted when nothing was reclaimed (FR4)")
	}
}

// TestDoHookClaimFlagOffNeverAttemptsReclaim covers ga-7rj87d NFR4/NFR5: the
// feature is off by default, and the flag-off path must never call
// ReclaimStale at all (byte-for-byte unchanged behavior/latency).
func TestDoHookClaimFlagOffNeverAttemptsReclaim(t *testing.T) {
	runner := func(string, string) (string, error) {
		return `[{"id":"work-1","assignee":"dead-worker","metadata":{"gc.routed_to":"worker"}}]`, nil
	}
	reclaimCalled := false
	ops := hookClaimOps{
		Runner: runner,
		ReclaimStale: func(_ context.Context, _ string, _ []string, _ string) (bool, string, error) {
			reclaimCalled = true
			return true, "dead-worker", nil
		},
		DrainAck: func(io.Writer) error { return nil },
	}

	var stdout, stderr bytes.Buffer
	doHookClaim("query", ".", hookClaimOptions{
		Assignee:     "worker-1",
		RouteTargets: []string{"worker"},
		JSON:         true,
	}, ops, &stdout, &stderr)

	if reclaimCalled {
		t.Fatal("ReclaimStale must not be called when AutoReclaimStaleClaims is off (NFR4/NFR5)")
	}
}

// TestDoHookClaimEmitsReclaimedStaleEventOnSuccess covers ga-7rj87d FR5: a
// successful reclaim-then-claim must fire the typed
// hook.claim.reclaimed_stale event exactly once, naming the bead, the
// previous (stale) owner, and the new assignee.
func TestDoHookClaimEmitsReclaimedStaleEventOnSuccess(t *testing.T) {
	runner := func(string, string) (string, error) {
		return `[{"id":"work-1","assignee":"dead-worker","metadata":{"gc.routed_to":"worker"}}]`, nil
	}
	var emitted []string
	ops := hookClaimOps{
		Runner: runner,
		ReclaimStale: func(_ context.Context, _ string, _ []string, _ string) (bool, string, error) {
			return true, "dead-worker", nil
		},
		Claim: hookClaimByID(func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			return beads.Bead{ID: beadID, Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker"}}, true, nil
		}),
		EmitHookClaimReclaimedStale: func(beadID, previousOwner, newAssignee string) {
			emitted = append(emitted, beadID+"|"+previousOwner+"|"+newAssignee)
		},
		DrainAck: func(io.Writer) error { return nil },
	}

	var stdout, stderr bytes.Buffer
	doHookClaim("query", ".", hookClaimOptions{
		Assignee:               "worker-1",
		RouteTargets:           []string{"worker"},
		AutoReclaimStaleClaims: true,
		JSON:                   true,
	}, ops, &stdout, &stderr)

	want := "work-1|dead-worker|worker-1"
	if len(emitted) != 1 || emitted[0] != want {
		t.Fatalf("emitted = %v, want exactly [%q] (FR5)", emitted, want)
	}
}

// TestDoHookClaimSkipsBudgetDeferredStaleAssigneeCandidate covers the
// ga-7rj87d round-1 review gap (FR1/NFR5): hookCandidateReclaimEligible
// checked only ID/assignee/route and omitted the budget-deferred check that
// hookCandidateClaimable already applies on the fresh-claim path. That let a
// route-matched candidate with a stale assignee bypass the daily
// build-budget gate via the opt-in reclaim path merely by having an
// assignee. A candidate still inside its gc.budget_deferred_until window
// must not be reclaimed even with AutoReclaimStaleClaims on.
func TestDoHookClaimSkipsBudgetDeferredStaleAssigneeCandidate(t *testing.T) {
	runner := func(string, string) (string, error) {
		return `[{"id":"work-1","assignee":"dead-worker","metadata":{"gc.routed_to":"worker","gc.budget_deferred_until":"2099-01-01T00:00:00Z"}}]`, nil
	}
	reclaimCalled := false
	ops := hookClaimOps{
		Runner: runner,
		ReclaimStale: func(_ context.Context, _ string, _ []string, _ string) (bool, string, error) {
			reclaimCalled = true
			return true, "dead-worker", nil
		},
		DrainAck: func(io.Writer) error { return nil },
	}

	var stdout, stderr bytes.Buffer
	doHookClaim("query", ".", hookClaimOptions{
		Assignee:               "worker-1",
		RouteTargets:           []string{"worker"},
		AutoReclaimStaleClaims: true,
		JSON:                   true,
	}, ops, &stdout, &stderr)

	if reclaimCalled {
		t.Fatal("ReclaimStale must not be called for a candidate still inside its budget-deferred window, even with AutoReclaimStaleClaims on")
	}
}

// TestPreassignHookContinuationGroupSkipsHeldSiblings is the #6026 regression:
// a continuation sibling carrying a canonical dispatch hold label
// (beadmeta.DispatchHoldLabels) must never be pre-assigned to the claimant,
// even when otherwise eligible (open, unassigned, route-matching). Pinning an
// agent's name onto a bead deliberately parked hold:mayor/hold:external
// contradicts the hold contract: the required next actor is, by construction,
// not this session.
//
// The case and padded variants pin the trimmed, case-insensitive comparison
// that keeps this seam agreeing with the hook-serve filter
// (isHeldHookCandidate); the lookalike sibling pins the other direction —
// hold-ish labels that are not a canonical value are ordinary work and must
// still be pre-assigned.
func TestPreassignHookContinuationGroupSkipsHeldSiblings(t *testing.T) {
	var heldLabels []string
	for _, hold := range beadmeta.DispatchHoldLabels {
		heldLabels = append(heldLabels, hold, strings.ToUpper(hold), " "+hold+" ")
	}
	for _, label := range heldLabels {
		t.Run(label, func(t *testing.T) {
			claimed := beads.Bead{
				ID:       "work-1",
				Status:   "in_progress",
				Metadata: map[string]string{"gc.kind": "workflow", "gc.root_bead_id": "root-1", "gc.continuation_group": "group-a", "gc.run_target": "route-1"},
			}
			var gotAssignees []string
			var assignedIDs []string
			opts := hookClaimOptions{Assignee: "worker-1", RouteTargets: []string{"route-1"}}
			ops := hookClaimOps{
				ListContinuation: func(_ context.Context, _ string, _ []string, _, _ string) ([]beads.Bead, error) {
					return []beads.Bead{
						{ID: "sib-held", Status: "open", Metadata: claimed.Metadata, Labels: []string{label}},
						{ID: "sib-open", Status: "open", Metadata: claimed.Metadata},
						{ID: "sib-lookalike", Status: "open", Metadata: claimed.Metadata, Labels: []string{"mpr-human-hold", "needs-mayor"}},
					}, nil
				},
				AssignContinuation: func(_ context.Context, _ string, _ []string, beadID, assignee string) error {
					assignedIDs = append(assignedIDs, beadID)
					gotAssignees = append(gotAssignees, assignee)
					return nil
				},
			}

			assigned, err := preassignHookContinuationGroup(claimed, opts, ops, ".")
			if err != nil {
				t.Fatalf("preassignHookContinuationGroup() error = %v", err)
			}
			if want := []string{"sib-open", "sib-lookalike"}; !reflect.DeepEqual(assigned, want) {
				t.Fatalf("REGRESSION #6026: assigned = %#v, want %#v (held sibling must be skipped, non-held siblings must still be assigned)", assigned, want)
			}
			if want := []string{"sib-open", "sib-lookalike"}; !reflect.DeepEqual(assignedIDs, want) {
				t.Fatalf("REGRESSION #6026: AssignContinuation called for %#v, want %#v; held sibling must never reach the assign mutation", assignedIDs, want)
			}
			if want := []string{"worker-1", "worker-1"}; !reflect.DeepEqual(gotAssignees, want) {
				t.Fatalf("pinned assignees = %#v, want %#v", gotAssignees, want)
			}
		})
	}
}

// TestDoHookClaimTreatsBdNotClaimableRefusalAsALostClaim drives the production
// bd claim op against a candidate whose status changed after the work query
// read it (here it was closed). The fenced claim's own observation read answers
// bd's not-claimable fact — the row it would write is closed — so it refuses
// before writing anything, and nothing is left for this session to resolve: it
// is a lost claim. The routed tier must drain a healthy no_work without
// recording a claim failure, and the assigned tier must not fail the whole
// hook. A candidate dropped before its claim drains the same way, so the row
// also pins that the observation read and nothing else ran.
func TestDoHookClaimTreatsBdNotClaimableRefusalAsALostClaim(t *testing.T) {
	cases := []struct {
		name     string
		assignee string
	}{
		{name: "routed candidate", assignee: ""},
		{name: "ready assignment", assignee: "worker-1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			originalRunner := hookClaimCommandRunnerWithEnvContext
			t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = originalRunner })
			var ran []string
			hookClaimCommandRunnerWithEnvContext = func(context.Context, map[string]string) beads.CommandRunner {
				return func(_ string, name string, args ...string) ([]byte, error) {
					ran = append(ran, name+" "+strings.Join(args, " "))
					switch {
					case name == "bd" && reflect.DeepEqual(args, []string{"show", "--json", "work-1"}):
						return []byte(`[{"id":"work-1","title":"work","status":"closed","issue_type":"task","assignee":"` + tc.assignee + `","created_at":"2026-10-31T00:00:00Z","metadata":{"gc.routed_to":"worker"}}]`), nil
					default:
						t.Fatalf("unexpected command: %s %q", name, args)
						return nil, nil
					}
				}
			}
			candidate, err := json.Marshal([]beads.Bead{{
				ID: "work-1", Status: "open", Assignee: tc.assignee,
				Metadata: map[string]string{"gc.routed_to": "worker"},
			}})
			if err != nil {
				t.Fatalf("marshal candidate: %v", err)
			}
			var claimFailed []string
			ops := hookClaimOps{
				Runner:            func(string, string) (string, error) { return string(candidate), nil },
				DrainAck:          func(io.Writer) error { return nil },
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
				t.Fatalf("doHookClaim() = %d, want 0; stderr=%s", code, stderr.String())
			}
			var result hookClaimJSONResult
			if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
				t.Fatalf("stdout is not JSON: %v\nraw: %s\nstderr: %s", err, stdout.String(), stderr.String())
			}
			if result.Action != "drain" || result.Reason != hookClaimReasonNoWork {
				t.Fatalf("claim result = %+v, want drain/%s; stderr=%s", result, hookClaimReasonNoWork, stderr.String())
			}
			if len(claimFailed) != 0 {
				t.Fatalf("claim_failed recorded for %q: a status refusal is a lost claim, not a failed write", claimFailed)
			}
			if strings.Contains(stderr.String(), "skipping") {
				t.Fatalf("stderr reports a skipped claim for a lost one: %s", stderr.String())
			}
			if want := []string{"bd show --json work-1"}; !reflect.DeepEqual(ran, want) {
				t.Fatalf("bd ran %q, want only the observation read that answers the refusal %q", ran, want)
			}
		})
	}
}

// hookClaimByID adapts an old-shape claim fake — one that takes the bead id and
// assignee as plain strings — to the hookClaimFunc seam, which passes the whole
// observed bead. Test doubles that only care about which bead got claimed keep
// their original bodies; the observed bead's id and the actor are forwarded.
func hookClaimByID(claim func(context.Context, string, []string, string, string) (beads.Bead, bool, error)) hookClaimFunc {
	return func(ctx context.Context, dir string, env []string, req hookClaimRequest) (beads.Bead, bool, error) {
		return claim(ctx, dir, env, req.Observed.ID, req.Actor)
	}
}

// hookClaimReqFor builds the minimal observation the route and wire tests'
// direct ops.Claim calls carry: the bead id they name and the actor that claims
// it. The tiers under test there either hand the request to an old-shape fake
// (which reads only the id) or escalate a claim whose work-store read fails
// before any fence matters, so a bare id is the honest observation.
func hookClaimReqFor(id, assignee string) hookClaimRequest {
	return hookClaimRequest{Observed: beads.Bead{ID: id}, Actor: assignee}
}

// TestHookClaimFreshTierWritesGenerationAndIdentityInOneWrite pins the #8960
// write shape at the tier that mints new obligations: the fresh claim must
// commit the status transition, the assignee, the next gc.claim_generation and
// the session identity (gc.session_id, gc.session_name, gc.claimed_at) in ONE
// fenced write — never a claim CAS followed by a second identity write that can
// land on a bead a replan or another claimant moved in between.
func TestHookClaimFreshTierWritesGenerationAndIdentityInOneWrite(t *testing.T) {
	recording := beadstest.NewOpRecordingStore(beads.NewMemStore())
	created, err := recording.Create(beads.Bead{
		Title:  "fresh tier claim target",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.RoutedToMetadataKey: "worker",
		},
	})
	if err != nil {
		t.Fatalf("create candidate: %v", err)
	}
	// The observation the work query would have served: a fresh read of the
	// bead exactly as it stands.
	observed, err := recording.Get(created.ID)
	if err != nil {
		t.Fatalf("observe candidate: %v", err)
	}

	ops := hookFanoutBaseOps(func(_ context.Context, _ string, _ []string, req hookClaimRequest) (beads.Bead, bool, error) {
		graph, err := storebinding.NewBeadsGraphStore(recording)
		if err != nil {
			t.Fatalf("opening the work-store claim door: %v", err)
		}
		return hookClaimExactOnStore(graph, req)
	})
	ops.StoreRef = func(string) string { return "/rig" }
	// The work-started row is outside this test's subject (the claim write);
	// its unrecorded fallback must be inert rather than nil.
	ops.EmitWorkStartedUnrecorded = func(string, string, string, error) {}
	ops.StampSessionClaim = func(string, string) error { return nil }
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		Env:                []string{"GC_SESSION_ID=sess-42", "GC_SESSION_NAME=gc__worker-1"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	result := claimFirstEligibleHookCandidate([]beads.Bead{observed}, opts, ops, "/rig", &stdout, &stderr)
	if !result.terminal {
		t.Fatalf("claim result = %+v, want a terminal claim; stdout=%q stderr=%q", result, stdout.String(), stderr.String())
	}
	if result.code != 0 {
		t.Fatalf("claim exit code = %d, want 0; stdout=%q stderr=%q", result.code, stdout.String(), stderr.String())
	}

	// Exactly one fenced write carries the whole claim, and no unconditional
	// write ever ran against the bead.
	var fenced, plain int
	for _, op := range recording.Ops() {
		if op.ID != created.ID {
			continue
		}
		switch op.Kind {
		case beadstest.OpUpdateIfMatch:
			fenced++
		case beadstest.OpUpdate:
			plain++
		}
	}
	if fenced != 1 || plain != 0 {
		t.Fatalf("writes for %s = %d fenced, %d unconditional, want exactly one fenced claim write and no unconditional write", created.ID, fenced, plain)
	}

	// The one write committed everything: the transition, the assignee, the
	// generation, and the session identity — with nothing left for a second
	// stamping write to carry.
	final, err := recording.Get(created.ID)
	if err != nil {
		t.Fatalf("re-read claimed bead: %v", err)
	}
	if final.Status != "in_progress" || final.Assignee != "worker-1" {
		t.Fatalf("claimed bead = status %q assignee %q, want in_progress/worker-1", final.Status, final.Assignee)
	}
	if gen := final.Metadata[beadmeta.ClaimGenerationMetadataKey]; gen != "1" {
		t.Fatalf("claim generation = %q, want the first generation 1 in the same write", gen)
	}
	for key, want := range map[string]string{
		beadmeta.SessionIDMetadataKey:   "sess-42",
		beadmeta.SessionNameMetadataKey: "gc__worker-1",
	} {
		if got := strings.TrimSpace(final.Metadata[key]); got != want {
			t.Fatalf("claimed bead %s = %q, want %q committed by the fenced claim write", key, got, want)
		}
	}
	if strings.TrimSpace(final.Metadata[beadmeta.ClaimedAtMetadataKey]) == "" {
		t.Fatalf("claimed bead carries no %s, want the claim timestamp in the same fenced write", beadmeta.ClaimedAtMetadataKey)
	}
}

// TestHookClaimFreshTierRefusesMovedStep pins #8960 at the fresh tier: a
// replan can move a step (here gc.step_id changed build to test) after the
// work query read the candidate and before the claim reaches it. The claim
// must refuse on that observation — nothing is written to the moved bead —
// and the refusal must be observable as a bead.claim_rejected (not a
// claim_failed error), leaving the drain healthy and the next eligible
// candidate claimed.
func TestHookClaimFreshTierRefusesMovedStep(t *testing.T) {
	recording := beadstest.NewOpRecordingStore(beads.NewMemStore())
	// The store's current state: the step was moved to test and the bead is
	// still open and unassigned.
	moved, err := recording.Create(beads.Bead{
		Title:  "moved step",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.RoutedToMetadataKey: "worker",
			beadmeta.StepIDMetadataKey:   "test",
		},
	})
	if err != nil {
		t.Fatalf("create moved candidate: %v", err)
	}
	next, err := recording.Create(beads.Bead{
		Title:  "next candidate",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.RoutedToMetadataKey: "worker",
			beadmeta.StepIDMetadataKey:   "deploy",
		},
	})
	if err != nil {
		t.Fatalf("create next candidate: %v", err)
	}
	// The stale observation the work query would have served: the moved bead
	// as it stood before the replan changed its step.
	observedMoved, err := recording.Get(moved.ID)
	if err != nil {
		t.Fatalf("observe moved candidate: %v", err)
	}
	observedMoved.Metadata[beadmeta.StepIDMetadataKey] = "build"
	observedNext, err := recording.Get(next.ID)
	if err != nil {
		t.Fatalf("observe next candidate: %v", err)
	}

	var rejected, claimFailed []string
	ops := hookFanoutBaseOps(func(_ context.Context, _ string, _ []string, req hookClaimRequest) (beads.Bead, bool, error) {
		graph, err := storebinding.NewBeadsGraphStore(recording)
		if err != nil {
			t.Fatalf("opening the work-store claim door: %v", err)
		}
		return hookClaimExactOnStore(graph, req)
	})
	ops.StoreRef = func(string) string { return "/rig" }
	ops.EmitWorkStartedUnrecorded = func(string, string, string, error) {}
	ops.StampSessionClaim = func(string, string) error { return nil }
	ops.EmitClaimRejected = func(beadID, currentAssignee, _ string) {
		rejected = append(rejected, beadID+"="+currentAssignee)
	}
	ops.EmitClaimFailed = func(beadID string, _ hookClaimOptions, _ error) {
		claimFailed = append(claimFailed, beadID)
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		Env:                []string{"GC_SESSION_ID=sess-42", "GC_SESSION_NAME=gc__worker-1"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	result := claimFirstEligibleHookCandidate([]beads.Bead{observedMoved, observedNext}, opts, ops, "/rig", &stdout, &stderr)
	if !result.terminal || result.code != 0 {
		t.Fatalf("claim result = %+v (terminal=%v), want the next candidate claimed; stdout=%q stderr=%q", result, result.terminal, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String()+stderr.String(), moved.ID) {
		t.Fatalf("the receipt names the moved bead: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), next.ID) {
		t.Fatalf("the receipt does not name the next candidate: stdout=%q", stdout.String())
	}
	// Nothing was written to the moved bead.
	for _, op := range recording.Ops() {
		if op.ID != moved.ID {
			continue
		}
		switch op.Kind {
		case beadstest.OpUpdateIfMatch, beadstest.OpUpdate:
			t.Fatalf("the moved step was written (%s) after the observation went stale", op.Kind)
		}
	}
	// The refusal is a rejection, not an error drain.
	if want := []string{moved.ID + "="}; !reflect.DeepEqual(rejected, want) {
		t.Fatalf("claim rejections = %q, want one %s naming the moved bead with no current holder", rejected, moved.ID)
	}
	if len(claimFailed) != 0 {
		t.Fatalf("claim_failed recorded for %q: a moved step is a rejection, not a failed write", claimFailed)
	}
	if result.claimsErrored {
		t.Fatalf("claims_errored is set for a moved step: a rejection is not an error drain")
	}
	// The next candidate was claimed in the same invocation.
	final, err := recording.Get(next.ID)
	if err != nil {
		t.Fatalf("re-read next candidate: %v", err)
	}
	if final.Status != "in_progress" || final.Assignee != "worker-1" {
		t.Fatalf("next candidate = status %q assignee %q, want in_progress/worker-1", final.Status, final.Assignee)
	}
}

// TestHookClaimFreshTierRefusesAssigneeTakenAfterRead pins #8960's race
// window: the work query observed the candidate open and unassigned, and
// another session claimed it before this session's write reached the store.
// The claim must write nothing and the rejection must name the OTHER session
// as the current assignee — the winner is knowable here, and the event log
// should say who beat us, not just that we lost.
func TestHookClaimFreshTierRefusesAssigneeTakenAfterRead(t *testing.T) {
	mem := beads.NewMemStore()
	created, err := mem.Create(beads.Bead{
		Title:  "raced candidate",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.RoutedToMetadataKey: "worker",
		},
	})
	if err != nil {
		t.Fatalf("create candidate: %v", err)
	}
	// The observation the work query served: open and unassigned.
	observed, err := mem.Get(created.ID)
	if err != nil {
		t.Fatalf("observe candidate: %v", err)
	}
	if observed.Assignee != "" || observed.Status != "open" {
		t.Fatalf("candidate = %q/%q before the race, want open and unassigned", observed.Status, observed.Assignee)
	}
	// The rival claim lands after the read and before this session's write.
	inProgress, rival := "in_progress", "deputy-7"
	if err := mem.Update(created.ID, beads.UpdateOpts{Status: &inProgress, Assignee: &rival}); err != nil {
		t.Fatalf("rival claims the candidate: %v", err)
	}
	// The recording store wraps AFTER setup, so every op it records belongs
	// to the claim path under test.
	recording := beadstest.NewOpRecordingStore(mem)

	var rejected, claimFailed []string
	ops := hookFanoutBaseOps(func(_ context.Context, _ string, _ []string, req hookClaimRequest) (beads.Bead, bool, error) {
		graph, err := storebinding.NewBeadsGraphStore(recording)
		if err != nil {
			t.Fatalf("opening the work-store claim door: %v", err)
		}
		return hookClaimExactOnStore(graph, req)
	})
	ops.StoreRef = func(string) string { return "/rig" }
	ops.EmitWorkStartedUnrecorded = func(string, string, string, error) {}
	ops.StampSessionClaim = func(string, string) error { return nil }
	ops.EmitClaimRejected = func(beadID, currentAssignee, _ string) {
		rejected = append(rejected, beadID+"="+currentAssignee)
	}
	ops.EmitClaimFailed = func(beadID string, _ hookClaimOptions, _ error) {
		claimFailed = append(claimFailed, beadID)
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		Env:                []string{"GC_SESSION_ID=sess-42", "GC_SESSION_NAME=gc__worker-1"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	result := claimFirstEligibleHookCandidate([]beads.Bead{observed}, opts, ops, "/rig", &stdout, &stderr)
	// A lost claim is not an error drain: the hook finishes without work.
	if result.terminal || result.claimsErrored {
		t.Fatalf("claim result = %+v, want a non-terminal drain with claims_errored unset; stdout=%q stderr=%q", result, stdout.String(), stderr.String())
	}
	// Nothing was written — not a fenced attempt, not an unconditional one.
	for _, op := range recording.Ops() {
		if op.ID != created.ID {
			continue
		}
		switch op.Kind {
		case beadstest.OpUpdateIfMatch, beadstest.OpUpdate:
			t.Fatalf("the raced bead was written (%s) after another session claimed it", op.Kind)
		}
	}
	// The rejection names the rival as the current holder.
	if want := []string{created.ID + "=deputy-7"}; !reflect.DeepEqual(rejected, want) {
		t.Fatalf("claim rejections = %q, want one naming %s held by deputy-7", rejected, created.ID)
	}
	if len(claimFailed) != 0 {
		t.Fatalf("claim_failed recorded for %q: a lost race is a rejection, not a failed write", claimFailed)
	}
	// The rival's claim stands untouched.
	final, err := mem.Get(created.ID)
	if err != nil {
		t.Fatalf("re-read raced bead: %v", err)
	}
	if final.Status != "in_progress" || final.Assignee != "deputy-7" {
		t.Fatalf("raced bead = %q/%q, want the rival's in_progress/deputy-7 untouched", final.Status, final.Assignee)
	}
}

// readyTierClaimTestScaffold builds the ops and options for the ready-tier
// tests: candidates already assigned to this session, claimed through the same
// fenced claim the fresh tier uses (AC-2's hookClaimExactOnStore), against the
// recording store the test asserts on.
func readyTierClaimTestScaffold(t *testing.T, recording *beadstest.OpRecordingStore, rejected, claimFailed *[]string) (hookClaimOps, hookClaimOptions) {
	t.Helper()
	ops := hookFanoutBaseOps(func(_ context.Context, _ string, _ []string, req hookClaimRequest) (beads.Bead, bool, error) {
		graph, err := storebinding.NewBeadsGraphStore(recording)
		if err != nil {
			t.Fatalf("opening the work-store claim door: %v", err)
		}
		return hookClaimExactOnStore(graph, req)
	})
	ops.StoreRef = func(string) string { return "/rig" }
	ops.EmitWorkStartedUnrecorded = func(string, string, string, error) {}
	ops.StampSessionClaim = func(string, string) error { return nil }
	ops.EmitClaimRejected = func(beadID, currentAssignee, _ string) {
		*rejected = append(*rejected, beadID+"="+currentAssignee)
	}
	ops.EmitClaimFailed = func(beadID string, _ hookClaimOptions, _ error) {
		*claimFailed = append(*claimFailed, beadID)
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		Env:                []string{"GC_SESSION_ID=sess-42", "GC_SESSION_NAME=gc__worker-1"},
		JSON:               true,
	}
	return ops, opts
}

// readyTierWritesFor counts the claim writes a test's tier run recorded for
// one bead, fenced and unconditional.
func readyTierWritesFor(recording *beadstest.OpRecordingStore, beadID string) (fenced, plain int) {
	for _, op := range recording.Ops() {
		if op.ID != beadID {
			continue
		}
		switch op.Kind {
		case beadstest.OpUpdateIfMatch:
			fenced++
		case beadstest.OpUpdate:
			plain++
		}
	}
	return fenced, plain
}

// TestHookClaimReadyTierFencedAndWritesGeneration pins #8960 at the ready
// tier: promoting a preassigned candidate (a continuation bead already pinned
// to this session) is a mutation, so it runs through the same observation
// fence and the same one-write claim as fresh work — status/assignee/step
// observed, next gc.claim_generation and session identity committed by the
// fenced write — and a step the planner moved after the read leaves the bead
// entirely unwritten.
func TestHookClaimReadyTierFencedAndWritesGeneration(t *testing.T) {
	t.Run("promotion is one fenced write carrying generation and identity", func(t *testing.T) {
		recording := beadstest.NewOpRecordingStore(beads.NewMemStore())
		created, err := recording.Create(beads.Bead{
			Title:    "ready assignment",
			Type:     "task",
			Status:   "open",
			Assignee: "worker-1",
			Metadata: map[string]string{
				beadmeta.RoutedToMetadataKey: "worker",
			},
		})
		if err != nil {
			t.Fatalf("create ready candidate: %v", err)
		}
		observed, err := recording.Get(created.ID)
		if err != nil {
			t.Fatalf("observe ready candidate: %v", err)
		}

		var rejected, claimFailed []string
		ops, opts := readyTierClaimTestScaffold(t, recording, &rejected, &claimFailed)
		var stdout, stderr bytes.Buffer
		result := claimFirstReadyHookAssignment([]beads.Bead{observed}, opts, ops, "/rig", &stdout, &stderr)
		if !result.terminal || result.code != 0 {
			t.Fatalf("claim result = %+v (terminal=%v), want the ready assignment promoted; stdout=%q stderr=%q", result, result.terminal, stdout.String(), stderr.String())
		}
		fenced, plain := readyTierWritesFor(recording, created.ID)
		if fenced != 1 || plain != 0 {
			t.Fatalf("writes for %s = %d fenced, %d unconditional, want exactly one fenced promotion and no unconditional write", created.ID, fenced, plain)
		}
		final, err := recording.Get(created.ID)
		if err != nil {
			t.Fatalf("re-read promoted bead: %v", err)
		}
		if final.Status != "in_progress" || final.Assignee != "worker-1" {
			t.Fatalf("promoted bead = status %q assignee %q, want in_progress/worker-1", final.Status, final.Assignee)
		}
		if gen := final.Metadata[beadmeta.ClaimGenerationMetadataKey]; gen != "1" {
			t.Fatalf("claim generation = %q, want 1 recorded by the fenced promotion", gen)
		}
		for key, want := range map[string]string{
			beadmeta.SessionIDMetadataKey:   "sess-42",
			beadmeta.SessionNameMetadataKey: "gc__worker-1",
		} {
			if got := strings.TrimSpace(final.Metadata[key]); got != want {
				t.Fatalf("promoted bead %s = %q, want %q committed by the fenced promotion", key, got, want)
			}
		}
		if len(rejected) != 0 || len(claimFailed) != 0 {
			t.Fatalf("rejected=%q claimFailed=%q, want neither for a clean promotion", rejected, claimFailed)
		}
	})

	t.Run("moved step leaves the bead unwritten", func(t *testing.T) {
		mem := beads.NewMemStore()
		created, err := mem.Create(beads.Bead{
			Title:    "ready assignment",
			Type:     "task",
			Status:   "open",
			Assignee: "worker-1",
			Metadata: map[string]string{
				beadmeta.RoutedToMetadataKey: "worker",
				beadmeta.StepIDMetadataKey:   "build",
			},
		})
		if err != nil {
			t.Fatalf("create ready candidate: %v", err)
		}
		observed, err := mem.Get(created.ID)
		if err != nil {
			t.Fatalf("observe ready candidate: %v", err)
		}
		// The replan moves the step after the work query's read.
		moved := "test"
		if err := mem.SetMetadataBatch(created.ID, map[string]string{beadmeta.StepIDMetadataKey: moved}); err != nil {
			t.Fatalf("replan moves the step: %v", err)
		}
		recording := beadstest.NewOpRecordingStore(mem)

		var rejected, claimFailed []string
		ops, opts := readyTierClaimTestScaffold(t, recording, &rejected, &claimFailed)
		var stdout, stderr bytes.Buffer
		result := claimFirstReadyHookAssignment([]beads.Bead{observed}, opts, ops, "/rig", &stdout, &stderr)
		if result.terminal || result.claimsErrored {
			t.Fatalf("claim result = %+v, want a non-terminal drain with claims_errored unset; stdout=%q stderr=%q", result, stdout.String(), stderr.String())
		}
		fenced, plain := readyTierWritesFor(recording, created.ID)
		if fenced != 0 || plain != 0 {
			t.Fatalf("writes for %s = %d fenced, %d unconditional, want the moved step left unwritten", created.ID, fenced, plain)
		}
		final, err := mem.Get(created.ID)
		if err != nil {
			t.Fatalf("re-read moved bead: %v", err)
		}
		if final.Status != "open" || final.Metadata[beadmeta.StepIDMetadataKey] != "test" {
			t.Fatalf("moved bead = %q/step %q, want open and the replanned step untouched", final.Status, final.Metadata[beadmeta.StepIDMetadataKey])
		}
		if len(claimFailed) != 0 {
			t.Fatalf("claim_failed recorded for %q: a moved step is a refusal, not a failed write", claimFailed)
		}
		// The current holder is this session's own identity, so the silent
		// skip is correct: there is no rival to name in a rejection.
		if len(rejected) != 0 {
			t.Fatalf("claim rejections = %q, want none: the moved step is still our own assignment", rejected)
		}
	})

	t.Run("generation advanced after the read is a stale refusal", func(t *testing.T) {
		mem := beads.NewMemStore()
		created, err := mem.Create(beads.Bead{
			Title:    "ready assignment",
			Type:     "task",
			Status:   "open",
			Assignee: "worker-1",
			Metadata: map[string]string{
				beadmeta.RoutedToMetadataKey: "worker",
			},
		})
		if err != nil {
			t.Fatalf("create ready candidate: %v", err)
		}
		observed, err := mem.Get(created.ID)
		if err != nil {
			t.Fatalf("observe ready candidate: %v", err)
		}
		// Another claim cycle advanced the generation after the read and
		// released the bead back to open.
		if err := mem.SetMetadataBatch(created.ID, map[string]string{beadmeta.ClaimGenerationMetadataKey: "2"}); err != nil {
			t.Fatalf("advance claim generation: %v", err)
		}
		recording := beadstest.NewOpRecordingStore(mem)

		var rejected, claimFailed []string
		ops, opts := readyTierClaimTestScaffold(t, recording, &rejected, &claimFailed)
		var stdout, stderr bytes.Buffer
		result := claimFirstReadyHookAssignment([]beads.Bead{observed}, opts, ops, "/rig", &stdout, &stderr)
		if result.terminal || result.claimsErrored {
			t.Fatalf("claim result = %+v, want a non-terminal drain with claims_errored unset; stdout=%q stderr=%q", result, stdout.String(), stderr.String())
		}
		fenced, plain := readyTierWritesFor(recording, created.ID)
		if fenced != 0 || plain != 0 {
			t.Fatalf("writes for %s = %d fenced, %d unconditional, want a stale observation refused without a write", created.ID, fenced, plain)
		}
		final, err := mem.Get(created.ID)
		if err != nil {
			t.Fatalf("re-read stale bead: %v", err)
		}
		if gen := final.Metadata[beadmeta.ClaimGenerationMetadataKey]; gen != "2" {
			t.Fatalf("claim generation = %q, want the advanced 2 untouched", gen)
		}
		if len(claimFailed) != 0 {
			t.Fatalf("claim_failed recorded for %q: a stale generation is a refusal, not a failed write", claimFailed)
		}
	})
}

// TestHookClaimWithBdStoreGuardedTierOneUpdate pins #8960's second tier on the
// work store: a bd whose --help advertises neither --if-revision (the
// four-verb capability probe fails) but whose update carries the assignment
// guard (--if-status/--if-assignee) still claims in exactly ONE bd update —
// carrying the observed open/empty pair as the in-write precondition, the
// status/assignee edit, the generation, and the session identity — with no bd
// update --claim anywhere.
func TestHookClaimWithBdStoreGuardedTierOneUpdate(t *testing.T) {
	originalRunner := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = originalRunner })

	observedRow := `{"id":"work-1","status":"open","assignee":"","revision":7,"metadata":{"gc.routed_to":"rig/worker","gc.root_bead_id":"root-1","gc.continuation_group":"review"}}`
	claimedRow := `{"id":"work-1","status":"in_progress","assignee":"worker-1","revision":8,"metadata":{"gc.routed_to":"rig/worker","gc.root_bead_id":"root-1","gc.continuation_group":"review","gc.claim_generation":"1","gc.session_id":"sess-1"}}`

	var calls [][]string
	claimed := false
	hookClaimCommandRunnerWithEnvContext = func(_ context.Context, _ map[string]string) beads.CommandRunner {
		return func(_ string, name string, args ...string) ([]byte, error) {
			if name != "bd" {
				t.Fatalf("command name = %q, want bd", name)
			}
			calls = append(calls, append([]string(nil), args...))
			switch {
			case len(args) == 2 && args[1] == "--help":
				// The four-verb capability probe: this bd has no --if-revision.
				return []byte("  --if-status S    update only while status is S\n  --if-assignee A  update only while assignee is A\n"), nil
			case args[0] == "show":
				if claimed {
					return []byte(`[` + claimedRow + `]`), nil
				}
				return []byte(`[` + observedRow + `]`), nil
			case args[0] == "update":
				if slices.Contains(args, "--if-revision") {
					t.Fatalf("guarded tier must not fence on revision: %v", args)
				}
				claimed = true
				return []byte(`[` + claimedRow + `]`), nil
			default:
				t.Fatalf("unexpected bd args: %#v", args)
				return nil, nil
			}
		}
	}

	req := hookClaimRequest{
		Observed: beads.Bead{
			ID:       "work-1",
			Status:   "open",
			Assignee: "",
			Revision: 7,
			Metadata: map[string]string{
				"gc.routed_to":          "rig/worker",
				"gc.root_bead_id":       "root-1",
				"gc.continuation_group": "review",
			},
		},
		Actor:    "worker-1",
		Identity: map[string]string{"gc.session_id": "sess-1"},
	}
	got, ok, err := hookClaimWithBdStore(context.Background(), "/rig", nil, req)
	if err != nil {
		t.Fatalf("hookClaimWithBdStore: %v", err)
	}
	if !ok {
		t.Fatalf("claim lost on a guard-capable bd; stdout bead %+v err %v", got, err)
	}
	if got.Status != "in_progress" || got.Assignee != "worker-1" {
		t.Fatalf("claimed bead = %q/%q, want in_progress/worker-1", got.Status, got.Assignee)
	}

	var updates [][]string
	for _, args := range calls {
		if slices.Contains(args, "--claim") {
			t.Fatalf("bd update --claim ran: %v", args)
		}
		if args[0] == "update" && !slices.Contains(args, "--help") {
			updates = append(updates, args)
		}
	}
	if len(updates) != 1 {
		t.Fatalf("bd update invocations = %d, want exactly one guarded claim write\nall calls: %v", len(updates), calls)
	}
	update := updates[0]
	want := []string{
		"update", "--json", "work-1",
		"--status", "in_progress",
		"--assignee", "worker-1",
		"--set-metadata", "gc.claim_generation=1",
		"--set-metadata", "gc.session_id=sess-1",
		"--if-status", "open",
		"--if-assignee", "",
	}
	if !reflect.DeepEqual(update, want) {
		t.Fatalf("guarded claim argv =\n%v\nwant\n%v", update, want)
	}
}

// TestHookClaimNoConditionalWriteFailsClosed pins #8960's floor: a claim
// store with neither revision-fenced writes nor an assignment guard gets NO
// claim at all — nothing is written, the loss is published as claim_failed
// with an error naming the conditional-write capability the store lacks, and
// claims_errored carries the refusal to the drain instead of a silent skip.
func TestHookClaimNoConditionalWriteFailsClosed(t *testing.T) {
	mem := beads.NewMemStore()
	mem.DisableConditionalWrites = true // neither revision fences nor an assignment guard
	created, err := mem.Create(beads.Bead{
		Title:  "unfenceable candidate",
		Type:   "task",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.RoutedToMetadataKey: "worker",
		},
	})
	if err != nil {
		t.Fatalf("create candidate: %v", err)
	}
	observed, err := mem.Get(created.ID)
	if err != nil {
		t.Fatalf("observe candidate: %v", err)
	}
	recording := beadstest.NewOpRecordingStore(mem)

	var claimFailures []string
	ops := hookFanoutBaseOps(func(_ context.Context, _ string, _ []string, req hookClaimRequest) (beads.Bead, bool, error) {
		graph, err := storebinding.NewBeadsGraphStore(recording)
		if err != nil {
			t.Fatalf("opening the work-store claim door: %v", err)
		}
		return hookClaimExactOnStore(graph, req)
	})
	ops.StoreRef = func(string) string { return "/rig" }
	ops.EmitWorkStartedUnrecorded = func(string, string, string, error) {}
	ops.StampSessionClaim = func(string, string) error { return nil }
	ops.EmitClaimFailed = func(beadID string, _ hookClaimOptions, err error) {
		claimFailures = append(claimFailures, fmt.Sprintf("%s: %v", beadID, err))
	}
	opts := hookClaimOptions{
		Assignee:           "worker-1",
		IdentityCandidates: []string{"worker-1"},
		RouteTargets:       []string{"worker"},
		Env:                []string{"GC_SESSION_ID=sess-42", "GC_SESSION_NAME=gc__worker-1"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	result := claimFirstEligibleHookCandidate([]beads.Bead{observed}, opts, ops, "/rig", &stdout, &stderr)
	if result.terminal {
		t.Fatalf("claim result = %+v, want the tier to move on and flag the drain", result)
	}
	if !result.claimsErrored {
		t.Fatalf("claim result = %+v, want claims_errored: a store that cannot fence must not read as idle", result)
	}
	if len(claimFailures) != 1 || !strings.HasPrefix(claimFailures[0], created.ID+": ") {
		t.Fatalf("claim failures = %q, want exactly one %s failure", claimFailures, created.ID)
	}
	if failure := claimFailures[0]; !strings.Contains(failure, "assignment-guarded update") || !strings.Contains(failure, "capability") {
		t.Fatalf("claim failure = %q, want it to name the missing conditional-write capability", failure)
	}
	// Nothing was written: no write op succeeded and the bead stands untouched.
	for _, op := range recording.Ops() {
		if op.ID != created.ID {
			continue
		}
		switch op.Kind {
		case beadstest.OpUpdate, beadstest.OpUpdateIfMatch, beadstest.OpSetMetadata, beadstest.OpSetMetadataBatch:
			if op.Err == nil {
				t.Fatalf("write op %s succeeded on a store with no conditional write: the claim must fail closed", op.Kind)
			}
		}
	}
	final, err := mem.Get(created.ID)
	if err != nil {
		t.Fatalf("re-read candidate: %v", err)
	}
	if final.Status != "open" || final.Assignee != "" || final.Metadata[beadmeta.ClaimGenerationMetadataKey] != "" {
		t.Fatalf("bead = %q/%q gen %q, want the untouched open/unassigned candidate with no claim generation",
			final.Status, final.Assignee, final.Metadata[beadmeta.ClaimGenerationMetadataKey])
	}
}

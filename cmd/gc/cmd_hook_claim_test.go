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
	"github.com/gastownhall/gascity/internal/molecule"
)

// claimBd is a bd holding one bead, answering what a hook claim runs against
// it: `show`, the conditional-write probe (`<verb> --help`), and the fenced
// `update`. before is the bead's show JSON until an update lands, after once one
// has. revisionFence says whether the probe advertises --if-revision. A
// non-nil updateErr is the transport failure an update reports after it has
// landed, the answer of a write whose connection dropped once bd applied it. A
// non-nil showErr is the failure every show reports once an update has landed.
type claimBd struct {
	t             *testing.T
	revisionFence bool
	before, after string
	updateErr     error
	showErr       error
	calls         [][]string
	updates       [][]string
}

func (f *claimBd) install() {
	f.t.Helper()
	original := hookClaimCommandRunnerWithEnvContext
	f.t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = original })
	hookClaimCommandRunnerWithEnvContext = func(context.Context, map[string]string) beads.CommandRunner {
		return func(_ string, name string, args ...string) ([]byte, error) {
			if name != "bd" {
				f.t.Fatalf("command name = %q, want bd", name)
			}
			f.calls = append(f.calls, append([]string(nil), args...))
			switch {
			case len(args) == 2 && args[1] == "--help":
				if f.revisionFence {
					return []byte("Flags:\n      --if-revision int   apply only at this revision\n"), nil
				}
				return []byte("Flags:\n      --claim   claim the issue\n"), nil
			case len(args) >= 1 && args[0] == "show":
				switch {
				case len(f.updates) > 0 && f.showErr != nil:
					return nil, f.showErr
				case len(f.updates) > 0:
					return []byte("[" + f.after + "]"), nil
				}
				return []byte("[" + f.before + "]"), nil
			case len(args) >= 1 && args[0] == "update":
				f.updates = append(f.updates, append([]string(nil), args...))
				if f.updateErr != nil {
					return nil, f.updateErr
				}
				return []byte("[" + f.after + "]"), nil
			default:
				f.t.Fatalf("unexpected bd args: %#v", args)
				return nil, nil
			}
		}
	}
}

func TestHookClaimWithBdStoreReloadsCanonicalBeadAfterPartialMutation(t *testing.T) {
	bd := &claimBd{
		t:             t,
		revisionFence: true,
		before:        `{"id":"work-1","status":"open","revision":7,"metadata":{"gc.routed_to":"rig/worker"}}`,
		after:         `{"id":"work-1","status":"in_progress","assignee":"worker-1","revision":8,"metadata":{"gc.routed_to":"rig/worker","gc.claim_generation":"1","gc.root_bead_id":"root-1","gc.continuation_group":"review"}}`,
	}
	bd.install()
	observed := beads.Bead{ID: "work-1", Status: "open", Metadata: map[string]string{"gc.routed_to": "rig/worker"}}

	claimed, ok, err := hookClaimWithBdStore(context.Background(), "/rig", nil, hookClaimRequest{Observed: observed, Actor: "worker-1"})
	if err != nil {
		t.Fatalf("hookClaimWithBdStore: %v", err)
	}
	if !ok {
		t.Fatal("hookClaimWithBdStore ok = false, want true")
	}
	if claimed.Metadata["gc.root_bead_id"] != "root-1" || claimed.Metadata["gc.continuation_group"] != "review" {
		t.Fatalf("claimed metadata = %#v, want canonical root and continuation group", claimed.Metadata)
	}
	if last := bd.calls[len(bd.calls)-1]; !reflect.DeepEqual(last, []string{"show", "--json", "work-1"}) {
		t.Fatalf("last bd call = %#v, want the canonical show after the write; calls = %#v", last, bd.calls)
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
// read it (here it was closed). The claim's own read finds the bead moved, so
// the fence refuses it before any write and nothing is left for this session to
// resolve: it is a lost claim. The routed tier must drain a healthy no_work
// without recording a claim failure, and the assigned tier must not fail the
// whole hook. A candidate dropped before its claim drains the same way, so the
// row also pins that the one fencing read ran and no write followed.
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
				t.Fatalf("bd ran %q, want the one fencing read and no write %q", ran, want)
			}
		})
	}
}

// hookClaimByID adapts a claim fake that only cares about the bead id and the
// actor to the observation-carrying hookClaimFunc seam. It exists for tests
// whose subject is not the claim fence; production has no claim path that
// ignores the observation.
func hookClaimByID(claim func(ctx context.Context, dir string, env []string, beadID, assignee string) (beads.Bead, bool, error)) hookClaimFunc {
	return func(ctx context.Context, dir string, env []string, req hookClaimRequest) (beads.Bead, bool, error) {
		return claim(ctx, dir, env, req.Observed.ID, req.Actor)
	}
}

// observedHookClaim builds the claim request a hook tick makes for id: the bead
// as store holds it now, claimed by actor. A bead the store cannot read is
// observed by ID alone, so the claim fails at its fence.
func observedHookClaim(store interface {
	Get(string) (beads.Bead, error)
}, id, actor string,
) hookClaimRequest {
	observed, err := store.Get(id)
	if err != nil {
		observed = beads.Bead{ID: id}
	}
	return hookClaimRequest{Observed: observed, Actor: actor}
}

// storeHookClaim is the production claim (hookClaimExact over
// molecule.ClaimExactOn) against an in-process store, for tests whose work
// store is not a bd subprocess.
func storeHookClaim(store beads.Store) hookClaimFunc {
	return func(_ context.Context, _ string, _ []string, req hookClaimRequest) (beads.Bead, bool, error) {
		target, ok := store.(molecule.ClaimTarget)
		if !ok {
			return beads.Bead{}, false, fmt.Errorf("claiming %q: %T has no fenced claim target", req.Observed.ID, store)
		}
		return hookClaimExact(req, func(id string, want molecule.ClaimExactPreconditions, from string, onSuccess beads.UpdateOpts) (beads.Bead, molecule.ClaimExactOutcome, error) {
			return molecule.ClaimExactOn(target, id, want, from, onSuccess)
		})
	}
}

// guardedStoreHookClaim is the bd claim's guarded tier (hookClaimExact over
// molecule.ClaimExactOrGuardedOn, as hookClaimWithBdStore runs it) against an
// in-process store.
func guardedStoreHookClaim(target molecule.GuardedClaimTarget) hookClaimFunc {
	return func(_ context.Context, _ string, _ []string, req hookClaimRequest) (beads.Bead, bool, error) {
		return hookClaimExact(req, func(id string, want molecule.ClaimExactPreconditions, from string, onSuccess beads.UpdateOpts) (beads.Bead, molecule.ClaimExactOutcome, error) {
			return molecule.ClaimExactOrGuardedOn(target, id, want, from, onSuccess)
		})
	}
}

// fencedHookClaim drives doHookClaim against an in-process store through the
// production claim (storeHookClaim, or claim when set), recording every store
// operation so a test can count what the claim wrote. The work query answers
// with the observations the test passes to run, which may be older than the
// store.
type fencedHookClaim struct {
	store    *beads.MemStore
	rec      *beadstest.OpRecordingStore
	claim    hookClaimFunc
	rejected []fencedHookClaimRejection
	failed   map[string]error
}

// fencedHookClaimTick is what one `gc hook --claim` tick produced.
type fencedHookClaimTick struct {
	code           int
	stdout, stderr string
	drained        bool
}

// fencedHookClaimRejection is one bead.claim_rejected the hook reported.
type fencedHookClaimRejection struct {
	beadID, holder string
}

const fencedClaimActor = "worker-1"

func newFencedHookClaim(delegate *beads.MemStore, wrap func(*beads.MemStore) beads.Store) *fencedHookClaim {
	var inner beads.Store = delegate
	if wrap != nil {
		inner = wrap(delegate)
	}
	return &fencedHookClaim{store: delegate, rec: beadstest.NewOpRecordingStore(inner), failed: map[string]error{}}
}

// seed creates an open, unassigned bead routed to the worker pool at step.
func (f *fencedHookClaim) seed(t *testing.T, step string) beads.Bead {
	t.Helper()
	b, err := f.store.Create(beads.Bead{Title: "step " + step, Type: "task", Status: "open", Metadata: map[string]string{
		beadmeta.RoutedToMetadataKey:   "worker",
		beadmeta.RootBeadIDMetadataKey: "root-1",
		beadmeta.StepIDMetadataKey:     step,
	}})
	if err != nil {
		t.Fatalf("seeding step %q: %v", step, err)
	}
	return b
}

// run is one `gc hook --claim` tick whose work query served observed, ending
// in one result line.
func (f *fencedHookClaim) run(t *testing.T, observed ...beads.Bead) (hookClaimJSONResult, string) {
	t.Helper()
	tick := f.tick(t, observed...)
	if tick.code != 0 {
		t.Fatalf("doHookClaim = %d, want 0; stderr=%s", tick.code, tick.stderr)
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal([]byte(tick.stdout), &result); err != nil {
		t.Fatalf("stdout is not one JSON result: %v\nraw: %s\nstderr: %s", err, tick.stdout, tick.stderr)
	}
	return result, tick.stderr
}

// tick is one `gc hook --claim` tick whose work query served observed.
func (f *fencedHookClaim) tick(t *testing.T, observed ...beads.Bead) fencedHookClaimTick {
	t.Helper()
	rows, err := json.Marshal(observed)
	if err != nil {
		t.Fatalf("encoding work query rows: %v", err)
	}
	claim := f.claim
	if claim == nil {
		claim = storeHookClaim(f.rec)
	}
	var tick fencedHookClaimTick
	ops := hookClaimOps{
		Runner: func(string, string) (string, error) { return string(rows), nil },
		Claim:  claim,
		ReadWorkMeta: func(_ context.Context, _ string, _ []string, beadID, _ string) (beads.Bead, error) {
			return f.rec.Get(beadID)
		},
		StampWorkMeta: func(_ context.Context, _ string, _ []string, beadID, _ string, patch map[string]string) error {
			return f.rec.Update(beadID, beads.UpdateOpts{Metadata: patch})
		},
		Release: func(_ context.Context, _ string, _ []string, beadID, assignee string) (bool, error) {
			return f.rec.ReleaseIfCurrent(beadID, assignee)
		},
		EmitClaimRejected: func(beadID, holder, _ string) {
			f.rejected = append(f.rejected, fencedHookClaimRejection{beadID: beadID, holder: holder})
		},
		EmitClaimFailed:          func(beadID string, _ hookClaimOptions, err error) { f.failed[beadID] = err },
		EmitExecutionStepStarted: func(beads.Bead, string, []string, string) {},
		ListContinuation: func(context.Context, string, []string, string, string) ([]beads.Bead, error) {
			return nil, nil
		},
		ResolveWorkBranch: func(hookClaimWorkTree) string { return "" },
		PublishRunMap:     noopPublishRunMap,
		StampSessionClaim: noopStampSessionClaim,
		DrainAck: func(io.Writer) error {
			tick.drained = true
			return nil
		},
		ReadWorkStarted: noStartedClaims,
	}
	var stdout, stderr bytes.Buffer
	tick.code = doHookClaim("work-query", t.TempDir(), hookClaimOptions{
		Assignee:           fencedClaimActor,
		IdentityCandidates: []string{fencedClaimActor},
		RouteTargets:       []string{"worker"},
		Env:                []string{"GC_SESSION_ID=mc-sess1", "GC_SESSION_NAME=" + fencedClaimActor},
		DrainAck:           true,
		JSON:               true,
	}, ops, &stdout, &stderr)
	tick.stdout, tick.stderr = stdout.String(), stderr.String()
	return tick
}

// writesTo lists the store writes that landed on id, by op kind.
func (f *fencedHookClaim) writesTo(id string) []string {
	reads := map[string]bool{
		beadstest.OpGet: true, beadstest.OpList: true, beadstest.OpReady: true,
		beadstest.OpGetLocalString: true, beadstest.OpPing: true, beadstest.OpDepList: true,
		beadstest.OpDepListBatch: true, beadstest.OpDepMetadata: true,
	}
	var writes []string
	for _, op := range f.rec.Ops() {
		if op.ID == id && !reads[op.Kind] && op.Err == nil {
			writes = append(writes, op.Kind)
		}
	}
	return writes
}

// moveStep is another writer moving bead id to step after the work query read it.
func (f *fencedHookClaim) moveStep(t *testing.T, id, step string) {
	t.Helper()
	if err := f.store.SetMetadata(id, beadmeta.StepIDMetadataKey, step); err != nil {
		t.Fatalf("moving %s to step %q: %v", id, step, err)
	}
}

func (f *fencedHookClaim) mustGet(t *testing.T, id string) beads.Bead {
	t.Helper()
	b, err := f.store.Get(id)
	if err != nil {
		t.Fatalf("Get(%s): %v", id, err)
	}
	return b
}

// claimWriteCapture is a revision-fenced store that records the options of
// every fenced write (UpdateIfMatch) made to it.
type claimWriteCapture struct {
	*beads.MemStore
	fenced []beads.UpdateOpts
}

func (c *claimWriteCapture) UpdateIfMatch(id string, expectedRevision int64, opts beads.UpdateOpts) error {
	c.fenced = append(c.fenced, opts)
	return c.MemStore.UpdateIfMatch(id, expectedRevision, opts)
}

// TestHookClaimFreshTierWritesGenerationAndIdentityInOneWrite pins AC-2: a
// fresh claim is one revision-fenced write carrying the status, the assignee,
// the next claim generation and the session identity, and nothing else. The
// claim time is stamped after delivery, by the one write that follows it.
func TestHookClaimFreshTierWritesGenerationAndIdentityInOneWrite(t *testing.T) {
	capture := &claimWriteCapture{MemStore: beads.NewMemStore()}
	f := newFencedHookClaim(capture.MemStore, func(*beads.MemStore) beads.Store { return capture })
	work := f.seed(t, "build")

	result, stderr := f.run(t, work)
	if result.Action != "work" || result.BeadID != work.ID {
		t.Fatalf("result = %+v, want work on %s; stderr=%s", result, work.ID, stderr)
	}
	if got, want := f.writesTo(work.ID), []string{beadstest.OpUpdateIfMatch, beadstest.OpUpdate}; !reflect.DeepEqual(got, want) {
		t.Fatalf("writes to %s = %q, want the fenced claim then the post-delivery stamp %q", work.ID, got, want)
	}
	if len(capture.fenced) != 1 {
		t.Fatalf("fenced writes = %d, want the one claim write", len(capture.fenced))
	}
	claimWrite := capture.fenced[0]
	if claimWrite.Status == nil || *claimWrite.Status != "in_progress" || claimWrite.Assignee == nil || *claimWrite.Assignee != fencedClaimActor {
		t.Fatalf("claim write = %+v, want status in_progress and assignee %s", claimWrite, fencedClaimActor)
	}
	if want := map[string]string{
		beadmeta.ClaimGenerationMetadataKey: "1",
		beadmeta.SessionIDMetadataKey:       "mc-sess1",
		beadmeta.SessionNameMetadataKey:     fencedClaimActor,
	}; !reflect.DeepEqual(claimWrite.Metadata, want) {
		t.Fatalf("claim write metadata = %v, want exactly the generation and the session identity %v", claimWrite.Metadata, want)
	}
	claimed := f.mustGet(t, work.ID)
	if claimed.Status != "in_progress" || claimed.Assignee != fencedClaimActor {
		t.Fatalf("claimed bead status=%q assignee=%q, want in_progress/%s", claimed.Status, claimed.Assignee, fencedClaimActor)
	}
	if claimed.Metadata[beadmeta.ClaimedAtMetadataKey] == "" {
		t.Errorf("%s missing after delivery", beadmeta.ClaimedAtMetadataKey)
	}
}

// TestHookClaimGivenBackLeavesNoClaimTime pins that a claim the hook gives back
// before delivery leaves no claim time on the reopened bead. Here the readback
// finds an exclusion added after the work query read the bead, so the hook
// releases the claim it just won. The claim write recorded only the session
// identity and the generation; the write-once gc.claimed_at, like the checkout
// keys, waits for delivery, so the next claimant stamps its own.
func TestHookClaimGivenBackLeavesNoClaimTime(t *testing.T) {
	f := newFencedHookClaim(beads.NewMemStore(), nil)
	work := f.seed(t, "build")
	if err := f.store.SetMetadata(work.ID, beadmeta.ExcludeClaimantsMetadataKey, fencedClaimActor); err != nil {
		t.Fatalf("excluding this session after the read: %v", err)
	}

	result, stderr := f.run(t, work)
	if result.Action != "drain" || result.Reason != hookClaimReasonNoWork {
		t.Fatalf("result = %+v, want drain/%s after giving the claim back; stderr=%s", result, hookClaimReasonNoWork, stderr)
	}
	if !strings.Contains(stderr, "released "+work.ID) {
		t.Fatalf("stderr = %q, want the release of %s reported", stderr, work.ID)
	}
	reopened := f.mustGet(t, work.ID)
	if reopened.Status != "open" || reopened.Assignee != "" {
		t.Fatalf("reopened bead status=%q assignee=%q, want open and unassigned", reopened.Status, reopened.Assignee)
	}
	for _, key := range []string{beadmeta.ClaimedAtMetadataKey, beadmeta.WorkDirMetadataKey, beadmeta.WorkBranchMetadataKey} {
		if got, ok := reopened.Metadata[key]; ok {
			t.Errorf("reopened bead carries %s=%q from a claim that was given back", key, got)
		}
	}
}

// lostAnswerStore is a revision-fenced store whose claim write to id lands and
// then reports the transport failure that loses its answer, the shape of a bd
// whose connection dropped after the server applied the update. unreadable
// also fails every read of id once that write landed, so no re-read can tell
// it landed. guarded makes it a bd without --if-revision: the revision fence
// answers unsupported, and claims land through the status/assignee guard.
// claims lists the id of every claim write sent to it.
type lostAnswerStore struct {
	*beads.MemStore
	id                  string
	unreadable, guarded bool
	landed              bool
	claims              []string
}

func (s *lostAnswerStore) Get(id string) (beads.Bead, error) {
	if s.unreadable && s.landed && id == s.id {
		return beads.Bead{}, errors.New("bd show: read tcp 127.0.0.1:3307: connection reset by peer")
	}
	return s.MemStore.Get(id)
}

func (s *lostAnswerStore) UpdateIfMatch(id string, expectedRevision int64, opts beads.UpdateOpts) error {
	if s.guarded {
		return beads.ErrConditionalWriteUnsupported
	}
	s.claims = append(s.claims, id)
	if err := s.MemStore.UpdateIfMatch(id, expectedRevision, opts); err != nil {
		return err
	}
	return s.answer(id)
}

func (s *lostAnswerStore) UpdateIfAssignment(id, expectedStatus, expectedAssignee string, opts beads.UpdateOpts) (bool, error) {
	s.claims = append(s.claims, id)
	current, err := s.MemStore.Get(id)
	if err != nil {
		return false, err
	}
	if current.Status != expectedStatus || current.Assignee != expectedAssignee {
		return false, nil
	}
	if err := s.Update(id, opts); err != nil {
		return false, err
	}
	if err := s.answer(id); err != nil {
		return false, err
	}
	return true, nil
}

// answer is the reply to a write that landed on id: the lost answer for id's
// claim, success for every other write.
func (s *lostAnswerStore) answer(id string) error {
	if id != s.id {
		return nil
	}
	s.landed = true
	return errors.New("bd update: read tcp 127.0.0.1:3307: connection reset by peer")
}

// TestHookClaimSettlesAClaimWriteWhoseAnswerWasLost pins that a claim whose
// fenced write landed but whose answer was lost is handed out, not skipped:
// the claim re-reads the bead, finds its own write, and the hook delivers that
// bead instead of recording a failed claim and claiming a second one (or
// draining) while the first stays in_progress under this session.
func TestHookClaimSettlesAClaimWriteWhoseAnswerWasLost(t *testing.T) {
	t.Run("a later candidate is left alone", func(t *testing.T) {
		store := &lostAnswerStore{MemStore: beads.NewMemStore()}
		f := newFencedHookClaim(store.MemStore, func(*beads.MemStore) beads.Store { return store })
		first := f.seed(t, "build")
		second := f.seed(t, "review")
		store.id = first.ID

		result, stderr := f.run(t, first, second)
		if result.Action != "work" || result.BeadID != first.ID {
			t.Fatalf("result = %+v, want work on %s, the bead whose claim landed; stderr=%s", result, first.ID, stderr)
		}
		if writes := f.writesTo(second.ID); len(writes) != 0 {
			t.Fatalf("second candidate was written %q; the hook claimed a second bead", writes)
		}
		if len(f.failed) != 0 {
			t.Fatalf("claim_failed recorded for %v; the claim landed", f.failed)
		}
		if got := f.mustGet(t, first.ID); got.Status != "in_progress" || got.Assignee != fencedClaimActor {
			t.Fatalf("first bead status=%q assignee=%q, want in_progress/%s", got.Status, got.Assignee, fencedClaimActor)
		}
	})
	t.Run("a sole candidate is not drained", func(t *testing.T) {
		store := &lostAnswerStore{MemStore: beads.NewMemStore()}
		f := newFencedHookClaim(store.MemStore, func(*beads.MemStore) beads.Store { return store })
		work := f.seed(t, "build")
		store.id = work.ID

		result, stderr := f.run(t, work)
		if result.Action != "work" || result.BeadID != work.ID {
			t.Fatalf("result = %+v, want work on %s, not a %s drain; stderr=%s", result, work.ID, hookClaimReasonClaimsErrored, stderr)
		}
	})
}

// TestHookClaimStopsOnAClaimWhoseOutcomeIsUnknown pins the fresh tier's answer
// to a claim write whose answer was lost and whose re-read failed too, on the
// revision-fenced tier and on the guarded tier alike. Nothing tells whether the
// write landed, so the bead may be this session's: the hook exits non-zero with
// no result line and no drain, and leaves the next candidate untouched, rather
// than record a failed claim and claim a second bead while the first may sit
// in_progress under this session with no receipt.
func TestHookClaimStopsOnAClaimWhoseOutcomeIsUnknown(t *testing.T) {
	for _, tc := range []struct {
		name    string
		guarded bool
	}{
		{name: "revision fence"},
		{name: "status and assignee guard", guarded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &lostAnswerStore{MemStore: beads.NewMemStore(), unreadable: true, guarded: tc.guarded}
			f := newFencedHookClaim(store.MemStore, func(*beads.MemStore) beads.Store { return store })
			if tc.guarded {
				f.claim = guardedStoreHookClaim(store)
			}
			first := f.seed(t, "build")
			second := f.seed(t, "review")
			store.id = first.ID

			tick := f.tick(t, first, second)
			if tick.code == 0 || tick.stdout != "" || tick.drained {
				t.Fatalf("tick = exit %d, stdout %q, drained %v; want a non-zero exit with no result line and no drain; stderr=%s",
					tick.code, tick.stdout, tick.drained, tick.stderr)
			}
			if want := []string{first.ID}; !reflect.DeepEqual(store.claims, want) {
				t.Fatalf("claim writes = %q, want only %q: the hook went on to claim another bead", store.claims, want)
			}
			if got := f.mustGet(t, second.ID); got.Status != "open" || got.Assignee != "" || got.Metadata[beadmeta.ClaimGenerationMetadataKey] != "" {
				t.Fatalf("second bead status=%q assignee=%q generation=%q, want it untouched",
					got.Status, got.Assignee, got.Metadata[beadmeta.ClaimGenerationMetadataKey])
			}
			if got := f.mustGet(t, first.ID); got.Status != "in_progress" || got.Assignee != fencedClaimActor {
				t.Fatalf("first bead status=%q assignee=%q, want the claim that landed unseen (in_progress/%s)", got.Status, got.Assignee, fencedClaimActor)
			}
			if !strings.Contains(tick.stderr, first.ID) {
				t.Fatalf("stderr = %q, want the unresolved claim of %s named", tick.stderr, first.ID)
			}
		})
	}
}

// TestHookClaimFreshTierRefusesMovedStep pins AC-3: a candidate whose step moved
// after the work query read it is refused unwritten as a lost claim, not a
// failed one, and the hook goes on to the next candidate.
func TestHookClaimFreshTierRefusesMovedStep(t *testing.T) {
	t.Run("next candidate is claimed", func(t *testing.T) {
		f := newFencedHookClaim(beads.NewMemStore(), nil)
		moved := f.seed(t, "build")
		next := f.seed(t, "review")
		f.moveStep(t, moved.ID, "test")

		result, stderr := f.run(t, moved, next)
		if result.Action != "work" || result.BeadID != next.ID {
			t.Fatalf("result = %+v, want work on %s; stderr=%s", result, next.ID, stderr)
		}
		if writes := f.writesTo(moved.ID); len(writes) != 0 {
			t.Fatalf("moved step was written: %q", writes)
		}
		if got := f.mustGet(t, moved.ID); got.Metadata[beadmeta.StepIDMetadataKey] != "test" || got.Assignee != "" {
			t.Fatalf("moved step = step %q assignee %q, want test and unassigned", got.Metadata[beadmeta.StepIDMetadataKey], got.Assignee)
		}
		if want := []fencedHookClaimRejection{{beadID: moved.ID}}; !reflect.DeepEqual(f.rejected, want) {
			t.Fatalf("claim rejections = %+v, want %+v", f.rejected, want)
		}
		if len(f.failed) != 0 {
			t.Fatalf("claim_failed recorded for %v; a moved step is a lost claim", f.failed)
		}
	})
	t.Run("sole candidate drains no_work", func(t *testing.T) {
		f := newFencedHookClaim(beads.NewMemStore(), nil)
		moved := f.seed(t, "build")
		f.moveStep(t, moved.ID, "test")

		result, stderr := f.run(t, moved)
		if result.Action != "drain" || result.Reason != hookClaimReasonNoWork {
			t.Fatalf("result = %+v, want drain/%s (not %s); stderr=%s", result, hookClaimReasonNoWork, hookClaimReasonClaimsErrored, stderr)
		}
		if len(f.failed) != 0 {
			t.Fatalf("claim_failed recorded for %v", f.failed)
		}
	})
}

// claimRacingStore lets a rival session claim one bead between this session's
// fencing read and its write.
type claimRacingStore struct {
	*beads.MemStore
	id, rival string
	raced     bool
}

func (s *claimRacingStore) Get(id string) (beads.Bead, error) {
	b, err := s.MemStore.Get(id)
	if err == nil && id == s.id && !s.raced {
		s.raced = true
		status := "in_progress"
		if uerr := s.Update(id, beads.UpdateOpts{Status: &status, Assignee: &s.rival}); uerr != nil {
			return beads.Bead{}, uerr
		}
	}
	return b, err
}

// TestHookClaimFreshTierRefusesAssigneeTakenAfterRead pins AC-4: a candidate a
// rival session claims after this session read it is left to the rival, and
// the rejection names the rival as the holder.
func TestHookClaimFreshTierRefusesAssigneeTakenAfterRead(t *testing.T) {
	store := beads.NewMemStore()
	racer := &claimRacingStore{MemStore: store, rival: "worker-2"}
	f := newFencedHookClaim(store, func(*beads.MemStore) beads.Store { return racer })
	work := f.seed(t, "build")
	racer.id = work.ID

	result, stderr := f.run(t, work)
	if result.Action != "drain" || result.Reason != hookClaimReasonNoWork {
		t.Fatalf("result = %+v, want drain/%s; stderr=%s", result, hookClaimReasonNoWork, stderr)
	}
	if !racer.raced {
		t.Fatal("the rival never claimed: the claim did not read the bead before writing")
	}
	if writes := f.writesTo(work.ID); len(writes) != 0 {
		t.Fatalf("this session wrote %q to the rival's bead", writes)
	}
	if got := f.mustGet(t, work.ID); got.Assignee != "worker-2" || got.Metadata[beadmeta.SessionIDMetadataKey] != "" {
		t.Fatalf("bead assignee=%q session=%q, want worker-2 and no session stamp from this session", got.Assignee, got.Metadata[beadmeta.SessionIDMetadataKey])
	}
	if want := []fencedHookClaimRejection{{beadID: work.ID, holder: "worker-2"}}; !reflect.DeepEqual(f.rejected, want) {
		t.Fatalf("claim rejections = %+v, want %+v", f.rejected, want)
	}
}

// assignToSession assigns b to this session, still open, with meta merged in,
// the way a pre-assigned step reaches the ready-assignment tier.
func (f *fencedHookClaim) assignToSession(t *testing.T, b beads.Bead, meta map[string]string) beads.Bead {
	t.Helper()
	actor := fencedClaimActor
	if err := f.store.Update(b.ID, beads.UpdateOpts{Assignee: &actor, Metadata: meta}); err != nil {
		t.Fatalf("assigning %s to this session: %v", b.ID, err)
	}
	return f.mustGet(t, b.ID)
}

// TestHookClaimReadyTierFencedAndWritesGeneration pins AC-5: promoting an open
// bead already assigned to this session is one fenced write that records the
// next claim generation with the session identity, and a step moved after the
// read leaves the bead unwritten.
func TestHookClaimReadyTierFencedAndWritesGeneration(t *testing.T) {
	t.Run("promotes with the next generation", func(t *testing.T) {
		f := newFencedHookClaim(beads.NewMemStore(), nil)
		work := f.assignToSession(t, f.seed(t, "build"), map[string]string{beadmeta.ClaimGenerationMetadataKey: "3"})

		result, stderr := f.run(t, work)
		if result.Action != "work" || result.BeadID != work.ID {
			t.Fatalf("result = %+v, want work on %s; stderr=%s", result, work.ID, stderr)
		}
		if got, want := f.writesTo(work.ID), []string{beadstest.OpUpdateIfMatch, beadstest.OpUpdate}; !reflect.DeepEqual(got, want) {
			t.Fatalf("writes to %s = %q, want the fenced promotion then the post-delivery stamp %q", work.ID, got, want)
		}
		claimed := f.mustGet(t, work.ID)
		if claimed.Status != "in_progress" || claimed.Assignee != fencedClaimActor {
			t.Fatalf("promoted bead status=%q assignee=%q, want in_progress/%s", claimed.Status, claimed.Assignee, fencedClaimActor)
		}
		if got := claimed.Metadata[beadmeta.ClaimGenerationMetadataKey]; got != "4" {
			t.Errorf("%s = %q, want 4", beadmeta.ClaimGenerationMetadataKey, got)
		}
		if got := claimed.Metadata[beadmeta.SessionIDMetadataKey]; got != "mc-sess1" {
			t.Errorf("%s = %q, want mc-sess1", beadmeta.SessionIDMetadataKey, got)
		}
	})
	t.Run("moved step is left unwritten", func(t *testing.T) {
		f := newFencedHookClaim(beads.NewMemStore(), nil)
		work := f.assignToSession(t, f.seed(t, "build"), nil)
		f.moveStep(t, work.ID, "test")

		result, stderr := f.run(t, work)
		if result.Action == "work" {
			t.Fatalf("result = %+v, want no work from a moved step; stderr=%s", result, stderr)
		}
		if writes := f.writesTo(work.ID); len(writes) != 0 {
			t.Fatalf("moved step was written: %q", writes)
		}
		if got := f.mustGet(t, work.ID); got.Status != "open" || got.Metadata[beadmeta.ClaimGenerationMetadataKey] != "" {
			t.Fatalf("moved step status=%q generation=%q, want open and no generation", got.Status, got.Metadata[beadmeta.ClaimGenerationMetadataKey])
		}
	})
	t.Run("generation advanced after the read is a stale refusal", func(t *testing.T) {
		f := newFencedHookClaim(beads.NewMemStore(), nil)
		work := f.assignToSession(t, f.seed(t, "build"), map[string]string{beadmeta.ClaimGenerationMetadataKey: "3"})
		// Another claim cycle advanced the generation after the read and
		// released the bead back to open under this session.
		if err := f.store.SetMetadata(work.ID, beadmeta.ClaimGenerationMetadataKey, "4"); err != nil {
			t.Fatalf("advancing the claim generation of %s: %v", work.ID, err)
		}

		result, stderr := f.run(t, work)
		if result.Action == "work" {
			t.Fatalf("result = %+v, want no work from a stale generation; stderr=%s", result, stderr)
		}
		if writes := f.writesTo(work.ID); len(writes) != 0 {
			t.Fatalf("stale observation was written: %q", writes)
		}
		if got := f.mustGet(t, work.ID); got.Status != "open" || got.Metadata[beadmeta.ClaimGenerationMetadataKey] != "4" {
			t.Fatalf("stale bead status=%q generation=%q, want open and the advanced 4 untouched", got.Status, got.Metadata[beadmeta.ClaimGenerationMetadataKey])
		}
		if err, ok := f.failed[work.ID]; ok {
			t.Fatalf("claim_failed recorded for %s (%v): a stale generation is a refusal, not a failed write", work.ID, err)
		}
	})
}

// TestHookClaimNoConditionalWriteFailsClosed pins AC-7: a claim store with no
// revision fence and no assignment guard writes nothing and reports a failed
// claim naming the missing capability.
func TestHookClaimNoConditionalWriteFailsClosed(t *testing.T) {
	store := beads.NewMemStore()
	store.DisableConditionalWrites = true
	f := newFencedHookClaim(store, nil)
	work := f.seed(t, "build")

	result, stderr := f.run(t, work)
	if result.Action != "drain" || result.Reason != hookClaimReasonClaimsErrored {
		t.Fatalf("result = %+v, want drain/%s; stderr=%s", result, hookClaimReasonClaimsErrored, stderr)
	}
	if writes := f.writesTo(work.ID); len(writes) != 0 {
		t.Fatalf("an unfenced store was written: %q", writes)
	}
	if got := f.mustGet(t, work.ID); got.Status != "open" || got.Assignee != "" {
		t.Fatalf("bead status=%q assignee=%q, want open and unassigned", got.Status, got.Assignee)
	}
	err, ok := f.failed[work.ID]
	if !ok {
		t.Fatalf("no claim_failed for %s; failed=%v", work.ID, f.failed)
	}
	if !errors.Is(err, beads.ErrConditionalWriteUnsupported) || !strings.Contains(err.Error(), "conditional writes unsupported") {
		t.Fatalf("claim_failed error = %v, want one naming the missing conditional-write capability", err)
	}
}

// TestHookClaimWithBdStoreSettlesAnUnacknowledgedUpdate pins the bd claim's
// answer to a fenced update that landed but whose answer was lost: bd never
// replays such a write, so the claim re-reads the bead, finds its own write
// and reports the claim won, on the revision-fenced tier and on the guarded
// tier alike. One update ran; nothing was retried.
func TestHookClaimWithBdStoreSettlesAnUnacknowledgedUpdate(t *testing.T) {
	for _, tc := range []struct {
		name          string
		revisionFence bool
	}{
		{name: "revision fence", revisionFence: true},
		{name: "status and assignee guard", revisionFence: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bd := &claimBd{
				t:             t,
				revisionFence: tc.revisionFence,
				before:        `{"id":"work-1","status":"open","revision":7,"metadata":{"gc.routed_to":"worker","gc.step_id":"build"}}`,
				after:         `{"id":"work-1","status":"in_progress","assignee":"worker-1","revision":8,"metadata":{"gc.routed_to":"worker","gc.step_id":"build","gc.claim_generation":"1","gc.session_id":"mc-sess1","gc.session_name":"worker-1"}}`,
				updateErr:     errors.New("exit status 1: Error: read tcp 127.0.0.1:52144->127.0.0.1:3307: read: connection reset by peer"),
			}
			bd.install()
			observed := beads.Bead{ID: "work-1", Status: "open", Metadata: map[string]string{"gc.routed_to": "worker", "gc.step_id": "build"}}

			claimed, ok, err := hookClaimWithBdStore(context.Background(), "/rig", nil, hookClaimRequest{
				Observed: observed,
				Actor:    "worker-1",
				Identity: map[string]string{
					beadmeta.SessionIDMetadataKey:   "mc-sess1",
					beadmeta.SessionNameMetadataKey: "worker-1",
				},
			})
			if err != nil || !ok {
				t.Fatalf("hookClaimWithBdStore = (ok=%v, err=%v), want the landed claim reported won", ok, err)
			}
			if claimed.Status != "in_progress" || claimed.Assignee != "worker-1" || claimed.Metadata[beadmeta.ClaimGenerationMetadataKey] != "1" {
				t.Fatalf("claimed = status %q assignee %q generation %q, want the landed claim", claimed.Status, claimed.Assignee, claimed.Metadata[beadmeta.ClaimGenerationMetadataKey])
			}
			if len(bd.updates) != 1 {
				t.Fatalf("bd updates = %#v, want exactly one: a write whose answer was lost is never replayed", bd.updates)
			}
		})
	}
}

// TestHookClaimWithBdStoreLeavesAnUnsettledUpdateUnknown pins the bd claim's
// answer to a fenced update whose answer was lost and whose re-read failed too,
// on both tiers: the claim is neither won nor a known commit but an unknown
// outcome (molecule.ErrClaimOutcomeUnknown), and the update ran once.
func TestHookClaimWithBdStoreLeavesAnUnsettledUpdateUnknown(t *testing.T) {
	for _, tc := range []struct {
		name          string
		revisionFence bool
	}{
		{name: "revision fence", revisionFence: true},
		{name: "status and assignee guard", revisionFence: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bd := &claimBd{
				t:             t,
				revisionFence: tc.revisionFence,
				before:        `{"id":"work-1","status":"open","revision":7,"metadata":{"gc.routed_to":"worker","gc.step_id":"build"}}`,
				updateErr:     errors.New("exit status 1: Error: read tcp 127.0.0.1:52144->127.0.0.1:3307: read: connection reset by peer"),
				showErr:       errors.New("exit status 1: Error: read tcp 127.0.0.1:52146->127.0.0.1:3307: read: connection reset by peer"),
			}
			bd.install()
			observed := beads.Bead{ID: "work-1", Status: "open", Metadata: map[string]string{"gc.routed_to": "worker", "gc.step_id": "build"}}

			_, ok, err := hookClaimWithBdStore(context.Background(), "/rig", nil, hookClaimRequest{Observed: observed, Actor: "worker-1"})
			if ok || !errors.Is(err, molecule.ErrClaimOutcomeUnknown) || errors.Is(err, molecule.ErrClaimReadbackFailed) {
				t.Fatalf("hookClaimWithBdStore = (ok=%v, err=%v), want an unknown outcome: not won, not a known commit", ok, err)
			}
			if len(bd.updates) != 1 {
				t.Fatalf("bd updates = %#v, want exactly one: a write whose answer was lost is never replayed", bd.updates)
			}
		})
	}
}

// TestHookClaimWithBdStoreGuardedTierOneUpdate pins AC-6: against a bd that
// lacks --if-revision but guards on status and assignee, the claim is one
// `bd update` fenced on the observed open/unassigned state that carries the
// status, the assignee, the first claim generation and the session identity,
// and never a `bd update --claim`.
func TestHookClaimWithBdStoreGuardedTierOneUpdate(t *testing.T) {
	bd := &claimBd{
		t:             t,
		revisionFence: false,
		before:        `{"id":"work-1","status":"open","revision":7,"metadata":{"gc.routed_to":"worker","gc.step_id":"build"}}`,
		after:         `{"id":"work-1","status":"in_progress","assignee":"worker-1","revision":8,"metadata":{"gc.routed_to":"worker","gc.step_id":"build","gc.claim_generation":"1","gc.session_id":"mc-sess1","gc.session_name":"worker-1"}}`,
	}
	bd.install()
	observed := beads.Bead{ID: "work-1", Status: "open", Metadata: map[string]string{"gc.routed_to": "worker", "gc.step_id": "build"}}

	claimed, ok, err := hookClaimWithBdStore(context.Background(), "/rig", nil, hookClaimRequest{
		Observed: observed,
		Actor:    "worker-1",
		Identity: map[string]string{
			beadmeta.SessionIDMetadataKey:   "mc-sess1",
			beadmeta.SessionNameMetadataKey: "worker-1",
		},
	})
	if err != nil || !ok {
		t.Fatalf("hookClaimWithBdStore = (ok=%v, err=%v), want a won claim", ok, err)
	}
	if claimed.Assignee != "worker-1" || claimed.Metadata[beadmeta.ClaimGenerationMetadataKey] != "1" {
		t.Fatalf("claimed = assignee %q generation %q, want worker-1 and 1", claimed.Assignee, claimed.Metadata[beadmeta.ClaimGenerationMetadataKey])
	}
	want := [][]string{{
		"update", "--json", "work-1",
		"--status", "in_progress",
		"--assignee", "worker-1",
		"--set-metadata", "gc.claim_generation=1",
		"--set-metadata", "gc.session_id=mc-sess1",
		"--set-metadata", "gc.session_name=worker-1",
		"--if-status", "open",
		"--if-assignee", "",
	}}
	if !reflect.DeepEqual(bd.updates, want) {
		t.Fatalf("bd updates = %#v, want exactly %#v", bd.updates, want)
	}
	for _, call := range bd.calls {
		if call[0] == "update" && slices.Contains(call, "--claim") {
			t.Fatalf("bd ran an unfenced claim: %#v", call)
		}
	}
}

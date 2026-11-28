package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/dispatch"
	"github.com/gastownhall/gascity/internal/formula"
)

// newHeldRetryCityFixture mints the cmd-layer shape of a held retry control:
// an open kind=retry control stamped gc.on_hard_fail=hold whose attempt 1
// closed fail/hard and whose hold a first sweep already recorded.
func newHeldRetryCityFixture(t *testing.T) (cityDir string, store beads.Store, controlID string) {
	t.Helper()
	clearGCEnv(t)
	cityDir = t.TempDir()
	store = beads.NewMemStore()
	create := func(b beads.Bead) beads.Bead {
		t.Helper()
		created, err := store.Create(b)
		if err != nil {
			t.Fatalf("create %q: %v", b.Title, err)
		}
		return created
	}
	root := create(beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
		},
	})
	spec := &formula.Step{ID: "review", Title: "Review", Type: "task", Retry: &formula.RetrySpec{MaxAttempts: 2}}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal step spec: %v", err)
	}
	control := create(beads.Bead{
		Title: "reviewed step",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":                      beadmeta.KindRetry,
			"gc.root_bead_id":              root.ID,
			"gc.step_ref":                  "mol-test.review",
			"gc.step_id":                   "review",
			"gc.max_attempts":              "2",
			"gc.on_exhausted":              "hard_fail",
			"gc.source_step_spec":          string(specJSON),
			"gc.control_epoch":             "1",
			beadmeta.OnHardFailMetadataKey: beadmeta.OnHardFailHold,
		},
	})
	attempt := create(beads.Bead{
		Title: "reviewed step attempt 1",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id":                 root.ID,
			"gc.step_ref":                     "mol-test.review.attempt.1",
			"gc.attempt":                      "1",
			beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
			beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassHard,
			beadmeta.FailureReasonMetadataKey: "approval_stale",
		},
	})
	if err := store.Close(attempt.ID); err != nil {
		t.Fatalf("close attempt: %v", err)
	}
	if err := store.DepAdd(control.ID, attempt.ID, "blocks"); err != nil {
		t.Fatalf("dep control->attempt: %v", err)
	}
	// One real dispatcher sweep performs the hold, exactly as production
	// would before an operator runs gc convoy release.
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	if err := runControlDispatcherWithStoreAndConfig(cityDir, cityDir, store, control.ID, cfg, io.Discard, io.Discard); err == nil {
		t.Fatal("hold sweep error = nil, want ErrControlPending")
	} else if !errors.Is(err, dispatch.ErrControlPending) {
		t.Fatalf("hold sweep error = %v, want ErrControlPending", err)
	}
	return cityDir, store, control.ID
}

// TestConvoyReleaseRetryStampsAndPokes covers AC-5's CLI leg: gc convoy
// release --retry records the decision on the control the sweep will consume
// and reports it; a release against a control that is not held is refused
// without writing.
func TestConvoyReleaseRetryStampsAndPokes(t *testing.T) {
	cityDir, store, controlID := newHeldRetryCityFixture(t)

	var stdout, stderr bytes.Buffer
	err := runConvoyReleaseForGraph(cityDir, beadstest.Graph(store), controlID, beadmeta.HoldReleaseRetry, &stdout, &stderr)
	if err != nil {
		t.Fatalf("runConvoyReleaseForGraph: %v (stderr: %s)", err, stderr.String())
	}
	if got, want := stdout.String(), "released "+controlID; !bytes.Contains([]byte(got), []byte(want)) {
		t.Fatalf("stdout = %q, want it to name the released control", got)
	}
	after, err := store.Get(controlID)
	if err != nil {
		t.Fatalf("get control: %v", err)
	}
	if got := after.Metadata[beadmeta.HoldReleaseMetadataKey]; got != beadmeta.HoldReleaseRetry {
		t.Fatalf("gc.hold_release = %q, want %q", got, beadmeta.HoldReleaseRetry)
	}
	if got := after.Metadata[beadmeta.HoldReleaseAttemptMetadataKey]; got != "1" {
		t.Fatalf("gc.hold_release_attempt = %q, want 1", got)
	}

	// A second release before the sweep consumed the first is a refused
	// re-release only when the hold is gone; here the hold is intact, so the
	// stamp is simply idempotent and the control stays open.
	notHeld := func(t *testing.T) {
		plain, err := store.Create(beads.Bead{Title: "unrelated", Type: "task"})
		if err != nil {
			t.Fatalf("create unrelated: %v", err)
		}
		err = runConvoyReleaseForGraph(cityDir, beadstest.Graph(store), plain.ID, beadmeta.HoldReleaseRetry, io.Discard, io.Discard)
		if !errors.Is(err, dispatch.ErrControlNotHeld) {
			t.Fatalf("release on a plain bead error = %v, want ErrControlNotHeld", err)
		}
		after, err := store.Get(plain.ID)
		if err != nil {
			t.Fatalf("get plain: %v", err)
		}
		if got := after.Metadata[beadmeta.HoldReleaseMetadataKey]; got != "" {
			t.Fatalf("refused release stamped gc.hold_release = %q", got)
		}
	}
	notHeld(t)
}

// TestConvoyReleaseRequiresExactlyOneDecision pins the flag contract:
// exactly one of --retry / --fail, enforced by cobra before any store is
// touched.
func TestConvoyReleaseRequiresExactlyOneDecision(t *testing.T) {
	clearGCEnv(t)

	none := newConvoyReleaseCmd(io.Discard, io.Discard)
	none.SetArgs([]string{"gcg-1"})
	err := none.Execute()
	if err == nil {
		t.Fatal("release without a decision flag: error = nil, want a required-flag error")
	}
	if msg := err.Error(); !bytes.Contains([]byte(msg), []byte("flag")) {
		t.Fatalf("error = %q, want a flag-group error before any city resolution", msg)
	}

	both := newConvoyReleaseCmd(io.Discard, io.Discard)
	both.SetArgs([]string{"gcg-1", "--retry", "--fail"})
	err = both.Execute()
	if err == nil {
		t.Fatal("release with both decision flags: error = nil, want a mutual-exclusion error")
	}
	if msg := err.Error(); !bytes.Contains([]byte(msg), []byte("flag")) {
		t.Fatalf("error = %q, want a flag-group error", msg)
	}
}

package main

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/dispatch"
)

// newHeldControlStore builds a workflow root, a retry control opted into
// on_hard_fail=hold, and its hard-failed attempt 1. held stamps the control
// as the dispatcher does once it holds attempt 1.
func newHeldControlStore(t *testing.T, held bool) (*beads.MemStore, string) {
	t.Helper()
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{Title: "workflow", Type: "molecule", Metadata: map[string]string{beadmeta.KindMetadataKey: "workflow"}})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	controlMeta := map[string]string{
		beadmeta.KindMetadataKey:        beadmeta.KindRetry,
		beadmeta.RootBeadIDMetadataKey:  root.ID,
		beadmeta.StepRefMetadataKey:     "mol-test.approve",
		beadmeta.MaxAttemptsMetadataKey: "1",
		beadmeta.OnHardFailMetadataKey:  beadmeta.OnHardFailHold,
	}
	if held {
		controlMeta[beadmeta.HeldAttemptMetadataKey] = "1"
	}
	control, err := store.Create(beads.Bead{Title: "approve", Metadata: controlMeta})
	if err != nil {
		t.Fatalf("create control: %v", err)
	}
	attempt, err := store.Create(beads.Bead{Title: "approve attempt 1", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey:    root.ID,
		beadmeta.StepRefMetadataKey:       "mol-test.approve.attempt.1",
		beadmeta.AttemptMetadataKey:       "1",
		beadmeta.RetryAttemptMetadataKey:  "1",
		beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
		beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassHard,
		beadmeta.FailureReasonMetadataKey: "approval_stale",
	}})
	if err != nil {
		t.Fatalf("create attempt: %v", err)
	}
	if err := store.Close(attempt.ID); err != nil {
		t.Fatalf("close attempt: %v", err)
	}
	if err := store.DepAdd(control.ID, attempt.ID, "blocks"); err != nil {
		t.Fatalf("dep add: %v", err)
	}
	return store, control.ID
}

// stubConvoyReleasePoke replaces the release poke for one test and counts the
// pokes issued.
func stubConvoyReleasePoke(t *testing.T) *int {
	t.Helper()
	pokes := 0
	previous := convoyReleasePoke
	convoyReleasePoke = func(string) error {
		pokes++
		return nil
	}
	t.Cleanup(func() { convoyReleasePoke = previous })
	return &pokes
}

func TestConvoyReleaseRetryStampsAndPokes(t *testing.T) {
	clearGCEnv(t)
	pokes := stubConvoyReleasePoke(t)
	store, controlID := newHeldControlStore(t, true)

	var stdout, stderr bytes.Buffer
	if err := releaseHeldControlInGraph(t.TempDir(), beadstest.Graph(store), controlID, beadmeta.HoldReleaseRetry, &stdout, &stderr); err != nil {
		t.Fatalf("releaseHeldControlInGraph: %v (stderr %q)", err, stderr.String())
	}
	control, err := store.Get(controlID)
	if err != nil {
		t.Fatalf("get control: %v", err)
	}
	if got := control.Metadata[beadmeta.HoldReleaseMetadataKey(1)]; got != beadmeta.HoldReleaseRetry {
		t.Fatalf("%s = %q, want retry", beadmeta.HoldReleaseMetadataKey(1), got)
	}
	if control.Status != "open" {
		t.Fatalf("control status = %q, want open: the dispatcher, not the CLI, carries the release out", control.Status)
	}
	if *pokes != 1 {
		t.Fatalf("pokes = %d, want 1", *pokes)
	}
	if want := "Released " + controlID + " attempt 1: retry\n"; stdout.String() != want {
		t.Fatalf("stdout = %q, want %q: the control and the held attempt the release decided", stdout.String(), want)
	}
}

func TestConvoyReleaseRefusesControlNotHeld(t *testing.T) {
	clearGCEnv(t)
	pokes := stubConvoyReleasePoke(t)
	store, controlID := newHeldControlStore(t, false)
	before, err := store.Get(controlID)
	if err != nil {
		t.Fatalf("get control: %v", err)
	}

	err = releaseHeldControlInGraph(t.TempDir(), beadstest.Graph(store), controlID, beadmeta.HoldReleaseRetry, io.Discard, io.Discard)
	if !errors.Is(err, dispatch.ErrControlNotHeld) {
		t.Fatalf("err = %v, want ErrControlNotHeld", err)
	}
	after, err := store.Get(controlID)
	if err != nil {
		t.Fatalf("get control: %v", err)
	}
	if !maps.Equal(after.Metadata, before.Metadata) {
		t.Fatalf("refused release changed the control metadata: %v -> %v", before.Metadata, after.Metadata)
	}
	if *pokes != 0 {
		t.Fatalf("pokes = %d, want 0 for a refused release", *pokes)
	}
}

func TestConvoyReleaseRefusesSecondDecision(t *testing.T) {
	clearGCEnv(t)
	pokes := stubConvoyReleasePoke(t)
	store, controlID := newHeldControlStore(t, true)
	if err := releaseHeldControlInGraph(t.TempDir(), beadstest.Graph(store), controlID, beadmeta.HoldReleaseRetry, io.Discard, io.Discard); err != nil {
		t.Fatalf("first release: %v", err)
	}

	var stdout bytes.Buffer
	err := releaseHeldControlInGraph(t.TempDir(), beadstest.Graph(store), controlID, beadmeta.HoldReleaseFail, &stdout, io.Discard)
	if !errors.Is(err, dispatch.ErrControlNotHeld) {
		t.Fatalf("second release err = %v, want ErrControlNotHeld", err)
	}
	control, err := store.Get(controlID)
	if err != nil {
		t.Fatalf("get control: %v", err)
	}
	if got := control.Metadata[beadmeta.HoldReleaseMetadataKey(1)]; got != beadmeta.HoldReleaseRetry {
		t.Fatalf("%s = %q, want the first decision, retry", beadmeta.HoldReleaseMetadataKey(1), got)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want no release reported for the refused decision", stdout.String())
	}
	if *pokes != 1 {
		t.Fatalf("pokes = %d, want 1: only the first release pokes", *pokes)
	}
}

func TestConvoyReleaseRequiresExactlyOneDecision(t *testing.T) {
	clearGCEnv(t)
	pokes := stubConvoyReleasePoke(t)
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{name: "neither", args: []string{"gc-1"}, want: "at least one of the flags in the group [retry fail] is required"},
		{name: "both", args: []string{"gc-1", "--retry", "--fail"}, want: "none of the others can be"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			cmd := newConvoyReleaseCmd(&stdout, &stderr)
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetArgs(tt.args)
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Execute(%v) err = %v, want %q", tt.args, err, tt.want)
			}
		})
	}
	if *pokes != 0 {
		t.Fatalf("pokes = %d, want 0", *pokes)
	}
}

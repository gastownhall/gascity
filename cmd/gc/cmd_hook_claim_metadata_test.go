package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// TestDecodeHookClaimBeadsToleratesNonStringMetadata pins the fix for the
// rig-wide claim outage (gcw-d95): the external `bd` CLI type-infers
// `--set-metadata key=true` as a JSON boolean (and numbers as JSON numbers),
// so a single bead carrying such a value used to poison the whole work_query
// decode with "cannot unmarshal bool into Go struct field Bead.metadata of
// type string" — failing decodeHookClaimBeads for the entire batch and
// blocking every worker in the rig from claiming any work.
//
// The decoder must tolerate non-string metadata values by coercing them to
// their string form, exactly as beads.StringMap already does on the bd list
// path.
func TestDecodeHookClaimBeadsToleratesNonStringMetadata(t *testing.T) {
	output := `[{"id":"gcw-1","metadata":{"refinery_reviewed":true,"count":42,"note":"ok"}}]`

	got, _, err := decodeHookClaimBeads(output)
	if err != nil {
		t.Fatalf("decodeHookClaimBeads returned error on non-string metadata: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("decoded %d beads, want 1", len(got))
	}

	meta := got[0].Metadata
	for _, tc := range []struct{ key, want string }{
		{"refinery_reviewed", "true"},
		{"count", "42"},
		{"note", "ok"},
	} {
		if meta[tc.key] != tc.want {
			t.Errorf("metadata[%q] = %q, want %q", tc.key, meta[tc.key], tc.want)
		}
	}
}

// TestDecodeHookClaimBeadsOneBadBeadDoesNotPoisonBatch proves the batch-level
// invariant that was the actual outage: a boolean-metadata bead sitting next to
// ordinary beads must not drop the good beads from the claim candidate set.
func TestDecodeHookClaimBeadsOneBadBeadDoesNotPoisonBatch(t *testing.T) {
	output := `[{"id":"a","metadata":{"note":"fine"}},{"id":"b","metadata":{"gc.parked":true}},{"id":"c"}]`

	got, _, err := decodeHookClaimBeads(output)
	if err != nil {
		t.Fatalf("decodeHookClaimBeads returned error: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("decoded %d beads, want 3 (one bool-metadata bead must not drop the batch)", len(got))
	}
	if got[1].Metadata["gc.parked"] != "true" {
		t.Errorf("metadata[gc.parked] = %q, want %q", got[1].Metadata["gc.parked"], "true")
	}
}

// Exercise the real hook and BdStore against the proxied command boundary.
// No clock tick, metadata side write or real store is involved.
func TestHookClaimAttemptAtCommandBoundary(t *testing.T) {
	prev := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = prev })
	row := beads.Bead{ID: "task-1", Status: "open", Metadata: beads.StringMap{beadmeta.SessionIDMetadataKey: "session-1"}}
	writes := 0
	hookClaimCommandRunnerWithEnvContext = func(_ context.Context, env map[string]string) beads.CommandRunner {
		return func(_ string, name string, args ...string) ([]byte, error) {
			if name != "bd" {
				t.Fatalf("unexpected command %s", name)
			}
			switch args[0] {
			case "update":
				if args[1] != row.ID || args[2] != "--claim" || args[len(args)-1] != "--json" {
					t.Fatalf("non-claim write %q", args)
				}
				actor := env["BEADS_ACTOR"]
				if row.Assignee != "" && row.Assignee != actor {
					return nil, errors.New("issue is already assigned to " + row.Assignee)
				}
				row.Assignee, row.Status = actor, "in_progress"
				for i := 3; i < len(args)-1; i += 2 {
					if args[i] != "--set-metadata" {
						t.Fatalf("unexpected command %q", args)
					}
					key, value, ok := strings.Cut(args[i+1], "=")
					if !ok {
						t.Fatalf("bad patch %q", args)
					}
					row.Metadata[key] = value
				}
				writes++
			case "show":
			default:
				t.Fatalf("unexpected command %q", args)
			}
			return json.Marshal([]beads.Bead{row})
		}
	}
	claim := func(who string, win bool) string {
		b, ok, err := hookClaimWithBdStore(t.Context(), "/rig", []string{"GC_SESSION_ID=" + who}, row.ID, who)
		if err != nil || ok != win {
			t.Fatalf("claim: ok=%v err=%v", ok, err)
		}
		if !win {
			return ""
		}
		return b.Metadata["gc.claim_attempt_id"]
	}
	first := claim("session-1", true)
	if first == "" {
		t.Fatal("missing durable claim attempt")
	}
	claim("session-2", false)
	if row.Metadata["gc.claim_attempt_id"] != first || writes != 1 {
		t.Fatal("losing claimant overwrote the winner")
	}
	row.Status, row.Assignee = "open", ""
	again := claim("session-1", true)
	if again == "" || again == first || writes != 2 {
		t.Fatalf("second claim got %q after %q (%d writes)", again, first, writes)
	}
}

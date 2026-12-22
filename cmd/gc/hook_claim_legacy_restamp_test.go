package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// legacyHeldBeadHookCity writes a city whose work query offers one in_progress
// bead held under legacyAssignee, plus a fake bd that enforces the two rules
// that make up the #5716 loop: a conditional reassign (--if-assignee) only
// lands while the stored assignee matches, and a close is rejected with
// "assignee mismatch" (exit 13) unless BEADS_ACTOR equals the stored assignee.
// It returns the file holding the stored assignee.
func legacyHeldBeadHookCity(t *testing.T, beadID, legacyAssignee string) (cityDir, ownerPath string) {
	t.Helper()
	return legacyHeldBeadHookCityWithRestamp(t, beadID, legacyAssignee, true)
}

// legacyHeldBeadHookCityWithRestamp is legacyHeldBeadHookCity with control over
// the conditional reassign: when restampWorks is false, every update carrying
// --if-assignee fails with a transient "database is locked" error and leaves the
// stored assignee untouched, while show keeps reading back the legacy owner.
func legacyHeldBeadHookCityWithRestamp(t *testing.T, beadID, legacyAssignee string, restampWorks bool) (cityDir, ownerPath string) {
	t.Helper()
	return legacyAssignedBeadHookCity(t, beadID, legacyAssignee, "in_progress", restampWorks)
}

// legacyAssignedBeadHookCity is the shared fixture. status is the bead's
// initial status: "in_progress" exercises adoption, "open" the ready-assignment
// tier, whose `update --claim` the fake bd honors like bd's idempotent claim
// (it lands only while the stored assignee is empty or equals BEADS_ACTOR, and
// moves the bead to in_progress).
func legacyAssignedBeadHookCity(t *testing.T, beadID, legacyAssignee, status string, restampWorks bool) (cityDir, ownerPath string) {
	t.Helper()
	cityDir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := fmt.Sprintf(`[workspace]
name = "test-city"

[[agent]]
name = "builder"
max_active_sessions = 3
work_query = "printf '[{\"id\":\"%s\",\"status\":\"%s\",\"assignee\":\"%s\",\"metadata\":{\"gc.routed_to\":\"builder\"}}]'"
`, beadID, status, legacyAssignee)
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeBin := t.TempDir()
	stateDir := t.TempDir()
	ownerPath = filepath.Join(stateDir, "owner")
	statusPath := filepath.Join(stateDir, "status")
	if err := os.WriteFile(ownerPath, []byte(legacyAssignee), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statusPath, []byte(status), 0o644); err != nil {
		t.Fatal(err)
	}
	restampFails := "0"
	if !restampWorks {
		restampFails = "1"
	}
	script := fmt.Sprintf(`#!/bin/sh
owner=$(cat %[1]q)
status=$(cat %[2]q)
case "$1" in
show)
  printf '[{"id":"%[3]s","status":"%%s","assignee":"%%s"}]' "$status" "$owner"
  exit 0 ;;
close)
  if [ "$BEADS_ACTOR" != "$owner" ]; then
    echo "Error closing %[3]s: assignee mismatch" >&2
    exit 13
  fi
  printf 'closed' > %[2]q
  printf '[{"id":"%[3]s","status":"closed"}]'
  exit 0 ;;
update)
  ifassignee=""; to=""; prev=""; claim=""
  for arg in "$@"; do
    case "$prev" in
      --if-assignee) ifassignee="$arg" ;;
      --assignee) to="$arg" ;;
    esac
    [ "$arg" = "--claim" ] && claim=1
    prev="$arg"
  done
  if [ -n "$claim" ]; then
    if [ -n "$owner" ] && [ "$owner" != "$BEADS_ACTOR" ]; then
      echo "Error claiming %[3]s: already claimed by $owner" >&2
      exit 1
    fi
    printf '%%s' "$BEADS_ACTOR" > %[1]q
    printf 'in_progress' > %[2]q
    printf '[{"id":"%[3]s","status":"in_progress","assignee":"%%s"}]' "$BEADS_ACTOR"
    exit 0
  fi
  if [ -n "$ifassignee" ]; then
    if [ "%[4]s" = "1" ]; then
      echo "Error updating %[3]s: database is locked" >&2
      exit 1
    fi
    if [ "$ifassignee" != "$owner" ]; then
      echo "Error updating %[3]s: assignee mismatch" >&2
      exit 13
    fi
    printf '%%s' "$to" > %[1]q
  fi
  printf '[]'
  exit 0 ;;
esac
printf '[]'
`, ownerPath, statusPath, beadID, restampFails)
	if err := os.WriteFile(filepath.Join(fakeBin, "bd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GC_CITY", cityDir)
	return cityDir, ownerPath
}

// The upgrade shape of #5716. A bead claimed before the upgrade under the pool
// session_name (claude-<beadID> / the slot label) is still in_progress when the
// SAME session bead respawns. The respawned env now says BEADS_ACTOR=<beadID>.
// Adoption must move the stored assignee to <beadID> (with a CAS naming the old
// spelling) before handing the bead over, or every later close is rejected and
// the worker loops.
func TestCmdHookClaimRestampsLegacySpellingOnAdoption(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	const (
		beadID    = "ga-held1"
		sessionID = "gcg-session-557fc1017792caa9a01355325b212416"
	)
	legacy := "claude-" + sessionID
	cityDir, ownerPath := legacyHeldBeadHookCity(t, beadID, legacy)

	// The respawned unaliased pool worker's runtime env after #6324.
	t.Setenv("GC_TEMPLATE", "builder")
	t.Setenv("GC_ALIAS", "")
	t.Setenv("GC_AGENT", sessionID)
	t.Setenv("BEADS_ACTOR", sessionID)
	t.Setenv("GC_SESSION_NAME", legacy)
	t.Setenv("GC_SESSION_ID", sessionID)

	var stdout, stderr bytes.Buffer
	code := cmdHookWithOptions(nil, hookCommandOptions{Claim: true, JSON: true}, &stdout, &stderr)
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON (code %d): %v\nraw: %s\nstderr: %s", code, err, stdout.String(), stderr.String())
	}
	if result.Action != "work" || result.BeadID != beadID || result.Reason != "existing_assignment" {
		t.Fatalf("result = %+v (code %d), want adoption of %q; stderr: %s", result, code, beadID, stderr.String())
	}
	if result.Assignee != sessionID {
		t.Fatalf("adopted assignee = %q, want the session bead id %q", result.Assignee, sessionID)
	}
	owner, err := os.ReadFile(ownerPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(owner)); got != sessionID {
		t.Fatalf("stored assignee after adoption = %q, want %q (legacy spelling %q must be re-stamped)", got, sessionID, legacy)
	}

	// And the worker's own close, actored by its runtime BEADS_ACTOR, now lands.
	if err := hookClaimBdStoreContext(context.Background(), cityDir, nil, sessionID).Close(beadID); err != nil {
		t.Fatalf("bd close as the respawned worker: %v", err)
	}
}

// The refusal shape of the same upgrade: the legacy spelling is canonical (the
// readback succeeds), but the work store fails the re-stamp. bd would still
// fence this worker's close on the legacy spelling, so adopting the bead would
// hand over the #5716 loop. It must not be adopted, the stored spelling must be
// left alone, and stderr must name the manual recovery.
func TestCmdHookClaimRefusesAdoptionWhenWorkStoreRestampFails(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	const (
		beadID    = "ga-held1"
		sessionID = "gcg-session-557fc1017792caa9a01355325b212416"
	)
	legacy := "claude-" + sessionID
	_, ownerPath := legacyHeldBeadHookCityWithRestamp(t, beadID, legacy, false)

	t.Setenv("GC_TEMPLATE", "builder")
	t.Setenv("GC_ALIAS", "")
	t.Setenv("GC_AGENT", sessionID)
	t.Setenv("BEADS_ACTOR", sessionID)
	t.Setenv("GC_SESSION_NAME", legacy)
	t.Setenv("GC_SESSION_ID", sessionID)

	var stdout, stderr bytes.Buffer
	code := cmdHookWithOptions(nil, hookCommandOptions{Claim: true, JSON: true}, &stdout, &stderr)
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON (code %d): %v\nraw: %s\nstderr: %s", code, err, stdout.String(), stderr.String())
	}
	if result.Action == "work" && result.BeadID == beadID {
		t.Fatalf("result = %+v (code %d), want %q NOT adopted after a failed work-store re-stamp; stderr: %s", result, code, beadID, stderr.String())
	}
	owner, err := os.ReadFile(ownerPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(owner)); got != legacy {
		t.Fatalf("stored assignee after refused adoption = %q, want the legacy spelling %q left in place", got, legacy)
	}
	if !strings.Contains(stderr.String(), "not adopting "+beadID) {
		t.Fatalf("stderr does not report the refusal; stderr: %s", stderr.String())
	}
	recovery := fmt.Sprintf("bd update %s --if-assignee %q --if-status in_progress --assignee %q", beadID, legacy, sessionID)
	if !strings.Contains(stderr.String(), recovery) {
		t.Fatalf("stderr does not name the manual recovery %q; stderr: %s", recovery, stderr.String())
	}
}

// ga-uk5jj: the ready-assignment tier claims an OPEN bead assigned to a legacy
// spelling of this session (e.g. pinned to the pool session_name before the
// upgrade) as that spelling, because bd's idempotent --claim requires the
// actor to match. Without a re-stamp the bead is handed out in_progress under
// the legacy spelling and the worker's close, actored as BEADS_ACTOR (the
// session bead id), is rejected. The claim must move it to the claim identity.
func TestCmdHookClaimRestampsLegacySpellingOnReadyAssignment(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	const (
		beadID    = "ga-open1"
		sessionID = "gcg-session-557fc1017792caa9a01355325b212416"
	)
	legacy := "claude-" + sessionID
	cityDir, ownerPath := legacyAssignedBeadHookCity(t, beadID, legacy, "open", true)

	t.Setenv("GC_TEMPLATE", "builder")
	t.Setenv("GC_ALIAS", "")
	t.Setenv("GC_AGENT", sessionID)
	t.Setenv("BEADS_ACTOR", sessionID)
	t.Setenv("GC_SESSION_NAME", legacy)
	t.Setenv("GC_SESSION_ID", sessionID)

	var stdout, stderr bytes.Buffer
	code := cmdHookWithOptions(nil, hookCommandOptions{Claim: true, JSON: true}, &stdout, &stderr)
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON (code %d): %v\nraw: %s\nstderr: %s", code, err, stdout.String(), stderr.String())
	}
	if result.Action != "work" || result.BeadID != beadID || result.Reason != "ready_assignment" {
		t.Fatalf("result = %+v (code %d), want ready_assignment claim of %q; stderr: %s", result, code, beadID, stderr.String())
	}
	if result.Assignee != sessionID {
		t.Fatalf("claimed assignee = %q, want the session bead id %q", result.Assignee, sessionID)
	}
	owner, err := os.ReadFile(ownerPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(owner)); got != sessionID {
		t.Fatalf("stored assignee after claim = %q, want %q (legacy spelling %q must be re-stamped)", got, sessionID, legacy)
	}
	if err := hookClaimBdStoreContext(context.Background(), cityDir, nil, sessionID).Close(beadID); err != nil {
		t.Fatalf("bd close as the claiming worker: %v", err)
	}
}

// A failed re-stamp after a ready-assignment claim still hands the bead out —
// this invocation minted the claim, so refusing would strand it — but names the
// manual recovery.
func TestCmdHookClaimReadyAssignmentFailedRestampWarns(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	const (
		beadID    = "ga-open1"
		sessionID = "gcg-session-557fc1017792caa9a01355325b212416"
	)
	legacy := "claude-" + sessionID
	_, ownerPath := legacyAssignedBeadHookCity(t, beadID, legacy, "open", false)

	t.Setenv("GC_TEMPLATE", "builder")
	t.Setenv("GC_ALIAS", "")
	t.Setenv("GC_AGENT", sessionID)
	t.Setenv("BEADS_ACTOR", sessionID)
	t.Setenv("GC_SESSION_NAME", legacy)
	t.Setenv("GC_SESSION_ID", sessionID)

	var stdout, stderr bytes.Buffer
	code := cmdHookWithOptions(nil, hookCommandOptions{Claim: true, JSON: true}, &stdout, &stderr)
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON (code %d): %v\nraw: %s\nstderr: %s", code, err, stdout.String(), stderr.String())
	}
	if result.Action != "work" || result.BeadID != beadID {
		t.Fatalf("result = %+v (code %d), want %q handed out despite the failed re-stamp; stderr: %s", result, code, beadID, stderr.String())
	}
	owner, err := os.ReadFile(ownerPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(owner)); got != legacy {
		t.Fatalf("stored assignee = %q, want the legacy spelling %q left in place", got, legacy)
	}
	recovery := fmt.Sprintf("bd update %s --if-assignee %q --if-status in_progress --assignee %q", beadID, legacy, sessionID)
	if !strings.Contains(stderr.String(), recovery) {
		t.Fatalf("stderr does not name the manual recovery %q; stderr: %s", recovery, stderr.String())
	}
}

// restampHookAdoption's decision table, driven through the ops seam.
func TestRestampHookAdoption(t *testing.T) {
	const (
		sessionID = "gcg-session-1"
		legacy    = "claude-gcg-session-1"
	)
	bead := beads.Bead{ID: "ga-1", Status: "in_progress", Assignee: legacy}
	for _, tc := range []struct {
		name            string
		actor           string
		canonical       string
		verdict         hookAdoptionVerdict
		moved           bool
		err             error
		wantCalls       int
		wantAdopt       bool
		wantAssignee    string
		wantRecovery    bool
		wantStderrHas   string
		wantStderrLacks string
	}{
		{name: "legacy spelling is re-stamped", actor: sessionID, canonical: legacy, moved: true, wantCalls: 1, wantAdopt: true, wantAssignee: sessionID},
		{name: "lost CAS is not adopted", actor: sessionID, canonical: legacy, moved: false, wantCalls: 1, wantAdopt: false},
		// A work-store bead whose re-stamp failed is NOT adopted: bd fences its
		// close on the spelling that could not be moved, so adopting it hands
		// the worker the #5716 loop instead of a recoverable refusal.
		{name: "failed CAS on a work-store bead is not adopted", actor: sessionID, canonical: legacy, err: errors.New("boom"), wantCalls: 1, wantAdopt: false, wantRecovery: true},
		{name: "unsupported CAS on a work-store bead is not adopted", actor: sessionID, canonical: legacy, err: beads.ErrConditionalTransferUnsupported, wantCalls: 1, wantAdopt: false, wantRecovery: true},
		// The same unsupported error from the class route means the opposite:
		// nothing fences a graph-resident close, so the bead is adopted and no
		// recovery command is prescribed (none exists for a gcg- id).
		{name: "graph-resident route adopts as-is", actor: sessionID, canonical: legacy, err: errRestampGraphResident, wantCalls: 1, wantAdopt: true, wantAssignee: legacy, wantStderrHas: "graph-resident", wantStderrLacks: "--if-assignee"},
		{name: "already the claim identity", actor: sessionID, canonical: sessionID, wantCalls: 0, wantAdopt: true, wantAssignee: legacy},
		{name: "runtime actor differs from the selected claim identity", actor: legacy, canonical: legacy, wantCalls: 0, wantAdopt: true, wantAssignee: legacy},
		{name: "no actor in env", actor: "", canonical: legacy, wantCalls: 0, wantAdopt: true, wantAssignee: legacy},
		{name: "unverified readback uses the query row", actor: sessionID, canonical: "", verdict: hookAdoptionUnverified, moved: true, wantCalls: 1, wantAdopt: true, wantAssignee: sessionID},
		// An unreadable readback makes `current` the work query's own row, so a
		// failed re-stamp proves nothing and stays fail-open, loudly.
		{name: "failed CAS on an unverified readback adopts as-is", actor: sessionID, canonical: "", verdict: hookAdoptionUnverified, err: errors.New("boom"), wantCalls: 1, wantAdopt: true, wantAssignee: legacy, wantRecovery: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			ops := hookClaimOps{RestampAdopted: func(_ context.Context, _ string, _ []string, beadID, from, to string) (bool, error) {
				calls++
				if beadID != bead.ID || from != legacy || to != sessionID {
					t.Fatalf("RestampAdopted(%q, %q, %q), want (%q, %q, %q)", beadID, from, to, bead.ID, legacy, sessionID)
				}
				return tc.moved, tc.err
			}}
			opts := hookClaimOptions{Assignee: sessionID, RuntimeActor: tc.actor}
			var stderr bytes.Buffer
			got, adopt := restampHookAdoption(bead, tc.canonical, tc.verdict, opts, ops, "/city", &stderr)
			if calls != tc.wantCalls {
				t.Fatalf("RestampAdopted calls = %d, want %d", calls, tc.wantCalls)
			}
			if adopt != tc.wantAdopt {
				t.Fatalf("adopt = %v, want %v; stderr: %s", adopt, tc.wantAdopt, stderr.String())
			}
			if adopt && got.Assignee != tc.wantAssignee {
				t.Fatalf("assignee = %q, want %q", got.Assignee, tc.wantAssignee)
			}
			if tc.wantRecovery {
				want := fmt.Sprintf("bd update %s --if-assignee %q --if-status in_progress --assignee %q", bead.ID, legacy, sessionID)
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("warning does not name the manual recovery %q; stderr: %s", want, stderr.String())
				}
			}
			if tc.wantStderrHas != "" && !strings.Contains(stderr.String(), tc.wantStderrHas) {
				t.Fatalf("stderr does not mention %q; stderr: %s", tc.wantStderrHas, stderr.String())
			}
			if tc.wantStderrLacks != "" && strings.Contains(stderr.String(), tc.wantStderrLacks) {
				t.Fatalf("stderr prescribes %q for a bead that needs no recovery; stderr: %s", tc.wantStderrLacks, stderr.String())
			}
		})
	}
}

// TestRestampHookAdoptionManualOriginMovesBeadIDClaimToSessionName composes
// the claim writer with adoption so an older bead-ID claim moves to the
// unaliased manual session's actor before the worker tries to close it.
func TestRestampHookAdoptionManualOriginMovesBeadIDClaimToSessionName(t *testing.T) {
	const (
		sessionID   = "gcg-session-manual-worker"
		sessionName = "s-gcg-manual-worker"
	)
	bead := beads.Bead{ID: "ga-held-manual", Status: "in_progress", Assignee: sessionID}
	opts := hookClaimOptions{
		Assignee:     hookClaimAssigneeIdentity("", sessionID, sessionName, "rig/worker", sessionName, "manual"),
		RuntimeActor: sessionName,
	}
	calls := 0
	ops := hookClaimOps{RestampAdopted: func(_ context.Context, _ string, _ []string, beadID, from, to string) (bool, error) {
		calls++
		if beadID != bead.ID || from != sessionID || to != sessionName {
			t.Fatalf("RestampAdopted(%q, %q, %q), want (%q, %q, %q)", beadID, from, to, bead.ID, sessionID, sessionName)
		}
		return true, nil
	}}
	var stderr bytes.Buffer
	got, adopt := restampHookAdoption(bead, sessionID, hookAdoptionOwned, opts, ops, "/city", &stderr)
	if calls != 1 {
		t.Fatalf("RestampAdopted calls = %d, want 1 to move the manual session's bead-ID claim to its session name", calls)
	}
	if !adopt {
		t.Fatalf("manual session's transferred claim was not adopted; stderr: %s", stderr.String())
	}
	if got.Assignee != sessionName {
		t.Fatalf("adopted assignee = %q, want the manual runtime actor %q", got.Assignee, sessionName)
	}
	if stderr.Len() != 0 {
		t.Fatalf("successful manual claim transfer produced stderr: %s", stderr.String())
	}
}

// TestRestampHookAdoptionNonManualOriginsKeepBeadIDClaim composes the same
// writer and adoption for non-manual origins: a claim already held under the
// session bead ID is adopted without attempting a conditional transfer.
func TestRestampHookAdoptionNonManualOriginsKeepBeadIDClaim(t *testing.T) {
	const (
		sessionID   = "gcg-session-worker"
		sessionName = "s-gcg-worker"
	)
	for _, origin := range []string{"pool", "ephemeral", "named", "unknown", ""} {
		name := origin
		if name == "" {
			name = "unset"
		}
		t.Run(name, func(t *testing.T) {
			bead := beads.Bead{ID: "ga-held-nonmanual", Status: "in_progress", Assignee: sessionID}
			opts := hookClaimOptions{
				Assignee:     hookClaimAssigneeIdentity("", sessionID, sessionName, "rig/worker", sessionName, origin),
				RuntimeActor: sessionID,
			}
			if opts.Assignee != sessionID {
				t.Fatalf("non-manual claim identity = %q, want session bead ID %q", opts.Assignee, sessionID)
			}
			ops := hookClaimOps{RestampAdopted: func(_ context.Context, _ string, _ []string, beadID, from, to string) (bool, error) {
				t.Fatalf("unexpected RestampAdopted(%q, %q, %q): the non-manual session already holds its bead-ID claim", beadID, from, to)
				return false, nil
			}}
			var stderr bytes.Buffer
			got, adopt := restampHookAdoption(bead, sessionID, hookAdoptionOwned, opts, ops, "/city", &stderr)
			if !adopt {
				t.Fatalf("non-manual session's existing claim was not adopted; stderr: %s", stderr.String())
			}
			if got.Assignee != sessionID {
				t.Fatalf("adopted assignee = %q, want session bead ID %q", got.Assignee, sessionID)
			}
			if stderr.Len() != 0 {
				t.Fatalf("adopting the existing bead-ID claim produced stderr: %s", stderr.String())
			}
		})
	}
}

// A ready-tier claim of a bead held under a legacy spelling whose re-stamp CAS
// is LOST (the bead changed hands between our claim and the re-stamp) is not
// handed out: the claim moves on to the next candidate.
func TestDoHookClaimReadyAssignmentLostRestampMovesToNextCandidate(t *testing.T) {
	const sessionID = "gc-sess1"
	legacy := "claude-" + sessionID
	runner := func(string, string) (string, error) {
		return `[
			{"id":"hw-legacy","status":"open","assignee":"` + legacy + `","metadata":{"gc.routed_to":"worker"}},
			{"id":"hw-fresh","status":"open","metadata":{"gc.routed_to":"worker"}}
		]`, nil
	}
	var attempts, restamps []string
	ops := hookClaimOps{
		Runner: runner,
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			attempts = append(attempts, beadID)
			return beads.Bead{ID: beadID, Status: "in_progress", Assignee: assignee, Metadata: map[string]string{"gc.routed_to": "worker"}}, true, nil
		},
		RestampAdopted: func(_ context.Context, _ string, _ []string, beadID, from, to string) (bool, error) {
			restamps = append(restamps, beadID+":"+from+">"+to)
			return false, nil // lost CAS
		},
		ListContinuation: func(context.Context, string, []string, string, string) ([]beads.Bead, error) {
			return nil, nil
		},
	}
	opts := hookClaimOptions{
		Assignee:           sessionID,
		SessionID:          sessionID,
		RuntimeActor:       sessionID,
		IdentityCandidates: []string{sessionID, legacy},
		RouteTargets:       []string{"worker"},
		JSON:               true,
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("bd ready --json", "/tmp/work", opts, ops, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doHookClaim = %d, want 0; stderr=%s", code, stderr.String())
	}
	if got, want := strings.Join(restamps, ","), "hw-legacy:"+legacy+">"+sessionID; got != want {
		t.Fatalf("restamps = %q, want %q", got, want)
	}
	if got := strings.Join(attempts, ","); got != "hw-legacy,hw-fresh" {
		t.Fatalf("claim attempts = %q, want hw-legacy then hw-fresh", got)
	}
	var result hookClaimJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("stdout is not JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.Action != "work" || result.BeadID != "hw-fresh" || result.Assignee != sessionID {
		t.Fatalf("result = %+v, want the next candidate hw-fresh claimed as %q; stderr=%s", result, sessionID, stderr.String())
	}
}

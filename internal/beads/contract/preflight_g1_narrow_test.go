package contract

import (
	"errors"
	"fmt"
	"os/exec"
	"testing"
)

// Final review B of the v1.5.2 bridge narrowed the G1 exception (owner
// decision: bd version unrunnable AND bd context unreachable -> native) so
// that "unrunnable" means the bd executable was NOT FOUND, and so that the
// promotion it allows rests on proofs gc made over SQL itself.

func g1UnreachableContext(string) (PreflightBDContext, error) {
	return PreflightBDContext{}, errors.New("bd context unavailable")
}

func TestG1PromotesOnlyWhenBDIsNotFound(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		promote bool
	}{
		{name: "exec not found", err: &exec.Error{Name: "bd", Err: exec.ErrNotFound}, promote: true},
		{name: "wrapped exec not found", err: fmt.Errorf("run bd version: %w", &exec.Error{Name: "bd", Err: exec.ErrNotFound}), promote: true},
		{name: "gc resolver: not on PATH", err: fmt.Errorf("bd not found in PATH: %w", ErrBDNotFound), promote: true},
		{name: "timeout", err: errors.New("context deadline exceeded")},
		{name: "killed", err: errors.New("signal: killed")},
		{name: "env projection", err: errors.New("project bd env: managed dolt port not published")},
		{name: "plain text saying missing", err: errors.New("bd missing")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checker := schemaGateChecker("", cursorsAt(66, 26))
			checker.BDContext = g1UnreachableContext
			checker.BDVersion = func() (string, error) { return "", tc.err }
			result, err := checker.Check("/city")
			if err != nil {
				t.Fatal(err)
			}
			assertCheckState(t, result, PreflightCheckBDSeries, PreflightCheckWarn)
			if result.NativeStoreEligible != tc.promote {
				t.Fatalf("eligible = %v (verdict %s), want %v", result.NativeStoreEligible, result.Verdict, tc.promote)
			}
		})
	}
}

// On an external endpoint neither identity nor schema was read over SQL (both
// are deferred to native open). The G1 exception must not promote on deferred
// proofs: with bd absent and bd context unreachable the scope stays on the bd
// CLI rather than opening natively on CheckForwardDrift alone.
func TestG1DoesNotPromoteOnDeferredExternalProofs(t *testing.T) {
	denied := errors.New("Error 1045: Access denied for user 'root'")
	checker := schemaGateChecker("", func(string) (int, int, bool, error) { return 0, 0, false, denied })
	checker.BDContext = g1UnreachableContext
	checker.BDVersion = func() (string, error) { return "", &exec.Error{Name: "bd", Err: exec.ErrNotFound} }
	checker.DatabaseProjectID = func(string) (string, bool, error) { return "", false, denied }
	checker.DeferIdentityToNativeOpen = func(string) bool { return true }
	result, err := checker.Check("/city")
	if err != nil {
		t.Fatal(err)
	}
	assertCheckState(t, result, PreflightCheckIdentityMatch, PreflightCheckPass)
	assertCheckState(t, result, PreflightCheckSchemaCompat, PreflightCheckPass)
	if result.NativeStoreEligible {
		t.Fatalf("G1 promoted an external endpoint on deferred identity/schema proofs (verdict %s)", result.Verdict)
	}

	// Deferred identity alone (cursors readable) is still not a SQL proof.
	checker.DatabaseSchemaCursors = cursorsAt(66, 26)
	result, err = checker.Check("/city")
	if err != nil {
		t.Fatal(err)
	}
	if result.NativeStoreEligible {
		t.Fatalf("G1 promoted on a deferred identity PASS (verdict %s)", result.Verdict)
	}
}

// Outside G1 (bd runs and is the linked series) v1.5.1's promotion keeps its
// behaviour, deferred external identity included.
func TestUnreachableContextPromotionUnchangedWhenBDRuns(t *testing.T) {
	checker := schemaGateChecker("bd version 1.3.4 (Homebrew)", cursorsAt(66, 26))
	checker.BDContext = g1UnreachableContext
	result, err := checker.Check("/city")
	if err != nil {
		t.Fatal(err)
	}
	if result.Verdict != PreflightVerdictEligible {
		t.Fatalf("bd 1.3 + unreachable context: %s, want ELIGIBLE", result.Verdict)
	}
	denied := errors.New("Error 1045")
	checker.DatabaseProjectID = func(string) (string, bool, error) { return "", false, denied }
	checker.DatabaseSchemaCursors = func(string) (int, int, bool, error) { return 0, 0, false, denied }
	checker.DeferIdentityToNativeOpen = func(string) bool { return true }
	result, err = checker.Check("/city")
	if err != nil {
		t.Fatal(err)
	}
	if result.Verdict != PreflightVerdictEligible {
		t.Fatalf("external endpoint, bd 1.3 runs, unreachable context: %s, want ELIGIBLE (v1.5.1 behaviour)", result.Verdict)
	}
}

// Adopted from final review B: the G1 exception never promotes past an
// unreadable local cursor, a store ahead of the library, or a bd that ran.
func TestG1NeverPromotesPastUnreadableCursorsOrMigratedStoreOrARunningBD(t *testing.T) {
	notFound := func() (string, error) { return "", &exec.Error{Name: "bd", Err: exec.ErrNotFound} }
	checker := schemaGateChecker("", func(string) (int, int, bool, error) { return 0, 0, false, errors.New("i/o timeout") })
	checker.BDContext = g1UnreachableContext
	checker.BDVersion = notFound
	if result, _ := checker.Check("/city"); result.NativeStoreEligible {
		t.Fatalf("promoted past an unreadable local cursor: %s", result.Verdict)
	}
	for _, c := range []struct{ main, ignored int }{{74, 31}, {66, 31}, {74, 26}} {
		checker := schemaGateChecker("", cursorsAt(c.main, c.ignored))
		checker.BDContext = g1UnreachableContext
		checker.BDVersion = notFound
		if result, _ := checker.Check("/city"); result.Verdict != PreflightVerdictBlocked {
			t.Fatalf("%d/%d: verdict %s, want BLOCKED", c.main, c.ignored, result.Verdict)
		}
	}
	for _, line := range []string{"", "bd version dev", "bd version 1.4"} {
		checker := schemaGateChecker(line, cursorsAt(66, 26))
		checker.BDContext = g1UnreachableContext
		if result, _ := checker.Check("/city"); result.NativeStoreEligible {
			t.Fatalf("%q promoted to native", line)
		}
	}
}

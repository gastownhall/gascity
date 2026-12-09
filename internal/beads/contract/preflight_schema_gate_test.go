package contract

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

// The v1.5.2 bridge links beads v1.3.2 and must work with bd 1.3.x and 1.4.x
// on PATH. bd 1.4 changed the store format (schema v66 -> v74), so a native
// open with the 1.3.2 library is only safe when bd is in the library's own
// release series AND the store is not ahead of the library. These tests pin
// both gates: bd_series and schema_compat.

func schemaGateChecker(bdVersionLine string, cursors func(string) (int, int, bool, error)) PreflightChecker {
	checker := testPreflightChecker(preflightMetadataJSON(`{
		"backend": "dolt",
		"dolt_mode": "server",
		"dolt_database": "gascity",
		"project_id": "gc-local"
	}`), PreflightBDContext{Backend: "dolt", DoltMode: "server", BDVersion: "1.3.2"}, "gc-local")
	checker.BeadsLibraryVersion = "v1.3.2"
	checker.BDVersion = func() (string, error) { return bdVersionLine, nil }
	checker.DatabaseSchemaCursors = cursors
	checker.SchemaCeilingMain = 66
	checker.SchemaCeilingIgnored = 26
	return checker
}

func cursorsAt(main, ignored int) func(string) (int, int, bool, error) {
	return func(string) (int, int, bool, error) { return main, ignored, true, nil }
}

func TestPreflightBDSeriesGate(t *testing.T) {
	tests := []struct {
		name        string
		line        string
		err         error
		want        PreflightCheckState
		wantInSumm  string
		wantVerdict PreflightVerdict
	}{
		{name: "same series release", line: "bd version 1.3.2 (Homebrew)", want: PreflightCheckPass, wantVerdict: PreflightVerdictEligible},
		{name: "same series newer patch", line: "bd version 1.3.4 (Homebrew)", want: PreflightCheckPass, wantVerdict: PreflightVerdictEligible},
		{name: "older series is not this gate's business", line: "bd version 1.2.2 (abc)", want: PreflightCheckPass, wantVerdict: PreflightVerdictEligible},
		{name: "bd 1.4 release candidate", line: "bd version 1.4.0-rc.4 (Build: release/1.4.0@7c0e969e2)", want: PreflightCheckFail, wantInSumm: "bd 1.4.x is a newer release series than this gc's linked beads library v1.3.2", wantVerdict: PreflightVerdictBlocked},
		{name: "bd 1.4 GA", line: "bd version 1.4.0 (Homebrew)", want: PreflightCheckFail, wantInSumm: "gc uses the bd CLI for this scope", wantVerdict: PreflightVerdictBlocked},
		{name: "bd 2.0", line: "bd version 2.0.0", want: PreflightCheckFail, wantInSumm: "bd 2.0.x", wantVerdict: PreflightVerdictBlocked},
		{name: "v-prefixed", line: "bd version v1.4.1", want: PreflightCheckFail, wantVerdict: PreflightVerdictBlocked},
		{name: "unparseable dev build", line: "bd version dev", want: PreflightCheckWarn, wantInSumm: "not recognized", wantVerdict: PreflightVerdictDegraded},
		{name: "unreadable", err: errors.New("exec: bd: not found"), want: PreflightCheckWarn, wantInSumm: "could not be read", wantVerdict: PreflightVerdictDegraded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checker := schemaGateChecker(tt.line, cursorsAt(66, 26))
			if tt.err != nil {
				checker.BDVersion = func() (string, error) { return "", tt.err }
			}
			result, err := checker.Check("/city")
			if err != nil {
				t.Fatalf("Check() error = %v", err)
			}
			assertCheckState(t, result, PreflightCheckBDSeries, tt.want)
			if tt.wantInSumm != "" {
				if got := findPreflightCheck(t, result, PreflightCheckBDSeries).Summary; !strings.Contains(got, tt.wantInSumm) {
					t.Fatalf("bd_series summary = %q, want it to contain %q", got, tt.wantInSumm)
				}
			}
			assertPreflightVerdict(t, result, tt.wantVerdict, tt.wantVerdict == PreflightVerdictEligible)
			if tt.want == PreflightCheckFail && result.FallbackReason != findPreflightCheck(t, result, PreflightCheckBDSeries).Summary {
				t.Fatalf("FallbackReason = %q, want the bd_series summary", result.FallbackReason)
			}
		})
	}
}

// A 66-store with bd 1.4 on PATH is the split-brain case: the library opens it
// cleanly while every bd 1.4 call is refused. The store cursor cannot see it,
// so the series gate alone must block it.
func TestPreflightBDSeriesBlocksBd14OnAnUnmigratedStore(t *testing.T) {
	checker := schemaGateChecker("bd version 1.4.0 (Homebrew)", cursorsAt(66, 26))
	result, err := checker.Check("/city")
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	assertPreflightVerdict(t, result, PreflightVerdictBlocked, false)
	assertCheckState(t, result, PreflightCheckSchemaCompat, PreflightCheckPass)
	assertCheckState(t, result, PreflightCheckBDSeries, PreflightCheckFail)
}

// The pinned library version stands in when build info cannot name the linked
// library (a source build or a local replace), so the gate is not blind there.
func TestPreflightBDSeriesFallsBackToPinnedLibraryVersion(t *testing.T) {
	checker := schemaGateChecker("bd version 1.4.0", cursorsAt(66, 26))
	checker.BeadsLibraryVersion = "(devel)"
	checker.PinnedBeadsLibraryVersion = "v1.3.2"
	result, err := checker.Check("/city")
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	assertCheckState(t, result, PreflightCheckBDSeries, PreflightCheckFail)

	checker.PinnedBeadsLibraryVersion = ""
	result, err = checker.Check("/city")
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	assertCheckState(t, result, PreflightCheckBDSeries, PreflightCheckWarn)
}

func TestPreflightBDSeriesNilReaderWarns(t *testing.T) {
	checker := schemaGateChecker("", cursorsAt(66, 26))
	checker.BDVersion = nil
	result, err := checker.Check("/city")
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	assertCheckState(t, result, PreflightCheckBDSeries, PreflightCheckWarn)
	assertPreflightVerdict(t, result, PreflightVerdictDegraded, false)
}

func TestPreflightSchemaCompatGate(t *testing.T) {
	tests := []struct {
		name       string
		cursors    func(string) (int, int, bool, error)
		deferID    bool
		want       PreflightCheckState
		wantInSumm string
	}{
		{name: "equal", cursors: cursorsAt(66, 26), want: PreflightCheckPass},
		{name: "main ahead", cursors: cursorsAt(74, 31), want: PreflightCheckFail, wantInSumm: "database main-lane schema is v74, ahead of the linked beads library's v66 (schema skew); gc uses the bd CLI"},
		{name: "ignored ahead only", cursors: cursorsAt(66, 31), want: PreflightCheckFail, wantInSumm: "database ignored-lane schema is v31, ahead of the linked beads library's v26"},
		{name: "behind is not gated", cursors: cursorsAt(60, 20), want: PreflightCheckPass},
		{name: "fresh database", cursors: cursorsAt(0, 0), want: PreflightCheckPass},
		{name: "unreadable", cursors: func(string) (int, int, bool, error) { return 0, 0, false, errors.New("dial: refused") }, want: PreflightCheckWarn, wantInSumm: "could not be confirmed"},
		{name: "not readable without error", cursors: func(string) (int, int, bool, error) { return 0, 0, false, nil }, want: PreflightCheckWarn, wantInSumm: "could not be confirmed"},
		{name: "external endpoint deferred", cursors: func(string) (int, int, bool, error) { return 0, 0, false, errors.New("access denied") }, deferID: true, want: PreflightCheckPass, wantInSumm: "deferred to native-open verification"},
		{name: "nil reader", cursors: nil, want: PreflightCheckWarn, wantInSumm: "not configured"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checker := schemaGateChecker("bd version 1.3.4", tt.cursors)
			if tt.deferID {
				checker.DeferIdentityToNativeOpen = func(string) bool { return true }
			}
			result, err := checker.Check("/city")
			if err != nil {
				t.Fatalf("Check() error = %v", err)
			}
			assertCheckState(t, result, PreflightCheckSchemaCompat, tt.want)
			if tt.wantInSumm != "" {
				if got := findPreflightCheck(t, result, PreflightCheckSchemaCompat).Summary; !strings.Contains(got, tt.wantInSumm) {
					t.Fatalf("schema_compat summary = %q, want it to contain %q", got, tt.wantInSumm)
				}
			}
			switch tt.want {
			case PreflightCheckFail:
				assertPreflightVerdict(t, result, PreflightVerdictBlocked, false)
			case PreflightCheckWarn:
				assertPreflightVerdict(t, result, PreflightVerdictDegraded, false)
			default:
				assertPreflightVerdict(t, result, PreflightVerdictEligible, true)
			}
		})
	}
}

// A zero ceiling leaves that lane ungated, so a caller that cannot supply a
// ceiling still gets a correct check of the lane it can.
func TestPreflightSchemaCompatZeroCeilingSkipsLane(t *testing.T) {
	checker := schemaGateChecker("bd version 1.3.4", cursorsAt(66, 31))
	checker.SchemaCeilingIgnored = 0
	result, err := checker.Check("/city")
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	assertCheckState(t, result, PreflightCheckSchemaCompat, PreflightCheckPass)
}

// The unreachable-bd-context promotion must never turn a schema gate FAIL (or
// WARN) into an ELIGIBLE verdict: neither gate depends on bd context.
func TestPreflightUnreachableBDContextPromotionNeverOverridesSchemaGates(t *testing.T) {
	for _, tc := range []struct {
		name    string
		line    string
		cursors func(string) (int, int, bool, error)
		want    PreflightVerdict
	}{
		{name: "bd_series FAIL", line: "bd version 1.4.0", cursors: cursorsAt(66, 26), want: PreflightVerdictBlocked},
		{name: "schema_compat FAIL", line: "bd version 1.3.4", cursors: cursorsAt(74, 31), want: PreflightVerdictBlocked},
		{name: "bd_series WARN", line: "bd version dev", cursors: cursorsAt(66, 26), want: PreflightVerdictDegraded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checker := schemaGateChecker(tc.line, tc.cursors)
			checker.BDContext = func(string) (PreflightBDContext, error) {
				return PreflightBDContext{}, errors.New("bd context unavailable: not a git repository")
			}
			result, err := checker.Check("/city")
			if err != nil {
				t.Fatalf("Check() error = %v", err)
			}
			assertPreflightVerdict(t, result, tc.want, false)
			if result.NativeEligibleViaIdentityFallback {
				t.Fatal("NativeEligibleViaIdentityFallback = true, want false")
			}
		})
	}
}

func TestClassifyBDSeries(t *testing.T) {
	tests := []struct {
		bd, lib   string
		known     bool
		newer     bool
		bdSeries  string
		libSeries string
	}{
		{bd: "bd version 1.3.4 (Homebrew)", lib: "v1.3.2", known: true, newer: false, bdSeries: "1.3", libSeries: "1.3"},
		{bd: "1.4.0-rc.4 (Build: release/1.4.0@7c0e969e2)", lib: "v1.3.2", known: true, newer: true, bdSeries: "1.4", libSeries: "1.3"},
		{bd: "bd version 1.4.0", lib: "1.3.3-0.20261001000000-abcdefabcdef", known: true, newer: true, bdSeries: "1.4", libSeries: "1.3"},
		{bd: "bd version 1.2.2 (x)", lib: "v1.3.2", known: true, newer: false, bdSeries: "1.2", libSeries: "1.3"},
		{bd: "bd version 2.0.0", lib: "v1.3.2", known: true, newer: true, bdSeries: "2.0", libSeries: "1.3"},
		{bd: "bd version dev", lib: "v1.3.2", known: false},
		{bd: "", lib: "v1.3.2", known: false},
		{bd: "bd version 1.4.0", lib: "(devel)", known: false},
	}
	for _, tt := range tests {
		got := ClassifyBDSeries(tt.bd, tt.lib)
		if got.Known != tt.known || got.Newer != tt.newer {
			t.Errorf("ClassifyBDSeries(%q, %q) = %+v, want known=%v newer=%v", tt.bd, tt.lib, got, tt.known, tt.newer)
			continue
		}
		if tt.known && (got.BDSeries != tt.bdSeries || got.LibrarySeries != tt.libSeries) {
			t.Errorf("ClassifyBDSeries(%q, %q) series = (%q, %q), want (%q, %q)", tt.bd, tt.lib, got.BDSeries, got.LibrarySeries, tt.bdSeries, tt.libSeries)
		}
	}
}

// bdNotInstalled is the error gc's bd runner returns when no bd executable is
// on PATH.
func bdNotInstalled() error { return &exec.Error{Name: "bd", Err: exec.ErrNotFound} }

// assertBDVersionError checks that a bd_series WARN names the `bd version`
// error behind it.
func assertBDVersionError(t *testing.T, result PreflightResult, wantSummary, wantErr string) {
	t.Helper()
	check := findPreflightCheck(t, result, PreflightCheckBDSeries)
	if check.Summary != wantSummary {
		t.Fatalf("bd_series summary = %q, want %q", check.Summary, wantSummary)
	}
	for _, field := range check.Details.AdditionalDiagnostics {
		if field.Key == bdVersionErrorDiagnostic && strings.Contains(field.Value, wantErr) {
			return
		}
	}
	t.Fatalf("bd_series details %+v do not carry the bd version error %q", check.Details.AdditionalDiagnostics, wantErr)
}

// When no bd is installed (bd context and bd version both fail to find the
// executable) and identity was verified over SQL, the scope keeps v1.5.1's
// promotion to ELIGIBLE: no bd answers this scope for the library to
// split-brain against, and schema_compat still refuses a store ahead of the
// library.
func TestPreflightPromotionAcceptsOnlyAnAbsentBd(t *testing.T) {
	unreachable := func(string) (PreflightBDContext, error) { return PreflightBDContext{}, bdNotInstalled() }
	checker := schemaGateChecker("", cursorsAt(66, 26))
	checker.BDContext = unreachable
	checker.BDVersion = func() (string, error) { return "", bdNotInstalled() }
	result, err := checker.Check("/city")
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	assertPreflightVerdict(t, result, PreflightVerdictEligible, true)
	assertCheckState(t, result, PreflightCheckBDSeries, PreflightCheckWarn)
	assertBDVersionError(t, result, bdSeriesAbsentSummary, exec.ErrNotFound.Error())
	if !result.NativeEligibleViaIdentityFallback {
		t.Fatal("NativeEligibleViaIdentityFallback = false, want true")
	}
	// The exported check reports the same outcome.
	if got := checker.CheckBDSeries(); got.State != PreflightCheckWarn || got.Summary != bdSeriesAbsentSummary {
		t.Fatalf("CheckBDSeries() = %+v, want the absent-bd WARN", got)
	}

	// ...but never past a store that is ahead of the library.
	checker.DatabaseSchemaCursors = cursorsAt(74, 31)
	result, err = checker.Check("/city")
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	assertPreflightVerdict(t, result, PreflightVerdictBlocked, false)

	// ...nor when bd context is readable (bd runs; only its version read
	// failed)...
	checker = schemaGateChecker("", cursorsAt(66, 26))
	checker.BDVersion = func() (string, error) { return "", errors.New("timeout") }
	result, err = checker.Check("/city")
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	assertPreflightVerdict(t, result, PreflightVerdictDegraded, false)

	// ...nor without the identity proof.
	checker = schemaGateChecker("", cursorsAt(66, 26))
	checker.BDContext = unreachable
	checker.BDVersion = func() (string, error) { return "", bdNotInstalled() }
	checker.DatabaseProjectID = func(string) (string, bool, error) { return "", false, nil }
	result, err = checker.Check("/city")
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	assertPreflightVerdict(t, result, PreflightVerdictDegraded, false)
}

// A bd version that failed any other way than a missing executable leaves a
// bd that may still be serving the scope (agent sessions run bd from PATH even
// when gc's own runner cannot): the scope stays DEGRADED even though bd context
// failed the same way and identity was verified, and the check names the
// error.
func TestPreflightPromotionRefusesAnUnreadableBd(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"timeout", errors.New(`bd version: timed out after 2m0s`)},
		{"non-zero exit", errors.New("exit status 1: Error: unknown flag")},
		{"pinned bd is gone", &os.PathError{Op: "fork/exec", Path: "/opt/bd/1.3.4/bd", Err: syscall.ENOENT}},
		{"environment not built", errors.New("resolving the city's hosted beads credentials: credential command failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checker := schemaGateChecker("", cursorsAt(66, 26))
			checker.BDContext = func(string) (PreflightBDContext, error) { return PreflightBDContext{}, tc.err }
			checker.BDVersion = func() (string, error) { return "", tc.err }
			result, err := checker.Check("/city")
			if err != nil {
				t.Fatalf("Check() error = %v", err)
			}
			assertPreflightVerdict(t, result, PreflightVerdictDegraded, false)
			if result.NativeEligibleViaIdentityFallback {
				t.Fatal("NativeEligibleViaIdentityFallback = true for a bd that may still be serving the scope")
			}
			assertBDVersionError(t, result, bdSeriesUnreadableSummary, tc.err.Error())
		})
	}
}

// IsBDAbsentError is the one classifier both native schema gates (this
// package's bd_series check and the beads-workspace binding) use for "no bd
// answers this scope": only a missing executable counts, however it is
// wrapped, and only as a typed error (exec.ErrNotFound, or ErrBDNotFound from
// gc's own bd resolver), never as message text.
func TestIsBDAbsentErrorMatchesOnlyAMissingExecutable(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"no bd executable", bdNotInstalled(), true},
		{"wrapped", fmt.Errorf("running bd version: %w", bdNotInstalled()), true},
		{"gc's resolver found no bd", fmt.Errorf("%w: %w", ErrBDNotFound, errors.New("bd not found in PATH")), true},
		{"no error", nil, false},
		{"pinned bd is gone", &os.PathError{Op: "fork/exec", Path: "/opt/bd/1.3.4/bd", Err: syscall.ENOENT}, false},
		{"timeout", fmt.Errorf("bd version: %w", context.DeadlineExceeded), false},
		{"non-zero exit", errors.New("exit status 126"), false},
		{"the text alone", errors.New(`exec: "bd": executable file not found in $PATH`), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsBDAbsentError(tc.err); got != tc.want {
				t.Fatalf("IsBDAbsentError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// CheckSchemaCompat is the exported single-check entry a live native handle's
// owner (WI-5 stand-down) uses; it must give exactly the verdict the full
// preflight records for schema_compat.
func TestCheckSchemaCompatMatchesPreflight(t *testing.T) {
	for _, tc := range []struct {
		name          string
		main, ignored int
		want          PreflightCheckState
	}{
		{name: "equal", main: 66, ignored: 26, want: PreflightCheckPass},
		{name: "main ahead", main: 74, ignored: 26, want: PreflightCheckFail},
		{name: "ignored ahead", main: 66, ignored: 31, want: PreflightCheckFail},
		{name: "behind", main: 60, ignored: 20, want: PreflightCheckPass},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checker := schemaGateChecker("", cursorsAt(tc.main, tc.ignored))
			single := checker.CheckSchemaCompat("/city")
			if single.ID != PreflightCheckSchemaCompat || single.State != tc.want {
				t.Fatalf("CheckSchemaCompat = %s/%s, want schema_compat/%s", single.ID, single.State, tc.want)
			}
			full, err := checker.Check("/city")
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			assertCheckState(t, full, PreflightCheckSchemaCompat, single.State)
		})
	}
}

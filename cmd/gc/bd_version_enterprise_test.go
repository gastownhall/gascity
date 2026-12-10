package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The text line every bd-enterprise build at schema 74/31 prints: its OSS
// base is frozen on 1.3.4 (formatVersionLine in bd-enterprise
// cmd/bd/product_version_enterprise.go).
func bdEnterpriseTextLine(product string) string {
	return fmt.Sprintf("bd version 1.3.4 (Enterprise %s, Observer 0.4.0; release: enterprise-v%s@05ebdd78f1a2)", product, product)
}

// bdEnterpriseJSON is `bd version --json` of a bd-enterprise build: the
// version map plus addProductVersionFields' product block, indented as bd's
// outputJSON writes it.
func bdEnterpriseJSON(schema, product string) string {
	return fmt.Sprintf(`{
  "branch": "enterprise-v%[2]s",
  "build": "release",
  "commit": "05ebdd78f1a2c3d4e5f60718293a4b5c6d7e8f90",
  "product": {
    "schema": %[1]q,
    "name": "bd-enterprise",
    "version": %[2]q,
    "components": {
      "bd": "1.3.4",
      "observer": "0.4.0"
    }
  },
  "schema_version": 1,
  "version": "1.3.4"
}`, schema, product)
}

// stubBDVersionOutputs answers `bd version` of bd on PATH: text through
// bdVersionRun, JSON (or jsonErr) through bdVersionJSONRun.
func stubBDVersionOutputs(t *testing.T, s *bdVersionStub, text, json string, jsonErr error) {
	t.Helper()
	record := func(b, flags string) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.runs[b] = append(s.runs[b], flags)
		if b != "bd" {
			return fmt.Errorf("unexpected binary %s", b)
		}
		return nil
	}
	bdVersionRun = func(b string, flags ...string) (string, error) {
		if err := record(b, strings.Join(flags, " ")); err != nil {
			return "", err
		}
		return text, nil
	}
	bdVersionJSONRun = func(b string) (string, error) {
		if err := record(b, bdVersionJSONFlag); err != nil {
			return "", err
		}
		return json, jsonErr
	}
}

// The remedy gc gives for a bd-enterprise build the admission refused, and
// the start of the one it gives for any other bd below the floor.
const (
	bdEnterpriseUpgradeHint = "upgrade to bd-enterprise " + bdEnterpriseAdmissionMin + " or later"
	bdOSSInstallHint        = "install a bd "
)

// PHASE3 P3-05c (OD-P3-2(a)): against the linked range (>= 1.4.0, < 1.5.0)
// a bd-enterprise build whose `bd version --json` declares the
// bd-enterprise product schema at 2026.11.7.1 or later is admitted as the
// 1.4 series although its line says 1.3.4. Every other bd is judged by its
// line alone, and only an Enterprise line below a floor the admission
// covers pays the JSON read. A refused Enterprise build that gc read says
// why, and is told to upgrade bd-enterprise.
func TestBDVersionPolicyAdmitsBDEnterpriseByProductSchema(t *testing.T) {
	for _, tt := range []struct {
		name         string
		text         string
		json         string
		minV, maxV   string // default >= 1.4.0, < 1.5.0
		wantAdmitted bool
		wantRefused  bool
		wantProduct  string
		wantReason   string // the refusal's bd-enterprise reason; "" = none
		wantRuns     []string
	}{
		{
			name:         "enterprise 2026.11.7.1",
			text:         bdEnterpriseTextLine("2026.11.7.1"),
			json:         bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.7.1"),
			wantAdmitted: true,
			wantProduct:  "2026.11.7.1",
			wantRuns:     []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:         "enterprise 2026.12.3",
			text:         bdEnterpriseTextLine("2026.12.3"),
			json:         bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.12.3"),
			wantAdmitted: true,
			wantProduct:  "2026.12.3",
			wantRuns:     []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:         "enterprise 2026.11.10.2 (numeric, not lexical, compare)",
			text:         bdEnterpriseTextLine("2026.11.10.2"),
			json:         bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.10.2"),
			wantAdmitted: true,
			wantProduct:  "2026.11.10.2",
			wantRuns:     []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:        "enterprise 2026.11.6",
			text:        bdEnterpriseTextLine("2026.11.6"),
			json:        bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.6"),
			wantRefused: true,
			wantProduct: "2026.11.6",
			wantReason:  "bd-enterprise 2026.11.6 predates 2026.11.7.1, the first build this gc admits",
			wantRuns:    []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:        "enterprise 2026.11.7 (before .1)",
			text:        bdEnterpriseTextLine("2026.11.7"),
			json:        bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.7"),
			wantRefused: true,
			wantProduct: "2026.11.7",
			wantReason:  "bd-enterprise 2026.11.7 predates 2026.11.7.1, the first build this gc admits",
			wantRuns:    []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:        "enterprise dev product version",
			text:        bdEnterpriseTextLine("dev"),
			json:        bdEnterpriseJSON(bdEnterpriseProductSchema, "dev"),
			wantRefused: true,
			wantProduct: "dev",
			wantReason:  `bd-enterprise product version "dev" is not a release version`,
			wantRuns:    []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:        "product block missing",
			text:        bdEnterpriseTextLine("2026.11.7.1"),
			json:        `{"build": "release", "version": "1.3.4"}`,
			wantRefused: true,
			wantReason:  "its `bd version --json` has no bd-enterprise product block",
			wantRuns:    []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:        "wrong product schema",
			text:        bdEnterpriseTextLine("2026.11.7.1"),
			json:        bdEnterpriseJSON("com.gascity.bd-enterprise.version/v2", "2026.11.7.1"),
			wantRefused: true,
			wantReason:  `its bd-enterprise product schema is "com.gascity.bd-enterprise.version/v2", not ` + bdEnterpriseProductSchema,
			wantRuns:    []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:        "JSON is not JSON",
			text:        bdEnterpriseTextLine("2026.11.7.1"),
			json:        "bd version 1.3.4",
			wantRefused: true,
			wantReason:  "parsing bd version --json: invalid character 'b' looking for beginning of value",
			wantRuns:    []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:        "OSS 1.3.4 has no Enterprise marker",
			text:        "bd version 1.3.4 (release: v1.3.4@abcdef012345)",
			json:        bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.7.1"),
			wantRefused: true,
			wantRuns:    []string{bdVersionTextFlag},
		},
		{
			name:     "OSS 1.4.0 is in range",
			text:     "bd version 1.4.0 (release: v1.4.0@abcdef012345)",
			json:     bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.7.1"),
			wantRuns: []string{bdVersionTextFlag},
		},
		{
			// An Enterprise line at or above the ceiling is a newer base
			// series: the product schema never rescues it.
			name:        "enterprise line at the ceiling",
			text:        "bd version 1.5.0 (Enterprise 2027.1.1.1, Observer 0.5.0; release)",
			json:        bdEnterpriseJSON(bdEnterpriseProductSchema, "2027.1.1.1"),
			wantRefused: true,
			wantRuns:    []string{bdVersionTextFlag},
		},
		{
			// A floor above bdEnterpriseAdmittedSeries: an admitted build
			// would implement an older series than the floor's, so gc does
			// not ask.
			name:        "enterprise 2026.11.7.1 under a 1.5 floor",
			text:        bdEnterpriseTextLine("2026.11.7.1"),
			json:        bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.7.1"),
			minV:        "1.5.0",
			maxV:        "1.6.0",
			wantRefused: true,
			wantRuns:    []string{bdVersionTextFlag},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			minV, maxV := "1.4.0", "1.5.0"
			if tt.minV != "" {
				minV, maxV = tt.minV, tt.maxV
			}
			s := stubBDVersionPolicy(t)
			stubBDVersionOutputs(t, s, tt.text, tt.json, nil)
			var warnings []string
			warn := func(m string) { warnings = append(warnings, m) }
			for range 3 {
				v, err := cachedBDVersionInRange("bd", minV, maxV)
				if err != nil {
					t.Fatalf("cachedBDVersionInRange = (%+v, %v), want a verdict", v, err)
				}
				if v.AdmittedByProductSchema != tt.wantAdmitted || v.Supported() == tt.wantRefused {
					t.Fatalf("verdict = %+v, want admitted=%t refused=%t", v, tt.wantAdmitted, tt.wantRefused)
				}
				if v.Product != tt.wantProduct || v.ProductRefusal != tt.wantReason {
					t.Fatalf("verdict product = %q, refusal %q; want %q, %q", v.Product, v.ProductRefusal, tt.wantProduct, tt.wantReason)
				}
				if v.Version != parseDepVersionLine(tt.text) {
					t.Fatalf("verdict version = %q, want the line's %q (stores are judged by cursor, not this)", v.Version, parseDepVersionLine(tt.text))
				}
				if tt.wantAdmitted && (v.Series != bdEnterpriseAdmittedSeries || v.BelowMin || v.AtOrAboveMax) {
					t.Fatalf("admitted verdict = %+v, want the series %s in range", v, bdEnterpriseAdmittedSeries)
				}

				err = judgeBDVersionInRange("bd", minV, maxV, warn)
				var refusal *bdOutOfRangeError
				if got := errors.As(err, &refusal); got != tt.wantRefused {
					t.Fatalf("judgeBDVersionInRange = %v, want refused=%t", err, tt.wantRefused)
				}
				if refusal == nil {
					continue
				}
				// gc init, gc start and doctor state bdUnsupportedMessage
				// and the fix hint, not Error(): both carry the reason.
				hint := bdOSSInstallHint
				if tt.wantReason != "" {
					hint = bdEnterpriseUpgradeHint
					if msg := bdUnsupportedMessage(refusal.Verdict); !strings.HasSuffix(msg, " ("+tt.wantReason+")") {
						t.Fatalf("bdUnsupportedMessage = %q, want it to end with the reason %q", msg, tt.wantReason)
					}
				}
				if fix := bdOutOfRangeFixHint(refusal.Verdict, "bd"); !strings.HasPrefix(fix, hint) {
					t.Fatalf("bdOutOfRangeFixHint = %q, want %q...", fix, hint)
				}
			}
			if len(warnings) != 0 {
				t.Fatalf("warnings = %q, want none", warnings)
			}
			// One read per binary identity, the JSON read included.
			if runs := s.runsOf("bd"); strings.Join(runs, "|") != strings.Join(tt.wantRuns, "|") {
				t.Fatalf("bd version runs = %q, want %q", runs, tt.wantRuns)
			}
		})
	}
}

// The admission lifts a build to bdEnterpriseAdmittedSeries only while the
// floor's series is at or below it: a floor past 1.4 admits no
// bd-enterprise build until the admission is revisited.
func TestBDVersionPolicyEnterpriseAdmissionEndsAboveItsSeries(t *testing.T) {
	for floor, want := range map[string]bool{
		"1.3.0": true,
		"1.4.0": true,
		"1.4.2": true,
		"1.5.0": false,
		"2.0.0": false,
		"":      false,
	} {
		if got := bdEnterpriseAdmits(floor); got != want {
			t.Errorf("bdEnterpriseAdmits(%q) = %t, want %t", floor, got, want)
		}
	}
}

// BD_JSON_ENVELOPE=1 wraps bd's JSON in {"schema_version", "data"}; the
// product block is read from inside it too.
func TestBDVersionPolicyReadsTheProductBlockInsideTheJSONEnvelope(t *testing.T) {
	s := stubBDVersionPolicy(t)
	envelope := `{"schema_version": 1, "data": ` + bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.7.1") + `}`
	stubBDVersionOutputs(t, s, bdEnterpriseTextLine("2026.11.7.1"), envelope, nil)
	v, err := cachedBDVersionInRange("bd", "1.4.0", "1.5.0")
	if err != nil || !v.AdmittedByProductSchema || v.Product != "2026.11.7.1" {
		t.Fatalf("enveloped = (%+v, %v), want admitted 2026.11.7.1", v, err)
	}
}

// Today's floor is 1.3.0, so an enterprise 1.3.4 line is in range and gc
// does not read its JSON: the admission is inert until the floor moves.
func TestBDVersionPolicyEnterpriseAdmissionIsInertUnderTodaysFloor(t *testing.T) {
	s := stubBDVersionPolicy(t)
	stubBDVersionOutputs(t, s, bdEnterpriseTextLine("2026.11.7.1"), bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.7.1"), nil)
	if err := judgeBDVersion("bd", func(m string) { t.Fatalf("warning %q", m) }); err != nil {
		t.Fatalf("judgeBDVersion = %v, want nil", err)
	}
	v, err := cachedBDVersion("bd")
	if err != nil || v.AdmittedByProductSchema || !v.Supported() {
		t.Fatalf("cachedBDVersion = (%+v, %v), want in range by its line", v, err)
	}
	if runs := s.runsOf("bd"); len(runs) != 1 || runs[0] != bdVersionTextFlag {
		t.Fatalf("bd version runs = %q, want one text read", runs)
	}
}

// A `bd version --json` that cannot be run leaves a bd-enterprise build
// below the floor unconfirmed. gc still refuses it, but as its own typed
// error: not out of range and without bdOutOfRangeMarker, so the supervisor
// retries it on its normal schedule rather than the structural one, and a
// timed-out read is still errInitProbeTimedOut.
func TestBDVersionPolicyRefusesAnUnconfirmedBDEnterpriseBuildAsRetryable(t *testing.T) {
	s := stubBDVersionPolicy(t)
	timedOut := fmt.Errorf("bd version probe %w after 35s", errInitProbeTimedOut)
	stubBDVersionOutputs(t, s, bdEnterpriseTextLine("2026.11.7.1"), "", timedOut)

	v, err := cachedBDVersionInRange("bd", "1.4.0", "1.5.0")
	var unconfirmed *bdEnterpriseUnconfirmedError
	if !errors.As(err, &unconfirmed) || !errors.Is(err, errInitProbeTimedOut) {
		t.Fatalf("cachedBDVersionInRange error = %v, want a *bdEnterpriseUnconfirmedError wrapping errInitProbeTimedOut", err)
	}
	if v.Supported() || v.AdmittedByProductSchema || v.Version != "1.3.4" || v.ProductRefusal != "" {
		t.Fatalf("verdict = %+v, want the line's verdict, below the floor", v)
	}

	err = judgeBDVersionInRange("bd", "1.4.0", "1.5.0", func(m string) { t.Fatalf("warning %q", m) })
	var outOfRange *bdOutOfRangeError
	if !errors.As(err, &unconfirmed) || errors.As(err, &outOfRange) {
		t.Fatalf("judgeBDVersionInRange = %v (%T), want a *bdEnterpriseUnconfirmedError, not a *bdOutOfRangeError", err, err)
	}
	msg := err.Error()
	if isBDOutOfRangeMessage(msg) || isStructuralInitFailureMessage(msg) || initFailureBackoffDelay(1, msg) == structuralInitFailureBackoff {
		t.Fatalf("refusal %q classifies as out of range or structural", msg)
	}
	if want := "could not confirm the bd-enterprise build of bd v1.3.4 (" + timedOut.Error() + "); retry, or run `bd version --json`"; msg != want {
		t.Fatalf("refusal = %q, want %q", msg, want)
	}
}

// A failed product read is remembered like a failed version read: for
// bdVersionFailureRetryAfter on an unchanged binary, then read again.
func TestBDVersionPolicyRemembersAFailedProductRead(t *testing.T) {
	s := stubBDVersionPolicy(t)
	now := time.Unix(1_800_000_000, 0)
	oldNow := bdVersionNow
	bdVersionNow = func() time.Time { return now }
	t.Cleanup(func() { bdVersionNow = oldNow })

	text := bdEnterpriseTextLine("2026.11.7.1")
	stubBDVersionOutputs(t, s, text, "", errors.New("timed out"))
	var unconfirmed *bdEnterpriseUnconfirmedError
	for range 3 {
		if v, err := cachedBDVersionInRange("bd", "1.4.0", "1.5.0"); !errors.As(err, &unconfirmed) || v.Supported() {
			t.Fatalf("read = (%+v, %v), want a remembered unconfirmed refusal", v, err)
		}
	}
	if n := len(s.runsOf("bd")); n != 2 {
		t.Fatalf("bd version ran %d times, want one text and one JSON read", n)
	}
	stubBDVersionOutputs(t, s, text, bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.7.1"), nil)
	now = now.Add(bdVersionFailureRetryAfter - time.Second)
	if v, err := cachedBDVersionInRange("bd", "1.4.0", "1.5.0"); !errors.As(err, &unconfirmed) || v.Supported() || len(s.runsOf("bd")) != 2 {
		t.Fatalf("within the retry window: (%+v, %v) runs=%d, want the remembered refusal", v, err, len(s.runsOf("bd")))
	}
	now = now.Add(2 * time.Second)
	if v, err := cachedBDVersionInRange("bd", "1.4.0", "1.5.0"); err != nil || !v.AdmittedByProductSchema || len(s.runsOf("bd")) != 4 {
		t.Fatalf("after the retry window = (%+v, %v) runs=%d, want a fresh admission", v, err, len(s.runsOf("bd")))
	}
}

// Under GC_BD_VERSION_GUARD=warn a refused or unconfirmed bd-enterprise
// build runs, with one warning that says why gc did not admit it.
func TestBDVersionPolicyWarnOverrideSaysWhyABDEnterpriseBuildIsNotAdmitted(t *testing.T) {
	for _, tt := range []struct {
		name, product, json string
		jsonErr             error
		want                string
	}{
		{
			name:    "predates the admission",
			product: "2026.11.6",
			json:    bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.6"),
			want:    "bd v1.3.4 is not supported (" + bdSupportedRangeText() + ") (bd-enterprise 2026.11.6 predates 2026.11.7.1, the first build this gc admits); continuing because " + bdVersionGuardOverrideText(),
		},
		{
			name:    "unconfirmed",
			product: "2026.11.7.1",
			jsonErr: errors.New("exit status 1"),
			want:    "could not confirm the bd-enterprise build of bd v1.3.4 (exit status 1); continuing because " + bdVersionGuardOverrideText(),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := stubBDVersionPolicy(t)
			t.Setenv(bdVersionGuardEnv, "warn")
			stubBDVersionOutputs(t, s, bdEnterpriseTextLine(tt.product), tt.json, tt.jsonErr)
			var warnings []string
			for range 2 {
				if err := judgeBDVersionInRange("bd", "1.4.0", "1.5.0", func(m string) { warnings = append(warnings, m) }); err != nil {
					t.Fatalf("judgeBDVersionInRange = %v, want nil under %s", err, bdVersionGuardOverrideText())
				}
			}
			if len(warnings) != 1 || warnings[0] != tt.want {
				t.Fatalf("warnings = %q, want exactly [%q]", warnings, tt.want)
			}
		})
	}
}

// writeBDEnterpriseExecutable writes a stand-in for bd-enterprise
// 2026.11.7.1. `version --json=false` prints its line; `version --json`
// prints the indented, multi-line JSON bd writes or, when jsonStderr is set,
// writes jsonStderr to stderr and exits 1. Each run's arguments are appended
// to <bd>.argv.
func writeBDEnterpriseExecutable(t *testing.T, jsonStderr string) string {
	t.Helper()
	const product = "2026.11.7.1"
	bd := filepath.Join(t.TempDir(), "bd")
	jsonAnswer := "cat <<'EOF'\n" + bdEnterpriseJSON(bdEnterpriseProductSchema, product) + "\nEOF"
	if jsonStderr != "" {
		jsonAnswer = "echo '" + jsonStderr + "' >&2\n    exit 1"
	}
	writeExecutable(t, bd, `#!/bin/sh
printf '%s\n' "$*" >> "$0.argv"
case "$*" in
  "version --json=false")
    echo '`+bdEnterpriseTextLine(product)+`'
    ;;
  "version --json")
    `+jsonAnswer+`
    ;;
  *)
    echo "unexpected arguments: $*" >&2
    exit 2
    ;;
esac
`)
	return bd
}

// readBDRuns returns the arguments of each run of a bd written by
// writeBDEnterpriseExecutable.
func readBDRuns(t *testing.T, bd string) []string {
	t.Helper()
	data, err := os.ReadFile(bd + ".argv")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// useProductionBDVersionReads empties the version cache and the guard, and
// leaves the production runners in place, so a test reads a real bd
// executable.
func useProductionBDVersionReads(t *testing.T) {
	t.Helper()
	t.Setenv(bdVersionGuardEnv, "")
	resetBDVersionCache()
	t.Cleanup(resetBDVersionCache)
}

// The production runners read a real bd-enterprise executable: its text line
// through bdVersionRun, which keeps the first line, and its indented,
// multi-line `bd version --json` whole, through bdVersionJSONRun. A JSON read
// cut to its first line ("{") would refuse every bd-enterprise build.
func TestBDVersionPolicyAdmitsABDEnterpriseExecutable(t *testing.T) {
	useProductionBDVersionReads(t)
	bd := writeBDEnterpriseExecutable(t, "")
	v, err := cachedBDVersionInRange(bd, "1.4.0", "1.5.0")
	if err != nil || !v.AdmittedByProductSchema || v.Product != "2026.11.7.1" || v.Series != bdEnterpriseAdmittedSeries || !v.Supported() {
		t.Fatalf("cachedBDVersionInRange(%s) = (%+v, %v), want 2026.11.7.1 admitted as the %s series", bd, v, err, bdEnterpriseAdmittedSeries)
	}
	if err := judgeBDVersionInRange(bd, "1.4.0", "1.5.0", func(m string) { t.Fatalf("warning %q", m) }); err != nil {
		t.Fatalf("judgeBDVersionInRange(%s) = %v, want nil", bd, err)
	}
	if runs, want := readBDRuns(t, bd), []string{"version " + bdVersionTextFlag, "version " + bdVersionJSONFlag}; strings.Join(runs, "|") != strings.Join(want, "|") {
		t.Fatalf("bd runs = %q, want %q", runs, want)
	}
}

// A bd-enterprise executable whose `bd version --json` exits non-zero is
// refused as unconfirmed, and the refusal names the exit status and what bd
// wrote to stderr.
func TestBDVersionPolicyNamesBDsStderrWhenTheProductReadFails(t *testing.T) {
	useProductionBDVersionReads(t)
	bd := writeBDEnterpriseExecutable(t, "Error: failed to open database: lock held")
	err := judgeBDVersionInRange(bd, "1.4.0", "1.5.0", func(m string) { t.Fatalf("warning %q", m) })
	var unconfirmed *bdEnterpriseUnconfirmedError
	if !errors.As(err, &unconfirmed) {
		t.Fatalf("judgeBDVersionInRange(%s) = %v (%T), want a *bdEnterpriseUnconfirmedError", bd, err, err)
	}
	want := "could not confirm the bd-enterprise build of bd v1.3.4 at " + bd +
		" (exit status 1: Error: failed to open database: lock held); retry, or run `" + bd + " version --json`"
	if err.Error() != want {
		t.Fatalf("refusal = %q, want %q", err, want)
	}
}

func TestBDVersionPolicyEnterpriseMarker(t *testing.T) {
	for line, want := range map[string]bool{
		bdEnterpriseTextLine("2026.11.7.1"):                                   true,
		"bd version 1.3.0 (Enterprise 2026.10.17.1, Observer 0.3.0; release)": true,
		bdEnterpriseVersionLine:                                               true,
		"bd version 1.3.4 (release: v1.3.4@abcdef012345)":                     false,
		"bd version 1.3.4 (dev: enterprise@abcdef012345)":                     false,
		"bd version 1.4.0":                                                    false,
		"":                                                                    false,
	} {
		if got := bdVersionLineIsEnterprise(line); got != want {
			t.Errorf("bdVersionLineIsEnterprise(%q) = %t, want %t", line, got, want)
		}
	}
}

func TestBDVersionPolicyComparesDottedCalendarVersions(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want int
		ok   bool
	}{
		{"2026.11.7.1", "2026.11.7.1", 0, true},
		{"2026.11.7.2", "2026.11.7.1", 1, true},
		{"2026.11.10.1", "2026.11.7.1", 1, true},
		{"2026.12.1", "2026.11.7.1", 1, true},
		{"2027.1.1", "2026.11.7.1", 1, true},
		{"2026.11.6", "2026.11.7.1", -1, true},
		{"2026.11.7", "2026.11.7.1", -1, true},
		{"2026.11.7.1.0", "2026.11.7.1", 0, true},
		{"dev", "2026.11.7.1", 0, false},
		{"", "2026.11.7.1", 0, false},
		{"2026.11.7.1-rc1", "2026.11.7.1", 0, false},
		{"2026..7", "2026.11.7.1", 0, false},
		{"v2026.11.7.1", "2026.11.7.1", 0, false},
	} {
		got, ok := compareDottedCalendarVersions(tt.a, tt.b)
		if ok != tt.ok || (ok && got != tt.want) {
			t.Errorf("compareDottedCalendarVersions(%q, %q) = (%d, %t), want (%d, %t)", tt.a, tt.b, got, ok, tt.want, tt.ok)
		}
	}
}

// A refused bd-enterprise build's refusal says why on every surface: gc
// init, gc start and doctor state bdUnsupportedMessage, which carries the
// reason, and the remedy is a newer bd-enterprise build (pinned, for a
// city that pins bd), not an OSS series.
func TestBDVersionPolicyBDEnterpriseRefusalSaysWhyAndHowToFix(t *testing.T) {
	line := classifyVersionLineInRange(bdEnterpriseTextLine("2026.11.6"), "1.4.0", "1.5.0")
	tooOld := admitBDEnterpriseByProduct(line, bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.6"))
	msg := bdUnsupportedMessage(tooOld)
	if want := "bd (found v1.3.4; " + bdSupportedRangeText() + ") (bd-enterprise 2026.11.6 predates 2026.11.7.1, the first build this gc admits)"; msg != want {
		t.Fatalf("bdUnsupportedMessage = %q, want %q", msg, want)
	}
	if !isBDOutOfRangeMessage(msg) {
		t.Fatalf("refusal %q lacks the out-of-range marker", msg)
	}
	for binary, want := range map[string]string{
		"bd":         bdEnterpriseUpgradeHint,
		"/opt/bd/bd": "this city runs its pinned bd /opt/bd/bd (" + bdPinSources + "): pin bd-enterprise 2026.11.7.1 or later instead",
	} {
		if got := bdOutOfRangeFixHint(tooOld, binary); got != want {
			t.Fatalf("bdOutOfRangeFixHint(%s) = %q, want %q", binary, got, want)
		}
		if got := (&bdOutOfRangeError{Verdict: tooOld, Binary: binary}).Error(); got != msg+"; "+want {
			t.Fatalf("refusal of %s = %q, want %q", binary, got, msg+"; "+want)
		}
	}
}

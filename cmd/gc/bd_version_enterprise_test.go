package main

import (
	"errors"
	"fmt"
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

// stubBDVersionOutputs answers `bd version` by its flags: text for
// bdVersionTextFlag, JSON for bdVersionJSONFlag.
func stubBDVersionOutputs(t *testing.T, s *bdVersionStub, binary, text, json string, jsonErr error) {
	t.Helper()
	bdVersionRun = func(b string, flags ...string) (string, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		joined := strings.Join(flags, " ")
		s.runs[b] = append(s.runs[b], joined)
		if b != binary {
			return "", fmt.Errorf("unexpected binary %s", b)
		}
		if joined == bdVersionJSONFlag {
			return json, jsonErr
		}
		return text, nil
	}
}

// PHASE3 P3-05c (OD-P3-2(a)): against the linked range (>= 1.4.0, < 1.5.0)
// a bd-enterprise build whose `bd version --json` declares the
// bd-enterprise product schema at 2026.11.7.1 or later is admitted as the
// linked series although its line says 1.3.4. Every other bd is judged by
// its line alone, and only an Enterprise line that is out of range pays the
// JSON read.
func TestBDVersionPolicyAdmitsBDEnterpriseByProductSchema(t *testing.T) {
	const minV, maxV = "1.4.0", "1.5.0"
	readErr := errors.New("exit status 1: database lock held")
	for _, tt := range []struct {
		name         string
		text         string
		json         string
		jsonErr      error
		wantAdmitted bool
		wantRefused  bool
		wantProduct  string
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
			wantRuns:    []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:        "enterprise 2026.11.7 (before .1)",
			text:        bdEnterpriseTextLine("2026.11.7"),
			json:        bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.7"),
			wantRefused: true,
			wantProduct: "2026.11.7",
			wantRuns:    []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:        "enterprise dev product version",
			text:        bdEnterpriseTextLine("dev"),
			json:        bdEnterpriseJSON(bdEnterpriseProductSchema, "dev"),
			wantRefused: true,
			wantProduct: "dev",
			wantRuns:    []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:        "product block missing",
			text:        bdEnterpriseTextLine("2026.11.7.1"),
			json:        `{"build": "release", "version": "1.3.4"}`,
			wantRefused: true,
			wantRuns:    []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:        "wrong product schema",
			text:        bdEnterpriseTextLine("2026.11.7.1"),
			json:        bdEnterpriseJSON("com.gascity.bd-enterprise.version/v2", "2026.11.7.1"),
			wantRefused: true,
			wantRuns:    []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:        "JSON is not JSON",
			text:        bdEnterpriseTextLine("2026.11.7.1"),
			json:        "bd version 1.3.4",
			wantRefused: true,
			wantRuns:    []string{bdVersionTextFlag, bdVersionJSONFlag},
		},
		{
			name:        "JSON read error",
			text:        bdEnterpriseTextLine("2026.11.7.1"),
			jsonErr:     readErr,
			wantRefused: true,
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
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := stubBDVersionPolicy(t)
			stubBDVersionOutputs(t, s, "bd", tt.text, tt.json, tt.jsonErr)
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
				if v.Product != tt.wantProduct {
					t.Fatalf("verdict product = %q, want %q", v.Product, tt.wantProduct)
				}
				if v.Version != parseDepVersionLine(tt.text) {
					t.Fatalf("verdict version = %q, want the line's %q (stores are judged by cursor, not this)", v.Version, parseDepVersionLine(tt.text))
				}
				if tt.wantAdmitted && (v.Series != "1.4" || v.BelowMin || v.AtOrAboveMax) {
					t.Fatalf("admitted verdict = %+v, want the linked series 1.4 in range", v)
				}
				if tt.jsonErr != nil && !strings.Contains(v.ProductReadErr, tt.jsonErr.Error()) {
					t.Fatalf("verdict ProductReadErr = %q, want the remembered read error %q", v.ProductReadErr, tt.jsonErr)
				}

				err = judgeBDVersionInRange("bd", minV, maxV, warn)
				var refusal *bdOutOfRangeError
				if got := errors.As(err, &refusal); got != tt.wantRefused {
					t.Fatalf("judgeBDVersionInRange = %v, want refused=%t", err, tt.wantRefused)
				}
				if tt.jsonErr != nil && (err == nil || !strings.Contains(err.Error(), tt.jsonErr.Error())) {
					t.Fatalf("refusal = %v, want it to name the product read error", err)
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

// BD_JSON_ENVELOPE=1 wraps bd's JSON in {"schema_version", "data"}; the
// product block is read from inside it too.
func TestBDVersionPolicyReadsTheProductBlockInsideTheJSONEnvelope(t *testing.T) {
	s := stubBDVersionPolicy(t)
	envelope := `{"schema_version": 1, "data": ` + bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.7.1") + `}`
	stubBDVersionOutputs(t, s, "bd", bdEnterpriseTextLine("2026.11.7.1"), envelope, nil)
	v, err := cachedBDVersionInRange("bd", "1.4.0", "1.5.0")
	if err != nil || !v.AdmittedByProductSchema || v.Product != "2026.11.7.1" {
		t.Fatalf("enveloped = (%+v, %v), want admitted 2026.11.7.1", v, err)
	}
}

// Today's floor is 1.3.0, so an enterprise 1.3.4 line is in range and gc
// does not read its JSON: the admission is inert until the floor moves.
func TestBDVersionPolicyEnterpriseAdmissionIsInertUnderTodaysFloor(t *testing.T) {
	s := stubBDVersionPolicy(t)
	stubBDVersionOutputs(t, s, "bd", bdEnterpriseTextLine("2026.11.7.1"), bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.7.1"), nil)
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

// A failed product read refuses (no exemption on error) and is remembered
// like a failed version read: for bdVersionFailureRetryAfter on an unchanged
// binary, then read again.
func TestBDVersionPolicyRemembersAFailedProductRead(t *testing.T) {
	s := stubBDVersionPolicy(t)
	now := time.Unix(1_800_000_000, 0)
	oldNow := bdVersionNow
	bdVersionNow = func() time.Time { return now }
	t.Cleanup(func() { bdVersionNow = oldNow })

	text := bdEnterpriseTextLine("2026.11.7.1")
	stubBDVersionOutputs(t, s, "bd", text, "", errors.New("timed out"))
	for range 3 {
		if v, err := cachedBDVersionInRange("bd", "1.4.0", "1.5.0"); err != nil || v.Supported() || v.ProductReadErr == "" {
			t.Fatalf("read = (%+v, %v), want a remembered refusal", v, err)
		}
	}
	if n := len(s.runsOf("bd")); n != 2 {
		t.Fatalf("bd version ran %d times, want one text and one JSON read", n)
	}
	stubBDVersionOutputs(t, s, "bd", text, bdEnterpriseJSON(bdEnterpriseProductSchema, "2026.11.7.1"), nil)
	now = now.Add(bdVersionFailureRetryAfter - time.Second)
	if v, _ := cachedBDVersionInRange("bd", "1.4.0", "1.5.0"); v.Supported() || len(s.runsOf("bd")) != 2 {
		t.Fatalf("within the retry window: %+v runs=%d, want the remembered refusal", v, len(s.runsOf("bd")))
	}
	now = now.Add(2 * time.Second)
	if v, err := cachedBDVersionInRange("bd", "1.4.0", "1.5.0"); err != nil || !v.AdmittedByProductSchema || len(s.runsOf("bd")) != 4 {
		t.Fatalf("after the retry window = (%+v, %v) runs=%d, want a fresh admission", v, err, len(s.runsOf("bd")))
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

// Messages and doctor name an admitted build by its product version.
func TestBDVersionPolicyDescribesTheVerdict(t *testing.T) {
	admitted := bdVersionVerdict{Version: "1.3.4", Parsed: true, Series: "1.4", Product: "2026.11.7.1", AdmittedByProductSchema: true}
	if got, want := admitted.Describe(), "bd-enterprise 2026.11.7.1 (admitted by product schema)"; got != want {
		t.Fatalf("Describe(admitted) = %q, want %q", got, want)
	}
	plain := classifyVersionLineInRange("bd version 1.4.0", "1.4.0", "1.5.0")
	if got, want := plain.Describe(), "bd v1.4.0"; got != want {
		t.Fatalf("Describe(OSS) = %q, want %q", got, want)
	}
	tooOld := bdVersionVerdict{Version: "1.3.4", Parsed: true, BelowMin: true, Series: "1.3", Product: "2026.11.6"}
	if msg := (&bdOutOfRangeError{Verdict: tooOld, Binary: "bd"}).Error(); !strings.Contains(msg, "bd-enterprise 2026.11.6 predates "+bdEnterpriseAdmissionMin) || !isBDOutOfRangeMessage(msg) {
		t.Fatalf("refusal of an older enterprise build = %q", msg)
	}
}

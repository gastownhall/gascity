package contract

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/mod/semver"
)

// The bridge native schema gate (gc v1.5.2).
//
// gc v1.5.x links github.com/steveyegge/beads v1.3.2, whose store schema is
// v66 (main lane) / v26 (ignored lane). beads 1.4 moved the store to v74/v31
// with a one-way migration. Two pairings are unsafe for a native open with
// the linked library, and both are refused here, before the open:
//
//   - bd_series: a bd CLI from a newer release series than the library. On an
//     unmigrated v66 store the library opens cleanly while every bd 1.4 call
//     is refused (a split-brain), and once the store is migrated the library
//     would write v66-shaped rows into it. The store cursor cannot see the
//     first case, so the series is the gate. This is the load-bearing check.
//   - schema_compat: a store whose cursors are AHEAD of the library on either
//     lane (a bd 1.4-migrated store under a bd 1.3.x, or a bd-enterprise build
//     stamped 1.3.x at v74). The library's own CheckForwardDrift catches the
//     main lane only, and only at open; the ignored lane is gated here because
//     a bd 1.4 may have applied ignored-lane migrations on its own.
//
// A store BEHIND the library is deliberately not gated: that keeps v1.5.1's
// semantics (main's allow_schema_behind_migrate gate is not backported).
//
// ClassifyBDSeries is the reusable decision. A long-lived holder of native
// handles (WI-5's stand-down) calls it with a fresh `bd version` line and the
// linked library version to decide whether its handles are still safe.

// BDSeriesVerdict compares the bd CLI's release series with the linked beads
// library's.
type BDSeriesVerdict struct {
	// BDVersion is the semver parsed from the bd version output, without "v".
	BDVersion string
	// LibraryVersion is the linked library version compared against, without "v".
	LibraryVersion string
	// BDSeries and LibrarySeries are the MAJOR.MINOR of each side.
	BDSeries      string
	LibrarySeries string
	// Known reports whether both sides parsed; Newer is meaningful only then.
	Known bool
	// Newer reports that bd's MAJOR.MINOR is newer than the library's, so the
	// library must not open stores bd manages. An older bd series is not this
	// gate's concern (the bd version range guard handles it).
	Newer bool
}

// ParseBDVersion extracts the semver from a `bd version` line such as
// "bd version 1.4.0-rc.4 (Build: release/1.4.0@7c0e969e2)" or a bare
// "1.3.4". It returns the version without a leading "v" and false when no
// field of the line is a MAJOR.MINOR.PATCH[-pre] version (e.g. "dev").
func ParseBDVersion(line string) (string, bool) {
	for _, field := range strings.Fields(line) {
		field = strings.TrimSuffix(strings.TrimSuffix(field, ","), ")")
		canonical := "v" + strings.TrimPrefix(field, "v")
		if !semver.IsValid(canonical) {
			continue
		}
		// semver.IsValid accepts "v1" and "v1.2"; require all three numbers so
		// a stray token is not read as a version.
		core := strings.SplitN(strings.TrimPrefix(canonical, "v"), "-", 2)[0]
		core = strings.SplitN(core, "+", 2)[0]
		if strings.Count(core, ".") != 2 {
			continue
		}
		return strings.TrimPrefix(canonical, "v"), true
	}
	return "", false
}

// ClassifyBDSeries compares the release series of a `bd version` line (or a
// bare version) against the linked beads library version. A prerelease counts
// as its release's series: 1.4.0-rc.4 is series 1.4. A pseudo-version library
// (v1.3.3-0.2026...) is series 1.3. Either side failing to parse yields
// Known=false, which callers must treat as unconfirmed, never as compatible.
func ClassifyBDSeries(bdVersionLine, libraryVersion string) BDSeriesVerdict {
	var v BDSeriesVerdict
	bd, ok := ParseBDVersion(bdVersionLine)
	if !ok {
		return v
	}
	v.BDVersion = bd
	lib, ok := ParseBDVersion(libraryVersion)
	if !ok {
		return v
	}
	v.LibraryVersion = lib
	v.BDSeries = strings.TrimPrefix(semver.MajorMinor("v"+bd), "v")
	v.LibrarySeries = strings.TrimPrefix(semver.MajorMinor("v"+lib), "v")
	v.Known = true
	v.Newer = semver.Compare(semver.MajorMinor("v"+bd), semver.MajorMinor("v"+lib)) > 0
	return v
}

// seriesLibraryVersion is the library version bd_series compares against: the
// build-info version when it names the linked code (not a source build, not a
// replace), else the pinned go.mod version the caller supplies.
func (c PreflightChecker) seriesLibraryVersion() string {
	library := c.linkedBeadsLibrary()
	if !library.Replaced {
		if _, ok := ParseBDVersion(library.Version); ok {
			return library.Version
		}
	}
	return strings.TrimSpace(c.PinnedBeadsLibraryVersion)
}

// ErrBDNotFound marks a `bd version` read that failed because gc's own bd
// resolver found no bd executable for the scope (not a timeout, a kill or an
// environment projection failure). A BDVersion reader wraps it, or
// exec.ErrNotFound, so IsBDAbsentError can tell "no bd" from "bd that did not
// answer".
var ErrBDNotFound = errors.New("bd executable not found")

// IsBDAbsentError reports whether err, from running `bd version`, means no bd
// executable was found: exec.ErrNotFound, or ErrBDNotFound from gc's own bd
// resolver, however it is wrapped. It proves only that the PATH gc itself
// searched has no bd, and it is the one `bd version` failure both native
// schema gates (the bd_series check here and the beads-workspace binding) read
// as "no bd answers this scope". Every other failure (a timeout, a non-zero
// exit, a bd that cannot be executed, an environment gc could not build)
// leaves a bd that may still be serving the scope, so its release series stays
// unconfirmed. It matches the typed errors only, never message text.
func IsBDAbsentError(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, ErrBDNotFound)
}

// bdSeriesAbsentSummary is the bd_series WARN for a bd that is not installed:
// `bd version` failed because no bd executable was found (IsBDAbsentError).
// It is the one bd_series outcome the unreachable-bd-context promotion (the G1
// exception) may treat like the bd-context checks: with no bd installed, no bd
// answers this scope for the library to split-brain against, provided gc
// itself verified identity and schema over SQL, and schema_compat still gates
// a store ahead of the library.
const bdSeriesAbsentSummary = "bd is not installed (no bd executable found); bd release series could not be confirmed"

// bdSeriesUnreadableSummary is the bd_series WARN for a `bd version` that
// failed any other way: a timeout, a non-zero exit, a pinned bd path that does
// not exist, or gc failing to build bd's environment. bd may still be
// installed and answering this scope for agent sessions, so this outcome never
// qualifies for the promotion.
const bdSeriesUnreadableSummary = "bd version could not be read; bd release series could not be confirmed"

// bdVersionErrorDiagnostic is the AdditionalDiagnostics key that carries the
// `bd version` error, so an unconfirmed series names its cause.
const bdVersionErrorDiagnostic = "bd_version_error"

// Deferred-proof summaries: an external endpoint's identity and schema are
// verified by the library at native open, not by gc over SQL. They PASS the
// checks but are not proofs the G1 exception may rest on.
const (
	identityDeferredSummary = "database identity deferred to native-open verification (external endpoint)"
	schemaDeferredSummary   = "database schema deferred to native-open verification (external endpoint)"
)

// SchemaCheckDeferred reports whether a schema_compat result is the deferred
// PASS of an external endpoint whose cursors gc could not read: no proof was
// made, the library's open-time drift check is the gate.
func SchemaCheckDeferred(result PreflightCheckResult) bool {
	return result.ID == PreflightCheckSchemaCompat && result.State == PreflightCheckPass && result.Summary == schemaDeferredSummary
}

// CheckBDSeries runs the bd_series check on its own: FAIL when the bd CLI is a
// newer release series than the linked beads library, PASS when it is not,
// WARN when either version cannot be read. Exported so a caller that already
// holds native handles can re-run the same decision when bd changes.
func (c PreflightChecker) CheckBDSeries() PreflightCheckResult {
	result, _ := c.checkBDSeries()
	return result
}

// checkBDSeries is CheckBDSeries that also reports whether bd is absent: its
// WARN comes from `bd version` finding no bd executable (IsBDAbsentError).
// Check's promotion keys on that outcome, never on the summary text.
func (c PreflightChecker) checkBDSeries() (result PreflightCheckResult, bdAbsent bool) {
	libraryVersion := c.seriesLibraryVersion()
	details := PreflightDetails{BeadsLibraryVersion: strings.TrimPrefix(libraryVersion, "v")}
	if c.BDVersion == nil {
		return NewPreflightCheckResult(PreflightCheckBDSeries, PreflightCheckWarn, "bd version reader is not configured; bd release series could not be confirmed", details), false
	}
	line, err := c.BDVersion()
	line = strings.TrimSpace(line)
	details.BDVersion = line
	if err != nil {
		details.AdditionalDiagnostics = append(details.AdditionalDiagnostics, PreflightDetailField{Key: bdVersionErrorDiagnostic, Value: err.Error()})
		if IsBDAbsentError(err) {
			return NewPreflightCheckResult(PreflightCheckBDSeries, PreflightCheckWarn, bdSeriesAbsentSummary, details), true
		}
		return NewPreflightCheckResult(PreflightCheckBDSeries, PreflightCheckWarn, bdSeriesUnreadableSummary, details), false
	}
	verdict := ClassifyBDSeries(line, libraryVersion)
	if verdict.BDVersion != "" {
		details.BDVersion = verdict.BDVersion
	}
	switch {
	case verdict.BDVersion == "":
		return NewPreflightCheckResult(PreflightCheckBDSeries, PreflightCheckWarn, fmt.Sprintf("bd version %q not recognized; bd release series could not be confirmed", line), details), false
	case !verdict.Known:
		return NewPreflightCheckResult(PreflightCheckBDSeries, PreflightCheckWarn, "linked beads library version unknown; bd release series could not be confirmed", details), false
	case verdict.Newer:
		return NewPreflightCheckResult(PreflightCheckBDSeries, PreflightCheckFail,
			fmt.Sprintf("bd %s.x is a newer release series than this gc's linked beads library v%s; gc uses the bd CLI for this scope", verdict.BDSeries, verdict.LibraryVersion),
			details), false
	default:
		return NewPreflightCheckResult(PreflightCheckBDSeries, PreflightCheckPass, fmt.Sprintf("bd %s.x is not newer than the linked beads library series %s", verdict.BDSeries, verdict.LibrarySeries), details), false
	}
}

// CheckSchemaCompat runs the schema_compat check on its own for scope. It is
// exported so a holder of a live native handle (WI-5's stand-down) re-runs the
// exact decision preflight makes, rather than a copy of it.
func (c PreflightChecker) CheckSchemaCompat(scope string) PreflightCheckResult {
	return c.checkSchemaCompat(scope)
}

// checkSchemaCompat is an ahead-only backport of main's checkSchemaCompat: it
// FAILs when either schema lane is ahead of the linked library's ceiling, WARNs
// when the cursors cannot be read, and PASSes (deferred) for an external
// endpoint whose root/plaintext probe cannot authenticate, mirroring
// checkIdentityMatch — beads' own CheckForwardDrift still refuses a skewed
// main lane at native-open time, and the factory names that gate schema_skew.
func (c PreflightChecker) checkSchemaCompat(scope string) PreflightCheckResult {
	details := PreflightDetails{}
	if c.DatabaseSchemaCursors == nil {
		return NewPreflightCheckResult(PreflightCheckSchemaCompat, PreflightCheckWarn, "database schema cursor reader is not configured", details)
	}
	main, ignored, ok, err := c.DatabaseSchemaCursors(scope)
	if err != nil || !ok {
		if c.DeferIdentityToNativeOpen != nil && c.DeferIdentityToNativeOpen(scope) {
			return NewPreflightCheckResult(PreflightCheckSchemaCompat, PreflightCheckPass, schemaDeferredSummary, details)
		}
		return NewPreflightCheckResult(PreflightCheckSchemaCompat, PreflightCheckWarn, "database schema could not be confirmed", details)
	}
	details.SchemaVersion = main
	for _, lane := range []struct {
		name             string
		current, ceiling int
	}{
		{name: "main", current: main, ceiling: c.SchemaCeilingMain},
		{name: "ignored", current: ignored, ceiling: c.SchemaCeilingIgnored},
	} {
		// A zero ceiling means the caller could not supply one for that lane;
		// the lane is then not gated rather than gated against nothing.
		if lane.ceiling <= 0 || lane.current <= lane.ceiling {
			continue
		}
		details.Expected = strconv.Itoa(lane.ceiling)
		return NewPreflightCheckResult(PreflightCheckSchemaCompat, PreflightCheckFail,
			fmt.Sprintf("database %s-lane schema is v%d, ahead of the linked beads library's v%d (schema skew); gc uses the bd CLI", lane.name, lane.current, lane.ceiling),
			details)
	}
	return NewPreflightCheckResult(PreflightCheckSchemaCompat, PreflightCheckPass, "database schema is not ahead of the linked beads library", details)
}

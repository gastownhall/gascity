package bdflags

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"golang.org/x/mod/semver"
)

// ErrInvalidBdVersion is the error CompareBdVersions wraps when a version is
// not a full semantic version.
var ErrInvalidBdVersion = errors.New("not a semantic version MAJOR.MINOR.PATCH[-PRERELEASE][+BUILD]")

// canonicalBdVersion returns v as golang.org/x/mod/semver spells it, or
// ErrInvalidBdVersion. It canonicalizes with contract.CanonicalSemver, the
// preflight checker's (surrounding space trimmed, one leading "v" optional),
// and also requires all three numeric components: semver's shorthand "v1.5"
// is not a version bd reports.
func canonicalBdVersion(v string) (string, error) {
	sv := contract.CanonicalSemver(v)
	if !semver.IsValid(sv) {
		return "", fmt.Errorf("bd version %q: %w", v, ErrInvalidBdVersion)
	}
	core := strings.TrimSuffix(strings.TrimSuffix(sv, semver.Build(sv)), semver.Prerelease(sv))
	if strings.Count(core, ".") != 2 {
		return "", fmt.Errorf("bd version %q: %w", v, ErrInvalidBdVersion)
	}
	return sv, nil
}

// CompareBdVersions orders two bd versions by semantic-version precedence
// (golang.org/x/mod/semver): -1 if a < b, 0 if they are equal, +1 if a > b.
// Each may carry a leading "v" and surrounding space. A prerelease orders
// below its release, and prereleases order among themselves by their
// identifiers, so 1.5.0-rc.1 < 1.5.0-rc.2 < 1.5.0 < 1.5.1. Build metadata
// ("+abc") is ignored.
//
// It returns an error wrapping ErrInvalidBdVersion, and 0, when either version
// is not a full MAJOR.MINOR.PATCH semantic version; callers decide what an
// unorderable version means rather than receive a guessed order.
func CompareBdVersions(a, b string) (int, error) {
	ca, err := canonicalBdVersion(a)
	if err != nil {
		return 0, err
	}
	cb, err := canonicalBdVersion(b)
	if err != nil {
		return 0, err
	}
	return semver.Compare(ca, cb), nil
}

// BdVersionSeries returns a bd version's release series, its major.minor
// ("1.5" for 1.5.0-rc.2), or the error CompareBdVersions gives for it.
func BdVersionSeries(v string) (string, error) {
	sv, err := canonicalBdVersion(v)
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(semver.MajorMinor(sv), "v"), nil
}

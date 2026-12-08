package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"github.com/gastownhall/gascity/internal/doctor"
)

// The bd CLI range this gc supports (gascity#5907). This file is the one home
// of that policy: gc init, gc start and gc doctor all classify bd through it.
//
// The floor is the release that introduced bd's persisted ownership and
// transport contract. The ceiling is exclusive: bd 1.5 is a release series this
// gc has never been qualified against. A prerelease counts as its release for
// range purposes, so 1.5.0-rc.1 is refused and 1.3.0-rc.2 is accepted.
const (
	bdSupportedMin          = bdMinVersion
	bdSupportedMaxExclusive = "1.5.0"

	// bd 1.4 refuses Dolt below 2.6.0 with no override (beads
	// internal/doltversion/policy.go), so gc requires it up front.
	bd14DoltMinVersion = "2.6.0"

	// bdVersionGuardEnv set to "warn" downgrades an out-of-range bd from a
	// refusal to a warning. Documented in the CHANGELOG only.
	bdVersionGuardEnv = "GC_BD_VERSION_GUARD"

	bdOutOfRangeInstallHint = "install a bd 1.3.x or 1.4.x release (brew install beads pins the current release), or upgrade Gas City"
)

// bdVersionVerdict classifies one `bd version` line against the supported
// range. An unparsed version is neither below nor above the range.
type bdVersionVerdict struct {
	Raw          string
	Version      string
	Parsed       bool
	BelowMin     bool
	AtOrAboveMax bool
	// Series is the major.minor of Version ("1.3" or "1.4" inside the range).
	Series string
}

// Supported reports whether the verdict allows bd. An unrecognized version
// (a dev build) is allowed.
func (v bdVersionVerdict) Supported() bool {
	return !v.BelowMin && !v.AtOrAboveMax
}

// classifyBDVersionLine parses the first line of `bd version` (or
// `bd --version`) and places it against the supported range.
func classifyBDVersionLine(line string) bdVersionVerdict {
	return classifyVersionLineInRange(line, bdSupportedMin, bdSupportedMaxExclusive)
}

// classifyVersionLineInRange parses a `<binary> version` line and places it
// against [minVersion, maxExclusive); an empty maxExclusive has no ceiling.
// Versions compare as semver release cores, so a prerelease counts as its
// release.
func classifyVersionLineInRange(line, minVersion, maxExclusive string) bdVersionVerdict {
	v := bdVersionVerdict{Raw: line}
	token := parseDepVersionLine(line)
	if token == "" {
		// `bd --version` style lines may carry a v-prefixed version.
		for _, field := range strings.Fields(line) {
			if len(field) > 1 && field[0] == 'v' && field[1] >= '0' && field[1] <= '9' {
				token = field[1:]
				break
			}
		}
	}
	token = strings.TrimRight(token, ",;)")
	canonical := semver.Canonical("v" + token)
	if token == "" || canonical == "" {
		return v
	}
	v.Version = token
	v.Parsed = true
	v.Series = strings.TrimPrefix(semver.MajorMinor(canonical), "v")
	release := bdReleaseCore(canonical)
	v.BelowMin = semver.Compare(release, semver.Canonical("v"+minVersion)) < 0
	v.AtOrAboveMax = maxExclusive != "" && semver.Compare(release, semver.Canonical("v"+maxExclusive)) >= 0
	return v
}

// bdReleaseCore strips prerelease and build metadata from a canonical semver.
func bdReleaseCore(canonical string) string {
	core, _, _ := strings.Cut(canonical, "+")
	core, _, _ = strings.Cut(core, "-")
	return core
}

// bdNeedsDolt26 reports whether this bd requires Dolt >= 2.6.0 (bd 1.4 and
// newer).
func bdNeedsDolt26(v bdVersionVerdict) bool {
	return v.Parsed && semver.Compare(bdReleaseCore(semver.Canonical("v"+v.Version)), "v1.4.0") >= 0
}

// bdSupportedRangeText is the human statement of the supported range.
func bdSupportedRangeText() string {
	return supportedRangeText("bd", bdSupportedMin, bdSupportedMaxExclusive)
}

func supportedRangeText(binary, minVersion, maxExclusive string) string {
	return fmt.Sprintf("this gc supports %s >= %s and < %s", binary, minVersion, maxExclusive)
}

// bdUnsupportedMessage explains an out-of-range bd.
func bdUnsupportedMessage(v bdVersionVerdict) string {
	return fmt.Sprintf("bd v%s is not supported: %s", v.Version, bdSupportedRangeText())
}

// bdVersionGuardWarnOnly reports whether the operator downgraded the range
// guard to a warning.
func bdVersionGuardWarnOnly() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv(bdVersionGuardEnv)), "warn")
}

// bdVersionGuardWarn reports an out-of-range bd allowed by the override.
// Tests replace it.
var bdVersionGuardWarn = func(msg string) {
	fmt.Fprintf(os.Stderr, "gc: warning: %s\n", msg) //nolint:errcheck // best-effort stderr
}

func bdVersionGuardOverrideText() string {
	return bdVersionGuardEnv + "=warn"
}

// bdBinaryFingerprint identifies the bd binary on PATH by its resolved path,
// size and modification time, so a long-lived process notices a
// `brew upgrade beads` without running bd.
type bdBinaryFingerprint struct {
	Path    string
	Size    int64
	ModTime time.Time
}

// bdVersionStat is os.Stat; tests replace it.
var bdVersionStat = os.Stat

// currentBDBinaryFingerprint resolves bd on PATH and stats it.
func currentBDBinaryFingerprint() (bdBinaryFingerprint, error) {
	path, err := initLookPath("bd")
	if err != nil {
		return bdBinaryFingerprint{}, err
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	info, err := bdVersionStat(path)
	if err != nil {
		return bdBinaryFingerprint{Path: path}, err
	}
	return bdBinaryFingerprint{Path: path, Size: info.Size(), ModTime: info.ModTime()}, nil
}

var bdVersionCache struct {
	mu      sync.Mutex
	valid   bool
	key     bdBinaryFingerprint
	verdict bdVersionVerdict
}

func resetBDVersionCache() {
	bdVersionCache.mu.Lock()
	defer bdVersionCache.mu.Unlock()
	bdVersionCache.valid = false
	bdVersionCache.key = bdBinaryFingerprint{}
	bdVersionCache.verdict = bdVersionVerdict{}
}

// cachedBDVersion classifies the bd on PATH, running `bd version` at most once
// per binary fingerprint. A binary that cannot be stat'ed is read uncached; a
// failed read is never cached.
func cachedBDVersion() (bdVersionVerdict, error) {
	key, statErr := currentBDBinaryFingerprint()
	if statErr != nil && key.Path == "" {
		return bdVersionVerdict{}, fmt.Errorf("bd not found on PATH: %w", statErr)
	}
	if statErr == nil {
		bdVersionCache.mu.Lock()
		if bdVersionCache.valid && bdVersionCache.key == key {
			v := bdVersionCache.verdict
			bdVersionCache.mu.Unlock()
			return v, nil
		}
		bdVersionCache.mu.Unlock()
	}
	line, err := initRunVersion("bd")
	if err != nil {
		return bdVersionVerdict{}, err
	}
	v := classifyBDVersionLine(line)
	if statErr == nil {
		bdVersionCache.mu.Lock()
		bdVersionCache.valid = true
		bdVersionCache.key = key
		bdVersionCache.verdict = v
		bdVersionCache.mu.Unlock()
	}
	return v, nil
}

// bdVersionRangeDoctorReport projects a verdict into doctor's report.
func bdVersionRangeDoctorReport(v bdVersionVerdict) doctor.BDVersionRangeReport {
	rep := doctor.BDVersionRangeReport{
		Raw:       v.Raw,
		Version:   v.Version,
		Parsed:    v.Parsed,
		Supported: v.Supported(),
		Series:    v.Series,
	}
	if !rep.Supported {
		rep.Message = bdUnsupportedMessage(v)
		rep.FixHint = bdOutOfRangeInstallHint
		if bdVersionGuardWarnOnly() {
			rep.GuardOverride = bdVersionGuardOverrideText()
		}
	}
	return rep
}

// newBDVersionRangeDoctorCheck returns the bd-version-range doctor check.
func newBDVersionRangeDoctorCheck() doctor.Check {
	return doctor.NewBDVersionRangeCheck(func() (doctor.BDVersionRangeReport, error) {
		v, err := cachedBDVersion()
		if err != nil {
			return doctor.BDVersionRangeReport{}, err
		}
		return bdVersionRangeDoctorReport(v), nil
	})
}

// bdOutOfRangeMarker is in every out-of-range refusal (bdUnsupportedMessage),
// so the supervisor can classify one from its init failure text.
const bdOutOfRangeMarker = "is not supported: this gc supports bd >= "

// isBDOutOfRangeMessage reports whether msg is an out-of-range bd refusal.
func isBDOutOfRangeMessage(msg string) bool {
	return strings.Contains(msg, bdOutOfRangeMarker)
}

// supervisorCheckBDRange applies the bd range check `gc start` applies
// (checkHardDependencies) to a supervisor city start, so a supervisor booting
// with an out-of-range bd refuses the city with the same message instead of
// failing later in an obscure way. GC_BD_VERSION_GUARD=warn downgrades the
// refusal to a warning, as it does for `gc start`. A city that does not use
// bd, a bd missing from PATH (the beads lifecycle reports that), and an
// unparsed version (a dev build) all pass.
func supervisorCheckBDRange(cityPath, cityName string, stderr io.Writer) error {
	if !initNeedsBdTooling(cityPath) {
		return nil
	}
	if _, err := initLookPath("bd"); err != nil {
		return nil
	}
	v, err := cachedBDVersion()
	if err != nil || !v.Parsed || v.Supported() {
		return nil
	}
	if bdVersionGuardWarnOnly() {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': warning: %s; continuing because %s\n", //nolint:errcheck // best-effort stderr
			cityName, bdUnsupportedMessage(v), bdVersionGuardOverrideText())
		return nil
	}
	return fmt.Errorf("%s; %s", bdUnsupportedMessage(v), bdOutOfRangeInstallHint)
}

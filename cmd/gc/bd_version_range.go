package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
	"golang.org/x/mod/semver"

	"github.com/gastownhall/gascity/internal/doctor"
)

// The bd CLI range this gc supports (gascity#5907). This file is the one home
// of that policy: gc init, gc start, gc doctor and the supervisor all classify
// bd through it, and all judge the bd binary the city's stores run
// (cityBDBinary).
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
	// refusal to a warning. Documented in the CHANGELOG only. The supervisor
	// reads it from its own environment, so supervisorServiceEnvKeys carries
	// it into the launchd and systemd service files.
	bdVersionGuardEnv = "GC_BD_VERSION_GUARD"

	bdOutOfRangeInstallHint = "install a bd 1.3.x or 1.4.x release (brew install beads pins the current release), or upgrade Gas City"

	// bdHTTPMinVersion is the floor for a city whose city or rig scope is an
	// http scope (`bd connect`: .beads/metadata.json backend "http"): bd 1.3.x
	// has no http backend. Every other city keeps bdSupportedMin.
	bdHTTPMinVersion  = "1.4.0"
	bdHTTPInstallHint = "install a bd 1.4.x release (brew install beads pins the current release)"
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

// bdBelowHTTPFloor reports whether a parsed bd is older than bdHTTPMinVersion.
// A prerelease counts as its release.
func bdBelowHTTPFloor(v bdVersionVerdict) bool {
	return v.Parsed && semver.Compare(bdReleaseCore(semver.Canonical("v"+v.Version)), "v"+bdHTTPMinVersion) < 0
}

// bdRefusedForHTTPScope reports whether an in-range bd is still too old for
// cityPath because one of its scopes is an http scope. The scopes are read
// only for a bd below bdHTTPMinVersion.
func bdRefusedForHTTPScope(v bdVersionVerdict, cityPath string) bool {
	return v.Supported() && bdBelowHTTPFloor(v) && cityUsesHTTPScope(cityPath)
}

// bdHTTPFloorMessage explains a bd too old for an http scope; pinnedAt is
// bdPinnedAt's suffix for a warning, or empty.
func bdHTTPFloorMessage(v bdVersionVerdict, pinnedAt string) string {
	return fmt.Sprintf("bd v%s%s is not supported: this gc supports bd >= %s on an http (bd connect) scope", v.Version, pinnedAt, bdHTTPMinVersion)
}

// bdHTTPFloorFixHint is the remedy for a bd too old for an http scope.
func bdHTTPFloorFixHint(binary string) string {
	if !filepath.IsAbs(binary) {
		return bdHTTPInstallHint
	}
	return bdPinnedFix(binary, "a bd 1.4.x release")
}

// bdHTTPFloorRefusal is the one-line refusal of a bd too old for an http
// scope. It carries bdOutOfRangeMarker, so the supervisor classifies it as a
// range refusal.
func bdHTTPFloorRefusal(v bdVersionVerdict, binary string) string {
	return bdHTTPFloorMessage(v, "") + "; " + bdHTTPFloorFixHint(binary)
}

// bdHTTPFloorWarning is the GC_BD_VERSION_GUARD=warn form of the refusal.
func bdHTTPFloorWarning(v bdVersionVerdict, binary string) string {
	return fmt.Sprintf("%s; continuing because %s", bdHTTPFloorMessage(v, bdPinnedAt(binary)), bdVersionGuardOverrideText())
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

// bdPinnedAt names a city's pinned bd binary (cityBDBinary) after its version
// in a GC_BD_VERSION_GUARD=warn warning (" at /opt/bd/bd"), and is empty for
// bd on PATH. A refusal names the pin in its fix (bdOutOfRangeFixHint); a
// warning has no fix, and a pinned city runs a bd that the operator's own
// `bd version` may not report.
func bdPinnedAt(binary string) string {
	if !filepath.IsAbs(binary) {
		return ""
	}
	return " at " + binary
}

// bdVersionGuardWarnOnly reports whether the operator downgraded the range
// guard to a warning. Only the exact value "warn" does: any other non-empty
// value (" warn", "WARN", "off") leaves the guard on, and gc says so once per
// process so a near-miss spelling is not silently ignored.
func bdVersionGuardWarnOnly() bool {
	v := os.Getenv(bdVersionGuardEnv)
	if v == "warn" {
		return true
	}
	if v != "" && bdVersionNoticeFirst(&bdVersionCache.guardWarned, v) {
		bdVersionGuardWarn(fmt.Sprintf("%s=%q is not recognized and is ignored; only %s relaxes the bd version guard",
			bdVersionGuardEnv, v, bdVersionGuardOverrideText()))
	}
	return false
}

// bdVersionGuardWarn reports an out-of-range bd allowed by the override.
// Tests replace it.
var bdVersionGuardWarn = func(msg string) {
	fmt.Fprintf(os.Stderr, "gc: warning: %s\n", msg) //nolint:errcheck // best-effort stderr
}

func bdVersionGuardOverrideText() string {
	return bdVersionGuardEnv + "=warn"
}

// cityBDBinary names the bd executable a city's bead stores run, resolved the
// way their command runners resolve it (applyWorkspacePinnedBdBinary, then the
// runner's BD_BIN-or-PATH exec): the city's pin, from workspace.env BD_BIN or
// PATH or else an inherited BD_BIN, or "bd" from PATH when nothing pins one.
// Every bd range check judges this executable, so a pinned city is judged by
// the bd it runs, never by an unrelated bd on PATH. A pin that does not
// resolve is left to the store commands, which refuse it with the reason;
// the range check then judges bd on PATH.
//
// The pin is read from the root city.toml alone (cityWorkspaceEnv), never
// through a composed config load. gc init runs the range check before it
// installs the city's remote imports, and gc start before it fetches legacy
// packs, so a composed load fails exactly where the check must still judge
// the pin. A city.toml that cannot be read declares no pin.
func cityBDBinary(cityPath string) string {
	workspaceEnv, ok := cityWorkspaceEnv(cityPath)
	if !ok {
		return "bd"
	}
	selection, err := workspaceBdSelectionFromEnv(workspaceEnv)
	if err != nil {
		return "bd"
	}
	if pinned := strings.TrimSpace(selection.pin()); filepath.IsAbs(pinned) {
		return pinned
	}
	return "bd"
}

// cityWorkspaceEnv reads the [workspace.env] table of cityPath's root
// city.toml and nothing else. Composition carries no env out of an included
// fragment, and no pack declares one, so this one file holds the table a
// composed load of the city returns. ok is false when cityPath has no
// city.toml, or one that cannot be read or decoded.
func cityWorkspaceEnv(cityPath string) (map[string]string, bool) {
	if cityPath == "" {
		return nil, false
	}
	data, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		return nil, false
	}
	var doc struct {
		Workspace struct {
			Env map[string]string `toml:"env"`
		} `toml:"workspace"`
	}
	if _, err := toml.Decode(string(data), &doc); err != nil {
		return nil, false
	}
	return doc.Workspace.Env, true
}

// bdOutOfRangeFixHint is the remedy for an out-of-range bd binary. A city
// that pins bd needs a new pin; another bd on PATH would not change what it
// runs.
func bdOutOfRangeFixHint(binary string) string {
	if !filepath.IsAbs(binary) {
		return bdOutOfRangeInstallHint
	}
	return bdPinnedFix(binary, "a bd 1.3.x or 1.4.x release") + ", or upgrade Gas City"
}

// bdBinaryFingerprint identifies a bd executable by its resolved path, size
// and modification time, so a long-lived process notices a
// `brew upgrade beads`, or a replaced pinned binary, without running bd.
type bdBinaryFingerprint struct {
	Path    string
	Size    int64
	ModTime time.Time
}

// bdVersionStat is os.Stat; tests replace it.
var bdVersionStat = os.Stat

// currentBDBinaryFingerprint resolves the bd executable binary ("bd" from
// PATH, or a city's absolute pin) and stats it.
func currentBDBinaryFingerprint(binary string) (bdBinaryFingerprint, error) {
	path, err := initLookPath(binary)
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

// cityBDLabel names a city's bd binary in an operator message, with its
// resolved path when it was found.
func cityBDLabel(fp bdBinaryFingerprint) string {
	if fp.Path == "" {
		return "the city's bd"
	}
	return "the city's bd (" + fp.Path + ")"
}

// bdVersionFailureRetryAfter is how long a failed `bd version` read is
// remembered for an unchanged binary. A short-lived command (gc start, gc
// init, gc doctor) reads bd at most once; a long-lived supervisor retries a
// hung or failing bd no more often than this, rather than stalling every city
// start on the probe's retry budget. A changed binary is re-read at once.
var bdVersionFailureRetryAfter = 10 * time.Minute

// bdVersionNow is time.Now; tests replace it.
var bdVersionNow = time.Now

// bdVersionRead is the remembered `<binary> version` read of one bd
// executable.
type bdVersionRead struct {
	// mu is held across the read, so concurrent callers asking about the
	// same binary share one read.
	mu          sync.Mutex
	valid       bool
	fingerprint bdBinaryFingerprint
	verdict     bdVersionVerdict
	err         error
	readAt      time.Time
}

// bdVersionCache holds one read per bd executable, keyed by its resolved
// path, so cities that pin different bds keep their own verdicts and never
// evict each other's. It also remembers the notices gc gives once per
// process.
var bdVersionCache struct {
	mu          sync.Mutex
	reads       map[string]*bdVersionRead
	notices     sync.Mutex
	warned      map[string]bool
	guardWarned map[string]bool
}

func resetBDVersionCache() {
	bdVersionCache.mu.Lock()
	bdVersionCache.reads = nil
	bdVersionCache.mu.Unlock()
	bdVersionCache.notices.Lock()
	bdVersionCache.warned = nil
	bdVersionCache.guardWarned = nil
	bdVersionCache.notices.Unlock()
}

// bdVersionNoticeFirst reports whether this is the first time this process
// sees key in set, and records it.
func bdVersionNoticeFirst(set *map[string]bool, key string) bool {
	bdVersionCache.notices.Lock()
	defer bdVersionCache.notices.Unlock()
	if *set == nil {
		*set = map[string]bool{}
	}
	if (*set)[key] {
		return false
	}
	(*set)[key] = true
	return true
}

// bdVersionReadFor returns the cache slot of the bd executable at path.
func bdVersionReadFor(path string) *bdVersionRead {
	bdVersionCache.mu.Lock()
	defer bdVersionCache.mu.Unlock()
	if bdVersionCache.reads == nil {
		bdVersionCache.reads = map[string]*bdVersionRead{}
	}
	slot := bdVersionCache.reads[path]
	if slot == nil {
		slot = &bdVersionRead{}
		bdVersionCache.reads[path] = slot
	}
	return slot
}

// bdVersionTextFlag pins the text form of `bd version`. Without --json on
// its command line, bd takes its output format from its `json` setting
// (BD_JSON, or `json: true` in the user's or a scope's bd config), and that
// JSON classifies as no version, under which every bd guard here stands down.
// Every bd 1.x defines --json as a root flag; readBDVersionLine reads an
// older bd that refuses the flag without it.
const bdVersionTextFlag = "--json=false"

// bdUnknownJSONFlag is in the error a bd without a root --json prints for
// bdVersionTextFlag (cobra's unknown-flag error): bd v0.19.0 to v0.21.2,
// where only a few subcommands declared --json.
const bdUnknownJSONFlag = "unknown flag: --json"

// readBDVersionLine is gc's read of the bd executable binary's version: the
// first line of `<binary> version --json=false` (bdVersionTextFlag). A bd
// that refuses the flag (bdUnknownJSONFlag) is read again without it, so the
// range checks still see its version and refuse it. Any other failure is
// returned as it is.
func readBDVersionLine(binary string) (string, error) {
	line, err := initRunVersion(binary, bdVersionTextFlag)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && strings.Contains(string(exitErr.Stderr), bdUnknownJSONFlag) {
		return initRunVersion(binary)
	}
	return line, err
}

// readDepVersionLine is gc's `<binary> version` read of the dependency name:
// readBDVersionLine for bd, whether binary is bd on PATH or the city's pin
// (cityBDBinary), and a plain read for any other dependency.
func readDepVersionLine(name, binary string) (string, error) {
	if name == "bd" {
		return readBDVersionLine(binary)
	}
	return initRunVersion(binary)
}

// cachedBDVersion classifies the bd executable binary ("bd" from PATH, or a
// city's absolute pin), reading its version (readBDVersionLine) at most once
// per binary fingerprint, whatever the outcome: a failed read (a hung bd that
// exhausts the probe's retry budget) is remembered too, for
// bdVersionFailureRetryAfter, so gc start's dependency check, its store
// schema probe and the supervisor's range check never each pay that budget
// again. A binary that cannot be stat'ed is read uncached. Concurrent callers
// asking about one binary share one read.
func cachedBDVersion(binary string) (bdVersionVerdict, error) {
	key, statErr := currentBDBinaryFingerprint(binary)
	if statErr != nil && key.Path == "" {
		return bdVersionVerdict{}, fmt.Errorf("bd not found: %w", statErr)
	}
	if statErr != nil {
		line, err := readBDVersionLine(binary)
		if err != nil {
			return bdVersionVerdict{}, err
		}
		return classifyBDVersionLine(line), nil
	}
	slot := bdVersionReadFor(key.Path)
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.valid && slot.fingerprint == key {
		if slot.err == nil {
			return slot.verdict, nil
		}
		if bdVersionNow().Sub(slot.readAt) < bdVersionFailureRetryAfter {
			return bdVersionVerdict{}, slot.err
		}
	}
	line, err := readBDVersionLine(binary)
	v := bdVersionVerdict{}
	if err == nil {
		v = classifyBDVersionLine(line)
	}
	slot.valid = true
	slot.fingerprint = key
	slot.verdict = v
	slot.err = err
	slot.readAt = bdVersionNow()
	return v, err
}

// bdVersionUnreadableMessage says that `bd version` did not answer and what
// gc skipped because of it. An unreadable bd is treated like an unrecognized
// one (a dev build): allowed, with a warning.
func bdVersionUnreadableMessage(err error) string {
	return fmt.Sprintf("could not read the bd version (%v); skipping the bd version range check (%s) and the beads store schema check",
		err, bdSupportedRangeText())
}

// bdVersionUnreadableFirstReport reports whether this process has not yet
// warned about an unreadable `<binary> version` for the bd executable binary
// names now, and records that it has.
func bdVersionUnreadableFirstReport(binary string) bool {
	key, _ := currentBDBinaryFingerprint(binary)
	return bdVersionNoticeFirst(&bdVersionCache.warned, fmt.Sprintf("%s|%d|%d", key.Path, key.Size, key.ModTime.UnixNano()))
}

// bdVersionRangeDoctorReport projects the verdict on binary into doctor's
// report.
func bdVersionRangeDoctorReport(v bdVersionVerdict, binary string) doctor.BDVersionRangeReport {
	rep := doctor.BDVersionRangeReport{
		Raw:       v.Raw,
		Version:   v.Version,
		Parsed:    v.Parsed,
		Supported: v.Supported(),
		Series:    v.Series,
	}
	if !rep.Supported {
		rep.Message = bdUnsupportedMessage(v)
		rep.FixHint = bdOutOfRangeFixHint(binary)
		if bdVersionGuardWarnOnly() {
			rep.GuardOverride = bdVersionGuardOverrideText()
		}
	}
	return rep
}

// newBDVersionRangeDoctorCheck returns the bd-version-range doctor check for
// the bd the city runs (cityBDBinary).
func newBDVersionRangeDoctorCheck(cityPath string) doctor.Check {
	return doctor.NewBDVersionRangeCheck(func() (doctor.BDVersionRangeReport, error) {
		binary := cityBDBinary(cityPath)
		v, err := cachedBDVersion(binary)
		if err != nil {
			return doctor.BDVersionRangeReport{}, err
		}
		rep := bdVersionRangeDoctorReport(v, binary)
		if bdRefusedForHTTPScope(v, cityPath) {
			rep.Supported = false
			rep.Message = bdHTTPFloorMessage(v, "")
			rep.FixHint = bdHTTPFloorFixHint(binary)
			if bdVersionGuardWarnOnly() {
				rep.GuardOverride = bdVersionGuardOverrideText()
			}
		}
		return rep, nil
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
// failing later in an obscure way. Like gc start, it judges the bd the city's
// stores run (cityBDBinary), not merely the first bd on the supervisor's PATH.
// GC_BD_VERSION_GUARD=warn downgrades the refusal to a warning, as it does
// for `gc start`; the supervisor reads it from its own environment, which its
// service file carries over from the `gc start` that installed it
// (supervisorServiceEnvKeys). A city that does not use bd, a bd that cannot
// be found (the beads lifecycle reports that; a pin that does not resolve is
// judged as bd on PATH, as by gc start), an unparsed version (a dev build) and
// a `bd version` that cannot be read (warned once per binary) all pass.
func supervisorCheckBDRange(cityPath, cityName string, stderr io.Writer) error {
	if !initNeedsBdTooling(cityPath) {
		return nil
	}
	binary := cityBDBinary(cityPath)
	if _, err := initLookPath(binary); err != nil {
		return nil
	}
	v, err := cachedBDVersion(binary)
	if err != nil {
		if bdVersionUnreadableFirstReport(binary) {
			fmt.Fprintf(stderr, "gc supervisor: city '%s': warning: %s\n", cityName, bdVersionUnreadableMessage(err)) //nolint:errcheck // best-effort stderr
		}
		return nil
	}
	if bdRefusedForHTTPScope(v, cityPath) {
		if bdVersionGuardWarnOnly() {
			fmt.Fprintf(stderr, "gc supervisor: city '%s': warning: %s\n", cityName, bdHTTPFloorWarning(v, binary)) //nolint:errcheck // best-effort stderr
			return nil
		}
		return errors.New(bdHTTPFloorRefusal(v, binary))
	}
	if !v.Parsed || v.Supported() {
		return nil
	}
	if bdVersionGuardWarnOnly() {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': warning: bd v%s%s is not supported: %s; continuing because %s\n", //nolint:errcheck // best-effort stderr
			cityName, v.Version, bdPinnedAt(binary), bdSupportedRangeText(), bdVersionGuardOverrideText())
		return nil
	}
	return fmt.Errorf("%s; %s", bdUnsupportedMessage(v), bdOutOfRangeFixHint(binary))
}

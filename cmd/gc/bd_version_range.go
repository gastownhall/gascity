package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/doctor"
	"golang.org/x/mod/semver"
)

// The bd CLI range this gc supports. This file is the one home of that
// policy: every check that judges bd (gc init, gc start, gc doctor and the
// supervisor's city start) classifies it here, against the bd the city's
// stores run (cityBDBinary), never an unrelated bd on PATH.
//
// The ceiling is exclusive: it is the first bd series this gc has never been
// qualified against. A prerelease counts as its release, so 1.5.0-rc.1 is
// refused and 1.4.0-rc.4 is accepted. Every message, hint and help string is
// built from these two constants, so moving the range is a change to them
// alone.
//
// gc doctor's bd-version-range check reports it; the dependency check and
// the supervisor adopt it in their own changes.
const (
	bdSupportedMin          = bdMinVersion
	bdSupportedMaxExclusive = "1.5.0"

	// bdVersionGuardEnv set to exactly "warn" downgrades an out-of-range bd
	// from a refusal to a warning (the v1.5.2 name and semantics).
	bdVersionGuardEnv = "GC_BD_VERSION_GUARD"

	// bdPinSources says where a city's bd pin comes from
	// (workspacePinnedBdBinaryOptional).
	bdPinSources = "set by workspace.env BD_BIN or PATH, or by BD_BIN in gc's environment"
)

// bdVersionVerdict classifies one `bd version` line against a range. An
// unparsed version is neither below nor above the range.
type bdVersionVerdict struct {
	Raw          string
	Version      string
	Parsed       bool
	BelowMin     bool
	AtOrAboveMax bool
	// Series is the major.minor of Version, or the floor's series for a
	// build AdmittedByProductSchema.
	Series string

	// Product is the bd-enterprise product version (`bd version --json`
	// product.version) of an Enterprise build whose line is below the
	// floor, when its product block carries bdEnterpriseProductSchema.
	Product string
	// AdmittedByProductSchema is set when that product version is
	// bdEnterpriseAdmissionMin or later: the build counts as the floor's
	// (linked) series although its line reports an older one. Version keeps
	// what the line says. See admitBDEnterpriseByProduct.
	AdmittedByProductSchema bool
	// ProductReadErr is why the product block could not be read; such a
	// build is not admitted.
	ProductReadErr string
}

// Supported reports whether the verdict allows bd. An unparsed version (a
// dev build, a calendar-versioned build) is allowed.
func (v bdVersionVerdict) Supported() bool {
	return !v.BelowMin && !v.AtOrAboveMax
}

// Describe names the judged bd for messages and doctor: "bd v1.4.0", or
// "bd-enterprise 2026.11.7.1 (admitted by product schema)".
func (v bdVersionVerdict) Describe() string {
	if v.AdmittedByProductSchema {
		return "bd-enterprise " + v.Product + " (admitted by product schema)"
	}
	return "bd v" + v.Version
}

// classifyBDVersionLine places the first line of `bd version` against the
// supported range.
func classifyBDVersionLine(line string) bdVersionVerdict {
	return classifyVersionLineInRange(line, bdSupportedMin, bdSupportedMaxExclusive)
}

// classifyVersionLineInRange parses a `<binary> version` line and places it
// against [minVersion, maxExclusive); an empty maxExclusive has no ceiling.
// Versions compare as semver release cores, so a prerelease counts as its
// release. A version that is not semver (dev, a four-part calendar version)
// is unparsed.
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

// bd-enterprise admission (PHASE3 P3-05c, OD-P3-2(a)). Every bd-enterprise
// build at schema 74/31 (release enterprise-v2026.11.7.1 and later) prints
// `bd version 1.3.4 (Enterprise 2026.11.7.1, Observer ...; ...)`: its OSS
// base is frozen on 1.3.4, so a version-only floor of 1.4.0 would refuse
// every enterprise user. Such a build is admitted as the floor's series when
// `bd version --json` declares product.schema bdEnterpriseProductSchema and
// a product.version of bdEnterpriseAdmissionMin or later. The admission only
// lifts a line below the floor (never one at or above the ceiling), and
// stores are still judged by their schema cursors, never by this version.
// Drop it when bd-enterprise stamps a supported OSS base.
const (
	bdEnterpriseProductSchema = "com.gascity.bd-enterprise.version/v1"
	bdEnterpriseAdmissionMin  = "2026.11.7.1"
	// bdEnterpriseLineMarker is in every bd-enterprise version line
	// (formatVersionLine: "bd version %s (Enterprise %s, Observer %s; %s)").
	bdEnterpriseLineMarker = "(Enterprise "
	// bdVersionJSONFlag asks `bd version` for its JSON form.
	bdVersionJSONFlag = "--json"
)

// bdVersionLineIsEnterprise reports whether a `bd version` line is a
// bd-enterprise build's.
func bdVersionLineIsEnterprise(line string) bool {
	return strings.Contains(line, bdEnterpriseLineMarker)
}

// bdNeedsProductRead reports whether verdict v of line is one the
// bd-enterprise admission may lift: an Enterprise line below the floor.
// Nothing else pays the JSON read.
func bdNeedsProductRead(v bdVersionVerdict) bool {
	return v.Parsed && v.BelowMin && !v.AtOrAboveMax && bdVersionLineIsEnterprise(v.Raw)
}

// bdVersionProduct is the product block of `bd version --json`
// (bd-enterprise cmd/bd/product_version_enterprise.go).
type bdVersionProduct struct {
	Schema  string `json:"schema"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

// parseBDVersionProduct reads the product block from `bd version --json`
// output, plain or inside BD_JSON_ENVELOPE's "data". ok is false when there
// is no product block.
func parseBDVersionProduct(out string) (product bdVersionProduct, ok bool, err error) {
	var doc struct {
		Product *bdVersionProduct `json:"product"`
		Data    *struct {
			Product *bdVersionProduct `json:"product"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		return bdVersionProduct{}, false, fmt.Errorf("parsing bd version --json: %w", err)
	}
	switch {
	case doc.Product != nil:
		return *doc.Product, true, nil
	case doc.Data != nil && doc.Data.Product != nil:
		return *doc.Data.Product, true, nil
	}
	return bdVersionProduct{}, false, nil
}

// admitBDEnterpriseByProduct applies the bd-enterprise admission to v (an
// Enterprise line below the floor, bdNeedsProductRead) given its
// `bd version --json` output and read error, against the floor minVersion.
func admitBDEnterpriseByProduct(v bdVersionVerdict, out string, readErr error, minVersion string) bdVersionVerdict {
	if readErr != nil {
		v.ProductReadErr = readErr.Error()
		return v
	}
	product, ok, err := parseBDVersionProduct(out)
	if err != nil {
		v.ProductReadErr = err.Error()
		return v
	}
	if !ok || product.Schema != bdEnterpriseProductSchema {
		return v
	}
	v.Product = product.Version
	if cmp, ok := compareDottedCalendarVersions(product.Version, bdEnterpriseAdmissionMin); !ok || cmp < 0 {
		return v
	}
	v.AdmittedByProductSchema = true
	v.BelowMin = false
	v.Series = strings.TrimPrefix(semver.MajorMinor(semver.Canonical("v"+minVersion)), "v")
	return v
}

// compareDottedCalendarVersions compares two dotted numeric versions
// (2026.11.7.1) component by component, a missing component counting as 0.
// ok is false unless both are dot-separated runs of decimal digits; no other
// calendar parsing is done.
func compareDottedCalendarVersions(a, b string) (cmp int, ok bool) {
	pa, okA := dottedNumbers(a)
	pb, okB := dottedNumbers(b)
	if !okA || !okB {
		return 0, false
	}
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			if x < y {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func dottedNumbers(s string) ([]int, bool) {
	if s == "" {
		return nil, false
	}
	parts := strings.Split(s, ".")
	nums := make([]int, 0, len(parts))
	for _, p := range parts {
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return nil, false
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		nums = append(nums, n)
	}
	return nums, true
}

// bdReleaseCore strips prerelease and build metadata from a canonical semver.
func bdReleaseCore(canonical string) string {
	core, _, _ := strings.Cut(canonical, "+")
	core, _, _ = strings.Cut(core, "-")
	return core
}

// supportedRangeText is the human statement of a supported range.
func supportedRangeText(binary, minVersion, maxExclusive string) string {
	return fmt.Sprintf("this gc supports %s >= %s and < %s", binary, minVersion, maxExclusive)
}

// bdSupportedRangeText states the supported bd range.
func bdSupportedRangeText() string {
	return supportedRangeText("bd", bdSupportedMin, bdSupportedMaxExclusive)
}

// supportedSeriesText names the release series in [minVersion, maxExclusive)
// as an install target: "1.4.x", or "1.3.x or 1.4.x". A range that crosses a
// major version is stated as a range instead.
func supportedSeriesText(minVersion, maxExclusive string) string {
	minMajor, minMinor, okMin := majorMinor(minVersion)
	maxMajor, maxMinor, okMax := majorMinor(maxExclusive)
	if !okMin || !okMax || minMajor != maxMajor || maxMinor <= minMinor {
		return fmt.Sprintf(">= %s and < %s", minVersion, maxExclusive)
	}
	series := make([]string, 0, maxMinor-minMinor)
	for minor := minMinor; minor < maxMinor; minor++ {
		series = append(series, fmt.Sprintf("%d.%d.x", minMajor, minor))
	}
	if len(series) == 1 {
		return series[0]
	}
	return strings.Join(series[:len(series)-1], ", ") + " or " + series[len(series)-1]
}

// majorMinor reads the major and minor numbers of a release version.
func majorMinor(version string) (major, minor int, ok bool) {
	mm := strings.TrimPrefix(semver.MajorMinor(semver.Canonical("v"+version)), "v")
	maj, mnr, found := strings.Cut(mm, ".")
	if !found {
		return 0, 0, false
	}
	major, errMajor := strconv.Atoi(maj)
	minor, errMinor := strconv.Atoi(mnr)
	return major, minor, errMajor == nil && errMinor == nil
}

// bdOutOfRangeMarker is in every out-of-range refusal (bdUnsupportedMessage),
// so a caller can classify one from its failure text.
const bdOutOfRangeMarker = "; this gc supports bd >= "

// bdUnsupportedMessage states an out-of-range bd and the supported range:
// "bd (found v1.3.4; this gc supports bd >= 1.4.0 and < 1.5.0)".
func bdUnsupportedMessage(v bdVersionVerdict) string {
	return fmt.Sprintf("bd (found v%s; %s)", v.Version, bdSupportedRangeText())
}

// isBDOutOfRangeMessage reports whether msg carries an out-of-range bd
// refusal.
func isBDOutOfRangeMessage(msg string) bool {
	return strings.Contains(msg, bdOutOfRangeMarker)
}

// bdOutOfRangeFixHint is the remedy for the out-of-range bd binary judged in
// v. Below the floor the operator moves up a series, which may leave stores
// that need a one-way schema migration; at or above the ceiling the
// operator moves back into the range or to a gc that supports the newer
// series. A city that pins bd (an absolute binary) needs a new pin: another
// bd on PATH would not change what it runs.
func bdOutOfRangeFixHint(v bdVersionVerdict, binary string) string {
	release := "a bd " + supportedSeriesText(bdSupportedMin, bdSupportedMaxExclusive) + " release"
	install := "install " + release
	if filepath.IsAbs(binary) {
		install = fmt.Sprintf("this city runs its pinned bd %s (%s): pin %s instead", binary, bdPinSources, release)
	}
	if v.AtOrAboveMax {
		ceiling := strings.TrimPrefix(semver.MajorMinor(semver.Canonical("v"+bdSupportedMaxExclusive)), "v")
		return fmt.Sprintf("%s, or a Gas City release that supports bd %s", install, ceiling)
	}
	return install + "; back up each store with the bd you have now first; after the upgrade gc start and gc doctor list each store that needs `bd migrate schema` (one-way)"
}

// bdPinnedAt names a pinned bd binary after its version in a warning
// (" at /opt/bd/bd"), and is empty for bd on PATH: a warning has no fix to
// name the pin in, and the operator's own `bd version` may report another bd.
func bdPinnedAt(binary string) string {
	if !filepath.IsAbs(binary) {
		return ""
	}
	return " at " + binary
}

// bdOutOfRangeError is the refusal of an out-of-range bd binary.
type bdOutOfRangeError struct {
	Verdict bdVersionVerdict
	Binary  string
}

func (e *bdOutOfRangeError) Error() string {
	return bdUnsupportedMessage(e.Verdict) + bdEnterpriseRefusalNote(e.Verdict) + "; " + bdOutOfRangeFixHint(e.Verdict, e.Binary)
}

// bdEnterpriseRefusalNote says why a refused bd-enterprise build was not
// admitted by its product schema, when gc looked.
func bdEnterpriseRefusalNote(v bdVersionVerdict) string {
	switch {
	case v.ProductReadErr != "":
		return fmt.Sprintf(" (could not read its bd-enterprise product version: %s)", v.ProductReadErr)
	case v.Product != "":
		return fmt.Sprintf(" (bd-enterprise %s predates %s, the first build this gc admits)", v.Product, bdEnterpriseAdmissionMin)
	}
	return ""
}

// bdVersionGuardWarnOnly reports whether the operator downgraded the range
// guard to a warning. Only the exact value "warn" does: any other non-empty
// value (" warn", "WARN", "off") leaves the guard on, and gc says so once per
// process and value (through warn), so a near-miss spelling is not silently
// ignored.
func bdVersionGuardWarnOnly(warn func(string)) bool {
	v := os.Getenv(bdVersionGuardEnv)
	if v == "warn" {
		return true
	}
	if v != "" && bdVersionNoticeFirst("guard|"+v) {
		warn(fmt.Sprintf("%s=%q is not recognized and is ignored; only %s relaxes the bd version guard",
			bdVersionGuardEnv, v, bdVersionGuardOverrideText()))
	}
	return false
}

// bdVersionGuardWarn prints a bd version policy warning. Tests replace it.
var bdVersionGuardWarn = func(msg string) {
	fmt.Fprintf(os.Stderr, "gc: warning: %s\n", msg) //nolint:errcheck // best-effort stderr
}

func bdVersionGuardOverrideText() string {
	return bdVersionGuardEnv + "=warn"
}

// cityBDBinary names the bd executable a city's bead stores run: the city's
// pin (workspacePinnedBdBinaryOptional), or "bd" from PATH when nothing pins
// one. A pin that does not resolve is left to the store commands, which
// refuse it with the reason; the range check then judges bd on PATH.
func cityBDBinary(cityPath string) string {
	pinned, err := workspacePinnedBdBinaryOptional(cityPath)
	if err != nil || !filepath.IsAbs(strings.TrimSpace(pinned)) {
		return "bd"
	}
	return strings.TrimSpace(pinned)
}

// bdVersionFingerprint identifies the bd executable at path, symlinks
// resolved: the bd inventory trust cache's bdBinaryID, so a replaced binary
// (`brew upgrade beads`, a new pin) is a new question without running bd.
// Tests replace it.
var bdVersionFingerprint = statBdBinary

// errBDNotFound is returned when the bd executable cannot be found.
var errBDNotFound = errors.New("bd not found")

// currentBDBinaryFingerprint finds the bd executable binary ("bd" from PATH,
// or a city's absolute pin) and identifies it. path is empty when binary was
// not found; err is non-nil when it was found but could not be identified.
func currentBDBinaryFingerprint(binary string) (path string, id bdBinaryID, err error) {
	path, err = initLookPath(binary)
	if err != nil {
		return "", bdBinaryID{}, fmt.Errorf("%w: %w", errBDNotFound, err)
	}
	id, err = bdVersionFingerprint(path)
	return path, id, err
}

// bdVersionFailureRetryAfter is how long a failed `bd version` read is
// remembered for an unchanged binary. A short-lived command reads bd at most
// once; a long-lived supervisor retries a hung or failing bd no more often
// than this, rather than stalling every city start on the probe's retry
// budget. A changed binary is read again at once.
var bdVersionFailureRetryAfter = 10 * time.Minute

// bdVersionNow is time.Now; tests replace it.
var bdVersionNow = time.Now

// bdVersionRead is the remembered version read of one bd executable.
type bdVersionRead struct {
	// mu is held across the read, so concurrent callers asking about the
	// same binary share one read.
	mu      sync.Mutex
	valid   bool
	id      bdBinaryID
	bounds  [2]string
	verdict bdVersionVerdict
	err     error
	readAt  time.Time
}

// bdVersionCache holds one read per bd executable, keyed by its resolved
// path, so cities that pin different bds keep their own verdicts and never
// evict each other's. It also remembers the notices gc gives once per
// process.
var bdVersionCache struct {
	mu      sync.Mutex
	reads   map[string]*bdVersionRead
	notices map[string]bool
}

func resetBDVersionCache() {
	bdVersionCache.mu.Lock()
	defer bdVersionCache.mu.Unlock()
	bdVersionCache.reads = nil
	bdVersionCache.notices = nil
}

// bdVersionNoticeFirst reports whether this process has not yet given the
// notice key, and records that it has.
func bdVersionNoticeFirst(key string) bool {
	bdVersionCache.mu.Lock()
	defer bdVersionCache.mu.Unlock()
	if bdVersionCache.notices == nil {
		bdVersionCache.notices = map[string]bool{}
	}
	if bdVersionCache.notices[key] {
		return false
	}
	bdVersionCache.notices[key] = true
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
// (BD_JSON, or `json: true` in a bd config), and JSON classifies as no
// version. Every bd 1.x defines --json as a root flag; readBDVersionLine
// reads an older bd that refuses the flag without it.
const bdVersionTextFlag = "--json=false"

// bdUnknownJSONFlag is in the error a bd without a root --json prints for
// bdVersionTextFlag (cobra's unknown-flag error).
const bdUnknownJSONFlag = "unknown flag: --json"

// bdVersionRun runs `<binary> version` with flags and returns its output,
// trimmed. Tests replace it.
var bdVersionRun = runVersionProbeOutput

// readBDVersionLine reads the first line of `<binary> version --json=false`
// (bdVersionTextFlag). A bd that refuses the flag (bdUnknownJSONFlag) is
// read again without it, so the range checks still see its version and
// refuse it. Any other failure is returned as it is.
func readBDVersionLine(binary string) (string, error) {
	out, err := bdVersionRun(binary, bdVersionTextFlag)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && strings.Contains(string(exitErr.Stderr), bdUnknownJSONFlag) {
		out, err = bdVersionRun(binary)
	}
	if err != nil {
		return "", err
	}
	return strings.SplitN(out, "\n", 2)[0], nil
}

// readAndClassifyBD reads the version line of the bd executable binary and
// places it against [minVersion, maxExclusive). An Enterprise line below
// the floor (bdNeedsProductRead) is read again as JSON for the
// bd-enterprise admission; a failure of that read refuses the build and is
// recorded in the verdict (ProductReadErr), never as the read's error, which
// would skip the check.
func readAndClassifyBD(binary, minVersion, maxExclusive string) (bdVersionVerdict, error) {
	line, err := readBDVersionLine(binary)
	if err != nil {
		return bdVersionVerdict{}, err
	}
	v := classifyVersionLineInRange(line, minVersion, maxExclusive)
	if bdNeedsProductRead(v) {
		out, readErr := bdVersionRun(binary, bdVersionJSONFlag)
		v = admitBDEnterpriseByProduct(v, out, readErr, minVersion)
	}
	return v, nil
}

// cachedBDVersion classifies the bd executable binary ("bd" from PATH, or a
// city's absolute pin), reading its version (readBDVersionLine) at most once
// per binary identity, whatever the outcome: a failed read (a hung bd that
// exhausts the probe's retry budget) is remembered too, for
// bdVersionFailureRetryAfter. A binary that is found but cannot be
// identified is read uncached. Concurrent callers asking about one binary
// share one read. A bd that cannot be found is errBDNotFound.
func cachedBDVersion(binary string) (bdVersionVerdict, error) {
	return cachedBDVersionInRange(binary, bdSupportedMin, bdSupportedMaxExclusive)
}

// cachedBDVersionInRange is cachedBDVersion against [minVersion,
// maxExclusive). The bd-enterprise admission is part of the cached verdict:
// its JSON read shares the slot's single flight, and a failed product read
// is remembered like a failed version read. A slot read against other
// bounds is read again.
func cachedBDVersionInRange(binary, minVersion, maxExclusive string) (bdVersionVerdict, error) {
	path, id, err := currentBDBinaryFingerprint(binary)
	if path == "" {
		return bdVersionVerdict{}, err
	}
	if err != nil {
		return readAndClassifyBD(binary, minVersion, maxExclusive)
	}
	bounds := [2]string{minVersion, maxExclusive}
	slot := bdVersionReadFor(id.Path)
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.valid && slot.id == id && slot.bounds == bounds {
		if slot.err == nil && slot.verdict.ProductReadErr == "" {
			return slot.verdict, nil
		}
		if bdVersionNow().Sub(slot.readAt) < bdVersionFailureRetryAfter {
			return slot.verdict, slot.err
		}
	}
	v, err := readAndClassifyBD(binary, minVersion, maxExclusive)
	slot.valid = true
	slot.id = id
	slot.bounds = bounds
	slot.verdict = v
	slot.err = err
	slot.readAt = bdVersionNow()
	return v, err
}

// bdVersionNoticeKey names one notice about the bd executable binary as it
// is now, so a replaced binary is warned about afresh.
func bdVersionNoticeKey(kind, binary string) string {
	path, id, err := currentBDBinaryFingerprint(binary)
	if err != nil {
		return kind + "|" + binary + "|" + path
	}
	return fmt.Sprintf("%s|%s|%d|%d|%d|%d|%d", kind, id.Path, id.Dev, id.Ino, id.Size, id.MTime, id.CTime)
}

// judgeBDVersion applies the bd version policy to the bd executable binary
// ("bd" from PATH, or the city's pin from cityBDBinary). It returns a
// *bdOutOfRangeError when bd is outside the supported range, and nil when
// bd may run. warn receives each notice once per binary identity:
//   - a `bd version` that cannot be read is allowed, like an unparsed one;
//   - an unparsed version (dev, a calendar-versioned build) is allowed;
//   - an out-of-range bd is allowed under GC_BD_VERSION_GUARD=warn.
//
// A bd that cannot be found is nil with no notice: the caller reports a
// missing bd itself.
func judgeBDVersion(binary string, warn func(string)) error {
	return judgeBDVersionInRange(binary, bdSupportedMin, bdSupportedMaxExclusive, warn)
}

// judgeBDVersionInRange is judgeBDVersion against [minVersion,
// maxExclusive). The messages state the supported range constants.
func judgeBDVersionInRange(binary, minVersion, maxExclusive string, warn func(string)) error {
	v, err := cachedBDVersionInRange(binary, minVersion, maxExclusive)
	switch {
	case errors.Is(err, errBDNotFound):
		return nil
	case err != nil:
		if bdVersionNoticeFirst(bdVersionNoticeKey("unreadable", binary)) {
			warn(fmt.Sprintf("could not read the bd version%s (%v); skipping the bd version range check (%s)",
				bdPinnedAt(binary), err, bdSupportedRangeText()))
		}
		return nil
	case !v.Parsed:
		if bdVersionNoticeFirst(bdVersionNoticeKey("unparsed", binary)) {
			warn(fmt.Sprintf("bd version %q%s is not a release version; skipping the bd version range check (%s)",
				v.Raw, bdPinnedAt(binary), bdSupportedRangeText()))
		}
		return nil
	case v.Supported():
		return nil
	}
	if bdVersionGuardWarnOnly(warn) {
		if bdVersionNoticeFirst(bdVersionNoticeKey("override", binary)) {
			warn(fmt.Sprintf("bd v%s%s is not supported (%s); continuing because %s",
				v.Version, bdPinnedAt(binary), bdSupportedRangeText(), bdVersionGuardOverrideText()))
		}
		return nil
	}
	return &bdOutOfRangeError{Verdict: v, Binary: binary}
}

// bdVersionRangeDoctorReport projects the verdict on the bd executable binary
// into doctor's report. The message and fix are the refusal gc init and gc
// start give, so the doctor row and the refusal never disagree.
func bdVersionRangeDoctorReport(v bdVersionVerdict, binary string) doctor.BDVersionRangeReport {
	rep := doctor.BDVersionRangeReport{
		Raw:       v.Raw,
		Version:   v.Version,
		Parsed:    v.Parsed,
		Supported: v.Supported(),
		Series:    v.Series,
	}
	if rep.Parsed && !rep.Supported {
		rep.Message = bdUnsupportedMessage(v)
		rep.FixHint = bdOutOfRangeFixHint(v, binary)
		if bdVersionGuardWarnOnly(bdVersionGuardWarn) {
			rep.GuardOverride = bdVersionGuardOverrideText()
		}
	}
	return rep
}

// newBDVersionRangeDoctorCheck returns the bd-version-range doctor check for
// the bd the city's stores run (cityBDBinary), read through the shared
// per-binary cache.
func newBDVersionRangeDoctorCheck(cityPath string) doctor.Check {
	return doctor.NewBDVersionRangeCheck(func() (doctor.BDVersionRangeReport, error) {
		binary := cityBDBinary(cityPath)
		v, err := cachedBDVersion(binary)
		if err != nil {
			return doctor.BDVersionRangeReport{}, err
		}
		return bdVersionRangeDoctorReport(v, binary), nil
	})
}

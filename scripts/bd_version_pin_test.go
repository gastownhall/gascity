package scripts_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/deps"
)

// TestBDVersionPins keeps every independently-edited bd version anchor in
// lockstep, the same way TestDoltVersionPins does for Dolt. Before this test the
// bd floors drifted apart: deps.env BD_VERSION, the init hard-dependency floor
// bdMinVersion, the ready-projection feature floor bdReadyProjectionMinVersion,
// the bd_compatibility config enum, and the install-bd-archive.sh SHA table were
// all hand-edited with no cross-check, so a regression like #3135 (a 1.0.5 flag
// emitted ahead of the pinned 1.0.4 floor) could merge green. This test makes
// deps.env the single source of truth and fails loudly the moment an anchor
// moves without the others.
func TestBDVersionPins(t *testing.T) {
	root := repoRoot(t)
	env := readDotenv(t, filepath.Join(root, "deps.env"))

	bdVersion := env["BD_VERSION"]         // installable default (v-prefixed release tag)
	bdPrev := env["BD_PREV_VERSION"]       // min-supported matrix cell (downloadable)
	bdCurrent := env["BD_CURRENT_VERSION"] // bleeding-edge matrix cell (built from source)
	bdCurrentRef := env["BD_CURRENT_REF"]  // beads commit the current cell builds from

	if bdVersion == "" {
		t.Fatal("deps.env missing BD_VERSION")
	}
	if bdPrev == "" {
		t.Fatal("deps.env missing BD_PREV_VERSION (the minimum-supported contract-matrix cell)")
	}
	if bdCurrent == "" {
		t.Fatal("deps.env missing BD_CURRENT_VERSION (the bleeding-edge contract-matrix cell)")
	}

	// The current cell is built from a pinned beads commit, which need not be a
	// tagged release. A non-deterministic ref (branch name, short SHA) would make
	// the cell irreproducible; require a full 40-char commit SHA.
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(bdCurrentRef) {
		t.Fatalf("deps.env BD_CURRENT_REF = %q, want a full 40-char gastownhall/beads commit SHA", bdCurrentRef)
	}
	if !regexp.MustCompile(`^v?\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`).MatchString(bdCurrent) {
		t.Fatalf("deps.env BD_CURRENT_VERSION = %q, want a semver token", bdCurrent)
	}
	// The native Go store, the bleeding-edge contract-matrix cell, and the
	// source-built agent image must all use the same upstream beads. A drift here
	// can pair one schema catalog with another version's write behavior.
	//
	// The pin takes one of two shapes and both are checked, because upstream
	// alternates between them: a pseudo-version, whose embedded 12-char commit
	// must be BD_CURRENT_REF; or an exact release/prerelease tag, which must be
	// BD_CURRENT_VERSION verbatim (BD_CURRENT_REF is then that tag's commit, which
	// only the network could confirm -- the same trust boundary the pseudo-version
	// form already had for its timestamp).
	goMod := readFile(t, root, "go.mod")
	goModMatch := regexp.MustCompile(`(?m)^\s*github\.com/steveyegge/beads\s+(v\S+)\s*$`).FindStringSubmatch(goMod)
	if goModMatch == nil {
		t.Fatal("go.mod missing a version pin for github.com/steveyegge/beads")
	}
	goModPin := goModMatch[1]
	if pseudo := regexp.MustCompile(`-([0-9a-f]{12})$`).FindStringSubmatch(goModPin); pseudo != nil {
		if got, want := pseudo[1], bdCurrentRef[:12]; got != want {
			t.Fatalf("go.mod beads pseudo-version commit = %q, want BD_CURRENT_REF prefix %q", got, want)
		}
	} else if goModPin != bdCurrent {
		t.Fatalf("go.mod pins github.com/steveyegge/beads to the tag %q but deps.env BD_CURRENT_VERSION = %q; a tag pin must name the same release the current matrix cell builds",
			goModPin, bdCurrent)
	}
	// The integration suite installs bd from whatever go.mod names and pins the
	// expected version in its own literal, so a bump that misses that literal
	// leaves the suite asserting a version nobody ships. It lives in the
	// `rest-full` shard, which is gated on `push` — so on a PR nothing catches
	// the drift and the failure lands after merge, which is exactly how
	// v1.3.0-rc.2 stayed stale there (tracker ga-rnwg5u). Assert it here,
	// against the same go.mod pin the block above ties to deps.env. This test
	// reaches PR-time CI through //scripts:scripts_test in the required Bazel
	// lane, so drift fails before merge rather than after.
	const integrationPinFile = "test/integration/integration_test.go"
	integrationPin := extractGoStringConst(t, root, integrationPinFile, "wantPinnedBeadsModuleVersion")
	if integrationPin == "" {
		t.Fatalf("%s missing the wantPinnedBeadsModuleVersion const; it is the integration suite's beads pin anchor", integrationPinFile)
	}
	if integrationPin != goModPin {
		t.Fatalf("%s pins wantPinnedBeadsModuleVersion = %q but go.mod pins github.com/steveyegge/beads to %q; the integration suite installs bd from go.mod, so the two must name the same version",
			integrationPinFile, integrationPin, goModPin)
	}

	dockerfile := readFile(t, root, "contrib/k8s/Dockerfile.agent")
	if !strings.Contains(dockerfile, "ARG BD_SOURCE_REF="+bdCurrentRef) {
		t.Fatalf("contrib/k8s/Dockerfile.agent BD_SOURCE_REF must equal deps.env BD_CURRENT_REF (%s)", bdCurrentRef)
	}
	if !strings.Contains(dockerfile, "ARG BD_BUILD="+bdCurrentRef[:10]) {
		t.Fatalf("contrib/k8s/Dockerfile.agent BD_BUILD must equal the first 10 characters of BD_CURRENT_REF (%s)", bdCurrentRef[:10])
	}

	// Anchor roles, kept as distinct contracts so a promotion cannot quietly
	// collapse them:
	//   BD_PREV_VERSION -- the minimum-supported bd (the matrix floor cell).
	//   BD_VERSION      -- the installable default; must be >= the floor.
	// The init hard-dependency floor (bdMinVersion) is the minimum-supported
	// version restated as a Go constant, so it must track BD_PREV_VERSION, not
	// BD_VERSION. Tying it to BD_VERSION would drag the hard floor up the moment
	// BD_VERSION is promoted (e.g. -> v1.0.5) and drop support for the
	// min-supported matrix cell these contract tests exist to keep green.
	bdMin := extractGoStringConst(t, root, "cmd/gc/init_provider_readiness.go", "bdMinVersion")
	if bdMin != strings.TrimPrefix(bdPrev, "v") {
		t.Fatalf("bdMinVersion = %q but deps.env BD_PREV_VERSION = %q (want %q); the init hard floor is the minimum-supported bd and must track BD_PREV_VERSION, not BD_VERSION",
			bdMin, bdPrev, strings.TrimPrefix(bdPrev, "v"))
	}
	// The supported range's ceiling (bdSupportedMaxExclusive) is the first bd
	// series this gc has not been qualified against: the series it links plus
	// one minor. Read the linked series from go.mod's beads pin, so the next
	// series bump cannot forget the guard (PHASE3 §3.1 CI tie).
	ceiling := extractGoStringConst(t, root, "cmd/gc/bd_version_range.go", "bdSupportedMaxExclusive")
	if ceiling == "" {
		t.Fatal("cmd/gc/bd_version_range.go missing bdSupportedMaxExclusive const")
	}
	if err := checkBDRangeCeiling(ceiling, goModPin, bdCurrent); err != nil {
		t.Fatal(err)
	}
	// The installable default may move ahead of the floor but never behind it.
	if deps.CompareVersions(bdVersion, bdPrev) < 0 {
		t.Fatalf("deps.env BD_VERSION = %q is older than BD_PREV_VERSION = %q; the installable default must be at least the minimum-supported version",
			bdVersion, bdPrev)
	}

	// The init floor is what makes ReleaseIfCurrent's typed refusal safe:
	// ReleaseIfCurrent has no path without bd's conditional-release flags
	// (beads#5008), so every supported bd must carry them. bd 1.2.2
	// re-released the 1.1.2 code, so the first tested release with the flags
	// is 1.3.0, and the floor may not drop below it. The typed refusal names
	// the same const.
	condReleaseFloor := extractGoStringConst(t, root, "internal/beads/bdstore_conditional_release.go", "BdConditionalReleaseMinVersion")
	if condReleaseFloor == "" {
		t.Fatal("internal/beads/bdstore_conditional_release.go missing BdConditionalReleaseMinVersion const")
	}
	if deps.CompareVersions(bdMin, condReleaseFloor) < 0 {
		t.Fatalf("bdMinVersion (%q) is below BdConditionalReleaseMinVersion (%q); a supported bd would hit ReleaseIfCurrent's old-bd refusal and release no stale assignment",
			bdMin, condReleaseFloor)
	}

	// The ready-projection feature floor (#3135's regressing surface) must
	// exist, and every supported bd must satisfy it, so the runtime gate in
	// bdstore_ready_projection.go only ever refuses an unsupported bd. A floor
	// above bdMinVersion would refuse the ready projection on the
	// minimum-supported matrix cell, the #3135 failure mode; a floor above the
	// newest matrix cell would refuse every supported bd.
	readyFloor := extractGoStringConst(t, root, "internal/beads/bdstore_ready_projection.go", "bdReadyProjectionMinVersion")
	if readyFloor == "" {
		t.Fatal("internal/beads/bdstore_ready_projection.go missing bdReadyProjectionMinVersion const")
	}
	if deps.CompareVersions(readyFloor, bdMin) > 0 {
		t.Fatalf("bdReadyProjectionMinVersion (%q) is newer than bdMinVersion (%q); the minimum-supported bd could not serve the ready projection", readyFloor, bdMin)
	}
	if deps.CompareVersions(readyFloor, bdCurrent) > 0 {
		t.Fatalf("bdReadyProjectionMinVersion (%q) is newer than deps.env BD_CURRENT_VERSION (%q); no supported bd could serve the ready projection", readyFloor, bdCurrent)
	}

	// The fresh provider-owned floor is the third anchor: a scope initialized
	// through bd's persisted ownership/transport contract needs a bd that has
	// it. It may equal the init floor (both are 1.4.0 today) but never sit
	// below it, and it must be reachable -- no supported bd could satisfy a
	// floor above the newest matrix cell, so a fresh `gc init` would refuse on
	// every cell. deps.CompareVersions strips prerelease identifiers, so a
	// v1.3.0-rc.N cell compares equal to the 1.3.0 floor rather than below it.
	freshProviderFloor := extractGoStringConst(t, root, "cmd/gc/init_provider_readiness.go", "bdFreshProviderMinVersion")
	if freshProviderFloor == "" {
		t.Fatal("cmd/gc/init_provider_readiness.go missing bdFreshProviderMinVersion const")
	}
	if deps.CompareVersions(freshProviderFloor, bdMin) < 0 {
		t.Fatalf("bdFreshProviderMinVersion (%q) is below bdMinVersion (%q); the init floor already refuses every bd it would admit", freshProviderFloor, bdMin)
	}
	if deps.CompareVersions(freshProviderFloor, bdCurrent) > 0 {
		t.Fatalf("bdFreshProviderMinVersion (%q) is newer than deps.env BD_CURRENT_VERSION (%q); no supported bd could initialize a fresh provider-owned scope",
			freshProviderFloor, bdCurrent)
	}

	// The bd_compatibility config enum selects which bd CLI semantics gc relies
	// on (bd-1.0.4 history-backed ready vs bd-1.0.5 ready flags). It is a
	// behavior selector, not a support floor, so neither its members nor its
	// default track the init floor. The ready-projection floor must still be
	// one of its members.
	cfg := readFile(t, root, "internal/config/config.go")
	if member := "enum=bd-" + readyFloor; !strings.Contains(cfg, member) {
		t.Fatalf("internal/config/config.go bd_compatibility enum missing %q (ready floor %s)", member, readyFloor)
	}

	// The bd pack's doctor check restates the init floor so `gc doctor` refuses
	// the same bd that `gc init`/`gc start` refuse.
	if doctor := readFile(t, root, "examples/bd/doctor/check-bd/run.sh"); !strings.Contains(doctor, `required="`+bdMin+`"`) {
		t.Fatalf("examples/bd/doctor/check-bd/run.sh does not pin required=%q (bdMinVersion)", bdMin)
	}

	// Every released bd that the required CI paths install from a tarball must
	// carry a pinned SHA for every os/arch, never the API fallback. That is both
	// the minimum-supported cell (BD_PREV_VERSION) and the installable default
	// (BD_VERSION): they are the same value today but may diverge on a promotion,
	// and main CI installs BD_VERSION directly. Deduplicate when they are equal.
	install := readFile(t, root, ".github/scripts/install-bd-archive.sh")
	requiredReleases := []string{bdPrev}
	if bdVersion != bdPrev {
		requiredReleases = append(requiredReleases, bdVersion)
	}
	for _, release := range requiredReleases {
		for _, tuple := range []string{"linux_amd64", "linux_arm64", "darwin_amd64", "darwin_arm64"} {
			want := release + ":" + tuple
			if !strings.Contains(install, want) {
				t.Fatalf(".github/scripts/install-bd-archive.sh missing SHA pin %q; %s cannot install on the required path without it", want, release)
			}
		}
	}

	// Every workflow that pins BD_VERSION must pin the same value as deps.env, so a
	// bump in one place cannot leave a stale matrix cell behind. Validate every
	// assignment in both .yml and .yaml workflows: a file-level presence check
	// would let a stale pin ride along beside a correct one.
	assertWorkflowPins(t, root, "BD_VERSION", bdVersion)

	// The devcontainer README restates the installed version in prose, which
	// makes it an anchor like any other -- and it was the only one no test read,
	// so it sat at v1.0.4 through the promotion to v1.1.0. A doc anchor nothing
	// asserts is how the next bump goes half-applied.
	assertDocPinAnchor(t, root, ".devcontainer/README.md", "BD_VERSION", bdVersion)

	// The fresh-init floor is the one an operator meets as a typed refusal from
	// `gc init`, so the design note that explains it is an anchor too. It went
	// stale once already -- the note said proxied was the default "on bd >=
	// 1.3.0" while the code refused outright below it.
	assertDocStatesVersion(t, root, "engdocs/design/beads-proxied-local-default.md",
		"bd ≥ "+freshProviderFloor, "the fresh provider-owned init floor")
}

// pseudoVersionRE matches a Go pseudo-version's timestamp-and-commit tail.
var pseudoVersionRE = regexp.MustCompile(`\d{14}-[0-9a-f]{12}$`)

// linkedBDSeries is the major.minor of the beads release gc links: go.mod's
// beads pin, or deps.env BD_CURRENT_VERSION when the pin is a pseudo-version
// (whose base version names the release before the commit, not its series).
func linkedBDSeries(goModPin, bdCurrent string) (major, minor int, err error) {
	version := goModPin
	if pseudoVersionRE.MatchString(goModPin) {
		version = bdCurrent
	}
	m := regexp.MustCompile(`^v?(\d+)\.(\d+)\.\d+`).FindStringSubmatch(version)
	if m == nil {
		return 0, 0, fmt.Errorf("cannot read a release series from %q (go.mod beads %q, BD_CURRENT_VERSION %q)", version, goModPin, bdCurrent)
	}
	major, _ = strconv.Atoi(m[1])
	minor, _ = strconv.Atoi(m[2])
	return major, minor, nil
}

// checkBDRangeCeiling reports whether ceiling, the supported bd range's
// exclusive ceiling, is the linked series plus one minor.
func checkBDRangeCeiling(ceiling, goModPin, bdCurrent string) error {
	major, minor, err := linkedBDSeries(goModPin, bdCurrent)
	if err != nil {
		return err
	}
	if want := fmt.Sprintf("%d.%d.0", major, minor+1); ceiling != want {
		return fmt.Errorf("bdSupportedMaxExclusive = %q but gc links beads %d.%d (go.mod %s), so the supported bd range must end at %q: the ceiling is the first series this gc has not been qualified against; move it with the link",
			ceiling, major, minor, goModPin, want)
	}
	return nil
}

// TestCheckBDRangeCeiling pins the ceiling tie on a mismatched constant as
// well as a matching one, for both shapes of go.mod's beads pin.
func TestCheckBDRangeCeiling(t *testing.T) {
	for _, tt := range []struct {
		ceiling, goModPin, bdCurrent string
		wantErr                      bool
	}{
		{ceiling: "1.5.0", goModPin: "v1.4.0", bdCurrent: "v1.4.0"},
		{ceiling: "1.5.0", goModPin: "v1.4.3", bdCurrent: "v1.4.3"},
		{ceiling: "1.5.0", goModPin: "v1.4.0-rc.4", bdCurrent: "v1.4.0-rc.4"},
		// A pseudo-version's base is the previous release; the series is
		// BD_CURRENT_VERSION's.
		{ceiling: "1.5.0", goModPin: "v1.3.5-0.20261210120000-98652e20e06d", bdCurrent: "v1.4.0-rc.4"},
		{ceiling: "1.5.0", goModPin: "v1.3.4", bdCurrent: "v1.3.4", wantErr: true},
		{ceiling: "1.6.0", goModPin: "v1.4.0", bdCurrent: "v1.4.0", wantErr: true},
		{ceiling: "1.4.0", goModPin: "v1.4.0", bdCurrent: "v1.4.0", wantErr: true},
		{ceiling: "1.5.0", goModPin: "v1.5.0", bdCurrent: "v1.5.0", wantErr: true},
		{ceiling: "1.5.0", goModPin: "v1.3.5-0.20261210120000-98652e20e06d", bdCurrent: "garbage", wantErr: true},
		// The beads 1.5 link: the ceiling moves to 1.6.0 with it.
		{ceiling: "1.6.0", goModPin: "v1.5.0", bdCurrent: "v1.5.0"},
		{ceiling: "1.6.0", goModPin: "v1.5.0-rc.1", bdCurrent: "v1.5.0-rc.1"},
		{ceiling: "1.6.0", goModPin: "v1.3.1-0.20261227074340-47964734fc0a", bdCurrent: "v1.5.0-rc.1"},
		{ceiling: "1.5.0", goModPin: "v1.5.0-rc.1", bdCurrent: "v1.5.0-rc.1", wantErr: true},
		{ceiling: "1.5.0", goModPin: "v1.3.1-0.20261227074340-47964734fc0a", bdCurrent: "v1.5.0-rc.1", wantErr: true},
		{ceiling: "1.7.0", goModPin: "v1.3.1-0.20261227074340-47964734fc0a", bdCurrent: "v1.5.0-rc.1", wantErr: true},
	} {
		err := checkBDRangeCeiling(tt.ceiling, tt.goModPin, tt.bdCurrent)
		if (err != nil) != tt.wantErr {
			t.Errorf("checkBDRangeCeiling(%q, %q, %q) = %v, want error=%t", tt.ceiling, tt.goModPin, tt.bdCurrent, err, tt.wantErr)
		}
	}
}

// assertDocStatesVersion fails when a doc no longer restates a version floor in
// prose. Unlike assertDocPinAnchor it matches a literal phrase rather than a
// deps.env restatement, because this floor is a Go const, not a deps.env key.
func assertDocStatesVersion(t *testing.T, root, rel, phrase, what string) {
	t.Helper()
	if !strings.Contains(readFile(t, root, rel), phrase) {
		t.Errorf("%s no longer states %s as %q; update the doc or move this assertion with it", rel, what, phrase)
	}
}

// assertDocPinAnchor fails when a doc restates a deps.env pin as
// "`KEY` from `deps.env` (currently VALUE)" and VALUE has drifted. The phrasing
// is the contract: prose that names the variable without restating the value is
// not an anchor and is not matched, so a doc can always opt out by dropping the
// parenthetical rather than by going stale.
func assertDocPinAnchor(t *testing.T, root, rel, key, want string) {
	t.Helper()
	re := regexp.MustCompile("`" + regexp.QuoteMeta(key) + "` from `deps\\.env` \\(currently ([^)]+)\\)")
	m := re.FindStringSubmatch(readFile(t, root, rel))
	if m == nil {
		t.Fatalf("%s no longer restates %s as \"`%s` from `deps.env` (currently <value>)\"; either restore that phrasing or drop this assertion with the anchor", rel, key, key)
	}
	if got := strings.TrimSpace(m[1]); got != want {
		t.Errorf("%s says %s is currently %q, want %q (deps.env)", rel, key, got, want)
	}
}

// TestScanPinAssignments proves the workflow pin scanner catches the partial
// drift a file-level presence check missed: a stale BD_VERSION sharing a file
// with a correct one is still reported with its line, while a
// `${{ env.BD_VERSION }}` reference is not treated as an assignment.
func TestScanPinAssignments(t *testing.T) {
	const fixture = `env:
  BD_VERSION: "v1.0.4"
  DOLT_VERSION: "2.1.7"
jobs:
  stale:
    env:
      BD_VERSION: "v1.0.3"
    steps:
      - with:
          bd-version: ${{ env.BD_VERSION }}
`
	got := scanPinAssignments("BD_VERSION", fixture)
	want := []pinAssignment{
		{line: 2, value: "v1.0.4"},
		{line: 7, value: "v1.0.3"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("scanPinAssignments(BD_VERSION) = %+v, want %+v", got, want)
	}
}

// readDotenv parses simple KEY=VALUE lines, ignoring comments and blanks.
func readDotenv(t *testing.T, path string) map[string]string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}

func readFile(t *testing.T, root, rel string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(content)
}

// extractGoStringConst returns the value of a `name = "..."` Go string constant,
// or "" if the file does not declare it. The pattern is anchored to a real
// declaration form -- the identifier must start a line, optionally preceded by
// indentation and the `const` keyword -- so a comment or prose example naming the
// same identifier above the real const cannot be matched first.
func extractGoStringConst(t *testing.T, root, rel, name string) string {
	t.Helper()
	re := regexp.MustCompile(`(?m)^\s*(?:const\s+)?` + regexp.QuoteMeta(name) + `\s*=\s*"([^"]+)"`)
	m := re.FindStringSubmatch(readFile(t, root, rel))
	if m == nil {
		return ""
	}
	return m[1]
}

// pinAssignment is a single `KEY: value` mapping entry found in a workflow file,
// carrying its 1-based line number for diagnostics.
type pinAssignment struct {
	line  int
	value string
}

// scanPinAssignments returns every `key: value` assignment in content. It matches
// only a mapping key -- optional indentation, the exact key, then a colon -- so a
// reference such as `bd-version: ${{ env.BD_VERSION }}` is not mistaken for an
// assignment of BD_VERSION. Surrounding quotes and any trailing comment are
// stripped from the captured value.
func scanPinAssignments(key, content string) []pinAssignment {
	re := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(key) + `:\s*["']?([^"'\s#]+)["']?`)
	var out []pinAssignment
	for i, line := range strings.Split(content, "\n") {
		if m := re.FindStringSubmatch(line); m != nil {
			out = append(out, pinAssignment{line: i + 1, value: m[1]})
		}
	}
	return out
}

// assertWorkflowPins fails for every workflow assignment of key whose value is not
// want, scanning both .yml and .yaml workflows and reporting each offending file
// and line. Validating every assignment -- not just file-level presence -- catches
// a file that mixes a correct pin with a stale one, and reporting via t.Errorf
// rather than t.Fatalf surfaces all stale pins in a single run.
func assertWorkflowPins(t *testing.T, root, key, want string) {
	t.Helper()
	dir := filepath.Join(root, ".github", "workflows")
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if ext := filepath.Ext(path); ext != ".yml" && ext != ".yaml" {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		for _, a := range scanPinAssignments(key, string(content)) {
			if a.value != want {
				t.Errorf("%s:%d pins %s to %q, want %q (deps.env)", rel, a.line, key, a.value, want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk workflows: %v", err)
	}
}

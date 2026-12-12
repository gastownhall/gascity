package scripts_test

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestConversationLaneTargetsRunEachTestOnce guards the split of
// //test/conversationlane's suite in the integration build
// (test/conversationlane/BUILD.bazel): INTEGRATION_SOLO_TESTS maps a target
// to the top-level tests it runs (a regular expression over their names, so
// every X12 test shares one process and the off baselines it learns), and
// INTEGRATION_SOLO_SPLIT_TESTS splits a top-level test by first-level
// subtest, one target per named subtest and one ("") for the rest.
// conversationlane_test skips all of them and keeps everything else (X6,
// the CLI inline pass, and any test added later). Each seam would quietly
// drop a test from the gating lane or run it twice:
//
//   - every declared top-level test runs in exactly one target;
//   - every entry matches a test the package declares (a stale entry runs
//     nothing in its target and skips nothing in conversationlane_test);
//   - every named subtest is one some test file spells as a string literal
//     (a renamed arm would leave its target running only the parent);
//   - conversationlane_test skips exactly the entries, and only in the
//     integration build;
//   - the targets run their entries, are manual (the unit lane's //... must
//     not run them), and :conversationlane_integration_solo_tests names them
//     all, which //test:integration_packages names.
func TestConversationLaneTargetsRunEachTestOnce(t *testing.T) {
	root := repoRoot(t)
	const pkg = "test/conversationlane"
	build := readRepoFile(t, root, pkg+"/BUILD.bazel")

	soloTable := regexp.MustCompile(`(?ms)^INTEGRATION_SOLO_TESTS = \{\n(.*?)^\}`).FindStringSubmatch(build)
	if soloTable == nil {
		t.Fatalf("%s/BUILD.bazel has no INTEGRATION_SOLO_TESTS dict", pkg)
	}
	solos := conversationLaneTableEntries(t, "INTEGRATION_SOLO_TESTS", soloTable[1], "    ")
	if len(solos) == 0 {
		t.Fatal("INTEGRATION_SOLO_TESTS has no entries; the scan is broken")
	}
	splitTable := regexp.MustCompile(`(?ms)^INTEGRATION_SOLO_SPLIT_TESTS = \{\n(.*?)^\}`).FindStringSubmatch(build)
	if splitTable == nil {
		t.Fatalf("%s/BUILD.bazel has no INTEGRATION_SOLO_SPLIT_TESTS dict", pkg)
	}
	splits := regexp.MustCompile(`(?ms)^    "(Test[A-Za-z0-9_]+)": \{\n(.*?)^    \},`).FindAllStringSubmatch(splitTable[1], -1)
	if len(splits) == 0 {
		t.Fatal("INTEGRATION_SOLO_SPLIT_TESTS has no entries; the scan is broken")
	}

	var declared []string
	var sources strings.Builder
	files, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(pkg), "*_test.go"))
	if err != nil {
		t.Fatalf("glob %s: %v", pkg, err)
	}
	for _, path := range files {
		body, err := os.ReadFile(path) //nolint:gosec // a path this test globbed inside the repo
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		sources.Write(body)
		declared = append(declared, topLevelTestFunctions(string(body))...)
	}
	if !slices.Contains(declared, "TestX6FanIn") {
		t.Fatalf("%s declares no TestX6FanIn; the scan is broken (found %v)", pkg, declared)
	}

	// Which entries take each declared test out of conversationlane_test.
	takers := map[string][]string{}
	targets := map[string]bool{}
	for _, solo := range solos {
		name, pattern := solo[1], solo[2]
		if targets[name] {
			t.Errorf("target %s is defined twice", name)
		}
		targets[name] = true
		re, err := regexp.Compile("^(" + pattern + ")$")
		if err != nil {
			t.Errorf("INTEGRATION_SOLO_TESTS %s: %q is not a regular expression: %v", name, pattern, err)
			continue
		}
		matched := 0
		for _, test := range declared {
			if re.MatchString(test) {
				takers[test] = append(takers[test], name)
				matched++
			}
		}
		if matched == 0 {
			t.Errorf("INTEGRATION_SOLO_TESTS %s runs %q, which matches no test %s declares: the target runs nothing", name, pattern, pkg)
		}
	}
	for _, split := range splits {
		test := split[1]
		if !slices.Contains(declared, test) {
			t.Errorf("INTEGRATION_SOLO_SPLIT_TESTS names %s, which %s does not declare: its targets run nothing", test, pkg)
		}
		takers[test] = append(takers[test], "INTEGRATION_SOLO_SPLIT_TESTS")
		parts := conversationLaneTableEntries(t, "INTEGRATION_SOLO_SPLIT_TESTS "+test, split[2], "        ")
		rest := 0
		for _, part := range parts {
			if targets[part[1]] {
				t.Errorf("target %s is defined twice", part[1])
			}
			targets[part[1]] = true
			if part[2] == "" {
				rest++
				continue
			}
			if !strings.Contains(sources.String(), `"`+part[2]+`"`) {
				t.Errorf("INTEGRATION_SOLO_SPLIT_TESTS %s narrows %s to subtest %q, which no %s test file spells: the target would run the parent alone", part[1], test, part[2], pkg)
			}
		}
		if rest != 1 || len(parts) < 2 {
			t.Errorf("INTEGRATION_SOLO_SPLIT_TESTS %s needs at least one named subtest and exactly one \"\" target for the rest; got %d parts, %d rest", test, len(parts), rest)
		}
	}
	for _, test := range declared {
		if len(takers[test]) > 1 {
			t.Errorf("%s runs in more than one target: %v", test, takers[test])
		}
	}

	rule := goTestRule(t, build, pkg+"/BUILD.bazel", "conversationlane_test")
	wantArgs := `    args = select({
        "//:gotags_integration": ["-test.skip=^(%s)$$" % "|".join(INTEGRATION_SOLO_TESTS.values() + INTEGRATION_SOLO_SPLIT_TESTS.keys())],
        "//conditions:default": [],
    }),
`
	if !strings.Contains(rule, wantArgs) {
		t.Errorf("conversationlane_test must skip exactly INTEGRATION_SOLO_TESTS and INTEGRATION_SOLO_SPLIT_TESTS in the integration build, and nothing in the unit build:\nwant\n%s", wantArgs)
	}

	wantVariants := `SOLO_ARGS = dict(
    [
        (
            name,
            ["-test.run=^(%s)$$" % tests],
        )
        for name, tests in INTEGRATION_SOLO_TESTS.items()
    ] + [
        (
            name,
            ["-test.run=^%s$$/^%s$$" % (test, subtest)] if subtest else [
                "-test.run=^%s$$" % test,
                "-test.skip=^%s$$/^(%s)$$" % (
                    test,
                    "|".join([s for s in parts.values() if s]),
                ),
            ],
        )
        for test, parts in INTEGRATION_SOLO_SPLIT_TESTS.items()
        for name, subtest in parts.items()
    ],
)
`
	wantSoloTargets := `[go_variant_test(
    name = name,
    size = "large",
    args = args,
    tags = ["manual"],
    test = ":conversationlane_test",
) for name, args in SOLO_ARGS.items()]

test_suite(
    name = "conversationlane_integration_solo_tests",
    tags = ["manual"],
    tests = [":" + name for name in SOLO_ARGS],
)
`
	if !strings.Contains(build, wantVariants) || !strings.Contains(build, wantSoloTargets) {
		t.Errorf("%s/BUILD.bazel must run each INTEGRATION_SOLO_TESTS entry and each INTEGRATION_SOLO_SPLIT_TESTS part in a manual target (its flags in SOLO_ARGS), all named by :conversationlane_integration_solo_tests:\nwant\n%s\n%s", pkg, wantVariants, wantSoloTargets)
	}

	suite := readRepoFile(t, root, "test/BUILD.bazel")
	for _, label := range []string{"//test/conversationlane:conversationlane_integration_solo_tests", "//test/conversationlane:conversationlane_test"} {
		if !strings.Contains(suite, `        "`+label+`",`) {
			t.Errorf("//test:integration_packages does not name %s: the integration-packages lane would not run it", label)
		}
	}
}

// conversationLaneTableEntries parses a BUILD dict body whose entries are
// `<indent>"<target>": "<value>",` lines (each may end in a comment): every
// other line must be blank or a comment, so an entry the scan cannot read
// fails the test instead of escaping its checks. Each match is
// {line, target, value}, as regexp submatches are.
func conversationLaneTableEntries(t *testing.T, table, body, indent string) [][]string {
	t.Helper()
	entry := regexp.MustCompile(`^` + indent + `"(conversationlane_[a-z0-9_]+_test)": "([^"]*)",(?:\s+#.*)?$`)
	var out [][]string
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		m := entry.FindStringSubmatch(line)
		if m == nil {
			t.Errorf("%s: cannot read %q as `\"conversationlane_<name>_test\": \"<value>\",`", table, trimmed)
			continue
		}
		out = append(out, m)
	}
	return out
}

// conversationLaneRealtimeTwinTargets: the integration-build targets whose
// tests wait out the controller's lane lease (opjournal.DefaultLeaseTTL plus
// skew), the ones a later change may run with a shortened lease on pull
// requests (ci-short-timers design; the owner's 2026-11-21 decision keeps
// X12 at real time on pull requests, so it has no twin). Each has a nightly
// twin that runs the same tests at the production lease.
var conversationLaneRealtimeTwinTargets = []string{
	"conversationlane_x2_host_sqlite_test",
	"conversationlane_x2_host_test",
	"conversationlane_x8_ladder_test",
}

// conversationLaneRealtimeSuite: the suite bazel.yml's
// integration-packages-realtime lane runs.
const conversationLaneRealtimeSuite = "conversationlane_realtime_tests"

// TestConversationLaneRealtimeTwins guards test/conversationlane/BUILD.bazel's
// REALTIME_TWINS:
//
//   - exactly the lease-bound targets have a twin, named <target>
//     with _test replaced by _realtime_test;
//   - a twin runs its target's SOLO_ARGS (the same tests, by the same flags)
//     in the same binary, sets no env (no timer knob a pull-request target
//     may set reaches it) and is manual;
//   - :conversationlane_realtime_tests names every twin, is manual, and its
//     name does not end in tools/bazel/integration_suite.py's solo-suite
//     suffix: that script adds every suite so named to
//     //test:integration_packages, which would run the twins on every pull
//     request as well, doubling the lane's longest actions;
//   - //test:integration_packages names neither the suite nor a twin.
func TestConversationLaneRealtimeTwins(t *testing.T) {
	root := repoRoot(t)
	const pkg = "test/conversationlane"
	build := readRepoFile(t, root, pkg+"/BUILD.bazel")

	table := regexp.MustCompile(`(?ms)^REALTIME_TWINS = \{\n(.*?)^\}`).FindStringSubmatch(build)
	if table == nil {
		t.Fatalf("%s/BUILD.bazel has no REALTIME_TWINS dict", pkg)
	}
	twins := map[string]string{} // target -> twin
	for _, m := range conversationLaneTableEntries(t, "REALTIME_TWINS", table[1], "    ") {
		twin, target := m[1], m[2]
		if want := strings.TrimSuffix(target, "_test") + "_realtime_test"; twin != want {
			t.Errorf("REALTIME_TWINS names %s's twin %s, want %s", target, twin, want)
		}
		if _, dup := twins[target]; dup {
			t.Errorf("REALTIME_TWINS has two twins of %s", target)
		}
		twins[target] = twin
	}
	if got := slices.Sorted(maps.Keys(twins)); !slices.Equal(got, conversationLaneRealtimeTwinTargets) {
		t.Errorf("REALTIME_TWINS twins %v, want exactly %v (the lease-bound targets; X12 stays real-time on pull requests)", got, conversationLaneRealtimeTwinTargets)
	}

	wantTwins := `[go_variant_test(
    name = name,
    size = "large",
    args = SOLO_ARGS[target],
    tags = ["manual"],
    test = ":conversationlane_test",
) for name, target in REALTIME_TWINS.items()]

test_suite(
    name = "` + conversationLaneRealtimeSuite + `",
    tags = ["manual"],
    tests = [":" + name for name in REALTIME_TWINS],
)
`
	if !strings.Contains(build, wantTwins) {
		t.Errorf("%s/BUILD.bazel must run each REALTIME_TWINS twin as its target's SOLO_ARGS with no env, manual, all named by :%s:\nwant\n%s", pkg, conversationLaneRealtimeSuite, wantTwins)
	}

	// integration_suite.py's own pattern for the suites it pulls into
	// //test:integration_packages.
	script := readRepoFile(t, root, "tools/bazel/integration_suite.py")
	suffix := regexp.MustCompile(`SOLO_SUITE_NAME_RE = re\.compile\(r'.*?\[\^"\]\+(_[a-z_]+)\)"'`).FindStringSubmatch(script)
	if suffix == nil || suffix[1] != "_integration_solo_tests" {
		t.Fatalf("tools/bazel/integration_suite.py's SOLO_SUITE_NAME_RE no longer reads as the _integration_solo_tests suffix (%v); update this test", suffix)
	}
	if strings.HasSuffix(conversationLaneRealtimeSuite, suffix[1]) {
		t.Errorf("the realtime suite %s ends in %s: integration_suite.py would add it to //test:integration_packages and run the twins on every pull request", conversationLaneRealtimeSuite, suffix[1])
	}
	for _, m := range regexp.MustCompile(`(?m)^test_suite\(\n    name = "([^"]+)"`).FindAllStringSubmatch(build, -1) {
		if strings.HasSuffix(m[1], suffix[1]) && m[1] != "conversationlane_integration_solo_tests" {
			t.Errorf("%s/BUILD.bazel defines suite %s, which integration_suite.py adds to //test:integration_packages", pkg, m[1])
		}
	}

	suite := readRepoFile(t, root, "test/BUILD.bazel")
	for _, name := range append(slices.Collect(maps.Values(twins)), conversationLaneRealtimeSuite) {
		if strings.Contains(suite, "//"+pkg+":"+name+`"`) {
			t.Errorf("//test:integration_packages names //%s:%s; the realtime twins run nightly only, in the integration-packages-realtime lane", pkg, name)
		}
	}
}

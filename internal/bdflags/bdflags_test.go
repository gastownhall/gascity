package bdflags

import (
	"errors"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
)

func TestParseHelpFlagsToSets(t *testing.T) {
	helpText := `Flags:
      -a, --assignee string   Assignee
      --help                  help for update
      --if-assignee string    Apply only if assignee matches
  Global Flags:
      --json                  Output in JSON format`

	parsed := discoveredFlags{
		value: map[string]bool{},
		bool:  map[string]bool{},
	}
	parseHelpFlagsToSets(helpText, &parsed)
	if !parsed.value["--assignee"] {
		t.Fatalf("--assignee expected as value flag")
	}
	if !parsed.bool["--help"] {
		t.Fatalf("--help expected as bool flag")
	}
	if !parsed.value["--if-assignee"] {
		t.Fatalf("--if-assignee expected as value flag")
	}
	if !parsed.bool["--json"] {
		t.Fatalf("--json expected as bool flag")
	}
}

func TestValueFlagsIncorporatesDiscovered(t *testing.T) {
	orig := runBdHelpForSubcommand
	runBdHelpForSubcommand = func(sub string) ([]byte, error) {
		if sub != "update" {
			return nil, errors.New("unexpected subcommand")
		}
		return []byte(`Flags:
  -h, --help                     help for update
  -s, --status string            New status
  --if-assignee string           Apply the update only if assignee matches
Global Flags:
  --json                          Output in JSON format`), nil
	}
	defer func() {
		runBdHelpForSubcommand = orig
		parseDiscoveredOnce = sync.Map{}
	}()

	flags := ValueFlagsWithDiscovery("update")
	if !flags["--if-assignee"] {
		t.Fatalf("ValueFlagsWithDiscovery(update)[--if-assignee] = false, want true")
	}
	if !flags["--status"] {
		t.Fatalf("ValueFlagsWithDiscovery(update)[--status] = false, want true")
	}
}

func TestBoolFlagsIncorporatesDiscovered(t *testing.T) {
	orig := runBdHelpForSubcommand
	runBdHelpForSubcommand = func(sub string) ([]byte, error) {
		if sub != "update" {
			return nil, errors.New("unexpected subcommand")
		}
		return []byte(`Flags:
  --allow-empty-description      Allow empty description
  --if-assignee string           Apply only if assignee matches`), nil
	}
	defer func() {
		runBdHelpForSubcommand = orig
		parseDiscoveredOnce = sync.Map{}
	}()

	flags := BoolFlagsWithDiscovery("update")
	if !flags["--allow-empty-description"] {
		t.Fatalf("BoolFlagsWithDiscovery(update)[--allow-empty-description] = false, want true")
	}
	if !flags["--no-history"] {
		t.Fatalf("BoolFlagsWithDiscovery(update)[--no-history] = false, want true")
	}
}

func TestSubcommandsListsAllKnownKeys(t *testing.T) {
	want := []string{
		"close", "comment", "comments", "comments add", "create", "delete", "dep add", "dep list", "dep remove",
		"gate check", "gate list", "list", "mol burn", "mol current",
		"mol pour", "mol wisp", "mol wisp gc", "mol wisp list", "ready", "reopen",
		"show", "update",
	}
	got := Subcommands()
	sort.Strings(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Subcommands() = %v, want %v", got, want)
	}
}

func TestKnownRecognizesManifestKeys(t *testing.T) {
	for _, sub := range Subcommands() {
		if !Known(sub) {
			t.Errorf("Known(%q) = false, want true", sub)
		}
	}
	if Known("formula show") {
		t.Errorf("Known(%q) = true, want false (out of scope subcommand)", "formula show")
	}
	if Known("") {
		t.Errorf(`Known("") = true, want false`)
	}
}

func TestValueFlagsUnknownSubcommandReturnsNil(t *testing.T) {
	if got := ValueFlags("formula show"); got != nil {
		t.Fatalf("ValueFlags(unknown) = %v, want nil", got)
	}
}

func TestBoolFlagsUnknownSubcommandReturnsNil(t *testing.T) {
	if got := BoolFlags("formula show"); got != nil {
		t.Fatalf("BoolFlags(unknown) = %v, want nil", got)
	}
}

// Every known subcommand must include the global flags shared by the whole
// bd CLI (--json, --actor, etc.) merged into its per-subcommand set.
func TestGlobalFlagsPresentOnEverySubcommand(t *testing.T) {
	for _, sub := range Subcommands() {
		boolFlags := BoolFlags(sub)
		if !boolFlags["--json"] {
			t.Errorf("BoolFlags(%q) missing global --json", sub)
		}
		if !boolFlags["-v"] || !boolFlags["--verbose"] {
			t.Errorf("BoolFlags(%q) missing global -v/--verbose", sub)
		}
		valueFlags := ValueFlags(sub)
		if !valueFlags["--actor"] {
			t.Errorf("ValueFlags(%q) missing global --actor", sub)
		}
		if !valueFlags["-C"] || !valueFlags["--directory"] {
			t.Errorf("ValueFlags(%q) missing global -C/--directory", sub)
		}
	}
}

func TestCreateStatusFlagsConsumeValues(t *testing.T) {
	value := ValueFlags("create")
	for _, flag := range []string{"-s", "--status"} {
		if !value[flag] {
			t.Errorf("ValueFlags(create)[%q] = false, want true", flag)
		}
	}
}

func TestUpdateFlagSets(t *testing.T) {
	value := ValueFlags("update")
	for _, f := range []string{"--assignee", "-a", "--status", "-s", "--priority", "-p", "--set-metadata", "--unset-metadata", "--parent", "--type", "-t"} {
		if !value[f] {
			t.Errorf("ValueFlags(update)[%q] = false, want true", f)
		}
	}
	boolFlags := BoolFlags("update")
	for _, f := range []string{"--claim", "--ephemeral", "--persistent", "--stdin"} {
		if !boolFlags[f] {
			t.Errorf("BoolFlags(update)[%q] = false, want true", f)
		}
	}
}

func TestCloseFlagSets(t *testing.T) {
	value := ValueFlags("close")
	for _, f := range []string{"-r", "--reason", "--reason-file", "--session"} {
		if !value[f] {
			t.Errorf("ValueFlags(close)[%q] = false, want true", f)
		}
	}
	boolFlags := BoolFlags("close")
	for _, f := range []string{"--claim-next", "--continue", "-f", "--force", "--no-auto", "--suggest-next"} {
		if !boolFlags[f] {
			t.Errorf("BoolFlags(close)[%q] = false, want true", f)
		}
	}
}

func TestListFlagSets(t *testing.T) {
	value := ValueFlags("list")
	for _, f := range []string{"--assignee", "--status", "--parent", "--label", "--priority", "--limit"} {
		if !value[f] {
			t.Errorf("ValueFlags(list)[%q] = false, want true", f)
		}
	}
	boolFlags := BoolFlags("list")
	for _, f := range []string{
		"--all", "--deferred", "--empty-description", "--flat", "--include-gates",
		"--include-infra", "--include-templates", "--long", "--no-assignee",
		"--no-labels", "--no-pager", "--no-parent", "--no-pinned", "--overdue",
		"--pinned", "--pretty", "--ready", "--reverse", "-r", "--skip-labels",
		"--tree", "--watch", "-w",
	} {
		if !boolFlags[f] {
			t.Errorf("BoolFlags(list)[%q] = false, want true", f)
		}
	}
}

func TestReadyFlagSets(t *testing.T) {
	boolFlags := BoolFlags("ready")
	for _, f := range []string{"--unassigned", "-u"} {
		if !boolFlags[f] {
			t.Errorf("BoolFlags(ready)[%q] = false, want true", f)
		}
	}
}

func TestCompoundSubcommandFlagSets(t *testing.T) {
	if ValueFlags("mol pour") == nil {
		t.Fatal("ValueFlags(\"mol pour\") = nil, want non-nil")
	}
	if !ValueFlags("mol pour")["--assignee"] {
		t.Error(`ValueFlags("mol pour")["--assignee"] = false, want true`)
	}
	if !ValueFlags("mol pour")["--var"] {
		t.Error(`ValueFlags("mol pour")["--var"] = false, want true`)
	}
	if !ValueFlags("mol pour")["--attach"] {
		t.Error(`ValueFlags("mol pour")["--attach"] = false, want true`)
	}
	if !BoolFlags("mol pour")["--dry-run"] {
		t.Error(`BoolFlags("mol pour")["--dry-run"] = false, want true`)
	}
	if ValueFlags("dep add") == nil {
		t.Fatal(`ValueFlags("dep add") = nil, want non-nil`)
	}
	if ValueFlags("gate check") == nil {
		t.Fatal(`ValueFlags("gate check") = nil, want non-nil`)
	}
}

// TestCommentFlagSetsMatchThePinnedInventories: the comment verbs' manifests
// are transcribed from the pinned inventories, and must stay equal to every
// one of them (help aside, which the global set carries), so the by-id door's
// argv walks cannot step over a value differently from bd.
func TestCommentFlagSetsMatchThePinnedInventories(t *testing.T) {
	for _, sub := range []string{"comment", "comments", "comments add"} {
		for _, inv := range Inventories() {
			wantValue, wantBool := map[string]bool{}, map[string]bool{}
			c := inv.Command(sub)
			if c == nil {
				t.Fatalf("%s: inventory %s has no %q", sub, inv.Name, sub)
			}
			for _, f := range append(append([]InventoryFlag(nil), c.Local...), c.Persistent...) {
				if f.Name == "help" {
					continue
				}
				dst := wantBool
				if f.TakesValue() {
					dst = wantValue
				}
				dst["--"+f.Name] = true
				if f.Shorthand != "" {
					dst["-"+f.Shorthand] = true
				}
			}
			if got := valueFlagsBySub[sub]; !reflect.DeepEqual(got, wantValue) {
				t.Errorf("%s value flags = %v, inventory %s says %v", sub, got, inv.Name, wantValue)
			}
			if got := boolFlagsBySub[sub]; !reflect.DeepEqual(got, wantBool) {
				t.Errorf("%s bool flags = %v, inventory %s says %v", sub, got, inv.Name, wantBool)
			}
		}
	}
}

func TestScanUnknownFlagsCleanInvocationsProduceNoFindings(t *testing.T) {
	cases := []string{
		`gc bd list --json --assignee="{{.AgentName}}" --status=in-progress`,
		`gc bd update <bead_id> --set-metadata work_dir=<absolute_worktree_path>`,
		"gc bd update <id> --claim",
		"gc bd show <id> --json",
		"`gc bd ready --unassigned`",
		"`gc bd update <id> --claim`",
		"`gc bd close <id>`",
		"gc bd reopen <id>",
		"`gc bd close <bead-id> --reason \"Hyperscale demo: task completed\"`",
		"gc bd ready --label=pool:worker --unassigned --limit=1 --json",
		`gc bd create "..." -t task`,
		"gc bd dep add <tests-id> <auth-id>   # tests need auth first",
		"`gc bd list --status=open`",
		"`gc bd list --status=in_progress`",
		"`gc bd ready --unassigned`",
		`gc mail send --all "New tasks filed - check gc bd ready --unassigned"`,
	}
	for _, line := range cases {
		findings := ScanUnknownFlags([]byte(line))
		if len(findings) != 0 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want no findings", line, findings)
		}
	}
}

func TestScanUnknownFlagsOutOfScopeSubcommandIsSkipped(t *testing.T) {
	findings := ScanUnknownFlags([]byte("gc bd formula show <formula-name> --json"))
	if len(findings) != 0 {
		t.Fatalf("ScanUnknownFlags(formula show) = %v, want no findings (out of scope, silently skipped)", findings)
	}
}

func TestScanUnknownFlagsDetectsTypo(t *testing.T) {
	findings := ScanUnknownFlags([]byte("gc bd update <id> --asignee bob"))
	if len(findings) != 1 {
		t.Fatalf("ScanUnknownFlags() = %v, want exactly 1 finding", findings)
	}
	f := findings[0]
	if f.Flag != "--asignee" {
		t.Errorf("Flag = %q, want %q", f.Flag, "--asignee")
	}
	if f.Subcommand != "update" {
		t.Errorf("Subcommand = %q, want %q", f.Subcommand, "update")
	}
	if f.Line != 1 {
		t.Errorf("Line = %d, want 1", f.Line)
	}
}

func TestScanUnknownFlagsDetectsTypoInCompoundSubcommand(t *testing.T) {
	findings := ScanUnknownFlags([]byte("gc bd mol pour mol-tdd-build --asignee builder"))
	if len(findings) != 1 {
		t.Fatalf("ScanUnknownFlags() = %v, want exactly 1 finding", findings)
	}
	if findings[0].Subcommand != "mol pour" {
		t.Errorf("Subcommand = %q, want %q", findings[0].Subcommand, "mol pour")
	}
	if findings[0].Flag != "--asignee" {
		t.Errorf("Flag = %q, want %q", findings[0].Flag, "--asignee")
	}
}

func TestScanUnknownFlagsReportsCorrectLineNumbers(t *testing.T) {
	source := "line one is fine\ngc bd update <id> --asignee bob\nline three is fine too"
	findings := ScanUnknownFlags([]byte(source))
	if len(findings) != 1 {
		t.Fatalf("ScanUnknownFlags() = %v, want exactly 1 finding", findings)
	}
	if findings[0].Line != 2 {
		t.Errorf("Line = %d, want 2", findings[0].Line)
	}
}

func TestScanUnknownFlagsDoubleDashTerminatesFlagScanning(t *testing.T) {
	findings := ScanUnknownFlags([]byte("gc bd update <id> --claim -- --asignee"))
	if len(findings) != 0 {
		t.Fatalf("ScanUnknownFlags() = %v, want no findings (positional after --)", findings)
	}
}

func TestScanUnknownFlagsBareBdWithoutGcPrefix(t *testing.T) {
	findings := ScanUnknownFlags([]byte("bd update <id> --asignee bob"))
	if len(findings) != 1 {
		t.Fatalf("ScanUnknownFlags() = %v, want exactly 1 finding", findings)
	}
}

func TestScanUnknownFlagsAcceptsGCScopeFlagsOnGCBD(t *testing.T) {
	// --city and --rig are gc-owned: cmd/gc/cmd_bd.go extractBdScopeFlags
	// strips them before forwarding the remaining args to bd, and gc's own
	// help documents "gc bd list --rig my-project -s open".
	cases := []string{
		"gc bd list --rig my-project --status open --json",
		"gc bd list --rig={{ .Rig }} --status=open --json",
		"gc bd --rig my-project create \"New task\"",
		"gc bd create --city /path/to/city --type task \"t\"",
		"gc bd --city=/path/to/city list --json",
	}
	for _, line := range cases {
		if findings := ScanUnknownFlags([]byte(line)); len(findings) != 0 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want no findings", line, findings)
		}
	}
}

func TestScanUnknownFlagsRejectsGCScopeFlagsOnBareBD(t *testing.T) {
	// Bare bd has no --rig: "bd list --rig gascity" exits with
	// "Error: unknown flag: --rig". Only the "gc bd" form accepts it.
	findings := ScanUnknownFlags([]byte("bd list --rig my-project --json"))
	if len(findings) != 1 {
		t.Fatalf("ScanUnknownFlags() = %v, want exactly 1 finding", findings)
	}
	if findings[0].Flag != "--rig" {
		t.Errorf("Flag = %q, want %q", findings[0].Flag, "--rig")
	}
}

func TestScanUnknownFlagsDetectsTypoAfterLeadingScopeFlags(t *testing.T) {
	// "gc bd --rig <name> <sub> ..." and the --city form place the gc-owned
	// scope flags before the subcommand. The scanner must consume the leading
	// scope flags and still validate the resolved subcommand, so a typo after
	// the verb is reported instead of the whole invocation being skipped.
	cases := []struct {
		line string
		flag string
		sub  string
	}{
		{"gc bd --rig my-project create --asignee bob", "--asignee", "create"},
		{"gc bd --rig=my-project create --asignee bob", "--asignee", "create"},
		{"gc bd --city /path/to/city update <id> --asignee bob", "--asignee", "update"},
		{"gc bd --city=/path/to/city update <id> --asignee bob", "--asignee", "update"},
		{"gc bd --rig my-project mol pour <id> --asignee builder", "--asignee", "mol pour"},
	}
	for _, tc := range cases {
		findings := ScanUnknownFlags([]byte(tc.line))
		if len(findings) != 1 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want exactly 1 finding", tc.line, findings)
			continue
		}
		if findings[0].Flag != tc.flag {
			t.Errorf("ScanUnknownFlags(%q) Flag = %q, want %q", tc.line, findings[0].Flag, tc.flag)
		}
		if findings[0].Subcommand != tc.sub {
			t.Errorf("ScanUnknownFlags(%q) Subcommand = %q, want %q", tc.line, findings[0].Subcommand, tc.sub)
		}
	}
}

func TestScanUnknownFlagsAcceptsCleanLeadingScopeFlags(t *testing.T) {
	// The leading scope-flag forms with no typo must still produce no
	// findings after the scanner starts validating the subcommand that
	// follows the consumed scope flags.
	cases := []string{
		"gc bd --rig my-project create --json",
		"gc bd --city /path/to/city update <id> --claim",
		"gc bd --rig=my-project list --status open --json",
	}
	for _, line := range cases {
		if findings := ScanUnknownFlags([]byte(line)); len(findings) != 0 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want no findings", line, findings)
		}
	}
}

func TestScanUnknownFlagsStopsAtShellSeparators(t *testing.T) {
	// Flags after a pipe belong to the downstream command, not to bd.
	cases := []string{
		"gc bd show <id> --json | jq -r '.metadata.reason'",
		"gc bd list --json | head -5",
		"gc bd ready --json && echo -n done",
		"gc bd show <id> --json ; grep -c foo",
	}
	for _, line := range cases {
		if findings := ScanUnknownFlags([]byte(line)); len(findings) != 0 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want no findings", line, findings)
		}
	}
}

func TestScanUnknownFlagsAngleBracketPlaceholdersDoNotSplit(t *testing.T) {
	// "<id>" is a placeholder in prompt templates, not a redirection, so it
	// must not end the invocation and hide a typo that follows it.
	findings := ScanUnknownFlags([]byte("gc bd update <id> --asignee bob"))
	if len(findings) != 1 {
		t.Fatalf("ScanUnknownFlags() = %v, want exactly 1 finding", findings)
	}
	if findings[0].Flag != "--asignee" {
		t.Errorf("Flag = %q, want %q", findings[0].Flag, "--asignee")
	}
}

func TestScanUnknownFlagsQuotedSeparatorDoesNotSplit(t *testing.T) {
	// A pipe inside a quoted argument is data, not a shell separator, so the
	// bd invocation continues and a real typo after it is still reported.
	findings := ScanUnknownFlags([]byte(`gc bd list --json --title "a | b" --asignee bob`))
	if len(findings) != 1 {
		t.Fatalf("ScanUnknownFlags() = %v, want exactly 1 finding", findings)
	}
	if findings[0].Flag != "--asignee" {
		t.Errorf("Flag = %q, want %q", findings[0].Flag, "--asignee")
	}
}

func TestScanUnknownFlagsMarkdownTableCellIsolatesInvocations(t *testing.T) {
	// Prompt templates document commands in markdown tables; the cell pipes
	// must not carry a neighboring cell's flags into the bd invocation.
	line := "| Show bead | `gc bd show <id> --json` | pipe to `jq -r .id` |"
	if findings := ScanUnknownFlags([]byte(line)); len(findings) != 0 {
		t.Errorf("ScanUnknownFlags(%q) = %v, want no findings", line, findings)
	}
}

// TestUpdateCompareAndSetFlagsArePinned fails on the unfixed build and passes on
// the fixed one with nothing else changed. It deliberately does NOT rely on help
// discovery: discovery ignores its own errors, so a build where `bd` cannot be
// run falls back to the pinned table, and the pinned table is what broke fenced
// dispatch. gc-sling works around the gap by writing --if-assignee=VALUE, which
// the argv scanner skips entirely; this is the fix that workaround points at.
func TestUpdateCompareAndSetFlagsArePinned(t *testing.T) {
	for _, flag := range []string{"--if-assignee", "--if-status"} {
		if !updateValueFlags()[flag] {
			t.Errorf("update value flags missing %s", flag)
		}
	}
}

func updateValueFlags() map[string]bool {
	return valueFlagsBySub["update"]
}

// bd accepts these aliases without listing them in its help, so help
// discovery cannot find them: the pinned tables must carry them or gc lint
// reports a valid invocation as an unknown flag.
func TestScanUnknownFlagsAcceptsBdHiddenAliases(t *testing.T) {
	cases := []string{
		`gc bd create "title" --label area/docs`,
		`gc bd create "title" --body "text"`,
		`gc bd create "title" -m "text"`,
		`gc bd create "title" --message "text"`,
		`gc bd create "title" --description-file notes.md`,
		`gc bd update <id> --body "text"`,
		`gc bd update <id> -m "text"`,
		`gc bd update <id> --message "text"`,
		`gc bd update <id> --description-file notes.md`,
		`gc bd update <id> --acceptance-criteria "done when"`,
		`gc bd close <id> --resolution "done"`,
		`gc bd close <id> -m "done"`,
		`gc bd close <id> --message "done"`,
		`gc bd close <id> --comment "done"`,
	}
	for _, line := range cases {
		if findings := ScanUnknownFlags([]byte(line)); len(findings) != 0 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want no findings", line, findings)
		}
	}
}

// TestScanUnknownFlagsProseAfterPositionalDoesNotBleedIntoOtherCommands is the
// cross-command misattribution case (ga-w7ky4w mechanism 3): a sentence that
// merely contains the words "bd update" opens an invocation, and every later
// non-dash word used to be skipped as a positional, so the unrelated
// "gh pr merge --auto" at the end of the line was checked against update's
// flags. "update" takes one leading id; the second bare word ends the
// invocation.
func TestScanUnknownFlagsProseAfterPositionalDoesNotBleedIntoOtherCommands(t *testing.T) {
	cases := []string{
		"The builder should run bd update before you close it, then gh pr merge --auto when green.",
		"run `bd update` before you close it, then `gh pr merge --auto` when green",
		"gc bd show <id> and then gh pr merge --auto",
	}
	for _, line := range cases {
		if findings := ScanUnknownFlags([]byte(line)); len(findings) != 0 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want no findings (prose ended the invocation)", line, findings)
		}
	}
}

// TestScanUnknownFlagsWarningProseAboutFlagsIsNotAnInvocation is the
// self-referential warning-prose case (ga-w7ky4w mechanism 4): a sentence
// about a subcommand's missing flags carries the same "bd create ... --rig"
// token pattern as an invocation. "create" takes one leading title, so the
// second bare word ("no") ends the invocation before "--rig" is reached. The
// backticked form also covers the mangled "--rig`/`--prefix" token that
// tokenize leaves behind.
func TestScanUnknownFlagsWarningProseAboutFlagsIsNotAnInvocation(t *testing.T) {
	cases := []string{
		"bd create has no --rig/--prefix flag.",
		"`bd create` has no `--rig`/`--prefix` flag.",
		"Note: bd create has no --rig flag, so use gc bd --rig <name> create instead.",
	}
	for _, line := range cases {
		if findings := ScanUnknownFlags([]byte(line)); len(findings) != 0 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want no findings (prose about flags, not an invocation)", line, findings)
		}
	}
}

// TestScanUnknownFlagsPositionalBudgetEndsInvocation pins the bound itself:
// once a subcommand has taken its leading positionals, a further bare word
// closes the invocation and flags after it are no longer attributed to it.
func TestScanUnknownFlagsPositionalBudgetEndsInvocation(t *testing.T) {
	cases := []struct {
		name string
		line string
	}{
		{"list takes no positional", "bd list foo --bogus"},
		{"ready takes no positional", "bd ready foo --bogus"},
		{"update takes one id", "bd update <id> extra --bogus"},
		{"create takes one title", "bd create title extra --bogus"},
		{"dep add takes two ids", "bd dep add <a> <b> <c> --bogus"},
	}
	for _, tc := range cases {
		if findings := ScanUnknownFlags([]byte(tc.line)); len(findings) != 0 {
			t.Errorf("%s: ScanUnknownFlags(%q) = %v, want no findings", tc.name, tc.line, findings)
		}
	}
}

// TestScanUnknownFlagsStillReportsTyposWithinPositionalBudget guards the other
// side of the bound: a real typo after the subcommand's own positionals (or
// none) must keep being reported, or the bound has become a way to hide them.
func TestScanUnknownFlagsStillReportsTyposWithinPositionalBudget(t *testing.T) {
	cases := []struct {
		line    string
		wantSub string
		want    string
	}{
		{"bd update <id> --asignee bob", "update", "--asignee"},
		{`bd create "$t" --lable needs-architecture --json`, "create", "--lable"},
		{"bd dep add <a> <b> --bogus", "dep add", "--bogus"},
		{"bd list --bogus", "list", "--bogus"},
		{"bd ready --bogus", "ready", "--bogus"},
		{"gc bd close <id> --reasn done", "close", "--reasn"},
		{"bd mol pour mol-x --asignee builder", "mol pour", "--asignee"},
	}
	for _, tc := range cases {
		findings := ScanUnknownFlags([]byte(tc.line))
		if len(findings) != 1 || findings[0].Flag != tc.want || findings[0].Subcommand != tc.wantSub {
			t.Errorf("ScanUnknownFlags(%q) = %v, want exactly one finding %s on %q", tc.line, findings, tc.want, tc.wantSub)
		}
	}
}

// TestScanUnknownFlagsKeepsScanningAfterInvocationEnds checks that ending an
// invocation hands the line back to the outer scan rather than abandoning it:
// a real invocation later on the same line is still validated.
func TestScanUnknownFlagsKeepsScanningAfterInvocationEnds(t *testing.T) {
	line := "Run bd update before you close it, then run bd list --bogus"
	findings := ScanUnknownFlags([]byte(line))
	if len(findings) != 1 || findings[0].Flag != "--bogus" || findings[0].Subcommand != "list" {
		t.Fatalf("ScanUnknownFlags(%q) = %v, want exactly one finding --bogus on list", line, findings)
	}
}

// positionalBudgets is each manifest subcommand's leading-positional budget,
// taken from its `bd <sub> --help` Usage line. Variadic [id...] subcommands
// (update, close, reopen, delete, show, mol burn) are bounded at one id on
// purpose: an open-ended budget would let prose after "bd update" absorb every
// following word, which is the bleed the budget exists to stop. dep list is
// bounded at two because its documented batch form names two ids.
var positionalBudgets = map[string]int{
	"create": 1,                                                  // bd create [title]
	"update": 1, "close": 1, "reopen": 1, "delete": 1, "show": 1, // [id...]
	"ready": 0, "list": 0, // flags only
	"mol current": 1, "mol pour": 1, "mol wisp": 1, "mol burn": 1,
	"mol wisp gc": 0, "mol wisp list": 0, // flags only
	"gate check": 0, "gate list": 1,
	"dep add": 2, "dep list": 2, "dep remove": 2,
	"comment": 2, "comments": 1, "comments add": 2, // <id> [text...]; [issue-id]; [issue-id] [text...]
}

// TestScanUnknownFlagsPositionalBudgetPerSubcommand drives every manifest
// subcommand through the scanner: a typo after exactly its budget of bare
// words is reported, and the same typo after one word more is not, because
// the invocation ended. It fails when a subcommand is added to the flag
// manifest without deciding its budget here, so the decision is never skipped.
func TestScanUnknownFlagsPositionalBudgetPerSubcommand(t *testing.T) {
	bare := func(n int) string {
		words := ""
		for i := 1; i <= n; i++ {
			words += " arg" + string(rune('0'+i))
		}
		return words
	}
	for _, sub := range Subcommands() {
		if _, ok := positionalBudgets[sub]; !ok {
			t.Errorf("manifest subcommand %q has no entry in positionalBudgets", sub)
		}
	}
	for sub, n := range positionalBudgets {
		within := "bd " + sub + bare(n) + " --bogus"
		findings := ScanUnknownFlags([]byte(within))
		if len(findings) != 1 || findings[0].Flag != "--bogus" || findings[0].Subcommand != sub {
			t.Errorf("ScanUnknownFlags(%q) = %v, want exactly one finding --bogus on %q (%d positionals is within budget)", within, findings, sub, n)
		}
		over := "bd " + sub + bare(n+1) + " --bogus"
		if findings := ScanUnknownFlags([]byte(over)); len(findings) != 0 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want no findings (%d positionals exceeds the budget of %d)", over, findings, n+1, n)
		}
	}
}

// TestPositionalCountTableHasEveryManifestSubcommand fails when a manifest
// subcommand has no explicit row in the production budget table.
// PositionalCount defaults an unlisted key to one id, which would silently
// mis-bound a subcommand that takes none or two; the test-local table above
// cannot see that, so this one reads the production table itself.
func TestPositionalCountTableHasEveryManifestSubcommand(t *testing.T) {
	for _, sub := range Subcommands() {
		if _, ok := positionalCountBySub[sub]; !ok {
			t.Errorf("manifest subcommand %q has no explicit entry in positionalCountBySub; the default of 1 would mask it", sub)
		}
	}
	for sub, want := range positionalBudgets {
		if got := PositionalCount(sub); got != want {
			t.Errorf("PositionalCount(%q) = %d, want %d", sub, got, want)
		}
	}
}

// TestParseHelpFlagsToSetsPflagPluralTypesAreValues pins every pflag type word
// bd's help prints after a value flag. The plural slice types ("strings",
// "ints", ...) used to fall through isValueToken, so --add-label, --label and
// the like were filed as boolean flags.
func TestParseHelpFlagsToSetsPflagPluralTypesAreValues(t *testing.T) {
	for _, typ := range []string{"strings", "ints", "uints", "int32s", "float64s", "durations", "stringToString", "stringArray", "stringSlice"} {
		parsed := discoveredFlags{value: map[string]bool{}, bool: map[string]bool{}}
		parseHelpFlagsToSets("Flags:\n      --add-label "+typ+"   Add labels (repeatable)\n", &parsed)
		if !parsed.value["--add-label"] || parsed.bool["--add-label"] {
			t.Errorf("type word %q: --add-label value=%v bool=%v, want value only", typ, parsed.value["--add-label"], parsed.bool["--add-label"])
		}
	}
	parsed := discoveredFlags{value: map[string]bool{}, bool: map[string]bool{}}
	parseHelpFlagsToSets("Flags:\n      --claim   Atomically claim the issue\n", &parsed)
	if !parsed.bool["--claim"] || parsed.value["--claim"] {
		t.Errorf("a flag with no type word must stay boolean: bool=%v value=%v", parsed.bool["--claim"], parsed.value["--claim"])
	}
}

// stubBdHelp makes live discovery return help text that types the label flags
// as pflag prints them, and restores the real runner and cache afterwards.
func stubBdHelp(t *testing.T) {
	t.Helper()
	orig := runBdHelpForSubcommand
	parseDiscoveredOnce = sync.Map{}
	runBdHelpForSubcommand = func(sub string) ([]byte, error) {
		switch sub {
		case "update":
			return []byte(`Flags:
      --add-label strings      Add labels (repeatable)
      --remove-label strings   Remove labels (repeatable)
      --set-labels strings     Set labels, replacing all existing
  -s, --status string          New status
Global Flags:
      --json                   Output in JSON format`), nil
		case "ready":
			return []byte(`Flags:
      --exclude-label strings   Exclude issues with these labels
  -l, --label strings           Filter by labels (AND)
  -n, --limit int               Maximum issues to show
Global Flags:
      --json                    Output in JSON format`), nil
		}
		return nil, errors.New("no help for " + sub)
	}
	t.Cleanup(func() {
		runBdHelpForSubcommand = orig
		parseDiscoveredOnce = sync.Map{}
	})
}

// TestScanUnknownFlagsStringsTypedValueFlagsKeepScanning is the reviewer's
// regression (round 1, A): with bd reachable, discovery typed the label flags
// as booleans, their values were read as stray positionals, and the budget
// ended the invocation before the typo. Hermetic, so it sees what an
// unreachable-bd run cannot.
func TestScanUnknownFlagsStringsTypedValueFlagsKeepScanning(t *testing.T) {
	stubBdHelp(t)
	cases := []struct {
		line, sub, want string
	}{
		{"bd update abc --add-label x --remove-labelx y", "update", "--remove-labelx"},
		{"bd update abc --add-label x --remove-label y --set-labels z --bogus", "update", "--bogus"},
		{"bd ready --exclude-label a,b --limitx 0 --json", "ready", "--limitx"},
		{"bd ready -l a --exclude-label b --bogus", "ready", "--bogus"},
	}
	for _, tc := range cases {
		findings := ScanUnknownFlags([]byte(tc.line))
		if len(findings) != 1 || findings[0].Flag != tc.want || findings[0].Subcommand != tc.sub {
			t.Errorf("ScanUnknownFlags(%q) = %v, want exactly one finding %s on %q", tc.line, findings, tc.want, tc.sub)
		}
	}
	for _, line := range []string{
		"bd update abc --add-label x --remove-label y --json",
		"bd ready --exclude-label a,b --limit 0 --json",
	} {
		if findings := ScanUnknownFlags([]byte(line)); len(findings) != 0 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want no findings", line, findings)
		}
	}
}

// TestScanUnknownFlagsQuotedTitleIsOneArgument is round 1 (B): a quoted
// multi-word title is one argument wherever it appears, not only after a flag,
// so its words no longer exhaust the budget before --json.
func TestScanUnknownFlagsQuotedTitleIsOneArgument(t *testing.T) {
	for _, line := range []string{
		`bd create "Fix the auth timeout bug" -t task --json`,
		`bd create 'Fix the auth timeout bug' -t task --json`,
		`gc bd create "Fix the auth timeout bug" --json`,
	} {
		if findings := ScanUnknownFlags([]byte(line)); len(findings) != 0 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want no findings", line, findings)
		}
	}
	line := `bd create "Fix the auth timeout bug" -t task --jsonx`
	findings := ScanUnknownFlags([]byte(line))
	if len(findings) != 1 || findings[0].Flag != "--jsonx" || findings[0].Subcommand != "create" {
		t.Errorf("ScanUnknownFlags(%q) = %v, want exactly one finding --jsonx on create", line, findings)
	}
}

// TestScanUnknownFlagsQuotedCommandStringIsStillScanned guards the other side
// of (B): a quoted run that is itself a bd command (an example passed to
// another tool) must stay scannable, not be swallowed as one title token.
func TestScanUnknownFlagsQuotedCommandStringIsStillScanned(t *testing.T) {
	for _, line := range []string{
		`echo "bd list --bogus"`,
		`run 'gc bd list --bogus'`,
	} {
		findings := ScanUnknownFlags([]byte(line))
		if len(findings) != 1 || findings[0].Flag != "--bogus" || findings[0].Subcommand != "list" {
			t.Errorf("ScanUnknownFlags(%q) = %v, want exactly one finding --bogus on list", line, findings)
		}
	}
}

// TestScanUnknownFlagsCommandSubstitutionIsNotAPositional is round 1 (B): a
// balanced $(...) expands to arguments the scanner cannot see, so it is one
// opaque token that neither ends the invocation nor spends the budget (ready
// takes none).
func TestScanUnknownFlagsCommandSubstitutionIsNotAPositional(t *testing.T) {
	for _, line := range []string{
		`bd ready --exclude-label hold:mayor,hold:external $(quiet-window ready-args 2>/dev/null) --limit 0 --json`,
		`bd ready $(quiet-window ready-args) --json`,
	} {
		if findings := ScanUnknownFlags([]byte(line)); len(findings) != 0 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want no findings", line, findings)
		}
	}
	line := `bd ready --exclude-label hold:mayor $(quiet-window ready-args 2>/dev/null) --limitx 0 --json`
	findings := ScanUnknownFlags([]byte(line))
	if len(findings) != 1 || findings[0].Flag != "--limitx" || findings[0].Subcommand != "ready" {
		t.Errorf("ScanUnknownFlags(%q) = %v, want exactly one finding --limitx on ready", line, findings)
	}
}

// TestScanUnknownFlagsDepListTakesTwoIDs is round 1 (C): bd's own help and the
// fleet templates document `bd dep list <id> <id>` ("deps for both issues").
func TestScanUnknownFlagsDepListTakesTwoIDs(t *testing.T) {
	if line := "bd dep list <id> <id> --type=blocks --json"; len(ScanUnknownFlags([]byte(line))) != 0 {
		t.Errorf("ScanUnknownFlags(%q) = %v, want no findings", line, ScanUnknownFlags([]byte(line)))
	}
	line := "bd dep list <a> <b> --bogus"
	findings := ScanUnknownFlags([]byte(line))
	if len(findings) != 1 || findings[0].Flag != "--bogus" || findings[0].Subcommand != "dep list" {
		t.Errorf("ScanUnknownFlags(%q) = %v, want exactly one finding --bogus on dep list", line, findings)
	}
}

// TestTokenizeJoinLookaheadIsBounded pins the cost bound on joining quoted and
// $(...) runs: a closer further away than 64 fields is not searched
// for, so a line of many unmatched openers costs linear time instead of
// rescanning to the end of the line for each one.
func TestTokenizeJoinLookaheadIsBounded(t *testing.T) {
	const maxJoinFields = 64 // the production lookahead bound
	filler := strings.Repeat("w ", maxJoinFields+10)
	for _, line := range []string{
		`--title "a ` + filler + `b"`,
		`bd ready $(a ` + filler + `b)`,
	} {
		tokens := tokenize(line)
		for _, tok := range tokens {
			if len(strings.Fields(tok)) > maxJoinFields {
				t.Errorf("tokenize(%.30q...) joined %d fields into one token, want at most %d", line, len(strings.Fields(tok)), maxJoinFields)
			}
		}
	}
	if got := tokenize(`bd create "one two three" --json`); !reflect.DeepEqual(got, []string{"bd", "create", "one two three", "--json"}) {
		t.Errorf("tokenize joined a short quoted title wrongly: %q", got)
	}
}

// TestScanUnknownFlagsInlineQuotedValueAndQuotedCommandAfterBoolFlag covers two
// joins: an inline quoted value (--title="one two") is one argument, so its
// second word does not spend the positional budget and hide a later typo; and
// a quoted run that opens with a bd command stays scannable even after a
// boolean option such as "echo -n", while a title merely containing "bd"
// after a value flag is still joined.
func TestScanUnknownFlagsInlineQuotedValueAndQuotedCommandAfterBoolFlag(t *testing.T) {
	cases := []struct {
		line, sub, want string
	}{
		{`bd update abc --title="one two" --bogus`, "update", "--bogus"},
		{`echo -n "bd list --bogus"`, "list", "--bogus"},
		{`echo -n "gc bd list --bogus"`, "list", "--bogus"},
	}
	for _, tc := range cases {
		findings := ScanUnknownFlags([]byte(tc.line))
		if len(findings) != 1 || findings[0].Flag != tc.want || findings[0].Subcommand != tc.sub {
			t.Errorf("ScanUnknownFlags(%q) = %v, want exactly one finding %s on %q", tc.line, findings, tc.want, tc.sub)
		}
	}
	for _, line := range []string{
		`bd update abc --title='one two' --json`,
		`bd create "t" --title "fix bd list bug" --json`,
	} {
		if findings := ScanUnknownFlags([]byte(line)); len(findings) != 0 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want no findings", line, findings)
		}
	}
}

// bd's "mol wisp" has children ("gc", "list") that carry flags the parent does
// not: the fleet's patrol templates run `bd mol wisp gc --age 3h --exclude-type
// agent,rig` and `bd mol wisp list --all --type patrol`. Each is its own
// manifest key, sourced from `bd mol wisp <child> --help`.
func TestThreeTokenSubcommandFlagSets(t *testing.T) {
	for _, flag := range []string{"--age", "--exclude-type"} {
		if !ValueFlags("mol wisp gc")[flag] {
			t.Errorf(`ValueFlags("mol wisp gc")[%q] = false, want true`, flag)
		}
	}
	for _, flag := range []string{"--all", "--closed", "--dry-run", "-f", "--force"} {
		if !BoolFlags("mol wisp gc")[flag] {
			t.Errorf(`BoolFlags("mol wisp gc")[%q] = false, want true`, flag)
		}
	}
	if !ValueFlags("mol wisp list")["--type"] {
		t.Error(`ValueFlags("mol wisp list")["--type"] = false, want true`)
	}
	if !BoolFlags("mol wisp list")["--all"] {
		t.Error(`BoolFlags("mol wisp list")["--all"] = false, want true`)
	}
	// The parent's own flags are not inherited by the children: bd rejects
	// `bd mol wisp gc --var x=y`.
	if ValueFlags("mol wisp gc")["--var"] {
		t.Error(`ValueFlags("mol wisp gc")["--var"] = true, want false`)
	}
	if ValueFlags("mol wisp")["--age"] {
		t.Error(`ValueFlags("mol wisp")["--age"] = true, want false`)
	}
}

func TestMatchSubcommandPrefersThreeTokenKey(t *testing.T) {
	cases := []struct {
		name         string
		tokens       []string
		wantKey      string
		wantConsumed int
		wantOK       bool
	}{
		{"three-token gc", []string{"mol", "wisp", "gc", "--age", "3h"}, "mol wisp gc", 3, true},
		{"three-token list", []string{"mol", "wisp", "list", "--json"}, "mol wisp list", 3, true},
		{"parent with a formula positional stays two-token", []string{"mol", "wisp", "mol-deacon-patrol"}, "mol wisp", 2, true},
		{"parent alone", []string{"mol", "wisp"}, "mol wisp", 2, true},
		{"two-token", []string{"mol", "pour", "mol-x"}, "mol pour", 2, true},
		{"one-token", []string{"update", "<id>"}, "update", 1, true},
		{"unknown", []string{"formula", "show", "x"}, "", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, consumed, ok := matchSubcommand(tc.tokens, 0)
			if key != tc.wantKey || consumed != tc.wantConsumed || ok != tc.wantOK {
				t.Errorf("matchSubcommand(%v, 0) = (%q, %d, %v), want (%q, %d, %v)",
					tc.tokens, key, consumed, ok, tc.wantKey, tc.wantConsumed, tc.wantOK)
			}
		})
	}
}

func TestScanUnknownFlagsAcceptsThreeTokenSubcommandFlags(t *testing.T) {
	cases := []string{
		`bd mol wisp gc --age 3h --exclude-type agent,rig`,
		`bd mol wisp gc --age foo --exclude-type bar`,
		"`bd mol wisp gc --age 1m --dry-run`",
		`gc bd mol wisp gc --closed --force --exclude-type mol`,
		`gc bd --rig {{.Rig}} mol wisp gc --age 24h`,
		`bd mol wisp list --json`,
		`bd mol wisp list --all --type patrol --json`,
		`gc bd mol wisp list --all`,
	}
	for _, line := range cases {
		if findings := ScanUnknownFlags([]byte(line)); len(findings) != 0 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want no findings", line, findings)
		}
	}
}

func TestScanUnknownFlagsDetectsTypoInThreeTokenSubcommand(t *testing.T) {
	cases := []struct {
		line    string
		wantSub string
		wantFlg string
	}{
		{`bd mol wisp gc --agee 3h`, "mol wisp gc", "--agee"},
		{`bd mol wisp list --tpye patrol`, "mol wisp list", "--tpye"},
		// Flags that belong to a sibling compound key are not valid here.
		{`bd mol wisp gc --var x=y`, "mol wisp gc", "--var"},
		{`bd mol wisp mol-deacon-patrol --age 3h`, "mol wisp", "--age"},
	}
	for _, tc := range cases {
		findings := ScanUnknownFlags([]byte(tc.line))
		if len(findings) != 1 {
			t.Errorf("ScanUnknownFlags(%q) = %v, want exactly 1 finding", tc.line, findings)
			continue
		}
		if findings[0].Subcommand != tc.wantSub || findings[0].Flag != tc.wantFlg {
			t.Errorf("ScanUnknownFlags(%q) = %+v, want subcommand %q flag %q",
				tc.line, findings[0], tc.wantSub, tc.wantFlg)
		}
	}
}

// The parent form still takes its own flags once three-token resolution is in
// place: `bd mol wisp <formula> --var k=v` is how patrols are started.
func TestScanUnknownFlagsParentWispFormStillValidated(t *testing.T) {
	line := `bd mol wisp mol-deacon-patrol --var rig=x`
	if findings := ScanUnknownFlags([]byte(line)); len(findings) != 0 {
		t.Errorf("ScanUnknownFlags(%q) = %v, want no findings", line, findings)
	}
}

// bd does not abbreviate flags: live `bd list --stat open` and
// `bd create --lab x` both fail with "unknown flag" (bd 1.3.2). The valid
// short spelling `--label` on create is a hidden alias carried in the pinned
// table, not a prefix of `--labels`. Treating a prefix as valid would make the
// lint accept invocations bd rejects, so a prefix must stay a finding.
func TestScanUnknownFlagsDoesNotAcceptFlagPrefixes(t *testing.T) {
	cases := []struct {
		line    string
		wantSub string
		wantFlg string
	}{
		{`bd list --stat open`, "list", "--stat"},
		{`bd create "t" --lab x`, "create", "--lab"},
		{`bd mol wisp gc --exclude-t agent`, "mol wisp gc", "--exclude-t"},
	}
	for _, tc := range cases {
		findings := ScanUnknownFlags([]byte(tc.line))
		if len(findings) != 1 || findings[0].Subcommand != tc.wantSub || findings[0].Flag != tc.wantFlg {
			t.Errorf("ScanUnknownFlags(%q) = %v, want one finding for %s on %q", tc.line, findings, tc.wantFlg, tc.wantSub)
		}
	}
	if findings := ScanUnknownFlags([]byte(`bd create "t" --label area/docs`)); len(findings) != 0 {
		t.Errorf("hidden alias --label on create = %v, want no findings", findings)
	}
}

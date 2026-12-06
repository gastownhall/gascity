package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

func TestParseControlReadyQueryRecognizesGeneratedQuery(t *testing.T) {
	// Dir+Name shaped so QualifiedName is a rig-scoped, binding-qualified
	// name ("fixture/core.control-dispatcher"): this is the only shape that
	// produces a non-empty bare-route alias (see TestControlDispatcherBareRoute).
	query := workflowServeControlReadyQuery(config.Agent{Name: "core.control-dispatcher", Dir: "fixture"}, "gascity--control-dispatcher")
	parsed, ok := parseControlReadyQuery(query)
	if !ok {
		t.Fatalf("parseControlReadyQuery: not recognized: %q", query)
	}
	if parsed.target != "fixture/core.control-dispatcher" {
		t.Errorf("target = %q, want %q", parsed.target, "fixture/core.control-dispatcher")
	}
	if parsed.controlSessionName != "gascity--control-dispatcher" {
		t.Errorf("controlSessionName = %q, want %q", parsed.controlSessionName, "gascity--control-dispatcher")
	}
	if parsed.bareTarget != "fixture/control-dispatcher" {
		t.Errorf("bareTarget = %q, want %q", parsed.bareTarget, "fixture/control-dispatcher")
	}
	if parsed.includeEphemeral {
		t.Errorf("includeEphemeral = true, want false (bd-1.0.4 default)")
	}
}

func TestParseControlReadyQueryIncludeEphemeralWhenBD105(t *testing.T) {
	query := workflowServeControlReadyQueryForBeads(
		config.Agent{Name: config.ControlDispatcherAgentName, Dir: "gascity"},
		config.BeadsConfig{BDCompatibility: config.BeadsBDCompatibility105},
	)
	parsed, ok := parseControlReadyQuery(query)
	if !ok {
		t.Fatalf("parseControlReadyQuery: not recognized")
	}
	if !parsed.includeEphemeral {
		t.Errorf("includeEphemeral = false, want true under bd-1.0.5 compatibility")
	}
}

func TestParseControlReadyQueryRejectsNonControlQuery(t *testing.T) {
	for _, q := range []string{
		"",
		"bd ready --json --limit=20",
		"GC_CONTROL_TARGET=core.control-dispatcher sh -c 'bd ready'", // missing the BD_EXPORT_AUTO=false marker prefix
	} {
		if _, ok := parseControlReadyQuery(q); ok {
			t.Errorf("parseControlReadyQuery(%q) = ok, want not recognized", q)
		}
	}
}

func TestControlReadyCandidatesPrecedenceDedupAndLegacyExpansion(t *testing.T) {
	query := workflowServeControlReadyQuery(config.Agent{Name: config.ControlDispatcherAgentName, Dir: "gascity"})
	parsed, ok := parseControlReadyQuery(query)
	if !ok {
		t.Fatalf("parseControlReadyQuery: not recognized")
	}
	envList := []string{
		"GC_SESSION_NAME=gascity--control-dispatcher",
		"GC_ALIAS=gascity/control-dispatcher",
	}

	got := controlReadyCandidates(parsed, envList)
	want := []string{
		"gascity--control-dispatcher",
		"gascity--workflow-control",
		"gascity/control-dispatcher",
		"gascity/workflow-control",
	}
	if !stringSlicesEqual(got, want) {
		t.Fatalf("controlReadyCandidates = %#v, want %#v", got, want)
	}
}

func TestControlReadyCandidatesSkipsEmptySlots(t *testing.T) {
	// "control-dispatcher" itself ends in the literal suffix "control-dispatcher",
	// so it also produces the bare "workflow-control" legacy variant.
	parsed := parsedControlReadyQuery{target: "control-dispatcher"}
	got := controlReadyCandidates(parsed, nil)
	want := []string{"control-dispatcher", "workflow-control"}
	if !stringSlicesEqual(got, want) {
		t.Fatalf("controlReadyCandidates = %#v, want %#v", got, want)
	}
}

func TestControlReadyRoutesFiltersEmptyAliases(t *testing.T) {
	parsed := parsedControlReadyQuery{target: "core.control-dispatcher", bareTarget: "control-dispatcher"}
	got := controlReadyRoutes(parsed)
	want := []string{"core.control-dispatcher", "control-dispatcher"}
	if !stringSlicesEqual(got, want) {
		t.Fatalf("controlReadyRoutes = %#v, want %#v", got, want)
	}
}

func TestFilterReadyByAssigneeExcludesEpicAndOtherAssignees(t *testing.T) {
	ready := []beads.Bead{
		{ID: "ga-epic-leak", Assignee: "cand", Type: "epic"},
		{ID: "ga-ready", Assignee: "cand", Type: "task"},
		{ID: "ga-other", Assignee: "someone-else", Type: "task"},
	}
	got := filterReadyByAssignee(ready, "cand", workflowServeScanLimit)
	if len(got) != 1 || got[0].ID != "ga-ready" {
		t.Fatalf("filterReadyByAssignee = %#v, want only ga-ready", got)
	}
}

func TestFilterReadyByAssigneeRespectsLimit(t *testing.T) {
	ready := make([]beads.Bead, 0, 5)
	for i := 0; i < 5; i++ {
		ready = append(ready, beads.Bead{ID: strings.Repeat("z", i+1), Assignee: "cand", Type: "task"})
	}
	got := filterReadyByAssignee(ready, "cand", 2)
	if len(got) != 2 {
		t.Fatalf("filterReadyByAssignee len = %d, want 2", len(got))
	}
}

func TestFilterReadyByRouteRequiresUnassignedAndSortsOldestFirst(t *testing.T) {
	newer := time.Unix(200, 0)
	older := time.Unix(100, 0)
	ready := []beads.Bead{
		{ID: "ga-assigned-routed", CreatedAt: older, Assignee: "someone", Metadata: map[string]string{beadmeta.RunTargetMetadataKey: "core/control-dispatcher"}},
		{ID: "ga-newer", CreatedAt: newer, Metadata: map[string]string{beadmeta.RunTargetMetadataKey: "core/control-dispatcher"}},
		{ID: "ga-older", CreatedAt: older, Metadata: map[string]string{beadmeta.RunTargetMetadataKey: "core/control-dispatcher"}},
		{ID: "ga-epic-routed", CreatedAt: older, Type: "epic", Metadata: map[string]string{beadmeta.RunTargetMetadataKey: "core/control-dispatcher"}},
		{ID: "ga-other-route", CreatedAt: older, Metadata: map[string]string{beadmeta.RunTargetMetadataKey: "other"}},
	}
	got := filterReadyByRoute(ready, beadmeta.RunTargetMetadataKey, "core/control-dispatcher")
	want := []string{"ga-older", "ga-newer"}
	if !stringSlicesEqual(beadIDs(got), want) {
		t.Fatalf("filterReadyByRoute = %#v, want %#v", beadIDs(got), want)
	}
}

func TestMergeControlReadyGroupsDedupsPreservingFirstOccurrence(t *testing.T) {
	assigned := []beads.Bead{
		{ID: "ga-z-assigned"},
		{ID: "ga-dup", Metadata: map[string]string{"source": "assigned"}},
	}
	runTargetRouted := []beads.Bead{
		{ID: "ga-a-routed"},
		{ID: "ga-route-dup", Metadata: map[string]string{"source": "run-target"}},
	}
	routedToRouted := []beads.Bead{
		{ID: "ga-route-dup", Metadata: map[string]string{"source": "routed-to"}},
	}

	got := mergeControlReadyGroups(assigned, runTargetRouted, routedToRouted)
	wantIDs := []string{"ga-z-assigned", "ga-dup", "ga-a-routed", "ga-route-dup"}
	if !stringSlicesEqual(beadIDs(got), wantIDs) {
		t.Fatalf("mergeControlReadyGroups ids = %#v, want %#v", beadIDs(got), wantIDs)
	}
	for _, b := range got {
		if b.ID == "ga-route-dup" && b.Metadata["source"] != "run-target" {
			t.Fatalf("ga-route-dup source = %q, want first-seen %q", b.Metadata["source"], "run-target")
		}
	}
}

func TestMergeControlReadyGroupsSkipsInstantiatingWithoutMarkingSeen(t *testing.T) {
	assigned := []beads.Bead{
		{ID: "ga-instantiating-assigned", Metadata: map[string]string{beadmeta.InstantiatingMetadataKey: "true"}},
		{ID: "ga-assigned", Metadata: map[string]string{"gc.kind": "retry"}},
	}
	runTargetRouted := []beads.Bead{
		{ID: "ga-instantiating-routed", Metadata: map[string]string{beadmeta.InstantiatingMetadataKey: "true"}},
		{ID: "ga-routed", Metadata: map[string]string{"gc.kind": "scope-check"}},
	}
	// A later group re-surfacing the SAME id without the instantiating tag
	// must still be admitted -- the shell's jq reduce never marks an
	// instantiating occurrence as "seen".
	laterNonInstantiating := []beads.Bead{
		{ID: "ga-instantiating-assigned", Metadata: map[string]string{"gc.kind": "now-real"}},
	}

	got := mergeControlReadyGroups(assigned, runTargetRouted, laterNonInstantiating)
	wantIDs := []string{"ga-assigned", "ga-routed", "ga-instantiating-assigned"}
	if !stringSlicesEqual(beadIDs(got), wantIDs) {
		t.Fatalf("mergeControlReadyGroups ids = %#v, want %#v", beadIDs(got), wantIDs)
	}
}

// TestEvaluateControlReadyMatchesShellQueryPriority ports
// TestWorkflowServeControlReadyQueryPreservesQueryPriorityWhenMerging's
// scenario (cmd_convoy_dispatch_test.go) at the Go level: given the same
// parsed query + env, and a ready set shaped like what the per-leg Ready
// reads or the batched fallback would return, evaluateControlReady must merge candidates
// before routes and drop later ID duplicates exactly like the shell's jq
// reduce does.
func TestEvaluateControlReadyMatchesShellQueryPriority(t *testing.T) {
	query := workflowServeControlReadyQuery(config.Agent{Name: config.ControlDispatcherAgentName, Dir: "gascity"})
	parsed, ok := parseControlReadyQuery(query)
	if !ok {
		t.Fatalf("parseControlReadyQuery: not recognized")
	}
	envList := []string{
		"GC_SESSION_NAME=gascity--control-dispatcher",
		"GC_ALIAS=gascity/control-dispatcher",
	}
	ready := []beads.Bead{
		{ID: "ga-z-assigned", Assignee: "gascity--control-dispatcher"},
		{ID: "ga-dup", Assignee: "gascity--control-dispatcher", Metadata: map[string]string{"source": "assigned"}},
		{ID: "ga-a-routed", Metadata: map[string]string{beadmeta.RunTargetMetadataKey: "gascity/control-dispatcher"}},
		{ID: "ga-route-dup", Metadata: map[string]string{beadmeta.RunTargetMetadataKey: "gascity/control-dispatcher", "source": "run-target"}},
		{ID: "ga-route-dup-2", Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "gascity/control-dispatcher"}},
	}
	// ga-route-dup also appears as a routed_to match with different content;
	// the run_target occurrence (checked first) must win.
	ready = append(ready, beads.Bead{ID: "ga-route-dup", Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "gascity/control-dispatcher", "source": "routed-to"}})

	got := evaluateControlReady(ready, parsed, envList)
	wantIDs := []string{"ga-z-assigned", "ga-dup", "ga-a-routed", "ga-route-dup", "ga-route-dup-2"}
	if !stringSlicesEqual(beadIDs(got), wantIDs) {
		t.Fatalf("evaluateControlReady ids = %#v, want %#v", beadIDs(got), wantIDs)
	}
	for _, b := range got {
		if b.ID == "ga-route-dup" && b.Metadata["source"] != "run-target" {
			t.Fatalf("ga-route-dup source = %q, want first-seen %q", b.Metadata["source"], "run-target")
		}
	}
}

func TestEvaluateControlReadyExcludesEpicAndInstantiating(t *testing.T) {
	query := workflowServeControlReadyQuery(config.Agent{Name: config.ControlDispatcherAgentName, Dir: "gascity"})
	parsed, ok := parseControlReadyQuery(query)
	if !ok {
		t.Fatalf("parseControlReadyQuery: not recognized")
	}
	envList := []string{
		"GC_SESSION_NAME=gascity--control-dispatcher",
		"GC_ALIAS=gascity/control-dispatcher",
	}
	ready := []beads.Bead{
		{ID: "ga-epic-leak", Assignee: "gascity--control-dispatcher", Type: "epic"},
		{ID: "ga-ready", Assignee: "gascity--control-dispatcher", Type: "task"},
		{ID: "ga-instantiating-routed", Metadata: map[string]string{beadmeta.RunTargetMetadataKey: "gascity/control-dispatcher", beadmeta.InstantiatingMetadataKey: "true"}},
		{ID: "ga-routed", Metadata: map[string]string{beadmeta.RunTargetMetadataKey: "gascity/control-dispatcher", "gc.kind": "scope-check"}},
	}

	got := evaluateControlReady(ready, parsed, envList)
	wantIDs := []string{"ga-ready", "ga-routed"}
	if !stringSlicesEqual(beadIDs(got), wantIDs) {
		t.Fatalf("evaluateControlReady ids = %#v, want %#v", beadIDs(got), wantIDs)
	}
}

func beadIDs(items []beads.Bead) []string {
	out := make([]string, len(items))
	for i, b := range items {
		out[i] = b.ID
	}
	return out
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// --- End-to-end: nextWorkflowServeBeads wiring (per-leg Ready + fallback) ---

// setUpControlReadyFileStoreCity builds a scope-local FileStore-backed city
// so tryControlReadyScan's leg read answers in-process without any bd/dolt
// process at all, and returns the opened
// store for seeding fixture beads directly.
func setUpControlReadyFileStoreCity(t *testing.T) (cityDir string, store *beads.FileStore) {
	t.Helper()
	configureIsolatedRuntimeEnv(t)
	t.Setenv("GC_BEADS", "file")

	cityDir = t.TempDir()
	if err := ensureScopedFileStoreLayout(cityDir); err != nil {
		t.Fatalf("ensureScopedFileStoreLayout: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	if err := ensurePersistedScopeLocalFileStore(cityDir); err != nil {
		t.Fatalf("ensurePersistedScopeLocalFileStore: %v", err)
	}
	store, err := openScopeLocalFileStore(cityDir)
	if err != nil {
		t.Fatalf("openScopeLocalFileStore: %v", err)
	}
	return cityDir, store
}

// noBDOnPathForTest ensures no bd (or bd stub) is reachable via PATH, so a
// test can prove a code path made zero subprocess calls: any shell-out would
// fail with "command not found" rather than silently succeeding.
func noBDOnPathForTest(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
}

func TestTryControlReadyScanAnswersFileLegWithZeroSubprocessCalls(t *testing.T) {
	cityDir, store := setUpControlReadyFileStoreCity(t)
	noBDOnPathForTest(t)

	target := "gascity/control-dispatcher"
	ready, err := store.Create(beads.Bead{Assignee: target, Type: "task"})
	if err != nil {
		t.Fatalf("create ready bead: %v", err)
	}
	epic, err := store.Create(beads.Bead{Assignee: target, Type: "epic"})
	if err != nil {
		t.Fatalf("create epic bead: %v", err)
	}
	routed, err := store.Create(beads.Bead{Metadata: map[string]string{beadmeta.RoutedToMetadataKey: target}})
	if err != nil {
		t.Fatalf("create routed bead: %v", err)
	}

	agentCfg := config.Agent{Name: config.ControlDispatcherAgentName, Dir: "gascity"}
	query := workflowServeControlReadyQuery(agentCfg)

	queue, handled, err := tryControlReadyScan(query, cityDir, nil)
	if err != nil {
		t.Fatalf("tryControlReadyScan: %v", err)
	}
	if !handled {
		t.Fatalf("tryControlReadyScan: handled = false, want true for a control-ready query")
	}

	var gotIDs []string
	for _, b := range queue {
		gotIDs = append(gotIDs, b.ID)
	}
	wantIDs := []string{ready.ID, routed.ID}
	if !stringSlicesEqual(gotIDs, wantIDs) {
		t.Fatalf("queue ids = %#v, want %#v (epic bead %s must be excluded)", gotIDs, wantIDs, epic.ID)
	}
}

func TestTryControlReadyScanReturnsUnhandledForNonControlQuery(t *testing.T) {
	cityDir := t.TempDir()
	_, handled, err := tryControlReadyScan("bd ready --json --limit=20", cityDir, nil)
	if handled {
		t.Fatalf("handled = true, want false for a non-control-ready query")
	}
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

// TestTryControlReadyScanMakesOneBDCallPerBdLeg pins the scan's cost on a
// bd-backed scope (ga-vnycm2.19): the whole tick is one `bd ready` call -- not
// the shell script's N per-candidate/route calls, and not the four-list prime
// plus ready projection the snapshot it replaced paid on every scan.
func TestTryControlReadyScanMakesOneBDCallPerBdLeg(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}

	tmp := t.TempDir()
	logPath := filepath.Join(tmp, "bd.log")
	bdPath := filepath.Join(tmp, "bd")
	target := "gascity/control-dispatcher"
	script := fmt.Sprintf(`#!/bin/sh
set -eu
printf '%%s\n' "$*" >> "%s"
case "$1" in
  ready)
    printf '[{"id":"ga-ready","status":"open","issue_type":"task","assignee":"%s"}]'
    ;;
  *)
    printf '[]'
    ;;
esac
`, logPath, target)
	if err := os.WriteFile(bdPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake bd: %v", err)
	}
	t.Setenv("PATH", tmp+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GC_BEADS", "bd")

	agentCfg := config.Agent{Name: config.ControlDispatcherAgentName, Dir: "gascity"}
	query := workflowServeControlReadyQuery(agentCfg)

	queue, handled, err := tryControlReadyScan(query, cityDir, nil)
	if err != nil {
		t.Fatalf("tryControlReadyScan: %v", err)
	}
	if !handled {
		t.Fatalf("handled = false, want true")
	}
	if len(queue) != 1 || queue[0].ID != "ga-ready" {
		t.Fatalf("queue = %#v, want single ga-ready bead", queue)
	}

	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read bd log: %v", err)
	}
	calls := strings.Split(strings.TrimSpace(string(logData)), "\n")
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "ready ") || !strings.Contains(calls[0], "--include-ephemeral") {
		t.Fatalf("bd calls = %q, want exactly one `bd ready --include-ephemeral` call per scan", calls)
	}
}

// TestControlReadyFallbackReadyLogsWhenResultHitsLimit is ga-bbj6wv Finding 1:
// a fallback batch that comes back at exactly controlReadyFallbackLimit is a
// truncation signal (some candidate/route may have been starved of ready
// beads that exist but didn't fit) and must be observable, not silent.
func TestControlReadyFallbackReadyLogsWhenResultHitsLimit(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	tmp := t.TempDir()

	items := make([]map[string]string, controlReadyFallbackLimit)
	for i := range items {
		items[i] = map[string]string{"id": fmt.Sprintf("ga-fallback-%d", i)}
	}
	payload, err := json.Marshal(items)
	if err != nil {
		t.Fatalf("marshal fixture beads: %v", err)
	}
	payloadPath := filepath.Join(tmp, "payload.json")
	if err := os.WriteFile(payloadPath, payload, 0o644); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	installFakeBdOnPath(t, fmt.Sprintf("#!/bin/sh\ncat %q\n", payloadPath), map[string]nativeFakeBdReply{"": {StdoutFile: payloadPath}})
	t.Setenv("GC_BEADS", "bd")

	var logBuf bytes.Buffer
	restore := captureLogOutput(&logBuf)
	defer restore()

	dir := t.TempDir()
	result, err := controlReadyFallbackReady(dir, dir, nil, false)
	if err != nil {
		t.Fatalf("controlReadyFallbackReady: %v", err)
	}
	if len(result) != controlReadyFallbackLimit {
		t.Fatalf("len(result) = %d, want %d", len(result), controlReadyFallbackLimit)
	}
	if !strings.Contains(logBuf.String(), "may be truncated") {
		t.Fatalf("expected a truncation warning in log output, got: %q", logBuf.String())
	}
	if !strings.Contains(logBuf.String(), dir) {
		t.Fatalf("expected log to name the dir %q, got: %q", dir, logBuf.String())
	}
}

// TestControlReadyFallbackReadyNoWarningBelowLimit is the negative case: a
// batch below the limit is a complete result, not a truncation signal, and
// must not log anything.
func TestControlReadyFallbackReadyNoWarningBelowLimit(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	installFakeBdOnPath(t, "#!/bin/sh\nprintf '[{\"id\":\"ga-fallback-only\"}]'\n", map[string]nativeFakeBdReply{"": {Stdout: `[{"id":"ga-fallback-only"}]`}})
	t.Setenv("GC_BEADS", "bd")

	var logBuf bytes.Buffer
	restore := captureLogOutput(&logBuf)
	defer restore()

	dir := t.TempDir()
	result, err := controlReadyFallbackReady(dir, dir, nil, false)
	if err != nil {
		t.Fatalf("controlReadyFallbackReady: %v", err)
	}
	if len(result) != 1 {
		t.Fatalf("len(result) = %d, want 1", len(result))
	}
	if logBuf.Len() != 0 {
		t.Fatalf("expected no log output below the limit, got: %q", logBuf.String())
	}
}

func TestNextWorkflowServeBeadsNonControlQueryUsesOriginalShellPath(t *testing.T) {
	installFakeBdOnPath(t, `#!/bin/sh
printf '[{"id":"ga-plain"}]'
`, map[string]nativeFakeBdReply{"": {Stdout: `[{"id":"ga-plain"}]`}})

	got, err := nextWorkflowServeBeads("bd ready --json --limit=20", t.TempDir(), nil)
	if err != nil {
		t.Fatalf("nextWorkflowServeBeads: %v", err)
	}
	if len(got) != 1 || got[0].ID != "ga-plain" {
		t.Fatalf("nextWorkflowServeBeads = %#v, want [{ga-plain}]", got)
	}
}

// installArgvLoggingFakeBd puts a fake `bd` on PATH that appends each
// invocation's argv to a log, one invocation per line, and returns the log's
// path. With refuseReadonly it refuses --readonly the way bd does on a Dolt
// proxied-server scope (proxy.readonly.unsupported); every invocation that gets
// past that check runs answer, a shell snippet that writes the reply.
func installArgvLoggingFakeBd(t *testing.T, refuseReadonly bool, answer string) string {
	t.Helper()
	tmp := t.TempDir()
	logPath := filepath.Join(tmp, "bd.log")
	refusal := ""
	if refuseReadonly {
		refusal = `for arg in "$@"; do
  if [ "$arg" = "--readonly" ]; then
    echo 'Error: proxy.readonly.unsupported: --readonly is not supported on a proxied-server store' >&2
    exit 1
  fi
done
`
	}
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\n%s%s\n", logPath, refusal, answer)
	if err := os.WriteFile(filepath.Join(tmp, "bd"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake bd: %v", err)
	}
	t.Setenv("PATH", tmp+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GC_BEADS", "bd")
	return logPath
}

// fakeBdReplyJSON is an answer snippet for installArgvLoggingFakeBd that
// prints payload verbatim.
func fakeBdReplyJSON(payload string) string {
	return "printf '%s' '" + payload + "'"
}

// readFakeBdCalls returns the logged argv of every fake bd invocation, split
// into tokens so assertions compare whole flags rather than substrings.
func readFakeBdCalls(t *testing.T, logPath string) [][]string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read bd log: %v", err)
	}
	var calls [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		calls = append(calls, strings.Fields(line))
	}
	return calls
}

// controlReadyFallbackArgv is the full bd argv the control-ready shell
// fallback is expected to run: the global flags, then the unchanged ready
// query.
func controlReadyFallbackArgv(readonly, includeEphemeral bool) []string {
	var argv []string
	if readonly {
		argv = append(argv, "--readonly")
	}
	argv = append(argv, "--sandbox", "ready", "--json",
		"--exclude-type="+controlReadyExcludeType,
		fmt.Sprintf("--limit=%d", controlReadyFallbackLimit))
	if includeEphemeral {
		argv = append(argv, "--include-ephemeral")
	}
	return argv
}

// writeScopeMetadataForTest writes scopeRoot's .beads/metadata.json.
func writeScopeMetadataForTest(t *testing.T, scopeRoot, metadata string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(scopeRoot, ".beads"), 0o755); err != nil {
		t.Fatalf("mkdir .beads: %v", err)
	}
	if err := os.WriteFile(scopeMetadataJSONPath(scopeRoot), []byte(metadata), 0o644); err != nil {
		t.Fatalf("write metadata.json: %v", err)
	}
}

const proxiedDoltScopeMetadata = `{"backend":"dolt","dolt_mode":"proxied-server"}`

// TestControlReadyFallbackReadyOmitsReadonlyOnProxiedScope is ga-p25uw4
// (#7358): bd refuses strict --readonly on a proxied-server Dolt scope with
// proxy.readonly.unsupported, so the fallback read there must drop --readonly
// (keeping --sandbox) or the control-dispatcher is never fed work.
func TestControlReadyFallbackReadyOmitsReadonlyOnProxiedScope(t *testing.T) {
	type scope struct {
		cityPath, dir, scopeRoot string
	}
	cases := []struct {
		name  string
		setup func(t *testing.T) scope
	}{
		{
			name: "city scope",
			setup: func(t *testing.T) scope {
				dir := t.TempDir()
				return scope{cityPath: dir, dir: dir, scopeRoot: dir}
			},
		},
		{
			name: "rig scope",
			setup: func(t *testing.T) scope {
				cityPath := t.TempDir()
				if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n"), 0o644); err != nil {
					t.Fatalf("write city.toml: %v", err)
				}
				rig := filepath.Join(cityPath, "rigs", "fixture")
				return scope{cityPath: cityPath, dir: rig, scopeRoot: rig}
			},
		},
		{
			name: "scope reached through a symlinked path",
			setup: func(t *testing.T) scope {
				realDir := t.TempDir()
				alias := filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(realDir, alias); err != nil {
					t.Fatalf("symlink scope alias: %v", err)
				}
				return scope{cityPath: alias, dir: alias, scopeRoot: realDir}
			},
		},
	}
	for _, tc := range cases {
		for _, includeEphemeral := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/includeEphemeral=%t", tc.name, includeEphemeral), func(t *testing.T) {
				configureIsolatedRuntimeEnv(t)
				logPath := installArgvLoggingFakeBd(t, true, fakeBdReplyJSON(`[{"id":"ga-proxied-ready"}]`))
				s := tc.setup(t)
				writeScopeMetadataForTest(t, s.scopeRoot, proxiedDoltScopeMetadata)
				if !scopeUsesProxiedDoltMode(s.cityPath, s.scopeRoot) {
					t.Fatalf("fixture scope %s is not classified proxied-server", s.scopeRoot)
				}

				result, err := controlReadyFallbackReady(s.dir, s.cityPath, nil, includeEphemeral)
				if err != nil {
					t.Fatalf("controlReadyFallbackReady on a proxied scope: %v", err)
				}
				if len(result) != 1 || result[0].ID != "ga-proxied-ready" {
					t.Fatalf("result = %#v, want single ga-proxied-ready bead", result)
				}
				calls := readFakeBdCalls(t, logPath)
				want := controlReadyFallbackArgv(false, includeEphemeral)
				if len(calls) != 1 || !stringSlicesEqual(calls[0], want) {
					t.Fatalf("bd calls = %q, want exactly one call with argv %q", calls, want)
				}
			})
		}
	}
}

// TestTryControlReadyScanFallsBackOnProxiedScopeWithoutReadonly drives the
// whole readiness scan for the generated control-ready query on a proxied
// city whose ready sources cannot be opened: the shell fallback it takes must
// feed the dispatcher its work instead of failing the scan.
func TestTryControlReadyScanFallsBackOnProxiedScopeWithoutReadonly(t *testing.T) {
	configureIsolatedRuntimeEnv(t)
	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	writeScopeMetadataForTest(t, cityDir, proxiedDoltScopeMetadata)

	target := "gascity/control-dispatcher"
	logPath := installArgvLoggingFakeBd(t, true, fakeBdReplyJSON(
		`[{"id":"ga-proxied-control","status":"open","issue_type":"task","assignee":"`+target+`"}]`))
	installControlReadyLegSourcesFn(t, func(string, string, *config.City) ([]beads.Store, []beads.Store, error) {
		return nil, nil, fmt.Errorf("opening control store: injected failure")
	})

	agentCfg := config.Agent{Name: config.ControlDispatcherAgentName, Dir: "gascity"}
	query := workflowServeControlReadyQuery(agentCfg)
	parsed, ok := parseControlReadyQuery(query)
	if !ok {
		t.Fatalf("parseControlReadyQuery did not recognize the generated query %q", query)
	}

	queue, handled, err := tryControlReadyScan(query, cityDir, nil)
	if err != nil {
		t.Fatalf("tryControlReadyScan: %v", err)
	}
	if !handled {
		t.Fatalf("handled = false, want true for the generated control-ready query")
	}
	if len(queue) != 1 || queue[0].ID != "ga-proxied-control" {
		t.Fatalf("queue = %#v, want single ga-proxied-control bead", queue)
	}
	calls := readFakeBdCalls(t, logPath)
	want := controlReadyFallbackArgv(false, parsed.includeEphemeral)
	if len(calls) != 1 || !stringSlicesEqual(calls[0], want) {
		t.Fatalf("bd calls = %q, want exactly one fallback call with argv %q", calls, want)
	}
}

// TestControlReadyFallbackReadyProxiedFailureStaysLoud pins that dropping
// --readonly on a proxied scope changes only the flags: an unrelated bd failure
// or unreadable output there is still an error, never an empty queue.
func TestControlReadyFallbackReadyProxiedFailureStaysLoud(t *testing.T) {
	cases := []struct {
		name   string
		answer string
	}{
		{name: "bd exits nonzero", answer: "echo 'Error: dolt sql-server unreachable' >&2\nexit 2"},
		{name: "bd prints malformed JSON", answer: fakeBdReplyJSON(`[{"id":"ga-truncated"`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configureIsolatedRuntimeEnv(t)
			logPath := installArgvLoggingFakeBd(t, true, tc.answer)
			dir := t.TempDir()
			writeScopeMetadataForTest(t, dir, proxiedDoltScopeMetadata)

			result, err := controlReadyFallbackReady(dir, dir, nil, false)
			if err == nil {
				t.Fatalf("controlReadyFallbackReady = %#v, nil error; want the bd failure surfaced", result)
			}
			if result != nil {
				t.Fatalf("result = %#v alongside error %v, want no partial result", result, err)
			}
			calls := readFakeBdCalls(t, logPath)
			want := controlReadyFallbackArgv(false, false)
			if len(calls) != 1 || !stringSlicesEqual(calls[0], want) {
				t.Fatalf("bd calls = %q, want exactly one call with argv %q and no retry", calls, want)
			}
		})
	}
}

// TestControlReadyFallbackReadyKeepsReadonlyOnDirectScope is the control for
// the proxied exception: every scope the classifier does not put on a Dolt
// proxied-server keeps the strict `bd --readonly --sandbox` fallback read.
func TestControlReadyFallbackReadyKeepsReadonlyOnDirectScope(t *testing.T) {
	cases := []struct {
		name string
		// cityTOML, when set, is written as the scope's city.toml; metadata,
		// when set, as its .beads/metadata.json.
		cityTOML string
		metadata string
	}{
		{name: "dolt server", metadata: `{"backend":"dolt","dolt_mode":"server"}`},
		{name: "dolt embedded", metadata: `{"backend":"dolt","dolt_mode":"embedded"}`},
		{name: "legacy city without metadata or init intent", cityTOML: "[workspace]\nname = \"test-city\"\n"},
		{
			name:     "doltlite with a stale proxied marker",
			cityTOML: "[workspace]\nname = \"test-city\"\n[beads]\nprovider = \"bd\"\nbackend = \"doltlite\"\n",
			metadata: `{"backend":"doltlite","dolt_mode":"proxied-server"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configureIsolatedRuntimeEnv(t)
			logPath := installArgvLoggingFakeBd(t, false, fakeBdReplyJSON(`[{"id":"ga-direct-ready"}]`))
			dir := t.TempDir()
			if tc.cityTOML != "" {
				if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(tc.cityTOML), 0o644); err != nil {
					t.Fatalf("write city.toml: %v", err)
				}
			}
			if tc.metadata != "" {
				writeScopeMetadataForTest(t, dir, tc.metadata)
			}
			if scopeUsesProxiedDoltMode(dir, dir) {
				t.Fatalf("fixture scope is classified proxied-server; it cannot control the direct path")
			}

			result, err := controlReadyFallbackReady(dir, dir, nil, false)
			if err != nil {
				t.Fatalf("controlReadyFallbackReady: %v", err)
			}
			if len(result) != 1 || result[0].ID != "ga-direct-ready" {
				t.Fatalf("result = %#v, want single ga-direct-ready bead", result)
			}
			calls := readFakeBdCalls(t, logPath)
			want := controlReadyFallbackArgv(true, false)
			if len(calls) != 1 || !stringSlicesEqual(calls[0], want) {
				t.Fatalf("bd calls = %q, want exactly one call with argv %q", calls, want)
			}
		})
	}
}

// TestDispatchFiltersSkipMoleculeFailedSteps encodes ga-68bpqu / #5833:
// markFailed stamps molecule_failed=true and clears the instantiating fence in
// one batch, so a step of a partially-instantiated workflow must stay unready
// on both the control-ready merge and the hook candidate filter. An
// in_progress failed step belongs to its claimant and stays visible to it.
func TestDispatchFiltersSkipMoleculeFailedSteps(t *testing.T) {
	failedStep := beads.Bead{ID: "ga-failed-step", Metadata: map[string]string{
		beadmeta.MoleculeFailedMetadataKey: "true",
		beadmeta.InstantiatingMetadataKey:  "",
	}}
	healthy := beads.Bead{ID: "ga-healthy", Metadata: map[string]string{"gc.kind": "retry"}}

	got := mergeControlReadyGroups([]beads.Bead{failedStep, healthy})
	if want := []string{"ga-healthy"}; !stringSlicesEqual(beadIDs(got), want) {
		t.Errorf("mergeControlReadyGroups ids = %#v, want %#v (molecule_failed step served)", beadIDs(got), want)
	}

	hookOut := `[{"id":"ga-failed-step","status":"open","metadata":{"molecule_failed":"true","gc.instantiating":""}},` +
		`{"id":"ga-healthy","status":"open"},` +
		`{"id":"ga-failed-claimed","status":"in_progress","assignee":"worker-1","metadata":{"molecule_failed":"true"}},` +
		`{"id":"ga-not-failed","status":"open","metadata":{"molecule_failed":"false"}},` +
		`{"id":"ga-odd-metadata","status":"open","metadata":"not-an-object"},` +
		`"not-an-object"]`
	filtered := filterUnreadyHookCandidates(hookOut, time.Now())
	if strings.Contains(filtered, "ga-failed-step") {
		t.Errorf("filterUnreadyHookCandidates kept open molecule_failed step: %s", filtered)
	}
	for _, keep := range []string{"ga-healthy", "ga-failed-claimed", "ga-not-failed", "ga-odd-metadata", "not-an-object"} {
		if !strings.Contains(filtered, keep) {
			t.Errorf("filterUnreadyHookCandidates dropped %s: %s", keep, filtered)
		}
	}
}

// TestControlReadyJQTwinSkipsMoleculeFailed executes the jq reduce sliced out
// of the shipped control-ready query and requires the ids the Go merge
// returns: a failed occurrence is skipped without being marked seen, and only
// the exact value "true" counts as failed.
func TestControlReadyJQTwinSkipsMoleculeFailed(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed; the control-ready shell query merges with jq")
	}
	query := workflowServeControlReadyQuery(config.Agent{Name: config.ControlDispatcherAgentName, Dir: "gascity"})
	program := controlReadyShellReduceProgram(t, query)

	assigned := []beads.Bead{
		{ID: "ga-failed-then-healthy", Metadata: map[string]string{
			beadmeta.MoleculeFailedMetadataKey: "true",
			beadmeta.InstantiatingMetadataKey:  "",
		}},
		{ID: "ga-healthy", Metadata: map[string]string{"gc.kind": "run"}},
		{ID: "ga-empty", Metadata: map[string]string{beadmeta.MoleculeFailedMetadataKey: ""}},
		{ID: "ga-false", Metadata: map[string]string{beadmeta.MoleculeFailedMetadataKey: "false"}},
		{ID: "ga-padded", Metadata: map[string]string{beadmeta.MoleculeFailedMetadataKey: " true "}},
		{ID: "ga-upper", Metadata: map[string]string{beadmeta.MoleculeFailedMetadataKey: "TRUE"}},
		{ID: "ga-no-metadata"},
	}
	routed := []beads.Bead{
		{ID: "ga-failed-routed", Metadata: map[string]string{beadmeta.MoleculeFailedMetadataKey: "true"}},
		{ID: "ga-failed-then-healthy", Metadata: map[string]string{"gc.kind": "now-healthy"}},
	}

	var stdin bytes.Buffer
	for _, group := range [][]beads.Bead{assigned, routed} {
		encoded, err := json.Marshal(group)
		if err != nil {
			t.Fatalf("marshal fixture group: %v", err)
		}
		stdin.Write(encoded)
		stdin.WriteByte('\n')
	}
	cmd := exec.Command("jq", "-s", program)
	cmd.Stdin = &stdin
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("jq -s %q: %v\n%s", program, err, out)
	}
	var shellMerged []beads.Bead
	if err := json.Unmarshal(out, &shellMerged); err != nil {
		t.Fatalf("decode jq output %q: %v", out, err)
	}

	want := []string{"ga-healthy", "ga-empty", "ga-false", "ga-padded", "ga-upper", "ga-no-metadata", "ga-failed-then-healthy"}
	goMerged := beadIDs(mergeControlReadyGroups(assigned, routed))
	if !stringSlicesEqual(goMerged, want) {
		t.Errorf("mergeControlReadyGroups ids = %#v, want %#v", goMerged, want)
	}
	if got := beadIDs(shellMerged); !stringSlicesEqual(got, goMerged) {
		t.Errorf("shipped jq reduce ids = %#v, Go merge ids = %#v: the two control-ready surfaces disagree", got, goMerged)
	}
}

// controlReadyShellReduceProgram slices the jq program out of the generated
// query as it ships (between `jq -s "` and `" "$tmp"`) and undoes the
// double-quote escaping workflowServeControlReadyQueryForBeads applies.
func controlReadyShellReduceProgram(t *testing.T, query string) string {
	t.Helper()
	const openMarker, closeMarker = `jq -s "`, `" "$tmp"`
	start := strings.Index(query, openMarker)
	if start < 0 {
		t.Fatalf("generated control-ready query has no jq -s merge:\n%s", query)
	}
	rest := query[start+len(openMarker):]
	end := strings.Index(rest, closeMarker)
	if end < 0 {
		t.Fatalf("generated control-ready query's jq program is unterminated:\n%s", query)
	}
	program := rest[:end]
	program = strings.ReplaceAll(program, `\$`, `$`)
	program = strings.ReplaceAll(program, `\"`, `"`)
	program = strings.ReplaceAll(program, `\\`, `\`)
	return program
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/session"
)

// hookLegCity is a single-store city with one rig, driven end to end through
// `gc hook --claim`: the generated work_query runs in a shell, its `gc ready` is
// this test binary re-executed as gc over the city's file stores, and claims run
// through a fake bd over the same stores, so a claim in a workspace that does
// not hold the bead answers not found, as bd does.
type hookLegCity struct {
	cityDir, rigDir string
	// owner is each work bead's store root.
	owner map[string]string
	// reads is the file the gc wrapper appends one `gc ready` call to, as
	// "<GC_STORE_ROOT>\t<answer>".
	reads string
	// claims is every `bd update --claim`, as "<workspace>\t<bead id>".
	claims []string
}

const hookLegRigAgent = "seat-rig/seat"

func newHookLegCity(t *testing.T) *hookLegCity {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake gc and bd are POSIX shell scripts")
	}
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_BEADS", "file")

	cityDir := t.TempDir()
	c := &hookLegCity{
		cityDir: cityDir,
		rigDir:  filepath.Join(cityDir, "seat-rig"),
		owner:   map[string]string{},
		reads:   filepath.Join(t.TempDir(), "gc-ready-calls"),
	}
	for _, dir := range []string{filepath.Join(c.cityDir, ".gc"), filepath.Join(c.rigDir, ".gc")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cityToml := `[workspace]
name = "leg-city"

[[rigs]]
name = "seat-rig"
path = ` + strconv.Quote(c.rigDir) + `
prefix = "sr"

[[agent]]
name = "boss"
scope = "city"

[[agent]]
name = "seat"
dir = "seat-rig"

[[agent]]
name = "solo"

[[agent]]
name = "custom"
scope = "city"
work_query = "gc ready --json --limit=0 --metadata-field gc.routed_to=custom"
`
	if err := os.WriteFile(filepath.Join(c.cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY", c.cityDir)
	// Without this layout a file-backed city and its rigs share one store.
	if err := ensureScopedFileStoreLayout(c.cityDir); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{c.cityDir, c.rigDir} {
		if err := ensurePersistedScopeLocalFileStore(dir); err != nil {
			t.Fatal(err)
		}
	}

	bin := t.TempDir()
	realGC := reexecGCTestBinaryForTests(t)
	writeHookLegScript(t, filepath.Join(bin, "gc"), `#!/bin/sh
[ "$1" = ready ] || exec '`+realGC+`' "$@"
out=$('`+realGC+`' "$@"); rc=$?
printf '%s\t%s\n' "$GC_STORE_ROOT" "$(printf '%s' "$out" | tr -d '\n')" >> '`+c.reads+`'
printf '%s\n' "$out"
exit $rc
`)
	// The single-store crash-recovery tier is `bd list --status in_progress`,
	// and `bd query` reads its ephemeral rows.
	writeHookLegScript(t, filepath.Join(bin, "bd"), `#!/bin/sh
[ "$1" = query ] && { echo '[]'; exit 0; }
[ "$1" = list ] || { echo "fake bd: unexpected $*" >&2; exit 97; }
if [ -f "$GC_STORE_ROOT/fake-in-progress.json" ]; then cat "$GC_STORE_ROOT/fake-in-progress.json"; else echo '[]'; fi
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	original := hookClaimCommandRunnerWithEnvContext
	t.Cleanup(func() { hookClaimCommandRunnerWithEnvContext = original })
	hookClaimCommandRunnerWithEnvContext = func(_ context.Context, env map[string]string) beads.CommandRunner {
		return func(dir, name string, args ...string) ([]byte, error) {
			return c.bd(t, env["BEADS_ACTOR"], dir, name, args)
		}
	}
	return c
}

func writeHookLegScript(t *testing.T, path, script string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (c *hookLegCity) store(t *testing.T, root string) beads.Store {
	t.Helper()
	store, err := openStoreAtForCity(root, c.cityDir)
	if err != nil {
		t.Fatalf("open store at %s: %v", root, err)
	}
	return store
}

// bd answers the claim path's bd commands for the workspace at dir.
func (c *hookLegCity) bd(t *testing.T, actor, dir, name string, args []string) ([]byte, error) {
	t.Helper()
	claim := len(args) > 0 && args[0] == "update" && slices.Contains(args, "--claim")
	if name != "bd" || len(args) == 0 || (!claim && args[0] != "show") {
		return []byte("[]"), nil
	}
	id := args[len(args)-1]
	dir = filepath.Clean(dir)
	if claim {
		c.claims = append(c.claims, dir+"\t"+id)
	}
	if c.owner[id] != dir {
		return nil, fmt.Errorf("exit status 1: Error resolving issue: no issue found matching %q", id)
	}
	store := c.store(t, dir)
	if claim {
		status := "in_progress"
		if err := store.Update(id, beads.UpdateOpts{Status: &status, Assignee: &actor}); err != nil {
			return nil, err
		}
	}
	bead, err := store.Get(id)
	if err != nil {
		return nil, err
	}
	return json.Marshal([]map[string]any{hookLegRow(bead)})
}

func hookLegRow(b beads.Bead) map[string]any {
	row := map[string]any{
		"id":         b.ID,
		"title":      b.Title,
		"status":     b.Status,
		"issue_type": b.Type,
		"assignee":   b.Assignee,
		"metadata":   b.Metadata,
		"created_at": b.CreatedAt.UTC().Format(time.RFC3339),
	}
	if b.Priority != nil {
		row["priority"] = *b.Priority
	}
	return row
}

// add creates a task in the store at root, routed to route and, when assignee
// is set, already assigned to it.
func (c *hookLegCity) add(t *testing.T, root string, priority int, route, assignee string) string {
	t.Helper()
	bead := beads.Bead{Title: "work", Type: "task", Priority: &priority, Assignee: assignee}
	if route != "" {
		bead.Metadata = map[string]string{"gc.routed_to": route}
	}
	created, err := c.store(t, root).Create(bead)
	if err != nil {
		t.Fatalf("create bead in %s: %v", root, err)
	}
	if other, dup := c.owner[created.ID]; dup {
		t.Fatalf("fixture: id %s minted by both %s and %s", created.ID, other, root)
	}
	c.owner[created.ID] = root
	return created.ID
}

// resume makes id, held by the store at root, the in-progress work of assignee,
// as the crash-recovery tier finds it.
func (c *hookLegCity) resume(t *testing.T, root, id, assignee string) {
	t.Helper()
	store := c.store(t, root)
	status := "in_progress"
	if err := store.Update(id, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
		t.Fatal(err)
	}
	bead, err := store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal([]map[string]any{hookLegRow(bead)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "fake-in-progress.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// claimAs runs `gc hook --claim` as a live pool seat of agent.
func (c *hookLegCity) claimAs(t *testing.T, agent string) (hookClaimJSONResult, string) {
	t.Helper()
	sessionName := strings.ReplaceAll(agent, "/", "--")
	seat, err := c.store(t, c.cityDir).Create(beads.Bead{
		Title:  agent,
		Type:   session.BeadType,
		Labels: []string{"gc:session", "agent:" + agent},
		Metadata: map[string]string{
			"session_name":   sessionName,
			"template":       agent,
			"state":          string(session.StateActive),
			"instance_token": "live-token",
		},
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}
	for key, value := range map[string]string{
		"GC_TEMPLATE":       agent,
		"GC_ALIAS":          agent,
		"GC_AGENT":          agent,
		"GC_SESSION_ID":     seat.ID,
		"GC_SESSION_NAME":   sessionName,
		"GC_SESSION_ORIGIN": "ephemeral",
		"GC_INSTANCE_TOKEN": "live-token",
	} {
		t.Setenv(key, value)
	}
	var stdout, stderr bytes.Buffer
	_ = cmdHookWithOptions(nil, hookCommandOptions{Claim: true, JSON: true}, &stdout, &stderr)
	var result hookClaimJSONResult
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &result); err != nil {
		t.Fatalf("stdout is not a JSON claim result: %v\n%s; stderr=%s", err, stdout.String(), stderr.String())
	}
	return result, stderr.String()
}

// readCalls returns each `gc ready` call the work_query made: the store root it
// ran for and the ids it answered.
func (c *hookLegCity) readCalls(t *testing.T) (roots []string, ids [][]string) {
	t.Helper()
	raw, err := os.ReadFile(c.reads)
	if err != nil {
		t.Fatalf("no gc ready call was recorded: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		root, answer, _ := strings.Cut(line, "\t")
		var rows []struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(answer), &rows); err != nil {
			t.Fatalf("gc ready for %s answered %q: %v", root, answer, err)
		}
		var answered []string
		for _, row := range rows {
			answered = append(answered, row.ID)
		}
		roots = append(roots, root)
		ids = append(ids, answered)
	}
	return roots, ids
}

// assertSingleStoreReads requires every `gc ready` call to have answered from
// its own leg's store only, and the legs read to be exactly want. A call that
// answers another store's row is a city-wide read repeated per leg.
func (c *hookLegCity) assertSingleStoreReads(t *testing.T, want ...string) {
	t.Helper()
	roots, ids := c.readCalls(t)
	for i, root := range roots {
		for _, id := range ids[i] {
			if owner, ok := c.owner[id]; ok && owner != root {
				t.Errorf("gc ready for store %s answered %s, held by %s", root, id, owner)
			}
		}
	}
	got := slices.Compact(slices.Sorted(slices.Values(roots)))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("gc ready ran for stores %q, want %q", got, want)
	}
}

// assertClaimedInOwningStore requires exactly one claim attempt, of id, in the
// workspace of the store that holds it.
func (c *hookLegCity) assertClaimedInOwningStore(t *testing.T, result hookClaimJSONResult, stderr, id string) {
	t.Helper()
	if result.Action != "work" || result.BeadID != id {
		t.Errorf("claim result = action %q reason %q bead %q, want work %q; stderr=%s", result.Action, result.Reason, result.BeadID, id, stderr)
	}
	if want := []string{c.owner[id] + "\t" + id}; !slices.Equal(c.claims, want) {
		t.Errorf("claim attempts = %q, want %q", c.claims, want)
	}
}

func TestHookClaimSingleStoreCityClaimsInTheOwningStore(t *testing.T) {
	cityAndRig := func(c *hookLegCity) []string { return []string{c.cityDir, c.rigDir} }
	cityOnly := func(c *hookLegCity) []string { return []string{c.cityDir} }
	routedPair := func(agent string, cityPriority, rigPriority int) func(*testing.T, *hookLegCity) string {
		return func(t *testing.T, c *hookLegCity) string {
			inCity := c.add(t, c.cityDir, cityPriority, agent, "")
			inRig := c.add(t, c.rigDir, rigPriority, agent, "")
			if cityPriority < rigPriority {
				return inCity
			}
			return inRig
		}
	}
	for _, tc := range []struct {
		name  string
		agent string
		seed  func(*testing.T, *hookLegCity) string
		legs  func(*hookLegCity) []string
	}{
		{"city agent takes rig P0 over city P2", "boss", routedPair("boss", 2, 0), cityAndRig},
		{"city agent takes city P0 over rig P2", "boss", routedPair("boss", 0, 2), cityAndRig},
		{"rig agent takes city P0 over rig P2", hookLegRigAgent, routedPair(hookLegRigAgent, 0, 2), cityAndRig},
		{"rig agent takes rig P0 over city P2", hookLegRigAgent, routedPair(hookLegRigAgent, 2, 0), cityAndRig},
		{"default agent gains no rig eligibility from an assigned rig bead", "solo", func(t *testing.T, c *hookLegCity) string {
			c.add(t, c.rigDir, 0, "", "solo")
			return c.add(t, c.cityDir, 2, "solo", "")
		}, cityOnly},
		{"city P0 outranks a rig bead assigned at P2", "boss", func(t *testing.T, c *hookLegCity) string {
			c.add(t, c.rigDir, 2, "", "boss")
			return c.add(t, c.cityDir, 0, "boss", "")
		}, cityAndRig},
		{"assigned bead beats higher-priority routed work in its own store", hookLegRigAgent, func(t *testing.T, c *hookLegCity) string {
			c.add(t, c.rigDir, 0, hookLegRigAgent, "")
			return c.add(t, c.rigDir, 2, "", hookLegRigAgent)
		}, cityAndRig},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newHookLegCity(t)
			want := tc.seed(t, c)
			result, stderr := c.claimAs(t, tc.agent)
			c.assertClaimedInOwningStore(t, result, stderr, want)
			c.assertSingleStoreReads(t, tc.legs(c)...)
		})
	}
}

func TestHookClaimSingleStoreCityResumesInProgressRigWork(t *testing.T) {
	c := newHookLegCity(t)
	c.add(t, c.cityDir, 0, "boss", "")
	mine := c.add(t, c.rigDir, 3, "", "")
	c.resume(t, c.rigDir, mine, "boss")

	result, stderr := c.claimAs(t, "boss")

	if result.Action != "work" || result.BeadID != mine {
		t.Fatalf("claim result = %+v, want the in-progress rig bead %s; stderr=%s", result, mine, stderr)
	}
	for _, claim := range c.claims {
		if claim != c.rigDir+"\t"+mine {
			t.Errorf("claim attempted outside the resumed bead: %q", claim)
		}
	}
}

// TestHookClaimSingleStoreCityRotatesEqualPriorityAcrossStores pins that an
// exact tie between stores still rotates on the tie-break clock, and that each
// winner is claimed in its own store.
func TestHookClaimSingleStoreCityRotatesEqualPriorityAcrossStores(t *testing.T) {
	winners := map[bool]bool{}
	for tick := range 2 {
		t.Run(strconv.Itoa(tick), func(t *testing.T) {
			c := newHookLegCity(t)
			originalClock := hookTieBreakClock
			t.Cleanup(func() { hookTieBreakClock = originalClock })
			hookTieBreakClock = func() time.Time { return time.Unix(0, int64(tick)) }
			inCity := c.add(t, c.cityDir, 1, "boss", "")
			inRig := c.add(t, c.rigDir, 1, "boss", "")

			result, stderr := c.claimAs(t, "boss")

			if result.BeadID != inCity && result.BeadID != inRig {
				t.Fatalf("claim result = %+v, want %s or %s; stderr=%s", result, inCity, inRig, stderr)
			}
			c.assertClaimedInOwningStore(t, result, stderr, result.BeadID)
			winners[result.BeadID == inCity] = true
		})
	}
	if len(winners) != 2 {
		t.Errorf("tie winners (city?) = %v, want one tick to pick the city and the other the rig", winners)
	}
}

// TestHookClaimSingleStoreCityHoldsABlockedOutcomeDependent pins the gc ready
// veto through the per-store read: a blocker closed with
// gc.work_outcome=blocked releases nothing; an ordinary close does.
func TestHookClaimSingleStoreCityHoldsABlockedOutcomeDependent(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outcome string
		wantRig bool
	}{
		{"closed blocked holds", "blocked", false},
		{"ordinary close releases", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newHookLegCity(t)
			inCity := c.add(t, c.cityDir, 2, hookLegRigAgent, "")
			blocker := c.add(t, c.rigDir, 1, "", "")
			dependent := c.add(t, c.rigDir, 0, hookLegRigAgent, "")
			rig := c.store(t, c.rigDir)
			if err := rig.DepAdd(dependent, blocker, "blocks"); err != nil {
				t.Fatal(err)
			}
			if tc.outcome != "" {
				if err := rig.SetMetadata(blocker, "gc.work_outcome", tc.outcome); err != nil {
					t.Fatal(err)
				}
			}
			if err := rig.Close(blocker); err != nil {
				t.Fatal(err)
			}
			want := inCity
			if tc.wantRig {
				want = dependent
			}

			result, stderr := c.claimAs(t, hookLegRigAgent)

			c.assertClaimedInOwningStore(t, result, stderr, want)
		})
	}
}

// TestHookClaimSingleStoreCityLeavesACustomWorkQueryCityWide pins the verbatim
// contract: an operator's own `gc ready` is not narrowed to a leg.
func TestHookClaimSingleStoreCityLeavesACustomWorkQueryCityWide(t *testing.T) {
	c := newHookLegCity(t)
	inCity := c.add(t, c.cityDir, 0, "custom", "")
	inRig := c.add(t, c.rigDir, 2, "custom", "")

	c.claimAs(t, "custom")

	roots, ids := c.readCalls(t)
	for i, root := range roots {
		if !slices.Contains(ids[i], inCity) || !slices.Contains(ids[i], inRig) {
			t.Errorf("custom gc ready for %s answered %q, want both %s and %s", root, ids[i], inCity, inRig)
		}
	}
}

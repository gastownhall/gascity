package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

func TestGenerateRoutesFor(t *testing.T) {
	all := []rigRoute{
		{Prefix: "mc", AbsDir: "/home/user/my-city"},
		{Prefix: "fe", AbsDir: "/home/user/projects/my-frontend"},
		{Prefix: "be", AbsDir: "/home/user/projects/my-backend"},
	}

	t.Run("from HQ", func(t *testing.T) {
		routes, err := generateRoutesFor(all[0], all)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(routes) != 3 {
			t.Fatalf("len(routes) = %d, want 3", len(routes))
		}
		// Self-route should be "."
		if routes[0].Path != "." {
			t.Errorf("self route path = %q, want %q", routes[0].Path, ".")
		}
		if routes[0].Prefix != "mc-" {
			t.Errorf("self route prefix = %q, want %q", routes[0].Prefix, "mc-")
		}
		// Route to frontend
		if routes[1].Prefix != "fe-" {
			t.Errorf("routes[1].Prefix = %q, want %q", routes[1].Prefix, "fe-")
		}
		if routes[1].Path != "../projects/my-frontend" {
			t.Errorf("routes[1].Path = %q, want %q", routes[1].Path, "../projects/my-frontend")
		}
	})

	t.Run("from frontend", func(t *testing.T) {
		routes, err := generateRoutesFor(all[1], all)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(routes) != 3 {
			t.Fatalf("len(routes) = %d, want 3", len(routes))
		}
		// Route to HQ
		if routes[0].Prefix != "mc-" {
			t.Errorf("routes[0].Prefix = %q, want %q", routes[0].Prefix, "mc-")
		}
		if routes[0].Path != "../../my-city" {
			t.Errorf("routes[0].Path = %q, want %q", routes[0].Path, "../../my-city")
		}
		// Self-route
		if routes[1].Path != "." {
			t.Errorf("self route path = %q, want %q", routes[1].Path, ".")
		}
		// Route to backend (sibling)
		if routes[2].Path != "../my-backend" {
			t.Errorf("routes[2].Path = %q, want %q", routes[2].Path, "../my-backend")
		}
	})
}

func TestWriteAllRoutes(t *testing.T) {
	dir := t.TempDir()
	hqDir := filepath.Join(dir, "my-city")
	feDir := filepath.Join(dir, "projects", "frontend")

	if err := os.MkdirAll(hqDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(feDir, 0o755); err != nil {
		t.Fatal(err)
	}

	rigs := []rigRoute{
		{Prefix: "mc", AbsDir: hqDir},
		{Prefix: "fe", AbsDir: feDir},
	}

	if err := writeAllRoutes(rigs); err != nil {
		t.Fatalf("writeAllRoutes() error = %v", err)
	}

	// Check HQ routes file exists and has correct content.
	hqRoutes := filepath.Join(hqDir, ".beads", "routes.jsonl")
	data, err := os.ReadFile(hqRoutes)
	if err != nil {
		t.Fatalf("reading HQ routes: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("HQ routes has %d lines, want 2", len(lines))
	}

	var entry routeEntry
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("parsing HQ route line 0: %v", err)
	}
	if entry.Prefix != "mc-" || entry.Path != "." {
		t.Errorf("HQ self route = {%q, %q}, want {%q, %q}", entry.Prefix, entry.Path, "mc-", ".")
	}

	// Check frontend routes file.
	feRoutes := filepath.Join(feDir, ".beads", "routes.jsonl")
	data, err = os.ReadFile(feRoutes)
	if err != nil {
		t.Fatalf("reading frontend routes: %v", err)
	}
	lines = strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("frontend routes has %d lines, want 2", len(lines))
	}
}

func TestWriteAllRoutes_Idempotent(t *testing.T) {
	dir := t.TempDir()
	rigs := []rigRoute{
		{Prefix: "mc", AbsDir: dir},
	}

	// Write twice — second should overwrite cleanly.
	if err := writeAllRoutes(rigs); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if err := writeAllRoutes(rigs); err != nil {
		t.Fatalf("second write: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, ".beads", "routes.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 1 {
		t.Errorf("expected 1 route line after idempotent write, got %d", len(lines))
	}
}

func TestWriteRoutesFile_Atomic(t *testing.T) {
	dir := t.TempDir()
	routes := []routeEntry{{Prefix: "mc", Path: "."}}

	if err := writeRoutesFile(dir, routes); err != nil {
		t.Fatalf("writeRoutesFile() error = %v", err)
	}

	// Verify no temp files left behind (atomic rename cleans up).
	// Temp files use a PID+nonce suffix for concurrent safety.
	beadsDir := filepath.Join(dir, ".beads")
	entries, err := os.ReadDir(beadsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp.") {
			t.Errorf("temp file should not exist after successful write: %s", e.Name())
		}
	}

	// Verify actual file exists and is valid JSONL.
	data, err := os.ReadFile(filepath.Join(beadsDir, "routes.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var entry routeEntry
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(data))), &entry); err != nil {
		t.Fatalf("routes.jsonl is not valid JSON: %v", err)
	}
}

func TestCollectRigRoutes_UsesEffectivePrefix(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "my-city"},
		Rigs: []config.Rig{
			{Name: "frontend", Path: "/home/user/frontend", Prefix: "fe"},
			{Name: "backend", Path: "/home/user/backend"}, // derived
		},
	}

	routes := collectRigRoutes("/home/user/my-city", cfg)
	if len(routes) != 3 {
		t.Fatalf("len(routes) = %d, want 3", len(routes))
	}
	// HQ — derived from city name.
	if routes[0].Prefix != "mc" {
		t.Errorf("HQ prefix = %q, want %q", routes[0].Prefix, "mc")
	}
	// Frontend — explicit prefix.
	if routes[1].Prefix != "fe" {
		t.Errorf("frontend prefix = %q, want %q", routes[1].Prefix, "fe")
	}
	// Backend — derived prefix.
	if routes[2].Prefix != "ba" {
		t.Errorf("backend prefix = %q, want %q", routes[2].Prefix, "ba")
	}
}

func TestRoutePrefix(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"fx", "fx-"},
		{"fx-", "fx-"},
		{"fx--", "fx-"},
		{"pieces-annotator", "pieces-annotator-"},
		{"", ""},
		{"-", ""},
	} {
		if got := routePrefix(tc.in); got != tc.want {
			t.Errorf("routePrefix(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// readRoutesFile parses <dir>/.beads/routes.jsonl into its entries.
func readRoutesFile(t *testing.T, dir string) []routeEntry {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, ".beads", "routes.jsonl"))
	if err != nil {
		t.Fatalf("reading routes for %s: %v", dir, err)
	}
	var entries []routeEntry
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var entry routeEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("parsing route line %q: %v", line, err)
		}
		entries = append(entries, entry)
	}
	return entries
}

// TestWriteAllRoutes_PrefixesMatchBeadIDPrefix pins that routes.jsonl spells
// every prefix the way bd extracts it from a bead id ("fx-1" -> "fx-"): the
// bare prefix plus exactly one "-", never doubled, with paths unchanged, while
// the route model itself keeps bare prefixes.
func TestWriteAllRoutes_PrefixesMatchBeadIDPrefix(t *testing.T) {
	dir := t.TempDir()
	hqDir := filepath.Join(dir, "city")
	fxDir := filepath.Join(dir, "rigs", "fx")
	abDir := filepath.Join(dir, "rigs", "ab")
	for _, d := range []string{hqDir, fxDir, abDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cfg := &config.City{
		Workspace: config.Workspace{Name: "city", Prefix: "hq"},
		Rigs: []config.Rig{
			{Name: "fx", Path: fxDir, Prefix: "fx"},
			{Name: "ab", Path: abDir, Prefix: "ab-"},
		},
	}
	rigs := collectRigRoutes(hqDir, cfg)
	var bare []string
	for _, r := range rigs {
		bare = append(bare, r.Prefix)
	}
	if got, want := strings.Join(bare, ","), "hq,fx,ab-"; got != want {
		t.Fatalf("collectRigRoutes prefixes = %q, want %q (the route model stays bare)", got, want)
	}

	if err := writeAllRoutes(rigs); err != nil {
		t.Fatalf("writeAllRoutes() error = %v", err)
	}

	wantPrefixes := []string{"hq-", "fx-", "ab-"}
	wantPaths := map[string][]string{
		hqDir: {".", "../rigs/fx", "../rigs/ab"},
		fxDir: {"../../city", ".", "../ab"},
		abDir: {"../../city", "../fx", "."},
	}
	for _, from := range []string{hqDir, fxDir, abDir} {
		entries := readRoutesFile(t, from)
		if len(entries) != len(wantPrefixes) {
			t.Fatalf("routes for %s has %d entries, want %d: %+v", from, len(entries), len(wantPrefixes), entries)
		}
		for i, entry := range entries {
			if entry.Prefix != wantPrefixes[i] {
				t.Errorf("routes for %s [%d].Prefix = %q, want %q (bd matches the id prefix including its trailing hyphen)", from, i, entry.Prefix, wantPrefixes[i])
			}
			if entry.Path != wantPaths[from][i] {
				t.Errorf("routes for %s [%d].Path = %q, want %q", from, i, entry.Path, wantPaths[from][i])
			}
		}
	}
}

// TestWriteAllRoutes_SelectableByBdPrefixRoute pins that bd can follow the
// routes gc writes: a bead id of a rig selects that rig from the city's file
// and the self route from the rig's own file (bdRouteFor, bd's selection).
func TestWriteAllRoutes_SelectableByBdPrefixRoute(t *testing.T) {
	dir := t.TempDir()
	cityDir := filepath.Join(dir, "city")
	fxDir := filepath.Join(dir, "rigs", "fx")
	for _, d := range []string{cityDir, fxDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeAllRoutes([]rigRoute{
		{Prefix: "mc", AbsDir: cityDir},
		{Prefix: "fx", AbsDir: fxDir},
	}); err != nil {
		t.Fatalf("writeAllRoutes() error = %v", err)
	}
	cityRoutes := readRoutesFile(t, cityDir)
	fxRoutes := readRoutesFile(t, fxDir)

	for _, tc := range []struct {
		name     string
		entries  []routeEntry
		id       string
		wantPath string
		wantOK   bool
	}{
		{"city file selects the rig", cityRoutes, "fx-abc", "../rigs/fx", true},
		{"rig file selects itself", fxRoutes, "fx-abc", ".", true},
		{"city file selects itself", cityRoutes, "mc-1", ".", true},
		{"rig file selects the city", fxRoutes, "mc-1", "../../city", true},
		{"unknown prefix selects nothing", cityRoutes, "zz-1", "", false},
		// bd's extractBeadPrefix takes nothing from an id whose first "-" is
		// its first character, or that has none.
		{"leading hyphen selects nothing", cityRoutes, "-mc-1", "", false},
		{"no hyphen selects nothing", cityRoutes, "mc1", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := bdRouteFor(tc.entries, tc.id)
			if ok != tc.wantOK || got.Path != tc.wantPath {
				t.Fatalf("bd route for %q = (%q, %v), want (%q, %v); entries %+v", tc.id, got.Path, ok, tc.wantPath, tc.wantOK, tc.entries)
			}
		})
	}
}

// TestBdRouteFor pins bd's selection rule (beads cmd/bd/routed.go) on
// hand-written lines, ones gc never writes included: an id's prefix is the
// part up to and including its first "-", an id whose first character is "-"
// has none (extractBeadPrefix's idx <= 0), and the first equal line wins.
func TestBdRouteFor(t *testing.T) {
	routes := []routeEntry{
		{Prefix: "-", Path: "../dash"},
		{Prefix: "mc-", Path: "../city"},
		{Prefix: "mc-", Path: "../shadow"},
		{Prefix: "agent-", Path: "../agent"},
	}
	for _, tc := range []struct {
		id       string
		wantPath string
		wantOK   bool
	}{
		{"mc-1", "../city", true},
		{"mc-1.2", "../city", true},
		{"agent-diagnostics-hnn", "../agent", true},
		{"-mc-1", "", false},
		{"mc1", "", false},
		{"", "", false},
		{"zz-1", "", false},
	} {
		if got, ok := bdRouteFor(routes, tc.id); ok != tc.wantOK || got.Path != tc.wantPath {
			t.Errorf("bdRouteFor(%q) = (%+v, %v), want (%q, %v)", tc.id, got, ok, tc.wantPath, tc.wantOK)
		}
	}
}

// TestWriteAllRoutes_HyphenatedPrefixIsNeverSelected records the limit of
// bd's route selection: bd reads an id's prefix only up to its first "-", so
// the route gc writes for a prefix that contains "-" is never selected. An id
// of such a rig selects no route, or the route of the scope whose prefix is
// the part before its first "-" when the city has one.
func TestWriteAllRoutes_HyphenatedPrefixIsNeverSelected(t *testing.T) {
	dir := t.TempDir()
	cityDir := filepath.Join(dir, "city")
	diagDir := filepath.Join(dir, "rigs", "agent-diagnostics")
	agentDir := filepath.Join(dir, "rigs", "agent")
	for _, d := range []string{cityDir, diagDir, agentDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	city := rigRoute{Prefix: "mc", AbsDir: cityDir}
	diag := rigRoute{Prefix: "agent-diagnostics", AbsDir: diagDir}
	agent := rigRoute{Prefix: "agent", AbsDir: agentDir}

	if err := writeAllRoutes([]rigRoute{city, diag}); err != nil {
		t.Fatalf("writeAllRoutes() error = %v", err)
	}
	cityRoutes := readRoutesFile(t, cityDir)
	if got := cityRoutes[1].Prefix; got != "agent-diagnostics-" {
		t.Fatalf("route prefix for the hyphenated rig = %q, want %q", got, "agent-diagnostics-")
	}
	if got, ok := bdRouteFor(cityRoutes, "agent-diagnostics-hnn"); ok {
		t.Fatalf("bd route for agent-diagnostics-hnn = %+v; bd reads its prefix as %q, which no route names", got, "agent-")
	}

	if err := writeAllRoutes([]rigRoute{city, diag, agent}); err != nil {
		t.Fatalf("writeAllRoutes() error = %v", err)
	}
	if got, ok := bdRouteFor(readRoutesFile(t, cityDir), "agent-diagnostics-hnn"); !ok || got.Path != "../rigs/agent" {
		t.Fatalf("bd route for agent-diagnostics-hnn = (%+v, %v), want the agent rig's (../rigs/agent)", got, ok)
	}
}

// TestRoutesOutOf pins when bd, run in a scope, can serve an id from another
// scope's store through the routes gc writes for that scope: only when the
// line bd selects for the id names another scope. The scope's own "." line,
// which bd skips, and no line at all keep the id in the scope's store.
func TestRoutesOutOf(t *testing.T) {
	dir := t.TempDir()
	cityDir := filepath.Join(dir, "city")
	fxDir := filepath.Join(dir, "rigs", "fx")
	diagDir := filepath.Join(dir, "rigs", "agent-diagnostics")
	agentDir := filepath.Join(dir, "rigs", "agent")
	for _, d := range []string{cityDir, fxDir, diagDir, agentDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	scopes := []rigRoute{
		{Prefix: "mc", AbsDir: cityDir},
		{Prefix: "fx", AbsDir: fxDir},
		{Prefix: "agent-diagnostics", AbsDir: diagDir},
	}
	withAgent := append(slices.Clone(scopes), rigRoute{Prefix: "agent", AbsDir: agentDir})
	for _, tc := range []struct {
		name string
		all  []rigRoute
		dir  string
		id   string
		want bool
	}{
		{"a rig's own id stays", scopes, fxDir, "fx-1", false},
		{"the city's id leaves a rig", scopes, fxDir, "mc-1", true},
		{"a rig's id leaves the city", scopes, cityDir, "fx-1", true},
		{"the city's own id stays", scopes, cityDir, " mc-1 ", false},
		{"an id no route names stays", scopes, fxDir, "zz-1", false},
		{"an id with no prefix stays", scopes, fxDir, "mc1", false},
		{"a dir that is no scope's root has no routes", scopes, filepath.Join(fxDir, "sub"), "mc-1", false},
		{"a hyphenated rig's own id selects no route", scopes, diagDir, "agent-diagnostics-1", false},
		{"a hyphenated rig's own id leaves for the scope of its first segment", withAgent, diagDir, "agent-diagnostics-1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := routesOutOf(tc.all, tc.dir, tc.id); got != tc.want {
				t.Fatalf("routesOutOf(%s, %q) = %v, want %v", tc.dir, tc.id, got, tc.want)
			}
		})
	}
}

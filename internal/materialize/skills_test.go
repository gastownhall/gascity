package materialize

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bootstrap"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/testutil"
)

func overrideBootstrapPacks(t *testing.T, names ...string) {
	t.Helper()
	prev := append([]bootstrap.Entry(nil), bootstrap.BootstrapPacks...)
	entries := make([]bootstrap.Entry, 0, len(names))
	for _, name := range names {
		entries = append(entries, bootstrap.Entry{
			Name:   name,
			Source: "github.com/example/" + name,
		})
	}
	bootstrap.BootstrapPacks = entries
	t.Cleanup(func() { bootstrap.BootstrapPacks = prev })
}

func TestReadSkillFrontmatter(t *testing.T) {
	t.Parallel()
	// boundary builds a frontmatter whose line at index lineIdx (the
	// opening delimiter is index 0) is `name: edge`, padded with
	// unrelated keys so it straddles the 64-line description scan cap,
	// which does not bound the YAML name parse.
	boundary := func(lineIdx int) string {
		var b strings.Builder
		b.WriteString("---\n")
		for i := 1; i < lineIdx; i++ {
			b.WriteString("pad: x\n")
		}
		b.WriteString("name: edge\n---\n")
		return b.String()
	}
	cases := []struct {
		name string
		body string
		want skillFrontmatter
	}{
		{"plain", "---\nname: x\ndescription: A plan\n---\nbody\n", skillFrontmatter{Name: "x", Description: "A plan"}},
		{"quoted double", "---\nname: x\ndescription: \"A plan\"\n---\n", skillFrontmatter{Name: "x", Description: "A plan"}},
		{"quoted single", "---\nname: x\ndescription: 'A plan'\n---\n", skillFrontmatter{Name: "x", Description: "A plan"}},
		{"quoted double name", "---\nname: \"gc-work\"\n---\n", skillFrontmatter{Name: "gc-work"}},
		{"quoted single name", "---\nname: 'gc-work'\n---\n", skillFrontmatter{Name: "gc-work"}},
		{"no frontmatter", "no dashes here\nname: ignored\ndescription: ignored\n", skillFrontmatter{}},
		{"opening delimiter not first line", "\n---\nname: x\ndescription: d\n---\n", skillFrontmatter{}},
		{"missing description", "---\nname: x\n---\nbody\n", skillFrontmatter{Name: "x"}},
		{"missing name", "---\ndescription: only\n---\n", skillFrontmatter{Description: "only"}},
		{"frontmatter trailing CRLF", "---\r\nname: x\r\ndescription: win\r\n---\r\n", skillFrontmatter{Name: "x", Description: "win"}},
		{"description after closing", "---\nname: x\n---\ndescription: outside\n", skillFrontmatter{Name: "x"}},
		{"name after closing", "---\ndescription: d\n---\nname: outside\n", skillFrontmatter{Description: "d"}},
		{"empty value", "---\ndescription:\n---\n", skillFrontmatter{}},
		// Regression for pass-1 Claude review: UTF-8 BOM emitted by
		// Windows editors / some export pipelines must not blind
		// the frontmatter detector.
		{"utf-8 bom", "\ufeff---\nname: x\ndescription: survived bom\n---\n", skillFrontmatter{Name: "x", Description: "survived bom"}},
		{"name after description", "---\ndescription: d\nname: late\n---\n", skillFrontmatter{Name: "late", Description: "d"}},
		{"nested name is not the skill name", "---\nmetadata:\n  name: inner\ndescription: d\n---\n", skillFrontmatter{Description: "d"}},
		{"nested then top-level name", "---\nmetadata:\n  name: inner\nname: outer\n---\n", skillFrontmatter{Name: "outer"}},
		{"namespace key is not name", "---\nnamespace: ns\n---\n", skillFrontmatter{}},
		{"first name wins even when empty", "---\nname:\nname: second\n---\n", skillFrontmatter{}},
		{"first name wins", "---\nname: first\nname: second\n---\n", skillFrontmatter{Name: "first"}},
		{"first description wins even when empty", "---\ndescription:\ndescription: second\n---\n", skillFrontmatter{}},
		// The description match stays indentation-tolerant and keeps
		// block-scalar indicators and inline comments literally. This
		// frontmatter is not valid YAML, so it declares no name.
		{"indented description", "---\nname: x\n  description: indented\n---\n", skillFrontmatter{Description: "indented"}},
		{"block scalar indicator", "---\ndescription: >\n  folded text\n---\n", skillFrontmatter{Description: ">"}},
		{"inline comment kept", "---\ndescription: plan # note\n---\n", skillFrontmatter{Description: "plan # note"}},
		{"unclosed frontmatter", "---\nname: x\ndescription: d\n", skillFrontmatter{Description: "d"}},
		{"name on last scanned line", boundary(63), skillFrontmatter{Name: "edge"}},
		{"name past the description scan cap", boundary(64), skillFrontmatter{Name: "edge"}},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "SKILL.md")
			if err := os.WriteFile(path, []byte(c.body), 0o644); err != nil {
				t.Fatal(err)
			}
			got := readSkillFrontmatter(path)
			if got != c.want {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
	if got := readSkillFrontmatter(filepath.Join(t.TempDir(), "missing.md")); got != (skillFrontmatter{}) {
		t.Errorf("missing file: got %+v", got)
	}
}

// TestReadSkillDeclaredName pins that the declared skill name — the key a
// frontmatter-keyed provider registers the skill under — follows YAML
// semantics over the closed frontmatter block, that an unavailable name is
// "" rather than a guess, that parse failures are logged with the file path,
// and that description extraction is unaffected (#8501).
func TestReadSkillDeclaredName(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantName string
		wantDesc string
		wantLog  string
	}{
		{"plain", "---\nname: task-helper\ndescription: d\n---\n", "task-helper", "d", ""},
		{"double quoted with comment", "---\nname: \"task-helper\" # authored name\n---\n", "task-helper", "", ""},
		{"single quoted", "---\nname: 'task-helper'\n---\n", "task-helper", "", ""},
		{"plain with comment", "---\nname: task-helper # note\n---\n", "task-helper", "", ""},
		{"comment lines", "---\n# leading comment\nname: task-helper\n# trailing\n---\n", "task-helper", "", ""},
		{"bom and crlf", "\ufeff---\r\nname: task-helper\r\ndescription: win\r\n---\r\n", "task-helper", "win", ""},
		// Strict YAML rejects an unquoted ": " inside a value. Other coding
		// agents accept it and opencode parses such a block again with the
		// value read as text, so the skill still declares its name.
		{"unquoted colon in description", "---\nname: task-helper\ndescription: Use when: the user asks for help\n---\n", "task-helper", "Use when: the user asks for help", ""},
		{"unquoted colon mid description", "---\nname: task-helper\ndescription: Plans work. Self-contained: no network needed\n---\n", "task-helper", "Plans work. Self-contained: no network needed", ""},
		{"unquoted colon with crlf", "---\r\nname: task-helper\r\ndescription: Use when: asked\r\n---\r\n", "task-helper", "Use when: asked", ""},
		{"unquoted colon in name", "---\nname: task: helper\n---\n", "task: helper", "", ""},
		{"nested name only", "---\nmetadata:\n  name: inner\n---\n", "", "", ""},
		{"body name only", "---\ndescription: d\n---\nname: body\n", "", "d", ""},
		{"absent", "---\ndescription: d\n---\n", "", "d", ""},
		{"empty", "---\nname:\n---\n", "", "", ""},
		{"empty quoted", "---\nname: \"\"\n---\n", "", "", ""},
		{"null", "---\nname: ~\n---\n", "", "", ""},
		{"number", "---\nname: 42\n---\n", "", "", ""},
		{"boolean", "---\nname: true\n---\n", "", "", ""},
		{"list", "---\nname: [a, b]\n---\n", "", "", ""},
		{"mapping", "---\nname:\n  first: a\n---\n", "", "", ""},
		{"empty block", "---\n---\nbody\n", "", "", ""},
		{"malformed yaml", "---\nname: [unclosed\ndescription: d\n---\n", "", "d", "parsing skill frontmatter"},
		// Reading colon values as text repairs nothing else, and like
		// opencode it covers only identifier keys, not hyphenated ones.
		{"unquoted colon beside malformed yaml", "---\nname: task-helper\ndescription: Use when: asked\nmetadata: [unclosed\n---\n", "", "Use when: asked", "parsing skill frontmatter"},
		{"unquoted colon under hyphenated key", "---\nname: task-helper\nallowed-tools: Read, Grep: all\n---\n", "", "", "parsing skill frontmatter"},
		{"not a mapping", "---\n- name: task-helper\n---\n", "", "", "not a YAML mapping"},
		{"unclosed", "---\nname: task-helper\ndescription: d\n", "", "d", "no closing --- delimiter"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
			t.Cleanup(func() { slog.SetDefault(prev) })

			path := filepath.Join(t.TempDir(), "SKILL.md")
			if err := os.WriteFile(path, []byte(c.body), 0o644); err != nil {
				t.Fatal(err)
			}
			got := readSkillFrontmatter(path)
			if got.Name != c.wantName {
				t.Errorf("Name = %q, want %q", got.Name, c.wantName)
			}
			if got.Description != c.wantDesc {
				t.Errorf("Description = %q, want %q", got.Description, c.wantDesc)
			}
			logged := buf.String()
			if c.wantLog == "" {
				if logged != "" {
					t.Errorf("unexpected log output: %q", logged)
				}
				return
			}
			if !strings.Contains(logged, c.wantLog) || !strings.Contains(logged, path) {
				t.Errorf("log = %q, want a line containing %q and the path %q", logged, c.wantLog, path)
			}
		})
	}

	t.Run("read error", func(t *testing.T) {
		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
		t.Cleanup(func() { slog.SetDefault(prev) })

		// A directory named SKILL.md stats fine but cannot be read as a file.
		path := filepath.Join(t.TempDir(), "SKILL.md")
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if got := readSkillFrontmatter(path); got != (skillFrontmatter{}) {
			t.Errorf("got %+v, want zero frontmatter", got)
		}
		if logged := buf.String(); !strings.Contains(logged, "reading skill frontmatter") || !strings.Contains(logged, path) {
			t.Errorf("log = %q, want a read failure naming %q", logged, path)
		}
	})
}

// TestLoadAgentCatalogWarnsOncePerSkillFrontmatterContent pins that a
// SKILL.md frontmatter problem is logged once per process for the same
// file content, although catalogs are loaded again on every controller
// pass and for every agent, and that an edit which leaves a problem is
// logged again.
func TestLoadAgentCatalogWarnsOncePerSkillFrontmatterContent(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	skillsDir := t.TempDir()
	skillMD := filepath.Join(skillsDir, "broken", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skillMD), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(skillMD, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	load := func() {
		t.Helper()
		if _, err := LoadAgentCatalog(skillsDir); err != nil {
			t.Fatal(err)
		}
	}
	warnings := func() int {
		n := 0
		for _, line := range strings.Split(buf.String(), "\n") {
			if strings.Contains(line, "parsing skill frontmatter") && strings.Contains(line, skillMD) {
				n++
			}
		}
		return n
	}

	write("---\nname: [unclosed\n---\n")
	load()
	load()
	if got := warnings(); got != 1 {
		t.Fatalf("two loads of one malformed SKILL.md logged %d warnings, want 1:\n%s", got, buf.String())
	}
	write("---\nname: [still unclosed\n---\n")
	load()
	load()
	if got := warnings(); got != 2 {
		t.Fatalf("two loads after an edit that left the problem logged %d warnings in all, want 2:\n%s", got, buf.String())
	}
}

func TestReadSkillDirPopulatesDescription(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	skillDir := filepath.Join(root, "plan")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"),
		[]byte("---\nname: plan\ndescription: Plan the work\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := readSkillDir(root, "city")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	if entries[0].Description != "Plan the work" {
		t.Errorf("Description = %q, want %q", entries[0].Description, "Plan the work")
	}
	if entries[0].FrontmatterName != "plan" {
		t.Errorf("FrontmatterName = %q, want %q", entries[0].FrontmatterName, "plan")
	}

	// A directory basename that differs from the frontmatter name keeps
	// the basename as Name and reports the frontmatter name separately.
	renamedRoot := t.TempDir()
	renamedDir := filepath.Join(renamedRoot, "work-dir")
	if err := os.MkdirAll(renamedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(renamedDir, "SKILL.md"),
		[]byte("---\nname: gc-work\ndescription: Working with beads\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	renamed, err := readSkillDir(renamedRoot, "city")
	if err != nil {
		t.Fatal(err)
	}
	if len(renamed) != 1 || renamed[0].Name != "work-dir" || renamed[0].FrontmatterName != "gc-work" {
		t.Fatalf("entries = %+v, want one entry Name=work-dir FrontmatterName=gc-work", renamed)
	}
	if renamed[0].Description != "Working with beads" {
		t.Errorf("Description = %q, want %q", renamed[0].Description, "Working with beads")
	}
}

func TestVendorSink(t *testing.T) {
	t.Parallel()
	cases := []struct {
		provider string
		wantSink string
		wantOK   bool
	}{
		{"claude", ".claude/skills", true},
		{"codex", ".agents/skills", true},
		{"gemini", ".gemini/skills", true},
		{"opencode", ".opencode/skills", true},
		{"mimocode", ".mimocode/skills", true},
		// pi shares codex's .agents/skills sink: both scan it, and it is
		// the location pi documents for cross-harness skill sharing.
		{"pi", ".agents/skills", true},
		{"copilot", "", false},
		{"cursor", "", false},
		{"omp", "", false},
		{"unknown", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		c := c
		t.Run(c.provider, func(t *testing.T) {
			t.Parallel()
			sink, ok := VendorSink(c.provider)
			if sink != c.wantSink || ok != c.wantOK {
				t.Fatalf("VendorSink(%q) = (%q, %v), want (%q, %v)", c.provider, sink, ok, c.wantSink, c.wantOK)
			}
		})
	}
}

func TestSupportedVendorsStable(t *testing.T) {
	t.Parallel()
	got := SupportedVendors()
	want := []string{"claude", "codex", "gemini", "mimocode", "opencode", "pi"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SupportedVendors() = %v, want %v", got, want)
	}
}

func TestReadSkillDirEnumerates(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	mkSkill(t, root, "alpha")
	mkSkill(t, root, "beta")
	// Non-skill: no SKILL.md.
	if err := os.MkdirAll(filepath.Join(root, "no-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Non-skill: regular file at the root.
	if err := os.WriteFile(filepath.Join(root, "loose.md"), []byte("ignored"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries, err := readSkillDir(root, "city")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name != "alpha" || entries[1].Name != "beta" {
		t.Fatalf("want [alpha beta], got %+v", entries)
	}
	for _, e := range entries {
		if e.Origin != "city" {
			t.Errorf("Origin = %q, want %q", e.Origin, "city")
		}
		if !filepath.IsAbs(e.Source) {
			t.Errorf("Source = %q, want absolute path", e.Source)
		}
	}
}

func TestReadSkillDirMissingReturnsNil(t *testing.T) {
	t.Parallel()
	entries, err := readSkillDir(filepath.Join(t.TempDir(), "missing"), "x")
	if err != nil || entries != nil {
		t.Fatalf("missing dir: got (%v, %v), want (nil, nil)", entries, err)
	}
}

func TestLoadCityCatalogEmptyAndIsolated(t *testing.T) {
	// Hermetic: clear GC_HOME so bootstrap discovery is a no-op.
	t.Setenv("GC_HOME", "")
	cat, err := LoadCityCatalog("")
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Entries) != 0 || len(cat.OwnedRoots) != 0 || len(cat.Shadowed) != 0 {
		t.Fatalf("empty catalog: got %+v", cat)
	}
}

func TestLoadCityCatalogCityOnly(t *testing.T) {
	t.Setenv("GC_HOME", "")
	pack := t.TempDir()
	skillsDir := filepath.Join(pack, "skills")
	mkSkill(t, skillsDir, "alpha")
	mkSkill(t, skillsDir, "beta")

	cat, err := LoadCityCatalog(skillsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Entries) != 2 {
		t.Fatalf("want 2 entries, got %d", len(cat.Entries))
	}
	for _, e := range cat.Entries {
		if e.Origin != "city" {
			t.Errorf("Origin = %q, want city", e.Origin)
		}
	}
	if len(cat.OwnedRoots) != 1 {
		t.Fatalf("want 1 owned root, got %v", cat.OwnedRoots)
	}
}

func TestLoadCityCatalogBootstrapMerge(t *testing.T) {
	overrideBootstrapPacks(t, "core", "registry")
	gcHome := setupBootstrapHome(t, map[string][]string{
		"core":     {"alpha", "shared"},
		"registry": {"reg-only"},
	})
	t.Setenv("GC_HOME", gcHome)

	pack := t.TempDir()
	cityDir := filepath.Join(pack, "skills")
	mkSkill(t, cityDir, "city-only")
	mkSkill(t, cityDir, "shared") // collides with core/shared — city must win

	cat, err := LoadCityCatalog(cityDir)
	if err != nil {
		t.Fatal(err)
	}

	got := make(map[string]string, len(cat.Entries))
	for _, e := range cat.Entries {
		got[e.Name] = e.Origin
	}
	want := map[string]string{
		"alpha":     "core",
		"shared":    "city",
		"reg-only":  "registry",
		"city-only": "city",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entries: got %v, want %v", got, want)
	}

	if len(cat.Shadowed) != 1 || cat.Shadowed[0].Name != "shared" || cat.Shadowed[0].Winner != "city" || cat.Shadowed[0].Loser != "core" {
		t.Fatalf("shadowed: %+v", cat.Shadowed)
	}

	// City root + every bootstrap pack root that contributed.
	if len(cat.OwnedRoots) < 3 {
		t.Fatalf("want >=3 owned roots (city + 2 bootstrap), got %v", cat.OwnedRoots)
	}
}

// TestLoadCityCatalogLogsDebugLineOnShadow is a regression guard for #4131:
// engdocs/proposals/skill-materialization.md promises "the materializer
// logs a debug line noting the shadowed source" on a shared-catalog name
// collision, but addEntry's collision branch never called any logger.
// This pins the promised signal without changing the winner/loser
// precedence itself.
func TestLoadCityCatalogLogsDebugLineOnShadow(t *testing.T) {
	overrideBootstrapPacks(t, "core", "registry")
	gcHome := setupBootstrapHome(t, map[string][]string{
		"core":     {"alpha", "shared"},
		"registry": {"reg-only"},
	})
	t.Setenv("GC_HOME", gcHome)

	pack := t.TempDir()
	cityDir := filepath.Join(pack, "skills")
	mkSkill(t, cityDir, "city-only")
	mkSkill(t, cityDir, "shared") // collides with core/shared — city must win

	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	cat, err := LoadCityCatalog(cityDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Shadowed) != 1 {
		t.Fatalf("want 1 shadowed entry (setup precondition), got %+v", cat.Shadowed)
	}

	logged := buf.String()
	if !strings.Contains(logged, "level=DEBUG") {
		t.Fatalf("want a DEBUG-level log line on shadow, got: %q", logged)
	}
	if !strings.Contains(logged, "name=shared") {
		t.Fatalf("want the shadowed name in the log line, got: %q", logged)
	}
	if !strings.Contains(logged, "winner=city") {
		t.Fatalf("want the winning origin in the log line, got: %q", logged)
	}
	if !strings.Contains(logged, "loser=core") {
		t.Fatalf("want the shadowed origin in the log line, got: %q", logged)
	}

	// A non-colliding load must stay silent: the debug line is diagnostic
	// signal for an actual shadow, not routine catalog-load noise.
	buf.Reset()
	quietDir := filepath.Join(t.TempDir(), "skills")
	mkSkill(t, quietDir, "solo")
	if _, err := LoadCityCatalog(quietDir); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 {
		t.Fatalf("want no log output for a collision-free load, got: %q", buf.String())
	}
}

func TestLoadCityCatalogImportedPackSkills(t *testing.T) {
	t.Setenv("GC_HOME", "")
	cityPack := t.TempDir()
	importedPack := t.TempDir()

	cityDir := filepath.Join(cityPack, "skills")
	importedDir := filepath.Join(importedPack, "skills")
	mkSkill(t, cityDir, "city-only")
	mkSkill(t, importedDir, "plan")

	cat, err := LoadCityCatalog(cityDir, config.DiscoveredSkillCatalog{
		SourceDir:   importedDir,
		PackDir:     importedPack,
		PackName:    "tools",
		BindingName: "ops",
	})
	if err != nil {
		t.Fatal(err)
	}

	got := make(map[string]string, len(cat.Entries))
	for _, e := range cat.Entries {
		got[e.Name] = e.Origin
	}
	want := map[string]string{
		"city-only": "city",
		"ops.plan":  "ops",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entries: got %v, want %v", got, want)
	}

	if len(cat.OwnedRoots) != 2 {
		t.Fatalf("owned roots = %v, want 2 roots", cat.OwnedRoots)
	}
}

// TestLoadCityCatalogImportedSkillKeepsFrontmatterName pins that binding
// qualification renames only the catalog entry: the imported skill's
// SKILL.md `name:` survives as FrontmatterName for prompt rendering.
func TestLoadCityCatalogImportedSkillKeepsFrontmatterName(t *testing.T) {
	t.Setenv("GC_HOME", "")
	importedPack := t.TempDir()
	importedDir := filepath.Join(importedPack, "skills")
	mkSkill(t, importedDir, "gc-work")

	cat, err := LoadCityCatalog("", config.DiscoveredSkillCatalog{
		SourceDir:   importedDir,
		PackDir:     importedPack,
		PackName:    "core",
		BindingName: "core",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Entries) != 1 {
		t.Fatalf("entries = %+v, want 1", cat.Entries)
	}
	wantSource, err := filepath.Abs(filepath.Join(importedDir, "gc-work"))
	if err != nil {
		t.Fatal(err)
	}
	want := SkillEntry{
		Name:            "core.gc-work",
		Source:          wantSource,
		Origin:          "core",
		Description:     "test skill",
		FrontmatterName: "gc-work",
	}
	if got := cat.Entries[0]; got != want {
		t.Fatalf("entry = %+v, want %+v", got, want)
	}
}

// TestLoadCityCatalogImportedSkillKeepsDeclaredName pins that binding
// qualification and agent-local shadowing change only catalog identity: each
// imported entry keeps the SKILL.md declared name, and materialization still
// links the binding-qualified sink leaf to the unchanged authored source.
func TestLoadCityCatalogImportedSkillKeepsDeclaredName(t *testing.T) {
	t.Setenv("GC_HOME", "")
	const authored = "---\nname: task-helper\ndescription: Help with tasks\n---\nbody\n"
	writeAuthored := func(skillsDir string) string {
		t.Helper()
		dir := filepath.Join(skillsDir, "task-helper")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(authored), 0o644); err != nil {
			t.Fatal(err)
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			t.Fatal(err)
		}
		return abs
	}
	corePack, extraPack := t.TempDir(), t.TempDir()
	coreSource := writeAuthored(filepath.Join(corePack, "skills"))
	writeAuthored(filepath.Join(extraPack, "skills"))

	cat, err := LoadCityCatalog("",
		config.DiscoveredSkillCatalog{SourceDir: filepath.Join(corePack, "skills"), PackDir: corePack, PackName: "core", BindingName: "core"},
		config.DiscoveredSkillCatalog{SourceDir: filepath.Join(extraPack, "skills"), PackDir: extraPack, PackName: "extra", BindingName: "extra"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Entries) != 2 {
		t.Fatalf("entries = %+v, want 2", cat.Entries)
	}
	for _, e := range cat.Entries {
		if e.FrontmatterName != "task-helper" {
			t.Errorf("entry %q FrontmatterName = %q, want task-helper", e.Name, e.FrontmatterName)
		}
	}
	if got := cat.Entries[0]; got.Name != "core.task-helper" || got.Origin != "core" || got.Source != coreSource {
		t.Fatalf("entry[0] = %+v, want Name=core.task-helper Origin=core Source=%s", got, coreSource)
	}
	if got := cat.Entries[1]; got.Name != "extra.task-helper" || got.Origin != "extra" {
		t.Fatalf("entry[1] = %+v, want Name=extra.task-helper Origin=extra", got)
	}

	// An agent-local skill shadows extra.task-helper by catalog name.
	agentDir := filepath.Join(t.TempDir(), "skills")
	localDir := filepath.Join(agentDir, "extra.task-helper")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "SKILL.md"), []byte("---\nname: local-helper\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	agentCat, err := LoadAgentCatalog(agentDir)
	if err != nil {
		t.Fatal(err)
	}
	desired := EffectiveSet(cat, agentCat)
	if len(desired) != 2 || desired[1].Name != "extra.task-helper" || desired[1].FrontmatterName != "local-helper" || desired[1].Origin != "agent" {
		t.Fatalf("effective set = %+v, want core.task-helper plus the agent-local extra.task-helper", desired)
	}

	sink, ok := VendorSink("opencode")
	if !ok {
		t.Fatal("no opencode sink")
	}
	sinkDir := filepath.Join(t.TempDir(), sink)
	if _, err := Run(Request{SinkDir: sinkDir, Desired: desired, OwnedRoots: append(append([]string(nil), cat.OwnedRoots...), agentCat.OwnedRoot)}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	link := filepath.Join(sinkDir, "core.task-helper")
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s mode = %v, want a symlink", link, info.Mode())
	}
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if target != coreSource {
		t.Errorf("%s -> %q, want the authored source %q", link, target, coreSource)
	}
	got, err := os.ReadFile(filepath.Join(coreSource, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != authored {
		t.Errorf("authored SKILL.md changed:\n%s", got)
	}
}

func TestLoadCityCatalogPreservesOwnedRootsOnReadError(t *testing.T) {
	t.Setenv("GC_HOME", "")
	pack := t.TempDir()
	skillsDir := filepath.Join(pack, "skills")
	mkSkill(t, skillsDir, "alpha")

	if err := os.Chmod(skillsDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(skillsDir, 0o755) })
	if _, err := os.ReadDir(skillsDir); err == nil {
		t.Skip("environment ignores chmod 000 (likely running as root)")
	}

	cat, err := LoadCityCatalog(skillsDir)
	if err == nil {
		t.Fatal("LoadCityCatalog should fail when skills dir is unreadable")
	}
	if len(cat.OwnedRoots) != 1 {
		t.Fatalf("owned roots = %v, want 1 root preserved on error", cat.OwnedRoots)
	}
	wantRoot, absErr := filepath.Abs(skillsDir)
	if absErr != nil {
		t.Fatal(absErr)
	}
	if cat.OwnedRoots[0] != wantRoot {
		t.Fatalf("owned root = %q, want %q", cat.OwnedRoots[0], wantRoot)
	}
}

func TestLoadCityCatalogPreservesLaterImportedOwnedRootsOnEarlyReadError(t *testing.T) {
	t.Setenv("GC_HOME", "")
	laterDir := filepath.Join(t.TempDir(), "later", "skills")
	mkSkill(t, laterDir, "beta")

	tooLongDir := filepath.Join(t.TempDir(), strings.Repeat("x", 5000))
	cat, err := LoadCityCatalog("",
		config.DiscoveredSkillCatalog{
			SourceDir:   tooLongDir,
			BindingName: "broken",
		},
		config.DiscoveredSkillCatalog{
			SourceDir:   laterDir,
			BindingName: "later",
		},
	)
	if err == nil {
		t.Fatal("LoadCityCatalog should fail when an imported skills dir cannot be stated")
	}

	wantLater, absErr := filepath.Abs(laterDir)
	if absErr != nil {
		t.Fatal(absErr)
	}
	if !slices.Contains(cat.OwnedRoots, wantLater) {
		t.Fatalf("owned roots = %v, want later imported root %q preserved", cat.OwnedRoots, wantLater)
	}
}

func TestLoadCityCatalogIgnoresUnknownImplicitImport(t *testing.T) {
	overrideBootstrapPacks(t, "core")
	gcHome := setupBootstrapHome(t, map[string][]string{
		"core": {"alpha"},
	})
	// Add a non-bootstrap import — must not contribute, per spec.
	implicit := filepath.Join(gcHome, "implicit-import.toml")
	data, err := os.ReadFile(implicit)
	if err != nil {
		t.Fatal(err)
	}
	extraSkills := filepath.Join(gcHome, "cache", "repos", "stranger", "skills")
	mkSkill(t, extraSkills, "stranger-skill")
	appended := string(data) + "\n[imports.\"stranger\"]\nsource = \"stranger-source\"\nversion = \"0.1.0\"\ncommit = \"deadbeef\"\n"
	if err := os.WriteFile(implicit, []byte(appended), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GC_HOME", gcHome)
	cat, err := LoadCityCatalog("")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range cat.Entries {
		if e.Name == "stranger-skill" {
			t.Fatalf("non-bootstrap import contributed entry: %+v", e)
		}
	}
}

func TestLoadAgentCatalogEmpty(t *testing.T) {
	t.Parallel()
	cat, err := LoadAgentCatalog("")
	if err != nil || cat.OwnedRoot != "" || len(cat.Entries) != 0 {
		t.Fatalf("empty agent catalog: got %+v err %v", cat, err)
	}
}

func TestLoadAgentCatalogLists(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mkSkill(t, dir, "private")
	cat, err := LoadAgentCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Entries) != 1 || cat.Entries[0].Name != "private" || cat.Entries[0].Origin != "agent" {
		t.Fatalf("agent catalog: %+v", cat)
	}
	abs, _ := filepath.Abs(dir)
	if cat.OwnedRoot != abs {
		t.Fatalf("OwnedRoot = %q, want %q", cat.OwnedRoot, abs)
	}
}

func TestEffectiveSetAgentLocalWins(t *testing.T) {
	t.Parallel()
	city := CityCatalog{
		Entries: []SkillEntry{
			{Name: "alpha", Source: "/city/skills/alpha", Origin: "city"},
			{Name: "shared", Source: "/city/skills/shared", Origin: "city"},
		},
	}
	agent := AgentCatalog{
		Entries: []SkillEntry{
			{Name: "shared", Source: "/agent/skills/shared", Origin: "agent"},
			{Name: "private", Source: "/agent/skills/private", Origin: "agent"},
		},
	}
	got := EffectiveSet(city, agent)
	if len(got) != 3 {
		t.Fatalf("want 3 entries, got %d (%+v)", len(got), got)
	}
	byName := make(map[string]SkillEntry, len(got))
	for _, e := range got {
		byName[e.Name] = e
	}
	if byName["shared"].Origin != "agent" || byName["shared"].Source != "/agent/skills/shared" {
		t.Errorf("agent did not win on shared: %+v", byName["shared"])
	}
	if byName["alpha"].Origin != "city" || byName["private"].Origin != "agent" {
		t.Errorf("non-collision wrong: alpha=%+v private=%+v", byName["alpha"], byName["private"])
	}
}

func TestMaterializeAgentCreatesSink(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mkSkill(t, src, "alpha")
	sink := filepath.Join(t.TempDir(), "deeply", "nested", "skills")

	res, err := Run(Request{
		SinkDir:    sink,
		Desired:    []SkillEntry{{Name: "alpha", Source: filepath.Join(src, "alpha"), Origin: "city"}},
		OwnedRoots: []string{src},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Materialized, []string{"alpha"}) {
		t.Fatalf("materialized = %v", res.Materialized)
	}
	target, err := os.Readlink(filepath.Join(sink, "alpha"))
	if err != nil {
		t.Fatal(err)
	}
	if target != filepath.Join(src, "alpha") {
		t.Fatalf("target = %q, want %q", target, filepath.Join(src, "alpha"))
	}
}

func TestMaterializeAgentIdempotent(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mkSkill(t, src, "alpha")
	sink := filepath.Join(t.TempDir(), "skills")
	desired := []SkillEntry{{Name: "alpha", Source: filepath.Join(src, "alpha"), Origin: "city"}}

	for i := 0; i < 3; i++ {
		res, err := Run(Request{
			SinkDir:    sink,
			Desired:    desired,
			OwnedRoots: []string{src},
		})
		if err != nil {
			t.Fatalf("pass %d: %v", i, err)
		}
		if !reflect.DeepEqual(res.Materialized, []string{"alpha"}) {
			t.Fatalf("pass %d materialized = %v", i, res.Materialized)
		}
		if len(res.Skipped) != 0 || len(res.LegacyMigrated) != 0 || len(res.Warnings) != 0 {
			t.Fatalf("pass %d non-empty side channels: %+v", i, res)
		}
	}
}

// TestMaterializeAgentDecisionMatrix exercises the seven-row safety
// matrix from engdocs/proposals/skill-materialization.md.
func TestMaterializeAgentDecisionMatrix(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mkSkill(t, src, "keep")
	mkSkill(t, src, "drift-to")
	mkSkill(t, src, "drift-from")
	mkSkill(t, src, "external-name")
	mkSkill(t, src, "user-file-name")
	mkSkill(t, src, "user-dir-name")

	external := t.TempDir()
	mkSkill(t, external, "external-target")

	sink := filepath.Join(t.TempDir(), "skills")
	if err := os.MkdirAll(sink, 0o755); err != nil {
		t.Fatal(err)
	}

	// Pre-existing entries representing each row of the matrix.

	// Row 1: symlink, gc-managed, desired, target matches → Keep.
	mustSymlink(t, filepath.Join(src, "keep"), filepath.Join(sink, "keep"))

	// Row 2: symlink, gc-managed, desired, target drifted → atomic replace.
	mustSymlink(t, filepath.Join(src, "drift-from"), filepath.Join(sink, "drift"))

	// Row 3: symlink, gc-managed, NOT desired → delete.
	mustSymlink(t, filepath.Join(src, "drift-from"), filepath.Join(sink, "orphan"))

	// Row 4: symlink, gc-managed, dangling → delete. Use a path that
	// IS under the owned root but does not exist on disk.
	mustSymlink(t, filepath.Join(src, "this-skill-was-removed"), filepath.Join(sink, "dangling"))

	// Row 5: symlink, target external → leave alone.
	mustSymlink(t, filepath.Join(external, "external-target"), filepath.Join(sink, "external-name"))

	// Row 6: regular file → leave alone (also blocks any matching desired entry).
	if err := os.WriteFile(filepath.Join(sink, "user-file-name"), []byte("user content"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Row 7: regular directory → leave alone.
	if err := os.MkdirAll(filepath.Join(sink, "user-dir-name"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sink, "user-dir-name", "note.md"), []byte("user"), 0o644); err != nil {
		t.Fatal(err)
	}

	desired := []SkillEntry{
		{Name: "keep", Source: filepath.Join(src, "keep"), Origin: "city"},
		{Name: "drift", Source: filepath.Join(src, "drift-to"), Origin: "city"},
		{Name: "external-name", Source: filepath.Join(src, "external-name"), Origin: "city"},
		{Name: "user-file-name", Source: filepath.Join(src, "user-file-name"), Origin: "city"},
		{Name: "user-dir-name", Source: filepath.Join(src, "user-dir-name"), Origin: "city"},
		// Note: 'orphan' and 'dangling' are intentionally NOT desired.
	}

	res, err := Run(Request{
		SinkDir:    sink,
		Desired:    desired,
		OwnedRoots: []string{src},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Row 1: keep present, untouched.
	checkSymlink(t, filepath.Join(sink, "keep"), filepath.Join(src, "keep"))

	// Row 2: drift atomically replaced.
	checkSymlink(t, filepath.Join(sink, "drift"), filepath.Join(src, "drift-to"))

	// Row 3: orphan deleted.
	if _, err := os.Lstat(filepath.Join(sink, "orphan")); !os.IsNotExist(err) {
		t.Errorf("orphan symlink still present (err=%v)", err)
	}

	// Row 4: dangling deleted.
	if _, err := os.Lstat(filepath.Join(sink, "dangling")); !os.IsNotExist(err) {
		t.Errorf("dangling symlink still present (err=%v)", err)
	}

	// Row 5: external-target symlink preserved.
	tgt, err := os.Readlink(filepath.Join(sink, "external-name"))
	if err != nil {
		t.Errorf("external symlink read: %v", err)
	}
	if tgt != filepath.Join(external, "external-target") {
		t.Errorf("external symlink overwritten: target=%q", tgt)
	}

	// Row 6: regular file preserved, desired entry recorded as Skipped.
	body, err := os.ReadFile(filepath.Join(sink, "user-file-name"))
	if err != nil || string(body) != "user content" {
		t.Errorf("user file modified: body=%q err=%v", string(body), err)
	}

	// Row 7: regular dir preserved.
	body, err = os.ReadFile(filepath.Join(sink, "user-dir-name", "note.md"))
	if err != nil || string(body) != "user" {
		t.Errorf("user dir modified: body=%q err=%v", string(body), err)
	}

	// Sanity: results contain exactly the right names. Materialized
	// includes keep + drift; external-name was preserved as a
	// user-owned symlink and is therefore Skipped.
	wantMaterialized := []string{"drift", "keep"}
	if !reflect.DeepEqual(res.Materialized, wantMaterialized) {
		t.Errorf("materialized = %v, want %v", res.Materialized, wantMaterialized)
	}
	skippedNames := skippedToNames(res.Skipped)
	wantSkipped := []string{"external-name", "user-dir-name", "user-file-name"}
	if !reflect.DeepEqual(skippedNames, wantSkipped) {
		t.Errorf("skipped = %v, want %v", skippedNames, wantSkipped)
	}
}

func TestMaterializeAgentLegacyStubMigratedThenSymlinked(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mkSkill(t, src, "gc-work")
	sink := filepath.Join(t.TempDir(), "claude", "skills")
	if err := os.MkdirAll(filepath.Join(sink, "gc-work"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(sink, "gc-work", "SKILL.md"),
		[]byte(legacyStubBodies["gc-work"]), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(Request{
		SinkDir:     sink,
		Desired:     []SkillEntry{{Name: "gc-work", Source: filepath.Join(src, "gc-work"), Origin: "core"}},
		OwnedRoots:  []string{src},
		LegacyNames: LegacyStubNames(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.LegacyMigrated, []string{"gc-work"}) {
		t.Fatalf("LegacyMigrated = %v", res.LegacyMigrated)
	}
	if !reflect.DeepEqual(res.Materialized, []string{"gc-work"}) {
		t.Fatalf("Materialized = %v", res.Materialized)
	}
	checkSymlink(t, filepath.Join(sink, "gc-work"), filepath.Join(src, "gc-work"))
}

func TestMaterializeAgentLegacyStubPreservesUserContent(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mkSkill(t, src, "gc-work")
	sink := filepath.Join(t.TempDir(), "skills")
	if err := os.MkdirAll(filepath.Join(sink, "gc-work"), 0o755); err != nil {
		t.Fatal(err)
	}
	customBody := "---\nname: gc-work\ndescription: my custom skill\n---\n\nUser-defined content.\n"
	if err := os.WriteFile(
		filepath.Join(sink, "gc-work", "SKILL.md"),
		[]byte(customBody), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(Request{
		SinkDir:     sink,
		Desired:     []SkillEntry{{Name: "gc-work", Source: filepath.Join(src, "gc-work"), Origin: "core"}},
		OwnedRoots:  []string{src},
		LegacyNames: LegacyStubNames(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.LegacyMigrated) != 0 {
		t.Fatalf("LegacyMigrated should be empty; got %v", res.LegacyMigrated)
	}
	if len(res.Materialized) != 0 {
		t.Fatalf("Materialized should be empty; got %v", res.Materialized)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Name != "gc-work" {
		t.Fatalf("Skipped = %+v", res.Skipped)
	}
	body, err := os.ReadFile(filepath.Join(sink, "gc-work", "SKILL.md"))
	if err != nil || string(body) != customBody {
		t.Errorf("user content modified: body=%q err=%v", string(body), err)
	}
}

func TestMaterializeAgentLegacyStubExtraFilesPreserved(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mkSkill(t, src, "gc-work")
	sink := filepath.Join(t.TempDir(), "skills")
	stubDir := filepath.Join(sink, "gc-work")
	if err := os.MkdirAll(stubDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stubDir, "SKILL.md"), []byte(legacyStubBodies["gc-work"]), 0o644); err != nil {
		t.Fatal(err)
	}
	// User added a sibling file — directory no longer matches stub shape.
	if err := os.WriteFile(filepath.Join(stubDir, "notes.md"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(Request{
		SinkDir:     sink,
		Desired:     []SkillEntry{{Name: "gc-work", Source: filepath.Join(src, "gc-work"), Origin: "core"}},
		OwnedRoots:  []string{src},
		LegacyNames: LegacyStubNames(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.LegacyMigrated) != 0 {
		t.Fatalf("LegacyMigrated = %v (must be empty when sibling files exist)", res.LegacyMigrated)
	}
	if _, err := os.Stat(filepath.Join(stubDir, "notes.md")); err != nil {
		t.Errorf("user sibling file removed: %v", err)
	}
}

func TestMaterializeAgentSinkDirRequired(t *testing.T) {
	t.Parallel()
	if _, err := Run(Request{}); err == nil {
		t.Fatal("expected error for empty SinkDir")
	}
}

// legacyRootTarget builds a symlink at sink/<name> pointing into a
// retired root (e.g. the pre-#3344 .gc/system/packs projection) that no
// longer exists on disk — the orphaned shape hq-38je root-caused.
func mustDanglingLegacyLink(t *testing.T, sink, name, legacyRoot string) string {
	t.Helper()
	target := filepath.Join(legacyRoot, "core", "skills", name)
	mustSymlink(t, target, filepath.Join(sink, name))
	return target
}

func TestRunDeletesDanglingLegacyRootLink(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mkSkill(t, src, "gc-work")
	sink := t.TempDir()
	legacyRoot := filepath.Join(t.TempDir(), ".gc", "system", "packs") // never created — retired
	mustDanglingLegacyLink(t, sink, "qlandia-crew.prep-convoy", legacyRoot)

	_, err := Run(Request{
		SinkDir:          sink,
		Desired:          []SkillEntry{{Name: "gc-work", Source: filepath.Join(src, "gc-work"), Origin: "core"}},
		OwnedRoots:       []string{src},
		LegacyOwnedRoots: []string{legacyRoot},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(sink, "qlandia-crew.prep-convoy")); !os.IsNotExist(err) {
		t.Errorf("dangling legacy link survived: lstat err=%v", err)
	}
	checkSymlink(t, filepath.Join(sink, "gc-work"), filepath.Join(src, "gc-work"))
}

func TestRunRepointsDesiredLegacyRootLink(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mkSkill(t, src, "gc-mail")
	sink := t.TempDir()
	legacyRoot := filepath.Join(t.TempDir(), ".gc", "system", "packs")
	mustDanglingLegacyLink(t, sink, "gc-mail", legacyRoot)

	res, err := Run(Request{
		SinkDir:          sink,
		Desired:          []SkillEntry{{Name: "gc-mail", Source: filepath.Join(src, "gc-mail"), Origin: "core"}},
		OwnedRoots:       []string{src},
		LegacyOwnedRoots: []string{legacyRoot},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Materialized, []string{"gc-mail"}) {
		t.Fatalf("Materialized = %v", res.Materialized)
	}
	checkSymlink(t, filepath.Join(sink, "gc-mail"), filepath.Join(src, "gc-mail"))
	if len(res.Skipped) != 0 {
		t.Errorf("legacy-target link misreported as user-owned: %+v", res.Skipped)
	}
}

func TestRunRepointsLiveDesiredLegacyRootLink(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mkSkill(t, src, "gc-mail")
	sink := t.TempDir()
	// Legacy target still exists on disk (e.g. an old cache checkout not
	// yet pruned): a desired name must still re-point at the current
	// source — the pre-manifest #4130 case.
	legacyRoot := t.TempDir()
	legacyTarget := filepath.Join(legacyRoot, "oldsha", "skills", "gc-mail")
	if err := os.MkdirAll(legacyTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, legacyTarget, filepath.Join(sink, "gc-mail"))

	res, err := Run(Request{
		SinkDir:          sink,
		Desired:          []SkillEntry{{Name: "gc-mail", Source: filepath.Join(src, "gc-mail"), Origin: "core"}},
		OwnedRoots:       []string{src},
		LegacyOwnedRoots: []string{legacyRoot},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Materialized, []string{"gc-mail"}) {
		t.Fatalf("Materialized = %v", res.Materialized)
	}
	checkSymlink(t, filepath.Join(sink, "gc-mail"), filepath.Join(src, "gc-mail"))
}

func TestRunKeepsLiveUndesiredLegacyRootLink(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	sink := t.TempDir()
	// Live legacy target + name not desired: leave alone. Deleting a
	// still-resolving link could strand content the user relies on; the
	// doctor check surfaces it instead.
	legacyRoot := t.TempDir()
	legacyTarget := filepath.Join(legacyRoot, "core", "skills", "old-skill")
	if err := os.MkdirAll(legacyTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, legacyTarget, filepath.Join(sink, "old-skill"))

	_, err := Run(Request{
		SinkDir:          sink,
		Desired:          nil,
		OwnedRoots:       []string{src},
		LegacyOwnedRoots: []string{legacyRoot},
	})
	if err != nil {
		t.Fatal(err)
	}
	checkSymlink(t, filepath.Join(sink, "old-skill"), legacyTarget)
}

func TestRunKeepsDanglingLegacyRootLinkWithoutOptIn(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	sink := t.TempDir()
	legacyRoot := filepath.Join(t.TempDir(), ".gc", "system", "packs")
	target := mustDanglingLegacyLink(t, sink, "core.gc-mail", legacyRoot)

	// No LegacyOwnedRoots: the historical behavior — orphaned pre-manifest
	// links classify as user-owned and survive forever.
	_, err := Run(Request{
		SinkDir:    sink,
		OwnedRoots: []string{src},
	})
	if err != nil {
		t.Fatal(err)
	}
	checkSymlink(t, filepath.Join(sink, "core.gc-mail"), target)
}

func TestRunDeletesDanglingCacheRepoLink(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	sink := t.TempDir()
	// Cache checkout pruned out from under a pre-manifest link.
	cacheRoot := filepath.Join(t.TempDir(), ".gc", "cache", "repos")
	target := filepath.Join(cacheRoot, "be555e483c79", "internal", "bootstrap", "packs", "core", "skills", "gc-mail")
	mustSymlink(t, target, filepath.Join(sink, "core.gc-mail"))

	_, err := Run(Request{
		SinkDir:          sink,
		OwnedRoots:       []string{src},
		LegacyOwnedRoots: []string{cacheRoot},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(sink, "core.gc-mail")); !os.IsNotExist(err) {
		t.Errorf("dangling cache-target link survived: lstat err=%v", err)
	}
}

func TestMaterializeAgentRemovesAllOwnedWhenDesiredEmpty(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mkSkill(t, src, "alpha")
	mkSkill(t, src, "beta")
	sink := filepath.Join(t.TempDir(), "skills")
	if err := os.MkdirAll(sink, 0o755); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, filepath.Join(src, "alpha"), filepath.Join(sink, "alpha"))
	mustSymlink(t, filepath.Join(src, "beta"), filepath.Join(sink, "beta"))
	// User content survives.
	if err := os.WriteFile(filepath.Join(sink, "user.md"), []byte("u"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(Request{
		SinkDir:    sink,
		OwnedRoots: []string{src},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Materialized) != 0 {
		t.Fatalf("nothing should be materialized; got %v", res.Materialized)
	}
	if _, err := os.Lstat(filepath.Join(sink, "alpha")); !os.IsNotExist(err) {
		t.Errorf("alpha not removed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(sink, "beta")); !os.IsNotExist(err) {
		t.Errorf("beta not removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sink, "user.md")); err != nil {
		t.Errorf("user file removed: %v", err)
	}
}

// TestMaterializeAgentAliasedOwnedRoot exercises the path-alias case
// from the Phase 2 review: when the owned root is supplied as a path
// that traverses a symlink (e.g., /tmp/proj/skills where /tmp →
// /private/tmp on macOS), the materializer must still recognize
// previously-written symlinks pointing at the resolved form as its
// own. Without canonicalisation the symlink would be reclassified as
// external and never updated.
func TestMaterializeAgentAliasedOwnedRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// Real source dir: <root>/realDir/skills
	realSkills := filepath.Join(root, "realDir", "skills")
	mkSkill(t, realSkills, "alpha")
	// Symlinked alias: <root>/alias -> <root>/realDir
	if err := os.Symlink(filepath.Join(root, "realDir"), filepath.Join(root, "alias")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	aliasedRoot := filepath.Join(root, "alias", "skills")

	sink := filepath.Join(t.TempDir(), "skills")

	// First pass: materialize via the aliased owned-root path. The link
	// target is also written using the aliased path.
	res, err := Run(Request{
		SinkDir:    sink,
		Desired:    []SkillEntry{{Name: "alpha", Source: filepath.Join(aliasedRoot, "alpha"), Origin: "city"}},
		OwnedRoots: []string{aliasedRoot},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Materialized, []string{"alpha"}) {
		t.Fatalf("first pass materialized = %v", res.Materialized)
	}

	// Second pass: same desired set, but supply the owned root via the
	// canonical (resolved) path. Without canonicalisation the symlink
	// written above would be classified as external; cleanup would skip
	// it and the create loop would Skip the desired entry as a
	// "user-owned symlink at sink path" — not what we want.
	res2, err := Run(Request{
		SinkDir:    sink,
		Desired:    []SkillEntry{{Name: "alpha", Source: filepath.Join(realSkills, "alpha"), Origin: "city"}},
		OwnedRoots: []string{realSkills},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res2.Materialized, []string{"alpha"}) {
		t.Fatalf("second pass materialized = %v (want [alpha]); skipped=%+v warnings=%v",
			res2.Materialized, res2.Skipped, res2.Warnings)
	}
	if len(res2.Skipped) != 0 {
		t.Fatalf("aliased root reclassified as user-owned: %+v", res2.Skipped)
	}
}

// TestMaterializeAgentSelfHealsAfterOwnedRootMoves pins
// gastownhall/gascity#4130: a pinned pack sha bump moves an imported
// catalog's OwnedRoots entry to a brand-new content-addressed cache
// checkout (unrelated path — cache keys are sha256(source+commit), no
// stable parent to widen ownership to). The symlink materialize wrote
// under the OLD root is no longer under any CURRENT owned root, so
// without the ownership manifest the cleanup walk would misclassify it
// as user-placed and the create step would report "user-owned symlink
// at sink path" forever, instead of self-healing to the new sha.
func TestMaterializeAgentSelfHealsAfterOwnedRootMoves(t *testing.T) {
	t.Parallel()
	// Two unrelated cache checkouts, standing in for sha A and sha B —
	// deliberately NOT nested under a shared parent, matching the real
	// sha256(source+commit) cache-key scheme that gives each pin its own
	// unrelated directory name.
	shaA := filepath.Join(t.TempDir(), "cache-aaaa")
	mkSkill(t, shaA, "alpha")
	shaB := filepath.Join(t.TempDir(), "cache-bbbb")
	mkSkill(t, shaB, "alpha")
	sink := filepath.Join(t.TempDir(), "skills")

	// Pass 1: pin resolves to sha A.
	res1, err := Run(Request{
		SinkDir:    sink,
		Desired:    []SkillEntry{{Name: "alpha", Source: filepath.Join(shaA, "alpha"), Origin: "city"}},
		OwnedRoots: []string{shaA},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res1.Materialized, []string{"alpha"}) {
		t.Fatalf("pass 1 materialized = %v, want [alpha]", res1.Materialized)
	}

	// Pass 2: pin bumps to sha B. OwnedRoots no longer includes shaA at
	// all — the pre-fix bug: cleanup sees the existing symlink still
	// pointing at shaA, finds it under no current owned root, leaves it
	// alone as "external", and the create step then finds the sink path
	// occupied and reports it as user-owned instead of replacing it.
	res2, err := Run(Request{
		SinkDir:    sink,
		Desired:    []SkillEntry{{Name: "alpha", Source: filepath.Join(shaB, "alpha"), Origin: "city"}},
		OwnedRoots: []string{shaB},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res2.Materialized, []string{"alpha"}) {
		t.Fatalf("pass 2 materialized = %v (want [alpha] via self-heal); skipped=%+v warnings=%v",
			res2.Materialized, res2.Skipped, res2.Warnings)
	}
	if len(res2.Skipped) != 0 {
		t.Fatalf("sha-bump symlink misclassified as user-owned: %+v", res2.Skipped)
	}
	got, err := os.Readlink(filepath.Join(sink, "alpha"))
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(shaB, "alpha") {
		t.Errorf("symlink target = %q, want %q (still pointing at the old sha A checkout)", got, filepath.Join(shaB, "alpha"))
	}
}

// TestMaterializeAgentSelfHealDoesNotAdoptGenuineUserSymlink guards the
// safety property #4130's fix must preserve: the ownership manifest only
// recognizes a symlink as gc's own when its CURRENT on-disk target
// matches what THIS materializer previously wrote for that exact name.
// A symlink a user placed themselves at a name gc also wants to manage —
// pointing at a path gc never wrote — must still be left alone as
// user-owned, manifest or no manifest.
func TestMaterializeAgentSelfHealDoesNotAdoptGenuineUserSymlink(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mkSkill(t, src, "alpha")
	userTarget := t.TempDir()
	mkSkill(t, userTarget, "override")
	sink := filepath.Join(t.TempDir(), "skills")

	// User places their own override symlink at the sink path gc also
	// wants to manage, pointing at a location gc never wrote.
	mustSymlink(t, filepath.Join(userTarget, "override"), filepath.Join(sink, "alpha"))

	res, err := Run(Request{
		SinkDir:    sink,
		Desired:    []SkillEntry{{Name: "alpha", Source: filepath.Join(src, "alpha"), Origin: "city"}},
		OwnedRoots: []string{src},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Materialized) != 0 {
		t.Fatalf("materialized = %v, want none — user's symlink must be left alone", res.Materialized)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Name != "alpha" {
		t.Fatalf("Skipped = %+v, want alpha reported as user-owned", res.Skipped)
	}
	got, err := os.Readlink(filepath.Join(sink, "alpha"))
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(userTarget, "override") {
		t.Errorf("user's symlink target changed to %q, want untouched %q", got, filepath.Join(userTarget, "override"))
	}
}

// TestMaterializeAgentRelativeSymlinkLeftAlone is the regression for
// the pass-2 Codex finding: a sink entry that is a relative-target
// symlink (which the materializer never writes — it always uses
// absolute targets) must be treated as user-placed and left alone.
// Without the IsAbs short-circuit, filepath.Abs would resolve the
// relative path against the process cwd and may falsely classify
// the link as gc-owned, leading to incorrect cleanup.
func TestMaterializeAgentRelativeSymlinkLeftAlone(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mkSkill(t, src, "alpha")
	sink := filepath.Join(t.TempDir(), "skills")
	if err := os.MkdirAll(sink, 0o755); err != nil {
		t.Fatal(err)
	}
	// User-placed relative symlink at the sink, pointing somewhere
	// arbitrary by relative path.
	if err := os.Symlink("../../elsewhere", filepath.Join(sink, "user-rel")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	res, err := Run(Request{
		SinkDir:    sink,
		Desired:    []SkillEntry{{Name: "alpha", Source: filepath.Join(src, "alpha"), Origin: "city"}},
		OwnedRoots: []string{src},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The relative symlink must remain untouched.
	tgt, err := os.Readlink(filepath.Join(sink, "user-rel"))
	if err != nil {
		t.Fatalf("user-rel removed: %v", err)
	}
	if tgt != "../../elsewhere" {
		t.Errorf("user-rel target rewritten: %q", tgt)
	}
	if !reflect.DeepEqual(res.Materialized, []string{"alpha"}) {
		t.Errorf("alpha not materialized alongside user-rel: %v", res.Materialized)
	}
	for _, w := range res.Warnings {
		if strings.Contains(w, "user-rel") || strings.Contains(w, "elsewhere") {
			t.Errorf("relative symlink produced warning: %q", w)
		}
	}
}

func TestCanonicalizePath(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	realDir := filepath.Join(root, "realDir")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(realDir, alias); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	// Existing directory: alias resolves to realDir.
	got, err := canonicalizePath(alias)
	if err != nil {
		t.Fatal(err)
	}
	// Canonicalize the expectation the same way canonicalizePath does. Bare
	// EvalSymlinks is a different canonical form on macOS, where it reports
	// /private/var/... while the production normalizer collapses the
	// equivalent /var alias. The comparison stays exact, so an unresolved
	// alias still fails.
	expected := testutil.CanonicalPath(alias)
	if got != expected {
		t.Errorf("alias dir: got %q, want %q", got, expected)
	}

	// Missing tail under an aliased ancestor: walk-up + suffix re-append.
	missing := filepath.Join(alias, "not-yet-created", "leaf")
	got, err = canonicalizePath(missing)
	if err != nil {
		t.Fatal(err)
	}
	wantPrefix := testutil.CanonicalPath(alias)
	wantMissing := filepath.Join(wantPrefix, "not-yet-created", "leaf")
	if got != wantMissing {
		t.Errorf("missing tail: got %q, want %q", got, wantMissing)
	}

	// Empty input.
	if got, err := canonicalizePath(""); err != nil || got != "" {
		t.Errorf("empty: got (%q, %v), want (\"\", nil)", got, err)
	}
}

func TestTargetUnderOwnedRoot(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		target string
		roots  []string
		want   bool
	}{
		{"under root", "/srv/skills/foo", []string{"/srv/skills"}, true},
		{"exact root", "/srv/skills", []string{"/srv/skills"}, true},
		{"sibling not match", "/srv/skills2/foo", []string{"/srv/skills"}, false},
		{"unrelated", "/elsewhere/foo", []string{"/srv/skills"}, false},
		{"relative not owned", "../skills/foo", []string{"/srv/skills"}, false},
		{"second root matches", "/other/here", []string{"/srv/skills", "/other"}, true},
		{"empty roots", "/anywhere", nil, false},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := targetUnderOwnedRoot(c.target, c.roots); got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestAtomicSymlinkReplaces(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target1 := filepath.Join(dir, "t1")
	target2 := filepath.Join(dir, "t2")
	if err := os.WriteFile(target1, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target2, []byte("2"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")

	if err := atomicSymlink(target1, link); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.Readlink(link); got != target1 {
		t.Fatalf("first link target = %q", got)
	}
	if err := atomicSymlink(target2, link); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.Readlink(link); got != target2 {
		t.Fatalf("second link target = %q", got)
	}
	// No leftover temp files.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".link.tmp.") {
			t.Errorf("temp file left behind: %s", e.Name())
		}
	}
}

func TestLegacyStubNamesCoverSevenTopics(t *testing.T) {
	t.Parallel()
	got := LegacyStubNames()
	want := []string{
		"gc-agents", "gc-city", "gc-dashboard", "gc-dispatch",
		"gc-mail", "gc-rigs", "gc-work",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// -- helpers ----------------------------------------------------------

func mkSkill(t *testing.T, root, name string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + name + "\ndescription: test skill\n---\nbody\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func checkSymlink(t *testing.T, link, wantTarget string) {
	t.Helper()
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat %q: %v", link, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%q is not a symlink (mode %v)", link, info.Mode())
	}
	tgt, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("readlink %q: %v", link, err)
	}
	if tgt != wantTarget {
		t.Fatalf("%q -> %q, want %q", link, tgt, wantTarget)
	}
}

func skippedToNames(skipped []SkippedConflict) []string {
	out := make([]string, len(skipped))
	for i, s := range skipped {
		out[i] = s.Name
	}
	sort.Strings(out)
	return out
}

// setupBootstrapHome creates a fake GC_HOME with bootstrap pack caches
// and an implicit-import.toml that points each named pack at its cache.
// Each pack receives a skills/ directory with the listed skill names.
//
// The returned path can be set as GC_HOME via t.Setenv.
func setupBootstrapHome(t *testing.T, packs map[string][]string) string {
	t.Helper()
	gcHome := t.TempDir()
	cacheRoot := filepath.Join(gcHome, "cache", "repos")
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	sb.WriteString("schema = 1\n")
	for name, skills := range packs {
		// One cache dir per pack; the dir name matches the pack name for
		// determinism. The materializer doesn't care what the dir name
		// is — only the source+commit pair, and we synthesize a unique
		// commit per pack so config.GlobalRepoCachePath returns the
		// path we created.
		commit := name + "-commit"
		source := "github.com/example/" + name
		// Pre-create the cache dir matching what GlobalRepoCachePath
		// will compute. We invoke the package function via the same
		// bootstrap helpers used by production code.
		// Use config.GlobalRepoCachePath to compute the canonical path.
		cacheDir := globalRepoCachePathHelper(gcHome, source, commit)
		skillsDir := filepath.Join(cacheDir, "skills")
		for _, skill := range skills {
			mkSkill(t, skillsDir, skill)
		}
		sb.WriteString("\n[imports.\"" + name + "\"]\n")
		sb.WriteString("source = \"" + source + "\"\n")
		sb.WriteString("version = \"0.1.0\"\n")
		sb.WriteString("commit = \"" + commit + "\"\n")
	}
	if err := os.WriteFile(filepath.Join(gcHome, "implicit-import.toml"), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return gcHome
}

// globalRepoCachePathHelper centralizes the import of config.GlobalRepoCachePath
// so the rest of the helpers don't need to know about that surface.
func globalRepoCachePathHelper(gcHome, source, commit string) string {
	return config.GlobalRepoCachePath(gcHome, source, commit)
}

// sinkSnapshot records every sink entry: a symlink's target, or "file"/"dir".
func sinkSnapshot(t *testing.T, sink string) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, err := os.ReadDir(sink)
	if os.IsNotExist(err) {
		return out
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		path := filepath.Join(sink, e.Name())
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				t.Fatal(err)
			}
			out[e.Name()] = "-> " + target
		case info.IsDir():
			out[e.Name()] = "dir"
		default:
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			out[e.Name()] = "file " + string(data)
		}
	}
	return out
}

// A DryRun reports what a real pass does, and writes nothing.
func TestRunDryRunReportsThePassWithoutWriting(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	for _, name := range []string{"keep", "drift-from", "drift-to", "fresh"} {
		mkSkill(t, src, name)
	}
	sink := filepath.Join(t.TempDir(), "skills")
	if err := os.MkdirAll(sink, 0o755); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, filepath.Join(src, "keep"), filepath.Join(sink, "keep"))
	mustSymlink(t, filepath.Join(src, "drift-from"), filepath.Join(sink, "drift"))
	mustSymlink(t, filepath.Join(src, "drift-from"), filepath.Join(sink, "orphan"))
	if err := os.WriteFile(filepath.Join(sink, "mine"), []byte("user content"), 0o644); err != nil {
		t.Fatal(err)
	}
	req := Request{
		SinkDir: sink,
		Desired: []SkillEntry{
			{Name: "keep", Source: filepath.Join(src, "keep"), Origin: "city"},
			{Name: "drift", Source: filepath.Join(src, "drift-to"), Origin: "city"},
			{Name: "fresh", Source: filepath.Join(src, "fresh"), Origin: "city"},
			{Name: "mine", Source: filepath.Join(src, "fresh"), Origin: "city"},
		},
		OwnedRoots: []string{src},
	}
	before := sinkSnapshot(t, sink)

	dry := req
	dry.DryRun = true
	plan, err := Run(dry)
	if err != nil {
		t.Fatalf("DryRun: %v", err)
	}
	if after := sinkSnapshot(t, sink); !reflect.DeepEqual(before, after) {
		t.Fatalf("DryRun wrote to the sink:\nbefore: %v\nafter:  %v", before, after)
	}
	if _, err := os.Stat(filepath.Join(sink, ownershipManifestFile)); !os.IsNotExist(err) {
		t.Fatalf("DryRun wrote the ownership manifest, stat err = %v", err)
	}

	applied, err := Run(req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for name, got := range map[string][2][]string{
		"Created":      {plan.Created, applied.Created},
		"Relinked":     {plan.Relinked, applied.Relinked},
		"Removed":      {plan.Removed, applied.Removed},
		"Materialized": {plan.Materialized, applied.Materialized},
	} {
		if !reflect.DeepEqual(got[0], got[1]) {
			t.Errorf("%s: DryRun %v, real pass %v", name, got[0], got[1])
		}
	}
	if !reflect.DeepEqual(plan.Created, []string{"fresh"}) || !reflect.DeepEqual(plan.Relinked, []string{"drift"}) || !reflect.DeepEqual(plan.Removed, []string{"orphan"}) {
		t.Fatalf("plan = created %v, relinked %v, removed %v", plan.Created, plan.Relinked, plan.Removed)
	}
	if got := skippedToNames(plan.Skipped); !reflect.DeepEqual(got, []string{"mine"}) {
		t.Fatalf("plan skipped = %v, want mine", got)
	}
}

// A DryRun neither creates a missing sink nor migrates a legacy stub, but it
// plans the links the real pass would create there.
func TestRunDryRunPlansMissingSinkAndLegacyStub(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	mkSkill(t, src, "gc-work")
	mkSkill(t, src, "alpha")
	sink := filepath.Join(t.TempDir(), "claude", "skills")
	missing := filepath.Join(t.TempDir(), "agents", "skills")
	if err := os.MkdirAll(filepath.Join(sink, "gc-work"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sink, "gc-work", "SKILL.md"), []byte(legacyStubBodies["gc-work"]), 0o644); err != nil {
		t.Fatal(err)
	}

	stub, err := Run(Request{
		SinkDir:     sink,
		Desired:     []SkillEntry{{Name: "gc-work", Source: filepath.Join(src, "gc-work"), Origin: "core"}},
		OwnedRoots:  []string{src},
		LegacyNames: LegacyStubNames(),
		DryRun:      true,
	})
	if err != nil {
		t.Fatalf("DryRun with legacy stub: %v", err)
	}
	if !reflect.DeepEqual(stub.LegacyMigrated, []string{"gc-work"}) || !reflect.DeepEqual(stub.Created, []string{"gc-work"}) {
		t.Fatalf("plan = migrated %v, created %v; want gc-work in both", stub.LegacyMigrated, stub.Created)
	}
	if info, err := os.Lstat(filepath.Join(sink, "gc-work")); err != nil || !info.IsDir() {
		t.Fatalf("DryRun touched the legacy stub: info=%v err=%v", info, err)
	}

	fresh, err := Run(Request{
		SinkDir:    missing,
		Desired:    []SkillEntry{{Name: "alpha", Source: filepath.Join(src, "alpha"), Origin: "city"}},
		OwnedRoots: []string{src},
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("DryRun into a missing sink: %v", err)
	}
	if !reflect.DeepEqual(fresh.Created, []string{"alpha"}) {
		t.Fatalf("plan created = %v, want alpha", fresh.Created)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("DryRun created the sink, stat err = %v", err)
	}
}

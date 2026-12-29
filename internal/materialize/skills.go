// Package materialize installs pack-defined skill catalogs into each
// agent's provider-specific skill sink. The package is the v0.15.1
// hotfix per engdocs/proposals/skill-materialization.md — no agent
// previously received pack skills, despite the v0.15.0 catalog walk
// surfacing them in `gc skill list`.
//
// Two callers are expected:
//
//   - The supervisor (gc start, every supervisor tick) walks all agents
//     and materializes into each agent's scope-root sink.
//   - `gc internal materialize-skills`, injected as a PreStart entry for
//     stage-2-eligible runtimes whose session WorkDir differs from the
//     scope root, materializes into the per-session worktree sink.
//
// Both callers funnel through MaterializeAgent. Materialization is
// idempotent — repeated passes converge on the same on-disk shape.
//
// The package owns three responsibilities:
//
//  1. Source discovery — enumerate the union of (city pack skills) ∪
//     (imported pack shared-skill catalogs) ∪ (legacy compatibility
//     bootstrap pack skills, when present) ∪ (the agent's local
//     skills), with agent-local entries winning on collision.
//  2. Cleanup by ownership-by-target-prefix — symlinks under the sink
//     whose target lives under a known gc-managed root are owned and
//     pruned/replaced; everything else is left alone.
//  3. Legacy stub migration — v0.15.0 wrote regular directories at the
//     same names the v0.15.1 core pack now ships; the materializer
//     removes those exact-shape stubs once before its first symlink
//     pass.
//
// Per the spec, this package does not perform fingerprint hashing or
// PreStart injection — those land in Phase 3 callers.
package materialize

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/gastownhall/gascity/internal/bootstrap"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/pathutil"
	"gopkg.in/yaml.v3"
)

// vendorSinks maps an agent provider to the relative directory under the
// agent's scope-root or session WorkDir where skills are materialized.
//
// Each path is the project-scoped skills directory that the provider's own
// CLI actually scans (a directory of <name>/SKILL.md), verified against
// vendor docs (2026-06):
//
//	claude   → .claude/skills   (code.claude.com/docs/en/skills)
//	codex    → .agents/skills   (developers.openai.com/codex/skills — Codex
//	                             scans .agents/skills from cwd up to the repo
//	                             root; it does NOT read a project-scoped
//	                             .codex/skills, only ~/.codex for user state)
//	gemini   → .gemini/skills   (github.com/google-gemini/gemini-cli docs/cli/skills.md)
//	opencode → .opencode/skills (opencode.ai/docs/skills)
//	mimocode → .mimocode/skills (mimo.xiaomi.com/mimocode/skills)
//	pi       → .agents/skills   (pi docs/skills.md "Locations", verified
//	                             against pi 0.84.2 — see below)
//
// pi is the one provider that shares another's sink. It scans two
// project-scoped locations, .pi/skills and .agents/skills, and .agents/skills
// is the correct target for three reasons:
//
//   - The only behavioral difference between them does not apply here. Both
//     discover <name>/SKILL.md directories recursively; .pi/skills
//     additionally discovers root .md files as individual skills, which this
//     package never writes — it materializes exclusively as <name> symlinks
//     to skill directories.
//   - pi documents .agents/skills as the cross-harness location, and relaxes
//     the Agent Skills name-matches-directory rule specifically because it is
//     "suboptimal for shared skill directories used across multiple agent
//     harnesses".
//   - Materializing to a separate .pi/skills alongside a codex agent's
//     .agents/skills would make pi scan both and hit its name-collision path
//     ("warn and keep the first skill found") on every shared skill.
//
// The other providers recognized by hooks.go (copilot, cursor, omp)
// intentionally have no entry — VendorSink returns ok=false so the caller
// can log a single skip line per session.
var vendorSinks = map[string]string{
	"claude":   ".claude/skills",
	"codex":    ".agents/skills",
	"gemini":   ".gemini/skills",
	"opencode": ".opencode/skills",
	"mimocode": ".mimocode/skills",
	"pi":       ".agents/skills",
}

// VendorSink returns the sink subdirectory for a provider, relative to
// an agent's workdir. Returns ok=false when the provider has no v0.15.1
// sink mapping — callers should skip materialization and log once per
// session.
func VendorSink(provider string) (string, bool) {
	sink, ok := vendorSinks[provider]
	return sink, ok
}

// SupportedVendors returns the set of providers with materialization
// sinks. Stable across calls; callers should not mutate the returned
// slice.
func SupportedVendors() []string {
	out := make([]string, 0, len(vendorSinks))
	for v := range vendorSinks {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// SkillEntry is a single skill source: the directory containing SKILL.md
// that a sink symlink will target.
type SkillEntry struct {
	// Name is the skill name (sink leaf). Matches the source directory
	// basename, e.g. "gc-work" or "plan", qualified as
	// "<binding>.<basename>" (e.g. "core.gc-work") for a skill imported
	// under a pack binding.
	Name string
	// Source is the absolute filesystem path of the source directory.
	// The materialized symlink targets this path.
	Source string
	// Origin is a diagnostic label describing which catalog this entry
	// came from. One of: "city", "<binding-name>" for an imported pack,
	// "<bootstrap-pack-name>", "agent".
	Origin string
	// Description is the one-line summary pulled from the SKILL.md YAML
	// frontmatter `description:` field, or "" when the frontmatter is
	// absent/malformed. Used by prompt-rendering surfaces that want to
	// show each skill's purpose alongside its name.
	Description string
	// FrontmatterName is the skill's declared name: the top-level string
	// `name:` of its SKILL.md YAML frontmatter, or "" when unavailable
	// (see declaredSkillName). It is display metadata only — a provider
	// that registers skills by frontmatter name loads the skill under it —
	// and never an identity key: Name keys the sink, manifest and
	// fingerprints.
	FrontmatterName string
}

// ShadowedEntry records a name that was provided by more than one source
// in the shared catalog. The winner kept its place; the loser was
// silently replaced. Surfaced for diagnostic logging.
type ShadowedEntry struct {
	// Name is the skill name involved in the collision.
	Name string
	// Winner is the origin label of the entry kept.
	Winner string
	// Loser is the origin label of the entry shadowed.
	Loser string
}

// CityCatalog is the shared skill catalog for a city: the union of the
// current city pack's skills, imported pack catalogs, and any legacy
// compatibility bootstrap packs, with earlier layers winning on name
// collision.
//
// CityCatalog is independent of any specific agent and may be reused
// across all agents in the same city.
type CityCatalog struct {
	// Entries is the deduplicated, precedence-resolved list of shared
	// skills. Sorted by Name for deterministic output.
	Entries []SkillEntry
	// OwnedRoots is the set of absolute path prefixes that mark
	// gc-managed shared-skill targets. Cleanup uses this list to decide
	// whether an existing sink symlink is "ours" and therefore eligible
	// for prune/replace.
	OwnedRoots []string
	// Shadowed records every name that was provided by more than one
	// source. The winning entry appears in Entries; this list is purely
	// diagnostic.
	Shadowed []ShadowedEntry
}

// AgentCatalog is one agent's private skill catalog
// (agents/<name>/skills/). It overlays the CityCatalog at materialization
// time, with agent-local entries winning on name collision.
type AgentCatalog struct {
	// Entries is the agent's local skill list, sorted by Name.
	Entries []SkillEntry
	// OwnedRoot is the absolute path of the agent's local skills
	// directory, or empty when the agent has no local catalog. Used
	// alongside CityCatalog.OwnedRoots so cleanup can prune symlinks
	// pointing at this agent's old skill dir.
	OwnedRoot string
}

// LoadCityCatalog discovers the shared skill catalog for a city.
//
// packSkillsDir is the city pack's `skills/` directory (typically
// cfg.PackSkillsDir from the loaded config). Pass "" if the city pack
// has no skills/ subdirectory.
//
// imported catalogs are binding-qualified shared skills roots composed
// from pack imports. Each catalog contributes `<binding>.<name>`
// entries to the shared city catalog.
//
// Legacy compatibility bootstrap packs are read from
// ~/.gc/implicit-import.toml via config.ReadImplicitImports. On the gc
// import launch path this is usually empty because BootstrapPacks is
// empty, but upgraded installs may still carry compatibility state.
func LoadCityCatalog(packSkillsDir string, imported ...config.DiscoveredSkillCatalog) (CityCatalog, error) {
	var (
		cat       CityCatalog
		nameOwner = make(map[string]int) // name → index into cat.Entries
		ownedSet  = make(map[string]struct{})
	)

	addEntry := func(entry SkillEntry) {
		if existing, dup := nameOwner[entry.Name]; dup {
			winner := cat.Entries[existing].Origin
			slog.Debug("skill shared-catalog name shadowed",
				"name", entry.Name,
				"winner", winner,
				"loser", entry.Origin,
			)
			cat.Shadowed = append(cat.Shadowed, ShadowedEntry{
				Name:   entry.Name,
				Winner: winner,
				Loser:  entry.Origin,
			})
			return
		}
		nameOwner[entry.Name] = len(cat.Entries)
		cat.Entries = append(cat.Entries, entry)
	}

	addRoot := func(root string) {
		if root == "" {
			return
		}
		abs, err := filepath.Abs(root)
		if err != nil {
			return
		}
		if _, dup := ownedSet[abs]; dup {
			return
		}
		ownedSet[abs] = struct{}{}
		cat.OwnedRoots = append(cat.OwnedRoots, abs)
	}

	if packSkillsDir != "" {
		addRoot(packSkillsDir)
	}
	for _, catalog := range imported {
		addRoot(catalog.SourceDir)
	}
	bootstrapDirs, err := bootstrapSkillDirs()
	if err != nil {
		return cat, err
	}
	for _, bd := range bootstrapDirs {
		addRoot(bd.Dir)
	}

	// City pack first — wins precedence over imported and compatibility
	// bootstrap entries.
	if packSkillsDir != "" {
		entries, err := readSkillDir(packSkillsDir, "city")
		if err != nil {
			return cat, fmt.Errorf("reading city pack skills %q: %w", packSkillsDir, err)
		}
		for _, e := range entries {
			addEntry(e)
		}
	}

	for _, catalog := range imported {
		origin := strings.TrimSpace(catalog.BindingName)
		if origin == "" {
			origin = strings.TrimSpace(catalog.PackName)
		}
		if origin == "" {
			origin = "import"
		}
		entries, err := readSkillDir(catalog.SourceDir, origin)
		if err != nil {
			return cat, fmt.Errorf("reading imported pack %q skills %q: %w", origin, catalog.SourceDir, err)
		}
		for _, e := range entries {
			if catalog.BindingName != "" {
				e.Name = catalog.BindingName + "." + e.Name
				e.Origin = catalog.BindingName
			}
			addEntry(e)
		}
	}

	for _, bd := range bootstrapDirs {
		entries, err := readSkillDir(bd.Dir, bd.Name)
		if err != nil {
			return cat, fmt.Errorf("reading compatibility bootstrap pack %q skills %q: %w", bd.Name, bd.Dir, err)
		}
		for _, e := range entries {
			addEntry(e)
		}
	}

	sort.Slice(cat.Entries, func(i, j int) bool { return cat.Entries[i].Name < cat.Entries[j].Name })
	sort.Slice(cat.Shadowed, func(i, j int) bool { return cat.Shadowed[i].Name < cat.Shadowed[j].Name })
	sort.Strings(cat.OwnedRoots)
	return cat, nil
}

// LoadAgentCatalog reads the agent's local skills directory, returning
// an AgentCatalog with one SkillEntry per `<dir>/<name>/SKILL.md`.
// Pass "" when the agent has no local skills; the result is a
// zero-value AgentCatalog.
func LoadAgentCatalog(agentSkillsDir string) (AgentCatalog, error) {
	if agentSkillsDir == "" {
		return AgentCatalog{}, nil
	}
	entries, err := readSkillDir(agentSkillsDir, "agent")
	if err != nil {
		return AgentCatalog{}, fmt.Errorf("reading agent skills %q: %w", agentSkillsDir, err)
	}
	abs, err := filepath.Abs(agentSkillsDir)
	if err != nil {
		abs = agentSkillsDir
	}
	return AgentCatalog{Entries: entries, OwnedRoot: abs}, nil
}

// EffectiveSet merges the shared city catalog and an agent's local
// catalog into the final desired symlink set. Agent-local entries win
// on name collision with shared entries. Returns a stable, sorted
// slice; never returns nil for a non-zero input.
func EffectiveSet(city CityCatalog, agent AgentCatalog) []SkillEntry {
	byName := make(map[string]SkillEntry, len(city.Entries)+len(agent.Entries))
	for _, e := range city.Entries {
		byName[e.Name] = e
	}
	for _, e := range agent.Entries {
		byName[e.Name] = e // agent-local wins
	}
	out := make([]SkillEntry, 0, len(byName))
	for _, e := range byName {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Request specifies one materialization pass into a single
// vendor sink.
type Request struct {
	// SinkDir is the absolute path of the sink directory, typically
	// `<workdir>/<vendor-sink-relative>`. The materializer creates this
	// directory if it does not exist.
	SinkDir string
	// Desired is the post-precedence list of entries to materialize.
	Desired []SkillEntry
	// OwnedRoots is the union of every gc-managed source root the
	// materializer is allowed to prune. Typically the CityCatalog's
	// OwnedRoots concatenated with the AgentCatalog's OwnedRoot.
	OwnedRoots []string
	// LegacyNames lists names whose v0.15.0 stub-shape directories
	// should be migrated (removed) before this pass creates new
	// symlinks. Pass nil to skip legacy migration. Use LegacyStubNames()
	// for the canonical list.
	LegacyNames []string
	// LegacyOwnedRoots lists RETIRED gc-managed source roots whose
	// stranded symlinks the cleanup walk should still recognize as
	// gc-owned: targets under them are gc's own leftover property, never
	// user content. The motivating case is the .gc/system/packs
	// projection retired by #3344 with a config-only migration —
	// pre-manifest sink links pointing into it classify as "user-owned"
	// under OwnedRoots+manifest alone and are skipped forever
	// (hq-38je). Links under these roots are re-pointed when their name
	// is desired and deleted only once dangling when undesired; a
	// still-resolving legacy link for an undesired name is left alone.
	// Use LegacyOwnedRootsFor for the canonical list. Pass nil to keep
	// the historical behavior.
	LegacyOwnedRoots []string
	// DryRun computes the pass without touching the filesystem: no sink
	// directory, symlink, removal, or ownership manifest. The Result
	// reports what a real pass would do.
	DryRun bool
}

// SkippedConflict records a name in the desired set that could not be
// materialized because the destination is occupied by user-owned
// content (a regular file or directory the materializer must not
// touch).
type SkippedConflict struct {
	// Name is the desired skill name.
	Name string
	// Path is the absolute sink path that conflicts.
	Path string
	// Reason is a short human-readable explanation suitable for log output.
	Reason string
}

// Result records the outcome of a single MaterializeAgent
// invocation. Lists are sorted for deterministic test/log output.
type Result struct {
	// Materialized is the list of names whose symlinks now point at the
	// desired source (created or already correct); after a DryRun, would.
	Materialized []string
	// Skipped lists desired names that were not materialized because
	// user content occupies the target path.
	Skipped []SkippedConflict
	// LegacyMigrated lists legacy-stub names whose v0.15.0 regular
	// directories were removed during this pass. Empty after the first
	// post-upgrade pass converges.
	LegacyMigrated []string
	// Warnings lists non-fatal issues encountered during cleanup
	// (typically I/O errors on individual entries). The pass continued
	// past each warning.
	Warnings []string
	// Created, Relinked, and Removed list the names whose symlink the
	// pass created, re-pointed at a new target, or deleted (in a DryRun:
	// would have).
	Created  []string
	Relinked []string
	Removed  []string
}

// ownershipManifestFile is the name of the small bookkeeping file the
// materializer keeps inside each sink directory (gastownhall/gascity#4130).
const ownershipManifestFile = ".gc-skill-ownership.json"

// ownershipManifest durably records, per sink entry name, the last
// canonicalized absolute target this materializer wrote a symlink to.
// It exists solely so a symlink can still be recognized as gc's own once
// its target's root falls out of the CURRENT pass's OwnedRoots — e.g. a
// pinned pack sha bump moves an imported catalog's root to a new
// content-addressed cache checkout with an unrelated path (cache keys
// are sha256(source+commit), so there is no stable parent directory to
// widen ownership to instead). Without this, the cleanup walk's
// targetUnderOwnedRoot check treats the old-sha symlink as
// user-placed and leaves it alone, and the create step then finds the
// occupied path and reports "user-owned symlink at sink path" forever
// (gastownhall/gascity#4130).
//
// A missing or corrupt manifest is treated as empty: ownership
// recognition falls back to today's targetUnderOwnedRoot-only behavior,
// so there is no migration step and no new failure mode for existing
// sinks — self-healing only starts working going forward from the first
// pass that writes a manifest entry for a given name.
type ownershipManifest struct {
	Targets map[string]string `json:"targets"`
}

// loadOwnershipManifest is best-effort: any read or parse failure (file
// absent, corrupt JSON, permission error) yields an empty manifest so
// the cleanup walk falls back to today's targetUnderOwnedRoot-only
// ownership check rather than failing the pass.
func loadOwnershipManifest(absSink string) ownershipManifest {
	data, err := os.ReadFile(filepath.Join(absSink, ownershipManifestFile))
	if err != nil {
		return ownershipManifest{Targets: map[string]string{}}
	}
	var m ownershipManifest
	if err := json.Unmarshal(data, &m); err != nil || m.Targets == nil {
		return ownershipManifest{Targets: map[string]string{}}
	}
	return m
}

// saveOwnershipManifest writes the manifest atomically (temp file +
// rename, matching this package's other on-disk writes). Callers treat a
// save failure as a warning, not a pass-level error: it only affects
// self-healing on a future pass, not the correctness of this one.
func saveOwnershipManifest(absSink string, m ownershipManifest) error {
	data, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("encoding ownership manifest: %w", err)
	}
	return fsys.WriteFileAtomic(fsys.OSFS{}, filepath.Join(absSink, ownershipManifestFile), data, 0o644)
}

// manifestRecordsTarget reports whether the manifest's last-known target
// for name matches canonTarget exactly — i.e. this materializer itself
// wrote this symlink in a previous pass, even if canonTarget's root is no
// longer in the current pass's OwnedRoots.
func manifestRecordsTarget(m ownershipManifest, name, canonTarget string) bool {
	recorded, ok := m.Targets[name]
	return ok && recorded == canonTarget
}

// Run runs one materialization pass for an agent's sink.
//
// Pass order:
//
//  1. Ensure SinkDir exists (mkdir -p; a DryRun only notes that it is
//     missing).
//  2. Legacy-stub migration: for each name in req.LegacyNames, if a
//     regular directory at <SinkDir>/<name> matches the v0.15.0 stub
//     shape exactly, remove it.
//  3. Cleanup walk: for each existing entry under SinkDir, apply the
//     safety matrix (delete dangling/orphaned symlinks owned by us,
//     atomic-replace symlinks whose target drifted, leave regular
//     files/dirs and external-target symlinks alone).
//  4. For each desired entry not yet present and not blocked by user
//     content: atomic-create the symlink via tmp-then-rename.
//
// MaterializeAgent is idempotent: a second invocation with the same
// request observes a converged sink and creates nothing new. Errors
// returned are sink-level fatal errors; per-entry errors are recorded
// in Result.Warnings and do not abort the pass.
func Run(req Request) (Result, error) {
	if req.SinkDir == "" {
		return Result{}, errors.New("materialize: SinkDir is required")
	}
	absSink, err := filepath.Abs(req.SinkDir)
	if err != nil {
		return Result{}, fmt.Errorf("resolving sink dir %q: %w", req.SinkDir, err)
	}
	if !req.DryRun {
		if err := os.MkdirAll(absSink, 0o755); err != nil {
			return Result{}, fmt.Errorf("creating sink dir %q: %w", absSink, err)
		}
	}
	// pendingRemoval holds legacy stub directories a DryRun would have
	// removed, so the create step plans them as free paths.
	pendingRemoval := make(map[string]bool)

	desiredByName := make(map[string]SkillEntry, len(req.Desired))
	for _, e := range req.Desired {
		desiredByName[e.Name] = e
	}

	var result Result

	owned := make([]string, 0, len(req.OwnedRoots))
	for _, root := range req.OwnedRoots {
		if root == "" {
			continue
		}
		canon, err := canonicalizePath(root)
		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("canonicalize owned root %q: %v", root, err))
			continue
		}
		owned = append(owned, canon)
	}

	manifest := loadOwnershipManifest(absSink)
	manifestDirty := false

	legacyOwned := make([]string, 0, len(req.LegacyOwnedRoots))
	for _, root := range req.LegacyOwnedRoots {
		if root == "" {
			continue
		}
		canon, err := canonicalizePath(root)
		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("canonicalize legacy owned root %q: %v", root, err))
			continue
		}
		legacyOwned = append(legacyOwned, canon)
	}

	// Step 2: legacy stub migration.
	for _, name := range req.LegacyNames {
		path := filepath.Join(absSink, name)
		if removed, warn := tryRemoveLegacyStub(path, name, req.DryRun); removed {
			result.LegacyMigrated = append(result.LegacyMigrated, name)
			pendingRemoval[name] = req.DryRun
		} else if warn != "" {
			result.Warnings = append(result.Warnings, warn)
		}
	}

	// Step 3: cleanup walk.
	dirEntries, err := os.ReadDir(absSink)
	if err != nil && (!req.DryRun || !os.IsNotExist(err)) {
		return result, fmt.Errorf("reading sink dir %q: %w", absSink, err)
	}
	for _, de := range dirEntries {
		name := de.Name()
		path := filepath.Join(absSink, name)
		info, lerr := os.Lstat(path)
		if lerr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("lstat %q: %v", path, lerr))
			continue
		}
		if info.Mode()&os.ModeSymlink == 0 {
			// Regular file or directory — not ours, leave alone.
			continue
		}
		target, rerr := os.Readlink(path)
		if rerr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("readlink %q: %v", path, rerr))
			continue
		}
		// MaterializeAgent always writes absolute targets, so a
		// relative-target symlink is by definition not ours. Skip
		// canonicalisation entirely; otherwise filepath.Abs would
		// resolve the relative path against the process working
		// directory (a misleading base) and may misclassify a
		// user-placed link as gc-owned.
		if !filepath.IsAbs(target) {
			continue
		}
		canonTarget, terr := canonicalizePath(target)
		if terr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("canonicalize target %q: %v", target, terr))
			continue
		}
		legacyTarget := false
		if !targetUnderOwnedRoot(canonTarget, owned) && !manifestRecordsTarget(manifest, name, canonTarget) {
			// Not under any currently-owned root, and not a target this
			// materializer's own manifest remembers writing for this name
			// in a previous pass. Retired gc-managed roots
			// (LegacyOwnedRoots) still mark the link as gc's own stranded
			// property — e.g. a pre-#3344 .gc/system/packs projection
			// target orphaned by the config-only retirement migration.
			if !targetUnderOwnedRoot(canonTarget, legacyOwned) {
				// External target — symlink the user placed themselves.
				continue
			}
			legacyTarget = true
		}
		desired, want := desiredByName[name]
		if !want {
			if legacyTarget {
				// Stranded legacy-root links are removed only once they
				// dangle; a still-resolving link for an undesired name may
				// be serving content the user relies on.
				if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
					continue
				}
			}
			// Owned but not desired — delete (covers dangling and orphaned).
			if req.DryRun {
				result.Removed = append(result.Removed, name)
				continue
			}
			if rmErr := os.Remove(path); rmErr != nil {
				result.Warnings = append(result.Warnings, fmt.Sprintf("removing orphan symlink %q: %v", path, rmErr))
				continue
			}
			result.Removed = append(result.Removed, name)
			if _, had := manifest.Targets[name]; had {
				delete(manifest.Targets, name)
				manifestDirty = true
			}
			continue
		}
		desiredAbs, terr := filepath.Abs(desired.Source)
		if terr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("resolving desired target %q: %v", desired.Source, terr))
			continue
		}
		canonDesired, derr := canonicalizePath(desiredAbs)
		if derr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("canonicalize desired target %q: %v", desiredAbs, derr))
			continue
		}
		if canonTarget == canonDesired {
			// Already correct — record and move on. The create loop
			// will see this name has been satisfied via desiredByName
			// removal below.
			if manifest.Targets[name] != canonTarget {
				manifest.Targets[name] = canonTarget
				manifestDirty = true
			}
			result.Materialized = append(result.Materialized, name)
			delete(desiredByName, name)
			continue
		}
		// Drifted target — atomic replace. Use the lexical desiredAbs
		// (not canonicalized) so the on-disk symlink target remains the
		// caller-intended path; canonicalization is comparison-only.
		if !req.DryRun {
			if rerr := atomicSymlink(desiredAbs, path); rerr != nil {
				result.Warnings = append(result.Warnings, fmt.Sprintf("replacing symlink %q: %v", path, rerr))
				continue
			}
			manifest.Targets[name] = canonDesired
			manifestDirty = true
		}
		result.Relinked = append(result.Relinked, name)
		result.Materialized = append(result.Materialized, name)
		delete(desiredByName, name)
	}

	// Step 4: create remaining desired entries. Iterate in sorted order
	// so partial-failure recovery is deterministic across runs.
	remaining := make([]string, 0, len(desiredByName))
	for name := range desiredByName {
		remaining = append(remaining, name)
	}
	sort.Strings(remaining)
	for _, name := range remaining {
		desired := desiredByName[name]
		path := filepath.Join(absSink, name)
		desiredAbs, terr := filepath.Abs(desired.Source)
		if terr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("resolving desired target %q: %v", desired.Source, terr))
			continue
		}
		info, lerr := os.Lstat(path)
		if lerr == nil && pendingRemoval[name] {
			// A DryRun's legacy-stub migration frees this path.
			lerr = os.ErrNotExist
		}
		if lerr == nil {
			// Something exists. If it's a symlink we already handled it
			// in step 3 (otherwise the desiredByName entry would have
			// been deleted). It's user content — skip and report.
			if info.Mode()&os.ModeSymlink != 0 {
				// Symlink still exists despite the cleanup pass — likely
				// an external-target symlink the user owns.
				result.Skipped = append(result.Skipped, SkippedConflict{
					Name:   name,
					Path:   path,
					Reason: "user-owned symlink at sink path",
				})
				continue
			}
			result.Skipped = append(result.Skipped, SkippedConflict{
				Name:   name,
				Path:   path,
				Reason: "user content at sink path (regular file or directory)",
			})
			continue
		}
		if !errors.Is(lerr, os.ErrNotExist) {
			result.Warnings = append(result.Warnings, fmt.Sprintf("lstat %q: %v", path, lerr))
			continue
		}
		if !req.DryRun {
			if cerr := atomicSymlink(desiredAbs, path); cerr != nil {
				return result, fmt.Errorf("creating symlink %q -> %q: %w", path, desiredAbs, cerr)
			}
			if canonDesired, cerr := canonicalizePath(desiredAbs); cerr == nil {
				manifest.Targets[name] = canonDesired
				manifestDirty = true
			}
		}
		result.Created = append(result.Created, name)
		result.Materialized = append(result.Materialized, name)
	}

	if manifestDirty && !req.DryRun {
		if serr := saveOwnershipManifest(absSink, manifest); serr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("saving ownership manifest: %v", serr))
		}
	}

	sort.Strings(result.Materialized)
	sort.Slice(result.Skipped, func(i, j int) bool { return result.Skipped[i].Name < result.Skipped[j].Name })
	sort.Strings(result.LegacyMigrated)
	sort.Strings(result.Warnings)
	sort.Strings(result.Created)
	sort.Strings(result.Relinked)
	sort.Strings(result.Removed)
	return result, nil
}

// TargetUnderManagedRoot reports whether target falls under one of the
// given gc-managed roots, canonicalizing both sides the same way the
// cleanup walk does so /var ↔ /private/var aliases compare equal. It
// exists so the doctor dangling-sink check classifies link ownership
// with exactly the materializer's logic instead of drifting into a
// second convention. Canonicalization failures classify as false (not
// owned) — the safe direction for a deletion decision.
func TargetUnderManagedRoot(target string, roots []string) bool {
	canonTarget, err := canonicalizePath(target)
	if err != nil {
		return false
	}
	canonRoots := make([]string, 0, len(roots))
	for _, root := range roots {
		if root == "" {
			continue
		}
		canon, err := canonicalizePath(root)
		if err != nil {
			continue
		}
		canonRoots = append(canonRoots, canon)
	}
	return targetUnderOwnedRoot(canonTarget, canonRoots)
}

// LegacyOwnedRootsFor returns the canonical retired gc-managed source
// roots for Request.LegacyOwnedRoots:
//
//   - <cityPath>/.gc/system/packs — the per-city projection retired by
//     #3344, whose config-only migration stranded every pre-manifest
//     sink symlink that pointed into it (hq-38je).
//   - <GC_HOME>/cache/repos — the global content-addressed pack
//     checkout cache; a pruned checkout strands pre-manifest links
//     that #4130's manifest only covers going forward.
//
// The cache root is omitted when GC_HOME is unresolvable (hermetic
// test binaries) rather than erroring the whole materialization pass.
func LegacyOwnedRootsFor(cityPath string) []string {
	roots := []string{filepath.Join(cityPath, citylayout.SystemPacksRoot)}
	if cacheRoot, err := config.GlobalRepoCacheRoot(); err == nil {
		roots = append(roots, cacheRoot)
	}
	return roots
}

// LegacyStubNames returns the canonical list of v0.15.0 stub names that
// the materializer migrates on the first post-upgrade pass. These are
// the gc-<topic> stubs the old materializeSkillStubs wrote into every
// .claude/skills sink and which the v0.15.1 core bootstrap pack now
// supplies as real skills.
func LegacyStubNames() []string {
	out := make([]string, 0, len(legacyStubBodies))
	for name := range legacyStubBodies {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// skillFrontmatter holds the SKILL.md frontmatter fields gc reads.
type skillFrontmatter struct {
	Name        string
	Description string
}

// readSkillFrontmatter reads the SKILL.md frontmatter and returns its
// declared `name:` and its `description:`. Both are "" when:
//   - the file is unreadable (logged, see warnSkillFrontmatter)
//   - the file has no opening `---` delimiter on its first line
//
// The name is the invocation key a frontmatter-keyed provider registers
// the skill under, so it comes from a real YAML parse of the closed
// frontmatter block (see declaredSkillName).
//
// The description is display text read by a minimal line scanner over
// the first 64 lines: it stops at the closing `---` delimiter, keeps the
// first `description:` seen (also when indented), trims it and strips
// one matching pair of surrounding quotes. A block-scalar indicator
// (`description: >`) or an inline `# comment` is returned as written,
// and an unclosed frontmatter still yields its description.
func readSkillFrontmatter(path string) skillFrontmatter {
	var fm skillFrontmatter
	data, err := os.ReadFile(path)
	if err != nil {
		warnSkillFrontmatter(path, err.Error(), "reading skill frontmatter; name and description unavailable", "err", err)
		return fm
	}
	// Strip optional UTF-8 BOM before the frontmatter check. Editors
	// on Windows and some export pipelines prepend EF BB BF; without
	// this the prefix check would silently fail and every exported
	// SKILL.md would surface with blank frontmatter.
	text := strings.TrimPrefix(string(data), "\ufeff")
	// Require frontmatter to begin on the first line.
	if !strings.HasPrefix(text, "---\n") && !strings.HasPrefix(text, "---\r\n") {
		return fm
	}
	fm.Name = declaredSkillName(path, text)
	lines := strings.Split(text, "\n")
	const maxScan = 64
	end := len(lines)
	if end > maxScan {
		end = maxScan
	}
	for i := 1; i < end; i++ {
		line := strings.TrimRight(lines[i], "\r")
		if line == "---" {
			break
		}
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, "description:") {
			fm.Description = frontmatterValue(strings.TrimPrefix(trimmed, "description:"))
			break
		}
	}
	return fm
}

// declaredSkillName returns the top-level `name:` string of the YAML
// frontmatter block that opens text (a `---` line, then content up to
// the next `---` line). It returns "" — never a guessed name — when the
// block is unclosed, is not valid YAML even with unquoted colons read as
// text (see parseFrontmatterBlock), or is not a mapping, each logged with
// path (see warnSkillFrontmatter), and when its first top-level `name`
// key holds anything other than a nonempty string (absent, null, number,
// list, mapping, alias). Quoting, escapes and comments follow YAML, so
// `name: "task-helper" # note` declares task-helper; a `name:` nested
// under another key or written in the body is not the skill's name.
func declaredSkillName(path, text string) string {
	lines := strings.SplitAfter(text, "\n")
	var block strings.Builder
	closed := false
	for _, line := range lines[1:] {
		if strings.TrimRight(line, "\r\n") == "---" {
			closed = true
			break
		}
		block.WriteString(line)
	}
	if !closed {
		warnSkillFrontmatter(path, text, "skill frontmatter has no closing --- delimiter; declared name unavailable")
		return ""
	}
	doc, err := parseFrontmatterBlock(block.String())
	if err != nil {
		warnSkillFrontmatter(path, text, "parsing skill frontmatter; declared name unavailable", "err", err)
		return ""
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return ""
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		warnSkillFrontmatter(path, text, "skill frontmatter is not a YAML mapping; declared name unavailable")
		return ""
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, value := root.Content[i], root.Content[i+1]
		if key.Kind != yaml.ScalarNode || key.Value != "name" {
			continue
		}
		if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" || strings.TrimSpace(value.Value) == "" {
			return ""
		}
		return value.Value
	}
	return ""
}

// parseFrontmatterBlock parses a SKILL.md frontmatter block as YAML. A
// block strict YAML rejects is parsed once more as rewritten by
// blockScalarColonValues, the second parse opencode makes before it drops
// a skill: other coding agents accept an unquoted colon in a frontmatter
// value (`description: Use when: …`), and opencode registers such a skill
// under its declared name. When that parse fails too, the error returned
// is the strict parse's, which describes the block as written.
func parseFrontmatterBlock(block string) (*yaml.Node, error) {
	var doc yaml.Node
	err := yaml.Unmarshal([]byte(block), &doc)
	if err == nil {
		return &doc, nil
	}
	var colonTolerant yaml.Node
	if yaml.Unmarshal([]byte(blockScalarColonValues(block)), &colonTolerant) != nil {
		return nil, err
	}
	return &colonTolerant, nil
}

// frontmatterKeyValueLine matches a top-level `key: value` frontmatter
// line the way opencode's sanitize does: an identifier key (letters,
// digits and underscores, so no hyphen), the colon with optional
// whitespace around it, and the rest of the line as the value.
var frontmatterKeyValueLine = regexp.MustCompile(`^([a-zA-Z_][a-zA-Z0-9_]*)\s*:\s*(.*)$`)

// blockScalarColonValues rewrites a frontmatter block the way opencode's
// sanitize does before its second parse: each top-level `key: value` line
// whose trimmed value contains a colon and does not open with a quote
// becomes `key: |-` followed by the value indented two spaces, so YAML
// reads the value as literal text. Every other line (blank, comment,
// indented, a hyphenated key, a quoted or colon-free value) is kept as
// written, and the lines are rejoined with "\n".
func blockScalarColonValues(block string) string {
	lines := strings.Split(block, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		m := frontmatterKeyValueLine.FindStringSubmatch(line)
		if m == nil {
			out = append(out, line)
			continue
		}
		value := strings.TrimSpace(m[2])
		if !strings.Contains(value, ":") || strings.HasPrefix(value, `"`) || strings.HasPrefix(value, "'") {
			out = append(out, line)
			continue
		}
		out = append(out, m[1]+": |-", "  "+value)
	}
	return strings.Join(out, "\n")
}

// reportedSkillFrontmatterProblems holds the SKILL.md frontmatter problems
// this process has logged. Catalogs are read again on every controller
// pass and for every agent, so a problem is logged once per file content,
// and an edit that leaves a problem is logged again. Only problem files
// add entries, one per content they were read with.
var reportedSkillFrontmatterProblems sync.Map

// skillFrontmatterProblem keys reportedSkillFrontmatterProblems: the
// SKILL.md path, the logged message, and a digest of what the problem was
// found in (the file content, or the read error's text).
type skillFrontmatterProblem struct {
	path, msg string
	found     [sha256.Size]byte
}

// warnSkillFrontmatter logs msg at Warn level with the SKILL.md path and
// args, unless this process already logged msg for path and the same
// found text.
func warnSkillFrontmatter(path, found, msg string, args ...any) {
	key := skillFrontmatterProblem{path: path, msg: msg, found: sha256.Sum256([]byte(found))}
	if _, alreadyWarned := reportedSkillFrontmatterProblems.LoadOrStore(key, struct{}{}); alreadyWarned {
		return
	}
	slog.Warn(msg, append([]any{"path", path}, args...)...)
}

// frontmatterValue trims a single-line frontmatter value and strips a
// matching pair of surrounding quotes; no escape handling is needed for
// the typical single-line value.
func frontmatterValue(raw string) string {
	value := strings.TrimSpace(raw)
	if len(value) >= 2 {
		first, last := value[0], value[len(value)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
			value = value[1 : len(value)-1]
		}
	}
	return value
}

// readSkillDir enumerates skill subdirectories of root. A subdirectory
// counts as a skill iff it contains a SKILL.md file (case-sensitive,
// matching the vendor convention). Returns nil if root does not exist.
func readSkillDir(root, origin string) ([]SkillEntry, error) {
	info, err := os.Stat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = root
	}
	var out []SkillEntry
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(abs, e.Name())
		skillMD := filepath.Join(dir, "SKILL.md")
		if _, statErr := os.Stat(skillMD); statErr != nil {
			continue
		}
		fm := readSkillFrontmatter(skillMD)
		out = append(out, SkillEntry{
			Name:            e.Name(),
			Source:          dir,
			Origin:          origin,
			Description:     fm.Description,
			FrontmatterName: fm.Name,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// namedSkillsDir pairs a bootstrap pack name with its resolved skills/
// directory on disk. Used internally by LoadCityCatalog.
type namedSkillsDir struct {
	Name string
	Dir  string
}

// bootstrapSkillDirs resolves each bootstrap implicit-import pack to its
// `<resolved-cache-root>/skills/` directory if that directory exists.
// Bootstrap packs missing from implicit-import.toml are silently
// skipped — the bootstrap entry is the source of truth for "is this
// pack installed".
func bootstrapSkillDirs() ([]namedSkillsDir, error) {
	imports, _, err := config.ReadImplicitImports()
	if err != nil {
		return nil, fmt.Errorf("reading implicit imports: %w", err)
	}
	if len(imports) == 0 {
		return nil, nil
	}
	bootstrapNames := make(map[string]struct{}, len(bootstrap.PackNames()))
	for _, name := range bootstrap.PackNames() {
		bootstrapNames[name] = struct{}{}
	}
	gcHome := config.ImplicitGCHome()
	if gcHome == "" {
		return nil, nil
	}
	out := make([]namedSkillsDir, 0, len(imports))
	cacheRoot := filepath.Join(gcHome, "cache", "repos")
	if err := config.WithRepoCacheReadLock(cacheRoot, func() error {
		for name, imp := range imports {
			if _, ok := bootstrapNames[name]; !ok {
				continue
			}
			if imp.Commit == "" {
				continue
			}
			skillsDir := filepath.Join(config.GlobalRepoCachePath(gcHome, imp.Source, imp.Commit), "skills")
			if info, err := os.Stat(skillsDir); err != nil || !info.IsDir() {
				continue
			}
			out = append(out, namedSkillsDir{Name: name, Dir: skillsDir})
		}
		return nil
	}); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// targetUnderOwnedRoot reports whether the given canonical symlink
// target falls under one of the canonical gc-managed source root
// prefixes. Both the target and the roots must already be passed
// through canonicalizePath so /var ↔ /private/var aliases compare
// equal; otherwise a self-written symlink can be mis-classified as
// external (the failure mode the macOS path-alias regression catches).
func targetUnderOwnedRoot(target string, ownedRoots []string) bool {
	if !filepath.IsAbs(target) {
		// Materializer always writes absolute targets, so a relative
		// link is by definition not ours.
		return false
	}
	for _, root := range ownedRoots {
		if target == root {
			return true
		}
		if strings.HasPrefix(target, root+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

// canonicalizePath returns path with all symlinks resolved, walking up to
// the deepest existing ancestor when path itself does not exist (e.g., a
// dangling symlink target or a not-yet-created sink entry) and re-appending
// the missing tail. Delegates to pathutil.NormalizePathForCompare, which
// also collapses platform path aliases (macOS /tmp → /private/tmp; certain
// Linux distros where /var symlinks elsewhere) so comparisons against
// materializer-written targets don't break on an unresolved prefix.
//
// Always returns a nil error; the signature is kept for call-site
// compatibility (all callers already treat resolution failure as
// non-fatal).
func canonicalizePath(path string) (string, error) { //nolint:unparam // error slot preserves the call-site contract for all 7 callers
	return pathutil.NormalizePathForCompare(path), nil
}

// atomicSymlink creates or replaces a symlink at path pointing to
// target via tmp-then-rename. POSIX rename(2) is atomic, so observers
// never see a missing or partially-written symlink during replacement.
func atomicSymlink(target, path string) error {
	dir := filepath.Dir(path)
	tmp, err := tempSymlinkPath(dir, filepath.Base(path))
	if err != nil {
		return fmt.Errorf("allocating temp symlink path: %w", err)
	}
	if err := os.Symlink(target, tmp); err != nil {
		return fmt.Errorf("creating temp symlink %q: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("renaming temp symlink into place: %w", err)
	}
	return nil
}

// tempSymlinkPath produces a unique temporary path next to the target
// path. We cannot use os.CreateTemp because Symlink will refuse to
// create over an existing file.
func tempSymlinkPath(dir, base string) (string, error) {
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	return filepath.Join(dir, "."+base+".tmp."+hex.EncodeToString(nonce[:])), nil
}

// tryRemoveLegacyStub removes a v0.15.0 stub directory at path if its
// contents match the recorded stub shape exactly. Returns (true, "")
// when the directory was removed, (false, "") when the directory does
// not match (left alone — typical case once converged), and
// (false, warning) when an unexpected I/O error blocks the decision.
func tryRemoveLegacyStub(path, name string, dryRun bool) (bool, string) {
	body, ok := legacyStubBodies[name]
	if !ok {
		return false, ""
	}
	info, err := os.Lstat(path)
	if err != nil {
		// Missing is the converged state; not a warning.
		return false, ""
	}
	if info.Mode()&os.ModeSymlink != 0 {
		// Already a symlink — converged.
		return false, ""
	}
	if !info.IsDir() {
		// User has placed a regular file at this name. Leave alone.
		return false, ""
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return false, fmt.Sprintf("reading legacy stub dir %q: %v", path, err)
	}
	if len(entries) != 1 || entries[0].Name() != "SKILL.md" || entries[0].IsDir() {
		// User content — leave alone.
		return false, ""
	}
	got, err := os.ReadFile(filepath.Join(path, "SKILL.md"))
	if err != nil {
		return false, fmt.Sprintf("reading legacy stub file %q: %v", path, err)
	}
	if string(got) != body {
		// User-edited stub — preserve.
		return false, ""
	}
	if dryRun {
		return true, ""
	}
	if err := os.RemoveAll(path); err != nil {
		return false, fmt.Sprintf("removing legacy stub dir %q: %v", path, err)
	}
	return true, ""
}

// legacyStubBodies maps each v0.15.0 stub name to the exact SKILL.md
// content the old cmd/gc/skill_stubs.go materializer wrote. The
// migration step matches by full byte equality so user-edited stubs
// (which would not match the canonical text) are preserved.
//
// The map mirrors cmd/gc/cmd_skills.go's skillTopics table verbatim;
// it is duplicated here so the materializer remains independent of
// cmd/gc after Phase 2B deletes that file.
var legacyStubBodies = map[string]string{
	"gc-work":      "---\nname: gc-work\ndescription: Finding, creating, claiming, and closing work items (beads)\n---\n!`gc skills work`\n",
	"gc-dispatch":  "---\nname: gc-dispatch\ndescription: Routing work to agents with gc sling and formulas\n---\n!`gc skills dispatch`\n",
	"gc-agents":    "---\nname: gc-agents\ndescription: Managing agents — list, peek, nudge, suspend, drain\n---\n!`gc skills agents`\n",
	"gc-rigs":      "---\nname: gc-rigs\ndescription: Managing rigs — add, list, status, suspend, resume\n---\n!`gc skills rigs`\n",
	"gc-mail":      "---\nname: gc-mail\ndescription: Sending and reading messages between agents\n---\n!`gc skills mail`\n",
	"gc-city":      "---\nname: gc-city\ndescription: City lifecycle — status, start, stop, init\n---\n!`gc skills city`\n",
	"gc-dashboard": "---\nname: gc-dashboard\ndescription: API server and web dashboard — config, start, monitor\n---\n!`gc skills dashboard`\n",
}

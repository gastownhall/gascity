// Package hooks installs provider-specific agent hook files into working
// directories. Each provider (Claude, Codex, Gemini, Antigravity, OpenCode, Copilot, etc.)
// has its own file format and install location. Hook files are embedded at build time
// and written idempotently — existing files are never overwritten.
package hooks

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/gastownhall/gascity/internal/bootstrap/packs/core"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/overlay"
	"github.com/gastownhall/gascity/internal/shellquote"
)

//go:embed config/*
var configFS embed.FS

// supported lists provider names that have hook support wired into
// Gas Town's installer.
var supported = []string{"claude", "codex", "gemini", "antigravity", "kiro", "opencode", "mimocode", "groq", "cerebras", "copilot", "cursor", "pi", "omp", "kimi"}

const (
	managedPiHookVersion       = 10
	managedOpenCodeHookVersion = 9
	managedMimoCodeHookVersion = 5
	managedOmpHookVersion      = 3
)

// hookSource is a managed hook file in the normalized form its upgrade markers
// are matched against. An upgrade predicate builds one per file and checks
// every marker against it, so a check normalizes the file once, however many
// markers it tests; overlay staging runs the predicates on every reconcile tick.
type hookSource struct {
	normalized string
}

func newHookSource(content string) hookSource {
	return hookSource{normalized: normalizeHookSource(content)}
}

// hookContains reports whether a managed hook file contains a marker, with the
// marker normalized the same way as the file.
//
// The markers decide whether an installed hook file is current or gets
// replaced, so layout must not change the verdict: a re-wrapped call or a
// reflowed header comment leaves a current file current (#5555).
// Normalization drops whitespace outside string literals, a trailing comma
// before a closing bracket, and comment delimiters along with every * inside a
// block comment, keeping the rest of the comment text so the identity marker
// still matches. Whitespace inside string literals is kept, so distinct
// literals never collapse into each other. Other rewrites a formatter can make,
// such as dropping semicolons or switching quote style, are not normalized.
func hookContains(src hookSource, marker string) bool {
	return strings.Contains(src.normalized, normalizeHookSource(marker))
}

func normalizeHookSource(s string) string {
	var b strings.Builder
	b.Grow(len(s))

	runes := []rune(s)
	var quote rune
	escaped := false
	pendingComma := false
	inLineComment := false
	inBlockComment := false

	for i := 0; i < len(runes); i++ {
		r := runes[i]

		// Comment text is kept (the managed-file identity marker lives in a
		// comment) but its punctuation is inert: an apostrophe in prose such as
		// "OpenCode's plugin API" must not open a string literal, and the "//"
		// or "/*" delimiters are formatting a reflow can move.
		if inLineComment {
			if r == '\n' {
				inLineComment = false
			} else if !unicode.IsSpace(r) {
				b.WriteRune(r)
			}
			continue
		}
		if inBlockComment {
			if r == '*' && i+1 < len(runes) && runes[i+1] == '/' {
				inBlockComment = false
				i++
			} else if !unicode.IsSpace(r) && r != '*' {
				b.WriteRune(r)
			}
			continue
		}
		if quote != 0 {
			b.WriteRune(r)
			switch {
			case escaped:
				escaped = false
			case r == '\\':
				escaped = true
			case r == quote:
				quote = 0
			}
			continue
		}
		if unicode.IsSpace(r) {
			continue
		}
		if r == '/' && i+1 < len(runes) && runes[i+1] == '/' {
			inLineComment = true
			i++
			continue
		}
		if r == '/' && i+1 < len(runes) && runes[i+1] == '*' {
			inBlockComment = true
			i++
			continue
		}
		if r == ',' {
			// Hold it: a formatter's trailing comma before a closing bracket
			// is not part of the source's meaning.
			pendingComma = true
			continue
		}
		if pendingComma {
			pendingComma = false
			if r != ')' && r != ']' && r != '}' {
				b.WriteRune(',')
			}
		}
		if r == '"' || r == '\'' || r == '`' {
			quote = r
		}
		b.WriteRune(r)
	}
	if pendingComma {
		b.WriteRune(',')
	}
	return b.String()
}

var (
	piHookVersionPattern       = regexp.MustCompile(`\bGC_PI_HOOK_VERSION\s*=\s*([0-9]+)\b`)
	opencodeHookVersionPattern = regexp.MustCompile(`\bGC_OPENCODE_HOOK_VERSION\s*=\s*([0-9]+)\b`)
	mimocodeHookVersionPattern = regexp.MustCompile(`\bGC_MIMOCODE_HOOK_VERSION\s*=\s*([0-9]+)\b`)
	ompHookVersionPattern      = regexp.MustCompile(`\bGC_OMP_HOOK_VERSION\s*=\s*([0-9]+)\b`)
)

// unwiredHookProviders lists provider names whose own CLIs do expose a
// hook mechanism (per upstream documentation) but for which Gas Town
// has not yet wired hook installation. Tracked as gap 4 of the
// non-Claude provider parity audit (gastownhall/gascity#672):
//
//   - amp: Sourcegraph Amp CLI exposes a plugin system with
//     session.start and tool.call events
//     (https://ampcode.com/manual, Plugin events).
//   - auggie: Augment Auggie CLI exposes SessionStart, SessionEnd,
//     Stop, PreToolUse, PostToolUse hooks configured globally in
//     ~/.augment/settings.json (https://docs.augmentcode.com/cli/overview).
//
// Listing them here lets Validate emit an accurate "hooks not yet
// wired" error rather than the historical "no hook mechanism" claim,
// which is factually wrong against current provider docs.
//
// Nudge delivery is unaffected: the supervisor-hosted dispatcher and
// the legacy per-session poller (cmd/gc/cmd_nudge.go) both deliver
// queued nudges via the worker.Handle abstraction without requiring
// provider hooks, so amp and auggie sessions still drain queued
// nudges. The remaining work is event-driven coordination
// (session-start priming, pre-compaction handoff).
var unwiredHookProviders = []string{"amp", "auggie"}

// SupportedProviders returns the list of provider names with hook support.
func SupportedProviders() []string {
	out := make([]string, len(supported))
	copy(out, supported)
	return out
}

// FamilyResolver maps a raw provider name (which may be a custom wrapper
// alias like "my-fast-claude") to its built-in family name (e.g. "claude").
// A nil resolver (or one that returns "") is treated as identity: the raw
// name is used verbatim for the switch lookup. Provided so callers holding
// a city-providers map can route wrapped aliases to their ancestor's hook
// format without pulling the config package into hooks.
type FamilyResolver func(name string) string

// resolveFamily applies fn to name, falling back to name itself when fn
// is nil or returns "". The identity fallback preserves Install/Validate's
// existing contract for callers that pass raw built-in names directly.
func resolveFamily(fn FamilyResolver, name string) string {
	if fn == nil {
		return name
	}
	if family := fn(name); family != "" {
		return family
	}
	return name
}

// Validate checks that all provider names are supported for hook installation.
// Returns an error listing any unsupported names.
func Validate(providers []string) error {
	return ValidateWithResolver(providers, nil)
}

// ValidateWithResolver is Validate with a FamilyResolver so callers that
// hold city-provider inheritance context can validate wrapped custom
// aliases against the resolved built-in family (e.g. a custom
// "my-fast-claude" with base = "builtin:claude" validates as claude-
// family). Passing a nil resolver is equivalent to Validate.
func ValidateWithResolver(providers []string, resolve FamilyResolver) error {
	sup := make(map[string]bool, len(supported))
	for _, s := range supported {
		sup[s] = true
	}
	unwired := make(map[string]bool, len(unwiredHookProviders))
	for _, u := range unwiredHookProviders {
		unwired[u] = true
	}
	var bad []string
	for _, p := range providers {
		family := resolveFamily(resolve, p)
		if sup[family] {
			continue
		}
		if unwired[family] {
			bad = append(bad, fmt.Sprintf("%s (hooks not yet wired; see gastownhall/gascity#672 gap 4)", p))
		} else {
			bad = append(bad, fmt.Sprintf("%s (unknown)", p))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("unsupported install_agent_hooks: %s; supported: %s",
			strings.Join(bad, ", "), strings.Join(supported, ", "))
	}
	return nil
}

// Install writes hook files for the given providers. cityDir is the city root
// (used for city-wide files like Claude settings). workDir is the agent's
// working directory (used for per-project files like Gemini, OpenCode, Copilot).
// Idempotent — existing files are not overwritten.
func Install(fs fsys.FS, cityDir, workDir string, providers []string) error {
	return InstallWithResolver(fs, cityDir, workDir, providers, nil)
}

// InstallWithResolver is Install with a FamilyResolver so callers that
// hold city-provider inheritance context can route wrapped custom
// aliases to their resolved built-in hook handler (e.g. "my-fast-claude"
// with base = "builtin:claude" installs claude-style hooks). Passing a
// nil resolver is equivalent to Install.
func InstallWithResolver(fs fsys.FS, cityDir, workDir string, providers []string, resolve FamilyResolver) error {
	for _, p := range providers {
		family := resolveFamily(resolve, p)
		var err error
		if family == "claude" {
			err = installClaude(fs, cityDir)
		} else if overlayProvider, ok := workDirOverlayProvider(family); ok {
			err = installOverlayManaged(fs, cityDir, workDir, overlayProvider)
		} else {
			return fmt.Errorf("unsupported hook provider %q", p)
		}
		if err != nil {
			return fmt.Errorf("installing %s hooks: %w", p, err)
		}
	}
	return nil
}

// workDirOverlayProvider maps a hook family to the embedded per-provider
// overlay InstallWithResolver writes into the work dir for it. It reports
// false for a family that writes nothing there (claude's settings are
// city-level) and for an unsupported one.
func workDirOverlayProvider(family string) (string, bool) {
	switch family {
	case "codex", "gemini", "antigravity", "kiro", "opencode", "mimocode", "copilot", "cursor", "pi", "omp", "kimi":
		return family, true
	case "groq", "cerebras":
		return "opencode", true
	default:
		return "", false
	}
}

// InstalledWorkDirPaths returns the work-dir-relative, slash-separated paths
// InstallWithResolver writes for providers (".codex/hooks.json" for codex, for
// example). A caller that stages the same provider overlay into the same work
// dir uses it to leave exactly those paths to the installer, so every file
// keeps one writer. Unsupported providers contribute nothing.
func InstalledWorkDirPaths(providers []string, resolve FamilyResolver) map[string]bool {
	out := make(map[string]bool)
	for _, p := range providers {
		overlayProvider, ok := workDirOverlayProvider(resolveFamily(resolve, p))
		if !ok {
			continue
		}
		base := path.Join("overlay", "per-provider", overlayProvider)
		_ = iofs.WalkDir(core.PackFS, base, func(name string, d iofs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				// A missing overlay installs nothing; Install reports it.
				return nil
			}
			out[strings.TrimPrefix(name, base+"/")] = true
			return nil
		})
	}
	return out
}

func installOverlayManaged(fs fsys.FS, cityDir, workDir, provider string) error {
	if strings.TrimSpace(workDir) == "" {
		return nil
	}
	base := path.Join("overlay", "per-provider", provider)
	if _, err := iofs.Stat(core.PackFS, base); err != nil {
		return fmt.Errorf("provider overlay %q: %w", provider, err)
	}
	return iofs.WalkDir(core.PackFS, base, func(name string, d iofs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == base || d.IsDir() {
			return nil
		}
		rel := strings.TrimPrefix(name, base+"/")
		data, err := iofs.ReadFile(core.PackFS, name)
		if err != nil {
			return fmt.Errorf("reading %s: %w", name, err)
		}
		data = overlay.AdaptSettingsForPlatform(filepath.FromSlash(rel), data)
		dst := filepath.Join(workDir, filepath.FromSlash(rel))
		if provider == "antigravity" && rel == path.Join(".agents", "hooks.json") {
			return writeJSONOverlayManaged(fs, dst, data)
		}
		if provider == "gemini" && rel == path.Join(".gemini", "settings.json") {
			return writeJSONOverlayManaged(fs, dst, data)
		}
		if provider == "codex" && rel == path.Join(".codex", "hooks.json") {
			return writeCodexHooksManaged(fs, cityDir, dst, data)
		}
		if provider == "kiro" && rel == overlay.KiroAgentsMDPath {
			return writeKiroAgentsMDManaged(fs, dst, data)
		}
		if overlay.IsMergeablePath(filepath.FromSlash(rel)) {
			if normalized, normErr := overlay.CanonicalJSON(data); normErr == nil {
				data = normalized
			}
		}
		return writeEmbeddedManaged(fs, dst, data, overlayManagedNeedsUpgrade(provider, rel))
	})
}

// writeKiroAgentsMDManaged writes the Kiro fallback AGENTS.md when dst is
// absent, and otherwise keeps the existing file — it sits at the workspace
// root, where it is usually the repository's own instructions — unless it is
// exactly a body an earlier gc release wrote that says plain `gc hook` claims
// work (overlay.IsReleasedKiroAgentsMD). That body is replaced without a
// backup: it is reproducible byte for byte, and a .bak beside a repository's
// AGENTS.md would only be litter. Overlay staging applies the same rule
// (overlay.providerPreserveExisting), so the two writers agree.
func writeKiroAgentsMDManaged(fs fsys.FS, dst string, data []byte) error {
	if existing, err := fs.ReadFile(dst); err == nil {
		if !overlay.IsReleasedKiroAgentsMD(existing) {
			return nil
		}
	} else if _, statErr := fs.Stat(dst); statErr == nil {
		// File exists but isn't readable. Preserve it rather than clobbering it.
		return nil
	}
	return writeManagedData(fs, dst, data)
}

func writeJSONOverlayManaged(fs fsys.FS, dst string, data []byte) error {
	if existing, err := fs.ReadFile(dst); err == nil {
		merged, mergeErr := overlay.MergeSettingsJSON(existing, data)
		if mergeErr != nil {
			return fmt.Errorf("merging %s: %w", dst, mergeErr)
		}
		if bytes.Equal(merged, existing) {
			return nil
		}
		return writeManagedData(fs, dst, merged)
	} else if _, statErr := fs.Stat(dst); statErr == nil {
		return nil
	}
	if normalized, err := overlay.CanonicalJSON(data); err == nil {
		data = normalized
	}
	return writeManagedData(fs, dst, data)
}

// overlayManagedNeedsUpgrade returns the predicate that says whether an existing
// file at rel is a known-old managed shape Install may replace, or nil when
// Install never replaces an existing file there.
func overlayManagedNeedsUpgrade(provider, rel string) func([]byte) bool {
	if provider == "pi" && rel == path.Join(".pi", "extensions", "gc-hooks.js") {
		return piHookNeedsUpgrade
	}
	if provider == "opencode" && rel == path.Join(".opencode", "plugins", "gascity.js") {
		return opencodeHookNeedsUpgrade
	}
	if provider == "mimocode" && rel == path.Join(".mimocode", "plugin", "gascity.js") {
		return mimocodeHookNeedsUpgrade
	}
	if provider == "omp" && rel == path.Join(".omp", "hooks", "gc-hook.ts") {
		return ompHookNeedsUpgrade
	}
	if provider == "cursor" && rel == path.Join(".cursor", "hooks.json") {
		return func(existing []byte) bool {
			return releasedHookNeedsUpgrade(filepath.FromSlash(rel), existing, releasedCursorHookShapes)
		}
	}
	if provider == "copilot" && rel == path.Join(".github", "hooks", "gascity.json") {
		return func(existing []byte) bool {
			return releasedHookNeedsUpgrade(filepath.FromSlash(rel), existing, releasedCopilotHookShapes)
		}
	}
	return nil
}

// releasedHookNeedsUpgrade reports whether existing is, up to JSON formatting,
// one of the released documents in shapes, either as shipped or as that
// release's Install adapted it for this platform at rel
// (overlay.AdaptSettingsForPlatform). The adaptation is applied to the frozen
// bytes, never derived from the current overlay. A file that does not parse,
// or that a user has edited, matches none of them and is left alone.
func releasedHookNeedsUpgrade(rel string, existing []byte, shapes []string) bool {
	existingCanonical, err := overlay.CanonicalJSON(existing)
	if err != nil {
		return false
	}
	for _, shape := range shapes {
		if canonicalJSONEqual(existingCanonical, []byte(shape)) ||
			canonicalJSONEqual(existingCanonical, overlay.AdaptSettingsForPlatform(rel, []byte(shape))) {
			return true
		}
	}
	return false
}

// canonicalJSONEqual reports whether doc canonicalizes to wantCanonical.
func canonicalJSONEqual(wantCanonical, doc []byte) bool {
	docCanonical, err := overlay.CanonicalJSON(doc)
	return err == nil && bytes.Equal(wantCanonical, docCanonical)
}

func piHookNeedsUpgrade(existing []byte) bool {
	content := string(existing)
	src := newHookSource(content)
	if !hookContains(src, "Gas City hooks for Pi Coding Agent") {
		return false
	}
	if piHookVersion(content) < managedPiHookVersion ||
		!hookContains(src, "gc prime --hook") ||
		!hookContains(src, "gc hook --inject") ||
		!hookContains(src, "gc handoff --auto") ||
		!hookContains(src, "mirrorTempCounter") ||
		!hookContains(src, "GC_PROVIDER_SESSION_ID") ||
		!hookContains(src, "GC_PROVIDER_SESSION_ID_REQUIRED") ||
		!hookContains(src, "GC_MANAGED_SESSION_HOOK") ||
		!hookContains(src, "GC_HOOK_EVENT_NAME") ||
		!hookContains(src, "pendingPrimeContext") ||
		!hookContains(src, `process.env.GC_BIN || "gc"`) ||
		!hookContains(src, `stdio: ["ignore", "pipe", "inherit"]`) {
		return true
	}
	for _, marker := range []string{
		"module.exports = {",
		`"session.created"`,
		`"session.compacted"`,
		`"session.deleted"`,
		`"experimental.chat.system.transform"`,
	} {
		if hookContains(src, marker) {
			return true
		}
	}
	return false
}

func piHookVersion(content string) int {
	match := piHookVersionPattern.FindStringSubmatch(content)
	if len(match) != 2 {
		return 0
	}
	version, err := strconv.Atoi(match[1])
	if err != nil {
		return 0
	}
	return version
}

func opencodeHookNeedsUpgrade(existing []byte) bool {
	content := string(existing)
	src := newHookSource(content)
	if !hookContains(src, "Gas City hooks for OpenCode.") {
		return false
	}
	if opencodeHookVersion(content) < managedOpenCodeHookVersion ||
		!hookContains(src, `process.env.GC_BIN || "gc"`) ||
		!hookContains(src, `/opt/homebrew/bin:/usr/local/bin:${process.env.HOME}/go/bin:${process.env.HOME}/.local/bin:`) ||
		!hookContains(src, `"experimental.session.compacting"`) ||
		!hookContains(src, `runWithWarning(directory, "handoff", "--auto", "context cycle")`) ||
		!hookContains(src, "output.context.push(handoff)") ||
		!hookContains(src, "logRunFailure") ||
		!hookContains(src, "logRunStderr(stderr);") ||
		!hookContains(src, "GC_PROVIDER_SESSION_ID") ||
		!hookContains(src, "GC_PROVIDER_SESSION_ID_REQUIRED") ||
		// The child's stdin must be closed or gc blocks on it (#5562).
		!hookContains(src, "pending.child.stdin?.end();") ||
		// Per-turn text must trail the stable system entries, not share
		// system[0] with the prime, or the prompt-cache prefix ends at the
		// prime on every turn (#5732).
		!hookContains(src, "appendVolatileSystem") ||
		// Consumptive queue draining must be scoped to a turn (#5552) and,
		// because OpenCode instantiates one plugin per directory, the turn
		// state must be keyed by session so a subagent's user message does
		// not reopen the parent's turn.
		!hookContains(src, "const turns = new Map()") ||
		// A turn opens on a user-message id the session has not seen, not
		// on a higher one: OpenCode's ids wrap and follow the wall clock, so
		// an id-order gate stops opening turns (#6629).
		!hookContains(src, "state.userMessageIDs.has(messageID)") ||
		// OpenCode loads the workdir plugin for human-launched sessions
		// too; without the identity guard the plugin runs gc lifecycle
		// commands in sessions gc does not manage. The marker is the call:
		// the function's definition alone does not guard anything.
		!hookContains(src, "if (!managedSessionIdentityPresent())") {
		return true
	}
	for _, marker := range []string{
		`run(directory, "handoff", "context cycle")`,
		`"session", "reset"`,
		`"session.deleted"`,
	} {
		if hookContains(src, marker) {
			return true
		}
	}
	return false
}

func opencodeHookVersion(content string) int {
	match := opencodeHookVersionPattern.FindStringSubmatch(content)
	if len(match) != 2 {
		return 0
	}
	version, err := strconv.Atoi(match[1])
	if err != nil {
		return 0
	}
	return version
}

// mimocodeHookNeedsUpgrade reports whether an existing managed MiMo Code
// plugin predates the current managed version or lacks a required marker.
// Files without the managed header are user-authored and never upgraded.
func mimocodeHookNeedsUpgrade(existing []byte) bool {
	content := string(existing)
	src := newHookSource(content)
	if !hookContains(src, "Gas City hooks for MiMo Code.") {
		return false
	}
	return mimocodeHookVersion(content) < managedMimoCodeHookVersion ||
		// The child's stdin must be closed or gc blocks on it (#5562).
		!hookContains(src, "pending.child.stdin?.end();") ||
		// Per-turn text must trail the stable system entries, not share
		// system[0] with the prime (#5732). A version-only check would keep
		// a same-numbered plugin with a different body.
		!hookContains(src, "appendVolatileSystem") ||
		// Turn state must be keyed by session; the plugin instance is shared
		// by every session in the directory (same shape as OpenCode).
		!hookContains(src, "const turns = new Map()") ||
		// A turn opens on an unseen user-message id, not a higher one
		// (#6629, same shape as OpenCode).
		!hookContains(src, "state.userMessageIDs.has(messageID)") ||
		// MiMo Code loads the workdir plugin for human-launched sessions
		// too; without the identity guard the plugin runs gc lifecycle
		// commands in sessions gc does not manage (same shape as OpenCode).
		!hookContains(src, "if (!managedSessionIdentityPresent())")
}

func mimocodeHookVersion(content string) int {
	match := mimocodeHookVersionPattern.FindStringSubmatch(content)
	if len(match) != 2 {
		return 0
	}
	version, err := strconv.Atoi(match[1])
	if err != nil {
		return 0
	}
	return version
}

func ompHookNeedsUpgrade(existing []byte) bool {
	content := string(existing)
	src := newHookSource(content)
	if !hookContains(src, "Gas City hooks for Oh My Pi (OMP).") {
		return false
	}
	if ompHookVersion(content) < managedOmpHookVersion ||
		!hookContains(src, "gascityOmpExtension") ||
		!hookContains(src, "GC_PROVIDER_SESSION_ID") ||
		!hookContains(src, "GC_PROVIDER_SESSION_ID_REQUIRED") ||
		!hookContains(src, "GC_MANAGED_SESSION_HOOK") ||
		!hookContains(src, "GC_HOOK_EVENT_NAME") ||
		!hookContains(src, "pendingPrimeContext") ||
		!hookContains(src, `pi.on("session_start"`) ||
		!hookContains(src, `pi.on("session_compact"`) ||
		!hookContains(src, `pi.on("before_agent_start"`) ||
		!hookContains(src, "logRunFailure") ||
		!hookContains(src, `stdio: ["ignore", "pipe", "inherit"]`) {
		return true
	}
	for _, marker := range []string{
		"export default {",
		`"session.created"`,
		`"session.compacted"`,
		`"experimental.chat.system.transform"`,
	} {
		if hookContains(src, marker) {
			return true
		}
	}
	return false
}

func ompHookVersion(content string) int {
	match := ompHookVersionPattern.FindStringSubmatch(content)
	if len(match) != 2 {
		return 0
	}
	version, err := strconv.Atoi(match[1])
	if err != nil {
		return 0
	}
	return version
}

const claudeSettingsNotice = `Generated by Gas City.

settings.json is regenerated during init and Claude session preparation
(launch/resume); persistent customizations belong in city-root
.claude/settings.json.

Settings source order:
1. .claude/settings.json (preferred)
2. hooks/claude.json
3. .gc/settings.json (runtime fallback)

Direct runtime edits are only a fallback: they are used when .claude/settings.json
is absent and hooks/claude.json is absent or identical to .gc/settings.json.
`

// installClaude writes the runtime settings file (.gc/settings.json) in the
// city directory. The legacy hooks/claude.json file remains user-owned unless
// gc can prove it is safe to update a stale generated copy.
//
// Source precedence for user-authored Claude settings:
//  1. <city>/.claude/settings.json
//  2. <city>/hooks/claude.json
//  3. <city>/.gc/settings.json
//
// The selected source is merged over embedded defaults so new default hooks
// still land for users with custom settings.
func installClaude(fs fsys.FS, cityDir string) error {
	hookDst := filepath.Join(cityDir, citylayout.ClaudeHookFile)
	runtimeDst := filepath.Join(cityDir, ".gc", "settings.json")
	data, sourceKind, err := desiredClaudeSettings(fs, cityDir)
	if err != nil {
		return err
	}

	if err := writeManagedFile(fs, runtimeDst+".README", []byte(claudeSettingsNotice), forceOverwrite); err != nil {
		return err
	}

	if sourceKind == claudeSettingsSourceLegacyHook || isStaleHookFile(fs, hookDst) {
		if err := writeManagedFile(fs, hookDst, data, preserveUnreadable); err != nil {
			return err
		}
	}
	return writeManagedFile(fs, runtimeDst, data, forceOverwrite)
}

// ValidateClaudeSettings computes the Claude settings Install would project
// to <cityDir>/.gc/settings.json and reports why it cannot, writing nothing:
// a malformed or empty override fails exactly as Install would.
func ValidateClaudeSettings(fs fsys.FS, cityDir string) error {
	_, _, err := desiredClaudeSettings(fs, cityDir)
	return err
}

type writeManagedFilePolicy int

const (
	preserveUnreadable writeManagedFilePolicy = iota
	forceOverwrite
)

func isStaleHookFile(fs fsys.FS, hookDst string) bool {
	data, err := fs.ReadFile(hookDst)
	if err != nil {
		return false
	}
	return claudeFileNeedsUpgrade(data)
}

func readEmbedded(embedPath ...string) ([]byte, error) {
	path := "config/claude.json"
	if len(embedPath) > 0 && embedPath[0] != "" {
		path = embedPath[0]
	}
	data, err := configFS.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading embedded %s: %w", path, err)
	}
	return data, nil
}

func writeEmbeddedManaged(fs fsys.FS, dst string, data []byte, needsUpgrade func([]byte) bool) error {
	var backup []byte
	if existing, err := fs.ReadFile(dst); err == nil {
		if needsUpgrade == nil || !needsUpgrade(existing) {
			return nil
		}
		backup = append([]byte(nil), existing...)
	} else if _, statErr := fs.Stat(dst); statErr == nil {
		// File exists but isn't readable. Preserve it rather than clobbering it.
		return nil
	}

	dir := filepath.Dir(dst)
	if err := fs.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	if backup != nil {
		backupPath, err := nextManagedBackupPath(fs, dst)
		if err != nil {
			return err
		}
		if err := fs.WriteFile(backupPath, backup, 0o644); err != nil {
			return fmt.Errorf("backing up %s to %s: %w", dst, backupPath, err)
		}
	}

	if err := fs.WriteFile(dst, data, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", dst, err)
	}
	return nil
}

func nextManagedBackupPath(fs fsys.FS, dst string) (string, error) {
	base := dst + ".bak"
	for i := 0; ; i++ {
		candidate := base
		if i > 0 {
			candidate = fmt.Sprintf("%s.%d", base, i)
		}
		if _, err := fs.Stat(candidate); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return candidate, nil
			}
			return "", fmt.Errorf("checking backup %s: %w", candidate, err)
		}
	}
}

type claudeSettingsSourceKind int

const (
	claudeSettingsSourceNone claudeSettingsSourceKind = iota
	claudeSettingsSourceCityDotClaude
	claudeSettingsSourceLegacyHook
	claudeSettingsSourceLegacyRuntime
)

func desiredClaudeSettings(fs fsys.FS, cityDir string) ([]byte, claudeSettingsSourceKind, error) {
	base, err := readEmbedded("config/claude.json")
	if err != nil {
		return nil, claudeSettingsSourceNone, err
	}

	overridePath, overrideData, sourceKind, err := readClaudeSettingsOverride(fs, cityDir, base)
	if err != nil {
		return nil, claudeSettingsSourceNone, err
	}
	if sourceKind == claudeSettingsSourceNone {
		return base, claudeSettingsSourceNone, nil
	}
	if len(overrideData) == 0 {
		if sourceKind == claudeSettingsSourceCityDotClaude {
			return nil, claudeSettingsSourceNone, fmt.Errorf("empty Claude settings from %s (file present but zero bytes)", overridePath)
		}
		return base, claudeSettingsSourceNone, nil
	}

	// Apply targeted in-place upgrades to legacy forms of managed gascity
	// hook commands and matchers in the user's override before merging
	// with the embedded base. Custom hook events and custom commands are
	// preserved semantically: command strings and hook entries are not
	// modified, though MarshalCanonicalJSON may re-order keys or arrays
	// when an upgrade rewrite is applied. The previous "use base instead"
	// path discarded user customizations along with stale managed-hook
	// bytes; this path patches the managed bytes while keeping
	// customizations intact.
	upgradedOverride, _, upgradeErr := upgradeClaudeFile(overrideData)
	if upgradeErr != nil {
		// Distinguish a malformed user file from a gascity-side
		// MarshalCanonicalJSON failure. JSON parse errors point at the
		// user's override; the canonical recovery is to skip the merge
		// and surface a clear, actionable error that names the file —
		// previously this path silently re-assigned the malformed bytes
		// and crashed downstream with a cryptic "merging ... : invalid
		// character" error from MergeSettingsJSON. Marshal failures
		// shouldn't happen on user data (we already parsed it
		// successfully above) so they indicate a gascity bug worth
		// surfacing too. See gastownhall/gascity#2109.
		var syntaxErr *json.SyntaxError
		if errors.As(upgradeErr, &syntaxErr) {
			return nil, claudeSettingsSourceNone, fmt.Errorf("invalid Claude settings override at %s: invalid JSON; fix or remove the file to proceed with install: %w", overridePath, upgradeErr)
		}
		return nil, claudeSettingsSourceNone, fmt.Errorf("upgrading Claude settings from %s: %w", overridePath, upgradeErr)
	}

	merged, err := overlay.MergeSettingsJSON(base, upgradedOverride, overlay.WithWrapBareHooks())
	if err != nil {
		if overlay.IsOverlayObjectShapeError(err) {
			return nil, claudeSettingsSourceNone, fmt.Errorf("invalid Claude settings override at %s: Claude settings override is not a JSON object; expected a JSON object; fix or remove the file to proceed with install: %w", overridePath, err)
		}
		return nil, claudeSettingsSourceNone, fmt.Errorf("merging Claude settings from %s: %w", overridePath, err)
	}
	return merged, sourceKind, nil
}

func readClaudeSettingsOverride(fs fsys.FS, cityDir string, base []byte) (string, []byte, claudeSettingsSourceKind, error) {
	preferredPath := citylayout.ClaudeSettingsPath(cityDir)
	preferredState, preferredData, preferredErr := readClaudeSettingsCandidate(fs, preferredPath)
	switch preferredState {
	case candidateFound:
		return preferredPath, preferredData, claudeSettingsSourceCityDotClaude, nil
	case candidateUnreadable:
		return "", nil, claudeSettingsSourceNone, fmt.Errorf("reading %s: %w", preferredPath, preferredErr)
	}

	hookPath := citylayout.ClaudeHookFilePath(cityDir)
	runtimePath := filepath.Join(cityDir, ".gc", "settings.json")
	hookState, hookData, _ := readClaudeSettingsCandidate(fs, hookPath)
	runtimeState, runtimeData, _ := readClaudeSettingsCandidate(fs, runtimePath)

	if hookState == candidateUnreadable {
		return "", nil, claudeSettingsSourceNone, nil
	}

	hookExists := hookState == candidateFound
	runtimeExists := runtimeState == candidateFound
	// The previous !claudeFileNeedsUpgrade gates here forced cities whose
	// settings.json had stale managed-hook commands AND user customizations
	// to fall through to the "use base" branch, silently discarding their
	// customizations. desiredClaudeSettings now patches stale managed
	// commands in-place via upgradeClaudeFile before merging with base, so
	// customizations survive while managed commands get upgraded.
	if hookExists && (!runtimeExists || !bytes.Equal(hookData, runtimeData)) {
		return hookPath, hookData, claudeSettingsSourceLegacyHook, nil
	}
	if runtimeExists && !bytes.Equal(runtimeData, base) {
		return runtimePath, runtimeData, claudeSettingsSourceLegacyRuntime, nil
	}
	return "", nil, claudeSettingsSourceNone, nil
}

type claudeCandidateState int

const (
	candidateMissing claudeCandidateState = iota
	candidateFound
	candidateUnreadable
)

func readClaudeSettingsCandidate(fs fsys.FS, path string) (claudeCandidateState, []byte, error) {
	data, err := fs.ReadFile(path)
	if err == nil {
		return candidateFound, data, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return candidateMissing, nil, nil
	}
	return candidateUnreadable, nil, err
}

func writeCodexHooksManaged(fs fsys.FS, cityDir, dst string, data []byte) error {
	if normalized, _, err := normalizeCodexHookCommands(data, cityDir); err == nil {
		data = normalized
	}
	if existing, err := fs.ReadFile(dst); err == nil {
		upgraded, changed, upgradeErr := upgradeCodexHooks(existing, data, cityDir)
		if upgradeErr != nil || !changed {
			return nil
		}
		return writeManagedData(fs, dst, upgraded)
	} else if _, statErr := fs.Stat(dst); statErr == nil {
		return nil
	}
	return writeManagedData(fs, dst, data)
}

func writeManagedData(fs fsys.FS, dst string, data []byte) error {
	dir := filepath.Dir(dst)
	if err := fs.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	if err := fs.WriteFile(dst, data, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", dst, err)
	}
	return nil
}

func upgradeCodexHooks(existing, desired []byte, cityDir string) ([]byte, bool, error) {
	var root any
	if err := json.Unmarshal(existing, &root); err != nil {
		return nil, false, err
	}
	hasManagedCommand := codexHookValueHasManagedCommand(root, "")
	needsPreCompact := codexHookDocCanAddPreCompact(root)
	changed := upgradeCodexHookValue(root, "", cityDir)
	if desiredCodexPreCompactHook(desired) != nil && normalizeCodexManagedHookEntries(root) {
		changed = true
	}
	if addCodexPreCompactHook(root, desired, cityDir) {
		changed = true
	}
	data, err := overlay.MarshalCanonicalJSON(root)
	if err != nil {
		return nil, false, err
	}
	if hasManagedCommand && !needsPreCompact && !bytes.Equal(data, existing) {
		changed = true
	}
	return data, changed, nil
}

func normalizeCodexHookCommands(existing []byte, cityDir string) ([]byte, bool, error) {
	var root any
	if err := json.Unmarshal(existing, &root); err != nil {
		return nil, false, err
	}
	hasManagedCommand := codexHookValueHasManagedCommand(root, "")
	changed := upgradeCodexHookValue(root, "", cityDir)
	if normalizeCodexManagedHookEntries(root) {
		changed = true
	}
	data, err := overlay.MarshalCanonicalJSON(root)
	if err != nil {
		return nil, false, err
	}
	if hasManagedCommand && !bytes.Equal(data, existing) {
		changed = true
	}
	return data, changed, nil
}

// CodexHooksMissingManagedPreCompact reports whether data is a Gas City
// managed Codex hooks document that can be upgraded with a PreCompact hook.
func CodexHooksMissingManagedPreCompact(data []byte) bool {
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		return false
	}
	return codexHookDocCanAddPreCompact(root)
}

// CodexHooksNeedManagedUpgrade reports whether data is a recognizable Gas City
// managed Codex hooks document that would be upgraded to current managed form
// for cityDir, including explicit --city rebinding and missing PreCompact.
func CodexHooksNeedManagedUpgrade(data []byte, cityDir string) bool {
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		return false
	}
	return applyCodexManagedHookUpgrade(root, nil, cityDir)
}

func applyCodexManagedHookUpgrade(root any, desired []byte, cityDir string) bool {
	changed := upgradeCodexHookValue(root, "", cityDir)
	if addCodexPreCompactHook(root, desired, cityDir) {
		changed = true
	}
	return changed
}

func codexHookValueHasManagedCommand(v any, event string) bool {
	switch node := v.(type) {
	case map[string]any:
		for key, val := range node {
			if key == "hooks" {
				if hooksMap, ok := val.(map[string]any); ok {
					for eventName, eventVal := range hooksMap {
						if codexHookValueHasManagedCommand(eventVal, eventName) {
							return true
						}
					}
					continue
				}
			}
			if key == "command" {
				if command, ok := val.(string); ok && codexHookCommandLooksManaged(event, command) {
					return true
				}
				continue
			}
			if codexHookValueHasManagedCommand(val, event) {
				return true
			}
		}
	case []any:
		for _, elem := range node {
			if codexHookValueHasManagedCommand(elem, event) {
				return true
			}
		}
	}
	return false
}

func upgradeCodexHookValue(v any, event, cityDir string) bool {
	switch node := v.(type) {
	case map[string]any:
		changed := false
		for key, val := range node {
			if key == "hooks" {
				if hooksMap, ok := val.(map[string]any); ok {
					for eventName, eventVal := range hooksMap {
						if upgradeCodexHookValue(eventVal, eventName, cityDir) {
							changed = true
						}
					}
					continue
				}
			}
			if key == "command" {
				if command, ok := val.(string); ok {
					if upgraded, didUpgrade := upgradeCodexHookCommand(event, command, cityDir); didUpgrade {
						node[key] = upgraded
						changed = true
					}
				}
				continue
			}
			if upgradeCodexHookValue(val, event, cityDir) {
				changed = true
			}
		}
		return changed
	case []any:
		changed := false
		for _, elem := range node {
			if upgradeCodexHookValue(elem, event, cityDir) {
				changed = true
			}
		}
		return changed
	default:
		return false
	}
}

func normalizeCodexManagedHookEntries(root any) bool {
	doc, ok := root.(map[string]any)
	if !ok {
		return false
	}
	hooksMap, ok := doc["hooks"].(map[string]any)
	if !ok {
		return false
	}
	changed := false
	for event, entriesValue := range hooksMap {
		entries, ok := entriesValue.([]any)
		if !ok {
			continue
		}
		if event == "SessionStart" {
			for _, entry := range entries {
				if normalizeCodexManagedSessionStartEntry(entry) {
					changed = true
				}
			}
		}
		normalized, collapsed := collapseManagedCodexEntries(entries, event)
		if collapsed {
			changed = true
		}
		if len(normalized) != len(entries) {
			hooksMap[event] = normalized
		}
	}
	return changed
}

// collapseManagedCodexEntries collapses duplicate managed commands for event
// across matcher groups, one managed action at a time
// (codexManagedActionKey). For each action carried by more than one group, a
// single group keeps its commands for that action and every other group loses
// only its commands for that action. A losing group is dropped from entries
// only when that leaves its "hooks" array empty; user commands, and managed
// commands for other actions, stay where they are.
//
// Before #6579, upgradeCodexHookValue always rewrote a managed command into
// one fixed shape, so two managed entries for the same event were always
// byte-identical by the time this ran and a plain equality dedup (keyed on
// each entry's canonical JSON) was enough. #6579 made the upgrade preserve
// each entry's own PATH-prefix/gc-token shape instead of normalizing it, so
// an old-shape and a new-shape command for the same action no longer
// converge to the same bytes and never collapsed: the stale command #6579 was
// meant to retire kept running forever alongside the new one (ga-d9y4nr,
// ga-sf1dpe). Keying the dedup on the managed action instead of byte
// identity fixes that gap, and — because the action key never looks at the
// "matcher" field — also reconciles a raw matcher:"" entry freshly merged
// from the bundled overlay against an already-normalized matcher:"startup"
// entry for the same command. Distinct actions for one event (nudge drain
// and mail check under UserPromptSubmit) have distinct keys, so both survive
// even when they sit in separate groups.
//
// The group that keeps an action is the first whose command for it already
// uses the current shape (codexManagedEntryUsesCurrentShape), so a stale
// legacy command never wins over a current one; with no current-shape
// candidate, the first group found keeps it. Returns the possibly shortened
// slice and whether anything was removed.
func collapseManagedCodexEntries(entries []any, event string) ([]any, bool) {
	keys, groupsByKey := codexManagedGroupsByActionKey(entries, event)
	changed := false
	emptied := map[int]bool{}
	for _, key := range keys {
		groups := groupsByKey[key]
		if len(groups) < 2 {
			continue
		}
		winner := codexManagedCollapseWinner(groups)
		for _, g := range groups {
			if g.index == winner {
				continue
			}
			changed = true
			if removeCodexManagedActionCommands(entries[g.index], event, key) {
				emptied[g.index] = true
			}
		}
	}
	if !changed || len(emptied) == 0 {
		return entries, changed
	}
	out := make([]any, 0, len(entries)-len(emptied))
	for i, entry := range entries {
		if !emptied[i] {
			out = append(out, entry)
		}
	}
	return out, true
}

// codexManagedGroupRef is one matcher group carrying a managed action:
// its index in the event's entries, and whether any of its commands for that
// action already uses the current shape.
type codexManagedGroupRef struct {
	index   int
	current bool
}

// codexManagedGroupsByActionKey indexes the matcher groups in entries by the
// managed actions their commands carry. keys lists each action in first-seen
// order; each action's groups are in entries order, one ref per group.
func codexManagedGroupsByActionKey(entries []any, event string) ([]string, map[string][]codexManagedGroupRef) {
	var keys []string
	groupsByKey := map[string][]codexManagedGroupRef{}
	for i, entry := range entries {
		for _, cmd := range codexHookGroupCommands(entry) {
			command, _ := cmd["command"].(string)
			key, ok := codexManagedActionKey(event, command)
			if !ok {
				continue
			}
			current := codexManagedEntryUsesCurrentShape(cmd)
			groups := groupsByKey[key]
			if n := len(groups); n > 0 && groups[n-1].index == i {
				groups[n-1].current = groups[n-1].current || current
				continue
			}
			if len(groups) == 0 {
				keys = append(keys, key)
			}
			groupsByKey[key] = append(groups, codexManagedGroupRef{index: i, current: current})
		}
	}
	return keys, groupsByKey
}

// codexManagedCollapseWinner returns the index of the group that keeps an
// action: the first current-shape group, else the first group.
func codexManagedCollapseWinner(groups []codexManagedGroupRef) int {
	for _, g := range groups {
		if g.current {
			return g.index
		}
	}
	return groups[0].index
}

// codexHookGroupCommands returns the command objects in a matcher group's
// "hooks" array. A value that is not a matcher group yields none.
func codexHookGroupCommands(entry any) []map[string]any {
	entryMap, ok := entry.(map[string]any)
	if !ok {
		return nil
	}
	list, ok := entryMap["hooks"].([]any)
	if !ok {
		return nil
	}
	var out []map[string]any
	for _, item := range list {
		if cmd, ok := item.(map[string]any); ok {
			out = append(out, cmd)
		}
	}
	return out
}

// removeCodexManagedActionCommands removes from a matcher group's "hooks"
// array every command whose managed action for event is key, and reports
// whether the array is now empty.
func removeCodexManagedActionCommands(entry any, event, key string) bool {
	entryMap, ok := entry.(map[string]any)
	if !ok {
		return false
	}
	list, ok := entryMap["hooks"].([]any)
	if !ok {
		return false
	}
	kept := make([]any, 0, len(list))
	for _, item := range list {
		if cmd, ok := item.(map[string]any); ok {
			command, _ := cmd["command"].(string)
			if got, managed := codexManagedActionKey(event, command); managed && got == key {
				continue
			}
		}
		kept = append(kept, item)
	}
	entryMap["hooks"] = kept
	return len(kept) == 0
}

// codexManagedActionKey returns a shape-independent identity for a managed
// Codex command under event: "session-start" for SessionStart, "pre-compact"
// for PreCompact, and the prompt target ("nudge drain --inject" or
// "mail check --inject", hook-format suffix ignored) for UserPromptSubmit.
// Two commands with the same key are the same managed action, whatever their
// PATH prefix, gc token or hook-run wrapper. ok is false for a command that
// is not managed for event.
func codexManagedActionKey(event, command string) (string, bool) {
	if !codexHookCommandLooksManaged(event, command) {
		return "", false
	}
	switch event {
	case "SessionStart":
		return "session-start", true
	case "PreCompact":
		return "pre-compact", true
	case "UserPromptSubmit":
		_, _, _, args, ok := parseManagedGCCommand(command)
		if !ok {
			return "", false
		}
		if target, ok := codexManagedPromptTargetArgs(args, ""); ok {
			return target, true
		}
		target, ok := codexManagedPromptTargetArgs(args, "codex")
		return strings.TrimSuffix(target, " --hook-format codex"), ok
	default:
		return "", false
	}
}

// codexManagedEntryUsesCurrentShape reports whether v (a command object or a
// matcher group) carries a managed command already using the current
// PATH-append prefix and ${GC_BIN:-gc} token (canonicalGCPathPrefixAppend /
// managedGCBinInvocation), as opposed to a legacy shape. Used by
// collapseManagedCodexEntries to prefer a current-shape command over a
// legacy-shape duplicate for the same action. findCodexManagedCommandShape's
// event-less walk recognizes any of the known managed patterns
// (codexHookCommandLooksManaged's default case), so this reuses it.
func codexManagedEntryUsesCurrentShape(entry any) bool {
	prefix, gcToken, ok := findCodexManagedCommandShape(entry)
	return ok && prefix == canonicalGCPathPrefixAppend && gcToken == managedGCBinInvocation
}

func normalizeCodexManagedSessionStartEntry(entry any) bool {
	entryMap, ok := entry.(map[string]any)
	if !ok || !codexHookValueHasManagedCommand(entryMap, "SessionStart") {
		return false
	}
	if matcher, ok := entryMap["matcher"].(string); !ok || matcher != "startup" {
		entryMap["matcher"] = "startup"
		return true
	}
	return false
}

func codexHookCommandLooksManaged(event, command string) bool {
	_, _, env, args, ok := parseManagedGCCommand(command)
	if !ok {
		return false
	}
	switch event {
	case "SessionStart":
		return codexSessionStartArgsMatch(env, args) || codexLegacySessionStartRunArgsMatch(args)
	case "PreCompact":
		return codexPreCompactArgsMatch(args)
	case "UserPromptSubmit":
		return codexManagedPromptArgsMatch(args, "codex")
	default:
		return codexSessionStartArgsMatch(env, args) ||
			codexLegacySessionStartRunArgsMatch(args) ||
			codexPreCompactArgsMatch(args) ||
			codexManagedPromptArgsMatch(args, "codex")
	}
}

func upgradeCodexHookCommand(event, command, cityDir string) (string, bool) {
	prefix, gcToken, env, args, ok := parseManagedGCCommand(command)
	if !ok {
		return "", false
	}
	switch event {
	case "SessionStart":
		if !codexSessionStartArgsMatch(env, args) && !codexLegacySessionStartRunArgsMatch(args) {
			return "", false
		}
		desired := sessionStartCurrentFormBody(cityDir, gcToken)
		return prefix + desired, strings.TrimPrefix(command, prefix) != desired
	case "PreCompact":
		if !codexPreCompactArgsMatch(args) {
			return "", false
		}
		desired := preCompactCurrentFormBody(cityDir, gcToken)
		return prefix + desired, strings.TrimPrefix(command, prefix) != desired
	case "UserPromptSubmit":
		return upgradeManagedPromptHookCommand(command, "codex", cityDir)
	default:
		if upgraded, ok := upgradeManagedPromptHookCommand(command, "codex", cityDir); ok {
			return upgraded, true
		}
		if codexSessionStartArgsMatch(env, args) || codexLegacySessionStartRunArgsMatch(args) {
			desired := sessionStartCurrentFormBody(cityDir, gcToken)
			return prefix + desired, strings.TrimPrefix(command, prefix) != desired
		}
		if codexPreCompactArgsMatch(args) {
			desired := preCompactCurrentFormBody(cityDir, gcToken)
			return prefix + desired, strings.TrimPrefix(command, prefix) != desired
		}
		return "", false
	}
}

func managedPromptHookRunPrefix(cityDir, gcToken string) string {
	return gcToken + ` ` + codexCityFlag(cityDir) + `hook run --timeout 15s --timeout-exit-code 0 -- `
}

func upgradeManagedPromptHookCommand(command, hookFormat, cityDir string) (string, bool) {
	prefix, gcToken, _, args, ok := parseManagedGCCommand(command)
	if !ok {
		return "", false
	}
	target, ok := codexManagedPromptTargetArgs(args, hookFormat)
	if !ok {
		return "", false
	}
	desired := managedPromptHookRunPrefix(cityDir, gcToken) + target
	return prefix + desired, strings.TrimPrefix(command, prefix) != desired
}

func codexCityFlag(cityDir string) string {
	cityDir = strings.TrimSpace(cityDir)
	if cityDir == "" {
		return ""
	}
	return `--city ` + shellquote.Quote(cityDir) + ` `
}

func isCodexSessionStartCommandBody(body string) bool {
	env, args, ok := parseGCCommandBody(body)
	if !ok {
		return false
	}
	if event, ok := env["GC_HOOK_EVENT_NAME"]; ok && event != "SessionStart" {
		return false
	}
	if len(args) == 2 && args[0] == "prime" && args[1] == "--hook" {
		return true
	}
	return len(args) == 4 && args[0] == "prime" && args[1] == "--hook" && args[2] == "--hook-format" && args[3] == "codex"
}

func isCodexPreCompactCommandBody(body string) bool {
	_, args, ok := parseGCCommandBody(body)
	if !ok || len(args) < 2 || args[0] != "handoff" {
		return false
	}
	switch {
	case len(args) == 2 && args[1] == "context cycle":
		return true
	case len(args) == 3 && args[1] == "--auto" && args[2] == "context cycle":
		return true
	case len(args) == 5 && args[1] == "--auto" && args[2] == "--hook-format" && args[3] == "codex" && args[4] == "context cycle":
		return true
	default:
		return false
	}
}

func codexManagedPromptTarget(body, hookFormat string) bool {
	_, args, ok := parseGCCommandBody(body)
	if !ok {
		return false
	}
	if len(args) >= 3 && args[0] == "nudge" && args[1] == "drain" && args[2] == "--inject" {
		_, ok := managedPromptTarget("nudge drain --inject", args[3:], hookFormat)
		return ok
	}
	if len(args) >= 3 && args[0] == "mail" && args[1] == "check" && args[2] == "--inject" {
		_, ok := managedPromptTarget("mail check --inject", args[3:], hookFormat)
		return ok
	}
	if len(args) < 8 || args[0] != "hook" || args[1] != "run" {
		return false
	}
	if args[2] != "--timeout" || args[3] != "15s" || args[4] != "--timeout-exit-code" || args[5] != "0" || args[6] != "--" {
		return false
	}
	targetArgs := args[7:]
	switch {
	case len(targetArgs) >= 3 && targetArgs[0] == "nudge" && targetArgs[1] == "drain" && targetArgs[2] == "--inject":
		_, ok := managedPromptTarget("nudge drain --inject", targetArgs[3:], hookFormat)
		return ok
	case len(targetArgs) >= 3 && targetArgs[0] == "mail" && targetArgs[1] == "check" && targetArgs[2] == "--inject":
		_, ok := managedPromptTarget("mail check --inject", targetArgs[3:], hookFormat)
		return ok
	default:
		return false
	}
}

func managedPromptTarget(base string, rest []string, hookFormat string) (string, bool) {
	if len(rest) == 0 {
		if hookFormat == "" {
			return base, true
		}
		return base + ` --hook-format ` + hookFormat, true
	}
	if hookFormat == "" {
		return "", false
	}
	if len(rest) == 2 && rest[0] == "--hook-format" && rest[1] == hookFormat {
		return base + ` --hook-format ` + hookFormat, true
	}
	return "", false
}

func parseGCCommandBody(body string) (map[string]string, []string, bool) {
	tokens := shellquote.Split(body)
	if len(tokens) == 0 {
		return nil, nil, false
	}
	env := map[string]string{}
	i := 0
	for i < len(tokens) && strings.Contains(tokens[i], "=") && !strings.HasPrefix(tokens[i], "=") {
		key, value, ok := strings.Cut(tokens[i], "=")
		if !ok || key == "" {
			break
		}
		if !isManagedGCCommandEnvKey(key) {
			return nil, nil, false
		}
		env[key] = value
		i++
	}
	if i >= len(tokens) || tokens[i] != "gc" {
		return nil, nil, false
	}
	args := tokens[i+1:]
	if len(args) >= 2 && args[0] == "--city" {
		args = args[2:]
	} else if len(args) >= 1 && strings.HasPrefix(args[0], "--city=") {
		args = args[1:]
	}
	return env, args, true
}

func isManagedGCCommandEnvKey(key string) bool {
	switch key {
	case "GC_MANAGED_SESSION_HOOK", "GC_HOOK_EVENT_NAME":
		return true
	default:
		return false
	}
}

func parseManagedGCCommand(command string) (string, string, map[string]string, []string, bool) {
	prefix := ""
	body := command
	switch {
	case strings.HasPrefix(body, canonicalGCPathPrefix):
		prefix = canonicalGCPathPrefix
		body = strings.TrimPrefix(body, canonicalGCPathPrefix)
	case strings.HasPrefix(body, canonicalGCPathPrefixAppend):
		prefix = canonicalGCPathPrefixAppend
		body = strings.TrimPrefix(body, canonicalGCPathPrefixAppend)
	}
	tokens := shellquote.Split(body)
	if len(tokens) == 0 {
		return "", "", nil, nil, false
	}
	env := map[string]string{}
	var envTokens []string
	var extraEnvTokens []string
	i := 0
	hasManagedEnv := false
	for i < len(tokens) && strings.Contains(tokens[i], "=") && !strings.HasPrefix(tokens[i], "=") {
		key, value, ok := strings.Cut(tokens[i], "=")
		if !ok || key == "" {
			break
		}
		if isManagedGCCommandEnvKey(key) {
			hasManagedEnv = true
		} else {
			extraEnvTokens = append(extraEnvTokens, tokens[i])
		}
		env[key] = value
		envTokens = append(envTokens, tokens[i])
		i++
	}
	var gcToken string
	switch {
	case i < len(tokens) && tokens[i] == "gc":
		gcToken = "gc"
	case i < len(tokens) && tokens[i] == managedGCBinToken:
		gcToken = managedGCBinInvocation
	default:
		return "", "", nil, nil, false
	}
	if len(envTokens) > 0 && prefix == "" && !hasManagedEnv {
		return "", "", nil, nil, false
	}
	if len(extraEnvTokens) > 0 {
		prefix += shellquote.Join(extraEnvTokens) + " "
	}
	args := tokens[i+1:]
	if len(args) >= 2 && args[0] == "--city" {
		args = args[2:]
	} else if len(args) >= 1 && strings.HasPrefix(args[0], "--city=") {
		args = args[1:]
	}
	return prefix, gcToken, env, args, true
}

func codexSessionStartArgsMatch(env map[string]string, args []string) bool {
	if event, ok := env["GC_HOOK_EVENT_NAME"]; ok && event != "SessionStart" {
		return false
	}
	if len(args) == 2 && args[0] == "prime" && args[1] == "--hook" {
		return true
	}
	return len(args) == 4 && args[0] == "prime" && args[1] == "--hook" && args[2] == "--hook-format" && args[3] == "codex"
}

func codexLegacySessionStartRunArgsMatch(args []string) bool {
	if len(args) < 8 || args[0] != "hook" || args[1] != "run" {
		return false
	}
	if args[2] != "--timeout" || args[3] != "15s" || args[4] != "--timeout-exit-code" || args[5] != "0" || args[6] != "--" {
		return false
	}
	targetArgs := args[7:]
	return len(targetArgs) == 2 && targetArgs[0] == "prime" && targetArgs[1] == "--hook" ||
		(len(targetArgs) == 4 && targetArgs[0] == "prime" && targetArgs[1] == "--hook" && targetArgs[2] == "--hook-format" && targetArgs[3] == "codex")
}

func codexPreCompactArgsMatch(args []string) bool {
	if len(args) < 2 || args[0] != "handoff" {
		return false
	}
	switch {
	case len(args) == 2 && args[1] == "context cycle":
		return true
	case len(args) == 3 && args[1] == "--auto" && args[2] == "context cycle":
		return true
	case len(args) == 5 && args[1] == "--auto" && args[2] == "--hook-format" && args[3] == "codex" && args[4] == "context cycle":
		return true
	default:
		return false
	}
}

func codexManagedPromptArgsMatch(args []string, hookFormat string) bool {
	_, ok := codexManagedPromptTargetArgs(args, hookFormat)
	if ok {
		return true
	}
	if hookFormat != "" {
		_, ok = codexManagedPromptTargetArgs(args, "")
	}
	return ok
}

func codexManagedPromptTargetArgs(args []string, hookFormat string) (string, bool) {
	if len(args) >= 3 && args[0] == "nudge" && args[1] == "drain" && args[2] == "--inject" {
		return managedPromptTarget("nudge drain --inject", args[3:], hookFormat)
	}
	if len(args) >= 3 && args[0] == "mail" && args[1] == "check" && args[2] == "--inject" {
		return managedPromptTarget("mail check --inject", args[3:], hookFormat)
	}
	if len(args) < 8 || args[0] != "hook" || args[1] != "run" {
		return "", false
	}
	if args[2] != "--timeout" || args[3] != "15s" || args[4] != "--timeout-exit-code" || args[5] != "0" || args[6] != "--" {
		return "", false
	}
	targetArgs := args[7:]
	switch {
	case len(targetArgs) >= 3 && targetArgs[0] == "nudge" && targetArgs[1] == "drain" && targetArgs[2] == "--inject":
		return managedPromptTarget("nudge drain --inject", targetArgs[3:], hookFormat)
	case len(targetArgs) >= 3 && targetArgs[0] == "mail" && targetArgs[1] == "check" && targetArgs[2] == "--inject":
		return managedPromptTarget("mail check --inject", targetArgs[3:], hookFormat)
	default:
		return "", false
	}
}

func addCodexPreCompactHook(root any, desired []byte, cityDir string) bool {
	if !codexHookDocCanAddPreCompact(root) {
		return false
	}
	doc := root.(map[string]any)
	hooksMap := doc["hooks"].(map[string]any)
	preCompact := desiredCodexPreCompactHook(desired)
	if preCompact == nil {
		return false
	}
	if prefix, gcToken, ok := findCodexManagedCommandShape(root); ok {
		rewriteCodexCommands(preCompact, prefix+preCompactCurrentFormBody(cityDir, gcToken))
	}
	hooksMap["PreCompact"] = preCompact
	return true
}

// findCodexManagedCommandShape scans an existing managed Codex hooks doc for
// any recognized managed command and reports the shape (PATH-prefix and gc
// invocation token) it uses, so a newly-added hook (PreCompact) can be
// reconstructed in the same shape instead of always emitting the embedded
// overlay's shape verbatim. The prefix is re-derived from the original
// command text via direct HasPrefix checks against the two known constants,
// not from parseManagedGCCommand's combined prefix return, so that any extra
// env tokens a user added to an existing managed command never leak into the
// freshly-added command.
func findCodexManagedCommandShape(v any) (string, string, bool) {
	var prefix, gcToken string
	var found bool
	var walk func(any, string)
	walk = func(node any, event string) {
		if found {
			return
		}
		switch n := node.(type) {
		case map[string]any:
			for key, val := range n {
				if found {
					return
				}
				if key == "hooks" {
					if hooksMap, ok := val.(map[string]any); ok {
						for eventName, eventVal := range hooksMap {
							walk(eventVal, eventName)
						}
						continue
					}
				}
				if key == "command" {
					if command, ok := val.(string); ok && codexHookCommandLooksManaged(event, command) {
						switch {
						case strings.HasPrefix(command, canonicalGCPathPrefixAppend):
							prefix = canonicalGCPathPrefixAppend
						case strings.HasPrefix(command, canonicalGCPathPrefix):
							prefix = canonicalGCPathPrefix
						default:
							prefix = ""
						}
						if _, token, _, _, ok := parseManagedGCCommand(command); ok {
							gcToken = token
							found = true
						}
					}
					continue
				}
				walk(val, event)
			}
		case []any:
			for _, elem := range n {
				walk(elem, event)
			}
		}
	}
	walk(v, "")
	return prefix, gcToken, found
}

// rewriteCodexCommands overwrites every "command" leaf found in v in place
// with command, walking arbitrary managed-hook JSON structure (a single hook
// entry, an event's entry list, or a full hooks map).
func rewriteCodexCommands(v any, command string) {
	switch n := v.(type) {
	case map[string]any:
		for key, val := range n {
			if key == "command" {
				if _, ok := val.(string); ok {
					n[key] = command
				}
				continue
			}
			rewriteCodexCommands(val, command)
		}
	case []any:
		for _, elem := range n {
			rewriteCodexCommands(elem, command)
		}
	}
}

func codexHookDocCanAddPreCompact(root any) bool {
	doc, ok := root.(map[string]any)
	if !ok || !codexHookDocLooksManaged(doc) {
		return false
	}
	hooksMap, ok := doc["hooks"].(map[string]any)
	if !ok {
		return false
	}
	if _, exists := hooksMap["PreCompact"]; exists {
		return false
	}
	return true
}

func codexHookDocLooksManaged(doc map[string]any) bool {
	var found bool
	var walk func(any)
	walk = func(v any) {
		if found {
			return
		}
		switch node := v.(type) {
		case map[string]any:
			if hooksMap, ok := node["hooks"].(map[string]any); ok {
				for eventName, val := range hooksMap {
					if codexHookValueHasManagedCommand(val, eventName) {
						found = true
						return
					}
				}
			}
			for _, val := range node {
				walk(val)
			}
		case []any:
			for _, val := range node {
				walk(val)
			}
		}
	}
	walk(doc)
	return found
}

func desiredCodexPreCompactHook(desired []byte) any {
	if len(desired) == 0 {
		var err error
		desired, err = iofs.ReadFile(core.PackFS, path.Join("overlay", "per-provider", "codex", ".codex", "hooks.json"))
		if err != nil {
			return nil
		}
	}
	var doc struct {
		Hooks map[string]any `json:"hooks"`
	}
	if err := json.Unmarshal(desired, &doc); err != nil {
		return nil
	}
	return doc.Hooks["PreCompact"]
}

func writeManagedFile(fs fsys.FS, dst string, data []byte, policy writeManagedFilePolicy) error {
	if normalized, err := overlay.CanonicalJSON(data); err == nil {
		data = normalized
	}
	existing, readErr := fs.ReadFile(dst)
	if readErr == nil && bytes.Equal(existing, data) {
		return nil
	}
	if readErr != nil {
		if _, statErr := fs.Stat(dst); statErr == nil && policy == preserveUnreadable {
			return nil
		}
	}

	dir := filepath.Dir(dst)
	if err := fs.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	// Keep the existing mode (a user may have tightened it), adding only
	// owner-read when force-overwriting an unreadable file so Claude can
	// open it.
	perm := os.FileMode(0o644)
	if info, err := fs.Stat(dst); err == nil {
		perm = info.Mode().Perm()
	}
	if policy == forceOverwrite && readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		perm |= 0o400
	}
	// Replace via rename: these files are read as settings sources, and a
	// truncate-then-write lets a concurrent reader see an empty file.
	if err := fsys.WriteFileAtomic(fs, dst, data, perm); err != nil {
		return fmt.Errorf("writing %s: %w", dst, err)
	}
	return nil
}

// claudeFileNeedsUpgrade reports whether the existing settings.json contains
// known legacy forms of managed gascity hook commands or matchers that would
// be patched by upgradeClaudeFile. Used by isStaleHookFile to decide whether
// to overwrite the legacy hook-file path; readClaudeSettingsOverride no
// longer gates on this since desiredClaudeSettings applies the upgrade
// in-place before merge.
//
// The previous implementation enumerated 16 byte-exact transforms of the
// embedded template and matched the user's bytes against that set. Any
// custom addition (e.g. an extra Stop hook entry) defeated every variant
// match, so cities with customizations never received upstream fixes —
// most notably the PreCompact `--auto` patch from commit 7b3b913a, which
// landed weeks before this rewrite but never propagated to cities like
// pipex-city that had drifted from the canonical embedded shape.
func claudeFileNeedsUpgrade(existing []byte) bool {
	_, changed, err := upgradeClaudeFile(existing)
	if err != nil {
		return false
	}
	return changed
}

// upgradeClaudeFile parses the existing Claude settings.json and patches
// known legacy forms of managed gascity hook commands and matchers to their
// current shape. Walks the hook events so upgrades can be event-aware
// (e.g. SessionStart matcher upgrade, PreCompact command upgrade); custom
// hook events and custom commands are preserved semantically — their
// command strings and entry contents are untouched, though
// MarshalCanonicalJSON may reorder keys or arrays when an upgrade
// rewrite is applied.
//
// Returns the (possibly re-marshaled) JSON bytes and whether any patch
// was applied.
func upgradeClaudeFile(existing []byte) ([]byte, bool, error) {
	var root any
	if err := json.Unmarshal(existing, &root); err != nil {
		return nil, false, err
	}
	rootMap, ok := root.(map[string]any)
	if !ok {
		return existing, false, nil
	}
	hooks, ok := rootMap["hooks"].(map[string]any)
	if !ok {
		return existing, false, nil
	}
	changed := false
	for event, entries := range hooks {
		entriesArr, ok := entries.([]any)
		if !ok {
			continue
		}
		for _, entry := range entriesArr {
			entryMap, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			if upgradeClaudeHookEntry(event, entryMap) {
				changed = true
			}
		}
	}
	if !changed {
		return existing, false, nil
	}
	data, err := overlay.MarshalCanonicalJSON(root)
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// upgradeClaudeHookEntry applies event-aware upgrades to a single
// {matcher, hooks: [...]} entry under one of the hook event arrays.
//
// Upgrade applies only when the entry is identifiable as a GC-managed
// legacy entry — at least one hook command must match a known legacy
// form via isLegacyGCManagedCommand. User-authored entries that happen
// to share an empty matcher or a wrapper that prefixes "gc prime --hook"
// are left untouched.
func upgradeClaudeHookEntry(event string, entry map[string]any) bool {
	hookCmds, ok := entry["hooks"].([]any)
	if !ok {
		return false
	}

	// First pass: identify whether this entry has the GC-managed legacy
	// shape (via at least one recognizable legacy command body), and
	// upgrade any commands that match a known legacy form.
	changed := false
	hasManagedCommand := false
	for _, h := range hookCmds {
		hMap, ok := h.(map[string]any)
		if !ok {
			continue
		}
		cmd, ok := hMap["command"].(string)
		if !ok {
			continue
		}
		if isLegacyGCManagedCommand(event, cmd) {
			hasManagedCommand = true
		}
		if upgraded, didUpgrade := upgradeClaudeHookCommand(event, cmd); didUpgrade {
			hMap["command"] = upgraded
			changed = true
		}
	}

	// Second pass: normalize matcher only when the entry is identifiably
	// GC-managed. Blocks user-authored SessionStart entries with
	// matcher:"" from being silently rewritten to "startup".
	if event == "SessionStart" && hasManagedCommand {
		if matcher, ok := entry["matcher"].(string); ok && matcher == "" {
			entry["matcher"] = "startup"
			changed = true
		}
	}
	return changed
}

// canonicalGCPathPrefix is the env-setup prefix gc prepends to every
// managed hook command. Legacy command bodies always appear either bare
// or with this prefix; user-wrapped variants never have this exact prefix.
const canonicalGCPathPrefix = `export PATH="$HOME/go/bin:$HOME/.local/bin:$PATH" && `

// canonicalGCPathPrefixAppend is the current-form env-setup prefix: it
// appends the gc install dirs to PATH instead of prepending them, so a
// pre-existing "gc" already on the user's PATH is never shadowed by a
// stale binary under $HOME/go/bin or $HOME/.local/bin (gc-af7ad8a0fe).
// Recognized alongside canonicalGCPathPrefix by parseManagedGCCommand (the
// Codex/prompt-hook upgrade path); the Claude legacy helpers
// (commandBodyAfterCanonicalPrefix, isLegacyGCManagedCommand) still strip
// only the prepend form.
const canonicalGCPathPrefixAppend = `export PATH="$PATH:$HOME/go/bin:$HOME/.local/bin" && `

// managedGCBinToken is the dequoted form of the current-form gc invocation
// token as shellquote.Split tokenizes it (quotes stripped, no $ expansion).
// managedGCBinInvocation is the same token in its quoted, source-text form,
// used when reconstructing a command string. Both forms are recognized on
// parse; which one round-trips on upgrade depends on which shape the
// original command already used (shape-preserving upgrades never flip a
// bare "gc" to "${GC_BIN:-gc}" or vice versa).
const (
	managedGCBinToken      = `${GC_BIN:-gc}`
	managedGCBinInvocation = `"${GC_BIN:-gc}"`
)

// commandBodyAfterCanonicalPrefix returns the portion of command following
// the canonical gc PATH-export prefix if present, else returns command
// unchanged. Used to anchor legacy-form matching against the post-prefix
// body without matching arbitrary user-authored prefixes.
func commandBodyAfterCanonicalPrefix(command string) string {
	return strings.TrimPrefix(command, canonicalGCPathPrefix)
}

// isLegacyGCManagedCommand reports whether a hook command body matches a
// known legacy form (or the already-upgraded current SessionStart form)
// that gc previously generated. Used to gate matcher normalization in
// upgradeClaudeHookEntry — user-authored commands that wrap,
// suffix-append, or otherwise extend the legacy form (e.g.
// "my-wrapper gc prime --hook --foo", "gc prime --hook --foo",
// `gc prime --hook && my-extra-step`, or the current-form preamble
// with extra trailing args appended) return false and are left alone.
// All recognition paths require exact-body match — gc has only ever
// emitted these tokens as the complete command body, never with
// trailing args.
func isLegacyGCManagedCommand(event, command string) bool {
	body := commandBodyAfterCanonicalPrefix(command)
	switch event {
	case "PreCompact":
		return equalsLegacyCommandBody(body, "gc prime --hook") ||
			equalsLegacyCommandBody(body, `gc handoff "context cycle"`) ||
			equalsLegacyCommandBody(body, `gc handoff --auto "context cycle"`) ||
			isCodexPreCompactCommandBody(body)
	case "SessionStart":
		return equalsLegacyCommandBody(body, "gc prime --hook") ||
			equalsLegacyCommandBody(body, "gc prime --hook --hook-format codex") ||
			equalsLegacyCommandBody(body, sessionStartPreviousManagedFormBody) ||
			isCodexSessionStartCommandBody(body)
	case "UserPromptSubmit":
		return equalsLegacyCommandBody(body, `gc nudge drain --inject`) ||
			equalsLegacyCommandBody(body, `gc mail check --inject`) ||
			codexManagedPromptTarget(body, "")
	}
	return false
}

// sessionStartCurrentFormBody is the canonical current-form managed
// SessionStart command body (post-canonical-PATH-prefix). Recognized
// via exact-body match in isLegacyGCManagedCommand so an already-upgraded
// entry still gates matcher normalization, without matching user
// commands that prefix-collide with the GC_MANAGED_SESSION_HOOK= or
// full env-var preamble. If gc ever extends the current-form command
// with additional arguments, update this constant alongside the
// emission site so legacy detection remains tight.
func sessionStartCurrentFormBody(cityDir, gcToken string) string {
	return `GC_MANAGED_SESSION_HOOK=1 GC_HOOK_EVENT_NAME=SessionStart ` + gcToken + ` ` + codexCityFlag(cityDir) + `prime --hook --hook-format codex`
}

const sessionStartPreviousManagedFormBody = `GC_MANAGED_SESSION_HOOK=1 GC_HOOK_EVENT_NAME=SessionStart gc prime --hook`

// preCompactCurrentFormBody is the canonical current-form managed PreCompact
// command body (post-canonical-PATH-prefix). If gc ever extends this command
// with additional arguments, update this constant alongside the emission site.
func preCompactCurrentFormBody(cityDir, gcToken string) string {
	return gcToken + ` ` + codexCityFlag(cityDir) + `handoff --auto --hook-format codex "context cycle"`
}

// equalsLegacyCommandBody reports whether the command body is exactly the
// legacy token. gc historically emitted these tokens as the complete
// command body (possibly with the canonical PATH-export prefix), never
// with trailing arguments or chained commands. Treating any deviation —
// wrappers, suffix-appended flags, "&&" chains, suffix-token collisions
// like "gc prime --hookable" — as user authorship and leaving the
// command alone is the only safe classification for an upgrade pass that
// silently rewrites managed entries.
func equalsLegacyCommandBody(command, token string) bool {
	return command == token
}

// upgradeClaudeHookCommand returns the upgraded form of an event-scoped
// command if it matches a known legacy shape via exact-body match.
// Returns ("", false) when no upgrade applies.
//
// The match anchors against the command body following the canonical
// gc PATH-export prefix (or against the bare body if there is no
// prefix), and requires that body to equal a known legacy form
// verbatim. This permits gc's own legacy commands (which always carry
// the canonical PATH prefix and have no trailing args) to upgrade,
// while blocking wrapped variants ("my-wrapper gc prime --hook --foo")
// and suffix-appended variants ("gc prime --hook --foo",
// `gc prime --hook && my-step`) from matching and being silently
// rewritten.
func upgradeClaudeHookCommand(event, command string) (string, bool) {
	body := commandBodyAfterCanonicalPrefix(command)
	switch event {
	case "PreCompact":
		// Older legacy: PreCompact used `gc prime --hook` before
		// `gc handoff` was introduced. Upgrade to the current
		// `gc handoff --auto "context cycle"` form. Tested first
		// because it changes the same trailing token the bare-handoff
		// form would otherwise patch.
		if equalsLegacyCommandBody(body, `gc prime --hook`) {
			return strings.Replace(command, `gc prime --hook`, `gc handoff --auto "context cycle"`, 1), true
		}
		// Legacy: bare `gc handoff "context cycle"` (no --auto)
		// requests a controller restart on every Claude Code
		// compaction event, killing the session (gc-flp1). Upstream
		// fix landed in commit 7b3b913a; this patches existing cities.
		if equalsLegacyCommandBody(body, `gc handoff "context cycle"`) {
			return strings.Replace(command, `gc handoff "context cycle"`, `gc handoff --auto "context cycle"`, 1), true
		}
	case "SessionStart":
		// Legacy: bare `gc prime --hook` without the
		// GC_MANAGED_SESSION_HOOK / GC_HOOK_EVENT_NAME env vars the
		// current managed form expects.
		if equalsLegacyCommandBody(body, `gc prime --hook`) ||
			equalsLegacyCommandBody(body, `gc prime --hook --hook-format codex`) ||
			equalsLegacyCommandBody(body, sessionStartPreviousManagedFormBody) {
			prefix := strings.TrimSuffix(command, body)
			return prefix + sessionStartCurrentFormBody("", "gc"), true
		}
	case "UserPromptSubmit":
		upgraded, changed := upgradeManagedPromptHookCommand(command, "", "")
		if !changed {
			upgraded = command
		}
		if flagged, ok := addClaudeKeyRotationFlag(upgraded); ok {
			return flagged, true
		}
		return upgraded, changed
	}
	return "", false
}

// claudeKeyRotationEnv opts a managed Claude prompt hook into session_key
// rotation: Claude's prompt hook payload carries its live conversation id,
// which /clear replaces, and gc makes session_key follow it
// (cmd/gc/hook_session_key_rotation.go). It is an ordinary env token after
// the PATH export, so parseManagedGCCommand keeps it in the prefix.
const claudeKeyRotationEnv = "GC_HOOK_ROTATE_KEY"

// addClaudeKeyRotationFlag adds GC_HOOK_ROTATE_KEY=1 to a managed Claude
// nudge-drain prompt hook installed before the flag existed. An installed
// settings file overrides the template entry by entry, so without this an
// existing city keeps the unflagged command. It reports false for any other
// command, or one already flagged.
func addClaudeKeyRotationFlag(command string) (string, bool) {
	prefix, _, env, args, ok := parseManagedGCCommand(command)
	if !ok || prefix == "" {
		return "", false
	}
	if _, flagged := env[claudeKeyRotationEnv]; flagged {
		return "", false
	}
	n := len(args)
	if n < 4 || args[n-4] != "--" || args[n-3] != "nudge" || args[n-2] != "drain" || args[n-1] != "--inject" {
		return "", false
	}
	return prefix + claudeKeyRotationEnv + "=1 " + strings.TrimPrefix(command, prefix), true
}

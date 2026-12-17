package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/promptmeta"
)

const (
	canonicalPromptTemplateSuffix = ".template.md"
	legacyPromptTemplateSuffix    = ".md.tmpl"
)

// PromptContext holds template data for prompt rendering.
type PromptContext struct {
	CityRoot                string
	AgentName               string // qualified: "rig/polecat-1" or "mayor"
	TemplateName            string // config name: "polecat" (template) or "mayor" (named backing template)
	BindingName             string
	BindingPrefix           string
	RigName                 string
	RigRoot                 string
	WorkDir                 string
	IssuePrefix             string
	Branch                  string
	DefaultBranch           string // e.g. "main" — from git symbolic-ref origin/HEAD; empty when the build's probe did not complete
	WorkQuery               string // compact hook command or custom work_query
	AssignedInProgressQuery string // command to find assigned in-progress work
	AssignedReadyQuery      string // command to find pre-assigned ready work
	RoutedPoolQuery         string // command to find unassigned routed pool work
	SlingQuery              string // command template to route work to this agent (from Agent.EffectiveSlingQuery)
	// ProviderKey is the resolved provider name for this agent (e.g. "claude",
	// "codex", or a custom provider name from the city's [providers] section).
	// Templates can branch on this via {{ .ProviderKey }} or feed it to
	// {{ templateFirst }} for per-provider fragment selection.
	ProviderKey string
	// ProviderDisplayName is the human-readable name for the resolved provider
	// (e.g. "Claude Code", "Codex CLI"). Resolved from city providers, then
	// builtins, then the builtin family of a custom provider; falls back to
	// ProviderKey when nothing else matches.
	ProviderDisplayName string
	// InstructionsFile is the filename the resolved provider reads for project
	// instructions (e.g. "CLAUDE.md" for claude, "AGENTS.md" for codex/kiro).
	// Resolved from city providers, then builtins, then the builtin family of a
	// custom provider; defaults to "AGENTS.md" when no provider is configured.
	// Templates use {{ .InstructionsFile }} as a provider-aware fallback when
	// pack-specific guidance (e.g. quality-gate commands) is missing or empty.
	InstructionsFile string
	// ConfigDir is the directory the agent's config-relative paths (e.g.
	// pre-start scripts) resolve against: Agent.SourceDir when set, else
	// cityPath. Mirrors SessionSetupContext.ConfigDir (cmd/gc/pool.go).
	ConfigDir string
	Env       map[string]string // from Agent.Env — custom vars
}

// resolveConfigDir returns the directory an agent's config-relative paths
// (pre-start scripts, session setup templates) resolve against: sourceDir
// when the agent overrides it (imported-pack agents), else cityPath.
// Shared by every site that populates ConfigDir on a PromptContext or
// SessionSetupContext, so the resolution rule can't drift between them
// (#5315). Note that sessionSetupContextForAgent (cmd/gc/cmd_start.go)
// leaves ConfigDir zero for its rig-only callers; worker_handle.go patches
// it via this helper.
func resolveConfigDir(cityPath, sourceDir string) string {
	if sourceDir != "" {
		return sourceDir
	}
	return cityPath
}

// PromptRenderResult holds the rendered text plus the version and rendered
// content SHA introduced by issue #1256 (1e).
//
// Version comes from the template's `version` frontmatter field — a human
// label that surfaces in dashboards and `gc analyze` output. SHA is the
// SHA-256 of the rendered text (after text/template substitution); two
// runs with the same Version but diverging SHAs reveal an unbumped
// template edit.
//
// Err is non-nil when the declared template could not be used as written:
// it could not be read (Text is empty) or it failed to parse or execute
// (Text is the raw body). The stderr warning and fallback Text are produced
// either way; Err only lets strict callers tell a fallback from a clean
// render. Warnings that leave the main render intact (shared fragment load
// failures, missing or failing inject fragments) do not set Err.
type PromptRenderResult struct {
	Text    string
	Version string
	SHA     string
	Err     error
}

// promptTemplateReadError marks a PromptRenderResult.Err as "the declared
// template could not be read", as opposed to a parse or execute failure of
// text that was read. Callers that fail on a broken template but keep the
// beacon-only fallback for a missing one (session resolution) tell them apart
// with errors.As.
type promptTemplateReadError struct{ err error }

func (e *promptTemplateReadError) Error() string { return e.err.Error() }
func (e *promptTemplateReadError) Unwrap() error { return e.err }

// renderPrompt reads a prompt template file and renders it with the given
// context. cityName is used internally by template functions (e.g. session)
// but not exposed as a template variable. sessionTemplate is the custom
// session naming template (empty = default). packDirs are the ordered
// pack directories; each may contain prompts/shared/ subdirectories
// loaded as cross-pack shared templates (lower priority than the
// sibling shared/ dir). injectFragments are named templates to append to
// the output after rendering. Returns empty string if templatePath is empty.
// A template path that cannot be read also returns empty, after a warning to
// stderr. On parse or execute error, logs a warning to stderr and returns the
// raw text (graceful fallback). Callers that must tell a fallback from a clean
// render, or a read failure from a parse or execute failure, use
// renderPromptWithMeta(...).Err.
//
//nolint:unparam // store seam kept for parity with renderPromptWithMeta; wrapper signature intentionally unchanged
func renderPrompt(fs fsys.FS, cityPath, cityName, templatePath string, ctx PromptContext, sessionTemplate string, stderr io.Writer, packDirs []string, injectFragments []string, store beads.Store) string {
	return renderPromptWithMeta(fs, cityPath, cityName, templatePath, ctx, sessionTemplate, stderr, packDirs, injectFragments, store).Text
}

// renderPromptWithMeta is renderPrompt's variant that additionally returns
// the template's frontmatter version and the SHA of the rendered output.
// Callers persisting prompt provenance (session metadata, WorkerOperation
// payloads) should use this entry point.
func renderPromptWithMeta(fs fsys.FS, cityPath, cityName, templatePath string, ctx PromptContext, sessionTemplate string, stderr io.Writer, packDirs []string, injectFragments []string, store beads.Store) PromptRenderResult {
	if templatePath == "" {
		return PromptRenderResult{}
	}
	sourcePath := promptTemplateSourcePath(cityPath, templatePath)
	data, err := fs.ReadFile(sourcePath)
	if err != nil {
		// A template path that cannot be read is not "no template": say so,
		// then keep the fallback (session resolution ships the beacon alone
		// and a non-strict `gc prime` serves the built-in default).
		if ctx.AgentName != "" {
			fmt.Fprintf(stderr, "gc: prompt_template %q for agent %q: %v\n", templatePath, ctx.AgentName, err) //nolint:errcheck // best-effort stderr
		} else {
			fmt.Fprintf(stderr, "gc: prompt_template %q: %v\n", templatePath, err) //nolint:errcheck // best-effort stderr
		}
		return PromptRenderResult{Err: &promptTemplateReadError{err: err}}
	}
	raw := string(data)
	fm, body := promptmeta.Parse(raw)

	// Canonical prompt templates use .template.md. Legacy .md.tmpl files
	// remain supported temporarily for compatibility; plain .md files skip
	// template execution but still strip frontmatter before hashing/returning.
	if !isPromptTemplatePath(templatePath) {
		return PromptRenderResult{
			Text:    body,
			Version: fm.Version,
			SHA:     promptmeta.SHA(body),
		}
	}

	// templateFirst (registered via promptFuncMap) needs to call tmpl.Lookup
	// at execute time. The closure captures &tmpl by reference so the func
	// observes the parsed template (with all fragments registered) rather
	// than nil at funcmap-construction time.
	var tmpl *template.Template
	tmpl = template.New("prompt").
		Funcs(promptFuncMap(cityName, sessionTemplate, store, func() *template.Template { return tmpl })).
		Option("missingkey=zero")

	// Load shared templates from pack dirs (lower priority).
	// Each pack directory may contain prompts/shared/ and/or
	// template-fragments/ subdirectories.
	loadedPackFragmentRoots := make(map[string]struct{}, len(packDirs)+1)
	for _, dir := range packDirs {
		cleanDir := filepath.Clean(dir)
		loadedPackFragmentRoots[cleanDir] = struct{}{}
		sharedDir := filepath.Join(dir, "prompts", "shared")
		loadSharedTemplates(fs, tmpl, sharedDir, stderr)
		// V2: template-fragments/ at pack level.
		fragDir := filepath.Join(dir, "template-fragments")
		loadSharedTemplates(fs, tmpl, fragDir, stderr)
	}
	if sourcePackRoot := promptSourcePackRoot(cityPath, sourcePath); sourcePackRoot != "" {
		if _, ok := loadedPackFragmentRoots[sourcePackRoot]; !ok {
			loadSharedTemplates(fs, tmpl, filepath.Join(sourcePackRoot, "prompts", "shared"), stderr)
			loadSharedTemplates(fs, tmpl, filepath.Join(sourcePackRoot, "template-fragments"), stderr)
		}
	}

	// Load shared templates from the city root itself. cfg.PackDirs is
	// populated only from imported packs, so a root city pack with no
	// [imports.*] blocks would otherwise silently ignore its own
	// prompts/shared/ and template-fragments/ directories. Loaded after
	// imported-pack fragments (so city-root wins on name collision with
	// imports) but before sibling shared/ and per-agent fragments below
	// (which keep their existing higher precedence).
	loadSharedTemplates(fs, tmpl, filepath.Join(cityPath, "prompts", "shared"), stderr)
	loadSharedTemplates(fs, tmpl, filepath.Join(cityPath, "template-fragments"), stderr)

	// Load shared templates from sibling shared/ directory (highest priority —
	// wins on name collision with cross-pack templates).
	sharedDir := filepath.Join(filepath.Dir(sourcePath), "shared")
	loadSharedTemplates(fs, tmpl, sharedDir, stderr)

	// V2: per-agent template-fragments/ (if the prompt lives in agents/<name>/).
	// Load from agents/<name>/template-fragments/ so per-agent fragments
	// are available alongside pack-level ones.
	agentFragDir := filepath.Join(filepath.Dir(sourcePath), "template-fragments")
	loadSharedTemplates(fs, tmpl, agentFragDir, stderr)

	// Parse main template last — its body becomes the "prompt" template.
	// Frontmatter is stripped before parsing so it doesn't appear in
	// rendered output.
	tmpl, err = tmpl.Parse(body)
	if err != nil {
		fmt.Fprintf(stderr, "gc: prompt template %q: %v\n", templatePath, err) //nolint:errcheck // best-effort stderr
		return PromptRenderResult{
			Text:    body,
			Version: fm.Version,
			SHA:     promptmeta.SHA(body),
			Err:     err,
		}
	}

	td := buildTemplateData(ctx)
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, td); err != nil {
		fmt.Fprintf(stderr, "gc: prompt template %q: %v\n", templatePath, err) //nolint:errcheck // best-effort stderr
		return PromptRenderResult{
			Text:    body,
			Version: fm.Version,
			SHA:     promptmeta.SHA(body),
			Err:     err,
		}
	}

	// Append injected fragments.
	for _, name := range injectFragments {
		frag := tmpl.Lookup(name)
		if frag == nil {
			fmt.Fprintf(stderr, "gc: inject_fragment %q: template not found\n", name) //nolint:errcheck // best-effort stderr
			continue
		}
		var fbuf bytes.Buffer
		if err := frag.Execute(&fbuf, td); err != nil {
			fmt.Fprintf(stderr, "gc: inject_fragment %q: %v\n", name, err) //nolint:errcheck // best-effort stderr
			continue
		}
		buf.WriteString("\n\n")
		buf.Write(fbuf.Bytes())
	}

	rendered := buf.String()
	return PromptRenderResult{
		Text:    rendered,
		Version: fm.Version,
		SHA:     promptmeta.SHA(rendered),
	}
}

func promptTemplateSourcePath(cityPath, templatePath string) string {
	if filepath.IsAbs(templatePath) {
		return templatePath
	}
	return filepath.Join(cityPath, templatePath)
}

func promptSourcePackRoot(cityPath, sourcePath string) string {
	cleanCityPath := filepath.Clean(cityPath)
	cleanSourcePath := filepath.Clean(sourcePath)
	agentDir := filepath.Dir(cleanSourcePath)
	agentsDir := filepath.Dir(agentDir)
	if filepath.Base(agentsDir) != "agents" {
		return ""
	}
	packRoot := filepath.Clean(filepath.Dir(agentsDir))
	if packRoot == cleanCityPath {
		return ""
	}
	return packRoot
}

func isCanonicalPromptTemplatePath(path string) bool {
	return strings.HasSuffix(path, canonicalPromptTemplateSuffix)
}

func isLegacyPromptTemplatePath(path string) bool {
	return strings.HasSuffix(path, legacyPromptTemplateSuffix)
}

func isPromptTemplatePath(path string) bool {
	return isCanonicalPromptTemplatePath(path) || isLegacyPromptTemplatePath(path)
}

func sharedTemplateFileNames(entries []os.DirEntry) []string {
	legacy := make([]string, 0, len(entries))
	canonical := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		switch name := e.Name(); {
		case isLegacyPromptTemplatePath(name):
			legacy = append(legacy, name)
		case isCanonicalPromptTemplatePath(name):
			canonical = append(canonical, name)
		}
	}
	sort.Strings(legacy)
	sort.Strings(canonical)
	return append(legacy, canonical...)
}

// loadSharedTemplates loads supported prompt-template files from a shared
// directory into the given template. Canonical .template.md files override
// legacy .md.tmpl files with the same definitions.
func loadSharedTemplates(fs fsys.FS, tmpl *template.Template, dir string, stderr io.Writer) {
	entries, err := fs.ReadDir(dir)
	if err != nil {
		return
	}
	for _, name := range sharedTemplateFileNames(entries) {
		if sdata, err := fs.ReadFile(filepath.Join(dir, name)); err == nil {
			if _, err := tmpl.Parse(string(sdata)); err != nil {
				fmt.Fprintf(stderr, "gc: shared template %q: %v\n", name, err) //nolint:errcheck // best-effort stderr
			}
		}
	}
}

// mergeFragmentLists combines global and per-agent fragment lists.
func mergeFragmentLists(global, perAgent []string) []string {
	if len(global) == 0 && len(perAgent) == 0 {
		return nil
	}
	merged := make([]string, 0, len(global)+len(perAgent))
	seen := make(map[string]struct{}, len(global)+len(perAgent))
	merged = append(merged, global...)
	for _, name := range global {
		seen[name] = struct{}{}
	}
	for _, name := range perAgent {
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		merged = append(merged, name)
	}
	return merged
}

// effectivePromptFragments applies the runtime fragment layering contract.
func effectivePromptFragments(global, inject, appendFragments, inherited, defaults []string) []string {
	fragments := mergeFragmentLists(global, inject)
	fragments = mergeFragmentLists(fragments, appendFragments)
	fragments = mergeFragmentLists(fragments, inherited)
	return mergeFragmentLists(fragments, defaults)
}

// buildTemplateData merges Env (lower priority) with SDK fields (higher
// priority) into a single map for template execution.
func buildTemplateData(ctx PromptContext) map[string]string {
	m := make(map[string]string, len(ctx.Env)+20)
	for k, v := range ctx.Env {
		m[k] = v
	}
	// SDK fields override Env.
	m["CityRoot"] = ctx.CityRoot
	m["AgentName"] = ctx.AgentName
	m["TemplateName"] = ctx.TemplateName
	m["BindingName"] = ctx.BindingName
	m["BindingPrefix"] = ctx.BindingPrefix
	m["RigName"] = ctx.RigName
	m["Rig"] = ctx.RigName // {{.Rig}} contract alias (config.go); matches work_dir/work_query rendering
	m["RigRoot"] = ctx.RigRoot
	m["WorkDir"] = ctx.WorkDir
	m["IssuePrefix"] = ctx.IssuePrefix
	m["Branch"] = ctx.Branch
	m["DefaultBranch"] = ctx.DefaultBranch
	m["WorkQuery"] = ctx.WorkQuery
	m["AssignedInProgressQuery"] = ctx.AssignedInProgressQuery
	m["AssignedReadyQuery"] = ctx.AssignedReadyQuery
	m["RoutedPoolQuery"] = ctx.RoutedPoolQuery
	m["SlingQuery"] = ctx.SlingQuery
	m["ProviderKey"] = ctx.ProviderKey
	m["ProviderDisplayName"] = ctx.ProviderDisplayName
	m["InstructionsFile"] = ctx.InstructionsFile
	m["ConfigDir"] = ctx.ConfigDir
	return m
}

// findRigPrefix returns the effective bead ID prefix for the named rig.
// Returns empty string if rigName is empty or not found.
func findRigPrefix(rigName string, rigs []config.Rig) string {
	for i := range rigs {
		if rigs[i].Name == rigName {
			return rigs[i].EffectivePrefix()
		}
	}
	return ""
}

// defaultBranchFor returns the default branch for the repo at dir.
// Returns "main" on any error (best-effort).
func defaultBranchFor(dir string) string {
	if dir == "" {
		return "main"
	}
	g := git.New(dir)
	branch, _ := g.DefaultBranch()
	return branch
}

// defaultBranchForRig returns the rig's recorded DefaultBranch when set,
// falling back to a runtime probe of dir. Use this in prompt/template
// rendering so polecats and the refinery target the rig's true mainline
// even when origin/HEAD is unset on the local clone.
func defaultBranchForRig(rigName string, rigs []config.Rig, dir string) string {
	if branch := recordedDefaultBranch(rigName, rigs); branch != "" {
		return branch
	}
	return defaultBranchFor(dir)
}

// recordedDefaultBranch returns the named rig's recorded DefaultBranch, or ""
// when the rig is unnamed, unknown, or records none.
func recordedDefaultBranch(rigName string, rigs []config.Rig) string {
	if rigName == "" {
		return ""
	}
	for i := range rigs {
		if rigs[i].Name == rigName {
			return rigs[i].EffectiveDefaultBranch()
		}
	}
	return ""
}

// promptFuncMap returns template functions available in prompt templates.
// sessionTemplate is the custom session naming template (empty = default).
// store is used by the "session" function to look up bead-derived session
// names; nil falls back to legacy naming. parentTmpl is a getter for the
// template being rendered; it is invoked at execute time (not at funcmap
// construction time) so functions can look up fragments parsed after the
// funcmap was wired.
func promptFuncMap(cityName, sessionTemplate string, store beads.Store, parentTmpl func() *template.Template) template.FuncMap {
	return template.FuncMap{
		"cmd": func() string {
			return filepath.Base(os.Args[0])
		},
		"session": func(agentName string) string {
			return lookupSessionNameOrLegacy(store, cityName, agentName, sessionTemplate)
		},
		"basename": func(qualifiedName string) string {
			_, name := config.ParseQualifiedName(qualifiedName)
			return name
		},
		// templateFirst executes the first registered template fragment whose
		// name matches one of the provided candidates, using `data` as the
		// template context. Returns "" when no candidate is registered (silent
		// fallback — pass a guaranteed-present "default" name last to enforce
		// a match). Empty candidate names are skipped.
		//
		// Typical use:
		//   {{ templateFirst . (printf "slash-note-%s" .ProviderKey) "slash-note-default" }}
		"templateFirst": func(data any, names ...string) (string, error) {
			t := parentTmpl()
			if t == nil {
				return "", nil
			}
			for _, name := range names {
				if name == "" {
					continue
				}
				frag := t.Lookup(name)
				if frag == nil {
					continue
				}
				var buf bytes.Buffer
				if err := frag.Execute(&buf, data); err != nil {
					return "", err
				}
				return buf.String(), nil
			}
			return "", nil
		},
	}
}

// providerInfoForAgent returns the resolved provider key and human-readable
// display name for an agent, without performing PATH lookups (which the full
// config.ResolveProvider performs and which are inappropriate for prompt
// rendering). Resolution chain: agent.Provider > workspace.Provider. Returns
// empty strings when no provider name is configured.
func providerInfoForAgent(a *config.Agent, ws *config.Workspace, cityProviders map[string]config.ProviderSpec) (key, displayName string) {
	if a == nil {
		return "", ""
	}
	name := a.Provider
	if name == "" && ws != nil {
		name = ws.Provider
	}
	if name == "" {
		return "", ""
	}
	return name, providerDisplayNameFor(name, cityProviders)
}

// instructionsFileForAgent returns the project-instructions filename the
// resolved provider expects (e.g. "CLAUDE.md", "AGENTS.md"). It mirrors the
// resolution chain used by providerInfoForAgent (agent.Provider >
// workspace.Provider) and looks the filename up via the same precedence as
// config.ResolveProvider (city providers > builtin spec > builtin family).
// Returns "AGENTS.md" — the same default config.resolveProvider uses — when no
// provider is configured or the resolved spec leaves InstructionsFile empty.
func instructionsFileForAgent(a *config.Agent, ws *config.Workspace, cityProviders map[string]config.ProviderSpec) string {
	const defaultInstructionsFile = "AGENTS.md"
	if a == nil {
		return defaultInstructionsFile
	}
	name := a.Provider
	if name == "" && ws != nil {
		name = ws.Provider
	}
	if name == "" {
		return defaultInstructionsFile
	}
	if spec, ok := cityProviders[name]; ok && spec.InstructionsFile != "" {
		return spec.InstructionsFile
	}
	if spec, ok := config.BuiltinProviders()[name]; ok && spec.InstructionsFile != "" {
		return spec.InstructionsFile
	}
	if family := config.BuiltinFamily(name, cityProviders); family != "" && family != name {
		if spec, ok := config.BuiltinProviders()[family]; ok && spec.InstructionsFile != "" {
			return spec.InstructionsFile
		}
	}
	return defaultInstructionsFile
}

// providerDisplayNameFor returns the human-readable name for a provider.
// Resolution: city providers (explicit DisplayName) > builtin spec for the
// raw name > builtin spec for the BuiltinFamily ancestor > the name itself.
func providerDisplayNameFor(name string, cityProviders map[string]config.ProviderSpec) string {
	if name == "" {
		return ""
	}
	if spec, ok := cityProviders[name]; ok && spec.DisplayName != "" {
		return spec.DisplayName
	}
	if spec, ok := config.BuiltinProviders()[name]; ok && spec.DisplayName != "" {
		return spec.DisplayName
	}
	if family := config.BuiltinFamily(name, cityProviders); family != "" && family != name {
		if spec, ok := config.BuiltinProviders()[family]; ok && spec.DisplayName != "" {
			return spec.DisplayName
		}
	}
	return name
}

// promptHookQuery keeps generated routing policy in the CLI rather than in
// provider-delivered prompts. Custom commands remain caller-owned and are
// expanded by the renderer as before. Runtime identity is resolved by gc hook,
// so a pool template must not be passed as an explicit agent argument.
func promptHookQuery(a *config.Agent, kind string) string {
	if a.WorkQuery != "" {
		return a.WorkQuery
	}
	return "gc hook query " + kind
}

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/workdir"
)

// The prime-hook identity guard (#5682). A provider daemon shared per config
// directory (Claude Code >= 2.1.246 runs one per CLAUDE_CONFIG_DIR) inherits
// its spawner's environment and hosts background sessions for every other
// session sharing that directory, so agent B's background session can run
// with agent A's full GC_* identity: A's role prompt, mail, handoff and nudge
// poller, plus a write of B's provider key into A's session bead. The one
// location signal that does not come from the process environment is the
// provider-attested `cwd` of the hook payload; this guard classifies both it
// and the directory gc pinned the environment to into an identity scope (a
// rig, the city, or none) and, on a positive mismatch, withholds every
// identity-bound effect of the hook before any of them runs.
//
// Healthy sessions cannot trip the guard: every managed launch pins GC_DIR to
// the session work directory (template_resolve.go, runtime.SyncWorkDirEnv)
// and starts the provider there, so the payload cwd and the environment
// directory agree, and one deterministic classifier cannot give the same
// directory two different scopes.

// primeHookScopeKind is the identity scope a directory belongs to.
type primeHookScopeKind string

const (
	primeHookScopeNone primeHookScopeKind = "none"
	primeHookScopeCity primeHookScopeKind = "city"
	primeHookScopeRig  primeHookScopeKind = "rig"
)

// primeHookScope is the identity scope primeHookDirScope classified a
// directory into. path is the normalized root the classification matched (a
// rig checkout, a rig worktree root, or the city directory) and is
// informational: identity equality is kind plus rig name, so a rig checkout
// and that rig's worktree are the same scope.
type primeHookScope struct {
	kind primeHookScopeKind
	rig  string
	path string
}

// sameIdentityScope reports whether two scopes name the same identity: the
// same city, or the same rig (whatever root each side matched).
func (s primeHookScope) sameIdentityScope(other primeHookScope) bool {
	return s.kind == other.kind && s.rig == other.rig
}

// describe renders the scope for the mismatch notice, without role names.
func (s primeHookScope) describe() string {
	switch s.kind {
	case primeHookScopeRig:
		return fmt.Sprintf("rig %q", s.rig)
	case primeHookScopeCity:
		return "the city directory"
	default:
		return "no city or rig"
	}
}

// primeHookDirScope classifies dir into an identity scope of the configured
// city: the longest rig checkout that holds it, a rig worktree root, the rig
// a .beads/redirect inside the city is bound to, the city itself, or none.
// cfg is only read; rig paths are resolved on a copy so the shared,
// memoized config is never mutated.
func primeHookDirScope(cfg *config.City, cityPath, dir string) primeHookScope {
	if cfg == nil || strings.TrimSpace(dir) == "" {
		return primeHookScope{kind: primeHookScopeNone}
	}
	rigs := slices.Clone(cfg.Rigs)
	resolveRigPaths(cityPath, rigs)
	if name, rigPath, found := findEnclosingRig(dir, rigs); found {
		return primeHookScope{kind: primeHookScopeRig, rig: name, path: normalizePathForCompare(rigPath)}
	}
	normalizedDir := normalizePathForCompare(dir)
	for _, root := range primeHookWorktreeRoots(cityPath) {
		for _, rig := range rigs {
			for _, name := range []string{rig.Name, agent.SanitizeQualifiedNameForSession(rig.Name)} {
				worktreeRoot := normalizePathForCompare(filepath.Join(root, name))
				if pathWithinScope(normalizedDir, worktreeRoot) {
					return primeHookScope{kind: primeHookScopeRig, rig: rig.Name, path: worktreeRoot}
				}
			}
		}
	}
	if rig, ok, _ := rigFromRedirectedBeadsDir(cfg, cityPath, dir); ok {
		return primeHookScope{kind: primeHookScopeRig, rig: rig.Name, path: normalizePathForCompare(rig.Path)}
	}
	if pathWithinScope(normalizedDir, normalizePathForCompare(cityPath)) {
		return primeHookScope{kind: primeHookScopeCity, path: normalizePathForCompare(cityPath)}
	}
	return primeHookScope{kind: primeHookScopeNone}
}

// primeHookWorktreeRoots lists the roots under which gc checks out rig
// worktrees for a city: the configured root (GC_WORKTREES_DIR and friends,
// see workdir.WorktreesRoot) and the in-city default.
func primeHookWorktreeRoots(cityPath string) []string {
	roots := []string{
		workdir.WorktreesRoot(cityPath),
		filepath.Join(cityPath, ".gc", "worktrees"),
	}
	slices.Sort(roots)
	return slices.Compact(roots)
}

// primeHookIdentityMismatch reports the scopes of the provider-attested hook
// cwd and of the environment's gc directory, and whether they disagree. It
// has no opinion (mismatch=false, both scopes none) when either side is
// empty or when the cwd classifies to no scope at all: a session legitimately
// started outside the city and its rigs must not be refused.
func primeHookIdentityMismatch(cfg *config.City, cityPath, hookCwd, selfDir string) (cwdScope, selfScope primeHookScope, mismatch bool) {
	if strings.TrimSpace(hookCwd) == "" || strings.TrimSpace(selfDir) == "" {
		return primeHookScope{kind: primeHookScopeNone}, primeHookScope{kind: primeHookScopeNone}, false
	}
	cwdScope = primeHookDirScope(cfg, cityPath, hookCwd)
	if cwdScope.kind == primeHookScopeNone {
		return cwdScope, primeHookScope{kind: primeHookScopeNone}, false
	}
	selfScope = primeHookDirScope(cfg, cityPath, selfDir)
	return cwdScope, selfScope, !cwdScope.sameIdentityScope(selfScope)
}

// primeHookSelfDir returns the directory gc pinned this environment to: the
// session work directory in GC_DIR, set by every managed launch and re-pinned
// by runtime.SyncWorkDirEnv whenever a WorkDir is set. An environment that
// predates or lost GC_DIR falls back to the rig checkout root gc pins for
// rig-scoped agents (GC_RIG_ROOT); both are written only by gc's own launch
// template, never by the user, so either one is a launch-attested self side.
// The process cwd is deliberately not consulted: it is not attested by
// anything, and in wrapped hook invocations it is not even the session's.
func primeHookSelfDir() string {
	if dir := strings.TrimSpace(os.Getenv("GC_DIR")); dir != "" {
		return dir
	}
	return strings.TrimSpace(os.Getenv("GC_RIG_ROOT"))
}

// checkPrimeHookIdentity refuses a managed prime hook whose payload cwd and
// inherited gc directory pin different identity scopes. It has no opinion —
// and the hook proceeds exactly as before — when the payload carries no cwd,
// when no launch-pinned directory is set, or when the city cannot be resolved
// or loaded. On refusal it returns a short notice for the hook output (the
// prompt is withheld) and writes one diagnostic line to stderr.
func checkPrimeHookIdentity(hookCwd, identity string, stderr io.Writer) (notice string, refused bool) {
	hookCwd = strings.TrimSpace(hookCwd)
	selfDir := primeHookSelfDir()
	if hookCwd == "" || selfDir == "" {
		return "", false
	}
	cityPath, err := resolveCity()
	if err != nil {
		return "", false
	}
	cfg, err := loadCityConfig(cityPath, io.Discard)
	if err != nil {
		return "", false
	}
	cwdScope, selfScope, mismatch := primeHookIdentityMismatch(cfg, cityPath, hookCwd, selfDir)
	if !mismatch {
		return "", false
	}
	identityLabel := identity
	if strings.TrimSpace(identityLabel) == "" {
		identityLabel = "the inherited environment identity"
	}
	fmt.Fprintf(stderr, "gc prime --hook: identity mismatch: the environment's gc directory %s is scoped to %s but the hook cwd %s is scoped to %s; withheld %s's prompt and session side effects\n", //nolint:errcheck // hook diagnostics are best effort.
		selfDir, selfScope.describe(), hookCwd, cwdScope.describe(), identityLabel)
	return primeHookIdentityNotice(identityLabel, selfDir, selfScope, hookCwd, cwdScope), true
}

// primeHookIdentityNotice renders the context block a refused hook emits
// instead of the prompt. It names the environment identity and its scope, the
// directory the provider actually started this session in and that
// directory's scope, and what gc did and did not do, so the model reading it
// cannot mistake itself for the environment identity. It contains no role
// names.
func primeHookIdentityNotice(identity, selfDir string, selfScope primeHookScope, hookCwd string, cwdScope primeHookScope) string {
	var b strings.Builder
	b.WriteString("gc prime --hook withheld this session's prime output: the inherited gc environment does not belong to the directory this session started in.\n\n")
	fmt.Fprintf(&b, "- Environment identity: %s (its gc directory %s is scoped to %s)\n", identity, selfDir, selfScope.describe())
	fmt.Fprintf(&b, "- This session's working directory: %s (scoped to %s)\n", hookCwd, cwdScope.describe())
	b.WriteString("- gc withheld that identity's instructions, mail, work assignments and session bookkeeping for this hook: no prompt, no provider session key, no nudge poller.\n")
	b.WriteString("- gc and bd commands run from this session would still act as that environment identity.\n")
	b.WriteString("- Tell the operator this session was started with another agent's GC_* environment (a shared provider daemon or a copied environment did it).\n")
	return b.String()
}

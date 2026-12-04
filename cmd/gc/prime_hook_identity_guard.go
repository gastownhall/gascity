package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/gastownhall/gascity/internal/config"
)

// primeHookScopeKind is where a directory sits relative to a city: in one of
// its rigs, elsewhere in the city, or outside both.
type primeHookScopeKind int

const (
	primeHookScopeNone primeHookScopeKind = iota
	primeHookScopeCity
	primeHookScopeRig
)

// primeHookScope is the scope a directory classifies into. rig names the rig
// when kind is primeHookScopeRig and is empty otherwise.
type primeHookScope struct {
	kind primeHookScopeKind
	rig  string
}

// String renders the scope for the mismatch notice and diagnostic.
func (s primeHookScope) String() string {
	switch s.kind {
	case primeHookScopeRig:
		return fmt.Sprintf("rig %q", s.rig)
	case primeHookScopeCity:
		return "the city outside its rigs"
	default:
		return "no city or rig"
	}
}

// primeHookDirScope classifies dir against cfg's rigs and cityPath. The first
// matching rule wins: the longest rig checkout holding dir, then the city
// itself, then none. Both sides are normalized with symlinks resolved, so one
// directory always classifies the same however it is spelled. cfg is not
// mutated: rig paths are resolved on a copy.
func primeHookDirScope(cfg *config.City, cityPath, dir string) primeHookScope {
	rigs := append([]config.Rig(nil), cfg.Rigs...)
	resolveRigPaths(cityPath, rigs)
	if name, _, ok := findEnclosingRig(dir, rigs); ok {
		return primeHookScope{kind: primeHookScopeRig, rig: name}
	}
	if pathWithinScope(normalizePathForCompare(dir), normalizePathForCompare(cityPath)) {
		return primeHookScope{kind: primeHookScopeCity}
	}
	return primeHookScope{kind: primeHookScopeNone}
}

// primeHookIdentityMismatch compares the scope of the provider-attested hook
// cwd with the scope of the environment identity's GC_DIR. It has no opinion
// (mismatch false) when either directory is empty or the cwd lies outside the
// city and its rigs.
func primeHookIdentityMismatch(cfg *config.City, cityPath, hookCwd, gcDir string) (cwdScope, selfScope primeHookScope, mismatch bool) {
	if strings.TrimSpace(hookCwd) == "" || strings.TrimSpace(gcDir) == "" {
		return primeHookScope{}, primeHookScope{}, false
	}
	cwdScope = primeHookDirScope(cfg, cityPath, hookCwd)
	if cwdScope.kind == primeHookScopeNone {
		return cwdScope, primeHookScope{}, false
	}
	selfScope = primeHookDirScope(cfg, cityPath, gcDir)
	return cwdScope, selfScope, cwdScope != selfScope
}

// checkPrimeHookIdentity decides whether a prime hook must withhold the
// environment identity's prompt and session side effects because the
// provider started this session in a directory of a different scope than the
// identity's GC_DIR. On refusal it returns the notice to emit in place of the
// prompt and writes one diagnostic line to stderr. Any failure to resolve or
// load the city leaves the hook unchanged.
func checkPrimeHookIdentity(hookCwd, identity string, stderr io.Writer) (notice string, refused bool) {
	hookCwd = strings.TrimSpace(hookCwd)
	gcDir := strings.TrimSpace(os.Getenv("GC_DIR"))
	if hookCwd == "" || gcDir == "" {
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
	cwdScope, selfScope, mismatch := primeHookIdentityMismatch(cfg, cityPath, hookCwd, gcDir)
	if !mismatch {
		return "", false
	}
	fmt.Fprintf(stderr, "gc prime --hook: identity mismatch: GC_DIR %s is in %s but the hook cwd %s is in %s; withheld %s's prompt and session side effects\n", //nolint:errcheck // best-effort hook diagnostics
		gcDir, selfScope, hookCwd, cwdScope, primeHookIdentityLabel(identity))
	return primeHookIdentityNotice(identity, gcDir, selfScope, hookCwd, cwdScope), true
}

// primeHookIdentityLabel names the environment identity, or says it has none.
func primeHookIdentityLabel(identity string) string {
	if identity = strings.TrimSpace(identity); identity != "" {
		return identity
	}
	return "this environment's identity"
}

// primeHookIdentityNotice is the hook context emitted in place of the prompt
// when the hook cwd and the environment identity disagree on scope.
func primeHookIdentityNotice(identity, gcDir string, selfScope primeHookScope, hookCwd string, cwdScope primeHookScope) string {
	label := primeHookIdentityLabel(identity)
	var b strings.Builder
	b.WriteString("Gas City identity mismatch: this session was not primed.\n\n")
	fmt.Fprintf(&b, "- The Gas City environment of this process belongs to %s, whose GC_DIR %s is in %s.\n", label, gcDir, selfScope)
	fmt.Fprintf(&b, "- The provider started this session in %s, which is in %s.\n", hookCwd, cwdScope)
	fmt.Fprintf(&b, "- Gas City withheld %s's instructions, mail, work and session bookkeeping from this session.\n", label)
	fmt.Fprintf(&b, "- `gc` and `bd` commands run here would act as %s.\n", label)
	b.WriteString("- Tell the operator that this session was launched with another agent's GC_* environment.\n")
	return b.String()
}

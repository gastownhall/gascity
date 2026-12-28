package main

import (
	"slices"
	"strings"
	"sync"

	"github.com/gastownhall/gascity/internal/bdflags"
)

// bdGuardVerbs are the bd commands gc bd's exact-ID write guard
// (bdMutationWriteIDs) and work-record close gate (workRecordCloseTargets)
// judge. bd also runs them under an alias (close's done, heartbeat's hb) and
// after leading global flags (`--json close <id>`), so both checks read the
// argv through bdGuardArgv, never by args[0] alone.
var bdGuardVerbs = map[string]bool{"update": true, "close": true, "reopen": true, "delete": true, "heartbeat": true}

// bdGuardArgv returns argv as the guard and the gate read it: the canonical
// verb first, then everything after the verb as given. Leading global flags
// (and their values) are dropped; they name no bead. An argv whose verb is
// not one of bdGuardVerbs, or cannot be decided, is returned unchanged.
//
// With inv (the pinned inventory the bd about to run matches), the verb is
// the one inv.Resolve finds, as the split gate resolves it. Without one, or
// for an argv inv cannot parse, the verb is the first argument after the
// known global flags (bdRelocatedClassVerb), mapped through the newest pinned
// inventory's alias table (bdGuardAliases).
func bdGuardArgv(args []string, inv *bdflags.Inventory) []string {
	if len(args) == 0 || bdGuardVerbs[args[0]] {
		return args
	}
	verb, rest, ok := bdRelocatedClassVerb(args)
	if inv != nil {
		if res, err := inv.Resolve(args); err == nil {
			top, _, _ := strings.Cut(res.Path, " ")
			if !bdGuardVerbs[top] {
				return args
			}
			if !ok || (verb != top && !slices.Contains(inv.Command(top).Aliases, verb)) {
				// bd resolves a guarded verb gc's scan cannot locate (a flag
				// gc does not know comes first): find it from the resolution.
				if i := bdGuardVerbIndex(args, top, inv.Command(top).Aliases); i >= 0 {
					return append([]string{top}, args[i+1:]...)
				}
				return args
			}
			return append([]string{top}, rest...)
		}
	}
	if !ok {
		return args
	}
	canonical := verb
	if target, aliased := bdGuardAliases()[verb]; aliased {
		canonical = target
	}
	if !bdGuardVerbs[canonical] {
		return args
	}
	return append([]string{canonical}, rest...)
}

// bdGuardVerbIndex returns the index of the first argument before -- that
// is verb or one of its aliases, or -1.
func bdGuardVerbIndex(args []string, verb string, aliases []string) int {
	for i, a := range args {
		if a == "--" {
			return -1
		}
		if a == verb || slices.Contains(aliases, a) {
			return i
		}
	}
	return -1
}

var bdGuardAliasesOnce = sync.OnceValue(func() map[string]string {
	out := map[string]string{}
	invs := bdflags.Inventories() // sorted by name, so the newest OSS build is last
	for i := len(invs) - 1; i >= 0; i-- {
		if invs[i].Enterprise() {
			continue
		}
		for alias, target := range invs[i].Aliases() {
			if !strings.Contains(alias, " ") {
				out[alias] = target
			}
		}
		break
	}
	return out
})

// bdGuardAliases is the newest pinned OSS inventory's top-level alias table
// (alias → command), the fallback bdGuardArgv maps an alias through.
func bdGuardAliases() map[string]string { return bdGuardAliasesOnce() }

package main

import (
	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/config"
)

// bdFlagGuardVerbs are the bd commands whose flag values gc bd's flag guards
// judge: the dropped --set-metadata pair (mistypedMetadataPairRefusal) and the
// --assignee shape (bdAssigneeShapeRefusal) on update, the rig-qualified
// metadata value (bdRigQualifiedMetadataRefusal) on create and update.
var bdFlagGuardVerbs = map[string]bool{"create": true, "update": true}

// bdFlagGuardFlags are the flags those guards read a value from.
var bdFlagGuardFlags = []string{"--assignee", "--set-metadata", "--metadata"}

// bdFlagGuardReadings returns the argvs gc bd's flag guards read for bdArgs.
// bd's command parses its flags wherever they are written, before the verb
// too (cobra removes only the command word), so the guards read the argv as
// bd does, through the reading the write guard uses (bdGuardArgv):
//
//   - bdArgs itself, which each guard reads after the verb it splits off;
//   - with the inventory of the bd about to run, and an argv it parses, the
//     flags and positionals its resolution of bdArgs gives the command
//     (bdFlagGuardResolvedArgv), when that command is one of
//     bdFlagGuardVerbs: the inventory decides;
//   - otherwise every fallback reading of bdArgs that lands on one of
//     bdFlagGuardVerbs (bdGuardFallbackReadings): a flag gc does not know is
//     read both ways.
//
// A guard refuses when it refuses any of them.
func bdFlagGuardReadings(bdArgs []string, inventory func() (*bdflags.Inventory, error)) [][]string {
	readings := [][]string{bdArgs}
	fallbacks := bdGuardFallbackReadings(bdArgs, bdFlagGuardVerbs)
	if len(fallbacks) == 0 || (len(bdArgs) > 0 && bdFlagGuardVerbFirst(bdArgs[0])) {
		// gc's reading finds no create or update, either way a flag gc does
		// not know is read, and every pinned build's lookup places the verb
		// as gc's tables do; or argv names the verb first, so every flag of
		// the command comes after it, where each guard reads it. Either way
		// the argv as written is all there is to read, and the inventory is
		// not resolved.
		return readings
	}
	if inventory != nil {
		if inv, err := inventory(); err == nil && inv != nil {
			if res, err := inv.Resolve(bdArgs); err == nil {
				if argv := bdFlagGuardResolvedArgv(res); argv != nil {
					readings = append(readings, argv)
				}
				return readings
			}
		}
	}
	return append(readings, fallbacks...)
}

// bdFlagGuardVerbFirst reports whether an argv's first word is a command the
// flag guards judge (create, its alias new, or update).
func bdFlagGuardVerbFirst(word string) bool {
	return word == "new" || bdFlagGuardVerbs[word]
}

// bdFlagGuardResolvedArgv is an inventory's resolution of an argv as the flag
// guards read it: the command, each value it gives a flag in
// bdFlagGuardFlags inline, then -- and its positionals. It is nil when the
// command is not one of bdFlagGuardVerbs, or bd prints help instead.
func bdFlagGuardResolvedArgv(res bdflags.Resolved) []string {
	if !bdFlagGuardVerbs[res.Path] || res.Help || res.DisableFlagParsing {
		return nil
	}
	out := []string{res.Path}
	for _, name := range bdFlagGuardFlags {
		for _, value := range res.Flags[name] {
			out = append(out, name+"="+value)
		}
	}
	out = append(out, "--")
	return append(out, res.Positionals...)
}

// bdFlagGuardRefusal runs gc bd's flag guards on every reading of bdArgs
// (bdFlagGuardReadings) and returns the first refusal.
func bdFlagGuardRefusal(cfg *config.City, scopeRoot string, bdArgs []string, inventory func() (*bdflags.Inventory, error)) (string, bool) {
	for _, argv := range bdFlagGuardReadings(bdArgs, inventory) {
		if msg, refused := mistypedMetadataPairRefusal(argv); refused {
			return msg, true
		}
		if msg, refused := bdAssigneeShapeRefusal(argv); refused {
			return msg, true
		}
		if msg, refused := bdRigQualifiedMetadataRefusal(cfg, scopeRoot, argv); refused {
			return msg, true
		}
	}
	return "", false
}

package main

import (
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/bdflags"
)

// bdAssigneeShapeRefusal reports whether a `gc bd update` invocation carries
// a structurally-invalid, non-empty --assignee value: one with an empty rig
// or role segment (e.g. "cairn/", "/pm", "a//b"). Such a value is invisible
// to both tiers of standard discovery -- exact --assignee=<role> matching
// and --unassigned matching -- so a bead written with it becomes silently
// unreachable by every agent. See crn-23jqc (the 2026-08-15 cairn incident
// this guard defends against) for the root-cause writer bug.
//
// Deliberately narrower than a full value validator: "" is the documented
// idiom for clearing an assignee and must keep working, so only a
// non-empty-but-malformed value is refused.
//
// Scoped to the "update" subcommand -- the only write path a caller uses to
// set --assignee on an existing bead through this seam. Runs before both the
// by-ID class route and the bdMutationWriteIDs ambiguity check, so that a
// city which relocates a graph class binding cannot serve the write in
// process and slip past the guard. That ordering means an unknown flag can
// still reach this scan: the unknown-flag arm is therefore deliberately
// conservative -- it never consumes a following token, so it cannot
// misattribute one flag's value to another. Genuinely ambiguous argv still
// fails closed downstream in bdMutationWriteIDs.
func bdAssigneeShapeRefusal(args []string) (string, bool) {
	// Find the verb with the shared splitter, not args[0]: bd accepts global
	// flags before the subcommand (`--actor bob update <id> ...`, `-C <dir>
	// update ...`), and keying off args[0] reads a global's value as the verb,
	// silently no-opping this guard. The sibling refusals at this seam
	// (bd_mistyped_metadata.go) resolve the verb the same way.
	verb, verbArgs := bdflags.SplitGlobalFlags(args)
	if verb != "update" {
		return "", false
	}
	valueFlags := bdSubcmdValueFlags("update")
	boolFlags := bdSubcmdBoolFlags("update")

	positional := false
	for i := 0; i < len(verbArgs); i++ {
		arg := verbArgs[i]
		if positional {
			continue
		}
		if arg == "--" {
			positional = true
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		// A single-dash token of several letters is shorthand letters, as
		// pflag reads it: -acairn/ and -qa=cairn/ set -a to "cairn/", and
		// -qa takes the next argument; -assignee sets -a to "ssignee". It
		// consumes nothing, as the unknown-flag arm below.
		if bdIsShortCluster(arg) {
			short, _ := bdReadShortFlags(arg, valueFlags, boolFlags)
			for _, f := range short {
				value := f.value
				if f.valueNext {
					if i+1 >= len(verbArgs) {
						continue
					}
					value = verbArgs[i+1]
				}
				if f.short == "-a" {
					if msg, bad := bdAssigneeShapeInvalid(value); bad {
						return msg, true
					}
				}
			}
			continue
		}
		// --flag=value form: value is embedded, no next-arg consumed.
		if eq := strings.Index(arg, "="); eq >= 0 {
			if flagName := arg[:eq]; flagName == "--assignee" || flagName == "-a" {
				if msg, bad := bdAssigneeShapeInvalid(arg[eq+1:]); bad {
					return msg, true
				}
			}
			continue
		}
		flagName := strings.TrimLeft(arg, "-")
		longForm := "--" + flagName
		shortForm := "-" + flagName // only meaningful when flagName is 1 char
		isAssignee := longForm == "--assignee" || (len(flagName) == 1 && shortForm == "-a")

		if valueFlags[longForm] || (len(flagName) == 1 && valueFlags[shortForm]) {
			// Known value-consuming flag: its value is the next argument.
			if isAssignee && i+1 < len(verbArgs) {
				if msg, bad := bdAssigneeShapeInvalid(verbArgs[i+1]); bad {
					return msg, true
				}
			}
			i++
			continue
		}
		if boolFlags[longForm] || (len(flagName) == 1 && boolFlags[shortForm]) {
			// Known boolean flag (e.g. --claim): no value to inspect.
			continue
		}
		// Unknown flag shape: deliberately consume nothing, so a following
		// token is still examined as a flag rather than swallowed as this
		// flag's value. bdMutationWriteIDs fails closed on the ambiguity
		// downstream.
	}
	return "", false
}

// bdAssigneeShapeInvalid reports whether value is non-empty and contains an
// empty rig or role segment (leading slash, trailing slash, or a doubled
// slash). Empty is always valid -- it is the documented clear idiom.
func bdAssigneeShapeInvalid(value string) (string, bool) {
	if value == "" {
		return "", false
	}
	if !strings.HasPrefix(value, "/") && !strings.HasSuffix(value, "/") && !strings.Contains(value, "//") {
		return "", false
	}
	return fmt.Sprintf("gc bd: refusing --assignee=%q: %q has an empty rig or role segment\n(a \"<rig>/\" value is invisible to both --assignee and --unassigned\ndiscovery; see crn-23jqc)\n", value, value), true
}

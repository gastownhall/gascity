package main

import (
	"strconv"
	"strings"
)

// bdCreateDefaultPriorityVerbs are the bd subcommands that file one bead from
// argv and take -p/--priority: create, its alias new, and quick capture q.
var bdCreateDefaultPriorityVerbs = map[string]bool{
	"create": true,
	"new":    true,
	"q":      true,
}

// bdCreateDefaultPriorityArgs returns bdArgs with "--priority <n>" inserted
// directly after the verb when priority is set, the verb is a single-bead
// create, and the verb's arguments give no priority of their own. It reports
// whether it inserted. The input slice is never modified.
//
// bd hard-codes the default priority of an unranked bead and offers no
// config key or environment variable for it, so a city that wants another
// default sets [beads] create_default_priority and the passthrough supplies
// the flag.
//
// The scan is conservative, because a miss costs only bd's own default while
// a wrong insert would override a priority the caller gave:
//   - A verb hidden behind an unrecognized root flag is not located, and
//     nothing is inserted.
//   - -p, --priority and --priority=<v> give a priority, and so does any
//     single-dash argument containing p (-p3, or a short-flag cluster).
//   - --file, -f and --graph file their beads from a document that sets its
//     own priorities, and bd rejects single-issue flags beside --graph; any
//     single-dash argument containing f (-fx.md, a cluster) counts as -f.
//   - Arguments after "--" are positional and are not read.
func bdCreateDefaultPriorityArgs(bdArgs []string, priority *int) ([]string, bool) {
	if priority == nil {
		return bdArgs, false
	}
	verb, verbArgs, ok := bdRelocatedClassVerb(bdArgs)
	if !ok || !bdCreateDefaultPriorityVerbs[verb] {
		return bdArgs, false
	}
	for _, arg := range verbArgs {
		if arg == "--" {
			break
		}
		if bdCreateArgGivesPriority(arg) || bdCreateArgReadsFile(arg) {
			return bdArgs, false
		}
	}
	at := len(bdArgs) - len(verbArgs)
	out := make([]string, 0, len(bdArgs)+2)
	out = append(out, bdArgs[:at]...)
	out = append(out, "--priority", strconv.Itoa(*priority))
	out = append(out, bdArgs[at:]...)
	return out, true
}

// bdCreateArgGivesPriority reports whether one argument of a create states a
// priority.
func bdCreateArgGivesPriority(arg string) bool {
	if arg == "--priority" || strings.HasPrefix(arg, "--priority=") {
		return true
	}
	return !strings.HasPrefix(arg, "--") && strings.HasPrefix(arg, "-") && strings.ContainsRune(arg, 'p')
}

// bdCreateArgReadsFile reports whether one argument of a create files its
// beads from a document (--file, -f) or a graph (--graph).
func bdCreateArgReadsFile(arg string) bool {
	switch {
	case arg == "--file", strings.HasPrefix(arg, "--file="),
		arg == "--graph", strings.HasPrefix(arg, "--graph="):
		return true
	}
	return !strings.HasPrefix(arg, "--") && strings.HasPrefix(arg, "-") && strings.ContainsRune(arg, 'f')
}

package main

import (
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/bdflags"
)

// From bd 1.5.0-rc.2, a positional operand of the form //NAME/ID on bd's
// qualified verbs names a bead in another bd service, NAME, rather than in
// the store bd would otherwise open (beads cmd/bd/qualified.go,
// planQualified), after -- too and with BEADS_DIR set. The root persistent
// -R/--remote flag names another bd service for the whole command. gc bd acts
// on the city's own store, so on every city (single-store, split, any other
// mode) it refuses both before anything reads an id or runs bd.

// bdQualifiedOperandPaths are the command paths whose positional operands
// planQualified reads as //NAME/ID references. Aliases resolve to these paths
// through the inventory (show's view, close's done, bdp get's show, bdp
// update's patch). planQualified reads positional operands only, never a
// flag value.
var bdQualifiedOperandPaths = map[string]bool{
	"show": true, "update": true, "close": true, "delete": true,
	"bdp get": true, "bdp revisions": true, "bdp put": true, "bdp update": true, "bdp delete": true,
}

// bdQualifiedFallbackVerbs and bdQualifiedFallbackBdpVerbs are the qualified
// verbs and their aliases, for the argv scan used when no pinned inventory
// matches the bd being run.
var (
	bdQualifiedFallbackVerbs    = map[string]bool{"show": true, "view": true, "update": true, "close": true, "done": true, "delete": true}
	bdQualifiedFallbackBdpVerbs = map[string]bool{"get": true, "show": true, "revisions": true, "put": true, "update": true, "patch": true, "delete": true}
)

// bdQualifiedOperandRefusalMsg is what gc bd prints when it refuses a
// qualified operand.
const bdQualifiedOperandRefusalMsg = "gc bd: refused: `//NAME/ID` names a bead in another bd service, outside this city's store. Nothing was written."

// bdRemoteFlagRefusalMsg is what gc bd prints when it refuses the root
// -R/--remote flag.
const bdRemoteFlagRefusalMsg = "gc bd: refused: -R/--remote names another bd service, outside this city's store. Nothing was written."

// bdOtherServiceRefusal reports whether gc bd must refuse bdArgs because they
// name another bd service: a //NAME/ID operand of a qualified verb, or the
// root -R/--remote flag in any form. inventory returns the pinned inventory
// the bd about to run matches (the split guard's resolver); it is consulted
// only when some argument starts with //, or could spell -R/--remote.
//
// With an inventory that parses the argv, the argv is resolved exactly as
// that bd's cobra tree would:
//   - only the positional operands (including those after --) of a
//     qualified path count, so a flag value such as `close --reason //x`
//     never does;
//   - --remote is refused when the flag the resolved command reads is the
//     root persistent -R/--remote (however it was spelled: -R x, -Rx, -R=x,
//     -qR x, --remote=x, before or after the verb), and not when the command
//     declares its own --remote (dolt push, dolt pull, init, sync).
//
// Without an inventory (no pinned tree matches the binary, which a
// single-store city allows), or when the inventory cannot parse the argv,
// gc uses conservative argv scans (bdQualifiedFallbackScan,
// bdRemoteFlagFallbackScan). Either way bd would reject such an argv, but gc's
// own guards read ids from it first, so it is refused here rather than
// passed on.
//
// The id-valued flags (bdIDValueFlags) name a bead too, and gc's judges
// read their values as ids, so a value that starts with // or - is refused,
// in either the separate or the =value form.
//
// On a split city (split true) with an inventory, a //-prefixed operand in
// any bead-id position of an allowlisted command is refused here too
// (bdSplitQualifiedIDOperand), before the by-id door reads an id; the split
// gate (resolveBdSplitCommand) refuses it again.
func bdOtherServiceRefusal(bdArgs []string, split bool, inventory func() (*bdflags.Inventory, error)) (string, bool) {
	args, _ := stripGCOwnFlags(bdArgs)
	if !slices.ContainsFunc(args, isQualifiedOperand) && !bdMayNameRemoteFlag(args) && !bdIDValueFlagFallbackScan(args) {
		return "", false
	}
	var inv *bdflags.Inventory
	if inventory != nil {
		if got, err := inventory(); err == nil {
			inv = got
		}
	}
	var res bdflags.Resolved
	err := errBdUninventoried
	if inv != nil {
		res, err = inv.Resolve(args)
	}
	if err != nil {
		if bdRemoteFlagFallbackScan(args) {
			return bdRemoteFlagRefusalMsg, true
		}
		if bdQualifiedFallbackScan(args) || bdIDValueFlagFallbackScan(args) {
			return bdQualifiedOperandRefusalMsg, true
		}
		return "", false
	}
	for _, long := range bdIDValueFlags {
		if slices.ContainsFunc(res.Flags[long], bdNotABeadID) {
			return bdQualifiedOperandRefusalMsg, true
		}
	}
	if _, set := res.Flags["--remote"]; set && bdRemoteFlagIsRoot(inv, res.Path) {
		return bdRemoteFlagRefusalMsg, true
	}
	if bdQualifiedOperandPaths[res.Path] && slices.ContainsFunc(res.Positionals, isQualifiedOperand) {
		return bdQualifiedOperandRefusalMsg, true
	}
	if split && bdSplitQualifiedIDOperand(res.Path, res.Positionals) {
		return bdQualifiedOperandRefusalMsg, true
	}
	return "", false
}

// bdQualifiedFallbackScan refuses, without an inventory, any argument that
// starts with // and follows a qualified verb or alias anywhere in argv (for
// the bdp verbs, one that follows "bdp"): an operand, a flag value, or after
// --. It does not try to find the verb, so a flag whose value it cannot
// skip never hides one.
func bdQualifiedFallbackScan(args []string) bool {
	verb, bdp := false, false
	for _, a := range args {
		if verb && isQualifiedOperand(a) {
			return true
		}
		switch {
		case bdQualifiedFallbackVerbs[a]:
			verb = true
		case bdp && bdQualifiedFallbackBdpVerbs[a]:
			verb = true
		case a == "bdp":
			bdp = true
		}
	}
	return false
}

// bdRemoteFlagToken reports whether one argument, before --, can spell the
// root -R/--remote: --remote, --remote=x, or a single-dash token with R
// before any = (-R, -Rx, -R=x, -qR, -qRx, -vR=x).
func bdRemoteFlagToken(a string) bool {
	if a == "--remote" || strings.HasPrefix(a, "--remote=") {
		return true
	}
	if len(a) < 2 || a[0] != '-' || a[1] == '-' {
		return false
	}
	shorts, _, _ := strings.Cut(a[1:], "=")
	return strings.ContainsRune(shorts, 'R')
}

// bdMayNameRemoteFlag reports whether any argument before -- has the shape
// of -R/--remote.
func bdMayNameRemoteFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if bdRemoteFlagToken(a) {
			return true
		}
	}
	return false
}

// bdRemoteFlagFallbackScan refuses, without an inventory, any argument before
// -- with the shape of -R/--remote. Over-refusing is safe: a value that only
// looks like a cluster with R is refused too. A long --remote is allowed only
// on a command that declares its own --remote in some pinned bd
// (bdLocalRemotePaths), as dolt push does.
func bdRemoteFlagFallbackScan(args []string) bool {
	verb, rest := bdflags.SplitGlobalFlags(args)
	sub, _ := bdflags.SplitGlobalFlags(rest)
	local := bdLocalRemotePaths()
	ownRemote := local[verb] || local[verb+" "+sub]
	for _, a := range args {
		if a == "--" {
			return false
		}
		if !bdRemoteFlagToken(a) {
			continue
		}
		if ownRemote && (a == "--remote" || strings.HasPrefix(a, "--remote=")) {
			continue
		}
		return true
	}
	return false
}

// bdLocalRemotePaths are the command paths that declare their own --remote
// in any pinned inventory.
func bdLocalRemotePaths() map[string]bool {
	out := map[string]bool{}
	for _, inv := range bdflags.Inventories() {
		for _, c := range inv.Commands {
			for _, f := range c.Local {
				if f.Name == "remote" {
					out[c.Path] = true
				}
			}
		}
	}
	return out
}

// bdRemoteFlagIsRoot reports whether the --remote that path reads is bd's
// root persistent -R/--remote: the nearest declaration wins (the command's
// own flags, then each ancestor's persistent flags), as in cobra.
func bdRemoteFlagIsRoot(inv *bdflags.Inventory, path string) bool {
	declares := func(flags []bdflags.InventoryFlag) bool {
		return slices.ContainsFunc(flags, func(f bdflags.InventoryFlag) bool { return f.Name == "remote" })
	}
	for p, first := path, true; ; first = false {
		if c := inv.Command(p); c != nil && ((first && declares(c.Local)) || declares(c.Persistent)) {
			return p == ""
		}
		if p == "" {
			return false
		}
		if i := strings.LastIndex(p, " "); i >= 0 {
			p = p[:i]
		} else {
			p = ""
		}
	}
}

func isQualifiedOperand(arg string) bool { return strings.HasPrefix(arg, "//") }

// bdNotABeadID reports whether s, given where a bead id goes, cannot be one:
// a bead id never starts with // or -.
func bdNotABeadID(s string) bool { return isQualifiedOperand(s) || strings.HasPrefix(s, "-") }

// bdIDValueFlags are the flags whose value is a bead id that gc's guards and
// judges read (show --id, duplicate --of, supersede --with, create and update
// --parent, create --blocks).
var bdIDValueFlags = []string{"--id", "--of", "--with", "--parent", "--blocks"}

// bdIDValueFlagFallbackScan refuses, without a parse, an id-valued flag
// before -- whose value (=value, or the next argument) is not a bead id.
func bdIDValueFlagFallbackScan(args []string) bool {
	for i, a := range args {
		if a == "--" {
			return false
		}
		name, value, inline := strings.Cut(a, "=")
		if !slices.Contains(bdIDValueFlags, name) {
			continue
		}
		if !inline {
			if i+1 >= len(args) {
				continue
			}
			value = args[i+1]
		}
		if bdNotABeadID(value) {
			return true
		}
	}
	return false
}

// bdIDSelectorUnsafe reports whether id would not be read by bd as a plain
// local id when passed positionally: it contains / or @ (a qualified or
// pinned reference), or starts with - (a flag).
func bdIDSelectorUnsafe(id string) bool {
	return strings.HasPrefix(id, "-") || strings.ContainsAny(id, "/@")
}

// bdIDOperands says which positional operands of a split-city allowlisted
// command are bead ids.
type bdIDOperands int

const (
	bdIDOperandsAll        bdIDOperands = iota + 1 // every operand
	bdIDOperandsFirst                              // the first; the rest are text, a name or a value
	bdIDOperandsAllButLast                         // all but the last, which is a label list
)

// bdSplitIDOperandPaths are the split-city allowlisted paths with bead-id
// operands (from each command's bd usage line), and which. A bead id never
// starts with //, so a //-prefixed operand in an id position is refused on a
// split city whatever the verb. Free text (a title, a query, comment text) and
// flag values are never read. TestBdSplitIDOperandPathsCoverTheAllowlist
// holds every allowlisted path to a decision: here, or in
// bdSplitNoIDOperandPaths.
var bdSplitIDOperandPaths = map[string]bdIDOperands{
	"show": bdIDOperandsAll, "close": bdIDOperandsAll, "reopen": bdIDOperandsAll,
	"delete": bdIDOperandsAll, "update": bdIDOperandsAll, "defer": bdIDOperandsAll,
	"undefer": bdIDOperandsAll, "unclaim": bdIDOperandsAll, "reclaim": bdIDOperandsAll,
	"link": bdIDOperandsAll, "dep add": bdIDOperandsAll, "dep remove": bdIDOperandsAll,
	"dep relate": bdIDOperandsAll, "dep unrelate": bdIDOperandsAll, "dep list": bdIDOperandsAll,
	"mol burn": bdIDOperandsAll,

	"children": bdIDOperandsFirst, "comments": bdIDOperandsFirst, "comments list": bdIDOperandsFirst,
	"comments add": bdIDOperandsFirst, "comment": bdIDOperandsFirst, "note": bdIDOperandsFirst,
	"state": bdIDOperandsFirst, "state list": bdIDOperandsFirst, "set-state": bdIDOperandsFirst,
	"label list": bdIDOperandsFirst, "label propagate": bdIDOperandsFirst, "tag": bdIDOperandsFirst,
	"dep tree": bdIDOperandsFirst, "history": bdIDOperandsFirst, "graph": bdIDOperandsFirst,
	"mol current": bdIDOperandsFirst, "mol show": bdIDOperandsFirst, "mol progress": bdIDOperandsFirst,
	"mol wisp": bdIDOperandsFirst, "mol wisp create": bdIDOperandsFirst,
	"gate resolve": bdIDOperandsFirst, "assign": bdIDOperandsFirst, "priority": bdIDOperandsFirst,
	"heartbeat": bdIDOperandsFirst, "promote": bdIDOperandsFirst, "duplicate": bdIDOperandsFirst,
	"supersede": bdIDOperandsFirst,

	"label add": bdIDOperandsAllButLast, "label remove": bdIDOperandsAllButLast,
}

// bdSplitNoIDOperandPaths are the split-city allowlisted paths with no
// bead-id operand: none at all, or free text, a formula, a key, a file or
// SQL.
var bdSplitNoIDOperandPaths = []string{
	"list", "ready", "search", "query", "count", "blocked", "stale", "status", "statuses",
	"types", "where", "info", "context", "version", "help", "human", "prime", "export",
	"label list-all", "dep cycles", "formula list", "formula show", "gate list", "gate create",
	"gate check", "config get", "config list", "config show", "config set", "config unset",
	"backup status", "backup sync", "backup init", "dolt status", "dolt show", "dolt start",
	"dolt stop", "dolt push", "dolt commit", "purge", "prune", "mol wisp gc", "init", "create",
	"q", "import", "batch", "sql", "cook",
}

// bdSplitQualifiedIDOperand reports whether an id position of path's
// positionals holds a //-prefixed operand.
func bdSplitQualifiedIDOperand(path string, positionals []string) bool {
	ids := positionals
	switch bdSplitIDOperandPaths[path] {
	case bdIDOperandsAll:
	case bdIDOperandsFirst:
		ids = positionals[:min(1, len(positionals))]
	case bdIDOperandsAllButLast:
		ids = positionals[:max(0, len(positionals)-1)]
	default:
		return false
	}
	return slices.ContainsFunc(ids, isQualifiedOperand)
}

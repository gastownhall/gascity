package main

import (
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/bdflags"
)

// From bd 1.5.0-rc.2, a positional operand of the form //NAME/ID on bd's
// qualified verbs names a bead in the user's personal named remote NAME, not
// in the store bd would otherwise open (beads cmd/bd/qualified.go,
// planQualified). bd does this after --, and with BEADS_DIR set. gc bd acts
// on the city's own store, so on every city (single-store, split, any other
// mode) it refuses such an operand before anything reads or runs bd.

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
const bdQualifiedOperandRefusalMsg = "gc bd: refused: `//NAME/ID` names a bead in another bd service, outside this city's store; run bd directly to use a named remote. Nothing was written."

// bdQualifiedOperandRefusal reports whether gc bd must refuse bdArgs because
// a qualified verb has a //NAME/ID operand. inventory returns the pinned
// inventory the bd about to run matches (the split guard's resolver); it is
// consulted only when some argument starts with //.
//
// With an inventory, the argv is resolved exactly as that bd's cobra tree
// would, so only the positional operands (including those after --) of a
// qualified path count, and a flag value such as `close --reason //x` never
// does. An argv that inventory cannot parse is left to bd, which rejects it
// while parsing flags, before it reads any operand.
//
// Without an inventory (no pinned tree matches the binary, which a
// single-store city allows), gc falls back to a conservative scan: the verb
// is the first argument that is not a flag or a known global flag's value;
// if it is a qualified verb or alias (for bdp, the next such argument is a
// qualified bdp verb or alias), any later argument that starts with // is
// refused, whether an operand, a flag value, or after --.
//
// On a split city (split true) with an inventory, a //-prefixed operand in
// any bead-id position of an allowlisted command is refused here too
// (bdSplitQualifiedIDOperand), before the by-id door reads an id; the split
// gate (resolveBdSplitCommand) refuses it again.
func bdQualifiedOperandRefusal(bdArgs []string, split bool, inventory func() (*bdflags.Inventory, error)) (string, bool) {
	args, _ := stripGCOwnFlags(bdArgs)
	if !slices.ContainsFunc(args, isQualifiedOperand) {
		return "", false
	}
	var inv *bdflags.Inventory
	if inventory != nil {
		if got, err := inventory(); err == nil {
			inv = got
		}
	}
	if inv == nil {
		if bdQualifiedFallbackScan(args) {
			return bdQualifiedOperandRefusalMsg, true
		}
		return "", false
	}
	res, err := inv.Resolve(args)
	if err != nil {
		return "", false
	}
	if bdQualifiedOperandPaths[res.Path] && slices.ContainsFunc(res.Positionals, isQualifiedOperand) {
		return bdQualifiedOperandRefusalMsg, true
	}
	if split && bdSplitQualifiedIDOperand(res.Path, res.Positionals) {
		return bdQualifiedOperandRefusalMsg, true
	}
	return "", false
}

// bdQualifiedFallbackScan is the no-inventory scan bdQualifiedOperandRefusal
// documents.
func bdQualifiedFallbackScan(args []string) bool {
	verb, rest := bdflags.SplitGlobalFlags(args)
	switch {
	case bdQualifiedFallbackVerbs[verb]:
	case verb == "bdp":
		var sub string
		sub, rest = bdflags.SplitGlobalFlags(rest)
		if !bdQualifiedFallbackBdpVerbs[sub] {
			return false
		}
	default:
		return false
	}
	return slices.ContainsFunc(rest, isQualifiedOperand)
}

func isQualifiedOperand(arg string) bool { return strings.HasPrefix(arg, "//") }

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

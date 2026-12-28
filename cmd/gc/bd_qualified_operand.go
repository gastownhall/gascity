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
// name another bd store, workspace or service: a //NAME/ID operand of a
// qualified verb, or one of bd's root store flags (bdStoreFlags: -R/--remote,
// -C/--directory, --db, --database, --scope, --global) in any form.
// inventory returns the pinned inventory the bd about to run matches (the
// split guard's resolver); it is consulted only when some argument starts
// with //, could spell a store flag, or is an id-valued flag's suspect value.
// Only the incoming argv is checked, never flags gc adds when it runs bd.
//
// With an inventory that parses the argv, the argv is resolved exactly as
// that bd's cobra tree would:
//   - only the positional operands (including those after --) of a
//     qualified path count, so a flag value such as `close --reason //x`
//     never does;
//   - a store flag is refused when the flag the resolved command reads is
//     bd's root persistent one (however it was spelled: -C dir, -Cdir,
//     -C=dir, -qC dir, --db=x, --global=true, before or after the verb), and
//     not when the command declares its own flag of that name (dolt push's
//     --remote, setup's --global, db-proxy-child's --database); --scope is
//     refused wherever it is declared, bdp's included;
//   - connect, disconnect and remote (every subcommand) are refused: they
//     change where the city's store lives, which the city's configuration
//     manages (bdConnectionVerbs).
//
// Without an inventory (no pinned tree matches the binary, which a
// single-store city allows), or when the inventory cannot parse the argv,
// gc uses conservative argv scans (bdQualifiedFallbackScan,
// bdStoreFlagFallbackScan, bdIDValueFlagFallbackScan). Either way bd would reject such an argv, but gc's
// own guards read ids from it first, so it is refused here rather than
// passed on.
//
// The id-valued flags (bdIDValueFlags) name a bead too, and gc's judges
// read their values as ids, so a value (or, for a list such as --deps, an
// entry) that starts with // or - is refused, in either the separate or the
// =value form.
//
// On a split city (split true), an operand that starts with // or - in any
// bead-id position of an allowlisted command is refused here too
// (bdSplitQualifiedIDOperand), before the by-id door or a judge reads an id;
// without an inventory that parses the argv, any argument after -- that
// starts with // or - is. The split gate (resolveBdSplitCommand) refuses it
// again.
func bdOtherServiceRefusal(bdArgs []string, split bool, inventory func() (*bdflags.Inventory, error)) (string, bool) {
	args, _ := stripGCOwnFlags(bdArgs)
	if verb, _ := bdflags.SplitGlobalFlags(args); bdConnectionVerbs[verb] {
		return bdConnectionVerbRefusalMsg(verb), true
	}
	splitSuspect := split && slices.ContainsFunc(bdArgsAfterTerminator(args), bdNotABeadID)
	if !slices.ContainsFunc(args, isQualifiedOperand) && !bdMayNameStoreFlag(args) && !bdIDValueFlagFallbackScan(args) && !splitSuspect {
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
		if msg, refused := bdStoreFlagFallbackScan(args); refused {
			return msg, true
		}
		if bdQualifiedFallbackScan(args) || bdIDValueFlagFallbackScan(args) || splitSuspect {
			return bdQualifiedOperandRefusalMsg, true
		}
		return "", false
	}
	if verb, ok := bdConnectionVerbOf(inv, args); ok {
		return bdConnectionVerbRefusalMsg(verb), true
	}
	for _, long := range bdIDValueFlags {
		for _, v := range res.Flags[long] {
			if bdIDValueRefused(long, v) {
				return bdQualifiedOperandRefusalMsg, true
			}
		}
	}
	for _, f := range bdStoreFlags {
		if _, set := res.Flags["--"+f.long]; set && (f.anyCommand || bdRootFlag(inv, res.Path, f.long)) {
			return bdStoreFlagRefusalMsg(f), true
		}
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

// bdConnectionVerbs are the bd commands that change where a workspace's
// store lives (connect, disconnect, and remote with every subcommand). The
// city's configuration manages that, so gc bd refuses them on every city.
var bdConnectionVerbs = map[string]bool{"connect": true, "disconnect": true, "remote": true}

// bdConnectionVerbRefusalMsg is what gc bd prints when it refuses verb.
func bdConnectionVerbRefusalMsg(verb string) string {
	return "gc bd: refused: `" + verb + "` changes where this city's store lives, which the city's configuration manages. Nothing was written."
}

// bdConnectionVerbOf returns the connection verb argv runs, if any: the
// resolved path's first word with an inventory that parses argv, else the
// first argument that is not a flag or a known global flag's value.
func bdConnectionVerbOf(inv *bdflags.Inventory, args []string) (string, bool) {
	verb, _ := bdflags.SplitGlobalFlags(args)
	if inv != nil {
		if res, err := inv.Resolve(args); err == nil {
			verb, _, _ = strings.Cut(res.Path, " ")
		}
	}
	return verb, bdConnectionVerbs[verb]
}

// bdStoreFlag is one of bd's root flags that selects another bd store,
// workspace or service for the command.
type bdStoreFlag struct {
	long  string // the long name, without dashes
	short byte   // the shorthand, or 0
	label string // how the refusal names it
	// anyCommand refuses the flag wherever it is declared, not only as bd's
	// root flag: bdp's persistent --scope names the BDP service bdp talks to.
	anyCommand bool
}

// bdStoreFlags are bd's root store-, workspace- and service-selecting
// flags. gc bd always works on the city's own store, so each is refused on
// every city in every spelling, unless the resolved command declares its own
// flag of that name (bdRootFlag: dolt push/pull, init and sync's --remote,
// setup's --global, db-proxy-child's --database). --scope is refused on any
// command, bdp's included.
var bdStoreFlags = []bdStoreFlag{
	{long: "remote", short: 'R', label: "-R/--remote"},
	{long: "directory", short: 'C', label: "-C/--directory"},
	{long: "db", label: "--db"},
	{long: "database", label: "--database"},
	{long: "scope", label: "--scope", anyCommand: true},
	{long: "global", label: "--global"},
}

// bdStoreFlagRefusalMsg is what gc bd prints when it refuses f.
func bdStoreFlagRefusalMsg(f bdStoreFlag) string {
	if f.long == "remote" {
		return bdRemoteFlagRefusalMsg
	}
	return "gc bd: refused: " + f.label + " selects another bd store or workspace; gc bd always works on the city's own store (use `gc bd --rig <rig>` to pick a scope). Nothing was written."
}

// bdStoreFlagToken returns the store flag one argument, before --, can
// spell: --name, --name=x, or a single-dash token whose shorthands (before
// any =) include the flag's shorthand (-C, -Cdir, -C=dir, -qC, -vR=x).
func bdStoreFlagToken(a string) (bdStoreFlag, bool) {
	if strings.HasPrefix(a, "--") {
		name, _, _ := strings.Cut(a[2:], "=")
		for _, f := range bdStoreFlags {
			if name == f.long {
				return f, true
			}
		}
		return bdStoreFlag{}, false
	}
	if len(a) < 2 || a[0] != '-' {
		return bdStoreFlag{}, false
	}
	shorts, _, _ := strings.Cut(a[1:], "=")
	for _, f := range bdStoreFlags {
		if f.short != 0 && strings.IndexByte(shorts, f.short) >= 0 {
			return f, true
		}
	}
	return bdStoreFlag{}, false
}

// bdMayNameStoreFlag reports whether any argument before -- has the shape
// of a store flag.
func bdMayNameStoreFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if _, ok := bdStoreFlagToken(a); ok {
			return true
		}
	}
	return false
}

// bdStoreFlagFallbackScan refuses, without an inventory, any argument before
// -- with the shape of a store flag. Over-refusing is safe: a value that only
// looks like a short-flag cluster with C or R is refused too. A long flag is
// allowed only on a command that declares its own flag of that name in some
// pinned bd (bdLocalFlagPaths), as dolt push does --remote; --scope never is.
func bdStoreFlagFallbackScan(args []string) (string, bool) {
	verb, rest := bdflags.SplitGlobalFlags(args)
	sub, _ := bdflags.SplitGlobalFlags(rest)
	for _, a := range args {
		if a == "--" {
			return "", false
		}
		f, ok := bdStoreFlagToken(a)
		if !ok {
			continue
		}
		if strings.HasPrefix(a, "--") && !f.anyCommand {
			local := bdLocalFlagPaths(f.long)
			if local[verb] || local[verb+" "+sub] {
				continue
			}
		}
		return bdStoreFlagRefusalMsg(f), true
	}
	return "", false
}

// bdLocalFlagPaths are the command paths that declare their own flag name
// (locally, or as a non-root persistent flag) in any pinned inventory.
func bdLocalFlagPaths(name string) map[string]bool {
	out := map[string]bool{}
	for _, inv := range bdflags.Inventories() {
		for _, c := range inv.Commands {
			for _, f := range c.Local {
				if f.Name == name {
					out[c.Path] = true
				}
			}
			if c.Path == "" {
				continue
			}
			for _, f := range c.Persistent {
				if f.Name == name {
					out[c.Path] = true
				}
			}
		}
	}
	return out
}

// bdRootFlag reports whether the flag name that path reads is bd's root
// persistent flag: the nearest declaration wins (the command's own flags,
// then each ancestor's persistent flags), as in cobra.
func bdRootFlag(inv *bdflags.Inventory, path, name string) bool {
	declares := func(flags []bdflags.InventoryFlag) bool {
		return slices.ContainsFunc(flags, func(f bdflags.InventoryFlag) bool { return f.Name == name })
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

// bdArgsAfterTerminator returns the arguments after the first --.
func bdArgsAfterTerminator(args []string) []string {
	if i := slices.Index(args, "--"); i >= 0 {
		return args[i+1:]
	}
	return nil
}

func isQualifiedOperand(arg string) bool { return strings.HasPrefix(arg, "//") }

// bdNotABeadID reports whether s, given where a bead id goes, cannot be one:
// a bead id never starts with // or -.
func bdNotABeadID(s string) bool { return isQualifiedOperand(s) || strings.HasPrefix(s, "-") }

// bdIDValueFlags are every flag, in any pinned bd, whose value names a bead
// (a list of them, comma-separated, counts entry by entry): show --id,
// duplicate --of, supersede --with, --parent and its list alias
// --filter-parent, --blocks, dep add --blocked-by and --depends-on, create
// --waits-for and --event-target, ready --mol, mol pour --attach,
// provenance record --issue, audit record --issue-id, and the tracker syncs'
// --issues. create --deps is bdDepsFlag.
var bdIDValueFlags = []string{
	"--id", "--of", "--with", "--parent", "--filter-parent", "--blocks",
	"--blocked-by", "--depends-on", "--waits-for", "--event-target", "--mol",
	"--attach", "--issue", "--issue-id", "--issues", bdDepsFlag,
}

// bdDepsFlag is create's --deps: comma-separated `type:id` or bare `id`
// entries.
const bdDepsFlag = "--deps"

// bdIDValueRefused reports whether the value given to the id-valued flag
// name holds an entry that is not a bead id: the whole value, each
// comma-separated entry, and for --deps each entry's id after `type:`.
func bdIDValueRefused(name, value string) bool {
	if bdNotABeadID(value) {
		return true
	}
	for _, entry := range strings.Split(value, ",") {
		entry = strings.TrimSpace(entry)
		if bdNotABeadID(entry) {
			return true
		}
		if name == bdDepsFlag {
			if _, id, typed := strings.Cut(entry, ":"); typed && bdNotABeadID(strings.TrimSpace(id)) {
				return true
			}
		}
	}
	return false
}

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
		if bdIDValueRefused(name, value) {
			return true
		}
	}
	return false
}

// bdIDSelectorUnsafe reports whether id would not be read by bd as a plain
// local id when passed positionally: it contains / or @ (a qualified or
// pinned reference), or starts with - (a flag).
//
// beads.IsBdIDSelector states the same rule at the store layer; switch to it
// once both are on one branch.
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
// positionals holds an operand that is not a bead id: one that starts with //
// or -.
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
	// A positional that starts with - arrives only after --; neither it nor
	// a // operand is ever a bead id.
	return slices.ContainsFunc(ids, bdNotABeadID)
}

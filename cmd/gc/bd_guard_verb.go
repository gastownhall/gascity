package main

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gastownhall/gascity/internal/bdflags"
)

// bdGuardVerbs are the bd commands gc bd's exact-ID write guard
// (bdMutationWriteIDs) and work-record close gate (workRecordCloseTargets)
// judge. bd also runs them under an alias (close's done, heartbeat's hb), after
// leading global flags (`--json close <id>`), and with the command's own flags
// written before the verb (`--status closed update <id>`: cobra removes only
// the command word and the command parses every other argument). So both
// checks read the argv through bdGuardArgv, never by args[0] alone.
var bdGuardVerbs = map[string]bool{"update": true, "close": true, "reopen": true, "delete": true, "heartbeat": true}

// bdCloseReasonFlags are close's reason flags. With none of them set, bd's
// `done` takes its last positional as the close reason when it has two or
// more (resolveCloseReasons, every pinned build).
var bdCloseReasonFlags = []string{"--reason", "-r", "--reason-file", "--resolution", "--message", "-m", "--comment"}

// bdRootFlagSet is how cobra classifies a root flag while it looks the
// command up: a bool (takes no value) or any other flag (takes the next
// argument). A flag in neither set is unknown at that point.
type bdRootFlagSet struct {
	bools, values map[string]bool
}

// bdRootFlagsOf returns inv's root flags, or gc's global flag tables (which
// equal every pinned root's: TestBdGlobalFlagTablesMatchEveryPinnedRoot) when
// inv is nil. cobra adds a command's default -h/--help flag only after the
// lookup (cobra v1.10.2 execute calls InitDefaultHelpFlag after Find), so
// during it -h and --help are flags cobra does not know, which take the next
// argument: they are counted as value flags here, and the dumped default help
// flag (bdIsCobraDefaultHelpFlag) is not a bool. bd defines -V/--version on
// its root itself, so those stay bools.
func bdRootFlagsOf(inv *bdflags.Inventory) bdRootFlagSet {
	set := bdRootFlagSet{bools: map[string]bool{}, values: map[string]bool{"--help": true, "-h": true}}
	add := func(name, short string, isBool bool) {
		dst := set.values
		if isBool {
			dst = set.bools
		}
		dst["--"+name] = true
		if short != "" {
			dst["-"+short] = true
		}
	}
	if inv == nil {
		for f := range bdflags.GlobalBoolFlags() {
			if f != "-h" && f != "--help" {
				set.bools[f] = true
			}
		}
		for f := range bdflags.GlobalValueFlags() {
			set.values[f] = true
		}
		return set
	}
	if root := inv.Command(""); root != nil {
		for _, f := range append(slices.Clone(root.Local), root.Persistent...) {
			if bdIsCobraDefaultHelpFlag(f) {
				continue
			}
			add(f.Name, f.Shorthand, !f.TakesValue())
		}
	}
	return set
}

// bdIsCobraDefaultHelpFlag reports whether f is the -h/--help flag cobra adds
// to a command by default (named help, shorthand h, a bool, usage "help for
// ..."), which does not exist yet while cobra looks the command up.
func bdIsCobraDefaultHelpFlag(f bdflags.InventoryFlag) bool {
	return f.Name == "help" && f.Shorthand == "h" && !f.TakesValue() && strings.HasPrefix(f.Usage, "help for ")
}

// bdGuardHelpBeforeVerb reports whether an argument before the command word
// sets -h/--help inline (--help=true): bd then prints the command's help and
// runs nothing. An argument the lookup reads as another flag's value
// (`--reason --help=true`) sets nothing.
func bdGuardHelpBeforeVerb(pre []string, flags bdRootFlagSet, unknownTakesNone bool) bool {
	for j := 0; j < len(pre); j++ {
		a := pre[j]
		if j+1 < len(pre) && bdLookupTakesValue(a, flags, unknownTakesNone) {
			j++ // a's value
			continue
		}
		name, value, inline := strings.Cut(a, "=")
		if inline && (name == "--help" || name == "-h") {
			if on, err := strconv.ParseBool(value); err == nil && on {
				return true
			}
		}
	}
	return false
}

// bdLookupTakesValue reports whether cobra's lookup rule (stripFlags) reads
// the argument after a as a's value: a long flag without = that is not a
// known bool, and a two-character short flag without = that is not a known
// bool (an unknown flag counts as taking one, unless unknownTakesNone).
func bdLookupTakesValue(a string, flags bdRootFlagSet, unknownTakesNone bool) bool {
	if a == "--" || !strings.HasPrefix(a, "-") || strings.Contains(a, "=") {
		return false
	}
	if !strings.HasPrefix(a, "--") && len(a) != 2 {
		return false // a shorthand cluster takes nothing in the lookup
	}
	return !flags.bools[a] && (flags.values[a] || !unknownTakesNone)
}

// bdCobraVerbIndex returns the index of the argument cobra reads as the
// command word, by its lookup rule (stripFlags): -- ends the lookup; a flag
// takes the next argument when bdLookupTakesValue says so; every other flag
// takes none; an empty argument is skipped. It returns -1 when no argument is
// the command word.
func bdCobraVerbIndex(args []string, flags bdRootFlagSet, unknownTakesNone bool) int {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return -1
		case a == "":
			continue
		case !strings.HasPrefix(a, "-"):
			return i
		case bdLookupTakesValue(a, flags, unknownTakesNone):
			if i+2 >= len(args) {
				return -1 // cobra stops: nothing can follow the value
			}
			i++
		}
	}
	return -1
}

// bdGuardDropsPreVerb reports whether an argument before the command word
// names no bead and no flag of the command: a known root flag (with its value,
// via the caller), an all-bool shorthand cluster (-qv), or an empty argument.
func bdGuardDropsPreVerb(a string, flags bdRootFlagSet) bool {
	if a == "" {
		return true
	}
	name, _, _ := strings.Cut(a, "=")
	if flags.bools[name] || flags.values[name] {
		return true
	}
	if !strings.HasPrefix(a, "--") && len(a) > 2 && !strings.Contains(a, "=") {
		for _, c := range a[1:] {
			if !flags.bools["-"+string(c)] {
				return false
			}
		}
		return true
	}
	return false
}

// bdGuardArgvAt builds the guard's argv for the command word at index i:
// the canonical verb, then every other argument in order, with the known
// root flags (and their values), all-bool shorthand clusters and empty
// arguments before the verb dropped. An argument the lookup reads as a
// flag's value goes with that flag, kept or dropped, whatever it looks like
// (`--reason ""`, `--reason --json`). A `done` with no reason flag and two or
// more positionals drops its last positional, which bd reads as the reason.
func bdGuardArgvAt(args []string, i int, canonical string, flags bdRootFlagSet, unknownTakesNone bool) []string {
	out := []string{canonical}
	for j := 0; j < i; j++ {
		a := args[j]
		takesValue := j+1 < i && bdLookupTakesValue(a, flags, unknownTakesNone)
		if bdGuardDropsPreVerb(a, flags) {
			if takesValue {
				j++ // the flag's value
			}
			continue
		}
		out = append(out, a)
		if takesValue {
			j++
			out = append(out, args[j]) // the kept flag's value
		}
	}
	out = append(out, args[i+1:]...)
	if args[i] == "done" {
		out = bdGuardDoneReason(out)
	}
	return out
}

// bdGuardDoneReason drops the close reason `done` takes from its last
// positional (resolveCloseReasons): only when no reason flag is set to a
// non-empty value and at least two positionals are given. The last
// positional is the reason even when it is empty (`done A B ""` closes A and
// B), so empty positionals count. An argv the close scan cannot read is left
// as it is; the write guard refuses it.
func bdGuardDoneReason(closeArgv []string) []string {
	rest := closeArgv[1:]
	valueFlags := bdSubcmdValueFlags("close")
	var idx []int
	for k := 0; k < len(rest); k++ {
		a := rest[k]
		if a == "--" {
			for m := k + 1; m < len(rest); m++ {
				idx = append(idx, m)
			}
			break
		}
		if !strings.HasPrefix(a, "-") {
			idx = append(idx, k) // an empty positional counts: bd takes args[len(args)-1]
			continue
		}
		name, value, inline := strings.Cut(a, "=")
		if slices.Contains(bdCloseReasonFlags, name) {
			if inline {
				if value != "" {
					return closeArgv
				}
				continue
			}
			if k+1 < len(rest) && rest[k+1] != "" {
				return closeArgv
			}
			k++
			continue
		}
		if !inline && valueFlags[a] {
			k++
		}
	}
	if len(idx) < 2 {
		return closeArgv
	}
	last := idx[len(idx)-1]
	out := append([]string{closeArgv[0]}, rest[:last]...)
	return append(out, rest[last+1:]...)
}

// bdGuardArgv returns argv as the guard and the gate read it: the canonical
// verb first, then the arguments bd's command parses (bdGuardArgvAt). It
// returns nil when bd does not run one of bdGuardVerbs.
//
// With inv (the pinned inventory the bd about to run matches) and an argv it
// parses, inv's resolution decides, as in the split gate, and the command word
// is found by cobra's lookup rule with inv's root flags. Otherwise gc reads the
// argv with cobra's rule and gc's global flag tables, and an alias through the
// union of every pinned inventory's aliases (bdGuardAliases). A flag gc does
// not know is read both ways (taking the next argument and taking none): if
// either reading lands on a guarded verb, that reading is used with the flag
// kept, so the verb's own scan refuses an argv it cannot read.
func bdGuardArgv(args []string, inv *bdflags.Inventory) []string {
	if len(args) == 0 {
		return nil
	}
	if inv != nil {
		if res, err := inv.Resolve(args); err == nil {
			if !bdGuardVerbs[res.Path] || res.Help {
				return nil // bd runs no guarded command (or prints its help)
			}
			flags := bdRootFlagsOf(inv)
			i := bdCobraVerbIndex(args, flags, false)
			if i < 0 || (args[i] != res.Path && !slices.Contains(inv.Command(res.Path).Aliases, args[i])) {
				return nil
			}
			return bdGuardArgvAt(args, i, res.Path, flags, false)
		}
	}
	flags := bdRootFlagsOf(nil)
	for _, unknownTakesNone := range []bool{false, true} {
		i := bdCobraVerbIndex(args, flags, unknownTakesNone)
		if i < 0 {
			continue
		}
		canonical := args[i]
		if target, aliased := bdGuardAliases()[canonical]; aliased {
			canonical = target
		}
		if bdGuardVerbs[canonical] {
			if bdGuardHelpBeforeVerb(args[:i], flags, unknownTakesNone) {
				return nil
			}
			return bdGuardArgvAt(args, i, canonical, flags, unknownTakesNone)
		}
	}
	return nil
}

var bdGuardAliasesOnce = sync.OnceValue(func() map[string]string {
	out := map[string]string{}
	for _, inv := range bdflags.Inventories() {
		for alias, target := range inv.Aliases() {
			if !strings.Contains(alias, " ") {
				out[alias] = target
			}
		}
	}
	return out
})

// bdGuardAliases is the union of every pinned inventory's top-level alias
// table (alias → command), the table bdGuardArgv maps an alias through
// without an inventory.
func bdGuardAliases() map[string]string { return bdGuardAliasesOnce() }

// bdGuardArgsFor is the guard's argv for the argv bd runs, in doBd: the
// pinned inventory is consulted (and its verdict decides) only when argv is
// not already the canonical form and gc's own reading finds a guarded verb.
func bdGuardArgsFor(bdArgs []string, inventory func() (*bdflags.Inventory, error)) []string {
	fallback := bdGuardArgv(bdArgs, nil)
	if fallback == nil || (len(bdArgs) > 0 && bdGuardVerbs[bdArgs[0]] && bdArgs[0] == fallback[0]) {
		return fallback
	}
	if inventory != nil {
		if inv, err := inventory(); err == nil && inv != nil {
			return bdGuardArgv(bdArgs, inv)
		}
	}
	return fallback
}

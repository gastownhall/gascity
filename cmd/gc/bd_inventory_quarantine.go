package main

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/bdflags"
)

// The quarantine: what gc bd refuses on a bd build admitted by an operator
// override (bd_inventory_override.go). It is computed at every admission from
// the binary's current walk verdict, judged under this gc's trust policy
// (the pinned-subset rule's failures, bdflags.SubsetFailure), and never read
// from the override file, whose reasons are for display only. So a gc that
// forwards more commands (a new trust policy, so a new walk) refuses a
// changed command it has just started forwarding.
//
// What it holds, by the rule a failure broke:
//
//   - identity (I1), by the check that failed (SubsetFailure.Kind): a
//     command that no longer answers as itself (usage, probe, unproven), its
//     whole subtree, and, for a child of a command whose subcommands gc bd
//     forwards, that whole parent (a word under it may now reach another
//     command); a probe's spelling is mapped to its command first. A word
//     listed twice (duplicate), the pinned command the word names there
//     (SubsetFailure.Word), and the whole parent when gc bd forwards its
//     subcommands. I2 (root) adds nothing: a bare gc bd is refused by the
//     admission's root check. A help gc cannot read as cobra's (shape),
//     a failure with no kind, or one this gc does not know (a verdict recorded before failures carried it), quarantines
//     its parent's whole subtree, which fails closed.
//   - forwarding-parent words: the whole forwarding parent.
//   - pinned flags (S5): a changed head (value name, shorthand, a
//     no-value default's rendering, type), a missing or a newly deprecated
//     flag, that flag of that command: only an argv that names it reads it
//     differently. A changed default (or one gc cannot read) the command
//     itself, since every argv that omits the flag gets the new default;
//     when the flag is persistent there or inherited, with every command
//     below it, which inherits it too. For a flag block gc cannot read,
//     every pinned flag of that block (hidden ones included); for a command
//     whose help gc did not read, the whole command.
//   - route-node flags (S6′): that flag name, wherever an argv carries it.
//   - flag reuse (S7): that flag of that command; a pinned hidden flag now
//     shown with another default, the command, as for S5.
//
// A flag failure is kept at the flag only when the rule recorded a head
// change, a removal, a new deprecation or a reused shorthand
// (SubsetFailure.Change, bdFlagOnlyChange); a default change, an unreadable
// or ambiguous default, and a missing or unknown change (a verdict recorded
// before failures carried one included) quarantine the command, which
// fails closed.
//   - tripwire: nothing (a new command or flag cannot be forwarded anyway).
//   - any rule this gc does not know: the whole command, so a later rule
//     fails closed.
//
// Enforcement runs on the argv as gc's pflag-equivalent parser reads it
// against the pinned inventory (bdflags.ParseArgs over Inventory.FlagSpecs),
// so every spelling is covered: --name, --name=value, a shorthand alone,
// inside a run (-qx), with its value attached (-xVALUE) or after "="
// (-x=value). Tokens after "--" are positionals. A quarantined flag is
// refused in every spelling of the pinned flag it names: by its long name
// and by its pinned shorthand.

// bdQuarantineEntry is one quarantined element: why, in a few words, and the
// failures behind it.
type bdQuarantineEntry struct {
	why     string
	details []string
}

// bdQuarantine is an override admission's quarantine. The zero value (and
// nil) quarantines nothing.
type bdQuarantine struct {
	// paths are quarantined with their whole subtree.
	paths map[string]*bdQuarantineEntry
	// commands are quarantined alone: their subcommands stay forwarded.
	commands map[string]*bdQuarantineEntry
	// flags are (path, flag) pairs: flag is "--name" or "-x".
	flags map[string]map[string]*bdQuarantineEntry
	// names are flag names refused wherever an argv carries them.
	names map[string]*bdQuarantineEntry
}

// newBdQuarantine computes the quarantine from the pinned-subset rule's
// failures for a binary judged against inv, under this gc's allowlist.
func newBdQuarantine(inv *bdflags.Inventory, failures []bdflags.SubsetFailure) *bdQuarantine {
	q := &bdQuarantine{paths: map[string]*bdQuarantineEntry{}, commands: map[string]*bdQuarantineEntry{}, flags: map[string]map[string]*bdQuarantineEntry{}, names: map[string]*bdQuarantineEntry{}}
	_, parents := inv.RouteSets(bdSplitAllowlistPaths())
	forwarding := map[string]bool{}
	for _, p := range parents {
		forwarding[p] = true
	}
	aliases := inv.Aliases()
	pinned := bdPinnedBuildLabel(inv)
	add := func(m map[string]*bdQuarantineEntry, key, why, detail string) {
		e := m[key]
		if e == nil {
			e = &bdQuarantineEntry{why: why}
			m[key] = e
		}
		if !slices.Contains(e.details, detail) {
			e.details = append(e.details, detail)
		}
	}
	addPath := func(path, why, detail string) { add(q.paths, path, why, detail) }
	// addDefault quarantines the command whose flag's default changed: alone
	// for a flag of its own, with its subtree for one it passes down
	// (persistent there) or inherits.
	addDefault := func(f bdflags.SubsetFailure, detail string) {
		why := "flag default changed from the pinned " + pinned
		if f.Block == "inherited" || bdPersistentAt(inv, f.Path, f.Flag) {
			addPath(f.Path, why, detail)
			return
		}
		add(q.commands, f.Path, why, detail)
	}
	addFlag := func(path, flag, why, detail string) {
		if q.flags[path] == nil {
			q.flags[path] = map[string]*bdQuarantineEntry{}
		}
		add(q.flags[path], flag, why, detail)
	}
	for _, f := range failures {
		detail := f.String()
		switch f.Rule {
		case bdflags.RuleIdentity:
			why := "command changed from the pinned " + pinned
			parentWhy := "subcommands changed from the pinned " + pinned
			path := f.Path
			if canonical, ok := aliases[path]; ok {
				path = canonical
			}
			switch f.Kind {
			case bdflags.IdentityRoot:
				// I2: bare gc bd is refused by the admission's root check.
			case bdflags.IdentityUsage, bdflags.IdentityProbe, bdflags.IdentityUnproven:
				if inv.Command(path) == nil || path == "" {
					addPath(bdPathParent(path), why, detail)
					continue
				}
				addPath(path, why, detail)
				if parent := bdPathParent(path); forwarding[parent] {
					addPath(parent, parentWhy, detail)
				}
			case bdflags.IdentityDuplicate:
				parent := bdPathParent(f.Path)
				if word := bdPinnedWordPath(inv, aliases, parent, f.Word); word != "" {
					addPath(word, why, detail)
				} else {
					addPath(parent, parentWhy, detail)
				}
				if forwarding[parent] {
					addPath(parent, parentWhy, detail)
				}
			default:
				// A help gc cannot read as cobra's (shape), no kind, or one
				// this gc does not know: the whole parent.
				addPath(bdPathParent(path), parentWhy, detail)
			}
		case bdflags.RuleParentWords:
			addPath(f.Path, "subcommands changed from the pinned "+pinned, detail)
		case bdflags.RulePinnedFlags:
			switch {
			case f.Flag != "" && !bdFlagOnlyChange(f):
				addDefault(f, detail)
			case f.Flag != "":
				addFlag(f.Path, f.Flag, "flag changed from the pinned "+pinned, detail)
			case f.Block != "":
				// §13 item 5: a block gc cannot read quarantines every
				// pinned flag in it, never nothing.
				why := "flag block changed from the pinned " + pinned
				flags := bdPinnedBlockFlags(inv, f.Path, f.Block)
				if len(flags) == 0 {
					addPath(f.Path, why, detail)
				}
				for _, long := range flags {
					addFlag(f.Path, long, why, detail)
				}
			default:
				addPath(f.Path, "command changed from the pinned "+pinned, detail)
			}
		case bdflags.RuleRouteFlags:
			if f.Flag == "" {
				addPath(f.Path, "flags bd's command lookup reads changed from the pinned "+pinned, detail)
				continue
			}
			add(q.names, f.Flag, "flag bd's command lookup reads changed from the pinned "+pinned, detail)
		case bdflags.RuleFlagReuse:
			if f.Flag == "" {
				addPath(f.Path, "command changed from the pinned "+pinned, detail)
				continue
			}
			if !bdFlagOnlyChange(f) {
				addDefault(f, detail)
				continue
			}
			addFlag(f.Path, f.Flag, "flag changed from the pinned "+pinned, detail)
		case bdflags.RuleTripwire:
			// Shown, not quarantined: a new command or flag is refused by
			// resolving against the pin.
		default:
			addPath(f.Path, "command changed from the pinned "+pinned, detail)
		}
	}
	return q
}

// bdPinnedWordPath is the pinned command word names under parent, by name
// or alias, or "" when it names none (or word is empty).
func bdPinnedWordPath(inv *bdflags.Inventory, aliases map[string]string, parent, word string) string {
	if word == "" {
		return ""
	}
	path := strings.TrimSpace(parent + " " + word)
	if inv.Command(path) != nil {
		return path
	}
	return aliases[path]
}

// bdFlagOnlyChange reports a flag failure (pinned-flags or flag-reuse)
// that only an argv naming the flag reads differently, by what the rule
// found (SubsetFailure.Change): a changed head (shorthand, value name, a
// no-value default's rendering, type), a flag missing from its block, a new
// deprecation, or a new flag reusing a pinned shorthand. A changed default,
// one gc cannot read or that is ambiguous, and a missing or unknown change
// are not: they quarantine the command.
func bdFlagOnlyChange(f bdflags.SubsetFailure) bool {
	switch f.Change {
	case bdflags.FlagChangeHead, bdflags.FlagChangeRemoved, bdflags.FlagChangeDeprecated, bdflags.FlagChangeShorthandReuse:
		return true
	}
	return false
}

// bdPersistentAt reports a flag ("--name") that path declares persistent,
// which every command below it inherits.
func bdPersistentAt(inv *bdflags.Inventory, path, flag string) bool {
	c := inv.Command(path)
	if c == nil {
		return false
	}
	for _, f := range c.Persistent {
		if "--"+f.Name == flag || f.Shorthand != "" && "-"+f.Shorthand == flag {
			return true
		}
	}
	return false
}

// bdPathParent is a command path's parent ("" for a top-level command and
// for the root).
func bdPathParent(p string) string {
	if i := strings.LastIndex(p, " "); i >= 0 {
		return p[:i]
	}
	return ""
}

// bdPinnedBlockFlags is every pinned flag (hidden ones included) of path's
// block, as cobra renders help: "local" (its "Flags:") is its own local and
// persistent flags, "inherited" ("Global Flags:") its ancestors' persistent
// flags. Each is "--name".
func bdPinnedBlockFlags(inv *bdflags.Inventory, path, block string) []string {
	c := inv.Command(path)
	if c == nil {
		return nil
	}
	local := map[string]bool{}
	for _, f := range append(append([]bdflags.InventoryFlag(nil), c.Local...), c.Persistent...) {
		local[f.Name] = true
	}
	var out []string
	for _, f := range inv.Flags(path) {
		if local[f.Name] == (block == "local") {
			out = append(out, "--"+f.Name)
		}
	}
	sort.Strings(out)
	return out
}

// empty reports a quarantine that refuses nothing.
func (q *bdQuarantine) empty() bool {
	return q == nil || len(q.paths) == 0 && len(q.commands) == 0 && len(q.flags) == 0 && len(q.names) == 0
}

// covers reports whether path is quarantined, alone or inside a quarantined
// subtree, and by which entry.
func (q *bdQuarantine) covers(path string) (string, *bdQuarantineEntry, bool) {
	if q == nil {
		return "", nil, false
	}
	if e, ok := q.commands[path]; ok {
		return path, e, true
	}
	for cur := path; ; cur = bdPathParent(cur) {
		if e, ok := q.paths[cur]; ok {
			return cur, e, true
		}
		if cur == "" {
			return "", nil, false
		}
	}
}

// bdQuarantineLabel names a quarantined element: "close --merge",
// "mol wisp", "--as-of", or "bd" for the root.
func bdQuarantineLabel(path, flag string) string {
	if l := strings.TrimSpace(path + " " + flag); l != "" {
		return l
	}
	return "bd"
}

// hit reports the first quarantined element an argv resolved to path, and
// parsed by pflag's rules against inv's flags for path, carries: the path or
// an ancestor; a flag of the path or an ancestor, in any spelling; or a flag
// name refused everywhere.
func (q *bdQuarantine) hit(inv *bdflags.Inventory, path string, parsed bdflags.ParsedArgs) (label, why string, ok bool) {
	if q.empty() {
		return "", "", false
	}
	if at, e, ok := q.covers(path); ok {
		return bdQuarantineLabel(at, ""), e.why, true
	}
	shorthand := map[string]string{}
	for _, f := range inv.Flags(path) {
		if f.Shorthand != "" {
			shorthand["--"+f.Name] = "-" + f.Shorthand
		}
	}
	for _, pf := range parsed.Flags {
		spellings := []string{pf.Spelling, pf.Long}
		if s := shorthand[pf.Long]; s != "" {
			spellings = append(spellings, s)
		}
		for _, name := range spellings {
			if name == "" {
				continue
			}
			for cur := path; ; cur = bdPathParent(cur) {
				if e, ok := q.flags[cur][name]; ok {
					return bdQuarantineLabel(cur, name), e.why, true
				}
				if cur == "" {
					break
				}
			}
			if e, ok := q.names[name]; ok {
				return bdQuarantineLabel("", name), e.why, true
			}
		}
	}
	return "", "", false
}

// hitArgv is hit for a whole argv gc itself builds (a judge's read, or the
// argv a judge forwards instead): resolved and parsed against inv. An argv
// that does not resolve is refused too: gc cannot tell what it would reach.
func (q *bdQuarantine) hitArgv(inv *bdflags.Inventory, argv []string) (label, why string, ok bool) {
	if q.empty() {
		return "", "", false
	}
	res, err := inv.Resolve(argv)
	if err != nil {
		return strings.Join(argv, " "), "gc cannot resolve it against the pinned " + bdPinnedBuildLabel(inv), true
	}
	// The flags bd itself reads (Resolve: cobra's lookup, then pflag's
	// parse of the found command's arguments), then a whole-argv parse,
	// which a short-flag run before the command word reads differently.
	if label, why, ok := q.hit(inv, res.Path, bdResolvedFlags(res)); ok {
		return label, why, true
	}
	parsed, err := bdflags.ParseArgs(inv.FlagSpecs(res.Path), argv)
	if err != nil {
		return strings.Join(argv, " "), "gc cannot parse it against the pinned " + bdPinnedBuildLabel(inv), true
	}
	return q.hit(inv, res.Path, parsed)
}

// bdResolvedFlags is the flags Resolve read, as ParsedArgs: each by its long
// name, which hit also matches by the pinned shorthand.
func bdResolvedFlags(res bdflags.Resolved) bdflags.ParsedArgs {
	var out bdflags.ParsedArgs
	for _, long := range slices.Sorted(maps.Keys(res.Flags)) {
		out.Flags = append(out.Flags, bdflags.ParsedFlag{Long: long, Spelling: long})
	}
	return out
}

// bdQuarantineRefusal is gc bd's one-line refusal of a quarantined element,
// the key facts first.
func bdQuarantineRefusal(label, why string) string {
	return fmt.Sprintf("gc bd: `%s` is quarantined for this bd build (%s); run `gc doctor` for the list. Nothing was written.", label, why)
}

// lines lists the quarantine, one line each, sorted: subtrees first, then
// commands alone (a changed default), then flags of a command, then flag
// names refused everywhere.
func (q *bdQuarantine) lines() []string {
	if q.empty() {
		return nil
	}
	line := func(label string, e *bdQuarantineEntry, scope string) string {
		return fmt.Sprintf("`%s`%s: %s (%s)", label, scope, e.why, strings.Join(e.details, "; "))
	}
	var out []string
	for _, p := range slices.Sorted(maps.Keys(q.paths)) {
		out = append(out, line(bdQuarantineLabel(p, ""), q.paths[p], " and every command below it"))
	}
	for _, p := range slices.Sorted(maps.Keys(q.commands)) {
		out = append(out, line(bdQuarantineLabel(p, ""), q.commands[p], ", whether or not an argv names the flag"))
	}
	for _, p := range slices.Sorted(maps.Keys(q.flags)) {
		for _, f := range slices.Sorted(maps.Keys(q.flags[p])) {
			out = append(out, line(bdQuarantineLabel(p, f), q.flags[p][f], ""))
		}
	}
	for _, n := range slices.Sorted(maps.Keys(q.names)) {
		out = append(out, line(n, q.names[n], " anywhere in an argv"))
	}
	return out
}

// bdQuarantinedReads wraps a judge's bd reads: a read whose argv carries a
// quarantined element fails instead of running, so its judge refuses. The
// judged verbs' reads (J) are refused before the judge runs
// (bdSplitJudgeNeeds); this covers any read a judge makes.
func bdQuarantinedReads(q *bdQuarantine, inv *bdflags.Inventory, read func(args ...string) ([]byte, error)) func(args ...string) ([]byte, error) {
	return func(args ...string) ([]byte, error) {
		if quarantined, why, hit := q.hitArgv(inv, args); hit {
			return nil, fmt.Errorf("`%s` is quarantined for this bd build (%s)", quarantined, why)
		}
		return read(args...)
	}
}

// errBdArgvQuarantined is the error bdGuardInventory returns for an argv
// that names something an override's quarantine holds.
var errBdArgvQuarantined = errors.New("the argv names something quarantined for this bd build")

// bdGuardInventory is the inventory gc bd's own guards read argv through
// (the other-service refusal, the write guard and close gate, the flag
// guards): the admitted pinned inventory, except for an argv that names
// something an override's quarantine holds. bd's build changed that
// element, so the pinned inventory's reading of it is not bd's, and the
// guards use the scans they use for a binary no pin matches.
func bdGuardInventory(adm bdSplitAdmission, err error, argv []string) (*bdflags.Inventory, error) {
	if err != nil || adm.inv == nil {
		return adm.inv, err
	}
	if !adm.quarantine.empty() {
		if _, _, hit := adm.quarantine.hitArgv(adm.inv, argv); hit {
			return nil, errBdArgvQuarantined
		}
	}
	return adm.inv, nil
}

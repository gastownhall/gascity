package bdflags

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/pflag"
)

// The pinned-subset rule admits a later bd build of a pinned series whose
// visible tree is not byte-identical to the pin, when everything gc bd
// forwards, and everything bd's command lookup uses to reach it, is
// unchanged. argv still resolves against the pinned inventory, so the
// commands and flags gc forwards never grow past the pinned ones. The
// rule's sets come from the inventory and the paths gc bd forwards
// (allowlisted):
//
//   - R, the required paths: the allowlisted paths the inventory has, plus
//     every ancestor, the root included (RouteSets).
//   - F, the forwarding parents: allowlisted paths with pinned children.
//   - The route nodes: every strict ancestor of an allowlisted path.
//   - Names(P) for a route node P: every long name and shorthand of every
//     pinned flag (hidden, or with a deprecated shorthand, included) of every
//     required path below P. These are the only flag tokens a forwarded argv
//     carries through P.
//
// The checks, one function each:
//
//   - Identity (SubsetIdentityFailures): I1 on R, on every pinned child of a
//     forwarding parent and on every pinned alias probe; no duplicate word in
//     the listing of a required path; I2. A command outside that scope may
//     answer as anything: gc refuses it, and refuses help for it.
//   - Forwarded-path words (CheckParentWords): a path gc bd forwards lists
//     only pinned children (none, for a command the pin gives none), and each
//     pinned child lists exactly its pinned aliases. gc forwards `bd P <word>
//     ...` with the word as an argument of P, so every subcommand listed
//     there must be a pinned one. New commands and aliases anywhere else
//     are allowed: an argv naming one resolves, in the pinned tree, to a
//     command gc does not forward.
//   - Pinned flags (CheckPinnedFlags): on every path in R, every pinned
//     visible flag is in the same block (local or inherited) with the same
//     head and the same default, read by the pinned flag's type. Usage prose
//     and padding are ignored. A pinned flag now deprecated (pflag hides it)
//     or shadowed by a local flag is missing from its block.
//   - Route-node flags (CheckRouteFlags): at each route node, a live visible
//     flag using a name in Names(P) is that pinned flag of P, unchanged. By
//     name only: help cannot show whether a bool takes no value.
//   - Flag reuse (CheckFlagReuse): a live visible flag on a path in R is new
//     only when neither its long name nor its shorthand belongs to any pinned
//     flag of the command, hidden ones and deprecated shorthands included. A
//     flag matching a pinned hidden flag by long name must render as gc
//     renders that flag unhidden; one matching only by shorthand fails.
//     Genuinely new flags are allowed: gc's mirror rejects them as unknown.
//   - Tripwire (CheckTripwire): no new visible flag, command or alias
//     anywhere in the walked tree has a store- or remote-shaped name.
//
// Only blocks of paths in R are parsed; a block elsewhere that gc cannot
// parse refuses nothing.

// SubsetRule names the check a SubsetFailure failed.
type SubsetRule string

// The pinned-subset checks.
const (
	// RuleIdentity: an identity check on the subset's scope.
	RuleIdentity SubsetRule = "identity"
	// RuleParentWords: the listing of a path gc bd forwards, or a pinned
	// child's aliases, differ from the pin. The whole path is affected.
	RuleParentWords SubsetRule = "parent-words"
	// RulePinnedFlags: a pinned visible flag of a required path is missing
	// from its block or renders another head or default, or the block
	// cannot be read (Flag empty, Block set: every pinned flag of the block).
	RulePinnedFlags SubsetRule = "pinned-flags"
	// RuleRouteFlags: a flag at a route node uses a name a required path
	// below it uses, and is not that pinned flag of the route node
	// unchanged. Flag is the name; it is affected wherever an argv carries it.
	RuleRouteFlags SubsetRule = "route-flags"
	// RuleFlagReuse: a flag on a required path reuses a pinned flag's name
	// or shorthand with another rendering.
	RuleFlagReuse SubsetRule = "flag-reuse"
	// RuleTripwire: a new flag, command or alias with a store- or
	// remote-shaped name.
	RuleTripwire SubsetRule = "tripwire"
)

// SubsetFailure is one failed check of the pinned-subset rule. Its fields
// say what it affects: a whole path (Flag and Block empty), a whole flag
// block of a path (Block set), one flag of a path (Flag set), one flag name
// at a route node (RuleRouteFlags), or a whole forwarding parent
// (RuleParentWords).
type SubsetFailure struct {
	Rule SubsetRule `json:"rule"`
	// Path is the command path the failure is at ("" is the root): the
	// required path, the route node, the forwarding parent, or for an
	// identity failure the probed spelling.
	Path string `json:"path"`
	// Flag is the flag, "--name" or "-x", of a flag-level failure.
	Flag string `json:"flag,omitempty"`
	// Block is "local" or "inherited" for a failure inside one flag block.
	Block string `json:"block,omitempty"`
	// Detail is one line saying what differs.
	Detail string `json:"detail"`
	// Kind is, for an identity failure, which identity check failed
	// (IdentityKind: usage, probe, unproven, duplicate, root), so a reader
	// can tell the root's runnable state (IdentityRoot) from the rest
	// without reading Detail.
	Kind IdentityKind `json:"kind,omitempty"`
	// Change is, for a pinned-flags or flag-reuse failure, what changed
	// (FlagChange: head, default, removed, deprecated, ambiguous,
	// shorthand-reuse, unreadable), so a reader need not parse Detail.
	Change FlagChange `json:"change,omitempty"`
	// Word is, for a duplicate (IdentityDuplicate), the word listed twice
	// under Path's parent: the pinned path it names there is
	// pinnedWordPath(parent, Word), even when Path is a new command.
	Word string `json:"word,omitempty"`

	// unseen marks a failure because the walk has not read a help yet; the
	// walk's early stop ignores it (SubsetViable).
	unseen bool
}

// String renders the failure on one line: the command, then the detail
// (an identity failure's detail names its command itself).
func (f SubsetFailure) String() string {
	if f.Rule == RuleIdentity {
		return f.Detail
	}
	return helpPathLabel(f.Path) + ": " + f.Detail
}

// FlagChange names what a pinned-flags or flag-reuse failure found.
type FlagChange string

// The flag changes.
const (
	// FlagChangeHead: the shorthand, value name or no-value default differs.
	FlagChangeHead FlagChange = "head"
	// FlagChangeDefault: the default, read by the flag's type, differs.
	FlagChangeDefault FlagChange = "default"
	// FlagChangeRemoved: a pinned visible flag is missing from its block
	// (removed, moved to the other block, shadowed, or deprecated, which
	// hides it).
	FlagChangeRemoved FlagChange = "removed"
	// FlagChangeDeprecated: the flag renders a new deprecation suffix.
	FlagChangeDeprecated FlagChange = "deprecated"
	// FlagChangeAmbiguous: the rendering cannot say what the default is.
	FlagChangeAmbiguous FlagChange = "ambiguous"
	// FlagChangeShorthandReuse: a flag reuses a pinned flag's shorthand.
	FlagChangeShorthandReuse FlagChange = "shorthand-reuse"
	// FlagChangeUnreadable: gc cannot read the flag block, or the flag's
	// rendering.
	FlagChangeUnreadable FlagChange = "unreadable"
)

// SubsetInput is what the pinned-subset rule judges: a walked live tree
// against one pinned inventory, for the paths gc bd forwards.
type SubsetInput struct {
	Inv  *Inventory
	Live HelpTree
	// Allowlisted are the paths gc bd forwards.
	Allowlisted []string
	// Probes and Answers are the identity probes the walk ran for Inv
	// (IdentityProbes) and what each printed. A self-probe's answer is the
	// help of an identity-set path the walk did not list.
	Probes  []AliasProbe
	Answers map[string]ProbeAnswer
	// Words is the tripwire's word list (TripwireWords).
	Words []string
}

// subsetSets are the rule's sets for one input.
type subsetSets struct {
	required, parents []string
	// forwarded are the allowlisted paths the inventory has: gc bd forwards
	// `bd P <word> ...` for each.
	forwarded  []string
	inR        map[string]bool
	routeNodes []string
}

func (in SubsetInput) sets() subsetSets {
	var s subsetSets
	s.required, s.parents = in.Inv.RouteSets(in.Allowlisted)
	s.inR = make(map[string]bool, len(s.required))
	for _, p := range s.required {
		s.inR[p] = true
	}
	nodes := map[string]bool{}
	for _, a := range in.Allowlisted {
		if in.Inv.Command(a) == nil || a == "" {
			continue
		}
		s.forwarded = append(s.forwarded, a)
		for cur := a; cur != ""; {
			cur, _ = splitParent(cur)
			nodes[cur] = true
		}
	}
	for p := range nodes {
		s.routeNodes = append(s.routeNodes, p)
	}
	sort.Strings(s.routeNodes)
	sort.Strings(s.forwarded)
	s.forwarded = slices.Compact(s.forwarded)
	return s
}

// view is the help gc read for path: the walk's, else a self-probe's.
func (in SubsetInput) view(path string) (HelpView, bool) {
	if v, ok := in.Live[path]; ok {
		return v, true
	}
	if a, ok := in.Answers[path]; ok && a.Err == nil {
		for _, pr := range in.Probes {
			if pr.Path == path && pr.Canonical == path {
				return a.View, true
			}
		}
	}
	return HelpView{}, false
}

// SubsetResult is the pinned-subset rule's verdict on one input.
type SubsetResult struct {
	Failures []SubsetFailure
	// Tripped are the new names the tripwire matched, one line each.
	Tripped []string
}

// OK reports that every check held.
func (r SubsetResult) OK() bool { return len(r.Failures) == 0 }

// CheckSubset runs every check of the pinned-subset rule: identity (from
// id, the identity checks the walk ran for in.Inv), forwarding-parent words,
// pinned flags, route-node flags, flag reuse and the tripwire.
func CheckSubset(in SubsetInput, id IdentityResult) SubsetResult {
	var r SubsetResult
	r.Failures = append(r.Failures, SubsetIdentityFailures(in, id)...)
	r.Failures = append(r.Failures, CheckParentWords(in)...)
	r.Failures = append(r.Failures, CheckPinnedFlags(in)...)
	r.Failures = append(r.Failures, CheckRouteFlags(in)...)
	r.Failures = append(r.Failures, CheckFlagReuse(in)...)
	trip := CheckTripwire(in)
	r.Failures = append(r.Failures, trip...)
	for _, f := range trip {
		r.Tripped = append(r.Tripped, f.String())
	}
	return r
}

// CheckSubsetWalked runs every check but identity on a walk that may be
// cut at some depth, with no probes run, and keeps only the failures what
// was read decides: a help the walk has not read yet fails nothing here.
func CheckSubsetWalked(in SubsetInput) SubsetResult {
	var r SubsetResult
	for _, check := range []func(SubsetInput) []SubsetFailure{CheckParentWords, CheckPinnedFlags, CheckRouteFlags, CheckFlagReuse, CheckTripwire} {
		for _, f := range check(in) {
			if f.unseen {
				continue
			}
			r.Failures = append(r.Failures, f)
			if f.Rule == RuleTripwire {
				r.Tripped = append(r.Tripped, f.String())
			}
		}
	}
	return r
}

// SubsetViable reports whether the walk so far (in.Live, possibly cut at
// some depth, with no probes run yet) still allows a subset admission
// against in.Inv: no check that can be decided from what was read has
// failed. The walk goes on while this holds.
func SubsetViable(in SubsetInput) bool { return CheckSubsetWalked(in).OK() }

// SubsetIdentityFailures keeps the identity failures the subset rule
// judges: I1 on R and on every pinned child of a forwarding parent (the
// identity set), every probe failure, a duplicate of a word that, in the
// pin, names a path of the identity set (in the listing of a required
// path), and I2. A walked path outside that scope that answers as another
// command, or a duplicate of a word that reaches no such path, does not
// refuse a subset admission: gc refuses that command, and help for it.
func SubsetIdentityFailures(in SubsetInput, id IdentityResult) []SubsetFailure {
	s := in.sets()
	scope := map[string]bool{}
	for _, p := range in.Inv.IdentitySet(s.required, s.parents) {
		scope[p] = true
	}
	var out []SubsetFailure
	for _, f := range id.Failures {
		keep := false
		switch f.Kind {
		case IdentityUsage, IdentityUnproven, IdentityShape:
			keep = scope[f.Path]
		case IdentityDuplicate:
			parent, _ := splitParent(f.Path)
			keep = s.inR[parent] && scope[in.Inv.pinnedWordPath(parent, f.Word)]
		default: // probes, the root's runnable state, and any kind added later
			keep = true
		}
		if keep {
			out = append(out, SubsetFailure{Rule: RuleIdentity, Path: f.Path, Kind: f.Kind, Word: f.Word, Detail: "identity: " + f.Detail})
		}
	}
	return out
}

// pinnedWordPath is the pinned path the word names under parent, by name
// or alias, or "" when it names none (a word the pin does not have, or the
// root itself).
func (inv *Inventory) pinnedWordPath(parent, word string) string {
	if word == "" {
		return ""
	}
	path := strings.TrimSpace(parent + " " + word)
	if inv.Command(path) != nil {
		return path
	}
	if p, ok := inv.Aliases()[path]; ok {
		return p
	}
	return ""
}

// CheckParentWords checks every path P gc bd forwards: gc forwards `bd P
// <word> ...`, so P's listing names only pinned children (hidden ones
// included), none at all for a command with no pinned children, and each
// pinned child lists exactly its pinned aliases. A child whose help gc did
// not read (one bd does not parse flags for, which lists no aliases) fails:
// its aliases are unseen. A new command's own aliases are never seen (new
// commands are never walked), so only an unchanged listing proves that no
// word of an argv gc forwards to P names another command.
func CheckParentWords(in SubsetInput) []SubsetFailure {
	var out []SubsetFailure
	for _, p := range in.sets().forwarded {
		if in.Inv.Command(p).DisableFlagParsing {
			continue // bd does not parse its flags: gc refuses it (and the identity check its children)
		}
		fail := func(unseen bool, format string, a ...any) {
			out = append(out, SubsetFailure{Rule: RuleParentWords, Path: p, Detail: fmt.Sprintf(format, a...), unseen: unseen})
		}
		v, ok := in.view(p)
		if !ok {
			fail(true, "gc read no help for this command, so the words under it are unseen")
			continue
		}
		pinned := in.Inv.Subcommands(p)
		for _, sub := range v.Subcommands {
			switch {
			case slices.Contains(pinned, sub):
			case len(pinned) == 0:
				fail(false, "adds subcommand %q under a command gc bd forwards, which the pinned build gives none", sub)
			default:
				fail(false, "adds subcommand %q under a command whose subcommands gc bd forwards", sub)
			}
		}
		for _, child := range pinned {
			path := p + " " + child
			cv, ok := in.view(path)
			if !ok {
				fail(true, "gc read no help for %q, so its aliases are unseen", path)
				continue
			}
			for _, line := range listDiffLines("alias", sortedCopy(in.Inv.Command(path).Aliases), sortedCopy(cv.Aliases)) {
				fail(false, "%q %s", child, line)
			}
		}
	}
	return out
}

func sortedCopy(s []string) []string {
	out := slices.Clone(s)
	sort.Strings(out)
	if len(out) == 0 {
		return nil
	}
	return out
}

// flagBlock is one flag block of a help view.
type flagBlock struct {
	name   string // "local" or "inherited"
	pinned string
	live   string
}

func blocksOf(pinned, live HelpView) []flagBlock {
	return []flagBlock{{"local", pinned.Flags, live.Flags}, {"inherited", pinned.GlobalFlags, live.GlobalFlags}}
}

// inventoryFlagOf returns the pinned flag of path by long name: its local
// flags, its persistent flags, then its ancestors' persistent flags.
func (inv *Inventory) inventoryFlagOf(path, long string) (InventoryFlag, bool) {
	for _, f := range inv.Flags(path) {
		if f.Name == long {
			return f, true
		}
	}
	return InventoryFlag{}, false
}

// CheckPinnedFlags checks every path in R gc read help for: block by block
// (local against local, inherited against inherited), every pinned visible
// flag is present with the same head and the same default, read by its
// pinned type (flagChange). A block gc cannot parse fails whole.
func CheckPinnedFlags(in SubsetInput) []SubsetFailure {
	var out []SubsetFailure
	full := in.Inv.fullHelpTree()
	for _, p := range in.sets().required {
		pv, pinnedOK := full[p]
		if !pinnedOK {
			continue // bd does not parse this command's flags: no pinned block to compare
		}
		lv, ok := in.view(p)
		if !ok {
			out = append(out, SubsetFailure{Rule: RulePinnedFlags, Path: p, Detail: "gc read no help for this command, so its flags are unseen", unseen: true})
			continue
		}
		for _, b := range blocksOf(pv, lv) {
			fail := func(flag string, change FlagChange, format string, a ...any) {
				out = append(out, SubsetFailure{Rule: RulePinnedFlags, Path: p, Flag: flag, Block: b.name, Change: change, Detail: fmt.Sprintf(format, a...)})
			}
			// Named as DiffHelpTrees names them: a local flag bare, an
			// inherited one "global".
			kind := ""
			if b.name == "inherited" {
				kind = "global "
			}
			pe, perr := ParseFlagEntries(b.pinned)
			le, lerr := ParseFlagEntries(b.live)
			switch {
			case perr != nil:
				fail("", FlagChangeUnreadable, "gc cannot read the pinned %sflag block", kind)
				continue
			case lerr != nil:
				fail("", FlagChangeUnreadable, "gc cannot read the binary's %sflag block", kind)
				continue
			}
			live := map[string]FlagEntry{}
			for _, e := range le {
				live[e.Long] = e
			}
			for _, pinned := range pe {
				flag := "--" + pinned.Long
				l, ok := live[pinned.Long]
				if !ok {
					fail(flag, FlagChangeRemoved, "%s%s is missing (removed, moved to the other block, shadowed, or deprecated, which hides it)", kind, oneLine(flag))
					continue
				}
				f, _ := in.Inv.inventoryFlagOf(p, pinned.Long)
				if change, problem := flagChange(pinned, l, f, true); problem != "" {
					fail(flag, change, "%s%s %s", kind, oneLine(flag), problem)
				}
			}
		}
	}
	return out
}

// flagChange compares a pinned entry with a live one for the pinned flag
// f: the head, then the default read by f's type (FlagDefault), then a new
// deprecation. It returns what changed and what differs, "" and "" when
// they agree. With strictPinned, a pinned bool whose rendering disagrees with its inventory
// default, or whose usage itself ends in " (default true)", is ambiguous.
func flagChange(pinned, live FlagEntry, f InventoryFlag, strictPinned bool) (FlagChange, string) {
	if pinned.Head != live.Head {
		return FlagChangeHead, fmt.Sprintf("shorthand or value changed: %q → %q", pinned.Head, live.Head)
	}
	pd, pamb, perr := FlagDefault(pinned.Text, f.Type)
	ld, lamb, lerr := FlagDefault(live.Text, f.Type)
	switch {
	case perr != nil || pamb:
		return FlagChangeUnreadable, "has a pinned rendering whose default gc cannot read"
	case lerr != nil:
		return FlagChangeUnreadable, "has a deprecation suffix gc cannot read"
	case lamb:
		return FlagChangeAmbiguous, fmt.Sprintf("renders a default gc cannot read (%s): its usage ends in a default-like suffix", oneLine(lastDefaultText(live.Text)))
	case strictPinned && f.Type == "bool" && pd != boolDefault(f.Default):
		return FlagChangeAmbiguous, "has a pinned rendering that disagrees with its pinned default, so a change cannot be seen"
	case pd != ld:
		return FlagChangeDefault, fmt.Sprintf("default %s → %s", defaultLabel(pd), defaultLabel(ld))
	}
	if _, dep, _ := splitDeprecation(live.Text); dep != "" {
		if _, pdep, _ := splitDeprecation(pinned.Text); pdep == "" {
			return FlagChangeDeprecated, "is now deprecated: " + oneLine(dep)
		}
	}
	return "", ""
}

func boolDefault(d string) string {
	if d == "true" {
		return "true"
	}
	return ""
}

func defaultLabel(v string) string {
	if v == "" {
		return "none"
	}
	return oneLine(v)
}

func lastDefaultText(t string) string {
	if i := strings.LastIndex(t, defaultMarker); i >= 0 {
		return strings.TrimSpace(t[i:])
	}
	return t
}

// FlagDefault reads the default pflag rendered into an entry's text, for a
// flag of type typ: "" when it rendered none (the type's zero value). The
// deprecation suffix is split off first by splitFlagText's own rule. Then,
// by type:
//
//   - bool: " (default true)" at the end, else false. When what precedes
//     that suffix also ends in " (default true)", the usage itself names a
//     default and a false-to-true change would render alike: ambiguous.
//   - int, int64, float64, duration: the last " (default X)" whose X parses
//     as that type; anything else is usage prose ("(default behavior)").
//   - string: the earliest " (default " whose remainder is one Go quoted
//     string (pflag's %q).
//   - stringSlice, stringArray and other slices: the earliest
//     " (default [" whose remainder ends in "]".
//   - anything else: splitFlagText's default suffix.
//
// Only the last suffix of a run counts, so the usage "Limit results
// (default 50)" with a default of 50 reads as 50, like the usage "Limit
// results" with that default.
func FlagDefault(text, typ string) (value string, ambiguous bool, err error) {
	t, _, err := splitDeprecation(text)
	if err != nil {
		return "", false, err
	}
	if !strings.HasSuffix(t, ")") {
		return "", false, nil
	}
	switch {
	case typ == "bool":
		const suffix = " (default true)"
		if !strings.HasSuffix(t, suffix) {
			return "", false, nil
		}
		return "true", strings.HasSuffix(strings.TrimSuffix(t, suffix), suffix), nil
	case typ == "int" || typ == "int64" || typ == "float64" || typ == "duration":
		at := strings.LastIndex(t, defaultMarker)
		if at < 0 {
			return "", false, nil
		}
		v := t[at+len(defaultMarker) : len(t)-1]
		var perr error
		switch typ {
		case "int", "int64":
			_, perr = strconv.ParseInt(v, 10, 64)
		case "float64":
			_, perr = strconv.ParseFloat(v, 64)
		case "duration":
			_, perr = time.ParseDuration(v)
		}
		if perr != nil {
			return "", false, nil
		}
		return v, false, nil
	case typ == "string":
		for i := 0; ; {
			j := strings.Index(t[i:], defaultMarker)
			if j < 0 {
				return "", false, nil
			}
			at := i + j
			v := t[at+len(defaultMarker) : len(t)-1]
			if strings.HasPrefix(v, `"`) {
				if _, err := strconv.Unquote(v); err == nil {
					return v, false, nil
				}
			}
			i = at + 1
		}
	case strings.HasSuffix(typ, "Slice") || strings.HasSuffix(typ, "Array"):
		if !strings.HasSuffix(t, "])") {
			return "", false, nil
		}
		if at := strings.Index(t, defaultMarker+"["); at >= 0 {
			return t[at+len(defaultMarker) : len(t)-1], false, nil
		}
		return "", false, nil
	}
	_, suffix, _, err := splitFlagText(text)
	if err != nil {
		return "", false, err
	}
	return strings.TrimSuffix(strings.TrimPrefix(suffix, defaultMarker), ")"), false, nil
}

// unhiddenEntry is how gc renders the pinned flag f made visible: its
// entry in a block of its own.
func unhiddenEntry(f InventoryFlag) (FlagEntry, error) {
	fs := pflag.NewFlagSet("unhidden", pflag.ContinueOnError)
	f.Hidden = false
	addMirrorFlag(fs, f)
	entries, err := ParseFlagEntries(normalizeHelpBlock(fs.FlagUsages()))
	if err != nil {
		return FlagEntry{}, err
	}
	if len(entries) != 1 {
		return FlagEntry{}, fmt.Errorf("rendering --%s gave %d entries", f.Name, len(entries))
	}
	return entries[0], nil
}

// liveEntries parses both flag blocks of a live view; ok is false when
// either does not parse.
func liveEntries(v HelpView) (entries []FlagEntry, ok bool) {
	for _, b := range []string{v.Flags, v.GlobalFlags} {
		es, err := ParseFlagEntries(b)
		if err != nil {
			return nil, false
		}
		entries = append(entries, es...)
	}
	return entries, true
}

// routeNames is Names(P) for each route node: every long name ("--x") and
// shorthand ("-x") of every pinned flag of every required path below it.
func routeNames(in SubsetInput, s subsetSets) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, node := range s.routeNodes {
		names := map[string]bool{}
		for _, d := range s.required {
			if d == node || (node != "" && !strings.HasPrefix(d, node+" ")) {
				continue
			}
			for _, f := range in.Inv.Flags(d) {
				names["--"+f.Name] = true
				if f.Shorthand != "" {
					names["-"+f.Shorthand] = true
				}
			}
		}
		out[node] = names
	}
	return out
}

// CheckRouteFlags checks every route node P gc read help for: each live
// visible flag (local or inherited) whose long name or shorthand is in
// Names(P) must be a pinned flag of P by that long name (visible or hidden)
// whose head is unchanged. cobra's lookup at P skips a flag's value only
// when the flag is known at P and takes no value, so a forwarded argv routes
// as gc resolved it only when every name it can carry means at P what it
// meant in the pin.
func CheckRouteFlags(in SubsetInput) []SubsetFailure {
	s := in.sets()
	names := routeNames(in, s)
	var out []SubsetFailure
	for _, node := range s.routeNodes {
		fail := func(flag string, unseen bool, format string, a ...any) {
			out = append(out, SubsetFailure{Rule: RuleRouteFlags, Path: node, Flag: flag, Detail: fmt.Sprintf(format, a...), unseen: unseen})
		}
		if in.Inv.Command(node) == nil || in.Inv.Command(node).DisableFlagParsing {
			continue
		}
		v, ok := in.view(node)
		if !ok {
			fail("", true, "gc read no help for this command, so the flags its lookup knows are unseen")
			continue
		}
		entries, ok := liveEntries(v)
		if !ok {
			fail("", false, "gc cannot read this command's flag blocks, so the flags its lookup knows are unseen")
			continue
		}
		for _, e := range entries {
			var used []string
			for _, n := range []string{"--" + e.Long, "-" + e.Shorthand} {
				if n != "-" && names[node][n] {
					used = append(used, n)
				}
			}
			if len(used) == 0 {
				continue
			}
			pf, pinned := in.Inv.inventoryFlagOf(node, e.Long)
			if !pinned {
				for _, n := range used {
					fail(n, false, "new flag --%s uses %s, a flag name of a command gc bd forwards below it, so bd's command lookup can read an argv differently from gc", oneLine(e.Long), oneLine(n))
				}
				continue
			}
			want, err := unhiddenEntry(pf)
			if err != nil || want.Head != e.Head {
				for _, n := range used {
					fail(n, false, "--%s, which bd's command lookup reads here, changed: %q → %q", oneLine(e.Long), want.Head, e.Head)
				}
			}
		}
	}
	return out
}

// CheckFlagReuse checks every live visible flag of every path in R gc read
// help for against the full pinned flag set of that command (hidden flags
// and deprecated shorthands included): a flag matching a pinned hidden
// flag by long name must render as gc renders that flag unhidden (head and
// default); one matching a pinned flag only by shorthand fails. A flag
// matching a pinned visible flag by long name is CheckPinnedFlags' to
// judge; any other is new, which the rule allows.
func CheckFlagReuse(in SubsetInput) []SubsetFailure {
	var out []SubsetFailure
	for _, p := range in.sets().required {
		c := in.Inv.Command(p)
		if c == nil || c.DisableFlagParsing {
			continue
		}
		v, ok := in.view(p)
		if !ok {
			continue // CheckPinnedFlags reports it unseen
		}
		byLong, byShort := map[string]InventoryFlag{}, map[string]InventoryFlag{}
		for _, f := range in.Inv.Flags(p) {
			byLong[f.Name] = f
			if f.Shorthand != "" {
				byShort[f.Shorthand] = f
			}
		}
		for _, b := range []struct{ name, block string }{{"local", v.Flags}, {"inherited", v.GlobalFlags}} {
			entries, err := ParseFlagEntries(b.block)
			if err != nil {
				continue // CheckPinnedFlags fails the block
			}
			for _, e := range entries {
				fail := func(flag string, change FlagChange, format string, a ...any) {
					out = append(out, SubsetFailure{Rule: RuleFlagReuse, Path: p, Flag: flag, Block: b.name, Change: change, Detail: fmt.Sprintf(format, a...)})
				}
				if pf, ok := byLong[e.Long]; ok {
					if !pf.Hidden {
						continue
					}
					want, err := unhiddenEntry(pf)
					if err != nil {
						fail("--"+e.Long, FlagChangeUnreadable, "--%s reuses a pinned hidden flag gc cannot render", oneLine(e.Long))
						continue
					}
					if change, problem := flagChange(want, e, pf, false); problem != "" {
						fail("--"+e.Long, change, "--%s, a pinned hidden flag now shown, %s", oneLine(e.Long), problem)
					}
					continue
				}
				if pf, ok := byShort[e.Shorthand]; ok && e.Shorthand != "" {
					fail("-"+e.Shorthand, FlagChangeShorthandReuse, "new flag --%s reuses -%s, the shorthand of pinned --%s", oneLine(e.Long), oneLine(e.Shorthand), oneLine(pf.Name))
				}
			}
		}
	}
	return out
}

// tripwireWords is the tripwire's word list: words that name a store, a
// remote, a service or an identity. A new flag, command or alias with one
// of them as a whole word ("--remote-url", "repo_path", "connect") may
// select another store, which only a gc update can vet.
var tripwireWords = []string{
	"remote", "server", "url", "uri", "host", "port", "socket", "db", "database", "dsn",
	"backend", "repo", "path", "dir", "global", "profile", "connect", "login", "account",
	"token", "service", "workspace", "store", "endpoint", "addr", "address", "peer",
	"origin", "upstream", "namespace", "tenant", "org", "team", "shared", "proxy", "bdp",
	"federation", "mirror",
}

// TripwireWords returns the tripwire's word list, the words TripwireMatch
// is given.
func TripwireWords() []string { return slices.Clone(tripwireWords) }

// TripwirePolicy is everything the tripwire matches with, for the trust
// policy hash: every word, then each word matched at the start of a longer
// word ("prefix:" lines) and at its end ("suffix:" lines), so a change to
// any of these lists re-judges every binary.
func TripwirePolicy() []string {
	out := slices.Clone(tripwireWords)
	for _, w := range tripwirePrefixWords {
		out = append(out, "prefix:"+w)
	}
	for _, w := range tripwireSuffixWords {
		out = append(out, "suffix:"+w)
	}
	return out
}

// tripwirePrefixWords and tripwireSuffixWords are the words the tripwire
// also finds at the start or the end of a longer token, where that rarely
// names anything else: "hostname", "dbpath", "remoteurl"; "baseurl",
// "localhost", "workdir". A word is left out where common words start or
// end with it: port (export, import, report, support, transport), repo and
// dir as prefixes (report, direction, dirty), path as a prefix
// (pathfinder), store as a suffix (restore), org (organize, reorg), uri,
// team (steam), origin (original), global, shared.
var (
	tripwirePrefixWords = []string{
		"remote", "server", "url", "host", "socket", "db", "database", "dsn", "backend",
		"profile", "connect", "login", "account", "token", "service", "workspace", "store",
		"endpoint", "addr", "peer", "upstream", "namespace", "tenant", "proxy", "bdp",
		"federation", "mirror",
	}
	tripwireSuffixWords = []string{
		"remote", "server", "url", "host", "socket", "db", "database", "dsn", "backend",
		"repo", "path", "dir", "profile", "connect", "login", "account", "token", "service",
		"workspace", "endpoint", "addr", "address", "peer", "upstream", "namespace", "tenant",
		"proxy", "bdp", "federation", "mirror",
	}
)

// tripwireTokens splits a name into lower-case tokens: at '-', '_', '.',
// '/' and other non-alphanumerics, and at a camelCase boundary (a lower
// case letter or digit followed by an upper case one, or an upper case run
// followed by an upper and a lower case letter): "remoteURL" is remote and
// url, "dbPath" db and path, "x.server" x and server.
func tripwireTokens(name string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = nil
		}
	}
	rs := []rune(name)
	for i, r := range rs {
		isUpper := r >= 'A' && r <= 'Z'
		isLower := r >= 'a' && r <= 'z'
		isDigit := r >= '0' && r <= '9'
		if !isUpper && !isLower && !isDigit {
			flush()
			continue
		}
		if isUpper && len(cur) > 0 {
			prev := cur[len(cur)-1]
			prevUpper := prev >= 'A' && prev <= 'Z'
			nextLower := i+1 < len(rs) && rs[i+1] >= 'a' && rs[i+1] <= 'z'
			if !prevUpper || nextLower {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return out
}

// TripwireMatch returns the word of words that name holds, or "". name is
// split into tokens (tripwireTokens: at separators and camelCase
// boundaries, case-insensitive), and a token matches a word when it is the
// word, the word with a plural "s" or "es" ("hosts", "addresses"), or, for
// a word listed in tripwirePrefixWords or tripwireSuffixWords, a longer
// token that starts or ends with it, the rest at least two letters long
// ("hostname", "baseurl"). "remote-url" trips on remote; "report",
// "direction", "ghost", "dbg" and "pathfinder" trip on nothing.
func TripwireMatch(name string, words []string) string {
	toks := tripwireTokens(name)
	for _, tok := range toks {
		for _, w := range words {
			if tok == w || tok == w+"s" || tok == w+"es" {
				return w
			}
		}
	}
	for _, tok := range toks {
		for _, w := range words {
			switch {
			case len(tok) >= len(w)+2 && strings.HasPrefix(tok, w) && slices.Contains(tripwirePrefixWords, w):
				return w
			case len(tok) >= len(w)+2 && strings.HasSuffix(tok, w) && slices.Contains(tripwireSuffixWords, w):
				return w
			}
		}
	}
	return ""
}

// blockLongNames returns the long names of a flag block's entries, read
// leniently line by line (an entry's first line starts with pflag's head
// prefix), so a block gc cannot parse still shows its names.
func blockLongNames(block string) []string {
	var out []string
	for _, line := range strings.Split(block, "\n") {
		if !isFlagEntryStart(line) {
			continue
		}
		_, rest, ok := strings.Cut(line, "--")
		if !ok {
			continue
		}
		if end := strings.IndexAny(rest, " [="); end >= 0 {
			rest = rest[:end]
		}
		if rest != "" {
			out = append(out, rest)
		}
	}
	return out
}

// CheckTripwire looks at every new name in the walked tree, relative to
// in.Inv: flags no pinned flag of their command has by long name, commands
// a listing adds, and aliases a walked pinned command adds. One whose words
// include a tripwire word fails.
func CheckTripwire(in SubsetInput) []SubsetFailure {
	var out []SubsetFailure
	trip := func(path, flag, what, name string) {
		if w := TripwireMatch(name, in.Words); w != "" {
			out = append(out, SubsetFailure{Rule: RuleTripwire, Path: path, Flag: flag, Detail: fmt.Sprintf("new %s %s looks like a store or remote selector (%q)", what, oneLine(name), w)})
		}
	}
	for _, p := range slices.Sorted(mapsKeys(in.Live)) {
		v := in.Live[p]
		pinnedCmd := in.Inv.Command(p)
		for _, sub := range v.Subcommands {
			if !slices.Contains(in.Inv.Subcommands(p), sub) {
				trip(p, "", "command", sub)
			}
		}
		if pinnedCmd != nil {
			for _, a := range v.Aliases {
				if !slices.Contains(pinnedCmd.Aliases, a) {
					trip(p, "", "alias", a)
				}
			}
		}
		// A command the inventory lacks (walked because another pinned build
		// has it) inherits its nearest pinned ancestor's flags.
		known := p
		for in.Inv.Command(known) == nil && known != "" {
			known, _ = splitParent(known)
		}
		for _, block := range []string{v.Flags, v.GlobalFlags} {
			for _, long := range blockLongNames(block) {
				if _, ok := in.Inv.inventoryFlagOf(known, long); ok {
					continue
				}
				trip(p, "--"+long, "flag", "--"+long)
			}
		}
	}
	return dedupeFailures(out)
}

// dedupeFailures drops repeats (a new root persistent flag shows in every
// command's inherited block), keeping the first.
func dedupeFailures(in []SubsetFailure) []SubsetFailure {
	seen := map[string]bool{}
	var out []SubsetFailure
	for _, f := range in {
		key := string(f.Rule) + "\x00" + f.Flag + "\x00" + f.Detail
		if f.Flag == "" {
			key += "\x00" + f.Path
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	return out
}

// SubsetGate is the scope gate's answer for a reported version: the one
// inventory the pinned-subset rule may judge a binary against, or why none.
type SubsetGate struct {
	// Inv is the newest pinned OSS build of the version's series, when the
	// version is at or above it; nil otherwise.
	Inv *Inventory
	// Series is the version's major.minor, "" when it does not parse.
	Series string
	// Reason says why Inv is nil: SubsetGateUnreadable, SubsetGateNoSeries
	// or SubsetGateBelowPin.
	Reason SubsetGateReason
}

// SubsetGateReason is why the scope gate admits no inventory.
type SubsetGateReason string

// The scope gate's refusals.
const (
	SubsetGateUnreadable SubsetGateReason = "unreadable"
	SubsetGateNoSeries   SubsetGateReason = "no-series"
	SubsetGateBelowPin   SubsetGateReason = "below-pin"
	// SubsetGateUnsupported: the series' newest pin is not one gc
	// supports (an older series it still admits on an exact match only).
	SubsetGateUnsupported SubsetGateReason = "unsupported-series"
	// SubsetGateEnterpriseBuild: the binary's build info says it is an
	// Enterprise build, which is admitted on an exact match only.
	SubsetGateEnterpriseBuild SubsetGateReason = "enterprise-build"
)

// SubsetCandidate is the scope gate. The pinned-subset rule applies to a
// binary only when its reported version is a full semantic version
// (CompareBdVersions' parse), in the series (major.minor) of a pinned OSS
// build, and at or above the newest pinned OSS build of that series, which
// is the one inventory it is judged against, and that pin is one of
// supported (the pins gc supports and names in its remedies). Enterprise
// inventories are never candidates: an Enterprise build's version says
// nothing about its tree, so they admit exact matches only.
func SubsetCandidate(version string, supported []*Inventory) SubsetGate {
	series, err := BdVersionSeries(version)
	if err != nil {
		return SubsetGate{Reason: SubsetGateUnreadable}
	}
	var newest *Inventory
	for _, inv := range Inventories() {
		if inv.Enterprise() {
			continue
		}
		if s, err := BdVersionSeries(inv.PinnedVersion()); err != nil || s != series {
			continue
		}
		if newest == nil {
			newest = inv
			continue
		}
		if c, err := CompareBdVersions(inv.PinnedVersion(), newest.PinnedVersion()); err == nil && c > 0 {
			newest = inv
		}
	}
	if newest == nil {
		return SubsetGate{Series: series, Reason: SubsetGateNoSeries}
	}
	if !slices.Contains(supported, newest) {
		return SubsetGate{Series: series, Reason: SubsetGateUnsupported}
	}
	if c, err := CompareBdVersions(version, newest.PinnedVersion()); err != nil || c < 0 {
		return SubsetGate{Series: series, Reason: SubsetGateBelowPin}
	}
	return SubsetGate{Inv: newest, Series: series}
}

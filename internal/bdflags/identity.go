package bdflags

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

// Identity: gc credits a help output to a command path only when bd's own
// router says which command answered. A walk reads `bd <path> --help` and
// files the output under <path>; nothing in the flag blocks or the listing
// says that <path> is the command that printed it. A new or hidden sibling
// whose alias captures a word (cobra's findNext takes the first command, in
// registration order, whose name or alias matches), a same-name sibling
// registered first, or a command that no longer parses flags (so --help is an
// argument, and its Run runs) would answer instead. Cobra's Usage section
// names the command that answered by its canonical path, so:
//
//   - I1: every walked path p, and every path of the identity set (R plus
//     every pinned child of a forwarding parent, IdentitySet), must answer
//     `bd <p> --help` with cobra Usage sections that all name it: each
//     section has a line "bd <p>" or one starting "bd <p> ". Every pinned
//     alias of a command in R, probed as `bd <parent path> <alias> --help`,
//     must answer as its canonical path the same way. A missing Usage
//     section fails, and so does a Usage section that names anything else
//     (bd prints a command's Long text before cobra's usage, so a line
//     "  bd <word>" elsewhere in the output proves nothing). No walked
//     listing may name a word twice, by name or by a walked child's alias.
//   - I2: the root's usage lines must show the pinned root's runnable state:
//     "bd [flags]" when the pinned root is runnable, "bd [command]" when it
//     has subcommands. gc forwards bare `gc bd` and `gc bd --json`, which
//     bd's root runs only when it is runnable.

// AnswersAs reports whether the help's Usage sections name path: there is at
// least one, and each has a line that is "bd <path>" or starts with
// "bd <path> ".
func (v HelpView) AnswersAs(path string) bool {
	if len(v.Usage) == 0 {
		return false
	}
	want := usageName(path)
	for _, block := range v.Usage {
		if !slices.ContainsFunc(block, func(l string) bool { return l == want || strings.HasPrefix(l, want+" ") }) {
			return false
		}
	}
	return true
}

// usageName is how cobra's usage line names path: "bd" for the root, else
// "bd <path>".
func usageName(path string) string {
	return strings.TrimSpace(usageRoot + " " + path)
}

// usageRoot is bd's root command name, which every usage line starts with.
const usageRoot = "bd"

// RouteSets returns, for the paths gc forwards (allowlisted), the required
// set R: every allowlisted path this inventory has, plus every ancestor, the
// root included; and the forwarding parents F: the allowlisted paths with
// children in the pinned tree (hidden children included). Both are sorted.
func (inv *Inventory) RouteSets(allowlisted []string) (required, forwardingParents []string) {
	r := map[string]bool{}
	for _, p := range allowlisted {
		if inv.Command(p) == nil {
			continue
		}
		if len(inv.Subcommands(p)) > 0 {
			forwardingParents = append(forwardingParents, p)
		}
		for cur := p; ; cur, _ = splitParent(cur) {
			r[cur] = true
			if cur == "" {
				break
			}
		}
	}
	for p := range r {
		required = append(required, p)
	}
	sort.Strings(required)
	sort.Strings(forwardingParents)
	return required, forwardingParents
}

// IdentitySet is every path that must prove its identity: R, plus every
// pinned child (hidden ones included) of each forwarding parent in F. gc
// forwards `bd P <word> ...` for a forwarding parent P, so every word under P
// must route where the pinned tree says, including the children gc does not
// forward: a child that stopped parsing flags lists no aliases, which
// equals a pinned empty alias list, yet its alias could capture a word.
func (inv *Inventory) IdentitySet(required, forwardingParents []string) []string {
	set := map[string]bool{}
	for _, p := range required {
		set[p] = true
	}
	for _, p := range forwardingParents {
		for _, c := range inv.Subcommands(p) {
			set[p+" "+c] = true
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// AliasProbe is one spelling a walk runs --help through beyond the walk
// itself: Path ("dep rm") must answer as Canonical ("dep remove"). A probe
// whose Path equals Canonical reads an identity-set path the walk did not
// list (a hidden child of a forwarding parent).
type AliasProbe struct {
	Path      string `json:"path"`
	Canonical string `json:"canonical"`
}

// AliasProbes returns a probe for every pinned alias of every command in
// required, sorted by path. required is closed under ancestors (RouteSets),
// so this is every alias of every word on a route to a forwarded command. A
// command bd does not parse flags for (in any pinned inventory) is not
// probed: --help would be its argument, and its Run would run.
func (inv *Inventory) AliasProbes(required []string) []AliasProbe {
	var out []AliasProbe
	for _, p := range required {
		c := inv.Command(p)
		if p == "" || c == nil || SkipUnparsedHelp(p) {
			continue
		}
		parent, _ := splitParent(p)
		for _, a := range c.Aliases {
			out = append(out, AliasProbe{Path: strings.TrimSpace(parent + " " + a), Canonical: p})
		}
	}
	return sortProbes(out)
}

// IdentityProbes is the probe set a walk of live runs for inv: AliasProbes
// of R, plus a self-probe for every identity-set path the walk did not read
// and bd parses flags for. (An identity-set path bd does not parse flags
// for cannot prove its identity, and CheckIdentity fails it.)
func (inv *Inventory) IdentityProbes(identity, required []string, live HelpTree) []AliasProbe {
	out := inv.AliasProbes(required)
	for _, p := range identity {
		if _, walked := live[p]; walked || inv.Command(p) == nil || SkipUnparsedHelp(p) {
			continue
		}
		out = append(out, AliasProbe{Path: p, Canonical: p})
	}
	return sortProbes(out)
}

func sortProbes(out []AliasProbe) []AliasProbe {
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return slices.CompactFunc(out, func(a, b AliasProbe) bool { return a == b })
}

// ProbeAnswer is what one probe printed, or the error running it.
type ProbeAnswer struct {
	View HelpView
	Err  error
}

// ProbeExit is a ProbeAnswer's Err for a probe bd ran to completion and
// exited non-zero (an alias or command it does not have): an answer, which
// fails the identity check, not a failure to run.
type ProbeExit struct {
	// Code is bd's exit status.
	Code int
	// Line is the first line of what bd printed that says why ("unknown
	// command "done" for "bd""), "" when it printed none.
	Line string
}

func (e ProbeExit) Error() string {
	if e.Line == "" {
		return fmt.Sprintf("bd exited %d", e.Code)
	}
	return fmt.Sprintf("bd exited %d: %s", e.Code, e.Line)
}

// IdentityFailure is one path whose help did not identify it.
type IdentityFailure struct {
	// Kind is which check failed.
	Kind IdentityKind
	// Path is the probed spelling ("done", "dep rm", or a walked path); for
	// a duplicate word, the child path listed under the duplicate.
	Path string
	// Word is the duplicated word, for a duplicate.
	Word string
	// Detail is one line saying what answered instead.
	Detail string
}

// IdentityKind names the identity check an IdentityFailure failed.
type IdentityKind string

// The identity checks.
const (
	// IdentityUsage: a walked path whose help answers as another (I1).
	IdentityUsage IdentityKind = "usage"
	// IdentityDuplicate: a walked listing names a word twice.
	IdentityDuplicate IdentityKind = "duplicate"
	// IdentityUnproven: an identity-set path neither walked nor probed.
	IdentityUnproven IdentityKind = "unproven"
	// IdentityProbe: a probe that was not run, did not answer, or answered
	// as another (I1).
	IdentityProbe IdentityKind = "probe"
	// IdentityRoot: the root's runnable state differs from the pin (I2).
	IdentityRoot IdentityKind = "root"
	// IdentityShape: a walked path's help is not cobra's shape for the
	// pinned command (helpShapeFailure), so gc cannot read it (I1).
	IdentityShape IdentityKind = "shape"
)

func (f IdentityFailure) String() string { return f.Detail }

// IdentityResult is CheckIdentity's verdict.
type IdentityResult struct {
	// Failures are the I1 and I2 failures: walked paths (sorted), duplicate
	// words, unverifiable identity-set paths, probes, then the root's
	// runnable state.
	Failures []IdentityFailure
	// Paths and Probes count what was checked.
	Paths, Probes int
	// RootUsage is the live root's usage lines; RootUsageOK is I2.
	RootUsage   []string
	RootUsageOK bool
}

// OK reports that every check held.
func (r IdentityResult) OK() bool { return len(r.Failures) == 0 }

// CheckIdentity checks I1 for every walked path of live, for every path of
// identity, and for every probe, and I2 for the root, against inv.
func CheckIdentity(inv *Inventory, live HelpTree, identity []string, probes []AliasProbe, answers map[string]ProbeAnswer) IdentityResult {
	var res IdentityResult
	fail := func(kind IdentityKind, path, format string, a ...any) {
		res.Failures = append(res.Failures, IdentityFailure{Kind: kind, Path: path, Detail: fmt.Sprintf(format, a...)})
	}
	failDup := func(w, child, format string, a ...any) {
		fail(IdentityDuplicate, child, format, a...)
		res.Failures[len(res.Failures)-1].Word = w
	}
	paths := slices.Sorted(mapsKeys(live))
	for _, p := range paths {
		res.Paths++
		if f, bad := identityFailure(p, p, live[p]); bad {
			f.Kind = IdentityUsage
			res.Failures = append(res.Failures, f)
		} else if detail := inv.helpShapeFailure(p, p, live[p]); detail != "" {
			fail(IdentityShape, p, "%s", detail)
		}
	}
	for _, p := range paths {
		seen := map[string]string{}
		for _, sub := range live[p].Subcommands {
			child := strings.TrimSpace(p + " " + sub)
			words := append([]string{sub}, live[child].Aliases...)
			for _, w := range words {
				if prev, dup := seen[w]; dup {
					if prev == child {
						failDup(w, child, "%q is listed twice under %q: bd runs whichever was registered first", w, orRoot(p))
					} else {
						failDup(w, child, "%q names both %q and %q under %q: bd runs whichever was registered first", w, prev, child, orRoot(p))
					}
					continue
				}
				seen[w] = child
			}
		}
	}
	probed := map[string]bool{}
	for _, pr := range probes {
		if pr.Path == pr.Canonical {
			probed[pr.Path] = true
		}
	}
	for _, p := range identity {
		if _, walked := live[p]; !walked && !probed[p] && inv.Command(p) != nil {
			fail(IdentityUnproven, p, "%q was neither walked nor probed, so its identity is unproven (bd does not parse its flags in a pinned inventory, or it is missing)", p)
		}
	}
	for _, pr := range probes {
		res.Probes++
		a, ok := answers[pr.Path]
		switch {
		case !ok:
			fail(IdentityProbe, pr.Path, "%q (for %q) was not probed", pr.Path, pr.Canonical)
		case a.Err != nil:
			if exit := (ProbeExit{}); errors.As(a.Err, &exit) {
				fail(IdentityProbe, pr.Path, "%q did not answer --help (%v)", pr.Path, exit)
				break
			}
			fail(IdentityProbe, pr.Path, "%q (for %q) did not answer --help: %v", pr.Path, pr.Canonical, a.Err)
		default:
			if f, bad := identityFailure(pr.Path, pr.Canonical, a.View); bad {
				f.Kind = IdentityProbe
				res.Failures = append(res.Failures, f)
			} else if detail := inv.helpShapeFailure(pr.Path, pr.Canonical, a.View); detail != "" {
				fail(IdentityProbe, pr.Path, "%s", detail)
			} else if _, alias := splitParent(pr.Path); pr.Path != pr.Canonical && !slices.Contains(a.View.Aliases, alias) {
				// The command answering an alias lists that alias.
				fail(IdentityProbe, pr.Path, "%q answers as %q but its Aliases line does not list %q", pr.Path, usageName(pr.Canonical), alias)
			}
		}
	}
	res.RootUsageOK = true
	if root, ok := live[""]; ok {
		res.RootUsage = slices.Concat(root.Usage...)
		wantRun, wantSubs := inv.rootUsageShape()
		for _, block := range root.Usage {
			if gotRun, gotSubs := rootUsageShape(block); gotRun != wantRun || gotSubs != wantSubs {
				res.RootUsageOK = false
				fail(IdentityRoot, "", "the root's usage is %q, not %q (runnable %v, pinned %v)", block, pinnedRootUsage(wantRun, wantSubs), gotRun, wantRun)
				break
			}
		}
	}
	return res
}

func orRoot(p string) string {
	if p == "" {
		return "bd"
	}
	return p
}

// identityFailure checks that view, the help printed for spelling, answers
// as canonical: every Usage section names canonical's path, and, when the
// help has an Aliases line, that line's first name is canonical's own name.
// The first name is cobra's Name(): the command's Use up to its first space.
// A Use holding a newline reshapes the usage line and can split the Aliases
// line, so this check alone does not hold for a Use that starts with the
// canonical name ("close\nx y"). CheckIdentity therefore also requires the
// help answering an alias probe to list that alias on its Aliases line,
// which such a split line does not.
func identityFailure(spelling, canonical string, view HelpView) (IdentityFailure, bool) {
	want := usageName(canonical)
	if view.AnswersAs(canonical) {
		if _, leaf := splitParent(canonical); canonical != "" && view.Name != "" && view.Name != leaf {
			return IdentityFailure{Path: spelling, Detail: fmt.Sprintf("%q answers as %q by its Aliases line, not %q", spelling, view.Name, want)}, true
		}
		return IdentityFailure{}, false
	}
	if len(view.Usage) == 0 {
		return IdentityFailure{Path: spelling, Detail: fmt.Sprintf("%q printed no Usage section, so it is not answering as %q (bd may no longer parse its flags)", spelling, want)}, true
	}
	got := ""
	for _, block := range view.Usage {
		if len(block) == 0 {
			got = "an empty Usage section"
			break
		}
		if !slices.ContainsFunc(block, func(l string) bool { return l == want || strings.HasPrefix(l, want+" ") }) {
			got = fmt.Sprintf("%q", block[0])
			break
		}
	}
	return IdentityFailure{Path: spelling, Detail: fmt.Sprintf("%q answers as %s, not %q", spelling, got, want)}, true
}

// helpShapeFailure checks that view, the help printed for spelling, has
// cobra's shape for the pinned command canonical: no Problems (ParseHelp),
// one Usage section, every Usage line starting with "bd ", and exactly the
// lines cobra prints for the pinned command: a use line ("bd <path>" or
// "bd <path> ...") when it is runnable, and "bd <path> [command]" when it
// has visible subcommands, nothing else. A Use holding a newline, a usage
// line naming another command, or a "[command]" line on a pinned leaf all
// fail. It returns "" when the shape holds or canonical is not a command
// of inv, else one line saying what differs.
func (inv *Inventory) helpShapeFailure(spelling, canonical string, view HelpView) string {
	if len(view.Problems) > 0 {
		return fmt.Sprintf("%q printed a help gc cannot read as cobra's: %s", spelling, view.Problems[0])
	}
	c := inv.Command(canonical)
	if c == nil {
		return ""
	}
	if len(view.Usage) != 1 {
		return fmt.Sprintf("%q printed %d Usage sections, not one", spelling, len(view.Usage))
	}
	want := usageName(canonical)
	pinnedView, ok := inv.fullHelpTree()[canonical]
	wantSubs := ok && len(pinnedView.Subcommands) > 0
	var uses, subs int
	for _, l := range view.Usage[0] {
		switch {
		case !strings.HasPrefix(l, usageRoot+" ") && l != usageRoot:
			return fmt.Sprintf("%q printed the usage line %q, which does not start with %q", spelling, l, usageRoot+" ")
		case l == want+" [command]":
			subs++
		case l == want || strings.HasPrefix(l, want+" "):
			uses++
		default:
			return fmt.Sprintf("%q printed the usage line %q, which does not name %q", spelling, l, want)
		}
	}
	wantUses := 0
	if c.Runnable {
		wantUses = 1
	}
	wantSubLines := 0
	if wantSubs {
		wantSubLines = 1
	}
	if uses != wantUses || subs != wantSubLines {
		return fmt.Sprintf("%q printed %q, not the pinned usage shape of %q (runnable %v, subcommands %v)", spelling, view.Usage[0], want, c.Runnable, wantSubs)
	}
	// A help topic is listed by its full path: this command's, then one
	// word.
	for _, topic := range view.Topics {
		if parent, _ := splitParent(strings.TrimPrefix(topic, usageRoot+" ")); usageName(parent) != want || strings.Count(topic, " ") != strings.Count(want, " ")+1 {
			return fmt.Sprintf("%q lists the help topic %q, which is not a child of %q", spelling, topic, want)
		}
	}
	// cobra's footer: once, naming the command's own path, exactly when it
	// has visible subcommands.
	footer := `Use "` + want + ` [command] --help" for more information about a command.`
	switch {
	case wantSubs && (len(view.Footers) != 1 || view.Footers[0] != footer):
		return fmt.Sprintf("%q printed the footers %q, not cobra's %q", spelling, view.Footers, footer)
	case !wantSubs && len(view.Footers) > 0:
		return fmt.Sprintf("%q printed a footer %q, which cobra prints only for a command with subcommands", spelling, view.Footers[0])
	}
	return ""
}

// rootUsageShape reads the root's runnable state from one usage section: a
// "bd [command]" line means subcommands; any other "bd ..." line is the use
// line cobra prints only for a runnable command.
func rootUsageShape(block []string) (runnable, subcommands bool) {
	for _, l := range block {
		switch {
		case l == "bd [command]":
			subcommands = true
		case l == "bd" || strings.HasPrefix(l, "bd "):
			runnable = true
		}
	}
	return runnable, subcommands
}

// rootUsageShape is the pinned root's: its Runnable flag, and whether it has
// visible subcommands.
func (inv *Inventory) rootUsageShape() (runnable, subcommands bool) {
	return inv.Command("").Runnable, len(inv.HelpTree()[""].Subcommands) > 0
}

func pinnedRootUsage(runnable, subcommands bool) []string {
	var out []string
	if runnable {
		out = append(out, "bd [flags]")
	}
	if subcommands {
		out = append(out, "bd [command]")
	}
	return out
}

// BuildMirror returns a fresh mirror of the inventory's cobra tree, as
// Resolve looks commands up in, with each command's path: for in-process
// fakes of bd (a test can mutate the tree and run cobra's ExecuteC on it,
// which gives bd's real routing, help and usage). Like bd's own tree before
// it runs, it has no default help flags: ExecuteC adds one to the command it
// found.
func (inv *Inventory) BuildMirror() (*cobra.Command, map[*cobra.Command]string) {
	return inv.buildCobraLookup()
}

// vettedParsers are the cobra and pflag gc's mirror resolves argv and
// renders help with (go.mod; TestInventoryProvenanceMatchesGoMod keeps
// them equal to go.mod and go.sum), with each module's go.sum h1 checksum.
var vettedParsers = []VettedParser{
	{Path: "github.com/spf13/cobra", Version: "v1.10.2", Sum: "h1:DMTTonx5m65Ic0GOoRY2c16WCbHxOOw6xxezuLaBpcU="},
	{Path: "github.com/spf13/pflag", Version: "v1.0.10", Sum: "h1:4EBh2KAYBwaONj6b2Ye1GiHfwjqyROoF4RwYO+vPwFk="},
}

// VettedParser is one module of the vetted parser set.
type VettedParser struct {
	Path, Version, Sum string
}

// VettedParsers returns the vetted parser set: the modules a bd binary
// must be built with, by path, version and checksum.
func VettedParsers() []VettedParser { return slices.Clone(vettedParsers) }

// VettedParserSet is the vetted parser set as "module version h1:sum"
// lines. The trust policy hash covers it: a gc built with another set
// re-judges every binary.
func VettedParserSet() []string {
	out := make([]string, 0, len(vettedParsers))
	for _, p := range vettedParsers {
		out = append(out, p.Path+" "+p.Version+" "+p.Sum)
	}
	return out
}

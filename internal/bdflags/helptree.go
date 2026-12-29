package bdflags

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/spf13/cobra"
)

// The bd trust policy matches COMMAND TREES, not version strings: OSS main
// reports 1.3.2 with a tree different from the tag's, and the pinned
// Enterprise build reports 1.3.0 like OSS 1.3.0, so a version line cannot
// say which commands and flags a binary has. gc accepts a bd only when the
// binary's visible command tree equals the visible projection of a pinned
// inventory, and then applies that inventory's decisions.
//
// The live tree comes from bd's --help output (WalkHelp), the only structural
// view bd exposes today. It shows every visible command, alias and flag with
// pflag's own rendering of the flag (shorthand, type or backticked value name,
// NoOptDefVal, non-zero default, usage), so the comparison is exact on
// everything visible. Hidden commands and flags are not in --help: those come
// from the pinned inventory, which is dumped from bd's source
// (inventorygen/generate.sh). The proposed `bd __command-tree --json` would let
// gc compare hidden elements too (see the PR body).

// HelpView is one command's visible help structure.
type HelpView struct {
	Aliases     []string `json:"aliases,omitempty"`
	Subcommands []string `json:"subcommands,omitempty"`
	Flags       string   `json:"flags,omitempty"`
	GlobalFlags string   `json:"global_flags,omitempty"`
	// Usage is every Usage section's lines, trimmed, one slice per section
	// ("bd close [id...] [flags]"; "bd mol [command]"): the command that
	// answered, as bd's router names it. It is identity evidence
	// (CheckIdentity), not tree structure: it is left out of Fingerprint
	// and of the exact comparison, because the inventory does not record a
	// command's Use text, so gc cannot render the args part ("[id...]") of a
	// pinned usage line.
	Usage [][]string `json:"-"`
	// Name is the first name on the Aliases line: the answering command's
	// own name (cobra's NameAndAliases), "" when the help lists no aliases.
	// Identity evidence too, out of the fingerprint and the comparison.
	Name string `json:"-"`
	// Problems are what makes the help unreadable as cobra's (ParseHelp):
	// a structural section twice or before Usage, or a command-listing line
	// gc cannot read. CheckIdentity fails a help with any. Out of the
	// fingerprint and the comparison.
	Problems []string `json:"-"`
	// Footers are the lines read as cobra's footer (`Use "bd <path>
	// [command] --help" for more information about a command.`), which
	// cobra prints once, for a command with visible subcommands, naming its
	// own path; the identity check holds them to that. Out of the
	// fingerprint and the comparison.
	Footers []string `json:"-"`
	// Topics are the command paths an "Additional help topics" section
	// lists (cobra prints a help-topic child, one with no Run and no
	// runnable descendant, there by its full path); each one's last word
	// is in Subcommands too, and the identity check holds the rest of the
	// path to the command's own. Out of the fingerprint and the comparison.
	Topics []string `json:"-"`
}

// HelpTree is a bd binary's visible command tree, by command path ("" is
// the root). Commands bd does not parse flags for (DisableFlagParsing, e.g.
// mail) are left out: their --help is not cobra's.
type HelpTree map[string]HelpView

// Fingerprint returns a stable hash of the tree.
func (t HelpTree) Fingerprint() string {
	data, _ := json.Marshal(t) // map keys marshal sorted
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// normalizeHelpBlock trims trailing whitespace from each line and blank lines
// from both ends, as cobra's template does.
func normalizeHelpBlock(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

var helpTreeOnce sync.Map // *Inventory → HelpTree

// HelpTree returns the visible projection of the inventory: what bd's --help
// shows for every visible command, rendered by the same cobra and pflag bd
// uses from the inventory's flags (usage, defaults, NoOptDefVal, hidden).
func (inv *Inventory) HelpTree() HelpTree {
	if cached, ok := helpTreeOnce.Load(inv); ok {
		return cached.(HelpTree)
	}
	root, byCmd := inv.buildCobra()
	tree := HelpTree{}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		p := byCmd[c]
		if inv.byPath[p].DisableFlagParsing {
			return
		}
		tree[p] = helpViewOf(c)
		for _, sub := range c.Commands() {
			if sub.IsAvailableCommand() {
				walk(sub)
			}
		}
	}
	walk(root)
	helpTreeOnce.Store(inv, tree)
	return tree
}

// helpViewOf is what c's --help shows, as HelpTree renders it.
func helpViewOf(c *cobra.Command) HelpView {
	v := HelpView{Aliases: slices.Sorted(slices.Values(c.Aliases))}
	for _, sub := range c.Commands() {
		if sub.IsAvailableCommand() {
			v.Subcommands = append(v.Subcommands, sub.Name())
		}
	}
	sort.Strings(v.Subcommands)
	if c.HasAvailableLocalFlags() {
		v.Flags = normalizeHelpBlock(c.LocalFlags().FlagUsages())
	}
	if c.HasAvailableInheritedFlags() {
		v.GlobalFlags = normalizeHelpBlock(c.InheritedFlags().FlagUsages())
	}
	if len(v.Aliases) == 0 {
		v.Aliases = nil
	}
	v.Usage = [][]string{usageLines(c)}
	return v
}

var fullHelpTreeOnce sync.Map // *Inventory → HelpTree

// fullHelpTree is HelpTree with the hidden commands too: what `bd <path>
// --help` shows for every command bd parses flags for, listed or not (a
// hidden command still answers its own --help).
func (inv *Inventory) fullHelpTree() HelpTree {
	if cached, ok := fullHelpTreeOnce.Load(inv); ok {
		return cached.(HelpTree)
	}
	_, byCmd := inv.buildCobra()
	tree := HelpTree{}
	for c, p := range byCmd {
		if !inv.byPath[p].DisableFlagParsing {
			tree[p] = helpViewOf(c)
		}
	}
	fullHelpTreeOnce.Store(inv, tree)
	return tree
}

// usageLines is what cobra's default usage template prints under Usage:
// the use line when the command is runnable, and "<path> [command]" when it
// has available subcommands.
func usageLines(c *cobra.Command) []string {
	var out []string
	if c.Runnable() {
		out = append(out, c.UseLine())
	}
	if c.HasAvailableSubCommands() {
		out = append(out, c.CommandPath()+" [command]")
	}
	return out
}

// helpSectionRE matches a help section header: an unindented line ending in
// ":".
var helpSectionRE = regexp.MustCompile(`^[A-Za-z][^:]*:$`)

// helpCommandLineRE matches one command line of a command listing.
var helpCommandLineRE = regexp.MustCompile(`^  ([A-Za-z0-9_][A-Za-z0-9_-]*)(\s|$)`)

// helpStructuralSections are the sections cobra's help template prints at
// most once each, after the command's Long text: the ones gc reads the
// command's identity, flags and children from.
var helpStructuralSections = map[string]bool{
	"Usage": true, "Aliases": true, "Flags": true, "Global Flags": true,
	"Available Commands": true, "Additional Commands": true,
}

// helpFooterRE matches the shape of cobra's footer line, printed for a
// command with subcommands: `Use "bd <path> [command] --help" for more
// information about a command.`. The identity check holds the path to the
// command's own (helpShapeFailure).
var helpFooterRE = regexp.MustCompile(`^Use "[^"]*\[command\] --help" for more information about a command\.$`)

// helpTopicLineRE matches the start of one line of an "Additional help
// topics" section: the topic's full command path, starting at bd's root,
// then its short description.
var helpTopicLineRE = regexp.MustCompile(`^  bd [A-Za-z0-9_]`)

// helpCommandNameRE matches a command name.
var helpCommandNameRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*$`)

// aliasesLineRE matches the one line of cobra's Aliases section: the
// command's name and aliases, comma-separated.
var aliasesLineRE = regexp.MustCompile(`^  [^\s,]+(, [^\s,]+)*$`)

// ParseHelp reads one `bd <path> --help` output into its visible structure.
// At the root, every section other than the known non-command ones lists
// commands (bd groups its root commands under titled sections); below the
// root, so does every section after Usage that is not one of cobra's own
// (cobra prints a command's grouped children under each group's title,
// verbatim, and the rest under "Additional Commands").
//
// A Flags or Global Flags block ends at a blank line only when the next
// non-blank line is not indented. pflag indents every continuation line of a
// flag's usage to the text column, and a usage holding an empty line renders
// as a whitespace-only line inside the entry; what follows a block (the next
// section header, `Use "bd [command] --help"...`) is never indented. The
// blank line stays in the block, as normalizeHelpBlock(FlagUsages()) keeps it
// in the pinned projection and ParseFlagEntries reads it as a continuation.
//
// Every Usage section's lines are kept (HelpView.Usage), each section from
// its "Usage:" header to the next blank line or header. A help that is not
// cobra's shape for gc's reading is recorded in Problems:
//   - a structural section (Usage, Aliases, Flags, Global Flags, Available
//     Commands, Additional Commands) twice, or one before Usage (bd prints a
//     command's Long text first, and text there must not be read as the
//     command's structure);
//   - after Usage, an Examples section (no pinned bd build prints one, and
//     its text must not be read as structure), an "Additional help topics"
//     section before the flag blocks, an Aliases section that is not one
//     comma-separated line, an indented line outside any section, and an
//     unindented line that is neither a header gc reads nor cobra's footer
//     (a command group's title gc cannot tell from text; the lines under it
//     are still read as that group's listing);
//   - a line of a command listing after Usage that is not a command line.
func ParseHelp(out string, root bool) HelpView {
	var v HelpView
	section := ""
	seen := map[string]bool{}
	afterUsage, seenFlags := false, false
	problem := func(format string, a ...any) { v.Problems = append(v.Problems, fmt.Sprintf(format, a...)) }
	var flags, global []string
	var topics [][]string
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		header := helpSectionRE.MatchString(line)
		if !header && afterUsage && line != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") && section != "Flags" && section != "Global Flags" {
			if helpFooterRE.MatchString(line) {
				v.Footers = append(v.Footers, line)
				section = ""
				continue
			}
			// A command group's title gc cannot read as a header.
			problem("the line %q after the Usage section is neither a section header gc reads nor cobra's footer", line)
			section = line
			continue
		}
		if header {
			section = strings.TrimSuffix(line, ":")
			if helpStructuralSections[section] {
				switch {
				case seen[section]:
					problem("the %q section appears twice", section)
				case !afterUsage && section != "Usage":
					problem("the %q section appears before the Usage section", section)
				}
				seen[section] = true
			}
			if afterUsage {
				switch section {
				case "Examples":
					problem("the help prints an Examples section after its Usage section")
				case "Additional help topics":
					if !seenFlags {
						problem("the %q section appears before the flag blocks", section)
					}
				case "Flags", "Global Flags":
					seenFlags = true
				}
			}
			if section == "Usage" {
				v.Usage = append(v.Usage, []string{})
				afterUsage = true
			}
			continue
		}
		if strings.TrimSpace(line) == "" {
			switch section {
			case "Flags", "Global Flags":
				if !continuesFlagBlock(lines[i+1:]) {
					section = ""
					continue
				}
				if section == "Flags" {
					flags = append(flags, line)
				} else {
					global = append(global, line)
				}
			case "Aliases", "Usage":
				section = ""
			}
			continue
		}
		switch section {
		case "Aliases":
			if !aliasesLineRE.MatchString(line) {
				problem("the Aliases section's line %q is not a comma-separated list of names", line)
			}
			names := strings.Split(strings.TrimSpace(line), ",")
			v.Name = strings.TrimSpace(names[0])
			for _, n := range names[1:] {
				if n = strings.TrimSpace(n); n != "" {
					v.Aliases = append(v.Aliases, n)
				}
			}
			section = "Aliases (read)"
		case "Aliases (read)":
			problem("the Aliases section has more than one line: %q", line)
		case "Usage":
			last := len(v.Usage) - 1
			v.Usage[last] = append(v.Usage[last], strings.TrimSpace(line))
		case "Flags":
			flags = append(flags, line)
		case "Global Flags":
			global = append(global, line)
		case "Examples":
		case "Additional help topics":
			// cobra lists a help-topic child here by its full path:
			// `  bd <path> <name>   <short>`. It is a child like any
			// other, which bd's lookup routes a word to.
			if helpTopicLineRE.MatchString(line) && (root || afterUsage) {
				topics = append(topics, strings.Fields(line))
			} else if afterUsage {
				problem("a line of the %q listing is not a help topic line: %q", section, line)
			}
		case "":
			if afterUsage {
				problem("the line %q after the Usage section is in no section", line)
			}
		default:
			listing := root || afterUsage
			if !listing {
				continue
			}
			if m := helpCommandLineRE.FindStringSubmatch(line); m != nil {
				v.Subcommands = append(v.Subcommands, m[1])
			} else if afterUsage {
				problem("a line of the %q listing is not a command line: %q", section, line)
			}
		}
	}
	// A topic line is the topic's full path, padded, then its short text
	// (one space apart when it is the only topic). The command's own path
	// is the words the line shares with the first usage line; the next word
	// is the topic's name.
	var own []string
	if len(v.Usage) > 0 && len(v.Usage[0]) > 0 {
		own = strings.Fields(v.Usage[0][0])
	}
	for _, words := range topics {
		n := 0
		for n < len(words) && n < len(own) && words[n] == own[n] {
			n++
		}
		if n == 0 || n >= len(words) || !helpCommandNameRE.MatchString(words[n]) {
			problem("a help topic line %q does not name a child of this command", strings.Join(words, " "))
			continue
		}
		v.Topics = append(v.Topics, strings.Join(words[:n+1], " "))
		v.Subcommands = append(v.Subcommands, words[n])
	}
	sort.Strings(v.Aliases)
	sort.Strings(v.Subcommands)
	v.Flags = normalizeHelpBlock(strings.Join(flags, "\n"))
	v.GlobalFlags = normalizeHelpBlock(strings.Join(global, "\n"))
	return v
}

// continuesFlagBlock reports whether a blank line inside a flag block, with
// rest after it, is inside a flag entry: the next non-blank line is
// indented (pflag's continuation, or the next flag's head).
func continuesFlagBlock(rest []string) bool {
	for _, l := range rest {
		if strings.TrimSpace(l) == "" {
			continue
		}
		return strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t")
	}
	return false
}

// WalkHelp derives a bd binary's visible command tree from its --help output:
// run(path) must return `bd <path...> --help`'s output. It walks the
// subcommands each help lists, up to workers at a time. skip names paths not
// to read (commands bd does not parse flags for).
func WalkHelp(run func(path []string) (string, error), skip func(path string) bool, workers int) (HelpTree, error) {
	tree, _, _, err := WalkHelpUntil(run, skip, workers, nil)
	return tree, err
}

// WalkHelpUntil is WalkHelp, level by level, asking stop after each level
// whether to go on: stop(tree, depth) is called with the tree walked so far,
// whose deepest paths have depth words. It returns the tree, the depth
// walked, and whether stop ended the walk early.
func WalkHelpUntil(run func(path []string) (string, error), skip func(path string) bool, workers int, stop func(tree HelpTree, depth int) bool) (HelpTree, int, bool, error) {
	if workers < 1 {
		workers = 1
	}
	tree := HelpTree{}
	var mu sync.Mutex
	level := [][]string{nil}
	depth := 0
	for len(level) > 0 {
		var next [][]string
		var firstErr error
		sem := make(chan struct{}, workers)
		var wg sync.WaitGroup
		for _, path := range level {
			key := strings.Join(path, " ")
			if skip != nil && skip(key) {
				continue
			}
			wg.Add(1)
			sem <- struct{}{}
			go func(path []string, key string) {
				defer wg.Done()
				defer func() { <-sem }()
				out, err := run(path)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					if firstErr == nil {
						firstErr = fmt.Errorf("bd %s --help: %w", key, err)
					}
					return
				}
				v := ParseHelp(out, len(path) == 0)
				tree[key] = v
				for _, sub := range v.Subcommands {
					next = append(next, append(append([]string(nil), path...), sub))
				}
			}(path, key)
		}
		wg.Wait()
		if firstErr != nil {
			return nil, depth, false, firstErr
		}
		if stop != nil && stop(tree, depth) {
			return tree, depth, true, nil
		}
		level = next
		depth++
	}
	return tree, depth - 1, false, nil
}

// SkipUnpinnedOrUnparsed is the trust walk's skip: it reads only command
// paths some pinned inventory has and parses flags for. A command no
// inventory knows is never run, not even with --help (bd may not parse its
// flags, so --help would be an argument); its parent's listing already
// shows the difference.
func SkipUnpinnedOrUnparsed(path string) bool {
	known := false
	for _, inv := range Inventories() {
		if c := inv.Command(path); c != nil {
			if c.DisableFlagParsing {
				return true
			}
			known = true
		}
	}
	return !known
}

// MatchHelpTreeToDepth is MatchHelpTree against each inventory's projection
// cut to paths of at most depth words: the check a walk stopped at depth can
// make.
func MatchHelpTreeToDepth(live HelpTree, depth int) (*Inventory, map[string][]string) {
	diffs := map[string][]string{}
	for _, inv := range Inventories() {
		d := DiffInventory(inv, live, depth, 8)
		if len(d) == 0 {
			return inv, nil
		}
		diffs[inv.Name] = d
	}
	return nil, diffs
}

// DiffInventory lists up to limit differences (every one when limit < 0)
// between inv's projection, cut to paths of at most depth words when depth
// >= 0, and a live tree: what a walk stopped at depth can see.
func DiffInventory(inv *Inventory, live HelpTree, depth, limit int) []string {
	pinned := inv.HelpTree()
	if depth >= 0 {
		cut := HelpTree{}
		for p, v := range pinned {
			if len(strings.Fields(p)) <= depth {
				cut[p] = v
			}
		}
		pinned = cut
	}
	return DiffHelpTrees(pinned, live, limit)
}

// SkipUnparsedHelp reports the paths whose --help is not cobra's in any pinned
// inventory (DisableFlagParsing): WalkHelp's skip.
func SkipUnparsedHelp(path string) bool {
	for _, inv := range Inventories() {
		if c := inv.Command(path); c != nil && c.DisableFlagParsing {
			return true
		}
	}
	return false
}

// MatchHelpTree returns the pinned inventory whose visible projection equals
// live, or nil and, per inventory, the first differences found.
func MatchHelpTree(live HelpTree) (*Inventory, map[string][]string) {
	diffs := map[string][]string{}
	for _, inv := range Inventories() {
		d := DiffHelpTrees(inv.HelpTree(), live, 8)
		if len(d) == 0 {
			return inv, nil
		}
		diffs[inv.Name] = d
	}
	return nil, diffs
}

// DiffHelpTrees lists up to limit differences (every one when limit < 0)
// between a pinned projection and a live tree, one line each, in path order.
// Each line names the command ("list", or bd for the root) and one
// difference: a missing or extra command, one alias or subcommand added or
// lacking, or one flag (CompareFlagEntries on the parsed blocks), for
// example
//
//	"list": --limit default "50" → "100"
//	"show": --x is missing
//	"ready": --sort shorthand or value changed: "-s, --sort string" → "--sort string"
//	"list": adds global --sneaky
//	"comments": adds subcommand "foo"
//
// It never embeds a raw flag block, and every name or value taken from bd's
// help is quoted where it is formatted (helpPathLabel, %q, oneLine), so a
// line never carries a line break or control character.
func DiffHelpTrees(pinned, live HelpTree, limit int) []string {
	var out []string
	add := func(line string) {
		if limit < 0 || len(out) < limit {
			out = append(out, line)
		}
	}
	for _, p := range slices.Sorted(mapsKeys(pinned)) {
		label := helpPathLabel(p)
		lv, ok := live[p]
		if !ok {
			add(label + ": command is missing")
			continue
		}
		pv := pinned[p]
		for _, line := range listDiffLines("alias", pv.Aliases, lv.Aliases) {
			add(label + ": " + line)
		}
		for _, line := range listDiffLines("subcommand", pv.Subcommands, lv.Subcommands) {
			add(label + ": " + line)
		}
		if pv.Flags != lv.Flags {
			for _, line := range flagBlockDiffLines(pv.Flags, lv.Flags, false) {
				add(label + ": " + line)
			}
		}
		if pv.GlobalFlags != lv.GlobalFlags {
			for _, line := range flagBlockDiffLines(pv.GlobalFlags, lv.GlobalFlags, true) {
				add(label + ": " + line)
			}
		}
	}
	for _, p := range slices.Sorted(mapsKeys(live)) {
		if _, ok := pinned[p]; !ok {
			add(helpPathLabel(p) + ": command the pinned build does not have")
		}
	}
	return out
}

// helpPathLabel names a command path in a difference line: quoted, or bd
// for the root.
func helpPathLabel(p string) string {
	if p == "" {
		return "bd"
	}
	return strconv.Quote(p)
}

// flagBlockDiffLines compares two differing flag blocks flag by flag
// (ParseFlagEntries, CompareFlagEntries) and returns one line per
// difference. Blocks that differ only in usage prose or padding give one line
// saying so, and a block gc cannot parse gives one line saying that, never
// the block.
func flagBlockDiffLines(pinned, live string, global bool) []string {
	kind := ""
	if global {
		kind = "global "
	}
	pe, perr := ParseFlagEntries(pinned)
	le, lerr := ParseFlagEntries(live)
	switch {
	case lerr != nil:
		return []string{kind + "flags differ (gc cannot read the binary's flag block)"}
	case perr != nil:
		return []string{kind + "flags differ (gc cannot read the pinned flag block)"}
	}
	var out []string
	c := CompareFlagEntries(pe, le)
	for _, group := range [][]FlagDiff{c.Missing, c.Changed, c.Added, c.DeprecatedNow} {
		for _, d := range group {
			out = append(out, flagDiffLine(d, kind))
		}
	}
	if len(out) == 0 {
		out = append(out, kind+"flag help text differs (usage or padding only)")
	}
	return out
}

// flagDiffLine renders one flag difference on one line, as FlagDiff.String
// does but naming a head change for what it is; kind is "" or "global ".
func flagDiffLine(d FlagDiff, kind string) string {
	name := kind + "--" + oneLine(d.Long)
	switch d.Kind {
	case FlagDiffMissing:
		return name + " is missing"
	case FlagDiffHead:
		return fmt.Sprintf("%s shorthand or value changed: %q → %q", name, d.Pinned, d.Live)
	case FlagDiffDefault:
		return fmt.Sprintf("%s default %s → %s", name, defaultValue(d.Pinned), defaultValue(d.Live))
	case FlagDiffAdded:
		return "adds " + name
	case FlagDiffDeprecated:
		return fmt.Sprintf("%s is now deprecated: %s", name, oneLine(d.Live))
	}
	return fmt.Sprintf("%s: %s %q → %q", name, oneLine(string(d.Kind)), d.Pinned, d.Live)
}

// listDiffLines compares a pinned and a live listing (aliases or
// subcommands) exactly, as lists, and returns one line per difference: a
// name one side lacks, a name listed a different number of times (a live
// listing that names a command twice is a difference, never a match), or,
// when the lists hold the same names the same number of times in another
// order, one line saying so. Equal lists give no line.
func listDiffLines(kind string, pinned, live []string) []string {
	if slices.Equal(pinned, live) {
		return nil
	}
	var out []string
	for _, n := range setDiff(pinned, live) {
		out = append(out, fmt.Sprintf("lacks %s %q", kind, n))
	}
	for _, n := range setDiff(live, pinned) {
		out = append(out, fmt.Sprintf("adds %s %q", kind, n))
	}
	count := func(list []string, n string) int {
		c := 0
		for _, x := range list {
			if x == n {
				c++
			}
		}
		return c
	}
	seen := map[string]bool{}
	for _, n := range live {
		if seen[n] {
			continue
		}
		seen[n] = true
		if pc, lc := count(pinned, n), count(live, n); pc > 0 && pc != lc {
			out = append(out, fmt.Sprintf("lists %s %q %d times; the pinned build lists it %d", kind, n, lc, pc))
		}
	}
	if len(out) == 0 {
		out = append(out, kind+" listing is in another order")
	}
	return out
}

// setDiff returns the elements of a not in b, in a's order.
func setDiff(a, b []string) []string {
	out := []string{}
	for _, x := range a {
		if !slices.Contains(b, x) {
			out = append(out, x)
		}
	}
	return out
}

func mapsKeys(t HelpTree) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range t {
			if !yield(k) {
				return
			}
		}
	}
}

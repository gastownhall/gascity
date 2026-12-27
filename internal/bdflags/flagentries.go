package bdflags

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// A flag block (HelpView.Flags or HelpView.GlobalFlags) is pflag's
// FlagUsages() output, normalized by normalizeHelpBlock. ParseFlagEntries
// splits it back into one FlagEntry per flag, so two blocks can be compared
// flag by flag instead of byte for byte.
//
// How pflag v1.0.10 renders a block (FlagSet.FlagUsagesWrapped, cols = 0;
// both gc's projection and cobra's help template call FlagUsages()):
//
//   - Hidden flags are skipped. Every other flag is one entry, in the
//     FlagSet's order (sorted by name unless SortFlags is off).
//   - The head starts with "  -s, --name" when the flag has a shorthand that
//     is not deprecated (ShorthandDeprecated == ""), else "      --name".
//   - UnquoteUsage then names the value: the first `backticked` word of the
//     usage (the backticks are dropped from the usage; the word may contain
//     spaces), else the value type, with bool and boolfunc rendering no name,
//     float64 → "float", int64 → "int", uint64 → "uint", stringSlice →
//     "strings", intSlice → "ints", uintSlice → "uints", boolSlice → "bools",
//     func → "value". A non-empty name is appended as " name".
//   - A NoOptDefVal is appended as `[="v"]` for a string flag, as "[=v]" for
//     a bool or boolfunc flag unless v is "true" (then nothing), as "[=v]"
//     for a count flag unless v is "+1" (then nothing), and as "[=v]" for
//     every other type.
//   - pflag appends "\x00" to the head and tracks maxlen, the longest head
//     plus that byte. It appends the usage, then " (default %q)" for a string
//     flag or " (default %s)" for any other type, only when the default is
//     not the type's zero value (defaultIsZeroValue: "false"/"" for bool,
//     "0"/"0s" for duration, "0" for numbers, "" for string, "[]" for slices
//     and arrays, "<nil>" for IP types), then " (DEPRECATED: msg)" when
//     Deprecated is set (MarkDeprecated also hides the flag, so this shows
//     only for a flag whose Deprecated field is set directly).
//   - Each line is written as Fprintln(head, spacing, text) with spacing =
//     maxlen-len(head) spaces: Fprintln's two separators make the gap at
//     least three spaces, and the text starts at the same column, maxlen+2,
//     on every entry of the block. With an empty text the line ends in
//     blanks, which normalizeHelpBlock trims, leaving the bare head.
//   - wrap with cols = 0 does no wrapping: it only indents every line after
//     a "\n" in the text by maxlen+2 spaces. A multi-line usage therefore
//     continues on lines indented to the text column; an empty usage line
//     becomes a blank line once trimmed.

// FlagEntry is one flag of a rendered flag block.
type FlagEntry struct {
	// Long is the flag's long name, without dashes.
	Long string
	// Shorthand is the rendered shorthand letter, without the dash, or ""
	// (pflag hides a deprecated shorthand).
	Shorthand string
	// Head is what pflag renders before the padding, leading spaces
	// trimmed: "-s, --sort string", "--limit n[=5]", "--deps string[=\"scheduling\"]".
	Head string
	// Usage is the usage prose, continuation lines joined by "\n", with the
	// default and deprecation suffixes removed.
	Usage string
	// DefaultSuffix is the rendered default, ` (default "50")` or
	// " (default 50)", or "" when pflag rendered none.
	DefaultSuffix string
	// Deprecated is the message inside a trailing " (DEPRECATED: …)", or "".
	Deprecated string
	// Lines are the entry's lines as they appear in the block.
	Lines []string
}

// flagHeadRE matches an entry's first line: the head (shorthand prefix or
// six-space prefix, long name, optional value name, optional NoOptDefVal) and
// then either the end of the line or a gap of two or more spaces before the
// text. The value name is lazy, so the head ends at the first gap; a string
// NoOptDefVal is matched as a quoted unit, so a value such as `[="a  b"]`
// keeps its spaces inside the head.
var flagHeadRE = regexp.MustCompile(`^(?:  -(.), --|      --)([^\s\[=]+)( [^\s\[][^\[]*?)?(\[=(?:"[^"]*"|[^"\]]*)\])?(  .*)?$`)

const (
	defaultMarker    = " (default "
	deprecatedMarker = " (DEPRECATED: "
)

// isFlagEntryStart reports whether a block line starts a new entry: pflag's
// two head prefixes. Continuation lines are indented to the text column,
// which is at least twelve spaces, so they never match.
func isFlagEntryStart(line string) bool {
	return strings.HasPrefix(line, "  -") || strings.HasPrefix(line, "      --")
}

// ParseFlagEntries splits a normalized Flags or Global Flags block into its
// entries. An entry starts at a line beginning "  -X, --name" or
// "      --name"; every other line continues the previous entry.
//
// Attribution fails closed: it is an error when a non-blank line precedes
// the first entry, when an entry's first line does not parse as a pflag head,
// when two entries share a long name, or when the block does not follow
// pflag's alignment (every entry's text, and every continuation line, starts
// at the column three past the longest head).
//
// The default and deprecation suffixes are taken from the end of the entry's
// text. pflag appends them after the usage with nothing to tell them apart
// from prose, so a usage that itself ends in "(default x)" for a flag whose
// default is the zero value reads as a default suffix. Such text anywhere
// else in the usage stays in Usage. Both sides of a comparison are read the
// same way, so this only matters when the rendered help is itself
// ambiguous.
func ParseFlagEntries(block string) ([]FlagEntry, error) {
	type pending struct {
		entry   FlagEntry
		headEnd int // byte length of the untrimmed head
		first   string
		cont    []string // continuation lines, untrimmed
	}
	var entries []*pending
	var blanks []string
	for i, line := range strings.Split(block, "\n") {
		line = strings.TrimRight(line, " \t")
		if line == "" {
			if len(entries) > 0 {
				blanks = append(blanks, line)
			}
			continue
		}
		if !isFlagEntryStart(line) {
			if len(entries) == 0 {
				return nil, fmt.Errorf("flag block line %d precedes the first flag: %q", i+1, line)
			}
			cur := entries[len(entries)-1]
			cur.cont = append(cur.cont, blanks...)
			cur.cont = append(cur.cont, line)
			blanks = nil
			continue
		}
		blanks = nil
		m := flagHeadRE.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("flag block line %d is not a pflag flag head: %q", i+1, line)
		}
		headEnd := len(line) - len(m[5])
		entries = append(entries, &pending{
			entry: FlagEntry{
				Long:      m[2],
				Shorthand: m[1],
				Head:      strings.TrimLeft(line[:headEnd], " "),
			},
			headEnd: headEnd,
			first:   line,
		})
	}

	col := 0 // the text column: maxlen+2 in pflag's terms
	for _, p := range entries {
		col = max(col, p.headEnd+3)
	}
	indent := strings.Repeat(" ", col)
	seen := map[string]bool{}
	out := make([]FlagEntry, 0, len(entries))
	for _, p := range entries {
		e := p.entry
		if seen[e.Long] {
			return nil, fmt.Errorf("flag block lists --%s twice", e.Long)
		}
		seen[e.Long] = true
		var text []string
		if len(p.first) > p.headEnd {
			if len(p.first) <= col || strings.TrimLeft(p.first[p.headEnd:col], " ") != "" {
				return nil, fmt.Errorf("flag --%s: text does not start at the block's column %d: %q", e.Long, col, p.first)
			}
			text = append(text, p.first[col:])
		} else {
			text = append(text, "")
		}
		e.Lines = append([]string{p.first}, p.cont...)
		for _, c := range p.cont {
			if c == "" {
				text = append(text, "")
				continue
			}
			if !strings.HasPrefix(c, indent) {
				return nil, fmt.Errorf("flag --%s: continuation line is not indented to the block's column %d: %q", e.Long, col, c)
			}
			text = append(text, c[col:])
		}
		e.Usage, e.DefaultSuffix, e.Deprecated = splitFlagText(strings.Join(text, "\n"))
		out = append(out, e)
	}
	return out, nil
}

// splitFlagText splits an entry's text, as pflag built it (usage, then the
// default suffix, then the deprecation suffix), into its three parts.
func splitFlagText(t string) (usage, defaultSuffix, deprecated string) {
	if strings.HasSuffix(t, ")") {
		if i := strings.LastIndex(t, deprecatedMarker); i >= 0 {
			deprecated = t[i+len(deprecatedMarker) : len(t)-1]
			t = t[:i]
		}
	}
	if !strings.HasSuffix(t, ")") {
		return t, "", deprecated
	}
	// A string default is %q-quoted: take the earliest marker whose remainder
	// is one valid Go quoted string, so a default containing " (default "
	// stays whole and quoted prose before the suffix is not taken for it.
	for i := 0; ; {
		j := strings.Index(t[i:], defaultMarker)
		if j < 0 {
			break
		}
		at := i + j
		v := t[at+len(defaultMarker) : len(t)-1]
		if strings.HasPrefix(v, `"`) {
			if _, err := strconv.Unquote(v); err == nil {
				return t[:at], t[at:], deprecated
			}
		}
		i = at + 1
	}
	// Any other default is %s: take the last marker.
	if at := strings.LastIndex(t, defaultMarker); at >= 0 && at+len(defaultMarker) < len(t)-1 {
		return t[:at], t[at:], deprecated
	}
	return t, "", deprecated
}

// FlagEntries returns the entries of the inventory's projection of path:
// its Flags block (local) and Global Flags block (inherited), rendered by
// HelpTree, the same cobra and pflag rendering the exact match compares, and
// split by ParseFlagEntries. A command with no visible flags of a kind has
// no entries of that kind. It is an error when path is not a visible,
// flag-parsing command of the inventory, or when a block does not parse.
func (inv *Inventory) FlagEntries(path string) (local, inherited []FlagEntry, err error) {
	v, ok := inv.HelpTree()[path]
	if !ok {
		return nil, nil, fmt.Errorf("inventory %s has no visible flag-parsing command %q", inv.Name, path)
	}
	if local, err = ParseFlagEntries(v.Flags); err != nil {
		return nil, nil, fmt.Errorf("inventory %s, %q flags: %w", inv.Name, path, err)
	}
	if inherited, err = ParseFlagEntries(v.GlobalFlags); err != nil {
		return nil, nil, fmt.Errorf("inventory %s, %q global flags: %w", inv.Name, path, err)
	}
	return local, inherited, nil
}

// FlagDiffKind names one kind of flag difference.
type FlagDiffKind string

// The flag difference kinds.
const (
	// FlagDiffMissing: a pinned flag the live block lacks.
	FlagDiffMissing FlagDiffKind = "missing"
	// FlagDiffHead: the head (shorthand, value name, NoOptDefVal) changed.
	FlagDiffHead FlagDiffKind = "head"
	// FlagDiffDefault: the rendered default changed.
	FlagDiffDefault FlagDiffKind = "default"
	// FlagDiffAdded: a live flag the pinned block lacks.
	FlagDiffAdded FlagDiffKind = "added"
	// FlagDiffDeprecated: a pinned flag the live block marks deprecated.
	FlagDiffDeprecated FlagDiffKind = "deprecated"
)

// FlagDiff is one difference between a pinned and a live flag block.
type FlagDiff struct {
	Kind FlagDiffKind
	// Long is the flag's long name, without dashes.
	Long string
	// Pinned and Live are the values compared: the heads for
	// FlagDiffHead, the default suffixes for FlagDiffDefault, the pinned
	// head for FlagDiffMissing, the live head for FlagDiffAdded, and the
	// live deprecation message for FlagDiffDeprecated.
	Pinned, Live string
}

// String renders the difference on one line.
func (d FlagDiff) String() string {
	switch d.Kind {
	case FlagDiffMissing:
		return fmt.Sprintf("--%s is missing", d.Long)
	case FlagDiffHead:
		return fmt.Sprintf("--%s: %q → %q", d.Long, d.Pinned, d.Live)
	case FlagDiffDefault:
		return fmt.Sprintf("--%s default %s → %s", d.Long, defaultValue(d.Pinned), defaultValue(d.Live))
	case FlagDiffAdded:
		return fmt.Sprintf("adds --%s", d.Long)
	case FlagDiffDeprecated:
		return fmt.Sprintf("--%s is now deprecated: %s", d.Long, d.Live)
	}
	return fmt.Sprintf("--%s: %s %q → %q", d.Long, d.Kind, d.Pinned, d.Live)
}

// defaultValue returns the value inside a default suffix, or "none".
func defaultValue(suffix string) string {
	if suffix == "" {
		return "none"
	}
	return strings.TrimSuffix(strings.TrimPrefix(suffix, defaultMarker), ")")
}

// FlagComparison is the structural difference between a pinned and a live
// flag block, by long name.
type FlagComparison struct {
	// Missing lists pinned flags the live block lacks, in pinned order.
	Missing []FlagDiff
	// Changed lists pinned flags whose head or default suffix differs, in
	// pinned order, the head before the default.
	Changed []FlagDiff
	// Added lists live flags the pinned block lacks, in live order.
	Added []FlagDiff
	// DeprecatedNow lists pinned flags the live block newly marks
	// deprecated. A deprecation is not a change.
	DeprecatedNow []FlagDiff
}

// Empty reports that the blocks agree on every flag.
func (c FlagComparison) Empty() bool {
	return len(c.Missing) == 0 && len(c.Changed) == 0 && len(c.Added) == 0 && len(c.DeprecatedNow) == 0
}

// Strings renders every difference, one line each: missing, changed,
// added, then deprecated.
func (c FlagComparison) Strings() []string {
	var out []string
	for _, group := range [][]FlagDiff{c.Missing, c.Changed, c.Added, c.DeprecatedNow} {
		for _, d := range group {
			out = append(out, d.String())
		}
	}
	return out
}

// CompareFlagEntries compares pinned and live entries by long name. A flag
// changes when its head or its default suffix differs; usage prose and
// padding are ignored, and a new deprecation is reported apart from changes.
func CompareFlagEntries(pinned, live []FlagEntry) FlagComparison {
	var c FlagComparison
	liveByName := make(map[string]FlagEntry, len(live))
	for _, e := range live {
		liveByName[e.Long] = e
	}
	pinnedNames := make(map[string]bool, len(pinned))
	for _, p := range pinned {
		pinnedNames[p.Long] = true
		l, ok := liveByName[p.Long]
		if !ok {
			c.Missing = append(c.Missing, FlagDiff{Kind: FlagDiffMissing, Long: p.Long, Pinned: p.Head})
			continue
		}
		if p.Head != l.Head {
			c.Changed = append(c.Changed, FlagDiff{Kind: FlagDiffHead, Long: p.Long, Pinned: p.Head, Live: l.Head})
		}
		if p.DefaultSuffix != l.DefaultSuffix {
			c.Changed = append(c.Changed, FlagDiff{Kind: FlagDiffDefault, Long: p.Long, Pinned: p.DefaultSuffix, Live: l.DefaultSuffix})
		}
		if p.Deprecated == "" && l.Deprecated != "" {
			c.DeprecatedNow = append(c.DeprecatedNow, FlagDiff{Kind: FlagDiffDeprecated, Long: p.Long, Live: l.Deprecated})
		}
	}
	for _, l := range live {
		if !pinnedNames[l.Long] {
			c.Added = append(c.Added, FlagDiff{Kind: FlagDiffAdded, Long: l.Long, Live: l.Head})
		}
	}
	return c
}

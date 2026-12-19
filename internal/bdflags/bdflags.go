// Package bdflags is the single source of truth for bd CLI flag names per
// subcommand. It backs both the write-mutation ID guard in cmd/gc/cmd_bd.go
// and the gc lint check that validates bd invocations embedded in prompt
// templates, so the two call sites cannot drift apart from each other.
package bdflags

import (
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/gastownhall/gascity/internal/beads"
)

// globalValueFlags are accepted by every bd subcommand and consume the next
// argument as their value.
//
// Completeness is load-bearing, not cosmetic. A caller locating the verb reads
// the VALUE of an omitted flag as the subcommand — `--profile default create`
// resolves to "default" — and every guard keyed off the verb then stops firing
// on an ordinary invocation, with no test failing. Which side of the split a
// flag lands on matters as much as its presence: a value flag filed as a bool
// is exactly that bypass. The two are pinned separately by
// TestGlobalValueFlagsIsComplete and TestGlobalBoolFlagsIsComplete so a
// misfiled flag fails the build rather than silently disarming a guard.
//
// --profile and --server-url are value flags of the bd 1.3.0 Enterprise build
// the fleet runs (`--profile string`, `--server-url string`); OSS bd 1.3.x no
// longer registers them and rejects them, so carrying them is a safe superset.
// -R/--remote (`--remote string`, a named service for one command) is bd
// 1.5.0-rc.2's; an older bd rejects it, so it is the same safe superset.
var globalValueFlags = map[string]bool{
	"--actor": true, "--database": true, "--db": true, "-C": true,
	"--directory": true, "--dolt-auto-commit": true, "--format": true,
	"--mem-profile": true, "--profile": true, "--server-url": true,
	"-R": true, "--remote": true,
}

// globalBoolFlags are accepted by every bd subcommand and take no value.
// See globalValueFlags for why the split between the two is load-bearing.
var globalBoolFlags = map[string]bool{
	"--cpu-profile": true, "--global": true, "--ignore-schema-skew": true,
	"--json": true, "--no-color": true, "-q": true, "--quiet": true,
	"--readonly": true, "--sandbox": true, "-v": true, "--verbose": true,
	"-h": true, "--help": true, "-V": true, "--version": true,
}

// valueFlagsBySub holds each subcommand's value-consuming flags (beyond the
// global set), keyed by subcommand: a single word ("update") or, for
// compound bd subcommands, "parent child" ("mol pour") or, where a compound
// subcommand has children of its own with distinct flags, "parent child
// grandchild" ("mol wisp gc"). The key set here defines every subcommand this
// package knows about — see Known/Subcommands.
//
// Sourced from `bd <sub> --help` (bd 1.3.4, 2026-11-04, and bd 1.3.0
// Enterprise, 2026-10-26: TestBdFlagManifestCurrent passes against both),
// plus the flags bd 1.5.0 adds (beads v1.5.0-rc.2 at 441f485f2fb9,
// 2026-12-27): ready and update --ttl.
// The "mol wisp gc" and "mol wisp list" keys are sourced from bd 1.3.2,
// 2026-11-04 (the bd on the build host that day).
var valueFlagsBySub = map[string]map[string]bool{
	"create": {
		"--acceptance": true, "--append-notes": true, "-a": true, "--assignee": true,
		"--body-file": true, "--context": true, "--defer": true, "--deps": true,
		"-d": true, "--description": true, "--design": true, "--design-file": true,
		"--due": true, "-e": true, "--estimate": true, "--event-actor": true,
		"--event-category": true, "--event-payload": true, "--event-target": true,
		"--external-ref": true, "-f": true, "--file": true, "--graph": true,
		"--id": true, "-l": true, "--labels": true, "--metadata": true,
		"--mol-type": true, "--notes": true, "--parent": true, "-p": true,
		"--priority": true, "--repo": true, "--skills": true, "--spec-id": true,
		"-s": true, "--status": true, "--storage-class": true, "--title": true,
		"-t": true, "--type": true, "--waits-for": true,
		"--waits-for-gate": true, "--wisp-type": true,
		// Hidden aliases bd accepts without listing them in its help:
		// --label for --labels; --body, -m/--message and --description-file
		// for --description.
		"--label": true, "--body": true, "-m": true, "--message": true,
		"--description-file": true,
	},
	"update": {
		"--acceptance": true, "--add-label": true, "--append-notes": true,
		"-a": true, "--assignee": true, "--await-id": true, "--body-file": true,
		"--defer": true, "-d": true, "--description": true, "--design": true,
		"--design-file": true, "--due": true, "-e": true, "--estimate": true,
		"--external-ref": true, "--metadata": true, "--notes": true,
		"--parent": true, "-p": true, "--priority": true, "--remove-label": true,
		"--session": true, "--set-labels": true, "--set-metadata": true,
		"-s": true, "--status": true, "-t": true, "--type": true,
		"--title": true, "--spec-id": true, "--unset-metadata": true,
		// Hidden aliases bd accepts without listing them in its help: --body,
		// -m/--message and --description-file for --description,
		// --acceptance-criteria for --acceptance.
		"--body": true, "-m": true, "--message": true,
		"--description-file": true, "--acceptance-criteria": true,
		// The compare-and-set guards. Pinned as well as discovered: help
		// discovery swallows its own errors, so a bd that is missing, renamed
		// or slow leaves the pinned table as the only answer, and these two
		// are the flags whose absence broke fenced dispatch in every rig.
		"--if-assignee": true, "--if-status": true,
		// bd 1.3.0 Enterprise: -l is --add-label's shorthand, --if-revision
		// the revision compare-and-set.
		"-l": true, "--if-revision": true,
		// bd 1.5.0: with --claim, the claim's lease length.
		"--ttl": true,
	},
	"close": {
		"-r": true, "--reason": true, "--reason-file": true, "--session": true,
		"--if-revision": true,
		// Hidden aliases bd accepts for --reason without listing them in its
		// help.
		"--resolution": true, "-m": true, "--message": true, "--comment": true,
	},
	"reopen": {
		"-r": true, "--reason": true, "--if-revision": true,
	},
	"delete": {
		"--from-file": true, "--if-revision": true,
	},
	"ready": {
		"-a": true, "--assignee": true, "--exclude-label": true, "--exclude-type": true,
		"--has-metadata-key": true, "-l": true, "--label": true, "--label-any": true,
		"--label-pattern": true, "--label-regex": true, "-n": true, "--limit": true,
		"--max-rows": true, "--metadata-field": true, "--mol": true,
		"--mol-type": true, "--offset": true, "--parent": true, "-p": true,
		"--priority": true, "-s": true, "--sort": true, "-t": true, "--type": true,
		// bd 1.5.0: with --claim, the claim's lease length.
		"--ttl": true,
	},
	"list": {
		"-a": true, "--assignee": true, "--closed-after": true, "--closed-before": true,
		"--created-after": true, "--created-before": true, "--defer-after": true,
		"--defer-before": true, "--desc-contains": true, "--due-after": true,
		"--due-before": true, "--exclude-label": true, "--exclude-type": true,
		"--external-contains": true, "--external-ref": true, "--format": true,
		"--has-metadata-key": true, "--id": true, "-l": true,
		"--label": true, "--label-any": true, "--label-pattern": true,
		"--label-regex": true, "-n": true, "--limit": true, "--max-rows": true,
		"--metadata-field": true, "--mol-type": true, "--notes-contains": true,
		"--offset": true, "--parent": true, "-p": true, "--priority": true,
		"--priority-max": true,
		"--priority-min": true, "--sort": true, "--spec": true, "-s": true,
		"--status": true, "--title": true, "--title-contains": true, "-t": true,
		"--type": true, "--updated-after": true, "--updated-before": true,
		"--wisp-type": true,
	},
	"show": {
		"--as-of": true, "--id": true, "--comments-tail": true,
	},
	"mol current": {
		"--for": true, "--limit": true, "--range": true,
	},
	"mol pour": {
		"--assignee": true, "--attach": true, "--attach-type": true, "--var": true,
	},
	"mol wisp": {
		"--var": true,
	},
	"mol wisp gc": {
		"--age": true, "--exclude-type": true,
	},
	"mol wisp list": {
		"--type": true,
	},
	"mol burn": {},
	// The comment verbs, transcribed from the pinned inventories (identical
	// in bd 1.3.4, 1.3.2 and 1.3.0 Enterprise;
	// TestCommentFlagSetsMatchThePinnedInventories). The by-id door reads
	// them to tell a subject from a flag value.
	"comment": {
		"--file": true,
	},
	"comments": {},
	"comments add": {
		"-a": true, "--author": true, "-f": true, "--file": true,
	},
	"gate check": {
		"-l": true, "--limit": true, "-t": true, "--type": true,
	},
	"gate list": {
		"-n": true, "--limit": true,
	},
	"dep add": {
		"--blocked-by": true, "--depends-on": true, "--file": true, "-t": true, "--type": true,
	},
	"dep list": {
		"--direction": true, "-t": true, "--type": true,
	},
	"dep remove": {},
}

// boolFlagsBySub holds each subcommand's boolean (no-value) flags beyond the
// global set. Same keying convention as valueFlagsBySub.
//
// Sourced from `bd <sub> --help` (bd 1.3.4, 2026-11-04; bd 1.5.0 adds list
// --include-all-types and show --head, 2026-12-27). A flag whose
// help renders as `string[="default"]` — cobra's NoOptDefVal — belongs here,
// not in valueFlagsBySub: it never consumes the next argv token, so
// `bd list --deps all` leaves "all" positional.
var boolFlagsBySub = map[string]map[string]bool{
	"create": {
		"--allow-empty-description": true, "--dry-run": true, "--ephemeral": true,
		"--force": true, "--no-history": true, "--no-inherit-labels": true,
		"--silent": true, "--stdin": true, "--validate": true,
	},
	"update": {
		"--allow-empty-description": true, "--claim": true, "--ephemeral": true,
		"--force": true, "--history": true, "--no-history": true,
		"--persistent": true, "--stdin": true, "--clear-notes": true,
	},
	"close": {
		"--claim-next": true, "--continue": true, "-f": true, "--force": true,
		"--no-auto": true, "--suggest-next": true,
	},
	"reopen": {},
	"delete": {
		"--cascade": true, "--dry-run": true, "-f": true, "--force": true,
	},
	"ready": {
		"--brief": true, "--claim": true, "--explain": true, "--gated": true,
		"--include-deferred": true, "--include-ephemeral": true, "--plain": true, "--flat": true,
		"--pretty": true, "-u": true, "--unassigned": true,
	},
	"list": {
		"--all": true, "--brief": true, "--deferred": true, "--deps": true,
		"--empty-description": true, "--flat": true,
		"--include-ephemeral": true, "--include-gates": true, "--include-infra": true, "--include-comments": true,
		"--include-templates": true, "--long": true, "--no-assignee": true, "--no-labels": true, "--no-pager": true,
		"--no-parent": true, "--no-pinned": true, "--overdue": true, "--pinned": true,
		"--pretty": true, "--ready": true, "-r": true, "--reverse": true,
		"--skip-labels": true, "--tree": true, "-w": true, "--watch": true,
		"--include-all-types": true,
	},
	"show": {
		"--brief-deps": true, "--children": true, "--current": true, "--include-comments": true,
		"--include-dependents": true, "--local-time": true, "--long": true,
		"--refs": true, "--short": true, "--thread": true, "-w": true, "--watch": true,
		"--head": true,
	},
	"mol current": {},
	"mol pour": {
		"--dry-run": true,
	},
	"mol wisp": {
		"--dry-run": true, "--root-only": true,
	},
	"mol wisp gc": {
		"--all": true, "--closed": true, "--dry-run": true, "-f": true, "--force": true,
	},
	"mol wisp list": {
		"--all": true,
	},
	"mol burn": {
		"--dry-run": true, "--force": true,
	},
	"comment": {
		"--stdin": true,
	},
	"comments": {
		"--local-time": true,
	},
	"comments add": {},
	"gate check": {
		"--dry-run": true, "-e": true, "--escalate": true,
	},
	"gate list": {
		"-a": true, "--all": true,
	},
	"dep add": {
		"--no-cycle-check": true,
	},
	"dep list":   {},
	"dep remove": {},
}

// GlobalValueFlags returns the flags accepted by every bd subcommand that
// consume the next argument as their value. A caller locating the subcommand in
// an argv must skip these values, or it reads one of them as the verb.
func GlobalValueFlags() map[string]bool {
	return mergeFlagSets(globalValueFlags)
}

// GlobalBoolFlags returns the flags accepted by every bd subcommand that
// consume nothing. It is the companion of GlobalValueFlags for a caller that
// must also tell a KNOWN valueless flag from an unrecognized one — the
// difference between "skip this token and keep looking for the verb" and "the
// verb is no longer decidable from this argv".
func GlobalBoolFlags() map[string]bool {
	return mergeFlagSets(globalBoolFlags)
}

// Subcommands returns the bd subcommand keys this package has flag
// manifests for (e.g. "close", "mol pour"), in no particular order.
func Subcommands() []string {
	keys := make([]string, 0, len(valueFlagsBySub))
	for k := range valueFlagsBySub {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Known reports whether sub is a subcommand key this package has a flag
// manifest for.
func Known(sub string) bool {
	_, ok := valueFlagsBySub[sub]
	return ok
}

// positionalCountBySub is the number of leading positional arguments each
// subcommand accepts before only flags may follow, taken from each
// subcommand's `bd <sub> --help` Usage line. Every manifest subcommand is
// listed, even those that match the default, and
// TestScanUnknownFlagsPositionalBudgetPerSubcommand pins each one's budget, so
// adding a subcommand forces the decision there.
//
// Variadic [id...] subcommands (update, close, reopen, delete, show,
// mol burn) are bounded at one id rather than left open-ended: the
// scan reads prompt prose as well as commands, and an open budget lets the
// words after "bd update" absorb everything up to an unrelated command's
// flags. The known cost is that a real multi-id call ("bd close a b --reason
// x") stops being flag-checked after its first id. dep list is the exception
// at two, because its documented batch form names two ids ("bd dep list <id>
// <id> --type=blocks").
//
// A quoted title and a $(...) substitution are handled before the budget (see
// tokenize and scanInvocationFlags): the quoted run is one argument and the
// substitution is not counted.
var positionalCountBySub = map[string]int{
	"create": 1, // [title]
	"update": 1, "close": 1, "reopen": 1, "delete": 1, "show": 1,
	"ready": 0, "list": 0,
	"mol current": 1, "mol pour": 1, "mol wisp": 1, "mol burn": 1,
	"mol wisp gc": 0, "mol wisp list": 0, // flags only
	"gate check": 0, "gate list": 1,
	"dep add": 2, "dep list": 2, "dep remove": 2,
	"comment": 2, "comments": 1, "comments add": 2, // <id> [text...]; [issue-id]; [issue-id] [text...]
}

// PositionalCount returns how many leading bare (non-flag) arguments sub
// accepts before only flags may follow. A subcommand outside the manifest
// defaults to one, an issue id.
func PositionalCount(sub string) int {
	if n, ok := positionalCountBySub[sub]; ok {
		return n
	}
	return 1
}

// ValueFlags returns the set of value-consuming flag names (long and short
// form) for sub, merged with the global flags shared by every bd
// subcommand. Returns nil if sub is not a known subcommand key.
//
// This is the static, pinned-table lookup: it never shells out to `bd`.
// Callers that gate whether bd gets invoked at all (the write-mutation ID
// guard in cmd_bd.go, the by-id door in cmd_bd_by_id.go, the split-city
// class-projection refusal in bd_relocated_classes.go) depend on that —
// TestGcBdListRefusesAGraphClassProjectionOnASplitCity asserts bd is never
// invoked on a refused path, and a live discovery probe here would violate
// that invariant as a side effect of a flag-name lookup. Use
// ValueFlagsWithDiscovery for text-analysis contexts (the `gc lint` bd-flag
// check) that may legitimately shell out.
func ValueFlags(sub string) map[string]bool {
	subFlags, ok := valueFlagsBySub[sub]
	if !ok {
		return nil
	}
	return mergeFlagSets(globalValueFlags, subFlags)
}

// BoolFlags returns the set of boolean flag names for sub, merged with the
// global boolean flags shared by every bd subcommand. Returns nil if sub is
// not a known subcommand key. See ValueFlags: this is the static, pinned-
// table lookup and never shells out to `bd`.
func BoolFlags(sub string) map[string]bool {
	subFlags, ok := boolFlagsBySub[sub]
	if !ok {
		return nil
	}
	return mergeFlagSets(globalBoolFlags, subFlags)
}

// ValueFlagsWithDiscovery returns ValueFlags(sub) augmented with flags
// discovered by shelling out to `bd <sub> --help`, so the flag table can
// stay current without a manual re-transcription each time bd adds a flag.
// Discovery failure (bd missing, renamed, slow) silently falls back to the
// static table, which is why the compare-and-set flags are pinned there
// too rather than relying on discovery alone.
//
// Only for contexts where invoking bd as a side effect is acceptable — the
// `gc lint` check that validates bd invocations embedded in prompt
// templates (ScanUnknownFlags) is pure text analysis, not a guard deciding
// whether to invoke bd, so a live probe there is safe.
func ValueFlagsWithDiscovery(sub string) map[string]bool {
	base := ValueFlags(sub)
	if base == nil {
		return nil
	}
	return mergeFlagSets(base, parseDiscoveredFlags(sub).value)
}

// BoolFlagsWithDiscovery is BoolFlags augmented with live discovery. See
// ValueFlagsWithDiscovery.
func BoolFlagsWithDiscovery(sub string) map[string]bool {
	base := BoolFlags(sub)
	if base == nil {
		return nil
	}
	return mergeFlagSets(base, parseDiscoveredFlags(sub).bool)
}

type discoveredFlags struct {
	value map[string]bool
	bool  map[string]bool
}

var (
	parseDiscoveredOnce sync.Map

	runBdHelpForSubcommand = func(sub string) ([]byte, error) {
		parts := strings.Split(sub, " ")
		args := append(parts, "--help")
		runner := beads.ExecCommandRunner()
		return runner(".", "bd", args...)
	}
)

func parseDiscoveredFlags(sub string) discoveredFlags {
	if cached, ok := parseDiscoveredOnce.Load(sub); ok {
		if parsed, ok := cached.(discoveredFlags); ok {
			return parsed
		}
	}

	parsed := discoveredFlags{
		value: make(map[string]bool),
		bool:  make(map[string]bool),
	}

	if out, err := runBdHelpForSubcommand(sub); err == nil {
		parseHelpFlagsToSets(string(out), &parsed)
	}

	parseDiscoveredOnce.Store(sub, parsed)
	return parsed
}

// parseHelpFlagsToSets reads cobra-style help output and classifies flags as
// value-consuming vs. boolean across both local and global flag sections.
func parseHelpFlagsToSets(helpText string, dst *discoveredFlags) {
	inFlags := false
	for _, rawLine := range strings.Split(helpText, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}

		switch {
		case strings.HasPrefix(line, "Flags:"):
			inFlags = true
			continue
		case strings.HasPrefix(line, "Global Flags:"):
			inFlags = true
			continue
		case !strings.HasPrefix(line, "-"):
			inFlags = false
			continue
		}

		if !inFlags {
			continue
		}

		tokens := strings.Fields(line)
		if len(tokens) < 1 {
			continue
		}

		var (
			isValue bool
			flags   []string
		)

		for i, token := range tokens {
			flag := strings.TrimSuffix(token, ",")
			if !strings.HasPrefix(flag, "-") {
				if i > 0 && isValueToken(flag) {
					isValue = true
				}
				break
			}
			if flag != "-" && flag != "--" {
				flags = append(flags, flag)
			}
		}

		for _, flag := range flags {
			if isValue {
				dst.value[flag] = true
			} else {
				dst.bool[flag] = true
			}
		}
	}
}

func isValueToken(token string) bool {
	t := strings.Trim(token, "[]")
	t = strings.TrimSuffix(strings.TrimPrefix(t, "<"), ">")
	if t == "" {
		return false
	}

	if strings.ContainsAny(t, "\\") {
		return false
	}

	// Type annotations that are not boolean.
	switch t {
	case "string", "stringArray", "stringSlice", "duration", "int", "int64", "uint", "uint64", "float64", "float32", "time.Duration", "path", "file", "type", "id", "ids", "args", "name", "keys", "value",
		// pflag's repeatable and map types print a plural or compound word
		// ("--add-label strings"); each takes a value.
		"strings", "ints", "int32s", "int64s", "uints", "float32s", "float64s", "durations", "stringToString", "stringToInt", "stringToInt64":
		return true
	case "bool", "boolean":
		return false
	}

	if strings.Contains(t, "[") || strings.Contains(t, "]") {
		return true
	}

	if strings.ContainsRune(token, '<') && strings.ContainsRune(token, '>') {
		return true
	}

	for _, r := range t {
		if unicode.IsUpper(r) {
			return false
		}
	}

	return false
}

func mergeFlagSets(sets ...map[string]bool) map[string]bool {
	merged := make(map[string]bool)
	for _, set := range sets {
		for k := range set {
			merged[k] = true
		}
	}
	return merged
}

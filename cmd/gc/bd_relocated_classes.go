package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/coordclass"
)

// relocatedBeadClasses reports the coordination classes a city serves from
// somewhere other than its work ledger, in the form the bd store's SQL guard
// consumes.
//
// It is the companion of resolveClassStore: that function decides which store a
// class is READ from, and this one states the same decision as a fact bd-ledger
// SQL can be checked against. Both derive from one input — the class-to-binding
// assignment in [storage.classes] — so they cannot disagree about which classes
// moved. TestRelocatedBeadClassesAgreeWithClassStoreRouting pins that.
//
// The answer is pure configuration: storageSplitShapeOf reads no filesystem and
// neither does this, so it is the same answer before and after a migration has
// physically moved the beads. That is the property the guard needs — a city
// configured to serve graph from a binding must refuse graph SQL against bd
// whether or not the copy has happened yet.
//
// A city with no [storage] section, or one that leaves every class on the
// reserved work binding, relocates nothing and gets nil. That is the whole of
// the single-store compatibility claim: no relocated classes, no guard.
func relocatedBeadClasses(cfg *config.City) []beads.RelocatedClass {
	if cfg == nil || cfg.Storage == nil {
		return nil
	}
	storage := cfg.EffectiveStorage()
	var relocated []beads.RelocatedClass
	for _, class := range infraMigrationClasses {
		binding := strings.TrimSpace(storage.Classes.BindingFor(class))
		if binding == "" || binding == config.StorageWorkBinding {
			continue
		}
		// Every namespace the class ANSWERS FOR, not just the one it mints. A
		// subsystem inside the binding that mints its own ids — the nudge
		// queue's "gcnq-" records inside the nudges store — is exactly as blind
		// to bd as the class's own rows are, so a guard that knew only the mint
		// prefix let a read scoped to one run successfully against the ledger
		// that holds none of them.
		prefixes := config.ReservedClassPrefixesFor(string(class))
		if len(prefixes) == 0 {
			// A class with no reserved id prefix mints ids indistinguishable
			// from work ids, so a blind read of it is not detectable by id and
			// claiming otherwise would be worse than saying nothing.
			continue
		}
		relocated = append(relocated, beads.RelocatedClass{
			Class:        string(class),
			IDPrefix:     prefixes[0],
			HeldPrefixes: prefixes[1:],
			Location:     relocatedClassLocation(storage, binding),
		})
	}
	return relocated
}

// bdRelocatedClassOverrideEnvVar lets an operator run a refused `gc bd`
// read anyway.
//
// It exists because the scan classifies TEXT, and text is not always decidable:
// a work-ledger query whose value side legitimately holds a relocated id — a
// JSON metadata comparison on gc.drain_control_id, say — is indistinguishable
// from an id-scoped predicate, and bd answers the former correctly and
// non-emptily. Without a knob, the guard boxes an operator out of a ledger they
// can still read, during exactly the incident it was built for.
//
// It is scoped to this one CLI pre-flight on purpose. The store-level guards
// (ReleaseIfCurrent, the ready projection) protect the controller's own
// automated reads, where no human is present to judge and an override would be
// a silent correctness hole. And honoring it is never quiet: doBd prints what
// it is letting through.
//
// Deliberately NOT an internal/rollout gate, which is where the GC_* vocabulary
// ratchet in internal/testenv steers a new env read. A Spec must name two
// mechanical code paths it selects between and must bind to a config.City field
// (Spec.ConfigPath is reflection-verified), and rollout precedence is
// builtin < config < env — so registering this knob means minting a city.toml
// field whose presence disarms the guard for every operator and every later
// invocation. What makes the override safe is that it is per-invocation and
// persists nowhere. GC_WORK_RECORD_ENFORCE is the in-tree precedent for the
// shape: same CLI seam, same truthy switch, same operator-facing scope.
const bdRelocatedClassOverrideEnvVar = "GC_BD_ALLOW_RELOCATED_CLASS_READ"

// bdRelocatedClassOverrideEnabled reports whether the operator has explicitly
// taken responsibility for a read this ledger cannot answer by class.
func bdRelocatedClassOverrideEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(bdRelocatedClassOverrideEnvVar))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// bdRelocatedClassGuardedVerbs are the bd read verbs whose argument text names
// ids in a dialect this guard can classify.
//
// `sql` and `query` are the two ad-hoc ones: both take an expression an
// operator or agent wrote by hand, both resolve it against the bd ledger alone,
// and both answer no-match with an empty result and exit 0.
//
// `list`, `ready` and `search` are here for the same reason and they were the
// ones that took longest to see, because the flag the id arrives through does
// not look like an id position. `gc bd list --metadata-field
// gc.root_bead_id=<gcg root>` answered `[]` with exit 0 on a converged split
// city: --metadata-field is not id-VALUED, so the by-id door in cmd_bd_by_id.go
// correctly declined it (a quoted id decides nothing about ownership), and bd
// then ran the projection successfully against the one ledger that holds no
// gcg- row. The value named an id but the VERB is a PROJECTION over a class
// this ledger cannot see, and a projection that cannot see a class must fail
// loudly rather than answer with the empty set. That is the whole of ga-iaj7k's
// Invariant 0, and it is what makes `list` COHERENT with `dep tree` — which
// answers a relocated id from the store that holds it, rather than emptily from
// the one that does not. Two projections over the same data with opposite
// failure semantics is worse than either one alone, because an operator who
// learned the loud one trusts the quiet one.
//
// `search` is the same projection over the same flag: bd registers
// --metadata-field for it too, and it answers no-match with `[]` and exit 0.
// Guarding `list` alone would have minted the asymmetry it retired — one verb
// over, on the same molecule, through the same selector. It shares `list`'s
// scan because it shares bd's selector dialect, so the negatives that keep a
// free-text search answerable hold for both unchanged.
//
// `ready` takes --metadata-field as well but is NOT here: it is refused by
// topology instead, in bdRelocatedClassBlindVerbs, which strictly subsumes what
// this scan would have caught for it. See there for why. `list` stays here
// because its selectors span this ledger's own rows — except when it carries
// --ready, which is not a selector at all but a switch onto the same frontier
// query, and is refused by the same topology arm.
//
// The other verbs are unguarded because they are no longer blind, not because
// they were ever safe:
//
//   - `show`, `update` (including `--claim`), `release-if-current`, `dep list`
//     and `dep tree` are answered IN PROCESS from the binding their class is
//     served from — cmd_bd_by_id.go, wired into doBd immediately after this
//     scan — so they never reach the subprocess for a bead the binding holds.
//   - Spellings of those verbs the in-process arm does not implement — `dep tree
//     --show-all-paths`, `--status`, `--format`, `--direction=both` — are
//     REFUSED there (exit 1, naming the bead and the binding) rather than
//     forwarded WHEN THE BINDING HOLDS THE BEAD, because serving them by
//     dropping the flag would answer a different question than the one asked.
//     On a clean binding miss they fall through to this ledger on the same
//     rule as the bullet below.
//   - Every other bd subcommand that ADDRESSES a reserved-prefix id — in a
//     positional or an id-valued flag — is refused there too WHEN THE BINDING
//     HOLDS IT. A clean binding miss falls through to this ledger, which is
//     then the id's truth: a rig may be configured with a prefix inside the
//     reserved namespace, so the namespace names an authority rather than an
//     exclusive holder.
//
// The selector surface is COMPLETE, and that is checkable rather than hopeful:
// --metadata-field — the only bd flag whose value side is a key=value predicate
// on a read — is registered on exactly three subcommands (list.go, ready.go,
// search.go in the pinned beads module), and every one of them is refused by
// this map or by bdRelocatedClassBlindVerbs.
// TestBdRelocatedClassGuardCoversEverySelectorVerb pins that against bdflags so
// a fourth cannot appear unguarded.
var bdRelocatedClassGuardedVerbs = map[string]bdRelocatedClassScan{
	"sql":    beads.RelocatedClassesInSQL,
	"query":  beads.RelocatedClassesInQueryExpr,
	"list":   beads.RelocatedClassesInSelector,
	"search": beads.RelocatedClassesInSelector,
}

// bdRelocatedClassBlindVerbs are the bd read verbs whose whole RESULT SET omits
// a relocated class, so the trigger is the city's topology and not the argv.
//
// # Why `ready` is here and bare `list` is not
//
// The selector guard above classifies TEXT: it fires when an argument names a
// relocated id namespace in an id-shaped position, because that is the case
// where the empty answer is provably wrong for the predicate that was asked.
// That is the right trigger for `list` and `search`, whose selectors span the
// whole ledger — `bd list --status open` is a question about the rows THIS
// ledger holds and bd answers it correctly.
//
// `ready` is not that shape. It computes a FRONTIER — "the claimable work in
// this store" — and takes no selector that could reach another store, so on a
// city that serves a coordination class from a binding its result is the
// work-class subset of the city's ready set, short by exactly the beads the
// split moved, for every invocation. Measured on a converged split city, `gc
// ready` returned 9 beads including 3 graph-resident ones and matched the API
// id-for-id, while `gc bd ready` returned 5 with none of them, exit 0 — and it
// still returned exit 0 with the relocated binding chmod-000, which is the
// state a loud failure exists for (ga-jbn6f). Scanning argv would have guarded
// the rare `gc bd ready --metadata-field gc.root_bead_id=<gcg root>` and left
// the bare `gc bd ready` — the invocation an operator types, and the one the
// original report measured — answering short and quiet. So the trigger is the
// class assignment in [storage.classes]: a fact about the city, checked before
// any argument is read.
//
// The topology trigger strictly subsumes the selector one for this verb, which
// is why `ready` was removed from bdRelocatedClassGuardedVerbs rather than
// added here alongside it — two triggers for one verb, where one always fires
// first, is a dead branch that reads as coverage.
//
// A city that relocates nothing has no entry to match against, so this guard
// leaves a single-store `gc bd ready` unchanged: same bd binary, same exit code.
// (Its argv still gains the session/order-tracking exclusions added by
// rewriteBdReadyInternalArgs; see bd_ready_internal.go.)
// bdSQLRelocatedClassRefusal returns early on an empty relocated
// set, before this map is consulted at all.
//
// Not guarded here: a `ready` hidden behind an unrecognized root flag, which
// bdRelocatedClassVerb cannot locate. That case already fails closed for TEXT
// (every dialect scan runs over the remaining arguments), and bd itself rejects
// the unknown flag before running anything, so the invocation cannot produce a
// short answer either way.
var bdRelocatedClassBlindVerbs = map[string]bool{
	"ready": true,
}

// bdRelocatedClassFrontierFlag is the bd flag that switches a verb which is not
// a frontier verb onto the frontier query anyway.
//
// Refusing the VERB `ready` and answering `bd list --ready` would have been the
// same asymmetry the selector guard exists to retire, one flag over instead of
// one verb over: bd registers --ready on `list` as "Show only ready issues (no
// active blockers, same semantics as bd ready)" (cmd/bd/list.go), and it
// dispatches to the same GetReadyWork store methods `bd ready` calls. So it
// computes the identical short frontier over the identical one ledger, exits 0,
// and does so with the relocated binding unreadable — the state ga-jbn6f exists
// for. An operator refused on `gc bd ready` who retried with `gc bd list
// --ready` would have got the confident short answer back.
//
// Which verbs accept it is derived from bdflags rather than restated, so a verb
// that grows the flag is covered without an edit here, and
// TestBdRelocatedClassGuardCoversEveryFrontierSurface pins that derivation.
const bdRelocatedClassFrontierFlag = "--ready"

// bdRelocatedClassScan classifies one argument's text in one bd dialect.
type bdRelocatedClassScan func([]beads.RelocatedClass, string) []beads.RelocatedClass

// bdRelocatedClassScanText returns the part of an argument a dialect scan
// should read, and whether there is one.
//
// A separated flag value arrives as its own token (`--metadata-field
// gc.root_bead_id=gcg-1`) and is scanned as a positional. The INLINE spelling
// of the same selector (`--metadata-field=gc.root_bead_id=gcg-1`) is one token
// that begins with a dash, and skipping it wholesale — which is what this scan
// used to do — let a single `=` switch the guard off on the exact query it was
// added for. So the flag NAME is dropped and everything after the first `=` is
// scanned, which is the value bd itself parses out of that token.
//
// A flag carrying no value (`--json`, `-q`) has no value text and is skipped,
// which is what keeps `bd sql --json 'select 1'` from classifying its own flags.
func bdRelocatedClassScanText(arg string) (string, bool) {
	if !strings.HasPrefix(arg, "-") {
		return arg, true
	}
	_, value, inline := strings.Cut(arg, "=")
	if !inline {
		return "", false
	}
	return value, true
}

// bdSQLRelocatedClassRefusal reports whether a `gc bd` invocation is an ad-hoc
// read that names the id namespace of a class this city serves elsewhere, and
// returns the operator-facing refusal when it is.
//
// The override is named HERE rather than inside beads.RelocatedClassRefusal
// because this is the only seam where it works: the same error text is returned
// by BdStore's id-scoped guard, which honors no env var, and a message that
// offers an escape the reader cannot take is worse than one that offers none.
// An escape hatch nobody can find is not an escape hatch — the scan classifies
// TEXT, so a false positive is always possible, and the operator holding one
// needs the way out in the message that stopped them.
func bdSQLRelocatedClassRefusal(cfg *config.City, bdArgs []string) (string, bool) {
	relocated := relocatedBeadClasses(cfg)
	if len(relocated) == 0 {
		return "", false
	}
	verb, verbArgs, resolved := bdRelocatedClassVerb(bdArgs)
	// The topology arm runs first and reads no predicate: a frontier read is
	// short by the relocated class whatever selector it was given.
	if op, frontier := bdRelocatedClassFrontierRead(verb, verbArgs, resolved); frontier {
		return beads.RelocatedClassFrontierRefusal(op, relocated).Error(), true
	}
	scans, op := bdRelocatedClassScans(verb, resolved)
	if len(scans) == 0 {
		return "", false
	}
	var matched []beads.RelocatedClass
	seen := make(map[string]bool, len(relocated))
	for _, arg := range verbArgs {
		text, scannable := bdRelocatedClassScanText(arg)
		if !scannable {
			continue
		}
		for _, namedIn := range scans {
			for _, class := range namedIn(relocated, text) {
				if seen[class.Class] {
					continue
				}
				seen[class.Class] = true
				matched = append(matched, class)
			}
		}
	}
	if len(matched) == 0 {
		return "", false
	}
	return beads.RelocatedClassRefusal(op, matched).Error(), true
}

// bdRelocatedClassEscapeHint is the sentence appended to a refusal that is
// actually being ENFORCED, naming the knob that lifts it.
//
// It is not part of beads.RelocatedClassRefusal because that same text is
// returned by BdStore's id-scoped guard, which honors no env var: a message
// that offers an escape its reader cannot take is worse than one that offers
// none. And it is not appended when the override is already set, because there
// the operator is being told what they overrode, not how.
//
// The scan classifies TEXT, so a false positive is always possible — a work-row
// query whose value legitimately holds a relocated id (gc.drain_control_id) is
// indistinguishable from a class-scoped one. An escape hatch nobody can find is
// not an escape hatch, so it travels with the refusal that stopped them.
//
// frontier selects the wording for the topology arm, where there is no argument
// to have misclassified. That refusal is never a false positive — the class
// really is served elsewhere and the frontier really is short — so the sentence
// cannot be about a misread predicate. What it names instead is the narrower
// question the short answer does answer, because a rig-local or one-ledger
// frontier is a thing an operator sometimes wants on purpose.
func bdRelocatedClassEscapeHint(frontier bool) string {
	if frontier {
		return fmt.Sprintf(" If the work-class subset is the answer you want — a deliberate look at this one ledger "+
			"rather than the city's frontier — %s=1 runs it anyway.", bdRelocatedClassOverrideEnvVar)
	}
	return fmt.Sprintf(" If this read is about work rows that merely REFERENCE such an id — a metadata comparison on "+
		"gc.drain_control_id, say — it is a question this ledger can answer, and %s=1 runs it anyway.",
		bdRelocatedClassOverrideEnvVar)
}

// bdRelocatedClassInvocationComputesFrontier reports whether an argv is refused
// by the city's topology rather than by its argument text, so the CLI can print
// the escape hint that matches the arm that fired.
func bdRelocatedClassInvocationComputesFrontier(bdArgs []string) bool {
	verb, verbArgs, resolved := bdRelocatedClassVerb(bdArgs)
	_, frontier := bdRelocatedClassFrontierRead(verb, verbArgs, resolved)
	return frontier
}

// bdRelocatedClassFrontierRead reports whether an invocation computes bd's
// ready frontier — by verb or by flag — and the name the refusal reports the
// read under.
//
// The name carries the flag when the flag is what made it a frontier, because
// an operator who typed `gc bd list --ready` and read a refusal about "bd list"
// would look for a selector they never wrote.
func bdRelocatedClassFrontierRead(verb string, verbArgs []string, resolved bool) (string, bool) {
	if !resolved {
		return "", false
	}
	if bdRelocatedClassBlindVerbs[verb] {
		return "bd " + verb, true
	}
	if !bdflags.BoolFlags(verb)[bdRelocatedClassFrontierFlag] {
		return "", false
	}
	for _, arg := range verbArgs {
		if bdRelocatedClassFrontierFlagIsOn(arg) {
			return "bd " + verb + " " + bdRelocatedClassFrontierFlag, true
		}
	}
	return "", false
}

// bdRelocatedClassFrontierFlagIsOn reports whether one argv token turns the
// frontier flag on.
//
// A bool flag arrives bare (`--ready`) or inline (`--ready=true`), and only the
// inline spelling can turn it OFF — `--ready=false` really does run an ordinary
// ledger query, so refusing it would be a false positive on a selector this
// ledger can answer. A value bd's own flag parser would reject fails CLOSED:
// bd exits before running anything, so the invocation produces no answer to be
// short, and a guard a typo can switch off is not a guard.
func bdRelocatedClassFrontierFlagIsOn(arg string) bool {
	name, value, inline := strings.Cut(arg, "=")
	if name != bdRelocatedClassFrontierFlag {
		return false
	}
	if !inline {
		return true
	}
	on, err := strconv.ParseBool(strings.TrimSpace(value))
	return err != nil || on
}

// bdRelocatedClassScans returns the dialect scans to run over an invocation's
// positional arguments, and the name the refusal reports the read under. An
// unresolved verb runs every scan — see bdRelocatedClassVerb for why the
// ambiguous case fails closed rather than disengaging.
func bdRelocatedClassScans(verb string, resolved bool) ([]bdRelocatedClassScan, string) {
	if !resolved {
		return []bdRelocatedClassScan{beads.RelocatedClassesInSQL, beads.RelocatedClassesInQueryExpr},
			"bd read (subcommand hidden behind an unrecognized flag)"
	}
	if namedIn, guarded := bdRelocatedClassGuardedVerbs[verb]; guarded {
		return []bdRelocatedClassScan{namedIn}, "bd " + verb
	}
	return nil, ""
}

// bdRelocatedClassVerb resolves the bd subcommand in an argv and the arguments
// that follow it.
//
// bd accepts its root flags BEFORE the subcommand (`bd --json sql ...`,
// `bd -C /d query ...`), and `gc bd` forwards argv verbatim — extractBdScopeFlags
// strips only --city/--rig — so indexing bdArgs[0] read a flag token as the verb
// and disarmed this guard on an ordinary invocation of the command it protects.
// bdflags.SplitGlobalFlags is the tree's answer to that hazard and is already
// used by the sibling pre-flight three lines above this one in doBd.
//
// The ambiguous case fails CLOSED. An unrecognized flag may or may not consume
// the next token as its value, so the verb cannot be located; rather than
// disengage, the scan judges every remaining argument. A guard a typo can
// switch off is not a guard, and the cost of the choice is bounded: only text
// that actually names a relocated namespace in an id-shaped position refuses.
func bdRelocatedClassVerb(bdArgs []string) (verb string, verbArgs []string, ok bool) {
	globals := bdflags.GlobalValueFlags()
	bools := bdflags.GlobalBoolFlags()
	for i := 0; i < len(bdArgs); i++ {
		arg := bdArgs[i]
		if !strings.HasPrefix(arg, "-") {
			return arg, bdArgs[i+1:], true
		}
		if strings.IndexByte(arg, '=') >= 0 || bools[arg] {
			continue
		}
		if globals[arg] {
			i++
			continue
		}
		// Unrecognized flag: the verb is undecidable from here on, so scan
		// everything that is left under every dialect this guard knows.
		return "", bdArgs[i+1:], false
	}
	return "", nil, false
}

// bdRelocatedClassCreateVerbs are the bd subcommands that MINT a bead from
// argv, mapped to the bdflags manifest describing their flags.
//
// `create` is the ordinary one, `new` is the alias bd registers for it, and `q`
// is quick capture — the same mint through a shorter dialect (-t/--type,
// -l/--labels, -p/--priority, --parent). bdflags pins no manifest for `q`,
// which costs nothing here: the flags that state a bead's CLASS are read by
// name below, and the manifest is consulted only to step over OTHER flags'
// values.
var bdRelocatedClassCreateVerbs = map[string]string{
	"create": "create",
	"new":    "create",
	"q":      "q",
}

// bdRelocatedClassMintPaths names the gc-native command that mints a bead of
// each relocatable class into the binding the class is served from.
//
// A refusal that names no alternative leaves the operator holding a command
// that does not work and no command that does, so this table is part of the
// message rather than a nicety.
// TestBdRelocatedClassCreateNamesAMintPathForEveryRelocatableClass pins it
// against infraMigrationClasses and resolves every entry in the real command
// tree, so neither a new class nor a renamed command can leave a refusal
// pointing at nothing.
//
// The commands themselves are coordclass.MintCommand's, the one table every
// class refusal quotes (the class-must-not-flip guard's included).
var bdRelocatedClassMintPaths = map[string]string{
	config.BeadClassGraph:     coordclass.MintCommand(coordclass.ClassGraph),
	config.BeadClassMessaging: coordclass.MintCommand(coordclass.ClassMessaging),
	config.BeadClassSessions:  coordclass.MintCommand(coordclass.ClassSessions),
	config.BeadClassOrders:    coordclass.MintCommand(coordclass.ClassOrders),
	config.BeadClassNudges:    coordclass.MintCommand(coordclass.ClassNudges),
}

// bdRelocatedClassCreateShapeFlags are the create-dialect flags that state a
// prospective bead's CLASS, and how each lands on the bead the classifier
// judges. Title, priority, description and assignee are absent because
// classification does not read them — they are stepped over, not modeled.
var bdRelocatedClassCreateShapeFlags = map[string]func(*beads.Bead, string) error{
	"--type":     bdRelocatedClassCreateInfallible(bdRelocatedClassCreateSetType),
	"-t":         bdRelocatedClassCreateInfallible(bdRelocatedClassCreateSetType),
	"--labels":   bdRelocatedClassCreateAddLabels,
	"-l":         bdRelocatedClassCreateAddLabels,
	"--label":    bdRelocatedClassCreateAddLabels,
	"--metadata": bdRelocatedClassCreateInfallible(bdRelocatedClassCreateAddMetadata),
}

// bdRelocatedClassCreateInfallible adapts a shape recorder that cannot fail to
// the table's signature.
func bdRelocatedClassCreateInfallible(apply func(*beads.Bead, string)) func(*beads.Bead, string) error {
	return func(shape *beads.Bead, value string) error {
		apply(shape, value)
		return nil
	}
}

// bdRelocatedClassCreateSetType records a --type value on the prospective bead.
func bdRelocatedClassCreateSetType(shape *beads.Bead, value string) {
	shape.Type = strings.TrimSpace(value)
}

// bdRelocatedClassCreateAddLabels records a --labels value, which bd parses as
// a cobra StringSlice — ONE CSV record, quotes stripped — so `-l triage,gc:nudge`
// states two labels and the second one decides the class, and `-l '"wisp"'`
// states the label wisp. bdLabelFlagValues parses it the same way; a value bd
// itself would reject is an error, and the create is refused rather than
// guessed at.
func bdRelocatedClassCreateAddLabels(shape *beads.Bead, value string) error {
	labels, err := bdLabelFlagValues(value)
	if err != nil {
		return err
	}
	shape.Labels = append(shape.Labels, labels...)
	return nil
}

// bdRelocatedClassCreateAddMetadata records a --metadata value, which bd parses
// as a JSON object. It decodes through beads.StringMap so a value bd stores as
// a JSON number or boolean reads here exactly as it reads back off the wire.
//
// A body this cannot decode — malformed JSON, or the `@file.json` spelling
// whose object is not in argv at all — contributes nothing to the shape. Under
// `gc bd` that is not a swallowed error, but the shield is a gc guard rather
// than bd: bdRigQualifiedMetadataRefusal (cmd_bd.go) runs unconditionally ahead
// of this one and refuses both spellings on every verb it admits — create, its
// `new` alias, and update. `q`, the third mint verb here, has no --metadata
// flag at all (bd q --help), so every mint verb that can carry one is refused
// before this function is reached.
//
// Attributing that to bd instead would be wrong, because bd's own behavior
// differs by spelling: it rejects a malformed inline body (identical parse,
// exit non-zero, no write) but it RESOLVES `@file.json` — that spelling states
// its object in a file, so a token unreadable here is one bd would read and
// mint from.
func bdRelocatedClassCreateAddMetadata(shape *beads.Bead, value string) {
	var fields beads.StringMap
	if err := json.Unmarshal([]byte(value), &fields); err != nil {
		return
	}
	if shape.Metadata == nil {
		shape.Metadata = beads.StringMap{}
	}
	for key, text := range fields {
		shape.Metadata[key] = text
	}
}

// bdRelocatedClassCreateShape builds the bead a create WOULD mint, from the
// only evidence this seam has: argv.
//
// It reads the three fields coordclass.Classify decides on — type, labels,
// metadata — in every spelling cobra accepts for them: separated
// (`--type message`), inline (`--type=message`), and attached shorthand
// (`-tmessage`). Any other flag is stepped over, and its value with it when the
// pinned manifest says it takes one separately, so a title like `--title
// --type` can never be read as the flag it spells.
//
// The file-backed create forms are NOT stated in argv, so this function does not
// see them; bdRelocatedClassCreateRefusal handles them before it reaches here:
//
//   - `create --graph <plan>` carries a JSON graph-apply plan. It is decoded in
//     the beads.GraphApplyPlan shape bd itself consumes and classified with
//     coordclass.ClassifyGraphPlan — no reparse of bd's format, no drift.
//   - `create -f/--file <file>` carries bd's own multi-issue markdown. Reparsing
//     that format here would drift from bd, so on a split city it fails closed
//     rather than forward a payload this cannot classify.
//
// One argv-shaped input remains a documented limit rather than a guessed one: a
// shorthand CLUSTER (`-qtmessage`) hides the type behind another shorthand, and
// decomposing one needs to know which letters take values — bdflags pins that
// per FLAG, not per letter. (A `--metadata` value this cannot read as the inline
// JSON object bd expects likewise contributes nothing to the shape rather than a
// wrong guess.)
//
// Three MINT VERBS are outside THIS guard, because bdRelocatedClassCreateVerbs
// holds only create/new/q: `bd import` replays a JSONL export with issue_type
// and labels carried verbatim, `bd batch` reads a create grammar from stdin or
// a file, and `bd create-form` mints from a form. The class-must-not-flip guard
// (class_flip_guard.go) judges all three on a split city: import classifies
// every row (and --skip-infra imports the work rows only), batch classifies
// every create line, and create-form, which cannot be classified, is refused.
//
// The guard is a floor on stranded mints, not a proof of their impossibility:
// the file-backed forms above close the two highest-value doors on the create
// verbs it covers, and the migration's containment check only REPORTS strays
// already on disk — it detects them, it does not move them.
func bdRelocatedClassCreateShape(manifest string, verbArgs []string) (beads.Bead, error) {
	values := bdflags.ValueFlags(manifest)
	var shape beads.Bead
	for i := 0; i < len(verbArgs); i++ {
		name, value, stated := bdRelocatedClassCreateFlagValue(verbArgs[i])
		apply, statesTheShape := bdRelocatedClassCreateShapeFlags[name]
		var err error
		switch {
		case !statesTheShape:
			if !stated && values[name] {
				i++
			}
		case stated:
			err = apply(&shape, value)
		case i+1 < len(verbArgs):
			i++
			err = apply(&shape, verbArgs[i])
		}
		if err != nil {
			return beads.Bead{}, fmt.Errorf("%s: %w", name, err)
		}
	}
	return shape, nil
}

// bdRelocatedClassCreateFlagValue splits one argv token into the flag it names
// and the value it states inside the same token, if any.
//
// cobra accepts a value flag two ways without a following token: `--type=x`
// and the attached shorthand `-tx`. Reading only the first left `-tmessage`
// classifying as an unnamed type, which is a create the guard would have
// forwarded on a spelling bd itself accepts.
func bdRelocatedClassCreateFlagValue(arg string) (name, value string, stated bool) {
	if name, value, inline := strings.Cut(arg, "="); inline {
		return name, value, true
	}
	if len(arg) > 2 && arg[0] == '-' && arg[1] != '-' {
		return arg[:2], arg[2:], true
	}
	return arg, "", false
}

// fileCreateForm names a create form that states its beads in a FILE rather than
// in argv, which bdRelocatedClassCreateShape cannot see.
type fileCreateForm int

const (
	// fileCreateNone is an argv-shaped create (or a verb with no file form).
	fileCreateNone fileCreateForm = iota
	// fileCreateGraph is `create --graph <plan>`: a JSON graph-apply plan.
	fileCreateGraph
	// fileCreateBulk is `create -f/--file <file>`: bd's multi-issue markdown.
	fileCreateBulk
)

// bdRelocatedClassCreateFileForm reports whether a create states its beads in a
// file, and returns the file path when it does.
//
// It walks verbArgs with the same manifest-aware stepping bdRelocatedClassCreateShape
// uses, so a value flag whose value happens to spell `--graph` or `-f` (a title
// of `--graph`, say) is stepped over rather than misread as the flag it names.
// The file flags are read by the same cobra spellings as the shape flags:
// separated (`--graph plan`), inline (`--graph=plan`), and attached shorthand
// (`-fplan`). A file flag with no value is reported with an empty path; bd
// rejects it and mints nothing, so the caller's graph arm falls through safely.
//
// The FINAL occurrence of each file flag decides: pflag keeps the last value of
// a repeated value flag, an empty or missing final value included. `--file` and
// `--graph` are distinct flags, so neither supersedes the other; any `-f/--file`
// makes this a bulk create, which fails closed here as it does in
// judgeBdCreate. A separated file flag's value
// is consumed as a value even when it spells a flag (`--graph --file` names a
// plan called `--file`), exactly as any other separated value flag's is.
func bdRelocatedClassCreateFileForm(manifest string, verbArgs []string) (fileCreateForm, string) {
	values := bdflags.ValueFlags(manifest)
	last := map[fileCreateForm]string{}
	for i := 0; i < len(verbArgs); i++ {
		name, value, stated := bdRelocatedClassCreateFlagValue(verbArgs[i])
		// A flag names a file form only when the verb actually takes it as a
		// value flag; `q` pins no --graph/--file, so its tokens are not one.
		if !values[name] {
			continue
		}
		form := fileCreateFormForFlag(name)
		if !stated {
			value = ""
			if i+1 < len(verbArgs) {
				i++
				value = verbArgs[i]
			}
		}
		if form != fileCreateNone {
			last[form] = value
		}
	}
	for _, form := range []fileCreateForm{fileCreateBulk, fileCreateGraph} {
		if path, seen := last[form]; seen {
			return form, path
		}
	}
	return fileCreateNone, ""
}

// fileCreateFormForFlag maps a create flag to the file form it introduces, or
// fileCreateNone for a flag that states its value in argv.
func fileCreateFormForFlag(name string) fileCreateForm {
	switch name {
	case "--graph":
		return fileCreateGraph
	case "-f", "--file":
		return fileCreateBulk
	default:
		return fileCreateNone
	}
}

// bdRelocatedClassGraphPlanClass classifies the plan a `create --graph <path>`
// would apply, reporting parsed=false when the plan file cannot be read or
// decoded.
//
// The plan file is JSON in the beads.GraphApplyPlan shape bd consumes —
// internal/beads.ApplyGraphPlanWithStorage marshals exactly this struct before
// handing the path to bd — so decoding it here and classifying with
// coordclass.ClassifyGraphPlan is the same decision the router and the migration
// make, not a reparse of bd's format.
//
// A RELATIVE path is resolved against scopeRoot, because that is the directory
// bd will read it from: doBd runs the subprocess with cmd.Dir = target.ScopeRoot.
// Reading it in the wrapper's own cwd instead resolved the same token against two
// different roots, and the damaging direction is silent — the plan exists under
// the scope root but not under cwd, this read fails, parsed=false forwards the
// create, and bd finds the plan and mints the relocated-class bead. Two roots for
// one path is also how a plan could be classified against a DIFFERENT file that
// happens to sit at the same relative path under cwd.
//
// bd's own `-C/--directory` does not disturb this. Despite its help text
// ("Change to this directory before running the command (like git -C)"), `-C`
// selects the beads PROJECT bd opens — it is validated as such, with
// `cannot use -C directory "...": no beads project found` — and is not the base
// for a relative path argument. bd resolves `--graph <path>` against its process
// cwd, and doBd pins that cwd with a single unconditional
// `cmd.Dir = target.ScopeRoot` (cmd_bd.go), the same root threaded here, so this
// read and bd's read name the same file with or without `-C`. Probed against bd
// 1.1.0 in both directions: with the plan present in cwd only, bd parses it even
// under `-C <other project>`; with the plan present under the `-C` directory
// only, bd reports it missing.
//
// parsed=false is not a swallowed error: bd applies the identical json.Unmarshal
// and exits non-zero WITHOUT writing when it fails, so a plan unreadable here
// cannot become a bead either. The caller forwards it to fail at bd rather than
// refusing a create that would mint nothing.
//
// Only a regular file is read here. A pipe (`<(...)`, /dev/stdin) can be read
// once, and reading it here would leave the class-must-not-flip guard, which
// runs next, an empty plan to refuse. That guard's node-by-node judge
// (judgeBdCreateGraph) reads the pipe instead and hands bd the bytes it judged.
// It runs on every city this guard can refuse on (storeClassHolds is non-nil
// whenever a class is relocated), and it refuses every node whose class the
// work store does not hold, so a pipe left unread here is still refused when
// it would mint a relocated class.
//
// node is the key of the first node that classifies as class on its own, so a
// refusal can name the bead that makes the plan a relocated-class mint; it is
// empty when no single node does (a plan classified by its graph markers across
// nodes, or by metadata_refs).
func bdRelocatedClassGraphPlanClass(scopeRoot, path string) (class coordclass.Class, node string, parsed bool) {
	if scopeRoot != "" && path != "" && !filepath.IsAbs(path) {
		path = filepath.Join(scopeRoot, path)
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return coordclass.ClassWork, "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return coordclass.ClassWork, "", false
	}
	var plan beads.GraphApplyPlan
	if err := json.Unmarshal(data, &plan); err != nil {
		return coordclass.ClassWork, "", false
	}
	class = coordclass.ClassifyGraphPlan(&plan)
	for _, n := range plan.Nodes {
		if n.Key != "" && coordclass.Classify(beads.Bead{Type: n.Type, Labels: n.Labels, Metadata: n.Metadata}) == class {
			return class, n.Key, true
		}
	}
	return class, "", true
}

// bdRelocatedClassCreateRefusal reports whether a `gc bd` invocation would mint
// a bead of a class this city serves from a storage binding, and returns the
// operator-facing refusal when it would.
//
// This is the write side of the same split the read guard above covers, over
// the create verbs that state their beads in argv — not over every way bd can
// mint: `import`, `batch` and `create-form` are judged by the class-must-not-flip
// guard instead, as documented on bdRelocatedClassCreateShape. Where it does fire it fails differently from the
// read guard: a blind READ answers emptily and can be re-run once the operator
// knows better, while a blind CREATE leaves a row in the wrong ledger under the
// wrong prefix — a bead no later read finds, and no migration moves, because
// renaming it into the class namespace afterwards is not something any backend
// can do.
//
// It refuses rather than reroutes because rerouting is impossible on this seam:
// only argv crosses to the bd subprocess, and the binding is opened in process.
// The gc-native commands in bdRelocatedClassMintPaths are the supported doors,
// and the refusal names the one that fits.
//
// The classifier is coordclass.Classify — the production one the router and the
// migration use — and not a lookalike label list. The split is not type-shaped:
// an extmsg record is a type=task bead carrying a gc:extmsg-* label and a nudge
// is a type=chore bead, so any table written here would have to relearn the
// boundary and would drift from it.
//
// scopeRoot is the directory doBd will run bd in (target.ScopeRoot), and it is
// threaded here for the file-backed arms: a relative `--graph` path names a file
// relative to THAT root, not to the wrapper's cwd. An empty scopeRoot means no
// root is known and relative paths resolve as the process sees them.
//
// An undecidable verb — a subcommand hidden behind a root flag that is in
// NEITHER global manifest — returns no refusal, unlike the read scan's
// fail-closed judgment of every remaining token. The premise is that a flag this
// package does not know is one bd does not know either, so bd rejects it and
// exits before creating anything. That premise holds only while the manifests in
// internal/bdflags track bd's real persistent flags, and it did not hold once:
// --profile was filed as a bool and --database, --server-url and --mem-profile
// were in neither map, so four flags bd accepts and mints behind reached this arm
// and switched the guard off. (Two of those four, --profile and --server-url, no
// longer exist upstream as of v1.3.0-rc.2, so for them the premise now genuinely
// holds; --database and --mem-profile are carried in the value manifest.)
// The manifests are pinned exactly — value and bool
// sets compared separately by TestGlobalValueFlagsIsComplete and
// TestGlobalBoolFlagsIsComplete — so restoring that premise is a build failure
// away rather than a silent fail-open, and
// TestBdCreateRefusesAnInfraShapedCreateBehindABdRootFlag pins the composition
// from this end. Failing closed here instead is not the cheaper answer: with no
// verb there is no dialect either, so judging the remaining tokens under the
// create dialect would refuse `gc bd <unknown-flag> list --type message`, a READ.
func bdRelocatedClassCreateRefusal(cfg *config.City, scopeRoot string, bdArgs []string) (string, bool) {
	relocated := relocatedBeadClasses(cfg)
	if len(relocated) == 0 {
		return "", false
	}
	verb, verbArgs, resolved := bdRelocatedClassVerb(bdArgs)
	if !resolved {
		return "", false
	}
	manifest, mints := bdRelocatedClassCreateVerbs[verb]
	if !mints {
		return "", false
	}
	// The file-backed create forms carry their beads outside argv, so they are
	// decided here before the argv-shape walk below — which would see no shape
	// and forward — reaches them.
	switch form, path := bdRelocatedClassCreateFileForm(manifest, verbArgs); form {
	case fileCreateGraph:
		// A --graph plan is JSON in the beads.GraphApplyPlan shape bd consumes,
		// so it classifies without drift via coordclass.ClassifyGraphPlan. An
		// unreadable or malformed plan is left to fall through to bd, which
		// applies the identical parse and mints nothing when it fails, so there
		// is nothing for this guard to strand. A plan that is not a regular
		// file is left unread for the class-must-not-flip guard to judge
		// (bdRelocatedClassGraphPlanClass).
		if class, node, parsed := bdRelocatedClassGraphPlanClass(scopeRoot, path); parsed {
			msg, refused := bdRelocatedClassMatch(verb, relocated, class)
			if refused && node != "" {
				msg += fmt.Sprintf(" The plan's node %q is a %s-class bead.", node, class)
			}
			return msg, refused
		}
	case fileCreateBulk:
		// A -f/--file payload is bd's own multi-issue markdown, whose per-issue
		// type and labels can name a relocated class. Reparsing that format here
		// would drift from bd, so on a split city it fails closed rather than
		// forward a payload this guard cannot classify.
		return bdRelocatedClassCreateFileRefusalText(verb, relocated), true
	}
	// A work-class shape matches nothing: relocatedBeadClasses never names the
	// work class, which is the residual one and the one bd's ledger holds.
	shape, err := bdRelocatedClassCreateShape(manifest, verbArgs)
	if err != nil {
		return fmt.Sprintf("bd %s: refused on this split city: gc cannot read %v the way bd does, so it cannot tell which storage class the bead would have. Nothing was written.", verb, err), true
	}
	return bdRelocatedClassMatch(verb, relocated, coordclass.Classify(shape))
}

// bdRelocatedClassMatch returns the create refusal for a prospective bead CLASS
// when this city serves that class from a storage binding, and ("", false) when
// the class is the work class bd's ledger holds. It is the shared tail of every
// create arm — argv-shaped and file-backed alike — so they cannot disagree about
// what a relocated class is.
func bdRelocatedClassMatch(verb string, relocated []beads.RelocatedClass, class coordclass.Class) (string, bool) {
	for _, candidate := range relocated {
		if candidate.Class == class.String() {
			return bdRelocatedClassCreateRefusalText(verb, candidate), true
		}
	}
	return "", false
}

// bdRelocatedClassCreateRefusalText renders the refusal for one stranded mint:
// what the create would make, where beads of that kind actually live, and the
// command that mints one there.
//
// It is built here rather than in internal/beads because that package's
// relocated-class messages are READ-shaped — they steer the reader to `gc bd
// show` and the federated projections — and a create needs the opposite advice.
func bdRelocatedClassCreateRefusalText(verb string, class beads.RelocatedClass) string {
	where := strings.TrimSpace(class.Location)
	if where == "" {
		where = "another store"
	}
	mint := ""
	if path := bdRelocatedClassMintPaths[class.Class]; path != "" {
		mint = fmt.Sprintf(" Mint it with `%s`, which writes the binding that class is served from.", path)
	}
	return fmt.Sprintf("bd %s would mint a %s-class bead, and this city serves %s-class beads (id prefix %q) from %s. "+
		"bd writes the work ledger and nothing else, so the bead would land where the %s subsystem never reads it — and "+
		"nothing would report that, because bd would have done exactly what it was asked. A bead minted under the work "+
		"prefix cannot be moved into the class namespace afterwards, so this is refused before anything is written.%s",
		verb, class.Class, class.Class, class.IDPrefix+"-", where, class.Class, mint)
}

// bdRelocatedClassCreateFileRefusalText renders the fail-closed refusal for a
// `create -f/--file <file>` on a split city.
//
// Unlike a --graph plan — JSON in the shape bd consumes, classified without drift
// — a -f/--file payload is bd's own multi-issue markdown, and classifying it
// would mean reimplementing bd's parser and drifting from it. Its per-issue type
// and labels CAN name a relocated class, so the guard cannot prove the file mints
// no relocated bead, and a bead stranded under the work prefix cannot be moved
// into a class namespace afterwards. It therefore refuses before any write and
// names the doors that ARE classified: an inline create read from argv, or the
// class-native mint command for each class this city relocates.
func bdRelocatedClassCreateFileRefusalText(verb string, relocated []beads.RelocatedClass) string {
	var served strings.Builder
	for i, class := range relocated {
		if i > 0 {
			served.WriteString(", ")
		}
		served.WriteString(class.Class)
		if mint := bdRelocatedClassMintPaths[class.Class]; mint != "" {
			fmt.Fprintf(&served, " (%s)", mint)
		}
	}
	return fmt.Sprintf("bd %s reads its beads from a file, and this city serves these classes from a separate storage "+
		"binding: %s. bd writes the work ledger only, so any bead of those classes in that file would land where its "+
		"class is never read, and a bead minted under the work prefix cannot be moved into the class namespace "+
		"afterwards. This guard classifies a create from its argv and will not reparse bd's file format, so it cannot "+
		"prove a file-backed create mints no relocated bead — it is refused before anything is written. Create work "+
		"beads inline with `gc bd %s ...` (classified from argv), or mint an infra bead with the class-native command "+
		"shown above.",
		verb, served.String(), verb)
}

// relocatedClassLocation describes where a binding serves from, for the
// operator reading a refusal. It reports the configured location rather than
// the opened one so it is available to every process that loads the config,
// including the ones that never open the binding.
func relocatedClassLocation(storage config.StorageConfig, binding string) string {
	where := strings.TrimSpace(configuredBindingLocation(storage.Bindings[binding]))
	provider := strings.TrimSpace(storage.Bindings[binding].Provider)
	switch {
	case where != "" && provider != "":
		return fmt.Sprintf("the %q storage binding (provider %s, %s)", binding, provider, where)
	case where != "":
		return fmt.Sprintf("the %q storage binding (%s)", binding, where)
	default:
		return fmt.Sprintf("the %q storage binding", binding)
	}
}

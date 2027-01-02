package config

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// QueryTopology is the pair of CITY facts a generated query has to be built
// against, as opposed to the agent facts the *Agent receiver already carries.
//
// They have different sources and neither can be derived from the other. Beads
// comes from [beads] in city.toml. FederatedReady comes from the storage routes
// the process resolved — cmd/gc asks graphClassBinding, the same question
// resolveClassStore asks to choose its branch — and a city that has served a
// split can answer yes with no [storage] section left to read.
type QueryTopology struct {
	// Beads carries the bd CLI semantics this city may rely on.
	Beads BeadsConfig
	// FederatedReady is true when the city serves a coordination class from a
	// store `bd` in the agent's work directory cannot reach. Generated queries
	// then read claimable work through the city-wide federated reader instead
	// of single-store `bd ready`, which on such a city answers with the copies
	// the migration retained and nothing else — an authoritative-looking short
	// array that a work query cannot tell apart from "no work".
	//
	// The zero value is the single-store city every deployment has today, and
	// the generated command for it is byte-for-byte the one it already runs.
	//
	// It is also the switch for reading through the federated reader on a city
	// that relocates nothing: cmd/gc sets it per agent for the discovery
	// placeholders a cross-store-eligible agent's prompt renders on a city with
	// rigs (promptQueryTopology). A topology built that way describes that
	// agent's prompt, not the city.
	FederatedReady bool
	// WithheldContinuation builds the work query `gc hook --claim` re-reads a
	// store with when every row its first read served there was withheld by the
	// gc.work_outcome=blocked veto, which bd ready does not apply. The query and
	// its tiers, in their order, are the generated ones, with two changes in
	// every tier a claim takes rows from:
	//   - the rows named in $GC_HOOK_WITHHELD are dropped right after the read,
	//     before the tier picks or cuts anything;
	//   - the tier's window grows by $GC_HOOK_CONTINUATION_EXTRA, so the
	//     dropped rows still leave it full.
	// Nothing in it reads a store unbounded. A custom work_query has no such
	// variant.
	WithheldContinuation bool
}

// Environment of a WithheldContinuation work query, set by `gc hook --claim`
// for each continuation read.
const (
	// WorkQueryWithheldEnv names the comma-separated ids the claim's veto has
	// withheld so far in the store being read.
	WorkQueryWithheldEnv = "GC_HOOK_WITHHELD"
	// WorkQueryContinuationExtraEnv names how many rows each claim tier's
	// window grows by: the withheld ids so far, plus one page.
	WorkQueryContinuationExtraEnv = "GC_HOOK_CONTINUATION_EXTRA"
)

// claimWindowLimitArg renders the --limit of a tier a claim takes rows from:
// the tier's own window, or in the withheld continuation the window grown by
// $GC_HOOK_CONTINUATION_EXTRA.
func claimWindowLimitArg(window int, topo QueryTopology) string {
	if !topo.WithheldContinuation {
		return "--limit=" + strconv.Itoa(window)
	}
	return "--limit=$((" + strconv.Itoa(window) + " + ${" + WorkQueryContinuationExtraEnv + ":-0}))"
}

// excludeWithheldFilterScript drops, in place, the rows of the JSON array in
// shellVar whose id is named in $GC_HOOK_WITHHELD. Outside the withheld
// continuation it is empty, and inside it a read with nothing to drop costs no
// jq process. Like excludeClaimantsFilterScript, it leaves an unaffected or
// unparseable payload as it was.
func excludeWithheldFilterScript(shellVar string, topo QueryTopology) string {
	if !topo.WithheldContinuation {
		return ""
	}
	pred := `((.id // "") as $gc_wid | (($ENV.` + WorkQueryWithheldEnv + ` // "") | split(",")) | any(.[]; . != "" and . == $gc_wid))`
	filter := `if type == "array" and any(.[]; ` + pred + `) then [.[] | select((` + pred + `) | not)] else empty end`
	v := `"$` + shellVar + `"`
	return `if [ -n "$` + WorkQueryWithheldEnv + `" ] && [ -n ` + v + ` ] && [ ` + v + ` != "[]" ]; then ` +
		`gc_unwithheld=$(printf "%s" ` + v + ` | jq -c ` + shellquote.Quote(filter) + ` 2>/dev/null); ` +
		`[ -n "$gc_unwithheld" ] && ` + shellVar + `="$gc_unwithheld"; ` +
		`fi; `
}

// includeEphemeralReady reports whether generated ready reads may ask for the
// wisp/ephemeral tier.
func (t QueryTopology) includeEphemeralReady() bool {
	return t.Beads.UsesBD105ReadySemantics()
}

// Ready reader commands. bdReadyCommand reads exactly one store — whichever one
// `bd` resolves from the working directory — and is what every city runs today.
// gcReadyCommand is the in-process federation over every store a city spreads
// work across (cmd/gc's `gc ready`); it accepts every flag the queries in this
// file generate, so the swap is the command word and nothing else. That is a
// claim about THESE queries, not about all of `bd ready`: `gc ready` registers
// the generated subset and rejects the rest of bd's ready surface, which is why
// the operator-facing refusals that steer at it say so
// (internal/beads/bdsql_relocation.go RelocatedClassFrontierRefusal).
const (
	bdReadyCommand = "bd ready"
	gcReadyCommand = "gc ready"
	// bdListInProgressCommand is the crash-recovery tier's single-store read.
	// It is a fifth swap site alongside the four `bd ready` ones: it reads a
	// STATUS rather than the ready set, but it is just as blind to a claim
	// living in a relocated class binding, which is what made a session unable
	// to see work it already owned.
	bdListInProgressCommand = "bd list --status in_progress"
)

// readyReaderCommand returns the reader a generated query asks for claimable
// work with.
func readyReaderCommand(federated bool) string {
	if federated {
		return gcReadyCommand
	}
	return bdReadyCommand
}

// workQueryReadFailure returns the clause every generated store read appends:
// if the read failed, the whole query fails — with the reader's own exit status
// and a stderr line naming what failed — instead of capturing the failure into
// an empty $r and falling through.
//
// Falling through is the defect this closes. Every tier ends in the same
// terminal `printf "[]"`, so a tier that swallowed its reader's failure turned
// "bd could not be run" or "the store could not be read" into "[]" with exit 0
// — byte-for-byte the answer an idle queue gives. `gc hook` read it as no work
// and `gc hook --claim` drained the seat on it. The live case was a worker whose
// login shell dropped bd from PATH: every read failed with "command not found",
// the query printed "[]", and a fresh seat was spawned and drained every few
// minutes while its routed bead was never claimed.
//
// One failed tier fails the whole query, even when a later tier could still
// answer. That is deliberate. The tiers are ordered by obligation — the work
// this session already owns, then work assigned to it, then fresh routed work —
// and a later tier's answer is only correct given the earlier tiers' answers. A
// crash-recovery read that failed and fell through to the routed tier would
// hand the session a fresh bead while the bead it already holds was invisible
// to it; a routed read that failed and fell through to "[]" drains a seat whose
// demand still exists. A partial answer that hides a broken store is the same
// failure as a false empty, so the query fails loud and the caller decides. A
// tier that legitimately has nothing to read (no identity, no target) still
// skips without a read, and a read that succeeds with "[]" still falls through.
//
// Both readers take the clause. `gc ready` (the federated reader) already exits
// non-zero naming the dead leg; its stderr is not redirected, so the rig name
// reaches the caller next to this line. The single-store `bd` reads no longer
// discard stderr either: the diagnostic bd writes on a store it cannot open is
// the one thing that names the cause. A successful read's stderr is not part of
// the answer — `gc hook` keeps it only to explain a failure.
//
// Exit 127 is the shell's "command not found" and is reported as such, because
// a tool missing from PATH is what this most often is and "failed (exit 127)"
// does not say so.
//
// `gc hook` turns a non-zero work query into an error that is never a no-work
// verdict (doHook / claimHookWork), and the reconciler's count-form propagates
// the same way (poolDemandCountShell's || exit chain).
func workQueryReadFailure(reader string) string {
	bin := reader
	if i := strings.IndexByte(reader, ' '); i >= 0 {
		bin = reader[:i]
	}
	return workQueryFailureClause(bin, reader+" failed")
}

// workQueryParseFailure returns the clause a generated query appends to the jq
// check over a read whose output only jq ever sees (the ephemeral `bd query`
// snapshot), and to the client-side metadata re-check of a single-store read
// (pushedReadFilter.clientFilterScript). Unparseable output there used to make
// every jq filter over it come back empty, so the tier silently read as empty.
// Reads whose output is served as-is (the federated `gc ready` tiers, and the
// single-store reads that push no metadata or unassigned predicate) need no
// check: the hook already treats a non-JSON answer as work, never as an empty
// queue.
func workQueryParseFailure(reader string) string {
	return workQueryFailureClause("jq", reader+" output is not valid JSON")
}

func workQueryFailureClause(bin, failure string) string {
	return ` || { gc_rc=$?; ` +
		`if [ "$gc_rc" = 127 ]; then printf "gc work query: %s not found in PATH\n" ` + shellquote.Quote(bin) + ` >&2; ` +
		`else printf "gc work query: %s (exit %s)\n" ` + shellquote.Quote(failure) + ` "$gc_rc" >&2; fi; ` +
		`exit "$gc_rc"; }`
}

// bdReadyPoolDemandShell returns the canonical bd ready predicate for
// unassigned, non-epic pool demand routed to target. gc.routed_to is the
// canonical persisted routing key: the graph.v2 stamper and the legacy stamper
// both stamp it on every routable bead, including the workflow root (ga-eld2x
// retired the short-lived gc.run_target wire field). This predicate is the main
// source of truth for "is there work on this routed queue?" that both the
// worker (via EffectiveWorkQuery Tier 3) and the reconciler (via
// EffectivePoolDemandQuery, count-form) ask; diverging the two re-introduces
// the protocol-mismatch class (see the "scale_check ↔ work_query
// correspondence" note in engdocs/architecture/dispatch.md).
//
// target is passed as a positional argument to the outer sh -c command, not
// interpolated into the nested shell body. That keeps routes containing shell
// metacharacters as data instead of executable syntax.
func bdReadyIncludeEphemeralArg(includeEphemeralReady bool) string {
	if includeEphemeralReady {
		return " --include-ephemeral"
	}
	return ""
}

// labelMatchCondsJQ renders the jq boolean expression that tests whether the
// label currently in scope (`.`) is one of labels, e.g.
// `. == "hold:mayor" or . == "human"`.
func labelMatchCondsJQ(labels []string) string {
	conds := make([]string, len(labels))
	for i, label := range labels {
		conds[i] = `. == "` + label + `"`
	}
	return strings.Join(conds, " or ")
}

// holdLabelMatchCondsJQ is labelMatchCondsJQ over the
// beadmeta.DispatchHoldLabels values, e.g.
// `. == "hold:mayor" or . == "hold:external"`. Shared by every jq-based hold
// filter so the label set is spelled exactly once.
func holdLabelMatchCondsJQ() string {
	return labelMatchCondsJQ(beadmeta.DispatchHoldLabels)
}

// excludeLabelsJQClause returns a jq select(...) clause dropping beads that
// carry any of labels, for jq-based filters that have no bd-side
// --exclude-label flag to lean on. Mirrors the bracketed-count style of the
// dependency-blocking select above it so both clauses read the same way
// (ga-x9kptu / ga-5736js).
func excludeLabelsJQClause(labels []string) string {
	return ` | select(([ (.labels // [])[] | select(` + labelMatchCondsJQ(labels) + `) ] | length) == 0)`
}

// excludeHoldLabelsJQClause is excludeLabelsJQClause over the
// beadmeta.DispatchHoldLabels values alone, for the assignee-scoped probes (the
// in_progress ones and the bd-1.0.4 assigned-ready wisp probe): they must drop
// a held bead and nothing else, so they never take the pool-demand serve rules'
// wider label set.
func excludeHoldLabelsJQClause() string {
	return excludeLabelsJQClause(beadmeta.DispatchHoldLabels)
}

// mailMessageBeadType is the issue_type every mail bead carries
// (internal/mail/beadmail). Mail is read, never claimed as work (#4419).
const mailMessageBeadType = "message"

// excludeMailMessagesJQClause returns a jq select(...) clause dropping mail
// beads, for the jq filters over reads that can return them: the ephemeral
// `bd query` snapshots, which bd's own ready-path message exclusion never
// reaches, and the federated in_progress window (servableInProgressRowsScript).
// The type is trimmed and case-folded the way the
// hook's hookClaimCandidateIsMessage compares it, so no tier serves a row the
// hook is certain to refuse; tostring keeps a non-string type from erroring
// the filter, which its discarded stderr would read as an empty tier.
func excludeMailMessagesJQClause() string {
	return ` | select(((.issue_type // .type // "") | tostring | gsub("^\\s+|\\s+$"; "") | ascii_downcase) != "` + mailMessageBeadType + `")`
}

// heldLabelCountJQ counts how many beadmeta.DispatchHoldLabels values the FIRST
// row of a work-query result carries. The in_progress serve gate reads it off
// the candidate row it already holds, so the hold check costs no extra bd call.
// `.[0].labels // []` absorbs both an absent row and bd's null-valued labels
// field; a non-JSON payload makes jq fail and the gate falls back to 0, which is
// the fail-open behavior TestInProgressTierServesUnparseableHeldCandidateFailOpen
// pins.
func heldLabelCountJQ() string {
	return `[ (.[0].labels // [])[] | select(` + holdLabelMatchCondsJQ() + `) ] | length`
}

// openBlockerCountJQ counts the blockers in a blocked_by array that are not
// closed. Status interpretation is otherwise left to the shared Go filter, so
// any non-closed status counts.
const openBlockerCountJQ = `[.[] | select(((.status // "") | ascii_downcase) != "closed")] | length`

// jqMeta renders the jq expression that reads a bead-metadata key with an
// empty-string default, e.g. (.metadata["gc.routed_to"] // ""). Shell/jq
// builders use it so embedded key spellings stay anchored to the beadmeta
// vocabulary constants.
func jqMeta(key string) string {
	return `(.metadata["` + key + `"] // "")`
}

// excludedClaimantJQPredicate renders the jq boolean that is true when the row
// in scope names this claimant in gc.exclude_claimants. It mirrors
// beadmeta.ExcludesClaimant: comma-separated members, each trimmed, empties
// dropped, exact match. The claimant is read from the query environment
// (GC_SESSION_ID, GC_SESSION_NAME, GC_ALIAS, GC_AGENT), so the predicate needs
// no per-tier variable and is inert on the reconciler's identity-free runs: an
// excluded bead is still demand for its pool, because another seat can claim it.
func excludedClaimantJQPredicate() string {
	return `((` + jqMeta(beadmeta.ExcludeClaimantsMetadataKey) + ` | tostring | split(",") | map(gsub("^\\s+|\\s+$"; "")) | map(select(. != ""))) as $gc_ex | ` +
		`[$ENV.GC_SESSION_ID, $ENV.GC_SESSION_NAME, $ENV.GC_ALIAS, $ENV.GC_AGENT] | any(.[]; (. // "") as $gc_id | $gc_id != "" and any($gc_ex[]; . == $gc_id)))`
}

// excludeClaimantsJQClause returns a jq select(...) clause dropping rows that
// exclude this claimant, for the tiers whose rows already pass through a jq
// selection of their own.
func excludeClaimantsJQClause() string {
	return ` | select((` + excludedClaimantJQPredicate() + `) | not)`
}

// excludeClaimantsFilterScript drops, in place, the rows of the JSON array in
// shellVar that exclude this claimant. It runs right after a tier's read and
// BEFORE the tier picks the row it serves, so an excluded head falls through to
// the work behind it instead of being served, refused by `gc hook --claim`,
// and served again on the next tick.
//
// The variable is rewritten only when a row was dropped, so an unaffected
// payload stays byte-identical, and a payload jq cannot parse is left alone:
// fail-open, like the tiers' other jq gates, so the hook's decode still
// decides what to do with it. An empty read, the common case on most tiers,
// costs no jq process.
func excludeClaimantsFilterScript(shellVar string) string {
	pred := excludedClaimantJQPredicate()
	filter := `if type == "array" and any(.[]; ` + pred + `) then [.[] | select((` + pred + `) | not)] else empty end`
	v := `"$` + shellVar + `"`
	return `if [ -n ` + v + ` ] && [ ` + v + ` != "[]" ]; then ` +
		`gc_unexcluded=$(printf "%s" ` + v + ` | jq -c ` + shellquote.Quote(filter) + ` 2>/dev/null); ` +
		`[ -n "$gc_unexcluded" ] && ` + shellVar + `="$gc_unexcluded"; ` +
		`fi; `
}

// PoolDemandServeRules names, in Go, exactly what the generated Tier-3
// pool-demand query will and will not serve a worker for a template.
//
// It exists because the CONTROLLER has to answer the same question — "would a
// T-worker be served this row?" — before it counts the row as capacity demand,
// and it cannot run the query to find out. Two hand-maintained copies of that
// answer is how the pool came to spawn seats for rows their own hooks are
// forbidden to claim: a routed epic, or a bead parked on a dispatch hold, was
// permanent demand and every worker it spawned saw an empty query.
//
// The shell builder below renders its flags FROM this value, so the descriptor
// is not a description of the query — it is the query's source. A flag added
// there without a field here cannot exist.
type PoolDemandServeRules struct {
	// RequireUnassigned mirrors --unassigned: a row carrying any assignee is
	// not routed pool demand.
	RequireUnassigned bool
	// ExcludeTypes mirrors --exclude-type: issue types the tier never serves.
	ExcludeTypes []string
	// ExcludeLabels mirrors the repeated --exclude-label flags: the dispatch
	// holds, and bd's native human label, that a worker is deliberately
	// forbidden to claim through.
	ExcludeLabels []string
}

// PoolDemandServeRulesForQuery returns the serving rules of the generated
// routed pool-demand tier. Callers that classify a row (rather than build a
// query) consume this; see the controller demand loop in cmd/gc.
func PoolDemandServeRulesForQuery() PoolDemandServeRules {
	return PoolDemandServeRules{
		RequireUnassigned: true,
		ExcludeTypes:      []string{"epic"},
		ExcludeLabels:     append(append([]string(nil), beadmeta.DispatchHoldLabels...), beadmeta.HumanLabel),
	}
}

// ShellArgs renders the rules as the bd flag string a routed pool-demand tier
// carries. It is the single rendering path — every generated demand query, in
// this package and in the control dispatcher's own probe, is built from it, so
// the descriptor and the queries cannot drift.
func (r PoolDemandServeRules) ShellArgs() string {
	return r.pushedFilter().unassignedArg() + r.excludeArgs()
}

// pushedFilter is the part of the rules a filter-ignoring bead store can drop:
// --unassigned. The exclusions stay on the server (excludeArgs): stores honor
// them, and bd expands type aliases a client-side copy would have to mirror.
func (r PoolDemandServeRules) pushedFilter(metadata ...metadataEq) pushedReadFilter {
	f := pushedReadFilter{metadata: metadata}
	if r.RequireUnassigned {
		f.unassignedFlag = readyUnassignedFlag
	}
	return f
}

// excludeArgs renders the --exclude-type and --exclude-label flags.
func (r PoolDemandServeRules) excludeArgs() string {
	var args string
	for _, typ := range r.ExcludeTypes {
		args += " --exclude-type=" + typ
	}
	return args + excludeLabelArgs(r.ExcludeLabels)
}

// Unassigned-row flags, as each bd reader spells them.
const (
	readyUnassignedFlag = "--unassigned"
	listUnassignedFlag  = "--no-assignee"
)

// metadataEq is one `--metadata-field key=value` predicate a generated read
// pushes to the store. value is shell text that is expanded inside double
// quotes: a literal, or a variable reference such as $target.
type metadataEq struct {
	key, value string
}

// pushedReadFilter is the row predicate a generated `bd ready` / `bd list` read
// pushes to the bead store: metadata equalities, and optionally "no assignee".
//
// The read renders its flags from this value, and the client-side re-check
// (clientFilterScript, jqSelect) renders its jq predicates from the same value,
// so what is asked of the server and what is enforced on its answer cannot
// diverge.
//
// The re-check exists because a store may ignore the predicate and answer with
// unfiltered rows. Beads Cloud cells (the bd connect / http backend) did exactly
// that for metadata_field and has_metadata_key on ready, list and count: a
// routed tier then read every routed row in the store, served rows routed to
// other agents as if they were this agent's work, and the count form counted
// them as this pool's demand. On a store that honors the predicate the
// re-check keeps every row, so it is idempotent.
//
// The federated reader (`gc ready`) needs none of this: it re-applies every
// predicate in Go as the authority (internal/readywork), and its programs are
// left byte-identical.
type pushedReadFilter struct {
	metadata []metadataEq
	// unassignedFlag is the reader's spelling of "rows with no assignee"
	// (readyUnassignedFlag, listUnassignedFlag), or "" when the read does not
	// ask for it.
	unassignedFlag string
}

// metadataArgs renders the repeated --metadata-field flags.
func (f pushedReadFilter) metadataArgs() string {
	var args string
	for _, m := range f.metadata {
		args += ` --metadata-field "` + m.key + `=` + m.value + `"`
	}
	return args
}

// unassignedArg renders the reader's unassigned flag, or "".
func (f pushedReadFilter) unassignedArg() string {
	if f.unassignedFlag == "" {
		return ""
	}
	return " " + f.unassignedFlag
}

func (f pushedReadFilter) empty() bool {
	return len(f.metadata) == 0 && f.unassignedFlag == ""
}

// jqArgVar names the jq variable that carries metadata value i.
func jqArgVar(i int) string {
	return "gc_mf" + strconv.Itoa(i)
}

// jqArgs renders the `--arg` options binding every metadata value, so a value
// read from a shell variable reaches jq as data, never as filter text.
func (f pushedReadFilter) jqArgs() string {
	var args string
	for i, m := range f.metadata {
		args += ` --arg ` + jqArgVar(i) + ` "` + m.value + `"`
	}
	return args
}

// jqMetadataCond renders the jq boolean that is true when the row in scope
// carries every metadata pair the read pushed. It matches exactly what the
// server and gc's Go decoders accept: bd compares
// JSON_UNQUOTE(JSON_EXTRACT(metadata, '$."k"')) = v, and `bd --set-metadata`
// stores number-, boolean- and null-looking values as typed JSON, so a
// stored 42, true or null matches "42", "true" or "null" (the text
// BdStore's StringMap and NativeDoltStore's metadataValueText give them).
// A string compares as itself, any other value as its JSON text (tojson).
// An absent key never matches (SQL NULL = 'v' is not true), and neither does
// a row or a metadata value that is not an object, so one malformed row is
// dropped rather than failing the whole query.
func (f pushedReadFilter) jqMetadataCond() string {
	conds := []string{`type == "object"`, `(.metadata | type) == "object"`}
	for i, m := range f.metadata {
		conds = append(conds, `(.metadata | has("`+m.key+`"))`,
			`((.metadata["`+m.key+`"] | if type == "string" then . else tojson end) == $`+jqArgVar(i)+`)`)
	}
	return `(` + strings.Join(conds, ` and `) + `)`
}

// jqUnassignedCond renders the jq boolean that is true when the row in scope
// has an empty or null assignee, as the reader's unassigned flag asks.
func jqUnassignedCond() string {
	return `(type == "object" and ((.assignee // "") == ""))`
}

// jqSelect renders the jq select(...) clause admitting exactly the rows the
// read asked for (jqMetadataCond, and jqUnassignedCond when the read asked
// for unassigned rows).
func (f pushedReadFilter) jqSelect() string {
	conds := make([]string, 0, 2)
	if len(f.metadata) > 0 {
		conds = append(conds, f.jqMetadataCond())
	}
	if f.unassignedFlag != "" {
		conds = append(conds, jqUnassignedCond())
	}
	return `select(` + strings.Join(conds, ` and `) + `)`
}

// jqDroppedByJQ renders the jq expression naming, comma-separated, the pushed
// flags that some row of $gc_rows fails: the predicates the store ignored.
func (f pushedReadFilter) jqDroppedByJQ() string {
	var parts []string
	if len(f.metadata) > 0 {
		parts = append(parts, `(if any($gc_rows[]; `+f.jqMetadataCond()+` | not) then "--metadata-field" else empty end)`)
	}
	if f.unassignedFlag != "" {
		parts = append(parts, `(if any($gc_rows[]; `+jqUnassignedCond()+` | not) then "`+f.unassignedFlag+`" else empty end)`)
	}
	return `[` + strings.Join(parts, `, `) + `] | join(",")`
}

// WorkQueryFilterWarningPrefix starts the stderr line a generated work query
// writes when its client-side re-check (clientFilterScript) dropped rows the
// bead store returned outside the requested filter. `gc hook` forwards such
// lines to its own stderr even when the query succeeds.
const WorkQueryFilterWarningPrefix = "gc work query: warning:"

// clientFilterScript re-applies f, in place, to the JSON array a `bd` read left
// in shellVar, BEFORE anything else reads it. It runs on every non-empty
// answer, so a store that ignored the read's predicates cannot hand its
// unfiltered rows to the tier; when it drops rows it writes one
// WorkQueryFilterWarningPrefix line to stderr naming the ignored flags and the
// count.
//
// Output jq cannot parse — or anything other than one JSON array — fails the
// query with workQueryParseFailure, like a failed read, rather than being
// served or read as empty. "null" reads as "[]". A read that printed nothing,
// or "[]", costs no jq process.
//
// On a store that honors the predicates nothing is dropped: jq prints "0" and
// shellVar is left exactly as the reader printed it, so a large answer is
// parsed once and never re-serialized. When rows are dropped jq prints
// "<dropped> <flags> <compact array>" on one line and the shell splits it with
// parameter expansion, so the count costs no second process.
func (f pushedReadFilter) clientFilterScript(shellVar, reader string) string {
	if f.empty() {
		return ""
	}
	prog := `if length != 1 then error("expected one JSON value") else .[0] end` +
		` | if . == null then [] elif type == "array" then . else error("expected a JSON array") end` +
		` | . as $gc_rows | [.[] | ` + f.jqSelect() + `] as $gc_kept` +
		` | (($gc_rows | length) - ($gc_kept | length)) as $gc_n` +
		` | if $gc_n == 0 then "0" else "\($gc_n) \(` + f.jqDroppedByJQ() + `) \($gc_kept | tojson)" end`
	v := `"$` + shellVar + `"`
	return `if [ ` + v + ` = "null" ]; then ` + shellVar + `="[]"; ` +
		`elif [ -n ` + v + ` ] && [ ` + v + ` != "[]" ]; then ` +
		`gc_mf_out=$(printf "%s" ` + v + ` | jq -rs` + f.jqArgs() + ` ` + shellquote.Quote(prog) + `)` + workQueryParseFailure(reader) + `; ` +
		`gc_mf_dropped="${gc_mf_out%% *}"; ` +
		`if [ "$gc_mf_dropped" != "0" ]; then ` +
		`gc_mf_out="${gc_mf_out#* }"; gc_mf_flags="${gc_mf_out%% *}"; ` + shellVar + `="${gc_mf_out#* }"; ` +
		`printf "` + WorkQueryFilterWarningPrefix + ` the bead store ignored %s; %s rows filtered client-side\n" "$gc_mf_flags" "$gc_mf_dropped" >&2; ` +
		`fi; ` +
		`fi; `
}

// readClientFilterScript is clientFilterScript for a generated ready read: the
// re-check on the single-store `bd` reader, and nothing on the federated one,
// which re-applies its predicates in Go (internal/readywork).
func readClientFilterScript(f pushedReadFilter, shellVar string, topo QueryTopology) string {
	if topo.FederatedReady {
		return ""
	}
	return f.clientFilterScript(shellVar, readyReaderCommand(false))
}

// excludeLabelArgs renders labels as the repeated --exclude-label flags both
// readers take.
func excludeLabelArgs(labels []string) string {
	var args string
	for _, label := range labels {
		args += ` --exclude-label "` + label + `"`
	}
	return args
}

// poolDemandReadFilter is the predicate the routed pool-demand read pushes.
func poolDemandReadFilter() pushedReadFilter {
	return PoolDemandServeRulesForQuery().pushedFilter(metadataEq{beadmeta.RoutedToMetadataKey, "$target"})
}

func bdReadyPoolDemandShell(limitFlag string, topo QueryTopology) string {
	f := poolDemandReadFilter()
	return readyReaderCommand(topo.FederatedReady) + bdReadyIncludeEphemeralArg(topo.includeEphemeralReady()) + f.metadataArgs() + f.unassignedArg() + PoolDemandServeRulesForQuery().excludeArgs() + ` --json ` + limitFlag
}

// bdReadyPoolDemandMigrationShell is a temporary raw compatibility probe for
// graph.v2 workflow roots created before gc.routed_to root stamping shipped.
// It is scoped to workflow roots so gc.run_target remains an authoring hint
// everywhere else. Callers must pass its output through
// poolDemandMigrationFilterJQ so a stale divergent gc.run_target cannot remain
// visible once a root carries gc.routed_to, nor resurrect a root already
// expanded into real child steps (gc.workflow_expanded, #5900). This
// retirement-window fallback
// requires jq in the default worker/reconciler environment; remove it with the
// Go-side legacy candidates after the backfill completion tracked by ga-dhf44.
func bdReadyPoolDemandMigrationShell(limitFlag string, topo QueryTopology) string {
	f := poolDemandMigrationReadFilter()
	return readyReaderCommand(topo.FederatedReady) + bdReadyIncludeEphemeralArg(topo.includeEphemeralReady()) + f.metadataArgs() + f.unassignedArg() + PoolDemandServeRulesForQuery().excludeArgs() + ` --json --sort oldest ` + limitFlag
}

// poolDemandMigrationReadFilter is the predicate the workflow-root migration
// read pushes.
func poolDemandMigrationReadFilter() pushedReadFilter {
	return PoolDemandServeRulesForQuery().pushedFilter(
		metadataEq{beadmeta.RunTargetMetadataKey, "$target"},
		metadataEq{beadmeta.KindMetadataKey, beadmeta.KindWorkflow},
	)
}

func poolDemandMigrationFilterJQ(limit int) string {
	filter := `[.[] | select((` + jqMeta(beadmeta.RoutedToMetadataKey) + ` == "") and (` + jqMeta(beadmeta.WorkflowExpandedMetadataKey) + ` != "true"))]`
	if limit > 0 {
		filter += ` | .[:` + strconv.Itoa(limit) + `]`
	}
	return shellquote.Join([]string{"jq", filter})
}

func bdQueryEphemeralStatusShell(status string) string {
	return `bd query --json ` + shellquote.Quote("ephemeral=true AND status="+status) + ` --limit=0`
}

// ephemeralStatusSnapshotShell emits a memoized read of one ephemeral status
// tier into shellVar, for the probes that filter it per identity.
//
// The scan itself is `bd query --limit=0` — unlimited, so a full-store
// traversal — and it does not reference the identity the caller filters by:
// the jq filters below select on `$id` AFTER the whole array is fetched. Both
// probes are emitted INSIDE the `for id in ...` identity loops, so the same
// identity-independent traversal ran once per identity, three times in the
// standard tiers and up to six in the legacy control-dispatcher tiers, for a
// result that cannot differ between them. On a store grown past a few seconds
// per scan that is most of `gc hook`'s work-query budget (#5712).
//
// Reading it once and filtering the snapshot per identity is what the jq
// filters were already written against. The read stays LAZY rather than being
// hoisted to a prelude, which keeps two existing properties exactly: a tier
// that serves a candidate and exits before reaching the probe still never
// scans, and a query run with no identity set at all — the reconciler's
// demand-detection form — still never enters the loop body, so it still never
// scans.
//
// The trade is that identities 2 and 3 read the snapshot taken for identity 1
// instead of a fresh one. That is the same trade ephemeralAssignedReadyProbeScript
// already makes internally between its fast and slow filters, and a work query
// is a point-in-time probe the caller re-runs regardless.
//
// The read fails the query when `bd query` fails or prints something jq cannot
// parse (workQueryReadFailure, workQueryParseFailure). Every consumer of the
// snapshot filters it through jq with its errors discarded, so an unchecked
// failure here read as an empty ephemeral tier, never as an error.
func ephemeralStatusSnapshotShell(shellVar, status string) string {
	return `[ -n "${` + shellVar + `_set:-}" ] || { ` + shellVar + `=$(` +
		bdQueryEphemeralStatusShell(status) + `)` + workQueryReadFailure("bd query") + `; ` +
		`printf "%s" "$` + shellVar + `" | jq empty >/dev/null 2>&1` + workQueryParseFailure("bd query") + `; ` +
		shellVar + `_set=1; }; `
}

// ephemeralReadyBaseSelectorJQ composes the selector clauses shared by every
// ephemeral ready-tier filter: the caller's own assignee/routing selector,
// plus the epic exclusion, the mail exclusion and, when excludeServeLabels is
// set, the exclusion of every label the routed pool-demand tier refuses
// (PoolDemandServeRules.ExcludeLabels). Only the route-scoped tier sets it.
// Mail is excluded before any tier truncates: a mail bead is ephemeral and
// assigned to its recipient, so an assigned tier that served it as its only
// row would exit before the routed tier ran, and the hook refuses it (#4419,
// #5815). bd's own ready path already omits messages; this jq path is the
// bd-1.0.4 stand-in for it.
// Dependency gating is layered on top by each caller, since `bd query --json`
// exposes only a `dependency_count` scalar — never a `dependencies` array —
// which is precise enough to prove "definitely no dependencies" but not to
// resolve whether a nonzero count is still open.
func ephemeralReadyBaseSelectorJQ(selector string, excludeServeLabels bool) string {
	body := selector + ` | select(((.issue_type // .type // "") != "epic"))` + excludeMailMessagesJQClause()
	if excludeServeLabels {
		body += excludeLabelsJQClause(PoolDemandServeRulesForQuery().ExcludeLabels)
	}
	return body
}

// legacyEphemeralReadyFilterJQ is the fast path: it withholds any candidate
// with a nonzero dependency_count outright, since bd query --json carries no
// detail on whether those dependencies are still open. dependency_count == 0
// is a belt-and-braces prefilter, not the sole gate — ephemeralAssignedReadyProbeScript
// pairs it with ephemeralReadyDependencyCandidateFilterJQ's real bd show
// enrichment for the dependency_count > 0 case, so a step whose dependencies
// have since all closed is still reachable instead of withheld forever.
func legacyEphemeralReadyFilterJQ(selector string, limit int, excludeServeLabels bool) string {
	body := ephemeralReadyBaseSelectorJQ(selector, excludeServeLabels) +
		` | select(((.dependency_count // 0) == 0))`
	filter := `[.[] | ` + body + `]` + ` | sort_by(.created_at // "", .id // "")`
	if limit > 0 {
		filter += ` | .[:` + strconv.Itoa(limit) + `]`
	}
	return filter
}

// ephemeralReadyDependencyCandidateFilterJQ is the slow-path complement to
// legacyEphemeralReadyFilterJQ: it surfaces the candidates the fast path
// withheld (dependency_count > 0) so the caller can enrich them with a real
// bd show --json call via inProgressBlockedByEnrichmentScript and decide
// readiness precisely, instead of leaving them permanently unservable.
func ephemeralReadyDependencyCandidateFilterJQ(selector string, limit int, excludeServeLabels bool) string {
	body := ephemeralReadyBaseSelectorJQ(selector, excludeServeLabels) +
		` | select(((.dependency_count // 0) > 0))`
	filter := `[.[] | ` + body + `]` + ` | sort_by(.created_at // "", .id // "")`
	if limit > 0 {
		filter += ` | .[:` + strconv.Itoa(limit) + `]`
	}
	return filter
}

// legacyEphemeralPoolDemandFilterJQ selects, from the open ephemeral tier,
// the unassigned rows routed to $target or carrying its unexpanded legacy
// workflow run target. A structural workflow latch is dropped whichever route
// names it (executableWorkflowTopologyJQ) before the worker tier takes its
// first row, so an older latch cannot displace a routed wisp step.
func legacyEphemeralPoolDemandFilterJQ(limit int) string {
	return legacyEphemeralReadyFilterJQ(
		`select((.assignee // "") == "")`+
			` | select((`+jqMeta(beadmeta.RoutedToMetadataKey)+` == $target) or ((`+jqMeta(beadmeta.RoutedToMetadataKey)+` == "") and (`+jqMeta(beadmeta.RunTargetMetadataKey)+` == $target) and (`+jqMeta(beadmeta.KindMetadataKey)+` == "`+beadmeta.KindWorkflow+`") and (`+jqMeta(beadmeta.WorkflowExpandedMetadataKey)+` != "true")))`+
			` | `+executableWorkflowTopologyJQ(),
		limit,
		true,
	)
}

// legacyEphemeralPoolDemandShell assigns legacy_ephemeral_json the count-form's
// legacy ephemeral pool-demand rows. The scan and its filter are separate
// statements, each exiting with its own status on failure: piped together, the
// pipeline's status was jq's, and jq over the empty output of a failed `bd
// query` succeeds with nothing — a broken scan counted as zero ephemeral demand.
func legacyEphemeralPoolDemandShell(limit int, topo QueryTopology) string {
	if topo.includeEphemeralReady() {
		return `legacy_ephemeral_json="[]"; `
	}
	filter := legacyEphemeralPoolDemandFilterJQ(limit)
	return `legacy_ephemeral_raw=$(` + bdQueryEphemeralStatusShell("open") + `) || exit $?; ` +
		`legacy_ephemeral_json=$(printf "%s" "$legacy_ephemeral_raw" | jq --arg target "$target" ` + shellquote.Quote(filter) + `) || exit $?; `
}

// legacyEphemeralPoolDemandFromSnapshotShell is the worker-side form of
// legacyEphemeralPoolDemandShell: it assigns shellVar the legacy ephemeral
// pool-demand candidates, filtered from the memoized open-ephemeral snapshot
// (ephemeralStatusSnapshotShell) rather than a scan of its own. The assigned
// ready tier before it takes that snapshot with the same read — `bd query`
// of the open ephemeral tier — so a combined work query scans the
// wisp tier for open rows once, not once per tier and target; a probe run
// with no snapshot taken scans once and keeps it for the next target. The
// same filter applies to the same rows, so the selection is unchanged.
//
// The snapshot can be stale by the time this tier reads it: it was taken
// before the assigned and routed tiers ran, so a wisp routed to the target
// since is not offered until the next probe, and one another worker claimed
// since is still offered. That is the trade ephemeralStatusSnapshotShell
// already makes between identities, and both are safe: a work query is a
// point-in-time probe the caller re-runs, and a stale candidate is settled by
// the claim that follows it, not by this read.
func legacyEphemeralPoolDemandFromSnapshotShell(shellVar string, limit int, topo QueryTopology) string {
	if topo.includeEphemeralReady() {
		return shellVar + `=$(printf "[]"); `
	}
	filter := legacyEphemeralPoolDemandFilterJQ(limit)
	return ephemeralStatusSnapshotShell("open_ephemeral", "open") +
		excludeWithheldFilterScript("open_ephemeral", topo) +
		shellVar + `=$({ printf "%s" "$open_ephemeral" | jq --arg target "$target" ` + shellquote.Quote(filter) + ` 2>/dev/null; } || printf "[]"); `
}

// poolDemandFirstRowFunctionScript emits the work_query Tier 3 function: it
// reads the first ready, unassigned, routed bead for the supplied target,
// prints it, and exits 0. The caller appends a terminal fallthrough
// (printf "[]") for the empty case.
func poolDemandFirstRowFunctionScript(topo QueryTopology) string {
	reader := readyReaderCommand(topo.FederatedReady)
	return `probe_pool_demand() { ` +
		`target="$1"; ` +
		`[ -z "$target" ] && return 1; ` +
		`r=$(` + routedReadyTierCommand(topo) + `)` + workQueryReadFailure(reader) + `; ` +
		// The window is the read's own answer, taken before the client-side
		// re-check: a full window that re-checked to nothing is the same
		// "allowed work may sit past it" case as one the claimant filter
		// emptied, so it re-reads unbounded too.
		`gc_routed_window="$r"; ` +
		readClientFilterScript(poolDemandReadFilter(), "r", topo) +
		excludeClaimantsFilterScript("r") +
		excludeWithheldFilterScript("r", topo) +
		routedUnboundedRereadScript(reader, topo) +
		preferExecutablePoolDemandScript() +
		`[ -n "$r" ] && [ "$r" != "[]" ] && printf "%s" "$r" && exit 0; ` +
		`legacy_candidates=$(` + bdReadyPoolDemandMigrationShell(claimWindowLimitArg(20, topo), topo) + `)` + workQueryReadFailure(reader) + `; ` +
		readClientFilterScript(poolDemandMigrationReadFilter(), "legacy_candidates", topo) +
		excludeClaimantsFilterScript("legacy_candidates") +
		excludeWithheldFilterScript("legacy_candidates", topo) +
		`r=$(printf "%s" "$legacy_candidates" | ` + poolDemandMigrationFilterJQ(1) + ` 2>/dev/null); ` +
		`[ -n "$r" ] && [ "$r" != "[]" ] && printf "%s" "$r" && exit 0; ` +
		legacyEphemeralPoolDemandFromSnapshotShell("legacy_ephemeral_candidates", 20, topo) +
		excludeClaimantsFilterScript("legacy_ephemeral_candidates") +
		`r=$(printf "%s" "$legacy_ephemeral_candidates" | jq '.[0:1]' 2>/dev/null); ` +
		`[ -n "$r" ] && [ "$r" != "[]" ] && printf "%s" "$r" && exit 0; ` +
		`return 1; ` +
		`}; `
}

// routedUnboundedRereadScript re-reads the routed queue unbounded when a full
// window filtered to nothing: allowed work may still sit past it, and only
// this case pays for the read. The withheld continuation has no such read: its
// window is already grown past the rows it drops, and it reads nothing
// unbounded.
func routedUnboundedRereadScript(reader string, topo QueryTopology) string {
	if topo.WithheldContinuation {
		return ""
	}
	return `if [ "$r" = "[]" ] && [ "$gc_routed_window" != "[]" ] && ` +
		`[ "$(printf "%s" "$gc_routed_window" | jq length 2>/dev/null)" = "` + strconv.Itoa(RoutedReadyClaimWindow) + `" ]; then ` +
		`r=$(` + bdReadyPoolDemandShell("--limit=0", topo) + `)` + workQueryReadFailure(reader) + `; ` +
		readClientFilterScript(poolDemandReadFilter(), "r", topo) +
		excludeClaimantsFilterScript("r") +
		`fi; `
}

// preferExecutablePoolDemandScript post-filters the routed ready result in two
// steps. First it drops every structural workflow latch
// (executableWorkflowTopologyJQ): graph routing stamps gc.routed_to on every
// graph.v2 root, so an expanded root can sit in this tier although no worker
// claims it, and a tier answering with only latches would exit before the
// later tiers and targets ran, draining the worker while the controller still
// counts the shadowed work. Then it keeps the remaining graph-v2 workflow
// roots, the never-expanded launch targets, available as fallbacks behind
// executable routed work. The claim hook consumes candidates in order; without
// that preference an older root can be returned forever while its ready child
// waits behind it. On a federated city a malformed reader payload is
// preserved for the hook's existing fail-open handling rather than being
// converted into false-empty demand; on a single-store city the read's
// client-side re-check (clientFilterScript) has already failed the query on
// one. The claim matcher still refuses any latch it carries.
func preferExecutablePoolDemandScript() string {
	predicate := graphWorkflowAnchorJQPredicate()
	preferJQ := `[.[] | ` + executableWorkflowTopologyJQ() + `]` +
		` | [.[] | select((` + predicate + `) | not)] + [.[] | select(` + predicate + `)]`
	return `gc_preferred_pool_demand=$(printf "%s" "$r" | jq -c ` + shellquote.Quote(preferJQ) + ` 2>/dev/null); ` +
		`[ -n "$gc_preferred_pool_demand" ] && r="$gc_preferred_pool_demand"; `
}

// RoutedReadyClaimWindow is how many routed ready rows a pool worker's claim
// tier reads (routedReadyTierCommand). A worker claims only from these rows,
// so the controller names pool demand bound to a managed worktree only for
// rows inside this window: a seat placed for a row behind it would be served
// none of its own work.
const RoutedReadyClaimWindow = 20

func routedReadyTierCommand(topo QueryTopology) string {
	// The shared predicate stays order-free so the count-form does no wasted
	// sorting; the worker first-row path rides the reader's canonical
	// (priority, created_at, id) default order — both readers default to it
	// (bd ready's default --sort priority; the federated reader's merged
	// beads.SortBeadsReadyOrder). An explicit --sort oldest here makes the
	// claim window priority-blind: a routed P0 behind more than --limit older
	// lower-priority rows is never served at all, so pool workers
	// deterministically starve the highest-priority routed work (measured on a
	// live 14-seat city, 2026-08-25: 13 P0 rows parked behind 34 older wave
	// rows — the bounded window contained zero P0s until the older rows
	// drained). FIFO fairness survives within a priority band via the
	// created_at term. The tier stays widened past a single row
	// (RoutedReadyClaimWindow, not limit=1) so a self-blocked head (is_blocked / status==blocked) has Ready
	// routed work behind it to fall through to instead of idle-exiting; the
	// hook layer (filterUnreadyHookCandidates) strips the blocked head from
	// the result.
	return bdReadyPoolDemandShell(claimWindowLimitArg(RoutedReadyClaimWindow, topo), topo)
}

// poolDemandCountShell emits the reconciler count-form for target: it counts
// ready, unassigned, routed demand and prints the array length. It shares the
// canonical and migration predicates with poolDemandFirstRowFunctionScript so
// the reconciler's spawn decision and the worker's claim decision read the
// same demand shape.
//
// This form must NOT redirect a reader's stderr or default to zero: a failed
// read has to surface as an error rather than masquerade as "no demand", which
// would silently stop the pool from spawning. The || exit chain ensures any
// non-zero read short-circuits the whole expression
// (TestEffectiveScaleCheckUsesReadyOnly,
// TestPoolDemandCountFailsWhenTheEphemeralScanFails) — the same discipline
// workQueryReadFailure gives the worker-side tiers.
func poolDemandCountShell(target string, topo QueryTopology) string {
	countFilter := `(add // []) | unique_by(.id) | map(` + executableWorkflowTopologyJQ() + `) | length`
	script := `target="$1"; ` +
		`ready_json=$(` + bdReadyPoolDemandShell("--limit 0", topo) + `) || exit $?; ` +
		readClientFilterScript(poolDemandReadFilter(), "ready_json", topo) +
		`legacy_candidates=$(` + bdReadyPoolDemandMigrationShell("--limit 0", topo) + `) || exit $?; ` +
		readClientFilterScript(poolDemandMigrationReadFilter(), "legacy_candidates", topo) +
		`legacy_json=$(printf "%s" "$legacy_candidates" | ` + poolDemandMigrationFilterJQ(0) + `) || exit $?; ` +
		legacyEphemeralPoolDemandShell(0, topo) +
		`printf "%s\n%s\n%s\n" "$ready_json" "$legacy_json" "$legacy_ephemeral_json" | ` + shellquote.Join([]string{"jq", "-s", countFilter})
	return shellquote.Join([]string{"sh", "-c", script, "--", target})
}

// Match the hook/controller gate even when scale_check runs the shell count
// form. The topology vocabulary is shared; a never-expanded workflow root is
// the compatibility exception because the root itself can be executable work.
func executableWorkflowTopologyJQ() string {
	kind := `(` + jqMeta(beadmeta.KindMetadataKey) + ` | gsub("^\\s+|\\s+$"; ""))`
	expanded := `(` + jqMeta(beadmeta.WorkflowExpandedMetadataKey) + ` | gsub("^\\s+|\\s+$"; ""))`
	clauses := make([]string, 0, len(beadmeta.WorkflowTopologyKinds))
	for _, topologyKind := range beadmeta.WorkflowTopologyKinds {
		clause := fmt.Sprintf(`%s != %q`, kind, topologyKind)
		if topologyKind == beadmeta.KindWorkflow {
			clause = `(` + clause + ` or ` + expanded + ` != "true")`
		}
		clauses = append(clauses, clause)
	}
	return `select(` + strings.Join(clauses, ` and `) + `)`
}

func (a *Agent) poolDemandTarget() string {
	target := a.QualifiedName()
	if a.PoolName != "" {
		target = a.PoolName
	}
	return target
}

// identityLoopHead opens the loop over the hook's identities — GC_SESSION_ID,
// GC_SESSION_NAME, GC_ALIAS, in that order — that every assigned tier runs,
// binding each to $id. An unset identity, and one equal to an identity the loop
// already visited, is skipped: for a configured named session the session name
// and the alias are the same string, and the tiers would ask bd the identical
// question twice for the identical answer. Only test builtins compare, so the
// skip costs no process, and the comparison is exact for any identity string.
//
// An identity that is only whitespace is skipped too: the claim pipeline trims
// identities, so it is no identity there, and `gc ready` reads a blank
// --assignee as no assignee filter at all, so its tier would answer with
// anyone's work (ga-ylpbsy.3.8). "Whitespace" is the shell's [:space:] class,
// which is narrower than the strings.TrimSpace both of those apply: under dash,
// or in the C locale, it is ASCII whitespace only, and even bash in a UTF-8
// locale keeps U+00A0. An identity made only of spaces the class misses still
// reaches `gc ready` as no filter (ga-m1cx9q).
func identityLoopHead() string {
	return `gc_id_seen1=""; gc_id_seen2=""; ` +
		`for id in "$GC_SESSION_ID" "$GC_SESSION_NAME" "$GC_ALIAS"; do ` +
		`[ -z "$id" ] && continue; ` +
		`case "$id" in *[![:space:]]*) ;; *) continue ;; esac; ` +
		`[ "$id" = "$gc_id_seen1" ] && continue; ` +
		`[ "$id" = "$gc_id_seen2" ] && continue; ` +
		`if [ -z "$gc_id_seen1" ]; then gc_id_seen1="$id"; else gc_id_seen2="$id"; fi; `
}

func standardAssignedWorkQueryScript(topo QueryTopology) string {
	return standardAssignedInProgressWorkQueryScriptDeferringGraphAnchor(topo) +
		standardAssignedReadyWorkQueryScript(topo)
}

// standardAssignedInProgressWorkQueryScriptDeferringGraphAnchor is the
// combined work query's crash-recovery tier. An assigned graph.v2 workflow
// root is the session's launch/continuation anchor, so remember it while the
// ready tiers look for executable work. If no ready work exists, buildWorkQuery
// emits the remembered root as the compatibility fallback.
//
// The assigned-in-progress-only query deliberately keeps the original
// standardAssignedInProgressWorkQueryScript behavior: callers asking for that
// tier alone still receive the anchor.
func standardAssignedInProgressWorkQueryScriptDeferringGraphAnchor(topo QueryTopology) string {
	return `gc_assigned_workflow_anchor_json=""; ` +
		identityLoopHead() +
		assignedInProgressTierCommand("id", topo) +
		`if [ -n "$r" ] && [ "$r" != "[]" ]; then ` +
		inProgressBlockedByEnrichmentScriptDeferringGraphAnchor(topo.FederatedReady, true) +
		`fi; ` +
		`if [ -n "$gc_assigned_workflow_anchor_json" ]; then ` +
		assignedInProgressCandidatesTierCommand("id", topo) +
		`if [ -n "$r" ] && [ "$r" != "[]" ]; then ` +
		serveOrdinaryInProgressCandidateScript(topo.FederatedReady, true) +
		`fi; ` +
		`fi; ` +
		ephemeralAssignedInProgressProbeScriptDeferringGraphAnchor("id", topo) +
		`done; `
}

// assignedInProgressTierCommand is the crash-recovery read for one identity.
//
// This tier WAS the one read the federation swap left on single-store `bd list`,
// and leaving it there is what made a session blind to its own claim. On a split
// city a graph step's claim lands in the relocated class binding
// (cmd/gc/claim_class_route.go), which no `bd` workspace leg can reach, so this
// tier came back empty on every leg for a bead the session itself owned — and
// the fresh-claim tier behind it then handed the same session ANOTHER bead. That
// is the 2-3-claims-per-session accumulation, and it is a property of the reader,
// not of the claimant.
//
// The two couplings that deferred the swap are both closed now:
//
//   - Enrichment. The row this tier returns is fed to
//     inProgressBlockedByEnrichmentScript, which resolved blockers with `bd show`
//     in the agent's work directory and so resolved nothing for a relocated id.
//     The federated reader now carries `blocked_by` computed in-process from the
//     leg that served the row (cmd/gc/cmd_ready.go readyBlockedByForRows), and
//     the shell enrichment is presence-keyed, so it steps aside for a row that
//     already carries the field and is byte-unchanged for one that does not.
//   - Claimability. "Its recovered bead would still be unclaimable" was true at
//     deferral time. Adoption of an in_progress row performs no status CAS, and
//     the claim-time metadata stamp already routes through the binding.
//     on_death/on_boot stay single-store; those remain ga-601v2's slice.
//
// The federated read is not one row. `gc ready` merges every store into one
// ready-ordered answer, so --limit=1 there is one row for the whole city, and
// the serve gate skips that row when it is blocked or held: a claim the session
// could resume, in another store or further down the same one, was then never
// read, and the fresh-claim tiers behind it handed the session another bead —
// the accumulation this tier exists to stop. A single-store `bd list` answers
// for one store, and `gc hook` runs it once per store, so there one store's
// blocked row never costs another store its read. The federated form reads the
// candidates window instead, with the dispatch holds excluded and the answer
// ended at its first unblocked row (`gc ready --until-unblocked`), and keeps
// its first servable row (servableInProgressRowsScript).
//
// The cut keeps the window from widening the read's failure. The reader fails a
// read whose rows' blockers it cannot resolve, so a window read whole failed on
// a row the tier never serves: a claim behind the session's resumable one,
// blocked by a bead no store holds, hid the resumable claim and failed the
// query. With the holds excluded the first unblocked row is the first servable
// one, so a row past it is never resolved, and one at or ahead of it still
// fails the query, as the one-row read did.
func assignedInProgressTierCommand(shellVar string, topo QueryTopology) string {
	if topo.FederatedReady {
		return assignedInProgressRead(shellVar, topo, excludeLabelArgs(beadmeta.DispatchHoldLabels)+" --until-unblocked", inProgressCandidatesLimit) +
			servableInProgressRowsScript(1)
	}
	return assignedInProgressRead(shellVar, topo, "", 1)
}

// assignedInProgressCandidatesTierCommand is the bounded second read used only
// after the stock one-row recovery tier has identified a graph workflow root.
// This preserves that tier's byte and fail-open contracts while preventing the
// root from hiding another in-progress step owned by the same session. The
// federated form keeps only the window's servable rows, so the first non-anchor
// row serveOrdinaryInProgressCandidateScript picks is one the gate can serve.
func assignedInProgressCandidatesTierCommand(shellVar string, topo QueryTopology) string {
	command := assignedInProgressRead(shellVar, topo, "", inProgressCandidatesLimit)
	if topo.FederatedReady {
		command += servableInProgressRowsScript(0)
	}
	return command
}

// inProgressCandidatesLimit bounds the crash-recovery tier's multi-row reads:
// the candidates read behind a graph anchor, and the federated tier's own read.
// A servable claim behind more than this many gated ones is not read, and the
// tier falls through as it does when its window has no servable row.
const inProgressCandidatesLimit = 20

// servableInProgressRowsScript narrows the federated in_progress read held in
// $r to the rows the crash-recovery serve gate would serve, in the reader's
// order, keeping the first limit of them (0 keeps them all).
//
// It reads each row the way the gate reads a federated row: the carried
// blocked_by, where an open blocker skips the row (the reader attaches the field
// to every row with a blocking edge, so a row without it has none), and the
// dispatch hold labels. On the tier's own read the reader has already excluded
// the holds and ended the answer at its first unblocked row, so the row kept is
// that one; on the candidates read behind a graph anchor every servable row is
// kept. It runs before the gate, not instead of it: the row it keeps still goes
// through inProgressBlockedByEnrichmentScript, which falls back to `bd show`
// for a row that carries no blocked_by.
//
// It also drops mail the way the hook refuses it. The read already drops type
// message (assignedInProgressRead), but its match is exact, so a padded or
// differently cased spelling reaches this script, which must not serve a row
// the hook refuses (#5815).
//
// It fails open like the gate. Output jq cannot parse leaves $r as the reader
// printed it, and the gate then serves it unchanged; a window with no servable
// row becomes "[]", so the tier falls through to the ready tiers, as it did when
// its one row was blocked.
func servableInProgressRowsScript(limit int) string {
	filter := `[.[] | select(((.blocked_by // []) | ` + openBlockerCountJQ + `) == 0)` + excludeHoldLabelsJQClause() + excludeMailMessagesJQClause() + `]`
	if limit > 0 {
		filter += ` | .[:` + strconv.Itoa(limit) + `]`
	}
	return `gc_servable_in_progress=$(printf "%s" "$r" | jq -c ` + shellquote.Quote(filter) + ` 2>/dev/null); ` +
		`[ -n "$gc_servable_in_progress" ] && r="$gc_servable_in_progress"; `
}

// assignedInProgressRead is the crash-recovery tier's in_progress read for one
// identity, with args after the assignee, bounded to limit rows. The failure
// clause names the reader alone, whatever args the read carries.
//
// The federated read drops mail itself (--exclude-type=message). It lists both
// storage tiers, so it holds the session's mail wisps, and a --status read
// applies no infra-type exclusion, unlike bd's ready path and `bd list`. The
// reader drops the type before its bound and its --until-unblocked cut, which a
// filter on its answer cannot do: a claimed mail wisp has no blocker and sorts
// ahead of a newer claim, so the cut would end the answer at the mail and the
// claim behind it would never be read (#5815).
func assignedInProgressRead(shellVar string, topo QueryTopology, args string, limit int) string {
	reader := bdListInProgressCommand
	if topo.FederatedReady {
		reader = gcReadyCommand + ` --status in_progress`
		args = ` --exclude-type=` + mailMessageBeadType + args
	}
	return `r=$(` + reader + ` --assignee="$` + shellVar + `"` + args + ` --json --limit=` + strconv.Itoa(limit) + `)` +
		workQueryReadFailure(reader) + `; ` +
		excludeClaimantsFilterScript("r")
}

// standardAssignedInProgressWorkQueryScript is the crash-recovery tier.
func standardAssignedInProgressWorkQueryScript(topo QueryTopology) string {
	return identityLoopHead() +
		assignedInProgressTierCommand("id", topo) +
		`if [ -n "$r" ] && [ "$r" != "[]" ]; then ` +
		inProgressBlockedByEnrichmentScript(topo.FederatedReady, true) +
		`fi; ` +
		ephemeralAssignedInProgressProbeScript("id", topo) +
		`done; `
}

// inProgressBlockedByEnrichmentScript hardens the in_progress "crash recovery"
// work-query tier against re-serving a bead that cannot progress.
//
// `bd list --status in_progress` does no readiness computation: unlike
// `bd ready` it emits neither blocked_by nor is_blocked. That makes the
// defensive hook-side filter (filterUnreadyHookCandidates ->
// isDepBlockedHookCandidate) a structural no-op for this tier, because an
// absent blocked_by is correctly read as "not blocked". A step that is
// in_progress + assigned but held by an open gate or an unclosed blocking
// dependency is therefore re-served on every hook tick, forever.
//
// `bd ready` cannot be substituted here: it excludes in_progress by design,
// so it would return nothing and defeat crash recovery entirely. Instead we
// read the candidate's own dependency rows and attach the blocked_by array
// the rest of the pipeline already knows how to interpret. When the candidate
// is blocked we skip it and fall through to the ready-gated tier, so a session
// holding one blocked step can still be served its other ready assigned work.
//
// Only ready-blocking dependency types are considered, matching
// beads.IsReadyBlockingDependencyType; parent-child and tracks edges never
// block readiness. Status interpretation is left to the shared Go filter:
// any non-closed blocker counts.
//
// When checkHold is true, the same serve gate also skips a candidate parked
// on a canonical dispatch hold (beadmeta.DispatchHoldLabels), read off the
// candidate row this tier already holds — no extra bd call (gas-kg6). A held
// bead has no blocking dependency, so the blocked_by gate alone let it
// through and the tier re-served it on every tick; because the tier
// short-circuits with `exit 0`, that also starved the ready tiers below it,
// and a worker that correctly parked its bead could never reach its own
// ready queue. The hold dimension is the same defect class as the dependency
// dimension above, so it shares the same fall-through.
//
// Scope (ga-5736js): the hold check is the WORK-SERVING decision only, and it
// reads the candidate row after the tier's read has cut it to one. The wisp
// probes (ephemeralAssignedInProgressProbeScript and
// ephemeralAssignedReadyProbeScript) drop held rows inside their own jq
// selection, ahead of their `.[:1]` cut, so they pass checkHold=false: the
// count here would always read zero for them.
//
// Enrichment is fail-open: a failed or unparseable `bd show`, or an
// unparseable `bd list` row, degrades to the stock behavior of serving the
// candidate unchanged, never to dropping it, so a malformed or log-prefixed bd
// stdout can never disable crash recovery. The hold count fails open the same
// way when checkHold is true. That is safe because it errs toward serving: the
// candidate reaches the hook either way. A `bd list` that FAILED is different —
// it has no candidate to serve — and fails the query (workQueryReadFailure).
//
// # The presence key, and why only the federated form has it
//
// On a federated topology the reader is `gc ready --status in_progress`, which
// already carries `blocked_by` resolved in-process from the leg that served the
// row. Re-deriving it here with `bd show` would resolve nothing for a relocated
// id and overwrite a correct answer with an empty one, so the federated form
// reads the field off the row first and only falls back to `bd show` when the
// row does not carry it.
//
// The single-store form is left byte-identical, deliberately. Its reader is
// `bd list`, whose rows never carry `blocked_by`, so the presence branch could
// never fire there — it would be pure added shell on the path every existing
// deployment runs, for zero behavior change. Same zero-risk scoping the ready
// tiers used for their own swap.
func inProgressBlockedByEnrichmentScript(federated bool, checkHold bool) string {
	return inProgressBlockedByEnrichmentScriptWithServeAction(
		federated,
		checkHold,
		`printf "%s" "$r" && exit 0; `,
	)
}

func inProgressBlockedByEnrichmentScriptDeferringGraphAnchor(federated bool, checkHold bool) string {
	graphAnchorJQ := `.[0] | select(` + graphWorkflowAnchorJQPredicate() + `) | .id // empty`
	serveAction := `graph_anchor_id=$(printf "%s" "$r" | jq -r ` +
		shellquote.Quote(graphAnchorJQ) + ` 2>/dev/null); ` +
		`if [ -n "$graph_anchor_id" ]; then ` +
		`[ -n "$gc_assigned_workflow_anchor_json" ] || gc_assigned_workflow_anchor_json="$r"; ` +
		`else printf "%s" "$r" && exit 0; fi; `
	return inProgressBlockedByEnrichmentScriptWithServeAction(federated, checkHold, serveAction)
}

func graphWorkflowAnchorJQPredicate() string {
	return `(` + jqMeta(beadmeta.KindMetadataKey) + ` == "` + beadmeta.KindWorkflow + `") and (` +
		jqMeta(beadmeta.FormulaContractMetadataKey) + ` == "graph.v2")`
}

// serveOrdinaryInProgressCandidateScript selects the first non-anchor row from
// the bounded second read, then applies the unchanged crash-recovery gates.
func serveOrdinaryInProgressCandidateScript(federated bool, checkHold bool) string {
	predicate := graphWorkflowAnchorJQPredicate()
	nonAnchorJQ := `[.[] | select((` + predicate + `) | not)] | .[:1]`
	return `gc_assigned_in_progress_candidates_json="$r"; ` +
		`r=$(printf "%s" "$gc_assigned_in_progress_candidates_json" | jq -c ` + shellquote.Quote(nonAnchorJQ) + ` 2>/dev/null); ` +
		`if [ -n "$r" ] && [ "$r" != "[]" ]; then ` +
		inProgressBlockedByEnrichmentScript(federated, checkHold) +
		`fi; `
}

func inProgressBlockedByEnrichmentScriptWithServeAction(federated bool, checkHold bool, serveAction string) string {
	// The tier stores its candidate row in $r and its enriched copy in
	// $r_enriched; both callers use those names.
	const shellVar = "r"
	const blockingDepsJQ = `[.[0].dependencies[]? | ` +
		`select(.dependency_type == "blocks" or .dependency_type == "waits-for" or ` +
		`.dependency_type == "conditional-blocks") | {id, status}]`

	const enrichJQ = `map(. + {blocked_by: $bb})`
	const carriedBlockedByJQ = `.[0].blocked_by // empty`

	v := `$` + shellVar
	// The enriched payload lands in a scratch var derived from shellVar so the
	// candidate itself is never clobbered: if jq fails (non-JSON or
	// log-prefixed `bd list` stdout) the original is served unchanged.
	enrichedVar := shellVar + `_enriched`
	e := `$` + enrichedVar
	carried := ``
	if federated {
		carried = `bb=$(printf "%s" "` + v + `" | jq -c ` + shellquote.Quote(carriedBlockedByJQ) + ` 2>/dev/null); ` +
			`[ "$bb" = "null" ] && bb=""; ` +
			`if [ -z "$bb" ]; then `
	}
	fallback := `[ -n "$bid" ] && bb=$(bd show "$bid" --json 2>/dev/null | ` +
		`jq -c ` + shellquote.Quote(blockingDepsJQ) + ` 2>/dev/null); `
	if federated {
		fallback += `fi; `
	}

	holdCheck := ""
	holdCond := ""
	if checkHold {
		holdCheck = `nheld=$(printf "%s" "` + v + `" | jq -r ` + shellquote.Quote(heldLabelCountJQ()) + ` 2>/dev/null); ` +
			`[ -z "$nheld" ] && nheld=0; `
		holdCond = ` && [ "$nheld" = "0" ]`
	}

	return `bid=$(printf "%s" "` + v + `" | jq -r ".[0].id // empty" 2>/dev/null); ` +
		carried +
		`bb="[]"; ` +
		fallback +
		`[ -z "$bb" ] && bb="[]"; ` +
		`nblocked=$(printf "%s" "$bb" | jq -r ` + shellquote.Quote(openBlockerCountJQ) + ` 2>/dev/null); ` +
		`[ -z "$nblocked" ] && nblocked=0; ` +
		holdCheck +
		`if [ "$nblocked" = "0" ]` + holdCond + `; then ` +
		enrichedVar + `=$(printf "%s" "` + v + `" | jq -c --argjson bb "$bb" ` +
		shellquote.Quote(enrichJQ) + ` 2>/dev/null); ` +
		`[ -n "` + e + `" ] && [ "` + e + `" != "[]" ] && ` + shellVar + `="` + e + `"; ` +
		serveAction +
		`fi; `
}

// assignedReadyTierCommand is the assigned-ready read for one identity: the
// pre-assigned tier, and the tier a graph step assigned to this worker arrives
// on. It is one of the four ready reads the federation swap covers.
//
// The read excludes beadmeta.DispatchHoldLabels (never the human label) before
// its --limit=1. Its callers serve the first row and exit the query, so a held
// row it returned would be stripped by the hook's held-candidate filter and
// starve every tier below (#8010); filtering ahead of the limit also keeps a
// held head from hiding an unheld assignment for the same identity. On bd-1.0.4
// the wisp probe behind it (ephemeralAssignedReadyProbeScript) filters the same
// way.
func assignedReadyTierCommand(shellVar string, topo QueryTopology) string {
	reader := readyReaderCommand(topo.FederatedReady)
	return `r=$(` + reader + bdReadyIncludeEphemeralArg(topo.includeEphemeralReady()) +
		` --assignee="$` + shellVar + `"` + excludeLabelArgs(beadmeta.DispatchHoldLabels) +
		` --json ` + claimWindowLimitArg(1, topo) + `)` +
		workQueryReadFailure(reader) + `; ` +
		excludeClaimantsFilterScript("r") +
		excludeWithheldFilterScript("r", topo)
}

func standardAssignedReadyWorkQueryScript(topo QueryTopology) string {
	return identityLoopHead() +
		assignedReadyTierCommand("id", topo) +
		`[ -n "$r" ] && [ "$r" != "[]" ] && printf "%s" "$r" && exit 0; ` +
		ephemeralAssignedReadyProbeScript("id", topo) +
		`done; `
}

func legacyControlAssignedWorkQueryScript(topo QueryTopology) string {
	return legacyControlAssignedInProgressWorkQueryScriptDeferringGraphAnchor(topo) +
		legacyControlAssignedReadyWorkQueryScript(topo)
}

func legacyControlAssignedInProgressWorkQueryScriptDeferringGraphAnchor(topo QueryTopology) string {
	return `gc_assigned_workflow_anchor_json=""; ` +
		identityLoopHead() +
		`legacy=""; case "$id" in *control-dispatcher) legacy="${id%control-dispatcher}workflow-control";; esac; ` +
		`for cand in "$id" "$legacy"; do ` +
		`[ -z "$cand" ] && continue; ` +
		assignedInProgressTierCommand("cand", topo) +
		`if [ -n "$r" ] && [ "$r" != "[]" ]; then ` +
		inProgressBlockedByEnrichmentScriptDeferringGraphAnchor(topo.FederatedReady, true) +
		`fi; ` +
		`if [ -n "$gc_assigned_workflow_anchor_json" ]; then ` +
		assignedInProgressCandidatesTierCommand("cand", topo) +
		`if [ -n "$r" ] && [ "$r" != "[]" ]; then ` +
		serveOrdinaryInProgressCandidateScript(topo.FederatedReady, true) +
		`fi; ` +
		`fi; ` +
		ephemeralAssignedInProgressProbeScriptDeferringGraphAnchor("cand", topo) +
		`done; ` +
		`done; `
}

func legacyControlAssignedInProgressWorkQueryScript(topo QueryTopology) string {
	return identityLoopHead() +
		`legacy=""; case "$id" in *control-dispatcher) legacy="${id%control-dispatcher}workflow-control";; esac; ` +
		`for cand in "$id" "$legacy"; do ` +
		`[ -z "$cand" ] && continue; ` +
		assignedInProgressTierCommand("cand", topo) +
		`if [ -n "$r" ] && [ "$r" != "[]" ]; then ` +
		inProgressBlockedByEnrichmentScript(topo.FederatedReady, true) +
		`fi; ` +
		ephemeralAssignedInProgressProbeScript("cand", topo) +
		`done; ` +
		`done; `
}

func legacyControlAssignedReadyWorkQueryScript(topo QueryTopology) string {
	return identityLoopHead() +
		`legacy=""; case "$id" in *control-dispatcher) legacy="${id%control-dispatcher}workflow-control";; esac; ` +
		`for cand in "$id" "$legacy"; do ` +
		`[ -z "$cand" ] && continue; ` +
		assignedReadyTierCommand("cand", topo) +
		`[ -n "$r" ] && [ "$r" != "[]" ] && printf "%s" "$r" && exit 0; ` +
		ephemeralAssignedReadyProbeScript("cand", topo) +
		`done; ` +
		`done; `
}

// ephemeralAssignedInProgressProbeScript is the ephemeral-store sibling of the
// `bd list --status in_progress` crash-recovery query, in the same tier-1 slot.
// It excludes candidates parked on a canonical dispatch hold
// (beadmeta.DispatchHoldLabels) inside its own jq selection, the equivalent
// fall-through to the bd-list tier's nheld serve gate (gas-kg6, #5114 review):
// without it a held ephemeral bead exited the script as the sole candidate, the
// Go-side filter then stripped it, and the hook reported no_work while ready
// work sat unqueried below — the same starvation, wearing a drain label.
// Filtering before the `.[:1]` truncation also lets a second, unheld
// in_progress candidate be served instead of being shadowed by a held first.
//
// Failure mode differs from the bd-list tier's fail-open serve, deliberately:
// this probe's jq consumes the `bd query` snapshot, never raw stdout, so it
// never serves an unparseable row. An unparseable or failed scan does not fall
// through as an empty tier either: the snapshot read itself fails the query
// (ephemeralStatusSnapshotShell). The open tier's wisp probe,
// ephemeralAssignedReadyProbeScript, drops held rows the same way (#8010).
//
// It must also apply the same inProgressBlockedByEnrichmentScript gate before
// serving a surviving candidate, or a blocked in_progress wisp step is
// re-served on every hook tick (ga-qjozkw).
func ephemeralAssignedInProgressProbeScript(shellVar string, topo QueryTopology) string {
	_ = topo
	filter := `[.[] | select((.assignee // "") == $id)` + excludeHoldLabelsJQClause() + excludeMailMessagesJQClause() + excludeClaimantsJQClause() + `] | .[:1]`
	// federated=false: this row comes from `bd query`, which never carries a
	// resolved blocked_by, so the carried-lookup branch would only ever fall
	// through to bd show — skip straight to it. checkHold=false: the filter
	// above already excludes held candidates before the `.[:1]` truncation, so
	// the post-truncation nheld check here would always read zero. Mail is
	// dropped there too: a claimed mail wisp is never work, so it must not hold
	// the crash-recovery slot (#5815).
	return ephemeralStatusSnapshotShell("in_progress_ephemeral", "in_progress") +
		`r=$(printf "%s" "$in_progress_ephemeral" | ` +
		`jq --arg id "$` + shellVar + `" ` + shellquote.Quote(filter) + ` 2>/dev/null); ` +
		`if [ -n "$r" ] && [ "$r" != "[]" ]; then ` +
		inProgressBlockedByEnrichmentScript(false, false) +
		`fi; `
}

func ephemeralAssignedInProgressProbeScriptDeferringGraphAnchor(shellVar string, topo QueryTopology) string {
	_ = topo
	baseFilter := `[.[] | select((.assignee // "") == $id)` + excludeHoldLabelsJQClause() + excludeMailMessagesJQClause() + excludeClaimantsJQClause() + `]`
	return ephemeralStatusSnapshotShell("gc_open_ephemeral_in_progress", "in_progress") +
		`r=$(printf "%s" "$gc_open_ephemeral_in_progress" | jq --arg id "$` + shellVar + `" ` + shellquote.Quote(baseFilter+` | .[:1]`) + ` 2>/dev/null); ` +
		`if [ -n "$r" ] && [ "$r" != "[]" ]; then ` +
		inProgressBlockedByEnrichmentScriptDeferringGraphAnchor(false, false) +
		`fi; ` +
		`if [ -n "$gc_assigned_workflow_anchor_json" ]; then ` +
		`r=$(printf "%s" "$gc_open_ephemeral_in_progress" | jq --arg id "$` + shellVar + `" ` + shellquote.Quote(baseFilter+` | .[:20]`) + ` 2>/dev/null); ` +
		`if [ -n "$r" ] && [ "$r" != "[]" ]; then ` +
		serveOrdinaryInProgressCandidateScript(false, false) +
		`fi; ` +
		`fi; `
}

// ephemeralAssignedReadyProbeScript is the bd-1.0.4 wisp tier. It stays on
// `bd query` because there is no federated form of it and it needs none: a
// relocated class store has no bead-policy layer, so an orchestration wisp lands
// there as a DURABLE row that the plain federated ready read already returns
// (see splitEnv.mintWispWith). The ephemeral tier only exists where the policy
// front door put the wisp somewhere a plain read cannot see it, which is the
// single-store city.
//
// It is the wisp half of the assigned-ready tier: like assignedReadyTierCommand
// ahead of it, it serves its first row and exits the query. So it drops
// beadmeta.DispatchHoldLabels (never the human label) inside its jq selection,
// before the `.[:1]` cut. A held wisp it served would be stripped by the hook's
// held-candidate filter and starve every tier below it (#8010), and filtering
// ahead of the cut keeps a held wisp from hiding an unheld one assigned to the
// same identity.
//
// It tries the fast dependency_count == 0 candidate first, then falls back to
// a dependency_count > 0 candidate enriched via a real bd show --json call,
// so a step whose dependencies have since all closed is still reachable —
// see ephemeralReadyDependencyCandidateFilterJQ.
func ephemeralAssignedReadyProbeScript(shellVar string, topo QueryTopology) string {
	if topo.includeEphemeralReady() {
		return ""
	}
	selector := `select((.assignee // "") == $id)` + excludeHoldLabelsJQClause() + excludeClaimantsJQClause()
	fastFilter := legacyEphemeralReadyFilterJQ(selector, 1, false)
	slowFilter := ephemeralReadyDependencyCandidateFilterJQ(selector, 1, false)
	return ephemeralStatusSnapshotShell("open_ephemeral", "open") +
		excludeWithheldFilterScript("open_ephemeral", topo) +
		`r=$(printf "%s" "$open_ephemeral" | jq --arg id "$` + shellVar + `" ` + shellquote.Quote(fastFilter) + ` 2>/dev/null); ` +
		`[ -n "$r" ] && [ "$r" != "[]" ] && printf "%s" "$r" && exit 0; ` +
		`r=$(printf "%s" "$open_ephemeral" | jq --arg id "$` + shellVar + `" ` + shellquote.Quote(slowFilter) + ` 2>/dev/null); ` +
		`if [ -n "$r" ] && [ "$r" != "[]" ]; then ` +
		// federated=false: this row comes from `bd query`, which never
		// carries a resolved blocked_by, so skip straight to the bd show
		// fallback. checkHold=false: the selector above already excludes
		// held candidates before the `.[:1]` truncation, so the
		// post-truncation nheld check here would always read zero.
		inProgressBlockedByEnrichmentScript(false, false) +
		`fi; `
}

// namedSelfTargetAdmit is the origin-gate condition that lets a non-ephemeral
// session continue to the routed (pool-demand) tier instead of short-circuiting.
// It is true only when the session carries a claim alias (GC_ALIAS) and the probe
// target ($1) is exactly that alias.
//
// The identities line up by construction: poolDemandTarget() (baked in as $1),
// RoutedToIdentity() (the claim-match primary route target the hook checks), and
// GC_ALIAS all resolve to the same raw QualifiedName() for a plain named session
// (cfg.NamedSessions[i].QualifiedName() flows into GC_ALIAS alongside
// GC_SESSION_ORIGIN=named). So admitting on this condition surfaces exactly the
// work the session itself can claim — routed_to=<self>, assignee="" — and nothing
// routed elsewhere. A named+pool hybrid probes its PoolName, which is != GC_ALIAS,
// so it stays gated and cannot over-claim its pool's routed work; an empty alias
// fails closed.
//
// Beyond the ephemeral|"" fall-through arm the condition deliberately ignores the
// origin value: admission is keyed on claim identity, not on origin. Any
// non-ephemeral session whose GC_ALIAS equals its probe target is admitted,
// including a manual session an operator deliberately aliased as the queue
// identity (`gc session new <agent> --alias <that identity>` forces
// origin=manual). That is the same identity coincidence proved above, so the
// admitted work stays exactly the work the claim path already accepts. It is NOT
// a general widening to manual sessions: an unaliased one carries GC_ALIAS="" and
// fails closed on the first test.
const namedSelfTargetAdmit = `[ -n "$GC_ALIAS" ] && [ "$1" = "$GC_ALIAS" ]`

// namedSingletonHolderAdmit lets a configured named session continue to the
// routed tier for work routed to its backing template ($1 equals its
// GC_TEMPLATE) when its name differs from the template's (#9252). It is added
// only for a canonical singleton template, whose named session the controller
// wakes for the template's routed demand without starting a pool standby; see
// originGateAdmit.
const namedSingletonHolderAdmit = `{ [ "$GC_SESSION_ORIGIN" = named ] && [ -n "$GC_TEMPLATE" ] && [ "$1" = "$GC_TEMPLATE" ]; }`

// originGateAdmit returns the condition both origin gates test for a's
// sessions. A canonical singleton template also admits its named holder by
// template; every other shape keeps namedSelfTargetAdmit alone, so a named
// session on a multi-session template still leaves the template's routed work
// to its pool. A named+pool hybrid probes its PoolName, never its GC_TEMPLATE,
// so it stays gated either way.
func (a *Agent) originGateAdmit() string {
	if a.UsesCanonicalSingletonPoolIdentity() {
		return namedSelfTargetAdmit + ` || ` + namedSingletonHolderAdmit
	}
	return namedSelfTargetAdmit
}

// poolDemandOriginGateScript emits the plain origin gate admitting
// namedSelfTargetAdmit alone.
func poolDemandOriginGateScript() string {
	return poolDemandOriginGateScriptAdmitting(namedSelfTargetAdmit)
}

// poolDemandOriginGateScriptAdmitting emits the plain origin gate with admit as
// its non-ephemeral admission condition. It is valid only at `sh -c` script top
// level, where $1 is the probe target baked in after `--`.
func poolDemandOriginGateScriptAdmitting(admit string) string {
	return `case "$GC_SESSION_ORIGIN" in ` +
		`ephemeral|"") ;; ` +
		`*) ` + admit + ` || exit 0 ;; ` +
		`esac; `
}

// poolDemandOriginGateScriptWithGraphAnchorFallback emits the origin gate used by
// the combined work query, which flushes a remembered assigned workflow anchor
// before short-circuiting. Like the plain gate it is valid only at `sh -c` script
// top level, where $1 is the probe target baked in after `--`. It admits
// namedSelfTargetAdmit alone.
func poolDemandOriginGateScriptWithGraphAnchorFallback() string {
	return poolDemandOriginGateScriptWithGraphAnchorFallbackAdmitting(namedSelfTargetAdmit)
}

// poolDemandOriginGateScriptWithGraphAnchorFallbackAdmitting is the graph-anchor
// origin gate with admit as its non-ephemeral admission condition.
func poolDemandOriginGateScriptWithGraphAnchorFallbackAdmitting(admit string) string {
	return `case "$GC_SESSION_ORIGIN" in ` +
		`ephemeral|"") ;; ` +
		`*) ` + admit + ` || { [ -z "$gc_assigned_workflow_anchor_json" ] || printf "%s" "$gc_assigned_workflow_anchor_json"; exit 0; } ;; ` +
		`esac; `
}

// graphAnchorReadFilter is the predicate the assigned graph-anchor ready read
// pushes: the anchor's own steps, routed to the target, unassigned.
func graphAnchorReadFilter() pushedReadFilter {
	return PoolDemandServeRulesForQuery().pushedFilter(
		metadataEq{beadmeta.RootBeadIDMetadataKey, "$graph_anchor_id"},
		metadataEq{beadmeta.RoutedToMetadataKey, "$target"},
	)
}

func assignedGraphWorkflowAnchorReadyFunctionScript(topo QueryTopology) string {
	reader := readyReaderCommand(topo.FederatedReady)
	filter := graphAnchorReadFilter()
	readyCommand := reader + bdReadyIncludeEphemeralArg(topo.includeEphemeralReady()) +
		filter.metadataArgs() + filter.unassignedArg() + PoolDemandServeRulesForQuery().excludeArgs() + ` --json --sort oldest ` + claimWindowLimitArg(20, topo)
	return `probe_assigned_graph_anchor_ready() { ` +
		`target="$1"; ` +
		`[ -z "$target" ] && return 1; ` +
		`[ -z "$gc_assigned_workflow_anchor_json" ] && return 1; ` +
		`graph_anchor_id=$(printf "%s" "$gc_assigned_workflow_anchor_json" | jq -r ".[0].id // empty" 2>/dev/null); ` +
		`[ -z "$graph_anchor_id" ] && return 1; ` +
		`r=$(` + readyCommand + `)` + workQueryReadFailure(reader) + `; ` +
		readClientFilterScript(filter, "r", topo) +
		excludeClaimantsFilterScript("r") +
		excludeWithheldFilterScript("r", topo) +
		`[ -n "$r" ] && [ "$r" != "[]" ] && printf "%s" "$r" && exit 0; ` +
		`return 1; ` +
		`}; `
}

func graphWorkflowAnchorFallbackBeforeFreshPoolScript() string {
	return `if [ -n "$gc_assigned_workflow_anchor_json" ]; then ` +
		`printf "%s" "$gc_assigned_workflow_anchor_json"; exit 0; fi; `
}

func routedPoolWorkQueryProbeScript(topo QueryTopology, admit string, targetCount int) string {
	script := poolDemandOriginGateScriptAdmitting(admit) + poolDemandFirstRowFunctionScript(topo)
	for i := 1; i <= targetCount; i++ {
		script += fmt.Sprintf(`probe_pool_demand "$%d"; `, i)
	}
	return script + `printf "[]"`
}

// routedPoolWorkQueryCommand is the routed-pool command admitting
// namedSelfTargetAdmit alone.
func routedPoolWorkQueryCommand(topo QueryTopology, targets ...string) string {
	return routedPoolWorkQueryCommandAdmitting(topo, namedSelfTargetAdmit, targets...)
}

func routedPoolWorkQueryCommandAdmitting(topo QueryTopology, admit string, targets ...string) string {
	args := []string{"sh", "-c", routedPoolWorkQueryProbeScript(topo, admit, len(targets)), "--"}
	args = append(args, targets...)
	return shellquote.Join(args)
}

// queryKind names one of the built-in agent query shapes.
type queryKind int

const (
	queryWork queryKind = iota
	queryAssignedInProgress
	queryAssignedReady
	queryRoutedPool
	queryPoolDemand
	queryOnDeath
	queryOnBoot
)

// querySpec describes how one query kind resolves: which user override
// field short-circuits the default, and how the default script is built.
type querySpec struct {
	// override returns the user-supplied command that replaces the
	// default entirely, or "" when the default applies.
	override func(*Agent) string
	// build returns the default command for a city topology. The onDeath/onBoot
	// builders ignore BOTH of the topology's fields today and MUST keep ignoring
	// them: the ephemeral flag by S04b invariant I6, and FederatedReady because
	// they are WRITE hooks (`bd list` + `bd update`), which the federated READER
	// has no form of — routing those is ga-601v2.
	build func(a *Agent, topo QueryTopology) string
}

// queryTable maps every query kind to its override field and default
// builder. It is populated once at init and only read afterward.
var queryTable = map[queryKind]querySpec{
	queryWork:               {override: func(a *Agent) string { return a.WorkQuery }, build: buildWorkQuery},
	queryAssignedInProgress: {override: func(a *Agent) string { return a.WorkQuery }, build: buildAssignedInProgressQuery},
	queryAssignedReady:      {override: func(a *Agent) string { return a.WorkQuery }, build: buildAssignedReadyQuery},
	queryRoutedPool:         {override: func(a *Agent) string { return a.WorkQuery }, build: buildRoutedPoolQuery},
	queryPoolDemand:         {override: func(a *Agent) string { return a.ScaleCheck }, build: buildPoolDemandQuery},
	queryOnDeath:            {override: func(a *Agent) string { return a.OnDeath }, build: buildOnDeath},
	queryOnBoot:             {override: func(a *Agent) string { return a.OnBoot }, build: buildOnBoot},
}

// effectiveQuery is the single resolver behind every Effective*Query
// accessor: the kind's user override verbatim if set, else the kind's
// default builder.
func (a *Agent) effectiveQuery(kind queryKind, topo QueryTopology) string {
	spec := queryTable[kind]
	if o := spec.override(a); o != "" {
		return o
	}
	command := spec.build(a, topo)
	noteGeneratedQuery(kind, command)
	return command
}

// EffectiveWorkQuery returns the work query command for this agent.
// If WorkQuery is set, returns it as-is. Otherwise returns the default
// three-tier query with multi-identifier assignee resolution.
//
// Assignee resolution order: $GC_SESSION_ID (bead ID) > $GC_SESSION_NAME
// (tmux session name) > $GC_ALIAS (named identity / qualified name).
// All three are checked so work is found regardless of which identifier
// was used when assigning.
//
// State priority: in_progress+assigned (crash recovery) >
// ready+assigned (pre-assigned) > ready+unassigned+routed_to (pool).
// Executable formula roots can be epic-typed; the bead storage policy decides
// whether those roots are history-backed, no-history, or ephemeral for the
// configured bd compatibility mode. Molecule containers are not routable
// demand.
//
// Parent epics are excluded from the routed (pool) tier only
// (--exclude-type=epic). An unassigned parent epic has no executable spec —
// its semantic is "all children done" — so a pool worker claiming one does
// undefined work (gc-udx; the repro is a routed parent epic, see
// TestEffectiveWorkQuerySkipsEpicLeafScenario). The assigned tiers do NOT
// exclude epics: work already assigned to this agent is owned, and the
// patrol-loop pattern (gastown witness/refinery/deacon) can self-assign an
// epic wisp that the agent must resume after a session restart. Excluding
// epics there silently stranded those wisps (gc hook exited 1 with empty
// output). Roles that need different behavior still opt in via an explicit
// work_query in their agent config; that custom query is returned unchanged
// above.
//
// The assigned-ready tier skips dispatch-held rows (never the human label),
// in its ready read and in its bd-1.0.4 wisp probe alike, so a held assignment
// is neither served nor able to mask other work.
//
// Mail (issue_type=message) is withheld from every tier: it is read, never
// claimed (#4419). bd's ready path and `bd list` omit it natively, the
// federated in_progress read passes --exclude-type=message, and the
// jq-filtered tiers drop it before they truncate, so a recipient's mail wisp
// cannot stand in for that tier's only row and end the query before the
// routed tier runs (#5815).
//
// When the reconciler runs the query for demand detection (no session
// context), all identity vars are empty → assignee tiers skip → only
// the routed_to tier fires to detect new demand.
//
// Tier 3's canonical and migration predicates are shared with
// EffectivePoolDemandQuery so reconciler spawn decisions and worker claim
// decisions stay symmetric.
func (a *Agent) EffectiveWorkQuery() string {
	return a.effectiveQuery(queryWork, QueryTopology{})
}

// EffectiveWorkQueryFor returns the default work query built for a city
// topology: the configured bd semantics, and — on a city that serves a
// coordination class from a store `bd` in the work directory cannot reach — the
// federated ready reader in place of `bd ready`. A zero QueryTopology is the
// single-store city, and its command is byte-for-byte the one already deployed.
func (a *Agent) EffectiveWorkQueryFor(topo QueryTopology) string {
	return a.effectiveQuery(queryWork, topo)
}

func buildWorkQuery(a *Agent, topo QueryTopology) string {
	target := a.poolDemandTarget()
	legacyTarget := legacyWorkflowControlQualifiedName(target)
	if legacyTarget == "" {
		script := standardAssignedWorkQueryScript(topo) +
			poolDemandOriginGateScriptWithGraphAnchorFallbackAdmitting(a.originGateAdmit()) +
			// Define the ordinary pool reader before the narrower anchor reader.
			// Besides keeping the generated tiers easy to identify mechanically,
			// function definition order does not change their invocation order:
			// the anchor probe below still runs first.
			poolDemandFirstRowFunctionScript(topo) +
			assignedGraphWorkflowAnchorReadyFunctionScript(topo) +
			`probe_assigned_graph_anchor_ready "$1"; ` +
			graphWorkflowAnchorFallbackBeforeFreshPoolScript() +
			`probe_pool_demand "$1"; ` +
			`printf "[]"`
		return shellquote.Join([]string{"sh", "-c", script, "--", target})
	}
	script := legacyControlAssignedWorkQueryScript(topo) +
		poolDemandOriginGateScriptWithGraphAnchorFallbackAdmitting(a.originGateAdmit()) +
		poolDemandFirstRowFunctionScript(topo) +
		assignedGraphWorkflowAnchorReadyFunctionScript(topo) +
		`probe_assigned_graph_anchor_ready "$1"; ` +
		`probe_assigned_graph_anchor_ready "$2"; ` +
		graphWorkflowAnchorFallbackBeforeFreshPoolScript() +
		`probe_pool_demand "$1"; ` +
		`probe_pool_demand "$2"; ` +
		`printf "[]"`
	return shellquote.Join([]string{"sh", "-c", script, "--", target, legacyTarget})
}

// EffectiveAssignedInProgressQuery returns the assigned-in-progress-only command
// for prompt templates that spell out crash recovery as a separate startup tier.
// A custom WorkQuery is treated as the caller-owned full discovery contract, so
// split-tier prompts may run that same custom command in each query slot.
func (a *Agent) EffectiveAssignedInProgressQuery() string {
	return a.effectiveQuery(queryAssignedInProgress, QueryTopology{})
}

// EffectiveAssignedInProgressQueryFor returns the assigned-in-progress query
// built for a city topology. On a federated topology its crash-recovery read is
// `gc ready --status in_progress` rather than single-store `bd list` — see
// assignedInProgressTierCommand.
func (a *Agent) EffectiveAssignedInProgressQueryFor(topo QueryTopology) string {
	return a.effectiveQuery(queryAssignedInProgress, topo)
}

func buildAssignedInProgressQuery(a *Agent, topo QueryTopology) string {
	target := a.poolDemandTarget()
	if legacyWorkflowControlQualifiedName(target) != "" {
		return shellquote.Join([]string{"sh", "-c", legacyControlAssignedInProgressWorkQueryScript(topo) + `printf "[]"`})
	}
	return shellquote.Join([]string{"sh", "-c", standardAssignedInProgressWorkQueryScript(topo) + `printf "[]"`})
}

// EffectiveAssignedReadyQuery returns the assigned-ready-only command for
// prompt templates that spell out claim-first startup in separate tiers. A
// custom WorkQuery is treated as the caller-owned full discovery contract, so
// split-tier prompts may run that same custom command in each query slot.
func (a *Agent) EffectiveAssignedReadyQuery() string {
	return a.effectiveQuery(queryAssignedReady, QueryTopology{})
}

// EffectiveAssignedReadyQueryFor returns the assigned-ready-only query built for
// a city topology.
func (a *Agent) EffectiveAssignedReadyQueryFor(topo QueryTopology) string {
	return a.effectiveQuery(queryAssignedReady, topo)
}

func buildAssignedReadyQuery(a *Agent, topo QueryTopology) string {
	target := a.poolDemandTarget()
	if legacyWorkflowControlQualifiedName(target) != "" {
		return shellquote.Join([]string{"sh", "-c", legacyControlAssignedReadyWorkQueryScript(topo) + `printf "[]"`})
	}
	return shellquote.Join([]string{"sh", "-c", standardAssignedReadyWorkQueryScript(topo) + `printf "[]"`})
}

// EffectiveRoutedPoolQuery returns the routed-pool-only command for prompt
// templates that spell out claim-first startup in separate tiers. It is the
// prompt-side counterpart to EffectiveWorkQuery's routed pool tier.
func (a *Agent) EffectiveRoutedPoolQuery() string {
	return a.effectiveQuery(queryRoutedPool, QueryTopology{})
}

// EffectiveRoutedPoolQueryFor returns the routed-pool-only command built for a
// city topology.
func (a *Agent) EffectiveRoutedPoolQueryFor(topo QueryTopology) string {
	return a.effectiveQuery(queryRoutedPool, topo)
}

func buildRoutedPoolQuery(a *Agent, topo QueryTopology) string {
	target := a.poolDemandTarget()
	legacyTarget := legacyWorkflowControlQualifiedName(target)
	if legacyTarget == "" {
		return routedPoolWorkQueryCommandAdmitting(topo, a.originGateAdmit(), target)
	}
	return routedPoolWorkQueryCommandAdmitting(topo, a.originGateAdmit(), target, legacyTarget)
}

func legacyWorkflowControlQualifiedName(target string) string {
	target = strings.TrimSpace(target)
	if target == ControlDispatcherAgentName {
		return "workflow-control"
	}
	const suffix = "/" + ControlDispatcherAgentName
	if strings.HasSuffix(target, suffix) {
		return strings.TrimSuffix(target, suffix) + "/workflow-control"
	}
	return ""
}

// EffectiveSlingQuery returns the sling query command template for this agent.
// The template uses {} as a placeholder for the bead ID.
// If SlingQuery is set, returns it as-is. Otherwise returns the default:
// "bd update {} --set-metadata gc.routed_to=<template>"
//
// All agents use metadata-based routing. The reconciler and scale_check
// handle session creation; sling just stamps the target template.
func (a *Agent) EffectiveSlingQuery() string {
	if a.SlingQuery != "" {
		return a.SlingQuery
	}
	return a.DefaultSlingQuery()
}

// DefaultSlingQuery returns the built-in metadata-routing sling query for
// this agent. Callers outside config should prefer this helper over rebuilding
// the command string to preserve the bd boundary invariant.
func (a *Agent) DefaultSlingQuery() string {
	route := a.QualifiedName()
	if a.PoolName != "" {
		route = a.PoolName
	}
	return "bd update {} --set-metadata " + beadmeta.RoutedToMetadataKey + "=" + route
}

// EffectivePoolDemandQuery returns the count-form pool-demand query the
// reconciler runs to detect new unassigned routed work. It is the
// reconciler-side counterpart to EffectiveWorkQuery's Tier 3 (the worker
// claim path): both derive their predicates from the same helpers so
// any future change to the pool-demand shape flows to both paths
// simultaneously.
//
// If ScaleCheck is set (user override), it takes precedence and is
// returned as-is. Otherwise the default count-form is returned.
//
// Assigned in-progress work is resumed from session beads, so it must
// not create additional generic pool demand here.
//
// See engdocs/architecture/dispatch.md "scale_check ↔ work_query
// correspondence" and the protocol-mismatch class regression addressed
// by PR #1516.
func (a *Agent) EffectivePoolDemandQuery() string {
	return a.effectiveQuery(queryPoolDemand, QueryTopology{})
}

// EffectivePoolDemandQueryFor returns the count-form demand query built for a
// city topology. It reads through the same reader as EffectiveWorkQueryFor's
// routed tier — diverging the two is the protocol-mismatch class the
// "scale_check ↔ work_query correspondence" note names.
func (a *Agent) EffectivePoolDemandQueryFor(topo QueryTopology) string {
	return a.effectiveQuery(queryPoolDemand, topo)
}

func buildPoolDemandQuery(a *Agent, topo QueryTopology) string {
	target := a.poolDemandTarget()
	return poolDemandCountShell(target, topo)
}

// Query-override names as they are spelled in pack.toml / city.toml, for
// diagnostics that have to tell an operator WHICH key is the problem.
const (
	workQueryOverrideKey  = "work_query"
	scaleCheckOverrideKey = "scale_check"
)

// FederationBlindOverrides names the user-supplied query overrides that will not
// see a relocated coordination class on this topology.
//
// A custom work_query or scale_check is returned VERBATIM — that is the
// contract, and rewriting an operator's shell would be substring surgery on a
// script this package did not write. But on a split city a verbatim `bd ready`
// reads one store, so the operator's own command is silently blind to the graph
// class while the generated one is not. Silence is the defect: the whole point
// of the federated reader is that a short array cannot be told apart from "no
// work", and an override reintroduces exactly that, invisibly.
//
// So the fact is returned instead of guessed at. Callers that hold a real city
// print it; a single-store city returns nil and nothing is printed anywhere.
func (a *Agent) FederationBlindOverrides(topo QueryTopology) []string {
	if !topo.FederatedReady {
		return nil
	}
	var keys []string
	if strings.TrimSpace(a.WorkQuery) != "" {
		keys = append(keys, workQueryOverrideKey)
	}
	if strings.TrimSpace(a.ScaleCheck) != "" {
		keys = append(keys, scaleCheckOverrideKey)
	}
	return keys
}

// EffectiveScaleCheck returns the scale check command for this agent.
// Pass-through to EffectivePoolDemandQuery for back-compat with code and
// configs that name the predicate "scale_check"; new call sites should
// prefer EffectivePoolDemandQuery to make the dependency on the
// work_query predicate explicit.
func (a *Agent) EffectiveScaleCheck() string {
	return a.EffectivePoolDemandQuery()
}

// RecoveryHookMarker prefixes every diagnostic the DEFAULT on_death/on_boot
// recovery hooks print to stdout when a bd read or release fails. It is the contract
// between the generated templates (which emit it) and the controller callers
// (which surface only marked output): a user-supplied on_death/on_boot override
// is passed through verbatim and carries no marker, so its stdout is not
// mislabeled or spammed into the recovery log.
const RecoveryHookMarker = "gc-recovery:"

// EffectiveOnDeath returns the on_death command for this agent.
// If OnDeath is set, returns it. Otherwise returns the default recovery hook
// that unclaims in-progress work assigned to this concrete agent identity.
func (a *Agent) EffectiveOnDeath() string {
	return a.effectiveQuery(queryOnDeath, QueryTopology{})
}

// EffectiveOnDeathFor returns the default on_death command for a city topology.
// It is topology-blind: on_death is a write hook, and the federated reader has
// no write form (ga-601v2).
func (a *Agent) EffectiveOnDeathFor(topo QueryTopology) string {
	return a.effectiveQuery(queryOnDeath, topo)
}

// recoveryReadShell wraps one bd read of a DEFAULT recovery hook; name is the
// read's bd subcommand and selector, reported as "bd <name>". A read that
// exits non-zero prints one RecoveryHookMarker line on fd 3 and contributes
// nothing to the sweep, not even rows it printed before it failed; a read that
// succeeds feeds its output to filter and keeps its stderr dropped.
//
// The marker goes to fd 3, which the hook points at its real stdout BEFORE the
// pipeline (`exec 3>&1`), so it bypasses the pipe from the reads to the release
// loop. On that pipe it would be read as a bead id and handed to `bd update`.
// The hook itself still exits 0: the controller drops the stdout of a hook that
// exits non-zero, and the marker is the point.
func recoveryReadShell(hook, name, read, filter string) string {
	return `if r=$(` + read + ` 2>/dev/null); then printf '%s\n' "$r" | ` + filter + ` 2>/dev/null; ` +
		`else printf '` + RecoveryHookMarker + ` ` + hook + ` read failed: bd ` + name + ` (exit %s)\n' "$?" >&3; fi; `
}

// OnDeathIsGenerated reports whether EffectiveOnDeath returns the generated
// recovery hook, as it does when the agent sets no on_death.
func (a *Agent) OnDeathIsGenerated() bool {
	return queryTable[queryOnDeath].override(a) == ""
}

func buildOnDeath(a *Agent, topo QueryTopology) string {
	reopenUnrouted := `bd update "$id" --status open`
	if a.PoolName != "" {
		reopenUnrouted = `bd update "$id" --assignee "" --status open --set-metadata ` + shellquote.Quote(beadmeta.RunTargetMetadataKey+"="+a.PoolName)
	}
	_ = topo
	listRead := recoveryReadShell("on_death", "list",
		`bd list --assignee=`+a.QualifiedName()+` --status=in_progress --json`,
		`jq -r '.[] | [.id, `+jqMeta(beadmeta.RunTargetMetadataKey)+`, `+jqMeta(beadmeta.RoutedToMetadataKey)+`] | @tsv'`)
	ephemeralRead := recoveryReadShell("on_death", "query",
		bdQueryEphemeralStatusShell("in_progress"),
		`jq -r --arg assignee `+shellquote.Quote(a.QualifiedName())+` '.[] | select((.assignee // "") == $assignee) | [.id, `+jqMeta(beadmeta.RunTargetMetadataKey)+`, `+jqMeta(beadmeta.RoutedToMetadataKey)+`] | @tsv'`)
	// Routed work returns to its route with both assignee and status reset.
	// Unrouted pool work gets the canonical pool run_target before release.
	// Unrouted work of an agent without a PoolName keeps its assignee, so the
	// same identity can reclaim it through the assigned-ready tier; the agent's
	// own name is not a pool route. The controller does not build that shape
	// today.
	return `exec 3>&1; { ` +
		listRead +
		ephemeralRead +
		`} | ` +
		`while IFS="$(printf '\t')" read -r id run_target routed_to; do ` +
		`[ -z "$id" ] && continue; ` +
		`if [ -n "$run_target" ] || [ -n "$routed_to" ]; then ` +
		`if ! err=$(bd update "$id" --assignee "" --status open 2>&1 >/dev/null); then printf 'gc-recovery: on_death release failed for %s: %s\n' "$id" "$err"; fi; ` +
		`else if ! err=$(` + reopenUnrouted + ` 2>&1 >/dev/null); then printf 'gc-recovery: on_death release failed for %s: %s\n' "$id" "$err"; fi; ` +
		`fi; ` +
		`done`
}

// EffectiveOnBoot returns the on_boot command for this agent.
// If OnBoot is set, returns it. Otherwise returns the default recovery hook
// that unclaims in-progress work routed to this backing config.
func (a *Agent) EffectiveOnBoot() string {
	return a.effectiveQuery(queryOnBoot, QueryTopology{})
}

// EffectiveOnBootFor returns the default on_boot command for a city topology.
// It is topology-blind: on_boot is a write hook, and the federated reader has no
// write form (ga-601v2).
func (a *Agent) EffectiveOnBootFor(topo QueryTopology) string {
	return a.effectiveQuery(queryOnBoot, topo)
}

// OnBootIsGenerated reports whether EffectiveOnBoot returns the generated
// recovery hook, as it does when the agent sets no on_boot.
func (a *Agent) OnBootIsGenerated() bool {
	return queryTable[queryOnBoot].override(a) == ""
}

func buildOnBoot(a *Agent, topo QueryTopology) string {
	template := a.QualifiedName()
	if a.PoolName != "" {
		template = a.PoolName
	}
	_ = topo
	// Each read's jq re-applies the predicate the read pushed
	// (pushedReadFilter): a store that ignored --metadata-field or
	// --no-assignee must not get another template's in-progress work reopened.
	routedFilter := pushedReadFilter{
		metadata:       []metadataEq{{beadmeta.RoutedToMetadataKey, "$template"}},
		unassignedFlag: listUnassignedFlag,
	}
	routedRead := recoveryReadShell("on_boot", "list "+beadmeta.RoutedToMetadataKey,
		`bd list`+routedFilter.metadataArgs()+` --status=in_progress`+routedFilter.unassignedArg()+` --json`,
		`jq -r`+routedFilter.jqArgs()+` '.[] | `+routedFilter.jqSelect()+` | .id'`)
	runTargetFilter := pushedReadFilter{
		metadata: []metadataEq{
			{beadmeta.RunTargetMetadataKey, "$template"},
			{beadmeta.KindMetadataKey, beadmeta.KindWorkflow},
		},
		unassignedFlag: listUnassignedFlag,
	}
	runTargetRead := recoveryReadShell("on_boot", "list "+beadmeta.RunTargetMetadataKey,
		`bd list`+runTargetFilter.metadataArgs()+` --status=in_progress`+runTargetFilter.unassignedArg()+` --json`,
		`jq -r`+runTargetFilter.jqArgs()+` '.[] | `+runTargetFilter.jqSelect()+` | select(`+jqMeta(beadmeta.RoutedToMetadataKey)+` == "") | .id'`)
	ephemeralRead := recoveryReadShell("on_boot", "query",
		bdQueryEphemeralStatusShell("in_progress"),
		`jq -r --arg template "$template" '.[] | select((.assignee // "") == "") | select((`+jqMeta(beadmeta.RoutedToMetadataKey)+` == $template) or ((`+jqMeta(beadmeta.RoutedToMetadataKey)+` == "") and (`+jqMeta(beadmeta.RunTargetMetadataKey)+` == $template) and (`+jqMeta(beadmeta.KindMetadataKey)+` == "`+beadmeta.KindWorkflow+`"))) | .id'`)
	return `template=` + shellquote.Quote(template) + `; exec 3>&1; ` +
		`{ ` +
		routedRead +
		runTargetRead +
		ephemeralRead +
		`} | awk 'NF && !seen[$0]++' | ` +
		`xargs -rI{} sh -c 'if ! err=$(bd update "$1" --status open 2>&1 >/dev/null); then printf "gc-recovery: on_boot reopen failed for %s: %s\n" "$1" "$err"; fi' _ {}`
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
)

// D38 on `gc bd` for a session on an http scope (`bd connect`, backend
// "http"; a Beads Cloud project).
//
// The hosted gateway overwrites the top-level actor of every issue write with
// the developer's verified usr_ subject, and every agent of a local city
// shares that credential. gc's own claim (gc hook --claim) claims on an http
// scope by guarded assignment (beads/guarded_claim.go), so the holder of an
// agent's bead is the agent's SESSION. Three verbs the core pack teaches
// agents to run through `gc bd` still reach the server's actor-fenced
// operations:
//
//   - `gc bd update <id> --claim` sends the server's claim, whose holder the
//     gateway stamps as usr_. Two agents then both win one bead, and every
//     later holder check made as the session refuses it.
//   - `gc bd heartbeat <id>` is fenced on the stamped actor, so a session's
//     heartbeat of its own bead is refused. mol-do-work tells an agent to stop
//     working the bead when a heartbeat fails.
//   - `gc bd close <id>` without --force runs the assignee-authority fence
//     against the stamped actor, so a session's close of its own bead is
//     refused.
//
// On an http scope, for a caller that is a session (GC_SESSION_ID set), gc
// serves these from the holder the row records:
//
//   - claim: BdStore.ClaimFor, the guarded assignment gc hook --claim uses.
//     Only `update <id> --claim [--json]` is served, with --json or
//     -C/--directory also accepted ahead of the verb. Any other spelling of a
//     claim (more ids, other flags) is refused rather than handed to bd,
//     because bd would send it as the server's stamped claim.
//   - heartbeat: a read that confirms the bead is in_progress and held by one
//     of this session's identities. A claim gc makes on an http scope mints
//     no serve lease, so there is no lease to refresh; the check keeps the
//     verb's contract: it fails when the claim is no longer the caller's.
//   - close: gc checks the holder itself and then closes with
//     `close --force --if-revision=<rev> ...`. The revision fence is checked
//     inside the close transaction, before force is consulted, and every
//     status or assignee write rewrites it, so the close lands only while the
//     row still has the holder gc read. --force also waives the pin,
//     open-children and live-blocker policy, so gc takes this path only when
//     its own read shows none of them would refuse: not pinned, not a
//     template, not a gate, no gated_by, not blocked, no open blocking
//     dependency, no open child, and a streamed dependents list that matches
//     bd's dependent_count. Anything else falls through to bd's unforced close
//     and gets the server's refusal, as before. The flags go right after the
//     verb, so a dangling value flag in the caller's argv cannot swallow them,
//     and the revision rides in its --flag=value spelling because a token may
//     be negative.
//
// bd's other claims are refused for a session on an http scope rather than
// sent as the stamped server claim: `ready --claim`, `close --claim-next` and
// `close --continue`. Each refusal names the guarded replacement.
//
// This release line has no mirror of bd's command tree to resolve an argv the
// way cobra does, so the spellings gc cannot judge exactly are refused
// instead (fail closed): bd's `done` and `hb` aliases, and any argv that puts
// a flag ahead of the verb while it spells a close, a heartbeat or a claim
// flag (`--json close <id>`, `-q heartbeat <id>`, `--title x update <id>
// --claim`), except the claim prefix above. Each refusal names the spelling gc
// serves. Every token that spells a claim flag counts, wherever it sits, so a
// value flag cannot hide one from gc.
//
// Another agent's attempt is still refused: its identities do not include the
// holder, so nothing here changes its command, and the server's fence refuses
// it. A caller that is not a session (a human at a shell) keeps bd's own
// behavior: the gateway stamps it with its own verified subject, which is the
// right holder for a human. Every non-http scope keeps bd's behavior.
//
// Not covered: `bd unclaim` is refused by bd on an http workspace anyway; gc's
// release path is `gc bd release-if-current`, which already fences on the
// nested assignee.

// bdHostedSessionStore is the store the hosted session verbs claim and read
// through: the scope's bd front door (a *beads.BdStore in production).
type bdHostedSessionStore interface {
	Get(id string) (beads.Bead, error)
	ClaimFor(id, assignee string) (beads.Bead, bool, error)
}

// bdHostedSessionDeps carries what bdHostedSessionVerb reads. Each field is a
// seam the tests replace.
type bdHostedSessionDeps struct {
	// remote reports whether the target scope is served over http.
	remote bool
	// getenv reads the gc process environment (GC_SESSION_ID).
	getenv func(string) string
	// actor is the BEADS_ACTOR the bd child would run under.
	actor string
	// store opens the scope's bd front door; nil (or a nil result) leaves the
	// verb to bd, except a claim, which is refused.
	store func() bdHostedSessionStore
	// showJSON runs `bd show <args...>` against the scope and returns stdout.
	showJSON func(args ...string) ([]byte, error)
}

// bdHostedSessionDepsForScope builds the production deps for a `gc bd` run
// against scopeRoot with the bd at bdPath under env (the passthrough's own
// command environment), so every read and write the hosted verbs make runs
// the same bd, as the same actor, against the same workspace bd would.
func bdHostedSessionDepsForScope(scopeRoot, bdPath string, env []string) bdHostedSessionDeps {
	actor := hookClaimEnvValue(env, "BEADS_ACTOR")
	return bdHostedSessionDeps{
		remote: scopeSelectsHTTPBackend(scopeRoot),
		getenv: os.Getenv,
		actor:  actor,
		store: func() bdHostedSessionStore {
			return hookClaimBdStoreContext(context.Background(), scopeRoot, withEnvValue(env, "BD_BIN", bdPath), actor)
		},
		showJSON: func(args ...string) ([]byte, error) {
			show := exec.Command(bdPath, append([]string{"show"}, args...)...)
			show.Dir = scopeRoot
			show.Env = env
			return show.Output()
		},
	}
}

func (d bdHostedSessionDeps) openStore() bdHostedSessionStore {
	if d.store == nil {
		return nil
	}
	return d.store()
}

// bdHostedSessionResult is bdHostedSessionVerb's verdict: either served (exit
// code is code) or the bd argv to run (args, unchanged unless a close was
// rewritten).
type bdHostedSessionResult struct {
	served bool
	code   int
	args   []string
}

// bdHostedSessionVerb applies the hosted session verbs (see the file comment)
// to bdArgs. A non-http scope, a caller that is not a session, and every other
// verb get bdArgs back unchanged.
func bdHostedSessionVerb(bdArgs []string, deps bdHostedSessionDeps, stdout, stderr io.Writer) bdHostedSessionResult {
	pass := bdHostedSessionResult{args: bdArgs}
	if !deps.remote || len(bdArgs) == 0 || deps.getenv == nil {
		return pass
	}
	own := sessionOwnIdentities(deps.getenv, deps.actor)
	if own == nil {
		return pass
	}
	switch bdArgs[0] {
	case "done":
		return bdHostedSpellingRefusal(stderr, "`done` is bd's alias for close", "gc bd close <id>")
	case "hb":
		return bdHostedSpellingRefusal(stderr, "`hb` is bd's alias for heartbeat", "gc bd heartbeat <id>")
	}
	if strings.HasPrefix(bdArgs[0], "-") {
		// A flag ahead of the verb. The one prefix served is the claim's
		// (--json, -C/--directory); any other leading flag on an argv that
		// spells a close, a heartbeat or a claim is refused, because gc
		// cannot tell here which command bd would run.
		if verbAt, jsonPrefix, ok := bdHostedClaimPrefix(bdArgs); ok && bdHostedArgsSpellClaim(bdArgs[verbAt+1:]) {
			return bdHostedUpdateClaim(bdArgs, bdArgs[verbAt+1:], jsonPrefix, own, deps, stdout, stderr)
		}
		if bdHostedArgsSpellGuardedVerb(bdArgs) {
			return bdHostedSpellingRefusal(stderr, "a flag comes before the verb", "gc bd <verb> <id> [flags]")
		}
		return pass
	}
	rest := bdArgs[1:]
	switch bdArgs[0] {
	case "update":
		if !bdHostedArgsSpellClaim(rest) {
			return pass
		}
		return bdHostedUpdateClaim(bdArgs, rest, false, own, deps, stdout, stderr)
	case "ready":
		if bdHostedArgsSpellClaim(rest) {
			return bdHostedClaimLaneRefusal(stderr, "`gc bd ready --claim` takes the server's claim; run `gc hook --claim`, or `gc bd ready` and then `gc bd update <id> --claim`")
		}
	case "heartbeat":
		// rewriteBdHeartbeatArgs has already reduced every heartbeat to
		// exactly `heartbeat <id>`.
		if len(bdArgs) != 2 {
			return pass
		}
		store := deps.openStore()
		if store == nil {
			return pass
		}
		return bdHostedSessionResult{served: true, code: bdHostedHeartbeat(bdArgs[1], own, store, stdout, stderr)}
	case "close":
		if bdHostedArgsSpell(rest, "--claim-next") {
			return bdHostedClaimLaneRefusal(stderr, "`gc bd close --claim-next` takes the server's claim of the next issue; run `gc bd close <id>` and then `gc hook --claim` (or `gc bd update <id> --claim`)")
		}
		if bdHostedArgsSpell(rest, "--continue") {
			return bdHostedClaimLaneRefusal(stderr, "`gc bd close --continue` takes the server's claim of the molecule's next step (and with --no-auto is the unforced close the server refuses for the step's holder); close the step with `gc bd close <id>`, then claim the next step with `gc bd update <step> --claim` (`gc bd ready --mol <molecule>` lists it)")
		}
		if args, ok := bdHostedOwnClose(bdArgs, own, deps, stderr); ok {
			return bdHostedSessionResult{args: args}
		}
	}
	return pass
}

// bdHostedUpdateClaim serves `update <id> --claim [--json]` (bdArgs is the
// caller's argv, rest the part after the verb) as the guarded assignment, and
// refuses every other claim spelling.
func bdHostedUpdateClaim(bdArgs, rest []string, jsonPrefix bool, own map[string]bool, deps bdHostedSessionDeps, stdout, stderr io.Writer) bdHostedSessionResult {
	op, _, ok := parseBdByIDUpdateArgs(rest)
	switch {
	case ok && op.Verb != bdByIDClaim:
		// The --claim token is another flag's value (`--title --claim`),
		// which is how bd reads it too: not a claim.
		return bdHostedSessionResult{args: bdArgs}
	case !ok:
		return bdHostedClaimRefusal(stderr, "the claim carries more than one bead id or flags other than --json")
	}
	op.JSON = op.JSON || jsonPrefix
	store := deps.openStore()
	if store == nil {
		fmt.Fprintf(stderr, "gc bd: claiming %s on an http beads scope: the scope's store could not be opened. Nothing was claimed.\n", op.ID) //nolint:errcheck // best-effort stderr
		return bdHostedSessionResult{served: true, code: 1}
	}
	return bdHostedSessionResult{served: true, code: bdHostedClaim(op.ID, op.JSON, own, store, deps, stdout, stderr)}
}

// bdHostedClaimPrefix walks the bd global flags ahead of `update` and returns
// the verb's index. Only --json and -C/--directory (the directory gc already
// resolved this scope from) are served there; any other token before the verb
// is not.
func bdHostedClaimPrefix(bdArgs []string) (verbAt int, jsonOut bool, ok bool) {
	for i := 0; i < len(bdArgs); i++ {
		switch arg := bdArgs[i]; {
		case arg == "update":
			return i, jsonOut, true
		case arg == "--json":
			jsonOut = true
		case (arg == "-C" || arg == "--directory") && i+1 < len(bdArgs):
			i++
		case strings.HasPrefix(arg, "--directory="):
		default:
			return 0, false, false
		}
	}
	return 0, false, false
}

// bdHostedClaimFlags are the bd flags that take the server's claim: update's
// and ready's --claim, close's --claim-next, and close's --continue (which
// claims the molecule's next step).
var bdHostedClaimFlags = []string{"--claim", "--claim-next", "--continue"}

// bdHostedGuardedVerbs are the tokens that name a command gc guards for a
// session on an http scope: close and heartbeat with their bd aliases.
var bdHostedGuardedVerbs = map[string]bool{"close": true, "done": true, "heartbeat": true, "hb": true}

// bdHostedArgsSpell reports whether any token of args is flag, bare or in its
// --flag=value spelling. The "--" terminator is deliberately not honored: a
// value flag can take "--" as its value, so a token after it may still be
// read as a flag, and a spelling gc cannot place is treated as present.
func bdHostedArgsSpell(args []string, flag string) bool {
	for _, arg := range args {
		if bdHostedFlagToken(arg, flag) {
			return true
		}
	}
	return false
}

// bdHostedArgsSpellClaim reports whether args spells --claim (bare or
// --claim=<v>) anywhere.
func bdHostedArgsSpellClaim(args []string) bool {
	return bdHostedArgsSpell(args, "--claim")
}

// bdHostedArgsSpellGuardedVerb reports whether args spells a guarded verb or
// any claim flag anywhere.
func bdHostedArgsSpellGuardedVerb(args []string) bool {
	for _, arg := range args {
		if bdHostedGuardedVerbs[arg] {
			return true
		}
		for _, flag := range bdHostedClaimFlags {
			if bdHostedFlagToken(arg, flag) {
				return true
			}
		}
	}
	return false
}

// bdHostedSpellingRefusal refuses a spelling gc cannot judge exactly for a
// session on an http scope, naming the one it serves.
func bdHostedSpellingRefusal(stderr io.Writer, why, served string) bdHostedSessionResult {
	fmt.Fprintf(stderr, "gc bd: refusing this command on an http beads scope: %s. gc checks the holder of a session's claim, heartbeat and close itself there, and serves only the plain spelling; run `%s`. Nothing was sent to bd.\n", why, served) //nolint:errcheck // best-effort stderr
	return bdHostedSessionResult{served: true, code: 1}
}

// bdHostedClaimLaneRefusal refuses one of bd's server claims other than
// update's. Nothing is sent to bd, so nothing is closed or claimed.
func bdHostedClaimLaneRefusal(stderr io.Writer, why string) bdHostedSessionResult {
	fmt.Fprintf(stderr, "gc bd: refusing this command on an http beads scope: %s. gc claims there by guarded assignment so the session stays the holder. Nothing was closed or claimed.\n", why) //nolint:errcheck // best-effort stderr
	return bdHostedSessionResult{served: true, code: 1}
}

// bdHostedClaimRefusal refuses a claim spelling gc does not serve on an http
// scope. Handing it to bd instead would send the server's claim, which the
// hosted gateway records under the developer's subject.
func bdHostedClaimRefusal(stderr io.Writer, why string) bdHostedSessionResult {
	fmt.Fprintf(stderr, "gc bd: refusing this claim: %s. On an http beads scope gc claims by guarded assignment so the session stays the holder, and it serves exactly `gc bd update <id> --claim [--json]`; run any other change as a second `gc bd update`. Nothing was claimed.\n", why) //nolint:errcheck // best-effort stderr
	return bdHostedSessionResult{served: true, code: 1}
}

// sessionOwnIdentities is the set of identities that are this session's own:
// its session bead id (GC_SESSION_ID) and the effective BEADS_ACTOR. It is nil
// when the caller is not a session. closeActorForOwnClaim explains why the
// session name and alias are deliberately absent.
func sessionOwnIdentities(getenv func(string) string, effectiveActor string) map[string]bool {
	sessionID := strings.TrimSpace(getenv("GC_SESSION_ID"))
	if sessionID == "" {
		return nil
	}
	own := map[string]bool{sessionID: true}
	if actor := strings.TrimSpace(effectiveActor); actor != "" {
		own[actor] = true
	}
	return own
}

// bdHostedClaim claims id for this session by guarded assignment. The
// claimant is the effective BEADS_ACTOR (the identity bd's --claim would have
// recorded), except that a bead already assigned to another of this session's
// identities (slung to its session bead id) is claimed under that identity, so
// the claim is the idempotent re-claim or the slung retry rather than a loss.
func bdHostedClaim(id string, jsonOut bool, own map[string]bool, store bdHostedSessionStore, deps bdHostedSessionDeps, stdout, stderr io.Writer) int {
	claimant := strings.TrimSpace(deps.actor)
	if claimant == "" {
		claimant = strings.TrimSpace(deps.getenv("GC_SESSION_ID"))
	}
	if current, err := store.Get(id); err == nil {
		if held := strings.TrimSpace(current.Assignee); held != "" && own[held] {
			claimant = held
		}
	}
	claimed, ok, err := store.ClaimFor(id, claimant)
	if err != nil {
		fmt.Fprintf(stderr, "gc bd: claiming %s: %v\n", id, err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if !ok {
		reason := "it is held by another claimant"
		if current, getErr := store.Get(id); getErr == nil {
			if held := strings.TrimSpace(current.Assignee); held != "" {
				reason = fmt.Sprintf("it is held by %q", held)
			} else {
				reason = fmt.Sprintf("its status is %q", current.Status)
			}
		}
		fmt.Fprintf(stderr, "gc bd: %s was not claimed for %q: %s\n", id, claimant, reason) //nolint:errcheck // best-effort stderr
		return 1
	}
	return printBdByIDBead(claimed, jsonOut, "the http work store (guarded claim)", stdout, stderr)
}

// bdHostedHeartbeat confirms that id is in_progress and held by one of this
// session's identities. It writes nothing: a claim gc makes on an http scope
// carries no serve lease to refresh.
func bdHostedHeartbeat(id string, own map[string]bool, store bdHostedSessionStore, stdout, stderr io.Writer) int {
	bead, err := store.Get(id)
	if err != nil {
		if errors.Is(err, beads.ErrNotFound) {
			fmt.Fprintf(stderr, "gc bd heartbeat: %s not found\n", id) //nolint:errcheck // best-effort stderr
			return 1
		}
		fmt.Fprintf(stderr, "gc bd heartbeat: reading %s: %v\n", id, err) //nolint:errcheck // best-effort stderr
		return 1
	}
	holder := strings.TrimSpace(bead.Assignee)
	if bead.Status != "in_progress" || holder == "" || !own[holder] {
		fmt.Fprintf(stderr, "gc bd heartbeat: %s is no longer held by this session (status %q, assignee %q)\n", id, bead.Status, holder) //nolint:errcheck // best-effort stderr
		return 1
	}
	fmt.Fprintf(stdout, "✓ Heartbeat %s (held by %s; a claim on an http scope carries no lease to refresh)\n", id, holder) //nolint:errcheck // best-effort stdout
	return 0
}

// bdHostedCloseRow is the slice of `bd show --json --include-dependents
// --brief-deps` the own-claim close reads. bd omits pinned, is_template,
// is_blocked, gated_by, dependencies and dependents when they are false or
// empty, so their zero values are what bd means by an absent member. The two
// members bd always publishes are required: a missing revision or
// dependent_count leaves the close unforced.
type bdHostedCloseRow struct {
	ID           string                 `json:"id"`
	Status       string                 `json:"status"`
	IssueType    string                 `json:"issue_type"`
	Assignee     string                 `json:"assignee"`
	Pinned       bool                   `json:"pinned"`
	IsTemplate   bool                   `json:"is_template"`
	IsBlocked    bool                   `json:"is_blocked"`
	Revision     json.RawMessage        `json:"revision"`
	GatedBy      []json.RawMessage      `json:"gated_by"`
	Dependencies []bdHostedCloseRelated `json:"dependencies"`
	Dependents   []bdHostedCloseRelated `json:"dependents"`
	// DependentCount is bd's own count of the dependents. A list that does not
	// match it (a bd that streamed none, or counts a different edge set), or no
	// count at all, is not an answer the forced close decides from.
	DependentCount *int64 `json:"dependent_count"`
}

// bdHostedCloseRelated is one related issue of bdHostedCloseRow.
type bdHostedCloseRelated struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	DependencyType string `json:"dependency_type"`
}

// bdHostedBlockingDepTypes are the dependency types the server's close policy
// refuses on while the blocker is open (blocks, waits-for, conditional-blocks).
var bdHostedBlockingDepTypes = map[string]bool{
	"blocks": true, "waits-for": true, "conditional-blocks": true,
}

// bdHostedOwnClose returns the forced, revision-fenced argv for a close of one
// bead this session holds, and false when the close must stay bd's unforced
// one (see the file comment for the conditions).
func bdHostedOwnClose(bdArgs []string, own map[string]bool, deps bdHostedSessionDeps, stderr io.Writer) ([]string, bool) {
	if len(bdArgs) == 0 || bdArgs[0] != "close" {
		return nil, false
	}
	ids, isClose := workRecordCloseTargets(bdArgs)
	if !isClose || len(ids) != 1 {
		return nil, false
	}
	for _, arg := range bdArgs[1:] {
		switch {
		case arg == "--":
			return nil, false
		case bdHostedFlagToken(arg, "-f") || bdHostedFlagToken(arg, "--force"):
			return nil, false
		case bdHostedFlagToken(arg, "--if-revision"):
			return nil, false
		case bdHostedFlagToken(arg, "--continue") || bdHostedFlagToken(arg, "--claim-next"):
			// Refused before this for a session; never forced.
			return nil, false
		case bdHostedFlagToken(arg, "--suggest-next"):
			// bd refuses --if-revision beside --suggest-next, so the fenced
			// close cannot carry it.
			return nil, false
		}
	}
	id := ids[0]
	if deps.showJSON == nil {
		return nil, false
	}
	out, err := deps.showJSON(id, "--json", "--include-dependents", "--brief-deps")
	if err != nil {
		return nil, false
	}
	var rows []bdHostedCloseRow
	if err := json.Unmarshal(out, &rows); err != nil || len(rows) != 1 || rows[0].ID != id {
		return nil, false
	}
	row := rows[0]
	holder := strings.TrimSpace(row.Assignee)
	revision := bdHostedRevisionToken(row.Revision)
	switch {
	case holder == "" || !own[holder]:
		return nil, false
	case row.Status == "closed" || row.Status == "pinned":
		return nil, false
	case row.Pinned || row.IsTemplate || row.IsBlocked || row.IssueType == "gate" || len(row.GatedBy) > 0:
		return nil, false
	case revision == "":
		return nil, false
	case row.DependentCount == nil || *row.DependentCount != int64(len(row.Dependents)):
		return nil, false
	}
	for _, dep := range row.Dependencies {
		if bdHostedBlockingDepTypes[dep.DependencyType] && dep.Status != "closed" {
			return nil, false
		}
	}
	for _, dependent := range row.Dependents {
		if dependent.DependencyType == "parent-child" && dependent.Status != "closed" {
			return nil, false
		}
	}
	fmt.Fprintf(stderr, "gc bd: closing %s as its holder %s on the http beads scope (holder checked by gc; the close is fenced on revision %s)\n", id, holder, revision) //nolint:errcheck // best-effort stderr
	// Right after the verb, so a value flag left dangling at the end of the
	// caller's argv (`close <id> --reason`) cannot take --force as its value;
	// the inline spelling keeps a negative token from reading as a flag.
	args := make([]string, 0, len(bdArgs)+2)
	args = append(args, bdArgs[0], "--force", "--if-revision="+revision)
	return append(args, bdArgs[1:]...), true
}

// bdHostedFlagToken reports whether arg is flag, bare or in its --flag=value
// spelling.
func bdHostedFlagToken(arg, flag string) bool {
	return arg == flag || strings.HasPrefix(arg, flag+"=")
}

// bdHostedRevisionToken renders bd's revision member (a string on current bd,
// a number on older builds) as the --if-revision value, or "" when absent.
func bdHostedRevisionToken(raw json.RawMessage) string {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		return n.String()
	}
	return ""
}

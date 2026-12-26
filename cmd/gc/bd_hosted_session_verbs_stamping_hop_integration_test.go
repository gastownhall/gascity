//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest/stampinghop"
)

// D38 stamping-hop e2e for cmd/gc: a real bd (GC_TEST_BD_BIN, 1.4.x) attached
// by `bd connect` to a real bd serve behind a hop that applies the Beads Cloud
// gateway's actor stamping. Two agents of one city share the developer's
// token.
//
//	GC_TEST_BD_BIN=/path/to/bd-1.4.0 go test -tags integration ./cmd/gc -run D38StampingHop

// d38HopEnv is the environment of agent's bd children: the hop's client env
// with the bd under test pinned and BEADS_ACTOR set.
func d38HopEnv(hop *stampinghop.StampingHop, actor string) []string {
	env := hop.Env()
	for key, value := range hop.EnvMap(actor) {
		if key == "BD_BIN" || key == "BEADS_ACTOR" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

// TestD38StampingHopHookClaimKeepsEachAgentAsHolder drives the gc hook
// --claim seam (hookClaimWithBdStore) for two agents through the hop: each
// claim keeps the agent as the holder, a second agent's claim is lost, and the
// holder's re-claim wins.
func TestD38StampingHopHookClaimKeepsEachAgentAsHolder(t *testing.T) {
	hop := stampinghop.StartStampingHop(t, stampinghop.RequireStampingHopTools(t, os.Getenv("GC_TEST_BD_BIN")))
	ctx := context.Background()
	dir := hop.ClientDir()
	first, second := hop.Create("hook one"), hop.Create("hook two")

	claimed, ok, err := hookClaimWithBdStore(ctx, dir, d38HopEnv(hop, hostedAgentA), first, hostedAgentA)
	if err != nil || !ok || claimed.Assignee != hostedAgentA {
		t.Fatalf("A's hook claim of %s = (%+v, %v, %v), want won by %s", first, claimed, ok, err, hostedAgentA)
	}
	if current, ok, err := hookClaimWithBdStore(ctx, dir, d38HopEnv(hop, hostedAgentB), first, hostedAgentB); err != nil || ok || current.Assignee != hostedAgentA {
		t.Fatalf("B's hook claim of A's bead = (%+v, %v, %v), want lost naming %s", current, ok, err, hostedAgentA)
	}
	if _, ok, err := hookClaimWithBdStore(ctx, dir, d38HopEnv(hop, hostedAgentA), first, hostedAgentA); err != nil || !ok {
		t.Fatalf("A's re-claim = (%v, %v), want won", ok, err)
	}
	if _, ok, err := hookClaimWithBdStore(ctx, dir, d38HopEnv(hop, hostedAgentB), second, hostedAgentB); err != nil || !ok {
		t.Fatalf("B's hook claim of %s = (%v, %v), want won", second, ok, err)
	}
	for id, holder := range map[string]string{first: hostedAgentA, second: hostedAgentB} {
		if status, assignee := hop.Row(id); status != "in_progress" || assignee != holder {
			t.Fatalf("%s = %s/%q, want in_progress held by %s", id, status, assignee, holder)
		}
	}
}

// TestD38StampingHopGcBdVerbsServeTheSessionsOwnBead runs gc bd's hosted
// session verbs against the hop with the production deps: the session's claim
// keeps it as the holder, another agent's claim and heartbeat are refused, the
// holder's heartbeat passes, the holder's close lands forced and fenced while
// bd's own unforced close is refused under stamping, another agent's close is
// left to bd and refused, and a stale fence writes nothing.
func TestD38StampingHopGcBdVerbsServeTheSessionsOwnBead(t *testing.T) {
	bdPath := stampinghop.RequireStampingHopTools(t, os.Getenv("GC_TEST_BD_BIN"))
	hop := stampinghop.StartStampingHop(t, bdPath)
	dir := hop.ClientDir()
	if !scopeSelectsHTTPBackend(dir) {
		t.Fatal("the hop's client workspace is not an http scope")
	}
	verb := func(agent hostedSession, args ...string) (bdHostedSessionResult, string, string) {
		t.Helper()
		deps := bdHostedSessionDepsForScope(dir, bdPath, d38HopEnv(hop, agent.actor))
		deps.getenv = agent.getenv
		var stdout, stderr bytes.Buffer
		result := bdHostedSessionVerb(args, deps, &stdout, &stderr)
		return result, stdout.String(), stderr.String()
	}
	id := hop.Create("own bead")

	result, stdout, stderr := verb(hostedA, "update", id, "--claim", "--json")
	if !result.served || result.code != 0 {
		t.Fatalf("A's gc bd update --claim = %+v (stderr %q), want served", result, stderr)
	}
	var printed []beads.Bead
	if err := json.Unmarshal([]byte(stdout), &printed); err != nil || len(printed) != 1 || printed[0].Assignee != hostedAgentA {
		t.Fatalf("A's claim printed %q (%v), want the row held by %s", stdout, err, hostedAgentA)
	}
	if result, _, stderr := verb(hostedB, "update", id, "--claim"); !result.served || result.code != 1 || !strings.Contains(stderr, hostedAgentA) {
		t.Fatalf("B's claim of A's bead = %+v (stderr %q), want exit 1 naming %s", result, stderr, hostedAgentA)
	}
	if status, assignee := hop.Row(id); status != "in_progress" || assignee != hostedAgentA {
		t.Fatalf("%s = %s/%q, want in_progress held by %s", id, status, assignee, hostedAgentA)
	}

	if result, _, stderr := verb(hostedA, "heartbeat", id); !result.served || result.code != 0 {
		t.Fatalf("A's heartbeat = %+v (stderr %q), want 0", result, stderr)
	}
	if result, _, _ := verb(hostedB, "heartbeat", id); !result.served || result.code != 1 {
		t.Fatalf("B's heartbeat of A's bead = %+v, want 1", result)
	}
	// The control: bd's own heartbeat is fenced on the stamped actor.
	if _, _, code := hop.Bd(hostedAgentA, "heartbeat", id); code == 0 {
		t.Fatal("bd's own heartbeat of A's bead passed under stamping; the hop is not stamping it")
	}

	// Another agent's close goes to bd as typed and is refused there.
	result, _, _ = verb(hostedB, "close", id)
	if result.served || !reflect.DeepEqual(result.args, []string{"close", id}) {
		t.Fatalf("B's close = %+v, want it left to bd as typed", result)
	}
	if _, _, code := hop.Bd(hostedAgentB, result.args...); code == 0 {
		t.Fatal("B's unforced close of A's bead landed")
	}
	// The control: A's own unforced close is refused under stamping too.
	if _, _, code := hop.Bd(hostedAgentA, "close", id); code == 0 {
		t.Fatal("bd's own unforced close of A's bead passed under stamping; the hop is not stamping it")
	}
	if status, _ := hop.Row(id); status != "in_progress" {
		t.Fatalf("%s = %s after the refused closes, want in_progress", id, status)
	}

	// A stale fence writes nothing: the row moves after gc read it.
	result, _, stderr = verb(hostedA, "close", id, "--reason", "Done: shipped")
	if result.served || len(result.args) < 3 || result.args[1] != "--force" || !strings.HasPrefix(result.args[2], "--if-revision=") {
		t.Fatalf("A's close = %+v (stderr %q), want the forced, fenced own close", result, stderr)
	}
	if _, errOut, code := hop.Bd("", "update", id, "--notes", "moved under the close"); code != 0 {
		t.Fatalf("moving %s: exit %d: %s", id, code, errOut)
	}
	if _, _, code := hop.Bd(hostedAgentA, result.args...); code != 13 {
		t.Fatalf("stale fenced close exit = %d, want 13", code)
	}
	if status, _ := hop.Row(id); status != "in_progress" {
		t.Fatalf("%s = %s after the stale close, want in_progress", id, status)
	}

	// A current fence lands.
	result, _, stderr = verb(hostedA, "close", id, "--reason", "Done: shipped")
	if result.served || len(result.args) < 3 || result.args[1] != "--force" {
		t.Fatalf("A's close = %+v (stderr %q), want the forced, fenced own close", result, stderr)
	}
	if _, errOut, code := hop.Bd(hostedAgentA, result.args...); code != 0 {
		t.Fatalf("A's fenced close: exit %d: %s", code, errOut)
	}
	if status, assignee := hop.Row(id); status != "closed" || assignee != hostedAgentA {
		t.Fatalf("%s = %s/%q, want closed with holder %s", id, status, assignee, hostedAgentA)
	}

	// bd's other server claims never reach the hop for a session.
	next := hop.Create("next")
	for _, args := range [][]string{{"ready", "--claim"}, {"close", next, "--claim-next"}, {"done", next}, {"--json", "close", next}} {
		if result, _, stderr := verb(hostedA, args...); !result.served || result.code != 1 {
			t.Fatalf("%v = %+v (stderr %q), want refused", args, result, stderr)
		}
	}
	if status, assignee := hop.Row(next); status != "open" || assignee != "" {
		t.Fatalf("%s = %s/%q after the refusals, want open and unassigned", next, status, assignee)
	}
}

// TestD38StampingHopSessionClosesItsOwnGuardedClaim is the #10101 item 1
// pre-release check on the wire: through a hop that stamps the top-level
// actor with the token's subject and forwards patch.assignee untouched (the
// gateway's StampOn, beads-team-server internal/v0gw/stamp.go), a session
// claims with `gc hook --claim` and closes its own bead with `gc bd close`.
// The claim write reaches bd serve attributed to the subject with the session
// in patch.assignee; the close lands, keeps the session as the holder, and is
// attributed to the subject too.
func TestD38StampingHopSessionClosesItsOwnGuardedClaim(t *testing.T) {
	bdPath := stampinghop.RequireStampingHopTools(t, os.Getenv("GC_TEST_BD_BIN"))
	hop := stampinghop.StartStampingHop(t, bdPath)
	dir := hop.ClientDir()
	id := hop.Create("own close")
	before := len(hop.Writes())

	claimed, ok, err := hookClaimWithBdStore(context.Background(), dir, d38HopEnv(hop, hostedAgentA), id, hostedAgentA)
	if err != nil || !ok || claimed.Assignee != hostedAgentA {
		t.Fatalf("A's hook claim of %s = (%+v, %v, %v), want won by %s", id, claimed, ok, err, hostedAgentA)
	}
	var claimWrites int
	for _, w := range hop.Writes()[before:] {
		assignee, carried := w.PatchAssignee()
		if !carried {
			continue
		}
		claimWrites++
		if assignee != hostedAgentA || w.Member("actor") != stampinghop.StampingHopSubject {
			t.Fatalf("claim write %s reached bd serve as actor=%q patch.assignee=%q, want actor=%s patch.assignee=%s",
				w.Route, w.Member("actor"), assignee, stampinghop.StampingHopSubject, hostedAgentA)
		}
	}
	if claimWrites == 0 {
		t.Fatalf("no write carried patch.assignee to bd serve; writes: %+v", hop.Writes()[before:])
	}

	deps := bdHostedSessionDepsForScope(dir, bdPath, d38HopEnv(hop, hostedAgentA))
	deps.getenv = hostedA.getenv
	var stdout, stderr bytes.Buffer
	result := bdHostedSessionVerb([]string{"close", id, "--reason", "Done: shipped"}, deps, &stdout, &stderr)
	if result.served || len(result.args) < 3 || result.args[1] != "--force" || !strings.HasPrefix(result.args[2], "--if-revision=") {
		t.Fatalf("A's close = %+v (stderr %q), want the forced, fenced own close", result, stderr.String())
	}
	beforeClose := len(hop.Writes())
	if _, errOut, code := hop.Bd(hostedAgentA, result.args...); code != 0 {
		t.Fatalf("A's own close: exit %d: %s", code, errOut)
	}
	if status, assignee := hop.Row(id); status != "closed" || assignee != hostedAgentA {
		t.Fatalf("%s = %s/%q, want closed with holder %s", id, status, assignee, hostedAgentA)
	}
	closeWrites := hop.Writes()[beforeClose:]
	if len(closeWrites) == 0 {
		t.Fatal("the close sent no stamped write")
	}
	for _, w := range closeWrites {
		if w.Member("actor") != stampinghop.StampingHopSubject {
			t.Fatalf("close write %s reached bd serve as actor=%q, want %s", w.Route, w.Member("actor"), stampinghop.StampingHopSubject)
		}
	}
}

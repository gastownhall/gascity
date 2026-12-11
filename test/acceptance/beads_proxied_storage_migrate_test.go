//go:build acceptance_a

// PHASE3 P3-22: `gc storage migrate` on a default (proxied) city whose work
// store holds a dependency edge the migration moves, run with the pinned bd.
//
// The migration's maintenance window forces the proxied-native lane on for
// the work store's opens, because the copy reads every edge's payload and the
// bd CLI lane cannot answer that read. With a bd from beads v1.4.0 on the
// proxy's data port serves only bd's BDPROXY1 handshake: the lane used to
// plain-dial it, declined (data_auth_required), fell to the bd CLI lane, and
// the migration refused the city on its first edge. The lane now opens that
// proxy through the linked library's own proxied arm (P3-20), so the city
// migrates.

package acceptance_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	helpers "github.com/gastownhall/gascity/test/acceptance/helpers"
)

// proxiedMigrateSplitTOML assigns every infrastructure class to a SQLite
// binding, the shape `gc storage migrate --from-work` moves a city into.
const proxiedMigrateSplitTOML = `
[storage.classes]
work = "work"
graph = "infra"
sessions = "infra"
messaging = "infra"
orders = "infra"
nudges = "infra"

[storage.bindings.infra]
provider = "sqlite-beads"
path = ".gc/store"
`

func TestStorageMigrateMovesAProxiedCityWithDependencyEdges(t *testing.T) {
	bdPath, doltPath := requireProxiedTooling(t)
	env, _ := proxiedEnvWithBD(t, bdPath, doltPath)
	city := helpers.NewCity(t, env)
	cityRoot := city.Dir
	t.Cleanup(func() {
		helpers.RunGC(env, cityRoot, "stop", cityRoot) //nolint:errcheck // best effort
		if leaked := waitForNoDoltProcesses(t, cityRoot, 20*time.Second); len(leaked) > 0 {
			t.Errorf("processes outlived the migrate city:\n%s", strings.Join(leaked, "\n"))
		}
	})
	city.InitNoStartSingleStore("claude")
	assertProxiedScope(t, env, cityRoot, "the migrate city")

	create := func(beadType, title string) string {
		t.Helper()
		out, err := city.GCStdout("bd", "create", "--json", "--type", beadType, title)
		if err != nil {
			t.Fatalf("gc bd create --type %s: %v\n%s", beadType, err, out)
		}
		payload := strings.TrimSpace(out)
		if i := strings.Index(payload, "{"); i >= 0 {
			payload = payload[i:]
		}
		var created struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(payload), &created); err != nil || created.ID == "" {
			t.Fatalf("decode gc bd create --json: %v\n%s", err, out)
		}
		return created.ID
	}
	from := create("session", "a session that waits on another")
	to := create("session", "the session it waits on")
	create("task", "an ordinary work bead")
	if out, err := city.GC("bd", "dep", "add", from, to, "--type", "blocks"); err != nil {
		t.Fatalf("gc bd dep add %s %s: %v\n%s", from, to, err, out)
	}

	// The proof the lane needs the handshake: with bd 1.4 the proxy's data
	// port answers nothing to a client that sends no BDPROXY1 hello.
	if proxiedDataPortBdOnly(t, proxiedScopeProxyRoot(t, cityRoot), "the migrate city") {
		t.Log("the migrate city's proxy serves its data port to bd's BDPROXY1 handshake alone")
	}

	if out, err := city.GC("stop", cityRoot); err != nil {
		t.Logf("gc stop before the migration: %v\n%s", err, out)
	}
	city.AppendToConfig(proxiedMigrateSplitTOML)
	out, err := city.GC("storage", "migrate", "--from-work", "--fleet-stopped")
	if err != nil {
		t.Fatalf("gc storage migrate --from-work --fleet-stopped refused a proxied city with a dependency edge: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Migrated.") {
		t.Fatalf("gc storage migrate succeeded without saying it migrated:\n%s", out)
	}
	t.Logf("gc storage migrate:\n%s", out)
}

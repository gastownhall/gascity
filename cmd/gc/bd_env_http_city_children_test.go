package main

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/orders"
)

// #10101 item 5: a Dolt city with a connected (http) rig. The core
// order-tracking-sweep order is city-scoped and runs `gc order sweep-tracking`,
// which lists every rig's order-tracking beads; the gc it spawns re-projects
// the rig's http env from its own environment, where FilterInherited has
// stripped the ladder, so bd answered 401 ("listing order-tracking rig
// \"rig1\": bd list: ... answered 401 unauthenticated"). Every city-scoped
// controller child of a city with an http scope carries the ladder, as
// sessions already do.

// sweepTrackingOrder is the shape of the core order-tracking-sweep order.
func sweepTrackingOrder() orders.Order {
	return orders.Order{Name: "order-tracking-sweep", Exec: "gc order sweep-tracking --stale-after 10m --quiet --confirm"}
}

func mustCityOrderExecEnv(t *testing.T, city string, cfg *config.City) map[string]string {
	t.Helper()
	target := execStoreTarget{ScopeRoot: city, ScopeKind: "city", Prefix: "gc"}
	entries, err := orderExecEnvWithError(city, cfg, target, sweepTrackingOrder(), nil)
	if err != nil {
		t.Fatalf("orderExecEnvWithError() error = %v", err)
	}
	return envEntriesMap(entries)
}

// withoutHTTPLadder drops the ladder keys so two envs can be compared on
// everything else.
func withoutHTTPLadder(env map[string]string) map[string]string {
	out := make(map[string]string, len(env))
	for key, value := range env {
		out[key] = value
	}
	for _, key := range httpBackendCredentialEnvKeys {
		delete(out, key)
	}
	return out
}

func requireNoHTTPBearerInputs(t *testing.T, env map[string]string, what string) {
	t.Helper()
	for _, key := range []string{"BEADS_HTTP_TOKEN", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_HTTP_CA_FILE"} {
		if got, ok := env[key]; ok {
			t.Fatalf("%s: %s present (len %d) for a city with no http scope", what, key, len(got))
		}
	}
}

func TestCityOrderExecEnvOfDoltCityWithHTTPRigCarriesOperatorLadder(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	credsFile := setOperatorHTTPCredentialEnv(t)
	t.Setenv("GC_BEADS", "bd")
	city := t.TempDir()
	rig := filepath.Join(city, "rig1")
	writeHTTPScopeMetadata(t, rig)
	cfg := &config.City{Rigs: []config.Rig{{Name: "rig1", Path: rig, Prefix: "ri"}}}

	env := mustCityOrderExecEnv(t, city, cfg)
	requireOperatorHTTPCredentialEnv(t, env, credsFile)

	// The city's own (Dolt) projection is kept: only the ladder differs from
	// the same city without the http rig.
	plain := mustCityOrderExecEnv(t, city, &config.City{})
	if got, want := withoutHTTPLadder(env), withoutHTTPLadder(plain); !reflect.DeepEqual(got, want) {
		t.Fatalf("http rig changed the city order env beyond the ladder:\n got keys %v\nwant keys %v", redactedKeys(got), redactedKeys(want))
	}
}

// A city with no http scope is unchanged: its order env carries no http
// bearer input even when the operator exported one, and the projection is a
// no-op on any env map of such a city.
func TestCityOrderExecEnvOfDoltOnlyCityIsUnchanged(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	setOperatorHTTPCredentialEnv(t)
	t.Setenv("GC_BEADS", "bd")
	city := t.TempDir()
	rig := filepath.Join(city, "rig1")
	mustMkdirAll(t, filepath.Join(rig, ".beads"))
	cfg := &config.City{Rigs: []config.Rig{{Name: "rig1", Path: rig, Prefix: "ri"}}}

	env := mustCityOrderExecEnv(t, city, cfg)
	requireNoHTTPBearerInputs(t, env, "city order env")

	projected := make(map[string]string, len(env))
	for key, value := range env {
		projected[key] = value
	}
	projectCityHTTPCredentialEnv(projected, city, cfg)
	if !reflect.DeepEqual(projected, env) {
		t.Fatalf("projectCityHTTPCredentialEnv changed the env of a Dolt-only city")
	}
	empty := map[string]string{}
	projectCityHTTPCredentialEnv(empty, city, cfg)
	if len(empty) != 0 {
		t.Fatalf("projectCityHTTPCredentialEnv added %v to a Dolt-only city's env", redactedKeys(empty))
	}
}

// An explicit BEADS_CREDENTIALS_FILE already projected for the scope wins
// over the operator's http default.
func TestProjectCityHTTPCredentialEnvKeepsExplicitCredentialsFile(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	setOperatorHTTPCredentialEnv(t)
	city := t.TempDir()
	rig := filepath.Join(city, "rig1")
	writeHTTPScopeMetadata(t, rig)
	env := map[string]string{"BEADS_CREDENTIALS_FILE": "/srv/dolt/credentials", "GC_DOLT_PORT": "3307"}
	projectCityHTTPCredentialEnv(env, city, &config.City{Rigs: []config.Rig{{Name: "rig1", Path: rig}}})
	if got := env["BEADS_CREDENTIALS_FILE"]; got != "/srv/dolt/credentials" {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q, want the explicit value kept", got)
	}
	if got := env["GC_DOLT_PORT"]; got != "3307" {
		t.Fatalf("GC_DOLT_PORT = %q, want the Dolt env kept", got)
	}
	if env["BEADS_HTTP_TOKEN_COMMAND"] != testHTTPTokenCommand {
		t.Fatalf("BEADS_HTTP_TOKEN_COMMAND not projected")
	}
}

// Work queries, scale checks and pool hooks of a city-scoped agent (the
// issue's "wisps query") run under controllerQueryRuntimeEnv: a Dolt city
// with an http rig carries the ladder there too, and a Dolt-only city does
// not.
func TestControllerQueryRuntimeEnvOfDoltCityWithHTTPRigCarriesOperatorLadder(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	cityPath, _, cfg := newControllerProbeFixture(t)
	cfg.Agents = []config.Agent{{Name: "dog"}}

	plain, err := controllerQueryRuntimeEnv(cityPath, cfg, &cfg.Agents[0])
	if err != nil {
		t.Fatalf("controllerQueryRuntimeEnv() error = %v", err)
	}
	if len(plain) == 0 {
		t.Fatal("controllerQueryRuntimeEnv() returned no env for the managed Dolt city")
	}
	setOperatorHTTPCredentialEnv(t)
	plainExported, err := controllerQueryRuntimeEnv(cityPath, cfg, &cfg.Agents[0])
	if err != nil {
		t.Fatalf("controllerQueryRuntimeEnv() error = %v", err)
	}
	requireNoHTTPBearerInputs(t, plainExported, "controller query env")

	cloud := filepath.Join(cityPath, "cloud")
	writeHTTPScopeMetadata(t, cloud)
	cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "cloud", Path: cloud, Prefix: "cl"})
	env, err := controllerQueryRuntimeEnv(cityPath, cfg, &cfg.Agents[0])
	if err != nil {
		t.Fatalf("controllerQueryRuntimeEnv() error = %v", err)
	}
	if env["GC_DOLT_PORT"] != plain["GC_DOLT_PORT"] || env["GC_DOLT_PASSWORD"] != plain["GC_DOLT_PASSWORD"] {
		t.Fatalf("http rig changed the city's Dolt query env")
	}
	for _, key := range []string{"BEADS_HTTP_TOKEN", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_HTTP_CA_FILE"} {
		if env[key] == "" {
			t.Fatalf("%s missing from the city query env of a city with an http rig (keys %v)", key, redactedKeys(env))
		}
	}
}

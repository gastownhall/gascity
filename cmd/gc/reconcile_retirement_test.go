package main

import (
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
)

// legacyHoldCatalogIDs is legacyHoldCatalog's IDs, in order.
func legacyHoldCatalogIDs() []string {
	ids := make([]string, len(legacyHoldCatalog))
	for i, row := range legacyHoldCatalog {
		ids[i] = row.ID
	}
	return ids
}

// legacyHoldIDs is the IDs of holds, in order.
func legacyHoldIDs(holds []legacyHold) []string {
	var ids []string
	for _, h := range holds {
		ids = append(ids, h.ID)
	}
	return ids
}

// legacyHoldReasons is the Reasons of holds, in order.
func legacyHoldReasons(holds []legacyHold) []string {
	var out []string
	for _, h := range holds {
		out = append(out, h.Reason)
	}
	return out
}

// stubExecHandshakeLacking makes every exec handshake probe answer
// observe.v1 alone, lacking report-attachment, so no exec runtime is
// v2-ready. Not parallel-safe: it replaces probeExecHandshake.
func stubExecHandshakeLacking(t *testing.T) {
	t.Helper()
	saved := probeExecHandshake
	t.Cleanup(func() { probeExecHandshake = saved })
	probeExecHandshake = func(string, string, string) (runtime.ProtocolInfo, []string, error) {
		return runtime.ProtocolInfo{Capabilities: []string{runtime.ProtocolCapabilityObserveV1}}, []string{runtime.ProtocolCapabilityReportAttachment}, nil
	}
}

// TestLegacyHoldsNameTheirCatalogRow pins the typed hold inventory: one
// config per hold source returns exactly that source's hold, whose ID is a
// legacyHoldCatalog row, and v2DefaultFallbacks is the holds' Reasons, in
// order, so the unset-key fallback text is the inventory's. A hold-free
// config holds nothing. Not parallel: rows swap reconcilerModeLookupEnv and
// probeExecHandshake.
func TestLegacyHoldsNameTheirCatalogRow(t *testing.T) {
	catalog := legacyHoldCatalogIDs()
	seen := map[string]bool{}
	for _, id := range catalog {
		if seen[id] {
			t.Errorf("legacyHoldCatalog lists %s twice", id)
		}
		seen[id] = true
	}
	stubExecHandshakeLacking(t)
	script := writeRPPScript(t, "exit 2\n")
	sqliteBinding := config.StorageBindingConfig{Provider: config.StorageProviderSQLiteBeads, Path: config.DefaultSQLiteStoragePath}
	for _, tc := range []struct {
		name string
		cfg  func(*config.City)
		env  map[string]string
		want []string // hold IDs, in order
	}{
		{name: "hold-free", want: nil},
		{name: "depends_on", cfg: func(c *config.City) { c.Agents = []config.Agent{{Name: "worker", DependsOn: []string{"db"}}} }, want: []string{"PAR-DEP"}},
		{name: "max_session_age", cfg: func(c *config.City) { c.Agents = []config.Agent{{Name: "worker", MaxSessionAge: "5h"}} }, want: []string{"PAR-AGE"}},
		{name: "chat idle_timeout", cfg: func(c *config.City) { c.ChatSessions.IdleTimeout = "30m" }, want: []string{"PAR-CHAT"}},
		{name: "k8s", cfg: func(c *config.City) { c.Session.Provider = "k8s" }, want: []string{"PAR-K8S"}},
		{name: "hybrid", cfg: func(c *config.City) { c.Session.Provider = "hybrid" }, want: []string{"PAR-K8S"}},
		{name: "GC_SESSION=k8s over tmux", cfg: func(c *config.City) { c.Session.Provider = "tmux" }, env: map[string]string{"GC_SESSION": "k8s"}, want: []string{"PAR-K8S"}},
		{name: "herdr", cfg: func(c *config.City) { c.Session.Provider = "herdr" }, want: []string{"PAR-HERDR"}},
		{name: "t3bridge", cfg: func(c *config.City) { c.Session.Provider = "t3bridge" }, want: []string{"PAR-T3"}},
		{name: "legacy t3bridge exec script", cfg: func(c *config.City) { c.Session.Provider = "exec:/opt/bin/gc-session-t3" }, want: []string{"PAR-T3"}},
		{name: "ssh", cfg: func(c *config.City) { c.Session.Provider = "ssh:ops@box:22" }, want: []string{"PAR-SSH"}},
		{name: "exec runtime not v2-ready", cfg: func(c *config.City) { c.Session.Provider = "exec:" + script }, want: []string{"EXEC-READY"}},
		{name: "exec runtime name with whitespace", cfg: func(c *config.City) { c.Session.Provider = " exec:" + script }, want: []string{"EXEC-READY"}},
		{name: "conditional writes off in config", cfg: func(c *config.City) { c.Beads.ConditionalWrites = "off" }, want: []string{"CW-OFF"}},
		{name: "conditional writes off in env", env: map[string]string{"GC_BEADS_CONDITIONAL_WRITES": "off"}, want: []string{"CW-OFF"}},
		{name: "no [storage]", cfg: func(c *config.City) { c.Storage = nil }, want: []string{"STORE-SPLIT"}},
		{name: "graph on the work binding", cfg: func(c *config.City) { c.Storage.Classes.Graph = config.StorageWorkBinding }, want: []string{"STORE-SPLIT"}},
		{name: "sessions and graph on two non-sqlite bindings", cfg: func(c *config.City) {
			c.Storage.Bindings["a"] = config.StorageBindingConfig{Provider: config.StorageProviderBeadsWorkspace, ConfigRef: "a"}
			c.Storage.Bindings["b"] = config.StorageBindingConfig{Provider: config.StorageProviderBeadsWorkspace, ConfigRef: "b"}
			c.Storage.Classes.Sessions, c.Storage.Classes.Graph = "a", "b"
		}, want: []string{"STORE-SPLIT", "STORE-SPLIT"}},
		{name: "undefined binding", cfg: func(c *config.City) {
			c.Storage.Bindings = map[string]config.StorageBindingConfig{"other": sqliteBinding}
		}, want: []string{"STORE-SPLIT"}},
		{name: "every source at once", cfg: func(c *config.City) {
			c.Agents = []config.Agent{{Name: "worker", DependsOn: []string{"db"}, MaxSessionAge: "5h"}}
			c.ChatSessions.IdleTimeout = "30m"
			c.Session.Provider = "herdr"
			c.Beads.ConditionalWrites = "off"
			c.Storage = nil
		}, want: []string{"PAR-DEP", "PAR-AGE", "PAR-CHAT", "PAR-HERDR", "CW-OFF", "STORE-SPLIT"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := reconcilerModeLookupEnv
			t.Cleanup(func() { reconcilerModeLookupEnv = original })
			reconcilerModeLookupEnv = envOf(tc.env)
			cfg := v2DefaultCity(tc.cfg)
			holds := legacyHolds(cfg, "", reconcilerModeLookupEnv)
			if got := legacyHoldIDs(holds); !slices.Equal(got, tc.want) {
				t.Fatalf("legacyHolds IDs = %q, want %q (holds %+v)", got, tc.want, holds)
			}
			for _, h := range holds {
				if !slices.Contains(catalog, h.ID) || h.Reason == "" {
					t.Errorf("hold %+v: want a legacyHoldCatalog ID and a reason", h)
				}
			}
			if got, want := v2DefaultFallbacks(cfg, "", reconcilerModeLookupEnv), legacyHoldReasons(holds); !slices.Equal(got, want) {
				t.Errorf("v2DefaultFallbacks = %q, want the holds' reasons %q", got, want)
			}
		})
	}
}

// TestLegacyHoldOfLatchRefusal pins how a latch refusal maps to its hold: a
// parity PR is the ID, a Fix (an exec runtime the operator repairs) is
// EXEC-READY, and neither (a runtime no parity slice covers yet) is
// RUNTIME-UNSUPPORTED, every one a legacyHoldCatalog row carrying the
// refusal's own text.
func TestLegacyHoldOfLatchRefusal(t *testing.T) {
	catalog := legacyHoldCatalogIDs()
	future := runtimeRegistry.Clone()
	nop := func(string, config.SessionConfig, string, string) (runtime.Provider, error) {
		return runtime.NewFake(), nil
	}
	if err := future.Register("nomad", nop); err != nil {
		t.Fatal(err)
	}
	cfg := v2City(func(c *config.City) { c.Session.Provider = "nomad" })
	nomad, ok := v2SessionRuntimeRefusal(cfg, "", future, "nomad", "nomad")
	if !ok {
		t.Fatal("a registry that resolves nomad admitted it, want refused")
	}
	for _, tc := range []struct {
		name    string
		refusal latchRefusal
		want    string
	}{
		{"parity PR", latchRefusal{Feature: "max-age restarts", Config: "agent max_session_age on a", ParityPR: "PAR-AGE"}, "PAR-AGE"},
		{"fix", latchRefusal{Feature: "the exec session runtime x", Config: `[session] provider = "exec:x"`, Fix: "declare report-attachment"}, "EXEC-READY"},
		{"unlisted registered runtime", nomad, "RUNTIME-UNSUPPORTED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := legacyHoldOfLatchRefusal(tc.refusal)
			if h.ID != tc.want || h.Reason != tc.refusal.String() {
				t.Errorf("hold = %+v, want ID %s with reason %q", h, tc.want, tc.refusal.String())
			}
			if !slices.Contains(catalog, h.ID) {
				t.Errorf("hold ID %s is not a legacyHoldCatalog row %q", h.ID, catalog)
			}
		})
	}
	for _, tc := range v2RefusalCases {
		for _, r := range v2LatchRefusals(v2City(tc.cfg), "", nil) {
			if h := legacyHoldOfLatchRefusal(r); !slices.Contains(catalog, h.ID) {
				t.Errorf("%s: hold ID %s is not a legacyHoldCatalog row", tc.name, h.ID)
			}
		}
	}
}

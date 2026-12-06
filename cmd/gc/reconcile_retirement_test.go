package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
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

// TestUnsetKeyFallbackTextIsUnchangedByHolds pins the unset-key fallback's
// operator text, byte for byte, as it read before the holds became typed:
// each reason v2DefaultFallbacks gives for the configs
// TestResolveReconcilerModeTable exercises, and the doctor message, fix and
// boot line that carry them. Kills a hold whose Reason rewrites the text an
// unset-key city has always logged.
func TestUnsetKeyFallbackTextIsUnchangedByHolds(t *testing.T) {
	const (
		cwOff      = `[beads] conditional_writes = "off" turns conditional writes off, and v2 needs them`
		workSplit  = `the sessions and graph class stores are on the "work" binding, and v2 needs them on a sqlite-beads binding: moving them there is a storage migration (configure [storage], then run gc storage migrate --from-work)`
		dependsOn  = `agent depends_on on worker (dependency-gated wakes and floors) is not available under v2 until PAR-DEP`
		chatIdle   = `[chat_sessions] idle_timeout (chat auto-suspend) is not available under v2 until PAR-CHAT`
		fallbackFx = `to run v2, remove or change the settings named; or set session_reconciler = "legacy" to keep legacy and silence this warning`
	)
	for _, tc := range []struct {
		name string
		cfg  *config.City
		env  map[string]string
		want []string
	}{
		{name: "clean", cfg: v2DefaultCity(nil)},
		{name: "conditional_writes off", cfg: v2DefaultCity(func(c *config.City) { c.Beads.ConditionalWrites = "off" }), want: []string{cwOff}},
		{name: "env override off", cfg: v2DefaultCity(nil), env: map[string]string{"GC_BEADS_CONDITIONAL_WRITES": "off"}, want: []string{`GC_BEADS_CONDITIONAL_WRITES=off turns conditional writes off, and v2 needs them`}},
		{name: "no [storage]", cfg: &config.City{}, want: []string{workSplit}},
		{name: "graph on the work binding", cfg: v2DefaultCity(func(c *config.City) { c.Storage.Classes.Graph = config.StorageWorkBinding }), want: []string{
			`the graph class store is on the "work" binding, and v2 needs it on a sqlite-beads binding: moving it there is a storage migration (configure [storage], then run gc storage migrate --from-work)`,
		}},
		{name: "unclassified binding", cfg: v2DefaultCity(func(c *config.City) {
			c.Storage.Bindings["infra"] = config.StorageBindingConfig{Provider: config.StorageProviderBeadsWorkspace, ConfigRef: "infra"}
		}), want: []string{`the sessions and graph class stores are on binding "infra" (provider "beads-workspace"), and v2 needs them on a sqlite-beads binding`}},
		{name: "undefined binding", cfg: v2DefaultCity(func(c *config.City) { delete(c.Storage.Bindings, "infra") }), want: []string{
			`the sessions and graph class stores are on binding "infra", which [storage.bindings] does not define, and v2 needs them on a sqlite-beads binding`,
		}},
		{name: "GC_SESSION herdr", cfg: v2DefaultCity(nil), env: map[string]string{"GC_SESSION": "herdr"}, want: []string{
			`[session] provider = "herdr" (the herdr session runtime) is not available under v2 until PAR-HERDR`,
		}},
		{name: "every reason at once", cfg: &config.City{
			Beads:        config.BeadsConfig{ConditionalWrites: "off"},
			Agents:       []config.Agent{{Name: "worker", DependsOn: []string{"db"}}},
			ChatSessions: config.ChatSessionsConfig{IdleTimeout: "1h"},
		}, want: []string{dependsOn, chatIdle, cwOff, workSplit}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := envOf(tc.env)
			if got := v2DefaultFallbacks(tc.cfg, "", env); !slices.Equal(got, tc.want) {
				t.Fatalf("v2DefaultFallbacks =\n%q\nwant\n%q", got, tc.want)
			}
			if len(tc.want) == 0 {
				return
			}
			if res, err := resolveReconcilerMode(tc.cfg, "", env); err != nil || res.Reason != reconcilerFallbackLegacy || !slices.Equal(res.Fallbacks, tc.want) {
				t.Fatalf("resolve = %+v, %v; want the fallback with exactly these reasons", res, err)
			}
			message := "session reconciler: legacy (default fallback: session_reconciler is unset and v2 is not available: " + strings.Join(tc.want, "; ") + ")"
			r := newSessionReconcilerDoctorCheck(tc.cfg, env).Run(&doctor.CheckContext{})
			if r.Status != doctor.StatusWarning || r.Message != message || r.FixHint != fallbackFx {
				t.Errorf("doctor = %v %q fix %q, want WARN %q fix %q", r.Status, r.Message, r.FixHint, message, fallbackFx)
			}
			var boot bytes.Buffer
			w, err := newControllerWiringLoggingTo(tc.cfg, "", env, io.Discard, &boot)
			if err != nil || w.mode != reconcilerLegacy {
				t.Fatalf("wiring = %+v, %v; want legacy", w, err)
			}
			if got, want := boot.String(), "warning: "+message+"; "+fallbackFx+"\n"; got != want {
				t.Errorf("boot log =\n%q\nwant\n%q", got, want)
			}
		})
	}
}

// wantLegacyPinFixHint is the fix doctor gives a hold-free legacy pin or
// alias.
const wantLegacyPinFixHint = `remove session_reconciler (v2 is the default) or set session_reconciler = "v2"`

// TestDoctorWarnsOnLegacyPinWithNoHold pins the deprecation of a voluntary
// legacy pin: a city pinned to "legacy" that nothing in its config needs
// legacy for (tmux, conditional writes on, sessions and graph on a
// sqlite-beads binding, no depends_on, max_session_age or chat idle_timeout)
// warns that legacy is deprecated, with the fix to drop the pin. A setting v2
// ignores (session_circuit_breaker) is not a hold, so it still warns.
func TestDoctorWarnsOnLegacyPinWithNoHold(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  func(*config.City)
	}{
		{name: "hold-free pin"},
		{name: "hold-free pin with an ignored setting", cfg: func(c *config.City) { c.Daemon.SessionCircuitBreaker = true }},
		{name: "hold-free pin on tmux", cfg: func(c *config.City) { c.Session.Provider = "tmux"; c.Beads.ConditionalWrites = "require" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := v2DefaultCity(func(c *config.City) {
				c.Daemon.SessionReconciler = config.SessionReconcilerLegacy
				if tc.cfg != nil {
					tc.cfg(c)
				}
			})
			if holds := legacyHolds(cfg, "", noEnv); len(holds) != 0 {
				t.Fatalf("fixture holds %+v, want hold-free", holds)
			}
			r := newSessionReconcilerDoctorCheck(cfg, noEnv).Run(&doctor.CheckContext{})
			want := "session reconciler: legacy (set by [daemon] session_reconciler); legacy is deprecated and will be removed, and nothing in this config needs it"
			if r.Status != doctor.StatusWarning || r.Message != want {
				t.Errorf("doctor = %v %q, want WARN %q", r.Status, r.Message, want)
			}
			if r.FixHint != wantLegacyPinFixHint {
				t.Errorf("fix hint = %q, want %q", r.FixHint, wantLegacyPinFixHint)
			}
			if len(r.Details) != 0 {
				t.Errorf("details = %q, want none: nothing holds legacy", r.Details)
			}
		})
	}
}

// TestDoctorAliasWithNoHoldHintsV2 pins the alias fix for a city nothing
// holds on legacy: each alias (off, auto, require) still warns that it is a
// deprecated alias for legacy, and the fix drops the key or names v2 rather
// than steering the operator into a silent "legacy" pin.
func TestDoctorAliasWithNoHoldHintsV2(t *testing.T) {
	for _, alias := range []string{"off", "auto", "require"} {
		t.Run(alias, func(t *testing.T) {
			cfg := v2DefaultCity(func(c *config.City) { c.Daemon.SessionReconciler = alias })
			r := newSessionReconcilerDoctorCheck(cfg, noEnv).Run(&doctor.CheckContext{})
			wantMsg := `[daemon] session_reconciler = "` + alias + `" is a deprecated alias for legacy; session reconciler: legacy (set by [daemon] session_reconciler)`
			if r.Status != doctor.StatusWarning || !strings.HasPrefix(r.Message, wantMsg) {
				t.Errorf("doctor = %v %q, want WARN starting %q", r.Status, r.Message, wantMsg)
			}
			if r.FixHint != wantLegacyPinFixHint {
				t.Errorf("fix hint = %q, want %q", r.FixHint, wantLegacyPinFixHint)
			}
		})
	}
}

// wantLegacyPinBootLine is the boot line for a legacy pin or alias that no
// legacy hold needs.
const wantLegacyPinBootLine = `warning: session reconciler: legacy (set by [daemon] session_reconciler) is deprecated and will be removed: nothing in this config needs it; remove session_reconciler or set it to "v2"` + "\n"

// TestBootWarnsOnLegacyPinWithNoHold pins the controller's boot log for a
// legacy resolution: a pin or alias that no hold needs logs the deprecation
// exactly once and still latches legacy; a held pin logs nothing; an unset
// key on a hold-free city latches v2 and logs no deprecation.
func TestBootWarnsOnLegacyPinWithNoHold(t *testing.T) {
	cases := []struct {
		name      string
		cfg       *config.City
		mode      reconcilerMode
		wantLines int
	}{
		{name: "legacy pin, no hold", cfg: v2DefaultCity(func(c *config.City) { c.Daemon.SessionReconciler = "legacy" }), mode: reconcilerLegacy, wantLines: 1},
		{name: "alias, no hold", cfg: v2DefaultCity(func(c *config.City) { c.Daemon.SessionReconciler = "auto" }), mode: reconcilerLegacy, wantLines: 1},
		{name: "legacy pin, held", cfg: &config.City{Daemon: config.DaemonConfig{SessionReconciler: "legacy"}}, mode: reconcilerLegacy},
		{name: "unset, no hold", cfg: v2DefaultCity(nil), mode: reconcilerV2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var boot bytes.Buffer
			w, err := newControllerWiringLoggingTo(tc.cfg, "", noEnv, io.Discard, &boot)
			if err != nil {
				t.Fatalf("wiring: %v", err)
			}
			if w.v2 != nil {
				t.Cleanup(w.v2.stop)
			}
			if w.mode != tc.mode {
				t.Errorf("latched mode = %v, want %v", w.mode, tc.mode)
			}
			log := boot.String()
			if got := strings.Count(log, "is deprecated and will be removed"); got != tc.wantLines {
				t.Errorf("boot log %q has %d deprecation lines, want %d", log, got, tc.wantLines)
			}
			if tc.wantLines == 1 && !strings.Contains(log, wantLegacyPinBootLine) {
				t.Errorf("boot log %q, want the line %q", log, wantLegacyPinBootLine)
			}
		})
	}
}

// TestExplicitLegacyModeReadRunsNoProbe guards keeping legacy holds out of
// the mode resolution: a CLI mode read (cityRunsV2, as gc hook and drain-ack
// make) on an explicit legacy exec city with no controller answers legacy
// without probing the exec script's handshake. The unset key on the same
// script does probe, so the counter is live.
func TestExplicitLegacyModeReadRunsNoProbe(t *testing.T) {
	savedMode, savedEnv := controllerLatchedReconcilerMode, reconcilerModeLookupEnv
	t.Cleanup(func() { controllerLatchedReconcilerMode, reconcilerModeLookupEnv = savedMode, savedEnv })
	controllerLatchedReconcilerMode = func(string, *config.City) (reconcilerMode, bool) { return reconcilerLegacy, false }
	reconcilerModeLookupEnv = noEnv
	probes := countProbes(t)
	script := writeRPPScript(t, `[ "$1" = protocol ] && { echo '{"version":0,"capabilities":["observe.v1"]}'; exit 0; }; exit 2
`)
	cityPath := t.TempDir()

	pinned := v2DefaultCity(func(c *config.City) {
		c.Session.Provider, c.Daemon.SessionReconciler = "exec:"+script, "legacy"
	})
	if cityRunsV2(cityPath, pinned) {
		t.Fatal("cityRunsV2(explicit legacy) = true, want false")
	}
	if n := probes.Load(); n != 0 {
		t.Fatalf("explicit legacy mode read probed the exec handshake %d times, want 0", n)
	}

	unset := v2DefaultCity(func(c *config.City) { c.Session.Provider = "exec:" + script })
	cityRunsV2(cityPath, unset)
	if probes.Load() == 0 {
		t.Fatal("unset-key mode read on an exec city probed nothing; the probe counter is not wired")
	}
}

// docSection is the body of doc's "## <heading>" section, up to the next
// level-2 heading.
func docSection(t *testing.T, doc, heading string) string {
	t.Helper()
	_, section, ok := strings.Cut(doc, "\n## "+heading+"\n")
	if !ok {
		t.Fatalf("engdocs/architecture/reconciler-v2.md has no %q section", "## "+heading)
	}
	if next := strings.Index(section, "\n## "); next >= 0 {
		section = section[:next]
	}
	return section
}

// docTableRows is each body row of the first Markdown table in section, as
// trimmed cells with backticks dropped.
func docTableRows(section string) [][]string {
	var rows [][]string
	inTable := false
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			if inTable {
				break
			}
			continue
		}
		if !inTable {
			inTable = true // the header row
			continue
		}
		if strings.HasPrefix(line, "|---") || strings.HasPrefix(line, "| ---") {
			continue
		}
		var cells []string
		for _, cell := range strings.Split(strings.Trim(line, "|"), "|") {
			cells = append(cells, strings.TrimSpace(strings.ReplaceAll(cell, "`", "")))
		}
		rows = append(rows, cells)
	}
	return rows
}

// TestReconcilerV2DocPinsLegacyRetirement pins the plan of record to the
// code: the "Legacy retirement" hold table lists legacyHoldCatalog's IDs in
// order (a parity slice deletes both rows together), the summary no longer
// calls v2 trace-only, the deleted keyed queue and router are not cited, and
// the doctor table splits a legacy pin by whether a hold needs it.
func TestReconcilerV2DocPinsLegacyRetirement(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "engdocs", "architecture", "reconciler-v2.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)

	var holdIDs []string
	for _, row := range docTableRows(docSection(t, doc, "Legacy retirement")) {
		holdIDs = append(holdIDs, row[0])
	}
	if want := legacyHoldCatalogIDs(); !slices.Equal(holdIDs, want) {
		t.Errorf("Legacy retirement hold table IDs = %q, want legacyHoldCatalog's %q", holdIDs, want)
	}

	if summary := docSection(t, doc, "Summary"); strings.Contains(strings.ToLower(summary), "trace-only") {
		t.Errorf("## Summary still says trace-only:\n%s", summary)
	}
	for _, stale := range []string{"internal/workqueue", "reconcile_router.go"} {
		if strings.Contains(doc, stale) {
			t.Errorf("the doc cites %s, which no longer exists", stale)
		}
	}

	_, doctorTable, ok := strings.Cut(doc, "has a `daemon-session-reconciler` check")
	if !ok {
		t.Fatal("the doc has no daemon-session-reconciler doctor table")
	}
	var heldOK, unheldWarn bool
	for _, row := range docTableRows(doctorTable) {
		if len(row) < 2 || !strings.HasPrefix(row[0], "legacy") {
			continue
		}
		switch {
		case strings.Contains(row[0], "no hold") && strings.HasPrefix(row[1], "WARN") && strings.Contains(row[1], "deprecated"):
			unheldWarn = true
		case strings.Contains(row[0], "hold") && strings.HasPrefix(row[1], "OK"):
			heldOK = true
		}
	}
	if !heldOK || !unheldWarn {
		t.Errorf("doctor table legacy rows: with a hold OK = %v, no hold WARN deprecated = %v; want both", heldOK, unheldWarn)
	}
}

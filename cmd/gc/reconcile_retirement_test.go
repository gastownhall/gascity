package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
)

// catalogRowIDs is legacyHoldCatalog's IDs, in order.
func catalogRowIDs() []string {
	ids := make([]string, len(legacyHoldCatalog))
	for i, row := range legacyHoldCatalog {
		ids[i] = row.ID
	}
	return ids
}

// holdIDs is holds' IDs, in order.
func holdIDs(holds []legacyHold) []string {
	ids := make([]string, len(holds))
	for i, h := range holds {
		ids[i] = h.ID
	}
	return ids
}

// TestLegacyHoldsNameTheirCatalogRow pins the hold inventory (S1 of the
// legacy retirement plan): one config per hold source names exactly that
// source's hold, whose ID is a legacyHoldCatalog row, and every hold's
// Reason is the line v2DefaultFallbacks prints for the same config, so the
// inventory types the reasons without changing their text. Not parallel: the
// env rows swap reconcilerModeLookupEnv.
func TestLegacyHoldsNameTheirCatalogRow(t *testing.T) {
	catalogIDs := catalogRowIDs()
	gapped := writeRPPScript(t, `[ "$1" = protocol ] && { echo '{"version":0,"capabilities":["observe.v1"]}'; exit 0; }; exit 2
`)
	for _, tc := range []struct {
		name string
		cfg  func(*config.City)
		env  map[string]string
		want []string
	}{
		{"agent depends_on", func(c *config.City) { c.Agents = []config.Agent{{Name: "worker", DependsOn: []string{"db"}}} }, nil, []string{"PAR-DEP"}},
		{"agent max_session_age", func(c *config.City) { c.Agents = []config.Agent{{Name: "a", MaxSessionAge: "5h"}} }, nil, []string{"PAR-AGE"}},
		{"chat idle_timeout", func(c *config.City) { c.ChatSessions.IdleTimeout = "30m" }, nil, []string{"PAR-CHAT"}},
		{"provider k8s", func(c *config.City) { c.Session.Provider = "k8s" }, nil, []string{"PAR-K8S"}},
		{"provider hybrid", func(c *config.City) { c.Session.Provider = "hybrid" }, nil, []string{"PAR-K8S"}},
		{"provider herdr", func(c *config.City) { c.Session.Provider = " herdr " }, nil, []string{"PAR-HERDR"}},
		{"provider t3bridge", func(c *config.City) { c.Session.Provider = "t3bridge" }, nil, []string{"PAR-T3"}},
		{"legacy t3bridge exec script", func(c *config.City) { c.Session.Provider = "exec:/opt/bin/gc-session-t3" }, nil, []string{"PAR-T3"}},
		{"provider ssh", func(c *config.City) { c.Session.Provider = "ssh:ops@box:22" }, nil, []string{"PAR-SSH"}},
		{"GC_SESSION=k8s over tmux", nil, map[string]string{"GC_SESSION": "k8s"}, []string{"PAR-K8S"}},
		{"exec runtime not v2-ready", func(c *config.City) { c.Session.Provider = "exec:" + gapped }, nil, []string{"EXEC-READY"}},
		{"exec runtime with surrounding whitespace", func(c *config.City) { c.Session.Provider = " exec:" + gapped }, nil, []string{"EXEC-READY"}},
		{"conditional writes off in config", func(c *config.City) { c.Beads.ConditionalWrites = "off" }, nil, []string{"CW-OFF"}},
		{"conditional writes off in env", nil, map[string]string{"GC_BEADS_CONDITIONAL_WRITES": "off"}, []string{"CW-OFF"}},
		{"no [storage]", func(c *config.City) { c.Storage = nil }, nil, []string{"STORE-SPLIT"}},
		{"sessions on sqlite-beads, graph on work", func(c *config.City) { c.Storage.Classes.Graph = config.StorageWorkBinding }, nil, []string{"STORE-SPLIT"}},
		{"sessions and graph on two non-sqlite bindings", func(c *config.City) {
			c.Storage.Classes.Sessions = "left"
			c.Storage.Bindings["left"] = config.StorageBindingConfig{Provider: config.StorageProviderBeadsWorkspace, ConfigRef: "left"}
			c.Storage.Classes.Graph = "right"
			c.Storage.Bindings["right"] = config.StorageBindingConfig{Provider: config.StorageProviderBeadsWorkspace, ConfigRef: "right"}
		}, nil, []string{"STORE-SPLIT", "STORE-SPLIT"}},
		{"undefined binding", func(c *config.City) { delete(c.Storage.Bindings, "infra") }, nil, []string{"STORE-SPLIT"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lookup func(string) (string, bool)
			if tc.env != nil {
				saved := reconcilerModeLookupEnv
				reconcilerModeLookupEnv = envOf(tc.env)
				t.Cleanup(func() { reconcilerModeLookupEnv = saved })
				lookup = reconcilerModeLookupEnv
			}
			// Every row but the store ones keeps the classes v2 admits, so
			// the row names its source alone.
			cfg := v2DefaultCity(tc.cfg)
			holds := legacyHolds(cfg, "", lookup)
			if got := holdIDs(holds); !slices.Equal(got, tc.want) {
				t.Fatalf("legacyHolds = %v (%+v), want %v", got, holds, tc.want)
			}
			fallbacks := v2DefaultFallbacks(cfg, "", lookup)
			if len(fallbacks) != len(holds) {
				t.Fatalf("v2DefaultFallbacks = %q, want one line per hold (%+v)", fallbacks, holds)
			}
			for i, h := range holds {
				if h.Reason != fallbacks[i] {
					t.Errorf("hold %s reason = %q, want v2DefaultFallbacks[%d] = %q", h.ID, h.Reason, i, fallbacks[i])
				}
				if !slices.Contains(catalogIDs, h.ID) {
					t.Errorf("hold ID %q is not a legacyHoldCatalog row", h.ID)
				}
			}
		})
	}
	// A city v2 can run holds nothing.
	if got := legacyHolds(v2DefaultCity(nil), "", noEnv); got != nil {
		t.Errorf("legacyHolds(v2-ready city) = %+v, want nil", got)
	}
}

// TestLegacyHoldOfLatchRefusal pins the ID each latch refusal maps to: its
// parity PR; EXEC-READY for one whose fix is the operator's to apply (the
// exec handshake, the whitespace name); RUNTIME-UNSUPPORTED for a runtime no
// slice covers yet. Every ID is a catalog row.
func TestLegacyHoldOfLatchRefusal(t *testing.T) {
	catalogIDs := catalogRowIDs()
	for _, tc := range []struct {
		name string
		r    latchRefusal
		want string
	}{
		{"parity PR", latchRefusal{Feature: "max-age restarts", Config: "agent max_session_age on a", ParityPR: "PAR-AGE"}, "PAR-AGE"},
		{"exec handshake fix", latchRefusal{Feature: "the exec session runtime /x", Config: `[session] provider = "exec:/x"`, Fix: "its handshake does not declare observe.v1 or report-attachment"}, "EXEC-READY"},
		{"whitespace name fix", latchRefusal{Feature: "the exec session runtime /x", Config: `[session] provider = " exec:/x"`, Fix: "the name has surrounding whitespace"}, "EXEC-READY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := holdIDOfRefusal(tc.r)
			if got != tc.want || !slices.Contains(catalogIDs, got) {
				t.Fatalf("holdIDOfRefusal(%+v) = %q, want %q in the catalog", tc.r, got, tc.want)
			}
		})
	}
	// A runtime some registry resolves but the allowlist does not know is
	// held as unsupported, as TestV2LatchRuntimeAllowlist builds its own.
	future := runtimeRegistry.Clone()
	nop := func(string, config.SessionConfig, string, string) (runtime.Provider, error) {
		return runtime.NewFake(), nil
	}
	if err := future.Register("nomad", nop); err != nil {
		t.Fatal(err)
	}
	cfg := v2DefaultCity(func(c *config.City) { c.Session.Provider = "nomad" })
	r, ok := v2SessionRuntimeRefusal(cfg, "", future, v2SessionRuntimeRawName(cfg, nil), v2SessionRuntimeName(cfg, nil))
	if !ok || r.ParityPR != "" || r.Fix != "" {
		t.Fatalf("nomad refusal = %+v, %v; want one with no parity PR and no fix", r, ok)
	}
	if got := holdIDOfRefusal(r); got != "RUNTIME-UNSUPPORTED" || !slices.Contains(catalogIDs, got) {
		t.Fatalf("nomad hold ID = %q, want RUNTIME-UNSUPPORTED in the catalog", got)
	}
}

// TestDoctorListsLegacyHoldsUnderLegacy pins the doctor half of the S1
// inventory: the check reports each hold as a "legacy hold <ID>: <reason>"
// Detail — under a legacy pin (an otherwise healthy city), under a
// deprecated alias (on top of its warning), and for a refused explicit v2,
// whose error forces the legacy arm. Kills the retired "v2 would refuse:"
// dry-run spelling and a hold list that leaks into a running v2.
func TestDoctorListsLegacyHoldsUnderLegacy(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/packs/local/pack.toml"] = []byte("[pack]\nname = \"local\"\nschema = 2\n")
	fs.Files["/city/packs/local/agents/witness/agent.toml"] = []byte("max_session_age = \"5h\"\nscale_check = \"echo 2\"\n")
	for _, tc := range []struct {
		name    string
		setting string
		status  doctor.CheckStatus
		message string
		fix     string
	}{
		{"legacy pin", "legacy", doctor.StatusOK, "", ""},
		{"deprecated alias", "auto", doctor.StatusWarning, `session_reconciler = "auto" is a deprecated alias for legacy`, `set session_reconciler = "legacy"`},
		{"refused explicit v2", "v2", doctor.StatusError, "the controller refuses to start", `set session_reconciler = "legacy" to run the legacy reconciler`},
	} {
		fs.Files["/city/city.toml"] = []byte("[workspace]\nname = \"test\"\n\n[daemon]\nsession_reconciler = \"" + tc.setting + "\"\n\n[imports.local]\nsource = \"packs/local\"\n\n[chat_sessions]\nidle_timeout = \"1h\"\n")
		cfg, _, err := config.LoadWithIncludes(fs, "/city/city.toml")
		if err != nil {
			t.Fatalf("%s: LoadWithIncludes: %v", tc.name, err)
		}
		r := newSessionReconcilerDoctorCheck(cfg, nil).Run(&doctor.CheckContext{})
		if r.Status != tc.status {
			t.Errorf("%s: status = %v (%s), want %v", tc.name, r.Status, r.Message, tc.status)
		}
		if tc.message != "" && !strings.Contains(r.Message, tc.message) {
			t.Errorf("%s: message = %q, want one containing %q", tc.name, r.Message, tc.message)
		}
		if tc.fix != "" && r.FixHint != tc.fix {
			t.Errorf("%s: fix hint = %q, want %q", tc.name, r.FixHint, tc.fix)
		}
		details := strings.Join(r.Details, "\n")
		for _, want := range []string{
			"legacy hold PAR-AGE: agent max_session_age on local.witness",
			"legacy hold PAR-CHAT: [chat_sessions] idle_timeout",
			`legacy hold STORE-SPLIT: the sessions and graph class stores are on the "work" binding`,
		} {
			if !strings.Contains(details, want) {
				t.Errorf("%s: details = %q, want a line containing %q", tc.name, r.Details, want)
			}
		}
		if len(r.Details) != 3 || strings.Contains(details, "v2 would refuse:") || strings.Contains(details, "scale_check") {
			t.Errorf("%s: details = %q, want exactly the three holds, no dry-run lines, no scale_check", tc.name, r.Details)
		}
	}
}

// TestDoctorWarnsOnLegacyPinWithNoHold pins the S1 deprecation: an explicit
// legacy pin on a city v2 can run is a warning naming the removal, with the
// removal hint and no holds; a hold (chat idle_timeout) keeps it OK with
// that hold listed. The alias spellings keep their own warning (AC-3).
func TestDoctorWarnsOnLegacyPinWithNoHold(t *testing.T) {
	pin := v2DefaultCity(func(c *config.City) { c.Daemon.SessionReconciler = "legacy" })
	r := newSessionReconcilerDoctorCheck(pin, noEnv).Run(&doctor.CheckContext{})
	if r.Status != doctor.StatusWarning {
		t.Errorf("status = %v (%s), want warning", r.Status, r.Message)
	}
	for _, want := range []string{
		"session reconciler: legacy (set by [daemon] session_reconciler)",
		"is deprecated and will be removed, and nothing in this config needs it",
	} {
		if !strings.Contains(r.Message, want) {
			t.Errorf("message = %q, want one containing %q", r.Message, want)
		}
	}
	if r.FixHint != legacyPinRemovalHint {
		t.Errorf("fix hint = %q, want %q", r.FixHint, legacyPinRemovalHint)
	}
	if len(r.Details) != 0 {
		t.Errorf("details = %q, want none: nothing holds this city on legacy", r.Details)
	}

	breaker := v2DefaultCity(func(c *config.City) { c.Daemon.SessionReconciler = "legacy"; c.Daemon.SessionCircuitBreaker = true })
	if r = newSessionReconcilerDoctorCheck(breaker, noEnv).Run(&doctor.CheckContext{}); r.Status != doctor.StatusWarning || !strings.Contains(r.Message, "is deprecated and will be removed") {
		t.Errorf("breaker city: %v %q, want the same deprecation warning", r.Status, r.Message)
	}

	held := v2DefaultCity(func(c *config.City) { c.Daemon.SessionReconciler = "legacy"; c.ChatSessions.IdleTimeout = "1h" })
	r = newSessionReconcilerDoctorCheck(held, noEnv).Run(&doctor.CheckContext{})
	if r.Status != doctor.StatusOK {
		t.Errorf("held city: status = %v (%s), want OK: the hold earns legacy", r.Status, r.Message)
	}
	if len(r.Details) != 1 || !strings.HasPrefix(r.Details[0], "legacy hold PAR-CHAT: ") {
		t.Errorf("held city: details = %q, want one PAR-CHAT hold", r.Details)
	}
	if strings.Contains(r.Message, "is deprecated") {
		t.Errorf("held city: message = %q, want no deprecation: the hold needs legacy", r.Message)
	}
}

// TestDoctorAliasWithNoHoldHintsV2 pins AC-3: a deprecated alias (off,
// auto, require) on a city v2 can run keeps its alias warning but its fix
// is the removal hint — setting legacy is the one direction the retirement
// closes — not set legacy.
func TestDoctorAliasWithNoHoldHintsV2(t *testing.T) {
	for _, spelling := range []string{"off", "auto", "require"} {
		cfg := v2DefaultCity(func(c *config.City) { c.Daemon.SessionReconciler = spelling })
		r := newSessionReconcilerDoctorCheck(cfg, noEnv).Run(&doctor.CheckContext{})
		if r.Status != doctor.StatusWarning {
			t.Errorf("%s: status = %v (%s), want warning", spelling, r.Status, r.Message)
		}
		if !strings.Contains(r.Message, "is a deprecated alias for legacy") {
			t.Errorf("%s: message = %q, want the alias warning", spelling, r.Message)
		}
		if r.FixHint != legacyPinRemovalHint {
			t.Errorf("%s: fix hint = %q, want %q", spelling, r.FixHint, legacyPinRemovalHint)
		}
	}
}

// TestBootWarnsOnLegacyPinWithNoHold pins the boot half of the S1
// deprecation: a controller latching an explicit legacy pin (or alias,
// which resolves the same way) on a city v2 can run logs one deprecation
// line naming the fix, stays legacy, and builds no planner; a hold
// silences the line; the unset fallback keeps its own line.
func TestBootWarnsOnLegacyPinWithNoHold(t *testing.T) {
	var stderr, boot bytes.Buffer
	pin := v2DefaultCity(func(c *config.City) { c.Daemon.SessionReconciler = "legacy" })
	w, err := newControllerWiringLoggingTo(pin, "", noEnv, &stderr, &boot)
	if err != nil {
		t.Fatal(err)
	}
	if want := "warning: session reconciler: legacy (set by [daemon] session_reconciler) is deprecated and will be removed: nothing in this config needs it; remove session_reconciler or set it to \"v2\"\n"; boot.String() != want {
		t.Errorf("boot log = %q, want exactly %q", boot.String(), want)
	}
	if w.mode != reconcilerLegacy || w.v2 != nil {
		t.Errorf("wiring = mode %v, planner %v; want legacy, no planner", w.mode, w.v2)
	}

	alias := v2DefaultCity(func(c *config.City) { c.Daemon.SessionReconciler = "auto" })
	boot.Reset()
	if _, err := newControllerWiringLoggingTo(alias, "", noEnv, &stderr, &boot); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(boot.String(), "warning: session reconciler: legacy (set by [daemon] session_reconciler) is deprecated and will be removed:") {
		t.Errorf("alias boot log = %q, want the same deprecation line", boot.String())
	}

	held := v2DefaultCity(func(c *config.City) { c.Daemon.SessionReconciler = "legacy"; c.ChatSessions.IdleTimeout = "1h" })
	boot.Reset()
	if _, err := newControllerWiringLoggingTo(held, "", noEnv, &stderr, &boot); err != nil {
		t.Fatal(err)
	}
	if boot.String() != "" {
		t.Errorf("held boot log = %q, want no deprecation: the hold needs legacy", boot.String())
	}

	fallback := v2DefaultCity(func(c *config.City) { c.Storage = nil })
	boot.Reset()
	if _, err := newControllerWiringLoggingTo(fallback, "", noEnv, &stderr, &boot); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(boot.String(), "warning: session reconciler: legacy (default fallback:") || strings.Contains(boot.String(), "is deprecated") {
		t.Errorf("fallback boot log = %q, want the fallback line, no deprecation", boot.String())
	}
}

// TestExplicitLegacyModeReadRunsNoProbe guards the S1 design: reading a
// city's mode for an explicit legacy pin — the gc hook path, cityRunsV2
// with no controller to ask — falls to the config latch, which early-returns
// before any refusal computation, so it never pays the exec admission
// probe. Not parallel: both seams are globals.
func TestExplicitLegacyModeReadRunsNoProbe(t *testing.T) {
	probes := 0
	probe, latched := probeExecHandshake, controllerLatchedReconcilerMode
	t.Cleanup(func() { probeExecHandshake, controllerLatchedReconcilerMode = probe, latched })
	probeExecHandshake = func(path, cityName, cityPath string) (runtime.ProtocolInfo, []string, error) {
		probes++
		return probe(path, cityName, cityPath)
	}
	controllerLatchedReconcilerMode = func(string, *config.City) (reconcilerMode, bool) {
		return reconcilerLegacy, false
	}
	cfg := v2DefaultCity(func(c *config.City) {
		c.Daemon.SessionReconciler = "legacy"
		c.Session.Provider = "exec:/nonexistent/gc-runner"
	})
	if cityRunsV2(t.TempDir(), cfg) {
		t.Fatal("cityRunsV2 = true, want false: the pin latches legacy")
	}
	if probes != 0 {
		t.Fatalf("exec probes = %d, want 0: the legacy mode read must not probe", probes)
	}
}

// TestReconcilerV2DocPinsLegacyRetirement pins the doc half of the S1
// inventory: engdocs/architecture/reconciler-v2.md's "Legacy retirement"
// table carries exactly the catalog's hold IDs in order, the Summary no
// longer calls v2 trace-only, the doctor table splits the legacy row into
// held and deprecated, and the retired P2 skeleton's files are gone from
// the page.
func TestReconcilerV2DocPinsLegacyRetirement(t *testing.T) {
	text, err := os.ReadFile(filepath.Join(repoRoot(t), "engdocs", "architecture", "reconciler-v2.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(text), "## Legacy retirement")
	if !ok {
		t.Fatal("the doc has no Legacy retirement section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	var ids []string
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "| Hold") {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) > 1 {
			ids = append(ids, strings.Trim(strings.TrimSpace(parts[1]), "`"))
		}
	}
	if !slices.Equal(ids, catalogRowIDs()) {
		t.Errorf("doc hold IDs = %q, want the catalog's %q", ids, catalogRowIDs())
	}
	if summary, _, _ := strings.Cut(string(text), "## The switch"); strings.Contains(summary, "trace-only") {
		t.Error("the Summary still calls v2 trace-only")
	}
	for _, gone := range []string{"internal/workqueue", "reconcile_router.go"} {
		if strings.Contains(string(text), gone) {
			t.Errorf("the doc still names the retired %s", gone)
		}
	}
	for _, row := range []string{"| `legacy`, with a hold |", "| `legacy`, no hold |"} {
		if !strings.Contains(string(text), row) {
			t.Errorf("the doctor table lacks the row %q", row)
		}
	}
}

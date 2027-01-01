package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
)

// customCheckCity is a city with two active rigs, one suspended rig and a
// city-scoped pool named "worker" whose custom scale_check logs each run.
type customCheckCity struct {
	cityPath  string
	cfg       *config.City
	cityStore beads.Store
	rigStores map[string]beads.Store
	runLog    string
}

// newCustomCheckCity builds the fixture. Every scope has a resolvable store env,
// so a check that gc also ran for a rig would show up in the run log.
func newCustomCheckCity(t *testing.T, prints int, namedSession bool) customCheckCity {
	t.Helper()
	clearGCEnv(t)
	t.Setenv("GC_BEADS", "bd")

	cityPath := t.TempDir()
	writeCanonicalScopeConfig(t, cityPath, contract.ConfigState{
		IssuePrefix:    "gc",
		EndpointOrigin: contract.EndpointOriginManagedCity,
		EndpointStatus: contract.EndpointStatusVerified,
	})
	writeReachableManagedDoltState(t, cityPath)

	runLog := filepath.Join(t.TempDir(), "runs")
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "worker",
			Scope:             "city",
			StartCommand:      "true",
			ScaleCheck:        fmt.Sprintf("echo run >> '%s'; echo %d", runLog, prints),
			MinActiveSessions: intPtr(0),
			MaxActiveSessions: intPtr(20),
		}},
	}
	if namedSession {
		cfg.NamedSessions = []config.NamedSession{{Template: "worker", Mode: "on_demand"}}
	}

	rigStores := map[string]beads.Store{}
	for _, rig := range []struct {
		name, prefix, port string
		suspended          bool
	}{
		{"riga", "ra", "13307", false},
		{"rigb", "rb", "13308", false},
		{"parked", "pk", "13309", true},
	} {
		rigDir := filepath.Join(cityPath, rig.name)
		writeCanonicalScopeConfig(t, rigDir, contract.ConfigState{
			IssuePrefix:    rig.prefix,
			EndpointOrigin: contract.EndpointOriginExplicit,
			EndpointStatus: contract.EndpointStatusVerified,
			DoltHost:       "rig-db.example.com",
			DoltPort:       rig.port,
			DoltUser:       "rig-user",
		})
		cfg.Rigs = append(cfg.Rigs, config.Rig{Name: rig.name, Path: rigDir, Prefix: rig.prefix, SuspendedOnStart: rig.suspended})
		rigStores[rig.name] = beads.NewMemStore()
	}

	return customCheckCity{
		cityPath:  cityPath,
		cfg:       cfg,
		cityStore: beads.NewMemStore(),
		rigStores: rigStores,
		runLog:    runLog,
	}
}

// runs reports how many times the scale_check has run.
func (c customCheckCity) runs(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(c.runLog)
	if errors.Is(err, fs.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatalf("reading scale_check run log: %v", err)
	}
	return strings.Count(string(data), "\n")
}

// demandPass runs one bead-backed desired-state pass and returns worker's
// demand count and desired session slots.
func (c customCheckCity) demandPass() (count, slots int) {
	result := buildDesiredStateWithSessionBeads(
		"test-city", c.cityPath, time.Now().UTC(), c.cfg, runtime.NewFake(),
		c.cityStore, c.rigStores, &sessionBeadSnapshot{}, nil, io.Discard,
	)
	for _, tp := range result.State {
		if tp.TemplateName == "worker" {
			slots++
		}
	}
	return result.ScaleCheckCounts["worker"], slots
}

// TestCityScopedCustomScaleCheckRunsOncePerEvaluation pins the custom
// scale_check contract: one run per evaluation, and the integer it prints is the
// whole count of new demand. gc does not run it again per store or add runs
// together, on the demand pass or on the allocator's external-reads lane.
func TestCityScopedCustomScaleCheckRunsOncePerEvaluation(t *testing.T) {
	for _, tc := range []struct {
		name         string
		namedSession bool
	}{
		{"generic pool", false},
		{"named on_demand pool", true},
	} {
		t.Run("demand pass, "+tc.name, func(t *testing.T) {
			city := newCustomCheckCity(t, 1, tc.namedSession)

			count, slots := city.demandPass()

			if got := city.runs(t); got != 1 {
				t.Errorf("scale_check ran %d times in one demand pass, want 1", got)
			}
			if count != 1 || slots != 1 {
				t.Errorf("demand = %d, desired slots = %d, want 1 and 1 (the integer the check printed)", count, slots)
			}
		})

		t.Run("external-reads lane, "+tc.name, func(t *testing.T) {
			city := newCustomCheckCity(t, 1, tc.namedSession)
			env := externalReadsEnv{
				CityName:          "test-city",
				CityPath:          city.cityPath,
				Cfg:               city.cfg,
				SuspendedRigPaths: buildSuspendedRigPathsForCity(city.cfg, city.cityPath),
			}

			var stderr strings.Builder
			result := runCustomScaleChecks(env, shellScaleCheck, controllerQueryRuntimeEnv, &stderr)

			if got := city.runs(t); got != 1 {
				t.Errorf("scale_check ran %d times in one lane evaluation, want 1; stderr = %q", got, stderr.String())
			}
			if result.Counts["worker"] != 1 || result.partial("worker") {
				t.Errorf("lane count = %d, partial = %t, want 1 and false; stderr = %q",
					result.Counts["worker"], result.partial("worker"), stderr.String())
			}
		})
	}
}

// TestCityScopedCustomScaleCheckColdPoolWakesForRigRoutedWork pins what gc does
// for routed work the check does not see. A cold custom-check pool is woken, one
// seat, by routed work that exists only in an active rig store, unless
// scale_check_authoritative makes the check's clean 0 final. A suspended rig's
// work wakes nothing.
func TestCityScopedCustomScaleCheckColdPoolWakesForRigRoutedWork(t *testing.T) {
	for _, shape := range []struct {
		name         string
		namedSession bool
	}{
		{"generic pool", false},
		{"named on_demand pool", true},
	} {
		for _, tc := range []struct {
			name          string
			routedRig     string
			authoritative bool
			want          int
		}{
			{"work in an active rig wakes one seat", "riga", false, 1},
			{"authoritative zero stays cold", "riga", true, 0},
			{"work in a suspended rig wakes nothing", "parked", false, 0},
		} {
			t.Run(shape.name+", "+tc.name, func(t *testing.T) {
				city := newCustomCheckCity(t, 0, shape.namedSession)
				city.cfg.Agents[0].ScaleCheckAuthoritative = tc.authoritative
				// Two rows: the wake is clamped to one seat, not counted.
				for range 2 {
					if _, err := city.rigStores[tc.routedRig].Create(beads.Bead{
						Status:   "open",
						Type:     "task",
						Metadata: map[string]string{"gc.routed_to": "worker"},
					}); err != nil {
						t.Fatal(err)
					}
				}

				count, slots := city.demandPass()

				if got := city.runs(t); got != 1 {
					t.Errorf("scale_check ran %d times in one demand pass, want 1", got)
				}
				if count != tc.want || slots != tc.want {
					t.Errorf("demand = %d, desired slots = %d, want %d and %d", count, slots, tc.want, tc.want)
				}
			})
		}
	}
}

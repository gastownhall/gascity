package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// TestKeylessPoolSessionStartupDeathLoopIsBounded guards the pending-create
// path of issue #5442's startup-death loop: a pool session with no
// session_key whose every Start dies during startup is rolled back and
// recreated each cycle, and each rollback accrues the startup-health episode,
// so after defaultMaxWakeAttempts consecutive startup deaths the episode
// quarantines the identity (doctor-visible) and further reconcile ticks
// inside the quarantine window issue no further Provider.Start. The
// committed-row loop #5442 reports is pinned by the tests in
// startup_health_committed_test.go.
func TestKeylessPoolSessionStartupDeathLoopIsBounded(t *testing.T) {
	env := newReconcilerTestEnv(t)
	const placeholderKey = "worker-1"
	const instanceName = "pack/worker-1"
	env.desiredState[placeholderKey] = TemplateParams{
		Command:      "chaos-cmd",
		SessionName:  placeholderKey,
		TemplateName: "worker",
		InstanceName: instanceName,
		PoolSlot:     1,
		ResolvedProvider: &config.ResolvedProvider{
			Name:       "fake",
			Command:    "chaos-cmd",
			PromptMode: "none",
		},
	}
	died := func(sn string) error {
		return fmt.Errorf("%w: session %q; last pane output: model must use provider/model prefix", runtime.ErrSessionDiedDuringStartup, sn)
	}
	rekey := func(sn string) {
		for k, tp := range env.desiredState {
			delete(env.desiredState, k)
			tp.SessionName = sn
			env.desiredState[sn] = tp
			break
		}
		env.sp.StartErrors[sn] = died(sn)
	}

	totalStarts := 0
	for attempt := 1; attempt <= defaultMaxWakeAttempts; attempt++ {
		var stderr bytes.Buffer
		openIndex := syncSessionBeads("", env.store, env.desiredState, env.sp, allConfiguredDS(env.desiredState), env.cfg, env.clk, &stderr, false)
		if len(openIndex) != 1 {
			t.Fatalf("attempt %d: want exactly 1 open bead, got %v (stderr=%s)", attempt, openIndex, stderr.String())
		}
		var sn, beadID string
		for k, v := range openIndex {
			sn, beadID = k, v
		}
		rekey(sn)
		if b, err := env.store.Get(beadID); err == nil && strings.TrimSpace(b.Metadata["session_key"]) != "" {
			// Keyless is the reported shape; clear any preallocated key.
			_ = env.store.SetMetadata(beadID, "session_key", "")
		}
		for tick := 1; tick <= 30; tick++ {
			before := env.sp.CountCalls("Start", sn)
			sessions, err := loadSessionBeads(env.store)
			if err != nil {
				t.Fatalf("loadSessionBeads: %v", err)
			}
			env.reconcile(sessions)
			totalStarts += env.sp.CountCalls("Start", sn) - before
			got, err := env.store.Get(beadID)
			if err != nil {
				t.Fatalf("store.Get(%s): %v", beadID, err)
			}
			if got.Status == "closed" || strings.TrimSpace(got.Metadata["pending_create_claim"]) == "" {
				break
			}
			env.clk.Advance(time.Minute)
		}
		// Let the per-failure backoff lapse between cycles, as real ticks do.
		if attempt < defaultMaxWakeAttempts {
			env.clk.Advance(2 * time.Minute)
		}
	}
	if totalStarts != defaultMaxWakeAttempts {
		t.Fatalf("Provider.Start issued %d times over %d keyless startup-death cycles; want %d", totalStarts, defaultMaxWakeAttempts, defaultMaxWakeAttempts)
	}

	is := sessionpkg.NewStore(beads.SessionStore{Store: env.store})
	episodeKey := boundSessionNameLength(poolIdentitySessionName(instanceName, "worker") + poolRuntimeNameSuffix)
	ep, err := is.LoadStartupHealthEpisode(episodeKey)
	if err != nil {
		t.Fatalf("LoadStartupHealthEpisode(%s): %v", episodeKey, err)
	}
	if ep.QuarantinedUntil.IsZero() {
		t.Fatalf("episode %s not quarantined after %d keyless startup deaths (count=%d)", episodeKey, totalStarts, ep.ConsecutiveCount)
	}
	if !ep.QuarantinedUntil.After(env.clk.Now()) {
		t.Fatalf("quarantine already lapsed at check time: until=%v now=%v", ep.QuarantinedUntil, env.clk.Now())
	}

	// Within the quarantine window, further reconcile ticks must not Start again.
	var stderr bytes.Buffer
	openIndex := syncSessionBeads("", env.store, env.desiredState, env.sp, allConfiguredDS(env.desiredState), env.cfg, env.clk, &stderr, false)
	for sn := range openIndex {
		rekey(sn)
		before := env.sp.CountCalls("Start", sn)
		for tick := 0; tick < 3; tick++ {
			sessions, err := loadSessionBeads(env.store)
			if err != nil {
				t.Fatalf("loadSessionBeads: %v", err)
			}
			env.reconcile(sessions)
		}
		if extra := env.sp.CountCalls("Start", sn) - before; extra != 0 {
			t.Fatalf("Start(%s) issued %d more time(s) while quarantined; the keyless startup-death loop is unbounded", sn, extra)
		}
	}
}

package main

import (
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/session"
)

// tickOnce runs one full controller tick through a manual reload and waits
// for its reply, which the controller sends once the tick's phases ran.
func (h *contractHarness) tickOnce(t *testing.T) {
	t.Helper()
	awaitCond(t, func() bool {
		h.cr.reloadMu.Lock()
		defer h.cr.reloadMu.Unlock()
		return h.cr.activeReload == nil
	}, "the previous reload clearing its slot")
	req := reloadRequest{acceptedCh: make(chan reloadControlReply, 1), doneCh: make(chan reloadControlReply, 1)}
	select {
	case h.cr.reloadReqCh <- req:
	case <-time.After(hangBudget):
		t.Fatalf("the controller did not take the reload request within %s", hangBudget)
	}
	select {
	case accepted := <-req.acceptedCh:
		if accepted.Outcome != reloadOutcomeAccepted {
			t.Fatalf("reload request answered %+v, want accepted", accepted)
		}
	case <-time.After(hangBudget):
		t.Fatalf("the reload request was not answered within %s", hangBudget)
	}
	select {
	case <-req.doneCh:
	case <-time.After(hangBudget):
		t.Fatalf("the reload tick did not finish within %s", hangBudget)
	}
}

// TestContract_AgentSessionCreate_StaysWorkScopedAcrossTicks (AC-1): a
// POST /sessions kind=agent row on a multi-session template stays
// work-scoped across controller ticks: session_origin=ephemeral and
// work_scoped=true kept, never pool_managed, not a manual session, its
// runtime started with GC_SESSION_ORIGIN=ephemeral, and still running after
// the ticks, inside its wake grace.
func TestContract_AgentSessionCreate_StaysWorkScopedAcrossTicks(t *testing.T) {
	h := newContractHarness(t)
	sess := h.createAgentSession(t, "work-scoped")
	h.tickOnce(t)
	h.tickOnce(t)

	if got := h.getSession(t, sess.Id); (got.State != "active" && got.State != "awake") || !got.Running || !h.sp.IsRunning(got.SessionName) {
		t.Errorf("after two ticks session %s state = %q running = %v (runtime %v), want a commandable running state",
			got.Id, got.State, got.Running, h.sp.IsRunning(got.SessionName))
	}
	// The sessions class store: under split storage it is not the city's
	// work store.
	bead, err := h.cs.Stores().Sessions().Get(sess.Id)
	if err != nil {
		t.Fatalf("Get(%s): %v", sess.Id, err)
	}
	if got := bead.Metadata["session_origin"]; got != "ephemeral" {
		t.Errorf("session_origin = %q after two ticks, want ephemeral", got)
	}
	if got := bead.Metadata[session.WorkScopedMetadataKey]; got != "true" {
		t.Errorf("%s = %q after two ticks, want true", session.WorkScopedMetadataKey, got)
	}
	if got := bead.Metadata[poolManagedMetadataKey]; got != "" {
		t.Errorf("pool_managed = %q after two ticks, want unset", got)
	}
	cfgAgent := findAgentByTemplate(h.cs.cfg, contractAgent)
	if cfgAgent == nil || !cfgAgent.SupportsMultipleSessions() {
		t.Fatalf("contract agent %q is not a multi-session template", contractAgent)
	}
	if isManualSessionInfoForAgent(sessionInfoFromBead(bead), cfgAgent) {
		t.Error("work-scoped row resolves as a manual session, want ManualSession=false")
	}
	started := false
	for _, call := range h.sp.SnapshotCalls() {
		if call.Method != "Start" || call.Name != sess.SessionName {
			continue
		}
		started = true
		if got := call.Config.Env["GC_SESSION_ORIGIN"]; got != "ephemeral" {
			t.Errorf("runtime start GC_SESSION_ORIGIN = %q, want ephemeral", got)
		}
	}
	if !started {
		t.Fatalf("no runtime Start for %s", sess.SessionName)
	}
}

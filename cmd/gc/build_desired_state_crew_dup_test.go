package main

import (
	"os"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// buildRoutedToNamedSessionState routes one bead at the backing template's
// pool-demand target and, when namedMeta is non-nil, stores a canonical named
// session bead with that metadata in the city store (where the open-session
// census reads it) and in the session snapshot.
func buildRoutedToNamedSessionState(t *testing.T, cfg *config.City, cityStore beads.Store, rigStores map[string]beads.Store, target string, namedMeta map[string]string) DesiredStateResult {
	t.Helper()
	if _, err := cityStore.Create(beads.Bead{
		ID:       "bead-city-1",
		Status:   "open",
		Type:     "task",
		Metadata: map[string]string{"gc.routed_to": target},
	}); err != nil {
		t.Fatal(err)
	}
	var sessionBeads []beads.Bead
	if namedMeta != nil {
		created, err := cityStore.Create(beads.Bead{
			Type:     session.BeadType,
			Labels:   []string{session.LabelSession},
			Status:   "open",
			Metadata: namedMeta,
		})
		if err != nil {
			t.Fatal(err)
		}
		sessionBeads = append(sessionBeads, created)
	}
	return buildDesiredStateWithSessionBeads(
		"test-city", t.TempDir(), time.Now(), cfg, &localMockProvider{},
		cityStore, rigStores, newSessionBeadSnapshot(sessionBeads), nil, os.Stderr,
	)
}

func onDemandNamedSessionMeta(identity string) map[string]string {
	return map[string]string{
		"configured_named_session":  "true",
		"configured_named_identity": identity,
		"configured_named_mode":     "on_demand",
	}
}

// TestBuildDesiredState_RoutedToLiveNamedSession_NoPoolDuplicate is the crew-duplicate
// repro. A bead routed (gc.routed_to) at an on_demand [[named_session]] agent whose
// canonical named session is ALREADY LIVE must NOT register pool demand — otherwise a
// pool slot spawns beside the resident (double burn, two agents in one rig).
// The live resident claims the routed bead itself (namedSelfTargetAdmit).
func TestBuildDesiredState_RoutedToLiveNamedSession_NoPoolDuplicate(t *testing.T) {
	cfg, cityStore, rigStores, identity := newNoScaleCheckNamedBackingCity(t)

	result := buildRoutedToNamedSessionState(t, cfg, cityStore, rigStores, identity, onDemandNamedSessionMeta(identity))

	if got := result.ScaleCheckCounts[identity]; got != 0 {
		t.Fatalf("routed-to-LIVE-named-session registered pool demand = %d, want 0 "+
			"(a live resident claims the bead itself; registering demand spawns a duplicate)", got)
	}
	for key, tp := range result.State {
		if tp.TemplateName == identity && tp.Alias != identity {
			t.Fatalf("spawned pool duplicate %q (alias=%q) beside the live named session %q",
				key, tp.Alias, identity)
		}
	}
}

// TestBuildDesiredState_RoutedToAsleepNamedSession_KeepsPoolDemand guards the
// wake path: an asleep resident cannot claim the routed bead, so the one pool
// slot that wakes it must stay.
func TestBuildDesiredState_RoutedToAsleepNamedSession_KeepsPoolDemand(t *testing.T) {
	cfg, cityStore, rigStores, identity := newNoScaleCheckNamedBackingCity(t)
	meta := onDemandNamedSessionMeta(identity)
	meta["state"] = "asleep"

	result := buildRoutedToNamedSessionState(t, cfg, cityStore, rigStores, identity, meta)

	if got := result.ScaleCheckCounts[identity]; got != 1 {
		t.Fatalf("routed-to-ASLEEP-named-session pool demand = %d, want 1 (the pool slot is the wake mechanism)", got)
	}
}

// TestBuildDesiredState_RoutedToTemplateWithDifferentlyNamedLiveSession_KeepsPoolDemand
// guards against stranding: a live named session whose identity differs from the
// template's routed target cannot claim gc.routed_to=<template> work, so pool
// demand must not be suppressed on its account.
func TestBuildDesiredState_RoutedToTemplateWithDifferentlyNamedLiveSession_KeepsPoolDemand(t *testing.T) {
	cfg, cityStore, rigStores, template := newNoScaleCheckNamedBackingCity(t)
	cfg.NamedSessions[0].Name = "lead"
	identity := cfg.NamedSessions[0].QualifiedName()

	result := buildRoutedToNamedSessionState(t, cfg, cityStore, rigStores, template, onDemandNamedSessionMeta(identity))

	if got := result.ScaleCheckCounts[template]; got != 1 {
		t.Fatalf("routed-to-template pool demand = %d, want 1 (live named session %q cannot claim work routed to %q)", got, identity, template)
	}
}

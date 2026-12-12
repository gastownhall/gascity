package main

import (
	"io"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// The controller's shutdown probes the session store once, with the same
// first read the standalone stop uses. A store that refuses that read is
// dropped for the rest of the shutdown: every later read would repeat the
// refusal and its provider health and recover cycle.
func TestShutdownDropsRefusingStoreAfterOneRead(t *testing.T) {
	store := &refusingStopStore{Store: beads.NewMemStore()}
	kept, dropped := shutdownStoreAfterProbe(beads.SessionStore{Store: store}, io.Discard)
	if dropped == nil {
		t.Fatal("shutdown kept a store that refused its first read")
	}
	if kept.Store != nil {
		t.Fatal("shutdown returned a non-nil store after the drop")
	}
	if got := store.reads.Load(); got != 1 {
		t.Fatalf("refusing store was read %d times, want exactly 1", got)
	}
}

func TestShutdownKeepsAnsweringStore(t *testing.T) {
	store := beads.SessionStore{Store: beads.NewMemStore()}
	kept, dropped := shutdownStoreAfterProbe(store, io.Discard)
	if dropped != nil {
		t.Fatalf("shutdown dropped an answering store: %v", dropped)
	}
	if kept.Store == nil {
		t.Fatal("shutdown lost an answering store")
	}
}

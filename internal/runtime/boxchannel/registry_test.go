package boxchannel

import (
	"errors"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
)

func TestRegistrySupersedesOnlyTheSameSessionAndKeepsReplacement(t *testing.T) {
	registry := new(connectionRegistry)
	closed := make(chan string, 1)
	first := &registeredConnection{session: "session-a", launchID: "00112233445566778899aabbccddeeff", podUID: "uid-a", bootID: "11112222333344445555666677778888", close: func(reason string) { closed <- reason }}
	other := &registeredConnection{session: "session-b", launchID: "ffeeddccbbaa99887766554433221100", podUID: "uid-b", bootID: "88887777666655554444333322221111", close: func(_ string) { t.Error("unrelated session was superseded") }}
	replacement := &registeredConnection{session: first.session, launchID: first.launchID, podUID: first.podUID, bootID: "99990000aaaabbbbccccddddeeeeffff", close: func(_ string) { t.Error("replacement was closed by stale cleanup") }}
	for _, connection := range []*registeredConnection{first, other} {
		if err := registry.add(connection); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := registry.lookup(first.session, first.launchID); err != nil || got != first {
		t.Fatalf("registered session lookup = %p err=%v, want original %p", got, err, first)
	}
	if err := registry.add(replacement); err != nil {
		t.Fatal(err)
	}
	select {
	case reason := <-closed:
		if reason != "superseded" {
			t.Fatalf("old connection close = %q, want superseded", reason)
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("replacement did not close old connection")
	}
	registry.remove(first)
	if got, err := registry.lookup(replacement.session, replacement.launchID); err != nil || got != replacement {
		t.Fatalf("stale close removed replacement: got=%p err=%v", got, err)
	}
	if got, err := registry.lookup(other.session, other.launchID); err != nil || got != other {
		t.Fatalf("replacement disturbed another session: got=%p err=%v", got, err)
	}
}

func TestRegistryMissingOrOldLaunchIsImmediatelyUnavailable(t *testing.T) {
	registry := new(connectionRegistry)
	connection := &registeredConnection{session: "session-a", launchID: "00112233445566778899aabbccddeeff", podUID: "uid-a", bootID: "11112222333344445555666677778888", close: func(_ string) {}}
	if err := registry.add(connection); err != nil {
		t.Fatal(err)
	}
	for _, query := range [][2]string{{"missing-session", "00112233445566778899aabbccddeeff"}, {"session-a", "00112233445566778899aabbccdd0000"}} {
		if got, err := registry.lookup(query[0], query[1]); !errors.Is(err, errUnavailable) || got != nil {
			t.Errorf("lookup %q = %p/%v, want typed unavailable", query, got, err)
		}
	}
	registry.remove(connection)
	if got, err := registry.lookup(connection.session, connection.launchID); !errors.Is(err, errUnavailable) || got != nil {
		t.Fatalf("closed connection remained usable: got=%p err=%v", got, err)
	}
}

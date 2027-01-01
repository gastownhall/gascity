package session_test

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/session"
)

// selectorMimicBd wraps a fake bd with the way a bd release answers a `bd show`
// positional selector that cannot be a bd ID, and records every `bd show`
// selector it was handed.
type selectorMimicBd struct {
	fake *beadstest.FakeBd
	// bd15 answers as bd 1.5 does: a selector holding "/" is read as a path
	// rather than a bead id and refused, and ID@REV pins a revision, refused
	// for a bd ID. Without it, the fake answers as bd 1.4.2 does: no issue
	// found.
	bd15 bool

	mu    sync.Mutex
	shown []string
}

func (m *selectorMimicBd) run(dir, name string, args ...string) ([]byte, error) {
	if len(args) > 0 && args[0] == "show" {
		m.mu.Lock()
		for _, a := range args[1:] {
			if !strings.HasPrefix(a, "-") {
				m.shown = append(m.shown, a)
			}
		}
		m.mu.Unlock()
		if m.bd15 {
			for _, a := range args[1:] {
				if strings.Contains(a, "/") {
					msg := a + " is a path, not a bd ID"
					return []byte(`{"error":"` + msg + `"}`),
						fmt.Errorf("exit status 1: Error: %s", msg)
				}
				if id, rev, ok := strings.Cut(a, "@"); ok && rev != "current" && rev != "unpinned" {
					return nil, fmt.Errorf("exit status 1: Error: %s pins revision %q, "+
						"but bd IDs have no pinned reads; read the current revision "+
						"with 'bd show %s'", a, rev, id)
				}
			}
		}
	}
	return m.fake.Run(dir, name, args...)
}

func (m *selectorMimicBd) shownSelectors() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.shown...)
}

// TestResolveSessionIDOverBdStoreFallsBackForNonIDSelectors resolves a session
// by a rig-qualified name over a store that runs bd as a subprocess. The
// exact-id probe must answer not found, so resolution falls back to
// session_name and alias lookup, on bd 1.4.2 and on bd 1.5, whose show refuses
// such a selector instead of answering not found.
func TestResolveSessionIDOverBdStoreFallsBackForNonIDSelectors(t *testing.T) {
	for _, release := range []struct {
		name string
		bd15 bool
	}{
		{name: "bd 1.4.2", bd15: false},
		{name: "bd 1.5", bd15: true},
	} {
		for _, tc := range []struct {
			name     string
			metaKey  string
			selector string
		}{
			{name: "session_name", metaKey: "session_name", selector: "rig/agent.name"},
			{name: "alias", metaKey: "alias", selector: "rig/agent.alias"},
			{name: "revision-shaped alias", metaKey: "alias", selector: "a@b"},
			{name: "flag-shaped alias", metaKey: "alias", selector: "-alias"},
		} {
			t.Run(release.name+"/"+tc.name, func(t *testing.T) {
				fake := beadstest.NewFakeBd()
				seeded, err := fake.Seed(beads.Bead{
					Title:    "session",
					Type:     session.BeadType,
					Labels:   []string{session.LabelSession},
					Metadata: map[string]string{tc.metaKey: tc.selector},
				})
				if err != nil {
					t.Fatalf("seeding session bead: %v", err)
				}
				mimic := &selectorMimicBd{fake: fake, bd15: release.bd15}
				store := beads.NewBdStore("/fake-bd", mimic.run)

				id, err := session.ResolveSessionID(beadstest.Sessions(store), tc.selector)
				if err != nil {
					t.Fatalf("ResolveSessionID(%q) = %v, want the session bead by %s",
						tc.selector, err, tc.metaKey)
				}
				if id != seeded.ID {
					t.Fatalf("ResolveSessionID(%q) = %q, want %q", tc.selector, id, seeded.ID)
				}
				for _, shown := range mimic.shownSelectors() {
					if shown == tc.selector {
						t.Fatalf("bd show was handed %q, which the store never addresses as a bead id",
							tc.selector)
					}
				}

				// A real session bead id still resolves by its exact id.
				id, err = session.ResolveSessionID(beadstest.Sessions(store), seeded.ID)
				if err != nil || id != seeded.ID {
					t.Fatalf("ResolveSessionID(%q) = %q, %v; want %q", seeded.ID, id, err, seeded.ID)
				}
			})
		}
	}
}

// TestResolveSessionIDByExactIDOverBdStoreNonIDSelector is the exact-id half:
// a rig-qualified name is not a session bead id, which is ErrSessionNotFound,
// never a store error, on either bd release.
func TestResolveSessionIDByExactIDOverBdStoreNonIDSelector(t *testing.T) {
	for _, bd15 := range []bool{false, true} {
		mimic := &selectorMimicBd{fake: beadstest.NewFakeBd(), bd15: bd15}
		store := beads.NewBdStore("/fake-bd", mimic.run)
		for _, selector := range []string{
			"rig/agent.name", "a/b", "a@b", "-a", "--a=b",
		} {
			_, err := session.ResolveSessionIDByExactID(beadstest.Sessions(store), selector)
			if !errors.Is(err, session.ErrSessionNotFound) {
				t.Fatalf("bd15=%v: ResolveSessionIDByExactID(%q) = %v, want ErrSessionNotFound",
					bd15, selector, err)
			}
		}
	}
}

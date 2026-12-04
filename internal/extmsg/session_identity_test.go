package extmsg

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/session"
)

// stubSessionDirectory is a session.AddressDirectory returning a fixed
// resolve result, for identity cases the persisted projection cannot produce
// deterministically (ambiguity, backend errors, empty directory answers).
type stubSessionDirectory struct {
	resolve func(selector string, includeClosed bool) (session.Info, error)
}

func (d *stubSessionDirectory) ResolveAddress(selector string, includeClosed bool) (session.Info, error) {
	return d.resolve(selector, includeClosed)
}

func (d *stubSessionDirectory) ResolveMailboxAddress(string, bool) (session.Info, error) {
	return session.Info{}, session.ErrSessionNotFound
}

func (d *stubSessionDirectory) ListAddresses(bool) ([]session.Info, error) {
	return nil, nil
}

// makeSessionBeadWithMeta creates an open session bead carrying arbitrary
// metadata (session_name, alias, lifecycle patches), returning its bead ID.
func makeSessionBeadWithMeta(t *testing.T, store *beads.MemStore, metadata map[string]string) string {
	t.Helper()
	fields := map[string]string{}
	for key, value := range metadata {
		fields[key] = value
	}
	b, err := store.Create(beads.Bead{
		Title:    "session " + strings.TrimSpace(fields["session_name"]),
		Type:     session.BeadType,
		Labels:   []string{session.LabelSession},
		Metadata: fields,
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}
	return b.ID
}

func mustIdentityKeys(t *testing.T, directory session.AddressDirectory, selector string) []string {
	t.Helper()
	identity, err := resolveSessionIdentity(directory, selector)
	if err != nil {
		t.Fatalf("resolveSessionIdentity(%q): %v", selector, err)
	}
	return identity.keys
}

func TestResolveSessionIdentity(t *testing.T) {
	freezeTestClock(t)
	t.Run("bead ID selector expands to session name and alias", func(t *testing.T) {
		store := beads.NewMemStore()
		id := makeSessionBeadWithMeta(t, store, map[string]string{
			"session_name": "gc-one",
			"alias":        "al-one",
		})
		got := mustIdentityKeys(t, session.NewStore(beads.SessionStore{Store: store}), id)
		want := []string{id, "gc-one", "al-one"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("keys = %v, want %v", got, want)
		}
	})
	t.Run("session name selector expands to bead ID and alias", func(t *testing.T) {
		store := beads.NewMemStore()
		id := makeSessionBeadWithMeta(t, store, map[string]string{
			"session_name": "gc-one",
			"alias":        "al-one",
		})
		got := mustIdentityKeys(t, session.NewStore(beads.SessionStore{Store: store}), "gc-one")
		want := []string{"gc-one", id, "al-one"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("keys = %v, want %v", got, want)
		}
	})
	t.Run("alias selector expands to bead ID and session name", func(t *testing.T) {
		store := beads.NewMemStore()
		id := makeSessionBeadWithMeta(t, store, map[string]string{
			"session_name": "gc-one",
			"alias":        "al-one",
		})
		got := mustIdentityKeys(t, session.NewStore(beads.SessionStore{Store: store}), "al-one")
		want := []string{"al-one", id, "gc-one"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("keys = %v, want %v", got, want)
		}
	})
	t.Run("alias colliding with another session's name is dropped", func(t *testing.T) {
		store := beads.NewMemStore()
		alfaID := makeSessionBeadWithMeta(t, store, map[string]string{
			"session_name": "alfa",
			"alias":        "clash",
		})
		makeSessionBeadWithMeta(t, store, map[string]string{"session_name": "clash"})
		got := mustIdentityKeys(t, session.NewStore(beads.SessionStore{Store: store}), alfaID)
		want := []string{alfaID, "alfa"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("keys = %v, want %v (no clash key)", got, want)
		}
	})
	t.Run("ambiguous selector is exact only", func(t *testing.T) {
		directory := &stubSessionDirectory{resolve: func(string, bool) (session.Info, error) {
			return session.Info{}, session.ErrAmbiguous
		}}
		got := mustIdentityKeys(t, directory, "ambig")
		if !reflect.DeepEqual(got, []string{"ambig"}) {
			t.Fatalf("keys = %v, want exact only", got)
		}
	})
	t.Run("not-found selector is exact only", func(t *testing.T) {
		store := beads.NewMemStore()
		got := mustIdentityKeys(t, session.NewStore(beads.SessionStore{Store: store}), "missing")
		if !reflect.DeepEqual(got, []string{"missing"}) {
			t.Fatalf("keys = %v, want exact only", got)
		}
	})
	t.Run("closed selector is exact only", func(t *testing.T) {
		store := beads.NewMemStore()
		id := makeSessionBeadWithMeta(t, store, map[string]string{"session_name": "gc-closed"})
		if err := store.Close(id); err != nil {
			t.Fatalf("close session bead: %v", err)
		}
		got := mustIdentityKeys(t, session.NewStore(beads.SessionStore{Store: store}), id)
		if !reflect.DeepEqual(got, []string{id}) {
			t.Fatalf("keys = %v, want exact only", got)
		}
	})
	t.Run("identity-released selector is exact only", func(t *testing.T) {
		store := beads.NewMemStore()
		id := makeSessionBeadWithMeta(t, store, map[string]string{"session_name": "gc-retired"})
		patch := session.RetireNamedSessionPatch(testNow(), "test", "gc-retired")
		fields := make(map[string]string, len(patch))
		for key, value := range patch {
			fields[key] = value
		}
		if err := store.SetMetadataBatch(id, fields); err != nil {
			t.Fatalf("apply retire patch: %v", err)
		}
		got := mustIdentityKeys(t, session.NewStore(beads.SessionStore{Store: store}), id)
		if !reflect.DeepEqual(got, []string{id}) {
			t.Fatalf("keys = %v, want exact only", got)
		}
	})
	t.Run("nil directory is exact only", func(t *testing.T) {
		got := mustIdentityKeys(t, nil, "anything")
		if !reflect.DeepEqual(got, []string{"anything"}) {
			t.Fatalf("keys = %v, want exact only", got)
		}
	})
	t.Run("directory backend error is a safe operation error", func(t *testing.T) {
		cause := errors.New("disk exploded")
		directory := &stubSessionDirectory{resolve: func(string, bool) (session.Info, error) {
			return session.Info{}, cause
		}}
		_, err := resolveSessionIdentity(directory, "sess-secret")
		if err == nil {
			t.Fatal("resolveSessionIdentity succeeded against a failing directory")
		}
		if !errors.Is(err, cause) {
			t.Fatalf("error does not wrap the cause: %v", err)
		}
		if strings.Contains(err.Error(), "sess-secret") {
			t.Fatalf("error leaks the selector: %v", err)
		}
	})
	t.Run("empty directory answer is an invariant violation", func(t *testing.T) {
		directory := &stubSessionDirectory{resolve: func(selector string, _ bool) (session.Info, error) {
			if selector == "hollow" {
				return session.Info{SessionNameMetadata: "gc-hollow"}, nil
			}
			return session.Info{}, session.ErrSessionNotFound
		}}
		_, err := resolveSessionIdentity(directory, "hollow")
		if err == nil || !errors.Is(err, ErrInvariantViolation) {
			t.Fatalf("error = %v, want ErrInvariantViolation", err)
		}
	})
}

// TestResolveSessionIdentityMatchesOwnership verifies the acceptance rule
// itself: a stored record key matches the identity exactly when it is one of
// the identity's keys, and an empty stored key never matches.
func TestResolveSessionIdentityMatchesOwnership(t *testing.T) {
	freezeTestClock(t)
	store := beads.NewMemStore()
	id := makeSessionBeadWithMeta(t, store, map[string]string{"session_name": "gc-seat"})
	identity, err := resolveSessionIdentity(session.NewStore(beads.SessionStore{Store: store}), id)
	if err != nil {
		t.Fatalf("resolveSessionIdentity: %v", err)
	}
	if identity.sessionName != "gc-seat" {
		t.Fatalf("sessionName = %q, want gc-seat", identity.sessionName)
	}
	for _, accepted := range []string{id, "gc-seat"} {
		if !identity.matches(accepted) {
			t.Fatalf("matches(%q) = false, want true", accepted)
		}
	}
	for _, rejected := range []string{"", "someone-else", "gc-seat-typo"} {
		if identity.matches(rejected) {
			t.Fatalf("matches(%q) = true, want false", rejected)
		}
	}
}

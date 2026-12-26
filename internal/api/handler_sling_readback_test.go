package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/sling"
)

const readbackTarget = "myrig/worker"

// unstableRoutedToStore is the backing store of a CachingStore. It can lose the
// gc.routed_to write (nil from SetMetadata, nothing stored) and fail the reads
// that follow it, which is what makes the cache patch itself with a value the
// store never received.
type unstableRoutedToStore struct {
	beads.Store
	loseWrite bool
	failReads int // reads that fail after the write, before the store answers again
	readErr   error
	written   bool
}

func (s *unstableRoutedToStore) SetMetadata(id, key, value string) error {
	if key != beadmeta.RoutedToMetadataKey {
		return s.Store.SetMetadata(id, key, value)
	}
	s.written = true
	if s.loseWrite {
		return nil
	}
	return s.Store.SetMetadata(id, key, value)
}

func (s *unstableRoutedToStore) Get(id string) (beads.Bead, error) {
	if s.written && s.failReads > 0 {
		s.failReads--
		return beads.Bead{}, s.readErr
	}
	return s.Store.Get(id)
}

// handleForwardingStore stands in for the bead-policy wrapper (cmd/gc) the
// controller puts around its cache: not a CachingStore itself, but it forwards
// the cache's handles.
type handleForwardingStore struct{ beads.Store }

func (s handleForwardingStore) Handles() beads.StoreHandles { return beads.HandlesFor(s.Store) }

var readbackCacheShapes = []struct {
	name string
	wrap func(*beads.CachingStore) beads.Store
}{
	{"bare cache", func(c *beads.CachingStore) beads.Store { return c }},
	{"wrapped cache", func(c *beads.CachingStore) beads.Store { return handleForwardingStore{c} }},
}

// primedReadbackCache returns a live CachingStore holding one open bead, with
// its backing store and the bead's id.
func primedReadbackCache(t *testing.T, metadata map[string]string) (*beads.CachingStore, *unstableRoutedToStore, string) {
	t.Helper()
	mem := beads.NewMemStore()
	created, err := mem.Create(beads.Bead{Title: "work", Type: "task", Status: "open", Metadata: metadata})
	if err != nil {
		t.Fatalf("seed bead: %v", err)
	}
	backing := &unstableRoutedToStore{Store: mem, readErr: errors.New("store unavailable")}
	cache := beads.NewCachingStoreForTest(backing, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("prime cache: %v", err)
	}
	return cache, backing, created.ID
}

func postSling(t *testing.T, store beads.Store, id string) *httptest.ResponseRecorder {
	t.Helper()
	h, state := newSlingTestServer(t)
	state.stores["myrig"] = store
	rec := httptest.NewRecorder()
	body := `{"target":"` + readbackTarget + `","bead":"` + id + `","no_convoy":true}`
	h.ServeHTTP(rec, newPostRequest(cityURL(state, "/sling"), strings.NewReader(body)))
	return rec
}

func routeDirect(t *testing.T, store beads.Store, req sling.RouteRequest) error {
	t.Helper()
	req.Target = readbackTarget
	return apiBeadRouter{server: &Server{state: newFakeState(t)}, store: beads.WorkStore{Store: store}}.Route(context.Background(), req)
}

func TestSlingReportsALostRouteWriteTheCachePatchedOver(t *testing.T) {
	for _, shape := range readbackCacheShapes {
		t.Run(shape.name, func(t *testing.T) {
			cache, backing, id := primedReadbackCache(t, nil)
			backing.loseWrite, backing.failReads = true, 1

			rec := postSling(t, shape.wrap(cache), id)
			if !backing.written || backing.failReads != 0 {
				t.Fatalf("precondition: written = %v, failReads = %d; want the write attempted and the cache's refresh failed", backing.written, backing.failReads)
			}
			if rec.Code == http.StatusOK {
				t.Fatalf("status = 200, want an error: the store never received gc.routed_to; body = %s", rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "did not take effect") {
				t.Errorf("body = %s, want it to say the write did not take effect", rec.Body.String())
			}
		})
	}
}

// After a lost write the cache still holds the route, so the sling core's
// "already routed" check must not read it: the retry would answer 200 without
// routing anything.
func TestSlingRetryAfterALostRouteWriteIsNotAFalseSuccess(t *testing.T) {
	for _, shape := range readbackCacheShapes {
		t.Run(shape.name, func(t *testing.T) {
			cache, backing, id := primedReadbackCache(t, nil)
			backing.loseWrite, backing.failReads = true, 1
			store := shape.wrap(cache)
			postSling(t, store, id)
			if cached, err := cache.Get(id); err != nil || cached.Metadata[beadmeta.RoutedToMetadataKey] != readbackTarget {
				t.Fatalf("precondition: cache = %v, %v; want it to hold the lost route", cached.Metadata, err)
			}
			backing.loseWrite = false

			rec := postSling(t, store, id)
			stored, err := backing.Store.Get(id)
			if err != nil {
				t.Fatalf("read the store: %v", err)
			}
			if got := stored.Metadata[beadmeta.RoutedToMetadataKey]; rec.Code == http.StatusOK && got != readbackTarget {
				t.Fatalf("retry status = 200 with gc.routed_to = %q in the store; body = %s", got, rec.Body.String())
			}
		})
	}
}

func TestSlingReportsARouteWriteItCannotReadBack(t *testing.T) {
	for _, shape := range readbackCacheShapes {
		t.Run(shape.name, func(t *testing.T) {
			cache, backing, id := primedReadbackCache(t, nil)
			backing.loseWrite, backing.failReads = true, 100

			rec := postSling(t, shape.wrap(cache), id)
			if rec.Code == http.StatusOK {
				t.Fatalf("status = 200, want an error: the write could not be verified; body = %s", rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), backing.readErr.Error()) {
				t.Errorf("body = %s, want it to carry the read error", rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "did not take effect") {
				t.Errorf("body = %s, a failed read must not be reported as a lost write", rec.Body.String())
			}
		})
	}
}

// A route another process cleared is still in the cache, so an "already routed"
// check that reads it answers 200 without routing the bead again.
func TestSlingRoutesABeadWhoseRouteOnlyTheCacheStillHolds(t *testing.T) {
	for _, shape := range readbackCacheShapes {
		t.Run(shape.name, func(t *testing.T) {
			cache, backing, id := primedReadbackCache(t, map[string]string{beadmeta.RoutedToMetadataKey: readbackTarget})
			if err := backing.Store.SetMetadata(id, beadmeta.RoutedToMetadataKey, ""); err != nil {
				t.Fatalf("clear the route behind the cache: %v", err)
			}

			rec := postSling(t, shape.wrap(cache), id)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
			}
			stored, err := backing.Store.Get(id)
			if err != nil {
				t.Fatalf("read the store: %v", err)
			}
			if got := stored.Metadata[beadmeta.RoutedToMetadataKey]; got != readbackTarget {
				t.Fatalf("status = 200 with gc.routed_to = %q in the store, want %q", got, readbackTarget)
			}
		})
	}
}

func TestSlingAcceptsALandedRouteWriteWhoseCacheRefreshFailed(t *testing.T) {
	for _, shape := range readbackCacheShapes {
		t.Run(shape.name, func(t *testing.T) {
			cache, backing, id := primedReadbackCache(t, nil)
			backing.failReads = 1

			rec := postSling(t, shape.wrap(cache), id)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: the write landed and the store answers again; body = %s", rec.Code, rec.Body.String())
			}
			if backing.failReads != 0 {
				t.Errorf("failReads = %d, want the cache's refresh to have failed", backing.failReads)
			}
		})
	}
}

// Force tolerates a bead the store does not have, whether the write or the
// read-back is the one to find out; without force the same answer is an error.
func TestAPIBeadRouterReadBackKeepsForceForAMissingBead(t *testing.T) {
	for _, force := range []bool{true, false} {
		cache, backing, id := primedReadbackCache(t, nil)
		backing.loseWrite = true // the write reports success on the missing bead
		if err := backing.Delete(id); err != nil {
			t.Fatalf("delete the bead behind the cache: %v", err)
		}
		err := routeDirect(t, cache, sling.RouteRequest{BeadID: id, Force: force})
		if force && err != nil {
			t.Errorf("Route(force) = %v, want nil for a bead the store does not have", err)
		}
		if !force && !errors.Is(err, beads.ErrNotFound) {
			t.Errorf("Route() = %v, want ErrNotFound", err)
		}
	}
}

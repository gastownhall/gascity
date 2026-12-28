package beads

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/rollout/gate"
)

// httpScopeDir is a scope whose .beads/metadata.json names the http backend,
// the folder `bd connect` leaves behind.
func httpScopeDir(t *testing.T, backend string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	meta := `{"database":"beads.db","backend":"` + backend + `"}`
	if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestBdStoreOffersNoConditionalWritesOnAnHTTPScope pins that a bd CLI store
// over an http (`bd connect`) scope never offers revision-fenced writes. bd
// advertises --if-revision either way, but a hosted gateway reports a cell's
// refusal of the revision check as an unknown outcome rather than a refusal, so
// a fenced write there cannot be told apart from one that may have committed.
func TestBdStoreOffersNoConditionalWritesOnAnHTTPScope(t *testing.T) {
	var calls int
	s := NewBdStore(httpScopeDir(t, "http"), func(_, _ string, _ ...string) ([]byte, error) {
		calls++
		return []byte("Flags:\n  --if-revision int   apply only at this revision\n"), nil
	})

	ok, err := s.conditionalWritesCapable()
	if ok || err != nil {
		t.Fatalf("conditionalWritesCapable = (%v, %v), want (false, nil) on an http scope", ok, err)
	}
	if calls != 0 {
		t.Fatalf("the --if-revision probe ran %d subprocesses, want none on an http scope", calls)
	}
	capable, reason := s.probeConditionalWriteCapability()
	if capable || !strings.Contains(reason, "http") {
		t.Fatalf("probeConditionalWriteCapability = (%v, %q), want incapable naming the http scope", capable, reason)
	}
	if _, _, inspected := s.inspectConditionalWriteState(); !strings.Contains(inspected, "http") {
		t.Fatalf("inspected reason = %q, want it to name the http scope", inspected)
	}

	t.Run("auto degrades to the unfenced path", func(t *testing.T) {
		s.stampConditionalWritesMode(gate.Auto, false)
		writer, diag, err := ResolveConditionalWriter(s)
		if writer != nil || err != nil || diag == nil || !strings.Contains(diag.PreflightReason, "http") {
			t.Fatalf("ResolveConditionalWriter = (%v, %+v, %v), want a degrade naming the http scope", writer, diag, err)
		}
	})
	t.Run("require refuses", func(t *testing.T) {
		s.stampConditionalWritesMode(gate.Require, false)
		_, diag, err := ResolveConditionalWriter(s)
		if !IsConditionalWritesRequired(err) || diag == nil || !strings.Contains(diag.PreflightReason, "http") {
			t.Fatalf("ResolveConditionalWriter = (%+v, %v), want a refusal naming the http scope", diag, err)
		}
	})
}

func TestBdStoreStillProbesConditionalWritesOnADoltScope(t *testing.T) {
	for _, dir := range []string{httpScopeDir(t, "dolt"), t.TempDir()} {
		var calls int
		s := NewBdStore(dir, func(_, _ string, _ ...string) ([]byte, error) {
			calls++
			return []byte("Flags:\n  --if-revision int   apply only at this revision\n"), nil
		})
		if ok, err := s.conditionalWritesCapable(); !ok || err != nil {
			t.Fatalf("scope %s: conditionalWritesCapable = (%v, %v), want (true, nil)", dir, ok, err)
		}
		if calls != 4 {
			t.Fatalf("scope %s: the probe ran %d subprocesses, want the four-verb probe", dir, calls)
		}
	}
}

// TestBdStoreConditionalVerbsSendNoFenceOnAnHTTPScope pins that a caller that
// reaches the conditional verbs directly (beads.As, bypassing the seam) still
// sends no revision-fenced bd command on an http scope: each verb refuses with
// ErrConditionalWriteUnsupported before running anything.
func TestBdStoreConditionalVerbsSendNoFenceOnAnHTTPScope(t *testing.T) {
	var calls []string
	s := NewBdStore(httpScopeDir(t, "http"), func(_, _ string, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return []byte("Flags:\n  --if-revision int   apply only at this revision\n"), nil
	})
	title := "renamed"
	if err := s.UpdateIfMatch("gc-1", 3, UpdateOpts{Title: &title}); !errors.Is(err, ErrConditionalWriteUnsupported) {
		t.Fatalf("UpdateIfMatch err = %v, want ErrConditionalWriteUnsupported", err)
	}
	if err := s.CloseIfMatch("gc-1", 3); !errors.Is(err, ErrConditionalWriteUnsupported) {
		t.Fatalf("CloseIfMatch err = %v, want ErrConditionalWriteUnsupported", err)
	}
	if err := s.DeleteIfMatch("gc-1", 3); !errors.Is(err, ErrConditionalWriteUnsupported) {
		t.Fatalf("DeleteIfMatch err = %v, want ErrConditionalWriteUnsupported", err)
	}
	if ok, err := s.CompareAndSetMetadataKey("gc-1", "k", "", "v"); ok || !errors.Is(err, ErrConditionalWriteUnsupported) {
		t.Fatalf("CompareAndSetMetadataKey = (%v, %v), want (false, ErrConditionalWriteUnsupported)", ok, err)
	}
	if len(calls) != 0 {
		t.Fatalf("bd calls = %q, want none: no probe and no fenced write on an http scope", calls)
	}
}

func TestBdStoreFollowsABeadsRedirectToAnHTTPScope(t *testing.T) {
	target := httpScopeDir(t, "http")
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".beads", "redirect"), []byte(filepath.Join(target, ".beads")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !bdScopeNamesHTTPBackend(dir) {
		t.Fatal("bdScopeNamesHTTPBackend(redirected scope) = false, want the redirect's http backend")
	}
	if bdScopeNamesHTTPBackend(httpScopeDir(t, "HTTP-ish")) {
		t.Fatal("bdScopeNamesHTTPBackend matched a backend that is not exactly http")
	}
}

// TestBdStoreInspectorReportsAnHTTPScopeBeforeAnyProbe pins that gc doctor's
// view of conditional writes shows an http scope as incapable before any write
// has run the probe: the metadata read is the whole check.
func TestBdStoreInspectorReportsAnHTTPScopeBeforeAnyProbe(t *testing.T) {
	s := NewBdStore(httpScopeDir(t, "http"), nil)
	probe, latch, reason := s.inspectConditionalWriteState()
	if probe != ConditionalWriteProbeIncapable || latch != ConditionalWriteLatchUnlatched || !strings.Contains(reason, "http") {
		t.Fatalf("inspectConditionalWriteState = (%q, %q, %q), want incapable naming the http scope", probe, latch, reason)
	}
}

func TestBdStoreConditionalRefusalOnAnHTTPScopeCarriesItsReason(t *testing.T) {
	s := NewBdStore(httpScopeDir(t, "http"), nil)
	err := s.CloseIfMatch("gc-1", 3)
	if !errors.Is(err, ErrConditionalWriteUnsupported) || !strings.Contains(err.Error(), "http") {
		t.Fatalf("CloseIfMatch err = %v, want ErrConditionalWriteUnsupported naming the http scope", err)
	}
}

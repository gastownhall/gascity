package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/rollout/gate"
	beadslib "github.com/steveyegge/beads"
)

// guardedAssignmentCall is one snapshot-fenced assignment write that cmd/gc
// makes, against a seeded row it should move.
type guardedAssignmentCall struct {
	name     string
	status   string
	assignee string
	// extra is seeded metadata beyond the routed, affinity-bound defaults.
	extra map[string]string
	// unrouted drops gc.routed_to from the seed, so a release stamps the
	// fallback route.
	unrouted bool
	// wantStatus and wantAssignee are the row once the call lands.
	wantStatus, wantAssignee string
	// wantMetadata is the metadata once the call lands; "" is cleared.
	wantMetadata map[string]string
	call         func(store beads.Store, wb beads.Bead) (landed bool, err error)
}

func (c guardedAssignmentCall) seedMetadata() map[string]string {
	metadata := map[string]string{"gc.routed_to": "worker", "gc.session_affinity": "require"}
	if c.unrouted {
		delete(metadata, "gc.routed_to")
	}
	for k, v := range c.extra {
		metadata[k] = v
	}
	return metadata
}

// guardedAssignmentCalls are the releases and the reassign that cannot take
// the release-if-current verb and so must land as ONE write fenced on the
// snapshot's status and assignee.
func guardedAssignmentCalls() []guardedAssignmentCall {
	release := func(fallback string) func(beads.Store, beads.Bead) (bool, error) {
		return func(store beads.Store, wb beads.Bead) (bool, error) {
			err := workAssignmentForStore(beads.WorkStore{Store: store}).ReleaseWorkBead(wb, fallback)
			return err == nil, err
		}
	}
	return []guardedAssignmentCall{
		{
			name: "ReleaseWorkBead/open-status-assigned", status: "open", assignee: "worker-dead",
			wantStatus: "open", wantAssignee: "",
			wantMetadata: map[string]string{"gc.session_affinity": "", "gc.routed_to": "worker"},
			call:         release(""),
		},
		{
			name: "ReleaseWorkBead/in_progress-continuation-group", status: "in_progress", assignee: "worker-dead",
			extra:      map[string]string{beadmeta.ContinuationGroupMetadataKey: "grp-1"},
			wantStatus: "open", wantAssignee: "",
			wantMetadata: map[string]string{beadmeta.ContinuationGroupMetadataKey: "", "gc.session_affinity": ""},
			call:         release(""),
		},
		{
			name: "ReassignWorkBead/in_progress", status: "in_progress", assignee: "retired-session",
			wantStatus: "in_progress", wantAssignee: "successor-session",
			wantMetadata: map[string]string{"gc.session_affinity": "require", "gc.routed_to": "worker"},
			call: func(store beads.Store, wb beads.Bead) (bool, error) {
				err := workAssignmentForStore(beads.WorkStore{Store: store}).ReassignWorkBead(wb, "successor-session")
				return err == nil, err
			},
		},
		{
			name: "releasePoolAssignmentWithRecheck/open-status-assigned", status: "open", assignee: "worker-dead",
			wantStatus: "open", wantAssignee: "",
			wantMetadata: map[string]string{"gc.session_affinity": ""},
			call: func(store beads.Store, wb beads.Bead) (bool, error) {
				return releasePoolAssignmentWithRecheck(store, wb, false), nil
			},
		},
		{
			name: "ReleaseDetachedWorkBead/in_progress-detached", status: "in_progress", assignee: "worker-dead",
			extra:      map[string]string{beadmeta.DetachedMetadataKey: "probe"},
			wantStatus: "open", wantAssignee: "",
			wantMetadata: map[string]string{beadmeta.DetachedMetadataKey: "", "gc.session_affinity": ""},
			call: func(store beads.Store, wb beads.Bead) (bool, error) {
				err := workAssignmentForStore(beads.WorkStore{Store: store}).ReleaseDetachedWorkBead(wb, "")
				return err == nil, err
			},
		},
		{
			name: "ReleaseWorkBead/in_progress-fallback-route", status: "in_progress", assignee: "worker-dead",
			unrouted: true, wantStatus: "open", wantAssignee: "",
			wantMetadata: map[string]string{beadmeta.RunTargetMetadataKey: "fallback-agent", "gc.session_affinity": ""},
			call:         release("fallback-agent"),
		},
	}
}

// openGuardedHTTPNative opens a real NativeDoltStore over a one-row backend
// through beads.OpenStoreAtForCity on a `bd connect` http scope with
// native_transport unset, so it carries the in-process library-extension
// marking: its revision fences are withheld and ResolveConditionalWriter
// degrades to nil under conditional_writes=auto.
func openGuardedHTTPNative(t *testing.T, c guardedAssignmentCall) (*beads.NativeDoltStore, *nativeGuardStorage) {
	t.Helper()
	t.Setenv("GC_BEADS_FORCE_FALLBACK", "")
	scope := writeLibraryBackendScope(t)
	raw, err := json.Marshal(c.seedMetadata())
	if err != nil {
		t.Fatal(err)
	}
	storage := &nativeGuardStorage{row: beadslib.Issue{
		ID: "gc-7", Title: "assigned work", Status: beadslib.Status(c.status),
		IssueType: beadslib.TypeTask, Assignee: c.assignee, Metadata: raw, RowVersion: 3,
	}}
	native := beads.NewNativeDoltStoreOverStorageForTest(storage)
	result, err := beads.OpenStoreAtForCity(context.Background(), beads.StoreOpenOptions{
		ScopeRoot:         scope,
		Provider:          "bd",
		ConditionalWrites: gate.Auto,
		OpenBdStore: func() (beads.Store, error) {
			t.Fatal("OpenBdStore called for an http scope that opens natively")
			return nil, nil
		},
		OpenNativeStore: func() (beads.Store, error) { return native, nil },
	})
	if err != nil {
		t.Fatalf("OpenStoreAtForCity: %v", err)
	}
	if result.Store != beads.Store(native) {
		t.Fatalf("store = %T, want the native store", result.Store)
	}
	if writer, _, err := beads.ResolveConditionalWriter(native); err != nil || writer != nil {
		t.Fatalf("ResolveConditionalWriter = (%v, %v), want (nil, nil): the in-process http store withholds its revision fences", writer, err)
	}
	if _, ok := beads.AssignmentGuardedUpdaterFor(native); !ok {
		t.Fatal("the in-process http store does not offer UpdateIfAssignment")
	}
	return native, storage
}

// TestGuardedAssignmentWrites_InProcessHTTPStoreLands is the regression for
// the in-process http work store (#10278 withheld its revision fences): each
// snapshot-fenced release and reassign used to refuse with "cannot release it
// conditionally" and leave the work assigned. Each now lands as ONE lifecycle
// update guarded on the snapshot's status and assignee, directly and through
// the CachingStore that wraps the work store in a running city.
func TestGuardedAssignmentWrites_InProcessHTTPStoreLands(t *testing.T) {
	for _, c := range guardedAssignmentCalls() {
		for _, shape := range []string{"native", "cached-native"} {
			t.Run(c.name+"/"+shape, func(t *testing.T) {
				native, storage := openGuardedHTTPNative(t, c)
				var store beads.Store = native
				if shape == "cached-native" {
					store = beads.NewCachingStoreForTest(native, nil)
				}
				wb, err := store.Get("gc-7")
				if err != nil {
					t.Fatalf("Get: %v", err)
				}
				var logs bytes.Buffer
				restore := captureLogOutput(&logs)
				landed, err := c.call(store, wb)
				restore()
				if err != nil || !landed {
					t.Fatalf("call = (landed %v, err %v), want it to land; log %q", landed, err, logs.String())
				}

				row, writes := storage.state()
				if string(row.Status) != c.wantStatus || row.Assignee != c.wantAssignee {
					t.Fatalf("row = status %q assignee %q, want %q/%q", row.Status, row.Assignee, c.wantStatus, c.wantAssignee)
				}
				var metadata map[string]string
				if err := json.Unmarshal(row.Metadata, &metadata); err != nil {
					t.Fatalf("stored metadata %s: %v", row.Metadata, err)
				}
				for key, want := range c.wantMetadata {
					if metadata[key] != want {
						t.Errorf("metadata[%q] = %q, want %q in the same write", key, metadata[key], want)
					}
				}
				updates := storage.lifecycleUpdates()
				if writes != 1 || len(updates) != 1 {
					t.Fatalf("writes = %d (lifecycle updates %d), want exactly one guarded update", writes, len(updates))
				}
				update := updates[0]
				if update.ExpectedStatus == nil || string(*update.ExpectedStatus) != c.status {
					t.Errorf("ExpectedStatus = %v, want the snapshot's %q", update.ExpectedStatus, c.status)
				}
				if update.ExpectedAssignee == nil || *update.ExpectedAssignee != c.assignee {
					t.Errorf("ExpectedAssignee = %v, want the snapshot's %q", update.ExpectedAssignee, c.assignee)
				}
				if update.ExpectedVersion != nil || update.Claim || update.ForceAssigneeTransfer || update.ForceClosePolicy || update.Provenance != "" {
					t.Errorf("update = %+v, want a plain status/assignee-guarded update", update)
				}
				if labels := update.Patch.Labels; len(labels.Add)+len(labels.Remove) > 0 || labels.Replace.Set || update.Patch.ParentID.Set {
					t.Errorf("update patch writes labels or parent: %+v", update.Patch)
				}

				if shape == "cached-native" {
					cached, err := store.Get("gc-7")
					if err != nil || cached.Status != c.wantStatus || cached.Assignee != c.wantAssignee {
						t.Fatalf("cached Get = status %q assignee %q (err %v), want %q/%q", cached.Status, cached.Assignee, err, c.wantStatus, c.wantAssignee)
					}
				}
			})
		}
	}
}

// TestGuardedAssignmentWrites_InProcessHTTPStoreLosesToAClaim is the guard
// doing its job on the same store: a fresh claim lands after the caller's
// snapshot, the guarded update misses, nothing is written, and the release is
// skipped rather than clobbering the claim.
func TestGuardedAssignmentWrites_InProcessHTTPStoreLosesToAClaim(t *testing.T) {
	c := guardedAssignmentCalls()[1] // in_progress, continuation group
	for _, shape := range []string{"native", "cached-native"} {
		t.Run(shape, func(t *testing.T) {
			native, storage := openGuardedHTTPNative(t, c)
			var store beads.Store = native
			if shape == "cached-native" {
				store = beads.NewCachingStoreForTest(native, nil)
			}
			wb, err := store.Get("gc-7")
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			storage.mu.Lock()
			storage.row.Assignee = "worker-live"
			storage.row.RowVersion++
			storage.mu.Unlock()

			var logs bytes.Buffer
			restore := captureLogOutput(&logs)
			err = workAssignmentForStore(beads.WorkStore{Store: store}).ReleaseWorkBead(wb, "")
			restore()
			if err != nil {
				t.Fatalf("ReleaseWorkBead = %v, want nil: a release lost to a claim is skipped", err)
			}
			row, writes := storage.state()
			if writes != 0 || string(row.Status) != "in_progress" || row.Assignee != "worker-live" {
				t.Fatalf("row = status %q assignee %q writes %d, want the claim untouched", row.Status, row.Assignee, writes)
			}
			if !strings.Contains(logs.String(), "assignment changed") {
				t.Fatalf("log output = %q, want the lost race logged as a skip", logs.String())
			}
		})
	}
}

// TestGuardedAssignmentWrites_BdStoreOverHTTPScopeLands is the control: the
// same calls on BdStore over the same scope (native_transport=off) land as
// one `bd update --if-status --if-assignee`.
func TestGuardedAssignmentWrites_BdStoreOverHTTPScopeLands(t *testing.T) {
	for _, c := range guardedAssignmentCalls() {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("GC_BEADS_FORCE_FALLBACK", "")
			scope := writeLibraryBackendScope(t)
			ledger := newBdGuardLedger(c.status, c.assignee, c.extra)
			if c.unrouted {
				delete(ledger.bead.Metadata, "gc.routed_to")
			}
			result, err := beads.OpenStoreAtForCity(context.Background(), beads.StoreOpenOptions{
				ScopeRoot:         scope,
				Provider:          "bd",
				ConditionalWrites: gate.Auto,
				NativeTransport:   beads.NativeTransportOff,
				OpenBdStore: func() (beads.Store, error) {
					return beads.NewBdStoreWithPrefix(scope, ledger.run, "bd"), nil
				},
				OpenNativeStore: func() (beads.Store, error) {
					t.Fatal("OpenNativeStore called with native_transport=off")
					return nil, nil
				},
			})
			if err != nil {
				t.Fatalf("OpenStoreAtForCity: %v", err)
			}
			store := result.Store
			if _, ok := store.(*beads.BdStore); !ok {
				t.Fatalf("store = %T, want *beads.BdStore", store)
			}
			landed, err := c.call(store, ledger.row())
			if err != nil || !landed {
				t.Fatalf("call = (landed %v, err %v), want it to land; bd updates %v", landed, err, ledger.updates)
			}
			got := ledger.row()
			if got.Status != c.wantStatus || got.Assignee != c.wantAssignee {
				t.Fatalf("row = status %q assignee %q, want %q/%q", got.Status, got.Assignee, c.wantStatus, c.wantAssignee)
			}
			if len(ledger.updates) != 1 || !hasBdFlag(ledger.updates[0], "--if-status") || !hasBdFlag(ledger.updates[0], "--if-assignee") {
				t.Fatalf("bd updates = %v, want exactly one guarded update", ledger.updates)
			}
		})
	}
}

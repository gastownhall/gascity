package beads

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/rollout/gate"
	beadslib "github.com/steveyegge/beads"
	"github.com/steveyegge/beads/issueops"
)

// NativeDoltStore.UpdateIfAssignment is the status-and-assignee guarded write
// the snapshot-fenced release and reassign paths (cmd/gc's
// releaseAssignmentFenced) take where the store offers no revision fence. A
// store opened through the library-extension arm (an http `bd connect` scope
// in process) withholds its revision fences, so without this method every
// such release or reassign was refused and the work stayed assigned to a dead
// session.

// seedAssignedForUpdateIfAssignment creates a bead and stamps it with status,
// assignee and metadata through the unconditional Update.
func seedAssignedForUpdateIfAssignment(t *testing.T, store *NativeDoltStore, status, assignee string, metadata map[string]string) Bead {
	t.Helper()
	b := mustCreateForDegrade(t, store, "assigned work")
	opts := UpdateOpts{Status: &status, Metadata: metadata}
	if assignee != "" {
		opts.Assignee = &assignee
	}
	if err := store.Update(b.ID, opts); err != nil {
		t.Fatalf("seeding %s: %v", b.ID, err)
	}
	got, err := store.Get(b.ID)
	if err != nil {
		t.Fatalf("Get seeded %s: %v", b.ID, err)
	}
	return got
}

func mustGetForUpdateIfAssignment(t *testing.T, store Store, id string) Bead {
	t.Helper()
	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get(%s): %v", id, err)
	}
	return got
}

// releaseOptsForTest is the shape a tier-2 release sends: back to open,
// unassigned, with the claim's metadata cleared in the same write.
func releaseOptsForTest() UpdateOpts {
	open := "open"
	empty := ""
	return UpdateOpts{
		Status:   &open,
		Assignee: &empty,
		Metadata: map[string]string{
			beadmeta.ContinuationGroupMetadataKey: "",
			"gc.session_affinity":                 "",
		},
	}
}

func TestNativeUpdateIfAssignmentIsOfferedOnALibraryExtensionStore(t *testing.T) {
	native := openLibraryExtensionNativeForTest(t, newNativeDoltMemStorage(), gate.Auto)
	if _, ok := AssignmentGuardedUpdaterFor(native); !ok {
		t.Fatal("AssignmentGuardedUpdaterFor(library-extension native store) = false, want the guarded update offered")
	}
	// The revision fences stay withheld: the guarded update is not one.
	if writer, _, err := ResolveConditionalWriter(native); err != nil || writer != nil {
		t.Fatalf("ResolveConditionalWriter = (%v, %v), want (nil, nil): the revision fences must stay withheld", writer, err)
	}
	// The conformance fixtures are the same type; without the method their
	// UpdateIfAssignment rows skip, and a skip reports as a pass.
	for _, fixture := range []Store{NewNativeDoltStoreForConformance(), NewLibraryExtensionNativeDoltStoreForConformance()} {
		if _, ok := AssignmentGuardedUpdaterFor(fixture); !ok {
			t.Fatalf("%T conformance fixture is not an AssignmentGuardedUpdater; its UpdateIfAssignment rows would skip", fixture)
		}
	}
	cache := NewCachingStoreForTest(native, nil)
	if _, ok := AssignmentGuardedUpdaterFor(cache); !ok {
		t.Fatal("AssignmentGuardedUpdaterFor(CachingStore over the native store) = false, want it forwarded")
	}
}

func TestNativeUpdateIfAssignmentReleasesAMatchingClaim(t *testing.T) {
	native := openLibraryExtensionNativeForTest(t, newNativeDoltMemStorage(), gate.Auto)
	b := seedAssignedForUpdateIfAssignment(t, native, "in_progress", "worker-dead", map[string]string{
		beadmeta.ContinuationGroupMetadataKey: "grp-1",
		"gc.session_affinity":                 "require",
		"gc.routed_to":                        "worker",
	})

	updated, err := native.UpdateIfAssignment(b.ID, "in_progress", "worker-dead", releaseOptsForTest())
	if err != nil || !updated {
		t.Fatalf("UpdateIfAssignment = (%v, %v), want (true, nil)", updated, err)
	}
	got := mustGetForUpdateIfAssignment(t, native, b.ID)
	if got.Status != "open" || got.Assignee != "" {
		t.Fatalf("row = status %q assignee %q, want open and unassigned", got.Status, got.Assignee)
	}
	if got.Metadata[beadmeta.ContinuationGroupMetadataKey] != "" || got.Metadata["gc.session_affinity"] != "" {
		t.Fatalf("metadata = %v, want the claim's keys cleared in the same write", got.Metadata)
	}
	if got.Metadata["gc.routed_to"] != "worker" {
		t.Fatalf("metadata = %v, want keys the update does not name kept", got.Metadata)
	}
}

func TestNativeUpdateIfAssignmentReassignsAMatchingClaim(t *testing.T) {
	native := openLibraryExtensionNativeForTest(t, newNativeDoltMemStorage(), gate.Auto)
	b := seedAssignedForUpdateIfAssignment(t, native, "in_progress", "retired-session", nil)
	successor := "successor-session"

	updated, err := native.UpdateIfAssignment(b.ID, "in_progress", "retired-session", UpdateOpts{Assignee: &successor})
	if err != nil || !updated {
		t.Fatalf("UpdateIfAssignment = (%v, %v), want (true, nil)", updated, err)
	}
	got := mustGetForUpdateIfAssignment(t, native, b.ID)
	if got.Status != "in_progress" || got.Assignee != successor {
		t.Fatalf("row = status %q assignee %q, want in_progress and %q", got.Status, got.Assignee, successor)
	}
}

// An empty expected assignee is the "unassigned" guard, never "no check".
func TestNativeUpdateIfAssignmentEmptyExpectedAssigneeMeansUnassigned(t *testing.T) {
	native := openLibraryExtensionNativeForTest(t, newNativeDoltMemStorage(), gate.Auto)
	closed := "closed"

	unassigned := mustCreateForDegrade(t, native, "unassigned")
	updated, err := native.UpdateIfAssignment(unassigned.ID, "open", "", UpdateOpts{Status: &closed})
	if err != nil || !updated {
		t.Fatalf("UpdateIfAssignment(unassigned) = (%v, %v), want (true, nil)", updated, err)
	}
	if got := mustGetForUpdateIfAssignment(t, native, unassigned.ID); got.Status != "closed" {
		t.Fatalf("status = %q, want closed", got.Status)
	}

	held := seedAssignedForUpdateIfAssignment(t, native, "open", "worker-1", nil)
	updated, err = native.UpdateIfAssignment(held.ID, "open", "", UpdateOpts{Status: &closed})
	if err != nil || updated {
		t.Fatalf("UpdateIfAssignment(held, expect unassigned) = (%v, %v), want (false, nil)", updated, err)
	}
	if got := mustGetForUpdateIfAssignment(t, native, held.ID); got.Status != "open" || got.Assignee != "worker-1" {
		t.Fatalf("row = status %q assignee %q, want it untouched", got.Status, got.Assignee)
	}
}

func TestNativeUpdateIfAssignmentGuardMissWritesNothing(t *testing.T) {
	cases := []struct {
		name             string
		expectedStatus   string
		expectedAssignee string
	}{
		{"status moved", "open", "worker-dead"},
		{"assignee moved", "in_progress", "someone-else"},
		{"both moved", "blocked", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			native := openLibraryExtensionNativeForTest(t, newNativeDoltMemStorage(), gate.Auto)
			b := seedAssignedForUpdateIfAssignment(t, native, "in_progress", "worker-dead", map[string]string{"gc.session_affinity": "require"})

			updated, err := native.UpdateIfAssignment(b.ID, tc.expectedStatus, tc.expectedAssignee, releaseOptsForTest())
			if err != nil || updated {
				t.Fatalf("UpdateIfAssignment = (%v, %v), want (false, nil): the mismatch answer", updated, err)
			}
			got := mustGetForUpdateIfAssignment(t, native, b.ID)
			if got.Status != "in_progress" || got.Assignee != "worker-dead" || got.Metadata["gc.session_affinity"] != "require" {
				t.Fatalf("row = status %q assignee %q metadata %v, want it untouched", got.Status, got.Assignee, got.Metadata)
			}
		})
	}
}

// A retried write whose first attempt committed misses the guard, and the
// readback recognizes the update as already landed.
func TestNativeUpdateIfAssignmentRetryOfALandedUpdateReportsLanded(t *testing.T) {
	native := openLibraryExtensionNativeForTest(t, newNativeDoltMemStorage(), gate.Auto)
	b := seedAssignedForUpdateIfAssignment(t, native, "in_progress", "worker-dead", map[string]string{"gc.session_affinity": "require"})

	for attempt := 1; attempt <= 2; attempt++ {
		updated, err := native.UpdateIfAssignment(b.ID, "in_progress", "worker-dead", releaseOptsForTest())
		if err != nil || !updated {
			t.Fatalf("attempt %d: UpdateIfAssignment = (%v, %v), want (true, nil)", attempt, updated, err)
		}
	}

	successor := "successor-session"
	reassign := seedAssignedForUpdateIfAssignment(t, native, "in_progress", "retired-session", nil)
	for attempt := 1; attempt <= 2; attempt++ {
		updated, err := native.UpdateIfAssignment(reassign.ID, "in_progress", "retired-session", UpdateOpts{Assignee: &successor})
		if err != nil || !updated {
			t.Fatalf("reassign attempt %d: UpdateIfAssignment = (%v, %v), want (true, nil)", attempt, updated, err)
		}
	}
}

// The readback reports success only when EVERY field the call sets is already
// there. A row that matches the status and assignee but not the rest is a
// miss.
func TestNativeUpdateIfAssignmentPartialMatchOnReadbackIsAMiss(t *testing.T) {
	open := "open"
	empty := ""
	title := "renamed"
	priority := 1
	cases := []struct {
		name string
		// row is what another actor left behind; the guard (in_progress,
		// worker-dead) no longer matches it.
		rowStatus, rowAssignee string
		rowMetadata            map[string]string
		opts                   UpdateOpts
	}{
		{"status differs", "in_progress", "", nil, UpdateOpts{Status: &open, Assignee: &empty}},
		{"assignee differs", "open", "worker-new", nil, UpdateOpts{Status: &open, Assignee: &empty}},
		{"metadata not cleared", "open", "", map[string]string{"gc.session_affinity": "require"}, releaseOptsForTest()},
		{"metadata value differs", "open", "", map[string]string{"gc.routed_to": "other"}, UpdateOpts{Status: &open, Metadata: map[string]string{"gc.routed_to": "worker"}}},
		{"title differs", "open", "", nil, UpdateOpts{Status: &open, Title: &title}},
		{"priority differs", "open", "", nil, UpdateOpts{Status: &open, Priority: &priority}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			native := openLibraryExtensionNativeForTest(t, newNativeDoltMemStorage(), gate.Auto)
			b := seedAssignedForUpdateIfAssignment(t, native, tc.rowStatus, tc.rowAssignee, tc.rowMetadata)
			before := mustGetForUpdateIfAssignment(t, native, b.ID)

			updated, err := native.UpdateIfAssignment(b.ID, "in_progress", "worker-dead", tc.opts)
			if err != nil || updated {
				t.Fatalf("UpdateIfAssignment = (%v, %v), want (false, nil): the row does not hold the whole update", updated, err)
			}
			after := mustGetForUpdateIfAssignment(t, native, b.ID)
			if after.Status != before.Status || after.Assignee != before.Assignee || after.Title != before.Title || priorityOf(after) != priorityOf(before) {
				t.Fatalf("row moved on a miss: before %+v after %+v", before, after)
			}
		})
	}
}

func TestNativeUpdateIfAssignmentUnresolvableIDIsAMiss(t *testing.T) {
	native := openLibraryExtensionNativeForTest(t, newNativeDoltMemStorage(), gate.Auto)
	empty := ""
	updated, err := native.UpdateIfAssignment("gc-does-not-exist", "in_progress", "worker-dead", UpdateOpts{Assignee: &empty})
	if err != nil || updated {
		t.Fatalf("UpdateIfAssignment(missing) = (%v, %v), want (false, nil)", updated, err)
	}
}

// Labels, a parent change and UnsetMetadata are outside the guard, so they
// are refused before anything is sent, as every other implementation refuses
// them. So are an empty update and a missing expected status.
func TestNativeUpdateIfAssignmentRefusesWhatTheGuardDoesNotCover(t *testing.T) {
	empty := ""
	parent := "gc-parent"
	cases := []struct {
		name           string
		expectedStatus string
		opts           UpdateOpts
		field          string
		wantEmpty      bool
	}{
		{name: "labels", expectedStatus: "in_progress", opts: UpdateOpts{Assignee: &empty, Labels: []string{"x"}}, field: "labels"},
		{name: "remove labels", expectedStatus: "in_progress", opts: UpdateOpts{Assignee: &empty, RemoveLabels: []string{"x"}}, field: "remove_labels"},
		{name: "parent", expectedStatus: "in_progress", opts: UpdateOpts{Assignee: &empty, ParentID: &parent}, field: "parent_id"},
		{name: "clear parent", expectedStatus: "in_progress", opts: UpdateOpts{Assignee: &empty, ParentID: &empty}, field: "parent_id"},
		{name: "unset metadata", expectedStatus: "in_progress", opts: UpdateOpts{Assignee: &empty, UnsetMetadata: []string{"k"}}, field: "unset_metadata"},
		{name: "empty update", expectedStatus: "in_progress", opts: UpdateOpts{}, wantEmpty: true},
		{name: "no expected status", expectedStatus: " ", opts: UpdateOpts{Assignee: &empty}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			storage := &recordingLifecycleStorage{nativeDoltMemStorage: newNativeDoltMemStorage()}
			native := newNativeDoltStoreForTest(storage)
			native.markLibraryExtensionStore()
			b := seedAssignedForUpdateIfAssignment(t, native, "in_progress", "worker-dead", nil)
			storage.reset()

			updated, err := native.UpdateIfAssignment(b.ID, tc.expectedStatus, "worker-dead", tc.opts)
			if err == nil || updated {
				t.Fatalf("UpdateIfAssignment = (%v, %v), want a refusal", updated, err)
			}
			var fieldErr *ConditionalUpdateFieldUnsupportedError
			switch {
			case tc.field != "":
				if !errors.As(err, &fieldErr) || fieldErr.Field != tc.field {
					t.Fatalf("err = %v, want ConditionalUpdateFieldUnsupportedError naming %q", err, tc.field)
				}
			case tc.wantEmpty:
				if !errors.Is(err, ErrEmptyConditionalUpdate) {
					t.Fatalf("err = %v, want ErrEmptyConditionalUpdate", err)
				}
			}
			if n := len(storage.requests()); n != 0 {
				t.Fatalf("lifecycle updates sent = %d, want none for a refused update", n)
			}
			got := mustGetForUpdateIfAssignment(t, native, b.ID)
			if got.Status != "in_progress" || got.Assignee != "worker-dead" || len(got.Labels) != 0 {
				t.Fatalf("row = %+v, want it untouched", got)
			}
		})
	}
}

// The request carries both guards (the empty assignee as a real guard), no
// force member, and no Provenance, which the http client refuses on the plain
// update door.
func TestNativeUpdateIfAssignmentSendsOneGuardedPlainUpdate(t *testing.T) {
	storage := &recordingLifecycleStorage{nativeDoltMemStorage: newNativeDoltMemStorage()}
	native := newNativeDoltStoreForTest(storage)
	native.markLibraryExtensionStore()
	b := mustCreateForDegrade(t, native, "unassigned")
	storage.reset()
	closed := "closed"

	updated, err := native.UpdateIfAssignment(b.ID, " open ", " ", UpdateOpts{Status: &closed})
	if err != nil || !updated {
		t.Fatalf("UpdateIfAssignment = (%v, %v), want (true, nil)", updated, err)
	}
	reqs := storage.requests()
	if len(reqs) != 1 {
		t.Fatalf("lifecycle updates = %d, want exactly one", len(reqs))
	}
	req := reqs[0]
	if req.ExpectedStatus == nil || *req.ExpectedStatus != "open" {
		t.Errorf("ExpectedStatus = %v, want open", req.ExpectedStatus)
	}
	if req.ExpectedAssignee == nil || *req.ExpectedAssignee != "" {
		t.Errorf("ExpectedAssignee = %v, want a non-nil empty guard (unassigned)", req.ExpectedAssignee)
	}
	if req.ExpectedVersion != nil {
		t.Errorf("ExpectedVersion = %v, want none: the revision fences stay withheld", *req.ExpectedVersion)
	}
	if req.ForceAssigneeTransfer || req.ForceClosePolicy || req.ForceNotesOverwrite || req.Claim {
		t.Errorf("request carries a force member or a claim: %+v", req)
	}
	if req.Provenance != "" {
		t.Errorf("Provenance = %q, want none on the plain door", req.Provenance)
	}
	if !req.Patch.Status.Set || req.Patch.Status.Value != "closed" {
		t.Errorf("Patch.Status = %+v, want closed", req.Patch.Status)
	}
}

// A backend that cannot express the guard refuses it typed; the store reports
// ErrConditionalWriteUnsupported so the caller refuses rather than writes
// blind.
func TestNativeUpdateIfAssignmentBackendRefusalIsConditionalWriteUnsupported(t *testing.T) {
	for _, capability := range []string{"", "issues.update"} {
		t.Run("capability="+capability, func(t *testing.T) {
			storage := &recordingLifecycleStorage{nativeDoltMemStorage: newNativeDoltMemStorage()}
			native := newNativeDoltStoreForTest(storage)
			native.markLibraryExtensionStore()
			b := seedAssignedForUpdateIfAssignment(t, native, "in_progress", "worker-dead", nil)
			storage.refuse = &beadslib.ErrUnsupported{Op: "IssueLifecycle.Update", Backend: "http", Capability: capability}

			updated, err := native.UpdateIfAssignment(b.ID, "in_progress", "worker-dead", releaseOptsForTest())
			if updated || !IsConditionalWriteUnsupported(err) {
				t.Fatalf("UpdateIfAssignment = (%v, %v), want (false, ErrConditionalWriteUnsupported)", updated, err)
			}
			storage.refuse = nil
			got := mustGetForUpdateIfAssignment(t, native, b.ID)
			if got.Status != "in_progress" || got.Assignee != "worker-dead" {
				t.Fatalf("row = status %q assignee %q, want it untouched", got.Status, got.Assignee)
			}
		})
	}
}

func TestNativeUpdateIfAssignmentThroughCachingStoreRefreshesTheRow(t *testing.T) {
	native := openLibraryExtensionNativeForTest(t, newNativeDoltMemStorage(), gate.Auto)
	b := seedAssignedForUpdateIfAssignment(t, native, "in_progress", "worker-dead", map[string]string{"gc.session_affinity": "require"})
	cache := NewCachingStoreForTest(native, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}

	updated, err := cache.UpdateIfAssignment(b.ID, "in_progress", "worker-dead", releaseOptsForTest())
	if err != nil || !updated {
		t.Fatalf("CachingStore.UpdateIfAssignment = (%v, %v), want (true, nil)", updated, err)
	}
	got := mustGetForUpdateIfAssignment(t, cache, b.ID)
	if got.Status != "open" || got.Assignee != "" || got.Metadata["gc.session_affinity"] != "" {
		t.Fatalf("cached row = status %q assignee %q metadata %v, want the release", got.Status, got.Assignee, got.Metadata)
	}

	// A miss through the cache writes nothing and leaves the backing as is.
	successor := "successor-session"
	updated, err = cache.UpdateIfAssignment(b.ID, "in_progress", "worker-dead", UpdateOpts{Assignee: &successor})
	if err != nil || updated {
		t.Fatalf("CachingStore.UpdateIfAssignment(miss) = (%v, %v), want (false, nil)", updated, err)
	}
	if got := mustGetForUpdateIfAssignment(t, native, b.ID); got.Status != "open" || got.Assignee != "" {
		t.Fatalf("backing row = status %q assignee %q after a miss, want it left open and unassigned", got.Status, got.Assignee)
	}
	if got := mustGetForUpdateIfAssignment(t, cache, b.ID); got.Assignee != "" {
		t.Fatalf("cached row assignee = %q after a miss, want unassigned", got.Assignee)
	}
}

// recordingLifecycleStorage records every lifecycle Update request and can
// refuse them typed, the way the http client refuses a member it cannot send.
type recordingLifecycleStorage struct {
	*nativeDoltMemStorage
	mu     sync.Mutex
	seen   []issueops.UpdateRequest
	refuse *beadslib.ErrUnsupported
}

func (s *recordingLifecycleStorage) IssueLifecycle() (issueops.Lifecycle, error) {
	inner, err := s.nativeDoltMemStorage.IssueLifecycle()
	if err != nil {
		return nil, err
	}
	return recordingLifecycle{Lifecycle: inner, storage: s}, nil
}

func (s *recordingLifecycleStorage) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = nil
}

func (s *recordingLifecycleStorage) requests() []issueops.UpdateRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]issueops.UpdateRequest(nil), s.seen...)
}

type recordingLifecycle struct {
	issueops.Lifecycle
	storage *recordingLifecycleStorage
}

func (l recordingLifecycle) Update(ctx context.Context, req issueops.UpdateRequest) (issueops.UpdateResult, error) {
	l.storage.mu.Lock()
	l.storage.seen = append(l.storage.seen, req)
	refuse := l.storage.refuse
	l.storage.mu.Unlock()
	if refuse != nil {
		return issueops.UpdateResult{}, refuse
	}
	return l.Lifecycle.Update(ctx, req)
}

func priorityOf(b Bead) int {
	if b.Priority == nil {
		return -1
	}
	return *b.Priority
}

package beadmail

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/mail"
)

// readMailSeed builds a seed Bead for NewMemStoreFrom representing an open read
// message bead created at createdAt. opts mutate the bead (e.g. drop the "read"
// label or mark it closed) so a single helper covers every candidate variant.
func readMailSeed(id string, createdAt time.Time, opts ...func(*beads.Bead)) beads.Bead {
	b := beads.Bead{
		ID:        id,
		Type:      "message",
		Status:    "open",
		Labels:    []string{"read"},
		CreatedAt: createdAt,
	}
	for _, opt := range opts {
		opt(&b)
	}
	return b
}

// closeErrStore errors on Close for the configured IDs, exercising the
// per-bead (non-fatal) error path of the retention sweep.
type closeErrStore struct {
	*beads.MemStore
	failClose map[string]error
}

func (s closeErrStore) Close(id string) error {
	if err, ok := s.failClose[id]; ok {
		return err
	}
	return s.MemStore.Close(id)
}

// listErrStore errors on any message-typed List, exercising the fatal
// candidate-listing error path of the retention sweep.
type listErrStore struct {
	*beads.MemStore
	err error
}

func (s listErrStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Type == "message" {
		return nil, s.err
	}
	return s.MemStore.List(query)
}

// deleteTrackStore records every successful Delete and can be told to fail a
// specific ID, mirroring the wisp-GC test double for the purge path.
type deleteTrackStore struct {
	*beads.MemStore
	failDelete map[string]error
	// getErrors injects a live-read failure for a specific ID so tests can
	// exercise the pre-delete re-verify's error branch.
	getErrors map[string]error
	deleted   []string
}

func (s *deleteTrackStore) Get(id string) (beads.Bead, error) {
	if err, ok := s.getErrors[id]; ok {
		return beads.Bead{}, err
	}
	return s.MemStore.Get(id)
}

func (s *deleteTrackStore) Delete(id string) error {
	if err, ok := s.failDelete[id]; ok {
		return err
	}
	if err := s.MemStore.Delete(id); err != nil {
		return err
	}
	s.deleted = append(s.deleted, id)
	return nil
}

func TestSweepReadMessagesBefore_ClosesAgedReadMailWithReason(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now
	old := now.Add(-time.Minute)
	fresh := now.Add(time.Minute)

	seed := []beads.Bead{
		readMailSeed("old-1", old),
		readMailSeed("old-2", old),
		readMailSeed("fresh", fresh),
		readMailSeed("unread", old, func(b *beads.Bead) { b.Labels = nil }),
		readMailSeed("already-closed", old, func(b *beads.Bead) { b.Status = "closed" }),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)
	mailStore := beads.MailStore{Store: store}

	const reason = "mail gc-swept: test retention reason padded to length"
	closed, closeErrs, listErr := SweepReadMessagesBefore(mailStore, cutoff, 0, reason)
	if listErr != nil {
		t.Fatalf("unexpected list error: %v", listErr)
	}
	if len(closeErrs) != 0 {
		t.Fatalf("unexpected per-bead errors: %v", closeErrs)
	}
	if closed != 2 {
		t.Fatalf("closed = %d, want 2", closed)
	}

	for _, id := range []string{"old-1", "old-2"} {
		b, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if b.Status != "closed" {
			t.Errorf("%s status = %q, want closed", id, b.Status)
		}
		if got := b.Metadata["close_reason"]; got != reason {
			t.Errorf("%s close_reason = %q, want %q", id, got, reason)
		}
	}

	for _, id := range []string{"fresh", "unread"} {
		b, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if b.Status != "open" {
			t.Errorf("%s status = %q, want open (must not be swept)", id, b.Status)
		}
		if _, ok := b.Metadata["close_reason"]; ok {
			t.Errorf("%s unexpectedly stamped close_reason", id)
		}
	}
}

// TestSweepReadMessagesBefore_SkipsMessageUnreadAfterSnapshot is the
// regression test for gastownhall/gascity#8201: the candidate List() above
// can answer from the CachingStore's stale view. A message the user just
// un-read inside the cache window — after the read:true snapshot was taken
// but before the sweep reaches it — must not be closed on the strength of
// that stale snapshot.
func TestSweepReadMessagesBefore_SkipsMessageUnreadAfterSnapshot(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now
	old := now.Add(-time.Minute)

	seed := []beads.Bead{readMailSeed("unread-after-snapshot", old)}
	underlying := &deleteTrackStore{MemStore: beads.NewMemStoreFrom(100, seed, nil), failDelete: map[string]error{}}
	store := &staleListStore{deleteTrackStore: underlying, snapshot: seed}

	// Simulate the user un-reading the message inside the cache window: the
	// live store now disagrees with the stale read snapshot List returns.
	if err := underlying.Update("unread-after-snapshot", beads.UpdateOpts{
		RemoveLabels: []string{"read"},
		Metadata:     map[string]string{mail.ReadMetadataKey: "false"},
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	mailStore := beads.MailStore{Store: store}
	const reason = "mail gc-swept: test retention reason padded to length"
	closed, closeErrs, listErr := SweepReadMessagesBefore(mailStore, cutoff, 0, reason)
	if listErr != nil {
		t.Fatalf("unexpected list error: %v", listErr)
	}
	if len(closeErrs) != 0 {
		t.Fatalf("unexpected per-bead errors: %v", closeErrs)
	}
	if closed != 0 {
		t.Fatalf("closed = %d, want 0 (message was un-read after the snapshot)", closed)
	}
	b, err := underlying.Get("unread-after-snapshot")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if b.Status != "open" {
		t.Errorf("status = %q, want open (must not be swept)", b.Status)
	}
	if _, ok := b.Metadata["close_reason"]; ok {
		t.Errorf("unexpectedly stamped close_reason")
	}
}

// TestSweepReadMessagesBefore_SkipsMessageGoneAfterSnapshot asserts a
// candidate that no longer exists live (deleted by a concurrent path between
// the snapshot and this sweep) is skipped rather than erroring the whole
// sweep, and does not consume the close limit.
func TestSweepReadMessagesBefore_SkipsMessageGoneAfterSnapshot(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now
	old := now.Add(-time.Minute)

	seed := []beads.Bead{
		readMailSeed("gone-after-snapshot", old),
		readMailSeed("still-here", old),
	}
	underlying := &deleteTrackStore{MemStore: beads.NewMemStoreFrom(100, seed, nil), failDelete: map[string]error{}}
	store := &staleListStore{deleteTrackStore: underlying, snapshot: seed}

	if err := underlying.MemStore.Delete("gone-after-snapshot"); err != nil {
		t.Fatalf("seed delete: %v", err)
	}

	mailStore := beads.MailStore{Store: store}
	const reason = "mail gc-swept: test retention reason padded to length"
	closed, closeErrs, listErr := SweepReadMessagesBefore(mailStore, cutoff, 1, reason)
	if listErr != nil {
		t.Fatalf("unexpected list error: %v", listErr)
	}
	if len(closeErrs) != 0 {
		t.Fatalf("unexpected per-bead errors: %v", closeErrs)
	}
	if closed != 1 {
		t.Fatalf("closed = %d, want 1 (gone candidate must not consume the limit)", closed)
	}
	b, err := underlying.Get("still-here")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if b.Status != "closed" {
		t.Errorf("still-here status = %q, want closed", b.Status)
	}
}

func TestSweepReadMessagesBefore_LimitCapsCloses(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	old := now.Add(-time.Minute)

	seed := []beads.Bead{
		readMailSeed("old-1", old),
		readMailSeed("old-2", old),
		readMailSeed("old-3", old),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)
	mailStore := beads.MailStore{Store: store}

	closed, closeErrs, listErr := SweepReadMessagesBefore(mailStore, now, 2, "reason padded to twenty plus characters")
	if listErr != nil || len(closeErrs) != 0 {
		t.Fatalf("unexpected errors: list=%v perBead=%v", listErr, closeErrs)
	}
	if closed != 2 {
		t.Fatalf("closed = %d, want 2 (limit)", closed)
	}

	openCount := 0
	all, err := store.List(beads.ListQuery{Type: "message", Label: "read", TierMode: beads.TierBoth})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range all {
		if b.Status == "open" {
			openCount++
		}
	}
	if openCount != 1 {
		t.Fatalf("open read beads = %d, want 1 (limit left one)", openCount)
	}
}

func TestSweepReadMessagesBefore_PerBeadCloseErrorIsCollected(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	old := now.Add(-time.Minute)

	// good is older so the created_asc sweep visits it first; both are aged.
	seed := []beads.Bead{
		readMailSeed("good", old.Add(-time.Minute)),
		readMailSeed("bad", old),
	}
	base := beads.NewMemStoreFrom(100, seed, nil)
	store := closeErrStore{MemStore: base, failClose: map[string]error{"bad": errors.New("close boom")}}
	mailStore := beads.MailStore{Store: store}

	closed, closeErrs, listErr := SweepReadMessagesBefore(mailStore, now, 0, "reason padded to twenty plus characters")
	if listErr != nil {
		t.Fatalf("unexpected list error: %v", listErr)
	}
	if closed != 1 {
		t.Fatalf("closed = %d, want 1 (good only)", closed)
	}
	if len(closeErrs) != 1 {
		t.Fatalf("closeErrs = %v, want exactly one", closeErrs)
	}
	if got := closeErrs[0].Error(); !strings.Contains(got, "bad") || !strings.Contains(got, "close boom") {
		t.Fatalf("closeErrs[0] = %q, want it to name the bead and the close failure", got)
	}
}

func TestSweepReadMessagesBefore_ListErrorIsFatal(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	store := listErrStore{MemStore: beads.NewMemStore(), err: errors.New("store down")}
	mailStore := beads.MailStore{Store: store}

	closed, closeErrs, listErr := SweepReadMessagesBefore(mailStore, now, 0, "reason padded to twenty plus characters")
	if listErr == nil {
		t.Fatal("expected fatal list error")
	}
	if closed != 0 || len(closeErrs) != 0 {
		t.Fatalf("closed=%d closeErrs=%v, want zero on list failure", closed, closeErrs)
	}
}

func TestCountReadMessagesBefore_CountsWithoutMutating(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	old := now.Add(-time.Minute)
	fresh := now.Add(time.Minute)

	seed := []beads.Bead{
		readMailSeed("old-1", old),
		readMailSeed("old-2", old),
		readMailSeed("fresh", fresh),
		readMailSeed("unread", old, func(b *beads.Bead) { b.Labels = nil }),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)
	mailStore := beads.MailStore{Store: store}

	count, err := CountReadMessagesBefore(mailStore, now, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}

	// No mutation: every seeded bead is still open.
	for _, id := range []string{"old-1", "old-2", "fresh", "unread"} {
		b, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if b.Status != "open" {
			t.Errorf("%s status = %q, count must not mutate", id, b.Status)
		}
	}
}

func TestCountReadMessagesBefore_LimitCapsCount(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	old := now.Add(-time.Minute)
	seed := []beads.Bead{
		readMailSeed("old-1", old),
		readMailSeed("old-2", old),
		readMailSeed("old-3", old),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)
	mailStore := beads.MailStore{Store: store}

	count, err := CountReadMessagesBefore(mailStore, now, 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, want 2 (limit)", count)
	}
}

// unreadMailSeed builds an open message bead without the "read" label.
func unreadMailSeed(id string, createdAt time.Time) beads.Bead {
	return readMailSeed(id, createdAt, func(b *beads.Bead) { b.Labels = nil })
}

func TestCountUnreadMessagesBefore_CountsWithoutMutating(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	old := now.Add(-time.Minute)
	fresh := now.Add(time.Minute)

	seed := []beads.Bead{
		unreadMailSeed("old-1", old),
		unreadMailSeed("old-2", old),
		unreadMailSeed("fresh", fresh),
		readMailSeed("read", old),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)
	mailStore := beads.MailStore{Store: store}

	count, err := CountUnreadMessagesBefore(mailStore, now, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}

	// No mutation: every seeded bead is still open.
	for _, id := range []string{"old-1", "old-2", "fresh", "read"} {
		b, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if b.Status != "open" {
			t.Errorf("%s status = %q, count must not mutate", id, b.Status)
		}
	}
}

func TestCountUnreadMessagesBefore_LimitCapsCount(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	old := now.Add(-time.Minute)
	seed := []beads.Bead{
		unreadMailSeed("old-1", old),
		unreadMailSeed("old-2", old),
		unreadMailSeed("old-3", old),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)
	mailStore := beads.MailStore{Store: store}

	count, err := CountUnreadMessagesBefore(mailStore, now, 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, want 2 (limit)", count)
	}
}

func TestSweepUnreadMessagesBefore_PerBeadCloseErrorIsCollected(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	old := now.Add(-time.Minute)

	// good is older so the created_asc sweep visits it first; both are aged.
	seed := []beads.Bead{
		unreadMailSeed("good", old.Add(-time.Minute)),
		unreadMailSeed("bad", old),
	}
	base := beads.NewMemStoreFrom(100, seed, nil)
	store := closeErrStore{MemStore: base, failClose: map[string]error{"bad": errors.New("close boom")}}
	mailStore := beads.MailStore{Store: store}

	closed, closeErrs, listErr := SweepUnreadMessagesBefore(mailStore, now, 0, UnreadRetentionSweepCloseReason)
	if listErr != nil {
		t.Fatalf("unexpected list error: %v", listErr)
	}
	if closed != 1 {
		t.Fatalf("closed = %d, want 1 (good only)", closed)
	}
	if len(closeErrs) != 1 {
		t.Fatalf("closeErrs = %v, want exactly one", closeErrs)
	}
	if got := closeErrs[0].Error(); !strings.Contains(got, "bad") || !strings.Contains(got, "close boom") {
		t.Fatalf("closeErrs[0] = %q, want it to name the bead and the close failure", got)
	}
}

func TestSweepUnreadMessagesBefore_ListErrorIsFatal(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	store := listErrStore{MemStore: beads.NewMemStore(), err: errors.New("store down")}
	mailStore := beads.MailStore{Store: store}

	closed, closeErrs, listErr := SweepUnreadMessagesBefore(mailStore, now, 0, UnreadRetentionSweepCloseReason)
	if listErr == nil {
		t.Fatal("expected fatal list error")
	}
	if closed != 0 || len(closeErrs) != 0 {
		t.Fatalf("closed=%d closeErrs=%v, want zero on list failure", closed, closeErrs)
	}
}

// TestSweepUnreadMessagesBefore_OlderReadBeadsDoNotStarveUnread guards the
// candidate query against applying limit before the in-memory "read"
// exclusion: three aged open read beads older than the only aged unread bead
// must not fill a limit=3 fetch window and hide the unread bead from the sweep.
func TestSweepUnreadMessagesBefore_OlderReadBeadsDoNotStarveUnread(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	old := now.Add(-time.Hour)
	seed := []beads.Bead{
		readMailSeed("read-1", old.Add(-3*time.Minute)),
		readMailSeed("read-2", old.Add(-2*time.Minute)),
		readMailSeed("read-3", old.Add(-time.Minute)),
		unreadMailSeed("unread", old),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)
	mailStore := beads.MailStore{Store: store}

	count, err := CountUnreadMessagesBefore(mailStore, now, 3)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("count = %d, want 1 (unread bead must not be starved)", count)
	}

	closed, closeErrs, listErr := SweepUnreadMessagesBefore(mailStore, now, 3, UnreadRetentionSweepCloseReason)
	if listErr != nil || len(closeErrs) != 0 {
		t.Fatalf("sweep listErr=%v closeErrs=%v", listErr, closeErrs)
	}
	if closed != 1 {
		t.Fatalf("closed = %d, want 1", closed)
	}
	got, err := store.Get("unread")
	if err != nil {
		t.Fatalf("Get(unread): %v", err)
	}
	if got.Status != "closed" {
		t.Errorf("unread status = %q, want closed", got.Status)
	}
	for _, id := range []string{"read-1", "read-2", "read-3"} {
		b, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if b.Status != "open" {
			t.Errorf("%s status = %q, unread sweep must not close read mail", id, b.Status)
		}
	}
}

func TestPurgeReadMessageWisps_DeletesAgedReadWisps(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-time.Hour)
	aged := now.Add(-2 * time.Hour)
	recent := now.Add(-30 * time.Minute)

	wisp := func(id string, createdAt time.Time, meta map[string]string) beads.Bead {
		return beads.Bead{ID: id, Type: "message", Status: "open", CreatedAt: createdAt, Metadata: meta, Ephemeral: true}
	}
	seed := []beads.Bead{
		wisp("read-old", aged, map[string]string{mail.ReadMetadataKey: "true"}),
		wisp("unread-old", aged, map[string]string{mail.ReadMetadataKey: "false"}),
		wisp("unset-old", aged, nil),
		wisp("read-recent", recent, map[string]string{mail.ReadMetadataKey: "true"}),
		// Main-tier read message: excluded by the TierWisps query.
		{ID: "read-main", Type: "message", Status: "open", CreatedAt: aged, Metadata: map[string]string{mail.ReadMetadataKey: "true"}},
		// Wisp-tier but not a message bead: excluded by Type=message.
		{ID: "read-task-wisp", Type: "task", Status: "open", CreatedAt: aged, Metadata: map[string]string{mail.ReadMetadataKey: "true"}, Ephemeral: true},
	}
	store := &deleteTrackStore{MemStore: beads.NewMemStoreFrom(100, seed, nil), failDelete: map[string]error{}}
	mailStore := beads.MailStore{Store: store}

	purged, _, err := PurgeReadMessageWisps(mailStore, cutoff, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if purged != 1 {
		t.Fatalf("purged = %d, want 1", purged)
	}
	if len(store.deleted) != 1 || store.deleted[0] != "read-old" {
		t.Fatalf("deleted = %v, want [read-old]", store.deleted)
	}
	for _, id := range []string{"unread-old", "unset-old", "read-recent", "read-main", "read-task-wisp"} {
		if _, err := store.Get(id); err != nil {
			t.Errorf("%s should be preserved: %v", id, err)
		}
	}
}

// staleListStore returns a fixed, caller-supplied snapshot from List
// regardless of the underlying store's current state, modeling a
// CachingStore whose enumeration answers from a stale cached view while
// Get/Delete (via the embedded store) stay live. This lets tests put List and
// Get/Delete out of sync the way a real cache-window race would.
type staleListStore struct {
	*deleteTrackStore
	snapshot []beads.Bead
}

func (s *staleListStore) List(beads.ListQuery) ([]beads.Bead, error) {
	return s.snapshot, nil
}

// TestPurgeReadMessageWisps_SkipsMessageUnreadAfterSnapshot is the regression
// test for ra-nxppyo: the candidate List() can answer from the CachingStore's
// stale view. A message the user un-read inside the cache window — after the
// read:true snapshot was taken but before the purge sweep reaches it — must
// not be destructively deleted on the strength of that stale snapshot.
func TestPurgeReadMessageWisps_SkipsMessageUnreadAfterSnapshot(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-time.Hour)
	aged := now.Add(-2 * time.Hour)

	seed := []beads.Bead{
		{ID: "unread-after-snapshot", Type: "message", Status: "open", CreatedAt: aged, Labels: []string{"read"}, Metadata: map[string]string{mail.ReadMetadataKey: "true"}, Ephemeral: true},
	}
	underlying := &deleteTrackStore{MemStore: beads.NewMemStoreFrom(100, seed, nil), failDelete: map[string]error{}}
	store := &staleListStore{deleteTrackStore: underlying, snapshot: seed}

	// Simulate the user un-reading the message inside the cache window: the
	// live store now disagrees with the stale read:true snapshot List returns.
	if err := underlying.Update("unread-after-snapshot", beads.UpdateOpts{
		RemoveLabels: []string{"read"},
		Metadata:     map[string]string{mail.ReadMetadataKey: "false"},
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	mailStore := beads.MailStore{Store: store}
	purged, _, err := PurgeReadMessageWisps(mailStore, cutoff, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if purged != 0 {
		t.Fatalf("purged = %d, want 0 (message was un-read after the snapshot)", purged)
	}
	if len(underlying.deleted) != 0 {
		t.Fatalf("deleted = %v, want none", underlying.deleted)
	}
	if _, err := underlying.Get("unread-after-snapshot"); err != nil {
		t.Fatalf("message should be preserved: %v", err)
	}
}

// TestPurgeReadMessageWisps_SkipsMessageGoneAfterSnapshot asserts a candidate
// that no longer exists live (deleted by a concurrent path between the
// snapshot and this sweep) is skipped rather than erroring the whole sweep.
func TestPurgeReadMessageWisps_SkipsMessageGoneAfterSnapshot(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-time.Hour)
	aged := now.Add(-2 * time.Hour)

	seed := []beads.Bead{
		{ID: "gone-after-snapshot", Type: "message", Status: "open", CreatedAt: aged, Labels: []string{"read"}, Metadata: map[string]string{mail.ReadMetadataKey: "true"}, Ephemeral: true},
	}
	underlying := &deleteTrackStore{MemStore: beads.NewMemStoreFrom(100, seed, nil), failDelete: map[string]error{}}
	store := &staleListStore{deleteTrackStore: underlying, snapshot: seed}

	// Simulate a concurrent delete inside the cache window: the live store no
	// longer has the bead the stale snapshot still lists.
	if err := underlying.MemStore.Delete("gone-after-snapshot"); err != nil {
		t.Fatalf("seed delete: %v", err)
	}

	mailStore := beads.MailStore{Store: store}
	purged, _, err := PurgeReadMessageWisps(mailStore, cutoff, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if purged != 0 {
		t.Fatalf("purged = %d, want 0 (message already gone)", purged)
	}
	if len(underlying.deleted) != 0 {
		t.Fatalf("deleted = %v, want none", underlying.deleted)
	}
}

// TestPurgeReadMessageWisps_SurfacesLiveRecheckError asserts that a transient
// live-read failure during the pre-delete re-verify is reported rather than
// silently swallowed as "already gone" — and still never deletes.
func TestPurgeReadMessageWisps_SurfacesLiveRecheckError(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-time.Hour)
	aged := now.Add(-2 * time.Hour)

	seed := []beads.Bead{
		{ID: "boom", Type: "message", Status: "open", CreatedAt: aged, Labels: []string{"read"}, Metadata: map[string]string{mail.ReadMetadataKey: "true"}, Ephemeral: true},
	}
	underlying := &deleteTrackStore{
		MemStore:   beads.NewMemStoreFrom(100, seed, nil),
		failDelete: map[string]error{},
		getErrors:  map[string]error{"boom": errors.New("backend down")},
	}
	store := &staleListStore{deleteTrackStore: underlying, snapshot: seed}

	mailStore := beads.MailStore{Store: store}
	purged, _, err := PurgeReadMessageWisps(mailStore, cutoff, 0)
	if err == nil {
		t.Fatal("PurgeReadMessageWisps: want error, got nil (a live-read failure must not be swallowed)")
	}
	if purged != 0 {
		t.Fatalf("purged = %d, want 0 (live re-verify failed)", purged)
	}
	if len(underlying.deleted) != 0 {
		t.Fatalf("deleted = %v, want none", underlying.deleted)
	}
}

func TestPurgeReadMessageWisps_DeleteErrorSurfacedAndContinues(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-time.Hour)
	aged := now.Add(-2 * time.Hour)

	wisp := func(id string) beads.Bead {
		return beads.Bead{ID: id, Type: "message", Status: "open", CreatedAt: aged, Metadata: map[string]string{mail.ReadMetadataKey: "true"}, Ephemeral: true}
	}
	store := &deleteTrackStore{
		MemStore:   beads.NewMemStoreFrom(100, []beads.Bead{wisp("bad"), wisp("good")}, nil),
		failDelete: map[string]error{"bad": errors.New("delete boom")},
	}
	mailStore := beads.MailStore{Store: store}

	purged, _, err := PurgeReadMessageWisps(mailStore, cutoff, 0)
	if err == nil {
		t.Fatal("expected delete error to be surfaced")
	}
	if purged != 1 {
		t.Fatalf("purged = %d, want 1 (good deleted)", purged)
	}
	if !contains(store.deleted, "good") {
		t.Fatalf("deleted = %v, want to include good", store.deleted)
	}
}

func TestPurgeReadMessageWisps_ListErrorSurfaced(t *testing.T) {
	store := listErrStore{MemStore: beads.NewMemStore(), err: errors.New("store down")}
	mailStore := beads.MailStore{Store: store}
	purged, _, err := PurgeReadMessageWisps(mailStore, time.Now(), 0)
	if err == nil {
		t.Fatal("expected list error to be surfaced")
	}
	if purged != 0 {
		t.Fatalf("purged = %d, want 0", purged)
	}
}

func TestIsMessageBead(t *testing.T) {
	if !IsMessageBead(beads.Bead{Type: "message"}) {
		t.Error("Type=message must be a message bead")
	}
	if IsMessageBead(beads.Bead{Type: "task"}) {
		t.Error("Type=task must not be a message bead")
	}
	if IsMessageBead(beads.Bead{}) {
		t.Error("empty-type bead must not be a message bead")
	}

	// A message bead that also carries wisp metadata is still a message bead:
	// IsMessageBead is a bare Type check, deliberately NOT coordclass.Classify
	// (which would route the wisp-marked bead to ClassGraph). This preserves the
	// historical inline `b.Type == "message"` behavior at the order single-flight
	// gate.
	wispMsg := beads.Bead{Type: "message", Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWisp}}
	if !IsMessageBead(wispMsg) {
		t.Error("wisp-marked message bead must still report true")
	}
	if coordclass.Classify(wispMsg) != coordclass.ClassGraph {
		t.Fatalf("precondition: expected wisp-marked message to Classify as ClassGraph, got %v", coordclass.Classify(wispMsg))
	}
}

// TestRetentionSweptReadMailStaysAddressableUntilPurge pins the boundary between
// system-aged mail and user-removed mail through the Provider surface. The
// always-on nudge-mail watchdog closes read mail past its TTL (stamping
// RetentionSweepCloseReason) and PurgeReadMessageWisps deletes it later; during
// that closed-but-not-purged window the message must stay addressable by direct
// ID, matching pre-sweep behavior, so a caller holding the message ID still
// resolves it. Only a message bead closed for a non-retention reason (a legacy
// close-on-archive user removal) is not-found. This ties SweepReadMessagesBefore
// to Provider.Get/Read/Reply so a future edit to isRemovedMessageBead cannot
// silently diverge the retention path from the read path.
func TestRetentionSweptReadMailStaysAddressableUntilPurge(t *testing.T) {
	store := beads.NewMemStore()
	p := newTestProvider(store)

	sent, err := p.Send("alice", "bob", "aged", "read long ago")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	// Mark it read so the retention sweep treats it as a candidate.
	if _, err := p.Read(sent.ID); err != nil {
		t.Fatalf("Read before sweep: %v", err)
	}

	// The retention sweep closes the aged read mail with the canonical reason,
	// exactly as the production nudge-mail watchdog does.
	closed, closeErrs, listErr := SweepReadMessagesBefore(
		beads.MailStore{Store: store}, time.Now().Add(time.Hour), 0, RetentionSweepCloseReason)
	if listErr != nil {
		t.Fatalf("sweep list error: %v", listErr)
	}
	if len(closeErrs) != 0 {
		t.Fatalf("sweep per-bead errors: %v", closeErrs)
	}
	if closed != 1 {
		t.Fatalf("swept %d beads, want 1", closed)
	}

	// Precondition: the bead is closed and carries the retention marker.
	raw, err := store.Get(sent.ID)
	if err != nil {
		t.Fatalf("store.Get after sweep: %v", err)
	}
	if raw.Status != "closed" || raw.Metadata["close_reason"] != RetentionSweepCloseReason {
		t.Fatalf("swept bead status=%q close_reason=%q, want closed / %q",
			raw.Status, raw.Metadata["close_reason"], RetentionSweepCloseReason)
	}

	// Retention-swept mail stays addressable by direct ID until purge.
	if _, err := p.Get(sent.ID); err != nil {
		t.Errorf("Get(retention-swept) = %v, want addressable", err)
	}
	if _, err := p.Read(sent.ID); err != nil {
		t.Errorf("Read(retention-swept) = %v, want addressable", err)
	}
	reply, err := p.Reply(sent.ID, "bob", "RE: aged", "still replying after retention")
	if err != nil {
		t.Fatalf("Reply(retention-swept) = %v, want addressable", err)
	}
	if reply.ID == "" {
		t.Error("Reply(retention-swept) returned an empty message")
	}

	// But it is retired from the active list views, which already gate on open
	// status — the same asymmetry as before this PR.
	inbox, err := p.Inbox("bob")
	if err != nil {
		t.Fatalf("Inbox after sweep: %v", err)
	}
	for _, m := range inbox {
		if m.ID == sent.ID {
			t.Errorf("Inbox surfaced retention-swept message %q", sent.ID)
		}
	}

	// Contrast: a message bead closed for a non-retention reason is a user
	// removal and must be not-found through the same direct-ID operations.
	removed, err := p.Send("alice", "bob", "removed", "closed by a non-retention path")
	if err != nil {
		t.Fatalf("Send removed: %v", err)
	}
	if err := store.SetMetadata(removed.ID, "close_reason", "manual removal: legacy close-on-archive path"); err != nil {
		t.Fatalf("SetMetadata removed: %v", err)
	}
	if err := store.Close(removed.ID); err != nil {
		t.Fatalf("Close removed: %v", err)
	}
	if _, err := p.Get(removed.ID); !errors.Is(err, mail.ErrNotFound) {
		t.Errorf("Get(non-retention closed) = %v, want ErrNotFound", err)
	}
	if _, err := p.Reply(removed.ID, "bob", "too late", "must not create"); !errors.Is(err, mail.ErrNotFound) {
		t.Errorf("Reply(non-retention closed) = %v, want ErrNotFound", err)
	}
}

// TestRetentionSweptUnreadMailStaysAddressable is the unread twin of
// TestRetentionSweptReadMailStaysAddressableUntilPurge. It guards the same
// isRemovedMessageBead drift on the unread arm: SweepUnreadMessagesBefore
// closes never-read mail past its (much longer) TTL stamping
// UnreadRetentionSweepCloseReason, and during that closed state the message
// must stay addressable by direct ID exactly as read-swept mail does. The
// sweep closes and never deletes. The wisp GC mail arm never selects an
// unread-swept bead (it has no mail.read=true), so it stays addressable until
// the reaper's closed-wisp purge (bd 1.3.1 or newer) reclaims it, and
// indefinitely on an older bd; the real-bd pin for that purge is
// TestReaperStep3ReclaimsRetentionSweptMessageWisps in examples/gastown.
func TestRetentionSweptUnreadMailStaysAddressable(t *testing.T) {
	store := beads.NewMemStore()
	p := newTestProvider(store)

	sent, err := p.Send("alice", "bob", "aged", "never read by anyone")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	// Deliberately no p.Read: this bead never carries the "read" label, which
	// is why the read-mail sweep can never be its collector.

	closed, closeErrs, listErr := SweepUnreadMessagesBefore(
		beads.MailStore{Store: store}, time.Now().Add(time.Hour), 0, UnreadRetentionSweepCloseReason)
	if listErr != nil {
		t.Fatalf("sweep list error: %v", listErr)
	}
	if len(closeErrs) != 0 {
		t.Fatalf("sweep per-bead errors: %v", closeErrs)
	}
	if closed != 1 {
		t.Fatalf("swept %d beads, want 1", closed)
	}

	raw, err := store.Get(sent.ID)
	if err != nil {
		t.Fatalf("store.Get after sweep: %v", err)
	}
	if raw.Status != "closed" || raw.Metadata["close_reason"] != UnreadRetentionSweepCloseReason {
		t.Fatalf("swept bead status=%q close_reason=%q, want closed / %q",
			raw.Status, raw.Metadata["close_reason"], UnreadRetentionSweepCloseReason)
	}

	// Unread-retention-swept mail stays addressable by direct ID.
	if _, err := p.Get(sent.ID); err != nil {
		t.Errorf("Get(unread-retention-swept) = %v, want addressable", err)
	}
	if _, err := p.Read(sent.ID); err != nil {
		t.Errorf("Read(unread-retention-swept) = %v, want addressable", err)
	}

	// But it is retired from the active list views, which gate on open status
	// — the whole point of the sweep.
	inbox, err := p.Inbox("bob")
	if err != nil {
		t.Fatalf("Inbox after sweep: %v", err)
	}
	for _, m := range inbox {
		if m.ID == sent.ID {
			t.Errorf("Inbox surfaced unread-retention-swept message %q", sent.ID)
		}
	}
}

func contains(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

// capWisp builds an aged, read, wisp-tier message bead for the purge-cap tests.
func capWisp(id string, createdAt time.Time) beads.Bead {
	return beads.Bead{ID: id, Type: "message", Status: "open", CreatedAt: createdAt, Labels: []string{"read"}, Metadata: map[string]string{mail.ReadMetadataKey: "true"}, Ephemeral: true}
}

// queryCaptureStore records the ListQuery PurgeReadMessageWisps issues.
type queryCaptureStore struct {
	*deleteTrackStore
	queries []beads.ListQuery
}

func (s *queryCaptureStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	s.queries = append(s.queries, q)
	return s.deleteTrackStore.List(q)
}

// TestPurgeReadMessageWisps_CapStopsAfterLimitOldestFirst pins the per-tick
// delete-attempt cap: with five aged candidates seeded out of age order and a
// limit of two, exactly the two OLDEST are deleted, the rest survive, and the
// caller is told candidates remain.
func TestPurgeReadMessageWisps_CapStopsAfterLimitOldestFirst(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-time.Hour)
	at := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	seed := []beads.Bead{
		capWisp("age-3h", at(3)), capWisp("age-6h", at(6)), capWisp("age-2h", at(2)),
		capWisp("age-5h", at(5)), capWisp("age-4h", at(4)),
	}
	store := &deleteTrackStore{MemStore: beads.NewMemStoreFrom(100, seed, nil), failDelete: map[string]error{}}

	purged, capped, err := PurgeReadMessageWisps(beads.MailStore{Store: store}, cutoff, 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if purged != 2 {
		t.Fatalf("purged = %d, want 2 (the cap)", purged)
	}
	if !capped {
		t.Error("capped = false, want true (3 aged candidates remain)")
	}
	if len(store.deleted) != 2 || store.deleted[0] != "age-6h" || store.deleted[1] != "age-5h" {
		t.Fatalf("deleted = %v, want [age-6h age-5h] (oldest first)", store.deleted)
	}
	for _, id := range []string{"age-4h", "age-3h", "age-2h"} {
		if _, err := store.Get(id); err != nil {
			t.Errorf("%s should survive this tick: %v", id, err)
		}
	}
}

// TestPurgeReadMessageWisps_CapDrainsAcrossTicks asserts a backlog larger than
// the cap drains over successive calls, and the final call (nothing left over)
// reports capped=false.
func TestPurgeReadMessageWisps_CapDrainsAcrossTicks(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-time.Hour)
	var seed []beads.Bead
	for i := 0; i < 5; i++ {
		seed = append(seed, capWisp("w"+string(rune('a'+i)), now.Add(-time.Duration(10-i)*time.Hour)))
	}
	store := &deleteTrackStore{MemStore: beads.NewMemStoreFrom(100, seed, nil), failDelete: map[string]error{}}
	mailStore := beads.MailStore{Store: store}

	wantPurged := []int{2, 2, 1}
	wantCapped := []bool{true, true, false}
	for tick := range wantPurged {
		purged, capped, err := PurgeReadMessageWisps(mailStore, cutoff, 2)
		if err != nil {
			t.Fatalf("tick %d: unexpected error: %v", tick, err)
		}
		if purged != wantPurged[tick] || capped != wantCapped[tick] {
			t.Fatalf("tick %d: purged=%d capped=%v, want purged=%d capped=%v", tick, purged, capped, wantPurged[tick], wantCapped[tick])
		}
	}
	if len(store.deleted) != 5 {
		t.Fatalf("deleted = %v, want all 5 drained", store.deleted)
	}
}

// TestPurgeReadMessageWisps_CapExactlyMetIsNotCapped: when the candidate count
// equals the limit nothing is left over, so capped must be false (the cap-hit
// log line fires only while candidates remain).
func TestPurgeReadMessageWisps_CapExactlyMetIsNotCapped(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-time.Hour)
	seed := []beads.Bead{capWisp("a", now.Add(-3*time.Hour)), capWisp("b", now.Add(-2*time.Hour))}
	store := &deleteTrackStore{MemStore: beads.NewMemStoreFrom(100, seed, nil), failDelete: map[string]error{}}

	purged, capped, err := PurgeReadMessageWisps(beads.MailStore{Store: store}, cutoff, 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if purged != 2 || capped {
		t.Fatalf("purged=%d capped=%v, want purged=2 capped=false", purged, capped)
	}
}

// TestPurgeReadMessageWisps_NonPositiveLimitIsUncapped keeps the "pass 0 for no
// cap" convention SweepUnreadMessagesBefore already uses.
func TestPurgeReadMessageWisps_NonPositiveLimitIsUncapped(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-time.Hour)
	for _, limit := range []int{0, -1} {
		var seed []beads.Bead
		for i := 0; i < 4; i++ {
			seed = append(seed, capWisp("u"+string(rune('a'+i)), now.Add(-time.Duration(10-i)*time.Hour)))
		}
		store := &deleteTrackStore{MemStore: beads.NewMemStoreFrom(100, seed, nil), failDelete: map[string]error{}}
		purged, capped, err := PurgeReadMessageWisps(beads.MailStore{Store: store}, cutoff, limit)
		if err != nil {
			t.Fatalf("limit %d: unexpected error: %v", limit, err)
		}
		if purged != 4 || capped {
			t.Fatalf("limit %d: purged=%d capped=%v, want purged=4 capped=false", limit, purged, capped)
		}
	}
}

// TestPurgeReadMessageWisps_DeleteFailuresCountAgainstCap: the cap bounds
// delete ATTEMPTS, so a failing delete consumes budget. A store whose deletes
// all fail must not be retried across the whole backlog in one tick.
func TestPurgeReadMessageWisps_DeleteFailuresCountAgainstCap(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-time.Hour)
	seed := []beads.Bead{
		capWisp("bad-1", now.Add(-6*time.Hour)), capWisp("bad-2", now.Add(-5*time.Hour)),
		capWisp("good", now.Add(-4*time.Hour)),
	}
	store := &deleteTrackStore{
		MemStore:   beads.NewMemStoreFrom(100, seed, nil),
		failDelete: map[string]error{"bad-1": errors.New("boom-1"), "bad-2": errors.New("boom-2")},
	}

	purged, capped, err := PurgeReadMessageWisps(beads.MailStore{Store: store}, cutoff, 2)
	if err == nil || !strings.Contains(err.Error(), "boom-1") || !strings.Contains(err.Error(), "boom-2") {
		t.Fatalf("err = %v, want both delete failures joined", err)
	}
	if purged != 0 {
		t.Fatalf("purged = %d, want 0", purged)
	}
	if !capped {
		t.Error("capped = false, want true (good remains)")
	}
	if len(store.deleted) != 0 {
		t.Fatalf("deleted = %v: the two failed attempts must have used the whole budget", store.deleted)
	}
}

// TestPurgeReadMessageWisps_LiveRecheckFailuresCountAgainstCap: a live re-verify
// error is an attempt too; a flapping backend must not turn the cap into an
// unbounded Get loop.
func TestPurgeReadMessageWisps_LiveRecheckFailuresCountAgainstCap(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-time.Hour)
	snapshot := []beads.Bead{
		capWisp("err-1", now.Add(-6*time.Hour)), capWisp("err-2", now.Add(-5*time.Hour)),
		capWisp("good", now.Add(-4*time.Hour)),
	}
	underlying := &deleteTrackStore{
		MemStore:   beads.NewMemStoreFrom(100, snapshot, nil),
		failDelete: map[string]error{},
		getErrors:  map[string]error{"err-1": errors.New("down-1"), "err-2": errors.New("down-2")},
	}
	store := &staleListStore{deleteTrackStore: underlying, snapshot: snapshot}

	purged, capped, err := PurgeReadMessageWisps(beads.MailStore{Store: store}, cutoff, 2)
	if err == nil {
		t.Fatal("want the live re-verify errors surfaced")
	}
	if purged != 0 || !capped {
		t.Fatalf("purged=%d capped=%v, want purged=0 capped=true", purged, capped)
	}
	if len(underlying.deleted) != 0 {
		t.Fatalf("deleted = %v, want none (budget spent on failed re-verifies)", underlying.deleted)
	}
}

// TestPurgeReadMessageWisps_SkipsDoNotConsumeCap: candidates that are skipped
// without a delete attempt (not yet aged, gone live, un-read live) cost no
// budget, so real work behind them still gets the full cap.
func TestPurgeReadMessageWisps_SkipsDoNotConsumeCap(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-time.Hour)
	snapshot := []beads.Bead{
		capWisp("too-new", now.Add(-10*time.Minute)),
		capWisp("gone", now.Add(-9*time.Hour)),
		capWisp("unread-live", now.Add(-8*time.Hour)),
		capWisp("good-1", now.Add(-7*time.Hour)),
		capWisp("good-2", now.Add(-6*time.Hour)),
	}
	underlying := &deleteTrackStore{MemStore: beads.NewMemStoreFrom(100, snapshot, nil), failDelete: map[string]error{}}
	if err := underlying.MemStore.Delete("gone"); err != nil {
		t.Fatalf("seed delete: %v", err)
	}
	if err := underlying.Update("unread-live", beads.UpdateOpts{RemoveLabels: []string{"read"}, Metadata: map[string]string{mail.ReadMetadataKey: "false"}}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	store := &staleListStore{deleteTrackStore: underlying, snapshot: snapshot}

	purged, capped, err := PurgeReadMessageWisps(beads.MailStore{Store: store}, cutoff, 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if purged != 2 || capped {
		t.Fatalf("purged=%d capped=%v, want purged=2 capped=false (skips are free)", purged, capped)
	}
	if !contains(underlying.deleted, "good-1") || !contains(underlying.deleted, "good-2") {
		t.Fatalf("deleted = %v, want good-1 and good-2", underlying.deleted)
	}
}

// TestPurgeReadMessageWisps_QueriesOldestFirst pins the candidate query shape.
// "Oldest first" is what makes a capped tick make deterministic progress
// through a backlog instead of re-scanning an arbitrary prefix; every backend
// the mail store can sit on honors Sort, so the query must ask for it.
func TestPurgeReadMessageWisps_QueriesOldestFirst(t *testing.T) {
	store := &queryCaptureStore{deleteTrackStore: &deleteTrackStore{MemStore: beads.NewMemStore(), failDelete: map[string]error{}}}

	if _, _, err := PurgeReadMessageWisps(beads.MailStore{Store: store}, time.Now(), 5); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(store.queries) != 1 {
		t.Fatalf("List called %d times, want 1", len(store.queries))
	}
	q := store.queries[0]
	if q.Sort != beads.SortCreatedAsc {
		t.Errorf("Sort = %q, want %q", q.Sort, beads.SortCreatedAsc)
	}
	if q.Type != messageBeadType || q.TierMode != beads.TierWisps || !q.IncludeClosed || q.Metadata[mail.ReadMetadataKey] != "true" {
		t.Errorf("query = %+v, want read message wisps (open or closed)", q)
	}
}

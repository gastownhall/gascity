package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/mail/beadmail"
	"github.com/gastownhall/gascity/internal/nudgequeue"
)

// nudgeSeed builds a seed Bead for NewMemStoreFrom representing an open nudge bead.
// id must be unique within the seed slice.
func nudgeSeed(id, nudgeID string, createdAt time.Time) beads.Bead {
	return beads.Bead{
		ID:     id,
		Type:   nudgeBeadType,
		Status: "open",
		Labels: []string{nudgeBeadLabel, "nudge:" + nudgeID},
		Metadata: map[string]string{
			"nudge_id": nudgeID,
			"state":    "queued",
		},
		CreatedAt: createdAt,
	}
}

// mailSeed builds a seed Bead for NewMemStoreFrom representing an open read mail bead.
// id must be unique within the seed slice.
func mailSeed(id string, createdAt time.Time) beads.Bead {
	return beads.Bead{
		ID:        id,
		Type:      "message",
		Status:    "open",
		Labels:    []string{"read"},
		CreatedAt: createdAt,
	}
}

// unreadMailSeed builds a seed Bead for NewMemStoreFrom representing an open
// message bead that has never been marked read (no "read" label) — the
// gastownhall/gascity#5240 regression case. id must be unique within the seed slice.
func unreadMailSeed(id string, createdAt time.Time) beads.Bead {
	return beads.Bead{
		ID:        id,
		Type:      "message",
		Status:    "open",
		CreatedAt: createdAt,
	}
}

func TestSweepStaleNudgeMail_TTLBoundaries(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute
	mailTTL := 30 * time.Minute // intentionally different from the default 60min

	// Nudge beads: one just past TTL (should sweep), one not yet past (should skip).
	// Mail beads: one just past TTL (should sweep), one not yet past (should skip).
	seed := []beads.Bead{
		nudgeSeed("nudge-old", "nudge-old", now.Add(-nudgeTTL-time.Second)),
		nudgeSeed("nudge-fresh", "nudge-fresh", now.Add(-nudgeTTL+time.Second)),
		mailSeed("mail-old", now.Add(-mailTTL-time.Second)),
		mailSeed("mail-fresh", now.Add(-mailTTL+time.Second)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, mailTTL, nudgeMailSweepDefaultUnreadMailTTL, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.NudgeClosed != 1 {
		t.Errorf("NudgeClosed = %d, want 1", result.NudgeClosed)
	}
	if result.MailClosed != 1 {
		t.Errorf("MailClosed = %d, want 1", result.MailClosed)
	}
}

// TestSweepStaleNudgeMail_UnreadMailPastTTL pins the gastownhall/gascity#5240
// regression: a message bead that is never marked "read" never matches the
// read-mail phase's Label:"read" candidate query, so without the unread-mail
// phase it stays open past unreadMailTTL. This seeds one unread bead just past
// unreadMailTTL (must sweep) and one just short of it (must not).
func TestSweepStaleNudgeMail_UnreadMailPastTTL(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute
	mailTTL := 30 * time.Minute
	unreadMailTTL := 7 * 24 * time.Hour

	seed := []beads.Bead{
		unreadMailSeed("unread-old", now.Add(-unreadMailTTL-time.Second)),
		unreadMailSeed("unread-fresh", now.Add(-unreadMailTTL+time.Second)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, mailTTL, unreadMailTTL, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.MailClosed != 1 {
		t.Errorf("MailClosed = %d, want 1 (only unread-old should sweep)", result.MailClosed)
	}

	got, err := store.Get("unread-old")
	if err != nil {
		t.Fatalf("Get(unread-old): %v", err)
	}
	if got.Status != "closed" {
		t.Errorf("unread-old Status = %q, want closed", got.Status)
	}
	if got.Metadata["close_reason"] != beadmail.UnreadRetentionSweepCloseReason {
		t.Errorf("unread-old close_reason = %q, want %q", got.Metadata["close_reason"], beadmail.UnreadRetentionSweepCloseReason)
	}

	fresh, err := store.Get("unread-fresh")
	if err != nil {
		t.Fatalf("Get(unread-fresh): %v", err)
	}
	if fresh.Status != "open" {
		t.Errorf("unread-fresh Status = %q, want open (not yet past unreadMailTTL)", fresh.Status)
	}
}

// TestSweepStaleNudgeMail_UnreadMailNeverSweptByReadPhaseAlone documents why a
// separate phase is required: an unread bead sitting well past the much
// shorter read-mail TTL must NOT be swept by the read-mail phase (it lacks the
// "read" label), only by the unread-mail phase once it also passes the longer
// unreadMailTTL.
func TestSweepStaleNudgeMail_UnreadMailNeverSweptByReadPhaseAlone(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute
	mailTTL := 30 * time.Minute
	unreadMailTTL := 7 * 24 * time.Hour

	// Well past mailTTL, but not past the far longer unreadMailTTL.
	seed := []beads.Bead{
		unreadMailSeed("unread-mid-age", now.Add(-mailTTL-time.Hour)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, mailTTL, unreadMailTTL, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.MailClosed != 0 {
		t.Errorf("MailClosed = %d, want 0 (unread bead has not reached unreadMailTTL yet)", result.MailClosed)
	}
}

func TestSweepStaleNudgeMail_PendingExclusion(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute

	const pendingID = "nudge-pending"
	const safeID = "nudge-safe"
	seed := []beads.Bead{
		nudgeSeed("bead-pending", pendingID, now.Add(-nudgeTTL-time.Second)),
		nudgeSeed("bead-safe", safeID, now.Add(-nudgeTTL-time.Second)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	// pendingID is in the queue's Pending list — must NOT be swept.
	state := &nudgequeue.State{
		Pending: []nudgequeue.Item{{ID: pendingID}},
	}

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, state, now, nudgeTTL, time.Hour, nudgeMailSweepDefaultUnreadMailTTL, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.NudgeClosed != 1 {
		t.Errorf("NudgeClosed = %d, want 1 (only the non-pending nudge)", result.NudgeClosed)
	}

	// Confirm pendingID's bead is still open.
	open, _ := store.ListOpen()
	for _, b := range open {
		if b.Metadata["nudge_id"] == pendingID {
			return // still open — correct
		}
	}
	t.Errorf("pending nudge bead should remain open but was swept")
}

func TestSweepStaleNudgeMail_InFlightExclusion(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute

	const inFlightID = "nudge-inflight"
	seed := []beads.Bead{
		nudgeSeed("bead-inflight", inFlightID, now.Add(-nudgeTTL-time.Second)),
		nudgeSeed("bead-safe", "nudge-safe", now.Add(-nudgeTTL-time.Second)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	// inFlightID is in InFlight — must NOT be swept.
	state := &nudgequeue.State{
		InFlight: []nudgequeue.Item{{ID: inFlightID}},
	}

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, state, now, nudgeTTL, time.Hour, nudgeMailSweepDefaultUnreadMailTTL, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.NudgeClosed != 1 {
		t.Errorf("NudgeClosed = %d, want 1 (only the non-in-flight nudge)", result.NudgeClosed)
	}

	// Confirm in-flight bead is still open.
	open, _ := store.ListOpen()
	for _, b := range open {
		if b.Metadata["nudge_id"] == inFlightID {
			return // still open — correct
		}
	}
	t.Errorf("in-flight nudge bead was swept; it should be skipped")
}

func TestSweepStaleNudgeMail_OpenStatusFilter(t *testing.T) {
	// AC2: already-closed mail beads do not produce a false failure.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	mailTTL := 60 * time.Minute

	seed := []beads.Bead{
		// Pre-closed mail bead (already archived) — should not appear in the query.
		{
			ID:        "mail-pre-closed",
			Type:      "message",
			Status:    "closed",
			Labels:    []string{"read"},
			CreatedAt: now.Add(-mailTTL - time.Second),
		},
		// Open mail bead — should be swept.
		mailSeed("mail-open", now.Add(-mailTTL-time.Second)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, time.Minute, mailTTL, nudgeMailSweepDefaultUnreadMailTTL, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.MailClosed != 1 {
		t.Errorf("MailClosed = %d, want 1 (only the open mail bead)", result.MailClosed)
	}
}

func TestSweepStaleNudgeMail_BudgetCap(t *testing.T) {
	// AC3: budget cap of N stops closes after N total (nudge + mail combined).
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute
	mailTTL := 60 * time.Minute
	const budget = 3

	// Create 2 stale nudge beads and 3 stale mail beads (total 5 candidates).
	seed := make([]beads.Bead, 0, 5)
	for i := 0; i < 2; i++ {
		seed = append(seed, nudgeSeed(fmt.Sprintf("nudge-%d", i), fmt.Sprintf("nudge-%d", i), now.Add(-nudgeTTL-time.Second)))
	}
	for i := 0; i < 3; i++ {
		seed = append(seed, mailSeed(fmt.Sprintf("mail-%d", i), now.Add(-mailTTL-time.Second)))
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, mailTTL, nudgeMailSweepDefaultUnreadMailTTL, budget)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	total := result.NudgeClosed + result.MailClosed
	if total != budget {
		t.Errorf("total closed = %d, want %d (budget cap)", total, budget)
	}
}

func TestSweepStaleNudgeMail_BudgetZeroMeansUnlimited(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute
	mailTTL := 60 * time.Minute

	seed := make([]beads.Bead, 0, 20)
	for i := 0; i < 10; i++ {
		seed = append(seed, nudgeSeed(fmt.Sprintf("nudge-%d", i), fmt.Sprintf("nudge-%d", i), now.Add(-nudgeTTL-time.Second)))
	}
	for i := 0; i < 10; i++ {
		seed = append(seed, mailSeed(fmt.Sprintf("mail-%d", i), now.Add(-mailTTL-time.Second)))
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, mailTTL, nudgeMailSweepDefaultUnreadMailTTL, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.NudgeClosed != 10 {
		t.Errorf("NudgeClosed = %d, want 10", result.NudgeClosed)
	}
	if result.MailClosed != 10 {
		t.Errorf("MailClosed = %d, want 10", result.MailClosed)
	}
}

// nudgeSweepFailingClose wraps MemStore and forces Close to fail for specific bead IDs.
type nudgeSweepFailingClose struct {
	*beads.MemStore
	failIDs map[string]bool
}

func (s *nudgeSweepFailingClose) Close(id string) error {
	if s.failIDs[id] {
		return fmt.Errorf("store returned ErrConflict for %s", id)
	}
	return s.MemStore.Close(id)
}

func TestSweepStaleNudgeMail_PerBeadCloseFailureContinues(t *testing.T) {
	// AC4: individual close conflicts are reported and do not abort remaining candidates.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute

	// Three stale nudge beads; the middle one will fail to close.
	const id1, id2 = "bead-1", "bead-2"
	seed := []beads.Bead{
		nudgeSeed(id1, "nudge-1", now.Add(-nudgeTTL-time.Second)),
		nudgeSeed(id2, "nudge-2", now.Add(-nudgeTTL-time.Second)),
		nudgeSeed("bead-3", "nudge-3", now.Add(-nudgeTTL-time.Second)),
	}
	mem := beads.NewMemStoreFrom(100, seed, nil)
	store := &nudgeSweepFailingClose{
		MemStore: mem,
		failIDs:  map[string]bool{id2: true},
	}

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, time.Hour, nudgeMailSweepDefaultUnreadMailTTL, 0)

	// The sweep should report the error for the failing bead.
	if err == nil {
		t.Fatal("expected non-nil error for close failure")
	}
	if !strings.Contains(err.Error(), id2) {
		t.Errorf("error should mention failed bead ID %s, got: %v", id2, err)
	}

	// The sweep should still close the beads that did not fail.
	if result.NudgeClosed != 2 {
		t.Errorf("NudgeClosed = %d, want 2 (sweep continued past failure)", result.NudgeClosed)
	}

	// id1 and bead-3 should be closed; id2 should remain open.
	open, _ := mem.ListOpen()
	openIDs := make(map[string]bool)
	for _, b := range open {
		openIDs[b.ID] = true
	}
	if !openIDs[id2] {
		t.Errorf("bead %s (close failed) should still be open", id2)
	}
	if openIDs[id1] {
		t.Errorf("bead %s should be closed after successful sweep", id1)
	}
}

// nudgeSweepFailingMeta wraps MemStore and forces SetMetadataBatch to fail for specific IDs.
type nudgeSweepFailingMeta struct {
	*beads.MemStore
	failIDs map[string]bool
}

func (s *nudgeSweepFailingMeta) SetMetadataBatch(id string, kvs map[string]string) error {
	if s.failIDs[id] {
		return fmt.Errorf("metadata conflict for %s", id)
	}
	return s.MemStore.SetMetadataBatch(id, kvs)
}

func TestSweepStaleNudgeMail_PerBeadMetadataFailureContinues(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute

	const id2 = "bead-2"
	seed := []beads.Bead{
		nudgeSeed("bead-1", "nudge-1", now.Add(-nudgeTTL-time.Second)),
		nudgeSeed(id2, "nudge-2", now.Add(-nudgeTTL-time.Second)),
		nudgeSeed("bead-3", "nudge-3", now.Add(-nudgeTTL-time.Second)),
	}
	mem := beads.NewMemStoreFrom(100, seed, nil)
	store := &nudgeSweepFailingMeta{
		MemStore: mem,
		failIDs:  map[string]bool{id2: true},
	}

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, time.Hour, nudgeMailSweepDefaultUnreadMailTTL, 0)
	if err == nil {
		t.Fatal("expected non-nil error for metadata failure")
	}
	if !strings.Contains(err.Error(), id2) {
		t.Errorf("error should mention failed bead ID %s, got: %v", id2, err)
	}
	if result.NudgeClosed != 2 {
		t.Errorf("NudgeClosed = %d, want 2 (sweep continued past metadata failure)", result.NudgeClosed)
	}
}

func TestSweepStaleNudgeMail_NudgeTerminalMetadata(t *testing.T) {
	// AC4: nudge candidates record terminal metadata before close.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute

	const beadID = "nudge-abc"
	seed := []beads.Bead{nudgeSeed(beadID, "nudge-abc", now.Add(-nudgeTTL-time.Second))}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, time.Hour, nudgeMailSweepDefaultUnreadMailTTL, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.NudgeClosed != 1 {
		t.Fatalf("NudgeClosed = %d, want 1", result.NudgeClosed)
	}

	// Retrieve closed bead and check terminal metadata.
	b, err := store.Get(beadID)
	if err != nil {
		t.Fatalf("get bead: %v", err)
	}
	if b.Metadata["state"] != "gc-swept" {
		t.Errorf("state = %q, want %q", b.Metadata["state"], "gc-swept")
	}
	if b.Metadata["terminal_reason"] != "gc-swept-stale" {
		t.Errorf("terminal_reason = %q, want %q", b.Metadata["terminal_reason"], "gc-swept-stale")
	}
	if b.Metadata["terminal_at"] == "" {
		t.Error("terminal_at should be set")
	}
	const wantReason = "nudge gc-swept: not in the live nudge queue; age 10m1s past the 10m0s retention window"
	if b.Metadata["close_reason"] != wantReason {
		t.Errorf("close_reason = %q, want %q", b.Metadata["close_reason"], wantReason)
	}
	if b.Status != "closed" {
		t.Errorf("status = %q, want closed", b.Status)
	}
}

func TestSweepStaleNudgeMail_NilNudgeStateTreatsAllAsSafe(t *testing.T) {
	// When nudgeState is nil, all stale nudge beads should be swept (no live ID set).
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute

	seed := make([]beads.Bead, 3)
	for i := range seed {
		seed[i] = nudgeSeed(fmt.Sprintf("nudge-%d", i), fmt.Sprintf("nudge-%d", i), now.Add(-nudgeTTL-time.Second))
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, time.Hour, nudgeMailSweepDefaultUnreadMailTTL, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.NudgeClosed != 3 {
		t.Errorf("NudgeClosed = %d, want 3", result.NudgeClosed)
	}
}

func TestSweepStaleNudgeMail_BudgetSplitNudgeThenMail(t *testing.T) {
	// Budget should be applied across nudge + mail phases combined.
	// With budget=3 and 2 nudge + 5 mail: expect 2 nudge + 1 mail = 3 total.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute
	mailTTL := 60 * time.Minute

	seed := make([]beads.Bead, 0, 7)
	for i := 0; i < 2; i++ {
		seed = append(seed, nudgeSeed(fmt.Sprintf("nudge-%d", i), fmt.Sprintf("nudge-%d", i), now.Add(-nudgeTTL-time.Second)))
	}
	for i := 0; i < 5; i++ {
		seed = append(seed, mailSeed(fmt.Sprintf("mail-%d", i), now.Add(-mailTTL-time.Second)))
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, mailTTL, nudgeMailSweepDefaultUnreadMailTTL, 3)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.NudgeClosed != 2 {
		t.Errorf("NudgeClosed = %d, want 2", result.NudgeClosed)
	}
	if result.MailClosed != 1 {
		t.Errorf("MailClosed = %d, want 1", result.MailClosed)
	}
}

// TestSweepStaleNudgeMail_BudgetSplitNudgeThenMailThenUnread extends the
// two-phase budget split to phase 3: the unread-mail phase must consume only
// what the nudge and read-mail phases left over, not restart the budget.
func TestSweepStaleNudgeMail_BudgetSplitNudgeThenMailThenUnread(t *testing.T) {
	// With budget=5 and 2 nudge + 2 read mail + 3 unread mail: expect
	// 2 nudge + 2 read + 1 unread, so MailClosed (read + unread) = 3.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute
	mailTTL := 60 * time.Minute
	unreadMailTTL := 7 * 24 * time.Hour

	seed := make([]beads.Bead, 0, 7)
	for i := 0; i < 2; i++ {
		seed = append(seed, nudgeSeed(fmt.Sprintf("nudge-%d", i), fmt.Sprintf("nudge-%d", i), now.Add(-nudgeTTL-time.Second)))
	}
	for i := 0; i < 2; i++ {
		seed = append(seed, mailSeed(fmt.Sprintf("mail-%d", i), now.Add(-mailTTL-time.Second)))
	}
	for i := 0; i < 3; i++ {
		seed = append(seed, unreadMailSeed(fmt.Sprintf("unread-%d", i), now.Add(-unreadMailTTL-time.Second)))
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, mailTTL, unreadMailTTL, 5)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.NudgeClosed != 2 {
		t.Errorf("NudgeClosed = %d, want 2", result.NudgeClosed)
	}
	if result.MailClosed != 3 {
		t.Errorf("MailClosed = %d, want 3 (2 read + 1 unread under the remaining budget)", result.MailClosed)
	}

	// Exactly one of the three unread beads should have been closed.
	unreadClosed := 0
	for i := 0; i < 3; i++ {
		got, err := store.Get(fmt.Sprintf("unread-%d", i))
		if err != nil {
			t.Fatalf("Get(unread-%d): %v", i, err)
		}
		if got.Status == "closed" {
			unreadClosed++
		}
	}
	if unreadClosed != 1 {
		t.Errorf("closed unread beads = %d, want 1 (budget had 1 left for phase 3)", unreadClosed)
	}
}

func TestSweepStaleNudgeMail_MultiplePerBeadErrors(t *testing.T) {
	// Multiple per-bead errors should all be joined and returned.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := 10 * time.Minute

	const id1, id2 = "bead-1", "bead-2"
	seed := []beads.Bead{
		nudgeSeed(id1, "nudge-1", now.Add(-nudgeTTL-time.Second)),
		nudgeSeed(id2, "nudge-2", now.Add(-nudgeTTL-time.Second)),
	}
	mem := beads.NewMemStoreFrom(100, seed, nil)
	store := &nudgeSweepFailingClose{
		MemStore: mem,
		failIDs:  map[string]bool{id1: true, id2: true},
	}

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, time.Hour, nudgeMailSweepDefaultUnreadMailTTL, 0)
	if err == nil {
		t.Fatal("expected non-nil error when all beads fail")
	}
	// Both IDs should appear in the error.
	errText := err.Error()
	if !strings.Contains(errText, id1) {
		t.Errorf("error should mention %s, got: %v", id1, err)
	}
	if !strings.Contains(errText, id2) {
		t.Errorf("error should mention %s, got: %v", id2, err)
	}
	if result.NudgeClosed != 0 {
		t.Errorf("NudgeClosed = %d, want 0 (all failed)", result.NudgeClosed)
	}

	// Verify errors.Join gives us individual unwrappable errors.
	var errs []error
	if unwrap, ok := err.(interface{ Unwrap() []error }); ok {
		errs = unwrap.Unwrap()
	}
	if len(errs) < 2 {
		t.Errorf("expected at least 2 joined errors, got %d", len(errs))
	}
}

// --- CLI output format tests ---

func TestCmdOrderSweepNudgeMailRun_NothingToClose(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	store := beads.NewMemStoreFrom(100, nil, nil)

	var stdout, stderr bytes.Buffer
	cmdOrderSweepNudgeMailRun(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, false, &stdout, &stderr)
	if !strings.Contains(stdout.String(), "nothing to close") {
		t.Errorf("expected 'nothing to close' message, got: %q", stdout.String())
	}
}

func TestCmdOrderSweepNudgeMailRun_NormalOutput(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	seed := []beads.Bead{
		nudgeSeed("n1", "nudge-1", now.Add(-nudgeMailSweepDefaultNudgeTTL-time.Second)),
		mailSeed("m1", now.Add(-nudgeMailSweepDefaultMailTTL-time.Second)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	var stdout, stderr bytes.Buffer
	cmdOrderSweepNudgeMailRun(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, false, &stdout, &stderr)
	out := stdout.String()
	if !strings.Contains(out, "nudge-mail-sweep: closed") {
		t.Errorf("expected 'nudge-mail-sweep: closed' in output, got: %q", out)
	}
	if !strings.Contains(out, "[budget:") {
		t.Errorf("expected budget line in output, got: %q", out)
	}
	if !strings.Contains(out, "/50 used]") {
		t.Errorf("expected budget fraction out of 50, got: %q", out)
	}
}

func TestCmdOrderSweepNudgeMailRun_CapReachedMessage(t *testing.T) {
	// When all budget slots are used, output shows "cap reached".
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	seed := make([]beads.Bead, nudgeMailSweepCloseBudget)
	for i := range seed {
		seed[i] = nudgeSeed(fmt.Sprintf("nudge-%d", i), fmt.Sprintf("id-%d", i), now.Add(-nudgeMailSweepDefaultNudgeTTL-time.Second))
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	var stdout, stderr bytes.Buffer
	cmdOrderSweepNudgeMailRun(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, false, &stdout, &stderr)
	if !strings.Contains(stdout.String(), "cap reached") {
		t.Errorf("expected 'cap reached' in output when budget is full, got: %q", stdout.String())
	}
}

func TestCmdOrderSweepNudgeMailRun_PerBeadErrorPrintedToStderr(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	const failID = "nudge-fail"
	seed := []beads.Bead{
		nudgeSeed(failID, "nudge-x", now.Add(-nudgeMailSweepDefaultNudgeTTL-time.Second)),
		nudgeSeed("nudge-ok", "nudge-y", now.Add(-nudgeMailSweepDefaultNudgeTTL-time.Second)),
	}
	mem := beads.NewMemStoreFrom(100, seed, nil)
	store := &nudgeSweepFailingClose{MemStore: mem, failIDs: map[string]bool{failID: true}}

	var stdout, stderr bytes.Buffer
	cmdOrderSweepNudgeMailRun(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, false, &stdout, &stderr)
	if !strings.Contains(stderr.String(), "ERROR") {
		t.Errorf("expected ERROR line on stderr for failing bead, got: %q", stderr.String())
	}
	// The successful bead should still be counted.
	if !strings.Contains(stdout.String(), "nudge-mail-sweep: closed") {
		t.Errorf("expected success summary on stdout despite per-bead error, got: %q", stdout.String())
	}
}

func TestCmdOrderSweepNudgeMailRun_QuietSuppressesOutput(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	store := beads.NewMemStoreFrom(100, nil, nil)

	var stdout, stderr bytes.Buffer
	cmdOrderSweepNudgeMailRun(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, true, &stdout, &stderr)
	if stdout.String() != "" {
		t.Errorf("expected empty stdout with --quiet, got: %q", stdout.String())
	}
}

func TestCmdOrderSweepNudgeMailDryRun_NothingToClose(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	store := beads.NewMemStoreFrom(100, nil, nil)

	var stdout, stderr bytes.Buffer
	cmdOrderSweepNudgeMailDryRun(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, false, &stdout, &stderr)
	if !strings.Contains(stdout.String(), "nothing to close") {
		t.Errorf("expected 'nothing to close' for empty store dry-run, got: %q", stdout.String())
	}
}

func TestCmdOrderSweepNudgeMailDryRun_ShowsWouldClose(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	seed := []beads.Bead{
		nudgeSeed("n1", "nudge-1", now.Add(-nudgeMailSweepDefaultNudgeTTL-time.Second)),
		mailSeed("m1", now.Add(-nudgeMailSweepDefaultMailTTL-time.Second)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	var stdout, stderr bytes.Buffer
	cmdOrderSweepNudgeMailDryRun(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, false, &stdout, &stderr)
	out := stdout.String()
	if !strings.HasPrefix(out, "[DRY RUN]") {
		t.Errorf("expected '[DRY RUN]' prefix, got: %q", out)
	}
	if !strings.Contains(out, "would close") {
		t.Errorf("expected 'would close' in output, got: %q", out)
	}
	if !strings.Contains(out, "no changes made") {
		t.Errorf("expected 'no changes made' suffix, got: %q", out)
	}
}

func TestCmdOrderSweepNudgeMailDryRun_NoBeadsClosed(t *testing.T) {
	// Dry-run must not close any beads.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	seed := []beads.Bead{
		nudgeSeed("n1", "nudge-1", now.Add(-nudgeMailSweepDefaultNudgeTTL-time.Second)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	var stdout, stderr bytes.Buffer
	cmdOrderSweepNudgeMailDryRun(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, false, &stdout, &stderr)

	// The bead should remain open.
	open, _ := store.ListOpen()
	if len(open) != 1 {
		t.Errorf("dry-run closed a bead; want 1 open bead, got %d", len(open))
	}
}

// nudgeSweepFailingList wraps MemStore and forces List to fail, simulating an
// unreadable/unavailable store during a candidate listing.
type nudgeSweepFailingList struct {
	*beads.MemStore
}

func (s *nudgeSweepFailingList) List(_ beads.ListQuery) ([]beads.Bead, error) {
	return nil, fmt.Errorf("store unavailable")
}

func TestCmdOrderSweepNudgeMailDryRun_ListErrorReturnsNonZero(t *testing.T) {
	// A failed candidate listing in --dry-run must surface the error and signal
	// failure (non-zero), not report "nothing to close".
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	store := &nudgeSweepFailingList{MemStore: beads.NewMemStoreFrom(100, nil, nil)}

	var stdout, stderr bytes.Buffer
	code := cmdOrderSweepNudgeMailDryRun(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, false, &stdout, &stderr)
	if code == 0 {
		t.Errorf("expected non-zero exit code on list error, got %d", code)
	}
	if !strings.Contains(stderr.String(), "gc order sweep-nudge-mail:") {
		t.Errorf("expected error on stderr, got: %q", stderr.String())
	}
	if strings.Contains(stdout.String(), "nothing to close") {
		t.Errorf("must not report 'nothing to close' when the listing failed, got: %q", stdout.String())
	}
}

func TestCmdOrderSweepNudgeMailRun_ListErrorReturnsNonZero(t *testing.T) {
	// A fatal candidate-listing failure on the normal (non-dry-run) path must
	// surface the error and signal failure (non-zero), not print a success
	// summary — the symmetric counterpart of the dry-run list-error test.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	store := &nudgeSweepFailingList{MemStore: beads.NewMemStoreFrom(100, nil, nil)}

	var stdout, stderr bytes.Buffer
	code := cmdOrderSweepNudgeMailRun(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, false, &stdout, &stderr)
	if code == 0 {
		t.Errorf("expected non-zero exit code on list error, got %d", code)
	}
	if !strings.Contains(stderr.String(), "gc order sweep-nudge-mail:") {
		t.Errorf("expected error on stderr, got: %q", stderr.String())
	}
	if strings.Contains(stdout.String(), "closed") {
		t.Errorf("must not print a success summary when the listing failed, got: %q", stdout.String())
	}
	if strings.Contains(stdout.String(), "nothing to close") {
		t.Errorf("must not report 'nothing to close' when the listing failed, got: %q", stdout.String())
	}
}

func TestCountStaleNudgeMail_ListErrorPropagates(t *testing.T) {
	// countStaleNudgeMail must return the underlying list error rather than a
	// silent zero count, so callers can fail closed.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	store := &nudgeSweepFailingList{MemStore: beads.NewMemStoreFrom(100, nil, nil)}

	_, err := countStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, 0)
	if err == nil {
		t.Fatal("expected non-nil error when the store listing fails")
	}
}

// --- Watchdog tests ---

func TestRunNudgeMailSweepWatchdog_ClosesStaleBeads(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	seed := []beads.Bead{
		nudgeSeed("nudge-stale", "nudge-s", now.Add(-nudgeMailSweepDefaultNudgeTTL-time.Second)),
		mailSeed("mail-stale", now.Add(-nudgeMailSweepDefaultMailTTL-time.Second)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, nudgeMailSweepWatchdogCloseBudget)
	if err != nil {
		t.Fatalf("watchdog sweep: %v", err)
	}
	if result.NudgeClosed != 1 {
		t.Errorf("watchdog: NudgeClosed = %d, want 1", result.NudgeClosed)
	}
	if result.MailClosed != 1 {
		t.Errorf("watchdog: MailClosed = %d, want 1", result.MailClosed)
	}
}

func TestRunNudgeMailSweepWatchdog_RespectsWatchdogInterval(t *testing.T) {
	// Simulate CityRuntime watchdog interval guard by checking that the second
	// call within the interval would be skipped (tests the interval constant).
	if nudgeMailSweepWatchdogInterval <= 0 {
		t.Fatal("nudgeMailSweepWatchdogInterval must be positive")
	}
	// The watchdog fires when now.Sub(last) >= nudgeMailSweepWatchdogInterval.
	last := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nowJustBefore := last.Add(nudgeMailSweepWatchdogInterval - time.Second)
	nowJustAfter := last.Add(nudgeMailSweepWatchdogInterval)

	if nowJustBefore.Sub(last) >= nudgeMailSweepWatchdogInterval {
		t.Error("interval guard: should not fire just before deadline")
	}
	if nowJustAfter.Sub(last) < nudgeMailSweepWatchdogInterval {
		t.Error("interval guard: should fire at or after deadline")
	}
}

func TestCountStaleNudgeMail_MatchesSweepCounts(t *testing.T) {
	// countStaleNudgeMail should return the same counts that sweepStaleNudgeMail closes.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := nudgeMailSweepDefaultNudgeTTL
	mailTTL := nudgeMailSweepDefaultMailTTL

	seed := []beads.Bead{
		nudgeSeed("n1", "nudge-1", now.Add(-nudgeTTL-time.Second)),
		nudgeSeed("n2", "nudge-2", now.Add(-nudgeTTL-time.Second)),
		mailSeed("m1", now.Add(-mailTTL-time.Second)),
		nudgeSeed("n-fresh", "nudge-fresh", now.Add(-nudgeTTL+time.Second)), // fresh, should not count
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	counts, err := countStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, mailTTL, nudgeMailSweepDefaultUnreadMailTTL, 0)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if counts.NudgeClosed != 2 {
		t.Errorf("count: NudgeClosed = %d, want 2", counts.NudgeClosed)
	}
	if counts.MailClosed != 1 {
		t.Errorf("count: MailClosed = %d, want 1", counts.MailClosed)
	}
}

// --- #5877: cfg.Mail.RetentionTTL wiring ---

func TestSweepStaleNudgeMail_ZeroMailTTLSkipsMailPhase(t *testing.T) {
	// mailTTL <= 0 must skip the mail-close phase entirely rather than being
	// treated as a zero-length window (which would close every read mail bead
	// immediately, regardless of age).
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := nudgeMailSweepDefaultNudgeTTL
	seed := []beads.Bead{
		nudgeSeed("n1", "nudge-1", now.Add(-nudgeTTL-time.Second)),
		mailSeed("m-old", now.Add(-24*time.Hour)),
		mailSeed("m-new", now),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, 0, nudgeMailSweepDefaultUnreadMailTTL, 0)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if result.NudgeClosed != 1 {
		t.Errorf("NudgeClosed = %d, want 1 (mail-ttl=0 must not affect the nudge phase)", result.NudgeClosed)
	}
	if result.MailClosed != 0 {
		t.Errorf("MailClosed = %d, want 0 (mail-ttl=0 must skip the mail phase)", result.MailClosed)
	}
	open, _ := store.ListOpen()
	if len(open) != 2 {
		t.Errorf("expected both mail beads to remain open, got %d open beads", len(open))
	}
}

func TestCountStaleNudgeMail_ZeroMailTTLSkipsMailPhase(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := nudgeMailSweepDefaultNudgeTTL
	seed := []beads.Bead{
		mailSeed("m-old", now.Add(-24*time.Hour)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	counts, err := countStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, 0, nudgeMailSweepDefaultUnreadMailTTL, 0)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if counts.MailClosed != 0 {
		t.Errorf("MailClosed = %d, want 0 with mail-ttl=0", counts.MailClosed)
	}
}

func TestNudgeMailSweepMailTTLForConfig_UnsetUsesDefault(t *testing.T) {
	// A city that has never touched [mail] must keep today's 60-minute default.
	got := nudgeMailSweepMailTTLForConfig(&config.City{}, io.Discard)
	if got != nudgeMailSweepDefaultMailTTL {
		t.Errorf("got %s, want default %s", got, nudgeMailSweepDefaultMailTTL)
	}
	// A nil cfg (no config loaded) must behave the same way.
	got = nudgeMailSweepMailTTLForConfig(nil, io.Discard)
	if got != nudgeMailSweepDefaultMailTTL {
		t.Errorf("nil cfg: got %s, want default %s", got, nudgeMailSweepDefaultMailTTL)
	}
}

func TestNudgeMailSweepMailTTLForConfig_CustomDurationUsed(t *testing.T) {
	cfg := &config.City{Mail: config.MailConfig{RetentionTTL: "15m"}}
	got := nudgeMailSweepMailTTLForConfig(cfg, io.Discard)
	if got != 15*time.Minute {
		t.Errorf("got %s, want 15m", got)
	}
}

func TestNudgeMailSweepMailTTLForConfig_ExplicitZeroDisables(t *testing.T) {
	cfg := &config.City{Mail: config.MailConfig{RetentionTTL: "0"}}
	got := nudgeMailSweepMailTTLForConfig(cfg, io.Discard)
	if got != 0 {
		t.Errorf("got %s, want 0 (disabled)", got)
	}
}

func TestNudgeMailSweepMailTTLForConfig_InvalidFallsBackToDefault(t *testing.T) {
	var stderr bytes.Buffer
	cfg := &config.City{Mail: config.MailConfig{RetentionTTL: "not-a-duration"}}
	got := nudgeMailSweepMailTTLForConfig(cfg, &stderr)
	if got != nudgeMailSweepDefaultMailTTL {
		t.Errorf("got %s, want default %s on invalid config", got, nudgeMailSweepDefaultMailTTL)
	}
	if !strings.Contains(stderr.String(), "not-a-duration") {
		t.Errorf("expected stderr note about the invalid value, got: %q", stderr.String())
	}
}

func TestNudgeMailSweepMailTTLForCity_MissingConfigIsSilent(t *testing.T) {
	// A city with no city.toml is a legitimate no-config case: fall back to the
	// caller's value without nagging the operator every 5 minutes.
	var stderr bytes.Buffer
	got := nudgeMailSweepMailTTLForCity(t.TempDir(), nudgeMailSweepDefaultMailTTL, &stderr)
	if got != nudgeMailSweepDefaultMailTTL {
		t.Errorf("got %s, want fallback %s", got, nudgeMailSweepDefaultMailTTL)
	}
	if stderr.String() != "" {
		t.Errorf("expected no stderr note for a missing city.toml, got: %q", stderr.String())
	}
}

func TestNudgeMailSweepMailTTLForCity_UnparseableConfigWarnsAndFallsBack(t *testing.T) {
	// A config that exists and will not parse is the case that leaves a
	// configured retention_ttl looking applied when it is not, so it must be
	// reported -- but it must not stop the sweep.
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("this is not valid toml\n"), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}

	var stderr bytes.Buffer
	got := nudgeMailSweepMailTTLForCity(cityPath, nudgeMailSweepDefaultMailTTL, &stderr)
	if got != nudgeMailSweepDefaultMailTTL {
		t.Errorf("got %s, want fallback %s", got, nudgeMailSweepDefaultMailTTL)
	}
	if !strings.Contains(stderr.String(), "nudge-mail-sweep:") {
		t.Errorf("expected a stderr note about the unloadable config, got: %q", stderr.String())
	}
}

func TestNudgeMailSweepMailTTLForCity_ConfiguredValueUsed(t *testing.T) {
	cityPath := t.TempDir()
	cityTOML := "[workspace]\nname = \"test-city\"\n\n[mail]\nretention_ttl = \"15m\"\n"
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(cityTOML), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}

	var stderr bytes.Buffer
	got := nudgeMailSweepMailTTLForCity(cityPath, nudgeMailSweepDefaultMailTTL, &stderr)
	if got != 15*time.Minute {
		t.Errorf("got %s, want 15m from [mail] retention_ttl", got)
	}
	if stderr.String() != "" {
		t.Errorf("expected no stderr note for a valid config, got: %q", stderr.String())
	}
}

func TestValidateNudgeMailSweepFlags(t *testing.T) {
	cases := []struct {
		name                  string
		nudgeTTL              time.Duration
		mailTTL               time.Duration
		unreadMailTTL         time.Duration
		mailTTLExplicit       bool
		unreadMailTTLExplicit bool
		wantErr               bool
	}{
		{"defaults ok", nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, false, false, false},
		{"nudge-ttl zero rejected", 0, nudgeMailSweepDefaultMailTTL, 0, false, false, true},
		{"nudge-ttl negative rejected", -time.Minute, nudgeMailSweepDefaultMailTTL, 0, false, false, true},
		{"explicit mail-ttl zero accepted", nudgeMailSweepDefaultNudgeTTL, 0, 0, true, false, false},
		{"explicit mail-ttl negative rejected", nudgeMailSweepDefaultNudgeTTL, -time.Minute, 0, true, false, true},
		{"unset mail-ttl zero not validated here", nudgeMailSweepDefaultNudgeTTL, 0, 0, false, false, false},
		{"explicit unread-mail-ttl zero accepted", nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, 0, false, true, false},
		{"explicit unread-mail-ttl positive accepted", nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, 7 * 24 * time.Hour, false, true, false},
		{"explicit unread-mail-ttl negative rejected", nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, -time.Minute, false, true, true},
		{"unset unread-mail-ttl not validated here", nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, -time.Minute, false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateNudgeMailSweepFlags(tc.nudgeTTL, tc.mailTTL, tc.unreadMailTTL, tc.mailTTLExplicit, tc.unreadMailTTLExplicit)
			if (err != nil) != tc.wantErr {
				t.Errorf("validateNudgeMailSweepFlags(%s, %s, %s, %v, %v) err = %v, wantErr %v", tc.nudgeTTL, tc.mailTTL, tc.unreadMailTTL, tc.mailTTLExplicit, tc.unreadMailTTLExplicit, err, tc.wantErr)
			}
		})
	}
}

// --- #5240: opt-in unread-mail phase ---

func TestSweepStaleNudgeMail_ZeroUnreadMailTTLSkipsUnreadPhase(t *testing.T) {
	// unreadMailTTL <= 0 must skip the unread-mail phase entirely rather than
	// being treated as a zero-length window (which would close every unread
	// mail bead immediately, regardless of age).
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	nudgeTTL := nudgeMailSweepDefaultNudgeTTL
	seed := []beads.Bead{
		nudgeSeed("n1", "nudge-1", now.Add(-nudgeTTL-time.Second)),
		unreadMailSeed("unread-old", now.Add(-30*24*time.Hour)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeTTL, nudgeMailSweepDefaultMailTTL, 0, 0)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if result.NudgeClosed != 1 {
		t.Errorf("NudgeClosed = %d, want 1 (unread-mail-ttl=0 must not affect the nudge phase)", result.NudgeClosed)
	}
	if result.MailClosed != 0 {
		t.Errorf("MailClosed = %d, want 0 (unread-mail-ttl=0 must skip the unread phase)", result.MailClosed)
	}
	got, err := store.Get("unread-old")
	if err != nil {
		t.Fatalf("Get(unread-old): %v", err)
	}
	if got.Status != "open" {
		t.Errorf("unread-old status = %q, want open", got.Status)
	}
}

func TestCountStaleNudgeMail_ZeroUnreadMailTTLSkipsUnreadPhase(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	seed := []beads.Bead{
		unreadMailSeed("unread-old", now.Add(-30*24*time.Hour)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	counts, err := countStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, nil, now, nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, 0, 0)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if counts.MailClosed != 0 {
		t.Errorf("MailClosed = %d, want 0 with unread-mail-ttl=0", counts.MailClosed)
	}
	got, err := store.Get("unread-old")
	if err != nil {
		t.Fatalf("Get(unread-old): %v", err)
	}
	if got.Status != "open" {
		t.Errorf("unread-old status = %q, want open", got.Status)
	}
}

func TestNudgeMailSweepUnreadMailTTLForConfig_UnsetDisables(t *testing.T) {
	// The unread-mail phase is opt-in: a city that has never touched
	// [mail] unread_retention_ttl must not close unread mail.
	if got := nudgeMailSweepUnreadMailTTLForConfig(&config.City{}, io.Discard); got != 0 {
		t.Errorf("got %s, want 0 (disabled)", got)
	}
	if got := nudgeMailSweepUnreadMailTTLForConfig(nil, io.Discard); got != 0 {
		t.Errorf("nil cfg: got %s, want 0 (disabled)", got)
	}
}

func TestNudgeMailSweepUnreadMailTTLForConfig_CustomDurationUsed(t *testing.T) {
	cfg := &config.City{Mail: config.MailConfig{UnreadRetentionTTL: "168h"}}
	if got := nudgeMailSweepUnreadMailTTLForConfig(cfg, io.Discard); got != 168*time.Hour {
		t.Errorf("got %s, want 168h", got)
	}
}

func TestNudgeMailSweepUnreadMailTTLForConfig_ExplicitZeroDisables(t *testing.T) {
	cfg := &config.City{Mail: config.MailConfig{UnreadRetentionTTL: "0"}}
	if got := nudgeMailSweepUnreadMailTTLForConfig(cfg, io.Discard); got != 0 {
		t.Errorf("got %s, want 0 (disabled)", got)
	}
}

func TestNudgeMailSweepUnreadMailTTLForConfig_InvalidDisablesWithNote(t *testing.T) {
	var stderr bytes.Buffer
	cfg := &config.City{Mail: config.MailConfig{UnreadRetentionTTL: "not-a-duration"}}
	if got := nudgeMailSweepUnreadMailTTLForConfig(cfg, &stderr); got != 0 {
		t.Errorf("got %s, want 0 (disabled) on invalid config", got)
	}
	if !strings.Contains(stderr.String(), "not-a-duration") {
		t.Errorf("expected stderr note about the invalid value, got: %q", stderr.String())
	}
}

func TestNudgeMailSweepUnreadMailTTLForCity_MissingConfigIsSilent(t *testing.T) {
	var stderr bytes.Buffer
	got := nudgeMailSweepUnreadMailTTLForCity(t.TempDir(), nudgeMailSweepDefaultUnreadMailTTL, &stderr)
	if got != 0 {
		t.Errorf("got %s, want fallback 0", got)
	}
	if stderr.String() != "" {
		t.Errorf("expected no stderr note for a missing city.toml, got: %q", stderr.String())
	}
}

func TestNudgeMailSweepUnreadMailTTLForCity_ConfiguredValueUsed(t *testing.T) {
	cityPath := t.TempDir()
	cityTOML := "[workspace]\nname = \"test-city\"\n\n[mail]\nunread_retention_ttl = \"168h\"\n"
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(cityTOML), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}

	var stderr bytes.Buffer
	got := nudgeMailSweepUnreadMailTTLForCity(cityPath, nudgeMailSweepDefaultUnreadMailTTL, &stderr)
	if got != 168*time.Hour {
		t.Errorf("got %s, want 168h from [mail] unread_retention_ttl", got)
	}
	if stderr.String() != "" {
		t.Errorf("expected no stderr note for a valid config, got: %q", stderr.String())
	}
}

func TestRunNudgeMailSweepWatchdog_UnreadMailOptIn(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		unreadTTL  string
		wantStatus string
	}{
		{"unset leaves unread mail open", "", "open"},
		{"configured closes aged unread mail", "168h", "closed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seed := []beads.Bead{
				unreadMailSeed("unread-old", now.Add(-30*24*time.Hour)),
			}
			store := beads.NewMemStoreFrom(100, seed, nil)

			cr := &CityRuntime{
				cityName: "test-city",
				cfg: &config.City{
					Workspace: config.Workspace{Name: "test-city"},
					Mail:      config.MailConfig{UnreadRetentionTTL: tc.unreadTTL},
				},
				standaloneCityStore: store,
				stdout:              io.Discard,
				stderr:              io.Discard,
				logPrefix:           "gc test",
			}
			cr.runNudgeMailSweepWatchdog(cr.cfg, now)

			got, err := store.Get("unread-old")
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if got.Status != tc.wantStatus {
				t.Errorf("unread-old status = %s, want %s", got.Status, tc.wantStatus)
			}
		})
	}
}

func TestRunNudgeMailSweepWatchdog_UnsetConfigUsesDefaultMailTTL(t *testing.T) {
	// Regression guard: a city that has never touched [mail] must keep
	// closing read mail at the 60-minute default via the watchdog.
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	seed := []beads.Bead{
		mailSeed("mail-stale", now.Add(-nudgeMailSweepDefaultMailTTL-time.Second)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	cr := &CityRuntime{
		cityName:            "test-city",
		cfg:                 &config.City{Workspace: config.Workspace{Name: "test-city"}},
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
	}
	cr.runNudgeMailSweepWatchdog(cr.cfg, now)

	got, err := store.Get("mail-stale")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "closed" {
		t.Errorf("mail-stale status = %s, want closed (default 60m TTL should still apply)", got.Status)
	}
}

func TestRunNudgeMailSweepWatchdog_CustomMailRetentionTTLUsed(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	seed := []beads.Bead{
		mailSeed("mail-15m", now.Add(-20*time.Minute)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	cr := &CityRuntime{
		cityName: "test-city",
		cfg: &config.City{
			Workspace: config.Workspace{Name: "test-city"},
			Mail:      config.MailConfig{RetentionTTL: "15m"},
		},
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
	}
	cr.runNudgeMailSweepWatchdog(cr.cfg, now)

	got, err := store.Get("mail-15m")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "closed" {
		t.Errorf("mail-15m status = %s, want closed (a mail bead older than the configured 15m TTL should be swept)", got.Status)
	}
}

func TestRunNudgeMailSweepWatchdog_ExplicitZeroDisablesMailSweep(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	// The stale nudge bead is the witness that the watchdog body actually ran:
	// without it, "mail-old stayed open" would also hold if the sweep no-opped
	// for an unrelated reason (interval gate, empty routed store, an early
	// return) and never reached the mailTTL > 0 guard this test names.
	seed := []beads.Bead{
		nudgeSeed("nudge-stale", "nudge-1", now.Add(-nudgeMailSweepDefaultNudgeTTL-time.Second)),
		mailSeed("mail-old", now.Add(-24*time.Hour)),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	cr := &CityRuntime{
		cityName: "test-city",
		cfg: &config.City{
			Workspace: config.Workspace{Name: "test-city"},
			Mail:      config.MailConfig{RetentionTTL: "0"},
		},
		standaloneCityStore: store,
		stdout:              io.Discard,
		stderr:              io.Discard,
		logPrefix:           "gc test",
	}
	cr.runNudgeMailSweepWatchdog(cr.cfg, now)

	gotNudge, err := store.Get("nudge-stale")
	if err != nil {
		t.Fatalf("Get nudge-stale: %v", err)
	}
	if gotNudge.Status != "closed" {
		t.Fatalf("nudge-stale status = %s, want closed (retention_ttl=0 must not disable the nudge phase; the watchdog body did not run)", gotNudge.Status)
	}

	got, err := store.Get("mail-old")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != "open" {
		t.Errorf("mail-old status = %s, want open (explicit retention_ttl=0 must disable the mail-close phase)", got.Status)
	}
}

// TestSweepStaleNudgeMail_CloseReasonNamesAgeAndThreshold pins the
// self-diagnosing close_reason (gastownhall/gascity#4299): a swept nudge
// records why it was swept, its age and the retention window it exceeded, so a
// misfire can be diagnosed from the bead alone.
func TestSweepStaleNudgeMail_CloseReasonNamesAgeAndThreshold(t *testing.T) {
	now := time.Date(2026, 7, 10, 6, 0, 58, 0, time.UTC)
	nudgeTTL := 10 * time.Minute

	seed := []beads.Bead{
		nudgeSeed("nudge-aged", "nudge-aged", now.Add(-(11*time.Minute + 4*time.Second))),
		nudgeSeed("nudge-undated", "nudge-undated", time.Time{}),
	}
	store := beads.NewMemStoreFrom(100, seed, nil)

	result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: store}, beads.MailStore{Store: store}, &nudgequeue.State{}, now, nudgeTTL, 0, 0, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.NudgeClosed != 2 {
		t.Fatalf("NudgeClosed = %d, want 2", result.NudgeClosed)
	}

	aged, err := store.Get("nudge-aged")
	if err != nil {
		t.Fatalf("Get(nudge-aged): %v", err)
	}
	if aged.Metadata["state"] != "gc-swept" || aged.Status != "closed" {
		t.Fatalf("nudge-aged state=%q status=%q, want gc-swept closed", aged.Metadata["state"], aged.Status)
	}
	reason := aged.Metadata["close_reason"]
	if !strings.HasPrefix(reason, "nudge gc-swept:") {
		t.Errorf("close_reason = %q, want prefix %q", reason, "nudge gc-swept:")
	}
	for _, want := range []string{"not in the live nudge queue", "age 11m4s", "10m0s"} {
		if !strings.Contains(reason, want) {
			t.Errorf("close_reason = %q, want it to contain %q", reason, want)
		}
	}

	undated, err := store.Get("nudge-undated")
	if err != nil {
		t.Fatalf("Get(nudge-undated): %v", err)
	}
	undatedReason := undated.Metadata["close_reason"]
	if !strings.Contains(undatedReason, "age unknown") {
		t.Errorf("zero CreatedAt close_reason = %q, want it to contain %q", undatedReason, "age unknown")
	}
	// validation.on-close=error rejects a close_reason under 20 characters.
	if len(undatedReason) < 20 {
		t.Errorf("close_reason %q is %d chars, want >= 20", undatedReason, len(undatedReason))
	}
}

// TestSweepStaleNudgeMail_StaleCacheDoesNotOverwriteTerminalShadow pins the
// live candidate read (gastownhall/gascity#4299). In the controller the
// nudges store sits under a CachingStore that can still list a shadow as open
// state=queued after another process (a gc nudge deliver or drain paying its
// own debt) has closed it in the backing store. The sweep writes from its
// candidate list without re-checking, so the list must come from the backing
// store; otherwise a delivered or failed nudge is relabelled gc-swept-stale.
func TestSweepStaleNudgeMail_StaleCacheDoesNotOverwriteTerminalShadow(t *testing.T) {
	for _, tc := range []struct {
		name, state, terminalReason, closeReason string
	}{
		{name: "failed", state: "failed", terminalReason: "dead-letter", closeReason: "nudge failed: dead-lettered after max attempts"},
		{name: "injected", state: "injected", terminalReason: "provider-nudge-return", closeReason: "nudge injected: delivered to the session"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 7, 10, 6, 0, 58, 0, time.UTC)
			const beadID, nudgeID = "nudge-relabel", "nudge-relabel"
			mem := beads.NewMemStoreFrom(100, []beads.Bead{nudgeSeed(beadID, nudgeID, now.Add(-11*time.Minute))}, nil)
			cache := beads.NewCachingStore(mem, nil)
			if err := cache.Prime(context.Background()); err != nil {
				t.Fatalf("Prime: %v", err)
			}

			// Another process closes the shadow in the backing store; the
			// cache is not told.
			if err := mem.SetMetadataBatch(beadID, map[string]string{
				"state":           tc.state,
				"terminal_reason": tc.terminalReason,
				"close_reason":    tc.closeReason,
			}); err != nil {
				t.Fatalf("SetMetadataBatch: %v", err)
			}
			if err := mem.Close(beadID); err != nil {
				t.Fatalf("Close: %v", err)
			}

			// Precondition: the cached view still lists the shadow open, so
			// the sweep runs inside the stale-cache window this test pins.
			cached, err := cache.List(beads.ListQuery{Label: nudgeBeadLabel})
			if err != nil {
				t.Fatalf("listing through the cache: %v", err)
			}
			if len(cached) != 1 || cached[0].Status != "open" {
				t.Fatalf("cached shadows = %+v, want 1 open shadow (stale-cache precondition)", cached)
			}

			result, err := sweepStaleNudgeMail(beads.NudgesStore{Store: cache}, beads.MailStore{Store: cache}, &nudgequeue.State{}, now, nudgeMailSweepDefaultNudgeTTL, 0, 0, 0)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result.NudgeClosed != 0 {
				t.Errorf("NudgeClosed = %d, want 0", result.NudgeClosed)
			}
			got, err := mem.Get(beadID)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			for key, want := range map[string]string{
				"state":           tc.state,
				"terminal_reason": tc.terminalReason,
				"close_reason":    tc.closeReason,
			} {
				if got.Metadata[key] != want {
					t.Errorf("backing %s = %q, want %q", key, got.Metadata[key], want)
				}
			}
		})
	}
}

// TestSweepStaleNudgeMail_DeadLetterWithUnpaidDebtSurvives pins the gc 1.3.2
// loss path of gastownhall/gascity#4299: a nudge dead-lettered while its
// shadow store rejected writes keeps an open state=queued shadow and an unpaid
// shadow debt. The sweep must treat it as live, so the debt's payer writes the
// truthful failed record instead of the sweep writing gc-swept-stale.
func TestSweepStaleNudgeMail_DeadLetterWithUnpaidDebtSurvives(t *testing.T) {
	h := newNQCharHarness(t)
	enqueueAndClaimForTest(t, h, "n-1")
	h.failWrites = true
	dead, err := recordQueuedNudgeFailureDetailed(h.city, h.shadow(), []string{"n-1"}, errNudgeManualDrop, time.Now())
	h.failWrites = false
	if err != nil || len(dead) != 1 {
		t.Fatalf("dead-letter = %v, %v", nqCharItems(dead), err)
	}
	requireShadowStateForTest(t, h, "n-1", "queued")

	sweepAt := time.Now().Add(11 * time.Minute)
	state := loadNudgeStateForTest(t, h.city)
	result, err := sweepStaleNudgeMail(h.shadow(), beads.MailStore{Store: h.store()}, &state, sweepAt,
		nudgeMailSweepDefaultNudgeTTL, 0, 0, nudgeMailSweepWatchdogCloseBudget)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if result.NudgeClosed != 0 {
		t.Fatalf("NudgeClosed = %d, want 0: a dead letter with an unpaid debt was swept", result.NudgeClosed)
	}
	shadow, ok, err := nudgeFrontDoor(h.shadow()).FindIncludingTerminal("n-1")
	if err != nil || !ok {
		t.Fatalf("shadow of n-1: ok=%v err=%v", ok, err)
	}
	if !shadow.Open || shadow.State != "queued" {
		t.Fatalf("shadow of n-1 after the sweep = state %q open %v, want open queued", shadow.State, shadow.Open)
	}

	if err := controllerPassForTest(h, sweepAt); err != nil {
		t.Fatalf("controller pass: %v", err)
	}
	requireShadowStateForTest(t, h, "n-1", "failed")
}

// TestSweepStaleNudgeMail_QueuedNudgeBeforeExpirySurvivesUTCNegativeHost is
// the reporter's scenario from gastownhall/gascity#4299: on a UTC-6 host a
// nudge queued for a busy target that never claims it must survive the
// watchdog's sweep 11 minutes later, still queued with its 24h expires_at. The
// sweep compares time instants, so the host zone plays no part.
func TestSweepStaleNudgeMail_QueuedNudgeBeforeExpirySurvivesUTCNegativeHost(t *testing.T) {
	prevLocal := time.Local
	time.Local = time.FixedZone("UTC-6", -6*3600)
	t.Cleanup(func() { time.Local = prevLocal })

	h := newNQCharHarness(t)
	item := h.item("n-1", "alpha", 0, queuedNudgeOptions{})
	if err := enqueueQueuedNudgeWithStore(h.city, h.shadow(), item); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	sweepAt := time.Now().Add(11 * time.Minute)
	state := loadNudgeStateForTest(t, h.city)
	result, err := sweepStaleNudgeMail(h.shadow(), beads.MailStore{Store: h.store()}, &state, sweepAt,
		nudgeMailSweepDefaultNudgeTTL, nudgeMailSweepDefaultMailTTL, nudgeMailSweepDefaultUnreadMailTTL, nudgeMailSweepWatchdogCloseBudget)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if result.NudgeClosed != 0 {
		t.Fatalf("NudgeClosed = %d, want 0: a queued nudge was swept before its expiry", result.NudgeClosed)
	}
	shadow, ok, err := nudgeFrontDoor(h.shadow()).FindIncludingTerminal("n-1")
	if err != nil || !ok {
		t.Fatalf("shadow of n-1: ok=%v err=%v", ok, err)
	}
	if !shadow.Open || shadow.State != "queued" {
		t.Fatalf("shadow of n-1 = state %q open %v, want open queued", shadow.State, shadow.Open)
	}
	if want := item.CreatedAt.Add(defaultQueuedNudgeTTL); !shadow.ExpiresAt.Equal(want) {
		t.Errorf("shadow ExpiresAt = %s, want %s (24h after enqueue)", shadow.ExpiresAt, want)
	}
}

package main

import "testing"

// TestFormatDeadAssigneeReopenedMessage pins the operator-facing wording for
// bead.dead_assignee_reopened, including the bare-template-as-assignee case
// (ga-r22k2y): some routing paths write the template name itself into
// Assignee rather than a concrete session identity, and reusing the generic
// "assigned to dead session <template>" wording there is misleading — no
// session named after the template ever existed to die. deadAssignee ==
// routedTo is the signal that distinguishes the two shapes. A store-blocked
// claim is not reopened, so in either shape its text says it stays blocked
// and names no pool reclaim (#7685).
func TestFormatDeadAssigneeReopenedMessage(t *testing.T) {
	tests := []struct {
		name         string
		beadID       string
		deadAssignee string
		routedTo     string
		blocked      bool
		want         string
	}{
		{
			name:         "dead named session distinct from route",
			beadID:       "gc-1",
			deadAssignee: "sess-dead-123",
			routedTo:     "worker",
			want: "reopened routed work gc-1 assigned to dead session sess-dead-123 " +
				"(route worker); assignee cleared so the pool can reclaim it",
		},
		{
			name:         "bare template name as assignee",
			beadID:       "gc-2",
			deadAssignee: "worker",
			routedTo:     "worker",
			want: "reopened routed work gc-2 routed to worker with no live session " +
				"claiming it; assignee cleared so the pool can reclaim it",
		},
		{
			name:         "empty assignee never reads as the bare-template case",
			beadID:       "gc-3",
			deadAssignee: "",
			routedTo:     "worker",
			want: "reopened routed work gc-3 assigned to dead session <unknown> " +
				"(route worker); assignee cleared so the pool can reclaim it",
		},
		{
			name:         "store-blocked claim of a dead session",
			beadID:       "gc-4",
			deadAssignee: "sess-dead-123",
			routedTo:     "worker",
			blocked:      true,
			want: "released blocked work gc-4 assigned to dead session sess-dead-123 " +
				"(route worker); assignee cleared, and it stays blocked until its hold is lifted",
		},
		{
			name:         "store-blocked claim under the bare template name",
			beadID:       "gc-5",
			deadAssignee: "worker",
			routedTo:     "worker",
			blocked:      true,
			want: "released blocked work gc-5 routed to worker with no live session " +
				"claiming it; assignee cleared, and it stays blocked until its hold is lifted",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := formatDeadAssigneeReopenedMessage(tc.beadID, tc.deadAssignee, tc.routedTo, tc.blocked)
			if got != tc.want {
				t.Fatalf("formatDeadAssigneeReopenedMessage(%q, %q, %q, %t) = %q, want %q",
					tc.beadID, tc.deadAssignee, tc.routedTo, tc.blocked, got, tc.want)
			}
		})
	}
}

// The orphan release's stderr line names each claim it gave back; a
// store-blocked one says it stays blocked, since only its dead assignee was
// cleared (#7685).
func TestReleasedOrphanedPoolWorkLine(t *testing.T) {
	if got, want := releasedOrphanedPoolWorkLine(releasedPoolAssignment{ID: "gc-1"}), "released orphaned pool work: gc-1"; got != want {
		t.Fatalf("line = %q, want %q", got, want)
	}
	want := "released orphaned pool work: gc-2 (assignee cleared; it stays blocked until its hold is lifted)"
	if got := releasedOrphanedPoolWorkLine(releasedPoolAssignment{ID: "gc-2", Blocked: true}); got != want {
		t.Fatalf("blocked line = %q, want %q", got, want)
	}
}

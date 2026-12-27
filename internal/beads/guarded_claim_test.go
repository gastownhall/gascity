package beads

import (
	"errors"
	"fmt"
	"testing"
)

// guardedClaimRow is a one-row model of the server side of a guarded
// assignment: the write lands only while status=open and the assignee equals
// the expected one, exactly as the serve checks expected_status and
// expected_assignee inside its writing transaction.
type guardedClaimRow struct {
	bead    Bead
	missing bool
	writes  []string // the expected assignee of each write attempted
	// beforeWrite, when set, mutates the row just before the n-th write is
	// checked (1-based), modeling a racing writer.
	beforeWrite func(n int, row *Bead)
}

func (r *guardedClaimRow) assign(claimant string) claimAssignFunc {
	return func(expected string) (Bead, bool, error) {
		r.writes = append(r.writes, expected)
		if r.missing {
			return Bead{}, false, fmt.Errorf("bead %q: %w", r.bead.ID, ErrNotFound)
		}
		if r.beforeWrite != nil {
			r.beforeWrite(len(r.writes), &r.bead)
		}
		if r.bead.Status != "open" || r.bead.Assignee != expected {
			return Bead{}, false, nil
		}
		r.bead.Status, r.bead.Assignee = "in_progress", claimant
		return Bead{}, true, nil
	}
}

func (r *guardedClaimRow) get(string) (Bead, error) {
	if r.missing {
		return Bead{}, fmt.Errorf("bead %q: %w", r.bead.ID, ErrNotFound)
	}
	return r.bead, nil
}

func TestClaimByGuardedAssignmentClassifiesEveryRowState(t *testing.T) {
	for _, tc := range []struct {
		name       string
		row        Bead
		wantWon    bool
		wantWrites []string
		wantHolder string
	}{
		{"unassigned open bead is claimed in one write", Bead{Status: "open"}, true, []string{""}, "worker-a"},
		{"bead slung to the claimant is claimed on the retry", Bead{Status: "open", Assignee: "worker-a"}, true, []string{"", "worker-a"}, "worker-a"},
		{"re-claim of a bead the claimant holds is idempotent", Bead{Status: "in_progress", Assignee: "worker-a"}, true, []string{""}, "worker-a"},
		{"bead another agent holds is lost", Bead{Status: "in_progress", Assignee: "worker-b"}, false, []string{""}, "worker-b"},
		{"bead slung to another agent is lost", Bead{Status: "open", Assignee: "worker-b"}, false, []string{""}, "worker-b"},
		{"closed bead is lost", Bead{Status: "closed"}, false, []string{""}, ""},
		{"blocked bead assigned to the claimant is lost", Bead{Status: "blocked", Assignee: "worker-a"}, false, []string{""}, "worker-a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := &guardedClaimRow{bead: tc.row}
			row.bead.ID = "gc-1"
			bead, won, err := claimByGuardedAssignment("gc-1", "worker-a", row.assign("worker-a"), row.get)
			if err != nil {
				t.Fatalf("claim: %v", err)
			}
			if won != tc.wantWon {
				t.Fatalf("won = %v, want %v", won, tc.wantWon)
			}
			if won && (bead.ID != "gc-1" || bead.Assignee != "worker-a" || bead.Status != "in_progress") {
				t.Fatalf("claimed bead = %+v, want gc-1 in_progress for worker-a", bead)
			}
			if !won && bead.ID != "" {
				t.Fatalf("lost claim returned bead %+v, want zero", bead)
			}
			if fmt.Sprint(row.writes) != fmt.Sprint(tc.wantWrites) {
				t.Fatalf("writes = %q, want %q", row.writes, tc.wantWrites)
			}
			if row.bead.Assignee != tc.wantHolder {
				t.Fatalf("holder after claim = %q, want %q", row.bead.Assignee, tc.wantHolder)
			}
		})
	}
}

func TestClaimByGuardedAssignmentLosesWhenTheSlungRetryIsOvertaken(t *testing.T) {
	// The bead is slung to worker-a; between the miss and the retry another
	// agent reassigns and claims it. The retry misses and the readback names
	// the other holder: lost, nothing more written.
	row := &guardedClaimRow{bead: Bead{ID: "gc-1", Status: "open", Assignee: "worker-a"}}
	row.beforeWrite = func(n int, b *Bead) {
		if n == 2 {
			b.Status, b.Assignee = "in_progress", "worker-b"
		}
	}
	_, won, err := claimByGuardedAssignment("gc-1", "worker-a", row.assign("worker-a"), row.get)
	if err != nil || won {
		t.Fatalf("claim = (%v, %v), want lost", won, err)
	}
	if len(row.writes) != 2 || row.bead.Assignee != "worker-b" {
		t.Fatalf("writes = %q, holder = %q; want two writes and worker-b holding", row.writes, row.bead.Assignee)
	}
}

func TestClaimByGuardedAssignmentReportsAMissingBeadAsNotFound(t *testing.T) {
	row := &guardedClaimRow{bead: Bead{ID: "gc-missing"}, missing: true}
	_, won, err := claimByGuardedAssignment("gc-missing", "worker-a", row.assign("worker-a"), row.get)
	if won || !errors.Is(err, ErrNotFound) {
		t.Fatalf("claim = (%v, %v), want ErrNotFound", won, err)
	}
}

func TestClaimByGuardedAssignmentRefusesAnEmptyAssignee(t *testing.T) {
	row := &guardedClaimRow{bead: Bead{ID: "gc-1", Status: "open"}}
	if _, _, err := claimByGuardedAssignment("gc-1", "  ", row.assign(""), row.get); err == nil {
		t.Fatal("claim with an empty assignee succeeded")
	}
	if len(row.writes) != 0 {
		t.Fatalf("writes = %q, want none", row.writes)
	}
}

func TestClaimByGuardedAssignmentSurfacesAWriteError(t *testing.T) {
	boom := errors.New("transport down")
	assign := func(string) (Bead, bool, error) { return Bead{}, false, boom }
	get := func(string) (Bead, error) { t.Fatal("read after a write error"); return Bead{}, nil }
	if _, won, err := claimByGuardedAssignment("gc-1", "worker-a", assign, get); won || !errors.Is(err, boom) {
		t.Fatalf("claim = (%v, %v), want the write error", won, err)
	}
}

package config

import (
	"strings"
	"testing"
)

// TestAssignedInProgressTierFederatesOnSplitTopology pins the tier-0 swap
// directly: on a federated topology the crash-recovery read goes through the
// city-wide reader and propagates a dead leg, so a session can see its own claim
// wherever that claim lives.
//
// The single-store control below is the other half. Together they say: the
// reader swap happens on exactly the topologies that need it and nowhere else.
//
// The federated read asks for the candidates window, not one row: the merged
// answer's first row may be gated, and the tier serves the first row of the
// window its gate passes (TestFederatedInProgressTierServesTheFirstServableRowOfTheWindow).
// The window excludes the dispatch holds and ends at its first unblocked row, so
// a row past the one the tier serves is never resolved
// (TestFederatedInProgressTierServesTheClaimAheadOfAnUnresolvableRow). It
// excludes mail too, so a claimed mail wisp cannot be that first unblocked row
// (TestFederatedInProgressTierSkipsAssignedMailWisp).
func TestAssignedInProgressTierFederatesOnSplitTopology(t *testing.T) {
	for _, shellVar := range []string{"id", "cand"} {
		got := assignedInProgressTierCommand(shellVar, QueryTopology{FederatedReady: true})
		want := `r=$(gc ready --status in_progress --assignee="$` + shellVar + `" --exclude-type=message --exclude-label "hold:mayor" --exclude-label "hold:external" --exclude-label "needs-decision" --until-unblocked --json --limit=20)` +
			workQueryReadFailure("gc ready --status in_progress") + `; ` +
			excludeClaimantsFilterScript("r") +
			servableInProgressRowsScript(1)
		if got != want {
			t.Errorf("federated tier-0 for $%s =\n  %q\nwant\n  %q", shellVar, got, want)
		}
	}

	a := &Agent{Name: "worker"}
	federated := a.EffectiveAssignedInProgressQueryFor(QueryTopology{FederatedReady: true})
	if strings.Contains(federated, bdListInProgressCommand) {
		t.Errorf("federated crash-recovery tier still shells %q, so a relocated claim stays invisible: %q", bdListInProgressCommand, federated)
	}
	if !strings.Contains(federated, `exit "$gc_rc"`) {
		t.Errorf("federated crash-recovery tier does not propagate a dead leg; an empty resume answer on a dead leg is the silent blindness this fixes: %q", federated)
	}
	// The federated reader already carries blocked_by, so the shell enrichment
	// must consult the row before falling back to a `bd show` that resolves
	// nothing for a relocated id.
	if !strings.Contains(federated, `.[0].blocked_by // empty`) {
		t.Errorf("federated crash-recovery tier does not presence-key its enrichment: %q", federated)
	}
}

// TestAssignedInProgressTierOnSingleStore is the control: a city that
// relocates nothing keeps its single-store `bd list` reader, and that read
// fails the query the same way the federated one does. It once pinned the
// pre-swap bytes, including a stderr discard and no failure clause; that
// fall-through is what let a missing `bd` read as "no work in progress".
func TestAssignedInProgressTierOnSingleStore(t *testing.T) {
	for _, shellVar := range []string{"id", "cand"} {
		got := assignedInProgressTierCommand(shellVar, QueryTopology{})
		want := `r=$(bd list --status in_progress --assignee="$` + shellVar + `" --json --limit=1)` +
			workQueryReadFailure("bd list --status in_progress") + `; ` +
			excludeClaimantsFilterScript("r")
		if got != want {
			t.Errorf("single-store tier-0 for $%s =\n  %q\nwant\n  %q", shellVar, got, want)
		}
	}
	// The single-store enrichment must not grow the presence key: its reader is
	// `bd list`, whose rows never carry blocked_by, so the branch could only ever
	// be dead shell on the path every deployment runs.
	single := inProgressBlockedByEnrichmentScript(false, true)
	if strings.Contains(single, "blocked_by // empty") {
		t.Errorf("single-store enrichment grew the federated presence key: %q", single)
	}
	if !strings.HasPrefix(single, `bid=$(printf "%s" "$r" | jq -r ".[0].id // empty" 2>/dev/null); bb="[]"; [ -n "$bid" ] && bb=$(bd show `) {
		t.Errorf("single-store enrichment diverged from its pre-swap bytes: %q", single)
	}
}

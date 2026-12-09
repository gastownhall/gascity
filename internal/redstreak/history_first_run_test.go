package redstreak

import (
	"testing"
	"time"
)

// AC4 asks the episode bead for the FIRST run of the red streak. This window
// holds five greens (101-105) then three reds (106-108): the streak's first
// run is 106, and 101 is only the oldest run the window happens to contain.
func TestEvaluateHistoryFirstRunIsTheFirstRunOfTheRedStreak(t *testing.T) {
	monitor := testRunMonitor("nightly", "Nightly summary")
	runs := make([]ObservedRun, 0, 8)
	for i := 0; i < 8; i++ {
		conclusion := "success"
		if i >= 5 {
			conclusion = "failure"
		}
		runs = append(runs, testObservedRun(
			int64(101+i),
			"schedule",
			"failure",
			conclusion,
			time.Date(2026, 7, 30, 1+i, 0, 0, 0, time.UTC).Format(time.RFC3339),
			monitor.AggregateJob,
		))
	}
	got, err := EvaluateHistory(monitor, runs)
	if err != nil {
		t.Fatalf("EvaluateHistory: %v", err)
	}
	if got.ConsecutiveFailures != 3 {
		t.Fatalf("ConsecutiveFailures = %d, want 3", got.ConsecutiveFailures)
	}
	if got.LatestRunID != 108 {
		t.Fatalf("LatestRunID = %d, want 108", got.LatestRunID)
	}
	if got.FirstRunID != 106 {
		t.Errorf("FirstRunID = %d, want 106 (first red run of the 3-run streak); 101 is the oldest run in the observed window", got.FirstRunID)
	}
	if got.FirstRunURL != runs[5].URL {
		t.Errorf("FirstRunURL = %q, want %q (run 106)", got.FirstRunURL, runs[5].URL)
	}
}

// A green latest run has no red streak, so it has no first run to report.
func TestEvaluateHistoryHasNoFirstRunWhenTheLatestRunIsGreen(t *testing.T) {
	monitor := testRunMonitor("nightly", "Nightly summary")
	runs := []ObservedRun{
		testObservedRun(203, "schedule", "success", "success", "2026-07-30T03:00:00Z", monitor.AggregateJob),
		testObservedRun(202, "schedule", "success", "success", "2026-07-30T02:00:00Z", monitor.AggregateJob),
		testObservedRun(201, "schedule", "failure", "failure", "2026-07-30T01:00:00Z", monitor.AggregateJob),
	}
	got, err := EvaluateHistory(monitor, runs)
	if err != nil {
		t.Fatalf("EvaluateHistory: %v", err)
	}
	if got.ConsecutiveFailures != 0 || got.ConsecutiveSuccesses != 2 {
		t.Fatalf("streak = failures %d successes %d, want 0/2", got.ConsecutiveFailures, got.ConsecutiveSuccesses)
	}
	if got.FirstRunID != 0 || got.FirstRunURL != "" {
		t.Errorf("first run = %d %q, want none: a green latest run has no red streak", got.FirstRunID, got.FirstRunURL)
	}
}

// The contract-broken run that EvaluateHistory counts as a failure belongs to
// the streak, so when it is the oldest run of the streak it is the first run.
func TestEvaluateHistoryFirstRunIncludesAContractBrokenStreakRun(t *testing.T) {
	monitor := testRunMonitor("nightly", "Nightly summary")
	broken := testObservedRun(302, "schedule", "failure", "failure", "2026-07-30T02:00:00Z", "some other job")
	runs := []ObservedRun{
		testObservedRun(304, "schedule", "failure", "failure", "2026-07-30T04:00:00Z", monitor.AggregateJob),
		testObservedRun(303, "schedule", "failure", "failure", "2026-07-30T03:00:00Z", monitor.AggregateJob),
		broken,
		testObservedRun(301, "schedule", "success", "success", "2026-07-30T01:00:00Z", monitor.AggregateJob),
	}
	got, err := EvaluateHistory(monitor, runs)
	if err == nil {
		t.Fatal("EvaluateHistory() error = nil, want the data-contract error for run 302")
	}
	if got.ConsecutiveFailures != 3 {
		t.Fatalf("ConsecutiveFailures = %d, want 3", got.ConsecutiveFailures)
	}
	if got.FirstRunID != 302 || got.FirstRunURL != broken.URL {
		t.Errorf("first run = %d %q, want 302 %q", got.FirstRunID, got.FirstRunURL, broken.URL)
	}
}

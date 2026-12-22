package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/redstreak"
)

// reworkRun builds a scheduled nightly run that started hour hours after the
// monitor's activation boundary, with a one-job aggregate verdict.
func reworkRun(t *testing.T, id int64, hour int, conclusion string) redstreak.ObservedRun {
	t.Helper()
	started := mustParseTestTime(t, "2026-07-30T00:00:00Z").Add(time.Duration(hour) * time.Hour)
	return redstreak.ObservedRun{
		Run: redstreak.Run{
			ID: id, Event: "schedule", Conclusion: conclusion,
			StartedAt: started,
			URL:       reworkRunURL(id),
		},
		Jobs: []redstreak.Job{{Name: "Nightly summary", Conclusion: conclusion}},
	}
}

func reworkRunURL(id int64) string { return fmt.Sprintf("https://example.test/runs/%d", id) }

func reworkRuns(t *testing.T, conclusions map[int64]string, ids ...int64) []redstreak.ObservedRun {
	t.Helper()
	runs := make([]redstreak.ObservedRun, 0, len(ids))
	for _, id := range ids {
		runs = append(runs, reworkRun(t, id, int(id-100), conclusions[id]))
	}
	return runs
}

// The episode's first run is the first red run of the incident: recorded at
// create with greens before the streak, untouched by a later update even when
// that run has slid out of the observed window, and kept by a recovery update
// together with the streak's length.
func TestGitHubRunsEvaluateEpisodeKeepsTheIncidentsFirstRun(t *testing.T) {
	h := newGitHubRunsContractHarness(t)
	history := historyGitHubRunEvaluator{runs: map[string][]redstreak.ObservedRun{}}
	newGitHubRunsEvaluateClient = func(string) githubRunEvaluator { return history }
	const monitor = "nightly-red-streak"
	conclusions := map[int64]string{
		101: "success", 102: "success", 103: "success", 104: "success", 105: "success",
		106: "failure", 107: "failure", 108: "failure", 109: "failure", 110: "failure", 111: "failure",
		112: "success", 113: "success", 114: "success",
	}

	// (i) create: five greens, then the first three reds.
	history.runs[monitor] = reworkRuns(t, conclusions, 101, 102, 103, 104, 105, 106, 107, 108)
	runGitHubRunsEvaluate(t, h, 0, "--monitor", monitor)
	created := requireSingleEpisode(t, h.store, monitor)
	assertEpisodeFirstRun(t, created, 106)

	// (ii) update: the window slid, runs 106 and 107 are gone from it.
	history.runs[monitor] = reworkRuns(t, conclusions, 108, 109, 110, 111)
	h.store.Reset()
	runGitHubRunsEvaluate(t, h, 0, "--monitor", monitor)
	if updates := h.store.CallsForOp("Update"); len(updates) != 1 {
		t.Fatalf("slid-window evaluation updates = %#v, want one", updates)
	}
	updated := requireSingleEpisode(t, h.store, monitor)
	if got := updated.Metadata["redstreak.run_id"]; got != "111" {
		t.Fatalf("redstreak.run_id = %q, want 111", got)
	}
	if got := updated.Metadata["redstreak.consecutive_count"]; got != "4" {
		t.Fatalf("redstreak.consecutive_count = %q, want 4", got)
	}
	assertEpisodeFirstRun(t, updated, 106)

	// (iii) recovery: three greens behind the streak. Recovery evidence is
	// added; the incident's facts are not rewritten.
	history.runs[monitor] = reworkRuns(t, conclusions, 108, 109, 110, 111, 112, 113, 114)
	h.store.Reset()
	runGitHubRunsEvaluate(t, h, 0, "--monitor", monitor)
	recovered := requireSingleEpisode(t, h.store, monitor)
	if got := recovered.Metadata["redstreak.run_id"]; got != "114" {
		t.Fatalf("redstreak.run_id = %q, want 114", got)
	}
	if got := recovered.Metadata["redstreak.recovery_ready"]; got != "true" {
		t.Fatalf("redstreak.recovery_ready = %q, want true", got)
	}
	if recovered.Metadata["redstreak.recovery_seen_at"] == "" {
		t.Fatal("redstreak.recovery_seen_at is empty after a recovery update")
	}
	assertEpisodeFirstRun(t, recovered, 106)
	if got := recovered.Metadata["redstreak.consecutive_count"]; got != "4" {
		t.Fatalf("redstreak.consecutive_count = %q after recovery, want the streak's peak 4, never 0", got)
	}
	if strings.Contains(recovered.Description, "observed 0 ") {
		t.Fatalf("recovery description says the episode observed no failures:\n%s", recovered.Description)
	}
	if !strings.Contains(recovered.Description, "observed 4 consecutive failing run(s)") {
		t.Fatalf("recovery description lost the streak length:\n%s", recovered.Description)
	}
}

// assertEpisodeFirstRun checks the episode records runID as the first run of
// its incident, in both metadata and the description.
func assertEpisodeFirstRun(t *testing.T, episode beads.Bead, runID int64) {
	t.Helper()
	if got, want := episode.Metadata["redstreak.first_run_id"], strconv.FormatInt(runID, 10); got != want {
		t.Errorf("redstreak.first_run_id = %q, want %q", got, want)
	}
	url := reworkRunURL(runID)
	if got := episode.Metadata["redstreak.first_run_url"]; got != url {
		t.Errorf("redstreak.first_run_url = %q, want %q", got, url)
	}
	if want := "First run: " + url; !strings.Contains(episode.Description, want) {
		t.Errorf("description lacks %q:\n%s", want, episode.Description)
	}
}

// ghRunsTransport is a fake GitHub for the production client: the newest run
// is whatever (status, conclusion) the test sets, behind two completed reds.
// It ignores the status query so the client's own filtering is what is tested.
type ghRunsTransport struct {
	mu               sync.Mutex
	newestStatus     string
	newestConclusion string
}

func (g *ghRunsTransport) set(status, conclusion string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.newestStatus, g.newestConclusion = status, conclusion
}

func (g *ghRunsTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	respond := func(body string) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	}
	nullable := func(v string) string {
		if v == "" {
			return "null"
		}
		return fmt.Sprintf("%q", v)
	}
	run := func(id int64, status, conclusion, started string) string {
		return fmt.Sprintf(`{"id":%d,"event":"schedule","status":%q,"conclusion":%s,"run_started_at":%q,"html_url":%q}`,
			id, status, nullable(conclusion), started, reworkRunURL(id))
	}
	if strings.HasSuffix(r.URL.Path, "/runs") {
		return respond(`{"workflow_runs":[` +
			run(903, g.newestStatus, g.newestConclusion, "2026-07-30T03:00:00Z") + `,` +
			run(902, "completed", "failure", "2026-07-30T02:00:00Z") + `,` +
			run(901, "completed", "failure", "2026-07-30T01:00:00Z") + `]}`)
	}
	conclusion := "failure"
	if strings.Contains(r.URL.Path, "/runs/903/") {
		conclusion = g.newestConclusion
	}
	return respond(fmt.Sprintf(`{"total_count":1,"jobs":[{"name":"Nightly summary","conclusion":%s}]}`, nullable(conclusion)))
}

// Two finished reds plus a run that is still executing are two failures, not
// three: no episode at threshold 3 until that run completes red, and then
// exactly one.
func TestGitHubRunsEvaluateDoesNotOpenAnEpisodeOnAnUnfinishedRun(t *testing.T) {
	h := newGitHubRunsContractHarness(t)
	transport := &ghRunsTransport{}
	newGitHubRunsEvaluateClient = func(token string) githubRunEvaluator {
		return redstreak.NewClient(token,
			redstreak.WithEndpoint("http://github.test"),
			redstreak.WithHTTPClient(&http.Client{Transport: transport}))
	}
	const monitor = "nightly-red-streak"

	transport.set("in_progress", "")
	runGitHubRunsEvaluate(t, h, 0, "--monitor", monitor)
	if creates := h.store.CallsForOp("Create"); len(creates) != 0 {
		t.Fatalf("an unfinished run opened an episode: %#v", creates)
	}

	transport.set("completed", "failure")
	runGitHubRunsEvaluate(t, h, 0, "--monitor", monitor)
	episode := requireSingleEpisode(t, h.store, monitor)
	if got := episode.Metadata["redstreak.run_id"]; got != "903" {
		t.Fatalf("redstreak.run_id = %q, want 903", got)
	}
	assertEpisodeFirstRun(t, episode, 901)

	h.store.Reset()
	runGitHubRunsEvaluate(t, h, 0, "--monitor", monitor)
	if calls := h.store.Calls(); len(calls) != 0 {
		t.Fatalf("re-evaluating the same completed run mutated beads: %#v", calls)
	}
}

func TestGitHubRunsEvaluateRejectsANonPositiveTimeoutUpFront(t *testing.T) {
	for _, value := range []string{"0", "0s", "-1s"} {
		t.Run(value, func(t *testing.T) {
			h := newGitHubRunsContractHarness(t)
			stderr := runGitHubRunsEvaluate(t, h, 1, "--monitor", "nightly-red-streak", "--timeout="+value)
			if !strings.Contains(stderr, "timeout") {
				t.Fatalf("stderr = %q, want an actionable --timeout message", stderr)
			}
			if len(h.client.calls) != 0 {
				t.Fatalf("non-positive --timeout still called GitHub for %v", h.client.calls)
			}
			if calls := h.store.Calls(); len(calls) != 0 {
				t.Fatalf("non-positive --timeout mutated beads: %#v", calls)
			}
		})
	}
}

// A priority typo must fail the load, not open episodes at a silently
// substituted priority.
func TestGitHubRunsEvaluateRejectsAnInvalidMonitorPriority(t *testing.T) {
	for _, priority := range []string{"high", "P9"} {
		t.Run(priority, func(t *testing.T) {
			h := newGitHubRunsContractHarness(t)
			path := filepath.Join(h.cityPath, "city.toml")
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read city.toml: %v", err)
			}
			rewritten := strings.ReplaceAll(string(body), `priority = "P1"`, fmt.Sprintf("priority = %q", priority))
			if err := os.WriteFile(path, []byte(rewritten), 0o644); err != nil {
				t.Fatalf("write city.toml: %v", err)
			}
			h.client.evaluations["nightly-red-streak"] = testRedStreakEvaluation("nightly-red-streak", 1501, "failure", 3, 0)

			stderr := runGitHubRunsEvaluate(t, h, 1, "--monitor", "nightly-red-streak")
			if !strings.Contains(stderr, "priority") {
				t.Fatalf("stderr = %q, want the invalid priority named", stderr)
			}
			if calls := h.store.Calls(); len(calls) != 0 {
				t.Fatalf("invalid priority still mutated beads: %#v", calls)
			}
		})
	}
}

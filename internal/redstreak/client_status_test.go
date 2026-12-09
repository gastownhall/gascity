package redstreak

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// fakeGitHub answers the two GitHub endpoints the Client reads, from a
// canned runs body and per-run jobs bodies, and records every request URL.
type fakeGitHub struct {
	mu       sync.Mutex
	runsBody string
	jobsBody map[int64]string
	requests []*url.URL
}

func (f *fakeGitHub) client() *Client {
	return NewClient("test-token", WithEndpoint("http://redstreak.test"), WithHTTPClient(&http.Client{
		Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.requests = append(f.requests, r.URL)
			if strings.HasSuffix(r.URL.Path, "/runs") {
				return jsonResponse(http.StatusOK, f.runsBody), nil
			}
			var runID int64
			if _, err := fmt.Sscanf(r.URL.Path, "/repos/gastownhall/gascity/actions/runs/%d/jobs", &runID); err != nil {
				return jsonResponse(http.StatusNotFound, `{"message":"unexpected path"}`), nil
			}
			body, ok := f.jobsBody[runID]
			if !ok {
				return jsonResponse(http.StatusNotFound, `{"message":"no jobs fixture"}`), nil
			}
			return jsonResponse(http.StatusOK, body), nil
		}),
	}))
}

func (f *fakeGitHub) requestsFor(suffix string) []*url.URL {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*url.URL
	for _, u := range f.requests {
		if strings.HasSuffix(u.Path, suffix) {
			out = append(out, u)
		}
	}
	return out
}

func statusTestMonitor() config.GitHubRunMonitor {
	return testRunMonitor("nightly", "Nightly summary")
}

func runJSON(id int64, status, conclusion, startedAt string) string {
	conclusionValue := "null"
	if conclusion != "" {
		conclusionValue = fmt.Sprintf("%q", conclusion)
	}
	statusField := ""
	if status != "" {
		statusField = fmt.Sprintf(`"status":%q,`, status)
	}
	return fmt.Sprintf(`{"id":%d,"event":"schedule",%s"conclusion":%s,"run_started_at":%q,"html_url":"https://example.test/runs/%d"}`,
		id, statusField, conclusionValue, startedAt, id)
}

func jobsJSON(conclusion string) string {
	conclusionValue := "null"
	if conclusion != "" {
		conclusionValue = fmt.Sprintf("%q", conclusion)
	}
	return fmt.Sprintf(`{"total_count":2,"jobs":[{"name":"Build","conclusion":"success"},{"name":"Nightly summary","conclusion":%s}]}`, conclusionValue)
}

// A run that has not finished has no aggregate verdict yet: it is neither a
// failure nor a success, and never the latest run. The newest run here is
// still executing; two finished reds sit behind it.
func TestClientEvaluateIgnoresARunThatHasNotCompleted(t *testing.T) {
	fake := &fakeGitHub{
		runsBody: `{"workflow_runs":[` +
			runJSON(403, "in_progress", "", "2026-07-30T03:00:00Z") + `,` +
			runJSON(402, "completed", "failure", "2026-07-30T02:00:00Z") + `,` +
			runJSON(401, "completed", "failure", "2026-07-30T01:00:00Z") +
			`]}`,
		jobsBody: map[int64]string{
			403: jobsJSON(""),
			402: jobsJSON("failure"),
			401: jobsJSON("failure"),
		},
	}
	got, err := fake.client().Evaluate(context.Background(), statusTestMonitor())
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if got.ConsecutiveFailures != 2 {
		t.Errorf("ConsecutiveFailures = %d, want 2; the unfinished run must not count as a failure", got.ConsecutiveFailures)
	}
	if got.LatestRunID != 402 {
		t.Errorf("LatestRunID = %d, want 402, the newest COMPLETED run", got.LatestRunID)
	}
	if got.FirstRunID != 401 {
		t.Errorf("FirstRunID = %d, want 401", got.FirstRunID)
	}
	runQueries := fake.requestsFor("/runs")
	if len(runQueries) != 1 || runQueries[0].Query().Get("status") != "completed" {
		t.Errorf("runs queries = %v, want one request with status=completed", runQueries)
	}
	for _, u := range fake.requestsFor("/jobs") {
		if strings.Contains(u.Path, "/runs/403/") {
			t.Errorf("jobs were requested for the unfinished run: %s", u)
		}
	}
}

// The unfinished run's aggregate job may not be listed yet. That must not
// surface as a data-contract error, and the older history is still read.
func TestClientEvaluateUnfinishedRunWithoutAggregateJobIsNotADataContractError(t *testing.T) {
	fake := &fakeGitHub{
		runsBody: `{"workflow_runs":[` +
			runJSON(503, "queued", "", "2026-07-30T03:00:00Z") + `,` +
			runJSON(502, "completed", "failure", "2026-07-30T02:00:00Z") + `,` +
			runJSON(501, "completed", "success", "2026-07-30T01:00:00Z") +
			`]}`,
		jobsBody: map[int64]string{
			503: `{"total_count":0,"jobs":[]}`,
			502: jobsJSON("failure"),
			501: jobsJSON("success"),
		},
	}
	got, err := fake.client().Evaluate(context.Background(), statusTestMonitor())
	if err != nil {
		var contractErr *DataContractError
		if errors.As(err, &contractErr) {
			t.Fatalf("Evaluate() = data-contract error %v, want none for an unfinished run", err)
		}
		t.Fatalf("Evaluate: %v", err)
	}
	if got.ConsecutiveFailures != 1 || got.LatestRunID != 502 {
		t.Errorf("failures %d latest %d, want 1 failure and latest run 502", got.ConsecutiveFailures, got.LatestRunID)
	}
	if len(fake.requestsFor("/jobs")) < 2 {
		t.Errorf("jobs requests = %v, want the older completed runs read", fake.requestsFor("/jobs"))
	}
}

// A run object without a status is malformed API data: fail loudly, never
// guess that it finished.
func TestClientEvaluateRejectsARunWithoutStatus(t *testing.T) {
	fake := &fakeGitHub{
		runsBody: `{"workflow_runs":[` + runJSON(601, "", "failure", "2026-07-30T01:00:00Z") + `]}`,
		jobsBody: map[int64]string{601: jobsJSON("failure")},
	}
	_, err := fake.client().Evaluate(context.Background(), statusTestMonitor())
	if err == nil {
		t.Fatal("Evaluate() error = nil, want a loud error for a run with no status")
	}
	if !strings.Contains(err.Error(), "status") {
		t.Fatalf("Evaluate() error = %v, want it to name the missing status", err)
	}
}

// Neither request sets per_page by default, so GitHub's page of 30 applies.
func TestClientRequestsAFullPageOfRunsAndJobs(t *testing.T) {
	fake := &fakeGitHub{
		runsBody: `{"workflow_runs":[` + runJSON(701, "completed", "failure", "2026-07-30T01:00:00Z") + `]}`,
		jobsBody: map[int64]string{701: jobsJSON("failure")},
	}
	if _, err := fake.client().Evaluate(context.Background(), statusTestMonitor()); err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	for _, suffix := range []string{"/runs", "/jobs"} {
		requests := fake.requestsFor(suffix)
		if len(requests) == 0 {
			t.Fatalf("no %s request was made", suffix)
		}
		for _, u := range requests {
			if got := u.Query().Get("per_page"); got != "100" {
				t.Errorf("%s per_page = %q, want 100", u.Path, got)
			}
		}
	}
}

// A jobs page that lists fewer jobs than the run has must not be read as a
// missing aggregate job: that would blame the data contract for a paging gap.
func TestClientEvaluateFailsLoudlyOnAnIncompleteJobsPage(t *testing.T) {
	fake := &fakeGitHub{
		runsBody: `{"workflow_runs":[` + runJSON(801, "completed", "failure", "2026-07-30T01:00:00Z") + `]}`,
		jobsBody: map[int64]string{801: `{"total_count":130,"jobs":[{"name":"Build","conclusion":"success"}]}`},
	}
	_, err := fake.client().Evaluate(context.Background(), statusTestMonitor())
	if err == nil {
		t.Fatal("Evaluate() error = nil, want an incomplete-jobs-page error")
	}
	var contractErr *DataContractError
	if errors.As(err, &contractErr) {
		t.Fatalf("Evaluate() = %v, want a paging error, not a data-contract error about the aggregate job", err)
	}
	if !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("Evaluate() error = %v, want it to say the jobs page is incomplete", err)
	}
}

package redstreak

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/gastownhall/gascity/internal/config"
)

const (
	defaultEndpoint = "https://api.github.com"

	// defaultHTTPTimeout bounds each GitHub request so a stalled connection
	// cannot hang the scheduled monitor. It matches internal/githubmonitor.
	defaultHTTPTimeout = 30 * time.Second

	// pageSize is the per_page the runs and jobs requests ask for, GitHub's
	// maximum, so a default page of 30 never hides part of the history.
	pageSize = "100"

	// maxResponseBytes caps a successful response body well above a full
	// page of runs or jobs.
	maxResponseBytes = 8 << 20

	// statusCompleted is the workflow run status of a finished run.
	statusCompleted = "completed"
)

// Client polls the GitHub Actions API for workflow run and job history.
type Client struct {
	token      string
	endpoint   string
	httpClient *http.Client
}

// ClientOption configures a Client constructed by NewClient.
type ClientOption func(*Client)

// WithEndpoint overrides the GitHub API base URL (used by tests).
func WithEndpoint(url string) ClientOption {
	return func(c *Client) { c.endpoint = url }
}

// WithHTTPClient overrides the HTTP client used for requests (used by tests).
func WithHTTPClient(hc *http.Client) ClientOption {
	return func(c *Client) { c.httpClient = hc }
}

// NewClient constructs a Client authenticated with the given GitHub token.
func NewClient(token string, opts ...ClientOption) *Client {
	c := &Client{
		token:      token,
		endpoint:   defaultEndpoint,
		httpClient: &http.Client{Timeout: defaultHTTPTimeout},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// ListRuns fetches the monitor's completed workflow runs matching its trigger
// event, newest page first. Each run carries the status GitHub reported.
func (c *Client) ListRuns(ctx context.Context, monitor config.GitHubRunMonitor) ([]ObservedRun, error) {
	path := fmt.Sprintf("/repos/%s/%s/actions/workflows/%s/runs",
		url.PathEscape(monitor.Owner), url.PathEscape(monitor.Repo), url.PathEscape(monitor.WorkflowFile))
	query := url.Values{
		"event":    {monitor.EventOrDefault()},
		"status":   {statusCompleted},
		"per_page": {pageSize},
	}

	var wire struct {
		WorkflowRuns []struct {
			ID           int64     `json:"id"`
			Event        string    `json:"event"`
			Status       string    `json:"status"`
			Conclusion   string    `json:"conclusion"`
			RunStartedAt time.Time `json:"run_started_at"`
			HTMLURL      string    `json:"html_url"`
		} `json:"workflow_runs"`
	}
	if err := c.get(ctx, path, query, &wire); err != nil {
		return nil, err
	}

	runs := make([]ObservedRun, 0, len(wire.WorkflowRuns))
	for _, r := range wire.WorkflowRuns {
		runs = append(runs, ObservedRun{
			Run: Run{
				ID:         r.ID,
				Event:      r.Event,
				Status:     r.Status,
				Conclusion: r.Conclusion,
				StartedAt:  r.RunStartedAt,
				URL:        r.HTMLURL,
			},
		})
	}
	return runs, nil
}

// ListJobs fetches the jobs executed within one workflow run. It fails when
// the page holds fewer jobs than the run has, so a missing aggregate job is
// never blamed on the data contract for what is a paging gap.
func (c *Client) ListJobs(ctx context.Context, monitor config.GitHubRunMonitor, runID int64) ([]Job, error) {
	path := fmt.Sprintf("/repos/%s/%s/actions/runs/%d/jobs",
		url.PathEscape(monitor.Owner), url.PathEscape(monitor.Repo), runID)

	var wire struct {
		TotalCount int   `json:"total_count"`
		Jobs       []Job `json:"jobs"`
	}
	if err := c.get(ctx, path, url.Values{"per_page": {pageSize}}, &wire); err != nil {
		return nil, err
	}
	if wire.TotalCount > len(wire.Jobs) {
		return nil, fmt.Errorf("github jobs page for run %d is incomplete: got %d of %d jobs", runID, len(wire.Jobs), wire.TotalCount)
	}
	return wire.Jobs, nil
}

// Evaluate observes a monitor's current run/job history and evaluates its
// red-streak state. It satisfies the cmd/gc githubRunEvaluator interface.
func (c *Client) Evaluate(ctx context.Context, monitor config.GitHubRunMonitor) (Evaluation, error) {
	runs, err := c.ListRuns(ctx, monitor)
	if err != nil {
		return Evaluation{}, err
	}

	observed := make([]ObservedRun, 0, len(runs))
	for _, run := range runs {
		if run.Status == "" {
			return Evaluation{}, fmt.Errorf("github run %d has no status", run.ID)
		}
		// A run that has not completed has no aggregate verdict yet: it is
		// neither a failure nor a success, so it is never evaluated.
		if run.Status != statusCompleted {
			continue
		}
		jobs, err := c.ListJobs(ctx, monitor, run.ID)
		if err != nil {
			return Evaluation{}, err
		}
		run.Jobs = jobs
		observed = append(observed, run)
	}

	eval, evalErr := EvaluateHistory(monitor, observed)
	eval.Monitor = monitor.Name
	eval.EvaluatedAt = time.Now().UTC()
	return eval, evalErr
}

// get issues an authenticated GET request against the GitHub API and decodes
// the JSON response body into out. query may be nil.
func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	requestURL := c.endpoint + path
	if len(query) > 0 {
		requestURL += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return fmt.Errorf("build github api request for %s: %w", path, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("github api request %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("github api request %s failed: status %d: %s", path, resp.StatusCode, body)
	}

	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(out); err != nil {
		return fmt.Errorf("decode github api response for %s: %w", path, err)
	}
	return nil
}

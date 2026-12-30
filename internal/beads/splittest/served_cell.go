package splittest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	beadslib "github.com/steveyegge/beads"
	bdhttp "github.com/steveyegge/beads/backend/http"
	"github.com/steveyegge/beads/issueops"

	"github.com/gastownhall/gascity/internal/beads"
)

// ServedCell is the read side of a served beads backend whose listing and
// ready rows carry no edges, for the requests gc's native store makes over the
// linked library's http client. It answers in process (RoundTrip), so a store
// opened over it needs no listener, and it records every request it is sent.
//
//   - GET /v0/beads/issues and GET /v0/beads/ready rows carry the issue, its
//     blocks-edge counts and its computed parent, and no `dependencies` member.
//   - GET /v0/beads/dependencies, the edge read, carries every stored edge.
//   - GET /v0/beads/dependencies/blocking?is_blocked=true carries is_blocked.
//   - Readiness follows such a backend's rule: a blocks or conditional-blocks
//     edge holds only while its target is held HERE and is neither closed nor
//     pinned, so a target the backend does not hold never blocks.
type ServedCell struct {
	mu     sync.Mutex
	issues map[string]*beadslib.Issue
	order  []string
	edges  []*beadslib.Dependency
	paths  []string
	// unread names the ids the edge read reports missing while every other
	// read still serves them (MissFromEdgeRead).
	unread map[string]bool
}

// NewServedCell returns an empty cell.
func NewServedCell() *ServedCell {
	return &ServedCell{issues: map[string]*beadslib.Issue{}}
}

// Add stores an issue; metadata is a JSON object or "".
func (c *ServedCell) Add(id, title string, status beadslib.Status, metadata string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at := time.Date(2026, 12, 1, 0, 0, len(c.order), 0, time.UTC)
	is := &beadslib.Issue{
		ID: id, Title: title, Status: status, Priority: 2, IssueType: beadslib.TypeTask,
		CreatedAt: at, UpdatedAt: at,
	}
	if metadata != "" {
		is.Metadata = json.RawMessage(metadata)
	}
	if status == beadslib.StatusClosed {
		closed := at
		is.ClosedAt = &closed
	}
	c.issues[id] = is
	c.order = append(c.order, id)
}

// Dep stores an edge.
func (c *ServedCell) Dep(issueID, dependsOnID string, typ beadslib.DependencyType) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.edges = append(c.edges, &beadslib.Dependency{IssueID: issueID, DependsOnID: dependsOnID, Type: typ})
}

// MissFromEdgeRead makes the edge read report id missing while the other
// reads still serve it: a bead removed between a ready read and the edge read
// that follows it.
func (c *ServedCell) MissFromEdgeRead(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.unread == nil {
		c.unread = map[string]bool{}
	}
	c.unread[id] = true
}

// SetStatus changes an issue's status and assignee, as another process's
// write does.
func (c *ServedCell) SetStatus(id string, status beadslib.Status, assignee string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	is := c.issues[id]
	is.Status, is.Assignee = status, assignee
	if status == beadslib.StatusClosed {
		closed := is.UpdatedAt
		is.ClosedAt = &closed
	}
}

// Requests returns every request sent so far, as "METHOD path?query".
func (c *ServedCell) Requests() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.paths)
}

// Count returns how many of reqs were sent to path (no query).
func Count(reqs []string, path string) int {
	n := 0
	for _, r := range reqs {
		if p, _, _ := strings.Cut(r, "?"); p == "GET "+path {
			n++
		}
	}
	return n
}

// heldLocked is the backend's rule for a target that holds a dependent: a live
// target it holds, neither closed nor pinned.
func (c *ServedCell) heldLocked(target string) bool {
	t := c.issues[target]
	return t != nil && t.Status != beadslib.StatusClosed && t.Status != beadslib.Status("pinned")
}

func (c *ServedCell) blockedLocked(id string) bool {
	for _, d := range c.edges {
		if d.IssueID != id {
			continue
		}
		switch d.Type {
		case beadslib.DepBlocks, beadslib.DependencyType("conditional-blocks"):
			if c.heldLocked(d.DependsOnID) {
				return true
			}
		}
	}
	return false
}

func (c *ServedCell) parentLocked(id string) *string {
	for _, d := range c.edges {
		if d.IssueID == id && d.Type == beadslib.DepParentChild {
			p := d.DependsOnID
			return &p
		}
	}
	return nil
}

// rowLocked is one list or ready row: counts and parent beside the issue, and
// the issue's Dependencies left nil.
func (c *ServedCell) rowLocked(id string) issueops.IssueWithCounts {
	is := *c.issues[id]
	is.Dependencies = nil
	out, in := 0, 0
	for _, d := range c.edges {
		if d.Type != beadslib.DepBlocks {
			continue
		}
		if d.IssueID == id {
			out++
		}
		if d.DependsOnID == id {
			in++
		}
	}
	return issueops.IssueWithCounts{Issue: &is, DependencyCount: out, DependentCount: in, Parent: c.parentLocked(id)}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeProblem(w http.ResponseWriter, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusNotFound)
	body, _ := json.Marshal(map[string]any{"status": 404, "title": "Not Found", "code": "not_found", "detail": detail})
	_, _ = w.Write(body)
}

// RoundTrip answers r in process.
func (c *ServedCell) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	c.serve(rec, r)
	return rec.Result(), nil
}

func (c *ServedCell) serve(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.paths = append(c.paths, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	q := r.URL.Query()
	switch {
	case r.URL.Path == "/v0/beads/context":
		writeJSON(w, map[string]any{
			"api_version": "v0", "backend": "bdp", "bd_version": "9.9.9", "database": "beads", "dolt_mode": "server",
			"project_id": "proj-1", "schema_version": 1, "wire_revision": 1, "min_client_wire_revision": 1,
			"capabilities": []string{
				"issues.get", "issues.list", "issues.list.ids", "ready.list",
				"dependencies.list", "dependencies.blocking", "dependencies.blocking.isBlocked",
			},
		})
	case r.Method == http.MethodGet && r.URL.Path == "/v0/beads/issues":
		ids := q["id"]
		statuses := q.Get("status")
		all := q.Get("all") == "true"
		items := []issueops.IssueWithCounts{}
		for _, id := range c.order {
			is := c.issues[id]
			if len(ids) > 0 && !slices.Contains(ids, id) {
				continue
			}
			if statuses != "" && !slices.Contains(strings.Split(statuses, ","), string(is.Status)) {
				continue
			}
			if statuses == "" && !all && len(ids) == 0 && is.Status == beadslib.StatusClosed {
				continue
			}
			items = append(items, c.rowLocked(id))
		}
		writeJSON(w, map[string]any{"items": items, "has_more": false})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v0/beads/issues/"):
		id, _ := url.PathUnescape(strings.TrimPrefix(r.URL.Path, "/v0/beads/issues/"))
		is, ok := c.issues[id]
		if !ok {
			writeProblem(w, "no issue "+id)
			return
		}
		cp := *is
		cp.Dependencies = nil
		writeJSON(w, issueops.IssueDetails{Issue: cp, Parent: c.parentLocked(id), Revision: "1"})
	case r.Method == http.MethodGet && r.URL.Path == "/v0/beads/dependencies":
		types := q["type"]
		items := []beadslib.Dependency{}
		missing := []string{}
		for _, id := range q["issue_id"] {
			if _, ok := c.issues[id]; !ok || c.unread[id] {
				missing = append(missing, id)
				continue
			}
			var mine []beadslib.Dependency
			for _, d := range c.edges {
				if d.IssueID == id && (len(types) == 0 || slices.Contains(types, string(d.Type))) {
					mine = append(mine, *d)
				}
			}
			sort.Slice(mine, func(i, j int) bool { return mine[i].DependsOnID < mine[j].DependsOnID })
			items = append(items, mine...)
		}
		writeJSON(w, map[string]any{"items": items, "missing": missing})
	case r.Method == http.MethodGet && r.URL.Path == "/v0/beads/dependencies/blocking":
		items := []issueops.IssueBlocking{}
		for _, id := range q["issue_id"] {
			item := issueops.IssueBlocking{ID: id, BlockedBy: []string{}, Blocks: []string{}}
			if _, ok := c.issues[id]; ok {
				for _, d := range c.edges {
					if d.Type != beadslib.DepBlocks {
						continue
					}
					if d.IssueID == id && c.heldLocked(d.DependsOnID) {
						item.BlockedBy = append(item.BlockedBy, d.DependsOnID)
					}
					if d.DependsOnID == id && c.heldLocked(id) {
						item.Blocks = append(item.Blocks, d.IssueID)
					}
				}
				if q.Get("is_blocked") == "true" {
					blocked := c.blockedLocked(id)
					item.IsBlocked = &blocked
				}
			}
			items = append(items, item)
		}
		writeJSON(w, map[string]any{"items": items})
	case r.Method == http.MethodGet && r.URL.Path == "/v0/beads/ready":
		items := []issueops.IssueWithCounts{}
		for _, id := range c.order {
			is := c.issues[id]
			if is.Status != beadslib.StatusOpen || c.blockedLocked(id) {
				continue
			}
			if q.Get("unassigned") == "true" && is.Assignee != "" {
				continue
			}
			if a := q.Get("assignee"); a != "" && is.Assignee != a {
				continue
			}
			items = append(items, c.rowLocked(id))
		}
		writeJSON(w, map[string]any{"items": items, "has_more": false})
	default:
		writeProblem(w, "unrouted "+r.URL.Path)
	}
}

// OpenServedStore opens gc's native store over the linked beads library's
// http backend against cell, marked as an open of a served scope marks it
// (beads.NewServedNativeDoltStoreOverStorageForTest). It sets the test's
// bearer environment for the cell's address.
func OpenServedStore(t *testing.T, cell *ServedCell) *beads.NativeDoltStore {
	t.Helper()
	t.Setenv(bdhttp.TokenEnv, "127.0.0.1=test-token")
	t.Setenv(bdhttp.TokenCommandEnv, "")
	base, err := url.Parse("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	storage, err := bdhttp.Open(context.Background(), bdhttp.Target{BaseURL: base, ExpectProjectID: "proj-1"}, bdhttp.Options{HTTPClient: &http.Client{Transport: cell}})
	if err != nil {
		t.Fatalf("bdhttp.Open: %v", err)
	}
	store := beads.NewServedNativeDoltStoreOverStorageForTest(storage)
	t.Cleanup(func() { _ = store.CloseStore() })
	return store
}

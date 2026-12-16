package beads_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// hostedBdRow is one bead of hostedBd.
type hostedBdRow struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Assignee string `json:"assignee,omitempty"`
}

// hostedBd stands in for the bd CLI of a workspace attached to Beads Cloud
// through the hosted gateway, which stamps every write's top-level actor with
// the developer's verified subject. `bd update --claim` therefore stores that
// subject as the holder (the D38 hazard); `bd update --status --assignee
// --if-status --if-assignee` carries the assignee in the nested patch, which
// survives, and its guards are checked with the row (exit 13 on a miss).
type hostedBd struct {
	t       *testing.T
	subject string
	// failShowAfterWrite makes every `bd show` fail once a write has landed,
	// the shape of a gateway that answered the claim and then refused (or
	// rate-limited) the next request.
	failShowAfterWrite bool
	// unknownGuardFlags answers the guard flags as bd < 1.4 would.
	unknownGuardFlags bool

	mu     sync.Mutex
	rows   map[string]*hostedBdRow
	calls  [][]string
	claims int  // `bd update --claim` invocations
	wrote  bool // a write has landed
}

func newHostedBd(t *testing.T, rows ...hostedBdRow) *hostedBd {
	h := &hostedBd{t: t, subject: "usr_d38developer", rows: map[string]*hostedBdRow{}}
	for i := range rows {
		row := rows[i]
		h.rows[row.ID] = &row
	}
	return h
}

func (h *hostedBd) row(id string) hostedBdRow {
	h.mu.Lock()
	defer h.mu.Unlock()
	return *h.rows[id]
}

func (h *hostedBd) argv() [][]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([][]string(nil), h.calls...)
}

func (h *hostedBd) run(_, name string, args ...string) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, append([]string(nil), args...))
	if name != "bd" || len(args) == 0 {
		return nil, fmt.Errorf("unexpected command %s %v", name, args)
	}
	notFound := func(id string) error {
		return exitErrorWithDetail(h.t, 1, fmt.Sprintf("Error resolving %s: no issue found matching %q", id, id))
	}
	switch args[0] {
	case "query":
		// Get's wisp-tier probe after a show miss: the fake holds no wisps.
		return []byte("[]"), nil
	case "show":
		if h.failShowAfterWrite && h.wrote {
			return nil, exitErrorWithDetail(h.t, 1, "Error: 503 Service Unavailable")
		}
		id := args[len(args)-1]
		row, ok := h.rows[id]
		if !ok {
			return nil, notFound(id)
		}
		return json.Marshal([]hostedBdRow{*row})
	case "update":
		flags := map[string]string{}
		var id string
		claim := false
		for i := 1; i < len(args); i++ {
			switch a := args[i]; a {
			case "--json":
			case "--claim":
				claim = true
			case "--status", "--assignee", "--if-status", "--if-assignee":
				if h.unknownGuardFlags && strings.HasPrefix(a, "--if-") {
					return []byte("Error: unknown flag: " + a), exitErrorWithDetail(h.t, 1, "unknown flag: "+a)
				}
				flags[a] = args[i+1]
				i++
			default:
				if strings.HasPrefix(a, "-") {
					return nil, fmt.Errorf("hostedBd: unmodeled flag %s in %v", a, args)
				}
				id = a
			}
		}
		row, ok := h.rows[id]
		if !ok {
			return nil, notFound(id)
		}
		if claim {
			h.claims++
			h.wrote = true
			row.Status, row.Assignee = "in_progress", h.subject
			return json.Marshal([]hostedBdRow{*row})
		}
		if want, ok := flags["--if-status"]; ok && want != row.Status {
			return []byte("Error: precondition failed"), exitErrorWithCode(h.t, 13)
		}
		if want, ok := flags["--if-assignee"]; ok && want != row.Assignee {
			return []byte("Error: precondition failed"), exitErrorWithCode(h.t, 13)
		}
		if v, ok := flags["--status"]; ok {
			row.Status = v
		}
		if v, ok := flags["--assignee"]; ok {
			row.Assignee = v
		}
		h.wrote = true
		return json.Marshal([]hostedBdRow{*row})
	}
	return nil, fmt.Errorf("unexpected bd %v", args)
}

// writeBeadsMetadata writes <root>/.beads/metadata.json and returns root.
func writeBeadsMetadata(t *testing.T, root, metadata string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".beads", "metadata.json"), []byte(metadata), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// httpScope is a scope whose metadata selects the http backend (`bd connect`).
func httpScope(t *testing.T) string {
	t.Helper()
	return writeBeadsMetadata(t, t.TempDir(), `{"database": "beads.db", "backend": "http"}`)
}

// localDoltScope is a scope on a local Dolt workspace, the 1.5.2 shape.
func localDoltScope(t *testing.T) string {
	t.Helper()
	return writeBeadsMetadata(t, t.TempDir(), `{"database": "dolt", "backend": "dolt", "dolt_mode": "server", "dolt_database": "gc"}`)
}

// TestBdStoreClaimForOnAnHTTPScopeIsAGuardedAssignment drives two agents of
// one city through the bd CLI lane of an http workspace: one write each, a
// lost race, an idempotent re-claim by the holder, and a slung bead.
func TestBdStoreClaimForOnAnHTTPScopeIsAGuardedAssignment(t *testing.T) {
	const agentA, agentB = "city/worker-1", "city/worker-2"
	bd := newHostedBd(t,
		hostedBdRow{ID: "gc-1", Status: "open"},
		hostedBdRow{ID: "gc-2", Status: "open", Assignee: agentA},
	)
	store := beads.NewBdStore(httpScope(t), bd.run)

	claimed, won, err := store.ClaimFor("gc-1", agentA)
	if err != nil || !won || claimed.Assignee != agentA {
		t.Fatalf("A ClaimFor(gc-1) = (%+v, %v, %v), want won by %s", claimed, won, err, agentA)
	}
	if _, won, err := store.ClaimFor("gc-1", agentB); err != nil || won {
		t.Fatalf("B ClaimFor(gc-1) = (%v, %v), want lost", won, err)
	}
	if _, won, err := store.ClaimFor("gc-1", agentA); err != nil || !won {
		t.Fatalf("A re-claim of gc-1 = (%v, %v), want the idempotent win", won, err)
	}
	if row := bd.row("gc-1"); row.Assignee != agentA || row.Status != "in_progress" {
		t.Fatalf("gc-1 = %+v, want in_progress for %s", row, agentA)
	}

	// The bead slung to A: B cannot take it, A's claim lands.
	if _, won, err := store.ClaimFor("gc-2", agentB); err != nil || won {
		t.Fatalf("B ClaimFor(gc-2 slung to A) = (%v, %v), want lost", won, err)
	}
	if _, won, err := store.ClaimFor("gc-2", agentA); err != nil || !won {
		t.Fatalf("A ClaimFor(gc-2 slung to A) = (%v, %v), want won", won, err)
	}
	if row := bd.row("gc-2"); row.Assignee != agentA || row.Status != "in_progress" {
		t.Fatalf("gc-2 = %+v, want in_progress for %s", row, agentA)
	}

	if _, _, err := store.ClaimFor("gc-missing", agentA); !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("ClaimFor of a missing bead err = %v, want ErrNotFound", err)
	}
	if bd.claims != 0 {
		t.Fatalf("bd update --claim ran %d times on an http scope, want none", bd.claims)
	}
}

// TestBdStoreClaimForOnAnHTTPScopeSendsTheGuardedArgv pins the exact write: the
// assignee in the patch, both guards, and --json so the written row comes back.
func TestBdStoreClaimForOnAnHTTPScopeSendsTheGuardedArgv(t *testing.T) {
	bd := newHostedBd(t, hostedBdRow{ID: "gc-1", Status: "open"})
	store := beads.NewBdStore(httpScope(t), bd.run)
	if _, won, err := store.ClaimFor("gc-1", "city/worker-1"); err != nil || !won {
		t.Fatalf("ClaimFor = (%v, %v), want won", won, err)
	}
	var writes [][]string
	for _, call := range bd.argv() {
		if call[0] == "update" {
			writes = append(writes, call)
		}
	}
	want := [][]string{{"update", "--json", "gc-1", "--status", "in_progress", "--assignee", "city/worker-1", "--if-status", "open", "--if-assignee", ""}}
	if !reflect.DeepEqual(writes, want) {
		t.Fatalf("writes = %q, want %q", writes, want)
	}
}

// TestBdStoreClaimForOnALocalScopeIsTheClaimVerb pins that a local Dolt scope
// keeps 1.5.2's claim byte for byte: one `bd update <id> --claim --json`, as
// the store's BEADS_ACTOR, and nothing else.
func TestBdStoreClaimForOnALocalScopeIsTheClaimVerb(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scope func(*testing.T) string
	}{
		{"local Dolt metadata", localDoltScope},
		{"no metadata", func(t *testing.T) string { return t.TempDir() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bd := newHostedBd(t, hostedBdRow{ID: "gc-1", Status: "open"})
			store := beads.NewBdStore(tc.scope(t), bd.run)
			viaClaimFor, won, err := store.ClaimFor("gc-1", "city/worker-1")
			if err != nil || !won {
				t.Fatalf("ClaimFor = (%v, %v), want won", won, err)
			}
			want := [][]string{{"update", "gc-1", "--claim", "--json"}}
			if got := bd.argv(); !reflect.DeepEqual(got, want) {
				t.Fatalf("bd calls = %q, want exactly 1.5.2's claim %q", got, want)
			}

			// And the result is the one Claim returns for the same row.
			twin := newHostedBd(t, hostedBdRow{ID: "gc-1", Status: "open"})
			viaClaim, _, err := beads.NewBdStore(tc.scope(t), twin.run).Claim("gc-1")
			if err != nil {
				t.Fatalf("Claim: %v", err)
			}
			if !reflect.DeepEqual(viaClaimFor, viaClaim) {
				t.Fatalf("ClaimFor = %+v, Claim = %+v; want identical", viaClaimFor, viaClaim)
			}
		})
	}
}

// TestBdStoreClaimForReturnsTheRowTheLandedWritePrinted pins that a won claim
// on an http scope is the row the guarded `bd update --json` printed, with no
// bd read after the write: a read that failed there would report a claim that
// committed as an error, and gc hook --claim would skip a bead this session now
// holds and go on to claim another.
func TestBdStoreClaimForReturnsTheRowTheLandedWritePrinted(t *testing.T) {
	const agent = "city/worker-1"
	for _, tc := range []struct {
		name string
		row  hostedBdRow
	}{
		{"unassigned", hostedBdRow{ID: "gc-1", Status: "open"}},
		{"slung to the claimant", hostedBdRow{ID: "gc-1", Status: "open", Assignee: agent}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bd := newHostedBd(t, tc.row)
			bd.failShowAfterWrite = true
			store := beads.NewBdStore(httpScope(t), bd.run)

			claimed, won, err := store.ClaimFor("gc-1", agent)
			if err != nil || !won {
				t.Fatalf("ClaimFor = (%+v, %v, %v), want won without a read after the write", claimed, won, err)
			}
			if claimed.ID != "gc-1" || claimed.Status != "in_progress" || claimed.Assignee != agent {
				t.Fatalf("claimed = %+v, want the written row (gc-1, in_progress, %s)", claimed, agent)
			}
			if row := bd.row("gc-1"); row.Status != "in_progress" || row.Assignee != agent || bd.claims != 0 {
				t.Fatalf("gc-1 = %+v, claims = %d; want in_progress for %s and no --claim", row, bd.claims, agent)
			}
		})
	}
}

// TestBdStoreClaimForRefusesABdWithoutGuardFlags pins that an http scope never
// falls back to the stamped `--claim` when bd lacks --if-status/--if-assignee.
func TestBdStoreClaimForRefusesABdWithoutGuardFlags(t *testing.T) {
	bd := newHostedBd(t, hostedBdRow{ID: "gc-1", Status: "open"})
	bd.unknownGuardFlags = true
	store := beads.NewBdStore(httpScope(t), bd.run)
	if _, won, err := store.ClaimFor("gc-1", "city/worker-1"); won || !errors.Is(err, beads.ErrConditionalWriteUnsupported) {
		t.Fatalf("ClaimFor = (%v, %v), want ErrConditionalWriteUnsupported", won, err)
	}
	if bd.claims != 0 || bd.row("gc-1").Status != "open" {
		t.Fatalf("claims = %d, row = %+v; want nothing written", bd.claims, bd.row("gc-1"))
	}
}

// TestBdStoreClaimForResolvesTheWorkspaceBdOpens pins the http gate against
// the workspace bd would open, not the directory the claim runs in: an
// explicit BEADS_DIR, the nearest .beads above a work directory, and a
// worktree's .beads/redirect.
func TestBdStoreClaimForResolvesTheWorkspaceBdOpens(t *testing.T) {
	for _, tc := range []struct {
		name     string
		store    func(t *testing.T, run beads.CommandRunner) *beads.BdStore
		wantHTTP bool
	}{
		{
			name: "BEADS_DIR names an http workspace; the work dir has none",
			store: func(t *testing.T, run beads.CommandRunner) *beads.BdStore {
				return beads.NewBdStore(t.TempDir(), run, beads.WithBdStoreBeadsDir(filepath.Join(httpScope(t), ".beads")))
			},
			wantHTTP: true,
		},
		{
			name: "BEADS_DIR names a local workspace under an http directory",
			store: func(t *testing.T, run beads.CommandRunner) *beads.BdStore {
				return beads.NewBdStore(httpScope(t), run, beads.WithBdStoreBeadsDir(filepath.Join(localDoltScope(t), ".beads")))
			},
			wantHTTP: false,
		},
		{
			name: "work dir below an http workspace",
			store: func(t *testing.T, run beads.CommandRunner) *beads.BdStore {
				sub := filepath.Join(httpScope(t), "agents", "worker-1")
				if err := os.MkdirAll(sub, 0o755); err != nil {
					t.Fatal(err)
				}
				return beads.NewBdStore(sub, run)
			},
			wantHTTP: true,
		},
		{
			name: "worktree whose .beads redirects to an http workspace",
			store: func(t *testing.T, run beads.CommandRunner) *beads.BdStore {
				target := filepath.Join(httpScope(t), ".beads")
				worktree := t.TempDir()
				if err := os.MkdirAll(filepath.Join(worktree, ".beads"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(worktree, ".beads", "redirect"), []byte("# shared workspace\n"+target+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				return beads.NewBdStore(worktree, run)
			},
			wantHTTP: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bd := newHostedBd(t, hostedBdRow{ID: "gc-1", Status: "open"})
			if _, won, err := tc.store(t, bd.run).ClaimFor("gc-1", "city/worker-1"); err != nil || !won {
				t.Fatalf("ClaimFor = (%v, %v), want won", won, err)
			}
			if gotHTTP := bd.claims == 0; gotHTTP != tc.wantHTTP {
				t.Fatalf("guarded assignment = %v (bd --claim ran %d times), want %v", gotHTTP, bd.claims, tc.wantHTTP)
			}
		})
	}
}

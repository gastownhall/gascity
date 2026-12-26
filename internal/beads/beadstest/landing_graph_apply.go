package beadstest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// GraphApplyOutcome scripts one ApplyGraphPlan call of a
// LandingGraphApplyStore.
type GraphApplyOutcome int

const (
	// GraphApplySucceed applies the plan and returns its result.
	GraphApplySucceed GraphApplyOutcome = iota
	// GraphApplyLand applies the plan and then returns GraphApplyTimeoutText:
	// the batch committed, but the caller never saw the result, as when the
	// runner kills a bd create --graph whose transaction already committed.
	GraphApplyLand
	// GraphApplyLandTwice applies the plan twice and then returns
	// GraphApplyTimeoutText, leaving two committed batches for one call.
	GraphApplyLandTwice
	// GraphApplyFail returns GraphApplyTimeoutText without applying anything.
	GraphApplyFail
)

// GraphApplyTimeoutText is the error text a scripted timeout returns: the
// text BdStore wraps a runner-deadline kill of bd create --graph in.
const GraphApplyTimeoutText = "bd create --graph: timed out after 45s"

// LandingGraphApplyStore is a graph-apply store over a real SQLite store whose
// ApplyGraphPlan calls follow a script of GraphApplyOutcome values, so a test
// can model a graph apply that commits server-side and still reports a
// timeout. Once the script is exhausted, every further call repeats its last
// outcome; an empty script always succeeds. It records each plan and each
// List query, and can fail Live List queries that filter on a metadata key.
type LandingGraphApplyStore struct {
	beads.Store
	applier beads.GraphApplyStore

	mu          sync.Mutex
	script      []GraphApplyOutcome
	plans       []*beads.GraphApplyPlan
	listQueries []beads.ListQuery
	failKey     string
	failErr     error
}

// NewLandingGraphApplyStore opens a SQLite store in a test temp directory,
// closes it when the test ends, and wraps it in a LandingGraphApplyStore
// that follows script.
func NewLandingGraphApplyStore(t testing.TB, script ...GraphApplyOutcome) *LandingGraphApplyStore {
	t.Helper()
	opened, err := beads.OpenSQLiteStore(t.TempDir())
	if err != nil {
		t.Fatalf("opening sqlite store: %v", err)
	}
	sqlite, ok := opened.(*beads.SQLiteStore)
	if !ok {
		t.Fatalf("OpenSQLiteStore returned %T, want *beads.SQLiteStore", opened)
	}
	t.Cleanup(func() { _ = sqlite.CloseStore() })
	return &LandingGraphApplyStore{
		Store:   sqlite,
		applier: sqlite,
		script:  append([]GraphApplyOutcome(nil), script...),
	}
}

// ApplyGraphPlan applies or refuses plan according to the next scripted
// outcome.
func (s *LandingGraphApplyStore) ApplyGraphPlan(ctx context.Context, plan *beads.GraphApplyPlan) (*beads.GraphApplyResult, error) {
	s.mu.Lock()
	outcome := GraphApplySucceed
	if len(s.script) > 0 {
		outcome = s.script[0]
		if len(s.script) > 1 {
			s.script = s.script[1:]
		}
	}
	s.plans = append(s.plans, plan)
	s.mu.Unlock()

	switch outcome {
	case GraphApplySucceed:
		return s.applier.ApplyGraphPlan(ctx, plan)
	case GraphApplyLand:
		if _, err := s.applier.ApplyGraphPlan(ctx, plan); err != nil {
			return nil, fmt.Errorf("landing scripted graph apply: %w", err)
		}
	case GraphApplyLandTwice:
		for range 2 {
			if _, err := s.applier.ApplyGraphPlan(ctx, plan); err != nil {
				return nil, fmt.Errorf("landing scripted graph apply: %w", err)
			}
		}
	case GraphApplyFail:
	default:
		return nil, fmt.Errorf("unknown scripted graph apply outcome %d", outcome)
	}
	return nil, errors.New(GraphApplyTimeoutText)
}

// List records query and serves it from the SQLite store, unless query is
// Live and filters on the metadata key FailLiveListsOnMetadataKey named.
func (s *LandingGraphApplyStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	s.mu.Lock()
	s.listQueries = append(s.listQueries, query)
	failKey, failErr := s.failKey, s.failErr
	s.mu.Unlock()
	if failKey != "" && query.Live {
		if _, filtered := query.Metadata[failKey]; filtered {
			return nil, failErr
		}
	}
	return s.Store.List(query)
}

// FailLiveListsOnMetadataKey makes every later Live List query whose metadata
// filter names key return err.
func (s *LandingGraphApplyStore) FailLiveListsOnMetadataKey(key string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failKey, s.failErr = key, err
}

// Calls reports how many times ApplyGraphPlan ran.
func (s *LandingGraphApplyStore) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.plans)
}

// Plans returns every plan passed to ApplyGraphPlan, in call order.
func (s *LandingGraphApplyStore) Plans() []*beads.GraphApplyPlan {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*beads.GraphApplyPlan(nil), s.plans...)
}

// ListQueries returns every List query the store served, in call order.
func (s *LandingGraphApplyStore) ListQueries() []beads.ListQuery {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]beads.ListQuery(nil), s.listQueries...)
}

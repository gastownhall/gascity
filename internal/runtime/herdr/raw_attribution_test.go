package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/herdr/herdrtest"
)

const (
	rawTestName  = "Raw Session"
	rawTestPane  = "%5"
	rawTestTab   = "t1"
	rawNamedName = "named-control"
	rawNamedPane = "named-pane"
	rawTestWait  = 5 * time.Second
)

// rawAttributionFixture composes the existing CLI and socket fakes. The wire
// spy and CLI append to one log, making proof/subscription order observable.
type rawAttributionFixture struct {
	t       *testing.T
	p       *Provider
	server  *fakeHerdrServer
	state   string
	now     time.Time
	mu      sync.RWMutex
	start   string
	readErr error
	read    func(int) (string, error)
	fault   bool
	ch      <-chan runtime.SessionEvent
	stream  *fakeStream
	subs    []subscribeSub
}

func newRawAttributionFixture(t *testing.T) *rawAttributionFixture {
	t.Helper()
	r := &rawAttributionFixture{t: t, start: "start-A", now: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)}
	stubProcessIdentity(t, func(pid int) (string, error) {
		r.mu.RLock()
		read, start, err := r.read, r.start, r.readErr
		r.mu.RUnlock()
		if read != nil {
			return read(pid)
		}
		return start, err
	})
	oldPoll, oldDebounce, oldSeed := activityPollInterval, activityEventDebounce, activitySeedRetryBudget
	activityPollInterval, activityEventDebounce, activitySeedRetryBudget = time.Hour, time.Hour, 0
	t.Cleanup(func() {
		activityPollInterval, activityEventDebounce, activitySeedRetryBudget = oldPoll, oldDebounce, oldSeed
	})
	r.p, r.state = newFakeHerdrProvider(t)
	r.server, r.p.c.sockPath = newFakeHerdrServer(t)
	r.p.act.now = func() time.Time { return r.now }
	t.Cleanup(r.p.act.stop)
	dial := r.p.c.dialUnix
	log := filepath.Join(r.state, "calls.log")
	r.p.c.dialUnix = func(ctx context.Context, path string) (net.Conn, error) {
		if err := rawAppendTrace(log, "socket dial"); err != nil {
			return nil, err
		}
		conn, err := dial(ctx, path)
		if err != nil {
			return nil, err
		}
		return &rawRecordingConn{Conn: conn, log: log}, nil
	}
	r.bind(rawTestName, rawTestPane, rawTestTab, bindModeShell, "4242", "start-A")
	r.listRaw("working")
	return r
}

type rawRecordingConn struct {
	net.Conn
	log string
}

// Write records socket requests beside the CLI's already-recorded verbs.
func (c *rawRecordingConn) Write(data []byte) (int, error) {
	var req struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal(data, &req); err != nil {
		return 0, err
	}
	if err := rawAppendTrace(c.log, req.Method); err != nil {
		return 0, err
	}
	return c.Conn.Write(data)
}

func rawAppendTrace(path, line string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, line)
	closeErr := f.Close()
	return errors.Join(err, closeErr)
}

func rawAgent(pane, tab, status string, revision int) string {
	return fmt.Sprintf(`{"agent":"claude","pane_id":%q,"tab_id":%q,"agent_status":%q,"revision":%d}`, pane, tab, status, revision)
}

func rawNamedAgent(name, pane, status string) string {
	return fmt.Sprintf(`{"agent":"claude","name":%q,"pane_id":%q,"agent_status":%q}`, name, pane, status)
}

func (r *rawAttributionFixture) list(entries ...string) {
	r.t.Helper()
	entries = append(slices.Clone(entries), rawNamedAgent(rawNamedName, rawNamedPane, "working"))
	r.server.setRawAgents(entries...)
}

func (r *rawAttributionFixture) listRaw(status string) {
	r.list(rawAgent(rawTestPane, rawTestTab, status, 1))
}

func (r *rawAttributionFixture) bind(name, pane, tab, mode, pid, start string) {
	r.t.Helper()
	for key, value := range map[string]string{
		metaBoundName: name, metaBoundPane: pane, metaBoundTab: tab,
		metaBoundMode: mode, metaBoundAt: "1", metaBoundShellPID: pid, metaBoundShellID: start,
	} {
		if err := r.p.SetMeta(name, key, value); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *rawAttributionFixture) identity(start string, err error) {
	r.mu.Lock()
	r.start, r.readErr = start, err
	r.mu.Unlock()
}

func (r *rawAttributionFixture) seed() time.Time {
	r.t.Helper()
	got := lastActivity(r.t, r.p, rawTestName)
	// The activity sensor starts its own event stream. Wait until its initial
	// proof is complete, then stop it before deterministic subsequent polls.
	recvSubscribe(r.t, r.server, rawTestWait)
	recvStream(r.t, r.server)
	r.p.act.stop()
	return got
}

func (r *rawAttributionFixture) poll() {
	r.t.Helper()
	if r.fault {
		setState(r.t, r.state, "processinfo_flaky")
	}
	r.p.act.poll(r.t.Context(), r.p.c)
}

func (r *rawAttributionFixture) failProbes() {
	r.t.Helper()
	// Windows' existing Go fake has this read-error mode. Unix's shell fake
	// gets the equivalent transport failure without changing a platform file.
	if goruntime.GOOS != "windows" && !r.fault {
		rewriteFake(r.t, r.p, "pane_process-info)\n", "pane_process-info)\n"+
			"  if [ -e \"$STATE/processinfo_flaky\" ]; then echo 'fixture probe unavailable' >&2; exit 1; fi\n")
	}
	r.fault = true
	setState(r.t, r.state, "processinfo_flaky")
}

func (r *rawAttributionFixture) removeFlag(flag string) {
	r.t.Helper()
	if err := os.Remove(filepath.Join(r.state, flag)); err != nil && !errors.Is(err, os.ErrNotExist) {
		r.t.Fatal(err)
	}
}

func (r *rawAttributionFixture) subscribe() {
	r.t.Helper()
	ctx, cancel := context.WithCancel(r.t.Context())
	ch, err := r.p.SubscribeSessionEvents(ctx)
	if err != nil {
		r.t.Fatal(err)
	}
	r.ch = ch
	r.t.Cleanup(func() {
		cancel()
		deadline := time.After(rawTestWait)
		for {
			select {
			case _, ok := <-ch:
				if !ok {
					return
				}
			case <-deadline:
				r.t.Error("event stream did not stop after cancellation")
				return
			}
		}
	})
	r.subs = recvSubscribe(r.t, r.server, rawTestWait)
	r.stream = recvStream(r.t, r.server)
	if ev := recvEvent(r.t, ch, rawTestWait); ev.Kind != runtime.SessionEventResync {
		r.t.Fatalf("initial event = %+v, want resync", ev)
	}
}

func (r *rawAttributionFixture) frame(kind, pane, status string) runtime.SessionEvent {
	r.t.Helper()
	r.stream.push(r.t, fmt.Sprintf(`{"event":%q,"data":{"pane_id":%q,"agent_status":%q}}`, kind, pane, status))
	return recvEvent(r.t, r.ch, rawTestWait)
}

func (r *rawAttributionFixture) status(pane string) runtime.SessionEvent {
	return r.frame("pane.agent_status_changed", pane, "idle")
}

func (r *rawAttributionFixture) hasStatusFilter() bool {
	for _, sub := range r.subs {
		if sub.Type == "pane.agent_status_changed" && sub.PaneID == rawTestPane {
			return true
		}
	}
	return false
}

func (r *rawAttributionFixture) proofCount() int {
	return strings.Count(fakeCalls(r.t, r.state), "pane process-info ")
}

func (r *rawAttributionFixture) subscribeCount() int {
	return strings.Count(fakeCalls(r.t, r.state), "events.subscribe\n")
}

// nextList exposes the existing server callback as a completion barrier. A
// named frame round trip after it waits for the response and proof phase too.
func (r *rawAttributionFixture) nextList() <-chan struct{} {
	return r.nextListWith(nil)
}

func (r *rawAttributionFixture) nextListWith(change func()) <-chan struct{} {
	r.t.Helper()
	seen := make(chan struct{})
	r.server.mu.Lock()
	next := r.server.listCalls + 1
	r.server.onList = func(call int) {
		if call == next {
			if change != nil {
				change()
			}
			close(seen)
		}
	}
	r.server.mu.Unlock()
	return seen
}

func rawAwait(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(rawTestWait):
		t.Fatalf("timed out awaiting %s", what)
	}
}

func (r *rawAttributionFixture) relist(seen <-chan struct{}, hint bool) bool {
	r.t.Helper()
	if hint {
		r.stream.push(r.t, `{"event":"pane_created","data":{}}`)
	}
	rawAwait(r.t, seen, "agent.list")
	ev := r.status(rawNamedPane)
	reconnected := ev.Kind == runtime.SessionEventResync
	if reconnected {
		r.subs = recvSubscribe(r.t, r.server, rawTestWait)
		r.stream = recvStream(r.t, r.server)
		ev = r.status(rawNamedPane)
	}
	if ev.Session != rawNamedName {
		r.t.Fatalf("relist completion marker = %+v, want named control", ev)
	}
	return reconnected
}

func (r *rawAttributionFixture) snapshot() map[string]string {
	r.t.Helper()
	result := make(map[string]string)
	dirs, err := os.ReadDir(r.p.metaDir)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		files, err := os.ReadDir(filepath.Join(r.p.metaDir, dir.Name()))
		if err != nil {
			r.t.Fatal(err)
		}
		for _, file := range files {
			path := filepath.Join(dir.Name(), file.Name())
			body, err := os.ReadFile(filepath.Join(r.p.metaDir, path))
			if err != nil {
				r.t.Fatal(err)
			}
			result[path] = string(body)
		}
	}
	return result
}

func (r *rawAttributionFixture) readOnly(before map[string]string) {
	r.t.Helper()
	if !maps.Equal(before, r.snapshot()) {
		r.t.Error("attribution changed persisted sidecar bytes")
	}
	for _, verb := range []string{"pane close", "tab close", "tab create", "workspace create", "agent kill", "pane run", "send-keys", "session stop"} {
		if calls := fakeCalls(r.t, r.state); strings.Contains(calls, verb) {
			r.t.Errorf("attribution issued %q:\n%s", verb, calls)
		}
	}
}

func TestRawBoundSessionReportsPaneActivity(t *testing.T) {
	r := newRawAttributionFixture(t)
	first := r.seed()
	if first.IsZero() {
		t.Fatal("detected owned Raw session has zero activity on its synchronous seed")
	}
	if !first.Equal(r.now) {
		t.Errorf("working seed = %v, want current clock %v", first, r.now)
	}
	r.now = r.now.Add(time.Minute)
	if got := lastActivity(t, r.p, rawTestName); !got.Equal(r.now) {
		t.Errorf("working activity = %v, want continuously active %v", got, r.now)
	}
	r.poll()
	if got := lastActivity(t, r.p, rawTestName); !got.Equal(r.now) {
		t.Errorf("later poll activity = %v, want %v", got, r.now)
	}
}

func TestRawBoundIdleSessionReadsFrozenStamp(t *testing.T) {
	r := newRawAttributionFixture(t)
	r.listRaw("idle")
	first := r.seed()
	if first.IsZero() {
		t.Fatal("detected owned idle Raw session has zero activity")
	}
	for range 3 {
		r.now = r.now.Add(time.Minute)
		r.poll()
		if got := lastActivity(t, r.p, rawTestName); !got.Equal(first) {
			t.Errorf("idle stamp = %v, want frozen %v", got, first)
		}
	}
}

func TestRawActivityPreservesStatusAndRevisionRules(t *testing.T) {
	r := newRawAttributionFixture(t)
	r.listRaw("idle")
	stamp := r.seed()
	if stamp.IsZero() {
		t.Fatal("owned Raw control must have a stamp before checking transitions")
	}
	for _, tc := range []struct {
		status   string
		revision int
		changed  bool
	}{
		{"idle", 2, false},
		{"unknown", 2, true},
		{"unknown", 2, false},
		{"unknown", 3, true},
		{"blocked", 3, true},
		{"done", 3, true},
	} {
		r.now = r.now.Add(time.Minute)
		r.list(rawAgent(rawTestPane, rawTestTab, tc.status, tc.revision))
		r.poll()
		got := lastActivity(t, r.p, rawTestName)
		want := stamp
		if tc.changed {
			want = r.now
		}
		if !got.Equal(want) {
			t.Errorf("status %s revision %d: stamp %v, want %v", tc.status, tc.revision, got, want)
		}
		stamp = got
	}
}

func rawOwnedControl(t *testing.T, r *rawAttributionFixture) {
	t.Helper()
	if r.seed().IsZero() {
		t.Fatal("owned Raw positive control has no activity")
	}
	r.subscribe()
	if ev := r.status(rawTestPane); ev.Session != rawTestName {
		t.Fatalf("owned Raw positive frame = %+v, want exact gc session %q", ev, rawTestName)
	}
}

func rawCheckChangedBinding(t *testing.T, r *rawAttributionFixture, valid bool) {
	t.Helper()
	before := r.snapshot()
	r.now = r.now.Add(time.Minute)
	r.poll()
	got := lastActivity(t, r.p, rawTestName)
	if got.IsZero() == valid {
		t.Errorf("changed binding activity = %v, want attributable=%t", got, valid)
	}
	r.relist(r.nextList(), true)
	want := ""
	if valid {
		want = rawTestName
	}
	if ev := r.status(rawTestPane); ev.Session != want {
		t.Errorf("changed binding frame = %+v, want session %q", ev, want)
	}
	r.readOnly(before)
}

func TestRawBindingRequiresShellMode(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		valid bool
	}{{" shell \t", true}, {bindModeAgent, false}, {"", false}, {"unknown", false}} {
		t.Run(fmt.Sprintf("mode_%q", tc.mode), func(t *testing.T) {
			r := newRawAttributionFixture(t)
			rawOwnedControl(t, r)
			r.bind(rawTestName, rawTestPane, rawTestTab, tc.mode, "4242", "start-A")
			rawCheckChangedBinding(t, r, tc.valid)
		})
	}
}

func TestRawBindingTabMustNotConflict(t *testing.T) {
	for _, tc := range []struct {
		name, bound, listed string
		valid               bool
	}{
		{"equal", "t1", "t1", true},
		{"different", "t1", "t2", false},
		{"missing_sidecar_tab", "", "t1", true},
		{"missing_listing_tab", "t1", "", true},
		{"both_missing", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRawAttributionFixture(t)
			rawOwnedControl(t, r)
			r.bind(rawTestName, rawTestPane, tc.bound, bindModeShell, "4242", "start-A")
			r.list(rawAgent(rawTestPane, tc.listed, "working", 1))
			rawCheckChangedBinding(t, r, tc.valid)
		})
	}
}

func TestRawBindingNeedsOneClaimant(t *testing.T) {
	for _, mode := range []string{bindModeShell, bindModeAgent, "", "unknown"} {
		t.Run(fmt.Sprintf("other_mode_%q", mode), func(t *testing.T) {
			r := newRawAttributionFixture(t)
			rawOwnedControl(t, r)
			r.bind("other-session", rawTestPane, rawTestTab, mode, "4242", "start-A")
			rawCheckChangedBinding(t, r, false)
			r.p.clearPaneBinding("other-session")
			r.poll()
			if lastActivity(t, r.p, rawTestName).IsZero() {
				t.Error("clearing the competing claimant did not restore activity")
			}
			if !r.relist(r.nextList(), true) {
				t.Error("recovered claimant must open its fill through a fresh cycle")
			}
			if ev := r.status(rawTestPane); ev.Session != rawTestName {
				t.Errorf("recovered claimant frame = %+v", ev)
			}
		})
	}
}

func TestRawDuplicateOrEmptyPaneCannotAttribute(t *testing.T) {
	for _, shape := range []string{"duplicate_listing", "empty_listing_pane", "empty_bound_pane"} {
		t.Run(shape, func(t *testing.T) {
			r := newRawAttributionFixture(t)
			rawOwnedControl(t, r)
			switch shape {
			case "duplicate_listing":
				entry := rawAgent(rawTestPane, rawTestTab, "working", 1)
				r.list(entry, entry)
			case "empty_listing_pane":
				r.list(rawAgent("", rawTestTab, "working", 1))
			case "empty_bound_pane":
				r.bind(rawTestName, "", rawTestTab, bindModeShell, "4242", "start-A")
			}
			rawCheckChangedBinding(t, r, false)
		})
	}
}

func TestRawClearedOrReboundBindingStopsAttributing(t *testing.T) {
	for _, change := range []string{"clear", "rebind"} {
		t.Run(change, func(t *testing.T) {
			r := newRawAttributionFixture(t)
			rawOwnedControl(t, r)
			if change == "clear" {
				r.p.clearPaneBinding(rawTestName)
			} else {
				r.bind(rawTestName, "%6", "t2", bindModeShell, "4242", "start-A")
			}
			rawCheckChangedBinding(t, r, false)
		})
	}
}

func TestRawNamedEntriesTakePrecedence(t *testing.T) {
	for _, order := range []string{"named_first", "raw_first"} {
		t.Run(order, func(t *testing.T) {
			r := newRawAttributionFixture(t)
			rawOwnedControl(t, r)
			entries := []string{
				rawNamedAgent("raw-session", "%8", "idle"),
				rawAgent(rawTestPane, rawTestTab, "working", 1),
			}
			if order == "raw_first" {
				slices.Reverse(entries)
			}
			r.list(entries...)
			r.poll()
			frozen := lastActivity(t, r.p, rawTestName)
			r.now = r.now.Add(time.Minute)
			if got := lastActivity(t, r.p, rawTestName); frozen.IsZero() || !got.Equal(frozen) {
				t.Errorf("named idle entry lost to Raw working entry: before=%v after=%v", frozen, got)
			}
			r.relist(r.nextList(), true)
			if ev := r.status("%8"); ev.Session != rawTestName {
				t.Errorf("named registry owner frame = %+v", ev)
			}
			if ev := r.status(rawTestPane); ev.Session != "" {
				t.Errorf("superseded Raw fill frame = %+v, want unattributed", ev)
			}
		})
	}
	t.Run("another_named_owner", func(t *testing.T) {
		r := newRawAttributionFixture(t)
		rawOwnedControl(t, r)
		r.list(rawNamedAgent("named-owner", rawTestPane, "working"))
		r.poll()
		if !lastActivity(t, r.p, rawTestName).IsZero() || lastActivity(t, r.p, "named-owner").IsZero() {
			t.Error("named owner did not replace the Raw session's attribution")
		}
		r.relist(r.nextList(), true)
		if ev := r.status(rawTestPane); ev.Session != "named-owner" {
			t.Errorf("named pane frame = %+v, want named-owner", ev)
		}
	})
}

func TestRawCollidingRegistryKeysStayUnattributed(t *testing.T) {
	r := newRawAttributionFixture(t)
	rawOwnedControl(t, r)
	// These names have distinct sidecar paths even on Windows, but both fold
	// to the literal registry key raw-session.
	r.bind("raw-session", "%6", rawTestTab, bindModeShell, "4242", "start-A")
	r.list(rawAgent(rawTestPane, rawTestTab, "working", 1), rawAgent("%6", rawTestTab, "working", 1))
	before := r.snapshot()
	r.poll()
	for _, name := range []string{rawTestName, "raw-session"} {
		if got := lastActivity(t, r.p, name); !got.IsZero() {
			t.Errorf("colliding fill %q got activity %v", name, got)
		}
	}
	r.relist(r.nextList(), true)
	for _, pane := range []string{rawTestPane, "%6"} {
		if ev := r.status(pane); ev.Session != "" {
			t.Errorf("colliding fill frame = %+v", ev)
		}
	}
	r.readOnly(before)
}

func TestRawUnboundUnnamedPaneStaysZero(t *testing.T) {
	r := newRawAttributionFixture(t)
	r.p.clearPaneBinding(rawTestName)
	if got := r.seed(); !got.IsZero() {
		t.Errorf("unbound pane got activity %v", got)
	}
	r.subscribe()
	if r.hasStatusFilter() {
		t.Error("unbound unnamed pane got a status subscription")
	}
	if ev := r.status(rawTestPane); ev.Session != "" {
		t.Errorf("unbound pane frame = %+v", ev)
	}
	if r.proofCount() != 0 {
		t.Error("unbound unnamed pane incurred an ownership probe")
	}
}

func TestRawBoundOwnershipGuard(t *testing.T) {
	for _, fault := range []string{
		"owned", "pid_mismatch", "start_mismatch", "legacy", "pid_only", "start_only",
		"unreadable", "probe_failure", "gone",
	} {
		t.Run(fault, func(t *testing.T) {
			r := newRawAttributionFixture(t)
			if r.seed().IsZero() {
				t.Fatal("owned activity twin has no stamp")
			}
			switch fault {
			case "pid_mismatch":
				r.bind(rawTestName, rawTestPane, rawTestTab, bindModeShell, "4141", "start-A")
			case "start_mismatch":
				r.bind(rawTestName, rawTestPane, rawTestTab, bindModeShell, "4242", "start-OLD")
			case "legacy":
				r.bind(rawTestName, rawTestPane, rawTestTab, bindModeShell, "", "")
			case "pid_only":
				r.bind(rawTestName, rawTestPane, rawTestTab, bindModeShell, "4242", "")
			case "start_only":
				r.bind(rawTestName, rawTestPane, rawTestTab, bindModeShell, "", "start-A")
			case "unreadable":
				r.identity("", errors.New("fixture identity denied"))
			case "probe_failure":
				r.failProbes()
			case "gone":
				setState(t, r.state, "pane_gone")
			}
			before := r.snapshot()
			for range 2 {
				r.now = r.now.Add(time.Minute)
				r.poll()
				got := lastActivity(t, r.p, rawTestName)
				if got.IsZero() == (fault == "owned") {
					t.Errorf("ownership %s activity = %v", fault, got)
				}
			}
			r.readOnly(before)
			if fault == "probe_failure" {
				r.fault = false
				r.removeFlag("processinfo_flaky")
				r.now = r.now.Add(time.Minute)
				r.listRaw("idle")
				r.poll()
				recovered := lastActivity(t, r.p, rawTestName)
				if !recovered.Equal(r.now) {
					t.Errorf("recovered idle stamp=%v, want fresh observation %v", recovered, r.now)
				}
				r.now = r.now.Add(time.Minute)
				r.poll()
				if got := lastActivity(t, r.p, rawTestName); !got.Equal(recovered) {
					t.Errorf("recovered idle stamp moved: %v -> %v", recovered, got)
				}
			}
		})
	}
}

func TestRawStaleSoleClaimantOnReusedPaneActivity(t *testing.T) {
	for _, tabs := range []struct{ name, bound, listed string }{
		{"same_tab", "t1", "t1"}, {"no_listing_tab", "t1", ""}, {"no_bound_tab", "", "t1"},
	} {
		for _, stale := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stale_%t", tabs.name, stale), func(t *testing.T) {
				r := newRawAttributionFixture(t)
				pid := "4242"
				if stale {
					pid = "4141"
				}
				r.bind(rawTestName, rawTestPane, tabs.bound, bindModeShell, pid, "start-A")
				r.list(rawAgent(rawTestPane, tabs.listed, "working", 1))
				before := r.snapshot()
				got := r.seed()
				if got.IsZero() != stale {
					t.Errorf("stale=%t activity = %v", stale, got)
				}
				r.poll()
				if got := lastActivity(t, r.p, rawTestName); got.IsZero() != stale {
					t.Errorf("later stale=%t activity = %v", stale, got)
				}
				r.readOnly(before)
			})
		}
	}
}

func TestRawProofFollowsListing(t *testing.T) {
	for _, site := range []string{"activity", "initial", "relist"} {
		for _, changed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/changed_%t", site, changed), func(t *testing.T) {
				r := newRawAttributionFixture(t)
				if site == "relist" {
					r.list()
					r.subscribe()
					r.listRaw("working")
				}
				seen := r.nextListWith(func() {
					if changed {
						r.identity("successor-root", nil)
					}
				})
				before := r.snapshot()
				switch site {
				case "activity":
					if got := r.seed(); got.IsZero() != changed {
						t.Errorf("listing changed=%t: activity = %v", changed, got)
					}
				case "initial":
					r.subscribe()
					if r.hasStatusFilter() == changed {
						t.Errorf("listing changed=%t: status filter = %t", changed, r.hasStatusFilter())
					}
				case "relist":
					if reconnected := r.relist(seen, true); reconnected == changed {
						t.Errorf("listing changed=%t: fresh cycle = %t", changed, reconnected)
					}
				}
				r.readOnly(before)
			})
		}
	}
}

func TestRawBoundNoProbeForRejectedCandidates(t *testing.T) {
	for _, shape := range []string{
		"owned", "two_claimants", "agent_mode", "tab_veto", "named", "unbound", "empty_pane", "duplicate_listing",
	} {
		t.Run(shape, func(t *testing.T) {
			r := newRawAttributionFixture(t)
			switch shape {
			case "two_claimants":
				r.bind("other-session", rawTestPane, rawTestTab, bindModeAgent, "4242", "start-A")
			case "agent_mode":
				r.bind(rawTestName, rawTestPane, rawTestTab, bindModeAgent, "4242", "start-A")
			case "tab_veto":
				r.list(rawAgent(rawTestPane, "other-tab", "working", 1))
			case "named":
				r.list(rawNamedAgent("named-owner", rawTestPane, "working"))
			case "unbound":
				r.p.clearPaneBinding(rawTestName)
			case "empty_pane":
				r.list(rawAgent("", rawTestTab, "working", 1))
			case "duplicate_listing":
				entry := rawAgent(rawTestPane, rawTestTab, "working", 1)
				r.list(entry, entry)
			}
			before := r.snapshot()
			r.seed()
			for range 3 {
				r.poll()
			}
			if probes := r.proofCount(); (probes != 0) != (shape == "owned") {
				t.Errorf("%s process-info calls = %d; only an owned candidate should probe", shape, probes)
			}
			if shape == "owned" && !t.Failed() {
				r.subscribe()
				rawRequireOwnedFrame(t, r)
				for _, kind := range []string{"pane_exited", "pane_closed", "pane_agent_detected"} {
					rawCheckTerminalNoProof(t, r, kind)
				}
			}
			r.readOnly(before)
		})
	}
}

func TestRawProofHangIsBounded(t *testing.T) {
	r := newRawAttributionFixture(t)
	if r.seed().IsZero() {
		t.Fatal("owned activity control has no stamp")
	}
	before := r.snapshot()
	// Hold the existing identity seam at a known point inside a proof. This
	// makes the mutex assertion independent of subprocess scheduling.
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	r.mu.Lock()
	r.read = func(int) (string, error) {
		close(entered)
		<-release
		return "start-A", nil
	}
	r.mu.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() { unblock(); cancel(); rawAwait(t, done, "blocked proof teardown") })
	go func() { r.p.act.poll(ctx, r.p.c); close(done) }()
	rawAwait(t, entered, "ownership proof")
	type observation struct {
		stamp time.Time
		err   error
	}
	answer := make(chan observation, 1)
	go func() {
		stamp, err := r.p.GetLastActivity(rawTestName)
		answer <- observation{stamp, err}
	}()
	select {
	case got := <-answer:
		if got.err != nil || got.stamp.IsZero() {
			t.Errorf("activity while proof held = %v, %v", got.stamp, got.err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Error("an ownership proof held the activity-reader mutex")
	}
	unblock()
	rawAwait(t, done, "released ownership proof")
	r.mu.Lock()
	r.read = nil
	r.mu.Unlock()
	if t.Failed() {
		return
	}
	// The independent transport leg must end at the proof phase deadline,
	// commit named entries, and drop the unproven Raw entry.
	old := activityPollTimeout
	activityPollTimeout = 500 * time.Millisecond
	t.Cleanup(func() { activityPollTimeout = old })
	setState(t, r.state, "hang")
	hung := make(chan struct{})
	hangCtx, stop := context.WithCancel(t.Context())
	t.Cleanup(func() { stop(); rawAwait(t, hung, "hanging CLI teardown") })
	go func() { r.p.act.poll(hangCtx, r.p.c); close(hung) }()
	rawAwait(t, hung, "bounded CLI ownership proof")
	if got := lastActivity(t, r.p, rawTestName); !got.IsZero() {
		t.Errorf("failed ownership proof retained Raw activity %v", got)
	}
	if got := lastActivity(t, r.p, rawNamedName); got.IsZero() {
		t.Error("a hanging Raw proof prevented named activity from committing")
	}
	r.readOnly(before)
}

func (r *rawAttributionFixture) gateNextList() (served, entered <-chan struct{}, release func()) {
	r.t.Helper()
	gate, reached := make(chan struct{}), make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	r.t.Cleanup(release)
	served = r.nextListWith(func() {
		close(reached)
		select {
		case <-gate:
		case <-r.t.Context().Done():
		}
	})
	return served, reached, release
}

func (r *rawAttributionFixture) nextCycle() {
	r.t.Helper()
	r.subs = recvSubscribe(r.t, r.server, rawTestWait)
	r.stream = recvStream(r.t, r.server)
	if ev := recvEvent(r.t, r.ch, rawTestWait); ev.Kind != runtime.SessionEventResync {
		r.t.Fatalf("new cycle event = %+v, want resync", ev)
	}
}

func rawCheckStatusAndExit(t *testing.T, r *rawAttributionFixture) {
	t.Helper()
	if !r.hasStatusFilter() {
		t.Error("owned Raw pane is absent from the per-pane status subscriptions")
	}
	count := r.proofCount()
	if ev := r.status(rawTestPane); ev.Session != rawTestName || ev.Kind != runtime.SessionEventAgentIdle {
		t.Errorf("owned Raw status = %+v, want idle for exact session %q", ev, rawTestName)
	}
	if got := r.proofCount(); got != count+1 {
		t.Errorf("status proof calls = %d, want %d", got, count+1)
	}
	count = r.proofCount()
	if ev := r.frame("pane_exited", rawTestPane, ""); ev.Session != "" {
		t.Errorf("Raw exit = %+v, want unattributed", ev)
	}
	if got := r.proofCount(); got != count {
		t.Errorf("Raw exit added a proof: %d -> %d", count, got)
	}
}

func TestRawBoundSessionGetsStatusEvents(t *testing.T) {
	r := newRawAttributionFixture(t)
	before := r.snapshot()
	r.subscribe()
	rawCheckStatusAndExit(t, r)
	r.readOnly(before)
}

func TestRawBoundSessionRelistSubscribesAndAttributes(t *testing.T) {
	r := newRawAttributionFixture(t)
	r.list()
	r.subscribe()
	before := r.snapshot()
	r.listRaw("working")
	if !r.relist(r.nextList(), true) {
		t.Error("new owned Raw pane did not force a fresh subscription cycle")
	}
	rawCheckStatusAndExit(t, r)
	r.readOnly(before)
}

func rawStaleSoleClaimantEvents(t *testing.T, relist bool) {
	t.Helper()
	for _, tabs := range []struct{ name, bound, listed string }{
		{"same_tab", "t1", "t1"}, {"no_listing_tab", "t1", ""}, {"no_bound_tab", "", "t1"},
	} {
		for _, stale := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stale_%t", tabs.name, stale), func(t *testing.T) {
				r := newRawAttributionFixture(t)
				pid := "4242"
				if stale {
					pid = "4141"
				}
				r.bind(rawTestName, rawTestPane, tabs.bound, bindModeShell, pid, "start-A")
				if relist {
					r.list()
				} else {
					r.list(rawAgent(rawTestPane, tabs.listed, "working", 1))
				}
				before := r.snapshot()
				r.subscribe()
				if relist {
					r.list(rawAgent(rawTestPane, tabs.listed, "working", 1))
					if reconnected := r.relist(r.nextList(), true); reconnected == stale {
						t.Errorf("stale=%t: new subscription cycle=%t", stale, reconnected)
					}
				}
				if r.hasStatusFilter() == stale {
					t.Errorf("stale=%t: Raw status subscription=%t", stale, r.hasStatusFilter())
				}
				want := rawTestName
				if stale {
					want = ""
				}
				if ev := r.status(rawTestPane); ev.Session != want {
					t.Errorf("stale=%t frame=%+v, want session %q", stale, ev, want)
				}
				r.readOnly(before)
			})
		}
	}
}

func TestRawStaleSoleClaimantOnReusedPaneInitialListing(t *testing.T) {
	rawStaleSoleClaimantEvents(t, false)
}

func TestRawStaleSoleClaimantOnReusedPaneRelist(t *testing.T) {
	rawStaleSoleClaimantEvents(t, true)
}

func rawRequireOwnedFrame(t *testing.T, r *rawAttributionFixture) {
	t.Helper()
	if ev := r.status(rawTestPane); ev.Session != rawTestName {
		t.Fatalf("owned status control = %+v, want session %q", ev, rawTestName)
	}
}

func TestRawFrameProofFollowsFrame(t *testing.T) {
	r := newRawAttributionFixture(t)
	r.subscribe()
	before := r.snapshot()
	for _, status := range []string{"idle", "working", "blocked"} {
		count := r.proofCount()
		ev := r.frame("pane.agent_status_changed", rawTestPane, status)
		if ev.Session != rawTestName {
			t.Errorf("status %s attributed to %q, want %q", status, ev.Session, rawTestName)
		}
		if got := r.proofCount(); got != count+1 {
			t.Errorf("status %s proof calls = %d, want %d", status, got, count+1)
		}
		wantKind := runtime.SessionEventAgentStateChanged
		if status == "idle" {
			wantKind = runtime.SessionEventAgentIdle
		}
		if ev.Kind != wantKind {
			t.Errorf("status %s kind = %v, want %v", status, ev.Kind, wantKind)
		}
	}
	count := r.proofCount()
	if ev := r.status(rawNamedPane); ev.Session != rawNamedName {
		t.Errorf("named control frame = %+v", ev)
	}
	if got := r.proofCount(); got != count {
		t.Errorf("named frame incurred a Raw proof: %d -> %d", count, got)
	}
	r.readOnly(before)
}

func TestRawTerminalFramesStayUnattributed(t *testing.T) {
	for _, kind := range []string{"pane_exited", "pane_closed", "pane_agent_detected"} {
		t.Run(kind, func(t *testing.T) {
			r := newRawAttributionFixture(t)
			r.subscribe()
			rawRequireOwnedFrame(t, r)
			rawCheckTerminalNoProof(t, r, kind)
		})
	}
	t.Run("closed_replay_after_reconnect", func(t *testing.T) {
		r := newRawAttributionFixture(t)
		r.subscribe()
		rawRequireOwnedFrame(t, r)
		before := r.snapshot()
		if ev := r.frame("pane_closed", rawTestPane, ""); ev.Session != "" {
			t.Errorf("first close frame = %+v", ev)
		}
		r.stream.close()
		r.nextCycle()
		count := r.proofCount()
		if ev := r.frame("pane_closed", rawTestPane, ""); ev.Session != "" {
			t.Errorf("replayed close frame = %+v", ev)
		}
		if got := r.proofCount(); got != count {
			t.Errorf("replayed terminal frame incurred a proof: %d -> %d", count, got)
		}
		rawRequireOwnedFrame(t, r)
		r.readOnly(before)
	})
}

func rawCheckTerminalNoProof(t *testing.T, r *rawAttributionFixture, kind string) {
	t.Helper()
	before := r.snapshot()
	served, _, release := r.gateNextList()
	count := r.proofCount()
	if ev := r.frame(kind, rawTestPane, ""); ev.Session != "" {
		t.Errorf("%s frame = %+v, want unattributed", kind, ev)
	}
	if got := r.proofCount(); got != count {
		t.Errorf("%s incurred a proof: %d -> %d", kind, count, got)
	}
	if kind == "pane_agent_detected" {
		release()
		if r.relist(served, false) {
			t.Error("a detected hint retired an already-owned fill")
		}
	}
	if ev := r.status(rawTestPane); ev.Session != rawTestName {
		t.Errorf("%s retired a valid fill: later status=%+v", kind, ev)
	}
	release()
	r.readOnly(before)
}

func TestRawFrameProofStallRetiresFill(t *testing.T) {
	// NOTE8: this is the only reference to the PM-approved inert production
	// declaration before GREEN. It earns no behavioral evidence by existing.
	original := sessionEventProofTimeout
	sessionEventProofTimeout = 500 * time.Millisecond
	t.Cleanup(func() { sessionEventProofTimeout = original })
	r := newRawAttributionFixture(t)
	r.subscribe()
	before := r.snapshot()

	// L1 deliberately uses non-fatal assertions: the unchanged implementation
	// must also reach L2's attempted-proof and elapsed-bound assertions.
	count := r.proofCount()
	if ev := r.status(rawTestPane); ev.Session != rawTestName {
		t.Errorf("L1 healthy Raw frame session=%q, want %q", ev.Session, rawTestName)
	}
	if got := r.proofCount(); got != count+1 {
		t.Errorf("L1 healthy frame proof count=%d, want %d", got, count+1)
	}

	served, entered, release := r.gateNextList()
	setState(t, r.state, "hang")
	count = r.proofCount()
	started := time.Now()
	ev := r.status(rawTestPane)
	elapsed := time.Since(started)
	if ev.Session != "" || ev.Kind != runtime.SessionEventAgentIdle {
		t.Errorf("L2 stalled status=%+v, want emitted unattributed idle", ev)
	}
	if elapsed < sessionEventProofTimeout {
		t.Errorf("L2 returned after %v without waiting for the %v proof deadline", elapsed, sessionEventProofTimeout)
	}
	if got := r.proofCount(); got != count+1 {
		t.Errorf("L2 stalled proof count=%d, want attempted proof %d", got, count+1)
	}
	if t.Failed() {
		// Negative absence checks would be vacuous on a base without fills.
		// NOTE8 requires L3/L4 only after L1 and L2 genuinely pass.
		return
	}

	rawAwait(t, entered, "retirement-triggered relist")
	release()
	if r.relist(served, false) {
		t.Error("a still-hanging candidate must not reopen a subscription cycle")
	}
	if got := r.proofCount(); got != count+2 {
		t.Errorf("L3 proof count=%d, want stalled frame plus one relist (%d)", got, count+2)
	}
	count = r.proofCount()
	for range 2 {
		if ev := r.status(rawTestPane); ev.Session != "" {
			t.Errorf("L3 retired-fill frame=%+v", ev)
		}
	}
	if got := r.proofCount(); got != count {
		t.Errorf("L3 retired frames incurred more execs: %d -> %d", count, got)
	}
	if ev := r.status(rawNamedPane); ev.Session != rawNamedName {
		t.Errorf("L4 named frame=%+v while Raw proof hangs", ev)
	}
	if got := r.proofCount(); got != count {
		t.Errorf("L4 named frame incurred a proof: %d -> %d", count, got)
	}
	r.readOnly(before)
}

func TestRawStaleSoleClaimantOnReusedPaneFrame(t *testing.T) {
	for _, change := range []string{"owned", "changed_root", "late_delivery", "gone", "rebound", "cleared", "unreadable", "probe_error"} {
		t.Run(change, func(t *testing.T) {
			r := newRawAttributionFixture(t)
			r.subscribe()
			rawRequireOwnedFrame(t, r)
			if change == "owned" {
				count := r.proofCount()
				rawRequireOwnedFrame(t, r)
				if got := r.proofCount(); got != count+1 {
					t.Errorf("owned frame proof count=%d, want %d", got, count+1)
				}
				return
			}
			served, entered, release := r.gateNextList()
			// This frame is prepared while S owns the pane, then delivered
			// after the root changes in the late-delivery leg.
			frame := fmt.Sprintf(`{"event":"pane.agent_status_changed","data":{"pane_id":%q,"agent_status":"idle"}}`, rawTestPane)
			switch change {
			case "changed_root", "late_delivery":
				r.identity("successor-root", nil)
			case "gone":
				setState(t, r.state, "pane_gone")
			case "rebound":
				r.bind(rawTestName, "%6", "t2", bindModeShell, "4242", "start-A")
			case "cleared":
				r.p.clearPaneBinding(rawTestName)
			case "unreadable":
				r.identity("", errors.New("fixture identity denied"))
			case "probe_error":
				r.failProbes()
			}
			before := r.snapshot()
			count := r.proofCount()
			r.stream.push(t, frame)
			if ev := recvEvent(t, r.ch, rawTestWait); ev.Session != "" {
				t.Errorf("changed owner status=%+v, want unattributed", ev)
			}
			wantProofs := count + 1
			if change == "rebound" || change == "cleared" {
				wantProofs = count
			}
			if got := r.proofCount(); got != wantProofs {
				t.Errorf("post-frame proof count=%d, want %d", got, wantProofs)
			}
			r.readOnly(before)
			rawAwait(t, entered, "retirement relist without a lifecycle hint")
			release()
			if r.relist(served, false) {
				t.Error("unproven replacement forced another cycle")
			}
			count = r.proofCount()
			if ev := r.status(rawTestPane); ev.Session != "" {
				t.Errorf("retired-fill frame=%+v", ev)
			}
			if got := r.proofCount(); got != count {
				t.Errorf("retired fill was proved again on a later frame: %d -> %d", count, got)
			}
			r.server.mu.Lock()
			lists := r.server.listCalls
			r.server.mu.Unlock()
			if lists != 2 {
				t.Errorf("retirement listings=%d, want initial plus one relist", lists)
			}
			r.readOnly(before)
		})
	}
	t.Run("new_owned_claimant_recovers", func(t *testing.T) {
		r := newRawAttributionFixture(t)
		rawRecoverAfterRetirement(t, r)
	})
}

func rawRecoverAfterRetirement(t *testing.T, r *rawAttributionFixture) {
	t.Helper()
	r.subscribe()
	rawRequireOwnedFrame(t, r)
	served, entered, release := r.gateNextList()
	r.identity("successor-root", nil)
	before := r.snapshot()
	count := r.proofCount()
	if ev := r.status(rawTestPane); ev.Session != "" {
		t.Errorf("stale owner status=%+v", ev)
	}
	r.readOnly(before)
	rawAwait(t, entered, "retirement relist")
	// Change the durable owner while the list response is held. Its proof
	// must follow that response and use this fresh sidecar snapshot.
	r.p.clearPaneBinding(rawTestName)
	r.bind("next-session", rawTestPane, rawTestTab, bindModeShell, "4242", "successor-root")
	before = r.snapshot()
	release()
	if !r.relist(served, false) {
		t.Error("retirement left subscribed set, preventing a fresh owner cycle")
	}
	if got := r.subscribeCount(); got != 2 {
		t.Errorf("subscription cycles=%d, want exactly two", got)
	}
	if got := r.proofCount(); got != count+3 {
		t.Errorf("proofs=%d, want stale frame, relist re-proof and fresh-cycle proof (%d)", got, count+3)
	}
	rawAssertFence(t, r, 2)
	count = r.proofCount()
	if ev := r.status(rawTestPane); ev.Session != "next-session" {
		t.Errorf("recovered frame=%+v, want next-session", ev)
	}
	if got := r.proofCount(); got != count+1 {
		t.Errorf("recovered status proofs=%d, want %d", got, count+1)
	}
	r.readOnly(before)
}

func rawAssertFence(t *testing.T, r *rawAttributionFixture, cycle int) {
	t.Helper()
	lines := strings.Split(fakeCalls(t, r.state), "\n")
	ordinal, subscribed := 0, -1
	for i, line := range lines {
		if line == "events.subscribe" {
			ordinal++
			if ordinal == cycle {
				subscribed = i
				break
			}
		}
	}
	if subscribed < 0 {
		t.Errorf("no subscription cycle %d in ordered trace:\n%s", cycle, strings.Join(lines, "\n"))
		return
	}
	listed, dialed, proved := -1, -1, -1
	for i := 0; i < subscribed; i++ {
		switch {
		case lines[i] == "agent.list":
			listed, proved = i, -1
		case lines[i] == "socket dial":
			dialed = i
		case strings.HasPrefix(lines[i], "pane process-info "):
			proved = i
		}
	}
	if listed < 0 || proved <= listed || proved >= dialed || dialed >= subscribed {
		t.Errorf("cycle %d order list/proof/dial/subscribe=%d/%d/%d/%d, want strict order:\n%s",
			cycle, listed, proved, dialed, subscribed, strings.Join(lines, "\n"))
	}
}

func TestRawFillFenceProofPrecedesSubscribe(t *testing.T) {
	t.Run("initial", func(t *testing.T) {
		r := newRawAttributionFixture(t)
		r.subscribe()
		rawAssertFence(t, r, 1)
	})
	t.Run("candidate_appears_at_relist", func(t *testing.T) {
		r := newRawAttributionFixture(t)
		r.list()
		r.subscribe()
		r.listRaw("working")
		if !r.relist(r.nextList(), true) {
			t.Error("new candidate did not reopen under a fresh subscription fence")
		}
		rawAssertFence(t, r, 2)
	})
}

func TestRawRelistFailedProofForcesNoResubscribe(t *testing.T) {
	for _, state := range []string{"owned", "mismatch", "gone", "error"} {
		t.Run(state, func(t *testing.T) {
			r := newRawAttributionFixture(t)
			r.list()
			r.subscribe()
			switch state {
			case "mismatch":
				r.identity("successor-root", nil)
			case "gone":
				setState(t, r.state, "pane_gone")
			case "error":
				r.failProbes()
			}
			r.listRaw("working")
			before := r.snapshot()
			reconnected := r.relist(r.nextList(), true)
			if reconnected != (state == "owned") {
				t.Errorf("candidate %s: reconnected=%t", state, reconnected)
			}
			wantCycles := 1
			if state == "owned" {
				wantCycles = 2
			}
			if got := r.subscribeCount(); got != wantCycles {
				t.Errorf("candidate %s: subscription count=%d, want %d", state, got, wantCycles)
			}
			want := ""
			if state == "owned" {
				want = rawTestName
			}
			if ev := r.status(rawTestPane); ev.Session != want {
				t.Errorf("candidate %s: frame=%+v, want session %q", state, ev, want)
			}
			r.readOnly(before)
		})
	}
}

func TestRawRetireClearsSubscribedSoRelistReproves(t *testing.T) {
	r := newRawAttributionFixture(t)
	rawRecoverAfterRetirement(t, r)
}

// TestRawStatusLifetimeCanary characterizes the vetted transport's no-backlog
// subscription fence and non-reissued pane IDs. Its skip is never live evidence.
func TestRawStatusLifetimeCanary(t *testing.T) {
	if os.Getenv("TEST_SRCDIR") != "" {
		t.Skip("live version canary requires its separately authorized live runner")
	}
	requireLiveHerdr(t)
	short, err := os.MkdirTemp("", "hrcan")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(short); err != nil {
			t.Error(err)
		}
	})
	t.Setenv("XDG_CONFIG_HOME", short)
	const session = "gctest-raw-lifetime"
	p := New(session, t.TempDir(), t.TempDir(), 0, 0)
	if err := p.ConfigureServer(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.TeardownServer(); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	work := t.TempDir()
	_, pane, err := p.c.ensurePlacement(ctx, "canary", "first", work, nil)
	if err != nil || pane == "" {
		t.Fatalf("first pane=%q err=%v", pane, err)
	}
	herdrtest.ReportAgent(t, session, "canary-agent", "working", func() string { return pane })
	conn, err := p.c.dialSocket(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := conn.SetDeadline(time.Now().Add(rawTestWait)); err != nil {
		t.Fatal(err)
	}
	if err := sockSend(conn, "events.subscribe", subscribeParams{Subscriptions: []subscribeSub{
		{Type: "pane.agent_status_changed", PaneID: pane},
	}}); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	if _, err := readSockResponse(reader); err != nil {
		t.Fatal(err)
	}
	herdrtest.ReportAgent(t, session, "canary-agent", "idle", func() string { return pane })
	line, err := reader.ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Event string `json:"event"`
		Data  struct {
			PaneID string `json:"pane_id"`
			State  string `json:"agent_status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(line, &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Event != "pane.agent_status_changed" || frame.Data.PaneID != pane || frame.Data.State != "idle" {
		t.Errorf("C-a first frame=%s; want later idle, never pre-subscription working", line)
	}

	_, highest, err := p.c.ensurePlacement(ctx, "canary", "highest", work, nil)
	if err != nil || highest == "" {
		t.Fatalf("highest pane=%q err=%v", highest, err)
	}
	if err := p.c.closePane(ctx, highest); err != nil {
		t.Fatal(err)
	}
	_, next, err := p.c.ensurePlacement(ctx, "canary", "next", work, nil)
	if err != nil || next == "" {
		t.Fatalf("next pane=%q err=%v", next, err)
	}
	if next == pane || next == highest {
		t.Errorf("C-b public pane ID reissued: first=%q highest=%q next=%q", pane, highest, next)
	}
}

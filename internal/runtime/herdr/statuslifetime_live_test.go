package herdr

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime/herdr/herdrtest"
)

const statusFrameWait = 10 * time.Second

// TestRawStatusLifetimeLiveHerdr observes one status sequence, connection pair
// and server lifetime. A spontaneous idle can be indistinguishable from the
// requested idle; finite observed IDs do not prove arbitrary future uniqueness.
// Independent herdr 0.9.5 source proof at upstream commit
// 2ecf19a92fc3a7fff75b6ce3655ef04f4625ec01 remains required: no pre-acceptance
// replay, no same-lifetime public-ID reissue, and the first-root caveat.
// Reread the new tag and obtain authorized live evidence before version movement
// or cutover. Terminal Raw frames remain unattributed; this asserts no recovery
// latency bound. An ordinary-lane skip leaves both live claims UNPROVEN.
func TestRawStatusLifetimeLiveHerdr(t *testing.T) {
	requireLiveHerdr(t)
	shortHome(t)
	session := fmt.Sprintf("gctest-raw-lifetime-%d", os.Getpid())
	p := New(session, t.TempDir(), t.TempDir(), 0, 0)
	if p.c.serverAlive() {
		t.Fatalf("private session %s already alive at %s", session, p.c.socketPath())
	}
	t.Cleanup(func() {
		if err := p.TeardownServer(); err != nil {
			t.Errorf("teardown private session %s: %v", session, err)
		}
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for p.c.serverAlive() {
			select {
			case <-tick.C:
			case <-deadline.C:
				t.Errorf("private session %s still alive at %s after teardown bound", session, p.c.socketPath())
				return
			}
		}
		t.Logf("teardown: session=%s socket=%s alive=false", session, p.c.socketPath())
	})
	if err := p.ConfigureServer(); err != nil {
		t.Fatalf("configure private session: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	var herdrEnvNames []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "HERDR_") {
			herdrEnvNames = append(herdrEnvNames, name)
		}
	}
	t.Logf("session=%s socket=%s XDG_CONFIG_HOME=%s HOME=%s HERDR_names=%v",
		session, p.c.socketPath(), os.Getenv("XDG_CONFIG_HOME"), os.Getenv("HOME"), herdrEnvNames)
	version, versionErr := p.c.runRaw(ctx, "--version")
	t.Logf("herdr version=%q error=%v; packet preflight owns version/hash proof", version, versionErr)
	work := t.TempDir()
	_, first, err := p.c.ensurePlacement(ctx, "canary", "first", work, nil)
	if err != nil {
		t.Fatalf("place first pane: %v", err)
	}
	if first == "" {
		t.Fatal("first placement returned an empty public pane ID")
	}

	t.Run("C-a_subscription_fence", func(t *testing.T) {
		witness, witnessReader := subscribeStatus(ctx, t, p.c, first)
		defer func() { _ = witness.Close() }()
		herdrtest.ReportAgent(t, session, "canary-agent", "working", func() string { return first })
		line, readErr := readStatusFrame(witness, witnessReader)
		t.Logf("C-a witness frame: len=%d first512=%q readErr=%v", len(line), line[:min(len(line), 512)], readErr)
		if err := checkStatusFrame(first, "working", line, readErr); err != nil {
			t.Fatalf("pre-subscription working witness: %v", err)
		}

		subject, subjectReader := subscribeStatus(ctx, t, p.c, first)
		defer func() { _ = subject.Close() }()
		herdrtest.ReportAgent(t, session, "canary-agent", "idle", func() string { return first })
		line, readErr = readStatusFrame(subject, subjectReader)
		t.Logf("C-a subject frame: len=%d first512=%q readErr=%v", len(line), line[:min(len(line), 512)], readErr)
		if err := checkStatusFrame(first, "idle", line, readErr); err != nil {
			t.Fatalf("first subject frame after acknowledgement: %v", err)
		}
	})

	t.Run("C-b_public_pane_identity", func(t *testing.T) {
		seen := []string{first}
		_, highest, err := p.c.ensurePlacement(ctx, "canary", "highest", work, nil)
		if err != nil {
			t.Fatalf("place highest pane: %v", err)
		}
		if highest == "" || highest == first {
			t.Fatalf("highest placement must be distinct from retained pane %q; got %q", first, highest)
		}
		seen = append(seen, highest)
		if err := p.c.closePane(ctx, highest); err != nil {
			t.Fatalf("close highest pane: %v", err)
		}
		_, next, err := p.c.ensurePlacement(ctx, "canary", "next", work, nil)
		if err != nil {
			t.Fatalf("place successor pane: %v", err)
		}
		t.Logf("seen=%q closed=%q next=%q", seen, highest, next)
		if err := checkFreshPaneID(seen, next); err != nil {
			t.Fatalf("successor public pane identity: %v", err)
		}
	})
}

// subscribeStatus returns an acknowledged subscription and its original reader,
// preserving any event bytes buffered while the acknowledgement was read.
func subscribeStatus(ctx context.Context, t *testing.T, c *client, pane string) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := c.dialSocket(ctx)
	if err != nil {
		t.Fatalf("dial status subscription: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(sessionEventOpTimeout)); err != nil {
		t.Fatalf("bound subscription send: %v", err)
	}
	if err := sockSend(conn, "events.subscribe", subscribeParams{
		Subscriptions: []subscribeSub{{Type: "pane.agent_status_changed", PaneID: pane}},
	}); err != nil {
		t.Fatalf("send status subscription: %v", err)
	}
	reader := bufio.NewReader(conn)
	if err := conn.SetReadDeadline(time.Now().Add(sessionEventOpTimeout)); err != nil {
		t.Fatalf("bound subscription acknowledgement: %v", err)
	}
	if _, err := readSockResponse(reader); err != nil {
		t.Fatalf("read status subscription acknowledgement: %v", err)
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		t.Fatalf("clear subscription deadline: %v", err)
	}
	return conn, reader
}

// readStatusFrame arms a fresh deadline and reads exactly the first frame.
func readStatusFrame(conn net.Conn, reader *bufio.Reader) ([]byte, error) {
	if err := conn.SetReadDeadline(time.Now().Add(statusFrameWait)); err != nil {
		return nil, fmt.Errorf("bound status frame read: %w", err)
	}
	return reader.ReadBytes('\n')
}

func TestStatusFrameJudge(t *testing.T) {
	const idle = `{"event":"pane.agent_status_changed","data":{"pane_id":"w1:p1","agent_status":"idle","agent":"canary-agent","workspace_id":"w1"},"extra":true}`
	working := strings.Replace(idle, `"idle"`, `"working"`, 1)
	for _, tc := range []struct {
		name    string
		pane    string
		want    string
		line    string
		readErr error
		wantErr bool
	}{
		{name: "H1_accept_idle", pane: "w1:p1", want: "idle", line: idle + "\n"},
		{name: "H2_accept_working", pane: "w1:p1", want: "working", line: working + "\n"},
		{name: "H1_accept_without_newline", pane: "w1:p1", want: "idle", line: idle},
		{name: "H3_reject_replayed_working", pane: "w1:p1", want: "idle", line: working, wantErr: true},
		{name: "H4_reject_other_pane", pane: "w1:p2", want: "idle", line: idle, wantErr: true},
		{name: "H5_reject_agent_detected", pane: "w1:p1", want: "idle", line: strings.Replace(idle, "pane.agent_status_changed", "pane.agent_detected", 1), wantErr: true},
		{name: "H5_reject_pane_exited", pane: "w1:p1", want: "idle", line: strings.Replace(idle, "pane.agent_status_changed", "pane.exited", 1), wantErr: true},
		{name: "H6_reject_timeout", pane: "w1:p1", want: "idle", line: idle, readErr: os.ErrDeadlineExceeded, wantErr: true},
		{name: "H6_reject_EOF", pane: "w1:p1", want: "idle", line: idle, readErr: io.EOF, wantErr: true},
		{name: "H7_reject_empty", pane: "w1:p1", want: "idle", wantErr: true},
		{name: "H7_reject_garbled", pane: "w1:p1", want: "idle", line: "not json", wantErr: true},
		{name: "H7_reject_empty_object", pane: "w1:p1", want: "idle", line: "{}", wantErr: true},
		{name: "H7_reject_missing_data", pane: "w1:p1", want: "idle", line: `{"event":"pane.agent_status_changed"}`, wantErr: true},
		{name: "H7_reject_missing_pane", pane: "w1:p1", want: "idle", line: `{"event":"pane.agent_status_changed","data":{"agent_status":"idle"}}`, wantErr: true},
		{name: "H7_reject_missing_status", pane: "w1:p1", want: "idle", line: `{"event":"pane.agent_status_changed","data":{"pane_id":"w1:p1"}}`, wantErr: true},
		{name: "H7_reject_two_objects", pane: "w1:p1", want: "idle", line: idle + idle, wantErr: true},
		{name: "H7_reject_second_line", pane: "w1:p1", want: "idle", line: idle + "\n" + idle, wantErr: true},
		{name: "H7_reject_extra_newline", pane: "w1:p1", want: "idle", line: idle + "\n\n", wantErr: true},
		{name: "H7_reject_array", pane: "w1:p1", want: "idle", line: "[" + idle + "]", wantErr: true},
		{name: "H7_reject_null", pane: "w1:p1", want: "idle", line: "null", wantErr: true},
		{name: "H8_reject_case_fold", pane: "w1:p1", want: "idle", line: strings.Replace(idle, `"idle"`, `"IDLE"`, 1), wantErr: true},
		{name: "H8_reject_space_fold", pane: "w1:p1", want: "idle", line: strings.Replace(idle, `"idle"`, `" idle"`, 1), wantErr: true},
		{name: "H8_reject_pane_case_fold", pane: "W1:p1", want: "idle", line: idle, wantErr: true},
		{name: "H8_reject_pane_space_fold", pane: "w1:p1 ", want: "idle", line: idle, wantErr: true},
		{name: "H8_reject_event_case_fold", pane: "w1:p1", want: "idle", line: strings.Replace(idle, "pane.agent_status_changed", "PANE.AGENT_STATUS_CHANGED", 1), wantErr: true},
		{name: "H9_reject_empty_pane", want: "idle", line: idle, wantErr: true},
		{name: "H9_reject_empty_want", pane: "w1:p1", line: idle, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkStatusFrame(tc.pane, tc.want, []byte(tc.line), tc.readErr)
			if (err != nil) != tc.wantErr {
				t.Fatalf("checkStatusFrame(%q, %q, %q, %v) = %v; want error=%t", tc.pane, tc.want, tc.line, tc.readErr, err, tc.wantErr)
			}
		})
	}
}

func TestFreshPaneIDJudge(t *testing.T) {
	for _, tc := range []struct {
		name    string
		seen    []string
		next    string
		wantErr bool
	}{
		{name: "F1_accept_new", seen: []string{"w1:p1", "w1:p2"}, next: "w1:p3"},
		{name: "F2_reject_equals_last", seen: []string{"w1:p1", "w1:p2"}, next: "w1:p2", wantErr: true},
		{name: "F3_reject_equals_earlier", seen: []string{"w1:p1", "w1:p2", "w1:p3"}, next: "w1:p2", wantErr: true},
		{name: "F4_reject_equals_first", seen: []string{"w1:p1", "w1:p2", "w1:p3"}, next: "w1:p1", wantErr: true},
		{name: "F5_reject_empty_next", seen: []string{"w1:p1"}, wantErr: true},
		{name: "F6_reject_empty_seen", seen: []string{}, next: "w1:p1", wantErr: true},
		{name: "F6_reject_nil_seen", next: "w1:p1", wantErr: true},
		{name: "F7_accept_longer_prefix", seen: []string{"w1:p1"}, next: "w1:p10"},
		{name: "F7_accept_shorter_prefix", seen: []string{"w1:p10"}, next: "w1:p1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkFreshPaneID(tc.seen, tc.next); (err != nil) != tc.wantErr {
				t.Fatalf("checkFreshPaneID(%q, %q) = %v; want error=%t", tc.seen, tc.next, err, tc.wantErr)
			}
		})
	}
}

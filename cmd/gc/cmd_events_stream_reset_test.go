package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api/genclient"
)

// resetStreamScript serves a scripted SSE stream: the first connection writes
// first and ends, and the second records its query and cancels the follower.
type resetStreamScript struct {
	first   string
	param   string
	cancel  context.CancelFunc
	mu      sync.Mutex
	queries []string
}

func (s *resetStreamScript) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.queries = append(s.queries, r.URL.Query().Get(s.param))
	n := len(s.queries)
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	if n == 1 {
		_, _ = io.WriteString(w, s.first)
		return
	}
	s.cancel()
}

func (s *resetStreamScript) requested() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.queries...)
}

// assertStreamResetOutput checks that stdout carries only the event envelope
// that followed the reset and stderr carries the reset notice.
func assertStreamResetOutput(t *testing.T, stdout, stderr string, wantNotice string) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 1 {
		t.Fatalf("stdout = %q, want exactly the one event envelope", stdout)
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &envelope); err != nil {
		t.Fatalf("stdout line %q is not JSON: %v", lines[0], err)
	}
	if envelope["type"] != "bead.created" || envelope["seq"] != float64(3) {
		t.Fatalf("stdout envelope = %v, want bead.created seq 3", envelope)
	}
	if strings.Contains(stdout, "stream_reset") || strings.Contains(stdout, "cursor_ahead") {
		t.Fatalf("stdout carries the reset: %q", stdout)
	}
	if !strings.Contains(stderr, wantNotice) {
		t.Fatalf("stderr = %q, want notice %q", stderr, wantNotice)
	}
}

func TestStreamCityEventsHonorsStreamReset(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	script := &resetStreamScript{
		param:  "after_seq",
		cancel: cancel,
		first: "event: stream_reset\nid: 2\n" +
			`data: {"reason":"cursor_ahead","requested_seq":50,"resume_seq":2,"head_seq":2}` + "\n\n" +
			"event: event\nid: 3\n" +
			`data: {"actor":"gc","seq":3,"ts":"2026-01-01T00:00:00Z","type":"bead.created"}` + "\n\n",
	}
	server := newEventsTestServer(t, testEventRoutes{cityStream: script.serve})
	defer server.Close()
	client, err := genclient.NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatalf("client: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := streamCityEvents(ctx, client, "mc-city", 50, "", nil, false, &stdout, &stderr); code != 0 {
		t.Fatalf("streamCityEvents = %d, want 0; stderr=%s", code, stderr.String())
	}

	if got := script.requested(); len(got) != 2 || got[0] != "50" || got[1] != "3" {
		t.Fatalf("after_seq per connection = %v, want [50 3]: the reconnect resumes from the reset cursor", got)
	}
	assertStreamResetOutput(t, stdout.String(), stderr.String(),
		"gc events: stream reset (cursor_ahead): requested after 50, head 2; resuming after 2\n")
}

func TestStreamSupervisorEventsHonorsStreamReset(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	script := &resetStreamScript{
		param:  "after_cursor",
		cancel: cancel,
		first: "event: stream_reset\nid: alpha:2,beta:1\n" +
			`data: {"city":"alpha","reason":"cursor_ahead","requested_seq":50,"resume_seq":2,"head_seq":2}` + "\n\n" +
			"event: tagged_event\nid: alpha:3,beta:1\n" +
			`data: {"actor":"gc","city":"alpha","seq":3,"ts":"2026-01-01T00:00:00Z","type":"bead.created"}` + "\n\n",
	}
	server := newEventsTestServer(t, testEventRoutes{supervisorStream: script.serve})
	defer server.Close()
	client, err := genclient.NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatalf("client: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := streamSupervisorEvents(ctx, client, "alpha:50,beta:1", "", nil, false, &stdout, &stderr); code != 0 {
		t.Fatalf("streamSupervisorEvents = %d, want 0; stderr=%s", code, stderr.String())
	}

	if got := script.requested(); len(got) != 2 || got[0] != "alpha:50,beta:1" || got[1] != "alpha:3,beta:1" {
		t.Fatalf("after_cursor per connection = %v, want [alpha:50,beta:1 alpha:3,beta:1]: the reconnect resumes alpha from the reset cursor", got)
	}
	assertStreamResetOutput(t, stdout.String(), stderr.String(),
		"gc events: stream reset for city alpha (cursor_ahead): requested after 50, head 2; resuming after 2\n")
}

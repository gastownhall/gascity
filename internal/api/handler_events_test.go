package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
)

// filterIsEmpty gates the unfiltered fast paths of both event lists (the city
// list's LatestSeq total, the supervisor list's tail read). A Filter field it
// misses would serve those paths a filtered query, so each field set alone
// must read as non-empty, including fields added after this test.
func TestFilterIsEmptyMatchesEventsFilterZeroValue(t *testing.T) {
	if !filterIsEmpty(events.Filter{}) {
		t.Fatal("zero-value filter reported non-empty")
	}
	filterType := reflect.TypeOf(events.Filter{})
	for i := range filterType.NumField() {
		name := filterType.Field(i).Name
		t.Run(name, func(t *testing.T) {
			var filter events.Filter
			field := reflect.ValueOf(&filter).Elem().Field(i)
			switch field.Kind() {
			case reflect.String:
				field.SetString(events.BeadCreated)
			case reflect.Slice:
				field.Set(reflect.MakeSlice(field.Type(), 1, 1))
			case reflect.Int, reflect.Int64:
				field.SetInt(1)
			case reflect.Uint64:
				field.SetUint(1)
			case reflect.Struct:
				field.Set(reflect.ValueOf(time.Unix(1, 0)))
			default:
				t.Fatalf("events.Filter.%s has kind %s; teach this test to set it", name, field.Kind())
			}
			if filterIsEmpty(filter) {
				t.Errorf("filter with only %s set reported empty", name)
			}
		})
	}
}

func TestEventList(t *testing.T) {
	state := newFakeState(t)
	ep := state.eventProv.(*events.Fake)
	ep.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: "worker"})
	ep.Record(events.Event{Type: events.BeadCreated, Actor: "worker", Subject: "gc-1"})
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/events"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}

	var resp struct {
		Items []events.Event `json:"items"`
		Total int            `json:"total"`
	}
	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	if resp.Total != 2 {
		t.Errorf("Total = %d, want 2", resp.Total)
	}
}

func TestEventListFilterByType(t *testing.T) {
	state := newFakeState(t)
	ep := state.eventProv.(*events.Fake)
	ep.Record(events.Event{Type: events.SessionWoke, Actor: "gc"})
	ep.Record(events.Event{Type: events.BeadCreated, Actor: "worker"})
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/events?type=bead.created"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	var resp struct {
		Items []events.Event `json:"items"`
		Total int            `json:"total"`
	}
	json.NewDecoder(rec.Body).Decode(&resp) //nolint:errcheck
	if resp.Total != 1 {
		t.Errorf("Total = %d, want 1", resp.Total)
	}
}

func TestEventListIncludesCustomEventTypes(t *testing.T) {
	state := newFakeState(t)
	ep := state.eventProv.(*events.Fake)
	ep.Record(events.Event{Type: "custom.untyped", Actor: "tester", Payload: json.RawMessage(`{"source":"test"}`)})
	ep.Record(events.Event{Type: events.SessionWoke, Actor: "gc"})
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/events"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Total != 2 || len(resp.Items) != 2 {
		t.Fatalf("response = %+v, want custom and registered events", resp)
	}
	custom := eventListItemByType(t, resp.Items, "custom.untyped")
	payload := assertJSONPayloadObject(t, custom["payload"])
	if payload["source"] != "test" {
		t.Fatalf("custom payload = %v, want source=test", payload)
	}
}

func TestEventListRejectsInvalidSince(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/events?since=notaduration"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "invalid since duration") {
		t.Fatalf("body = %q, want invalid since duration", rec.Body.String())
	}
}

func TestEventListRejectsInvalidAfterSeq(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/events?after_seq=notanumber"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusUnprocessableEntity, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "after_seq must be a non-negative integer") {
		t.Fatalf("body = %q, want after_seq validation message", rec.Body.String())
	}
}

func TestEventListRejectsNegativeAfterSeq(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/events?after_seq=-1"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusUnprocessableEntity, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "after_seq must be a non-negative integer") {
		t.Fatalf("body = %q, want after_seq validation message", rec.Body.String())
	}
}

// TestEventListStillRejectsInvalidIndex guards the BlockingParam re-delegation
// inside EventListInput.Resolve. Declaring Resolve on EventListInput takes over
// resolution for the whole struct, so BlockingParam's promoted Resolve is no
// longer discovered and invoked on its own -- the explicit
// e.BlockingParam.Resolve(ctx) call is now the only thing keeping index/wait
// validation alive on this endpoint. If that call is ever dropped, ?index=
// garbage silently degrades to "absent" instead of 422; this test fails
// instead of letting it pass unnoticed.
func TestEventListStillRejectsInvalidIndex(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/events?index=notanumber"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusUnprocessableEntity, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "index must be a non-negative integer") {
		t.Fatalf("body = %q, want index validation message", rec.Body.String())
	}
}

// TestEventListAfterSeqSkipsArchive proves the after_seq skip-fast path
// (archiveOverlapsFilter in internal/events/rotation_archive.go) is actually
// reached from the HTTP layer, not just internally. It corrupts an archive's
// on-disk bytes so opening it always errors, then shows a request whose
// after_seq excludes that archive still succeeds (never opened) while a
// request that doesn't exclude it fails (the gunzip error surfaces as a
// 500). Divergent status codes are a deterministic proxy for "was this
// archive opened" -- a corrupted archive can only yield 200 if it was
// genuinely skipped, which is a stronger proof than counting calls.
func TestEventListAfterSeqSkipsArchive(t *testing.T) {
	state := newFakeState(t)
	var stderr strings.Builder
	rec, err := events.NewFileRecorder(filepath.Join(t.TempDir(), "events.jsonl"), &stderr)
	if err != nil {
		t.Fatalf("NewFileRecorder: %v", err)
	}
	t.Cleanup(func() { _ = rec.Close() })

	// Archive: seq 1-3.
	rec.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: "a1"})
	rec.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: "a2"})
	rec.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: "a3"})
	result, err := rec.ForceRotate()
	if err != nil {
		t.Fatalf("ForceRotate: %v", err)
	}
	if !result.Rotated || result.ArchivePath == "" {
		t.Fatalf("ForceRotate result = %+v, want rotated with archive path", result)
	}
	rec.WaitForRotations()
	if result.LastSeq != 3 {
		t.Fatalf("archive LastSeq = %d, want 3", result.LastSeq)
	}

	// Active file now holds the rotation anchor (seq 4) plus two more events
	// (seq 5, 6) -- 3 events total, well under limit+1 below, so
	// fetchEventPageAscending's ListTail fast path can never be trusted and
	// every request below falls through to the archive-aware full scan.
	rec.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: "b1"})
	rec.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: "b2"})

	// Corrupt the archive on disk: any attempt to gzip.NewReader it errors.
	if err := os.WriteFile(result.ArchivePath, []byte("not a gzip file"), 0o644); err != nil {
		t.Fatalf("corrupting archive: %v", err)
	}

	state.eventProv = rec
	h := newTestCityHandler(t, state)

	// after_seq=3 excludes the archive (LastSeq=3 <= 3): must skip it and
	// succeed even though its bytes are garbage.
	skipReq := httptest.NewRequest("GET", cityURL(state, "/events?after_seq=3&limit=100"), nil)
	skipRec := httptest.NewRecorder()
	h.ServeHTTP(skipRec, skipReq)
	if skipRec.Code != http.StatusOK {
		t.Fatalf("after_seq=3 status = %d, want %d (archive should have been skipped); body: %s",
			skipRec.Code, http.StatusOK, skipRec.Body.String())
	}

	// after_seq makes the read a filtered one, so total is the count of
	// events matching the filter -- not a count of all retained history.
	// Pin that contract here so no client later reads total as a history
	// size and silently mis-paginates once archives are skipped.
	skipItems, skipTotal, _ := decodeEventList(t, skipRec)
	if skipTotal != len(skipItems) {
		t.Fatalf("after_seq=3 total = %d, want %d (filtered reads report the filtered count)",
			skipTotal, len(skipItems))
	}

	// No after_seq: the archive is in range and must be opened, so the
	// corruption surfaces as a 500 -- proving the skip above was a real
	// skip, not an artifact of some other short-circuit.
	controlReq := httptest.NewRequest("GET", cityURL(state, "/events?limit=100"), nil)
	controlRec := httptest.NewRecorder()
	h.ServeHTTP(controlRec, controlReq)
	if controlRec.Code != http.StatusInternalServerError {
		t.Fatalf("no after_seq status = %d, want %d (archive should have been opened and failed to gunzip); body: %s",
			controlRec.Code, http.StatusInternalServerError, controlRec.Body.String())
	}
}

// TestEventListOmittedAfterSeqIncludesArchive is the positive-data-flow
// companion to TestEventListAfterSeqSkipsArchive: confirms that omitting
// after_seq is unchanged -- archived events still flow into the response
// with a correct total, not just "doesn't error".
func TestEventListOmittedAfterSeqIncludesArchive(t *testing.T) {
	state := newFakeState(t)
	var stderr strings.Builder
	rec, err := events.NewFileRecorder(filepath.Join(t.TempDir(), "events.jsonl"), &stderr)
	if err != nil {
		t.Fatalf("NewFileRecorder: %v", err)
	}
	t.Cleanup(func() { _ = rec.Close() })

	rec.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: "archived-1"})
	rec.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: "archived-2"})
	if _, err := rec.ForceRotate(); err != nil {
		t.Fatalf("ForceRotate: %v", err)
	}
	rec.WaitForRotations()
	rec.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: "active-1"})

	state.eventProv = rec
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/events?limit=100"), nil)
	respRec := httptest.NewRecorder()
	h.ServeHTTP(respRec, req)
	if respRec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", respRec.Code, http.StatusOK, respRec.Body.String())
	}

	items, total, _ := decodeEventList(t, respRec)
	// 2 archived + 1 rotation anchor + 1 active = 4 events total.
	if total != 4 {
		t.Fatalf("total = %d, want 4", total)
	}
	if len(items) != 4 {
		t.Fatalf("items len = %d, want 4", len(items))
	}
	if items[len(items)-1].Subject != "archived-1" {
		t.Fatalf("oldest item subject = %q, want archived-1 (archive data must reach the response)", items[len(items)-1].Subject)
	}
}

func TestEventRotateFileRecorderGoldenPath(t *testing.T) {
	state := newFakeState(t)
	var stderr strings.Builder
	rec, err := events.NewFileRecorder(filepath.Join(t.TempDir(), "events.jsonl"), &stderr)
	if err != nil {
		t.Fatalf("NewFileRecorder: %v", err)
	}
	t.Cleanup(func() { _ = rec.Close() })
	state.eventProv = rec
	rec.Record(events.Event{Type: events.SessionWoke, Actor: "gc"})
	rec.Record(events.Event{Type: events.BeadCreated, Actor: "worker"})
	h := newTestCityHandler(t, state)

	req := newPostRequest(cityURL(state, "/events/rotate"), nil)
	httpRec := httptest.NewRecorder()
	h.ServeHTTP(httpRec, req)

	if httpRec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", httpRec.Code, http.StatusOK, httpRec.Body.String())
	}
	var resp EventRotateResponse
	if err := json.NewDecoder(httpRec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !resp.Rotated {
		t.Fatalf("rotated = false, want true; resp=%+v", resp)
	}
	if resp.Archive == nil {
		t.Fatalf("archive = nil, want metadata; resp=%+v", resp)
	}
	if resp.Archive.FirstSeq != 1 || resp.Archive.LastSeq != 2 {
		t.Fatalf("archive seq = %d-%d, want 1-2", resp.Archive.FirstSeq, resp.Archive.LastSeq)
	}
	if resp.Archive.CompressionStatus != "pending" {
		t.Fatalf("compression_status = %q, want pending", resp.Archive.CompressionStatus)
	}
	if resp.AnchorEvent == nil || resp.AnchorEvent.Seq != 3 || resp.AnchorEvent.Type != events.EventsRotated {
		t.Fatalf("anchor_event = %+v, want seq=3 type=%s", resp.AnchorEvent, events.EventsRotated)
	}
}

func TestEventRotateEmptyActiveLogIsNoOp(t *testing.T) {
	state := newFakeState(t)
	var stderr strings.Builder
	rec, err := events.NewFileRecorder(filepath.Join(t.TempDir(), "events.jsonl"), &stderr)
	if err != nil {
		t.Fatalf("NewFileRecorder: %v", err)
	}
	t.Cleanup(func() { _ = rec.Close() })
	state.eventProv = rec
	h := newTestCityHandler(t, state)

	req := newPostRequest(cityURL(state, "/events/rotate"), nil)
	httpRec := httptest.NewRecorder()
	h.ServeHTTP(httpRec, req)

	if httpRec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", httpRec.Code, http.StatusOK, httpRec.Body.String())
	}
	var resp EventRotateResponse
	if err := json.NewDecoder(httpRec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Rotated || resp.Reason != "active log is empty" {
		t.Fatalf("response = %+v, want rotated=false reason", resp)
	}
}

func TestEventRotateUnsupportedProviderReturnsMethodNotAllowed(t *testing.T) {
	state := newFakeState(t)
	state.cfg.Events.Provider = "exec:my-script"
	h := newTestCityHandler(t, state)

	req := newPostRequest(cityURL(state, "/events/rotate"), nil)
	httpRec := httptest.NewRecorder()
	h.ServeHTTP(httpRec, req)

	if httpRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d; body: %s", httpRec.Code, http.StatusMethodNotAllowed, httpRec.Body.String())
	}
	want := "rotation is only supported for the file-backed events provider; current provider is 'exec:my-script'"
	if !strings.Contains(httpRec.Body.String(), want) {
		t.Fatalf("body = %q, want %q", httpRec.Body.String(), want)
	}
}

func TestEventRotateWaitReturnsCompleteCompressionStatus(t *testing.T) {
	state := newFakeState(t)
	var stderr strings.Builder
	rec, err := events.NewFileRecorder(filepath.Join(t.TempDir(), "events.jsonl"), &stderr)
	if err != nil {
		t.Fatalf("NewFileRecorder: %v", err)
	}
	t.Cleanup(func() { _ = rec.Close() })
	state.eventProv = rec
	rec.Record(events.Event{Type: events.SessionWoke, Actor: "gc"})
	h := newTestCityHandler(t, state)

	req := newPostRequest(cityURL(state, "/events/rotate?wait=true"), nil)
	httpRec := httptest.NewRecorder()
	h.ServeHTTP(httpRec, req)

	if httpRec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", httpRec.Code, http.StatusOK, httpRec.Body.String())
	}
	var resp EventRotateResponse
	if err := json.NewDecoder(httpRec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Archive == nil || resp.Archive.CompressionStatus != "complete" {
		t.Fatalf("archive = %+v, want compression_status=complete", resp.Archive)
	}
}

func TestEventStream(t *testing.T) {
	state := newFakeState(t)
	ep := state.eventProv.(*events.Fake)
	h := newTestCityHandler(t, state)

	// Create a context with timeout to avoid hanging.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	req := httptest.NewRequest("GET", cityURL(state, "/events/stream"), nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	// Run the handler in a goroutine since it blocks.
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(rec, req)
		close(done)
	}()

	// Give the handler time to set up.
	time.Sleep(50 * time.Millisecond)

	// Record an event.
	ep.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: "worker"})

	// Wait for event to be delivered or timeout.
	time.Sleep(100 * time.Millisecond)
	cancel() // Stop the stream.
	<-done

	body := rec.Body.String()
	// Event name is now "event" (documented in OpenAPI spec via sse.Register).
	// The actual event type is in the JSON body's "type" field.
	if !strings.Contains(body, "event: event") {
		t.Errorf("SSE body missing event: event line, got: %s", body)
	}
	if !strings.Contains(body, `"type":"session.woke"`) {
		t.Errorf("SSE body missing event type in JSON body, got: %s", body)
	}
	if !strings.Contains(body, "id: 1") {
		t.Errorf("SSE body missing event id, got: %s", body)
	}

	// Check SSE headers.
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want %q", ct, "text/event-stream")
	}
}

func TestEventStreamCommitsHeadersBeforeFirstEvent(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)
	server := httptest.NewServer(h)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+cityURL(state, "/events/stream"), nil)
	if err != nil {
		t.Fatalf("build stream request: %v", err)
	}
	req.Header.Set("Accept", "text/event-stream")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET events stream before first event: %v", err)
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
}

func TestEventStreamProjectsWorkflowMetadata(t *testing.T) {
	state := newFakeState(t)
	store := state.stores["myrig"]
	root, err := store.Create(beads.Bead{
		Title: "Workflow root",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":        "workflow",
			"gc.workflow_id": "wf_123",
			"gc.scope_kind":  "city",
			"gc.scope_ref":   "test-city",
		},
	})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}

	payload, err := json.Marshal(root)
	if err != nil {
		t.Fatalf("marshal root: %v", err)
	}

	h := newTestCityHandler(t, state)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	req := httptest.NewRequest("GET", cityURL(state, "/events/stream"), nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		h.ServeHTTP(rec, req)
		close(done)
	}()

	time.Sleep(50 * time.Millisecond)
	state.eventProv.(*events.Fake).Record(events.Event{
		Type:    events.BeadUpdated,
		Actor:   "worker",
		Subject: root.ID,
		Payload: payload,
	})

	time.Sleep(100 * time.Millisecond)
	cancel()
	<-done

	body := rec.Body.String()
	if !strings.Contains(body, `"workflow":{"type":"workflow:event"`) {
		t.Fatalf("SSE body missing workflow projection: %s", body)
	}
	if !strings.Contains(body, `"workflow_id":"wf_123"`) {
		t.Fatalf("SSE body missing workflow id: %s", body)
	}
	if !strings.Contains(body, `"scope_kind":"city"`) {
		t.Fatalf("SSE body missing logical scope: %s", body)
	}
}

func TestWatcherCloseUnblocksNext(t *testing.T) {
	ep := events.NewFake()
	watcher, err := ep.Watch(context.Background(), 0)
	if err != nil {
		t.Fatalf("Watch() error: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := watcher.Next()
		done <- err
	}()

	// Give Next time to block.
	time.Sleep(50 * time.Millisecond)

	// Close should unblock the blocked Next call.
	if err := watcher.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	select {
	case err := <-done:
		if err == nil {
			t.Error("Next() returned nil error after Close(); expected error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Next() did not unblock after Close() — goroutine leak")
	}
}

func TestEventStreamNoEvents(t *testing.T) {
	state := newFakeState(t)
	state.eventProv = nil
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/events/stream"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

func TestHandleEventEmit(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	body := `{"type":"deploy.completed","actor":"ci","subject":"myapp","message":"v2.3.1"}`
	req := newPostRequest(cityURL(state, "/events"), strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusCreated, rec.Body.String())
	}

	ep := state.eventProv.(*events.Fake)
	evts, err := ep.List(events.Filter{Type: "deploy.completed"})
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(evts) != 1 {
		t.Fatalf("expected 1 event, got %d", len(evts))
	}
	if evts[0].Actor != "ci" {
		t.Errorf("actor = %q, want %q", evts[0].Actor, "ci")
	}
	if evts[0].Subject != "myapp" {
		t.Errorf("subject = %q, want %q", evts[0].Subject, "myapp")
	}
}

func TestHandleEventEmit_MissingType(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	body := `{"actor":"ci"}`
	req := newPostRequest(cityURL(state, "/events"), strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
	}
}

func TestHandleEventEmit_MissingActor(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	body := `{"type":"test.event"}`
	req := newPostRequest(cityURL(state, "/events"), strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnprocessableEntity)
	}
}

func TestHandleEventEmit_NoEventsProvider(t *testing.T) {
	state := newFakeState(t)
	state.eventProv = nil
	h := newTestCityHandler(t, state)

	body := `{"type":"test.event","actor":"ci"}`
	req := newPostRequest(cityURL(state, "/events"), strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

// TestEventListLimitReturnsTail is a regression test for the perf bug where
// the city events handler ignored the query limit and parsed the entire
// events.jsonl on every request (O(file size), ~4s on a 100 MB log).
// The fix routes limit=N through the TailProvider to return the N newest
// events without scanning history.
func TestEventListLimitReturnsTail(t *testing.T) {
	state := newFakeState(t)
	ep := state.eventProv.(*events.Fake)
	ep.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: "old"})
	ep.Record(events.Event{Type: events.BeadCreated, Actor: "worker", Subject: "middle"})
	ep.Record(events.Event{Type: events.SessionStopped, Actor: "gc", Subject: "new"})
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/events?limit=1"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Items) != 1 {
		t.Fatalf("items len = %d, want 1", len(resp.Items))
	}
	if got := resp.Items[0]["subject"]; got != "new" {
		t.Fatalf("subject = %v, want \"new\" (newest event); tail semantics regressed", got)
	}
	// Total should report the full match count, not the page size, so
	// callers can tell "server has N events" from "limit truncated".
	if resp.Total != 3 {
		t.Fatalf("total = %d, want 3", resp.Total)
	}
}

// TestEventListLimitWithTypeFilterReturnsTail verifies the TailProvider
// path still yields newest-first semantics when a type filter narrows
// the result set. Total is best-effort (= returned count) because we
// can't cheaply compute the filtered match count.
func TestEventListLimitWithTypeFilterReturnsTail(t *testing.T) {
	state := newFakeState(t)
	ep := state.eventProv.(*events.Fake)
	ep.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: "woke-old"})
	ep.Record(events.Event{Type: events.BeadCreated, Actor: "gc", Subject: "ignored"})
	ep.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: "woke-new"})
	h := newTestCityHandler(t, state)

	req := httptest.NewRequest("GET", cityURL(state, "/events?type=session.woke&limit=1"), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var resp struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Items) != 1 {
		t.Fatalf("items len = %d, want 1", len(resp.Items))
	}
	if got := resp.Items[0]["subject"]; got != "woke-new" {
		t.Fatalf("subject = %v, want \"woke-new\" (newest matching); tail regressed", got)
	}
}

// TestEventListAfterSeqRejectionIsTypedValidationProblem pins the 422 contract
// of a malformed after_seq beyond the status code and the message text that
// TestEventListRejectsInvalidAfterSeq and TestEventListRejectsNegativeAfterSeq
// assert. API clients branch on the problem type and code and read
// errors[].location to find the offending parameter, so a rejection that kept
// the 422 and the message but lost the problem+json media type, the
// validation-failed type or code, or the query.after_seq location would still
// pass those tests. Every value below is one that a non-negative decimal uint64
// parse must refuse: a word, a sign, a fraction, hex, an encoded plus sign, and
// 2^64 (one past the largest uint64).
func TestEventListAfterSeqRejectionIsTypedValidationProblem(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	for _, raw := range []string{"notanumber", "-1", "1.5", "0x10", "%2B1", "18446744073709551616"} {
		t.Run(raw, func(t *testing.T) {
			req := httptest.NewRequest("GET", cityURL(state, "/events?after_seq="+raw), nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusUnprocessableEntity, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/problem+json") {
				t.Fatalf("content-type = %q, want application/problem+json; body: %s", ct, rec.Body.String())
			}
			var problem struct {
				Type   string `json:"type"`
				Code   string `json:"code"`
				Status int    `json:"status"`
				Errors []struct {
					Location string `json:"location"`
					Message  string `json:"message"`
				} `json:"errors"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &problem); err != nil {
				t.Fatalf("decode problem body: %v; body: %s", err, rec.Body.String())
			}
			if problem.Type != "urn:gascity:error:validation-failed" {
				t.Errorf("type = %q, want urn:gascity:error:validation-failed", problem.Type)
			}
			if problem.Code != "validation-failed" {
				t.Errorf("code = %q, want validation-failed", problem.Code)
			}
			if problem.Status != http.StatusUnprocessableEntity {
				t.Errorf("problem status = %d, want %d", problem.Status, http.StatusUnprocessableEntity)
			}
			located := false
			for _, e := range problem.Errors {
				if e.Location != "query.after_seq" {
					continue
				}
				located = true
				if e.Message != "after_seq must be a non-negative integer" {
					t.Errorf("errors[query.after_seq].message = %q, want %q", e.Message, "after_seq must be a non-negative integer")
				}
			}
			if !located {
				t.Errorf("no errors[] entry with location query.after_seq; body: %s", rec.Body.String())
			}
		})
	}
}

// TestEventListAfterSeqIsStrictLowerBoundByValue pins FR-01 (after_seq bounds
// the result to Seq > after_seq) by value at the HTTP layer: the event whose
// seq equals after_seq is excluded and the next one is included, 0 means no
// filter, a value at or past the latest seq leaves nothing, and the whole
// uint64 range is accepted (the largest uint64 is a valid bound that matches
// nothing; 2^64 is covered by the rejection test above). The other after_seq
// tests assert the parse and the archive skip, but none reads which events come
// back for a given bound, so an off-by-one in the value handed to the filter
// would pass them.
func TestEventListAfterSeqIsStrictLowerBoundByValue(t *testing.T) {
	state := newFakeState(t)
	for _, subject := range []string{"s1", "s2", "s3", "s4", "s5"} {
		state.eventProv.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: subject})
	}
	h := newTestCityHandler(t, state)

	for _, tc := range []struct {
		name  string
		param string
		want  []uint64
	}{
		{"omitted returns everything", "", []uint64{1, 2, 3, 4, 5}},
		{"zero is no filter", "&after_seq=0", []uint64{1, 2, 3, 4, 5}},
		{"one drops only seq 1", "&after_seq=1", []uint64{2, 3, 4, 5}},
		{"two drops seq 1 and 2", "&after_seq=2", []uint64{3, 4, 5}},
		{"four keeps only the newest", "&after_seq=4", []uint64{5}},
		{"the latest seq leaves nothing", "&after_seq=5", nil},
		{"past the latest seq leaves nothing", "&after_seq=6", nil},
		{"the largest uint64 is accepted", "&after_seq=18446744073709551615", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := getList(t, h, cityURL(state, "/events?limit=100"+tc.param))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
			}
			items, _, _ := decodeEventList(t, rec)
			got := make([]uint64, 0, len(items))
			seen := make(map[uint64]bool, len(items))
			for _, it := range items {
				got = append(got, it.Seq)
				seen[it.Seq] = true
			}
			if len(items) != len(tc.want) {
				t.Fatalf("seqs = %v, want exactly %v", got, tc.want)
			}
			for _, seq := range tc.want {
				if !seen[seq] {
					t.Fatalf("seqs = %v, want exactly %v (missing %d)", got, tc.want, seq)
				}
			}
		})
	}
}

// TestEventListAfterSeqBoundsEveryPageOfAKeysetWalk pins that after_seq is a
// lower bound on every page of a cursor walk, not only the first: with
// after_seq=1 over seqs 1..6 and two rows per page, the walk is [6 5], [4 3],
// [2] and ends with no cursor, so the walk stops at the bound instead of
// running down to seq 1. The other after_seq tests never follow a cursor.
func TestEventListAfterSeqBoundsEveryPageOfAKeysetWalk(t *testing.T) {
	state := newFakeState(t)
	for _, subject := range []string{"s1", "s2", "s3", "s4", "s5", "s6"} {
		state.eventProv.Record(events.Event{Type: events.SessionWoke, Actor: "gc", Subject: subject})
	}
	h := newTestCityHandler(t, state)

	want := [][]uint64{{6, 5}, {4, 3}, {2}}
	cursor := ""
	for page, wantSeqs := range want {
		url := cityURL(state, "/events?limit=2&after_seq=1")
		if cursor != "" {
			url += "&cursor=" + cursor
		}
		rec := getList(t, h, url)
		if rec.Code != http.StatusOK {
			t.Fatalf("page %d: status = %d, want %d; body: %s", page, rec.Code, http.StatusOK, rec.Body.String())
		}
		items, _, next := decodeEventList(t, rec)
		got := make([]uint64, 0, len(items))
		for _, it := range items {
			got = append(got, it.Seq)
		}
		if !reflect.DeepEqual(got, wantSeqs) {
			t.Fatalf("page %d: seqs = %v, want %v (after_seq=1 must bound every page)", page, got, wantSeqs)
		}
		last := page == len(want)-1
		if last && next != "" {
			t.Fatalf("page %d: next_cursor = %q, want none after the last page", page, next)
		}
		if !last && next == "" {
			t.Fatalf("page %d: next_cursor is empty, want a cursor to the next page", page)
		}
		cursor = next
	}
}

// A write carrying a verified write grant is recorded under the verified key id,
// not the actor the client claimed in the body (gascity#9180, API path).
func TestHandleEventEmit_VerifiedPrincipalOverridesClaimedActor(t *testing.T) {
	state := newFakeState(t)
	h := newTestCityHandler(t, state)

	body := `{"type":"deploy.completed","actor":"someone-else","subject":"myapp"}`
	req := newPostRequest(cityURL(state, "/events"), strings.NewReader(body))
	req = req.WithContext(withVerifiedPrincipal(req.Context(), "kid-operator-1"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusCreated, rec.Body.String())
	}

	ep := state.eventProv.(*events.Fake)
	evts, err := ep.List(events.Filter{Type: "deploy.completed"})
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(evts) != 1 {
		t.Fatalf("expected 1 event, got %d", len(evts))
	}
	if evts[0].Actor != "kid-operator-1" {
		t.Errorf("actor = %q, want verified principal %q", evts[0].Actor, "kid-operator-1")
	}
}

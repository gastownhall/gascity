package doctor

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/orders"
)

// writeOrderOutcomeScaleLog writes an events.jsonl of roughly noiseLines
// unrelated bead events (padded to ~1.4 KB like a live log) with the wanted
// outcome and controller-start events interleaved through it. Returns the path.
func writeOrderOutcomeScaleLog(tb testing.TB, cityPath string, noiseLines int, wanted []events.Event) string {
	tb.Helper()
	path := filepath.Join(cityPath, citylayout.RuntimeRoot, "events.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		tb.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		tb.Fatal(err)
	}
	defer f.Close() //nolint:errcheck // test fixture
	w := bufio.NewWriterSize(f, 1<<20)

	ts := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	padding := make([]byte, 1200)
	for i := range padding {
		padding[i] = 'x'
	}
	every := noiseLines / (len(wanted) + 1)
	if every == 0 {
		every = 1
	}
	next := 0
	seq := uint64(0)
	for i := 0; i < noiseLines; i++ {
		seq++
		if _, err := fmt.Fprintf(w, `{"seq":%d,"type":"bead.updated","ts":%q,"actor":"a","subject":"gc-%d","message":"%s"}`+"\n", seq, ts, i, padding); err != nil {
			tb.Fatal(err)
		}
		if i%every == 0 && next < len(wanted) {
			e := wanted[next]
			next++
			seq++
			if _, err := fmt.Fprintf(w, `{"seq":%d,"type":%q,"ts":%q,"actor":"controller","subject":%q,"message":%q}`+"\n",
				seq, e.Type, e.Ts.UTC().Format(time.RFC3339Nano), e.Subject, e.Message); err != nil {
				tb.Fatal(err)
			}
		}
	}
	if err := w.Flush(); err != nil {
		tb.Fatal(err)
	}
	return path
}

func TestReadOrderEventsSplitsAndGroupsInOnePass(t *testing.T) {
	base := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	cityPath := t.TempDir()
	path := writeOrderOutcomeScaleLog(t, cityPath, 40, []events.Event{
		{Type: events.ControllerStarted, Ts: base, Subject: "gc"},
		{Type: events.OrderCompleted, Ts: base.Add(time.Minute), Subject: "a"},
		{Type: events.OrderFailed, Ts: base.Add(2 * time.Minute), Subject: "b", Message: "boom"},
		{Type: events.OrderFailed, Ts: base.Add(3 * time.Minute), Subject: "a", Message: "bang"},
		{Type: events.ControllerStarted, Ts: base.Add(4 * time.Minute), Subject: "gc"},
	})

	got, err := readOrderOutcomeLog(nil, path, map[string]time.Duration{"a": 24 * time.Hour, "b": 24 * time.Hour}, 3, 10*time.Minute)
	if err != nil {
		t.Fatalf("readOrderOutcomeLog: %v", err)
	}

	if len(got.starts) != 2 || !got.starts[0].Equal(base) || !got.starts[1].Equal(base.Add(4*time.Minute)) {
		t.Fatalf("starts = %v, want both controller starts in log order", got.starts)
	}
	if n := len(got.bySubject["a"]); n != 2 {
		t.Fatalf("subject a outcomes = %d, want 2", n)
	}
	if n := len(got.bySubject["b"]); n != 1 {
		t.Fatalf("subject b outcomes = %d, want 1", n)
	}
	a := got.bySubject["a"]
	if a[0].Type != events.OrderCompleted || a[1].Type != events.OrderFailed || a[0].Seq >= a[1].Seq {
		t.Fatalf("subject a outcomes must be seq-ordered, got %+v", a)
	}
	if _, ok := got.bySubject["gc"]; ok {
		t.Fatal("controller.started must not be treated as an order outcome")
	}
}

func TestReadOrderEventsAbortsWhenCheckAbandoned(t *testing.T) {
	cityPath := t.TempDir()
	path := writeOrderOutcomeScaleLog(t, cityPath, 20000, nil)
	done := make(chan struct{})
	close(done)

	_, err := readOrderOutcomeLog(&CheckContext{Done: done}, path, map[string]time.Duration{"a": 24 * time.Hour}, 3, 10*time.Minute)

	if err == nil {
		t.Fatal("readOrderOutcomeLog on an abandoned check returned nil error, want cancellation")
	}
}

// TestCheckGoContextCancelsSynchronouslyWhenAlreadyAbandoned pins that a Done
// channel closed before the read starts yields an already-canceled context.
// Relying on the watcher goroutine alone lets a loaded or single-P scheduler
// run the whole read before the cancellation lands.
func TestCheckGoContextCancelsSynchronouslyWhenAlreadyAbandoned(t *testing.T) {
	done := make(chan struct{})
	close(done)

	goCtx, cancel := checkGoContext(&CheckContext{Done: done})
	defer cancel()

	if err := goCtx.Err(); err == nil {
		t.Fatal("context from an already-closed Done is not canceled, want canceled before checkGoContext returns")
	}
}

// TestOrderOutcomeHealthyScalesToLargeEventLog pins the read-once fix: the check
// took ~90s on a 151MB events.jsonl because it decoded the whole log three
// times. The fixture is a fraction of that size; the budget is ~100x the
// expected runtime, so only a return to decoding every line trips it.
func TestOrderOutcomeHealthyScalesToLargeEventLog(t *testing.T) {
	if testing.Short() {
		t.Skip("writes a ~20MB event log")
	}
	now := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	cityPath, cfg := orderFiringTestCity(t)
	writeOrderFiringTestOrderInDir(t, filepath.Join(cityPath, "orders"), "scale-order", "cooldown", "5m")

	var wanted []events.Event
	for i := 0; i < 3; i++ {
		wanted = append(wanted, events.Event{Type: events.OrderFailed, Ts: now.Add(time.Duration(-3+i) * time.Hour), Subject: "scale-order", Message: "exit status 1"})
	}
	writeOrderOutcomeScaleLog(t, cityPath, 16000, wanted)

	start := time.Now()
	result := NewOrderOutcomeHealthyCheck(cfg, cityPath).Run(&CheckContext{CityPath: cityPath})
	elapsed := time.Since(start)

	if result.Status != StatusWarning {
		t.Fatalf("status = %v (%s), want StatusWarning for 3 trailing failures", result.Status, result.Message)
	}
	if elapsed > time.Second {
		t.Fatalf("Run took %s on a large event log, want well under 1s", elapsed)
	}
}

// An unreadable old archive proves that answering a recent streak does not
// traverse all retained history, including for orders without a success.
func TestOrderOutcomeHealthyBoundsHistory(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		outcomes []events.Event
		want     string
		status   CheckStatus
	}{
		{"success", []events.Event{outcomeEvent(100, "bounded", events.OrderCompleted, now, "")}, "last run succeeded", StatusOK},
		{"never ran", []events.Event{outcomeEvent(100, "other", events.OrderCompleted, now, "")}, "no outcomes since 2026-11-30T12:00:00Z", StatusOK},
		{"no success", []events.Event{
			outcomeEvent(97, "bounded", events.OrderFailed, now.Add(-30*time.Minute), "old"),
			outcomeEvent(98, "bounded", events.OrderFailed, now.Add(-20*time.Minute), "middle"),
			outcomeEvent(99, "bounded", events.OrderFailed, now.Add(-15*time.Minute), "new"),
			outcomeEvent(100, "other", events.OrderCompleted, now, ""),
		}, "at least 3 consecutive failures", StatusWarning},
		{"below threshold", []events.Event{
			outcomeEvent(99, "bounded", events.OrderFailed, now.Add(-20*time.Minute), "new"),
			outcomeEvent(100, "other", events.OrderCompleted, now, ""),
		}, "1 consecutive failure(s), under threshold 3; read back to 2026-11-30T12:00:00Z", StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city, cfg := orderFiringTestCity(t)
			writeOrderFiringTestOrderInDir(t, filepath.Join(city, "orders"), "bounded", "cooldown", "5m")
			// The first record closes the horizon even when no monitored order ran.
			oldest := now.Add(-25 * time.Hour)
			if tc.name == "no success" {
				oldest = now.Add(-2 * time.Hour)
			}
			evts := append([]events.Event{outcomeEvent(90, "noise", events.BeadCreated, oldest, "")}, tc.outcomes...)
			writeOutcomeActive(t, city, evts...)
			corrupt := filepath.Join(city, ".gc", "events.jsonl.archive-20261101T000000Z-seq-1-89.gz")
			if err := os.WriteFile(corrupt, []byte("unreadable archive"), 0o644); err != nil {
				t.Fatal(err)
			}
			got := NewOrderOutcomeHealthyCheck(cfg, city).Run(nil)
			if got.Status != tc.status || !strings.Contains(strings.Join(got.Details, "\n"), tc.want) {
				t.Fatalf("result = %+v, want status %v and %q", got, tc.status, tc.want)
			}
		})
	}
}

func writeOutcomeArchive(t *testing.T, city string, last uint64, evts []events.Event, rotating bool) {
	t.Helper()
	base := fmt.Sprintf("events.jsonl.archive-20261201T120000Z-seq-%d-%d.gz", uint64(2), last)
	if rotating {
		base = fmt.Sprintf("events.jsonl.rotating-20261201T120000Z-seq-%d-%d", uint64(2), last)
	}
	f, err := os.Create(filepath.Join(city, ".gc", base))
	if err != nil {
		t.Fatal(err)
	}
	var w io.Writer = f
	var gz *gzip.Writer
	if !rotating {
		gz = gzip.NewWriter(f)
		w = gz
	}
	enc := json.NewEncoder(w)
	for _, e := range evts {
		if err := enc.Encode(e); err != nil {
			t.Fatal(err)
		}
	}
	if gz != nil {
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOrderOutcomeHealthyGraceAcrossDecidingSuccess(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, rotating := range []bool{false, true} {
		t.Run(fmt.Sprint("rotating=", rotating), func(t *testing.T) {
			city, cfg := orderFiringTestCity(t)
			writeOrderFiringTestOrderInDir(t, filepath.Join(city, "orders"), "bounded", "cooldown", "5m")
			writeOutcomeActive(t, city,
				outcomeEvent(10, "bounded", events.OrderCompleted, now.Add(-5*time.Minute), ""),
				outcomeEvent(11, "bounded", events.OrderFailed, now.Add(-4*time.Minute), "one"),
				outcomeEvent(12, "bounded", events.OrderFailed, now.Add(-3*time.Minute), "two"),
				outcomeEvent(13, "bounded", events.OrderFailed, now.Add(-2*time.Minute), "three"),
			)
			writeOutcomeArchive(t, city, 9, []events.Event{
				outcomeEvent(2, "noise", events.BeadCreated, now.Add(-time.Hour), ""),
				outcomeEvent(9, "gc", events.ControllerStarted, now.Add(-6*time.Minute), ""),
			}, rotating)
			if err := os.WriteFile(filepath.Join(city, ".gc", "events.jsonl.archive-20261101T000000Z-seq-1-1.gz"), []byte("corrupt"), 0o644); err != nil {
				t.Fatal(err)
			}
			got := NewOrderOutcomeHealthyCheck(cfg, city).Run(nil)
			if got.Status != StatusOK || !strings.Contains(strings.Join(got.Details, "\n"), "3 recent failure(s) within controller-start grace window") {
				t.Fatalf("result = %+v, want all three failures excused by older start", got)
			}
		})
	}
}

func TestOrderOutcomeHealthySuccessOneArchiveBack(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	city, cfg := orderFiringTestCity(t)
	writeOrderFiringTestOrderInDir(t, filepath.Join(city, "orders"), "daily", "cooldown", "24h")
	writeOutcomeActive(t, city, outcomeEvent(10, "other", events.OrderCompleted, now, ""))
	writeOutcomeArchive(t, city, 9, []events.Event{outcomeEvent(9, "daily", events.OrderCompleted, now.Add(-48*time.Hour), "")}, false)
	if err := os.WriteFile(filepath.Join(city, ".gc", "events.jsonl.archive-20261101T000000Z-seq-1-1.gz"), []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := NewOrderOutcomeHealthyCheck(cfg, city).Run(nil)
	if got.Status != StatusOK || !strings.Contains(strings.Join(got.Details, "\n"), "last run succeeded") {
		t.Fatalf("result = %+v", got)
	}
}

func writeOutcomeActive(t *testing.T, city string, evts ...events.Event) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(city, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(city, ".gc", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for _, e := range evts {
		if err := enc.Encode(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// The horizon uses the newest order outcome, even when startup follows it
// after a week without running. Neither wall time nor the startup time is its
// origin. The 24h floor retains failures delayed far beyond four 5m cadences.
func TestOrderOutcomeHealthyAnchorAndFloor(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, archive := range []bool{false, true} {
		t.Run(fmt.Sprint("old outcomes in archive=", archive), func(t *testing.T) {
			city, cfg := orderFiringTestCity(t)
			writeOrderFiringTestOrderInDir(t, filepath.Join(city, "orders"), "delayed", "cooldown", "5m")
			old := []events.Event{
				outcomeEvent(2, "noise", events.BeadCreated, now.Add(-26*time.Hour), ""),
				outcomeEvent(3, "delayed", events.OrderFailed, now.Add(-20*time.Hour), "first"),
				outcomeEvent(4, "delayed", events.OrderFailed, now.Add(-10*time.Hour), "second"),
				outcomeEvent(5, "delayed", events.OrderFailed, now, "third"),
			}
			// A few unrelated, long records put the first pre-stop event
			// in a separate backward batch from the old outcomes.
			startup := []events.Event{
				outcomeEvent(6, "noise", events.BeadCreated, now.Add(time.Hour), strings.Repeat("x", 90000)),
				outcomeEvent(7, "noise", events.BeadCreated, now.Add(2*time.Hour), strings.Repeat("x", 90000)),
				outcomeEvent(8, "noise", events.BeadCreated, now.Add(3*time.Hour), strings.Repeat("x", 90000)),
				outcomeEvent(10, "gc", events.ControllerStarted, now.Add(7*24*time.Hour), ""),
				outcomeEvent(11, "noise", events.BeadCreated, now.Add(7*24*time.Hour+time.Minute), ""),
			}
			if archive {
				writeOutcomeActive(t, city, startup...)
				writeOutcomeArchive(t, city, 5, old, false)
			} else {
				writeOutcomeActive(t, city, append(old, startup...)...)
			}
			if err := os.WriteFile(filepath.Join(city, ".gc", "events.jsonl.archive-20261101T000000Z-seq-1-1.gz"), []byte("corrupt"), 0o644); err != nil {
				t.Fatal(err)
			}
			got := NewOrderOutcomeHealthyCheck(cfg, city).Run(nil)
			if got.Status != StatusWarning || !strings.Contains(strings.Join(got.Details, "\n"), "at least 3 consecutive failures") {
				t.Fatalf("result = %+v", got)
			}
		})
	}
}

func TestOrderOutcomeHealthyMatchesFullRead(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	city, cfg := orderFiringTestCity(t)
	for _, name := range []string{"a", "b"} {
		writeOrderFiringTestOrderInDir(t, filepath.Join(city, "orders"), name, "cooldown", "5m")
	}
	writeOutcomeActive(t, city,
		outcomeEvent(10, "b", events.OrderFailed, now.Add(-30*time.Minute), "one"),
		outcomeEvent(11, "a", events.OrderFailed, now.Add(-20*time.Minute), "new"),
		outcomeEvent(12, "b", events.OrderFailed, now.Add(-15*time.Minute), "two"),
		outcomeEvent(13, "b", events.OrderFailed, now.Add(-11*time.Minute), "three"),
		outcomeEvent(14, "noise", events.BeadCreated, now, ""),
	)
	writeOutcomeArchive(t, city, 9, []events.Event{
		outcomeEvent(2, "noise", events.BeadCreated, now.Add(-2*time.Hour), ""),
		outcomeEvent(3, "gc", events.ControllerStarted, now.Add(-60*time.Minute), ""),
		outcomeEvent(4, "a", events.OrderCompleted, now.Add(-59*time.Minute), ""),
		outcomeEvent(5, "a", events.OrderFailed, now.Add(-58*time.Minute), "excused"),
		outcomeEvent(6, "b", events.OrderCompleted, now.Add(-50*time.Minute), ""),
		outcomeEvent(7, "a", events.OrderFailed, now.Add(-40*time.Minute), "old"),
	}, true)
	// A second archive and a rotating twin exercise sequence-window dedup.
	writeOutcomeArchive(t, city, 9, []events.Event{
		outcomeEvent(2, "noise", events.BeadCreated, now.Add(-2*time.Hour), ""),
		outcomeEvent(3, "gc", events.ControllerStarted, now.Add(-60*time.Minute), ""),
		outcomeEvent(4, "a", events.OrderCompleted, now.Add(-59*time.Minute), ""),
		outcomeEvent(5, "a", events.OrderFailed, now.Add(-58*time.Minute), "excused"),
		outcomeEvent(6, "b", events.OrderCompleted, now.Add(-50*time.Minute), ""),
		outcomeEvent(7, "a", events.OrderFailed, now.Add(-40*time.Minute), "old"),
	}, false)
	full, err := events.ReadFilteredWithInFlightContext(context.Background(), filepath.Join(city, ".gc", "events.jsonl"), events.Filter{Types: []string{events.OrderCompleted, events.OrderFailed, events.ControllerStarted}})
	if err != nil {
		t.Fatal(err)
	}
	var outcomes []events.Event
	var starts []time.Time
	for _, e := range full {
		if e.Type == events.ControllerStarted {
			starts = append(starts, e.Ts)
		} else {
			outcomes = append(outcomes, e)
		}
	}
	got := NewOrderOutcomeHealthyCheck(cfg, city).Run(nil)
	wantStatus := StatusOK
	for _, name := range []string{"a", "b"} {
		n, msg, saw, skipped := consecutiveOrderFailures(outcomes, name, starts, orderOutcomeStartGrace)
		status, detail := classifyOrderOutcome(orders.Order{Name: name}, n, orderOutcomeFailureThreshold, msg, saw, skipped)
		wantStatus = worseStatus(wantStatus, status)
		if !slices.Contains(got.Details, detail) {
			t.Fatalf("details = %v, missing full-read result %q", got.Details, detail)
		}
	}
	if got.Status != wantStatus {
		t.Fatalf("status = %v, full read = %v", got.Status, wantStatus)
	}
}

func TestOrderOutcomeHealthyNoOutcomesAnywhereIsBounded(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	city, cfg := orderFiringTestCity(t)
	writeOrderFiringTestOrderInDir(t, filepath.Join(city, "orders"), "never", "cooldown", "5m")
	var noise []events.Event
	for i := 0; i <= 5; i++ {
		noise = append(noise, outcomeEvent(uint64(90+i), "noise", events.BeadCreated,
			now.Add(time.Duration(i-5)*12*time.Hour), strings.Repeat("x", 90000)))
	}
	writeOutcomeActive(t, city, noise...)
	if err := os.WriteFile(filepath.Join(city, ".gc", "events.jsonl.archive-20261101T000000Z-seq-1-89.gz"), []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := NewOrderOutcomeHealthyCheck(cfg, city).Run(nil)
	if got.Status != StatusOK || !strings.Contains(strings.Join(got.Details, "\n"), "no outcomes since 2026-11-30T12:00:00Z") {
		t.Fatalf("result = %+v", got)
	}
}

func TestOrderOutcomeHealthyGracePastHorizon(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	city, cfg := orderFiringTestCity(t)
	writeOrderFiringTestOrderInDir(t, filepath.Join(city, "orders"), "bounded", "cooldown", "5m")
	writeOutcomeActive(t, city,
		outcomeEvent(10, "noise", events.BeadCreated, now.Add(-24*time.Hour-time.Minute), ""),
		outcomeEvent(11, "bounded", events.OrderFailed, now.Add(-24*time.Hour+5*time.Minute), "excused"),
		outcomeEvent(12, "other", events.OrderCompleted, now, ""),
	)
	writeOutcomeArchive(t, city, 9, []events.Event{
		outcomeEvent(2, "noise", events.BeadCreated, now.Add(-25*time.Hour), ""),
		outcomeEvent(9, "gc", events.ControllerStarted, now.Add(-24*time.Hour-3*time.Minute), ""),
	}, false)
	if err := os.WriteFile(filepath.Join(city, ".gc", "events.jsonl.archive-20261101T000000Z-seq-1-1.gz"), []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := NewOrderOutcomeHealthyCheck(cfg, city).Run(nil)
	if got.Status != StatusOK || !strings.Contains(strings.Join(got.Details, "\n"), "1 recent failure(s) within controller-start grace window") {
		t.Fatalf("result = %+v", got)
	}
}

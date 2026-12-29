package beads

// A ledger nearing the one-request full-scan bound is said so: the warning a
// full scan's bounded page raises (noteFullScanHeadroom) and the count
// `gc doctor` asks for (FullScanHeadroomOf).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	bdhttp "github.com/steveyegge/beads/backend/http"
)

// headroomLog captures a store's warnings.
func headroomLog(store *NativeDoltStore) *bytes.Buffer {
	var buf bytes.Buffer
	store.logger = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	return &buf
}

func headroomWarnings(buf *bytes.Buffer) int {
	return strings.Count(buf.String(), "one-request full-scan bound")
}

// TestFullScanHeadroomThresholdsDeriveFromTheBound: the near thresholds are 80%
// of the bound's rows and of the response cap, computed from them.
func TestFullScanHeadroomThresholdsDeriveFromTheBound(t *testing.T) {
	nearRows, bound := nativeListRemoteFullScanNearRows, nativeListRemoteFullScanOneReadLimit-1
	if nearRows != 6000 || nearRows*5 != bound*4 {
		t.Fatalf("near rows = %d, want 6000, 80%% of the %d-row bound", nearRows, bound)
	}
	nearBytes, responseCap := nativeListRemoteFullScanNearBytes, nativeListRemoteResponseCap
	if responseCap != 32<<20 || nearBytes != 26843545 {
		t.Fatalf("near bytes = %d, want 80%% of the %d-byte cap", nearBytes, responseCap)
	}
}

// TestFullScanHeadroomWarnsFromEightyPercentOfTheBound: a full scan whose
// ledger holds 80% of the bound's rows warns; one row fewer does not; a ledger
// past the bound warns that it is past, and reads every row by the walk all
// the same.
func TestFullScanHeadroomWarnsFromEightyPercentOfTheBound(t *testing.T) {
	full := nativeListRemoteFullScanOneReadLimit
	for _, tc := range []struct {
		name  string
		rows  int
		want  string
		limit []int
	}{
		{name: "one row under 80%", rows: nativeListRemoteFullScanNearRows - 1, limit: []int{full}},
		{name: "80% of the bound", rows: nativeListRemoteFullScanNearRows, want: "nears", limit: []int{full}},
		{name: "past the bound", rows: full + 1, want: "is past", limit: []int{full, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &recordingListReader{rows: ledgerRows(tc.rows)}
			store, _ := keyedRemoteStore(t, reader, ledgerKey(t, "near"))
			log := headroomLog(store)
			readFullScan(t, store, tc.rows, "the census")
			wantNewLimits(t, reader, 0, tc.limit, "the census")
			switch {
			case tc.want == "" && headroomWarnings(log) != 0:
				t.Fatalf("a ledger of %d rows warned:\n%s", tc.rows, log)
			case tc.want != "" && (headroomWarnings(log) != 1 || !strings.Contains(log.String(), "the ledger "+tc.want)):
				t.Fatalf("a ledger of %d rows logged %q, want one %q warning", tc.rows, log, tc.want)
			case tc.want != "" && !strings.Contains(log.String(), fmt.Sprintf("rows=%d", min(tc.rows, full))):
				t.Fatalf("the warning does not count the page's rows:\n%s", log)
			}
		})
	}
}

// TestFullScanHeadroomWarnsOnHeavyRows: a ledger far under the row bound whose
// rows are heavy enough to near the response cap warns too: its next growth
// may fail the one request at the cap rather than overflow it.
func TestFullScanHeadroomWarnsOnHeavyRows(t *testing.T) {
	rows := ledgerRows(420)
	heavy := strings.Repeat("d", 64<<10)
	for _, row := range rows {
		row.Description = heavy
	}
	reader := &recordingListReader{rows: rows}
	store, _ := keyedRemoteStore(t, reader, ledgerKey(t, "heavy"))
	log := headroomLog(store)
	readFullScan(t, store, len(rows), "the census of heavy rows")
	if headroomWarnings(log) != 1 || !strings.Contains(log.String(), "nears") || !strings.Contains(log.String(), "byte_cap=33554432") {
		t.Fatalf("420 rows of 64 KiB logged %q, want one near warning naming the byte cap", log)
	}
}

// TestFullScanHeadroomWarnsAtMostOncePerInterval: the headroom is measured, and
// warned about, at most once per interval per ledger, whichever store of it
// reads; the reads themselves are unchanged.
func TestFullScanHeadroomWarnsAtMostOncePerInterval(t *testing.T) {
	key := ledgerKey(t, "interval")
	reader := &recordingListReader{rows: ledgerRows(nativeListRemoteFullScanNearRows)}
	store, clk := keyedRemoteStore(t, reader, key)
	log := headroomLog(store)
	readFullScan(t, store, nativeListRemoteFullScanNearRows, "the first census")
	other, _ := clockedRemoteStore(reader)
	other.noteRemoteLedger(key)
	other.logger = store.logger
	readFullScan(t, other, nativeListRemoteFullScanNearRows, "the next census, on a fresh store")
	clk.advance(nativeListRemoteFullScanNearInterval - time.Second)
	readFullScan(t, store, nativeListRemoteFullScanNearRows, "a census inside the interval")
	if n := headroomWarnings(log); n != 1 {
		t.Fatalf("three censuses inside one interval warned %d times, want once:\n%s", n, log)
	}
	clk.advance(time.Second)
	readFullScan(t, store, nativeListRemoteFullScanNearRows, "a census after the interval")
	if n := headroomWarnings(log); n != 2 {
		t.Fatalf("a census after the interval left %d warnings, want a second one:\n%s", n, log)
	}
	wantNewLimits(t, reader, 0, slicesRepeat(nativeListRemoteFullScanOneReadLimit, 4), "every census")
}

func slicesRepeat(v, n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = v
	}
	return out
}

// TestFullScanHeadroomIsTheFullScansAlone: the raw-open listing, and a plain
// List of a full scan's query, measure nothing.
func TestFullScanHeadroomIsTheFullScansAlone(t *testing.T) {
	reader := &recordingListReader{rows: openRows(nativeListRemoteOneReadLimit - 1)}
	store, _ := keyedRemoteStore(t, reader, ledgerKey(t, "open"))
	log := headroomLog(store)
	readAll(t, store, nativeListRemoteOneReadLimit-1, "the raw-open listing")
	if _, err := store.List(ListQuery{IncludeClosed: true, TierMode: TierBoth, AllowScan: true}); err != nil {
		t.Fatalf("a plain List: %v", err)
	}
	if headroomWarnings(log) != 0 {
		t.Fatalf("a raw-open listing at its bound, or a plain List, warned:\n%s", log)
	}
}

// countingV0 wraps a fakeV0 with the count operation: the handshake also
// advertises issues.count (unless withoutCount), and GET
// /v0/beads/issues:count answers with total.
type countingV0 struct {
	*fakeV0
	total        int
	withoutCount bool

	mu     sync.Mutex
	counts []url.Values
}

func (c *countingV0) intercept(w http.ResponseWriter, r *http.Request) bool {
	switch r.URL.Path {
	case "/v0/beads/context":
		caps := []string{"issues.list", "issues.get", "ready.list", "issues.list.sort"}
		if !c.withoutCount {
			caps = append(caps, "issues.count")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"api_version": "v0", "backend": "dolt", "bd_version": "1.5.0",
			"capabilities": caps, "database": "beads", "dolt_mode": "server",
			"project_id": "proj-fake", "schema_version": 7,
		})
		return true
	case "/v0/beads/issues:count":
		c.mu.Lock()
		c.counts = append(c.counts, r.URL.Query())
		c.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"total": c.total})
		return true
	}
	return false
}

func (c *countingV0) sentCounts() []url.Values {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]url.Values(nil), c.counts...)
}

// TestFullScanHeadroomOfCountsTheWholeLedger: FullScanHeadroomOf asks a
// library-extension store's server for one count of every row a full scan
// reads (include_ephemeral, and no other filter) and reports it against the
// bound. A store that is not a library extension is not bounded and sends
// nothing; a server that does not count is refused before anything is sent.
func TestFullScanHeadroomOfCountsTheWholeLedger(t *testing.T) {
	t.Run("a library-extension store", func(t *testing.T) {
		c := &countingV0{fakeV0: &fakeV0{advertise: true}, total: 6123}
		c.fakeV0.intercept = c.intercept
		store := openFakeV0Store(t, c.fakeV0, true)
		h, ok, err := FullScanHeadroomOf(context.Background(), store)
		if err != nil || !ok {
			t.Fatalf("FullScanHeadroomOf = %+v, %v, %v; want a count", h, ok, err)
		}
		if h != (FullScanHeadroom{Rows: 6123, Bound: 7500, NearRows: 6000}) || !h.Near() || h.Past() {
			t.Fatalf("headroom = %+v (near %v, past %v), want 6123 rows near the 7500-row bound", h, h.Near(), h.Past())
		}
		counts := c.sentCounts()
		if len(counts) != 1 || counts[0].Encode() != "include_ephemeral=true" {
			t.Fatalf("counts sent %v, want one count of every row: include_ephemeral=true and nothing else", counts)
		}
		if listings := c.sentListings(); len(listings) != 0 {
			t.Fatalf("FullScanHeadroomOf listed %v, want the count alone", listings)
		}
	})
	t.Run("a store that is not a library extension", func(t *testing.T) {
		c := &countingV0{fakeV0: &fakeV0{advertise: true}, total: 9}
		c.fakeV0.intercept = c.intercept
		store := openFakeV0Store(t, c.fakeV0, false)
		if h, ok, err := FullScanHeadroomOf(context.Background(), store); ok || err != nil {
			t.Fatalf("FullScanHeadroomOf = %+v, %v, %v; want not bounded", h, ok, err)
		}
		if counts := c.sentCounts(); len(counts) != 0 {
			t.Fatalf("a store that is not bounded sent counts %v", counts)
		}
		if h, ok, err := FullScanHeadroomOf(context.Background(), NewMemStore()); ok || err != nil {
			t.Fatalf("FullScanHeadroomOf(MemStore) = %+v, %v, %v; want not bounded", h, ok, err)
		}
	})
	t.Run("a server that does not count", func(t *testing.T) {
		c := &countingV0{fakeV0: &fakeV0{advertise: true}, withoutCount: true}
		c.fakeV0.intercept = c.intercept
		store := openFakeV0Store(t, c.fakeV0, true)
		store.readRetryBudgetOverride = 100 * time.Millisecond
		_, ok, err := FullScanHeadroomOf(context.Background(), store)
		if !ok || err == nil || !errors.Is(err, bdhttp.ErrCapabilityAbsent) {
			t.Fatalf("FullScanHeadroomOf against a server without issues.count = %v, %v; want its capability refusal", ok, err)
		}
		if counts := c.sentCounts(); len(counts) != 0 {
			t.Fatalf("a refused count was sent anyway: %v", counts)
		}
	})
}

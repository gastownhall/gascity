//go:build integration

package boxchannel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
)

// The M-hol driver measures how long one control frame waits at the single
// writer of a real TLS websocket connection (loopback) while bulk chunks are
// queued behind it: unloaded (no bulk), saturated (a producer keeps the bulk
// queue full and the peer reads promptly) and throttled_reader (the peer reads
// slowly, so every physical write is slow).
//
// What this test GATES is a count, never a clock: a control frame is written
// after at most one bulk chunk, in every case. The latencies are RECORDED, as
// N raw samples per case, to $TEST_UNDECLARED_OUTPUTS_DIR/mhol-raw.json for the
// local driver (contrib/k8s/kind/channel_mhol.sh), which turns them into the
// recorded verdict; a shared executor's wall clock is not a verdict.
//
// N is an input: GC_MHOL_SAMPLES unset runs 20 per case (CI), and the local
// driver sets 200 on its own command line. The count gate applies to every
// sample at either size, and mhol-raw.json records the count actually run.

const (
	mholSamplesEnv   = "GC_MHOL_SAMPLES"
	mholSamplesCI    = 20
	mholBulkDepth    = 16
	mholControlGap   = 2 * time.Millisecond
	mholThrottleRead = 100 * time.Microsecond
)

// mholSampleCount is the per-case sample count: mholSamplesCI when the
// variable is unset, otherwise the value, which must be a positive whole
// number. A set value that is not one is an error, never replaced by a default.
func mholSampleCount(raw string, set bool) (int, error) {
	if !set {
		return mholSamplesCI, nil
	}
	if raw == "" || strings.Trim(raw, "0123456789") != "" {
		return 0, fmt.Errorf("%s=%q: want a positive whole number", mholSamplesEnv, raw)
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s=%q: want a positive whole number", mholSamplesEnv, raw)
	}
	return n, nil
}

type mholCase struct {
	Samples []float64 `json:"samples_ms"`
	Load1   float64   `json:"load1"`
	Nproc   int       `json:"nproc"`
	// BulkFrames is the number of bulk chunks the writer wrote in the case.
	BulkFrames int64 `json:"bulk_frames"`
	// MaxBulkBeforeControl is the most bulk chunks written between a control
	// frame's enqueue and its own write: the counted writer-priority bound.
	MaxBulkBeforeControl int64 `json:"max_bulk_before_control"`
}

func mholLoad1(t *testing.T) float64 {
	t.Helper()
	body, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		t.Logf("load1 unreadable: %v", err)
		return -1
	}
	field, _, _ := strings.Cut(string(body), " ")
	load, err := strconv.ParseFloat(field, 64)
	if err != nil {
		t.Logf("load1 %q unreadable: %v", field, err)
		return -1
	}
	return load
}

// mholRig is one TLS websocket loopback pair: the server end owns a
// frameWriter exactly as the hub and the box do.
type mholRig struct {
	writer *frameWriter
	client *websocket.Conn
	// bulk and written are updated by the writer's physical writes.
	bulk    atomic.Int64
	written chan int64
	stop    context.CancelFunc
}

func newMholRig(t *testing.T) *mholRig {
	t.Helper()
	rig := &mholRig{written: make(chan int64, 1024)}
	ctx, cancel := context.WithCancel(t.Context())
	rig.stop = cancel
	upgrader := websocket.Upgrader{Subprotocols: []string{subprotocol}}
	ready := make(chan struct{})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrading the loopback websocket: %v", err)
			return
		}
		writer := newConnectionWriter(conn)
		physical := writer.write
		writer.write = func(binary bool, data []byte) error {
			if binary {
				rig.bulk.Add(1)
			} else {
				rig.written <- rig.bulk.Load()
			}
			return physical(binary, data)
		}
		rig.writer = writer
		close(ready)
		go func() { _ = writer.pump(ctx) }()
		<-ctx.Done()
		_ = conn.Close()
	}))
	server.StartTLS()
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	dialer := websocket.Dialer{
		TLSClientConfig:  &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS13},
		Subprotocols:     []string{subprotocol},
		HandshakeTimeout: testutil.GoroutineRaceTimeout,
	}
	url := "wss" + strings.TrimPrefix(server.URL, "https")
	client, response, err := dialer.DialContext(ctx, url, nil)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		server.Close()
		t.Fatalf("dialing the real-TLS loopback websocket: %v", err)
	}
	if _, ok := client.NetConn().(*tls.Conn); !ok {
		t.Fatal("the loopback websocket is not TLS")
	}
	rig.client = client
	<-ready
	t.Cleanup(func() {
		cancel()
		_ = client.Close()
		server.Close()
	})
	return rig
}

// produceBulk keeps the writer's bulk queue at mholBulkDepth chunks until ctx
// ends.
func (r *mholRig) produceBulk(ctx context.Context, wg *sync.WaitGroup) {
	payload := make([]byte, maxChunkPayload)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ctx.Err() == nil {
			r.writer.mu.Lock()
			depth := len(r.writer.chunks[1])
			r.writer.mu.Unlock()
			if depth >= mholBulkDepth {
				time.Sleep(50 * time.Microsecond)
				continue
			}
			if err := r.writer.queueChunk(1, payload); err != nil {
				return
			}
		}
	}()
}

// measure sends n control frames, one at a time, and records each
// one's enqueue-to-receipt latency.
func (r *mholRig) measure(t *testing.T, name string, n int, saturated bool, readDelay time.Duration) mholCase {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	received := make(chan time.Time, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			kind, _, err := r.client.ReadMessage()
			if err != nil {
				return
			}
			if kind == websocket.TextMessage {
				received <- time.Now()
			} else if readDelay > 0 {
				time.Sleep(readDelay)
			}
		}
	}()
	startBulk := r.bulk.Load()
	if saturated {
		r.produceBulk(ctx, &wg)
		// Let the bulk queue and the socket buffers fill before sampling.
		deadline := time.Now().Add(testutil.GoroutineRaceTimeout)
		for r.bulk.Load()-startBulk < mholBulkDepth && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
	}
	out := mholCase{Nproc: runtime.NumCPU()}
	for len(out.Samples) < n {
		// The bulk count is read under the writer's own lock as the control
		// frame is queued, so the count is exact: at most the one chunk the
		// pump had already selected is counted after it.
		r.writer.mu.Lock()
		before := r.bulk.Load()
		sent := time.Now()
		r.writer.control = append(r.writer.control, []byte(`{"mhol":true}`))
		r.writer.mu.Unlock()
		r.writer.signal()
		select {
		case at := <-received:
			out.Samples = append(out.Samples, float64(at.Sub(sent))/float64(time.Millisecond))
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Fatalf("%s: control frame %d never reached the peer", name, len(out.Samples))
		}
		select {
		case written := <-r.written:
			if gap := written - before; gap > out.MaxBulkBeforeControl {
				out.MaxBulkBeforeControl = gap
			}
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Fatalf("%s: the writer reported no control write", name)
		}
		time.Sleep(mholControlGap)
	}
	out.Load1 = mholLoad1(t)
	out.BulkFrames = r.bulk.Load() - startBulk
	cancel()
	// Stop reading: closing the client ends the reader goroutine; the rig is
	// single-use per case, so the caller closes it.
	_ = r.client.Close()
	wg.Wait()
	return out
}

func TestMholSampleCountIsAnInputAndABadValueFails(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		set  bool
		want int
		bad  bool
	}{
		{name: "unset is the CI size", want: mholSamplesCI},
		{name: "200 from the local driver", raw: "200", set: true, want: 200},
		{name: "10", raw: "10", set: true, want: 10},
		{name: "zero", raw: "0", set: true, bad: true},
		{name: "negative", raw: "-5", set: true, bad: true},
		{name: "not a number", raw: "many", set: true, bad: true},
		{name: "fractional", raw: "20.5", set: true, bad: true},
		{name: "set but empty", raw: "", set: true, bad: true},
		{name: "padded", raw: " 20", set: true, bad: true},
		{name: "plus sign", raw: "+20", set: true, bad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := mholSampleCount(tc.raw, tc.set)
			if tc.bad {
				if err == nil {
					t.Fatalf("mholSampleCount(%q) = %d, want an error", tc.raw, got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("mholSampleCount(%q, set=%v) = %d, %v; want %d", tc.raw, tc.set, got, err, tc.want)
			}
		})
	}
}

func TestMholControlFramesWaitAtMostOneCountedChunkOverRealTLS(t *testing.T) {
	raw, set := os.LookupEnv(mholSamplesEnv)
	n, err := mholSampleCount(raw, set)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name      string
		saturated bool
		delay     time.Duration
	}{
		{"unloaded", false, 0},
		{"saturated", true, 0},
		{"throttled_reader", true, mholThrottleRead},
	}
	record := map[string]mholCase{}
	for _, tc := range cases {
		rig := newMholRig(t)
		got := rig.measure(t, tc.name, n, tc.saturated, tc.delay)
		rig.stop()
		if len(got.Samples) != n {
			t.Fatalf("%s: %d samples, want %d", tc.name, len(got.Samples), n)
		}
		if got.MaxBulkBeforeControl > 1 {
			t.Errorf("%s: a control frame waited behind %d bulk chunks, want at most 1", tc.name, got.MaxBulkBeforeControl)
		}
		if tc.saturated && got.BulkFrames < mholBulkDepth {
			t.Errorf("%s: only %d bulk chunks were written, so the writer was never saturated", tc.name, got.BulkFrames)
		}
		if !tc.saturated && got.BulkFrames != 0 {
			t.Errorf("%s: %d bulk chunks written in the unloaded case", tc.name, got.BulkFrames)
		}
		sorted := append([]float64(nil), got.Samples...)
		slices.Sort(sorted)
		t.Logf("%s: n=%d p50=%.3fms p95=%.3fms max=%.3fms bulk=%d max_bulk_before_control=%d load1=%.2f nproc=%d",
			tc.name, len(sorted), sorted[len(sorted)/2], sorted[len(sorted)*95/100], sorted[len(sorted)-1],
			got.BulkFrames, got.MaxBulkBeforeControl, got.Load1, got.Nproc)
		record[tc.name] = got
	}
	dir := os.Getenv("TEST_UNDECLARED_OUTPUTS_DIR")
	if dir == "" {
		return
	}
	body, err := json.MarshalIndent(map[string]any{"samples_per_case": n, "cases": record}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mhol-raw.json"), body, 0o644); err != nil {
		t.Fatalf("recording the raw M-hol samples: %v", err)
	}
}

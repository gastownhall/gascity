//go:build integration

package beads

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil/bdserve"
	bdhttp "github.com/steveyegge/beads/backend/http"
)

// The full scan's one request against a REAL bd serve over a real Dolt
// sql-server (native_list_remote_one_read.go). The unit tests pin the plan and
// the fallbacks against an oracle; this proves the server answers the bounded
// sorted request with exactly the rows, and the order, the 200-row walk
// answers, for the census's and the cache's scan alike, over a ledger that
// holds every kind of row the scan must keep: open, in progress, blocked,
// deferred and closed rows, pinned rows, wisps, no-history rows, gates,
// infrastructure-typed rows and templates, with parents, blockers, labels and
// metadata, and many rows sharing a priority and a creation instant, so the
// order rests on the id tie-break. A recording proxy in front of bd serve
// counts the wire requests and can hide capabilities (issues.list.sort,
// issues.list.filters) from the handshake.

// fullScanLedgerRows is the seeded ledger's size: three 200-row walk pages.
const fullScanLedgerRows = 520

// fullScanSeedJSONL renders the seeded ledger as `bd import` lines.
func fullScanSeedJSONL() []byte {
	var b bytes.Buffer
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	types := []string{"task", "bug", "gate", "message", "session", "molecule", "step", "agent"}
	statuses := []string{"open", "closed", "in_progress", "closed", "blocked", "deferred", "closed", "open"}
	for i := 0; i < fullScanLedgerRows; i++ {
		row := map[string]any{
			"id":         fmt.Sprintf("gc-fs%04d", i),
			"title":      fmt.Sprintf("full-scan row %d", i),
			"issue_type": types[i%len(types)],
			"status":     statuses[i%len(statuses)],
			"priority":   i % 3,
			// Seven creation instants for 520 rows: the default order's
			// (priority, created_at) ties are broken by id alone.
			"created_at": base.Add(time.Duration(i%7) * time.Minute).Format(time.RFC3339),
			"updated_at": base.Add(time.Hour).Format(time.RFC3339),
		}
		if i%5 == 0 {
			row["description"] = strings.Repeat("a description long enough to matter on the wire. ", 1+i%9)
		}
		switch {
		case i%41 == 0:
			row["status"], row["pinned"] = "pinned", true
		case i%29 == 0:
			row["is_template"] = true
		case i%11 == 0:
			row["ephemeral"] = true
		case i%13 == 0:
			row["no_history"] = true
		}
		if row["status"] == "closed" {
			row["closed_at"] = base.Add(2 * time.Hour).Format(time.RFC3339)
			row["close_reason"] = fmt.Sprintf("closed by the fixture, reason %d", i)
		}
		if i%4 == 0 {
			row["labels"] = []string{"fs:even", fmt.Sprintf("fs:group-%d", i%3)}
		}
		if i%6 == 0 {
			row["metadata"] = map[string]any{"gc.fixture": strconv.Itoa(i)}
		}
		if i > 0 && i%17 == 0 {
			row["dependencies"] = []map[string]any{{
				"issue_id": row["id"], "depends_on_id": fmt.Sprintf("gc-fs%04d", i-1), "type": "blocks",
				"created_at": base.Format(time.RFC3339), "created_by": "fixture",
			}}
		}
		if i > 1 && i%19 == 0 {
			row["dependencies"] = []map[string]any{{
				"issue_id": row["id"], "depends_on_id": "gc-fs0001", "type": "parent-child",
				"created_at": base.Format(time.RFC3339), "created_by": "fixture",
			}}
		}
		line, err := json.Marshal(row)
		if err != nil {
			panic(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// fullScanServer is a bd serve over the seeded ledger behind a recording
// proxy.
type fullScanServer struct {
	proxyURL *url.URL

	mu       sync.Mutex
	listings []url.Values
	hidden   []string
}

func (fx *fullScanServer) sentListings() []url.Values {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	return slices.Clone(fx.listings)
}

// hideCapabilities hides caps from every handshake the proxy answers from now
// on, and none when caps is empty. A store opened after it reads them as
// unserved.
func (fx *fullScanServer) hideCapabilities(caps ...string) {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	fx.hidden = slices.Clone(caps)
}

func startFullScanServer(t *testing.T) *fullScanServer {
	t.Helper()
	bd := requireDelegatedAuthBd(t)
	doltPort := startTestDoltServer(t)
	root := privateTempDir(t)
	workspace := filepath.Join(root, "served")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	env := delegatedAuthBdEnv(privateTempDir(t), filepath.Join(workspace, ".beads"))
	run := func(args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), delegatedAuthCommandTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, bd, args...)
		cmd.Dir, cmd.Env = workspace, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("bd %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "--prefix", "gc", "--quiet", "--skip-agents", "--skip-hooks", "--server", "--server-host", "127.0.0.1", "--server-port", strconv.Itoa(doltPort))
	run("config", "set", "types.custom", strings.Join(RequiredCustomTypes, ","))
	seed := filepath.Join(root, "seed.jsonl")
	if err := os.WriteFile(seed, fullScanSeedJSONL(), 0o600); err != nil {
		t.Fatal(err)
	}
	run("import", seed)

	// bd serve on a server-mode workspace starts a proxy child that outlives
	// it; registered before it starts, as startDelegatedAuthResourceServer
	// does. The port is picked, released and then handed to bd serve, so a
	// bind failure retries on a new port.
	bdserve.StopProxyChildrenAtCleanup(t, filepath.Join(workspace, ".beads", "dolt"), root)
	var hostPort string
	const attempts = 5
	for attempt := 1; ; attempt++ {
		port, err := pickUnreservedTestDoltPort()
		if err != nil {
			t.Fatal(err)
		}
		hostPort = "127.0.0.1:" + strconv.Itoa(port)
		stderr, listening := fullScanStartServe(t, bd, workspace, env, hostPort)
		if listening {
			break
		}
		if attempt == attempts || !strings.Contains(stderr, "address already in use") {
			t.Fatalf("bd serve exited before it listened on %s (attempt %d):\n%s", hostPort, attempt, stderr)
		}
	}

	upstream, err := url.Parse("http://" + hostPort)
	if err != nil {
		t.Fatal(err)
	}
	srv := &fullScanServer{}
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(upstream)
		r.Out.Host = upstream.Host
		if r.In.URL.Path == "/v0/beads/issues" {
			srv.mu.Lock()
			srv.listings = append(srv.listings, r.In.URL.Query())
			srv.mu.Unlock()
		}
	}}
	proxy.ModifyResponse = func(resp *http.Response) error {
		srv.mu.Lock()
		hidden := srv.hidden
		srv.mu.Unlock()
		if len(hidden) == 0 || resp.Request.URL.Path != "/v0/beads/context" || resp.StatusCode != http.StatusOK {
			return nil
		}
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		_ = resp.Body.Close()
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			return err
		}
		caps, _ := body["capabilities"].([]any)
		kept := caps[:0]
		for _, c := range caps {
			if name, _ := c.(string); !slices.Contains(hidden, name) {
				kept = append(kept, c)
			}
		}
		body["capabilities"] = kept
		out, err := json.Marshal(body)
		if err != nil {
			return err
		}
		resp.Body = io.NopCloser(bytes.NewReader(out))
		resp.ContentLength = int64(len(out))
		resp.Header.Set("Content-Length", strconv.Itoa(len(out)))
		return nil
	}
	front := httptest.NewServer(proxy)
	t.Cleanup(front.Close)
	srv.proxyURL, err = url.Parse(front.URL)
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

// fullScanStartServe starts a loopback bd serve with no token file (the
// loopback trust posture) and waits for /healthz, as startServe does.
func fullScanStartServe(t *testing.T, bd, workspace string, env []string, hostPort string) (string, bool) {
	t.Helper()
	serve := exec.Command(bd, "serve", "--addr", hostPort)
	serve.Dir, serve.Env = workspace, env
	stdout, err := serve.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := &lockedBuffer{}
	serve.Stderr = stderr
	if err := serve.Start(); err != nil {
		t.Fatalf("start bd serve: %v", err)
	}
	exited := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, stdout)
		_ = serve.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = serve.Process.Kill()
		<-exited
	})
	deadline := time.Now().Add(60 * time.Second)
	for {
		resp, err := delegatedAuthPollClient.Get("http://" + hostPort + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return "", true
			}
		}
		select {
		case <-exited:
			return stderr.String(), false
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("bd serve never answered /healthz on %s:\n%s", hostPort, stderr.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// open opens a fresh library-extension store over the proxy, as the census
// does for every census, reading the remote ledger key.
func (fx *fullScanServer) open(t *testing.T, key string) *NativeDoltStore {
	t.Helper()
	storage, err := bdhttp.Open(context.Background(), bdhttp.Target{BaseURL: fx.proxyURL}, bdhttp.Options{})
	if err != nil {
		t.Fatalf("bdhttp.Open: %v", err)
	}
	t.Cleanup(func() { _ = storage.Close() })
	reopen := WithNativeReopen(func(ctx context.Context) (NativeStorage, error) {
		return bdhttp.Open(ctx, bdhttp.Target{BaseURL: fx.proxyURL}, bdhttp.Options{})
	})
	store := newNativeDoltStoreForTest(storage, reopen)
	store.markLibraryExtensionStore()
	store.noteRemoteLedger(key)
	return store
}

// fullScanRead is one full scan and the listing requests it sent.
type fullScanRead struct {
	beads    []Bead
	listings []url.Values
}

func (fx *fullScanServer) read(t *testing.T, store *NativeDoltStore, query ListQuery) fullScanRead {
	t.Helper()
	before := len(fx.sentListings())
	got, err := ListFullScan(store, query)
	if err != nil {
		t.Fatalf("ListFullScan(%+v): %v", query, err)
	}
	return fullScanRead{beads: got, listings: fx.sentListings()[before:]}
}

func fullScanOneRequestQuery(limit int) string {
	return "all=true&include_ephemeral=true&include_gates=true&include_infra=true&include_templates=true&limit=" + strconv.Itoa(limit) + "&sort=priority"
}

// requireSameAnswer fails unless got is want bead for bead, every field, in
// the same order.
func requireSameAnswer(t *testing.T, what string, got, want []Bead) {
	t.Helper()
	if !slices.Equal(beadIDsInOrder(got), beadIDsInOrder(want)) {
		t.Fatalf("%s: the one-request answer's rows or order differ from the walk's:\n got  %v\n want %v", what, head(beadIDsInOrder(got)), head(beadIDsInOrder(want)))
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("%s: row %d (%s) differs from the walk's:\n got  %+v\n want %+v", what, i, want[i].ID, got[i], want[i])
		}
	}
}

// requireEveryKind fails unless the census's answer holds every kind of row
// the fixture seeded, so the comparison covers each of them.
func requireEveryKind(t *testing.T, census []Bead) {
	t.Helper()
	kinds := map[string]int{}
	for _, b := range census {
		switch b.Status {
		case "closed":
			kinds["closed"]++
		case "in_progress":
			kinds["in_progress"]++
		default:
			kinds["open"]++
		}
		if b.Ephemeral {
			kinds["wisp"]++
		}
		if b.NoHistory {
			kinds["no_history"]++
		}
		if b.Type == "gate" {
			kinds["gate"]++
		}
		if b.Type == "message" || b.Type == "agent" {
			kinds["infra"]++
		}
		if b.ParentID != "" {
			kinds["child"]++
		}
		if len(b.Labels) > 0 {
			kinds["labeled"]++
		}
		if len(b.Metadata) > 0 {
			kinds["metadata"]++
		}
	}
	for _, kind := range []string{"closed", "in_progress", "open", "wisp", "no_history", "gate", "infra", "child", "labeled", "metadata"} {
		if kinds[kind] == 0 {
			t.Fatalf("the census holds no %s row (%v): the fixture does not cover it", kind, kinds)
		}
	}
	if len(census) != fullScanLedgerRows {
		t.Fatalf("the census holds %d rows, want the whole seeded ledger's %d (pinned and template rows included)", len(census), fullScanLedgerRows)
	}
}

func TestFullScanOneReadAgainstRealBdServe(t *testing.T) {
	fx := startFullScanServer(t)
	census := ListQuery{IncludeClosed: true, TierMode: TierBoth, AllowScan: true}
	walkPages := (fullScanLedgerRows + 199) / 200
	key := func(t *testing.T) string {
		k := "real-bd#" + t.Name()
		t.Cleanup(func() { nativeListRemoteFullScanStates.Delete(k) })
		return k
	}

	// The cache's scan asks the server to leave closed rows out
	// (native_list_remote_active_scan.go); the census reads them all.
	wantOne := map[string]string{
		"census":     fullScanOneRequestQuery(nativeListRemoteFullScanOneReadLimit),
		"cache scan": "all=true&exclude_status=closed&include_ephemeral=true&include_gates=true&include_infra=true&include_templates=true&limit=" + strconv.Itoa(nativeListRemoteActiveScanOneReadLimit) + "&sort=priority",
	}
	for name, query := range map[string]ListQuery{"census": census, "cache scan": cacheFullScanQuery()} {
		t.Run(name+": one request answers what the walk answers", func(t *testing.T) {
			k := key(t)
			one := fx.read(t, fx.open(t, k), query)
			if len(one.listings) != 1 || one.listings[0].Encode() != wantOne[name] {
				t.Fatalf("the full scan sent %v, want the one request %s", one.listings, wantOne[name])
			}
			t.Setenv(RemoteListOneReadEnv, "off")
			walk := fx.read(t, fx.open(t, k), query)
			if len(walk.listings) != walkPages {
				t.Fatalf("with the kill switch off the full scan sent %d listings, want the %d-page walk", len(walk.listings), walkPages)
			}
			assertFullScanWalk(t, walk.listings)
			if name == "census" {
				requireEveryKind(t, walk.beads)
			} else if len(walk.beads) == 0 || len(walk.beads) >= fullScanLedgerRows {
				t.Fatalf("the cache's scan returned %d rows, want the ledger's rows that are not closed", len(walk.beads))
			}
			requireSameAnswer(t, name, one.beads, walk.beads)
		})
	}

	t.Run("a ledger past the bound walks in the same call, then for the cool-down", func(t *testing.T) {
		k := key(t)
		t.Setenv(RemoteListOneReadEnv, "off")
		want := fx.read(t, fx.open(t, k), census).beads
		t.Setenv(RemoteListOneReadEnv, "")

		const bound = 101 // the seeded ledger holds 520 rows
		first := fx.open(t, k)
		first.fullScanOneReadLimitOverride = bound
		over := fx.read(t, first, census)
		if len(over.listings) != 1+walkPages || over.listings[0].Encode() != fullScanOneRequestQuery(bound) {
			t.Fatalf("the overflowing census sent %v, want the bounded request and then the %d-page walk", over.listings, walkPages)
		}
		assertFullScanWalk(t, over.listings[1:])
		requireSameAnswer(t, "the overflowing census", over.beads, want)

		// The next census opens a fresh store of the same ledger and walks
		// with no bounded attempt.
		next := fx.open(t, k)
		next.fullScanOneReadLimitOverride = bound
		cooled := fx.read(t, next, census)
		if len(cooled.listings) != walkPages {
			t.Fatalf("the next census sent %d listings, want the %d-page walk and no bounded attempt", len(cooled.listings), walkPages)
		}
		assertFullScanWalk(t, cooled.listings)
		requireSameAnswer(t, "the census inside the cool-down", cooled.beads, want)
	})

	t.Run("a server without issues.list.sort", func(t *testing.T) {
		k := key(t)
		t.Setenv(RemoteListOneReadEnv, "off")
		want := fx.read(t, fx.open(t, k), census).beads
		t.Setenv(RemoteListOneReadEnv, "")
		fx.hideCapabilities("issues.list.sort")
		t.Cleanup(func() { fx.hideCapabilities() })

		// The bounded request is answered by the client's own walk: the same
		// pages as today, and the same rows.
		got := fx.read(t, fx.open(t, k), census)
		if len(got.listings) != walkPages {
			t.Fatalf("against a server without issues.list.sort the census sent %d listings, want today's %d-page walk", len(got.listings), walkPages)
		}
		assertFullScanWalk(t, got.listings)
		requireSameAnswer(t, "the census without issues.list.sort", got.beads, want)

		// Past the bound, that walk's page is cut and marked as having more:
		// it is never answered from, and the census walks again.
		over := fx.open(t, key(t))
		over.fullScanOneReadLimitOverride = 101
		twice := fx.read(t, over, census)
		if len(twice.listings) != 2*walkPages {
			t.Fatalf("an over-bound census without issues.list.sort sent %d listings, want two %d-page walks", len(twice.listings), walkPages)
		}
		assertFullScanWalk(t, twice.listings[:walkPages])
		assertFullScanWalk(t, twice.listings[walkPages:])
		requireSameAnswer(t, "the over-bound census without issues.list.sort", twice.beads, want)
	})

	t.Run("a server without issues.list.filters", func(t *testing.T) {
		k := key(t)
		t.Cleanup(func() { nativeListRemoteFullScanStates.Delete(k + "#active") })
		t.Setenv(RemoteListOneReadEnv, "off")
		want := fx.read(t, fx.open(t, k), cacheFullScanQuery()).beads
		t.Setenv(RemoteListOneReadEnv, "")
		fx.hideCapabilities("issues.list.filters")
		t.Cleanup(func() { fx.hideCapabilities() })

		// The client refuses the excluding request before it is sent; the
		// store sends the whole-ledger one request at once, then and for every
		// scan after, and gc's own filter answers the same rows.
		store := fx.open(t, k)
		for _, when := range []string{"the first cache scan", "the next cache scan"} {
			got := fx.read(t, store, cacheFullScanQuery())
			if len(got.listings) != 1 || got.listings[0].Encode() != fullScanOneRequestQuery(nativeListRemoteFullScanOneReadLimit) {
				t.Fatalf("%s against a server without issues.list.filters sent %v, want the whole-ledger one request alone", when, got.listings)
			}
			requireSameAnswer(t, when+" without issues.list.filters", got.beads, want)
		}
		if !store.closedExclusionOff.Load() {
			t.Fatal("the refused exclusion did not latch off")
		}
	})
}

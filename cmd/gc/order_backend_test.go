package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/orders"
)

// orderBackendTestCity is a city whose city-scope metadata names backend, or
// that has no metadata at all when metadata is empty.
func orderBackendTestCity(t *testing.T, metadata string) string {
	t.Helper()
	t.Setenv("GC_BEADS_BACKEND", "")
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"t\"\n"), 0o644); err != nil { //nolint:gosec // fixture config
		t.Fatal(err)
	}
	if metadata != "" {
		writeScopeBeadsMetadata(t, cityPath, metadata)
	}
	return cityPath
}

func TestOrderScopeBackendClassifiesScopes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		metadata string
		want     string
	}{
		{"http", `{"database":"beads","backend":"http"}`, "http"},
		{"dolt", `{"database":"dolt","backend":"dolt","dolt_database":"hq"}`, "dolt"},
		{"dolt by default", `{"database":"dolt","dolt_database":"hq"}`, "dolt"},
		{"doltlite backend", `{"database":"doltlite","backend":"doltlite"}`, "doltlite"},
		{"doltlite database", `{"database":"doltlite","dolt_database":"hq"}`, "doltlite"},
		{"postgres binding", `{"backend":"postgres","storage_endpoint":"postgres://db","storage_database":"hq"}`, "postgres"},
		{"no metadata", ``, "dolt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := orderBackendTestCity(t, tc.metadata)
			if got := orderScopeBackend(cityPath, cityPath); got != tc.want {
				t.Fatalf("orderScopeBackend = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOrderScopeBackendRigInheritsOnlyWithoutOwnMetadata(t *testing.T) {
	cityPath := orderBackendTestCity(t, `{"database":"beads","backend":"http"}`)
	bare := filepath.Join(cityPath, "rigs", "bare")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := orderScopeBackend(cityPath, bare); got != "http" {
		t.Fatalf("rig without metadata = %q, want the city's http", got)
	}
	own := filepath.Join(cityPath, "rigs", "own")
	writeScopeBeadsMetadata(t, own, `{"database":"dolt","backend":"dolt","dolt_database":"own"}`)
	if got := orderScopeBackend(cityPath, own); got != "dolt" {
		t.Fatalf("rig with its own dolt metadata = %q, want dolt", got)
	}
}

// recordingRecorder keeps every recorded event, for asserting what dispatch
// reported.
type recordingRecorder struct {
	mu     sync.Mutex
	events []events.Event
}

func (r *recordingRecorder) Record(e events.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *recordingRecorder) ofType(typ string) []events.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []events.Event
	for _, e := range r.events {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

// An order that requires a Dolt backend is never dispatched for a scope on
// another backend. It is reported once as inapplicable, never as failed, and
// an order that declares nothing keeps running beside it. On a Dolt city the
// same order dispatches.
func TestOrderRequiresBackendSkipsMismatchedScopes(t *testing.T) {
	doltOnly := orders.Order{
		Name: "dolt-only", Trigger: "cooldown", Interval: "1m",
		Exec: "scripts/dolt-only.sh", RequiresBackend: []string{"dolt"},
	}
	anywhere := orders.Order{
		Name: "anywhere", Trigger: "cooldown", Interval: "1m",
		Exec: "scripts/anywhere.sh",
	}
	run := func(t *testing.T, cityPath string) (map[string]int, *recordingRecorder, string) {
		t.Helper()
		var mu sync.Mutex
		calls := map[string]int{}
		execRun := func(_ context.Context, command, _ string, _ []string) ([]byte, error) {
			mu.Lock()
			defer mu.Unlock()
			calls[command]++
			return []byte("ok"), nil
		}
		rec := &recordingRecorder{}
		ad := buildOrderDispatcherFromListExec([]orders.Order{doltOnly, anywhere}, beads.NewMemStore(), nil, execRun, rec)
		var stderr bytes.Buffer
		ad.(*memoryOrderDispatcher).stderr = lockedStderr(&stderr)
		now := time.Now()
		for i := range 3 {
			ad.dispatch(context.Background(), cityPath, now.Add(time.Duration(i)*2*time.Minute))
			ad.drain(context.Background())
		}
		mu.Lock()
		defer mu.Unlock()
		out := map[string]int{}
		for k, v := range calls {
			out[k] = v
		}
		return out, rec, stderr.String()
	}

	t.Run("http city", func(t *testing.T) {
		cityPath := orderBackendTestCity(t, `{"database":"beads","backend":"http"}`)
		calls, rec, stderr := run(t, cityPath)
		if calls["scripts/dolt-only.sh"] != 0 {
			t.Fatalf("dolt-only order ran %d times on an http city, want 0", calls["scripts/dolt-only.sh"])
		}
		if calls["scripts/anywhere.sh"] == 0 {
			t.Fatal("an order with no requires_backend did not run on the http city")
		}
		// v1.5.4 backport: the report goes to the controller's stderr, once
		// per boot, rather than as main's order.inapplicable event.
		const want = "gc: order dispatch: dolt-only: inapplicable (backend http): requires backend dolt; city scope uses http, so it is not dispatched there"
		if n := strings.Count(stderr, "inapplicable (backend http)"); n != 1 {
			t.Fatalf("inapplicable reports = %d, want exactly 1 across ticks; stderr:\n%s", n, stderr)
		}
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr = %q, want it to contain %q", stderr, want)
		}
		for _, e := range append(rec.ofType(events.OrderFailed), rec.ofType(events.OrderFired)...) {
			if e.Subject == "dolt-only" {
				t.Fatalf("inapplicable order produced %s", e.Type)
			}
		}
	})

	t.Run("dolt city", func(t *testing.T) {
		cityPath := orderBackendTestCity(t, `{"database":"dolt","backend":"dolt","dolt_database":"hq"}`)
		calls, rec, stderr := run(t, cityPath)
		if calls["scripts/dolt-only.sh"] == 0 {
			t.Fatal("dolt-only order did not run on a dolt city")
		}
		if strings.Contains(stderr, "inapplicable") {
			t.Fatalf("inapplicable report on a dolt city: %q", stderr)
		}
		for _, e := range rec.ofType(events.OrderFailed) {
			if e.Subject == "dolt-only" {
				t.Fatalf("dolt-only order failed on a dolt city: %+v", e)
			}
		}
	})
}

// A rebuilt dispatcher (config reload) does not re-announce an order it
// already reported inapplicable: the report is once per controller boot.
func TestOrderInapplicableReportCarriesAcrossDispatcherRebuild(t *testing.T) {
	cityPath := orderBackendTestCity(t, `{"database":"beads","backend":"http"}`)
	aa := []orders.Order{{
		Name: "dolt-only", Trigger: "cooldown", Interval: "1m",
		Exec: "true", RequiresBackend: []string{"dolt"},
	}}
	var stderr bytes.Buffer
	shared := lockedStderr(&stderr)
	noop := func(context.Context, string, string, []string) ([]byte, error) { return nil, nil }
	first := buildOrderDispatcherFromListExec(aa, beads.NewMemStore(), nil, noop, nil).(*memoryOrderDispatcher)
	first.stderr = shared
	first.dispatch(context.Background(), cityPath, time.Now())
	second := buildOrderDispatcherFromListExec(aa, beads.NewMemStore(), nil, noop, nil).(*memoryOrderDispatcher)
	second.stderr = shared
	second.carryInapplicableReportsFrom(first)
	second.dispatch(context.Background(), cityPath, time.Now())
	if n := strings.Count(stderr.String(), "inapplicable (backend http)"); n != 1 {
		t.Fatalf("inapplicable reports = %d, want 1; stderr:\n%s", n, stderr.String())
	}
}

// gc order list marks an order inapplicable for its scope's backend, in the
// table and in JSON, and leaves the table unchanged when nothing is.
func TestOrderListReportsInapplicableOrders(t *testing.T) {
	cityPath := orderBackendTestCity(t, `{"database":"beads","backend":"http"}`)
	cfg := &config.City{}
	aa := []orders.Order{
		{Name: "dolt-only", Trigger: "cooldown", Interval: "1m", Exec: "true", RequiresBackend: []string{"dolt"}},
		{Name: "anywhere", Trigger: "cooldown", Interval: "1m", Exec: "true"},
	}
	var table bytes.Buffer
	if code := doOrderListForCity(cityPath, cfg, aa, &table); code != 0 {
		t.Fatalf("doOrderListForCity = %d", code)
	}
	lines := strings.Split(strings.TrimSpace(table.String()), "\n")
	if !strings.Contains(lines[0], "STATUS") {
		t.Fatalf("header missing STATUS column:\n%s", table.String())
	}
	for _, line := range lines[1:] {
		switch {
		case strings.HasPrefix(line, "dolt-only"):
			if !strings.HasSuffix(line, "inapplicable (backend http)") {
				t.Fatalf("dolt-only row = %q, want inapplicable (backend http)", line)
			}
		case strings.HasPrefix(line, "anywhere"):
			if strings.Contains(line, "inapplicable") {
				t.Fatalf("anywhere row = %q, want applicable", line)
			}
		}
	}

	var plain bytes.Buffer
	doOrderListForCity(cityPath, cfg, aa[1:], &plain)
	if strings.Contains(plain.String(), "STATUS") {
		t.Fatalf("STATUS column shown with nothing inapplicable:\n%s", plain.String())
	}

	var js bytes.Buffer
	if code := doOrderListJSON(cityPath, cfg, aa, &js); code != 0 {
		t.Fatalf("doOrderListJSON = %d", code)
	}
	var payload struct {
		Orders []map[string]any `json:"orders"`
	}
	if err := json.Unmarshal(js.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v\n%s", err, js.String())
	}
	got := map[string]string{}
	for _, o := range payload.Orders {
		name, _ := o["name"].(string)
		inapplicable, _ := o["inapplicable"].(string)
		got[name] = inapplicable
		// v1.5.4: requires_backend is not emitted, so a Dolt city's JSON stays
		// byte-identical to v1.5.3's.
		if _, ok := o["requires_backend"]; ok {
			t.Fatalf("order %q JSON carries requires_backend: %v", name, o)
		}
	}
	if got["dolt-only"] != "backend http" || got["anywhere"] != "" {
		t.Fatalf("inapplicable = %v, want dolt-only=backend http, anywhere empty", got)
	}
}

// v1.5.4 keeps gc order list/show --json byte-identical on a Dolt city: an
// order that declares requires_backend carries neither requires_backend nor
// inapplicable.
func TestOrderJSONOnDoltCityCarriesNoBackendKeys(t *testing.T) {
	cityPath := orderBackendTestCity(t, `{"database":"dolt","backend":"dolt","dolt_database":"hq"}`)
	cfg := &config.City{}
	aa := []orders.Order{
		{Name: "dolt-only", Trigger: "cooldown", Interval: "1m", Exec: "true", RequiresBackend: []string{"dolt"}},
		{Name: "sql-reader", Trigger: "cooldown", Interval: "1m", Exec: "true", RequiresBackend: []string{"dolt", "doltlite", "postgres"}},
	}
	var list bytes.Buffer
	if code := doOrderListJSON(cityPath, cfg, aa, &list); code != 0 {
		t.Fatalf("doOrderListJSON = %d", code)
	}
	var show, showErr bytes.Buffer
	if code := doOrderShowJSON(cityPath, cfg, aa, "dolt-only", "", &show, &showErr); code != 0 {
		t.Fatalf("doOrderShowJSON = %d: %s", code, showErr.String())
	}
	for label, out := range map[string]string{"list": list.String(), "show": show.String()} {
		for _, key := range []string{`"requires_backend"`, `"inapplicable"`} {
			if strings.Contains(out, key) {
				t.Fatalf("gc order %s --json on a Dolt city carries %s:\n%s", label, key, out)
			}
		}
	}
}

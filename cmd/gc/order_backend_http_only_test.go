package main

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/orderdispatch"
	"github.com/gastownhall/gascity/internal/orders"
)

// v1.5.4 hotfix scope (gastownhall/gascity#10101 item 6a): requires_backend
// skips an order only on an http scope. Every other backend (dolt, doltlite,
// postgres, or one the order does not name) dispatches, lists, checks and
// runs exactly as v1.5.3 did, even for an order that names only dolt.
func TestOrderRequiresBackendGatesOnlyHTTPScopes(t *testing.T) {
	doltOnly := orders.Order{
		Name: "dolt-only", Trigger: "cooldown", Interval: "1m",
		Exec: "scripts/dolt-only.sh", RequiresBackend: []string{"dolt"},
	}
	for _, tc := range []struct {
		name     string
		metadata string
		gated    bool
	}{
		{name: "dolt", metadata: `{"database":"dolt","backend":"dolt","dolt_database":"hq"}`},
		{name: "doltlite", metadata: `{"database":"doltlite","backend":"doltlite","dolt_database":"hq"}`},
		{name: "postgres", metadata: `{"database":"beads","backend":"postgres","storage_endpoint":"postgres://bd@db.example.test:5432","storage_database":"beads_pg"}`},
		{name: "http", metadata: `{"database":"beads","backend":"http"}`, gated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := orderBackendTestCity(t, tc.metadata)

			backend, inapplicable := orderInapplicableBackend(cityPath, &config.City{}, doltOnly)
			if inapplicable != tc.gated {
				t.Fatalf("orderInapplicableBackend = (%q, %v), want inapplicable=%v", backend, inapplicable, tc.gated)
			}

			var mu sync.Mutex
			ran := 0
			execRun := func(context.Context, string, string, []string) ([]byte, error) {
				mu.Lock()
				defer mu.Unlock()
				ran++
				return []byte("ok"), nil
			}
			ad := buildOrderDispatcherFromListExec([]orders.Order{doltOnly}, beads.NewMemStore(), nil, execRun, nil)
			var stderr bytes.Buffer
			ad.(*memoryOrderDispatcher).stderr = lockedStderr(&stderr)
			ad.dispatch(context.Background(), cityPath, time.Now())
			ad.drain(context.Background())
			mu.Lock()
			gotRan := ran
			mu.Unlock()
			if tc.gated && gotRan != 0 {
				t.Fatalf("dolt-only order ran %d times on an http scope, want 0", gotRan)
			}
			if !tc.gated && gotRan == 0 {
				t.Fatalf("dolt-only order did not run on a %s scope; stderr:\n%s", tc.name, stderr.String())
			}
			if got := strings.Contains(stderr.String(), "inapplicable"); got != tc.gated {
				t.Fatalf("inapplicable report = %v, want %v; stderr:\n%s", got, tc.gated, stderr.String())
			}

			hook := orders.Order{Name: "dolt-hook", Trigger: "webhook", Exec: "true", RequiresBackend: []string{"dolt"}}
			seam := buildOrderDispatcherFromListExec([]orders.Order{hook}, beads.NewMemStore(), nil, execRun, nil).(*memoryOrderDispatcher)
			seam.cityPath = cityPath
			res, err := seam.Dispatch(context.Background(), orderdispatch.DispatchRequest{Order: hook})
			if err != nil {
				t.Fatalf("seam Dispatch: %v", err)
			}
			if res.Rejected != tc.gated {
				t.Fatalf("seam Dispatch rejected=%v (%s), want %v", res.Rejected, res.Reason, tc.gated)
			}
			seam.drain(context.Background())

			var table bytes.Buffer
			if code := doOrderListForCity(cityPath, &config.City{}, []orders.Order{doltOnly}, &table); code != 0 {
				t.Fatalf("doOrderListForCity = %d", code)
			}
			if got := strings.Contains(table.String(), "STATUS"); got != tc.gated {
				t.Fatalf("order list STATUS column = %v, want %v:\n%s", got, tc.gated, table.String())
			}
		})
	}
}

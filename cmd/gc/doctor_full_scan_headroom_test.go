package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/doctor"
	beadsbackend "github.com/steveyegge/beads/backend"
	bdhttp "github.com/steveyegge/beads/backend/http"
)

func runFullScanHeadroomCheck(t *testing.T, h beads.FullScanHeadroom, ok bool, err error) *doctor.CheckResult {
	t.Helper()
	c := newFullScanHeadroomCheck("/city", func(context.Context) (beads.FullScanHeadroom, bool, error) { return h, ok, err })
	return c.Run(&doctor.CheckContext{CityPath: "/city"})
}

// TestFullScanHeadroomCheckReportsTheLedgerAgainstTheBound: the check passes a
// store whose full scans are not bounded and a ledger under 80% of the bound,
// warns from 80% and past the bound, carries the numbers in its payload, and
// never gates.
func TestFullScanHeadroomCheckReportsTheLedgerAgainstTheBound(t *testing.T) {
	bound := beads.FullScanHeadroom{Bound: 7500, NearRows: 6000}
	at := func(rows int) beads.FullScanHeadroom { h := bound; h.Rows = rows; return h }
	for _, tc := range []struct {
		name    string
		h       beads.FullScanHeadroom
		ok      bool
		err     error
		status  doctor.CheckStatus
		message string
	}{
		{name: "not an http store", status: doctor.StatusOK, message: "not a hosted (http) store"},
		{name: "a count that failed", ok: true, err: errors.New("counting the work store's ledger: no issues.count"), status: doctor.StatusWarning, message: "not checked: counting"},
		{name: "a store that did not open", err: errors.New("opening the city bead store: refused"), status: doctor.StatusWarning, message: "not checked: opening the city bead store"},
		{name: "under 80%", h: at(4867), ok: true, status: doctor.StatusOK, message: "holds 4867 beads of the 7500"},
		{name: "at 80%", h: at(6000), ok: true, status: doctor.StatusWarning, message: "holds 6000 beads, 80% of the 7500"},
		{name: "at the bound", h: at(7500), ok: true, status: doctor.StatusWarning, message: "holds 7500 beads, 100% of the 7500"},
		{name: "past the bound", h: at(7501), ok: true, status: doctor.StatusWarning, message: "past the 7500 one full-scan request reads"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := runFullScanHeadroomCheck(t, tc.h, tc.ok, tc.err)
			if res.Status != tc.status || !strings.Contains(res.Message, tc.message) {
				t.Fatalf("result = %v %q, want %v containing %q", res.Status, res.Message, tc.status, tc.message)
			}
			if res.Severity != doctor.SeverityAdvisory {
				t.Fatalf("severity = %v, want advisory: the check never gates", res.Severity)
			}
			if tc.ok && tc.err == nil {
				if p, isPayload := res.Payload.(fullScanHeadroomPayload); !isPayload || p.Rows != tc.h.Rows || p.Bound != 7500 || p.NearRows != 6000 {
					t.Fatalf("payload = %#v, want the rows and the bound", res.Payload)
				}
			}
		})
	}
}

// countOnlyV0Transport is an in-memory /v0 server that answers the handshake,
// advertising issues.count, and GET /v0/beads/issues:count with total; it
// records every request.
type countOnlyV0Transport struct {
	total int

	mu       sync.Mutex
	requests []string
}

func (f *countOnlyV0Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.requests = append(f.requests, r.URL.Path+"?"+r.URL.RawQuery)
	f.mu.Unlock()
	switch r.URL.Path {
	case "/v0/beads/context":
		return oneReadV0JSON(r, http.StatusOK, map[string]any{
			"api_version": "v0", "backend": "dolt", "bd_version": "1.5.0",
			"capabilities": []string{"issues.list", "issues.get", "ready.list", "issues.list.sort", "issues.count"},
			"database":     "beads", "dolt_mode": "server", "project_id": "proj-headroom", "schema_version": 7,
		})
	case "/v0/beads/issues:count":
		return oneReadV0JSON(r, http.StatusOK, map[string]any{"total": f.total})
	}
	return oneReadV0JSON(r, http.StatusNotFound, map[string]any{"status": 404, "code": "not_found", "detail": r.URL.Path})
}

// TestFullScanHeadroomCheckCountsAnHTTPWorkStore is the check end to end: the
// city's work store opened through the store factory as an http scope, one
// count request through the beads http client, and the ledger reported near
// the bound. Nothing is listed.
func TestFullScanHeadroomCheckCountsAnHTTPWorkStore(t *testing.T) {
	if !beadsbackend.Registered("http") {
		t.Cleanup(func() { beadsbackend.Deregister("http") })
	}
	registerHTTPBackend()
	scope := t.TempDir()
	if err := os.MkdirAll(filepath.Join(scope, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"metadata.json":    `{"database":"dolt","backend":"http","dolt_database":"gascity","project_id":"proj-headroom"}`,
		"http_target.json": `{"url":"http://127.0.0.1:1","expect_project_id":"proj-headroom","api":"v0"}`,
	} {
		if err := os.WriteFile(filepath.Join(scope, ".beads", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wire := &countOnlyV0Transport{total: 6400}
	base, err := url.Parse("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	open := func(string) (beads.Store, error) {
		storage, err := bdhttp.Open(context.Background(), bdhttp.Target{BaseURL: base}, bdhttp.Options{HTTPClient: &http.Client{Transport: wire}})
		if err != nil {
			return nil, err
		}
		native := beads.NewNativeDoltStoreOverStorageForTest(storage)
		result, err := beads.OpenStoreAtForCity(context.Background(), beads.StoreOpenOptions{
			ScopeRoot:       scope,
			Provider:        "bd",
			OpenBdStore:     func() (beads.Store, error) { return nil, errors.New("the bd CLI is not this test's store") },
			OpenNativeStore: func() (beads.Store, error) { return native, nil },
		})
		if err != nil {
			return nil, err
		}
		return result.Store, nil
	}
	// The headroom read buildDoctorChecks registers, over this test's opener.
	headroom := func(ctx context.Context) (beads.FullScanHeadroom, bool, error) {
		store, err := open(scope)
		if err != nil {
			return beads.FullScanHeadroom{}, false, err
		}
		return beads.FullScanHeadroomOf(ctx, store)
	}
	res := newFullScanHeadroomCheck(scope, headroom).Run(&doctor.CheckContext{CityPath: scope})
	if res.Status != doctor.StatusWarning || !strings.Contains(res.Message, "holds 6400 beads, 85% of the 7500") {
		t.Fatalf("result = %v %q, want the 6400-row ledger reported near the bound", res.Status, res.Message)
	}
	wire.mu.Lock()
	defer wire.mu.Unlock()
	counts := 0
	for _, req := range wire.requests {
		switch {
		case strings.HasPrefix(req, "/v0/beads/issues:count?"):
			counts++
			if req != "/v0/beads/issues:count?include_ephemeral=true" {
				t.Fatalf("the count asked %q, want every row a full scan reads (include_ephemeral only)", req)
			}
		case strings.HasPrefix(req, "/v0/beads/issues"):
			t.Fatalf("the check listed the ledger (%q); it must only count it", req)
		}
	}
	if counts != 1 {
		t.Fatalf("the check sent %d count requests, want one: %v", counts, wire.requests)
	}
}

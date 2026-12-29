package readywork

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	bdhttp "github.com/steveyegge/beads/backend/http"
)

// gatewayMetadata501Body is the problem document a Beads Cloud gateway answers
// a metadata-filtered read with when it cannot serve the filter
// (v0gw.MetadataFilterUnsupported), member for member.
const gatewayMetadata501Body = `{"status":501,"title":"Not Implemented","code":"unsupported","param":"metadata_field","reason":"refused_before_write","detail":"this project's beads service does not apply metadata filters yet, and the gateway cannot apply them for it to this request (a count, a claim, or a read whose matches lie past the gateway's scan bound); nothing was performed"}`

// stopgapServer is a bd serve front door behind the gateway's metadata
// stopgap: it answers every ready read that carries a metadata filter with the
// gateway's 501, and records every ready read it is sent.
type stopgapServer struct {
	handler http.Handler
	mu      sync.Mutex
	ready   []url.Values
}

// RoundTrip answers a request with the server's handler, in process: the
// store's http client speaks to it with no listener.
func (s *stopgapServer) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, r)
	return rec.Result(), nil
}

func newStopgapServer(t *testing.T) *stopgapServer {
	t.Helper()
	s := &stopgapServer{}
	s.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0/beads/context":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"api_version":"v0","backend":"dolt","bd_version":"9.9.9","beads_dir":"/srv/.beads",` +
				`"capabilities":["issues.get","issues.list","issues.ready"],"database":"beads","dolt_mode":"server",` +
				`"project_id":"proj-1","repo_root":"/srv","schema_version":1,"wire_revision":1,"min_client_wire_revision":1}`))
		case "/v0/beads/ready":
			s.mu.Lock()
			s.ready = append(s.ready, r.URL.Query())
			s.mu.Unlock()
			if r.URL.Query().Get("metadata_field") == "" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"items":[],"has_more":false}`))
				return
			}
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotImplemented)
			_, _ = w.Write([]byte(gatewayMetadata501Body))
		default:
			http.NotFound(w, r)
		}
	})
	return s
}

func (s *stopgapServer) readyReads() []url.Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.ready)
}

// openStopgapStore opens gc's native store over the linked beads library's
// http backend, against s.
func openStopgapStore(t *testing.T, s *stopgapServer) beads.Store {
	t.Helper()
	t.Setenv(bdhttp.TokenEnv, "127.0.0.1=test-token")
	t.Setenv(bdhttp.TokenCommandEnv, "")
	base, err := url.Parse("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	storage, err := bdhttp.Open(context.Background(), bdhttp.Target{BaseURL: base, ExpectProjectID: "proj-1"}, bdhttp.Options{HTTPClient: &http.Client{Transport: s}})
	if err != nil {
		t.Fatalf("bdhttp.Open: %v", err)
	}
	store := beads.NewNativeDoltStoreOverStorageForTest(storage)
	t.Cleanup(func() { _ = store.CloseStore() })
	return store
}

// TestNarrowedReadOverTheLinkedHTTPBackendReadsTheGateways501AsAnEmptyLeg is
// the whole path on the beads library this build links: the gateway's 501
// body, decoded by the library's own wire client, through gc's native store,
// into the federated reader. The http work leg reads as empty, the local graph
// binding's routed step comes back, the server is asked once per read (no
// retry, by the library or by gc's read retry), and never without the filter.
func TestNarrowedReadOverTheLinkedHTTPBackendReadsTheGateways501AsAnEmptyLeg(t *testing.T) {
	for name, q := range routedQueries() {
		t.Run(name, func(t *testing.T) {
			server := newStopgapServer(t)
			city := openStopgapStore(t, server)
			binding := sqliteBinding(t)
			step := mustCreate(t, binding, beads.Bead{Title: "routed step", Type: "task", Metadata: map[string]string{"gc.routed_to": testRoute}})

			ctx, notices := collectNotices(context.Background())
			rows, err := ReadContext(ctx, splitLegsOver(city, binding), q)
			if err != nil {
				t.Fatalf("ReadContext: %v; the gateway's metadata 501 must read the http leg as empty", err)
			}
			if got := rowIDs(rows); !slices.Equal(got, []string{step.ID}) {
				t.Fatalf("rows = %v, want only the graph binding's routed step %s", got, step.ID)
			}
			reads := server.readyReads()
			if len(reads) != 1 {
				t.Fatalf("the server got %d ready reads %v, want exactly 1 (no retry, no fallback)", len(reads), reads)
			}
			if !strings.Contains(reads[0].Get("metadata_field"), "gc.routed_to=") {
				t.Fatalf("the ready read carried %v, want the metadata filter", reads[0])
			}
			want := []LegNotice{{Leg: "city", Reason: NoticeMetadataFilterUnsupported}}
			if got := notices(); !slices.Equal(got, want) {
				t.Fatalf("notices = %+v, want %+v", got, want)
			}
		})
	}
}

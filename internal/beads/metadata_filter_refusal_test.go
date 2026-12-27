package beads

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	beadslib "github.com/steveyegge/beads"
	bdhttp "github.com/steveyegge/beads/backend/http"
	"github.com/steveyegge/beads/issueops"
)

// gatewayMetadata501 is the problem body a Beads Cloud gateway answers a
// metadata-filtered read with when it cannot serve the filter
// (v0gw.MetadataFilterUnsupported).
const gatewayMetadata501 = `{"status":501,"title":"Not Implemented","code":"unsupported","param":"metadata_field","reason":"refused_before_write","detail":"this project's beads service does not apply metadata filters yet; nothing was performed"}`

// problemFromServer decodes a problem body through the linked beads library's
// own path: an http store opened against a server that answers the ready read
// with status and body. It returns the error the library's Ready returned.
func problemFromServer(t *testing.T, status int, body string) error {
	t.Helper()
	t.Setenv(bdhttp.TokenEnv, "127.0.0.1=test-token")
	t.Setenv(bdhttp.TokenCommandEnv, "")
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v0/beads/context":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"api_version":"v0","backend":"dolt","bd_version":"9.9.9","beads_dir":"/srv/.beads",` +
				`"capabilities":["issues.get","issues.list","issues.ready"],"database":"beads","dolt_mode":"server",` +
				`"project_id":"proj-1","repo_root":"/srv","schema_version":1,"wire_revision":1,"min_client_wire_revision":1}`))
		case "/v0/beads/ready":
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		default:
			http.NotFound(w, r)
		}
	})
	base, err := url.Parse("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: handlerTransport{handler}}
	store, err := bdhttp.Open(context.Background(), bdhttp.Target{BaseURL: base, ExpectProjectID: "proj-1"}, bdhttp.Options{HTTPClient: client})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reader, err := store.IssueReader()
	if err != nil {
		t.Fatalf("IssueReader: %v", err)
	}
	limit := 20
	_, err = reader.Ready(context.Background(), issueops.ReadyRequest{Limit: &limit, MetadataFields: map[string]string{"gc.routed_to": "rig/worker"}})
	if err == nil {
		t.Fatal("Ready succeeded against a refusing server")
	}
	return err
}

// handlerTransport answers every request with handler, in process: no listener.
type handlerTransport struct{ handler http.Handler }

func (t handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.handler.ServeHTTP(rec, r)
	return rec.Result(), nil
}

func gatewayProblem(status int, code, param, reason string) error {
	return fmt.Errorf("native ready: %w", &bdhttp.ProblemError{Op: "listReadyWork", Status: status, Code: code, Param: param, Reason: reason})
}

// gatewayProblemV15 is a problem as beads v1.5 decodes it: it wraps the
// portable unsupported type for ANY 501.
func gatewayProblemV15(status int, code, param, reason string) error {
	return fmt.Errorf("native ready: %w", &bdhttp.ProblemError{
		Op: "listReadyWork", Status: status, Code: code, Param: param, Reason: reason,
		Err: &beadslib.ErrUnsupported{Op: "listReadyWork", Backend: "http"},
	})
}

func TestIsMetadataFilterRefusal(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"gateway 501, metadata_field", gatewayProblem(501, "unsupported", "metadata_field", "refused_before_write"), true},
		{"gateway 501, has_metadata_key", gatewayProblem(501, "unsupported", "has_metadata_key", "refused_before_write"), true},
		{"v1.5 decode, metadata_field", gatewayProblemV15(501, "unsupported", "metadata_field", "refused_before_write"), true},
		{"v1.5 decode, has_metadata_key", gatewayProblemV15(501, "unsupported", "has_metadata_key", "refused_before_write"), true},
		{"501 with another code", gatewayProblem(501, "server_fault", "metadata_field", "refused_before_write"), false},
		{"500 with the metadata members", gatewayProblem(500, "unsupported", "metadata_field", "refused_before_write"), false},
		{"400 with the metadata members", gatewayProblem(400, "unsupported", "metadata_field", "refused_before_write"), false},
		{"501 naming another param", gatewayProblem(501, "unsupported", "status", "refused_before_write"), false},
		{"501 with no param", gatewayProblem(501, "unsupported", "", "refused_before_write"), false},
		{"501 with another reason", gatewayProblem(501, "unsupported", "metadata_field", "outcome_unknown"), false},
		{"501 with no reason", gatewayProblem(501, "unsupported", "metadata_field", ""), false},
		{"501 re-minted, no param or reason", gatewayProblem(501, "unsupported", "", ""), false},
		{"v1.5 decode, re-minted", gatewayProblemV15(501, "unsupported", "", ""), false},
		{"v1.5 decode, no param", gatewayProblemV15(501, "unsupported", "", "refused_before_write"), false},
		{"v1.5 decode, another param", gatewayProblemV15(501, "unsupported", "sort", "refused_before_write"), false},
		{"v1.5 decode, another code", gatewayProblemV15(501, "not_implemented", "metadata_field", "refused_before_write"), false},
		{"v1.5 decode, another reason", gatewayProblemV15(501, "unsupported", "metadata_field", "outcome_unknown"), false},
		{"v1.5 decode, no reason", gatewayProblemV15(501, "unsupported", "metadata_field", ""), false},
		{"v1.5 decode, 503 with the metadata members", gatewayProblemV15(503, "unsupported", "metadata_field", "refused_before_write"), false},
		{"503 unavailable", gatewayProblem(503, "unavailable", "", ""), false},
		{"500", gatewayProblem(500, "internal", "", ""), false},
		{"502", gatewayProblem(502, "upstream", "", ""), false},
		{"400 invalid key", gatewayProblem(400, "invalid_argument", "metadata_field", "invalid_value"), false},
		{"bare typed unsupported", &beadslib.ErrUnsupported{Op: "Reader.Ready", Backend: "http"}, false},
		{"client-side unsupported", fmt.Errorf("ready: %w", &bdhttp.UnsupportedError{Unsup: &beadslib.ErrUnsupported{Op: "Reader.Ready", Backend: "http"}}), false},
		{"capability not advertised", fmt.Errorf("ready: %w", &bdhttp.CapabilityError{Op: "listReadyWork", Capability: "filters.metadata"}), false},
		{"text only", errors.New(`listReadyWork: bd serve at https://cell.example answered 501 unsupported: nothing was performed`), false},
		{"busy sentinel", fmt.Errorf("ready: %w", bdhttp.ErrBusy), false},
		{"server fault sentinel", fmt.Errorf("ready: %w", bdhttp.ErrServerFault), false},
		{"other", errors.New("boom"), false},
	} {
		if got := IsMetadataFilterRefusal(tc.err); got != tc.want {
			t.Errorf("%s: IsMetadataFilterRefusal(%v) = %v, want %v", tc.name, tc.err, got, tc.want)
		}
	}
}

// TestIsMetadataFilterRefusalMatchesTheLinkedLibrarysDecodedGateway501 pins
// the shape this build actually meets: the gateway's 501, decoded by the
// linked beads library's own wire client, and the other 5xx bodies decoded the
// same way, which must not match.
func TestIsMetadataFilterRefusalMatchesTheLinkedLibrarysDecodedGateway501(t *testing.T) {
	err := problemFromServer(t, http.StatusNotImplemented, gatewayMetadata501)
	var prob *bdhttp.ProblemError
	if !errors.As(err, &prob) || prob.Status != http.StatusNotImplemented {
		t.Fatalf("the library returned %T %v, want its 501 ProblemError", err, err)
	}
	if !IsMetadataFilterRefusal(err) {
		t.Fatalf("IsMetadataFilterRefusal(%v) = false for the gateway's decoded 501", err)
	}
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"503":               {http.StatusServiceUnavailable, `{"status":503,"title":"Service Unavailable","code":"unavailable","detail":"retry"}`},
		"501 another code":  {http.StatusNotImplemented, `{"status":501,"title":"Not Implemented","code":"not_implemented","param":"metadata_field","reason":"refused_before_write"}`},
		"501 another param": {http.StatusNotImplemented, `{"status":501,"title":"Not Implemented","code":"unsupported","param":"sort","reason":"refused_before_write"}`},
		"501 no body":       {http.StatusNotImplemented, ``},
		"501 re-minted":     {http.StatusNotImplemented, `{"status":501,"title":"Not Implemented","code":"unsupported","detail":"the beads service does not support this operation"}`},
		"501 no param":      {http.StatusNotImplemented, `{"status":501,"title":"Not Implemented","code":"unsupported","reason":"refused_before_write","detail":"this server does not serve that operation"}`},
		"500":               {http.StatusInternalServerError, `{"status":500,"title":"Internal Server Error","code":"internal","detail":"boom"}`},
		"502":               {http.StatusBadGateway, `{"status":502,"title":"Bad Gateway","code":"upstream","detail":"bad gateway"}`},
	} {
		if err := problemFromServer(t, tc.status, tc.body); IsMetadataFilterRefusal(err) {
			t.Errorf("%s: IsMetadataFilterRefusal(%v) = true, want false", name, err)
		}
	}
}

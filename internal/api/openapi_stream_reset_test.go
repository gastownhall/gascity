package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api"
)

// specObject is a decoded OpenAPI object.
type specObject = map[string]any

// TestOpenAPIDocumentsStreamReset pins the stream_reset contract of both event
// streams in the served spec: a typed SSE variant whose data names reason
// (enum cursor_ahead), requested_seq, resume_seq and head_seq (plus a required
// city on the supervisor stream only), and an operation description that tells
// clients how to resynchronize.
func TestOpenAPIDocumentsStreamReset(t *testing.T) {
	sm := api.NewSupervisorMux(emptyTestResolver{}, nil, false, "", "", time.Time{})
	rec := httptest.NewRecorder()
	sm.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /openapi.json returned %d", rec.Code)
	}
	var spec specObject
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("parse spec: %v", err)
	}
	schemas := specPath(t, spec, "components", "schemas")

	for _, tc := range []struct {
		path     string
		withCity bool
	}{
		{path: "/v0/city/{cityName}/events/stream", withCity: false},
		{path: "/v0/events/stream", withCity: true},
	} {
		t.Run(tc.path, func(t *testing.T) {
			op := specPath(t, spec, "paths", tc.path, "get")
			if desc, _ := op["description"].(string); !strings.Contains(desc, "stream_reset") || !strings.Contains(desc, "resume_seq") {
				t.Fatalf("operation description does not document the stream_reset resync contract: %q", desc)
			}
			variants, _ := specPath(t, op, "responses", "200", "content", "text/event-stream", "schema", "items")["oneOf"].([]any)
			var data specObject
			for _, v := range variants {
				variant, _ := v.(specObject)
				event, _ := specPath(t, variant, "properties", "event")["const"].(string)
				if event != "stream_reset" {
					continue
				}
				ref, _ := specPath(t, variant, "properties", "data")["$ref"].(string)
				data = specPath(t, schemas, strings.TrimPrefix(ref, "#/components/schemas/"))
			}
			if data == nil {
				t.Fatal("no stream_reset SSE variant documented")
			}
			props := specPath(t, data, "properties")
			required := stringList(data["required"])
			for _, field := range []string{"reason", "requested_seq", "resume_seq", "head_seq"} {
				if _, ok := props[field]; !ok || !slices.Contains(required, field) {
					t.Fatalf("stream_reset data lacks required %s; properties=%v required=%v", field, props, required)
				}
			}
			if enum := stringList(specPath(t, props, "reason")["enum"]); !slices.Equal(enum, []string{"cursor_ahead"}) {
				t.Fatalf("reason enum = %v, want [cursor_ahead]", enum)
			}
			_, hasCity := props["city"]
			if hasCity != tc.withCity || slices.Contains(required, "city") != tc.withCity {
				t.Fatalf("city property present=%v required=%v, want %v", hasCity, slices.Contains(required, "city"), tc.withCity)
			}
		})
	}
}

// specPath walks keys through nested spec objects, failing when one is absent.
func specPath(t *testing.T, obj specObject, keys ...string) specObject {
	t.Helper()
	for _, k := range keys {
		next, ok := obj[k].(specObject)
		if !ok {
			t.Fatalf("spec has no object at %q (path %v)", k, keys)
		}
		obj = next
	}
	return obj
}

func stringList(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, _ := item.(string)
		out = append(out, s)
	}
	return out
}

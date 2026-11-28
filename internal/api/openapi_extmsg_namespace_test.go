package api_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestExtMsgCommandNamespaceSchema covers AC-7 of gastownhall/gascity#5166:
// the regenerated spec and the clients generated from it declare
// command_namespace as an optional string on the adapter registration
// request and the adapter list item, with the identifier contract
// (maxLength 64, the lead-byte pattern) on the request, in every published
// copy of the OpenAPI schema.
func TestExtMsgCommandNamespaceSchema(t *testing.T) {
	copies := []string{
		"openapi.json",
		filepath.Join("..", "..", "docs", "reference", "schema", "openapi.json"),
	}
	for _, specPath := range copies {
		raw, err := os.ReadFile(specPath)
		if err != nil {
			t.Fatalf("read %s: %v (run `go run ./cmd/genspec` to create it)", specPath, err)
		}
		var spec struct {
			Components struct {
				Schemas map[string]struct {
					Required   []string `json:"required"`
					Properties map[string]struct {
						Type      any    `json:"type"`
						MaxLength int    `json:"maxLength"`
						Pattern   string `json:"pattern"`
					} `json:"properties"`
				} `json:"schemas"`
			} `json:"components"`
		}
		if err := json.Unmarshal(raw, &spec); err != nil {
			t.Fatalf("parse %s: %v", specPath, err)
		}

		request, ok := spec.Components.Schemas["ExtMsgAdapterRegisterInputBody"]
		if !ok {
			t.Fatalf("%s: no ExtMsgAdapterRegisterInputBody schema", specPath)
		}
		prop, ok := request.Properties["command_namespace"]
		if !ok {
			t.Fatalf("%s: ExtMsgAdapterRegisterInputBody has no command_namespace property", specPath)
		}
		if prop.Type != "string" || prop.MaxLength != 64 || prop.Pattern != "^[A-Za-z0-9][A-Za-z0-9._-]*$" {
			t.Fatalf("%s: command_namespace contract = type %q maxLength %d pattern %q, want a string of at most 64 bytes matching the identifier pattern",
				specPath, prop.Type, prop.MaxLength, prop.Pattern)
		}
		for _, req := range request.Required {
			if req == "command_namespace" {
				t.Fatalf("%s: command_namespace must be optional, found in required", specPath)
			}
		}

		info, ok := spec.Components.Schemas["ExtmsgAdapterInfo"]
		if !ok {
			t.Fatalf("%s: no ExtmsgAdapterInfo schema", specPath)
		}
		infoProp, ok := info.Properties["command_namespace"]
		if !ok || infoProp.Type != "string" {
			t.Fatalf("%s: ExtmsgAdapterInfo command_namespace = %#v, want an optional string", specPath, infoProp)
		}
		for _, req := range info.Required {
			if req == "command_namespace" {
				t.Fatalf("%s: ExtmsgAdapterInfo command_namespace must be optional, found in required", specPath)
			}
		}
	}
}

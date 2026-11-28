package api

import (
	"net/http"
	"testing"

	"github.com/gastownhall/gascity/internal/extmsg"
)

// TestExtMsgAdapterListReportsCommandNamespace covers AC-6 of
// gastownhall/gascity#5166: GET /extmsg/adapters reports the command
// namespace each registration declared, so an operator can see what agents
// will be told to run. An undeclared adapter carries no command_namespace
// property at all.
func TestExtMsgAdapterListReportsCommandNamespace(t *testing.T) {
	state := newFakeState(t)
	state.adapterReg = extmsg.NewAdapterRegistry()
	h := newTestCityHandler(t, state)

	declared := postAdapterBody(t, h, state, "adapter-list-1",
		`{"provider":"slack","account_id":"T1","callback_url":"http://127.0.0.1:9/cb","command_namespace":"slack-channel"}`)
	if declared.Code != http.StatusCreated {
		t.Fatalf("register declared adapter: status = %d, want 201; body = %s", declared.Code, declared.Body.String())
	}
	undeclared := postAdapterBody(t, h, state, "adapter-list-2",
		`{"provider":"discord","account_id":"D1","callback_url":"http://127.0.0.1:9/cb"}`)
	if undeclared.Code != http.StatusCreated {
		t.Fatalf("register undeclared adapter: status = %d, want 201; body = %s", undeclared.Code, undeclared.Body.String())
	}

	items := listAdaptersOverHTTP(t, h, state)
	byProvider := map[string]map[string]any{}
	for _, item := range items {
		byProvider[item["provider"].(string)] = item
	}
	slack, ok := byProvider["slack"]
	if !ok {
		t.Fatalf("adapter list has no slack item: %#v", items)
	}
	if got := slack["command_namespace"]; got != "slack-channel" {
		t.Fatalf("slack item command_namespace = %#v, want slack-channel; item = %#v", got, slack)
	}
	discord, ok := byProvider["discord"]
	if !ok {
		t.Fatalf("adapter list has no discord item: %#v", items)
	}
	if _, present := discord["command_namespace"]; present {
		t.Fatalf("undeclared adapter must carry no command_namespace property: %#v", discord)
	}
}

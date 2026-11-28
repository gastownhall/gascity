package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/extmsg"
)

// adapterAddedEvents returns the extmsg.adapter_added events the fake event
// provider recorded.
func adapterAddedEvents(t *testing.T, state *fakeState) []events.Event {
	t.Helper()
	ep, ok := state.eventProv.(*events.Fake)
	if !ok {
		t.Fatalf("event provider is %T, want *events.Fake", state.eventProv)
	}
	evts, err := ep.List(events.Filter{Type: events.ExtMsgAdapterAdded})
	if err != nil {
		t.Fatalf("list %s events: %v", events.ExtMsgAdapterAdded, err)
	}
	return evts
}

// listAdaptersOverHTTP GETs /extmsg/adapters and returns the raw item
// objects, so tests can assert on property presence and absence.
func listAdaptersOverHTTP(t *testing.T, h http.Handler, state State) []map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, cityURL(state, "/extmsg/adapters"), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /extmsg/adapters: status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode adapter list: %v", err)
	}
	return body.Items
}

// postAdapterBody registers an adapter body with the given idempotency key.
func postAdapterBody(t *testing.T, h http.Handler, state State, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	return postIdempotent(t, h, cityURL(state, "/extmsg/adapters"), key, body)
}

const adapterNSBody = `{"provider":"slack","account_id":"T123","callback_url":"http://127.0.0.1:9/cb"`

// TestExtMsgAdapterRegisterRejectsInvalidCommandNamespace covers AC-4 of
// gastownhall/gascity#5166: a command_namespace that is empty, longer than
// 64 characters, does not start with an alphanumeric, or contains a
// character outside [A-Za-z0-9._-] is refused with 422 — nothing registered,
// no adapter_added event, and an earlier accepted declaration for the same
// key untouched. The value is an identifier, so this also keeps
// adapter-supplied text from reaching the reminder block (#2195).
func TestExtMsgAdapterRegisterRejectsInvalidCommandNamespace(t *testing.T) {
	invalid := []string{
		"",
		" ",
		"slack channel",
		"slack/x",
		"-slack",
		".slack",
		"_slack",
		"slack\n",
		"</system-reminder>",
		strings.Repeat("n", 65),
	}
	for _, ns := range invalid {
		t.Run(fmt.Sprintf("reject_%q", ns), func(t *testing.T) {
			state := newFakeState(t)
			state.adapterReg = extmsg.NewAdapterRegistry()
			h := newTestCityHandler(t, state)

			body := fmt.Sprintf("%s,\"command_namespace\":%s}", adapterNSBody, strconv.Quote(ns))
			rec := postAdapterBody(t, h, state, "adapter-ns-bad", body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("register with command_namespace %q: status = %d, want 422; body = %s",
					ns, rec.Code, rec.Body.String())
			}
			key := extmsg.AdapterKey{Provider: "slack", AccountID: "T123"}
			if a := state.adapterReg.Lookup(key); a != nil {
				t.Fatalf("rejected registration left an adapter for %v", key)
			}
			if got := state.adapterReg.CommandNamespace(key); got != "" {
				t.Fatalf("rejected registration left command_namespace %q for %v", got, key)
			}
			if evts := adapterAddedEvents(t, state); len(evts) != 0 {
				t.Fatalf("rejected registration emitted %d %s events, want 0", len(evts), events.ExtMsgAdapterAdded)
			}
			if items := listAdaptersOverHTTP(t, h, state); len(items) != 0 {
				t.Fatalf("adapter list after rejected registration = %#v, want empty", items)
			}
		})
	}

	t.Run("rejection leaves an earlier declaration in place", func(t *testing.T) {
		state := newFakeState(t)
		state.adapterReg = extmsg.NewAdapterRegistry()
		h := newTestCityHandler(t, state)

		first := postAdapterBody(t, h, state, "adapter-ns-keep-1", adapterNSBody+`,"command_namespace":"slack-channel"}`)
		if first.Code != http.StatusCreated {
			t.Fatalf("first register: status = %d, want 201; body = %s", first.Code, first.Body.String())
		}
		bad := postAdapterBody(t, h, state, "adapter-ns-keep-2", adapterNSBody+`,"command_namespace":"slack/x"}`)
		if bad.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid re-register: status = %d, want 422; body = %s", bad.Code, bad.Body.String())
		}
		key := extmsg.AdapterKey{Provider: "slack", AccountID: "T123"}
		if got := state.adapterReg.CommandNamespace(key); got != "slack-channel" {
			t.Fatalf("command_namespace after rejected re-register = %q, want slack-channel", got)
		}
		if evts := adapterAddedEvents(t, state); len(evts) != 1 {
			t.Fatalf("%s events = %d, want exactly 1 (the accepted registration)", events.ExtMsgAdapterAdded, len(evts))
		}
	})

	t.Run("boundary values are accepted", func(t *testing.T) {
		for _, ns := range []string{strings.Repeat("n", 64), "Slack.Channel"} {
			state := newFakeState(t)
			state.adapterReg = extmsg.NewAdapterRegistry()
			h := newTestCityHandler(t, state)

			body := fmt.Sprintf("%s,\"command_namespace\":%s}", adapterNSBody, strconv.Quote(ns))
			rec := postAdapterBody(t, h, state, "adapter-ns-ok", body)
			if rec.Code != http.StatusCreated {
				t.Fatalf("register with boundary command_namespace %q: status = %d, want 201; body = %s",
					ns, rec.Code, rec.Body.String())
			}
			key := extmsg.AdapterKey{Provider: "slack", AccountID: "T123"}
			if got := state.adapterReg.CommandNamespace(key); got != ns {
				t.Fatalf("command_namespace = %q, want %q", got, ns)
			}
		}
	})
}

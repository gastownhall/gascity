package events

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestOrderSuppressedIsAKnownEventTypeWithATypedPayload pins both halves of the
// registration. TestEveryKnownEventTypeHasRegisteredPayload enforces the
// payload half downstream, but it iterates KnownEventTypes — a constant that
// never made the list would be invisible to it and order.suppressed would reach
// the SSE wire as an untyped envelope.
func TestOrderSuppressedIsAKnownEventTypeWithATypedPayload(t *testing.T) {
	t.Parallel()

	if !slices.Contains(KnownEventTypes, OrderSuppressed) {
		t.Fatalf("%q is missing from KnownEventTypes; the SSE projection would carry it untyped", OrderSuppressed)
	}
	sample, ok := LookupPayload(OrderSuppressed)
	if !ok {
		t.Fatalf("%q has no registered payload", OrderSuppressed)
	}
	if _, ok := sample.(OrderSuppressedPayload); !ok {
		t.Fatalf("%q registered payload is %T, want OrderSuppressedPayload", OrderSuppressed, sample)
	}
}

func TestOrderSuppressedPayloadRoundTrips(t *testing.T) {
	t.Parallel()

	want := OrderSuppressedPayload{
		OrderName:       "core.technical-health-patrol",
		Consecutive:     412,
		FirstSuppressed: "2026-08-11T08:00:47Z",
		SuppressedForMS: 12_360_000,
	}
	raw := OrderSuppressedPayloadJSON(want)

	decoded, typed, err := DecodePayload(OrderSuppressed, raw)
	if err != nil {
		t.Fatalf("DecodePayload: %v", err)
	}
	if !typed {
		t.Fatal("DecodePayload reported no registered type for order.suppressed")
	}
	got, ok := decoded.(OrderSuppressedPayload)
	if !ok {
		t.Fatalf("DecodePayload returned %T, want OrderSuppressedPayload", decoded)
	}
	if got != want {
		t.Fatalf("round-trip = %+v, want %+v", got, want)
	}

	// The typed-wire invariant: every field is a named scalar, so the JSON has a
	// fixed shape rather than a free-form bag.
	var shape map[string]any
	if err := json.Unmarshal(raw, &shape); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	for _, key := range []string{"order_name", "consecutive", "first_suppressed", "suppressed_for_ms"} {
		if _, ok := shape[key]; !ok {
			t.Fatalf("payload JSON is missing %q: %s", key, raw)
		}
	}
}

// TestOrderStarvedIsAKnownEventTypeWithATypedPayload pins both halves of the
// registration for the budget-starvation detector (#8740), exactly as the
// suppressed sibling does: KnownEventTypes membership and the typed payload.
func TestOrderStarvedIsAKnownEventTypeWithATypedPayload(t *testing.T) {
	t.Parallel()

	if !slices.Contains(KnownEventTypes, OrderStarved) {
		t.Fatalf("%q is missing from KnownEventTypes; the SSE projection would carry it untyped", OrderStarved)
	}
	sample, ok := LookupPayload(OrderStarved)
	if !ok {
		t.Fatalf("%q has no registered payload", OrderStarved)
	}
	if _, ok := sample.(OrderStarvedPayload); !ok {
		t.Fatalf("%q registered payload is %T, want OrderStarvedPayload", OrderStarved, sample)
	}
}

func TestOrderStarvedPayloadRoundTrips(t *testing.T) {
	t.Parallel()

	want := OrderStarvedPayload{
		OrderName:            "core.triage-sweep",
		Consecutive:          24,
		FirstUnreached:       "2026-11-02T13:37:00Z",
		UnreachedForMS:       14_442_000,
		MaxDispatchesPerTick: 4,
		OrderCount:           21,
		RotationPasses:       6,
	}
	raw := OrderStarvedPayloadJSON(want)

	decoded, typed, err := DecodePayload(OrderStarved, raw)
	if err != nil {
		t.Fatalf("DecodePayload: %v", err)
	}
	if !typed {
		t.Fatal("DecodePayload reported no registered type for order.starved")
	}
	got, ok := decoded.(OrderStarvedPayload)
	if !ok {
		t.Fatalf("DecodePayload returned %T, want OrderStarvedPayload", decoded)
	}
	if got != want {
		t.Fatalf("round-trip = %+v, want %+v", got, want)
	}

	var shape map[string]any
	if err := json.Unmarshal(raw, &shape); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	for _, key := range []string{
		"order_name", "consecutive", "first_unreached", "unreached_for_ms",
		"max_dispatches_per_tick", "order_count", "rotation_passes",
	} {
		if _, ok := shape[key]; !ok {
			t.Fatalf("payload JSON is missing %q: %s", key, raw)
		}
	}
}

func TestOrderSkippedIsAKnownEventTypeWithATypedPayload(t *testing.T) {
	t.Parallel()

	if !slices.Contains(KnownEventTypes, OrderSkipped) {
		t.Fatalf("%q is missing from KnownEventTypes; the SSE projection would carry it untyped", OrderSkipped)
	}
	sample, ok := LookupPayload(OrderSkipped)
	if !ok {
		t.Fatalf("%q has no registered payload", OrderSkipped)
	}
	if _, ok := sample.(OrderSkippedPayload); !ok {
		t.Fatalf("%q registered payload is %T, want OrderSkippedPayload", OrderSkipped, sample)
	}
}

func TestOrderSkippedPayloadRoundTrips(t *testing.T) {
	t.Parallel()

	want := OrderSkippedPayload{
		OrderName: "core.reaper",
		Outcome:   "partial",
		Reason:    "some scopes or steps did not run",
		Scopes:    []OrderSkippedScope{{Scope: "rig:api", Reason: "bead store unreachable"}},
	}
	raw := OrderSkippedPayloadJSON(want)

	decoded, typed, err := DecodePayload(OrderSkipped, raw)
	if err != nil {
		t.Fatalf("DecodePayload: %v", err)
	}
	if !typed {
		t.Fatal("DecodePayload reported no registered type for order.skipped")
	}
	got, ok := decoded.(OrderSkippedPayload)
	if !ok {
		t.Fatalf("DecodePayload returned %T, want OrderSkippedPayload", decoded)
	}
	if got.OrderName != want.OrderName || got.Outcome != want.Outcome || got.Reason != want.Reason || !slices.Equal(got.Scopes, want.Scopes) {
		t.Fatalf("round-trip = %+v, want %+v", got, want)
	}
}

func TestOrderSkippedPayloadJSONAlwaysCarriesAScopesArray(t *testing.T) {
	t.Parallel()

	raw := OrderSkippedPayloadJSON(OrderSkippedPayload{OrderName: "core.jsonl-export", Outcome: "skipped", Reason: "no bead scope could be exported"})
	var shape map[string]any
	if err := json.Unmarshal(raw, &shape); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if _, ok := shape["scopes"].([]any); !ok {
		t.Fatalf("scopes must be a JSON array, got %s", raw)
	}
}

func TestOrderInapplicableIsAKnownEventTypeWithATypedPayload(t *testing.T) {
	t.Parallel()

	if !slices.Contains(KnownEventTypes, OrderInapplicable) {
		t.Fatalf("%q is missing from KnownEventTypes; the SSE projection would carry it untyped", OrderInapplicable)
	}
	want := OrderInapplicablePayload{
		OrderName:       "dolt-health",
		Scope:           "city",
		Backend:         "http",
		RequiresBackend: []string{"dolt"},
	}
	decoded, typed, err := DecodePayload(OrderInapplicable, OrderInapplicablePayloadJSON(want))
	if err != nil || !typed {
		t.Fatalf("DecodePayload: typed=%v err=%v", typed, err)
	}
	got, ok := decoded.(OrderInapplicablePayload)
	if !ok {
		t.Fatalf("DecodePayload returned %T, want OrderInapplicablePayload", decoded)
	}
	if got.OrderName != want.OrderName || got.Scope != want.Scope || got.Backend != want.Backend || !slices.Equal(got.RequiresBackend, want.RequiresBackend) {
		t.Fatalf("round-trip = %+v, want %+v", got, want)
	}
}

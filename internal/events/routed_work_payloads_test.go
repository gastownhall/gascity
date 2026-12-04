package events

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestAgentRoutedWorkUncountedIsAKnownEventTypeWithATypedPayload pins both
// halves of the registration: a constant missing from KnownEventTypes is
// invisible to TestEveryKnownEventTypeHasRegisteredPayload, and the SSE wire
// would carry the gap as an untyped envelope.
func TestAgentRoutedWorkUncountedIsAKnownEventTypeWithATypedPayload(t *testing.T) {
	t.Parallel()

	if !slices.Contains(KnownEventTypes, AgentRoutedWorkUncounted) {
		t.Fatalf("%q is missing from KnownEventTypes; the SSE projection would carry it untyped", AgentRoutedWorkUncounted)
	}
	sample, ok := LookupPayload(AgentRoutedWorkUncounted)
	if !ok {
		t.Fatalf("%q has no registered payload", AgentRoutedWorkUncounted)
	}
	if _, ok := sample.(RoutedWorkUncountedPayload); !ok {
		t.Fatalf("%q registered payload is %T, want RoutedWorkUncountedPayload", AgentRoutedWorkUncounted, sample)
	}
	if got := AuthorshipOf(AgentRoutedWorkUncounted); got != AuthorController {
		t.Fatalf("%q author = %v, want AuthorController", AgentRoutedWorkUncounted, got)
	}
}

func TestAgentRoutedWorkUncountedPayloadRoundTrips(t *testing.T) {
	t.Parallel()

	want := RoutedWorkUncountedPayload{
		Template:         "alpha/worker",
		HiddenFromReady:  2,
		OutsideProbeLegs: 1,
		SampleBeadID:     "ga-step1",
		SampleBeadType:   "step",
		SampleStoreRef:   "rig:alpha",
	}
	raw := RoutedWorkUncountedPayloadJSON(want)

	decoded, typed, err := DecodePayload(AgentRoutedWorkUncounted, raw)
	if err != nil {
		t.Fatalf("DecodePayload: %v", err)
	}
	if !typed {
		t.Fatal("DecodePayload reported no registered type for agent.routed_work_uncounted")
	}
	got, ok := decoded.(RoutedWorkUncountedPayload)
	if !ok {
		t.Fatalf("DecodePayload returned %T, want RoutedWorkUncountedPayload", decoded)
	}
	if got != want {
		t.Fatalf("round-trip = %+v, want %+v", got, want)
	}

	var shape map[string]any
	if err := json.Unmarshal(raw, &shape); err != nil {
		t.Fatalf("payload JSON does not decode: %v", err)
	}
	for _, key := range []string{"template", "hidden_from_ready", "outside_probe_legs", "sample_bead_id", "sample_bead_type", "sample_store_ref"} {
		if _, ok := shape[key]; !ok {
			t.Fatalf("payload JSON is missing %q: %s", key, raw)
		}
	}
}

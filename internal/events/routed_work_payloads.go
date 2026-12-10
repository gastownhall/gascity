package events

import "encoding/json"

// RoutedWorkUncountedPayload is the typed payload for agent.routed_work_uncounted
// events. It names the pool template held at zero desired sessions, counts the
// open routed rows its demand cannot see by class, and names the first such
// row so an operator can inspect it without reading a trace.
type RoutedWorkUncountedPayload struct {
	// Template is the qualified pool template the routed rows name.
	Template string `json:"template"`
	// HiddenFromReady counts rows whose type the Ready read never returns
	// (step, molecule), so no default probe counts them.
	HiddenFromReady int `json:"hidden_from_ready"`
	// OutsideProbeLegs counts Ready-visible rows in a store none of the
	// template's default-probe legs read.
	OutsideProbeLegs int `json:"outside_probe_legs"`
	// SampleBeadID is the counted row with the least store ref, then bead
	// ID, so the same rows always name the same sample.
	SampleBeadID string `json:"sample_bead_id,omitempty"`
	// SampleBeadType is the sample row's bead type.
	SampleBeadType string `json:"sample_bead_type,omitempty"`
	// SampleStoreRef is the store the sample row was read from (city:<name>,
	// rig:<name> or class:<binding>).
	SampleStoreRef string `json:"sample_store_ref,omitempty"`
}

// IsEventPayload marks RoutedWorkUncountedPayload as an events.Payload variant.
func (RoutedWorkUncountedPayload) IsEventPayload() {}

// RoutedWorkUncountedPayloadJSON builds the JSON wire form for attachment to
// an Event.Payload field.
func RoutedWorkUncountedPayloadJSON(p RoutedWorkUncountedPayload) json.RawMessage {
	b, _ := json.Marshal(p) //nolint:errcheck // a struct of scalars cannot fail to marshal
	return b
}

func init() {
	RegisterPayload(AgentRoutedWorkUncounted, RoutedWorkUncountedPayload{})
}

package events

import "encoding/json"

// OrderSuppressedPayload is the typed payload for order.suppressed events. It
// carries everything needed to name a stalled order without a second query:
// which scoped order is being held back, how many consecutive dispatch checks
// its open-work gate has refused, and how long that has been going on.
//
// FirstSuppressed is the streak anchor (RFC3339) — the tick that opened the
// current run of refusals, not the emission time, which is already the
// envelope's Ts. SuppressedForMS is the gap between them, carried explicitly so
// a reader does not have to do date arithmetic to answer "how long".
type OrderSuppressedPayload struct {
	OrderName       string `json:"order_name"`
	Consecutive     int    `json:"consecutive"`
	FirstSuppressed string `json:"first_suppressed"`
	SuppressedForMS int64  `json:"suppressed_for_ms"`
}

// IsEventPayload marks OrderSuppressedPayload as an events.Payload variant.
func (OrderSuppressedPayload) IsEventPayload() {}

// OrderSuppressedPayloadJSON builds the JSON wire form for attachment to an
// Event.Payload field.
func OrderSuppressedPayloadJSON(p OrderSuppressedPayload) json.RawMessage {
	b, _ := json.Marshal(p) //nolint:errcheck // a struct of scalars cannot fail to marshal
	return b
}

// OrderStarvedPayload is the typed payload for order.starved events. It
// carries everything needed to name a budget-starved order without a second
// query: which scoped order was left unreached, for how many consecutive
// completed passes, and since when.
//
// FirstUnreached is the streak anchor (RFC3339) — the first pass of the
// current run of exclusions, not the emission time, which is already the
// envelope's Ts. UnreachedForMS is the gap between them, carried explicitly
// so a reader does not have to do date arithmetic to answer "how long".
// MaxDispatchesPerTick and OrderCount are the budget B and ring size N the
// streak was observed under, and RotationPasses is the largest rotation
// bound ceil(N/B) seen during the streak — the actual threshold is
// 2 × that value, so a size or budget change mid-streak explains itself.
type OrderStarvedPayload struct {
	OrderName            string `json:"order_name"`
	Consecutive          int    `json:"consecutive"`
	FirstUnreached       string `json:"first_unreached"`
	UnreachedForMS       int64  `json:"unreached_for_ms"`
	MaxDispatchesPerTick int    `json:"max_dispatches_per_tick"`
	OrderCount           int    `json:"order_count"`
	RotationPasses       int    `json:"rotation_passes"`
}

// IsEventPayload marks OrderStarvedPayload as an events.Payload variant.
func (OrderStarvedPayload) IsEventPayload() {}

// OrderStarvedPayloadJSON builds the JSON wire form for attachment to an
// Event.Payload field.
func OrderStarvedPayloadJSON(p OrderStarvedPayload) json.RawMessage {
	b, _ := json.Marshal(p) //nolint:errcheck // a struct of scalars cannot fail to marshal
	return b
}

// OrderSkippedPayload is the typed payload for order.skipped events: which
// order declared it, whether nothing ("skipped") or only some ("partial") of
// its work ran, and the scopes or steps that did not run.
type OrderSkippedPayload struct {
	OrderName string              `json:"order_name"`
	Outcome   string              `json:"outcome"`
	Reason    string              `json:"reason"`
	Scopes    []OrderSkippedScope `json:"scopes"`
}

// OrderSkippedScope is one scope or step an exec order reports as not run.
type OrderSkippedScope struct {
	Scope  string `json:"scope"`
	Reason string `json:"reason"`
}

// IsEventPayload marks OrderSkippedPayload as an events.Payload variant.
func (OrderSkippedPayload) IsEventPayload() {}

// OrderSkippedPayloadJSON builds the JSON wire form for attachment to an
// Event.Payload field.
func OrderSkippedPayloadJSON(p OrderSkippedPayload) json.RawMessage {
	if p.Scopes == nil {
		p.Scopes = []OrderSkippedScope{}
	}
	b, _ := json.Marshal(p) //nolint:errcheck // a struct of strings and string slices cannot fail to marshal
	return b
}

// OrderInapplicablePayload is the typed payload for order.inapplicable
// events: which order the dispatcher will not run, for which bead scope
// ("city" or "rig:<name>"), the backend that scope uses, and the backends the
// order requires.
type OrderInapplicablePayload struct {
	OrderName       string   `json:"order_name"`
	Scope           string   `json:"scope"`
	Backend         string   `json:"backend"`
	RequiresBackend []string `json:"requires_backend"`
}

// IsEventPayload marks OrderInapplicablePayload as an events.Payload variant.
func (OrderInapplicablePayload) IsEventPayload() {}

// OrderInapplicablePayloadJSON builds the JSON wire form for attachment to an
// Event.Payload field.
func OrderInapplicablePayloadJSON(p OrderInapplicablePayload) json.RawMessage {
	if p.RequiresBackend == nil {
		p.RequiresBackend = []string{}
	}
	b, _ := json.Marshal(p) //nolint:errcheck // a struct of strings and a string slice cannot fail to marshal
	return b
}

func init() {
	RegisterPayload(OrderSuppressed, OrderSuppressedPayload{})
	RegisterPayload(OrderStarved, OrderStarvedPayload{})
	RegisterPayload(OrderSkipped, OrderSkippedPayload{})
	RegisterPayload(OrderInapplicable, OrderInapplicablePayload{})
}

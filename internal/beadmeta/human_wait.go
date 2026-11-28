package beadmeta

import "strings"

// AwaitsHuman reports whether asker, a claimed work bead's
// AwaitingHumanMetadataKey, says the seat holding the claim (seat, its
// session ID) asked a person and is waiting on their decision: asker names
// that seat. A key naming another seat (one whose claim was released since)
// does not.
func AwaitsHuman(asker, seat string) bool {
	asker = strings.TrimSpace(asker)
	return asker != "" && asker == strings.TrimSpace(seat)
}

// AwaitsHumanGate reports whether md declares the human await a gate bead
// carries: bd's own await_type ("human"), else the GateTypeMetadataKey a
// formula's [steps.gate] stamped when it synthesized the gate — the same
// pair, in the same order, the core pack's gate scripts read. A bead so
// marked waits on a person; it is not live demand.
func AwaitsHumanGate(md map[string]string) bool {
	if v := strings.TrimSpace(md[AwaitTypeMetadataKey]); v != "" {
		return v == "human"
	}
	return strings.TrimSpace(md[GateTypeMetadataKey]) == "human"
}

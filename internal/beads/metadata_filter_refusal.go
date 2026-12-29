package beads

import (
	"errors"
	"net/http"

	bdhttp "github.com/steveyegge/beads/backend/http"
)

// The gateway's refusal of a metadata filter it cannot serve.
//
// A Beads Cloud gateway in front of a cell that drops metadata filters applies
// the filter itself, and refuses a request it cannot answer exactly with one
// problem document (v0gw.MetadataFilterUnsupported): status 501, code
// "unsupported", param naming the metadata parameter (metadata_field or
// has_metadata_key) and reason "refused_before_write", meaning nothing was
// performed. On a READ it is the gateway's scan bound (its metadata_bound
// denial): the page's matches were not settled inside the bound, and it refuses
// rather than answer short. Its other metadata denials are not this refusal:
// metadata_shape and metadata_race answer 503 unavailable, and an invalid key
// answers 400.
//
// Every beads library decodes that 501 into a *bdhttp.ProblemError carrying
// those members: v1.4.2 wraps the generic server-fault sentinel in it, and
// v1.5, which gc links, wraps the portable *beadslib.ErrUnsupported instead,
// for ANY 501. So the refusal is decided on the problem's own fields, never
// on the unsupported type: a cell's own 501 (which the gateway re-mints with
// no param or reason), a client-side refusal of a method or field, and a
// server that does not advertise a capability all unwrap to that type too,
// and each of them is a version or configuration gap that must keep failing.
const (
	gatewayUnsupportedCode       = "unsupported"
	gatewayRefusedBeforeWrite    = "refused_before_write"
	gatewayParamMetadataField    = "metadata_field"
	gatewayParamHasMetadataKey   = "has_metadata_key"
	gatewayMetadataRefusalStatus = http.StatusNotImplemented
)

// IsMetadataFilterRefusal reports whether err is the gateway's refusal to
// serve a request's metadata filter: a *bdhttp.ProblemError in err's chain
// whose members are the ones above, field for field. Nothing else matches: no
// other problem, no bare *beadslib.ErrUnsupported, and no error text, so a bd
// CLI subprocess that relays the refusal as text is not matched.
//
// It says only what the store refused. Whether a caller may treat that as
// anything but a failure depends on the call: internal/readywork reads a leg
// as empty on it, and only for a read that pushed metadata predicates. A claim
// or a write that meets it has failed.
func IsMetadataFilterRefusal(err error) bool {
	var prob *bdhttp.ProblemError
	if !errors.As(err, &prob) || prob == nil {
		return false
	}
	return isGatewayMetadataRefusal(prob)
}

// isGatewayMetadataRefusal reports whether prob is the gateway's metadata
// filter refusal, field for field.
func isGatewayMetadataRefusal(prob *bdhttp.ProblemError) bool {
	return prob.Status == gatewayMetadataRefusalStatus &&
		prob.Code == gatewayUnsupportedCode &&
		prob.Reason == gatewayRefusedBeforeWrite &&
		(prob.Param == gatewayParamMetadataField || prob.Param == gatewayParamHasMetadataKey)
}

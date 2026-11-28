package session

// WorkScopedMetadataKey marks a session row created to run work rather than
// to serve an operator's conversation: an API agent-session create of a
// multi-session template stamps it at creation (SESSION-RECON-015). The
// marker is create-time only — no reconciler path writes or clears it — so
// a marked row keeps the classification its creator recorded. The
// controller's legacy-manual predicates read it to leave such rows
// ephemeral: their reclaim is the ordinary orphan drain, stop and close
// (issue #6794), never the manual-session keep.
const WorkScopedMetadataKey = "work_scoped"

// WorkScopedCreateMetadata returns meta with the create-time identity of a
// work-scoped session: the ephemeral origin plus the work_scoped marker. A
// caller stamping it must not also stamp session_origin itself.
func WorkScopedCreateMetadata(meta map[string]string) map[string]string {
	if meta == nil {
		meta = make(map[string]string)
	}
	meta["session_origin"] = "ephemeral"
	meta[WorkScopedMetadataKey] = "true"
	return meta
}

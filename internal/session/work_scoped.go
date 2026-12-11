package session

// WorkScopedMetadataKey marks a session row created to do routed work
// (POST /sessions kind=agent on a multi-session template): ephemeral like a
// controller pool seat, but outside the pool's slots and demand. The marker
// is written at create time only and never backfilled, so a row created
// before it existed keeps its legacy-manual reading (SESSION-RECON-015).
const WorkScopedMetadataKey = "work_scoped"

// WorkScopedCreateMetadata stamps a create's metadata as a work-scoped
// session: session_origin=ephemeral and work_scoped=true. It returns meta,
// allocating it when nil.
func WorkScopedCreateMetadata(meta map[string]string) map[string]string {
	if meta == nil {
		meta = make(map[string]string)
	}
	meta["session_origin"] = "ephemeral"
	meta[WorkScopedMetadataKey] = "true"
	return meta
}

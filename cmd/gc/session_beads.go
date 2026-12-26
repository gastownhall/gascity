package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/extmsg"
	"github.com/gastownhall/gascity/internal/hostboot"
	"github.com/gastownhall/gascity/internal/pidutil"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/proctable"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/storeref"
)

// sessionBeadLabel is the label for all session beads.
const sessionBeadLabel = "gc:session"

// sessionBeadType is the bead type for session beads.
const sessionBeadType = "session"

const (
	poolAliasConflictMetadataKey      = "pool_alias_conflict"
	poolAliasConflictCountMetadataKey = "pool_alias_conflict_count"
	poolAliasConflictAtMetadataKey    = "pool_alias_conflict_at"
)

const (
	// deferredSingletonAliasRetryBase is the shortest interval between two
	// deferred-singleton alias re-attempts. The first few retries stay brisk so a
	// conflict that resolves on its own (the previous holder exiting) is picked up
	// promptly.
	deferredSingletonAliasRetryBase = 30 * time.Second
	// deferredSingletonAliasRetryMax caps the backoff. A conflict that has not
	// resolved in half an hour is structural -- typically two live sessions of a
	// max_active_sessions=1 agent -- and re-checking it more often than this buys
	// nothing while writing to the event log every time.
	deferredSingletonAliasRetryMax = 30 * time.Minute
)

// deferredSingletonAliasRetryDue reports whether a deferred-singleton alias
// re-attempt should run now, given when the last attempt was recorded and how
// many attempts have already happened.
//
// The backoff doubles per attempt and saturates at
// deferredSingletonAliasRetryMax. An unparseable or missing timestamp returns
// true: without evidence that an attempt happened recently, the safe answer is
// to retry rather than to stall a conflict that could have resolved.
func deferredSingletonAliasRetryDue(lastAttempt string, count int, now time.Time) bool {
	last := strings.TrimSpace(lastAttempt)
	if last == "" {
		return true
	}
	at, err := time.Parse(time.RFC3339, last)
	if err != nil {
		return true
	}
	// A timestamp in the future means a clock change or a bad write; treat it as
	// due rather than letting it suppress retries until the clock catches up.
	if at.After(now) {
		return true
	}
	return now.Sub(at) >= deferredSingletonAliasRetryBackoff(count)
}

// deferredSingletonAliasRetryBackoff returns the interval required before the
// next re-attempt after count prior attempts. Shifting is bounded explicitly:
// counts observed in production reach five figures, and shifting by that would
// overflow rather than saturate.
func deferredSingletonAliasRetryBackoff(count int) time.Duration {
	if count <= 1 {
		return deferredSingletonAliasRetryBase
	}
	backoff := deferredSingletonAliasRetryBase
	for i := 1; i < count; i++ {
		backoff *= 2
		if backoff >= deferredSingletonAliasRetryMax {
			return deferredSingletonAliasRetryMax
		}
	}
	return backoff
}

// loadSessionBeads returns all open session beads from the store.
func loadSessionBeads(store beads.Store) ([]beads.Bead, error) {
	if store == nil {
		return nil, nil
	}
	all, err := session.ListAllSessionBeads(beads.SessionStore{Store: store}, beads.ListQuery{})
	if err != nil {
		return nil, fmt.Errorf("listing session beads: %w", err)
	}
	var result []beads.Bead
	for _, b := range all {
		// ListAllSessionBeads already filters via IsSessionBeadOrRepairable.
		if b.Status == "closed" {
			continue
		}
		result = append(result, b)
	}
	return result, nil
}

// loadOpenSessionInfos is the typed front-door twin of loadSessionBeads: it
// returns the open session beads projected to session.Info via the session
// store's default direct union (type+label, closed excluded — the same tier as
// loadSessionBeads). Callers that only read Info fields use this instead of
// loadSessionBeads so no raw bead crosses into business logic. The error is
// wrapped with the same "listing session beads:" layer loadSessionBeads adds so
// the two feeds emit byte-identical diagnostics.
func loadOpenSessionInfos(store beads.Store) ([]session.Info, error) {
	if store == nil {
		return nil, nil
	}
	infos, err := sessionFrontDoor(store).ListAll(session.ListAllOptions{})
	if err != nil {
		return infos, fmt.Errorf("listing session beads: %w", err)
	}
	return infos, nil
}

func findOpenSessionBeadBySessionName(store beads.Store, sessionName string) (beads.Bead, bool, error) {
	if store == nil || strings.TrimSpace(sessionName) == "" {
		return beads.Bead{}, false, nil
	}
	open, err := loadSessionBeads(store)
	if err != nil {
		return beads.Bead{}, false, err
	}
	for _, bead := range open {
		if bead.Status == "closed" {
			continue
		}
		if strings.TrimSpace(bead.Metadata["session_name"]) == sessionName {
			return bead, true, nil
		}
	}
	return beads.Bead{}, false, nil
}

// sessionStateMayBeRunning reports whether a row in state may hold a running
// provider process: "" (read as active), active, awake, creating or draining.
// Such a process may have minted its own conversation id, which only its
// SessionStart hook reports, so a session_key minted for the row now would
// name a transcript that does not exist and make the hook's set-once capture
// drop the real one; the row gets its key at its next start instead.
func sessionStateMayBeRunning(state string) bool {
	switch session.State(strings.TrimSpace(state)) {
	case "", session.StateActive, session.StateAwake, session.StateCreating, session.StateDraining:
		return true
	}
	return false
}

func syncSessionCachedState(sessionName string, existing beads.Bead, exists bool, sp runtime.Provider) string {
	if exists {
		switch session.State(strings.TrimSpace(existing.Metadata["state"])) {
		case "", session.StateActive, session.StateAwake:
			return string(session.StateActive)
		case session.StateStartPending:
			return string(session.StateStartPending)
		case session.StateCreating:
			return string(session.StateCreating)
		case session.StateAsleep, session.StateSuspended, session.StateDraining, session.StateArchived, session.StateQuarantined:
			return strings.TrimSpace(existing.Metadata["state"])
		default:
			if state := strings.TrimSpace(existing.Metadata["state"]); state != "" {
				return state
			}
			return string(session.StateActive)
		}
	}
	if sp != nil && strings.TrimSpace(sessionName) != "" && sp.IsRunning(sessionName) {
		return string(session.StateActive)
	}
	return "stopped"
}

func canonicalDuplicateSessionBead(incumbent, candidate beads.Bead) beads.Bead {
	incumbentOwnsName := beadOwnsPoolSessionName(incumbent)
	candidateOwnsName := beadOwnsPoolSessionName(candidate)
	switch {
	case candidateOwnsName && !incumbentOwnsName:
		return candidate
	case incumbentOwnsName && !candidateOwnsName:
		return incumbent
	default:
		return candidate
	}
}

func beadOwnsPoolSessionName(b beads.Bead) bool {
	id := strings.TrimSpace(b.ID)
	sn := strings.TrimSpace(b.Metadata["session_name"])
	if id == "" || sn == "" {
		return false
	}
	if template := strings.TrimSpace(b.Metadata["template"]); template != "" && sn == PoolSessionName(template, id) {
		return true
	}
	return strings.HasSuffix(sn, "-"+id)
}

// infoOwnsPoolSessionName is the session.Info mirror of beadOwnsPoolSessionName.
// It reads the RAW session_name (Info.SessionNameMetadata), not the
// fallback-populated Info.SessionName.
func infoOwnsPoolSessionName(i session.Info) bool {
	id := strings.TrimSpace(i.ID)
	sn := strings.TrimSpace(i.SessionNameMetadata)
	if id == "" || sn == "" {
		return false
	}
	if template := strings.TrimSpace(i.Template); template != "" && sn == PoolSessionName(template, id) {
		return true
	}
	return strings.HasSuffix(sn, "-"+id)
}

func pendingPoolSessionName(template, instanceToken string) string {
	base := targetBasename(template)
	if base == "" {
		base = "pool"
	}
	// SanitizeQualifiedNameForSession encodes "." → "__" and "/" → "--"
	// so the result satisfies tmux's session-name validator
	// (^[a-zA-Z0-9_-]+$ — no dots, no slashes). Pack-imported templates
	// like "gastown.dog" otherwise produce names with a literal dot that
	// fail validation and wedge the pool at the create-session step. See
	// gastownhall/gascity#2205.
	base = agent.SanitizeQualifiedNameForSession(base)
	token := strings.TrimSpace(instanceToken)
	if token == "" {
		token = session.NewInstanceToken()
	}
	return base + "-pending-" + token
}

func indexSessionBeadsByName(open []beads.Bead) map[string]beads.Bead {
	byName := make(map[string]beads.Bead, len(open))
	for _, b := range open {
		if b.Status == "closed" {
			continue
		}
		sn := strings.TrimSpace(b.Metadata["session_name"])
		if sn == "" {
			continue
		}
		if incumbent, ok := byName[sn]; ok {
			byName[sn] = canonicalDuplicateSessionBead(incumbent, b)
			continue
		}
		byName[sn] = b
	}
	return byName
}

func upsertOpenSessionBead(openBeads []beads.Bead, indexBySessionName map[string]int, b beads.Bead) []beads.Bead {
	sn := strings.TrimSpace(b.Metadata["session_name"])
	for i := range openBeads {
		if openBeads[i].ID != b.ID {
			continue
		}
		openBeads[i] = b
		if sn != "" {
			indexBySessionName[sn] = i
		}
		return openBeads
	}
	openBeads = append(openBeads, b)
	if sn != "" {
		indexBySessionName[sn] = len(openBeads) - 1
	}
	return openBeads
}

func stampResolvedProviderSessionMetadata(meta map[string]string, resolved *config.ResolvedProvider) {
	if meta == nil || resolved == nil {
		return
	}
	name := strings.TrimSpace(resolved.Name)
	if name != "" {
		meta["provider"] = name
	}
	if family := resolvedProviderFamilyMetadata(resolved); family != "" {
		meta["provider_kind"] = family
	}
	if ancestor := strings.TrimSpace(resolved.BuiltinAncestor); ancestor != "" && ancestor != name {
		meta["builtin_ancestor"] = ancestor
	}
}

// queueChangedResolvedProviderSessionMetadata queues the resolved-provider
// projection (provider, provider_kind, builtin_ancestor, resume_flag,
// resume_style, resume_command, session_id_flag) wherever the freshly
// resolved value differs from what is stored, mirroring the command refresh
// so a provider switch in agent.toml is reflected on the session bead
// (gc-rhp36). A successful resolution is authoritative for the six family and
// resume keys: one it leaves empty clears the stored value, so a previous
// provider's family or resume command does not survive a switch or a config
// edit (#8539). The provider name is queued only when the resolution names
// one, since a start-command resolution is unnamed. It is diff-gated (no
// write when unchanged, honoring the write-if-changed reconcile contract), and
// a nil resolution queues nothing: a failed resolution must not wipe good
// metadata.
//
// session_id_flag is a peer projection field of resume_flag: the reactive
// startup-death strip (stripSessionIDFlag via retryFreshStartAfterStaleKey)
// reads it from persisted bead metadata, so a legacy bead backfilled with
// session_key but no session_id_flag would replay a rejected first-start
// `--session-id <key>` command. Projecting it here lets an upgraded bead gain
// the flag in the same tick its key is backfilled.
func queueChangedResolvedProviderSessionMetadata(existing map[string]string, queue func(string, string), resolved *config.ResolvedProvider) {
	if queue == nil || resolved == nil {
		return
	}
	queueChanged := func(key, value string) {
		if existing[key] != value {
			queue(key, value)
		}
	}
	name := strings.TrimSpace(resolved.Name)
	if name != "" {
		queueChanged("provider", name)
	}
	queueChanged("provider_kind", resolvedProviderFamilyMetadata(resolved))
	ancestor := strings.TrimSpace(resolved.BuiltinAncestor)
	if ancestor == name {
		ancestor = ""
	}
	queueChanged("builtin_ancestor", ancestor)
	queueChanged("resume_flag", resolved.ResumeFlag)
	queueChanged("resume_style", resolved.ResumeStyle)
	queueChanged("resume_command", resolved.ResumeCommand)
	queueChanged("session_id_flag", resolved.SessionIDFlag)
}

func canRebindConfiguredNamedSession(b beads.Bead, identity, sessionName, backingTemplate string) bool {
	if identity == "" || isNamedSessionBead(b) {
		return false
	}
	// Allow rebind if the bead was previously tagged with this identity.
	if strings.TrimSpace(b.Metadata[namedSessionIdentityMetadata]) == identity {
		return true
	}
	backingTemplate = normalizeNamedSessionTarget(backingTemplate)
	if backingTemplate == "" {
		return false
	}
	template := normalizeNamedSessionTarget(strings.TrimSpace(b.Metadata["template"]))
	agentName := normalizeNamedSessionTarget(strings.TrimSpace(b.Metadata["agent_name"]))
	if template != backingTemplate && agentName != backingTemplate {
		return false
	}
	// Also allow rebind for pre-existing beads whose session_name matches
	// the canonical runtime name (or an older identity-based runtime name).
	sn := strings.TrimSpace(b.Metadata["session_name"])
	return sn == sessionName || sn == identity
}

func preserveConfiguredNamedSessionBead(b beads.Bead, cfg *config.City, cityName string) bool {
	if cfg == nil || !isNamedSessionBead(b) {
		return false
	}
	identity := namedSessionIdentity(b)
	if identity == "" {
		return false
	}
	spec, ok := findNamedSessionSpec(cfg, cityName, identity)
	if !ok {
		return false
	}
	if strings.TrimSpace(b.Metadata["session_name"]) != spec.SessionName {
		return false
	}
	// Identity match. Gate on terminal-ish state so a dead bead releases its
	// alias instead of holding it forever (ga-ue1r / gm-0fl34g5 incident).
	state := strings.TrimSpace(b.Metadata["state"])
	switch state {
	case "stopped":
		// Deliberate sleep markers (city-stop, idle-timeout, drained,
		// user-hold, wait-hold, context-churn, quarantine, no-wake-reason,
		// config-drift) all signal "the runtime is gone but we plan to
		// resume this bead" — hold the alias.
		if strings.TrimSpace(b.Metadata["sleep_reason"]) != "" {
			return true
		}
		// Race guard: preWakeCommit writes last_woke_at atomically before
		// the runtime confirms started; state stays "stopped" until
		// ConfirmStartedPatch. Mirror the precedent at city_runtime.go.
		if lastWoke, ok := parseRFC3339Metadata(b.Metadata["last_woke_at"]); ok {
			if time.Since(lastWoke) < staleCreatingStateTimeout {
				return true
			}
		}
		return false
	case string(session.StateFailedCreate):
		// rollbackPendingCreate sets state="failed-create" only with
		// Status=closed atomically. A Status=open + state="failed-create"
		// combination means a write failed mid-rollback — release the
		// alias so the next spawn can recover.
		return false
	}
	return true
}

// preserveConfiguredNamedSessionBeadInfo is the session.Info sibling of
// preserveConfiguredNamedSessionBead. Equivalence-proven. It reads the RAW
// metadata mirrors (Info.SessionNameMetadata, Info.MetadataState, Info.SleepReason,
// Info.LastWokeAt) so the identity match and terminal-state gate are byte-identical
// to the raw form; isNamedSessionInfo / namedSessionIdentityInfo are the proven
// leaf siblings and findNamedSessionSpec keys off the same projected identity.
func preserveConfiguredNamedSessionBeadInfo(i session.Info, cfg *config.City, cityName string) bool {
	if cfg == nil || !isNamedSessionInfo(i) {
		return false
	}
	identity := namedSessionIdentityInfo(i)
	if identity == "" {
		return false
	}
	spec, ok := findNamedSessionSpec(cfg, cityName, identity)
	if !ok {
		return false
	}
	if strings.TrimSpace(i.SessionNameMetadata) != spec.SessionName {
		return false
	}
	// Identity match. Gate on terminal-ish state so a dead bead releases its
	// alias instead of holding it forever (ga-ue1r / gm-0fl34g5 incident).
	state := strings.TrimSpace(i.MetadataState)
	switch state {
	case "stopped":
		if strings.TrimSpace(i.SleepReason) != "" {
			return true
		}
		if lastWoke, ok := parseRFC3339Metadata(i.LastWokeAt); ok {
			if time.Since(lastWoke) < staleCreatingStateTimeout {
				return true
			}
		}
		return false
	case string(session.StateFailedCreate):
		return false
	}
	return true
}

// closedConfiguredNamedSessionBeadToReopen finds the closed row a reopen of
// the configured named session identity would revive: its canonical row,
// still holding sessionName, while the config still names the session so.
// It reports false when there is none; a lookup that fails is reported on
// stderr.
func closedConfiguredNamedSessionBeadToReopen(
	store beads.Store,
	cfg *config.City,
	cityName string,
	identity string,
	sessionName string,
	stderr io.Writer,
) (beads.Bead, bool) {
	if store == nil || cfg == nil {
		return beads.Bead{}, false
	}
	bead, ok, err := session.FindClosedNamedSessionBeadForSessionName(beads.SessionStore{Store: store}, identity, sessionName)
	if err != nil {
		fmt.Fprintf(stderr, "session beads: finding closed configured named session %q: %v\n", identity, err) //nolint:errcheck
		return beads.Bead{}, false
	}
	if !ok {
		return beads.Bead{}, false
	}
	// Explicit gc session close retires the canonical identifiers before
	// closing. In that case, mint a fresh canonical bead instead of reviving
	// a deliberately retired runtime identity.
	if strings.TrimSpace(bead.Metadata["session_name"]) == "" {
		return beads.Bead{}, false
	}
	if strings.TrimSpace(bead.Metadata["session_name"]) != strings.TrimSpace(sessionName) {
		return beads.Bead{}, false
	}
	spec, ok := findNamedSessionSpec(cfg, cityName, identity)
	if !ok || strings.TrimSpace(spec.SessionName) != strings.TrimSpace(sessionName) {
		return beads.Bead{}, false
	}
	return bead, true
}

// beforeConfiguredNamedSessionReopen calls hook with the id of the closed row
// a reopen of the configured named session spec would revive, if there is
// one, and returns its error; a nil hook does nothing. A caller that must
// decide before the row is reopened (an op's admission) runs it ahead of
// the reopen.
func beforeConfiguredNamedSessionReopen(store beads.Store, cfg *config.City, cityName string, spec namedSessionSpec, hook func(id string) error) error {
	if hook == nil {
		return nil
	}
	bead, ok := closedConfiguredNamedSessionBeadToReopen(store, cfg, cityName, spec.Identity, spec.SessionName, io.Discard)
	if !ok {
		return nil
	}
	return hook(bead.ID)
}

func reopenClosedConfiguredNamedSessionBead(
	cityPath string,
	store beads.Store,
	cfg *config.City,
	cityName string,
	identity string,
	sessionName string,
	state string,
	now time.Time,
	extraMeta map[string]string,
	stderr io.Writer,
) (beads.Bead, string, bool) {
	if stderr == nil {
		stderr = io.Discard
	}
	bead, ok := closedConfiguredNamedSessionBeadToReopen(store, cfg, cityName, identity, sessionName, stderr)
	if !ok {
		return beads.Bead{}, "", false
	}
	var reopened beads.Bead
	err := session.WithCitySessionIdentifierLocks(cityPath, []string{identity, sessionName}, func() error {
		// The lookup above ran before the lock, so another writer may have
		// reopened the row while this caller waited for it. Re-read the row
		// live under the lock and reopen only if it is still the closed row
		// for sessionName (mc-zndi7.42).
		current, err := beads.HandlesFor(store).Live.Get(bead.ID)
		if err != nil {
			fmt.Fprintf(stderr, "session beads: re-reading closed configured named session %q: %v\n", identity, err) //nolint:errcheck
			return nil
		}
		if current.Status != "closed" || strings.TrimSpace(current.Metadata["session_name"]) != strings.TrimSpace(sessionName) {
			return nil
		}
		bead = current
		writer, _, err := beads.ResolveConditionalWriter(store)
		if err != nil {
			fmt.Fprintf(stderr, "session beads: reopening configured named session %q: %v\n", identity, err) //nolint:errcheck
			return nil
		}
		batch := reopenNamedSessionBatch(bead, state, now)
		for k, v := range extraMeta {
			batch[k] = v
		}
		// The status flip and the terminal metadata are a single recoverable
		// store write: UpdateOpts carries both Status and Metadata, so every
		// backing store commits them together (native Dolt folds both into one
		// UpdateIssue; MemStore/FileStore apply them under one lock). A failed
		// write leaves the bead closed with its prior metadata intact -- the
		// "open without its reopen metadata" split cannot occur, even on a store
		// whose Tx executes callbacks sequentially without rollback
		// (ga-igcny0.1.1). The Tx wrapper is kept only for the labeled commit.
		// Where the store fences, the write is conditional on the re-read's
		// revision, as v2's reopenNamed writes; a lost fence is no reopen.
		open := "open"
		opts := beads.UpdateOpts{Status: &open, Metadata: batch}
		var lockedErr error
		reopened, lockedErr = reopenClosedConfiguredNamedSessionBeadLocked(store, cfg, identity, sessionName, bead, batch, func() error {
			if writer != nil {
				return writer.UpdateIfMatch(bead.ID, bead.Revision, opts)
			}
			return store.Tx("gc: reopen configured named session "+bead.ID, func(tx beads.Tx) error {
				return tx.Update(bead.ID, opts)
			})
		})
		if lockedErr != nil {
			fmt.Fprintf(stderr, "session beads: %v\n", lockedErr) //nolint:errcheck
		}
		return nil
	})
	if err != nil {
		fmt.Fprintf(stderr, "session beads: locking identifiers for %q reopen: %v\n", identity, err) //nolint:errcheck
	}
	if reopened.ID == "" {
		return beads.Bead{}, "", false
	}
	// Returns the reopened bead's POST-MERGE session_name; callers must use the
	// RETURNED value, not the input sessionName. The guards above run BEFORE the
	// lock closure merges extraMeta into bead.Metadata, so an extraMeta session_name
	// entry could override the input — byte-identical today (old + new caller both
	// read this same post-merge value), but do not trust "== input". Returning it as
	// a typed string lets the caller (session_template_start) drop its
	// InfoFromPersistedBead read while still holding the raw bead for snapshot.add.
	return reopened, strings.TrimSpace(reopened.Metadata["session_name"]), true
}

// reopenClosedConfiguredNamedSessionBeadLocked is the reopen's locked body:
// the caller holds the city identifier locks over {identity, sessionName} and
// found bead, the closed canonical row to reopen. It re-checks that the alias
// and session_name are still available to bead, then runs write, which must
// commit bead's open status and batch in one store write, and returns bead
// with batch folded in. It takes no lock: city flocks belong to the open file
// description, so a second acquisition from the same process blocks forever
// behind the first. An availability error writes nothing; a write error is a
// reopenWriteError, since the write may have landed.
func reopenClosedConfiguredNamedSessionBeadLocked(
	store beads.Store,
	cfg *config.City,
	identity string,
	sessionName string,
	bead beads.Bead,
	batch map[string]string,
	write func() error,
) (beads.Bead, error) {
	sessions := beads.SessionStore{Store: store}
	if err := session.EnsureAliasAvailableWithConfigForOwner(sessions, cfg, identity, bead.ID, identity); err != nil {
		return beads.Bead{}, fmt.Errorf("alias %q for %s unavailable during reopen: %w", identity, identity, err)
	}
	if err := session.EnsureSessionNameAvailableWithConfigForOwner(sessions, cfg, sessionName, bead.ID, identity); err != nil {
		return beads.Bead{}, fmt.Errorf("session_name %q for %s unavailable during reopen: %w", sessionName, identity, err)
	}
	if err := write(); err != nil {
		return beads.Bead{}, reopenWriteError{err: fmt.Errorf("reopening configured named session %q: %w", identity, err)}
	}
	bead.Status = "open"
	if bead.Metadata == nil {
		bead.Metadata = make(map[string]string, len(batch))
	}
	for k, v := range batch {
		bead.Metadata[k] = v
	}
	return bead, nil
}

// reopenWriteError is a reopen whose write failed: it may have landed.
type reopenWriteError struct{ err error }

func (e reopenWriteError) Error() string { return e.err.Error() }
func (e reopenWriteError) Unwrap() error { return e.err }

// reopenNamedSessionBatch is the metadata a reopen of closed, the closed
// configured named session, writes with its open status, for the target
// state: active when its runtime runs, else stopped with a pending-create
// claim. A caller merges any extra keys over it.
func reopenNamedSessionBatch(closed beads.Bead, state string, now time.Time) map[string]string {
	sleepReason := closed.Metadata["sleep_reason"]
	pendingCreateClaim := ""
	if state != "active" {
		pendingCreateClaim = "true"
	}
	batch := map[string]string{
		"state":                state,
		"state_reason":         "",
		"close_reason":         "",
		"closed_at":            "",
		"pending_create_claim": pendingCreateClaim,
		"synced_at":            now.Format("2006-01-02T15:04:05Z07:00"),
	}
	// A reopened row holds no runtime lease: a close may leave its record.
	maps.Copy(batch, session.RuntimeLeaseClearPatch())
	// The start this reopen permits replaces the epoch and key of an interval
	// the usage lane may not have settled yet: keep them on its close marker.
	maps.Copy(batch, session.UsageReopenPatch(closed.Metadata))
	// Reset the pending-create stale clock to NOW. The bead row's
	// CreatedAt reflects when it was first minted (potentially
	// long ago); this reopen is a fresh spawn attempt, so the
	// staleCreatingState window must start counting from here,
	// not from CreatedAt.
	if pendingCreateClaim == "true" {
		batch["pending_create_started_at"] = pendingCreateStartedAtNow(now)
		batch["creation_complete_at"] = ""
		batch["last_woke_at"] = ""
		batch["started_config_hash"] = ""
		batch["started_live_hash"] = ""
		batch["live_hash"] = ""
		batch["startup_dialog_verified"] = ""
		// Priming markers share started_config_hash's lifetime (S19 Stage 2):
		// re-claiming for a fresh spawn re-primes.
		batch[session.PrimedAtMetadataKey] = ""
		batch[session.PrimingAttemptedAtMetadataKey] = ""
		batch[session.PromptHashMetadataKey] = ""
		// A fresh spawn must clear the same advisory wake blockers and
		// crash-accrual counters the canonical wake patches reset -- a
		// stale hold/quarantine, sleep_intent, or wake/churn counter would
		// otherwise keep gating wake or re-quarantine the reopened runtime
		// on its first failure. The holds go as a retired row's do (the
		// disposition's Retire cell); ClearWakeBlockersPatch is the rest.
		session.CellInto(closed.ID, closed.Metadata, session.ActorController, session.DispEvent{Kind: session.EvRetire}, now, batch)
		blockers := session.ClearWakeBlockersPatch(session.State(state), sleepReason, now)
		delete(blockers, "state")    // the reopen owns the target state set above.
		delete(blockers, "slept_at") // a respawn is a wake, not a sleep.
		for k, v := range blockers {
			batch[k] = v
		}
		// ClearWakeBlockersPatch only drops sleep_reason for its recognized
		// reasons; a fresh spawn always clears it, matching RequestWakePatch.
		batch["sleep_reason"] = ""
	} else {
		batch["pending_create_started_at"] = ""
	}
	return batch
}

// startupKickoffReopenMetadata builds the extraMeta batch that
// reopenClosedConfiguredNamedSessionBead merges into a reopened bead's
// startup-kickoff keys. A closed bead can carry a prior binding's state
// (e.g. startup_kickoff_state=confirmed against an old bound step): when
// boundStepID is set, this seeds the same 4 keys the fresh-create path seeds
// so the backstop starts clean against the new step; when boundStepID is
// empty, it clears all 5 keys — including startupKickoffLastNudgeAtKey,
// which the create path deliberately leaves unseeded but a reopen can still
// be carrying a stale value for — so no stale progress/give-up state survives
// onto a session with nothing bound.
func startupKickoffReopenMetadata(boundStepID string, now time.Time) map[string]string {
	if boundStepID == "" {
		return map[string]string{
			beadmeta.BoundStepIDMetadataKey: "",
			startupKickoffStateKey:          "",
			startupKickoffStartedAtKey:      "",
			startupKickoffAttemptsKey:       "",
			startupKickoffLastNudgeAtKey:    "",
		}
	}
	return map[string]string{
		beadmeta.BoundStepIDMetadataKey: boundStepID,
		startupKickoffStateKey:          startupKickoffStatePending,
		startupKickoffStartedAtKey:      now.UTC().Format(time.RFC3339),
		startupKickoffAttemptsKey:       "0",
	}
}

func retireDuplicateConfiguredNamedSessionBeads(
	cityPath string,
	store beads.Store,
	sw *SeatWork,
	sp runtime.Provider,
	cfg *config.City,
	cityName string,
	openBeads []beads.Bead,
	bySessionName map[string]beads.Bead,
	indexBySessionName map[string]int,
	now time.Time,
	rec events.Recorder,
	stderr io.Writer,
) []beads.Bead {
	if store == nil || cfg == nil {
		return openBeads
	}
	byIdentity := make(map[string][]int)
	for i, b := range openBeads {
		if b.Status == "closed" || !isNamedSessionBead(b) || !namedSessionContinuityEligible(b) {
			continue
		}
		identity := namedSessionIdentity(b)
		if identity == "" {
			continue
		}
		if _, ok := findNamedSessionSpec(cfg, cityName, identity); !ok {
			continue
		}
		byIdentity[identity] = append(byIdentity[identity], i)
	}
	for identity, indexes := range byIdentity {
		if len(indexes) < 2 {
			continue
		}
		spec, _ := findNamedSessionSpec(cfg, cityName, identity)
		winner := indexes[0]
		for _, idx := range indexes[1:] {
			if namedSessionBeadWinsCanonicalRepair(openBeads[idx], openBeads[winner], spec.SessionName) {
				winner = idx
			}
		}
		winnerSessionName := strings.TrimSpace(openBeads[winner].Metadata["session_name"])
		for _, idx := range indexes {
			if idx == winner {
				continue
			}
			b := openBeads[idx]
			oldSessionName := strings.TrimSpace(b.Metadata["session_name"])
			if oldSessionName != "" && oldSessionName != winnerSessionName &&
				!stopRuntimeBeforeSessionBeadMutation(cityPath, store, sp, cfg, b, "duplicate named session", rec, stderr) {
				continue
			}
			batch := session.CellInto(b.ID, b.Metadata, session.ActorController, session.DispEvent{Kind: session.EvRetire}, now, session.RetireNamedSessionPatch(now, "duplicate-repair", identity))
			if setMetaBatch(sessionFrontDoor(store), b.ID, batch, stderr) != nil {
				continue
			}
			if err := sessionFrontDoor(store).SetStatusOpen(b.ID); err != nil {
				fmt.Fprintf(stderr, "session beads: archiving duplicate named session %s: %v\n", b.ID, err) //nolint:errcheck
				continue
			}
			reassignWorkAssignedToRetiredSessionBead(sw.Legs(), store, b, openBeads[winner].ID, stderr)
			reassignStateAssignedToRetiredSessionBead(store, b.ID, openBeads[winner].ID, now, stderr)
			if b.Metadata == nil {
				b.Metadata = make(map[string]string, len(batch))
			}
			for k, v := range batch {
				b.Metadata[k] = v
			}
			b.Status = "open"
			openBeads[idx] = b
			if oldSessionName != "" {
				delete(bySessionName, oldSessionName)
				delete(indexBySessionName, oldSessionName)
			}
		}
		winnerBead := openBeads[winner]
		if sn := strings.TrimSpace(winnerBead.Metadata["session_name"]); sn != "" {
			bySessionName[sn] = winnerBead
			indexBySessionName[sn] = winner
		}
	}
	return openBeads
}

// retireDuplicateConfiguredNamedSessionRows is the ReconcileSession form of
// retireDuplicateConfiguredNamedSessionBeads: it retires all-but-the-winner
// duplicate configured-named-session rows, expressed on the tick's row feed. The
// grouping predicate, winner rule, runtime-stop-before-mutation, front-door
// retire writes, and work/state reassignment are byte-identical to the raw form
// (via the equivalence-proven Info twins); only the working set differs (rows in
// place of raw beads, with the circuit carried through untouched) and the dead
// bySessionName/indexBySessionName maps — used only by the raw form's sync caller
// — are dropped. The retired loser's row Info is advanced by the RetireNamedSessionPatch
// fold (Closed stays false: the raw form re-asserts Status="open"). The raw form
// survives for the class-(c) sync path. TestRetireDuplicateRowsMatchesBeads pins
// the both-ways equivalence.
func retireDuplicateConfiguredNamedSessionRows(
	cityPath string,
	store beads.Store,
	sw *SeatWork,
	sp runtime.Provider,
	cfg *config.City,
	cityName string,
	rows []session.ReconcileSession,
	now time.Time,
	rec events.Recorder,
	stderr io.Writer,
) []session.ReconcileSession {
	if store == nil || cfg == nil {
		return rows
	}
	byIdentity := make(map[string][]int)
	for i := range rows {
		info := rows[i].Info
		if info.Closed || !isNamedSessionInfo(info) || !session.NamedSessionInfoContinuityEligible(info) {
			continue
		}
		identity := namedSessionIdentityInfo(info)
		if identity == "" {
			continue
		}
		if _, ok := findNamedSessionSpec(cfg, cityName, identity); !ok {
			continue
		}
		byIdentity[identity] = append(byIdentity[identity], i)
	}
	for identity, indexes := range byIdentity {
		if len(indexes) < 2 {
			continue
		}
		spec, _ := findNamedSessionSpec(cfg, cityName, identity)
		winner := indexes[0]
		for _, idx := range indexes[1:] {
			if namedSessionWinsCanonicalRepairInfo(rows[idx].Info, rows[winner].Info, spec.SessionName) {
				winner = idx
			}
		}
		winnerSessionName := strings.TrimSpace(rows[winner].Info.SessionNameMetadata)
		for _, idx := range indexes {
			if idx == winner {
				continue
			}
			info := rows[idx].Info
			oldSessionName := strings.TrimSpace(info.SessionNameMetadata)
			if oldSessionName != "" && oldSessionName != winnerSessionName &&
				!stopRuntimeBeforeSessionBeadMutationInfo(cityPath, store, sp, cfg, info, "duplicate named session", rec, stderr) {
				continue
			}
			batch := session.CellIntoInfo(info, session.ActorController, session.DispEvent{Kind: session.EvRetire}, now, session.RetireNamedSessionPatch(now, "duplicate-repair", identity))
			if setMetaBatch(sessionFrontDoor(store), info.ID, batch, stderr) != nil {
				continue
			}
			if err := sessionFrontDoor(store).SetStatusOpen(info.ID); err != nil {
				fmt.Fprintf(stderr, "session beads: archiving duplicate named session %s: %v\n", info.ID, err) //nolint:errcheck
				continue
			}
			reassignWorkAssignedToRetiredSessionInfo(sw.Legs(), store, info, rows[winner].Info.ID, stderr)
			reassignStateAssignedToRetiredSessionBead(store, info.ID, rows[winner].Info.ID, now, stderr)
			rows[idx].Info = rows[idx].Info.ApplyPatch(batch)
		}
	}
	return rows
}

func namedSessionBeadWinsCanonicalRepair(candidate, incumbent beads.Bead, canonicalSessionName string) bool {
	cg, cOK := strconv.Atoi(strings.TrimSpace(candidate.Metadata["generation"]))
	ig, iOK := strconv.Atoi(strings.TrimSpace(incumbent.Metadata["generation"]))
	if cOK == nil && iOK == nil && cg != ig {
		return cg > ig
	}
	if cOK == nil && iOK != nil {
		return true
	}
	if cOK != nil && iOK == nil {
		return false
	}
	cCanonical := strings.TrimSpace(candidate.Metadata["session_name"]) == canonicalSessionName
	iCanonical := strings.TrimSpace(incumbent.Metadata["session_name"]) == canonicalSessionName
	if cCanonical != iCanonical {
		return cCanonical
	}
	if !candidate.CreatedAt.Equal(incumbent.CreatedAt) {
		return candidate.CreatedAt.After(incumbent.CreatedAt)
	}
	return candidate.ID > incumbent.ID
}

// namedSessionWinsCanonicalRepairInfo is the session.Info form of
// namedSessionBeadWinsCanonicalRepair: generation int-compare (Info.Generation,
// the verbatim raw mirror), canonical-session-name tiebreak (SessionNameMetadata),
// CreatedAt, then ID — byte-identical to the raw form. Pinned by the classifier
// equivalence oracle.
func namedSessionWinsCanonicalRepairInfo(candidate, incumbent session.Info, canonicalSessionName string) bool {
	cg, cErr := strconv.Atoi(strings.TrimSpace(candidate.Generation))
	ig, iErr := strconv.Atoi(strings.TrimSpace(incumbent.Generation))
	if cErr == nil && iErr == nil && cg != ig {
		return cg > ig
	}
	if cErr == nil && iErr != nil {
		return true
	}
	if cErr != nil && iErr == nil {
		return false
	}
	cCanonical := strings.TrimSpace(candidate.SessionNameMetadata) == canonicalSessionName
	iCanonical := strings.TrimSpace(incumbent.SessionNameMetadata) == canonicalSessionName
	if cCanonical != iCanonical {
		return cCanonical
	}
	if !candidate.CreatedAt.Equal(incumbent.CreatedAt) {
		return candidate.CreatedAt.After(incumbent.CreatedAt)
	}
	return candidate.ID > incumbent.ID
}

func retireRemovedConfiguredNamedSessionBead(
	cityPath string,
	store beads.Store,
	sw *SeatWork,
	sp runtime.Provider,
	b beads.Bead,
	now time.Time,
	rec events.Recorder,
	stderr io.Writer,
) bool {
	if store == nil {
		return false
	}
	if !stopRuntimeBeforeSessionBeadMutation(cityPath, store, sp, nil, b, "removed named session", rec, stderr) {
		return false
	}
	batch := session.CellInto(b.ID, b.Metadata, session.ActorController, session.DispEvent{Kind: session.EvRetire}, now, session.RetireNamedSessionPatch(now, "removed-configured-named-session", namedSessionIdentity(b)))
	if setMetaBatch(sessionFrontDoor(store), b.ID, batch, stderr) != nil {
		return false
	}
	if err := sessionFrontDoor(store).SetStatusOpen(b.ID); err != nil {
		fmt.Fprintf(stderr, "session beads: archiving removed named session %s: %v\n", b.ID, err) //nolint:errcheck
		return false
	}
	out := unclaimWorkAssignedToRetiredSessionBead(sw.Legs(), store, b, retiredSessionFallbackRoute(b), stderr)
	strand(sw.stranded(), releaseSeatOfBead(b), "retired", out, now, stderr)
	cancelStateAssignedToRetiredSessionBead(store, b.ID, now, stderr)
	return true
}

func retiredSessionFallbackRoute(b beads.Bead) string {
	if route := strings.TrimSpace(b.Metadata["template"]); route != "" {
		return route
	}
	return strings.TrimSpace(b.Metadata["agent_name"])
}

// retiredSessionFallbackRouteInfo is the session.Info form of
// retiredSessionFallbackRoute: template first, agent_name fallback, read off the
// typed Info fields instead of the raw metadata map. Byte-identical to the raw
// form for the stranded-repair caller (the reconciler loop carries no raw bead).
func retiredSessionFallbackRouteInfo(info session.Info) string {
	if route := strings.TrimSpace(info.Template); route != "" {
		return route
	}
	return strings.TrimSpace(info.AgentName)
}

func sessionAssignmentIdentifiers(sessionBead beads.Bead) []string {
	return compactSessionAssignmentIdentifiers(sessionAssignmentIdentifierRaw(sessionBead))
}

// sessionAssignmentIdentifiersForConfig extends the persisted session-bead
// identifiers with the session's stable alias (stableAssignmentAliasForConfig),
// with the bare identity a requalified named session was renamed in place from
// (requalifiedPriorIdentityOfBead) and its named session's runtime name while
// the row keeps the bare form's (requalifiedSpecRuntimeName), and with the
// configured named-session identity when a recovered bead is missing identity
// metadata. Keep these additions aligned with sessionAssigneeMatches and
// compute_awake_bridge's AwakeSessionBead.Alias,
// AwakeSessionBead.RequalifiedFrom, AwakeSessionBead.RequalifiedRuntimeName and
// AwakeNamedSession fields.
func sessionAssignmentIdentifiersForConfig(sessionBead beads.Bead, cfg *config.City) []string {
	raw := append(sessionAssignmentIdentifierRaw(sessionBead), stableAssignmentAliasForConfig(sessionBead, cfg), requalifiedPriorIdentityOfBead(sessionBead, cfg),
		requalifiedSpecRuntimeName(sessionBead, cfg, config.EffectiveCityName(cfg, "")))
	if cfg == nil ||
		strings.TrimSpace(sessionBead.Metadata[namedSessionMetadataKey]) != "true" ||
		strings.TrimSpace(sessionBead.Metadata[namedSessionIdentityMetadata]) != "" {
		return compactSessionAssignmentIdentifiers(raw)
	}

	sessionName := strings.TrimSpace(sessionBead.Metadata["session_name"])
	if sessionName == "" {
		return compactSessionAssignmentIdentifiers(raw)
	}
	template := normalizedSessionTemplate(sessionBead, cfg)
	if template == "" {
		template = strings.TrimSpace(sessionBead.Metadata["template"])
	}
	cityName := config.EffectiveCityName(cfg, "")
	for i := range cfg.NamedSessions {
		identity := cfg.NamedSessions[i].QualifiedName()
		if identity == "" {
			continue
		}
		if config.NamedSessionRuntimeName(cityName, cfg.Workspace, identity) != sessionName {
			continue
		}
		backingTemplate := cfg.NamedSessions[i].TemplateQualifiedName()
		if template != "" && backingTemplate != "" && template != backingTemplate {
			continue
		}
		raw = append(raw, identity)
	}
	return compactSessionAssignmentIdentifiers(raw)
}

func sessionAssignmentIdentifierRaw(sessionBead beads.Bead) []string {
	return []string{
		strings.TrimSpace(sessionBead.ID),
		strings.TrimSpace(sessionBead.Metadata["session_name"]),
		strings.TrimSpace(sessionBead.Metadata[namedSessionIdentityMetadata]),
	}
}

// sessionAssignmentIdentifiersForConfigInfo is the session.Info form of
// sessionAssignmentIdentifiersForConfig: it reads the identity/name/template
// through typed Info fields (ConfiguredNamedSession, ConfiguredNamedIdentity,
// SessionNameMetadata, Template) instead of cracking the raw bead, staying
// byte-identical to the raw form (TestSessionClassifierInfoEquivalence pins it).
func sessionAssignmentIdentifiersForConfigInfo(info session.Info, cfg *config.City) []string {
	raw := append(sessionAssignmentIdentifierRawInfo(info), stableAssignmentAliasForConfigInfo(info, cfg), requalifiedPriorIdentityInfo(info, cfg),
		requalifiedSpecRuntimeNameInfo(info, cfg, config.EffectiveCityName(cfg, "")))
	if cfg == nil ||
		!info.ConfiguredNamedSession ||
		strings.TrimSpace(info.ConfiguredNamedIdentity) != "" {
		return compactSessionAssignmentIdentifiers(raw)
	}

	sessionName := strings.TrimSpace(info.SessionNameMetadata)
	if sessionName == "" {
		return compactSessionAssignmentIdentifiers(raw)
	}
	template := normalizedSessionTemplateInfo(info, cfg)
	if template == "" {
		template = strings.TrimSpace(info.Template)
	}
	cityName := config.EffectiveCityName(cfg, "")
	for i := range cfg.NamedSessions {
		identity := cfg.NamedSessions[i].QualifiedName()
		if identity == "" {
			continue
		}
		if config.NamedSessionRuntimeName(cityName, cfg.Workspace, identity) != sessionName {
			continue
		}
		backingTemplate := cfg.NamedSessions[i].TemplateQualifiedName()
		if template != "" && backingTemplate != "" && template != backingTemplate {
			continue
		}
		raw = append(raw, identity)
	}
	return compactSessionAssignmentIdentifiers(raw)
}

func sessionAssignmentIdentifierRawInfo(info session.Info) []string {
	return []string{
		strings.TrimSpace(info.ID),
		strings.TrimSpace(info.SessionNameMetadata),
		strings.TrimSpace(info.ConfiguredNamedIdentity),
	}
}

// stableAssignmentAliasForConfig returns the session's alias when it is a
// stable ownership identity, and "" otherwise. A session claims work under its
// alias first (session.AssigneeIdentifier, `gc hook --claim`), so a namepool
// member ("rig/furiosa"), a canonical singleton pool member, or an aliased
// manual session owns alias-form work, and the awake set, drain guards and
// pool reuse guard must all see it.
//
// A rebinding numeric pool slot is the exception: the controller hands it to
// the next occupant, so slot-form ownership must never keep a session alive
// (TestAssignmentGuardsIgnoreTransientPoolSlotAliases). Current pool beads of
// that shape carry no alias at all; this filter covers legacy beads that still
// do. A namepool member also records pool_slot, so the slot marker alone cannot
// tell the two apart — the configured agent decides. When the agent cannot be
// resolved the alias is dropped, keeping the narrower pre-alias behavior.
func stableAssignmentAliasForConfig(sessionBead beads.Bead, cfg *config.City) string {
	alias := strings.TrimSpace(sessionBead.Metadata["alias"])
	if alias == "" || !isPoolManagedSessionBead(sessionBead) || strings.TrimSpace(sessionBead.Metadata["pool_slot"]) == "" {
		return alias
	}
	if !poolSlotAliasIsStable(findAgentByTemplate(cfg, normalizedSessionTemplate(sessionBead, cfg))) {
		return ""
	}
	return alias
}

// stableAssignmentAliasForConfigInfo is the session.Info form of
// stableAssignmentAliasForConfig.
func stableAssignmentAliasForConfigInfo(info session.Info, cfg *config.City) string {
	alias := strings.TrimSpace(info.Alias)
	if alias == "" || !isPoolManagedSessionInfo(info) || strings.TrimSpace(info.PoolSlot) == "" {
		return alias
	}
	if !poolSlotAliasIsStable(findAgentByTemplate(cfg, normalizedSessionTemplateInfo(info, cfg))) {
		return ""
	}
	return alias
}

// poolSlotAliasIsStable reports whether a slotted pool member of cfgAgent
// carries a stable alias (namepool name, canonical singleton) rather than a
// rebinding numeric slot. An unresolvable agent is treated as rebinding.
func poolSlotAliasIsStable(cfgAgent *config.Agent) bool {
	return cfgAgent != nil && !usesTransientPoolSlotIdentity(cfgAgent)
}

// sessionAssignmentIdentifiersInfo is the session.Info form of
// sessionAssignmentIdentifiers (no configured-named fallback): the deduped
// {ID, session_name, configured_named_identity} identifier set read off Info,
// byte-identical to the raw form. Pinned by the classifier equivalence oracle.
func sessionAssignmentIdentifiersInfo(info session.Info) []string {
	return compactSessionAssignmentIdentifiers(sessionAssignmentIdentifierRawInfo(info))
}

func compactSessionAssignmentIdentifiers(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	identifiers := make([]string, 0, len(raw))
	for _, id := range raw {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		identifiers = append(identifiers, id)
	}
	return identifiers
}

// classStoreCandidate is one leg of a census fan-out, paired with the store-ref
// label the controller records for beads it owns. The legs, their order and
// their error policy come from Plan(Census) (census_residency.go); the ref
// vocabulary is the arm's.
//
// onError travels with the leg so a consumer that wants to distinguish "a rig
// went dark" from "the binding went dark" can. Today every arm folds either into
// the same partial flag, which is the SAFE direction for all of them — a partial
// census means retain rather than reap — so no arm reads it yet.
type classStoreCandidate struct {
	store   beads.Store
	ref     string
	onError storeref.ErrPolicy
}

// sweepAssignedWorkLegs runs visit over legs in plan order — the city work
// store, every serving rig, then every relocated class binding.
//
// It is the one place the unclaim/reassign/drain-ack family gets its stores, so
// "release reads the stores the claim can land in" is true by construction
// rather than by four lists that have to be kept in step. The binding goes LAST
// because it is the ledger of last resort, the same order the claim reaches it
// in (claim_class_route.go escalates off the work store).
//
// These sweeps are VOID and their callers have no error channel, so a leg whose
// read fails is logged by visit and the pass continues — deliberately NOT the
// resolver's fail-loud policy, because the alternative on a best-effort
// idempotent sweep is releasing less on this tick and no diagnosis at all.
func sweepAssignedWorkLegs(legs WorkLegs, stderr io.Writer, visit func(index int, s beads.Store)) {
	if err := legs.unusable(); err != nil {
		// A refused city: its infrastructure classes answer nothing, and a
		// work-only sweep would release from the wrong ledger. Say so — the
		// refusal names the remedy, and a release pass that silently did
		// nothing is indistinguishable from one that found nothing.
		fmt.Fprintf(stderr, "session beads: no assigned-work leg set for this city: %v\n", err) //nolint:errcheck
		return
	}
	index := 0
	legs.each(func(s beads.Store) {
		visit(index, s)
		index++
	})
}

// unclaimResult reports the outcome of one unassign sweep over a retired
// session bead's owned work: Released counts release attempts that completed
// without error, Failed counts ReleaseWorkBead errors (already logged per item
// to stderr). Released is deliberately NOT a count of writes — on the legacy
// tiers, a release whose snapshot went stale (the work was re-claimed by a live
// worker before the write) correctly performs no write and reports no error,
// and is counted here with the ones that did write. Both mean the same thing
// to every caller: this session no longer holds that work. Only Failed
// distinguishes the case where that is still unknown, which includes every
// conflict on the revision-guarded release: it cannot tell a re-claim from an
// unrelated write, so the item counts as Failed and is left to the next
// sweep's fresh snapshot. Void callers (named-session retirement, closed-
// session release) ignore it; the stranded-repair path reads Failed to avoid
// reporting a clean repair — or closing the session bead — when an unassign did
// not land, so a stale-assignee item is not masked behind a "repaired" close.
// Held counts the claims kept because their gc.detached probe did not attest
// the runtime dead: work that may still run, which keeps the session bead open
// for the stranded repair as a failed unassign does.
type unclaimResult struct {
	Released int
	Failed   int
	Held     int
}

// unclaimWorkAssignedToRetiredSessionBead detaches every work bead a retired
// session still owns, across the leg set sweepAssignedWorkLegs resolves.
//
// The binding is one of those legs on every caller now, which it was not before:
// the reconciler leads with the sessions-class store (on a converged split, the
// binding itself), while `gc session close` and the stranded-repair sweep lead
// with the WORK store and used to hand the leg in by hand — or, in the Info
// twin's case, not at all. A claim claim_class_route.go routed into the binding
// was released by nothing on those paths, and a session that died without
// drain-ack stranded it until an operator ran `gc bd release-if-current`
// (ga-j4ob9).
func unclaimWorkAssignedToRetiredSessionBead(
	legs WorkLegs,
	store beads.Store,
	sessionBead beads.Bead,
	fallbackRoute string,
	stderr io.Writer,
) ReleaseOutcome {
	return unclaimWorkAssignedToRetiredSessionBeadVia(legs, store, sessionBead, fallbackRoute, nil, stderr)
}

// unclaimWorkAssignedToRetiredSessionBeadVia is unclaimWorkAssignedToRetiredSessionBead
// with the store the session bead lives in, where the claim back-channel is
// cleared. `gc session close` reads its work through the work store but
// resolves the session through the sessions-class store; clearing the claim
// back-channel through the work store looked the session bead up where it
// does not live, so the close logged "clearing current claim on retired
// session ...: getting bead ...: bead not found" and left
// current_claim_bead_id stamped on the closed session.
//
// preserve names assignees the release leaves alone: work held under them is
// not this session's to release, so it is neither released nor kept as
// stranded. `gc session close` passes a still-configured named session's
// stable addresses, which the identity's next session serves; nil releases
// under every identity the bead persisted.
func unclaimWorkAssignedToRetiredSessionBeadVia(
	legs WorkLegs,
	sessionStore beads.Store,
	sessionBead beads.Bead,
	fallbackRoute string,
	preserve []string,
	stderr io.Writer,
) ReleaseOutcome {
	if sessionStore == nil || strings.TrimSpace(sessionBead.ID) == "" {
		return ReleaseOutcome{}
	}
	if stderr == nil {
		stderr = io.Discard
	}
	// The retired session is losing every bead it owns, so its claim
	// back-channel must stop naming one. Cleared BEFORE the releases: a stale
	// stamp is only dangerous once the work is detached, and clearing first
	// means a release that fails mid-fan-out still leaves no session pointing at
	// a bead it may no longer own.
	if err := clearSessionCurrentClaim(sessionStore, sessionBead.ID); err != nil {
		fmt.Fprintf(stderr, "session beads: clearing current claim on retired session %s: %v\n", sessionBead.ID, err) //nolint:errcheck
	}
	scope := releaseScopeOwn(sessionBead).except(assigneePreserveSet(preserve))
	seat := releaseSeatOfBead(sessionBead)
	seat.fallback = fallbackRoute // "" keeps whatever routing each claim carries
	out, err := ReleaseClaims(seatWorkFor(legs, scope), scope, seat, releaseRetired, ReleaseOpts{})
	logRelease(stderr, "retired", sessionBead.ID, out, err)
	return out
}

// releaseDrainAckClaims gives back every in_progress WORK bead this session
// still holds when it acknowledges drain, except the claims it keeps as the
// seat's started work (releaseDrainAck's policy, PHASE1-2 §6.5).
//
// Drain-ack means "I am done and I hold nothing." A session that reaches it
// still holding an in_progress claim its started records do not name never
// executed that claim — the correct worker contract orders drain-ack strictly
// after `gc bd close` — so the claim is parked work no one will run. Releasing it here makes "a session ends its last
// turn holding an unexecuted claim" structurally unrepresentable at the one place
// every ephemeral worker already terminates.
//
// It differs from unclaimWorkAssignedToRetiredSessionBead in exactly one way,
// and the difference is load-bearing: only in_progress is swept. Continuation
// preassignment writes an assignee onto OPEN siblings so they stay with the live
// context, and sweeping those would undo the preassignment the session's own
// claim just made. Everything else — the residency-correct leg set, the CAS,
// the session/mail exclusions — is deliberately the same machinery, because a
// second implementation of "release this session's work" is a second chance to
// disagree with the first.
//
// The leg set is sweepAssignedWorkLegs' — the same one the retired-session
// sweep reads, which is the point: "demand and sweep read the same stores" holds
// by construction, and a graph-resident claim is released here by the same leg
// that would have released it there. budget bounds the whole pass; see
// drainAckReleaseBudget for why drain-ack in particular must not wait on a slow
// store.
//
// With refuseStarted (a seat acking its own drain), it refuses the whole pass
// when the seat holds a claim the release keeps as started: it releases
// nothing and returns those claims' IDs. The check is the pass's own read,
// under its budget: one scan, one deadline.
func releaseDrainAckClaims(legs WorkLegs, sessionBead beads.Bead, refuseStarted bool, budget time.Duration, stderr io.Writer) []string {
	if stderr == nil {
		stderr = io.Discard
	}
	spent := func() {
		fmt.Fprintf(stderr, "session beads: held-claim release for draining session %s ran out of its %s budget; remaining legs are left to the dead-assignee sweep\n", sessionBead.ID, budget) //nolint:errcheck
	}
	if budget <= 0 {
		spent()
		return nil
	}
	scope := releaseScopeOwn(sessionBead)
	sw := seatWorkFor(legs, scope)
	out, err := ReleaseClaims(sw, scope, releaseSeatOfBead(sessionBead), releaseDrainAck, ReleaseOpts{Deadline: time.Now().Add(budget), RefuseStarted: refuseStarted})
	if out.Refused {
		// The refusal releases nothing, but a leg read that failed alongside
		// it is still a fault worth naming.
		logRelease(stderr, "draining", sessionBead.ID, out, err)
		held := make([]string, 0, len(out.Kept))
		for _, c := range out.Kept {
			held = append(held, c.bead.ID)
		}
		return held
	}
	if slices.ContainsFunc(out.Failed, func(c seatWorkHit) bool { return out.Why[c.bead.ID] == failedBudget }) {
		spent()
	}
	logRelease(stderr, "draining", sessionBead.ID, out, err)
	return nil
}

// logRelease reports what a release could not do: a failed read, a failed
// write and a claim kept because no lane serves it.
func logRelease(stderr io.Writer, kind, sessionID string, out ReleaseOutcome, err error) {
	if err != nil {
		fmt.Fprintf(stderr, "session beads: releasing work held by %s session %s: %v\n", kind, sessionID, err) //nolint:errcheck
	}
	for _, c := range out.Failed {
		fmt.Fprintf(stderr, "session beads: releasing claim %s held by %s session %s: %s\n", c.bead.ID, kind, sessionID, out.Why[c.bead.ID]) //nolint:errcheck
	}
	for _, c := range out.Unserved() {
		fmt.Fprintf(stderr, "session beads: %s session %s keeps claim %s: no lane serves route %q\n", kind, sessionID, c.id, c.route) //nolint:errcheck
	}
}

// releaseUnexecutedClaimsOnKill gives back a killed pool seat's unexecuted
// claims before its slot close (owner ruling B1, CONTRACT C3 "Killed pool
// seats", rule 2), and only when the seat holds no started work.
//
// It is D5's machinery with the status filter set to open, and the difference
// from drain-ack is the point. A drain-ack says "I am done and I hold
// nothing", so an in_progress claim at ack time was never executed. A kill
// says nothing of the kind: it interrupts the seat, so in_progress work may be
// half-done, and only the seat that started it may resume it. A seat holding
// started work (in_progress, or open work it names as currently_processing_bead_id
// or current_claim_bead_id) therefore survives: nothing is released, so it keeps
// its whole context, including pre-assigned molecule siblings and their
// gc.continuation_group, and the close's live work read refuses. Otherwise
// every lane-visible open claim (laneDirect) is released, with the
// seat's fallback route, as the close cascade and the stranded repair release
// it; a claim no lane would see stays assigned and keeps the seat. The gate
// and the release set are sw's rows as read: a stale started row only keeps
// the seat, an unreadable leg fails the gate and nothing is released, and each
// release is fenced on its row (on bd, `bd update --if-status --if-assignee`).
//
// The identities include the stable alias namepool and max_active_sessions = 1
// seats claim under (sessionAssignmentIdentifiersForConfig), the set the
// close's work read uses; a narrower set would leave alias claims assigned and
// the close refusing forever.
//
// The session bead is read live, so the identities and execution evidence are
// current, and the release runs only while that row is still a freeable killed
// row: a seat woken, attached or re-killed since the tick snapshot keeps its
// claims. That re-read is not a fence: a wake that lands mid-release can lose
// open claims the pass already listed. Open work with no execution evidence is
// what an idle seat holds, so the woken seat re-claims from the queue; started
// work is never touched.
func releaseUnexecutedClaimsOnKill(
	sw *SeatWork,
	store beads.Store,
	now time.Time,
	info session.Info,
	stderr io.Writer,
) {
	if store == nil || strings.TrimSpace(info.ID) == "" {
		return
	}
	if stderr == nil {
		stderr = io.Discard
	}
	sessionBead, err := liveBeadRead(store, info.ID)
	if err != nil {
		// Nothing is released; the close's live work read then finds the
		// claims still assigned and refuses, and the next tick retries.
		fmt.Fprintf(stderr, "session beads: reading killed session %s before releasing its unexecuted claims: %v\n", info.ID, err) //nolint:errcheck
		return
	}
	if sessionBead.Status == "closed" ||
		strings.TrimSpace(sessionBead.Metadata["sleep_reason"]) != string(session.SleepReasonKilled) ||
		!isPoolSessionSlotFreeable(sessionBead, now) {
		return
	}
	out, err := ReleaseClaims(sw, releaseScopeOfBead(sessionBead, sw.Legs().cfg), releaseSeatOfBead(sessionBead), releaseKilledSeat, ReleaseOpts{})
	if err != nil {
		fmt.Fprintf(stderr, "session beads: checking killed session %s for started work: %v; releasing nothing\n", sessionBead.ID, err) //nolint:errcheck
		return
	}
	// The kept claims hold the open seat, whose close's work read refuses:
	// nothing is stranded while the row is open.
	logRelease(stderr, "killed", sessionBead.ID, out, nil)
}

// killedSeatSnapshotHasRoutedClaim reports whether the tick's assigned-work
// snapshot shows an open claim with a route (gc.routed_to or gc.run_target)
// held by one of info's identities. Without one the pool-slot close skips
// the release, so a surviving killed seat costs no store reads per tick; the
// close's work read still decides. A routeless claim (a plain task assigned
// directly) is never released (laneDirect): it keeps the seat until it is
// ready and the assigned-work wake restarts it. A routed claim no lane serves
// is kept too.
func killedSeatSnapshotHasRoutedClaim(cfg *config.City, assigned []beads.Bead, info session.Info) bool {
	identities := make(map[string]bool)
	for _, id := range sessionAssignmentIdentifiersForConfigInfo(info, cfg) {
		identities[id] = true
	}
	for _, b := range assigned {
		routed := strings.TrimSpace(b.Metadata[beadmeta.RoutedToMetadataKey]) != "" || strings.TrimSpace(b.Metadata[beadmeta.RunTargetMetadataKey]) != ""
		if b.Status == "open" && identities[strings.TrimSpace(b.Assignee)] && routed {
			return true
		}
	}
	return false
}

func reassignWorkAssignedToRetiredSessionBead(
	legs WorkLegs,
	store beads.Store,
	retiredSession beads.Bead,
	newSessionID string,
	stderr io.Writer,
) {
	if store == nil || strings.TrimSpace(retiredSession.ID) == "" || strings.TrimSpace(newSessionID) == "" {
		return
	}
	if stderr == nil {
		stderr = io.Discard
	}
	// The work moves to newSessionID, which stamps its own claim back-channel on
	// its next hook tick. The RETIRED session must stop naming the bead now:
	// `gc hook current` is how a formula step names the bead it closes, and a
	// retired session left pointing at reassigned work would close the successor's
	// bead out from under it.
	if err := clearSessionCurrentClaim(store, retiredSession.ID); err != nil {
		fmt.Fprintf(stderr, "session beads: clearing current claim on retired session %s: %v\n", retiredSession.ID, err) //nolint:errcheck
	}
	identifiers := sessionAssignmentIdentifiers(retiredSession)
	seen := make(map[string]struct{})
	sweepAssignedWorkLegs(legs, stderr, func(storeIndex int, ownerStore beads.Store) {
		wa := workAssignmentForStore(beads.WorkStore{Store: ownerStore})
		for _, status := range []string{"open", "in_progress"} {
			for _, assignee := range identifiers {
				work, err := wa.OpenAssignedTo(assignee, status, beads.TierBoth, true)
				if err != nil {
					fmt.Fprintf(stderr, "session beads: listing work assigned to retired session %s via %q: %v\n", retiredSession.ID, assignee, err) //nolint:errcheck
					continue
				}
				for _, item := range work {
					if session.IsSessionBeadOrRepairable(item) {
						continue
					}
					key := strconv.Itoa(storeIndex) + "\x00" + item.ID
					if _, ok := seen[key]; ok {
						continue
					}
					seen[key] = struct{}{}
					if err := wa.ReassignWorkBead(item, newSessionID); err != nil {
						fmt.Fprintf(stderr, "session beads: reassigning work %s from retired session %s to %s: %v\n", item.ID, retiredSession.ID, newSessionID, err) //nolint:errcheck
					}
				}
			}
		}
	})
}

// reassignWorkAssignedToRetiredSessionInfo is the session.Info form of
// reassignWorkAssignedToRetiredSessionBead: the session-side identity read routes
// through sessionAssignmentIdentifiersInfo (equivalence-proven), while the
// work-store fan-out and per-bead reassignment stay bead-shaped (ClassWork). It
// is byte-identical to the raw form; the raw form survives for the sync path.
func reassignWorkAssignedToRetiredSessionInfo(
	legs WorkLegs,
	store beads.Store,
	retiredSession session.Info,
	newSessionID string,
	stderr io.Writer,
) {
	if store == nil || strings.TrimSpace(retiredSession.ID) == "" || strings.TrimSpace(newSessionID) == "" {
		return
	}
	if stderr == nil {
		stderr = io.Discard
	}
	// Same claim back-channel clear as the raw reassignment form above, so the
	// two stay byte-identical in the bead writes they emit.
	if err := clearSessionCurrentClaim(store, retiredSession.ID); err != nil {
		fmt.Fprintf(stderr, "session beads: clearing current claim on retired session %s: %v\n", retiredSession.ID, err) //nolint:errcheck
	}
	identifiers := sessionAssignmentIdentifiersInfo(retiredSession)
	seen := make(map[string]struct{})
	sweepAssignedWorkLegs(legs, stderr, func(storeIndex int, ownerStore beads.Store) {
		wa := workAssignmentForStore(beads.WorkStore{Store: ownerStore})
		for _, status := range []string{"open", "in_progress"} {
			for _, assignee := range identifiers {
				work, err := wa.OpenAssignedTo(assignee, status, beads.TierBoth, true)
				if err != nil {
					fmt.Fprintf(stderr, "session beads: listing work assigned to retired session %s via %q: %v\n", retiredSession.ID, assignee, err) //nolint:errcheck
					continue
				}
				for _, item := range work {
					if session.IsSessionBeadOrRepairable(item) {
						continue
					}
					key := strconv.Itoa(storeIndex) + "\x00" + item.ID
					if _, ok := seen[key]; ok {
						continue
					}
					seen[key] = struct{}{}
					if err := wa.ReassignWorkBead(item, newSessionID); err != nil {
						fmt.Fprintf(stderr, "session beads: reassigning work %s from retired session %s to %s: %v\n", item.ID, retiredSession.ID, newSessionID, err) //nolint:errcheck
					}
				}
			}
		}
	})
}

// unclaimWorkAssignedToRetiredSessionInfo releases every work bead a retired
// session still holds, as sw read it: one fenced release per row (the
// stranded repair runs inside a tick, which read every leg once). It clears
// the claim back-channel first, as the bead-shaped retirement sweep does.
//
// Failed counts a leg sw could not read as well as a release that errored:
// the stranded-repair caller reads it to avoid reporting a clean repair — or
// closing the session bead — when the work might still be assigned somewhere
// it never looked.
func unclaimWorkAssignedToRetiredSessionInfo(
	sw *SeatWork,
	store beads.Store,
	retiredSession session.Info,
	stderr io.Writer,
) unclaimResult {
	var res unclaimResult
	if store == nil || strings.TrimSpace(retiredSession.ID) == "" {
		return res
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if err := clearSessionCurrentClaim(store, retiredSession.ID); err != nil {
		fmt.Fprintf(stderr, "session beads: clearing current claim on retired session %s: %v\n", retiredSession.ID, err) //nolint:errcheck
	}
	out, err := ReleaseClaims(sw, releaseScope(retiredSession, sw.Legs().cfg), releaseSeatOfInfo(retiredSession), releaseStrandedRepair, ReleaseOpts{})
	logRelease(stderr, "retired", retiredSession.ID, out, err)
	if err != nil {
		res.Failed++
	}
	res.Failed += len(out.Failed)
	res.Released = len(out.Released)
	res.Held = out.HeldDetached()
	return res
}

// strandedRepairConfirmGrace is the minimum age of the CURRENT stranding
// episode's stranded_event_emitted_at marker (stamped by
// emitSessionStrandedDiagnostic) before the reconciler will REPAIR — not merely
// diagnose — a stranded pool worker. The marker tracks CONTINUOUS non-liveness:
// clearStrandedEventMarker drops it on any alive observation, and when the seat
// parks on pre-assigned blocked work (ga-ylpbsy.16), so the window re-arms from
// zero each time the session recovers or parks. A single not-alive
// observation, or a worker that recovered and re-stranded, is never acted on
// until the NEW episode persists across the window, so a transient
// runtime-liveness glitch (or a recovered-then-cleanly-drained worker whose
// bd close is mid-flight) cannot clear a live claim. Mirrors the
// observe-before-act discipline of the idle-claim backstop (idleClaimNudgeGrace)
// and the #3630 suspend-confirm window.
const strandedRepairConfirmGrace = 2 * time.Minute

// strandedRepairCloseReason is the close_reason stamped on a session bead
// retired by the stranded-worker repair, distinguishing it from a clean drain
// (drained) or an idle recycle in the forensic record.
const strandedRepairCloseReason = "stranded-repair"

// repairStrandedPoolWorkerBead closes the divergence loop that
// emitSessionStrandedDiagnostic only reports: a pool session whose runtime
// exited while it still held in_progress work as assignee, leaving that work
// invisible to every actuator. It unassigns/reopens the stranded work (reusing
// unclaimWorkAssignedToRetiredSessionInfo so the bead returns to the routed
// queue with a run_target fallback) and closes the session bead so the slot
// frees and the pool reclaims the work.
//
// Confirmed CONTINUOUS non-liveness is the contract: it only reaches here on a
// pool session the reconciler already sees as not-alive (poolFreeable requires
// !target.alive) with a non-degraded store read (!storeQueryPartial), and it
// acts only once the CURRENT stranding episode's stranded_event_emitted_at
// marker has aged past strandedRepairConfirmGrace. Because clearStrandedEventMarker
// drops that marker on every alive observation, and when the seat parks
// (ga-ylpbsy.16), the marker cannot outlive the episode that stamped it: a seat
// a full pool's fallback stranded that parks again starts a brand-new marker on
// its next fallback, and a worker that stranded, was respawned on this same
// session bead, and recovered starts a brand-new marker if it re-strands, so a
// recovered-then-cleanly-drained worker (whose own bd close may be mid-flight
// during the brief poolFreeable && hasAssignedWork window) can never be repaired
// on a stale first-episode timestamp. An absent marker means no confirmed
// stranding episode is in progress (the diagnostic early-returned — no recorder,
// the detached-probe filter held every claim, or the session recovered or
// parked and cleared it), so the repair defers. The release probes each claim
// carrying gc.detached again: one whose probe does not attest its runtime dead
// stays assigned, and so does the session bead.
//
// The unassign step must land before the close: unclaimWorkAssignedToRetiredSessionInfo
// reports how many releases failed via unclaimResult. If any failed, the session
// bead is left OPEN and false returned — closing it would retire the session
// while work is still assigned to it (a stale-assignee item), masking the leak
// behind a "repaired" close. A failed release is retried on the next tick (the
// episode's marker is still aged and the session still not-alive), and the
// self-healing next-tick sweep is the backstop.
//
// Returns true only when it BOTH cleared the stranded work AND closed the session
// bead, so the caller mirrors MarkClosed onto the snapshot and prunes the
// worktree exactly as the clean close path does.
func repairStrandedPoolWorkerBead(
	sw *SeatWork,
	store beads.Store,
	info session.Info,
	clk clock.Clock,
	stderr io.Writer,
) bool {
	if store == nil {
		return false
	}
	if stderr == nil {
		stderr = io.Discard
	}
	since := strings.TrimSpace(info.StrandedEventEmittedAt)
	if since == "" {
		return false // no confirmed stranding episode in progress — defer
	}
	first := parseRFC3339OrZero(since)
	now := clk.Now().UTC()
	if first.IsZero() || now.Sub(first) < strandedRepairConfirmGrace {
		return false // inside the confirmation window — defer the destructive clear
	}
	res := unclaimWorkAssignedToRetiredSessionInfo(sw, store, info, stderr)
	if res.Failed > 0 {
		// At least one unassign did not land. Do NOT close the session bead or
		// report a repair: closing now would strand the still-assigned work
		// against a retired session. Leave the bead open so the next tick
		// re-attempts (episode marker still aged, session still not-alive).
		// The denominator counts every attempt, including releases that correctly
		// no-oped because the work had already moved to a live worker.
		fmt.Fprintf(stderr, "session beads: stranded-repair for %s deferred: %d of %d unassign(s) failed; leaving session bead open for retry\n", info.ID, res.Failed, res.Failed+res.Released) //nolint:errcheck
		return false
	}
	if res.Held > 0 {
		// A claim whose detached runtime may still run stays assigned, so the
		// session bead stays open with it: closed, the bead would leave work
		// that is not stranded assigned to a retired session. The repair
		// retries each tick, and the hold is logged rate-throttled
		// (detachedProbeAllowsOrphanRelease).
		return false
	}
	// A claim no lane serves stayed assigned (O5): the close completes, and
	// its cascade reports it stranded.
	return closeSeat(store, sw, info, closeWhy{reason: strandedRepairCloseReason, gate: closeReleasing}, now, stderr)
}

func reassignStateAssignedToRetiredSessionBead(store beads.Store, oldSessionID, newSessionID string, now time.Time, stderr io.Writer) {
	if store == nil || strings.TrimSpace(oldSessionID) == "" || strings.TrimSpace(newSessionID) == "" {
		return
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if err := sessionFrontDoor(store).ReassignWaits(oldSessionID, newSessionID); err != nil {
		fmt.Fprintf(stderr, "session beads: reassigning waits from retired session %s to %s: %v\n", oldSessionID, newSessionID, err) //nolint:errcheck
	}
	messaging := extmsgStoreOverSessions(beads.SessionStore{Store: store})
	if err := extmsg.ReassignSessionBindings(context.Background(), messaging, oldSessionID, newSessionID, now); err != nil {
		fmt.Fprintf(stderr, "session beads: reassigning external message bindings from retired session %s to %s: %v\n", oldSessionID, newSessionID, err) //nolint:errcheck
	}
	if err := extmsg.ReassignSessionParticipants(context.Background(), messaging, oldSessionID, newSessionID); err != nil {
		fmt.Fprintf(stderr, "session beads: reassigning external message participants from retired session %s to %s: %v\n", oldSessionID, newSessionID, err) //nolint:errcheck
	}
}

// retiredSessionCleanupLegBudget bounds each leg (waits, then external
// messaging) of cancelStateAssignedToRetiredSessionBead. Once the budget has
// passed, the waits leg issues no new store call and the external messaging
// leg starts no new removal; work already in flight (one CloseAll chunk, or
// one extmsg removal, which may itself make several store calls) finishes.
// What a cut-off leg leaves converges only where a backstop exists; see the
// helper's doc comment (participants and memberships have none).
const retiredSessionCleanupLegBudget = 10 * time.Second

// cancelStateAssignedToRetiredSessionBead cancels the waits and closes the
// external messaging bindings, participants and memberships of a retired
// session. Errors are written to stderr and never returned.
//
// The two legs run in that order under independent retiredSessionCleanupLegBudget
// deadlines, so a slow waits leg cannot starve the external messaging leg. The
// deadline comes from context.Background() here, not from a caller: the
// pending-create rollback chain carries no ctx, and its shutdown branch runs
// with an already-canceled one, yet the teardown must still run. A leg that
// returns an error after its own budget ended logs one "cut off" line naming
// the session, the leg and the budget; any other error keeps its ordinary line.
// A cut-off leg writes no cut-off marker; the closes it completed before the
// budget ended persist.
//
// What a cut-off leg leaves converges through these backstops:
//   - waits: the wake-state session-closed pass in prepareWaitWakeStateHooked
//     (cmd_wait.go) cancels a wait whose session is closed;
//   - bindings: extmsg.ReapStaleBindings, driven by tickReapStaleExtmsgBindings;
//   - participants and memberships: none. A truncated external messaging leg
//     leaves them, as any store error in it does, and the cut-off line is the
//     only signal.
func cancelStateAssignedToRetiredSessionBead(store beads.Store, sessionID string, now time.Time, stderr io.Writer) {
	if store == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if stderr == nil {
		stderr = io.Discard
	}
	sessFront := sessionFrontDoor(store)
	waitsCtx, cancelWaits := context.WithTimeout(context.Background(), retiredSessionCleanupLegBudget)
	_, capped, err := sessFront.CancelWaits(waitsCtx, sessionID, now)
	waitsCutOff := err != nil && waitsCtx.Err() != nil
	cancelWaits()
	if capped {
		stampWaitLookupCapDiagnostic(sessFront, sessionID, beads.LookupLimitError{
			Kind:  "wait",
			Label: "session:" + sessionID,
			Limit: waitLookupLimit,
		}, now, "retired-session-cleanup")
	}
	if waitsCutOff {
		logRetiredCleanupCutOff(stderr, sessionID, "waits", err)
	} else if err != nil {
		fmt.Fprintf(stderr, "session beads: canceling waits for retired session %s: %v\n", sessionID, err) //nolint:errcheck
	}
	sessions := beads.SessionStore{Store: store}
	extCtx, cancelExt := context.WithTimeout(context.Background(), retiredSessionCleanupLegBudget)
	defer cancelExt()
	if err := extmsg.CloseSessionBindings(extCtx, extmsgStoreOverSessions(sessions), sessions, sessionID, now); err != nil {
		if extCtx.Err() != nil {
			logRetiredCleanupCutOff(stderr, sessionID, "extmsg", err)
		} else {
			fmt.Fprintf(stderr, "session beads: closing external message bindings for retired session %s: %v\n", sessionID, err) //nolint:errcheck
		}
	}
}

// logRetiredCleanupCutOff writes the line for a cleanup leg that ended at its
// retiredSessionCleanupLegBudget.
func logRetiredCleanupCutOff(stderr io.Writer, sessionID, leg string, err error) {
	fmt.Fprintf(stderr, "session beads: retired session %s: %s leg cut off at its %s budget: %v\n", sessionID, leg, retiredSessionCleanupLegBudget, err) //nolint:errcheck
}

// retiredCleanup is cancelStateAssignedToRetiredSessionBead for a v2
// effect that closed its row (v5 C3; START-033): outside the linted effect
// files, since it writes the closed row's waits and bindings, never a
// session row.
type retiredCleanup struct {
	store beads.Store
	clock interface{ Now() time.Time }
}

func (r retiredCleanup) cleanup(id string) {
	cancelStateAssignedToRetiredSessionBead(r.store, id, r.clock.Now(), nil)
}

// clientProviderChat reports whether a session with this origin, running
// under agent, is a client's provider chat: a session projected as manual
// (templateParamsSessionOrigin) whose template is a provider's implicit agent,
// which it runs under only because that agent is named after the provider.
// POST /sessions with kind=provider creates one; discovery also projects as
// manual an ephemeral row of the agent with no pool, named or dependency-only
// marker (isLegacyManualSessionInfoForAgent). The chat has no agent identity
// of its own, so no agent_name is stamped on it; one would make every later
// read resolve it as kind "agent" (a pool member of the implicit agent)
// instead of the provider session its create reported. A chat that already
// carries agent_name keeps it: gc session new and a template start stamp one
// on the manual sessions they create for an implicit agent, which are agent
// sessions, and the two cannot be told apart.
func clientProviderChat(origin string, agent *config.Agent) bool {
	return origin == "manual" && agent != nil && agent.Implicit
}

// syncSessionBeadsWithSnapshotAndRigStores materializes configured desired sessions and retains existing
// manual sessions. Accepts desiredState (sessionName → TemplateParams) instead of
// map[string]TemplateParams, and uses runtime.Provider for liveness checks.
//
// configuredNames is the set of ALL configured agent session names (including
// suspended agents). Beads for names not in this set are marked "orphaned".
// Beads for names in configuredNames but not in desiredState are marked
// "suspended" (the agent exists in config but isn't currently runnable).
//
// When skipClose is true, orphan/suspended beads are NOT closed. This is
// used when the bead-driven reconciler is active — it handles drain/stop
// for orphan sessions before closing their beads.
//
// sw is the pass's read of the city's work legs, which the close guards and
// the retired-session sweeps read.
//
// Returns a map of session_name → bead_id for all open session beads after
// sync, and the updated snapshot.
func syncSessionBeadsWithSnapshotAndRigStores(
	cityPath string,
	sessStore beads.SessionStore,
	sw *SeatWork,
	desiredState map[string]TemplateParams,
	sp runtime.Provider,
	configuredNames map[string]bool,
	cfg *config.City,
	clk clock.Clock,
	rec events.Recorder,
	stderr io.Writer,
	skipClose bool,
	sessionBeads *sessionBeadSnapshot,
	recordPhase func(TraceSiteCode, string, time.Time, map[string]any),
) (map[string]string, *sessionBeadSnapshot) {
	// Session class typed at the boundary; the snapshot/repair/close helpers
	// below take the unwrapped beads.Store. Same underlying store value, behavior
	// unchanged.
	store := sessStore.Store
	if store == nil {
		return nil, nil
	}
	// The typed session front door is constructed once at this composition root
	// and threaded to the session-only leaves (setMeta/setMetaBatch/
	// closeFailedCreateBead/syncDesiredPoolSlots); the raw store stays for the
	// snapshot/Get and work-release/close residual. Same underlying store, so
	// every session bead write is byte-identical.
	sessFront := session.NewStore(sessStore)
	if stderr == nil {
		stderr = io.Discard
	}

	// Sync operates on raw beads (it mutates openBeads in place and reads raw
	// metadata), so it re-lists from the store every cycle now that the snapshot no
	// longer holds a raw half. Byte-identical to the old snapshot-reuse on the common
	// path; the reload-always delta is the same NDI-tolerated concurrent-writer
	// visibility the W-pool skew reload already introduced (the retired
	// snapshotOrLoadSessionBeads only re-listed on a same-cycle create skew).
	loadExistingStart := time.Now()
	existing, err := loadSessionBeads(store)
	// Record before the error return: under store pressure the slow scan is
	// also the one most likely to fail, so the failing case is the one the
	// trace most needs. len(existing) is 0 on the error path, which is correct.
	if recordPhase != nil {
		recordPhase(TraceSiteSessionSync, "sync_beads_and_update_index.load_existing", loadExistingStart, map[string]any{
			"existing_count": len(existing),
			"ok":             err == nil,
		})
	}
	if err != nil {
		fmt.Fprintf(stderr, "session beads: listing existing: %v\n", err) //nolint:errcheck
		return nil, sessionBeads
	}

	// Repair session beads with empty types. The gc:session label (used by
	// ListByLabel) is authoritative — if a bead has the label, it's a
	// session bead. Empty types can occur after bd schema migrations or
	// crashes that leave partially-written records.
	for i, b := range existing {
		if b.Type != "" || b.Status == "closed" {
			continue
		}
		if err := sessionFrontDoor(store).RepairType(b.ID); err != nil {
			fmt.Fprintf(stderr, "session beads: repairing type for %s: %v\n", b.ID, err) //nolint:errcheck
		} else {
			existing[i].Type = sessionBeadType
		}
	}

	// Index by session_name for O(1) lookup. Skip closed beads — a closed
	// bead is a completed lifecycle record, not a live session. If an agent
	// restarts after its bead was closed, we create a fresh bead.
	now := clk.Now().UTC()
	bySessionName := make(map[string]beads.Bead, len(existing))
	indexBySessionName := make(map[string]int, len(existing))
	openBeads := make([]beads.Bead, len(existing))
	copy(openBeads, existing)
	for i, b := range openBeads {
		if b.Status == "closed" || !isNamedSessionBead(b) || !isFailedCreateSessionBead(b) {
			continue
		}
		if closeSeat(store, sw, sessionInfoFromBead(b), closeWhy{reason: string(session.StateFailedCreate), gate: closeRollback}, now, stderr) {
			openBeads[i].Status = "closed"
		}
	}
	for i, b := range openBeads {
		if b.Status == "closed" {
			continue
		}
		if sn := strings.TrimSpace(b.Metadata["session_name"]); sn != "" {
			if incumbent, ok := bySessionName[sn]; ok {
				winner := canonicalDuplicateSessionBead(incumbent, b)
				bySessionName[sn] = winner
				if winner.ID == b.ID {
					indexBySessionName[sn] = i
				}
				continue
			}
			bySessionName[sn] = b
			indexBySessionName[sn] = i
		}
	}

	// Close duplicate open beads: only the canonical bead per session_name
	// (the one in bySessionName) should remain open. This prevents bead
	// accumulation when multiple beads are created for the same session
	// across restarts or config-drift cycles.
	for i, b := range openBeads {
		if b.Status == "closed" {
			continue
		}
		sn := b.Metadata["session_name"]
		if sn == "" {
			continue
		}
		canonical, ok := bySessionName[sn]
		if ok && canonical.ID != b.ID {
			if closeSeat(store, sw, sessionInfoFromBead(b), closeWhy{reason: "duplicate", gate: closeGated}, clk.Now().UTC(), stderr) {
				openBeads[i].Status = "closed"
			}
		}
	}

	// Track open bead IDs for the returned index.
	openIndex := make(map[string]string, len(desiredState))
	desiredNames := make(map[string]bool, len(desiredState))
	for sn := range desiredState {
		desiredNames[sn] = true
	}

	cityName := config.EffectiveCityName(cfg, filepath.Base(cityPath))
	var (
		visibleBySessionName map[string]beads.Bead
		visibleLoaded        bool
	)
	loadVisibleBySessionName := func() (map[string]beads.Bead, error) {
		if visibleLoaded {
			return visibleBySessionName, nil
		}
		loadVisibleStart := time.Now()
		open, err := loadSessionBeads(store)
		if err == nil {
			visibleBySessionName = indexSessionBeadsByName(open)
			visibleLoaded = true
		}
		// Record before the error return, for the same reason as the scan
		// above: a failing recovery scan is exactly the one worth timing.
		if recordPhase != nil {
			recordPhase(TraceSiteSessionSync, "sync_beads_and_update_index.load_visible_by_session_name", loadVisibleStart, map[string]any{
				"visible_count": len(visibleBySessionName),
				"ok":            err == nil,
			})
		}
		if err != nil {
			return nil, err
		}
		return visibleBySessionName, nil
	}

	blockedReconfiguredNamedIdentities := map[string]bool{}
	if cfg != nil {
		for i, b := range openBeads {
			if b.Status == "closed" || !isNamedSessionBead(b) {
				continue
			}
			identity := namedSessionIdentity(b)
			spec, ok := findNamedSessionSpec(cfg, cityName, identity)
			if !ok {
				continue
			}
			beadSessionName := strings.TrimSpace(b.Metadata["session_name"])
			if beadSessionName == spec.SessionName || keepsRequalifiedRuntimeName(b, cfg, cityName) {
				continue
			}
			// Canonical-singleton pool step-aside carve-out (ga-vixyn5.1): a
			// pool instance's runtime name always carries poolRuntimeNameSuffix
			// (session_name_lookup.go) so it never collides with the name a
			// configured named session reserves. FindCanonicalNamedSessionInfo's
			// alias pass legitimately adopts exactly this bead as canonical one
			// tick earlier; treating that adoption as a genuine reconfiguration
			// would contradict that decision instead of agreeing with it. The
			// close attempt below still runs unchanged for this shape -- it
			// already only closes an unassigned, stopped bead, and a no-work
			// adopted pool bead recycling as reconfigured is correct, not the
			// bug (TestK88_Observation_AdoptedPoolNamedBeadWithoutWorkIsClosedAsReconfigured).
			// Only the failure side effect changes: this identity must not
			// enter blockedReconfiguredNamedIdentities, since it was never a
			// real reconfiguration conflict to begin with. The step-aside name is
			// bounded exactly as poolRuntimeSessionName bounds it.
			carveOut := spec.Agent != nil && spec.Agent.UsesCanonicalSingletonPoolIdentity() && beadSessionName == boundSessionNameLength(spec.SessionName+poolRuntimeNameSuffix)
			if !closeSeatIfRuntimeStopped(store, sw, sp, sessionInfoFromBead(b), closeWhy{reason: "reconfigured", gate: closeGated}, now, stderr) {
				if !carveOut {
					blockedReconfiguredNamedIdentities[identity] = true
				}
				continue
			}
			existing[i].Status = "closed"
			openBeads[i].Status = "closed"
		}
		openBeads = retireDuplicateConfiguredNamedSessionBeads(
			cityPath, store, sw, sp, cfg, cityName, openBeads, bySessionName, indexBySessionName, now, rec, stderr,
		)
	}

	for sn, tp := range desiredState {
		agentCfg := templateParamsToConfig(tp)
		liveHash := runtime.LiveFingerprint(agentCfg)
		isConfiguredNamed := strings.TrimSpace(tp.ConfiguredNamedIdentity) != ""
		origin := templateParamsSessionOrigin(tp)

		agentName := tp.TemplateName
		// For pool instances, use the qualified instance name as the agent_name.
		poolSlot := tp.PoolSlot
		if poolSlot <= 0 {
			poolSlot = resolvePoolSlot(tp.InstanceName, tp.TemplateName)
		}
		if poolSlot > 0 {
			agentName = tp.InstanceName
		} else if tp.InstanceName != "" && tp.InstanceName != tp.TemplateName {
			agentName = tp.InstanceName
		}
		isManagedPool := origin == "ephemeral"
		isPoolInstance := poolSlot > 0
		// A transient pool slot is the LOGICAL instance name (tp.InstanceName,
		// b.Metadata["agent_name"]) and never an ownership identity, so the
		// fallbacks below must not resurrect it as one. Leaving managedAlias empty
		// is what disables the whole alias lane for these beads: the create arm
		// skips meta["alias"], needsAliasSync compares "" against an already-empty
		// alias, and needsManagedPoolAliasValidation requires a non-empty alias.
		//
		// Without this gate the create path's unaliasing survives exactly zero
		// production ticks — buildDesiredState hands sync a slot-form
		// InstanceName, sync writes it straight back, and the session starts from
		// a re-aliased bead (see TestPoolSlotStaysUnaliasedAcrossReconcileTicks).
		transientPoolSlot := usesTransientPoolSlotIdentity(findAgentByTemplate(cfg, tp.TemplateName))
		managedAlias := strings.TrimSpace(tp.Alias)
		if managedAlias == "" && isManagedPool && isPoolInstance && !transientPoolSlot {
			managedAlias = strings.TrimSpace(tp.InstanceName)
		}

		b, exists := bySessionName[sn]
		if !exists && isConfiguredNamed && blockedReconfiguredNamedIdentities[strings.TrimSpace(tp.ConfiguredNamedIdentity)] {
			// The old bead for this identity is still open awaiting close (it
			// has assigned work) -- do not mint or resurrect a second one at
			// its new/adopted name while it waits. An ALREADY-existing bead at
			// this exact session_name (e.g. the canonical-singleton pool
			// adopted shape handled above) is a different case and reaches the
			// refresh logic below unaffected: only creation is gated here,
			// never metadata refresh of a bead that already exists (ga-vixyn5.1).
			continue
		}
		if !exists && isConfiguredNamed {
			if liveBead, ok, freshErr := findOpenSessionBeadBySessionName(store, sn); freshErr != nil {
				fmt.Fprintf(stderr, "session beads: refreshing open bead for %s: %v\n", sn, freshErr) //nolint:errcheck
			} else if ok {
				b = liveBead
				exists = true
				bySessionName[sn] = liveBead
				openBeads = append(openBeads, liveBead)
				indexBySessionName[sn] = len(openBeads) - 1
			}
		}
		if !exists && isPoolInstance {
			visible, err := loadVisibleBySessionName()
			if err != nil {
				fmt.Fprintf(stderr, "session beads: reloading visible bead for %s: %v\n", sn, err) //nolint:errcheck
			} else if recovered, ok := visible[sn]; ok {
				b = recovered
				exists = true
				bySessionName[sn] = recovered
				fmt.Fprintf(stderr, "session beads: recovered visible owner %s for session_name %q from store\n", recovered.ID, sn) //nolint:errcheck
				for i, open := range openBeads {
					if open.Status == "closed" || open.ID == recovered.ID {
						continue
					}
					if strings.TrimSpace(open.Metadata["session_name"]) != sn {
						continue
					}
					if closeSeat(store, sw, sessionInfoFromBead(open), closeWhy{reason: "duplicate", gate: closeGated}, now, stderr) {
						openBeads[i].Status = "closed"
					}
				}
				openBeads = upsertOpenSessionBead(openBeads, indexBySessionName, recovered)
			}
		}
		if !exists && tp.ManualSession {
			// Manual entries retain sessions discovered during planning; they
			// are not create requests. A close can win before this fresh store
			// read. Never replace that terminal conversation with a new bead
			// carrying its old alias and runtime name.
			continue
		}
		if !exists && tp.NamedCanonicalOnly {
			// The canonical bead that made this on_demand session desired was
			// in the tick's snapshot, but the fresh read above found it gone:
			// an operator close won the race. Without work it is no longer
			// desired, so neither reopen nor mint a row, which would sit open
			// and asleep answering to the name until someone closed it again
			// (mc-58gr9). The next tick no longer materializes it.
			continue
		}
		state := syncSessionCachedState(sn, b, exists, sp)
		if !exists && isConfiguredNamed {
			extraMeta := startupKickoffReopenMetadata(tp.BoundStepID, now)
			if reopened, _, ok := reopenClosedConfiguredNamedSessionBead(cityPath, store, cfg, cityName, tp.ConfiguredNamedIdentity, sn, state, now, extraMeta, stderr); ok {
				b = reopened
				exists = true
				state = syncSessionCachedState(sn, b, exists, sp)
				bySessionName[sn] = reopened
				openBeads = append(openBeads, reopened)
				indexBySessionName[sn] = len(openBeads) - 1
			}
		}
		if exists && poolSlot <= 0 {
			if slot, err := strconv.Atoi(strings.TrimSpace(b.Metadata["pool_slot"])); err == nil && slot > 0 {
				poolSlot = slot
				isPoolInstance = true
				// Same rule on the exists-recovery lane: agent_name carries the slot
				// for a transient pool member, so reading it here would re-alias the
				// bead the moment a tick rediscovers pool_slot from the store rather
				// than from tp.
				if managedAlias == "" && !transientPoolSlot {
					if cfgAgent := findAgentByTemplate(cfg, tp.TemplateName); cfgAgent != nil && cfgAgent.UsesCanonicalSingletonPoolIdentity() {
						managedAlias = cfgAgent.QualifiedName()
					} else {
						managedAlias = strings.TrimSpace(b.Metadata["agent_name"])
					}
				}
			}
		}
		if !exists && isPoolInstance {
			// Identity lease, same as the planner's create path
			// (createPoolSessionBeadWithIdentifiers): this lane mints a
			// bead-scoped name too, so it must not mint a second generation
			// beside an open, unconfirmed create for the same slot identity —
			// that row may still own a box whose teardown has not been
			// confirmed (releaseRowOwnedRuntime, ga-vcjr9).
			leaseTemplate := tp.TemplateName
			if tp.RigName != "" && !strings.Contains(leaseTemplate, "/") {
				leaseTemplate = tp.RigName + "/" + leaseTemplate
			}
			if err := ensurePoolIdentityNotHeldByOpenRow(store, cfg, nil, leaseTemplate, agentName); err != nil {
				fmt.Fprintf(stderr, "session beads: not creating pool session for %s: %v\n", agentName, err) //nolint:errcheck
				continue
			}
		}
		if !exists {
			// Create a new session bead.
			createState := state
			if createState != "active" {
				createState = string(session.StateStartPending)
			}
			instanceToken := session.NewInstanceToken()
			meta := syncCreateMetadata(tp, sn, agentName, liveHash, createState, instanceToken, poolSlot, now)
			qualifiedTemplate := syncQualifiedTemplate(tp)
			createBead := func() (beads.Bead, error) {
				beadID, err := sessionFrontDoor(store).CreateSession(session.CreateSpec{
					Title:     agentName,
					AgentName: agentName,
					Metadata:  meta,
				})
				if err != nil {
					return beads.Bead{}, err
				}
				return store.Get(beadID)
			}
			var (
				newBead            beads.Bead
				createErr          error
				finalizeErr        error
				createdSessionName string
				created            bool
				blocked            bool
			)
			finalizeCreatedSessionName := func() {
				createdSessionName = strings.TrimSpace(newBead.Metadata["session_name"])
				if isPoolInstance {
					// Bead-ID scoped, same as the planner's create path
					// (createPoolSessionBeadWithIdentifiers): the runtime name
					// resolves back to its bead. ga-vcjr9's leak is closed by
					// releaseRowOwnedRuntime (a failed create's runtime is
					// torn down before its row may close) plus the identity
					// lease, not by reusing a name across generations.
					createdSessionName = PoolSessionName(qualifiedTemplate, newBead.ID)
					if err := sessFront.SetMarker(newBead.ID, "session_name", createdSessionName); err != nil {
						finalizeErr = err
						fmt.Fprintf(stderr, "session beads: setting pool session_name for %s: %v\n", agentName, err) //nolint:errcheck
						closeSeat(store, sw, sessionInfoFromBead(newBead), closeWhy{reason: string(session.StateFailedCreate), gate: closeRollback}, now, stderr)
						return
					}
					if newBead.Metadata == nil {
						newBead.Metadata = make(map[string]string, 1)
					}
					newBead.Metadata["session_name"] = createdSessionName
				}
				if createdSessionName == "" {
					createdSessionName = sn
				}
			}
			if managedAlias != "" {
				lockFn := func() error {
					if err := session.EnsureAliasAvailableWithConfigForOwner(sessStore, cfg, managedAlias, "", managedAlias); err != nil {
						fmt.Fprintf(stderr, "session beads: alias %q for %s unavailable: %v\n", managedAlias, agentName, err) //nolint:errcheck
						if isConfiguredNamed {
							createErr = err
							blocked = true
							return nil
						}
					} else {
						meta["alias"] = managedAlias
					}
					if isConfiguredNamed {
						if err := session.EnsureSessionNameAvailableWithConfigForOwner(sessStore, cfg, sn, "", managedAlias); err != nil {
							fmt.Fprintf(stderr, "session beads: session_name %q for %s unavailable: %v\n", sn, agentName, err) //nolint:errcheck
							createErr = err
							blocked = true
							return nil
						}
					}
					newBead, createErr = createBead()
					created = true
					if createErr == nil {
						finalizeCreatedSessionName()
					}
					return nil
				}
				var lockErr error
				if isConfiguredNamed {
					lockErr = session.WithCitySessionIdentifierLocks(cityPath, []string{managedAlias, sn}, lockFn)
				} else {
					lockErr = session.WithCitySessionAliasLock(cityPath, managedAlias, lockFn)
				}
				if lockErr != nil {
					fmt.Fprintf(stderr, "session beads: locking alias %q for %s: %v\n", managedAlias, agentName, lockErr) //nolint:errcheck
				}
			}
			if !created && !blocked {
				newBead, createErr = createBead()
				created = true
				if createErr == nil {
					finalizeCreatedSessionName()
				}
			}
			switch {
			case createErr != nil:
				fmt.Fprintf(stderr, "session beads: creating bead for %s: %v\n", agentName, createErr) //nolint:errcheck
			case finalizeErr != nil:
				continue
			default:
				desiredNames[createdSessionName] = true
				openIndex[createdSessionName] = newBead.ID
				openBeads = append(openBeads, newBead)
				bySessionName[createdSessionName] = newBead
				indexBySessionName[createdSessionName] = len(openBeads) - 1
				if liveAlias := strings.TrimSpace(meta["alias"]); liveAlias != "" && state == "active" {
					runtimeInfo, infoErr := sessFront.Get(newBead.ID)
					if infoErr != nil {
						fmt.Fprintf(stderr, "session beads: reading runtime identity for %s: %v\n", agentName, infoErr) //nolint:errcheck
					} else {
						runtimeInfo.SessionName = createdSessionName
						runtimeInfo.Alias = liveAlias
						if err := session.SyncRuntimeAlias(sp, runtimeInfo); err != nil {
							fmt.Fprintf(stderr, "session beads: syncing runtime alias %q for %s: %v\n", liveAlias, agentName, err) //nolint:errcheck
						}
					}
				}
			}
			continue
		}

		if isConfiguredNamed && (!isNamedSessionBead(b) || namedSessionIdentity(b) != tp.ConfiguredNamedIdentity) && !canRebindConfiguredNamedSession(b, tp.ConfiguredNamedIdentity, sn, tp.TemplateName) {
			// A row still stamped with the identity's prior (bare) form is
			// this same named session awaiting its in-place rename, not a
			// foreign claimant; the refresh below renames it
			// (gastownhall/gascity#5957).
			if spec, ok := findNamedSessionSpec(cfg, cityName, tp.ConfiguredNamedIdentity); !ok || !session.NamedSessionIdentityIsPriorForm(spec, namedSessionIdentity(b)) {
				fmt.Fprintf(stderr, "session beads: configured named session %q conflicts with live bead %s\n", tp.ConfiguredNamedIdentity, b.ID) //nolint:errcheck
				continue
			}
		}

		// Record existing open bead in index.
		openIndex[sn] = b.ID

		// Backfill/update metadata in a single batch. On Dolt-backed stores,
		// per-key writes are expensive enough to stall unrelated reconciler
		// work during city startup.
		batch := map[string]string{}
		aliasGuardedBatch := map[string]string{}
		queueMeta := func(key, value string) {
			batch[key] = value
		}
		queueAliasGuardedMeta := func(key, value string) {
			aliasGuardedBatch[key] = value
		}
		mergeAliasGuardedBatch := func() {
			for key, value := range aliasGuardedBatch {
				queueMeta(key, value)
			}
		}

		// Backfill template and pool_slot metadata for beads created
		// before Phase 2f. Also upgrade unqualified template names to
		// qualified form so the API can derive the rig.
		qualifiedTemplate := tp.TemplateName
		if tp.RigName != "" && !strings.Contains(tp.TemplateName, "/") {
			qualifiedTemplate = tp.RigName + "/" + tp.TemplateName
		}
		if b.Metadata["template"] == "" || (tp.RigName != "" && !strings.Contains(b.Metadata["template"], "/")) {
			queueMeta("template", qualifiedTemplate)
		}
		if b.Metadata["session_origin"] != origin {
			queueMeta("session_origin", origin)
		}
		if isManagedPool && b.Metadata[poolManagedMetadataKey] != boolMetadata(true) {
			queueMeta(poolManagedMetadataKey, boolMetadata(true))
		}
		if isConfiguredNamed {
			if b.Metadata[poolManagedMetadataKey] != "" {
				queueMeta(poolManagedMetadataKey, "")
			}
			if b.Metadata["pool_slot"] != "" {
				queueMeta("pool_slot", "")
			}
		}
		if managedAlias == "" && isManagedPool && !isPoolInstance && isPoolManagedSessionBead(b) {
			conflictAlias := strings.TrimSpace(b.Metadata[poolAliasConflictMetadataKey])
			if cfgAgent := findAgentByTemplate(cfg, tp.TemplateName); cfgAgent != nil && cfgAgent.UsesCanonicalSingletonPoolIdentity() && conflictAlias == cfgAgent.QualifiedName() {
				managedAlias = conflictAlias
			}
		}
		needsAliasSync := b.Metadata["alias"] != managedAlias
		// Configured named sessions never carry a pool slot (cleared above).
		// Backfilling here would re-derive one from a numeric name suffix
		// (deputy-2 -> 2) and flap the bead against that clear every tick.
		if !isConfiguredNamed && b.Metadata["pool_slot"] == "" {
			queuePoolSlotMeta := queueMeta
			if needsAliasSync && isManagedPool && isPoolInstance {
				queuePoolSlotMeta = queueAliasGuardedMeta
			}
			if tp.PoolSlot > 0 {
				queuePoolSlotMeta("pool_slot", strconv.Itoa(tp.PoolSlot))
			} else if slot := resolvePoolSlot(tp.InstanceName, tp.TemplateName); slot > 0 {
				queuePoolSlotMeta("pool_slot", strconv.Itoa(slot))
			}
		}
		existingAgentName := strings.TrimSpace(b.Metadata["agent_name"])
		legacyTemplateIdentity := agentName != "" &&
			agentName != tp.TemplateName &&
			(existingAgentName == tp.TemplateName || existingAgentName == targetBasename(tp.TemplateName))
		legacyNeedsConcreteIdentity := existingAgentName == "" || legacyTemplateIdentity
		if tp.WorkDir != "" {
			switch {
			case b.Metadata["work_dir"] == "":
				// Legacy active sessions are still running in their original
				// work_dir. Don't repoint metadata until the session stops.
				if !legacyNeedsConcreteIdentity || state != "active" {
					if legacyNeedsConcreteIdentity {
						queueAliasGuardedMeta("work_dir", tp.WorkDir)
					} else {
						queueMeta("work_dir", tp.WorkDir)
					}
				}
			case legacyNeedsConcreteIdentity && b.Metadata["work_dir"] != tp.WorkDir && state != "active":
				queueAliasGuardedMeta("work_dir", tp.WorkDir)
			}
		}
		if legacyNeedsConcreteIdentity && agentName != "" && !clientProviderChat(origin, findAgentByTemplate(cfg, tp.TemplateName)) {
			queueAliasGuardedMeta("agent_name", agentName)
		}
		if b.Metadata["dependency_only"] != boolMetadata(tp.DependencyOnly) {
			queueMeta("dependency_only", boolMetadata(tp.DependencyOnly))
		}
		if isConfiguredNamed {
			if b.Metadata[namedSessionMetadataKey] != boolMetadata(true) {
				queueMeta(namedSessionMetadataKey, boolMetadata(true))
			}
			if b.Metadata[namedSessionIdentityMetadata] != tp.ConfiguredNamedIdentity {
				queueMeta(namedSessionIdentityMetadata, tp.ConfiguredNamedIdentity)
			}
			if b.Metadata[namedSessionModeMetadata] != tp.ConfiguredNamedMode {
				queueMeta(namedSessionModeMetadata, tp.ConfiguredNamedMode)
			}
		} else {
			if b.Metadata[namedSessionMetadataKey] != "" {
				queueMeta(namedSessionMetadataKey, "")
			}
			if b.Metadata[namedSessionIdentityMetadata] != "" {
				queueMeta(namedSessionIdentityMetadata, "")
			}
			if b.Metadata[namedSessionModeMetadata] != "" {
				queueMeta(namedSessionModeMetadata, "")
			}
		}
		if b.Metadata["wake_mode"] != tp.WakeMode {
			queueMeta("wake_mode", tp.WakeMode)
		}
		// Backfill session_key for beads created before this fix, but not
		// under a process that may be running and own its id.
		if b.Metadata["session_key"] == "" &&
			tp.ResolvedProvider != nil && tp.ResolvedProvider.SessionIDFlag != "" &&
			!sessionStateMayBeRunning(state) {
			if key, err := session.GenerateSessionKey(); err == nil {
				queueMeta("session_key", key)
			}
		}
		if b.Metadata["continuation_epoch"] == "" {
			queueMeta("continuation_epoch", strconv.Itoa(session.DefaultContinuationEpoch))
		}
		// Refresh command, provider, and resume fields. The stored command is
		// used for `gc session attach` and — on legacy code paths — can act as
		// the authoritative command source for respawn. If agent config changes
		// (e.g., adding `[option_defaults] model = "opus"`, or switching the
		// agent's provider), the freshly resolved values differ from the stored
		// ones; sync here so the bead matches the current config. An empty
		// resolved command and a nil resolution are ignored to avoid clobbering
		// stored values when resolution fails transiently. A successful
		// resolution refreshes the provider projection, clearing the family and
		// resume fields it leaves empty (gc-rhp36, #8539); without it they
		// freeze at their creation-time provider after an agent.toml provider
		// switch while command alone follows.
		if tp.Command != "" && b.Metadata["command"] != tp.Command {
			queueMeta("command", tp.Command)
		}
		queueChangedResolvedProviderSessionMetadata(b.Metadata, queueMeta, tp.ResolvedProvider)

		// Update existing bead metadata.
		// live_hash is NOT updated here — it records what config the
		// session was STARTED with. The reconciler detects drift by
		// comparing started_config_hash / started_live_hash against
		// desired config.
		changed := false

		// Existing session beads use "state" as reconciler-owned runtime state
		// (awake/asleep/orphaned/suspended). Do not rewrite it here based only on
		// provider liveness, or sync and reconcile will flap the field every tick.

		if b.Metadata["close_reason"] != "" || b.Metadata["closed_at"] != "" {
			queueMeta("close_reason", "")
			queueMeta("closed_at", "")
			changed = true
		}

		applyBatch := func() {
			if len(batch) > 0 {
				batch["synced_at"] = now.Format("2006-01-02T15:04:05Z07:00")
				if setMetaBatch(sessFront, b.ID, batch, stderr) == nil {
					if b.Metadata == nil {
						b.Metadata = make(map[string]string, len(batch))
					}
					for k, v := range batch {
						b.Metadata[k] = v
					}
					if idx, ok := indexBySessionName[sn]; ok {
						openBeads[idx] = b
					}
					if aliasValue, ok := batch["alias"]; ok && state == "active" {
						runtimeInfo, infoErr := sessFront.Get(b.ID)
						if infoErr != nil {
							fmt.Fprintf(stderr, "session beads: reading runtime identity for %s: %v\n", agentName, infoErr) //nolint:errcheck
						} else {
							runtimeInfo.SessionName = sn
							runtimeInfo.Alias = aliasValue
							if err := session.SyncRuntimeAlias(sp, runtimeInfo); err != nil {
								fmt.Fprintf(stderr, "session beads: syncing runtime alias %q for %s: %v\n", aliasValue, agentName, err) //nolint:errcheck
							}
						}
					}
				}
				return
			}
			if changed {
				// Defensive fallback; current callers should always have queued at
				// least one metadata write when changed=true.
				setMeta(sessFront, b.ID, "synced_at", now.Format("2006-01-02T15:04:05Z07:00"), stderr) //nolint:errcheck
			}
		}
		clearAliasConflict := func() {
			wasConflicted := b.Metadata[poolAliasConflictMetadataKey] != "" ||
				b.Metadata[poolAliasConflictCountMetadataKey] != "" ||
				b.Metadata[poolAliasConflictAtMetadataKey] != ""
			if b.Metadata[poolAliasConflictMetadataKey] != "" {
				queueMeta(poolAliasConflictMetadataKey, "")
			}
			if b.Metadata[poolAliasConflictCountMetadataKey] != "" {
				queueMeta(poolAliasConflictCountMetadataKey, "")
			}
			if b.Metadata[poolAliasConflictAtMetadataKey] != "" {
				queueMeta(poolAliasConflictAtMetadataKey, "")
			}
			if wasConflicted {
				fmt.Fprintf(stderr, "session beads: clearing alias conflict for %s\n", agentName) //nolint:errcheck
			}
		}
		recordAliasConflict := func() {
			retryDeferredSingleton := false
			if cfgAgent := findAgentByTemplate(cfg, tp.TemplateName); cfgAgent != nil && cfgAgent.UsesCanonicalSingletonPoolIdentity() {
				retryDeferredSingleton = strings.TrimSpace(b.Metadata["alias"]) == "" &&
					strings.TrimSpace(b.Metadata[poolAliasConflictMetadataKey]) == managedAlias
			}
			if strings.TrimSpace(b.Metadata[poolAliasConflictMetadataKey]) == managedAlias &&
				strings.TrimSpace(b.Metadata[poolAliasConflictCountMetadataKey]) != "" &&
				!retryDeferredSingleton {
				return
			}
			count := 0
			if existing, err := strconv.Atoi(strings.TrimSpace(b.Metadata[poolAliasConflictCountMetadataKey])); err == nil && existing > 0 {
				count = existing
			}
			// A deferred singleton keeps retrying because the alias is expected to
			// free up when its current holder exits. When that never happens -- two
			// live sessions of a max_active_sessions=1 agent -- the retry has no
			// converging condition, and an unthrottled re-attempt rewrites this bead
			// on EVERY sync tick, forever. Observed in production: one session
			// reached 15,000+ conflict iterations and became the dominant writer to
			// the city event log (~68% of events), drowning the events window for
			// every other reader.
			//
			// Back off between attempts so an unresolvable conflict costs a bounded
			// number of writes instead of one per tick. Recovery is preserved: the
			// retry still fires, just on a widening interval, so a conflict that CAN
			// resolve still resolves.
			if retryDeferredSingleton && !deferredSingletonAliasRetryDue(
				b.Metadata[poolAliasConflictAtMetadataKey], count, now) {
				return
			}
			// This is a retry counter across build-time normalization and
			// sync-time alias recovery, not a one-increment-per-tick gauge.
			queueMeta(poolAliasConflictMetadataKey, managedAlias)
			queueMeta(poolAliasConflictCountMetadataKey, strconv.Itoa(count+1))
			queueMeta(poolAliasConflictAtMetadataKey, now.Format(time.RFC3339))
		}
		// Stable managed pool aliases are intentionally revalidated every sync
		// tick. Pool create holds the alias lock through persistence, but manual
		// sessions and legacy/pre-stamped beads can still introduce conflicts
		// outside that path; this O(pool sessions) check is the recovery point.
		needsManagedPoolAliasValidation := !needsAliasSync && managedAlias != "" && isManagedPool && isPoolInstance
		if needsAliasSync || needsManagedPoolAliasValidation {
			lockAlias := managedAlias
			if lockAlias == "" {
				lockAlias = strings.TrimSpace(b.Metadata["alias"])
			}
			appliedWithLock := false
			lockErr := session.WithCitySessionAliasLock(cityPath, lockAlias, func() error {
				var err error
				switch {
				case isConfiguredNamed:
					err = session.EnsureAliasAvailableWithConfigForOwner(sessStore, cfg, managedAlias, b.ID, tp.ConfiguredNamedIdentity)
				case isManagedPool && isPoolInstance:
					err = session.EnsureAliasAvailableWithConfigForOwner(sessStore, cfg, managedAlias, b.ID, managedAlias)
				default:
					err = session.EnsureAliasAvailableWithConfig(sessStore, cfg, managedAlias, b.ID)
				}
				if err != nil {
					recordAliasConflict()
					if needsManagedPoolAliasValidation ||
						(isManagedPool && strings.TrimSpace(b.Metadata["alias"]) != "" && strings.TrimSpace(b.Metadata["alias"]) != managedAlias) {
						queueMeta("alias", "")
					}
					fmt.Fprintf(stderr, "session beads: alias %q for %s unavailable: %v\n", managedAlias, agentName, err) //nolint:errcheck
				} else {
					clearAliasConflict()
					if needsAliasSync {
						for key, value := range session.UpdatedAliasMetadata(b.Metadata, managedAlias) {
							queueMeta(key, value)
						}
						queueAliasChangeDriftRebaseline(sessFront, b, tp, queueMeta, stderr)
					}
					mergeAliasGuardedBatch()
				}
				applyBatch()
				appliedWithLock = true
				return nil
			})
			if lockErr != nil {
				fmt.Fprintf(stderr, "session beads: locking alias %q for %s: %v\n", lockAlias, agentName, lockErr) //nolint:errcheck
			}
			if appliedWithLock {
				continue
			}
			if needsManagedPoolAliasValidation {
				applyBatch()
				continue
			}
		}
		if !needsAliasSync {
			clearAliasConflict()
			mergeAliasGuardedBatch()
		}
		applyBatch()
	}
	openBeads = syncDesiredPoolSlots(sessFront, desiredState, openBeads, indexBySessionName, cfg, now, stderr)

	// Classify and close beads with no matching desired entry.
	if !skipClose {
		for _, b := range openBeads {
			sn := b.Metadata["session_name"]
			if sn == "" {
				continue
			}
			if desiredNames[sn] {
				continue
			}
			if b.Status == "closed" {
				continue
			}
			if isNamedSessionBead(b) {
				identity := namedSessionIdentity(b)
				if identity != "" && (cfg == nil || config.FindNamedSession(cfg, identity) == nil) {
					// An identity that still matches two configured named
					// sessions (a bare leaf two bindings claim) resolves to
					// neither (gastownhall/gascity#5957): keep the row out of
					// the retire path and let the work-gated orphan handling
					// below decide — a live row with open assigned work stays.
					if candidates := config.NamedSessionBareCandidates(cfg, identity); len(candidates) >= 2 {
						names := make([]string, len(candidates))
						for i, c := range candidates {
							names[i] = c.QualifiedName()
						}
						fmt.Fprintf(stderr, "session beads: keeping %s: named identity %q matches %d configured named sessions (%s)\n", b.ID, identity, len(candidates), strings.Join(names, ", ")) //nolint:errcheck
					} else {
						if retireRemovedConfiguredNamedSessionBead(cityPath, store, sw, sp, b, now, rec, stderr) {
							if idx, ok := indexBySessionName[sn]; ok {
								openBeads[idx].Status = "open"
								if openBeads[idx].Metadata == nil {
									openBeads[idx].Metadata = map[string]string{}
								}
								fold := session.RetireNamedSessionPatch(now, "removed-configured-named-session", identity)
								maps.Copy(fold, session.Cell(openBeads[idx].Metadata, session.ActorController, session.DispEvent{Kind: session.EvRetire}, now).Fold())
								for k, v := range fold {
									openBeads[idx].Metadata[k] = v
								}
							}
						}
						continue
					}
				}
			}
			if preserveConfiguredNamedSessionBead(b, cfg, cityName) {
				continue
			}
			if spec, conflict, err := findConflictingNamedSessionSpecForBead(cfg, cityName, b); err != nil {
				fmt.Fprintf(stderr, "session beads: checking named-session conflict for %s: %v\n", b.ID, err) //nolint:errcheck
			} else if conflict {
				fmt.Fprintf(stderr, "session beads: live bead %s blocks configured named session %q; leaving it open\n", b.ID, spec.Identity) //nolint:errcheck
				continue
			}
			if configuredNames[sn] {
				if closeSeatIfRuntimeStopped(store, sw, sp, sessionInfoFromBead(b), closeWhy{reason: "suspended", gate: closeGated}, now, stderr) {
					if idx, ok := indexBySessionName[sn]; ok {
						openBeads[idx].Status = "closed"
					}
				}
			} else {
				if cfg != nil {
					template := strings.TrimSpace(b.Metadata["template"])
					if template != "" {
						if agentCfg := config.FindAgent(cfg, template); agentCfg != nil && !isEphemeralSessionBead(b) && config.FindNamedSession(cfg, template) == nil {
							fmt.Fprintf(stderr, "session beads: plain template session %s (%s) is no longer controller-managed; declare [[named_session]] to keep a canonical alias-backed session\n", b.ID, template) //nolint:errcheck
						}
					}
				}
				if closeSeatIfRuntimeStopped(store, sw, sp, sessionInfoFromBead(b), closeWhy{reason: "orphaned", gate: closeGated}, now, stderr) {
					if idx, ok := indexBySessionName[sn]; ok {
						openBeads[idx].Status = "closed"
					}
				}
			}
		}
	}

	// Re-list the snapshot from the store rather than rebuilding it from the local
	// openBeads slice. FLAGGED BEHAVIOR DELTA (the one W-delete sanctions): the old
	// build reflected sync's local slice; a fresh union list reflects the store. Every
	// sync mutation is persisted before it is locally mirrored, so on the single-writer
	// path the two are identical; the only difference is that a concurrent writer's
	// beads now become visible in the returned snapshot — the same NDI-tolerated
	// convergence class the reload-always at the head of this function already accepts.
	// On a re-list error (never on the old path, which could not fail) fall back to the
	// in-memory set via the in-package row projection so the return stays non-nil.
	snap, err := loadSessionBeadSnapshot(store)
	if err != nil {
		fmt.Fprintf(stderr, "session beads: reloading snapshot after sync (using in-memory set): %v\n", err) //nolint:errcheck
		snap = newSessionBeadSnapshotFromReconcileRows(session.ReconcileRowsFromBeads(openBeads))
	}
	return openIndex, snap
}

// syncCreateMetadata is the metadata of a new session row from the sync
// create arm: tp's resolved fields, sn as the desired session_name (a pool
// instance's pending name derives from its token instead), createState,
// and the pre-minted instanceToken. The allocator's named create writes the
// same metadata (AM7).
func syncCreateMetadata(tp TemplateParams, sn, agentName, liveHash, createState, instanceToken string, poolSlot int, now time.Time) map[string]string {
	origin := templateParamsSessionOrigin(tp)
	isConfiguredNamed := strings.TrimSpace(tp.ConfiguredNamedIdentity) != ""
	isManagedPool := origin == "ephemeral"
	isPoolInstance := poolSlot > 0
	meta := desiredSessionIdentity(sessionIdentityInputs{
		AgentName:         agentName,
		State:             createState,
		Generation:        session.DefaultGeneration,
		ContinuationEpoch: session.DefaultContinuationEpoch,
		InstanceToken:     instanceToken,
		PoolSlot:          poolSlot,
		// syncSessionBeads iterates configured agents, so agentName is
		// always a config-resolved identity — stamp the canonical record.
		ConfigResolved: true,
	})
	meta["live_hash"] = liveHash
	meta["session_origin"] = origin
	meta["synced_at"] = now.Format("2006-01-02T15:04:05Z07:00")
	if !isPoolInstance {
		meta["session_name"] = sn
	}
	if createState != "active" {
		meta["pending_create_claim"] = "true"
		meta["pending_create_started_at"] = pendingCreateStartedAtNow(now)
	}
	if tp.DependencyOnly {
		meta["dependency_only"] = boolMetadata(true)
	}
	if isManagedPool {
		meta[poolManagedMetadataKey] = boolMetadata(true)
	}
	// Generate session_key for providers that support --session-id.
	// Without this, transcript lookup falls back to workdir-based
	// matching which is ambiguous when multiple sessions share a dir.
	if tp.ResolvedProvider != nil && tp.ResolvedProvider.SessionIDFlag != "" {
		if key, err := session.GenerateSessionKey(); err == nil {
			meta["session_key"] = key
		}
	}
	if tp.WorkDir != "" {
		meta["work_dir"] = tp.WorkDir
	}
	if tp.WakeMode != "" {
		meta["wake_mode"] = tp.WakeMode
	}
	if isConfiguredNamed {
		meta[namedSessionMetadataKey] = boolMetadata(true)
		meta[namedSessionIdentityMetadata] = tp.ConfiguredNamedIdentity
		meta[namedSessionModeMetadata] = tp.ConfiguredNamedMode
		// Only seed the kickoff backstop's state when we have a
		// concrete bound step to track progress against (AC4): an
		// always-mode session awake on default demand alone has no
		// per-turn signal yet, so it stays out of scope for v1.
		if tp.BoundStepID != "" {
			meta[beadmeta.BoundStepIDMetadataKey] = tp.BoundStepID
			meta[startupKickoffStateKey] = startupKickoffStatePending
			meta[startupKickoffStartedAtKey] = now.UTC().Format(time.RFC3339)
			meta[startupKickoffAttemptsKey] = "0"
		}
	}
	// Store the qualified template name so the API can derive the
	// rig from it (e.g., "tower-of-hanoi/polecat" not just "polecat").
	qualifiedTemplate := syncQualifiedTemplate(tp)
	meta["template"] = qualifiedTemplate
	if poolSlot > 0 {
		// pool_slot is emitted by desiredSessionIdentity above (PoolSlot
		// passed in); only the pending pool session_name is hand-stamped.
		meta["session_name"] = pendingPoolSessionName(qualifiedTemplate, instanceToken)
	}
	// Store command and resume fields so gc session attach can
	// reconstruct the resume command from bead metadata alone.
	if tp.Command != "" {
		meta["command"] = tp.Command
	}
	if tp.ResolvedProvider != nil {
		stampResolvedProviderSessionMetadata(meta, tp.ResolvedProvider)
		if tp.ResolvedProvider.ResumeFlag != "" {
			meta["resume_flag"] = tp.ResolvedProvider.ResumeFlag
		}
		if tp.ResolvedProvider.ResumeStyle != "" {
			meta["resume_style"] = tp.ResolvedProvider.ResumeStyle
		}
		if tp.ResolvedProvider.ResumeCommand != "" {
			meta["resume_command"] = tp.ResolvedProvider.ResumeCommand
		}
		if tp.ResolvedProvider.SessionIDFlag != "" {
			meta["session_id_flag"] = tp.ResolvedProvider.SessionIDFlag
		}
	}
	return meta
}

// syncQualifiedTemplate qualifies tp's template with its rig.
func syncQualifiedTemplate(tp TemplateParams) string {
	if tp.RigName != "" && !strings.Contains(tp.TemplateName, "/") {
		return tp.RigName + "/" + tp.TemplateName
	}
	return tp.TemplateName
}

// queueAliasChangeDriftRebaseline moves a started session's config-drift
// baseline onto its post-rename config — pool and named sessions alike. An
// alias change re-renders the alias-derived pre_start, which would otherwise
// trip the reconciler's CoreFingerprint drift check and drain the session;
// a named session requalified in place (gastownhall/gascity#5957) renames
// its alias the same way. Unstarted sessions (no
// started_config_hash) are skipped — the start path baselines them.
// See gastownhall/gascity#2234.
func queueAliasChangeDriftRebaseline(sessFront *session.Store, b beads.Bead, tp TemplateParams, queueMeta func(key, value string), stderr io.Writer) {
	if strings.TrimSpace(b.Metadata["started_config_hash"]) == "" {
		return
	}
	// Rare alias-CHANGE lane (only when a started session's alias is renamed):
	// re-read the session through the front door for its typed Info. The Get contract
	// (ErrSessionNotFound / "loading session %q" wrap / non-IsSessionBeadOrRepairable
	// rejection) is bridged as a best-effort skip — a vanished or damaged bead simply
	// forgoes the rebaseline, matching this lane's existing best-effort stderr
	// semantics. Off the pinned tick fast path.
	info, err := sessFront.Get(b.ID)
	if err != nil {
		fmt.Fprintf(stderr, "session beads: loading session %s for alias-change drift rebaseline: %v\n", b.ID, err) //nolint:errcheck
		return
	}
	rebaseline, err := sessionHashRebaselineMetadata(sessionCoreConfigForHashInfo(tp, info))
	if err != nil {
		fmt.Fprintf(stderr, "session beads: rebaselining drift baseline after alias change for %s: %v\n", b.ID, err) //nolint:errcheck
		return
	}
	for key, value := range rebaseline {
		queueMeta(key, value)
	}
}

func syncDesiredPoolSlots(
	sessFront *session.Store,
	desiredState map[string]TemplateParams,
	openBeads []beads.Bead,
	indexBySessionName map[string]int,
	cfg *config.City,
	now time.Time,
	stderr io.Writer,
) []beads.Bead {
	if sessFront == nil || cfg == nil {
		return openBeads
	}

	desiredByTemplate := make(map[string][]string)
	for sn, tp := range desiredState {
		if tp.ManualSession {
			continue
		}
		if strings.TrimSpace(tp.ConfiguredNamedIdentity) != "" {
			continue
		}
		agentCfg := findAgentByTemplate(cfg, tp.TemplateName)
		if agentCfg == nil || !agentCfg.SupportsInstanceExpansion() {
			continue
		}
		if agentCfg.UsesCanonicalSingletonPoolIdentity() {
			continue
		}
		desiredByTemplate[tp.TemplateName] = append(desiredByTemplate[tp.TemplateName], sn)
	}

	for template, names := range desiredByTemplate {
		agentCfg := findAgentByTemplate(cfg, template)
		sort.Strings(names)
		usedSlots := make(map[int]string)
		slotByName := make(map[string]int, len(names))
		for _, sn := range names {
			idx, ok := indexBySessionName[sn]
			if !ok {
				continue
			}
			bead := openBeads[idx]
			tp := desiredState[sn]
			if tp.Alias != "" && bead.Metadata["alias"] != tp.Alias {
				continue
			}
			if tp.PoolSlot > 0 && usedSlots[tp.PoolSlot] == "" {
				usedSlots[tp.PoolSlot] = sn
				slotByName[sn] = tp.PoolSlot
				continue
			}
			slot := existingPoolSlotWithConfig(cfg, agentCfg, openBeads[idx])
			if slot <= 0 || usedSlots[slot] != "" {
				continue
			}
			usedSlots[slot] = sn
			slotByName[sn] = slot
		}

		for _, sn := range names {
			idx, ok := indexBySessionName[sn]
			if !ok {
				continue
			}
			bead := openBeads[idx]
			tp := desiredState[sn]
			if tp.Alias != "" && bead.Metadata["alias"] != tp.Alias {
				continue
			}
			slot := slotByName[sn]
			if slot <= 0 {
				continue
			}
			wantSlot := strconv.Itoa(slot)
			batch := map[string]string{}
			if bead.Metadata[poolManagedMetadataKey] != boolMetadata(true) {
				batch[poolManagedMetadataKey] = boolMetadata(true)
			}
			if bead.Metadata["pool_slot"] != wantSlot {
				batch["pool_slot"] = wantSlot
			}
			if len(batch) == 0 {
				continue
			}
			batch["synced_at"] = now.Format("2006-01-02T15:04:05Z07:00")
			if setMetaBatch(sessFront, bead.ID, batch, stderr) != nil {
				continue
			}
			if bead.Metadata == nil {
				bead.Metadata = make(map[string]string, len(batch))
			}
			for key, value := range batch {
				bead.Metadata[key] = value
			}
			openBeads[idx] = bead
		}
	}

	return openBeads
}

// configuredSessionNames builds the set of controller-owned configured session
// names from the config, including suspended entries. Used to distinguish
// "orphaned" (no longer controller-owned) from "suspended" (still configured,
// just not currently runnable).
//
// Dynamic pool instances are controller-owned only when present in desired
// state. We intentionally do not treat legacy base-template pool session names
// as configured, or stale beads from the pre-slot naming scheme can keep a
// qualified alias pinned and block real pool workers from waking.
//
// Non-pool chat sessions are only controller-owned when declared via
// [[named_session]]. Plain templates are not included here.
func configuredSessionNames(cfg *config.City, cityName string, store beads.Store) map[string]bool {
	sessionBeads, err := loadSessionBeadSnapshot(store)
	if err != nil {
		sessionBeads = nil
	}
	return configuredSessionNamesWithSnapshot(cfg, cityName, sessionBeads)
}

func configuredSessionNamesWithSnapshot(cfg *config.City, cityName string, sessionBeads *sessionBeadSnapshot) map[string]bool {
	names := make(map[string]bool, len(cfg.Agents)+len(cfg.NamedSessions))

	for i := range cfg.NamedSessions {
		identity := cfg.NamedSessions[i].QualifiedName()
		if identity == "" {
			continue
		}
		runtimeName := config.NamedSessionRuntimeName(cityName, cfg.Workspace, identity)
		if sessionBeads != nil {
			if spec, ok := findNamedSessionSpec(cfg, cityName, identity); ok {
				if info, ok := findCanonicalNamedSessionInfo(sessionBeads, spec); ok {
					if sn := strings.TrimSpace(info.SessionNameMetadata); sn != "" {
						names[sn] = true
					}
				}
			}
		}
		names[runtimeName] = true
	}

	return names
}

// setMeta wraps store.SetMetadata with error logging. Returns the error
// so callers can abort dependent writes (e.g., skip config_hash on failure).
func setMeta(sessFront *session.Store, id, key, value string, stderr io.Writer) error {
	if err := sessFront.SetMarker(id, key, value); err != nil {
		fmt.Fprintf(stderr, "session beads: setting %s on %s: %v\n", key, id, err) //nolint:errcheck
		return err
	}
	return nil
}

// sessionFrontDoor wraps a raw session-class bead store as the typed session
// write front door. It is the single place cmd/gc constructs the front door
// from a raw beads.Store; the write codec (MetadataPatch builders, empty-string
// clears) is confined inside internal/session. Callers must pass the
// session-class store (or the single-store default that backs it); the wrapper
// holds beads.SessionStore by value and never traps a typed nil (it carries the
// raw store directly).
func sessionFrontDoor(store beads.Store) *session.Store {
	return session.NewStore(beads.SessionStore{Store: store})
}

// sessionInfoFromBead projects a session bead into the Info its persisted
// fields record, such as the Info a terminal close fences on
// (session.Store.CommitClose).
func sessionInfoFromBead(b beads.Bead) session.Info {
	return session.ReconcileRowsFromBeads([]beads.Bead{b})[0].Info
}

func setMetaBatch(sessFront *session.Store, id string, batch map[string]string, stderr io.Writer) error {
	if len(batch) == 0 {
		return nil
	}
	if err := sessFront.ApplyPatch(id, batch); err != nil {
		fmt.Fprintf(stderr, "session beads: setting metadata on %s: %v\n", id, err) //nolint:errcheck
		return err
	}
	return nil
}

// closeFailedCreateBeadInTx performs the failed-create terminal metadata
// batch and Close as a single Tx-callback step. Shared by closeFailedCreateBead
// and rollbackPendingCreate so the latter can fold this close into its own
// larger transaction instead of nesting a second store.Tx call.
func closeFailedCreateBeadInTx(tx beads.Tx, info session.Info, now time.Time) error {
	if err := tx.SetMetadataBatch(info.ID, failedCreateClosePatch(info, now)); err != nil {
		return err
	}
	return tx.Close(info.ID)
}

// failedCreateClosePatch is the failed-create terminal metadata for row info:
// ClosePatch for the failed-create state plus the create-claim and
// create-start clears, and the Retire cell's hold clears.
// closeFailedCreateBead and closeFailedCreateBeadInTx both write it.
func failedCreateClosePatch(info session.Info, now time.Time) session.MetadataPatch {
	// The row ends: its holds are the disposition's Retire cell.
	return session.CellIntoInfo(info, session.ActorController, session.DispEvent{Kind: session.EvRetire}, now, failedCreateCloseLife(now))
}

// failedCreateCloseLife is failedCreateClosePatch's lifecycle: ClosePatch for
// the failed-create state plus the create-claim and create-start clears.
func failedCreateCloseLife(now time.Time) session.MetadataPatch {
	patch := session.ClosePatch(now.UTC(), string(session.StateFailedCreate))
	patch["pending_create_claim"] = ""
	patch["pending_create_started_at"] = ""
	return patch
}

// commitLegacyClose is CommitClose for a close the controller decided on
// expected (legacy.close), its refusal or failure logged for what it closes.
// A failure is 0.
func commitLegacyClose(front *session.Store, expected session.Info, terminal session.MetadataPatch, now time.Time, stderr io.Writer, what string) session.CommitResult {
	res, err := front.CommitClose(session.Decide(expected, session.FactsLegacyClose), terminal, now)
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "session beads: closing %s %s: %v\n", what, expected.ID, err) //nolint:errcheck
		return 0
	case res == session.CommitKillFenced:
		fmt.Fprintf(stderr, "session beads: closing %s %s: refused (%s): %v\n", what, expected.ID, res, session.ErrSessionKillPending) //nolint:errcheck
	case res != session.CommitLanded && res != session.CommitClosed:
		fmt.Fprintf(stderr, "session beads: closing %s %s: refused (%s): %v\n", what, expected.ID, res, session.ErrSessionCloseSuperseded) //nolint:errcheck
	}
	return res
}

// closeFailedCreateBead closes the session expected describes as failed-create.
// expected is the row the caller decided to close on.
func closeFailedCreateBead(sessFront *session.Store, expected session.Info, now time.Time, stderr io.Writer) bool {
	id := expected.ID
	// The failed-create terminal metadata and the Close land together
	// (ga-igcny0.1.1). On a store with the atomic terminal close (native Dolt,
	// SQLite, FileStore, or a cache over one) they commit as ONE write fenced on
	// the revision the front door read, so no writer can land between them and
	// no reader sees a closed row without its failed-create state. A row that
	// is already closed is left as it is, a row under a fresh `gc session
	// kill` fence is left to the kill (#6749), and a row whose lifecycle facts
	// or incarnation no longer match expected (a wake or a new incarnation that
	// landed after the caller's decision) is left to that writer. Every other
	// store makes the same checks on one read, then keeps the single Tx with
	// the metadata ordered first: there the claim/marker clears still land
	// even if the Close then fails, because a stale claim on a still-open bead
	// would ping-pong the reconciler
	// (TestCloseBeadClearsPendingCreateClaimEvenWhenCloseFails). A failure
	// reports false either way, so the reconciler re-runs the close.
	switch commitLegacyClose(sessFront, expected, failedCreateClosePatch(expected, now), now, stderr, "failed-create bead") {
	case session.CommitLanded, session.CommitClosed:
	default:
		return false
	}
	// Defense in depth: a startup race between bead creation and an early
	// bind could leave participant records behind. Cleanup helpers no-op
	// when the session has no labeled state.
	cancelStateAssignedToRetiredSessionBead(sessFront.Store().Store, id, now, stderr)
	return true
}

// reapStaleSessionBeads closes beads whose runtime is gone while startup is
// still incomplete. cleanupDeadRuntimeSessionCorpses handles the inverse
// mismatch: open beads whose runtime artifact is visible but confirmed dead.
//
// This function only targets session beads stuck in the creating state past the
// startup grace period — sessions whose tmux process never completed startup,
// so they are guaranteed not to hold work claims (claim is the first thing a
// worker does after startup).
//
// Sessions that completed startup (state=active, awake, etc.) are NEVER reaped
// here even if their tmux session has died: they may hold in_progress claims,
// and reaping would orphan that work without a way for the reconciler to
// recover via the assignee-keyed wake path. The session lifecycle reconciler
// is responsible for restarting completed-but-dead session beads so the
// original assignee resumes its work.
//
// This prevents infinite retry loops for stuck-creating sessions while
// preserving claim continuity across tmux death+restart for active ones.
//
// Returns the number of beads reaped.
func reapStaleSessionBeads(
	cityPath string,
	store beads.Store,
	sw *SeatWork,
	sp runtime.Provider,
	dt *drainTracker,
	holdsPendingCreate func(session.Info) bool,
	clk clock.Clock,
	stderr io.Writer,
) int {
	if store == nil || sp == nil {
		return 0
	}
	// WI-6 R1: read the open session beads as typed session.Info via the front
	// door (loadOpenSessionInfos == the same ListAll type+label union, closed
	// excluded, that loadSessionBeads feeds). Every per-bead read below is the
	// verbatim Info mirror of the raw metadata it replaced.
	open, err := loadOpenSessionInfos(store)
	if err != nil {
		fmt.Fprintf(stderr, "reapStaleSessionBeads: %v\n", err) //nolint:errcheck
		return 0
	}
	return reapStaleSessionBeadsFromInfos(cityPath, store, open, sw, sp, dt, holdsPendingCreate, clk, stderr)
}

// reapStaleSessionBeadsFromInfos is reapStaleSessionBeads over an already
// loaded open-session snapshot, so the tick's pre-create pass can share one
// ListAll between the stale-creating reap and the freeable-pool-slot close —
// their predicates are disjoint (a creating row is never slot-freeable), so a
// row one pass closes can never match the other's filter.
func reapStaleSessionBeadsFromInfos(
	cityPath string,
	store beads.Store,
	open []session.Info,
	sw *SeatWork,
	sp runtime.Provider,
	dt *drainTracker,
	holdsPendingCreate func(session.Info) bool,
	clk clock.Clock,
	stderr io.Writer,
) int {
	now := clk.Now()
	reaped := 0
	for _, info := range open {
		sn := info.SessionNameMetadata
		if sn == "" {
			continue
		}
		// Only reap beads stuck in the creating state. Sessions past creating
		// may hold work claims; reaping them would orphan in_progress beads
		// because the assignee link to a live session is the only signal the
		// reconciler has for resume-after-restart. A still-creating bead has
		// not completed startup, so it is guaranteed not to hold a claim
		// (claiming is the first thing a worker does after startup).
		//
		// pending_create_claim=true no longer exempts a bead from reaping. The
		// claim keeps an in-flight start eligible for retry, but a bead whose
		// rollback never completes (e.g. a transient store error on closeBead)
		// stays creating with the claim set and a dead tmux indefinitely — the
		// phantom-accumulation leak (gc-5tyf5). Such beads are instead held to
		// a longer grace window below so legitimate retries still complete
		// first.
		state := strings.TrimSpace(info.MetadataState)
		if state != "creating" {
			continue
		}
		// Don't reap beads with an active drain — the drainTracker is
		// managing their lifecycle and the tmux session may have just died
		// as part of the drain sequence.
		if dt != nil && dt.get(info.ID) != nil {
			continue
		}
		// Configured named-session beads are controller-owned identities.
		// They may legitimately be stopped between supervisor restarts; the
		// named-session reconciler is responsible for preserving, waking, or
		// retiring them after desired state is rebuilt from config.
		// A committed manual conversation may be creating again while it
		// resumes after runtime loss. It is not an abandoned first creation.
		if isNamedSessionInfo(info) || session.HasStartedManualConversation(info) {
			continue
		}
		// Session is alive — nothing to reap.
		if sp.IsRunning(sn) {
			continue
		}
		// A claimless creating row with PreWake's in-flight marker
		// (last_woke_at; the commit moves the row out of creating, a refused
		// start's restore clears it) is a start that has not committed: in
		// flight, or abandoned by a crashed controller, which the reconciler
		// relaunches with a fresh token however long it was down (CONTRACT
		// S7). Closing it lost the operator's session (mc-5a1ma, J35 D).
		if !info.PendingCreateClaim && strings.TrimSpace(info.LastWokeAt) != "" {
			continue
		}
		// Startup grace: don't reap until the creating-state timeout has elapsed
		// from the latest known start boundary. Consider CreatedAt, the effective
		// pending-create marker (pending_create_started_at), and last_woke_at so a
		// long-lived bead is not reaped just after its pending-create episode or wake.
		// Zero CreatedAt means unknown age — skip conservatively.
		startedAt, ok := staleReapStartBoundaryInfo(info)
		if !ok {
			continue
		}
		pendingCreate := info.PendingCreateClaim
		// A never-started row held by its endpoint's capacity breaker, or by a
		// start-gate deferral, is queued demand, not a phantom; the hold
		// outlasts the lease windows below (endpointCapacityGuard.HoldsPendingCreate,
		// startDeferralMemo.Holds).
		if strings.TrimSpace(info.LastWokeAt) == "" && holdsPendingCreate != nil && holdsPendingCreate(info) {
			continue
		}
		// Never-started pending creates (pending_create_claim=true with no
		// last_woke_at) have not reached preWakeCommit, so their start may
		// still be in flight behind a busy pool start queue. Defer entirely to
		// the reconciler's authoritative never-started lease
		// (pendingCreateNeverStartedTimeout, 10m) rather than the shorter
		// stalePendingCreateTimeout: reaping mid-start would close the bead out
		// from under an active lease and let the reconciler spawn a replacement
		// that double-binds the same tmux session name. Once that lease
		// expires the phantom is still reaped (gc-5tyf5), just later.
		if pendingCreate && strings.TrimSpace(info.LastWokeAt) == "" {
			if !pendingCreateNeverStartedLeaseExpiredInfo(info, clk) {
				continue
			}
		} else {
			// Started (reached preWakeCommit) pending creates get the longer
			// stalePendingCreateTimeout window because the reconciler may still
			// be retrying their start or rollback; plain creating beads use the
			// short staleCreatingStateTimeout.
			grace := staleCreatingStateTimeout
			if pendingCreate {
				grace = stalePendingCreateTimeout
			}
			if now.Sub(startedAt) < grace {
				continue
			}
		}
		// A live holder of the runtime lease is mid-start: its commit or
		// rollback settles the row, not the reap (§12.5).
		if startHolderLive(store, cityPath, info) {
			continue
		}
		// A row that owns its runtime name (a bead-scoped pool row, or a
		// manual session on a runtime that cannot vouch for identity) may only
		// close once its runtime is confirmed gone (releaseRowOwnedRuntime,
		// ga-vcjr9). IsRunning=false is not
		// proof of teardown (k8s reports false for a pod whose tmux is not up,
		// or on an API error), and closing releases the identity lease so a
		// successor mints under a new name, leaving this box unaddressed. Hold
		// the row; the next pass retries.
		if !releaseRowOwnedRuntimeLeased(cityPath, store, info, sp, stderr, standingRowRuntimeHold(dt, stderr, info.ID, now)) {
			continue
		}
		if closeSeat(store, sw, info, closeWhy{reason: "stale-session", gate: closeReleasing}, now.UTC(), stderr) {
			fmt.Fprintf(stderr, "WARN: reconciler: reaped stuck-creating session bead %s — tmux session %q not found\n", info.ID, sn) //nolint:errcheck
			reaped++
		}
	}
	return reaped
}

// reapFreeablePoolSessionSlots closes open pool session beads whose slot is
// freeable — the reconciler's poolFreeable predicate
// (session_reconciler.go's pool-slot close) minus shouldWake, which the
// desired-state pass has not computed yet when this runs.
//
// It exists because every occupancy site — claimFreshPoolSlotInfo, the v2
// allocator's buildOccupancy, and canonicalSingletonAliasHeldTemplates —
// counts an open asleep row as holding its max_active_sessions slot, and the
// legacy pool-free close runs after the demand pass mints beads. A clean
// `gc stop` parks every pool row asleep with sleep_reason=city-stop; with no
// revival desired (a min_active_sessions=0 pool, or a pool whose covered
// count is already met) those rows hold their slots until some later close
// fires, and the demand probe's fresh claim fails closed on the occupied
// slot. Running the close BEFORE demand frees the slot for the same tick's
// create; physically closing first is required because the stale row still
// owns its session_name/alias — excluding it from the occupancy scan alone
// would collide at poolAliasCollisionFromInfos and fail closed anyway.
//
// Rows a wake path still owns are kept, exactly as the downstream close
// keeps them: named and manual sessions, dependency-only rows (the
// dependency gate wakes them in place), pending-create claims, rows under an
// operator suspend or any non-freeable sleep (wait-hold, quarantine — the
// isPoolSessionSlotFreeableInfo allowlist decides), rows carrying an
// unserved restart/reset/explicit-wake request, and — for
// sleep_reason=city-stop — rows whose agent's min_active_sessions>0, which
// cityStopPoolBeads revives in place on the next start; closing those would
// trade a resumed conversation for a fresh spawn. Rows holding open
// assigned work are kept (the read fails closed), and the close itself goes
// through closeSeat's work gate and CommitClose fence. A pool row that owns
// its bead-scoped runtime name closes only once that runtime is confirmed
// torn down (releaseRowOwnedRuntimeLeased, the ga-vcjr9 leak guard).
//
// Returns the number of beads closed.
func reapFreeablePoolSessionSlots(
	cfg *config.City,
	cityPath string,
	store beads.SessionStore,
	sw *SeatWork,
	sp runtime.Provider,
	dt *drainTracker,
	clk clock.Clock,
	stderr io.Writer,
) int {
	if store == (beads.SessionStore{}) || sp == nil {
		return 0
	}
	if clk == nil {
		clk = clock.Real{}
	}
	open, err := loadOpenSessionInfos(store)
	if err != nil {
		fmt.Fprintf(stderr, "reapFreeablePoolSessionSlots: %v\n", err) //nolint:errcheck
		return 0
	}
	return reapFreeablePoolSessionSlotsFromInfos(cfg, cityPath, store, open, sw, sp, dt, clk, stderr)
}

// reapFreeablePoolSessionSlotsFromInfos is reapFreeablePoolSessionSlots over
// an already loaded open-session snapshot; see
// reapStaleSessionBeadsFromInfos for why one ListAll feeds both pre-create
// passes.
func reapFreeablePoolSessionSlotsFromInfos(
	cfg *config.City,
	cityPath string,
	store beads.SessionStore,
	open []session.Info,
	sw *SeatWork,
	sp runtime.Provider,
	dt *drainTracker,
	clk clock.Clock,
	stderr io.Writer,
) int {
	now := clk.Now()
	reaped := 0
	for _, info := range open {
		sn := strings.TrimSpace(info.SessionNameMetadata)
		if sn == "" {
			continue
		}
		// Only pool-managed, non-named seats are disposable; a named or
		// singleton identity must keep its bead so a later wake restarts in
		// place, and a manual session is operator-owned.
		if !isPoolManagedSessionInfo(info) || isNamedSessionInfo(info) ||
			isManualSessionInfo(info) || session.HasStartedManualConversation(info) {
			continue
		}
		// A dependency-only row wakes in place through the dependency gate;
		// closing it would trade its session for a fresh spawn.
		if info.DependencyOnly || info.PendingCreateClaim {
			continue
		}
		// A live drain owns the row's lifecycle.
		if dt != nil && dt.get(info.ID) != nil {
			continue
		}
		// The freeable allowlist: state asleep (or drained) under a known
		// freeable reason — city-stop, idle, failed-create, runtime-missing,
		// etc. — with no operator KeepsSlot hold. wait-hold, quarantine and
		// unknown reasons are denied there.
		if !isPoolSessionSlotFreeableInfo(info, now) {
			continue
		}
		// A wake already requested on the row revives it in place; the close
		// fence does not refuse a request that predates the decision, so the
		// intent is checked here.
		if strings.TrimSpace(info.RestartRequested) == "true" ||
			strings.TrimSpace(info.ContinuationResetPending) != "" ||
			session.ExplicitWakeUnserved(info) {
			continue
		}
		// cityStopPoolBeads revives a min_active_sessions>0 pool's city-stop
		// rows in place on the next start; closing them would recreate the
		// pool fresh each start (the pre-boot reaper's city-stop skip).
		if strings.TrimSpace(info.SleepReason) == string(session.SleepReasonCityStop) {
			if agent := findAgentByTemplate(cfg, normalizedSessionTemplateInfo(info, cfg)); agent != nil &&
				!agent.Suspended && agent.EffectiveMinActiveSessions() > 0 {
				continue
			}
		}
		// Session is alive — nothing to free.
		if sp.IsRunning(sn) {
			continue
		}
		// A row holding open assigned work keeps its seat (fails closed on a
		// read error).
		hasWork, workErr := sessionHasOpenAssignedWorkForReachableStore(sw, info)
		if workErr != nil {
			fmt.Fprintf(stderr, "reapFreeablePoolSessionSlots: checking assigned work for %s: %v\n", info.ID, workErr) //nolint:errcheck
			continue
		}
		if hasWork {
			continue
		}
		// A row that owns its bead-scoped runtime name closes only once that
		// runtime is confirmed torn down (ga-vcjr9); a busy name or a
		// moved-on row holds for a later pass.
		if !releaseRowOwnedRuntimeLeased(cityPath, store, info, sp, stderr, standingRowRuntimeHold(dt, stderr, info.ID, now)) {
			continue
		}
		// Preserve the original sleep_reason on the closed bead, the same
		// forensic fidelity the reconciler's pool-free close keeps.
		closeReason := strings.TrimSpace(info.SleepReason)
		if closeReason == "" {
			closeReason = "drained"
		}
		if closeSeat(store, sw, info, closeWhy{reason: closeReason, gate: closeGated}, now.UTC(), stderr) {
			fmt.Fprintf(stderr, "session reconciler: closed freeable pool session bead %s (session %q, sleep_reason=%s) — slot freed\n", info.ID, sn, strings.TrimSpace(info.SleepReason)) //nolint:errcheck
			reaped++
		}
	}
	return reaped
}

// reapableStateForPreBoot reports whether a session is in a state the pre-boot
// sweep may close. Only states that mean "was running" qualify: transitional
// and terminal states (creating, start-pending, failed-create, draining,
// drained, archived, suspended, quarantined) each have their own reconciler
// path, and closing them here would race it.
//
// It keys off the RAW metadata state, not Info.State: normalizeInfoState folds
// "drained" into StateAsleep, so the normalized value cannot tell a sleeping
// session apart from one the drain path already finished with. An absent or
// unrecognized raw state is not reapable — proof of death does not extend to
// beads whose lifecycle we cannot read.
func reapableStateForPreBoot(info session.Info) bool {
	switch session.State(strings.TrimSpace(info.MetadataState)) {
	case session.StateActive, session.StateAsleep, session.StateAwake:
		return true
	default:
		return false
	}
}

// preBootStartBoundary returns the latest evidence that this session's runtime
// was started: max(CreatedAt, last_woke_at, creation_complete_at,
// awake_started_at). A session bead outlives its runtime — a vanished runtime
// puts the bead asleep and preWakeCommit restarts it under the SAME bead — so
// CreatedAt alone does not mean "not started since boot". ok is false when
// CreatedAt is zero (unknown age) or when a non-empty marker is unreadable —
// unproven start evidence is never reapable.
func preBootStartBoundary(i session.Info) (time.Time, bool) {
	if i.CreatedAt.IsZero() {
		return time.Time{}, false
	}
	started := i.CreatedAt
	for _, raw := range []string{i.LastWokeAt, i.CreationCompleteAt, i.AwakeStartedAt} {
		if raw = strings.TrimSpace(raw); raw == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			// Unreadable start evidence is not proof of a pre-boot start.
			return time.Time{}, false
		}
		if t.After(started) {
			started = t
		}
	}
	return started, true
}

// hostBootTime is overridable in tests.
var hostBootTime = hostboot.BootTime

// reapPreBootSessionBeads closes open session beads whose runtime provably
// cannot exist: they were created before the current host boot, so whatever
// runtime artifact they name died with the reboot.
//
// It runs only when the runtime server is entirely absent, which is the one
// case where observation can prove nothing and the normal dead-artifact sweep
// is a no-op. Without it a single orphaned pool session bead holds its alias
// forever after a reboot: the death check fail-safes on the unreachable
// server, nothing reaps the bead, and the pool never spawns a successor
// because EnsureAliasAvailable keeps failing with ErrSessionAliasExists.
//
// Beads last started after boot are left alone: a server that is merely down
// cannot distinguish a live session from a dead one, so those keep the
// existing fail-safe. If the boot instant is unavailable, nothing is reaped.
//
// The proof is independent of the absence classification: a session whose last
// start predates the boot is dead whatever the runtime backend reported, so a
// misclassified absence cannot cost a live session its bead.
func reapPreBootSessionBeads(
	store beads.Store,
	sw *SeatWork,
	sessionBeads *sessionBeadSnapshot,
	dt *drainTracker,
	clk clock.Clock,
	stderr io.Writer,
) int {
	if sessionBeads == nil {
		return 0
	}
	if clk == nil {
		clk = clock.Real{}
	}
	boot, err := hostBootTime()
	if err != nil {
		fmt.Fprintf(stderr, "session reconciler: cannot prove pre-boot session death (host boot time unavailable): %v\n", err) //nolint:errcheck
		return 0
	}

	reaped := 0
	for _, info := range sessionBeads.OpenInfos() {
		if info.PendingCreateClaim || (dt != nil && dt.get(info.ID) != nil) || isNamedSessionInfo(info) {
			continue
		}
		// Manual sessions are operator-owned; drain/archive states have their
		// own lifecycle paths that must not be short-circuited here.
		// ManualSession, the retired legacy marker, keeps a marked row whether
		// or not it ever started; HasStartedManualConversation is the committed
		// manual conversation the sibling reapers keep too.
		if info.ManualSession || session.HasStartedManualConversation(info) || !reapableStateForPreBoot(info) {
			continue
		}
		// A clean `gc stop` parks pool beads asleep with sleep_reason=city-stop;
		// cityStopPoolBeads revives exactly those on the next start. Closing them
		// here would make every post-reboot start recreate the pool instead of
		// reviving it — wider than the alias-holding orphan #5455 describes.
		if strings.TrimSpace(info.SleepReason) == string(session.SleepReasonCityStop) {
			continue
		}
		// Local boot time only speaks for a local runtime. A remote or ACP
		// transport is proved dead by nothing we know here.
		if t := strings.TrimSpace(info.Transport); t != "" && t != config.SessionTransportTmux {
			continue
		}
		if strings.TrimSpace(info.SessionNameMetadata) == "" {
			continue
		}
		// A zero or post-boot START stamp is not proof of death. The boundary
		// folds the wake/confirm markers because a long-lived bead may have
		// been restarted after the reboot under the same identity.
		startedAt, ok := preBootStartBoundary(info)
		if !ok || !startedAt.Before(boot) {
			continue
		}
		// A nil store has no bead to close; the sibling dead-artifact sweep
		// tolerates one for its runtime side effect, but this path has none.
		if store == nil {
			continue
		}
		if closeSeat(store, sw, info, closeWhy{reason: "stale-session", gate: closeReleasing}, clk.Now().UTC(), stderr) {
			fmt.Fprintf(stderr, "session reconciler: reaped pre-boot session bead %s (session %q last started %s, host booted %s) — runtime server absent\n", //nolint:errcheck
				info.ID, strings.TrimSpace(info.SessionNameMetadata), startedAt.UTC().Format(time.RFC3339), boot.UTC().Format(time.RFC3339))
			reaped++
		}
	}
	return reaped
}

// sessionBeadClaimsLiveRuntime reports whether the row asserts an incarnation
// that should be running now. It asks the lifecycle projection rather than one
// spelling of the state string, so both spellings of a running row ("active"
// before the status heal, "awake" after) and every dormant spelling are
// classified the way the rest of the reconciler classifies them.
func sessionBeadClaimsLiveRuntime(info session.Info) bool {
	switch session.ProjectLifecycle(session.LifecycleInputFromInfo(info)).BaseState {
	case session.BaseStateActive, session.BaseStateStartPending,
		session.BaseStateCreating, session.BaseStateDraining:
		return true
	default:
		return false
	}
}

// deadRuntimeBelongsToRow reports whether a runtime already confirmed dead is
// the incarnation a row claiming a live runtime records. A restart rotates the
// row's instance_token in preWakeCommit and only then starts the new runtime,
// so for that window the name can still carry the previous incarnation's
// corpse under a row that claims a live runtime. That corpse proves nothing
// about the row, and the in-flight start recycles it.
//
// The token is read after the caller's death check, so a matching token is
// followed by a second death check: the start may have replaced the old corpse
// with the row's new, live runtime between the two reads. A row without a
// token, or a runtime without GC_INSTANCE_TOKEN, cannot be told apart this way
// and counts as a match, the same way the reconciler's other token fences
// treat an empty runtime token.
func deadRuntimeBelongsToRow(info session.Info, name string, sp runtime.Provider, deadChecker runtime.DeadRuntimeSessionChecker, stderr io.Writer) bool {
	rowToken := strings.TrimSpace(info.InstanceToken)
	if rowToken == "" {
		return true
	}
	runtimeToken, err := sp.GetMeta(name, "GC_INSTANCE_TOKEN")
	if err != nil {
		fmt.Fprintf(stderr, "session reconciler: reading instance token of dead runtime session %s: %v\n", name, err) //nolint:errcheck
		return false
	}
	if runtimeToken = strings.TrimSpace(runtimeToken); runtimeToken != "" && runtimeToken != rowToken {
		fmt.Fprintf(stderr, "session reconciler: dead runtime session %s belongs to another incarnation than session bead %s; leaving it to the in-flight start\n", name, info.ID) //nolint:errcheck
		return false
	}
	dead, err := deadChecker.IsDeadRuntimeSession(name)
	if err != nil {
		fmt.Fprintf(stderr, "session reconciler: re-confirming dead runtime session %s: %v\n", name, err) //nolint:errcheck
		return false
	}
	return dead
}

// cleanupDeadRuntimeSessionCorpses stops visible runtimes whose panes are all
// dead and closes the open rows that claimed them (#2437); with the runtime
// server absent it reaps the rows that provably died with a reboot instead.
//
// inv, when set, nominates the names to check and skips names its pass saw
// with a live pane. Every Stop still follows a fresh IsDeadRuntimeSession on
// that name, and an absent server seen by the lane only sends the pass to a
// fresh listing, whose own ServerAbsent the pre-boot reap needs.
func cleanupDeadRuntimeSessionCorpses(
	cityPath string,
	store beads.Store,
	sw *SeatWork,
	sessionBeads *sessionBeadSnapshot,
	dt *drainTracker,
	sp runtime.Provider,
	inv *runtimeInventoryView,
	clk clock.Clock,
	stderr io.Writer,
) int {
	if sessionBeads == nil || sp == nil {
		return 0
	}
	if clk == nil {
		clk = clock.Real{}
	}
	deadChecker, ok := sp.(runtime.DeadRuntimeSessionChecker)
	if !ok {
		return 0
	}
	var visible []string
	var err error
	if inv != nil {
		visible, err = inv.listing()
		if runtime.IsRuntimeServerAbsent(err) {
			inv = nil
		} else {
			inv.corpses.source = inventorySourceLane
		}
	}
	if inv == nil {
		visible, err = sp.ListRunning("")
	}
	partialList := runtime.IsPartialListError(err)
	if err != nil && !partialList {
		fmt.Fprintf(stderr, "session reconciler: listing runtime sessions for dead cleanup: %v\n", err) //nolint:errcheck
		return 0
	}
	if partialList {
		// An absent runtime server observes nothing, so the visible-artifact
		// path below cannot run at all. Session beads created before the host
		// booted are still provably dead — a tmux server never survives a
		// reboot — so reap those rather than fail-safing forever and leaving
		// the pool identity claimed by a corpse.
		if runtime.IsRuntimeServerAbsent(err) {
			if reaped := reapPreBootSessionBeads(store, sw, sessionBeads, dt, clk, stderr); reaped > 0 {
				return reaped
			}
		}
		fmt.Fprintf(stderr, "session reconciler: listing runtime sessions partially failed for dead cleanup; checking %d visible session(s): %v\n", len(visible), err) //nolint:errcheck
	}
	if len(visible) == 0 {
		return 0
	}
	visibleSet := make(map[string]bool, len(visible))
	for _, name := range visible {
		name = strings.TrimSpace(name)
		if name != "" {
			visibleSet[name] = true
		}
	}
	if len(visibleSet) == 0 {
		return 0
	}

	cleaned := 0
	seen := make(map[string]bool)
	for _, info := range sessionBeads.OpenInfos() {
		// A kill-fenced row belongs to the `gc session kill` tearing its runtime
		// down: the dead pane is the kill in progress, not an abandoned corpse.
		if info.PendingCreateClaim || (dt != nil && dt.get(info.ID) != nil) || isNamedSessionInfo(info) || session.IsKillPendingInfo(info, clk.Now()) {
			continue
		}
		name := strings.TrimSpace(info.SessionNameMetadata)
		if name == "" || seen[name] || !visibleSet[name] {
			continue
		}
		seen[name] = true
		if inv != nil {
			inv.corpses.candidates++
			if inv.livePane(name) {
				inv.corpses.filtered++
				continue
			}
			inv.corpses.confirms++
		}
		// The dead check and the stop run under the name's flock: a start of
		// the name (a recycled dead pane, a CLI start) excludes them, and a
		// busy name is checked again next tick.
		_, release, err := tryRuntimeLease(nil, cityPath, name, "", 0)
		if err != nil {
			if !errors.Is(err, session.ErrRuntimeLeaseBusy) {
				fmt.Fprintf(stderr, "session reconciler: dead runtime session %s skipped: %v\n", name, err) //nolint:errcheck
			}
			continue
		}
		if cleanDeadRuntimeCorpse(store, sw, info, name, sp, deadChecker, clk, stderr) {
			cleaned++
		}
		release()
	}
	return cleaned
}

// cleanDeadRuntimeCorpse stops name's runtime when it is dead, and closes
// info's row when the row claimed it, under the caller's flock on name. It
// reports whether it cleaned.
func cleanDeadRuntimeCorpse(store beads.Store, sw *SeatWork, info session.Info, name string, sp runtime.Provider, deadChecker runtime.DeadRuntimeSessionChecker, clk clock.Clock, stderr io.Writer) bool {
	dead, err := deadChecker.IsDeadRuntimeSession(name)
	if err != nil {
		fmt.Fprintf(stderr, "session reconciler: confirming dead runtime session %s: %v\n", name, err) //nolint:errcheck
		return false
	}
	if !dead {
		return false
	}
	// A dormant row has no start in flight, so its corpse is reaped without
	// the incarnation fence; only a row claiming a live runtime can be
	// mid-restart, and only that row is closed below.
	claimsLive := sessionBeadClaimsLiveRuntime(info)
	if claimsLive && !deadRuntimeBelongsToRow(info, name, sp, deadChecker, stderr) {
		return false
	}
	// The cleanup is decided on info, the tick's row: under the name's flock
	// it stops only while the row still carries the kill's facts, so a row
	// decided dormant that a start has since woken keeps its runtime.
	if holds, err := sessionFrontDoor(store).Holds(session.Decide(info, session.FactsLegacyKill)); !holds {
		fmt.Fprintf(stderr, "session reconciler: dead runtime session %s skipped: session bead %s moved since the cleanup was decided (%v)\n", name, info.ID, err) //nolint:errcheck
		return false
	}
	if err := sp.Stop(name); err != nil {
		if runtime.IsSessionGone(err) {
			return false
		}
		fmt.Fprintf(stderr, "session reconciler: cleaning dead runtime session %s: %v\n", name, err) //nolint:errcheck
		return false
	}
	fmt.Fprintf(stderr, "session reconciler: cleaned dead runtime session %s\n", name) //nolint:errcheck
	// Close the bead so its `alias` metadata (and session_name) is
	// released. Otherwise the slot stays claimed by a dead session
	// and the next reconciler tick spawns a successor that fails
	// EnsureAliasAvailable with ErrSessionAliasExists, accumulating
	// asleep/runtime-missing ghosts on the same slot indefinitely
	// (gastownhall/gascity#2437).
	//
	// closeBead now releases any in-progress work assigned to this
	// session (via releaseWorkFromClosedSessionBead), so closing is
	// safe even when the session has assigned work. A session whose
	// runtime has been confirmed dead and stopped cannot be resumed,
	// so releasing its work is the correct action.
	//
	// closeBead is idempotent on already-closed beads.
	//
	// Only a row that claims the runtime it just lost is closed. A dormant
	// row (asleep, drained, suspended, quarantined, archived) records no
	// running incarnation: `gc session kill` stops the runtime and marks
	// the row asleep precisely so a later wake can start a fresh one, and
	// the dead pane is that sleep's leftover. Closing it would make the
	// session impossible to wake. Reaping the pane above is still right: it
	// frees the name for that wake.
	//
	// A committed manual conversation is never closed here either
	// (SESSION-LIFE-MANUAL-LOSS): its provider key, not the pane, holds the
	// conversation, so losing the pane leaves the row for the heal and the
	// next wake to resume.
	if claimsLive && !session.HasStartedManualConversation(info) {
		fmt.Fprintf(stderr, "session reconciler: closing session bead %s as dead-runtime (session %s, state %q)\n", info.ID, name, strings.TrimSpace(info.MetadataState)) //nolint:errcheck
		closeSeat(store, sw, info, closeWhy{reason: "dead-runtime", gate: closeReleasing}, clk.Now().UTC(), stderr)
	}
	return true
}

// reapRuntimesBoundToClosedBeads stops live runtime sessions whose
// GC_SESSION_ID identifies a session bead that has already been closed.
//
// This heals the case where a session_name (or its public alias) is reassigned
// from one bead to another — e.g. a named session is retired and the same
// identity is re-minted as a pool slot, or the two race over the alias and the
// loser is archived. The losing bead is closed, but its tmux runtime can keep
// running, still stamped with the closed bead's GC_SESSION_ID. The session_name
// is now owned by a different, live bead, so:
//   - `gc session attach <alias>` resolves to the live bead but lands on the
//     stale runtime (matched by name), which exits on the next interaction
//     because its own bead is gone; and
//   - the live bead cannot (re)bind the name because the corpse still holds it.
//
// cleanupDeadRuntimeSessionCorpses does not catch this: it walks *open* beads
// and only stops runtimes whose pane is already dead. Here the bead is *closed*
// and the runtime is very much alive, so we walk the other direction — over
// live runtimes — and reap any whose owning bead is confirmed closed.
//
// Safety: a runtime is only reaped when its GC_SESSION_ID names a bead the store
// confirms is closed. A runtime without a readable GC_SESSION_ID, or one whose
// bead is still open or cannot be fetched (e.g. another rig, or a transient
// store error), is left untouched. Active drains are left to the drainTracker.
//
// inv, when set, nominates the names to check and skips names whose listed
// incarnation the lane attributed to a bead the snapshot holds open. Every
// Stop still follows a fresh GetMeta of that name and a fresh exact-name
// listing that still shows it. cityPath keys the runtime-name lock.
func reapRuntimesBoundToClosedBeads(
	store beads.Store,
	sessionBeads *sessionBeadSnapshot,
	dt *drainTracker,
	sp runtime.Provider,
	inv *runtimeInventoryView,
	cityPath string,
	stderr io.Writer,
) int {
	return reapRuntimesBoundToClosedBeadsWith(store, sessionBeads, dt, sp, inv, cityPath, nil, stderr)
}

// reapRuntimesBoundToClosedBeadsWith is reapRuntimesBoundToClosedBeads that,
// with ownerless (the controller's sightings and owner lookup) set, also
// reaps a dead runtime whose owner no session store holds at all
// (reapOwnerlessRuntime, CONTRACT v5.10j).
func reapRuntimesBoundToClosedBeadsWith(
	store beads.Store,
	sessionBeads *sessionBeadSnapshot,
	dt *drainTracker,
	sp runtime.Provider,
	inv *runtimeInventoryView,
	cityPath string,
	ownerless *ownerlessReap,
	stderr io.Writer,
) int {
	if store == nil || sp == nil {
		return 0
	}
	if ownerless != nil {
		ownerless.sightings.begin()
		defer ownerless.sightings.end()
	}
	if stderr == nil {
		stderr = io.Discard
	}
	var visible []string
	var err error
	if inv != nil {
		inv.closedBound.source = inventorySourceLane
		visible, err = inv.listing()
	} else {
		visible, err = sp.ListRunning("")
	}
	partialList := runtime.IsPartialListError(err)
	if err != nil && !partialList {
		fmt.Fprintf(stderr, "session reconciler: listing runtime sessions for closed-bead reap: %v\n", err) //nolint:errcheck
		return 0
	}
	if partialList {
		fmt.Fprintf(stderr, "session reconciler: listing runtime sessions partially failed for closed-bead reap; checking %d visible session(s): %v\n", len(visible), err) //nolint:errcheck
	}
	if len(visible) == 0 {
		return 0
	}

	reaped := 0
	seen := make(map[string]bool, len(visible))
	for _, name := range visible {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if inv != nil {
			inv.closedBound.candidates++
			// The lane reads GC_SESSION_ID for each incarnation and refreshes
			// it, least recently read first; a failed refresh clears the
			// owner until a later read. This filter rests on GC_SESSION_ID
			// never changing within an incarnation: a runtime rebound to
			// another bead is a new incarnation, which carries no owner
			// until the lane reads it.
			if owner, ok := inv.owner(name); ok {
				if _, open := sessionBeads.FindInfoByID(owner); open {
					inv.closedBound.filtered++
					continue
				}
			}
			inv.closedBound.confirms++
		}

		// Attribute the runtime to a bead via GC_SESSION_ID. Without it we
		// cannot tell which bead owns the runtime, so we leave it alone.
		liveID, err := sp.GetMeta(name, "GC_SESSION_ID")
		if err != nil {
			continue
		}
		liveID = strings.TrimSpace(liveID)
		if liveID == "" {
			continue
		}

		// A runtime whose bead is still open is healthy (or is mid-wake and
		// will be); the snapshot holds only open beads, so a hit means leave it.
		if _, ok := sessionBeads.FindInfoByID(liveID); ok {
			continue
		}

		// The bead is not open. Confirm it is actually closed before reaping —
		// a missing or unreadable record must not trigger a stop. The read
		// goes past any cache: a reopen another process wrote without an
		// event leaves a cached row still saying closed.
		bead, err := beads.HandlesFor(store).Live.Get(liveID)
		if errors.Is(err, beads.ErrNotFound) && ownerless != nil {
			// No row at all: no closed owner to reap it, and no row's arm
			// sees it. Only a dead runtime of this city, confirmed across
			// sightings, is reaped (CONTRACT v5.10j).
			var nameOwnerID string
			if owner, ok := sessionBeads.FindInfoBySessionName(name); ok {
				nameOwnerID = owner.ID
			}
			if reapOwnerlessRuntime(store, cityPath, name, liveID, nameOwnerID, sp, ownerless, stderr) {
				reaped++
			}
			continue
		}
		if err != nil {
			continue
		}
		if bead.Status != "closed" {
			continue
		}

		// Teardown ordering for draining beads belongs to the drainTracker.
		if dt != nil && dt.get(liveID) != nil {
			continue
		}

		owner, _ := sessionBeads.FindInfoBySessionName(name)
		stopped, err := stopStillBoundClosedRuntimeLeased(store, cityPath, name, owner.ID, liveID, sp, inv != nil, stderr)
		if !stopped {
			continue
		}
		if err != nil {
			if runtime.IsSessionGone(err) {
				continue
			}
			fmt.Fprintf(stderr, "session reconciler: reaping runtime %q bound to closed bead %s: %v\n", name, liveID, err) //nolint:errcheck
			continue
		}
		fmt.Fprintf(stderr, "session reconciler: reaped runtime %q bound to closed session bead %s\n", name, liveID) //nolint:errcheck
		reaped++
	}
	return reaped
}

// stopStillBoundClosedRuntimeLeased is the closed-bead reap's Stop. A v2 start can
// put a fresh runtime under name while the reaper's reads run. Under the name
// lock, which the start holds across its provider Start, it re-reads the
// binding and stops only a runtime still bound to the closed bead liveID (P4
// F14); a name mid-start is skipped. A lane-nominated name (listed) may be
// gone by now, and providers whose GetMeta reads sidecar files (acp,
// subprocess) answer for a gone name, so it then stops only a name a fresh
// exact-name listing still shows, as a live listing would have. stopped
// reports whether Stop ran, and err is its raw error: the caller reports a reap
// only when this Stop removed the runtime, so it classifies a gone answer — a
// missing tmux server included — with runtime.IsSessionGone itself instead of
// having runtime.StopForCleanup turn it into success. The unlock is deferred,
// so a provider panic cannot leave the name locked.
//
// It runs under the runtime lease (R-a): the name's flock, plus the
// record on ownerID, the open row that owns name now, if any, so a start of
// that row on another host is excluded too. Another host's start with no open
// row yet is not; the Stop's identity re-read and object kills bound it. A
// record that cannot be taken for a reason other than busy falls back to the
// flock alone.
func stopStillBoundClosedRuntimeLeased(store beads.Store, cityPath, name, ownerID, liveID string, sp runtime.Provider, listed bool, stderr io.Writer) (bool, error) {
	_, release, err := tryRuntimeLease(store, cityPath, name, ownerID, session.RuntimeLeaseTTL(0))
	if err != nil && ownerID != "" && !errors.Is(err, session.ErrRuntimeLeaseBusy) {
		// The owner row's record could not be taken for a reason other than
		// busy (the store unreachable, the row closed): reap under the name's
		// flock alone, logged, as a controller stop does.
		fmt.Fprintf(stderr, "session reconciler: reaping runtime %q under its flock alone: %v\n", name, err) //nolint:errcheck
		_, release, err = tryRuntimeLease(nil, cityPath, name, "", session.RuntimeLeaseTTL(0))
	}
	if err != nil {
		if !errors.Is(err, session.ErrRuntimeLeaseBusy) {
			fmt.Fprintf(stderr, "session reconciler: reaping runtime %q skipped: %v\n", name, err) //nolint:errcheck
		}
		return false, nil
	}
	defer release()
	if again, err := sp.GetMeta(name, "GC_SESSION_ID"); err != nil || strings.TrimSpace(again) != liveID {
		return false, nil
	}
	// Decide again under the lease, on a fresh read: a row reopened since
	// the sweep read it closed owns its runtime again.
	if store != nil {
		if b, err := beads.HandlesFor(store).Live.Get(liveID); err != nil || b.Status != "closed" {
			return false, nil
		}
	}
	if listed {
		if names, _ := sp.ListRunning(name); !slices.Contains(names, name) {
			return false, nil
		}
	}
	return true, sp.Stop(name)
}

// fencedInfrastructureRootSet remembers, per city, which fenced roots —
// city infrastructure and detached user services — the orphan sweep has
// already reported. The set keeps the infrastructure name it was born
// with.
type fencedInfrastructureRootSet struct {
	mu     sync.Mutex
	byCity map[string]map[string]struct{}
}

var fencedInfrastructureRoots = &fencedInfrastructureRootSet{}

// sweepRootIsCityInfrastructure classifies a scanned root before the orphan
// sweep reaps it. It is a variable so tests can supply a classification the
// host does not produce under `go test`.
var sweepRootIsCityInfrastructure = proctable.RootIsCityInfrastructure

func (s *fencedInfrastructureRootSet) take(cityPath string) map[string]struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byCity[cityPath]
}

func (s *fencedInfrastructureRootSet) put(cityPath string, keys map[string]struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(keys) == 0 {
		delete(s.byCity, cityPath)
		return
	}
	if s.byCity == nil {
		s.byCity = make(map[string]map[string]struct{})
	}
	s.byCity[cityPath] = keys
}

// processRowRead is one of the orphan sweep's two reads of a root's session
// row: open with its decoded row, or not open (closed or absent).
type processRowRead struct {
	open bool
	info session.Info
}

// Process-sweep orphan rules (CONTRACT C4), named in the reap's log line.
const (
	processOrphanRowGone    = "row-closed-or-absent"
	processOrphanRowStopped = "row-stopped-runtime-gone"
)

// processStartSlack is how far before the row's stop a root must have started
// for rule 2. Linux derives a start time from whole-second btime and USER_HZ
// ticks, so it can read up to about a second early; a root started at or
// after the stop (a resume or pre_start process at the unchanged generation)
// must never read as older than it.
const processStartSlack = 2 * time.Second

// processRowStoppedAt is the row's last stop timestamp: slept_at, else
// suspended_at (raw, trimmed). "" when neither is set.
func processRowStoppedAt(info session.Info) string {
	if at := strings.TrimSpace(info.SleptAt); at != "" {
		return at
	}
	return strings.TrimSpace(info.SuspendedAt)
}

// processRootIncarnationOver is the orphan sweep's verdict (CONTRACT C4) on an
// untracked, reparented root, from the tick's snapshot read and a live store
// read of its row. It names the rule under which the root's incarnation is
// over, or returns "" when it is not, or the reads disagree:
//
//  1. both reads have the row closed or absent;
//  2. the row is open and its runtime provably gone, and the root predates
//     the row's stop: the scan's tracking is known, both reads have the row
//     open at one generation, name and stop timestamp, neither claims a live
//     runtime, the root's epoch is set and at most the generation, the root
//     started more than processStartSlack before the stop, and noLivePane
//     reports that the last complete inventory pass, by its own facts, lists
//     no live pane for the name.
//
// A missing or unparseable epoch, an unknown start time or a row with no stop
// timestamp admits only rule 1.
func processRootIncarnationOver(live runtime.LiveRuntime, snapshot, store processRowRead, trackingKnown bool, noLivePane func(name string) bool) string {
	if !snapshot.open && !store.open {
		return processOrphanRowGone
	}
	if !trackingKnown || !snapshot.open || !store.open || live.Epoch <= 0 || live.StartedAt.IsZero() {
		return ""
	}
	generation, err := strconv.Atoi(strings.TrimSpace(store.info.Generation))
	if err != nil || strings.TrimSpace(snapshot.info.Generation) != strings.TrimSpace(store.info.Generation) ||
		live.Epoch > generation {
		return ""
	}
	if sessionBeadClaimsLiveRuntime(snapshot.info) || sessionBeadClaimsLiveRuntime(store.info) {
		return ""
	}
	stopped := processRowStoppedAt(store.info)
	stoppedAt, err := time.Parse(time.RFC3339, stopped)
	if err != nil || processRowStoppedAt(snapshot.info) != stopped ||
		!live.StartedAt.Add(processStartSlack).Before(stoppedAt) {
		return ""
	}
	name := strings.TrimSpace(store.info.SessionName)
	if name == "" || strings.TrimSpace(snapshot.info.SessionName) != name || !noLivePane(name) {
		return ""
	}
	return processOrphanRowStopped
}

// processRootReapable is the orphan sweep's process guard (CONTRACT C4): the
// root is not this controller, it carries a start identity the kill can bind
// to, and it was reparented away from every tmux server, to init (PPID exactly
// 1) or to the subreaper observed adopting this controller's orphans
// (pidutil.DetectSubreapers), with no scanned tmux parent. An agent pane, or a
// detached handoff in its own tmux session, still has its tmux server as
// parent and is never reaped; a PPID of 0 is unreported and proves nothing.
func processRootReapable(live runtime.LiveRuntime, selfPID int, subreapers pidutil.Subreapers) bool {
	return live.PID != selfPID && live.StartIdentity != "" &&
		!live.ParentIsProviderInfrastructure && pidutil.IsReparentedOrphan(live.PPID, subreapers)
}

// processRootFence is why the sweep holds a reapable root's termination:
// the root is city infrastructure by argv, or a detached foreign systemd
// user service, reported with its unit, ppid and command name so a root
// the fence spares can be identified from the log. "" means the root may
// be reaped. A root the classifier cannot read (the scan's start identity
// is missing, or its command line is unreadable) returns the error, and the
// caller leaves it running: a root that cannot be classified is not
// reaped. The caller re-checks the fence every sweep and reports each
// fenced root once per process through the sweep's existing suppression.
func processRootFence(live runtime.LiveRuntime) (string, error) {
	infrastructure, err := sweepRootIsCityInfrastructure(live)
	if err != nil {
		return "", err
	}
	if infrastructure {
		return "city infrastructure (managed Dolt watchdog, bd proxy or nudge poller)", nil
	}
	if unit := proctable.DetachedUserServiceUnit(live.PID); unit != "" {
		return fmt.Sprintf("detached user service %s (ppid=%d name=%q)", unit, live.PPID, live.Name), nil
	}
	return "", nil
}

// processScanErrorLogRepeat is how often the orphan sweep repeats a scan
// error of an unchanged shape (mc-ygved): unreadable entries recur every
// tick on a busy host and say nothing new.
const processScanErrorLogRepeat = 10 * time.Minute

// processScanErrorLogs paces the orphan sweep's scan-error line per city.
var processScanErrorLogs = &scanErrorLog{last: map[string]scanErrorLogged{}}

// subreaperDetectErrorLogs paces the orphan sweep's line for a failed
// orphan-adopter detection per city.
var subreaperDetectErrorLogs = &scanErrorLog{last: map[string]scanErrorLogged{}}

// scanErrorLog remembers, per city, the last scan error the sweep logged.
type scanErrorLog struct {
	mu   sync.Mutex
	last map[string]scanErrorLogged
}

type scanErrorLogged struct {
	shape string
	at    time.Time
}

// report reports whether err is logged now: a failure of the whole scan
// always is (it bars rule 2 and must never be hidden); unreadable entries
// are, the first time their shape (proctable.ScanErrorShape) is seen, and
// again once processScanErrorLogRepeat has passed.
func (l *scanErrorLog) report(city string, err error, now time.Time) bool {
	if proctable.HasWholeScanFailure(err) {
		return true
	}
	return l.reportShape(city, proctable.ScanErrorShape(err), now)
}

// reportShape reports whether a failure of this shape is logged now: the
// first time it is seen for city, and again once processScanErrorLogRepeat
// has passed.
func (l *scanErrorLog) reportShape(city, shape string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if prev, ok := l.last[city]; ok && prev.shape == shape && now.Sub(prev.at) < processScanErrorLogRepeat {
		return false
	}
	l.last[city] = scanErrorLogged{shape: shape, at: now}
	return true
}

// sweepProcessTableOrphans terminates untracked, reparented process roots of
// this city whose incarnation is over (processRootIncarnationOver). inv, when
// set, is the tick's inventory view; without it, or when its pass is
// incomplete or stale, rule 2 never holds. Each kill is bound to the root's
// scanned start identity (TerminateRuntime re-checks it).
func sweepProcessTableOrphans(
	sp runtime.Provider,
	sessionBeads *sessionBeadSnapshot,
	inv *runtimeInventoryView,
	store beads.Store,
	cityPath string,
	stderr io.Writer,
) int {
	if sp == nil || store == nil {
		return 0
	}
	if stderr == nil {
		stderr = io.Discard
	}
	scanner, ok := runtime.AsProcessTableScanner(sp)
	if !ok {
		return 0
	}
	// Terminating a live runtime is irreversible, so an orphan verdict needs two
	// independent reads to agree: this tick's session-bead snapshot (the open
	// set) and a direct store lookup. Without a cleanly loaded snapshot there is
	// no second read — the tick path hands us nil when the list failed — so
	// no runtime can be proven orphaned this sweep; the next tick retries.
	if sessionBeads == nil {
		fmt.Fprintf(stderr, "session reconciler: skipping process-table orphan sweep: no session-bead snapshot to corroborate orphan verdicts\n") //nolint:errcheck
		return 0
	}
	if err := sessionBeads.LoadError(); err != nil {
		fmt.Fprintf(stderr, "session reconciler: skipping process-table orphan sweep: session-bead snapshot incomplete: %v\n", err) //nolint:errcheck
		return 0
	}
	found, err := scanner.FindRuntimesBySessionID("")
	if err != nil && processScanErrorLogs.report(cityPath, err, time.Now()) {
		fmt.Fprintf(stderr, "session reconciler: scanning process table for orphaned runtimes: %s\n", proctable.SummarizeScanError(err)) //nolint:errcheck
	}
	// IsTracked rests on the provider's session listing and per-session
	// GC_SESSION_ID reads. When either failed, a root of a live runtime can
	// read untracked, so this pass admits only rule 1. Unreadable process
	// entries only drop those processes from the results.
	trackingKnown := !proctable.HasWholeScanFailure(err)

	cityPath = normalizePathForCompare(strings.TrimSpace(cityPath))
	// A fenced root is reported once per process (pid + start time), not on
	// every patrol: a stamped watchdog, bd proxy or detached user service
	// stays fenced for its whole life. The set is replaced each sweep, so it
	// holds only roots that are still present and never grows past one
	// city's live infrastructure.
	previouslyFenced := fencedInfrastructureRoots.take(cityPath)
	fenced := make(map[string]struct{})
	defer fencedInfrastructureRoots.put(cityPath, fenced)
	selfPID := os.Getpid()
	// A failed detection leaves init as the only adopter: the sweep can then
	// miss an orphan of a subreaper, never take an owned child for one.
	subreapers, detectErr := pidutil.DetectSubreapers()
	if detectErr != nil && subreaperDetectErrorLogs.reportShape(cityPath, "detect", time.Now()) {
		fmt.Fprintf(stderr, "session reconciler: process-table orphan sweep counts only init as an orphan adopter: %v\n", detectErr) //nolint:errcheck
	}
	reaped := 0
	for _, live := range found {
		live.SessionID = strings.TrimSpace(live.SessionID)
		if live.SessionID == "" || live.IsTracked {
			continue
		}
		// The process-table scan is supervisor-wide: it walks all of /proc and
		// returns every gc session on the host, across every city. But `store`
		// here is this city's bead store and `sp` is this city's runtime
		// provider, so a sibling city's live session is invisible to both —
		// its bead lookup misses and IsTracked is false. Reaping on that basis
		// SIGTERMs another city's healthy session. Only consider runtimes
		// positively attributed to this city. When cityPath is unknown we
		// cannot attribute safely, so fall through to the existing checks.
		if cityPath != "" && normalizePathForCompare(strings.TrimSpace(live.City)) != cityPath {
			continue
		}
		if !processRootReapable(live, selfPID, subreapers) {
			continue
		}
		// The second read must be independent of the snapshot, and a cached
		// Get is not: it can hold the same stale closed row. Read live.
		var stored processRowRead
		bead, err := beads.HandlesFor(store).Live.Get(live.SessionID)
		switch {
		case err == nil && bead.Status != "closed":
			stored = processRowRead{open: true, info: sessionInfoFromBead(bead)}
		case err != nil && !errors.Is(err, beads.ErrNotFound):
			// transient/unreadable store error — do not destroy a live runtime on uncertainty
			fmt.Fprintf(stderr, "session reconciler: looking up process-table orphan session bead %s pid=%d: %v\n", live.SessionID, live.PID, err) //nolint:errcheck
			continue
		}
		snapInfo, snapOpen := sessionBeads.FindInfoByID(live.SessionID)
		rule := processRootIncarnationOver(live, processRowRead{open: snapOpen, info: snapInfo}, stored, trackingKnown, inv.noLivePane)
		if rule == "" {
			continue
		}
		// The root's incarnation is over — reap below, unless a kill-path
		// fence holds the termination. The root may be city infrastructure
		// that merely inherited the session's environment (a managed Dolt
		// scope watchdog, bd's db-proxy-child or gc's nudge poller started
		// from an agent shell): terminating one signals its process group
		// and takes the city's Dolt server down with it (#6316), and the
		// fence is per-process argv, so it also covers processes stamped
		// before their spawners began scrubbing session identity. Or it may
		// be a detached systemd user service: a foreign unit of its own whose
		// environment carries the session's identity (inherited from the user
		// manager's environment, or set with `systemd-run --user --setenv`).
		// It is not this session's runtime, and a later incarnation's cleanup
		// must not end it. A root that cannot be classified is left running
		// and reported.
		reason, err := processRootFence(live)
		if err != nil {
			fmt.Fprintf(stderr, "session reconciler: leaving process-table orphan pid=%d session=%s running: %v\n", live.PID, live.SessionID, err) //nolint:errcheck
			continue
		}
		if reason != "" {
			key := strconv.Itoa(live.PID) + ":" + proctable.RootStartIdentity(live.PID)
			fenced[key] = struct{}{}
			if _, reported := previouslyFenced[key]; !reported {
				fmt.Fprintf(stderr, "session reconciler: leaving process-table root pid=%d session=%s alone: %s\n", live.PID, live.SessionID, reason) //nolint:errcheck
			}
			continue
		}
		if err := scanner.TerminateRuntime(live); err != nil {
			fmt.Fprintf(stderr, "session reconciler: terminating process-table orphan pid=%d session=%s: %v\n", live.PID, live.SessionID, err) //nolint:errcheck
			continue
		}
		fmt.Fprintf(stderr, "session reconciler: reaped process-table orphan pid=%d session=%s (%s)\n", live.PID, live.SessionID, rule) //nolint:errcheck
		reaped++
	}
	return reaped
}

// closeSeatIfRuntimeStopped is closeSeat for a row whose runtime must be
// stopped first: a running runtime declines the close, never stopped here.
func closeSeatIfRuntimeStopped(store beads.Store, sw *SeatWork, sp runtime.Provider, info session.Info, why closeWhy, now time.Time, stderr io.Writer) bool {
	if stderr == nil {
		stderr = io.Discard
	}
	if name := strings.TrimSpace(info.SessionNameMetadata); name != "" && sp != nil && sp.IsRunning(name) {
		fmt.Fprintf(stderr, "session work guard: declining to close %s: runtime %q is still running\n", info.ID, name) //nolint:errcheck
		return false
	}
	return closeSeat(store, sw, info, why, now, stderr)
}

// recordSessionBeadStop records the stop of a live runtime that a session-bead
// retire or close just killed, so `gc events` shows the session going down. It
// runs only on the path where the runtime was running and is now confirmed
// stopped; a nil rec records nothing.
func recordSessionBeadStop(rec events.Recorder, beadID, sessionName, reason string) {
	if rec == nil {
		return
	}
	rec.Record(events.Event{
		Type:      events.SessionStopped,
		Actor:     "gc",
		Subject:   sessionName,
		Message:   fmt.Sprintf("stopped live session before retiring its bead: %s", reason),
		SessionID: beadID,
	})
}

func stopRuntimeBeforeSessionBeadMutation(
	cityPath string,
	store beads.Store,
	sp runtime.Provider,
	cfg *config.City,
	b beads.Bead,
	reason string,
	rec events.Recorder,
	stderr io.Writer,
) bool {
	if stderr == nil {
		stderr = io.Discard
	}
	sessionName := strings.TrimSpace(b.Metadata["session_name"])
	if sessionName == "" || sp == nil {
		return true
	}
	if !sp.IsRunning(sessionName) {
		return true
	}
	if err := controllerKillSessionRow(cityPath, store, sp, cfg, sessionInfoFromBead(b)); err != nil {
		fmt.Fprintf(stderr, "session beads: stopping %s %q (bead %s): %v\n", reason, sessionName, b.ID, err) //nolint:errcheck
		return false
	}
	if sp.IsRunning(sessionName) {
		fmt.Fprintf(stderr, "session beads: stopping %s %q (bead %s): still running after stop\n", reason, sessionName, b.ID) //nolint:errcheck
		return false
	}
	recordSessionBeadStop(rec, b.ID, sessionName, reason)
	return true
}

// stopRuntimeBeforeSessionBeadMutationInfo is the session.Info form of
// stopRuntimeBeforeSessionBeadMutation: it reads the session_name and id off Info
// (SessionNameMetadata / ID) and drives the identical stop-and-verify sequence, so
// it is byte-identical to the raw form. The raw form survives for the sync path.
func stopRuntimeBeforeSessionBeadMutationInfo(
	cityPath string,
	store beads.Store,
	sp runtime.Provider,
	cfg *config.City,
	info session.Info,
	reason string,
	rec events.Recorder,
	stderr io.Writer,
) bool {
	if stderr == nil {
		stderr = io.Discard
	}
	sessionName := strings.TrimSpace(info.SessionNameMetadata)
	if sessionName == "" || sp == nil {
		return true
	}
	if !sp.IsRunning(sessionName) {
		return true
	}
	if err := controllerKillSessionRow(cityPath, store, sp, cfg, info); err != nil {
		fmt.Fprintf(stderr, "session beads: stopping %s %q (bead %s): %v\n", reason, sessionName, info.ID, err) //nolint:errcheck
		return false
	}
	if sp.IsRunning(sessionName) {
		fmt.Fprintf(stderr, "session beads: stopping %s %q (bead %s): still running after stop\n", reason, sessionName, info.ID) //nolint:errcheck
		return false
	}
	recordSessionBeadStop(rec, info.ID, sessionName, reason)
	return true
}

// WI-6 R1: raw form is now oracle-only — reapStaleSessionBeads reads via
// staleReapStartBoundaryInfo. It survives solely as the raw side of the
// TestSessionClassifierInfoEquivalence timeBoolChecks "staleReapStartBoundary"
// row; delete it together with that row. The future marker in the
// "fresh-creating" fixture exercises raw/typed parity; the recent-wake fixture
// pins the last_woke_at boundary update on both forms.
func staleReapStartBoundary(b beads.Bead) (time.Time, bool) {
	if b.CreatedAt.IsZero() {
		return time.Time{}, false
	}
	startedAt := b.CreatedAt
	if raw := strings.TrimSpace(b.Metadata["pending_create_started_at"]); raw != "" {
		if attemptAt, err := time.Parse(time.RFC3339, raw); err == nil && attemptAt.After(startedAt) {
			startedAt = attemptAt
		}
	}
	if raw := strings.TrimSpace(b.Metadata["last_woke_at"]); raw != "" {
		if wokeAt, err := time.Parse(time.RFC3339, raw); err == nil && wokeAt.After(startedAt) {
			startedAt = wokeAt
		}
	}
	return startedAt, true
}

// staleReapStartBoundaryInfo is the session.Info sibling of staleReapStartBoundary:
// it computes the reap start boundary from Info.CreatedAt and the raw
// pending_create_started_at / last_woke_at mirrors, identical to the raw form.
// Equivalence is pinned by TestSessionClassifierInfoEquivalence.
func staleReapStartBoundaryInfo(i session.Info) (time.Time, bool) {
	if i.CreatedAt.IsZero() {
		return time.Time{}, false
	}
	startedAt := i.CreatedAt
	if raw := strings.TrimSpace(i.PendingCreateStartedAt); raw != "" {
		if attemptAt, err := time.Parse(time.RFC3339, raw); err == nil && attemptAt.After(startedAt) {
			startedAt = attemptAt
		}
	}
	if raw := strings.TrimSpace(i.LastWokeAt); raw != "" {
		if wokeAt, err := time.Parse(time.RFC3339, raw); err == nil && wokeAt.After(startedAt) {
			startedAt = wokeAt
		}
	}
	return startedAt, true
}

// closeBead sets final metadata on a session bead and closes it.
// This completes the bead's lifecycle record. The close_reason distinguishes
// why the bead was closed (e.g., "orphaned", "suspended").
//
// Follows the commit-signal pattern: metadata is written first, and Close
// is only called if all writes succeed. If any write fails, the bead stays
// open so the next tick retries the entire sequence.
//
// Ownership checks live in closeAllowed (closeSeat), which can see the full
// cross-store, multi-identifier assignment picture. closeBead remains the
// low-level commit+cascade closeSeat runs once the close is allowed.
//
// After a successful close, any non-closed work beads still assigned to
// this session (by bead ID, session_name, or configured named identity)
// have their assignee cleared and their status reset to "open" so the
// pool reconciler can re-pick them. Without this, work orphaned by a
// reap stays orphaned until someone clears the assignee by hand. That release
// reads every leg legs names (the city work store, the rigs, the bindings), not
// only store: on a split city store is the sessions binding, which holds none
// of the seat's claims (mc-3ixn3.16).
func closeBead(store beads.Store, sw *SeatWork, expected session.Info, reason string, now time.Time, stderr io.Writer) bool {
	return closeBeadPreservingAssignees(store, sw, expected, reason, nil, now, stderr)
}

// closeBeadPreservingAssignees is closeBead with an opt-in exception list: any
// assignee identity in preserve is left untouched on the work beads that carry
// it, instead of being cleared by the post-close release.
//
// The exception exists for work that the retiring bead never owned. A session
// bead can carry a runtime name or alias that belongs to a *configured*
// identity — one that outlives any single bead — and work claimed under that
// stable identity is demand for the identity, not for the dead bead. Clearing
// it there is not a repair: it destroys the very demand that would
// re-materialize the identity's canonical session, turning a recoverable
// name-collision into silently stranded work.
//
// With a nil or empty preserve set this behaves exactly like closeBead, which
// is the contract every other caller relies on.
func closeBeadPreservingAssignees(store beads.Store, sw *SeatWork, expected session.Info, reason string, preserve []string, now time.Time, stderr io.Writer) bool {
	id := expected.ID
	if stderr == nil {
		stderr = io.Discard
	}
	preserveSet := assigneePreserveSet(preserve)
	// Idempotence: closeBead is reached from every legacy close path
	// (closeSeat). On an already-closed
	// session bead each path can keep firing, with each call writing a
	// different terminal state via session.ClosePatch (gc_swept vs.
	// orphaned). The result is an unbounded metadata.state flap on the
	// closed bead — every write fires bd's on_update hook and emits a
	// bead.updated event. Skipping the write when status is already
	// closed is safe because all three callers are reconciler tick logic
	// that should be no-op on terminal beads.
	//
	// We reuse this Get result as the snapshot for releaseWorkFromClosedSessionBead.
	// A missing/failed Get is non-fatal — we still attempt the close, and
	// releaseOrphanedPoolAssignments on the next tick is our idempotent fallback.
	snapshot, snapshotErr := store.Get(id)
	if snapshotErr == nil && snapshot.Status == "closed" {
		return false
	}
	if reason == string(session.StateFailedCreate) {
		return closeFailedCreateBead(sessionFrontDoor(store), expected, now, stderr)
	}
	// The terminal metadata and the Close land together (ga-igcny0.1.1). On a
	// store with the atomic terminal close (native Dolt, SQLite, FileStore, or
	// a cache over one) they commit as ONE write fenced on the revision the
	// front door read. A concurrent writer, such as a wake stamping
	// state=awake, can then never leave the row closed with live-looking
	// metadata: it wins the fence, and the close re-reads. Every row the close
	// reads, the first included, must still carry the lifecycle facts and
	// incarnation of expected, the row the caller decided on. A wake, wake
	// request, or new incarnation that landed after that decision makes it
	// write nothing and report false (session.CommitMoved), and
	// the next tick decides again. If a concurrent closer wins instead, this call reports false and
	// leaves the release cascade to that closer. If the row it reads carries a
	// fresh `gc session kill` fence (#6749), the kill owns the row: the close
	// writes nothing and reports false, and the next tick decides again. Every
	// other store makes the same checks on one read, then keeps the single Tx
	// with the metadata ordered first. There the metadata may land while the
	// Close fails or never runs; the helper then reports failure and the open
	// row carries the close code as its state. The reconciler finishes that
	// interrupted close on a later tick (finishInterruptedClose).
	if commitLegacyClose(sessionFrontDoor(store), expected, session.ClosePatch(now, reason), now, stderr, "session") != session.CommitLanded {
		return false
	}
	// Cascade extmsg cleanup. Pool retirement funnels through closeBead;
	// named-session retirement calls this directly at
	// retireRemovedConfiguredNamedSessionBead. Without it, pool respawn
	// leaves zombie memberships and the successor never re-binds to
	// slack (#1939).
	cancelStateAssignedToRetiredSessionBead(store, id, now, stderr)
	if snapshotErr == nil {
		// A claim no lane serves stays on the closed row: stranded work, which
		// the seat's alert reports (owner ruling O5, revised).
		out := releaseWorkFromClosedSessionBeadExcept(store, sw, snapshot, preserveSet, stderr)
		strand(sw.stranded(), releaseSeatOfBead(snapshot), reason, out, now, stderr)
	}
	return true
}

// assigneePreserveSet normalizes an assignee exception list into the trimmed,
// non-empty set releaseWorkFromClosedSessionBeadExcept compares against. A nil
// or all-blank list yields a nil set, which preserves nothing.
func assigneePreserveSet(preserve []string) map[string]struct{} {
	if len(preserve) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(preserve))
	for _, val := range preserve {
		if val = strings.TrimSpace(val); val != "" {
			set[val] = struct{}{}
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

// releaseWorkFromClosedSessionBeadExcept is the close cascade: it clears the
// assignee on every open or in_progress work bead assigned to the closing
// session and resets in_progress work to open. An identity in preserve is
// dropped from the release, so work assigned under it keeps its assignee.
//
// The identities are the seat's ReleaseScope, the narrow set the close gates
// read, not the alias history: a gate that judged the seat free on one set
// must not have its cascade release on another. The rows are sw's, the read
// the gates answered from (mc-3ixn3.16), plus the close-time re-read of the
// same legs. They are released as read; ReleaseWorkBead fences each write on
// the row's status and assignee, so a row that moved on is left alone.
//
// store is the closing session's own store: the claim back-channel is cleared
// there.
//
// Best-effort: errors are logged to stderr but never fail the caller, since
// releaseOrphanedPoolAssignments at the top of the next reconcile tick is
// our idempotent fallback.
func releaseWorkFromClosedSessionBeadExcept(store beads.Store, sw *SeatWork, sessionBead beads.Bead, preserve map[string]struct{}, stderr io.Writer) ReleaseOutcome {
	if store == nil {
		return ReleaseOutcome{}
	}
	if stderr == nil {
		stderr = io.Discard
	}

	// The closing session is losing every bead it owns, so its claim
	// back-channel must stop naming one — otherwise a later reader of
	// `gc hook current` for this id would be handed a bead it no longer owns.
	if err := clearSessionCurrentClaim(store, sessionBead.ID); err != nil {
		fmt.Fprintf(stderr, "session beads: clearing current claim on closing session %s: %v\n", sessionBead.ID, err) //nolint:errcheck
	}

	// ga-n2d.2: the owning pool route, recovered from the closing session's own
	// template metadata, is the run_target fallback (releaseCloseCascade's
	// seatRoute). A polecat that pushed its branch but died before the refinery
	// handoff can leave work whose gc.routed_to was cleared; released with no
	// route it would be invisible to the pool demand probe. ReleaseWorkBead
	// stamps the fallback only when BOTH routed_to and run_target are empty,
	// and restoreCarriedWorkRoutes (#3421) then backfills gc.routed_to from it.
	// The close-time re-read (Late) adds what was assigned since sw's read.
	scope := releaseScopeOfBead(sessionBead, sw.Legs().cfg).except(preserve)
	out, err := ReleaseClaims(sw, scope, releaseSeatOfBead(sessionBead), releaseCloseCascade, ReleaseOpts{Late: true})
	logRelease(stderr, "closing", sessionBead.ID, out, err)
	return out
}

// resolveAgentTemplate returns the config agent template name for a given
// agent name. For non-pool agents, this is the agent's QualifiedName.
// For pool instances like "worker-3", this is the template "worker".
func resolveAgentTemplate(agentName string, cfg *config.City) string {
	if cfg == nil {
		return agentName
	}
	// Direct match: template identity without an instance suffix.
	for _, a := range cfg.Agents {
		if a.QualifiedName() == agentName {
			return a.QualifiedName()
		}
	}
	// Pool instance: name matches "{template}-{slot}".
	for _, a := range cfg.Agents {
		qn := a.QualifiedName()
		if a.SupportsInstanceExpansion() && strings.HasPrefix(agentName, qn+"-") {
			suffix := agentName[len(qn)+1:]
			if _, err := strconv.Atoi(suffix); err == nil {
				return qn
			}
		}
	}
	return agentName // fallback: treat agent name as template
}

// resolvePoolSlot extracts the pool slot number from a pool instance name.
// Handles both current "<template>-<n>" and legacy "<template>-gc-<n>" naming.
// Returns 0 for non-pool agents or if template doesn't match.
func resolvePoolSlot(agentName, template string) int {
	return session.PoolSlotFromName(agentName, template)
}

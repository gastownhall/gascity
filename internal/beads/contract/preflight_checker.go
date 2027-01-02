package contract

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	beadsschema "github.com/steveyegge/beads/schema"

	"github.com/gastownhall/gascity/internal/fsys"
)

// PreflightBDContext is the bd-reported backend state for a beads scope.
//
// It carries no schema version. `bd context --json`'s top-level
// "schema_version" is bd's JSON envelope format version (cmd/bd/output.go's
// JSONSchemaVersion constant, currently 1), stamped onto every JSON response;
// it is not the database's migration cursor. The database's schema is read
// directly over SQL; see PreflightSchemaCursors and
// PreflightChecker.DatabaseSchemaCursors.
type PreflightBDContext struct {
	Backend   string
	DoltMode  string
	BDVersion string
}

// PreflightSchemaCursors is the beads database's own migration counters, read
// directly over SQL (internal/beads/proxyendpoint.ReadCursorReportOverConn) —
// the authoritative schema signal. Main is the ordinary-lane migration
// cursor; Ignored is the ignored-lane cursor, gated only when IgnoredChecked
// is true. IgnoredChecked=false means the reader could not evaluate the
// ignored lane (an unwired or stub reader), so the ignored cursor is not
// gated. The production reader evaluates the lane on every successful read,
// including a lane that has never been touched: such a database reports
// Ignored=0 with IgnoredChecked=true and is gated as behind, because opening
// it would let the linked library apply the pending ignored-lane migrations.
type PreflightSchemaCursors struct {
	Main           int
	Ignored        int
	IgnoredChecked bool
}

// PreflightChecker evaluates whether a beads scope may use native storage.
type PreflightChecker struct {
	// FS reads .beads/metadata.json. A nil FS uses fsys.OSFS.
	FS fsys.FS
	// Provider is the already-resolved beads provider name from configuration.
	Provider string
	// BDContext reads bd context state for the scope.
	BDContext func(scope string) (PreflightBDContext, error)
	// DatabaseProjectID reads the authoritative database _project_id for the scope.
	DatabaseProjectID func(scope string) (string, bool, error)
	// DatabaseSchemaCursors reads the database's own migration cursors for the
	// scope, directly over SQL (see PreflightSchemaCursors). This is the
	// authoritative schema signal checkSchemaCompat gates eligibility on; a nil
	// func or a (_, false, _) / error result WARNs rather than failing, since it
	// means the signal could not be read, not that the database disagrees.
	DatabaseSchemaCursors func(scope string) (PreflightSchemaCursors, bool, error)
	// AllowSchemaBehindMigrate reports whether the city owning the scope has
	// explicitly opted in to letting the linked beads library migrate the
	// scope's database forward when its schema is behind the library's
	// ceiling. The opt-in is expressed through the city's
	// beads.allow_schema_behind_migrate config field (resolved via
	// internal/rollout), with GC_BEADS_ALLOW_SCHEMA_BEHIND_MIGRATE as a
	// break-glass env override; this package stays rollout-agnostic and simply
	// receives the already-resolved bool through this func. Nil defaults to no
	// opt-in (behind FAILs).
	AllowSchemaBehindMigrate func(scope string) bool
	// DeferIdentityToNativeOpen reports whether, when the direct database probe
	// cannot confirm project_id, the scope should stay native-eligible and defer
	// authoritative identity verification to beadslib's native-open path
	// (verifyProjectIdentity over the authenticated connection) instead of
	// degrading off the native store. It is true for external endpoints such as
	// a hosted beads-gateway, whose EIA-as-username + TLS credential-command auth
	// the control-plane root/plaintext probe cannot replicate, but whose database
	// _project_id beadslib still verifies at open time — refusing to connect, and
	// falling back to BdStore, on mismatch. Nil defaults to no deferral (Warn).
	DeferIdentityToNativeOpen func(scope string) bool
	// SkipIdentityProbe reports whether the scope is known in advance to be
	// unable to authenticate the direct root/plaintext probe (a remote hosted
	// beads-gateway or hub). It gates both direct probes: when it returns
	// true, neither DatabaseProjectID (identity) nor DatabaseSchemaCursors
	// (schema) is dialed, and both checks defer to native-open verification.
	// Nil means never skip.
	SkipIdentityProbe func(scope string) bool
	// BeadsLibraryVersion is the linked github.com/steveyegge/beads module
	// version. Empty means infer it from build info.
	BeadsLibraryVersion string
	// BeadsLibraryReplaced reports whether a go.mod replace directive supplied
	// the linked beads library, in which case its version identifies the
	// replacement rather than a beads release. Set together with
	// BeadsLibraryVersion; leaving both zero infers them from build info.
	BeadsLibraryReplaced bool
	// SchemaLatestVersion overrides the linked beads library's schema ceiling
	// (github.com/steveyegge/beads/schema.LatestVersion()), the authoritative
	// number of migrations the linked library can open. Zero infers it from
	// the real linked library. Tests set this so a version_compat expectation
	// does not drift every time the pinned beads version ships new migrations.
	SchemaLatestVersion int
	// SchemaLatestIgnoredVersion is the linked beads library's ignored-lane
	// schema ceiling (schema.LatestIgnoredVersion(), not exported by beads;
	// internal/beads.SchemaCursorIgnored pins it for callers that can import
	// internal/beads). Zero means the ignored lane is not gated at all — a
	// caller that cannot supply this value still gets a correct, if partial,
	// check on the main lane alone.
	SchemaLatestIgnoredVersion int
	// SchemaSeriesFloor is the lowest main-lane schema cursor of the linked
	// beads library's release series (internal/beads.SchemaCursorSeriesFloor).
	// AllowSchemaBehindMigrate consents only to a migration within that
	// series: a database whose main cursor is below the floor fails the
	// schema gate whatever the opt-in says (PHASE3 P3-03). Zero fails closed:
	// the floor is taken to be the library's own ceiling, so an opt-in never
	// crosses a series the caller did not state.
	SchemaSeriesFloor int
	// SchemaSeries is the linked beads library's release series as
	// "major.minor" (internal/beads.SchemaCursorSeries). The opt-in is also
	// inert when the bd that `bd context` reports is of an older series. Empty
	// reads the series from the linked library's own version; when that is
	// unconfirmable too, only the floor rule applies.
	SchemaSeries string
}

// Check runs the beads backend preflight for scope and returns typed diagnostics.
func (c PreflightChecker) Check(scope string) (PreflightResult, error) {
	metadata, err := c.readMetadata(scope)
	if err != nil {
		return PreflightResult{}, err
	}
	providerCheck := c.checkProvider()
	metadataCheck := c.checkMetadataBackend(metadata)

	// `bd context` is a subprocess per scope (~0.3-0.4 s, plus the git probes
	// bd runs to resolve the repo). Its answer can only matter when the
	// checks that precede it pass: once provider_contract or metadata_backend
	// FAILs, the verdict is BLOCKED, and because those checks come FIRST in
	// the order, they are also the gate and fallback reason whatever bd
	// context would have said. So bd context is not consulted for a scope
	// that is already blocked (e.g. a non-dolt backend, which is every scope
	// of a postgres city). Nothing is cached: every Check re-reads metadata,
	// so a long-lived controller sees an operator's config change on the next
	// open exactly as before.
	//
	// The same holds for the database probes. identity_match's production
	// reader dials whatever endpoint the scope's .beads/config.yaml resolves
	// (cmd/gc.canonicalScopeDoltTarget), and a scope whose metadata names a
	// non-dolt backend can still carry the dolt.host/dolt.port residue of a
	// migration -- so on the blocked branch it used to spend seconds pinging
	// a Dolt server whose answer could not change a BLOCKED verdict. Neither
	// identity nor schema is probed once an earlier check has blocked; the
	// project_id presence check, which reads metadata only, still runs.
	var (
		checks   []PreflightCheckResult
		bdCtxErr error
	)
	if blocker, blocked := firstFailedCheck(providerCheck, metadataCheck); blocked {
		checks = []PreflightCheckResult{
			providerCheck,
			metadataCheck,
			bdContextNotConsultedCheck(PreflightCheckBDContextAgreement, blocker),
			bdContextNotConsultedCheck(PreflightCheckDoltModeSafe, blocker),
			identityNotConsultedCheck(metadata, blocker),
			schemaCompatNotConsultedCheck(blocker),
			bdContextNotConsultedCheck(PreflightCheckBDVersionHint, blocker),
			c.checkContractShape(metadata),
		}
	} else {
		var bdCtx PreflightBDContext
		bdCtx, bdCtxErr = c.readBDContext(scope)
		checks = []PreflightCheckResult{
			providerCheck,
			metadataCheck,
			c.checkBDContextAgreement(metadata, bdCtx, bdCtxErr),
			c.checkDoltModeSafe(metadata, bdCtx, bdCtxErr),
			c.checkIdentityMatch(scope, metadata),
			c.checkSchemaCompat(scope, bdVersionForSchemaCompat(bdCtx, bdCtxErr)),
			c.checkBDVersionHint(bdCtx, bdCtxErr),
			c.checkContractShape(metadata),
		}
	}
	verdict := preflightVerdictForChecks(checks)
	// A DEGRADED verdict caused solely by an unreachable bd context (e.g. a
	// non-git city root where `bd context` cannot resolve a repo root) is
	// upgraded to ELIGIBLE when gc has INDEPENDENTLY verified the dolt backend
	// — the identity_match check connects to the dolt server and matches
	// project_id. That direct verification is stronger evidence than bd
	// context's cross-check, so an inability to also cross-verify via bd's
	// cwd-sensitive context command must not force the per-call bd fallback.
	eligibleViaIdentityFallback := false
	if verdict == PreflightVerdictDegraded && bdCtxErr != nil && degradedOnlyByUnreachableBDContext(checks) {
		verdict = PreflightVerdictEligible
		eligibleViaIdentityFallback = true
	}
	result := PreflightResult{
		Verdict:                           verdict,
		Scope:                             scope,
		Checks:                            checks,
		RepairSteps:                       preflightRepairSteps(checks),
		NativeStoreEligible:               verdict == PreflightVerdictEligible,
		NativeEligibleViaIdentityFallback: eligibleViaIdentityFallback,
	}
	if verdict != PreflightVerdictEligible {
		result.Fallback = PreflightFallbackBdStore
		result.FallbackReason = preflightFallbackReason(checks)
	}
	return NewPreflightResult(result), nil
}

// firstFailedCheck returns the first FAILed check among checks.
func firstFailedCheck(checks ...PreflightCheckResult) (PreflightCheckResult, bool) {
	for _, check := range checks {
		if check.State == PreflightCheckFail {
			return check, true
		}
	}
	return PreflightCheckResult{}, false
}

// bdContextNotConsultedCheck reports a bd-context-derived check that was not
// evaluated because blocker already FAILed ahead of it. It WARNs rather than
// PASSes: nothing was verified, and a WARN can neither move the gate nor the
// fallback reason off the earlier FAIL, nor add a repair step.
func bdContextNotConsultedCheck(id PreflightCheckID, blocker PreflightCheckResult) PreflightCheckResult {
	return NewPreflightCheckResult(id, PreflightCheckWarn,
		fmt.Sprintf("bd context not consulted; native store is already blocked by %s", blocker.ID),
		PreflightDetails{MetadataBackend: blocker.Details.MetadataBackend, Provider: blocker.Details.Provider})
}

// schemaCompatNotConsultedCheck reports that the database schema cursor probe
// was not run because blocker already FAILed ahead of it. Unlike bd context,
// this probe opens a database connection (~seconds, not a subprocess), so
// skipping it on an already-blocked scope avoids a pointless dial in addition
// to avoiding a pointless subprocess.
func schemaCompatNotConsultedCheck(blocker PreflightCheckResult) PreflightCheckResult {
	return NewPreflightCheckResult(PreflightCheckVersionCompat, PreflightCheckWarn,
		fmt.Sprintf("database schema not probed; native store is already blocked by %s", blocker.ID),
		PreflightDetails{MetadataBackend: blocker.Details.MetadataBackend, Provider: blocker.Details.Provider})
}

// identityNotConsultedCheck reports identity_match for a scope blocker already
// FAILed: the metadata-only half (is project_id present?) is still evaluated,
// because it needs no dial and names a real repair, but the database is not
// asked for its _project_id. It WARNs when project_id is present and FAILs
// exactly as checkIdentityMatch does when it is missing; neither state can move
// the gate or the fallback reason off the blocker's FAIL, which comes first.
func identityNotConsultedCheck(metadata preflightMetadata, blocker PreflightCheckResult) PreflightCheckResult {
	details := PreflightDetails{MetadataProjectID: metadata.ProjectID}
	if metadata.ProjectID == "" {
		return NewPreflightCheckResult(PreflightCheckIdentityMatch, PreflightCheckFail, "metadata project_id is missing", details)
	}
	return NewPreflightCheckResult(PreflightCheckIdentityMatch, PreflightCheckWarn,
		fmt.Sprintf("database identity not probed; native store is already blocked by %s", blocker.ID), details)
}

func (c PreflightChecker) readMetadata(scope string) (preflightMetadata, error) {
	files := c.FS
	if files == nil {
		files = fsys.OSFS{}
	}
	path := filepath.Join(scope, ".beads", "metadata.json")
	data, err := files.ReadFile(path)
	if err != nil {
		return preflightMetadata{}, fmt.Errorf("read preflight metadata %s: %w", path, err)
	}
	var metadata preflightMetadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return preflightMetadata{}, fmt.Errorf("parse preflight metadata %s: %w", path, err)
	}
	return metadata.trimmed(), nil
}

func (c PreflightChecker) checkProvider() PreflightCheckResult {
	provider := strings.TrimSpace(c.Provider)
	details := PreflightDetails{Provider: provider}
	switch {
	case ProviderUsesBDContract(provider):
		return NewPreflightCheckResult(PreflightCheckProviderContract, PreflightCheckPass, "Provider exposes bd contract", details)
	case provider == "":
		return NewPreflightCheckResult(PreflightCheckProviderContract, PreflightCheckFail, "Beads provider is not configured", details)
	default:
		return NewPreflightCheckResult(PreflightCheckProviderContract, PreflightCheckFail, fmt.Sprintf("Provider %q does not expose the bd contract", provider), details)
	}
}

// ProviderUsesBDContract reports whether provider exposes the bd-compatible
// store contract needed for native-store preflight and fallback decisions.
func ProviderUsesBDContract(provider string) bool {
	provider = strings.TrimSpace(provider)
	if provider == "" || provider == "bd" {
		return true
	}
	if !strings.HasPrefix(provider, "exec:") {
		return false
	}
	base := strings.TrimSuffix(filepath.Base(strings.TrimPrefix(provider, "exec:")), ".sh")
	return base == "gc-beads-bd"
}

// nativeStoreBackends is the set of metadata backends the native store can
// serve. It is the single answer to "may a native open even be attempted for
// this metadata backend?": both the preflight's metadata_backend check and the
// store factory's probe-free pre-check (internal/beads.decideMetadataBackend)
// read it, so the two cannot disagree. Every backend outside it is decided from
// metadata.json alone — no bd context, no database dial — because no probe
// answer can make it native-eligible.
//
// It deliberately names what the native store SERVES, not what it refuses:
// a backend this build has never heard of falls outside the set without
// anyone having to list it.
var nativeStoreBackends = map[string]bool{
	"dolt": true,
}

// NativeStoreServesBackend reports whether the native store can serve a scope
// whose .beads/metadata.json names backend. The empty backend is not served:
// metadata that names nothing is the preflight's "missing" FAIL.
func NativeStoreServesBackend(backend string) bool {
	return nativeStoreBackends[strings.TrimSpace(backend)]
}

// UnsupportedMetadataBackendSummary is the operator-facing reason a scope whose
// metadata names a backend outside the native store's set falls back to the bd
// CLI. The preflight check and the factory's probe-free pre-check share it so
// the logged reason is the same sentence whichever of the two decided.
func UnsupportedMetadataBackendSummary(backend string) string {
	return fmt.Sprintf("Metadata backend %q is unsupported; the native store serves dolt only", strings.TrimSpace(backend))
}

func (c PreflightChecker) checkMetadataBackend(metadata preflightMetadata) PreflightCheckResult {
	details := PreflightDetails{MetadataBackend: metadata.Backend}
	switch {
	case metadata.Backend == "":
		return NewPreflightCheckResult(PreflightCheckMetadataBackend, PreflightCheckFail, "Metadata backend is missing", details)
	case NativeStoreServesBackend(metadata.Backend):
		return NewPreflightCheckResult(PreflightCheckMetadataBackend, PreflightCheckPass, fmt.Sprintf("Metadata backend is %s", metadata.Backend), details)
	default:
		return NewPreflightCheckResult(PreflightCheckMetadataBackend, PreflightCheckFail, UnsupportedMetadataBackendSummary(metadata.Backend), details)
	}
}

func (c PreflightChecker) readBDContext(scope string) (PreflightBDContext, error) {
	if c.BDContext == nil {
		return PreflightBDContext{}, fmt.Errorf("bd context reader is not configured")
	}
	ctx, err := c.BDContext(scope)
	ctx.Backend = strings.TrimSpace(ctx.Backend)
	ctx.DoltMode = strings.TrimSpace(ctx.DoltMode)
	ctx.BDVersion = strings.TrimSpace(ctx.BDVersion)
	return ctx, err
}

func (c PreflightChecker) checkBDContextAgreement(metadata preflightMetadata, ctx PreflightBDContext, err error) PreflightCheckResult {
	details := PreflightDetails{MetadataBackend: metadata.Backend}
	details.BDContextBackend = ctx.Backend
	if err != nil {
		// Unreachable bd context (e.g. a non-git city root where `bd context`
		// cannot run) is not evidence of backend DISAGREEMENT — only that we
		// cannot cross-verify. Degrade (opt-in) rather than hard-block; a real
		// mismatch is still caught below once bd context is readable.
		return NewPreflightCheckResult(PreflightCheckBDContextAgreement, PreflightCheckWarn, "bd context is unreachable; cannot cross-verify backend agreement", details)
	}
	if details.MetadataBackend == "" || details.BDContextBackend == "" {
		return NewPreflightCheckResult(PreflightCheckBDContextAgreement, PreflightCheckFail, "bd context agreement cannot be determined", details)
	}
	if details.MetadataBackend != details.BDContextBackend {
		return NewPreflightCheckResult(PreflightCheckBDContextAgreement, PreflightCheckFail, fmt.Sprintf("Metadata backend=%s; bd context reports backend=%s", details.MetadataBackend, details.BDContextBackend), details)
	}
	return NewPreflightCheckResult(PreflightCheckBDContextAgreement, PreflightCheckPass, "bd context agrees with metadata backend", details)
}

func (c PreflightChecker) checkDoltModeSafe(metadata preflightMetadata, ctx PreflightBDContext, err error) PreflightCheckResult {
	details := PreflightDetails{
		MetadataBackend:   metadata.Backend,
		BDContextBackend:  ctx.Backend,
		BDContextDoltMode: ctx.DoltMode,
	}
	if err != nil {
		// Unreachable bd context cannot confirm dolt server mode; degrade
		// (opt-in) rather than hard-block. embedded mode is still rejected
		// below once bd context is readable.
		return NewPreflightCheckResult(PreflightCheckDoltModeSafe, PreflightCheckWarn, "bd context is unreachable; cannot confirm dolt server mode", details)
	}
	if metadata.Backend != "dolt" || ctx.Backend != "dolt" {
		return NewPreflightCheckResult(PreflightCheckDoltModeSafe, PreflightCheckPass, "Dolt mode check is not required for non-dolt backend", details)
	}
	switch ctx.DoltMode {
	case "server":
		return NewPreflightCheckResult(PreflightCheckDoltModeSafe, PreflightCheckPass, "bd context reports dolt server mode", details)
	case "proxied-server":
		return NewPreflightCheckResult(PreflightCheckDoltModeSafe, PreflightCheckPass, "bd context reports proxied Dolt server mode", details)
	case "embedded":
		return NewPreflightCheckResult(PreflightCheckDoltModeSafe, PreflightCheckFail, "dolt_mode=embedded; native store requires Dolt server mode (bd context must report dolt_mode=server) — falling back to per-call bd. See troubleshooting.", details)
	default:
		return NewPreflightCheckResult(PreflightCheckDoltModeSafe, PreflightCheckFail, "bd context reports unsupported dolt mode", details)
	}
}

func (c PreflightChecker) checkIdentityMatch(scope string, metadata preflightMetadata) PreflightCheckResult {
	details := PreflightDetails{MetadataProjectID: metadata.ProjectID}
	if metadata.ProjectID == "" {
		return NewPreflightCheckResult(PreflightCheckIdentityMatch, PreflightCheckFail, "metadata project_id is missing", details)
	}
	if c.DatabaseProjectID == nil {
		return NewPreflightCheckResult(PreflightCheckIdentityMatch, PreflightCheckWarn, "database project_id reader is not configured", details)
	}
	// The direct SQL probe connects as root over plaintext and cannot
	// authenticate a remote hosted beads-gateway or hub, whose identity is
	// proven by an EIA-as-username + TLS credential command the control plane
	// does not replicate here. For such endpoints the authoritative database
	// _project_id is verified by beadslib at native-open time
	// (verifyProjectIdentity over the authenticated connection), which
	// refuses to connect on mismatch and drops the scope to BdStore — the
	// same open-time gate BdStore itself relies on. Consult SkipIdentityProbe
	// *before* dialing: a scope it is true for is known in advance to be
	// unable to authenticate the direct probe, so dialing it anyway would
	// only produce a rejected-authentication attempt on the remote server for
	// a check whose answer is already decided (gastownhall/gascity#5965).
	if c.SkipIdentityProbe != nil && c.SkipIdentityProbe(scope) {
		return NewPreflightCheckResult(PreflightCheckIdentityMatch, PreflightCheckPass, "database identity deferred to native-open verification (external endpoint, probe skipped)", details)
	}
	dbProjectID, ok, err := c.DatabaseProjectID(scope)
	details.DBProjectID = strings.TrimSpace(dbProjectID)
	if err != nil || !ok || details.DBProjectID == "" {
		// An external endpoint whose probe could not confirm project_id (for
		// example a proxied or loopback-external scope) defers to the same
		// native-open identity gate rather than claiming a confirmation the
		// control plane cannot make, so the scope stays native-eligible without
		// a false proof.
		if c.DeferIdentityToNativeOpen != nil && c.DeferIdentityToNativeOpen(scope) {
			return NewPreflightCheckResult(PreflightCheckIdentityMatch, PreflightCheckPass, "database identity deferred to native-open verification (external endpoint)", details)
		}
		// A local endpoint, whose probe should have succeeded, still degrades
		// so its genuine probe failure is not silently ignored.
		return NewPreflightCheckResult(PreflightCheckIdentityMatch, PreflightCheckWarn, "database project_id could not be confirmed", details)
	}
	if metadata.ProjectID != details.DBProjectID {
		return NewPreflightCheckResult(PreflightCheckIdentityMatch, PreflightCheckFail, "project_id mismatch", details)
	}
	return NewPreflightCheckResult(PreflightCheckIdentityMatch, PreflightCheckPass, "project_id matches", details)
}

// checkSchemaCompat validates that the beads database's own migration cursors
// — read directly over SQL (DatabaseSchemaCursors), never from bd context's
// JSON envelope (see PreflightBDContext) — are ones the linked beads library
// can actually open. This is the eligibility gate for native-store
// activation: its verdict (not checkBDVersionHint's) decides PASS/FAIL.
//
// beads' own rule (internal/storage/schema/schema.go; the line numbers below
// are github.com/steveyegge/beads@v1.3.4's). beads v1.4.0 adds a migrate
// consent gate in front of all of it: MigrateUp (schema.go:973-983 there)
// refuses a store whose main lane is behind, before any write, with a
// *MigrateConsentError, unless BD_ALLOW_MIGRATE or BD_ALLOW_REMOTE_MIGRATE is
// set in the process environment or the caller is `bd migrate schema`. A
// fresh database and one at the latest version never consult it.
//   - DB schema AHEAD of the linked library's LatestVersion() (or, on the
//     ignored lane, LatestIgnoredVersion()) is always refused: CheckForwardDrift
//     (schema.go:161, backed by checkSchemaSkew, schema.go:133) runs
//     unconditionally on every dolt open (internal/storage/dolt/store.go:2098),
//     before a writable open even reaches migration, and returns a
//     *SchemaSkewError the open surfaces unless the operator opts in with
//     BD_IGNORE_SCHEMA_SKEW=1. gc must not assume that opt-in, so schema-ahead
//     is always a hard FAIL here, with no opt-in to bypass it.
//   - DB schema AT LatestVersion() opens cleanly and is PASS.
//   - DB schema BEHIND LatestVersion() is NOT automatically safe to treat as
//     PASS: a writable open (the only path gc's native store server-mode dolt
//     uses; embedded mode is already refused by checkDoltModeSafe) migrates a
//     behind schema up to LatestVersion() via initSchema (dolt/store.go,
//     around line 2960). That migration is gated behind
//     CheckSharedStoreMigrateGate/CheckRemoteMigrateGateForRemoteWithRemoteCheckAndAdopt
//     (dolt/store.go sharedServerDatabase + initSchema's gate selection,
//     around lines 2874-3024) whenever sharedServerDatabase(cfg) is true,
//     refusing with a *RemoteMigrateGateError
//     (internal/storage/schema/remote_migrate_gate.go:58-76, citing
//     gastownhall/beads#4259 and #5920) unless the operator passes --force,
//     sets BD_ALLOW_REMOTE_MIGRATE=1, or gives migrate-verb consent — so a
//     behind schema is never dangerously auto-migrated, but it DOES let the
//     linked library migrate a database gc did not create and may share with
//     other bd clients. That is a real, consequential action gc must not take
//     on an operator's behalf by default: behind-without-opt-in is FAIL here,
//     staying on BdStore (which never opens the library's writable path
//     directly) until AllowSchemaBehindMigrate explicitly consents.
//     (CheckBehindDrift, schema.go:193, which hard-fails a behind schema, is
//     only ever called from the embeddeddolt backend's read-only path, which
//     gc's native store does not use.)
//
// Both lanes are gated for the same reason internal/beads.CursorsMatchPinned
// gates both for the proxied lane: bd's own shared-store migration gate
// consults the main lane alone, and MigrateUp then applies pending
// IGNORED-lane migrations without asking anyone, so a reader that checked
// only the main cursor would never see an ignored-lane migrate coming.
//
// This check covers only the LOCAL half of version/schema compatibility: the
// schema a city's own dolt database carries against the linked beads library
// this gc binary embeds. It intentionally does not attempt a remote
// wire-compat check (a checkWireCompat negotiating a bdhttp protocol
// handshake against a remote beads-gateway endpoint) — that needs protocol
// version negotiation beads does not yet expose on this release train
// (tracked as beads S6, not yet merged upstream). Until that lands, a
// proxied/remote scope's wire compatibility is unverified here; this check's
// own DeferIdentityToNativeOpen deferral (see preflightIdentityDeferredReader,
// shared with checkIdentityMatch) is the closest current substitute, deferring
// to native-open's own handshake failure rather than a preflight-time guess.
// Add checkWireCompat as a new named check alongside this one once beads S6
// ships a probe surface.
func (c PreflightChecker) checkSchemaCompat(scope, bdVersion string) PreflightCheckResult {
	details := PreflightDetails{}
	if c.DatabaseSchemaCursors == nil {
		return NewPreflightCheckResult(PreflightCheckVersionCompat, PreflightCheckWarn, "database schema cursor reader is not configured", details)
	}
	if c.SkipIdentityProbe != nil && c.SkipIdentityProbe(scope) {
		return NewPreflightCheckResult(PreflightCheckVersionCompat, PreflightCheckPass, "database schema deferred to native-open verification (external endpoint, probe skipped)", details)
	}
	cursors, ok, err := c.DatabaseSchemaCursors(scope)
	if err != nil || !ok {
		// Mirrors checkIdentityMatch's external-endpoint deferral: the direct
		// SQL cursor probe dials as plaintext root and cannot authenticate an
		// externally hosted beads-gateway (EIA-as-username + TLS credential
		// command only), so a probe failure there is routine, not evidence of a
		// schema mismatch. For such an endpoint beads' own open-time gates are
		// the authoritative check — CheckForwardDrift refuses forward schema
		// skew unconditionally on every open, and a behind schema meets the
		// shared/remote migrate consent gate — so defer to native open rather
		// than guessing here and degrading an otherwise-healthy external city
		// to BdStore. A local endpoint, whose probe should have succeeded,
		// still degrades so its genuine probe failure is not silently ignored.
		// For an opted-in city the deferral WARNs (deferredSchemaCompat).
		if c.DeferIdentityToNativeOpen != nil && c.DeferIdentityToNativeOpen(scope) {
			return c.deferredSchemaCompat(scope, details)
		}
		// A probe failure is not evidence of a schema mismatch — only that the
		// signal could not be read (e.g. the database is unreachable). Degrade
		// (opt-in) rather than hard-block.
		return NewPreflightCheckResult(PreflightCheckVersionCompat, PreflightCheckWarn, "database schema could not be confirmed", details)
	}
	details.SchemaVersion = cursors.Main
	allowBehind := c.AllowSchemaBehindMigrate != nil && c.AllowSchemaBehindMigrate(scope)
	// The series rules decide whether the opt-in could apply to this database
	// at all, whether or not the city set it (schemaLaneFailure): a refusal
	// FAILs a behind lane even for an opted-in city, and a city that has not
	// opted in is never told to opt in for a database the opt-in would refuse.
	optInRefused := c.crossSeriesRefusal(cursors.Main, bdVersion)
	if result, failed := c.schemaLaneFailure("main", cursors.Main, c.schemaLatestVersion(), allowBehind, optInRefused, details); failed {
		return result
	}
	if cursors.IgnoredChecked {
		if result, failed := c.schemaLaneFailure("ignored", cursors.Ignored, c.SchemaLatestIgnoredVersion, allowBehind, optInRefused, details); failed {
			return result
		}
	}
	return NewPreflightCheckResult(PreflightCheckVersionCompat, PreflightCheckPass, "database schema is compatible with the linked beads library", details)
}

// deferredSchemaCompat is checkSchemaCompat's verdict for an external endpoint
// whose cursors the direct probe could not read. Beads' shared/remote migrate
// consent gate guards a behind schema at native open only while gc withholds
// that gate's consent. An opted-in city's open carries it
// (BD_ALLOW_REMOTE_MIGRATE), and with the cursors unread neither series rule
// (crossSeriesRefusal) could run, so a deferral PASS would let the linked
// library migrate the database across a series unchecked (PHASE3 P3-03). For
// an opted-in city the deferral therefore WARNs, which keeps the scope on
// BdStore; otherwise it PASSes and native open decides.
func (c PreflightChecker) deferredSchemaCompat(scope string, details PreflightDetails) PreflightCheckResult {
	if c.AllowSchemaBehindMigrate != nil && c.AllowSchemaBehindMigrate(scope) {
		return NewPreflightCheckResult(PreflightCheckVersionCompat, PreflightCheckWarn, "database schema could not be read on this external endpoint, so beads.allow_schema_behind_migrate cannot be checked against the linked beads series, and gc does not hand the linked library migrate consent it could not check: turn the opt-in off to defer the schema to native-open verification, and migrate a behind database with `bd migrate schema` from a bd of the linked library's series", details)
	}
	return NewPreflightCheckResult(PreflightCheckVersionCompat, PreflightCheckPass, "database schema deferred to native-open verification (external endpoint)", details)
}

// crossSeriesRefusal reports why AllowSchemaBehindMigrate cannot consent to
// migrating a database whose main cursor is mainCursor, or "" when it can.
// The opt-in never crosses a beads series (PHASE3 P3-03, OD-P3-1):
//
//   - a main cursor below the linked series' floor (SchemaSeriesFloor) would
//     be migrated across a series, one-way, by the linked library;
//   - a pinned bd of an older series than the library's (bdVersion, from
//     `bd context`) would then refuse the store the library migrated.
//
// Either move is the operator's own `bd migrate schema`. An unknown bd
// version leaves the floor rule alone to decide.
func (c PreflightChecker) crossSeriesRefusal(mainCursor int, bdVersion string) string {
	floor := c.SchemaSeriesFloor
	if floor <= 0 {
		floor = c.schemaLatestVersion()
	}
	if mainCursor < floor {
		return fmt.Sprintf("its main-lane schema %d is below the linked beads series' floor %d, and beads.allow_schema_behind_migrate never migrates a database across a beads series", mainCursor, floor)
	}
	series := strings.TrimSpace(c.SchemaSeries)
	if series == "" {
		library := c.linkedBeadsLibrary()
		if library.unconfirmableReason() != "" {
			return ""
		}
		series = strings.TrimPrefix(semver.MajorMinor(CanonicalSemver(library.Version)), "v")
	}
	bd := CanonicalSemver(bdVersion)
	lib := "v" + strings.TrimPrefix(series, "v")
	if series == "" || !semver.IsValid(bd) || !semver.IsValid(lib) {
		return ""
	}
	if semver.Compare(semver.MajorMinor(bd), semver.MajorMinor(lib)) < 0 {
		return fmt.Sprintf("the pinned bd %s is of an older beads series than the linked library's %s, which would refuse the database once the library migrated it, so beads.allow_schema_behind_migrate does not apply", strings.TrimSpace(bdVersion), series)
	}
	return ""
}

// CanonicalSemver prefixes a bare version with "v" for golang.org/x/mod/semver,
// after trimming surrounding space and any one leading "v".
func CanonicalSemver(version string) string {
	return "v" + strings.TrimPrefix(strings.TrimSpace(version), "v")
}

// bdVersionForSchemaCompat is the pinned bd's own semver as checkSchemaCompat
// reads it: empty when bd context could not be read.
func bdVersionForSchemaCompat(ctx PreflightBDContext, err error) string {
	if err != nil {
		return ""
	}
	return ctx.BDVersion
}

// schemaBehindMigrateRemedy is the migration every behind verdict names: bd's
// consent verb, which gc never runs for the operator, and the per-database
// command gc's bd-schema notice gives (cmd/gc's bdSchemaGap), which picks the
// topology's form: --force on a proxied workspace, and where bd names it for
// a remote-backed database's designated migrator.
const schemaBehindMigrateRemedy = "bd's consent step, `bd migrate schema` (with `--force` on a proxied workspace, or where bd names it); `gc doctor --check bd-schema` gives the exact command for this database"

// schemaLaneFailure checks one schema lane (main or ignored) against its
// ceiling and returns the FAIL result for that lane, or (zero, false) when
// the lane does not fail. ceiling<=0 means the lane has no configured ceiling
// to gate against (e.g. SchemaLatestIgnoredVersion left at its zero value by
// a caller that cannot supply it), in which case the lane is never checked.
//
// optInRefused, when set, says why the opt-in would not apply to this
// database (crossSeriesRefusal). It FAILs a behind lane whether or not the
// city opted in, so it is checked before allowBehind, and it replaces the
// "needs an opt-in" remedy, which is offered only where the opt-in could
// migrate the database.
func (c PreflightChecker) schemaLaneFailure(lane string, current, ceiling int, allowBehind bool, optInRefused string, details PreflightDetails) (PreflightCheckResult, bool) {
	if ceiling <= 0 {
		return PreflightCheckResult{}, false
	}
	details.Expected = strconv.Itoa(ceiling)
	switch {
	case current > ceiling:
		return NewPreflightCheckResult(PreflightCheckVersionCompat, PreflightCheckFail,
			fmt.Sprintf("database %s-lane schema is version %d, ahead of the linked beads library's schema %d; the linked library cannot open this database (schema skew)", lane, current, ceiling),
			details), true
	case current < ceiling && optInRefused != "":
		return NewPreflightCheckResult(PreflightCheckVersionCompat, PreflightCheckFail,
			fmt.Sprintf("database %s-lane schema is version %d, behind the linked beads library's schema %d; %s. Once every client of the database runs a bd of the linked library's series, migrate it with %s", lane, current, ceiling, optInRefused, schemaBehindMigrateRemedy),
			details), true
	case current < ceiling && !allowBehind:
		return NewPreflightCheckResult(PreflightCheckVersionCompat, PreflightCheckFail,
			fmt.Sprintf("database %s-lane schema is version %d, behind the linked beads library's schema %d; opening would let the linked library migrate this database, so it needs an explicit opt-in (beads.allow_schema_behind_migrate = true in city.toml, or GC_BEADS_ALLOW_SCHEMA_BEHIND_MIGRATE=1 as a break-glass override) or a migration first, with %s", lane, current, ceiling, schemaBehindMigrateRemedy),
			details), true
	default:
		return PreflightCheckResult{}, false
	}
}

// checkBDVersionHint compares the bd CLI's own semver string against the
// linked beads library's semver string. This is informational only: it
// never FAILs and its WARN never degrades the verdict (see
// preflightVerdictForChecks), because a bd distribution can legitimately
// report a version far from the linked library's release train while still
// speaking a schema the linked library opens without incident —
// checkSchemaCompat is what actually knows that.
//
// As a side effect this also surfaces when the city's pinned bd CLI reports
// a ceiling below the linked library's: that shows up as an ordinary semver
// WARN below, since a bd behind the library's release train necessarily
// differs from it.
func (c PreflightChecker) checkBDVersionHint(ctx PreflightBDContext, err error) PreflightCheckResult {
	library := c.linkedBeadsLibrary()
	libraryVersion := strings.TrimPrefix(library.Version, "v")
	details := PreflightDetails{
		BDVersion:           ctx.BDVersion,
		BeadsLibraryVersion: libraryVersion,
	}
	if err != nil {
		// Unreachable bd context cannot confirm bd/beads version parity.
		return NewPreflightCheckResult(PreflightCheckBDVersionHint, PreflightCheckWarn, "bd context is unreachable; cannot confirm bd/beads version compatibility", details)
	}
	if ctx.BDVersion == "" {
		return NewPreflightCheckResult(PreflightCheckBDVersionHint, PreflightCheckWarn, "bd/beads version compatibility could not be confirmed", details)
	}
	if reason := library.unconfirmableReason(); reason != "" {
		// The compare below only means something when both sides name the same
		// released beads artifact. When the linked library does not — a source
		// build, a replaced module, or a pseudo-version naming an untagged
		// commit — the two strings can never be equal, and answering "mismatch"
		// reports a verdict the check never had the evidence to reach.
		return NewPreflightCheckResult(PreflightCheckBDVersionHint, PreflightCheckPass, "linked beads library version unconfirmed ("+reason+")", details)
	}
	if strings.TrimPrefix(ctx.BDVersion, "v") != libraryVersion {
		if newerSemverCompatibleBD(ctx.BDVersion, libraryVersion) {
			return NewPreflightCheckResult(PreflightCheckBDVersionHint, PreflightCheckPass, "bd version is a newer semver-compatible release of the linked beads library version", details)
		}
		if samePrereleaseSeries(ctx.BDVersion, libraryVersion) {
			return NewPreflightCheckResult(PreflightCheckBDVersionHint, PreflightCheckPass, "bd and the linked beads library are prereleases of the same release", details)
		}
		// A bd/library semver difference is informational only — see the
		// function doc for why semver is not the compatibility signal.
		return NewPreflightCheckResult(PreflightCheckBDVersionHint, PreflightCheckWarn, "bd version differs from the linked beads library version", details)
	}
	return NewPreflightCheckResult(PreflightCheckBDVersionHint, PreflightCheckPass, "bd and linked beads library versions match", details)
}

// schemaLatestVersion returns the linked beads library's schema ceiling,
// preferring a configured override so tests need not depend on how many
// migrations happen to be embedded in whichever beads version the test
// binary actually links.
func (c PreflightChecker) schemaLatestVersion() int {
	if c.SchemaLatestVersion > 0 {
		return c.SchemaLatestVersion
	}
	return beadsschema.LatestVersion()
}

// newerSemverCompatibleBD reports whether bdVersion is a semver-compatible
// upgrade of libraryVersion: the same major version, and not older. Per
// semver, only a major bump breaks compatibility, so a newer bd release
// within the linked library's major version — the common case when an
// unversioned Homebrew dependency drifts ahead of gc's pinned go.mod release
// (gastownhall/gascity#5164) — is safe to treat as compatible rather than a
// hard version mismatch. Returns false (falling back to the exact-match
// behavior already applied above) whenever either version does not parse as
// valid semver, so this only ever widens what passes, never what fails.
func newerSemverCompatibleBD(bdVersion, libraryVersion string) bool {
	bdCanonical := "v" + strings.TrimPrefix(strings.TrimSpace(bdVersion), "v")
	libCanonical := "v" + strings.TrimPrefix(strings.TrimSpace(libraryVersion), "v")
	if !semver.IsValid(bdCanonical) || !semver.IsValid(libCanonical) {
		return false
	}
	if semver.Major(bdCanonical) != semver.Major(libCanonical) {
		return false
	}
	return semver.Compare(bdCanonical, libCanonical) >= 0
}

// samePrereleaseSeries reports whether both versions are prereleases of the same
// MAJOR.MINOR.PATCH release — v1.3.0-rc.1 and v1.3.0-rc.2, in either order.
//
// newerSemverCompatibleBD deliberately refuses an OLDER bd, because an older bd
// may not understand a newer library's schema. For the pairing this widening
// was written for, that risk was checked rather than assumed: v1.3.0-rc.1 and
// v1.3.0-rc.2 embed a byte-identical internal/storage/schema, both computing
// LatestVersion() == 66, so neither can carry schema skew against the other.
// That is a verified property of THAT pair, not a law of RC series: nothing
// stops an rc.N from being cut precisely to land a schema change, and this
// predicate compares version strings only, never schema versions. A future
// same-series pin move must re-prove the schema premise for its own pair.
//
// gascity's own pins do not currently produce that pairing (BD_VERSION and
// BD_CURRENT_VERSION are both v1.5.1), so this widening is not
// load-bearing for the current bump. It is kept so that an operator running a
// bd from elsewhere in a series whose schema identity has been checked is not
// refused a native store for a skew that pair does not carry.
//
// Kept deliberately narrow: BOTH sides must be prereleases and the release they
// are candidates for must be identical, so every cross-release skew, and an RC
// paired with its own final release, still fails. semver.Compare's prerelease
// ordering is intentionally not consulted: ordering rc.1 before rc.2 says
// nothing about which of them embeds which schema, so it is no substitute
// for the by-hand check recorded above.
func samePrereleaseSeries(bdVersion, libraryVersion string) bool {
	bd := "v" + strings.TrimPrefix(strings.TrimSpace(bdVersion), "v")
	lib := "v" + strings.TrimPrefix(strings.TrimSpace(libraryVersion), "v")
	if !semver.IsValid(bd) || !semver.IsValid(lib) {
		return false
	}
	bdPre, libPre := semver.Prerelease(bd), semver.Prerelease(lib)
	if bdPre == "" || libPre == "" {
		return false
	}
	return strings.TrimSuffix(semver.Canonical(bd), bdPre) == strings.TrimSuffix(semver.Canonical(lib), libPre)
}

func (c PreflightChecker) checkContractShape(metadata preflightMetadata) PreflightCheckResult {
	details := PreflightDetails{MetadataBackend: metadata.Backend}
	switch metadata.Backend {
	case "dolt":
		return NewPreflightCheckResult(PreflightCheckContractShape, PreflightCheckPass, "Metadata uses dolt shape", details)
	case "":
		return NewPreflightCheckResult(PreflightCheckContractShape, PreflightCheckFail, "metadata backend is missing", details)
	default:
		return NewPreflightCheckResult(PreflightCheckContractShape, PreflightCheckFail, fmt.Sprintf("metadata backend %q has unsupported contract shape", metadata.Backend), details)
	}
}

func preflightFallbackReason(checks []PreflightCheckResult) string {
	for _, check := range checks {
		if check.State == PreflightCheckFail {
			return check.Summary
		}
	}
	for _, check := range checks {
		if check.State == PreflightCheckWarn {
			return check.Summary
		}
	}
	return ""
}

// beadsModulePath is the module path of the beads library gc links.
const beadsModulePath = "github.com/steveyegge/beads"

// linkedBeadsLibrary resolves the beads library this binary links, preferring
// the configured override so tests need not depend on their own build info.
func (c PreflightChecker) linkedBeadsLibrary() beadsLibrary {
	if version := strings.TrimSpace(c.BeadsLibraryVersion); version != "" || c.BeadsLibraryReplaced {
		return beadsLibrary{Version: version, Replaced: c.BeadsLibraryReplaced}
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return beadsLibrary{}
	}
	return linkedBeadsLibraryFrom(info)
}

// beadsLibrary describes the beads library a binary actually links.
type beadsLibrary struct {
	// Version is the module version recorded in build info, empty when unknown.
	Version string
	// Replaced reports whether a go.mod replace directive supplied the code.
	// A replacement's version numbers belong to the replacement, not to beads,
	// so they say nothing about which bd release the library agrees with.
	Replaced bool
}

// unconfirmableReason names why the library version cannot be compared to a bd
// release version, or returns "" when the comparison is meaningful.
func (b beadsLibrary) unconfirmableReason() string {
	version := strings.TrimPrefix(strings.TrimSpace(b.Version), "v")
	switch {
	case version == "" || version == "(devel)":
		// A source build reports "(devel)" (or nothing) even though gc and bd
		// are built from the same tree.
		return "source build"
	case b.Replaced:
		return "replaced module"
	case !comparableReleaseVersion(version):
		// A pseudo-version names an untagged commit, not a release. gc pins
		// beads at one whenever it tracks beads ahead of its last tag.
		return "pseudo-version"
	default:
		return ""
	}
}

// comparableReleaseVersion reports whether version names a released beads
// artifact, and can therefore be compared with the version bd reports for
// itself. Pseudo-versions and non-semver strings cannot.
func comparableReleaseVersion(version string) bool {
	canonical := "v" + strings.TrimPrefix(strings.TrimSpace(version), "v")
	return semver.IsValid(canonical) && !module.IsPseudoVersion(canonical)
}

// linkedBeadsLibraryFrom extracts the linked beads library from build info.
func linkedBeadsLibraryFrom(info *debug.BuildInfo) beadsLibrary {
	if info == nil {
		return beadsLibrary{}
	}
	for _, dep := range info.Deps {
		if dep == nil || dep.Path != beadsModulePath {
			continue
		}
		if dep.Replace != nil {
			// Report the replacement's own version — including the empty one a
			// local-path replace records — never the require line it displaced.
			return beadsLibrary{Version: dep.Replace.Version, Replaced: true}
		}
		return beadsLibrary{Version: dep.Version}
	}
	return beadsLibrary{}
}

type preflightMetadata struct {
	Backend      string `json:"backend"`
	DoltMode     string `json:"dolt_mode"`
	DoltDatabase string `json:"dolt_database"`
	ProjectID    string `json:"project_id"`
}

func (m preflightMetadata) trimmed() preflightMetadata {
	m.Backend = strings.TrimSpace(m.Backend)
	m.DoltMode = strings.TrimSpace(m.DoltMode)
	m.DoltDatabase = strings.TrimSpace(m.DoltDatabase)
	m.ProjectID = strings.TrimSpace(m.ProjectID)
	return m
}

func preflightVerdictForChecks(checks []PreflightCheckResult) PreflightVerdict {
	hasWarn := false
	for _, check := range checks {
		switch check.State {
		case PreflightCheckFail:
			return PreflightVerdictBlocked
		case PreflightCheckWarn:
			// bd_version_hint is informational only (see checkBDVersionHint):
			// a bd/library semver difference is not evidence the database is
			// unopenable, only that the two version strings differ. Native
			// store eligibility is decided by the schema result
			// (version_compat / checkSchemaCompat), never by semver, so this
			// check's WARN must not degrade a verdict that is otherwise clean.
			if check.ID == PreflightCheckBDVersionHint {
				continue
			}
			hasWarn = true
		}
	}
	if hasWarn {
		return PreflightVerdictDegraded
	}
	return PreflightVerdictEligible
}

// degradedOnlyByUnreachableBDContext reports whether a DEGRADED verdict is safe
// to upgrade to ELIGIBLE. It is true only when the identity_match check PASSED
// (gc independently connected to the dolt server and matched project_id) and
// every non-passing check is a WARN from a bd-context-dependent check — i.e.
// the sole cause of the degrade is that `bd context` could not run. Any FAIL,
// or any WARN from a non-bd-context check, makes it false so the per-call bd
// fallback is preserved.
func degradedOnlyByUnreachableBDContext(checks []PreflightCheckResult) bool {
	identityVerified := false
	for _, check := range checks {
		switch check.State {
		case PreflightCheckFail:
			return false
		case PreflightCheckWarn:
			if !isBDContextDependentCheck(check.ID) {
				return false
			}
		}
		if check.ID == PreflightCheckIdentityMatch && check.State == PreflightCheckPass {
			identityVerified = true
		}
	}
	return identityVerified
}

// isBDContextDependentCheck reports whether a check derives its verdict from
// `bd context` output and therefore WARNs (rather than FAILs) when bd context
// is unreachable.
func isBDContextDependentCheck(id PreflightCheckID) bool {
	switch id {
	case PreflightCheckBDContextAgreement, PreflightCheckDoltModeSafe, PreflightCheckBDVersionHint:
		return true
	default:
		return false
	}
}

func preflightRepairSteps(checks []PreflightCheckResult) []PreflightRepairStep {
	var steps []PreflightRepairStep
	for _, check := range checks {
		switch check.ID {
		case PreflightCheckMetadataBackend:
			if check.State == PreflightCheckFail {
				steps = append(steps, PreflightRepairStep{
					CheckID:  check.ID,
					Priority: PreflightRepairRecommended,
					Command:  "bd bootstrap",
					Note:     "Re-anchor metadata to the active beads backend, or continue using BdStore for a scope the native store cannot serve.",
				})
			}
		case PreflightCheckBDContextAgreement:
			if check.State == PreflightCheckFail {
				steps = append(steps, PreflightRepairStep{
					CheckID:  check.ID,
					Priority: PreflightRepairRecommended,
					Command:  "bd context --json",
					Note:     "Inspect which .beads scope bd resolves before repairing metadata.",
				})
			}
		case PreflightCheckDoltModeSafe:
			if check.State == PreflightCheckFail {
				steps = append(steps, PreflightRepairStep{
					CheckID:  check.ID,
					Priority: PreflightRepairRecommended,
					Command:  "bd context --json",
					Note:     "Native store activation requires Dolt server mode.",
				})
			}
		case PreflightCheckIdentityMatch:
			if check.State == PreflightCheckFail {
				steps = append(steps, PreflightRepairStep{
					CheckID:  check.ID,
					Priority: PreflightRepairCritical,
					Command:  "bd doctor --fix",
					Note:     "Identity mismatch is the highest-severity failure.",
				})
			}
		case PreflightCheckVersionCompat:
			if check.State == PreflightCheckFail {
				steps = append(steps, PreflightRepairStep{
					CheckID:  check.ID,
					Priority: PreflightRepairRecommended,
					Command:  "bd doctor",
					Note:     "Verify the installed bd CLI and linked beads library are compatible.",
				})
			}
		case PreflightCheckContractShape:
			if check.State == PreflightCheckFail || check.State == PreflightCheckWarn {
				steps = append(steps, PreflightRepairStep{
					CheckID:  check.ID,
					Priority: PreflightRepairRecommended,
					Command:  "bd bootstrap",
					Note:     "Rewrite metadata to the canonical backend field shape.",
				})
			}
		}
	}
	return steps
}

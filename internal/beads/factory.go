package beads

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/rollout/gate"
)

const (
	// BeadsStoreNameBdStore is the diagnostic store name for bd-backed stores.
	BeadsStoreNameBdStore = "BdStore"
	// BeadsStoreNameFileStore is the diagnostic store name for file-backed stores.
	BeadsStoreNameFileStore = "FileStore"
	// BeadsStoreNameExecStore is the diagnostic store name for exec-backed stores.
	BeadsStoreNameExecStore = "ExecStore"
	// BeadsStoreNameNativeDoltStore is the diagnostic store name for native Dolt stores.
	BeadsStoreNameNativeDoltStore = "NativeDoltStore"

	// BeadsGateProxiedProvider is the preflight gate recorded when a scope
	// falls back to the bd CLI front door because its persisted dolt_mode is
	// proxied-server. It is an expected, healthy outcome rather than a
	// degradation: bd owns the proxy and its Dolt child, and rc.2 has no
	// library open for such a workspace. Diagnostics consumers (doctor) match
	// on this value, so the factory owns it and they read it.
	BeadsGateProxiedProvider = "proxied_provider"

	// BeadsGateHTTPBackend is the preflight gate recorded when a scope's
	// metadata names the http backend (`bd connect`). On this release line the
	// linked beads library has no http client, so bd serves the scope and the
	// bd CLI front door is the intended, healthy outcome — never a degradation.
	BeadsGateHTTPBackend = "http_backend"

	storeNameBdStore         = BeadsStoreNameBdStore
	storeNameFileStore       = BeadsStoreNameFileStore
	storeNameExecStore       = BeadsStoreNameExecStore
	storeNameNativeDoltStore = BeadsStoreNameNativeDoltStore
	nativeForceFallbackEnv   = "GC_BEADS_FORCE_FALLBACK"
	nativeForceFallbackGate  = "force_fallback"
	nativeHooksGate          = "bd_hooks"
	proxiedProviderGate      = BeadsGateProxiedProvider
	nativeUnavailableMessage = "native_store_unavailable"
	// nativeExpectedFallbackMessage is logged instead when the bd CLI is the
	// intended store (ExpectedFallback), so gate audits that grep for
	// native_store_unavailable see only real degradations.
	nativeExpectedFallbackMessage = "native_store_declined_bd_cli_expected"

	// gcHookStampPrefix is the comment prefix gc embeds in every hook script
	// it installs. Hooks bearing this stamp are gc's own event-forwarding
	// hooks; they do not block native-store eligibility because bd-CLI
	// operations (e.g., agent writes) still invoke them for autoclose, and
	// the controller cache covers the same bead events for gc's own writes.
	gcHookStampPrefix = "# gc-hook-stamp: "
)

// BeadsDiagnostic summarizes native-store selection for status surfaces.
//
//nolint:revive // The design names this operator-facing struct BeadsDiagnostic.
type BeadsDiagnostic struct {
	Store               string `json:"beads_store"`
	NativeStoreEligible bool   `json:"native_store_eligible"`
	PreflightGate       string `json:"preflight_gate,omitempty"`
	PreflightReason     string `json:"preflight_reason,omitempty"`
	// ExpectedFallback marks a bd-CLI selection that is the intended outcome
	// rather than a degradation: on this release, a bd from a newer release
	// series (bd_series FAIL), a store ahead of the linked library
	// (schema_compat FAIL), or a native open refused for schema skew
	// (schema_skew). Diagnostics consumers (doctor) show it as healthy.
	ExpectedFallback bool `json:"-"`
}

// StoreOpenOptions holds dependencies for opening a beads Store.
type StoreOpenOptions struct {
	ScopeRoot        string
	CityPath         string
	Provider         string
	PreflightChecker contract.PreflightChecker
	Logger           *slog.Logger
	OpenBdStore      func() (Store, error)
	OpenFileStore    func() (Store, error)
	OpenExecStore    func() (Store, error)
	OpenNativeStore  func() (Store, error)

	// ConditionalWrites is the resolved city-global beads.conditional_writes
	// mode, stamped onto every store this open produces and latched for the
	// store's lifetime — the factory is the ONE home of the mode (DESIGN
	// §6.3); there is deliberately no per-store caller option. The zero value
	// (unset) maps to Off with a defaulted marker, so an unthreaded open path
	// behaves exactly like today's default and can never raise enforcement.
	ConditionalWrites gate.Mode

	// OnConditionalWritesDegraded receives the first (and only the first)
	// capability degrade of each store this open produces — the composition
	// root converts it into the typed beads.conditional_writes.degraded
	// event wherever a bus exists. Nil on busless paths: the seam's
	// per-resolve diagnostic remains the only surface there.
	OnConditionalWritesDegraded func(ConditionalWritesDegrade)
}

// StoreOpenResult contains the selected Store plus native-selection diagnostics.
type StoreOpenResult struct {
	Store      Store
	Diagnostic BeadsDiagnostic
}

// persistedDoltModeRefusal reports the diagnostic for a scope whose persisted
// dolt_mode rules out the native store, and whether it does. metadata.json is
// the authority beads writes; .beads/config.yaml is the older location and is
// consulted only when metadata carries no mode.
func persistedDoltModeRefusal(scopeRoot string) (BeadsDiagnostic, bool) {
	bdFallback := func(gate, reason string) BeadsDiagnostic {
		return BeadsDiagnostic{Store: storeNameBdStore, NativeStoreEligible: false, PreflightGate: gate, PreflightReason: reason}
	}
	metadataPath := filepath.Join(scopeRoot, ".beads", "metadata.json")
	metadataBackend, backendOK, _ := contract.ReadMetadataBackend(fsys.OSFS{}, metadataPath)
	if mode, ok, modeErr := contract.ReadDoltMode(fsys.OSFS{}, metadataPath); modeErr == nil && ok && (!backendOK || contract.IsDoltBackend(metadataBackend)) {
		switch strings.ToLower(strings.TrimSpace(mode)) {
		case "proxied-server":
			return bdFallback(proxiedProviderGate, "proxied-server mode is owned by the bd provider"), true
		case "server", "embedded":
			return BeadsDiagnostic{}, false
		default:
			return bdFallback("unsupported_dolt_mode", fmt.Sprintf("unsupported persisted dolt_mode %q", mode)), true
		}
	}
	configPath := filepath.Join(scopeRoot, ".beads", "config.yaml")
	cfg, cfgOK, cfgErr := contract.ReadConfigState(fsys.OSFS{}, configPath)
	if cfgErr != nil && !os.IsNotExist(cfgErr) {
		return bdFallback("config_unreadable", fmt.Sprintf("read beads config: %v", cfgErr)), true
	}
	if !cfgOK {
		return BeadsDiagnostic{}, false
	}
	// config.yaml is a legacy compatibility input for the direct/server shapes
	// only. The proxied binding lives in metadata.json and bd writes no
	// dolt.mode of its own, so "proxied-server" here is drift rather than a
	// topology decision; it is not treated as authority and preflight decides.
	switch strings.ToLower(strings.TrimSpace(cfg.DoltMode)) {
	case "", "server", "embedded", "proxied-server":
		return BeadsDiagnostic{}, false
	default:
		return bdFallback("unsupported_dolt_mode", fmt.Sprintf("unsupported persisted dolt_mode %q", cfg.DoltMode)), true
	}
}

// ExecStoreDiagnostic returns the diagnostic for an explicitly configured exec store.
func ExecStoreDiagnostic() BeadsDiagnostic {
	return BeadsDiagnostic{Store: storeNameExecStore}
}

// OpenStoreAtForCity opens the configured Store for a city or rig scope.
func OpenStoreAtForCity(ctx context.Context, opts StoreOpenOptions) (StoreOpenResult, error) {
	provider := strings.TrimSpace(opts.Provider)
	switch {
	case provider == "file":
		store, err := callStoreOpen("file store", opts.OpenFileStore)
		return opts.stampedResult(StoreOpenResult{Store: store, Diagnostic: BeadsDiagnostic{Store: storeNameFileStore}}, err)
	case strings.HasPrefix(provider, "exec:") && !contract.ProviderUsesBDContract(provider):
		store, err := callStoreOpen("exec store", opts.OpenExecStore)
		return opts.stampedResult(StoreOpenResult{Store: store, Diagnostic: BeadsDiagnostic{Store: storeNameExecStore}}, err)
	}

	// An http workspace has no library open on this release line, so no
	// preflight verdict can change the outcome (and preflight would only refuse
	// the backend name). bd reads the scope's own http_target.json; the bd CLI
	// store is the intended front door. Checked before every native gate so the
	// gate a reader sees names the reason that actually decided.
	if contract.ScopeSelectsHTTPBackend(fsys.OSFS{}, opts.ScopeRoot) {
		diag := BeadsDiagnostic{
			Store:               storeNameBdStore,
			NativeStoreEligible: false,
			PreflightGate:       BeadsGateHTTPBackend,
			PreflightReason:     `backend "http" is served by bd over HTTP; gc uses the bd CLI for it on this release`,
			ExpectedFallback:    true,
		}
		logExpectedBdFallback(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		return opts.openBdFallback(provider, diag)
	}

	if forceNativeFallback() {
		diag := BeadsDiagnostic{
			Store:               storeNameBdStore,
			NativeStoreEligible: false,
			PreflightGate:       nativeForceFallbackGate,
			PreflightReason:     nativeForceFallbackEnv + "=1",
		}
		logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		return opts.openBdFallback(provider, diag)
	}

	if !contract.ProviderUsesBDContract(provider) {
		diag := BeadsDiagnostic{
			Store:               storeNameBdStore,
			NativeStoreEligible: false,
			PreflightGate:       string(contract.PreflightCheckProviderContract),
			PreflightReason:     fmt.Sprintf("provider %q does not use the bd contract", provider),
		}
		logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		return opts.openBdFallback(provider, diag)
	}

	// The persisted topology is checked before preflight runs. A proxied-server
	// scope has no library open in beads at all, so no preflight verdict can
	// change the outcome — and preflight's bd-context probe does not survive
	// the proxy, which used to leave a healthy proxied city reporting the
	// BdStore front door under gate bd_context_agreement ("bd context is
	// unreachable"). The gate a reader sees has to name the reason that
	// actually decided.
	if diag, refused := persistedDoltModeRefusal(opts.ScopeRoot); refused {
		if diag.PreflightGate != proxiedProviderGate {
			logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		}
		return opts.openBdFallback(provider, diag)
	}

	// BD_IGNORE_SCHEMA_SKEW in gc's own environment disables the linked
	// library's forward-drift guard for every native open in this process, so
	// a store migrated past the library would open and take old-shape writes.
	// Refuse native before preflight runs. The variable is not scrubbed:
	// child bd processes inherit it legitimately.
	if BDIgnoreSchemaSkewSet() {
		diag := BeadsDiagnostic{
			Store:               storeNameBdStore,
			NativeStoreEligible: false,
			PreflightGate:       BeadsGateIgnoreSchemaSkewEnv,
			PreflightReason:     BDIgnoreSchemaSkewEnv + " is set; it disables the linked beads library's schema guard, so the native store is not used (unset it to restore native eligibility)",
		}
		logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		return opts.openBdFallback(provider, diag)
	}

	result, err := opts.PreflightChecker.Check(opts.ScopeRoot)
	if err != nil {
		diag := BeadsDiagnostic{
			Store:               storeNameBdStore,
			NativeStoreEligible: false,
			PreflightGate:       "preflight_unavailable",
			PreflightReason:     err.Error(),
		}
		logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		return opts.openBdFallback(provider, diag)
	}
	diag := diagnosticFromPreflight(result)
	if !result.NativeStoreEligible {
		if diag.ExpectedFallback {
			logExpectedBdFallback(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		} else {
			logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		}
		return opts.openBdFallback(provider, diag)
	}

	// A scope whose native store stood down in this process (WI-5) opens
	// natively again only when the two checks that stand it down both PASS
	// outright. A verdict that is ELIGIBLE only because preflight promoted a
	// WARN (bd or the cursors could not be read), or that rests on the
	// deferred schema PASS of an endpoint gc could not read, keeps it on the
	// bd CLI.
	if standDown, stoodDown := NativeStandDownFor(opts.ScopeRoot); stoodDown {
		if !standDownChecksPass(result) {
			diag := BeadsDiagnostic{
				Store:               storeNameBdStore,
				NativeStoreEligible: false,
				PreflightGate:       BeadsGateNativeStoodDown,
				PreflightReason: fmt.Sprintf("native store stood down at %s (%s: %s); it returns only when bd_series and schema_compat both pass again",
					standDown.At.Format(time.RFC3339), standDown.Gate, standDown.Reason),
			}
			logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
			return opts.openBdFallback(provider, diag)
		}
		clearNativeStandDown(opts.ScopeRoot)
		if opts.Logger != nil {
			opts.Logger.Info(nativeStoreRestoredMessage,
				slog.String("scope", opts.ScopeRoot),
				slog.String("stood_down_gate", standDown.Gate))
		}
	}

	if scopeHasExecutableBdHooks(opts.ScopeRoot) {
		diag := BeadsDiagnostic{
			Store:               storeNameBdStore,
			NativeStoreEligible: false,
			PreflightGate:       nativeHooksGate,
			PreflightReason:     "bd hooks are installed; remove .beads/hooks/on_create,on_update,on_close after confirming controller cache events cover this deployment",
		}
		logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		return opts.openBdFallback(provider, diag)
	}
	native, err := opts.openNativeStore(ctx)
	if err != nil && IsSchemaSkewError(err) {
		// The library's own forward-drift guard refused a store ahead of it.
		// That is the expected bridge outcome for a migrated store whose
		// cursors preflight could not read; name it rather than letting the
		// catch-all below warn on every open.
		diag := BeadsDiagnostic{
			Store:               storeNameBdStore,
			NativeStoreEligible: false,
			PreflightGate:       BeadsGateSchemaSkew,
			PreflightReason:     err.Error(),
			ExpectedFallback:    true,
		}
		logExpectedBdFallback(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		return opts.openBdFallback(provider, diag)
	}
	if err != nil {
		diag := BeadsDiagnostic{
			Store:               storeNameBdStore,
			NativeStoreEligible: false,
			PreflightGate:       "native_open",
			PreflightReason:     err.Error(),
		}
		logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		return opts.openBdFallback(provider, diag)
	}
	return opts.stampedResult(StoreOpenResult{
		Store: native,
		Diagnostic: BeadsDiagnostic{
			Store:               storeNameNativeDoltStore,
			NativeStoreEligible: true,
		},
	}, nil)
}

func (opts StoreOpenOptions) openBdFallback(provider string, diag BeadsDiagnostic) (StoreOpenResult, error) {
	if strings.HasPrefix(strings.TrimSpace(provider), "exec:") && contract.ProviderUsesBDContract(provider) && opts.OpenExecStore != nil {
		diag.Store = storeNameExecStore
		store, err := callStoreOpen("exec store", opts.OpenExecStore)
		return opts.stampedResult(StoreOpenResult{Store: store, Diagnostic: diag}, err)
	}
	diag.Store = storeNameBdStore
	store, err := callStoreOpen("bd store", opts.OpenBdStore)
	return opts.stampedResult(StoreOpenResult{Store: store, Diagnostic: diag}, err)
}

// stampedResult stamps the resolved conditional-writes mode onto a
// successfully opened store — the factory is the ONE home of the mode (§6.3),
// so every selection path funnels its result through here. ModeUnset maps to
// Off with the defaulted marker: an unthreaded open path behaves exactly like
// today's default and can never raise enforcement. The default and any
// carrier-less store (exec.Store lives outside this package and cannot
// implement the unexported carrier) are logged at debug rather than recorded
// on the wire-bound BeadsDiagnostic — a deliberate §6.3 deviation; the wire
// surface for per-store verdicts is the §12.5 status wire, stage 4.
func (opts StoreOpenOptions) stampedResult(result StoreOpenResult, err error) (StoreOpenResult, error) {
	if err != nil || result.Store == nil {
		return result, err
	}
	mode, defaulted := opts.ConditionalWrites, false
	if mode == gate.ModeUnset {
		mode, defaulted = gate.Off, true
	}
	carrier, ok := result.Store.(conditionalWritesModeCarrier)
	if !ok {
		return opts.unstampableResult(result, mode, "store cannot carry the conditional-writes mode")
	}
	carrier.setConditionalWritesDegradeCallback(opts.OnConditionalWritesDegraded)
	if !carrier.stampConditionalWritesMode(mode, defaulted) {
		return opts.unstampableResult(result, mode, "store forwards the stamp into a backing that cannot carry it")
	}
	if defaulted && opts.Logger != nil {
		opts.Logger.Debug("conditional_writes mode not threaded; defaulted to off",
			slog.String("store", result.Diagnostic.Store),
			slog.String("scope", opts.ScopeRoot))
	}
	return result, nil
}

// StampOpenedStore stamps the conditional-writes mode onto a store the factory
// did not open, such as a relocated class binding's engine, by the factory's
// own rules: ModeUnset defaults to off, and a store that cannot carry the mode
// is refused under require and degraded loudly under auto. kind names the
// store in the diagnostic and log vocabulary.
//
// A store that already carries a mode is refused, whatever the new mode: the
// stamp is latched for the store's lifetime (§6.3), and a second stamp is the
// one way a caller could lower a require it did not set.
func StampOpenedStore(store Store, kind string, mode gate.Mode, onDegrade func(ConditionalWritesDegrade), logger *slog.Logger) error {
	if carrier, ok := store.(conditionalWritesModeCarrier); ok {
		if stamped, _ := carrier.conditionalWritesMode(); stamped != gate.ModeUnset {
			return fmt.Errorf("stamping %s: conditional_writes mode is already %q and stays latched for the store's lifetime", kind, stamped)
		}
	}
	opts := StoreOpenOptions{ConditionalWrites: mode, OnConditionalWritesDegraded: onDegrade, Logger: logger}
	_, err := opts.stampedResult(StoreOpenResult{Store: store, Diagnostic: BeadsDiagnostic{Store: kind}}, nil)
	return err
}

// unstampableResult resolves an open whose store cannot carry the
// conditional-writes mode. The outcome follows the gate's own cell contract
// instead of silently succeeding (the pre-review behavior): under require the
// OPEN refuses — a store that cannot enforce the fence must never be handed
// to a caller whose config promises fencing; under auto the open succeeds but
// degrades LOUDLY (warn log plus the degrade notification, fired directly —
// there is no stamp to latch on, and an open happens once per store); off and
// unset stay a debug note.
func (opts StoreOpenOptions) unstampableResult(result StoreOpenResult, mode gate.Mode, reason string) (StoreOpenResult, error) {
	switch mode {
	case gate.Require:
		refusal := &ConditionalWritesRequiredError{StoreKind: result.Diagnostic.Store, Reason: reason}
		if opts.ScopeRoot == "" {
			return StoreOpenResult{}, fmt.Errorf("opening %s: %w", result.Diagnostic.Store, refusal)
		}
		return StoreOpenResult{}, fmt.Errorf("opening %s at %s: %w", result.Diagnostic.Store, opts.ScopeRoot, refusal)
	case gate.Auto:
		if opts.Logger != nil {
			opts.Logger.Warn("conditional_writes degraded at open",
				slog.String("store", result.Diagnostic.Store),
				slog.String("mode", string(mode)),
				slog.String("reason", reason),
				slog.String("scope", opts.ScopeRoot))
		}
		if opts.OnConditionalWritesDegraded != nil {
			opts.OnConditionalWritesDegraded(ConditionalWritesDegrade{
				StoreKind: result.Diagnostic.Store,
				Mode:      string(mode),
				Reason:    reason,
			})
		}
		return result, nil
	default:
		if opts.Logger != nil {
			opts.Logger.Debug("conditional_writes stamp skipped",
				slog.String("store", result.Diagnostic.Store),
				slog.String("reason", reason),
				slog.String("scope", opts.ScopeRoot))
		}
		return result, nil
	}
}

func (opts StoreOpenOptions) openNativeStore(ctx context.Context) (Store, error) {
	if opts.OpenNativeStore != nil {
		return opts.OpenNativeStore()
	}
	return newNativeDoltStoreAt(ctx, opts.ScopeRoot, nil)
}

func callStoreOpen(name string, open func() (Store, error)) (Store, error) {
	if open == nil {
		return nil, fmt.Errorf("opening %s: opener is not configured", name)
	}
	return open()
}

func diagnosticFromPreflight(result contract.PreflightResult) BeadsDiagnostic {
	diag := BeadsDiagnostic{
		Store:               storeNameBdStore,
		NativeStoreEligible: result.NativeStoreEligible,
		PreflightReason:     result.FallbackReason,
	}
	for _, check := range result.Checks {
		if check.State == contract.PreflightCheckFail {
			diag.PreflightGate = string(check.ID)
			if diag.PreflightReason == "" {
				diag.PreflightReason = check.Summary
			}
			diag.ExpectedFallback = expectedBdFallbackCheck(check.ID)
			return diag
		}
	}
	for _, check := range result.Checks {
		if check.State == contract.PreflightCheckWarn {
			diag.PreflightGate = string(check.ID)
			if diag.PreflightReason == "" {
				diag.PreflightReason = check.Summary
			}
			return diag
		}
	}
	return diag
}

// scopeHasExecutableBdHooks reports whether any of the standard bd hooks
// (on_create, on_update, on_close) are executable and NOT installed by gc.
// GC's own stamped forwarder hooks are exempt: the controller-cache event
// path already covers bead events for gc's own writes, and bd-CLI operations
// (e.g., agent writes via bd close) still fire those hooks for autoclose.
func scopeHasExecutableBdHooks(scopeRoot string) bool {
	for _, name := range []string{"on_create", "on_update", "on_close"} {
		path := filepath.Join(scopeRoot, ".beads", "hooks", name)
		info, err := os.Stat(path)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil || !isGCStampedHook(content) {
			return true
		}
	}
	return false
}

// isGCStampedHook reports whether the hook content contains a gc-hook-stamp
// line, meaning the hook was installed by gc as a bead event forwarder. The
// marker must begin a line (matching cmd/gc/hooks.go's stamp format) so an
// incidental occurrence in a comment or echo body cannot exempt a non-gc hook.
func isGCStampedHook(content []byte) bool {
	for _, line := range bytes.Split(content, []byte("\n")) {
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte(gcHookStampPrefix)) {
			return true
		}
	}
	return false
}

func forceNativeFallback() bool {
	value := strings.TrimSpace(os.Getenv(nativeForceFallbackEnv))
	return value == "1" || strings.EqualFold(value, "true")
}

// standDownChecksPass reports whether bd_series and schema_compat are both
// present and PASS in a preflight result: the bar a stood-down scope must
// clear to open natively again in the same process. The deferred
// schema_compat PASS of an external endpoint whose cursors gc could not read
// is no proof, so it does not count: the library's open-time drift check
// covers the main lane only, and a scope latched for an ignored-lane skew
// would open natively on it.
func standDownChecksPass(result contract.PreflightResult) bool {
	series, schema := false, false
	for _, check := range result.Checks {
		switch check.ID {
		case contract.PreflightCheckBDSeries:
			series = check.State == contract.PreflightCheckPass
		case contract.PreflightCheckSchemaCompat:
			schema = check.State == contract.PreflightCheckPass && !contract.SchemaCheckDeferred(check)
		}
	}
	return series && schema
}

// expectedBdFallbackCheck reports whether a FAILing preflight check means the
// bd CLI is the intended store for the scope on this release (bd from a newer
// release series, or a store ahead of the linked library). Only a FAIL counts:
// the same checks' WARN (version or cursors unreadable) is a real degradation.
func expectedBdFallbackCheck(id contract.PreflightCheckID) bool {
	switch id {
	case contract.PreflightCheckBDSeries, contract.PreflightCheckSchemaCompat:
		return true
	default:
		return false
	}
}

// logExpectedBdFallback logs an expected bd-CLI selection at Debug, like the
// benign bd_context_agreement fallback below: most gc commands are one-shot
// processes, so a louder level would print it on every invocation on a host
// where the bd CLI is the intended store. gc doctor reports the selection.
func logExpectedBdFallback(logger *slog.Logger, scope, gateName, reason string) {
	if logger == nil {
		return
	}
	logger.Debug(nativeExpectedFallbackMessage,
		slog.String("gate", gateName),
		slog.String("reason", reason),
		slog.String("scope", scope))
}

func logNativeUnavailable(logger *slog.Logger, scope, gateName, reason string) {
	if logger == nil {
		return
	}
	args := []any{
		slog.String("gate", gateName),
		slog.String("reason", reason),
		slog.String("scope", scope),
	}
	if gateName == string(contract.PreflightCheckIdentityMatch) {
		logger.Error(nativeUnavailableMessage, args...)
		return
	}
	if gateName == string(contract.PreflightCheckBDContextAgreement) {
		// Benign, expected fallback: the native store declines activation when it
		// cannot cross-verify bd's backend (e.g. the bd context probe is briefly
		// unreachable) and transparently falls back to the bd-backed store. In
		// deployments where the native store is not eligible this fires on every
		// store-open, spamming WARN on routine commands like `gc session attach`.
		// Log at DEBUG instead (still visible with -v); genuine backend
		// disagreements remain surfaced by `gc doctor`'s preflight diagnostic.
		logger.Debug(nativeUnavailableMessage, args...)
		return
	}
	logger.Warn(nativeUnavailableMessage, args...)
}

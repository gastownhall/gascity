package beads

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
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
	// BeadsStoreNameLibraryBackendStore is the diagnostic store name for a
	// store the linked beads library opened through a backend it registered as
	// an extension (contract.IsLibraryExtensionBackend), such as http.
	BeadsStoreNameLibraryBackendStore = "LibraryBackendStore"

	// BeadsGateProxiedProvider is the preflight gate recorded when a scope
	// falls back to the bd CLI front door because its persisted dolt_mode is
	// proxied-server. It is an expected, healthy outcome rather than a
	// degradation: bd owns the proxy and its Dolt child, and rc.2 has no
	// library open for such a workspace. Diagnostics consumers (doctor) match
	// on this value, so the factory owns it and they read it.
	BeadsGateProxiedProvider = "proxied_provider"

	// BeadsGateForceFallback is the gate of the BdStore fallback
	// GC_BEADS_FORCE_FALLBACK=1 forces. It and BeadsGateBdHooks are exported
	// for a caller that must not take that lane (the storage migration) and
	// names the gate in its refusal.
	BeadsGateForceFallback = nativeForceFallbackGate
	// BeadsGateBdHooks is the gate of the BdStore fallback executable bd hooks
	// force: only the bd CLI runs them.
	BeadsGateBdHooks = nativeHooksGate

	storeNameBdStore         = BeadsStoreNameBdStore
	storeNameFileStore       = BeadsStoreNameFileStore
	storeNameExecStore       = BeadsStoreNameExecStore
	storeNameNativeDoltStore = BeadsStoreNameNativeDoltStore
	nativeForceFallbackEnv   = "GC_BEADS_FORCE_FALLBACK"
	nativeForceFallbackGate  = "force_fallback"
	nativeHooksGate          = "bd_hooks"
	nativeHooksReason        = "bd hooks are installed and the native store would not run them; remove .beads/hooks/on_create,on_update,on_close once nothing depends on them firing for every write"
	proxiedProviderGate      = BeadsGateProxiedProvider
	nativeUnavailableMessage = "native_store_unavailable"

	// nativeTransportOffGate is the preflight gate recorded when an open's
	// NativeTransport is "off": the city set beads.native_transport = "off"
	// (the per-city kill switch), or the caller pinned the bd store, as the
	// control plane does on every open. It is distinct from the deprecated
	// process-wide nativeForceFallbackGate even though both end in the same
	// BdStore fallback, and it logs at Debug (see logNativeUnavailable).
	nativeTransportOffGate = "native_transport_off"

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

	// Proxied carries the proxied-native lane's account of this open, and is
	// nil on every other lane.
	//
	// It is a new omitempty field rather than a change to any existing one, on
	// purpose: `gc doctor --json` and the topology matrix assert on this struct
	// today, and a proxied scope with the rollout flag OFF must serialize
	// byte-identically to what it serializes now. The proxied lane adds a
	// field; it never repurposes one.
	Proxied *ProxiedDiagnostic `json:"proxied,omitempty"`
}

// ProxiedEndpointStamp identifies the proxy generation an open was pinned to.
//
// Generation is the {pid, birth} pair proxyendpoint.PoolKey derives, not a
// counter: a proxy that dies and is restarted at the same port and even the
// same pid is a DIFFERENT generation, and a reader comparing ports alone would
// call two databases one.
type ProxiedEndpointStamp struct {
	Port       int    `json:"port,omitempty"`
	PID        int    `json:"pid,omitempty"`
	Generation string `json:"generation,omitempty"`
}

// ProxiedDiagnostic is the proxied-native lane's account of one store open.
//
// It sits BESIDE doctor's own independent endpoint inspection rather than
// replacing it, so the two can disagree visibly. That is the point: the store's
// account is what gc decided at open, doctor's is what the endpoint looks like
// now, and an operator debugging a proxied city needs to see both in order to
// tell "the proxy changed under us" from "gc read it wrong".
type ProxiedDiagnostic struct {
	// Endpoint is the generation this open pinned. Zero when admission refused
	// before it resolved one.
	Endpoint ProxiedEndpointStamp `json:"endpoint"`
	// Evidence names how the proxy's liveness was established (argv, birth
	// token, and so on) — proxyendpoint.Evidence rendered.
	Evidence string `json:"evidence,omitempty"`
	// IdlePolicy is the proxy's idle-timeout shape: never, or finite.
	IdlePolicy string `json:"idle_policy,omitempty"`
	// Cursors are the database's two migration cursors as the probe read them
	// straight off disk.
	Cursors proxyendpoint.Cursors `json:"cursors"`
	// Verdict is why the lane refused, empty when it did not.
	Verdict ProxiedVerdict `json:"verdict,omitempty"`
	// Detail carries an unexpected opener failure's text. A verdict refusal
	// leaves it empty — the verdict IS the explanation — except head_moved,
	// which is an incident rather than a refusal and carries both hashes.
	Detail string `json:"detail,omitempty"`
	// Demoted reports that a handle which had been serving natively has
	// dropped to the bd leaf. One-way; the wrapper never promotes.
	Demoted bool `json:"demoted,omitempty"`
}

// ProxiedOpenReport is what a proxied opener tells the factory about the open
// it attempted.
//
// It is returned on FAILURE as well as success, because a refusal that also
// reports which generation it was looking at and which cursors it read is a
// diagnostic, and one that reports only a verdict string is a mystery.
type ProxiedOpenReport struct {
	Endpoint   ProxiedEndpointStamp
	Evidence   string
	IdlePolicy string
	Cursors    proxyendpoint.Cursors
	Demoted    bool
}

// diagnostic projects the report, plus whatever ended the open, onto the wire.
func (r ProxiedOpenReport) diagnostic(verdict ProxiedVerdict, detail string) *ProxiedDiagnostic {
	return &ProxiedDiagnostic{
		Endpoint:   r.Endpoint,
		Evidence:   r.Evidence,
		IdlePolicy: r.IdlePolicy,
		Cursors:    r.Cursors,
		Verdict:    verdict,
		Detail:     detail,
		Demoted:    r.Demoted,
	}
}

// NativeTransportMode selects whether a city's store opens may use the
// native Dolt store at all. It is deliberately NOT gate.Mode: the
// beads.native_transport grammar is two-valued (off|auto), never "require" —
// see config.validateNativeTransport — so a distinct type keeps a caller from
// passing a conditional-writes/guarded-release Mode here by a copy-paste
// mistake and having it silently compile.
type NativeTransportMode string

const (
	// NativeTransportUnset is the zero value: "nobody threaded a value."
	// decideNativeTransport treats it exactly like NativeTransportAuto, so an
	// unthreaded open path behaves exactly like today's default and can never
	// newly refuse native.
	NativeTransportUnset NativeTransportMode = ""
	// NativeTransportAuto is the default: native when preflight-eligible. A
	// library-extension scope (libraryExtensionBackend) skips preflight, and
	// its failed native open is an error, not a BdStore fallback.
	NativeTransportAuto NativeTransportMode = "auto"
	// NativeTransportOff is the per-city kill switch: this city's stores
	// never open natively, always BdStore (the bd CLI subprocess).
	NativeTransportOff NativeTransportMode = "off"
)

// nativeTransportVerdict is decideNativeTransport's answer: whether a native
// open may even be attempted, and if not, the diagnostic to report.
type nativeTransportVerdict struct {
	AllowNative bool
	Gate        string
	Reason      string
}

// decideNativeTransport is the ONE seam that decides whether a store open for
// this city may attempt native storage at all, evaluated before preflight
// runs. It implements only the off|auto switch. A remote backend the linked
// beads library opens on its own is not decided here: under "auto" a scope
// libraryExtensionBackend recognizes takes the library-extension arm in
// OpenStoreAtForCity, which skips preflight and returns a failed open as an
// error rather than a silent BdStore fallback. That arm runs after this
// switch, so beads.native_transport="off" is its escape hatch.
//
// Precedence: the caller checks the deprecated process-wide
// GC_BEADS_FORCE_FALLBACK alias (forceNativeFallback) BEFORE calling this
// function, and that env wins over every city's value — this function only
// ever sees and decides the per-city value.
func decideNativeTransport(mode NativeTransportMode) nativeTransportVerdict {
	if mode == NativeTransportOff {
		return nativeTransportVerdict{
			Gate:   nativeTransportOffGate,
			Reason: fmt.Sprintf("beads.native_transport=%q", string(NativeTransportOff)),
		}
	}
	return nativeTransportVerdict{AllowNative: true}
}

// metadataBackendRoute is decideMetadataBackend's answer: which path a store
// open takes for the backend the scope's .beads/metadata.json names.
type metadataBackendRoute int

const (
	// metadataBackendRoutePreflight runs the full native-store preflight
	// (bd context, identity and schema probes). It is the route for a backend
	// the native store serves, and for metadata that names no backend or
	// cannot be read, whose diagnostics the preflight already owns.
	metadataBackendRoutePreflight metadataBackendRoute = iota
	// metadataBackendRouteBdStore falls back to the bd CLI store without a
	// single probe: the backend is outside the native store's set, so no bd
	// context or database answer could make the scope native-eligible.
	metadataBackendRouteBdStore
)

// metadataBackendVerdict carries the route and, for the BdStore route, the
// diagnostic to report.
type metadataBackendVerdict struct {
	Route  metadataBackendRoute
	Gate   string
	Reason string
}

// decideMetadataBackend decides, from .beads/metadata.json ALONE, whether a
// native open is worth probing for. It runs before preflight and dials
// nothing, so a scope whose backend the native store does not serve skips the
// Dolt endpoint, identity and schema probes (seconds against a local Dolt
// port that may not even be listening) and reaches the BdStore fallback
// directly.
//
// The table is explicit on purpose, and the default arm is "the native store
// does not serve this backend", not "every non-dolt backend is a bd backend":
//
//	metadata                         route
//	unreadable / no backend named    preflight (it reports the missing/unread gate)
//	backend in the native set        preflight (probes decide eligibility)
//	any other backend                BdStore, gate metadata_backend, no probes
//
// A scope libraryExtensionBackend recognizes (a remote backend the linked
// beads library registered and opens on its own, such as http, with no
// storage fields) never reaches this table: OpenStoreAtForCity routes it to
// the library-extension arm ahead of persistedDoltModeRefusal, and under
// native_transport=off the transport gate has already sent it to BdStore.
func decideMetadataBackend(scopeRoot string) metadataBackendVerdict {
	metadataPath := filepath.Join(scopeRoot, ".beads", "metadata.json")
	backend, named, err := contract.ReadMetadataBackend(fsys.OSFS{}, metadataPath)
	switch {
	case err != nil || !named:
		return metadataBackendVerdict{Route: metadataBackendRoutePreflight}
	case contract.NativeStoreServesBackend(backend):
		return metadataBackendVerdict{Route: metadataBackendRoutePreflight}
	default:
		return metadataBackendVerdict{
			Route:  metadataBackendRouteBdStore,
			Gate:   string(contract.PreflightCheckMetadataBackend),
			Reason: contract.UnsupportedMetadataBackendSummary(backend),
		}
	}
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

	// OpenProxiedStore opens the split store for a proxied-server scope:
	// reads on a native handle over bd's proxy data port, mutations on the bd
	// leaf. It is consulted ONLY when the persisted topology is
	// proxied-server, GC_BEADS_PROXIED_NATIVE is on (or ForceProxiedNative),
	// and it is non-nil — so a
	// composition root that has not been taught about the lane, and every
	// binary with the flag off, take exactly the path they take today.
	//
	// longLived is threaded through the call rather than captured by the
	// closure so one opener per scope serves both shapes: the controller holds
	// its store for the process lifetime, a one-shot command does not, and the
	// idle-policy rule turns on that difference.
	//
	// The report comes back on failure as well as success, because a refusal
	// that names the generation it was looking at is a diagnostic and one that
	// names only a verdict is a mystery.
	OpenProxiedStore func(ctx context.Context, longLived bool) (Store, ProxiedOpenReport, error)

	// ForceProxiedNative turns the proxied-native lane on for this open alone,
	// as GC_BEADS_PROXIED_NATIVE does for the whole process. The storage
	// migration's maintenance window sets it: it needs the lane that reads
	// edge payloads, and nothing else in the process should change lanes.
	ForceProxiedNative bool

	// LongLived says whether the store this open produces will be held for the
	// process lifetime (a controller or rig store) rather than used once and
	// dropped.
	LongLived bool

	// NativeTransport is the resolved beads.native_transport mode for this
	// city, consulted by decideNativeTransport before preflight runs. The
	// zero value (NativeTransportUnset) behaves exactly like
	// NativeTransportAuto, so an unthreaded open path can never newly refuse
	// native. Threaded by VALUE, not read from a live config pointer, so a
	// config change after this open cannot flip a store this call already
	// returned — composition-root callers resolve it once (per the design's
	// boot-latch convention) and pass the snapshot in.
	NativeTransport NativeTransportMode

	// ConditionalWrites is the resolved city-global beads.conditional_writes
	// mode, stamped onto every store this open produces and latched for the
	// store's lifetime — the factory is the ONE home of the mode (DESIGN
	// §6.3); there is deliberately no per-store caller option. The zero value
	// (unset) maps to Off with a defaulted marker, so an unthreaded open path
	// behaves exactly like today's default and can never raise enforcement.
	ConditionalWrites gate.Mode

	// ConditionalWritesDefaulted reports that ConditionalWrites is the
	// builtin default rather than an operator's choice. A defaulted auto on a
	// store that cannot carry the mode is treated as off: the open notes it
	// at debug and fires no degrade. The stamp records it as defaulted.
	ConditionalWritesDefaulted bool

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

// ProviderConsultsNativeTransport reports whether a store open for provider
// reaches the beads.native_transport decision. The file store and exec
// providers outside the bd contract open before it, so neither the city's
// native_transport value nor GC_BEADS_FORCE_FALLBACK affects them.
func ProviderConsultsNativeTransport(provider string) bool {
	provider = strings.TrimSpace(provider)
	if provider == "file" {
		return false
	}
	return !strings.HasPrefix(provider, "exec:") || contract.ProviderUsesBDContract(provider)
}

// OpenStoreAtForCity opens the configured Store for a city or rig scope.
func OpenStoreAtForCity(ctx context.Context, opts StoreOpenOptions) (StoreOpenResult, error) {
	provider := strings.TrimSpace(opts.Provider)
	if !ProviderConsultsNativeTransport(provider) {
		if provider == "file" {
			store, err := callStoreOpen("file store", opts.OpenFileStore)
			return opts.stampedResult(StoreOpenResult{Store: store, Diagnostic: BeadsDiagnostic{Store: storeNameFileStore}}, err)
		}
		store, err := callStoreOpen("exec store", opts.OpenExecStore)
		return opts.stampedResult(StoreOpenResult{Store: store, Diagnostic: BeadsDiagnostic{Store: storeNameExecStore}}, err)
	}

	if forceNativeFallback() {
		diag := BeadsDiagnostic{
			Store:               storeNameBdStore,
			NativeStoreEligible: false,
			PreflightGate:       nativeForceFallbackGate,
			PreflightReason:     nativeForceFallbackEnv + "=1",
		}
		logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		warnNativeForceFallbackDeprecatedOnce(opts.Logger)
		return opts.openBdFallback(provider, diag)
	}

	if verdict := decideNativeTransport(opts.NativeTransport); !verdict.AllowNative {
		diag := BeadsDiagnostic{
			Store:               storeNameBdStore,
			NativeStoreEligible: false,
			PreflightGate:       verdict.Gate,
			PreflightReason:     verdict.Reason,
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

	if backend, ok := libraryExtensionBackend(opts.ScopeRoot); ok {
		return opts.openLibraryExtensionStore(ctx, provider, backend)
	}

	// The persisted topology is checked before preflight runs. A proxied-server
	// scope has no library open in beads at all, so no preflight verdict can
	// change the outcome — and preflight's bd-context probe does not survive
	// the proxy, which used to leave a healthy proxied city reporting the
	// BdStore front door under gate bd_context_agreement ("bd context is
	// unreachable"). The gate a reader sees has to name the reason that
	// actually decided.
	if diag, refused := persistedDoltModeRefusal(opts.ScopeRoot); refused {
		if diag.PreflightGate == proxiedProviderGate {
			// The proxied arm sits between the persisted-topology refusal and
			// preflight, and preflight is deliberately NEVER reached for a
			// proxied scope: its bd-context probe would add a fork per open,
			// and `bd context` restarts a stopped proxy — so re-enabling it
			// here would make a diagnostic path change the city.
			if served, result, err := opts.openProxiedNative(ctx, &diag); served {
				return result, err
			}
		} else {
			logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		}
		return opts.openBdFallback(provider, diag)
	}

	// The metadata backend is decided before anything that probes: a backend
	// the native store does not serve goes straight to BdStore, and the reason
	// is logged once here rather than after a preflight that dials for nothing.
	// It runs AFTER the persisted-topology check above, which reads files only:
	// that check keys on contract.IsDoltBackend's wider spelling ("bd", any
	// case), and a proxied-server scope so spelled must keep reaching the
	// proxied arm rather than being routed to BdStore here.
	if verdict := decideMetadataBackend(opts.ScopeRoot); verdict.Route == metadataBackendRouteBdStore {
		diag := BeadsDiagnostic{
			Store:               storeNameBdStore,
			NativeStoreEligible: false,
			PreflightGate:       verdict.Gate,
			PreflightReason:     verdict.Reason,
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
		logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		return opts.openBdFallback(provider, diag)
	}

	if scopeHasExecutableBdHooks(opts.ScopeRoot) {
		diag := BeadsDiagnostic{
			Store:               storeNameBdStore,
			NativeStoreEligible: false,
			PreflightGate:       nativeHooksGate,
			PreflightReason:     nativeHooksReason,
		}
		logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		return opts.openBdFallback(provider, diag)
	}
	native, err := opts.openNativeStore(ctx)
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

// libraryExtensionBackend reports the backend a scope's metadata names when
// the linked beads library registered it as a self-sufficient extension
// backend (contract.IsLibraryExtensionBackend) and the metadata carries no
// storage fields — the workspace `bd connect <url> --convert-workspace`
// leaves, whose target lives beside metadata.json. A scope that carries
// storage_endpoint or storage_database is a complete storage binding whatever
// it names, and keeps the preflight verdict and the bd front-door fallback.
//
// Only the scope's own metadata.json is read. A rig that inherits a
// library-backend city's endpoint carries none of its own, so it is not
// recognized here: it keeps the preflight verdict (which reports the missing
// metadata) and the bd front door, although cmd/gc treats it as externally
// bound.
func libraryExtensionBackend(scopeRoot string) (string, bool) {
	data, err := fsys.OSFS{}.ReadFile(filepath.Join(scopeRoot, ".beads", "metadata.json"))
	if err != nil {
		return "", false
	}
	var meta struct {
		Backend         string          `json:"backend"`
		StorageEndpoint json.RawMessage `json:"storage_endpoint"`
		StorageDatabase json.RawMessage `json:"storage_database"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return "", false
	}
	if len(meta.StorageEndpoint) != 0 || len(meta.StorageDatabase) != 0 {
		return "", false
	}
	backend := strings.TrimSpace(meta.Backend)
	if !contract.IsLibraryExtensionBackend(backend) {
		return "", false
	}
	return backend, true
}

// openLibraryExtensionStore is the library-extension arm. The Dolt preflight
// is skipped whole: its bd-context fork and SQL ping describe a local Dolt
// server this scope does not have, and cost seconds per open. The library's
// own open dispatches to the registered backend, which reads the workspace and
// its credentials itself. A failed open is returned rather than answered with
// the bd front door, because nothing vetted that fallback for this scope and
// the operator needs the backend's own reason. Executable bd hooks still route
// to the bd front door exactly as they do for a Dolt scope. A transient
// refusal of the open (a 503 from bd serve or a gateway in front of it) earns
// at most one extra attempt first; see openLibraryExtensionNative.
//
// The open runs in a direct native open's env window, not the proxied lane's
// hermetic one, and that is deliberate parity with the bd CLI door for the
// same workspace. The caller's env decides the BEADS_ credential and Dolt
// keys and BD_ALLOW_REMOTE_MIGRATE (gc sets it only for a city that opted in),
// while the other BD_ switches (BD_EVENTS_JOURNAL, BD_IGNORE_SCHEMA_SKEW,
// BD_SMART_GATE) reach the library as they reach bd. A backend that cannot
// record a journal the env or workspace enables fails the open rather than
// return a handle whose writes would go unrecorded.
//
// The store it returns is marked as a library-extension store
// (markLibraryExtensionStore): it offers no conditional (revision-fenced)
// writes, so they resolve as not offered (auto degrades to the legacy write
// path, require refuses), and it promises no atomic Tx until a batch apply has
// succeeded on it.
func (opts StoreOpenOptions) openLibraryExtensionStore(ctx context.Context, provider, backend string) (StoreOpenResult, error) {
	if scopeHasExecutableBdHooks(opts.ScopeRoot) {
		diag := BeadsDiagnostic{
			Store:               storeNameBdStore,
			NativeStoreEligible: false,
			PreflightGate:       nativeHooksGate,
			PreflightReason:     nativeHooksReason,
		}
		logNativeUnavailable(opts.Logger, opts.ScopeRoot, diag.PreflightGate, diag.PreflightReason)
		return opts.openBdFallback(provider, diag)
	}
	native, note, err := opts.openLibraryExtensionNative(ctx, backend)
	if err != nil {
		if note != "" {
			note = " (" + note + ")"
		}
		return StoreOpenResult{}, fmt.Errorf("opening beads backend %q for scope %s through the linked beads library%s: %w", backend, opts.ScopeRoot, note, err)
	}
	if marker, ok := native.(libraryExtensionStoreMarker); ok {
		marker.markLibraryExtensionStore()
	}
	return opts.stampedResult(StoreOpenResult{
		Store: native,
		Diagnostic: BeadsDiagnostic{
			Store:               BeadsStoreNameLibraryBackendStore,
			NativeStoreEligible: true,
		},
	}, nil)
}

// libraryExtensionStoreMarker is implemented by a store that can be told it
// was opened through the library-extension arm (NativeDoltStore): it then
// offers no conditional writes and promises no atomic Tx until a batch apply
// succeeds. See NativeDoltStore.markLibraryExtensionStore.
type libraryExtensionStoreMarker interface {
	markLibraryExtensionStore()
}

// openProxiedNative is the proxied-server arm.
//
// It reports served=true only when the split store is open and is the result
// the caller should return. On every other outcome it reports served=false,
// having annotated diag with the lane's account, and the caller falls through
// to the bd front door — which is the SAME fallback a proxied scope takes
// today, under the SAME gate. PreflightGate stays proxied_provider on purpose:
// doctor's matcher keys on that value, and a healthy fallback is not a
// degradation to be renamed. The verdict rides in the new omitempty field.
//
// Three guards decide whether the lane is even consulted, and all three must
// pass: the rollout flag, a non-nil opener, and a persisted proxied-server
// topology (the caller's condition). Nothing else in this function can turn
// the lane on.
func (opts StoreOpenOptions) openProxiedNative(ctx context.Context, diag *BeadsDiagnostic) (bool, StoreOpenResult, error) {
	if (!proxiedNativeEnabled() && !opts.ForceProxiedNative) || opts.OpenProxiedStore == nil {
		return false, StoreOpenResult{}, nil
	}
	store, report, err := opts.OpenProxiedStore(ctx, opts.LongLived)
	if verdict := demotedProxiedVerdict(store, err); verdict != nil {
		// A long-lived open whose native leaf refused non-terminally. The
		// store serves from the bd leaf until its guard re-pins it, so until
		// then the caller and the operator are told exactly what the bd
		// fallback for the same verdict tells them.
		opts.noteProxiedVerdict(diag, report, verdict)
		fallback := *diag
		fallback.Store = storeNameBdStore
		result, stampErr := opts.stampedResult(StoreOpenResult{Store: store, Diagnostic: fallback}, nil)
		return true, result, stampErr
	}
	if err == nil && store != nil {
		result, stampErr := opts.stampedResult(StoreOpenResult{
			Store: store,
			Diagnostic: BeadsDiagnostic{
				// The flag-on lane reports the store it actually is. There is
				// no "ProxiedStore" name on the wire: the reads a caller gets
				// are a NativeDoltStore's, and inventing a third store name
				// would break every consumer that already knows two.
				Store:               storeNameNativeDoltStore,
				NativeStoreEligible: true,
				Proxied:             report.diagnostic(ProxiedVerdictNone, ""),
			},
		}, nil)
		return true, result, stampErr
	}
	if err == nil {
		err = errors.New("proxied store opener returned no store and no error")
	}
	if verdictErr, ok := ProxiedVerdictOf(err); ok {
		opts.noteProxiedVerdict(diag, report, verdictErr)
		return false, StoreOpenResult{}, nil
	}
	// An UNTYPED failure is a different thing: admission is supposed to name
	// every outcome, so this is a bug or an unhandled shape. The city still
	// gets its store -- an operator who turned on a rollout flag must not lose
	// a city to it -- but loudly, and with the text preserved.
	diag.Proxied = report.diagnostic(ProxiedVerdictNone, err.Error())
	logNativeUnavailable(opts.Logger, opts.ScopeRoot, proxiedProviderGate, err.Error())
	return false, StoreOpenResult{}, nil
}

// demotedProxiedVerdict returns the verdict a successfully opened split store
// is serving from the bd leaf under, or nil when it serves natively. One read:
// a store carries a verdict exactly while it is demoted.
func demotedProxiedVerdict(store Store, err error) *ProxiedVerdictError {
	proxied, ok := store.(*ProxiedStore)
	if !ok || err != nil {
		return nil
	}
	return proxied.Verdict()
}

// noteProxiedVerdict records a verdict that put this open on the bd leaf: a
// refusal the caller falls back on, or the verdict a demoted store was opened
// with. Both are the same account, so an operator cannot tell them apart by
// the diagnostic or the log.
func (opts StoreOpenOptions) noteProxiedVerdict(diag *BeadsDiagnostic, report ProxiedOpenReport, verdictErr *ProxiedVerdictError) {
	if verdictErr.Verdict == ProxiedVerdictHeadMoved {
		// NOT an expected refusal: HEAD moved across gc's own library open,
		// which may be gc having committed to bd's database (council pr2 D-F3).
		// The city still gets its store, but the operator is told — at WARN,
		// with both hashes — and the diagnostic keeps the detail, because
		// "head_moved" alone does not say which database or which commit.
		//
		// Through the lane's incident log, NOT logNativeUnavailable: that one
		// returns on a nil Logger, and the controller's rig stores pass none,
		// so the long-lived open this incident is most likely on was the one
		// open that could not report it (council pr2 E-S2).
		diag.Proxied = report.diagnostic(verdictErr.Verdict, verdictErr.Detail)
		logProxiedHeadMoved(opts.Logger, opts.ScopeRoot, ProxiedIncidentSiteOpen, verdictErr)
		return
	}
	// An expected refusal. The bd front door is the designed outcome, so this
	// is not logged as an outage: proxied_provider is the one gate
	// logNativeUnavailable deliberately stays quiet about, and a warning per
	// open on every scope of a healthy Finite-idle city would be noise an
	// operator learns to ignore.
	diag.Proxied = report.diagnostic(verdictErr.Verdict, "")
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
	mode, defaulted, unthreaded := opts.ConditionalWrites, opts.ConditionalWritesDefaulted, false
	if mode == gate.ModeUnset {
		mode, defaulted, unthreaded = gate.Off, true, true
	}
	carrier, ok := result.Store.(conditionalWritesModeCarrier)
	if !ok {
		return opts.unstampableResult(result, mode, "store cannot carry the conditional-writes mode")
	}
	carrier.setConditionalWritesDegradeCallback(opts.OnConditionalWritesDegraded)
	if !carrier.stampConditionalWritesMode(mode, defaulted) {
		return opts.unstampableResult(result, mode, "store forwards the stamp into a backing that cannot carry it")
	}
	if unthreaded && opts.Logger != nil {
		opts.Logger.Debug("conditional_writes mode not threaded; defaulted to off",
			slog.String("store", result.Diagnostic.Store),
			slog.String("scope", opts.ScopeRoot))
	}
	return result, nil
}

// StampOpenedStore stamps the conditional-writes mode onto a store the factory
// did not open, such as a relocated class binding's engine, by the factory's
// own rules: ModeUnset defaults to off, and a store that cannot carry the mode
// is refused under require and degraded loudly under auto, or quietly when
// defaulted (StoreOpenOptions.ConditionalWritesDefaulted). kind names the
// store in the diagnostic and log vocabulary.
//
// A store that already carries a mode is refused, whatever the new mode: the
// stamp is latched for the store's lifetime (§6.3), and a second stamp is the
// one way a caller could lower a require it did not set.
func StampOpenedStore(store Store, kind string, mode gate.Mode, defaulted bool, onDegrade func(ConditionalWritesDegrade), logger *slog.Logger) error {
	if carrier, ok := store.(conditionalWritesModeCarrier); ok {
		if stamped, _ := carrier.conditionalWritesMode(); stamped != gate.ModeUnset {
			return fmt.Errorf("stamping %s: conditional_writes mode is already %q and stays latched for the store's lifetime", kind, stamped)
		}
	}
	opts := StoreOpenOptions{ConditionalWrites: mode, ConditionalWritesDefaulted: defaulted, OnConditionalWritesDegraded: onDegrade, Logger: logger}
	_, err := opts.stampedResult(StoreOpenResult{Store: store, Diagnostic: BeadsDiagnostic{Store: kind}}, nil)
	return err
}

// unstampableResult resolves an open whose store cannot carry the
// conditional-writes mode. The outcome follows the gate's own cell contract
// instead of silently succeeding (the pre-review behavior): under require the
// OPEN refuses — a store that cannot enforce the fence must never be handed
// to a caller whose config promises fencing; under auto the open succeeds but
// degrades LOUDLY (warn log plus the degrade notification, fired directly —
// there is no stamp to latch on, and an open happens once per store); off,
// unset and a defaulted auto (ConditionalWritesDefaulted) stay a debug note.
func (opts StoreOpenOptions) unstampableResult(result StoreOpenResult, mode gate.Mode, reason string) (StoreOpenResult, error) {
	switch {
	case mode == gate.Require:
		refusal := &ConditionalWritesRequiredError{StoreKind: result.Diagnostic.Store, Reason: reason}
		if opts.ScopeRoot == "" {
			return StoreOpenResult{}, fmt.Errorf("opening %s: %w", result.Diagnostic.Store, refusal)
		}
		return StoreOpenResult{}, fmt.Errorf("opening %s at %s: %w", result.Diagnostic.Store, opts.ScopeRoot, refusal)
	case mode == gate.Auto && !opts.ConditionalWritesDefaulted:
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
// The native store writes in-process and never runs bd's hook scripts, so a
// foreign hook would silently miss every write gc makes. GC's own stamped
// forwarder hooks are exempt because installBeadHooks deletes them
// (cmd/gc/hooks.go); nothing depends on them. Their removal means a write
// that emits no gc event, such as an agent's `bd close`, now reaches the
// controller only when a cache reconcile scan notices it: the controller's
// cache events cover gc's own writes, not other writers'.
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

// ForceNativeFallbackActive reports whether the deprecated process-wide
// GC_BEADS_FORCE_FALLBACK alias is set. OpenStoreAtForCity checks it itself;
// composition roots call this where "off" must hold outside that open: a
// [storage] binding served by a native-transport provider is refused, and a
// bd store skips the GC_NATIVE_DOLTLITE_BEADS read optimization.
func ForceNativeFallbackActive() bool {
	return forceNativeFallback()
}

// nativeForceFallbackDeprecationWarnOnce ensures the GC_BEADS_FORCE_FALLBACK
// deprecation warning is logged at most once per process, however many
// stores it causes to fall back — a long-lived controller can open dozens of
// rig stores under the env, and a warning per open would bury the one
// actionable line (set beads.native_transport="off" instead) in noise.
var nativeForceFallbackDeprecationWarnOnce sync.Once

// warnNativeForceFallbackDeprecatedOnce logs the GC_BEADS_FORCE_FALLBACK
// deprecation warning the first time any caller reaches it in this process.
func warnNativeForceFallbackDeprecatedOnce(logger *slog.Logger) {
	if logger == nil {
		return
	}
	nativeForceFallbackDeprecationWarnOnce.Do(func() {
		logger.Warn(nativeForceFallbackEnv+" is deprecated; set beads.native_transport = \"off\" in city.toml instead",
			slog.String("env", nativeForceFallbackEnv))
	})
}

func logNativeUnavailable(logger *slog.Logger, scope, gateName, reason string) {
	if logger == nil {
		// A rig-store caller that omits StoreOpenOptions.Logger (e.g.
		// buildStores's shared legacy file store open) must not make a
		// BdStore fallback invisible. slog.Default() is read here, at call
		// time, rather than cached in a package var, so it reflects whatever
		// default main has installed by the time this fires.
		logger = slog.Default()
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
	if gateName == nativeTransportOffGate {
		// A chosen fallback, not a degraded store: the city turned native
		// transport off (logged once at boot), or the caller pinned the bd
		// store, as the control plane does on every open. It fires on every
		// store open, so a WARN would read as a degraded store every few
		// seconds and name a setting the city may never have set. gc doctor
		// still reports the gate for a city that set "off".
		logger.Debug(nativeUnavailableMessage, args...)
		return
	}
	logger.Warn(nativeUnavailableMessage, args...)
}

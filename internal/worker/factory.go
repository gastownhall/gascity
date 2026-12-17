package worker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/pricing"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/usage"
)

// SessionRuntimeResolver resolves provider/runtime details for an existing
// session-backed worker without exposing SessionSpec mutation to callers.
type SessionRuntimeResolver func(info sessionpkg.Info, sessionKind string, metadata map[string]string) (*ResolvedRuntime, error)

// FactoryConfig constructs worker-owned session handles and catalogs without
// leaking session.Manager setup into higher layers.
type FactoryConfig struct {
	// Store is the sessions store; nil, or a zero class handle, is none.
	Store    beads.Store
	Provider runtime.Provider
	// CityPath is the city whose runtime leases the manager's starts and
	// stops take. A factory whose handles create, start or stop sessions
	// needs it: without one, those refuse with session.ErrRuntimeLeaseNoCity.
	CityPath string
	// CityConfig lets the underlying session.Manager derive canonical
	// named-session ownership (configured_named_session,
	// configured_named_identity) from the city's own named-session spec
	// table at creation time, instead of trusting caller-supplied
	// ExtraMeta. Nil preserves the legacy ExtraMeta-trusting behavior.
	CityConfig            *config.City
	SearchPaths           []string
	Recorder              events.Recorder
	UsageSink             usage.Sink
	ResolveTransport      func(template, provider string) string
	ResolveSessionRuntime SessionRuntimeResolver
	// StaleKeyDetectionWaiter supplies the session lifecycle signal used before
	// a keyed start is probed for stale resume-key failure. Nil preserves the
	// session package production timer.
	StaleKeyDetectionWaiter sessionpkg.StaleKeyDetectionWaiter
	// RuntimeLeaseTTL is the lifetime of the manager's runtime lease records,
	// session.RuntimeLeaseTTL of the city's startup timeout. Zero uses the
	// default startup timeout's.
	RuntimeLeaseTTL time.Duration
	// Pricing estimates per-invocation cost for telemetry. Nil falls back
	// to the registry built from shipped defaults.
	Pricing *pricing.Registry
	// ActivityMemo is shared by every adapter and handle the factory builds. A
	// caller that builds a Factory per request (the API server) holds one memo
	// for its lifetime and passes it here, so an unchanged mirror is parsed
	// once across requests rather than once per request. Nil gives the factory
	// a private memo.
	ActivityMemo *DerivedActivityMemo
	// ResolveBead reads one work bead by id, wherever it lives. Usage
	// attribution uses it to find the formula the session's acting bead was
	// compiled from: the worker takes the lookup as an injected func and never
	// enumerates stores itself. Nil falls back to the Store's Get, which sees
	// only the city-resident beads; a caller that serves rig-resident work
	// injects a resolver over its own stores.
	ResolveBead func(id string) (beads.Bead, error)
	// FormulaMemo remembers the formula an acting bead belongs to. A caller
	// that builds a Factory per request or per tick holds one memo for its
	// lifetime and passes it here, so the lookup is paid once across
	// factories. Nil resolves on every batch.
	FormulaMemo *FormulaNameMemo
	// DeferredSubmits is where the factory's manager queues a submit a
	// session cannot take yet. Nil keeps the city's state.json queue.
	DeferredSubmits sessionpkg.DeferredSubmitQueue
}

// Factory centralizes worker-boundary object construction for callers such as
// the API server and gc CLI.
type Factory struct {
	manager               *sessionpkg.Manager
	store                 beads.Store
	resolveBead           func(id string) (beads.Bead, error)
	formulaMemo           *FormulaNameMemo
	provider              runtime.Provider
	searchPaths           []string
	recorder              events.Recorder
	usageSink             usage.Sink
	resolveSessionRuntime SessionRuntimeResolver
	pricing               *pricing.Registry
	// activityMemo is shared by every adapter and handle this factory builds —
	// and, when the caller injected it, by every other factory that caller
	// builds — so per-request handles do not each re-derive an unchanged
	// mirror's activity.
	activityMemo *DerivedActivityMemo
}

// NewFactory constructs a Factory backed by a session.Manager configured for
// the caller's city/runtime context.
func NewFactory(cfg FactoryConfig) (*Factory, error) {
	if beads.IsNilStore(cfg.Store) {
		// A zero class handle boxed into Store is non-nil and panics on its
		// first call: every nil check below must see it as no store.
		cfg.Store = nil
	}
	opts := make([]sessionpkg.ManagerOption, 0, 6)
	if cfg.CityPath != "" || cfg.ResolveTransport != nil {
		opts = append(opts, sessionpkg.WithCityPath(cfg.CityPath))
	}
	if cfg.CityConfig != nil {
		opts = append(opts, sessionpkg.WithCityConfig(cfg.CityConfig))
	}
	if cfg.ResolveTransport != nil {
		opts = append(opts, sessionpkg.WithTransportResolver(cfg.ResolveTransport))
	}
	if cfg.RuntimeLeaseTTL > 0 {
		opts = append(opts, sessionpkg.WithRuntimeLeaseTTL(cfg.RuntimeLeaseTTL))
	}
	if cfg.StaleKeyDetectionWaiter != nil {
		opts = append(opts, sessionpkg.WithStaleKeyDetectionWaiter(cfg.StaleKeyDetectionWaiter))
	}
	if cfg.DeferredSubmits != nil {
		opts = append(opts, sessionpkg.WithDeferredSubmitQueue(cfg.DeferredSubmits))
	}
	manager := sessionpkg.NewManagerWithOptions(beads.SessionStore{Store: cfg.Store}, cfg.Provider, opts...)
	return newFactory(manager, cfg)
}

// NewFactoryFromManager wraps an already-constructed session manager behind the
// worker boundary. Primarily useful in tests.
func NewFactoryFromManager(manager *sessionpkg.Manager, searchPaths []string) (*Factory, error) {
	return newFactory(manager, FactoryConfig{SearchPaths: searchPaths})
}

func newFactory(manager *sessionpkg.Manager, cfg FactoryConfig) (*Factory, error) {
	if manager == nil {
		return nil, fmt.Errorf("%w: manager is required", ErrHandleConfig)
	}
	usageSink := cfg.UsageSink
	if usageSink == nil {
		usageSink = usage.Discard
	}
	memo := cfg.ActivityMemo
	if memo == nil {
		memo = NewDerivedActivityMemo()
	}
	return &Factory{
		manager:               manager,
		store:                 cfg.Store,
		resolveBead:           factoryBeadResolver(cfg),
		formulaMemo:           cfg.FormulaMemo,
		provider:              cfg.Provider,
		searchPaths:           factorySearchPaths(cfg),
		recorder:              cfg.Recorder,
		usageSink:             usageSink,
		resolveSessionRuntime: cfg.ResolveSessionRuntime,
		pricing:               cfg.Pricing,
		activityMemo:          memo,
	}, nil
}

// factoryBeadResolver returns the by-id bead lookup usage attribution uses:
// the injected ResolveBead, else the factory store's Get (city-resident beads
// only), else nil.
func factoryBeadResolver(cfg FactoryConfig) func(id string) (beads.Bead, error) {
	if cfg.ResolveBead != nil {
		return cfg.ResolveBead
	}
	if cfg.Store != nil {
		return cfg.Store.Get
	}
	return nil
}

// factorySearchPaths returns the transcript search roots for a factory: the
// configured roots plus, for a city, its ACP capture directory. Transcript
// reads are fenced to these roots, and gc writes ACP transcripts there. With
// no configured roots the defaults stand in, which is what an empty list
// means to transcript discovery; the capture directory must not replace them.
func factorySearchPaths(cfg FactoryConfig) []string {
	paths := append([]string(nil), cfg.SearchPaths...)
	if strings.TrimSpace(cfg.CityPath) == "" {
		return paths
	}
	if len(paths) == 0 {
		paths = DefaultSearchPaths()
	}
	acpDir := citylayout.ACPTranscriptsDir(cfg.CityPath)
	for _, path := range paths {
		if path == acpDir {
			return paths
		}
	}
	return append(paths, acpDir)
}

// Catalog returns a worker-owned session catalog backed by the factory's
// session manager.
func (f *Factory) Catalog() (*SessionCatalog, error) {
	return NewSessionCatalog(f.manager)
}

// UsageSink returns the usage-fact sink the factory threads into every handle it
// constructs. Never nil: usage.Discard when usage is disabled or unset.
func (f *Factory) UsageSink() usage.Sink {
	if f.usageSink == nil {
		return usage.Discard
	}
	return f.usageSink
}

// Session returns a worker-owned session handle backed by the factory's
// session manager and transcript search paths.
func (f *Factory) Session(spec SessionSpec) (*SessionHandle, error) {
	return NewSessionHandle(SessionHandleConfig{
		Manager:     f.manager,
		ResolveBead: f.resolveBead,
		FormulaMemo: f.formulaMemo,
		SearchPaths: append([]string(nil), f.searchPaths...),
		Adapter:     f.Adapter(),
		Recorder:    f.recorder,
		UsageSink:   f.usageSink,
		Session:     spec,
		Pricing:     f.pricing,
	})
}

// SessionByID rebuilds a session-backed worker handle from persisted session
// metadata and the factory's optional resolved-runtime hook. It is retained as
// the established API name; the construction lives in SessionByHandle.
func (f *Factory) SessionByID(id string) (Handle, error) {
	return f.SessionByHandle(id)
}

// ObserveSessionByID observes an already-resolved session with one fresh row
// read. Runtime resolution and observation share that record, including the
// session's process-name hints. No row is retained between calls.
func (f *Factory) ObserveSessionByID(ctx context.Context, id string) (LiveObservation, error) {
	info, pr, err := sessionRecordViaManager(f.manager, id)
	if err != nil {
		return LiveObservation{}, err
	}
	handle, err := f.sessionHandleFromRecord(info, pr)
	if err != nil {
		return LiveObservation{}, err
	}
	return handle.liveObservationForInfo(ctx, info)
}

// SessionByHandle rebuilds a session-backed worker handle from a bead-id handle:
// one session.Store.GetPersistedResponse fetch (the same single-fetch cost as
// the retired Manager.GetWithBead) for the persisted Info + PersistedResponse,
// the read-path empty-type heal, and the runtime overlay (EnrichInfo), then the
// spec build off (Info, PersistedResponse). No raw beads.Bead crosses the
// boundary.
func (f *Factory) SessionByHandle(id string) (Handle, error) {
	info, pr, err := sessionRecordViaManager(f.manager, id)
	if err != nil {
		return nil, err
	}
	return f.sessionFromRecord(info, pr)
}

// SessionByRecord builds a session-backed worker handle from an already-resolved
// session record (Info + PersistedResponse), avoiding a redundant store.Get for
// callers that just resolved it (e.g. via session.ResolveSessionRecordByExactID).
// It applies the runtime overlay (EnrichInfo) to the persisted Info so the
// resolved-runtime hook sees the same enriched Info the retired
// SessionByLoadedBead path produced (which enriched via Manager.SessionInfoFromBead).
//
// This deliberately deviates from the work-items' SessionByInfo(info): the spec
// build passes the FULL persisted metadata map (via PersistedResponse.Metadata)
// into the SessionRuntimeResolver hook — the t3bridge fork boundary whose
// signature must not change. A bare SessionByInfo could not reconstruct that map
// and would force a hidden re-Get; PersistedResponse.Metadata is the documented
// typed envelope for exactly this.
func (f *Factory) SessionByRecord(info sessionpkg.Info, pr sessionpkg.PersistedResponse) (Handle, error) {
	return f.sessionFromRecord(f.manager.EnrichInfo(info), pr)
}

func (f *Factory) sessionFromRecord(info sessionpkg.Info, pr sessionpkg.PersistedResponse) (Handle, error) {
	handle, err := f.sessionHandleFromRecord(info, pr)
	if err != nil {
		return nil, err
	}
	return handle, nil
}

func (f *Factory) sessionHandleFromRecord(info sessionpkg.Info, pr sessionpkg.PersistedResponse) (*SessionHandle, error) {
	spec := SessionSpec{
		ID:       info.ID,
		Template: info.Template,
		Title:    info.Title,
		Alias:    info.Alias,
		Command:  info.Command,
		Provider: info.Provider,
		WorkDir:  info.WorkDir,
		Resume: sessionpkg.ProviderResume{
			ResumeFlag:    info.ResumeFlag,
			ResumeStyle:   info.ResumeStyle,
			ResumeCommand: info.ResumeCommand,
		},
	}
	sessionKind := strings.TrimSpace(pr.Metadata["real_world_app_session_kind"])
	if profile := strings.TrimSpace(pr.Metadata["worker_profile"]); profile != "" {
		spec.Profile = Profile(profile)
	}
	metadata := cloneStringMap(pr.Metadata)
	if f.resolveSessionRuntime != nil {
		resolved, err := f.resolveSessionRuntime(info, sessionKind, metadata)
		if err != nil {
			return nil, err
		}
		applyResolvedRuntimeToSessionSpec(&spec, resolved)
	}
	return f.Session(spec)
}

// HandleForTarget resolves a session target to a session-backed worker when
// possible, falling back to a runtime-only handle for legacy live sessions.
func (f *Factory) HandleForTarget(target string, processNames []string) (Handle, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return nil, sessionpkg.ErrSessionNotFound
	}
	if f.store != nil {
		sessions := beads.SessionStore{Store: f.store}
		if id, err := sessionpkg.ResolveSessionIDByExactID(sessions, target); err == nil {
			return f.SessionByID(id)
		} else if !errors.Is(err, sessionpkg.ErrSessionNotFound) {
			return nil, err
		}
		if id, err := sessionpkg.ResolveSessionID(sessions, target); err == nil {
			return f.SessionByID(id)
		} else if !errors.Is(err, sessionpkg.ErrSessionNotFound) {
			return nil, err
		}
		if f.provider != nil {
			if sessionID, err := f.provider.GetMeta(target, "GC_SESSION_ID"); err == nil && strings.TrimSpace(sessionID) != "" {
				return f.SessionByID(strings.TrimSpace(sessionID))
			}
		}
	}
	if f.provider == nil {
		return nil, sessionpkg.ErrSessionNotFound
	}
	providerName := strings.TrimSpace(target)
	if liveProvider, err := f.provider.GetMeta(target, "GC_PROVIDER"); err == nil && strings.TrimSpace(liveProvider) != "" {
		providerName = strings.TrimSpace(liveProvider)
	}
	return f.RuntimeHandle(target, providerName, "", processNames)
}

// RuntimeHandle constructs a runtime-only worker handle using the factory's
// configured provider and recorder.
func (f *Factory) RuntimeHandle(sessionName, providerName, transport string, processNames []string) (Handle, error) {
	return f.SessionRuntimeHandle("", sessionName, providerName, transport, processNames)
}

// SessionRuntimeHandle is RuntimeHandle for the runtime of session row
// sessionID: its nudges wait behind a startup turn the session's queue still
// holds, as the session manager's own sends do
// (RuntimeHandleConfig.StartupTurnHolds, session.Manager.StartupTurnQueued).
// An empty sessionID, or a factory without a store, has no row to read: the
// handle is RuntimeHandle's.
func (f *Factory) SessionRuntimeHandle(sessionID, sessionName, providerName, transport string, processNames []string) (Handle, error) {
	if f.provider == nil {
		return nil, sessionpkg.ErrSessionNotFound
	}
	cfg := RuntimeHandleConfig{
		Provider:     f.provider,
		SessionName:  sessionName,
		ProviderName: providerName,
		Transport:    transport,
		ProcessNames: append([]string(nil), processNames...),
		Recorder:     f.recorder,
	}
	if f.manager != nil {
		if city, err := f.manager.CityDir(); err == nil {
			cfg.CityPath = city.Path()
		}
		if id := strings.TrimSpace(sessionID); id != "" && f.store != nil {
			manager := f.manager
			cfg.StartupTurnHolds = func(ctx context.Context) bool { return manager.StartupTurnQueued(ctx, id) }
		}
	}
	return NewRuntimeHandle(cfg)
}

// Adapter returns a transcript adapter configured with the factory's search
// paths for callers that need transcript reads outside a session handle.
func (f *Factory) Adapter() SessionLogAdapter {
	return SessionLogAdapter{SearchPaths: append([]string(nil), f.searchPaths...), activity: f.activityMemo}
}

// DiscoverTranscript returns the best available transcript path for a worker.
func (f *Factory) DiscoverTranscript(provider, workDir, gcSessionID string) string {
	return f.Adapter().DiscoverTranscript(provider, workDir, gcSessionID)
}

// DiscoverWorkDirTranscript resolves the best provider-specific transcript for
// a workdir without requiring a stable session identifier.
func (f *Factory) DiscoverWorkDirTranscript(provider, workDir string) string {
	return f.Adapter().DiscoverWorkDirTranscript(provider, workDir)
}

// TailMeta reads model/context metadata from a discovered transcript path.
func (f *Factory) TailMeta(path string) (*TranscriptTailMeta, error) {
	return f.Adapter().TailMeta(path)
}

// TailMetaForProvider reads model/context metadata using the provider's
// transcript schema while preserving TailMeta as the compatibility path.
func (f *Factory) TailMetaForProvider(provider, path string) (*TranscriptTailMeta, error) {
	return f.Adapter().TailMetaForProvider(provider, path)
}

// AgentMappings lists subagent transcript mappings for a parent transcript.
func (f *Factory) AgentMappings(path string) ([]AgentMapping, error) {
	return f.Adapter().AgentMappings(path)
}

// ReadAgentTranscript loads a subagent transcript while preserving raw
// message fidelity for worker-owned API surfaces.
func (f *Factory) ReadAgentTranscript(path, agentID string) (*AgentTranscriptResult, error) {
	return f.Adapter().ReadAgentTranscript(path, agentID)
}

// ReadTranscript loads a provider transcript while preserving raw pagination
// and message fidelity for worker-owned API/CLI surfaces.
func (f *Factory) ReadTranscript(req TranscriptRequest) (*TranscriptResult, error) {
	return f.Adapter().ReadTranscript(req)
}

// LoadHistory loads and normalizes a provider transcript.
func (f *Factory) LoadHistory(req LoadRequest) (*HistorySnapshot, error) {
	return f.Adapter().LoadHistory(req)
}

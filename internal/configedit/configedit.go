// Package configedit provides serialized, atomic mutations of city.toml.
//
// It extracts the load → mutate → validate → write-back pattern used
// throughout the CLI (cmd/gc) into a reusable package that the API layer
// can share. All mutations go through [Editor], which serializes access
// with a mutex and writes atomically via temp file + rename.
package configedit

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/suspensionstate"
	"github.com/gastownhall/gascity/internal/workspacesvc"
)

// Sentinel errors for typed error matching. API handlers use errors.Is() to
// map these to appropriate HTTP status codes without string matching.
var (
	// ErrNotFound is returned when a named resource (agent, rig, provider,
	// patch) doesn't exist in the config. Maps to HTTP 404.
	ErrNotFound = errors.New("resource not found")

	// ErrAlreadyExists is returned when creating a resource whose name
	// collides with an existing one. Maps to HTTP 409.
	ErrAlreadyExists = errors.New("resource already exists")

	// ErrPackDerived is returned when attempting to mutate a resource that
	// originates from an imported pack (must go through the patches API
	// instead). Maps to HTTP 409.
	ErrPackDerived = errors.New("resource is pack-derived")

	// ErrValidation is returned when a mutation would produce an invalid
	// config (duplicate names, missing required fields, etc.). Maps to
	// HTTP 400.
	ErrValidation = errors.New("validation failed")

	// ErrUnmodified signals that an [Editor.EditExpanded] callback
	// completed successfully without mutating the raw config, and the
	// writeback should be skipped. The Editor still releases its lock
	// and returns nil to the caller. Use this when a mutation lives
	// entirely outside city.toml (e.g., a write to
	// agents/<name>/agent.toml) so that we don't churn city.toml's
	// mtime or risk losing comments on a no-op rewrite.
	ErrUnmodified = errors.New("configedit: raw config unmodified")

	// ErrShadowed is returned when an agent suspend/resume edit cannot set
	// the agent's composed suspension: the written value is overridden by a
	// later config layer, the deciding layer cannot be identified or edited
	// safely, or the edit would also change another agent's suspension.
	// Every file the attempt changed is restored. Maps to HTTP 409.
	ErrShadowed = errors.New("agent suspension is decided by another config layer")
)

// Origin describes where an agent or rig is defined in the config.
type Origin int

const (
	// OriginInline means the resource is defined directly in city.toml
	// (or a merged fragment) and can be edited in place.
	OriginInline Origin = iota
	// OriginDerived means the resource comes from pack expansion and
	// must be modified via [[patches.agent]] or [[patches.rigs]].
	OriginDerived
	// OriginNotFound means the resource was not found in any config.
	OriginNotFound
)

// Editor provides serialized, atomic mutations of a city.toml file.
// It is safe for concurrent use from multiple goroutines.
type Editor struct {
	mu       sync.Mutex
	tomlPath string
	fs       fsys.FS
}

// NewEditor creates an Editor for the city.toml at the given path.
func NewEditor(fs fsys.FS, tomlPath string) *Editor {
	return &Editor{
		tomlPath: tomlPath,
		fs:       fs,
	}
}

// Edit loads the raw config (no pack expansion), calls fn to mutate it,
// validates the result, and writes it back atomically. The mutex ensures
// only one mutation runs at a time.
func (e *Editor) Edit(fn func(cfg *config.City) error) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	cfg, err := e.loadForEdit()
	if err != nil {
		return err
	}

	if err := fn(cfg); err != nil {
		return err
	}

	if err := e.validateForEdit(cfg); err != nil {
		return err
	}

	return e.write(cfg)
}

// EditExpanded loads both raw and expanded configs, calls fn with both,
// then validates and writes back the raw config. Use this when the
// mutation needs provenance detection (e.g., to decide whether to edit
// an inline agent or add a patch for a pack-derived agent).
//
// The fn receives the raw config (which will be written back) and the
// expanded config (read-only, for provenance checks). Only mutations
// to raw are persisted.
func (e *Editor) EditExpanded(fn func(raw, expanded *config.City) error) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	raw, err := e.loadForEdit()
	if err != nil {
		return fmt.Errorf("loading raw config: %w", err)
	}

	expanded, err := e.loadExpanded()
	if err != nil {
		return err
	}

	if err := fn(raw, expanded); err != nil {
		if errors.Is(err, ErrUnmodified) {
			return nil
		}
		return err
	}

	if err := e.validateForEdit(raw); err != nil {
		return err
	}

	return e.write(raw)
}

// Do runs fn while holding the Editor's mutation lock, serializing it against
// every other Editor mutation of this city. Use it for city-config writes that
// do not fit the load → mutate → validate → write callback shape — for example
// a multi-file pack import that writes pack.toml, packs.lock, and sometimes
// city.toml — so they still pass through the single per-city serialization
// boundary the [Editor] provides. The Editor does not load, validate, or write
// city.toml for a Do call; fn owns its own I/O.
func (e *Editor) Do(fn func() error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return fn()
}

// cityRoot returns the city directory the edited city.toml lives in.
func (e *Editor) cityRoot() string {
	return filepath.Dir(e.tomlPath)
}

func validateCityForEdit(cityRoot string, cfg *config.City) error {
	if err := config.ValidateAgents(cfg.Agents); err != nil {
		return fmt.Errorf("%w: agents: %w", ErrValidation, err)
	}
	if err := config.ValidateRigs(cfg.Rigs, config.EffectiveHQPrefix(cfg)); err != nil {
		return fmt.Errorf("%w: rigs: %w", ErrValidation, err)
	}
	if err := config.ValidateRigFederationLayout(cityRoot, cfg); err != nil {
		return fmt.Errorf("%w: rigs: %w", ErrValidation, err)
	}
	if err := config.ValidateServices(cfg.Services); err != nil {
		return fmt.Errorf("%w: services: %w", ErrValidation, err)
	}
	if err := config.ValidateWebhooks(cfg.Webhooks); err != nil {
		return fmt.Errorf("%w: webhooks: %w", ErrValidation, err)
	}
	if err := workspacesvc.ValidateRuntimeSupport(cfg.Services); err != nil {
		return fmt.Errorf("%w: services: %w", ErrValidation, err)
	}
	if err := validateProviders(cfg.Providers); err != nil {
		return fmt.Errorf("%w: providers: %w", ErrValidation, err)
	}
	return nil
}

// validateForEdit is validateCityForEdit for this editor's city, plus the
// checks that need the city on disk: a reserved prefix introduced on a split
// city is refused before the write (split-default R10).
func (e *Editor) validateForEdit(cfg *config.City) error {
	if err := validateCityForEdit(e.cityRoot(), cfg); err != nil {
		return err
	}
	if err := config.ReservedPrefixSplitRefusalForEdit(e.fs, e.tomlPath, cfg); err != nil {
		return fmt.Errorf("%w: rigs: %w", ErrValidation, err)
	}
	return e.validateComposed(cfg)
}

// editedCity is the city's files as an edit of its city.toml would leave them.
type editedCity struct {
	fsys.FS
	path string
	data []byte
}

func (c editedCity) ReadFile(name string) ([]byte, error) {
	if name == c.path {
		return c.data, nil
	}
	return c.FS.ReadFile(name)
}

// validateComposed refuses an edit that would leave a provider or an agent no
// launch accepts, such as one with contradictory permission settings: the city
// would no longer load. The raw config does not show them all, since an agent may
// come from elsewhere. A city that does not load already may be edited, to get it
// out of that state.
func (e *Editor) validateComposed(cfg *config.City) error {
	data, err := cfg.MarshalForWrite()
	if err != nil {
		return err
	}
	load := func(fs fsys.FS, refused bool) error {
		_, _, err := config.LoadWithIncludesOptions(fs, e.tomlPath, config.LoadOptions{SkipRevisionSnapshot: true, AllowRefusedProviders: refused})
		return err
	}
	edited := editedCity{FS: e.fs, path: e.tomlPath, data: data}
	if err = load(edited, false); err == nil || load(edited, true) != nil || load(e.fs, false) != nil {
		return nil
	}
	return fmt.Errorf("%w: %w", ErrValidation, err)
}

// loadExpanded loads the composed city, with the providers and agents that no
// launch accepts: an edit may be about to correct one.
func (e *Editor) loadExpanded() (*config.City, error) {
	expanded, _, err := config.LoadWithIncludesOptions(e.fs, e.tomlPath, config.LoadOptions{AllowRefusedProviders: true})
	if err != nil {
		return nil, fmt.Errorf("loading expanded config: %w", err)
	}
	return expanded, nil
}

func (e *Editor) loadForEdit() (*config.City, error) {
	cfg, err := config.Load(e.fs, e.tomlPath)
	if err != nil {
		return nil, fmt.Errorf("loading config: %w", err)
	}
	if _, err := config.ApplySiteBindingsForEdit(e.fs, filepath.Dir(e.tomlPath), cfg); err != nil {
		return nil, fmt.Errorf("loading site binding: %w", err)
	}
	return cfg, nil
}

// LoadRaw returns the raw (pre-expansion, site-bound) city config — the exact
// basis the mutation gate uses for provenance. UpdateAgent/DeleteAgent decide
// pack-derived-ness via AgentOrigin(raw, expanded, name) where raw comes from
// loadForEdit; read paths that surface provenance (e.g. pack_derived on
// GET /agents) call this so the read agrees with the 409 gate instead of
// re-parsing city.toml independently. The returned config is a fresh snapshot
// the caller owns; it carries no pack-expanded agents.
func (e *Editor) LoadRaw() (*config.City, error) {
	return e.loadForEdit()
}

// write persists city.toml first, then .gc/site.toml. A crash between the
// two writes leaves city.toml with rig paths stripped while .gc/site.toml
// retains its previous state — producing an orphan legacy/unbound rig
// that the loader surfaces via warnings rather than the silent
// site-wins-over-stale-city state the reverse order would create.
//
// The city.toml write is skipped when on-disk content already matches,
// matching the idempotency guarantee documented on
// writeCityConfigForEditFS so repeated no-op mutations don't churn
// watcher mtime or break debounce.
func (e *Editor) write(cfg *config.City) error {
	return config.WriteCityAndRigSiteBindingsForEdit(e.fs, e.tomlPath, cfg)
}

func (e *Editor) writeRemovingRigs(cfg *config.City, removedRigNames ...string) error {
	return config.WriteCityAndRigSiteBindingsForEditRemovingRigs(e.fs, e.tomlPath, cfg, removedRigNames...)
}

// AgentOrigin determines whether an agent is defined inline in the raw
// config or derived from pack expansion. This is the two-phase detection
// pattern extracted from the CLI's doAgentSuspend/doAgentResume.
func AgentOrigin(raw, expanded *config.City, name string) Origin {
	// Check raw config first.
	for _, a := range raw.Agents {
		if config.AgentMatchesIdentity(&a, name) {
			return OriginInline
		}
	}
	// Check expanded config for pack-derived agents.
	for _, a := range expanded.Agents {
		if config.AgentMatchesIdentity(&a, name) {
			return OriginDerived
		}
	}
	return OriginNotFound
}

// RigOrigin determines whether a rig is defined inline in the raw config.
// Rigs cannot currently be pack-derived, so this is simpler than agents.
func RigOrigin(raw *config.City, name string) Origin {
	for _, r := range raw.Rigs {
		if r.Name == name {
			return OriginInline
		}
	}
	return OriginNotFound
}

// SetAgentSuspended sets the suspended field on an inline agent.
// Returns an error if the agent is not found in the config.
func SetAgentSuspended(cfg *config.City, name string, suspended bool) error {
	for i := range cfg.Agents {
		if config.AgentMatchesIdentity(&cfg.Agents[i], name) {
			cfg.Agents[i].Suspended = suspended
			return nil
		}
	}
	return fmt.Errorf("%w: agent %q", ErrNotFound, name)
}

// SetRigSuspendedOnStart sets the suspended_on_start field on an
// inline rig. This is the committable "default suspension state at city
// start" — the explicit runtime override in
// .gc/runtime/suspension-state.json still wins when present. Returns an error
// if the rig is not found in the config.
func SetRigSuspendedOnStart(cfg *config.City, name string, suspended bool) error {
	for i := range cfg.Rigs {
		if cfg.Rigs[i].Name == name {
			cfg.Rigs[i].SuspendedOnStart = suspended
			return nil
		}
	}
	return fmt.Errorf("%w: rig %q", ErrNotFound, name)
}

// AddOrUpdateAgentPatch adds or updates an agent patch in the config's
// [[patches.agent]] section. If a patch for the given agent already
// exists, fn is called on it. Otherwise a new patch is created.
func AddOrUpdateAgentPatch(cfg *config.City, name string, fn func(p *config.AgentPatch)) error {
	dir, base := config.ParseQualifiedName(name)
	// Match on the canonical target identity so an existing rig-keyed patch
	// (Rig set, Dir empty) is updated in place rather than shadowed by a new
	// Dir-keyed duplicate. Creation stays on the legacy Dir key, the shape the
	// suspend/resume path has always produced.
	for i := range cfg.Patches.Agents {
		if cfg.Patches.Agents[i].TargetQualifiedName() == name {
			fn(&cfg.Patches.Agents[i])
			return nil
		}
	}
	p := config.AgentPatch{Dir: dir, Name: base}
	fn(&p)
	cfg.Patches.Agents = append(cfg.Patches.Agents, p)
	return nil
}

// AddOrUpdateRigPatch adds or updates a rig patch in the config's
// [[patches.rigs]] section. If a patch for the given rig already exists,
// fn is called on it. Otherwise a new patch is created.
func AddOrUpdateRigPatch(cfg *config.City, name string, fn func(p *config.RigPatch)) error {
	for i := range cfg.Patches.Rigs {
		if cfg.Patches.Rigs[i].Name == name {
			fn(&cfg.Patches.Rigs[i])
			return nil
		}
	}
	p := config.RigPatch{Name: name}
	fn(&p)
	cfg.Patches.Rigs = append(cfg.Patches.Rigs, p)
	return nil
}

// SuspendAgent suspends an agent, using inline edit, agent.toml write,
// or [[patches.agent]] depending on provenance. Writes desired state
// to durable config (not ephemeral session metadata).
//
// Success means the reloaded composed config reports the agent suspended
// (and no other agent's suspension changed). When it does not, every file
// the attempt changed is restored and the error wraps [ErrShadowed].
func (e *Editor) SuspendAgent(name string) error {
	return e.setAgentSuspended(name, true)
}

// ResumeAgent resumes a suspended agent, mirroring [Editor.SuspendAgent].
func (e *Editor) ResumeAgent(name string) error {
	return e.setAgentSuspended(name, false)
}

// setAgentSuspended runs one agent suspension edit as a single critical
// section: load, mutate, write, reload the composed config, verify, and on
// any failure restore the files the attempt changed.
func (e *Editor) setAgentSuspended(name string, suspended bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	raw, err := e.loadForEdit()
	if err != nil {
		return fmt.Errorf("loading raw config: %w", err)
	}
	expanded, _, err := config.LoadWithIncludes(e.fs, e.tomlPath)
	if err != nil {
		return fmt.Errorf("loading expanded config: %w", err)
	}
	snapshot, err := e.snapshotAgentSuspensionFiles(expanded, name)
	if err != nil {
		return fmt.Errorf("agent %q: snapshotting config before suspension edit: %w", name, err)
	}

	err = mutateAgentSuspended(e.fs, e.tomlPath, raw, expanded, name, suspended)
	switch {
	case errors.Is(err, ErrUnmodified):
	case err != nil:
		if errors.Is(err, config.ErrSurgicalAgentEditUnsupported) && AgentOrigin(raw, expanded, name) == OriginDerived {
			err = fmt.Errorf("%w: %w", ErrShadowed, err)
		}
		return e.restoreAfterFailedEdit(snapshot, err)
	default:
		if err := e.validateForEdit(raw); err != nil {
			return e.restoreAfterFailedEdit(snapshot, err)
		}
		if err := e.write(raw); err != nil {
			return e.restoreAfterFailedEdit(snapshot, err)
		}
	}

	if err := e.verifyAgentSuspended(expanded, name, suspended); err != nil {
		return e.restoreAfterFailedEdit(snapshot, err)
	}
	return nil
}

// snapshotAgentSuspensionFiles snapshots every file a suspension edit of
// name can write: city.toml, .gc/site.toml (rig
// bindings are re-persisted by the city.toml writers), and the
// agents/<name>/agent.toml of any matching convention-discovered agent.
func (e *Editor) snapshotAgentSuspensionFiles(expanded *config.City, name string) (*config.EditSnapshot, error) {
	cityRoot := e.cityRoot()
	candidates := []string{e.tomlPath, config.SiteBindingPath(cityRoot)}
	for _, a := range expanded.Agents {
		if config.AgentMatchesIdentity(&a, name) && a.Dir == "" && a.BindingName == "" {
			candidates = append(candidates, filepath.Join(cityRoot, "agents", a.Name, "agent.toml"))
		}
	}
	seen := map[string]bool{}
	var paths []string
	for _, p := range candidates {
		// Snapshot the physical target: the writers resolve symlinks and
		// write there, and restoring onto the link would replace it.
		resolved, err := fsys.ResolveSymlinks(e.fs, p)
		if err != nil {
			return nil, fmt.Errorf("resolving %s: %w", p, err)
		}
		if !seen[resolved] {
			seen[resolved] = true
			paths = append(paths, resolved)
		}
	}
	return config.SnapshotFilesForEdit(e.fs, paths...)
}

// restoreAfterFailedEdit restores the snapshotted files and returns cause,
// joined with any restoration failure. It only reports a rollback when the
// restoration succeeded.
func (e *Editor) restoreAfterFailedEdit(snapshot *config.EditSnapshot, cause error) error {
	restored, err := snapshot.RestoreChanged(e.fs)
	if err != nil {
		return errors.Join(cause, fmt.Errorf("restoring config files after the failed edit also failed; inspect them by hand: %w", err))
	}
	if restored > 0 {
		return fmt.Errorf("%w (the attempted edit was rolled back)", cause)
	}
	return cause
}

// verifyAgentSuspended reloads the composed config and checks that the
// agent identified by name now has the requested suspension and that no
// other agent's suspension changed relative to before.
func (e *Editor) verifyAgentSuspended(before *config.City, name string, want bool) error {
	target, ok := findAgentByIdentity(before, name)
	if !ok {
		return nil
	}
	qualified := target.QualifiedName()
	after, _, err := config.LoadWithIncludes(e.fs, e.tomlPath)
	if err != nil {
		return fmt.Errorf("agent %q: reloading config after suspension edit: %w", qualified, err)
	}
	afterSuspended := agentSuspensionByName(after)
	got, ok := afterSuspended[qualified]
	if !ok {
		return fmt.Errorf("agent %q: missing from the composed config after the suspension edit", qualified)
	}
	if got != want {
		return fmt.Errorf("%w: agent %q: the edit set suspended = %t, but the composed config still reports suspended = %t; "+
			"a later layer overrides it (%s)",
			ErrShadowed, qualified, want, got, describeSuspensionDecision(after, qualified))
	}
	for other, was := range agentSuspensionByName(before) {
		if other == qualified {
			continue
		}
		if now, ok := afterSuspended[other]; ok && now != was {
			return fmt.Errorf("%w: agent %q: the suspension edit also changed agent %q (suspended %t -> %t)", ErrShadowed, qualified, other, was, now)
		}
	}
	return nil
}

// describeSuspensionDecision names the deciding suspension setter of the
// agent identified by qualified when the composed config attributes it to
// exactly one rig [[rigs.overrides]]/[[rigs.patches]] entry (including one an
// include fragment contributed), and otherwise states the source as unknown.
func describeSuspensionDecision(composed *config.City, qualified string) string {
	setter, ok, err := rigSuspensionSetter(composed, composed, qualified)
	switch {
	case err != nil:
		return fmt.Sprintf("deciding source unknown: %v", err)
	case ok:
		return fmt.Sprintf("decided by rig %q's [[rigs.%s]] entry for agent %q", setter.rig, setter.table, setter.agent)
	default:
		return "deciding source unknown: check include fragments, wildcard [[patches.agent]] entries, and [[rigs.overrides]]/[[rigs.patches]] of the agent's rig"
	}
}

// agentSuspensionByName maps each composed agent's qualified name to its
// suspension, keeping the first agent for a repeated name.
func agentSuspensionByName(cfg *config.City) map[string]bool {
	out := make(map[string]bool, len(cfg.Agents))
	for _, a := range cfg.Agents {
		qn := a.QualifiedName()
		if _, ok := out[qn]; !ok {
			out[qn] = a.Suspended
		}
	}
	return out
}

// mutateAgentSuspended is the shared dispatch for SuspendAgent and
// ResumeAgent. Branches on agent provenance:
//   - OriginInline (city.toml [[agent]]): surgically toggle the on-disk
//     suspended key so the generic EditExpanded writeback (a lossy
//     full-struct marshal) never runs.
//   - OriginDerived + convention-discovered (agents/<name>/): write
//     agents/<name>/agent.toml; also strip any legacy [[patches.agent]]
//     suspended override (in memory and, when unambiguous, surgically on
//     disk too) so it can't shadow the new value.
//   - OriginDerived + rig-stamped with a [[rigs.overrides]] or
//     [[rigs.patches]] entry that sets suspended: that rig setter decides
//     the composed value (rig setters apply after city patches), so set its
//     bool surgically in place.
//   - OriginDerived + pack-declared: surgically set suspended explicitly on
//     the existing exact dir-keyed [[patches.agent]] block, or append one
//     when none exists (an exact rig-keyed block is kept as it is and the
//     appended block applies after it). A block that cannot be located
//     unambiguously is refused rather than rewritten lossily.
//
// Returns [ErrUnmodified] whenever the on-disk city.toml was already
// written surgically (or the change lives entirely in agent.toml), so
// EditExpanded skips its own city.toml writeback.
func mutateAgentSuspended(fs fsys.FS, tomlPath string, raw, expanded *config.City, name string, suspended bool) error {
	cityRoot := filepath.Dir(tomlPath)
	switch AgentOrigin(raw, expanded, name) {
	case OriginInline:
		if err := config.WriteCityAgentSuspendedForEdit(fs, tomlPath, raw, name, suspended); err != nil {
			return err
		}
		return ErrUnmodified
	case OriginDerived:
		agent, ok, err := findLocalDiscoveredAgent(fs, expanded, cityRoot, name)
		if err != nil {
			return err
		}
		if ok {
			if err := WriteLocalDiscoveredAgentSuspended(fs, cityRoot, agent, suspended); err != nil {
				return err
			}
			// A pre-existing [[patches.agent]] suspended override would
			// silently shadow the agent.toml write (patch precedence).
			// Strip it here so the durable agent.toml value wins. Use
			// the discovered agent's full (Dir, Name) identity so we
			// only strip the matching patch, not a same-named entry
			// targeting a different rig.
			if StripAgentPatchSuspended(raw, agent.QualifiedName()) {
				// raw now reflects the stripped patch in memory. Also
				// strip it surgically on disk so EditExpanded's lossy
				// full-struct writeback (which drops every comment)
				// doesn't run for what is otherwise a no-op city.toml
				// change. Refuse instead of falling back to the lossy
				// writeback when the on-disk block can't be
				// unambiguously located -- silently accepting comment
				// loss here would defeat the point of the surgical edit.
				dir, base := config.ParseQualifiedName(agent.QualifiedName())
				if err := config.StripAgentPatchSuspendedForEdit(fs, tomlPath, raw, dir, base); err != nil {
					if !errors.Is(err, config.ErrSurgicalAgentEditUnsupported) {
						return err
					}
					return fmt.Errorf("agent %q: legacy [[patches.agent]] suspended override could not be surgically stripped: %w", name, err)
				}
			}
			return ErrUnmodified
		}
		setter, ok, err := rigSuspensionSetter(raw, expanded, name)
		if err != nil {
			return err
		}
		if ok {
			if err := config.SetRigAgentSuspendedForEdit(fs, tomlPath, raw, setter.rig, setter.table, setter.agent, suspended); err != nil {
				return err
			}
			return ErrUnmodified
		}
		qualified := name
		if agent, ok := findAgentByIdentity(expanded, name); ok {
			qualified = agent.QualifiedName()
		}
		dir, base := config.ParseQualifiedName(qualified)
		if hasAgentPatch(raw, qualified) {
			if err := config.SetAgentPatchSuspendedForEdit(fs, tomlPath, raw, dir, base, suspended); err != nil {
				return err
			}
			return ErrUnmodified
		}
		if err := config.AppendAgentPatchSuspendedForEdit(fs, tomlPath, raw, dir, base, suspended); err != nil {
			return err
		}
		return ErrUnmodified
	case OriginNotFound:
		return fmt.Errorf("%w: agent %q", ErrNotFound, name)
	}
	return fmt.Errorf("agent %q: unknown origin", name)
}

// rigAgentSetter names the rig-level [[rigs.overrides]] or [[rigs.patches]]
// entry that decides a pack-stamped agent's composed suspension.
type rigAgentSetter struct {
	rig   string
	table string
	agent string
}

// rigSuspensionSetter returns the rig setter that decides the suspension of
// the expanded agent identified by name, if any. Composition applies a
// rig's overrides, then its patches, after every city [[patches.agent]], and
// matches them on the agent's bare Name; the last entry that sets suspended
// therefore wins. Each entry reaches only the first agent the rig stamped
// with that bare name, so an agent that shares its bare name with an earlier
// binding in the same rig has no deciding rig setter. A rig is treated as the
// stamping rig when the agent's Dir equals the dir the rig's setters leave it
// with (the rig name unless a setter rewrites dir). It refuses, rather than
// guesses, when several rigs or several entries in the deciding table claim
// the agent.
func rigSuspensionSetter(raw, expanded *config.City, name string) (rigAgentSetter, bool, error) {
	agent, ok := findAgentByIdentity(expanded, name)
	if !ok || agent.Dir == "" || sharesBareNameWithEarlierBinding(expanded, agent) {
		return rigAgentSetter{}, false, nil
	}
	var found []rigAgentSetter
	for _, rig := range raw.Rigs {
		stampedDir := rig.Name
		decider := rigAgentSetter{}
		counts := map[string]int{}
		for _, group := range []struct {
			table   string
			entries []config.AgentOverride
		}{
			{config.RigSetterOverrides, rig.Overrides},
			{config.RigSetterPatches, rig.RigPatches},
		} {
			for _, ov := range group.entries {
				if ov.Agent != agent.Name {
					continue
				}
				if ov.Dir != nil {
					stampedDir = *ov.Dir
				}
				if ov.Suspended != nil {
					counts[group.table]++
					decider = rigAgentSetter{rig: rig.Name, table: group.table, agent: agent.Name}
				}
			}
		}
		if stampedDir != agent.Dir || decider.rig == "" {
			continue
		}
		if counts[decider.table] > 1 {
			return rigAgentSetter{}, false, fmt.Errorf("%w: agent %q: rig %q has %d [[rigs.%s]] entries setting suspended for %q; keep one and retry",
				config.ErrSurgicalAgentEditUnsupported, name, rig.Name, counts[decider.table], decider.table, agent.Name)
		}
		found = append(found, decider)
	}
	switch len(found) {
	case 0:
		return rigAgentSetter{}, false, nil
	case 1:
		return found[0], true, nil
	default:
		rigs := make([]string, 0, len(found))
		for _, f := range found {
			rigs = append(rigs, f.rig)
		}
		return rigAgentSetter{}, false, fmt.Errorf("%w: agent %q: rigs %s all set suspended for %q; the owning rig is ambiguous",
			config.ErrSurgicalAgentEditUnsupported, name, strings.Join(rigs, ", "), agent.Name)
	}
}

// sharesBareNameWithEarlierBinding reports whether an agent that an import
// binding stamped with agent's Dir and bare Name precedes agent in the
// composed order. A rig's [[rigs.overrides]]/[[rigs.patches]] entries reach
// only that earlier agent. Two agents in one rig share a bare name only under
// distinct bindings, so an inline or fragment-defined agent that happens to
// share the dir is not counted.
func sharesBareNameWithEarlierBinding(expanded *config.City, agent config.Agent) bool {
	qualified := agent.QualifiedName()
	for _, a := range expanded.Agents {
		if a.QualifiedName() == qualified {
			return false
		}
		if a.BindingName != "" && a.Name == agent.Name && a.Dir == agent.Dir {
			return true
		}
	}
	return false
}

// hasAgentPatch reports whether raw declares a dir-keyed [[patches.agent]]
// entry whose target is exactly the qualified agent identity: the only exact
// shape [config.SetAgentPatchSuspendedForEdit] can locate and edit in place.
// An exact patch keyed by rig = "<rig>" is not counted, so the edit leaves it
// as it is and appends a dir-keyed block after it, which composition applies
// later.
func hasAgentPatch(raw *config.City, qualified string) bool {
	for i := range raw.Patches.Agents {
		p := &raw.Patches.Agents[i]
		if p.Rig == "" && p.TargetQualifiedName() == qualified {
			return true
		}
	}
	return false
}

// findAgentByIdentity returns the first agent in cfg matching identity.
func findAgentByIdentity(cfg *config.City, identity string) (config.Agent, bool) {
	for _, a := range cfg.Agents {
		if config.AgentMatchesIdentity(&a, identity) {
			return a, true
		}
	}
	return config.Agent{}, false
}

func findLocalDiscoveredAgent(fs fsys.FS, expanded *config.City, cityRoot, name string) (config.Agent, bool, error) {
	cityRoot = filepath.Clean(cityRoot)
	for _, a := range expanded.Agents {
		if !config.AgentMatchesIdentity(&a, name) {
			continue
		}
		local, err := LocalDiscoveredAgent(fs, cityRoot, a)
		if err != nil {
			return config.Agent{}, false, err
		}
		if !local {
			continue
		}
		return a, true, nil
	}
	return config.Agent{}, false, nil
}

// LocalDiscoveredAgent reports whether an agent's durable configuration
// lives in agents/<name>/agent.toml. Such agents are scaffolded by the
// convention layout or created through the schema-2 API, and are not declared
// in either city.toml [[agent]] or the city's pack.toml [[agent]].
//
// Pack-declared [[agent]] entries that happen to point at a conventional
// prompt template are intentionally excluded — for those, [[patches.agent]]
// is the correct mutation surface, since pack.toml [[agent]] takes
// precedence over agent.toml during composition. The pack-declared check
// matches on the agent's full (Dir, Name) identity so that a city-scoped
// discovered agent and a pack rig-scoped agent that happen to share a
// bare Name remain distinct. The agent.toml marker is sufficient for
// city-scoped convention ownership even when the prompt template lives at a
// custom path. If the city's pack.toml exists but cannot be read or decoded,
// the error is returned instead of treating the pack declaration check as
// positive ownership evidence.
func LocalDiscoveredAgent(fs fsys.FS, cityRoot string, agent config.Agent) (bool, error) {
	if agent.BindingName != "" {
		return false, nil
	}
	// Convention discovery scans <cityRoot>/agents/<Name>/, which is
	// strictly city-scoped (Agent.Dir == ""). A rig-scoped agent that
	// happens to point its prompt_template at the city's agents/<name>/
	// prompt template is a different identity and must NOT be classified
	// as local-discovered — writing agent.toml there would corrupt the
	// city agent's durable state.
	if agent.Dir != "" {
		return false, nil
	}
	cityRoot = filepath.Clean(cityRoot)
	agentDir := filepath.Join(cityRoot, "agents", agent.Name)
	declared, err := agentDeclaredInCityPack(fs, cityRoot, agent.Dir, agent.Name)
	if err != nil {
		return false, err
	}
	if declared {
		return false, nil
	}
	if _, err := fs.Stat(filepath.Join(agentDir, "agent.toml")); err == nil {
		return true, nil
	} else if !os.IsNotExist(err) {
		return false, nil
	}
	switch filepath.Clean(agent.PromptTemplate) {
	case filepath.Join(agentDir, "prompt.template.md"),
		filepath.Join(agentDir, "prompt.md.tmpl"),
		filepath.Join(agentDir, "prompt.md"):
		// Conventional prompt layout — eligible unless explicitly declared.
	default:
		return false, nil
	}
	return true, nil
}

// agentDeclaredInCityPack reports whether (dir, name) appears as an
// explicit [[agent]] entry in <cityRoot>/pack.toml. Convention-discovered
// agents from agents/<name>/ are not [[agent]] entries and return false.
// Matching uses the full (Dir, Name) identity so that, for example, a
// rig-scoped pack agent (dir="rig", name="worker") does not shadow a
// city-scoped discovered agent of the same bare name.
func agentDeclaredInCityPack(fs fsys.FS, cityRoot, dir, name string) (bool, error) {
	packPath := filepath.Join(cityRoot, "pack.toml")
	data, err := fs.ReadFile(packPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("reading %s: %w", packPath, err)
	}
	var pc struct {
		Agents []struct {
			Dir  string `toml:"dir"`
			Name string `toml:"name"`
		} `toml:"agent"`
	}
	if _, err := toml.Decode(string(data), &pc); err != nil {
		return false, fmt.Errorf("parsing %s: %w", packPath, err)
	}
	for _, a := range pc.Agents {
		if a.Dir == dir && a.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// StripAgentPatchSuspended clears the Suspended override from any
// matching [[patches.agent]] entry so it can't shadow a durable
// agent.toml write. If a patch had only Suspended set (the shape produced
// by older suspend/resume code), the entire entry is dropped to avoid
// leaving an identity-only [[patches.agent]] block in city.toml.
// Returns true if any patch was modified.
func StripAgentPatchSuspended(cfg *config.City, name string) bool {
	modified := false
	kept := cfg.Patches.Agents[:0:0]
	for _, p := range cfg.Patches.Agents {
		if p.TargetQualifiedName() == name && p.Suspended != nil {
			p.Suspended = nil
			modified = true
			if isAgentPatchOnlyIdentity(p) {
				continue
			}
		}
		kept = append(kept, p)
	}
	if modified {
		cfg.Patches.Agents = kept
	}
	return modified
}

func stripAgentPatchUpdate(cfg *config.City, name string, patch AgentUpdate) bool {
	modified := false
	kept := cfg.Patches.Agents[:0:0]
	for _, p := range cfg.Patches.Agents {
		patchModified := false
		if p.TargetQualifiedName() == name {
			if patch.Provider != "" && p.Provider != nil {
				p.Provider = nil
				patchModified = true
			}
			if patch.Scope != "" && p.Scope != nil {
				p.Scope = nil
				patchModified = true
			}
			if patch.Suspended != nil && p.Suspended != nil {
				p.Suspended = nil
				patchModified = true
			}
		}
		if patchModified {
			modified = true
			if isAgentPatchOnlyIdentity(p) {
				continue
			}
		}
		kept = append(kept, p)
	}
	if modified {
		cfg.Patches.Agents = kept
	}
	return modified
}

func removeAgentPatch(cfg *config.City, name string) bool {
	modified := false
	kept := cfg.Patches.Agents[:0:0]
	for _, p := range cfg.Patches.Agents {
		if p.TargetQualifiedName() == name {
			modified = true
			continue
		}
		kept = append(kept, p)
	}
	if modified {
		cfg.Patches.Agents = kept
	}
	return modified
}

// isAgentPatchOnlyIdentity reports whether every field of p other than
// the targeting keys (Dir, Rig, Name) is the zero value — i.e., the patch
// carries no overrides. Reflection avoids drift as new fields are added to
// AgentPatch.
func isAgentPatchOnlyIdentity(p config.AgentPatch) bool {
	v := reflect.ValueOf(p)
	t := v.Type()
	for i := 0; i < v.NumField(); i++ {
		switch t.Field(i).Name {
		case "Dir", "Rig", "Name":
			continue
		}
		if !v.Field(i).IsZero() {
			return false
		}
	}
	return true
}

// resolveAgentTomlTarget resolves a convention agent.toml path through any
// symlink so atomic rewrites land on the checked-in target instead of replacing
// the link entry. A non-symlink path is returned cleaned; a missing or dangling
// link resolves to its would-be target so a suspend can still create it.
func resolveAgentTomlTarget(fs fsys.FS, agentTomlPath, name string) (string, error) {
	target, err := fsys.ResolveSymlinks(fs, agentTomlPath)
	if err != nil {
		return "", fmt.Errorf("resolving agents/%s/agent.toml: %w", name, err)
	}
	return target, nil
}

// removeAgentTomlConvention clears the durable agent.toml convention content.
// When agent.toml is a symlink into a checked-in target, the resolved target is
// removed so the durable content is cleared at its real location; the operator's
// link is intentionally left in place (edits act on the target, not the link).
// A now-dangling link is treated as "no durable config" by every reader and is
// rewritten through on the next suspend. Missing files are not an error.
func removeAgentTomlConvention(fs fsys.FS, agentTomlPath, name string) error {
	target, err := resolveAgentTomlTarget(fs, agentTomlPath, name)
	if err != nil {
		return err
	}
	if err := fs.Remove(target); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("removing agents/%s/agent.toml: %w", name, err)
	}
	return nil
}

// WriteLocalDiscoveredAgentSuspended writes the suspended state to
// agents/<name>/agent.toml using an atomic temp-file rename. When
// suspended is false and the file would become empty (no other fields),
// the durable content is cleared instead.
//
// Decoding into map[string]any (rather than a typed struct) preserves
// any user-set fields the caller didn't ask about. TOML comments and
// key ordering are not preserved — that is a limitation of the
// underlying decode/encode round trip, not this helper.
//
// Writes and removals resolve a symlinked agent.toml to its checked-in target
// first, so a linked config is updated/cleared at the target rather than having
// the link replaced by a regular file (the ga-lurp5d symlink-clobber class).
func WriteLocalDiscoveredAgentSuspended(fs fsys.FS, cityRoot string, agent config.Agent, suspended bool) error {
	agentTomlPath := filepath.Join(cityRoot, "agents", agent.Name, "agent.toml")

	values := make(map[string]any)
	data, err := fs.ReadFile(agentTomlPath)
	switch {
	case err == nil:
		if len(bytes.TrimSpace(data)) > 0 {
			if _, decodeErr := toml.Decode(string(data), &values); decodeErr != nil {
				return fmt.Errorf("reading agents/%s/agent.toml: %w", agent.Name, decodeErr)
			}
		}
	case os.IsNotExist(err):
		// Start from an empty config; suspend=true may create the file.
	default:
		return fmt.Errorf("reading agents/%s/agent.toml: %w", agent.Name, err)
	}

	if suspended {
		values["suspended"] = true
	} else {
		delete(values, "suspended")
	}

	if len(values) == 0 {
		return removeAgentTomlConvention(fs, agentTomlPath, agent.Name)
	}

	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(values); err != nil {
		return fmt.Errorf("encoding agents/%s/agent.toml: %w", agent.Name, err)
	}
	writePath, err := resolveAgentTomlTarget(fs, agentTomlPath, agent.Name)
	if err != nil {
		return err
	}
	if err := fsys.WriteFileAtomic(fs, writePath, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("writing agents/%s/agent.toml: %w", agent.Name, err)
	}
	return nil
}

func removeLocalDiscoveredAgentConfig(fs fsys.FS, cityRoot string, agent config.Agent) error {
	agentDir, err := LocalDiscoveredAgentDir(cityRoot, agent.Name)
	if err != nil {
		return err
	}
	if err := fsys.RemoveAll(fs, agentDir); err != nil {
		return fmt.Errorf("removing agents/%s: %w", agent.Name, err)
	}
	return nil
}

// SuspendRig suspends a rig by recording an explicit "suspended"
// preference in the runtime state file (.gc/runtime/suspension-state.json).
// The rig must exist in the config. The legacy `suspended` field in
// city.toml is no longer touched — `gc doctor` warns about it
// separately.
func (e *Editor) SuspendRig(name string) error {
	if err := e.requireRig(name); err != nil {
		return err
	}
	cityPath := filepath.Dir(e.tomlPath)
	t := true
	return suspensionstate.SetRigSuspended(e.fs, cityPath, name, &t)
}

// ResumeRig records an explicit "resumed" preference in the runtime
// state file. The explicit-resume override sticks across city restarts
// even when the rig declares suspended_on_start = true, so users don't
// have to edit city.toml to keep a committed-default rig running.
func (e *Editor) ResumeRig(name string) error {
	if err := e.requireRig(name); err != nil {
		return err
	}
	cityPath := filepath.Dir(e.tomlPath)
	f := false
	return suspensionstate.SetRigSuspended(e.fs, cityPath, name, &f)
}

// requireRig checks, under the Editor's lock, that the config declares a rig
// named name. SuspendRig and ResumeRig write the runtime state file only after
// it returns: that write can wait on the suspension fence while a controller
// stops a scope's store, and the wait must not hold up every other Editor
// mutation. A caller that serializes its mutations above the Editor (the
// controller API's publication lock) still holds them up for that wait; the
// stall is accepted because the fence holder never waits on such a lock, so it
// ends when the store stop does. The state write orders itself
// (suspensionstate.Update).
func (e *Editor) requireRig(name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	cfg, err := e.loadForEdit()
	if err != nil {
		return err
	}
	if !rigDeclared(cfg, name) {
		return fmt.Errorf("%w: rig %q", ErrNotFound, name)
	}
	return nil
}

// SuspendCity records an explicit "suspended" preference for the city
// in .gc/runtime/suspension-state.json. The legacy `[workspace] suspended`
// field in city.toml is no longer touched.
func (e *Editor) SuspendCity() error {
	cityPath := filepath.Dir(e.tomlPath)
	t := true
	return suspensionstate.SetCitySuspended(e.fs, cityPath, &t)
}

// ResumeCity records an explicit "resumed" preference in the runtime
// state file. The explicit-resume override sticks across city restarts
// even when [workspace] declares suspended_on_start = true.
func (e *Editor) ResumeCity() error {
	cityPath := filepath.Dir(e.tomlPath)
	f := false
	return suspensionstate.SetCitySuspended(e.fs, cityPath, &f)
}

// rigDeclared reports whether a rig with the given name exists in cfg.
func rigDeclared(cfg *config.City, name string) bool {
	for i := range cfg.Rigs {
		if cfg.Rigs[i].Name == name {
			return true
		}
	}
	return false
}

// CreateAgent adds a new city-local convention agent. Returns an error if an
// agent with the same qualified name already exists.
func (e *Editor) CreateAgent(a config.Agent) error {
	return e.EditExpanded(func(raw, expanded *config.City) error {
		qn := a.QualifiedName()
		for _, existing := range expanded.Agents {
			if existing.QualifiedName() == qn {
				return fmt.Errorf("%w: agent %q", ErrAlreadyExists, qn)
			}
		}

		cityRoot := filepath.Dir(e.tomlPath)
		schema2Pack, err := HasSchema2RootPack(e.fs, cityRoot)
		if err != nil {
			return err
		}
		if !schema2Pack {
			raw.Agents = append(raw.Agents, a)
			return nil
		}

		if err := WriteLocalDiscoveredAgentConfig(e.fs, cityRoot, a); err != nil {
			return err
		}
		return ErrUnmodified
	})
}

// HasSchema2RootPack reports whether cityRoot contains a root pack.toml with
// [pack].schema set to 2 or later.
func HasSchema2RootPack(fs fsys.FS, cityRoot string) (bool, error) {
	data, err := fs.ReadFile(filepath.Join(cityRoot, "pack.toml"))
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("reading pack.toml: %w", err)
	}

	var header struct {
		Pack struct {
			Schema int `toml:"schema"`
		} `toml:"pack"`
	}
	if _, err := toml.Decode(string(data), &header); err != nil {
		return false, fmt.Errorf("parsing pack.toml: %w", err)
	}
	return header.Pack.Schema >= 2, nil
}

// WriteLocalDiscoveredAgentConfig writes the supported durable config for a
// city-local convention agent under agents/<name>/agent.toml. The scaffold's
// directory name is the agent identity; the file intentionally persists only
// description, scope, provider, and suspended. Richer config.Agent fields must
// come from pack config or [[patches.agent]] so the scaffold writer cannot
// silently become a partial full-agent serializer. It returns ErrValidation
// when agent.Dir is set; rig-scoped agents must also come from pack config or
// [[patches.agent]].
func WriteLocalDiscoveredAgentConfig(fs fsys.FS, cityRoot string, agent config.Agent) error {
	if err := validateLocalDiscoveredAgent(agent); err != nil {
		return err
	}
	if unsupported := unsupportedLocalDiscoveredAgentFields(agent); len(unsupported) > 0 {
		return fmt.Errorf("%w: schema-2 convention agent config only persists description, scope, provider, and suspended; unsupported fields: %s", ErrValidation, strings.Join(unsupported, ", "))
	}

	agentDir, agentDirExisted, err := EnsureLocalDiscoveredAgentDir(fs, cityRoot, agent.Name)
	if err != nil {
		return err
	}
	cleanupFreshScaffold := func(err error) error {
		if agentDirExisted {
			return err
		}
		if removeErr := fsys.RemoveAll(fs, agentDir); removeErr != nil {
			return errors.Join(err, fmt.Errorf("removing fresh agents/%s scaffold: %w", agent.Name, removeErr))
		}
		return err
	}

	values := make(map[string]any)
	if agent.Description != "" {
		values["description"] = agent.Description
	}
	if agent.Scope != "" {
		values["scope"] = agent.Scope
	}
	if agent.Provider != "" {
		values["provider"] = agent.Provider
	}
	if agent.Suspended {
		values["suspended"] = true
	}

	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(values); err != nil {
		return cleanupFreshScaffold(fmt.Errorf("encoding agents/%s/agent.toml: %w", agent.Name, err))
	}
	writePath, err := resolveAgentTomlTarget(fs, filepath.Join(agentDir, "agent.toml"), agent.Name)
	if err != nil {
		return cleanupFreshScaffold(err)
	}
	if err := fsys.WriteFileAtomic(fs, writePath, buf.Bytes(), 0o644); err != nil {
		return cleanupFreshScaffold(fmt.Errorf("writing agents/%s/agent.toml: %w", agent.Name, err))
	}
	return nil
}

// EnsureLocalDiscoveredAgentDir creates the agents/<name> scaffold directory
// without following a symlink at the agents root or final agent directory.
// It returns whether the final agent directory existed before the call.
func EnsureLocalDiscoveredAgentDir(fs fsys.FS, cityRoot, name string) (string, bool, error) {
	agentsDir := filepath.Join(cityRoot, "agents")
	if _, err := ensureExistingDirectoryIsNotSymlink(fs, agentsDir, "agents"); err != nil {
		return "", false, err
	}

	agentDir, err := LocalDiscoveredAgentDir(cityRoot, name)
	if err != nil {
		return "", false, err
	}
	agentDirExisted, err := ensureExistingDirectoryIsNotSymlink(fs, agentDir, filepath.Join("agents", name))
	if err != nil {
		return "", false, err
	}
	if err := fs.MkdirAll(agentDir, 0o755); err != nil {
		return "", false, fmt.Errorf("creating agents/%s: %w", name, err)
	}
	return agentDir, agentDirExisted, nil
}

func ensureExistingDirectoryIsNotSymlink(fs fsys.FS, path, label string) (bool, error) {
	info, err := fs.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("checking %s: %w", label, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("%w: %s must be a real directory, not a symlink", ErrValidation, label)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%w: %s must be a directory", ErrValidation, label)
	}
	return true, nil
}

func writeLocalDiscoveredAgentUpdate(fs fsys.FS, cityRoot string, agent config.Agent, patch AgentUpdate) error {
	if err := validateLocalDiscoveredAgent(agent); err != nil {
		return err
	}

	agentTomlPath := filepath.Join(cityRoot, "agents", agent.Name, "agent.toml")
	values := make(map[string]any)
	data, err := fs.ReadFile(agentTomlPath)
	switch {
	case err == nil:
		if len(bytes.TrimSpace(data)) > 0 {
			if _, decodeErr := toml.Decode(string(data), &values); decodeErr != nil {
				return fmt.Errorf("reading agents/%s/agent.toml: %w", agent.Name, decodeErr)
			}
		}
	case os.IsNotExist(err):
	default:
		return fmt.Errorf("reading agents/%s/agent.toml: %w", agent.Name, err)
	}

	if patch.Provider != "" {
		values["provider"] = patch.Provider
	}
	if patch.Scope != "" {
		values["scope"] = patch.Scope
	}
	if patch.Suspended != nil {
		values["suspended"] = *patch.Suspended
	}

	// An empty merged convention config means there is no durable agent.toml
	// content to preserve; the prompt scaffold still defines the agent.
	if len(values) == 0 {
		return removeAgentTomlConvention(fs, agentTomlPath, agent.Name)
	}

	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(values); err != nil {
		return fmt.Errorf("encoding agents/%s/agent.toml: %w", agent.Name, err)
	}
	writePath, err := resolveAgentTomlTarget(fs, agentTomlPath, agent.Name)
	if err != nil {
		return err
	}
	if err := fsys.WriteFileAtomic(fs, writePath, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("writing agents/%s/agent.toml: %w", agent.Name, err)
	}
	return nil
}

func validateLocalDiscoveredAgent(agent config.Agent) error {
	if agent.Dir != "" || agent.Scope == "rig" {
		return fmt.Errorf("%w: schema-2 convention agents are city-scoped; create rig-scoped agents in pack config or use [[patches.agent]]", ErrValidation)
	}
	if err := config.ValidateAgents([]config.Agent{agent}); err != nil {
		return fmt.Errorf("%w: agent: %w", ErrValidation, err)
	}
	return nil
}

func unsupportedLocalDiscoveredAgentFields(agent config.Agent) []string {
	allowed := map[string]bool{
		"Name":        true,
		"Description": true,
		"Scope":       true,
		"Provider":    true,
		"Suspended":   true,
	}
	v := reflect.ValueOf(agent)
	t := v.Type()
	var unsupported []string
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if allowed[field.Name] {
			continue
		}
		if strings.Split(field.Tag.Get("toml"), ",")[0] == "-" {
			continue
		}
		if !v.Field(i).IsZero() {
			unsupported = append(unsupported, field.Name)
		}
	}
	return unsupported
}

// LocalDiscoveredAgentDir returns the agents/<name> scaffold directory for a
// city-local convention agent. It returns ErrValidation if name would resolve
// outside the city's agents directory.
func LocalDiscoveredAgentDir(cityRoot, name string) (string, error) {
	agentsDir := filepath.Join(cityRoot, "agents")
	agentDir := filepath.Join(agentsDir, name)
	rel, err := filepath.Rel(agentsDir, agentDir)
	if err != nil {
		return "", fmt.Errorf("resolving agents/%s: %w", name, err)
	}
	if rel == "." || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: agent name %q resolves outside agents directory", ErrValidation, name)
	}
	return agentDir, nil
}

// AgentUpdate holds optional fields for a partial agent update.
type AgentUpdate struct {
	Provider  string
	Scope     string
	Suspended *bool
}

func (e *Editor) loadExpandedForEdit() (*config.City, *config.City, error) {
	raw, err := e.loadForEdit()
	if err != nil {
		return nil, nil, fmt.Errorf("loading raw config: %w", err)
	}
	expanded, err := e.loadExpanded()
	if err != nil {
		return nil, nil, err
	}
	return raw, expanded, nil
}

func (e *Editor) commitLocalDiscoveredAgentMutation(cityRoot string, agent config.Agent, mutateLocal func() error, commit func() error) error {
	agentDir, err := LocalDiscoveredAgentDir(cityRoot, agent.Name)
	if err != nil {
		return err
	}
	snapshot, err := fsys.SnapshotTree(e.fs, agentDir)
	if err != nil {
		return err
	}
	if err := mutateLocal(); err != nil {
		if restoreErr := snapshot.Restore(e.fs); restoreErr != nil {
			return fmt.Errorf("updating agents/%s: %w", agent.Name, errors.Join(err, fmt.Errorf("restoring agents/%s: %w", agent.Name, restoreErr)))
		}
		return err
	}
	if commit == nil {
		return nil
	}
	if err := commit(); err != nil {
		if restoreErr := snapshot.Restore(e.fs); restoreErr != nil {
			return fmt.Errorf("writing config after updating agents/%s: %w", agent.Name, errors.Join(err, fmt.Errorf("restoring agents/%s: %w", agent.Name, restoreErr)))
		}
		return err
	}
	return nil
}

func (e *Editor) commitLocalDiscoveredAgentUpdate(cityRoot string, agent config.Agent, mutateLocal func() error, raw *config.City) error {
	return e.commitLocalDiscoveredAgentMutation(cityRoot, agent, mutateLocal, func() error {
		return e.write(raw)
	})
}

// UpdateAgent partially updates an existing agent. It loads raw and expanded
// config for provenance detection; pack-derived agents return a clear error.
func (e *Editor) UpdateAgent(name string, patch AgentUpdate) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	raw, expanded, err := e.loadExpandedForEdit()
	if err != nil {
		return err
	}

	cityRoot := filepath.Dir(e.tomlPath)
	switch AgentOrigin(raw, expanded, name) {
	case OriginDerived:
		agent, ok, err := findLocalDiscoveredAgent(e.fs, expanded, cityRoot, name)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: agent %q cannot be updated directly (use patches)", ErrPackDerived, name)
		}
		updated := agent
		applyAgentUpdate(&updated, patch)
		if err := validateLocalDiscoveredAgent(updated); err != nil {
			return err
		}
		if err := config.ValidateAgentPermissions(&config.City{Workspace: expanded.Workspace, AgentDefaults: expanded.AgentDefaults, Providers: expanded.Providers, Agents: []config.Agent{updated}}); err != nil {
			return fmt.Errorf("%w: %w", ErrValidation, err)
		}
		if !stripAgentPatchUpdate(raw, agent.QualifiedName(), patch) {
			return writeLocalDiscoveredAgentUpdate(e.fs, cityRoot, updated, patch)
		}
		if err := e.validateForEdit(raw); err != nil {
			return err
		}
		return e.commitLocalDiscoveredAgentUpdate(cityRoot, agent, func() error {
			return writeLocalDiscoveredAgentUpdate(e.fs, cityRoot, updated, patch)
		}, raw)
	case OriginNotFound:
		return fmt.Errorf("%w: agent %q", ErrNotFound, name)
	}
	for i := range raw.Agents {
		if config.AgentMatchesIdentity(&raw.Agents[i], name) {
			applyAgentUpdate(&raw.Agents[i], patch)
			if err := e.validateForEdit(raw); err != nil {
				return err
			}
			return e.write(raw)
		}
	}
	return fmt.Errorf("%w: agent %q", ErrNotFound, name)
}

func applyAgentUpdate(agent *config.Agent, patch AgentUpdate) {
	if patch.Provider != "" {
		agent.Provider = patch.Provider
	}
	if patch.Scope != "" {
		agent.Scope = patch.Scope
	}
	if patch.Suspended != nil {
		agent.Suspended = *patch.Suspended
	}
}

// DeleteAgent removes an inline agent from the config.
// Returns an error if the agent is not found.
func (e *Editor) DeleteAgent(name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	raw, expanded, err := e.loadExpandedForEdit()
	if err != nil {
		return err
	}

	cityRoot := filepath.Dir(e.tomlPath)
	switch AgentOrigin(raw, expanded, name) {
	case OriginDerived:
		agent, ok, err := findLocalDiscoveredAgent(e.fs, expanded, cityRoot, name)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: agent %q cannot be deleted (use patches to override)", ErrPackDerived, name)
		}
		if !removeAgentPatch(raw, agent.QualifiedName()) {
			return e.commitLocalDiscoveredAgentMutation(cityRoot, agent, func() error {
				return removeLocalDiscoveredAgentConfig(e.fs, cityRoot, agent)
			}, nil)
		}
		if err := e.validateForEdit(raw); err != nil {
			return err
		}
		return e.commitLocalDiscoveredAgentUpdate(cityRoot, agent, func() error {
			return removeLocalDiscoveredAgentConfig(e.fs, cityRoot, agent)
		}, raw)
	case OriginNotFound:
		return fmt.Errorf("%w: agent %q", ErrNotFound, name)
	}
	for i := range raw.Agents {
		if config.AgentMatchesIdentity(&raw.Agents[i], name) {
			raw.Agents = append(raw.Agents[:i], raw.Agents[i+1:]...)
			if err := e.validateForEdit(raw); err != nil {
				return err
			}
			return e.write(raw)
		}
	}
	return fmt.Errorf("%w: agent %q", ErrNotFound, name)
}

// RigUpdate holds optional fields for a partial rig update. Pointer fields
// distinguish "not set" from "set to zero value" to avoid the PATCH
// zero-value trap (e.g., omitting suspended must not reset it to false).
//
// Suspended is a back-compat alias: when set, it writes the rig's
// SuspendedOnStart (the committable "default at city start" flag), not
// the legacy `suspended` field that has been demoted to a parse-only
// doctor target. New callers should prefer SuspendedOnStart for clarity.
type RigUpdate struct {
	Path             string
	Prefix           string
	DefaultBranch    string
	Suspended        *bool
	SuspendedOnStart *bool
}

// UpdateRig partially updates an existing rig. Only non-nil/non-empty
// fields are applied. Returns an error if the rig is not found.
//
// patch.Suspended is a back-compat alias: it writes the rig's
// SuspendedOnStart (the committable default), not the legacy
// `suspended` field. patch.SuspendedOnStart, when set, takes
// precedence over patch.Suspended for the same target.
func (e *Editor) UpdateRig(name string, patch RigUpdate) error {
	return e.Edit(func(cfg *config.City) error {
		for i := range cfg.Rigs {
			if cfg.Rigs[i].Name == name {
				if patch.Path != "" {
					cfg.Rigs[i].Path = patch.Path
				}
				if patch.Prefix != "" {
					cfg.Rigs[i].Prefix = patch.Prefix
				}
				if patch.DefaultBranch != "" {
					cfg.Rigs[i].DefaultBranch = patch.DefaultBranch
				}
				switch {
				case patch.SuspendedOnStart != nil:
					cfg.Rigs[i].SuspendedOnStart = *patch.SuspendedOnStart
				case patch.Suspended != nil:
					cfg.Rigs[i].SuspendedOnStart = *patch.Suspended
				}
				return nil
			}
		}
		return fmt.Errorf("%w: rig %q", ErrNotFound, name)
	})
}

// DeleteRig removes a rig and all its scoped agents from the config.
// Returns an error if the rig is not found.
func (e *Editor) DeleteRig(name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	cfg, err := e.loadForEdit()
	if err != nil {
		return err
	}

	found := false
	for i := range cfg.Rigs {
		if cfg.Rigs[i].Name == name {
			cfg.Rigs = append(cfg.Rigs[:i], cfg.Rigs[i+1:]...)
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("%w: rig %q", ErrNotFound, name)
	}
	// Remove rig-scoped agents.
	var kept []config.Agent
	for _, a := range cfg.Agents {
		if a.Dir != name {
			kept = append(kept, a)
		}
	}
	cfg.Agents = kept

	if err := e.validateForEdit(cfg); err != nil {
		return err
	}

	return e.writeRemovingRigs(cfg, name)
}

// ProviderUpdate holds optional fields for a partial provider update.
// Pointer fields distinguish "not set" from "set to zero value."
//
// Base uses **string so callers can distinguish four cases:
//   - nil              → no-op (don't touch Base)
//   - &(*string)(nil)  → clear Base declaration (remove the TOML key)
//   - &(&"")           → set explicit empty (standalone opt-out)
//   - &(&"<name>")     → set concrete value
type ProviderUpdate struct {
	DisplayName        *string
	Base               **string
	Command            *string
	ACPCommand         *string
	Args               []string // nil = not set, non-nil = replace
	ACPArgs            []string // nil = not set, non-nil = replace
	ArgsAppend         []string // nil = not set, non-nil = replace
	PromptMode         *string
	PromptFlag         *string
	ReadyDelayMs       *int
	Env                map[string]string // nil = not set, non-nil = additive merge
	OptionsSchemaMerge *string
	OptionsSchema      []config.ProviderOption // nil = not set, non-nil = replace
	OptionDefaults     map[string]string       // nil = not set, non-nil = additive merge
}

// CreateProvider adds a new city-level provider to the config.
// Returns an error if a provider with the same name already exists.
func (e *Editor) CreateProvider(name string, spec config.ProviderSpec) error {
	return e.Edit(func(cfg *config.City) error {
		if cfg.Providers == nil {
			cfg.Providers = make(map[string]config.ProviderSpec)
		}
		if _, exists := cfg.Providers[name]; exists {
			return fmt.Errorf("%w: provider %q", ErrAlreadyExists, name)
		}
		cfg.Providers[name] = spec
		return nil
	})
}

// mergeStringMapInto additively merges src into dst, lazily allocating dst
// when it is nil. Keys present in src overwrite those in dst; an empty src
// leaves dst unchanged. It returns the (possibly newly allocated) destination
// so callers can assign it back onto the target field.
func mergeStringMapInto(dst, src map[string]string) map[string]string {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]string, len(src))
	}
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// UpdateProvider partially updates an existing city-level provider.
// Returns an error if the provider is not found in the raw config
// (builtin-only providers cannot be updated directly — use patches).
func (e *Editor) UpdateProvider(name string, patch ProviderUpdate) error {
	return e.Edit(func(cfg *config.City) error {
		if cfg.Providers == nil {
			return fmt.Errorf("%w: provider %q", ErrNotFound, name)
		}
		spec, ok := cfg.Providers[name]
		if !ok {
			return fmt.Errorf("%w: provider %q", ErrNotFound, name)
		}
		if patch.DisplayName != nil {
			spec.DisplayName = *patch.DisplayName
		}
		if patch.Base != nil {
			// Outer non-nil: patch touches Base. Inner may be nil (clear
			// to absent/inherit) or a pointer to a string ("" opt-out
			// or concrete).
			spec.Base = *patch.Base
		}
		if patch.Command != nil {
			spec.Command = *patch.Command
		}
		if patch.ACPCommand != nil {
			spec.ACPCommand = *patch.ACPCommand
		}
		if patch.Args != nil {
			spec.Args = make([]string, len(patch.Args))
			copy(spec.Args, patch.Args)
		}
		if patch.ACPArgs != nil {
			spec.ACPArgs = make([]string, len(patch.ACPArgs))
			copy(spec.ACPArgs, patch.ACPArgs)
		}
		if patch.ArgsAppend != nil {
			spec.ArgsAppend = make([]string, len(patch.ArgsAppend))
			copy(spec.ArgsAppend, patch.ArgsAppend)
		}
		if patch.PromptMode != nil {
			spec.PromptMode = *patch.PromptMode
		}
		if patch.PromptFlag != nil {
			spec.PromptFlag = *patch.PromptFlag
		}
		if patch.ReadyDelayMs != nil {
			spec.ReadyDelayMs = *patch.ReadyDelayMs
		}
		spec.Env = mergeStringMapInto(spec.Env, patch.Env)
		if patch.OptionsSchemaMerge != nil {
			spec.OptionsSchemaMerge = *patch.OptionsSchemaMerge
		}
		if patch.OptionsSchema != nil {
			spec.OptionsSchema = append([]config.ProviderOption(nil), patch.OptionsSchema...)
		}
		spec.OptionDefaults = mergeStringMapInto(spec.OptionDefaults, patch.OptionDefaults)
		cfg.Providers[name] = spec
		return nil
	})
}

// DeleteProvider removes a city-level provider from the config.
// Returns an error if the provider is not found.
func (e *Editor) DeleteProvider(name string) error {
	return e.Edit(func(cfg *config.City) error {
		if cfg.Providers == nil {
			return fmt.Errorf("%w: provider %q", ErrNotFound, name)
		}
		if _, ok := cfg.Providers[name]; !ok {
			return fmt.Errorf("%w: provider %q", ErrNotFound, name)
		}
		delete(cfg.Providers, name)
		return nil
	})
}

// --- Patch resource mutations ---

// SetAgentPatch creates or replaces an agent patch in [[patches.agent]].
func (e *Editor) SetAgentPatch(patch config.AgentPatch) error {
	return e.Edit(func(cfg *config.City) error {
		if err := patch.Validate(); err != nil {
			return err
		}
		target := patch.TargetQualifiedName()
		for i := range cfg.Patches.Agents {
			if cfg.Patches.Agents[i].TargetQualifiedName() == target {
				cfg.Patches.Agents[i] = patch
				return nil
			}
		}
		cfg.Patches.Agents = append(cfg.Patches.Agents, patch)
		return nil
	})
}

// DeleteAgentPatch removes an agent patch from [[patches.agent]]. The name is
// the patch's qualified target identity ("name", "rig/name", or "*/name"), the
// same form SetAgentPatch and the HTTP API resolve patches by.
func (e *Editor) DeleteAgentPatch(name string) error {
	return e.Edit(func(cfg *config.City) error {
		for i := range cfg.Patches.Agents {
			if cfg.Patches.Agents[i].TargetQualifiedName() == name {
				cfg.Patches.Agents = append(cfg.Patches.Agents[:i], cfg.Patches.Agents[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("%w: agent patch %q", ErrNotFound, name)
	})
}

// SetRigPatch creates or replaces a rig patch in [[patches.rigs]].
func (e *Editor) SetRigPatch(patch config.RigPatch) error {
	return e.Edit(func(cfg *config.City) error {
		if patch.Name == "" {
			return fmt.Errorf("rig patch: name is required")
		}
		for i := range cfg.Patches.Rigs {
			if cfg.Patches.Rigs[i].Name == patch.Name {
				cfg.Patches.Rigs[i] = patch
				return nil
			}
		}
		cfg.Patches.Rigs = append(cfg.Patches.Rigs, patch)
		return nil
	})
}

// DeleteRigPatch removes a rig patch from [[patches.rigs]].
func (e *Editor) DeleteRigPatch(name string) error {
	return e.Edit(func(cfg *config.City) error {
		for i := range cfg.Patches.Rigs {
			if cfg.Patches.Rigs[i].Name == name {
				cfg.Patches.Rigs = append(cfg.Patches.Rigs[:i], cfg.Patches.Rigs[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("%w: rig patch %q", ErrNotFound, name)
	})
}

// SetProviderPatch creates or replaces a provider patch in [[patches.providers]].
func (e *Editor) SetProviderPatch(patch config.ProviderPatch) error {
	return e.Edit(func(cfg *config.City) error {
		if patch.Name == "" {
			return fmt.Errorf("provider patch: name is required")
		}
		for i := range cfg.Patches.Providers {
			if cfg.Patches.Providers[i].Name == patch.Name {
				cfg.Patches.Providers[i] = patch
				return nil
			}
		}
		cfg.Patches.Providers = append(cfg.Patches.Providers, patch)
		return nil
	})
}

// DeleteProviderPatch removes a provider patch from [[patches.providers]].
func (e *Editor) DeleteProviderPatch(name string) error {
	return e.Edit(func(cfg *config.City) error {
		for i := range cfg.Patches.Providers {
			if cfg.Patches.Providers[i].Name == name {
				cfg.Patches.Providers = append(cfg.Patches.Providers[:i], cfg.Patches.Providers[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("%w: provider patch %q", ErrNotFound, name)
	})
}

// SetOrderOverride creates or replaces an order override in
// [orders.overrides]. Matches by name and rig.
func (e *Editor) SetOrderOverride(ov config.OrderOverride) error {
	return e.setOrderOverride(ov, false)
}

// MergeOrderOverride creates or updates an order override in
// [orders.overrides], preserving existing fields when the incoming
// override leaves them unset. Matches by name and rig.
func (e *Editor) MergeOrderOverride(ov config.OrderOverride) error {
	return e.setOrderOverride(ov, true)
}

func (e *Editor) setOrderOverride(ov config.OrderOverride, merge bool) error {
	return e.Edit(func(cfg *config.City) error {
		if ov.Name == "" {
			return fmt.Errorf("order override: name is required")
		}
		normalizeOrderOverrideForWrite(&ov)
		for i := range cfg.Orders.Overrides {
			if cfg.Orders.Overrides[i].Name == ov.Name && cfg.Orders.Overrides[i].Rig == ov.Rig {
				if merge {
					mergeOrderOverride(&cfg.Orders.Overrides[i], ov)
				} else {
					cfg.Orders.Overrides[i] = ov
				}
				return nil
			}
		}
		cfg.Orders.Overrides = append(cfg.Orders.Overrides, ov)
		return nil
	})
}

func normalizeOrderOverrideForWrite(ov *config.OrderOverride) {
	if ov == nil {
		return
	}
	if ov.Trigger == nil {
		ov.Trigger = ov.Gate
	}
	ov.Gate = nil
}

func mergeOrderOverride(dst *config.OrderOverride, src config.OrderOverride) {
	if dst == nil {
		return
	}
	if src.Enabled != nil {
		dst.Enabled = src.Enabled
	}
	if src.Trigger != nil {
		dst.Trigger = src.Trigger
	}
	if src.Interval != nil {
		dst.Interval = src.Interval
	}
	if src.Schedule != nil {
		dst.Schedule = src.Schedule
	}
	if src.Check != nil {
		dst.Check = src.Check
	}
	if src.On != nil {
		dst.On = src.On
	}
	if src.Pool != nil {
		dst.Pool = src.Pool
	}
	if src.Timeout != nil {
		dst.Timeout = src.Timeout
	}
	if src.CheckTimeout != nil {
		dst.CheckTimeout = src.CheckTimeout
	}
	if src.Idempotent != nil {
		dst.Idempotent = src.Idempotent
	}
	if len(src.Env) > 0 {
		if dst.Env == nil {
			dst.Env = make(map[string]string, len(src.Env))
		}
		for k, v := range src.Env {
			dst.Env[k] = v
		}
	}
}

// DeleteOrderOverride removes an order override by name and rig.
func (e *Editor) DeleteOrderOverride(name, rig string) error {
	return e.Edit(func(cfg *config.City) error {
		for i := range cfg.Orders.Overrides {
			if cfg.Orders.Overrides[i].Name == name && cfg.Orders.Overrides[i].Rig == rig {
				cfg.Orders.Overrides = append(cfg.Orders.Overrides[:i], cfg.Orders.Overrides[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("%w: order override %q", ErrNotFound, name)
	})
}

// validateProviders checks that every city-level provider is authorable:
// either it declares a Command directly, or it has a Base set (in which
// case Command can be inherited via the chain walk). A provider with
// neither a Command nor a Base is rejected.
//
// Base presence is presence-aware (*string): any non-nil pointer counts
// as "base declared" — including the explicit-empty opt-out `base = ""`.
// The chain walker later resolves whether the declared base actually
// produces a Command; that's a load-time concern, not a CRUD one.
func validateProviders(providers map[string]config.ProviderSpec) error {
	for name, spec := range providers {
		if spec.Command != "" {
			continue
		}
		if spec.Base != nil {
			continue
		}
		return fmt.Errorf("provider %q: command is required (or set base to inherit)", name)
	}
	if err := config.ValidateCustomProviderOptions(providers); err != nil {
		return err
	}
	return nil
}

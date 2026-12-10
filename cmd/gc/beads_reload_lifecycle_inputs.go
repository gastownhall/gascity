package main

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/config"
)

// Decision names for the changed-revision reload gate, recorded in the
// beads_lifecycle trace operation.
const (
	beadsLifecycleDecisionUnchanged  = "unchanged"
	beadsLifecycleDecisionChanged    = "changed"
	beadsLifecycleDecisionUnrecorded = "unrecorded"
)

// beadsLifecycleRigInputs is the projection of one [[rigs]] entry the beads
// lifecycle acts on: its scope path, its bead ID prefix, its Dolt endpoint
// overrides, its federation guard, and its suspension defaults. Rig fields the
// lifecycle never reads (agent overrides, formula layers, sling defaults, ...)
// are deliberately absent; TestBeadsLifecycleRigInputsClassifyEveryRigField
// fails the build when a new rig field is left unclassified.
type beadsLifecycleRigInputs struct {
	Name        string
	Path        string // normalized scope root; "" preserved (skips scope init)
	Prefix      string
	EffectivePr string
	Suspended   bool
	SuspendedOn bool
	Federation  string
	Namespace   string
	DoltHost    string
	DoltPort    string
	// BeadsProxiedIdleTimeout is the authored override with nil and ""
	// normalized equal. ProxiedIdleTimeout is the effective per-scope value
	// (city value, rig override, or environment override, resolved).
	BeadsProxiedIdleTimeout string
	ProxiedIdleTimeout      config.ProxiedIdleTimeout
}

// beadsLifecycleInputs is the resolved input set of one beads lifecycle run:
// everything startBeadsLifecycleResolvingCityDatabase reads to decide what it
// does — the config sections that steer provider start, per-scope init+hooks,
// normalization, and route generation, plus the externally resolved values
// (provider selection, workspace bd pin, suspension view) that are not part of
// the candidate config. A reload whose projection equals the retained inputs
// of the last successful run skips the lifecycle (#8848: the restart runs on
// the reconciler tick ahead of session reconcile and delays drain-ack stops).
type beadsLifecycleInputs struct {
	Workspace config.Workspace
	Beads     config.BeadsConfig
	Dolt      config.DoltConfig
	Storage   config.StorageConfig
	Rigs      []beadsLifecycleRigInputs

	HQPrefix string

	Provider string
	Backend  string
	BdBinary string

	ProxiedIdleTimeout config.ProxiedIdleTimeout

	CitySuspended     bool
	SuspendedRigPaths []string
	SuspensionEpoch   time.Time
}

// beadsReloadLifecycleRecords holds, per normalized city path, the lifecycle
// inputs of the last beads lifecycle whose effects are known to be in place.
// Boot clears and re-records it around its run; a reload clears it before
// running and records only after its candidate is published, so a failed or
// superseded reload leaves it absent. Process-local, like bootCityStores: a
// restarted controller re-establishes the record at boot.
var beadsReloadLifecycleRecords sync.Map // string → beadsLifecycleInputs

// beadsReloadLifecycleRecordFor returns the retained inputs for cityPath, if
// a fully successful boot or published reload lifecycle recorded any.
func beadsReloadLifecycleRecordFor(cityPath string) (beadsLifecycleInputs, bool) {
	v, ok := beadsReloadLifecycleRecords.Load(filepath.Clean(cityPath))
	if !ok {
		return beadsLifecycleInputs{}, false
	}
	return v.(beadsLifecycleInputs), true
}

// recordBeadsReloadLifecycleInputs retains in as the inputs of the lifecycle
// that just ran for cityPath.
func recordBeadsReloadLifecycleInputs(cityPath string, in beadsLifecycleInputs) {
	beadsReloadLifecycleRecords.Store(filepath.Clean(cityPath), in)
}

// clearBeadsReloadLifecycleRecord drops the retained inputs for cityPath: the
// next changed-revision reload re-runs the lifecycle.
func clearBeadsReloadLifecycleRecord(cityPath string) {
	beadsReloadLifecycleRecords.Delete(filepath.Clean(cityPath))
}

// captureBeadsLifecycleInputs resolves the lifecycle inputs of cfg for
// cityPath. It reuses the lifecycle's own read-only resolvers — provider
// selection, the workspace bd pin, the suspension view, the per-scope proxied
// idle timeout — and never invokes providers, credential commands, or service
// probes. Reference-typed config values are deep-copied with nil and empty
// normalized equal, so a later in-place mutation of the source config cannot
// change what was captured and equivalent spellings compare equal.
func captureBeadsLifecycleInputs(cityPath string, cfg *config.City) (beadsLifecycleInputs, error) {
	if cfg == nil {
		return beadsLifecycleInputs{}, fmt.Errorf("beads lifecycle inputs: no config")
	}
	pin, err := workspacePinnedBdBinaryOptional(cityPath)
	if err != nil {
		return beadsLifecycleInputs{}, fmt.Errorf("resolve workspace bd pin: %w", err)
	}
	cityIdle, err := proxiedIdleTimeoutForScope(cfg, cityPath, cityPath, nil)
	if err != nil {
		return beadsLifecycleInputs{}, fmt.Errorf("resolve city proxied idle timeout: %w", err)
	}
	suspension := suspendedBeadsScopes(cityPath, cfg)
	in := beadsLifecycleInputs{
		Workspace:          deepCopyConfigValue(reflect.ValueOf(cfg.Workspace)).Interface().(config.Workspace),
		Beads:              deepCopyConfigValue(reflect.ValueOf(cfg.Beads)).Interface().(config.BeadsConfig),
		Dolt:               deepCopyConfigValue(reflect.ValueOf(cfg.Dolt)).Interface().(config.DoltConfig),
		Storage:            deepCopyConfigValue(reflect.ValueOf(cfg.EffectiveStorage())).Interface().(config.StorageConfig),
		HQPrefix:           config.EffectiveHQPrefix(cfg),
		Provider:           beadsProvider(cityPath),
		Backend:            beadsBackend(cityPath),
		BdBinary:           pin,
		ProxiedIdleTimeout: cityIdle,
		CitySuspended:      suspension.City(),
		SuspendedRigPaths:  suspension.suspendedRigPaths(),
		SuspensionEpoch:    suspension.suspensionEpoch(),
		Rigs:               make([]beadsLifecycleRigInputs, 0, len(cfg.Rigs)),
	}
	for i := range cfg.Rigs {
		rig := &cfg.Rigs[i]
		ri := beadsLifecycleRigInputs{
			Name:        rig.Name,
			Path:        normalizeBeadsLifecycleScopePath(cityPath, rig.Path),
			Prefix:      rig.Prefix,
			EffectivePr: rig.EffectivePrefix(),
			Suspended:   rig.Suspended,
			SuspendedOn: rig.SuspendedOnStart,
			Federation:  rig.Federation,
			Namespace:   rig.Namespace,
			DoltHost:    rig.DoltHost,
			DoltPort:    rig.DoltPort,
		}
		if rig.BeadsProxiedIdleTimeout != nil {
			ri.BeadsProxiedIdleTimeout = strings.TrimSpace(*rig.BeadsProxiedIdleTimeout)
		}
		if ri.Path != "" {
			idle, err := proxiedIdleTimeoutForScope(cfg, cityPath, rig.Path, nil)
			if err != nil {
				return beadsLifecycleInputs{}, fmt.Errorf("resolve rig %q proxied idle timeout: %w", rig.Name, err)
			}
			ri.ProxiedIdleTimeout = idle
		}
		in.Rigs = append(in.Rigs, ri)
	}
	return in, nil
}

// beadsLifecycleInputsEqual reports whether two captures describe the same
// lifecycle inputs. Both sides are deep-copied at capture with nil and empty
// normalized equal, so reflect.DeepEqual is sound.
func beadsLifecycleInputsEqual(a, b beadsLifecycleInputs) bool {
	return reflect.DeepEqual(a, b)
}

// normalizeBeadsLifecycleScopePath resolves a configured scope path the way
// the suspension view does: empty stays empty (the scope skips initialization),
// a relative path resolves against the city, and the result is normalized for
// comparison.
func normalizeBeadsLifecycleScopePath(cityPath, path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(cityPath, path)
	}
	return normalizePathForCompare(path)
}

// checkBeadsReloadLifecycleGuards runs the validations a skipped lifecycle
// must still run: the boot binding check for bd-contract cities, and the
// ownership and canonical-compat drift validations the lifecycle itself runs
// first. It never mutates scope state — the attaching
// ensureFreshRigProviderOwnership pass is deliberately not here, so a skip
// repairs no drift.
func checkBeadsReloadLifecycleGuards(cityPath string, cfg *config.City, rec cityStoreRecord) error {
	if cityUsesBdStoreContract(cityPath) {
		if err := checkReloadCityStore(cityPath, rec); err != nil {
			return err
		}
	}
	if err := validateProviderScopeOwnership(cityPath, cfg); err != nil {
		return err
	}
	return validateCanonicalCompatDoltDrift(cityPath, cfg)
}

// retainBeadsReloadLifecycleInputs re-records the candidate inputs after a
// reload published them, but only when re-resolving the external inputs still
// yields what the decision compared: an input that changed while the reload
// was preparing publication must not be recorded as one successful snapshot.
func retainBeadsReloadLifecycleInputs(cityPath string, cfg *config.City, candidate beadsLifecycleInputs) {
	fresh, err := captureBeadsLifecycleInputs(cityPath, cfg)
	if err != nil || !beadsLifecycleInputsEqual(fresh, candidate) {
		clearBeadsReloadLifecycleRecord(cityPath)
		return
	}
	recordBeadsReloadLifecycleInputs(cityPath, fresh)
}

// deepCopyConfigValue returns a deep copy of v with nil and empty maps and
// slices normalized to nil. It exists so the retained lifecycle snapshot is
// immune to in-place mutation of the config it was captured from, and so
// equivalent spellings (an absent table and an empty one) compare equal.
// Structs with unexported fields are kept as-is: config sections are plain
// data, and a value that cannot be copied interiorly is still safe to compare.
func deepCopyConfigValue(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		out := reflect.New(v.Type().Elem())
		out.Elem().Set(deepCopyConfigValue(v.Elem()))
		return out
	case reflect.Slice:
		if v.IsNil() || v.Len() == 0 {
			return reflect.Zero(v.Type())
		}
		out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := 0; i < v.Len(); i++ {
			out.Index(i).Set(deepCopyConfigValue(v.Index(i)))
		}
		return out
	case reflect.Map:
		if v.IsNil() || v.Len() == 0 {
			return reflect.Zero(v.Type())
		}
		out := reflect.MakeMap(v.Type())
		iter := v.MapRange()
		for iter.Next() {
			out.SetMapIndex(iter.Key(), deepCopyConfigValue(iter.Value()))
		}
		return out
	case reflect.Struct:
		out := reflect.New(v.Type()).Elem()
		for i := 0; i < v.NumField(); i++ {
			if !out.Field(i).CanSet() {
				return v
			}
			out.Field(i).Set(deepCopyConfigValue(v.Field(i)))
		}
		return out
	default:
		return v
	}
}

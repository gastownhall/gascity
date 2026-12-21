package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
)

func providerManagedDoltStatePath(cityPath string) string {
	return filepath.Join(cityPath, ".gc", "runtime", "packs", "dolt", "dolt-provider-state.json")
}

func readDoltRuntimeStateFile(path string) (doltRuntimeState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return doltRuntimeState{}, err
	}
	var state doltRuntimeState
	if err := json.Unmarshal(data, &state); err != nil {
		return doltRuntimeState{}, err
	}
	return state, nil
}

func writeDoltRuntimeStateFile(path string, state doltRuntimeState) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fsys.WriteFileAtomic(fsys.OSFS{}, path, data, 0o644)
}

func removeDoltRuntimeStateFile(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func readPublishedDoltRuntimeStateHint(cityPath string) (doltRuntimeState, bool, error) {
	owned, err := managedDoltLifecycleOwned(cityPath)
	if err != nil {
		return doltRuntimeState{}, false, fmt.Errorf("determine managed dolt ownership for published hint: %w", err)
	}
	if !owned {
		return doltRuntimeState{}, false, nil
	}
	hint, err := readDoltRuntimeStateFile(managedDoltStatePath(cityPath))
	if err == nil {
		return hint, true, nil
	}
	if os.IsNotExist(err) {
		return doltRuntimeState{}, false, nil
	}
	return doltRuntimeState{}, false, fmt.Errorf("read published dolt runtime state hint: %w", err)
}

// managedDoltLifecycleOwned classifies who runs the Dolt server behind
// cityPath's store: true when gc's managed lifecycle does, false when bd, a
// storage binding or another store (a .beads redirect) does. It is a
// classification, not an eligibility check, and it answers quietly so the
// inspect and teardown callers can ask it freely. Whether a scope may start or
// recover a managed server at all (a city.toml at the path, no redirect) is
// admitManagedDoltStart's question, and only the paths that create a server ask
// it. Do not add city-shape conditions here.
func managedDoltLifecycleOwned(cityPath string) (bool, error) {
	// A scope whose .beads redirects to another store owns no managed Dolt. This
	// answers quietly so inspection paths stay quiet; the missing-city.toml case
	// and the loud refusal live in admitManagedDoltStart, which gates
	// the paths that would start or recover a server.
	if managedDoltRedirectRefusal(cityPath) != nil {
		return false, nil
	}
	// The journal alone is not the classification. A city migrated in place by
	// `gc beads city migrate-proxied`, or cloned from a proxied one, carries bd's
	// proxied binding and no journal record at all — the migration deliberately
	// writes none — and answering "gc-managed" for it made the controller fork a
	// `bd ping` for the city and every rig on every reconcile tick, plus an
	// uncooled stop+ping recover for any scope whose ping failed, none of which
	// happens to a freshly journaled proxied city. Every other ownership gate on
	// this path already uses the full classification.
	providerOwned, err := cityScopeProviderOwned(cityPath)
	if err != nil {
		return false, fmt.Errorf("classify city provider scope ownership: %w", err)
	}
	if providerOwned {
		return false, nil
	}
	if cityUsesBdStoreContract(cityPath) {
		if cityUsesDoltliteBeadsBackend(cityPath) {
			return false, nil
		}
		completeBinding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(cityPath))
		if err != nil {
			return false, err
		}
		if completeBinding {
			return false, nil
		}
		// Same reason, one shape further out: a bd-owned direct-external city
		// names its server in bd's legacy binding keys rather than in the
		// opaque storage binding. Answering "gc-managed" for it starts gc's own
		// Dolt over the city's empty `.beads/dolt` on the first `gc start`,
		// which is the store every later command then reads.
		bdOwnedDirect, err := scopeIsBdOwnedDirectExternal(cityPath, cityPath)
		if err != nil {
			return false, err
		}
		if bdOwnedDirect {
			return false, nil
		}
		// A city whose metadata gc cannot read is not a city gc owns a Dolt
		// runtime for, and the refusal has to reach the operator rather than
		// being answered as "not owned".
		if _, _, err := contract.LoadMetadataState(fsys.OSFS{}, scopeMetadataJSONPath(cityPath)); err != nil {
			return false, err
		}
		_, _, ok, invalid := resolveConfiguredCityDoltTarget(cityPath)
		if invalid {
			return false, fmt.Errorf("invalid canonical city endpoint state")
		}
		return !ok, nil
	}

	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("load city config for managed dolt ownership: %w", err)
	}
	if cfg == nil {
		return false, nil
	}
	resolveRigPaths(cityPath, cfg.Rigs)
	cityState, err := syncDesiredCityDoltConfigState(cityPath, cfg.Dolt, config.EffectiveHQPrefix(cfg))
	if err != nil {
		return false, err
	}
	if cityState.EndpointOrigin != contract.EndpointOriginManagedCity {
		return false, nil
	}
	for _, rig := range cfg.Rigs {
		if !rigUsesManagedBdStoreContract(cityPath, rig) {
			continue
		}
		rigState, err := syncDesiredRigDoltConfigState(cityPath, rig, cityState)
		if err != nil {
			return false, err
		}
		if rigState.EndpointOrigin == contract.EndpointOriginInheritedCity {
			return true, nil
		}
	}
	return false, nil
}

func syncManagedDoltPortMirrors(cityPath string) error {
	cfg, prov, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		removeDoltPortFile(cityPath)
		return nil
	}
	emitLoadCityConfigWarnings(io.Discard, prov)
	return syncConfiguredDoltPortFiles(cityPath, cfg.Dolt, config.EffectiveHQPrefix(cfg), cfg.Rigs, io.Discard)
}

func publishManagedDoltRuntimeState(cityPath string) error {
	owned, err := managedDoltLifecycleOwned(cityPath)
	if err != nil {
		return err
	}
	if !owned {
		return nil
	}
	providerStatePath := providerManagedDoltStatePath(cityPath)
	state, readErr := readDoltRuntimeStateFile(providerStatePath)
	if readErr != nil && !os.IsNotExist(readErr) {
		return fmt.Errorf("read provider dolt runtime state: %w", readErr)
	}
	publishedHintFound := false
	if readErr != nil || !validDoltRuntimeState(state, cityPath) {
		// Provider state is missing or stale. Attempt recovery by inspecting
		// the actual running dolt process. This handles the case where dolt
		// was restarted (new PID) but the provider state file was not yet
		// updated, or where a crash left the provider state file absent.
		layout, layoutErr := resolveManagedDoltRuntimeLayout(cityPath)
		if layoutErr != nil {
			return fmt.Errorf("resolve managed dolt runtime layout: %w", layoutErr)
		}
		repaired, ok := repairedManagedDoltRuntimeState(cityPath, layout, state)
		if !ok {
			// The repair path needs a port hint. When the provider state is
			// missing, or exists but points at a dead/stale port, the published
			// runtime state is the only managed-local hint source.
			hint, found, hintErr := readPublishedDoltRuntimeStateHint(cityPath)
			if hintErr != nil {
				return hintErr
			}
			if found {
				state = hint
				publishedHintFound = true
				repaired, ok = repairedManagedDoltRuntimeState(cityPath, layout, state)
			}
		}
		if !ok {
			if readErr != nil {
				if !publishedHintFound {
					return fmt.Errorf("recover missing provider dolt runtime state: no published dolt runtime state hint")
				}
				return fmt.Errorf("recover missing provider dolt runtime state: no live managed dolt found for published port hint %d", state.Port)
			}
			return fmt.Errorf("invalid managed dolt runtime state")
		}
		// Repair the provider state file so future calls see a consistent view.
		if err := writeDoltRuntimeStateFile(providerStatePath, repaired); err != nil {
			return fmt.Errorf("repair provider dolt runtime state: %w", err)
		}
		state = repaired
	}

	return publishManagedDoltRuntimeStateFromState(cityPath, state)
}

func publishManagedDoltRuntimeStateFromState(cityPath string, state doltRuntimeState) error {
	if err := writeDoltRuntimeStateFile(managedDoltStatePath(cityPath), state); err != nil {
		return fmt.Errorf("write published dolt runtime state: %w", err)
	}
	if err := syncManagedDoltPortMirrors(cityPath); err != nil {
		return fmt.Errorf("sync managed dolt port mirrors: %w", err)
	}
	return nil
}

func clearManagedDoltRuntimeState(cityPath string) error {
	if err := removeDoltRuntimeStateFile(managedDoltStatePath(cityPath)); err != nil {
		return fmt.Errorf("remove published dolt runtime state: %w", err)
	}
	if err := syncManagedDoltPortMirrors(cityPath); err != nil {
		return fmt.Errorf("sync managed dolt port mirrors: %w", err)
	}
	return nil
}

// clearManagedDoltRuntimeStateUnlessBound clears the published managed-Dolt
// runtime state, except for a city bound to a storage binding gc does not
// serve: that city has no managed Dolt runtime to describe, and the published
// state is not gc's to clear.
func clearManagedDoltRuntimeStateUnlessBound(cityPath string) error {
	if cityUsesBdStoreContract(cityPath) {
		completeBinding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(cityPath))
		if err != nil {
			return err
		}
		if completeBinding {
			return nil
		}
	}
	return clearManagedDoltRuntimeState(cityPath)
}

func publishManagedDoltRuntimeStateIfOwned(cityPath string) error {
	_, err := publishManagedDoltRuntimeStateIfOwnedResult(cityPath)
	return err
}

func publishManagedDoltRuntimeStateIfOwnedResult(cityPath string) (bool, error) {
	owned, err := managedDoltLifecycleOwned(cityPath)
	if err != nil {
		return false, err
	}
	if !owned {
		return false, nil
	}
	if err := publishManagedDoltRuntimeState(cityPath); err != nil {
		return false, err
	}
	return true, nil
}

func publishManagedDoltRuntimeStateIfOwnedResultFromState(cityPath string, state doltRuntimeState) (bool, error) {
	owned, err := managedDoltLifecycleOwned(cityPath)
	if err != nil {
		return false, err
	}
	if !owned {
		return false, nil
	}
	if err := publishManagedDoltRuntimeStateFromState(cityPath, state); err != nil {
		return false, err
	}
	return true, nil
}

func clearManagedDoltRuntimeStateIfOwned(cityPath string) error {
	owned, err := managedDoltLifecycleOwned(cityPath)
	if err != nil {
		return err
	}
	if !owned {
		return nil
	}
	return clearManagedDoltRuntimeState(cityPath)
}

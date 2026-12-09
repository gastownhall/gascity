package beads

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gastownhall/gascity/internal/fsys"
)

// The native stand-down marker is how a separate process (gc doctor) learns
// that the running controller stood a scope's native store down: the latch
// itself lives in the controller's memory. The controller rewrites the marker
// whenever its set of stood-down scopes changes and removes it when the set is
// empty. A marker whose PID is no longer alive is stale: a restarted controller
// re-evaluates native eligibility from scratch.

// NativeStandDownMarker is the on-disk record of a controller's stand-downs.
type NativeStandDownMarker struct {
	PID        int               `json:"pid"`
	WrittenAt  time.Time         `json:"written_at"`
	StandDowns []NativeStandDown `json:"stand_downs"`
	// Bindings names the scopes among StandDowns that a storage binding's
	// engine serves. They have no bd CLI fallback: every operation on the
	// classes they serve refuses until the controller process restarts.
	Bindings []string `json:"bindings,omitempty"`
}

// NativeStandDownMarkerPath is the marker file for a city, under the hidden
// runtime root (.gc/runtime) that config watchers ignore.
func NativeStandDownMarkerPath(cityPath string) string {
	return filepath.Join(cityPath, ".gc", "runtime", "beads-native-standdown.json")
}

// WriteNativeStandDownMarker records standDowns for cityPath on behalf of pid,
// bindings naming those served by a storage binding's engine, or removes the
// marker when standDowns is empty.
func WriteNativeStandDownMarker(cityPath string, pid int, standDowns []NativeStandDown, bindings []string) error {
	path := NativeStandDownMarkerPath(cityPath)
	if len(standDowns) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove native stand-down marker: %w", err)
		}
		return nil
	}
	data, err := json.MarshalIndent(NativeStandDownMarker{
		PID:        pid,
		WrittenAt:  time.Now().UTC(),
		StandDowns: standDowns,
		Bindings:   bindings,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode native stand-down marker: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create runtime dir for native stand-down marker: %w", err)
	}
	if err := fsys.WriteFileAtomic(fsys.OSFS{}, path, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("write native stand-down marker: %w", err)
	}
	return nil
}

// ReadNativeStandDownMarker reads cityPath's marker. ok is false, with a nil
// error, when there is none.
func ReadNativeStandDownMarker(cityPath string) (marker NativeStandDownMarker, ok bool, err error) {
	data, err := os.ReadFile(NativeStandDownMarkerPath(cityPath))
	if errors.Is(err, os.ErrNotExist) {
		return NativeStandDownMarker{}, false, nil
	}
	if err != nil {
		return NativeStandDownMarker{}, false, fmt.Errorf("read native stand-down marker: %w", err)
	}
	if err := json.Unmarshal(data, &marker); err != nil {
		return NativeStandDownMarker{}, false, fmt.Errorf("decode native stand-down marker: %w", err)
	}
	return marker, true, nil
}

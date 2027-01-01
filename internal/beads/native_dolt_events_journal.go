package beads

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	beadslib "github.com/steveyegge/beads"
	"gopkg.in/yaml.v3"

	"github.com/gastownhall/gascity/internal/execenv"
)

// openNativeDoltStorage opens the best-available library storage for beadsDir
// and applies the workspace's events-journal activation to it, as bd's own
// store factories do (beads internal/eventsjournal.ActivateStore). The library
// open leaves the journal off on every store it returns, so without this gc's
// native writes are missing from a journal the workspace asked for while
// every bd CLI write to the same database is in it.
//
// Activation is per store instance and applied once, at open: a long-lived
// handle keeps journaling its own writes as it opened. Whether the handle can
// be TAILED also follows the scope's later answer; see
// NativeDoltStore.EventsJournalActive. A workspace that enables the journal
// on a backend that cannot record it fails the open, closing the store, rather
// than returning a handle whose writes would silently go unrecorded.
func openNativeDoltStorage(ctx context.Context, beadsDir string) (beadslib.Storage, error) {
	return openNativeDoltStorageWithJournalLookup(ctx, beadsDir, nativeEventsJournalEnabledFor)
}

// openNativeDoltStorageWithJournalLookup is openNativeDoltStorage with the
// events-journal activation read through journalEnabled: the bare
// nativeEventsJournalEnabledFor inside a projection window, and
// ambientEventsJournalEnabledFor for an open that runs outside one
// (openLibraryExtensionStorage).
func openNativeDoltStorageWithJournalLookup(ctx context.Context, beadsDir string, journalEnabled func(beadsDir string) bool) (beadslib.Storage, error) {
	storage, err := nativeDoltOpenBestAvailable(ctx, beadsDir)
	if err != nil || storage == nil || !journalEnabled(beadsDir) {
		return storage, err
	}
	configurer, ok := storage.(interface{ SetEventsJournalEnabled(bool) })
	if !ok {
		_ = storage.Close()
		return nil, fmt.Errorf("%s enables the events journal, but its storage backend does not support it", beadsDir)
	}
	configurer.SetEventsJournalEnabled(true)
	nativeEventsJournalActivations.record(storage, beadsDir)
	return storage, nil
}

// nativeEventsJournalEnabledFor resolves activation with bd's precedence
// (beads internal/eventsjournal.EnabledFor): a parseable BD_EVENTS_JOURNAL,
// then the target workspace's own config.yaml, then off. An unreadable file
// or an unparseable value falls through to the next source, as it does in bd.
//
// It reads BD_EVENTS_JOURNAL bare, as the open it serves sees the environment:
// its caller is inside the open's projection window. A caller outside any
// window uses ambientEventsJournalEnabledFor.
func nativeEventsJournalEnabledFor(beadsDir string) bool {
	return eventsJournalEnabledFor(beadsDir, os.LookupEnv)
}

// ambientEventsJournalEnabledFor is nativeEventsJournalEnabledFor for a caller
// outside any open window. It reads BD_EVENTS_JOURNAL through execenv.LookupEnv,
// as AmbientNativeDoltOpenEnv reads its keys: a proxied native open withholds
// the whole BD_ namespace for its window, and a bare read that landed inside one
// would resolve the scope's config alone. The read never waits for the open.
func ambientEventsJournalEnabledFor(beadsDir string) bool {
	return eventsJournalEnabledFor(beadsDir, execenv.LookupEnv)
}

// eventsJournalEnabledFor is the resolution both share, with the environment
// read through lookupEnv.
func eventsJournalEnabledFor(beadsDir string, lookupEnv func(key string) (string, bool)) bool {
	if enabled, ok := parseNativeJournalBool(lookupEnv("BD_EVENTS_JOURNAL")); ok {
		return enabled
	}
	data, err := os.ReadFile(filepath.Join(beadsDir, "config.yaml"))
	if err != nil {
		return false
	}
	var root map[string]any
	if yaml.Unmarshal(data, &root) != nil || root["events-journal"] == nil {
		return false
	}
	enabled, _ := parseNativeJournalBool(fmt.Sprint(root["events-journal"]), true)
	return enabled
}

// parseNativeJournalBool accepts what bd's parser does: strconv.ParseBool plus
// the YAML 1.1 spellings yes/no/on/off, in any case.
func parseNativeJournalBool(raw string, present bool) (enabled, ok bool) {
	if !present {
		return false, false
	}
	value := strings.TrimSpace(raw)
	if parsed, err := strconv.ParseBool(value); err == nil {
		return parsed, true
	}
	switch strings.ToLower(value) {
	case "yes", "on":
		return true, true
	case "no", "off":
		return false, true
	}
	return false, false
}

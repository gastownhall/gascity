package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/storeref"
)

// A rig with no bead store at all — registered, but with nothing initialized
// in its directory (a rig an earlier gc added to a Beads Cloud city without a
// project of its own, or one that reached city.toml by hand) — is still a leg
// of every session census, and every read of it fails. The pool-create
// decision refuses while any leg cannot be read, because session aliases and
// runtime names are one city-wide namespace and an unread leg could hold a
// colliding row. So that one rig used to stop every new pool session in the
// city.
//
// A rig leg whose scope provably has no store holds no row of any kind: there
// is nothing on disk for bd, the in-process store, or any other gc process to
// read or write through that scope. Leaving it out of the proof therefore
// loses no identifier, whatever namespace a row there could have used. So the
// create decision (the planning gate, hasCompleteSessionSnapshotForCreate, and
// the locked re-census, freshPoolAvailabilityInfos) excuses such a leg — and
// only such a leg: one the resolver plans as PolicyPartialDegrade, whose rig
// scope has none of a store's files, on a provider whose store lives in the
// scope. The rig's own templates still hold, and the gap is logged. Every
// other failed leg — a sessions binding or city work store (PolicyFatal), or a
// rig whose store exists but cannot be read right now — still refuses every
// create, as before. No other consumer of the census changes: it still sees
// the failed leg as a hard error.

// storelessRigScopeMarkers are the files a rig scope's store keeps in its
// directory. The scope provably has no store only when none of them exists.
var storelessRigScopeMarkers = []string{
	".beads/metadata.json",
	".beads/redirect",
	".beads/http_target.json",
	".beads/config.yaml",
	".beads/dolt",
	".beads/embeddeddolt",
	".beads/beads.db",
	".gc/beads.json",
}

// rigScopeProvablyStoreless reports whether the rig named rigName has no bead
// store at all: its directory and its .beads are real directories, .beads
// holds none of a store's files, its provider keeps
// a store in that directory (not an exec provider's external service or a file
// provider's shared file), and it inherits no storage binding from the city.
// A city `bd connect`ed to a hosted project is not a storage binding here: its
// target lives beside its metadata, and a bare rig of it has no store
// (internal/beads libraryExtensionBackend), so its rigs qualify. Any doubt — an unknown rig, a file this cannot stat, a binding it
// cannot read — answers false.
func rigScopeProvablyStoreless(cityPath string, cfg *config.City, rigName string) bool {
	rigName = strings.TrimSpace(rigName)
	if cfg == nil || rigName == "" {
		return false
	}
	var rigPath string
	for _, r := range cfg.Rigs {
		if r.Name == rigName {
			rigPath = strings.TrimSpace(r.Path)
			break
		}
	}
	if rigPath == "" {
		return false
	}
	root := resolveStoreScopeRoot(cityPath, rigPath)
	// The rig's directory and its .beads must both be there, as real
	// directories: gc rig add always writes .beads (routes.jsonl, .env), so a
	// missing one is a path that is not mounted, or a rig that never went
	// through gc rig add, and either may hide a store.
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return false
	}
	if info, err := os.Lstat(filepath.Join(root, ".beads")); err != nil || !info.IsDir() {
		return false
	}
	// The store's own files first: a few stats answer every rig that has a
	// store, which is nearly every rig, before the provider's city.toml peek
	// (a whole-file TOML decode) is paid. The conditions are ANDed, so the
	// order changes no answer.
	for _, rel := range storelessRigScopeMarkers {
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			return false
		}
	}
	if provider := strings.TrimSpace(rawBeadsProviderForScope(root, cityPath)); provider == "file" || strings.HasPrefix(provider, "exec:") {
		return false
	}
	if bound, err := scopeMetadataCarriesStorageFields(resolveStoreScopeRoot(cityPath, cityPath)); err != nil || bound {
		return false
	}
	return true
}

// storelessRigCensusGaps returns the rigs among failures whose leg the
// resolver plans as PolicyPartialDegrade and whose scope provably has no store,
// and whether those are every failed leg.
func storelessRigCensusGaps(cityPath string, cfg *config.City, failures sessionCensusLegFailures) (map[string]bool, bool) {
	if len(failures) == 0 {
		return nil, false
	}
	gaps := make(map[string]bool)
	only := true
	for _, leg := range failures {
		rig, _ := storeref.ScopeRigContext(leg.ref)
		if leg.onError != storeref.PolicyPartialDegrade || rig == "" || !rigScopeProvablyStoreless(cityPath, cfg, rig) {
			only = false
			continue
		}
		gaps[rig] = true
	}
	if len(gaps) == 0 {
		return nil, false
	}
	return gaps, only
}

// storelessRigCensusGapRefusal is the locked re-census's verdict on failures
// for a create of cfgAgent: nil when every failed leg is a store-less rig and
// cfgAgent is bound to none of them (the gap is logged), else the error that
// refuses the create.
func storelessRigCensusGapRefusal(cityPath string, cfg *config.City, failures sessionCensusLegFailures, cfgAgent *config.Agent) error {
	if len(failures) == 0 {
		return nil
	}
	gaps, only := storelessRigCensusGaps(cityPath, cfg, failures)
	if !only {
		return failures.joined()
	}
	if agentBoundToAnyRig(cfgAgent, gaps) {
		// The rig's own templates hold exactly as every template did before.
		return failures.joined()
	}
	names := sortedRigNames(gaps)
	log.Printf("pool create: rig %s has no bead store (its directory holds no initialized store); only its own templates hold, and the city and the other rigs proceed: %v", strings.Join(names, ", "), failures.joined()) //nolint:gosec // rig names and errors, not secrets
	return nil
}

// agentBoundToAnyRig reports whether cfgAgent is a template of one of rigs: its
// Dir, the identity prefix of a rig-scoped agent, is the rig's name or lies
// under it. An unknown template is answered as bound, so it holds.
func agentBoundToAnyRig(cfgAgent *config.Agent, rigs map[string]bool) bool {
	if len(rigs) == 0 {
		return false
	}
	if cfgAgent == nil {
		return true
	}
	dir := strings.Trim(strings.TrimSpace(cfgAgent.Dir), "/")
	if dir == "" {
		return false
	}
	for rig := range rigs {
		if dir == rig || strings.HasPrefix(dir, rig+"/") {
			return true
		}
	}
	return false
}

func sortedRigNames(rigs map[string]bool) []string {
	names := make([]string, 0, len(rigs))
	for rig := range rigs {
		names = append(names, rig)
	}
	sort.Strings(names)
	return names
}

// scopeMetadataCarriesStorageFields reports whether scopeRoot's own
// .beads/metadata.json names a storage binding, storage_endpoint or
// storage_database, the binding a hosted-Beads city's rigs inherit. A
// library-extension (`bd connect`) scope names neither. Missing metadata
// carries none; metadata that cannot be read or parsed is answered as a
// binding, so a doubt keeps the rig fail-closed.
func scopeMetadataCarriesStorageFields(scopeRoot string) (bool, error) {
	data, err := os.ReadFile(scopeMetadataJSONPath(scopeRoot))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	var meta struct {
		StorageEndpoint json.RawMessage `json:"storage_endpoint"`
		StorageDatabase json.RawMessage `json:"storage_database"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return true, err
	}
	return len(meta.StorageEndpoint) != 0 || len(meta.StorageDatabase) != 0, nil
}

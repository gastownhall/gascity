package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/configedit"
	"github.com/gastownhall/gascity/internal/fsys"
)

// A city whose work store is a project on a hosted bd service (Beads Cloud, or
// any bd serve a folder reaches through `bd connect`) cannot give a rig a
// store. A hosted project is created on the service, and gc never runs bd init
// in a connected folder (initAndHookDir), so a rig added there with nothing
// connected in its directory stays store-less: its census and every read of
// its store fail ("no beads database found"), and work slung to it fails. A
// rig cannot share the city's own project either: gc keeps one store per
// scope, and two scopes on one project would each read every bead in it. So
// on such a city a rig's directory must be connected to a project of its own
// before gc registers it (rigAddHostedCityRefusal).

// scopeHTTPTarget is what a connected scope's .beads/http_target.json names:
// the service url and the project the handshake pins.
type scopeHTTPTarget struct {
	URL       string `json:"url"`
	ProjectID string `json:"expect_project_id"`
}

// readScopeHTTPTarget reads scopeRoot's .beads/http_target.json. ok is false
// when the file is missing, unreadable, malformed, or names no url.
func readScopeHTTPTarget(scopeRoot string) (scopeHTTPTarget, bool) {
	data, err := os.ReadFile(filepath.Join(scopeRoot, ".beads", "http_target.json"))
	if err != nil {
		return scopeHTTPTarget{}, false
	}
	var target scopeHTTPTarget
	if err := json.Unmarshal(data, &target); err != nil {
		return scopeHTTPTarget{}, false
	}
	target.URL = strings.TrimSpace(target.URL)
	target.ProjectID = strings.TrimSpace(target.ProjectID)
	if target.URL == "" {
		return scopeHTTPTarget{}, false
	}
	return target, true
}

// sameProject reports whether t and other name one project: when both pin a
// project id, the ids are compared exactly; otherwise the normalized service
// urls are. metadata.json's project_id is never consulted: it belongs to the
// backend the folder had before `bd connect`, and git tracks it.
func (t scopeHTTPTarget) sameProject(other scopeHTTPTarget) bool {
	if t.ProjectID != "" && other.ProjectID != "" {
		return t.ProjectID == other.ProjectID
	}
	return normalizeHTTPTargetURL(t.URL) == normalizeHTTPTargetURL(other.URL)
}

// normalizeHTTPTargetURL folds the spellings of one service url together: the
// scheme and host are lowercased, the scheme's default port is dropped, and so
// is a trailing slash. It resolves nothing.
func normalizeHTTPTargetURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.TrimRight(strings.ToLower(raw), "/")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" && port != hostedSchemeDefaultPorts[scheme] {
		host += ":" + port
	}
	return scheme + "://" + host + strings.TrimRight(u.EscapedPath(), "/")
}

// rigAddHostedCityRefusal is rig.Deps.CheckRigStore: on a city whose work
// store is a hosted project (its own .beads/metadata.json names a library
// extension backend, which `bd connect` writes), it refuses a rig whose
// directory is not connected to a hosted project of its own, before anything
// is cloned, created or written. A rig at the city's own directory is the city
// store, as on any city, and is left alone. Every other city is unaffected.
func rigAddHostedCityRefusal(cityPath, rigPath string) error {
	cityRoot, hosted := hostedCityRoot(cityPath)
	if !hosted {
		return nil
	}
	rigRoot := resolveStoreScopeRoot(cityPath, rigPath)
	if samePath(rigRoot, cityRoot) {
		// The city's own directory: rig add's own guards refuse it as the
		// city's store, so there is nothing to connect here.
		return nil
	}
	cityTarget, cityTargetOK := readScopeHTTPTarget(cityRoot)
	cityStore := hostedCityStoreLabel(cityTarget, cityTargetOK)
	if !cityTargetOK {
		return fmt.Errorf("this city's work store is %s, but the city's .beads/http_target.json cannot be read, so gc cannot tell whether %s would share the city's project: reconnect the city with `bd connect <project-url> --expect-project-id <project-id>` in %s, then add the rig again. Nothing was written", cityStore, rigPath, cityPath)
	}
	project := "create a project for the rig (on Beads Cloud, in the same organization as the city's, so the city's API key reaches it)"
	cityPrefix, cityPrefixOK := scopeConfigIssuePrefix(cityRoot)
	if cityPrefixOK {
		project = fmt.Sprintf("create a project for the rig whose issue prefix is not %q, the city project's (on Beads Cloud, in the same organization as the city's, so the city's API key reaches it)", cityPrefix)
	}
	connect := fmt.Sprintf("%s, run `bd connect <project-url> --expect-project-id <project-id>` in %s, then run `gc rig add %s --adopt`", project, rigPath, rigPath)
	if !scopeSelectsLibraryExtensionBackend(rigRoot) {
		return fmt.Errorf("this city's work store is %s, so a rig needs a hosted project of its own, and %s is not connected to one (gc cannot create a store for a rig on this city): %s. Nothing was written", cityStore, rigPath, connect)
	}
	rigTarget, ok := readScopeHTTPTarget(rigRoot)
	if !ok {
		return fmt.Errorf("this city's work store is %s, and %s has a hosted store but no readable .beads/http_target.json naming its project: run `bd connect <project-url> --expect-project-id <project-id>` in %s again, then run `gc rig add %s --adopt`. Nothing was written", cityStore, rigPath, rigPath, rigPath)
	}
	if rigTarget.sameProject(cityTarget) {
		return fmt.Errorf("%s is connected to the city's own project (%s); a rig cannot share it, because gc keeps one store per scope and both would read every bead in the project: run `bd disconnect` in %s, then %s. Nothing was written", rigPath, rigTarget.URL, rigPath, connect)
	}
	// The city's own project mints its ids under the prefix bd connect
	// recorded in the city's .beads/config.yaml, which need not be the city's
	// HQ prefix. A rig adopted under that same prefix would take the route for
	// the city's own beads.
	if cityPrefixOK {
		if rigPrefix, ok := scopeConfigIssuePrefix(rigRoot); ok && strings.EqualFold(rigPrefix, cityPrefix) {
			return fmt.Errorf("the project %s is connected to mints bead IDs with prefix %q, the prefix the city's own project mints, and gc routes a bead to its store by that prefix, so it could not tell the rig's beads from the city's. A rig in a Beads Cloud city needs a project with a distinct issue prefix, and bd cannot change a hosted project's prefix: where the service gives every project the same prefix, no rig can be added until it gives each project its own. Nothing was written", rigPath, rigPrefix)
		}
	}
	return nil
}

// scopeConfigIssuePrefix is the issue prefix scopeRoot's .beads/config.yaml
// records, which is where `bd connect` writes the project's prefix.
func scopeConfigIssuePrefix(scopeRoot string) (string, bool) {
	prefix, ok, err := contract.ReadIssuePrefix(fsys.OSFS{}, filepath.Join(scopeRoot, ".beads", "config.yaml"))
	if err != nil || !ok || strings.TrimSpace(prefix) == "" {
		return "", false
	}
	return strings.TrimSpace(prefix), true
}

// hostedCityRoot returns the city's store scope root and whether its work store
// is a hosted project: the city's OWN .beads/metadata.json names a library
// extension backend (what `bd connect` writes) and no storage binding. A
// storage-bound hosted city (storage_endpoint/storage_database) is not one: its
// rigs inherit the binding. The http backend counts only once registered
// (registerHTTPBackend, before command dispatch).
func hostedCityRoot(cityPath string) (string, bool) {
	cityRoot := resolveStoreScopeRoot(cityPath, cityPath)
	return cityRoot, scopeSelectsLibraryExtensionBackend(cityRoot)
}

// hostedCityStoreLabel names a hosted city's work store in a refusal.
func hostedCityStoreLabel(target scopeHTTPTarget, ok bool) string {
	if ok && target.ProjectID != "" {
		return "the hosted project " + target.ProjectID
	}
	return "a hosted project"
}

// rigCreateHostedCityRefusal is the API's rig-create form of
// rigAddHostedCityRefusal. A rig created through the API cannot be adopted, so
// on a city whose work store is a hosted project it can never have a store of
// its own: every create is refused, before any clone or write, as a validation
// error, and the remedy names the path an operator takes on the city's machine.
func rigCreateHostedCityRefusal(cityPath string) error {
	cityRoot, hosted := hostedCityRoot(cityPath)
	if !hosted {
		return nil
	}
	target, ok := readScopeHTTPTarget(cityRoot)
	return fmt.Errorf("%w: this city's work store is %s, so a rig needs a hosted project of its own, which a rig created through the API cannot be given: on the city's machine, connect the rig's directory to a project of its own with `bd connect <project-url> --expect-project-id <project-id>` and register it with `gc rig add <dir> --adopt`. Nothing was written", configedit.ErrValidation, hostedCityStoreLabel(target, ok))
}

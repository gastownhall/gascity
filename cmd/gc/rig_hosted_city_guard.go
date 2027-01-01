package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/citypresence"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/configedit"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// A city whose work store is a project on a hosted bd service (Beads Cloud, or
// any bd serve a folder reaches through `bd connect`) cannot give a rig a
// store. A hosted project is created on the service, and gc never runs bd init
// in a connected folder (initAndHookDir), so a rig added there with nothing
// connected in its directory stays store-less: its census and every read of
// its store fail ("no beads database found"), and work slung to it fails. A
// rig cannot share the city's own project either: gc keeps one store per
// scope, and two scopes on one project would each read every bead in it. Nor
// can it mint under the city project's prefix, because gc routes a bead to its
// store by the prefix of its ID. And a rig whose project the city cannot read
// (a key from another organization, missing scopes, an unreachable project)
// would be a census leg that fails on every read. So on such a city a rig's
// directory must be connected to a readable project of its own, with a prefix
// of its own, before gc registers it (rigAddHostedCityRefusal).

// scopeHTTPTarget is what a connected scope's .beads/http_target.json names:
// the service url, the project the handshake pins, and whether the service
// offers bd's v0 operations at all.
type scopeHTTPTarget struct {
	URL          string `json:"url"`
	ProjectID    string `json:"expect_project_id"`
	V0NotOffered bool   `json:"v0_not_offered"`
}

// readScopeHTTPTarget reads scopeRoot's own .beads/http_target.json (no
// walk-up). ok is false when the file is missing, unreadable, malformed, or
// names no url.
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

// loadable reports why bd could not load t, "" when it can: bd's LoadTarget
// requires an http or https url with a host and no userinfo, and a service
// that offers none of bd's v0 operations refuses every issue command.
func (t scopeHTTPTarget) loadable() string {
	u, err := url.Parse(t.URL)
	switch {
	case err != nil:
		return "its url does not parse"
	case u.Scheme != "http" && u.Scheme != "https":
		return "its url is not http or https"
	case u.Host == "":
		return "its url names no host"
	case u.User != nil:
		return "its url carries credentials"
	case t.V0NotOffered:
		return "its service offers none of bd's v0 operations"
	}
	return ""
}

// displayURL is t's url without any userinfo, safe to print: bd refuses a url
// that carries one, but a sidecar edited by hand or shipped in a repository
// could.
func (t scopeHTTPTarget) displayURL() string {
	u, err := url.Parse(t.URL)
	if err != nil {
		return "<unparseable url>"
	}
	u.User = nil
	return u.String()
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
// scheme and host are lowercased, userinfo and the scheme's default port are
// dropped, and so is a trailing slash. It resolves nothing.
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

// samePrefix compares two issue prefixes the way bd does
// (connectPrefixesMatch): case-insensitively, with one trailing "-" ignored.
func samePrefix(a, b string) bool {
	return strings.EqualFold(strings.TrimSuffix(a, "-"), strings.TrimSuffix(b, "-"))
}

// rigAddHostedCityRefusal is rig.Deps.CheckRigStore for gc rig add: on a city
// whose work store is a hosted project (hostedCityRoot), it refuses, before
// anything is cloned, created or written, a rig whose directory is not
// connected to a readable hosted project of its own with a prefix of its own.
// A rig at the city's own directory is left to rig add's own guards. Every
// other city is unaffected.
func rigAddHostedCityRefusal(cityPath string, cfg *config.City, rigPath string, adopt bool) error {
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
	quoted := shellquote.Quote(rigPath)
	cityTarget, cityTargetOK := readScopeHTTPTarget(cityRoot)
	cityStore := hostedCityStoreLabel(cityTarget, cityTargetOK)
	if !cityTargetOK || cityTarget.loadable() != "" {
		return fmt.Errorf("this city's work store is %s, but the city's .beads/http_target.json cannot be read, so gc cannot tell whether %s would share the city's project: reconnect the city with `bd connect <project-url> --expect-project-id <project-id>` in %s, then add the rig again. Nothing was written", cityStore, rigPath, shellquote.Quote(cityPath))
	}
	cityPrefix, cityPrefixOK := scopeConfigIssuePrefix(cityRoot)
	if !cityPrefixOK {
		return fmt.Errorf("this city's work store is %s, but the city's .beads/config.yaml records no issue prefix, so gc cannot tell a rig's project from the city's: run `bd connect %s --expect-project-id %s` in %s again so it records the project's prefix (it needs the key's beads:config.read scope), then add the rig again. Nothing was written", cityStore, shellquote.Quote(cityTarget.displayURL()), shellquote.Quote(cityTarget.ProjectID), shellquote.Quote(cityPath))
	}
	// A registered rig's directory is a re-add: a rig with no store has to be
	// removed before it can be added again connected.
	again := ""
	if name, ok := registeredRigAt(cityPath, cfg, rigRoot); ok {
		again = fmt.Sprintf("run `gc rig remove %s`, then ", shellquote.Quote(name))
	}
	connect := fmt.Sprintf("%screate a project for the rig whose issue prefix is not %q, the city project's (on Beads Cloud, in the same organization as the city's project, so the API key in your credentials file reaches it), run `bd connect <project-url> --expect-project-id <project-id>` in %s, then run `gc rig add %s --adopt`", again, cityPrefix, quoted, quoted)
	if !scopeSelectsLibraryExtensionBackend(rigRoot) {
		return fmt.Errorf("this city's work store is %s, so a rig needs a hosted project of its own, and %s is not connected to one (a city on a hosted project takes only rigs on hosted projects, and gc cannot create one): %s. Nothing was written", cityStore, rigPath, connect)
	}
	rigTarget, ok := readScopeHTTPTarget(rigRoot)
	if !ok {
		return fmt.Errorf("this city's work store is %s, and %s has a hosted store but no readable .beads/http_target.json naming its project: run `bd connect <project-url> --expect-project-id <project-id>` in %s again, then run `gc rig add %s --adopt`. Nothing was written", cityStore, rigPath, quoted, quoted)
	}
	if why := rigTarget.loadable(); why != "" {
		return fmt.Errorf("%s's .beads/http_target.json is not one bd can load (%s): run `bd connect <project-url> --expect-project-id <project-id>` in %s again, then run `gc rig add %s --adopt`. Nothing was written", rigPath, why, quoted, quoted)
	}
	if rigTarget.sameProject(cityTarget) {
		return fmt.Errorf("%s is connected to the city's own project (%s); a rig cannot share it, because gc keeps one store per scope and both would read every bead in the project: run `bd disconnect` in %s, then %s. Nothing was written", rigPath, rigTarget.displayURL(), quoted, connect)
	}
	rigPrefix, ok := scopeConfigIssuePrefix(rigRoot)
	if !ok {
		return fmt.Errorf("%s's .beads/config.yaml records no issue prefix, so gc cannot tell its project's beads from the city's: run `bd connect %s --expect-project-id %s` in %s again so it records the project's prefix (it needs the key's beads:config.read scope), then run `gc rig add %s --adopt`. Nothing was written", rigPath, shellquote.Quote(rigTarget.displayURL()), shellquote.Quote(rigTarget.ProjectID), quoted, quoted)
	}
	// The city's own project mints its ids under the prefix bd connect
	// recorded in the city's .beads/config.yaml, which need not be the city's
	// HQ prefix. A rig adopted under that same prefix would take the route for
	// the city's own beads.
	if samePrefix(rigPrefix, cityPrefix) {
		return fmt.Errorf("the project %s is connected to mints bead IDs with prefix %q, the prefix the city's own project mints, and gc routes a bead to its store by that prefix, so it could not tell the rig's beads from the city's. A rig in a Beads Cloud city needs a project with a distinct issue prefix, and bd cannot change a hosted project's prefix: connect the rig to a project whose prefix differs from the city project's and every other rig's. Nothing was written", rigPath, rigPrefix)
	}
	// The same holds against the city's HQ prefix and every other registered
	// rig's: rig add's own collision check would refuse those too, but its
	// remedy renames the store's prefix, which a hosted project cannot do.
	if holder, ok := hostedPrefixHolder(cityPath, cfg, rigRoot, rigPrefix); ok {
		return fmt.Errorf("the project %s is connected to mints bead IDs with prefix %q, which %s already holds, and gc routes a bead to its store by that prefix. A hosted project's prefix cannot be renamed: connect the rig to a project whose prefix differs from the city project's and every other rig's. Nothing was written", rigPath, rigPrefix, holder)
	}
	if !adopt {
		return fmt.Errorf("%s is connected to the hosted project %s: run `gc rig add %s --adopt` to register it. Nothing was written", rigPath, rigTarget.displayURL(), quoted)
	}
	// The rig must be readable with the city's credentials: an unreadable rig
	// store is a census leg that fails on every read.
	if err := probeHostedRigStore(cityPath, cfg, rigRoot); err != nil {
		return fmt.Errorf("the project %s is connected to (%s) cannot be read with this city's credentials: %w. The city and its rigs present the one [host:port] section of your credentials file, so its API key must reach this project too (on Beads Cloud, a project in the same organization) and carry the scopes the city's does; check with `bd auth status %s --check`, then run `gc rig add %s --adopt` again. Nothing was written", rigPath, rigTarget.displayURL(), err, shellquote.Quote(rigTarget.displayURL()), quoted)
	}
	return nil
}

// probeHostedRigStore opens the rig's store the way the shared-store presence
// check does and reads its presence records, a read every rig store answers.
// A test seam.
var probeHostedRigStore = func(cityPath string, cfg *config.City, rigRoot string) error {
	store, closeStore, err := openPresenceCheckStore(cityPath, cfg)(rigRoot)
	if err != nil {
		return fmt.Errorf("opening its bead store: %w", err)
	}
	defer closeStore()
	if _, err := citypresence.Read(store); err != nil {
		return fmt.Errorf("reading its bead store: %w", err)
	}
	return nil
}

// registeredRigAt names the rig cfg registers at rigRoot, if any.
func registeredRigAt(cityPath string, cfg *config.City, rigRoot string) (string, bool) {
	if cfg == nil {
		return "", false
	}
	for _, r := range cfg.Rigs {
		if strings.TrimSpace(r.Path) != "" && samePath(resolveStoreScopeRoot(cityPath, r.Path), rigRoot) {
			return r.Name, true
		}
	}
	return "", false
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

// hostedPrefixHolder names who in cfg already holds prefix: the city's HQ
// prefix, or a registered rig other than the one at rigRoot (a re-add keeps
// its own prefix). Compared the way bd compares prefixes (samePrefix).
func hostedPrefixHolder(cityPath string, cfg *config.City, rigRoot, prefix string) (string, bool) {
	if cfg == nil {
		return "", false
	}
	if hq := strings.TrimSpace(config.EffectiveHQPrefix(cfg)); hq != "" && samePrefix(hq, prefix) {
		return "the city (its HQ prefix)", true
	}
	for _, r := range cfg.Rigs {
		if strings.TrimSpace(r.Path) != "" && samePath(resolveStoreScopeRoot(cityPath, r.Path), rigRoot) {
			continue
		}
		if p := strings.TrimSpace(r.EffectivePrefix()); p != "" && samePrefix(p, prefix) {
			return fmt.Sprintf("rig %q", r.Name), true
		}
	}
	return "", false
}

package rig

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
)

// httpCityRigWarning returns the warning `gc rig add` emits when the city is
// attached to a remote project (`bd connect`, metadata.json "backend": "http")
// and the rig folder is not. A rig does not inherit its city's project: each
// rig needs its own Beads Cloud project (gastownhall/gascity#10101 item 10,
// owner decision "one project per rig"), so without this the rig silently
// gets a local Dolt store. Returns "" for a Dolt city and for a connected rig,
// so Dolt cities are unchanged.
func httpCityRigWarning(fs fsys.FS, cityPath, rigPath, name string) string {
	if !contract.ScopeSelectsHTTPBackend(fs, cityPath) || contract.ScopeSelectsHTTPBackend(fs, rigPath) {
		return ""
	}
	city := "this city is on Beads Cloud"
	if u := httpScopeTargetURL(fs, cityPath); u != "" {
		city = fmt.Sprintf("this city is on Beads Cloud (%s)", u)
	}
	return fmt.Sprintf("warning: %s, but %s is not connected, so rig %q gets a local Dolt store. "+
		"A rig does not inherit its city's project: each rig needs its own Beads Cloud project. "+
		"To put this rig on Beads Cloud, create a project for it and connect the folder before adding it:\n"+
		"  cd %s && bd connect <rig-project-url>\n"+
		"  gc rig add %s\n"+
		"(remove a rig already added with a local store first: gc rig remove %s)",
		city, rigPath, name, rigPath, rigPath, name)
}

// httpScopeTargetURL reads the server URL `bd connect` recorded in the
// scope's .beads/http_target.json, with any userinfo stripped so a credential
// typed into the URL is never echoed. Returns "" when the sidecar is missing
// or unreadable; the warning does not depend on it.
func httpScopeTargetURL(fs fsys.FS, scopeRoot string) string {
	data, err := fs.ReadFile(filepath.Join(scopeRoot, ".beads", "http_target.json"))
	if err != nil {
		return ""
	}
	var target struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(data, &target); err != nil {
		return ""
	}
	raw := strings.TrimSpace(target.URL)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	u.User = nil
	return u.String()
}

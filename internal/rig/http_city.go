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
		"To move this rig onto Beads Cloud, create a project for it, then:\n"+
		"  gc rig remove %s\n"+
		"  cd %s && bd connect --force <rig-project-url>\n"+
		"  gc rig add %s\n"+
		"(--force because this add leaves a local store in %s; next time, run bd connect in the folder before gc rig add)",
		city, rigPath, name, name, rigPath, rigPath, filepath.Join(rigPath, ".beads"))
}

// httpScopeTargetURL reads the server URL `bd connect` recorded in the
// scope's .beads/http_target.json and returns only its scheme, host and path:
// userinfo, query and fragment are dropped so a credential typed into the URL
// is never echoed. Returns "" when the sidecar is missing or unreadable, or
// the URL is not http(s); the warning does not depend on it.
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
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	clean := url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}
	return clean.String()
}

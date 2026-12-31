package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doltauth"
	"github.com/gastownhall/gascity/internal/fsys"
	"golang.org/x/mod/semver"
)

// A credentials-file section can select a credential METHOD from beads 1.5 on
// (`method = client_credentials` or `method = helper` in the server's
// [host:port] section). gc's in-process store for a `bd connect` (http) scope
// reads such a section once gc links beads 1.5, but gc still runs the city's
// bd for much of its own work on that scope (the control plane, `gc hook
// --claim`, the generated work queries and hooks, gates), and agents run bd
// too. A bd older than 1.5.0 reads only `password` from a section, so it sends
// no credential at all and every one of those commands is refused, while gc's
// in-process store keeps working.
//
// The supported bd range (bd_version_range.go) still admits such a bd, so this
// file judges the pair a city actually has: a library-extension scope whose
// server's section names a method, and the bd the city's stores run
// (cityBDBinary). It follows the range policy exactly: a refusal by default,
// GC_BD_VERSION_GUARD=warn downgrades it to a once-per-binary warning, and a
// bd whose version cannot be found, read or parsed is left alone. It judges
// gc init and gc start (bdRangeDependency's caller), the supervisor's city
// start (supervisorCheckBDRange) and gc doctor's bd-version-range check.
const bdCredentialMethodMinVersion = "1.5.0"

// bdCredentialMethodUse is one library-extension scope whose server's
// credentials-file section selects a method. It carries names only, never a
// value from the file other than the method's own name.
type bdCredentialMethodUse struct {
	// Scope names the scope to an operator: "city" or `rig "name"`.
	Scope string
	// File is the credentials file the city's processes read.
	File string
	// Section is the [host:port] section name, without brackets.
	Section string
	// Method is the section's method name.
	Method string
}

// bdCredentialsFileForCity is the credentials file the city's bd processes
// and gc's in-process store read: BEADS_CREDENTIALS_FILE, made absolute, else
// bd's default path. The ambient read goes through the native-open guard,
// because a concurrent native Dolt open projects BEADS_CREDENTIALS_FILE into
// the process environment for its window.
func bdCredentialsFileForCity() string {
	if path := strings.TrimSpace(ambientNativeDoltOpenEnv("BEADS_CREDENTIALS_FILE")); path != "" {
		if abs, err := filepath.Abs(path); err == nil {
			return abs
		}
		return path
	}
	return doltauth.DefaultCredentialsPath()
}

// cityCredentialMethodUses lists the city's library-extension scopes (the city
// and each bound rig, by their own metadata) whose server's credentials-file
// section selects a method. A nil cfg judges the city scope alone.
func cityCredentialMethodUses(cityPath string, cfg *config.City) []bdCredentialMethodUse {
	file := bdCredentialsFileForCity()
	if file == "" {
		return nil
	}
	var uses []bdCredentialMethodUse
	visit := func(label, scopeRoot string) {
		if !scopeOwnMetadataNamesLibraryExtensionBackend(scopeRoot) {
			return
		}
		host, port, ok := scopeHTTPTargetHostPort(scopeRoot)
		if !ok {
			return
		}
		section, method, ok := credentialsSectionMethod(file, host, port)
		if !ok {
			return
		}
		uses = append(uses, bdCredentialMethodUse{Scope: label, File: file, Section: section, Method: method})
	}
	visit("city", cityPath)
	if cfg != nil {
		for _, rig := range cfg.Rigs {
			if strings.TrimSpace(rig.Path) == "" {
				continue
			}
			visit(fmt.Sprintf("rig %q", rig.Name), resolveStoreScopeRoot(cityPath, rig.Path))
		}
	}
	return uses
}

// scopeOwnMetadataNamesLibraryExtensionBackend reports whether scopeRoot's own
// .beads/metadata.json names a backend the linked beads library registered as
// a self-sufficient extension. Unreadable or malformed metadata answers false.
func scopeOwnMetadataNamesLibraryExtensionBackend(scopeRoot string) bool {
	if strings.TrimSpace(scopeRoot) == "" {
		return false
	}
	meta, ok, err := contract.LoadMetadataState(fsys.OSFS{}, scopeMetadataJSONPath(scopeRoot))
	if err != nil || !ok {
		return false
	}
	return contract.IsLibraryExtensionBackend(strings.TrimSpace(meta.Backend))
}

// scopeHTTPTargetHostPort reads the server a connected scope names in
// .beads/http_target.json and returns the host and port bd keys its
// credentials-file section by: the URL's port, else 443 for https and 80 for
// http.
func scopeHTTPTargetHostPort(scopeRoot string) (string, int, bool) {
	data, err := os.ReadFile(filepath.Join(scopeRoot, ".beads", "http_target.json"))
	if err != nil {
		return "", 0, false
	}
	var target struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(data, &target); err != nil || strings.TrimSpace(target.URL) == "" {
		return "", 0, false
	}
	u, err := url.Parse(strings.TrimSpace(target.URL))
	if err != nil || u.Hostname() == "" {
		return "", 0, false
	}
	if p := u.Port(); p != "" {
		port, err := strconv.Atoi(p)
		if err != nil || port <= 0 {
			return "", 0, false
		}
		return u.Hostname(), port, true
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return u.Hostname(), 443, true
	case "http":
		return u.Hostname(), 80, true
	default:
		return "", 0, false
	}
}

// bdCredentialsSectionKeys are the section names bd looks a host:port up
// under, in bd's order: the net.JoinHostPort spelling, then for an IPv6
// literal the unbracketed legacy spelling (beads configfile
// CredentialsSectionKeys).
func bdCredentialsSectionKeys(host string, port int) []string {
	bare := strings.TrimSpace(host)
	if strings.HasPrefix(bare, "[") && strings.HasSuffix(bare, "]") {
		bare = bare[1 : len(bare)-1]
	}
	joined := net.JoinHostPort(bare, strconv.Itoa(port))
	legacy := fmt.Sprintf("%s:%d", bare, port)
	if legacy == joined {
		return []string{joined}
	}
	return []string{joined, legacy}
}

// bdCredentialMethodsFromMinVersion are the credentials-file methods bd
// reads from bdCredentialMethodMinVersion on. A method outside this set is
// one no bd of that series reads either, so upgrading to it would not help;
// bd itself names such a method when it refuses it.
var bdCredentialMethodsFromMinVersion = map[string]bool{
	"client_credentials": true,
	"helper":             true,
}

// credentialsSectionMethod reports the method the credentials file at path
// selects for host:port when only a bd that reads methods can use that
// section. It reads the file the way bd does: '#' starts a comment anywhere
// on a line, a line in brackets starts a section (its name is taken as
// written, untrimmed inside the brackets, as bd takes it), and the first value
// of a key in a section wins. Of bd's spellings of host:port, the first whose
// section holds `method` or `password` is the one bd uses. ok is true only
// when that section holds a method from bdCredentialMethodsFromMinVersion and
// no `password`: a password beside the method is what an older bd reads
// instead (the beads design's migration aid for mixed versions), so such a
// section still works there. Only the method's name is returned; no other
// value is kept. A file that cannot be read answers false.
func credentialsSectionMethod(path, host string, port int) (section, method string, ok bool) {
	keys := bdCredentialsSectionKeys(host, port)
	wanted := make(map[string]bool, len(keys))
	for _, key := range keys {
		wanted[key] = true
	}
	f, err := os.Open(path) //nolint:gosec // the credentials file bd reads, from env or the default path
	if err != nil {
		return "", "", false
	}
	defer f.Close() //nolint:errcheck // read-only

	type found struct {
		method      string
		hasMethod   bool
		hasPassword bool
	}
	sections := make(map[string]*found, len(keys))
	current := ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if idx := strings.Index(line, "#"); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			current = line[1 : len(line)-1]
			continue
		}
		if !wanted[current] {
			continue
		}
		key, value, cut := strings.Cut(line, "=")
		if !cut {
			continue
		}
		entry := sections[current]
		if entry == nil {
			entry = &found{}
			sections[current] = entry
		}
		switch strings.TrimSpace(key) {
		case "method":
			if !entry.hasMethod {
				entry.hasMethod = true
				entry.method = strings.TrimSpace(value)
			}
		case "password":
			entry.hasPassword = true
		}
	}
	if scanner.Err() != nil {
		return "", "", false
	}
	for _, key := range keys {
		entry := sections[key]
		if entry == nil || (!entry.hasMethod && !entry.hasPassword) {
			continue
		}
		if entry.hasMethod && !entry.hasPassword && bdCredentialMethodsFromMinVersion[entry.method] {
			return key, entry.method, true
		}
		return "", "", false
	}
	return "", "", false
}

// bdReadsCredentialMethods reports whether the parsed bd verdict v reads a
// credentials-file method: its release core is at or above
// bdCredentialMethodMinVersion. A prerelease counts as its release.
func bdReadsCredentialMethods(v bdVersionVerdict) bool {
	canonical := semver.Canonical("v" + v.Version)
	if canonical == "" {
		return true
	}
	return semver.Compare(bdReleaseCore(canonical), semver.Canonical("v"+bdCredentialMethodMinVersion)) >= 0
}

// bdCredentialMethodError is the refusal of a bd too old to read the
// credential method a city's library-extension scope selects.
type bdCredentialMethodError struct {
	Uses    []bdCredentialMethodUse
	Verdict bdVersionVerdict
	Binary  string
}

func (e *bdCredentialMethodError) Error() string {
	return bdCredentialMethodMessage(e.Uses, e.Verdict, e.Binary) + "; " + bdCredentialMethodFixHint(e.Binary)
}

// bdCredentialMethodMessage states the conflict: the bd, and each scope whose
// section selects a method that bd cannot read.
func bdCredentialMethodMessage(uses []bdCredentialMethodUse, v bdVersionVerdict, binary string) string {
	parts := make([]string, 0, len(uses))
	for _, use := range uses {
		parts = append(parts, fmt.Sprintf("%s: [%s] in %s selects method = %s", use.Scope, use.Section, use.File, use.Method))
	}
	return fmt.Sprintf("bd v%s%s cannot read a credentials-file method (bd reads them from %s; an older bd sends no credential): %s",
		v.Version, bdPinnedAt(binary), bdCredentialMethodMinVersion, strings.Join(parts, "; "))
}

// bdCredentialMethodFixHint is the remedy.
func bdCredentialMethodFixHint(binary string) string {
	upgrade := fmt.Sprintf("upgrade every bd the city runs to %s or newer (with Homebrew: brew upgrade beads)", bdCredentialMethodMinVersion)
	if filepath.IsAbs(binary) {
		upgrade = fmt.Sprintf("this city runs its pinned bd %s (%s): pin a bd %s or newer", binary, bdPinSources, bdCredentialMethodMinVersion)
	}
	return upgrade + ", or keep a password-only section while the city runs bd 1.4"
}

// judgeBDCredentialMethods applies the credential-method policy to the city at
// cityPath and the bd executable binary its stores run. It returns a
// *bdCredentialMethodError when a library-extension scope's section selects a
// method and bd is older than bdCredentialMethodMinVersion, and nil when bd
// may run. Under GC_BD_VERSION_GUARD=warn the refusal is a warning instead,
// given once per binary identity. A city with no such scope, and a bd that
// cannot be found, read or parsed, is left alone: the range check reports
// those.
func judgeBDCredentialMethods(cityPath string, cfg *config.City, binary string, warn func(string)) error {
	uses := cityCredentialMethodUses(cityPath, cfg)
	if len(uses) == 0 {
		return nil
	}
	v, err := cachedBDVersion(binary)
	if err != nil || !v.Parsed || bdReadsCredentialMethods(v) {
		return nil
	}
	if bdVersionGuardWarnOnly(warn) {
		if bdVersionNoticeFirst(bdVersionNoticeKey("credential-method", binary)) {
			warn(fmt.Sprintf("%s; continuing because %s", bdCredentialMethodMessage(uses, v, binary), bdVersionGuardOverrideText()))
		}
		return nil
	}
	return &bdCredentialMethodError{Uses: uses, Verdict: v, Binary: binary}
}

// bdCredentialMethodDependency is judgeBDCredentialMethods for gc init and gc
// start's hard-dependency report.
func bdCredentialMethodDependency(cityPath string, cfg *config.City, binary string) *missingDep {
	var refusal *bdCredentialMethodError
	if !errors.As(judgeBDCredentialMethods(cityPath, cfg, binary, bdVersionGuardWarn), &refusal) {
		return nil
	}
	return &missingDep{
		name:        bdCredentialMethodMessage(refusal.Uses, refusal.Verdict, refusal.Binary),
		installHint: bdCredentialMethodFixHint(refusal.Binary),
	}
}

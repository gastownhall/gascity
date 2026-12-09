//go:build linux || windows

package main

import (
	"os"
	"regexp"
	"strings"
)

// The decisions in this file read a scope's bd config the way the provider
// script does. They take plain values and read no process state, so the
// shell-oracle tests run them on every platform beside the script itself; the
// Windows provider in provider_owned_native_windows.go supplies the values and
// applies the answers.

// posixSpace is the POSIX [[:space:]] class.
const posixSpace = " \t\n\v\f\r"

// beadsConfigValue mirrors beads_config_value, which is awk: a two-part
// dotted bd config key's value in either spelling bd reads. The flat
// top-level `section.field: v` wins when present, then the first non-empty
// `field: v` at the first indent under a bare `section:` line. A trailing
// comment and one pair of surrounding quotes are dropped, CRLF line ends are
// accepted, and an absent or unreadable file or key yields "".
//
// mirrors: gc-beads-bd.sh beads_config_value
func beadsConfigValue(path, key string) string {
	if !isRegularFile(path) {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	section, field := "", key
	if dot := strings.IndexByte(key, '.'); dot >= 0 {
		section, field = key[:dot], key[dot+1:]
	}
	var (
		flat, nested     string
		flatSeen         bool
		inSection        bool
		childIndent      = -1
		sectionOpener    = section + ":"
		flatOpener       = key + ":"
		fieldOpener      = field + ":"
		isBlankOrComment = func(line string) bool {
			line = strings.TrimLeft(line, posixSpace)
			return line == "" || line[0] == '#'
		}
	)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if isBlankOrComment(line) {
			continue
		}
		if !strings.ContainsRune(posixSpace, rune(line[0])) {
			inSection, childIndent = false, -1
			if !flatSeen && strings.HasPrefix(line, flatOpener) {
				flatSeen = true
				flat = cleanConfigValue(line[len(flatOpener):])
			}
			if strings.HasPrefix(line, sectionOpener) && cleanConfigValue(line[len(sectionOpener):]) == "" {
				inSection = true
			}
			continue
		}
		if !inSection {
			continue
		}
		rest := strings.TrimLeft(line, posixSpace)
		indent := len(line) - len(rest)
		if childIndent < 0 {
			childIndent = indent
		}
		if indent == childIndent && nested == "" && strings.HasPrefix(rest, fieldOpener) {
			nested = cleanConfigValue(rest[len(fieldOpener):])
		}
	}
	if flatSeen {
		return flat
	}
	return nested
}

var configCommentTail = regexp.MustCompile(`[ \t\n\v\f\r]+#.*$`)

// cleanConfigValue is the awk function clean in beads_config_value: it drops
// leading space, a comment, trailing space and one pair of matching quotes.
func cleanConfigValue(v string) string {
	v = strings.TrimLeft(v, posixSpace)
	if strings.HasPrefix(v, "#") {
		v = ""
	}
	v = configCommentTail.ReplaceAllString(v, "")
	v = strings.TrimRight(v, posixSpace)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		v = v[1 : len(v)-1]
	}
	return v
}

// nativeBdScopeIsProxied mirrors scope_is_proxied for a scope whose backend
// is or is not Dolt. Persisted markers are authoritative: metadata.json's
// dolt_mode (metadataMode, as read), then any non-empty dolt.mode in
// config.yaml, which only ever means a direct shape, so a "proxied-server"
// there is drift. The ambient selector is only the fallback for an unmarked
// scope.
//
// mirrors: gc-beads-bd.sh scope_is_proxied
func nativeBdScopeIsProxied(backendIsDolt bool, metadataMode, configPath string, ambient bool) bool {
	if !backendIsDolt {
		return false
	}
	if mode := normalizeDoltModeText(metadataMode); mode != "" {
		return mode == "proxied-server"
	}
	if normalizeDoltModeText(beadsConfigValue(configPath, "dolt.mode")) != "" {
		return false
	}
	return ambient
}

// nativeBdScopeIsLocal mirrors provider_owned_scope_is_local. target is
// GC_BEADS_TARGET; proxied is the scope's proxy classification;
// sidecarExternal says the proxied client-info sidecar carries an "external"
// key, and metadataBinding says metadata.json names a direct upstream.
//
// mirrors: gc-beads-bd.sh provider_owned_scope_is_local
func nativeBdScopeIsLocal(target, configPath string, proxied, sidecarExternal, metadataBinding bool) bool {
	switch target {
	case "local":
		return true
	case "external":
		return false
	}
	if !isRegularFile(configPath) {
		return false
	}
	if proxied {
		return !sidecarExternal
	}
	if metadataBinding {
		return false
	}
	switch beadsConfigValue(configPath, "gc.endpoint_origin") {
	case "managed_city":
		return true
	case "city_canonical":
		return beadsConfigValue(configPath, "dolt.auto-start") == "true"
	case "explicit":
		return false
	}
	for _, key := range []string{"dolt.host", "dolt.port", "dolt.socket"} {
		if beadsConfigValue(configPath, key) != "" {
			return false
		}
	}
	return true
}

var (
	configSharedServerSection = regexp.MustCompile(`^dolt:[[:space:]]*(#.*)?$`)
	configSharedServerNested  = regexp.MustCompile(`^[[:space:]]+shared-server:[[:space:]]*false[[:space:]]*(#.*)?$`)
	configSharedServerFlat    = regexp.MustCompile(`^dolt\.shared-server:[[:space:]]*false[[:space:]]*(#.*)?$`)
)

// scopePinsSharedServerOff mirrors scope_pins_shared_server_off: config.yaml
// sets dolt.shared-server to a bare false, flat or at any depth under a
// top-level `dolt:`. It is its own scan, not a beadsConfigValue read: quotes
// do not count, and a comment line does not close the section.
//
// mirrors: gc-beads-bd.sh scope_pins_shared_server_off
func scopePinsSharedServerOff(configPath string) bool {
	if !isRegularFile(configPath) {
		return false
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return false
	}
	inDolt := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line != "" && !strings.ContainsRune(posixSpace+"#", rune(line[0])) {
			inDolt = configSharedServerSection.MatchString(line)
		}
		if (inDolt && configSharedServerNested.MatchString(line)) || configSharedServerFlat.MatchString(line) {
			return true
		}
	}
	return false
}

// nativeBdRunPinsSharedServerOff is run_provider_owned_bd's decision to pin
// the shared server off, which the caller then applies with
// pinProxiedSharedServerOff. A scope gc is initializing as proxied is gc-owned
// by construction; any other proxied scope is pinned only when its config.yaml
// carries the pin. metadataProxy is scope_is_proxied read after run-bd has
// set or cleared the ambient selector for transport, so only persisted
// markers count.
func nativeBdRunPinsSharedServerOff(configPath, transport string, initializing, metadataProxy bool) bool {
	proxied := transport == "proxied"
	if initializing && proxied {
		return true
	}
	return (proxied || metadataProxy) && scopePinsSharedServerOff(configPath)
}

// nativeBdRunDropsEphemeralRoot is run_provider_owned_bd's decision to drop an
// ambient BEADS_EPHEMERAL_ROOT from one bd run: only a proxied provider init,
// whose store is durable and may be never-idle, which bd refuses beside the
// marker.
func nativeBdRunDropsEphemeralRoot(transport string, initializing bool) bool {
	return initializing && transport == "proxied"
}

// isRegularFile is `[ -f path ]`.
func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

var yamlCommentTail = regexp.MustCompile(`[[:space:]]+#.*$`)

// normalizeDoltModeText mirrors normalize_dolt_mode. sed works a line at a
// time, trimming each line and dropping a " # comment" tail from it; command
// substitution drops the trailing newlines; tr lowercases what is left.
//
// mirrors: gc-beads-bd.sh normalize_dolt_mode
func normalizeDoltModeText(value string) string {
	lines := strings.Split(value, "\n")
	for i, line := range lines {
		line = trimPOSIXSpace(line)
		line = yamlCommentTail.ReplaceAllString(line, "")
		lines[i] = trimPOSIXSpace(line)
	}
	return strings.ToLower(strings.TrimRight(strings.Join(lines, "\n"), "\n"))
}

// trimPOSIXSpace trims the characters of the POSIX [[:space:]] class.
//
// mirrors: gc-beads-bd.sh trim_space
func trimPOSIXSpace(s string) string {
	return strings.Trim(s, " \t\n\v\f\r")
}

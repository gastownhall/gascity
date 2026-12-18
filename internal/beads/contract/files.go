// Package contract owns canonical beads/Dolt config and connection resolution.
package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gastownhall/gascity/internal/fsys"
	"gopkg.in/yaml.v3"
)

// EndpointOrigin describes who owns a scope's endpoint definition.
type EndpointOrigin string

// Canonical endpoint origin values.
const (
	EndpointOriginManagedCity   EndpointOrigin = "managed_city"
	EndpointOriginCityCanonical EndpointOrigin = "city_canonical"
	EndpointOriginInheritedCity EndpointOrigin = "inherited_city"
	EndpointOriginExplicit      EndpointOrigin = "explicit"
)

// EndpointStatus records whether a canonical external endpoint has been validated.
type EndpointStatus string

// Canonical endpoint status values.
const (
	EndpointStatusVerified   EndpointStatus = "verified"
	EndpointStatusUnverified EndpointStatus = "unverified"
)

// ConfigState is the canonical endpoint-bearing subset of .beads/config.yaml.
type ConfigState struct {
	IssuePrefix    string
	EndpointOrigin EndpointOrigin
	EndpointStatus EndpointStatus
	DoltHost       string
	DoltPort       string
	DoltSocket     string
	DoltUser       string
	// DoltMode is the beads dolt.mode value to write to config.yaml.
	// When non-empty, EnsureCanonicalConfig writes dolt.mode to the canonical
	// config. When empty, it deletes the key — the same own-it-or-drop-it rule
	// the endpoint fields above follow. metadata.json is the topology authority
	// (D1); a config.yaml mode nobody claims is stale mirror state, and the
	// only writer that could have cleared it is this one.
	DoltMode string
	Dolt     DoltConfig
	// CustomTypes is a caller-supplied list of bd custom bead types to ensure
	// in the canonical `types.custom` config key. When non-empty,
	// EnsureCanonicalConfig unions these with any types already on disk
	// (never narrowing — pre-existing entries are preserved) and writes the
	// merged `types.custom: a,b,c` line. When empty, the existing
	// `types.custom` value is left untouched (passthrough). The list itself is
	// opaque to this package; cmd/gc sources it from doctor.RequiredCustomTypes.
	//
	// This is the Go-owned replacement for gc-beads-bd.sh's former
	// ensure_types_custom_in_yaml shell function; bd reads this YAML key as a
	// fallback when its DB config table is unset, so materializing it here
	// avoids bd's per-command auto-migrate cost on populated stores.
	CustomTypes []string
}

// DoltConfig is the Dolt-specific subset of .beads/config.yaml that GC owns.
type DoltConfig struct {
	DisableEventFlush *bool
}

// DisableEventFlushEnabled returns whether managed Dolt launches should disable
// Dolt's event-flush telemetry reporter. Missing config defaults to true.
func (c DoltConfig) DisableEventFlushEnabled() bool {
	if c.DisableEventFlush == nil {
		return true
	}
	return *c.DisableEventFlush
}

// MetadataState is the canonical subset of .beads/metadata.json used by GC.
//
// It is the subset gc *implements*, not the whole file. Backend names a
// backend this build registers (backend_bundle.go) and the dolt fields are the
// only backend-specific ones gc reads. Every other key on disk — including the
// connection fields of a backend served by the linked beads library rather
// than by gc — is passed through untouched by EnsureCanonicalMetadata, which
// canonicalises over the raw object. gc must never force an operator to
// hand-convert away from a shape bd itself writes.
type MetadataState struct {
	Database     string `json:"database"`
	Backend      string `json:"backend"`
	DoltMode     string `json:"dolt_mode,omitempty"`
	DoltDatabase string `json:"dolt_database,omitempty"`
}

// MetadataParseError reports a failure to parse or validate metadata.json.
//
// Returned by LoadMetadataState for JSON parse failures and for every E1–E2
// rejection in the metadata contract. Callers may use errors.As to
// discriminate parse failures from I/O failures (which surface as plain OS
// errors).
type MetadataParseError struct {
	// Path is the absolute path to the metadata.json file that failed.
	Path string
	// Reason is the verbatim rejection reason text (the part after `: `).
	Reason string
	// Err is the typed cause, when the rejection has one. The unknown-backend
	// rejection carries *UnknownBackendError so a caller can ask whether this
	// build simply does not register the backend — a fact worth acting on
	// differently from malformed metadata — without matching on Reason.
	Err error
}

func (e *MetadataParseError) Error() string {
	return fmt.Sprintf("load metadata %s: %s", e.Path, e.Reason)
}

// Unwrap exposes the typed cause for errors.Is and errors.As.
func (e *MetadataParseError) Unwrap() error { return e.Err }

// deprecatedMetadataKeys are the endpoint keys gc itself used to write into
// metadata.json and no longer reads. Canonicalisation always removes them: gc
// records its own endpoints in config.yaml, so a copy here is a leftover.
var deprecatedMetadataKeys = []string{
	"dolt_host",
	"dolt_user",
	"dolt_password",
	"dolt_port",
}

// persistedServerBindingKeys are bd's record of the server a direct scope is
// bound to, not gc's. `bd init --server --external --server-host <h>
// --server-port <p>` writes them and nothing else on disk carries that
// endpoint — ReadPersistedServerBinding is the reader, and for a bd-owned
// direct scope it is the whole upstream.
//
// Canonicalisation removes them only when what is on disk is not a usable
// binding, i.e. a fragment gc can scrub without destroying an endpoint it
// cannot put back. A real binding is left alone whoever owns the scope: for a
// scope gc owns it is inert (ResolveDoltConnectionTarget consults the binding
// only for a scope that carries no gc endpoint keys), and for a scope bd owns
// it is the only record of where the beads live.
var persistedServerBindingKeys = []string{
	"dolt_server_host",
	"dolt_server_port",
	"dolt_server_user",
}

// crossBackendKeysToScrub returns the on-disk metadata keys that should be
// removed when canonicalising for the given backend.
//
// It scrubs only keys gc itself writes and a backend gc implements does not
// read — today, dolt_mode on a doltlite scope. A key belonging to a backend gc
// does not implement is left alone: it is the linked beads library's to read,
// gc cannot tell an inert leftover from live configuration, and a scope bound
// to such a backend never reaches this function at all.
func crossBackendKeysToScrub(backend string) []string {
	switch backend {
	case "doltlite":
		return []string{"dolt_mode"}
	default:
		return nil
	}
}

var deprecatedConfigKeys = []string{
	"dolt.password",
	"dolt_port",
	"dolt_server_port",
}

type configParseError struct {
	path string
	err  error
}

func (e *configParseError) Error() string {
	return fmt.Sprintf("parse config %s: %v", e.path, e.err)
}

func (e *configParseError) Unwrap() error {
	return e.err
}

// ReadIssuePrefix reads the canonical issue prefix from config when present.
func ReadIssuePrefix(fs fsys.FS, path string) (string, bool, error) {
	doc, err := readConfigDoc(fs, path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		if prefix, ok := scanConfigLineValue(fs, path, "issue_prefix:", "issue-prefix:"); ok {
			return prefix, true, nil
		}
		return "", false, err
	}
	if prefix, ok := configStringValue(mappingRoot(doc), "issue_prefix", "issue-prefix"); ok {
		return prefix, true, nil
	}
	return "", false, nil
}

// ReadAutoStartDisabled reports whether dolt.auto-start is disabled in config.
func ReadAutoStartDisabled(fs fsys.FS, path string) (bool, error) {
	doc, err := readConfigDoc(fs, path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		if value, ok := scanConfigLineValue(fs, path, "dolt.auto-start:"); ok {
			return value == "false", nil
		}
		return false, err
	}
	if value, ok := configStringValue(mappingRoot(doc), "dolt.auto-start"); ok {
		return value == "false", nil
	}
	return false, nil
}

// ReadExportAuto returns the configured value of export.auto along with a
// presence indicator. ok=false means the key is absent from the config OR
// the value is not a recognized boolean (the upstream bd default is true).
// Used by gc to gate cleanup of stale .beads/issues.jsonl exports: when
// export.auto is explicitly false, the JSONL is a stale artifact that bd's
// auto-import-on-write path (sa-41j3kp) would otherwise reload on every
// write, stalling bd create for minutes on large datasets.
//
// Because this gates destructive cleanup, parsing is strict: only the
// boolean literals strconv.ParseBool accepts count as present. A garbage
// value (e.g. "yes", "off", "foo") returns ok=false so callers fall back
// to other gc-managed signals rather than mis-treating the scope as
// canonical.
//
// err is reserved for a config.yaml that exists but cannot be read, which
// may hide an explicit true, so callers can leave the JSONL alone on it. A
// file that reads but does not parse is line-scanned for the key instead;
// without a recognizable value it reports ok=false and a nil error.
func ReadExportAuto(fs fsys.FS, path string) (value bool, ok bool, err error) {
	doc, err := readConfigDoc(fs, path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, false, nil
		}
		if !isConfigParseError(err) {
			return false, false, err
		}
		data, readErr := fs.ReadFile(path)
		if readErr != nil {
			return false, false, readErr
		}
		value, ok = parseExportAuto(scanConfigLineValueFromData(data, "export.auto:"))
		return value, ok, nil
	}
	value, ok = parseExportAuto(configStringValue(mappingRoot(doc), "export.auto"))
	return value, ok, nil
}

// parseExportAuto applies ReadExportAuto's strict boolean parsing to a raw
// export.auto value: only strconv.ParseBool literals count as present.
func parseExportAuto(raw string, present bool) (value bool, ok bool) {
	if !present {
		return false, false
	}
	parsed, err := strconv.ParseBool(raw)
	return parsed, err == nil
}

// ReadDoltConfig reads the Dolt-specific GC config object from config.yaml.
func ReadDoltConfig(fs fsys.FS, path string) (DoltConfig, bool, error) {
	doc, err := readConfigDoc(fs, path)
	if err != nil {
		if os.IsNotExist(err) {
			return DoltConfig{}, false, nil
		}
		if data, readErr := fs.ReadFile(path); readErr == nil {
			if cfg, ok := readDoltConfigFromData(data); ok {
				return cfg, true, nil
			}
		}
		return DoltConfig{}, false, err
	}
	cfg := readDoltConfigFromRoot(mappingRoot(doc))
	return cfg, cfg.hasValues(), nil
}

// ReadEndpointStatus reads gc.endpoint_status when present.
func ReadEndpointStatus(fs fsys.FS, path string) (EndpointStatus, bool, error) {
	doc, err := readConfigDoc(fs, path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		if data, readErr := fs.ReadFile(path); readErr == nil {
			if value, ok := scanConfigLineValueFromData(data, "gc.endpoint_status:"); ok {
				status := EndpointStatus(value)
				switch status {
				case EndpointStatusVerified, EndpointStatusUnverified:
					return status, true, nil
				}
				return "", false, nil
			}
		}
		return "", false, err
	}
	if value, ok := configStringValue(mappingRoot(doc), "gc.endpoint_status"); ok {
		status := EndpointStatus(value)
		switch status {
		case EndpointStatusVerified, EndpointStatusUnverified:
			return status, true, nil
		}
	}
	return "", false, nil
}

// ReadConfigState reads canonical endpoint config from .beads/config.yaml.
func ReadConfigState(fs fsys.FS, path string) (ConfigState, bool, error) {
	doc, err := readConfigDoc(fs, path)
	if err != nil {
		if os.IsNotExist(err) {
			return ConfigState{}, false, nil
		}
		data, readErr := fs.ReadFile(path)
		if readErr != nil {
			return ConfigState{}, false, err
		}
		return readConfigStateFromData(data), true, nil
	}
	return readConfigStateFromRoot(mappingRoot(doc)), true, nil
}

// ScopeHasEndpointAuthority reports whether a scope config carries endpoint authority.
func ScopeHasEndpointAuthority(fs fsys.FS, scopeRoot string) bool {
	cfg, ok, err := ReadConfigState(fs, filepath.Join(scopeRoot, ".beads", "config.yaml"))
	if err != nil || !ok {
		return false
	}
	return ConfigHasEndpointAuthority(cfg)
}

// ReadDoltDatabase reads the pinned dolt_database from metadata.json.
func ReadDoltDatabase(fs fsys.FS, path string) (string, bool, error) {
	data, err := fs.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	var meta map[string]any
	if err := json.Unmarshal(data, &meta); err != nil {
		return "", false, nil
	}
	if value := trimmedString(meta["dolt_database"]); value != "" {
		return value, true, nil
	}
	return "", false, nil
}

// ReadDoltMode reports the dolt_mode recorded in metadata.json at path, if any.
//
// It is the tolerant reader ReadDoltDatabase is, for the same reason: a caller
// that is about to REWRITE this file needs to know what it is replacing even
// when the file would not survive full validation, and a rejection here would
// hide the change rather than report it. Malformed JSON and an absent file both
// report "no recorded mode" rather than an error.
func ReadDoltMode(fs fsys.FS, path string) (string, bool, error) {
	data, err := fs.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	var meta map[string]any
	if err := json.Unmarshal(data, &meta); err != nil {
		return "", false, nil
	}
	if value := trimmedString(meta["dolt_mode"]); value != "" {
		return value, true, nil
	}
	return "", false, nil
}

// ReadMetadataDoltDataDir reports the dolt_data_dir recorded in metadata.json
// at path, if any. Beads resolves this key relative to the scope's .beads
// directory (internal/doltserver physical_root.go, configfile.Config.DatabasePath)
// and uses it to root a scope's Dolt store somewhere other than
// <scope>/.beads/dolt. Same tolerant reader contract as ReadDoltMode.
//
// The value is trimmed, which suits gc's own writers: SetMetadataDoltDataDir
// trims before writing, so every value gc put there is already trimmed, and the
// callers that compare one against a path they built want the tidy form. A
// caller that has to resolve the same directory bd resolves must not trim —
// see ReadMetadataDoltDataDirRaw.
func ReadMetadataDoltDataDir(fs fsys.FS, path string) (string, bool, error) {
	value, ok, err := ReadMetadataDoltDataDirRaw(fs, path)
	if err != nil || !ok {
		return "", false, err
	}
	if trimmed := strings.TrimSpace(value); trimmed != "" {
		return trimmed, true, nil
	}
	return "", false, nil
}

// ReadMetadataDoltDataDirRaw reports dolt_data_dir exactly as metadata.json
// decodes it, whitespace included.
//
// beads takes the value as written: configfile.Config.GetDoltDataDir returns
// c.DoltDataDir straight off the decoded struct and DatabasePath joins it to
// .beads, so {"dolt_data_dir":" elsewhere/dolt"} roots a scope at
// "<.beads>/ elsewhere/dolt" — a directory whose name begins with a space. A
// reader that trims resolves "<.beads>/elsewhere/dolt" instead, finds no
// proxy.pid there, and reports no_record for a proxy that is serving. Same file
// as bd's config (configfile.ConfigFileName is "metadata.json"), so this is not
// a hypothetical second spelling of the key.
func ReadMetadataDoltDataDirRaw(fs fsys.FS, path string) (string, bool, error) {
	data, err := fs.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	var meta map[string]any
	if err := json.Unmarshal(data, &meta); err != nil {
		return "", false, nil
	}
	if value := decodedString(meta["dolt_data_dir"]); value != "" {
		return value, true, nil
	}
	return "", false, nil
}

// SetMetadataDoltDataDir records a relative dolt_data_dir in metadata.json,
// leaving every other key untouched.
//
// Relative is not a preference: beads' configfile.Config.Save silently drops an
// absolute dolt_data_dir, and `bd migrate` saves the config partway through the
// mode flip — an absolute value would vanish mid-migration and leave the scope
// rooted at an empty directory. Refuse rather than write one.
func SetMetadataDoltDataDir(fs fsys.FS, path, dataDir string) error {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return fmt.Errorf("empty dolt_data_dir for %s", path)
	}
	if filepath.IsAbs(dataDir) {
		return fmt.Errorf("dolt_data_dir %q for %s must be relative to the scope's .beads directory; beads drops absolute values on save", dataDir, path)
	}
	data, err := fs.ReadFile(path)
	if err != nil {
		return err
	}
	meta := map[string]any{}
	if err := json.Unmarshal(data, &meta); err != nil {
		return &MetadataParseError{Path: path, Reason: fmt.Sprintf("invalid metadata.json: %v", err)}
	}
	if trimmedString(meta["dolt_data_dir"]) == dataDir {
		return nil
	}
	meta["dolt_data_dir"] = dataDir
	encoded, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return fsys.WriteFileAtomic(fs, path, append(encoded, '\n'), canonicalScopeFilePerm(fs, path))
}

// ReadMetadataBackend reports the non-empty backend marker in metadata.json.
// Malformed JSON and an absent file report no marker so callers deciding
// whether to rewrite a scope can preserve their existing repair policy.
func ReadMetadataBackend(fs fsys.FS, path string) (string, bool, error) {
	data, err := fs.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	var meta map[string]any
	if err := json.Unmarshal(data, &meta); err != nil {
		return "", false, nil
	}
	if value := trimmedString(meta["backend"]); value != "" {
		return value, true, nil
	}
	return "", false, nil
}

// ScopeSelectsHTTPBackend reports whether scopeRoot's own .beads/metadata.json
// names the http backend (`bd connect`). It answers from the scope's own file
// only: an http workspace is never inherited, because bd resolves the remote
// target from the sidecar beside that file.
func ScopeSelectsHTTPBackend(fs fsys.FS, scopeRoot string) bool {
	if strings.TrimSpace(scopeRoot) == "" {
		return false
	}
	backend, ok, err := ReadMetadataBackend(fs, filepath.Join(scopeRoot, ".beads", "metadata.json"))
	return err == nil && ok && IsHTTPBackend(backend)
}

// LoadMetadataState parses .beads/metadata.json at path and returns the
// canonical MetadataState if the file exists and validates.
//
// Returns (zero, false, nil) when the file does not exist — callers decide
// whether absence is an error in their context (mirrors ReadIssuePrefix and
// ReadDoltDatabase). Returns a non-nil error for read failures other than
// ENOENT and for any of the E1–E2 rejection cases. Validation failures are
// wrapped in *MetadataParseError; callers may use errors.As to discriminate.
//
// Validation order is deterministic: the operator always sees the same
// top-most message when several things are wrong. Order is JSON parse (E1) →
// unknown backend (E2), and E2 is now the last rung: the rejections that once
// followed it all validated a connection shape for a backend gc no longer
// implements. Both remaining rungs are pinned by
// TestLoadMetadataStateRejectionOrderIsPinned.
//
// E2 asks the compiled backend-name registry (backend_bundle.go) rather than a
// literal allowlist, so its refusal enumerates what this build actually
// registers. An empty Backend is permitted — it is a registered name — and
// downstream consumers that need a backend must check state.Backend != ""
// themselves.
func LoadMetadataState(fs fsys.FS, path string) (MetadataState, bool, error) {
	data, err := fs.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return MetadataState{}, false, nil
		}
		return MetadataState{}, false, err
	}

	abs, absErr := filepath.Abs(path)
	if absErr != nil {
		abs = path
	}

	var state MetadataState
	if err := json.Unmarshal(data, &state); err != nil {
		return MetadataState{}, false, &MetadataParseError{
			Path:   abs,
			Reason: fmt.Sprintf("invalid metadata.json: %v", err),
		}
	}

	if err := RecognizeBackend(state.Backend); err != nil {
		return MetadataState{}, false, &MetadataParseError{Path: abs, Reason: err.Error(), Err: err}
	}

	return state, true, nil
}

// canonicalScopeFilePerm reports the mode a canonical-file rewrite must stamp
// on path.
//
// [fsys.WriteFileAtomic] publishes a fresh inode by rename, so it applies the
// mode it is handed rather than inheriting the replaced file's — unlike the
// truncate-in-place [fsys.FS.WriteFile] these writers used before, whose perm
// argument only takes effect on create. bd creates both .beads/config.yaml and
// .beads/metadata.json 0600 and re-saves metadata.json 0600 partway through
// `bd migrate`, so canonicalising a bd-created scope would otherwise widen
// those files to 0644 on every boot-door pass, every `gc rig set-endpoint`,
// and every migrate-proxied turn. Preserve whatever mode is already on disk;
// fall back to gc's own 0644 default only when the file does not exist yet.
func canonicalScopeFilePerm(fs fsys.FS, path string) os.FileMode {
	const defaultPerm os.FileMode = 0o644
	info, err := fs.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return defaultPerm
	}
	return info.Mode().Perm()
}

// EnsureCanonicalConfig rewrites config.yaml into canonical GC-managed form.
func EnsureCanonicalConfig(fs fsys.FS, path string, state ConfigState) (bool, error) {
	missing := false
	doc, err := readConfigDoc(fs, path)
	if err != nil {
		if isConfigParseError(err) {
			return ensureCanonicalConfigFallback(fs, path, state)
		}
		if !os.IsNotExist(err) {
			return false, err
		}
		missing = true
		doc = newConfigDoc()
	}

	root := mappingRoot(doc)
	existingPrefix, _ := configStringValue(root, "issue_prefix", "issue-prefix")
	prefix := strings.TrimSpace(state.IssuePrefix)
	if prefix == "" {
		prefix = existingPrefix
	}

	changed := missing
	if prefix != "" {
		changed = setString(root, "issue_prefix", prefix) || changed
		changed = setString(root, "issue-prefix", prefix) || changed
	}
	changed = setConfigBool(root, "dolt.auto-start", false) || changed
	doltConfig := readDoltConfigFromRoot(root)
	if state.Dolt.DisableEventFlush != nil {
		doltConfig.DisableEventFlush = state.Dolt.DisableEventFlush
	}
	if doltConfig.DisableEventFlush == nil {
		enabled := true
		doltConfig.DisableEventFlush = &enabled
	}
	changed = setNestedBool(root, "dolt", "disable-event-flush", *doltConfig.DisableEventFlush) || changed
	changed = deleteKeys(root, "dolt.disable-event-flush", "dolt.disable_event_flush") || changed
	// Managed beads default to disabling issues.jsonl auto-export because a
	// stale export can trigger bd's expensive import-on-write path. Preserve an
	// explicitly configured true, however: some cities intentionally commit
	// issues.jsonl for JSONL-based sharing. Absence and malformed values still
	// converge to the safe managed default.
	exportAuto := false
	if raw, ok := configStringValue(root, "export.auto"); ok {
		exportAuto, _ = strconv.ParseBool(raw)
	}
	changed = setConfigBool(root, "export.auto", exportAuto) || changed
	// Managed scopes back up through mol-dog-backup; bd's PersistentPostRun
	// auto-backup (the "backup_export" Dolt remote) is redundant and, when its
	// remote state breaks, stuck-loops and saturates the commit path — the
	// root cause of the 2026-06-08 town-wide wedge (ga-0eq). BD_BACKUP_ENABLED
	// env-var suppression only covers gc's own calls, so bake it in too.
	changed = setConfigBool(root, "backup.enabled", false) || changed
	if state.EndpointOrigin != "" {
		changed = setConfigString(root, "gc.endpoint_origin", string(state.EndpointOrigin)) || changed
	}
	if state.EndpointStatus != "" {
		changed = setConfigString(root, "gc.endpoint_status", string(state.EndpointStatus)) || changed
	}

	host := strings.TrimSpace(state.DoltHost)
	port := strings.TrimSpace(state.DoltPort)
	user := strings.TrimSpace(state.DoltUser)
	if host != "" {
		changed = setConfigString(root, "dolt.host", host) || changed
	} else {
		changed = deleteConfigKeys(root, "dolt.host") || changed
	}
	if port != "" {
		changed = setConfigPort(root, "dolt.port", port) || changed
	} else {
		changed = deleteConfigKeys(root, "dolt.port") || changed
	}
	socket := strings.TrimSpace(state.DoltSocket)
	if socket != "" {
		changed = setConfigString(root, "dolt.socket", socket) || changed
	} else {
		changed = deleteConfigKeys(root, "dolt.socket") || changed
	}
	if user != "" {
		changed = setConfigString(root, "dolt.user", user) || changed
	} else {
		changed = deleteConfigKeys(root, "dolt.user") || changed
	}

	if mode := strings.TrimSpace(state.DoltMode); mode != "" {
		changed = setConfigString(root, "dolt.mode", mode) || changed
	} else {
		// Same rule as host/port/socket/user: a canonical state that does not
		// set the mode means the key does not belong in the file. Leaving it
		// meant a scope bd had migrated to proxied-server kept gc's
		// pre-migration `dolt.mode: server` forever, with no writer able to
		// clear it.
		changed = deleteConfigKeys(root, "dolt.mode") || changed
	}

	if len(state.CustomTypes) > 0 {
		// Union with what's already on disk, never narrowing — pack/operator
		// custom types beyond the GC baseline must survive. The existing value
		// is read in either spelling (flat `types.custom:` or bd >= 1.3.1's
		// nested `types: {custom:}`) and written back flat.
		existing, _ := configStringValue(root, "types.custom")
		merged := MergeCustomTypes(parseCustomTypesValue(existing), state.CustomTypes)
		if len(merged) > 0 {
			changed = setConfigString(root, "types.custom", strings.Join(merged, ",")) || changed
		}
	}

	changed = deleteConfigKeys(root, deprecatedConfigKeys...) || changed
	if !changed {
		return false, nil
	}

	encoded, err := marshalConfigDoc(doc)
	if err != nil {
		return false, err
	}
	return true, fsys.WriteFileAtomic(fs, path, encoded, canonicalScopeFilePerm(fs, path))
}

// ScrubEmbeddedScopeConfig removes gc's own endpoint claims from config.yaml
// for a scope whose metadata.json records embedded Dolt storage, and writes
// nothing else.
//
// Such a scope is authoritative and not gc-managed (ga-p9iuv), and its
// config.yaml is bd's git-tracked file. bd answers the scope's vocabulary from
// the store, not from this file: the issue prefix from the config table, the
// custom types from the custom_types table ahead of the config row, with YAML
// only as the last fallback. So gc adds nothing here — no prefix (bd create
// reads YAML issue-prefix ahead of the store's, so a stamped prefix would
// override the store), no types.custom (never read while the store's table is
// populated; missing types are registered in the store through
// `bd config set`), and none of EnsureCanonicalConfig's endpoint, topology or
// policy keys. A missing file stays missing.
//
// What it does remove, in both the flat and bd's nested spelling, are the
// claims an earlier gc pass stamped and gc provably owns: the gc.endpoint_*
// namespace, a dolt.mode that contradicts the embedded metadata, and the
// dolt.host/port/socket/user mirror when gc's endpoint marker shows gc wrote
// that block. Policy keys (dolt.auto-start, dolt.disable-event-flush,
// export.auto, backup.enabled) and any prefix or types line are left exactly
// as found: gc cannot tell a value it wrote from an operator's. A clean file
// is therefore never rewritten.
//
// It returns the flat names of the claims it removed, in removal order, so the
// caller can say what it took out of a file it does not own; nil means nothing
// was written. A file that does not parse is left untouched rather than
// repaired.
func ScrubEmbeddedScopeConfig(fs fsys.FS, path string) ([]string, error) {
	doc, err := readConfigDoc(fs, path)
	if err != nil {
		if isConfigParseError(err) || os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	root := mappingRoot(doc)
	// The endpoint mirror is gc's only while gc's marker vouches for it, so
	// read the marker before the claims (the marker among them) come off.
	_, gcStampedEndpoint := configStringValue(root, "gc.endpoint_origin")
	claims := []string{"gc.endpoint_origin", "gc.endpoint_status"}
	if mode, ok := configStringValue(root, "dolt.mode"); ok && !strings.EqualFold(mode, "embedded") {
		claims = append(claims, "dolt.mode")
	}
	if gcStampedEndpoint {
		claims = append(claims, "dolt.host", "dolt.port", "dolt.socket", "dolt.user")
	}
	var removed []string
	for _, key := range claims {
		if deleteConfigKeys(root, key) {
			removed = append(removed, key)
		}
	}
	if len(removed) == 0 {
		return nil, nil
	}

	encoded, err := marshalConfigDoc(doc)
	if err != nil {
		return nil, err
	}
	if err := fsys.WriteFileAtomic(fs, path, encoded, canonicalScopeFilePerm(fs, path)); err != nil {
		return nil, err
	}
	return removed, nil
}

// EnsureCanonicalMetadata rewrites metadata.json into canonical GC-managed form.
func EnsureCanonicalMetadata(fs fsys.FS, path string, state MetadataState) (bool, error) {
	meta := map[string]any{}
	boundToPersistedServer := false
	data, err := fs.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &meta); err != nil {
			meta = map[string]any{}
		}
		_, boundToPersistedServer = persistedServerBinding(data)
	case os.IsNotExist(err):
	case err != nil:
		return false, err
	}

	changed := false
	defaults := map[string]string{
		"database":      strings.TrimSpace(state.Database),
		"backend":       strings.TrimSpace(state.Backend),
		"dolt_mode":     strings.TrimSpace(state.DoltMode),
		"dolt_database": strings.TrimSpace(state.DoltDatabase),
	}
	for key, want := range defaults {
		if want == "" {
			continue
		}
		if trimmedString(meta[key]) != want {
			meta[key] = want
			changed = true
		}
	}
	for _, key := range deprecatedMetadataKeys {
		if _, ok := meta[key]; ok {
			delete(meta, key)
			changed = true
		}
	}
	if !boundToPersistedServer {
		for _, key := range persistedServerBindingKeys {
			if _, ok := meta[key]; ok {
				delete(meta, key)
				changed = true
			}
		}
	}
	for _, key := range crossBackendKeysToScrub(strings.TrimSpace(state.Backend)) {
		if _, ok := meta[key]; ok {
			delete(meta, key)
			changed = true
		}
	}

	scopeRoot := filepath.Dir(filepath.Dir(filepath.Clean(path)))
	if projectID, ok, err := ReadProjectIdentity(fs, scopeRoot); err != nil {
		return false, err
	} else if ok && projectID != "" && trimmedString(meta["project_id"]) != projectID {
		meta["project_id"] = projectID
		changed = true
	}
	if !changed {
		return false, nil
	}

	encoded, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return false, err
	}
	encoded = append(encoded, '\n')
	return true, fsys.WriteFileAtomic(fs, path, encoded, canonicalScopeFilePerm(fs, path))
}

func ensureCanonicalConfigFallback(fs fsys.FS, path string, state ConfigState) (bool, error) {
	data, err := fs.ReadFile(path)
	if err != nil {
		return false, err
	}

	repairedLines, repaired := repairMalformedConfigLines(strings.Split(string(data), "\n"))
	if repaired {
		data = []byte(strings.Join(repairedLines, "\n"))
	}

	prefix := strings.TrimSpace(state.IssuePrefix)
	if prefix == "" {
		if existing, ok := scanConfigLineValueFromData(data, "issue_prefix:", "issue-prefix:"); ok {
			prefix = existing
		}
	}

	exportAuto := false
	if raw, ok := scanConfigLineValueFromData(data, "export.auto:"); ok {
		exportAuto, _ = strconv.ParseBool(raw)
	}
	replacements := map[string]string{
		"dolt.auto-start": "dolt.auto-start: false",
		"export.auto":     "export.auto: " + strconv.FormatBool(exportAuto),
		"backup.enabled":  "backup.enabled: false",
	}
	if prefix != "" {
		replacements["issue_prefix"] = "issue_prefix: " + prefix
		replacements["issue-prefix"] = "issue-prefix: " + prefix
	}
	if state.EndpointOrigin != "" {
		replacements["gc.endpoint_origin"] = "gc.endpoint_origin: " + string(state.EndpointOrigin)
	}
	if state.EndpointStatus != "" {
		replacements["gc.endpoint_status"] = "gc.endpoint_status: " + string(state.EndpointStatus)
	}

	host := strings.TrimSpace(state.DoltHost)
	port := strings.TrimSpace(state.DoltPort)
	user := strings.TrimSpace(state.DoltUser)
	deletions := map[string]struct{}{
		"dolt.password":            {},
		"dolt.disable-event-flush": {},
		"dolt.disable_event_flush": {},
		"dolt_port":                {},
		"dolt_server_port":         {},
	}
	if host != "" {
		replacements["dolt.host"] = "dolt.host: " + host
	} else {
		deletions["dolt.host"] = struct{}{}
	}
	if port != "" {
		replacements["dolt.port"] = "dolt.port: " + port
	} else {
		deletions["dolt.port"] = struct{}{}
	}
	if user != "" {
		replacements["dolt.user"] = "dolt.user: " + user
	} else {
		deletions["dolt.user"] = struct{}{}
	}
	if mode := strings.TrimSpace(state.DoltMode); mode != "" {
		replacements["dolt.mode"] = "dolt.mode: " + mode
	} else {
		deletions["dolt.mode"] = struct{}{}
	}
	if len(state.CustomTypes) > 0 {
		// Same never-narrow union as the main path, but sourced from the raw
		// (post-repair) bytes: bd init emits a glued `sync.remote: "…"types.custom: …`
		// line that routes here, and the shell's ensure_types_custom_in_yaml
		// unioned regardless of YAML validity — so the fallback must too.
		existing, _ := scanConfigLineValueFromData(data, "types.custom:")
		if merged := MergeCustomTypes(parseCustomTypesValue(existing), state.CustomTypes); len(merged) > 0 {
			replacements["types.custom"] = "types.custom: " + strings.Join(merged, ",")
		}
	}
	disableEventFlush := doltDisableEventFlushFallbackValue(data, state)

	// Every dotted key this pass writes or removes is gc's, so its nested
	// spelling (bd >= 1.3.1) goes too; the flat line written below is then the
	// only answer. The nested dolt.disable-event-flush is gc's canonical
	// spelling and is handled by ensureFallbackNestedDoltDisableEventFlush.
	owned := make(map[string]struct{}, len(replacements)+len(deletions))
	for key := range replacements {
		owned[key] = struct{}{}
	}
	for key := range deletions {
		owned[key] = struct{}{}
	}
	delete(owned, "dolt.disable-event-flush")
	delete(owned, "dolt.disable_event_flush")
	lines, nestedDropped := dropFallbackNestedKeys(strings.Split(string(data), "\n"), owned)

	out := make([]string, 0, len(lines)+len(replacements))
	seen := make(map[string]bool, len(replacements))
	changed := repaired || nestedDropped

	lastTopLevelIndex := lastTopLevelKeyIndex(lines)

	for i, line := range lines {
		key, _, ok := topLevelConfigLine(line)
		if !ok {
			out = append(out, line)
			continue
		}
		if _, drop := deletions[key]; drop {
			changed = true
			continue
		}
		want, manage := replacements[key]
		if !manage {
			// When fallback rewrites malformed input, keep YAML's
			// last-write-wins semantics for duplicate top-level keys.
			if key != "" && i != lastTopLevelIndex[key] {
				changed = true
				continue
			}
			out = append(out, line)
			continue
		}
		if seen[key] {
			changed = true
			continue
		}
		seen[key] = true
		if strings.TrimSpace(line) != want {
			out = append(out, want)
			changed = true
			continue
		}
		out = append(out, line)
	}

	orderedKeys := []string{
		"issue_prefix",
		"issue-prefix",
		"dolt.auto-start",
		"export.auto",
		"backup.enabled",
		"gc.endpoint_origin",
		"gc.endpoint_status",
		"dolt.host",
		"dolt.port",
		"dolt.socket",
		"dolt.user",
		"dolt.mode",
		"types.custom",
	}
	for _, key := range orderedKeys {
		want, ok := replacements[key]
		if !ok || seen[key] {
			continue
		}
		out = append(out, want)
		changed = true
	}
	var doltChanged bool
	out, doltChanged = ensureFallbackNestedDoltDisableEventFlush(out, disableEventFlush)
	changed = doltChanged || changed

	if !changed {
		return false, nil
	}
	if len(out) == 0 || strings.TrimSpace(out[len(out)-1]) != "" {
		out = append(out, "")
	}
	return true, fsys.WriteFileAtomic(fs, path, []byte(strings.Join(out, "\n")), canonicalScopeFilePerm(fs, path))
}

// parseCustomTypesValue splits a raw `types.custom` value ("a,b,c") into
// trimmed, unquoted, non-empty entries. A blank value yields nil.
//
// Quote stripping matters for the malformed-YAML fallback path, which scans
// raw bytes rather than YAML-unquoted node values: a quoted `types.custom:
// "alpha,beta"` line splits on the comma into `"alpha` and `beta"`, so each
// entry must have its quote characters removed before comparison — otherwise
// the union never matches the required set and re-appends corrupted duplicates.
// Mirrors the deleted shell function's `gsub(/"/, "", t)`.
func parseCustomTypesValue(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(strings.ReplaceAll(p, `"`, "")); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// MergeCustomTypes returns the union of current and required, current entries
// first (preserving on-disk order), then any required entries not already
// present. Empty/whitespace-only entries are dropped and duplicates removed.
// Current-first ordering matches the shell's former merge, so re-running
// against an unchanged set produces the identical value and setString
// short-circuits (no mtime churn). Exported so higher layers (e.g. doctor)
// share this one implementation rather than duplicating the union algorithm.
func MergeCustomTypes(current, required []string) []string {
	seen := make(map[string]bool, len(current)+len(required))
	merged := make([]string, 0, len(current)+len(required))
	add := func(list []string) {
		for _, t := range list {
			t = strings.TrimSpace(t)
			if t == "" || seen[t] {
				continue
			}
			seen[t] = true
			merged = append(merged, t)
		}
	}
	add(current)
	add(required)
	return merged
}

func isConfigParseError(err error) bool {
	var target *configParseError
	return errors.As(err, &target)
}

func newConfigDoc() *yaml.Node {
	return &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
}

func readConfigDoc(fs fsys.FS, path string) (*yaml.Node, error) {
	data, err := fs.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return newConfigDoc(), nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, &configParseError{path: path, err: err}
	}
	if len(doc.Content) == 0 {
		return newConfigDoc(), nil
	}
	if doc.Content[0].Kind != yaml.MappingNode {
		return nil, &configParseError{path: path, err: fmt.Errorf("root must be a mapping")}
	}
	return &doc, nil
}

func marshalConfigDoc(doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func mappingRoot(doc *yaml.Node) *yaml.Node {
	if doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 {
		return doc.Content[0]
	}
	return doc
}

func configStringValue(root *yaml.Node, keys ...string) (string, bool) {
	for _, key := range keys {
		if node := findConfigValue(root, key); node != nil {
			if value := strings.TrimSpace(node.Value); value != "" {
				return value, true
			}
		}
	}
	return "", false
}

func configBoolValue(root *yaml.Node, keys ...string) (bool, bool) {
	if value, ok := configStringValue(root, keys...); ok {
		parsed, err := strconv.ParseBool(value)
		if err == nil {
			return parsed, true
		}
	}
	return false, false
}

func nestedConfigBoolValue(root *yaml.Node, section string, keys ...string) (bool, bool) {
	sectionNode := findValue(root, section)
	if sectionNode == nil || sectionNode.Kind != yaml.MappingNode {
		return false, false
	}
	return configBoolValue(sectionNode, keys...)
}

func scanConfigLineValue(fs fsys.FS, path string, prefixes ...string) (string, bool) {
	data, err := fs.ReadFile(path)
	if err != nil {
		return "", false
	}
	return scanConfigLineValueFromData(data, prefixes...)
}

// scanConfigLineValueFromData is the line-scanning twin of configStringValue
// for a config.yaml that does not parse. Each prefix is a "key:" spelling; a
// dotted key is also found in its nested spelling (a "dolt:" section holding
// "host:"), which is how bd >= 1.3.1 writes one. The flat spelling wins when
// both are present, the same precedence findConfigValue applies.
func scanConfigLineValueFromData(data []byte, prefixes ...string) (string, bool) {
	for _, line := range strings.Split(string(data), string(rune(10))) {
		key, value, ok := topLevelConfigLine(line)
		if !ok {
			continue
		}
		candidate := key + ":"
		for _, prefix := range prefixes {
			if candidate == prefix && value != "" {
				return value, true
			}
		}
	}
	for _, prefix := range prefixes {
		section, field, dotted := strings.Cut(strings.TrimSuffix(prefix, ":"), ".")
		if !dotted || strings.Contains(field, ".") {
			continue
		}
		if value, ok := scanNestedConfigLineValueFromData(data, section, field); ok {
			return value, true
		}
	}
	return "", false
}

func scanConfigBoolValueFromData(data []byte, prefixes ...string) (bool, bool) {
	if raw, ok := scanConfigLineValueFromData(data, prefixes...); ok {
		parsed, err := strconv.ParseBool(raw)
		if err == nil {
			return parsed, true
		}
	}
	return false, false
}

func scanNestedConfigBoolValueFromData(data []byte, section string, keys ...string) (bool, bool) {
	if raw, ok := scanNestedConfigLineValueFromData(data, section, keys...); ok {
		parsed, err := strconv.ParseBool(raw)
		if err == nil {
			return parsed, true
		}
	}
	return false, false
}

func scanNestedConfigLineValueFromData(data []byte, section string, keys ...string) (string, bool) {
	inSection := false
	childIndent := -1
	for _, line := range strings.Split(string(data), string(rune(10))) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.TrimLeft(line, " \t") == line {
			key, value, ok := topLevelConfigLine(line)
			inSection = ok && key == section && value == ""
			childIndent = -1
			continue
		}
		if !inSection {
			continue
		}
		// Only direct children of the section count; a deeper mapping that
		// reuses a field name is not the key.
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if childIndent == -1 {
			childIndent = indent
		}
		if indent != childIndent {
			continue
		}
		key, value, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		for _, want := range keys {
			if key == want {
				return value, true
			}
		}
	}
	return "", false
}

func readConfigStateFromData(data []byte) ConfigState {
	return ConfigState{
		IssuePrefix:    scanConfigValueFromData(data, "issue_prefix:", "issue-prefix:"),
		EndpointOrigin: endpointOriginValue(scanConfigValueFromData(data, "gc.endpoint_origin:")),
		EndpointStatus: endpointStatusValue(scanConfigValueFromData(data, "gc.endpoint_status:")),
		DoltHost:       scanConfigValueFromData(data, "dolt.host:"),
		DoltPort:       scanConfigValueFromData(data, "dolt.port:"),
		DoltSocket:     scanConfigValueFromData(data, "dolt.socket:"),
		DoltUser:       scanConfigValueFromData(data, "dolt.user:"),
		DoltMode:       scanConfigValueFromData(data, "dolt.mode:"),
		Dolt:           readDoltConfigFromDataOrEmpty(data),
	}
}

func readConfigStateFromRoot(root *yaml.Node) ConfigState {
	return ConfigState{
		IssuePrefix:    configValue(root, "issue_prefix", "issue-prefix"),
		EndpointOrigin: endpointOriginValue(configValue(root, "gc.endpoint_origin")),
		EndpointStatus: endpointStatusValue(configValue(root, "gc.endpoint_status")),
		DoltHost:       configValue(root, "dolt.host"),
		DoltPort:       configValue(root, "dolt.port"),
		DoltSocket:     configValue(root, "dolt.socket"),
		DoltUser:       configValue(root, "dolt.user"),
		DoltMode:       configValue(root, "dolt.mode"),
		Dolt:           readDoltConfigFromRoot(root),
	}
}

func readDoltConfigFromRoot(root *yaml.Node) DoltConfig {
	var cfg DoltConfig
	if value, ok := nestedConfigBoolValue(root, "dolt", "disable-event-flush", "disable_event_flush"); ok {
		cfg.DisableEventFlush = &value
		return cfg
	}
	if value, ok := configBoolValue(root, "dolt.disable-event-flush", "dolt.disable_event_flush"); ok {
		cfg.DisableEventFlush = &value
	}
	return cfg
}

func readDoltConfigFromData(data []byte) (DoltConfig, bool) {
	cfg := readDoltConfigFromDataOrEmpty(data)
	return cfg, cfg.hasValues()
}

func readDoltConfigFromDataOrEmpty(data []byte) DoltConfig {
	var cfg DoltConfig
	if value, ok := scanNestedConfigBoolValueFromData(data, "dolt", "disable-event-flush", "disable_event_flush"); ok {
		cfg.DisableEventFlush = &value
		return cfg
	}
	if value, ok := scanConfigBoolValueFromData(data, "dolt.disable-event-flush:", "dolt.disable_event_flush:"); ok {
		cfg.DisableEventFlush = &value
	}
	return cfg
}

func (c DoltConfig) hasValues() bool {
	return c.DisableEventFlush != nil
}

func doltDisableEventFlushFallbackValue(data []byte, state ConfigState) bool {
	if state.Dolt.DisableEventFlush != nil {
		return *state.Dolt.DisableEventFlush
	}
	if cfg, ok := readDoltConfigFromData(data); ok && cfg.DisableEventFlush != nil {
		return *cfg.DisableEventFlush
	}
	return true
}

func configValue(root *yaml.Node, keys ...string) string {
	value, _ := configStringValue(root, keys...)
	return value
}

func scanConfigValueFromData(data []byte, prefixes ...string) string {
	value, _ := scanConfigLineValueFromData(data, prefixes...)
	return value
}

func topLevelConfigLine(line string) (key, value string, ok bool) {
	if strings.TrimSpace(line) == "" {
		return "", "", false
	}
	if strings.TrimLeft(line, " 	") != line {
		return "", "", false
	}
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "#") {
		return "", "", false
	}
	key, value, ok = strings.Cut(trimmed, ":")
	if !ok {
		return "", "", false
	}
	return strings.TrimSpace(key), strings.TrimSpace(value), true
}

func ensureFallbackNestedDoltDisableEventFlush(lines []string, value bool) ([]string, bool) {
	want := "  disable-event-flush: " + boolString(value)
	sectionIndex := -1
	for i, line := range lines {
		key, _, ok := topLevelConfigLine(line)
		if ok && key == "dolt" {
			sectionIndex = i
		}
	}
	if sectionIndex == -1 {
		return append(lines, "dolt:", want), true
	}

	sectionEnd := len(lines)
	for i := sectionIndex + 1; i < len(lines); i++ {
		if _, _, ok := topLevelConfigLine(lines[i]); ok {
			sectionEnd = i
			break
		}
	}

	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[:sectionIndex]...)
	changed := false
	if strings.TrimSpace(lines[sectionIndex]) != "dolt:" {
		out = append(out, "dolt:")
		changed = true
	} else {
		out = append(out, lines[sectionIndex])
	}

	seen := false
	for _, line := range lines[sectionIndex+1 : sectionEnd] {
		key, ok := nestedConfigLineKey(line)
		if ok && (key == "disable-event-flush" || key == "disable_event_flush") {
			if seen {
				changed = true
				continue
			}
			seen = true
			if line != want {
				out = append(out, want)
				changed = true
				continue
			}
		}
		out = append(out, line)
	}
	if !seen {
		out = append(out, want)
		changed = true
	}
	out = append(out, lines[sectionEnd:]...)
	return out, changed
}

// dropFallbackNestedKeys removes, line by line, the nested spelling of each
// dotted key in keys: a direct child `field:` line of a top-level `section:`
// line with no inline value. Only children at the section's first indent are
// considered, so a deeper mapping that happens to reuse a field name is kept.
// A section left with no child lines is removed with them.
func dropFallbackNestedKeys(lines []string, keys map[string]struct{}) ([]string, bool) {
	if len(keys) == 0 {
		return lines, false
	}
	out := make([]string, 0, len(lines))
	changed := false
	section := ""
	sectionIndex := -1
	sectionChildren := 0
	sectionDropped := false
	childIndent := -1
	closeSection := func() {
		if sectionIndex >= 0 && sectionDropped && sectionChildren == 0 {
			out = append(out[:sectionIndex], out[sectionIndex+1:]...)
		}
		section, sectionIndex, sectionChildren, sectionDropped, childIndent = "", -1, 0, false, -1
	}
	for _, line := range lines {
		if key, value, ok := topLevelConfigLine(line); ok {
			closeSection()
			if value == "" {
				section = key
				sectionIndex = len(out)
			}
			out = append(out, line)
			continue
		}
		if section == "" {
			out = append(out, line)
			continue
		}
		field, ok := nestedConfigLineKey(line)
		if !ok {
			out = append(out, line)
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if childIndent == -1 {
			childIndent = indent
		}
		if indent == childIndent {
			if _, drop := keys[section+"."+field]; drop {
				changed = true
				sectionDropped = true
				continue
			}
		}
		sectionChildren++
		out = append(out, line)
	}
	closeSection()
	return out, changed
}

func nestedConfigLineKey(line string) (string, bool) {
	if strings.TrimLeft(line, " \t") == line {
		return "", false
	}
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", false
	}
	key, _, ok := strings.Cut(trimmed, ":")
	if !ok {
		return "", false
	}
	return strings.TrimSpace(key), true
}

func endpointOriginValue(value string) EndpointOrigin {
	origin := EndpointOrigin(strings.TrimSpace(value))
	switch origin {
	case EndpointOriginManagedCity, EndpointOriginCityCanonical, EndpointOriginInheritedCity, EndpointOriginExplicit:
		return origin
	default:
		return ""
	}
}

func endpointStatusValue(value string) EndpointStatus {
	status := EndpointStatus(strings.TrimSpace(value))
	switch status {
	case EndpointStatusVerified, EndpointStatusUnverified:
		return status
	default:
		return ""
	}
}

func findValue(root *yaml.Node, key string) *yaml.Node {
	if root == nil || root.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == key {
			return root.Content[i+1]
		}
	}
	return nil
}

// findConfigValue resolves a bd config key in either spelling bd reads: the
// flat dotted key (`dolt.host: x`, what gc and bd <= 1.3.0 write) or the nested
// path (`dolt:` / `  host: x`, what bd >= 1.3.1 writes on `bd config set`).
// The flat spelling wins when both are present, matching bd's main resolution
// paths: viper tries the longest key prefix first, and bd's WorkspaceYamlValue /
// readYamlValueAtPath check the flat key before walking the path. Not every bd
// reader agrees: config.GetStringFromDir walks the nested path only (bootstrap's
// dolt.port, dolt.shared-server, the library's dolt.auto-start fallback), so a
// flat-only key gc writes is invisible to it. Those reads are outranked by the
// env and metadata gc supplies; nested is the one spelling every bd reader sees.
func findConfigValue(root *yaml.Node, key string) *yaml.Node {
	if node := findValue(root, key); node != nil {
		return node
	}
	parts := strings.Split(key, ".")
	if len(parts) < 2 {
		return nil
	}
	node := root
	for _, part := range parts {
		node = findValue(node, part)
		if node == nil {
			return nil
		}
	}
	return node
}

// deleteNestedConfigKeys removes the nested spelling of each dotted key (the
// `host:` under `dolt:` for "dolt.host"), dropping a section it leaves empty.
// Flat keys are deleteKeys' job. A writer that owns a key clears both
// spellings so bd, which reads either, never sees a value gc meant to replace
// or remove.
func deleteNestedConfigKeys(root *yaml.Node, keys ...string) bool {
	changed := false
	for _, key := range keys {
		parts := strings.Split(key, ".")
		if len(parts) < 2 {
			continue
		}
		changed = deleteNestedPath(root, parts) || changed
	}
	return changed
}

func deleteNestedPath(root *yaml.Node, parts []string) bool {
	if len(parts) == 1 {
		return deleteKeys(root, parts[0])
	}
	section := findValue(root, parts[0])
	if section == nil || section.Kind != yaml.MappingNode {
		return false
	}
	if !deleteNestedPath(section, parts[1:]) {
		return false
	}
	if len(section.Content) == 0 {
		deleteKeys(root, parts[0])
	}
	return true
}

// setConfigString, setConfigBool and setConfigPort write a dotted key in gc's
// flat spelling and clear any nested spelling of the same key, so the file
// carries exactly one answer for it.
func setConfigString(root *yaml.Node, key, value string) bool {
	changed := setString(root, key, value)
	return deleteNestedConfigKeys(root, key) || changed
}

func setConfigBool(root *yaml.Node, key string, value bool) bool {
	changed := setBool(root, key, value)
	return deleteNestedConfigKeys(root, key) || changed
}

func setConfigPort(root *yaml.Node, key, value string) bool {
	changed := setPort(root, key, value)
	return deleteNestedConfigKeys(root, key) || changed
}

// deleteConfigKeys removes each key in both its flat and nested spelling.
func deleteConfigKeys(root *yaml.Node, keys ...string) bool {
	changed := deleteKeys(root, keys...)
	return deleteNestedConfigKeys(root, keys...) || changed
}

func setNestedBool(root *yaml.Node, section, key string, value bool) bool {
	sectionNode := findValue(root, section)
	changed := false
	if sectionNode == nil || sectionNode.Kind != yaml.MappingNode {
		sectionNode = &yaml.Node{Kind: yaml.MappingNode}
		changed = setMapping(root, section, sectionNode) || changed
	}
	return setBool(sectionNode, key, value) || changed
}

func setMapping(root *yaml.Node, key string, value *yaml.Node) bool {
	if root == nil || root.Kind != yaml.MappingNode {
		return false
	}
	out := make([]*yaml.Node, 0, len(root.Content))
	seen := false
	changed := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != key {
			out = append(out, root.Content[i], root.Content[i+1])
			continue
		}
		if seen {
			changed = true
			continue
		}
		seen = true
		if root.Content[i+1] != value {
			changed = true
		}
		out = append(out, root.Content[i], value)
	}
	if seen {
		if changed {
			root.Content = out
		}
		return changed
	}
	root.Content = append(root.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		value,
	)
	return true
}

func setString(root *yaml.Node, key, value string) bool {
	return setScalar(root, key, value, "!!str")
}

func boolString(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func setBool(root *yaml.Node, key string, value bool) bool {
	if value {
		return setScalar(root, key, "true", "!!bool")
	}
	return setScalar(root, key, "false", "!!bool")
}

func setPort(root *yaml.Node, key, value string) bool {
	if _, err := strconv.Atoi(value); err == nil {
		return setScalar(root, key, value, "!!int")
	}
	return setScalar(root, key, value, "!!str")
}

func setScalar(root *yaml.Node, key, value, tag string) bool {
	if root == nil || root.Kind != yaml.MappingNode {
		return false
	}
	out := make([]*yaml.Node, 0, len(root.Content))
	seen := false
	changed := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != key {
			out = append(out, root.Content[i], root.Content[i+1])
			continue
		}
		if seen {
			changed = true
			continue
		}
		seen = true
		current := root.Content[i+1]
		if current.Kind != yaml.ScalarNode || current.Value != value || current.Tag != tag {
			current = &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value}
			changed = true
		}
		out = append(out, root.Content[i], current)
	}
	if seen {
		if changed {
			root.Content = out
		}
		return changed
	}
	root.Content = append(root.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value},
	)
	return true
}

func deleteKeys(root *yaml.Node, keys ...string) bool {
	if root == nil || root.Kind != yaml.MappingNode || len(keys) == 0 {
		return false
	}
	set := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		set[key] = struct{}{}
	}
	out := make([]*yaml.Node, 0, len(root.Content))
	changed := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		if _, ok := set[root.Content[i].Value]; ok {
			changed = true
			continue
		}
		out = append(out, root.Content[i], root.Content[i+1])
	}
	if changed {
		root.Content = out
	}
	return changed
}

func trimmedString(value any) string {
	return strings.TrimSpace(decodedString(value))
}

// decodedString renders a decoded JSON value as the string beads would have in
// the corresponding struct field, without trimming: a caller resolving a path
// beads resolves has to keep the whitespace beads keeps.
func decodedString(value any) string {
	rendered := fmt.Sprint(value)
	if strings.TrimSpace(rendered) == "<nil>" {
		return ""
	}
	return rendered
}

// repairMalformedConfigLines splits top-level config lines that have been
// glued together by an upstream writer that forgot a trailing newline.
// Returns the (possibly-expanded) line slice and a flag indicating whether
// any line was split.
//
// Concretely this handles the ga-um7 reproducer: `bd init` against a git
// repo can leave a line like
//
//	sync.remote: "<url>"types.custom: <value>
//
// which would otherwise trip the YAML parser and survive the line-based
// fallback unchanged.
func repairMalformedConfigLines(lines []string) ([]string, bool) {
	out := make([]string, 0, len(lines))
	changed := false
	for _, line := range lines {
		parts := splitGluedConfigLine(line)
		if len(parts) > 1 {
			changed = true
		}
		out = append(out, parts...)
	}
	return out, changed
}

// splitGluedConfigLine recursively splits a top-level config line that
// contains a quoted-string value immediately followed by another top-level
// key. Returns the original line as a one-element slice when no split is
// possible.
func splitGluedConfigLine(line string) []string {
	trimmedLeft := strings.TrimLeft(line, " \t")
	if trimmedLeft != line || strings.HasPrefix(trimmedLeft, "#") {
		return []string{line}
	}
	colon := strings.Index(line, ":")
	if colon <= 0 {
		return []string{line}
	}
	rest := line[colon+1:]
	quoteStart := strings.Index(rest, `"`)
	if quoteStart < 0 {
		return []string{line}
	}
	quoteEnd := strings.Index(rest[quoteStart+1:], `"`)
	if quoteEnd < 0 {
		return []string{line}
	}
	afterQuote := quoteStart + 1 + quoteEnd + 1
	tail := strings.TrimLeft(rest[afterQuote:], " \t")
	if !looksLikeTopLevelKeyStart(tail) {
		return []string{line}
	}
	head := line[:colon+1+afterQuote]
	// The tail may itself glue another key; recurse so chains of
	// missing-newline writes all get split apart.
	return append([]string{head}, splitGluedConfigLine(tail)...)
}

// looksLikeTopLevelKeyStart reports whether s begins with a YAML-style
// top-level key followed by a colon (e.g. `types.custom: value`).
func looksLikeTopLevelKeyStart(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == ':' {
			return i > 0
		}
		if !isYamlKeyRune(r) {
			return false
		}
	}
	return false
}

func isYamlKeyRune(r rune) bool {
	// This is intentionally a narrow .beads/config.yaml repair heuristic,
	// not a general YAML key parser.
	switch {
	case r >= 'a' && r <= 'z':
		return true
	case r >= 'A' && r <= 'Z':
		return true
	case r >= '0' && r <= '9':
		return true
	case r == '.' || r == '-' || r == '_':
		return true
	default:
		return false
	}
}

// lastTopLevelKeyIndex returns a map from top-level key name to the index
// of its final occurrence in lines. Used by the fallback writer to drop
// earlier duplicates so YAML last-write-wins semantics survive a rewrite.
func lastTopLevelKeyIndex(lines []string) map[string]int {
	last := make(map[string]int, len(lines))
	for i, line := range lines {
		if key, _, ok := topLevelConfigLine(line); ok {
			if key == "" {
				continue
			}
			last[key] = i
		}
	}
	return last
}

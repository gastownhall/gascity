package k8s

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
	"gopkg.in/yaml.v3"
)

// The store projection is the portable part of a rig's task-store identity:
// the three .beads files a pod needs to bind to the rig's existing ledger. It
// is deny by default. Every emitted byte is rendered from a validated, parsed
// value, never copied from the source, so credentials, the server binding and
// unknown keys cannot ride along. Widening the allow-lists below is an
// explicit design amendment plus a test.

// storeProjectionMaxFileBytes caps each source file read for the projection.
const storeProjectionMaxFileBytes = 1 << 20

// Projected file names, relative to a store's .beads directory. The identity
// file's name comes from the contract package, the one place allowed to spell it.
const (
	projectedMetadataFile = "metadata.json"
	projectedConfigFile   = "config.yaml"
)

var projectedIdentityFile = filepath.Base(contract.ProjectIdentityPath(""))

// The refusal sentinels, one per rule. Each is distinct so a caller can tell
// the rules apart with errors.Is, and each carries only fixed text.
var (
	errStoreProjectionR01 = errors.New("R01: the store root must resolve to a strict descendant of the city")
	errStoreProjectionR02 = errors.New("R02: the store's .beads must be a real directory")
	errStoreProjectionR03 = errors.New("R03: a .beads/redirect means the store lives elsewhere")
	errStoreProjectionR04 = errors.New("R04: the file must be a regular, non-symlink file of at most 1 MiB")
	errStoreProjectionR05 = errors.New("R05: metadata.json must be a dolt server binding with a database")
	errStoreProjectionR06 = errors.New("R06: config.yaml must hold one non-empty issue prefix and only scalar server settings")
	errStoreProjectionR07 = errors.New("R07: the project identity file must hold one id the shared contract accepts and metadata agrees with")
	errStoreProjectionR08 = errors.New("R08: GC_BEADS_PREFIX differs from the store's own prefix")
	errStoreProjectionR09 = errors.New("R09: BEADS_DIR does not select the store's own .beads")
)

// projectedConfigKeys are the only config.yaml keys the projection emits.
var projectedConfigKeys = map[string]bool{
	"issue_prefix": true, "issue-prefix": true, "types.custom": true, "dolt.mode": true,
}

// projectedMetadata is the metadata.json allow-list. The struct's field order
// fixes the output key order.
type projectedMetadata struct {
	Backend      string `json:"backend"`
	Database     string `json:"database,omitempty"`
	DoltDatabase string `json:"dolt_database"`
	DoltMode     string `json:"dolt_mode"`
	ProjectID    string `json:"project_id,omitempty"`
}

// rigStoreStageEligible returns the controller store root and true only when
// the session needs its rig's store projected into the pod: not prebaked, a
// city and a projected Dolt endpoint, staging already running, a store root
// strictly inside the city, and a workdir copy that does not already carry
// that store's .beads. The root comes from the explicit session contract
// (controllerStoreRoot); nothing searches upward from the workdir. A malformed
// Dolt endpoint is not eligible here; validateStagedLedgerInput reports it.
func rigStoreStageEligible(cfg runtime.Config, prebaked bool, managedHost, managedPort string) (string, bool) {
	ctrlCity := cfg.Env["GC_CITY"]
	if prebaked || ctrlCity == "" {
		return "", false
	}
	if projected, err := projectedPodDoltEnv(cfg.Env, managedHost, managedPort); err != nil || len(projected) == 0 {
		return "", false
	}
	if !needsStaging(cfg, ctrlCity) {
		return "", false
	}
	store := controllerStoreRoot(cfg)
	if _, ok := relativeCityWorkDir(ctrlCity, store); !ok || workDirCarriesStore(cfg.WorkDir, ctrlCity, store) {
		return "", false
	}
	return store, true
}

// workDirCarriesStore reports whether the unfiltered workdir copy would
// already carry the store's .beads: a workdir other than the city that is the
// store root or contains it.
func workDirCarriesStore(workDir, ctrlCity, store string) bool {
	if workDir == "" || filepath.Clean(workDir) == filepath.Clean(ctrlCity) {
		return false
	}
	if filepath.Clean(workDir) == filepath.Clean(store) {
		return true
	}
	_, inside := relativeCityWorkDir(workDir, store)
	return inside
}

// readStoreProjection reads, validates and renders the session's rig store
// identity. It returns the three files keyed by their store-relative path
// (".beads/metadata.json" and so on), all intended for mode 0644. Any refusal
// returns no files and an error matching exactly one errStoreProjectionRxx.
// Nothing is ever written under the controller's tree; the one scratch
// directory it creates is removed before it returns.
func readStoreProjection(cfg runtime.Config) (map[string][]byte, error) {
	scope, err := resolveProjectionScope(cfg)
	if err != nil {
		return nil, err
	}
	raw := make(map[string][]byte, 3)
	for _, name := range []string{projectedMetadataFile, projectedIdentityFile, projectedConfigFile} {
		if raw[name], err = scope.readFile(name); err != nil {
			return nil, err
		}
	}
	meta, err := scope.metadata(raw[projectedMetadataFile])
	if err != nil {
		return nil, err
	}
	prefix, config, err := scope.config(raw[projectedConfigFile])
	if err != nil {
		return nil, err
	}
	identity, err := scope.identity(meta)
	if err != nil {
		return nil, err
	}
	if want := strings.TrimSpace(cfg.Env["GC_BEADS_PREFIX"]); want != "" && want != prefix {
		return nil, scope.refuse(errStoreProjectionR08, projectedConfigFile, "session prefix names another store")
	}
	if dir := strings.TrimSpace(cfg.Env["BEADS_DIR"]); dir != "" && filepath.Clean(dir) != filepath.Join(filepath.Clean(scope.name), ".beads") {
		return nil, scope.refuse(errStoreProjectionR09, ".beads", "session BEADS_DIR selects another store")
	}
	metadata, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("rendering projected metadata for %s: %w", scope.name, err)
	}
	return map[string][]byte{
		".beads/" + projectedMetadataFile: append(metadata, '\n'),
		".beads/" + projectedIdentityFile: identity,
		".beads/" + projectedConfigFile:   config,
	}, nil
}

// projectionScope is one store root being projected.
type projectionScope struct {
	name  string // the store root as the session named it, used in diagnostics
	root  string // the same root with symlinks resolved; all reads go through it
	beads string // root/.beads
}

// refuse builds a refusal that names the scope, the file and the rule. Its
// reason is fixed text: a refusal never carries source bytes or the underlying
// parser's message, either of which can quote file content.
func (s projectionScope) refuse(rule error, file, reason string) error {
	return fmt.Errorf("store projection refused for scope %s, file %s (%s): %w", s.name, file, reason, rule)
}

// resolveProjectionScope applies R01 to R03: the root resolves inside the city,
// holds a real .beads directory, and that directory is not a redirect.
func resolveProjectionScope(cfg runtime.Config) (projectionScope, error) {
	scope := projectionScope{name: controllerStoreRoot(cfg)}
	city, err := filepath.EvalSymlinks(cfg.Env["GC_CITY"])
	if err != nil {
		return scope, scope.refuse(errStoreProjectionR01, ".beads", "the city does not resolve")
	}
	if scope.root, err = filepath.EvalSymlinks(scope.name); errors.Is(err, os.ErrNotExist) {
		return scope, scope.refuse(errStoreProjectionR02, ".beads", "the store root is missing")
	} else if err != nil {
		return scope, scope.refuse(errStoreProjectionR01, ".beads", "the store root does not resolve")
	}
	if _, ok := relativeCityWorkDir(city, scope.root); !ok {
		return scope, scope.refuse(errStoreProjectionR01, ".beads", "the store root resolves outside the city")
	}
	scope.beads = filepath.Join(scope.root, ".beads")
	if info, err := os.Lstat(scope.beads); err != nil || !info.IsDir() {
		return scope, scope.refuse(errStoreProjectionR02, ".beads", "missing, not a directory or a symlink")
	}
	if _, err := os.Lstat(filepath.Join(scope.beads, "redirect")); !errors.Is(err, os.ErrNotExist) {
		return scope, scope.refuse(errStoreProjectionR03, "redirect", "the store is redirected or cannot be ruled out as redirected")
	}
	return scope, nil
}

// readFile applies R04 to one source file: a regular file that is not a
// symlink, read through at most storeProjectionMaxFileBytes. The shared
// contract readers follow symlinks and cap nothing, so this runs before them.
func (s projectionScope) readFile(name string) ([]byte, error) {
	path := filepath.Join(s.beads, name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > storeProjectionMaxFileBytes {
		return nil, s.refuse(errStoreProjectionR04, name, "missing, not a regular file, or over the size cap")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, s.refuse(errStoreProjectionR04, name, "unreadable")
	}
	defer file.Close() //nolint:errcheck // read-only handle
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, s.refuse(errStoreProjectionR04, name, "changed while being read")
	}
	data, err := io.ReadAll(io.LimitReader(file, storeProjectionMaxFileBytes+1))
	if err != nil || len(data) > storeProjectionMaxFileBytes {
		return nil, s.refuse(errStoreProjectionR04, name, "unreadable or over the size cap")
	}
	return data, nil
}

// metadata applies R05. LoadMetadataState is the parse gate; project_id is not
// in its state, so it is read with a tolerant struct whose failure is R05 too.
func (s projectionScope) metadata(raw []byte) (projectedMetadata, error) {
	state, ok, err := contract.LoadMetadataState(fsys.OSFS{}, filepath.Join(s.beads, projectedMetadataFile))
	if err != nil || !ok {
		return projectedMetadata{}, s.refuse(errStoreProjectionR05, projectedMetadataFile, "does not parse")
	}
	var extra struct {
		ProjectID string `json:"project_id"`
	}
	if err := json.Unmarshal(raw, &extra); err != nil {
		return projectedMetadata{}, s.refuse(errStoreProjectionR05, projectedMetadataFile, "project_id does not parse")
	}
	meta := projectedMetadata{
		Backend:      state.Backend,
		Database:     state.Database,
		DoltDatabase: strings.TrimSpace(state.DoltDatabase),
		DoltMode:     state.DoltMode,
		ProjectID:    strings.TrimSpace(extra.ProjectID),
	}
	if meta.Backend != "dolt" || meta.DoltMode != "server" || meta.DoltDatabase == "" {
		return projectedMetadata{}, s.refuse(errStoreProjectionR05, projectedMetadataFile, "not a dolt server binding with a database")
	}
	return meta, nil
}

// config applies R06 and returns the store's prefix with the rendered
// allow-listed config.yaml. The strict parse here sits in front of the
// deliberately tolerant shared prefix reader, which falls back to a line scan
// on malformed YAML and silently takes the first of two prefix spellings.
func (s projectionScope) config(raw []byte) (string, []byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return "", nil, s.refuse(errStoreProjectionR06, projectedConfigFile, "does not parse as a mapping")
	}
	kept := make(map[string]string, len(projectedConfigKeys))
	pairs := doc.Content[0].Content
	for i := 0; i+1 < len(pairs); i += 2 {
		key, value := pairs[i].Value, pairs[i+1]
		if !projectedConfigKeys[key] {
			continue
		}
		if _, dup := kept[key]; dup || value.Kind != yaml.ScalarNode {
			return "", nil, s.refuse(errStoreProjectionR06, projectedConfigFile, "a projected key is repeated or not a scalar")
		}
		kept[key] = strings.TrimSpace(value.Value)
	}
	prefix, ok, err := contract.ReadIssuePrefix(fsys.OSFS{}, filepath.Join(s.beads, projectedConfigFile))
	if prefix = strings.TrimSpace(prefix); err != nil || !ok || prefix == "" {
		return "", nil, s.refuse(errStoreProjectionR06, projectedConfigFile, "no non-empty issue prefix")
	}
	for _, spelling := range []string{"issue_prefix", "issue-prefix"} {
		if value, present := kept[spelling]; present && value != prefix {
			return "", nil, s.refuse(errStoreProjectionR06, projectedConfigFile, "the prefix spellings disagree")
		}
	}
	if mode, present := kept["dolt.mode"]; present && mode != "server" {
		return "", nil, s.refuse(errStoreProjectionR06, projectedConfigFile, "dolt.mode is not server")
	}
	rendered, err := yaml.Marshal(kept)
	if err != nil {
		return "", nil, fmt.Errorf("rendering projected config for %s: %w", s.name, err)
	}
	return prefix, rendered, nil
}

// identity applies R07 and returns the regenerated project identity file. The shared
// strict reader refuses any unknown key or table and any malformed document.
// The emitted bytes come from the shared writer pointed at a private scratch
// directory, so no source byte (key, comment or whitespace) is copied. The
// writer's own error embeds the id, so it is dropped, never wrapped.
func (s projectionScope) identity(meta projectedMetadata) ([]byte, error) {
	if meta.ProjectID == "" && (!strings.HasPrefix(meta.DoltDatabase, derivedDatabasePrefix) || meta.DoltDatabase == derivedDatabasePrefix) {
		return nil, s.refuse(errStoreProjectionR07, projectedMetadataFile, "no project_id and a database gc init cannot derive one from")
	}
	id, ok, err := contract.ReadProjectIdentity(fsys.OSFS{}, s.root)
	if err != nil || !ok {
		return nil, s.refuse(errStoreProjectionR07, projectedIdentityFile, "does not parse or holds no id")
	}
	if meta.ProjectID != "" && id != meta.ProjectID {
		return nil, s.refuse(errStoreProjectionR07, projectedIdentityFile, "the id differs from metadata project_id")
	}
	scratch, err := os.MkdirTemp("", "gc-k8s-store-")
	if err != nil {
		return nil, fmt.Errorf("creating projection scratch directory for %s: %w", s.name, err)
	}
	defer os.RemoveAll(scratch) //nolint:errcheck // best-effort scratch cleanup
	if err := contract.WriteProjectIdentity(fsys.OSFS{}, scratch, id); err != nil {
		return nil, s.refuse(errStoreProjectionR07, projectedIdentityFile, "the shared writer refuses the id")
	}
	data, err := os.ReadFile(contract.ProjectIdentityPath(scratch))
	if err != nil {
		return nil, s.refuse(errStoreProjectionR07, projectedIdentityFile, "the regenerated identity is unreadable")
	}
	return data, nil
}

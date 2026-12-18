package rig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
)

// ReadBeadsPrefix reads the issue_prefix from an existing .beads/config.yaml
// in the given rig directory. Returns the prefix and true if found, or empty
// string and false if the file doesn't exist or has no prefix. Checks both
// the underscore form (issue_prefix) and dash form (issue-prefix) since the
// lifecycle code writes both.
func ReadBeadsPrefix(fs fsys.FS, rigPath string) (string, bool) {
	prefix, ok, err := contract.ReadIssuePrefix(fs, filepath.Join(rigPath, ".beads", "config.yaml"))
	if err != nil || !ok {
		return "", false
	}
	return strings.ToLower(prefix), true
}

// beadsDirContainsStore reports whether beadsPath contains evidence that it
// would be dangerous to initialize over. Either canonical marker is enough to
// stop fresh initialization because partial stores should fail closed; only
// missing marker files are ignored.
func beadsDirContainsStore(fs fsys.FS, beadsPath string) (bool, error) {
	for _, name := range [...]string{"metadata.json", "config.yaml"} {
		path := filepath.Join(beadsPath, name)
		if _, err := fs.Stat(path); err == nil {
			return true, nil
		} else if !os.IsNotExist(err) {
			return false, fmt.Errorf("checking %s: %w", path, err)
		}
	}
	return false, nil
}

// adoptedStorePrefix is the issue prefix an --adopt'ed store records, read
// once during planning. prefix is "" when neither .beads/config.yaml nor the
// store records one, or when err is set; err is the adopt guard's refusal of a
// store it could not read or whose prefix it will not adopt.
type adoptedStorePrefix struct {
	prefix string
	err    error
	// applies is set when this adopt takes the store's own prefix at all
	// (Deps.AdoptReadsStorePrefix). When it is clear, the adopt keeps v1.5.3's
	// config.yaml-only guards and prefix and err are zero.
	applies bool
}

// adoptReadsStorePrefix reports whether --adopt of rigPath takes the store's
// own prefix: always when deps leaves the gate unset (main), else as the gate
// says.
func adoptReadsStorePrefix(deps Deps, rigPath string) bool {
	return deps.AdoptReadsStorePrefix == nil || deps.AdoptReadsStorePrefix(rigPath)
}

// readAdoptedStorePrefix learns the issue prefix of the store an --adopt
// registers. .beads/config.yaml wins when it records one. Otherwise, when the
// store has a metadata.json and the caller can read stores, the store's own
// config table is asked: bd keeps a store's prefix there and leaves
// config.yaml a commented template. A missing metadata.json is left for the
// adopt guard to report.
func readAdoptedStorePrefix(deps Deps, rigPath string) adoptedStorePrefix {
	if prefix, ok, err := contract.ReadIssuePrefix(deps.FS, filepath.Join(rigPath, ".beads", "config.yaml")); err == nil && ok {
		return adoptablePrefix(rigPath, prefix, true)
	}
	if deps.ReadStorePrefix == nil {
		return adoptedStorePrefix{}
	}
	if _, err := deps.FS.Stat(filepath.Join(rigPath, ".beads", "metadata.json")); err != nil {
		return adoptedStorePrefix{}
	}
	prefix, err := deps.ReadStorePrefix(rigPath)
	if err != nil {
		return adoptedStorePrefix{err: fmt.Errorf("--adopt requires a valid issue_prefix in .beads/config.yaml in %s: reading the store's own issue_prefix: %w", rigPath, err)}
	}
	return adoptablePrefix(rigPath, strings.TrimSpace(prefix), false)
}

// adoptablePrefix accepts a recorded prefix that is already lowercase. A
// mixed-case one is refused rather than lowercased, wherever it is recorded:
// gc stores rig prefixes lowercase, and minting under a different case would
// fork the store's bead ID series. The remedy renames the store's prefix; bd
// rename-prefix leaves .beads/config.yaml alone, and bd create prefers a
// prefix recorded there, so one recorded in config.yaml must change there too.
func adoptablePrefix(rigPath, prefix string, inConfigYAML bool) adoptedStorePrefix {
	lower := strings.ToLower(prefix)
	if prefix == lower {
		return adoptedStorePrefix{prefix: prefix}
	}
	where, alsoConfigYAML := "", ""
	if inConfigYAML {
		where = " in .beads/config.yaml"
		alsoConfigYAML = " and change the prefix in .beads/config.yaml to " + lower
	}
	return adoptedStorePrefix{err: fmt.Errorf("--adopt: the store at %s records issue prefix %q%s; gc stores rig prefixes in lowercase, so adopting it would fork its bead ID series; run %q in %s first%s",
		rigPath, prefix, where, "bd rename-prefix "+lower, rigPath, alsoConfigYAML)}
}

// PathIsBdConnected reports whether `bd connect` attached rigPath to a remote
// project on this machine: its own .beads/metadata.json selects the http
// backend AND the .beads/http_target.json sidecar bd connect writes (and
// gitignores) is present. Metadata alone, e.g. committed to a repo without
// the sidecar, is not enough. Such a store has nothing local to initialize,
// so `gc rig add` adopts it without --adopt (gastownhall/gascity#10101 item 2).
func PathIsBdConnected(fs fsys.FS, rigPath string) bool {
	if !contract.ScopeSelectsHTTPBackend(fs, rigPath) {
		return false
	}
	fi, err := fs.Stat(filepath.Join(rigPath, ".beads", "http_target.json"))
	return err == nil && !fi.IsDir()
}

// rigNameRegistered reports whether cfg already registers a rig named name,
// i.e. the add is a re-add (or a name conflict Provision reports later).
func rigNameRegistered(cfg *config.City, name string) bool {
	if cfg == nil {
		return false
	}
	for _, r := range cfg.Rigs {
		if r.Name == name {
			return true
		}
	}
	return false
}

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sort"

	"github.com/gastownhall/gascity/internal/packman"
	"github.com/gastownhall/gascity/internal/supervisor"
	"github.com/spf13/cobra"
)

const defaultPruneKeepDays = 7

// importPruneJSON adds the CLI success/failure discriminator to the domain
// receipt. A failed pass retains its partial receipt alongside the error.
type importPruneJSON struct {
	SchemaVersion string `json:"schema_version"`
	OK            bool   `json:"ok"`
	packman.PruneResult
	Error *jsonSchemaErrorDetail `json:"error,omitempty"`
}

func newImportPruneCmd(stdout, stderr io.Writer) *cobra.Command {
	var (
		apply        bool
		allCities    bool
		keepDays     int
		protectLocks []string
		jsonOutput   bool
	)
	cmd := &cobra.Command{
		Use:   "prune",
		Short: "Remove unreferenced clones from the global pack cache",
		Long: `Remove unreferenced clones from the machine-wide pack cache.

The pack cache (~/.gc/cache/repos) is shared by every city on the machine and
is keyed by (source, commit), so commit churn accumulates stale clones over
time. A clone is "referenced" when some city's packs.lock still pins it; prune
keeps every referenced clone and removes only the rest.

By default prune considers every city in the supervisor registry plus the city
resolved from the current directory; pass --all-cities to reference the full
registry set and ignore the current directory. Prune is a dry run unless
--apply is given. The --keep-days guard never removes an unreferenced clone
whose directory was modified more recently than N days ago, protecting
in-flight installs from a race.

Repeat --protect-lock to retain pins from additional packs.lock-format files,
such as rollback locks selected by your pack. A missing or invalid protected
lock refuses the whole pass. References are read under the cache lock.

On Linux, one snapshot under the cache lock checks cwd, open descriptors and
mapped files for processes the caller can inspect. Permission-denied processes
owned by another UID are counted by UID in the JSON receipt; other inspection
failures retain eligible clones. Root receives no other-UID exemption. Processes
in other mount namespaces are outside this check. Other platforms retain eligible
clones. A process can acquire a path after inspection; this is not a lease.

--json emits a receipt with reference sources and each entry decision. Failed
removals remain would-prune with removal_error set and return a nonzero status;
freed_bytes counts successful removals (or eligible bytes in a dry run).`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if doImportPrune(allCities, apply, keepDays, protectLocks, jsonOutput, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "Delete unreferenced clones (default: dry run)")
	cmd.Flags().BoolVar(&allCities, "all-cities", false, "Reference every city in the supervisor registry, ignoring the current directory")
	cmd.Flags().IntVar(&keepDays, "keep-days", defaultPruneKeepDays, "Never prune unreferenced clones modified within this many days")
	cmd.Flags().StringArrayVar(&protectLocks, "protect-lock", nil, "Keep pins from this packs.lock-format file (repeatable; missing or invalid files refuse pruning)")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Print a JSON prune receipt")
	return cmd
}

func doImportPrune(allCities, apply bool, keepDays int, protectLocks []string, jsonOutput bool, stdout, stderr io.Writer) int {
	if keepDays < 0 {
		fmt.Fprintln(stderr, "gc import prune: --keep-days must be >= 0") //nolint:errcheck
		return 1
	}
	cacheRoot, err := packman.RepoCacheRoot()
	if err != nil {
		fmt.Fprintf(stderr, "gc import prune: %v\n", err) //nolint:errcheck
		return 1
	}
	// Ambient path discovery can itself read imported config under the cache
	// read lock. Resolve only that path before taking prune's write lock; the
	// registry and every lockfile's pins are still read inside the prune lock.
	var currentRoot string
	var currentErr error
	if !allCities {
		currentRoot, currentErr = resolveImportRoot()
	}
	result, pruneErr := packman.Prune(cacheRoot, func() ([]packman.PruneReference, error) {
		roots, err := pruneReferenceCityRoots(currentRoot, currentErr)
		if err != nil {
			return nil, err
		}
		sources := make([]packman.PruneReference, 0, len(roots)+len(protectLocks))
		for _, root := range roots {
			sources = append(sources, packman.PruneReference{Path: filepath.Join(root, packman.LockfileName), CityRoot: root})
		}
		for _, path := range protectLocks {
			sources = append(sources, packman.PruneReference{Path: path, Protected: true})
		}
		return sources, nil
	}, keepDays, apply)
	if jsonOutput {
		receipt := importPruneJSON{SchemaVersion: "1", OK: pruneErr == nil, PruneResult: result}
		if pruneErr != nil {
			receipt.Error = &jsonSchemaErrorDetail{Code: "prune_failed", Message: pruneErr.Error(), ExitCode: 1}
		}
		if err := json.NewEncoder(stdout).Encode(receipt); err != nil {
			fmt.Fprintf(stderr, "gc import prune: writing JSON receipt: %v\n", err) //nolint:errcheck
			return 1
		}
	} else {
		referenced := 0
		for _, entry := range result.Kept {
			if entry.Decision == packman.PruneReferenced {
				referenced++
			}
		}
		fmt.Fprintf(stdout, "%d kept (%d referenced), %d %s (%s) [%s]\n", len(result.Kept), referenced, len(result.Pruned), pruneAction(result.Applied), formatBytes(result.FreedBytes), result.Mode) //nolint:errcheck
		for _, entry := range result.Entries {
			fmt.Fprintf(stdout, "  %s %s %s: %s\n", entry.Name, formatBytes(entry.Bytes), entry.Decision, entry.Cause) //nolint:errcheck
		}
	}
	if pruneErr != nil {
		fmt.Fprintf(stderr, "gc import prune: %v\n", pruneErr) //nolint:errcheck
		return 1
	}
	return 0
}

func pruneAction(applied bool) string {
	if applied {
		return "pruned"
	}
	return "would-prune"
}

// pruneReferenceCityRoots returns the set of city roots whose packs.lock files
// define the referenced set, plus an ambient root resolved before cache locking.
// A discovery error refuses pruning when no registered city supplies references.
func pruneReferenceCityRoots(currentRoot string, currentErr error) ([]string, error) {
	seen := make(map[string]bool)
	var roots []string
	add := func(path string) {
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		roots = append(roots, path)
	}

	entries, err := supervisor.NewRegistry(supervisor.RegistryPath()).List()
	if err != nil {
		return nil, fmt.Errorf("reading supervisor registry: %w", err)
	}
	for _, e := range entries {
		add(e.Path)
	}

	add(currentRoot)
	if currentErr != nil && len(roots) == 0 {
		return nil, fmt.Errorf("no cities to reference: %w", currentErr)
	}

	if len(roots) == 0 {
		return nil, fmt.Errorf("no cities found to reference; register a city or run from a city directory")
	}
	sort.Strings(roots)
	return roots, nil
}

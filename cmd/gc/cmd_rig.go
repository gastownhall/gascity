package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/builtinpacks"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/hooks"
	"github.com/gastownhall/gascity/internal/packman"
	"github.com/gastownhall/gascity/internal/rig"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/suspensionstate"
	"github.com/spf13/cobra"
)

const rigDeferredStoreInitWait = 30 * time.Second

var (
	rigReloadControllerConfig = reloadControllerConfigAndWait
	rigWaitForStoreAccessible = waitForRigStoreAccessible
	rigListSessionProvider    = newSessionProvider
)

func newRigCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rig",
		Short: "Manage rigs (projects)",
		Long: `Manage rigs (external project directories) registered with the city.

Rigs are project directories that the city orchestrates. Each rig gets
its own beads database, agent hooks, and cross-rig routing. Agents
are scoped to rigs via their "dir" field.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				fmt.Fprintln(stderr, "gc rig: missing subcommand (add, list, remove, restart, resume, set-endpoint, status, suspend)") //nolint:errcheck // best-effort stderr
			} else {
				fmt.Fprintf(stderr, "gc rig: unknown subcommand %q\n", args[0]) //nolint:errcheck // best-effort stderr
			}
			return errExit
		},
	}
	cmd.AddCommand(
		newRigAddCmd(stdout, stderr),
		newRigListCmd(stdout, stderr),
		newRigRemoveCmd(stdout, stderr),
		newRigRestartCmd(stdout, stderr),
		newRigResumeCmd(stdout, stderr),
		newRigSetEndpointCmd(stdout, stderr),
		newRigStatusCmd(stdout, stderr),
		newRigSuspendCmd(stdout, stderr),
	)
	return cmd
}

func newRigAddCmd(stdout, stderr io.Writer) *cobra.Command {
	var includes []string
	var startSuspended bool
	var nameFlag string
	var prefixFlag string
	var defaultBranchFlag string
	var adoptFlag bool
	var jsonOutput bool
	var gitURLFlag string
	var requestIDFlag string
	var allowEphemeralFlag bool
	cmd := &cobra.Command{
		Use:   "add <path>",
		Short: "Register a project as a rig",
		Long: `Register an external project directory as a rig.

Initializes beads database, installs agent hooks if configured,
generates cross-rig routes, and appends the rig to city.toml.
If the target directory doesn't exist, it is created.

Use --include to import a pack into the rig; repeat the flag to compose
multiple packs for one rig. Each --include becomes a [rigs.imports.<binding>]
entry in city.toml, resolved the way "gc import add --rig <rig>" resolves an
import: a bundled pack is pinned to the version shipped with gc; any other
remote source gets the version constraint gc import add would write (the
constraint the city already holds for that source, else the newest registry
release, else the newest semver tag, else the remote HEAD commit) plus a
packs.lock entry; a remote source with an embedded "#ref" and a local path
are imported as given, with no packs.lock entry. If a version cannot be
resolved, nothing is written. Imports do not honor a "#ref": the city fails
to load until gc import install locks such a source, at a commit chosen
without the ref; use gc import add --rig <rig> --version to pin a version.

--include takes a pack source (local path or remote URL) or a pack name: a
bundled pack ("gastown"), or a registry pack resolved from the cached
registry catalogs, including a scoped community name ("owner/pack"). A "./"
prefix or a "packs/<name>" token is never read as a registry name (a
bundled pack still canonicalizes, so "./gastown" resolves to the bundled
source), and an existing directory always wins over a registry pack of the
same name.

The binding defaults to the pack's name (its [packs] key or the source's last
path segment). Write --include <binding>=<source> to choose it, for example
--include gt=gastown. A binding is letters, digits, "-" and "_", starting with
a letter or digit, and an explicit binding may not name a different pack than
another --include. Prefix a path with "./" if its name itself contains "=".

Use --name to set the rig name explicitly (default: directory basename).
Use --prefix to set the bead ID prefix explicitly (default: derived from name).
Use --default-branch to set the rig's mainline branch explicitly. By default,
gc rig add probes the repo's remote HEADs — origin first, then any other
configured remote — and falls back to the currently checked-out branch, then
stores the result in city.toml so polecats and the refinery target the right
branch without manual metadata patching. The banner reports which remote
answered, or says the branch was inferred when no remote HEAD is set.
Use --start-suspended to add the rig in a suspended state (dormant-by-default).
The rig's agents won't spawn until explicitly resumed with "gc rig resume".

Use --adopt to register a directory that already has a fully initialized
.beads/ directory (must include metadata.json). The rig takes the store's own
issue prefix, from .beads/config.yaml or, when that records none (as bd init
leaves it), from the store; --prefix, if given, must match.
For managed-Dolt rigs, runs an idempotent config sync (registers types.custom
and other config into the DB, never destructively reinitializes). The git repo
check remains informational.`,
		Example: `  gc rig add /path/to/project
  gc rig add /path/to/project --name myrig
  gc rig add /path/to/project --prefix r1
  gc rig add /path/to/master-repo --default-branch master
  gc rig add ./my-project --include gastown
  gc rig add ./my-project --include packs/planner --include packs/architect
  gc rig add ./my-project --include acme/planner
  gc rig add ./my-project --include gc=https://github.com/gastownhall/gascity-packs/tree/main/gascity
  gc rig add ./my-project --include gastown --start-suspended
  gc rig add /path/to/existing --adopt`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			// Remote city: drive server-side provisioning over the control plane
			// before any local city/config/store work. The branch runs ahead of both
			// resolveCity() paths below so a resolved remote target never touches
			// local disk (gate G1). A remote error is non-fallbackable.
			remoteC, isRemote, target, rerr := resolveWriteTarget()
			if rerr != nil {
				if jsonOutput {
					if writeJSONError(stdout, stderr, "city_resolve_failed", fmt.Sprintf("gc rig add: %v", rerr), 1) != 0 {
						return errExit
					}
					return nil
				}
				fmt.Fprintf(stderr, "gc rig add: %v\n", rerr) //nolint:errcheck // best-effort stderr
				return errExit
			}
			if isRemote {
				// --allow-ephemeral has no remote surface: ProvisionRequest
				// carries it, but the remote add never populates it, so honoring
				// it silently would be a lie — the server would refuse anyway
				// while telling the user to pass the flag they just passed.
				// Refuse loudly instead, symmetric with the --git-url and
				// --request-id guards on the local path below.
				if allowEphemeralFlag {
					msg := "gc rig add: --allow-ephemeral applies only to a local city; a rig provisioned on a remote city must live somewhere that survives a controller replacement"
					if jsonOutput {
						if writeJSONError(stdout, stderr, "unsupported_remote", msg, 1) != 0 {
							return errExit
						}
						return nil
					}
					fmt.Fprintln(stderr, msg) //nolint:errcheck // best-effort stderr
					return errExit
				}
				if cmdRigAddRemote(remoteC, target, args, gitURLFlag, requestIDFlag, nameFlag, prefixFlag, defaultBranchFlag, includes, startSuspended, adoptFlag, jsonOutput, stdout, stderr) != 0 {
					return errExit
				}
				return nil
			}
			// LOCAL path (byte-identical to the pre-C7 behavior). --git-url is a
			// remote-only feature in C7: local clone semantics are un-specced, and
			// teaching the local path to clone would risk the byte-identical local
			// output the gate protects. Refuse it loudly.
			if strings.TrimSpace(gitURLFlag) != "" {
				msg := "gc rig add: --git-url requires a remote city target (--context/--city-url); for a local city run `git clone` then `gc rig add <path>`"
				if jsonOutput {
					if writeJSONError(stdout, stderr, "unsupported_local", msg, 1) != 0 {
						return errExit
					}
					return nil
				}
				fmt.Fprintln(stderr, msg) //nolint:errcheck // best-effort stderr
				return errExit
			}
			// --request-id is the idempotency key for a server-side --git-url
			// provision; it has no meaning locally. Refuse it loudly rather than
			// silently ignoring it (symmetric with the --git-url guard above).
			if strings.TrimSpace(requestIDFlag) != "" {
				msg := "gc rig add: --request-id requires a remote city target (--context/--city-url); it is the idempotency key for a server-side --git-url provision"
				if jsonOutput {
					if writeJSONError(stdout, stderr, "unsupported_local", msg, 1) != 0 {
						return errExit
					}
					return nil
				}
				fmt.Fprintln(stderr, msg) //nolint:errcheck // best-effort stderr
				return errExit
			}
			if jsonOutput {
				cityPath, err := resolveCity()
				if err != nil {
					fmt.Fprintf(stderr, "gc rig add: %v\n", err) //nolint:errcheck // best-effort stderr
					return errExit
				}
				if len(args) < 1 {
					fmt.Fprintln(stderr, "gc rig add: missing path") //nolint:errcheck // best-effort stderr
					return errExit
				}
				rigPath, err := resolveRigAddPath(cityPath, args[0])
				if err != nil {
					fmt.Fprintf(stderr, "gc rig add: %v\n", err) //nolint:errcheck // best-effort stderr
					return errExit
				}
				rig, code := doRigAddWithResult(fsys.OSFS{}, cityPath, rigPath, includes, nameFlag, prefixFlag, defaultBranchFlag, startSuspended, adoptFlag, io.Discard, stderr, withAllowEphemeralPath(allowEphemeralFlag))
				if code != 0 {
					return errExit
				}
				return writeManagementActionJSON(stdout, rigAddJSONSummary(rigPath, rig))
			}
			if cmdRigAdd(args, includes, nameFlag, prefixFlag, defaultBranchFlag, startSuspended, adoptFlag, stdout, stderr, withAllowEphemeralPath(allowEphemeralFlag)) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&includes, "include", nil, "pack to import into the rig: a source, a pack name, or <binding>=<source> (repeatable)")
	cmd.Flags().StringVar(&nameFlag, "name", "", "rig name (default: directory basename, or git URL basename for --git-url)")
	cmd.Flags().StringVar(&prefixFlag, "prefix", "", "bead ID prefix (default: derived from name; with --adopt, the store's)")
	cmd.Flags().StringVar(&defaultBranchFlag, "default-branch", "", "mainline branch (default: auto-detect from a remote HEAD — origin preferred — or the current branch)")
	cmd.Flags().BoolVar(&startSuspended, "start-suspended", false, "add rig in suspended state (dormant-by-default)")
	cmd.Flags().BoolVar(&adoptFlag, "adopt", false, "adopt existing .beads/ directory (skip init)")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output in JSONL format")
	cmd.Flags().StringVar(&gitURLFlag, "git-url", "", "git URL to clone into a new rig on a REMOTE city (server-side provisioning)")
	cmd.Flags().StringVar(&requestIDFlag, "request-id", "", "idempotency key for a remote --git-url add; reuse it to resume/retry a provision")
	cmd.Flags().BoolVar(&allowEphemeralFlag, "allow-ephemeral", false, "register the rig even though its path is on a filesystem that does not survive a restart")
	return cmd
}

func newRigListCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonFlag bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List registered rigs",
		Long: `List all registered rigs with their paths, prefixes, default branches, and beads status.

Shows the HQ rig (the city itself) and all configured rigs. Each rig
displays its bead ID prefix, recorded default branch when set, and whether
its beads database is initialized.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdRigList(args, jsonFlag, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonFlag, "json", false, "Output in JSON format")
	return cmd
}

// cmdRigAdd registers an external project directory as a rig in the city.
func cmdRigAdd(args []string, includes []string, nameOverride, prefixOverride, defaultBranchOverride string, startSuspended, adopt bool, stdout, stderr io.Writer, opts ...rigAddOption) int {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "gc rig add: missing path") //nolint:errcheck // best-effort stderr
		return 1
	}

	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "gc rig add: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	rigPath, err := resolveRigAddPath(cityPath, args[0])
	if err != nil {
		fmt.Fprintf(stderr, "gc rig add: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return doRigAdd(fsys.OSFS{}, cityPath, rigPath, includes, nameOverride, prefixOverride, defaultBranchOverride, startSuspended, adopt, stdout, stderr, opts...)
}

func resolveRigAddPath(cityPath, rigArg string) (string, error) {
	rigArg = strings.TrimSpace(rigArg)
	if rigArg == "" {
		return "", fmt.Errorf("missing path")
	}
	if filepath.IsAbs(rigArg) {
		return filepath.Clean(rigArg), nil
	}
	if strings.HasPrefix(rigArg, ".") {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		return filepath.Clean(filepath.Join(wd, rigArg)), nil
	}
	return filepath.Clean(filepath.Join(cityPath, rigArg)), nil
}

// doRigAdd is the pure logic for "gc rig add". Operations are ordered so that
// city.toml is written last — if any earlier step fails, config is unchanged.
// This prevents partial-state bugs where city.toml lists a rig but the rig's
// infrastructure (beads, routes) was never created.
func doRigAdd(fs fsys.FS, cityPath, rigPath string, includes []string, nameOverride, prefixOverride, defaultBranchOverride string, startSuspended, adopt bool, stdout, stderr io.Writer, opts ...rigAddOption) int {
	_, code := doRigAddWithResult(fs, cityPath, rigPath, includes, nameOverride, prefixOverride, defaultBranchOverride, startSuspended, adopt, stdout, stderr, opts...)
	return code
}

func doRigAddWithResult(fs fsys.FS, cityPath, rigPath string, includes []string, nameOverride, prefixOverride, defaultBranchOverride string, startSuspended, adopt bool, stdout, stderr io.Writer, opts ...rigAddOption) (config.Rig, int) {
	addOpts := newRigAddOptions(opts...)
	// Preflight the rig path before loading config so an invalid rig path is
	// reported ahead of a config-load failure (Provision re-checks it as
	// step 2). This preserves the original error ordering.
	if _, err := rig.StatRigPath(fs, rigPath, adopt); err != nil {
		fmt.Fprintf(stderr, "gc rig add: %v\n", err) //nolint:errcheck // best-effort stderr
		return config.Rig{}, 1
	}
	tomlPath := filepath.Join(cityPath, "city.toml")
	cfg, err := loadCityConfigForEditFS(fs, tomlPath)
	if err != nil {
		fmt.Fprintf(stderr, "gc rig add: loading config: %v\n", err) //nolint:errcheck // best-effort stderr
		return config.Rig{}, 1
	}
	// Register the city dolt config for the duration of provisioning so the
	// beads-init path can read the process-global lifecycle fields. The
	// register/clear pair must stay in one lexical scope wrapping the whole
	// Provision call.
	if cityUsesBdStoreContract(cityPath) && cityDoltConfigHasLifecycleFields(cfg.Dolt) {
		registerCityDoltConfig(cityPath, cfg.Dolt)
		defer clearCityDoltConfig(cityPath)
	}
	name := nameOverride
	if name == "" {
		name = filepath.Base(rigPath)
	}
	deps := rig.Deps{
		FS:           fs,
		CityPath:     cityPath,
		Cfg:          cfg,
		InitStore:    initDirIfReady,
		InitAndHook:  initAndHookDir,
		ComposePacks: ensureBundledRigImportsInstalled,
		WriteRoutes: func(cp string, c *config.City) error {
			return writeAllRigRoutes(collectRigRoutes(cp, c))
		},
		ResolveIncludeImports: resolveRigIncludeImports,
		ProbeBranch:           func(p string) (string, string) { return git.New(p).ProbeDefaultBranchFrom() },
		ResolveRegistryPack:   cachedRegistryPackSource,
		NormalizeScopes: func(cp string, c *config.City) error {
			return normalizeCanonicalBdScopeFiles(cp, c, io.Discard)
		},
		PrepareAdopt: prepareRigAdoptProviderState,
		ReadStorePrefix: func(p string) (string, error) {
			return rigAdoptStorePrefix(cityPath, p)
		},
		StoreContract: cityUsesBdStoreContract,
		DoltSkip:      gcDoltSkip,
		CheckRigStore: func(p string, adoptRig bool) error {
			return rigAddHostedCityRefusal(cityPath, cfg, p, adoptRig)
		},
		CheckSharedStore: func(rigName, rigPath string) ([]string, error) {
			return checkSharedRigStore(cityPath, loadedCityName(cfg, cityPath), cfg, rigName, rigPath, sharedStoreRigAdd, stderr, "gc rig add")
		},
		PostProvision: func(pc rig.ProvisionContext) error {
			if adopt {
				if err := installBeadHooks(rigPath, cityPath); err != nil {
					fmt.Fprintf(stderr, "gc rig add: installing bead hooks: %v\n", err) //nolint:errcheck // best-effort stderr
				}
			}
			if err := ensureGitignoreEntries(fs, rigPath, rigGitignoreEntries); err != nil {
				fmt.Fprintf(stderr, "gc rig add: writing .gitignore: %v\n", err) //nolint:errcheck // best-effort stderr
			}
			if ih := pc.Cfg.Workspace.InstallAgentHooks; len(ih) > 0 {
				resolver := func(name string) string { return config.BuiltinFamily(name, pc.Cfg.Providers) }
				if err := hooks.InstallWithResolver(fs, cityPath, rigPath, ih, resolver); err != nil {
					fmt.Fprintf(stderr, "gc rig add: installing agent hooks: %v\n", err) //nolint:errcheck // best-effort stderr
				}
			}

			reloadedCfg, prov, _ := config.LoadWithIncludes(fsys.OSFS{}, tomlPath)
			emitLoadCityConfigWarnings(stderr, prov)
			if reloadedCfg != nil {
				layers, ok := reloadedCfg.FormulaLayers.Rigs[name]
				if !ok || len(layers) == 0 {
					layers = reloadedCfg.FormulaLayers.City
				}
				if len(layers) > 0 {
					if rfErr := ResolveFormulas(rigPath, layers); rfErr != nil {
						fmt.Fprintf(stderr, "gc rig add: resolving formulas: %v\n", rfErr) //nolint:errcheck // best-effort stderr
					}
				}
			}

			if err := writeBeadsEnvGTRoot(fs, rigPath, cityPath); err != nil {
				fmt.Fprintf(stderr, "gc rig add: warning: writing .beads/.env: %v\n", err) //nolint:errcheck // best-effort stderr
			}

			reloadControllerAfterRigAdd(cityPath, rigPath, name, pc.Deferred, stderr)
			return nil
		},
		OnStep: func(s rig.ProvisionStep) {
			if s.Warn {
				fmt.Fprintf(stderr, "gc rig add: %s\n", s.Detail) //nolint:errcheck // best-effort stderr
			} else {
				fmt.Fprintln(stdout, s.Detail) //nolint:errcheck // best-effort stdout
			}
		},
	}

	r, provisioned, err := rig.Provision(deps, rig.ProvisionRequest{
		Name:               name,
		Path:               rigPath,
		Prefix:             prefixOverride,
		DefaultBranch:      defaultBranchOverride,
		Includes:           includes,
		StartSuspended:     startSuspended,
		Adopt:              adopt,
		AllowEphemeralPath: addOpts.allowEphemeralPath,
	})
	if err != nil {
		fmt.Fprintf(stderr, "gc rig add: %v\n", err) //nolint:errcheck // best-effort stderr
		printCredentialHint(stderr, err)
		return config.Rig{}, 1
	}
	if reloaded, loadErr := loadCityConfigForEditFS(fsys.OSFS{}, filepath.Join(cityPath, "city.toml")); loadErr != nil {
		fmt.Fprintf(stderr, "gc rig add: reload provider ownership after rig add: %v\n", loadErr) //nolint:errcheck // best-effort stderr
		return config.Rig{}, 1
	} else if ownershipErr := ensureFreshRigProviderOwnership(cityPath, reloaded); ownershipErr != nil {
		fmt.Fprintf(stderr, "gc rig add: attach provider ownership after rig add: %v\n", ownershipErr) //nolint:errcheck // best-effort stderr
		return config.Rig{}, 1
	} else if !provisioned.Deferred {
		// An adopted store may predate migration 0059's fix (beads#7037).
		rigAddRepairBlockedFlags(cityPath, reloaded, r.Name, stderr)
		recordNewRigClean(cityPath, reloaded, r, stderr)
	} else {
		recordNewRigClean(cityPath, reloaded, r, stderr)
	}
	return r, 0
}

// reloadControllerAfterRigAdd asks the controller to apply the config a rig add
// just saved and, for a rig whose store init was deferred to the controller on
// a bd-store city, waits for that store to become accessible. The rig is
// already saved, so an incomplete reload, a rig the controller left unserved,
// or a store that is still pending only warns.
func reloadControllerAfterRigAdd(cityPath, rigPath, name string, deferred bool, stderr io.Writer) {
	reply, reloadErr := rigReloadControllerConfig(cityPath)
	if errors.Is(reloadErr, errRigReloadIncomplete) {
		fmt.Fprintf(stderr, "gc rig add: warning: rig %q saved but controller reload did not complete: %v; run gc reload\n", name, reloadErr) //nolint:errcheck // best-effort stderr
	}
	// The controller applied the config but could not initialize the rig's
	// store, and nothing retries it before the next reload, so there is no
	// store to wait for.
	if rig, unserved := unservedRigNamed(reply.UnservedRigs, name); unserved {
		fmt.Fprintf(stderr, "gc rig add: warning: %s (the rig is saved; fix what the error names, then run gc reload)\n", rig.report()) //nolint:errcheck // best-effort stderr
		return
	}
	if reloadErr == nil && deferred && cityUsesBdStoreContract(cityPath) {
		if waitErr := rigWaitForStoreAccessible(cityPath, rigPath, rigDeferredStoreInitWait); waitErr != nil {
			fmt.Fprintf(stderr, "gc rig add: warning: controller init still pending for rig %q: %v\n", name, waitErr) //nolint:errcheck // best-effort stderr
		}
	}
}

// recordNewRigClean writes the S4 clean record for a rig `gc rig add` just
// added, adopted or re-added on a split city whose binding has converged,
// when a census of its store finds no infrastructure row (recordCensusClean):
// the record `gc storage migrate --from-rigs` writes for such a rig, so its
// readers need no relic leg (rigGraphRelicFree) and it never holds the deploy
// gate. A store that holds an infrastructure row (pre-split history, an
// adopted store's rows) stays awaiting import. So, with a warning, does one
// the census cannot read, one another registered city also uses or that
// cannot be ruled out as one, and one whose record cannot be written. A
// single-store city, or one whose binding has not converged, writes nothing:
// the controller's boot census records a rig added before then.
func recordNewRigClean(cityPath string, cfg *config.City, r config.Rig, stderr io.Writer) {
	if cfg == nil || !rigNameIsFileSafe(r.Name) || strings.TrimSpace(r.Path) == "" {
		return
	}
	target, ok, err := resolveInfraBindingTarget(cityPath, cfg)
	if err != nil || !ok {
		return
	}
	// Only beside a converged binding: the records live at its root, and a
	// city that has not cut over yet must not acquire files there.
	if state, err := readInfraConvergenceState(target); err != nil || state != infraConvergenceMarked {
		return
	}
	// A scope with no store on disk holds no row; opening it would only
	// create (or start a server for) the store being asked about.
	row := rigCensusRow{Rig: r.Name, State: rigCensusAwaiting}
	if !rigScopeHasNoStore(cityPath, r) {
		row = censusRig(cityPath, loadedCityName(cfg, cityPath), cfg, target, r, false, storageForce{})
	}
	if _, err := recordCensusClean(cityPath, target, r, &row, "gc rig add"); err != nil {
		fmt.Fprintf(stderr, "gc rig add: warning: recording rig %s clean for the split store: %v (run `%s` to record it)\n", r.Name, err, rigImportInstruction(r.Name)) //nolint:errcheck // best-effort stderr
		return
	}
	switch {
	case row.Err != nil:
		fmt.Fprintf(stderr, "gc rig add: warning: rig %s stays awaiting import: its store could not be censused (%v); the controller's next boot census tries again\n", r.Name, row.Err) //nolint:errcheck // best-effort stderr
	case row.State == rigCensusAwaiting && row.Why != "":
		fmt.Fprintf(stderr, "gc rig add: warning: rig %s stays awaiting import, not recorded clean: %s\n", r.Name, row.Why) //nolint:errcheck // best-effort stderr
	}
}

// The following one-line aliases keep cmd/gc test files compiling against the
// helpers extracted into internal/rig (C2.3). They are removed once the tests
// are repointed at the rig package.
var (
	readBeadsPrefix             = rig.ReadBeadsPrefix
	mergeBoundImports           = rig.MergeBoundImports
	snapshotRigAddTopologyFiles = rig.SnapshotTopologyFiles
)

// ensureBundledRigImportsInstalled pins any bundled-source rig imports so
// the new rig composes offline without a manual "gc import install". It
// returns a copy of imports with version-less bundled entries pinned at the
// canonical bundled version, plus a commit function that persists packs.lock
// and materializes the imports into the cache. The commit is deferred — and
// is nil when there are no bundled imports to persist — so the packs.lock
// write obeys the same "city.toml written last" atomicity contract as the
// rest of rig add: the lockfile is mutated only after the city config write
// succeeds, and the rig-add rollback snapshot covers it. Resolution (which
// only reads packs.lock and hydrates the shared repo cache) still happens
// eagerly here so any resolution error is surfaced before mutation begins.
//
// The input slice is not modified, and callers must persist the returned
// slice so the city.toml rig import carries the same pin the lockfile
// records: a version-less import resolves as "latest" if packs.lock is
// regenerated or lost, and "gc import upgrade" treats it as unconstrained —
// either path silently replaces the builtin the user asked for.
func ensureBundledRigImportsInstalled(cityPath string, imports []config.BoundImport) ([]config.BoundImport, func() error, error) {
	return composeRigImports(cityPath, imports, builtinpacks.IsSource)
}

// composeRigImports is the shared body of ensureBundledRigImportsInstalled
// and resolveRigIncludeImports: it pins every version-less bundled import at
// the canonical bundled version, resolves a lock for every import whose
// source lockSource accepts (merged with the city's existing imports), and
// returns a deferred commit that writes packs.lock and materializes the
// locked imports. The commit is nil when no import is locked. The input slice
// is not modified.
func composeRigImports(cityPath string, imports []config.BoundImport, lockSource func(source string) bool) ([]config.BoundImport, func() error, error) {
	pinned := append([]config.BoundImport(nil), imports...)
	declared := make(map[string]config.Import)
	for i := range pinned {
		if !lockSource(pinned[i].Import.Source) {
			continue
		}
		if builtinpacks.IsSource(pinned[i].Import.Source) && strings.TrimSpace(pinned[i].Import.Version) == "" {
			pinned[i].Import.Version = bundledSourcePinnedVersion(pinned[i].Import.Source)
		}
		declared[pinned[i].Binding] = pinned[i].Import
	}
	if len(declared) == 0 {
		return pinned, nil, nil
	}
	existing, err := collectAllImportsFS(cityPath)
	if err != nil {
		return nil, nil, err
	}
	for name, imp := range declared {
		existing[name] = imp
	}
	lock, err := syncImports(cityPath, existing, packman.InstallResolveIfNeeded)
	if err != nil {
		return nil, nil, err
	}
	commit := func() error {
		if err := writeImportLockfile(fsys.OSFS{}, cityPath, lock); err != nil {
			return err
		}
		if _, err := installLockedImports(cityPath); err != nil {
			return err
		}
		return nil
	}
	return pinned, commit, nil
}

func boundImportsFromLegacySources(sources []string, packs map[string]config.PackSource) []config.BoundImport {
	return config.BoundImportsFromLegacySources(sources, packs)
}

var writeAllRigRoutes = writeAllRoutes

func waitForRigStoreAccessible(cityPath, rigPath string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for {
		store, err := openStoreAtForCity(rigPath, cityPath)
		if err == nil {
			pingErr := store.Ping()
			if pingErr == nil {
				return nil
			}
			lastErr = pingErr
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			if lastErr == nil {
				lastErr = fmt.Errorf("timed out waiting for rig store to become accessible")
			}
			return lastErr
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// prepareRigAdoptProviderState readies provider state for --adopt before store
// init. A proxied store that is missing is refused first, whatever the journal
// records: init would create an empty store and register the rig on it. The
// prefix read refuses the same scope earlier, but it is skipped when
// .beads/config.yaml records the prefix.
func prepareRigAdoptProviderState(cityPath, rigPath string) error {
	if err := validateProxiedScopeBindingHasStore(rigPath); err != nil {
		return err
	}
	if rawBeadsProvider(cityPath) != "file" {
		return nil
	}
	if !fileStoreUsesScopedRoots(cityPath) {
		return nil
	}
	return ensurePersistedScopeLocalFileStore(rigPath)
}

// rigAdoptStorePrefix is the --adopt store-prefix reader rig.Deps wires in.
// It is a var so tests can stand in for bd.
var rigAdoptStorePrefix = readAdoptedStoreIssuePrefix

// readAdoptedStoreIssuePrefix asks bd for the issue_prefix the store at rigPath
// records in its own config table. bd keeps a store's prefix there and leaves
// .beads/config.yaml a commented template, so this is how --adopt learns the
// prefix of a store bd created. Metadata that names no backend is not a bd
// store this can ask, and reports ("", nil) without running bd.
//
// bd is aimed at the rig's store the same way gc registers types.custom on the
// two kinds of scope: a proxied-server scope through the provider's projection
// (bd refuses --readonly through its proxy), after refusing a scope whose store
// is missing whatever the journal records, because any bd command there would
// create an empty one; every other scope through doctor's store projection
// with --readonly, so on those nothing is started, migrated or written before
// adoption is decided. The proxied read is an ordinary bd command: it may
// start the workspace's proxy and run bd's version-bump maintenance even when
// the adopt is then refused.
func readAdoptedStoreIssuePrefix(cityPath, rigPath string) (string, error) {
	metaPath := filepath.Join(rigPath, ".beads", "metadata.json")
	backend, ok, err := contract.ReadMetadataBackend(fsys.OSFS{}, metaPath)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", metaPath, err)
	}
	if !ok {
		return "", nil
	}
	mode, _, err := contract.ReadDoltMode(fsys.OSFS{}, metaPath)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", metaPath, err)
	}

	var env map[string]string
	args := []string{"--readonly", "config", "get", "--json", "issue_prefix"}
	if contract.IsProxiedDoltMode(backend, mode) {
		if err := validateProxiedScopeBindingHasStore(rigPath); err != nil {
			return "", err
		}
		env, err = providerOwnedScopeCustomTypesEnv(cityPath, rigPath)
		args = args[1:]
	} else {
		env, err = embeddedScopeCustomTypesEnv(cityPath, rigPath)
	}
	if err != nil {
		return "", fmt.Errorf("preparing bd environment for %s: %w", rigPath, err)
	}

	out, err := beads.ExecCommandRunnerWithEnv(env)(rigPath, "bd", args...)
	if err != nil {
		return "", fmt.Errorf("bd config get issue_prefix in %s: %w", rigPath, err)
	}
	var row struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(out, &row); err != nil {
		return "", fmt.Errorf("parsing bd config get issue_prefix output in %s: %w", rigPath, err)
	}
	return strings.TrimSpace(row.Value), nil
}

// findEnclosingRig returns the rig whose path is a prefix of dir. It does
// prefix matching so that subdirectories of a rig are recognized.
func findEnclosingRig(dir string, rigs []config.Rig) (name, rigPath string, found bool) {
	cleanDir := normalizePathForCompare(dir)
	bestName, bestPath := "", ""
	for _, r := range rigs {
		if strings.TrimSpace(r.Path) == "" {
			continue
		}
		cleanRig := normalizePathForCompare(r.Path)
		if pathWithinScope(cleanDir, cleanRig) {
			if len(cleanRig) > len(bestPath) {
				bestName = r.Name
				bestPath = cleanRig
				found = true
			}
		}
	}
	if found {
		return bestName, bestPath, true
	}
	return "", "", false
}

// cmdRigList lists all registered rigs in the current city.
func cmdRigList(args []string, jsonOutput bool, stdout, stderr io.Writer) int {
	_ = args // no arguments used yet
	cityPath, err := resolveCity()
	if err != nil {
		if jsonOutput {
			return writeJSONError(stdout, stderr, "city_resolve_failed", fmt.Sprintf("gc rig list: %v", err), 1)
		}
		fmt.Fprintf(stderr, "gc rig list: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	c, reason := rigListAPIClient(cityPath)
	return routeRigList(cityPath, c, reason, jsonOutput, stdout, stderr)
}

// rigListAPIClient returns (client, "") when the API path is available, or
// (nil, reason) when the caller should fall back. Indirected through a var
// so tests inject a client pointed at httptest.Server or force a specific
// fallback reason without spinning up a real controller.
var rigListAPIClient = func(cityPath string) (*api.Client, string) {
	if c := apiClient(cityPath); c != nil {
		return c, ""
	}
	return nil, apiClientFallbackReason(cityPath)
}

// rigListHQRunning reports whether the city's controller is running, for the
// HQ row of the rig list on both routes, so the two print the same value.
// It pings the city's controller socket, which a standalone controller and
// the supervisor (for each city it runs) both serve. It never calls the
// supervisor HTTP API: the local route is the GC_NO_API=1 escape hatch.
// Indirected through a var so tests pin both outcomes without a live
// controller.
var rigListHQRunning = func(cityPath string) bool {
	return controllerAlive(cityPath) != 0
}

// routeRigList dispatches the `rig list` read to the supervisor API when
// available, falling back to doRigList when the controller is down, the
// escape hatch is set, or the API returns a fallbackable error. Emits
// exactly one route=... log line per exit path (gated on GC_DEBUG).
func routeRigList(cityPath string, c *api.Client, nilReason string, jsonOutput bool, stdout, stderr io.Writer) int {
	var cr api.CachedRead[[]api.RigView]
	return routeRead(c, "rig list", nilReason, stderr,
		func() error {
			var err error
			cr, err = c.ListRigs()
			return err
		},
		func() int { return renderRigListFromAPI(fsys.OSFS{}, cityPath, cr, jsonOutput, stdout, stderr) },
		func() int { return doRigList(fsys.OSFS{}, cityPath, jsonOutput, stdout, stderr) },
	)
}

// renderRigListFromAPI formats the API-sourced rig list to match doRigList
// output. The rigs are the ones city.toml registers, listed as doRigList
// lists them: the controller answers from the config it has published, which
// reaches a rig gc rig add or gc rig remove just wrote only at its next config
// reload. The API supplies each loaded rig's runtime state (running agents,
// effective suspension); a rig the controller has not loaded yet has no
// running agent and the on-disk suspension doRigList reads. HQ info and
// per-rig beads status are derived locally (neither lives on the API
// response); the JSON output carries an _cache_age_s envelope field, which
// the server reports as 0 because the rig list is not read from the bead
// cache, and human output prints no cache-age footer.
func renderRigListFromAPI(fs fsys.FS, cityPath string, cr api.CachedRead[[]api.RigView], jsonOutput bool, stdout, stderr io.Writer) int {
	// CLI-unification Move-1: mirror doRigList — suppress advisory config
	// warnings (e.g. missing builtin-pack import) in --json mode so both the
	// API-render and serverless paths keep --json stderr clean for scripting.
	// Human mode still surfaces them. Characterized by TestRigList_CharacterizationGolden.
	warningWriter := stderr
	if jsonOutput {
		warningWriter = io.Discard
	}
	cfg, err := loadCityConfigFS(fs, filepath.Join(cityPath, "city.toml"), warningWriter)
	if err != nil {
		fmt.Fprintf(stderr, "gc rig list: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	hqPrefix := config.EffectiveHQPrefix(cfg)
	cityName := cfg.EffectiveCityName()
	resolveRigPaths(cityPath, cfg.Rigs)
	loaded := make(map[string]api.RigView, len(cr.Body))
	for _, rig := range cr.Body {
		loaded[rig.Name] = rig
	}
	suspState, _ := loadSuspensionState(fs, cityPath)
	suspNames := buildEffectiveSuspendedRigNames(cfg, suspState)

	// HQ running comes from rigListHQRunning, the same controller-socket ping
	// the local route uses, not a hardcoded true — it flips to false only if
	// the controller actually died between the ListRigs fetch and this render.
	// Computed for --json only: renderRigListText ignores Running and the probe
	// costs a socket dial (mirrors doRigList's guard). No wire field — rig list is not
	// remote-wired, and "the server handling the request IS the controller".
	hqRunning := true
	if jsonOutput {
		hqRunning = rigListHQRunning(cityPath)
	}
	cacheAgeS := cr.AgeSeconds
	result := RigListJSON{
		SchemaVersion: "1",
		CityPath:      cityPath,
		CityName:      cityName,
		CacheAgeS:     &cacheAgeS,
		Rigs: []RigListItem{{
			Name:    cityName,
			Path:    cityPath,
			Prefix:  hqPrefix,
			HQ:      true,
			Running: hqRunning,
			Beads:   rigBeadsStatus(fs, cityPath),
		}},
	}
	for i := range cfg.Rigs {
		rig := cfg.Rigs[i]
		suspended, running := suspNames[rig.Name], false
		federation, namespace := rigListFederation(&rig)
		if view, ok := loaded[rig.Name]; ok {
			suspended, running = view.Suspended, view.RunningCount > 0
		}
		suspendedAt := ""
		if suspended {
			suspendedAt = rigListSuspendedAt(suspState, rig.Name)
		}
		result.Rigs = append(result.Rigs, RigListItem{
			Name:                rig.Name,
			Path:                rig.Path,
			Prefix:              rig.EffectivePrefix(),
			DefaultBranch:       rig.EffectiveDefaultBranch(),
			Suspended:           suspended,
			SuspendedAt:         suspendedAt,
			Running:             running,
			DefaultSlingTarget:  rig.DefaultSlingTarget,
			DefaultSlingTargets: rig.DefaultSlingTargets,
			Federation:          federation,
			Namespace:           namespace,
			Beads:               rigBeadsStatus(fs, rig.Path),
		})
	}

	if jsonOutput {
		return renderRigListJSON(result, stdout, stderr)
	}
	renderRigListText(loadedCityName(cfg, cityPath), result, stdout)
	return 0
}

// rigListSuspendedAt formats the instant an explicitly suspended rig was
// suspended as RFC3339Nano UTC, or "" when the rig has no explicit suspend.
func rigListSuspendedAt(st suspensionstate.State, name string) string {
	at, ok := suspensionstate.RigSuspendedAt(st, name)
	if !ok {
		return ""
	}
	return at.UTC().Format(time.RFC3339Nano)
}

// renderRigListJSON finalizes the summary counts and writes result as one JSON
// line. Shared by the API-render and serverless rig-list paths so their JSON is
// single-sourced.
func renderRigListJSON(result RigListJSON, stdout, stderr io.Writer) int {
	result.Summary.Total = len(result.Rigs)
	result.Summary.Suspended = 0
	result.Summary.Running = 0
	for _, rig := range result.Rigs {
		if rig.Suspended {
			result.Summary.Suspended++
		}
		if rig.Running {
			result.Summary.Running++
		}
	}
	if err := writeCLIJSONLine(stdout, result); err != nil {
		fmt.Fprintf(stderr, "gc rig list: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return 0
}

// renderRigListText renders the human rig-list table from result. displayName is
// the HQ header name (loadedCityName), which intentionally differs from the HQ
// item's JSON Name (EffectiveCityName). Shared by both rig-list paths, so
// their human output is identical.
func renderRigListText(displayName string, result RigListJSON, stdout io.Writer) {
	w := func(s string) { fmt.Fprintln(stdout, s) } //nolint:errcheck // best-effort stdout
	w("")
	w(fmt.Sprintf("Rigs in %s:", result.CityPath))
	if len(result.Rigs) == 0 {
		return
	}
	hq := result.Rigs[0]
	w("")
	w(fmt.Sprintf("  %s (HQ):", displayName))
	w(fmt.Sprintf("    Prefix: %s", hq.Prefix))
	w(fmt.Sprintf("    Beads:  %s", hq.Beads))
	for _, rig := range result.Rigs[1:] {
		header := rig.Name
		if rig.Suspended {
			header += " (suspended)"
		}
		w("")
		w(fmt.Sprintf("  %s:", header))
		w(fmt.Sprintf("    Path:   %s", rig.Path))
		w(fmt.Sprintf("    Prefix: %s", rig.Prefix))
		if rig.DefaultBranch != "" {
			w(fmt.Sprintf("    Default branch: %s", rig.DefaultBranch))
		}
		if rig.Federation != "" {
			line := "    Federation: " + rig.Federation
			if rig.Namespace != "" {
				line += " (namespace: " + rig.Namespace + ")"
			}
			w(line + " (not enforced by this build)")
		}
		w(fmt.Sprintf("    Beads:  %s", rig.Beads))
	}
}

// RigListJSON is the JSON output format for "gc rig list --json".
type RigListJSON struct {
	SchemaVersion string         `json:"schema_version"`
	CityPath      string         `json:"city_path"`
	CityName      string         `json:"city_name"`
	Rigs          []RigListItem  `json:"rigs"`
	Summary       RigListSummary `json:"summary"`
	CacheAgeS     *float64       `json:"_cache_age_s,omitempty"`
}

// RigListItem is one rig entry in the JSON output.
type RigListItem struct {
	Name string `json:"name"`
	// Path is the absolute filesystem path to the rig directory, resolved from
	// city.toml by resolveRigPaths. Always absolute in output, regardless of
	// the relative form stored in city.toml.
	Path          string `json:"path"`
	Prefix        string `json:"prefix"`
	DefaultBranch string `json:"default_branch,omitempty"`
	HQ            bool   `json:"hq"`
	Suspended     bool   `json:"suspended"`
	// SuspendedAt is the UTC instant an explicitly suspended rig was
	// suspended (RFC3339, with fractional seconds). Empty when the rig is not explicitly suspended,
	// including a rig that is cold only via suspended_on_start.
	SuspendedAt         string   `json:"suspended_at,omitempty"`
	Running             bool     `json:"running"`
	DefaultSlingTarget  string   `json:"default_sling_target,omitempty"`
	DefaultSlingTargets []string `json:"default_sling_targets,omitempty"`
	// Federation and Namespace mirror the rig's federation settings. Each is
	// present only when it differs from its default ("city" and "shared"), so
	// output for a rig that sets neither is unchanged.
	Federation string `json:"federation,omitempty"`
	Namespace  string `json:"namespace,omitempty"`
	Beads      string `json:"beads"`
}

// rigListFederation returns the rig's federation and namespace for rig-list
// output, each blank when it is the default.
func rigListFederation(r *config.Rig) (federation, namespace string) {
	if r.FederationGuarded() {
		federation = r.EffectiveFederation()
	}
	if r.NamespaceExclusive() {
		namespace = r.EffectiveNamespace()
	}
	return federation, namespace
}

type RigListSummary struct {
	Total     int `json:"total"`
	Suspended int `json:"suspended"`
	Running   int `json:"running"`
}

// doRigList is the pure logic for "gc rig list". It reads rigs from city.toml
// and prints each with its prefix and beads status. Accepts an injected FS for
// testability.
//
// Rig paths are resolved to absolute form via resolveRigPaths before output;
// both JSON and text output reflect the on-disk absolute path regardless of
// how the rig path is declared in city.toml. The cityPath parameter must be
// absolute.
func doRigList(fs fsys.FS, cityPath string, jsonOutput bool, stdout, stderr io.Writer) int {
	configStderr := stderr
	if jsonOutput {
		configStderr = io.Discard
	}
	cfg, err := loadCityConfigFS(fs, filepath.Join(cityPath, "city.toml"), configStderr)
	if err != nil {
		if jsonOutput {
			return writeJSONError(stdout, stderr, "config_load_failed", fmt.Sprintf("gc rig list: %v", err), 1)
		}
		fmt.Fprintf(stderr, "gc rig list: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	resolveRigPaths(cityPath, cfg.Rigs)

	suspState, _ := loadSuspensionState(fs, cityPath)
	suspNames := buildEffectiveSuspendedRigNames(cfg, suspState)

	hqPrefix := config.EffectiveHQPrefix(cfg)
	cityName := cfg.EffectiveCityName()

	result := RigListJSON{
		SchemaVersion: "1",
		CityPath:      cityPath,
		CityName:      cityName,
	}
	// Running-status detection (rigListHQRunning + the per-rig session provider)
	// is computed for --json ONLY: the session provider forks tmux probes and
	// scales O(rigs), and the human table does not display running status
	// (renderRigListText ignores the Running field). Guarding it here preserves
	// the historical text-path fast path (~7x faster than --json for many rigs).
	hqRunning := false
	if jsonOutput {
		hqRunning = rigListHQRunning(cityPath)
	}
	result.Rigs = append(result.Rigs, RigListItem{
		Name:    cityName,
		Path:    cityPath,
		Prefix:  hqPrefix,
		HQ:      true,
		Running: hqRunning,
		Beads:   rigBeadsStatus(fs, cityPath),
	})
	// Build the session provider once and share it across rigs:
	// constructing it per rig reopened the session store and re-forked
	// tmux probes, making --json scale O(rigs) in subprocesses (~7x
	// slower than the text path, which skips running-status detection).
	var sp runtime.Provider
	if jsonOutput && len(cfg.Rigs) > 0 {
		sp, err = rigListSessionProvider()
		if err != nil {
			return writeJSONError(stdout, stderr, "session_provider_failed", fmt.Sprintf("gc rig list: %v", err), 1)
		}
	}
	for i := range cfg.Rigs {
		running := false
		if jsonOutput {
			running = rigHasRunningAgent(cfg, cfg.Rigs[i].Name, sp)
		}
		federation, namespace := rigListFederation(&cfg.Rigs[i])
		suspendedAt := rigListSuspendedAt(suspState, cfg.Rigs[i].Name)
		result.Rigs = append(result.Rigs, RigListItem{
			Name:                cfg.Rigs[i].Name,
			Path:                cfg.Rigs[i].Path,
			Prefix:              cfg.Rigs[i].EffectivePrefix(),
			DefaultBranch:       cfg.Rigs[i].EffectiveDefaultBranch(),
			Suspended:           suspNames[cfg.Rigs[i].Name],
			SuspendedAt:         suspendedAt,
			Running:             running,
			DefaultSlingTarget:  cfg.Rigs[i].DefaultSlingTarget,
			DefaultSlingTargets: cfg.Rigs[i].DefaultSlingTargets,
			Federation:          federation,
			Namespace:           namespace,
			Beads:               rigBeadsStatus(fs, cfg.Rigs[i].Path),
		})
	}

	if jsonOutput {
		return renderRigListJSON(result, stdout, stderr)
	}
	renderRigListText(loadedCityName(cfg, cityPath), result, stdout)
	return 0
}

// rigHasRunningAgent reports whether any agent scoped to rigName has a live
// session. The caller supplies the session provider so a single provider can
// be reused across rigs instead of reconstructed per rig (see doRigList).
func rigHasRunningAgent(cfg *config.City, rigName string, sp runtime.Provider) bool {
	if cfg == nil || rigName == "" || sp == nil {
		return false
	}
	cityName := cfg.EffectiveCityName()
	for i := range cfg.Agents {
		a := cfg.Agents[i]
		if a.Dir != rigName {
			continue
		}
		sp0 := scaleParamsFor(&a)
		if isMultiSessionCfgAgent(&a) {
			for _, qualifiedInstance := range discoverPoolInstances(a.Name, a.Dir, sp0, &a, cityName, cfg.Workspace.SessionTemplate, sp) {
				if sp.IsRunning(sessionName(nil, cityName, qualifiedInstance, cfg.Workspace.SessionTemplate)) {
					return true
				}
			}
			continue
		}
		if sp.IsRunning(sessionName(nil, cityName, a.QualifiedName(), cfg.Workspace.SessionTemplate)) {
			return true
		}
	}
	return false
}

// rigBeadsStatus returns a human-readable beads status for a directory.
// It reports only fully initialized stores; the rig-add guard below uses a
// broader "dangerous to initialize over" check for partial store evidence.
func rigBeadsStatus(fs fsys.FS, dir string) string {
	metaPath := filepath.Join(dir, ".beads", "metadata.json")
	if _, err := fs.Stat(metaPath); err == nil {
		return "initialized"
	}
	return "not initialized"
}

func newRigSuspendCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "suspend [name]",
		Short: "Suspend a rig (reconciler will skip its agents)",
		Long: `Suspend a rig by recording the suspension in the runtime state file
(.gc/runtime/suspension-state.json).

All agents scoped to the suspended rig are effectively suspended —
the reconciler skips them and gc hook returns empty. The rig's beads
database remains accessible. Use "gc rig resume" to restore.

Suspension state is stored in the runtime directory, not city.toml,
so it is local to this machine and does not need to be committed.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if jsonOutput {
				rigName := ""
				if len(args) > 0 {
					rigName = args[0]
				} else if ctx, err := resolveContext(); err == nil {
					rigName = ctx.RigName
				}
				if cmdRigSuspend(args, io.Discard, stderr) != 0 {
					return errExit
				}
				return writeManagementActionJSON(stdout, managementActionResult{
					Command:   commandName("rig", "suspend"),
					Action:    "suspend",
					Name:      rigName,
					Rig:       rigName,
					Suspended: managementBoolPtr(true),
				})
			}
			if cmdRigSuspend(args, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeRigNames,
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output in JSONL format")
	return cmd
}

// cmdRigSuspend is the CLI entry point for suspending a rig.
func cmdRigSuspend(args []string, stdout, stderr io.Writer) int {
	ctx, err := resolveContext()
	if err != nil {
		fmt.Fprintf(stderr, "gc rig suspend: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	rigName := ctx.RigName
	if len(args) > 0 {
		rigName = args[0]
	}
	if rigName == "" {
		fmt.Fprintln(stderr, "gc rig suspend: missing rig name") //nolint:errcheck // best-effort stderr
		return 1
	}
	cityPath := ctx.CityPath
	if c := apiClient(cityPath); c != nil {
		err := c.SuspendRig(rigName)
		if err == nil {
			fmt.Fprintf(stdout, "Suspended rig '%s'\n", rigName) //nolint:errcheck // best-effort stdout
			return 0
		}
		if !api.ShouldFallback(c, err) {
			fmt.Fprintf(stderr, "gc rig suspend: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		// Connection error — fall through to direct mutation.
	}
	return finishDirectRigSuspension(cityPath, "suspend", doRigSuspend(fsys.OSFS{}, cityPath, rigName, stdout, stderr), stderr)
}

// errRigReloadIncomplete reports that a running controller answered the
// reload request without applying the new config.
var errRigReloadIncomplete = errors.New("controller reload did not complete")

// reloadControllerConfigAndWait asks the running controller to reload config
// and returns once it has applied it. `gc rig add` needs this: a reload that is
// only queued leaves the controller serving `gc ready` from the pre-rig config
// until its reconcile tick starts the reload, so work created in the new rig
// right after the add is missing from a controller-served answer. Only an
// absent controller (no socket, a refused connection, or an unavailable
// controller) wakes the supervisor as reloadControllerConfig does; any other
// failed exchange with a running controller reports errRigReloadIncomplete.
// The reply is returned only when the controller applied the config.
func reloadControllerConfigAndWait(cityPath string) (reloadControlReply, error) {
	if onWorkerSite(cityPath) {
		return reloadControlReply{}, errWorkerSiteNoController
	}
	reply, err := sendReloadControlRequestHook(cityPath, reloadControlRequest{Wait: true, Timeout: "5m"})
	if err != nil {
		// No controller listening: wake the supervisor; a later start reads the saved rig.
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, errControllerUnavailable) {
			return reloadControlReply{}, pokeSupervisor()
		}
		// A controller answered the connection but the exchange failed (timeout,
		// unresponsive, unparsable reply): the rig is saved but may not be served yet.
		return reloadControlReply{}, fmt.Errorf("%w: %w", errRigReloadIncomplete, err)
	}
	if reply.Outcome != reloadOutcomeApplied && reply.Outcome != reloadOutcomeNoChange {
		return reloadControlReply{}, fmt.Errorf("%w: outcome=%q error=%q message=%q", errRigReloadIncomplete, reply.Outcome, reply.Error, reply.Message)
	}
	return reply, nil
}

// Direct writes bypass the API's mutateAndPoke path. Reload the running
// controller so its rig store picks up the changed background-refresh gate.
func finishDirectRigSuspension(cityPath, action string, code int, stderr io.Writer) int {
	if code != 0 {
		return code
	}
	// A running controller must finish reloading before new work can use the
	// rig's refreshed store.
	reply, err := sendReloadControlRequestHook(cityPath, reloadControlRequest{Wait: true, Timeout: "5m"})
	// No controller listening (no socket, or a stale socket that refuses
	// connections). A later controller start reads the saved state.
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
		return 0
	}
	if err == nil && reply.Outcome != reloadOutcomeApplied && reply.Outcome != reloadOutcomeNoChange {
		err = fmt.Errorf("controller reload did not complete: outcome=%q error=%q message=%q", reply.Outcome, reply.Error, reply.Message)
	}
	if err != nil {
		fmt.Fprintf(stderr, "gc rig %s: state saved but controller reload failed: %v; run gc reload\n", action, err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return 0
}

// doRigSuspend records rig suspension in the runtime state file.
// Accepts an injected FS for testability.
func doRigSuspend(fs fsys.FS, cityPath, rigName string, stdout, stderr io.Writer) int {
	tomlPath := filepath.Join(cityPath, "city.toml")
	cfg, err := loadCityConfigForEditFS(fs, tomlPath)
	if err != nil {
		fmt.Fprintf(stderr, "gc rig suspend: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	found := false
	for _, r := range cfg.Rigs {
		if r.Name == rigName {
			found = true
			break
		}
	}
	if !found {
		fmt.Fprintln(stderr, rigNotFoundMsg("gc rig suspend", rigName, cfg)) //nolint:errcheck // best-effort stderr
		return 1
	}

	changed, err := updateRigSuspension(fs, cityPath, rigName, suspendRigInState)
	if err != nil {
		fmt.Fprintf(stderr, "gc rig suspend: updating state: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if !changed {
		fmt.Fprintf(stdout, "Rig '%s' is already suspended\n", rigName) //nolint:errcheck // best-effort stdout
		return 0
	}
	for _, r := range cfg.Rigs {
		if r.Name == rigName {
			retireSuspendedScopesWithoutController(cityPath, []string{resolveStoreScopeRoot(cityPath, r.Path)}, false, stderr)
		}
	}

	fmt.Fprintf(stdout, "Suspended rig '%s'\n", rigName) //nolint:errcheck // best-effort stdout
	return 0
}

func newRigResumeCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "resume [name]",
		Short: "Resume a suspended rig",
		Long: `Resume a suspended rig by recording an explicit "resumed" preference
in .gc/runtime/suspension-state.json. The override sticks across city restarts
even when the rig declares suspended_on_start = true.

The reconciler will start the rig's agents on its next tick.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if jsonOutput {
				rigName := ""
				if len(args) > 0 {
					rigName = args[0]
				} else if ctx, err := resolveContext(); err == nil {
					rigName = ctx.RigName
				}
				if cmdRigResume(args, io.Discard, stderr) != 0 {
					return errExit
				}
				return writeManagementActionJSON(stdout, managementActionResult{
					Command:   commandName("rig", "resume"),
					Action:    "resume",
					Name:      rigName,
					Rig:       rigName,
					Suspended: managementBoolPtr(false),
				})
			}
			if cmdRigResume(args, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeRigNames,
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output in JSONL format")
	return cmd
}

// cmdRigResume is the CLI entry point for resuming a suspended rig.
func cmdRigResume(args []string, stdout, stderr io.Writer) int {
	ctx, err := resolveContext()
	if err != nil {
		fmt.Fprintf(stderr, "gc rig resume: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	rigName := ctx.RigName
	if len(args) > 0 {
		rigName = args[0]
	}
	if rigName == "" {
		fmt.Fprintln(stderr, "gc rig resume: missing rig name") //nolint:errcheck // best-effort stderr
		return 1
	}
	cityPath := ctx.CityPath
	if c := apiClient(cityPath); c != nil {
		err := c.ResumeRig(rigName)
		if err == nil {
			fmt.Fprintf(stdout, "Resumed rig '%s'\n", rigName) //nolint:errcheck // best-effort stdout
			return 0
		}
		if !api.ShouldFallback(c, err) {
			fmt.Fprintf(stderr, "gc rig resume: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		// Connection error — fall through to direct mutation.
	}
	return finishDirectRigSuspension(cityPath, "resume", doRigResume(fsys.OSFS{}, cityPath, rigName, stdout, stderr), stderr)
}

// doRigResume removes rig suspension from the runtime state file.
// Records an explicit "resumed" preference in .gc/runtime/suspension-state.json.
// The legacy `suspended` field in city.toml is left untouched — `gc doctor`
// flags it as a deprecated-field warning and users migrate by renaming
// it to suspended_on_start (or removing it).
// Accepts an injected FS for testability.
func doRigResume(fs fsys.FS, cityPath, rigName string, stdout, stderr io.Writer) int {
	tomlPath := filepath.Join(cityPath, "city.toml")
	cfg, err := loadCityConfigForEditFS(fs, tomlPath)
	if err != nil {
		fmt.Fprintf(stderr, "gc rig resume: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	found := false
	for _, r := range cfg.Rigs {
		if r.Name == rigName {
			found = true
			break
		}
	}
	if !found {
		fmt.Fprintln(stderr, rigNotFoundMsg("gc rig resume", rigName, cfg)) //nolint:errcheck // best-effort stderr
		return 1
	}

	changed, err := updateRigSuspension(fs, cityPath, rigName, resumeRigInState)
	if err != nil {
		fmt.Fprintf(stderr, "gc rig resume: updating state: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if !changed {
		fmt.Fprintf(stdout, "Rig '%s' is not suspended\n", rigName) //nolint:errcheck // best-effort stdout
		return 0
	}

	fmt.Fprintf(stdout, "Resumed rig '%s'\n", rigName) //nolint:errcheck // best-effort stdout
	return 0
}

func newRigRemoveCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a rig from the city",
		Long: `Remove a rig from the current city's configuration.

Removes the rig entry from city.toml and removes its machine-local path
binding from .gc/site.toml.`,
		Example: `  gc rig remove myrig`,
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if jsonOutput {
				if cmdRigRemove(args[0], io.Discard, stderr) != 0 {
					return errExit
				}
				return writeManagementActionJSON(stdout, managementActionResult{
					Command: commandName("rig", "remove"),
					Action:  "remove",
					Name:    args[0],
					Rig:     args[0],
				})
			}
			if cmdRigRemove(args[0], stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeRigNames,
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output in JSONL format")
	return cmd
}

// cmdRigRemove removes a rig from the current city and its local site binding.
func cmdRigRemove(rigName string, stdout, stderr io.Writer) int {
	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "gc rig remove: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	tomlPath := filepath.Join(cityPath, "city.toml")
	cfg, err := loadCityConfigForEditFS(fsys.OSFS{}, tomlPath)
	if err != nil {
		fmt.Fprintf(stderr, "gc rig remove: loading config: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Remove the rig and every block that would dangle without it (#3666).
	if !cfg.RemoveRig(rigName) {
		// city.toml has no entry, but .gc/site.toml may still carry a
		// machine-local binding orphaned by an out-of-band city.toml edit
		// (a hand edit, a git pull, or a regeneration script never touches
		// the machine-local file). Clean that up instead of just erroring,
		// since the command's own help text promises it removes the site
		// binding too (#8337).
		binding, err := config.LoadSiteBinding(fsys.OSFS{}, cityPath)
		if err != nil {
			fmt.Fprintf(stderr, "gc rig remove: loading site binding: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		hasOrphanBinding := false
		for _, r := range binding.Rigs {
			if strings.TrimSpace(r.Name) == rigName {
				hasOrphanBinding = true
				break
			}
		}
		if !hasOrphanBinding {
			fmt.Fprintln(stderr, rigNotFoundMsg("gc rig remove", rigName, cfg)) //nolint:errcheck // best-effort stderr
			return 1
		}
		if err := config.PersistRigSiteBindingsRemovingRigs(fsys.OSFS{}, cityPath, cfg.Rigs, rigName); err != nil {
			fmt.Fprintf(stderr, "gc rig remove: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		fmt.Fprintf(stdout, "Rig '%s' is not declared in city.toml; removed its orphaned .gc/site.toml binding\n", rigName) //nolint:errcheck // best-effort stdout
		return 0
	}

	// Detach before changing city.toml. If its write fails, the configured rig
	// still resolves through the durable path record and retrying removal can
	// finish the config mutation without a dead ownership record.
	if err := removeProviderScopeOwnershipRecord(cityPath, "rig:"+rigName); err != nil {
		fmt.Fprintf(stderr, "gc rig remove: retiring provider scope ownership: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := writeRigRemoval(tomlPath, cfg, rigName, stderr); err != nil {
		fmt.Fprintf(stderr, "gc rig remove: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Regenerate routes.
	resolveRigPaths(cityPath, cfg.Rigs)
	allRigs := collectRigRoutes(cityPath, cfg)
	if err := writeAllRoutes(allRigs); err != nil {
		fmt.Fprintf(stderr, "gc rig remove: warning: writing routes: %v\n", err) //nolint:errcheck // best-effort stderr
	}

	_ = reloadControllerConfig(cityPath)
	fmt.Fprintf(stdout, "Removed rig '%s'\n", rigName) //nolint:errcheck // best-effort stdout
	return 0
}

// writeRigRemoval writes cfg, from which rigName was just removed, to
// city.toml and .gc/site.toml. It deletes the rig's blocks from city.toml in
// place so the file's comments survive (#7899), and falls back to rewriting
// the whole file, which drops them, only when that edit cannot be proven; it
// says so on stderr when it does.
func writeRigRemoval(tomlPath string, cfg *config.City, rigName string, stderr io.Writer) error {
	err := config.RemoveRigAndWriteSiteBindingsForEdit(fsys.OSFS{}, tomlPath, cfg, rigName)
	if !errors.Is(err, config.ErrSurgicalRigRemoveUnsupported) {
		return err
	}
	fmt.Fprintf(stderr, "gc rig remove: warning: %v; rewriting city.toml in full instead, which drops its comments\n", err) //nolint:errcheck // best-effort stderr
	return config.WriteCityAndRigSiteBindingsForEditRemovingRigs(fsys.OSFS{}, tomlPath, cfg, rigName)
}

// writeBeadsEnvGTRoot writes or updates GT_ROOT in <rigPath>/.beads/.env.
// Preserves existing entries, only replaces the GT_ROOT line.
func writeBeadsEnvGTRoot(fs fsys.FS, rigPath, cityPath string) error {
	envPath := filepath.Join(rigPath, ".beads", ".env")

	// Read existing .env content (may not exist).
	existing, err := fs.ReadFile(envPath)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("reading %s: %w", envPath, err)
	}

	// Parse existing lines, replacing GT_ROOT if found.
	var lines []string
	found := false
	if len(existing) > 0 {
		for _, line := range strings.Split(string(existing), "\n") {
			if strings.HasPrefix(line, "GT_ROOT=") {
				lines = append(lines, fmt.Sprintf("GT_ROOT=%s", cityPath))
				found = true
			} else {
				lines = append(lines, line)
			}
		}
	}
	if !found {
		// Remove trailing empty line before appending.
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		lines = append(lines, fmt.Sprintf("GT_ROOT=%s", cityPath))
	}

	content := strings.Join(lines, "\n")
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}

	if err := ensureBeadsDir(fs, filepath.Join(rigPath, ".beads")); err != nil {
		return fmt.Errorf("creating .beads dir: %w", err)
	}
	return fs.WriteFile(envPath, []byte(content), 0o644)
}

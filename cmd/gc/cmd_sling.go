package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/gastownhall/gascity/internal/agentutil"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/git"
	"github.com/gastownhall/gascity/internal/graphroute"
	"github.com/gastownhall/gascity/internal/graphv2"
	"github.com/gastownhall/gascity/internal/opjournal"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/shellquote"
	"github.com/gastownhall/gascity/internal/sling"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
	"github.com/gastownhall/gascity/internal/storeref"
	"github.com/gastownhall/gascity/internal/telemetry"
	"github.com/gastownhall/gascity/internal/worker"
)

func init() {
	sling.SetTracer(func(format string, args ...any) {
		path := strings.TrimSpace(os.Getenv("GC_SLING_TRACE"))
		if path == "" {
			return
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return
		}
		defer f.Close()                                                                                    //nolint:errcheck
		fmt.Fprintf(f, "%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), fmt.Sprintf(format, args...)) //nolint:errcheck
	})
}

// slingStdin returns the reader for --stdin input. Extracted for testability.
var slingStdin = func() io.Reader { return os.Stdin }

// BeadQuerier is an alias for sling.BeadQuerier.
type BeadQuerier = sling.BeadQuerier

// BeadChildQuerier is an alias for sling.BeadChildQuerier.
type BeadChildQuerier = sling.BeadChildQuerier

func newSlingCmd(stdout, stderr io.Writer) *cobra.Command {
	var formula bool
	var nudge bool
	var force bool
	var title string
	var vars []string
	var merge string
	var noConvoy bool
	var owned bool
	var reassign bool
	var onFormula string
	var dryRun bool
	var noFormula bool
	var fromStdin bool
	var scopeKind string
	var scopeRef string
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "sling [target] <bead-or-formula-or-text>",
		Short: "Route work to a session config or agent",
		Long: `Route a bead to a session config or agent using the target's sling_query.

The target is an agent qualified name (e.g. "mayor" or "hello-world/polecat").
The second argument is a bead ID, a formula name when --formula is set, or
arbitrary text (which auto-creates a task bead).

When target is omitted, the bead's rig prefix is used to look up the rig's
default_sling_targets (or default_sling_target) from config and one is chosen
at random. Requires --formula to have an explicit target.
Inline text also requires an explicit target.

With --formula, the formula is instantiated and its root bead is routed to
the target. v2 formulas — those declaring [requires]
formula_compiler = ">=2.0.0" — start a workflow; v1 formulas
instantiate a wisp (ephemeral molecule). A v2 formula that references
{{convoy_id}} or contains a drain step requires a target convoy: route it
with gc sling <target> <bead> --on <formula>, or attach it with gc formula
cook --attach. Formula slings to a pool (multi-session) target are rejected
unless the compiled root is Ready-visible — a v2 workflow root or a
root-only wisp. See docs/reference/specs/formula-spec-v2.md for the formula
format and contract details.

Examples:
  gc sling my-rig/claude BL-42              # route existing bead
  gc sling my-rig/claude "write a README"   # create bead from text, then route
  gc sling mayor code-review --formula      # instantiate formula, route its root
  echo "fix login" | gc sling mayor --stdin # read bead text from stdin`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			argError := func(message string) error {
				if jsonOutput {
					return exitForCode(writeJSONError(stdout, stderr, "invalid_arguments", message, 1))
				}
				fmt.Fprintln(stderr, message) //nolint:errcheck // best-effort stderr
				return errExit
			}
			if fromStdin {
				if len(args) != 1 {
					return argError("gc sling: --stdin requires exactly 1 argument (target)")
				}
			} else if len(args) < 1 || len(args) > 2 {
				return argError("gc sling: requires 1 or 2 arguments: [target] <bead-or-formula>")
			}
			if owned && noConvoy {
				return argError("gc sling: --owned requires a convoy (cannot use with --no-convoy)")
			}
			if merge != "" && !beadmeta.IsKnownMergeStrategy(merge) {
				return argError("gc sling: --merge must be direct, mr, or local")
			}
			if (strings.TrimSpace(scopeKind) == "") != (strings.TrimSpace(scopeRef) == "") {
				return argError("gc sling: --scope-kind and --scope-ref must be provided together")
			}
			if scopeKind != "" && scopeKind != "city" && scopeKind != "rig" {
				return argError("gc sling: --scope-kind must be city or rig")
			}
			code := 0
			if jsonOutput {
				code = cmdSlingWithJSON(args, formula, nudge, force, title, vars, merge, noConvoy, owned, reassign, onFormula, noFormula, fromStdin, dryRun, scopeKind, scopeRef, true, stdout, stderr)
			} else {
				code = cmdSling(args, formula, nudge, force, title, vars, merge, noConvoy, owned, reassign, onFormula, noFormula, fromStdin, dryRun, scopeKind, scopeRef, stdout, stderr)
			}
			return exitForCode(code)
		},
	}
	cmd.Flags().BoolVarP(&formula, "formula", "f", false, "treat argument as formula name")
	cmd.Flags().BoolVar(&nudge, "nudge", false, "nudge target after routing")
	cmd.Flags().BoolVar(&force, "force", false, "suppress warnings, allow cross-rig routing, allow formulas v2 workflow replacement, re-route a bead whose gc.routed_to names another agent, and for direct bead routes dispatch even if the bead does not resolve in the local store")
	cmd.Flags().StringVarP(&title, "title", "t", "", "wisp root bead title (with --formula or --on)")
	cmd.Flags().StringArrayVar(&vars, "var", nil, "variable substitution for formula (key=value, repeatable)")
	cmd.Flags().StringVar(&merge, "merge", "", "merge strategy: direct, mr, or local")
	cmd.Flags().BoolVar(&noConvoy, "no-convoy", false, "skip auto-convoy creation")
	cmd.Flags().BoolVar(&owned, "owned", false, "mark auto-convoy as owned (skip auto-close)")
	cmd.Flags().BoolVar(&reassign, "reassign", false, "clear any existing human assignee before routing (for human→pool handoff)")
	cmd.Flags().StringVar(&onFormula, "on", "", "attach wisp from formula to bead before routing")
	cmd.Flags().BoolVarP(&dryRun, "dry-run", "n", false, "show what would be done without executing")
	cmd.Flags().BoolVar(&noFormula, "no-formula", false, "suppress default formula (route raw bead)")
	cmd.Flags().BoolVar(&fromStdin, "stdin", false, "read bead text from stdin (first line = title, rest = description)")
	cmd.Flags().StringVar(&scopeKind, "scope-kind", "", "logical workflow scope kind for formulas v2 launches")
	cmd.Flags().StringVar(&scopeRef, "scope-ref", "", "logical workflow scope ref for formulas v2 launches")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output dispatch result in JSON format")
	cmd.MarkFlagsMutuallyExclusive("formula", "on")
	cmd.MarkFlagsMutuallyExclusive("no-formula", "formula")
	cmd.MarkFlagsMutuallyExclusive("no-formula", "on")
	cmd.MarkFlagsMutuallyExclusive("stdin", "formula")
	_ = cmd.Flags().SetAnnotation("scope-kind", cobra.BashCompOneRequiredFlag, []string{"scope-ref"})
	_ = cmd.Flags().SetAnnotation("scope-ref", cobra.BashCompOneRequiredFlag, []string{"scope-kind"})
	return cmd
}

// slingOpts is an alias for sling.SlingOpts.
type slingOpts = sling.SlingOpts

var (
	slingPokeController        = pokeController
	slingPokeControlDispatcher = pokeControlDispatch
	slingOpenCityStore         = openCityStoreAt
)

// slingDeps is an alias for sling.SlingDeps.
type slingDeps = sling.SlingDeps

// SlingRunner is an alias for sling.SlingRunner.
type SlingRunner = sling.SlingRunner

// shellSlingRunner runs a command through the platform's command interpreter
// (runtime.ShellCommandContext: `sh -c` on Unix, PowerShell on Windows) and
// returns stdout. A command the platform refuses
// (runtime.ShellCommandUnavailable) starts nothing.
// Times out after 30 seconds. If dir is non-empty, the command runs in
// that directory (needed for rig-scoped beads whose .beads/ lives there).
// Extra env vars are appended to the process environment.
func shellSlingRunner(dir, command string, env map[string]string) (string, error) {
	if reason := runtime.ShellCommandUnavailable(command); reason != "" {
		return "", fmt.Errorf("sling query refused: %s", reason)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd, err := runtime.ShellCommandContext(ctx, command)
	if err != nil {
		return "", fmt.Errorf("running %q: %w", command, err)
	}
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = mergeRuntimeEnv(os.Environ(), env)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("running %q: %w", command, err)
	}
	return string(out), nil
}

// slingTargetIndex selects an index into a rig's default_sling_targets. It is a
// package seam (default: math/rand) so tests and future sling characterization
// can make the otherwise-random target selection deterministic — mirroring the
// clock-injection seam (Phase 0.2). See SetSlingTargetIndexForTest.
var slingTargetIndex = rand.Intn //nolint:gosec // random target selection, not security-critical

// SetSlingTargetIndexForTest overrides slingTargetIndex and returns a restore
// func. Test/characterization only.
func SetSlingTargetIndexForTest(fn func(n int) int) (restore func()) {
	prev := slingTargetIndex
	slingTargetIndex = fn
	return func() { slingTargetIndex = prev }
}

// inferSling1ArgTarget resolves the routing target for a 1-arg `gc sling <bead>`
// from the bead's rig default_sling_target(s), probing the existing source bead
// for its prefix. It is the store-touching pre-core orchestration extracted from
// cmdSlingWithJSON so it can be tested in isolation (deterministically via the
// slingTargetIndex seam). On failure it returns a non-empty (errCode, errMsg)
// pair for the caller's fail() path and leaves target empty.
func inferSling1ArgTarget(cfg *config.City, cityPath, beadOrFormula string, isFormula bool) (target string, sourceBead existingSlingSourceBead, errCode, errMsg string) {
	if isFormula {
		return "", sourceBead, "invalid_arguments", "gc sling: --formula requires explicit target"
	}
	sourceBead, err := probeExistingSlingSourceBead(cfg, cityPath, beadOrFormula)
	if err != nil {
		return "", sourceBead, "source_bead_probe_failed", fmt.Sprintf("gc sling: %v", err)
	}
	if !canInferSlingDefaultTargetFromBead(cfg, beadOrFormula) && !sourceBead.exists {
		return "", sourceBead, "invalid_arguments", fmt.Sprintf("gc sling: inline text requires explicit target; usage: gc sling <target> %q", beadOrFormula)
	}
	bp := sling.BeadPrefixForCity(cfg, beadOrFormula)
	if sourceBead.prefix != "" {
		bp = sourceBead.prefix
	}
	if bp == "" {
		return "", sourceBead, "target_resolve_failed", fmt.Sprintf("gc sling: cannot derive rig from bead %q (no prefix)", beadOrFormula)
	}
	rig, found := findRigByPrefix(cfg, bp)
	if !found {
		return "", sourceBead, "target_resolve_failed", fmt.Sprintf("gc sling: no rig with prefix %q for bead %s", bp, beadOrFormula)
	}
	switch {
	case len(rig.DefaultSlingTargets) > 0:
		for _, t := range rig.DefaultSlingTargets {
			if t == "" {
				return "", sourceBead, "target_resolve_failed", fmt.Sprintf("gc sling: rig %q has an empty entry in default_sling_targets", rig.Name)
			}
		}
		return rig.DefaultSlingTargets[slingTargetIndex(len(rig.DefaultSlingTargets))], sourceBead, "", ""
	case rig.DefaultSlingTarget != "":
		return rig.DefaultSlingTarget, sourceBead, "", ""
	default:
		return "", sourceBead, "target_resolve_failed", fmt.Sprintf("gc sling: rig %q has no default_sling_target or default_sling_targets", rig.Name)
	}
}

// readSlingStdinBead reads --stdin bead text (first line = title, rest =
// description) via the injectable slingStdin() seam. Extracted from
// cmdSlingWithJSON so the parse is independently testable. On failure it returns
// a non-empty (errCode, errMsg) pair for the caller's fail() path.
func readSlingStdinBead() (title, description, errCode, errMsg string) {
	data, err := io.ReadAll(slingStdin())
	if err != nil {
		return "", "", "stdin_read_failed", fmt.Sprintf("gc sling: reading stdin: %v", err)
	}
	content := strings.TrimRight(string(data), "\n")
	if content == "" {
		return "", "", "invalid_arguments", "gc sling: --stdin: no input received"
	}
	lines := strings.SplitN(content, "\n", 2)
	title = lines[0]
	if len(lines) > 1 {
		description = strings.TrimSpace(lines[1])
	}
	return title, description, "", ""
}

// openSlingStore selects and opens the store the sling writes to: the source
// bead's own store when it already exists, else the store resolved from the
// target agent/bead. Store-touching pre-core orchestration extracted from
// cmdSlingWithJSON. On failure it returns a non-empty (errCode, errMsg) pair.
func openSlingStore(cfg *config.City, cityPath, beadOrFormula string, sourceBead existingSlingSourceBead, a config.Agent) (storeDir string, store beads.Store, errCode, errMsg string) {
	if sourceBead.exists && sourceBead.inBinding {
		// The probe found the bead in the city binding (a relic the storage
		// migration or the rig importer moved there under its own id): act on
		// that same store, so the probe and the write agree. The scope, and
		// with it storeDir, still comes from the id's prefix.
		binding := slingResidenceBinding(cityPath)
		if binding == nil {
			return "", nil, "store_open_failed", fmt.Sprintf("gc sling: %s was found in the city binding, which is no longer available", beadOrFormula)
		}
		return sourceBead.storeDir, binding, "", ""
	}
	if sourceBead.exists {
		s, err := openAuthoritativeStoreAtForCity(sourceBead.storeDir, cityPath)
		if err != nil {
			return "", nil, "store_open_failed", fmt.Sprintf("gc sling: opening store %s: %v", sourceBead.storeDir, err)
		}
		return sourceBead.storeDir, s, "", ""
	}
	storeDir, store, err := openSlingStoreForSource(cfg, cityPath, beadOrFormula, a)
	if err != nil {
		return "", nil, "store_open_failed", fmt.Sprintf("gc sling: %v", err)
	}
	return storeDir, store, "", ""
}

// slingCoordinationBeadRefusal refuses a sling of id when the city's class
// binding holds it and work, the store the sling acts on, does not: a bead in
// the reserved coordination-class namespace, such as the workflow root a v2
// gc formula cook mints on a split city. gc sling routes work-ledger beads and
// cannot route one the binding holds (#5974); without this the sling reports
// the bead missing and points at --force, which cannot route it either. When
// work holds the id (the prefix is only advisory on work stores) the bead
// routes as before, and an id no store holds keeps the missing-bead path. A
// work store that cannot be read is left to the sling's own read of it, which
// reports the failure.
//
// A binding that cannot be read, when work does not hold the id, leaves
// whether the binding holds it unknown: that is probeErr, a read failure the
// caller reports as such, never the refusal.
func slingCoordinationBeadRefusal(cityPath, id string, work sling.BeadQuerier) (refusal, probeErr error) {
	if _, reserved := reservedClassPrefixForID(id); !reserved || !isBeadIDCandidate(id) {
		return nil, nil
	}
	binding := slingResidenceBinding(cityPath)
	if binding == nil {
		return nil, nil
	}
	if work != nil {
		if held, err := sling.ProbeBeadInStore(work, id); err != nil || held {
			return nil, nil
		}
	}
	held, err := sling.ProbeBeadInStore(binding, id)
	if err != nil {
		return nil, fmt.Errorf("%s is not in the work ledger, and the city's infrastructure store, which mints ids like it, could not be read: %w", id, err)
	}
	if !held {
		return nil, nil
	}
	return fmt.Errorf("%s is in this city's infrastructure store (workflow roots and steps, sessions, mail, order runs, queued nudges), and gc sling routes only work-ledger beads. To run a formula, launch it with gc sling <target> <formula> --formula, or with --on <formula> against a work bead; gc formula cook only creates a workflow's beads", id), nil
}

// applySlingInlineBead resolves inline-text mode: when the sling argument is prose
// rather than a bead ID (and not a formula), it creates a task bead from the text
// and returns the new bead ID, or under --dry-run marks it preview-only. It is the
// last store-touching pre-core orchestration chunk extracted from cmdSlingWithJSON
// so it can be tested in isolation, alongside resolveSlingTargetAndBead and
// openSlingStore. finalBead is the (possibly newly created) bead/formula to route;
// inlineText reports whether the text is preview-only. On failure it returns a
// non-empty (errCode, errMsg) pair for the caller's fail() path. The "found
// existing bead" notice and the "Created …" line are emitted here to preserve the
// exact stderr/stdout ordering of the original inline block.
func applySlingInlineBead(cfg *config.City, beadOrFormula string, isFormula, dryRun bool, sourceBead existingSlingSourceBead, store beads.Store, storeRef, stdinDescription string, humanStdout, stderr io.Writer) (finalBead string, inlineText bool, errCode, errMsg string) {
	finalBead = beadOrFormula
	if sourceBead.exists && looksLikeInlineText(cfg, finalBead) {
		fmt.Fprintf(stderr, "gc sling: found existing bead %q in %s; routing it instead of creating inline text\n", finalBead, storeRef) //nolint:errcheck // best-effort stderr
	}
	// Inline text mode: if the argument doesn't look like a bead ID
	// (and we're not in formula mode), create a task bead from the text.
	// During dry-run, mark the text as preview-only instead of creating it.
	if isFormula {
		return finalBead, false, "", ""
	}
	inlineProbeStore := store
	if !sourceBead.exists && sourceBead.checked && looksLikeInlineText(cfg, finalBead) {
		inlineProbeStore = nil
	}
	createInlineBead, previewInlineText, err := resolveInlineBeadAction(cfg, finalBead, dryRun, inlineProbeStore)
	if err != nil {
		return finalBead, false, "inline_bead_resolve_failed", fmt.Sprintf("gc sling: %v", err)
	}
	inlineText = previewInlineText
	if createInlineBead {
		created, err := store.Create(beads.Bead{Title: finalBead, Description: stdinDescription, Type: slingInlineBeadType})
		if err != nil {
			return finalBead, false, "bead_create_failed", fmt.Sprintf("gc sling: creating bead: %v", err)
		}
		fmt.Fprintf(humanStdout, "Created %s — %q\n", created.ID, finalBead) //nolint:errcheck // best-effort stdout
		finalBead = created.ID
	}
	return finalBead, inlineText, "", ""
}

// resolveSlingTargetAndBead resolves the (target, beadOrFormula, sourceBead)
// triple for a sling from the three invocation shapes — --stdin, explicit 2-arg
// (target + bead), and 1-arg (bead only, target inferred). It consolidates the
// store-touching pre-core target resolution into one independently-testable unit
// (the 1-arg path via inferSling1ArgTarget). On failure it returns a non-empty
// (errCode, errMsg) pair for the caller's fail() path.
func resolveSlingTargetAndBead(cfg *config.City, cityPath string, args []string, fromStdin, isFormula bool, stdinTitle string) (target, beadOrFormula string, sourceBead existingSlingSourceBead, errCode, errMsg string) {
	switch {
	case fromStdin:
		return args[0], stdinTitle, sourceBead, "", ""
	case len(args) == 2:
		target, beadOrFormula = args[0], args[1]
		if !isFormula {
			var err error
			if sourceBead, err = probeExistingSlingSourceBead(cfg, cityPath, beadOrFormula); err != nil {
				return "", "", sourceBead, "source_bead_probe_failed", fmt.Sprintf("gc sling: %v", err)
			}
		}
		return target, beadOrFormula, sourceBead, "", ""
	default:
		// 1-arg: bead ID only — resolve the target from the rig's
		// default_sling_target(s), deterministically via the slingTargetIndex seam.
		beadOrFormula = args[0]
		target, sourceBead, errCode, errMsg = inferSling1ArgTarget(cfg, cityPath, beadOrFormula, isFormula)
		return target, beadOrFormula, sourceBead, errCode, errMsg
	}
}

// cmdSling is the CLI entry point for gc sling.
func cmdSling(args []string, isFormula, doNudge, force bool, title string, vars []string, merge string, noConvoy, owned, reassign bool, onFormula string, noFormula, fromStdin, dryRun bool, scopeKind, scopeRef string, stdout, stderr io.Writer) int {
	return cmdSlingWithJSON(args, isFormula, doNudge, force, title, vars, merge, noConvoy, owned, reassign, onFormula, noFormula, fromStdin, dryRun, scopeKind, scopeRef, false, stdout, stderr)
}

func cmdSlingWithJSON(args []string, isFormula, doNudge, force bool, title string, vars []string, merge string, noConvoy, owned, reassign bool, onFormula string, noFormula, fromStdin, dryRun bool, scopeKind, scopeRef string, jsonOutput bool, stdout, stderr io.Writer) int {
	humanStdout := stdout
	if jsonOutput {
		humanStdout = io.Discard
	}
	fail := func(code, message string) int {
		if jsonOutput {
			return writeJSONError(stdout, stderr, code, message, 1)
		}
		fmt.Fprintln(stderr, message) //nolint:errcheck // best-effort stderr
		return 1
	}
	// Remote city: forward the mutation over the control plane before any local
	// city/config/store work. A remote sling resolves everything server-side and
	// carries a request-bound X-GC-City-Write grant (gate G18); a remote error is
	// non-fallbackable (gate G1).
	// A "no city discoverable" error is deferred to the local path: resolveCity()
	// below re-resolves it and reports the same error, so local input validation
	// (e.g. --stdin empty input) surfaces first. Genuine resolution errors (a bad
	// --context, a remote client that fails to build) still fail immediately and
	// non-fallbackably (gate G1).
	remoteC, isRemote, remoteTgt, rerr := resolveWriteTarget()
	if rerr != nil && !isCityDiscoveryNotFound(rerr) {
		return fail("city_resolve_failed", fmt.Sprintf("gc sling: %v", rerr))
	}
	if isRemote {
		return cmdSlingRemote(remoteC, remoteTgt, args, isFormula, doNudge, force, title, vars, merge, noConvoy, owned, reassign, onFormula, noFormula, fromStdin, dryRun, scopeKind, scopeRef, jsonOutput, stdout, stderr)
	}
	// --stdin: read bead text from stdin early (before city resolution)
	// so errors are reported immediately. First line = title, rest = description.
	var stdinDescription, stdinTitle string
	if fromStdin {
		var errCode, errMsg string
		if stdinTitle, stdinDescription, errCode, errMsg = readSlingStdinBead(); errCode != "" {
			return fail(errCode, errMsg)
		}
	}

	cityPath, err := resolveCity()
	if err != nil {
		return fail("city_resolve_failed", fmt.Sprintf("gc sling: %v", err))
	}
	cfg, prov, err := loadSlingCityConfig(cityPath)
	if err != nil {
		return fail("config_load_failed", fmt.Sprintf("gc sling: %v", err))
	}
	emitLoadCityConfigWarnings(configWarnWriter(jsonOutput, stderr), prov)
	applyFeatureFlags(cfg)
	cityName := loadedCityName(cfg, cityPath)

	target, beadOrFormula, sourceBead, errCode, errMsg := resolveSlingTargetAndBead(cfg, cityPath, args, fromStdin, isFormula, stdinTitle)
	if errCode != "" {
		return fail(errCode, errMsg)
	}

	// Ensure rig paths are absolute before agent/rig context resolution.
	// Without this, currentRigContext can't match CWD against relative
	// rig paths, so bare agent names (e.g., "claude") don't resolve to
	// rig-scoped implicit agents (e.g., "hello-world/claude").
	resolveRigPaths(cityPath, cfg.Rigs)

	a, ok := resolveAgentIdentity(cfg, target, currentRigContext(cfg))
	if !ok {
		if jsonOutput {
			return writeJSONError(stdout, stderr, "target_resolve_failed", agentNotFoundMsg("gc sling", target, cfg), 1)
		}
		fmt.Fprintln(stderr, agentNotFoundMsg("gc sling", target, cfg)) //nolint:errcheck // best-effort stderr
		return 1
	}

	sp, err := newSessionProvider()
	if err != nil {
		return fail("session_provider_failed", fmt.Sprintf("gc sling: %v", err))
	}

	// A formula name is not a bead ID (#9561): with --formula no source bead
	// names the store, so the root's store follows the target agent instead
	// of a rig whose prefix happens to match the formula name.
	storeSource := beadOrFormula
	if isFormula {
		storeSource = ""
	}
	storeDir, store, errCode, errMsg := openSlingStore(cfg, cityPath, storeSource, sourceBead, a)
	if errCode != "" {
		return fail(errCode, errMsg)
	}
	if !isFormula && !fromStdin && !sourceBead.exists {
		refusal, probeErr := slingCoordinationBeadRefusal(cityPath, beadOrFormula, store)
		if probeErr != nil {
			return fail("source_bead_probe_failed", fmt.Sprintf("gc sling: %v", probeErr))
		}
		if refusal != nil {
			return fail("bead_not_slingable", fmt.Sprintf("gc sling: %v", refusal))
		}
	}
	storeRef := workflowStoreRefForDir(storeDir, cityPath, cityName, cfg)
	storeEnv, err := slingStoreEnvWithError(cfg, cityPath, storeDir)
	if err != nil {
		fmt.Fprintf(stderr, "gc sling: building store env: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	var inlineText bool
	beadOrFormula, inlineText, errCode, errMsg = applySlingInlineBead(cfg, beadOrFormula, isFormula, dryRun, sourceBead, store, storeRef, stdinDescription, humanStdout, stderr)
	if errCode != "" {
		return fail(errCode, errMsg)
	}

	opts := slingOpts{
		Target:        a,
		BeadOrFormula: beadOrFormula,
		IsFormula:     isFormula,
		OnFormula:     onFormula,
		NoFormula:     noFormula,
		Title:         title,
		Vars:          vars,
		Merge:         merge,
		NoConvoy:      noConvoy,
		Owned:         owned,
		Reassign:      reassign,
		Nudge:         doNudge,
		Force:         force,
		DryRun:        dryRun,
		InlineText:    inlineText,
		ScopeKind:     scopeKind,
		ScopeRef:      scopeRef,
	}
	runner := SlingRunner(shellSlingRunner)
	if len(storeEnv) > 0 {
		pinnedEnv := maps.Clone(storeEnv)
		runner = func(dir, command string, env map[string]string) (string, error) {
			merged := maps.Clone(pinnedEnv)
			for k, v := range env {
				merged[k] = v
			}
			return shellSlingRunner(dir, command, merged)
		}
	}
	sourceWorkflowScanWarnings := make(map[string]struct{})
	// openSourceWorkflowViews opens every candidate source-workflow store
	// through its authoritative provider. It tolerates a store that fails to
	// open: the views that opened come back, and each store that did not is
	// listed as a skip for its caller to judge.
	openSourceWorkflowViews := func() ([]convoyStoreView, []sourceWorkflowStoreSkip, error) {
		return openSourceWorkflowStoresWithProvider(cfg, cityPath, "", func(scopeRoot string) string {
			return authoritativeBeadsProviderForScope(scopeRoot, cityPath)
		}, func(dir string) (beads.Store, error) {
			return openAuthoritativeStoreAtForCity(dir, cityPath)
		})
	}
	var eventRecorder events.Recorder
	if !dryRun {
		eventRecorder = openCityRecorderAt(cityPath, stderr)
	}
	// The sling's scope stores: store as the work store, and the graph class
	// at that scope, the binding on a city that relocates it.
	cs := cliStores(cityPath, store)
	// Session beads live in the city's sessions store, never in a rig store.
	// That is the scope's sessions handle at city scope and on a city that
	// relocates the sessions class (the binding); a rig-scope sling on a city
	// that does not opens the city store to read them. A city store that does
	// not open leaves the sling reading sessions in its rig store, as it did
	// before, with a warning: the sling's own work is in the rig ledger.
	sessions := cs.Sessions()
	if _, relocated := cliStorageRoutes(cityPath).storeFor(coordclass.ClassSessions); !relocated && !samePath(storeDir, cityPath) { // residency:allow — asks only whether the sessions class is relocated, to decide whether the scope's handle already is the city's
		if cityStore, err := openCityStoreAtWithConfig(cityPath, cfg); err != nil {
			fmt.Fprintf(stderr, "warning: gc sling: opening the city store for session lookups: %v; reading sessions in the rig store\n", err) //nolint:errcheck // best-effort stderr
		} else if cityStore != nil {
			defer closeBeadStoreHandle(cityStore) //nolint:errcheck // best-effort
			sessions = cliStores(cityPath, cityStore).Sessions()
		}
	}
	deps := slingDeps{
		CityName:           cityName,
		CityPath:           cityPath,
		Cfg:                cfg,
		SP:                 sp,
		Runner:             runner,
		Store:              cs.Work(),
		GraphStore:         cs.Graph(),
		Sessions:           sessions,
		Events:             eventRecorder,
		ExecutionWorkStore: executionEmitStore(store, cityPath),
		StoreRef:           storeRef,
		SourceWorkflowStores: func() ([]sling.SourceWorkflowStore, error) {
			stores, skips, err := openSourceWorkflowViews()
			unscannedSkips, selectedRecovered := unscannedSourceWorkflowStoreSkips(cfg, cityPath, storeRef, skips)
			if err != nil && !selectedRecovered {
				return nil, err
			}
			if len(unscannedSkips) > 0 {
				// The sling callback cannot push into SlingResult from
				// this depth, but stderr is the only channel operators
				// look at; silence here means singleton coverage can
				// degrade without any breadcrumb.
				fmt.Fprintln(stderr, "warning:", formatSourceWorkflowStoreSkips(unscannedSkips)) //nolint:errcheck
			}
			return sourceWorkflowStoresFromViews(cfg, cityPath, cityName, stores)
		},
		SourceWorkflowStoreScanWarning: func(storeRef string, scanErr error) {
			key := strings.TrimSpace(storeRef)
			if _, warned := sourceWorkflowScanWarnings[key]; warned {
				return
			}
			sourceWorkflowScanWarnings[key] = struct{}{}
			fmt.Fprintln(stderr, "warning:", formatSourceWorkflowStoreSkips([]sourceWorkflowStoreSkip{{ //nolint:errcheck
				path: storeRef,
				err:  scanErr,
			}}))
		},
	}

	inheritSlingInitiator(&opts, slingClaimStoresFor(cfg, cityPath, cityName, openSourceWorkflowViews), os.Getenv, stderr)
	nudge := func(a *config.Agent, beadID string, stdout, stderr io.Writer) {
		doSlingNudge(a, cityName, cityPath, cfg, sp, store, beadID, stdout, stderr)
	}
	return doSlingBatchWithJSON(opts, deps, deps.Store, nudge, jsonOutput, humanStdout, stdout, stderr)
}

func loadSlingCityConfig(cityPath string) (*config.City, *config.Provenance, error) {
	return loadCityConfigWithBuiltinPacks(cityPath, extraConfigFiles...)
}

func slingStoreEnvWithError(cfg *config.City, cityPath, storeDir string) (map[string]string, error) {
	storeEnv := map[string]string{}
	switch provider := authoritativeBeadsProviderForScope(storeDir, cityPath); {
	case provider == "file":
		// Built-in routing now goes through beads.Store; custom queries own any
		// provider-specific shell environment when they opt out of that path.
	case strings.HasPrefix(provider, "exec:"):
		// Explicit custom sling_query commands own their env for exec providers.
	default:
		var err error
		if !samePath(storeDir, cityPath) {
			storeEnv, err = bdRuntimeEnvForRigWithError(cityPath, cfg, storeDir)
			if err != nil {
				return nil, err
			}
		} else {
			storeEnv, err = bdRuntimeEnvWithError(cityPath)
			if err != nil {
				return nil, err
			}
		}
	}
	return storeEnv, nil
}

// findRigByPrefix returns the rig whose effective prefix matches (case-insensitive).
func findRigByPrefix(cfg *config.City, prefix string) (config.Rig, bool) {
	return sling.FindRigByPrefix(cfg, prefix)
}

// beadPrefix returns the rig prefix for beadID, preferring the longest
// configured prefix when cfg is non-nil. Pass cfg whenever the caller
// needs hyphenated rig prefixes (e.g. "agent-diagnostics-hnn") to
// resolve correctly; otherwise sling.BeadPrefix uses a config-free
// last-hyphen heuristic with prose fallback.
func beadPrefix(cfg *config.City, beadID string) string {
	return sling.BeadPrefixForCity(cfg, beadID)
}

func rigDirForBead(cfg *config.City, beadID string) string {
	return sling.RigDirForBead(cfg, beadID)
}

func rigDirForAgent(cfg *config.City, a config.Agent) string {
	return sling.RigDirForAgent(cfg, a)
}

func slingDirForBead(cfg *config.City, cityPath, beadID string) string {
	if dir := rigDirForBead(cfg, beadID); dir != "" {
		return resolveStoreScopeRoot(cityPath, dir)
	}
	return resolveStoreScopeRoot(cityPath, cityPath)
}

func resolveSlingStoreRoot(cfg *config.City, cityPath, beadOrFormula string, a config.Agent) string {
	storeDir := resolveStoreScopeRoot(cityPath, cityPath)
	if cfg == nil {
		return storeDir
	}
	// Unbound rigs (declared in city.toml but missing a .gc/site.toml
	// binding) have an empty rig.Path; falling through to
	// resolveStoreScopeRoot would silently alias them to the city
	// scope. Skip them so sling falls back to the agent's rig_dir or
	// the city store instead of operating on the wrong store.
	if bp := beadPrefix(cfg, beadOrFormula); bp != "" && !looksLikeInlineText(cfg, beadOrFormula) {
		if sling.IsHQPrefix(cfg, bp) {
			return storeDir
		}
		if rig, found := findRigByPrefix(cfg, bp); found && strings.TrimSpace(rig.Path) != "" {
			return resolveStoreScopeRoot(cityPath, rig.Path)
		}
	}
	if rd := rigDirForAgent(cfg, a); rd != "" {
		return resolveStoreScopeRoot(cityPath, rd)
	}
	return storeDir
}

func openSlingStoreForSource(cfg *config.City, cityPath, beadOrFormula string, a config.Agent) (string, beads.Store, error) {
	storeDir := resolveSlingStoreRoot(cfg, cityPath, beadOrFormula, a)
	store, err := openAuthoritativeStoreAtForCity(storeDir, cityPath)
	if err != nil {
		return "", nil, fmt.Errorf("opening store %s: %w", storeDir, err)
	}
	return storeDir, store, nil
}

type existingSlingSourceBead struct {
	exists   bool
	checked  bool
	storeDir string
	prefix   string
	// inBinding reports that the bead lives in the city binding rather than
	// in the store its prefix names: residence, not scope (design S4 §2.3).
	// storeDir is still the prefix's scope directory.
	inBinding bool
}

// slingResidenceBinding is the city binding a split city serves the graph
// class from, or nil on a city that relocates nothing (or refuses its
// binding). The handle is the process's shared routes store: it is never
// closed here.
func slingResidenceBinding(cityPath string) beads.Store {
	binding, relocated := graphClassBinding(cliStorageRoutes(cityPath)) // residency:allow — S4 sling residence: the by-id probe asks the binding first, as planByID does
	if !relocated || binding == nil {
		return nil
	}
	if _, refused := binding.(refusedClassStore); refused {
		return nil
	}
	return binding
}

func probeExistingSlingSourceBead(cfg *config.City, cityPath, beadID string) (existingSlingSourceBead, error) {
	storeDir, prefix, ok := slingSourceStoreRootForCandidate(cfg, cityPath, beadID)
	if !ok {
		return existingSlingSourceBead{}, nil
	}
	// Residence first on a split city: the binding answers before the scope
	// store, so a twin resolves to the binding row (planByID ModeFirstOwner).
	//
	// A binding that cannot be read is not a miss, but it must not fail a
	// sling of work the scope store holds either: the scope store is asked
	// next, and the binding's failure is reported only when that store does
	// not hold the bead, so the miss cannot be taken for absence.
	var bindingErr error
	if binding := slingResidenceBinding(cityPath); binding != nil {
		inBinding, err := sling.ProbeBeadInStore(binding, beadID)
		switch {
		case err != nil:
			bindingErr = fmt.Errorf("checking bead candidate %q in the city binding: %w", beadID, err)
		case inBinding:
			return existingSlingSourceBead{exists: true, checked: true, storeDir: storeDir, prefix: prefix, inBinding: true}, nil
		}
	}
	store, err := openAuthoritativeStoreAtForCity(storeDir, cityPath)
	if err != nil {
		return existingSlingSourceBead{}, errors.Join(fmt.Errorf("opening store %s: %w", storeDir, err), bindingErr)
	}
	exists, err := sling.ProbeBeadInStore(store, beadID)
	if err != nil {
		return existingSlingSourceBead{}, errors.Join(fmt.Errorf("checking bead candidate %q: %w", beadID, err), bindingErr)
	}
	if !exists {
		if bindingErr != nil {
			return existingSlingSourceBead{}, fmt.Errorf("%w; %s does not hold it either, so whether it exists is unknown until the binding can be read", bindingErr, storeDir)
		}
		return existingSlingSourceBead{checked: true, storeDir: storeDir, prefix: prefix}, nil
	}
	return existingSlingSourceBead{exists: true, checked: true, storeDir: storeDir, prefix: prefix}, nil
}

func slingSourceStoreRootForCandidate(cfg *config.City, cityPath, beadID string) (string, string, bool) {
	if cfg == nil || !isBeadIDCandidate(beadID) {
		return "", "", false
	}
	bp := sling.BeadPrefixForCity(cfg, beadID)
	if bp == "" {
		return "", "", false
	}
	if sling.IsHQPrefix(cfg, bp) {
		return resolveStoreScopeRoot(cityPath, cityPath), bp, true
	}
	rig, found := findRigByPrefix(cfg, bp)
	if !found || strings.TrimSpace(rig.Path) == "" {
		return "", "", false
	}
	return resolveStoreScopeRoot(cityPath, rig.Path), bp, true
}

func canInferSlingDefaultTargetFromBead(cfg *config.City, beadOrFormula string) bool {
	return looksLikeBeadID(beadOrFormula) || looksLikeConfiguredBeadID(cfg, beadOrFormula)
}

// populateSlingDepsCallbacks fills in the interface fields on SlingDeps and
// resolves the caller's identity and config template from the session
// environment (empty when unset, which matches no gc.routed_to).
// stderr receives the direct-session resolver's report of a named session it
// materialized for the reconciler to start (cliDirectSessionResolver), and the
// work_query probe's template diagnostics (cliWorkQueryProbe).
func populateSlingDepsCallbacks(deps *slingDeps, stderr io.Writer) {
	deps.CallerIdentity = defaultSessionDisplayIdentity()
	deps.CallerTemplate = strings.TrimSpace(os.Getenv("GC_TEMPLATE"))
	deps.Resolver = cliAgentResolver{}
	deps.Branches = cliBranchResolver{}
	deps.Notify = &cliNotifier{}
	deps.DirectSessionResolver = cliDirectSessionResolver(stderr)
	deps.Router = cliBeadRouter{deps: deps}
	deps.WorkQueryProbe = cliWorkQueryProbe(deps.CityPath, deps.CityName, deps.StoreRef, deps.Cfg, stderr)
}

// cliWorkQueryProbe implements sling.SlingDeps.WorkQueryProbe the way `gc hook`
// polls an explicit target: the same query, env, dir and timeout resolution
// (hookStoreQueryEnv + shellWorkQueryWithEnv), run across the store legs the
// hook selects (workQueryProbeStores + bestStoreWithWork), so the probe answers
// with the output a hook poll for that agent would act on. It departs from the
// hook in two cases that leave a no-work answer unproven, and returns an error
// for each: a leg that could not be built or read (missingHookStoreLeg,
// probeWorkQueryStores), and a bead in storeRef, the routed bead's store, when
// that is a suspended rig the target's fan-out skips (suspendedBeadRigError).
func cliWorkQueryProbe(cityPath, cityName, storeRef string, cfg *config.City, stderr io.Writer) func(a config.Agent) (string, error) {
	return func(a config.Agent) (string, error) {
		if err := suspendedBeadRigError(cityPath, storeRef, cfg, &a); err != nil {
			return "", err
		}
		topo := cityQueryTopology(cityPath, cfg)
		workQuery := a.EffectiveWorkQueryFor(topo)
		workQuery = expandAgentCommandTemplate(cityPath, cityName, &a, cfg.Rigs, "work_query", workQuery, stderr)
		workDir := agentCommandDir(cityPath, &a, cfg.Rigs)
		overrides, err := hookStoreQueryEnv(cityPath, cfg, &a)
		if err != nil {
			return "", err
		}
		resolvedAgentName := a.QualifiedName()
		overrides["GC_AGENT"] = resolvedAgentName
		overrides["GC_ALIAS"] = resolvedAgentName
		overrides["GC_SESSION_NAME"] = cliSessionName(cityPath, cityName, resolvedAgentName, cfg.Workspace.SessionTemplate)
		overrides["GC_SESSION_ID"] = ""
		overrides["GC_SESSION_ORIGIN"] = ""
		overrides["GC_TEMPLATE"] = ""
		queryEnv := mergeRuntimeEnv(os.Environ(), overrides)
		singleStore := singleStoreHookWorkQuery(cityPath, cityName, cfg, &a, topo, stderr)
		stores, err := workQueryProbeStores(cityPath, cfg, &a, workQuery, singleStore, workDir, queryEnv, overrides)
		if err != nil {
			return "", err
		}
		return probeWorkQueryStores(workQuery, stores, shellWorkQueryWithEnv)
	}
}

// suspendedBeadRigError returns an error when storeRef names a suspended rig and
// a is city-scoped: the hook fan-out skips that rig until it resumes, so no
// query answer can say whether the bead is visible. A rig-scoped agent's fan-out
// keeps its own rig, so it is never affected.
func suspendedBeadRigError(cityPath, storeRef string, cfg *config.City, a *config.Agent) error {
	rig, ok := strings.CutPrefix(storeRef, "rig:")
	if !ok || rig == "" || !agentIsCrossStoreEligible(a) {
		return nil
	}
	st, err := loadSuspensionState(fsys.OSFS{}, cityPath)
	if err != nil {
		return fmt.Errorf("loading suspension state: %w", err)
	}
	if buildEffectiveSuspendedRigNames(cfg, st)[rig] {
		return fmt.Errorf("rig %s is suspended; its work is served after gc rig resume %s", rig, rig)
	}
	return nil
}

// workQueryProbeStores selects the store legs `gc hook` would query for a: the
// primary entry alone when the federated query already covers the city
// (hookStoresScopeToPrimary), else the whole fan-out. The hook skips a leg it
// cannot build and polls again; the probe answers once, so a fan-out missing a
// leg is an error.
func workQueryProbeStores(cityPath string, cfg *config.City, a *config.Agent, workQuery, singleStoreQuery, workDir string, queryEnv []string, overrides map[string]string) ([]hookStore, error) {
	agentName := a.QualifiedName()
	if hookStoresScopeToPrimary(workQuery, singleStoreQuery) {
		return []hookStore{hookWorkQueryPrimaryStore(cityPath, cfg, a, agentName, workDir, queryEnv, overrides)}, nil
	}
	st, err := loadSuspensionState(fsys.OSFS{}, cityPath)
	if err != nil {
		return nil, fmt.Errorf("loading suspension state: %w", err)
	}
	suspendedRigs := buildEffectiveSuspendedRigNames(cfg, st)
	stores := hookWorkQueryStores(cityPath, cfg, a, agentName, workDir, queryEnv, overrides, suspendedRigs)
	if leg := missingHookStoreLeg(stores, cityPath, cfg, a, suspendedRigs); leg != "" {
		return nil, fmt.Errorf("work_query fan-out incomplete: %s leg not built", leg)
	}
	return stores, nil
}

// missingHookStoreLeg names the first leg hookWorkQueryStores should have built
// for a but did not ("rig <name>" or "city"), or "" when the fan-out is
// complete. It expects the legs hookWorkQueryStoreFanOut enumerates: every
// serving rig that has a store for a city-scoped agent, and the agent's own rig
// plus the city for a rig-scoped one.
func missingHookStoreLeg(stores []hookStore, cityPath string, cfg *config.City, a *config.Agent, suspendedRigs map[string]bool) string {
	built := func(rig string) bool {
		return slices.ContainsFunc(stores, func(st hookStore) bool { return st.rig == rig })
	}
	if !agentIsCrossStoreEligible(a) {
		rig := rigScopedHookRig(cfg, a.QualifiedName())
		switch {
		case rig == "":
			return ""
		case !built(rig):
			return "rig " + rig
		case !slices.ContainsFunc(stores, func(st hookStore) bool { return strings.HasPrefix(st.storeRef, "city:") }):
			return "city"
		}
		return ""
	}
	for i := range cfg.Rigs {
		name := strings.TrimSpace(cfg.Rigs[i].Name)
		if name == "" || suspendedRigs[cfg.Rigs[i].Name] || rigScopeProvablyStoreless(cityPath, cfg, cfg.Rigs[i].Name) {
			continue
		}
		if !built(name) {
			return "rig " + name
		}
	}
	return ""
}

// probeWorkQueryStores runs the probe's query across the federated legs with
// bestStoreWithWork, which skips a failed secondary leg so one flaky store
// cannot wedge the hook; the hook polls again. The probe answers once, so a
// no-work answer is unproven while any leg failed: the leg errors replace it,
// and sling records them rather than failing on them.
func probeWorkQueryStores(command string, stores []hookStore, run hookStoreRunner) (string, error) {
	if len(stores) == 0 {
		return "", errors.New("work_query probe: no store to query")
	}
	var legErrs []error
	recordLegErrors := func(query, dir string, env []string) (string, error) {
		out, err := run(query, dir, env)
		if err != nil {
			legErrs = append(legErrs, fmt.Errorf("store %s: %w", dir, err))
		}
		return out, err
	}
	out, _, err := bestStoreWithWork(command, stores, stores[0], recordLegErrors)
	if len(legErrs) > 0 && !workQueryHasReadyWork(strings.TrimSpace(out)) {
		return out, errors.Join(legErrs...)
	}
	return out, err
}

// cliDirectSessionResolver returns the resolver that binds a direct graph
// assignee naming a configured named session to that session's row,
// materializing the row when it has none. stderr receives the materializer's
// report of a start it left to the reconciler; nil discards it, for graph
// routing that has no caller's stderr to report to.
func cliDirectSessionResolver(stderr io.Writer) graphroute.DirectSessionResolver {
	return func(store beads.SessionStore, cityName, cityPath string, cfg *config.City, target, rigContext string) (string, bool, error) {
		if cfg == nil {
			return "", false, nil
		}
		target = strings.TrimSpace(target)
		if target == "" {
			return "", false, nil
		}
		if cityName == "" {
			cityName = config.EffectiveCityName(cfg, filepath.Base(cityPath))
		}
		spec, ok, err := resolveNamedSessionSpecForConfigTarget(cfg, cityName, target, rigContext)
		if err != nil {
			return "", false, err
		}
		if !ok {
			return "", false, nil
		}
		// A named session bead is session class. The caller's store is whatever
		// scope the sling or drain runs in (a rig work store, for a rig scope), so
		// on a split city resolve and materialize through the sessions binding
		// instead: through the scope store the canonical bead is invisible and a
		// duplicate is minted where nothing reads it (write-audit B6).
		// store.Store: the caller's raw scope store, as this resolver has always
		// taken it; graphroute hands it over as a sessions handle (typed-store
		// T5a), and the resolution below still takes the raw store (T9e).
		id, err := resolveSessionIDMaterializingNamed(cityPath, cfg, cliRelocatedSessionStore(store.Store, cfg, cityPath), spec.Identity, stderr)
		if err != nil {
			return "", false, err
		}
		return id, true, nil
	}
}

// cliAgentResolver implements sling.AgentResolver using the CLI's
// 3-step resolution with ambient rig context.
type cliAgentResolver struct{}

func (cliAgentResolver) ResolveAgent(cfg *config.City, name, rigContext string) (config.Agent, bool) {
	return resolveAgentIdentity(cfg, name, rigContext)
}

// cliBranchResolver implements sling.BranchResolver using git.
type cliBranchResolver struct{}

func (cliBranchResolver) DefaultBranch(dir string) string {
	return defaultBranchFor(dir)
}

func (cliBranchResolver) BaseRefMissing(dir, ref string) bool {
	if dir == "" {
		return false
	}
	return git.New(dir).BaseRefMissing(ref)
}

// cliNotifier implements sling.Notifier using IPC.
type cliNotifier struct{}

func (cliNotifier) PokeController(cityPath string) {
	_ = slingPokeController(cityPath)
}

func (cliNotifier) PokeControlDispatch(cityPath string) {
	_ = slingPokeControlDispatcher(cityPath)
}

type cliBeadRouter struct {
	deps *slingDeps
}

func (r cliBeadRouter) Route(_ context.Context, req sling.RouteRequest) error {
	if r.deps == nil {
		return fmt.Errorf("sling router: missing dependencies")
	}
	if r.deps.Cfg != nil {
		if agentCfg, ok := findAgentByQualified(r.deps.Cfg, req.Target); ok && isCustomSlingQuery(agentCfg) {
			if r.deps.Runner == nil {
				return fmt.Errorf("custom sling_query requires a runner")
			}
			if err := sling.CheckSlingQueryBeadID(req.BeadID); err != nil {
				return err
			}
			slingCmd, _ := sling.BuildSlingCommandForAgent("sling_query", agentCfg.EffectiveSlingQuery(), req.BeadID, r.deps.CityPath, r.deps.CityName, agentCfg, r.deps.Cfg.Rigs)
			out, err := r.deps.Runner(req.WorkDir, slingCmd, req.Env)
			if err != nil {
				if trimmed := strings.TrimSpace(out); trimmed != "" {
					return fmt.Errorf("%w\n%s", err, trimmed)
				}
				return err
			}
			return nil
		}
	}
	// The core names the store that holds the bead when it is not the work
	// store (a --formula wisp root lives in the graph binding, #6054).
	var store beads.Writer
	switch {
	case !req.Store.Absent():
		store = req.Store
	case r.deps.Store != (beads.WorkStore{}):
		store = r.deps.Store
	default:
		return fmt.Errorf("built-in sling routing requires a store")
	}
	routedTo := req.Target
	if r.deps.Cfg != nil {
		routedTo = agentutil.NormalizePoolRouteTarget(r.deps.Cfg, req.Target)
	}
	if err := store.SetMetadata(req.BeadID, beadmeta.RoutedToMetadataKey, routedTo); err != nil {
		return fmt.Errorf("setting gc.routed_to on %s: %w", req.BeadID, err)
	}
	// Record WHEN the handoff happened so the reconciler can distinguish a
	// just-slung bead (whose source session may still be mid-turn on it) from one
	// the source has had time to finish with — the sr-wz8.3 route-away settle
	// window in releaseOrphanedPoolAssignments. Stamped after routed_to so a
	// failure here cannot leave a routed_at newer than the route it describes;
	// best-effort by design, since an absent stamp reads as "settled" and simply
	// restores the pre-window behavior rather than stalling the handoff.
	if err := store.SetMetadata(req.BeadID, beadmeta.RoutedAtMetadataKey, beadmeta.FormatRoutedAt(routeAwaySettleNow())); err != nil {
		log.Printf("gc sling: setting %s on %s: %v (route stands; settle window will read as elapsed)", beadmeta.RoutedAtMetadataKey, req.BeadID, err)
	}
	return nil
}

// printSlingWarnings prints only warnings from a SlingResult to stderr.
// Called before error handling so warnings are visible even on failure.
func printSlingWarnings(result sling.SlingResult, stderr io.Writer) {
	if result.CitySuspended {
		fmt.Fprintln(stderr, "warning: city is suspended — bead routed but no worker will spawn until 'gc resume'") //nolint:errcheck
	}
	if result.AgentSuspended {
		fmt.Fprintf(stderr, "warning: agent %q is suspended — bead routed but may not be picked up\n", result.Target) //nolint:errcheck
	}
	if result.SuspendedRig != "" {
		fmt.Fprintf(stderr, "warning: rig %q is suspended — bead routed but no worker will spawn until 'gc rig resume %s'\n", result.SuspendedRig, result.SuspendedRig) //nolint:errcheck
	}
	if result.PoolEmpty {
		fmt.Fprintf(stderr, "warning: session config %q has max_active_sessions=0 — bead routed but no sessions can claim it\n", result.Target) //nolint:errcheck
	}
	for _, w := range result.BeadWarnings {
		fmt.Fprintln(stderr, w) //nolint:errcheck
	}
	for _, d := range result.Deprecations {
		fmt.Fprintf(stderr, "warning: %s\n", d) //nolint:errcheck
	}
	for _, id := range result.AutoBurned {
		fmt.Fprintf(stderr, "Auto-burned stale molecule %s\n", id) //nolint:errcheck
	}
	for _, e := range result.MetadataErrors {
		fmt.Fprintf(stderr, "gc sling: %s\n", e) //nolint:errcheck
	}
}

// printSlingResult formats a SlingResult for CLI display.
// Warnings go to stderr, messages go to stdout -- matching original behavior.
func printSlingResult(result sling.SlingResult, stdout, _ io.Writer) {
	// Skip display messages for idempotent/dry-run (handled separately).
	if result.Idempotent {
		fmt.Fprintf(stdout, "Bead %s already routed to %s — skipping (idempotent)\n", result.BeadID, result.Target) //nolint:errcheck
		return
	}
	if result.DryRun {
		return // dry-run display handled by dryRunSingle/dryRunBatch
	}

	// Messages (stdout).
	if result.ConvoyID != "" {
		fmt.Fprintf(stdout, "Auto-convoy %s\n", result.ConvoyID) //nolint:errcheck
	}
	if result.WispRootID != "" && result.WorkflowID == "" {
		if result.FormulaName != "" {
			fmt.Fprintf(stdout, "Attached wisp %s (formula %q) to %s\n", result.WispRootID, result.FormulaName, result.BeadID) //nolint:errcheck
		} else {
			fmt.Fprintf(stdout, "Attached wisp %s to %s\n", result.WispRootID, result.BeadID) //nolint:errcheck
		}
	}
	if result.WorkflowID != "" {
		switch result.Method {
		case "on-formula", "default-on-formula":
			fmt.Fprintf(stdout, "Attached workflow %s (formula %q) to %s\n", result.WorkflowID, result.FormulaName, result.BeadID) //nolint:errcheck
		default:
			fmt.Fprintf(stdout, "Started workflow %s (formula %q) → %s\n", result.WorkflowID, result.FormulaName, result.Target) //nolint:errcheck
		}
		return
	}

	// Standard sling confirmation.
	switch result.Method {
	case "formula":
		fmt.Fprintf(stdout, "Slung formula %q (wisp root %s) → %s\n", result.FormulaName, result.BeadID, result.Target) //nolint:errcheck
	case "on-formula":
		fmt.Fprintf(stdout, "Slung %s (with formula %q) → %s\n", result.BeadID, result.FormulaName, result.Target) //nolint:errcheck
	case "default-on-formula":
		fmt.Fprintf(stdout, "Slung %s (with default formula %q) → %s\n", result.BeadID, result.FormulaName, result.Target) //nolint:errcheck
	default:
		fmt.Fprintf(stdout, "Slung %s → %s\n", result.BeadID, result.Target) //nolint:errcheck
	}
}

// printBatchSlingResult formats a batch SlingResult for CLI display.
func printBatchSlingResult(result sling.SlingResult, stdout, stderr io.Writer) {
	// Warnings.
	for _, w := range result.BeadWarnings {
		fmt.Fprintln(stderr, w) //nolint:errcheck
	}
	for _, d := range result.Deprecations {
		fmt.Fprintf(stderr, "warning: %s\n", d) //nolint:errcheck
	}
	for _, id := range result.AutoBurned {
		fmt.Fprintf(stderr, "Auto-burned stale molecule %s\n", id) //nolint:errcheck
	}
	for _, e := range result.MetadataErrors {
		fmt.Fprintf(stderr, "gc sling: %s\n", e) //nolint:errcheck
	}

	if result.DryRun {
		return
	}

	// Container expansion header.
	ctype := result.ContainerType
	if ctype == "" {
		ctype = "container"
	}
	fmt.Fprintf(stdout, "Expanding %s %s (%d children, %d open)\n", ctype, result.BeadID, result.Total, result.Total-result.Skipped) //nolint:errcheck

	// Per-child results.
	for _, child := range result.Children {
		switch {
		case child.Skipped:
			if child.Status != "" {
				fmt.Fprintf(stdout, "  Skipped %s (status: %s)\n", child.BeadID, child.Status) //nolint:errcheck
			} else {
				fmt.Fprintf(stdout, "  Skipped %s — already routed to %s\n", child.BeadID, result.Target) //nolint:errcheck
			}
		case child.Failed:
			fmt.Fprintf(stderr, "  Failed %s: %s\n", child.BeadID, child.FailReason) //nolint:errcheck
		case child.Routed:
			switch {
			case child.WorkflowID != "":
				fmt.Fprintf(stdout, "  Attached workflow %s (formula %q) to %s\n", child.WorkflowID, child.FormulaName, child.BeadID) //nolint:errcheck
			case child.WispRootID != "":
				label := "formula"
				if result.Method == "batch-default-on" {
					label = "default formula"
				}
				fmt.Fprintf(stdout, "  Attached wisp %s (%s %q) → %s\n", child.WispRootID, label, child.FormulaName, child.BeadID) //nolint:errcheck
			}
			if child.WorkflowID == "" {
				fmt.Fprintf(stdout, "  Slung %s → %s\n", child.BeadID, result.Target) //nolint:errcheck
			}
		}
	}

	// Summary.
	summary := fmt.Sprintf("Slung %d/%d children of %s → %s", result.Routed, result.Total, result.BeadID, result.Target)
	if result.IdempotentCt > 0 {
		summary += fmt.Sprintf(" (%d already routed)", result.IdempotentCt)
	}
	fmt.Fprintln(stdout, summary) //nolint:errcheck
}

// doSling creates a Sling instance and dispatches to the right intent method.
func doSling(opts slingOpts, deps slingDeps, querier BeadQuerier, stdout, stderr io.Writer) int {
	populateSlingDepsCallbacks(&deps, stderr)
	sl, newErr := sling.New(deps)
	if newErr != nil {
		fmt.Fprintln(stderr, newErr) //nolint:errcheck
		return 1
	}
	_ = context.Background() // ctx available for future intent API use

	// Validate scope requires a formula.
	if opts.ScopeKind != "" && !opts.IsFormula && opts.OnFormula == "" &&
		(opts.NoFormula || opts.Target.EffectiveDefaultSlingFormula() == "") {
		fmt.Fprintln(stderr, "--scope-kind/--scope-ref require a formula-backed workflow launch") //nolint:errcheck
		return 1
	}

	// Use the legacy DoSling when a custom querier is provided (tests).
	// The intent API uses deps.Store as the querier; tests may inject
	// a different querier with pre-seeded beads.
	_ = sl // Sling instance available for future direct use
	result, err := sling.DoSling(opts, deps, querier)
	// Always print warnings (suspended, pool-empty, bead warnings)
	// even when the operation fails -- they provide context for the error.
	printSlingWarnings(result, stderr)
	if err != nil {
		var conflictErr *sourceworkflow.ConflictError
		if errors.As(err, &conflictErr) {
			printSourceWorkflowConflict(stderr, conflictErr, deps.StoreRef)
			return 3
		}
		var missingBeadErr *sling.MissingBeadError
		if errors.As(err, &missingBeadErr) {
			printMissingBeadError(stderr, missingBeadErr, missingBeadForceApplies(opts))
			return 1
		}
		fmt.Fprintln(stderr, err) //nolint:errcheck
		return 1
	}
	printSlingResult(result, stdout, stderr)
	// Dry-run: display the CLI preview using the domain result.
	if result.DryRun {
		return dryRunSingle(opts, deps, querier, stdout, stderr)
	}
	if result.NudgeAgent != nil {
		doSlingNudge(result.NudgeAgent, deps.CityName, deps.CityPath, deps.Cfg, deps.SP, deps.Store, result.BeadID, stdout, stderr)
	}
	return 0
}

// doSlingBatch creates a Sling instance and dispatches batch or single.
func doSlingBatch(opts slingOpts, deps slingDeps, querier BeadChildQuerier, stdout, stderr io.Writer) int {
	return doSlingBatchWithJSON(opts, deps, querier, depsSlingNudge(deps), false, stdout, stdout, stderr)
}

// slingNudge nudges the agent a sling routed beadID to (doSlingNudge).
type slingNudge func(a *config.Agent, beadID string, stdout, stderr io.Writer)

// depsSlingNudge is the slingNudge over deps' own work store. `gc sling`
// nudges over the raw scope store it opened instead: the nudge's session
// lookups go through cliSessionStore, whose emission wrap reads the store's
// own type, which a class handle over it hides.
func depsSlingNudge(deps slingDeps) slingNudge {
	return func(a *config.Agent, beadID string, stdout, stderr io.Writer) {
		doSlingNudge(a, deps.CityName, deps.CityPath, deps.Cfg, deps.SP, deps.Store, beadID, stdout, stderr)
	}
}

func doSlingBatchWithJSON(opts slingOpts, deps slingDeps, querier BeadChildQuerier, nudge slingNudge, jsonOutput bool, humanStdout, jsonStdout, stderr io.Writer) int {
	populateSlingDepsCallbacks(&deps, stderr)
	sl, newErr := sling.New(deps)
	if newErr != nil {
		fmt.Fprintln(stderr, newErr) //nolint:errcheck
		return 1
	}
	// The same entry point POST /sling uses, so the two cannot drift.
	result, err := sl.Dispatch(context.Background(), opts, querier)
	// Print warnings before error check so they're visible on failure.
	printSlingWarnings(result, stderr)
	// Always print results when we have children (partial failures
	// should still show per-child status).
	if !jsonOutput {
		if len(result.Children) > 0 {
			printBatchSlingResult(result, humanStdout, stderr)
		} else if err == nil {
			printSlingResult(result, humanStdout, stderr)
		}
	}
	if err != nil {
		// Batch can surface multiple typed conflicts (one per conflicted
		// child) via errors.Join. Walking the tree renders a cleanup
		// hint per affected source bead so a user with N conflicting
		// children sees N cleanup commands instead of a single hint
		// misattributed to the first child.
		if printed := printSourceWorkflowConflicts(stderr, err, deps.StoreRef); printed > 0 {
			return 3
		}
		var missingBeadErr *sling.MissingBeadError
		if errors.As(err, &missingBeadErr) {
			printMissingBeadError(stderr, missingBeadErr, missingBeadForceApplies(opts))
			return 1
		}
		// In batch mode, per-child FailReasons have already been rendered
		// by printBatchSlingResult above. The error returned from
		// DoSlingBatch is an errors.Join of a "N/M children failed"
		// summary plus each child's typed error (kept for errors.As),
		// so printing it verbatim duplicates every child line. Summarize
		// instead when we have per-child detail.
		if len(result.Children) > 0 {
			fmt.Fprintf(stderr, "%d/%d children failed\n", result.Failed, result.Failed+result.Routed+result.IdempotentCt+result.NotOpenCt) //nolint:errcheck
		} else {
			fmt.Fprintln(stderr, err) //nolint:errcheck
		}
		return 1
	}
	if result.DryRun {
		if jsonOutput {
			return writeSlingJSONResult(result, "", jsonStdout, stderr)
		}
		// For batch dry-run, look up the container bead for display.
		// DoSling sets ContainerType on the result only when it actually
		// went down the batch path (i.e. the bead is a container type
		// like convoy). For leaf tasks it returns the single-bead result
		// with ContainerType unset — so the dry-run preview must use
		// dryRunSingle, otherwise it renders the misleading "container
		// with zero children" output even though the real run would
		// route the bead itself.
		if result.ContainerType != "" && querier != nil {
			if b, getErr := querier.Get(opts.BeadOrFormula); getErr == nil {
				children, _ := dryRunBatchChildren(querier, b.ID)
				var open []beads.Bead
				for _, c := range children {
					if c.Status == "open" {
						open = append(open, c)
					}
				}
				return dryRunBatch(opts, deps, humanStdout, stderr, b, children, open, querier)
			}
		}
		return dryRunSingle(opts, deps, querier, humanStdout, stderr)
	}
	if result.NudgeAgent != nil {
		nudge(result.NudgeAgent, result.BeadID, humanStdout, stderr)
	}
	// Success only (never dry-run or error): surface a dashboard deep link
	// when one resolves. Resolution failure degrades silently to no link.
	dashboardURL, dashboardRunsList := slingDashboardURLHook(deps.CityPath, result)
	if jsonOutput {
		return writeSlingJSONResult(result, dashboardURL, jsonStdout, stderr)
	}
	if dashboardURL != "" {
		// Runs-list landings lag the dashboard's cache-reconcile cycle by
		// up to a couple of minutes, so set that expectation inline;
		// run-detail links render immediately and stay bare.
		suffix := ""
		if dashboardRunsList {
			suffix = " (new work can take a minute or two to appear)"
		}
		fmt.Fprintf(humanStdout, "Dashboard: %s%s\n", dashboardURL, suffix) //nolint:errcheck // best-effort stdout
	}
	return 0
}

func dryRunBatchChildren(querier BeadChildQuerier, containerID string) ([]beads.Bead, error) {
	if store, ok := querier.(beads.Store); ok {
		return convoycore.MembersIn(convoycore.MemberClasses{Convoy: beads.WorkStore{Store: store}}, containerID, true)
	}
	return querier.List(beads.ListQuery{
		ParentID: containerID, IncludeClosed: true, Sort: beads.SortCreatedAsc,
	})
}

type slingJSONResult struct {
	SchemaVersion string                 `json:"schema_version"`
	Success       bool                   `json:"success"`
	Target        string                 `json:"target"`
	Method        string                 `json:"method,omitempty"`
	BeadID        string                 `json:"bead_id,omitempty"`
	Formula       string                 `json:"formula,omitempty"`
	MoleculeID    string                 `json:"molecule_id,omitempty"`
	WorkflowID    string                 `json:"workflow_id,omitempty"`
	ConvoyID      string                 `json:"convoy_id,omitempty"`
	Routed        bool                   `json:"routed"`
	Queued        bool                   `json:"queued"`
	DryRun        bool                   `json:"dry_run"`
	DashboardURL  string                 `json:"dashboard_url,omitempty"`
	Warnings      []string               `json:"warnings,omitempty"`
	Batch         *slingJSONBatchSummary `json:"batch,omitempty"`
}

type slingJSONBatchSummary struct {
	ContainerType string `json:"container_type,omitempty"`
	Total         int    `json:"total"`
	Routed        int    `json:"routed"`
	Failed        int    `json:"failed"`
	Skipped       int    `json:"skipped"`
	Idempotent    int    `json:"idempotent"`
}

func writeSlingJSONResult(result sling.SlingResult, dashboardURL string, stdout, stderr io.Writer) int {
	payload := slingJSONFromResult(result)
	payload.DashboardURL = dashboardURL
	if err := writeCLIJSONLine(stdout, payload); err != nil {
		fmt.Fprintf(stderr, "gc sling: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return 0
}

func slingJSONFromResult(result sling.SlingResult) slingJSONResult {
	payload := slingJSONResult{
		SchemaVersion: "1",
		Success:       true,
		Target:        result.Target,
		Method:        result.Method,
		BeadID:        result.BeadID,
		Formula:       result.FormulaName,
		MoleculeID:    result.WispRootID,
		WorkflowID:    result.WorkflowID,
		ConvoyID:      result.ConvoyID,
		Routed:        result.Routed > 0 || (!result.Idempotent && result.BeadID != "" && !result.DryRun),
		Queued:        result.NudgeAgent != nil,
		DryRun:        result.DryRun,
		Warnings:      slingJSONWarnings(result),
	}
	if len(result.Children) > 0 || result.ContainerType != "" {
		payload.Batch = &slingJSONBatchSummary{
			ContainerType: result.ContainerType,
			Total:         result.Total,
			Routed:        result.Routed,
			Failed:        result.Failed,
			Skipped:       result.Skipped,
			Idempotent:    result.IdempotentCt,
		}
	}
	return payload
}

func slingJSONWarnings(result sling.SlingResult) []string {
	var warnings []string
	if result.CitySuspended {
		warnings = append(warnings, "city_suspended")
	}
	if result.AgentSuspended {
		warnings = append(warnings, "agent_suspended")
	}
	if result.SuspendedRig != "" {
		warnings = append(warnings, "rig_suspended")
	}
	if result.PoolEmpty {
		warnings = append(warnings, "pool_empty")
	}
	warnings = append(warnings, result.BeadWarnings...)
	warnings = append(warnings, result.Deprecations...)
	warnings = append(warnings, result.MetadataErrors...)
	return warnings
}

func printMissingBeadError(stderr io.Writer, err *sling.MissingBeadError, allowForce bool) {
	fmt.Fprintln(stderr, err) //nolint:errcheck
	if allowForce {
		fmt.Fprintln(stderr, "  verify the bead ID, or use --force if it exists in a remote view not yet synced locally") //nolint:errcheck
		return
	}
	fmt.Fprintln(stderr, "  verify the bead ID; --force does not bypass missing source validation for formula-backed routes") //nolint:errcheck
}

func missingBeadForceApplies(opts sling.SlingOpts) bool {
	return !opts.IsFormula && opts.OnFormula == "" && (opts.NoFormula || opts.Target.EffectiveDefaultSlingFormula() == "")
}

func sourceWorkflowCleanupCommand(sourceBeadID, storeRef string) string {
	args := []string{"gc", "workflow", "delete-source", sourceBeadID}
	if storeRef = strings.TrimSpace(storeRef); storeRef != "" {
		args = append(args, "--store-ref", storeRef)
	}
	args = append(args, "--apply")
	return shellquote.Join(args)
}

func printSourceWorkflowConflict(stderr io.Writer, conflictErr *sourceworkflow.ConflictError, storeRef string) {
	if conflictErr == nil {
		return
	}
	printSourceWorkflowConflictLines(stderr, conflictErr.SourceBeadID, conflictErr.WorkflowIDs,
		sourceWorkflowConflictCleanup(conflictErr, storeRef))
}

// sourceWorkflowConflictCleanup returns the commands that clear a conflict's
// blocking roots, joined with "; ". A convoy-tracked root has no
// gc.source_bead_id, so delete-source cannot see it and it needs `gc workflow
// delete <root> --force` (the bare delete only previews).
func sourceWorkflowConflictCleanup(conflictErr *sourceworkflow.ConflictError, storeRef string) string {
	var cmds []string
	if conflictErr.HasSourceBeadRoots() {
		cmds = append(cmds, sourceWorkflowCleanupCommand(conflictErr.SourceBeadID, storeRef))
	}
	for _, id := range conflictErr.ConvoyTrackedWorkflowIDs {
		cmds = append(cmds, shellquote.Join([]string{"gc", "workflow", "delete", id, "--force"}))
	}
	return strings.Join(cmds, "; ")
}

// printSourceWorkflowConflictLines prints what gc sling shows for a source
// workflow conflict: the blocking workflows, then the cleanup command.
func printSourceWorkflowConflictLines(stderr io.Writer, sourceBeadID string, workflowIDs []string, cleanup string) {
	_, _ = fmt.Fprintf(
		stderr,
		"gc sling: source bead %s already has live workflow(s): %s\n",
		sourceBeadID,
		strings.Join(workflowIDs, ","),
	)
	_, _ = fmt.Fprintf(
		stderr,
		"gc sling: use --force to override, or %s to clean up\n",
		cleanup,
	)
}

// printSourceWorkflowConflicts renders every *ConflictError in the error
// chain. Batch preflight emits one ConflictError per conflicted child via
// errors.Join; printing only the first (via errors.As) misattributes the
// later children's blocking roots to the first child and suggests a
// cleanup command that can only fix part of the batch.
func printSourceWorkflowConflicts(stderr io.Writer, err error, storeRef string) (printed int) {
	collectConflictErrors(err, func(c *sourceworkflow.ConflictError) {
		printSourceWorkflowConflict(stderr, c, storeRef)
		printed++
	})
	return printed
}

// collectConflictErrors walks an error tree (including errors.Join trees)
// and invokes visit for each *sourceworkflow.ConflictError encountered
// exactly once. Walks nodes directly via type assertion + Unwrap to avoid
// the errors.As "first match in chain" behavior which would double-visit
// conflicts that are themselves members of a multi-error.
func collectConflictErrors(err error, visit func(*sourceworkflow.ConflictError)) {
	if err == nil {
		return
	}
	// Intentional direct type assertion (not errors.As) so each node in the
	// error tree is visited exactly once — errors.As returns the first match
	// in the chain and we'd lose later ConflictErrors joined via errors.Join.
	if c, ok := err.(*sourceworkflow.ConflictError); ok { //nolint:errorlint
		visit(c)
	}
	type multiUnwrap interface{ Unwrap() []error }
	if mu, ok := err.(multiUnwrap); ok { //nolint:errorlint
		for _, child := range mu.Unwrap() {
			collectConflictErrors(child, visit)
		}
		return
	}
	if inner := errors.Unwrap(err); inner != nil {
		collectConflictErrors(inner, visit)
	}
}

// buildSlingFormulaVars merges caller-provided vars with the runtime context
// needed by common work formulas. Delegates to the canonical implementation
// in internal/sling so CLI dry-run previews match production routing, but
// injects cliBranchResolver so live `git symbolic-ref origin/HEAD` probes
// fire when neither bead metadata nor rig.DefaultBranch supply a branch.
func buildSlingFormulaVars(formulaName, beadID string, userVars []string, a config.Agent, deps slingDeps) map[string]string {
	if deps.Branches == nil {
		deps.Branches = cliBranchResolver{}
	}
	return sling.BuildSlingFormulaVars(formulaName, beadID, userVars, a, deps)
}

// resolveSlingEnv returns extra env vars for the sling command.
// For fixed single-session agents, resolves the target's session name from
// the bead store and returns it as GC_SLING_TARGET. Default routing uses
// gc.routed_to metadata for all agents, but custom sling_query templates may
// still rely on the resolved concrete session target.

// formatBeadLabel formats a bead ID with optional title for display.
func formatBeadLabel(id, title string) string {
	if title != "" {
		return id + " — " + fmt.Sprintf("%q", title)
	}
	return id
}

// printCrossRigSection prints the Cross-rig dry-run section if applicable.
func printCrossRigSection(w func(string), beadID string, a config.Agent, cfg *config.City) {
	if msg := checkCrossRig(beadID, a, cfg); msg != "" {
		bp := sling.BeadPrefixForCity(cfg, beadID)
		rp := rigPrefixForAgent(a, cfg)
		w("Cross-rig:")
		w(fmt.Sprintf("  Bead %s (prefix %q) targets %s (rig prefix %q).", beadID, bp, a.QualifiedName(), rp))
		w("  Without --force, sling would refuse to route (exit 1).")
		w("")
	}
}

// sourceWorkflowStoresFromViews projects the source-workflow store scan onto
// the list the sling's singleton guard walks, federating the city's relocated
// class binding in as the FIRST leg.
//
// The scan that produced these views enumerates DIRECTORIES, and a relocated
// binding is not one of them — so on a converged city it hands the guard the
// frozen copies the storage migration retained while the live workflow roots,
// which are graph class and resident in the binding, stay invisible. The guard
// then reports "no conflict" from stores that structurally cannot hold the
// answer and the sling admits a second live workflow beside the first
// (ga-nqdff). convoyStoreViewsWithBinding is the one place the CLI gets the
// binding from, so this reuses it rather than adding a second enumerator.
//
// The binding leg leads and is STRICT: it is where the answer lives, so a fault
// there must refuse the sling rather than let an outage read as absence. A
// REFUSED binding is returned as an error for the same reason — this is the
// launch boundary of a mutation, not a listing that can print what it has.
//
// A city that relocates nothing gets its views back untouched, so the
// single-store enumeration stays byte-identical.
func sourceWorkflowStoresFromViews(cfg *config.City, cityPath, cityName string, views []convoyStoreView) ([]sling.SourceWorkflowStore, error) {
	federated, err := convoyStoreViewsWithBinding(cityPath, views)
	if err != nil {
		return nil, fmt.Errorf("federating the source-workflow singleton scan with %s: %w", convoyBindingViewPath, err)
	}
	out := make([]sling.SourceWorkflowStore, 0, len(federated))
	for _, view := range federated {
		if !view.isClassBinding() {
			continue
		}
		out = append(out, sling.SourceWorkflowStore{
			Store:    view.store,
			StoreRef: sourceworkflow.GraphStoreRef(cityName),
			Strict:   true,
		})
	}
	for _, view := range federated {
		if view.isClassBinding() {
			continue
		}
		out = append(out, sling.SourceWorkflowStore{
			Store:    view.store,
			StoreRef: workflowStoreRefForDir(view.path, cityPath, cityName, cfg),
		})
	}
	return out, nil
}

func workflowStoreRefForDir(storeDir, cityPath, cityName string, cfg *config.City) string {
	if strings.TrimSpace(storeDir) == "" || strings.TrimSpace(cityPath) == "" {
		return ""
	}
	storeDir = normalizePathForCompare(storeDir)
	cityPath = normalizePathForCompare(cityPath)
	if storeDir == cityPath {
		cityName = strings.TrimSpace(cityName)
		if cityName == "" {
			cityName = "city"
		}
		return "city:" + cityName
	}
	for _, rig := range cfg.Rigs {
		rigPath := rig.Path
		if !filepath.IsAbs(rigPath) {
			rigPath = filepath.Join(cityPath, rigPath)
		}
		if samePath(rigPath, storeDir) {
			return "rig:" + rig.Name
		}
	}
	return ""
}

// graphRouteBinding is an alias for graphroute.GraphRouteBinding.
type graphRouteBinding = graphroute.GraphRouteBinding

type graphStepTarget struct {
	value        string
	fromAssignee bool
}

func resolveGraphStepBinding(stepID string, stepByID map[string]*formula.RecipeStep, stepAlias map[string]string, depsByStep map[string][]string, cache map[string]graphRouteBinding, resolving map[string]bool, fallback graphRouteBinding, rigContext string, store beads.Store, cityName, cityPath string, cfg *config.City) (graphRouteBinding, error) {
	return resolveGraphStepBindingWithVars(stepID, stepByID, stepAlias, depsByStep, cache, resolving, nil, fallback, rigContext, store, cityName, cityPath, cfg)
}

func resolveGraphStepBindingWithVars(stepID string, stepByID map[string]*formula.RecipeStep, stepAlias map[string]string, depsByStep map[string][]string, cache map[string]graphRouteBinding, resolving map[string]bool, routeVars map[string]string, fallback graphRouteBinding, rigContext string, store beads.Store, cityName, cityPath string, cfg *config.City) (graphRouteBinding, error) {
	if aliased, ok := stepAlias[stepID]; ok {
		stepID = aliased
	}
	if binding, ok := cache[stepID]; ok {
		return binding, nil
	}
	if resolving[stepID] {
		return graphRouteBinding{}, fmt.Errorf("formulas v2 routing cycle while resolving %s", stepID)
	}
	step := stepByID[stepID]
	if step == nil {
		return fallback, nil
	}
	resolving[stepID] = true
	defer delete(resolving, stepID)

	target := graphStepRouteTarget(step, routeVars)
	if target.value == "" {
		switch step.Metadata[beadmeta.KindMetadataKey] {
		case "scope-check":
			controlTarget := strings.TrimSpace(step.Metadata[beadmeta.ControlForMetadataKey])
			if controlTarget != "" {
				binding, err := resolveGraphStepBindingWithVars(controlTarget, stepByID, stepAlias, depsByStep, cache, resolving, routeVars, fallback, rigContext, store, cityName, cityPath, cfg)
				if err != nil {
					return graphRouteBinding{}, err
				}
				cache[stepID] = binding
				return binding, nil
			}
		case "fanout":
			controlTarget := strings.TrimSpace(step.Metadata[beadmeta.ControlForMetadataKey])
			if controlTarget != "" {
				binding, err := resolveGraphStepBindingWithVars(controlTarget, stepByID, stepAlias, depsByStep, cache, resolving, routeVars, fallback, rigContext, store, cityName, cityPath, cfg)
				if err != nil {
					return graphRouteBinding{}, err
				}
				cache[stepID] = binding
				return binding, nil
			}
		case "workflow-finalize":
			cache[stepID] = fallback
			return fallback, nil
		case "retry-eval":
			var subjectID string
			for _, depID := range depsByStep[step.ID] {
				depStep := stepByID[depID]
				if depStep == nil {
					continue
				}
				switch depStep.Metadata[beadmeta.KindMetadataKey] {
				case "retry-run", "run":
					subjectID = depID
				}
				if subjectID != "" {
					break
				}
			}
			if subjectID == "" && len(depsByStep[step.ID]) > 0 {
				subjectID = depsByStep[step.ID][0]
			}
			if subjectID != "" {
				binding, err := resolveGraphStepBindingWithVars(subjectID, stepByID, stepAlias, depsByStep, cache, resolving, routeVars, fallback, rigContext, store, cityName, cityPath, cfg)
				if err != nil {
					return graphRouteBinding{}, err
				}
				cache[stepID] = binding
				return binding, nil
			}
		case "check":
			var resolved graphRouteBinding
			found := false
			for _, depID := range depsByStep[step.ID] {
				if depID == "" {
					continue
				}
				binding, err := resolveGraphStepBindingWithVars(depID, stepByID, stepAlias, depsByStep, cache, resolving, routeVars, fallback, rigContext, store, cityName, cityPath, cfg)
				if err != nil {
					return graphRouteBinding{}, err
				}
				if !found {
					resolved = binding
					found = true
					continue
				}
				if binding != resolved {
					return graphRouteBinding{}, fmt.Errorf("step %s: inconsistent control routing between deps (%+v vs %+v)", stepID, resolved, binding)
				}
			}
			if found {
				cache[stepID] = resolved
				return resolved, nil
			}
		}
		cache[stepID] = fallback
		return fallback, nil
	}

	if cfg == nil {
		return graphRouteBinding{}, fmt.Errorf("formulas v2 routing for %s requires config", stepID)
	}
	if target.fromAssignee {
		// store is the caller's graph/scope store, not the sessions class: graphroute resolves session targets through it, as it always has (typed-store T9(d)).
		binding, ok, err := graphroute.ResolveGraphDirectSessionBinding(beads.SessionStore{Store: store}, cityName, cfg, target.value, rigContext, cliGraphrouteDeps(cityPath))
		if err != nil {
			return graphRouteBinding{}, fmt.Errorf("step %s: %w", stepID, err)
		}
		if ok {
			cache[stepID] = binding
			return binding, nil
		}
		return graphRouteBinding{}, fmt.Errorf("step %s: assignee target %q did not resolve to a concrete session; use gc.run_target for config routing", stepID, target.value)
	}
	agentCfg, ok := resolveAgentIdentity(cfg, target.value, rigContext)
	if !ok {
		return graphRouteBinding{}, fmt.Errorf("step %s: unknown formulas v2 target %q", stepID, target.value)
	}
	binding := graphroute.GraphRouteBindingForAgent(agentCfg)
	if binding.MetadataOnly {
		cache[stepID] = binding
		return binding, nil
	}
	sn := lookupSessionNameOrLegacy(store, cityName, agentCfg.QualifiedName(), cfg.Workspace.SessionTemplate)
	if sn == "" {
		return graphRouteBinding{}, fmt.Errorf("step %s: could not resolve session name for %q", stepID, agentCfg.QualifiedName())
	}
	binding.SessionName = sn
	cache[stepID] = binding
	return binding, nil
}

func graphStepRouteTarget(step *formula.RecipeStep, routeVars map[string]string) graphStepTarget {
	if step == nil {
		return graphStepTarget{}
	}
	target := strings.TrimSpace(formula.Substitute(step.Assignee, routeVars))
	if target != "" {
		return graphStepTarget{value: target, fromAssignee: true}
	}
	if step.Metadata == nil {
		return graphStepTarget{}
	}
	return graphStepTarget{value: strings.TrimSpace(formula.Substitute(step.Metadata[beadmeta.RunTargetMetadataKey], routeVars))}
}

// targetType returns "pool" or "agent" for telemetry attributes.
func targetType(a *config.Agent) string {
	if a.SupportsInstanceExpansion() {
		return "pool"
	}
	return "agent"
}

// beadCheckResult is an alias for sling.BeadCheckResult.
type beadCheckResult = sling.BeadCheckResult

// checkBeadState delegates to sling.CheckBeadState.
//
//nolint:unparam // kept explicit to mirror the production call shape used by tests.
func checkBeadState(q BeadQuerier, beadID string, a config.Agent) beadCheckResult {
	// Build a minimal SlingDeps for the check (only needs IsMultiSession).
	deps := sling.SlingDeps{}
	return sling.CheckBeadState(q, beadID, a, deps)
}

// doSlingNudge sends a nudge to the target agent after routing.
// For multi-session configs, nudges the first running instance. If the target is not
// running, pokes the controller to trigger an immediate reconciler tick
// so WakeWork can wake the session without waiting for the next patrol.
// When [ops] authoritative lists message, the target's session is looked up
// in the city's store first (slingNudgeCityStore), where session rows live,
// and the notice routes by the CLI's lane rules (deliverSlingNudge).
func doSlingNudge(a *config.Agent, cityName, cityPath string, cfg *config.City,
	sp runtime.Provider, store beads.Store, beadID string, stdout, stderr io.Writer,
) {
	st := cfg.Workspace.SessionTemplate

	if a.Suspended {
		fmt.Fprintf(stderr, "warning: cannot nudge %q: agent is suspended — bead routed but not nudged\n", a.QualifiedName()) //nolint:errcheck // best-effort
		return
	}
	city, err := slingNudgeCityStore(cityPath, cfg, store)
	if err != nil {
		fmt.Fprintf(stderr, "warning: bead routed but nudge failed: %v\n", cliLaneRefusal(fmt.Errorf("opening the city store: %w", err))) //nolint:errcheck // best-effort
		return
	}
	defer city.close()

	if a.SupportsInstanceExpansion() {
		sp0 := scaleParamsFor(a)
		tryNudgeStore := func(rawStore beads.Store) bool {
			// Session lookups (pool refs, running check, target fence) route to the
			// session coordination-class store; the queued-nudge enqueue inside
			// deliverSlingNudge stays on rawStore (nudges class). Identity today
			// (cliSessionStore is the identity resolver), so byte-identical until a
			// [beads.classes.sessions] relocation lands.
			sessStore := cliSessionStore(rawStore, cfg, cityPath)
			refs := resolvePoolSessionRefs(sessStore, cfg, a.Name, a.Dir, sp0, a, cityName, st, sp, stderr)
			for _, ref := range refs {
				running, err := workerSessionTargetRunningWithConfig(cityPath, sessStore, sp, cfg, ref.sessionName)
				if err != nil || !running {
					continue
				}
				member := resolvePoolNudgeMember(cfg, a, ref.qualifiedInstance)
				target := buildSlingNudgeTarget(member, cityName, cityPath, cfg, sessStore, ref.sessionName)
				deliverSlingNudge(target, sp, rawStore, city.store, cityPath, beadID, stdout, stderr)
				return true
			}
			return false
		}
		if city.opened != nil && tryNudgeStore(city.opened) {
			return
		}
		if tryNudgeStore(store) {
			return
		}
		if city.store == nil {
			if cityStore, err := openSlingCityStore(cityPath); err == nil && cityStore != nil {
				defer closeBeadStoreHandle(cityStore) //nolint:errcheck // best-effort
				if tryNudgeStore(cityStore) {
					return
				}
			}
		}
		// No running config session — poke controller for immediate wake.
		// Key-less (allocator): the wake is template demand, not a session.
		if err := pokeController(cityPath); err != nil {
			if !noteWorkerSitePoke(stderr, "gc sling", err) {
				fmt.Fprintf(stderr, "No running sessions for %q; poke failed: %v\n", a.QualifiedName(), err) //nolint:errcheck // best-effort
			}
		} else {
			fmt.Fprintf(stdout, "No running sessions for %q — poked controller for wake\n", a.QualifiedName()) //nolint:errcheck // best-effort
		}
		return
	}

	// Fixed agent: nudge directly.
	slingFixedNudge(a, cityName, cityPath, cfg, sp, store, city, beadID, stdout, stderr)
}

// slingCityStore is the city's store a sling nudge routes its lane notice
// over (routeCLILaneNotice): store is nil when the lane does not execute
// message (slingNudgeCityStore), or on a worker site; opened is the store this sling opened
// for it, nil when cityPath names no city on disk, whose bead store is then
// the city's.
type slingCityStore struct {
	store  beads.Store
	opened beads.Store
}

// close closes the store this sling opened, if any.
func (c slingCityStore) close() {
	if c.opened != nil {
		closeBeadStoreHandle(c.opened) //nolint:errcheck // best-effort
	}
}

// slingNudgeCityStore opens the city's store for a sling nudge under lane
// authority (slingCityStore): [ops] authoritative lists message, or, unset,
// the city's sessions-class store is one the default runs the lane over
// (cliLaneExecutesMessage), which it opens the store to tell. A city store
// that does not open is the error while message is listed; with the list
// unset the nudge keeps its legacy path, since the default cannot be decided.
func slingNudgeCityStore(cityPath string, cfg *config.City, store beads.Store) (slingCityStore, error) {
	if cliLaneMessageOff(cfg) || onWorkerSite(cityPath) {
		return slingCityStore{}, nil
	}
	listed := cliLaneMessageListed(cfg)
	opened, err := openSlingCityStore(cityPath)
	switch {
	case err != nil && listed:
		return slingCityStore{}, err
	case err != nil:
		return slingCityStore{}, nil
	case opened == nil:
		if !listed && !cliLaneExecutesMessage(cfg, cliSessionStore(store, cfg, cityPath)) {
			return slingCityStore{}, nil
		}
		return slingCityStore{store: store}, nil
	}
	if !listed && !cliLaneExecutesMessage(cfg, cliSessionStore(opened, cfg, cityPath)) {
		closeBeadStoreHandle(opened) //nolint:errcheck // best-effort
		return slingCityStore{}, nil
	}
	return slingCityStore{store: opened, opened: opened}, nil
}

// slingFixedNudge nudges fixed agent a (deliverSlingNudge). Under lane
// authority its target resolves in the city's store first, where session
// rows live, not in a rig bead's store (#2579); a target the city store
// holds no row for resolves in store, the bead's, as it does with the lane
// off. deliverSlingNudge keeps the nudge enqueue on the store the target
// resolved in.
func slingFixedNudge(a *config.Agent, cityName, cityPath string, cfg *config.City,
	sp runtime.Provider, store beads.Store, city slingCityStore, beadID string, stdout, stderr io.Writer,
) {
	if city.opened != nil {
		if target := slingFixedNudgeTarget(a, cityName, cityPath, cfg, city.opened); target.sessionID != "" {
			deliverSlingNudge(target, sp, city.opened, city.store, cityPath, beadID, stdout, stderr)
			return
		}
	}
	deliverSlingNudge(slingFixedNudgeTarget(a, cityName, cityPath, cfg, store), sp, store, city.store, cityPath, beadID, stdout, stderr)
}

// slingFixedNudgeTarget is fixed agent a's nudge target resolved in store.
// Session lookups route to the session coordination-class store (identity
// today).
func slingFixedNudgeTarget(a *config.Agent, cityName, cityPath string, cfg *config.City, store beads.Store) nudgeTarget {
	sessStore := cliSessionStore(store, cfg, cityPath)
	sn := lookupSessionNameOrLegacy(sessStore, cityName, a.QualifiedName(), cfg.Workspace.SessionTemplate)
	return buildSlingNudgeTarget(*a, cityName, cityPath, cfg, sessStore, sn)
}

// openSlingCityStore opens the store of the city at cityPath, where session
// rows live. It returns no store and no error when cityPath names no city
// (no city.toml).
func openSlingCityStore(cityPath string) (beads.Store, error) {
	if cityPath == "" {
		return nil, nil
	}
	if _, err := os.Stat(filepath.Join(cityPath, "city.toml")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return slingOpenCityStore(cityPath)
}

// resolvePoolNudgeMember resolves the config identity to nudge for a live pool
// member. Live members are addressed by their instance identity, which is not
// itself a config entry: numeric slots expand to "pool-N", and namepool slots
// expand to the namepool name (e.g. "rig/binding.furiosa"). resolveAgentIdentity
// synthesizes the numeric shape but has no namepool knowledge, so a config
// lookup alone strands every namepool pool member.
//
// The pool agent the bead was routed to is always in config, so its instance
// projection is the correct fallback: pool members inherit the pool's provider
// and workspace settings, and only the identity differs.
func resolvePoolNudgeMember(cfg *config.City, pool *config.Agent, qualifiedInstance string) config.Agent {
	if member, ok := resolveAgentIdentity(cfg, qualifiedInstance, currentRigContext(cfg)); ok {
		return member
	}
	// sessionBeadConfigAgent returns the pool agent itself when the identity is
	// not an expanded instance, so a non-nil pool always yields a usable agent.
	return *sessionBeadConfigAgent(pool, qualifiedInstance)
}

// pokeController sends a "poke" command to the controller socket to
// trigger an immediate reconciler tick. If the per-city controller
// socket doesn't exist (supervisor model), falls back to sending
// "reload" to the supervisor socket. On a worker site it returns
// errWorkerSiteNoController without trying either.
func pokeController(cityPath string) error {
	if onWorkerSite(cityPath) {
		return errWorkerSiteNoController
	}
	_, err := sendControllerCommand(cityPath, "poke")
	if err == nil {
		return nil
	}
	// Fall back to supervisor reload.
	return pokeSupervisor()
}

// reloadControllerConfig asks the controller to reload config immediately.
// If the per-city controller socket doesn't exist (supervisor model), falls
// back to sending "reload" to the supervisor socket. On a worker site it
// returns errWorkerSiteNoController without trying either.
func reloadControllerConfig(cityPath string) error {
	if onWorkerSite(cityPath) {
		return errWorkerSiteNoController
	}
	_, err := sendControllerCommand(cityPath, "reload")
	if err == nil {
		return nil
	}
	return pokeSupervisor()
}

// pokeSupervisor sends a best-effort "reload" command to the supervisor
// socket to trigger immediate reconciliation of all managed cities.
//
// Unlike `gc supervisor reload`, this is an opportunistic wake path used by
// commands like `gc sling` after the workflow has already been created. It
// must not wait for the full supervisor reconcile to finish, or the caller can
// block for minutes even though the wake was already queued.
//
// It dials through dialGCSocket, so on a worker site it returns
// errWorkerSiteNoController (wrapped) without dialing.
func pokeSupervisor() error {
	sockPath := supervisorSocketPath()
	conn, err := dialGCSocket(sockPath, 2*time.Second)
	if err != nil {
		return fmt.Errorf("connecting to supervisor: %w", err)
	}
	defer conn.Close()                                     //nolint:errcheck
	conn.SetWriteDeadline(time.Now().Add(2 * time.Second)) //nolint:errcheck
	if _, err := conn.Write([]byte("reload\n")); err != nil {
		return fmt.Errorf("sending reload: %w", err)
	}
	return nil
}

func buildSlingNudgeTarget(agent config.Agent, cityName, cityPath string, cfg *config.City, store beads.Store, sessionName string) nudgeTarget {
	resolved, _ := config.ResolveProvider(&agent, &cfg.Workspace, cfg.Providers, exec.LookPath)
	return withNudgeTargetFence(store, nudgeTarget{
		cityPath:    cityPath,
		cityName:    cityName,
		cfg:         cfg,
		agent:       agent,
		resolved:    resolved,
		sessionName: sessionName,
	})
}

// slingNoticePrincipal is the principal of a sling notice on the
// conversation lane; its label is sling.
const slingNoticePrincipal = "gc:sling"

// slingNudgeText is the notice gc sling --nudge sends.
const slingNudgeText = "Work slung. Check your hook."

// deliverSlingNudge nudges a running target, or queues the nudge for an asleep
// one and pokes the controller to wake it. On a worker site it queues nothing,
// since the box's nudge queue is a local file the remote controller never
// reads, and records the session's wake instead (requestWorkerSiteNudgeWake);
// its notice says whether it recorded one. When [ops] authoritative lists
// message, the nudge routes by the CLI's lane rules over city, the city's
// store (routeCLILaneNotice): a session a lane serves gets one lane notice
// from gc:sling per sling, under a minted key with the bead as its causation,
// which the controller's lane host delivers, waking the session if needed. A
// notice the lane refuses is warned of, and neither delivered nor queued; a
// session with no row, or one no lane serves, takes the legacy path below,
// over store.
func deliverSlingNudge(target nudgeTarget, sp runtime.Provider, store, city beads.Store, cityPath, beadID string, stdout, stderr io.Writer) {
	const msg = slingNudgeText
	prod, err := routeCLILaneNotice(cliLaneNoticeRoute{
		target: target, city: city, sp: sp,
		req: cliLaneNotice(slingNoticePrincipal, beadID, msg, opjournal.WakeIfNeeded),
	})
	switch {
	case !prod.handled:
	case err != nil:
		fmt.Fprintf(stderr, "warning: bead routed but nudge failed: %v\n", err) //nolint:errcheck // best-effort
		return
	default:
		fmt.Fprintf(stdout, "Queued nudge for %s in the conversation lane\n", target.agent.QualifiedName()) //nolint:errcheck // best-effort
		return
	}
	if onWorkerSite(target.cityPath) {
		outcome, err := requestWorkerSiteNudgeWake(target, store)
		fmt.Fprintf(stderr, "gc sling: %s\n", workerSiteNudgeNotice(outcome)) //nolint:errcheck // best-effort
		switch {
		case err != nil:
			fmt.Fprintf(stderr, "warning: bead routed but wake failed: %v\n", err) //nolint:errcheck // best-effort
		case outcome == session.WakeRecorded:
			fmt.Fprintf(stdout, "Session %q is asleep — recorded a wake for the remote controller\n", target.agent.QualifiedName()) //nolint:errcheck // best-effort
		}
		return
	}
	// Session observation/handle and the last-nudge-delivered stamp route to the
	// session coordination-class store (derived from the target's cfg+cityPath),
	// which is identity until a [beads.classes.sessions] relocation lands. The
	// queued-nudge enqueue below does not use store at all: store is the slung
	// bead's work store, which may be a rig store, and every reader and closer of
	// a nudge shadow holds the city store. The zero beads.NudgesStore makes the
	// enqueue open and own the city nudges-class store itself.
	sessStore := cliSessionStore(store, target.cfg, target.cityPath)
	obs, err := workerObserveNudgeTarget(target, sessStore, sp)
	running := err == nil && obs.Running
	now := time.Now()
	if running {
		handle, err := workerHandleForNudgeTarget(target, sessStore, sp)
		// A session waiting on a pending interaction gets the nudge queued
		// at once (nudgeHandleAwaitsInteraction), with no wait for idle.
		if err == nil && !nudgeHandleAwaitsInteraction(handle) {
			result, nudgeErr := handle.Nudge(context.Background(), sessionActor(session.ActorAgent, target.cityPath), worker.NudgeRequest{
				Text:     msg,
				Delivery: worker.NudgeDeliveryWaitIdle,
				Source:   "sling",
				Wake:     worker.NudgeWakeLiveOnly,
			})
			// A nudge whose turn start went unobserved
			// (runtime.ErrNudgeDeliveredUnobserved, from any runtime) was
			// still delivered: queueing it too would type it twice.
			delivered := nudgeErr == nil && result.Delivered
			if delivered || nudgeErr != nil && runtime.NudgeDelivered(nudgeErr) {
				telemetry.RecordNudge(context.Background(), target.agent.QualifiedName(), nil)
				var sessFront *session.Store
				if store != nil {
					sessFront = cliSessionFrontDoor(store, target.cfg, target.cityPath)
				}
				stampLastNudgeDeliveredAt(sessFront, target.sessionID, time.Now())
				fmt.Fprintf(stdout, "Nudged %s\n", target.agent.QualifiedName()) //nolint:errcheck // best-effort
				return
			}
		}
	}

	if err := enqueueQueuedNudgeWithStore(target.cityPath, beads.NudgesStore{}, newQueuedNudgeWithOptions(target.agent.QualifiedName(), msg, "sling", now, queuedNudgeOptionsFromTarget(target))); err != nil {
		telemetry.RecordNudge(context.Background(), target.agent.QualifiedName(), err)
		fmt.Fprintf(stderr, "warning: bead routed but nudge failed: %v\n", err) //nolint:errcheck // best-effort
		return
	}
	if running {
		maybeStartNudgePoller(target)
	} else {
		maybeStartNudgePoller(target)
		// The asleep target session is known by ID, runtime name, or both;
		// with neither it degrades to the allocator key.
		if err := enqueueController(cityPath, reconcilekey.SessionRef(target.sessionID, target.sessionName)); err != nil {
			fmt.Fprintf(stderr, "Session %q is asleep; poke failed: %v\n", target.agent.QualifiedName(), err) //nolint:errcheck // best-effort
		} else {
			fmt.Fprintf(stdout, "Session %q is asleep — poked controller for wake\n", target.agent.QualifiedName()) //nolint:errcheck // best-effort
		}
	}
	fmt.Fprintf(stdout, "Queued nudge for %s\n", target.agent.QualifiedName()) //nolint:errcheck // best-effort
}

// dryRunSingle prints a step-by-step preview of what gc sling would do for a
// single bead (or formula) without executing any side effects.
func dryRunSingle(opts slingOpts, deps slingDeps, querier BeadQuerier, stdout, stderr io.Writer) int {
	a := opts.Target
	w := func(s string) { fmt.Fprintln(stdout, s) } //nolint:errcheck // best-effort

	// Header.
	header := "Dry run: gc sling " + a.QualifiedName() + " " + opts.BeadOrFormula
	if opts.IsFormula {
		header += " --formula"
	}
	if opts.OnFormula != "" {
		header += " --on=" + opts.OnFormula
	}
	w(header)
	w("")

	// Target section.
	printTarget(w, a, deps.CityPath, deps.CityName, deps.Cfg.Rigs, io.Discard)

	// Formula mode.
	if opts.IsFormula {
		w("Formula:")
		w("  Name: " + opts.BeadOrFormula)
		w("  A formula is a template for structured work. --formula creates a")
		w("  wisp (ephemeral molecule) — a tree of step beads that guide the")
		w("  agent through the workflow.")
		w("")
		cookCmd := fmt.Sprintf("gc formula cook %s", opts.BeadOrFormula)
		if opts.Title != "" {
			cookCmd += fmt.Sprintf(" --title=%s", opts.Title)
		}
		w("  Would run: " + cookCmd)
		w("  This creates a wisp and returns its root bead ID.")
		w("")

		routeCmd, _ := sling.BuildSlingCommandForAgent("sling_query", a.EffectiveSlingQuery(), "<wisp-root>", deps.CityPath, deps.CityName, a, deps.Cfg.Rigs)
		w("Route command (not executed):")
		w("  " + routeCmd)
		w("  The wisp root bead (not the formula name) is routed to the agent.")
		w("")
	} else {
		// routeOnly mirrors BeadCheckResult.RouteOnly as the live run applies
		// it: the target already claims the bead and only its route is stale,
		// so the sling re-routes without attaching a formula. --force skips
		// the check and --reassign clears the claim; both attach as usual.
		routeOnly := false
		if opts.InlineText {
			w("Work:")
			w("  Would create new task bead with title=" + fmt.Sprintf("%q", opts.BeadOrFormula))
			w("")
		} else {
			printBeadInfo(w, querier, opts.BeadOrFormula)
			printCrossRigSection(w, opts.BeadOrFormula, a, deps.Cfg)

			check := sling.CheckBeadStateWithOptions(querier, opts.BeadOrFormula, a, deps, sling.BeadCheckOptions{
				NoConvoy: opts.NoConvoy,
			})
			if check.Idempotent {
				w("Idempotency:")
				w("  Bead " + opts.BeadOrFormula + " is already routed to " + a.QualifiedName() + ".")
				w("  Without --force, sling would skip routing (exit 0).")
				w("")
			} else if check.Conflict != nil {
				w("Routing conflict:")
				w("  " + check.Conflict.Error() + ".")
				w("  Without --force, sling would refuse to route (exit 1).")
				w("")
			}
			if check.RouteOnly && !opts.Force && !opts.Reassign {
				routeOnly = true
				w("Re-route only:")
				w("  Bead " + opts.BeadOrFormula + " is assigned to " + a.QualifiedName() + " but routed elsewhere.")
				w("  Sling would re-stamp the route without attaching a formula onto")
				w("  the claimed work (--force attaches it; --reassign clears the claim).")
				w("")
			}
		}

		// Inline-text previews skip the molecule pre-check: the bead
		// does not exist yet, so the "no existing children" claim
		// would be vacuously true and misleading.
		preCheck := !opts.InlineText
		// In inline-text mode the live path creates a fresh bead first
		// and operates on the new ID; reuse a placeholder in preview
		// commands so operators don't read the inline title as the bead
		// ID a real run would attach to or route.
		previewBeadID := opts.BeadOrFormula
		if opts.InlineText {
			previewBeadID = sling.NewBeadPreviewID
		}
		// A route-only bead gets no formula section: the live run attaches none.
		if !routeOnly && opts.OnFormula != "" {
			preCheckConclusive := true
			if preCheck {
				rc, conclusive := dryRunReportBlockingMolecule(opts, deps, querier, opts.OnFormula, stderr)
				if rc != 0 {
					return rc
				}
				preCheckConclusive = conclusive
			}
			w("Attach formula:")
			w("  Formula: " + opts.OnFormula)
			w("  --on attaches a wisp (structured work instructions) to an existing")
			w("  bead. The agent receives the original bead with the workflow")
			w("  attached, rather than a standalone wisp.")
			w("")
			cookCmd := fmt.Sprintf("gc formula cook %s --attach %s", opts.OnFormula, previewBeadID)
			if opts.Title != "" {
				cookCmd += fmt.Sprintf(" --title=%s", opts.Title)
			}
			w("  Would run: " + cookCmd)
			if preCheck && preCheckConclusive {
				w("  Pre-check: " + opts.BeadOrFormula + preCheckClaim(opts, opts.OnFormula))
			}
			w("")
		} else if !routeOnly && !opts.NoFormula && a.EffectiveDefaultSlingFormula() != "" {
			defaultFormula := a.EffectiveDefaultSlingFormula()
			// Report-only pre-check: unlike explicit --on, an implicit
			// default formula no longer hard-fails on a pre-existing
			// molecule/wisp -- the live path skips the attach and routes
			// the bead plainly -- so the preview must not predict an
			// error the real run will not produce. A live convoy-tracked
			// formulas-v2 workflow is a distinct error class that
			// attachFormulaToBead still hard-fails on regardless of that
			// fallback, so the preview keeps predicting that one failure.
			var blockingLabel, blockingID string
			preCheckConclusive := true
			if preCheck {
				rc, conclusive := dryRunReportBlockingWorkflow(opts, deps, defaultFormula, stderr)
				if rc != 0 {
					return rc
				}
				preCheckConclusive = conclusive
				blockingLabel, blockingID = deps.FindBlockingMolecule(querier, opts.BeadOrFormula)
			}
			w("Default formula:")
			w("  Formula: " + defaultFormula)
			w("  Target " + a.QualifiedName() + " has a default_sling_formula configured.")
			w("  A wisp will be attached automatically (use --no-formula to suppress).")
			w("")
			cookCmd := fmt.Sprintf("gc formula cook %s --attach %s", defaultFormula, previewBeadID)
			if opts.Title != "" {
				cookCmd += fmt.Sprintf(" --title=%s", opts.Title)
			}
			w("  Would run: " + cookCmd)
			if preCheck {
				if blockingLabel != "" {
					w(fmt.Sprintf("  Pre-check: %s already has attached %s %s — the default formula will be skipped and the bead routed plainly.", opts.BeadOrFormula, blockingLabel, blockingID))
				} else if preCheckConclusive {
					w("  Pre-check: " + opts.BeadOrFormula + preCheckClaim(opts, defaultFormula))
				}
			}
			w("")
		}

		routeCmd, _ := sling.BuildSlingCommandForAgent("sling_query", a.EffectiveSlingQuery(), previewBeadID, deps.CityPath, deps.CityName, a, deps.Cfg.Rigs)
		w("Route command (not executed):")
		w("  " + routeCmd)
		if !sling.IsCustomSlingQuery(a) {
			if a.SupportsInstanceExpansion() {
				w("  This routes the bead to session config \"" + a.QualifiedName() + "\".")
			} else {
				w("  This assigns the bead to \"" + a.QualifiedName() + "\".")
			}
			// A graph.v2 formula attach routes more than the work bead: the
			// cooked workflow root is also routed to the same agent. Without
			// this line the preview shows only the plain-routing effect, so a
			// reader cannot anticipate the second routed bead. Legacy (non-
			// graph.v2) attach deliberately leaves the wisp root unrouted --
			// see the design-intent comment on the finalize() call in
			// slingFormula (internal/sling/sling_core.go, citing #2848 and
			// TestOnFormulaAttachesAndRoutes) -- so this must not fire there.
			if !routeOnly && dryRunFormulaAttachIsGraphV2(opts, deps, a) {
				w("  A wisp/workflow root is also cooked and routed to the agent.")
			}
		}
		w("")
	}

	// Nudge section.
	if opts.Nudge {
		printNudgePreview(w, a, deps.CityName, deps.CityPath, deps.SP, deps.Store, deps.Cfg)
	}

	w("No side effects executed (--dry-run).")
	return 0
}

// dryRunFormulaAttachIsGraphV2 reports whether the formula this sling would
// attach (an explicit --on, or the target's default_sling_formula) is a
// graph.v2 formula. Resolution failures (unknown formula, parse error) report
// false rather than surfacing an error here -- a dry-run preview must not
// fail on a formula-name typo the live attach path will report clearly on
// its own, and understating the preview is the safe direction: it never
// claims a second routed bead that legacy attach will not create.
func dryRunFormulaAttachIsGraphV2(opts slingOpts, deps slingDeps, a config.Agent) bool {
	formulaName := opts.OnFormula
	if formulaName == "" {
		if opts.NoFormula {
			return false
		}
		formulaName = a.EffectiveDefaultSlingFormula()
	}
	if formulaName == "" {
		return false
	}
	isGraph, _, err := graphv2.IsGraphV2Formula(formulaName, sling.SlingFormulaSearchPaths(deps, a))
	return err == nil && isGraph
}

// dryRunBatch prints a step-by-step preview of what gc sling would do for a
// convoy without executing any side effects.
func dryRunBatch(opts slingOpts, deps slingDeps, stdout, _ io.Writer,
	b beads.Bead, children, open []beads.Bead, querier BeadQuerier,
) int {
	a := opts.Target
	w := func(s string) { fmt.Fprintln(stdout, s) } //nolint:errcheck // best-effort

	// Header.
	w("Dry run: gc sling " + a.QualifiedName() + " " + b.ID)
	w("")

	// Target section.
	printTarget(w, a, deps.CityPath, deps.CityName, deps.Cfg.Rigs, io.Discard)

	// Work section — container.
	w("Work:")
	label := formatBeadLabel(b.ID, b.Title)
	w("  Bead: " + label)
	w("  Type: " + b.Type)
	w("")
	w("  A " + b.Type + " is a container bead that groups related work. Sling")
	w("  expands it and routes each open child individually.")
	w("")

	// Cross-rig section — show when container bead prefix doesn't match agent's rig.
	printCrossRigSection(w, b.ID, a, deps.Cfg)

	// Children list. routeOnly holds the open children the target already
	// claims but that are routed elsewhere: the live batch re-routes them
	// without attaching a formula (BeadCheckResult.RouteOnly), unless --force.
	// skipped holds the open children already routed to the target, which the
	// live batch neither cooks nor routes, unless --force.
	routeOnly := make(map[string]bool)
	skipped := make(map[string]bool)
	w(fmt.Sprintf("  Children (%d total, %d open):", len(children), len(open)))
	for _, c := range children {
		clabel := sling.FormatBeadLabel(c.ID, c.Title)
		if c.Status == "open" {
			check := sling.CheckBeadStateWithOptions(querier, c.ID, a, deps, sling.BeadCheckOptions{
				NoConvoy: opts.NoConvoy,
			})
			switch {
			case check.Idempotent && !opts.Force:
				skipped[c.ID] = true
				w("    " + clabel + " (open) → already routed (skip)")
			case check.RouteOnly && !opts.Force:
				routeOnly[c.ID] = true
				w("    " + clabel + " (open) → would re-route only (claimed by target; no wisp)")
			default:
				suffix := " → would route"
				if opts.OnFormula != "" || (!opts.NoFormula && a.EffectiveDefaultSlingFormula() != "") {
					suffix = " → would route + attach wisp"
				}
				w("    " + clabel + " (open)" + suffix)
			}
		} else {
			w("    " + clabel + " (" + c.Status + ") → skip")
		}
	}
	w("")

	// Attach formula section (per open child), omitted when no open child
	// would get a formula: each is skipped or only re-routed.
	var route, attach []beads.Bead
	for _, c := range open {
		if skipped[c.ID] {
			continue
		}
		route = append(route, c)
		if !routeOnly[c.ID] {
			attach = append(attach, c)
		}
	}
	if len(attach) > 0 {
		if opts.OnFormula != "" {
			w("Attach formula (per open child):")
			w("  Would run:")
			for _, c := range attach {
				w("    gc formula cook " + opts.OnFormula + " --attach " + c.ID)
			}
			w("")
		} else if !opts.NoFormula && a.EffectiveDefaultSlingFormula() != "" {
			w("Default formula (per open child):")
			w("  Formula: " + a.EffectiveDefaultSlingFormula())
			w("  Would run:")
			for _, c := range attach {
				w("    gc formula cook " + a.EffectiveDefaultSlingFormula() + " --attach " + c.ID)
			}
			w("")
		}
	}

	// Route commands, omitted when every open child is skipped.
	if len(route) > 0 {
		w("Route commands (not executed):")
		for _, c := range route {
			routeCmd, _ := sling.BuildSlingCommandForAgent("sling_query", a.EffectiveSlingQuery(), c.ID, deps.CityPath, deps.CityName, a, deps.Cfg.Rigs)
			w("  " + routeCmd)
		}
		w("")
	}

	// Nudge section.
	if opts.Nudge {
		printNudgePreview(w, a, deps.CityName, deps.CityPath, deps.SP, deps.Store, deps.Cfg)
	}

	w("No side effects executed (--dry-run).")
	return 0
}

// printTarget prints the Target section for dry-run output.
func printTarget(w func(string), a config.Agent, cityPath, cityName string, rigs []config.Rig, stderr io.Writer) {
	w("Target:")
	if a.SupportsInstanceExpansion() {
		sp := scaleParamsFor(&a)
		maxDisplay := fmt.Sprintf("max=%d", sp.Max)
		if sp.Max < 0 {
			maxDisplay = "max=unlimited"
		}
		w(fmt.Sprintf("  Session config: %s (min=%d %s)", a.QualifiedName(), sp.Min, maxDisplay))
	} else {
		w("  Agent:       " + a.QualifiedName() + " (non-expanding template)")
	}
	sq := expandAgentCommandTemplate(cityPath, cityName, &a, rigs, "sling_query", a.EffectiveSlingQuery(), stderr)
	w("  Sling query: " + sq)
	if !isCustomSlingQuery(a) {
		if a.SupportsInstanceExpansion() {
			w("               Multi-session configs share a routed work queue via gc.routed_to.")
			w("               Any eligible session for that config can claim routed work.")
		} else {
			w("               A sling query is the shell command that routes work.")
			w("               {} is replaced with the bead ID at dispatch time.")
		}
	}
	w("")
}

// printBeadInfo prints the Work section for dry-run output. Gracefully handles
// nil querier or query failure by showing the bead ID only.
func printBeadInfo(w func(string), q BeadQuerier, beadID string) {
	w("Work:")
	if q == nil {
		w("  Bead: " + beadID)
		w("")
		return
	}
	b, err := q.Get(beadID)
	if err != nil {
		w("  Bead: " + beadID)
		w("")
		return
	}
	title := beadID
	if b.Title != "" {
		title = beadID + " — " + fmt.Sprintf("%q", b.Title)
	}
	w("  Bead:   " + title)
	if b.Type != "" {
		w("  Type:   " + b.Type)
	}
	if b.Status != "" {
		w("  Status: " + b.Status)
	}
	w("")
}

// dryRunReportBlockingMolecule returns 1 (and emits a stderr diagnostic)
// when the bead already has an attached molecule/workflow that would block
// formula attachment, otherwise 0. The second return reports whether the
// pre-check actually reached a conclusion; a false value means the caller
// must not print a passing "✓" line (see dryRunReportBlockingWorkflow).
//
// Beyond FindBlockingMolecule's three routes (molecule_id, workflow_id, a
// direct DB child), it also checks the convoy-tracking route a convoy-first
// `--on` launch of formulaName leaves behind (sling.LiveConvoyTrackedWorkflowRoots),
// scoped to formulaName -- the same check checkLegacySourceWorkflowConflict
// runs at launch time. Before #5420 this preview only ever checked the first
// three routes, so it printed a misleading "no existing molecule/wisp
// children" pass even when a live convoy-first workflow from the same
// formula would have blocked the real launch.
func dryRunReportBlockingMolecule(opts slingOpts, deps slingDeps, querier BeadQuerier, formulaName string, stderr io.Writer) (int, bool) {
	if label, id := deps.FindBlockingMolecule(querier, opts.BeadOrFormula); label != "" {
		fmt.Fprintf(stderr, "gc sling: bead %s already has attached %s %s\n", opts.BeadOrFormula, label, id) //nolint:errcheck // best-effort stderr
		return 1, true
	}
	return dryRunReportBlockingWorkflow(opts, deps, formulaName, stderr)
}

// preCheckClaim returns the tail of the dry-run "Pre-check:" line, claiming
// only what the pre-check actually verified. Under --force the
// convoy-tracked workflow half is skipped (see dryRunReportBlockingWorkflow),
// so the line reverts to its pre-#5420 wording rather than asserting an
// absence that was never checked.
func preCheckClaim(opts slingOpts, formulaName string) string {
	if opts.Force {
		return " has no existing molecule/wisp children ✓"
	}
	return " has no existing molecule/wisp children or live formulas-v2 workflow for " + formulaName + " ✓"
}

// dryRunReportBlockingWorkflow returns 1 (and emits a stderr diagnostic)
// when the bead already has a live convoy-tracked formulas-v2 workflow for
// formulaName, otherwise 0. Split out from dryRunReportBlockingMolecule so
// the default-formula preview can predict this one failure class without
// also predicting a plain molecule/wisp conflict, which
// attachFormulaToBead's fallbackToPlainOnMoleculeConflict now routes
// around instead of failing on (see sling_core.go).
//
// The second return reports whether the lookup reached a conclusion. A
// failed lookup is not a pass: it emits a "pre-check inconclusive"
// diagnostic and returns false so the caller suppresses its "✓" line,
// rather than advertising a clean pre-check that was never obtained. The
// exit code stays 0 in that case -- a read error is not the launch-time
// conflict this predicts, and a preview should not hard-fail on one.
func dryRunReportBlockingWorkflow(opts slingOpts, deps slingDeps, formulaName string, stderr io.Writer) (int, bool) {
	// --force skips this guard at launch time
	// (checkLegacySourceWorkflowConflict), so predicting it here would
	// forecast a failure the real run will not produce. The pass line the
	// caller prints reverts to its pre-#5420 wording in that case, since
	// this half of the pre-check was never performed.
	if opts.Force {
		return 0, true
	}
	formulaName = strings.TrimSpace(formulaName)
	if formulaName == "" {
		return 0, true
	}
	roots, err := sling.LiveConvoyTrackedWorkflowRoots(deps.Store, deps.GraphStore, opts.BeadOrFormula, formulaName)
	if err != nil {
		fmt.Fprintf(stderr, "gc sling: pre-check inconclusive: %v\n", err) //nolint:errcheck // best-effort stderr
		return 0, false
	}
	if len(roots) > 0 {
		fmt.Fprintf(stderr, "gc sling: bead %s already has attached workflow %s\n", opts.BeadOrFormula, roots[0].ID) //nolint:errcheck // best-effort stderr
		return 1, true
	}
	return 0, true
}

// printNudgePreview prints the Nudge section for dry-run output.
func printNudgePreview(w func(string), a config.Agent, cityName, cityPath string,
	sp runtime.Provider, store beads.Store, cfg *config.City,
) {
	st := cfg.Workspace.SessionTemplate
	w("Nudge:")
	// Dry-run session reads route to the session coordination-class store. Identity today.
	sessStore := cliSessionStore(store, cfg, cityPath)
	sn := lookupSessionNameOrLegacy(sessStore, cityName, a.QualifiedName(), st)
	running, err := workerSessionTargetRunningWithConfig("", sessStore, sp, cfg, sn)
	if err == nil && running {
		w("  Would nudge " + a.QualifiedName() + " (session " + sn + ").")
		w("  Currently: running ✓")
	} else {
		w("  Would nudge " + a.QualifiedName() + " — but no running session found.")
	}
	w("")
}

// isCustomSlingQuery returns true if the agent has a user-defined sling_query
// (not the auto-generated default).
func isCustomSlingQuery(a config.Agent) bool {
	return sling.IsCustomSlingQuery(a)
}

// looksLikeBeadID reports whether s matches the bead ID pattern: an
// alphabetic-led alphanumeric prefix, a dash, and a short alphanumeric
// suffix of 1-8 chars (e.g. "BL-42", "mp-1j1", "gc-56nqn",
// "gc-r5sr6bm"). Short suffixes (1-4 chars) are accepted
// unconditionally. Longer suffixes (5-8 chars) must contain at least
// one digit to distinguish base36 hashes from English words like
// "hello-world". This is the cfg-free heuristic and rejects bead IDs
// whose rig prefix contains a hyphen ("agent-diagnostics-hnn"); those
// are accepted by looksLikeConfiguredBeadID, which consults cfg.Rigs.
// Multi-dash strings with no matching configured rig prefix are
// treated as inline text for ad-hoc bead creation.
func looksLikeBeadID(s string) bool {
	_, baseSuffix, ok := sling.BeadIDParts(s)
	if !ok || len(baseSuffix) > 8 {
		return false
	}
	return looksLikeBeadIDSuffix(baseSuffix)
}

// looksLikeBeadIDSuffix is the CLI's config-free inline-text heuristic. It is
// deliberately stricter than sling's configured-prefix suffix gate so longer
// all-letter prose still creates inline work instead of being routed as an ID.
func looksLikeBeadIDSuffix(baseSuffix string) bool {
	if len(baseSuffix) <= 4 {
		return true
	}
	for _, c := range baseSuffix {
		if '0' <= c && c <= '9' {
			return true
		}
	}
	return false
}

// slingInlineBeadType is the bead type gc sling creates from inline text.
const slingInlineBeadType = "task"

// refuseMultiLineInlineText rejects inline text spanning more than one line.
// Multi-line inline text is never a legitimate bead title — it's almost always
// a caller bug (e.g. a newline-joined list of bead IDs passed as one sling
// argument instead of iterated one-per-call).
func refuseMultiLineInlineText(text string) error {
	if lines := strings.Count(text, "\n") + 1; lines > 1 {
		return fmt.Errorf("inline text argument spans %d lines; refusing to create a bead from it — pass a single bead ID, iterate over a list (one ID per gc sling), or use --stdin for multi-line bead text", lines)
	}
	return nil
}

func resolveInlineBeadAction(cfg *config.City, beadOrFormula string, dryRun bool, store beads.Store) (createInlineBead, previewInlineText bool, err error) {
	// Fast path: heuristics already classify this as a bead ID.
	if !looksLikeInlineText(cfg, beadOrFormula) {
		return false, false, nil
	}
	// Multi-line inline text is never a legitimate bead title — it's almost
	// always a caller bug (e.g. a newline-joined list of bead IDs passed as
	// one sling argument instead of iterated one-per-call). Fail loud rather
	// than silently fabricating a bead whose title is the whole blob; this
	// applies to both the real and dry-run paths so a dry-run preview can't
	// promise a bead that would never be created.
	if err := refuseMultiLineInlineText(beadOrFormula); err != nil {
		return false, false, err
	}
	// Store probe: covers IDs that pass the shape pre-check but fail the
	// heuristic (e.g. descriptive multi-dash IDs like "fo-spawn-storm").
	// A store hit means the bead exists and should be routed, not created.
	if store != nil && isBeadIDCandidate(beadOrFormula) {
		exists, err := sling.ProbeBeadInStore(store, beadOrFormula)
		if err != nil {
			return false, false, fmt.Errorf("checking bead candidate %q: %w", beadOrFormula, err)
		}
		if exists {
			return false, false, nil
		}
	}
	// A reserved coordination-class prefix ("gcg-", "gcm-", "gcs-", "gco-",
	// "gcn-", "gcnq-" for the nudge queue) is minted only by a relocated class binding — workflow steps,
	// mail, sessions, orders, nudges — and is never prose someone meant as a
	// bead title. Falling through to store.Create() here would mint a task bead
	// whose TITLE is the id string, silently fabricating a duplicate of whatever
	// the caller meant to route with no error and no warning (westlands
	// cr-ahjgr: five `gc sling <target> gcg--…` calls, five duplicate beads).
	// Refuse loudly instead, the way multi-line inline text does above.
	//
	// This sits AFTER the store probe deliberately. A reserved prefix is only an
	// ADVISORY on work stores (config.ReservedPrefixWarnings warns;
	// config.ValidateRigs does not reject), so a work store can legitimately
	// hold an id inside the class namespace — and when the probe above found it
	// there, it is routed, exactly as before. Only an id that no reachable store
	// holds reaches this refusal.
	if prefix, ok := reservedClassPrefixForID(beadOrFormula); ok && isBeadIDCandidate(beadOrFormula) {
		return false, false, fmt.Errorf("%q is in the reserved %q coordination-class namespace, which only a relocated class binding mints (workflow steps, mail, sessions, orders, nudges) — refusing to create a bead titled %q; gc sling routes work-ledger beads, and a coordination bead is driven by its own machinery rather than slung by hand", beadOrFormula, prefix+"-", beadOrFormula)
	}
	if dryRun {
		return false, true, nil
	}
	return true, false, nil
}

// reservedClassPrefixForID returns the reserved coordination-class id prefix
// whose namespace holds id (e.g. "gcg" for "gcg--9223372036854775645"), and
// whether any does. It checks the full namespace union — mint and auxiliary
// prefixes (e.g. "gcnq") — not just the per-class mint prefix.
//
// Membership is storeref.IDInNamespace — the same predicate
// storeref.ClassCandidates gates the by-id class route on — so this answers for
// exactly the id set a class binding could own. Re-deriving the prefix with the
// sling.BeadPrefix heuristic instead would answer the question a second time and
// disagree: that heuristic only recovers "gcg" from a numeric or hash-shaped
// suffix, so a descriptive id in the same namespace would slip past.
//
// Both grep-half hits are marked here rather than baselined: this answers a
// create-or-refuse question about a TITLE, resolves no store, owns no leg and
// routes nothing, so it is not the fan-out the ratchet exists to catch — and the
// baseline is shrink-only by design, which makes the line marker the route for a
// reviewed new site, the way cmd/gc/api_state.go marks its configured-prefix scan.
func reservedClassPrefixForID(id string) (string, bool) {
	for _, prefix := range config.AllReservedClassPrefixes() { // residency:allow — reads the reserved-prefix namespace union to name a refusal; it enumerates no store and resolves no owner
		if storeref.IDInNamespace(id, prefix) { // residency:allow — the resolver's own predicate, reused verbatim so this cannot disagree with the class route
			return prefix, true
		}
	}
	return "", false
}

// isBeadIDCandidate reports whether s has the shape of a potential bead ID:
// no whitespace, starts with a letter, contains only letters, digits, hyphens,
// underscores, and dots, and has at least one hyphen. Used to gate the store
// probe before falling back to inline-text creation.
func isBeadIDCandidate(s string) bool {
	if s == "" || strings.ContainsAny(s, " \t\n") {
		return false
	}
	first := s[0]
	if (first < 'a' || first > 'z') && (first < 'A' || first > 'Z') {
		return false
	}
	hasDash := false
	for _, c := range s {
		switch {
		case c == '-':
			hasDash = true
		case c == '_' || c == '.':
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		default:
			return false
		}
	}
	return hasDash
}

func looksLikeInlineText(cfg *config.City, beadOrFormula string) bool {
	return !looksLikeBeadID(beadOrFormula) && !looksLikeConfiguredBeadID(cfg, beadOrFormula)
}

func looksLikeConfiguredBeadID(cfg *config.City, s string) bool {
	return sling.LooksLikeConfiguredBeadID(cfg, s)
}

// rigPrefixForAgent returns the effective bead prefix for the rig that an
// agent belongs to. City-wide agents (Dir="") return "" (exempt from cross-rig
// checks). Returns "" if no matching rig is found (best-effort skip).
func rigPrefixForAgent(a config.Agent, cfg *config.City) string {
	if a.Dir == "" {
		return ""
	}
	for i := range cfg.Rigs {
		if cfg.Rigs[i].Name == a.Dir {
			return strings.ToLower(cfg.Rigs[i].EffectivePrefix())
		}
	}
	return ""
}

// checkCrossRig returns a non-empty error message if a bead's rig prefix
// doesn't match the target agent's rig prefix. Returns "" when the check
// passes or can't be performed (missing prefix, city-wide agent, no rig).
// Delegates to sling.CheckCrossRig so the dry-run preview and the real
// enforcement path can never disagree on the wording again.
func checkCrossRig(beadID string, a config.Agent, cfg *config.City) string {
	return sling.CheckCrossRig(beadID, a, cfg)
}

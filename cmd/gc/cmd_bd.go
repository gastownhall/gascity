package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/spf13/cobra"
)

// bdSilentFallbackExitCode is the exit code gc bd emits when it detects
// that bd silently fell back to on-disk auto-import mode (managed Dolt
// unreachable). Distinct from bd's own exits so operators and CI can
// tell the loud-fail apart from a real bd error. Covers both the
// bd update path (gastownhall/gascity#2080) and the bd close path
// (gastownhall/gascity#2079) because both subcommands flow through doBd.
const bdSilentFallbackExitCode = 4

const bdSilentFallbackUserMessage = "gc bd: managed Dolt unreachable; bd fell back to on-disk auto-import mode. If this command wrote data, that write was NOT persisted. Restart the managed Dolt server (or check connectivity) and retry. (See gastownhall/gascity#2080.)"

// bdDoltStartConflictUserMessage is appended (bd's own output is left
// intact) when bd's error output suggests running `bd dolt start` to
// recover from an unreachable managed Dolt server. That command starts a
// second, unmanaged Dolt server that conflicts with gc's own managed server
// on the same data directory, so gc bd points at the gc-managed remedy
// instead. See gastownhall/gascity#1374.
const bdDoltStartConflictUserMessage = "gc bd: bd suggested \"bd dolt start\" to recover, but that starts a second, unmanaged Dolt server that will conflict with gc's managed server on the same data directory. Run \"gc start\" (or \"gc dolt restart\") to restart the managed Dolt server instead, then retry. (See gastownhall/gascity#1374.)"

// bdStderrScanLimit caps how much of bd's stderr gc retains to scan for the
// silent-fallback marker. bd emits the marker pair while opening the store —
// before it runs the subcommand — so the marker, when present, always lands
// within the first chunk of stderr. Capping the retained prefix keeps memory
// bounded for bd subcommands that stream large stderr output.
const bdStderrScanLimit = 64 << 10 // 64 KiB

// headLimitedWriter retains only the first limit bytes written to it and
// discards the rest, so scanning bd's stderr for the silent-fallback marker
// never holds an unbounded copy of the stream. It always reports a full
// write so it is safe as an io.MultiWriter sink.
type headLimitedWriter struct {
	buf   []byte
	limit int
}

func (w *headLimitedWriter) Write(p []byte) (int, error) {
	if room := w.limit - len(w.buf); room > 0 {
		if len(p) < room {
			room = len(p)
		}
		w.buf = append(w.buf, p[:room]...)
	}
	return len(p), nil
}

func (w *headLimitedWriter) String() string { return string(w.buf) }

func newBdCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bd [bd-args...]",
		Short: "Run a bd command in the correct rig directory",
		Long: `Run a bd command routed to the correct rig directory.

When beads belong to a rig (not the city root), bd must run from the
rig directory to find the correct .beads database. This command resolves
the rig automatically from the --rig flag or by detecting the bead prefix
in the arguments.

Use --rig <name> to pin a specific rig store, or --city <path> to pin the
city (HQ) store. An explicit --city is a true scope override: it forces the
city store and disables rig auto-detection (GC_RIG, cwd, bead prefix), so a
deliberate city-scoped query is never silently downgraded to a rig store.

On a city that serves a coordination class from its own [storage] binding,
a by-id read or write of a bead that binding owns is answered in process
from the binding, not by bd against a work store that does not hold it.
--rig is refused for those beads rather than ignored or honored: it names a
work scope, and a relocated class is not partitioned by rig, so there is
nothing to narrow within. Drop --rig for a class-owned id. Auto-detected
scope (GC_RIG, -C, cwd) is unaffected, and --city still selects which city's
binding answers.

"gc bd ready" is refused outright on such a city, whatever arguments it is
given, and so is "gc bd list --ready", which bd documents as the same
semantics: both compute a frontier over one ledger and take no selector that
could reach another, so the answer is the work-class subset of the city's
ready set with no way to tell. Use "gc ready", which federates every store
the city spreads work across. It is flag-compatible with the "bd ready"
invocation the generated work query builds, not with all of "bd ready" —
"gc ready --help" lists what it takes. A city that relocates no class is
unaffected.

All arguments after "gc bd" are forwarded to bd unchanged, with two
exceptions. A "list" that filters on the wisps (ephemeral) tier —
"--type=molecule", "--type=wisp", "--mol-type", "--wisp-type" — also gets
"--include-infra". bd skips that tier on any list without the flag, so those
filters would otherwise return [] and exit 0 on a ledger full of live
molecules. Every other list is forwarded as written. A ready frontier —
"ready", or "list --ready" — also gets "--exclude-type=session" and
"--exclude-label=order-tracking". gc's per-agent session beads and per-run
order-tracking beads are open, unassigned and unblocked for their whole
lifetime, so bd would list them as claimable work; claiming or closing one
edits the reconciler's own state. Each exclusion is dropped when the argv
already names what it would hide ("--type session", "--label
order-tracking") or already excludes it. The label exclusion is also
dropped when "--skip-labels" is set, which bd will not combine with
"--exclude-label". "heartbeat
<issue-id>" forwards to bd's native heartbeat, which refreshes the claim's
lease and fails loudly when the caller no longer owns it. "show <id>
--watch" (or "show --current --watch", or the "view" alias) is served by gc
on two kinds of scope: one that uses bd's proxied-server transport (the
default for a new city), where bd refuses watch mode, and one whose store bd
reaches over http, where enterprise bd refuses it and OSS bd would poll the
shared server every 2 seconds. gc re-runs "bd show" every 2 seconds on a
proxied scope and every 10 to 12 seconds on an http scope, and redraws when
the bead's status or update time changes, until Ctrl+C. A failing read is
reported once, with bd's error; the last view stays up and the wait between
reads doubles, up to 5 minutes, until a read succeeds, which is reported
too. Like bd's own watch, it renders the plain form and ignores show's
display flags (--json, --short, --long, --refs, --children). gc adds one
subcommand of its own: "release-if-current <issue-id> <assignee>", which
conditionally resets an in-progress assignment only when the bead still has
that assignee. It is routed by the issue id, as "show" and "update" are; the
assignee never selects the store. It prints "released" when it cleared the
assignment and "skipped" when that store holds the bead under another
assignee or status, and exits 1 when that store does not hold the bead.

gc bd forces BD_EXPORT_AUTO=false to prevent bd's git auto-export hook
from wedging the wrapper after printing command output. To write a JSONL
snapshot, run "gc bd export".`,
		Example: `  gc bd --rig my-project list
  gc bd --rig my-project create "New task"
  gc bd show my-project-abc          # auto-detects rig from bead prefix
  gc bd list --rig my-project -s open
  gc bd --city /path/to/city list    # pins the city (HQ) store, no rig auto-detect
  gc bd heartbeat my-project-abc     # refresh the claim lease you hold
  gc bd release-if-current my-project-abc worker-1`,
		DisableFlagParsing: true,
		RunE: func(_ *cobra.Command, args []string) error {
			// Plumb doBd's numeric exit code through exitForCode so the
			// process exit code matches the documented contract above
			// (bdSilentFallbackExitCode = 4) and bd's own exit codes are
			// preserved. Returning errExit on any non-zero would collapse
			// every code to 1 and defeat the operator/CI signal the loud-
			// fail was meant to provide.
			return exitForCode(doBd(args, stdout, stderr))
		},
	}
	return cmd
}

// bdBeadExists reports whether a bead ID resolves in a candidate store. It is
// called only to decide which store a bd invocation is scoped to, so it takes
// the city config the caller already loaded: without it, every candidate probe
// re-loaded the whole city config inside the store open.
var bdBeadExists = func(cityPath string, cfg *config.City, target execStoreTarget, beadID string) bool {
	store, err := openStoreAtForCityWithConfig(target.ScopeRoot, cityPath, cfg)
	if err != nil {
		return false
	}
	bead, err := store.Get(beadID)
	return err == nil && strings.TrimSpace(bead.ID) != ""
}

func bdCommandEnv(cityPath string, cfg *config.City, target execStoreTarget) ([]string, error) {
	var overrides map[string]string
	var err error
	if target.ScopeKind == "rig" {
		overrides, err = bdRuntimeEnvForRigWithError(cityPath, cfg, target.ScopeRoot)
	} else {
		overrides, err = bdRuntimeEnvWithError(cityPath)
	}
	if err != nil {
		return nil, err
	}
	if target.ScopeKind != "rig" {
		overrides["GC_RIG"] = ""
		overrides["GC_RIG_ROOT"] = ""
		overrides["BEADS_DIR"] = filepath.Join(target.ScopeRoot, ".beads")
	}
	overrides["GC_STORE_ROOT"] = target.ScopeRoot
	overrides["GC_STORE_SCOPE"] = target.ScopeKind
	overrides["GC_BEADS_PREFIX"] = target.Prefix
	applyExportSuppressionEnv(overrides)
	// bd may invoke gc again through its provider/lifecycle hooks. Pin those
	// recursive calls to this exact executable rather than inheriting an
	// ambient GC_BIN or resolving an unrelated gc from PATH.
	executable, err := resolveBdInvokingGCBinary()
	if err != nil {
		return nil, err
	}
	overrides["GC_BIN"] = executable
	return mergeRuntimeEnv(os.Environ(), overrides), nil
}

func resolveBdInvokingGCBinary() (string, error) {
	executable, err := resolveInvokingExecutable()
	if err != nil {
		return "", fmt.Errorf("resolve invoking gc executable: %w", err)
	}
	if !filepath.IsAbs(executable) {
		return "", fmt.Errorf("invoking gc executable %q is not absolute", executable)
	}
	// canonical-path-exception: existence/resolvability only, not comparison
	// preparation. GC_BIN pins the physical executable bd re-invokes, so an
	// unresolvable path must be an error, never a lexical fallback
	// (TestLoadBearingGCBinPinsStayStrict).
	canonical, err := filepath.EvalSymlinks(executable)
	if err != nil {
		return "", fmt.Errorf("canonicalize invoking gc executable: %w", err)
	}
	info, err := os.Stat(canonical)
	if err != nil {
		return "", fmt.Errorf("stat invoking gc executable: %w", err)
	}
	if !info.Mode().IsRegular() || !fsys.IsExecutable(info) {
		return "", fmt.Errorf("invoking gc executable %q is not an executable regular file", canonical)
	}
	return canonical, nil
}

// pinBdGCEnvironment replaces ambient GC_BIN with the physical invoking
// executable before the beads runner merges the child environment.
func pinBdGCEnvironment(env map[string]string) error {
	gcBin, err := resolveBdInvokingGCBinary()
	if err != nil {
		return err
	}
	env["GC_BIN"] = gcBin
	return nil
}

// bestEffortBdGCBinaryWarning fires once per process.
var bestEffortBdGCBinaryWarning sync.Once

// pinBdGCEnvironmentBestEffort is pinBdGCEnvironment for the legacy managed
// path, where main never set GC_BIN for gc's own bd invocations at all.
//
// The strict resolver refuses when the physical path behind os.Executable() is
// gone — a Homebrew/Nix upgrade that removed the old store or Cellar directory a
// still-running supervisor resolved through. Making that refusal fatal for every
// bd runner turned an upgrade into a supervisor whose session reconciler, store
// opens, health, recover and its own SIGTERM shutdown all fail until restart,
// leaving the managed Dolt unstopped. Where GC_BIN is load-bearing — the bd
// store bridge's hook callbacks, and provider-owned scopes where bd re-invokes
// gc — the refusal stays; here the pin degrades to main's own fallback chain and
// says so once.
func pinBdGCEnvironmentBestEffort(env map[string]string) {
	if env == nil {
		return
	}
	gcBin, err := resolveBdInvokingGCBinary()
	if err == nil {
		env["GC_BIN"] = gcBin
		return
	}
	bestEffortBdGCBinaryWarning.Do(func() {
		log.Printf("gc: cannot canonicalize the invoking gc executable (%v); bd callbacks will use the ambient GC_BIN or PATH gc until this process restarts", err)
	})
	if fallback := bestEffortInvokingGCBinary(); fallback != "" {
		env["GC_BIN"] = fallback
	}
}

// bestEffortInvokingGCBinary reproduces the fallback chain this branch replaced:
// the absolute path os.Executable() reports, then a gc on PATH, then nothing at
// all — in which case the caller leaves whatever GC_BIN the environment already
// carries.
//
// Each link has to name a binary that still runs. gc-beads-bd.sh treats any
// non-empty GC_BIN as authoritative (resolve_gc_helper_bin), and its
// require_executable_gc_bin guard refuses one that is not executable before
// any side effect: stop and shutdown clear it and continue on the script's
// shell-native fallbacks, and every other operation dies. Handing it the
// removed path the strict resolver just rejected therefore turns a recover
// that would have completed through those fallbacks into a refusal. An empty
// GC_BIN is the better answer than a dead one.
func bestEffortInvokingGCBinary() string {
	if executable, err := resolveInvokingExecutable(); err == nil && filepath.IsAbs(executable) && runnableGCBinary(executable) {
		return executable
	}
	if found, err := exec.LookPath("gc"); err == nil && runnableGCBinary(found) {
		return found
	}
	return ""
}

// runnableGCBinary reports whether path still names an executable file. Stat
// follows symlinks, so a link whose target an upgrade removed is refused too.
func runnableGCBinary(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && fsys.IsExecutable(info)
}

func warnExternalBdOverrideDrift(stderr io.Writer, cityPath string, target execStoreTarget) {
	resolved, ok, err := canonicalScopeDoltTarget(cityPath, target.ScopeRoot)
	if err != nil || !ok || !resolved.External {
		return
	}
	var drift []string
	if host := strings.TrimSpace(os.Getenv("GC_DOLT_HOST")); host != "" && host != strings.TrimSpace(resolved.Host) {
		drift = append(drift, fmt.Sprintf("GC_DOLT_HOST=%s (canonical %s)", host, strings.TrimSpace(resolved.Host)))
	}
	if port := strings.TrimSpace(os.Getenv("GC_DOLT_PORT")); port != "" && port != strings.TrimSpace(resolved.Port) {
		drift = append(drift, fmt.Sprintf("GC_DOLT_PORT=%s (canonical %s)", port, strings.TrimSpace(resolved.Port)))
	}
	if len(drift) == 0 {
		return
	}
	_, _ = fmt.Fprintf(stderr, "gc bd: warning: ignoring ambient Dolt host/port override for external target: %s\n", strings.Join(drift, ", "))
}

// rewriteBdHeartbeatArgs validates the `heartbeat <issue-id> [flags]`
// subcommand and forwards it to bd's NATIVE heartbeat, which pushes the
// claim's lease_expires_at forward and fails loudly when the caller no
// longer owns the claim (reclaimed lease, closed issue). gc used to rewrite
// this into `update <issue-id> --set-metadata gc.last_heartbeat_at=<now>` —
// a write nothing reads — which reported success while leaving the lease
// untouched, so a worker's claim could go stale mid-task under a green
// heartbeat (dip-wdt5aq). The id is validated here so a malformed id never
// reaches bd's prefix-based rig auto-detection.
//
// The verb is located with bdflags.SplitGlobalFlags, the same lookup every
// other verb-keyed guard in this file uses, so a leading global flag (`gc bd
// --json heartbeat <id>`) does not skip this check the way a literal
// bdArgs[0] match would. Both bd's native verb and its "hb" alias
// (allowlisted to heartbeat on a split city, bd_split_allowlist.go) are
// recognized. Args whose verb is neither pass through unchanged.
//
// -h/--help is passed through unchanged wherever it appears after the verb,
// so bd shows its own help instead of this usage error. Otherwise the first
// argument after the verb that does not start with "-" is taken as the id
// and validated as before; bd's own flags (--json, --actor, -q, ...),
// before or after the id, are forwarded unchanged. A missing id (no
// non-flag argument at all — e.g. a bare flag standing in for it) or a
// malformed one (empty, or containing whitespace) is still refused, as is
// more than one bare positional (e.g. a stray extra argument), which is not
// a flag bd's own heartbeat usage accepts.
func rewriteBdHeartbeatArgs(bdArgs []string) ([]string, error) {
	verb, rest := bdflags.SplitGlobalFlags(bdArgs)
	if verb != "heartbeat" && verb != "hb" {
		return bdArgs, nil
	}
	for _, arg := range rest {
		if arg == "-h" || arg == "--help" {
			return bdArgs, nil
		}
	}
	positionals := bdflags.Positionals("heartbeat", rest)
	// A bead id never contains whitespace; reject any (leading, trailing, or
	// internal) rather than forwarding a malformed id that would break bd's
	// prefix-based rig auto-detection. Also reject a missing id (no
	// positional, or more than one — heartbeat takes exactly one) and
	// flag-shaped args standing in for it.
	if len(positionals) != 1 || positionals[0] == "" ||
		strings.IndexFunc(positionals[0], unicode.IsSpace) >= 0 {
		return nil, fmt.Errorf("usage: gc bd heartbeat <issue-id>")
	}
	return bdArgs, nil
}

// bdRigQualifiedMetadataRefusal refuses an outgoing lease owner or route target
// whose rig segment is absent from the loaded city configuration. These values
// are opaque to bd, so gc bd is the common admission boundary for stale and
// external writers.
//
// Actor names without a slash remain compatible: historic dotted identities
// are provenance, not rig-qualified routes. Both bd metadata spellings are
// examined so --metadata cannot bypass the --set-metadata guard. Inputs this
// preflight cannot interpret exactly are refused before bd can mutate state.
//
// An `@file` body is read — relative to scopeRoot, the directory bd runs in —
// and validated like an inline one; a file that cannot be read is refused.
// bd reads a file only for a value that starts with "@", and reads the path
// after it as written, spaces included, so that is the path read here; a
// space-padded "@", which bd rejects as JSON, is read with the spaces trimmed.
func bdRigQualifiedMetadataRefusal(cfg *config.City, scopeRoot string, bdArgs []string) (string, bool) {
	verb, args := bdflags.SplitGlobalFlags(bdArgs)
	// bd registers `new` as an alias for `create` (bd create --help: "Aliases:
	// create, new"), so the alias has to reach the same admission check AND the
	// same flag manifest. Normalizing here covers both, because those are the
	// only two things verb is read for. The gate alone would not: bdflags keys
	// its manifests under the canonical verb only and performs no alias
	// normalization, so ValueFlags("new") is nil, and an empty manifest steps
	// over no value — the failure mode globalValueFlags' doc comment calls
	// load-bearing.
	if verb == "new" {
		verb = "create"
	}
	if verb != "create" && verb != "update" {
		return "", false
	}
	valueFlags := bdflags.ValueFlags(verb)
	configuredRigs := make(map[string]struct{}, len(cfg.Rigs))
	for _, rig := range cfg.Rigs {
		configuredRigs[rig.Name] = struct{}{}
	}

	validate := func(key, value string) (string, bool) {
		if key != beadmeta.LeaseOwnerMetadataKey && key != beadmeta.RoutedToMetadataKey {
			return "", false
		}
		rig, _, qualified := strings.Cut(value, "/")
		if !qualified || rig == "" {
			return "", false
		}
		if _, ok := configuredRigs[rig]; ok {
			return "", false
		}
		return fmt.Sprintf("gc bd: refusing %s=%q: rig %q is not configured in this city\n", key, value, rig), true
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		value := ""
		switch {
		case arg == "--set-metadata" || arg == "--metadata":
			if i+1 >= len(args) {
				return fmt.Sprintf("gc bd: refusing %s without a value before write\n", arg), true
			}
			i++
			value = args[i]
		case strings.HasPrefix(arg, "--set-metadata="):
			value = strings.TrimPrefix(arg, "--set-metadata=")
		case strings.HasPrefix(arg, "--metadata="):
			value = strings.TrimPrefix(arg, "--metadata=")
		default:
			if !strings.Contains(arg, "=") && valueFlags[arg] && i+1 < len(args) {
				i++
			}
			continue
		}

		if strings.HasPrefix(arg, "--set-metadata") {
			key, metadataValue, ok := strings.Cut(value, "=")
			if !ok || strings.TrimSpace(key) == "" {
				return fmt.Sprintf("gc bd: refusing malformed --set-metadata value %q before write\n", value), true
			}
			if msg, refused := validate(key, metadataValue); refused {
				return msg, true
			}
			continue
		}

		metadataJSON := strings.TrimSpace(value)
		if path, isFile := strings.CutPrefix(metadataJSON, "@"); isFile {
			if exact, ok := strings.CutPrefix(value, "@"); ok {
				path = exact
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(scopeRoot, path)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return fmt.Sprintf("gc bd: refusing --metadata %q: @file input could not be read to validate it before write: %v\n", value, err), true
			}
			metadataJSON = string(data)
		}
		var metadata map[string]json.RawMessage
		if err := json.Unmarshal([]byte(metadataJSON), &metadata); err != nil {
			return fmt.Sprintf("gc bd: refusing malformed --metadata value before write: %v\n", err), true
		}
		for key, rawValue := range metadata {
			if key != beadmeta.LeaseOwnerMetadataKey && key != beadmeta.RoutedToMetadataKey {
				continue
			}
			var metadataValue string
			if err := json.Unmarshal(rawValue, &metadataValue); err != nil {
				return fmt.Sprintf("gc bd: refusing non-string %s before write\n", key), true
			}
			if msg, refused := validate(key, metadataValue); refused {
				return msg, true
			}
		}
	}
	return "", false
}

func doBd(args []string, stdout, stderr io.Writer) int {
	cityName, rigName, bdArgs := extractBdScopeFlags(args)

	// From here on the passthrough only reads the city config, so the guards
	// and env builders below share one composed load instead of each walking
	// the packs again (see invocationConfigMemo for which loads it answers).
	defer beginInvocationConfigMemo()()

	bdArgs, err := rewriteBdHeartbeatArgs(bdArgs)
	if err != nil {
		fmt.Fprintf(stderr, "gc bd: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// A `list` that filters on the wisps tier reaches that tier only with
	// --include-infra; without it bd answers [] and exit 0 on a ledger full of
	// molecules. See bd_wisp_tier.go.
	bdArgs = rewriteBdWispTierArgs(bdArgs)

	// A ready frontier (`ready`, or `list --ready`) hides gc's own session and
	// order-tracking beads, which bd would otherwise list as claimable work.
	// See bd_ready_internal.go.
	bdArgs = rewriteBdReadyInternalArgs(bdArgs)

	// Refuse a dropped --set-metadata pair before any store work, so nothing is
	// written and the exit code is honest. bd applies the subset and exits 0.
	if msg, mistyped := mistypedMetadataPairRefusal(bdArgs); mistyped {
		fmt.Fprint(stderr, msg) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Assignee shape guard (crn-23jqc): refuse a non-empty --assignee value
	// with an empty rig or role segment (e.g. "cairn/", "/pm", "a//b") before
	// it reaches bd. Such a value is invisible to both --assignee=<role>
	// exact matching and --unassigned matching, so a bead written with it
	// becomes silently unreachable by every agent. "" (clear) is unaffected.
	// Pure argv analysis with no store dependency, so it runs here alongside
	// its sibling refusal — ahead of the by-ID class route, which would
	// otherwise serve the write in process and never reach a later guard.
	if msg, refused := bdAssigneeShapeRefusal(bdArgs); refused {
		fmt.Fprint(stderr, msg) //nolint:errcheck // best-effort stderr
		return 1
	}

	cityPath, err := resolveBdCity(cityName)
	if err != nil {
		fmt.Fprintf(stderr, "gc bd: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Use the full composed load (includes pack expansion + site
	// binding overlay) so migrated rigs (path only in .gc/site.toml)
	// resolve to their bound path. A raw config.Load here would make
	// every already-migrated rig look unbound and fail the new guard
	// in resolveBdScopeTarget / bdRigScopeTarget. The passthrough loader
	// is that same composition without the builtin readiness pass; see
	// loadCityConfigForBdPassthrough.
	cfg, err := loadBdPassthroughConfig(cityPath, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "gc bd: loading config: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	target, err := resolveBdScopeTarget(cfg, cityPath, rigName, bdArgs, cityName != "", stderr)
	if err != nil {
		fmt.Fprintf(stderr, "gc bd: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// A qualified //NAME/ID operand and the root -R/--remote name another bd
	// service, and gc bd acts on this city's store only: refuse them on every
	// city before any guard below reads an id or runs bd
	// (bd_qualified_operand.go). A bead id never starts with // or -, so the
	// write-id guard below never reads one that does.
	split := workStoreClassHolds(cfg) != nil
	nonExact := false
	scopeInventory := sync.OnceValues(func() (*bdflags.Inventory, error) {
		adm, err := bdSplitInventoryResolver(cityPath, cfg, target)
		nonExact = err == nil && adm.inv != nil && !adm.exact()
		return bdGuardInventory(adm, err, bdArgs)
	})
	if msg, refused := bdOtherServiceRefusal(bdArgs, split, scopeInventory); refused {
		fmt.Fprintln(stderr, msg) //nolint:errcheck // best-effort stderr
		return 1
	}
	// A non-exact admission proves the pinned tree only for what a split
	// city's gc bd forwards and routes through, and a split city refuses
	// every other command. Elsewhere gc bd forwards every command, so such a
	// binary also gets the conservative scans a binary no pin matches gets.
	if nonExact && !split {
		if msg, refused := bdOtherServiceRefusal(bdArgs, split, nil); refused {
			fmt.Fprintln(stderr, msg) //nolint:errcheck // best-effort stderr
			return 1
		}
	}
	// The write guard and the close gate read argv through bdGuardArgsFor
	// (bd_guard_verb.go): the canonical verb first, whatever alias, leading
	// global flags or command flags before the verb argv uses. bd itself
	// still runs bdArgs.
	guardArgs := bdGuardArgsFor(bdArgs, scopeInventory)
	if ids, ok, _ := bdMutationWriteIDs(guardArgs); ok && slices.ContainsFunc(ids, bdNotABeadID) {
		fmt.Fprintln(stderr, bdQualifiedOperandRefusalMsg) //nolint:errcheck // best-effort stderr
		return 1
	}
	if _, _, ok, err := parseBdReleaseIfCurrentArgs(bdArgs); ok && err != nil {
		fmt.Fprintf(stderr, "gc bd: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// A `--metadata @file` is read once, here, and every check below and bd
	// read that private copy (bd_metadata_file_pin.go).
	bdArgs, unpinMetadata, err := bdPinMetadataFiles(target.ScopeRoot, bdArgs)
	if err != nil {
		fmt.Fprintf(stderr, "gc bd: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	defer unpinMetadata()
	// The flag guards (the dropped-pair and assignee-shape refusals above,
	// and the rig-qualified metadata refusal) read the argv as bd does as
	// well, now that the inventory of the bd about to run is known: a flag
	// written before the verb is read as it is after it
	// (bd_flag_guards.go).
	if msg, refused := bdFlagGuardRefusal(cfg, target.ScopeRoot, bdArgs, scopeInventory); refused {
		fmt.Fprint(stderr, msg) //nolint:errcheck // best-effort stderr
		return 1
	}

	// `gc bd sql`, `gc bd query` and the selector verbs (`list`, `search`) are
	// passthroughs to bd, and bd answers about the bd ledger only. On a split
	// city a read that names a relocated class's beads comes back empty and exit
	// 0 — a confident wrong answer, and the one that reported live molecule roots
	// as missing. A frontier read (`gc bd ready`, or `gc bd list --ready`, which
	// runs the same query) is refused on the same seam for a different reason:
	// its whole result set is short by the relocated class whatever the argv.
	// Refuse both here, where the class routing is known; bd cannot know a class
	// was relocated.
	if msg, blind := bdSQLRelocatedClassRefusal(cfg, bdArgs); blind {
		if !bdRelocatedClassOverrideEnabled() {
			fmt.Fprintf(stderr, "gc bd: %s.%s\n", msg, bdRelocatedClassEscapeHint(bdRelocatedClassInvocationComputesFrontier(bdArgs))) //nolint:errcheck // best-effort stderr
			return 1
		}
		// Overridden, but never silently: the operator asked for a read this
		// ledger cannot answer by class, so the reason it would have been
		// refused travels with the result they are about to trust.
		fmt.Fprintf(stderr, "gc bd: %s is set; running anyway: %s\n", bdRelocatedClassOverrideEnvVar, msg) //nolint:errcheck // best-effort stderr
	}
	// The same split, on the write side. `gc bd create` is a passthrough too, and
	// bd writes the work ledger only, so a create whose SHAPE belongs to a
	// relocated class strands the bead in a ledger that class is never read from
	// — silently, because bd did what it was asked and exited 0. Placement is
	// impossible here (only argv crosses to the subprocess), so the create is
	// refused before anything is written and the refusal names the gc-native
	// command that mints it correctly.
	//
	// The read override above deliberately does not reach this arm: it exists
	// because the read scan classifies ambiguous TEXT and a refused read can be
	// re-run, while a stranded mint leaves a row under the wrong prefix that no
	// later read finds and no migration moves.
	//
	// It runs before the by-id door rather than after because the two answer
	// different questions and cannot shadow each other: this arm reads the
	// prospective bead's CLASS and never an addressed id, so a create that names
	// a relocated bead in --parent still reaches the ownership refusal, which
	// names that bead. When both are true the mint is what has to be stopped.
	if msg, stranded := bdRelocatedClassCreateRefusal(cfg, target.ScopeRoot, bdArgs); stranded {
		fmt.Fprintf(stderr, "gc bd: %s\n", msg) //nolint:errcheck // best-effort stderr
		return 1
	}
	// A by-ID operation whose subject a relocated class owns is answered in
	// process, from the binding that class is served from, and never handed to
	// the subprocess — which opens the work workspace and cannot see the bead.
	// It runs BEFORE the release-if-current arm below because that arm resolves
	// only the work scope: on a split city it would release against the ledger
	// the bead was moved off. See cmd_bd_by_id.go.
	//
	// rigName is the explicit --rig, and it travels because the WORK scope this
	// function just resolved and the class binding are two different ledgers: a
	// class-owned subject under an explicit --rig is refused rather than served
	// from a store the operator did not name. Auto-detected scope (GC_RIG, -C,
	// cwd) is resolved inside resolveBdScopeTarget and deliberately does not
	// travel — see refuseRigScopedClassOwnedTarget.
	if code, handled := maybeRouteBdByID(cityPath, rigName, bdArgs, stdout, stderr); handled {
		return code
	}
	if id, expectedAssignee, ok, err := parseBdReleaseIfCurrentArgs(bdArgs); ok || err != nil {
		if err != nil {
			fmt.Fprintf(stderr, "gc bd: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		return doBdReleaseIfCurrent(cityPath, cfg, target, id, expectedAssignee, stdout, stderr)
	}

	// The class-must-not-flip guard (class_flip_guard.go). On a split city the
	// work store holds work beads only, and bd would write whatever it is told:
	// `update --add-label wisp`, `label add <id> gc:session`, `update --type
	// message`, or an `import` of an archive taken before the split each turn
	// work-store rows into infrastructure-class rows in place, and one such row
	// is invisible to its class readers until it is repaired. It
	// runs after the by-id door (maybeRouteBdByID), which serves or refuses
	// the binding residents it probes: the subjects of a served verb, a write
	// mutation, a by-id read or a subject-table verb (bdByIDSubjectTable),
	// and every reserved-prefix id an argv OUTSIDE that table addresses. It
	// does not probe a non-subject position of a table verb (comment text, a
	// `dep remove` target, a label), nor a work-prefixed id in an argv no
	// scanner reduces to subjects (a verb in no table, a flag outside the
	// manifest), so such an argv can reach this guard naming a binding
	// resident; the guard does not decide residence (bdClassFlipGuard). A
	// single-store city holds every class in its one store and the guard
	// passes everything through unchanged.
	var classGuardStore beads.Store
	classGuard := bdClassFlipGuard(cfg, target.ScopeRoot, bdArgs, bdClassGuardDeps{
		stdin: os.Stdin,
		admission: func() (bdSplitAdmission, error) {
			return bdSplitInventoryResolver(cityPath, cfg, target)
		},
		held: func(ids []string) (map[string]bool, error) {
			return bdHeldByBinding(cityPath, ids)
		},
		bindingDependents: func(ids []string) (map[string][]string, error) {
			return bdBindingDependents(cityPath, ids)
		},
		endpoints: func(ids []string) map[string]bdReadResult {
			return bdReadEdgeEndpoints(cityPath, cfg, target.ScopeRoot, ids)
		},
		templates: func() ([]beads.Bead, error) {
			if classGuardStore == nil {
				classGuardStore = bdWriteGuardStore(target.ScopeRoot, cityPath, cfg)
			}
			return classGuardStore.List(beads.ListQuery{Label: "template", IncludeClosed: true, AllowScan: true})
		},
		bdRead: func(args ...string) ([]byte, error) {
			return bdGuardRead(cityPath, cfg, target, args)
		},
		read: func(id string) (beads.Bead, bdReadResult) {
			if classGuardStore == nil {
				classGuardStore = bdWriteGuardStore(target.ScopeRoot, cityPath, cfg)
			}
			bead, err := classGuardStore.Get(id)
			switch {
			case err == nil:
				return bead, bdReadFound
			case errors.Is(err, beads.ErrIDCollision):
				// bd resolved the id to a different bead: never a not-found.
				return beads.Bead{}, bdReadCollision
			case errors.Is(err, beads.ErrNotFound):
				return beads.Bead{}, bdReadNotFound
			default:
				return beads.Bead{}, bdReadFailed
			}
		},
	})
	if classGuard.refusal != "" {
		fmt.Fprintf(stderr, "%s\n", classGuard.refusal) //nolint:errcheck // best-effort stderr
		recordBdSplitRefusal(cityPath, target.ScopeRoot, bdArgs, classGuard)
		return 1
	}
	if classGuard.cleanup != nil {
		defer classGuard.cleanup()
	}
	if classGuard.notice != "" {
		fmt.Fprint(stderr, classGuard.notice) //nolint:errcheck // best-effort stderr
	}
	bdArgs = classGuard.args
	// The class guard consumes gc's own flags (--gc-allow-dangling-edges) and
	// may rewrite the argv: the guard and the gate read the argv bd runs.
	guardArgs = bdGuardArgsFor(bdArgs, scopeInventory)

	// Disclose which store answers a read-only passthrough, so a zero-row
	// result is distinguishable from a true empty (gastownhall/gascity#5170).
	// resolveBdScopeTarget's priority chain (explicit --rig > explicit --city
	// > bead-prefix detect > -C/--directory > GC_RIG env > cwd > city)
	// silently picks a store on every one of those paths but the GC_RIG-
	// mismatch warning above; the common cwd-auto-detect case reached bd with
	// no diagnostic at all. Placed after the by-ID and release-if-current
	// arms above (rather than immediately after resolveBdScopeTarget) so it
	// names the store that actually serves the request: a class-owned `show`
	// on a split city is answered in process from the class's own binding by
	// maybeRouteBdByID, not from target, and disclosing target there would be
	// wrong for that one read. This is stderr-only and additive — bd's own
	// stdout (human or --json) is untouched, and it never changes the exit
	// code, matching the disclosure style #5162/#5167 established for the
	// sibling relocated-class invariant.
	if verb, _, ok := bdRelocatedClassVerb(bdArgs); ok && bdScopeDisclosureVerbs[verb] {
		fmt.Fprintf(stderr, "gc bd: answering from the %s store\n", scopeLabel(target)) //nolint:errcheck // best-effort stderr
	}

	if provider := rawBeadsProviderForScope(target.ScopeRoot, cityPath); !providerUsesBdStoreContract(provider) {
		fmt.Fprintf(stderr, "gc bd: only supported for bd-backed beads providers (resolved %q for %s)\n", provider, target.ScopeRoot) //nolint:errcheck // best-effort stderr
		if hint := bdProviderMismatchHint(target.ScopeRoot, provider); hint != "" {
			fmt.Fprintf(stderr, "  hint: %s\n", hint) //nolint:errcheck // best-effort stderr
		}
		return 1
	}

	// Pre-flight exact-ID guard for write-mutating subcommands (gcy-g4o).
	// bd's fuzzy/substring resolver can silently match a longer ID that
	// contains the supplied ID as a substring (e.g. "gcy-dv7" → "gcy-wisp-dv78").
	// Verify via BdStore.Get — which already enforces an exact-ID match —
	// before forwarding any mutation to the bd subprocess. The read goes
	// through the scope's bd front door (bdWriteGuardStore), never a native
	// store: only bd's own resolver can show the collision. A scope whose bd
	// resolves prefixed ids exactly skips the read when every id the write
	// names is prefixed, unless the write is close-shaped
	// (bdWriteGuardNeedsRead).
	//
	// Fail-closed: if the arg scanner reports ambiguity (unrecognized
	// value-consuming flag), the command is rejected rather than forwarded
	// unguarded.
	//
	// Tradeoff: only a genuine ErrIDCollision (bd returned a *different* bead
	// than requested) blocks the write. ErrNotFound and store-unavailable are
	// non-fatal — the write falls through to bd, which will produce its own
	// error if the bead truly does not exist. This preserves correctness for
	// legitimate flows (native heartbeat lease refresh, silent-fallback paths,
	// ephemeral/wisp rows, projection-lag writes) that proceed even when the
	// bead isn't yet visible through the read seam.
	//
	// Note: gc bd show (read passthrough) does NOT have this guard and still
	// substring-resolves. That is intentional — reads are non-destructive.
	//
	// guardStore/guardBeads capture the store this guard opens and the beads
	// it reads so the work-record close gate below can reuse them instead of
	// opening the store and re-fetching the same bead a second time.
	var (
		guardStore beads.Store
		guardBeads map[string]beads.Bead
	)
	if writeIDs, writeOK, ambiguous := bdMutationWriteIDs(guardArgs); writeOK {
		if ambiguous {
			fmt.Fprintf(stderr, "gc bd: cannot safely verify bead IDs (unrecognized flag in args %v); aborting to prevent substring-resolution mutation of the wrong bead\n", bdArgs) //nolint:errcheck // best-effort stderr
			return 1
		}
		if len(writeIDs) > 0 && bdWriteGuardNeedsRead(guardArgs, writeIDs, target.ScopeRoot) {
			store := bdWriteGuardStore(target.ScopeRoot, cityPath, cfg)
			guardStore = store
			guardBeads = make(map[string]beads.Bead, len(writeIDs))
			// A bulk mutation (e.g. a maintenance order closing a batch of
			// stale wisps) reads every id in one bd show instead of one or
			// two bd forks per id. Only ids bd answered exactly are
			// accepted from the batch; the rest take the exact per-id Get
			// below, which is what tells a substring collision from an
			// absent bead.
			verifyIDs := writeIDs
			if getter, ok := store.(beads.ExactBatchGetter); ok && len(writeIDs) > 1 {
				if found, unresolved, batchErr := getter.GetExactBatch(writeIDs); batchErr == nil {
					for id, bead := range found {
						guardBeads[id] = bead
					}
					verifyIDs = unresolved
				}
			}
			for _, id := range verifyIDs {
				bead, getErr := store.Get(id)
				if errors.Is(getErr, beads.ErrIDCollision) {
					// bd resolved a different bead — block the write to prevent
					// mutating the wrong bead via substring resolution.
					fmt.Fprintf(stderr, "gc bd: bead %q resolved to a different bead ID (substring collision); aborting to prevent mutating the wrong bead\n", id) //nolint:errcheck // best-effort stderr
					return 1
				}
				if getErr == nil {
					guardBeads[id] = bead
				}
				// ErrNotFound or any other error: bead may be absent, ephemeral,
				// or the read seam differs from the write seam — fall through.
				// An unavailable bd cannot verify, but must not block
				// legitimate writes; bd will error on actual problems.
			}
		}
	}

	// Work-record close gate (ADR-0009): a close routed through the SDK seam
	// must satisfy the typed work-record contract (gc.work_outcome present;
	// shipped ⇒ gc.work_commit reachable on gc.work_branch). Warn-only by default;
	// blocks the close only when GC_WORK_RECORD_ENFORCE is set. Reuses the
	// store/beads the write-ID guard above already opened and read, and the
	// config the caller already loaded.
	if runWorkRecordCloseGate(guardArgs, target.ScopeRoot, cityPath, cfg, guardStore, guardBeads, stderr) {
		return 1
	}

	reapStaleBdExportJSONL(target.ScopeRoot)
	warnExternalBdOverrideDrift(stderr, cityPath, target)

	// Resolve the same binary every other bd path in the tree resolves for
	// this scope: the city scope, any rig that inherits the city backend, and
	// any scope bound to a complete storage binding all pin the bd build that
	// speaks that backend, and the passthrough must honor the pin or it hands
	// the command to an ambient bd that rejects the bound backend. Keying on
	// the target scope rather than the city keeps a rig that overrides the
	// city backend, and owns no binding of its own, on the ambient bd its
	// runtime env already implies.
	bdPath, err := resolveBdBinaryForScope(cityPath, target.ScopeRoot)
	if err != nil {
		fmt.Fprintf(stderr, "gc bd: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	cmd := exec.Command(bdPath, bdArgs...)
	cmd.Dir = target.ScopeRoot
	cmd.Stdin = os.Stdin
	if classGuard.stdin != nil {
		// The guard read stdin to judge it (import -, batch); bd gets what
		// it read.
		cmd.Stdin = classGuard.stdin
	}
	cmd.Stdout = stdout
	// Tee stderr through a bounded head buffer alongside the operator's
	// pipe so we can scan it post-exec for bd's silent-fallback-to-on-disk
	// marker. Only stderr is teed: bd writes its auto-import banner there,
	// not to stdout. See gastownhall/gascity#2080 (update path) and #2079
	// (close path) — both go through this handoff.
	stderrScan := &headLimitedWriter{limit: bdStderrScanLimit}
	cmd.Stderr = io.MultiWriter(stderr, stderrScan)
	env, err := bdCommandEnv(cityPath, cfg, target)
	if err != nil {
		fmt.Fprintf(stderr, "gc bd: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	cmd.Env = workQueryEnvForDir(env, cmd.Dir)
	// A session closing work it claimed closes it under the identity the claim
	// recorded, so bd's assignee check passes without --force.
	cmd.Env = ownClaimCloseEnv(cmd.Env, guardArgs, guardBeads, os.Getenv)

	// bd refuses `show --watch` in proxied-server mode, the default transport
	// for a new city, and bd cannot call back into gc. gc serves the watch
	// itself there by polling plain `bd show` reads at bd's own interval. It
	// does the same on a remote (http) scope, where enterprise bd refuses
	// --watch and OSS bd would poll the server every 2s, but at the slower
	// remote interval. Every other scope keeps bd's own watch. Every bd call
	// the watch makes goes through the same trace and the same
	// silent-fallback / dolt-start stderr checks as this passthrough. See
	// cmd_bd_show_watch.go.
	if req, interval, ok := bdShowWatchServedByGC(bdArgs, cityPath, target, cmd.Env); ok {
		return serveBdShowWatch(req, &bdWatchRunner{
			bdPath: bdPath, dir: cmd.Dir, env: cmd.Env,
			cityPath: cityPath, scopeRoot: target.ScopeRoot, stderr: stderr,
		}, interval, stdout, stderr)
	}

	// A heartbeat's output is held back until bd exits: when bd refused it
	// only because the server keeps no claim leases (a Beads Cloud cell does
	// not serve issues.heartbeat), gc answers with a read-only check of the
	// claim instead of bd's refusal (bd_heartbeat_unleased.go). Any other
	// outcome is replayed exactly as bd wrote it.
	heartbeat := len(bdArgs) == 2 && bdArgs[0] == "heartbeat"
	var heartbeatStdout, heartbeatStderr bytes.Buffer
	if heartbeat {
		cmd.Stdout = &heartbeatStdout
		cmd.Stderr = io.MultiWriter(&heartbeatStderr, stderrScan)
	}

	// A plain claim's output is held back until bd exits: when the claim
	// failed for any reason but the bead's own state, gc reads the bead back,
	// and a claim that landed for the caller is answered as one rather than
	// reported as a failure the caller would walk away from
	// (claim_unknown_outcome.go). Any other outcome is replayed exactly as bd
	// wrote it.
	claimID, claimJSON, claim := bdClaimPassthrough(bdArgs)
	var claimStdout, claimStderr bytes.Buffer
	if claim {
		cmd.Stdout = &claimStdout
		cmd.Stderr = io.MultiWriter(&claimStderr, stderrScan)
	}

	traceStart := time.Now()
	runErr := cmd.Run()
	traceExit := 0
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			traceExit = exitErr.ExitCode()
		} else {
			traceExit = -1
		}
	}
	beads.TraceBDCall("go:gc-bd-passthrough", target.ScopeRoot, bdArgs, traceStart, traceExit, runErr)

	if heartbeat {
		claimReader := func() beadReader {
			if guardStore == nil {
				guardStore = bdWriteGuardStore(target.ScopeRoot, cityPath, cfg)
			}
			return guardStore
		}
		if code, answered := answerBdHeartbeatRefusal(traceExit, &heartbeatStdout, &heartbeatStderr, bdArgs[1], cmd.Env, claimReader, stdout, stderr); answered {
			return code
		}
		_, _ = stdout.Write(heartbeatStdout.Bytes())
		_, _ = stderr.Write(heartbeatStderr.Bytes())
	}

	if claim {
		readBack := func(id string) (beads.Bead, error) {
			if guardStore == nil {
				guardStore = bdWriteGuardStore(target.ScopeRoot, cityPath, cfg)
			}
			return guardStore.Get(id)
		}
		code, answered, note := answerBdClaimFailure(traceExit, &claimStdout, &claimStderr, claimID, claimJSON, cmd.Env, readBack, stdout, stderr)
		if answered {
			return code
		}
		_, _ = stdout.Write(claimStdout.Bytes())
		_, _ = stderr.Write(claimStderr.Bytes())
		if note != "" {
			_, _ = io.WriteString(stderr, note)
		}
	}

	if runErr != nil {
		if traceExit > 0 {
			if bdOutputSuggestsConflictingDoltStart(stderrScan.String()) &&
				bdScopeDoltIsGcManaged(cityPath, target.ScopeRoot) {
				fmt.Fprintln(stderr, bdDoltStartConflictUserMessage) //nolint:errcheck // best-effort stderr
			}
			return traceExit
		}
		fmt.Fprintf(stderr, "gc bd: %v\n", runErr) //nolint:errcheck // best-effort stderr
		return 1
	}

	// bd exited 0 — but if its stderr shows the silent fallback to on-disk
	// auto-import, the managed Dolt server was unreachable and any write in
	// this command was dropped (managed Gas City sets BD_EXPORT_AUTO=false;
	// see applyExportSuppressionEnv in cmd/gc/bd_env.go). Surface that as a
	// hard error instead of a misleading exit 0. One check here covers the
	// whole bd-write-persistence quad (gastownhall/gascity#2079 / #2080 /
	// #2149 / #2150) because every bd subcommand routes through this
	// handoff. A non-zero bd exit is intentionally left to the block above:
	// the existing transport-retry classifier already handles the
	// timeout+marker case, and overriding a real bd exit code here would
	// mask it. (Root cause fixed upstream in beads post-#3691; this surfaces
	// the symptom for deployments still on stable bd builds.)
	if bdOutputIndicatesSilentFallback(stderrScan.String()) {
		fmt.Fprintln(stderr, bdSilentFallbackUserMessage) //nolint:errcheck // best-effort stderr
		return bdSilentFallbackExitCode
	}

	// A close the bd subprocess just made reaches the supervisor's run views
	// only through the city event log, so announce it (bd_close_events.go).
	announceBdPassthroughCloses(cityPath, guardStore, guardBeads, guardArgs)
	return 0
}

func parseBdReleaseIfCurrentArgs(args []string) (id, expectedAssignee string, ok bool, err error) {
	if len(args) == 0 || args[0] != "release-if-current" {
		return "", "", false, nil
	}
	if len(args) != 3 || invalidBdReleaseIfCurrentArg(args[1]) || invalidBdReleaseIfCurrentArg(args[2]) {
		return "", "", true, fmt.Errorf("usage: gc bd release-if-current <issue-id> <assignee>")
	}
	if bdNotABeadID(args[1]) {
		// A bead id never starts with // or -: refuse before anything reads it.
		return "", "", true, errors.New(strings.TrimPrefix(bdQualifiedOperandRefusalMsg, "gc bd: "))
	}
	return args[1], args[2], true, nil
}

func invalidBdReleaseIfCurrentArg(value string) bool {
	return value == "" || strings.IndexFunc(value, unicode.IsSpace) >= 0
}

// bdMutationWriteIDs extracts all positional bead IDs from a bd write-mutation
// command (update, close, reopen, delete, heartbeat) and reports whether the
// scan was unambiguous.
//
// Returns:
//   - ids: all positional (non-flag) tokens after the subcommand; may be empty.
//   - ok: false if args is empty or the subcommand is not a write-mutation.
//   - ambiguous: true if the scanner encountered an unrecognized flag that
//     might consume the next argument as its value. In that case the caller
//     must fail-closed — forwarding the command unguarded risks the original
//     substring-resolution bug (gcy-g4o).
//
// The scanner has complete knowledge of every value-consuming flag for each
// subcommand (sourced from `bd <sub> --help`). Unknown flags that start with
// "-" and do not contain "=" are treated as potentially value-consuming, which
// triggers ambiguous=true. Boolean flags (no value) are fine to ignore.
// The "--" terminator is respected: everything after it is positional.
// heartbeat's argv has already been validated by rewriteBdHeartbeatArgs to
// carry exactly one positional (the id) alongside only bd's own flags for
// the verb (internal/bdflags' "heartbeat" manifest, global flags only), so
// the lone id is scanned as positional here the same way update/close/
// reopen/delete's ids are.
//
// All returned IDs must be verified via BdStore.Get (exact-ID guard) before
// the mutation is forwarded to the bd subprocess.
func bdMutationWriteIDs(args []string) (ids []string, ok bool, ambiguous bool) {
	// An alias (close's done, heartbeat's hb) or a leading global flag does
	// not hide the verb (bdGuardArgv).
	args = bdGuardArgv(args, nil)
	if len(args) == 0 {
		return nil, false, false
	}
	sub := args[0]
	switch sub {
	case "update", "close", "reopen", "delete", "heartbeat":
	default:
		return nil, false, false
	}

	// The flag sets are the complete value-consuming and boolean (no-value)
	// flags for this subcommand, in both long and short form, sourced from
	// `bd <sub> --help` (bd 1.3.4, 2026-11-04). Unknown flags not in either set
	// make the scan ambiguous.
	ids, ambiguous = bdScanPositionalIDs(args[1:], bdSubcmdValueFlags(sub), bdSubcmdBoolFlags(sub), nil)
	if ambiguous {
		return nil, true, true
	}
	return ids, true, false
}

// bdScanPositionalIDs is the fail-closed argv scan behind bdMutationWriteIDs
// and bdByIDReadSubjects: it returns the positional tokens of rest — the argv
// AFTER the subcommand — as the bead ids the invocation addresses.
//
// valueFlags and boolFlags are the subcommand's complete flag manifest. A flag
// in neither set might consume the next token, which would then be read as a
// bead id, so the scan stops and reports ambiguous instead of guessing.
// idValueFlags names the value flags whose value is itself an addressed id
// (`show --id <id>`); nil means no flag value is ever a subject.
func bdScanPositionalIDs(rest []string, valueFlags, boolFlags, idValueFlags map[string]bool) (ids []string, ambiguous bool) {
	positional := false // true after "--"
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		if positional {
			if arg != "" {
				ids = append(ids, arg)
			}
			continue
		}
		if arg == "--" {
			positional = true
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			// Positional token — a bead ID (or batch of IDs).
			if arg != "" {
				ids = append(ids, arg)
			}
			continue
		}
		// Flag token.
		// A single-dash token of several letters (-qv, -reason) is
		// shorthand letters, as pflag reads it: -reason is -r with the value
		// "eason", which takes no argument. A letter neither set names is
		// ambiguous, and so is a last letter that takes the next argument:
		// the guard's argv keeps a root flag's value with the flag before the
		// verb (bdGuardArgvAt), where pflag gives this letter the next
		// argument instead.
		if bdIsShortCluster(arg) {
			short, known := bdReadShortFlags(arg, valueFlags, boolFlags)
			if !known || short[len(short)-1].valueNext {
				return nil, true
			}
			for _, f := range short {
				if idValueFlags[f.short] && f.value != "" {
					ids = append(ids, f.value)
				}
			}
			continue
		}
		// --flag=value form: value is embedded, no next-arg consumed.
		if name, value, inline := strings.Cut(arg, "="); inline {
			if idValueFlags[name] && value != "" {
				ids = append(ids, value)
			}
			continue
		}
		// Strip leading dashes to get the flag name for lookup.
		flagName := strings.TrimLeft(arg, "-")
		// Reconstruct the canonical long or short form for set membership.
		longForm := "--" + flagName
		shortForm := "-" + flagName // only meaningful when flagName is 1 char

		if valueFlags[longForm] || (len(flagName) == 1 && valueFlags[shortForm]) {
			// Known value-consuming flag: skip its value argument, unless the
			// value is itself an addressed id.
			i++
			if idValueFlags[arg] && i < len(rest) && rest[i] != "" {
				ids = append(ids, rest[i])
			}
			continue
		}
		if boolFlags[longForm] || (len(flagName) == 1 && boolFlags[shortForm]) {
			// Known boolean flag: no value to skip.
			continue
		}
		// Unknown flag. It might consume a value argument that looks like a
		// bead ID. Fail-closed: report ambiguity so the caller can reject.
		return nil, true
	}
	return ids, false
}

// bdSubcmdValueFlags returns the set of value-consuming flag names (in
// "--long" / "-s" form) for the given bd write-mutation subcommand. Backed
// by internal/bdflags, the single source of truth shared with the `gc
// lint` bd-flag validation check, so the two cannot drift apart.
func bdSubcmdValueFlags(sub string) map[string]bool {
	return bdflags.ValueFlags(sub)
}

// bdSubcmdBoolFlags returns the set of boolean (no-value) flag names for the
// given bd write-mutation subcommand. Backed by internal/bdflags, the
// single source of truth shared with the `gc lint` bd-flag validation
// check, so the two cannot drift apart.
func bdSubcmdBoolFlags(sub string) map[string]bool {
	return bdflags.BoolFlags(sub)
}

// bdMutationWriteID is a compatibility shim retained for callers that only
// need the first ID. Prefer bdMutationWriteIDs for new code.
func bdMutationWriteID(args []string) (string, bool) {
	ids, ok, ambiguous := bdMutationWriteIDs(args)
	if !ok || ambiguous || len(ids) == 0 {
		return "", false
	}
	return ids[0], true
}

func doBdReleaseIfCurrent(cityPath string, cfg *config.City, target execStoreTarget, id, expectedAssignee string, stdout, stderr io.Writer) int {
	store, err := openStoreAtForCityWithConfig(target.ScopeRoot, cityPath, cfg)
	if err != nil {
		fmt.Fprintf(stderr, "gc bd release-if-current: opening store: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	releaser, ok := store.(beads.ConditionalAssignmentReleaser)
	if !ok {
		fmt.Fprintf(stderr, "gc bd release-if-current: %v for %T\n", beads.ErrConditionalReleaseUnsupported, store) //nolint:errcheck // best-effort stderr
		return 1
	}
	released, err := releaser.ReleaseIfCurrent(id, expectedAssignee)
	if err != nil {
		if errors.Is(err, beads.ErrBDSilentFallback) {
			fmt.Fprintf(stderr, "gc bd release-if-current: %v\n", err) //nolint:errcheck // best-effort stderr
			fmt.Fprintln(stderr, bdSilentFallbackUserMessage)          //nolint:errcheck // best-effort stderr
			return bdSilentFallbackExitCode
		}
		fmt.Fprintf(stderr, "gc bd release-if-current: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if released {
		fmt.Fprintln(stdout, "released") //nolint:errcheck // best-effort stdout
		return 0
	}
	// "skipped" is the compare-and-swap verdict: this store holds the bead,
	// and it is no longer in progress under expectedAssignee. The store answers
	// a bead it does not hold the same way, since there is nothing there to
	// release, so the bead is read back before the verdict is printed. A
	// release sent to a store that does not hold the bead (an explicit --city
	// or --rig naming another store, or an id no store holds) is an error, as
	// `gc bd show` and `gc bd update` of that id are; callers read "skipped"
	// as "someone else holds it" and stop.
	if _, err := store.Get(id); err != nil {
		if errors.Is(err, beads.ErrNotFound) {
			fmt.Fprintf(stderr, "gc bd release-if-current: bead %q is not in the %s store; nothing was released\n", id, scopeLabel(target)) //nolint:errcheck // best-effort stderr
			return 1
		}
		fmt.Fprintf(stderr, "gc bd release-if-current: %s was not released, and reading it back from the %s store failed: %v\n", id, scopeLabel(target), err) //nolint:errcheck // best-effort stderr
		return 1
	}
	fmt.Fprintln(stdout, "skipped") //nolint:errcheck // best-effort stdout
	return 0
}

// resolveBdCityPath and loadBdPassthroughConfig are the passthrough's city
// resolution and its one config load. They are variables only so the routing
// parity tests can run doBd with the full loaders (resolveCity, loadCityConfig)
// and compare; production never reassigns them.
var (
	resolveBdCityPath       = resolveCityPathOnly
	loadBdPassthroughConfig = loadCityConfigForBdPassthrough
)

// resolveBdCity names the city a gc bd invocation runs against. It resolves
// the city only: every rig decision the passthrough makes is
// resolveBdScopeTarget's, from the composed config, so the rig name the
// general resolver derives from cwd (with a full config load) would be
// discarded unread.
func resolveBdCity(cityName string) (string, error) {
	if strings.TrimSpace(cityName) != "" {
		return validateCityPath(cityName)
	}
	return resolveBdCityPath()
}

// extractBdScopeFlags extracts gc-owned --city/--rig flags from the raw
// argument list and returns the requested city, rig, and remaining bd args.
// It also falls back to cobra's persistent globals for "gc --city X --rig Y bd".
func extractBdScopeFlags(args []string) (string, string, []string) {
	var cityName string
	var rigName string
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			// Everything after -- is bd's: operands, never gc's scope flags.
			rest = append(rest, args[i:]...)
			break
		}
		switch {
		case args[i] == "--city" && i+1 < len(args):
			cityName = args[i+1]
			i++
			continue
		case strings.HasPrefix(args[i], "--city="):
			cityName = strings.TrimPrefix(args[i], "--city=")
			continue
		case args[i] == "--rig" && i+1 < len(args):
			rigName = args[i+1]
			i++
			continue
		case strings.HasPrefix(args[i], "--rig="):
			rigName = strings.TrimPrefix(args[i], "--rig=")
			continue
		}
		rest = append(rest, args[i])
	}
	if cityName == "" && cityFlag != "" {
		cityName = cityFlag
	}
	if rigName == "" && rigFlag != "" {
		rigName = rigFlag
	}
	return cityName, rigName, rest
}

// extractRigFlag extracts --rig <name> from the argument list and returns
// the rig name and remaining args. Also checks the global rigFlag set by
// cobra's persistent flag parsing (for "gc --rig foo bd list" syntax).
func extractRigFlag(args []string) (string, []string) {
	_, rigName, rest := extractBdScopeFlags(args)
	return rigName, rest
}

// extractBdDirectoryFlag returns the -C / --directory value from bd passthrough
// args, or "" if not present. The flag is left in args so bd itself still sees it.
func extractBdDirectoryFlag(args []string) string {
	for i := 0; i < len(args); i++ {
		switch {
		case (args[i] == "-C" || args[i] == "--directory") && i+1 < len(args):
			return args[i+1]
		case strings.HasPrefix(args[i], "--directory="):
			return strings.TrimPrefix(args[i], "--directory=")
		}
	}
	return ""
}

// resolveBdScopeTarget determines the canonical scope root for a bd command.
// Priority: explicit rig name > explicit city > bead prefix auto-detection > -C dir rig match > GC_RIG env > enclosing rig > city root.
//
// stderr receives a best-effort warning when a set-but-unresolvable GC_RIG is
// discarded (see the GC_RIG block below); pass io.Discard when the caller does
// not care.
func resolveBdScopeTarget(cfg *config.City, cityPath, rigName string, args []string, cityExplicit bool, stderr io.Writer) (execStoreTarget, error) {
	resolveRigPaths(cityPath, cfg.Rigs)
	if rigName != "" {
		rig, ok := rigByName(cfg, rigName)
		if !ok {
			return execStoreTarget{}, fmt.Errorf("rig %q not found", rigName)
		}
		if strings.TrimSpace(rig.Path) == "" {
			return execStoreTarget{}, fmt.Errorf("rig %q is declared but has no path binding — run `gc rig add <dir> --name %s` to bind it before scoping bd commands", rig.Name, rig.Name)
		}
		return bdRigScopeTarget(cityPath, rig), nil
	}

	cityTarget := bdCityScopeTarget(cityPath, cfg)

	// An explicit --city pins the city store, symmetric with explicit --rig:
	// a deliberate city scope must never be silently downgraded to a rig store
	// by bead-prefix / GC_RIG-env / cwd auto-detection below. Without this,
	// `gc bd --city <path> list` returned cwd/rig-scoped results, mis-scoping
	// scripts that trusted the flag. (gastownhall/gascity#3410)
	if cityExplicit {
		return cityTarget, nil
	}

	// A by-id read or write routes by its subjects' prefix: the verb's flag
	// manifest says which tokens are ids, and an id's prefix names its store.
	if target, ok := bdSubjectPrefixTarget(cfg, cityTarget, cityPath, args); ok {
		return target, nil
	}

	// Bead-ID auto-detect accepts a candidate store only when the id actually
	// exists there, which costs a full bd round trip per probe. A probe can only
	// matter when some outcome differs from another, so when every candidate
	// store AND the store the rest of the chain would pick are the same store,
	// the answer is that store whatever the probes say — and the passthrough
	// below is the one bd invocation the command pays.
	candidates := bdScopeProbeCandidates(cfg, cityTarget, cityPath, bdScopeProbeArgs(args))
	fallback, gcRigDiscarded, fallbackErr := bdScopeFallbackTarget(cfg, cityPath, cityTarget, args)
	if len(candidates) > 0 && fallbackErr == nil && gcRigDiscarded == "" && bdScopeCandidatesAgree(candidates, fallback) {
		return fallback, nil
	}
	for _, c := range candidates {
		if bdBeadExists(cityPath, cfg, c.target, c.id) {
			return c.target, nil
		}
	}
	if fallbackErr != nil {
		return execStoreTarget{}, fallbackErr
	}
	if gcRigDiscarded != "" {
		fmt.Fprintf(stderr, "gc bd: warning: GC_RIG=%q does not name a bound rig in this city; ignoring it and answering from the %s store instead (the same value via --rig would exit 1)\n", gcRigDiscarded, scopeLabel(fallback)) //nolint:errcheck // best-effort stderr
	}
	return fallback, nil
}

// bdScopeProbe is one bead-ID auto-detect candidate: the store id would route
// to if it exists there.
type bdScopeProbe struct {
	id     string
	target execStoreTarget
}

// bdScopeProbeCandidates lists, in probe order, the stores bead-ID auto-detect
// would try: first every city-prefixed id against the city store (so a city
// source bead resolves to the city even from a rig cwd), then every
// rig-prefixed id against its bound rig. Hyphenated flag values and other
// non-ID args only become candidates; they are accepted later only when the
// bead exists, which keeps them from silently retargeting the command.
// Unbound rigs are skipped so they are not aliased to the city store.
func bdScopeProbeCandidates(cfg *config.City, cityTarget execStoreTarget, cityPath string, args []string) []bdScopeProbe {
	var candidates []bdScopeProbe
	if cityPrefix := config.EffectiveHQPrefix(cfg); cityPrefix != "" {
		for _, arg := range args {
			if strings.HasPrefix(arg, "-") || beadPrefix(cfg, arg) != cityPrefix {
				continue
			}
			candidates = append(candidates, bdScopeProbe{id: arg, target: cityTarget})
		}
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		if rig, ok := bdRigForArg(cfg, arg); ok {
			if strings.TrimSpace(rig.Path) == "" {
				continue
			}
			candidates = append(candidates, bdScopeProbe{id: arg, target: bdRigScopeTarget(cityPath, rig)})
		}
	}
	return candidates
}

// bdScopeProbeArgs narrows argv to the tokens that may name the bead whose
// store the command runs in. A release-if-current names its bead first and the
// expected assignee second; the assignee is an identity, often a pool
// session's bead id that exists in the city store, so probing it would run
// the release of a rig bead in the city store, where it is skipped.
func bdScopeProbeArgs(args []string) []string {
	if id, _, ok, err := parseBdReleaseIfCurrentArgs(args); ok && err == nil {
		return []string{args[0], id}
	}
	return args
}

// bdScopeCandidatesAgree reports whether every candidate routes to fallback,
// in which case no existence probe can change the resolved store.
func bdScopeCandidatesAgree(candidates []bdScopeProbe, fallback execStoreTarget) bool {
	for _, c := range candidates {
		if c.target != fallback {
			return false
		}
	}
	return true
}

// bdScopeFallbackTarget is the store resolveBdScopeTarget picks when no
// bead-ID candidate exists. It has no side effects: the GC_RIG discard is
// returned rather than printed, so a caller that resolved via a candidate
// never emits it.
//
// Honor -C / --directory: if it names a path inside a registered rig, use
// that rig's store. doBd then refuses the flag itself (bdOtherServiceRefusal:
// gc bd always works on the city's own store; `gc bd --rig <rig>` picks a
// scope), so this only decides which scope that refusal is reported for.
//
// Then honor GC_RIG env (set by the controller on every rig agent). This is a
// weaker signal than an explicit flag or a bead-prefix hit, but a stronger
// default than cwd: the controller sets GC_RIG reliably, while cwd detection
// fails for polecat worktrees (they live under .gc/worktrees/, not the
// configured rig path). Priority: explicit --rig > bead-prefix detect > -C >
// GC_RIG env > cwd > city.
//
// A GC_RIG naming an unknown or unbound rig is not an error, unlike the same
// value via --rig: falling through to cwd/city keeps cross-city queries
// working from rig agents whose GC_RIG names a rig this city does not bind.
// But the discard must not be silent, so it is reported back to the caller
// to warn about, naming the store actually answered.
func bdScopeFallbackTarget(cfg *config.City, cityPath string, cityTarget execStoreTarget, args []string) (execStoreTarget, string, error) {
	if cdDir := extractBdDirectoryFlag(args); cdDir != "" {
		if rig, ok, err := resolveRigForDir(cfg, cityPath, cdDir); err != nil {
			return execStoreTarget{}, "", err
		} else if ok {
			return bdRigScopeTarget(cityPath, rig), "", nil
		}
	}

	gcRigDiscarded := ""
	if gcRig := strings.TrimSpace(os.Getenv("GC_RIG")); gcRig != "" {
		if rig, ok := rigByName(cfg, gcRig); ok && strings.TrimSpace(rig.Path) != "" {
			return bdRigScopeTarget(cityPath, rig), "", nil
		}
		gcRigDiscarded = gcRig
	}

	target := cityTarget
	if rig, ok, err := bdRigFromCwd(cfg, cityPath); err != nil {
		return execStoreTarget{}, "", err
	} else if ok {
		// resolveRigForDir already skips unbound rigs, so rig.Path is
		// guaranteed non-empty here.
		target = bdRigScopeTarget(cityPath, rig)
	}
	return target, gcRigDiscarded, nil
}

// bdScopeDisclosureVerbs are the bd read-only passthrough verbs whose
// resolved store gets announced on stderr (gastownhall/gascity#5170). Scoped
// to reads: a write verb's effect is directly observable (the record it
// touched can be re-read), while a read verb's silence is exactly what makes
// an empty answer indistinguishable from "no matches in the store that was
// asked."
var bdScopeDisclosureVerbs = map[string]bool{
	"list":   true,
	"ready":  true,
	"search": true,
	"show":   true,
}

// scopeLabel renders a store target for operator-facing diagnostics, e.g.
// `city` or `rig "packs"`.
func scopeLabel(t execStoreTarget) string {
	if t.ScopeKind == "rig" && strings.TrimSpace(t.RigName) != "" {
		return fmt.Sprintf("rig %q", t.RigName)
	}
	return t.ScopeKind
}

func bdRigForArg(cfg *config.City, arg string) (config.Rig, bool) {
	if prefix := beadPrefix(cfg, arg); prefix != "" {
		return findRigByPrefix(cfg, prefix)
	}
	return config.Rig{}, false
}

func bdRigFromCwd(cfg *config.City, cityPath string) (config.Rig, bool, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return config.Rig{}, false, nil
	}
	return resolveRigForDir(cfg, cityPath, cwd)
}

func bdRigScopeTarget(cityPath string, rig config.Rig) execStoreTarget {
	return execStoreTarget{
		ScopeRoot: resolveStoreScopeRoot(cityPath, rig.Path),
		ScopeKind: "rig",
		Prefix:    rig.EffectivePrefix(),
		RigName:   rig.Name,
	}
}

func bdCityScopeTarget(cityPath string, cfg *config.City) execStoreTarget {
	return execStoreTarget{
		ScopeRoot: resolveStoreScopeRoot(cityPath, cityPath),
		ScopeKind: "city",
		Prefix:    config.EffectiveHQPrefix(cfg),
	}
}

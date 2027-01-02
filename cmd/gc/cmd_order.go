package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/executionevent"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/nudgequeue"
	"github.com/gastownhall/gascity/internal/orderdiscovery"
	"github.com/gastownhall/gascity/internal/orders"
	"github.com/spf13/cobra"
)

var orderLogf = log.Printf

func newOrderCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "order",
		Short: "Manage orders (scheduled and event-driven dispatch)",
		Long: `Manage orders — scheduled or event-driven dispatch of formulas and scripts.

Orders live in flat orders/<name>.toml files. Each order pairs a trigger
condition (cooldown, cron, condition, event, or manual) with an action
(a formula or an exec script). The controller evaluates triggers on each
tick and dispatches work when a trigger opens.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				fmt.Fprintln(stderr, "gc order: missing subcommand (list, show, run, check, history, sweep-tracking, sweep-nudge-mail)") //nolint:errcheck // best-effort stderr
			} else {
				fmt.Fprintf(stderr, "gc order: unknown subcommand %q\n", args[0]) //nolint:errcheck // best-effort stderr
			}
			return errExit
		},
	}
	cmd.AddCommand(
		newOrderListCmd(stdout, stderr),
		newOrderShowCmd(stdout, stderr),
		newOrderRunCmd(stdout, stderr),
		newOrderCheckCmd(stdout, stderr),
		newOrderHistoryCmd(stdout, stderr),
		newOrderSweepTrackingCmd(stdout, stderr),
		newOrderSweepNudgeMailCmd(stdout, stderr),
	)
	return cmd
}

func newOrderListCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List available orders",
		Long: `List all available orders with their trigger type, schedule, and target.

Scans orders/ directories for flat .toml files defining trigger conditions,
scheduling parameters, and target pools.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if cmdOrderListWithOptions(stdout, stderr, jsonOutput) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSON")
	return cmd
}

func newOrderShowCmd(stdout, stderr io.Writer) *cobra.Command {
	var rig string
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "show <name>",
		Short: "Show details of an order",
		Long: `Display detailed information about a named order.

Shows the order name, description, formula reference, trigger type,
scheduling parameters, check command, target, and source file.
Use --rig to disambiguate same-name orders in different rigs.`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdOrderShowWithOptions(args[0], rig, stdout, stderr, jsonOutput) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeOrderNames,
	}
	cmd.Flags().StringVar(&rig, "rig", "", "rig name to disambiguate same-name orders")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSON")
	_ = cmd.RegisterFlagCompletionFunc("rig", completeRigFlagNames)
	return cmd
}

func newOrderRunCmd(stdout, stderr io.Writer) *cobra.Command {
	var rig string
	var jsonOutput bool
	var varFlags []string
	var force bool
	cmd := &cobra.Command{
		Use:   "run <name>",
		Short: "Execute an order manually",
		Long: `Execute an order manually, bypassing its trigger conditions.

Formula orders instantiate a wisp from the order's formula and route it
to the configured target (if any). Exec orders run their script directly
— no wisp is created, and --json is rejected because the exec body may
write arbitrary stdout. Useful for testing orders or triggering them
outside their normal schedule.
Use --rig to disambiguate same-name orders in different rigs.
Use --var key=value (repeatable) to pass args to the order: formula orders
receive them as formula vars, exec orders as environment variables. A param
declared required in [order.params] must be supplied or the run fails.
An order whose requires_backend does not name its scope's backend is
refused; --force runs it anyway.`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			vars, ok := parseOrderRunVarFlags(varFlags, stderr)
			if !ok {
				return errExit
			}
			if cmdOrderRun(args[0], rig, jsonOutput, force, vars, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeOrderNames,
	}
	cmd.Flags().StringVar(&rig, "rig", "", "rig name to disambiguate same-name orders")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "JSON output (formula orders only; rejected for exec orders)")
	cmd.Flags().StringArrayVar(&varFlags, "var", nil, "order arg as key=value (repeatable): formula var / exec env")
	cmd.Flags().BoolVar(&force, "force", false, "run an order even when its requires_backend rules out its scope's backend")
	_ = cmd.RegisterFlagCompletionFunc("rig", completeRigFlagNames)
	return cmd
}

// parseOrderRunVarFlags parses repeated --var key=value flags into a map.
// It reports false (after writing to stderr) on the first malformed entry.
func parseOrderRunVarFlags(varFlags []string, stderr io.Writer) (map[string]string, bool) {
	if len(varFlags) == 0 {
		return nil, true
	}
	vars := make(map[string]string, len(varFlags))
	for _, v := range varFlags {
		key, value, ok := strings.Cut(v, "=")
		if !ok || strings.TrimSpace(key) == "" {
			fmt.Fprintf(stderr, "gc order run: invalid --var %q (expected key=value)\n", v) //nolint:errcheck // best-effort stderr
			return nil, false
		}
		vars[key] = value
	}
	return vars, true
}

func newOrderCheckCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Check which orders are due to run",
		Long: `Evaluate trigger conditions for all orders and show which are due.

Prints a table with each order's trigger, due status, and reason. Returns
exit code 0 if any order is due, 1 if none are due.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if cmdOrderCheck(jsonOutput, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "JSON output")
	return cmd
}

func newOrderHistoryCmd(stdout, stderr io.Writer) *cobra.Command {
	var rig string
	var jsonOutput bool
	var limit int
	var since string
	cmd := &cobra.Command{
		Use:   "history [name]",
		Short: "Show order execution history",
		Long: `Show execution history for orders.

Queries bead history for past order runs. Optionally filter by order
name. Use --rig to filter by rig.

The read is bounded by default: only the most recent runs are fetched.
Widen it with --limit (0 fetches every retained run) or bound it by time
with --since. On a city with a long order-run history an unbounded read
costs tens of seconds, so prefer keeping a bound when triaging.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			bounds, err := parseOrderHistoryBounds(limit, since)
			if err != nil {
				// Report it here rather than returning the error: the root
				// command silences cobra's own error printing, so returning
				// would exit 1 with no message at all.
				fmt.Fprintf(stderr, "gc order history: %v\n", err) //nolint:errcheck // best-effort stderr
				return errExit
			}
			if cmdOrderHistoryJSON(name, rig, bounds, jsonOutput, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeOrderNames,
	}
	cmd.Flags().StringVar(&rig, "rig", "", "rig name to filter order history")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "output JSONL summary")
	cmd.Flags().IntVar(&limit, "limit", defaultOrderHistoryLimit, "maximum runs to show (0 = every retained run)")
	cmd.Flags().StringVar(&since, "since", "", "only show runs from within this duration ago (e.g. 1h, 24h)")
	_ = cmd.RegisterFlagCompletionFunc("rig", completeRigFlagNames)
	return cmd
}

// defaultOrderHistoryLimit bounds `gc order history` when the operator gives no
// --limit. The command previously fetched every retained order-run bead, which
// measured 22s on a city with 11k+ rows and left the command unusable for
// interactive triage — the very moment an operator reaches for it (ga-klv).
// Recent runs are what triage needs; --limit 0 restores the full read.
const defaultOrderHistoryLimit = 50

// orderHistoryBounds bounds an order-history read.
type orderHistoryBounds struct {
	// Limit caps how many runs are returned, newest first. Zero or less
	// fetches every retained run.
	Limit int
	// Since drops runs older than this much time ago. Zero applies no time
	// bound.
	Since time.Duration
}

// parseOrderHistoryBounds validates the CLI bound flags. A malformed --since is
// rejected at the edge so a typo fails loudly instead of silently widening the
// read to everything.
func parseOrderHistoryBounds(limit int, since string) (orderHistoryBounds, error) {
	if limit < 0 {
		return orderHistoryBounds{}, fmt.Errorf("--limit %d: want a non-negative count (0 fetches every retained run)", limit)
	}
	bounds := orderHistoryBounds{Limit: limit}
	trimmed := strings.TrimSpace(since)
	if trimmed == "" {
		return bounds, nil
	}
	parsed, err := time.ParseDuration(trimmed)
	if err != nil {
		return orderHistoryBounds{}, fmt.Errorf("parsing --since %q: %w (want a duration such as 1h or 24h)", since, err)
	}
	if parsed <= 0 {
		return orderHistoryBounds{}, fmt.Errorf("parsing --since %q: want a positive duration such as 1h or 24h", since)
	}
	bounds.Since = parsed
	return bounds, nil
}

// cutoff reports the oldest run time the bounds admit, and whether a time bound
// applies at all.
func (b orderHistoryBounds) cutoff(now time.Time) (time.Time, bool) {
	if b.Since <= 0 {
		return time.Time{}, false
	}
	return now.Add(-b.Since), true
}

func newOrderSweepTrackingCmd(stdout, stderr io.Writer) *cobra.Command {
	staleAfter := defaultOrderTrackingSweepStaleAfter
	var checkBudget time.Duration
	includeWisps := false
	dryRun := false
	quiet := false
	confirm := false
	maxDelete := 0
	cmd := &cobra.Command{
		Use:   "sweep-tracking [order ...]",
		Short: "Close stale and prune closed order-tracking beads",
		Long: `Close stale open order-tracking beads and prune expired closed history.

This is intended for maintenance exec orders. It only closes tracking beads
older than --stale-after so a fresh in-flight order is not interrupted.
Closed order-tracking history is deleted after
[beads.policies.order_tracking].delete_after_close, defaulting to 7d, while
always retaining at least the latest 10 closed tracking beads per order.
Expired history is deleted a chunk at a time as it clears its checks, so a
run cut off part way keeps what it already deleted. Without --check-budget
the command runs to completion; controller startup and watchdog sweeps use
bounded cleanup to avoid spending an unbounded tick on stale work.

--check-budget bounds how long the retention checks run, for a run that has
to end inside a timeout; the packaged order-tracking-sweep order sets it.
Once the budget is spent the command stops checking, deletes what already
cleared, names on stderr each store it did not finish, and exits 0. Run as
an exec order, it also declares the run partial (GC_ORDER_OUTCOME_FILE), so
the run is recorded as order.skipped with outcome partial rather than as a
plain success. The rest of the backlog waits for the next run.

--max-delete caps how many closed tracking beads one run deletes; the run
then exits 0 and the next run continues with what is left. The cap counts
deletions only; it does not bound how long a run takes.

Use --include-wisps for operator recovery of abandoned order-run wisp
subtrees whose open descendants are also older than --stale-after. Pass one
or more scoped order names when --include-wisps is set; wisp recovery is
order-scoped to avoid scanning unrelated beads.

When the number of eligible closed-bead deletions exceeds
GC_BULK_DELETE_CONFIRM_THRESHOLD (default 20), --confirm is required to
proceed. This guard prevents accidental mass-deletes without an explicit
operator acknowledgement.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if maxDelete < 0 {
				fmt.Fprintln(stderr, "gc order sweep-tracking: --max-delete must not be negative") //nolint:errcheck // best-effort stderr
				return errExit
			}
			if cmdOrderSweepTrackingWithOptions(staleAfter, checkBudget, includeWisps, dryRun, quiet, confirm, maxDelete, args, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeOrderNames,
	}
	cmd.Flags().DurationVar(&staleAfter, "stale-after", defaultOrderTrackingSweepStaleAfter, "minimum age for an open tracking bead to be closed")
	cmd.Flags().DurationVar(&checkBudget, "check-budget", 0, "stop the retention checks after this long and report the run as partial (0 = no limit)")
	cmd.Flags().BoolVar(&includeWisps, "include-wisps", false, "also close stale order-run wisp subtrees with open descendants")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "report stale order-tracking and order wisp beads without closing them")
	cmd.Flags().BoolVar(&quiet, "quiet", false, "suppress success output")
	// The help text hardcodes the default threshold rather than calling
	// bulkDeleteConfirmThreshold(): that reads the environment at command
	// construction time, which would make docs/reference/cli.md regenerate
	// differently depending on the generator's environment.
	cmd.Flags().BoolVar(&confirm, "confirm", false, fmt.Sprintf("confirm bulk deletion when eligible count > GC_BULK_DELETE_CONFIRM_THRESHOLD (default %d)", defaultBulkDeleteConfirmThreshold))
	cmd.Flags().IntVar(&maxDelete, "max-delete", 0, "delete at most this many closed order-tracking beads in this run (0 = no limit)")
	return cmd
}

// loadOrdersWithCity is the common preamble for active order commands: resolve
// city, load config, scan formula layers, apply overrides, and filter disabled
// orders.
func loadOrdersWithCity(stderr io.Writer, cmdName string) (string, *config.City, []orders.Order, int) {
	return loadActiveOrdersWithCity(stderr, cmdName)
}

func loadActiveOrdersWithCity(stderr io.Writer, cmdName string) (string, *config.City, []orders.Order, int) {
	cityPath, cfg, allAA, code := loadAllOrdersWithCity(stderr, cmdName)
	if code != 0 {
		return cityPath, cfg, allAA, code
	}
	return cityPath, cfg, orders.FilterEnabled(allAA), 0
}

func loadAllOrdersWithCity(stderr io.Writer, cmdName string) (string, *config.City, []orders.Order, int) {
	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", cmdName, err) //nolint:errcheck // best-effort stderr
		return "", nil, nil, 1
	}
	cfg, err := loadCityConfig(cityPath, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", cmdName, err) //nolint:errcheck // best-effort stderr
		return "", nil, nil, 1
	}
	aa, code := loadAllOrders(cityPath, cfg, stderr, cmdName)
	return cityPath, cfg, aa, code
}

// loadAllOrders scans all configured orders and applies configured overrides.
// Callers that execute or list active work should use loadActiveOrders instead.
func loadAllOrders(cityPath string, cfg *config.City, stderr io.Writer, cmdName string) ([]orders.Order, int) {
	allAA, err := orderdiscovery.ScanAll(cityPath, cfg, orderScanOptions(stderr, cmdName))
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", cmdName, err) //nolint:errcheck // best-effort stderr
		return nil, 1
	}
	return allAA, 0
}

func loadActiveOrdersForCity(cityPath string, cfg *config.City, stderr io.Writer, cmdName string) ([]orders.Order, int) {
	allAA, code := loadAllOrders(cityPath, cfg, stderr, cmdName)
	if code != 0 {
		return allAA, code
	}
	return orders.FilterEnabled(allAA), 0
}

// scanAllOrders returns the shared post-override discovery view used by command
// tests and compatibility call sites.
func scanAllOrders(cityPath string, cfg *config.City, stderr io.Writer, cmdName string) ([]orders.Order, error) {
	return orderdiscovery.ScanAll(cityPath, cfg, orderScanOptions(stderr, cmdName))
}

func orderScanOptions(stderr io.Writer, cmdName string) orderdiscovery.ScanOptions {
	return orderdiscovery.ScanOptions{
		OnRigScanError: func(rigName string, err error) error {
			fmt.Fprintf(stderr, "%s: rig %s: %v\n", cmdName, rigName, err) //nolint:errcheck // best-effort stderr
			return nil
		},
		OnValidateError: func(orderName string, err error) error {
			fmt.Fprintf(stderr, "%s: order %s: %v\n", cmdName, orderName, err) //nolint:errcheck // best-effort stderr
			return nil
		},
		ValidateOrder: validateOrderExecEnvOverrides,
	}
}

func cityOrderRoots(cityPath string, cfg *config.City) []orders.ScanRoot {
	return orderdiscovery.CityOrderRoots(cityPath, cfg)
}

func cmdOrderListWithOptions(stdout, stderr io.Writer, jsonOutput bool) int {
	if jsonOutput {
		cityPath, cfg, aa, code := loadOrdersWithCity(stderr, "gc order list")
		if code != 0 {
			return code
		}
		return doOrderListJSON(cityPath, cfg, aa, stdout)
	}
	cityPath, cfg, aa, code := loadOrdersWithCity(stderr, "gc order list")
	if code != 0 {
		return code
	}
	return doOrderListForCity(cityPath, cfg, aa, stdout)
}

// doOrderList prints a table of orders. Accepts pre-scanned orders for testability.
func doOrderList(aa []orders.Order, stdout io.Writer) int {
	return doOrderListForCity("", nil, aa, stdout)
}

// doOrderListForCity prints a table of orders. When cityPath is set, an order
// whose requires_backend rules out its scope's backend is marked
// "inapplicable (backend <name>)" in a trailing STATUS column; the column is
// shown only when some order is inapplicable.
func doOrderListForCity(cityPath string, cfg *config.City, aa []orders.Order, stdout io.Writer) int {
	if len(aa) == 0 {
		fmt.Fprintln(stdout, "No orders found.") //nolint:errcheck // best-effort stdout
		return 0
	}

	status := make([]string, len(aa))
	hasStatus := false
	if cityPath != "" {
		for i, a := range aa {
			if backend, inapplicable := orderInapplicableBackend(cityPath, cfg, a); inapplicable {
				status[i] = orderInapplicableLabel(backend)
				hasStatus = true
			}
		}
	}
	// The STATUS column is appended only when some order is inapplicable, so
	// the table every other city prints is unchanged.
	targetFmt, statusFmt := "%s", ""
	if hasStatus {
		targetFmt, statusFmt = "%-15s", " %s"
	}
	statusCell := func(i int) []any {
		if !hasStatus {
			return nil
		}
		if status[i] == "" {
			return []any{"-"}
		}
		return []any{status[i]}
	}

	hasRig := anyOrderHasRig(aa)
	rowFmt := "%-20s %-8s %-12s %-15s " + targetFmt + statusFmt + "\n"
	if hasRig {
		rowFmt = "%-20s %-8s %-12s %-15s %-15s " + targetFmt + statusFmt + "\n"
	}
	header := []any{"NAME", "TYPE", "TRIGGER", "INTERVAL/SCHED"}
	if hasRig {
		header = append(header, "RIG")
	}
	header = append(header, "TARGET")
	if hasStatus {
		header = append(header, "STATUS")
	}
	fmt.Fprintf(stdout, rowFmt, header...) //nolint:errcheck
	for i, a := range aa {
		typ := "formula"
		if a.IsExec() {
			typ = "exec"
		}
		timing := a.Interval
		if timing == "" {
			timing = a.Schedule
		}
		if timing == "" {
			timing = a.On
		}
		if timing == "" {
			timing = "-"
		}
		pool := a.Pool
		if pool == "" {
			pool = "-"
		}
		rig := a.Rig
		if rig == "" {
			rig = "-"
		}
		row := []any{a.Name, typ, a.Trigger, timing}
		if hasRig {
			row = append(row, rig)
		}
		row = append(row, pool)
		row = append(row, statusCell(i)...)
		fmt.Fprintf(stdout, rowFmt, row...) //nolint:errcheck
	}
	return 0
}

type orderListJSON struct {
	SchemaVersion string                `json:"schema_version"`
	CityPath      string                `json:"city_path,omitempty"`
	CityName      string                `json:"city_name,omitempty"`
	Orders        []orderJSON           `json:"orders"`
	Summary       orderListSummaryJSON  `json:"summary"`
	Warnings      []jsonContractWarning `json:"warnings,omitempty"`
}

type orderListSummaryJSON struct {
	Count int `json:"count"`
}

type orderShowJSON struct {
	SchemaVersion string                `json:"schema_version"`
	CityPath      string                `json:"city_path,omitempty"`
	CityName      string                `json:"city_name,omitempty"`
	Order         orderJSON             `json:"order"`
	Warnings      []jsonContractWarning `json:"warnings,omitempty"`
}

type orderJSON struct {
	Name         string            `json:"name"`
	ScopedName   string            `json:"scoped_name"`
	Rig          string            `json:"rig,omitempty"`
	Description  string            `json:"description,omitempty"`
	Type         string            `json:"type"`
	Formula      string            `json:"formula,omitempty"`
	Exec         string            `json:"exec,omitempty"`
	Trigger      string            `json:"trigger"`
	Interval     string            `json:"interval,omitempty"`
	Schedule     string            `json:"schedule,omitempty"`
	Check        string            `json:"check,omitempty"`
	On           string            `json:"on,omitempty"`
	Target       string            `json:"target,omitempty"`
	Timeout      string            `json:"timeout,omitempty"`
	CheckTimeout string            `json:"check_timeout,omitempty"`
	Enabled      bool              `json:"enabled"`
	Idempotent   bool              `json:"idempotent"`
	Source       string            `json:"source,omitempty"`
	FormulaLayer string            `json:"formula_layer,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	// RequiresBackend is the order's requires_backend declaration.
	RequiresBackend []string `json:"requires_backend,omitempty"`
	// Inapplicable is set ("backend <name>") when the order's scope uses a
	// backend its requires_backend rules out: the dispatcher does not run it
	// there.
	Inapplicable string `json:"inapplicable,omitempty"`
}

// orderToJSONForCity is orderToJSON plus the order's applicability to its
// scope's backend.
func orderToJSONForCity(cityPath string, cfg *config.City, a orders.Order) orderJSON {
	row := orderToJSON(a)
	if backend, inapplicable := orderInapplicableBackend(cityPath, cfg, a); inapplicable {
		row.Inapplicable = "backend " + backend
	}
	return row
}

func doOrderListJSON(cityPath string, cfg *config.City, aa []orders.Order, stdout io.Writer) int {
	rows := make([]orderJSON, 0, len(aa))
	for _, a := range aa {
		rows = append(rows, orderToJSONForCity(cityPath, cfg, a))
	}
	payload := orderListJSON{
		SchemaVersion: "1",
		CityPath:      cityPath,
		CityName:      effectiveJSONCityName(cfg, cityPath),
		Orders:        rows,
		Summary:       orderListSummaryJSON{Count: len(rows)},
	}
	if err := writeCLIJSONLine(stdout, payload); err != nil {
		return 1
	}
	return 0
}

func doOrderShowJSON(cityPath string, cfg *config.City, aa []orders.Order, name, rig string, stdout, stderr io.Writer) int {
	a, ok := findOrder(aa, name, rig)
	if !ok {
		fmt.Fprintf(stderr, "gc order show: order %q not found\n", name) //nolint:errcheck // best-effort stderr
		return 1
	}
	payload := orderShowJSON{
		SchemaVersion: "1",
		CityPath:      cityPath,
		CityName:      effectiveJSONCityName(cfg, cityPath),
		Order:         orderToJSONForCity(cityPath, cfg, a),
	}
	if err := writeCLIJSONLine(stdout, payload); err != nil {
		return 1
	}
	return 0
}

func effectiveJSONCityName(cfg *config.City, cityPath string) string {
	if cfg == nil {
		return ""
	}
	return config.EffectiveCityName(cfg, filepath.Base(cityPath))
}

func orderToJSON(a orders.Order) orderJSON {
	typ := "formula"
	if a.IsExec() {
		typ = "exec"
	}
	return orderJSON{
		Name:         a.Name,
		ScopedName:   a.ScopedName(),
		Rig:          a.Rig,
		Description:  a.Description,
		Type:         typ,
		Formula:      a.Formula,
		Exec:         a.Exec,
		Trigger:      a.Trigger,
		Interval:     a.Interval,
		Schedule:     a.Schedule,
		Check:        a.Check,
		On:           a.On,
		Target:       a.Pool,
		Timeout:      a.Timeout,
		CheckTimeout: a.CheckTimeout,
		Enabled:      a.IsEnabled(),
		Idempotent:   a.Idempotent,
		Source:       a.Source,
		FormulaLayer: a.FormulaLayer,
		Env:          a.Env,

		RequiresBackend: a.RequiresBackend,
	}
}

func sortedOrderEnvKeys(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// anyOrderHasRig returns true if any order in the list has a non-empty Rig.
func anyOrderHasRig(aa []orders.Order) bool {
	for _, a := range aa {
		if a.Rig != "" {
			return true
		}
	}
	return false
}

// --- gc order show ---

func cmdOrderShow(name, rig string, stdout, stderr io.Writer) int {
	return cmdOrderShowWithOptions(name, rig, stdout, stderr, false)
}

func cmdOrderShowWithOptions(name, rig string, stdout, stderr io.Writer, jsonOutput bool) int {
	cityPath, cfg, aa, code := loadAllOrdersWithCity(stderr, "gc order show")
	if code != 0 {
		return code
	}
	if jsonOutput {
		return doOrderShowJSON(cityPath, cfg, aa, name, rig, stdout, stderr)
	}
	return doOrderShow(aa, name, rig, stdout, stderr)
}

// doOrderShow prints details of a named order.
func doOrderShow(aa []orders.Order, name, rig string, stdout, stderr io.Writer) int {
	a, ok := findOrder(aa, name, rig)
	if !ok {
		fmt.Fprintf(stderr, "gc order show: order %q not found\n", name) //nolint:errcheck // best-effort stderr
		return 1
	}

	w := func(s string) { fmt.Fprintln(stdout, s) } //nolint:errcheck // best-effort stdout
	w(fmt.Sprintf("Order:  %s", a.Name))
	if a.Rig != "" {
		w(fmt.Sprintf("Rig:         %s", a.Rig))
	}
	if a.Description != "" {
		w(fmt.Sprintf("Description: %s", a.Description))
	}
	if a.IsExec() {
		w(fmt.Sprintf("Exec:        %s", a.Exec))
	} else {
		w(fmt.Sprintf("Formula:     %s", a.Formula))
	}
	w(fmt.Sprintf("Trigger:     %s", a.Trigger))
	if a.Interval != "" {
		w(fmt.Sprintf("Interval:    %s", a.Interval))
	}
	if a.Schedule != "" {
		w(fmt.Sprintf("Schedule:    %s", a.Schedule))
	}
	if a.Check != "" {
		w(fmt.Sprintf("Check:       %s", a.Check))
	}
	if a.On != "" {
		w(fmt.Sprintf("On:          %s", a.On))
	}
	if a.Pool != "" {
		w(fmt.Sprintf("Target:      %s", a.Pool))
	}
	if len(a.Env) > 0 {
		w("Env:")
		for _, key := range sortedOrderEnvKeys(a.Env) {
			w(fmt.Sprintf("  %s=%s", key, a.Env[key]))
		}
	}
	// Idempotent decides whether the order fails OPEN when its open-work gate
	// times out under store contention (see order_dispatch gateFailClosed). It is
	// load-bearing for diagnosing starved single-flight orders, so surface it.
	w(fmt.Sprintf("Idempotent:  %t", a.Idempotent))
	w(fmt.Sprintf("Source:      %s", a.Source))
	return 0
}

// --- gc order run ---

// cmdOrderRun is gc order run. An order whose requires_backend
// rules out its scope's backend is refused unless force is set: a Dolt
// cleanup run by hand on an http city would otherwise act on whatever Dolt
// server the city's config still names.
func cmdOrderRun(name, rig string, jsonOutput, force bool, vars map[string]string, stdout, stderr io.Writer) int {
	cityPath, cfg, aa, code := loadOrdersWithCity(stderr, "gc order run")
	if code != 0 {
		return code
	}
	a, ok := findOrder(aa, name, rig)
	if !ok {
		fmt.Fprintf(stderr, "gc order run: order %q not found\n", name) //nolint:errcheck // best-effort stderr
		return 1
	}
	if backend, inapplicable := orderInapplicableBackend(cityPath, cfg, a); inapplicable {
		if !force {
			fmt.Fprintf(stderr, "gc order run: %s; refusing to run it (pass --force to run it anyway)\n", orderInapplicableReason(a, backend)) //nolint:errcheck // best-effort stderr
			return 1
		}
		fmt.Fprintf(stderr, "gc order run: warning: %s; running it anyway because of --force\n", orderInapplicableReason(a, backend)) //nolint:errcheck // best-effort stderr
	}
	if err := orders.ValidateRequiredParams(a, vars); err != nil {
		fmt.Fprintf(stderr, "gc order run: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if a.IsExec() {
		if jsonOutput {
			fmt.Fprintln(stderr, "gc order run: --json is not supported for exec orders because the exec body may write arbitrary stdout") //nolint:errcheck // best-effort stderr
			return 1
		}
		// Manual/condition triggers have no cooldown clock to advance, so they run
		// directly without opening a store. Event/cooldown/cron orders record a
		// scoped tracking bead so `gc order check` sees the run and the order does
		// not re-fire every tick (#3570).
		if a.Trigger != "event" && !orderTriggerUsesLastRun(a) {
			return doOrderRunExec(a, cityPath, cfg, vars, stdout, stderr)
		}
		store, storeCode := openOrderStoreForOrder(cityPath, cfg, a, stderr, "gc order run")
		if store.Store == nil {
			return storeCode
		}
		// Only event-triggered orders need the event cursor; cooldown/cron
		// orders just need the run recorded.
		var ep events.Provider
		if a.Trigger == "event" {
			var epCode int
			ep, epCode = openCityEventsProvider(stderr, "gc order run")
			if ep == nil {
				return epCode
			}
			defer ep.Close() //nolint:errcheck // best-effort
		}
		return doOrderRunExecTracked(a, cityPath, cfg, orderTrackingFrontDoor(cityPath, cfg, store), ep, vars, stdout, stderr)
	}
	store, storeCode := openOrderStoreForOrder(cityPath, cfg, a, stderr, "gc order run")
	if store.Store == nil {
		return storeCode
	}

	ep, epCode := openCityEventsProvider(stderr, "gc order run")
	if ep == nil {
		return epCode
	}
	defer ep.Close() //nolint:errcheck // best-effort
	return doOrderRunWithJSON(aa, name, rig, cityPath, store, ep, jsonOutput, vars, stdout, stderr)
}

// doOrderRun executes an order manually: instantiates a wisp from the
// order's formula (or runs exec script directly) and routes it to the
// configured target.
func doOrderRun(aa []orders.Order, name, rig, cityPath string, store beads.OrdersStore, ep events.Provider, stdout, stderr io.Writer) int {
	return doOrderRunWithJSON(aa, name, rig, cityPath, store, ep, false, nil, stdout, stderr)
}

type orderRunJSON struct {
	SchemaVersion string `json:"schema_version"`
	OK            bool   `json:"ok"`
	Order         string `json:"order"`
	Rig           string `json:"rig,omitempty"`
	ScopedName    string `json:"scoped_name"`
	Action        string `json:"action"`
	WispID        string `json:"wisp_id"`
	RoutedTo      string `json:"routed_to,omitempty"`
	EventCursor   uint64 `json:"event_cursor,omitempty"`
}

func doOrderRunWithJSON(aa []orders.Order, name, rig, cityPath string, store beads.OrdersStore, ep events.Provider, jsonOutput bool, vars map[string]string, stdout, stderr io.Writer) int {
	a, ok := findOrder(aa, name, rig)
	if !ok {
		fmt.Fprintf(stderr, "gc order run: order %q not found\n", name) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Exec orders: run the script directly.
	if a.IsExec() {
		if jsonOutput {
			fmt.Fprintln(stderr, "gc order run: --json is not supported for exec orders because the exec body may write arbitrary stdout") //nolint:errcheck // best-effort stderr
			return 1
		}
		cfg, cfgErr := loadCityConfig(cityPath, stderr)
		if cfgErr != nil {
			fmt.Fprintf(stderr, "gc order run: %v\n", cfgErr) //nolint:errcheck // best-effort stderr
			return 1
		}
		return doOrderRunExecTracked(a, cityPath, cfg, orderTrackingFrontDoor(cityPath, cfg, store), ep, vars, stdout, stderr)
	}

	// Capture event head before wisp creation (race-free cursor). Event runs
	// fail closed when the cursor cannot be read.
	var headSeq uint64
	if a.Trigger == "event" && ep != nil {
		var err error
		headSeq, err = ep.LatestSeq()
		if err != nil {
			fmt.Fprintf(stderr, "gc order run: reading event cursor for %s: %v\n", a.ScopedName(), err) //nolint:errcheck // best-effort stderr
			return 1
		}
	}

	scoped := a.ScopedName()
	var cfg *config.City
	var cityName string
	var storeTarget execStoreTarget
	if citylayout.HasCityConfig(cityPath) || citylayout.HasRuntimeRoot(cityPath) {
		var err error
		cfg, err = loadCityConfig(cityPath, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "gc order run: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		cityName = config.EffectiveCityName(cfg, filepath.Base(cityPath))
		storeTarget, err = resolveOrderStoreTarget(cityPath, cfg, a)
		if err != nil {
			fmt.Fprintf(stderr, "gc order run: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
	}

	// Compile wisp from formula so graph workflows can be decorated with
	// routing metadata before instantiation.
	vars = orderFormulaVars(cfg, a, vars)
	searchPaths := orderFormulaSearchPaths(cfg, a)
	// Pass the unwrapped store to the generic molecule/graph-routing boundaries:
	// the beads.OrdersStore wrapper does not promote optional capabilities, so
	// handing it to molecule.Instantiate would hide the underlying
	// GraphApplyStore and silently fall back to sequential creation. store stays
	// the typed wrapper for the order-tracking bead operations below.
	genericStore := store.Store
	genericStoreWork := beads.WorkStore{Store: genericStore}
	recipe, effectiveVars, err := prepareOrderWispRecipe(context.Background(), genericStoreWork, a, searchPaths, vars)
	if err != nil {
		fmt.Fprintf(stderr, "gc order run: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// Validate against the resolved invocation vars (declared defaults
	// applied), not the caller's raw --var map. Passing an empty Options here
	// drops them, and ValidateRecipeRuntimeVars reads opts.Vars — so every
	// `required = true` var reports as missing however many --var flags were given,
	// making any formula with a required var unfireable as an order.
	if err := molecule.ValidateRecipeRuntimeVars(recipe, molecule.Options{Vars: effectiveVars}); err != nil {
		fmt.Fprintf(stderr, "gc order run: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if warning := poolOrderRouteVisibilityWarning(a, recipe); warning != "" {
		fmt.Fprintf(stderr, "gc order run: %s\n", warning) //nolint:errcheck // best-effort stderr
	}

	var pool string
	if a.Pool != "" {
		pool, err = qualifyOrderPool(a, cfg)
		if err != nil {
			fmt.Fprintf(stderr, "gc order run: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
	}

	// Everything from here on writes the molecule, so it goes to the store that
	// owns the class the molecule's beads belong to rather than to the
	// order/scope store the tracking bead lives in — the same split dispatchWisp
	// takes through graphStoreFor. The class is the classifier's verdict on the
	// compiled recipe, not the formula's compiler version: a graph.v2 pour and a
	// root-only wisp are graph class and belong in the binding, while a v1
	// POURED order formula compiles to a molecule container whose every bead is
	// work class and must stay on the work ledger, which is the only place
	// `gc hook` looks for the steps it assigns.
	//
	// A one-shot command builds no CityRuntime, so the routes come from the
	// one-shot funnel; on a city that relocates nothing resolveGraphStore hands
	// back the exact store value it was given, so this stays the single store
	// `gc order run` always used, including the optional-capability assertions
	// molecule.Instantiate makes against it.
	graphStore := resolveGraphStore(cliStorageRoutes(cityPath), genericStore, cfg, cityPath, nil)
	moleculeStore := moleculeClassStore(recipe, genericStore, graphStore)
	moleculeStoreMolecule := moleculeClassTarget(recipe, moleculeStore, moleculeStore)

	if err := applyOrderRecipeRouting(recipe, pool, vars, storeTarget, moleculeStore, cityName, cityPath, cfg); err != nil {
		fmt.Fprintf(stderr, "gc order run: routing decoration failed: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Thread the same resolved invocation vars used for validation above into
	// instantiation. An empty Options here falls back to formula defaults
	// only, so every {{var}} referencing a caller-supplied value renders
	// empty (or its default) on the created bead text instead of the
	// caller's value (#4668).
	stampOrderWispRuntimeVars(recipe, effectiveVars)

	cookResult, err := molecule.Instantiate(context.Background(), moleculeStoreMolecule, recipe, molecule.Options{Vars: effectiveVars})
	if err != nil {
		fmt.Fprintf(stderr, "gc order run: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	rootID := cookResult.RootID
	if cookResult.GraphWorkflow {
		// Two classes, two stores: the molecule store owns the root and its
		// steps, the scope store owns the tracks edges of any input convoy the
		// root names. Wrapping one store as both legs reads the convoy out of the
		// ledger it does not live in.
		if err := executionevent.EmitCurrent(ep, beads.GraphStore{Store: moleculeStore}, genericStoreWork, rootID, "order-run"); err != nil {
			fmt.Fprintf(stderr, "warning: gc order run: projecting execution facts for %s: %v\n", rootID, err) //nolint:errcheck // successful order run is preserved
		}
	}

	// Track the spawned root in the same store that created it so manual runs
	// stay provider-aware and do not fall back to ambient bd CLI state. The
	// order-run / order: / seq: labels are the run's evidence and they have to
	// ride the bead they describe, which is resident wherever the molecule was
	// materialized. cachedOrderStoresResolver reads that binding back, so
	// `gc order check` still finds this run.
	update := beads.UpdateOpts{
		Labels: []string{"order-run:" + scoped},
	}
	if a.Trigger == "event" && ep != nil {
		update.Labels = append(update.Labels,
			"order:"+scoped,
			fmt.Sprintf("seq:%d", headSeq),
		)
	}
	if a.Pool != "" {
		update.Metadata = map[string]string{beadmeta.RoutedToMetadataKey: pool}
	}
	if err := moleculeStore.Update(rootID, update); err != nil {
		fmt.Fprintf(stderr, "gc order run: labeling wisp: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Record the run in the order-tracking history index so a manual formula
	// `gc order run` advances the cooldown clock, matching dispatcher-driven
	// (order_dispatch.go) and event-exec (doOrderRunExecTracked) runs. The wisp
	// root above carries only "order-run:<scoped>" — never labelOrderTracking,
	// since molecule roots don't auto-close — so without a dedicated tracking
	// bead the run is invisible to the labelOrderTracking history index. Post-PR
	// the index-hit gate suppresses the per-order fallback, so an unindexed manual
	// run no longer advances cooldown and the order can re-fire mid-cooldown
	// (#3294). Create it closed: its CreatedAt is the cooldown marker, and a
	// lingering open tracking bead would read as in-flight work and block
	// re-dispatch (ga-jra/ga-lo8c). Best-effort: the wisp already launched.
	if _, err := orderTrackingFrontDoor(cityPath, cfg, store).CreateRunClosed(scoped, orders.RunOutcomeNone, nil, ""); err != nil {
		fmt.Fprintf(stderr, "gc order run: recording tracking bead: %v\n", err) //nolint:errcheck
	}

	if jsonOutput {
		return writeCLIJSONLineOrExit(stdout, stderr, "gc order run", orderRunJSON{
			SchemaVersion: "1",
			OK:            true,
			Order:         a.Name,
			Rig:           a.Rig,
			ScopedName:    scoped,
			Action:        "formula",
			WispID:        rootID,
			RoutedTo:      pool,
			EventCursor:   headSeq,
		})
	}
	fmt.Fprintf(stdout, "Order %q executed: wisp %s", name, rootID) //nolint:errcheck
	if a.Pool != "" {
		fmt.Fprintf(stdout, " → gc.routed_to=%s", pool) //nolint:errcheck
	}
	fmt.Fprintln(stdout) //nolint:errcheck
	return 0
}

func doOrderRunExecTracked(a orders.Order, cityPath string, cfg *config.City, front *orders.Store, ep events.Provider, vars map[string]string, stdout, stderr io.Writer) int {
	scoped := a.ScopedName()

	// Event-triggered orders capture the event cursor before the side effect so
	// the controller cursor isn't left stale; cooldown/cron orders only need the
	// run record. Reading the cursor up front keeps a cursor failure from leaving
	// an orphaned tracking bead.
	//
	// The order front door is injected (constructed once at the composition
	// root) so this exec-tracking leaf holds no raw beads.Store.
	var cursor *orders.EventCursor
	if a.Trigger == "event" && ep != nil {
		headSeq, err := ep.LatestSeq()
		if err != nil {
			fmt.Fprintf(stderr, "gc order run: reading event cursor for %s: %v\n", scoped, err) //nolint:errcheck // best-effort stderr
			return 1
		}
		c := orders.EventCursor(headSeq)
		cursor = &c
	}

	// Record the run with a scoped tracking bead so `gc order check` advances the
	// cooldown clock, matching dispatcher-driven runs (order_dispatch.go) and the
	// formula path. Without this, a manual `gc order run --rig` is invisible to
	// the labelOrderTracking history index and the order re-fires every tick
	// (#3570).
	run, err := front.CreateRun(scoped, orders.RunOpts{})
	if err != nil {
		fmt.Fprintf(stderr, "gc order run: creating exec tracking bead for %s: %v\n", scoped, err) //nolint:errcheck // best-effort stderr
		return 1
	}
	defer front.CloseRun(run.ID, "") //nolint:errcheck // best-effort close

	if cursor != nil {
		if err := front.SetCursor(run.ID, scoped, *cursor); err != nil {
			fmt.Fprintf(stderr, "gc order run: labeling exec event cursor for %s: %v\n", scoped, err) //nolint:errcheck // best-effort stderr
			return 1
		}
	}

	result := doOrderRunExecResult(a, cityPath, cfg, vars, stdout, stderr)
	outcome := orders.RunOutcomeExec
	if result.code != 0 {
		outcome = orders.RunOutcomeExecFailed
		if result.failureLabel == "exec-env-failed" {
			outcome = orders.RunOutcomeExecEnvFailed
		}
	}
	if err := front.SetOutcome(run.ID, outcome); err != nil {
		fmt.Fprintf(stderr, "gc order run: labeling exec tracking bead for %s: %v\n", scoped, err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return result.code
}

// doOrderRunExec runs an exec order directly via shell.
func doOrderRunExec(a orders.Order, cityPath string, cfg *config.City, vars map[string]string, stdout, stderr io.Writer) int {
	return doOrderRunExecResult(a, cityPath, cfg, vars, stdout, stderr).code
}

type orderRunExecResult struct {
	code         int
	failureLabel string
}

func doOrderRunExecResult(a orders.Order, cityPath string, cfg *config.City, vars map[string]string, stdout, stderr io.Writer) orderRunExecResult {
	var maxTimeout time.Duration
	if cfg != nil {
		maxTimeout = cfg.Orders.MaxTimeoutDuration()
	}
	timeout := effectiveTimeout(a, maxTimeout)
	ctx, cancel := withOrderTimeout(context.Background(), timeout)
	defer cancel()

	target, err := resolveOrderExecTarget(cityPath, cfg, a)
	if err != nil {
		fmt.Fprintf(stderr, "gc order run: %s\n", redactOrderEnvError(err, os.Environ())) //nolint:errcheck // best-effort stderr
		return orderRunExecResult{code: 1, failureLabel: "exec-failed"}
	}
	env, err := orderExecEnvWithError(cityPath, cfg, target, a, vars)
	if err != nil {
		fmt.Fprintf(stderr, "gc order run: %s\n", redactOrderEnvError(err, os.Environ())) //nolint:errcheck // best-effort stderr
		return orderRunExecResult{code: 1, failureLabel: "exec-env-failed"}
	}

	outcomeFile, outcomeErr := newOrderOutcomeFile()
	if outcomeErr != nil {
		fmt.Fprintf(stderr, "gc order run: %v\n", outcomeErr) //nolint:errcheck // best-effort stderr
	} else {
		env = append(env, outcomeFile.envEntry())
		defer func() {
			if err := outcomeFile.remove(); err != nil {
				fmt.Fprintf(stderr, "gc order run: %v\n", err) //nolint:errcheck // best-effort stderr
			}
		}()
	}

	output, err := shellExecRunner(ctx, a.Exec, target.ScopeRoot, env)
	// The exec env now projects the controller's GH_TOKEN/GITHUB_TOKEN into the
	// child, so any order that echoes one would leak it. Redact the exec error
	// and combined output against the projected env on both the failure and
	// success paths, matching the controller dispatch path (order_dispatch.go).
	redactionEnv := append(os.Environ(), env...)
	if err != nil {
		fmt.Fprintf(stderr, "gc order run: exec failed: %s\n", execenv.RedactText(orderRunErrorText(ctx, err), redactionEnv)) //nolint:errcheck
		if len(output) > 0 {
			fmt.Fprintf(stderr, "%s", execenv.RedactText(string(output), redactionEnv)) //nolint:errcheck
		}
		return orderRunExecResult{code: 1, failureLabel: "exec-failed"}
	}
	if len(output) > 0 {
		fmt.Fprintf(stdout, "%s", execenv.RedactText(string(output), redactionEnv)) //nolint:errcheck
	}
	fmt.Fprintf(stdout, "Order %q executed (exec)\n", a.Name) //nolint:errcheck
	if outcomeFile != nil {
		printOrderRunOutcome(outcomeFile, a.Name, stdout, stderr)
	}
	return orderRunExecResult{code: 0}
}

// --- gc order check ---

func cmdOrderCheck(jsonOutput bool, stdout, stderr io.Writer) int {
	cityPath, cfg, aa, code := loadOrdersWithCity(stderr, "gc order check")
	if code != 0 {
		return code
	}

	ep, epCode := openCityEventsProvider(stderr, "gc order check")
	if ep == nil {
		return epCode
	}
	defer ep.Close() //nolint:errcheck // best-effort
	return doOrderCheckWithStoresResolverScopedJSON(cityPath, cfg, aa, time.Now(), ep, cachedOrderStoresResolver(cityPath, cfg), jsonOutput, stdout, stderr)
}

// orderLastRunFn returns a LastRunFunc reporting the most recent run time for a
// named order via the order front door's mixed orders+graph LastRun read (the
// single-store city uses one leg for both classes). Returns zero time if never
// run.
func orderLastRunFn(store beads.Store) orders.LastRunFunc {
	return orders.NewStoreWithGraph(beads.OrdersStore{Store: store}, beads.GraphStore{Store: store}).LastRun
}

// doOrderCheck evaluates triggers for all orders and prints a table.
// Returns 0 if any are due, 1 if none are due.
func doOrderCheck(aa []orders.Order, now time.Time, lastRunFn orders.LastRunFunc, stdout io.Writer) int {
	return doOrderCheckJSON(aa, now, lastRunFn, false, stdout, io.Discard)
}

type orderCheckJSON struct {
	SchemaVersion string              `json:"schema_version"`
	OK            bool                `json:"ok"`
	AnyDue        bool                `json:"any_due"`
	OrdersTotal   int                 `json:"orders_total"`
	DueTotal      int                 `json:"due_total"`
	Orders        []orderCheckJSONRow `json:"orders"`
}

type orderCheckJSONRow struct {
	Name       string `json:"name"`
	Rig        string `json:"rig,omitempty"`
	ScopedName string `json:"scoped_name"`
	Trigger    string `json:"trigger"`
	Due        bool   `json:"due"`
	Reason     string `json:"reason"`
	// Inapplicable is set ("backend <name>") when the order's requires_backend
	// rules out its scope's backend. Such an order is never due: the
	// dispatcher does not run it there.
	Inapplicable string `json:"inapplicable,omitempty"`
}

func doOrderCheckJSON(aa []orders.Order, now time.Time, lastRunFn orders.LastRunFunc, jsonOutput bool, stdout, stderr io.Writer) int {
	if len(aa) == 0 {
		if jsonOutput {
			if writeCLIJSONLineOrExit(stdout, stderr, "gc order check", orderCheckJSON{
				SchemaVersion: "1",
				OK:            true,
				AnyDue:        false,
				OrdersTotal:   0,
				DueTotal:      0,
				Orders:        []orderCheckJSONRow{},
			}) != 0 {
				return 1
			}
			return 1
		}
		fmt.Fprintln(stdout, "No orders found.") //nolint:errcheck // best-effort stdout
		return 1
	}

	if jsonOutput {
		result := orderCheckJSON{
			SchemaVersion: "1",
			OK:            true,
			OrdersTotal:   len(aa),
			Orders:        make([]orderCheckJSONRow, 0, len(aa)),
		}
		for _, a := range aa {
			check := orders.CheckTrigger(a, now, lastRunFn, nil, nil)
			if check.Due {
				result.AnyDue = true
				result.DueTotal++
			}
			result.Orders = append(result.Orders, orderCheckJSONRow{
				Name:       a.Name,
				Rig:        a.Rig,
				ScopedName: a.ScopedName(),
				Trigger:    a.Trigger,
				Due:        check.Due,
				Reason:     check.Reason,
			})
		}
		if writeCLIJSONLineOrExit(stdout, stderr, "gc order check", result) != 0 {
			return 1
		}
		if result.AnyDue {
			return 0
		}
		return 1
	}

	hasRig := anyOrderHasRig(aa)
	if hasRig {
		fmt.Fprintf(stdout, "%-20s %-12s %-15s %-5s %s\n", "NAME", "TRIGGER", "RIG", "DUE", "REASON") //nolint:errcheck
	} else {
		fmt.Fprintf(stdout, "%-20s %-12s %-5s %s\n", "NAME", "TRIGGER", "DUE", "REASON") //nolint:errcheck
	}
	anyDue := false
	for _, a := range aa {
		result := orders.CheckTrigger(a, now, lastRunFn, nil, nil)
		due := "no"
		if result.Due {
			due = "yes"
			anyDue = true
		}
		if hasRig {
			rig := a.Rig
			if rig == "" {
				rig = "-"
			}
			fmt.Fprintf(stdout, "%-20s %-12s %-15s %-5s %s\n", a.Name, a.Trigger, rig, due, result.Reason) //nolint:errcheck
		} else {
			fmt.Fprintf(stdout, "%-20s %-12s %-5s %s\n", a.Name, a.Trigger, due, result.Reason) //nolint:errcheck
		}
	}

	if anyDue {
		return 0
	}
	return 1
}

func doOrderCheckWithStoresResolver(aa []orders.Order, now time.Time, ep events.Provider, resolveStores orderStoresResolver, stdout, stderr io.Writer) int {
	return doOrderCheckWithStoresResolverScoped("", nil, aa, now, ep, resolveStores, stdout, stderr)
}

func doOrderCheckWithStoresResolverScoped(cityPath string, cfg *config.City, aa []orders.Order, now time.Time, ep events.Provider, resolveStores orderStoresResolver, stdout, stderr io.Writer) int {
	return doOrderCheckWithStoresResolverScopedJSON(cityPath, cfg, aa, now, ep, resolveStores, false, stdout, stderr)
}

// orderCheckFiredEventTailLimit bounds the newest-first order.fired read
// below, and mirrors internal/doctor's orderFiringEventTailLimit in both the
// value and the reason it is safe: the lastRunFn built below already falls
// through to the authoritative order-run history (baseLastRunFn) whenever the
// tail does not carry a fresh-enough fired event for an order, so bounding
// this read can only cost the cooldown fast path, never manufacture a false
// "never fired" the way an unguarded Limit would.
//
// The safety of that fall-through rests on the shape of the shortcut, not
// on any timestamp ordering between the event and the order-run history:
// the fired event is consulted only to return "not due" early, so losing it
// can only move an order toward due, never away from it. The bound can
// therefore advance a firing but cannot suppress one, which is the property
// a scheduler needs. (Do not restate this as a claim that the bead is the
// older record. orders.LastRunAcross takes the newest order-run evidence,
// which a wisp root labeled after the event, or a later manual gc order run,
// can push past the event's own timestamp.)
//
// One behavior does change, and it is inherent to bounding rather than
// incidental. When the shortcut fired, baseLastRunFn was never called, so a
// failing LastRun read on that order's store stayed masked. An order whose
// event has been evicted now reaches that read, and lastRunErr aborts the
// whole check. No bounded read can recover the evicted event, so this is the
// cost of not walking the archives: a store failure that used to be hidden
// behind a cached event is now reported.
//
// The tail read walks the active event log backward and stops at this many
// matches; it never opens the gzipped archives, which is where the unbounded
// List spent its time. A log holding fewer than this many order.fired events
// is still walked to its start.
const orderCheckFiredEventTailLimit = 2000

func doOrderCheckWithStoresResolverScopedJSON(cityPath string, cfg *config.City, aa []orders.Order, now time.Time, ep events.Provider, resolveStores orderStoresResolver, jsonOutput bool, stdout, stderr io.Writer) int {
	if len(aa) == 0 {
		if jsonOutput {
			if writeCLIJSONLineOrExit(stdout, stderr, "gc order check", orderCheckJSON{
				SchemaVersion: "1",
				OK:            true,
				AnyDue:        false,
				OrdersTotal:   0,
				DueTotal:      0,
				Orders:        []orderCheckJSONRow{},
			}) != 0 {
				return 1
			}
			return 1
		}
		fmt.Fprintln(stdout, "No orders found.") //nolint:errcheck // best-effort stdout
		return 1
	}

	var firedEvents []events.Event
	if ep != nil {
		filter := events.Filter{Type: events.OrderFired}
		if tp, ok := ep.(events.TailProvider); ok {
			firedEvents, _ = tp.ListTail(filter, orderCheckFiredEventTailLimit)
		} else {
			firedEvents, _ = ep.List(filter)
		}
	}
	latestFired := make(map[string]time.Time)
	for _, event := range firedEvents {
		if event.Ts.After(latestFired[event.Subject]) {
			latestFired[event.Subject] = event.Ts
		}
	}

	evals := evalOrderChecks(cityPath, cfg, aa, now, ep, resolveStores, latestFired)

	if jsonOutput {
		result := orderCheckJSON{
			SchemaVersion: "1",
			OK:            true,
			OrdersTotal:   len(aa),
			Orders:        make([]orderCheckJSONRow, 0, len(aa)),
		}
		for i, ev := range evals {
			a := aa[i]
			if ev.err != nil {
				fmt.Fprintf(stderr, "gc order check: %v\n", ev.err) //nolint:errcheck // best-effort stderr
				return 1
			}
			if ev.inapplicable {
				result.Orders = append(result.Orders, orderCheckJSONRow{
					Name:         a.Name,
					Rig:          a.Rig,
					ScopedName:   a.ScopedName(),
					Trigger:      a.Trigger,
					Reason:       orderInapplicableLabel(ev.backend),
					Inapplicable: "backend " + ev.backend,
				})
				continue
			}
			check := ev.result
			if check.Due {
				result.AnyDue = true
				result.DueTotal++
			}
			result.Orders = append(result.Orders, orderCheckJSONRow{
				Name:       a.Name,
				Rig:        a.Rig,
				ScopedName: a.ScopedName(),
				Trigger:    a.Trigger,
				Due:        check.Due,
				Reason:     check.Reason,
			})
		}
		if writeCLIJSONLineOrExit(stdout, stderr, "gc order check", result) != 0 {
			return 1
		}
		if result.AnyDue {
			return 0
		}
		return 1
	}

	hasRig := anyOrderHasRig(aa)
	if hasRig {
		fmt.Fprintf(stdout, "%-20s %-12s %-15s %-5s %s\n", "NAME", "TRIGGER", "RIG", "DUE", "REASON") //nolint:errcheck
	} else {
		fmt.Fprintf(stdout, "%-20s %-12s %-5s %s\n", "NAME", "TRIGGER", "DUE", "REASON") //nolint:errcheck
	}
	anyDue := false
	for i, ev := range evals {
		a := aa[i]
		if ev.err != nil {
			fmt.Fprintf(stderr, "gc order check: %v\n", ev.err) //nolint:errcheck // best-effort stderr
			return 1
		}
		if ev.inapplicable {
			if hasRig {
				rig := a.Rig
				if rig == "" {
					rig = "-"
				}
				fmt.Fprintf(stdout, "%-20s %-12s %-15s %-5s %s\n", a.Name, a.Trigger, rig, "-", orderInapplicableLabel(ev.backend)) //nolint:errcheck
			} else {
				fmt.Fprintf(stdout, "%-20s %-12s %-5s %s\n", a.Name, a.Trigger, "-", orderInapplicableLabel(ev.backend)) //nolint:errcheck
			}
			continue
		}
		result := ev.result
		due := "no"
		if result.Due {
			due = "yes"
			anyDue = true
		}
		if hasRig {
			rig := a.Rig
			if rig == "" {
				rig = "-"
			}
			fmt.Fprintf(stdout, "%-20s %-12s %-15s %-5s %s\n", a.Name, a.Trigger, rig, due, result.Reason) //nolint:errcheck
		} else {
			fmt.Fprintf(stdout, "%-20s %-12s %-5s %s\n", a.Name, a.Trigger, due, result.Reason) //nolint:errcheck
		}
	}

	if anyDue {
		return 0
	}
	return 1
}

// orderCheckReadConcurrency bounds how many orders gc order check reads at
// once. Each order's read is one or more bd processes (its last run on each
// store leg, an event order's cursor), and read one after another they took
// about a third of a second an order on a busy host: 10 s and more for a city
// of 58 orders. The bound keeps the bd processes one check starts few.
const orderCheckReadConcurrency = 8

// orderCheckEval is one order's outcome in gc order check: inapplicable on
// backend, a trigger result, or the error that ends the check there.
type orderCheckEval struct {
	inapplicable bool
	backend      string
	result       orders.TriggerResult
	err          error
}

// evalOrderChecks evaluates aa's triggers for gc order check, in aa's order.
// The setup (preflight, applicability, stores, trigger options) runs one order
// after another and stops at the first order whose setup fails; the reads
// (event cursor, last run, the trigger itself) of the orders before it then
// run up to orderCheckReadConcurrency at once. A caller that prints the
// results in order and stops at the first error prints what one sequential
// loop over aa would: no order's reads depend on another's.
func evalOrderChecks(cityPath string, cfg *config.City, aa []orders.Order, now time.Time, ep events.Provider, resolveStores orderStoresResolver, latestFired map[string]time.Time) []orderCheckEval {
	evals := make([]orderCheckEval, 0, len(aa))
	type orderRead struct {
		i           int
		typedStores []beads.OrdersStore
		triggerOpts orders.TriggerOptions
	}
	var reads []orderRead
	for i, a := range aa {
		if err := validateOrderCheckPreflight(a); err != nil {
			evals = append(evals, orderCheckEval{err: err})
			break
		}
		if backend, inapplicable := orderCheckInapplicable(cityPath, cfg, a); inapplicable {
			evals = append(evals, orderCheckEval{inapplicable: true, backend: backend})
			continue
		}
		typedStores, err := resolveStores(a)
		if err != nil {
			evals = append(evals, orderCheckEval{err: err})
			break
		}
		triggerOpts, err := orderTriggerOptions(cityPath, cfg, a)
		if err != nil {
			evals = append(evals, orderCheckEval{err: err})
			break
		}
		evals = append(evals, orderCheckEval{})
		reads = append(reads, orderRead{i: i, typedStores: typedStores, triggerOpts: triggerOpts})
	}

	work := make(chan orderRead)
	var wg sync.WaitGroup
	for n := min(orderCheckReadConcurrency, len(reads)); n > 0; n-- {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := range work {
				evals[r.i].result, evals[r.i].err = readOrderCheck(aa[r.i], now, ep, r.typedStores, r.triggerOpts, latestFired)
			}
		}()
	}
	for _, r := range reads {
		work <- r
	}
	close(work)
	wg.Wait()
	return evals
}

// readOrderCheck reads what a's trigger needs from its stores and the event
// log, and evaluates it. latestFired, each order's newest order.fired event,
// lets a cooldown order still inside its interval skip its stores. An event
// order whose every run record is above the event log's head is held, not
// evaluated (#8567).
func readOrderCheck(a orders.Order, now time.Time, ep events.Provider, typedStores []beads.OrdersStore, triggerOpts orders.TriggerOptions, latestFired map[string]time.Time) (orders.TriggerResult, error) {
	frontDoors := orderFrontDoorsForTypedStores(typedStores)
	baseLastRunFn := orders.LastRunAcross(frontDoors)
	var lastRunErr error
	lastRunFn := func(orderName string) (time.Time, error) {
		if t, ok := latestFired[orderName]; ok && !t.IsZero() {
			if a.Trigger == "cooldown" {
				if interval, err := time.ParseDuration(a.Interval); err == nil && interval > 0 {
					if now.Sub(t) < interval {
						return t, nil
					}
				}
			}
		}
		last, err := baseLastRunFn(orderName)
		if err != nil {
			lastRunErr = err
		}
		return last, err
	}
	cursorFn := orders.CursorAcross(frontDoors)
	if a.Trigger == "event" {
		cursor, stale, err := bdCursorAcrossStores(a.ScopedName(), ep, rawOrderStores(typedStores)...)
		if err != nil {
			return orders.TriggerResult{}, fmt.Errorf("reading event cursor for %s: %w", a.ScopedName(), err)
		}
		if stale {
			return orders.TriggerResult{Due: false, Reason: "event: every run-record seq is above the event log head (log reset?); holding"}, nil
		}
		start, err := orders.CheckEventStart(ep, cursor)
		if err != nil {
			return orders.TriggerResult{}, fmt.Errorf("%s: %w", a.ScopedName(), err)
		}
		cursorFn = func(string) uint64 {
			return start
		}
	}
	check := orders.CheckTriggerWithOptions(a, now, lastRunFn, ep, cursorFn, triggerOpts)
	if lastRunErr != nil {
		return orders.TriggerResult{}, fmt.Errorf("reading last run for %s: %w", a.ScopedName(), lastRunErr)
	}
	return check, nil
}

// orderCheckInapplicable reports whether gc order check should show a as
// inapplicable rather than evaluate its trigger. Without a city path (the
// unscoped test seams) every order is evaluated.
func orderCheckInapplicable(cityPath string, cfg *config.City, a orders.Order) (string, bool) {
	if cityPath == "" {
		return "", false
	}
	return orderInapplicableBackend(cityPath, cfg, a)
}

func validateOrderCheckPreflight(a orders.Order) error {
	return validateOrderExecEnvOverrides(a)
}

// --- gc order history ---

func cmdOrderHistory(name, rig string, stdout, stderr io.Writer) int {
	return cmdOrderHistoryJSON(name, rig, orderHistoryBounds{}, false, stdout, stderr)
}

func cmdOrderHistoryJSON(name, rig string, bounds orderHistoryBounds, jsonOutput bool, stdout, stderr io.Writer) int {
	cityPath, cfg, aa, code := loadAllOrdersWithCity(stderr, "gc order history")
	if code != 0 {
		return code
	}
	c, reason := orderHistoryAPIClient(cityPath)
	return routeOrderHistory(cityPath, cfg, name, rig, aa, c, reason, bounds, jsonOutput, stdout, stderr)
}

// orderHistoryAPIClient returns (client, "") when the API path is available,
// or (nil, reason) when the caller should fall back. Indirected through a
// var so tests inject a client pointed at httptest.Server or force a
// specific fallback reason without spinning up a real controller.
var orderHistoryAPIClient = func(cityPath string) (*api.Client, string) {
	if c := apiClient(cityPath); c != nil {
		return c, ""
	}
	return nil, apiClientFallbackReason(cityPath)
}

// routeOrderHistory dispatches `order history` to the supervisor API when
// a single order is being queried and the controller is up; otherwise falls
// back to the local iterator. Emits exactly one route=... log line per exit
// path (gated on GC_DEBUG).
func routeOrderHistory(cityPath string, cfg *config.City, name, rig string, aa []orders.Order, c *api.Client, nilReason string, bounds orderHistoryBounds, jsonOutput bool, stdout, stderr io.Writer) int {
	// Multi-order mode (no name provided) has no single scoped_name to
	// request against /orders/history; stay on the local iterator so we
	// produce the same aggregated output. The log line documents the
	// deliberate fallback reason so operators aren't surprised by a
	// missing route=api.
	if name == "" {
		logRoute(stderr, "order history", "fallback", "multi-order")
		return doOrderHistoryBounded(name, rig, aa, cachedOrderHistoryStoresResolver(cityPath, cfg, stderr), bounds, jsonOutput, stdout, stderr)
	}

	// The API has no wire representation for an unlimited read: omitting
	// `limit` selects the server's own default (20), not "everything". Stay
	// on the local iterator so `--limit 0` keeps meaning every retained run.
	if bounds.Limit <= 0 {
		logRoute(stderr, "order history", "fallback", "unlimited")
		return doOrderHistoryBounded(name, rig, aa, cachedOrderHistoryStoresResolver(cityPath, cfg, stderr), bounds, jsonOutput, stdout, stderr)
	}

	var cr api.CachedRead[[]api.OrderHistoryView]
	return routeRead(c, "order history", nilReason, stderr,
		func() error {
			var err error
			// The server already accepts the row bound; --since has no wire
			// equivalent (the API's `before` is an upper bound), so the time
			// window is applied to the response below.
			cr, err = c.GetOrderHistory(orderScopedName(name, rig, aa), bounds.Limit, "")
			return err
		},
		func() int { return renderOrderHistoryFromAPI(cr, name, rig, bounds, jsonOutput, stdout, stderr) },
		func() int {
			return doOrderHistoryBounded(name, rig, aa, cachedOrderHistoryStoresResolver(cityPath, cfg, stderr), bounds, jsonOutput, stdout, stderr)
		},
	)
}

// orderScopedName returns the rig-qualified key for the server's
// /orders/history lookup. When a matching order is loaded locally, its
// ScopedName() is authoritative (handles the city-level vs rig-level
// distinction the API requires). Otherwise we compose from the raw inputs.
func orderScopedName(name, rig string, aa []orders.Order) string {
	if a, ok := findOrder(aa, name, rig); ok {
		return a.ScopedName()
	}
	if rig == "" {
		return name
	}
	return name + ":rig:" + rig
}

// orderHistoryEntriesFromAPI decodes an API response into the entries the
// local route prints, applying the --since window. The server honors the row
// bound itself; the time window has no wire equivalent, so it is applied here
// rather than silently dropped. Each created_at is parsed once: CreatedAt
// keeps the full time for --json, and Executed carries the whole-second
// RFC3339 form both routes print. A row whose created_at cannot be parsed is
// an error, not a silently skipped row.
func orderHistoryEntriesFromAPI(views []api.OrderHistoryView, bounds orderHistoryBounds) ([]orderHistoryJSONEntry, error) {
	cutoff, hasCutoff := bounds.cutoff(time.Now())
	entries := make([]orderHistoryJSONEntry, 0, len(views))
	for _, v := range views {
		createdAt, err := time.Parse(time.RFC3339Nano, v.CreatedAt)
		if err != nil {
			return nil, fmt.Errorf("parsing API created_at %q: %w", v.CreatedAt, err)
		}
		if hasCutoff && createdAt.Before(cutoff) {
			continue
		}
		entries = append(entries, orderHistoryJSONEntry{
			Order:     v.Name,
			Rig:       v.Rig,
			BeadID:    v.BeadID,
			Executed:  createdAt.Format(time.RFC3339),
			CreatedAt: createdAt,
		})
	}
	return entries, nil
}

// renderOrderHistoryFromAPI prints the API-sourced order history to match
// doOrderHistoryWithStoresResolver's human output. Empty results and
// rig-column presence are preserved; human output is followed by the
// cache-age footer on stderr when the server's cache is behind
// (writeCacheAgeFooter).
func renderOrderHistoryFromAPI(cr api.CachedRead[[]api.OrderHistoryView], name, rig string, bounds orderHistoryBounds, jsonOutput bool, stdout, stderr io.Writer) int {
	entries, err := orderHistoryEntriesFromAPI(cr.Body, bounds)
	if err != nil {
		fmt.Fprintf(stderr, "gc order history: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if len(entries) == 0 {
		if jsonOutput {
			return writeCLIJSONLineOrExit(stdout, stderr, "gc order history", orderHistoryJSONResult{
				SchemaVersion: "1",
				OK:            true,
				Name:          name,
				Rig:           rig,
				Entries:       []orderHistoryJSONEntry{},
				Summary:       orderHistoryJSONSummary{Total: 0},
			})
		}
		if name != "" {
			fmt.Fprintf(stdout, "No order history for %q.\n", name) //nolint:errcheck // best-effort stdout
		} else {
			fmt.Fprintln(stdout, "No order history.") //nolint:errcheck // best-effort stdout
		}
		return 0
	}

	if jsonOutput {
		return writeCLIJSONLineOrExit(stdout, stderr, "gc order history", orderHistoryJSONResult{
			SchemaVersion: "1",
			OK:            true,
			Name:          name,
			Rig:           rig,
			Entries:       entries,
			Summary:       orderHistoryJSONSummary{Total: len(entries)},
		})
	}

	hasRig := false
	for _, e := range entries {
		if e.Rig != "" {
			hasRig = true
			break
		}
	}

	if hasRig {
		fmt.Fprintf(stdout, "%-20s %-15s %-15s %s\n", "ORDER", "RIG", "BEAD", "EXECUTED") //nolint:errcheck
		for _, e := range entries {
			rig := e.Rig
			if rig == "" {
				rig = "-"
			}
			fmt.Fprintf(stdout, "%-20s %-15s %-15s %s\n", e.Order, rig, e.BeadID, e.Executed) //nolint:errcheck
		}
	} else {
		fmt.Fprintf(stdout, "%-20s %-15s %s\n", "ORDER", "BEAD", "EXECUTED") //nolint:errcheck
		for _, e := range entries {
			fmt.Fprintf(stdout, "%-20s %-15s %s\n", e.Order, e.BeadID, e.Executed) //nolint:errcheck
		}
	}

	writeCacheAgeFooter(stderr, cr.AgeSeconds, cr.Refresh)
	return 0
}

// doOrderHistory queries bead history for order runs and prints a table.
// When name is empty, shows history for all orders. When name is given,
// filters to that order only. When rig is non-empty, also filters by rig.
func doOrderHistory(name, rig string, aa []orders.Order, store beads.OrdersStore, stdout io.Writer) int {
	return doOrderHistoryWithStoreResolver(name, rig, aa, func(orders.Order) (beads.OrdersStore, error) {
		return store, nil
	}, stdout, io.Discard)
}

func doOrderHistoryWithStoreResolver(name, rig string, aa []orders.Order, resolveStore orderStoreResolver, stdout, stderr io.Writer) int {
	return doOrderHistoryWithStoresResolver(name, rig, aa, func(a orders.Order) ([]beads.OrdersStore, error) {
		store, err := resolveStore(a)
		if err != nil {
			return nil, err
		}
		return []beads.OrdersStore{store}, nil
	}, stdout, stderr)
}

func doOrderHistoryWithStoresResolver(name, rig string, aa []orders.Order, resolveStores orderStoresResolver, stdout, stderr io.Writer) int {
	return doOrderHistoryWithStoresResolverJSON(name, rig, aa, resolveStores, false, stdout, stderr)
}

func doOrderHistoryWithStoresResolverJSON(name, rig string, aa []orders.Order, resolveStores orderStoresResolver, jsonOutput bool, stdout, stderr io.Writer) int {
	return doOrderHistoryBounded(name, rig, aa, resolveStores, orderHistoryBounds{}, jsonOutput, stdout, stderr)
}

// doOrderHistoryBounded is doOrderHistoryWithStoresResolverJSON with an explicit
// read bound. The per-order fetch is capped at bounds.Limit: after the merge the
// output keeps only the newest Limit runs overall, so no single order can
// contribute more than that, and fetching more would be pure waste.
func doOrderHistoryBounded(name, rig string, aa []orders.Order, resolveStores orderStoresResolver, bounds orderHistoryBounds, jsonOutput bool, stdout, stderr io.Writer) int {
	// Filter orders if name or rig specified.
	targets := aa
	if name != "" || rig != "" {
		targets = nil
		for _, a := range aa {
			if name != "" && a.Name != name {
				continue
			}
			if rig != "" && a.Rig != rig {
				continue
			}
			targets = append(targets, a)
		}
	}

	type historyEntry struct {
		order     string
		rig       string
		id        string
		createdAt time.Time
	}
	var entries []historyEntry
	seenEntries := make(map[string]bool)
	cutoff, hasCutoff := bounds.cutoff(time.Now())

	for _, a := range targets {
		stores, err := resolveStores(a)
		if err != nil {
			fmt.Fprintf(stderr, "gc order history: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		for i, store := range stores {
			if store.Store == nil {
				continue
			}
			results, err := orders.NewStore(store).RecentRuns(a.ScopedName(), bounds.Limit)
			if err != nil {
				fmt.Fprintf(stderr, "gc order history: %v\n", err) //nolint:errcheck // best-effort stderr
				if i == 0 && len(results) == 0 {
					return 1
				}
				if len(results) == 0 {
					continue
				}
			}
			for _, r := range results {
				if hasCutoff && r.CreatedAt.Before(cutoff) {
					continue
				}
				key := a.ScopedName() + "\x00" + r.ID + "\x00" + r.CreatedAt.Format(time.RFC3339Nano)
				if seenEntries[key] {
					continue
				}
				seenEntries[key] = true
				entries = append(entries, historyEntry{
					order:     a.Name,
					rig:       a.Rig,
					id:        r.ID,
					createdAt: r.CreatedAt,
				})
			}
		}
	}

	if len(entries) == 0 {
		if jsonOutput {
			return writeCLIJSONLineOrExit(stdout, stderr, "gc order history", orderHistoryJSONResult{
				SchemaVersion: "1",
				OK:            true,
				Name:          name,
				Rig:           rig,
				Entries:       []orderHistoryJSONEntry{},
				Summary:       orderHistoryJSONSummary{Total: 0},
			})
		}
		if name != "" {
			fmt.Fprintf(stdout, "No order history for %q.\n", name) //nolint:errcheck
		} else {
			fmt.Fprintln(stdout, "No order history.") //nolint:errcheck
		}
		return 0
	}

	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].createdAt.After(entries[j].createdAt)
	})
	// Multi-order mode merges one bounded fetch per order, so the union can
	// still exceed the requested bound; cut it here, after the newest-first
	// sort, so the rows kept are the newest overall rather than the newest of
	// whichever order happened to be iterated first.
	if bounds.Limit > 0 && len(entries) > bounds.Limit {
		entries = entries[:bounds.Limit]
	}

	if jsonOutput {
		payload := orderHistoryJSONResult{
			SchemaVersion: "1",
			OK:            true,
			Name:          name,
			Rig:           rig,
			Entries:       make([]orderHistoryJSONEntry, 0, len(entries)),
			Summary:       orderHistoryJSONSummary{Total: len(entries)},
		}
		for _, e := range entries {
			payload.Entries = append(payload.Entries, orderHistoryJSONEntry{
				Order:     e.order,
				Rig:       e.rig,
				BeadID:    e.id,
				Executed:  e.createdAt.Format(time.RFC3339),
				CreatedAt: e.createdAt,
			})
		}
		return writeCLIJSONLineOrExit(stdout, stderr, "gc order history", payload)
	}

	hasRig := false
	for _, e := range entries {
		if e.rig != "" {
			hasRig = true
			break
		}
	}

	if hasRig {
		fmt.Fprintf(stdout, "%-20s %-15s %-15s %s\n", "ORDER", "RIG", "BEAD", "EXECUTED") //nolint:errcheck
		for _, e := range entries {
			rig := e.rig
			if rig == "" {
				rig = "-"
			}
			fmt.Fprintf(stdout, "%-20s %-15s %-15s %s\n", e.order, rig, e.id, e.createdAt.Format(time.RFC3339)) //nolint:errcheck
		}
	} else {
		fmt.Fprintf(stdout, "%-20s %-15s %s\n", "ORDER", "BEAD", "EXECUTED") //nolint:errcheck
		for _, e := range entries {
			fmt.Fprintf(stdout, "%-20s %-15s %s\n", e.order, e.id, e.createdAt.Format(time.RFC3339)) //nolint:errcheck
		}
	}
	return 0
}

type orderHistoryJSONResult struct {
	SchemaVersion string                  `json:"schema_version"`
	OK            bool                    `json:"ok"`
	Name          string                  `json:"name,omitempty"`
	Rig           string                  `json:"rig,omitempty"`
	Entries       []orderHistoryJSONEntry `json:"entries"`
	Summary       orderHistoryJSONSummary `json:"summary"`
}

type orderHistoryJSONEntry struct {
	Order     string    `json:"order"`
	Rig       string    `json:"rig,omitempty"`
	BeadID    string    `json:"bead_id"`
	Executed  string    `json:"executed"`
	CreatedAt time.Time `json:"created_at"`
}

type orderHistoryJSONSummary struct {
	Total int `json:"total"`
}

// --- gc order sweep-tracking ---

// defaultBulkDeleteConfirmThreshold is the built-in value of
// bulkDeleteConfirmThreshold when GC_BULK_DELETE_CONFIRM_THRESHOLD is unset.
const defaultBulkDeleteConfirmThreshold = 20

// bulkDeleteConfirmThreshold returns the maximum number of eligible retention
// deletions allowed without an explicit --confirm flag. Configurable via
// GC_BULK_DELETE_CONFIRM_THRESHOLD (positive integer); default 20.
func bulkDeleteConfirmThreshold() int {
	if s := os.Getenv("GC_BULK_DELETE_CONFIRM_THRESHOLD"); s != "" {
		var n int
		if _, err := fmt.Sscanf(s, "%d", &n); err == nil && n > 0 {
			return n
		}
	}
	return defaultBulkDeleteConfirmThreshold
}

// validateOrderSweepTrackingDurations checks sweep-tracking's duration flags:
// --stale-after must be positive, and --check-budget must not be negative.
func validateOrderSweepTrackingDurations(staleAfter, checkBudget time.Duration) error {
	if staleAfter <= 0 {
		return errors.New("--stale-after must be positive")
	}
	if checkBudget < 0 {
		return errors.New("--check-budget must not be negative")
	}
	return nil
}

// cmdOrderSweepTrackingWithOptions runs gc order sweep-tracking. maxDelete
// caps the closed-history deletions of one run; <= 0 means no cap.
func cmdOrderSweepTrackingWithOptions(staleAfter, checkBudget time.Duration, includeWisps, dryRun, quiet, confirm bool, maxDelete int, orderNames []string, stdout, stderr io.Writer) int {
	if err := validateOrderSweepTrackingDurations(staleAfter, checkBudget); err != nil {
		fmt.Fprintf(stderr, "gc order sweep-tracking: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "gc order sweep-tracking: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	cfg, err := loadCityConfig(cityPath, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "gc order sweep-tracking: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	onlyOrders := orderNameFilter(orderNames)
	if includeWisps && len(onlyOrders) == 0 {
		fmt.Fprintln(stderr, "gc order sweep-tracking: include-wisps requires at least one order name") //nolint:errcheck // best-effort stderr
		return 1
	}
	requiredTargets, err := orderTrackingSweepRequiredTargetKeysForOrders(cityPath, cfg, onlyOrders)
	if err != nil {
		fmt.Fprintf(stderr, "gc order sweep-tracking: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// wispStore is the store the sweep's wisp-subtree half runs against: on a
	// split city the wisp roots this force-closes are graph class and live in
	// the binding, not in any of the order stores beside them.
	stores, wispStore, openErr := orderTrackingSweepStoresForConfigTargets(cityPath, cfg, requiredTargets)
	if len(stores) == 0 {
		if openErr != nil {
			fmt.Fprintf(stderr, "gc order sweep-tracking: %v\n", openErr) //nolint:errcheck // best-effort stderr
		} else {
			fmt.Fprintln(stderr, "gc order sweep-tracking: no order stores available") //nolint:errcheck // best-effort stderr
		}
		return 1
	}
	now := time.Now()
	// The check budget counts from here, so it covers stale-close and the
	// confirm count as well as the retention checks, on the retention sweep's
	// own wall clock: the one it checks the budget against.
	checkStart := orderTrackingRetentionNow()
	var result orderTrackingSweepResult
	var sweepErr error
	var retentionResult orderTrackingRetentionSweepResult
	var retentionErr error
	// Set when the retention half has to fail the command: the bulk-delete
	// confirm gate held the deletes back, or a sweep the check budget cut
	// short could not be declared to the order runner. By that point
	// stale-close has already run, so normal reporting still happens and the
	// non-zero exit is deferred to the end of the function.
	retentionFailed := false
	// Set when --max-delete stopped the retention sweep with eligible beads
	// still left; the next run continues from them.
	retentionCapped := false
	if dryRun {
		result, sweepErr = sweepStaleOrderTrackingAcrossStoresDryRun(stores, wispStore, now, staleAfter, onlyOrders, includeWisps)
	} else {
		result, sweepErr = sweepStaleOrderTrackingAcrossStores(stores, wispStore, now, staleAfter, onlyOrders, includeWisps)

		// Bulk-delete confirm gate: before any retention deletions, count
		// eligible beads and require --confirm when above
		// GC_BULK_DELETE_CONFIRM_THRESHOLD. The gate covers only the retention
		// sweep — stale-close runs first and unconditionally, so a tripped gate
		// can never wedge the stale-close every caller depends on.
		// Fail-closed: a store read error blocks deletion rather than proceeding
		// unguarded — a degraded store is exactly when accidental mass deletion
		// is most dangerous.
		retentionPolicy := orderTrackingRetentionPolicyForSweep(cfg, checkStart, checkBudget)
		eligible, countErr := countClosedOrderTrackingRetentionEligible(stores, now, retentionPolicy, onlyOrders)
		threshold := bulkDeleteConfirmThreshold()
		switch {
		case countErr != nil:
			fmt.Fprintf(stderr, //nolint:errcheck // best-effort stderr
				"gc order sweep-tracking: cannot count eligible beads for confirm gate: %v — aborting to avoid unguarded bulk delete\n",
				countErr)
			retentionFailed = true
		case eligible > threshold && !confirm:
			fmt.Fprintf(stderr, //nolint:errcheck // best-effort stderr
				"gc order sweep-tracking: %d beads would be deleted — rerun with --confirm to proceed (GC_BULK_DELETE_CONFIRM_THRESHOLD=%d)\n",
				eligible, threshold)
			retentionFailed = true
		default:
			retentionResult, retentionErr = sweepClosedOrderTrackingRetentionAcrossStores(stores, now, retentionPolicy, onlyOrders, maxDelete)
			result.trackingDeleted = retentionResult.deleted
			retentionFailed = !reportOrderTrackingRetentionCutShort(retentionResult, stderr)
			if maxDelete > 0 && retentionResult.deleted >= maxDelete && eligible > retentionResult.deleted {
				retentionCapped = true
			}
		}
	}
	if err := errors.Join(openErr, sweepErr, retentionErr); err != nil {
		fmt.Fprintf(stderr, "gc order sweep-tracking: %v\n", err) //nolint:errcheck // best-effort stderr
		if orderTrackingSweepErrorIsFatal(result, retentionResult, retentionErr) {
			return 1
		}
	}
	if missing := missingOrderTrackingSweepTargetOrders(requiredTargets, result.sweptStoreKeys); len(missing) > 0 {
		fmt.Fprintf(stderr, "gc order sweep-tracking: target store was not swept for %s\n", strings.Join(missing, ", ")) //nolint:errcheck // best-effort stderr
		return 1
	}
	if !quiet {
		verb := "closed"
		deletedClause := fmt.Sprintf(", deleted %d closed order-tracking bead(s)", result.trackingDeleted)
		if retentionCapped {
			deletedClause += fmt.Sprintf(" (stopped at --max-delete %d; the rest is left for the next run)", maxDelete)
		}
		if dryRun {
			verb = "would close"
			deletedClause = ""
		}
		if includeWisps {
			fmt.Fprintf(stdout, "%s %d stale order-tracking bead(s), %d stale order wisp bead(s)%s\n", verb, result.trackingClosed, result.wispClosed, deletedClause) //nolint:errcheck // best-effort stdout
		} else {
			fmt.Fprintf(stdout, "%s %d stale order-tracking bead(s)%s\n", verb, result.trackingClosed, deletedClause) //nolint:errcheck // best-effort stdout
		}
	}
	if retentionFailed {
		return 1
	}
	return 0
}

func orderTrackingSweepErrorIsFatal(result orderTrackingSweepResult, retentionResult orderTrackingRetentionSweepResult, retentionErr error) bool {
	if result.storesSwept == 0 {
		return true
	}
	return retentionErr != nil && retentionResult.storesSwept == 0
}

// orderTrackingRetentionCutShortReason is the outcome-declaration reason each
// store a budget-stopped retention sweep did not finish carries.
const orderTrackingRetentionCutShortReason = "check budget spent before every expired closed run was checked"

// reportOrderTrackingRetentionCutShort reports a retention sweep the check
// budget cut short: a line on stderr naming each store it did not finish and,
// when the command runs as an exec order, a partial outcome declaration. An
// exec order's output is kept only when it exits non-zero, so without the
// declaration a backlog that never catches up would be recorded as a plain
// success on every run. It returns false, having said why on stderr, when the
// declaration could not be written: the command must then exit non-zero.
func reportOrderTrackingRetentionCutShort(result orderTrackingRetentionSweepResult, stderr io.Writer) bool {
	if len(result.cutShort) == 0 {
		return true
	}
	fmt.Fprintf(stderr, "gc order sweep-tracking: the check budget ran out before every expired closed order-tracking bead was checked in %s (%d deleted); the rest wait for the next run\n", //nolint:errcheck // best-effort stderr
		strings.Join(result.cutShort, ", "), result.deleted)
	scopes := make([]orders.ExecOutcomeScope, 0, len(result.cutShort))
	for _, label := range result.cutShort {
		scopes = append(scopes, orders.ExecOutcomeScope{Scope: label, Reason: orderTrackingRetentionCutShortReason})
	}
	err := declareOrderOutcome(orders.ExecOutcome{
		Outcome: orders.ExecOutcomePartial,
		Reason:  fmt.Sprintf("order-tracking retention stopped at its check budget with %d closed bead(s) deleted", result.deleted),
		Scopes:  scopes,
	})
	if err != nil {
		fmt.Fprintf(stderr, "gc order sweep-tracking: %v\n", err) //nolint:errcheck // best-effort stderr
		return false
	}
	return true
}

func orderTrackingSweepRequiredTargetKeysForOrders(cityPath string, cfg *config.City, onlyOrders map[string]struct{}) (map[string][]string, error) {
	if len(onlyOrders) == 0 {
		return nil, nil
	}
	required := make(map[string][]string, len(onlyOrders))
	for scopedName := range onlyOrders {
		name, rig := splitOrderScopedName(scopedName)
		if rig == "" {
			key := orderStoreTargetKey(legacyOrderCityTarget(cityPath, cfg))
			required[key] = append(required[key], scopedName)
			continue
		}
		target, err := resolveOrderStoreTarget(cityPath, cfg, orders.Order{Name: name, Rig: rig})
		if err != nil {
			return nil, fmt.Errorf("resolving target store for %s: %w", scopedName, err)
		}
		key := orderStoreTargetKey(target)
		required[key] = append(required[key], scopedName)
		if legacyOrderCityFallbackNeeded(cityPath, target) {
			legacyKey := orderStoreTargetKey(legacyOrderCityTarget(cityPath, cfg))
			required[legacyKey] = append(required[legacyKey], scopedName)
		}
	}
	return required, nil
}

func splitOrderScopedName(scopedName string) (name, rig string) {
	name, rig, ok := strings.Cut(strings.TrimSpace(scopedName), ":rig:")
	if ok && name != "" && rig != "" {
		return name, rig
	}
	return strings.TrimSpace(scopedName), ""
}

func missingOrderTrackingSweepTargetOrders(requiredTargets map[string][]string, sweptTargets map[string]struct{}) []string {
	if len(requiredTargets) == 0 {
		return nil
	}
	missing := make(map[string]struct{})
	for key, scopedNames := range requiredTargets {
		if _, ok := sweptTargets[key]; ok {
			continue
		}
		for _, scopedName := range scopedNames {
			missing[scopedName] = struct{}{}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	out := make([]string, 0, len(missing))
	for scopedName := range missing {
		out = append(out, scopedName)
	}
	sort.Strings(out)
	return out
}

func orderNameFilter(orderNames []string) map[string]struct{} {
	if len(orderNames) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(orderNames))
	for _, name := range orderNames {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		out[name] = struct{}{}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// findOrder looks up an order by name and optional rig.
// When rig is empty, returns the first match by name (prefers city-level).
// When rig is non-empty, matches exact rig.
func findOrder(aa []orders.Order, name, rig string) (orders.Order, bool) {
	for _, a := range aa {
		if a.Name == name && (rig == "" || a.Rig == rig) {
			return a, true
		}
	}
	return orders.Order{}, false
}

// bdCursorRecentRunsLimit caps the cursor read to the newest tracking beads.
// The seq:<n> cursor is forward-only — every new run records a seq >= all prior
// runs — so the true max(seq) is the newest run, which the canonical
// (created_at DESC, id DESC) order that ApplyListQuery applies places at the
// front; a client-side prefix cut therefore always retains it. This is a
// client-side result cap, NOT a backing pushdown: bdCursor must stay off the
// backing's bounded created-desc read (AllowBackingCreatedLimit), whose id-ASC
// tie-break would drop the newest largest-id row — exactly the max-seq run —
// when a same-second burst exceeds the cap.
const bdCursorRecentRunsLimit = 256

// bdCursor returns the order's run-record seq cursor in one store. With a
// nil head it is the plain max seq (main's behavior). With a head, a seq above
// the event log's head is stale (#8567): it is ignored, and sawStale reports
// it. sawValid reports a seq at or below head.
func bdCursor(store beads.Store, orderName string, head *uint64) (uint64, bool, bool, error) {
	var beadList []beads.Bead
	err := beads.FederatedRead(func() (err error) {
		beadList, err = store.List(beads.ListQuery{
			// Keyed on the owned order-run:<name> label (coordclass.CoordinationOwned):
			// only order dispatch writes it, so no plain bead can crowd the run
			// records out of this bounded window (the #7766 review).
			Label:         orders.RunLabel(orderName),
			IncludeClosed: true,
			Limit:         bdCursorRecentRunsLimit,
			Sort:          beads.SortCreatedDesc,
			TierMode:      beads.TierBoth,
			// Deliberately NOT an AllowBackingCreatedLimit caller. This read reduces to
			// MaxSeqFromLabels — a max over seq, a DIFFERENT column than the created_at
			// sort key — so the backing's id-ASC created-desc limit could drop the newest
			// largest-id row carrying the max seq when a same-second burst exceeds the
			// cap, regressing the event cursor into replaying consumed events. Fetch the
			// full candidate set and let ApplyListQuery cut the canonical
			// (created_at DESC, id DESC) prefix, which keeps the max-seq run at the front.
		})
		return err
	})
	if err != nil {
		if len(beadList) == 0 {
			return 0, false, false, fmt.Errorf("listing event cursor beads for order %q: %w", orderName, err)
		}
		orderLogf("gc order: event cursor lookup partially failed for %s: %v", orderName, err)
	}
	// Only a run record's seq is the order's cursor (orders.IsRunRecord): a
	// plain bead carrying the order:<name> and seq:<n> labels moves nothing
	// (architecture B v2, the #7766 review).
	labelSets := make([][]string, 0, len(beadList))
	for _, b := range beadList {
		if orders.IsRunRecord(b) {
			labelSets = append(labelSets, b.Labels)
		}
	}
	if head == nil {
		return orders.MaxSeqFromLabels(labelSets), true, false, nil
	}
	var cursor uint64
	var sawStale, sawValid bool
	for _, labels := range labelSets {
		for _, l := range labels {
			if !strings.HasPrefix(l, "seq:") {
				continue
			}
			n, perr := strconv.ParseUint(l[4:], 10, 64)
			if perr != nil {
				continue
			}
			if n > *head {
				sawStale = true
				continue
			}
			sawValid = true
			if n > cursor {
				cursor = n
			}
		}
	}
	return cursor, sawValid, sawStale, nil
}

// bdCursorAcrossStores is the max run-record seq across stores. With ep set,
// each seq above the event log's head is stale (#8567, PR #8605 review) and
// ignored, so the cursor is the largest seq at or below head. When every seq
// label is above head, no cursor can be trusted: stale is true and the caller
// holds the check. The cursor is not clamped to head in that case, because a
// head-clamp is redone from the same stale labels on every tick and skips
// events recorded between ticks. With ep nil, the result is the plain max.
func bdCursorAcrossStores(orderName string, ep events.Provider, stores ...beads.Store) (cursor uint64, stale bool, err error) {
	var head *uint64
	if ep != nil {
		h, herr := ep.LatestSeq()
		if herr != nil {
			return 0, false, fmt.Errorf("reading event head for order %q: %w", orderName, herr)
		}
		head = &h
	}
	var sawStale, sawValid bool
	for i, store := range stores {
		if store == nil {
			continue
		}
		seq, valid, staleHere, err := bdCursor(store, orderName, head)
		if err != nil {
			return 0, false, fmt.Errorf("store %d: %w", i, err)
		}
		sawValid = sawValid || valid
		sawStale = sawStale || staleHere
		if seq > cursor {
			cursor = seq
		}
	}
	if head != nil && !sawValid && sawStale {
		orderLogf("gc order: event cursor for %s: every run record seq is above the event log head (seq:%d); holding the check until a run records a seq at or below head (#8567)", orderName, *head)
		return 0, true, nil
	}
	return cursor, false, nil
}

// --- gc order sweep-nudge-mail ---

func newOrderSweepNudgeMailCmd(stdout, stderr io.Writer) *cobra.Command {
	nudgeTTL := nudgeMailSweepDefaultNudgeTTL
	mailTTL := nudgeMailSweepDefaultMailTTL
	unreadMailTTL := nudgeMailSweepDefaultUnreadMailTTL
	dryRun := false
	quiet := false
	cmd := &cobra.Command{
		Use:   "sweep-nudge-mail",
		Short: "Close stale delivered nudge beads and read mail beads",
		Long: `Close stale delivered nudge beads and read mail beads.

Nudge beads that are past --nudge-ttl and not in the live nudge queue are
closed. Read mail beads past --mail-ttl are closed. Closing unread mail is
opt-in: when --unread-mail-ttl (or [mail] unread_retention_ttl) is set, unread
mail beads past it are also closed, so mail nobody ever reads stops showing as
open. Closing is not deleting: a swept bead stays in the store, addressable by
ID, until a purge reclaims it (the reaper order's closed-wisp purge on bd 1.3.1
or newer; the opt-in wisp GC mail arm also reclaims read mail). A budget cap of ` + fmt.Sprintf("%d", nudgeMailSweepCloseBudget) + ` closes
per invocation prevents runaway sweeps under load.

Use --dry-run to log what would be closed without making any changes.
The controller watchdog also runs this sweep automatically every 5 minutes.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			mailTTLExplicit := cmd.Flags().Changed("mail-ttl")
			unreadMailTTLExplicit := cmd.Flags().Changed("unread-mail-ttl")
			if cmdOrderSweepNudgeMail(nudgeTTL, mailTTL, unreadMailTTL, mailTTLExplicit, unreadMailTTLExplicit, dryRun, quiet, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().DurationVar(&nudgeTTL, "nudge-ttl", nudgeMailSweepDefaultNudgeTTL, "min age before a delivered nudge bead is GC'd")
	cmd.Flags().DurationVar(&mailTTL, "mail-ttl", nudgeMailSweepDefaultMailTTL, "min age before a read mail bead is closed; 0 disables the mail-close phase (default: cfg.Mail.RetentionTTL when set, else "+nudgeMailSweepDefaultMailTTL.String()+")")
	cmd.Flags().DurationVar(&unreadMailTTL, "unread-mail-ttl", nudgeMailSweepDefaultUnreadMailTTL, "min age before an unread mail bead is closed; 0 disables (default: cfg.Mail.UnreadRetentionTTL when set, else disabled)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "log what would be closed; make no changes")
	cmd.Flags().BoolVar(&quiet, "quiet", false, "suppress success output")
	return cmd
}

// validateNudgeMailSweepFlags checks the sweep-nudge-mail flags before any
// city is resolved. --nudge-ttl must stay positive (there is no "disabled"
// meaning for it). --mail-ttl may be an explicit 0 -- that is the CLI's way
// to disable the mail-close phase (see nudgeMailSweepMailTTLForConfig /
// sweepStaleNudgeMail) -- but a negative value is rejected either way, and an
// unset flag is left for config resolution rather than validated here.
// --unread-mail-ttl follows the same rule: an explicit 0 disables the opt-in
// unread-mail phase, a negative value is rejected, and an unset flag is left
// for config resolution.
func validateNudgeMailSweepFlags(nudgeTTL, mailTTL, unreadMailTTL time.Duration, mailTTLExplicit, unreadMailTTLExplicit bool) error {
	if nudgeTTL <= 0 {
		return fmt.Errorf("--nudge-ttl must be positive")
	}
	if mailTTLExplicit && mailTTL < 0 {
		return fmt.Errorf("--mail-ttl must not be negative")
	}
	if unreadMailTTLExplicit && unreadMailTTL < 0 {
		return fmt.Errorf("--unread-mail-ttl must not be negative")
	}
	return nil
}

func cmdOrderSweepNudgeMail(nudgeTTL, mailTTL, unreadMailTTL time.Duration, mailTTLExplicit, unreadMailTTLExplicit, dryRun, quiet bool, stdout, stderr io.Writer) int {
	if err := validateNudgeMailSweepFlags(nudgeTTL, mailTTL, unreadMailTTL, mailTTLExplicit, unreadMailTTLExplicit); err != nil {
		fmt.Fprintf(stderr, "gc order sweep-nudge-mail: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "gc order sweep-nudge-mail: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	store, err := openStoreAtForCity(cityPath, cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "gc order sweep-nudge-mail: %v\n", err)     //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, "hint: run \"gc doctor\" for diagnostics") //nolint:errcheck // best-effort stderr
		return 1
	}
	defer closeBeadStoreHandle(store) //nolint:errcheck // best-effort

	// Load nudge state to protect live nudge IDs from being swept. A missing
	// state file is not an error (the snapshot is empty), so any error
	// here is a real read/parse failure: fail closed rather than sweeping with
	// no live-ID protection, which could close beads for in-flight nudges.
	nudgeState, stateErr := openNudgeQueue(cityPath, beads.NudgesStore{}).Queue.Snapshot()
	if stateErr != nil {
		fmt.Fprintf(stderr, "gc order sweep-nudge-mail: %v\n", stateErr) //nolint:errcheck // best-effort stderr
		return 1
	}
	statePtr := &nudgeState

	if !mailTTLExplicit {
		// Read the TTL default straight from city.toml. openStoreAtForCity above
		// already loaded the city config through loadCityConfig, but it does not
		// hand that config back to this caller, so the value is read again here.
		mailTTL = nudgeMailSweepMailTTLForCity(cityPath, mailTTL, stderr)
	}
	if !unreadMailTTLExplicit {
		unreadMailTTL = nudgeMailSweepUnreadMailTTLForCity(cityPath, unreadMailTTL, stderr)
	}

	now := time.Now()
	// Route each phase to its coordination class, the way the controller's
	// nudge-mail sweep watchdog already does (city_runtime.go, via
	// nudgesBeadStore/mailBeadStore). Left unrouted, the CLI sweep reads an empty
	// backlog on a relocated city and reports success while the real one grows.
	// cfg is nil deliberately: resolveClassStore ignores it, and loading config
	// here would stomp the process-wide feature-flag globals (see the
	// resolveCLIStorageRoutes doc).
	nudges := cliNudgesStore(store, nil, cityPath)
	mail := cliMailStore(store, nil, cityPath)
	if dryRun {
		return cmdOrderSweepNudgeMailDryRun(nudges, mail, statePtr, now, nudgeTTL, mailTTL, unreadMailTTL, quiet, stdout, stderr)
	}
	return cmdOrderSweepNudgeMailRun(nudges, mail, statePtr, now, nudgeTTL, mailTTL, unreadMailTTL, quiet, stdout, stderr)
}

func cmdOrderSweepNudgeMailDryRun(nudges beads.NudgesStore, mail beads.MailStore, nudgeState *nudgequeue.State, now time.Time, nudgeTTL, mailTTL, unreadMailTTL time.Duration, quiet bool, stdout, stderr io.Writer) int {
	counts, err := countStaleNudgeMail(nudges, mail, nudgeState, now, nudgeTTL, mailTTL, unreadMailTTL, nudgeMailSweepCloseBudget)
	if err != nil {
		fmt.Fprintf(stderr, "gc order sweep-nudge-mail: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if quiet {
		return 0
	}
	if counts.NudgeClosed == 0 && counts.MailClosed == 0 {
		fmt.Fprintln(stdout, "nudge-mail-sweep: nothing to close (0 stale nudge beads, 0 stale mail beads)") //nolint:errcheck // best-effort stdout
		return 0
	}
	fmt.Fprintf(stdout, "[DRY RUN] nudge-mail-sweep: would close %d nudge bead(s), %d mail bead(s)  (no changes made)\n", //nolint:errcheck
		counts.NudgeClosed, counts.MailClosed)
	return 0
}

func cmdOrderSweepNudgeMailRun(nudges beads.NudgesStore, mail beads.MailStore, nudgeState *nudgequeue.State, now time.Time, nudgeTTL, mailTTL, unreadMailTTL time.Duration, quiet bool, stdout, stderr io.Writer) int {
	result, sweepErr := sweepStaleNudgeMail(nudges, mail, nudgeState, now, nudgeTTL, mailTTL, unreadMailTTL, nudgeMailSweepCloseBudget)

	if sweepErr != nil {
		// Per-bead errors are joined via errors.Join (Unwrap() []error): print each
		// to stderr and continue; the overall sweep is not fatal. A fatal list error
		// is a single wrapped error that does not implement that interface: surface
		// it and fail so an unreadable store does not silently "succeed".
		type unwrapper interface{ Unwrap() []error }
		if u, ok := sweepErr.(unwrapper); ok {
			for _, e := range u.Unwrap() {
				fmt.Fprintf(stderr, "nudge-mail-sweep: ERROR %v — skipping\n", e) //nolint:errcheck // best-effort stderr
			}
		} else {
			fmt.Fprintf(stderr, "gc order sweep-nudge-mail: %v\n", sweepErr) //nolint:errcheck // best-effort stderr
			return 1
		}
	}

	if quiet {
		return 0
	}

	total := result.NudgeClosed + result.MailClosed
	if total == 0 {
		fmt.Fprintln(stdout, "nudge-mail-sweep: nothing to close (0 stale nudge beads, 0 stale mail beads)") //nolint:errcheck // best-effort stdout
		return 0
	}
	budgetLine := fmt.Sprintf("[budget: %d/%d used]", total, nudgeMailSweepCloseBudget)
	if total >= nudgeMailSweepCloseBudget {
		budgetLine = fmt.Sprintf("[budget: %d/%d — cap reached, re-run to continue]", total, nudgeMailSweepCloseBudget)
	}
	fmt.Fprintf(stdout, "nudge-mail-sweep: closed %d nudge bead(s), %d mail bead(s)  %s\n", //nolint:errcheck // best-effort stdout
		result.NudgeClosed, result.MailClosed, budgetLine)
	return 0
}

// Package orders provides parsing, scanning, and trigger evaluation for Gas City
// orders. Orders are discovered from flat top-level orders/<name>.toml files,
// with optional legacy-infix orders/<name>.order.toml support. Older PackV1
// subdirectory layouts are rejected with migration guidance.
package orders

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Order is a parsed order definition from a discovered order file.
type Order struct {
	// Name is derived from the discovered filename or directory name (not from TOML).
	Name string `toml:"-"`
	// skipAliases lists alternate names that match [orders].skip without changing
	// the order's canonical runtime name.
	skipAliases []string
	// Description explains what this order does.
	Description string `toml:"description,omitempty"`
	// Formula is the formula name to dispatch when the trigger fires.
	// Mutually exclusive with Exec.
	Formula string `toml:"formula,omitempty"`
	// Exec is a shell command run directly by the controller, bypassing
	// the agent pipeline. Mutually exclusive with Formula.
	Exec string `toml:"exec,omitempty"`
	// Scope controls how the order is instantiated during pack expansion:
	// "city" registers the order exactly once regardless of how many rigs
	// import the pack; "rig" (the default when empty) registers it once per
	// importing rig. Mirrors [[named_session]].scope.
	Scope string `toml:"scope,omitempty"`
	// Trigger is the order scheduler selector: "cooldown", "cron",
	// "condition", "event", or "manual". This is distinct from the
	// separate "gate" concepts used elsewhere in the system.
	Trigger string `toml:"trigger"`
	// Interval is the minimum time between runs (for cooldown triggers). Go duration string.
	Interval string `toml:"interval,omitempty"`
	// Schedule is a cron-like expression (for cron triggers).
	Schedule string `toml:"schedule,omitempty"`
	// TZ is the IANA time zone (e.g. "America/New_York") in which cron
	// schedule fields are evaluated. Empty inherits the city-wide
	// [workspace] timezone default (stamped at scan time), then falls back
	// to the process-local zone. Invalid names are rejected at order
	// validation — never silently ignored.
	TZ string `toml:"tz,omitempty"`
	// Check is a shell command that returns exit 0 when the formula should run (for condition triggers).
	Check string `toml:"check,omitempty"`
	// On is the event type an event trigger matches, or a comma-separated
	// list of event types any of which matches (for event triggers). E.g.,
	// "bead.closed" or "bead.created,bead.updated".
	On string `toml:"on,omitempty"`
	// Pool is the target agent/pool for dispatching the wisp.
	Pool string `toml:"pool,omitempty"`
	// Timeout is the per-order timeout. Go duration string (e.g., "90s").
	// Defaults to 300s for exec, 30s for formula. [orders] max_timeout caps it.
	Timeout string `toml:"timeout,omitempty"`
	// CheckTimeout is the deadline for a condition trigger's `check` command
	// (distinct from Timeout, which bounds the dispatched exec/formula). Go
	// duration string. Defaults to 10s when unset. Raise it for checks that
	// must query a slow backing store (e.g. a managed-Dolt work store at
	// 1-2s per read): a check killed before it can prove its condition holds
	// makes the order silently never fire (gastownhall/gascity ga-ocypq2).
	CheckTimeout string `toml:"check_timeout,omitempty"`
	// Enabled controls whether the order is active. Defaults to true.
	Enabled *bool `toml:"enabled,omitempty"`
	// Idempotent marks an order whose dispatch is safe to repeat (a sweep/
	// feeder whose re-run is a no-op, e.g. routes only unrouted work, or
	// nudges an idle pool). Such orders fail OPEN when the single-flight /
	// open-work gate times out under store contention: they dispatch anyway
	// rather than be starved, since a duplicate run causes no harm
	// (gastownhall/gascity#2893). Non-idempotent orders (the
	// default, false) keep failing CLOSED on gate timeout.
	Idempotent bool `toml:"idempotent,omitempty"`
	// NoWorkGate opts an order out of the dispatcher's open-work gates
	// entirely. It is for pure probes/sweeps that track NO bead work —
	// e.g. provider-health-probe, a cooldown probe that only refreshes a
	// cache. The open-work gates issue bd list/query reads against the
	// store, bounded by orderGateTimeout; on store slowness they time out
	// and the order is skipped every cycle (gastownhall/gascity#2893
	// dispatch starvation), so the probe never runs and its cache goes
	// stale. Setting NoWorkGate skips both gates so the order dispatches
	// on its trigger schedule regardless of store health. Single-flight
	// is the author's responsibility: the order must be self-idempotent
	// or interval-bounded, since no gate prevents an overlapping re-run.
	NoWorkGate bool `toml:"no_work_gate,omitempty"`
	// ReservedDispatch opts an order into the dispatcher's bounded
	// reserved-capacity lane: a small, capped budget of dispatch slots set
	// aside so core fleet-health orders (beads-health, gate-sweep,
	// dolt-health) always get to run even when general dispatch capacity is
	// saturated. Declaring this in TOML is the only way to grant reserved
	// eligibility — the dispatcher must never name-match specific order
	// names or maintain a multi-level priority system in Go. Defaults to
	// false: every order is opted out unless it explicitly sets
	// reserved_dispatch = true. A higher-priority formula layer that
	// redefines an order by name replaces it wholesale (see scanner.go),
	// so reserved eligibility is inherited only by explicit redeclaration,
	// never implicitly by name. The actual capped-budget dispatch behavior
	// is implemented separately (gastownhall/gascity ga-1ocm3f); this field
	// only declares eligibility.
	ReservedDispatch bool `toml:"reserved_dispatch,omitempty"`
	// Env is a map of environment variables exported into an exec
	// order's child process. Use the `[order.env]` TOML table to
	// override thresholds (e.g. GC_DOCTOR_LATENCY_WARN_S) without
	// editing the order's shell scripts or the controller's parent
	// environment. Env is supported only for exec orders; controller-
	// owned routing and identity keys are rejected before dispatch.
	Env map[string]string `toml:"env,omitempty"`
	// RequiresBackend restricts the order to bead scopes whose store uses one
	// of the named backends: "dolt", "doltlite", "postgres" or "http". Empty
	// (the default) means the order runs on every backend. An order whose work
	// only makes sense against a Dolt server (dolt health, backups, compaction)
	// declares ["dolt"]; the dispatcher then never runs it for a scope on any
	// other backend and reports it as inapplicable rather than failed. Any
	// other value, or an empty list, fails validation. An older gc that does
	// not know the key ignores it and keeps dispatching the order.
	RequiresBackend []string `toml:"requires_backend,omitempty"`
	// Params declares the named arguments this order accepts through the
	// dispatch args channel (webhook rules and `gc order run --var`). A param
	// marked required must be present in the dispatch vars or the order refuses
	// to fire. Use the `[order.params]` TOML table, e.g. `repo = { required = true }`.
	Params map[string]OrderParam `toml:"params,omitempty"`
	// Source is the absolute file path to the discovered order file (set by scanner, not from TOML).
	Source string `toml:"-"`
	// FormulaLayer is the formula layer directory this order was
	// scanned from (set by scanner, not from TOML).
	FormulaLayer string `toml:"-"`
	// Rig is the rig name this order is scoped to. Empty for city-level orders.
	// Set by the scanning caller, not from TOML.
	Rig string `toml:"-"`
}

// OrderParam describes one declared order parameter in the `[order.params]`
// table.
type OrderParam struct {
	// Required makes dispatch fail when the param is absent from the vars
	// supplied by the args channel.
	Required bool `toml:"required,omitempty"`
}

// ScopedName returns a rig-qualified key for label scoping.
// City-level: "dolt-health". Rig-level: "dolt-health:rig:demo-repo".
func (a *Order) ScopedName() string {
	if a.Rig == "" {
		return a.Name
	}
	return a.Name + ":rig:" + a.Rig
}

type orderDecode struct {
	Description      string                `toml:"description,omitempty"`
	Formula          string                `toml:"formula,omitempty"`
	Exec             string                `toml:"exec,omitempty"`
	Scope            string                `toml:"scope,omitempty"`
	Trigger          string                `toml:"trigger,omitempty"`
	Gate             string                `toml:"gate,omitempty"`
	Interval         string                `toml:"interval,omitempty"`
	Schedule         string                `toml:"schedule,omitempty"`
	TZ               string                `toml:"tz,omitempty"`
	Check            string                `toml:"check,omitempty"`
	On               string                `toml:"on,omitempty"`
	Pool             string                `toml:"pool,omitempty"`
	Timeout          string                `toml:"timeout,omitempty"`
	CheckTimeout     string                `toml:"check_timeout,omitempty"`
	Enabled          *bool                 `toml:"enabled,omitempty"`
	Idempotent       bool                  `toml:"idempotent,omitempty"`
	NoWorkGate       bool                  `toml:"no_work_gate,omitempty"`
	ReservedDispatch bool                  `toml:"reserved_dispatch,omitempty"`
	Env              map[string]string     `toml:"env,omitempty"`
	Params           map[string]OrderParam `toml:"params,omitempty"`
	RequiresBackend  []string              `toml:"requires_backend,omitempty"`
	SkipAliases      []string              `toml:"skip_aliases,omitempty"`
}

func (d orderDecode) normalized() Order {
	trigger := d.Trigger
	if trigger == "" {
		trigger = d.Gate
	}
	return Order{
		Description:      d.Description,
		Formula:          d.Formula,
		Exec:             d.Exec,
		Scope:            d.Scope,
		Trigger:          trigger,
		Interval:         d.Interval,
		Schedule:         d.Schedule,
		TZ:               d.TZ,
		Check:            d.Check,
		On:               d.On,
		Pool:             d.Pool,
		Timeout:          d.Timeout,
		CheckTimeout:     d.CheckTimeout,
		Enabled:          d.Enabled,
		Idempotent:       d.Idempotent,
		NoWorkGate:       d.NoWorkGate,
		ReservedDispatch: d.ReservedDispatch,
		Env:              d.Env,
		Params:           d.Params,
		RequiresBackend:  d.RequiresBackend,
		skipAliases:      d.SkipAliases,
	}
}

// orderFile wraps the TOML structure with an [order] header.
type orderFile struct {
	Order orderDecode `toml:"order"`
}

// IsEnabled reports whether the order is enabled. Defaults to true if not set.
func (a *Order) IsEnabled() bool {
	if a.Enabled == nil {
		return true
	}
	return *a.Enabled
}

// IsExec reports whether this order uses exec (script) dispatch
// rather than formula (wisp) dispatch.
func (a *Order) IsExec() bool {
	return a.Exec != ""
}

// IsCityScoped reports whether the order is city-scoped, i.e. instantiated
// exactly once during pack expansion regardless of how many rigs import the
// pack. The default (empty Scope) is rig-scoped.
func (a *Order) IsCityScoped() bool {
	return a.Scope == "city"
}

// RequiresBackendValues returns the backend names requires_backend accepts,
// in documentation order.
func RequiresBackendValues() []string {
	return []string{"dolt", "doltlite", "postgres", "http"}
}

// AppliesToBackend reports whether the order may run for a bead scope whose
// store uses backend. An order that declares no requires_backend applies to
// every backend; one that does applies only to the backends it names.
func (a *Order) AppliesToBackend(backend string) bool {
	if a.RequiresBackend == nil {
		return true
	}
	return slices.Contains(a.RequiresBackend, backend)
}

// TimeoutOrDefault returns the order's configured timeout, or the
// default: 300s for exec orders, 30s for formula orders.
func (a *Order) TimeoutOrDefault() time.Duration {
	if a.Timeout != "" {
		if d, err := time.ParseDuration(a.Timeout); err == nil {
			return d
		}
	}
	if a.IsExec() {
		return 300 * time.Second
	}
	return 30 * time.Second
}

// defaultConditionCheckTimeout is the condition trigger's check-command
// deadline when the order does not set check_timeout. It is the single source
// for that fallback: checkCondition uses it when ConditionTimeout is unset and
// CheckTimeoutOrDefault returns it for an unset or invalid check_timeout.
const defaultConditionCheckTimeout = 10 * time.Second

// CheckTimeoutOrDefault returns the condition trigger's check-command
// deadline: the parsed check_timeout, or defaultConditionCheckTimeout when
// unset or unparseable. Used to populate TriggerOptions.ConditionTimeout so
// a store-backed check gets enough time to prove its condition holds.
func (a *Order) CheckTimeoutOrDefault() time.Duration {
	if a.CheckTimeout != "" {
		if d, err := time.ParseDuration(a.CheckTimeout); err == nil && d > 0 {
			return d
		}
	}
	return defaultConditionCheckTimeout
}

// Parse decodes TOML data into an Order.
func Parse(data []byte) (Order, error) {
	var af orderFile
	if _, err := toml.Decode(string(data), &af); err != nil {
		return Order{}, fmt.Errorf("parsing order: %w", err)
	}
	return af.Order.normalized(), nil
}

// validateRequiresBackend rejects a requires_backend list that is empty or
// names anything but a known backend. A misspelled backend would otherwise make
// the order silently inapplicable everywhere.
func validateRequiresBackend(a Order) error {
	if a.RequiresBackend == nil {
		return nil
	}
	if len(a.RequiresBackend) == 0 {
		return fmt.Errorf("order %q: requires_backend must name at least one backend (want any of %s), or be omitted", a.Name, strings.Join(RequiresBackendValues(), ", "))
	}
	known := RequiresBackendValues()
	for _, backend := range a.RequiresBackend {
		if !slices.Contains(known, backend) {
			return fmt.Errorf("order %q: unknown requires_backend %q (want any of %s)", a.Name, backend, strings.Join(known, ", "))
		}
	}
	return nil
}

// EventTypes returns the event types an event trigger's On field matches: a
// single type ("bead.closed") or each element of a comma-separated list
// ("bead.created,bead.updated"), with surrounding whitespace trimmed and the
// declared order kept. It returns nil when On is empty. It is the single
// parser for On; Validate and CheckTrigger both read the list through it.
func (a Order) EventTypes() []string {
	if a.On == "" {
		return nil
	}
	types := make([]string, 0, strings.Count(a.On, ",")+1)
	for _, t := range strings.Split(a.On, ",") {
		types = append(types, strings.TrimSpace(t))
	}
	return types
}

// Validate checks an Order for structural correctness based on its trigger type.
func Validate(a Order) error {
	// formula XOR exec — exactly one required.
	if a.Formula == "" && a.Exec == "" {
		return fmt.Errorf("order %q: formula or exec is required", a.Name)
	}
	if a.Formula != "" && a.Exec != "" {
		return fmt.Errorf("order %q: formula and exec are mutually exclusive", a.Name)
	}
	if len(a.Env) > 0 && a.Exec == "" {
		return fmt.Errorf("order %q: env is supported only for exec orders", a.Name)
	}
	// Exec orders must not have a pool (no agent pipeline).
	if a.Exec != "" && a.Pool != "" {
		return fmt.Errorf("order %q: exec orders cannot have a pool", a.Name)
	}
	for key := range a.Env {
		if strings.TrimSpace(key) == "" {
			return fmt.Errorf("order %q: env key is required", a.Name)
		}
		if strings.Contains(key, "=") {
			return fmt.Errorf("order %q: invalid env key %q: must not contain '='", a.Name, key)
		}
	}
	for name := range a.Params {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("order %q: param name is required", a.Name)
		}
	}
	if err := validateRequiresBackend(a); err != nil {
		return err
	}
	// Scope, if set, must be a known value. Empty defaults to rig-scoped.
	switch a.Scope {
	case "", "city", "rig":
	default:
		return fmt.Errorf("order %q: unknown scope %q (want \"city\" or \"rig\")", a.Name, a.Scope)
	}
	// Validate timeout if set.
	if a.Timeout != "" {
		if _, err := time.ParseDuration(a.Timeout); err != nil {
			return fmt.Errorf("order %q: invalid timeout %q: %w", a.Name, a.Timeout, err)
		}
	}
	// Validate check_timeout if set. Unlike timeout, a non-positive value is
	// also rejected: CheckTimeoutOrDefault silently reverts a zero or negative
	// check_timeout to defaultConditionCheckTimeout, which would re-create the
	// fixed-deadline condition starvation this field exists to prevent, so a
	// typo like "60" (missing unit) or "0s" must fail at load instead of
	// passing silently.
	if a.CheckTimeout != "" {
		d, err := time.ParseDuration(a.CheckTimeout)
		if err != nil {
			return fmt.Errorf("order %q: invalid check_timeout %q: %w", a.Name, a.CheckTimeout, err)
		}
		if d <= 0 {
			return fmt.Errorf("order %q: check_timeout %q must be a positive duration", a.Name, a.CheckTimeout)
		}
	}
	// Validate tz if set. A bad zone must fail loudly at load time; a silent
	// fallback would move the order's schedule to a different wall clock.
	if a.TZ != "" {
		if _, err := time.LoadLocation(a.TZ); err != nil {
			return fmt.Errorf("order %q: invalid tz %q: %w", a.Name, a.TZ, err)
		}
	}
	switch a.Trigger {
	case "cooldown":
		if a.Interval == "" {
			return fmt.Errorf("order %q: cooldown trigger requires interval", a.Name)
		}
		if _, err := time.ParseDuration(a.Interval); err != nil {
			return fmt.Errorf("order %q: invalid interval %q: %w", a.Name, a.Interval, err)
		}
	case "cron":
		if a.Schedule == "" {
			return fmt.Errorf("order %q: cron trigger requires schedule", a.Name)
		}
		// An unparseable schedule must fail loudly at discovery, the same way
		// a bad tz does. The runtime matcher can only report such a field as
		// "not matched", which yields an order that silently never fires.
		if err := ValidateCronSchedule(a.Schedule); err != nil {
			return fmt.Errorf("order %q: invalid schedule %q: %w", a.Name, a.Schedule, err)
		}
	case "condition":
		if a.Check == "" {
			return fmt.Errorf("order %q: condition trigger requires check command", a.Name)
		}
	case "event":
		if a.On == "" {
			return fmt.Errorf("order %q: event trigger requires on (event type)", a.Name)
		}
		seen := make(map[string]struct{})
		for _, t := range a.EventTypes() {
			if t == "" {
				return fmt.Errorf("order %q: on %q lists an empty event type", a.Name, a.On)
			}
			if _, dup := seen[t]; dup {
				return fmt.Errorf("order %q: on %q lists event type %q twice", a.Name, a.On, t)
			}
			seen[t] = struct{}{}
		}
	case "manual":
		// No additional fields required.
	case "webhook":
		// Webhook-dispatched orders declare the named args they accept so the
		// receiver can validate required params before dispatch. An order with
		// no [order.params] could never receive webhook args meaningfully.
		if len(a.Params) == 0 {
			return fmt.Errorf("order %q: webhook trigger requires a non-empty [order.params]", a.Name)
		}
	case "":
		return fmt.Errorf("order %q: trigger is required", a.Name)
	default:
		return fmt.Errorf("order %q: unknown trigger type %q", a.Name, a.Trigger)
	}
	return nil
}

// MissingRequiredParams returns the names of declared-required params that are
// absent from vars, sorted. It returns nil when every required param is present.
//
// A required param is "missing" when its key is absent OR its value is empty:
// webhook arg extraction renders a template whose payload path does not resolve
// to the empty string and still inserts the key, so a presence-only check would
// fire an order with an empty required value. Treating empty-as-absent makes
// `required = true` mean required-and-non-empty for both webhook dispatch and
// `gc order run --var key=` (an explicitly-empty value is not a supplied value).
func (a *Order) MissingRequiredParams(vars map[string]string) []string {
	var missing []string
	for name, p := range a.Params {
		if !p.Required {
			continue
		}
		if strings.TrimSpace(vars[name]) == "" {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	return missing
}

// ValidateRequiredParams returns an error naming any declared-required params
// absent from the dispatch vars. A nil return means dispatch may proceed.
func ValidateRequiredParams(a Order, vars map[string]string) error {
	missing := a.MissingRequiredParams(vars)
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("order %q: missing required param(s): %s", a.ScopedName(), strings.Join(missing, ", "))
}

package orders

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	data := []byte(`
[order]
description = "Generate daily digest"
formula = "mol-digest-generate"
trigger = "cooldown"
interval = "24h"
pool = "dog"
`)
	a, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if a.Formula != "mol-digest-generate" {
		t.Errorf("Formula = %q, want %q", a.Formula, "mol-digest-generate")
	}
	if a.Trigger != "cooldown" {
		t.Errorf("Trigger = %q, want %q", a.Trigger, "cooldown")
	}
	if a.Interval != "24h" {
		t.Errorf("Interval = %q, want %q", a.Interval, "24h")
	}
	if a.Pool != "dog" {
		t.Errorf("Pool = %q, want %q", a.Pool, "dog")
	}
	if a.Description != "Generate daily digest" {
		t.Errorf("Description = %q, want %q", a.Description, "Generate daily digest")
	}
}

func TestParseEnabledDefault(t *testing.T) {
	data := []byte(`
[order]
formula = "test"
trigger = "manual"
`)
	a, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !a.IsEnabled() {
		t.Error("IsEnabled() = false, want true (default)")
	}
}

func TestParseEnabledExplicitFalse(t *testing.T) {
	data := []byte(`
[order]
formula = "test"
trigger = "manual"
enabled = false
`)
	a, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if a.IsEnabled() {
		t.Error("IsEnabled() = true, want false")
	}
}

func TestParseInvalid(t *testing.T) {
	_, err := Parse([]byte(`not valid toml {{{`))
	if err == nil {
		t.Fatal("Parse should fail on invalid TOML")
	}
}

func TestParseIdempotent(t *testing.T) {
	on, err := Parse([]byte("[order]\nexec = \"true\"\ntrigger = \"cooldown\"\ninterval = \"1m\"\nidempotent = true\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !on.Idempotent {
		t.Error("Idempotent = false, want true")
	}
	off, err := Parse([]byte("[order]\nexec = \"true\"\ntrigger = \"cooldown\"\ninterval = \"1m\"\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if off.Idempotent {
		t.Error("Idempotent = true, want false (default)")
	}
}

// TestOrderNoWorkGateParsed covers vp-cixi.6: an order can opt out of the
// dispatcher's open-work gates via no_work_gate. Pure cooldown probes that
// track no beads (provider-health-probe) set this so a slow Dolt store can't
// time the gate out and skip the probe every cycle (#2893 dispatch starvation).
func TestOrderNoWorkGateParsed(t *testing.T) {
	on, err := Parse([]byte("[order]\nexec = \"true\"\ntrigger = \"cooldown\"\ninterval = \"10m\"\nno_work_gate = true\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !on.NoWorkGate {
		t.Error("NoWorkGate = false, want true")
	}
	off, err := Parse([]byte("[order]\nexec = \"true\"\ntrigger = \"cooldown\"\ninterval = \"10m\"\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if off.NoWorkGate {
		t.Error("NoWorkGate = true, want false (default)")
	}
	// Validate must accept the flag (no extra constraint).
	if err := Validate(Order{Name: "probe", Exec: "true", Trigger: "cooldown", Interval: "10m", NoWorkGate: true}); err != nil {
		t.Errorf("Validate with NoWorkGate: %v", err)
	}
}

// TestProviderHealthProbeOrderOptsOutOfWorkGate covers the deployed shape of
// provider-health-probe (vp-cixi.6 GAP D): a cooldown-triggered exec probe on
// a 10m interval with a real 120s timeout. The shipped pack will flip
// no_work_gate = true (sling S-1) so the dispatcher skips its open-work gates
// and a slow Dolt store can no longer time them out and skip the probe every
// cycle (#2893 dispatch starvation). This test pins the parse shape so the
// pack flip is mechanically known to be valid: WITH the flag the order opts
// out and passes Validate; WITHOUT it the order parses as a plain cooldown
// probe (NoWorkGate == false, the pre-S-1 default).
func TestProviderHealthProbeOrderOptsOutOfWorkGate(t *testing.T) {
	base := `[order]
description = "Probe provider health"
exec = "$ORDER_DIR/scripts/provider-health-probe.sh"
trigger = "cooldown"
interval = "10m"
timeout = "120s"
`
	on, err := Parse([]byte(base + "no_work_gate = true\n"))
	if err != nil {
		t.Fatalf("Parse (with flag): %v", err)
	}
	if !on.NoWorkGate {
		t.Error("NoWorkGate = false, want true for opted-out probe")
	}
	if on.Trigger != "cooldown" || on.Interval != "10m" || on.Timeout != "120s" {
		t.Errorf("probe shape mismatch: trigger=%q interval=%q timeout=%q", on.Trigger, on.Interval, on.Timeout)
	}
	if err := Validate(Order{
		Name:       "provider-health-probe",
		Exec:       "$ORDER_DIR/scripts/provider-health-probe.sh",
		Trigger:    "cooldown",
		Interval:   "10m",
		Timeout:    "120s",
		NoWorkGate: true,
	}); err != nil {
		t.Errorf("Validate provider-health-probe with NoWorkGate: %v", err)
	}

	off, err := Parse([]byte(base))
	if err != nil {
		t.Fatalf("Parse (without flag): %v", err)
	}
	if off.NoWorkGate {
		t.Error("NoWorkGate = true, want false (default) for probe without the flag")
	}
}

// TestOrderReservedDispatchParsed covers ga-xxyzgq: a pack author declares an
// order eligible for the dispatcher's bounded reserved-dispatch lane via
// reserved_dispatch, in TOML, with no name-based logic in Go. Every order is
// opted out by default; only the 3 bundled core-health orders (beads-health,
// gate-sweep, dolt-health) set the flag. This test pins their deployed shape by
// parsing the shipped TOML files themselves, the same way
// TestProviderHealthProbeOrderOptsOutOfWorkGate pins provider-health-probe's —
// the actual capped-budget dispatch behavior that consumes this flag is
// separate (gastownhall/gascity ga-1ocm3f).
func TestOrderReservedDispatchParsed(t *testing.T) {
	on, err := Parse([]byte("[order]\nexec = \"true\"\ntrigger = \"cooldown\"\ninterval = \"30s\"\nreserved_dispatch = true\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !on.ReservedDispatch {
		t.Error("ReservedDispatch = false, want true")
	}
	off, err := Parse([]byte("[order]\nexec = \"true\"\ntrigger = \"cooldown\"\ninterval = \"30s\"\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if off.ReservedDispatch {
		t.Error("ReservedDispatch = true, want false (default)")
	}
	// Validate must accept the flag (no extra constraint).
	if err := Validate(Order{Name: "probe", Exec: "true", Trigger: "cooldown", Interval: "30s", ReservedDispatch: true}); err != nil {
		t.Errorf("Validate with ReservedDispatch: %v", err)
	}

	// Pin the deployed shape of the 3 bundled core-health orders by reading the
	// files themselves — an embedded copy would stay green if a shipped pack
	// dropped the flag.
	bundled := []struct {
		name string
		path string
	}{
		{"beads-health", "../bootstrap/packs/core/orders/beads-health.toml"},
		{"gate-sweep", "../bootstrap/packs/core/orders/gate-sweep.toml"},
		{"dolt-health", "../../examples/bd/dolt/orders/dolt-health.toml"},
	}
	for _, b := range bundled {
		data, err := os.ReadFile(b.path)
		if err != nil {
			t.Fatalf("%s: ReadFile %s: %v", b.name, b.path, err)
		}
		a, err := Parse(data)
		if err != nil {
			t.Fatalf("%s: Parse: %v", b.name, err)
		}
		if !a.ReservedDispatch {
			t.Errorf("%s: ReservedDispatch = false, want true", b.name)
		}
	}

	// An ordinary order outside the bundle stays opted out with no explicit
	// flag — the default, not a name-based check in Go.
	ordinary, err := Parse([]byte(`[order]
description = "Generate daily digest"
formula = "mol-digest-generate"
trigger = "cooldown"
interval = "24h"
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ordinary.ReservedDispatch {
		t.Error("ReservedDispatch = true, want false (default) for an ordinary order")
	}
}

func TestValidateCooldown(t *testing.T) {
	a := Order{Name: "digest", Formula: "mol-digest", Trigger: "cooldown", Interval: "24h"}
	if err := Validate(a); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestValidateCooldownMissingInterval(t *testing.T) {
	a := Order{Name: "digest", Formula: "mol-digest", Trigger: "cooldown"}
	if err := Validate(a); err == nil {
		t.Error("Validate should fail: cooldown without interval")
	}
}

func TestValidateCooldownBadInterval(t *testing.T) {
	a := Order{Name: "digest", Formula: "mol-digest", Trigger: "cooldown", Interval: "not-a-duration"}
	if err := Validate(a); err == nil {
		t.Error("Validate should fail: invalid interval")
	}
}

func TestValidateCron(t *testing.T) {
	a := Order{Name: "cleanup", Formula: "mol-cleanup", Trigger: "cron", Schedule: "0 3 * * *"}
	if err := Validate(a); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestValidateCronMissingSchedule(t *testing.T) {
	a := Order{Name: "cleanup", Formula: "mol-cleanup", Trigger: "cron"}
	if err := Validate(a); err == nil {
		t.Error("Validate should fail: cron without schedule")
	}
}

// TestValidateCronScheduleSyntax pins the full grammar the runtime matcher
// accepts, so a schedule that validates is one that can actually fire.
func TestValidateCronScheduleSyntax(t *testing.T) {
	valid := []string{
		"* * * * *",
		"0 3 * * *",
		"*/15 16-23 * * 1-5",
		"5-59/10 * * * *",
		"0 9-17 * * *",
		"0 0 1,15 * *",
		"0 0 * */3 *",
		"59 23 31 12 6",
	}
	for _, schedule := range valid {
		a := Order{Name: "cleanup", Formula: "mol-cleanup", Trigger: "cron", Schedule: schedule}
		if err := Validate(a); err != nil {
			t.Errorf("Validate(schedule %q): %v", schedule, err)
		}
	}
}

// TestValidateCronBadSchedule covers the #5709 failure mode: an unparseable
// field used to yield an order that silently never fired. It must now be a
// hard error at discovery, the way a bad tz already is.
func TestValidateCronBadSchedule(t *testing.T) {
	invalid := []string{
		"0 3 * *",            // too few fields
		"0 3 * * * *",        // too many fields
		"60 3 * * *",         // minute above bound
		"0 24 * * *",         // hour above bound
		"0 0 0 * *",          // day-of-month below bound
		"0 0 * 13 *",         // month above bound
		"0 0 * * 7",          // day-of-week above bound
		"0 16-24 * * *",      // range end above bound
		"0 17-9 * * *",       // inverted range
		"0 abc * * *",        // non-numeric
		"*/0 * * * *",        // zero step
		"*/ * * * *",         // missing step
		"0 3 * * 1,",         // empty trailing part
		"0-oops * * * *",     // malformed range
		"0 3,notanumber * *", // wrong field count and garbage
	}
	for _, schedule := range invalid {
		a := Order{Name: "cleanup", Formula: "mol-cleanup", Trigger: "cron", Schedule: schedule}
		if err := Validate(a); err == nil {
			t.Errorf("Validate(schedule %q) = nil, want an error", schedule)
		}
	}
}

func TestValidateCondition(t *testing.T) {
	a := Order{Name: "check", Formula: "mol-check", Trigger: "condition", Check: "test -f /tmp/flag"}
	if err := Validate(a); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestValidateConditionMissingCheck(t *testing.T) {
	a := Order{Name: "check", Formula: "mol-check", Trigger: "condition"}
	if err := Validate(a); err == nil {
		t.Error("Validate should fail: condition without check")
	}
}

func TestValidateManual(t *testing.T) {
	a := Order{Name: "deploy", Formula: "mol-deploy", Trigger: "manual"}
	if err := Validate(a); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestValidateMissingFormulaAndExec(t *testing.T) {
	a := Order{Name: "bad", Trigger: "manual"}
	if err := Validate(a); err == nil {
		t.Error("Validate should fail: missing formula and exec")
	}
}

func TestValidateExecOrder(t *testing.T) {
	a := Order{Name: "poller", Exec: "scripts/poll.sh", Trigger: "cooldown", Interval: "2m"}
	if err := Validate(a); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestValidateExecAndFormulaMutuallyExclusive(t *testing.T) {
	a := Order{Name: "both", Formula: "mol-x", Exec: "scripts/x.sh", Trigger: "manual"}
	err := Validate(a)
	if err == nil {
		t.Error("Validate should fail: formula and exec both set")
	}
}

func TestValidateExecWithPool(t *testing.T) {
	a := Order{Name: "bad", Exec: "scripts/x.sh", Trigger: "manual", Pool: "worker"}
	err := Validate(a)
	if err == nil {
		t.Error("Validate should fail: exec with pool")
	}
}

func TestValidateFormulaWithEnv(t *testing.T) {
	a := Order{Name: "bad", Formula: "mol-x", Trigger: "manual", Env: map[string]string{"CUSTOM_ORDER_FLAG": "enabled"}}
	err := Validate(a)
	if err == nil {
		t.Fatal("Validate should fail: formula order with env")
	}
	if !strings.Contains(err.Error(), "env") {
		t.Fatalf("Validate error = %q, want env diagnostic", err)
	}
}

func TestValidateEnvKeyShape(t *testing.T) {
	tests := []struct {
		name string
		key  string
	}{
		{name: "empty", key: ""},
		{name: "contains equals", key: "BAD=KEY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := Order{Name: "bad", Exec: "scripts/x.sh", Trigger: "manual", Env: map[string]string{tt.key: "value"}}
			err := Validate(a)
			if err == nil {
				t.Fatal("Validate should fail for invalid env key")
			}
			if !strings.Contains(err.Error(), "env") {
				t.Fatalf("Validate error = %q, want env diagnostic", err)
			}
		})
	}
}

func TestValidateTimeout(t *testing.T) {
	a := Order{Name: "t", Formula: "mol-t", Trigger: "manual", Timeout: "90s"}
	if err := Validate(a); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestValidateTimeoutInvalid(t *testing.T) {
	a := Order{Name: "t", Formula: "mol-t", Trigger: "manual", Timeout: "not-a-duration"}
	if err := Validate(a); err == nil {
		t.Error("Validate should fail: invalid timeout")
	}
}

func TestValidateCheckTimeout(t *testing.T) {
	a := Order{Name: "t", Formula: "mol-t", Trigger: "condition", Check: "true", CheckTimeout: "60s"}
	if err := Validate(a); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestValidateCheckTimeoutInvalid(t *testing.T) {
	// A missing-unit typo like "60" must fail at load, not silently revert to
	// the 10s default at dispatch (the exact starvation check_timeout prevents).
	a := Order{Name: "t", Formula: "mol-t", Trigger: "condition", Check: "true", CheckTimeout: "60"}
	if err := Validate(a); err == nil {
		t.Error("Validate should fail: invalid check_timeout")
	}
}

func TestValidateCheckTimeoutNonPositive(t *testing.T) {
	// A zero or negative check_timeout parses cleanly but CheckTimeoutOrDefault
	// reverts it to the default, so it must be rejected at load.
	for _, v := range []string{"0s", "-5s"} {
		a := Order{Name: "t", Formula: "mol-t", Trigger: "condition", Check: "true", CheckTimeout: v}
		if err := Validate(a); err == nil {
			t.Errorf("Validate should fail for non-positive check_timeout %q", v)
		}
	}
}

func TestIsExec(t *testing.T) {
	exec := Order{Name: "e", Exec: "scripts/x.sh"}
	if !exec.IsExec() {
		t.Error("IsExec() = false, want true")
	}
	formula := Order{Name: "f", Formula: "mol-f"}
	if formula.IsExec() {
		t.Error("IsExec() = true, want false")
	}
}

func TestTimeoutOrDefault(t *testing.T) {
	tests := []struct {
		name string
		a    Order
		want time.Duration
	}{
		{"exec default", Order{Exec: "x.sh"}, 300 * time.Second},
		{"formula default", Order{Formula: "mol-x"}, 30 * time.Second},
		{"custom timeout", Order{Exec: "x.sh", Timeout: "90s"}, 90 * time.Second},
		{"invalid timeout falls back", Order{Exec: "x.sh", Timeout: "bad"}, 300 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.a.TimeoutOrDefault()
			if got != tt.want {
				t.Errorf("TimeoutOrDefault() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCheckTimeoutOrDefault(t *testing.T) {
	tests := []struct {
		name string
		a    Order
		want time.Duration
	}{
		{"unset preserves 10s default", Order{Trigger: "condition", Check: "true"}, 10 * time.Second},
		{"custom check timeout", Order{Trigger: "condition", Check: "true", CheckTimeout: "60s"}, 60 * time.Second},
		{"invalid falls back to default", Order{Trigger: "condition", Check: "true", CheckTimeout: "bad"}, 10 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.a.CheckTimeoutOrDefault()
			if got != tt.want {
				t.Errorf("CheckTimeoutOrDefault() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseOrderCheckTimeout(t *testing.T) {
	a, err := Parse([]byte(`[order]
trigger = "condition"
check = "pr_merge queue-pending"
exec = "drain.sh"
check_timeout = "60s"
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if a.CheckTimeout != "60s" {
		t.Errorf("CheckTimeout = %q, want %q", a.CheckTimeout, "60s")
	}
	if got := a.CheckTimeoutOrDefault(); got != 60*time.Second {
		t.Errorf("CheckTimeoutOrDefault() = %v, want %v", got, 60*time.Second)
	}
}

func TestParseExecOrder(t *testing.T) {
	data := []byte(`
[order]
description = "Poll wasteland"
exec = "$ORDER_DIR/scripts/poll.sh"
trigger = "cooldown"
interval = "2m"
timeout = "90s"
`)
	a, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if a.Exec != "$ORDER_DIR/scripts/poll.sh" {
		t.Errorf("Exec = %q, want %q", a.Exec, "$ORDER_DIR/scripts/poll.sh")
	}
	if a.Formula != "" {
		t.Errorf("Formula = %q, want empty", a.Formula)
	}
	if a.Timeout != "90s" {
		t.Errorf("Timeout = %q, want %q", a.Timeout, "90s")
	}
}

func TestValidateMissingTrigger(t *testing.T) {
	a := Order{Name: "bad", Formula: "mol-bad"}
	if err := Validate(a); err == nil {
		t.Error("Validate should fail: missing trigger")
	}
}

func TestValidateUnknownTrigger(t *testing.T) {
	a := Order{Name: "bad", Formula: "mol-bad", Trigger: "random"}
	if err := Validate(a); err == nil {
		t.Error("Validate should fail: unknown trigger type")
	}
}

func TestValidateEvent(t *testing.T) {
	a := Order{Name: "convoy-check", Formula: "mol-convoy-check", Trigger: "event", On: "bead.closed"}
	if err := Validate(a); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

func TestScopedNameCityLevel(t *testing.T) {
	a := Order{Name: "dolt-health"}
	if got := a.ScopedName(); got != "dolt-health" {
		t.Errorf("ScopedName() = %q, want %q", got, "dolt-health")
	}
}

func TestScopedNameRigLevel(t *testing.T) {
	a := Order{Name: "dolt-health", Rig: "demo-repo"}
	want := "dolt-health:rig:demo-repo"
	if got := a.ScopedName(); got != want {
		t.Errorf("ScopedName() = %q, want %q", got, want)
	}
}

func TestValidateEventMissingOn(t *testing.T) {
	a := Order{Name: "convoy-check", Formula: "mol-convoy-check", Trigger: "event"}
	if err := Validate(a); err == nil {
		t.Error("Validate should fail: event without on")
	}
}

func TestParseEventOrder(t *testing.T) {
	data := []byte(`
[order]
description = "Auto-close convoys where all children are closed"
formula = "mol-convoy-check"
trigger = "event"
on = "bead.closed"
`)
	a, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if a.Trigger != "event" {
		t.Errorf("Trigger = %q, want %q", a.Trigger, "event")
	}
	if a.On != "bead.closed" {
		t.Errorf("On = %q, want %q", a.On, "bead.closed")
	}
	if a.Formula != "mol-convoy-check" {
		t.Errorf("Formula = %q, want %q", a.Formula, "mol-convoy-check")
	}
}

func TestParseLegacyGateAlias(t *testing.T) {
	data := []byte(`
[order]
formula = "mol-digest-generate"
gate = "cooldown"
interval = "24h"
`)
	a, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if a.Trigger != "cooldown" {
		t.Fatalf("Trigger = %q, want %q", a.Trigger, "cooldown")
	}
}

func TestParseTriggerWinsOverLegacyGate(t *testing.T) {
	data := []byte(`
[order]
formula = "mol-digest-generate"
trigger = "cron"
gate = "cooldown"
schedule = "0 3 * * *"
interval = "24h"
`)
	a, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if a.Trigger != "cron" {
		t.Fatalf("Trigger = %q, want %q", a.Trigger, "cron")
	}
}

func TestParseEnv(t *testing.T) {
	data := []byte(`
[order]
exec = "scripts/doctor.sh"
trigger = "cooldown"
interval = "5m"

[order.env]
GC_DOCTOR_LATENCY_WARN_S = "3"
GC_JSONL_SPIKE_THRESHOLD = "30"
`)
	a, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if a.Env["GC_DOCTOR_LATENCY_WARN_S"] != "3" {
		t.Errorf("Env[GC_DOCTOR_LATENCY_WARN_S] = %q, want %q", a.Env["GC_DOCTOR_LATENCY_WARN_S"], "3")
	}
	if a.Env["GC_JSONL_SPIKE_THRESHOLD"] != "30" {
		t.Errorf("Env[GC_JSONL_SPIKE_THRESHOLD] = %q, want %q", a.Env["GC_JSONL_SPIKE_THRESHOLD"], "30")
	}
}

func TestParseEnvAbsent(t *testing.T) {
	data := []byte(`
[order]
formula = "mol-test"
trigger = "manual"
`)
	a, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(a.Env) != 0 {
		t.Errorf("Env = %v, want empty when absent", a.Env)
	}
}

func TestParseScope(t *testing.T) {
	data := []byte(`
[order]
scope = "city"
exec = "scripts/sweep.sh"
trigger = "cooldown"
interval = "5m"
`)
	a, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if a.Scope != "city" {
		t.Errorf("Scope = %q, want %q", a.Scope, "city")
	}
	if !a.IsCityScoped() {
		t.Error("IsCityScoped() = false, want true for scope=city")
	}
}

func TestParseScopeDefaultsToRig(t *testing.T) {
	data := []byte(`
[order]
exec = "scripts/health.sh"
trigger = "cooldown"
interval = "5m"
`)
	a, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if a.Scope != "" {
		t.Errorf("Scope = %q, want empty (rig default)", a.Scope)
	}
	if a.IsCityScoped() {
		t.Error("IsCityScoped() = true, want false for unscoped order")
	}
}

func TestValidateRejectsUnknownScope(t *testing.T) {
	a := Order{
		Name:     "bad-scope",
		Exec:     "scripts/x.sh",
		Trigger:  "cooldown",
		Interval: "5m",
		Scope:    "global",
	}
	err := Validate(a)
	if err == nil {
		t.Fatal("Validate succeeded, want unknown-scope rejection")
	}
	if !strings.Contains(err.Error(), "scope") {
		t.Fatalf("Validate error = %q, want scope context", err.Error())
	}
}

func TestValidateAcceptsCityAndRigScope(t *testing.T) {
	for _, scope := range []string{"", "city", "rig"} {
		a := Order{
			Name:     "scoped",
			Exec:     "scripts/x.sh",
			Trigger:  "cooldown",
			Interval: "5m",
			Scope:    scope,
		}
		if err := Validate(a); err != nil {
			t.Errorf("Validate(scope=%q) = %v, want nil", scope, err)
		}
	}
}

func TestParseOrderParams(t *testing.T) {
	data := []byte(`
[order]
formula = "pr-review"
trigger = "manual"

[order.params]
repo = { required = true }
pr = { required = true }
note = {}
`)
	a, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(a.Params) != 3 {
		t.Fatalf("len(Params) = %d, want 3", len(a.Params))
	}
	if !a.Params["repo"].Required {
		t.Fatal("Params[repo].Required = false, want true")
	}
	if a.Params["note"].Required {
		t.Fatal("Params[note].Required = true, want false")
	}
}

func TestValidateRequiredParams(t *testing.T) {
	a := Order{
		Name:    "pr-review",
		Formula: "pr-review",
		Trigger: "manual",
		Params: map[string]OrderParam{
			"repo": {Required: true},
			"pr":   {Required: true},
			"note": {Required: false},
		},
	}

	if err := ValidateRequiredParams(a, map[string]string{"repo": "octo/demo", "pr": "1"}); err != nil {
		t.Fatalf("ValidateRequiredParams with all required present = %v, want nil", err)
	}

	// Optional param may be omitted.
	if err := ValidateRequiredParams(a, map[string]string{"repo": "octo/demo", "pr": "1", "extra": "ignored"}); err != nil {
		t.Fatalf("ValidateRequiredParams with optional omitted = %v, want nil", err)
	}

	err := ValidateRequiredParams(a, map[string]string{"repo": "octo/demo"})
	if err == nil {
		t.Fatal("ValidateRequiredParams with missing pr = nil, want error")
	}
	if !strings.Contains(err.Error(), "pr") {
		t.Fatalf("error = %q, want it to name missing param pr", err.Error())
	}

	// A present-but-empty value counts as MISSING: webhook arg extraction inserts
	// the key even when the payload path resolved to "", so a required param that
	// rendered empty must not be treated as supplied (else the order fires with an
	// empty required value).
	emptyErr := ValidateRequiredParams(a, map[string]string{"repo": "octo/demo", "pr": ""})
	if emptyErr == nil {
		t.Fatal("ValidateRequiredParams with empty-but-present pr = nil, want error (empty required value is not supplied)")
	}
	if !strings.Contains(emptyErr.Error(), "pr") {
		t.Fatalf("error = %q, want it to name the empty required param pr", emptyErr.Error())
	}

	// A whitespace-only value is likewise treated as missing.
	if err := ValidateRequiredParams(a, map[string]string{"repo": "octo/demo", "pr": "   "}); err == nil {
		t.Fatal("ValidateRequiredParams with whitespace-only pr = nil, want error")
	}
}

func TestParseCronTZ(t *testing.T) {
	data := []byte(`
[order]
formula = "mol-digest-generate"
trigger = "cron"
schedule = "30 19 * * *"
tz = "America/New_York"
`)
	a, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if a.TZ != "America/New_York" {
		t.Errorf("TZ = %q, want %q", a.TZ, "America/New_York")
	}
}

func TestValidateCronTZ(t *testing.T) {
	a := Order{Name: "digest", Formula: "mol-digest", Trigger: "cron", Schedule: "30 19 * * *", TZ: "America/New_York"}
	if err := Validate(a); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

// A misspelled zone must fail order load loudly — a silent fallback would
// move the order's schedule onto a different wall clock.
func TestValidateCronBadTZ(t *testing.T) {
	a := Order{Name: "digest", Formula: "mol-digest", Trigger: "cron", Schedule: "30 19 * * *", TZ: "America/New_Yrok"}
	err := Validate(a)
	if err == nil {
		t.Fatal("Validate should fail: bad tz")
	}
	if !strings.Contains(err.Error(), `invalid tz "America/New_Yrok"`) {
		t.Errorf("error = %q, want it to name the invalid tz", err)
	}
}

// TestValidateEventOnList covers an event order's on field naming several
// comma-separated event types: valid lists pass, and an empty or duplicate
// element — including one introduced by a city override — fails validation
// with an error naming the order and the on value.
func TestValidateEventOnList(t *testing.T) {
	tests := []struct {
		name    string
		on      string
		wantErr string
	}{
		{name: "single type", on: "bead.closed"},
		{name: "two types", on: "bead.created,bead.updated"},
		{name: "two types with space", on: "bead.created, bead.updated"},
		{name: "trailing comma", on: "bead.created,", wantErr: "lists an empty event type"},
		{name: "leading comma", on: ",bead.created", wantErr: "lists an empty event type"},
		{name: "empty middle element", on: "bead.created,,bead.updated", wantErr: "lists an empty event type"},
		{name: "separators only", on: " , ", wantErr: "lists an empty event type"},
		{name: "duplicate type", on: "bead.created,bead.created", wantErr: `lists event type "bead.created" twice`},
		{name: "duplicate type with space", on: "bead.created, bead.created", wantErr: `lists event type "bead.created" twice`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := Order{Name: "convoy-check", Formula: "mol-convoy-check", Trigger: "event", On: tt.on}
			err := Validate(a)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate(on=%q) = %v, want nil", tt.on, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate(on=%q) = nil, want error", tt.on)
			}
			if !strings.Contains(err.Error(), `"convoy-check"`) || !strings.Contains(err.Error(), strconv.Quote(tt.on)) {
				t.Errorf("error %q does not name the order and the on value", err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}

	// Overrides are applied before validation, so an override that breaks the
	// list fails the same check.
	aa := []Order{{Name: "convoy-check", Formula: "mol-convoy-check", Trigger: "event", On: "bead.created"}}
	bad := "bead.updated,"
	if err := ApplyOverrides(aa, []Override{{Name: "convoy-check", On: &bad}}); err != nil {
		t.Fatalf("ApplyOverrides: %v", err)
	}
	if err := Validate(aa[0]); err == nil {
		t.Error("Validate after an override to a trailing-comma on = nil, want error")
	}
}

// TestOrderEventTypes covers the single parser for an event order's on
// field: splitting a comma-separated list, trimming each element, keeping
// the declared order, and returning nil for an empty on.
func TestOrderEventTypes(t *testing.T) {
	tests := []struct {
		name string
		on   string
		want []string
	}{
		{name: "empty", on: "", want: nil},
		{name: "single type", on: "bead.closed", want: []string{"bead.closed"}},
		{name: "two types", on: "bead.created,bead.updated", want: []string{"bead.created", "bead.updated"}},
		{name: "trims whitespace", on: "bead.created, bead.updated", want: []string{"bead.created", "bead.updated"}},
		{name: "three types keep declared order", on: "bead.closed,bead.created,bead.updated", want: []string{"bead.closed", "bead.created", "bead.updated"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := Order{Name: "convoy-check", Trigger: "event", On: tt.on}
			got := a.EventTypes()
			if len(got) != len(tt.want) {
				t.Fatalf("EventTypes(on=%q) = %v, want %v", tt.on, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("EventTypes(on=%q)[%d] = %q, want %q", tt.on, i, got[i], tt.want[i])
				}
			}
		})
	}
}

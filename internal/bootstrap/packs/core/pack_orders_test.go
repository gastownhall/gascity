package core

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/orders"
)

// readOrder parses an order TOML from the embedded pack FS and restores the
// Name the scanner would normally derive from the filename (Parse leaves it
// blank because Name is not a TOML field).
func readOrder(t *testing.T, file string) orders.Order {
	t.Helper()
	data, err := fs.ReadFile(PackFS, "orders/"+file)
	if err != nil {
		t.Fatalf("reading orders/%s: %v", file, err)
	}
	o, err := orders.Parse(data)
	if err != nil {
		t.Fatalf("parsing orders/%s: %v", file, err)
	}
	o.Name = strings.TrimSuffix(file, ".toml")
	return o
}

// TestCoreOrdersValidate asserts every embedded order TOML parses and
// passes structural validation, so a malformed order can never ship in the gc
// binary's bundled core pack.
func TestCoreOrdersValidate(t *testing.T) {
	entries, err := fs.ReadDir(PackFS, "orders")
	if err != nil {
		t.Fatalf("reading orders dir: %v", err)
	}
	saw := false
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".toml") {
			continue
		}
		saw = true
		o := readOrder(t, e.Name())
		if err := orders.Validate(o); err != nil {
			t.Errorf("order %s failed validation: %v", e.Name(), err)
		}
	}
	if !saw {
		t.Fatal("no order TOML files found in embedded pack")
	}
}

// assertEventExecOrder checks an event-triggered exec order: it must validate,
// listen for the expected event type, dispatch via exec (not a formula/pool),
// and point at a script that is actually embedded in the pack.
func assertEventExecOrder(t *testing.T, orderFile, eventType, scriptBase string) {
	t.Helper()
	o := readOrder(t, orderFile)
	if err := orders.Validate(o); err != nil {
		t.Fatalf("%s failed validation: %v", orderFile, err)
	}
	if o.Trigger != "event" {
		t.Errorf("%s: trigger = %q, want %q", orderFile, o.Trigger, "event")
	}
	if o.On != eventType {
		t.Errorf("%s: on = %q, want %q", orderFile, o.On, eventType)
	}
	if !o.IsExec() {
		t.Errorf("%s: want exec dispatch, got formula %q", orderFile, o.Formula)
	}
	if o.Pool != "" {
		t.Errorf("%s: exec orders must not set a pool, got %q", orderFile, o.Pool)
	}
	wantSuffix := "assets/scripts/" + scriptBase
	if !strings.HasSuffix(o.Exec, wantSuffix) {
		t.Errorf("%s: exec = %q, want suffix %q", orderFile, o.Exec, wantSuffix)
	}
	if _, err := fs.ReadFile(PackFS, "assets/scripts/"+scriptBase); err != nil {
		t.Errorf("%s: referenced script not embedded: %v", orderFile, err)
	}
}

// TestNudgeOnRouteOrder pins the nudge-on-route order's event contract: it wakes
// on bead.updated and runs the nudge-on-route script.
func TestNudgeOnRouteOrder(t *testing.T) {
	assertEventExecOrder(t, "nudge-on-route.toml", "bead.updated", "nudge-on-route.sh")
}

// TestCascadeNudgeOnBlockerCloseOrder pins the cascade-nudge order's event
// contract: it wakes on bead.closed — the event the close transition actually
// emits — and runs the cascade-nudge script.
func TestCascadeNudgeOnBlockerCloseOrder(t *testing.T) {
	assertEventExecOrder(t, "cascade-nudge-on-blocker-close.toml", "bead.closed", "cascade-nudge-on-blocker-close.sh")
}

// TestCascadeNudgeRoutesCrossRig guards the cascade order's cross-rig
// routing. Two properties must hold or cross-rig cascades break silently
// (failures are soft-skipped via `|| continue`, so a regression is invisible
// at runtime): (1) the dependent lookup runs through the `gc bd` wrapper, not
// bare `bd` — `--rig` is a gc flag, not a bd flag, and the wrapper runs bd in
// the owning rig's directory; (2) the prefix->rig lookup excludes the HQ entry
// (`gc rig list` reports the city root as an hq=true pseudo-rig that
// `gc --rig <cityName>` cannot resolve), matching orphan-sweep.sh's
// `select(.hq == false)` convention.
func TestCascadeNudgeRoutesCrossRig(t *testing.T) {
	data, err := fs.ReadFile(PackFS, "assets/scripts/cascade-nudge-on-blocker-close.sh")
	if err != nil {
		t.Fatalf("reading cascade-nudge-on-blocker-close.sh: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, "gc bd dep list") {
		t.Error("cascade-nudge script must route the dep lookup through `gc bd dep list`; missing")
	}
	if strings.Contains(body, "$(bd dep list") {
		t.Error("cascade-nudge script must not run bare `bd dep list` (--rig is a gc flag, not a bd flag)")
	}
	if !strings.Contains(body, ".hq != true") {
		t.Error("cascade-nudge script must exclude the HQ entry from the prefix->rig lookup; missing `.hq != true`")
	}
}

// TestNudgeOnRouteResolvesPoolMembers guards the pool-base fan-out: a
// multi-session pool routes to the pool BASE (sling's NormalizePoolRouteTarget
// collapses slot -> base), which is the members' template, not a session name
// `gc session nudge` can resolve. The script must therefore enumerate pool
// members by template before nudging — a naive `gc session nudge "$routed_to"`
// silently no-ops for exactly the warm-idle pool workers this order targets.
func TestNudgeOnRouteResolvesPoolMembers(t *testing.T) {
	data, err := fs.ReadFile(PackFS, "assets/scripts/nudge-on-route.sh")
	if err != nil {
		t.Fatalf("reading nudge-on-route.sh: %v", err)
	}
	body := string(data)
	for _, want := range []string{"gc session list", "--template"} {
		if !strings.Contains(body, want) {
			t.Errorf("nudge-on-route.sh must resolve pool members; missing %q", want)
		}
	}
}

// TestNotifyOnHumanGateCreationOrder pins the notify-on-human-gate-creation
// order's event contract: it wakes on bead.created — the event synthesized for
// any newly-appeared bead — and runs the notify-on-human-gate-creation script.
func TestNotifyOnHumanGateCreationOrder(t *testing.T) {
	assertEventExecOrder(t, "notify-on-human-gate-creation.toml", "bead.created", "notify-on-human-gate-creation.sh")
}

// TestNotifyOnHumanGateCreationScriptContract guards the load-bearing behaviors
// of the notify script. Each property, if it regresses, breaks the order
// silently (failures are best-effort and swallowed at runtime), so they are
// pinned here:
//
//   - The bead.created payload does NOT carry the gate type, so a human gate
//     is indistinguishable from a timer/gh gate at the event alone. The script
//     must re-fetch the bead via `gc bd show` and gate on a human type AND
//     status == "open" — otherwise it would notify on every gate creation (or
//     none). The type is bd's await_type for bd's own gates, else the
//     gc.gate_type stamp a formula [steps.gate] writes (gc stores have no
//     await_type column). Gates typed neither way are never mailed.
//   - The resolve hint names `gc bd close`, which every store serves; a split
//     city refuses `gc bd gate resolve` for a gate its class binding holds.
//   - Addressee resolution must consult gc.deferred_assignee: formula/molecule
//     gates strip the assignee to that metadata key at create time, so a naive
//     `.assignee`-only lookup finds an empty addressee and misroutes to the
//     human fallback for exactly the automated gates that name a real one.
//   - Notification must ride `gc mail send --notify`, the one primitive that
//     mails AND nudges a real session while natively skipping the tmux-nudge
//     for the sessionless "human" recipient (cmd_mail.go `to != "human"`). A
//     hand-rolled `gc session nudge` would fail on the human channel.
//   - The prefix->rig lookup must exclude the HQ entry (`gc rig list` reports
//     the city root as an hq=true pseudo-rig `gc --rig <cityName>` cannot
//     resolve), matching the cross-rig convention in the sibling scripts.
//   - Event-shape robustness: the API envelope wraps the bead under
//     .payload.bead, but the `gc events` local fallback (API down) emits the
//     bead fields directly under .payload. The filter must read both via
//     `(.payload.bead // .payload)` or it silently finds no gates in fallback
//     mode — exactly when notifications matter most.
//   - Loud-fail: an undeliverable send must surface and NOT be recorded as
//     done. Surfacing requires a NON-ZERO exit — the controller logs an exec
//     order's captured output only on a non-zero exit — so the script must
//     exit non-zero when any send failed (gastownhall/gascity#4543).
func TestNotifyOnHumanGateCreationScriptContract(t *testing.T) {
	data, err := fs.ReadFile(PackFS, "assets/scripts/notify-on-human-gate-creation.sh")
	if err != nil {
		t.Fatalf("reading notify-on-human-gate-creation.sh: %v", err)
	}
	body := string(data)

	for _, want := range []string{
		"(.payload.bead // .payload)", // normalize API-envelope vs local-fallback event shape
		`$b.issue_type == "gate"`,     // filter events to gate creations
		"gc bd show",                  // re-fetch (event lacks the gate type)
		`"$GATE_TYPE" = "human"`,      // human gates only
		`gc.gate_type`,                // formula gates' declared type
		"gc bd close",                 // resolve hint every store serves
		`"$STATUS" = "open"`,          // skip already-resolved gates
		`gc.deferred_assignee`,        // formula/molecule addressee
		"--notify",                    // mail + nudge, human-safe primitive
		".hq != true",                 // exclude HQ from prefix->rig lookup
	} {
		if !strings.Contains(body, want) {
			t.Errorf("notify-on-human-gate-creation.sh missing load-bearing element %q", want)
		}
	}

	// Loud-fail: the send must be conditional (retry on failure), and the
	// failure path must surface to stderr rather than silently record the gate
	// as notified. The dedup record must live on the SUCCESS branch only.
	if !strings.Contains(body, "if gc mail send") {
		t.Error("notify-on-human-gate-creation.sh must branch on the mail-send result (loud-fail retry), not fire-and-forget")
	}
	if !strings.Contains(body, "will retry next sweep") {
		t.Error("notify-on-human-gate-creation.sh must surface an undeliverable send to stderr (loud-fail #4543)")
	}
	// The controller captures an exec order's combined output but logs it only
	// on a NON-ZERO exit (order_dispatch.go), so a fire-and-forget exit 0 would
	// swallow the failure lines above. The script must exit non-zero when any
	// send failed — after writing state, so recorded successes are not lost.
	if !strings.Contains(body, `"$FAILED" -gt 0`) {
		t.Error("notify-on-human-gate-creation.sh must exit non-zero when a send failed, or the loud-fail message is never logged (#4543)")
	}
}

// assertCooldownExecOrder checks a cooldown-triggered exec order: it must
// validate, run on a cooldown trigger with a parseable interval, dispatch via
// exec (not a formula/pool), and point at a script embedded in the pack.
func assertCooldownExecOrder(t *testing.T, orderFile, scriptBase string) {
	t.Helper()
	o := readOrder(t, orderFile)
	if err := orders.Validate(o); err != nil {
		t.Fatalf("%s failed validation: %v", orderFile, err)
	}
	if o.Trigger != "cooldown" {
		t.Errorf("%s: trigger = %q, want %q", orderFile, o.Trigger, "cooldown")
	}
	if _, err := time.ParseDuration(o.Interval); err != nil {
		t.Errorf("%s: interval %q is not a valid duration: %v", orderFile, o.Interval, err)
	}
	if !o.IsExec() {
		t.Errorf("%s: want exec dispatch, got formula %q", orderFile, o.Formula)
	}
	if o.Pool != "" {
		t.Errorf("%s: exec orders must not set a pool, got %q", orderFile, o.Pool)
	}
	wantSuffix := "assets/scripts/" + scriptBase
	if !strings.HasSuffix(o.Exec, wantSuffix) {
		t.Errorf("%s: exec = %q, want suffix %q", orderFile, o.Exec, wantSuffix)
	}
	if _, err := fs.ReadFile(PackFS, "assets/scripts/"+scriptBase); err != nil {
		t.Errorf("%s: referenced script not embedded: %v", orderFile, err)
	}
}

// TestRenudgeStaleHumanGatesOrder pins the staleness-sweep order's contract: it
// is a cooldown-triggered exec order running the renudge-stale-human-gates
// script. It is the repeating companion to notify-on-human-gate-creation (which
// fires once, on bead.created); this one re-fires on a cooldown for gates left
// open.
func TestRenudgeStaleHumanGatesOrder(t *testing.T) {
	assertCooldownExecOrder(t, "renudge-stale-human-gates.toml", "renudge-stale-human-gates.sh")
}

// TestRenudgeStaleHumanGatesScriptContract guards the load-bearing behaviors of
// the staleness re-nudge script. Like the creation-notify script its failures
// are best-effort and swallowed at runtime, so the contract is pinned here:
//
//   - Enumeration is over OPEN gates (`gc bd gate list`, open-only by default)
//     with `--limit 0` so a rig past the default 50-gate page is not silently
//     truncated — a truncated page would drop stale gates from the sweep.
//   - It re-nudges ONLY open human gates: await_type == "human" or, for a
//     gate a formula synthesized, gc.gate_type == "human", AND
//     status == "open". Legacy untyped workflow gates must never be mailed
//     about.
//   - Formula gates are enumerated by `gc ready --status open` filtered on
//     gc.gate_type: on a split city they live in the class binding, which no
//     per-scope `gc bd gate list` reads.
//   - Both the staleness threshold and the repeat interval are configurable
//     (GC_STALE_GATE_THRESHOLD / GC_STALE_GATE_RENUDGE_INTERVAL) — the order's
//     purpose is "open past a configurable threshold, repeating on the
//     interval".
//   - Addressee resolution consults gc.deferred_assignee (formula/molecule
//     gates strip the assignee there), matching the creation notify so a gate
//     is re-nudged at the same address it was first notified.
//   - The list projection omits assignee/metadata, so the script must re-fetch
//     via `gc bd show` to resolve the addressee.
//   - Notification rides `gc mail send --notify`, the one primitive that mails
//     AND nudges a real session while natively skipping the tmux-nudge for the
//     sessionless "human" recipient (cmd_mail.go `to != "human"`).
//   - The prefix->rig enumeration excludes the HQ pseudo-rig (`.hq != true`),
//     matching the sibling scripts' cross-rig convention.
//   - Timestamp parsing is portable: GNU-only `date -d` returns empty on
//     BSD/macOS, skipping every gate and silently disabling the sweep, so the
//     BSD `date -ju -f` fallback is required.
//   - Loud-fail: an undeliverable send must surface and NOT be recorded. As
//     with the creation notify, surfacing requires a NON-ZERO exit (the
//     controller logs an exec order's output only on a non-zero exit), so the
//     script must exit non-zero when any re-nudge failed (#4543).
func TestRenudgeStaleHumanGatesScriptContract(t *testing.T) {
	data, err := fs.ReadFile(PackFS, "assets/scripts/renudge-stale-human-gates.sh")
	if err != nil {
		t.Fatalf("reading renudge-stale-human-gates.sh: %v", err)
	}
	body := string(data)

	for _, want := range []string{
		"gc bd gate list",                // enumerate OPEN gates (not events)
		"--limit 0",                      // no silent 50-gate truncation
		`.await_type == "human"`,         // bd's human gates
		"gc ready --status open",         // formula gates, incl. split binding
		"gc.gate_type",                   // formula gates' declared type
		"gc bd close",                    // resolve hint every store serves
		`.status == "open"`,              // skip already-resolved gates
		"GC_STALE_GATE_THRESHOLD",        // configurable staleness threshold
		"GC_STALE_GATE_RENUDGE_INTERVAL", // configurable repeat interval
		"gc bd show",                     // re-fetch (list omits assignee)
		"gc.deferred_assignee",           // formula/molecule addressee
		"--notify",                       // mail + nudge, human-safe primitive
		".hq != true",                    // exclude HQ from prefix->rig lookup
	} {
		if !strings.Contains(body, want) {
			t.Errorf("renudge-stale-human-gates.sh missing load-bearing element %q", want)
		}
	}

	// Loud-fail: the send must be conditional (retry on failure), and the
	// failure path must surface to stderr rather than silently record the gate
	// as re-nudged. The dedup record must live on the SUCCESS branch only.
	if !strings.Contains(body, "if gc mail send") {
		t.Error("renudge-stale-human-gates.sh must branch on the mail-send result (loud-fail retry), not fire-and-forget")
	}
	if !strings.Contains(body, "will retry next sweep") {
		t.Error("renudge-stale-human-gates.sh must surface an undeliverable send to stderr (loud-fail #4543)")
	}
	// Timestamp parsing must be portable: GNU-only `date -d` returns empty on
	// BSD/macOS, which skips every gate at the age check and silently disables
	// the whole sweep. The BSD `date -ju -f` fallback is load-bearing.
	if !strings.Contains(body, "date -ju -f") {
		t.Error("renudge-stale-human-gates.sh must parse timestamps portably via the BSD `date -ju -f` fallback; GNU-only `date -d` disables the sweep on macOS")
	}
	// Same loud-fail exit contract as the creation notify: the controller logs
	// an exec order's output only on a non-zero exit.
	if !strings.Contains(body, `"$FAILED" -gt 0`) {
		t.Error("renudge-stale-human-gates.sh must exit non-zero when a re-nudge failed, or the loud-fail message is never logged (#4543)")
	}
}

// TestCoreEscalationScriptContract guards the escalation contract shared by the
// two exec-order scripts that mail somebody when they detect trouble. Core
// ships no coordinator or work-health role, so both properties below are
// load-bearing and neither is visible at runtime when it regresses:
//
//   - The recipient must be configurable via $GC_ESCALATION_TARGET and must
//     default to the reserved `human` alias, which resolves in every city. A
//     hardcoded `mayor/` or `<rig>/witness` names a role core does not ship, so
//     the send fails in every core-only city — and it fails into a discarded
//     stream, which is the second half of this contract.
//   - Loud-fail: an undeliverable escalation must surface to stderr AND the
//     script must exit non-zero. The controller captures an exec order's
//     combined output but logs it only on a non-zero exit
//     (cmd/gc/order_dispatch.go), so a fire-and-forget exit 0 discards the
//     stderr line and the escalation evaporates without a trace
//     (gastownhall/gascity#4543). The non-zero exit must come AFTER the
//     script's own state write / summary output, so neither is lost.
func TestCoreEscalationScriptContract(t *testing.T) {
	for _, script := range []string{
		"spawn-storm-detect.sh",
		"orphan-sweep.sh",
	} {
		t.Run(script, func(t *testing.T) {
			data, err := fs.ReadFile(PackFS, "assets/scripts/"+script)
			if err != nil {
				t.Fatalf("reading %s: %v", script, err)
			}
			body := string(data)

			for _, want := range []string{
				`ESCALATION_TARGET="${GC_ESCALATION_TARGET:-human}"`, // configurable, human-safe default
				`gc mail send "$ESCALATION_TARGET"`,                  // send to the configured target
				"if ! gc mail send",                                  // branch on the result, not fire-and-forget
				`"$FAILED" -gt 0`,                                    // non-zero exit so the failure is logged
			} {
				if !strings.Contains(body, want) {
					t.Errorf("%s missing load-bearing escalation element %q", script, want)
				}
			}

			// Roles core does not ship. Either one routes the escalation to a
			// recipient that cannot resolve in a core-only city.
			for _, banned := range []string{
				"gc mail send mayor/",
				"<rig>/witness",
			} {
				if strings.Contains(body, banned) {
					t.Errorf("%s hardcodes %q; core ships no such role — route via $ESCALATION_TARGET", script, banned)
				}
			}
		})
	}
}

// TestConvoyAutocloseBackstopOrder pins the shape of the bundled backstop
// order: a city-scoped, idempotent cooldown exec of `gc convoy check`, so the
// scan runs once per city rather than once per importing rig, with a timeout
// a full walk fits in and an interval longer than that timeout.
func TestConvoyAutocloseBackstopOrder(t *testing.T) {
	const file = "convoy-autoclose-backstop.toml"
	o := readOrder(t, file)
	if err := orders.Validate(o); err != nil {
		t.Fatalf("%s failed validation: %v", file, err)
	}
	if o.Trigger != "cooldown" {
		t.Errorf("trigger = %q, want %q", o.Trigger, "cooldown")
	}
	if o.On != "" {
		t.Errorf("on = %q, want empty for a cooldown order", o.On)
	}
	if !o.IsExec() {
		t.Errorf("want exec dispatch, got formula %q", o.Formula)
	}
	if o.Exec != "gc convoy check" {
		t.Errorf("exec = %q, want %q", o.Exec, "gc convoy check")
	}
	if o.Pool != "" {
		t.Errorf("exec orders must not set a pool, got %q", o.Pool)
	}
	if !o.IsCityScoped() {
		t.Errorf("scope = %q, want city", o.Scope)
	}
	if !o.Idempotent {
		t.Error("idempotent = false, want true")
	}
	// A full walk outlasts the 300s exec default, and the interval must stay
	// longer than the timeout: the cooldown counts from when a run starts, and
	// an idempotent order dispatches past a timed-out single-flight gate.
	if o.Interval != "1h" {
		t.Errorf("interval = %q, want %q", o.Interval, "1h")
	}
	if o.Timeout != "30m" {
		t.Errorf("timeout = %q, want %q", o.Timeout, "30m")
	}
	interval, err := time.ParseDuration(o.Interval)
	if err != nil {
		t.Fatalf("interval %q is not a valid duration: %v", o.Interval, err)
	}
	if timeout := o.TimeoutOrDefault(); timeout >= interval {
		t.Errorf("timeout %s is not shorter than interval %s, so a run still going could overlap the next", timeout, interval)
	}
}

// TestOrphanSweepOrderTimeoutBelowInterval pins an explicit orphan-sweep
// timeout strictly shorter than its interval. The cooldown counts from a
// run's start, so a timeout at or above the interval (the 300s exec default
// equals the 5m interval) would let a timed-out sweep be followed at once by
// the next. The timeout must still leave room after the script's 120s
// foreign-identity gate budget.
func TestOrphanSweepOrderTimeoutBelowInterval(t *testing.T) {
	const file = "orphan-sweep.toml"
	o := readOrder(t, file)
	if err := orders.Validate(o); err != nil {
		t.Fatalf("%s failed validation: %v", file, err)
	}
	if o.Trigger != "cooldown" {
		t.Errorf("trigger = %q, want %q", o.Trigger, "cooldown")
	}
	if o.Timeout == "" {
		t.Fatal("timeout is unset, so the order runs under the 300s exec default")
	}
	interval, err := time.ParseDuration(o.Interval)
	if err != nil {
		t.Fatalf("interval %q is not a valid duration: %v", o.Interval, err)
	}
	timeout := o.TimeoutOrDefault()
	if timeout >= interval {
		t.Errorf("timeout %s is not shorter than interval %s, so a timed-out sweep is followed at once by the next", timeout, interval)
	}
	const gateBudget = 120 * time.Second
	if timeout <= gateBudget {
		t.Errorf("timeout %s leaves no room after the %s gate budget for the reset work", timeout, gateBudget)
	}
}

// The core reaper and jsonl-export orders read through `gc bd sql`, which an
// http-served store refuses. Until they move onto served verbs they declare
// every backend but http, so gc reports them inapplicable on an http scope and
// keeps running them everywhere else.
func TestCoreSQLOrdersDeclareRequiresBackendExceptHTTP(t *testing.T) {
	for _, file := range []string{"reaper.toml", "jsonl-export.toml"} {
		o := readOrder(t, file)
		if err := orders.Validate(o); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if got := strings.Join(o.RequiresBackend, ","); got != "dolt,doltlite,postgres" {
			t.Errorf("%s requires_backend = %q, want dolt,doltlite,postgres", file, got)
		}
		if o.AppliesToBackend("http") {
			t.Errorf("%s must not apply to an http scope", file)
		}
	}
}

// TestBindingSnapshotOrder pins the binding backup (S5 §5.3, S6): a
// city-scoped cooldown exec every 6h of a live, read-only binding snapshot
// into the pack's state directory, keeping 4. --if-bound is what makes it
// inert on a city with no binding (the command exits 0 and writes nothing
// there), and the state directory must be set rather than defaulting to a
// path at the filesystem root.
func TestBindingSnapshotOrder(t *testing.T) {
	const file = "binding-snapshot.toml"
	o := readOrder(t, file)
	if err := orders.Validate(o); err != nil {
		t.Fatalf("%s failed validation: %v", file, err)
	}
	if o.Trigger != "cooldown" || o.Interval != "6h" {
		t.Errorf("trigger = %q interval = %q, want cooldown 6h", o.Trigger, o.Interval)
	}
	if !o.IsExec() || o.Pool != "" {
		t.Errorf("want an exec order with no pool, got exec %q pool %q", o.Exec, o.Pool)
	}
	const want = `gc storage snapshot --binding --if-bound --to "${GC_PACK_STATE_DIR:?}/binding-archive" --keep 4`
	if o.Exec != want {
		t.Errorf("exec = %q, want %q", o.Exec, want)
	}
	if !o.IsCityScoped() {
		t.Errorf("scope = %q, want city", o.Scope)
	}
	if !o.IsEnabled() {
		t.Error("the order ships disabled")
	}
	interval, err := time.ParseDuration(o.Interval)
	if err != nil {
		t.Fatal(err)
	}
	if timeout := o.TimeoutOrDefault(); timeout >= interval {
		t.Errorf("timeout %s is not shorter than interval %s", timeout, interval)
	}
}

// TestNudgeOnRouteReadsCreatedEventsSinceLastSeq guards two silent-drop paths
// (#4382, sys-8war2): routing stamped in the CREATE payload only ever emits
// bead.created, so the script must read that type too; and the controller
// fires this order on its own dispatch cadence, so a fixed wall-clock lookback
// drops every routing event between two runs — the script must cut on the
// high-water event seq it persisted last run, and tolerate both the nested
// ({"bead": …}) and flat bead payload shapes `gc events` emits (#5968).
func TestNudgeOnRouteReadsCreatedEventsSinceLastSeq(t *testing.T) {
	data, err := fs.ReadFile(PackFS, "assets/scripts/nudge-on-route.sh")
	if err != nil {
		t.Fatalf("reading nudge-on-route.sh: %v", err)
	}
	body := string(data)
	for _, want := range []string{
		`.type == "bead.created"`,
		`.type == "bead.updated"`,
		`(.seq // 0) > $last`,
		`(.payload.bead // .payload)`,
		"nudge-on-route-seq",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("nudge-on-route.sh must read created+updated events past the persisted seq; missing %q", want)
		}
	}
	if strings.Contains(body, "--type bead.updated") {
		t.Errorf("nudge-on-route.sh must not filter to bead.updated only")
	}
}

// TestNotificationStatePersists runs each real notification script with jq and
// an isolated gc fake. Empty state must become a usable delivery ledger even
// on jq 1.6, whose -e accepts empty input.
func TestNotificationStatePersists(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not available; notification scripts require it")
	}
	scripts := []struct {
		name, key, delivery string
		loudFailure         bool
	}{
		{"cascade-nudge-on-blocker-close", "ga-blk|ga-dep", "gc session nudge worker-1 ", false},
		{"nudge-on-route", "ga-job|worker-1", "gc session nudge worker-1 ", false},
		{"notify-on-human-gate-creation", "ga-gate", "gc mail send worker-1 ", true},
		{"renudge-stale-human-gates", "ga-gate", "gc mail send worker-1 ", true},
	}
	const fake = `
case "$1 $2 $3" in
  'rig list --json') printf '%s\n' '{"rigs":[]}' ;;
  'session list --json') printf '%s\n' '{"sessions":[]}' ;;
  'events --since 1h')
    [ "$NOTIFICATION_TEST_MODE" = no-input ] || printf '{"seq":%s,"type":"bead.updated","payload":{"id":"ga-job","metadata":{"gc.routed_to":"worker-1"}}}\n' "$NOTIFICATION_TEST_SEQ" ;;
  'events --type bead.closed')
    [ "$NOTIFICATION_TEST_MODE" = no-input ] || printf '%s\n' '{"type":"bead.closed","payload":{"bead":{"id":"ga-blk","status":"closed"}}}' ;;
  'events --type bead.created')
    [ "$NOTIFICATION_TEST_MODE" = no-input ] || printf '%s\n' '{"type":"bead.created","payload":{"bead":{"id":"ga-gate","issue_type":"gate"}}}' ;;
  'bd dep list')
    case "$4" in
      ga-blk) printf '%s\n' '[{"id":"ga-dep","status":"open","assignee":"worker-1"}]' ;;
      ga-dep) printf '%s\n' '[{"id":"ga-blk","status":"closed"}]' ;;
      *) exit 97 ;;
    esac ;;
  'ready --status open') printf '%s\n' '[]' ;;
  'bd gate list')
    if [ "$NOTIFICATION_TEST_MODE" = no-input ]; then
      printf '%s\n' '[]'
    else
      printf '%s\n' '[{"id":"ga-gate","status":"open","await_type":"human","created_at":"2020-01-01T00:00:00Z"}]'
    fi ;;
  'bd show ga-gate')
    printf '%s\n' '[{"id":"ga-gate","status":"open","await_type":"human","assignee":"worker-1","title":"Fixture gate"}]' ;;
  'session nudge worker-1'|'mail send worker-1')
    [ "$NOTIFICATION_TEST_MODE" != fail ] ;;
  *) printf 'unexpected gc call: %s\n' "$*" >&2; exit 97 ;;
esac
`
	// Drop inherited city, state and trace settings before using the fake gc.
	skipEnv := map[string]struct{}{"NOTIFICATION_TEST_MODE": {}, "NOTIFICATION_TEST_SEQ": {}}
	for _, entry := range os.Environ() {
		if key, _, ok := strings.Cut(entry, "="); ok && strings.HasPrefix(key, "GC_") {
			skipEnv[key] = struct{}{}
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, script := range scripts {
		t.Run(script.name, func(t *testing.T) {
			states := []struct {
				name, initial            string
				missing, retained, retry bool
			}{
				{name: "missing", missing: true},
				{name: "empty"},
				{name: "newlines", initial: "\n\n"},
				{name: "whitespace", initial: " \t\n"},
				{name: "malformed", initial: "{oops"},
				{name: "null", initial: "null"},
				{name: "array", initial: "[]"},
				{name: "scalar", initial: `"bad"`},
				{name: "populated", initial: `{"keep":"` + now + `"}`, retained: true},
				{name: "failed delivery retries", retry: true},
			}
			for _, state := range states {
				t.Run(state.name, func(t *testing.T) {
					binDir, logPath := fakeGCBin(t, fake)
					stateDir := t.TempDir()
					statePath := filepath.Join(stateDir, script.name+"-state.json")
					if !state.missing {
						if err := os.WriteFile(statePath, []byte(state.initial), 0o644); err != nil {
							t.Fatal(err)
						}
					}
					modes := []string{"normal", "normal", "no-input"}
					if state.retry {
						modes = []string{"fail", "normal", "normal", "no-input"}
					}
					for run, mode := range modes {
						out, err := runPackScript(t, "assets/scripts/"+script.name+".sh", binDir, skipEnv,
							[]string{"GC_PACK_STATE_DIR=" + stateDir, "NOTIFICATION_TEST_MODE=" + mode,
								"NOTIFICATION_TEST_SEQ=" + strconv.Itoa(run+1)})
						wantError := mode == "fail" && script.loudFailure
						if (err != nil) != wantError {
							t.Fatalf("run %d: error = %v, want error %v\n%s", run, err, wantError, out)
						}
						data, err := os.ReadFile(statePath)
						if err != nil {
							t.Fatal(err)
						}
						var ledger map[string]string
						if err := json.Unmarshal(data, &ledger); err != nil {
							t.Fatalf("invalid ledger: %v\n%s", err, data)
						}
						_, recorded := ledger[script.key]
						if recorded != (mode != "fail") {
							t.Fatalf("mode %s: recorded = %v\n%s", mode, recorded, data)
						}
						if recorded {
							if _, err := time.Parse(time.RFC3339, ledger[script.key]); err != nil {
								t.Fatalf("missing timestamp: %v\n%s", err, data)
							}
						}
						if state.retained && ledger["keep"] != now {
							t.Fatalf("unrelated entry changed: %s", data)
						}
						logged, err := os.ReadFile(logPath)
						if err != nil {
							t.Fatal(err)
						}
						wantAttempts := 1
						if state.retry && run > 0 {
							wantAttempts = 2
						}
						if count := strings.Count(string(logged), script.delivery); count != wantAttempts {
							t.Fatalf("run %d: attempts = %d, want %d\n%s", run, count, wantAttempts, logged)
						}
					}
				})
			}
		})
	}
}

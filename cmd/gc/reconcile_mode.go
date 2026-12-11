package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	sessionexec "github.com/gastownhall/gascity/internal/runtime/exec"
)

// reconcilerMode is the session reconciler a controller latched at boot from
// [daemon] session_reconciler. It never changes for the life of the process: a
// reload that names another mode only warns (reconcilerModeDrift).
type reconcilerMode uint8

const (
	reconcilerLegacy reconcilerMode = iota // zero value: every directly-built runtime is legacy
	reconcilerV2
)

// String returns the config spelling of the mode.
func (m reconcilerMode) String() string {
	if m == reconcilerV2 {
		return config.SessionReconcilerV2
	}
	return config.SessionReconcilerLegacy
}

// v2EffectsReal reports that the planner submits what admission lets
// through (C9, the cutover): v2 is admissible from config (and an exec
// runtime's remembered admission handshake, execReadiness), and its
// passes act. The v2purity analyzer reads it as its cutover gate.
const v2EffectsReal = true

// reconcilerModeLookupEnv is the environment the composition edges (gc start,
// the supervisor, doctor, the drain-ack CLI) latch with: the latch reads
// GC_SESSION from it for its runtime refusals (v2SessionRuntimeName), and an
// unset key's resolution reads GC_BEADS_CONDITIONAL_WRITES
// (v2DefaultConditionalWritesFallback). Tests replace it instead of setting
// the process environment; a test that does MUST NOT call t.Parallel().
var reconcilerModeLookupEnv = os.LookupEnv

// reconcilerModeReason is why the latch resolved its mode.
type reconcilerModeReason uint8

const (
	reconcilerExplicit       reconcilerModeReason = iota // [daemon] session_reconciler names the mode (or an alias)
	reconcilerDefaultV2                                  // unset, and the city can run v2
	reconcilerFallbackLegacy                             // unset, and v2DefaultFallbacks names why it cannot
)

// reconcilerResolution is the latch's answer: the mode, why, and, for a
// fallback, every reason v2 is not the default.
type reconcilerResolution struct {
	Mode      reconcilerMode
	Reason    reconcilerModeReason
	Fallbacks []string
}

// String renders the resolution as the boot log and doctor report it.
func (r reconcilerResolution) String() string {
	switch r.Reason {
	case reconcilerDefaultV2:
		return "v2 (default: session_reconciler is unset)"
	case reconcilerFallbackLegacy:
		return "legacy (default fallback: session_reconciler is unset and v2 is not available: " + strings.Join(r.Fallbacks, "; ") + ")"
	}
	return r.Mode.String() + " (set by [daemon] session_reconciler)"
}

// v2ExecOptInHint is the fix doctor and the boot log give for a default v2
// an exec runtime's handshake chose.
const v2ExecOptInHint = `set session_reconciler = "v2" to keep v2 and silence this warning, or "legacy" to keep legacy`

// firstHint is hint, unless one is already set: a doctor finding never
// replaces an earlier finding's fix.
func firstHint(set, hint string) string {
	if set != "" {
		return set
	}
	return hint
}

// v2ExecOptInNote is the note for a default v2 (session_reconciler unset)
// on an exec session runtime: its handshake, not the config, switched the
// city to v2 (D6). "" for any other resolution or runtime.
func v2ExecOptInNote(cfg *config.City, lookupEnv func(string) (string, bool), r reconcilerResolution) string {
	if r.Reason != reconcilerDefaultV2 {
		return ""
	}
	name := v2SessionRuntimeName(cfg, lookupEnv)
	if _, ok := execRuntimeScript(cfg, name); !ok {
		return ""
	}
	return fmt.Sprintf("session reconciler: v2 by default on the exec session runtime %q, whose handshake declares v2 (%s)", name, strings.Join(sessionexec.V2ProfileCapabilities(), ", "))
}

// reconcilerFallbackHint is the fix doctor and the boot log give for a
// fallback.
const reconcilerFallbackHint = `to run v2, remove or change the settings named; or set session_reconciler = "legacy" to keep legacy and silence this warning`

// latchReconcilerMode resolves the boot mode (resolveReconcilerMode); a
// refused mode is legacy with the error.
func latchReconcilerMode(cfg *config.City, cityPath string, lookupEnv func(string) (string, bool)) (reconcilerMode, error) {
	r, err := resolveReconcilerMode(cfg, cityPath, lookupEnv)
	if err != nil {
		return reconcilerLegacy, err
	}
	return r.Mode, nil
}

// resolveReconcilerMode resolves the boot mode from config, and outside it
// only the remembered exec admission handshake (execReadiness). Unknown
// values and an inadmissible explicit v2 are errors: the city does not start.
// An explicit v2 is admissible when the composed config enables no feature v2
// defers (v2LatchRefusals). An unset key is v2 when v2DefaultFallbacks names
// nothing, else legacy with those reasons (mc-dpo2b). An alias latches legacy
// silently; its load warning already tells the operator. On an error the
// resolution still carries the mode the key names (v2 for a refused v2), for
// doctor.
func resolveReconcilerMode(cfg *config.City, cityPath string, lookupEnv func(string) (string, bool)) (reconcilerResolution, error) {
	raw := cfg.Daemon.SessionReconciler
	mode, _, ok := cfg.Daemon.SessionReconcilerMode()
	switch {
	case !ok:
		return reconcilerResolution{}, fmt.Errorf(`[daemon] session_reconciler = %q is not a known value; set session_reconciler = "legacy" or "v2"`, raw)
	case mode == "":
		if fallbacks := v2DefaultFallbacks(cfg, cityPath, lookupEnv); len(fallbacks) > 0 {
			return reconcilerResolution{Mode: reconcilerLegacy, Reason: reconcilerFallbackLegacy, Fallbacks: fallbacks}, nil
		}
		return reconcilerResolution{Mode: reconcilerV2, Reason: reconcilerDefaultV2}, nil
	case mode != config.SessionReconcilerV2:
		return reconcilerResolution{}, nil
	}
	r := reconcilerResolution{Mode: reconcilerV2}
	if refusals := v2LatchRefusals(cfg, cityPath, lookupEnv); len(refusals) > 0 {
		parts := make([]string, len(refusals))
		for i, refusal := range refusals {
			parts[i] = refusal.String()
		}
		return r, fmt.Errorf(`[daemon] session_reconciler = %q is refused: %s; remove those settings or set session_reconciler = "legacy"`, raw, strings.Join(parts, "; "))
	}
	return r, nil
}

// reconcilerBootWarnings is what a controller logs once at boot about its
// resolution: the fallback and its reasons, a default v2 that an exec
// session runtime's handshake opted the city into (owner decision D6), and
// under v2 each setting v2 ignores (v2IgnoredSettings).
func reconcilerBootWarnings(cfg *config.City, lookupEnv func(string) (string, bool), r reconcilerResolution) []string {
	var out []string
	if r.Reason == reconcilerFallbackLegacy {
		out = append(out, "session reconciler: "+r.String()+"; "+reconcilerFallbackHint)
	}
	if note := v2ExecOptInNote(cfg, lookupEnv, r); note != "" {
		out = append(out, note+"; "+v2ExecOptInHint)
	}
	if r.Mode == reconcilerV2 {
		out = append(out, v2IgnoredSettings(cfg)...)
	}
	return out
}

// doctorReconcilerMode is the session reconciler a doctor check reads: the
// latch's resolution under lookupEnv (reconcilerModeLookupEnv when nil), with
// a refused explicit v2 read as the v2 it names, and the line naming the mode
// and why, for the check's details.
func doctorReconcilerMode(cfg *config.City, cityPath string, lookupEnv func(string) (string, bool)) (reconcilerMode, string) {
	if lookupEnv == nil {
		lookupEnv = reconcilerModeLookupEnv
	}
	res, err := resolveReconcilerMode(cfg, cityPath, lookupEnv)
	switch {
	case err == nil:
		return res.Mode, "session reconciler: " + res.String()
	case res.Mode == reconcilerV2:
		return res.Mode, "session reconciler: v2 (set by [daemon] session_reconciler), which the controller refuses to start: " + err.Error()
	}
	return res.Mode, "session reconciler: not resolved: " + err.Error()
}

// reconcilerModeDrift reports, once per transition, that the session_reconciler
// on disk no longer resolves to the mode this controller latched at boot: a
// changed key, or an unset key whose config now resolves the other way (a
// default-v2 city that gains a true gap, or a fallback city that loses its
// last reason). It never re-latches: the running mode is fixed until the
// controller restarts.
type reconcilerModeDrift struct {
	running  reconcilerMode
	cityPath string // the city whose exec runtime's admission handshake it reads
	// fellBack is set when this controller runs legacy because its default
	// v2 failed the boot probe (reconcile_boot_fallback.go): an unset key
	// that resolves to the v2 default is then not a pending restart, since
	// the next start probes and falls back again until the refusal is fixed.
	fellBack  bool
	lookupEnv func(string) (string, bool) // what the controller latched with; nil has no override
	reported  string                      // the on-disk value last reported; "" while in sync
}

// reconcilerDriftCLINote ends every pending-restart warning: the drain
// commands ask the running controller its mode (cityRunsV2), so they keep to
// the running mode too.
const reconcilerDriftCLINote = "until it restarts, gc runtime drain, drain-ack and undrain (gc hook's drain-ack among them) keep to the mode it runs"

// observe returns the pending-restart warning for a reload candidate, or ""
// when the candidate resolves to the running mode or the same drift was
// already reported. The warning says when the next controller start would
// refuse the candidate, so a reload never presents an inadmissible value as
// pending, and for an unset key it names what the key resolves to and why.
//
// Under strict mode a standalone controller (gc start --foreground) rejects a
// candidate with an unknown value in reloadConfig, before observe runs: the
// unknown-value load warning is strict-fatal. Only --no-strict and the
// supervisor reach observe with one.
func (d *reconcilerModeDrift) observe(cfg *config.City) string {
	r, err := resolveReconcilerMode(cfg, d.cityPath, d.lookupEnv)
	if err == nil && r.Mode == d.running {
		d.reported = ""
		return ""
	}
	if err == nil && d.fellBack && r.Reason == reconcilerDefaultV2 && d.running == reconcilerLegacy {
		const fallbackNote = "fallback"
		if d.reported == fallbackNote {
			return ""
		}
		d.reported = fallbackNote
		return "session_reconciler on disk is unset, which resolves to the v2 default; this controller runs legacy because v2's boot check refused this city at start (gc doctor names why). A restart probes again and runs v2 only once that refusal is repaired"
	}
	mode, _, ok := cfg.Daemon.SessionReconcilerMode()
	var onDisk string
	switch {
	case !ok:
		onDisk = fmt.Sprintf("%q (not a known value)", strings.TrimSpace(cfg.Daemon.SessionReconciler))
	case mode == "":
		onDisk = "unset, which resolves to " + r.String()
	default:
		onDisk = mode
	}
	if onDisk == d.reported {
		return ""
	}
	d.reported = onDisk
	warning := fmt.Sprintf("pending restart: session_reconciler on disk is %s; this controller runs %s", onDisk, d.running)
	if err != nil {
		warning += "; the next controller start will refuse it: " + err.Error()
	}
	if note := v2ExecOptInNote(cfg, d.lookupEnv, r); err == nil && note != "" {
		warning += "; " + note
	}
	return warning + "; " + reconcilerDriftCLINote
}

// sessionReconcilerDoctorCheck reports the [daemon] session_reconciler choice.
// queryPass asks a v2 controller for its last pass (queryV2PassStatus);
// capabilities, when the store checks run, reads C0.7's capabilities of the
// sessions and graph class stores.
type sessionReconcilerDoctorCheck struct {
	cfg          *config.City
	lookupEnv    func(string) (string, bool)
	queryPass    func(cityPath string) (v2PassStatus, error)
	capabilities func() ([]v2StoreCapability, error)
}

func newSessionReconcilerDoctorCheck(cfg *config.City, lookupEnv func(string) (string, bool)) *sessionReconcilerDoctorCheck {
	return &sessionReconcilerDoctorCheck{cfg: cfg, lookupEnv: lookupEnv, queryPass: queryV2PassStatus}
}

// Name implements doctor.Check.
func (*sessionReconcilerDoctorCheck) Name() string { return "daemon-session-reconciler" }

// CanFix implements doctor.Check. Choosing the reconciler is an operator edit.
func (*sessionReconcilerDoctorCheck) CanFix() bool { return false }

// WarmupEligible implements doctor.Check. `gc start` already refuses an
// unknown value or an inadmissible v2 itself.
func (*sessionReconcilerDoctorCheck) WarmupEligible() bool { return false }

// Fix implements doctor.Check.
func (*sessionReconcilerDoctorCheck) Fix(_ *doctor.CheckContext) error { return nil }

// Run implements doctor.Check: an error for any value the controller latch
// refuses (unknown, or an explicit v2 while inadmissible); a warning for an
// alias (whose fix drops the key when nothing needs legacy), for an unset
// key that falls back to legacy (naming every reason), for a "legacy" pin
// that nothing needs (legacy is deprecated; legacyNeed), and for a v2 city
// that sets a key v2 ignores (v2IgnoredSettings); OK otherwise. The message
// names the resolved mode and why: set explicitly, the v2 default, or the
// legacy fallback. Resolution comes from the latch itself, so doctor and
// controller start never disagree. When the city resolves legacy (a pin, an
// alias, the unset-key fallback, or a refused value) it lists, as Details,
// each legacy hold (legacyHolds) by ID, and for a pin or an alias no hold
// needs, the store state a v2 boot would refuse (legacyStoreRefusal); under
// v2, the last pass's age when the controller answers; and each class
// store's C0.7 capabilities. C0.7 makes a latched v2 whose boot it would
// refuse an error.
func (c *sessionReconcilerDoctorCheck) Run(ctx *doctor.CheckContext) *doctor.CheckResult {
	r := &doctor.CheckResult{Name: c.Name()}
	res, err := resolveReconcilerMode(c.cfg, cityPathOf(ctx), c.lookupEnv)
	mode := res.Mode
	if err != nil {
		mode = reconcilerLegacy
	}
	caps, capsErr := c.readCapabilities()
	need := c.readLegacyNeed(cityPathOf(ctx), res, err, caps)
	c.reportResolution(r, res, err, need)
	fellBack := reportV2BootFallback(r, cityPathOf(ctx), res, err)
	if ignored := v2IgnoredSettings(c.cfg); mode == reconcilerV2 && len(ignored) > 0 {
		r.Status = doctor.StatusWarning
		r.Message += "; " + strings.Join(ignored, "; ")
		r.FixHint = firstHint(r.FixHint, "remove the settings v2 ignores")
	}
	if note := v2ExecOptInNote(c.cfg, c.lookupEnv, res); err == nil && note != "" && !fellBack {
		r.Status = doctor.StatusWarning
		r.Message += "; " + note
		r.FixHint = firstHint(r.FixHint, v2ExecOptInHint)
	}
	if detail, warn, hint := execRuntimeDoctorDetail(c.cfg, cityPathOf(ctx), c.lookupEnv, mode); detail != "" && !fellBack {
		r.Details = append(r.Details, detail)
		if warn != "" {
			r.Status = doctor.StatusWarning
			r.Message += "; " + warn
			r.FixHint = firstHint(r.FixHint, hint)
		}
	}
	r.Details = append(r.Details, need.details()...)
	c.reportLastPass(r, cityPathOf(ctx), mode)
	c.reportCapabilities(r, mode, caps, capsErr)
	return r
}

// readCapabilities reads C0.7's capabilities of the sessions and graph class
// stores when the store checks run (capabilities is set): nil, nil
// otherwise.
func (c *sessionReconcilerDoctorCheck) readCapabilities() ([]v2StoreCapability, error) {
	if c.capabilities == nil {
		return nil, nil
	}
	return c.capabilities()
}

// readLegacyNeed reads what the resolution needs legacy for: nothing for v2;
// for any other, the config's holds, and for a pin or an alias that none
// needs, the store state a v2 boot would refuse, from caps (C0.7) and the O6
// fallback record (legacyStoreRefusal). err is the resolution's refusal: a
// refused value runs nothing, so it lists the holds but is no pin.
func (c *sessionReconcilerDoctorCheck) readLegacyNeed(cityPath string, res reconcilerResolution, err error, caps []v2StoreCapability) legacyNeed {
	if err == nil && res.Mode == reconcilerV2 {
		return legacyNeed{}
	}
	n := legacyNeed{explicit: err == nil && res.Reason == reconcilerExplicit, holds: legacyHolds(c.cfg, cityPath, c.lookupEnv)}
	if n.explicit && len(n.holds) == 0 {
		n.storeRefusal = legacyStoreRefusal(cityPath, caps)
	}
	return n
}

// reportResolution sets r's status, message and fix from the resolution
// alone: an error for a refused value, a warning for an alias, for the
// unset-key fallback and for a pin nothing needs (need), else OK.
func (c *sessionReconcilerDoctorCheck) reportResolution(r *doctor.CheckResult, res reconcilerResolution, err error, need legacyNeed) {
	_, alias, _ := c.cfg.Daemon.SessionReconcilerMode()
	switch {
	case err != nil:
		r.Status = doctor.StatusError
		r.Message = err.Error() + "; the controller refuses to start"
		r.FixHint = `set session_reconciler = "legacy" to run the legacy reconciler`
	case alias:
		r.Status = doctor.StatusWarning
		r.Message = fmt.Sprintf("[daemon] session_reconciler = %q is a deprecated alias for legacy; session reconciler: %s", c.cfg.Daemon.SessionReconciler, res)
		r.FixHint = need.aliasFix()
	case res.Reason == reconcilerFallbackLegacy:
		r.Status = doctor.StatusWarning
		r.Message = "session reconciler: " + res.String()
		r.FixHint = reconcilerFallbackHint
	case need.unneeded():
		r.Status = doctor.StatusWarning
		r.Message = "session reconciler: " + res.String() + "; " + legacyPinDeprecatedNote
		r.FixHint = legacyPinDeprecatedHint
	default:
		r.Status = doctor.StatusOK
		r.Message = "session reconciler: " + res.String()
	}
}

// reportV2BootFallback is the O6 safety net's finding: the last default-v2
// boot fell back to legacy over a refusal (reconcile_boot_fallback.go). It
// reports whether it made the finding. The controller then runs legacy, so
// the exec opt-in and fence findings, which are about running v2, are not
// made, and no later finding replaces the repair hint.
func reportV2BootFallback(r *doctor.CheckResult, cityPath string, res reconcilerResolution, err error) bool {
	if err != nil || res.Reason != reconcilerDefaultV2 || cityPath == "" {
		return false
	}
	rec, ok := readReconcilerV2FallbackRecord(cityPath)
	if !ok {
		return false
	}
	r.Status = doctor.StatusWarning
	r.Message += fmt.Sprintf("; the last boot (%s) FELL BACK TO LEGACY because v2 would refuse it: %s", rec.At, rec.Refusal)
	r.FixHint = `repair what the refusal names so the default v2 boots, or set session_reconciler = "legacy" to keep legacy`
	return true
}

// reportLastPass adds a v2 controller's last pass to r's details, when the
// city runs v2 and its controller answers with one (queryPass).
func (c *sessionReconcilerDoctorCheck) reportLastPass(r *doctor.CheckResult, cityPath string, mode reconcilerMode) {
	if mode != reconcilerV2 || cityPath == "" || c.queryPass == nil {
		return
	}
	if st, err := c.queryPass(cityPath); err == nil && st.Passes > 0 {
		r.Details = append(r.Details, fmt.Sprintf("v2 last pass record: %s ago (%d passes)", time.Duration(st.LastPassAgeMS)*time.Millisecond, st.Passes))
	}
}

// reportCapabilities adds each class store's C0.7 capabilities to r, and
// makes r an error when mode is v2 and C0.7 would refuse its boot. caps and
// err are readCapabilities' read.
func (c *sessionReconcilerDoctorCheck) reportCapabilities(r *doctor.CheckResult, mode reconcilerMode, caps []v2StoreCapability, err error) {
	if c.capabilities == nil {
		return
	}
	if err != nil {
		r.Details = append(r.Details, "C0.7: not checked: "+err.Error())
		return
	}
	for _, got := range caps {
		r.Details = append(r.Details, "C0.7 "+got.String())
	}
	if refusal := v2CapabilityRefusal(caps); refusal != nil && mode == reconcilerV2 {
		r.Status, r.Message = doctor.StatusError, refusal.Error()
		r.FixHint = `see the message for the fix, or set session_reconciler = "legacy"`
	}
}

// reconcilerModeCommand asks the controller socket for the session
// reconciler it latched at boot (reconcilerModeReply). It is how a process
// that holds no latch (the CLI's inline lane pass, the prompt hook) learns
// the running mode: the latch lives only in the controller's process, and
// the on-disk config may already name another mode (reconcilerModeDrift).
const reconcilerModeCommand = "reconciler-mode"

// reconcilerModeReply is the controller's answer to reconcilerModeCommand:
// the latched mode's config spelling (reconcilerMode.String).
type reconcilerModeReply struct {
	SessionReconciler string `json:"session_reconciler"`
}

// reconcilerModeReplyFor is the reply of a controller whose wake is wake,
// and false when it has none to answer from: the latched mode rides on the
// wiring's wake (newControllerWiring). It answers only a mode it can name
// for certain: a wake with no mode this build knows, or one that carries a
// v2 planner but names another mode, gets no reply, so the reader takes the
// mode as unknown and honors the stop request's keys rather than reading a
// v2 controller as legacy.
func reconcilerModeReplyFor(wake *controllerWake) (reconcilerModeReply, bool) {
	if wake == nil {
		return reconcilerModeReply{}, false
	}
	switch {
	case wake.mode == reconcilerV2:
		return reconcilerModeReply{SessionReconciler: config.SessionReconcilerV2}, true
	case wake.mode == reconcilerLegacy && wake.planner == nil:
		return reconcilerModeReply{SessionReconciler: config.SessionReconcilerLegacy}, true
	}
	return reconcilerModeReply{}, false
}

// reconcilerModeSend is the transport queryControllerReconcilerMode asks the
// controller socket over: sendControllerCommandWithTimeouts. It is a mutable
// global test seam, so a test can answer the verb as a controller would
// without a listener; tests that swap it MUST NOT call t.Parallel().
var reconcilerModeSend = sendControllerCommandWithTimeouts

// errReconcilerModeNoTime is the unknown mode of a query given no time to
// ask: the caller's deadline leaves none.
var errReconcilerModeNoTime = errors.New("no time left to ask the controller")

// queryControllerReconcilerMode asks the city's controller for the mode it
// latched, each leg of the exchange (dial, write, read) bounded by leg.
// known is false, with err saying why, when the query is given no time (leg
// not positive) or the city is a worker site, where no controller socket
// serves the box (both without dialing), when no controller answers, when
// one predates the command (it closes the connection without a reply), or
// when the reply names no mode this build knows: the caller must then assume
// nothing about the running mode.
func queryControllerReconcilerMode(cityPath string, leg time.Duration) (mode reconcilerMode, known bool, err error) {
	if leg <= 0 {
		return reconcilerLegacy, false, errReconcilerModeNoTime
	}
	if onWorkerSite(cityPath) {
		return reconcilerLegacy, false, errWorkerSiteNoController
	}
	resp, err := reconcilerModeSend(cityPath, reconcilerModeCommand, leg, leg, leg)
	if err != nil {
		return reconcilerLegacy, false, err
	}
	if mode, known = decodeReconcilerModeReply(resp); !known {
		return reconcilerLegacy, false, fmt.Errorf("the controller's reply %q names no session reconciler this build knows", resp)
	}
	return mode, true, nil
}

// decodeReconcilerModeReply reads a controller's reply to
// reconcilerModeCommand; known is false for a reply that is not one, or that
// names no mode this build knows.
func decodeReconcilerModeReply(resp []byte) (mode reconcilerMode, known bool) {
	var reply reconcilerModeReply
	if err := json.Unmarshal(resp, &reply); err != nil {
		return reconcilerLegacy, false
	}
	switch reply.SessionReconciler {
	case config.SessionReconcilerLegacy:
		return reconcilerLegacy, true
	case config.SessionReconcilerV2:
		return reconcilerV2, true
	}
	return reconcilerLegacy, false
}

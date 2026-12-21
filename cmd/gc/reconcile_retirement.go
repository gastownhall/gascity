package main

import (
	"fmt"

	"github.com/gastownhall/gascity/internal/config"
)

// legacyHold is one reason a city needs the legacy session reconciler: a
// configured feature or runtime v2 does not support yet, or a store setting
// v2 cannot run on. ID is its legacyHoldCatalog row (and its row in the
// "Legacy retirement" table of engdocs/architecture/reconciler-v2.md);
// Reason is the operator-facing text the latch refusal or the unset-key
// fallback already gives.
type legacyHold struct {
	ID     string
	Reason string
}

// Hold IDs that no latch refusal's parity PR names.
const (
	legacyHoldRuntimeUnsupported = "RUNTIME-UNSUPPORTED"
	legacyHoldExecReady          = "EXEC-READY"
	legacyHoldConditionalWrites  = "CW-OFF"
	legacyHoldStoreSplit         = "STORE-SPLIT"
)

// legacyPinDeprecatedNote is what doctor adds to a "legacy" pin that nothing
// needs (legacyNeed), and legacyPinDeprecatedHint its fix: the pin only keeps
// the city off v2, and legacy is being retired. The fix drops the key rather
// than naming v2, since store state can still refuse v2 unseen (C11's census
// is on record only once a default-v2 boot fell back over it): over such
// state an unset key's boot falls back to legacy and records why (the O6
// fallback), where an explicit v2 refuses to start. legacyPinDeprecatedBoot
// is the boot log's form, after the resolution.
const (
	legacyPinDeprecatedNote = "legacy is deprecated and will be removed, and nothing in this config needs it"
	legacyPinDeprecatedHint = "remove session_reconciler (v2 is the default; a city whose stores v2 refuses falls back to legacy at boot and says why)"
	legacyPinDeprecatedBoot = "is deprecated and will be removed: nothing in this config needs it; " + legacyPinDeprecatedHint
)

// legacyHoldCatalog is every hold ID legacyHolds can return, in the order of
// the doc's hold table, with what lifts it: a parity slice (PAR-*) that
// teaches v2 the feature, or an operator change. Legacy is deleted once no
// code-lifted row remains. A slice that lifts a hold deletes its row here and
// in the doc table in the same change (TestReconcilerV2DocPinsLegacyRetirement).
var legacyHoldCatalog = []struct{ ID, LiftedBy string }{
	{"PAR-DEP", "the PAR-DEP parity slice: dependency-gated wakes and floors under v2"},
	{"PAR-AGE", "the PAR-AGE parity slice: max-age restarts under v2"},
	{"PAR-CHAT", "the PAR-CHAT parity slice: chat auto-suspend under v2"},
	{"PAR-K8S", "the PAR-K8S parity slice: the k8s runtime (and hybrid's k8s leg) reads liveness fresh"},
	{"PAR-HERDR", "the PAR-HERDR parity slice: the herdr runtime reads liveness fresh"},
	{"PAR-T3", "the PAR-T3 parity slice: the t3bridge runtime, either spelling, reads liveness fresh"},
	{"PAR-SSH", "the PAR-SSH parity slice: the ssh runtime reads liveness fresh"},
	{legacyHoldRuntimeUnsupported, "a parity slice that admits the runtime to v2SessionRuntimesAdmitted"},
	{legacyHoldExecReady, "the operator: the exec script's handshake declares observe.v1 and report-attachment (gc runtime conformance)"},
	{legacyHoldConditionalWrites, "the operator: [beads] conditional_writes and GC_BEADS_CONDITIONAL_WRITES resolve to auto or require"},
	{legacyHoldStoreSplit, "the operator: the sessions and graph classes move to a sqlite-beads binding (gc storage migrate --from-work)"},
}

// legacyHoldOfLatchRefusal is the hold a latch refusal names: its parity PR,
// else EXEC-READY for a refusal the operator fixes (an exec runtime), else
// RUNTIME-UNSUPPORTED for a runtime no parity slice covers yet.
func legacyHoldOfLatchRefusal(r latchRefusal) legacyHold {
	id := r.ParityPR
	switch {
	case id != "":
	case r.Fix != "":
		id = legacyHoldExecReady
	default:
		id = legacyHoldRuntimeUnsupported
	}
	return legacyHold{ID: id, Reason: r.String()}
}

// legacyHolds lists every reason cfg needs the legacy session reconciler, in
// a fixed order: the latch refusals (v2LatchRefusals), then conditional
// writes off, then each sessions or graph class binding that is not
// sqlite-beads. It reads what v2DefaultFallbacks reads (config, lookupEnv,
// the builtin runtime registry and the remembered exec handshake), never a
// store: store state a v2 boot refuses is the O6 fallback's
// (reconcile_boot_fallback.go) and legacyStoreRefusal's. nil means nothing
// in cfg needs legacy.
func legacyHolds(cfg *config.City, cityPath string, lookupEnv func(string) (string, bool)) []legacyHold {
	var out []legacyHold
	for _, r := range v2LatchRefusals(cfg, cityPath, lookupEnv) {
		out = append(out, legacyHoldOfLatchRefusal(r))
	}
	if reason := v2DefaultConditionalWritesFallback(cfg, lookupEnv); reason != "" {
		out = append(out, legacyHold{ID: legacyHoldConditionalWrites, Reason: reason})
	}
	for _, reason := range v2DefaultStoreKindFallbacks(cfg) {
		out = append(out, legacyHold{ID: legacyHoldStoreSplit, Reason: reason})
	}
	return out
}

// legacyStoreRefusal is the store state a v2 boot of the city would refuse,
// as far as it is known without a probe: C0.7's refusal of caps, the class
// stores' capabilities doctor read (the boot reads none), else the refusal
// the O6 fallback recorded. A default-v2 boot that fell back over C0.7 or
// C11 leaves that record, and it stays while the key pins legacy, since only
// a default-v2 boot probes again and removes it. "" when neither shows a
// refusal; C11's census itself is read only by the O6 probe and doctor's
// v2-session-migration check.
func legacyStoreRefusal(cityPath string, caps []v2StoreCapability) string {
	if refusal := v2CapabilityRefusal(caps); refusal != nil {
		return refusal.Error()
	}
	if cityPath == "" {
		return ""
	}
	if rec, ok := readReconcilerV2FallbackRecord(cityPath); ok {
		return fmt.Sprintf("the last default-v2 boot (%s) fell back to legacy because v2 would refuse it: %s", rec.At, rec.Refusal)
	}
	return ""
}

// legacyNeed is what a city that resolves legacy needs it for, as doctor
// reads it: its holds (legacyHolds), and, for an explicit legacy (a pin or
// an alias) no hold needs, the store state a v2 boot would refuse
// (legacyStoreRefusal). The zero value is a v2 resolution's: it needs
// nothing.
type legacyNeed struct {
	explicit     bool // a pin or an alias, not the unset-key fallback or a refused value
	holds        []legacyHold
	storeRefusal string
}

// unneeded reports an explicit legacy that nothing needs: the pin only
// keeps the city off v2, and legacy is deprecated.
func (n legacyNeed) unneeded() bool {
	return n.explicit && len(n.holds) == 0 && n.storeRefusal == ""
}

// aliasFix is the fix for a deprecated alias for legacy: drop the key when
// nothing needs legacy, else pin it.
func (n legacyNeed) aliasFix() string {
	if n.unneeded() {
		return legacyPinDeprecatedHint
	}
	return `set session_reconciler = "legacy"`
}

// details is n as doctor's detail lines: each hold by ID, then the store
// state.
func (n legacyNeed) details() []string {
	var out []string
	for _, h := range n.holds {
		out = append(out, "legacy hold "+h.ID+": "+h.Reason)
	}
	if n.storeRefusal != "" {
		out = append(out, "legacy needed by store state: "+n.storeRefusal)
	}
	return out
}

// legacyPinBootWarning is the boot log's line for an explicit legacy
// resolution (a pin or an alias) that nothing needs, or "". It runs no
// handshake probe and opens no store: on an exec session runtime it is
// always "", since the runtime's readiness needs a probe a pin's boot never
// otherwise runs (resolveReconcilerMode returns before the refusals), and
// of store state it reads only the O6 fallback record. Doctor probes and
// reads C0.7, and reports either city.
func legacyPinBootWarning(cfg *config.City, cityPath string, lookupEnv func(string) (string, bool), res reconcilerResolution) string {
	if res.Reason != reconcilerExplicit || res.Mode != reconcilerLegacy {
		return ""
	}
	if _, isExec := execRuntimeScript(cfg, v2SessionRuntimeName(cfg, lookupEnv)); isExec {
		return ""
	}
	if len(legacyHolds(cfg, cityPath, lookupEnv)) > 0 || legacyStoreRefusal(cityPath, nil) != "" {
		return ""
	}
	return "session reconciler: " + res.String() + " " + legacyPinDeprecatedBoot
}

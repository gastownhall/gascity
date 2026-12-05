package main

import "github.com/gastownhall/gascity/internal/config"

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

// legacyPinDeprecatedNote is what doctor adds to a "legacy" pin that no
// legacy hold needs, and legacyPinDeprecatedHint its fix: the pin only keeps
// the city off v2, and legacy is being retired. legacyPinDeprecatedBoot is
// the boot log's form, after the resolution.
const (
	legacyPinDeprecatedNote = "legacy is deprecated and will be removed, and nothing in this config needs it"
	legacyPinDeprecatedHint = `remove session_reconciler (v2 is the default) or set session_reconciler = "v2"`
	legacyPinDeprecatedBoot = `is deprecated and will be removed: nothing in this config needs it; remove session_reconciler or set it to "v2"`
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
// store: store-state refusals stay with the boot fallback
// (reconcile_boot_fallback.go). nil means nothing in cfg needs legacy.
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

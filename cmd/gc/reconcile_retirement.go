package main

import (
	"github.com/gastownhall/gascity/internal/config"
)

// legacyHold is one reason a city needs the legacy session reconciler.
type legacyHold struct {
	ID     string // its legacyHoldCatalog row and doc-table row
	Reason string // operator-facing text: today's refusal/fallback text, unchanged
}

// legacyHoldCatalog is every hold ID, in doc-table order
// (engdocs/architecture/reconciler-v2.md, "Legacy retirement"), with what
// lifts it. A parity slice that lands deletes its catalog row and its doc
// row together (TestReconcilerV2DocPinsLegacyRetirement).
var legacyHoldCatalog = []struct{ ID, LiftedBy string }{
	{"PAR-DEP", "PAR-DEP lands dependency-gated wakes and floors in v2"},
	{"PAR-AGE", "PAR-AGE lands max-age restarts in v2"},
	{"PAR-CHAT", "PAR-CHAT lands chat auto-suspend in v2"},
	{"PAR-K8S", "PAR-K8S lands the k8s (and hybrid) session runtime in v2"},
	{"PAR-HERDR", "PAR-HERDR lands the herdr session runtime in v2"},
	{"PAR-T3", "PAR-T3 lands the t3bridge session runtime in v2"},
	{"PAR-SSH", "PAR-SSH lands the ssh session runtime in v2"},
	{"RUNTIME-UNSUPPORTED", "the runtime joins v2SessionRuntimesAdmitted by reading liveness fresh with errors"},
	{"EXEC-READY", "the exec runtime's handshake declares the v2 profile (observe.v1 and report-attachment)"},
	{"CW-OFF", "conditional writes resolve on (auto or require) for the city's stores"},
	{"STORE-SPLIT", "the sessions and graph classes sit on a sqlite-beads binding (gc storage migrate)"},
}

// legacyHolds is every reason the city at cfg needs the legacy session
// reconciler, one legacyHold per reason, or nil for a city v2 can run. It
// reads what v2DefaultFallbacks reads — cfg, lookupEnv, the builtin runtime
// registry and the remembered exec admission probe (execReadiness) — never a
// store. Store-state refusals (C0.7's boot census) are not config: they stay
// with the O6 boot-fallback record (cmd/gc/reconcile_boot_fallback.go).
func legacyHolds(cfg *config.City, cityPath string, lookupEnv func(string) (string, bool)) []legacyHold {
	var out []legacyHold
	for _, r := range v2LatchRefusals(cfg, cityPath, lookupEnv) {
		out = append(out, legacyHold{ID: holdIDOfRefusal(r), Reason: r.String()})
	}
	if reason := v2DefaultConditionalWritesFallback(cfg, lookupEnv); reason != "" {
		out = append(out, legacyHold{ID: "CW-OFF", Reason: reason})
	}
	for _, reason := range v2DefaultStoreKindFallbacks(cfg) {
		out = append(out, legacyHold{ID: "STORE-SPLIT", Reason: reason})
	}
	return out
}

// holdIDOfRefusal is the hold a latch refusal names: its parity PR, or
// EXEC-READY for one whose fix is the operator's to apply (the exec
// handshake, the whitespace name), or RUNTIME-UNSUPPORTED for a runtime no
// parity slice covers yet.
func holdIDOfRefusal(r latchRefusal) string {
	switch {
	case r.ParityPR != "":
		return r.ParityPR
	case r.Fix != "":
		return "EXEC-READY"
	}
	return "RUNTIME-UNSUPPORTED"
}

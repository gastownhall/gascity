package worklegs

const (
	gascity = "github.com/gastownhall/gascity/"
	beads   = gascity + "internal/beads"
)

// Analyzer is the lint as nogo runs it over the repository.
var Analyzer = New(Config{
	Package:      gascity + "cmd/gc",
	DefiningFile: "work_location.go",
	Guarded:      []string{"WorkLegs", "cityWorkLeg"},
	GuardedReads: map[string][]string{"WorkLegs": {"plan", "work", "err"}},
	Mints: map[string]map[string]string{
		"cityWorkLegOf": {
			"CityRuntime.workLegs":             "cr.cityWorkStore(): the store the controller registers as the city's work leg",
			"controllerState.WakeStartRefusal": "cs.cityWorkStore(): the API's controller work store",
			"doSessionWake":                    "deps.store: cmdSessionWake's openCityStore",
			"cmdSessionClose":                  "openCityStore",
			"drainAckSeat":                     "openCityStoreAtWithConfig in openDrainAckCity (the drain-ack release and its started-claim check)",
			"doStartStandalone":                "oneShotStore, the store the one-shot pass registers as the work leg",
			"gather":                           "gatherEnv.WorkStore: cr.cityBeadStore (newPlannerHost)",
			"gatherEnv.externalReadsEnv":       "gatherEnv.WorkStore, as gather mints it",
		},
		"workLegsFromCensus": {
			"CityRuntime.workLegs":       "over cityWorkLegOf(cr.cityWorkStore())",
			"wakeWillNotStart":           "over wakeVerdictDeps.work, minted by its two callers",
			"cmdSessionClose":            "over its cityWorkLegOf",
			"drainAckSeat":               "over its cityWorkLegOf",
			"doStartStandalone":          "over its cityWorkLegOf",
			"gather":                     "over its cityWorkLegOf",
			"gatherEnv.externalReadsEnv": "over its cityWorkLegOf",
		},
	},
	// The release primitives (R9 REL): every release path goes through
	// ReleaseClaims, whose body (releaseListed) hands each claim to
	// releaseServed, which alone names the release writes; the rest is their
	// own layering.
	Releases: map[string]map[string]string{
		"workAssignment.ReleaseWorkBead":         {"releaseServed": "the verb's release of one claim"},
		"workAssignment.ReleaseDetachedWorkBead": {"releaseServed": "the verb's release of one claim carrying gc.detached, clearing it in the release write"},
		"releaseOrphanedPoolAssignment":          {"releaseServed": "the verb's release of one claim (the orphan write)"},
		"workAssignment.releaseStoreBlockedWorkBead": {
			"releaseServedStoreBlocked": "releaseServed's release of one store-blocked claim, fenced on its raw status",
		},
		"workAssignment.releaseWorkBead": {
			"workAssignment.ReleaseWorkBead":         "its body",
			"workAssignment.ReleaseDetachedWorkBead": "its body, clearing gc.detached in the release write",
		},
		"releasePoolAssignmentWithRecheck": {
			"releaseOrphanedPoolAssignment": "its fallback tier",
		},
		"releaseWorkAssignmentIfRevisionMatches": {
			"workAssignment.releaseWorkBead":             "its revision-fenced tier",
			"releaseOrphanedPoolAssignment":              "its revision-fenced tier",
			"workAssignment.releaseStoreBlockedWorkBead": "its revision-fenced tier",
		},
		"releaseWorkAssignmentIfCurrent": {"workAssignment.releaseWorkBead": "its assignee-fenced tier"},
		"releaseAssignmentFenced": {
			"workAssignment.releaseWorkBead":             "its fenced tier",
			"workAssignment.ReassignWorkBead":            "a reassignment's fenced write, not a release",
			"releasePoolAssignmentWithRecheck":           "its fenced write",
			"workAssignment.releaseStoreBlockedWorkBead": "its fenced tier, on the raw status",
		},
	},
	Scope:        "workScope",
	ScopeImpls:   []string{"ReleaseScope", "RefuseScope"},
	WorkStore:    beads + ".WorkStore",
	SessionStore: beads + ".SessionStore",
})

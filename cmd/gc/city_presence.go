package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/citypresence"
	"github.com/gastownhall/gascity/internal/config"
)

// One live city per bead store.
//
// Two cities on one bead store take each other's sessions and work: the
// controller adopts every open session bead its config matches, and claims
// carry no city, so the same rig name or the same city-scoped agent in two
// cities is one identity to the store. Claims cannot yet say which city made
// them, so gc keeps a presence record of each running city in every store it
// uses (internal/citypresence) and checks it at the points a city attaches to
// a store:
//
//   - gc start (the supervisor's city start, and gc start --foreground) refuses
//     a city while another live city uses one of its stores as the same rig, or
//     either city uses it as its city store: that start is where the collision
//     begins, and the check runs before the start's own writes to the stores;
//   - gc rig add refuses the same way for the rig it adds, before city.toml
//     changes, since a running city starts working a new rig at once;
//   - gc init only warns: the city it creates starts through the supervisor,
//     whose start check refuses;
//   - gc doctor reports it;
//   - the running controller rewrites its records and logs a loud warning when
//     another city appears later (cityPresenceKeeper).
//
// A rig shared under different rig names is a warning, not a refusal: the
// rig-scoped identities stay apart. Any check that cannot run (a store error,
// a store that refuses the record type) warns and lets the command go on, so
// a single city never stops on it. GC_SHARED_STORE_GUARD=warn downgrades the
// refusals to warnings.

// sharedStoreGuardEnv names the override: exactly "warn" turns the shared
// bead store refusals of gc start, the supervisor and gc rig add into
// warnings. The supervisor reads it from its own environment, so it is one of
// supervisorServiceEnvKeys.
const sharedStoreGuardEnv = "GC_SHARED_STORE_GUARD"

// sharedStoreGuardWarnOnly reads the override from the environment. Any other
// non-empty value is named in a notice and refuses as usual, so a typo never
// silently disables the guard.
func sharedStoreGuardWarnOnly(stderr io.Writer, prefix string) bool {
	v := os.Getenv(sharedStoreGuardEnv)
	switch v {
	case "":
		return false
	case "warn":
		return true
	default:
		fmt.Fprintf(stderr, "%s: warning: %s=%q is not recognized (the only value is \"warn\"); the shared bead store check refuses as usual\n", prefix, sharedStoreGuardEnv, v) //nolint:errcheck // best-effort stderr
		return false
	}
}

// presenceHostname reads the host name a presence record names; a test seam.
var presenceHostname = os.Hostname

// cityPresenceSelf is the city at cityPath as its presence records name it.
// mint gives a city without an identity its first one (the controller, which
// publishes the records); a read-only caller passes false and gets an empty
// CityID for such a city, which no record carries. runID is the controller
// run, "" for a command that only reads, and Since is now: when the run or the
// check begins. The host name is never the identity; a host name that cannot
// be read is left empty (rendered as "an unknown host"), which only turns off
// the same-host-and-directory rule of citypresence.Evaluate.
func cityPresenceSelf(cityPath, cityName, runID string, mint bool) (citypresence.Self, error) {
	var (
		id  string
		err error
	)
	if mint {
		id, err = loadOrMintCityPresenceID(cityPath)
	} else {
		id, _, err = readCityPresenceID(cityPath)
	}
	if err != nil {
		return citypresence.Self{}, err
	}
	host, _ := presenceHostname()
	return citypresence.Self{
		CityID:   id,
		CityName: cityName,
		Host:     host,
		Path:     normalizePathForCompare(cityPath),
		RunID:    runID,
		Since:    time.Now(),
		Version:  version,
	}, nil
}

// presenceCheckTarget is one store of a city a one-shot check reads: its
// scope and the directory its store is opened from.
type presenceCheckTarget struct {
	scope citypresence.Scope
	root  string
}

// cityPresenceCheckTargets lists the stores of the city a one-shot check
// reads: its city store, then each rig that has a directory. A rig whose
// directory is the city's shares the city store, which the city scope covers.
// Two rigs that share a directory are two scopes of one store, which the
// check reads once (collectSharedStoreReport). A suspended scope is not read
// at all: any read of it would start its retired proxy and Dolt. cfg's rig
// paths must already be resolved (resolveRigPaths).
func cityPresenceCheckTargets(cityPath string, cfg *config.City) []presenceCheckTarget {
	suspended := suspendedBeadsScopes(cityPath, cfg)
	var targets []presenceCheckTarget
	if !suspended.Suspended(cityPath) {
		targets = append(targets, presenceCheckTarget{scope: citypresence.CityScope(), root: cityPath})
	}
	if cfg == nil {
		return targets
	}
	cityKey := normalizePathForCompare(cityPath)
	for _, rig := range cfg.Rigs {
		root := strings.TrimSpace(rig.Path)
		if root == "" || normalizePathForCompare(root) == cityKey || suspended.Suspended(root) {
			continue
		}
		targets = append(targets, presenceCheckTarget{scope: citypresence.RigScope(rig.Name), root: root})
	}
	return targets
}

// presenceCheckOpener opens a store a one-shot check reads, and the func
// that closes it.
type presenceCheckOpener func(root string) (citypresence.Lister, func(), error)

// openPresenceCheckStore is the production opener for the stores of the city
// at cityPath; a test seam.
var openPresenceCheckStore = func(cityPath string, cfg *config.City) presenceCheckOpener {
	return func(root string) (citypresence.Lister, func(), error) {
		store, err := openStoreAtForCityWithConfig(root, cityPath, cfg)
		if err != nil {
			return nil, func() {}, err
		}
		return store, func() {
			closeBeadStoreHandle(store) //nolint:errcheck // best-effort close of a read-only handle
		}, nil
	}
}

// sharedStoreReport is what one one-shot check found across a city's stores.
type sharedStoreReport struct {
	// conflicts are the live cities that refuse the command.
	conflicts []citypresence.Finding
	// notices are the findings that only warn: a rig shared under another
	// name, or a live copy of this city.
	notices []citypresence.Finding
	// unchecked are the stores, or records, the check could not read.
	unchecked []uncheckedStore
}

// uncheckedStore is a store a one-shot check could not read, or a record in
// it that it could not decode, and why.
type uncheckedStore struct {
	scope citypresence.Scope
	root  string
	err   error
}

func (u uncheckedStore) String() string {
	return fmt.Sprintf("%s (%s): %v", u.scope.Describe(), u.root, u.err)
}

// presenceCheckStoreTimeout bounds one store's open and read in a one-shot
// check. A store that has not answered by then is reported as unchecked and
// the command goes on: a hung store must not hold a city start. The read it
// abandons finishes, or times out, on its own.
var presenceCheckStoreTimeout = 20 * time.Second

// readPresenceForCheck opens root's store and reads its presence records,
// within presenceCheckStoreTimeout.
func readPresenceForCheck(open presenceCheckOpener, root string) (citypresence.Snapshot, error) {
	type result struct {
		snap citypresence.Snapshot
		err  error
	}
	done := make(chan result, 1)
	go func() {
		store, closeStore, err := open(root)
		if err != nil {
			done <- result{err: fmt.Errorf("opening its bead store: %w", err)}
			return
		}
		snap, err := citypresence.Read(store)
		closeStore()
		done <- result{snap: snap, err: err}
	}()
	timer := time.NewTimer(presenceCheckStoreTimeout)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.snap, r.err
	case <-timer.C:
		return citypresence.Snapshot{}, fmt.Errorf("its bead store did not answer within %s", presenceCheckStoreTimeout)
	}
}

// collectSharedStoreReport reads every target's presence records, once per
// store directory, and sorts what it finds. A store that cannot be opened or
// read in time, and a labeled bead that holds no record, is reported as
// unchecked and never refuses.
func collectSharedStoreReport(self citypresence.Self, targets []presenceCheckTarget, open presenceCheckOpener, now time.Time) sharedStoreReport {
	var r sharedStoreReport
	var roots []string
	byRoot := map[string][]presenceCheckTarget{}
	for _, t := range targets {
		key := normalizePathForCompare(t.root)
		if _, seen := byRoot[key]; !seen {
			roots = append(roots, key)
		}
		byRoot[key] = append(byRoot[key], t)
	}
	for _, key := range roots {
		group := byRoot[key]
		snap, err := readPresenceForCheck(open, group[0].root)
		if err != nil {
			for _, t := range group {
				r.unchecked = append(r.unchecked, uncheckedStore{scope: t.scope, root: t.root, err: err})
			}
			continue
		}
		for _, m := range snap.Malformed {
			r.unchecked = append(r.unchecked, uncheckedStore{scope: group[0].scope, root: group[0].root, err: fmt.Errorf("presence record %s is unreadable: %w", m.BeadID, m.Err)})
		}
		for _, t := range group {
			for _, f := range citypresence.Evaluate(self, t.scope, snap.Records, now) {
				if f.Kind == citypresence.Conflict {
					r.conflicts = append(r.conflicts, f)
				} else {
					r.notices = append(r.notices, f)
				}
			}
		}
	}
	return r
}

// sharedStoreRemedy is the fix a conflict asks for: a city store needs a
// store of its own, a rig needs another name or another store.
func sharedStoreRemedy(f citypresence.Finding) string {
	switch {
	case f.Scope.IsCity() && f.Other.Scope.IsCity():
		return "each city needs a city store of its own: attach one of the two cities to a bead store (a Beads Cloud project or Dolt database) no other city uses"
	case f.Scope.IsCity():
		return fmt.Sprintf("this store is this city's city store: attach the other city's rig %s to a bead store no other city uses", f.Other.Scope.Rig())
	case f.Other.Scope.IsCity():
		return fmt.Sprintf("this store is the other city's city store: attach rig %s to a bead store no other city uses", f.Scope.Rig())
	default:
		return fmt.Sprintf("rename rig %s in one of the two cities, or attach it to a bead store no other city uses", f.Scope.Rig())
	}
}

// describeSharedStoreFinding is one finding as a report line: the scope of
// this city whose store holds the record, then the record.
func describeSharedStoreFinding(f citypresence.Finding, now time.Time) string {
	return fmt.Sprintf("%s: %s", f.Scope.Describe(), f.Describe(now))
}

// sharedStoreNoticeText is the warning for a finding that does not refuse.
func sharedStoreNoticeText(f citypresence.Finding, now time.Time) string {
	switch f.Kind {
	case citypresence.Copy:
		return fmt.Sprintf("%s. If a copy of this city's directory (its .gc included) runs there, the two copies take each other's work: remove .gc/city-id in the copy to give it its own identity, and attach it to a bead store of its own. If this city moved there after a crash, the record expires at the time shown", describeSharedStoreFinding(f, now))
	default:
		return fmt.Sprintf("%s. Different rig names keep rig-scoped work apart, but both cities' city-scoped agents read this store, so work routed to a city-scoped agent can be taken by either city", describeSharedStoreFinding(f, now))
	}
}

// sharedStoreAction is what a one-shot check guards, as its messages name it.
type sharedStoreAction struct {
	// refuse is false for a command that only warns (gc init).
	refuse bool
	// override is the refusal's closing sentence: how to go ahead anyway.
	override string
	// overridden is the warning that follows a conflict the override let
	// through.
	overridden string
}

var (
	// sharedStoreStart is gc start's, and the supervisor's, city start.
	sharedStoreStart = sharedStoreAction{
		refuse:     true,
		override:   "A supervised city is retried, so it starts once the other city stops or its record expires. To start anyway, set " + sharedStoreGuardEnv + "=warn (in the supervisor's environment for a supervised city): both cities then take each other's work.",
		overridden: sharedStoreGuardEnv + "=warn lets the city start anyway",
	}
	// sharedStoreRigAdd is gc rig add's attach of a rig store.
	sharedStoreRigAdd = sharedStoreAction{
		refuse:     true,
		override:   "To add the rig anyway, run gc rig add with " + sharedStoreGuardEnv + "=warn: both cities then take each other's work.",
		overridden: sharedStoreGuardEnv + "=warn lets the rig be added anyway",
	}
	// sharedStoreRigCreate is the API's rig create, which the controller runs.
	sharedStoreRigCreate = sharedStoreAction{
		refuse:     true,
		override:   "To create the rig anyway, set " + sharedStoreGuardEnv + "=warn in the supervisor's environment: both cities then take each other's work.",
		overridden: sharedStoreGuardEnv + "=warn lets the rig be created anyway",
	}
	// sharedStoreInit is gc init's attach of its city store: it only warns,
	// since the supervisor's start of the new city refuses.
	sharedStoreInit = sharedStoreAction{overridden: "gc start refuses this city while it lasts"}
)

// sharedStoreRefusalText explains a refusal: which live cities use which
// store, what each conflict needs, and the ways out. withOverride adds how to
// go ahead anyway; a conflict the override already let through leaves it out.
func sharedStoreRefusalText(cityName string, conflicts []citypresence.Finding, now time.Time, action sharedStoreAction, withOverride bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "another live city uses a bead store of city %q, and two cities on one store adopt each other's sessions and claim each other's work:", cityName)
	for _, f := range conflicts {
		fmt.Fprintf(&b, "\n  %s\n    fix: %s", describeSharedStoreFinding(f, now), sharedStoreRemedy(f))
	}
	b.WriteString("\nOr stop the other city (gc stop in its directory); a city that is no longer running stops counting when its record expires, at the time shown.")
	if withOverride && action.override != "" {
		b.WriteString(" " + action.override)
	}
	return b.String()
}

// cityPresenceRefusal is the error of a refused command.
type cityPresenceRefusal struct{ text string }

func (e *cityPresenceRefusal) Error() string { return e.text }

// judgeSharedStoreReport turns what a one-shot check found into the warnings
// to print and the refusal, if action refuses and warnOnly (the
// GC_SHARED_STORE_GUARD=warn override) is not set. A conflict it does not
// refuse becomes a warning that says what follows.
func judgeSharedStoreReport(cityName string, r sharedStoreReport, now time.Time, action sharedStoreAction, warnOnly bool) (warnings []string, refusal error) {
	for _, u := range r.unchecked {
		warnings = append(warnings, fmt.Sprintf("could not check whether another city uses %s; continuing without the check", u.String()))
	}
	for _, f := range r.notices {
		warnings = append(warnings, sharedStoreNoticeText(f, now))
	}
	if len(r.conflicts) == 0 {
		return warnings, nil
	}
	refuse := action.refuse && !warnOnly
	text := sharedStoreRefusalText(cityName, r.conflicts, now, action, refuse)
	if refuse {
		return warnings, &cityPresenceRefusal{text: text}
	}
	return append(warnings, text, action.overridden), nil
}

// sharedStoreSelfOrWarning is the city's presence identity for a one-shot
// check, read without minting: only a running controller writes records, and
// it mints the identity when it starts, so a city with no identity yet has no
// record of its own to tell apart (and a dry run writes nothing). On error it
// is the warning that the check could not run.
func sharedStoreSelfOrWarning(cityPath, cityName string) (citypresence.Self, string) {
	self, err := cityPresenceSelf(cityPath, cityName, "", false)
	if err != nil {
		return citypresence.Self{}, fmt.Sprintf("could not check whether another city uses this city's bead stores: %v; continuing without the check", err)
	}
	return self, ""
}

// checkSharedBeadStores is the start-time shared bead store check of the city
// at cityPath, for gc start and the supervisor: it reads every store the city
// uses and returns a refusal when another live city conflicts. Everything
// else it finds is printed to stderr under prefix. A check that cannot run
// warns and returns nil. cfg's rig paths must already be resolved
// (resolveRigPaths).
func checkSharedBeadStores(cityPath, cityName string, cfg *config.City, stderr io.Writer, prefix string) error {
	return checkSharedBeadStoreTargets(cityPath, cityName, cfg, cityPresenceCheckTargets(cityPath, cfg), sharedStoreStart, stderr, prefix)
}

// warnSharedCityStore is gc init's check of the city store it just attached:
// it only warns, since the start the supervisor runs next refuses.
func warnSharedCityStore(cityPath, cityName string, cfg *config.City, stderr io.Writer, prefix string) {
	targets := []presenceCheckTarget{{scope: citypresence.CityScope(), root: cityPath}}
	_ = checkSharedBeadStoreTargets(cityPath, cityName, cfg, targets, sharedStoreInit, stderr, prefix) //nolint:errcheck // a warn-only action never refuses
}

// checkSharedBeadStoreTargets reads the presence records in targets' stores,
// prints the warnings under prefix and returns the refusal, if any.
func checkSharedBeadStoreTargets(cityPath, cityName string, cfg *config.City, targets []presenceCheckTarget, action sharedStoreAction, stderr io.Writer, prefix string) error {
	self, warning := sharedStoreSelfOrWarning(cityPath, cityName)
	if warning != "" {
		fmt.Fprintf(stderr, "%s: warning: %s\n", prefix, warning) //nolint:errcheck // best-effort stderr
		return nil
	}
	warnOnly := action.refuse && sharedStoreGuardWarnOnly(stderr, prefix)
	now := time.Now()
	report := collectSharedStoreReport(self, targets, openPresenceCheckStore(cityPath, cfg), now)
	warnings, refusal := judgeSharedStoreReport(cityName, report, now, action, warnOnly)
	for _, w := range warnings {
		fmt.Fprintf(stderr, "%s: warning: %s\n", prefix, w) //nolint:errcheck // best-effort stderr
	}
	return refusal
}

// checkSharedRigStore is the rig add check of the store gc rig add, or the
// API's rig create (action names which), just initialized or attached for rig
// rigName at rigPath (rig.Deps.CheckSharedStore). It refuses while another
// live city uses that store as the same rig, or as its city store; on a
// running city the rig's agents start working the store as soon as the add
// commits, before any start-time check could run. The warnings come back as
// provisioning warning steps; prefix names the command in the override
// notice.
func checkSharedRigStore(cityPath, cityName string, cfg *config.City, rigName, rigPath string, action sharedStoreAction, stderr io.Writer, prefix string) ([]string, error) {
	self, warning := sharedStoreSelfOrWarning(cityPath, cityName)
	if warning != "" {
		return []string{"warning: " + warning}, nil
	}
	warnOnly := sharedStoreGuardWarnOnly(stderr, prefix)
	now := time.Now()
	targets := []presenceCheckTarget{{scope: citypresence.RigScope(rigName), root: rigPath}}
	report := collectSharedStoreReport(self, targets, openPresenceCheckStore(cityPath, cfg), now)
	warnings, refusal := judgeSharedStoreReport(cityName, report, now, action, warnOnly)
	for i := range warnings {
		warnings[i] = "warning: " + warnings[i]
	}
	return warnings, refusal
}

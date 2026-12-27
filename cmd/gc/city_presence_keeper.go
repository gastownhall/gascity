package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citypresence"
)

// cityPresenceRefreshInterval is how often a running controller rewrites its
// presence records and re-reads the others; a variable so tests can drive
// the loop.
var cityPresenceRefreshInterval = citypresence.DefaultRefreshInterval

// cityPresenceRemindInterval is how often a finding that stays is logged
// again, so a conflict cannot scroll out of the log once and be forgotten.
const cityPresenceRemindInterval = 30 * time.Minute

// cityPresenceStopWait bounds how long run()'s exit waits for a pass in
// flight. A pass stops between stores once its context ends, so the wait is
// at most one store call; the bound keeps a slow store from eating the
// shutdown budget the session stop needs. A pass still running after it
// finishes on its own, and the records it wrote expire.
var cityPresenceStopWait = time.Second

// cityPresenceParallelism bounds how many stores one pass reads and writes at
// once, so one slow store does not hold the others' refresh past their expiry.
const cityPresenceParallelism = 4

// cityPresenceRetireWait bounds how long the stop waits for its retires. They
// run at once, one per store, and a retire still running when the wait ends
// is abandoned: that record stops counting when it expires, as after a forced
// shutdown. Presence never eats the session stop's budget.
var cityPresenceRetireWait = time.Second

// presenceTarget is one store a running city publishes its presence into.
type presenceTarget struct {
	scope citypresence.Scope
	store citypresence.Store
}

// publishedPresence is the record a keeper last wrote into a store, kept so
// the next pass can rewrite it even when the store's listing misses it, and
// so the stop can retire it.
type publishedPresence struct {
	store citypresence.Store
	rec   citypresence.Record
}

// loggedPresenceFinding is a finding as last logged, and when.
type loggedPresenceFinding struct {
	finding citypresence.Finding
	at      time.Time
}

// cityPresenceKeeper keeps a running city's presence records in its bead
// stores: one pass publishes them (creating them the first time), rewrites
// them with a fresh expiry, and reads the other cities' records, logging a
// loud warning when another live city appears on one of the city's stores,
// again every cityPresenceRemindInterval while it stays, and once when it
// goes. retire marks the records stopped when the city stops.
//
// It never refuses or changes anything the controller does: the start-time
// check (checkSharedBeadStores) is what refuses. A store it cannot read or
// write is logged once per distinct error and skipped; the city goes on.
type cityPresenceKeeper struct {
	self    citypresence.Self
	targets func() []presenceTarget
	now     func() time.Time
	ttl     time.Duration
	remind  time.Duration
	stderr  io.Writer
	prefix  string

	// passMu is held for a whole pass. retire only tries it, so a stop never
	// waits on a slow store, and a pass checks retired before each write.
	passMu    sync.Mutex
	mu        sync.Mutex
	published map[string]publishedPresence
	logged    map[string]loggedPresenceFinding
	failing   map[string]string
	retired   bool
}

func newCityPresenceKeeper(self citypresence.Self, targets func() []presenceTarget, now func() time.Time, stderr io.Writer, prefix string) *cityPresenceKeeper {
	return &cityPresenceKeeper{
		self:      self,
		targets:   targets,
		now:       now,
		ttl:       citypresence.DefaultTTL,
		remind:    cityPresenceRemindInterval,
		stderr:    stderr,
		prefix:    prefix,
		published: map[string]publishedPresence{},
		logged:    map[string]loggedPresenceFinding{},
		failing:   map[string]string{},
	}
}

// presenceFindingKey names a finding across passes: which of this city's
// scopes, which other city, which kind.
func presenceFindingKey(f citypresence.Finding) string {
	return f.Scope.String() + "|" + f.Other.CityID + "|" + f.Other.Scope.String() + "|" + f.Kind.String()
}

// isRetired reports whether the stop has marked the records stopped.
func (k *cityPresenceKeeper) isRetired() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.retired
}

// presenceTargetResult is what one pass found in one store.
type presenceTargetResult struct {
	read     bool
	findings []citypresence.Finding
}

// pass publishes this city's record into every target and logs what the
// other records say. It stops between stores, and before each write, once
// ctx ends or the stop has retired the records, so it never outlasts the
// runtime by more than one store call and never revives a retired record.
func (k *cityPresenceKeeper) pass(ctx context.Context) {
	k.passMu.Lock()
	defer k.passMu.Unlock()
	if ctx.Err() != nil || k.isRetired() {
		return
	}
	now := k.now()
	targets := k.targets()
	results := make([]presenceTargetResult, len(targets))
	sem := make(chan struct{}, cityPresenceParallelism)
	var wg sync.WaitGroup
	for i := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = k.passTarget(ctx, targets[i], now)
		}(i)
	}
	wg.Wait()
	if ctx.Err() != nil || k.isRetired() {
		return
	}
	current := map[string]citypresence.Finding{}
	readScopes := map[string]bool{}
	for i, r := range results {
		if !r.read {
			continue
		}
		readScopes[targets[i].scope.String()] = true
		for _, f := range r.findings {
			current[presenceFindingKey(f)] = f
		}
	}
	k.logFindings(current, readScopes, now)
}

// passTarget reads one store's records, judges them and rewrites this city's.
func (k *cityPresenceKeeper) passTarget(ctx context.Context, t presenceTarget, now time.Time) presenceTargetResult {
	if ctx.Err() != nil {
		return presenceTargetResult{}
	}
	key := t.scope.String()
	snap, err := citypresence.Read(t.store)
	if err != nil {
		k.noteFailure(key, fmt.Sprintf("%s: %v", t.scope.Describe(), err))
		return presenceTargetResult{}
	}
	for _, m := range snap.Malformed {
		k.noteFailure(key+"#"+m.BeadID, fmt.Sprintf("%s: presence record %s is unreadable: %v", t.scope.Describe(), m.BeadID, m.Err))
	}
	result := presenceTargetResult{read: true, findings: citypresence.Evaluate(k.self, t.scope, snap.Records, now)}
	if ctx.Err() != nil || k.isRetired() {
		return result
	}
	k.mu.Lock()
	prevID := k.published[key].rec.BeadID
	k.mu.Unlock()
	rec, err := citypresence.Publish(t.store, snap, k.self, t.scope, now, k.ttl, prevID)
	if err != nil {
		k.noteFailure(key, fmt.Sprintf("%s: %v", t.scope.Describe(), err))
		return result
	}
	k.mu.Lock()
	k.published[key] = publishedPresence{store: t.store, rec: rec}
	k.mu.Unlock()
	k.clearFailure(key)
	return result
}

// noteFailure logs a store the keeper could not read or write, once per
// distinct error, so a store that stays down does not repeat every pass.
func (k *cityPresenceKeeper) noteFailure(key, msg string) {
	k.mu.Lock()
	repeat := k.failing[key] == msg
	k.failing[key] = msg
	k.mu.Unlock()
	if !repeat {
		fmt.Fprintf(k.stderr, "%s: warning: city presence record: %s; another city using this store would go unnoticed until it is fixed\n", k.prefix, msg) //nolint:errcheck // best-effort stderr
	}
}

func (k *cityPresenceKeeper) clearFailure(key string) {
	k.mu.Lock()
	delete(k.failing, key)
	k.mu.Unlock()
}

// logFindings logs each new finding and each one due a reminder, then each
// logged finding that is gone from a store the pass read. A finding of a
// store the pass could not read is kept as it was.
func (k *cityPresenceKeeper) logFindings(current map[string]citypresence.Finding, readScopes map[string]bool, now time.Time) {
	keys := make([]string, 0, len(current))
	for key := range current {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, key := range keys {
		f := current[key]
		prev, seen := k.logged[key]
		if seen && now.Sub(prev.at) < k.remind {
			continue
		}
		k.logged[key] = loggedPresenceFinding{finding: f, at: now}
		if f.Kind == citypresence.Conflict {
			fmt.Fprintf(k.stderr, "%s: WARNING: another live city uses a bead store of this city: %s. Two cities on one store adopt each other's sessions and claim each other's work; fix: %s, or stop one of the two cities\n", //nolint:errcheck // best-effort stderr
				k.prefix, describeSharedStoreFinding(f, now), sharedStoreRemedy(f))
			continue
		}
		fmt.Fprintf(k.stderr, "%s: warning: %s\n", k.prefix, sharedStoreNoticeText(f, now)) //nolint:errcheck // best-effort stderr
	}
	gone := make([]string, 0)
	for key, l := range k.logged {
		if _, still := current[key]; still || !readScopes[l.finding.Scope.String()] {
			continue
		}
		gone = append(gone, key)
	}
	sort.Strings(gone)
	for _, key := range gone {
		f := k.logged[key].finding
		delete(k.logged, key)
		fmt.Fprintf(k.stderr, "%s: city %q no longer uses %s: its record expired or it stopped\n", k.prefix, f.Other.CityName, presenceScopeStore(f.Scope)) //nolint:errcheck // best-effort stderr
	}
}

// presenceScopeStore names the store of one of this city's scopes.
func presenceScopeStore(s citypresence.Scope) string {
	if s.IsCity() {
		return "this city's city store"
	}
	return fmt.Sprintf("rig %s's store", s.Rig())
}

// retire marks the records the keeper published stopped, once, so another
// city can start on those stores at once. It never waits on a slow store and
// never wakes a cold one: allowed false (a quiescent or suspended city)
// retires nothing, a record in a store that is no longer a target (a
// suspended rig) or that is already past its expiry is left alone, a pass
// still in flight (a slow store) leaves every record to expire on its own,
// and the retires run at once, abandoned after cityPresenceRetireWait.
func (k *cityPresenceKeeper) retire(allowed bool) {
	k.mu.Lock()
	if k.retired {
		k.mu.Unlock()
		return
	}
	k.retired = true
	k.mu.Unlock()
	if !allowed {
		return
	}
	if !k.passMu.TryLock() {
		fmt.Fprintf(k.stderr, "%s: a city presence pass was still running at stop; this city's records stop counting when they expire\n", k.prefix) //nolint:errcheck // best-effort stderr
		return
	}
	defer k.passMu.Unlock()
	live := map[string]bool{}
	for _, t := range k.targets() {
		live[t.scope.String()] = true
	}
	k.mu.Lock()
	pubs := make([]publishedPresence, 0, len(k.published))
	for key, p := range k.published {
		if live[key] {
			pubs = append(pubs, p)
		}
	}
	k.mu.Unlock()
	now := k.now()
	type retired struct {
		rec citypresence.Record
		err error
	}
	// Buffered for every retire, so one abandoned at the deadline still
	// finishes without blocking, and nothing it says reaches stderr after
	// retire has returned.
	done := make(chan retired, len(pubs))
	pending := 0
	for _, p := range pubs {
		if !p.rec.Live(now) {
			continue
		}
		pending++
		go func(p publishedPresence) {
			done <- retired{rec: p.rec, err: citypresence.Retire(p.store, p.rec, now)}
		}(p)
	}
	timer := time.NewTimer(cityPresenceRetireWait)
	defer timer.Stop()
	for ; pending > 0; pending-- {
		select {
		case r := <-done:
			if r.err != nil {
				fmt.Fprintf(k.stderr, "%s: warning: %v; the record stops counting at %s\n", k.prefix, r.err, r.rec.ExpiresAt.UTC().Format(time.RFC3339)) //nolint:errcheck // best-effort stderr
			}
		case <-timer.C:
			fmt.Fprintf(k.stderr, "%s: %d city presence record(s) were not retired within %s of the stop; they stop counting when they expire\n", k.prefix, pending, cityPresenceRetireWait) //nolint:errcheck // best-effort stderr
			return
		}
	}
}

// run passes at once and then every interval until ctx ends. allowed gates
// each pass, so a quiescent city keeps its stores cold, and guard wraps it
// (store-work accounting, panic recovery).
func (k *cityPresenceKeeper) run(ctx context.Context, interval time.Duration, allowed func() bool, guard func(func())) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if allowed() {
			guard(func() { k.pass(ctx) })
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// newPresenceRunID names one controller run in the records it writes, which
// is how a pass tells this run's own record from a copy's.
func newPresenceRunID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("minting a controller run id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// presenceTargets is the stores this runtime publishes into: its city work
// store, then every rig's that is not suspended, read fresh each pass so a
// rig added or resumed by a reload is published on the next pass. A rig on
// the city's own store is covered by the city record, and a rig named like
// the city is the city store under the name rigBeadStores also drops.
func (cr *CityRuntime) presenceTargets() []presenceTarget {
	stores := cr.cityStores()
	var out []presenceTarget
	city := stores.Work()
	if !beads.IsNilStore(city) {
		out = append(out, presenceTarget{scope: citypresence.CityScope(), store: city})
	}
	for _, rw := range stores.Rigs() {
		if rw.Name == cr.cityName || beads.IsNilStore(rw.Work) || beads.SameStore(rw.Work, city) || cr.cs.rigSuspended(rw.Name) {
			continue
		}
		out = append(out, presenceTarget{scope: citypresence.RigScope(rw.Name), store: rw.Work})
	}
	return out
}

// startCityPresence starts the runtime's presence keeper and returns the stop
// that cancels it and waits, at most cityPresenceStopWait, for a pass in
// flight; run() defers it, and shutdown retires the records once the city's
// sessions are stopped (retireCityPresence). A city whose identity cannot be
// read runs without presence records, with a warning: the guard fails open.
func (cr *CityRuntime) startCityPresence(ctx context.Context) (stop func()) {
	if cr.cityPath == "" {
		return func() {}
	}
	prefix := fmt.Sprintf("%s: city '%s'", cr.logPrefix, cr.cityName)
	runID, err := newPresenceRunID()
	if err == nil {
		var self citypresence.Self
		if self, err = cityPresenceSelf(cr.cityPath, cr.cityName, runID, true); err == nil {
			k := newCityPresenceKeeper(self, cr.presenceTargets, time.Now, cr.stderr, prefix)
			cr.presence.Store(k)
			ctx, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() {
				defer close(done)
				k.run(ctx, cityPresenceRefreshInterval, cr.presencePassAllowed, cr.guardPresencePass)
			}()
			return func() {
				cancel()
				timer := time.NewTimer(cityPresenceStopWait)
				defer timer.Stop()
				select {
				case <-done:
				case <-timer.C:
				}
			}
		}
	}
	fmt.Fprintf(cr.stderr, "%s: warning: city presence records are off for this run: %v; another city using this city's bead stores goes unnoticed\n", prefix, err) //nolint:errcheck // best-effort stderr
	return func() {}
}

// presencePassAllowed keeps a suspended city's stores cold: a quiescent city,
// or a suspended one before its first tick has said so, gets no pass. Its
// records then expire, and it publishes again once it resumes.
func (cr *CityRuntime) presencePassAllowed() bool {
	if cr.beadsQuiescent.Load() {
		return false
	}
	return !effectiveCitySuspended(cr.serviceConfigSnapshot(), loadSuspensionStateBestEffort(cr.cityPath))
}

// guardPresencePass counts a pass as store work, so a city going quiescent
// waits for it, and turns a panic into a log line: presence is never worth a
// controller.
func (cr *CityRuntime) guardPresencePass(pass func()) {
	if cr.cs != nil {
		defer cr.cs.beginStoreWork()()
	}
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(cr.stderr, "%s: city presence pass panicked: %v\n", cr.logPrefix, r) //nolint:errcheck // best-effort stderr
		}
	}()
	pass()
}

// retireCityPresence marks the runtime's presence records stopped. shutdown
// calls it once the city's sessions are stopped, and never for a shutdown
// that hands its sessions to the next supervisor (which keeps the records
// running under the same identity), that could not list them (they may still
// run), or that was forced (it leaves no time for store writes); those records
// stop counting when they expire.
func (cr *CityRuntime) retireCityPresence() {
	if k := cr.presence.Load(); k != nil {
		k.retire(cr.presencePassAllowed())
	}
}

package main

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citypresence"
	"github.com/gastownhall/gascity/internal/config"
)

// presenceFixture is a city and the stores its scopes open: a MemStore per
// scope directory, or an error for a directory whose store does not open.
type presenceFixture struct {
	city    string
	stores  map[string]*beads.MemStore
	openErr map[string]error
	opened  []string
}

func newPresenceFixture(t *testing.T) *presenceFixture {
	t.Helper()
	return &presenceFixture{city: t.TempDir(), stores: map[string]*beads.MemStore{}, openErr: map[string]error{}}
}

// store returns the MemStore behind root, creating it.
func (f *presenceFixture) store(root string) *beads.MemStore {
	key := normalizePathForCompare(root)
	if s, ok := f.stores[key]; ok {
		return s
	}
	s := beads.NewMemStore()
	f.stores[key] = s
	return s
}

func (f *presenceFixture) opener() presenceCheckOpener {
	return func(root string) (citypresence.Lister, func(), error) {
		f.opened = append(f.opened, root)
		if err := f.openErr[normalizePathForCompare(root)]; err != nil {
			return nil, func() {}, err
		}
		return f.store(root), func() {}, nil
	}
}

// installOpener points the production check at the fixture's stores.
func (f *presenceFixture) installOpener(t *testing.T) {
	t.Helper()
	prev := openPresenceCheckStore
	t.Cleanup(func() { openPresenceCheckStore = prev })
	openPresenceCheckStore = func(string, *config.City) presenceCheckOpener { return f.opener() }
}

// otherCity publishes a running record of another city into root's store, as
// that city's controller would, seen at seenAt.
func (f *presenceFixture) otherCity(t *testing.T, root string, other citypresence.Self, scope citypresence.Scope, seenAt time.Time) {
	t.Helper()
	store := f.store(root)
	snap, err := citypresence.Read(store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := citypresence.Publish(store, snap, other, scope, seenAt, citypresence.DefaultTTL, ""); err != nil {
		t.Fatal(err)
	}
}

func southCity() citypresence.Self {
	return citypresence.Self{CityID: "2222bbbb2222bbbb2222bbbb2222bbbb", CityName: "south", Host: "south-host", Path: "/srv/south", RunID: "south-run", Version: "1.6.0"}
}

func presenceTestConfig(f *presenceFixture, rigs ...string) *config.City {
	cfg := &config.City{Workspace: config.Workspace{Name: "north"}}
	for _, name := range rigs {
		cfg.Rigs = append(cfg.Rigs, config.Rig{Name: name, Path: filepath.Join(f.city, "rigs", name)})
	}
	return cfg
}

func TestCheckSharedBeadStoresPassesASingleCity(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	cfg := presenceTestConfig(f, "alpha")
	var stderr bytes.Buffer
	if err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start"); err != nil {
		t.Fatalf("a city alone on its stores was refused: %v", err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("a city alone on its stores got output:\n%s", stderr.String())
	}
	if len(f.opened) != 2 {
		t.Fatalf("opened %q, want the city store and rig alpha's", f.opened)
	}
}

// A restarted city reads its own identity back and never finds itself, here
// in a record its previous run left behind on a crash.
func TestCheckSharedBeadStoresNeverFindsTheCityItself(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	cfg := presenceTestConfig(f, "alpha")
	self, err := cityPresenceSelf(f.city, "north", "previous-run", true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	f.otherCity(t, f.city, self, citypresence.CityScope(), now.Add(-time.Minute))
	f.otherCity(t, cfg.Rigs[0].Path, self, citypresence.RigScope("alpha"), now.Add(-time.Minute))
	var stderr bytes.Buffer
	if err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start"); err != nil {
		t.Fatalf("a restarted city was refused over its own records: %v", err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("a restarted city warned about itself:\n%s", stderr.String())
	}
}

func TestCheckSharedBeadStoresRefusesAnotherLiveCityOnTheSameRig(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	t.Setenv(sharedStoreGuardEnv, "")
	cfg := presenceTestConfig(f, "alpha")
	f.otherCity(t, cfg.Rigs[0].Path, southCity(), citypresence.RigScope("alpha"), time.Now().Add(-90*time.Second))
	var stderr bytes.Buffer
	err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start")
	var refusal *cityPresenceRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("checkSharedBeadStores = %v, want a refusal", err)
	}
	for _, want := range []string{
		`city "north"`,
		`rig alpha: city "south" (south-host, /srv/south) uses this store as rig alpha`,
		"last seen 1m30s ago",
		"live until ",
		"rename rig alpha in one of the two cities",
		"gc stop in its directory",
		"GC_SHARED_STORE_GUARD=warn",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal does not say %q:\n%s", want, err)
		}
	}
}

func TestCheckSharedBeadStoresRefusesASharedCityStore(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	cfg := presenceTestConfig(f, "alpha")
	// A different rig name changes nothing: the other city's city store is
	// this city's, so their city-scoped agents and sessions are one.
	f.otherCity(t, f.city, southCity(), citypresence.CityScope(), time.Now().Add(-time.Minute))
	var stderr bytes.Buffer
	err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start")
	if err == nil {
		t.Fatal("a shared city store was not refused")
	}
	if !strings.Contains(err.Error(), "its city store: city \"south\"") || !strings.Contains(err.Error(), "a city store of its own") {
		t.Fatalf("refusal does not name the city store and its fix:\n%s", err)
	}
}

func TestCheckSharedBeadStoresOverrideOnlyWarns(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	t.Setenv(sharedStoreGuardEnv, "warn")
	cfg := presenceTestConfig(f, "alpha")
	f.otherCity(t, cfg.Rigs[0].Path, southCity(), citypresence.RigScope("alpha"), time.Now())
	var stderr bytes.Buffer
	if err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start"); err != nil {
		t.Fatalf("GC_SHARED_STORE_GUARD=warn still refused: %v", err)
	}
	out := stderr.String()
	if !strings.Contains(out, `gc start: warning: another live city uses a bead store of city "north"`) || !strings.Contains(out, "GC_SHARED_STORE_GUARD=warn lets the city start anyway") {
		t.Fatalf("the override did not warn about the conflict it let through:\n%s", out)
	}
}

func TestCheckSharedBeadStoresUnrecognizedOverrideRefuses(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	t.Setenv(sharedStoreGuardEnv, "WARN")
	cfg := presenceTestConfig(f, "alpha")
	f.otherCity(t, cfg.Rigs[0].Path, southCity(), citypresence.RigScope("alpha"), time.Now())
	var stderr bytes.Buffer
	if err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start"); err == nil {
		t.Fatal("GC_SHARED_STORE_GUARD=WARN disabled the refusal")
	}
	if !strings.Contains(stderr.String(), `GC_SHARED_STORE_GUARD="WARN" is not recognized`) {
		t.Fatalf("the unrecognized value was not named:\n%s", stderr.String())
	}
}

// A rig shared under different names warns and starts.
func TestCheckSharedBeadStoresWarnsOnARigSharedUnderAnotherName(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	cfg := presenceTestConfig(f, "alpha")
	f.otherCity(t, cfg.Rigs[0].Path, southCity(), citypresence.RigScope("beta"), time.Now())
	var stderr bytes.Buffer
	if err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start"); err != nil {
		t.Fatalf("a rig shared under another name was refused: %v", err)
	}
	if !strings.Contains(stderr.String(), `rig alpha: city "south"`) || !strings.Contains(stderr.String(), "city-scoped agent can be taken by either city") {
		t.Fatalf("the shared rig was not warned about:\n%s", stderr.String())
	}
}

// Expired and stopped records are no city.
func TestCheckSharedBeadStoresIgnoresAnExpiredRecord(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	cfg := presenceTestConfig(f, "alpha")
	f.otherCity(t, cfg.Rigs[0].Path, southCity(), citypresence.RigScope("alpha"), time.Now().Add(-citypresence.DefaultTTL-time.Second))
	var stderr bytes.Buffer
	if err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start"); err != nil {
		t.Fatalf("an expired record refused the start: %v", err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("an expired record was reported:\n%s", stderr.String())
	}
}

// A store that cannot be read fails open: a warning, and the start goes on.
func TestCheckSharedBeadStoresFailsOpenOnAStoreError(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	cfg := presenceTestConfig(f, "alpha", "gamma")
	f.openErr[normalizePathForCompare(cfg.Rigs[0].Path)] = errors.New("dolt: connection refused")
	f.otherCity(t, cfg.Rigs[1].Path, southCity(), citypresence.RigScope("gamma"), time.Now())
	var stderr bytes.Buffer
	err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start")
	if err == nil || !strings.Contains(err.Error(), "rig gamma") {
		t.Fatalf("a store error stopped the other stores' check: %v", err)
	}
	if !strings.Contains(stderr.String(), "could not check whether another city uses rig alpha") || !strings.Contains(stderr.String(), "dolt: connection refused") {
		t.Fatalf("the unreadable store was not reported:\n%s", stderr.String())
	}

	f.stores = map[string]*beads.MemStore{} // gamma's conflict gone, alpha still unreadable
	stderr.Reset()
	if err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start"); err != nil {
		t.Fatalf("an unreadable store refused the start: %v", err)
	}
}

// gc init only warns, and says the start will refuse.
func TestCheckSharedBeadStoresWithoutRefusalWarns(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	t.Setenv(sharedStoreGuardEnv, "")
	cfg := presenceTestConfig(f)
	f.otherCity(t, f.city, southCity(), citypresence.CityScope(), time.Now())
	var stderr bytes.Buffer
	warnSharedCityStore(f.city, "north", cfg, &stderr, "gc init")
	if !strings.Contains(stderr.String(), "gc init: warning: another live city") || !strings.Contains(stderr.String(), "gc start refuses this city while it lasts") {
		t.Fatalf("the warn-only check did not warn:\n%s", stderr.String())
	}
}

// A rig on the city's directory is covered by the city scope, a rig sharing
// another rig's directory is a scope of its own (the check reads that store
// once), and a suspended rig is not read at all.
func TestCityPresenceCheckTargets(t *testing.T) {
	city := t.TempDir()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "north"},
		Rigs: []config.Rig{
			{Name: "alpha", Path: filepath.Join(city, "rigs", "alpha")},
			{Name: "hq", Path: city},
			{Name: "twin", Path: filepath.Join(city, "rigs", "alpha")},
			{Name: "cold", Path: filepath.Join(city, "rigs", "cold"), SuspendedOnStart: true},
			{Name: "nopath"},
		},
	}
	got := cityPresenceCheckTargets(city, cfg)
	var scopes []string
	for _, tgt := range got {
		scopes = append(scopes, tgt.scope.String())
	}
	if strings.Join(scopes, ",") != "city,rig:alpha,rig:twin" {
		t.Fatalf("targets = %q, want the city store, rig alpha's and rig twin's", scopes)
	}
}

// Each conflict names the fix that fits it: a city store needs one of its
// own, a rig on another city's city store needs another store, and the same
// rig needs another name or another store.
func TestSharedStoreRemedyNamesTheFixPerScope(t *testing.T) {
	other := func(scope citypresence.Scope) citypresence.Record {
		return citypresence.Record{CityName: "south", Scope: scope}
	}
	for _, tc := range []struct {
		ours, theirs citypresence.Scope
		want         string
	}{
		{citypresence.CityScope(), citypresence.CityScope(), "each city needs a city store of its own"},
		{citypresence.CityScope(), citypresence.RigScope("beta"), "attach the other city's rig beta to a bead store no other city uses"},
		{citypresence.RigScope("alpha"), citypresence.CityScope(), "attach rig alpha to a bead store no other city uses"},
		{citypresence.RigScope("alpha"), citypresence.RigScope("alpha"), "rename rig alpha in one of the two cities"},
	} {
		got := sharedStoreRemedy(citypresence.Finding{Kind: citypresence.Conflict, Scope: tc.ours, Other: other(tc.theirs)})
		if !strings.Contains(got, tc.want) {
			t.Errorf("remedy for ours=%s theirs=%s = %q, want it to say %q", tc.ours, tc.theirs, got, tc.want)
		}
	}
}

// pinPresenceHostname makes the host name a presence record names fixed.
func pinPresenceHostname(t *testing.T, host string) {
	t.Helper()
	prev := presenceHostname
	t.Cleanup(func() { presenceHostname = prev })
	presenceHostname = func() (string, error) { return host, nil }
}

// A record from this host and this directory under another identity, written
// before the start, is this directory's earlier run whose .gc did not survive
// (a container whose city directory is recreated on every start): the
// restart must not refuse itself.
func TestCheckSharedBeadStoresTreatsThisDirectorysLostIdentityAsItself(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	pinPresenceHostname(t, "gc-controller")
	cfg := presenceTestConfig(f)
	earlier := citypresence.Self{CityID: "4444dddd4444dddd4444dddd4444dddd", CityName: "north", Host: "gc-controller", Path: normalizePathForCompare(f.city), RunID: "crashed-run", Version: "1.6.0"}
	f.otherCity(t, f.city, earlier, citypresence.CityScope(), time.Now().Add(-time.Minute))
	var stderr bytes.Buffer
	if err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start"); err != nil {
		t.Fatalf("a restart refused its own directory's earlier record: %v", err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("a restart warned about its own directory's earlier record:\n%s", stderr.String())
	}
}

// A store that does not answer in time is a warning, and the start goes on.
func TestCheckSharedBeadStoresFailsOpenOnAHungStore(t *testing.T) {
	f := newPresenceFixture(t)
	cfg := presenceTestConfig(f)
	prevTimeout := presenceCheckStoreTimeout
	prevOpen := openPresenceCheckStore
	release := make(chan struct{})
	t.Cleanup(func() {
		close(release)
		presenceCheckStoreTimeout = prevTimeout
		openPresenceCheckStore = prevOpen
	})
	presenceCheckStoreTimeout = 50 * time.Millisecond // the timeout under test
	openPresenceCheckStore = func(string, *config.City) presenceCheckOpener {
		return func(string) (citypresence.Lister, func(), error) {
			<-release
			return nil, func() {}, errors.New("released")
		}
	}
	var stderr bytes.Buffer
	if err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start"); err != nil {
		t.Fatalf("a hung store refused the start: %v", err)
	}
	if !strings.Contains(stderr.String(), "did not answer within 50ms") {
		t.Fatalf("the hung store was not reported:\n%s", stderr.String())
	}
}

// Under the override the warning does not tell the operator to set it.
func TestCheckSharedBeadStoresOverrideWarningLeavesTheOverrideOut(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	t.Setenv(sharedStoreGuardEnv, "warn")
	cfg := presenceTestConfig(f, "alpha")
	f.otherCity(t, cfg.Rigs[0].Path, southCity(), citypresence.RigScope("alpha"), time.Now())
	var stderr bytes.Buffer
	if err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stderr.String(), "To start anyway") {
		t.Fatalf("the warning under the override still offers the override:\n%s", stderr.String())
	}
}

// Two rigs on one directory are two scopes of one store: a conflict on the
// second rig's name is a conflict, not a rig shared under another name.
func TestCheckSharedBeadStoresJudgesEveryRigOnASharedDirectory(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	t.Setenv(sharedStoreGuardEnv, "")
	cfg := presenceTestConfig(f, "alpha")
	cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "twin", Path: cfg.Rigs[0].Path})
	f.otherCity(t, cfg.Rigs[0].Path, southCity(), citypresence.RigScope("twin"), time.Now())
	var stderr bytes.Buffer
	err := checkSharedBeadStores(f.city, "north", cfg, &stderr, "gc start")
	if err == nil || !strings.Contains(err.Error(), "rig twin: city \"south\"") {
		t.Fatalf("checkSharedBeadStores = %v, want a refusal for rig twin", err)
	}
	if opened := len(f.opened); opened != 2 {
		t.Fatalf("opened %d stores (%q), want the city store and the shared rig directory once", opened, f.opened)
	}
}

// The API's rig create refuses like gc rig add, naming its own override.
func TestControllerRigCreateRefusesAStoreAnotherLiveCityUses(t *testing.T) {
	f := newPresenceFixture(t)
	f.installOpener(t)
	t.Setenv(sharedStoreGuardEnv, "")
	rigPath := filepath.Join(f.city, "rigs", "alpha")
	f.otherCity(t, rigPath, southCity(), citypresence.RigScope("alpha"), time.Now())
	cs := &controllerState{cityPath: f.city, cityName: "north"}
	deps := cs.rigProvisionDeps(&config.City{}, config.Rig{Name: "alpha", Path: rigPath}, nil)
	if deps.CheckSharedStore == nil {
		t.Fatal("the API rig create has no shared bead store check")
	}
	_, err := deps.CheckSharedStore("alpha", rigPath)
	if err == nil || !strings.Contains(err.Error(), "To create the rig anyway, set GC_SHARED_STORE_GUARD=warn in the supervisor's environment") {
		t.Fatalf("CheckSharedStore = %v, want the rig create refusal", err)
	}
}

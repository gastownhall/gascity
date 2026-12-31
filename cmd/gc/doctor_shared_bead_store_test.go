package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/citypresence"
	"github.com/gastownhall/gascity/internal/doctor"
)

func runSharedBeadStoreCheck(t *testing.T, f *presenceFixture, rigs ...string) *doctor.CheckResult {
	t.Helper()
	cfg := presenceTestConfig(f, rigs...)
	c := newSharedBeadStoreCheck(f.city, "north", cityPresenceCheckTargets(f.city, cfg), f.opener())
	if c.Name() != "shared-bead-store" || c.CanFix() || c.WarmupEligible() {
		t.Fatalf("check identity = %q canFix=%v warmup=%v", c.Name(), c.CanFix(), c.WarmupEligible())
	}
	return c.Run(&doctor.CheckContext{CityPath: f.city})
}

func TestSharedBeadStoreCheckPassesASingleCity(t *testing.T) {
	f := newPresenceFixture(t)
	res := runSharedBeadStoreCheck(t, f, "alpha")
	if res.Status != doctor.StatusOK {
		t.Fatalf("status = %v (%s), want OK", res.Status, res.Message)
	}
}

// doctor reads; it never gives a city its identity.
func TestSharedBeadStoreCheckDoesNotMintAnIdentity(t *testing.T) {
	f := newPresenceFixture(t)
	runSharedBeadStoreCheck(t, f)
	if _, err := os.Stat(cityPresenceIDPath(f.city)); !os.IsNotExist(err) {
		t.Fatalf("doctor wrote %s (stat err = %v)", cityPresenceIDPath(f.city), err)
	}
}

// A running city's own records are the city, not a finding.
func TestSharedBeadStoreCheckSkipsTheCitysOwnRecords(t *testing.T) {
	f := newPresenceFixture(t)
	self, err := cityPresenceSelf(f.city, "north", "running", true)
	if err != nil {
		t.Fatal(err)
	}
	f.otherCity(t, f.city, self, citypresence.CityScope(), time.Now())
	if res := runSharedBeadStoreCheck(t, f); res.Status != doctor.StatusOK {
		t.Fatalf("status = %v (%s %q), want OK for the city's own record", res.Status, res.Message, res.Details)
	}
}

func TestSharedBeadStoreCheckReportsAConflictAsAnError(t *testing.T) {
	f := newPresenceFixture(t)
	cfg := presenceTestConfig(f, "alpha")
	f.otherCity(t, cfg.Rigs[0].Path, southCity(), citypresence.RigScope("alpha"), time.Now().Add(-time.Minute))
	res := runSharedBeadStoreCheck(t, f, "alpha")
	if res.Status != doctor.StatusError || res.Severity != doctor.SeverityBlocking {
		t.Fatalf("status = %v severity = %v (%s), want a blocking error", res.Status, res.Severity, res.Message)
	}
	details := strings.Join(res.Details, "\n")
	for _, want := range []string{`rig alpha: city "south" (south-host, /srv/south) uses this store as rig alpha`, "last seen 1m0s ago", "rename rig alpha"} {
		if !strings.Contains(details, want) {
			t.Fatalf("details do not say %q:\n%s", want, details)
		}
	}
	if !strings.Contains(res.FixHint, "gc start refuses") {
		t.Fatalf("fix hint %q does not say what the conflict blocks", res.FixHint)
	}
}

func TestSharedBeadStoreCheckWarnsOnARigSharedUnderAnotherName(t *testing.T) {
	f := newPresenceFixture(t)
	cfg := presenceTestConfig(f, "alpha")
	f.otherCity(t, cfg.Rigs[0].Path, southCity(), citypresence.RigScope("beta"), time.Now())
	res := runSharedBeadStoreCheck(t, f, "alpha")
	if res.Status != doctor.StatusWarning {
		t.Fatalf("status = %v (%s), want a warning", res.Status, res.Message)
	}
	if !strings.Contains(strings.Join(res.Details, "\n"), "city-scoped agent can be taken by either city") {
		t.Fatalf("details = %q", res.Details)
	}
}

// A store doctor cannot read is a warning naming it; a store doctor left
// cold on purpose (a stopped city's) is not checked, and says so.
func TestSharedBeadStoreCheckFailsOpen(t *testing.T) {
	f := newPresenceFixture(t)
	cfg := presenceTestConfig(f, "alpha", "gamma")
	f.openErr[normalizePathForCompare(cfg.Rigs[0].Path)] = errors.New("dolt: connection refused")
	res := runSharedBeadStoreCheck(t, f, "alpha", "gamma")
	if res.Status != doctor.StatusWarning || !strings.Contains(strings.Join(res.Details, "\n"), "dolt: connection refused") {
		t.Fatalf("status = %v details = %q, want a warning naming the unreadable store", res.Status, res.Details)
	}

	f.openErr[normalizePathForCompare(cfg.Rigs[0].Path)] = errDoctorStoreNotRunning
	res = runSharedBeadStoreCheck(t, f, "alpha", "gamma")
	if res.Status != doctor.StatusOK {
		t.Fatalf("status = %v (%s %q), want OK for a store doctor leaves cold", res.Status, res.Message, res.Details)
	}
	if !strings.Contains(strings.Join(res.Details, "\n"), "rig alpha: not checked") {
		t.Fatalf("details = %q, want the cold store listed as not checked", res.Details)
	}
}

// When doctor left every store cold it says the check did not run, rather
// than that no other city uses them.
func TestSharedBeadStoreCheckSaysWhenNothingWasChecked(t *testing.T) {
	f := newPresenceFixture(t)
	cfg := presenceTestConfig(f, "alpha")
	f.openErr[normalizePathForCompare(f.city)] = errDoctorStoreNotRunning
	f.openErr[normalizePathForCompare(cfg.Rigs[0].Path)] = errDoctorStoreNotRunning
	res := runSharedBeadStoreCheck(t, f, "alpha")
	if res.Status != doctor.StatusOK || !strings.Contains(res.Message, "not checked") {
		t.Fatalf("status = %v message = %q, want OK saying nothing was checked", res.Status, res.Message)
	}
}

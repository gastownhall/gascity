package main

import (
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

// TestStorageBindingIntegrityReportsACorruptBinding is #9231's AC-5: on a
// stopped split city — no work-store proxy running, and none started — the
// ungated doctor check reads the binding's pages directly and reports a
// blocking error naming the database and the snapshot restore, the same
// sentence the boot gate refuses with. The check opens the binding file
// read-only and touches no store and no server, which is what lets doctor
// say something at all on a city whose every other store check stands in as
// "not checked: store not running".
func TestStorageBindingIntegrityReportsACorruptBinding(t *testing.T) {
	request, target := corruptConvergedBinding(t)

	r := newStorageBindingIntegrityCheck(request.Cfg, request.CityPath).Run(&doctor.CheckContext{CityPath: request.CityPath})
	if r.Status != doctor.StatusError {
		t.Fatalf("a corrupt binding reported %v: %+v", r.Status, r)
	}
	if r.Severity != doctor.SeverityBlocking {
		t.Fatalf("a corrupt binding is %v; want blocking", r.Severity)
	}
	for _, want := range []string{target.Database, "gc storage snapshot restore", "--binding --fleet-stopped"} {
		if !strings.Contains(r.Message, want) {
			t.Errorf("the blocking error does not name %q: %s", want, r.Message)
		}
	}
}

// TestStorageBindingIntegrityPassesAHealthyBinding is #9231's AC-6: a healthy
// binding passes on a stopped or running city alike, and the passing line
// names the database it checked, so a green doctor run is a statement about a
// file, not about nothing.
func TestStorageBindingIntegrityPassesAHealthyBinding(t *testing.T) {
	request, target := convergedSplitCity(t)

	r := newStorageBindingIntegrityCheck(request.Cfg, request.CityPath).Run(&doctor.CheckContext{CityPath: request.CityPath})
	if r.Status != doctor.StatusOK {
		t.Fatalf("a healthy binding reported %v: %+v", r.Status, r)
	}
	if !strings.Contains(r.Message, target.Database) {
		t.Errorf("the passing line does not name the database it checked: %s", r.Message)
	}
	if !strings.Contains(r.Message, "quick_check") {
		t.Errorf("the passing line does not say what it ran: %s", r.Message)
	}
}

// TestStorageBindingIntegrityStaysQuietWhereItDoesNotApply walks the legs
// that must never alarm: a city with no split at all, and a split city whose
// binding database has not been created yet (the state an unconverged city is
// in — the boot gate has its own refusal for that, and creating the file here
// would answer the check's own question).
func TestStorageBindingIntegrityStaysQuietWhereItDoesNotApply(t *testing.T) {
	// No split: every class on the work binding.
	cityPath := t.TempDir()
	res := newStorageBindingIntegrityCheck(&config.City{}, cityPath).Run(&doctor.CheckContext{CityPath: cityPath})
	if res.Status != doctor.StatusOK || !strings.Contains(res.Message, "not applicable") {
		t.Fatalf("an unsplit city reported %+v; want OK not applicable", res)
	}

	// A split city with no binding database yet.
	split, _, _ := preflightReadyCity(t, 0)
	res = newStorageBindingIntegrityCheck(split.Cfg, split.CityPath).Run(&doctor.CheckContext{CityPath: split.CityPath})
	if res.Status != doctor.StatusOK || !strings.Contains(res.Message, "no binding database yet") {
		t.Fatalf("a bindingless split city reported %+v; want OK naming the absence", res)
	}
}

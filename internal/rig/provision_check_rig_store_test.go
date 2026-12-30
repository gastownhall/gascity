package rig

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

var errRigStoreRefused = errors.New("rig store refused")

// TestProvision_CheckRigStoreRefusalWritesNothing pins the hosted-city guard's
// seam: CheckRigStore runs before the rig directory is created, before any
// store init and before city.toml is written, so a refusal leaves the city
// and the rig path exactly as they were.
func TestProvision_CheckRigStoreRefusalWritesNothing(t *testing.T) {
	deps := beforeMkdirDeps(t)
	rigPath := filepath.Join(t.TempDir(), "rig")

	var gotPath string
	deps.CheckRigStore = func(p string, _ bool) error {
		gotPath = p
		return errRigStoreRefused
	}
	initCalls := 0
	deps.InitStore = func(string, string, string) (bool, error) {
		initCalls++
		return false, nil
	}

	_, _, err := Provision(deps, ProvisionRequest{Name: "x", Path: rigPath})
	if !errors.Is(err, errRigStoreRefused) {
		t.Fatalf("Provision err = %v, want the CheckRigStore refusal", err)
	}
	if gotPath != rigPath {
		t.Errorf("CheckRigStore path = %q, want %q", gotPath, rigPath)
	}
	if initCalls != 0 {
		t.Errorf("InitStore ran %d time(s) after a CheckRigStore refusal", initCalls)
	}
	if _, statErr := os.Lstat(rigPath); !os.IsNotExist(statErr) {
		t.Fatalf("rig dir exists after a CheckRigStore refusal (lstat err = %v)", statErr)
	}
	got, err := os.ReadFile(filepath.Join(deps.CityPath, "city.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != originalCityTOML {
		t.Fatalf("city.toml changed after a CheckRigStore refusal:\n%s", got)
	}
}

// TestProvision_CheckRigStorePassingChangesNothing proves a passing hook is
// inert: the add goes ahead as it does without one.
func TestProvision_CheckRigStorePassingChangesNothing(t *testing.T) {
	deps := beforeMkdirDeps(t)
	rigPath := filepath.Join(t.TempDir(), "rig")

	calls := 0
	deps.CheckRigStore = func(string, bool) error { calls++; return nil }

	if _, _, err := Provision(deps, ProvisionRequest{Name: "x", Path: rigPath}); err != nil {
		t.Fatalf("Provision err = %v, want nil", err)
	}
	if calls != 1 {
		t.Errorf("CheckRigStore calls = %d, want 1", calls)
	}
	if fi, err := os.Stat(rigPath); err != nil || !fi.IsDir() {
		t.Fatalf("rig dir not created (stat err = %v)", err)
	}
}

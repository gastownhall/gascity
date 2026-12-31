package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// A city's presence identity is minted once and read back unchanged by every
// later start, which is what keeps a restarted city from finding itself.
func TestCityPresenceIDIsMintedOnceAndStable(t *testing.T) {
	city := t.TempDir()
	if id, ok, err := readCityPresenceID(city); err != nil || ok || id != "" {
		t.Fatalf("readCityPresenceID before any mint = %q, %v, %v; want none", id, ok, err)
	}
	first, err := loadOrMintCityPresenceID(city)
	if err != nil {
		t.Fatalf("loadOrMintCityPresenceID: %v", err)
	}
	if !cityPresenceIDRE.MatchString(first) {
		t.Fatalf("minted id %q is not 32 lowercase hex digits", first)
	}
	again, err := loadOrMintCityPresenceID(city)
	if err != nil {
		t.Fatal(err)
	}
	read, ok, err := readCityPresenceID(city)
	if err != nil || !ok {
		t.Fatalf("readCityPresenceID after mint: %q, %v, %v", read, ok, err)
	}
	if again != first || read != first {
		t.Fatalf("ids = %q, %q, %q; a restart must read the id it minted", first, again, read)
	}
	info, err := os.Stat(cityPresenceIDPath(city))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("id file mode = %v, want 0644", info.Mode().Perm())
	}
}

// Concurrent mints converge on one id: the file is published with a link, so
// no caller holds an id that another replaced.
func TestCityPresenceIDConcurrentMintsConverge(t *testing.T) {
	city := t.TempDir()
	const n = 8
	ids := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ids[i], errs[i] = loadOrMintCityPresenceID(city)
		}(i)
	}
	wg.Wait()
	for i := range ids {
		if errs[i] != nil {
			t.Fatalf("mint %d: %v", i, errs[i])
		}
		if ids[i] != ids[0] {
			t.Fatalf("concurrent mints disagree: %q vs %q", ids[i], ids[0])
		}
	}
}

// A malformed id file is an error that names the file, never a silent new
// identity: a new id would make the city's own live records look foreign.
func TestCityPresenceIDMalformedFileIsAnError(t *testing.T) {
	city := t.TempDir()
	if err := os.MkdirAll(filepath.Join(city, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cityPresenceIDPath(city), []byte("not-an-id\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func() error{
		"read": func() error { _, _, err := readCityPresenceID(city); return err },
		"mint": func() error { _, err := loadOrMintCityPresenceID(city); return err },
	} {
		err := read()
		if err == nil {
			t.Fatalf("%s accepted a malformed id file", name)
		}
		if !strings.Contains(err.Error(), cityPresenceIDPath(city)) {
			t.Fatalf("%s error %q does not name the file", name, err)
		}
	}
	data, err := os.ReadFile(cityPresenceIDPath(city))
	if err != nil || string(data) != "not-an-id\n" {
		t.Fatalf("the malformed file was rewritten: %q, %v", data, err)
	}
}

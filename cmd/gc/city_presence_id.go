package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// cityPresenceIDRE is the only shape mintCityPresenceID writes and the only
// shape readCityPresenceID accepts: 128 random bits in lowercase hex.
var cityPresenceIDRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

// cityPresenceIDPath is where a city keeps the identity its presence records
// carry (internal/citypresence). It sits under .gc/, machine-local state that
// gc init's .gitignore keeps out of git, so a clone of the city's repository on
// another machine mints its own identity, while a restart, an upgrade or a
// move of the directory keeps this one. A copy of the directory that brings
// .gc/ along keeps it too; the presence check reports such a copy when both
// run (citypresence.Copy).
func cityPresenceIDPath(cityPath string) string {
	return filepath.Join(cityPath, ".gc", "city-id")
}

// readCityPresenceID returns the city's presence identity and true, or false
// when the city has none yet. A file that cannot be read, or is not in the
// shape mint writes, is an error that names it: replacing it silently would
// give the city a new identity under which its own live records look like
// another city's.
func readCityPresenceID(cityPath string) (string, bool, error) {
	path := cityPresenceIDPath(cityPath)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("reading city identity %s: %w", path, err)
	}
	id := strings.TrimSpace(string(data))
	if !cityPresenceIDRE.MatchString(id) {
		return "", false, fmt.Errorf("city identity %s is not 32 lowercase hex digits; remove it to mint a new identity", path)
	}
	return id, true, nil
}

// loadOrMintCityPresenceID returns the city's presence identity, minting one
// the first time. Concurrent mints converge on one id: the file is published
// with a hard link, which fails if another mint got there first, and every
// caller then reads the published file.
func loadOrMintCityPresenceID(cityPath string) (string, error) {
	if id, ok, err := readCityPresenceID(cityPath); err != nil || ok {
		return id, err
	}
	if err := mintCityPresenceID(cityPath); err != nil {
		return "", err
	}
	id, ok, err := readCityPresenceID(cityPath)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("city identity %s is missing right after it was written", cityPresenceIDPath(cityPath))
	}
	return id, nil
}

func mintCityPresenceID(cityPath string) error {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Errorf("minting city identity: %w", err)
	}
	path := cityPresenceIDPath(cityPath)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".city-id-*")
	if err != nil {
		return fmt.Errorf("creating temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	_, werr := tmp.WriteString(hex.EncodeToString(raw[:]) + "\n")
	cerr := tmp.Close()
	if werr != nil {
		return fmt.Errorf("writing %s: %w", tmpPath, werr)
	}
	if cerr != nil {
		return fmt.Errorf("closing %s: %w", tmpPath, cerr)
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return fmt.Errorf("chmod %s: %w", tmpPath, err)
	}
	// Link, not rename: a rename would replace an id a concurrent mint just
	// published, leaving two callers holding different ids.
	if err := os.Link(tmpPath, path); err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

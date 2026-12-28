package main

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestNotWindowsSeamsHaveWindowsHalves pins the cmd/gc platform-seam
// convention: a file named <stem>_other.go (or <stem>_other_test.go) whose
// build constraint is exactly "!windows" defines the non-Windows half of a
// seam, and the Windows half lives in <stem>_windows.go (or
// <stem>_windows_test.go). A !windows half without its Windows half leaves
// every caller undefined when cmd/gc is built for Windows, and the Linux
// build and tests cannot see it.
func TestNotWindowsSeamsHaveWindowsHalves(t *testing.T) {
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := gcCallerDir(currentFile)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%q): %v", dir, err)
	}
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		var stem, windowsHalf string
		switch {
		case strings.HasSuffix(name, "_other_test.go"):
			stem = strings.TrimSuffix(name, "_other_test.go")
			windowsHalf = stem + "_windows_test.go"
		case strings.HasSuffix(name, "_other.go"):
			stem = strings.TrimSuffix(name, "_other.go")
			windowsHalf = stem + "_windows.go"
		default:
			continue
		}
		constraint, err := buildConstraintOf(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("reading build constraint of %s: %v", name, err)
		}
		if constraint != "!windows" {
			continue
		}
		checked++
		if _, err := os.Stat(filepath.Join(dir, windowsHalf)); err != nil {
			t.Errorf("%s is the !windows half of a seam but %s is missing: cmd/gc does not compile for GOOS=windows (%v)", name, windowsHalf, err)
		}
	}
	if checked == 0 {
		t.Fatal("found no *_other.go seam constrained to !windows: the convention this test pins has moved")
	}
}

// buildConstraintOf returns the expression of the first //go:build line in
// path, or "" when the file has none.
func buildConstraintOf(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if expr, found := strings.CutPrefix(line, "//go:build "); found {
			return strings.TrimSpace(expr), nil
		}
		if strings.HasPrefix(line, "package ") {
			break
		}
	}
	return "", sc.Err()
}

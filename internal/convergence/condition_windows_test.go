//go:build windows

package convergence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Windows has no execute permission bits, so a check script is runnable by its
// extension.
func TestResolveConditionPathWindowsExtension(t *testing.T) {
	t.Setenv("PATHEXT", ".COM;.EXE;.BAT;.CMD;.VBS;.JS")
	dir := t.TempDir()
	for _, name := range []string{"check.cmd", "check.bat", "check.js", "check.vbs", "check.sh", "check.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("@exit /b 0\r\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// A real program, so the .exe case runs one under the gate environment.
	program, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "hostname.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "check.exe"), program, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"check.cmd", "check.bat", "check.exe"} {
		script, err := ResolveConditionPath(dir, dir, name)
		if err != nil {
			t.Fatalf("ResolveConditionPath(%s): %v", name, err)
		}
		result := RunCondition(context.Background(), script, ConditionEnv{CityPath: dir}, time.Minute, 0)
		if result.Outcome != GatePass {
			t.Errorf("RunCondition(%s) outcome = %q, want %q (stderr %q)", name, result.Outcome, GatePass, result.Stderr)
		}
	}

	for _, name := range []string{"check.js", "check.vbs", "check.sh", "check.txt"} {
		if _, err := ResolveConditionPath(dir, dir, name); !errors.Is(err, ErrConditionNotExecutable) {
			t.Errorf("ResolveConditionPath(%s) error = %v, want ErrConditionNotExecutable", name, err)
		}
	}
}

// A check script calls its tools by name, so the gate PATH must use the
// Windows list separator.
func TestRunConditionFindsToolsByNameWindows(t *testing.T) {
	t.Setenv("PATHEXT", ".COM;.EXE;.BAT;.CMD")
	toolDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(toolDir, "bd.cmd"), []byte("@echo found-bd\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", toolDir)

	dir := t.TempDir()
	script := filepath.Join(dir, "check.cmd")
	if err := os.WriteFile(script, []byte("@echo off\r\ncall bd\r\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	result := RunCondition(context.Background(), script, ConditionEnv{CityPath: dir}, time.Minute, 0)
	if result.Outcome != GatePass || !strings.Contains(result.Stdout, "found-bd") {
		t.Errorf("outcome = %q, stdout = %q, stderr = %q; want pass with found-bd", result.Outcome, result.Stdout, result.Stderr)
	}
}

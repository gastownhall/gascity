//go:build !windows

package main

import (
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
)

// TestDoSlingForceRefusesABeadIDBdWouldNotRead pins that a forced CLI sling,
// which skips the store lookup, never substitutes into a custom sling_query a
// bead ID bd would read as a flag, a path or a revision.
func TestDoSlingForceRefusesABeadIDBdWouldNotRead(t *testing.T) {
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1), SlingQuery: "custom-dispatch {}"}
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}, Agents: []config.Agent{a}}
	for _, id := range []string{"-x", "--x=y", "a/b", "/a", "a@b"} {
		runner := newFakeRunner()
		deps, stdout, stderr := testDeps(cfg, runtime.NewFake(), runner.run)
		opts := testOpts(a, id)
		opts.Force = true

		if code := doSling(opts, deps, nil, stdout, stderr); code == 0 {
			t.Errorf("doSling(%q) = 0, want a refusal; stderr: %s", id, stderr.String())
		}
		if !strings.Contains(stderr.String(), "refusing bead ID") {
			t.Errorf("doSling(%q) stderr = %q, want the bead ID refused", id, stderr.String())
		}
		if len(runner.calls) != 0 {
			t.Errorf("doSling(%q) ran %q", id, runner.calls)
		}
	}
}

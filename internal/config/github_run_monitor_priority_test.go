package config

import (
	"strings"
	"testing"
)

func TestValidateGitHubRunMonitorsChecksPriorityIsP0ToP4(t *testing.T) {
	valid := GitHubRunMonitor{
		Name:           "nightly-red-streak",
		Owner:          "gastownhall",
		Repo:           "gascity",
		WorkflowFile:   "nightly.yml",
		AggregateJob:   "Nightly summary",
		ActivatedAfter: "2026-07-30T00:00:00Z",
		Rig:            "gascity",
		Route:          "gascity/nightly-triage",
	}
	validate := func(priority string) error {
		monitor := valid
		monitor.Priority = priority
		return ValidateGitHubRunMonitors(&City{
			Rigs:   []Rig{{Name: "gascity"}},
			GitHub: GitHubConfig{RunMonitors: []GitHubRunMonitor{monitor}},
		})
	}

	for _, priority := range []string{"high", "P9", "P-1", "7", "P", "P1.5"} {
		t.Run("rejects "+priority, func(t *testing.T) {
			err := validate(priority)
			if err == nil {
				t.Fatalf("ValidateGitHubRunMonitors(priority %q) = nil, want an error", priority)
			}
			if !strings.Contains(err.Error(), "priority") {
				t.Fatalf("ValidateGitHubRunMonitors(priority %q) = %v, want it to name priority", priority, err)
			}
		})
	}
	for _, priority := range []string{"", "P0", "P1", "p2", " P3 ", "P4"} {
		t.Run("accepts "+priority, func(t *testing.T) {
			if err := validate(priority); err != nil {
				t.Fatalf("ValidateGitHubRunMonitors(priority %q) = %v, want nil", priority, err)
			}
		})
	}
}

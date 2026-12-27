package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

func TestDoctorStartupWrapperCodexTranscript(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sibling bool
	}{{"unique", false}, {"shared directory", true}} {
		t.Run(tc.name, func(t *testing.T) {
			city, workDir, searchBase := t.TempDir(), t.TempDir(), t.TempDir()
			path := filepath.Join(searchBase, "sessions", "2026", "12", "27", "rollout-2026-12-27T18-00-00-12345678-1234-1234-1234-123456789abc.jsonl")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			content := fmt.Sprintf("{\"timestamp\":\"2026-12-27T18:00:00Z\",\"type\":\"session_meta\",\"payload\":{\"id\":\"12345678-1234-1234-1234-123456789abc\",\"cwd\":%q}}\n{\"timestamp\":\"2026-12-27T18:00:02Z\",\"type\":\"response_item\",\"payload\":{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"working\"}]}}\n", workDir)
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			store := beads.NewMemStore()
			add := func(name string) {
				t.Helper()
				_, err := store.Create(beads.Bead{Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{"alias": name, "session_name": name, "provider": "custom-wrapper", "session_key": "gc-custom-key", "state": "awake", "work_dir": workDir}})
				if err != nil {
					t.Fatal(err)
				}
			}
			add("worker-1")
			if tc.sibling {
				add("worker-2")
			}
			old := openSessionProviderStore
			t.Cleanup(func() { openSessionProviderStore = old })
			openSessionProviderStore = func(string) (beads.Store, error) { return store, nil }
			for _, key := range []string{"GC_SESSION", "GC_CITY", "GC_CITY_PATH", "GC_CITY_ROOT", "GC_DIR", "GC_RIG", "GC_RIG_ROOT"} {
				t.Setenv(key, "")
			}
			cfg := &config.City{}
			cfg.Daemon.ObservePaths = []string{filepath.Join(searchBase, "sessions")}
			result := doctorStartupNudgeActivityLookup(city, cfg)([]doctor.StartupNudgeObservation{{SessionName: "worker-1", RecordedAt: time.Date(2026, 12, 27, 18, 0, 1, 0, time.UTC)}})["worker-1"]
			if tc.sibling {
				if result.Err == nil || result.Observed {
					t.Fatalf("ambiguous lookup = %+v", result)
				}
				return
			}
			if result.Err != nil || !result.Observed {
				t.Fatalf("unique lookup = %+v", result)
			}
		})
	}
}

func TestDoctorKnownTranscriptProvider(t *testing.T) {
	for _, tc := range []struct {
		provider string
		known    bool
	}{
		{"claude-eco", true}, {"codex", true}, {"gemini", true}, {"custom-wrapper", false},
	} {
		if got := doctorKnownTranscriptProvider(tc.provider); got != tc.known {
			t.Errorf("doctorKnownTranscriptProvider(%q) = %v, want %v", tc.provider, got, tc.known)
		}
	}
}

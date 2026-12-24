package doctor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

func TestDoctorThresholdRigInheritance(t *testing.T) {
	const gib = int64(1024 * 1024 * 1024)
	for _, tc := range []struct {
		name, city, rig string
		bytes           int64
		want            CheckStatus
		limit           string
	}{
		{"city_only", "worktree_rig_warn_size='20GB'\nworktree_rig_error_size='40GB'", "", 15 * gib, StatusOK, "20"},
		{"rig_only", "", "worktree_rig_warn_size='100GB'\nworktree_rig_error_size='200GB'", 60 * gib, StatusOK, "100"},
		{"both", "worktree_rig_warn_size='10GB'\nworktree_rig_error_size='50GB'", "worktree_rig_warn_size='100GB'\nworktree_rig_error_size='200GB'", 60 * gib, StatusOK, "100"},
		{"warn_only", "worktree_rig_error_size='50GB'", "worktree_rig_warn_size='20GB'", 15 * gib, StatusOK, "20"},
		{"error_only", "worktree_rig_warn_size='10GB'", "worktree_rig_error_size='100GB'", 60 * gib, StatusWarning, "10"},
		{"invalid_rig_inherits_city", "worktree_rig_warn_size='20GB'", "worktree_rig_warn_size='bad'", 15 * gib, StatusOK, "20"},
		{"inherited_error_raised_to_rig_warn", "worktree_rig_error_size='50GB'", "worktree_rig_warn_size='100GB'", 100 * gib, StatusError, "100"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "worktrees", "one"), 0o755); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Parse([]byte("[workspace]\nname='thresholds'\n[doctor]\n" + tc.city + "\n[[rigs]]\nname='repo'\nsuspended_on_start=true\n[rigs.doctor]\n" + tc.rig))
			if err != nil {
				t.Fatal(err)
			}
			rig := cfg.Rigs[0]
			rig.Path = root
			check := NewRigWorktreesCheck(rig, cfg.Doctor)
			check.measureDir = func(string) (int64, bool, error) { return tc.bytes, true, nil }
			result := check.Run(&CheckContext{})
			limit := tc.limit + ".0 GB"
			qualifier := limit + " warn threshold"
			switch tc.want {
			case StatusOK:
				qualifier = "under " + limit + " warn"
			case StatusError:
				qualifier = limit + " error threshold"
			}
			if result.Status != tc.want || !strings.Contains(result.Message, qualifier) {
				t.Errorf("effective thresholds: status=%v message=%q, want status=%v and limit=%s", result.Status, result.Message, tc.want, tc.limit)
			}
		})
	}
}

func TestDoctorThresholdDoltDatabaseAndAggregate(t *testing.T) {
	const gib = int64(1024 * 1024 * 1024)
	const runbook = "https://docs.gascity.com/troubleshooting/dolt-bloat-recovery"
	for _, tc := range []struct {
		name, policy, message string
		sizes                 []int64
		want                  CheckStatus
		blocking              int
		totalOnly             bool
	}{
		{"eleven_healthy_databases", "", "hq", []int64{2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2}, StatusWarning, 0, false},
		{"one_database_error", "", "hq", []int64{21}, StatusError, 1, false},
		{"total_error_opt_in", "dolt_database_warn_size='10GB'\ndolt_total_error_size='5GB'", "dolt_total_error_size", []int64{3, 3}, StatusError, 1, true},
		{"both_warns_raised", "dolt_database_warn_size='10GB'\ndolt_total_warn_size='10GB'", "", []int64{3, 3}, StatusOK, 0, false},
		{"database_wins_warning_tie", "", "hq", []int64{3, 1}, StatusWarning, 0, false},
		{"aggregate_error_worse_than_database_warn", "dolt_total_error_size='5GB'", "dolt_total_error_size", []int64{4, 2}, StatusError, 1, false},
		{"database_error_worse_than_aggregate_warn", "", "hq", []int64{21, 1}, StatusError, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := setupManagedDoltCity(t)
			for i, size := range tc.sizes {
				name := "hq"
				if i > 0 {
					name = fmt.Sprintf("store%d", i)
				}
				writeFakeFile(t, filepath.Join(root, ".beads", "dolt", name, ".dolt", "noms", "chunk"), size*gib)
			}
			cfg, err := config.Parse([]byte("[workspace]\nname='thresholds'\n[beads]\nprovider='bd'\n[doctor]\n" + tc.policy))
			if err != nil {
				t.Fatal(err)
			}
			check := NewDoltNomsSizeCheckForConfig(root, false, cfg, nil)
			check.measureDir = sumDirBytes
			d := &Doctor{}
			d.Register(check)
			report := d.RunCollect(&CheckContext{CityPath: root}, false)
			if len(report.Results) != 1 {
				t.Fatalf("results = %v, want the Dolt size check", report.Results)
			}
			result := report.Results[0]
			if result.Status != tc.want || report.BlockingFailed != tc.blocking {
				t.Errorf("status=%v BlockingFailed=%d message=%q; want %v / %d", result.Status, report.BlockingFailed, result.Message, tc.want, tc.blocking)
			}
			if !strings.Contains(result.Message, tc.message) {
				t.Errorf("message = %q, want finding %q", result.Message, tc.message)
			}
			if tc.want == StatusOK {
				return
			}
			primaryKey := "dolt_database_warn_size"
			if strings.HasPrefix(tc.message, "dolt_total_") {
				primaryKey = tc.message
			} else if tc.want == StatusError {
				primaryKey = "dolt_database_error_size"
			}
			if !strings.Contains(result.Message, primaryKey) {
				t.Errorf("primary finding omits its effective threshold key %s: %q", primaryKey, result.Message)
			}
			details := strings.Join(result.Details, "\n")
			if !strings.Contains(details, "dolt_total_warn_size") {
				t.Errorf("details omit aggregate judgment/key: %v", result.Details)
			}
			if !tc.totalOnly && !strings.Contains(result.FixHint, runbook) {
				t.Errorf("database finding must link published runbook: %q", result.FixHint)
			}
			if tc.totalOnly {
				if !strings.Contains(result.FixHint, "dolt_total_") {
					t.Errorf("aggregate finding hint must name total policy: %q", result.FixHint)
				}
			} else if !strings.Contains(details, "hq") || !strings.Contains(details, "dolt_database_") {
				t.Errorf("details omit database judgment/key: %v", result.Details)
			}
			if !tc.totalOnly {
				for i, size := range tc.sizes {
					if i > 0 && size >= 2 && !strings.Contains(details, fmt.Sprintf("store%d", i)) {
						t.Errorf("details omit database store%d at/over its warning: %v", i, result.Details)
					}
				}
			}
		})
	}
}

func TestDoctorThresholdDoltTotalOnlyDoesNotSuggestDatabaseRecovery(t *testing.T) {
	root := setupManagedDoltCity(t)
	for _, name := range []string{"hq", "other"} {
		writeFakeFile(t, filepath.Join(root, ".beads", "dolt", name, ".dolt", "noms", "chunk"), 1536*1024*1024)
	}
	check := newTestDoltNomsSizeCheck(root, false)
	result := check.Run(&CheckContext{})
	if result.Status != StatusWarning || !strings.Contains(result.Message, "aggregate") {
		t.Errorf("total-only result: %+v", result)
	}
	text := strings.ToLower(result.Message + " " + strings.Join(result.Details, " "))
	if !strings.Contains(text, "no database") {
		t.Errorf("total-only finding must explain that no database crosses its limit: %+v", result)
	}
	if !strings.Contains(result.FixHint, "dolt_total_warn_size") || !strings.Contains(result.FixHint, "dolt_total_error_size") {
		t.Errorf("total-only hint must name both total policy keys: %q", result.FixHint)
	}
}

func TestDoctorThresholdDoltConfigFailureUsesDefaults(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"missing", os.ErrNotExist},
		{"broken", fmt.Errorf("decoding city.toml: invalid TOML")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := setupManagedDoltCity(t)
			writeFakeFile(t, filepath.Join(root, ".beads", "dolt", "hq", ".dolt", "noms", "chunk"), 21*1024*1024*1024)
			check := NewDoltNomsSizeCheckForConfig(root, false, nil, tc.err)
			check.measureDir = sumDirBytes
			result := check.Run(&CheckContext{})
			if result.Status != StatusError || !strings.Contains(result.Message, "hq") {
				t.Errorf("config failure did not retain database defaults: %+v", result)
			}
			if !strings.Contains(result.FixHint, "https://docs.gascity.com/troubleshooting/dolt-bloat-recovery") {
				t.Errorf("default database finding lacks published recovery hint: %q", result.FixHint)
			}
		})
	}
}

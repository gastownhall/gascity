package config

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
)

func doctorThresholdWarnings(warnings []string) []string {
	var result []string
	for _, warning := range warnings {
		if strings.Contains(warning, "doctor.") {
			result = append(result, warning)
		}
	}
	return result
}

func TestDoctorThresholdInvalidValuesHaveVisibleFallbacks(t *testing.T) {
	for _, tc := range []struct {
		key, fallback string
	}{
		{"worktree_rig_warn_size", "10"},
		{"worktree_rig_error_size", "50"},
		{"dolt_database_warn_size", "2"},
		{"dolt_database_error_size", "20"},
		{"dolt_total_warn_size", "2"},
		{"dolt_total_error_size", ""},
	} {
		t.Run(tc.key, func(t *testing.T) {
			fs := fsys.NewFake()
			fs.Files["/city/city.toml"] = []byte(fmt.Sprintf("[workspace]\nname = %q\n[doctor]\n%s = %q\n", "thresholds", tc.key, "not-a-size"))
			cfg, prov, err := LoadWithIncludes(fs, "/city/city.toml")
			if err != nil {
				t.Fatalf("invalid doctor setting must fall back without refusing load: %v", err)
			}
			for name, warnings := range map[string][]string{
				"semantic": ValidateSemantics(cfg, "/city/city.toml"),
				"load":     prov.Warnings,
			} {
				got := doctorThresholdWarnings(warnings)
				if len(got) != 1 {
					t.Errorf("%s warnings = %v, want one doctor diagnostic", name, warnings)
					continue
				}
				for _, part := range []string{"city.toml", "doctor." + tc.key, "not-a-size", tc.fallback} {
					if !strings.Contains(got[0], part) {
						t.Errorf("%s diagnostic %q does not contain %q", name, got[0], part)
					}
				}
				lower := strings.ToLower(got[0])
				reason := strings.Contains(lower, "invalid") || strings.Contains(lower, "parse") || strings.Contains(lower, "unrecognized") || strings.Contains(lower, "unsupported")
				effective := strings.Contains(lower, "using") || strings.Contains(lower, "fallback") || strings.Contains(lower, "default") || strings.Contains(lower, "effective") || strings.Contains(lower, "disabled")
				if !reason || !effective {
					t.Errorf("%s diagnostic lacks reason or effective fallback: %q", name, got[0])
				}
				if tc.key == "dolt_total_error_size" && !strings.Contains(lower, "none") && !strings.Contains(lower, "unset") && !strings.Contains(lower, "disabled") && !strings.Contains(lower, "no total error") {
					t.Errorf("%s diagnostic must explain that no aggregate error applies: %q", name, got[0])
				}
			}
		})
	}
}

func TestDoctorThresholdInvertedCityPairsReportOnce(t *testing.T) {
	for _, prefix := range []string{"worktree_rig", "dolt_database", "dolt_total"} {
		t.Run(prefix, func(t *testing.T) {
			body := fmt.Sprintf("[workspace]\nname='thresholds'\n[doctor]\n%s_warn_size='100GB'\n%s_error_size='5GB'\n", prefix, prefix)
			cfg, err := Parse([]byte(body))
			if err != nil {
				t.Fatal(err)
			}
			warnings := doctorThresholdWarnings(ValidateSemantics(cfg, "city.toml"))
			if len(warnings) != 1 {
				t.Fatalf("inverted pair warnings = %v, want one", warnings)
			}
			for _, part := range []string{"city.toml", "doctor." + prefix + "_warn_size", "doctor." + prefix + "_error_size", "100GB", "5GB"} {
				if !strings.Contains(warnings[0], part) {
					t.Errorf("pair diagnostic %q omits %q", warnings[0], part)
				}
			}
		})
	}
}

func TestDoctorThresholdRigWarningsAndInversion(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		parts      []string
	}{
		{"invalid_warn", "worktree_rig_warn_size = 'bad-warn'", []string{"rigs.repo.doctor.worktree_rig_warn_size", "bad-warn", "12"}},
		{"invalid_error", "worktree_rig_error_size = 'bad-error'", []string{"rigs.repo.doctor.worktree_rig_error_size", "bad-error", "50"}},
		{"inherited_error_below_warn", "worktree_rig_warn_size = '100GB'", []string{"rigs.repo.doctor.worktree_rig_warn_size", "doctor.worktree_rig_error_size", "100GB", "50GB"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Parse([]byte("[workspace]\nname='thresholds'\n[doctor]\nworktree_rig_warn_size='12GB'\nworktree_rig_error_size='50GB'\n[[rigs]]\nname='repo'\n[rigs.doctor]\n" + tc.body))
			if err != nil {
				t.Fatal(err)
			}
			warnings := doctorThresholdWarnings(ValidateSemantics(cfg, "root-city.toml"))
			if len(warnings) != 1 {
				t.Fatalf("warnings = %v, want one invalid/inverted-pair diagnostic", warnings)
			}
			for _, part := range append(tc.parts, "root-city.toml") {
				if !strings.Contains(warnings[0], part) {
					t.Errorf("diagnostic %q does not contain %q", warnings[0], part)
				}
			}
		})
	}
}

func TestDoctorThresholdOmittedAndEmptyValuesAreQuiet(t *testing.T) {
	for _, body := range []string{"", "[doctor]\nworktree_rig_warn_size=''\ndolt_total_error_size=''\n"} {
		cfg, err := Parse([]byte("[workspace]\nname='thresholds'\n" + body))
		if err != nil {
			t.Fatal(err)
		}
		if warnings := doctorThresholdWarnings(ValidateSemantics(cfg, "city.toml")); len(warnings) != 0 {
			t.Errorf("omitted/empty thresholds produced diagnostics: %v", warnings)
		}
	}
}

func doctorRigField(t *testing.T, rig any) reflect.Value {
	t.Helper()
	v := reflect.ValueOf(rig)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	field := v.FieldByName("Doctor")
	if !field.IsValid() || field.Kind() != reflect.Pointer || field.IsNil() {
		t.Fatalf("rig doctor table did not survive decoding into %T", rig)
	}
	return field.Elem()
}

func TestDoctorThresholdRigPatchOverlaysAndCopies(t *testing.T) {
	cfg, err := Parse([]byte("[workspace]\nname='thresholds'\n[[rigs]]\nname='repo'\n[rigs.doctor]\nworktree_rig_warn_size='10GB'\nworktree_rig_error_size='50GB'\n[[patches.rigs]]\nname='repo'\n[patches.rigs.doctor]\nworktree_rig_warn_size='15GB'\n"))
	if err != nil {
		t.Fatal(err)
	}
	before := cfg.Rigs[0]
	if err := ApplyPatches(cfg, cfg.Patches); err != nil {
		t.Fatal(err)
	}
	actual := doctorRigField(t, &cfg.Rigs[0])
	if got := actual.FieldByName("WorktreeRigWarnSize").String(); got != "15GB" {
		t.Errorf("patched warn = %q, want 15GB", got)
	}
	if got := actual.FieldByName("WorktreeRigErrorSize").String(); got != "50GB" {
		t.Errorf("partial patch lost inherited error: %q", got)
	}
	doctorRigField(t, &before).FieldByName("WorktreeRigWarnSize").SetString("1GB")
	doctorRigField(t, &cfg.Patches.Rigs[0]).FieldByName("WorktreeRigWarnSize").SetString("2GB")
	if got := actual.FieldByName("WorktreeRigWarnSize").String(); got != "15GB" {
		t.Errorf("mutation of original rig/patch changed effective rig to %q", got)
	}
	for name, marshal := range map[string]func() ([]byte, error){"Marshal": cfg.Marshal, "MarshalForWrite": cfg.MarshalForWrite} {
		data, err := marshal()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		reloaded, err := Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		if got := doctorRigField(t, &reloaded.Rigs[0]); !reflect.DeepEqual(got.Interface(), actual.Interface()) {
			t.Errorf("%s lost rig doctor table in city.toml round-trip: %s", name, data)
		}
	}
}

func TestDoctorThresholdRigPatchHasOptionalWireField(t *testing.T) {
	f, ok := reflect.TypeOf(RigPatch{}).FieldByName("Doctor")
	if !ok {
		t.Fatal("RigPatch must carry the rig doctor table")
	}
	if f.Type.Kind() != reflect.Pointer || f.Tag.Get("json") != "Doctor,omitempty" {
		t.Errorf("Doctor wire field type/tag = %s / %q, want optional pointer tagged Doctor,omitempty", f.Type, f.Tag.Get("json"))
	}
}

func TestDoctorThresholdFragmentRigAndRootOwnership(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte("include=['rigs.toml']\n[workspace]\nname='thresholds'\n[doctor]\nworktree_rig_warn_size='12GB'\n")
	fs.Files["/city/rigs.toml"] = []byte("[doctor]\nworktree_rig_warn_size='1GB'\n[[doctor.check]]\nname='fragment-must-not-activate'\nscript='never-run'\n[[rigs]]\nname='repo'\n[rigs.doctor]\nworktree_rig_warn_size='100GB'\n")
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Doctor.WorktreeRigWarnSize != "12GB" || len(cfg.Doctor.Checks) != 0 {
		t.Errorf("fragment changed root-only doctor policy: %+v", cfg.Doctor)
	}
	if len(cfg.Rigs) != 1 {
		t.Fatalf("rigs = %v, want included repo", cfg.Rigs)
	}
	if got := doctorRigField(t, &cfg.Rigs[0]).FieldByName("WorktreeRigWarnSize").String(); got != "100GB" {
		t.Errorf("included rig doctor warn = %q, want 100GB", got)
	}
}

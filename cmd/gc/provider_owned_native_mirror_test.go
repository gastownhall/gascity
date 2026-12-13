package main

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"go/scanner"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	bdpack "github.com/gastownhall/gascity/examples/bd"
)

// nativeBdMirrorPart identifies a part within its script, so the two scripts
// can have functions with the same name without sharing a pin or marker.
type nativeBdMirrorPart struct {
	script string
	name   string
}

var nativeBdMirrorPins = map[nativeBdMirrorPart]string{
	// Matching script parts.
	{"gc-beads-bd.sh", "die"}:                                         "7547203de779181a99bf7db4ba832e39a511a5e64ec0a2440a9299c9eda011d1",
	{"gc-beads-bd.sh", "trim_space"}:                                  "8f009f68472b45dff4fdf17507bc6930f0ec76f809c10d5a1291f3f285f18682",
	{"gc-beads-bd.sh", "normalize_dolt_mode"}:                         "171204388c24f28a13b016093170217ec4cd23a688770ed5bb995a00a8a74a0b",
	{"gc-beads-bd.sh", "trace_bd_argv"}:                               "b02209acba940544959a308f0d7077cb91f0f9e822c6e6a5a7d7712313a498bd",
	{"gc-beads-bd.sh", "read_metadata_string_field"}:                  "fe90149fc0e7aea108eb5b4f5114feaaaa749948d92f181504fe8d3354b291fd",
	{"gc-beads-bd.sh", "scope_backend_is_dolt"}:                       "ab31b3715e0baf781752af679dd98df2074def93a0b16366bfc46e51bea46455",
	{"gc-beads-bd.sh", "provider_owned_scope_dir"}:                    "76284fc9e333827889572032c34bfb72e9793378d326860876c9f0ccbf2edc9b",
	{"gc-beads-bd.sh", "provider_owned_transport"}:                    "81d251419656fe3b265ceca4043c4fd4d5b7d170494af90bd5ec2e9584412feb",
	{"gc-beads-bd.sh", "provider_owned_retire_local_dolt"}:            "00d6a8c69208ebb278f13c6cb01361e43d12132c57de22248be2b9b082c0b9a8",
	{"gc-beads-bd.sh", "provider_owned_proxy_root"}:                   "d30891f44dbdeb42885adb4b672137c26b9fd7d8b05e0099331290e7b07d6f94",
	{"gc-beads-bd.sh", "provider_owned_scope_shares_city_proxy_root"}: "56592e07ee0200bead1ea8137aba5157f1d11e09529ab937ef18212522a6ae8b",

	// R1 init and dispatch.
	{"gc-beads-bd.sh", "main dispatch"}:                  "ddd8e37dc463a1d287e23eda51091361e8849ac077c9264b708928a4c851cb8c",
	{"gc-beads-bd.sh", "op_provider_owned_init"}:         "37f53711fda703df9f2b75c19f463e2ab80aebf7286e002bbbe29ccebe85ca3d",
	{"gc-beads-bd.sh", "require_proxied_idle_timeout"}:   "1967c10a9c4a3e84160421f359db39554fda82b9e2e34e2f32afc7cd942c3502",
	{"gc-beads-bd.sh", "anchor_fresh_beads_dir"}:         "b59c29f8cdcfaee928a96290581fac932a652bc9f3b6770e5245ed8ee509a153",
	{"gc-beads-bd.sh", "release_fresh_beads_dir_anchor"}: "f4bc352834bccb297405d2727a934062a801b87153153dff1fdae3f56aef4995",
	{"gc-beads-bd.sh", "ensure_beads_dir_permissions"}:   "62b6813ce3aff4faee5bf1a61c6e79ecec180e99e331c429fb6a68f312eeb7db",
	{"gc-beads-bd.sh", "pin_proxied_shared_server_off"}:  "2b42f2d0971975e35f28f0db38d91c05e79da14e23a49a06be2a751a449c10d9",
	{"gc-beads-bd.sh", "ensure_project_identity"}:        "ba3133c2c79a8715c81a7a4e7753b13c1171e03fd2b33d68ecbe87f8f9e16390",
	{"gc-beads-bd.sh", "read_existing_dolt_database"}:    "d322998a0d849bd22a001b053fe49458596551e0a2bfcfd23fcd78c4089faaf1",
	{"gc-beads-bd.sh", "resolve_gc_helper_bin"}:          "9bb68279cfb7e0f259557632d6b4a96084a7438a6f16ba414be044e374ee7142",
	{"gc-beads-bd.sh", "require_executable_gc_bin"}:      "8626f21cd14de9691c4aa3070d4f6e9f5342a555ee10c7693e942d608fa83bd7",

	// R2 config reads and run-bd.
	{"gc-beads-bd.sh", "beads_config_value"}:            "0e3ae0f80b722e8f047f132a4b1d376247d81cdcd22391c3b7b9f53f30888606",
	{"gc-beads-bd.sh", "scope_is_proxied"}:              "8512dfb07563fc3c58b3bdaeb1522fa691e7e59fac97151ac92b8278b11f538d",
	{"gc-beads-bd.sh", "provider_owned_scope_is_local"}: "694e1518a0438ada4f89815736cfdd9ad4a2672bb9a780d2b066793ea6951e4e",
	{"gc-beads-bd.sh", "scope_pins_shared_server_off"}:  "d7eedba7eaf43b2d4da5657f3bb46ba4eea51b88d1ec0003f59aeca11e5f01d8",
	{"gc-beads-bd.sh", "run_provider_owned_bd"}:         "6f3b2caa13a84552e570e3edd995526e9a456f31eedee5bafc7f9acde60a72cb",

	// R3 recover.
	{"dolt-fsync-stall.sh", "fsync_stall_env_ms"}:                      "17df755e6da33fb0150c53a594b598970ff4bf06f9a2461ddcd3ac7cdecb0951",
	{"dolt-fsync-stall.sh", "fsync_stall_gc_bin"}:                      "7418bef386fc19b2a5cf448dfb4c042b4dce6850fc968846953803211369f97f",
	{"dolt-fsync-stall.sh", "load_fsync_probe_from_gc"}:                "11fae8dcf507f132c5c3287666eccdef355ed257494a520eb2759856dca790d3",
	{"dolt-fsync-stall.sh", "recovery_should_skip_due_to_fsync_stall"}: "ef8fadb60ad9e1dd8a661a4539f01a28417a2eb41530b69bcef18b8126f126ae",
	{"gc-beads-bd.sh", "provider_owned_data_root"}:                     "1afe60d8955c16826a44145a11d8e938b0df62ec13dd0ac13cb2a025cdbd585d",
	{"gc-beads-bd.sh", "provider_owned_recover_retire"}:                "01a3d4b0c2c97bce2ebb70d4f36000ded1c7037e3afc27f4bb1355766d5da132",
	{"gc-beads-bd.sh", "op_provider_owned_lifecycle"}:                  "753b4261fcb52613ccf6895b366b94b1e6ead1902ad45ebaf9159ad1c8f4a4f4",
}

// nativeBdMirrorMarker is a strict marker line: the whole comment, one space
// after the colon, the script file, one space, then the part.
var nativeBdMirrorMarker = regexp.MustCompile(`^// mirrors: ([^ ]+) ([^ ](?:.*[^ ])?)$`)

const (
	nativeBdMirrorDispatchPart  = "main dispatch"
	nativeBdMirrorDispatchStart = "# --- Main ---\n"
	nativeBdMirrorDispatchEnd   = "# Set derived paths.\n"
)

// nativeBdMirrorMarkers counts the markers in Go source. Only a line comment
// that is alone on its line counts, so prose, a trailing comment and text in
// a string literal do not.
func nativeBdMirrorMarkers(source string) map[nativeBdMirrorPart]int {
	fset := token.NewFileSet()
	file := fset.AddFile("native.go", fset.Base(), len(source))
	var s scanner.Scanner
	s.Init(file, []byte(source), nil, scanner.ScanComments)
	counts := make(map[nativeBdMirrorPart]int)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return counts
		}
		if tok != token.COMMENT {
			continue
		}
		offset := file.Offset(pos)
		lineStart := strings.LastIndexByte(source[:offset], '\n') + 1
		if strings.TrimSpace(source[lineStart:offset]) != "" {
			continue
		}
		if m := nativeBdMirrorMarker.FindStringSubmatch(lit); m != nil {
			counts[nativeBdMirrorPart{m[1], m[2]}]++
		}
	}
}

// nativeBdMirrorExtract returns a part's text: a function runs from its name
// through the closing brace line, the dispatch from its first line up to the
// line that begins the next section.
func nativeBdMirrorExtract(script string, part nativeBdMirrorPart) (string, bool) {
	if part.name == nativeBdMirrorDispatchPart {
		start := strings.Index(script, nativeBdMirrorDispatchStart)
		if start < 0 {
			return "", false
		}
		end := strings.Index(script[start:], nativeBdMirrorDispatchEnd)
		if end < 0 {
			return "", false
		}
		return script[start : start+end], true
	}
	header := "\n" + part.name + "() {\n"
	start := strings.Index(script, header)
	if start < 0 {
		return "", false
	}
	start++ // the leading newline is not part of the function
	end := strings.Index(script[start:], "\n}\n")
	if end < 0 {
		return "", false
	}
	return script[start : start+end+len("\n}")], true
}

// checkMirrorPins checks the scripts and the Go source against the pin and
// pending tables and reports every violation: a marker that is missing,
// duplicated or unknown, a part in both tables, a part the script no longer
// has, and a pinned part whose text no longer hashes to its pin.
func checkMirrorPins(scripts map[string]string, source string, pins, pending map[nativeBdMirrorPart]string) []string {
	markers := nativeBdMirrorMarkers(source)
	parts := make(map[nativeBdMirrorPart]bool)
	for part := range pins {
		parts[part] = true
	}
	for part := range pending {
		parts[part] = true
	}
	for part := range markers {
		parts[part] = true
	}
	sorted := slices.SortedFunc(maps.Keys(parts), func(a, b nativeBdMirrorPart) int {
		return cmp.Or(cmp.Compare(a.script, b.script), cmp.Compare(a.name, b.name))
	})

	var problems []string
	for _, part := range sorted {
		label := part.script + " " + part.name
		_, pinned := pins[part]
		_, isPending := pending[part]
		switch {
		case !pinned && !isPending:
			problems = append(problems, fmt.Sprintf("%s: marker names a part that is in neither table", label))
			continue
		case pinned && isPending:
			problems = append(problems, fmt.Sprintf("%s: part is in both the pinned and the pending table", label))
		}
		if n := markers[part]; n != 1 {
			problems = append(problems, fmt.Sprintf("%s: found %d %q markers, want exactly 1", label, n, "// mirrors: "+label))
		}
		script, ok := scripts[part.script]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: script %s is not available", label, part.script))
			continue
		}
		text, ok := nativeBdMirrorExtract(script, part)
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: part not found in %s (function header, closing brace or dispatch boundary missing)", label, part.script))
			continue
		}
		if !pinned {
			continue
		}
		if got := nativeBdMirrorDigest(text); got != pins[part] {
			problems = append(problems, fmt.Sprintf("%s: pinned text changed: pin %s, script now %s; make the twin follow the script, or add an %q line directly under the part's marker, then refresh the pin", label, pins[part], got, "Exempt on Windows:"))
		}
	}
	return problems
}

// TestNativeBdProviderMirrorsTheScript guards the native provider on every
// platform, including Linux, without executing either script or native code.
func TestNativeBdProviderMirrorsTheScript(t *testing.T) {
	t.Run("real_sources", func(t *testing.T) {
		scripts := make(map[string]string)
		for _, name := range []string{"gc-beads-bd.sh", "dolt-fsync-stall.sh"} {
			data, err := bdpack.PackFS.ReadFile("assets/scripts/" + name)
			if err != nil {
				t.Fatalf("read embedded script %s: %v", name, err)
			}
			scripts[name] = string(data)
		}

		dir := filepath.Join(repoRootForLint(t), "cmd", "gc")
		entries, err := os.ReadDir(dir) // ReadDir returns entries in name order.
		if err != nil {
			t.Fatalf("read native provider directory: %v", err)
		}
		var source strings.Builder
		count := 0
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasPrefix(name, "provider_owned_native_") ||
				!strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatalf("read native provider %s: %v", name, err)
			}
			source.Write(data)
			source.WriteByte('\n')
			count++
		}
		if count == 0 {
			t.Fatal("no non-test provider_owned_native_*.go files in test data")
		}
		for _, problem := range checkMirrorPins(scripts, source.String(), nativeBdMirrorPins, nil) {
			t.Error(problem)
		}
	})

	tests := []struct {
		name   string
		mutate func(*nativeBdMirrorFixture)
		want   [][]string
	}{
		{name: "valid_function_and_dispatch_pins"},
		{
			name: "pinned_byte_changed",
			mutate: func(f *nativeBdMirrorFixture) {
				f.scripts["gc-beads-bd.sh"] = strings.Replace(f.scripts["gc-beads-bd.sh"], "echo old", "echo new", 1)
			},
			want: [][]string{{"gc-beads-bd.sh", "die", nativeBdMirrorDigest("die() {\n  echo old\n}"), nativeBdMirrorDigest("die() {\n  echo new\n}")}},
		},
		{
			name: "marker_deleted",
			mutate: func(f *nativeBdMirrorFixture) {
				f.source = strings.Replace(f.source, "// mirrors: gc-beads-bd.sh die\n", "", 1)
			},
			want: [][]string{{"gc-beads-bd.sh", "die"}},
		},
		{
			name: "marker_duplicated",
			mutate: func(f *nativeBdMirrorFixture) {
				f.source += "// mirrors: gc-beads-bd.sh die\n"
			},
			want: [][]string{{"gc-beads-bd.sh", "die"}},
		},
		{
			name: "unknown_marker",
			mutate: func(f *nativeBdMirrorFixture) {
				f.source += "// mirrors: gc-beads-bd.sh unlisted\n"
			},
			want: [][]string{{"gc-beads-bd.sh", "unlisted"}},
		},
		{
			name: "part_in_both_tables",
			mutate: func(f *nativeBdMirrorFixture) {
				f.pending[nativeBdMirrorPart{"gc-beads-bd.sh", "die"}] = "pending reconciliation"
			},
			want: [][]string{{"gc-beads-bd.sh", "die"}},
		},
		{
			name: "pinned_part_removed",
			mutate: func(f *nativeBdMirrorFixture) {
				f.scripts["gc-beads-bd.sh"] = strings.Replace(f.scripts["gc-beads-bd.sh"], "\ndie() {\n  echo old\n}\n", "\n", 1)
			},
			want: [][]string{{"gc-beads-bd.sh", "die"}},
		},
		{
			name: "pending_body_can_change",
			mutate: func(f *nativeBdMirrorFixture) {
				f.scripts["dolt-fsync-stall.sh"] = "\nrecover() {\n  entirely different body\n}\n"
			},
		},
		{
			name: "pending_part_removed",
			mutate: func(f *nativeBdMirrorFixture) {
				f.scripts["dolt-fsync-stall.sh"] = ""
			},
			want: [][]string{{"dolt-fsync-stall.sh", "recover"}},
		},
		{
			name: "pending_marker_deleted",
			mutate: func(f *nativeBdMirrorFixture) {
				f.source = strings.Replace(f.source, "// mirrors: dolt-fsync-stall.sh recover\n", "", 1)
			},
			want: [][]string{{"dolt-fsync-stall.sh", "recover"}},
		},
		{
			name: "script_identity_is_part_of_pin",
			mutate: func(f *nativeBdMirrorFixture) {
				f.scripts["dolt-fsync-stall.sh"] += "\ndie() {\n  another body\n}\n"
				f.pins[nativeBdMirrorPart{"dolt-fsync-stall.sh", "die"}] = nativeBdMirrorDigest("die() {\n  another body\n}")
				f.source += "// mirrors: dolt-fsync-stall.sh die\n"
			},
		},
		{
			name: "pinned_script_missing",
			mutate: func(f *nativeBdMirrorFixture) {
				delete(f.scripts, "dolt-fsync-stall.sh")
				delete(f.pending, nativeBdMirrorPart{"dolt-fsync-stall.sh", "recover"})
				f.pins[nativeBdMirrorPart{"dolt-fsync-stall.sh", "recover"}] = nativeBdMirrorDigest("recover() {\n  old body\n}")
			},
			want: [][]string{{"dolt-fsync-stall.sh", "recover"}},
		},
		{
			name: "unknown_script_marker",
			mutate: func(f *nativeBdMirrorFixture) {
				f.source += "// mirrors: unknown.sh die\n"
			},
			want: [][]string{{"unknown.sh", "die"}},
		},
		{
			name: "function_terminator_missing",
			mutate: func(f *nativeBdMirrorFixture) {
				f.scripts["gc-beads-bd.sh"] = strings.Replace(f.scripts["gc-beads-bd.sh"], "\n}\n", "\n", 1)
			},
			want: [][]string{{"gc-beads-bd.sh", "die"}},
		},
		{
			name: "dispatch_boundary_missing",
			mutate: func(f *nativeBdMirrorFixture) {
				f.scripts["gc-beads-bd.sh"] = strings.Replace(f.scripts["gc-beads-bd.sh"], "# Set derived paths.\n", "", 1)
			},
			want: [][]string{{"gc-beads-bd.sh", "main dispatch"}},
		},
		{
			name: "dispatch_is_pinned",
			mutate: func(f *nativeBdMirrorFixture) {
				f.scripts["gc-beads-bd.sh"] = strings.Replace(f.scripts["gc-beads-bd.sh"], "exit 2", "exit 3", 1)
			},
			want: [][]string{{"gc-beads-bd.sh", "main dispatch", nativeBdMirrorDigest("# --- Main ---\nexit 2\n"), nativeBdMirrorDigest("# --- Main ---\nexit 3\n")}},
		},
		{
			name: "only_strict_line_comments_are_markers",
			mutate: func(f *nativeBdMirrorFixture) {
				f.source += "// prose mirrors: gc-beads-bd.sh prose\n" +
					"// mirrors:  gc-beads-bd.sh extra_space\n" +
					"//mirrors: gc-beads-bd.sh no_space\n" +
					"var text = `\n// mirrors: gc-beads-bd.sh inside_string\n`\n" +
					"var x = 1 // mirrors: gc-beads-bd.sh trailing\n"
			},
		},
		{
			name: "all_violations_reported",
			mutate: func(f *nativeBdMirrorFixture) {
				f.source = "// mirrors: gc-beads-bd.sh main dispatch\n// mirrors: unknown.sh unlisted\n"
			},
			want: [][]string{{"gc-beads-bd.sh", "die"}, {"dolt-fsync-stall.sh", "recover"}, {"unknown.sh", "unlisted"}},
		},
		{
			name: "unknown_marker_naming_a_real_script_part",
			mutate: func(f *nativeBdMirrorFixture) {
				f.scripts["gc-beads-bd.sh"] += "\nlisted_nowhere() {\n  body\n}\n"
				f.source += "// mirrors: gc-beads-bd.sh listed_nowhere\n"
			},
			want: [][]string{{"gc-beads-bd.sh", "listed_nowhere"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newNativeBdMirrorFixture()
			if tt.mutate != nil {
				tt.mutate(&fixture)
			}
			scripts, pins, pending := maps.Clone(fixture.scripts), maps.Clone(fixture.pins), maps.Clone(fixture.pending)
			problems := checkMirrorPins(fixture.scripts, fixture.source, fixture.pins, fixture.pending)
			if !maps.Equal(fixture.scripts, scripts) || !maps.Equal(fixture.pins, pins) || !maps.Equal(fixture.pending, pending) {
				t.Error("checker mutated its input maps")
			}
			if len(problems) != len(tt.want) {
				t.Fatalf("problems = %v, want %d violations containing %v", problems, len(tt.want), tt.want)
			}
			for _, fragments := range tt.want {
				matched := false
				for i, problem := range problems {
					containsAll := true
					for _, fragment := range fragments {
						containsAll = containsAll && strings.Contains(problem, fragment)
					}
					if containsAll {
						problems = append(problems[:i], problems[i+1:]...)
						matched = true
						break
					}
				}
				if !matched {
					t.Errorf("no diagnostic contains %v; remaining problems = %v", fragments, problems)
				}
			}
		})
	}
}

type nativeBdMirrorFixture struct {
	scripts map[string]string
	source  string
	pins    map[nativeBdMirrorPart]string
	pending map[nativeBdMirrorPart]string
}

func newNativeBdMirrorFixture() nativeBdMirrorFixture {
	return nativeBdMirrorFixture{
		scripts: map[string]string{
			"gc-beads-bd.sh":      "# preamble\n\ndie() {\n  echo old\n}\n\n# --- Main ---\nexit 2\n# Set derived paths.\nignored\n",
			"dolt-fsync-stall.sh": "\nrecover() {\n  old body\n}\n",
		},
		source: "package main\n// mirrors: gc-beads-bd.sh die\n" +
			"// mirrors: gc-beads-bd.sh main dispatch\n" +
			"// mirrors: dolt-fsync-stall.sh recover\n",
		pins: map[nativeBdMirrorPart]string{
			{"gc-beads-bd.sh", "die"}:           nativeBdMirrorDigest("die() {\n  echo old\n}"),
			{"gc-beads-bd.sh", "main dispatch"}: nativeBdMirrorDigest("# --- Main ---\nexit 2\n"),
		},
		pending: map[nativeBdMirrorPart]string{
			{"dolt-fsync-stall.sh", "recover"}: "pending reconciliation",
		},
	}
}

func nativeBdMirrorDigest(text string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
}

// TestNativeBdRecoverMarksTheWindowsExemptParts pins the two recover parts the
// Windows native form deliberately does not follow: each is marked and pinned,
// and an "Exempt on Windows:" line sits directly under its marker, where a
// later change to the script's part asks for the exemption to be decided again.
func TestNativeBdRecoverMarksTheWindowsExemptParts(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repoRootForLint(t), "cmd", "gc", "provider_owned_native_recover.go"))
	if err != nil {
		t.Fatalf("read recover twin: %v", err)
	}
	lines := strings.Split(string(data), "\n")
	for _, name := range []string{"fsync_stall_gc_bin", "load_fsync_probe_from_gc"} {
		part := nativeBdMirrorPart{"dolt-fsync-stall.sh", name}
		if _, ok := nativeBdMirrorPins[part]; !ok {
			t.Errorf("%s %s: no pinned row in nativeBdMirrorPins", part.script, part.name)
		}
		marker := "// mirrors: " + part.script + " " + part.name
		at := slices.Index(lines, marker)
		if at < 0 {
			t.Errorf("%s: no marker line in provider_owned_native_recover.go", marker)
			continue
		}
		if at+1 >= len(lines) || !strings.HasPrefix(lines[at+1], "// Exempt on Windows:") {
			t.Errorf("%s: the line directly under the marker must start with %q", marker, "// Exempt on Windows:")
		}
	}
}

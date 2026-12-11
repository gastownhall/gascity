package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
)

// lifecycleInputsTestCity writes base city TOML and returns the loaded config
// plus the city path, mirroring how a reload candidate is loaded for a city on
// disk (raw loader on both sides, so the comparison stays like-for-like).
func lifecycleInputsTestCity(t *testing.T, toml string) (string, *config.City) {
	t.Helper()
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	if err := os.WriteFile(tomlPath, []byte(toml), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load city config: %v", err)
	}
	return cityPath, cfg
}

// captureLifecycleInputsForToml loads toml as a city's config and captures its
// bead-lifecycle inputs in one step.
func captureLifecycleInputsForToml(t *testing.T, cityPath, toml string) beadsLifecycleInputs {
	t.Helper()
	tomlPath := filepath.Join(cityPath, "city.toml")
	if err := os.WriteFile(tomlPath, []byte(toml), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load city config: %v", err)
	}
	in, err := captureBeadsLifecycleInputs(cityPath, cfg)
	if err != nil {
		t.Fatalf("capture beads lifecycle inputs: %v", err)
	}
	return in
}

// Changes to sections the bead lifecycle does not read must leave the
// lifecycle-input snapshot unchanged — that equality is what lets an applied
// reload skip the lifecycle restart (issue #8848).
func TestBeadsLifecycleInputsIgnoreNonLifecycleConfig(t *testing.T) {
	clearInheritedBeadsEnv(t)
	const base = `[workspace]
name = "test-city"

[beads]
provider = "file"

[[rigs]]
name = "alpha"
path = "rigs/alpha"

[[rigs]]
name = "beta"
path = "rigs/beta"
`
	cases := []struct {
		name      string
		next      string
		wantEqual bool
	}{
		{
			name:      "daemon timeout change",
			next:      base + "\n[daemon]\nshutdown_timeout = \"1s\"\n",
			wantEqual: true,
		},
		{
			name:      "session provider change",
			next:      base + "\n[session]\nprovider = \"fake\"\n",
			wantEqual: true,
		},
		{
			name:      "orders skip change",
			next:      base + "\n[orders]\nskip = [\"reaper\"]\n",
			wantEqual: true,
		},
		{
			name:      "beads idle timeout change",
			next:      replaceBeadsLine(base, "\n[beads]\nprovider = \"file\"\nproxied_idle_timeout = \"45m\"\n"),
			wantEqual: false,
		},
		{
			name:      "beads event hooks change",
			next:      replaceBeadsLine(base, "\n[beads]\nprovider = \"file\"\nevent_hooks = false\n"),
			wantEqual: false,
		},
		{
			name: "rig dolt host change",
			next: `[workspace]
name = "test-city"

[beads]
provider = "file"

[[rigs]]
name = "alpha"
path = "rigs/alpha"
dolt_host = "dolt.internal"

[[rigs]]
name = "beta"
path = "rigs/beta"
`,
			wantEqual: false,
		},
		{
			name: "rig prefix change",
			next: `[workspace]
name = "test-city"

[beads]
provider = "file"

[[rigs]]
name = "alpha"
path = "rigs/alpha"
prefix = "al"

[[rigs]]
name = "beta"
path = "rigs/beta"
`,
			wantEqual: false,
		},
		{
			name:      "rig removed",
			next:      "[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n\n[[rigs]]\nname = \"alpha\"\npath = \"rigs/alpha\"\n",
			wantEqual: false,
		},
		{
			name: "rigs reordered",
			next: `[workspace]
name = "test-city"

[beads]
provider = "file"

[[rigs]]
name = "beta"
path = "rigs/beta"

[[rigs]]
name = "alpha"
path = "rigs/alpha"
`,
			wantEqual: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cityPath, cfg := lifecycleInputsTestCity(t, base)
			baseInputs, err := captureBeadsLifecycleInputs(cityPath, cfg)
			if err != nil {
				t.Fatalf("capture base inputs: %v", err)
			}
			nextInputs := captureLifecycleInputsForToml(t, cityPath, tc.next)
			gotEqual := beadsLifecycleInputsEqual(baseInputs, nextInputs)
			if gotEqual != tc.wantEqual {
				t.Errorf("inputs equal = %v, want %v", gotEqual, tc.wantEqual)
			}
		})
	}
}

// replaceBeadsLine swaps the [beads] block of a base TOML for a new one.
func replaceBeadsLine(base, newBeads string) string {
	const marker = "\n[beads]\nprovider = \"file\"\n"
	idx := strings.Index(base, marker)
	if idx < 0 {
		return base
	}
	return base[:idx] + newBeads + base[idx+len(marker):]
}

func mustLoadCityToml(t *testing.T, cityPath, toml string) *config.City {
	t.Helper()
	tomlPath := filepath.Join(cityPath, "city.toml")
	if err := os.WriteFile(tomlPath, []byte(toml), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("load city config: %v", err)
	}
	return cfg
}

// A rig's scope path is captured as its normalized absolute root, so the same
// rig written relative, absolute, or with a trailing slash is one input — but
// a rig with no path stays pathless, because pathless rigs skip scope init.
func TestBeadsLifecycleInputsNormalizeRigScopePaths(t *testing.T) {
	clearInheritedBeadsEnv(t)
	cityPath := t.TempDir()
	rigToml := func(path string) string {
		block := "\n[[rigs]]\nname = \"alpha\"\n"
		if path != "" {
			block += "path = \"" + path + "\"\n"
		}
		return "[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n" + block
	}
	relative := captureLifecycleInputsForToml(t, cityPath, rigToml("rigs/alpha"))
	absolute := captureLifecycleInputsForToml(t, cityPath, rigToml(filepath.Join(cityPath, "rigs", "alpha")))
	trailing := captureLifecycleInputsForToml(t, cityPath, rigToml(filepath.Join(cityPath, "rigs", "alpha")+string(os.PathSeparator)))
	padded := captureLifecycleInputsForToml(t, cityPath, rigToml("  rigs/alpha  "))
	pathless := captureLifecycleInputsForToml(t, cityPath, rigToml(""))

	want := normalizePathForCompare(filepath.Join(cityPath, "rigs", "alpha"))
	if got := relative.Rigs[0].Path; got != want {
		t.Errorf("relative rig path captured as %q, want %q", got, want)
	}
	if !beadsLifecycleInputsEqual(relative, absolute) {
		t.Error("relative and absolute rig paths must capture as equal inputs")
	}
	if !beadsLifecycleInputsEqual(relative, trailing) {
		t.Error("trailing-separator rig path must capture as an equal input")
	}
	if !beadsLifecycleInputsEqual(relative, padded) {
		t.Error("padded rig path must capture as an equal input")
	}
	if got := pathless.Rigs[0].Path; got != "" {
		t.Errorf("pathless rig captured path %q, want empty", got)
	}
	if beadsLifecycleInputsEqual(relative, pathless) {
		t.Error("pathless rig must not capture as an equal input to a pathed rig")
	}
}

// Nil and empty config containers capture as the same input, so a reload
// cannot restart the lifecycle over a nil-versus-empty representation
// difference alone.
func TestBeadsLifecycleInputsNormalizeNilVsEmpty(t *testing.T) {
	clearInheritedBeadsEnv(t)
	cityPath := t.TempDir()
	nilCfg := &config.City{Workspace: config.Workspace{Name: "test-city"}, Beads: config.BeadsConfig{Provider: "file"}}
	emptyCfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Beads:     config.BeadsConfig{Provider: "file", Policies: map[string]config.BeadPolicyConfig{}},
		Rigs:      []config.Rig{},
	}
	nilIn, err := captureBeadsLifecycleInputs(cityPath, nilCfg)
	if err != nil {
		t.Fatalf("capture nil-container inputs: %v", err)
	}
	emptyIn, err := captureBeadsLifecycleInputs(cityPath, emptyCfg)
	if err != nil {
		t.Fatalf("capture empty-container inputs: %v", err)
	}
	if !beadsLifecycleInputsEqual(nilIn, emptyIn) {
		t.Error("nil and empty config containers must capture as equal inputs")
	}
	if nilIn.Rigs == nil {
		t.Error("captured rigs should be normalized to a non-nil empty slice")
	}
}

// The snapshot must be a deep copy: the caller mutates its config after every
// capture (reload candidates are loaded fresh), and a later mutation must not
// reach back into a recorded snapshot.
func TestBeadsLifecycleInputsAreDeepCopies(t *testing.T) {
	clearInheritedBeadsEnv(t)
	cityPath, cfg := lifecycleInputsTestCity(t, `[workspace]
name = "test-city"

[beads]
provider = "file"

[[rigs]]
name = "alpha"
path = "rigs/alpha"
dolt_host = "dolt-a"
`)
	in, err := captureBeadsLifecycleInputs(cityPath, cfg)
	if err != nil {
		t.Fatalf("capture inputs: %v", err)
	}
	cfg.Rigs[0].DoltHost = "dolt-b"
	cfg.Rigs[0].Name = "mutated"
	cfg.Workspace.Name = "mutated"
	cfg.Beads.Policies = map[string]config.BeadPolicyConfig{"order_tracking": {}}
	if got := in.Rigs[0].DoltHost; got != "dolt-a" {
		t.Errorf("snapshot rig dolt_host = %q after cfg mutation, want %q", got, "dolt-a")
	}
	if got := in.Rigs[0].Name; got != "alpha" {
		t.Errorf("snapshot rig name = %q after cfg mutation, want %q", got, "alpha")
	}
	if got := in.Workspace.Name; got != "test-city" {
		t.Errorf("snapshot workspace name = %q after cfg mutation, want %q", got, "test-city")
	}
	if len(in.Beads.Policies) != 0 {
		t.Errorf("snapshot beads policies = %v after cfg mutation, want empty", in.Beads.Policies)
	}
}

// The reload gate's records are keyed by city path, so parallel cities (and
// parallel tests) never read one another's snapshots.
func TestBeadsReloadLifecycleRecordKeying(t *testing.T) {
	cityA := t.TempDir()
	cityB := t.TempDir()
	in := beadsLifecycleInputs{Provider: "file"}
	recordBeadsReloadLifecycleInputs(cityA, in)
	if got, ok := beadsReloadLifecycleRecordFor(cityA); !ok || got.Provider != "file" {
		t.Fatalf("record for city A = (%v, %v), want (file, true)", got, ok)
	}
	if _, ok := beadsReloadLifecycleRecordFor(cityB); ok {
		t.Error("record leaked from city A into city B")
	}
	// A path with a redundant separator still reads city A's record.
	if _, ok := beadsReloadLifecycleRecordFor(filepath.Join(cityA, ".")); !ok {
		t.Error("record lookup must normalize the city path")
	}
	clearBeadsReloadLifecycleRecord(cityA)
	if _, ok := beadsReloadLifecycleRecordFor(cityA); ok {
		t.Error("cleared record still readable")
	}
}

// retainBeadsReloadLifecycleInputs publishes a candidate's snapshot only when
// a fresh capture of the published config still matches it; anything else
// voids the record so the next reload re-runs the lifecycle.
func TestRetainBeadsReloadLifecycleInputs(t *testing.T) {
	clearInheritedBeadsEnv(t)
	const toml = "[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n"
	cityPath, cfg := lifecycleInputsTestCity(t, toml)
	candidate, err := captureBeadsLifecycleInputs(cityPath, cfg)
	if err != nil {
		t.Fatalf("capture candidate: %v", err)
	}

	retainBeadsReloadLifecycleInputs(cityPath, cfg, candidate)
	if _, ok := beadsReloadLifecycleRecordFor(cityPath); !ok {
		t.Fatal("matching candidate was not retained")
	}

	next := captureLifecycleInputsForToml(t, cityPath, "[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\nproxied_idle_timeout = \"45m\"\n")
	retainBeadsReloadLifecycleInputs(cityPath, mustLoadCityToml(t, cityPath, toml), next)
	if _, ok := beadsReloadLifecycleRecordFor(cityPath); ok {
		t.Error("stale candidate must void the record, not keep it")
	}
}

// writeSuspensionState writes a runtime suspension-state document under a
// city, the way gc suspend/resume does.
func writeSuspensionState(t *testing.T, cityPath, doc string) {
	t.Helper()
	dir := filepath.Join(cityPath, ".gc", "runtime")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir suspension state dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "suspension-state.json"), []byte(doc), 0o644); err != nil {
		t.Fatalf("write suspension state: %v", err)
	}
}

// Suspension is a lifecycle input: a scope the operator asked to keep cold
// changes what a lifecycle run would do, so it must invalidate equality —
// including a rewrite that only moves the epoch.
func TestBeadsLifecycleInputsDetectSuspensionChanges(t *testing.T) {
	clearInheritedBeadsEnv(t)
	const toml = `[workspace]
name = "test-city"

[beads]
provider = "file"

[[rigs]]
name = "alpha"
path = "rigs/alpha"
`
	cityPath, cfg := lifecycleInputsTestCity(t, toml)
	plain, err := captureBeadsLifecycleInputs(cityPath, cfg)
	if err != nil {
		t.Fatalf("capture plain inputs: %v", err)
	}
	if plain.CitySuspended || len(plain.SuspendedRigPaths) != 0 {
		t.Fatalf("unsuspended city captured as suspended: %+v", plain)
	}

	writeSuspensionState(t, cityPath, `{"city":{"suspended":true},"updated_at":"2026-12-10T01:00:00Z"}`)
	citySuspended := captureLifecycleInputsForToml(t, cityPath, toml)
	if !citySuspended.CitySuspended {
		t.Error("city suspension not captured")
	}
	if beadsLifecycleInputsEqual(plain, citySuspended) {
		t.Error("city suspension must change the lifecycle inputs")
	}

	writeSuspensionState(t, cityPath, `{"rigs":{"alpha":{"suspended":true}},"updated_at":"2026-12-10T01:00:00Z"}`)
	rigSuspended := captureLifecycleInputsForToml(t, cityPath, toml)
	want := normalizePathForCompare(filepath.Join(cityPath, "rigs", "alpha"))
	if len(rigSuspended.SuspendedRigPaths) != 1 || rigSuspended.SuspendedRigPaths[0] != want {
		t.Errorf("suspended rig paths = %v, want [%s]", rigSuspended.SuspendedRigPaths, want)
	}
	if beadsLifecycleInputsEqual(plain, rigSuspended) {
		t.Error("rig suspension must change the lifecycle inputs")
	}

	// Same effective state (nothing suspended), new epoch: still a change,
	// because every suspend/resume round trip rewrites the epoch.
	writeSuspensionState(t, cityPath, `{"updated_at":"2026-12-10T02:00:00Z"}`)
	resumed := captureLifecycleInputsForToml(t, cityPath, toml)
	if resumed.CitySuspended || len(resumed.SuspendedRigPaths) != 0 {
		t.Fatalf("resumed city still captured as suspended: %+v", resumed)
	}
	if !resumed.SuspensionEpoch.Equal(time.Date(2026, 12, 10, 2, 0, 0, 0, time.UTC)) {
		t.Errorf("suspension epoch = %v, want 2026-12-10T02:00:00Z", resumed.SuspensionEpoch)
	}
	if beadsLifecycleInputsEqual(plain, resumed) {
		t.Error("a suspension round trip must change the lifecycle inputs even when the effective state returned")
	}
}

// Every field of config.Rig is either captured as a lifecycle input or
// deliberately allowlisted as a non-input. Adding a Rig field without
// classifying it here (and in captureBeadsLifecycleInputs when it is an input)
// fails this test.
func TestBeadsLifecycleRigInputsClassifyEveryRigField(t *testing.T) {
	inputs := map[string]bool{
		"Name":                    true,
		"Path":                    true,
		"Prefix":                  true,
		"Suspended":               true,
		"SuspendedOnStart":        true,
		"Federation":              true,
		"Namespace":               true,
		"DoltHost":                true,
		"DoltPort":                true,
		"BeadsProxiedIdleTimeout": true,
	}
	nonInputs := map[string]bool{
		"DefaultBranch":        true,
		"DefaultMergeStrategy": true,
		"FormulasDir":          true,
		"Includes":             true,
		"Imports":              true,
		"MaxActiveSessions":    true,
		"Overrides":            true,
		"RigPatches":           true,
		"DefaultSlingTarget":   true,
		"DefaultSlingTargets":  true,
		"SessionSleep":         true,
		"FormulaVars":          true,
	}
	rt := reflect.TypeOf(config.Rig{})
	for i := 0; i < rt.NumField(); i++ {
		name := rt.Field(i).Name
		if !inputs[name] && !nonInputs[name] {
			t.Errorf("config.Rig.%s is unclassified: capture it in beadsLifecycleRigInputs or allowlist it as a non-input", name)
		}
	}
	if classified := len(inputs) + len(nonInputs); classified != rt.NumField() {
		t.Errorf("classified %d fields but config.Rig has %d; prune stale classifications", classified, rt.NumField())
	}
}

func TestNormalizeBeadsLifecycleScopePath(t *testing.T) {
	cityPath := t.TempDir()
	want := normalizePathForCompare(filepath.Join(cityPath, "rigs", "alpha"))
	cases := []struct {
		path string
		want string
	}{
		{path: "", want: ""},
		{path: "  ", want: ""},
		{path: "rigs/alpha", want: want},
		{path: filepath.Join(cityPath, "rigs", "alpha"), want: want},
		{path: filepath.Join(cityPath, "rigs", "alpha") + string(os.PathSeparator), want: want},
		{path: filepath.Join(cityPath, ".", "rigs", "..", "rigs", "alpha"), want: want},
	}
	for _, tc := range cases {
		if got := normalizeBeadsLifecycleScopePath(cityPath, tc.path); got != tc.want {
			t.Errorf("normalizeBeadsLifecycleScopePath(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
	// A pathless city with no city root must not panic or invent a root.
	if got := normalizeBeadsLifecycleScopePath("", ""); got != "" {
		t.Errorf("normalizeBeadsLifecycleScopePath(\"\", \"\") = %q, want empty", got)
	}
}

// The gate skips only on a resolved capture that equals the record. A capture
// that failed decides unresolvable even over a record, so the lifecycle runs
// instead of the reload failing on an input the lifecycle may never read.
func TestBeadsReloadLifecycleDecision(t *testing.T) {
	recorded := beadsLifecycleInputs{Provider: "file"}
	differing := beadsLifecycleInputs{Provider: "bd"}
	captureErr := errors.New("resolve workspace bd pin: not executable")
	cases := []struct {
		name       string
		candidate  beadsLifecycleInputs
		captureErr error
		hasPrior   bool
		want       string
	}{
		{name: "resolved and equal to the record", candidate: recorded, hasPrior: true, want: beadsLifecycleDecisionUnchanged},
		{name: "resolved and differing from the record", candidate: differing, hasPrior: true, want: beadsLifecycleDecisionChanged},
		{name: "resolved without a record", candidate: recorded, want: beadsLifecycleDecisionUnrecorded},
		{name: "unresolved over an equal record", candidate: recorded, captureErr: captureErr, hasPrior: true, want: beadsLifecycleDecisionUnresolvable},
		{name: "unresolved without a record", candidate: recorded, captureErr: captureErr, want: beadsLifecycleDecisionUnresolvable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := beadsReloadLifecycleDecision(tc.candidate, tc.captureErr, recorded, tc.hasPrior)
			if got != tc.want {
				t.Errorf("decision = %q, want %q", got, tc.want)
			}
		})
	}
}

// changed_inputs names exactly the top-level inputs that differ, so a trace
// can tell a [beads] edit from a rig or suspension change, and it names
// nothing when the captures are equal.
func TestBeadsLifecycleInputsChanged(t *testing.T) {
	clearInheritedBeadsEnv(t)
	const base = "[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"file\"\n\n[[rigs]]\nname = \"alpha\"\npath = \"rigs/alpha\"\n"
	cityPath, cfg := lifecycleInputsTestCity(t, base)
	baseInputs, err := captureBeadsLifecycleInputs(cityPath, cfg)
	if err != nil {
		t.Fatalf("capture base inputs: %v", err)
	}
	if got := beadsLifecycleInputsChanged(baseInputs, captureLifecycleInputsForToml(t, cityPath, base+"\n[daemon]\nshutdown_timeout = \"1s\"\n")); len(got) != 0 {
		t.Errorf("changed inputs for a [daemon]-only edit = %v, want none", got)
	}
	cases := []struct {
		name string
		toml string
		want []string
	}{
		{
			name: "beads event hooks",
			toml: replaceBeadsLine(base, "\n[beads]\nprovider = \"file\"\nevent_hooks = false\n"),
			want: []string{"Beads"},
		},
		{
			name: "rig dolt host",
			toml: base + "dolt_host = \"dolt.internal\"\n",
			want: []string{"Rigs"},
		},
		{
			name: "workspace prefix",
			toml: "[workspace]\nname = \"test-city\"\nprefix = \"zz\"\n\n[beads]\nprovider = \"file\"\n\n[[rigs]]\nname = \"alpha\"\npath = \"rigs/alpha\"\n",
			want: []string{"Workspace", "HQPrefix"},
		},
		{
			// The rig inherits the city's idle timeout, so one [beads] edit
			// names three inputs, in declaration order.
			name: "city proxied idle timeout",
			toml: replaceBeadsLine(base, "\n[beads]\nprovider = \"file\"\nproxied_idle_timeout = \"45m\"\n"),
			want: []string{"Beads", "Rigs", "ProxiedIdleTimeout"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := beadsLifecycleInputsChanged(baseInputs, captureLifecycleInputsForToml(t, cityPath, tc.toml))
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("changed inputs = %v, want %v", got, tc.want)
			}
		})
	}
	t.Run("suspension", func(t *testing.T) {
		writeSuspensionState(t, cityPath, `{"city":{"suspended":true},"updated_at":"2026-12-10T01:00:00Z"}`)
		got := beadsLifecycleInputsChanged(baseInputs, captureLifecycleInputsForToml(t, cityPath, base))
		if want := []string{"CitySuspended", "SuspensionEpoch"}; !reflect.DeepEqual(got, want) {
			t.Errorf("changed inputs = %v, want %v", got, want)
		}
	})
}

// changed_inputs reads the snapshot through reflection, which can name only
// exported fields: an unexported input would panic the reload's trace record.
func TestBeadsLifecycleInputsFieldsAreExported(t *testing.T) {
	rt := reflect.TypeOf(beadsLifecycleInputs{})
	for i := 0; i < rt.NumField(); i++ {
		if field := rt.Field(i); !field.IsExported() {
			t.Errorf("beadsLifecycleInputs.%s is unexported; changed_inputs cannot name it", field.Name)
		}
	}
}

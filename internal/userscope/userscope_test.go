package userscope

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestWrapArgv(t *testing.T) {
	w := &Wrapper{Probe: func(string) error { return nil }}
	got := w.Wrap("gascity-infra.slice", []string{"dolt", "sql-server", "--config", "/c/config.yaml"})
	want := []string{
		"systemd-run", "--user", "--scope", "--slice=gascity-infra.slice", "--collect", "--quiet", "--",
		"dolt", "sql-server", "--config", "/c/config.yaml",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Wrap argv = %q, want %q", got, want)
	}
	if empty := w.Wrap("gascity-infra.slice", nil); len(empty) != 0 {
		t.Fatalf("Wrap(nil) = %q, want empty", empty)
	}
}

func TestWrapLeavesArgvUnchangedWithoutSlice(t *testing.T) {
	probeCalls := 0
	w := &Wrapper{Probe: func(string) error { probeCalls++; return nil }}
	argv := []string{"gc", "supervisor", "run"}
	if got := w.Wrap("", argv); !slices.Equal(got, argv) {
		t.Fatalf("Wrap with empty slice = %q, want %q", got, argv)
	}
	if probeCalls != 0 {
		t.Fatalf("probe called %d times for an empty slice, want 0", probeCalls)
	}
}

func TestWrapFallsBackWithoutUserManager(t *testing.T) {
	probeCalls := 0
	var reported []error
	w := &Wrapper{
		Probe: func(string) error {
			probeCalls++
			return errors.New("Failed to connect to bus")
		},
		Unavailable: func(slice string, err error) {
			if slice != "gascity-infra.slice" {
				t.Errorf("Unavailable slice = %q, want gascity-infra.slice", slice)
			}
			reported = append(reported, err)
		},
	}
	argv := []string{"gc", "supervisor", "run"}
	for i := 0; i < 3; i++ {
		if got := w.Wrap("gascity-infra.slice", argv); !slices.Equal(got, argv) {
			t.Fatalf("Wrap call %d = %q, want unwrapped %q", i, got, argv)
		}
	}
	if probeCalls != 1 {
		t.Fatalf("probe called %d times, want 1 (result must be cached)", probeCalls)
	}
	if len(reported) != 1 {
		t.Fatalf("Unavailable called %d times, want 1", len(reported))
	}
}

func TestWrapDoesNotAliasCallerArgv(t *testing.T) {
	w := &Wrapper{Probe: func(string) error { return nil }}
	argv := make([]string, 2, 16)
	argv[0], argv[1] = "a", "b"
	got := w.Wrap("s.slice", argv)
	got[len(got)-1] = "mutated"
	if argv[1] != "b" {
		t.Fatalf("Wrap result aliases caller argv: %q", argv)
	}
}

func TestProbeFailsWithoutSystemdRun(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := Probe("gascity-infra.slice"); err == nil {
		t.Fatal("Probe succeeded with no systemd-run on PATH, want error")
	}
}

func TestScopeArgvNamesUnitAndDescription(t *testing.T) {
	got := ScopeArgv(Scope{
		Slice:       "gascity-infra.slice",
		Unit:        "gascity-infra-0123456789abcdef.scope",
		Description: "gascity infra: managed dolt for city /c",
	}, []string{"dolt", "sql-server"})
	want := []string{
		"systemd-run", "--user", "--scope", "--slice=gascity-infra.slice", "--collect", "--quiet",
		"--unit=gascity-infra-0123456789abcdef.scope", "--description=gascity infra: managed dolt for city /c",
		"--", "dolt", "sql-server",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ScopeArgv = %q, want %q", got, want)
	}
	if got, want := ScopeArgv(Scope{Slice: "s.slice"}, []string{"x"}), Argv("s.slice", []string{"x"}); !slices.Equal(got, want) {
		t.Fatalf("ScopeArgv without unit or description = %q, want Argv's %q", got, want)
	}
}

func TestWrapScopeReportsWhetherItWrapped(t *testing.T) {
	scope := Scope{Slice: "s.slice", Unit: "u.scope"}
	argv := []string{"dolt"}
	ok := &Wrapper{Probe: func(string) error { return nil }}
	if got, wrapped := ok.WrapScope(scope, argv); !wrapped || !slices.Equal(got, ScopeArgv(scope, argv)) {
		t.Fatalf("WrapScope = %q, %t; want %q, true", got, wrapped, ScopeArgv(scope, argv))
	}
	down := &Wrapper{Probe: func(string) error { return errors.New("no bus") }}
	if got, wrapped := down.WrapScope(scope, argv); wrapped || !slices.Equal(got, argv) {
		t.Fatalf("WrapScope without a user manager = %q, %t; want %q, false", got, wrapped, argv)
	}
}

// Pane scopes without GC_AGENT_SLICE use the user manager's default slice.
// An empty --slice= argument is not an omitted Slice property.
func TestScopeArgvOmitsAnUnspecifiedSlice(t *testing.T) {
	argv := []string{"/bin/sh", "-c", "printf '%s' '${LITERAL}'"}
	got := ScopeArgv(Scope{
		Unit:        "gc-herdr-agent-city-session-01234567.scope",
		Description: "herdr pane for /city",
	}, argv)
	separator := slices.Index(got, "--")
	if separator < 0 || !slices.Equal(got[separator+1:], argv) {
		t.Fatalf("ScopeArgv changed the command: %q; want unchanged %q after --", got, argv)
	}
	for _, arg := range got[:separator] {
		if arg == "--slice" || strings.HasPrefix(arg, "--slice=") {
			t.Fatalf("unspecified pane slice emitted %q; omit Slice so the user manager chooses its default", arg)
		}
		if strings.HasPrefix(arg, "--property=") || arg == "-p" {
			t.Fatalf("gc supplied host-owned resource policy: %q", got)
		}
	}
}

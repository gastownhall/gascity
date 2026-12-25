package userscope

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestReadCallerClassifiesCgroups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cgroup")
	for _, tc := range []struct {
		content string
		want    Caller
	}{
		{"0::/user.slice/user-1000.slice/user@1000.service/app.slice/x.scope\n", CallerUserManager},
		{"12:pids:/user.slice\n1:name=systemd:/user.slice/user-1000.slice/user@1000.service/init.scope\n", CallerUserManager},
		{"0::/user.slice/user-1000.slice/session-2.scope\n", CallerLoginSession},
		{"0::/user.slice/user-1000.slice/session-c1.scope\n", CallerLoginSession},
		{"12:pids:/user.slice\n1:name=systemd:/user.slice/user-1000.slice/session-2.scope\n", CallerLoginSession},
		// Another user's units, matched by whole component.
		{"0::/user.slice/user-10000.slice/user@10000.service/x.scope\n", CallerElsewhere},
		{"0::/user.slice/user-10000.slice/session-2.scope\n", CallerElsewhere},
		// A session scope counts only directly under the user's slice.
		{"0::/system.slice/session-2.scope\n", CallerElsewhere},
		{"0::/user.slice/user-1000.slice\n", CallerElsewhere},
		{"0::/user.slice/user-1000.slice/user-runtime-dir@1000.service\n", CallerElsewhere},
		{"0::/system.slice/gascity-supervisor.service\n", CallerElsewhere},
		{"0::/gascity.slice/gascity-prod.slice/gascity-supervisor.service\n", CallerElsewhere},
		{"0::/\n", CallerElsewhere},
		{"", CallerElsewhere},
	} {
		if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := ReadCaller(path, 1000)
		if err != nil || got != tc.want {
			t.Errorf("ReadCaller(%q) = %d, %v; want %d", tc.content, got, err, tc.want)
		}
	}
	if got, err := ReadCaller(filepath.Join(t.TempDir(), "missing"), 1000); err == nil || got != CallerElsewhere {
		t.Errorf("ReadCaller(missing file) = %d, %v; want %d and the read error", got, err, CallerElsewhere)
	}
}

func TestHostSuitsOnlyAMoveThatCannotShortenALife(t *testing.T) {
	dir := t.TempDir()
	uid := strconv.Itoa(os.Getuid())
	cgroups := map[string]string{
		"manager":   "0::/user.slice/user-" + uid + ".slice/user@" + uid + ".service/app.slice/x.scope\n",
		"login":     "0::/user.slice/user-" + uid + ".slice/session-2.scope\n",
		"elsewhere": "0::/system.slice/gascity-supervisor.service\n",
	}
	for name, content := range cgroups {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "operator"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	lingering := Host{LingerDir: dir, Username: func() (string, error) { return "operator", nil }}
	loggedIn := Host{LingerDir: dir, Username: func() (string, error) { return "visitor", nil }}
	unknown := Host{LingerDir: dir, Username: func() (string, error) { return "", errors.New("no passwd entry") }}
	for _, tc := range []struct {
		cgroup string
		host   Host
		named  bool
		suits  bool
	}{
		{"manager", loggedIn, false, true},
		{"manager", unknown, false, true},
		{"login", lingering, false, true},
		{"login", loggedIn, true, false},
		{"login", unknown, true, false},
		{"elsewhere", lingering, true, true},
		{"elsewhere", lingering, false, false},
		{"elsewhere", loggedIn, true, false},
		{"missing", lingering, false, false},
		{"missing", lingering, true, true},
	} {
		err := tc.host.Suits(filepath.Join(dir, tc.cgroup), "GC_AGENT_SLICE", tc.named)
		if (err == nil) != tc.suits {
			t.Errorf("Suits(%s, named=%v) = %v, want suits %v", tc.cgroup, tc.named, err, tc.suits)
		}
	}
}

func TestUnitNameMapsAndBoundsItsParts(t *testing.T) {
	for in, want := range map[string]string{
		"rig/w-1":       "rig_w_1",
		"a.b_C9":        "a.b_C9",
		"é $X\n":        "____X_",
		"":              "",
		"abcdefghijklm": "abcdefghij",
	} {
		if got := UnitPart(in, 10); got != want {
			t.Errorf("UnitPart(%q) = %q, want %q", in, got, want)
		}
	}
	first, second := UnitName("gc-x", "city"), UnitName("gc-x", "city")
	if first == second || !regexp.MustCompile(`^gc-x-city-[0-9a-f]{8}\.scope$`).MatchString(first) {
		t.Errorf("UnitName = %q then %q, want two fresh gc-x-city-<8 hex>.scope names", first, second)
	}
}

func TestScopeArgvKeepsVariableWordsWhenAsked(t *testing.T) {
	got := ScopeArgv(Scope{Slice: "a.slice", NoExpand: true}, []string{"echo", "${HOME}"})
	want := []string{"systemd-run", "--user", "--scope", "--slice=a.slice", "--collect", "--quiet", "--expand-environment=no", "--", "echo", "${HOME}"}
	if !slices.Equal(got, want) {
		t.Errorf("ScopeArgv = %q, want %q", got, want)
	}
	if strings.Contains(strings.Join(ScopeArgv(Scope{Slice: "a.slice"}, []string{"x"}), " "), "expand-environment") {
		t.Error("ScopeArgv passed --expand-environment without NoExpand")
	}
}

func TestWrapperAvailableProbesOnceWithoutASlice(t *testing.T) {
	probes := 0
	w := &Wrapper{Probe: func(string) error { probes++; return nil }}
	if w.Active("") {
		t.Error("Active with no slice = true")
	}
	first, second := w.Available(""), w.Available("")
	if !first || !second || probes != 1 {
		t.Errorf("Available probed %d times, want one successful probe", probes)
	}
}

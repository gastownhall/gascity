package main

import (
	"bytes"
	"fmt"
	"os"
	osuser "os/user"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/execenv"
)

// supervisorEnvCarryLaunchdFixture points HOME and GC_HOME at a temp dir,
// records launchctl calls and stubs supervisor liveness. It returns the
// launchd plist path and the launchctl call log.
func supervisorEnvCarryLaunchdFixture(t *testing.T, alivePID int) (string, *[]string) {
	t.Helper()
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	setSupervisorInstallForceForTest(t, false)

	oldRun := supervisorLaunchctlRun
	oldAlive := supervisorAliveHook
	calls := &[]string{}
	supervisorLaunchctlRun = func(args ...string) error {
		*calls = append(*calls, strings.Join(args, " "))
		return nil
	}
	supervisorAliveHook = func() int { return alivePID }
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
		supervisorAliveHook = oldAlive
	})
	return supervisorLaunchdPlistPath(), calls
}

// writeSupervisorEnvCarryFile installs content as the service file at path.
func writeSupervisorEnvCarryFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

// supervisorEnvCarryServiceData is service data for a fixture whose GC_HOME
// is already set, with extra as its env-source ExtraEnv.
func supervisorEnvCarryServiceData(extra ...supervisorServiceEnvVar) *supervisorServiceData {
	gcHome := os.Getenv("GC_HOME")
	data := supervisorInstallGuardServiceData(gcHome, filepath.Join(filepath.Dir(gcHome), "bin", "gc"))
	data.ExtraEnv = extra
	return data
}

// renderSupervisorEnvCarryLaunchd renders the launchd plist for data with
// extra appended to its ExtraEnv, as an installed file holding those keys.
func renderSupervisorEnvCarryLaunchd(t *testing.T, data *supervisorServiceData, extra ...supervisorServiceEnvVar) []byte {
	t.Helper()
	withExtra := *data
	withExtra.ExtraEnv = append(append([]supervisorServiceEnvVar(nil), data.ExtraEnv...), extra...)
	sort.Slice(withExtra.ExtraEnv, func(i, j int) bool { return withExtra.ExtraEnv[i].Name < withExtra.ExtraEnv[j].Name })
	rendered, err := renderSupervisorTemplate(supervisorLaunchdTemplate, &withExtra)
	if err != nil {
		t.Fatalf("rendering plist: %v", err)
	}
	return []byte(rendered)
}

func readSupervisorEnvCarryFile(t *testing.T, path string) []byte {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	return got
}

func TestInstallSupervisorLaunchdCarriesOperatorEnv(t *testing.T) {
	path, _ := supervisorEnvCarryLaunchdFixture(t, 0)
	data := supervisorEnvCarryServiceData()
	// The installed plist predates a template change: its PATH differs, so
	// the regenerated plist differs in other content too.
	stale := *data
	stale.Path = "/opt/old/bin:/usr/bin"
	installed := renderSupervisorEnvCarryLaunchd(t, &stale, supervisorServiceEnvVar{Name: "GC_BEADS", Value: "file"})
	writeSupervisorEnvCarryFile(t, path, installed)

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d; stderr=%q", code, stderr.String())
	}
	got := readSupervisorEnvCarryFile(t, path)
	if bytes.Equal(got, installed) {
		t.Fatalf("plist was not regenerated:\n%s", got)
	}
	if v, ok := launchdPlistEnvValue(got, "GC_BEADS"); !ok || v != "file" {
		t.Fatalf("regenerated plist GC_BEADS = %q,%v; want file,true:\n%s", v, ok, got)
	}
	if v, _ := launchdPlistEnvValue(got, "PATH"); v != data.Path {
		t.Fatalf("regenerated plist PATH = %q, want %q", v, data.Path)
	}
}

func TestInstallSupervisorLaunchdCarriedEnvUnchangedSkipsLaunchctl(t *testing.T) {
	path, calls := supervisorEnvCarryLaunchdFixture(t, 4242)
	data := supervisorEnvCarryServiceData(supervisorServiceEnvVar{Name: "USER", Value: "operator"})
	installed := renderSupervisorEnvCarryLaunchd(t, data, supervisorServiceEnvVar{Name: "GC_BEADS", Value: "file"})
	writeSupervisorEnvCarryFile(t, path, installed)

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d; stderr=%q", code, stderr.String())
	}
	if got := readSupervisorEnvCarryFile(t, path); !bytes.Equal(got, installed) {
		t.Fatalf("plist changed for an unchanged merged render:\n--- before\n%s\n--- after\n%s", installed, got)
	}
	if len(*calls) != 0 {
		t.Fatalf("launchctl calls = %v, want none for an unchanged live service", *calls)
	}
}

func TestSupervisorServiceEnvCarry(t *testing.T) {
	live := []supervisorServiceEnvVar{
		{Name: execenv.UsageMetricsDisableEnv, Value: "1"},
		{Name: "MY_OPT_IN", Value: "live"},
		{Name: "USER", Value: "operator"},
	}
	tests := []struct {
		name        string
		omitCreds   bool
		installed   map[string]string
		wantEnv     []supervisorServiceEnvVar
		wantKept    []string
		wantInvalid []string
	}{
		{
			name:      "operator-owned key is carried",
			installed: map[string]string{"GC_BEADS": "file"},
			wantEnv:   append(append([]supervisorServiceEnvVar(nil), live...), supervisorServiceEnvVar{Name: "GC_BEADS", Value: "file"}),
			wantKept:  []string{"GC_BEADS"},
		},
		{
			name:      "live source replaces the kept value",
			installed: map[string]string{"MY_OPT_IN": "stale"},
			wantEnv:   live,
		},
		{
			name: "managed keys are never carried",
			installed: map[string]string{
				"GC_DOLT_PASSWORD":  "old-secret",
				"PATH":              "/old/bin",
				"GC_HOME":           "/old/home",
				"ANTHROPIC_API_KEY": "sk-old",
				"USER":              "old-user",
			},
			wantEnv: live,
		},
		{
			name:      "provider credential stays managed when credentials are omitted",
			omitCreds: true,
			installed: map[string]string{"OPENAI_API_KEY": "sk-old"},
			wantEnv:   live,
		},
		{
			name:        "invalid names are dropped and reported",
			installed:   map[string]string{"BAD-NAME": "x", "1LEADING": "y", "GOOD": "z"},
			wantEnv:     append(append([]supervisorServiceEnvVar(nil), live...), supervisorServiceEnvVar{Name: "GOOD", Value: "z"}),
			wantKept:    []string{"GOOD"},
			wantInvalid: []string{"1LEADING", "BAD-NAME"},
		},
		{
			name:    "a key deleted from the file is not resurrected",
			wantEnv: live,
		},
		{
			name:      "empty operator value is kept as written",
			installed: map[string]string{"GC_EMPTY": ""},
			wantEnv:   append(append([]supervisorServiceEnvVar(nil), live...), supervisorServiceEnvVar{Name: "GC_EMPTY", Value: ""}),
			wantKept:  []string{"GC_EMPTY"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.omitCreds {
				t.Setenv(supervisorOmitProviderCredsEnv, "1")
			} else {
				t.Setenv(supervisorOmitProviderCredsEnv, "")
			}
			data := &supervisorServiceData{GCPath: "/bin/gc", ExtraEnv: append([]supervisorServiceEnvVar(nil), live...)}
			got := carryInstalledSupervisorServiceEnv(data, tt.installed)

			want := append([]supervisorServiceEnvVar(nil), tt.wantEnv...)
			sort.Slice(want, func(i, j int) bool { return want[i].Name < want[j].Name })
			if !reflect.DeepEqual(got.data.ExtraEnv, want) {
				t.Fatalf("ExtraEnv = %v, want %v", got.data.ExtraEnv, want)
			}
			if !reflect.DeepEqual(got.kept, tt.wantKept) {
				t.Fatalf("kept = %v, want %v", got.kept, tt.wantKept)
			}
			if !reflect.DeepEqual(got.invalid, tt.wantInvalid) {
				t.Fatalf("invalid = %v, want %v", got.invalid, tt.wantInvalid)
			}
			if !reflect.DeepEqual(data.ExtraEnv, live) {
				t.Fatalf("input ExtraEnv mutated to %v", data.ExtraEnv)
			}
			if got.data.GCPath != data.GCPath {
				t.Fatalf("merged GCPath = %q, want %q", got.data.GCPath, data.GCPath)
			}
		})
	}
}

func TestLaunchdPlistEnvironment(t *testing.T) {
	data := supervisorInstallGuardServiceData("/home/op/.gc", "/bin/gc")
	data.ExtraEnv = []supervisorServiceEnvVar{{Name: "GC_BEADS", Value: "a<&>\"'b"}}
	rendered, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	env, err := launchdPlistEnvironment([]byte(rendered))
	if err != nil {
		t.Fatalf("launchdPlistEnvironment: %v", err)
	}
	if env["GC_BEADS"] != "a<&>\"'b" || env["GC_HOME"] != "/home/op/.gc" || env["PATH"] != data.Path {
		t.Fatalf("env = %v", env)
	}

	noEnv, err := launchdPlistEnvironment(supervisorInstallGuardLaunchdPlist("/bin/gc"))
	if err != nil || len(noEnv) != 0 {
		t.Fatalf("plist without EnvironmentVariables = %v, %v; want empty, nil", noEnv, err)
	}

	for name, bad := range map[string][]byte{
		"binary":    []byte("bplist00\xd1\x01\x02\x03\x04\x00\x00\x08"),
		"malformed": []byte("<?xml version=\"1.0\"?>\n<plist><dict><key>EnvironmentVariables</key><dict>"),
		"empty":     nil,
		"raw &":     supervisorEnvCarryRawAmpersandPlist,
	} {
		env, err := launchdPlistEnvironment(bad)
		if err == nil {
			t.Fatalf("%s plist: env = %v, want an error", name, env)
		}
		if strings.Contains(err.Error(), "ssw0rd") {
			t.Fatalf("%s plist: error %q quotes the document", name, err)
		}
	}
	if _, err := launchdPlistEnvironment(supervisorEnvCarryRawAmpersandPlist); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("raw & plist error = %v, want it to name line 3", err)
	}
}

// supervisorEnvCarryRawAmpersandSecret is a credential holding a raw '&',
// which encoding/xml rejects in an error message that quotes the text after
// it.
const supervisorEnvCarryRawAmpersandSecret = "hunter&ssw0rd-6120"

// supervisorEnvCarryRawAmpersandPlist is a hand-edited XML plist whose
// environment holds supervisorEnvCarryRawAmpersandSecret unescaped, on line 3.
var supervisorEnvCarryRawAmpersandPlist = []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>EnvironmentVariables</key><dict>
<key>GC_DOLT_PASSWORD</key><string>` + supervisorEnvCarryRawAmpersandSecret + `</string>
</dict></dict></plist>
`)

func TestInstallSupervisorLaunchdReportsRewriteKeyNamesOnly(t *testing.T) {
	path, _ := supervisorEnvCarryLaunchdFixture(t, 0)
	secrets := []string{"kept-value-6120", "old-dolt-secret-6120", "new-dolt-secret-6120", "added-value-6120"}
	installedData := supervisorEnvCarryServiceData(
		supervisorServiceEnvVar{Name: "GC_DOLT_PASSWORD", Value: "old-dolt-secret-6120"},
	)
	installed := renderSupervisorEnvCarryLaunchd(t, installedData, supervisorServiceEnvVar{Name: "GC_BEADS", Value: "kept-value-6120"})
	writeSupervisorEnvCarryFile(t, path, installed)
	data := supervisorEnvCarryServiceData(
		supervisorServiceEnvVar{Name: "GC_DOLT_PASSWORD", Value: "new-dolt-secret-6120"},
		supervisorServiceEnvVar{Name: "MY_OPT_IN", Value: "added-value-6120"},
	)

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d; stderr=%q", code, stderr.String())
	}
	errOut := stderr.String()
	for _, want := range []string{
		"updating existing service file " + path,
		"restarting the supervisor",
		"env added: MY_OPT_IN",
		"env changed: GC_DOLT_PASSWORD",
		"env kept from the existing file (not managed by gc): GC_BEADS",
	} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("stderr = %q, want it to contain %q", errOut, want)
		}
	}
	if strings.Contains(errOut, "env removed") {
		t.Fatalf("stderr = %q, want no removed line", errOut)
	}
	for _, secret := range secrets {
		if strings.Contains(stdout.String(), secret) || strings.Contains(errOut, secret) {
			t.Fatalf("env value %q leaked into output; stdout=%q stderr=%q", secret, stdout.String(), errOut)
		}
	}
	if !strings.Contains(stdout.String(), "Installed launchd service: "+path) {
		t.Fatalf("stdout = %q, want the install confirmation", stdout.String())
	}
}

func TestInstallSupervisorLaunchdWarnsOnDroppedManagedEnv(t *testing.T) {
	path, _ := supervisorEnvCarryLaunchdFixture(t, 0)
	installed := renderSupervisorEnvCarryLaunchd(t, supervisorEnvCarryServiceData(),
		supervisorServiceEnvVar{Name: "GC_DOLT_PASSWORD", Value: "dolt-secret-6120"})
	writeSupervisorEnvCarryFile(t, path, installed)
	data := supervisorEnvCarryServiceData()

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d; stderr=%q", code, stderr.String())
	}
	if _, ok := launchdPlistEnvValue(readSupervisorEnvCarryFile(t, path), "GC_DOLT_PASSWORD"); ok {
		t.Fatal("regenerated plist still holds GC_DOLT_PASSWORD, which no env source supplies")
	}
	errOut := stderr.String()
	for _, want := range []string{"env removed", "GC_DOLT_PASSWORD", supervisorSecretsEnvFilePath()} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("stderr = %q, want it to contain %q", errOut, want)
		}
	}
	if strings.Contains(errOut, "dolt-secret-6120") || strings.Contains(stdout.String(), "dolt-secret-6120") {
		t.Fatalf("removed key's value leaked; stdout=%q stderr=%q", stdout.String(), errOut)
	}
}

func TestInstallSupervisorLaunchdRefusesUnparseableExistingPlist(t *testing.T) {
	for name, plist := range map[string][]byte{
		"binary plist":                      []byte("bplist00\xd1\x01\x02_\x10\x14EnvironmentVariables\xd1\x03\x04XGC_BEADSTfile\x08\x0b"),
		"XML plist with a raw & in a value": supervisorEnvCarryRawAmpersandPlist,
	} {
		t.Run(name+" without force", func(t *testing.T) {
			path, calls := supervisorEnvCarryLaunchdFixture(t, 4242)
			writeSupervisorEnvCarryFile(t, path, plist)

			var stdout, stderr bytes.Buffer
			if code := installSupervisorLaunchd(supervisorEnvCarryServiceData(), &stdout, &stderr); code != supervisorInstallExitEnvUnreadable {
				t.Fatalf("installSupervisorLaunchd code = %d, want %d (env unreadable); stderr=%q", code, supervisorInstallExitEnvUnreadable, stderr.String())
			}
			if got := readSupervisorEnvCarryFile(t, path); !bytes.Equal(got, plist) {
				t.Fatalf("unparseable plist was overwritten:\n%s", got)
			}
			if len(*calls) != 0 {
				t.Fatalf("launchctl calls = %v, want none when refusing", *calls)
			}
			for _, want := range []string{path, "plutil -convert xml1 " + path, "gc supervisor install --force"} {
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("stderr = %q, want it to contain %q", stderr.String(), want)
				}
			}
			assertNoSupervisorEnvCarryLeak(t, supervisorEnvCarryRawAmpersandSecret, stdout.String(), stderr.String())
		})

		t.Run(name+" with force", func(t *testing.T) {
			path, _ := supervisorEnvCarryLaunchdFixture(t, 0)
			setSupervisorInstallForceForTest(t, true)
			writeSupervisorEnvCarryFile(t, path, plist)
			data := supervisorEnvCarryServiceData()

			var stdout, stderr bytes.Buffer
			if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
				t.Fatalf("installSupervisorLaunchd --force code = %d; stderr=%q", code, stderr.String())
			}
			got := readSupervisorEnvCarryFile(t, path)
			if v, _ := launchdPlistEnvValue(got, "GC_HOME"); v != data.GCHome {
				t.Fatalf("forced plist GC_HOME = %q, want %q:\n%s", v, data.GCHome, got)
			}
			if !strings.Contains(stderr.String(), "not kept") || !strings.Contains(stderr.String(), path) {
				t.Fatalf("stderr = %q, want a warning that the existing env of %s was not kept", stderr.String(), path)
			}
			assertNoSupervisorEnvCarryLeak(t, supervisorEnvCarryRawAmpersandSecret, stdout.String(), stderr.String())
		})
	}
}

// assertNoSupervisorEnvCarryLeak fails t when an output of an install
// contains secret, or the part of it after a '&' that an XML entity error
// would quote.
func assertNoSupervisorEnvCarryLeak(t *testing.T, secret string, outputs ...string) {
	t.Helper()
	_, tail, _ := strings.Cut(secret, "&")
	for _, out := range outputs {
		if strings.Contains(out, secret) || (tail != "" && strings.Contains(out, tail)) {
			t.Fatalf("output leaks the env value %q: %q", secret, out)
		}
	}
}

// supervisorEnvCarrySystemdFixture points HOME and GC_HOME at a temp dir,
// records systemctl calls, and reports the service as active or not. It
// returns the unit path and the systemctl call log.
func supervisorEnvCarrySystemdFixture(t *testing.T, active bool) (string, *[]string) {
	t.Helper()
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	setSupervisorInstallForceForTest(t, false)

	oldRun := supervisorSystemctlRun
	oldActive := supervisorSystemctlActive
	calls := &[]string{}
	supervisorSystemctlRun = func(args ...string) error {
		*calls = append(*calls, strings.Join(args, " "))
		return nil
	}
	supervisorSystemctlActive = func(string) bool { return active }
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})
	return supervisorSystemdServicePath(), calls
}

func TestInstallSupervisorSystemdCarriesOperatorEnvironmentLine(t *testing.T) {
	t.Run("hand-added line survives regeneration", func(t *testing.T) {
		path, calls := supervisorEnvCarrySystemdFixture(t, false)
		data := supervisorEnvCarryServiceData()
		stale := *data
		stale.Path = "/opt/old/bin:/usr/bin"
		rendered, err := renderSupervisorTemplate(supervisorSystemdTemplate, &stale)
		if err != nil {
			t.Fatal(err)
		}
		installed := strings.Replace(rendered, "\n[Install]", "Environment=GC_BEADS=file\n\n[Install]", 1)
		writeSupervisorEnvCarryFile(t, path, []byte(installed))

		var stdout, stderr bytes.Buffer
		if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
			t.Fatalf("installSupervisorSystemd code = %d; stderr=%q", code, stderr.String())
		}
		got := string(readSupervisorEnvCarryFile(t, path))
		if !strings.Contains(got, "\nEnvironment=GC_BEADS=\"file\"\n") {
			t.Fatalf("regenerated unit lacks Environment=GC_BEADS=\"file\":\n%s", got)
		}
		if !strings.Contains(got, `Environment=PATH="`+data.Path+`"`) {
			t.Fatalf("regenerated unit has a stale PATH:\n%s", got)
		}
		if !strings.Contains(stderr.String(), "env kept from the existing file (not managed by gc): GC_BEADS") {
			t.Fatalf("stderr = %q, want the kept GC_BEADS key named", stderr.String())
		}
		if !strings.Contains(strings.Join(*calls, "\n"), "--user start ") {
			t.Fatalf("systemctl calls = %v, want a start of the inactive service", *calls)
		}
	})

	t.Run("unreadable environment refuses without systemctl", func(t *testing.T) {
		path, calls := supervisorEnvCarrySystemdFixture(t, false)
		data := supervisorEnvCarryServiceData()
		rendered, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
		if err != nil {
			t.Fatal(err)
		}
		// A section header systemd cannot parse stops it loading the unit.
		installed := []byte(strings.Replace(rendered, "\n[Install]", "Environment=GC_BEADS=file\n\n[Install", 1))
		writeSupervisorEnvCarryFile(t, path, installed)

		var stdout, stderr bytes.Buffer
		if code := installSupervisorSystemd(data, &stdout, &stderr); code != supervisorInstallExitEnvUnreadable {
			t.Fatalf("installSupervisorSystemd code = %d, want %d (env unreadable); stderr=%q", code, supervisorInstallExitEnvUnreadable, stderr.String())
		}
		if got := readSupervisorEnvCarryFile(t, path); !bytes.Equal(got, installed) {
			t.Fatalf("unit with an unreadable environment was overwritten:\n%s", got)
		}
		if len(*calls) != 0 {
			t.Fatalf("systemctl calls = %v, want none when refusing", *calls)
		}
		for _, want := range []string{path, "invalid section header", "--force"} {
			if !strings.Contains(stderr.String(), want) {
				t.Fatalf("stderr = %q, want it to contain %q", stderr.String(), want)
			}
		}
	})

	t.Run("single-quoted values keep what systemd decodes", func(t *testing.T) {
		path, _ := supervisorEnvCarrySystemdFixture(t, false)
		data := supervisorEnvCarryServiceData()
		rendered, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
		if err != nil {
			t.Fatal(err)
		}
		installed := strings.Replace(rendered, "\n[Install]", `Environment='MY_OPT_IN=two\swords' 'QUOTED=it\'s' 'TABBED=a\tb'`+"\n\n[Install]", 1)
		writeSupervisorEnvCarryFile(t, path, []byte(installed))

		var stdout, stderr bytes.Buffer
		if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
			t.Fatalf("installSupervisorSystemd code = %d; stderr=%q", code, stderr.String())
		}
		got := string(readSupervisorEnvCarryFile(t, path))
		for _, want := range []string{
			"\nEnvironment=MY_OPT_IN=\"two words\"\n",
			"\nEnvironment=QUOTED=\"it's\"\n",
			"\nEnvironment=TABBED=\"a\\tb\"\n",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("regenerated unit lacks %q:\n%s", want, got)
			}
		}
		if !strings.Contains(stderr.String(), "env kept from the existing file (not managed by gc): MY_OPT_IN, QUOTED, TABBED") {
			t.Fatalf("stderr = %q, want the three kept keys named", stderr.String())
		}
	})

	t.Run("continued Environment= line survives regeneration", func(t *testing.T) {
		path, _ := supervisorEnvCarrySystemdFixture(t, false)
		data := supervisorEnvCarryServiceData()
		rendered, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
		if err != nil {
			t.Fatal(err)
		}
		installed := strings.Replace(rendered, "\n[Install]", "Environment=GC_BEADS=file \\\n# an operator note\n    MY_OPT_IN=value\n\n[Install]", 1)
		writeSupervisorEnvCarryFile(t, path, []byte(installed))

		var stdout, stderr bytes.Buffer
		if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
			t.Fatalf("installSupervisorSystemd code = %d; stderr=%q", code, stderr.String())
		}
		got := string(readSupervisorEnvCarryFile(t, path))
		for _, want := range []string{"\nEnvironment=GC_BEADS=\"file\"\n", "\nEnvironment=MY_OPT_IN=\"value\"\n"} {
			if !strings.Contains(got, want) {
				t.Fatalf("regenerated unit lacks %q:\n%s", want, got)
			}
		}
	})

	t.Run("assignments systemd ignores are dropped and named by position", func(t *testing.T) {
		path, calls := supervisorEnvCarrySystemdFixture(t, false)
		data := supervisorEnvCarryServiceData()
		rendered, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
		if err != nil {
			t.Fatal(err)
		}
		const secret = "dolt-secret-6120"
		installed := strings.Replace(rendered, "\n[Install]", "Environment=GC_BEADS=file "+secret+" \"MY_TOKEN="+secret+"\n\n[Install]", 1)
		writeSupervisorEnvCarryFile(t, path, []byte(installed))
		at := strings.Index(installed, "Environment=GC_BEADS=")
		if at < 0 {
			t.Fatalf("fixture lacks the hand-added line:\n%s", installed)
		}
		lineNo := strings.Count(installed[:at], "\n") + 1

		var stdout, stderr bytes.Buffer
		if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
			t.Fatalf("installSupervisorSystemd code = %d; stderr=%q", code, stderr.String())
		}
		got := string(readSupervisorEnvCarryFile(t, path))
		if !strings.Contains(got, "\nEnvironment=GC_BEADS=\"file\"\n") || strings.Contains(got, secret) {
			t.Fatalf("regenerated unit = %s; want GC_BEADS kept and the ignored assignments dropped", got)
		}
		for _, want := range []string{
			fmt.Sprintf("line %d, assignment 2: no KEY=", lineNo),
			fmt.Sprintf("line %d, assignment 3 and the rest of the line: unbalanced double quote", lineNo),
		} {
			if !strings.Contains(stderr.String(), want) {
				t.Fatalf("stderr = %q, want it to contain %q", stderr.String(), want)
			}
		}
		assertNoSupervisorEnvCarryLeak(t, secret, stdout.String(), stderr.String())
		if !strings.Contains(strings.Join(*calls, "\n"), "--user start ") {
			t.Fatalf("systemctl calls = %v, want the install to go ahead and start the service", *calls)
		}
	})
}

func TestSystemdUnitEnvironment(t *testing.T) {
	tests := []struct {
		name        string
		unit        string
		want        map[string]string
		wantIgnored []string
		wantErr     string
	}{
		{
			name: "gc's own quoted form round-trips",
			unit: "[Service]\nEnvironment=" + systemdEnv("TRICKY", "a \"b\" \\c\td\u00e9\x01") + "\n",
			want: map[string]string{"TRICKY": "a \"b\" \\c\td\u00e9\x01"},
		},
		{
			name: "bare assignment",
			unit: "[Service]\nEnvironment=GC_BEADS=file\n",
			want: map[string]string{"GC_BEADS": "file"},
		},
		{
			name: "several assignments on one line",
			unit: "[Service]\nEnvironment=A=1 B=\"two words\" 'C=three words'\n",
			want: map[string]string{"A": "1", "B": "two words", "C": "three words"},
		},
		{
			name: "whole-word double quoting",
			unit: "[Service]\nEnvironment=\"GC_BEADS=file\" \"X=y z\"\n",
			want: map[string]string{"GC_BEADS": "file", "X": "y z"},
		},
		{
			name: "single quotes decode escapes as double quotes do",
			unit: "[Service]\nEnvironment='A=\\n' 'B=two\\swords' 'C=it\\'s' 'D=a\\tb' 'E=\"\\x41\"'\n",
			want: map[string]string{"A": "\n", "B": "two words", "C": "it's", "D": "a\tb", "E": "\"A\""},
		},
		{
			name: "last assignment wins across lines",
			unit: "[Service]\nEnvironment=A=1\nEnvironment=B=2 A=3\n",
			want: map[string]string{"A": "3", "B": "2"},
		},
		{
			name: "empty Environment= resets the list",
			unit: "[Service]\nEnvironment=A=1\nEnvironment=\nEnvironment=B=2\n",
			want: map[string]string{"B": "2"},
		},
		{
			name: "specifiers kept verbatim",
			unit: "[Service]\nEnvironment=CFG=%h/.config\n",
			want: map[string]string{"CFG": "%h/.config"},
		},
		{
			name: "spacing around the directive and comments",
			unit: "[Service]\n# Environment=IGNORED=1\n  Environment = A=1\n",
			want: map[string]string{"A": "1"},
		},
		{
			name: "Environment outside [Service] is ignored",
			unit: "[Unit]\nEnvironment=A=1\n[Service]\nType=simple\n",
			want: map[string]string{},
		},
		{
			name: "empty value",
			unit: "[Service]\nEnvironment=A=\n",
			want: map[string]string{"A": ""},
		},
		{
			name: "continued assignment list",
			unit: "[Service]\nEnvironment=GC_BEADS=file \\\n    MY_OPT_IN=value\nEnvironment=C=3\n",
			want: map[string]string{"GC_BEADS": "file", "MY_OPT_IN": "value", "C": "3"},
		},
		{
			name: "continued quoted value joins with a space",
			unit: "[Service]\nEnvironment=\"A=one \\\ntwo\"\n",
			want: map[string]string{"A": "one  two"},
		},
		{
			name: "comment lines inside a continuation are skipped",
			unit: "[Service]\nEnvironment=A=1 \\\n# B=commented\n  ; C=commented\n  D=4\n",
			want: map[string]string{"A": "1", "D": "4"},
		},
		{
			name: "an empty line ends a continuation",
			unit: "[Service]\nEnvironment=A=1 \\\n\nB=2\n",
			want: map[string]string{"A": "1"},
		},
		{
			name: "an escaped backslash at the end does not continue the line",
			unit: "[Service]\nEnvironment=A=x\\\\\nEnvironment=B=2\n",
			want: map[string]string{"A": "x\\", "B": "2"},
		},
		{
			name: "a continuation at the end of the file",
			unit: "[Service]\nEnvironment=A=1 \\",
			want: map[string]string{"A": "1"},
		},
		{
			name: "CRLF line endings",
			unit: "[Service]\r\nEnvironment=A=1 \\\r\n B=2\r\n",
			want: map[string]string{"A": "1", "B": "2"},
		},
		{
			name:        "a word without KEY= is ignored, the rest of the line kept",
			unit:        "[Service]\nEnvironment=A=1 lonely =x C=3\nEnvironment=\"\"\n",
			want:        map[string]string{"A": "1", "C": "3"},
			wantIgnored: []string{"line 2, assignment 2: no KEY=", "line 2, assignment 3: no KEY=", "line 3, assignment 1: no KEY="},
		},
		{
			name:        "an unbalanced double quote ignores the rest of the line",
			unit:        "[Service]\nEnvironment=A=1 \"B=2 C=3\nEnvironment=D=4\n",
			want:        map[string]string{"A": "1", "D": "4"},
			wantIgnored: []string{"line 2, assignment 2 and the rest of the line: unbalanced double quote"},
		},
		{
			name:        "an unbalanced single quote",
			unit:        "[Service]\nEnvironment='A=1\n",
			want:        map[string]string{},
			wantIgnored: []string{"line 2, assignment 1 and the rest of the line: unbalanced single quote"},
		},
		{
			name:        "a bad escape inside single quotes",
			unit:        "[Service]\nEnvironment='A=\\q' B=2\n",
			want:        map[string]string{},
			wantIgnored: []string{"line 2, assignment 1 and the rest of the line: invalid escape sequence"},
		},
		{
			name:        "a NUL escape",
			unit:        "[Service]\nEnvironment=\"A=\\x00\" B=2\n",
			want:        map[string]string{},
			wantIgnored: []string{"line 2, assignment 1 and the rest of the line: invalid escape sequence"},
		},
		{
			name:        "a backslash before a blank is a trailing backslash, not a continuation",
			unit:        "[Service]\nEnvironment=A=1 \\ \nB=2\n",
			want:        map[string]string{"A": "1"},
			wantIgnored: []string{"line 2, assignment 2 and the rest of the line: trailing backslash"},
		},
		{
			name:        "a continued line is numbered by its first line",
			unit:        "[Service]\n\nEnvironment=A=1 \\\n  lonely\n",
			want:        map[string]string{"A": "1"},
			wantIgnored: []string{"line 3, assignment 2: no KEY="},
		},
		{name: "invalid section header", unit: "[Service]\nEnvironment=A=1\n[Install\n", wantErr: "line 3: invalid section header"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ignored, err := systemdUnitEnvironment([]byte(tt.unit))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q (env %v)", err, tt.wantErr, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("systemdUnitEnvironment: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("env = %q, want %q", got, tt.want)
			}
			if !reflect.DeepEqual(ignored, tt.wantIgnored) {
				t.Fatalf("ignored = %q, want %q", ignored, tt.wantIgnored)
			}
		})
	}

	data := supervisorInstallGuardServiceData("/home/op/.gc", "/bin/gc")
	data.XDGRuntimeDir = "/run/user/1000"
	data.ExtraEnv = []supervisorServiceEnvVar{{Name: "GC_BEADS", Value: "file"}}
	rendered, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	env, ignored, err := systemdUnitEnvironment([]byte(rendered))
	if err != nil || len(ignored) != 0 {
		t.Fatalf("rendered unit: ignored %q, err %v", ignored, err)
	}
	want := map[string]string{
		"GC_HOME":                             data.GCHome,
		"XDG_RUNTIME_DIR":                     data.XDGRuntimeDir,
		"PATH":                                data.Path,
		supervisorPreserveSessionsOnSignalEnv: "1",
		"GC_BEADS":                            "file",
	}
	if !reflect.DeepEqual(env, want) {
		t.Fatalf("rendered unit env = %v, want %v", env, want)
	}
}

func TestInstallSupervisorSystemdRefusesUnparseableExistingUnit(t *testing.T) {
	path, calls := supervisorEnvCarrySystemdFixture(t, true)
	data := supervisorEnvCarryServiceData()
	rendered, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	const secret = "dolt-secret-6120"
	// An assignment systemd ignores (the unbalanced quote) holding a
	// credential, and a section header systemd cannot parse, which stops it
	// loading the unit.
	handEdited := []byte(strings.Replace(rendered, "\n[Install]", "Environment=\"GC_DOLT_PASSWORD="+secret+"\n\n[Install", 1))
	writeSupervisorEnvCarryFile(t, path, handEdited)

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != supervisorInstallExitEnvUnreadable {
		t.Fatalf("installSupervisorSystemd code = %d, want %d (env unreadable); stderr=%q", code, supervisorInstallExitEnvUnreadable, stderr.String())
	}
	if got := readSupervisorEnvCarryFile(t, path); !bytes.Equal(got, handEdited) {
		t.Fatalf("refused install rewrote the unparseable unit:\n got: %q\nwant: %q", got, handEdited)
	}
	if len(*calls) != 0 {
		t.Fatalf("systemctl calls = %v, want none when the existing unit is refused", *calls)
	}
	for _, want := range []string{path, "invalid section header", "gc supervisor install --force"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want it to name %q", stderr.String(), want)
		}
	}
	assertNoSupervisorEnvCarryLeak(t, secret, stdout.String(), stderr.String())
}

// ensureSupervisorRunning's install leg needs the real HOME, where the
// service file would be the operator's own, so this drives the two legs it
// chains. An install that refuses to overwrite an existing service file whose
// environment it cannot read returns supervisorInstallExitEnvUnreadable (the
// refusal tests above pin that), and ensureSupervisorRunning then starts no
// supervisor outside the service, which would run without that environment
// and with this shell's whole environment instead (#6966). Such a start is
// observable here without forking: under this test's overridden HOME it
// stops at its HOME guard and says so, as the control case shows.
func TestEnsureSupervisorRunningStartsNoBareSupervisorOverAnUnreadableServiceEnv(t *testing.T) {
	requireHomeOverrideGuard(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv(supervisorSystemdUnitEnv, "")

	var stdout, stderr bytes.Buffer
	if code := supervisorInstallFallback(supervisorInstallExitEnvUnreadable, &stdout, &stderr); code != 1 {
		t.Fatalf("fallback after an env-unreadable refusal = %d, want 1; stderr=%q", code, stderr.String())
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("fallback after an env-unreadable refusal tried to start a supervisor; stdout=%q stderr=%q", stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := supervisorInstallFallback(1, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "gc supervisor start:") {
		t.Fatalf("fallback after another install failure = %d, stderr=%q; want the start outside the service, stopped by the HOME guard", code, stderr.String())
	}
}

// requireHomeOverrideGuard skips unless the platform HOME guard applies here.
func requireHomeOverrideGuard(t *testing.T) {
	t.Helper()
	if goruntime.GOOS != "linux" && goruntime.GOOS != "darwin" {
		t.Skip("platform supervisor home override guard only applies on linux/darwin")
	}
	lookup, err := osuser.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || strings.TrimSpace(lookup.HomeDir) == "" {
		t.Skip("user lookup home unavailable")
	}
}

// A service file that holds only what gc rendered (no env an operator added)
// regenerates to exactly the bytes the template renders from the env sources,
// as it did before installed env was carried: carrying is a no-op for it.
func TestInstallSupervisorServiceWithoutOperatorEnvRendersTemplateBytes(t *testing.T) {
	extra := []supervisorServiceEnvVar{
		{Name: "ANTHROPIC_API_KEY", Value: "sk-ant-fixture"},
		{Name: execenv.UsageMetricsDisableEnv, Value: "1"},
	}
	for _, tc := range []struct {
		name     string
		template string
		fixture  func(t *testing.T) string
		install  func(data *supervisorServiceData, stdout, stderr *bytes.Buffer) int
	}{
		{
			name:     "launchd",
			template: supervisorLaunchdTemplate,
			fixture: func(t *testing.T) string {
				path, _ := supervisorEnvCarryLaunchdFixture(t, 0)
				return path
			},
			install: func(data *supervisorServiceData, stdout, stderr *bytes.Buffer) int {
				return installSupervisorLaunchd(data, stdout, stderr)
			},
		},
		{
			name:     "systemd",
			template: supervisorSystemdTemplate,
			fixture: func(t *testing.T) string {
				path, _ := supervisorEnvCarrySystemdFixture(t, false)
				return path
			},
			install: func(data *supervisorServiceData, stdout, stderr *bytes.Buffer) int {
				return installSupervisorSystemd(data, stdout, stderr)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.fixture(t)
			data := supervisorEnvCarryServiceData(extra...)
			// The installed file is gc's own render from older sources: a
			// different PATH and a provider key no source supplies now.
			stale := *data
			stale.Path = "/opt/old/bin:/usr/bin"
			stale.ExtraEnv = append(append([]supervisorServiceEnvVar(nil), extra...), supervisorServiceEnvVar{Name: "OPENAI_API_KEY", Value: "sk-old"})
			sortSupervisorServiceEnv(stale.ExtraEnv)
			installed, err := renderSupervisorTemplate(tc.template, &stale)
			if err != nil {
				t.Fatal(err)
			}
			writeSupervisorEnvCarryFile(t, path, []byte(installed))
			want, err := renderSupervisorTemplate(tc.template, data)
			if err != nil {
				t.Fatal(err)
			}

			var stdout, stderr bytes.Buffer
			if code := tc.install(data, &stdout, &stderr); code != 0 {
				t.Fatalf("install code = %d; stderr=%q", code, stderr.String())
			}
			if got := string(readSupervisorEnvCarryFile(t, path)); got != want {
				t.Fatalf("regenerated %s differs from the template render of the env sources:\n--- got\n%s\n--- want\n%s", tc.name, got, want)
			}
			if strings.Contains(stderr.String(), "kept") {
				t.Fatalf("stderr = %q, want no kept keys for a file without operator env", stderr.String())
			}
		})
	}
}

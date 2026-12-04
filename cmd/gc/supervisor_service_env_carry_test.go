package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"sort"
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
	} {
		if env, err := launchdPlistEnvironment(bad); err == nil {
			t.Fatalf("%s plist: env = %v, want an error", name, env)
		}
	}
}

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
	binaryPlist := []byte("bplist00\xd1\x01\x02_\x10\x14EnvironmentVariables\xd1\x03\x04XGC_BEADSTfile\x08\x0b")

	t.Run("without force", func(t *testing.T) {
		path, calls := supervisorEnvCarryLaunchdFixture(t, 4242)
		writeSupervisorEnvCarryFile(t, path, binaryPlist)

		var stdout, stderr bytes.Buffer
		if code := installSupervisorLaunchd(supervisorEnvCarryServiceData(), &stdout, &stderr); code == 0 {
			t.Fatalf("installSupervisorLaunchd code = 0, want non-zero; stderr=%q", stderr.String())
		}
		if got := readSupervisorEnvCarryFile(t, path); !bytes.Equal(got, binaryPlist) {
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
	})

	t.Run("with force", func(t *testing.T) {
		path, _ := supervisorEnvCarryLaunchdFixture(t, 0)
		setSupervisorInstallForceForTest(t, true)
		writeSupervisorEnvCarryFile(t, path, binaryPlist)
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
	})
}

//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"gopkg.in/yaml.v3"
)

// readManagedDoltSecureFilePriv parses the config the way Dolt's sql-server
// does: environment interpolation first ($$ is a literal $), then YAML.
func readManagedDoltSecureFilePriv(t *testing.T, configPath string) (string, string) {
	t.Helper()
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", configPath, err)
	}
	raw := string(data)
	var doc struct {
		SystemVariables map[string]any `yaml:"system_variables"`
	}
	if err := yaml.Unmarshal([]byte(strings.ReplaceAll(raw, "$$", "$")), &doc); err != nil {
		t.Fatalf("Unmarshal config: %v\n%s", err, raw)
	}
	value, ok := doc.SystemVariables["secure_file_priv"]
	if !ok {
		t.Fatalf("config has no system_variables.secure_file_priv:\n%s", raw)
	}
	s, ok := value.(string)
	if !ok {
		t.Fatalf("secure_file_priv = %v (%T), want a string", value, value)
	}
	return s, raw
}

func wantManagedDoltSecureFileDir(t *testing.T, configPath string) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(filepath.Dir(configPath))
	if err != nil {
		t.Fatalf("EvalSymlinks(%s): %v", filepath.Dir(configPath), err)
	}
	return filepath.Join(parent, "dolt-sql-files")
}

func TestWriteManagedDoltConfigFileConfinesSQLFileAccess(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "packs", "dolt", "dolt-config.yaml")
	if err := writeManagedDoltConfigFile(configPath, "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{}); err != nil {
		t.Fatalf("writeManagedDoltConfigFile: %v", err)
	}
	got, raw := readManagedDoltSecureFilePriv(t, configPath)
	want := wantManagedDoltSecureFileDir(t, configPath)
	if got != want {
		t.Fatalf("secure_file_priv = %q, want %q:\n%s", got, want, raw)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("secure_file_priv = %q, want an absolute path (the server's cwd is data_dir)", got)
	}
	info, err := os.Lstat(want)
	if err != nil {
		t.Fatalf("secure_file_priv directory not created: %v", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("secure_file_priv %s mode = %s, want a real directory", want, info.Mode())
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("secure_file_priv directory mode = %o, want 0700", perm)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || int(stat.Uid) != os.Getuid() {
		t.Fatalf("secure_file_priv directory owner = %+v, want uid %d", info.Sys(), os.Getuid())
	}
}

func TestWriteManagedDoltConfigFileEscapesSecureFilePriv(t *testing.T) {
	base := filepath.Join(t.TempDir(), `ci${HOME}$$x "q" \b`)
	configPath := filepath.Join(base, "dolt-config.yaml")
	if err := writeManagedDoltConfigFile(configPath, "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{}); err != nil {
		t.Fatalf("writeManagedDoltConfigFile: %v", err)
	}
	got, raw := readManagedDoltSecureFilePriv(t, configPath)
	if want := wantManagedDoltSecureFileDir(t, configPath); got != want {
		t.Fatalf("secure_file_priv after interpolation = %q, want %q:\n%s", got, want, raw)
	}
	if !strings.Contains(raw, "$${HOME}$$$$x") {
		t.Fatalf("secure_file_priv does not escape $ for Dolt's environment interpolation:\n%s", raw)
	}
}

func TestWriteManagedDoltConfigFileTightensLooseSecureFileDir(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "packs", "dolt")
	dir := filepath.Join(stateDir, "dolt-sql-files")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeManagedDoltConfigFile(filepath.Join(stateDir, "dolt-config.yaml"), "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{}); err != nil {
		t.Fatalf("writeManagedDoltConfigFile: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("secure_file_priv directory mode = %o, want 0700", perm)
	}
}

func TestWriteManagedDoltConfigFileRefusesSymlinkedSecureFileDir(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "packs", "dolt")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(stateDir, "dolt-sql-files")); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(stateDir, "dolt-config.yaml")
	err := writeManagedDoltConfigFile(configPath, "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{})
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("writeManagedDoltConfigFile error = %v, want a symlink refusal", err)
	}
	if _, statErr := os.Stat(configPath); !os.IsNotExist(statErr) {
		t.Fatalf("config written despite the refusal (stat err %v)", statErr)
	}
}

func TestWriteManagedDoltConfigFileRefusesSecureFileDirThatIsAFile(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "packs", "dolt")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "dolt-sql-files"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := writeManagedDoltConfigFile(filepath.Join(stateDir, "dolt-config.yaml"), "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{})
	if err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("writeManagedDoltConfigFile error = %v, want a not-a-directory refusal", err)
	}
}

// looseAncestorBase returns a test-owned directory that is NOT private (0755),
// so a looser directory below it is reachable by other users. The test
// temp root above it is private to this user, which would end the ancestor
// walk before it reaches the directory under test, so every directory other
// than the confinement directory itself reports a foreign owner here.
func looseAncestorBase(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	if err := os.Chmod(base, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(base, 0o700) })
	orig := managedDoltSecureFileOwnerUID
	t.Cleanup(func() { managedDoltSecureFileOwnerUID = orig })
	managedDoltSecureFileOwnerUID = func(info os.FileInfo) (int, bool) {
		if info.IsDir() && info.Name() == managedDoltSecureFileDirName {
			return orig(info)
		}
		return managedDoltSecureFileCurrentUID() + 1, true
	}
	return base
}

func TestWriteManagedDoltConfigFileRefusesOtherWritableAncestor(t *testing.T) {
	shared := filepath.Join(looseAncestorBase(t), "shared")
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o777); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(shared, "city", ".gc", "runtime", "packs", "dolt", "dolt-config.yaml")
	err := writeManagedDoltConfigFile(configPath, "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{})
	if err == nil || !strings.Contains(err.Error(), shared) {
		t.Fatalf("writeManagedDoltConfigFile error = %v, want a refusal naming ancestor %s", err, shared)
	}
	if _, statErr := os.Stat(configPath); !os.IsNotExist(statErr) {
		t.Fatalf("config written despite the refusal (stat err %v)", statErr)
	}
}

func TestWriteManagedDoltConfigFileRefusesGroupWritableAncestor(t *testing.T) {
	shared := filepath.Join(looseAncestorBase(t), "shared")
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o775); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(shared, "dolt", "dolt-config.yaml")
	err := writeManagedDoltConfigFile(configPath, "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{})
	if err == nil || !strings.Contains(err.Error(), shared) {
		t.Fatalf("writeManagedDoltConfigFile error = %v, want a refusal naming ancestor %s", err, shared)
	}
}

func TestWriteManagedDoltConfigFileAcceptsStickyAncestor(t *testing.T) {
	shared := filepath.Join(looseAncestorBase(t), "shared")
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(shared, "dolt", "dolt-config.yaml")
	if err := writeManagedDoltConfigFile(configPath, "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{}); err != nil {
		t.Fatalf("writeManagedDoltConfigFile below a sticky ancestor: %v", err)
	}
}

func TestWriteManagedDoltConfigFileAcceptsLooseAncestorBelowPrivateDir(t *testing.T) {
	private := t.TempDir()
	if err := os.Chmod(private, 0o700); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(private, "shared")
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o2775); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(shared, "dolt", "dolt-config.yaml")
	if err := writeManagedDoltConfigFile(configPath, "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{}); err != nil {
		t.Fatalf("writeManagedDoltConfigFile below a private ancestor: %v", err)
	}
}

func TestWriteManagedDoltConfigFileRefusesSecureFileDirInsideDataDir(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), ".beads", "dolt")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	err := writeManagedDoltConfigFile(filepath.Join(dataDir, "dolt-config.yaml"), "127.0.0.1", "3311", dataDir, "warning", config.DoltConfig{})
	if err == nil || !strings.Contains(err.Error(), "data_dir") {
		t.Fatalf("writeManagedDoltConfigFile error = %v, want a refusal for a directory inside data_dir", err)
	}
	if _, statErr := os.Lstat(filepath.Join(dataDir, "dolt-sql-files")); !os.IsNotExist(statErr) {
		t.Fatalf("directory created inside data_dir (stat err %v)", statErr)
	}
}

// TestStartManagedDoltRegeneratesExistingConfigWithConfinedFileAccess pins that
// an existing city, whose dolt-config.yaml predates the confinement, gets it on
// its next managed start: the config the server is launched with carries the
// key and the directory exists.
func TestStartManagedDoltRegeneratesExistingConfigWithConfinedFileAccess(t *testing.T) {
	city, _ := raceTestCity(t, "")
	shimLockReleaseTimeout(t, 150*time.Millisecond)
	layout, err := resolveManagedDoltRuntimeLayout(city)
	if err != nil {
		t.Fatal(err)
	}
	legacy := "log_level: warning\n\nlistener:\n  port: 13317\n  host: 127.0.0.1\n\ndata_dir: \"" + layout.DataDir + "\"\n\nsystem_variables:\n  dolt_stats_enabled: \"OFF\"\n"
	if err := os.WriteFile(layout.ConfigFile, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}

	origStart := managedDoltStartSQLServerFn
	t.Cleanup(func() { managedDoltStartSQLServerFn = origStart })
	sentinel := errors.New("spawn reached")
	var launchedWith string
	managedDoltStartSQLServerFn = func(_ string, configFile, _ string, _ *os.File) (managedDoltStartedProcess, error) {
		launchedWith = configFile
		return managedDoltStartedProcess{}, sentinel
	}

	if _, err := startManagedDoltProcessWithOptions(city, "127.0.0.1", "13317", "root", "warning", -1, 2*time.Second, false); !errors.Is(err, sentinel) {
		t.Fatalf("start error = %v, want the stubbed spawn error", err)
	}
	if launchedWith != layout.ConfigFile {
		t.Fatalf("launched with config %q, want %q", launchedWith, layout.ConfigFile)
	}
	got, raw := readManagedDoltSecureFilePriv(t, layout.ConfigFile)
	want := wantManagedDoltSecureFileDir(t, layout.ConfigFile)
	if got != want {
		t.Fatalf("secure_file_priv = %q, want %q:\n%s", got, want, raw)
	}
	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Fatalf("secure_file_priv directory %s missing after start: %v", want, err)
	}
}

// TestStartManagedDoltFailsClosedWhenSecureFileDirUnverifiable pins that a
// start whose confinement directory cannot be verified never launches the
// server with unconfined file access.
func TestStartManagedDoltFailsClosedWhenSecureFileDirUnverifiable(t *testing.T) {
	city, _ := raceTestCity(t, "")
	shimLockReleaseTimeout(t, 150*time.Millisecond)
	layout, err := resolveManagedDoltRuntimeLayout(city)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(filepath.Dir(layout.ConfigFile), "dolt-sql-files")); err != nil {
		t.Fatal(err)
	}

	origStart := managedDoltStartSQLServerFn
	t.Cleanup(func() { managedDoltStartSQLServerFn = origStart })
	spawned := false
	managedDoltStartSQLServerFn = func(string, string, string, *os.File) (managedDoltStartedProcess, error) {
		spawned = true
		return managedDoltStartedProcess{}, errors.New("must not spawn with an unverifiable secure_file_priv directory")
	}

	_, err = startManagedDoltProcessWithOptions(city, "127.0.0.1", "13317", "root", "warning", -1, 2*time.Second, false)
	if err == nil || !strings.Contains(err.Error(), "secure_file_priv") {
		t.Fatalf("start error = %v, want a secure_file_priv refusal", err)
	}
	if spawned {
		t.Fatal("start launched dolt sql-server despite an unverifiable secure_file_priv directory")
	}
}

func TestWriteManagedDoltConfigFileRefusesSecureFileDirOwnedByAnotherUser(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "packs", "dolt")
	if err := os.MkdirAll(filepath.Join(stateDir, "dolt-sql-files"), 0o700); err != nil {
		t.Fatal(err)
	}
	orig := managedDoltSecureFileCurrentUID
	t.Cleanup(func() { managedDoltSecureFileCurrentUID = orig })
	managedDoltSecureFileCurrentUID = func() int { return os.Getuid() + 1 }

	configPath := filepath.Join(stateDir, "dolt-config.yaml")
	err := writeManagedDoltConfigFile(configPath, "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{})
	if err == nil || !strings.Contains(err.Error(), "not owned by the current user") {
		t.Fatalf("writeManagedDoltConfigFile error = %v, want an ownership refusal", err)
	}
	if _, statErr := os.Stat(configPath); !os.IsNotExist(statErr) {
		t.Fatalf("config written despite the refusal (stat err %v)", statErr)
	}
}

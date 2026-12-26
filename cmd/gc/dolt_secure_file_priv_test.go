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

// wantManagedDoltSecureFileDir is the secure_file_priv value for the config at
// configPath: dolt-sql-files/files beside it, symlinks resolved.
func wantManagedDoltSecureFileDir(t *testing.T, configPath string) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(filepath.Dir(configPath))
	if err != nil {
		t.Fatalf("EvalSymlinks(%s): %v", filepath.Dir(configPath), err)
	}
	return filepath.Join(parent, "dolt-sql-files", "files")
}

// assertPrivateManagedDoltDir fails unless dir is a real directory owned by
// the current user with mode 0700.
func assertPrivateManagedDoltDir(t *testing.T, dir string) {
	t.Helper()
	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatalf("secure_file_priv directory %s not created: %v", dir, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("%s mode = %s, want a real directory", dir, info.Mode())
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("%s mode = %o, want 0700", dir, perm)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || int(stat.Uid) != os.Getuid() {
		t.Fatalf("%s owner = %+v, want uid %d", dir, info.Sys(), os.Getuid())
	}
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
	// Both levels are private: Dolt matches OUTFILE paths by string prefix,
	// so "<files>.x" lands in the parent, which must hold nothing else.
	assertPrivateManagedDoltDir(t, filepath.Dir(want))
	assertPrivateManagedDoltDir(t, want)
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
	root := filepath.Join(stateDir, "dolt-sql-files")
	dir := filepath.Join(root, "files")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{root, dir} {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeManagedDoltConfigFile(filepath.Join(stateDir, "dolt-config.yaml"), "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{}); err != nil {
		t.Fatalf("writeManagedDoltConfigFile: %v", err)
	}
	assertPrivateManagedDoltDir(t, root)
	assertPrivateManagedDoltDir(t, dir)
}

func TestWriteManagedDoltConfigFileRefusesSymlinkedSecureFileDir(t *testing.T) {
	for _, tc := range []struct {
		name string
		link string // relative to the pack state dir
	}{
		{name: "parent", link: "dolt-sql-files"},
		{name: "confinement directory", link: filepath.Join("dolt-sql-files", "files")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stateDir := filepath.Join(resolvedTempDir(t), "packs", "dolt")
			link := filepath.Join(stateDir, tc.link)
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(t.TempDir(), link); err != nil {
				t.Fatal(err)
			}
			configPath := filepath.Join(stateDir, "dolt-config.yaml")
			err := writeManagedDoltConfigFile(configPath, "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{})
			if err == nil || !strings.Contains(err.Error(), link+": it is a symlink") {
				t.Fatalf("writeManagedDoltConfigFile error = %v, want a symlink refusal naming %s", err, link)
			}
			if _, statErr := os.Stat(configPath); !os.IsNotExist(statErr) {
				t.Fatalf("config written despite the refusal (stat err %v)", statErr)
			}
		})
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

// resolvedTempDir is t.TempDir() with symlinks resolved, the form the
// secure_file_priv checks name paths in.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// fakeManagedDoltDirOwner is the owner, group and POSIX ACL
// fakeManagedDoltOwners makes one directory report.
type fakeManagedDoltDirOwner struct {
	ownedByUser bool
	gid         int
	// acl makes the directory carry a POSIX access ACL; aclErr makes the ACL
	// check fail instead.
	acl    bool
	aclErr error
}

// fakeManagedDoltForeignGID is the group fakeManagedDoltOwners reports for a
// directory it was not told about.
const fakeManagedDoltForeignGID = 4100

// fakeManagedDoltOwners makes the ancestor walk see exactly the ownership a
// test sets up. Directories named (by base name) in owners report the current
// user or another one, and the given gid and ACL; gc's own confinement
// directories report their real owner; every other directory reports another
// user and no ACL. The user-private-group lookup returns privateGID, or fails
// with noPrivateGID.
//
// Without it the walk would stop at the test temp root, which is private to
// this user, before it reached the directories under test.
func fakeManagedDoltOwners(t *testing.T, owners map[string]fakeManagedDoltDirOwner, privateGID int, noPrivateGID error) {
	t.Helper()
	origUID, origGID, origPrivate, origACL := managedDoltSecureFileOwnerUID, managedDoltSecureFileOwnerGID, managedDoltSecureFileUserPrivateGroup, managedDoltSecureFileHasAccessACL
	t.Cleanup(func() {
		managedDoltSecureFileOwnerUID, managedDoltSecureFileOwnerGID, managedDoltSecureFileUserPrivateGroup, managedDoltSecureFileHasAccessACL = origUID, origGID, origPrivate, origACL
	})
	managedDoltSecureFileHasAccessACL = func(path string) (bool, error) {
		owner := owners[filepath.Base(path)]
		return owner.acl, owner.aclErr
	}
	foreignUID := func() int { return managedDoltSecureFileCurrentUID() + 1 }
	managedDoltSecureFileOwnerUID = func(info os.FileInfo) (int, bool) {
		if owner, ok := owners[info.Name()]; ok {
			if owner.ownedByUser {
				return managedDoltSecureFileCurrentUID(), true
			}
			return foreignUID(), true
		}
		if info.IsDir() && (info.Name() == managedDoltSecureFileDirName || info.Name() == managedDoltSecureFileSubdirName) {
			return origUID(info)
		}
		return foreignUID(), true
	}
	managedDoltSecureFileOwnerGID = func(info os.FileInfo) (int, bool) {
		if owner, ok := owners[info.Name()]; ok {
			return owner.gid, true
		}
		return fakeManagedDoltForeignGID, true
	}
	managedDoltSecureFileUserPrivateGroup = func(int) (int, error) {
		return privateGID, noPrivateGID
	}
}

// ancestorTrustBase returns a directory that is NOT private (0755), so a
// looser directory below it is reachable by other users, with ownership faked
// as fakeManagedDoltOwners describes.
func ancestorTrustBase(t *testing.T, owners map[string]fakeManagedDoltDirOwner, privateGID int, noPrivateGID error) string {
	t.Helper()
	base := resolvedTempDir(t)
	if err := os.Chmod(base, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(base, 0o700) })
	fakeManagedDoltOwners(t, owners, privateGID, noPrivateGID)
	return base
}

// looseAncestorBase is ancestorTrustBase where every directory but gc's own
// belongs to another user and the user has no user-private group.
func looseAncestorBase(t *testing.T) string {
	t.Helper()
	return ancestorTrustBase(t, nil, 0, errors.New("this test user has no user-private group"))
}

// mkdirMode creates dir with exactly mode (no umask), failing the test on error.
func mkdirMode(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
}

// wantLooseAncestorRefusal fails unless err refuses because of ancestor.
func wantLooseAncestorRefusal(t *testing.T, err error, ancestor string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "ancestor "+ancestor+" is writable by group or other") {
		t.Fatalf("writeManagedDoltConfigFile error = %v, want a refusal naming ancestor %s", err, ancestor)
	}
}

func TestWriteManagedDoltConfigFileRefusesOtherWritableAncestor(t *testing.T) {
	shared := filepath.Join(looseAncestorBase(t), "shared")
	mkdirMode(t, shared, 0o777)
	configPath := filepath.Join(shared, "city", ".gc", "runtime", "packs", "dolt", "dolt-config.yaml")
	err := writeManagedDoltConfigFile(configPath, "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{})
	wantLooseAncestorRefusal(t, err, shared)
	if _, statErr := os.Stat(configPath); !os.IsNotExist(statErr) {
		t.Fatalf("config written despite the refusal (stat err %v)", statErr)
	}
}

func TestWriteManagedDoltConfigFileRefusesGroupWritableAncestor(t *testing.T) {
	shared := filepath.Join(looseAncestorBase(t), "shared")
	mkdirMode(t, shared, 0o775)
	configPath := filepath.Join(shared, "dolt", "dolt-config.yaml")
	err := writeManagedDoltConfigFile(configPath, "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{})
	wantLooseAncestorRefusal(t, err, shared)
}

// TestWriteManagedDoltConfigFileUserPrivateGroupAncestors pins the
// user-private-group exception: Ubuntu's umask 002 makes every directory a
// user creates 0775 in the user's own single-member group, and such a
// directory (or a 0750 home in that group) keeps every other user out just as
// a 0755 (or 0700) one does. Group write from any other group still refuses,
// and so does a directory with a POSIX ACL, or one gc cannot check for an ACL:
// there the group bits are the ACL mask, which can cover other users too.
func TestWriteManagedDoltConfigFileUserPrivateGroupAncestors(t *testing.T) {
	const privateGID = 4242
	noPrivateGroup := errors.New("uid 4242 has no entry in /etc/passwd")
	aclUnreadable := errors.New("read system.posix_acl_access: input/output error")
	type fixtureDir struct {
		name  string
		mode  os.FileMode
		owner fakeManagedDoltDirOwner
	}
	userPrivate := fakeManagedDoltDirOwner{ownedByUser: true, gid: privateGID}
	userPrivateWithACL := fakeManagedDoltDirOwner{ownedByUser: true, gid: privateGID, acl: true}
	tests := []struct {
		name         string
		dirs         []fixtureDir // from the top down, below a non-private base
		noPrivateGID error
		refusedAt    string // the directory the refusal names; "" when accepted
		wantInError  string
	}{
		{
			name: "user's 0775 directory in its user-private group is accepted",
			dirs: []fixtureDir{{name: "projects", mode: 0o775, owner: userPrivate}},
		},
		{
			name: "setgid 2775 directory in the user-private group is accepted",
			dirs: []fixtureDir{{name: "projects", mode: 0o775 | os.ModeSetgid, owner: userPrivate}},
		},
		{
			name:        "user's 0775 directory in another group is refused",
			dirs:        []fixtureDir{{name: "projects", mode: 0o775, owner: fakeManagedDoltDirOwner{ownedByUser: true, gid: 100}}},
			refusedAt:   "projects",
			wantInError: "its group (gid 100) is not your user-private group (gid 4242)",
		},
		{
			name:         "user's 0775 directory when the user has no user-private group is refused",
			dirs:         []fixtureDir{{name: "projects", mode: 0o775, owner: userPrivate}},
			noPrivateGID: noPrivateGroup,
			refusedAt:    "projects",
			wantInError:  noPrivateGroup.Error(),
		},
		{
			name:      "another user's 0775 directory in the user's private group is refused",
			dirs:      []fixtureDir{{name: "projects", mode: 0o775, owner: fakeManagedDoltDirOwner{gid: privateGID}}},
			refusedAt: "projects",
		},
		{
			name:      "user-private-group directory writable by other is refused",
			dirs:      []fixtureDir{{name: "projects", mode: 0o777, owner: userPrivate}},
			refusedAt: "projects",
		},
		{
			name: "user's 0700 directory is private and ends the walk",
			dirs: []fixtureDir{
				{name: "home", mode: 0o700, owner: fakeManagedDoltDirOwner{ownedByUser: true, gid: 100}},
				{name: "shared", mode: 0o777, owner: fakeManagedDoltDirOwner{gid: fakeManagedDoltForeignGID}},
			},
		},
		{
			name: "user's 0755 directory is not private",
			dirs: []fixtureDir{
				{name: "home", mode: 0o755, owner: fakeManagedDoltDirOwner{ownedByUser: true, gid: 100}},
				{name: "shared", mode: 0o777, owner: fakeManagedDoltDirOwner{gid: fakeManagedDoltForeignGID}},
			},
			refusedAt: "shared",
		},
		{
			name: "0750 home in the user-private group is private and ends the walk",
			dirs: []fixtureDir{
				{name: "home", mode: 0o750, owner: userPrivate},
				{name: "shared", mode: 0o777, owner: fakeManagedDoltDirOwner{gid: fakeManagedDoltForeignGID}},
			},
		},
		{
			name: "0750 home in another group is not private",
			dirs: []fixtureDir{
				{name: "home", mode: 0o750, owner: fakeManagedDoltDirOwner{ownedByUser: true, gid: 100}},
				{name: "shared", mode: 0o777, owner: fakeManagedDoltDirOwner{gid: fakeManagedDoltForeignGID}},
			},
			refusedAt: "shared",
		},
		{
			name:        "user's 0775 directory in its user-private group carrying a POSIX ACL is refused",
			dirs:        []fixtureDir{{name: "projects", mode: 0o775, owner: userPrivateWithACL}},
			refusedAt:   "projects",
			wantInError: "its group (gid 4242) is your user-private group, but it carries a POSIX ACL",
		},
		{
			name:        "user's 0775 directory in its user-private group that gc cannot check for an ACL is refused",
			dirs:        []fixtureDir{{name: "projects", mode: 0o775, owner: fakeManagedDoltDirOwner{ownedByUser: true, gid: privateGID, aclErr: aclUnreadable}}},
			refusedAt:   "projects",
			wantInError: "its group (gid 4242) is your user-private group, but gc could not check it for a POSIX ACL: " + aclUnreadable.Error(),
		},
		{
			name: "0750 home in the user-private group carrying a POSIX ACL is not private",
			dirs: []fixtureDir{
				{name: "home", mode: 0o750, owner: userPrivateWithACL},
				{name: "shared", mode: 0o777, owner: fakeManagedDoltDirOwner{gid: fakeManagedDoltForeignGID}},
			},
			refusedAt: "shared",
		},
		{
			name: "0750 home in the user-private group carrying a POSIX ACL is not itself refused",
			dirs: []fixtureDir{{name: "home", mode: 0o750, owner: userPrivateWithACL}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			owners := map[string]fakeManagedDoltDirOwner{}
			for _, d := range tc.dirs {
				owners[d.name] = d.owner
			}
			dir := ancestorTrustBase(t, owners, privateGID, tc.noPrivateGID)
			refusedAt := ""
			for _, d := range tc.dirs {
				dir = filepath.Join(dir, d.name)
				mkdirMode(t, dir, d.mode)
				if d.name == tc.refusedAt {
					refusedAt = dir
				}
			}
			configPath := filepath.Join(dir, "city", "dolt", "dolt-config.yaml")
			err := writeManagedDoltConfigFile(configPath, "127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{})
			if tc.refusedAt == "" {
				if err != nil {
					t.Fatalf("writeManagedDoltConfigFile: %v", err)
				}
				if got, raw := readManagedDoltSecureFilePriv(t, configPath); got != wantManagedDoltSecureFileDir(t, configPath) {
					t.Fatalf("secure_file_priv = %q:\n%s", got, raw)
				}
				return
			}
			wantLooseAncestorRefusal(t, err, refusedAt)
			if !strings.Contains(err.Error(), tc.wantInError) {
				t.Fatalf("refusal %q does not say %q", err, tc.wantInError)
			}
			if _, statErr := os.Stat(configPath); !os.IsNotExist(statErr) {
				t.Fatalf("config written despite the refusal (stat err %v)", statErr)
			}
		})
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
	if err := os.Chmod(shared, 0o775|os.ModeSetgid); err != nil {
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

// TestWriteManagedDoltConfigFileRefusesSecureFileDirInsideSymlinkedDataDir
// pins that data_dir is compared in its symlink-resolved form, as the
// confinement directory is.
func TestWriteManagedDoltConfigFileRefusesSecureFileDirInsideSymlinkedDataDir(t *testing.T) {
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	if err := os.Mkdir(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dataLink := filepath.Join(root, "data-link")
	if err := os.Symlink(stateDir, dataLink); err != nil {
		t.Fatal(err)
	}
	err := writeManagedDoltConfigFile(filepath.Join(stateDir, "dolt-config.yaml"), "127.0.0.1", "3311", dataLink, "warning", config.DoltConfig{})
	if err == nil || !strings.Contains(err.Error(), "inside the Dolt data_dir "+dataLink) {
		t.Fatalf("writeManagedDoltConfigFile error = %v, want a refusal for a directory inside data_dir %s", err, dataLink)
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

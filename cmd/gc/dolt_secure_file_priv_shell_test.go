//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	bdpack "github.com/gastownhall/gascity/examples/bd"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// These tests pin gc-beads-bd.sh's fallback config writer, the one the script
// uses when no gc helper is configured (GC_BIN unset), to the same
// secure_file_priv contract as gc's own writer (dolt_secure_file_priv_test.go).

// shellForeignOwnerSetup makes the shell harness report a current uid that owns
// no directory, so every real directory reads as another user's: the shell
// twin of looseAncestorBase. Without it the walk would stop at the test temp
// root, which is private to this user.
const shellForeignOwnerSetup = `id() { [ "$*" = -u ] && echo 4294967294; }
managed_dolt_user_private_gid() { :; }`

// shellConfigWriterStatusMarker prefixes the line on which the harness reports
// write_config_yaml's exit status.
const shellConfigWriterStatusMarker = "\nwrite_config_yaml exit status "

// gcBeadsBdPreludeForTest returns the function definitions of the embedded
// gc-beads-bd.sh: the script up to its main section.
func gcBeadsBdPreludeForTest(t *testing.T) string {
	t.Helper()
	data, err := bdpack.PackFS.ReadFile("assets/scripts/gc-beads-bd.sh")
	if err != nil {
		t.Fatalf("read embedded gc-beads-bd.sh: %v", err)
	}
	prelude, _, ok := strings.Cut(string(data), "\n# --- Main ---\n")
	if !ok {
		t.Fatal("embedded gc-beads-bd.sh missing main marker")
	}
	return prelude
}

// runShellConfigWriter runs gc-beads-bd.sh's write_config_yaml with GC_BIN
// unset and returns its output and exit status. setup is shell code that runs
// after the script's functions are defined; tests override functions there.
// The function runs in a subshell under set -e, as the script runs it.
func runShellConfigWriter(t *testing.T, configFile, dataDir, setup string) (string, int) {
	t.Helper()
	harness := gcBeadsBdPreludeForTest(t) + "\n" + setup + "\n" +
		"CONFIG_FILE=" + shellquote.Quote(configFile) + "\n" +
		"DATA_DIR=" + shellquote.Quote(dataDir) + "\n" +
		"DOLT_HOST=127.0.0.1\nDOLT_PORT=3311\nDOLT_LOGLEVEL=warning\n" +
		"set +e\n" +
		"( set -e; write_config_yaml )\n" +
		"status=$?\n" +
		"printf '\\nwrite_config_yaml exit status %s\\n' \"$status\"\n"
	path := filepath.Join(t.TempDir(), "write-config-harness.sh")
	if err := os.WriteFile(path, []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	out := string(runShHarness(t, path, "write_config_yaml", sanitizedBaseEnv()))
	i := strings.LastIndex(out, shellConfigWriterStatusMarker)
	if i < 0 {
		t.Fatalf("harness reported no write_config_yaml exit status:\n%s", out)
	}
	status, err := strconv.Atoi(strings.TrimSpace(out[i+len(shellConfigWriterStatusMarker):]))
	if err != nil {
		t.Fatalf("parse write_config_yaml exit status: %v\n%s", err, out)
	}
	return out[:i], status
}

// shellConfigFixture creates the config directory for a config at
// below/city/dolt/dolt-config.yaml and returns the config path.
func shellConfigFixture(t *testing.T, below string) string {
	t.Helper()
	configFile := filepath.Join(below, "city", "dolt", "dolt-config.yaml")
	if err := os.MkdirAll(filepath.Dir(configFile), 0o755); err != nil {
		t.Fatal(err)
	}
	return configFile
}

// removeShellConfigWriterOutput removes the config an earlier run of the writer
// left, so a run that wrongly succeeds fails its own leaf rather than every
// later leaf that shares the fixture.
func removeShellConfigWriterOutput(t *testing.T, configFile string) {
	t.Helper()
	if err := os.Remove(configFile); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// wantShellConfigWriterRefusal fails unless the writer refused for ancestor
// and wrote no config.
func wantShellConfigWriterRefusal(t *testing.T, out string, status int, configFile, ancestor string) {
	t.Helper()
	if status == 0 || !strings.Contains(out, "ancestor "+ancestor+" is writable by group or other") {
		t.Fatalf("write_config_yaml exit %d, want a refusal naming ancestor %s:\n%s", status, ancestor, out)
	}
	if _, err := os.Stat(configFile); !os.IsNotExist(err) {
		t.Fatalf("config written despite the refusal (stat err %v)", err)
	}
}

// wantShellConfigWriterConfined fails unless the writer succeeded and
// confined the config to its private dolt-sql-files/files directory.
func wantShellConfigWriterConfined(t *testing.T, out string, status int, configFile string) {
	t.Helper()
	if status != 0 {
		t.Fatalf("write_config_yaml exit %d, want success:\n%s", status, out)
	}
	want := wantManagedDoltSecureFileDir(t, configFile)
	if got, raw := readManagedDoltSecureFilePriv(t, configFile); got != want {
		t.Fatalf("secure_file_priv = %q, want %q:\n%s", got, want, raw)
	}
	assertPrivateManagedDoltDir(t, filepath.Dir(want))
	assertPrivateManagedDoltDir(t, want)
}

// nonPrivateTempDir returns a 0755 temp directory. t.TempDir() makes it
// 0777 less the umask, and a umask-002 host would leave it group-writable,
// a loose ancestor of its own.
func nonPrivateTempDir(t *testing.T) string {
	t.Helper()
	dir := resolvedTempDir(t)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The harness's getfattr, in place of the attr package's getfattr, which the
// shell walk asks whether the user's directory carries a POSIX access ACL.
// Each answers the same for every path, as getfattr -h -n
// system.posix_acl_access -- <path> would.
const (
	// shellGetfattrNoACL answers as getfattr does for a directory without an
	// access ACL.
	shellGetfattrNoACL = `getfattr() { for last; do :; done; printf '%s: system.posix_acl_access: No such attribute\n' "$last" >&2; return 1; }`
	// shellGetfattrACL answers as getfattr does for a directory with one.
	shellGetfattrACL = `getfattr() { for last; do :; done; printf '# file: %s\nsystem.posix_acl_access=0sAgAAAAEABwD/////AgAHAP7/AAAEAAcA/////xAABwD/////IAAFAP////8=\n' "$last"; }`
	// shellGetfattrUnsupported answers as getfattr does on a filesystem
	// without POSIX ACL support, where GNU ls prints no "+" either.
	shellGetfattrUnsupported = `getfattr() { for last; do :; done; printf '%s: system.posix_acl_access: Operation not supported\n' "$last" >&2; return 1; }`
	// shellGetfattrMissing answers as the shell does where no getfattr is
	// installed.
	shellGetfattrMissing = `getfattr() { echo 'sh: 1: getfattr: not found' >&2; return 127; }`
)

// shellACLMark is what the harness's ls -l prints after the mode bits of the
// user's directory, where ls marks an ACL with a "+".
type shellACLMark int

const (
	// shellACLMarkAsLs keeps the mode string as ls prints it.
	shellACLMarkAsLs shellACLMark = iota
	// shellACLMarkAdded prints a "+" after the mode bits, whether or not the
	// directory carries an ACL. Like GNU ls it puts the "+" where an SELinux
	// "." would be, never after it.
	shellACLMarkAdded
	// shellACLMarkHidden drops the "+", as BusyBox ls marks no ACL.
	shellACLMarkHidden
)

// shellOwnedOnlySetup makes the shell harness report every directory as
// another user's except own, which keeps its real owner (this user); modes and
// groups stay real. The account-database lookup reports privateGID as the
// user's private group, or none when it is negative, and getfattr reports that
// no directory carries a POSIX access ACL. It is the shell twin of
// fakeManagedDoltOwners: without it the walk would stop at the private test
// temp roots above own.
func shellOwnedOnlySetup(own string, privateGID int) string {
	return shellOwnedOnlySetupACL(own, privateGID, shellACLMarkAsLs, shellGetfattrNoACL)
}

// shellOwnedOnlySetupACL is shellOwnedOnlySetup where ls -l prints own's ACL
// mark as mark says, and getfattr is the shell function getfattr defines (one
// of the shellGetfattr answers).
func shellOwnedOnlySetupACL(own string, privateGID int, mark shellACLMark, getfattr string) string {
	lookup := "managed_dolt_user_private_gid() { :; }"
	if privateGID >= 0 {
		lookup = fmt.Sprintf("managed_dolt_user_private_gid() { echo %d; }", privateGID)
	}
	markOwn := ""
	switch mark {
	case shellACLMarkAdded:
		markOwn = `if (path == own) { sub(/[.+]$/, "", mode); mode = mode "+" } `
	case shellACLMarkHidden:
		markOwn = `if (path == own) sub(/\+$/, "", mode); `
	}
	return fmt.Sprintf(`managed_dolt_dir_stat() {
    LC_ALL=C ls -ldn -- "$1" | awk -v path="$1" -v own=%s 'NR == 1 { mode = $1; %sprint mode, (path == own ? $3 : 4294967294), $4 }'
}
%s
%s`, shellquote.Quote(own), markOwn, lookup, getfattr)
}

func fileGroupForTest(t *testing.T, path string) int {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("lstat %s exposes no Unix group", path)
	}
	return int(stat.Gid)
}

// TestShellOwnedOnlySetupACLMarksLikeLs pins the harness's ls fake to what GNU
// ls prints, on any host: ls -l puts one character after the mode bits, "." for
// an SELinux security context, "+" for an ACL (which wins over "."), nothing for
// neither. A fake that appended its "+" after SELinux's "." would print
// "drwxrwxr-x.+", which the walk does not read as an ACL, so it would accept a
// directory the test means it to refuse.
func TestShellOwnedOnlySetupACLMarksLikeLs(t *testing.T) {
	const own = "/srv/city/projects"
	for _, tc := range []struct {
		name string
		mark shellACLMark
		ls   string // the mode string the stubbed ls prints for own
		want string // the mode string the walk reads
	}{
		{name: "as ls, plain", mark: shellACLMarkAsLs, ls: "drwxrwxr-x", want: "drwxrwxr-x"},
		{name: "as ls, SELinux context", mark: shellACLMarkAsLs, ls: "drwxrwxr-x.", want: "drwxrwxr-x."},
		{name: "added, plain", mark: shellACLMarkAdded, ls: "drwxrwxr-x", want: "drwxrwxr-x+"},
		{name: "added, SELinux context", mark: shellACLMarkAdded, ls: "drwxrwxr-x.", want: "drwxrwxr-x+"},
		{name: "added, ACL already marked", mark: shellACLMarkAdded, ls: "drwxrwxr-x+", want: "drwxrwxr-x+"},
		{name: "hidden, ACL marked", mark: shellACLMarkHidden, ls: "drwxrwxr-x+", want: "drwxrwxr-x"},
		{name: "hidden, SELinux context", mark: shellACLMarkHidden, ls: "drwxrwxr-x.", want: "drwxrwxr-x."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			harness := fmt.Sprintf("ls() { printf '%%s 2 1000 1000 4096 Jan  1 00:00 %%s\\n' %s \"$3\"; }\n%s\nmanaged_dolt_dir_stat %s\n",
				shellquote.Quote(tc.ls), shellOwnedOnlySetupACL(own, 1000, tc.mark, shellGetfattrNoACL), shellquote.Quote(own))
			path := filepath.Join(t.TempDir(), "ls-mark-harness.sh")
			if err := os.WriteFile(path, []byte(harness), 0o600); err != nil {
				t.Fatal(err)
			}
			out := strings.TrimSpace(string(runShHarness(t, path, "managed_dolt_dir_stat", sanitizedBaseEnv())))
			if want := tc.want + " 1000 1000"; out != want {
				t.Fatalf("managed_dolt_dir_stat = %q, want %q", out, want)
			}
		})
	}
}

func TestGcBeadsBdShellConfigWriterRefusesLooseAncestor(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode os.FileMode
	}{
		{name: "group-writable", mode: 0o775},
		{name: "other-writable", mode: 0o777},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shared := filepath.Join(nonPrivateTempDir(t), "shared")
			mkdirMode(t, shared, tc.mode)
			configFile := shellConfigFixture(t, shared)
			out, status := runShellConfigWriter(t, configFile, filepath.Join(shared, "data"), shellForeignOwnerSetup)
			wantShellConfigWriterRefusal(t, out, status, configFile, shared)
		})
	}
}

func TestGcBeadsBdShellConfigWriterAcceptsStickyAncestor(t *testing.T) {
	shared := filepath.Join(nonPrivateTempDir(t), "shared")
	mkdirMode(t, shared, 0o777|os.ModeSticky)
	configFile := shellConfigFixture(t, shared)
	out, status := runShellConfigWriter(t, configFile, filepath.Join(shared, "data"), shellForeignOwnerSetup)
	wantShellConfigWriterConfined(t, out, status, configFile)
}

func TestGcBeadsBdShellConfigWriterAcceptsLooseAncestorBelowPrivateDir(t *testing.T) {
	private := filepath.Join(nonPrivateTempDir(t), "private")
	mkdirMode(t, private, 0o700)
	shared := filepath.Join(private, "shared")
	mkdirMode(t, shared, 0o775|os.ModeSetgid)
	configFile := shellConfigFixture(t, shared)
	dataDir := filepath.Join(shared, "data")

	out, status := runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetup(private, -1))
	wantShellConfigWriterConfined(t, out, status, configFile)

	// Control: the same directory open to other users ends nothing.
	if err := os.Chmod(private, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(configFile); err != nil {
		t.Fatal(err)
	}
	out, status = runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetup(private, -1))
	wantShellConfigWriterRefusal(t, out, status, configFile, shared)
}

// TestGcBeadsBdShellConfigWriterUserPrivateGroupAncestor pins the shell
// twin of the user-private-group exception. The directory under test keeps its
// real owner (this user) and group; the account-database lookup reports that
// group, or another one, as the user's private group. The exception also needs
// getfattr to report that the directory carries no POSIX access ACL: a "+"
// after the mode bits (ls -l's mark for an ACL), an ACL that getfattr reads
// although ls marks none (BusyBox ls), or a getfattr that cannot tell (missing,
// or a filesystem without POSIX ACLs) takes the exception away.
func TestGcBeadsBdShellConfigWriterUserPrivateGroupAncestor(t *testing.T) {
	t.Run("0775 directory", func(t *testing.T) {
		projects := filepath.Join(nonPrivateTempDir(t), "projects")
		mkdirMode(t, projects, 0o775)
		gid := fileGroupForTest(t, projects)
		configFile := shellConfigFixture(t, projects)
		dataDir := filepath.Join(projects, "data")

		out, status := runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetup(projects, gid+1))
		wantShellConfigWriterRefusal(t, out, status, configFile, projects)
		if !strings.Contains(out, fmt.Sprintf("its group (gid %d) is not your user-private group (gid %d)", gid, gid+1)) {
			t.Fatalf("refusal does not say why the group is not the user's own:\n%s", out)
		}

		aclNote := fmt.Sprintf("its group (gid %d) is your user-private group, but it carries a POSIX ACL", gid)
		uncheckedNote := fmt.Sprintf("its group (gid %d) is your user-private group, but gc-beads-bd could not check it for a POSIX ACL", gid)
		for _, tc := range []struct {
			name     string
			mark     shellACLMark
			getfattr string
			note     string
		}{
			{name: "ls marks an ACL", mark: shellACLMarkAdded, getfattr: shellGetfattrNoACL, note: aclNote},
			{name: "getfattr reads an ACL that ls does not mark", mark: shellACLMarkHidden, getfattr: shellGetfattrACL, note: aclNote},
			{name: "getfattr is missing", mark: shellACLMarkAsLs, getfattr: shellGetfattrMissing, note: uncheckedNote + ": sh: 1: getfattr: not found"},
			{name: "the filesystem has no POSIX ACLs", mark: shellACLMarkAsLs, getfattr: shellGetfattrUnsupported, note: uncheckedNote + ": " + projects + ": system.posix_acl_access: Operation not supported"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				removeShellConfigWriterOutput(t, configFile)
				out, status := runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetupACL(projects, gid, tc.mark, tc.getfattr))
				wantShellConfigWriterRefusal(t, out, status, configFile, projects)
				if !strings.Contains(out, tc.note) {
					t.Fatalf("refusal does not say why the user-private-group exception does not apply (want %q):\n%s", tc.note, out)
				}
			})
		}

		removeShellConfigWriterOutput(t, configFile)
		out, status = runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetup(projects, gid))
		wantShellConfigWriterConfined(t, out, status, configFile)
	})
	t.Run("another user's 0775 directory in the user's private group", func(t *testing.T) {
		base := nonPrivateTempDir(t)
		projects := filepath.Join(base, "projects")
		mkdirMode(t, projects, 0o775)
		configFile := shellConfigFixture(t, projects)

		out, status := runShellConfigWriter(t, configFile, filepath.Join(projects, "data"), shellOwnedOnlySetup(base, fileGroupForTest(t, projects)))
		wantShellConfigWriterRefusal(t, out, status, configFile, projects)
	})
	t.Run("0750 home ends the walk", func(t *testing.T) {
		home := filepath.Join(nonPrivateTempDir(t), "home")
		mkdirMode(t, home, 0o750)
		gid := fileGroupForTest(t, home)
		shared := filepath.Join(home, "shared")
		mkdirMode(t, shared, 0o777)
		configFile := shellConfigFixture(t, shared)
		dataDir := filepath.Join(shared, "data")

		for _, tc := range []struct {
			name  string
			setup string
		}{
			{name: "not the user's private group", setup: shellOwnedOnlySetup(home, gid+1)},
			{name: "ls marks an ACL", setup: shellOwnedOnlySetupACL(home, gid, shellACLMarkAdded, shellGetfattrNoACL)},
			{name: "getfattr reads an ACL that ls does not mark", setup: shellOwnedOnlySetupACL(home, gid, shellACLMarkHidden, shellGetfattrACL)},
			{name: "getfattr is missing", setup: shellOwnedOnlySetupACL(home, gid, shellACLMarkAsLs, shellGetfattrMissing)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				removeShellConfigWriterOutput(t, configFile)
				out, status := runShellConfigWriter(t, configFile, dataDir, tc.setup)
				wantShellConfigWriterRefusal(t, out, status, configFile, shared)
			})
		}

		removeShellConfigWriterOutput(t, configFile)
		out, status := runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetup(home, gid))
		wantShellConfigWriterConfined(t, out, status, configFile)
	})
}

// TestManagedDoltDirAccessACLShellReadsGetfattr pins the shell twin of
// fileHasAccessACL to getfattr -h -n system.posix_acl_access: an attribute it
// prints is an access ACL, only its "No such attribute" means none, and every
// other answer, a missing getfattr included, is the reason the walk cannot
// tell.
func TestManagedDoltDirAccessACLShellReadsGetfattr(t *testing.T) {
	const dir = "/srv/city/projects"
	for _, tc := range []struct {
		name string
		path string
		// getfattr is the body of the getfattr stub, which runs only with the
		// arguments the walk must pass.
		getfattr string
		want     string
	}{
		{
			name:     "access ACL",
			getfattr: `printf '# file: %s\nsystem.posix_acl_access=0sAgAAAA==\n' "$5"`,
			want:     "present",
		},
		{
			name:     "no such attribute",
			getfattr: `printf '%s: system.posix_acl_access: No such attribute\n' "$5" >&2; return 1`,
			want:     "none",
		},
		{
			name:     "filesystem without POSIX ACLs",
			getfattr: `printf '%s: system.posix_acl_access: Operation not supported\n' "$5" >&2; return 1`,
			want:     "unknown: " + dir + ": system.posix_acl_access: Operation not supported",
		},
		{
			name:     "permission denied",
			getfattr: `printf '%s: system.posix_acl_access: Permission denied\n' "$5" >&2; return 1`,
			want:     "unknown: " + dir + ": system.posix_acl_access: Permission denied",
		},
		{
			name:     "path that contains the phrase",
			path:     "/srv/No such attribute",
			getfattr: `printf '%s: system.posix_acl_access: Operation not supported\n' "$5" >&2; return 1`,
			want:     "unknown: /srv/No such attribute: system.posix_acl_access: Operation not supported",
		},
		{
			name:     "getfattr is missing",
			getfattr: `echo 'sh: 1: getfattr: not found' >&2; return 127`,
			want:     "unknown: sh: 1: getfattr: not found",
		},
		{
			name:     "silent failure",
			getfattr: `return 1`,
			want:     "unknown: getfattr failed without a message",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := tc.path
			if path == "" {
				path = dir
			}
			harness := gcBeadsBdPreludeForTest(t) + fmt.Sprintf(`
getfattr() {
    [ "$*" = %s ] || { echo "unexpected getfattr arguments: $*"; return 2; }
    %s
}
printf 'acl: [%%s]\n' "$(managed_dolt_dir_access_acl %s)"
`, shellquote.Quote("-h -n system.posix_acl_access -- "+path), tc.getfattr, shellquote.Quote(path))
			harnessPath := filepath.Join(t.TempDir(), "dir-access-acl-harness.sh")
			if err := os.WriteFile(harnessPath, []byte(harness), 0o600); err != nil {
				t.Fatal(err)
			}
			out := string(runShHarness(t, harnessPath, "managed_dolt_dir_access_acl", sanitizedBaseEnv()))
			if line := "acl: [" + tc.want + "]\n"; !strings.Contains(out, line) {
				t.Fatalf("managed_dolt_dir_access_acl output lacks %q:\n%s", line, out)
			}
		})
	}
}

func TestGcBeadsBdShellConfigWriterRefusesSecureFileDirInsideSymlinkedDataDir(t *testing.T) {
	root := resolvedTempDir(t)
	stateDir := filepath.Join(root, "state")
	if err := os.Mkdir(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dataLink := filepath.Join(root, "data-link")
	if err := os.Symlink(stateDir, dataLink); err != nil {
		t.Fatal(err)
	}
	configFile := filepath.Join(stateDir, "dolt-config.yaml")
	out, status := runShellConfigWriter(t, configFile, dataLink, "")
	if status == 0 || !strings.Contains(out, "inside the Dolt data_dir "+dataLink) {
		t.Fatalf("write_config_yaml exit %d, want a refusal for a directory inside data_dir %s:\n%s", status, dataLink, out)
	}
	if _, err := os.Stat(configFile); !os.IsNotExist(err) {
		t.Fatalf("config written despite the refusal (stat err %v)", err)
	}
}

// TestManagedDoltUserPrivateGIDShellMatchesGo pins the shell twin of
// parseUserPrivateGroup to the same cases.
func TestManagedDoltUserPrivateGIDShellMatchesGo(t *testing.T) {
	dir := t.TempDir()
	var harness strings.Builder
	harness.WriteString(gcBeadsBdPreludeForTest(t))
	for i, tc := range userPrivateGroupCases {
		passwd := filepath.Join(dir, fmt.Sprintf("passwd-%d", i))
		group := filepath.Join(dir, fmt.Sprintf("group-%d", i))
		if err := os.WriteFile(passwd, []byte(tc.passwd), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(group, []byte(tc.group), 0o600); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&harness, "\nprintf 'case %d: [%%s]\\n' \"$(managed_dolt_user_private_gid %d %s %s)\"", i, tc.uid, shellquote.Quote(passwd), shellquote.Quote(group))
	}
	harness.WriteString("\n")
	path := filepath.Join(dir, "user-private-gid-harness.sh")
	if err := os.WriteFile(path, []byte(harness.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out := string(runShHarness(t, path, "managed_dolt_user_private_gid", sanitizedBaseEnv()))
	for i, tc := range userPrivateGroupCases {
		want := ""
		if tc.wantGID >= 0 {
			want = strconv.Itoa(tc.wantGID)
		}
		if line := fmt.Sprintf("case %d: [%s]\n", i, want); !strings.Contains(out, line) {
			t.Errorf("%s: shell managed_dolt_user_private_gid output lacks %q:\n%s", tc.name, line, out)
		}
	}
}

// TestGcBeadsBdHelperFailureReportsTheHelpersError pins that a start or a
// recovery through the gc helper (GC_BIN set, as on every provider start)
// fails with the helper's own reason, here gc's secure_file_priv refusal and
// its chmod go-w remedy, and not only with "check dolt.log": that refusal
// comes before the server log is opened. The helper is a stub that prints what
// gc dolt-state start-managed and recover-managed print on that refusal, the
// report on stdout and the error on stderr. The refusal itself comes from gc's
// own config writer on a city below a world-writable directory; a real gc
// subprocess would not reach it here, since its walk ends, accepted, at this
// test's private temp root.
func TestGcBeadsBdHelperFailureReportsTheHelpersError(t *testing.T) {
	shared := filepath.Join(looseAncestorBase(t), "shared")
	mkdirMode(t, shared, 0o777)
	refusal := writeManagedDoltConfigFile(filepath.Join(shared, "city", ".gc", "runtime", "packs", "dolt", "dolt-config.yaml"),
		"127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{})
	if refusal == nil || !strings.Contains(refusal.Error(), "refusing secure_file_priv directory") || !strings.Contains(refusal.Error(), "chmod go-w") {
		t.Fatalf("writeManagedDoltConfigFile error = %v, want a secure_file_priv refusal with its chmod go-w remedy", refusal)
	}

	for _, tc := range []struct {
		op, helper, failure string
		report              []string
	}{
		{
			op:      "start",
			helper:  "start-managed",
			failure: "dolt server could not start via gc helper",
			report:  managedDoltStartFields(managedDoltStartReport{Port: 3311, Attempts: 1}),
		},
		{
			op:      "recover",
			helper:  "recover-managed",
			failure: "dolt recovery via gc helper failed",
			report:  managedDoltRecoverFields(managedDoltRecoverReport{Port: 3311, Restarted: true}),
		},
	} {
		t.Run(tc.op, func(t *testing.T) {
			cityPath := t.TempDir()
			if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
				t.Fatal(err)
			}
			materializeBuiltinPacksForTest(t, cityPath)
			binDir := filepath.Join(t.TempDir(), "bin")
			if err := os.MkdirAll(binDir, 0o755); err != nil {
				t.Fatal(err)
			}
			fakeGC := writeFakeManagedConfigWriterGC(t, binDir, filepath.Join(t.TempDir(), "gc-invocation"))
			writeFakeManagedConfigWriterDolt(t, binDir)

			helperError := "gc dolt-state " + tc.helper + ": " + refusal.Error()
			reportFile := filepath.Join(t.TempDir(), "report")
			if err := os.WriteFile(reportFile, []byte(strings.Join(tc.report, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			errorFile := filepath.Join(t.TempDir(), "error")
			if err := os.WriteFile(errorFile, []byte(helperError+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			refusingGC := filepath.Join(binDir, "gc-refusing")
			stub := fmt.Sprintf(`#!/bin/sh
if [ "${1:-} ${2:-}" = "dolt-state %s" ]; then
    cat %s
    cat %s >&2
    exit 1
fi
exec %s "$@"
`, tc.helper, shellquote.Quote(reportFile), shellquote.Quote(errorFile), shellquote.Quote(fakeGC))
			if err := os.WriteFile(refusingGC, []byte(stub), 0o755); err != nil {
				t.Fatal(err)
			}

			env := sanitizedBaseEnv(
				"GC_CITY_PATH="+cityPath,
				"GC_BIN="+refusingGC,
				"PATH="+strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)),
			)
			_, stderr, err := runGCBeadsBdCommand(t, env, gcBeadsBdScriptPath(cityPath), tc.op)
			if err == nil {
				t.Fatalf("gc-beads-bd %s succeeded, want it to fail with the helper's refusal:\n%s", tc.op, stderr)
			}
			for _, want := range []string{tc.failure, helperError} {
				if !strings.Contains(stderr, want) {
					t.Errorf("gc-beads-bd %s stderr is missing %q:\n%s", tc.op, want, stderr)
				}
			}
		})
	}
}

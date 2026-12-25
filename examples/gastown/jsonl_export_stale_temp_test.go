//go:build unix

package gastown_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These fixtures use the existing scope/store doubles and the real exporter
// and Git. Only the export boundary is wrapped to observe -o or stop a writer.
type staleTempFixture struct {
	archiveMaintenanceFixture
	record string
}

func newStaleTempFixture(t *testing.T) staleTempFixture {
	t.Helper()
	f := staleTempFixture{archiveMaintenanceFixture: newArchiveMaintenanceFixture(t, 2, 2), record: filepath.Join(t.TempDir(), "output-path")}
	// Complete the legacy-layout migration before fault injection. Killing a
	// git-mv migration would otherwise make the next run discard the failed
	// scope, hiding temporary-file leakage behind an unrelated recovery path.
	if out, err := f.run(t); err != nil {
		t.Fatalf("preparing current-format archive: %v\n%s", err, out)
	}
	f.env["TEMP_OUTPUT_RECORD"] = f.record
	f.env["TEMP_EXPORT_MODE"] = "normal"
	f.env["GC_ORDER_OUTCOME_FILE"] = filepath.Join(t.TempDir(), "outcome.json")
	f.env["TEMP_OUTCOME_WRITES"] = filepath.Join(t.TempDir(), "outcome-writes")
	f.env["TEMP_MKTEMP_RECORD"] = filepath.Join(t.TempDir(), "mktemp-paths")
	for _, program := range []string{"jq", "mktemp"} {
		programPath, err := exec.LookPath(program)
		if err != nil {
			t.Fatal(err)
		}
		var observer string
		if program == "jq" {
			observer = `previous=""
for arg in "$@"; do
    if [ "$previous" = --arg ] && [ "$arg" = outcome ]; then
        printf 'write\n' >> "$TEMP_OUTCOME_WRITES"
    fi
    previous="$arg"
done
exec ` + fmt.Sprintf("%q", programPath) + ` "$@"
`
		} else {
			observer = `for arg in "$@"; do
    case "$arg" in
        "$GC_JSONL_ARCHIVE_REPO"/.jsonl-export.tmp.*)
            if [ "${TEMP_FAIL_RUN_DIR:-0}" = 1 ]; then
                echo 'fixture run directory allocation failed' >&2
                exit 67
            fi
            ;;
    esac
done
path=$(` + fmt.Sprintf("%q", programPath) + ` "$@") || exit $?
printf '%s\n' "$path" >> "$TEMP_MKTEMP_RECORD"
printf '%s\n' "$path"
`
		}
		writeExecutable(t, filepath.Join(f.binDir, program), "#!/bin/sh\n"+observer)
	}
	body, err := os.ReadFile(filepath.Join(f.binDir, "gc"))
	if err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(f.binDir, "gc-original"), string(body))
	writeExecutable(t, filepath.Join(f.binDir, "gc"), `#!/bin/sh
if [ "${1:-}" = bd ]; then
    output=""
    exporting=false
    previous=""
    for arg in "$@"; do
        [ "$arg" != export ] || exporting=true
        if [ "$previous" = -o ]; then output="$arg"; fi
        previous="$arg"
    done
    if "$exporting" && [ -n "$output" ]; then
        printf '%s\n' "$output" > "$TEMP_OUTPUT_RECORD"
        case "$TEMP_EXPORT_MODE" in
            fail) echo 'fixture export failure' >&2; exit 42 ;;
            block)
                printf 'partial owned output\n' > "$output"
                sibling="$(dirname "$output")/.~$(basename "$output").12345"
                printf 'partial owned atomic sibling\n' > "$sibling"
                printf '%s\n' "$output" >&3
                exec sleep 3600
                ;;
        esac
    fi
fi
exec "$(dirname "$0")/gc-original" "$@"
`)
	return f
}

func staleTempWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func staleTempAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("temporary path still exists: %s (stat: %v)", path, err)
	}
}

func staleTempBytes(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Errorf("protected fixture changed at %s: read error=%v", path, err)
	}
}

func staleTempDiagnosticLines(stderr, name string) int {
	count := 0
	for _, line := range strings.Split(stderr, "\n") {
		if strings.Contains(line, name) {
			count++
		}
	}
	return count
}

func staleTempAge(t *testing.T, path string, age time.Duration) {
	t.Helper()
	stamp := time.Now().Add(-age)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func (f staleTempFixture) oldDirectory(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(f.archiveRepo, name)
	staleTempWrite(t, filepath.Join(path, "untracked"), name+" preserved\n")
	staleTempAge(t, path, 61*time.Minute)
	return path
}

func (f staleTempFixture) successfulRun(t *testing.T) {
	t.Helper()
	if out, err := f.run(t); err != nil || strings.Contains(out, ", failed:") {
		t.Fatalf("export failed: %v\n%s", err, out)
	}
}

func (f staleTempFixture) recordedOutput(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile(f.record)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(body), "\n")
}

func (f staleTempFixture) assertRunDirectory(t *testing.T, output string) string {
	t.Helper()
	dir := filepath.Dir(output)
	if filepath.Dir(dir) != f.archiveRepo || !strings.HasPrefix(filepath.Base(dir), ".jsonl-export.tmp.") {
		t.Errorf("bd -o directory = %s, want an archive-root .jsonl-export.tmp.* directory outside staged scopes", dir)
	}
	if !strings.HasPrefix(filepath.Base(output), "export.jsonl.tmp.") {
		t.Errorf("unexpected raw export temporary filename: %s", filepath.Base(output))
	}
	return dir
}

func (f staleTempFixture) assertNoTempHistory(t *testing.T) {
	t.Helper()
	history := runGitOut(t, f.archiveRepo, "log", "--all", "--format=", "--name-only")
	for _, line := range strings.Split(history, "\n") {
		for _, pattern := range []string{"export.jsonl.tmp.", "issues.jsonl.tmp.", ".~export.jsonl.tmp.", ".jsonl-export.tmp."} {
			if strings.Contains(line, pattern) {
				t.Errorf("temporary path entered an archive snapshot: %s", line)
			}
		}
	}
}

// runDirTempNames are the three temp names the exporter and bd create. They
// match the legacy scope-temp globs even when they sit inside a run directory.
func runDirTempNames(suffix string) []string {
	return []string{"export.jsonl.tmp." + suffix, "issues.jsonl.tmp." + suffix, ".~export.jsonl.tmp." + suffix + ".12345"}
}

// macOS /bin/bash 3.2 cannot parse process substitution in POSIX mode, and
// Linux (bash 5) accepts it there, so the Mac lane is the only one to notice.
func TestJsonlExportScriptHasNoProcessSubstitution(t *testing.T) {
	body, err := os.ReadFile(coreScriptPath("jsonl-export.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if strings.Contains(line, "<(") || strings.Contains(line, ">(") {
			t.Errorf("jsonl-export.sh:%d uses process substitution, a syntax error under bash 3.2 in POSIX mode; read the list through a file instead: %s", i+1, strings.TrimSpace(line))
		}
	}
}

func TestJsonlExportStaleTempSweepRemovesUntrackedLegacyTemps(t *testing.T) {
	f := newStaleTempFixture(t)
	staleTempWrite(t, filepath.Join(f.archiveRepo, ".gitignore"), "beads/export.jsonl.tmp.IGNORED\n")
	paths := []string{"beads/export.jsonl.tmp.AAAAAA", "beads/issues.jsonl.tmp.BBBBBB", "beads/.~export.jsonl.tmp.CCCCCC.12345", "beads/export.jsonl.tmp.IGNORED", "beads/issues.jsonl.tmp.space name", "beads/export.jsonl.tmp.line\nbreak"}
	for _, path := range paths {
		staleTempWrite(t, filepath.Join(f.archiveRepo, path), "legacy residue\n")
	}
	f.successfulRun(t)
	for _, path := range paths {
		staleTempAbsent(t, filepath.Join(f.archiveRepo, path))
	}
	f.assertNoTempHistory(t)
}

func TestJsonlExportStaleTempSweepKeepsTrackedAndLookalikes(t *testing.T) {
	f := newStaleTempFixture(t)
	tracked := "beads/export.jsonl.tmp.TRACKD"
	staleTempWrite(t, filepath.Join(f.archiveRepo, tracked), "tracked placeholder\n")
	runGit(t, f.archiveRepo, "add", "--", tracked)
	runGit(t, f.archiveRepo, "commit", "-qm", "tracked residual")
	outside := filepath.Join(t.TempDir(), "export.jsonl.tmp.OUTSID")
	controls := []string{tracked, "beads/export.jsonl.tmp.DIRDIR/child", "export.jsonl.tmp.ROOT00", "beads/deeper/issues.jsonl.tmp.DEEP00", "beads/export.jsonl.tmp", "beads/issues.jsonl.bak", ".git/export.jsonl.tmp.GIT000"}
	for _, path := range controls[1:] {
		staleTempWrite(t, filepath.Join(f.archiveRepo, path), path+" preserved\n")
	}
	staleTempWrite(t, outside, "outside target preserved\n")
	link := filepath.Join(f.archiveRepo, "beads", "export.jsonl.tmp.SYMLNK")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(f.archiveRepo, "beads", "issues.jsonl.tmp.FIFO00")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	// Git cannot stage a FIFO. Ignore it for the unchanged staging operation;
	// the sweep must still consider ignored untracked paths and preserve it.
	staleTempWrite(t, filepath.Join(f.archiveRepo, ".git", "info", "exclude"), "beads/issues.jsonl.tmp.FIFO00\n")
	leftover := filepath.Join(f.archiveRepo, "beads", "export.jsonl.tmp.REMOVE")
	staleTempWrite(t, leftover, "genuine leftover\n")
	f.successfulRun(t)
	staleTempAbsent(t, leftover)
	staleTempBytes(t, filepath.Join(f.archiveRepo, tracked), "tracked placeholder\n")
	for _, path := range controls[1:] {
		staleTempBytes(t, filepath.Join(f.archiveRepo, path), path+" preserved\n")
	}
	staleTempBytes(t, outside, "outside target preserved\n")
	if target, err := os.Readlink(link); err != nil || target != outside {
		t.Error("legacy cleanup removed or changed a symlink")
	}
	if info, err := os.Lstat(fifo); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Error("legacy cleanup removed a non-regular candidate")
	}
}

func TestJsonlExportStaleTempRunDirSweepHonorsAge(t *testing.T) {
	f := newStaleTempFixture(t)
	old := f.oldDirectory(t, ".jsonl-export.tmp.OLD000")
	young := f.oldDirectory(t, ".jsonl-export.tmp.NEW000")
	// A live run's temps carry the legacy names; the legacy sweep must not reach them.
	liveTemps := runDirTempNames("LIVE00")
	for _, name := range liveTemps {
		staleTempWrite(t, filepath.Join(young, name), name+" live\n")
	}
	staleTempAge(t, young, 59*time.Minute)
	outside := filepath.Join(t.TempDir(), "outside")
	staleTempWrite(t, filepath.Join(outside, "child"), "outside directory preserved\n")
	staleTempAge(t, outside, 61*time.Minute)
	nested := filepath.Join(f.archiveRepo, "beads", ".jsonl-export.tmp.NESTED")
	staleTempWrite(t, filepath.Join(nested, "child"), "nested directory preserved\n")
	staleTempAge(t, nested, 61*time.Minute)
	link := filepath.Join(f.archiveRepo, ".jsonl-export.tmp.LINK00")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	regular := filepath.Join(f.archiveRepo, ".jsonl-export.tmp.FILE00")
	staleTempWrite(t, regular, "regular file preserved\n")
	staleTempAge(t, regular, 61*time.Minute)
	f.successfulRun(t)
	staleTempAbsent(t, old)
	staleTempBytes(t, filepath.Join(young, "untracked"), ".jsonl-export.tmp.NEW000 preserved\n")
	for _, name := range liveTemps {
		staleTempBytes(t, filepath.Join(young, name), name+" live\n")
	}
	staleTempBytes(t, regular, "regular file preserved\n")
	staleTempBytes(t, filepath.Join(outside, "child"), "outside directory preserved\n")
	staleTempBytes(t, filepath.Join(nested, "child"), "nested directory preserved\n")
	if target, err := os.Readlink(link); err != nil || target != outside {
		t.Error("run-directory sweep removed or followed a symlink")
	}
}

func TestJsonlExportStaleTempRunDirSweepFollowsSymlinkedArchiveRoot(t *testing.T) {
	f := newStaleTempFixture(t)
	old := f.oldDirectory(t, ".jsonl-export.tmp.OLD000")
	young := f.oldDirectory(t, ".jsonl-export.tmp.NEW000")
	staleTempAge(t, young, 59*time.Minute)
	outside := filepath.Join(t.TempDir(), "outside")
	staleTempWrite(t, filepath.Join(outside, "child"), "outside directory preserved\n")
	staleTempAge(t, outside, 61*time.Minute)
	link := filepath.Join(f.archiveRepo, ".jsonl-export.tmp.LINK00")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "archive-link")
	if err := os.Symlink(f.archiveRepo, root); err != nil {
		t.Fatal(err)
	}
	f.env["GC_JSONL_ARCHIVE_REPO"] = root
	f.successfulRun(t)
	staleTempAbsent(t, old)
	staleTempBytes(t, filepath.Join(young, "untracked"), ".jsonl-export.tmp.NEW000 preserved\n")
	staleTempBytes(t, filepath.Join(outside, "child"), "outside directory preserved\n")
	if target, err := os.Readlink(link); err != nil || target != outside {
		t.Error("run-directory sweep removed or followed a symlink inside the archive")
	}
}

func TestJsonlExportStaleTempRunDirWithTrackedPathIsRetained(t *testing.T) {
	t.Run("committed-and-staged", func(t *testing.T) {
		f := newStaleTempFixture(t)
		dirs := []string{".jsonl-export.tmp.TRKDIR", ".jsonl-export.tmp.STAGED"}
		for i, dir := range dirs {
			staleTempWrite(t, filepath.Join(f.archiveRepo, dir, "indexed"), dir+" indexed\n")
			runGit(t, f.archiveRepo, "add", "--", dir+"/indexed")
			for _, name := range runDirTempNames("KEPT00") {
				staleTempWrite(t, filepath.Join(f.archiveRepo, dir, name), dir+"/"+name+" preserved\n")
			}
			if i == 0 {
				runGit(t, f.archiveRepo, "commit", "-qm", "protect committed run directory")
			}
			f.oldDirectory(t, dir)
		}
		before := f.head(t)
		index := map[string]string{}
		untracked := map[string]string{}
		for _, dir := range dirs {
			index[dir] = runGitOut(t, f.archiveRepo, "ls-files", "-z", "--", ":(literal)"+dir)
			untracked[dir] = runGitOut(t, f.archiveRepo, "ls-files", "--others", "-z", "--", ":(literal)"+dir)
		}
		gone := f.oldDirectory(t, ".jsonl-export.tmp.GONE00")
		stdout, stderr, err := f.runSeparate(t)
		if err != nil || strings.Contains(stdout, ", failed:") {
			t.Fatalf("protected-directory export failed: %v\n%s", err, stderr)
		}
		staleTempAbsent(t, gone)
		history := runGitOut(t, f.archiveRepo, "log", before+"..HEAD", "--format=", "--name-only", "-z")
		for _, dir := range dirs {
			staleTempBytes(t, filepath.Join(f.archiveRepo, dir, "indexed"), dir+" indexed\n")
			staleTempBytes(t, filepath.Join(f.archiveRepo, dir, "untracked"), dir+" preserved\n")
			for _, name := range runDirTempNames("KEPT00") {
				staleTempBytes(t, filepath.Join(f.archiveRepo, dir, name), dir+"/"+name+" preserved\n")
			}
			if got := runGitOut(t, f.archiveRepo, "ls-files", "-z", "--", ":(literal)"+dir); got != index[dir] {
				t.Errorf("retained directory %s changed index membership", dir)
			}
			for _, path := range strings.Split(untracked[dir], "\x00") {
				if path != "" && strings.Contains(history, path) {
					t.Errorf("pre-run untracked protected path entered new history: %s", path)
				}
			}
			if staleTempDiagnosticLines(stderr, dir) != 1 {
				t.Errorf("retained directory %s must have one naming diagnostic\nstderr:\n%s", dir, stderr)
			}
		}
	})
	t.Run("probe-failure", func(t *testing.T) {
		f := newStaleTempFixture(t)
		stdout, baselineStderr, err := f.runSeparate(t)
		if err != nil || strings.Contains(stdout, ", failed:") {
			t.Fatalf("preparing probe control failed: %v\n%s", err, baselineStderr)
		}
		old := f.oldDirectory(t, ".jsonl-export.tmp.PROBEF")
		legacy := filepath.Join(f.archiveRepo, "beads", "export.jsonl.tmp.PROBEF")
		staleTempWrite(t, legacy, "probe failure preserves legacy\n")
		writeExecutable(t, filepath.Join(f.binDir, "git"), fmt.Sprintf(`#!/bin/sh
for arg in "$@"; do
    if [ "$arg" = ls-files ]; then echo 'fixture git probe failed' >&2; exit 41; fi
done
exec %q "$@"
`, lookPathGit(t)))
		stdout, stderr, err := f.runSeparate(t)
		if err != nil || strings.Contains(stdout, ", failed:") {
			t.Fatalf("sweep probe failure must not fail export: %v\n%s", err, stderr)
		}
		staleTempBytes(t, filepath.Join(old, "untracked"), ".jsonl-export.tmp.PROBEF preserved\n")
		staleTempBytes(t, legacy, "probe failure preserves legacy\n")
		// Compare against a normal run rather than imposing diagnostic wording.
		// The subordinate Git error is distinct from the two sweep diagnostics.
		baseline := map[string]int{}
		for _, line := range strings.Split(baselineStderr, "\n") {
			baseline[line]++
		}
		warnings := 0
		for _, line := range strings.Split(stderr, "\n") {
			if line == "" || line == "fixture git probe failed" {
				continue
			}
			if baseline[line] > 0 {
				baseline[line]--
				continue
			}
			warnings++
		}
		if warnings != 2 {
			t.Errorf("failed probes need one diagnostic per skipped sweep, got %d\n%s", warnings, stderr)
		}
	})
}

// stopWriter waits on an inherited pipe written only after bd has created its
// partial output and atomic sibling. The deadline is a watchdog, not readiness.
func (f staleTempFixture) stopWriter(t *testing.T, signal syscall.Signal) (string, error) {
	t.Helper()
	f.env["TEMP_EXPORT_MODE"] = "block"
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pr.Close() }()
	cmd := scriptCmd("", coreScriptPath("jsonl-export.sh"), f.env)
	cmd.ExtraFiles = []*os.File{pw}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		t.Fatal(err)
	}
	_ = pw.Close()
	kill := func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	finished := false
	defer func() {
		if !finished {
			kill()
			_ = cmd.Wait()
		}
	}()
	watchdog := time.AfterFunc(30*time.Second, kill)
	defer watchdog.Stop()
	ready, readErr := bufio.NewReader(pr).ReadString('\n')
	if readErr != nil || ready == "" {
		kill()
		err := cmd.Wait()
		finished = true
		t.Fatalf("export never reached its writer: %v, wait=%v\n%s", readErr, err, output.String())
	}
	if err := syscall.Kill(-cmd.Process.Pid, signal); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	finished = true
	f.env["TEMP_EXPORT_MODE"] = "normal"
	return output.String(), err
}

func TestJsonlExportStaleTempNoTempReachesAnySnapshot(t *testing.T) {
	f := newStaleTempFixture(t)
	if _, err := f.stopWriter(t, syscall.SIGKILL); err == nil {
		t.Fatal("killed exporter unexpectedly succeeded")
	}
	f.successfulRun(t)
	f.assertNoTempHistory(t)
}

func TestJsonlExportStaleTempExitCleansRunDir(t *testing.T) {
	for _, mode := range []string{"normal", "fail", "cleanup-failure", "allocation-failure"} {
		t.Run(mode, func(t *testing.T) {
			f := newStaleTempFixture(t)
			beforeTree := runGitOut(t, f.archiveRepo, "rev-parse", "HEAD^{tree}")
			if mode == "fail" {
				f.env["TEMP_EXPORT_MODE"] = "fail"
			}
			if mode == "allocation-failure" {
				f.env["TEMP_FAIL_RUN_DIR"] = "1"
				before, err := os.ReadFile(filepath.Join(f.archiveRepo, "beads", "issues.jsonl"))
				if err != nil {
					t.Fatal(err)
				}
				stdout, stderr, err := f.runSeparate(t)
				if err == nil || strings.Contains(stdout+stderr, "unbound variable") {
					t.Error("allocation failure must fail without an uninitialized cleanup pointer")
				}
				staleTempBytes(t, filepath.Join(f.archiveRepo, "beads", "issues.jsonl"), string(before))
				if got := runGitOut(t, f.archiveRepo, "rev-parse", "HEAD^{tree}"); got != beforeTree {
					t.Error("allocation failure changed the committed archive tree")
				}
				return
			}
			if mode == "cleanup-failure" {
				f.env["TEMP_RM_RECORD"] = filepath.Join(t.TempDir(), "cleanup-attempts")
				writeExecutable(t, filepath.Join(f.binDir, "rm"), `#!/bin/sh
for arg in "$@"; do
    case "$arg" in
        "$GC_JSONL_ARCHIVE_REPO"/.jsonl-export.tmp.*)
            printf 'attempt\n' >> "$TEMP_RM_RECORD"
            exit 61
            ;;
    esac
done
exec /bin/rm "$@"
`)
			}
			_, stderr, err := f.runSeparate(t)
			// Export failure is intentionally a skipped scope, exit 0 on the
			// base; cleanup failure must not turn that policy into a hard error.
			if err != nil {
				t.Fatalf("cleanup changed the baseline exit status: %v\n%s", err, stderr)
			}
			dir := f.assertRunDirectory(t, f.recordedOutput(t))
			if mode == "cleanup-failure" {
				staleTempBytes(t, f.env["TEMP_RM_RECORD"], "attempt\n")
				if staleTempDiagnosticLines(stderr, filepath.Base(dir)) != 1 {
					t.Errorf("failed removal must emit one naming diagnostic\n%s", stderr)
				}
			} else {
				staleTempAbsent(t, dir)
			}
			if mode == "normal" {
				if got := runGitOut(t, f.archiveRepo, "rev-parse", "HEAD^{tree}"); got != beforeTree {
					t.Error("normal export changed the already-exported snapshot tree for identical input")
				}
				body, err := os.ReadFile(f.env["TEMP_MKTEMP_RECORD"])
				if err != nil {
					t.Fatal(err)
				}
				seen := map[string]bool{}
				for _, path := range strings.Split(strings.TrimSpace(string(body)), "\n") {
					for _, pattern := range []string{"export.jsonl.tmp.", "issues.jsonl.tmp."} {
						if strings.HasPrefix(filepath.Base(path), pattern) {
							seen[pattern] = true
							if filepath.Dir(path) != dir {
								t.Error("raw and filtered temporary files must share the run directory")
							}
						}
					}
				}
				if len(seen) != 2 {
					t.Error("normal export did not exercise both raw and filtered temporary files")
				}
			}
			if mode == "fail" {
				outcome := readStateObject(t, f.env["GC_ORDER_OUTCOME_FILE"])
				if outcome["outcome"] != "skipped" {
					t.Errorf("failed export lost skipped order outcome: %v", outcome)
				}
				staleTempBytes(t, f.env["TEMP_OUTCOME_WRITES"], "write\n")
			}
		})
	}
}

func TestJsonlExportStaleTempSignalsCleanRunDir(t *testing.T) {
	for _, tc := range []struct {
		name   string
		signal syscall.Signal
		status int
	}{{"TERM", syscall.SIGTERM, 143}, {"INT", syscall.SIGINT, 130}, {"HUP", syscall.SIGHUP, 129}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStaleTempFixture(t)
			// Establish an existing partial outcome before the blocked export,
			// so EXIT must preserve and write the order declaration once.
			f.env["FAKE_RIG_LIST_FAIL"] = "1"
			out, err := f.stopWriter(t, tc.signal)
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != tc.status {
				t.Errorf("%s status = %v, want %d\n%s", tc.name, err, tc.status, out)
			}
			dir := f.assertRunDirectory(t, f.recordedOutput(t))
			staleTempAbsent(t, dir)
			body, err := os.ReadFile(f.env["GC_ORDER_OUTCOME_FILE"])
			var outcome struct {
				Outcome string `json:"outcome"`
				Scopes  []struct {
					Scope string `json:"scope"`
				} `json:"scopes"`
			}
			if err != nil || json.Unmarshal(body, &outcome) != nil || outcome.Outcome != "partial" || len(outcome.Scopes) != 1 || outcome.Scopes[0].Scope != "rigs" {
				t.Error("signal EXIT lost the expected valid partial order outcome")
			}
			staleTempBytes(t, f.env["TEMP_OUTCOME_WRITES"], "write\n")
		})
	}
}

func TestJsonlExportStaleTempKillLeavesDirAndNextRunRecovers(t *testing.T) {
	f := newStaleTempFixture(t)
	if _, err := f.stopWriter(t, syscall.SIGKILL); err == nil {
		t.Fatal("SIGKILL unexpectedly succeeded")
	}
	dir := f.assertRunDirectory(t, f.recordedOutput(t))
	staleTempBytes(t, f.recordedOutput(t), "partial owned output\n")
	f.successfulRun(t)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Error("young SIGKILL residue must survive the next export")
	}
	// Only paths in this owned synthetic archive are aged, including on RED.
	staleTempAge(t, dir, 61*time.Minute)
	f.successfulRun(t)
	staleTempAbsent(t, dir)
	f.assertNoTempHistory(t)
}

func TestJsonlExportStaleTempBdAtomicSiblingIsCleaned(t *testing.T) {
	f := newStaleTempFixture(t)
	if _, err := f.stopWriter(t, syscall.SIGKILL); err == nil {
		t.Fatal("SIGKILL unexpectedly succeeded")
	}
	output := f.recordedOutput(t)
	dir := f.assertRunDirectory(t, output)
	sibling := filepath.Join(dir, ".~"+filepath.Base(output)+".12345")
	staleTempBytes(t, sibling, "partial owned atomic sibling\n")
	legacy := filepath.Join(f.archiveRepo, "beads", ".~export.jsonl.tmp.LEGACY.67890")
	staleTempWrite(t, legacy, "legacy atomic sibling\n")
	staleTempAge(t, dir, 61*time.Minute)
	f.successfulRun(t)
	staleTempAbsent(t, dir)
	staleTempAbsent(t, sibling)
	staleTempAbsent(t, legacy)
	f.assertNoTempHistory(t)
}

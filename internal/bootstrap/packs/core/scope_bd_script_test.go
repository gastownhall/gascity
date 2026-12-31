//go:build unix

package core

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestScopeBdEachChunkPassesIDsAfterDoubleDash runs scope_bd_each_chunk
// against a fake gc: every chunk reaches gc bd as `<verb> [flags...] --json
// -- <ids...>`, so an id is never read as a flag or a gc scope flag.
func TestScopeBdEachChunkPassesIDsAfterDoubleDash(t *testing.T) {
	script, err := filepath.Abs("assets/scripts/scope_bd.sh")
	if err != nil {
		t.Fatal(err)
	}
	binDir, logPath := fakeGCBin(t, `echo '[]'`+"\n")
	city := t.TempDir()
	ids := filepath.Join(t.TempDir(), "ids")
	if err := os.WriteFile(ids, []byte("gc-1\ngc-2\ngc-3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", `. "$1"; scope_select city; scope_bd_each_chunk 2 "$2" close --force --reason "stale wisp"; scope_select rig fe; scope_bd_each_chunk 5 "$2" update --set-metadata a=b`, "_", script, ids)
	cmd.Env = append(os.Environ(), "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"), "CITY_ABS="+city)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("scope_bd_each_chunk: %v\n%s", err, out)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := []string{
		"gc bd --city " + city + " close --force --reason stale wisp --json -- gc-1 gc-2",
		"gc bd --city " + city + " close --force --reason stale wisp --json -- gc-3",
		"gc bd --city " + city + " --rig fe update --set-metadata a=b --json -- gc-1 gc-2 gc-3",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("gc calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// echoAppliedGC is a fake gc body that answers every id after -- as applied.
const echoAppliedGC = `seen=0; out='['; sep=''
for a in "$@"; do
  if [ "$seen" = 1 ]; then out="$out$sep{\"id\":\"$a\"}"; sep=','; fi
  [ "$a" = "--" ] && seen=1
done
printf '%s]\n' "$out"
`

// runScopeBdEachChunk sources scope_bd.sh in bash with binDir's fake gc first
// on PATH, selects the city scope of city, runs scope_bd_each_chunk with args
// over ids, and returns its stdout (the counts it left) and stderr.
func runScopeBdEachChunk(t *testing.T, binDir, city, prelude string, ids []string, args ...string) (string, string) {
	t.Helper()
	script, err := filepath.Abs("assets/scripts/scope_bd.sh")
	if err != nil {
		t.Fatal(err)
	}
	idsFile := filepath.Join(t.TempDir(), "ids")
	if err := os.WriteFile(idsFile, []byte(strings.Join(ids, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := prelude + `
. "$1"; scope_select city; shift; ids="$1"; shift
scope_bd_each_chunk "$1" "$ids" "${@:2}"
printf 'ok=%s failed=%s ids=%s\n' "$SCOPE_CHUNK_OK" "$SCOPE_CHUNK_FAILED" "$SCOPE_CHUNK_FAILED_IDS"`
	argv := append([]string{"-c", body, "_", script, idsFile}, args...)
	cmd := exec.Command("bash", argv...)
	cmd.Env = append(os.Environ(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"), "CITY_ABS="+city)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("scope_bd_each_chunk: %v\n%s%s", err, stdout.String(), stderr.String())
	}
	return strings.TrimSpace(stdout.String()), stderr.String()
}

// TestScopeBdEachChunkSkipsNonBeadIDs: an id holding '/' or '@', or starting
// with '-', is left out of every chunk with a one-line note on stderr and
// counted as failed; the rest of its chunk still runs.
func TestScopeBdEachChunkSkipsNonBeadIDs(t *testing.T) {
	binDir, logPath := fakeGCBin(t, echoAppliedGC)
	city := t.TempDir()
	ids := []string{"gc-1", "-a", "gc-2", "a/b", "a@b", "gc-3", "--a=b"}
	counts, stderr := runScopeBdEachChunk(t, binDir, city, "", ids, "2", "close", "--reason", "r")
	if want := "ok=3 failed=4 ids=-a a/b a@b --a=b"; counts != want {
		t.Errorf("counts = %q, want %q", counts, want)
	}
	notes := strings.Split(strings.TrimSpace(stderr), "\n")
	if len(notes) != 4 {
		t.Errorf("stderr = %q, want one note per skipped id", stderr)
	}
	for i, id := range []string{"-a", "a/b", "a@b", "--a=b"} {
		if i < len(notes) && notes[i] != "scope_bd_each_chunk: skipping "+id+": not a bead id" {
			t.Errorf("stderr line %d = %q, want the note for %s", i, notes[i], id)
		}
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.TrimSpace(string(data))
	want := "gc bd --city " + city + " close --reason r --json -- gc-1 gc-2\n" +
		"gc bd --city " + city + " close --reason r --json -- gc-3"
	if got != want {
		t.Errorf("gc calls:\n%s\nwant:\n%s", got, want)
	}
}

// TestScopeBdEachChunkCountsAppliedIDsUnderPipefail: with the caller's
// pipefail set and a reply larger than a pipe buffer (200 ids of 400-odd
// bytes), every id bd applied is counted applied, the first ones included.
func TestScopeBdEachChunkCountsAppliedIDsUnderPipefail(t *testing.T) {
	binDir, _ := fakeGCBin(t, echoAppliedGC)
	ids := make([]string, 200)
	for i := range ids {
		ids[i] = fmt.Sprintf("gc-%03d-%s", i, strings.Repeat("a", 400))
	}
	counts, _ := runScopeBdEachChunk(t, binDir, t.TempDir(), "set -o pipefail", ids,
		"5000", "close", "--reason", "r")
	if want := "ok=200 failed=0 ids="; counts != want {
		t.Errorf("counts = %.200q, want %q", counts, want)
	}
}

// TestScopeBdEachChunkRecordsWhyItSkipped: each skipped id's reason is in
// SCOPE_CHUNK_ERRORS, which the reaper's anomaly reports, as well as on
// stderr.
func TestScopeBdEachChunkRecordsWhyItSkipped(t *testing.T) {
	binDir, _ := fakeGCBin(t, echoAppliedGC)
	errorsFile := filepath.Join(t.TempDir(), "errors")
	prelude := `trap 'printf "%s" "$SCOPE_CHUNK_ERRORS" > "` + errorsFile + `"' EXIT`
	runScopeBdEachChunk(t, binDir, t.TempDir(), prelude, []string{"gc-1", "a/b", "-a", "gc-2"},
		"5", "close", "--reason", "r")
	data, err := os.ReadFile(errorsFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a/b", "-a"} {
		if want := id + ": not a bead id\n"; !strings.Contains(string(data), want) {
			t.Errorf("SCOPE_CHUNK_ERRORS = %q, want it to carry %q", data, want)
		}
	}
	if strings.Contains(string(data), "gc-1") || strings.Contains(string(data), "gc-2") {
		t.Errorf("SCOPE_CHUNK_ERRORS = %q names an applied id", data)
	}
}

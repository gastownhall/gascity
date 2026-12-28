//go:build unix

package core

import (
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
	if err := os.WriteFile(ids, []byte("gc-1\n--rig=other\ngc-3\n"), 0o644); err != nil {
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
		"gc bd --city " + city + " close --force --reason stale wisp --json -- gc-1 --rig=other",
		"gc bd --city " + city + " close --force --reason stale wisp --json -- gc-3",
		"gc bd --city " + city + " --rig fe update --set-metadata a=b --json -- gc-1 --rig=other gc-3",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("gc calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

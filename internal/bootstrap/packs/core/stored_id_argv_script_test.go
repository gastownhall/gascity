//go:build unix

package core

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// flagShapedStoredIDs are bead ids, as a store could return them, that bd
// would read as one of its root flags if they arrived before --.
var flagShapedStoredIDs = []string{"--db=/tmp/x", "-C/tmp/x", "-C", "--global", "--scope=x", "--remote=x"}

// argvRecordingGC writes a fake gc that records each call's argv one
// argument per line (a call starts with a "\x1e" line) and answers as body
// says. It returns the bin dir and the log path.
func argvRecordingGC(t *testing.T, body string) (binDir, logPath string) {
	t.Helper()
	binDir = t.TempDir()
	logPath = filepath.Join(binDir, "argv.log")
	script := "#!/bin/sh\n{ printf '\\036\\n'; for a in \"$@\"; do printf '%s\\n' \"$a\"; done; } >> " + logPath + "\n" + body
	if err := os.WriteFile(filepath.Join(binDir, "gc"), []byte(script), 0o755); err != nil { //nolint:gosec // test fixture must be executable
		t.Fatalf("write fake gc: %v", err)
	}
	return binDir, logPath
}

// recordedCalls reads argvRecordingGC's log back as one argv per call.
func recordedCalls(t *testing.T, logPath string) [][]string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read gc log: %v", err)
	}
	var calls [][]string
	for _, call := range strings.Split(string(data), "\x1e\n")[1:] {
		calls = append(calls, strings.Split(strings.TrimSuffix(call, "\n"), "\n"))
	}
	return calls
}

// TestCrossRigDepsPassesStoredIDsAfterDoubleDash: ids are passed after -- so
// bd never reads one as a flag, even when a stored id looks like one.
func TestCrossRigDepsPassesStoredIDsAfterDoubleDash(t *testing.T) {
	for _, id := range flagShapedStoredIDs {
		t.Run(id, func(t *testing.T) {
			binDir, logPath := argvRecordingGC(t, `case "$1 $2" in
"bd query") printf '[{"id":"`+id+`","status":"closed"}]\n' ;;
"rig list") printf '{"rigs":[]}\n' ;;
"bd dep") [ "$3" = list ] && printf '[{"id":"external:dep-1"}]\n' ;;
esac
exit 0
`)
			out, err := runCrossRigDeps(t, binDir)
			if err != nil {
				t.Fatalf("cross-rig-deps.sh failed: %v\n%s", err, out)
			}
			verbs := map[string]bool{}
			for _, argv := range recordedCalls(t, logPath) {
				if len(argv) < 3 || argv[0] != "bd" || argv[1] != "dep" {
					continue
				}
				verbs[argv[2]] = true
				sep := slices.Index(argv, "--")
				if sep < 0 {
					t.Errorf("gc %q passes ids without --", argv)
					continue
				}
				if slices.Contains(argv[:sep], id) {
					t.Errorf("gc %q has the stored id %q before --", argv, id)
				}
				if argv[2] == "list" && !slices.Equal(argv[sep+1:], []string{id}) {
					t.Errorf("gc %q: want exactly the stored id %q after --", argv, id)
				}
				if argv[2] != "list" && !slices.Equal(argv[sep+1:], []string{"external:dep-1", "external:" + id}) {
					t.Errorf("gc %q: want the two literal ids after --", argv)
				}
			}
			for _, verb := range []string{"list", "remove", "add"} {
				if !verbs[verb] {
					t.Errorf("no gc bd dep %s call was made", verb)
				}
			}
		})
	}
}

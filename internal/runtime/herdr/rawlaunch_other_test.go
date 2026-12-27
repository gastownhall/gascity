//go:build !windows

package herdr

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// rawLaunchTyped reports whether the fake's call log shows a raw launch typed
// into pane %5 the way launchRaw types one on this platform.
func rawLaunchTyped(calls string) bool {
	return strings.Contains(calls, "pane run %5 exec /bin/sh -c ")
}

// Decode only the outer sh -c layer; assert the composed script exactly.
func assertRawLaunchCommand(t *testing.T, _ string, calls, want string) {
	t.Helper()
	for _, line := range strings.Split(calls, "\n") {
		if text, ok := strings.CutPrefix(line, "pane run %5 exec /bin/sh -c "); ok {
			if argv := shellquote.Split(text); len(argv) == 1 && argv[0] == want {
				return
			}
		}
	}
	t.Fatalf("raw launch did not run %q:\n%s", want, calls)
}

func TestClaudeSystemPromptFileSuffixSurvivesTheLaunchShell(t *testing.T) {
	for _, name := range []string{"plain", "with space", "O'Neil", "O’Neil", "‘quoted’", `double"quote`, "& ; $ ( )", `O'Neil’s "Files" $HOME`} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), name)
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "startup-prompt.md")
			cmd, err := runtime.ShellCommandContext(context.Background(), withSystemPromptFile("printf '%s\\n'", path))
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.Output()
			if want := "--append-system-prompt-file\n" + path + "\n"; err != nil || string(out) != want {
				t.Fatalf("shell stdout = %q, %v; want %q", out, err, want)
			}
		})
	}
}

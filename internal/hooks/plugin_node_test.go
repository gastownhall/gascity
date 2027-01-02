package hooks

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// TestProviderPluginNodeSuite executes the provider plugin suites under node so
// the embedded plugins are exercised as their provider loads them, not just
// string-matched. Each suite drives a fake gc through GC_BIN.
//
// opencode_plugin.test.mjs covers the OpenCode and MiMo Code plugins. It pins
// the system-prompt shape the transform produces: the cached prime stays
// attached to system[0] ahead of the provider's own text, and the per-turn
// clock, nudge and mail lines trail every stable entry so the provider's
// prompt-cache prefix survives across turns, including when chat.message runs
// first and OpenCode's system-list fold is reproduced.
//
// pi_hook.test.mjs covers the Pi extension. It pins that the per-prompt context
// (hook work, nudges, mail) goes into Pi's named system prompt sections instead
// of a replaced system prompt, so the provider's prompt-cache prefix survives
// across prompts, and that Pi without sections gets a replaced system prompt.
//
// Both suites run here because the resource census names this test as the owner
// of the package's node subprocess.
func TestProviderPluginNodeSuite(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gc used by the suites is a POSIX shell script")
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; cannot execute the provider plugins")
	}

	for _, name := range []string{"opencode_plugin.test.mjs", "pi_hook.test.mjs"} {
		t.Run(name, func(t *testing.T) {
			suite, err := filepath.Abs(name)
			if err != nil {
				t.Fatalf("resolving suite path: %v", err)
			}

			cmd := exec.Command(nodeBin, "--test", suite)
			// Hermetic env: the suite sets GC_BIN itself; nothing else from the
			// developer's shell may leak into the plugin's child processes.
			cmd.Env = []string{
				"HOME=" + t.TempDir(),
				"PATH=" + os.Getenv("PATH"),
				"TMPDIR=" + t.TempDir(),
			}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("node --test %s: %v\noutput:\n%s", suite, err, out)
			}
		})
	}
}

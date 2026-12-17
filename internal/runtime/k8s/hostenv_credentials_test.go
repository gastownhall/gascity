package k8s

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/testutil"
)

// Run the emitted entrypoint through credential copy, then stop at the owned
// base64/su double before launcher-file writes. Every filesystem path the
// dynamic-user prefix can write is mapped into TempDir; cp itself is a recorder
// and never reads a Secret or writes a destination. This owns destination
// agreement, not numeric-UID filesystem permissions or real credentials.
func TestCredCopyAndClaudeConfigDirShareOneValue(t *testing.T) {
	for _, prebaked := range []bool{false, true} {
		mode := "staged"
		if prebaked {
			mode = "prebaked"
		}
		for _, shape := range []string{"default_home", "dynamic_user", "explicit_home", "unset_home", "root_home"} {
			t.Run(mode+"/"+shape, func(t *testing.T) {
				root := t.TempDir()
				bin := filepath.Join(root, "bin")
				workspace := filepath.Join(root, "workspace")
				for _, path := range []string{bin, workspace, filepath.Join(root, "tmp"), filepath.Join(root, "sudoers"), filepath.Join(root, "secret"), filepath.Join(root, "image-home"), filepath.Join(root, "dynamic-home"), filepath.Join(root, "explicit-home")} {
					if err := os.MkdirAll(path, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if !prebaked {
					if err := os.WriteFile(filepath.Join(workspace, ".gc-workspace-ready"), nil, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				// An unquoted safe.directory wildcard must expand here, so the
				// Git recorder can distinguish it from the required literal '*'.
				if err := os.WriteFile(filepath.Join(workspace, "visible-workspace-entry"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
				tool := filepath.Join(bin, "fixture-tool")
				if err := os.WriteFile(tool, []byte(credentialCopyTool4a), 0o700); err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{"cp", "mkdir", "git", "id", "useradd", "chmod", "chown", "sleep", "base64", "su"} {
					if err := os.Symlink(tool, filepath.Join(bin, name)); err != nil {
						t.Fatal(err)
					}
				}
				cfg := runtime.Config{Command: "fixture-agent", Env: map[string]string{}}
				imageHome := "/home/gcagent"
				switch shape {
				case "dynamic_user":
					cfg.Env["LINUX_USERNAME"] = "probe4a"
				case "explicit_home":
					cfg.Env["HOME"] = "/configured/explicit-home"
					cfg.OperatorEnv = map[string]string{"HOME": cfg.Env["HOME"]}
				case "unset_home":
					imageHome = ""
				case "root_home":
					imageHome = "/"
				}
				pod := buildHostEnvPod4a(t, cfg, prebaked)
				container := pod.Spec.Containers[0]
				original := effectivePodEnv4a(container.Env)
				pinned := original["CLAUDE_CONFIG_DIR"]
				if pinned == "" || !strings.HasPrefix(pinned, "/") {
					t.Fatal("fixture needs an absolute nonempty adapter Claude config pin")
				}
				remap := strings.NewReplacer(
					"/tmp/claude-secret", filepath.Join(root, "secret"),
					"/etc/sudoers.d", filepath.Join(root, "sudoers"),
					"/workspace", workspace,
					"/home/gcagent", filepath.Join(root, "image-home"),
					"/home/probe4a", filepath.Join(root, "dynamic-home"),
					"/configured/explicit-home", filepath.Join(root, "explicit-home"),
					"/tmp", filepath.Join(root, "tmp"),
				)
				expected := filepath.Clean(remap.Replace(pinned))
				if !strings.HasPrefix(expected, root+string(os.PathSeparator)) {
					t.Fatal("Claude pin escaped the owned fixture; extend the remapping before execution")
				}
				// A prebaked entrypoint holds until the controller verifies the
				// store and touches its marker. This test owns the credential
				// copy after that gate, so release the gate as the controller does.
				if marker := pod.Annotations[storeReadyMarkerAnnotation]; prebaked {
					if marker == "" {
						t.Fatal("prebaked pod carries no store-ready marker annotation")
					}
					if err := os.WriteFile(remap.Replace(marker), nil, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				env := []string{}
				if imageHome != "" {
					env = append(env, "HOME="+remap.Replace(imageHome))
				}
				for _, item := range container.Env {
					if item.Name == "PATH" || item.Name == "TMPDIR" || strings.HasPrefix(item.Name, "COPY_TEST_") {
						t.Fatalf("Pod env %s conflicts with private fixture controls; map before executing", item.Name)
					}
					if item.ValueFrom == nil {
						env = append(env, item.Name+"="+remap.Replace(item.Value))
					}
				}
				trace := filepath.Join(root, "copy-destination")
				gitTrace := filepath.Join(root, "git-setup")
				prepTrace := filepath.Join(root, "directory-preparation")
				env = append(env, "PATH="+bin, "TMPDIR="+filepath.Join(root, "tmp"),
					"COPY_TEST_LOG="+trace, "COPY_TEST_GIT_LOG="+gitTrace, "COPY_TEST_PREP_LOG="+prepTrace,
					"COPY_TEST_SOURCE="+filepath.Join(root, "secret")+"/.", "COPY_TEST_PIN="+expected,
					"COPY_TEST_PIN_PARENT="+filepath.Dir(expected), "COPY_TEST_WORKSPACE="+workspace)
				if len(container.Command) != 2 || container.Command[0] != "/bin/sh" || container.Command[1] != "-c" {
					t.Fatal("extend fixture for the changed entrypoint interpreter")
				}
				argv := append(append([]string{}, container.Command[1:]...), container.Args...)
				for i := range argv {
					argv[i] = remap.Replace(argv[i])
				}
				ctx, cancel := context.WithTimeout(t.Context(), testutil.ExecRaceTimeout)
				defer cancel()
				cmd := exec.CommandContext(ctx, "/bin/sh", argv...)
				cmd.Dir, cmd.Env = workspace, env
				cmd.WaitDelay = testutil.ExecRaceTimeout
				out, runErr := cmd.CombinedOutput()
				var stopped *exec.ExitError
				if ctx.Err() != nil || !errors.As(runErr, &stopped) || stopped.ExitCode() != 61 {
					t.Fatalf("entrypoint did not reach the owned pre-launch stop: %v; %s", runErr, out)
				}
				prepared, prepErr := os.ReadFile(prepTrace)
				if prepErr != nil && !errors.Is(prepErr, os.ErrNotExist) {
					t.Fatal(prepErr)
				}
				if strings.Contains(string(prepared), "invalid-preparation") {
					t.Error("credential setup attempted directory preparation outside its pinned target")
				}
				copied, err := os.ReadFile(trace)
				if err != nil {
					t.Fatalf("credential copy was not observed: %v", err)
				}
				lines := strings.Split(strings.TrimSpace(string(copied)), "\n")
				if len(lines) != 1 || filepath.Clean(lines[0]) != filepath.Clean(expected) {
					t.Errorf("credential destination %q differs from pinned CLAUDE_CONFIG_DIR %q for %s", lines, expected, shape)
				}
				gitSetup, err := os.ReadFile(gitTrace)
				if err != nil || !strings.Contains(string(gitSetup), "safe-directory\n") {
					t.Errorf("credential setup lost its Git global safe.directory command: %v", err)
				}
			})
		}
	}
}

const credentialCopyTool4a = `#!/bin/sh
case "${0##*/}" in
  cp)
    # Accept the shipped recursive/dereference copy of Secret contents.
    # Reject a wrong/missing source without reading any source or destination.
    if [ "$#" -ne 3 ] || [ "$1" != -rL ] || [ "$2" != "$COPY_TEST_SOURCE" ]; then
      printf 'invalid-source\n' >> "$COPY_TEST_LOG"
      exit 64
    fi
    printf '%s\n' "$3" >> "$COPY_TEST_LOG"
    ;;
  mkdir)
    targets=0
    if [ "$#" -lt 2 ] || [ "$1" != -p ]; then
      printf 'invalid-preparation\n' >> "$COPY_TEST_PREP_LOG"; exit 64
    fi
    for arg do
      case "$arg" in
        -p) ;;
        "$COPY_TEST_PIN"|"$COPY_TEST_PIN"/|"$COPY_TEST_PIN"/.|"$COPY_TEST_PIN_PARENT"|"$COPY_TEST_WORKSPACE") targets=$((targets + 1)) ;;
        *) printf 'invalid-preparation\n' >> "$COPY_TEST_PREP_LOG"; exit 64 ;;
      esac
    done
    if [ "$targets" -eq 0 ]; then
      printf 'invalid-preparation\n' >> "$COPY_TEST_PREP_LOG"; exit 64
    fi
    ;;
  base64|su) exit 61 ;;
  git)
    if [ "$#" -eq 5 ] && [ "$1" = config ] && [ "$2" = --global ] &&
       [ "$3" = --add ] && [ "$4" = safe.directory ] && [ "$5" = '*' ]; then
      printf 'safe-directory\n' >> "$COPY_TEST_GIT_LOG"
    fi
    ;;
  id|useradd|chmod|chown|sleep) exit 0 ;;
  *) exit 62 ;;
esac
`

package herdr

import "github.com/gastownhall/gascity/internal/execenv"

// Windows keeps its bootstrap environment and types no POSIX restoration.
func neutralBootstrapEnv(env []string) []string               { return env }
func paneCreateEnv(env map[string]string) map[string]string   { return env }
func restoreShellLine(_, _ map[string]string) (string, error) { return "", nil }
func bareShellLine(_, _ map[string]string) (string, error)    { return "", nil }
func ambientBootstrapEnv() map[string]string {
	env := make(map[string]string)
	for _, key := range []string{"SHELL", "ENV"} {
		if value, ok := execenv.LookupEnv(key); ok {
			env[key] = value
		}
	}
	return env
}

package transcriptprobe

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	key      = "11111111-2222-3333-4444-555555555555"
	envValue = "value-that-must-never-be-logged"
)

// writeTranscript puts a claude transcript of key for workDir under root.
func writeTranscript(t *testing.T, root, workDir string) {
	t.Helper()
	dir := filepath.Join(root, strings.NewReplacer("/", "-", ".", "-", "_", "-").Replace(workDir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, key+".jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func ask(t *testing.T, req Request) Answer {
	t.Helper()
	if req.Provider == "" {
		req.Provider = "claude"
	}
	if req.SessionKey == "" {
		req.SessionKey = key
	}
	a, err := Ask(context.Background(), req)
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	return a
}

func TestAskResumesOnlyFromTheNamedRoot(t *testing.T) {
	home, other, workDir := t.TempDir(), t.TempDir(), t.TempDir()
	writeTranscript(t, home, workDir)
	reply := func(root, path string) string {
		return `printf '%s' '{"transcript_root":"` + root + `","transcript_path":"` + path + `","env":{"ACCOUNT_HOME":"` + envValue + `","GC_CITY":"x"},"later_field":[1]}'`
	}
	wantEnv := map[string]string{"ACCOUNT_HOME": envValue}

	t.Run("present", func(t *testing.T) {
		a := ask(t, Request{Command: reply(home, "/old/one.jsonl"), WorkDir: workDir})
		if a.Err != nil || !a.Present || a.Root != home || a.StartContext() != "" || a.RetiresKey(true, true) {
			t.Fatalf("answer = %+v, want a resume from %s", a, home)
		}
		if !maps.Equal(a.Env, wantEnv) {
			t.Fatalf("env = %v, want only the probe's own name", a.Env)
		}
	})
	t.Run("absent", func(t *testing.T) {
		a := ask(t, Request{Command: reply(other, "/old/one.jsonl"), WorkDir: workDir})
		if a.Err != nil || a.Present || !a.RetiresKey(false, true) || !maps.Equal(a.Env, wantEnv) {
			t.Fatalf("answer = %+v, want a fresh start with the env", a)
		}
		line := a.StartContext()
		if !strings.Contains(line, "/old/one.jsonl") || !strings.Contains(line, "read only") || strings.Contains(line, "\n") {
			t.Fatalf("start context = %q, want one line with the path, read only", line)
		}
	})
	t.Run("absent with no old transcript", func(t *testing.T) {
		a := ask(t, Request{Command: reply(other, ""), WorkDir: workDir})
		if a.StartContext() != "" || a.RetiresKey(false, true) || !a.RetiresKey(true, true) || !a.RetiresKey(false, false) {
			t.Fatalf("answer = %+v: a key that never started names the new conversation, any other is dropped", a)
		}
	})
	t.Run("unusable old transcript path", func(t *testing.T) {
		for _, path := range []string{"relative.jsonl", `/two\nlines`} {
			a := ask(t, Request{Command: reply(other, path), WorkDir: workDir})
			if a.Err != nil || a.StartContext() != "" || a.LogLine("s") == "" {
				t.Fatalf("path %q: answer = %+v, want the path dropped and logged", path, a)
			}
		}
	})
}

func TestAskRunsWithTheLaunchEnvironment(t *testing.T) {
	root, workDir := t.TempDir(), t.TempDir()
	seen := filepath.Join(root, "seen")
	env := map[string]string{"LAUNCH_NAME": "launch-value"}
	ask(t, Request{
		Command: `printf '%s %s %s' "$GC_PROBE_SESSION_KEY" "$LAUNCH_NAME" "$PWD" > ` + seen + `; exit 1`,
		WorkDir: workDir, Env: env,
	})
	got, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	if want := key + " launch-value " + workDir; string(got) != want {
		t.Fatalf("the probe saw %q, want %q", got, want)
	}
	if len(env) != 1 {
		t.Fatalf("Ask changed the launch env: %v", env)
	}
}

func TestAskFailureStartsFresh(t *testing.T) {
	good := `{"transcript_root":"/r","env":{"A":"` + envValue + `"}}`
	cases := []struct {
		name, command, provider, cause string
		timeout                        time.Duration
	}{
		{name: "exit status", command: `printf '` + good + `'; echo ` + envValue + ` >&2; exit 3`, cause: "exit status 3"},
		{name: "timeout", command: `printf '` + good + `'; exec sleep 30`, timeout: 50 * time.Millisecond, cause: "timed out after 50ms"},
		{name: "no output", command: `true`, cause: "no valid JSON"},
		{name: "bad JSON", command: `echo '{"env":{"A":"` + envValue + `"}'`, cause: "no valid JSON"},
		{name: "wrong type", command: `echo '{"transcript_root":"/r","env":"` + envValue + `"}'`, cause: "no valid JSON"},
		{name: "two documents", command: `echo '` + good + good + `'`, cause: "no valid JSON"},
		{name: "relative root", command: `echo '{"transcript_root":"r","env":{"A":"` + envValue + `"}}'`, cause: "transcript_root"},
		{name: "no root", command: `echo '{}'`, cause: "transcript_root"},
		{name: "env name", command: `echo '{"transcript_root":"/r","env":{"A=B":"` + envValue + `"}}'`, cause: "env holds"},
		{name: "too much output", command: `exec head -c 300000 /dev/zero`, cause: "more than"},
		{name: "family with no keyed lookup", command: `echo '` + good + `'`, provider: "mimocode", cause: "mimocode"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a := ask(t, Request{Command: c.command, WorkDir: t.TempDir(), Provider: c.provider, Timeout: c.timeout})
			if a.Err == nil || a.Present || a.Root != "" || len(a.Env) != 0 || a.StartContext() != "" {
				t.Fatalf("answer = %+v, want a failure with nothing to use", a)
			}
			if !a.RetiresKey(false, true) {
				t.Fatal("a failed probe must drop the key: the home may hold its conversation")
			}
			line := a.LogLine("seat")
			if !strings.Contains(line, c.cause) || !strings.Contains(line, "seat") || strings.Contains(line, "\n") {
				t.Fatalf("log line %q does not name the cause %q on one line", line, c.cause)
			}
			if strings.Contains(line, envValue) {
				t.Fatalf("log line %q holds an env value", line)
			}
		})
	}
}

func TestAskChangesNothingWhenTheStartIsOver(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Ask(ctx, Request{Command: "true", Provider: "claude", SessionKey: key}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Ask = %v, want the ended context", err)
	}
	if _, err := Ask(context.Background(), Request{Command: "true", Provider: "claude"}); err == nil {
		t.Fatal("Ask ran without a session key")
	}
}

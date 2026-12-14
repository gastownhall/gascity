//go:build !windows

package herdr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/shellquote"
	"github.com/gastownhall/gascity/internal/testutil"
)

func TestNeutralBootstrapEnv(t *testing.T) {
	for _, tc := range []struct {
		name     string
		in, want []string
	}{
		{"N1", []string{"PATH=/usr/bin", "SHELL=/usr/bin/zsh", "HOME=/h"}, []string{"PATH=/usr/bin", "SHELL=/bin/sh", "HOME=/h"}},
		{"N2", []string{"SHELL=/opt/my shells/zsh", "ENV=/h/.shrc", "LANG=C"}, []string{"SHELL=/bin/sh", "LANG=C"}},
		{"N3", []string{"PATH=/usr/bin"}, []string{"PATH=/usr/bin"}},
		{"N4", []string{"SHELL=", "PATH=/p"}, []string{"SHELL=/bin/sh", "PATH=/p"}},
		{"N5", []string{"ENV=/x", "ENVIRONMENT=keep", "MYENV=keep", "SHELLY=keep"}, []string{"ENVIRONMENT=keep", "MYENV=keep", "SHELLY=keep"}},
		{"N6", []string{"SHELL=/a", "X=1", "SHELL=/b"}, []string{"SHELL=/bin/sh", "X=1"}},
		{"N7", []string{"shell=/x", "Env=/y"}, []string{"shell=/x", "Env=/y"}},
		{"N8", nil, nil},
		{"N9", []string{"NOEQUALS", "SHELL=/z"}, []string{"NOEQUALS", "SHELL=/bin/sh"}},
		{"N10", []string{"HISTFILE=/h/.bash_history"}, []string{"HISTFILE=/h/.bash_history"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.in)
			got := neutralBootstrapEnv(tc.in)
			if !slices.Equal(got, tc.want) {
				t.Errorf("neutralBootstrapEnv = %q, want %q", got, tc.want)
			}
			if !slices.Equal(tc.in, before) {
				t.Fatal("N11: input slice mutated")
			}
		})
	}
}

func TestPaneCreateEnv(t *testing.T) {
	for _, tc := range []struct {
		name     string
		in, want map[string]string
	}{
		{"P1", map[string]string{"GC_AGENT": "a", "SHELL": "/x", "ENV": "/y"}, map[string]string{"GC_AGENT": "a"}},
		{"P2", map[string]string{"SHELL": "/x"}, nil},
		{"P3", nil, nil},
		{"P4", map[string]string{"shell": "keep", "Env": "keep"}, map[string]string{"shell": "keep", "Env": "keep"}},
		{"P5", map[string]string{"HISTFILE": "/x", "PATH": "/p"}, map[string]string{"HISTFILE": "/x", "PATH": "/p"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := maps.Clone(tc.in)
			got := paneCreateEnv(tc.in)
			if !maps.Equal(got, tc.want) {
				t.Errorf("paneCreateEnv = %v, want %v", got, tc.want)
			}
			if !maps.Equal(tc.in, before) {
				t.Fatal("P6: input map mutated")
			}
			if got != nil {
				got["GC_F5_COPY"] = "changed"
				if !maps.Equal(tc.in, before) {
					t.Fatal("output aliases input")
				}
			}
		})
	}
}

func TestRestoreShellLine(t *testing.T) {
	for _, tc := range []struct {
		name         string
		cfg, ambient map[string]string
		want         string
	}{
		{"R1", nil, map[string]string{"SHELL": "/usr/bin/zsh"}, "unset HISTFILE; export SHELL='/usr/bin/zsh'"},
		{"R2", map[string]string{"SHELL": "/opt/my shells/zsh"}, map[string]string{"SHELL": "/usr/bin/zsh"}, "unset HISTFILE; export SHELL='/opt/my shells/zsh'"},
		{"R3", nil, nil, "unset HISTFILE"},
		{"R4", map[string]string{"ENV": "/p/rc"}, map[string]string{"SHELL": "/usr/bin/zsh"}, "unset HISTFILE; export SHELL='/usr/bin/zsh'; export ENV='/p/rc'"},
		{"R5", map[string]string{"SHELL": "/o'brien/zsh"}, nil, "unset HISTFILE; export SHELL='/o'\\''brien/zsh'"},
		{"R6", map[string]string{"SHELL": ""}, map[string]string{"SHELL": "/usr/bin/zsh"}, "unset HISTFILE; export SHELL=''"},
		{"R7", nil, map[string]string{"SHELL": "/usr/bin/zsh", "ENV": "/h/.shrc"}, "unset HISTFILE; export SHELL='/usr/bin/zsh'; export ENV='/h/.shrc'"},
		{"R8", map[string]string{"HISTFILE": "/x", "PATH": "/p"}, nil, "unset HISTFILE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := restoreShellLine(tc.cfg, tc.ambient)
			if err != nil || got != tc.want {
				t.Errorf("restoration = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
	for i, tc := range []struct {
		key, value string
		ambient    bool
	}{{"SHELL", "/a\nb", false}, {"ENV", "/a\rb", true}, {"SHELL", "a\x00b", false}} {
		t.Run(fmt.Sprintf("R%d", i+9), func(t *testing.T) {
			cfg, ambient := map[string]string{}, map[string]string{}
			if tc.ambient {
				ambient[tc.key] = tc.value
			} else {
				cfg[tc.key] = tc.value
			}
			line, err := restoreShellLine(cfg, ambient)
			if err == nil || line != "" || !strings.Contains(err.Error(), tc.key) || strings.Contains(err.Error(), tc.value) {
				t.Errorf("unsafe restoration = %q, %v; want key-only error and no line", line, err)
			}
		})
	}
	t.Run("ambient presence including empty", func(t *testing.T) {
		t.Setenv("SHELL", "")
		t.Setenv("ENV", "/fixture/rc")
		if got := ambientBootstrapEnv(); !maps.Equal(got, map[string]string{"SHELL": "", "ENV": "/fixture/rc"}) {
			t.Errorf("ambient = %v", got)
		}
		for _, key := range []string{"SHELL", "ENV"} {
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
		if got := ambientBootstrapEnv(); len(got) != 0 {
			t.Errorf("absent ambient keys became present: %v", got)
		}
	})
}

func TestBareShellLine(t *testing.T) {
	for _, tc := range []struct {
		name         string
		cfg, ambient map[string]string
		want         string
	}{
		{"B1", nil, map[string]string{"SHELL": "/usr/bin/zsh"}, "unset HISTFILE; export SHELL='/usr/bin/zsh'; exec '/usr/bin/zsh'"},
		{"B2", map[string]string{"SHELL": "/opt/my shells/zsh"}, map[string]string{"SHELL": "/usr/bin/zsh"}, "unset HISTFILE; export SHELL='/opt/my shells/zsh'; exec '/opt/my shells/zsh'"},
		{"B3", nil, nil, "unset HISTFILE"},
		{"B4", map[string]string{"SHELL": ""}, map[string]string{"SHELL": "/usr/bin/zsh"}, "unset HISTFILE; export SHELL=''"},
		{"B5", map[string]string{"ENV": "/p/rc"}, map[string]string{"SHELL": "/usr/bin/zsh"}, "unset HISTFILE; export SHELL='/usr/bin/zsh'; export ENV='/p/rc'; exec '/usr/bin/zsh'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := bareShellLine(tc.cfg, tc.ambient)
			if err != nil || got != tc.want {
				t.Errorf("bare line = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
	for i, value := range []string{"/a\nb", "/a\rb", "a\x00b"} {
		cfg, ambient := map[string]string{"SHELL": value}, map[string]string{}
		if i == 1 {
			cfg, ambient = nil, map[string]string{"ENV": value}
		}
		t.Run("B6/"+fmt.Sprintf("%q", value), func(t *testing.T) {
			line, err := bareShellLine(cfg, ambient)
			if err == nil || line != "" {
				t.Errorf("unsafe bare shell = %q, %v", line, err)
			}
		})
	}
}

// Every Tier P shell is real and bounded, with this single subprocess site.
func bootstrapProcess(t *testing.T, env map[string]string, program string, args []string, input string) {
	t.Helper()
	bootstrapProcessReader(t, env, program, args, strings.NewReader(input))
}

// bootstrapProcessReader runs the fixture process with stdin from stdin. Each
// extra file becomes the child's descriptor 3, 4, ... in order. The helper owns
// them: the parent's copies are closed right after Start, on every path, so the
// child holds the only write end and its exit is observable as EOF.
func bootstrapProcessReader(t *testing.T, env map[string]string, program string, args []string, stdin io.Reader, extra ...*os.File) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdin = stdin
	cmd.ExtraFiles = extra
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Start()
	for _, f := range extra {
		if closeErr := f.Close(); closeErr != nil {
			t.Errorf("closing parent descriptor %s: %v", f.Name(), closeErr)
		}
	}
	if err == nil {
		err = cmd.Wait()
	}
	if err != nil {
		t.Fatalf("fixture process %s: %v; output %s", program, err, out.String())
	}
}

// bootstrapTypeLines types head, waits for ready, then types tail, one Write
// per line. The readiness wait sits between the two halves because a dash that
// has already buffered the lines after an `exec` loses them; it is skipped when
// there is no tail to protect. Delivery stops at the first failure.
func bootstrapTypeLines(ctx context.Context, w io.Writer, head []string, ready func(context.Context) error, tail []string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("typing bootstrap lines: %w", err)
	}
	if err := bootstrapWriteLines(w, head); err != nil {
		return fmt.Errorf("typing head line: %w", err)
	}
	if len(tail) == 0 {
		return nil
	}
	if err := ready(ctx); err != nil {
		return fmt.Errorf("waiting for the exec'd shell: %w", err)
	}
	if err := bootstrapWriteLines(w, tail); err != nil {
		return fmt.Errorf("typing tail line: %w", err)
	}
	return nil
}

func bootstrapWriteLines(w io.Writer, lines []string) error {
	for _, line := range lines {
		if _, err := io.WriteString(w, line+"\n"); err != nil {
			return err
		}
	}
	return nil
}

// bootstrapAwaitReady returns once the exec'd shell has written one byte to
// ready. It does not wait for EOF: the shell keeps the descriptor open. EOF
// before a byte means the shell exited without signaling. ctx releases the
// blocked read through a read deadline, so no timer or poll is involved.
func bootstrapAwaitReady(ctx context.Context, ready *os.File) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("waiting for readiness byte: %w", err)
	}
	stop := context.AfterFunc(ctx, func() {
		if err := ready.SetReadDeadline(time.Unix(1, 0)); err != nil {
			_ = ready.Close()
		}
	})
	defer stop()
	var b [1]byte
	n, err := ready.Read(b[:])
	if n == 1 {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("waiting for readiness byte: %w", ctxErr)
	}
	if errors.Is(err, io.EOF) {
		return fmt.Errorf("exec'd shell exited before signaling readiness: %w", err)
	}
	return fmt.Errorf("reading readiness byte: %w", err)
}

type bootstrapLineRecorder struct {
	writes []string
}

func (w *bootstrapLineRecorder) Write(p []byte) (int, error) {
	w.writes = append(w.writes, string(p))
	return len(p), nil
}

func TestBootstrapTypeLines(t *testing.T) {
	t.Run("T1_ready_runs_between_head_and_tail", func(t *testing.T) {
		var sink bootstrapLineRecorder
		var atReady []string
		calls := 0
		ready := func(context.Context) error {
			calls++
			atReady = slices.Clone(sink.writes)
			return nil
		}
		if err := bootstrapTypeLines(t.Context(), &sink, []string{"a"}, ready, []string{"b", "c"}); err != nil {
			t.Fatal(err)
		}
		if calls != 1 {
			t.Fatalf("readiness calls = %d, want 1", calls)
		}
		if !slices.Equal(atReady, []string{"a\n"}) {
			t.Errorf("writes at readiness = %q, want head only", atReady)
		}
		if !slices.Equal(sink.writes, []string{"a\n", "b\n", "c\n"}) {
			t.Errorf("line writes = %q, want one unchanged line per write", sink.writes)
		}
	})
	t.Run("T2_tail_waits_for_ready", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), testutil.ExecRaceTimeout)
		var sink strings.Builder
		reached, release, exited := make(chan struct{}), make(chan struct{}), make(chan struct{})
		done := make(chan error, 1)
		ready := func(ctx context.Context) error {
			close(reached)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		go func() {
			defer close(exited)
			done <- bootstrapTypeLines(ctx, &sink, []string{"head"}, ready, []string{"tail"})
		}()
		defer func() {
			cancel()
			<-exited
		}()
		select {
		case <-reached:
		case err := <-done:
			t.Fatalf("sender completed without waiting for readiness: %v", err)
		case <-ctx.Done():
			t.Fatal("sender never reached readiness")
		}
		if got := sink.String(); got != "head\n" {
			t.Errorf("bytes while readiness is withheld = %q, want head only", got)
		}
		close(release)
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("sender did not finish after readiness")
		}
		if got := sink.String(); got != "head\ntail\n" {
			t.Errorf("completed stream = %q", got)
		}
	})
	t.Run("T3_ready_error_stops_delivery", func(t *testing.T) {
		var sink strings.Builder
		refused := errors.New("fixture readiness refused")
		err := bootstrapTypeLines(t.Context(), &sink, []string{"head"}, func(context.Context) error {
			return refused
		}, []string{"tail"})
		if !errors.Is(err, refused) {
			t.Errorf("delivery error = %v, want readiness cause", err)
		}
		if got := sink.String(); got != "head\n" {
			t.Errorf("bytes after readiness error = %q, want head only", got)
		}
	})
	t.Run("T4_cancellation_stops_delivery", func(t *testing.T) {
		t.Run("already_canceled", func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			var sink strings.Builder
			calls := 0
			err := bootstrapTypeLines(ctx, &sink, []string{"head"}, func(context.Context) error {
				calls++
				return nil
			}, []string{"tail"})
			if !errors.Is(err, context.Canceled) {
				t.Errorf("delivery error = %v, want cancellation", err)
			}
			if got := sink.String(); got != "" {
				t.Errorf("canceled delivery wrote %q", got)
			}
			if calls != 0 {
				t.Errorf("canceled delivery called readiness %d times", calls)
			}
		})
		t.Run("canceled_at_ready", func(t *testing.T) {
			bound, stop := context.WithTimeout(t.Context(), testutil.ExecRaceTimeout)
			defer stop()
			ctx, cancel := context.WithCancel(bound)
			var sink strings.Builder
			reached, exited := make(chan struct{}), make(chan struct{})
			done := make(chan error, 1)
			ready := func(ctx context.Context) error {
				close(reached)
				<-ctx.Done()
				return ctx.Err()
			}
			go func() {
				defer close(exited)
				done <- bootstrapTypeLines(ctx, &sink, []string{"head"}, ready, []string{"tail"})
			}()
			defer func() {
				cancel()
				<-exited
			}()
			select {
			case <-reached:
				cancel()
			case err := <-done:
				t.Fatalf("sender completed without reaching readiness: %v", err)
			case <-bound.Done():
				t.Fatal("sender never reached readiness")
			}
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Errorf("delivery error = %v, want cancellation", err)
				}
			case <-bound.Done():
				t.Fatal("sender did not finish after cancellation")
			}
			if got := sink.String(); got != "head\n" {
				t.Errorf("bytes after cancellation = %q, want head only", got)
			}
		})
	})
	t.Run("T5_write_errors_surface", func(t *testing.T) {
		t.Run("head", func(t *testing.T) {
			reader, writer := io.Pipe()
			defer func() { _ = writer.Close() }()
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			calls := 0
			var attempts bootstrapLineRecorder
			err := bootstrapTypeLines(t.Context(), io.MultiWriter(&attempts, writer), []string{"head"}, func(context.Context) error {
				calls++
				return nil
			}, []string{"tail"})
			if !errors.Is(err, io.ErrClosedPipe) {
				t.Errorf("delivery error = %v, want closed pipe", err)
			}
			if calls != 0 {
				t.Errorf("readiness called %d times after head write failure", calls)
			}
			if !slices.Equal(attempts.writes, []string{"head\n"}) {
				t.Errorf("writes attempted after head failure = %q", attempts.writes)
			}
		})
		t.Run("tail", func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "typed-lines")
			file, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = file.Close() }()
			var attempts bootstrapLineRecorder
			err = bootstrapTypeLines(t.Context(), io.MultiWriter(&attempts, file), []string{"head"}, func(context.Context) error {
				return file.Close()
			}, []string{"tail", "must not follow"})
			if !errors.Is(err, os.ErrClosed) {
				t.Errorf("delivery error = %v, want closed output", err)
			}
			if got := bootstrapRead(t, path); got != "head\n" {
				t.Errorf("bytes after tail write failure = %q, want head only", got)
			}
			if !slices.Equal(attempts.writes, []string{"head\n", "tail\n"}) {
				t.Errorf("writes attempted after tail failure = %q", attempts.writes)
			}
		})
	})
	t.Run("T6_nothing_to_protect", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			head []string
			want string
		}{
			{name: "empty"},
			{name: "head_only", head: []string{"", "雪 'quoted' $literal"}, want: "\n雪 'quoted' $literal\n"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var sink strings.Builder
				calls := 0
				err := bootstrapTypeLines(t.Context(), &sink, tc.head, func(context.Context) error {
					calls++
					return nil
				}, nil)
				if err != nil {
					t.Fatal(err)
				}
				if calls != 0 {
					t.Errorf("readiness calls = %d without a tail", calls)
				}
				if got := sink.String(); got != tc.want {
					t.Errorf("stream = %q, want %q", got, tc.want)
				}
			})
		}
	})
}

// bootstrapReadyResult bounds the observation and joins the reader on failure.
func bootstrapReadyResult(ctx context.Context, t *testing.T, reader *os.File) error {
	t.Helper()
	bound, cancel := context.WithTimeout(t.Context(), testutil.ExecRaceTimeout)
	defer cancel()
	done, exited := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(exited)
		done <- bootstrapAwaitReady(ctx, reader)
	}()
	defer func() {
		_ = reader.Close()
		<-exited
	}()
	select {
	case err := <-done:
		return err
	case <-bound.Done():
		t.Fatal("readiness observation did not finish within its bound")
		return nil
	}
}

func TestBootstrapAwaitReady(t *testing.T) {
	t.Run("A1_byte_signals_ready", func(t *testing.T) {
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = writer.Close() }()
		defer func() { _ = reader.Close() }()
		if _, err := writer.Write([]byte("r")); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), testutil.ExecRaceTimeout)
		defer cancel()
		if err := bootstrapReadyResult(ctx, t, reader); err != nil {
			t.Fatalf("one byte with the writer still open did not signal readiness: %v", err)
		}
	})
	t.Run("A2_eof_before_byte_is_an_error", func(t *testing.T) {
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = reader.Close() }()
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), testutil.ExecRaceTimeout)
		defer cancel()
		err = bootstrapReadyResult(ctx, t, reader)
		if err == nil {
			t.Fatal("EOF before a readiness byte was accepted")
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("EOF was reported as a context error: %v", err)
		}
	})
	t.Run("A3_ctx_ends_the_wait", func(t *testing.T) {
		for _, name := range []string{"canceled", "deadline"} {
			t.Run(name, func(t *testing.T) {
				reader, writer, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = reader.Close() }()
				defer func() { _ = writer.Close() }()
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				want := context.Canceled
				if name == "deadline" {
					ctx, cancel = context.WithDeadline(t.Context(), time.Unix(1, 0))
					defer cancel()
					want = context.DeadlineExceeded
				}
				if err := bootstrapReadyResult(ctx, t, reader); !errors.Is(err, want) {
					t.Errorf("readiness error = %v, want %v", err, want)
				}
			})
		}
	})
}

func TestBootstrapProcessDescriptor(t *testing.T) {
	t.Run("P1_helper_owns_and_delivers_descriptor", func(t *testing.T) {
		f := newBootstrapFixture(t)
		env := maps.Clone(f.env())
		env["GC_F5_READY_FD"] = "3"
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = reader.Close() }()
		defer func() { _ = writer.Close() }()
		bootstrapProcessReader(t, env, f.tool, nil, strings.NewReader(""), writer)
		if err := writer.Close(); !errors.Is(err, os.ErrClosed) {
			t.Fatalf("parent descriptor close = %v, want helper to have closed it", err)
		}
		got, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "r" {
			t.Errorf("inherited descriptor bytes = %q, want r", got)
		}
	})
}

// bootstrapTypeAfterExec types head into a shell's piped stdin, waits until the
// exec'd shell reports readiness on descriptor 3, then types tail, like
// keystrokes on a tty. A dash that has already read the whole script into its
// buffer loses the lines that follow an `exec`; the readiness byte (published
// by the fixture tool just before it execs the shell) replaces a fixed pause.
func bootstrapTypeAfterExec(t *testing.T, env map[string]string, program string, args, head, tail []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), testutil.ExecRaceTimeout)
	readyReader, readyWriter, err := os.Pipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	stdinReader, stdinWriter := io.Pipe()
	sent := make(chan error, 1)
	go func() {
		err := bootstrapTypeLines(ctx, stdinWriter, head, func(ctx context.Context) error {
			return bootstrapAwaitReady(ctx, readyReader)
		}, tail)
		_ = stdinWriter.CloseWithError(err)
		sent <- err
	}()
	defer func() {
		cancel()
		_ = stdinReader.Close()
		if err := <-sent; err != nil {
			t.Errorf("typing bootstrap lines: %v", err)
		}
		if err := readyReader.Close(); err != nil {
			t.Errorf("closing readiness descriptor: %v", err)
		}
	}()
	env = maps.Clone(env)
	env["GC_F5_READY_FD"] = "3"
	bootstrapProcessReader(t, env, program, args, stdinReader, readyWriter)
}

type bootstrapFixture struct {
	home, rc, agent, tool string
	histories             map[string]string
}

func newBootstrapFixture(t *testing.T) bootstrapFixture {
	t.Helper()
	f := bootstrapFixture{home: t.TempDir(), histories: map[string]string{}}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(f.home, ".local", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(f.home, ".env"), "export GC_F5_CANARY_ONE=sentinel-one GC_F5_CANARY_TWO=sentinel-two\nexport PATH=\"$HOME/.local/bin:$PATH\"\n")
	for _, name := range []string{".profile", ".bashrc", ".bash_profile", ".shrc", ".zshrc", ".zshenv", "envrc"} {
		body := "printf '%s\\n' " + shellquote.Quote(name) + " >> \"$HOME/markers\"\n"
		if name != ".zshenv" {
			body += ". \"$HOME/.env\"\n"
		}
		if name == ".zshrc" {
			body += "HISTFILE=$HOME/.zsh_history\nHISTSIZE=1000\nSAVEHIST=1000\nsetopt SHARE_HISTORY\n"
		}
		write(filepath.Join(f.home, name), body)
	}
	f.rc = filepath.Join(f.home, "envrc")
	for _, name := range []string{".bash_history", ".sh_history", ".zsh_history"} {
		f.histories[name] = "planted history sentinel\n"
		write(filepath.Join(f.home, name), f.histories[name])
	}
	f.tool = filepath.Join(f.home, "tool shell's path")
	write(f.tool, "#!/bin/sh\nexport GC_F5_TOOL_SELECTED=yes\nif [ -n \"${GC_F5_READY_FD:-}\" ]; then printf r >&\"$GC_F5_READY_FD\"; fi\nexec /bin/sh \"$@\"\n")
	f.agent = filepath.Join(f.home, "fixture-agent")
	filter := "^(SHELL|ENV|HISTFILE|PATH|GC_F5_[^=]*|GC_AGENT|GC_CITY|GC_SESSION_ID|HERDR_PANE_ID)="
	toolCommand := "/usr/bin/env | /usr/bin/grep -E " + shellquote.Quote(filter) + " | /usr/bin/sort > \"$GC_F5_OUT/tool-env\""
	write(f.agent, "#!/bin/sh\nset -eu\n/usr/bin/env | /usr/bin/grep -E "+shellquote.Quote(filter)+" | /usr/bin/sort > \"$GC_F5_OUT/env\"\nprintf '%s\\n' \"$@\" > \"$GC_F5_OUT/argv\"\nif [ -n \"$SHELL\" ]; then \"$SHELL\" -c "+shellquote.Quote(toolCommand)+"; fi\nprintf done > \"$GC_F5_OUT/done\"\nif [ -n \"${GC_F5_WAIT-}\" ]; then read -r release; fi\n")
	return f
}

func (f bootstrapFixture) env() map[string]string {
	return map[string]string{"HOME": f.home, "PATH": "/usr/bin:/bin", "LANG": "C", "TERM": "dumb"}
}

func bootstrapEnvMap(raw string) map[string]string {
	env := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			env[k] = v
		}
	}
	return env
}

func bootstrapRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (f bootstrapFixture) assertHistories(t *testing.T) {
	t.Helper()
	for name, want := range f.histories {
		if got := bootstrapRead(t, filepath.Join(f.home, name)); got != want {
			t.Errorf("history %s changed: %q", name, got)
		}
	}
}

func bootstrapAssertClean(t *testing.T, env map[string]string) {
	t.Helper()
	for key := range env {
		if strings.HasPrefix(key, "GC_F5_CANARY_") {
			t.Errorf("startup leaked %s", key)
		}
	}
}

// Start the actual daemon launcher; bind its readiness endpoint only after the
// fake executable has atomically published the environment it really received.
func captureBootstrapEnv(t *testing.T, f bootstrapFixture, shellPresent bool) map[string]string {
	t.Helper()
	shortHome(t)
	t.Setenv("HOME", f.home)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("LANG", "C")
	t.Setenv("ENV", f.rc)
	t.Setenv("SHELL", f.tool)
	if !shellPresent {
		if err := os.Unsetenv("SHELL"); err != nil {
			t.Fatal(err)
		}
	}
	c := newClient("bootstrap", f.home)
	dump := filepath.Join(t.TempDir(), "server-env")
	c.bin = filepath.Join(t.TempDir(), "herdr")
	script := "#!/bin/sh\n/usr/bin/env | /usr/bin/grep -E '^(SHELL|ENV|PATH|HOME|XDG_CONFIG_HOME|LANG)=' > " + shellquote.Quote(dump+".tmp") + "\nmv -f " + shellquote.Quote(dump+".tmp") + " " + shellquote.Quote(dump) + "\n"
	if err := os.WriteFile(c.bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	var listener net.Listener
	t.Cleanup(func() {
		if listener != nil {
			_ = listener.Close()
		}
	})
	c.dialUnix = func(ctx context.Context, path string) (net.Conn, error) {
		if _, err := os.Stat(dump); err != nil {
			return nil, os.ErrNotExist
		}
		if listener == nil {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return nil, err
			}
			var err error
			listener, err = net.Listen("unix", path)
			if err != nil {
				return nil, err
			}
		}
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}
	if err := c.startServer(); err != nil {
		t.Fatal(err)
	}
	return bootstrapEnvMap(bootstrapRead(t, dump))
}

func bootstrapPaneEnv(t *testing.T, server map[string]string, calls string) map[string]string {
	t.Helper()
	env := maps.Clone(server)
	found := false
	for _, line := range strings.Split(calls, "\n") {
		if !strings.HasPrefix(line, "workspace create ") && !strings.HasPrefix(line, "tab create ") {
			continue
		}
		found = true
		// Env pairs are appended last by both placement commands. Splitting at
		// their actual argv flag boundary preserves spaces in fixture values.
		for _, pair := range strings.Split(line, " --env ")[1:] {
			k, v, ok := strings.Cut(pair, "=")
			if !ok {
				t.Fatalf("bad --env pair %q", pair)
			}
			env[k] = v
		}
	}
	if !found {
		t.Fatal("no real placement create call")
	}
	return env
}

func bootstrapTypedLines(calls string) []string {
	var lines []string
	for _, line := range strings.Split(calls, "\n") {
		if text, ok := strings.CutPrefix(line, "pane run %5 "); ok {
			lines = append(lines, text)
		}
	}
	return lines
}

func bootstrapPlacement(t *testing.T, env map[string]string, existing bool, command string) (*Provider, string) {
	t.Helper()
	p, state := newFakeHerdrProvider(t)
	listenHerdrSocket(t, p)
	// The composition fixture records the exact raw script for replay and
	// reports its child in the foreground. The real shell below pins argv.
	script := bootstrapRead(t, p.c.bin)
	start := strings.Index(script, `elif [ -e "$STATE/rawcmd" ]; then`)
	if start < 0 {
		t.Fatal("raw foreground fixture no longer matches")
	}
	end := strings.Index(script[start:], `elif [ -e "$STATE/busy" ]; then`)
	if end < 0 {
		t.Fatal("raw foreground fixture no longer matches")
	}
	script = script[:start] + `elif [ -e "$STATE/rawcmd" ]; then
    printf '%s' '{"result":{"process_info":{"shell_pid":4242,"foreground_processes":[{"pid":4242,"name":"fixture-agent"}]}}}'
  ` + script[start+end:]
	if err := os.WriteFile(p.c.bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if existing {
		old := "workspace_list)\n  : > \"$STATE/placement_attempted\"\n  printf '%s' '{\"result\":{\"workspaces\":[]}}' ;;"
		replacement := "workspace_list)\n  printf '%s' '{\"result\":{\"workspaces\":[{\"workspace_id\":\"w1\",\"label\":\"gastown\"}]}}' ;;"
		if !strings.Contains(script, old) {
			t.Fatal("workspace fixture no longer matches")
		}
		if err := os.WriteFile(p.c.bin, []byte(strings.Replace(script, old, replacement, 1)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Start(t.Context(), "gastown__worker", runtime.Config{Command: command, Env: env}); err != nil {
		t.Fatal(err)
	}
	return p, state
}

func TestServerPaneShellIsolation(t *testing.T) {
	t.Setenv("ENV", "")
	t.Run("server_env_neutral", func(t *testing.T) {
		for _, present := range []bool{true, false} {
			t.Run(fmt.Sprintf("shell_present_%v", present), func(t *testing.T) {
				f := newBootstrapFixture(t)
				got := captureBootstrapEnv(t, f, present)
				if present && got["SHELL"] != "/bin/sh" {
					t.Errorf("server SHELL = %q, want /bin/sh", got["SHELL"])
				}
				if !present {
					if _, ok := got["SHELL"]; ok {
						t.Error("absent SHELL became present")
					}
				}
				if _, ok := got["ENV"]; ok {
					t.Error("server retained ENV")
				}
				for _, key := range []string{"PATH", "HOME", "XDG_CONFIG_HOME", "LANG"} {
					if got[key] != os.Getenv(key) {
						t.Errorf("server changed fixture %s", key)
					}
				}
			})
		}
	})
	for _, existing := range []bool{false, true} {
		name := "cfg_env_withheld_new_workspace"
		if existing {
			name = "cfg_env_withheld_existing_workspace"
		}
		t.Run(name, func(t *testing.T) {
			f := newBootstrapFixture(t)
			_, state := bootstrapPlacement(t, map[string]string{"ENV": f.rc, "SHELL": "/fixture/zsh", "GC_AGENT": "synthetic-alpha"}, existing, "codex")
			pane := bootstrapPaneEnv(t, map[string]string{}, fakeCalls(t, state))
			for _, key := range []string{"SHELL", "ENV"} {
				if _, ok := pane[key]; ok {
					t.Errorf("pane --env retained %s", key)
				}
			}
			if pane["GC_AGENT"] != "synthetic-alpha" {
				t.Error("positive GC_AGENT pair was withheld")
			}
			wantVerb := "workspace create "
			if existing {
				wantVerb = "tab create "
			}
			if !strings.Contains(fakeCalls(t, state), wantVerb) {
				t.Fatalf("did not exercise %s", wantVerb)
			}
		})
	}
	shells := []struct{ name, program string }{{"pane_startup_clean_sh", "/bin/sh"}, {"pane_startup_clean_bash_as_sh", "bash"}}
	if goruntime.GOOS == "linux" {
		shells = append(shells, struct{ name, program string }{"pane_startup_clean_dash", "dash"})
	}
	for _, tc := range shells {
		t.Run(tc.name, func(t *testing.T) {
			f := newBootstrapFixture(t)
			server := captureBootstrapEnv(t, f, true)
			_, state := bootstrapPlacement(t, map[string]string{"GC_AGENT": "synthetic-alpha"}, false, "codex")
			pane := bootstrapPaneEnv(t, server, fakeCalls(t, state))
			program := tc.program
			if program != "/bin/sh" {
				target, err := exec.LookPath(program)
				if err != nil {
					t.Fatalf("required shell %s: %v", program, err)
				}
				program = filepath.Join(t.TempDir(), "sh")
				if err := os.Symlink(target, program); err != nil {
					t.Fatal(err)
				}
			}
			// Type gc's actual pre-launch line before observing the shell: E1/E7
			// establish that bash-as-sh needs this unset even with clean startup.
			lines := bootstrapTypedLines(fakeCalls(t, state))
			var restore []string
			for _, line := range lines {
				if strings.HasPrefix(line, "unset HISTFILE") {
					restore = append(restore, line)
				}
			}
			bootstrapProcess(t, pane, program, []string{"-i"}, strings.Join(restore, "\n")+"\n/usr/bin/env > "+shellquote.Quote(filepath.Join(f.home, "pane-env"))+"\nexit\n")
			agent := bootstrapEnvMap(bootstrapRead(t, filepath.Join(f.home, "pane-env")))
			bootstrapAssertClean(t, agent)
			if agent["PATH"] != pane["PATH"] {
				t.Errorf("pane PATH changed from %q to %q", pane["PATH"], agent["PATH"])
			}
			if b, err := os.ReadFile(filepath.Join(f.home, "markers")); !errors.Is(err, os.ErrNotExist) || len(b) != 0 {
				t.Errorf("startup markers = %q, %v", b, err)
			}
			f.assertHistories(t)
		})
	}
	t.Run("pane_startup_env_set_control", func(t *testing.T) {
		f := newBootstrapFixture(t)
		env := f.env()
		env["ENV"] = f.rc
		bootstrapProcess(t, env, "/bin/sh", []string{"-i"}, "unset HISTFILE\n/usr/bin/env > "+shellquote.Quote(filepath.Join(f.home, "control-env"))+"\nexit\n")
		got := bootstrapEnvMap(bootstrapRead(t, filepath.Join(f.home, "control-env")))
		if got["GC_F5_CANARY_ONE"] != "sentinel-one" || got["GC_F5_CANARY_TWO"] != "sentinel-two" || !strings.HasPrefix(got["PATH"], f.home+"/.local/bin:") {
			t.Fatal("ENV control did not expose canaries/PATH prepend")
		}
		if !strings.Contains(bootstrapRead(t, filepath.Join(f.home, "markers")), "envrc") {
			t.Fatal("ENV control did not run rc hook")
		}
	})
	t.Run("pane_startup_noninteractive_control", func(t *testing.T) {
		f := newBootstrapFixture(t)
		env := f.env()
		env["ENV"] = f.rc
		output := filepath.Join(f.home, "noninteractive-env")
		bootstrapProcess(t, env, "/bin/sh", []string{"-c", "/usr/bin/env > " + shellquote.Quote(output)}, "")
		bootstrapAssertClean(t, bootstrapEnvMap(bootstrapRead(t, output)))
		if _, err := os.Stat(filepath.Join(f.home, "markers")); !errors.Is(err, os.ErrNotExist) {
			t.Error("noninteractive shell ran startup rc")
		}
		f.assertHistories(t)
	})
	t.Run("history_bash_as_sh", func(t *testing.T) {
		bash, err := exec.LookPath("bash")
		if err != nil {
			t.Fatal(err)
		}
		for _, explicit := range []bool{false, true} {
			t.Run(fmt.Sprintf("explicit_HISTFILE_%v", explicit), func(t *testing.T) {
				f := newBootstrapFixture(t)
				sh := filepath.Join(t.TempDir(), "sh")
				if err := os.Symlink(bash, sh); err != nil {
					t.Fatal(err)
				}
				env := f.env()
				if explicit {
					env["HISTFILE"] = filepath.Join(f.home, ".sh_history")
				}
				t.Setenv("SHELL", f.tool)
				_, state := bootstrapPlacement(t, nil, false, "codex")
				var restores []string
				for _, line := range bootstrapTypedLines(fakeCalls(t, state)) {
					if strings.HasPrefix(line, "unset HISTFILE") {
						restores = append(restores, line)
					}
				}
				bootstrapProcess(t, env, sh, []string{"-i"}, strings.Join(restores, "\n")+"\nprintf fixture-launch\nexit\n")
				f.assertHistories(t)
			})
		}
	})
}

func TestAgentLaunchRestoresShell(t *testing.T) {
	t.Setenv("ENV", "")
	for _, tc := range []struct {
		name, command string
		busy          bool
	}{
		{"kind_path_order", "codex --quiet", false},
		{"raw_path_order", "/opt/gc/bin/codex-wrapper --quiet", false},
		{"restoration_typed_once_across_busy_retry", "codex --quiet", true},
		{"bare_shell_exec", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SHELL", "/fixture/my shell")
			t.Setenv("ENV", "/fixture/rc")
			p, state := newFakeHerdrProvider(t)
			listenHerdrSocket(t, p)
			if tc.busy {
				setState(t, state, "pane_busy_once")
			}
			if err := p.Start(t.Context(), "gastown__worker", runtime.Config{Command: tc.command}); err != nil {
				t.Fatal(err)
			}
			calls := fakeCalls(t, state)
			literal := "pane run %5 unset HISTFILE; export SHELL='/fixture/my shell'; export ENV='/fixture/rc'"
			if tc.command == "" {
				literal += "; exec '/fixture/my shell'"
			}
			if strings.Count(calls, literal+"\n") != 1 {
				t.Errorf("restoration not typed exactly once as %q:\n%s", literal, calls)
			}
			restore := strings.Index(calls, literal+"\n")
			switch tc.name {
			case "kind_path_order", "restoration_typed_once_across_busy_retry":
				launch := strings.Index(calls, "agent start ")
				if restore < 0 || launch < restore {
					t.Error("restoration must precede kind launch")
				}
				want := 1
				if tc.busy {
					want = 2
				}
				if got := strings.Count(calls, "agent start "); got != want {
					t.Errorf("agent start count = %d, want %d", got, want)
				}
			case "raw_path_order":
				golden := "pane run %5 exec /bin/sh -c '/opt/gc/bin/codex-wrapper --quiet'\n"
				launch := strings.Index(calls, golden)
				if restore < 0 || launch < restore {
					t.Errorf("raw launch changed or precedes restoration:\n%s", calls)
				}
			default:
				if strings.Contains(calls, "agent start ") || strings.Contains(calls, "exec /bin/sh -c ") {
					t.Error("bare shell became an agent/raw command")
				}
			}
		})
	}
	for _, kind := range []bool{true, false} {
		name := "agent_env_restored_raw"
		if kind {
			name = "agent_env_restored_kind MODELED(H3)"
		}
		for _, configured := range []bool{false, true} {
			for _, withENV := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/configured_%v/ENV_%v", name, configured, withENV), func(t *testing.T) {
					f := newBootstrapFixture(t)
					server := captureBootstrapEnv(t, f, true)
					// The real server capture used ENV to test its deletion. This launch's
					// ambient ENV is intentionally absent unless this row restores it.
					if !withENV {
						if err := os.Unsetenv("ENV"); err != nil {
							t.Fatal(err)
						}
					}
					cfgEnv := map[string]string{"GC_AGENT": "synthetic-alpha", "GC_CITY": "fixture-city", "GC_SESSION_ID": "fixture-alpha", "HERDR_PANE_ID": "fixture-pane"}
					wantShell := f.tool
					if configured {
						wantShell = filepath.Join(t.TempDir(), "different shell")
						if err := os.Symlink(f.tool, wantShell); err != nil {
							t.Fatal(err)
						}
						cfgEnv["SHELL"] = wantShell
					}
					if withENV {
						cfgEnv["ENV"] = f.rc
					}
					outDir := t.TempDir()
					cfgEnv["GC_F5_OUT"] = outDir
					command := shellquote.Quote(f.agent) + " 'space arg' 'quote'\\''arg'"
					if kind {
						command = "codex --quiet"
					}
					_, state := bootstrapPlacement(t, cfgEnv, false, command)
					calls := fakeCalls(t, state)
					pane := bootstrapPaneEnv(t, server, calls)
					lines := bootstrapTypedLines(calls)
					if kind {
						lines = append(lines, shellquote.Quote(f.agent)+" 'space arg' 'quote'\\''arg'")
					}
					lines = append(lines, "exit")
					bootstrapProcess(t, pane, "/bin/sh", []string{"-i"}, strings.Join(lines, "\n")+"\n")
					agent := bootstrapEnvMap(bootstrapRead(t, filepath.Join(outDir, "env")))
					bootstrapAssertClean(t, agent)
					if agent["SHELL"] != wantShell {
						t.Errorf("agent SHELL = %q, want %q", agent["SHELL"], wantShell)
					}
					_, hasENV := agent["ENV"]
					if hasENV != withENV || (withENV && agent["ENV"] != f.rc) {
						t.Error("agent ENV presence/value differs from requested launch")
					}
					if _, ok := agent["HISTFILE"]; ok {
						t.Error("HISTFILE leaked into agent")
					}
					if agent["PATH"] != pane["PATH"] {
						t.Error("agent PATH changed at startup")
					}
					for _, key := range []string{"GC_AGENT", "GC_CITY", "GC_SESSION_ID", "HERDR_PANE_ID"} {
						if agent[key] != cfgEnv[key] {
							t.Errorf("agent %s crossed: %q", key, agent[key])
						}
					}
					if got := bootstrapRead(t, filepath.Join(outDir, "argv")); got != "space arg\nquote'arg\n" {
						t.Errorf("agent argv = %q", got)
					}
					tool := bootstrapEnvMap(bootstrapRead(t, filepath.Join(outDir, "tool-env")))
					if tool["GC_F5_TOOL_SELECTED"] != "yes" || tool["SHELL"] != wantShell {
						t.Error("tool subprocess did not use restored shell")
					}
					f.assertHistories(t)
				})
			}
		}
	}
	t.Run("bare_shell_exec/real restored shell", func(t *testing.T) {
		f := newBootstrapFixture(t)
		server := captureBootstrapEnv(t, f, true)
		_, state := bootstrapPlacement(t, nil, false, "")
		pane := bootstrapPaneEnv(t, server, fakeCalls(t, state))
		output := filepath.Join(f.home, "bare-env")
		head := bootstrapTypedLines(fakeCalls(t, state))
		tail := []string{"/usr/bin/env > " + shellquote.Quote(output), "exit"}
		bootstrapTypeAfterExec(t, pane, "/bin/sh", []string{"-i"}, head, tail)
		env := bootstrapEnvMap(bootstrapRead(t, output))
		bootstrapAssertClean(t, env)
		if env["SHELL"] != f.tool || env["GC_F5_TOOL_SELECTED"] != "yes" {
			t.Error("bare pane never exec'd the restored shell")
		}
		f.assertHistories(t)
	})
	t.Run("raw_chain_byte_identical", func(t *testing.T) {
		for _, suffix := range []string{" 'one' && printf tail", " 'one' | cat", ` 'space value' 'quote'\''value' && printf 'a b'`, ` --append-system-prompt-file '/fixture/prompt with space'`} {
			t.Run(suffix, func(t *testing.T) {
				f := newBootstrapFixture(t)
				out := t.TempDir()
				env := f.env()
				env["GC_F5_OUT"] = out
				env["SHELL"] = f.tool
				raw := shellquote.Quote(f.agent) + suffix
				for _, wrapped := range []bool{false, true} {
					command := raw
					if wrapped {
						command = "env X=1 /bin/sh -c " + shellquote.Quote(raw)
					}
					bootstrapProcess(t, env, "/bin/sh", []string{"-c", command}, "")
					wantArgv := bootstrapRead(t, filepath.Join(out, "argv"))
					_, state := bootstrapPlacement(t, map[string]string{"GC_F5_OUT": out, "SHELL": f.tool}, false, command)
					golden := "pane run %5 exec /bin/sh -c " + shellquote.Quote(command) + "\n"
					if !strings.Contains(fakeCalls(t, state), golden) {
						t.Fatal("Raw launch text changed")
					}
					bootstrapProcess(t, env, "/bin/sh", []string{"-i"}, strings.Join(bootstrapTypedLines(fakeCalls(t, state)), "\n")+"\nexit\n")
					// Interactive shell prompts are diagnostics, not agent stdout. The
					// fixture's argv is the independently recorded behavioral comparison.
					if argv := bootstrapRead(t, filepath.Join(out, "argv")); argv != wantArgv {
						t.Errorf("raw argv = %q, want %q", argv, wantArgv)
					}
				}
			})
		}
	})
	t.Run("two_session_identity_shape hypothesis only #8934", func(t *testing.T) {
		for _, neutral := range []bool{false, true} {
			for _, identity := range []string{"alpha", "beta"} {
				t.Run(fmt.Sprintf("neutral_%v/%s", neutral, identity), func(t *testing.T) {
					f := newBootstrapFixture(t)
					crossed := "export GC_AGENT=crossed GC_SESSION_ID=crossed\n. \"$HOME/.env\"\n"
					if err := os.WriteFile(f.rc, []byte(crossed), 0o600); err != nil {
						t.Fatal(err)
					}
					server := captureBootstrapEnv(t, f, true)
					if !neutral {
						server["ENV"] = f.rc
					}
					out := t.TempDir()
					cfg := map[string]string{"GC_AGENT": identity, "GC_SESSION_ID": "session-" + identity, "GC_F5_OUT": out}
					_, state := bootstrapPlacement(t, cfg, false, shellquote.Quote(f.agent))
					pane := bootstrapPaneEnv(t, server, fakeCalls(t, state))
					bootstrapProcess(t, pane, "/bin/sh", []string{"-i"}, strings.Join(bootstrapTypedLines(fakeCalls(t, state)), "\n")+"\nexit\n")
					agent := bootstrapEnvMap(bootstrapRead(t, filepath.Join(out, "env")))
					wantAgent, wantID := "crossed", "crossed"
					if neutral {
						wantAgent, wantID = identity, "session-"+identity
					}
					if agent["GC_AGENT"] != wantAgent || agent["GC_SESSION_ID"] != wantID {
						t.Errorf("hypothesis shape identities = %q/%q, want %q/%q; no #8934 cause/resolution inferred", agent["GC_AGENT"], agent["GC_SESSION_ID"], wantAgent, wantID)
					}
				})
			}
		}
	})
}

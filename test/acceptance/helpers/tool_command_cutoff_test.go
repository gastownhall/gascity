//go:build unix

package acceptancehelpers

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// The deadline-kill log line is how a killed setup command reads, from the log
// alone, as a slow host or a hang (ga-2y7do7uf). It must appear only when the
// deadline cut the command off: a test that outlives a command's deadline after
// the command exited, or before it started, would otherwise name a kill that
// never happened and send the reader after a phantom hang (ga-2fscfnmk).

// recordingToolT is the slice of *testing.T boundedToolCommand uses, with the
// log lines kept and the cleanups run on demand so a test can read them back.
type recordingToolT struct {
	cleanups []func()
	logs     []string
}

func (r *recordingToolT) Helper()                 {}
func (r *recordingToolT) Cleanup(f func())        { r.cleanups = append(r.cleanups, f) }
func (r *recordingToolT) Log(args ...any)         { r.logs = append(r.logs, fmt.Sprint(args...)) }
func (r *recordingToolT) Logf(f string, a ...any) { r.logs = append(r.logs, fmt.Sprintf(f, a...)) }

// finish runs the cleanups last-in-first-out, as testing does.
func (r *recordingToolT) finish() {
	for i := len(r.cleanups) - 1; i >= 0; i-- {
		r.cleanups[i]()
	}
}

func (r *recordingToolT) killLines() []string {
	var out []string
	for _, l := range r.logs {
		if strings.Contains(l, "was killed at its") {
			out = append(out, l)
		}
	}
	return out
}

func TestDeadlineKillIsLoggedOnlyWhenTheDeadlineCutTheCommandOff(t *testing.T) {
	t.Run("a command still running at its deadline is logged as killed", func(t *testing.T) {
		rec := &recordingToolT{}
		stub := descendantLeavingStub(t, "#!/bin/sh\nexec sleep 300\n")
		cmd, ctx := newBoundedToolCommand(rec, boundedToolTestDeadline, stub, "init", "-p", "ct")
		_, _ = cmd.CombinedOutput()
		<-ctx.Done()
		rec.finish()
		lines := rec.killLines()
		if len(lines) != 1 {
			t.Fatalf("kill lines = %q, want exactly one", lines)
		}
		for _, want := range []string{stub + " init -p ct", boundedToolTestDeadline.String(), "elapsed"} {
			if !strings.Contains(lines[0], want) {
				t.Errorf("kill line %q does not contain %q", lines[0], want)
			}
		}
	})

	t.Run("a command that exited 0 before its deadline is not logged as killed", func(t *testing.T) {
		rec := &recordingToolT{}
		stub := descendantLeavingStub(t, "#!/bin/sh\nexit 0\n")
		cmd, ctx := newBoundedToolCommand(rec, boundedToolTestDeadline, stub, "init")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("stub failed: %v\n%s", err, out)
		}
		// The test goes on past the command's deadline, as a long test does.
		<-ctx.Done()
		rec.finish()
		if lines := rec.killLines(); len(lines) != 0 {
			t.Fatalf("a command that exited 0 was logged as killed: %q", lines)
		}
	})

	t.Run("a command that failed before its deadline is not logged as killed", func(t *testing.T) {
		rec := &recordingToolT{}
		stub := descendantLeavingStub(t, "#!/bin/sh\nexit 3\n")
		cmd, ctx := newBoundedToolCommand(rec, boundedToolTestDeadline, stub, "init")
		if _, err := cmd.CombinedOutput(); err == nil {
			t.Fatal("stub exit 3 reported no error")
		}
		<-ctx.Done()
		rec.finish()
		if lines := rec.killLines(); len(lines) != 0 {
			t.Fatalf("a command that exited 3 was logged as killed: %q", lines)
		}
	})

	t.Run("a command that never started is not logged as killed", func(t *testing.T) {
		rec := &recordingToolT{}
		_, ctx := newBoundedToolCommand(rec, 50*time.Millisecond, descendantLeavingStub(t, "#!/bin/sh\nexit 0\n"), "init")
		<-ctx.Done()
		rec.finish()
		if lines := rec.killLines(); len(lines) != 0 {
			t.Fatalf("a command that never started was logged as killed: %q", lines)
		}
	})
}

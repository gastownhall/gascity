package beadsworkspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	beadsschema "github.com/steveyegge/beads/schema"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/storebinding"
)

// The beads-workspace binding opens its workspace through the linked beads
// v1.3.2 library and has no bd-CLI engine to fall back to. When the workspace
// is (or may be) on the bd 1.4 schema, the only safe answer is a clear refusal
// that names the way out.

// Unit tests in this package must not depend on whichever bd the host has on
// PATH: a bd 1.4 test cell would otherwise refuse every workspace open the
// other tests exercise. The default reader reports what the real one does on a
// host with no bd, the one outcome that lets the open proceed; tests of the
// gate itself stub the reader explicitly.
func init() {
	workspaceBDVersion = func() (string, error) { return "", bdNotFound() }
}

// bdNotFound is the error the real reader returns when no bd is on PATH.
func bdNotFound() error { return &exec.Error{Name: "bd", Err: exec.ErrNotFound} }

// stubWorkspaceGate replaces the bd version reader and the library open for
// one test, recording whether the open was reached.
func stubWorkspaceGate(t *testing.T, bdVersion func() (string, error), open func() error) *bool {
	t.Helper()
	opened := false
	origVersion, origOpen := workspaceBDVersion, workspaceOpenNativeStore
	workspaceBDVersion = bdVersion
	workspaceOpenNativeStore = func(context.Context, string, ...beads.NativeDoltStoreOption) (*beads.NativeDoltStore, error) {
		opened = true
		return nil, open()
	}
	t.Cleanup(func() { workspaceBDVersion, workspaceOpenNativeStore = origVersion, origOpen })
	return &opened
}

func provisionedWorkspace(t *testing.T) (storebinding.EngineOpener, storebinding.BindingSpec, storebinding.ClassSet) {
	t.Helper()
	city, provider, spec := cityWithProvider(t)
	root, err := WorkspaceRoot(city, testConfigRef)
	if err != nil {
		t.Fatalf("resolving the workspace root: %v", err)
	}
	provisionWorkspaceConfig(t, root)
	classes, err := workspaceClasses()
	if err != nil {
		t.Fatalf("building the served class set: %v", err)
	}
	return engineOpener(t, provider), spec, classes
}

func assertWorkspaceSchemaRefusal(t *testing.T, err error, wantInMsg ...string) {
	t.Helper()
	if !errors.Is(err, ErrWorkspaceSchemaUnsupported) {
		t.Fatalf("OpenEngine error = %v, want %v", err, ErrWorkspaceSchemaUnsupported)
	}
	for _, want := range append([]string{`storage binding "infra" uses the linked beads library (schema v66)`, "Move the binding to the bd provider or use gc >= 1.6"}, wantInMsg...) {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal %q does not contain %q", err.Error(), want)
		}
	}
}

func TestOpenEngineRefusesWhenBDIgnoreSchemaSkewIsSet(t *testing.T) {
	t.Setenv(beads.BDIgnoreSchemaSkewEnv, "1")
	opened := stubWorkspaceGate(t, func() (string, error) { return "bd version 1.3.4", nil }, func() error { return nil })
	opener, spec, classes := provisionedWorkspace(t)
	store, closer, err := opener.OpenEngine(spec, classes)
	if store != nil || closer != nil {
		t.Fatal("a refused open returned a store or a closer")
	}
	assertWorkspaceSchemaRefusal(t, err, "BD_IGNORE_SCHEMA_SKEW")
	if *opened {
		t.Fatal("the library open ran with the forward-drift guard disabled")
	}
}

func TestOpenEngineRefusesWhenBdIsANewerSeries(t *testing.T) {
	t.Setenv(beads.BDIgnoreSchemaSkewEnv, "")
	opened := stubWorkspaceGate(t, func() (string, error) { return "bd version 1.4.0 (Homebrew)", nil }, func() error { return nil })
	opener, spec, classes := provisionedWorkspace(t)
	_, _, err := opener.OpenEngine(spec, classes)
	assertWorkspaceSchemaRefusal(t, err, "bd 1.4.x")
	if *opened {
		t.Fatal("the library open ran with bd 1.4 on PATH")
	}
}

// A bd that runs but reports a version this build cannot place in a release
// series leaves the series unconfirmed, and an unconfirmed series is never
// compatible. A Homebrew --HEAD build is stamped HEAD-<sha> and tracks beads
// main, the 1.4+ series, so admitting it would open a v66 workspace natively
// beside a newer bd: refuse before the library open, as the factory keeps such
// a scope off the native store.
func TestOpenEngineRefusesWhenBdVersionIsUnrecognized(t *testing.T) {
	for _, line := range []string{"bd version HEAD-f925f3f (Homebrew)", "bd version dev"} {
		t.Run(line, func(t *testing.T) {
			t.Setenv(beads.BDIgnoreSchemaSkewEnv, "")
			opened := stubWorkspaceGate(t, func() (string, error) { return line, nil }, func() error { return nil })
			opener, spec, classes := provisionedWorkspace(t)
			store, closer, err := opener.OpenEngine(spec, classes)
			if store != nil || closer != nil {
				t.Fatal("a refused open returned a store or a closer")
			}
			assertWorkspaceSchemaRefusal(t, err, line)
			if *opened {
				t.Fatalf("the library open ran with an unconfirmed bd series (%q) on PATH", line)
			}
		})
	}
}

func TestOpenEngineRefusesASchemaSkewedWorkspaceClearly(t *testing.T) {
	t.Setenv(beads.BDIgnoreSchemaSkewEnv, "")
	stubWorkspaceGate(t, func() (string, error) { return "bd version 1.3.4", nil }, func() error {
		return fmt.Errorf("open: %w", &beadsschema.SchemaSkewError{DBVersion: 74, BinaryVersion: 66})
	})
	opener, spec, classes := provisionedWorkspace(t)
	_, _, err := opener.OpenEngine(spec, classes)
	assertWorkspaceSchemaRefusal(t, err, "at v74")
}

// A library-only workspace need not have bd installed at all: when no bd
// executable is found (exec.ErrNotFound, however it is wrapped) no bd answers
// this workspace, so the gate decides nothing and the library's own
// forward-drift guard still runs.
func TestOpenEngineProceedsWhenBdIsAbsent(t *testing.T) {
	t.Setenv(beads.BDIgnoreSchemaSkewEnv, "")
	sentinel := errors.New("reached the library open")
	opened := stubWorkspaceGate(t, func() (string, error) { return "", fmt.Errorf("running bd version: %w", bdNotFound()) }, func() error { return sentinel })
	opener, spec, classes := provisionedWorkspace(t)
	_, _, err := opener.OpenEngine(spec, classes)
	if !*opened || !errors.Is(err, sentinel) {
		t.Fatalf("OpenEngine = %v (opened=%v), want the library open reached", err, *opened)
	}
	if errors.Is(err, ErrWorkspaceSchemaUnsupported) {
		t.Fatalf("an unrelated open error was reported as a schema refusal: %v", err)
	}
}

// A bd that is on PATH but cannot report its version is installed, and it may
// be a newer series that other processes run against this workspace: an asdf
// or mise shim with no version selected exits 126 in the controller's
// directory while resolving bd 1.4 in a project, a bd under load outlives the
// reader's deadline, and a bd whose interpreter is gone cannot be executed. Its
// series is unconfirmed, so the gate refuses, as the factory keeps such a scope
// off the native store. The binding has no bd fallback, so the refusal carries
// the error and names the way out.
func TestOpenEngineRefusesWhenBdVersionCannotBeRead(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"non-zero exit", errors.New("exit status 126")},
		{"timeout", fmt.Errorf("bd version: %w", context.DeadlineExceeded)},
		{"cannot execute", &os.PathError{Op: "fork/exec", Path: "/usr/local/bin/bd", Err: syscall.ENOENT}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(beads.BDIgnoreSchemaSkewEnv, "")
			opened := stubWorkspaceGate(t, func() (string, error) { return "", tc.err }, func() error { return nil })
			opener, spec, classes := provisionedWorkspace(t)
			store, closer, err := opener.OpenEngine(spec, classes)
			if store != nil || closer != nil {
				t.Fatal("a refused open returned a store or a closer")
			}
			assertWorkspaceSchemaRefusal(t, err, tc.err.Error(), "fix that bd or remove it from PATH")
			if *opened {
				t.Fatalf("the library open ran with a bd on PATH that could not report its version (%v)", tc.err)
			}
		})
	}
}

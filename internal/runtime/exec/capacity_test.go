package exec //nolint:revive // internal package, always imported with alias

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

// Exit 75 is a capacity refusal only from the start op, where it means "the
// endpoint I launch against refused". On any other op it is an ordinary
// failure.
func TestClassifyExecExit_TempFailOnlyForStartOp(t *testing.T) {
	base := errors.New("exec provider /pack start worker: broker at capacity")

	err := classifyExecExit("start", runtime.ExitCodeTempFail, "broker at capacity", false, base)
	if !runtime.IsProviderCapacity(err) {
		t.Fatalf("start+75 = %v, want capacity", err)
	}
	var capErr *runtime.CapacityError
	if !errors.As(err, &capErr) || capErr.ExitCode != runtime.ExitCodeTempFail || capErr.Source != runtime.CapacitySourceExitStatus {
		t.Fatalf("start+75 CapacityError = %+v, want ExitCode 75 from exit_status", capErr)
	}
	if err.Error() != base.Error() || !errors.Is(err, base) {
		t.Fatalf("start+75 = %q, want the formatted adapter error unchanged", err)
	}

	if err := classifyExecExit("stop", runtime.ExitCodeTempFail, "busy", false, base); err == nil || runtime.IsProviderCapacity(err) {
		t.Fatalf("stop+75 = %v, want a plain error", err)
	}
	if err := classifyExecExit("start", 1, "broker at capacity", false, base); runtime.IsProviderCapacity(err) || !errors.Is(err, base) {
		t.Fatalf("start+1 = %v, want the plain adapter error", err)
	}
	if err := classifyExecExit("start", 2, "", false, base); !errors.Is(err, base) {
		t.Fatalf("start+2 = %v, want the plain adapter error (start cannot be an unknown op)", err)
	}
	if err := classifyExecExit("start", 1, `session "worker" already exists`, false, base); !errors.Is(err, runtime.ErrSessionExists) {
		t.Fatalf("start collision = %v, want ErrSessionExists", err)
	}
	if err := classifyExecExit("start", 2, `session "worker" already exists`, false, base); !errors.Is(err, runtime.ErrSessionExists) {
		t.Fatalf("start collision+2 = %v, want ErrSessionExists", err)
	}
}

// A start collision wins over exit 75: ErrSessionExists is what stops the
// teardown from destroying the live session that owns the name, and a capacity
// classification would let that teardown run.
func TestClassifyExecExit_CollisionBeatsTempFail(t *testing.T) {
	base := errors.New(`exec provider /pack start x: session "x" already exists`)

	err := classifyExecExit("start", runtime.ExitCodeTempFail, `session "x" already exists`, false, base)
	if !errors.Is(err, runtime.ErrSessionExists) {
		t.Fatalf("collision+75 = %v, want ErrSessionExists", err)
	}
	if runtime.IsProviderCapacity(err) {
		t.Fatalf("collision+75 = %v, want not capacity", err)
	}
}

// A refused start usually leaves the box the adapter provisioned before it
// hit the refusal. Capacity must not skip the teardown that failed starts get.
func TestStart_Exit75TearsDownBoxAndReturnsCapacity(t *testing.T) {
	dir := t.TempDir()
	createFile := filepath.Join(dir, "create.log")
	stopFile := filepath.Join(dir, "stop.log")
	script := writeScript(t, dir, startExitScript(createFile, stopFile, "broker pool full", runtime.ExitCodeTempFail))
	p := NewProvider(script)

	err := p.Start(context.Background(), "test-sess", runtime.Config{})
	if !runtime.IsProviderCapacity(err) {
		t.Fatalf("Start error = %v, want a capacity refusal", err)
	}
	if !strings.Contains(err.Error(), "broker pool full") {
		t.Fatalf("Start error = %v, want the adapter's stderr", err)
	}
	if got := readLog(t, stopFile); !strings.Contains(got, "stop test-sess") {
		t.Fatalf("stop log = %q, want the box torn down after a capacity refusal", got)
	}
}

// A provision refused because the name is taken is a session-exists, as such
// a start is, so gc's non-fresh start paths read it as a collision; any other
// provision failure, and a refused launch (a start failure whose cleanup
// runs), stays the plain adapter error.
func TestClassifyExecExit_ProvisionCollisionIsSessionExists(t *testing.T) {
	base := errors.New("exec provider /pack provision worker: refused")
	for _, msg := range []string{`session "worker" already exists`, `session "worker" already running`} {
		err := classifyExecExit("provision", 1, msg, false, base)
		if !errors.Is(err, runtime.ErrSessionExists) || !errors.Is(err, base) {
			t.Errorf("provision %q = %v, want ErrSessionExists wrapping the adapter error", msg, err)
		}
	}
	if err := classifyExecExit("provision", 1, "disk full", false, base); errors.Is(err, runtime.ErrSessionExists) || !errors.Is(err, base) {
		t.Errorf("provision disk full = %v, want the plain adapter error", err)
	}
	if err := classifyExecExit(launchOp, 1, `session "worker" already exists`, false, base); errors.Is(err, runtime.ErrSessionExists) || !errors.Is(err, base) {
		t.Errorf("launch collision = %v, want the plain adapter error", err)
	}
}

// Exit 81 from the start op is the launch command postponing only its own
// session: a typed postponement that is never capacity. A collision still
// wins over it, and on any other op 81 is an ordinary failure.
func TestClassifyExecExit_StartPostponedOnlyForStartOp(t *testing.T) {
	base := errors.New("exec provider /pack start worker: waiting for lease")

	err := classifyExecExit("start", runtime.ExitCodeStartPostponed, "waiting for lease", false, base)
	if !runtime.IsStartPostponed(err) {
		t.Fatalf("start+81 = %v, want a postponement", err)
	}
	if runtime.IsProviderCapacity(err) {
		t.Fatalf("start+81 = %v, want it not to be capacity", err)
	}
	var postponed *runtime.StartPostponedError
	if !errors.As(err, &postponed) || postponed.ExitCode != runtime.ExitCodeStartPostponed {
		t.Fatalf("start+81 StartPostponedError = %+v, want ExitCode 81", postponed)
	}
	if err.Error() != base.Error() || !errors.Is(err, base) {
		t.Fatalf("start+81 = %q, want the formatted adapter error unchanged", err)
	}

	for _, op := range []string{"stop", "provision", launchOp, "nudge"} {
		if err := classifyExecExit(op, runtime.ExitCodeStartPostponed, "busy", false, base); err == nil || runtime.IsStartPostponed(err) || runtime.IsProviderCapacity(err) {
			t.Errorf("%s+81 = %v, want a plain error", op, err)
		}
	}
	if err := classifyExecExit("start", runtime.ExitCodeStartPostponed, `session "x" already exists`, false, base); !errors.Is(err, runtime.ErrSessionExists) || runtime.IsStartPostponed(err) {
		t.Fatalf("collision+81 = %v, want ErrSessionExists and no postponement", err)
	}
}

// A postponed start leaves the box the adapter provisioned; it takes the
// same teardown a failed or refused start takes.
func TestStart_Exit81TearsDownBoxAndReturnsPostponed(t *testing.T) {
	dir := t.TempDir()
	createFile := filepath.Join(dir, "create.log")
	stopFile := filepath.Join(dir, "stop.log")
	script := writeScript(t, dir, startExitScript(createFile, stopFile, "waiting for lease", runtime.ExitCodeStartPostponed))
	p := NewProvider(script)

	err := p.Start(context.Background(), "test-sess", runtime.Config{})
	if !runtime.IsStartPostponed(err) || runtime.IsProviderCapacity(err) {
		t.Fatalf("Start error = %v, want a postponement that is not capacity", err)
	}
	if !strings.Contains(err.Error(), "waiting for lease") {
		t.Fatalf("Start error = %v, want the adapter's stderr", err)
	}
	if got := readLog(t, stopFile); !strings.Contains(got, "stop test-sess") {
		t.Fatalf("stop log = %q, want the box torn down after a postponement", got)
	}
}

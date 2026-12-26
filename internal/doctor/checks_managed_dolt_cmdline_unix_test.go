//go:build unix

package doctor

import (
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/pidutil"
)

// TestManagedDoltDoctorPSCmdlineRunsUnderAUTF8Locale covers the ps fallback
// used where there is no /proc. ps renders a non-ASCII byte by the locale's
// character set (macOS prints "é" as "M-CM-)" under C), so whatever the
// caller's locale, the doctor must run it under the UTF-8 locale pidutil
// picks. It inspects the command rather than a live process: where /proc is
// readable the doctor never reaches ps. That ps prints a path as written
// under that locale is proved against a real process in pidutil.
func TestManagedDoltDoctorPSCmdlineRunsUnderAUTF8Locale(t *testing.T) {
	var probe exec.Cmd
	pidutil.UseUTF8Locale(&probe)
	if probe.Env == nil {
		t.Skip("no UTF-8 locale on this host to read ps output under")
	}
	want := probe.Env[len(probe.Env)-1]

	t.Setenv("LC_ALL", "C")
	// Environ drops all but the last value of a repeated key, as exec does.
	env := managedDoltDoctorPSCmdline(t.Context(), os.Getpid()).Environ()
	if !slices.Contains(env, want) || slices.Contains(env, "LC_ALL=C") {
		t.Fatalf("doctor's ps does not run under %s when the caller's LC_ALL is C", want)
	}
}

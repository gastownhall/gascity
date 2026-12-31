package main

// The work-outcome veto's production wiring: the GC_HOOK_DEADLINE glue behind
// the CallerDeadline seam, and the city memo claimHookWork installs for reads
// past withheld rows.

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/citylayout"
)

// TestHookClaimCallerDeadlineReadsGCHookDeadline: the CallerDeadline seam's
// production default reads GC_HOOK_DEADLINE. A deadline still ahead when the
// process started is that deadline less the margin a hook keeps to exit, from
// the nil seam and from the one applyDefaults installs alike. A deadline that
// had passed when the process started, one that does not parse, and none at
// all are no deadline.
func TestHookClaimCallerDeadlineReadsGCHookDeadline(t *testing.T) {
	deadline := hookProcessStart.Add(10 * time.Minute).UTC()
	t.Setenv(hookDeadlineEnv, deadline.Format(time.RFC3339Nano))
	want := deadline.Add(-hookArchiveMargin(deadline, hookProcessStart))
	if got, ok := hookClaimCallerDeadline(); !ok || !got.Equal(want) {
		t.Fatalf("hookClaimCallerDeadline() = %v, %t; want %v, true", got, ok, want)
	}
	var ops hookClaimOps
	if got, ok := ops.callerDeadline(); !ok || !got.Equal(want) {
		t.Fatalf("the seam's production default = %v, %t; want %v, true", got, ok, want)
	}
	ops.applyDefaults()
	if ops.CallerDeadline == nil {
		t.Fatal("applyDefaults installed no CallerDeadline")
	}
	if got, ok := ops.CallerDeadline(); !ok || !got.Equal(want) {
		t.Fatalf("applyDefaults' CallerDeadline = %v, %t; want %v, true", got, ok, want)
	}
	for _, stale := range []string{hookProcessStart.Add(-time.Second).UTC().Format(time.RFC3339Nano), "not-a-time", ""} {
		t.Setenv(hookDeadlineEnv, stale)
		if got, ok := hookClaimCallerDeadline(); ok {
			t.Fatalf("GC_HOOK_DEADLINE=%q: hookClaimCallerDeadline() = %v, true; want none", stale, got)
		}
	}
}

// TestClaimHookWorkInstallsTheCityMemo: claimHookWork installs the city's file
// memo, so a second claim over the same answer of withheld rows does not read
// past them again, and the memo lives in the city's runtime directory.
func TestClaimHookWorkInstallsTheCityMemo(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte("[workspace]\nname = \"memo-city\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY", dir)
	cfg, err := loadCityConfig(dir, io.Discard)
	if err != nil {
		t.Fatalf("load city config: %v", err)
	}
	ledger := newVetoLedger(t)
	rows, _ := withheldRows(ledger, 1, 2)
	workQuery := "printf '%s' '" + vetoRows(rows...) + "'"
	env := []string{"BEADS_DIR=" + filepath.Join(dir, ".beads")}
	opts := continuationOptions()
	opts.WithheldContinuation = "printf '[]'"
	opts.Env = env
	opts.DrainAck = false
	claim := func() (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := claimHookWork(newHookCity(dir, cfg), workQuery, dir, env, []hookStore{{dir: dir, env: env}}, opts, func(string, error) {}, &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}
	// Without --drain-ack, a no_work answer exits 1 (writeHookClaimDrain).
	code, out, first := claim()
	if code > 1 || !strings.Contains(out, `"reason":"no_work"`) || !strings.Contains(first, "1 bounded read past them found nothing to claim") {
		t.Fatalf("first claim = exit %d stdout=%q, want a read past the withheld rows; stderr=%s", code, out, first)
	}
	code, out, second := claim()
	if code > 1 || !strings.Contains(out, `"reason":"no_work"`) || !strings.Contains(second, "ago found nothing to claim, and its first answer is unchanged") {
		t.Fatalf("second claim = exit %d stdout=%q, want the city memo to answer; stderr=%s", code, out, second)
	}
	if _, err := os.Stat(filepath.Join(citylayout.RuntimeDataDir(dir), hookWithheldMemoFileName)); err != nil {
		t.Fatalf("the city memo file: %v", err)
	}
}

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This file executes the generated commands rather than reading them.
//
// The property under test is the one the whole federation exists for and the
// one a string assertion cannot reach: a leg the reader could not open or read
// must NOT arrive at the consumer as "no work". `gc ready` answers a dead leg
// with a non-zero exit naming the rig, because a short array is
// indistinguishable from an empty queue (cmd/gc/ready_federation.go). If the
// generated shell captured that exit into an empty $r and fell through to the
// next tier, the query would print "[]" and exit 0, and the whole slice would
// buy nothing. The single-store tiers hold the same property against a failing
// `bd` (workquery_fails_loudly_test.go).
//
// So each case runs the real generated script against a fake `gc` that fails the
// way a dead rig makes it fail, and asserts the script's own exit status and
// stdout.

// deadLegStderr is what `gc ready` writes when a rig store cannot be opened —
// the shape readyRigLegStores produces. The tests assert it reaches the caller's
// stderr, because the exit code alone does not name the rig.
const deadLegStderr = `gc ready: rig "rig-A" store: stat .gc/beads.json: not a directory`

// fakeGCReadyFails is a `gc` stand-in whose `ready` subcommand fails the way a
// dead leg makes the real one fail: nothing on stdout, the rig named on stderr,
// non-zero exit.
const fakeGCReadyFails = `#!/bin/sh
case "$1" in
  ready) printf '%s\n' '` + deadLegStderr + `' >&2; exit 1 ;;
  *) printf '[]' ;;
esac
`

// fakeGCReadyServes answers every `gc ready` with one routed bead, so a case can
// tell "the tier fired" apart from "the tier was skipped".
const fakeGCReadyServes = `#!/bin/sh
case "$1" in
  ready) printf '[{"id":"gcg-1","status":"open","issue_type":"task"}]' ;;
  *) printf '[]' ;;
esac
`

// federatedTopology is a split city on bd-1.0.5 semantics.
func federatedTopology() QueryTopology {
	return QueryTopology{Beads: BeadsConfig{BDCompatibility: BeadsBDCompatibility105}, FederatedReady: true}
}

func singleStoreTopology() QueryTopology {
	return QueryTopology{Beads: BeadsConfig{BDCompatibility: BeadsBDCompatibility105}}
}

// TestFederatedWorkQueryPropagatesADeadLeg is the load-bearing test of this
// slice: the routed tier's reader fails, and the work query must fail with it.
func TestFederatedWorkQueryPropagatesADeadLeg(t *testing.T) {
	a := &Agent{Name: "worker"}
	res := runGeneratedQuery(t, a.EffectiveWorkQueryFor(federatedTopology()), map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
	}, fakeGCReadyFails)

	if res.exit == 0 {
		t.Fatalf("the federated work_query exited 0 over a dead leg and printed %q; a work query that answers a failed federated read with an empty array has re-created the exact fail-open `gc ready` exits non-zero to close", res.stdout)
	}
	if strings.Contains(res.stdout, "[]") {
		t.Errorf("the federated work_query printed %q over a dead leg; `[]` is what the consumer reads as \"no work\"", res.stdout)
	}
	if !strings.Contains(res.stderr, "rig-A") {
		t.Errorf("work_query stderr = %q, want the dead rig named — an exit code the operator cannot attribute to a store is not a diagnosis", res.stderr)
	}
}

// TestFederatedAssignedReadyTierPropagatesADeadLeg covers the OTHER federated
// tier of the same script. It is a separate case because the tiers fail through
// different clauses, and the assigned tier runs first: a swallow there is
// invisible in the routed tier's result.
func TestFederatedAssignedReadyTierPropagatesADeadLeg(t *testing.T) {
	a := &Agent{Name: "worker"}
	res := runGeneratedQuery(t, a.EffectiveAssignedReadyQueryFor(federatedTopology()), map[string]string{
		"GC_SESSION_ID": "worker-sess",
	}, fakeGCReadyFails)

	if res.exit == 0 {
		t.Fatalf("the federated assigned_ready_query exited 0 over a dead leg and printed %q; assigned graph work would read as \"nothing assigned to me\"", res.stdout)
	}
	if !strings.Contains(res.stderr, "rig-A") {
		t.Errorf("assigned_ready_query stderr = %q, want the dead rig named", res.stderr)
	}
}

// TestFederatedPoolDemandPropagatesADeadLeg pins the reconciler half. This one
// already had the discipline (the count-form's `|| exit $?` chain predates the
// federation); the case exists so the swap cannot quietly remove it, because a
// zero count is what stops a pool from spawning.
func TestFederatedPoolDemandPropagatesADeadLeg(t *testing.T) {
	a := &Agent{Name: "worker"}
	res := runGeneratedQuery(t, a.EffectivePoolDemandQueryFor(federatedTopology()), nil, fakeGCReadyFails)

	if res.exit == 0 {
		t.Fatalf("the federated scale_check exited 0 over a dead leg and printed %q; a count of 0 is what drains a pool", res.stdout)
	}
	if strings.TrimSpace(res.stdout) == "0" {
		t.Errorf("the federated scale_check printed a count of 0 over a dead leg; \"no demand\" and \"could not read the demand\" must not be the same answer")
	}
}

// fakeBDFails is a `bd` stand-in that fails every subcommand the way an
// unreadable store makes the real one fail. The single-store work query still
// shells `bd` for its crash-recovery tier (`bd list --status in_progress`)
// even after ga-g4odhq moved every ready read onto `gc ready`, so this is what
// exercises THAT tier's fall-through.
//
// It appends each invocation to $FAKE_BD_LOG so a case can prove the failure
// injection was reached at all, not merely that the script exited somewhere.
const fakeBDFails = `#!/bin/sh
[ -n "$FAKE_BD_LOG" ] && printf '%s\n' "$*" >> "$FAKE_BD_LOG"
printf 'bd: store unreadable\n' >&2
exit 1
`

// fakeGCFails is a `gc` stand-in that fails every subcommand the way an
// unreadable store makes the real `gc ready` fail. It logs its arguments to
// $FAKE_GC_LOG so a case can prove the failure it injected was invoked.
const fakeGCFails = `#!/bin/sh
[ -n "$FAKE_GC_LOG" ] && printf '%s\n' "$*" >> "$FAKE_GC_LOG"
printf 'gc: store unreadable\n' >&2
exit 1
`

// TestSingleStoreRoutedReadFailureFailsTheWorkQuery is the single-store mirror
// of TestFederatedWorkQueryPropagatesADeadLeg. It used to pin the opposite —
// that a single-store city swallowed the ready read's failure and fell through
// to "[]" — and that fall-through is what drained live seats as idle while the
// reader was missing from their PATH. With no session identity only the routed
// tier reads, so the failure under test is that tier's.
//
// The failing binary is `gc`, and it has to be: every ready read goes through
// `gc ready` on every topology, so that the Go-side gc.work_outcome veto always
// applies. Installing the failure as `bd` would leave the routed tier reading a
// healthy stub and the case would pass no matter what the tiers did.
func TestSingleStoreRoutedReadFailureFailsTheWorkQuery(t *testing.T) {
	a := &Agent{Name: "worker"}
	command := a.EffectiveWorkQueryFor(singleStoreTopology())
	if strings.Contains(command, "bd ready") {
		t.Fatalf("the single-store work_query shells `bd ready`, which cannot see the gc.work_outcome veto: %q", command)
	}
	gcLog := filepath.Join(t.TempDir(), "gc-invocations")
	res := runGeneratedQueryWithBD(t, command, map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
		"FAKE_GC_LOG":       gcLog,
	}, fakeGCFails, fakeBDFails)
	invocations, err := os.ReadFile(gcLog)
	if err != nil || !strings.Contains(string(invocations), "ready") {
		t.Fatalf("the failing `gc` was never asked for `ready` (log=%q, err=%v); a case whose failure injection is not invoked proves nothing", invocations, err)
	}
	if res.exit == 0 {
		t.Fatalf("the single-store work_query exited 0 over a failing `gc ready` and printed %q; that is the answer an idle queue gives", res.stdout)
	}
	if strings.Contains(res.stdout, "[]") {
		t.Errorf("single-store work_query printed %q over a failing `gc ready`", res.stdout)
	}
	for _, want := range []string{"gc work query: gc ready failed (exit 1)", "gc: store unreadable"} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("single-store work_query stderr = %q, want %q", res.stderr, want)
		}
	}
}

// TestFederatedWorkQueryServesTheRoutedTier proves the failure cases above are
// not passing because the script exits before it reaches a reader.
func TestFederatedWorkQueryServesTheRoutedTier(t *testing.T) {
	a := &Agent{Name: "worker"}
	res := runGeneratedQuery(t, a.EffectiveWorkQueryFor(federatedTopology()), map[string]string{
		"GC_SESSION_ORIGIN": "ephemeral",
	}, fakeGCReadyServes)
	if res.exit != 0 {
		t.Fatalf("the federated work_query exited %d over a healthy reader (stderr=%q)", res.exit, res.stderr)
	}
	if !strings.Contains(res.stdout, "gcg-1") {
		t.Fatalf("the federated work_query printed %q, want the routed graph bead the federated reader served", res.stdout)
	}
}

// generatedQueryResult is one execution of a generated command.
type generatedQueryResult struct {
	stdout string
	stderr string
	exit   int
}

// fakeBDEmpty answers every `bd` subcommand with an empty array, so only the
// `gc ready` tiers can decide a federated query's outcome.
const fakeBDEmpty = "#!/bin/sh\nprintf '[]'\n"

// runGeneratedQuery runs a generated command with a fake `gc` (and a `bd` that
// answers everything with an empty array, so only the `gc ready` tiers can
// decide the outcome) first on PATH, and reports its streams and exit status.
func runGeneratedQuery(t *testing.T, command string, env map[string]string, gcScript string) generatedQueryResult {
	t.Helper()
	return runGeneratedQueryWithBD(t, command, env, gcScript, fakeBDEmpty)
}

// runGeneratedQueryWithBD is runGeneratedQuery with the `bd` stand-in chosen by
// the caller, for the single-store cases whose tiers shell `bd` rather than `gc`
// and would otherwise never reach the injected failure.
func runGeneratedQueryWithBD(t *testing.T, command string, env map[string]string, gcScript, bdScript string) generatedQueryResult {
	t.Helper()
	tmp := t.TempDir()
	writeFakeBin(t, filepath.Join(tmp, "gc"), gcScript)
	writeFakeBin(t, filepath.Join(tmp, "bd"), bdScript)

	commandEnv := []string{"PATH=" + tmp + string(os.PathListSeparator) + os.Getenv("PATH")}
	for k, v := range env {
		commandEnv = append(commandEnv, k+"="+v)
	}
	stdout, stderr, exit := runShellCommandCapture(t, command, commandEnv)
	return generatedQueryResult{stdout: stdout, stderr: stderr, exit: exit}
}

func writeFakeBin(t *testing.T, path, script string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake %s: %v", filepath.Base(path), err)
	}
}

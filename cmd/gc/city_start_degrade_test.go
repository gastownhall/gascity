package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// managedDoltUnreachableFragment is the stable prefix of the bd provider's
// data-safety refusal (examples/bd/assets/scripts/gc-beads-bd.sh, op_init):
// the message a rig's init prints when the managed Dolt server cannot be
// reached while an existing store is being inspected.
const managedDoltUnreachableFragment = "managed Dolt server unreachable while inspecting existing store"

// Degradation-failure selectors for newTwoRigDegradeCity: which scope the
// spy provider refuses to init.
const (
	degradeFailQcore = "qcore"
	degradeFailCity  = "city"
)

// The spy helpers below are shared with city_runtime_reload_degrade_test.go:
// both degrade tests inject the same provider failure at the per-scope exec
// boundary so a fix inside startBeadsLifecycle is exercised by both.

// writeOneScopeFailingBeadsSpy writes an exec bead-provider script that records
// every op to logFile as its tab-separated argv (one op per line, so scope
// paths with spaces survive), answers every op with success, and fails
// "init" for exactly one scope directory with the provider's own refusal on
// stderr and exit status 1 — status 2 would be read as "not needed" by
// runProviderOpWithEnv. The init argv contract is
// "init <scopeDir> <prefix> [<doltDatabase>]" (initBeadsForDirWithExecutor),
// so the scope is $2 and the store name reported is $4, falling back to $3.
//
// The script is deliberately NOT named gc-beads-bd.sh: that basename makes
// contract.ProviderUsesBDContract and execProviderUsesCanonicalBdScopeFiles
// classify it as the managed-Dolt provider and routes init through port,
// publication and scope-readiness machinery that is not under test here.
func writeOneScopeFailingBeadsSpy(t *testing.T, logFile, failingScope string) string {
	t.Helper()
	content := `#!/bin/sh
{ printf '%s\t' "$@"; echo; } >> "` + logFile + `"
case "$1" in
  init)
    if [ "$2" = "` + failingScope + `" ]; then
      echo "` + managedDoltUnreachableFragment + ` '${4:-$3}'; refusing to force-reinitialize (data-safety). retry once the Dolt server is reachable." >&2
      exit 1
    fi
    mkdir -p "$2/.beads"
    ;;
esac
exit 0
`
	return writeNamedTestScript(t, "spy-beads.sh", content)
}

// readSpyOps returns the ops the spy logged, each as its argv fields; a
// missing log means the provider was never invoked.
func readSpyOps(t *testing.T, logFile string) [][]string {
	t.Helper()
	data, err := os.ReadFile(logFile)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read spy log: %v", err)
	}
	var ops [][]string
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if n := len(fields); n > 0 && fields[n-1] == "" {
			fields = fields[:n-1] // the delimiter after the last argument
		}
		if len(fields) > 0 {
			ops = append(ops, fields)
		}
	}
	return ops
}

// spyOpSummaries renders logged ops for failure messages.
func spyOpSummaries(ops [][]string) []string {
	out := make([]string, 0, len(ops))
	for _, op := range ops {
		out = append(out, strings.Join(op, " "))
	}
	return out
}

// recordedInitScopes extracts, in order, the scope directory of every
// "init" op the spy logged.
func recordedInitScopes(ops [][]string) []string {
	var scopes []string
	for _, op := range ops {
		if len(op) >= 2 && op[0] == "init" {
			scopes = append(scopes, op[1])
		}
	}
	return scopes
}

// initScopeRecorded reports whether the spy was asked to init dir.
func initScopeRecorded(scopes []string, dir string) bool {
	for _, scope := range scopes {
		if scope == dir {
			return true
		}
	}
	return false
}

// stderrLineReportsUnserved reports whether out carries one line naming rig
// as left unserved: the degraded-rig report the lifecycle prints, with the
// init failure's own message in it. A bare rig-name match is not enough —
// a scope path can contain the name too.
func stderrLineReportsUnserved(out, rig string) bool {
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, `init rig "`+rig+`" beads:`) &&
			strings.Contains(line, managedDoltUnreachableFragment) &&
			strings.Contains(line, "; leaving the rig unserved") {
			return true
		}
	}
	return false
}

// newTwoRigDegradeCity builds the city directory the degrade tests use — a
// city scope and two rig scopes — with the spy failing init for the selected
// scope. It returns the paths and the spy's op log.
func newTwoRigDegradeCity(t *testing.T, failing string) (cityPath, qcorePath, t3codePath, logFile string) {
	t.Helper()
	clearGCEnv(t)
	cityPath = filepath.Join(t.TempDir(), "city")
	qcorePath = filepath.Join(cityPath, "rigs", "qcore")
	t3codePath = filepath.Join(cityPath, "rigs", "t3code")
	for _, dir := range []string{qcorePath, t3codePath} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %q: %v", dir, err)
		}
	}
	failingScope := qcorePath
	if failing == degradeFailCity {
		failingScope = cityPath
	}
	logFile = filepath.Join(t.TempDir(), "beads-ops.log")
	t.Setenv("GC_BEADS", "exec:"+writeOneScopeFailingBeadsSpy(t, logFile, failingScope))
	// Registered after the GC_BEADS Setenv so its LIFO cleanup still sees the
	// spy provider and its "stop" op lands there instead of on a missing
	// gc-beads-bd.sh shim.
	cleanupManagedDoltTestCity(t, cityPath)
	return cityPath, qcorePath, t3codePath, logFile
}

// twoRigDegradeConfig returns the city config both degrade tests start from:
// the default city agents plus the two rigs.
func twoRigDegradeConfig(qcorePath, t3codePath string) *config.City {
	cfg := config.DefaultCity("test-city")
	cfg.Rigs = []config.Rig{
		{Name: "qcore", Path: qcorePath},
		{Name: "t3code", Path: t3codePath},
	}
	return &cfg
}

// TestPrepareCityForSupervisorPreparesCityWhenOneRigBeadsInitFails is the
// start-path twin of the reload degrade test: when exactly one rig's bead
// store cannot be initialized, prepareCityForSupervisor must still succeed
// — its caller publishes the city only on nil, so today no session of any
// scope starts — with the city scope and every healthy rig initialized and
// the failed rig reported by name as unserved, rather than returning
// `beads lifecycle: init rig "qcore" beads: ...` for the whole city.
//
// The provider failure is the exact shape of the incident: the bd
// provider's data-safety refusal for one rig while the city scope and the
// other rig's local stores are healthy.
func TestPrepareCityForSupervisorPreparesCityWhenOneRigBeadsInitFails(t *testing.T) {
	cityPath, qcorePath, t3codePath, logFile := newTwoRigDegradeCity(t, degradeFailQcore)
	cfg := twoRigDegradeConfig(qcorePath, t3codePath)

	var stderr bytes.Buffer
	var progress []string
	err := prepareCityForSupervisor(cityPath, "test-city", cfg, &stderr, func(status string) {
		progress = append(progress, status)
	})

	ops := readSpyOps(t, logFile)
	scopes := recordedInitScopes(ops)
	if !initScopeRecorded(scopes, cityPath) {
		t.Fatalf("the fake bead provider was never asked to init the city scope %q; ops=%v progress=%v stderr=%q", cityPath, spyOpSummaries(ops), progress, stderr.String())
	}
	if err != nil {
		t.Fatalf(`city start refused because rig "qcore" beads init failed: err=%q; recorded init scopes=%v (city initialized=%v, t3code initialized=%v); the city scope and rig "t3code" are never published although their stores are healthy`,
			err, scopes, initScopeRecorded(scopes, cityPath), initScopeRecorded(scopes, t3codePath))
	}
	if !initScopeRecorded(scopes, t3codePath) {
		t.Fatalf(`healthy rig "t3code" (%q) was not initialized; scopes=%v`, t3codePath, scopes)
	}
	if !initScopeRecorded(scopes, qcorePath) {
		t.Fatalf(`rig "qcore" (%q) init was never attempted; scopes=%v`, qcorePath, scopes)
	}
	if !stderrLineReportsUnserved(stderr.String(), "qcore") {
		t.Fatalf("stderr = %q, want the init rig \"qcore\" beads report carrying the provider's refusal and naming the rig unserved", stderr.String())
	}
	// A degraded boot is still a boot: the record of the city's store
	// binding, which every reload is held to, has been taken.
	if _, ok := bootCityStores.Load(filepath.Clean(cityPath)); !ok {
		t.Fatal("bootCityStores holds no record for the city; a degraded boot must still record the city's store binding")
	}
}

// TestUnservedRigsOnlyFailsClosedOnWrappedErrors pins the accessor's
// contract: only a bare unservedRigsError is a degradation. A caller that
// wrapped the lifecycle error — adding its own failure context — must stay
// on the failing path, so the accessor must not see through the wrap. The
// error itself names every unserved rig and reaches each cause.
func TestUnservedRigsOnlyFailsClosedOnWrappedErrors(t *testing.T) {
	causeA := errors.New("store a unreachable")
	causeB := errors.New("store b unreachable")
	e := &unservedRigsError{rigs: []unservedRig{
		{name: "a", err: causeA},
		{name: "b", err: causeB},
	}}
	if partial, ok := unservedRigsOnly(e); !ok || partial != e {
		t.Fatal("unservedRigsOnly rejected its own type")
	}
	if _, ok := unservedRigsOnly(fmt.Errorf("beads lifecycle: %w", e)); ok {
		t.Fatal("unservedRigsOnly saw through a wrapped error; wrapped lifecycle errors must stay fatal")
	}
	if _, ok := unservedRigsOnly(errors.Join(errors.New("other failure"), e)); ok {
		t.Fatal("unservedRigsOnly saw through a joined error; joined errors carry other failures and must stay fatal")
	}
	want := `init rig "a" beads: store a unreachable; leaving the rig unserved; init rig "b" beads: store b unreachable; leaving the rig unserved`
	if got := e.Error(); got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
	if !errors.Is(e, causeA) || !errors.Is(e, causeB) {
		t.Fatal("errors.Is does not reach the individual rig failures")
	}
	if got := len(e.Unwrap()); got != 2 {
		t.Fatalf("Unwrap() yielded %d causes, want 2", got)
	}
}

// TestBeadLifecycleCityScopeInitFailureStaysFatal pins the other side of the
// degrade: a failure of the city scope's own init is not one rig's problem.
// Boot refuses the city and reload keeps the old config, exactly as before
// the per-rig degrade existed.
func TestBeadLifecycleCityScopeInitFailureStaysFatal(t *testing.T) {
	t.Run("boot", func(t *testing.T) {
		cityPath, qcorePath, t3codePath, logFile := newTwoRigDegradeCity(t, degradeFailCity)
		cfg := twoRigDegradeConfig(qcorePath, t3codePath)

		var stderr bytes.Buffer
		err := prepareCityForSupervisor(cityPath, "test-city", cfg, &stderr, nil)
		if err == nil {
			t.Fatal("prepareCityForSupervisor succeeded although the city scope's init failed")
		}
		if !strings.Contains(err.Error(), `beads lifecycle: init city beads:`) || !strings.Contains(err.Error(), managedDoltUnreachableFragment) {
			t.Fatalf("err = %v, want the wrapped city-scope init failure carrying the provider's refusal", err)
		}
		// The rig loop is never reached: no rig was initialized.
		if scopes := recordedInitScopes(readSpyOps(t, logFile)); initScopeRecorded(scopes, qcorePath) || initScopeRecorded(scopes, t3codePath) {
			t.Fatalf("rigs were initialized although the city scope failed: %v", scopes)
		}
		if _, ok := bootCityStores.Load(filepath.Clean(cityPath)); ok {
			t.Fatal("bootCityStores holds a record although the city never booted")
		}
	})
	t.Run("reload", func(t *testing.T) {
		cityPath, qcorePath, t3codePath, _ := newTwoRigDegradeCity(t, degradeFailCity)
		writeTwoRigCityAndSite(t, cityPath, qcorePath, t3codePath, "1")

		cfg, err := config.Load(osFS{}, filepath.Join(cityPath, "city.toml"))
		if err != nil {
			t.Fatalf("load config: %v", err)
		}
		if _, err := config.ApplySiteBindings(osFS{}, cityPath, cfg); err != nil {
			t.Fatalf("apply site bindings: %v", err)
		}
		var stdout, stderr bytes.Buffer
		cr, _, _ := newTwoRigReloadRuntime(t, cityPath, cfg, &stdout, &stderr)

		writeTwoRigCityAndSite(t, cityPath, qcorePath, t3codePath, "2")
		lastProviderName := "fake"
		reply := cr.reloadConfigTraced(context.Background(), &lastProviderName, cityPath, nil, reloadSourceManual)

		if reply.Outcome != reloadOutcomeFailed {
			t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, reloadOutcomeFailed)
		}
		if !strings.Contains(reply.Error, "init city beads:") || !strings.Contains(reply.Error, managedDoltUnreachableFragment) {
			t.Fatalf("reply.Error = %q, want the city-scope init failure carrying the provider's refusal", reply.Error)
		}
		if !strings.Contains(stderr.String(), "keeping old config") {
			t.Fatalf("stderr = %q, want the refusal to keep the old config", stderr.String())
		}
		if got, ok := cityAgentEnvA(cr.cfg); !ok || got != "1" {
			t.Fatalf("city agent env A after refused reload = %q (present=%v), want the old value \"1\"", got, ok)
		}
	})
}

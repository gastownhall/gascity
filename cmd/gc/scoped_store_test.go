package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/splittest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/processgroup/processgrouptest"
	"github.com/gastownhall/gascity/internal/storeref"
)

func noopBdRunner() beads.CommandRunner {
	return func(string, string, ...string) ([]byte, error) {
		return nil, nil
	}
}

// TestScopedBdStoreForCityResolvesWorkspacePinnedBdBinary is the controller-path
// regression for an authoritative external beads binding. The long-lived
// city store replaces its bd command with the workspace-pinned executable,
// but the short-lived, context-bound store used by controller reads must make
// the same selection. BD_BIN alone is not a contract of the bd CLI: unless
// the runner resolves it, exec still finds the ambient `bd` on PATH.
//
// The unconfigured subtest protects the opposite boundary: ordinary cities
// continue to invoke the ambient command named exactly "bd".
func TestScopedBdStoreForCityResolvesWorkspacePinnedBdBinary(t *testing.T) {
	makeCity := func(t *testing.T, workspacePath string) string {
		t.Helper()
		cityDir := t.TempDir()
		cityTOML := "[workspace]\nname = \"demo\"\n"
		if workspacePath != "" {
			cityTOML += "[workspace.env]\nPATH = " + strconv.Quote(workspacePath) + "\n"
		}
		if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityTOML), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(cityDir, ".beads"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(scopeMetadataJSONPath(cityDir), []byte(`{"backend":"postgres","storage_endpoint":"opaque-remote","storage_database":"work","dolt_mode":"server"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		return cityDir
	}

	t.Run("workspace-pinned", func(t *testing.T) {
		pinnedDir := t.TempDir()
		writeExecutable(t, filepath.Join(pinnedDir, "bd"), "#!/bin/sh\nprintf '[]\\n'\n")

		ambientDir := t.TempDir()
		writeExecutable(t, filepath.Join(ambientDir, "bd"), "#!/bin/sh\necho ambient-bd-was-used >&2\nexit 23\n")
		t.Setenv("PATH", ambientDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		store, err := scopedBdStoreForCity(context.Background(), makeCity(t, pinnedDir))
		if err != nil {
			t.Fatalf("scopedBdStoreForCity: %v", err)
		}
		if _, err := store.List(beads.ListQuery{AllowScan: true}); err != nil {
			t.Fatalf("List used ambient bd instead of workspace-pinned bd: %v", err)
		}
	})

	t.Run("unconfigured", func(t *testing.T) {
		ambientDir := t.TempDir()
		writeExecutable(t, filepath.Join(ambientDir, "bd"), "#!/bin/sh\nprintf '[]\\n'\n")
		t.Setenv("PATH", ambientDir+string(os.PathListSeparator)+os.Getenv("PATH"))

		store, err := scopedBdStoreForCity(context.Background(), makeCity(t, ""))
		if err != nil {
			t.Fatalf("scopedBdStoreForCity: %v", err)
		}
		if _, err := store.List(beads.ListQuery{AllowScan: true}); err != nil {
			t.Fatalf("List with default bd command: %v", err)
		}
	})
}

func TestRequireBdBinaryForCityAcceptsAbsoluteBDBinForCompleteBinding(t *testing.T) {
	pinnedDir := t.TempDir()
	writeExecutable(t, filepath.Join(pinnedDir, "bd"), "#!/bin/sh\nexit 0\n")

	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n[workspace.env]\nPATH = "+strconv.Quote(pinnedDir)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityDir, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scopeMetadataJSONPath(cityDir), []byte(`{"backend":"postgres","storage_endpoint":"opaque-remote","storage_database":"work","dolt_mode":"server"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	noBdDir := t.TempDir()
	t.Setenv("PATH", noBdDir)

	if err := requireBdBinaryForCity(cityDir); err != nil {
		t.Fatalf("workspace-pinned bd preflight: %v", err)
	}
}

func TestRequireBdBinaryForCityAcceptsWorkspacePinForManagedCity(t *testing.T) {
	pinnedDir := t.TempDir()
	writeExecutable(t, filepath.Join(pinnedDir, "bd"), "#!/bin/sh\nexit 0\n")

	cityDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n[workspace.env]\nPATH = "+strconv.Quote(pinnedDir)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())

	if err := requireBdBinaryForCity(cityDir); err != nil {
		t.Fatalf("managed-city workspace-pinned bd preflight: %v", err)
	}
}

// TestRequireBdBinaryForCityErrorText pins the three messages the preflight
// produces. They are the whole reason errBdNotOnPath is a sentinel rather
// than a formatted string: an ambient miss gets the remediation hint, while
// a pin or binding fault the operator can actually act on is returned
// verbatim instead of being flattened into "bd not found in PATH".
func TestRequireBdBinaryForCityErrorText(t *testing.T) {
	newCity := func(t *testing.T, cityTOML, metadata string) string {
		t.Helper()
		cityDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityTOML), 0o600); err != nil {
			t.Fatal(err)
		}
		if metadata != "" {
			if err := os.MkdirAll(filepath.Join(cityDir, ".beads"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(scopeMetadataJSONPath(cityDir), []byte(metadata), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", t.TempDir())
		return cityDir
	}

	t.Run("ambient miss keeps the remediation hint", func(t *testing.T) {
		cityDir := newCity(t, "[workspace]\nname = \"demo\"\n", "")
		err := requireBdBinaryForCity(cityDir)
		if err == nil || err.Error() != "bd not found in PATH (install beads or set GC_BEADS=file)" {
			t.Fatalf("requireBdBinaryForCity() = %v, want the ambient-miss message with its remediation", err)
		}
	})

	t.Run("unresolvable pin is returned verbatim", func(t *testing.T) {
		pinDir := t.TempDir() // configured, but holds no bd
		cityTOML := "[workspace]\nname = \"demo\"\n[workspace.env]\nPATH = " + strconv.Quote(pinDir) + "\n"
		cityDir := newCity(t, cityTOML, `{"backend":"postgres","storage_endpoint":"opaque-remote","storage_database":"work"}`)
		err := requireBdBinaryForCity(cityDir)
		if err == nil || err.Error() != "workspace.env PATH is configured but contains no executable bd at an absolute path" {
			t.Fatalf("requireBdBinaryForCity() = %v, want the unresolvable-pin message verbatim", err)
		}
	})

	t.Run("partial binding is returned verbatim", func(t *testing.T) {
		cityDir := newCity(t, "[workspace]\nname = \"demo\"\n", `{"backend":"postgres","storage_endpoint":"opaque-remote"}`)
		err := requireBdBinaryForCity(cityDir)
		if err == nil || !strings.Contains(err.Error(), "partial beads storage binding") {
			t.Fatalf("requireBdBinaryForCity() = %v, want the partial-binding message verbatim", err)
		}
	})
}

func TestBdStoreBackingFindsDirectBdStore(t *testing.T) {
	store := beads.NewBdStore("/city", noopBdRunner())
	got, ok := bdStoreBacking(store)
	if !ok || got != store {
		t.Fatalf("bdStoreBacking() = (%p, %v), want (%p, true)", got, ok, store)
	}
}

func TestBdStoreBackingUnwrapsCachingStore(t *testing.T) {
	inner := beads.NewBdStore("/city", noopBdRunner())
	cached := beads.NewCachingStoreForTest(inner, nil)
	got, ok := bdStoreBacking(cached)
	if !ok || got != inner {
		t.Fatalf("bdStoreBacking() = (%p, %v), want (%p, true)", got, ok, inner)
	}
}

// TestBdStoreBackingUnwrapsCachingAndPolicyLayers proves unwrapping is
// order-independent. Production re-applies policy outside the cache, while
// this inverse stack can still arise in tests and adapters; both must expose
// the *beads.BdStore whose subprocess ga-cdmx6x is about.
func TestBdStoreBackingUnwrapsCachingAndPolicyLayers(t *testing.T) {
	inner := beads.NewBdStore("/city", noopBdRunner())
	policyWrapped := wrapStoreWithBeadPolicies(inner, &config.City{})
	cached := beads.NewCachingStoreForTest(policyWrapped, nil)
	got, ok := bdStoreBacking(cached)
	if !ok || got != inner {
		t.Fatalf("bdStoreBacking() = (%p, %v), want (%p, true)", got, ok, inner)
	}
}

func TestBdStoreBackingReturnsFalseForNonBdStore(t *testing.T) {
	if got, ok := bdStoreBacking(beads.NewMemStore()); ok {
		t.Fatalf("bdStoreBacking() = (%v, true), want ok=false for a MemStore", got)
	}
}

func TestBdStoreBackingReturnsFalseForNil(t *testing.T) {
	if _, ok := bdStoreBacking(nil); ok {
		t.Fatal("bdStoreBacking(nil) ok = true, want false")
	}
}

// TestScopedStoreLikeReturnsNilForNonBdBackedStore proves the mitigation
// leaves non-bd-CLI backends (native, file, exec, mem) untouched — they
// have no subprocess to leak, so callers should keep reading through the
// existing store rather than pay for (or risk breaking) a reconstruction.
func TestScopedStoreLikeReturnsNilForNonBdBackedStore(t *testing.T) {
	scoped, err := scopedStoreLike(context.Background(), "/city", &config.City{}, beads.NewMemStore())
	if err != nil {
		t.Fatalf("scopedStoreLike: %v", err)
	}
	if scoped != nil {
		t.Fatalf("scopedStoreLike() = %v, want nil for a non-bd-backed store", scoped)
	}
}

// TestScopedStoreLikeSelectsCityScopeWhenDirMatchesCityPath proves the
// city/rig branch selection: when the backing BdStore's dir equals
// cityPath, the clone must be built via the city-level env resolution
// (scopedBdStoreForCity), not the rig-level one.
func TestScopedStoreLikeSelectsCityScopeWhenDirMatchesCityPath(t *testing.T) {
	cityDir := t.TempDir()
	writeMinimalCityToml(t, cityDir)
	existing := beads.NewBdStore(cityDir, noopBdRunner())

	scoped, err := scopedStoreLike(context.Background(), cityDir, &config.City{}, existing)
	if err != nil {
		t.Fatalf("scopedStoreLike: %v", err)
	}
	bs, ok := scoped.(*beads.BdStore)
	if !ok {
		t.Fatalf("scopedStoreLike() = %T, want *beads.BdStore", scoped)
	}
	if got := bs.Dir(); got != cityDir {
		t.Fatalf("scoped store Dir() = %q, want city path %q", got, cityDir)
	}
}

// TestScopedStoreLikeSelectsRigScopeWhenDirIsARig proves the rig branch:
// when the backing BdStore's dir is a rig root (not the city root), the
// clone is built via the rig-level env resolution (scopedBdStoreForRig),
// pointed at the rig's own dir.
func TestScopedStoreLikeSelectsRigScopeWhenDirIsARig(t *testing.T) {
	cityDir := t.TempDir()
	writeMinimalCityToml(t, cityDir)
	rigDir := filepath.Join(cityDir, "rigs", "repo")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{Rigs: []config.Rig{{Name: "repo", Path: "rigs/repo"}}}
	existing := beads.NewBdStore(rigDir, noopBdRunner())

	scoped, err := scopedStoreLike(context.Background(), cityDir, cfg, existing)
	if err != nil {
		t.Fatalf("scopedStoreLike: %v", err)
	}
	bs, ok := scoped.(*beads.BdStore)
	if !ok {
		t.Fatalf("scopedStoreLike() = %T, want *beads.BdStore", scoped)
	}
	if got := bs.Dir(); got != rigDir {
		t.Fatalf("scoped store Dir() = %q, want rig dir %q", got, rigDir)
	}
}

// TestScopedStoreLikePreservesBeadPolicyWrapper pins behavioral equivalence,
// not just the backing directory. Production stores are policy-wrapped outside
// the cache; dropping that wrapper from a scoped clone changes zero-value List
// and Ready reads from TierBoth to TierIssues.
func TestScopedStoreLikePreservesBeadPolicyWrapper(t *testing.T) {
	cityDir := t.TempDir()
	writeMinimalCityToml(t, cityDir)
	cfg := &config.City{}
	backing := beads.NewBdStore(cityDir, noopBdRunner())
	cached := beads.NewCachingStoreForTest(backing, nil)
	existing := wrapStoreWithBeadPolicies(cached, cfg)

	scoped, err := scopedStoreLike(context.Background(), cityDir, cfg, existing)
	if err != nil {
		t.Fatalf("scopedStoreLike: %v", err)
	}
	inner, policy, ok := unwrapBeadPolicyStore(scoped)
	if !ok {
		t.Fatalf("scopedStoreLike() = %T, want a policy-wrapped clone", scoped)
	}
	if policy.cfg != cfg {
		t.Fatalf("scoped policy config = %p, want original %p", policy.cfg, cfg)
	}
	if _, ok := inner.(*beads.BdStore); !ok {
		t.Fatalf("scoped policy backing = %T, want *beads.BdStore", inner)
	}
}

// TestControllerScopedStoreLikeReadsWorkHandlesAsTheirStores: the api's list
// active-work lookup reads a store its cache cannot answer through the work
// leg the controller's own Stores() epoch plans for the store's scope
// (api.workLegByName), and a class handle hides the bd backing
// scopedStoreLike rebuilds from. The leg hands the bind the cached city or
// rig store under the handle, so the read still gets the ctx-bound clone the
// raw store gets (ga-cdmx6x), built in the scope's own directory and, under
// the split-strict gate, behind the gate's view; a leg over a store that is
// not bd-backed gets none.
func TestControllerScopedStoreLikeReadsWorkHandlesAsTheirStores(t *testing.T) {
	cityDir := t.TempDir()
	writeMinimalCityToml(t, cityDir)
	rigDir := filepath.Join(cityDir, "rigs", "repo")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cityStore := beads.NewCachingStoreForTest(beads.NewBdStore(cityDir, noopBdRunner()), nil)
	rigStore := beads.NewCachingStoreForTest(beads.NewBdStore(rigDir, noopBdRunner()), nil)
	cs := &controllerState{
		cityName:      "demo",
		cityPath:      cityDir,
		cfg:           &config.City{Rigs: []config.Rig{{Name: "repo", Path: "rigs/repo"}, {Name: "mem", Path: "rigs/mem"}}},
		cityBeadStore: cityStore,
		beadStores:    map[string]beads.Store{"repo": rigStore, "mem": beads.NewMemStore()},
	}
	epochLeg := func(t *testing.T, scope storeref.StoreRef) storeref.TypedLeg {
		t.Helper()
		plan, err := cs.Stores().Plan(storeref.WorkFederation{Kind: storeref.WorkScope, Scope: scope})
		if err != nil {
			t.Fatalf("planning the %s work leg: %v", scope, err)
		}
		var leg storeref.TypedLeg
		storeref.EachTypedLeg(plan, func(l storeref.TypedLeg) { leg = l })
		return leg
	}
	for _, tc := range []struct {
		name    string
		scope   storeref.StoreRef
		wantDir string
	}{
		{"city work leg", storeref.WorkRef, cityDir},
		{"rig work leg", storeref.RigRef("repo"), rigDir},
	} {
		t.Run(tc.name, func(t *testing.T) {
			leg := epochLeg(t, tc.scope)
			bound, cloned, err := cs.ScopedStoreLike(context.Background(), leg)
			if err != nil || !cloned {
				t.Fatalf("ScopedStoreLike = cloned %v, %v; want the ctx-bound clone", cloned, err)
			}
			if beads.SameStore(bound.Strict, leg.Strict) {
				t.Fatalf("bound leg reads %s, the leg's own store; want the clone", beads.PhysicalStoreKey(bound.Strict))
			}
			// The store the leg hands the bind, cloned as ScopedStoreLike
			// clones it: the bd clone in the scope's own directory, behind
			// the gate's view under the split-strict gate.
			var handed beads.Store
			if _, err := storeref.BindLeg(leg, func(s beads.Store) (beads.Store, error) {
				handed = s
				return s, nil
			}); err != nil {
				t.Fatalf("BindLeg: %v", err)
			}
			scoped, err := scopedStoreLike(context.Background(), cityDir, cs.cfg, handed)
			if err != nil || scoped == nil {
				t.Fatalf("scopedStoreLike(%T) = %v, %v; want the ctx-bound clone", handed, scoped, err)
			}
			clone, _, viewed := splittest.ViewFront(scoped)
			if wantViewed := splitStrictSeam != nil; viewed != wantViewed {
				t.Fatalf("scopedStoreLike() = %T, behind the gate's view %v, want %v", scoped, viewed, wantViewed)
			}
			bs, ok := clone.(*beads.BdStore)
			if !ok {
				t.Fatalf("scopedStoreLike() = %T, want the *beads.BdStore clone", clone)
			}
			if got := bs.Dir(); got != tc.wantDir {
				t.Errorf("clone Dir() = %q, want %q", got, tc.wantDir)
			}
		})
	}
	t.Run("leg over a store that is not bd-backed", func(t *testing.T) {
		leg := epochLeg(t, storeref.RigRef("mem"))
		bound, cloned, err := cs.ScopedStoreLike(context.Background(), leg)
		if err != nil || cloned || !beads.SameStore(bound.Strict, leg.Strict) {
			t.Fatalf("ScopedStoreLike over a MemStore = cloned %v, %v; want the leg unchanged", cloned, err)
		}
	})
}

func TestScopedStoreLikeHonorsCanceledResolutionContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	existing := beads.NewBdStore(t.TempDir(), noopBdRunner())

	_, err := scopedStoreLike(ctx, t.TempDir(), &config.City{}, existing)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("scopedStoreLike error = %v, want context.Canceled", err)
	}
}

// TestScopedStoreLikeAvoidsManagedDoltRecovery is a regression test: an
// earlier version of scopedBdStoreForCity/scopedBdStoreForRig called
// bdRuntimeEnvWithError/bdRuntimeEnvForRigWithError (allowRecovery=true),
// which — the first time a city's bd-CLI store is constructed and no
// managed dolt server is yet running — spawns and waits on a real `dolt
// sql-server` before returning env, taking 10+ seconds. That defeats "fast
// bounded mitigation" and, worse, means every concurrent short-budget
// status read would each attempt that recovery simultaneously during
// exactly the kind of incident this bead exists to bound.
// scopedBdStoreForCity/scopedBdStoreForRig must stay on the NoRecovery env
// resolution so this path is fast-fail, not fast-fix, when no managed
// server is reachable.
func TestScopedStoreLikeAvoidsManagedDoltRecovery(t *testing.T) {
	cityDir := t.TempDir()
	writeMinimalCityToml(t, cityDir)

	// bdStoreForCity mirrors how the real shared store gets constructed at
	// controller/CLI startup; its first call materializes
	// .gc/scripts/gc-beads-bd.sh, which is what made a later env
	// resolution believe a managed dolt server ought to exist and attempt
	// to start/recover one.
	realStore := bdStoreForCity(cityDir, cityDir)

	start := time.Now()
	scoped, err := scopedStoreLike(context.Background(), cityDir, &config.City{}, realStore)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("scopedStoreLike took %s, want fast (no managed-dolt recovery attempt)", elapsed)
	}
	if err != nil {
		t.Fatalf("scopedStoreLike: %v", err)
	}
	if _, ok := scoped.(*beads.BdStore); !ok {
		t.Fatalf("scopedStoreLike() = %T, want *beads.BdStore", scoped)
	}
}

// TestScopedBdStoreForCityKillsChildOnCtxCancel is the ga-cdmx6x regression
// test: proves a bd child spawned through scopedBdStoreForCity is killed
// when ctx is canceled, instead of surviving to bdCommandTimeout the way
// the long-lived context.Background()-bound shared store's child would.
// Mirrors TestKillCommandTreeKillsProcessGroup's pidfile pattern
// (internal/beads/bdstore_exec_internal_test.go), applied through the real
// scopedBdStoreForCity construction path instead of a bare exec.Command.
func TestScopedBdStoreForCityKillsChildOnCtxCancel(t *testing.T) {
	processgrouptest.RequireRealProcessSignals(t)
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh unavailable")
	}

	cityDir := t.TempDir()
	writeMinimalCityToml(t, cityDir)

	binDir := t.TempDir()
	pidFile := filepath.Join(binDir, "bd-child.pid")
	writeExecutable(t, filepath.Join(binDir, "bd"), "#!/bin/sh\n"+
		"sleep 30 &\n"+
		"echo \"$!\" > "+pidFile+"\n"+
		"wait\n")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	store, err := scopedBdStoreForCity(ctx, cityDir)
	if err != nil {
		t.Fatalf("scopedBdStoreForCity: %v", err)
	}

	start := time.Now()
	if _, listErr := store.List(beads.ListQuery{AllowScan: true}); listErr == nil {
		t.Fatal("List unexpectedly succeeded against a sleeping bd stub")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("List blocked %s; the 200ms ctx deadline was not honored", elapsed)
	}

	childPid := waitForNonEmptyFileContent(t, pidFile, 5*time.Second)
	for range 50 {
		if err := exec.Command("kill", "-0", childPid).Run(); err != nil {
			return // child is gone
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = exec.Command("kill", "-KILL", childPid).Run()
	t.Fatalf("bd child process %s survived scopedBdStoreForCity's ctx cancellation", childPid)
}

func waitForNonEmptyFileContent(t *testing.T, path string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		data, err := os.ReadFile(path)
		if err == nil && len(strings.TrimSpace(string(data))) > 0 {
			return strings.TrimSpace(string(data))
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s to be written", path)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// fakeProxiedStore stands in for *beads.ProxiedStore, which cannot be built
// outside internal/beads: its constructor demands an admitted beads.Pin, and
// Pin's fields are unexported precisely so the proxied opener cannot be reached
// without a gate pass. That fence is why the unwrap seam is an INTERFACE — a
// caller that type-asserted the concrete store would have no way to test its own
// branch without a live proxy, a real Dolt server and a passing admission.
type fakeProxiedStore struct {
	beads.MemStore
	demoted bool
	bdLeaf  beads.Store
	verdict *beads.ProxiedVerdictError
	report  beads.ProxiedOpenReport
}

func (s *fakeProxiedStore) Demoted() bool                       { return s.demoted }
func (s *fakeProxiedStore) Verdict() *beads.ProxiedVerdictError { return s.verdict }
func (s *fakeProxiedStore) BdLeaf() beads.Store                 { return s.bdLeaf }
func (s *fakeProxiedStore) Report() beads.ProxiedOpenReport     { return s.report }

// TestScopedStoreLikeReturnsNilForNativeProxiedStore is the zero-fork half of
// P2-13, and it is the half that makes `gc status` cost nothing on a proxied
// city.
//
// While the split store's native leaf serves, its reads are library calls over
// bd's proxy: there is no subprocess to bind a deadline to, and handing back a bd
// clone here would make loadStatusSessionSnapshot rebuild a store that forks once
// per read — silently turning the lane's headline property (0 forks, down from 2)
// back into two forks, with every test still green.
func TestScopedStoreLikeReturnsNilForNativeProxiedStore(t *testing.T) {
	cityDir := t.TempDir()
	writeMinimalCityToml(t, cityDir)
	native := &fakeProxiedStore{demoted: false, bdLeaf: beads.NewBdStore(cityDir, noopBdRunner())}

	scoped, err := scopedStoreLike(context.Background(), cityDir, &config.City{}, native)
	if err != nil {
		t.Fatalf("scopedStoreLike: %v", err)
	}
	if scoped != nil {
		t.Fatalf("scopedStoreLike() = %T, want nil while the native leaf serves: the session reads must stay on the wrapper", scoped)
	}
	if got, ok := bdStoreBacking(native); ok {
		t.Fatalf("bdStoreBacking() = (%p, true), want ok=false for a store that is not forking", got)
	}
	// And the same answer through the wrappers a real caller holds.
	wrapped := wrapStoreWithBeadPolicies(beads.NewCachingStoreForTest(native, nil), &config.City{})
	if got, ok := bdStoreBacking(wrapped); ok {
		t.Fatalf("bdStoreBacking(policy(cache(native proxied))) = (%p, true), want ok=false", got)
	}
}

// TestScopedStoreLikeClonesCtxBoundBdStoreForDemotedProxiedStore is the other
// half: after a stand-down the wrapper's reads ARE bd forks, and gc status runs
// them under a 3s deadline (statusSessionSnapshotTimeout). A clone that is not
// bound to that deadline abandons a live bd child instead of killing it, which is
// the leak ga-cdmx6x exists to prevent — so a demoted wrapper must unwrap to its
// bd leaf.
func TestScopedStoreLikeClonesCtxBoundBdStoreForDemotedProxiedStore(t *testing.T) {
	cityDir := t.TempDir()
	writeMinimalCityToml(t, cityDir)
	leaf := beads.NewBdStore(cityDir, noopBdRunner())
	demoted := &fakeProxiedStore{
		demoted: true,
		bdLeaf:  leaf,
		verdict: beads.NewProxiedVerdictError(beads.ProxiedVerdictDatabaseGone, "the database went away", nil),
	}

	backing, ok := bdStoreBacking(demoted)
	if !ok || backing != leaf {
		t.Fatalf("bdStoreBacking(demoted) = (%p, %v), want the bd leaf %p", backing, ok, leaf)
	}

	scoped, err := scopedStoreLike(context.Background(), cityDir, &config.City{}, demoted)
	if err != nil {
		t.Fatalf("scopedStoreLike: %v", err)
	}
	clone, isBd := scoped.(*beads.BdStore)
	if !isBd {
		t.Fatalf("scopedStoreLike() = %T, want a *beads.BdStore clone", scoped)
	}
	if clone == leaf {
		t.Fatal("scopedStoreLike handed back the wrapper's own leaf; that store's runner is fixed to context.Background()")
	}
	if got := clone.Dir(); got != cityDir {
		t.Fatalf("clone Dir() = %q, want the city scope %q", got, cityDir)
	}

	// The clone carries the REQUEST's context: a canceled one refuses instead of
	// building a store whose child outlives the command.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := scopedStoreLike(canceled, cityDir, &config.City{}, demoted); !errors.Is(err, context.Canceled) {
		t.Fatalf("scopedStoreLike(canceled ctx) error = %v, want context.Canceled", err)
	}

	// And through the wrappers a real caller holds.
	wrapped := wrapStoreWithBeadPolicies(beads.NewCachingStoreForTest(demoted, nil), &config.City{})
	if backing, ok := bdStoreBacking(wrapped); !ok || backing != leaf {
		t.Fatalf("bdStoreBacking(policy(cache(demoted))) = (%p, %v), want the bd leaf %p", backing, ok, leaf)
	}
}

// TestBeadPolicyStoreCarriesTheProxiedStoreView pins the seam itself. The policy
// layer is the outermost store every caller holds and it embeds the beads.Store
// interface, so without this forward internal/doctor cannot ask a handle whether
// it has stood down — which is how `gc doctor` came to report a demoted city as
// native.
func TestBeadPolicyStoreCarriesTheProxiedStoreView(t *testing.T) {
	view := &fakeProxiedStore{demoted: true, bdLeaf: beads.NewMemStore()}
	wrapped := wrapStoreWithBeadPolicies(view, &config.City{})

	carried, ok := beads.ProxiedStoreFrom(wrapped)
	if !ok {
		t.Fatal("the policy wrapper hides the proxied store; doctor would report the account at open forever")
	}
	if !carried.Demoted() {
		t.Fatal("the carried view disagrees with the store underneath it")
	}
	if _, ok := beads.ProxiedStoreFrom(wrapStoreWithBeadPolicies(beads.NewMemStore(), &config.City{})); ok {
		t.Fatal("a policy-wrapped MemStore answered as a proxied store")
	}
}

// TestBdStoreBackingGuardsATypedNilProxiedView is council A-F10.
//
// The interface arm read `if v == nil || !v.Demoted()`. `v == nil` is false for
// an interface holding a nil *beads.ProxiedStore — the interface has a type —
// and (*ProxiedStore).Demoted takes s.mu.RLock() on the nil receiver and
// panics. The two neighboring arms (*beads.BdStore, *beads.CachingStore) both
// guard their typed nils explicitly, so this was an inconsistency rather than a
// deliberate choice, and bdStoreBacking is reached from gc status's snapshot
// path where a panic is the whole command.
func TestBdStoreBackingGuardsATypedNilProxiedView(t *testing.T) {
	var typedNil *beads.ProxiedStore
	// Through beads.Store, which is what bdStoreBacking takes; the type switch
	// inside it is what reaches the ProxiedStoreView arm.
	var store beads.Store = typedNil
	// Asserted through reflect rather than `store == nil`: the comparison is
	// the very thing this test is about, and staticcheck rejects it (SA4023)
	// precisely because it can see that an interface with a type is never nil.
	// That is the bug, stated by the linter.
	if value := reflect.ValueOf(store); value.Kind() != reflect.Pointer || !value.IsNil() {
		t.Fatal("the fixture did not build a typed nil; this test would prove nothing")
	}
	if _, ok := store.(beads.ProxiedStoreView); !ok {
		t.Fatal("a *beads.ProxiedStore no longer satisfies ProxiedStoreView, so this test does not " +
			"reach the arm it is about")
	}

	got, ok := bdStoreBacking(store)
	if ok || got != nil {
		t.Fatalf("bdStoreBacking(typed nil) = (%v, %v), want (nil, false)", got, ok)
	}
}

// TestScopedStoreLikeRebuildsBehindTheGatesView is the unit-lane half of
// ga-ylpbsy.94.1: handed one of the split-strict gate's views of a bd-backed
// store (raw or policy-wrapped), scopedStoreLike builds its ctx-bound clone
// from the store under the view and returns it behind the same side of the
// same projection, keeping the policy layer, so the clone's reads stay policed
// against the original's pins.
func TestScopedStoreLikeRebuildsBehindTheGatesView(t *testing.T) {
	saved := splitStrictSeam
	splitStrictSeam = splitStrictGate{}
	t.Cleanup(func() { splitStrictSeam = saved })

	cityDir := t.TempDir()
	writeMinimalCityToml(t, cityDir)
	cfg := &config.City{}
	for _, policy := range []bool{false, true} {
		var raw beads.Store = bdStoreForCity(cityDir, cityDir)
		if policy {
			raw = wrapStoreWithBeadPolicies(raw, cfg)
		}
		for name, view := range map[string]func(beads.Store) beads.Store{
			"class": splitStrictClassView, "work": splitStrictWorkView,
		} {
			viewed := view(raw)
			scoped, err := scopedStoreLike(context.Background(), cityDir, cfg, viewed)
			if err != nil || scoped == nil {
				t.Fatalf("policy=%v %s: scopedStoreLike = %v, %v; want a clone", policy, name, scoped, err)
			}
			front, _, isView := splittest.ViewFront(scoped)
			if !isView {
				t.Fatalf("policy=%v %s: clone %T is not behind the gate", policy, name, scoped)
			}
			if splittest.ProjectionOf(scoped) != splittest.ProjectionOf(viewed) {
				t.Fatalf("policy=%v %s: clone is behind a different projection than the store it cloned", policy, name)
			}
			if _, ok := bdStoreBacking(front); !ok {
				t.Fatalf("policy=%v %s: clone front %T is not bd-backed", policy, name, front)
			}
			if _, wrapped := beadPolicyConfig(front); wrapped != policy {
				t.Fatalf("policy=%v %s: clone policy-wrapped = %v", policy, name, wrapped)
			}
		}
	}
}

// controllerStateWorkLeg is store as the one work leg of a city that holds
// nothing else, as the API's status readers receive a plan's leg.
func controllerStateWorkLeg(t *testing.T, store beads.Store) storeref.TypedLeg {
	t.Helper()
	st := storeref.NewStores(storeref.Topology{Work: storeref.Leg{Ref: storeref.WorkRef, Store: store}}, storeref.StoresOptions{})
	plan, err := st.Plan(storeref.WorkFederation{Kind: storeref.WorkScope, Scope: storeref.WorkRef})
	if err != nil {
		t.Fatal(err)
	}
	var leg storeref.TypedLeg
	storeref.EachTypedLeg(plan, func(l storeref.TypedLeg) { leg = l })
	return leg
}

// TestControllerStateScopedStoreLikeClonesABdBackedLegThroughItsHandle pins
// the typed api.State.ScopedStoreLike (typed-stores T7e.2, R12): handed a plan
// leg over a bd-backed store, it binds the leg to the ctx-bound clone and
// reports it cloned. The bind reaches scopedStoreLike with the raw store the
// plan leg holds, not the class handle the epoch hands out, which
// bdStoreBacking answers "not bd" for, so the clone would silently turn off.
// The bound leg keeps the leg's ref, role and gate role.
func TestControllerStateScopedStoreLikeClonesABdBackedLegThroughItsHandle(t *testing.T) {
	cityDir := t.TempDir()
	writeMinimalCityToml(t, cityDir)
	cs := &controllerState{cityPath: cityDir, cfg: &config.City{}}
	existing := beads.NewBdStore(cityDir, noopBdRunner())
	leg := controllerStateWorkLeg(t, existing)

	if scoped, err := scopedStoreLike(context.Background(), cityDir, cs.cfg, beads.WorkStore{Store: existing}); err != nil || scoped != nil {
		t.Fatalf("scopedStoreLike over the class handle = %v, %v; want (nil, nil), the R12 trap this method avoids", scoped, err)
	}
	bound, cloned, err := cs.ScopedStoreLike(context.Background(), leg)
	if err != nil || !cloned {
		t.Fatalf("ScopedStoreLike = cloned %v, %v; want the ctx-bound clone", cloned, err)
	}
	if beads.SameStore(bound.Strict, existing) || !strings.HasPrefix(beads.PhysicalStoreKey(bound.Strict), "*beads.BdStore:") {
		t.Fatalf("bound leg reads %s, want a new bd store, not %s", beads.PhysicalStoreKey(bound.Strict), beads.PhysicalStoreKey(existing))
	}
	if bound.Ref != leg.Ref || bound.Role != leg.Role || bound.OnError != leg.OnError || bound.Reader.Role() != leg.Reader.Role() {
		t.Fatalf("bound leg = %v/%v/%v/%v, want the leg's %v/%v/%v/%v", bound.Ref, bound.Role, bound.OnError, bound.Reader.Role(), leg.Ref, leg.Role, leg.OnError, leg.Reader.Role())
	}

	mem := controllerStateWorkLeg(t, beads.NewMemStore())
	if got, cloned, err := cs.ScopedStoreLike(context.Background(), mem); err != nil || cloned || !beads.SameStore(got.Strict, mem.Strict) {
		t.Fatalf("ScopedStoreLike over a MemStore = cloned %v, %v; want the leg unchanged", cloned, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, cloned, err := cs.ScopedStoreLike(ctx, leg); !errors.Is(err, context.Canceled) || err.Error() != context.Canceled.Error() || cloned || !beads.IsNilStore(got.Strict) {
		t.Fatalf("ScopedStoreLike under a canceled ctx = cloned %v, %v; want context.Canceled, unwrapped, and a zero leg", cloned, err)
	}
}

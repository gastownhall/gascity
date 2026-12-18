package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeBdProxy is a fabricated process table holding one bd proxy supervisor.
// Signaling it with SIGTERM ends it, the way bd's proxy exits (and takes its
// Dolt child down) on SIGTERM.
type fakeBdProxy struct {
	pid     int
	argv    []string
	alive   bool
	signals []syscall.Signal
}

func installFakeBdProxy(t *testing.T, proxy *fakeBdProxy) *bytes.Buffer {
	t.Helper()
	origAlive, origArgv := bdProxyPIDAlive, bdProxyProcessArgv
	origSignal, origTimeout, origSink := httpRebindSignal, httpRebindStopTimeout, httpRebindStopSink
	t.Cleanup(func() {
		bdProxyPIDAlive, bdProxyProcessArgv = origAlive, origArgv
		httpRebindSignal, httpRebindStopTimeout, httpRebindStopSink = origSignal, origTimeout, origSink
	})
	bdProxyPIDAlive = func(pid int) bool { return proxy != nil && pid == proxy.pid && proxy.alive }
	bdProxyProcessArgv = func(pid int) ([]string, error) {
		if proxy == nil || pid != proxy.pid {
			return nil, errors.New("no such process")
		}
		return proxy.argv, nil
	}
	httpRebindSignal = func(pid int, sig syscall.Signal) error {
		if proxy == nil || pid != proxy.pid {
			t.Fatalf("signaled pid %d, which is not bd's proxy", pid)
		}
		proxy.signals = append(proxy.signals, sig)
		if sig == syscall.SIGTERM {
			proxy.alive = false
		}
		return nil
	}
	httpRebindStopTimeout = time.Second
	var sink bytes.Buffer
	httpRebindStopSink = &sink
	return &sink
}

func writeBdProxyRecord(t *testing.T, root string, pid int) {
	t.Helper()
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	record := `{"pid":` + strconv.Itoa(pid) + `,"port":33071,"schema":2,"kind":"db-proxy"}`
	if err := os.WriteFile(filepath.Join(root, "proxy.pid"), []byte(record), 0o600); err != nil {
		t.Fatal(err)
	}
}

// connectRigToHTTP rewrites a rig's metadata the way `bd connect --force` does:
// backend becomes http, and the old Dolt fields stay behind.
func connectRigToHTTP(t *testing.T, rig string) {
	t.Helper()
	writeScopeBeadsMetadata(t, rig, `{"database":"dolt","backend":"http","dolt_mode":"proxied-server","dolt_database":"hq"}`)
}

// #10101 item 9: `gc rig add`, then `bd connect --force` on the rig, then
// `gc stop`. The rig's provider script ran `bd dolt stop`, which bd refuses on
// an http workspace ("not using Dolt backend"), so stop failed and the rig's
// bd proxy and Dolt child were orphaned. gc must stop that proxy from the
// records under the rig's proxy root, never ask bd, and succeed.
func TestStopRetiresTheManagedDoltOfARigRebindToHTTP(t *testing.T) {
	// The provider script refuses rig a, the way `bd dolt stop` refuses a
	// workspace whose backend is http.
	city := newFanoutTestCity(t, "a")
	if err := persistProviderScopeOwnership(city.path, city.rigA, providerScopeIntent{Transport: "proxied", Target: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := markProviderScopeOwnershipReady(city.path, city.rigA); err != nil {
		t.Fatal(err)
	}
	connectRigToHTTP(t, city.rigA)
	root := filepath.Join(normalizePathForCompare(city.rigA), ".beads", "dolt")
	writeBdProxyRecord(t, root, 4242)
	proxy := &fakeBdProxy{pid: 4242, alive: true, argv: []string{"/usr/local/bin/bd", "db-proxy-child", "--root", root}}
	sink := installFakeBdProxy(t, proxy)

	if err := runProviderOwnedScopesLifecycleOp(city.path, "stop"); err != nil {
		t.Fatalf("stop failed for a rig rebound to http: %v", err)
	}
	if want := []syscall.Signal{syscall.SIGTERM}; !reflect.DeepEqual(proxy.signals, want) {
		t.Fatalf("signals to bd's proxy = %v, want %v", proxy.signals, want)
	}
	data, err := os.ReadFile(city.logPath)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Fields(string(data)), beadsDirsFor(city.path, city.rigB); !reflect.DeepEqual(got, want) {
		t.Fatalf("provider script ran for %#v, want only the Dolt scopes %#v (never `bd dolt stop` on the http rig)", got, want)
	}
	if !strings.Contains(sink.String(), city.rigA) || !strings.Contains(sink.String(), "http") {
		t.Errorf("no binding-changed warning naming the rig: %q", sink.String())
	}
}

// A rig bd itself owned (no gc journal entry, ownership synthesized from the
// proxied binding) loses that binding when it is connected, so gc no longer
// classified it as provider-owned at all and skipped it silently. Its proxy
// must still be retired.
func TestStopRetiresTheProxyOfAnUnjournaledRigRebindToHTTP(t *testing.T) {
	city := newFanoutTestCity(t, "")
	connectRigToHTTP(t, city.rigA)
	root := filepath.Join(normalizePathForCompare(city.rigA), ".beads", "dolt")
	writeBdProxyRecord(t, root, 4243)
	proxy := &fakeBdProxy{pid: 4243, alive: true, argv: []string{"bd", "db-proxy-child", "--root", root}}
	installFakeBdProxy(t, proxy)

	if err := stopBeadsProviderBackend(city.path); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if len(proxy.signals) != 1 || proxy.signals[0] != syscall.SIGTERM {
		t.Fatalf("signals = %v, want one SIGTERM", proxy.signals)
	}
}

// Nothing to stop is a clean stop: no record, or a record whose pid is now
// some other process (bd leaves proxy.pid behind after a SIGKILL).
func TestStopOfAnHTTPRigWithNoLiveProxyIsACleanNoOp(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record bool
		argv   []string
	}{
		{name: "no record"},
		{name: "recycled pid", record: true, argv: []string{"/usr/bin/vim", "notes.txt"}},
		{name: "another root's proxy", record: true, argv: []string{"bd", "db-proxy-child", "--root", "/elsewhere/.beads/dolt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city := newFanoutTestCity(t, "")
			connectRigToHTTP(t, city.rigA)
			root := filepath.Join(normalizePathForCompare(city.rigA), ".beads", "dolt")
			var proxy *fakeBdProxy
			if tc.record {
				writeBdProxyRecord(t, root, 4244)
				proxy = &fakeBdProxy{pid: 4244, alive: true, argv: tc.argv}
			}
			installFakeBdProxy(t, proxy)
			if err := runProviderOwnedScopesLifecycleOp(city.path, "stop"); err != nil {
				t.Fatalf("stop: %v", err)
			}
			if proxy != nil && len(proxy.signals) != 0 {
				t.Fatalf("signaled a process that is not this rig's bd proxy: %v", proxy.signals)
			}
		})
	}
}

// A proxy that does not exit within the budget is reported, not escalated to
// SIGKILL: killing bd's proxy outright would orphan its Dolt child.
func TestStopOfAnHTTPRigReportsAProxyThatWillNotExit(t *testing.T) {
	city := newFanoutTestCity(t, "")
	connectRigToHTTP(t, city.rigA)
	root := filepath.Join(normalizePathForCompare(city.rigA), ".beads", "dolt")
	writeBdProxyRecord(t, root, 4245)
	proxy := &fakeBdProxy{pid: 4245, alive: true, argv: []string{"bd", "db-proxy-child", "--root", root}}
	installFakeBdProxy(t, proxy)
	httpRebindSignal = func(_ int, sig syscall.Signal) error {
		proxy.signals = append(proxy.signals, sig)
		return nil // ignores the signal
	}
	httpRebindStopTimeout = 50 * time.Millisecond

	err := runProviderOwnedScopesLifecycleOp(city.path, "stop")
	if err == nil || !strings.Contains(err.Error(), "4245") {
		t.Fatalf("stop error = %v, want one naming the proxy pid", err)
	}
	for _, sig := range proxy.signals {
		if sig != syscall.SIGTERM {
			t.Fatalf("escalated to %v", sig)
		}
	}
}

// A rig that shares its city's proxy root (`gc beads city migrate-proxied`)
// does not own that proxy; the city scope does. Retiring the rig must not take
// down the proxy serving the city and every other rig.
func TestStopOfAnHTTPRigNeverRetiresTheCitysSharedProxy(t *testing.T) {
	city := newFanoutTestCity(t, "")
	cityRoot := filepath.Join(normalizePathForCompare(city.path), ".beads", "dolt")
	writeScopeBeadsMetadata(t, city.rigA, `{"database":"dolt","backend":"http","dolt_mode":"proxied-server","dolt_database":"hq","dolt_data_dir":"`+cityRoot+`"}`)
	writeBdProxyRecord(t, cityRoot, 4246)
	proxy := &fakeBdProxy{pid: 4246, alive: true, argv: []string{"bd", "db-proxy-child", "--root", cityRoot}}
	installFakeBdProxy(t, proxy)

	if err := stopHTTPRebindScopeBdProxy(city.path, city.rigA); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if len(proxy.signals) != 0 {
		t.Fatalf("a rig retired the city's shared proxy: %v", proxy.signals)
	}
}

// Containment (#10111 review): the proxy root comes from the scope's
// metadata.json, which a repo can carry. An http scope whose metadata or a
// symlinked .beads/dolt points at another scope's proxy root must never steer
// gc stop into signaling that proxy, and must not count as a rebind record.
func TestStopOfAnHTTPRigNeverSignalsAProxyRootedOutsideItsBeads(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, rig, victimRoot string)
	}{
		{name: "dolt_data_dir names a sibling scope's root", setup: func(t *testing.T, rig, victimRoot string) {
			writeScopeBeadsMetadata(t, rig, `{"backend":"http","dolt_mode":"proxied-server","dolt_data_dir":"`+victimRoot+`"}`)
		}},
		{name: "relative dolt_data_dir escapes the scope", setup: func(t *testing.T, rig, victimRoot string) {
			rel, err := filepath.Rel(filepath.Join(rig, ".beads"), victimRoot)
			if err != nil {
				t.Fatal(err)
			}
			writeScopeBeadsMetadata(t, rig, `{"backend":"http","dolt_mode":"proxied-server","dolt_data_dir":"`+rel+`"}`)
		}},
		{name: "symlinked .beads/dolt", setup: func(t *testing.T, rig, victimRoot string) {
			connectRigToHTTP(t, rig)
			link := filepath.Join(rig, ".beads", "dolt")
			if err := os.RemoveAll(link); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(victimRoot, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(victimRoot, link); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "dolt_data_dir names the scope root itself", setup: func(t *testing.T, rig, _ string) {
			writeScopeBeadsMetadata(t, rig, `{"backend":"http","dolt_mode":"proxied-server","dolt_data_dir":"`+normalizePathForCompare(rig)+`"}`)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city := newFanoutTestCity(t, "")
			victimRoot := filepath.Join(normalizePathForCompare(t.TempDir()), "othercity", ".beads", "dolt")
			tc.setup(t, city.rigA, victimRoot)
			if tc.name == "dolt_data_dir names the scope root itself" {
				victimRoot = normalizePathForCompare(city.rigA)
			}
			writeBdProxyRecord(t, victimRoot, 4248)
			proxy := &fakeBdProxy{pid: 4248, alive: true, argv: []string{"bd", "db-proxy-child", "--root", victimRoot}}
			installFakeBdProxy(t, proxy)

			if httpRebindScopeHasBdProxyRecord(city.rigA) {
				t.Fatal("a proxy record outside the scope's .beads counted as the scope's own")
			}
			if err := stopHTTPRebindScopeBdProxy(city.path, city.rigA); err != nil {
				t.Fatalf("stop: %v", err)
			}
			if len(proxy.signals) != 0 {
				t.Fatalf("signaled a proxy rooted outside the scope: %v", proxy.signals)
			}
		})
	}
}

// The hasProviderOwnedRigScope hook: a Beads Cloud (http) city, so the city
// scope is not provider-owned, with a rig gc never journaled that was rebound
// from Dolt to http. gc stop must still reach the rig and retire its proxy.
func TestStopOfAnHTTPCityReachesAnUnjournaledRigRebindToHTTP(t *testing.T) {
	city := newFanoutTestCity(t, "")
	writeScopeBeadsMetadata(t, city.path, `{"backend":"http"}`)
	writeScopeBeadsMetadata(t, city.rigB, `{"backend":"http"}`)
	connectRigToHTTP(t, city.rigA)
	root := filepath.Join(normalizePathForCompare(city.rigA), ".beads", "dolt")
	writeBdProxyRecord(t, root, 4247)
	proxy := &fakeBdProxy{pid: 4247, alive: true, argv: []string{"bd", "db-proxy-child", "--root", root}}
	installFakeBdProxy(t, proxy)

	if owned, err := cityScopeProviderOwned(city.path); err != nil || owned {
		t.Fatalf("fixture: http city provider-owned = %v, %v; want false, nil", owned, err)
	}
	if err := stopBeadsProviderBackend(city.path); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if !reflect.DeepEqual(proxy.signals, []syscall.Signal{syscall.SIGTERM}) {
		t.Fatalf("signals = %v, want one SIGTERM to the rebound rig's proxy", proxy.signals)
	}
}

// An http scope with no proxy record whose metadata still names a Dolt server
// it may have started directly: gc has no record of that server, so stop
// warns instead of silently claiming it is stopped. A proxied-server leftover
// with no record is already stopped and stays quiet.
func TestStopOfAnHTTPRigWarnsAboutAnUnrecordedDirectDoltServer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		metadata string
		warn     bool
	}{
		{name: "dolt_mode server", metadata: `{"backend":"http","dolt_mode":"server","dolt_database":"hq"}`, warn: true},
		{name: "server port left behind", metadata: `{"backend":"http","dolt_server_host":"127.0.0.1","dolt_server_port":33099}`, warn: true},
		{name: "proxied-server leftover", metadata: `{"database":"dolt","backend":"http","dolt_mode":"proxied-server","dolt_database":"hq"}`},
		{name: "clean http metadata", metadata: `{"backend":"http"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city := newFanoutTestCity(t, "")
			writeScopeBeadsMetadata(t, city.rigA, tc.metadata)
			sink := installFakeBdProxy(t, nil)
			if err := stopHTTPRebindScopeBdProxy(city.path, city.rigA); err != nil {
				t.Fatalf("stop: %v", err)
			}
			got := strings.Contains(sink.String(), "cannot verify or stop it")
			if got != tc.warn {
				t.Fatalf("warned = %v, want %v; output: %q", got, tc.warn, sink.String())
			}
			if tc.warn && strings.Contains(tc.metadata, "33099") && !strings.Contains(sink.String(), "port 33099") {
				t.Fatalf("warning does not name the recorded port: %q", sink.String())
			}
		})
	}
}

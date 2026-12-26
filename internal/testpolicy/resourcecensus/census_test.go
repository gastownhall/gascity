package resourcecensus

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gastownhall/gascity/internal/bazeltest"
)

// updateLedgerDoc regenerates test/test-resource-counts.toml and the TESTING.md
// checked resource ledger block when set. Run, from the repository root:
//
//	GC_TEST_REPO_ROOT="$PWD" bazel run //internal/testpolicy/resourcecensus:resourcecensus_test -- -test.run='^TestRepositoryLedgerMatchesCensusAndDocumentation$' -update
var updateLedgerDoc = flag.Bool("update", false, "regenerate test/test-resource-counts.toml and the TESTING.md checked resource ledger block")

func TestScanUsesImportIdentityAndParsedBuildConstraints(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"sample/plain_test.go": &fstest.MapFile{Data: []byte(`package sample

import (
	shell "os/exec"
	clock "time"
)

type localExec struct{}
func (localExec) Command(string) {}
func (localExec) CommandContext(any, string) {}
type localClock struct{}
func (localClock) Sleep(int) {}

func TestResources() {
	shell.Command("one")
	shell.CommandContext(nil, "two")
	clock.Sleep(1)
	{
		shell := localExec{}
		shell.Command("not os/exec")
		shell.CommandContext(nil, "not os/exec")
		clock := localClock{}
		clock.Sleep(1)
	}
}
`)},
		"sample/tagged_test.go": &fstest.MapFile{Data: []byte(`//go:build integration && linux

package sample

import (
	"os/exec"
	"time"
)

func TestTagged() {
	exec.Command("tagged")
	time.Sleep(1)
}
`)},
		"sample/legacy_tagged_test.go": &fstest.MapFile{Data: []byte(`// +build darwin

package sample

import (
	"os/exec"
	"time"
)

func TestLegacyTagged() {
	exec.Command("legacy tagged")
	time.Sleep(1)
}
`)},
		"sample/false_positives_test.go": &fstest.MapFile{Data: []byte(`package sample

type localExec struct{}
func (localExec) Command(string) {}

func TestLocalNamesAreNotStdlibCalls() {
	exec := localExec{}
	exec.Command("not os/exec")
	_ = "time.Sleep(1); exec.Command(comment only)"
	// exec.Command("comment only")
}
`)},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}

	assertCount(t, got, ScopeAll, ResourceSubprocess, 4, 3)
	assertCount(t, got, ScopeUntagged, ResourceSubprocess, 2, 1)
	assertCount(t, got, ScopeAll, ResourceFixedSleep, 3, 3)
	assertCount(t, got, ScopeUntagged, ResourceFixedSleep, 1, 1)
}

func TestScanCountsTmuxDependenciesByImportIdentityAndLiteralCommand(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"sample/resources_test.go": &fstest.MapFile{Data: []byte(`package sample
import (
	"context"
	foreign "example.test/tmuxtest"
	runtimetmux "github.com/gastownhall/gascity/internal/runtime/tmux"
	tmuxtest "github.com/gastownhall/gascity/test/tmuxtest"
	shell "os/exec"
	"testing"
)

type localTmuxTest struct{}
func (localTmuxTest) NewGuard(any) {}
func (localTmuxTest) RequireTmux(any) {}

func TestTmuxResources(t *testing.T) {
	_ = tmuxtest.NewGuard(t)
	_ = tmuxtest.NewGuardWithSocket(t, "isolated")
	tmuxtest.RequireTmux(t)
	tmuxtest.KillAllTestSessions(t)
	_ = tmuxtest.ConfigureProcessEnv(t.TempDir())
	_ = ((shell.Command))(("tmux"), "-V")
	_ = shell.CommandContext(context.Background(), "tmux", "-V")
	_, _ = shell.LookPath("tmux")
	_ = runtimetmux.NewProvider()
	_ = runtimetmux.NewProviderWithConfig(runtimetmux.DefaultConfig())
	_ = runtimetmux.NewSeamBackedWithConfig(runtimetmux.DefaultConfig())
	_ = runtimetmux.NewTmux()
	_ = runtimetmux.NewTmuxWithConfig(runtimetmux.DefaultConfig())

	// Shared-host socket-parent and PID helpers are a separate resource tail.
	_, _, _ = tmuxtest.NewSocketParentDir("", nil)
	_, _ = tmuxtest.HoldAliveSentinel("")
	_ = tmuxtest.PIDPrefixedTempPattern("")
	tmuxtest.SweepOrphanPIDPrefixedDirs("", "", nil)

	local := localTmuxTest{}
	local.NewGuard(t)
	local.RequireTmux(t)
	_ = foreign.NewGuard(t)
	_ = shell.Command("printf", "tmux")
	_ = shell.CommandContext(context.Background(), "printf", "tmux")
	command := "tmux"
	_ = shell.Command(command, "-V")
	_ = "tmuxtest.NewGuard(t); exec.Command(\"tmux\")"
	// tmuxtest.NewGuard(t)
}

func helper(t *testing.T) {
	tmuxtest.RequireTmux(t)
}
`)},
		"sample/tagged_test.go": &fstest.MapFile{Data: []byte(`//go:build integration

package sample
import (
	tmuxtest "github.com/gastownhall/gascity/test/tmuxtest"
	"testing"
)
func TestTaggedTmux(t *testing.T) {
	_ = tmuxtest.NewGuard(t)
}
`)},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeAll, ResourceTmux, 15, 2)
	assertCount(t, got, ScopeUntagged, ResourceTmux, 14, 1)
	assertOccurrenceOwner(t, got, "sample/resources_test.go", ResourceTmux, "TestTmuxResources", true, false)
	assertOccurrenceOwner(t, got, "sample/resources_test.go", ResourceTmux, "helper", false, false)
	assertOccurrenceOwner(t, got, "sample/tagged_test.go", ResourceTmux, "TestTaggedTmux", true, true)
}

func TestScanRejectsTmuxResourceDotImports(t *testing.T) {
	t.Parallel()

	for _, importPath := range []string{
		"github.com/gastownhall/gascity/internal/runtime/tmux",
		"github.com/gastownhall/gascity/test/tmuxtest",
	} {
		importPath := importPath
		t.Run(importPath, func(t *testing.T) {
			t.Parallel()
			_, err := ScanFS(fstest.MapFS{
				"sample/resources_test.go": &fstest.MapFile{Data: []byte("package sample\nimport . \"" + importPath + "\"\nfunc TestTmux() {}\n")},
			})
			requireErrorContains(t, err, `targeted dot import "`+importPath+`" cannot be counted safely`)
		})
	}
}

func TestScanCountsHTTPTestServerConstructorsByImportIdentity(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"sample/resources_test.go": &fstest.MapFile{Data: []byte(`package sample
import (
	foreign "example.test/httptest"
	servers "net/http/httptest"
	"testing"
)

type localServers struct{}
func (localServers) NewServer(any) {}
func (localServers) NewTLSServer(any) {}
func (localServers) NewUnstartedServer(any) {}

func TestHTTPTestServers(t *testing.T) {
	_ = ((servers.NewServer))(nil)
	_ = (((servers)).NewTLSServer)(nil)
	t.Run("nested", func(t *testing.T) {
		_ = ((servers.NewUnstartedServer))(nil)
	})

	local := localServers{}
	local.NewServer(nil)
	local.NewTLSServer(nil)
	local.NewUnstartedServer(nil)
	foreign.NewServer(nil)
	foreign.NewTLSServer(nil)
	foreign.NewUnstartedServer(nil)
	_ = "servers.NewServer(nil); servers.NewTLSServer(nil); servers.NewUnstartedServer(nil)"
	// servers.NewServer(nil)
	// servers.NewTLSServer(nil)
	// servers.NewUnstartedServer(nil)
}
`)},
		"sample/tagged_test.go": &fstest.MapFile{Data: []byte(`//go:build integration

package sample
import (
	"net/http/httptest"
	"testing"
)
func TestTaggedHTTPTestServer(t *testing.T) {
	_ = httptest.NewServer(nil)
}
`)},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeAll, ResourceHTTPTestServer, 4, 2)
	assertCount(t, got, ScopeUntagged, ResourceHTTPTestServer, 3, 1)

	for _, occurrence := range got.Occurrences {
		if occurrence.Resource != ResourceHTTPTestServer {
			continue
		}
		wantOwner := "TestHTTPTestServers"
		wantTagged := false
		if occurrence.Path == "sample/tagged_test.go" {
			wantOwner = "TestTaggedHTTPTestServer"
			wantTagged = true
		}
		if occurrence.PackageDir != "sample" || occurrence.PackageName != "sample" || occurrence.Owner != wantOwner || !occurrence.Runnable || occurrence.Tagged != wantTagged {
			t.Errorf("HTTP test server occurrence = %+v, want package sample/sample owner=%s runnable=true tagged=%t", occurrence, wantOwner, wantTagged)
		}
	}
}

func TestScanCountsNetListenByImportIdentityAndRunnableOwnership(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"sample/resources_test.go": &fstest.MapFile{Data: []byte(`package sample
import (
	foreign "example.test/net"
	sockets "net"
	"testing"
)

type localNet struct{}
func (localNet) Listen(string, string) (any, error) { return nil, nil }

func TestNetListen(t *testing.T) {
	_, _ = ((sockets.Listen))("tcp", "127.0.0.1:0")
	t.Run("nested", func(t *testing.T) {
		_, _ = (((sockets)).Listen)("unix", "socket")
	})
	_, _ = sockets.ListenTCP("tcp", nil)
	_, _ = sockets.ListenUnix("unix", nil)

	local := localNet{}
	_, _ = local.Listen("tcp", "local shadow")
	_, _ = foreign.Listen("tcp", "foreign package")
	lc := sockets.ListenConfig{}
	_, _ = lc.Listen(t.Context(), "tcp", "listen config method")
	_ = "sockets.Listen(\"tcp\", \"string literal\")"
	// sockets.Listen("tcp", "comment")
}

func helper() {
	_, _ = sockets.Listen("tcp", "127.0.0.1:0")
}
`)},
		"sample/tagged_test.go": &fstest.MapFile{Data: []byte(`//go:build integration

package sample
import (
	sockets "net"
	"testing"
)
func TestTaggedNetListen(t *testing.T) {
	_, _ = sockets.Listen("tcp", "127.0.0.1:0")
}
`)},
		"shadow/shadow.go": &fstest.MapFile{Data: []byte(`package shadow
type localNet struct{}
func (localNet) Listen(string, string) (any, error) { return nil, nil }
var sockets localNet
`)},
		"shadow/resources_test.go": &fstest.MapFile{Data: []byte(`package shadow
func TestSiblingShadow() {
	_, _ = sockets.Listen("tcp", "cross-file shadow")
}
`)},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeAll, ResourceNetListen, 6, 2)
	assertCount(t, got, ScopeUntagged, ResourceNetListen, 5, 1)
	assertOccurrenceOwner(t, got, "sample/resources_test.go", ResourceNetListen, "TestNetListen", true, false)
	assertOccurrenceOwner(t, got, "sample/resources_test.go", ResourceNetListen, "helper", false, false)
	assertOccurrenceOwner(t, got, "sample/tagged_test.go", ResourceNetListen, "TestTaggedNetListen", true, true)
}

func TestScanCountsNetListenPacketByImportIdentityAndRunnableOwnership(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"sample/resources_test.go": &fstest.MapFile{Data: []byte(`package sample
import (
	foreign "example.test/net"
	sockets "net"
	"testing"
)

type localNet struct{}
func (localNet) ListenPacket(string, string) (any, error) { return nil, nil }
func (localNet) ListenUDP(string, *sockets.UDPAddr) (any, error) { return nil, nil }
func (localNet) ListenUnixgram(string, *sockets.UnixAddr) (any, error) { return nil, nil }

func TestNetListenPacket(t *testing.T) {
	_, _ = ((sockets.ListenPacket))("udp", "127.0.0.1:0")
	_, _ = sockets.ListenUDP("udp", nil)
	_, _ = sockets.ListenIP("ip", nil)
	t.Run("nested", func(t *testing.T) {
		_, _ = (((sockets)).ListenUnixgram)("unixgram", nil)
	})
	_, _ = sockets.ListenMulticastUDP("udp", nil, nil)

	local := localNet{}
	_, _ = local.ListenPacket("udp", "local shadow")
	_, _ = local.ListenUDP("udp", nil)
	_, _ = local.ListenUnixgram("unixgram", nil)
	_, _ = foreign.ListenPacket("udp", "foreign package")
	lc := sockets.ListenConfig{}
	_, _ = lc.ListenPacket(t.Context(), "udp", "listen config method")
	_, _ = sockets.ListenUnix("unixgram", nil)
	_ = "sockets.ListenPacket(\"udp\", \"string literal\")"
	// sockets.ListenUDP("udp", nil)
}

func helper() {
	_, _ = sockets.ListenUnixgram("unixgram", nil)
}
`)},
		"sample/tagged_test.go": &fstest.MapFile{Data: []byte(`//go:build integration

package sample
import (
	sockets "net"
	"testing"
)
func TestTaggedNetListenPacket(t *testing.T) {
	_, _ = sockets.ListenUDP("udp", nil)
}
`)},
		"shadow/shadow.go": &fstest.MapFile{Data: []byte(`package shadow
type localNet struct{}
func (localNet) ListenUnixgram(string, any) (any, error) { return nil, nil }
var sockets localNet
`)},
		"shadow/resources_test.go": &fstest.MapFile{Data: []byte(`package shadow
func TestSiblingShadow() {
	_, _ = sockets.ListenUnixgram("unixgram", nil)
}
`)},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeAll, ResourceNetListenPacket, 7, 2)
	assertCount(t, got, ScopeUntagged, ResourceNetListenPacket, 6, 1)
	assertOccurrenceOwner(t, got, "sample/resources_test.go", ResourceNetListenPacket, "TestNetListenPacket", true, false)
	assertOccurrenceOwner(t, got, "sample/resources_test.go", ResourceNetListenPacket, "helper", false, false)
	assertOccurrenceOwner(t, got, "sample/tagged_test.go", ResourceNetListenPacket, "TestTaggedNetListenPacket", true, true)
}

func TestScanCountsSyscallListenByImportIdentityAndRunnableOwnership(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"sample/resources_test.go": &fstest.MapFile{Data: []byte(`package sample
import (
	foreign "example.test/syscall"
	calls "syscall"
	"testing"
)

type localSyscall struct{}
func (localSyscall) Listen(int, int) error { return nil }

func TestSyscallListen(t *testing.T) {
	_ = ((calls.Listen))(1, 1)
	t.Run("nested", func(t *testing.T) {
		_ = (((calls)).Listen)(2, 1)
	})

	local := localSyscall{}
	_ = local.Listen(3, 1)
	_ = foreign.Listen(4, 1)
	_, _ = calls.Socket(calls.AF_UNIX, calls.SOCK_STREAM, 0)
	_ = calls.Bind(5, nil)
	_ = "calls.Listen(6, 1)"
	// calls.Listen(7, 1)
}

func helper() {
	_ = calls.Listen(8, 1)
}
`)},
		"sample/tagged_test.go": &fstest.MapFile{Data: []byte(`//go:build integration

package sample
import (
	calls "syscall"
	"testing"
)
func TestTaggedSyscallListen(t *testing.T) {
	_ = calls.Listen(9, 1)
}
`)},
		"shadow/shadow.go": &fstest.MapFile{Data: []byte(`package shadow
type localSyscall struct{}
func (localSyscall) Listen(int, int) error { return nil }
var calls localSyscall
`)},
		"shadow/resources_test.go": &fstest.MapFile{Data: []byte(`package shadow
func TestSiblingShadow() {
	_ = calls.Listen(10, 1)
}
`)},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeAll, ResourceSyscallListen, 4, 2)
	assertCount(t, got, ScopeUntagged, ResourceSyscallListen, 3, 1)
	assertOccurrenceOwner(t, got, "sample/resources_test.go", ResourceSyscallListen, "TestSyscallListen", true, false)
	assertOccurrenceOwner(t, got, "sample/resources_test.go", ResourceSyscallListen, "helper", false, false)
	assertOccurrenceOwner(t, got, "sample/tagged_test.go", ResourceSyscallListen, "TestTaggedSyscallListen", true, true)
}

func TestScanCountsNetListenConfigByReceiverIdentityAndRunnableOwnership(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"sample/resources_test.go": &fstest.MapFile{Data: []byte(`package sample
import (
	foreign "example.test/net"
	sockets "net"
	"testing"
)

type localListenConfig struct{}
func (localListenConfig) Listen(any, string, string) (any, error) { return nil, nil }
func (localListenConfig) ListenPacket(any, string, string) (any, error) { return nil, nil }
func newListenConfig() sockets.ListenConfig { return sockets.ListenConfig{} }
func newListenConfigPointer() *sockets.ListenConfig { return &sockets.ListenConfig{} }
type listenConfigAlias = sockets.ListenConfig

func TestNetListenConfig(t *testing.T) {
	value := sockets.ListenConfig{}
	_, _ = ((value.Listen))(nil, "tcp", "127.0.0.1:0")
	pointer := &sockets.ListenConfig{}
	_, _ = pointer.Listen(nil, "tcp", "127.0.0.1:0")
	var typed sockets.ListenConfig
	_, _ = typed.Listen(nil, "tcp", "127.0.0.1:0")
	var typedPointer *sockets.ListenConfig
	_, _ = typedPointer.Listen(nil, "tcp", "127.0.0.1:0")
	alias := value
	_, _ = alias.Listen(nil, "tcp", "127.0.0.1:0")
	factory := newListenConfig()
	_, _ = factory.Listen(nil, "tcp", "127.0.0.1:0")
	_, _ = newListenConfigPointer().Listen(nil, "tcp", "127.0.0.1:0")
	_, _ = new(sockets.ListenConfig).Listen(nil, "tcp", "127.0.0.1:0")
	holder := struct{ Config sockets.ListenConfig }{}
	_, _ = holder.Config.Listen(nil, "tcp", "127.0.0.1:0")
	configs := []sockets.ListenConfig{{}}
	_, _ = configs[0].Listen(nil, "tcp", "127.0.0.1:0")
	_, _ = (&listenConfigAlias{}).Listen(nil, "tcp", "127.0.0.1:0")
	_, _ = (&sockets.ListenConfig{}).Listen(nil, "tcp", "127.0.0.1:0")

	local := localListenConfig{}
	_, _ = local.Listen(nil, "tcp", "local shadow")
	_, _ = local.ListenPacket(nil, "udp", "local shadow")
	foreignConfig := foreign.ListenConfig{}
	_, _ = foreignConfig.Listen(nil, "tcp", "foreign package")
	_, _ = foreignConfig.ListenPacket(nil, "udp", "foreign package")
	_, _ = value.ListenPacket(nil, "udp", "127.0.0.1:0")
	_, _ = newListenConfigPointer().ListenPacket(nil, "udp", "127.0.0.1:0")
	_, _ = new(sockets.ListenConfig).ListenPacket(nil, "udp", "127.0.0.1:0")
	_, _ = holder.Config.ListenPacket(nil, "udp", "127.0.0.1:0")
	_, _ = configs[0].ListenPacket(nil, "udp", "127.0.0.1:0")
	_, _ = sockets.Listen("tcp", "127.0.0.1:0")
	_ = "value.Listen(nil, \"tcp\", \"string literal\")"
	// value.Listen(nil, "tcp", "comment")
}

func helper(config sockets.ListenConfig) {
	_, _ = config.Listen(nil, "tcp", "127.0.0.1:0")
}
`)},
		"sample/tagged_test.go": &fstest.MapFile{Data: []byte(`//go:build integration

package sample
import (
	sockets "net"
	"testing"
)
func TestTaggedNetListenConfig(t *testing.T) {
	config := sockets.ListenConfig{}
	_, _ = config.ListenPacket(nil, "udp", "127.0.0.1:0")
}
`)},
		"shadow/shadow.go": &fstest.MapFile{Data: []byte(`package shadow
type localListenConfig struct{}
func (localListenConfig) Listen(any, string, string) (any, error) { return nil, nil }
var config localListenConfig
`)},
		"shadow/resources_test.go": &fstest.MapFile{Data: []byte(`package shadow
func TestSiblingShadow() {
	_, _ = config.Listen(nil, "tcp", "cross-file shadow")
}
`)},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeAll, ResourceNetListenConfig, 19, 2)
	assertCount(t, got, ScopeUntagged, ResourceNetListenConfig, 18, 1)
	assertOccurrenceOwner(t, got, "sample/resources_test.go", ResourceNetListenConfig, "TestNetListenConfig", true, false)
	assertOccurrenceOwner(t, got, "sample/resources_test.go", ResourceNetListenConfig, "helper", false, false)
	assertOccurrenceOwner(t, got, "sample/tagged_test.go", ResourceNetListenConfig, "TestTaggedNetListenConfig", true, true)
}

func TestScanCountsListenerHelpersByExactPackageAndImportIdentity(t *testing.T) {
	t.Parallel()
	listenerHelper := ResourceListenerHelper

	t.Run("cataloged helpers retain lexical ownership", func(t *testing.T) {
		t.Parallel()
		files := fstest.MapFS{
			"cmd/gc/helpers.go": &fstest.MapFile{Data: []byte(`package main
func runSupervisor() {}
func startControllerSocket() {}
func runController() {}
func registryBrowserLogin() {}
func managedDoltPortAvailableForHost() {}
func startNudgeWakeListener() {}
func uncatalogedListenerHelper() {}
`)},
			"cmd/gc/resources_test.go": &fstest.MapFile{Data: []byte(`package main
import (
	capability "github.com/gastownhall/gascity/internal/runtime/runtimecapability"
	acceptance "github.com/gastownhall/gascity/test/acceptance/helpers"
	foreigncap "example.test/internal/runtime/runtimecapability"
	foreignacceptance "example.test/acceptance/helpers"
	"testing"
)
func TestListenerHelpers(t *testing.T) {
	((runSupervisor))()
	startControllerSocket()
	runController()
	registryBrowserLogin()
	managedDoltPortAvailableForHost()
	startNudgeWakeListener()
	((capability.Run))()
	((acceptance.WriteSupervisorConfig))()
	foreigncap.Run()
	foreignacceptance.WriteSupervisorConfig()
	uncatalogedListenerHelper()
	_ = "runSupervisor()"
	// startControllerSocket()
	{
		runSupervisor := func() {}
		runSupervisor()
	}
}
func listenerHelper() { runController() }
`)},
			"cmd/gc/tagged_test.go": &fstest.MapFile{Data: []byte(`//go:build integration

package main
import "testing"
func TestTaggedListenerHelper(t *testing.T) { registryBrowserLogin() }
`)},
			"cmd/gc/wrong_package_test.go": &fstest.MapFile{Data: []byte(`package main_test
import "testing"
func runSupervisor() {}
func TestWrongPackage(t *testing.T) { runSupervisor() }
`)},
			"test/dashport/harness.go": &fstest.MapFile{Data: []byte(`//go:build integration

package dashport_test
func newHarness() {}
`)},
			"test/dashport/projection_test.go": &fstest.MapFile{Data: []byte(`//go:build integration

package dashport_test
import "testing"
func TestDashportHarness(t *testing.T) { ((newHarness))() }
`)},
		}

		got, err := ScanFS(files)
		if err != nil {
			t.Fatalf("ScanFS: %v", err)
		}
		assertCount(t, got, ScopeAll, listenerHelper, 11, 3)
		assertCount(t, got, ScopeUntagged, listenerHelper, 9, 1)
		assertOccurrenceOwner(t, got, "cmd/gc/resources_test.go", listenerHelper, "TestListenerHelpers", true, false)
		assertOccurrenceOwner(t, got, "cmd/gc/resources_test.go", listenerHelper, "listenerHelper", false, false)
		assertOccurrenceOwner(t, got, "cmd/gc/tagged_test.go", listenerHelper, "TestTaggedListenerHelper", true, true)
		assertOccurrenceOwner(t, got, "test/dashport/projection_test.go", listenerHelper, "TestDashportHarness", true, true)
	})

	t.Run("default imported helper uses its declared package name", func(t *testing.T) {
		t.Parallel()
		got, err := ScanFS(fstest.MapFS{
			"sample/resources_test.go": &fstest.MapFile{Data: []byte(`package sample
import "github.com/gastownhall/gascity/test/acceptance/helpers"
func TestDefaultImport() { acceptancehelpers.WriteSupervisorConfig() }
`)},
		})
		if err != nil {
			t.Fatalf("ScanFS: %v", err)
		}
		assertCount(t, got, ScopeAll, listenerHelper, 1, 1)
		assertCount(t, got, ScopeUntagged, listenerHelper, 1, 1)
	})

	t.Run("same-package exported helpers reject lexical shadows", func(t *testing.T) {
		t.Parallel()
		got, err := ScanFS(fstest.MapFS{
			"internal/runtime/runtimecapability/runner.go": &fstest.MapFile{Data: []byte(`package runtimecapability
func Run() {}
`)},
			"internal/runtime/runtimecapability/runner_test.go": &fstest.MapFile{Data: []byte(`package runtimecapability
import "testing"
func TestRuntimeCapability(t *testing.T) {
	((Run))()
	{
		Run := func() {}
		Run()
	}
}
`)},
			"test/acceptance/helpers/env.go": &fstest.MapFile{Data: []byte(`package acceptancehelpers
func WriteSupervisorConfig() {}
`)},
			"test/acceptance/helpers/env_test.go": &fstest.MapFile{Data: []byte(`package acceptancehelpers
import "testing"
func TestSupervisorConfig(t *testing.T) {
	((WriteSupervisorConfig))()
	{
		WriteSupervisorConfig := func() {}
		WriteSupervisorConfig()
	}
}
`)},
		})
		if err != nil {
			t.Fatalf("ScanFS: %v", err)
		}
		assertCount(t, got, ScopeAll, listenerHelper, 2, 2)
		assertCount(t, got, ScopeUntagged, listenerHelper, 2, 2)
		assertOccurrenceOwner(t, got, "internal/runtime/runtimecapability/runner_test.go", listenerHelper, "TestRuntimeCapability", true, false)
		assertOccurrenceOwner(t, got, "test/acceptance/helpers/env_test.go", listenerHelper, "TestSupervisorConfig", true, false)
	})

	t.Run("same package name in a different directory is not the helper package", func(t *testing.T) {
		t.Parallel()
		got, err := ScanFS(fstest.MapFS{
			"other/helpers.go": &fstest.MapFile{Data: []byte(`package main
func runSupervisor() {}
`)},
			"other/helpers_test.go": &fstest.MapFile{Data: []byte(`package main
import "testing"
func TestWrongDirectory(t *testing.T) { runSupervisor() }
`)},
		})
		if err != nil {
			t.Fatalf("ScanFS: %v", err)
		}
		assertCount(t, got, ScopeAll, listenerHelper, 0, 0)
		assertCount(t, got, ScopeUntagged, listenerHelper, 0, 0)
	})

	t.Run("cross-file package function value is not a helper declaration", func(t *testing.T) {
		t.Parallel()
		got, err := ScanFS(fstest.MapFS{
			"cmd/gc/helpers.go": &fstest.MapFile{Data: []byte(`package main
var runSupervisor = func() {}
`)},
			"cmd/gc/helpers_test.go": &fstest.MapFile{Data: []byte(`package main
import "testing"
func TestFunctionValue(t *testing.T) { runSupervisor() }
`)},
		})
		if err != nil {
			t.Fatalf("ScanFS: %v", err)
		}
		assertCount(t, got, ScopeAll, listenerHelper, 0, 0)
		assertCount(t, got, ScopeUntagged, listenerHelper, 0, 0)
	})

	t.Run("same-package method is not a helper declaration", func(t *testing.T) {
		t.Parallel()
		got, err := ScanFS(fstest.MapFS{
			"cmd/gc/method.go": &fstest.MapFile{Data: []byte(`package main
type helperReceiver struct{}
func (helperReceiver) runSupervisor() {}
`)},
			"cmd/gc/method_test.go": &fstest.MapFile{Data: []byte(`package main
func TestMethod() { helperReceiver{}.runSupervisor() }
`)},
		})
		if err != nil {
			t.Fatalf("ScanFS: %v", err)
		}
		assertCount(t, got, ScopeAll, listenerHelper, 0, 0)
		assertCount(t, got, ScopeUntagged, listenerHelper, 0, 0)
	})

	t.Run("same-package helper requires a package declaration", func(t *testing.T) {
		t.Parallel()
		got, err := ScanFS(fstest.MapFS{
			"cmd/gc/missing_test.go": &fstest.MapFile{Data: []byte(`package main
import "testing"
func TestMissingListenerHelper(t *testing.T) { runSupervisor() }
`)},
		})
		if err != nil {
			t.Fatalf("ScanFS: %v", err)
		}
		assertCount(t, got, ScopeAll, listenerHelper, 0, 0)
		assertCount(t, got, ScopeUntagged, listenerHelper, 0, 0)
	})
}

func TestResolveBindingsRetainsOnlyNetListenReceiverTypes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		source string
		want   int
	}{
		{
			name: "net Listen receiver only",
			source: `package sample
import sockets "net"
func exercise() {
	config := sockets.ListenConfig{}
	_ = 1 + 2
	_, _ = config.Listen(nil, "tcp", "127.0.0.1:0")
}
`,
			want: 1,
		},
		{
			name: "no net import",
			source: `package sample
type localConfig struct{}
func (localConfig) Listen(any, string, string) (any, error) { return nil, nil }
func exercise() {
	config := localConfig{}
	_ = 1 + 2
	_, _ = config.Listen(nil, "tcp", "local")
}
`,
			want: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fileSet := token.NewFileSet()
			file, err := parser.ParseFile(fileSet, "sample/resources_test.go", tt.source, parser.SkipObjectResolution)
			if err != nil {
				t.Fatalf("ParseFile: %v", err)
			}
			bindings := resolveBindings(fileSet, file, newEmptyPackageImporter(), "resourcecensus.local/test")
			if got := len(bindings.expressionTypes); got != tt.want {
				t.Fatalf("retained expression types = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestScanCountsCmdGCProcessGlobalsByLexicalOwnership(t *testing.T) {
	t.Parallel()

	const resources = `package main

import (
	operating "os"
	testpkg "testing"
)

type localOS struct{}
func (localOS) Setenv(string, string) {}
func (localOS) Unsetenv(string) {}
func (localOS) Clearenv() {}
func (localOS) Chdir(string) {}

type localTesting struct{}
func (localTesting) Setenv(string, string) {}
func (localTesting) Chdir(string) {}

func skipSlowCmdGCTest(t *testpkg.T, reason string) {}

func TestResources(t *testpkg.T) {
	((t)).Setenv("KEY", "does not count")
	t.Chdir("does-not-count")
	((operating).Setenv)("DIRECT", "value")
	operating.Unsetenv("DIRECT")
	operating.Clearenv()
	operating.Chdir("elsewhere")
	((skipSlowCmdGCTest))(t, "process-backed")
	func(inner *testpkg.T) {
		inner.Setenv("INNER", "does not count")
		inner.Chdir("does-not-count")
	}(t)
	func(tb testpkg.TB) {
		tb.Setenv("TB", "does not count")
		tb.Chdir("does-not-count")
	}(t)
	func(value testpkg.T) {
		value.Setenv("VALUE", "does not count")
		value.Chdir("does-not-count")
	}(testpkg.T{})
	func(pointer *testpkg.TB) {
		pointer.Setenv("POINTER", "does not count")
		pointer.Chdir("does-not-count")
	}(nil)
	{
		operating := localOS{}
		operating.Setenv("SHADOW", "value")
		operating.Unsetenv("SHADOW")
		operating.Clearenv()
		operating.Chdir("shadow-dir")
		t := localTesting{}
		t.Setenv("SHADOW", "value")
		t.Chdir("shadow-dir")
		skipSlowCmdGCTest := func(*testpkg.T, string) {}
		skipSlowCmdGCTest(nil, "shadow")
	}
	_ = "os.Setenv and t.Chdir in strings do not count"
}
	`
	taggedResources := strings.Replace(resources, "func skipSlowCmdGCTest(t *testpkg.T, reason string) {}\n\n", "", 1)
	files := fstest.MapFS{
		"cmd/gc/resources_test.go": &fstest.MapFile{Data: []byte(resources)},
		"cmd/gc/tagged_test.go":    &fstest.MapFile{Data: []byte("//go:build integration\n\n" + taggedResources)},
		"other/resources_test.go":  &fstest.MapFile{Data: []byte(strings.Replace(resources, "package main", "package other", 1))},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}

	assertCount(t, got, ScopeAll, ResourceEnvironment, 9, 3)
	assertCount(t, got, ScopeUntagged, ResourceEnvironment, 6, 2)
	assertCount(t, got, ScopeCmdGCUntagged, ResourceEnvironment, 3, 1)
	assertCount(t, got, ScopeAll, ResourceCWD, 3, 3)
	assertCount(t, got, ScopeUntagged, ResourceCWD, 2, 2)
	assertCount(t, got, ScopeCmdGCUntagged, ResourceCWD, 1, 1)
	assertCount(t, got, ScopeAll, ResourceSlowProcessGate, 5, 3)
	assertCount(t, got, ScopeUntagged, ResourceSlowProcessGate, 4, 2)
	assertCount(t, got, ScopeCmdGCUntagged, ResourceSlowProcessGate, 2, 1)
}

func TestScanExcludesTestingReceiverSetenvChdirFromEnvironmentAndCWD(t *testing.T) {
	t.Parallel()

	source := `package sample

import (
	operating "os"
	testpkg "testing"
)

func exercise(t *testpkg.T) {
	t.Setenv("KEY", "value")
	operating.Setenv("KEY", "value")
	t.Chdir("work")
	operating.Chdir("work")
}
`
	got, err := ScanFS(fstest.MapFS{
		"sample/resources_test.go": &fstest.MapFile{Data: []byte(source)},
	})
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeUntagged, ResourceEnvironment, 1, 1)
	assertCount(t, got, ScopeUntagged, ResourceCWD, 1, 1)
}

func TestTestingParameterObjectsRecognizesOnlyExactTypes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		parameter string
		want      int
	}{
		{name: "pointer testing T", parameter: "*testpkg.T", want: 1},
		{name: "testing TB", parameter: "testpkg.TB", want: 1},
		{name: "testing T value", parameter: "testpkg.T", want: 0},
		{name: "pointer testing TB", parameter: "*testpkg.TB", want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			source := fmt.Sprintf(`package sample
import testpkg "testing"
func exercise(t %s) {
	t.Setenv("KEY", "value")
	t.Chdir("work")
}
`, tt.parameter)
			fileSet := token.NewFileSet()
			file, err := parser.ParseFile(fileSet, "sample/resources_test.go", source, parser.SkipObjectResolution)
			if err != nil {
				t.Fatalf("ParseFile: %v", err)
			}
			bindings := resolveBindings(fileSet, file, newEmptyPackageImporter(), "resourcecensus.local/test")
			objects, err := testingParameterObjects(file, bindings)
			if err != nil {
				t.Fatalf("testingParameterObjects: %v", err)
			}
			if got := len(objects); got != tt.want {
				t.Fatalf("recognized testing parameters = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestScanCountsEachDirectOSProcessGlobalMutation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		call     string
		resource Resource
	}{
		{name: "setenv", call: `operating.Setenv("KEY", "value")`, resource: ResourceEnvironment},
		{name: "unsetenv", call: `operating.Unsetenv("KEY")`, resource: ResourceEnvironment},
		{name: "clearenv", call: `operating.Clearenv()`, resource: ResourceEnvironment},
		{name: "chdir", call: `operating.Chdir("work")`, resource: ResourceCWD},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			source := fmt.Sprintf(`package sample
import operating "os"
func exercise() { %s }
`, tt.call)
			got, err := ScanFS(fstest.MapFS{
				"sample/resources_test.go": &fstest.MapFile{Data: []byte(source)},
			})
			if err != nil {
				t.Fatalf("ScanFS: %v", err)
			}
			assertCount(t, got, ScopeUntagged, tt.resource, 1, 1)
		})
	}
}

func TestScanResolvesProcessGlobalShadowsFromSiblingSource(t *testing.T) {
	t.Parallel()

	got, err := ScanFS(fstest.MapFS{
		"sample/shadow.go": &fstest.MapFile{Data: []byte(`package sample
import "os"
type localProcess struct{}
func (localProcess) Setenv(string, string) {}
func (localProcess) Chdir(string) {}
var process localProcess
func productionMutationIsContextOnly() { os.Setenv("KEY", "value") }
`)},
		"sample/resources_test.go": &fstest.MapFile{Data: []byte(`package sample
func TestResources() {
	process.Setenv("KEY", "value")
	process.Chdir("work")
}
`)},
	})
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	if len(got.Occurrences) != 0 {
		t.Fatalf("cross-file local receivers counted as resources: %+v", got.Occurrences)
	}
}

func TestScanAllowsVersionedDefaultImportWhosePackageNameDiffersFromPathBase(t *testing.T) {
	t.Parallel()

	for _, importPath := range []string{"example.test/process/v2", "gopkg.in/process.v2"} {
		importPath := importPath
		t.Run(importPath, func(t *testing.T) {
			t.Parallel()
			source := fmt.Sprintf(`package sample
import %q
func TestResources() {
	process.Setenv("KEY", "value")
	process.Chdir("work")
}
	`, importPath)
			got, err := ScanFS(fstest.MapFS{
				"sample/resources_test.go": &fstest.MapFile{Data: []byte(source)},
			})
			if err != nil {
				t.Fatalf("ScanFS: %v", err)
			}
			if len(got.Occurrences) != 0 {
				t.Fatalf("non-target default import counted as resources: %+v", got.Occurrences)
			}
		})
	}
}

func TestScanSlowHelperUsesLexicalObjectsAndCrossFileOwnership(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"owned/helper_test.go": &fstest.MapFile{Data: []byte(`package owned
import "testing"
func skipSlowCmdGCTest(t *testing.T, reason string) {}
func TestSameFile(t *testing.T) { skipSlowCmdGCTest(t, "same file") }
`)},
		"owned/cross_file_test.go": &fstest.MapFile{Data: []byte(`package owned
import "testing"
func TestCrossFile(t *testing.T) { skipSlowCmdGCTest(t, "cross file") }
`)},
		"owned/shadow_test.go": &fstest.MapFile{Data: []byte(`package owned
import "testing"
func TestShadows(t *testing.T) {
	skipSlowCmdGCTest := func(*testing.T, string) {}
	skipSlowCmdGCTest(t, "local variable")
	func(skipSlowCmdGCTest func(*testing.T, string)) {
		skipSlowCmdGCTest(t, "parameter")
	}(skipSlowCmdGCTest)
}
`)},
		"wrong/helper_test.go": &fstest.MapFile{Data: []byte(`package wrong
func skipSlowCmdGCTest() {}
`)},
		"wrong/cross_file_test.go": &fstest.MapFile{Data: []byte(`package wrong
func TestWrongSignature() { skipSlowCmdGCTest() }
`)},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeUntagged, ResourceSlowProcessGate, 3, 2)
}

func TestSlowHelperOwnershipRequiresDirectoryAndPackage(t *testing.T) {
	t.Parallel()

	got, err := ScanFS(fstest.MapFS{
		"owned/helper_test.go": &fstest.MapFile{Data: []byte(`package shared
import "testing"
func skipSlowCmdGCTest(t *testing.T, reason string) {}
`)},
		"elsewhere/call_test.go": &fstest.MapFile{Data: []byte(`package shared
import "testing"
func TestDifferentDirectory(t *testing.T) { skipSlowCmdGCTest(t, "not owned") }
`)},
		"owned/external_test.go": &fstest.MapFile{Data: []byte(`package shared_test
import "testing"
func TestDifferentPackage(t *testing.T) { skipSlowCmdGCTest(t, "not owned") }
`)},
	})
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeUntagged, ResourceSlowProcessGate, 1, 1)
}

func TestSlowHelperRequiresReceiverlessExactSignature(t *testing.T) {
	t.Parallel()

	got, err := ScanFS(fstest.MapFS{
		"receiver/helper_test.go": &fstest.MapFile{Data: []byte(`package receiver
import "testing"
type helper struct{}
func (helper) skipSlowCmdGCTest(t *testing.T, reason string) {}
`)},
		"wrong_type/helper_test.go": &fstest.MapFile{Data: []byte(`package wrongtype
import "testing"
func skipSlowCmdGCTest(t *testing.T, reason int) {}
func TestWrongType(t *testing.T) { skipSlowCmdGCTest(t, 1) }
`)},
		"wrong_first/helper_test.go": &fstest.MapFile{Data: []byte(`package wrongfirst
type localT struct{}
func skipSlowCmdGCTest(t *localT, reason string) {}
func TestWrongFirstType() { skipSlowCmdGCTest(nil, "not owned") }
`)},
		"result/helper_test.go": &fstest.MapFile{Data: []byte(`package result
import "testing"
func skipSlowCmdGCTest(t *testing.T, reason string) bool { return false }
func TestResult(t *testing.T) { skipSlowCmdGCTest(t, "not owned") }
`)},
		"arity/helper_test.go": &fstest.MapFile{Data: []byte(`package arity
import "testing"
func skipSlowCmdGCTest(t *testing.T, reason string) {}
func TestWrongArity(t *testing.T) { skipSlowCmdGCTest(t) }
`)},
	})
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeUntagged, ResourceSlowProcessGate, 1, 1)
}

func TestScanDoesNotCountUnownedSlowHelperName(t *testing.T) {
	t.Parallel()

	got, err := ScanFS(fstest.MapFS{
		"sample/sample_test.go": &fstest.MapFile{Data: []byte(`package sample
import "testing"
func TestUnresolvedName(t *testing.T) {
	skipSlowCmdGCTest(t, "there is no package helper")
}
`)},
	})
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeUntagged, ResourceSlowProcessGate, 0, 0)
}

func TestScanRejectsMultipleCanonicalSlowHelpersPerPackage(t *testing.T) {
	t.Parallel()

	_, err := ScanFS(fstest.MapFS{
		"sample/first_test.go": &fstest.MapFile{Data: []byte(`package sample
import "testing"
func skipSlowCmdGCTest(t *testing.T, reason string) {}
`)},
		"sample/second_test.go": &fstest.MapFile{Data: []byte(`package sample
import "testing"
func skipSlowCmdGCTest(t *testing.T, reason string) {}
`)},
	})
	requireErrorContains(t, err, "package sample has multiple canonical declarations")
}

func TestCmdGCUntaggedScopeRequiresExactPathSegment(t *testing.T) {
	t.Parallel()

	census := Census{Occurrences: []Occurrence{
		{Path: "cmd/gc/owned_test.go", Resource: ResourceEnvironment},
		{Path: "cmd/gc-extra/not_owned_test.go", Resource: ResourceEnvironment},
		{Path: "cmd/gc/tagged_test.go", Tagged: true, Resource: ResourceEnvironment},
	}}
	assertCount(t, census, ScopeCmdGCUntagged, ResourceEnvironment, 1, 1)
}

func TestScanTreatsImplicitPlatformFilenameConstraintsAsTagged(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{}
	for _, name := range []string{
		"sample/sample_linux_test.go",
		"sample/sample_amd64_test.go",
		"sample/sample_windows_arm64_test.go",
		"sample/linux_feature_test.go",
		"sample/sample_linux_extra_test.go",
		"sample/ordinary_test.go",
	} {
		files[name] = &fstest.MapFile{Data: []byte("package sample\nimport \"time\"\nfunc TestResource() { time.Sleep(1) }\n")}
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeAll, ResourceFixedSleep, 6, 6)
	assertCount(t, got, ScopeUntagged, ResourceFixedSleep, 3, 3)
}

func TestScanTreatsGoSyslistPastPresentAndFutureSuffixesAsTagged(t *testing.T) {
	t.Parallel()

	names := []string{
		"sample/sample_hurd_test.go",
		"sample/sample_nacl_test.go",
		"sample/sample_zos_test.go",
		"sample/sample_amd64p32_test.go",
		"sample/sample_armbe_test.go",
		"sample/sample_arm64be_test.go",
		"sample/sample_mips64p32_test.go",
		"sample/sample_mips64p32le_test.go",
		"sample/sample_ppc_test.go",
		"sample/sample_riscv_test.go",
		"sample/sample_s390_test.go",
		"sample/sample_sparc_test.go",
		"sample/sample_sparc64_test.go",
		"sample/sample_linux_test.go",
	}
	files := fstest.MapFS{}
	for _, name := range names {
		files[name] = &fstest.MapFile{Data: []byte("package sample\nimport \"time\"\nfunc TestResource() { time.Sleep(1) }\n")}
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeAll, ResourceFixedSleep, len(names), len(names))
	assertCount(t, got, ScopeUntagged, ResourceFixedSleep, 0, 0)
}

func TestScanUsesFilenamePrefixBeforeFirstDotForPlatformConstraint(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"sample/sample_linux.v2_test.go": &fstest.MapFile{Data: []byte("package sample\nimport \"time\"\nfunc TestResource() { time.Sleep(1) }\n")},
		"sample/sample.v2_linux_test.go": &fstest.MapFile{Data: []byte("package sample\nimport \"time\"\nfunc TestResource() { time.Sleep(1) }\n")},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeAll, ResourceFixedSleep, 2, 2)
	assertCount(t, got, ScopeUntagged, ResourceFixedSleep, 1, 1)
}

func TestScanUnwrapsParenthesizedCallsWithoutLosingLexicalIdentity(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"sample/resources_test.go": &fstest.MapFile{Data: []byte(`package sample
import (
	shell "os/exec"
	clock "time"
)
type localExec struct{}
func (localExec) Command(string) {}
func (localExec) CommandContext(any, string) {}
type localClock struct{}
func (localClock) Sleep(int) {}
func TestResources() {
	((shell).Command)("one")
	(((shell)).CommandContext)(nil, "two")
	((clock).Sleep)(1)
	{
		shell := localExec{}
		((shell).Command)("shadow")
		(((shell)).CommandContext)(nil, "shadow")
		clock := localClock{}
		((clock).Sleep)(1)
	}
}
`)},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeUntagged, ResourceSubprocess, 2, 1)
	assertCount(t, got, ScopeUntagged, ResourceFixedSleep, 1, 1)
}

func TestScanFailsClosedWhenCandidateQualifierBindingIsMissing(t *testing.T) {
	t.Parallel()

	_, err := ScanFS(fstest.MapFS{
		"sample/unresolved_test.go": &fstest.MapFile{Data: []byte(`package sample
import (
	"example.test/process/v2"
	"fmt"
)
func TestResource() {
	_ = fmt.Sprint
	process.Setenv("KEY", "value")
	missing.Command("worker")
}
`)},
	})
	requireErrorContains(t, err, `resource candidate qualifier "missing" has no lexical binding`)
}

func TestCheckTestingReceiverBindingFailsClosedForUnboundReceiver(t *testing.T) {
	t.Parallel()

	for _, method := range []string{"Setenv", "Chdir"} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()

			receiver := ast.NewIdent("missing")
			call := &ast.CallExpr{Fun: &ast.SelectorExpr{X: receiver, Sel: ast.NewIdent(method)}}
			err := checkTestingReceiverBinding(call, bindingInfo{}, method)
			requireErrorContains(t, err, `testing resource receiver "missing" has no lexical binding`)
		})
	}
}

func TestImportedCallFailsClosedWhenPackageBindingIsUnusable(t *testing.T) {
	t.Parallel()

	qualifier := ast.NewIdent("exec")
	call := &ast.CallExpr{Fun: &ast.SelectorExpr{X: qualifier, Sel: ast.NewIdent("Command")}}
	owner := types.NewPackage("resourcecensus.local/test", "sample")
	bindings := bindingInfo{uses: map[*ast.Ident]types.Object{
		qualifier: types.NewPkgName(token.NoPos, owner, qualifier.Name, nil),
	}}

	matched, err := isImportedCall(call, bindings, "os/exec", "Command", "CommandContext")
	if matched {
		t.Fatal("isImportedCall unexpectedly matched an unusable package binding")
	}
	requireErrorContains(t, err, `resource candidate qualifier "exec" has unusable package binding for "os/exec"`)
}

func TestScanUsesExactPackageBindingsAndSkipsUnrelatedFiles(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"sample/other_package_test.go": &fstest.MapFile{Data: []byte(`package sample
import exec "example.test/not-os-exec"
func TestResource() { exec.Command("not a subprocess") }
`)},
		"sample/no_candidate_test.go": &fstest.MapFile{Data: []byte(`package sample
func TestIncomplete() { _ = unresolvedSiblingDeclaration }
`)},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeAll, ResourceSubprocess, 0, 0)
	assertCount(t, got, ScopeAll, ResourceFixedSleep, 0, 0)
}

func TestScanPreservesBindingsAfterIncompleteTypeErrors(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"sample/incomplete_darwin_test.go": &fstest.MapFile{Data: []byte(`//go:build darwin

package sample

import (
	shell "os/exec"
	clock "time"
)

var _ unresolvedSiblingType

type localExec struct{}
func (localExec) Command(string) {}
type localClock struct{}
func (localClock) Sleep(int) {}

func TestResources() {
	unresolvedSiblingCall()
	shell.Command("worker")
	clock.Sleep(1)
	{
		shell := localExec{}
		shell.Command("not os/exec")
		clock := localClock{}
		clock.Sleep(1)
	}
}
`)},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeAll, ResourceSubprocess, 1, 1)
	assertCount(t, got, ScopeUntagged, ResourceSubprocess, 0, 0)
	assertCount(t, got, ScopeAll, ResourceFixedSleep, 1, 1)
	assertCount(t, got, ScopeUntagged, ResourceFixedSleep, 0, 0)
}

func TestScanRejectsTargetedDotImports(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		path       string
		importPath string
		source     string
	}{
		{
			name:       "os exec",
			path:       "sample/dot_exec_test.go",
			importPath: "os/exec",
			source: `package sample
import . "os/exec"
func TestResource() { Command("worker") }
`,
		},
		{
			name:       "time",
			path:       "sample/dot_time_test.go",
			importPath: "time",
			source: `package sample
import . "time"
func TestResource() { Sleep(1) }
`,
		},
		{
			name:       "os",
			path:       "sample/dot_os_test.go",
			importPath: "os",
			source: `package sample
import . "os"
func TestResource() { Setenv("KEY", "value") }
`,
		},
		{
			name:       "testing",
			path:       "sample/dot_testing_test.go",
			importPath: "testing",
			source: `package sample
import . "testing"
func TestResource(t *T) { t.Setenv("KEY", "value") }
`,
		},
		{
			name:       "net",
			path:       "sample/dot_net_test.go",
			importPath: "net",
			source: `package sample
import . "net"
func TestResource() { _, _ = Listen("tcp", "127.0.0.1:0") }
`,
		},
		{
			name:       "net http httptest",
			path:       "sample/dot_httptest_test.go",
			importPath: "net/http/httptest",
			source: `package sample
import . "net/http/httptest"
func TestResource() { _ = NewServer(nil) }
`,
		},
		{
			name:       "runtime capability helper",
			path:       "sample/dot_runtimecapability_test.go",
			importPath: "github.com/gastownhall/gascity/internal/runtime/runtimecapability",
			source: `package sample
import . "github.com/gastownhall/gascity/internal/runtime/runtimecapability"
func TestResource() { Run() }
`,
		},
		{
			name:       "acceptance listener helper",
			path:       "sample/dot_acceptance_helpers_test.go",
			importPath: "github.com/gastownhall/gascity/test/acceptance/helpers",
			source: `package sample
import . "github.com/gastownhall/gascity/test/acceptance/helpers"
func TestResource() { WriteSupervisorConfig() }
`,
		},
		{
			name:       "syscall",
			path:       "sample/dot_syscall_test.go",
			importPath: "syscall",
			source: `package sample
import . "syscall"
func TestResource() { _ = Listen(1, 1) }
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ScanFS(fstest.MapFS{
				tt.path: &fstest.MapFile{Data: []byte(tt.source)},
			})
			requireErrorContains(t, err, tt.path)
			requireErrorContains(t, err, tt.importPath)
		})
	}
}

func TestScanAllowsBlankImportsOfTargetedPackages(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"sample/blank_import_test.go": &fstest.MapFile{Data: []byte(`package sample
import (
	_ "net"
	_ "net/http/httptest"
	_ "os"
	_ "os/exec"
	_ "syscall"
	_ "testing"
	_ "time"
)
func TestResource() {}
`)},
	}
	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	if len(got.Occurrences) != 0 {
		t.Fatalf("blank imports produced resource occurrences: %+v", got.Occurrences)
	}
}

func TestScanMatchesGoLeadingBuildHeaderPlacement(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		source     string
		wantTagged bool
		wantError  string
	}{
		{
			name: "go build separated",
			source: `//go:build integration

package sample
import "time"
func TestResource() { time.Sleep(1) }
`,
			wantTagged: true,
		},
		{
			name:   "go build unix runs on the default lane",
			source: "//go:build unix\n\npackage sample\nimport \"time\"\nfunc TestResource() { time.Sleep(1) }\n",
		},
		{
			name:   "go build not windows runs on the default lane",
			source: "//go:build !windows\n\npackage sample\nimport \"time\"\nfunc TestResource() { time.Sleep(1) }\n",
		},
		{
			name:   "go build not darwin and not windows runs on the default lane",
			source: "//go:build !darwin && !windows\n\npackage sample\nimport \"time\"\nfunc TestResource() { time.Sleep(1) }\n",
		},
		{
			name:       "go build integration and unix",
			source:     "//go:build integration && unix\n\npackage sample\nimport \"time\"\nfunc TestResource() { time.Sleep(1) }\n",
			wantTagged: true,
		},
		{
			name:       "go build integration or dolt_integration and unix",
			source:     "//go:build (integration || dolt_integration) && unix\n\npackage sample\nimport \"time\"\nfunc TestResource() { time.Sleep(1) }\n",
			wantTagged: true,
		},
		{
			name:       "go build windows",
			source:     "//go:build windows\n\npackage sample\nimport \"time\"\nfunc TestResource() { time.Sleep(1) }\n",
			wantTagged: true,
		},
		{
			name:       "go build after UTF-8 BOM",
			source:     "\ufeff//go:build integration\n\npackage sample\nimport \"time\"\nfunc TestResource() { time.Sleep(1) }\n",
			wantTagged: true,
		},
		{
			name: "go build adjacent to package",
			source: `//go:build integration
package sample
import "time"
func TestResource() { time.Sleep(1) }
`,
			wantTagged: true,
		},
		{
			name: "legacy build separated",
			source: `// +build integration

package sample
import "time"
func TestResource() { time.Sleep(1) }
`,
			wantTagged: true,
		},
		{
			name: "legacy build adjacent to package",
			source: `// +build integration
package sample
import "time"
func TestResource() { time.Sleep(1) }
`,
		},
		{
			name: "legacy build in package doc",
			source: `// Package sample owns fixtures.
// +build integration
package sample
import "time"
func TestResource() { time.Sleep(1) }
`,
		},
		{
			name: "directives after package",
			source: `package sample
//go:build integration
// +build integration
import "time"
func TestResource() { time.Sleep(1) }
`,
		},
		{
			name: "directive like comments",
			source: `//go:buildintegration
// +buildintegration

package sample
import "time"
func TestResource() { time.Sleep(1) }
`,
		},
		{
			name: "go build text inside block comment",
			source: `/*
//go:build integration
*/

package sample
import "time"
func TestResource() { time.Sleep(1) }
`,
		},
		{
			name: "go build after leading block comment",
			source: `/* copyright */
//go:build integration
package sample
import "time"
func TestResource() { time.Sleep(1) }
`,
			wantTagged: true,
		},
		{
			name: "go build after block comment on same line",
			source: `/**///go:build integration
package sample
import "time"
func TestResource() { time.Sleep(1) }
`,
		},
		{
			name: "legacy build after leading block comment",
			source: `/* copyright */
// +build integration

package sample
import "time"
func TestResource() { time.Sleep(1) }
`,
		},
		{
			name: "malformed go build",
			source: `//go:build (integration

package sample
import "time"
func TestResource() { time.Sleep(1) }
`,
			wantError: "parsing build constraint",
		},
		{
			name: "malformed legacy build",
			source: `// +build (integration

package sample
import "time"
func TestResource() { time.Sleep(1) }
`,
			wantTagged: true,
		},
		{
			name: "multiple go build lines",
			source: `//go:build integration
//go:build linux

package sample
import "time"
func TestResource() { time.Sleep(1) }
`,
			wantError: "multiple //go:build comments",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := "sample/header_test.go"
			got, err := ScanFS(fstest.MapFS{
				path: &fstest.MapFile{Data: []byte(tt.source)},
			})
			if tt.wantError != "" {
				requireErrorContains(t, err, tt.wantError)
				return
			}
			if err != nil {
				t.Fatalf("ScanFS: %v", err)
			}
			assertCount(t, got, ScopeAll, ResourceFixedSleep, 1, 1)
			wantUntagged := 1
			if tt.wantTagged {
				wantUntagged = 0
			}
			assertCount(t, got, ScopeUntagged, ResourceFixedSleep, wantUntagged, wantUntagged)
		})
	}
}

func TestScanRejectsMalformedBuildConstraint(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"sample/sample_test.go": &fstest.MapFile{Data: []byte("//go:build (linux\n\npackage sample\n")},
	}
	_, err := ScanFS(files)
	requireErrorContains(t, err, "parsing build constraint")
}

func TestScanBuildTargetGoTestLineIncrementsCount(t *testing.T) {
	t.Parallel()

	before, err := ScanFS(fstest.MapFS{
		"Makefile": &fstest.MapFile{Data: []byte("build:\n\tgo build ./...\n")},
	})
	if err != nil {
		t.Fatalf("ScanFS (before): %v", err)
	}
	assertCount(t, before, ScopeBuildTargets, ResourceTestTarget, 0, 0)

	after, err := ScanFS(fstest.MapFS{
		"Makefile": &fstest.MapFile{Data: []byte("build:\n\tgo build ./...\n\ntest-new:\n\tgo test ./new/...\n")},
	})
	if err != nil {
		t.Fatalf("ScanFS (after): %v", err)
	}
	assertCount(t, after, ScopeBuildTargets, ResourceTestTarget, 1, 1)
}

func TestScanBuildTargetWorkflowRunLineIncrementsCount(t *testing.T) {
	t.Parallel()

	before, err := ScanFS(fstest.MapFS{
		".github/workflows/ci.yml": &fstest.MapFile{Data: []byte(`name: CI
on: push
jobs:
  build:
    steps:
      - run: echo hello
`)},
	})
	if err != nil {
		t.Fatalf("ScanFS (before): %v", err)
	}
	assertCount(t, before, ScopeBuildTargets, ResourceTestTarget, 0, 0)

	after, err := ScanFS(fstest.MapFS{
		".github/workflows/ci.yml": &fstest.MapFile{Data: []byte(`name: CI
on: push
jobs:
  build:
    steps:
      - run: echo hello
      - run: go test ./...
`)},
	})
	if err != nil {
		t.Fatalf("ScanFS (after): %v", err)
	}
	assertCount(t, after, ScopeBuildTargets, ResourceTestTarget, 1, 1)
}

func TestScanBuildTargetCountsMultipleFilesAndLines(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"Makefile": &fstest.MapFile{Data: []byte(`build:
	go build ./...

test-unit:
	go test ./...
	@echo done

test-integration:
	# go test ./... -tags integration (disabled for now)
	go test -tags integration ./...
`)},
		".github/workflows/ci.yml": &fstest.MapFile{Data: []byte(`name: CI
on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - name: Run go test suite
        run: go test ./...
      - name: multiline block
        run: |
          echo starting
          go test ./internal/...
          # go test ./skip/this
      - name: only mentions it in metadata, not run
        with:
          note: "go test elsewhere"
`)},
		".github/workflows/not-yaml.txt": &fstest.MapFile{Data: []byte("go test ./should-not-count\n")},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}

	// Makefile: 2 real recipe lines (comment line excluded).
	// ci.yml: 1 single-line run + 1 line inside a block run (its own
	// commented go-test line excluded; the name: and with: text that
	// mentions "go test" outside run: is not scanned).
	// not-yaml.txt: not a build-target file, never scanned.
	assertCount(t, got, ScopeBuildTargets, ResourceTestTarget, 4, 2)
}

func TestScanBuildTargetSkipsCommentedAndNonRunGoTestText(t *testing.T) {
	t.Parallel()

	files := fstest.MapFS{
		"Makefile": &fstest.MapFile{Data: []byte("check:\n\t# go test ./disabled/...\n\t@echo skipped\n")},
		".github/workflows/ci.yml": &fstest.MapFile{Data: []byte(`name: CI
on: push
jobs:
  build:
    steps:
      - name: mentions go test outside run
        run: echo hello
      - name: commented run line
        run: |
          # go test ./disabled/...
          echo skipped
`)},
	}

	got, err := ScanFS(files)
	if err != nil {
		t.Fatalf("ScanFS: %v", err)
	}
	assertCount(t, got, ScopeBuildTargets, ResourceTestTarget, 0, 0)
}

func TestValidateAcceptsExactSourceRatchets(t *testing.T) {
	t.Parallel()

	census := Census{Occurrences: []Occurrence{
		{Path: "sample/a_test.go", Resource: ResourceSubprocess},
		{Path: "sample/a_test.go", Resource: ResourceSubprocess},
		{Path: "sample/b_test.go", Resource: ResourceSubprocess},
	}}
	policy := validLedger()
	ledger := cloneLedger(policy)

	if err := validateAgainstPolicy(policy, ledger, census); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestValidateAllowsHistoricalNeedleToDifferFromASTCensus(t *testing.T) {
	t.Parallel()

	census := Census{Occurrences: []Occurrence{
		{Path: "sample/a_test.go", Resource: ResourceSubprocess},
		{Path: "sample/b_test.go", Resource: ResourceSubprocess},
	}}
	policy := validLedger()
	row := findRow(t, policy.Debt, ScopeUntagged, ResourceSubprocess)
	row.ReportedCalls = 1
	row.ReportedFiles = 1
	ledger := cloneLedger(policy)

	if err := validateAgainstPolicy(policy, ledger, census); err != nil {
		t.Fatalf("Validate rejected historical source needle: %v", err)
	}
}

func TestValidateAllowsNarrowerHistoricalCmdGCNeedle(t *testing.T) {
	t.Parallel()

	census := Census{Occurrences: []Occurrence{
		{Path: "cmd/gc/a_test.go", Resource: ResourceEnvironment},
		{Path: "cmd/gc/b_test.go", Resource: ResourceEnvironment},
	}}
	policy := validLedger()
	row := findRow(t, policy.Debt, ScopeCmdGCUntagged, ResourceEnvironment)
	row.ReportedCalls = 1
	row.ReportedFiles = 1
	ledger := cloneLedger(policy)

	if err := validateAgainstPolicy(policy, ledger, census); err != nil {
		t.Fatalf("Validate rejected narrower historical cmd/gc source needle: %v", err)
	}
}

func TestValidateRejectsBootstrapPolicyDriftBeforeLiveCensus(t *testing.T) {
	t.Parallel()

	policy := validLedger()
	policy.AuditBaseline[0].ReportedCalls = 11
	policy.AuditBaseline[0].ReportedFiles = 3
	policy.AuditBaseline[0].Invariant = "audit invariant"
	policy.AuditBaseline[0].ResourceOwner = "audit owner"
	policy.AuditBaseline[0].MigrationTarget = "P0.4a"
	policy.AuditBaseline[0].Expires = "2026-10-01"
	policy.Debt[0].ReportedCalls = 7

	tests := []struct {
		name   string
		mutate func(*Ledger)
		want   string
	}{
		{
			name: "zeroed history",
			mutate: func(ledger *Ledger) {
				ledger.AuditBaseline[0].ReportedCalls = 0
			},
			want: "reported_calls = 0, bootstrap policy requires 11",
		},
		{
			name: "rewritten history",
			mutate: func(ledger *Ledger) {
				ledger.Debt[0].ReportedCalls = 8
			},
			want: "reported_calls = 8, bootstrap policy requires 7",
		},
		{
			name: "owner drift",
			mutate: func(ledger *Ledger) {
				ledger.Debt[0].OwnerBead = "ga-other"
			},
			want: `owner_bead = "ga-other", bootstrap policy requires "P0.4"`,
		},
		{
			name: "invariant drift",
			mutate: func(ledger *Ledger) {
				ledger.Debt[0].Invariant = "rewritten"
			},
			want: `invariant = "rewritten", bootstrap policy requires "existing debt cannot grow"`,
		},
		{
			name: "resource owner drift",
			mutate: func(ledger *Ledger) {
				ledger.Debt[0].ResourceOwner = "rewritten"
			},
			want: `resource_owner = "rewritten", bootstrap policy requires "owning test cleanup"`,
		},
		{
			name: "migration drift",
			mutate: func(ledger *Ledger) {
				ledger.Debt[0].MigrationTarget = "elsewhere"
			},
			want: `migration_target = "elsewhere", bootstrap policy requires "D1/D2"`,
		},
		{
			name: "expiry drift",
			mutate: func(ledger *Ledger) {
				ledger.Debt[0].Expires = "2027-01-01"
			},
			want: `expires = "2027-01-01", bootstrap policy requires "2026-10-01"`,
		},
	}

	grownCensus := Census{Occurrences: []Occurrence{{Path: "sample/new_test.go", Resource: ResourceSubprocess}}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ledger := cloneLedger(policy)
			tt.mutate(&ledger)
			err := validateAgainstPolicy(policy, ledger, grownCensus)
			requireErrorContains(t, err, tt.want)
			if strings.Contains(err.Error(), "source resource census") {
				t.Fatalf("live census was compared before bootstrap policy drift was rejected: %v", err)
			}
		})
	}
}

func TestValidateUsesCodeOwnedBootstrapPolicy(t *testing.T) {
	t.Parallel()

	ledger := cloneLedger(bootstrapPolicy)
	ledger.Debt[0].OwnerBead = "ga-rewritten"
	err := Validate(ledger, Census{})
	requireErrorContains(t, err, `owner_bead = "ga-rewritten", bootstrap policy requires "ga-cp3hwi"`)
	if strings.Contains(err.Error(), "source resource census") {
		t.Fatalf("live census was compared before code-owned policy drift was rejected: %v", err)
	}
}

func TestBootstrapPolicyOwnsHTTPTestServerDebt(t *testing.T) {
	t.Parallel()

	for _, rows := range [][]Baseline{bootstrapPolicy.Debt, bootstrapPolicy.SmallDebt} {
		row := findRow(t, rows, ScopeUntagged, ResourceHTTPTestServer)
		if row.OwnerBead != "ga-cp3hwi" || row.MigrationTarget != "P0.4c" {
			t.Fatalf("HTTP test server owner = %q/%q, want ga-cp3hwi/P0.4c", row.OwnerBead, row.MigrationTarget)
		}
	}
}

func TestBootstrapPolicyOwnsListenerHelperDebt(t *testing.T) {
	t.Parallel()

	audit := findRow(t, bootstrapPolicy.AuditBaseline, ScopeAll, ResourceListenerHelper)
	if audit.ReportedCalls != 60 || audit.ReportedFiles != 24 {
		t.Fatalf("all-source listener-helper reported = %d/%d; want 60/24", audit.ReportedCalls, audit.ReportedFiles)
	}
	if audit.OwnerBead != "ga-cp3hwi" || audit.MigrationTarget != "P0.4c-listener-helper" {
		t.Fatalf("all-source listener-helper owner = %q/%q, want ga-cp3hwi/P0.4c-listener-helper", audit.OwnerBead, audit.MigrationTarget)
	}

	for _, rows := range [][]Baseline{bootstrapPolicy.Debt, bootstrapPolicy.SmallDebt} {
		row := findRow(t, rows, ScopeUntagged, ResourceListenerHelper)
		if row.ReportedCalls != 39 || row.ReportedFiles != 13 {
			t.Fatalf("listener-helper reported = %d/%d; want 39/13", row.ReportedCalls, row.ReportedFiles)
		}
		if row.OwnerBead != "ga-cp3hwi" || row.MigrationTarget != "P0.4c-listener-helper" {
			t.Fatalf("listener-helper owner = %q/%q, want ga-cp3hwi/P0.4c-listener-helper", row.OwnerBead, row.MigrationTarget)
		}
	}
}

func TestBootstrapPolicyOwnsNetListenDebtAndExactMediumOwners(t *testing.T) {
	t.Parallel()

	debt := findRow(t, bootstrapPolicy.Debt, ScopeUntagged, ResourceNetListen)
	if debt.ReportedCalls != 92 || debt.ReportedFiles != 34 {
		t.Fatalf("stream-listener source reported = %d/%d; want 92/34", debt.ReportedCalls, debt.ReportedFiles)
	}
	smallDebt := findRow(t, bootstrapPolicy.SmallDebt, ScopeUntagged, ResourceNetListen)
	for _, row := range []*Baseline{debt, smallDebt} {
		if row.OwnerBead != "ga-cp3hwi" || row.MigrationTarget != "P0.4c-listener" {
			t.Fatalf("stream-listener owner = %q/%q, want ga-cp3hwi/P0.4c-listener", row.OwnerBead, row.MigrationTarget)
		}
	}

	wantOwners := map[string]bool{
		"TestServerAliveDetectsLiveServer":  true,
		"TestServerAliveRejectsStaleSocket": true,
	}
	for _, row := range bootstrapPolicy.Medium {
		if row.PackageDir != "internal/runtime/herdr" || row.PackageName != "herdr" || !wantOwners[row.Owner] {
			continue
		}
		if len(row.Resources) != 1 || row.Resources[0] != ResourceNetListen {
			t.Fatalf("herdr Medium owner %s resources = %v, want net_listen", row.Owner, row.Resources)
		}
		if row.OwnerBead != "ga-cp3hwi" || row.MigrationTarget != "P0.4c-listener" {
			t.Fatalf("herdr Medium owner %s policy = %q/%q, want ga-cp3hwi/P0.4c-listener", row.Owner, row.OwnerBead, row.MigrationTarget)
		}
		delete(wantOwners, row.Owner)
	}
	if len(wantOwners) != 0 {
		t.Fatalf("missing exact herdr stream-listener Medium owners: %v", wantOwners)
	}
}

func TestBootstrapPolicyOwnsNetListenConfigDebt(t *testing.T) {
	t.Parallel()

	for _, rows := range [][]Baseline{bootstrapPolicy.Debt, bootstrapPolicy.SmallDebt} {
		row := findRow(t, rows, ScopeUntagged, ResourceNetListenConfig)
		if row.OwnerBead != "ga-cp3hwi" || row.MigrationTarget != "P0.4c-listener" {
			t.Fatalf("net.ListenConfig listener owner = %q/%q, want ga-cp3hwi/P0.4c-listener", row.OwnerBead, row.MigrationTarget)
		}
	}
}

func TestBootstrapPolicyOwnsNetListenPacketDebt(t *testing.T) {
	t.Parallel()

	for _, rows := range [][]Baseline{bootstrapPolicy.Debt, bootstrapPolicy.SmallDebt} {
		row := findRow(t, rows, ScopeUntagged, ResourceNetListenPacket)
		if row.OwnerBead != "ga-cp3hwi" || row.MigrationTarget != "P0.4c-listener" {
			t.Fatalf("packet-listener owner = %q/%q, want ga-cp3hwi/P0.4c-listener", row.OwnerBead, row.MigrationTarget)
		}
	}
}

func TestBootstrapPolicyOwnsSyscallListenDebt(t *testing.T) {
	t.Parallel()

	for _, rows := range [][]Baseline{bootstrapPolicy.Debt, bootstrapPolicy.SmallDebt} {
		row := findRow(t, rows, ScopeUntagged, ResourceSyscallListen)
		if row.OwnerBead != "ga-cp3hwi" || row.MigrationTarget != "P0.4c" {
			t.Fatalf("syscall.Listen owner = %q/%q, want ga-cp3hwi/P0.4c", row.OwnerBead, row.MigrationTarget)
		}
	}
}

func TestBootstrapPolicyOwnsTmuxDebtAndExactMediumSetup(t *testing.T) {
	t.Parallel()

	debt := findRow(t, bootstrapPolicy.Debt, ScopeUntagged, ResourceTmux)
	smallDebt := findRow(t, bootstrapPolicy.SmallDebt, ScopeUntagged, ResourceTmux)
	for _, row := range []*Baseline{debt, smallDebt} {
		if row.OwnerBead != "ga-cp3hwi" || row.MigrationTarget != "P0.4c-tmux" {
			t.Fatalf("tmux owner = %q/%q, want ga-cp3hwi/P0.4c-tmux", row.OwnerBead, row.MigrationTarget)
		}
	}

	wantOwners := map[string]map[Resource]bool{
		"cmd/gc|main|TestMain":                {ResourceEnvironment: true, ResourceTmux: true},
		"internal/runtime/tmux|tmux|TestMain": {ResourceEnvironment: true, ResourceTmux: true},
	}
	for _, row := range bootstrapPolicy.Medium {
		key := row.PackageDir + "|" + row.PackageName + "|" + row.Owner
		want, ok := wantOwners[key]
		if !ok {
			continue
		}
		if len(row.Resources) != len(want) {
			t.Fatalf("medium owner %s resources = %v, want environment and tmux", key, row.Resources)
		}
		for _, resource := range row.Resources {
			if !want[resource] {
				t.Fatalf("medium owner %s unexpected resource %q in %v", key, resource, row.Resources)
			}
		}
		delete(wantOwners, key)
	}
	if len(wantOwners) != 0 {
		t.Fatalf("missing exact tmux Medium owners: %v", wantOwners)
	}
}

func TestValidateRequiresTheExactBootstrapRowSet(t *testing.T) {
	t.Parallel()

	removeDebt := func(scope Scope, resource Resource) func(*Ledger) {
		return func(ledger *Ledger) {
			for index, row := range ledger.Debt {
				if row.Scope == scope && row.Resource == resource {
					ledger.Debt = append(ledger.Debt[:index], ledger.Debt[index+1:]...)
					return
				}
			}
		}
	}
	tests := []struct {
		name   string
		mutate func(*Ledger)
		want   string
	}{
		{
			name: "missing audit row",
			mutate: func(ledger *Ledger) {
				ledger.AuditBaseline = ledger.AuditBaseline[1:]
			},
			want: `missing required audit baseline: scope=all resource=subprocess`,
		},
		{
			name: "missing debt row",
			mutate: func(ledger *Ledger) {
				ledger.Debt = ledger.Debt[1:]
			},
			want: `missing required debt baseline: scope=untagged resource=subprocess`,
		},
		{
			name:   "missing cmd gc environment row",
			mutate: removeDebt(ScopeCmdGCUntagged, ResourceEnvironment),
			want:   `missing required debt baseline: scope=cmd/gc+untagged resource=environment`,
		},
		{
			name:   "missing cmd gc cwd row",
			mutate: removeDebt(ScopeCmdGCUntagged, ResourceCWD),
			want:   `missing required debt baseline: scope=cmd/gc+untagged resource=cwd`,
		},
		{
			name:   "missing cmd gc slow-process row",
			mutate: removeDebt(ScopeCmdGCUntagged, ResourceSlowProcessGate),
			want:   `missing required debt baseline: scope=cmd/gc+untagged resource=slow_process_gate`,
		},
		{
			name: "unexpected audit row",
			mutate: func(ledger *Ledger) {
				ledger.AuditBaseline = append(ledger.AuditBaseline, validAudit(ScopeUntagged, ResourceFixedSleep))
			},
			want: `unexpected audit baseline: scope=untagged resource=fixed_sleep`,
		},
		{
			name: "unexpected debt row",
			mutate: func(ledger *Ledger) {
				ledger.Debt = append(ledger.Debt, validDebt(ScopeAll, ResourceFixedSleep))
			},
			want: `unexpected debt baseline: scope=all resource=fixed_sleep`,
		},
		{
			name: "duplicate debt row",
			mutate: func(ledger *Ledger) {
				ledger.Debt = append(ledger.Debt, ledger.Debt[0])
			},
			want: `duplicate debt baseline: scope=untagged resource=subprocess`,
		},
		{
			name: "unknown resource",
			mutate: func(ledger *Ledger) {
				ledger.Debt[0].Resource = Resource("quantum_vm")
			},
			want: `debt baseline scope=untagged resource=quantum_vm: unknown resource "quantum_vm"`,
		},
		{
			name: "negative historical census",
			mutate: func(ledger *Ledger) {
				ledger.Debt[0].ReportedCalls = -1
			},
			want: `debt baseline scope=untagged resource=subprocess: historical census must be non-negative`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			policy := validLedger()
			ledger := cloneLedger(policy)
			tt.mutate(&ledger)
			err := validateAgainstPolicy(policy, ledger, Census{})
			requireErrorContains(t, err, tt.want)
		})
	}
}

func TestParseLedgerRejectsUndeclaredFields(t *testing.T) {
	t.Parallel()

	_, err := ParseLedger([]byte("version = 1\nmystery = true\n"))
	requireErrorContains(t, err, "unknown ledger field: mystery")
}

func TestParseLedgerRejectsUndeclaredClassificationFields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		data string
		want string
	}{
		{"medium field", "version = 3\n[[medium]]\npackage_dir = 'sample'\nmystery = true\n", "unknown ledger field: medium.mystery"},
		{"small debt field", "version = 3\n[[small_debt]]\nscope = 'untagged'\nintended_size = 'small'\n", "unknown ledger field: small_debt.intended_size"},
		{"size field", "version = 1\n[[debt]]\nscope = 'untagged'\nintended_size = 'small'\n", "unknown ledger field: debt.intended_size"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseLedger([]byte(tt.data))
			requireErrorContains(t, err, tt.want)
		})
	}
}

func TestRenderMarkdownIsDeterministic(t *testing.T) {
	t.Parallel()

	ledger := Ledger{
		Version: 3,
		AuditBaseline: []Baseline{
			validAudit(ScopeAll, ResourceFixedSleep),
		},
		Debt: []Baseline{
			validDebt(ScopeUntagged, ResourceSubprocess),
			validDebt(ScopeCmdGCUntagged, ResourceCWD),
		},
		Medium: []MediumOwner{
			validMediumOwner("sample", "sample", "TestOwned", ResourceSubprocess),
		},
		SmallDebt: []Baseline{
			validDebt(ScopeUntagged, ResourceFixedSleep),
		},
	}
	got := RenderMarkdown(ledger)
	want := `<!-- BEGIN CHECKED TEST RESOURCE LEDGER -->
| Ledger kind | Source scope | Resource baseline | Tracking owner | Invariant / resource owner | Migration | Expiry |
| --- | --- | --- | --- | --- | --- | --- |
| Audit baseline | all tracked test source | fixed_sleep | P0.4 | source census only; does not classify tests; audit owner | P0.4a | 2026-10-01 |
| Medium owner | ` + "`sample`" + ` package ` + "`sample`" + ` | TestOwned: subprocess | ga-test | exact runnable owner; lexical declaration | P0.4b | 2026-10-01 |
| Small debt ratchet | all untagged test source | fixed_sleep | P0.4 | existing debt cannot grow; owning test cleanup | D1/D2 | 2026-10-01 |
| Source debt ratchet | ` + "`cmd/gc`" + ` untagged test source | cwd | P0.4 | existing debt cannot grow; owning test cleanup | D5/D6 | 2026-10-01 |
| Source debt ratchet | all untagged test source | subprocess | P0.4 | existing debt cannot grow; owning test cleanup | D1/D2 | 2026-10-01 |
<!-- END CHECKED TEST RESOURCE LEDGER -->`
	if got != want {
		t.Fatalf("RenderMarkdown mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestCheckedMarkdownBlockRequiresOneOrderedMarkerPair(t *testing.T) {
	t.Parallel()

	for _, document := range []string{
		"no markers",
		markdownEnd + "\n" + markdownBegin,
		markdownBegin + "\n" + markdownEnd + "\n" + markdownBegin,
	} {
		if _, err := CheckedMarkdownBlock(document); err == nil {
			t.Fatalf("CheckedMarkdownBlock(%q) unexpectedly succeeded", document)
		}
	}
}

func TestReplaceMarkdownBlockRoundTrips(t *testing.T) {
	t.Parallel()

	document := "# Title\n\nintro text\n\n" + markdownBegin + "\nstale content\n" + markdownEnd + "\n\ntrailing text\n"
	replacement := markdownBegin + "\nfresh content\n" + markdownEnd

	updated, err := ReplaceMarkdownBlock(document, replacement)
	if err != nil {
		t.Fatalf("ReplaceMarkdownBlock: %v", err)
	}
	want := "# Title\n\nintro text\n\n" + replacement + "\n\ntrailing text\n"
	if updated != want {
		t.Fatalf("ReplaceMarkdownBlock mismatch\n--- got ---\n%s\n--- want ---\n%s", updated, want)
	}

	block, err := CheckedMarkdownBlock(updated)
	if err != nil {
		t.Fatalf("CheckedMarkdownBlock(updated): %v", err)
	}
	if block != replacement {
		t.Fatalf("round-trip mismatch\n--- got ---\n%s\n--- want ---\n%s", block, replacement)
	}
}

func TestGeneratedLedgerBlockRoundTrips(t *testing.T) {
	t.Parallel()

	ledger := Ledger{
		Version: 3,
		AuditBaseline: []Baseline{
			validAudit(ScopeAll, ResourceFixedSleep),
		},
		Debt: []Baseline{
			validDebt(ScopeUntagged, ResourceSubprocess),
		},
	}
	generated := RenderMarkdown(ledger)
	document := "# TESTING\n\nsome preamble\n\n" + markdownBegin + "\nold, stale table\n" + markdownEnd + "\n\nmore docs below\n"

	updated, err := ReplaceMarkdownBlock(document, generated)
	if err != nil {
		t.Fatalf("ReplaceMarkdownBlock: %v", err)
	}
	block, err := CheckedMarkdownBlock(updated)
	if err != nil {
		t.Fatalf("CheckedMarkdownBlock(updated): %v", err)
	}
	if block != generated {
		t.Fatalf("generated ledger block did not round-trip\n--- got ---\n%s\n--- want ---\n%s", block, generated)
	}
	if !strings.HasPrefix(updated, "# TESTING\n\nsome preamble\n\n") || !strings.HasSuffix(updated, "\n\nmore docs below\n") {
		t.Fatalf("ReplaceMarkdownBlock altered content outside the marker pair:\n%s", updated)
	}
}

func TestReplaceMarkdownBlockRequiresOneOrderedMarkerPair(t *testing.T) {
	t.Parallel()

	for _, document := range []string{
		"no markers",
		markdownEnd + "\n" + markdownBegin,
		markdownBegin + "\n" + markdownEnd + "\n" + markdownBegin,
	} {
		if _, err := ReplaceMarkdownBlock(document, markdownBegin+markdownEnd); err == nil {
			t.Fatalf("ReplaceMarkdownBlock(%q) unexpectedly succeeded", document)
		}
	}
}

func TestRepositoryLedgerMatchesCensusAndDocumentation(t *testing.T) {
	root := repositoryRoot(t)
	ledger, err := LoadLedger(filepath.Join(root, "test", "test-resources.toml"))
	if err != nil {
		t.Fatalf("LoadLedger: %v", err)
	}
	census, err := ScanRepository(root)
	if err != nil {
		t.Fatalf("ScanRepository: %v", err)
	}
	// Structure first, and even under -update: the policy rows, their owners
	// and the Medium and reviewed-body rows must be sound before anything is
	// written. The row dates are judged against today by
	// internal/testpolicy/waiverexpiry, the one never-cached date check, so
	// this test's verdict cannot go stale on the calendar.
	if err := Validate(ledger, census); err != nil {
		t.Fatalf("resource ledger drift:\n%v", err)
	}

	if *updateLedgerDoc {
		if err := UpdateGenerated(root, ledger, census); err != nil {
			t.Fatalf("update generated files: %v", err)
		}
	}

	countsData, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(CountsPath)))
	if err != nil {
		t.Fatalf("read %s: %v\n%s", CountsPath, err, wantRegenerateLine)
	}
	if err := ValidateCounts(ledger, census, countsData); err != nil {
		t.Fatalf("resource census drift:\n%v", err)
	}
	records, err := ParseCounts(countsData)
	if err != nil {
		t.Fatalf("ParseCounts: %v", err)
	}
	for _, row := range ledger.AuditBaseline {
		got := DerivedCount(records, row.Scope, row.Resource)
		t.Logf("audit scope=%s resource=%s calls=%d files=%d", row.Scope, row.Resource, got.Calls, got.Files)
	}
	for _, row := range ledger.Debt {
		got := DerivedCount(records, row.Scope, row.Resource)
		t.Logf("debt scope=%s resource=%s calls=%d files=%d", row.Scope, row.Resource, got.Calls, got.Files)
	}
	for _, row := range ledger.SmallDebt {
		got := DerivedSmallCount(records, row.Scope, row.Resource)
		t.Logf("small scope=%s resource=%s calls=%d files=%d", row.Scope, row.Resource, got.Calls, got.Files)
	}

	doc, err := os.ReadFile(filepath.Join(root, "TESTING.md"))
	if err != nil {
		t.Fatalf("read TESTING.md: %v", err)
	}
	want := RenderMarkdown(ledger)
	got, err := CheckedMarkdownBlock(string(doc))
	if err != nil {
		t.Fatalf("checked TESTING.md block: %v\n--- wanted block ---\n%s", err, want)
	}
	if got != want {
		t.Fatalf("TESTING.md resource ledger block is stale; run `%s` to regenerate it, then review the diff\n--- got ---\n%s\n--- want ---\n%s", wantRegenerateCommand, got, want)
	}
}

func assertCount(t *testing.T, census Census, scope Scope, resource Resource, wantCalls, wantFiles int) {
	t.Helper()
	got := census.Count(scope, resource)
	if got.Calls != wantCalls || got.Files != wantFiles {
		t.Fatalf("Count(%s, %s) = %d calls / %d files, want %d / %d; occurrences=%+v",
			scope, resource, got.Calls, got.Files, wantCalls, wantFiles, census.Occurrences)
	}
}

// validLedger returns a structurally valid ledger. It stores no counts: the
// per-file counts file owns them, and tests derive them from a census with
// GenerateCounts.
func validLedger() Ledger {
	return Ledger{
		Version: 3,
		AuditBaseline: []Baseline{
			validAudit(ScopeAll, ResourceSubprocess),
			validAudit(ScopeAll, ResourceFixedSleep),
		},
		Debt: []Baseline{
			validDebt(ScopeUntagged, ResourceSubprocess),
			validDebt(ScopeUntagged, ResourceFixedSleep),
			validDebt(ScopeCmdGCUntagged, ResourceEnvironment),
			validDebt(ScopeCmdGCUntagged, ResourceCWD),
			validDebt(ScopeCmdGCUntagged, ResourceSlowProcessGate),
		},
		SmallDebt: []Baseline{
			validDebt(ScopeUntagged, ResourceSubprocess),
			validDebt(ScopeUntagged, ResourceFixedSleep),
			validDebt(ScopeCmdGCUntagged, ResourceEnvironment),
			validDebt(ScopeCmdGCUntagged, ResourceCWD),
			validDebt(ScopeCmdGCUntagged, ResourceSlowProcessGate),
		},
	}
}

func validAudit(scope Scope, resource Resource) Baseline {
	return Baseline{
		Scope:           scope,
		Resource:        resource,
		OwnerBead:       "P0.4",
		Invariant:       "source census only; does not classify tests",
		ResourceOwner:   "audit owner",
		MigrationTarget: "P0.4a",
		Expires:         "2026-10-01",
	}
}

func validDebt(scope Scope, resource Resource) Baseline {
	migration := "D1/D2"
	if scope == ScopeCmdGCUntagged {
		migration = "D5/D6"
	}
	return Baseline{
		Scope:           scope,
		Resource:        resource,
		OwnerBead:       "P0.4",
		Invariant:       "existing debt cannot grow",
		ResourceOwner:   "owning test cleanup",
		MigrationTarget: migration,
		Expires:         "2026-10-01",
	}
}

func cloneLedger(source Ledger) Ledger {
	clone := source
	clone.AuditBaseline = append([]Baseline(nil), source.AuditBaseline...)
	clone.Debt = append([]Baseline(nil), source.Debt...)
	clone.SmallDebt = append([]Baseline(nil), source.SmallDebt...)
	clone.Medium = append([]MediumOwner(nil), source.Medium...)
	for index := range clone.Medium {
		clone.Medium[index].Resources = append([]Resource(nil), source.Medium[index].Resources...)
	}
	return clone
}

func findRow(t *testing.T, rows []Baseline, scope Scope, resource Resource) *Baseline {
	t.Helper()
	for i := range rows {
		if rows[i].Scope == scope && rows[i].Resource == resource {
			return &rows[i]
		}
	}
	t.Fatalf("row not found: scope=%s resource=%s", scope, resource)
	return nil
}

func requireErrorContains(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want substring %q", err, want)
	}
}

// TestWalkedTopsCoverEveryTestRoot: with no git index (Bazel runfiles), the
// census walks only walkedTops, so a top-level directory that holds a Go test
// and is not among them goes uncounted under Bazel while the git index counts
// it.
func TestWalkedTopsCoverEveryTestRoot(t *testing.T) {
	root := repositoryRoot(t)
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read %s: %v", root, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "bazel-") || slices.Contains(walkedTops, name) {
			continue
		}
		var test string
		err := filepath.WalkDir(filepath.Join(root, name), func(path string, d os.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case d.IsDir() && strings.HasPrefix(d.Name(), "."):
				return filepath.SkipDir
			case !d.IsDir() && strings.HasSuffix(d.Name(), "_test.go"):
				test = path
				return filepath.SkipAll
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", name, err)
		}
		if test != "" {
			t.Errorf("%s holds a Go test (%s), but walkedTops does not walk it: a census under Bazel would not count it", name, test)
		}
	}
}

// TestTrackedListingsWalkRootInsideAnotherRepository: a Bazel test action that
// runs on the build host gets a runfiles tree under an execroot whose .git
// links to the worktree. From that untracked directory git ls-files exits 0 and
// prints nothing, and a listing that takes this for an answer hands every
// source census an empty tree: a scan that wants a finding fails, and one that
// only looks for violations passes without reading a file (ga-40bngr45).
func TestTrackedListingsWalkRootInsideAnotherRepository(t *testing.T) {
	t.Parallel()

	outer := t.TempDir()
	writeEmptyRepository(t, outer)
	requireWalkedListings(t, filepath.Join(outer, "bazel-out", "gc_test.runfiles", "_main"))
}

// TestTrackedListingsWalkRootDespiteExportedGitDir: a git hook exports GIT_DIR
// to everything it runs, and git then answers for that repository from any
// directory, with the same empty success.
func TestTrackedListingsWalkRootDespiteExportedGitDir(t *testing.T) {
	other := t.TempDir()
	writeEmptyRepository(t, other)
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	requireWalkedListings(t, t.TempDir())
}

// writeEmptyRepository makes dir a git repository that tracks nothing. HEAD,
// objects and refs are all git needs to accept one.
func writeEmptyRepository(t *testing.T, dir string) {
	t.Helper()
	for _, sub := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(dir, ".git", sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// If git rejected the fixture, the listings would walk with or without the
	// repository in the way, and the tests above would prove nothing.
	if _, err := gitLsFiles(dir); err != nil {
		t.Fatalf("git does not accept the fixture repository: %v", err)
	}
}

// requireWalkedListings writes source under root, which no repository tracks,
// and requires both tracked-file listings to find it.
func requireWalkedListings(t *testing.T, root string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "cmd", "gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cmd/gc/main.go", "Makefile"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	goFiles, err := TrackedGoFiles(root)
	if err != nil {
		t.Fatalf("TrackedGoFiles: %v", err)
	}
	if want := []string{"cmd/gc/main.go"}; !slices.Equal(goFiles, want) {
		t.Errorf("TrackedGoFiles = %v, want %v", goFiles, want)
	}
	buildFiles, err := trackedBuildTargetFiles(root)
	if err != nil {
		t.Fatalf("trackedBuildTargetFiles: %v", err)
	}
	if want := []string{"Makefile"}; !slices.Equal(buildFiles, want) {
		t.Errorf("trackedBuildTargetFiles = %v, want %v", buildFiles, want)
	}
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller did not report census_test.go")
	}
	if root := bazeltest.OverrideRoot(); root != "" {
		file = filepath.Join(root, "internal", "testpolicy", "resourcecensus", "census_test.go")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

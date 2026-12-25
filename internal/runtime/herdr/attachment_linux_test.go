//go:build linux

package herdr

import (
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

// Use the real kernel client socket, independently of the fake API. In
// particular, an API connection is not a terminal connection and a pending
// terminal connection must already hold the destructive lifecycle guards.
func attachmentClientSocket(t *testing.T, p *Provider) net.Listener {
	t.Helper()
	l, err := net.Listen("unix", filepath.Join(filepath.Dir(p.c.socketPath()), "herdr-client.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func connectAttachmentClient(t *testing.T, l net.Listener, accept bool) func() {
	t.Helper()
	c, err := net.Dial("unix", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	var server net.Conn
	if accept {
		server, err = l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = server.Close() })
	}
	return func() {
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		if server != nil {
			if err := server.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func assertAttachmentAnswer(t *testing.T, p *Provider, want error) {
	t.Helper()
	attached, err := runtime.IsAttachedWithError(p, "fixture")
	if attached || (want == nil && err != nil) || (want != nil && !errors.Is(err, want)) {
		t.Errorf("attachment = (%t, %v), want (false, %v)", attached, err, want)
	}
	wantHold := errors.Is(want, runtime.ErrRuntimeUnavailable)
	if got := runtime.AttachProbeHolds(attached, err); got != wantHold {
		t.Errorf("attachment hold = %t for (%t, %v), want %t", got, attached, err, wantHold)
	}
}

func TestHerdrLinuxAttachmentConnectedClientsHold(t *testing.T) {
	for _, tc := range []struct {
		name              string
		accepted, pending int
	}{
		{"one_terminal", 1, 0},
		{"pending_terminal", 0, 1},
		{"multiple_terminals_unreported_views", 2, 0},
		{"accepted_and_pending_terminals", 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, log := uncertaintyProvider(t, "busy", true)
			l := attachmentClientSocket(t, p)
			for i := 0; i < tc.accepted+tc.pending; i++ {
				connectAttachmentClient(t, l, i < tc.accepted)
			}
			// There is deliberately no per-client tab list. Whatever the
			// terminals show, the global focused tab cannot prove detachment.
			assertAttachmentAnswer(t, p, runtime.ErrRuntimeUnavailable)
			calls, err := os.ReadFile(log)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			if strings.Contains(string(calls), "snapshot") {
				t.Errorf("attachment read consulted global focus: %s", calls)
			}
		})
	}
}

func TestHerdrLinuxAttachmentDetachAndSocketIsolation(t *testing.T) {
	p, log := uncertaintyProvider(t, "busy", true)
	l := attachmentClientSocket(t, p)
	other := newContractProvider(t, "busy")
	otherClients := attachmentClientSocket(t, other)
	connectAttachmentClient(t, otherClients, true)
	// Another server's client, and connections to our API socket, cannot
	// hold this server. The detached fast path needs no herdr command.
	api, err := net.Dial("unix", p.c.socketPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = api.Close() })
	assertAttachmentAnswer(t, p, nil)
	if calls, err := os.ReadFile(log); err == nil && len(calls) != 0 {
		t.Errorf("detached attachment probe invoked herdr: %s", calls)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := api.Close(); err != nil {
		t.Fatal(err)
	}
	closeClient := connectAttachmentClient(t, l, true)
	assertAttachmentAnswer(t, p, runtime.ErrRuntimeUnavailable)
	closeClient()
	assertAttachmentAnswer(t, p, nil)
	if p.IsAttached("fixture") || p.Capabilities().CanReportAttachment {
		t.Error("conservative Linux observation must not advertise per-session attachment")
	}
	if got := runtime.SleepCapabilityFromCapabilities(p.Capabilities()); got != runtime.SessionSleepCapabilityTimedOnly {
		t.Errorf("sleep capability = %s, want timed_only", got)
	}
}

func TestHerdrLinuxAttachmentUnavailableListenerHoldsLiveSession(t *testing.T) {
	p, _ := uncertaintyProvider(t, "busy", true)
	// The API answers, but there is no client listener in the kernel table.
	// A missing observation is not evidence that no terminal is attached.
	assertAttachmentAnswer(t, p, runtime.ErrRuntimeUnavailable)
}

func TestHerdrLinuxAttachmentResolvesSocketAncestor(t *testing.T) {
	p, _ := uncertaintyProvider(t, "busy", true)
	l := attachmentClientSocket(t, p)
	link := filepath.Join(t.TempDir(), "server")
	if err := os.Symlink(filepath.Dir(p.c.socketPath()), link); err != nil {
		t.Fatal(err)
	}
	p.c.sockPath = filepath.Join(link, "herdr.sock")
	assertAttachmentAnswer(t, p, nil)
	connectAttachmentClient(t, l, true)
	assertAttachmentAnswer(t, p, runtime.ErrRuntimeUnavailable)
}

func TestHerdrLinuxAttachmentExistenceIsReadOnly(t *testing.T) {
	for _, tc := range []struct {
		name, mode, binding string
		want                error
		root                int
		launching           bool
	}{
		{name: "absent", mode: "absent", want: runtime.ErrSessionNotFound},
		{name: "live", mode: "absent", binding: bindModeAgent, want: runtime.ErrRuntimeUnavailable},
		{name: "launching", mode: "exited_close_fails", binding: bindModeAgent, launching: true, want: runtime.ErrRuntimeUnavailable},
		{name: "exited", mode: "exited_close_fails", binding: bindModeAgent, want: runtime.ErrSessionNotFound},
		{name: "gone_pane", mode: "gone", binding: bindModeShell, want: runtime.ErrSessionNotFound},
		{name: "mismatched_root", mode: "absent", binding: bindModeShell, root: 4100, want: runtime.ErrSessionNotFound},
		{name: "read_failure", mode: "transport", binding: bindModeAgent, want: runtime.ErrRuntimeUnavailable},
		{name: "malformed", mode: "malformed", binding: bindModeAgent, want: runtime.ErrRuntimeUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, log := uncertaintyProvider(t, tc.mode, true)
			l := attachmentClientSocket(t, p)
			connectAttachmentClient(t, l, true)
			if tc.binding != "" {
				bindTestPane(t, p, "fixture", tc.binding)
			}
			if tc.launching {
				if err := p.SetMeta("fixture", metaBoundAt, "253370764800"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.root != 0 {
				seedShellRoot(t, p, "fixture", tc.root, "born")
				stubProcessIdentity(t, func(int) (string, error) { return "born", nil })
			}
			if err := p.SetMeta("fixture", "ATTACH_PROBE_SENTINEL", "keep"); err != nil {
				t.Fatal(err)
			}
			before := sidecarFiles(t, p)
			assertAttachmentAnswer(t, p, tc.want)
			if !maps.Equal(before, sidecarFiles(t, p)) {
				t.Error("attachment probe changed a binding")
			}
			calls, err := os.ReadFile(log)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			for _, verb := range []string{"pane close", "agent start", "session start", "send-key", "pane run"} {
				if strings.Contains(string(calls), verb) {
					t.Errorf("attachment probe wrote through %q: %s", verb, calls)
				}
			}
		})
	}
}

func TestHerdrLinuxAttachmentAbsentServer(t *testing.T) {
	p, _ := uncertaintyProvider(t, "transport", false)
	assertAttachmentAnswer(t, p, runtime.ErrSessionNotFound)
}

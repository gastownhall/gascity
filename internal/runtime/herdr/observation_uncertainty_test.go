//go:build !windows

package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// uncertaintyProvider extends the existing contract CLI fake with failed-read
// shapes and records verbs. The socket, independently, says whether a server
// accepts connections. No test invokes the installed herdr.
func uncertaintyProvider(t *testing.T, mode string, live bool) (*Provider, string) {
	t.Helper()
	p := newContractProvider(t, "absent")
	if live {
		listenHerdrSocket(t, p)
	}
	log := filepath.Join(t.TempDir(), "calls.log")
	extra := fmt.Sprintf(`printf '%%s\n' "$*" >> %q
case "$1_$2" in
agent_get)
  case %q in
  transport) echo 'fixture transport unavailable' >&2; exit 1 ;;
  malformed) printf 'not-json'; exit 0 ;;
  esac ;;
agent_list)
  if [ %q = list_failure ]; then echo 'fixture list unavailable' >&2; exit 1; fi ;;
pane_process-info)
  case %q in
  probe_failure) echo 'fixture probe unavailable' >&2; exit 1 ;;
  gone) printf '%%s' '{"error":{"code":"pane_not_found","message":"pane missing"}}'; exit 0 ;;
  misleading) printf '%%s' '{"error":{"code":"permission_denied","message":"record not found in policy"}}'; exit 0 ;;
  misleading_stderr) printf '%%s' '{"error":{"code":"permission_denied","message":"record not_found in policy"}}' >&2; exit 1 ;;
  esac ;;
esac
`, log, mode, mode, mode)
	body := strings.NewReplacer("%MODE%", mode, "%DIR%", filepath.Dir(log)).Replace(contractFakeHerdr)
	body = strings.Replace(body, "shift 2\n", "shift 2\n"+extra, 1)
	if err := os.WriteFile(p.c.bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p, log
}

func unknownObservation(t *testing.T, p *Provider, cause string) error {
	t.Helper()
	got, err := runtime.ObserveLivenessWithError(p, "fixture", nil)
	if got != (runtime.Liveness{}) {
		t.Errorf("unknown observation = %+v, want zero", got)
	}
	if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Errorf("read error = %v, want runtime unavailable", err)
	}
	if err == nil || !strings.Contains(err.Error(), cause) {
		t.Errorf("read error = %v, want original cause %q", err, cause)
	}
	return err
}

func TestHerdrObservationPreservesUnknown(t *testing.T) {
	for _, tc := range []struct {
		mode, cause, binding string
	}{
		{"transport", "fixture transport unavailable", bindModeShell},
		{"transport", "fixture transport unavailable", bindModeAgent},
		{"malformed", "decod", bindModeShell},
		{"list_failure", "fixture list unavailable", bindModeAgent},
		{"probe_failure", "fixture probe unavailable", bindModeShell},
		{"exited_close_fails", "reaping exited agent pane", bindModeAgent},
	} {
		t.Run(tc.mode+"_"+tc.binding, func(t *testing.T) {
			p, _ := uncertaintyProvider(t, tc.mode, true)
			bindTestPane(t, p, "fixture", tc.binding)
			before := sidecarFiles(t, p)
			err := unknownObservation(t, p, tc.cause)
			if tc.mode == "malformed" {
				var syntax *json.SyntaxError
				if !errors.As(err, &syntax) {
					t.Errorf("read error = %v, want preserved JSON cause", err)
				}
			} else {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					t.Errorf("read error = %v, want preserved command-exit cause", err)
				}
			}
			if !maps.Equal(before, sidecarFiles(t, p)) {
				t.Error("unknown observation changed the sidecar")
			}
		})
	}
}

func TestHerdrUnreadableIdentityIsNeverAbsence(t *testing.T) {
	for _, live := range []bool{false, true} {
		t.Run(fmt.Sprintf("listener_%t", live), func(t *testing.T) {
			p, _ := uncertaintyProvider(t, "absent", live)
			seedShellRoot(t, p, "fixture", 4242, "born")
			denied := errors.New("fixture identity denied")
			stubProcessIdentity(t, func(int) (string, error) { return "", denied })
			before := sidecarFiles(t, p)
			got, err := runtime.ObserveLivenessWithError(p, "fixture", nil)
			if got != (runtime.Liveness{}) {
				t.Errorf("unreadable identity observation = %+v, want zero", got)
			}
			for _, cause := range []error{runtime.ErrRuntimeUnavailable, errRootIdentityUnknown, denied} {
				if !errors.Is(err, cause) {
					t.Errorf("identity error = %v, want preserved %v", err, cause)
				}
			}
			if !maps.Equal(before, sidecarFiles(t, p)) {
				t.Error("unreadable identity changed the sidecar")
			}
		})
	}
}

func TestHerdrAnsweredObservationKeepsExistingVerdict(t *testing.T) {
	for _, tc := range []struct {
		name, mode, binding string
		pid                 int
		running, gone       bool
	}{
		{name: "absent", mode: "absent"},
		{name: "registry", mode: "busy", running: true},
		{name: "owned_shell", mode: "absent", binding: bindModeShell, pid: 4242, running: true},
		{name: "mismatched_root", mode: "absent", binding: bindModeShell, pid: 4100},
		{name: "legacy_shell", mode: "absent", binding: bindModeShell, running: true},
		{name: "agent_busy", mode: "absent", binding: bindModeAgent, running: true},
		{name: "gone", mode: "gone", binding: bindModeShell, gone: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := uncertaintyProvider(t, tc.mode, true)
			if tc.binding != "" {
				bindTestPane(t, p, "fixture", tc.binding)
			}
			if tc.pid != 0 {
				seedShellRoot(t, p, "fixture", tc.pid, "born")
				stubProcessIdentity(t, func(int) (string, error) { return "born", nil })
			}
			got, err := runtime.ObserveLivenessWithError(p, "fixture", nil)
			if err != nil {
				t.Fatalf("answered observation error = %v", err)
			}
			if got.Running != tc.running {
				t.Errorf("Running = %t, want %t", got.Running, tc.running)
			}
			if !tc.running && got != (runtime.Liveness{}) {
				t.Errorf("absent observation = %+v, want zero", got)
			}
			if tc.gone {
				if pane, err := p.GetMeta("fixture", metaBoundPane); err != nil || pane != "" {
					t.Errorf("gone pane binding = %q, %v, want cleared", pane, err)
				}
			}
		})
	}
}

func TestHerdrBoolObservationsKeepTheirShape(t *testing.T) {
	p, _ := uncertaintyProvider(t, "transport", true)
	if got := p.ObserveLiveness("fixture", nil); got != (runtime.Liveness{}) {
		t.Errorf("bool-shaped observation = %+v, want zero", got)
	}
	if p.IsRunning("fixture") {
		t.Error("unknown read reported running")
	}
	names, _ := p.ListRunning("")
	if slices.Contains(names, "fixture") {
		t.Error("unknown read listed the session")
	}
}

func TestHerdrObservationDoesNotClaimFreshnessOrServerDeath(t *testing.T) {
	p, _ := uncertaintyProvider(t, "absent", true)
	if runtime.FreshReadable(p) {
		t.Error("error-bearing observation must not claim object freshness")
	}
	if _, ok := any(p).(runtime.ServerDeathConfirmer); ok {
		t.Error("error-bearing observation must not attest complete server absence")
	}
}

func TestHerdrProbeRejectsGoneTextWithoutCode(t *testing.T) {
	for _, mode := range []string{"missing_binary", "misleading", "misleading_stderr"} {
		t.Run(mode, func(t *testing.T) {
			p, _ := uncertaintyProvider(t, mode, true)
			bindTestPane(t, p, "fixture", bindModeShell)
			if mode == "missing_binary" {
				p.c.bin = "gctest-absent-herdr-ga-3pkqth5j"
			}
			before := sidecarFiles(t, p)
			if _, _, err := p.probePaneRoot(context.Background(), "%5"); err == nil {
				t.Error("uncoded not-found text became a confirmed-gone pane")
			}
			_, state, err := classifyBinding(p.lookupOps(context.Background(), "fixture"))
			if err == nil {
				t.Errorf("binding state = %v with no error, want failed observation", state)
			}
			if !maps.Equal(before, sidecarFiles(t, p)) {
				t.Error("uncoded failure cleared the binding")
			}
		})
	}
}

func TestHerdrUnknownStartPreservesWorkdirAndBinding(t *testing.T) {
	for _, mode := range []string{"transport", "list_failure", "probe_failure", "identity"} {
		t.Run(mode, func(t *testing.T) {
			p, log := uncertaintyProvider(t, mode, true)
			bindMode := bindModeShell
			if mode == "list_failure" {
				bindMode = bindModeAgent
			}
			bindTestPane(t, p, "fixture", bindMode)
			if mode == "identity" {
				seedShellRoot(t, p, "fixture", 4242, "born")
				stubProcessIdentity(t, func(int) (string, error) { return "", errors.New("identity denied") })
			}
			before := sidecarFiles(t, p)
			work, overlay := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(overlay, "must-not-stage"), []byte("fixture"), 0o600); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(work, "must-not-prestart")
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			err := p.Start(ctx, "fixture", runtime.Config{
				Command: "claude", WorkDir: work, OverlayDir: overlay,
				PreStart: []string{fmt.Sprintf("printf marker > %q", marker)},
			})
			if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
				t.Errorf("Start error = %v, want unavailable", err)
			}
			if mode == "identity" && !errors.Is(err, errRootIdentityUnknown) {
				t.Errorf("Start error = %v, want root-identity cause", err)
			}
			for _, path := range []string{marker, filepath.Join(work, "must-not-stage")} {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("Start reached workdir side effect %s (stat error %v)", filepath.Base(path), err)
				}
			}
			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			for _, verb := range []string{"tab close", "tab create", "workspace create", "pane run", "agent start"} {
				if strings.Contains(string(calls), verb) {
					t.Errorf("unknown Start issued forbidden %q:\n%s", verb, calls)
				}
			}
			if !maps.Equal(before, sidecarFiles(t, p)) {
				t.Error("unknown Start changed the sidecar")
			}
		})
	}
}

// Exercise DS through observable classification, keeping RED compilable before
// the builder introduces its private serverEndpointAbsent helper.
func TestHerdrObservationClassifiesEndpointEvidence(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		dialErr              error
		accepts, unavailable bool
		listenerErr          bool
	}{
		{name: "missing"},
		{name: "refused", dialErr: syscall.ECONNREFUSED},
		{name: "accepting", accepts: true, unavailable: true},
		{name: "timeout", dialErr: context.DeadlineExceeded, unavailable: true},
		{name: "permission", dialErr: os.ErrPermission, unavailable: true},
		{name: "windows_listener_table_unavailable", dialErr: syscall.ECONNREFUSED, listenerErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := uncertaintyProvider(t, "transport", tc.accepts)
			if tc.dialErr != nil {
				p.c.dialUnix = func(context.Context, string) (net.Conn, error) { return nil, tc.dialErr }
			}
			if tc.listenerErr {
				p.c.unixListening = func(string) (bool, error) { return false, os.ErrPermission }
			}
			got, err := runtime.ObserveLivenessWithError(p, "fixture", nil)
			if got != (runtime.Liveness{}) {
				t.Errorf("failed read = %+v, want zero", got)
			}
			if errors.Is(err, runtime.ErrRuntimeUnavailable) != tc.unavailable || !tc.unavailable && err != nil {
				t.Errorf("observation error = %v, want unavailable=%t", err, tc.unavailable)
			}
			guardErr := p.startGuard(t.Context(), "fixture")
			if errors.Is(guardErr, runtime.ErrRuntimeUnavailable) != tc.unavailable || !tc.unavailable && guardErr != nil {
				t.Errorf("start guard error = %v, want unavailable=%t", guardErr, tc.unavailable)
			}
		})
	}
}

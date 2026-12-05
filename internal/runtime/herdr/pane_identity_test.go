package herdr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/runtime/proctable"
)

func stubProcessIdentity(t *testing.T, fn func(int) (string, error)) {
	t.Helper()
	saved := processIdentity
	processIdentity = fn
	t.Cleanup(func() { processIdentity = saved })
}

func TestClassifyRoot(t *testing.T) {
	denied := errors.New("identity read denied")
	for _, tc := range []struct {
		name    string
		stored  paneRoot
		pid     int
		start   string
		readErr error
		want    rootOwnership
		read    bool
	}{
		{"empty", paneRoot{}, 4242, "", nil, rootUnverified, false},
		{"pid_only", paneRoot{PID: 4242}, 4242, "", nil, rootUnverified, false},
		{"start_only", paneRoot{Start: "born"}, 4242, "", nil, rootUnverified, false},
		{"negative_stored_pid", paneRoot{-1, "born"}, 4242, "", nil, rootUnverified, false},
		{"stored_pid_one", paneRoot{1, "born"}, 4242, "", nil, rootUnverified, false},
		{"blank_start", paneRoot{4242, " \t"}, 4242, "", nil, rootUnverified, false},
		{"no_current_pid", paneRoot{4242, "born"}, 0, "", nil, rootUnverified, false},
		{"negative_current_pid", paneRoot{4242, "born"}, -1, "", nil, rootUnverified, false},
		{"different_pid_same_start", paneRoot{4100, "born"}, 4242, "born", nil, rootMismatch, false},
		{"current_pid_one", paneRoot{4242, "born"}, 1, "born", nil, rootMismatch, false},
		{"gone", paneRoot{4242, "born"}, 4242, "", fmt.Errorf("read: %w", proctable.ErrProcessGone), rootMismatch, true},
		{"unknown", paneRoot{4242, "born"}, 4242, "", denied, rootUnverified, true},
		{"owned", paneRoot{4242, "born"}, 4242, "born", nil, rootOwned, true},
		{"reused_pid", paneRoot{4242, "born"}, 4242, "new-birth", nil, rootMismatch, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			got, err := classifyRoot(tc.stored, tc.pid, func(pid int) (string, error) {
				calls++
				if !tc.read || pid != tc.pid {
					t.Errorf("unexpected identity read for PID %d", pid)
				}
				return tc.start, tc.readErr
			})
			if got != tc.want {
				t.Errorf("ownership = %v, want %v", got, tc.want)
			}
			wantCalls := 0
			if tc.read {
				wantCalls = 1
			}
			if calls != wantCalls {
				t.Errorf("identity reads = %d, want %d", calls, wantCalls)
			}
			if errors.Is(tc.readErr, denied) {
				if !errors.Is(err, errRootIdentityUnknown) || !errors.Is(err, denied) {
					t.Errorf("error = %v, want unknown AND original read error", err)
				}
			} else if err != nil {
				t.Errorf("error = %v, want nil", err)
			}
		})
	}
}

func TestBindPlacementRewritesRootIdentityPair(t *testing.T) {
	for _, tc := range []struct {
		name, pane, captured, wantPID, wantStart string
		seed, removeErr                          bool
		captureErr                               error
	}{
		{name: "first_bind", pane: "p1", captured: "first", wantPID: "4242", wantStart: "first"},
		{name: "new_pane", pane: "p2", captured: "second", wantPID: "4242", wantStart: "second", seed: true},
		{name: "failed_capture", pane: "p2", seed: true, captureErr: errors.New("capture denied")},
		{name: "empty_capture", pane: "p2", seed: true},
		{name: "percent_pane", pane: "%5", captured: "second", seed: true},
		{name: "remove_failure", pane: "p2", captured: "second", removeErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHerdr(t, filepath.Join(t.TempDir(), "unused"))
			p := newFakeStartProvider(t, f)
			if tc.removeErr {
				path := filepath.Join(p.metaDir, sanitize("fixture"), sanitize(metaBoundShellPID), "held")
				if err := os.MkdirAll(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.seed {
				for key, val := range map[string]string{metaBoundShellPID: "4100", metaBoundShellID: "old", metaBoundPane: "old-pane"} {
					if err := p.SetMeta("fixture", key, val); err != nil {
						t.Fatal(err)
					}
				}
			}
			stubProcessIdentity(t, func(pid int) (string, error) {
				if pid != 4242 || tc.pane == "%5" {
					t.Errorf("unexpected capture for PID %d, pane %s", pid, tc.pane)
				}
				return tc.captured, tc.captureErr
			})
			err := p.bindPlacement("fixture", agentInfo{PaneID: tc.pane, TabID: "t1"}, bindModeShell)
			if tc.removeErr {
				if err == nil {
					t.Error("binding ignored the failure to remove the stale identity key")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			pid, pidErr := p.GetMeta("fixture", metaBoundShellPID)
			start, startErr := p.GetMeta("fixture", metaBoundShellID)
			if pidErr != nil || startErr != nil || pid != tc.wantPID || start != tc.wantStart {
				t.Errorf("stored pair = (%q, %q), errors (%v, %v); want (%q, %q)", pid, start, pidErr, startErr, tc.wantPID, tc.wantStart)
			}
			if pane, err := p.GetMeta("fixture", metaBoundPane); err != nil || pane != tc.pane {
				t.Errorf("bound pane = %q, %v; want %q", pane, err, tc.pane)
			}
		})
	}
}

func TestStartBindsRootIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, command, identity string
		captureErr              error
	}{
		{"raw", "exec sleep 120", "born", nil},
		{"agent", "claude", "born", nil},
		{"capture_failure", "claude", "", errors.New("capture denied")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHerdr(t, filepath.Join(t.TempDir(), "unused"))
			p := newFakeStartProvider(t, f)
			captures := 0
			stubProcessIdentity(t, func(pid int) (string, error) {
				captures++
				if pid != 4242 {
					t.Errorf("captured PID %d, want fake root 4242", pid)
				}
				if tc.captureErr != nil && captures == 1 {
					return "provisional", nil
				}
				return tc.identity, tc.captureErr
			})
			if err := p.start(context.Background(), "fixture", runtime.Config{Command: tc.command}); err != nil {
				t.Fatalf("start: %v", err)
			}
			if tc.captureErr != nil && captures < 2 {
				t.Errorf("identity captures = %d; want provisional success followed by final failure", captures)
			}
			wantPID := "4242"
			if tc.captureErr != nil {
				wantPID = ""
			}
			pid, pidErr := p.GetMeta("fixture", metaBoundShellPID)
			identity, idErr := p.GetMeta("fixture", metaBoundShellID)
			if pidErr != nil || idErr != nil || pid != wantPID || identity != tc.identity {
				t.Errorf("Start bound (%q, %q), errors (%v, %v); want (%q, %q)", pid, identity, pidErr, idErr, wantPID, tc.identity)
			}
		})
	}
}

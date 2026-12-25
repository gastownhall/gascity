package userscope

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime/proctable"
)

// fakeAdopter is a host with one movable shell, pid 40, that reaches unit
// u.scope once busctl has run.
func fakeAdopter(calls *[][]string) Adopter {
	return Adopter{
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			*calls = append(*calls, append([]string{name}, args...))
			return nil, nil
		},
		Cgroup:   func(int) (string, error) { return "0::/user.slice/app.slice/u.scope\n", nil },
		Identity: func(int) (string, error) { return "100", nil },
		Processes: func() ([]proctable.ProcessRecord, error) {
			return []proctable.ProcessRecord{{PID: 40, PPID: 1}, {PID: 42, PPID: 41}, {PID: 41, PPID: 40}, {PID: 50, PPID: 1}}, nil
		},
	}
}

func TestAdoptAsksForAScopeHoldingTheRootAndItsDescendants(t *testing.T) {
	var calls [][]string
	err := fakeAdopter(&calls).Adopt(context.Background(), Scope{Unit: "u.scope", Slice: "a.slice", Description: "d e"}, []int{40})
	if err != nil {
		t.Fatalf("Adopt: %v", err)
	}
	want := []string{
		"busctl", "--user", "call", "org.freedesktop.systemd1", "/org/freedesktop/systemd1",
		"org.freedesktop.systemd1.Manager", "StartTransientUnit", "ssa(sv)a(sa(sv))",
		"u.scope", "fail", "4",
		"PIDs", "au", "3", "40", "41", "42",
		"CollectMode", "s", "inactive-or-failed",
		"Description", "s", "d e",
		"Slice", "s", "a.slice",
		"0",
	}
	if len(calls) != 1 || !slices.Equal(calls[0], want) {
		t.Fatalf("calls = %q, want one %q", calls, want)
	}
}

func TestAdoptOmitsUnspecifiedProperties(t *testing.T) {
	got := startScopeArgs(Scope{Unit: "u.scope"}, []int{40})
	want := []string{"u.scope", "fail", "2", "PIDs", "au", "1", "40", "CollectMode", "s", "inactive-or-failed", "0"}
	if !slices.Equal(got[7:], want) {
		t.Fatalf("args = %q, want %q", got[7:], want)
	}
}

func TestAdoptRefusesAndReportsAFailedMove(t *testing.T) {
	gone := errors.New("gone")
	for name, tc := range map[string]struct {
		pids   []int
		mutate func(*Adopter)
		want   string
		moved  bool
	}{
		"no pids":  {pids: nil, want: "movable"},
		"init":     {pids: []int{40, 1}, want: "movable"},
		"negative": {pids: []int{-1}, want: "movable"},
		"gone before": {
			pids:   []int{40},
			mutate: func(a *Adopter) { a.Identity = func(int) (string, error) { return "", gone } },
			want:   "start identity of pid 40",
		},
		"no process table": {
			pids:   []int{40},
			mutate: func(a *Adopter) { a.Processes = func() ([]proctable.ProcessRecord, error) { return nil, gone } },
			want:   "descendants of pid 40",
		},
		"gone during": {
			pids:   []int{40},
			mutate: func(a *Adopter) { a.Cgroup = func(int) (string, error) { return "", gone } },
			want:   "cgroup of pid 40",
			moved:  true,
		},
		"reused": {
			pids: []int{40},
			mutate: func(a *Adopter) {
				reads := 0
				a.Identity = func(int) (string, error) { reads++; return []string{"100", "200"}[reads-1], nil }
			},
			want:  "reused",
			moved: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var calls [][]string
			a := fakeAdopter(&calls)
			if tc.mutate != nil {
				tc.mutate(&a)
			}
			err := a.Adopt(context.Background(), Scope{Unit: "u.scope"}, tc.pids)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Adopt = %v, want an error naming %q", err, tc.want)
			}
			if moved := len(calls) > 0; moved != tc.moved {
				t.Errorf("asked for the scope = %v, want %v", moved, tc.moved)
			}
		})
	}
}

func TestAdoptReportsTheManagerRefusal(t *testing.T) {
	var calls [][]string
	a := fakeAdopter(&calls)
	asked := 0
	a.Run = func(context.Context, string, ...string) ([]byte, error) {
		asked++
		return []byte("Call failed: nope\n"), errors.New("exit status 1")
	}
	err := a.Adopt(context.Background(), Scope{Unit: "u.scope"}, []int{40})
	if err == nil || !strings.Contains(err.Error(), "Call failed: nope") {
		t.Fatalf("Adopt = %v, want the busctl output", err)
	}
	if asked != 1 {
		t.Fatalf("asked %d times; with no process gone there is nothing to retry", asked)
	}
}

func TestAdoptWaitsForMembershipUntilTheContextEnds(t *testing.T) {
	var calls [][]string
	a := fakeAdopter(&calls)
	reads := 0
	a.Cgroup = func(int) (string, error) {
		if reads++; reads < 3 {
			return "0::/user.slice/server.scope\n", nil
		}
		return "0::/user.slice/u.scope\n", nil
	}
	if err := a.Adopt(context.Background(), Scope{Unit: "u.scope"}, []int{40}); err != nil || reads != 3 {
		t.Fatalf("Adopt = %v after %d reads, want success on the third", err, reads)
	}

	// A unit whose name merely contains the wanted one is not membership.
	a.Cgroup = func(int) (string, error) { return "0::/user.slice/not-u.scope\n", nil }
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := a.Adopt(ctx, Scope{Unit: "u.scope"}, []int{40})
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "not-u.scope") {
		t.Fatalf("Adopt past the deadline = %v, want the deadline and the cgroup", err)
	}

	canceled, stop := context.WithCancel(context.Background())
	stop()
	if err := a.Adopt(canceled, Scope{Unit: "u.scope"}, []int{40}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Adopt on a canceled context = %v, want context.Canceled", err)
	}
}

// systemd-run completes a slice name that has no .slice suffix; the D-Bus
// method refuses it, and with it the whole move.
func TestAdoptNamesTheSliceAsAUnit(t *testing.T) {
	for slice, want := range map[string]string{
		"agents":       "agents.slice",
		"gc-agents":    "gc-agents.slice",
		"my.agents":    "my.agents.slice",
		"agents.slice": "agents.slice",
	} {
		got := startScopeArgs(Scope{Unit: "u.scope", Slice: slice}, []int{40})
		i := slices.Index(got, "Slice")
		if i < 0 || i+2 >= len(got) || got[i+2] != want {
			t.Errorf("Slice %q: args = %q, want the property to name %q", slice, got, want)
		}
	}
}

// The user manager refuses the whole list when one listed process has exited,
// so a short-lived child must not leave the pane's shell unmoved.
func TestAdoptRetriesOnceWithoutAProcessThatExited(t *testing.T) {
	var calls [][]string
	a := fakeAdopter(&calls)
	records := []proctable.ProcessRecord{{PID: 40, PPID: 1}, {PID: 41, PPID: 40}, {PID: 42, PPID: 40}}
	a.Processes = func() ([]proctable.ProcessRecord, error) { return records, nil }
	a.Run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{name}, args...))
		if len(calls) == 1 {
			records = records[:2] // 42 exited after it was listed
			return []byte("Call failed: No such process\n"), errors.New("exit status 1")
		}
		return nil, nil
	}
	if err := a.Adopt(context.Background(), Scope{Unit: "u.scope"}, []int{40}); err != nil {
		t.Fatalf("Adopt = %v, want the retry to move the shell", err)
	}
	if len(calls) != 2 || !slices.Contains(calls[0], "42") || slices.Contains(calls[1], "42") || !slices.Contains(calls[1], "41") {
		t.Fatalf("calls = %q, want a second one without the exited pid 42", calls)
	}
}

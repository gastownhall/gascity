package beads

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestBDReadCountsScopedInterval(t *testing.T) {
	dir := t.TempDir()
	counts := BeginBDReadCounts([]string{dir})
	defer counts.Stop()
	runner := observeBDReadRunner(func(string, string, ...string) ([]byte, error) {
		return nil, errors.New("read failed")
	})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { _, _ = runner(dir, "bd", "show", "test-1") })
	}
	wg.Wait()
	_, _ = runner(dir, "bd", "update", "test-1")
	_, _ = runner(dir, "bd", "dep", "add", "test-1", "test-2")
	_, _ = runner(dir, "other", "list")
	_, _ = runner(dir+"-other", "bd", "list")
	got := counts.Stop()
	if len(got) != 1 || got[0].Count != 8 || got[0].Operation != "show" || got[0].Dir != dir || !strings.Contains(got[0].Caller, "TestBDReadCountsScopedInterval") {
		t.Fatalf("counts = %+v, want eight failed shows from this caller only", got)
	}
	_, _ = runner(dir, "bd", "show", "test-1")
	if again := counts.Stop(); len(again) != 1 || again[0].Count != 8 {
		t.Fatalf("stopped counts changed: %+v", again)
	}
	next := BeginBDReadCounts([]string{dir})
	defer next.Stop()
	if got := next.Stop(); len(got) != 0 {
		t.Fatalf("next interval inherited reads: %+v", got)
	}
}

func TestBDReadCountsReadVerbs(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"list", "--json"}, "list"},
		{[]string{"show", "test-1"}, "show"},
		{[]string{"ready"}, "ready"},
		{[]string{"query", "status=open"}, "query"},
		{[]string{"dep", "list", "test-1"}, "dep list"},
		{[]string{"dep", "add", "test-1", "test-2"}, ""},
		{[]string{"update", "test-1"}, ""},
		{nil, ""},
	} {
		if got := bdCountedReadOperation(tc.args); got != tc.want {
			t.Errorf("operation(%v) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

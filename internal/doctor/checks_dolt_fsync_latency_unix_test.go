//go:build unix

package doctor

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/fsyncprobe"
)

// TestMain lets the test binary stand in for the detached `gc dolt-state
// fsync-probe-worker` that fsyncprobe.Probe re-execs.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "dolt-state" && os.Args[2] == "fsync-probe-worker" {
		hangAsFsyncProbeWorker()
	}
	os.Exit(m.Run())
}

// hangAsFsyncProbeWorker plays a worker stuck in fsync: it holds the result
// pipe open and never answers. The result decoder skips whitespace, so writing
// it tells the worker when nobody is listening any more and it can exit. The
// cap turns a broken bound into a test failure instead of a hang.
func hangAsFsyncProbeWorker() {
	result := os.NewFile(fsyncprobe.ResultFD, "fsync-probe-result")
	giveUp := time.After(30 * time.Second)
	for {
		if _, err := result.Write([]byte(" ")); err != nil {
			os.Exit(0)
		}
		select {
		case <-giveUp:
			os.Exit(0)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// The check calls the real probe here, so the bound under test is the one it
// ships with.
func TestDoltFsyncLatencyCheck_ReturnsWhenProbeNeverAnswers(t *testing.T) {
	const (
		bound = 300 * time.Millisecond
		slack = 10 * time.Second
	)
	dir := setupManagedDoltCity(t)
	t.Setenv("GC_DOLT_FSYNC_ERROR_MS", "300")
	c := NewDoltFsyncLatencyCheck(dir, false)

	start := time.Now()
	r := c.Run(&CheckContext{})
	elapsed := time.Since(start)

	if elapsed > bound+slack {
		t.Errorf("check took %s, want at most the %s bound plus %s", elapsed, bound, slack)
	}
	if r.Status != StatusError || !strings.Contains(r.Message, "had not finished after 300 ms") {
		t.Fatalf("status = %d, want Error for an unfinished probe; msg = %s", r.Status, r.Message)
	}
}

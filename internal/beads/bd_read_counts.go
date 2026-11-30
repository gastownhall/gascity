package beads

import (
	"cmp"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// BDReadCount attributes bd runner calls to a store, caller and read operation.
// It counts attempts (including failed reads), not subprocess leaders: a runner
// may coalesce calls. Writes are never included.
type BDReadCount struct {
	Dir       string `json:"dir"`
	Caller    string `json:"caller"`
	Operation string `json:"operation"`
	Count     int    `json:"count"`
}

type bdReadKey struct{ dir, caller, operation string }

var bdReadIntervals = struct {
	sync.Mutex
	active map[*BDReadCounts]bool
}{active: make(map[*BDReadCounts]bool)}

// BDReadCounts owns a bounded observation interval over selected store dirs.
// Its counts include concurrent background calls to those stores; the caller
// identifies their origin. Overlapping intervals observe the same calls. No
// results or counts are carried into the next interval.
type BDReadCounts struct {
	dirs   map[string]bool
	counts map[bdReadKey]int // protected by bdReadIntervals
}

// BeginBDReadCounts starts observing bd read attempts in dirs until Stop.
// Directory names have the same meaning as CommandRunner's dir argument.
func BeginBDReadCounts(dirs []string) *BDReadCounts {
	c := &BDReadCounts{dirs: make(map[string]bool), counts: make(map[bdReadKey]int)}
	for _, dir := range dirs {
		if dir != "" {
			c.dirs[filepath.Clean(dir)] = true
		}
	}
	bdReadIntervals.Lock()
	bdReadIntervals.active[c] = true
	bdReadIntervals.Unlock()
	return c
}

// Stop ends the interval and returns deterministic counts. It is idempotent
// and safe to call concurrently with reads or another Stop.
func (c *BDReadCounts) Stop() []BDReadCount {
	if c == nil {
		return nil
	}
	bdReadIntervals.Lock()
	defer bdReadIntervals.Unlock()
	delete(bdReadIntervals.active, c)
	rows := make([]BDReadCount, 0, len(c.counts))
	for key, n := range c.counts {
		rows = append(rows, BDReadCount{Dir: key.dir, Caller: key.caller, Operation: key.operation, Count: n})
	}
	slices.SortFunc(rows, func(a, b BDReadCount) int {
		return cmp.Or(cmp.Compare(a.Dir, b.Dir), cmp.Compare(a.Caller, b.Caller), cmp.Compare(a.Operation, b.Operation))
	})
	return rows
}

func observeBDReadRunner(runner CommandRunner) CommandRunner {
	return func(dir, name string, args ...string) ([]byte, error) {
		if name == "bd" {
			countBDRead(dir, args)
		}
		return runner(dir, name, args...)
	}
}

func countBDRead(dir string, args []string) {
	op := bdCountedReadOperation(args)
	if op == "" {
		return
	}
	bdReadIntervals.Lock()
	defer bdReadIntervals.Unlock()
	if len(bdReadIntervals.active) == 0 {
		return
	}
	dir = filepath.Clean(dir)
	caller := ""
	for c := range bdReadIntervals.active {
		if !c.dirs[dir] {
			continue
		}
		if caller == "" {
			caller = bdReadCaller()
		}
		c.counts[bdReadKey{dir, caller, op}]++
	}
}

func bdReadCaller() string {
	var pcs [48]uintptr
	n := runtime.Callers(2, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	for {
		frame, more := frames.Next()
		// Attribute to the consumer, past the store's retry/decoding layers.
		if frame.Function != "" && (!strings.Contains("/"+filepath.ToSlash(frame.File), "/internal/beads/") || strings.HasSuffix(frame.File, "_test.go")) {
			return frame.Function
		}
		if !more {
			return "unknown"
		}
	}
}

func bdCountedReadOperation(args []string) string {
	if len(args) == 0 {
		return ""
	}
	switch args[0] {
	case "list", "show", "ready", "query", "count":
		return args[0]
	case "dep":
		if len(args) > 1 && args[1] == "list" {
			return "dep list"
		}
	}
	return ""
}

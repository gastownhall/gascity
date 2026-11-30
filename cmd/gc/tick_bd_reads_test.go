package main

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

func TestNudgeDispatchTickReusesSessionSnapshot(t *testing.T) {
	dir := t.TempDir()
	store := beads.NewBdStore(dir, func(string, string, ...string) ([]byte, error) {
		return []byte("[]"), nil
	})
	cr := &CityRuntime{cityPath: dir, cfg: supervisorCfg(), standaloneCityStore: store, sp: runtime.NewFake(), stderr: io.Discard}
	ctx := context.Background()
	count := func(reuse bool) int {
		t.Helper()
		reads := beads.BeginBDReadCounts([]string{dir})
		defer reads.Stop()
		snapshot := cr.loadSessionBeadSnapshot()
		if snapshot == nil {
			t.Fatal("snapshot load failed")
		}
		for range 2 {
			if reuse {
				cr.nudgeDispatchTick(ctx, snapshot)
			} else {
				cr.nudgeDispatchTick(ctx)
			}
		}
		total := 0
		for _, read := range reads.Stop() {
			total += read.Count
		}
		return total
	}
	before, after := count(false), count(true)
	if before != 6 || after != 2 {
		t.Fatalf("session snapshot bd reads before=%d after=%d, want one census instead of three", before, after)
	}
	t.Logf("fixture tick: bd reads before=%d after=%d (two consumers)", before, after)
}

func TestTickBDReadTraceCounts(t *testing.T) {
	dir := t.TempDir()
	store := beads.NewBdStore(dir, func(string, string, ...string) ([]byte, error) {
		return []byte("[]"), nil
	})
	cr := &CityRuntime{cityPath: dir, cfg: supervisorCfg(), standaloneCityStore: store, sp: runtime.NewFake(), stderr: io.Discard}
	tracer := newSessionReconcilerTracer(dir, "trace-town", io.Discard)
	t.Cleanup(func() { _ = tracer.Close() })
	for i := range 2 {
		cycle := tracer.BeginCycle(TraceTickTriggerPatrol, "", time.Now(), cr.cfg)
		if cycle == nil {
			t.Fatal("trace disabled")
		}
		stop := cr.traceTickBDReads(cycle)
		if i == 0 {
			cr.loadSessionBeadSnapshot()
		}
		stop(false)
		if err := cycle.End(TraceCompletionCompleted, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := tracer.Close(); err != nil {
		t.Fatal(err)
	}
	records, err := ReadTraceRecords(traceCityRuntimeDir(dir), TraceFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var totals []int
	for _, record := range records {
		if demandTraceString(record, "operation_name") == "bd_read_counts" {
			if demandTraceString(record, "scope") != "store_interval" {
				t.Fatalf("missing interval scope: %+v", record.Fields)
			}
			totals = append(totals, demandTraceInt(t, record, "read_count"))
		}
	}
	if len(totals) != 2 || totals[0] == 0 || totals[1] != 0 {
		t.Fatalf("per-tick read totals = %v, want census reads then zero", totals)
	}
}

func TestNudgeDispatchTickUnreadSnapshotDoesNotReload(t *testing.T) {
	dir := t.TempDir()
	store := beads.NewBdStore(dir, func(string, string, ...string) ([]byte, error) {
		t.Error("unread snapshot triggered a bd read")
		return nil, errors.New("unavailable")
	})
	cr := &CityRuntime{cityPath: dir, cfg: supervisorCfg(), standaloneCityStore: store, sp: runtime.NewFake(), stderr: io.Discard}
	cr.nudgeDispatchTick(context.Background(), nil)
	cr.nudgeDispatchTick(context.Background(), newSessionBeadSnapshotWithError(errors.New("partial census")))
}

func TestOpenSnapshotForDispatchReflectsReconcileWrites(t *testing.T) {
	carrier := newSessionBeadSnapshot([]beads.Bead{
		wtickSnapshotBead("s-1", "old-name", ""),
		wtickSnapshotBead("s-2", "closed-name", ""),
	})
	first, _ := carrier.FindInfoByID("s-1")
	second, _ := carrier.FindInfoByID("s-2")
	carrier.WriteBackReconcileInfos(map[string]sessionpkg.Info{
		"s-1": first.ApplyPatch(sessionpkg.MetadataPatch{"session_name": "new-name"}),
		"s-2": second.MarkClosed(),
	})
	dispatch := carrier.openSnapshotForDispatch()
	if _, ok := dispatch.FindInfoByID("s-2"); ok {
		t.Fatal("closed session remained a dispatch candidate")
	}
	if _, ok := dispatch.FindInfoBySessionName("new-name"); !ok {
		t.Fatal("folded session name missing from dispatch index")
	}
	if _, ok := dispatch.FindInfoBySessionName("old-name"); ok {
		t.Fatal("old session name remained in dispatch index")
	}
	if len(carrier.OpenInfos()) != 2 {
		t.Fatal("dispatch projection removed the trace carrier's closed result")
	}
	if got := (*sessionBeadSnapshot)(nil).openSnapshotForDispatch(); got != nil {
		t.Fatal("missing census became an empty census")
	}
	err := errors.New("partial census")
	if got := newSessionBeadSnapshotWithError(err).openSnapshotForDispatch(); !errors.Is(got.LoadError(), err) {
		t.Fatal("dispatch projection swallowed load error")
	}
}

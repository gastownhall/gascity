package beads_test

import (
	"flag"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

var updateNativeSkippedRowsBaseline = flag.Bool("update-skipped-rows-baseline", false, "record the pre-change native List result")

func TestNativeSkippedRowsListBaseline(t *testing.T) {
	beadstest.CheckSkippedRowsListBaseline(t, beads.NewNativeSkippedRowsForConformance(t, 5, false), "testdata/skipped_rows_native_list.golden.json", *updateNativeSkippedRowsBaseline)
}

func TestNativeSkippedRowsReport(t *testing.T) {
	beadstest.RunSkippedRowReaderTests(t, beads.NewNativeSkippedRowsForConformance, "metadata-not-object")
}

func TestNativeSkippedRowsClassHandleConformance(t *testing.T) {
	store := beads.NewNativeSkippedRowsForConformance(t, 1, false)
	beadstest.RequireSkippedRowReader(t, store)
	beadstest.RunClassHandleCapabilityConformance(t, func(*testing.T) beads.Store { return store })
}

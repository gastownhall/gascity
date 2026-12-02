package beads_test

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// TestIsOpenStatus pins Gas City's open set: open and blocked are pending
// work; in_progress, closed and every other status are not.
func TestIsOpenStatus(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   bool
	}{
		{status: "open", want: true},
		{status: "blocked", want: true},
		{status: "in_progress", want: false},
		{status: "closed", want: false},
		{status: "deferred", want: false},
		{status: "", want: false},
		{status: "Open", want: false},
	} {
		if got := beads.IsOpenStatus(tc.status); got != tc.want {
			t.Errorf("IsOpenStatus(%q) = %v, want %v", tc.status, got, tc.want)
		}
	}
}

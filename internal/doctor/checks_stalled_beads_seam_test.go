package doctor

import (
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beadstall"
)

// newStalledBeadsCheck checks one already-open store against the default
// thresholds at the clock now.
func newStalledBeadsCheck(store beads.Store, now func() time.Time) Check {
	return &stalledBeadsCheck{
		open:   func() (StalledBeadLister, error) { return store.List, nil },
		limits: beadstall.DefaultThresholds(),
		now:    now,
	}
}

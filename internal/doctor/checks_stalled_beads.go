package doctor

import (
	"fmt"
	"sort"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beadstall"
)

// stalledBeadsCheckName is the stable name of the stalled in_progress bead
// check.
const stalledBeadsCheckName = "stalled-beads"

// StalledBeadLister lists the beads of one store matching a query. The check
// takes a lister rather than a store so it never holds a raw beads.Store
// (storeclass).
type StalledBeadLister func(beads.ListQuery) ([]beads.Bead, error)

// stalledBeadsCheck reports every in_progress bead whose updated_at has not
// advanced for its priority's threshold. It is a read-only projection of
// beadstall.Detect: it lists beads and formats the detections, and it sends
// no mail, writes no episode and touches no bead or session.
type stalledBeadsCheck struct {
	open   func() (StalledBeadLister, error)
	limits beadstall.Thresholds
	now    func() time.Time
}

// NewStalledBeadsCheck returns the read-only stalled in_progress bead check.
// open is called on each Run, so registering the check never opens a bead
// store. limits come from beadstall.ResolveThresholds, so doctor judges a
// bead exactly as the shared detector does.
func NewStalledBeadsCheck(open func() (StalledBeadLister, error), limits beadstall.Thresholds) Check {
	return &stalledBeadsCheck{open: open, limits: limits, now: time.Now}
}

// Name returns the check's stable identifier.
func (c *stalledBeadsCheck) Name() string { return stalledBeadsCheckName }

// CanFix is false: a stalled bead is the owner's to resume or release.
func (c *stalledBeadsCheck) CanFix() bool { return false }

// Fix is a no-op; the check never changes anything.
func (c *stalledBeadsCheck) Fix(*CheckContext) error { return nil }

// WarmupEligible is false: the check runs on demand only.
func (c *stalledBeadsCheck) WarmupEligible() bool { return false }

// Run lists the in_progress beads and reports those at or over their
// threshold, ordered by bead ID. A store that cannot be opened or listed is
// an error result, never a clean one.
func (c *stalledBeadsCheck) Run(*CheckContext) *CheckResult {
	res := &CheckResult{Name: stalledBeadsCheckName}
	list, err := c.open()
	if err != nil {
		res.Status = StatusError
		res.Message = fmt.Sprintf("stalled in_progress beads unknown: opening bead store: %v", err)
		return res
	}
	items, err := list(beads.ListQuery{Status: "in_progress"})
	if err != nil {
		res.Status = StatusError
		res.Message = fmt.Sprintf("stalled in_progress beads unknown: listing in_progress beads: %v", err)
		return res
	}
	now := c.now()
	var stalled []beadstall.Detection
	for _, b := range items {
		if d := beadstall.Detect(b, c.limits, now); d.Stalled {
			stalled = append(stalled, d)
		}
	}
	if len(stalled) == 0 {
		res.Status = StatusOK
		res.Message = "no stalled in_progress beads"
		return res
	}
	sort.Slice(stalled, func(i, j int) bool { return stalled[i].BeadID < stalled[j].BeadID })
	res.Status = StatusWarning
	res.Message = fmt.Sprintf("%d stalled in_progress bead(s)", len(stalled))
	for _, d := range stalled {
		res.Details = append(res.Details, fmt.Sprintf("%s priority=P%d age=%s threshold=%s",
			d.BeadID, d.Priority, d.Age, d.Threshold))
	}
	res.FixHint = "Resume or release each stalled bead; run gc doctor -v to list them."
	return res
}

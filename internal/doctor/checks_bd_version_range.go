package doctor

import "fmt"

// BDVersionRangeReport is the caller's verdict on the city's bd binary (the
// one its bead stores run: the workspace pin, else bd on PATH). The version
// policy (the supported range and its messages) lives in the gc command,
// which reads `bd version`; doctor only renders the verdict, so this package
// never executes bd itself.
type BDVersionRangeReport struct {
	// Raw is the first line of `bd version` as read.
	Raw string
	// Version is the parsed version (e.g. "1.4.0-rc.4"); empty when unparsed.
	Version string
	// Parsed reports whether Raw carried a recognizable version.
	Parsed bool
	// Supported reports whether Version is inside the supported range.
	Supported bool
	// Series is the major.minor of Version (e.g. "1.4").
	Series string
	// Message explains an out-of-range version.
	Message string
	// FixHint is the remedy for an out-of-range version.
	FixHint string
	// GuardOverride names the operator override (e.g.
	// "GC_BD_VERSION_GUARD=warn") that downgrades an out-of-range refusal to
	// a warning; empty when the guard is enforced.
	GuardOverride string
}

// BDVersionRangeCheck reports whether the city's bd is inside the range this
// gc supports.
type BDVersionRangeCheck struct {
	read func() (BDVersionRangeReport, error)
}

// NewBDVersionRangeCheck returns a bd-version-range check backed by read.
func NewBDVersionRangeCheck(read func() (BDVersionRangeReport, error)) *BDVersionRangeCheck {
	return &BDVersionRangeCheck{read: read}
}

// Name returns the check identifier.
func (c *BDVersionRangeCheck) Name() string { return "bd-version-range" }

// Run classifies the bd version verdict.
func (c *BDVersionRangeCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	rep, err := c.read()
	switch {
	case err != nil:
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("could not read bd version: %v", err)
	case !rep.Parsed:
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("bd version not recognized (%q); supported range not checked", rep.Raw)
	case !rep.Supported && rep.GuardOverride != "":
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("%s (allowed by %s)", rep.Message, rep.GuardOverride)
		r.FixHint = rep.FixHint
	case !rep.Supported:
		r.Status = StatusError
		r.Message = rep.Message
		r.FixHint = rep.FixHint
	case rep.Series == "1.4":
		r.Status = StatusOK
		r.Message = fmt.Sprintf("bd %s (supported; uses the bd CLI for all stores)", rep.Version)
	default:
		r.Status = StatusOK
		r.Message = fmt.Sprintf("bd %s (supported)", rep.Version)
	}
	return r
}

// CanFix returns false: gc never installs or changes bd.
func (c *BDVersionRangeCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *BDVersionRangeCheck) Fix(_ *CheckContext) error { return nil }

// WarmupEligible returns false.
func (c *BDVersionRangeCheck) WarmupEligible() bool { return false }

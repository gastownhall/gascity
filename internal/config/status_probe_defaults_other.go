//go:build !windows

package config

import "time"

// DefaultStatusProbeTimeout is the default per-call budget for a single runtime
// status probe raced by `gc status` and `gc rig status`. Each probe is one
// tmux/ps subprocess pair, and a single agent observation chains several of
// them, so the budget is per sub-probe, not per agent.
const DefaultStatusProbeTimeout = 50 * time.Millisecond

// DefaultStatusObservationTimeout is the default budget for observing one
// agent in `gc status` and `gc rig status`. It is the outer bound on the whole
// observation, which chains several individual probes, each separately bounded
// by DefaultStatusProbeTimeout. Raising the per-probe budget past this ceiling
// has no effect, so the two move together.
const DefaultStatusObservationTimeout = 750 * time.Millisecond

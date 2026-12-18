package main

import (
	"fmt"
	"sort"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/session"
)

// startupHealthEpisodesCheck surfaces active startup-health episodes (a
// session whose provider start keeps failing) so an operator sees a session
// stuck at or past its wake-failure threshold without needing to know the
// startup_health_* metadata keys or query the session-class store by hand.
type startupHealthEpisodesCheck struct {
	cfg      *config.City
	cityPath string
	newStore func(string) (beads.Store, error)
}

func newStartupHealthEpisodesCheck(cfg *config.City, cityPath string, newStore func(string) (beads.Store, error)) *startupHealthEpisodesCheck {
	return &startupHealthEpisodesCheck{cfg: cfg, cityPath: cityPath, newStore: newStore}
}

func (c *startupHealthEpisodesCheck) Name() string { return "startup-health-episodes" }

// CanFix returns false: an operator (or a dedicated recovery order), not this
// check, decides whether to wake, reset, or leave a quarantined session alone.
func (c *startupHealthEpisodesCheck) CanFix() bool { return false }

// Fix is a no-op. Detection only.
func (c *startupHealthEpisodesCheck) Fix(_ *doctor.CheckContext) error { return nil }

// Run classifies every persisted startup-health episode against the same
// defaultMaxWakeAttempts threshold session_lifecycle_parallel.go quarantines
// on, so an operator sees exactly the sessions a provider-start keeps
// refusing without needing to know the startup_health_* metadata keys. A
// malformed episode (no session name recorded) is reported on its own since
// it cannot be attributed to a session. ep.LastDetail is deliberately never
// copied into the result: provider error text can carry secrets (tokens,
// credentials) and must stay out of Message/Details/FixHint. An over-threshold
// episode that is dormant (see startupHealthEpisodeDormant) is a WARN; any
// active or malformed episode makes the check an ERROR.
func (c *startupHealthEpisodesCheck) Run(_ *doctor.CheckContext) *doctor.CheckResult {
	store, err := c.newStore(c.cityPath)
	if err != nil {
		return warnCheck(c.Name(),
			fmt.Sprintf("skipping startup-health episode scan: opening bead store: %v", err),
			"fix bead store access, then rerun gc doctor",
			nil)
	}
	episodes, err := cliSessionFrontDoor(store, c.cfg, c.cityPath).ListStartupHealthEpisodes()
	if err != nil {
		return warnCheck(c.Name(),
			fmt.Sprintf("skipping startup-health episode scan: listing episodes: %v", err),
			"fix bead store access, then rerun gc doctor",
			nil)
	}

	now := time.Now()
	var active, dormant []string
	for _, ep := range episodes {
		if ep.SessionName == "" {
			active = append(active, fmt.Sprintf("malformed startup-health episode: missing session name (consecutive=%d)", ep.ConsecutiveCount))
			continue
		}
		activelyQuarantined := !ep.QuarantinedUntil.IsZero() && ep.QuarantinedUntil.After(now)
		if ep.ConsecutiveCount < defaultMaxWakeAttempts && !activelyQuarantined {
			continue
		}
		if startupHealthEpisodeDormant(ep, now) {
			dormant = append(dormant, formatStartupHealthEpisodeDetail(ep))
		} else {
			active = append(active, formatStartupHealthEpisodeDetail(ep))
		}
	}
	if len(active) == 0 && len(dormant) == 0 {
		return okCheck(c.Name(), "no active startup-health episodes")
	}
	if len(active) == 0 {
		sort.Strings(dormant)
		return warnCheck(c.Name(),
			fmt.Sprintf("%d dormant startup-health episode(s): the hold is over and no start has been attempted since", len(dormant)),
			"nothing is holding these sessions and no start has failed within the last hour; the episode clears automatically on the session's next successful start.",
			dormant)
	}
	details := make([]string, 0, len(active)+len(dormant))
	details = append(details, active...)
	details = append(details, dormant...)
	sort.Strings(details)
	return errorCheck(c.Name(),
		fmt.Sprintf("%d startup-health episode issue(s) found", len(details)),
		"investigate the affected session's provider start failures; a malformed episode's bead metadata needs manual repair. The episode clears automatically on the session's next successful start.",
		details)
}

// startupHealthDormantAfter is how long an episode's last failure must lie in
// the past, with no hold in force, before the episode counts as dormant.
const startupHealthDormantAfter = time.Hour

// startupHealthEpisodeDormant reports whether an over-threshold episode is
// stale rather than live: no hold is in force (StartHoldUntil, the later of
// the quarantine and the retry backoff, is not after now) and the last
// failure is more than startupHealthDormantAfter old, so nothing has tried
// to start the session since. An episode with no recorded last failure cannot
// be shown dormant and stays active.
func startupHealthEpisodeDormant(ep session.StartupHealthEpisode, now time.Time) bool {
	if ep.LastFailureAt.IsZero() || ep.StartHoldUntil().After(now) {
		return false
	}
	return now.Sub(ep.LastFailureAt) > startupHealthDormantAfter
}

// formatStartupHealthEpisodeDetail renders one episode's diagnostic fields.
// Kind and AlertDisposition render their actual stored value rather than an
// assumed constant, since a stalled-reset episode must read differently from
// a startup-death one; empty/zero fields render an explicit fallback label
// instead of an empty field an operator could mistake for a rendering bug.
// LastDetail is deliberately excluded — see the Run doc comment.
func formatStartupHealthEpisodeDetail(ep session.StartupHealthEpisode) string {
	kind := string(ep.Kind)
	if kind == "" {
		kind = "unspecified"
	}
	alert := string(ep.AlertDisposition)
	if alert == "" {
		alert = "none"
	}
	// held_until is the EFFECTIVE hold (StartHoldUntil: the later of the
	// quarantine and the retry backoff), not QuarantinedUntil alone. Past the
	// threshold the quarantine is re-stamped at its fixed duration on every
	// failure while the backoff keeps growing to its cap, so reporting the
	// quarantine by itself would understate how long starts are actually
	// refused. Both are rendered so an operator can still tell the two apart.
	return fmt.Sprintf("%s: %d consecutive %s failures (first=%s, last=%s, quarantined_until=%s, held_until=%s, alert=%s)",
		ep.SessionName, ep.ConsecutiveCount, kind,
		formatStartupHealthDetailTime(ep.FirstFailureAt),
		formatStartupHealthDetailTime(ep.LastFailureAt),
		formatStartupHealthDetailTime(ep.QuarantinedUntil),
		formatStartupHealthDetailTime(ep.StartHoldUntil()),
		alert)
}

func formatStartupHealthDetailTime(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.Format(time.RFC3339)
}

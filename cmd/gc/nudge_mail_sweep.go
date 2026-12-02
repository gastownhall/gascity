package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/mail/beadmail"
	"github.com/gastownhall/gascity/internal/nudgequeue"
)

const (
	nudgeMailSweepDefaultNudgeTTL = 10 * time.Minute
	nudgeMailSweepDefaultMailTTL  = 60 * time.Minute

	// nudgeMailSweepDefaultUnreadMailTTL is the retention window for message
	// beads that have never been marked "read". 0 = disabled: the unread-mail
	// phase is opt-in via [mail] unread_retention_ttl or --unread-mail-ttl
	// (gastownhall/gascity#5240).
	nudgeMailSweepDefaultUnreadMailTTL time.Duration = 0

	nudgeMailSweepCloseBudget         = 50
	nudgeMailSweepWatchdogInterval    = 5 * time.Minute
	nudgeMailSweepWatchdogCloseBudget = 500

	// nudgeMailSweepMailCloseReason is the close_reason stamped on read mail
	// beads before close. It is beadmail.RetentionSweepCloseReason so beadmail's
	// direct-ID gate recognizes these beads as retention-swept (system-aged,
	// still addressable until purge) rather than user-removed.
	nudgeMailSweepMailCloseReason = beadmail.RetentionSweepCloseReason

	// nudgeMailSweepUnreadMailCloseReason is the close_reason stamped on stale
	// unread mail beads before close. It is
	// beadmail.UnreadRetentionSweepCloseReason, the unread counterpart of
	// nudgeMailSweepMailCloseReason, recognized by the same direct-ID gate.
	nudgeMailSweepUnreadMailCloseReason = beadmail.UnreadRetentionSweepCloseReason
)

// nudgeMailSweepResult holds per-category close counts from sweepStaleNudgeMail.
type nudgeMailSweepResult struct {
	NudgeClosed int
	MailClosed  int
}

// nudgeMailSweepMailTTLForConfig resolves the mail-close TTL for the
// controller watchdog and the sweep-nudge-mail order command from
// cfg.Mail.RetentionTTL. An empty (unset) value preserves
// nudgeMailSweepDefaultMailTTL, so a city that has never touched [mail] sees
// no behavior change. An explicitly configured value is honored as-is,
// including "0" — which sweepStaleNudgeMail treats as "skip the mail-close
// phase" rather than a zero-length window. A malformed value falls back to
// the default (with a stderr note) rather than silently disabling the sweep.
func nudgeMailSweepMailTTLForConfig(cfg *config.City, stderr io.Writer) time.Duration {
	if cfg == nil || strings.TrimSpace(cfg.Mail.RetentionTTL) == "" {
		return nudgeMailSweepDefaultMailTTL
	}
	d, err := cfg.Mail.RetentionTTLDuration()
	if err != nil {
		if stderr != nil {
			fmt.Fprintf(stderr, "nudge-mail-sweep: %v; using default %s\n", err, nudgeMailSweepDefaultMailTTL) //nolint:errcheck // best-effort stderr
		}
		return nudgeMailSweepDefaultMailTTL
	}
	return d
}

// nudgeMailSweepMailTTLForCity resolves the mail-close TTL for the
// sweep-nudge-mail order command by reading cityPath's city.toml, returning
// fallback when that config cannot be loaded. A city with no city.toml is a
// legitimate no-config case and stays silent; a config that exists and will not
// parse gets a stderr note, because it would otherwise leave a configured
// retention_ttl looking applied when it is not. It warns and falls back rather
// than failing: this runs as a 5-minute order, and failing it closed would stop
// the sweep entirely for a condition the loader only warns about.
func nudgeMailSweepMailTTLForCity(cityPath string, fallback time.Duration, stderr io.Writer) time.Duration {
	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		if stderr != nil && !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(stderr, "nudge-mail-sweep: %v; using default %s\n", err, fallback) //nolint:errcheck // best-effort stderr
		}
		return fallback
	}
	return nudgeMailSweepMailTTLForConfig(cfg, stderr)
}

// nudgeMailSweepUnreadMailTTLForConfig resolves the unread-mail-close TTL for
// the controller watchdog and the sweep-nudge-mail order command from
// cfg.Mail.UnreadRetentionTTL. The unread-mail phase is opt-in: an empty
// (unset) value or "0" returns 0, which sweepStaleNudgeMail treats as "skip
// the unread-mail phase". A malformed value also returns 0 (with a stderr
// note) so a typo never closes unread mail on an unintended window.
func nudgeMailSweepUnreadMailTTLForConfig(cfg *config.City, stderr io.Writer) time.Duration {
	if cfg == nil || strings.TrimSpace(cfg.Mail.UnreadRetentionTTL) == "" {
		return nudgeMailSweepDefaultUnreadMailTTL
	}
	d, err := cfg.Mail.UnreadRetentionTTLDuration()
	if err != nil {
		if stderr != nil {
			fmt.Fprintf(stderr, "nudge-mail-sweep: %v; unread-mail phase disabled\n", err) //nolint:errcheck // best-effort stderr
		}
		return nudgeMailSweepDefaultUnreadMailTTL
	}
	return d
}

// nudgeMailSweepUnreadMailTTLForCity resolves the unread-mail-close TTL for
// the sweep-nudge-mail order command by reading cityPath's city.toml,
// returning fallback when that config cannot be loaded. Like
// nudgeMailSweepMailTTLForCity, a missing city.toml stays silent while a
// config that exists and will not parse gets a stderr note.
func nudgeMailSweepUnreadMailTTLForCity(cityPath string, fallback time.Duration, stderr io.Writer) time.Duration {
	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		if stderr != nil && !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(stderr, "nudge-mail-sweep: %v; using default unread-mail TTL %s\n", err, fallback) //nolint:errcheck // best-effort stderr
		}
		return fallback
	}
	return nudgeMailSweepUnreadMailTTLForConfig(cfg, stderr)
}

// sweepStaleNudgeMail closes stale consumed nudge beads and read mail beads.
//
// Nudge candidates are open beads with label gc:nudge created before now-nudgeTTL
// whose nudge_id is not in liveNudgeIDSet(nudgeState): not pending or in flight,
// and not a retired item or dead letter whose shadow debt is unpaid. Terminal
// metadata is stamped via nudgequeue.Store.SweepStale before each close so the
// bead audit trail is intact.
//
// Callers load nudgeState before calling. The candidates are then read live from
// the backing store (nudgequeue.Store.StaleShadowsBefore), and a shadow debt is
// marked paid only after its shadow write has returned, so a shadow whose debt
// nudgeState shows paid already reads closed, and a shadow whose debt is unpaid
// is excluded as live. Neither is overwritten with the gc-swept record.
//
// Mail candidates are open message beads with label "read" created before now-mailTTL.
// mailTTL <= 0 skips the mail-close phase entirely (rather than closing every
// read mail bead immediately).
//
// Unread mail candidates are open message beads WITHOUT label "read" created
// before now-unreadMailTTL. Without this phase, mail nobody has read never
// matches the read-mail candidate query and accumulates forever regardless of
// age (gastownhall/gascity#5240). unreadMailTTL <= 0 skips the unread-mail
// phase entirely; the phase is opt-in, and when enabled unreadMailTTL is
// normally much longer than mailTTL.
//
// limit caps total closes (nudge + mail + unread mail combined). Pass 0 for no cap.
// Per-bead errors do not abort the sweep; they are returned via errors.Join so
// the caller can report them without treating the sweep as fatal.
//
// The nudge phase is sourced from the strongly-typed nudgeStore (the nudges
// class); the mail and unread-mail phases from the strongly-typed mailStore
// (the messaging class). Both wrap the same underlying work store until
// either class relocates, so behavior is unchanged today.
func sweepStaleNudgeMail(nudgeStore beads.NudgesStore, mailStore beads.MailStore, nudgeState *nudgequeue.State, now time.Time, nudgeTTL, mailTTL, unreadMailTTL time.Duration, limit int) (nudgeMailSweepResult, error) {
	var result nudgeMailSweepResult
	var beadErrs []error

	liveIDs := liveNudgeIDSet(nudgeState)
	nq := nudgequeue.NewStore(nudgeStore)

	// Phase 1: close stale nudge beads. The live flock-queue exclusion is carried
	// inside StaleShadowsBefore; the cross-phase close budget stays in this loop.
	nudgeCutoff := now.Add(-nudgeTTL)
	// nudge/mail beads are NoHistory (wisp-tier); StaleShadowsBefore reads both tiers.
	nudgeShadows, err := nq.StaleShadowsBefore(nudgeCutoff, limit, liveIDs)
	if err != nil {
		return result, fmt.Errorf("nudge-mail-sweep: listing stale nudge beads: %w", err)
	}

	for _, shadow := range nudgeShadows {
		if limit > 0 && result.NudgeClosed+result.MailClosed >= limit {
			break
		}
		if !shadow.Open {
			continue
		}
		if err := nq.SweepStale(shadow.BeadID, nudgeMailSweepNudgeCloseReason(shadow, now, nudgeTTL), now); err != nil {
			beadErrs = append(beadErrs, err)
			continue
		}
		result.NudgeClosed++
	}

	// Phase 2: close read mail beads. The candidate query + close-with-reason
	// loop live inside the messaging edge (beadmail); only the shared close
	// budget is passed in. mailBudget is the remaining share of the combined
	// limit, so a fatal listing failure early-returns (discarding accumulated
	// per-bead errors) exactly as the inline loop did.
	if mailTTL > 0 {
		mailCutoff := now.Add(-mailTTL)
		remaining := limit - result.NudgeClosed - result.MailClosed
		if limit == 0 || remaining > 0 {
			mailBudget := remaining
			if limit == 0 {
				mailBudget = 0
			}
			mailClosed, mailCloseErrs, mailListErr := beadmail.SweepReadMessagesBefore(mailStore, mailCutoff, mailBudget, nudgeMailSweepMailCloseReason)
			if mailListErr != nil {
				return result, fmt.Errorf("nudge-mail-sweep: listing read mail beads: %w", mailListErr)
			}
			result.MailClosed += mailClosed
			beadErrs = append(beadErrs, mailCloseErrs...)
		}
	}

	// Phase 3: close stale unread mail beads. Same shared-budget shape as
	// Phase 2, on the unreadMailTTL cutoff. Opt-in: unreadMailTTL <= 0 skips it.
	if unreadMailTTL > 0 {
		unreadMailCutoff := now.Add(-unreadMailTTL)
		remaining := limit - result.NudgeClosed - result.MailClosed
		if limit == 0 || remaining > 0 {
			unreadMailBudget := remaining
			if limit == 0 {
				unreadMailBudget = 0
			}
			unreadClosed, unreadCloseErrs, unreadListErr := beadmail.SweepUnreadMessagesBefore(mailStore, unreadMailCutoff, unreadMailBudget, nudgeMailSweepUnreadMailCloseReason)
			if unreadListErr != nil {
				return result, fmt.Errorf("nudge-mail-sweep: listing unread mail beads: %w", unreadListErr)
			}
			result.MailClosed += unreadClosed
			beadErrs = append(beadErrs, unreadCloseErrs...)
		}
	}

	return result, errors.Join(beadErrs...)
}

// nudgeMailSweepNudgeCloseReason builds the close_reason stamped on a stale
// nudge shadow before close. It names the gate (the live queue no longer owns
// the nudge), the shadow's age at now and the retention window it exceeded, so a
// sweep is diagnosable from the bead alone. The age reads "unknown" when the
// shadow has no creation time. Every reason clears the 20-character
// validation.on-close=error floor.
func nudgeMailSweepNudgeCloseReason(shadow nudgequeue.NudgeShadow, now time.Time, nudgeTTL time.Duration) string {
	age := "unknown"
	if !shadow.CreatedAt.IsZero() {
		age = now.Sub(shadow.CreatedAt).Round(time.Second).String()
	}
	return fmt.Sprintf("nudge gc-swept: not in the live nudge queue; age %s past the %s retention window", age, nudgeTTL)
}

// countStaleNudgeMail returns what sweepStaleNudgeMail would close without
// making any changes. Used by --dry-run to report candidate count without side
// effects. The limit parameter caps the count the same way sweepStaleNudgeMail
// caps closes; pass 0 for no cap. mailTTL <= 0 and unreadMailTTL <= 0 skip
// their phases exactly as in the sweep. The nudge phase is counted from the typed
// nudgeStore (nudges class); the mail and unread-mail phases from the typed
// mailStore (messaging class).
func countStaleNudgeMail(nudgeStore beads.NudgesStore, mailStore beads.MailStore, nudgeState *nudgequeue.State, now time.Time, nudgeTTL, mailTTL, unreadMailTTL time.Duration, limit int) (nudgeMailSweepResult, error) {
	var result nudgeMailSweepResult

	liveIDs := liveNudgeIDSet(nudgeState)
	nq := nudgequeue.NewStore(nudgeStore)

	// Dry-run twin of the sweep: same typed read, same cross-phase budget, no writes.
	nudgeCutoff := now.Add(-nudgeTTL)
	nudgeShadows, err := nq.StaleShadowsBefore(nudgeCutoff, limit, liveIDs)
	if err != nil {
		return result, fmt.Errorf("nudge-mail-sweep (dry-run): listing stale nudge beads: %w", err)
	}
	for _, shadow := range nudgeShadows {
		if limit > 0 && result.NudgeClosed+result.MailClosed >= limit {
			break
		}
		if !shadow.Open {
			continue
		}
		result.NudgeClosed++
	}

	if mailTTL > 0 {
		mailCutoff := now.Add(-mailTTL)
		remaining := limit - result.NudgeClosed - result.MailClosed
		if limit == 0 || remaining > 0 {
			mailBudget := remaining
			if limit == 0 {
				mailBudget = 0
			}
			mailCount, err := beadmail.CountReadMessagesBefore(mailStore, mailCutoff, mailBudget)
			if err != nil {
				return result, fmt.Errorf("nudge-mail-sweep (dry-run): listing read mail beads: %w", err)
			}
			result.MailClosed += mailCount
		}
	}

	if unreadMailTTL > 0 {
		unreadMailCutoff := now.Add(-unreadMailTTL)
		remaining := limit - result.NudgeClosed - result.MailClosed
		if limit == 0 || remaining > 0 {
			unreadMailBudget := remaining
			if limit == 0 {
				unreadMailBudget = 0
			}
			unreadCount, err := beadmail.CountUnreadMessagesBefore(mailStore, unreadMailCutoff, unreadMailBudget)
			if err != nil {
				return result, fmt.Errorf("nudge-mail-sweep (dry-run): listing unread mail beads: %w", err)
			}
			result.MailClosed += unreadCount
		}
	}
	return result, nil
}

// liveNudgeIDSet returns the set of nudge IDs whose shadow the stale-shadow
// sweep must leave alone: the items pending or in flight, and the retired items
// and dead letters whose shadow debt is unpaid (their payer will write the
// terminal record). Returns nil (no live IDs) when nudgeState is nil.
func liveNudgeIDSet(state *nudgequeue.State) map[string]bool {
	if state == nil {
		return nil
	}
	live := make(map[string]bool, len(state.Pending)+len(state.InFlight)+len(state.Retired))
	for _, item := range state.Pending {
		live[item.ID] = true
	}
	for _, item := range state.InFlight {
		live[item.ID] = true
	}
	for _, bucket := range [][]nudgequeue.Item{state.Dead, state.Retired} {
		for _, item := range bucket {
			if item.Shadow != nil && !item.Shadow.Paid {
				live[item.ID] = true
			}
		}
	}
	return live
}

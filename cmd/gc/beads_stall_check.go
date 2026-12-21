package main

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beadstall"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/mail"
)

// stallCheckMu serializes sweeps in one process, so overlapping sweeps over a
// store cannot both see an episode as unsent and each deliver it.
var stallCheckMu sync.Mutex

// stallCheckOptions is one sweep's inputs. A zero stalled value selects the
// default thresholds; an empty escalationTo is log-only mode and never touches
// mail.
type stallCheckOptions struct {
	store        beads.Store
	mail         mail.Provider
	now          func() time.Time
	escalationTo string
	stalled      config.StalledBeadsConfig
	log          io.Writer
}

func newBeadsStallCheckCmd(stdout, stderr io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "stall-check",
		Short: "Alarm once per continuous stall of an in_progress bead",
		Long: `Scan every in_progress bead in the city and rig stores once and alarm on
each one whose updated_at is older than its priority's threshold.

The first sweep to see a continuous stall sends one mail to [session]
escalation_to and writes one STALL-ALARM line to stdout. Later sweeps stay
quiet about that stall until the bead's updated_at changes or it leaves
in_progress; a stall whose mail failed is retried by the next sweep. With
escalation_to unset the command only writes the STALL-ALARM lines.

Thresholds come from [stalled_beads] in city.toml. The command records its
state on separate tracking beads and never changes the stalled bead or
recovers it.`,
		Example: `  gc beads stall-check`,
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := doBeadsStallCheck(stdout, stderr); err != nil {
				fmt.Fprintf(stderr, "gc beads stall-check: %v\n", err) //nolint:errcheck // best-effort stderr
				return errExit
			}
			return nil
		},
	}
}

func doBeadsStallCheck(stdout, stderr io.Writer) error {
	cityPath, err := resolveCity()
	if err != nil {
		return err
	}
	cfg, err := loadCityConfigWithoutBuiltinPackRefresh(cityPath, stderr)
	if err != nil {
		return fmt.Errorf("loading city config: %w", err)
	}
	recipient := cfg.Session.EscalationRecipient()
	var messenger mail.Provider
	if recipient != "" {
		var code int
		if messenger, code = openCityMailProvider(stderr, "gc beads stall-check"); code != 0 {
			return errors.New("opening the mail provider")
		}
	}
	stores, code := openEveryStoreAt(cityPath, stderr, "gc beads stall-check", "bead", true)
	if code != 0 {
		return errors.New("opening the bead stores")
	}
	var errs []error
	for _, view := range stores {
		if err := runBeadsStallCheck(stallCheckOptions{
			store:        view.store,
			mail:         messenger,
			now:          time.Now,
			escalationTo: recipient,
			stalled:      cfg.StalledBeads,
			log:          stdout,
		}); err != nil {
			errs = append(errs, fmt.Errorf("store %s: %w", view.path, err))
		}
	}
	return errors.Join(errs...)
}

// runBeadsStallCheck sweeps opts.store once. For each stalled in_progress bead
// it delivers at most one alarm per continuous stall: the mail first, then the
// log line, and only then is the episode recorded as sent, so a failed mail
// leaves the alarm retryable. Episodes of beads that are no longer stalled are
// cleared. A failure on one bead does not stop the sweep; the failures are
// joined.
func runBeadsStallCheck(opts stallCheckOptions) error {
	stallCheckMu.Lock()
	defer stallCheckMu.Unlock()

	limits, err := beadstall.ResolveThresholds(opts.stalled)
	if err != nil {
		return fmt.Errorf("resolving stalled-bead thresholds: %w", err)
	}
	now := opts.now()
	inProgress, err := opts.store.List(beads.ListQuery{Status: "in_progress"})
	if err != nil {
		return fmt.Errorf("listing in_progress beads: %w", err)
	}
	episodes := beadstall.NewEpisodeStore(beads.WorkStore{Store: opts.store})
	tracked, err := episodes.TrackedBeadIDs()
	if err != nil {
		return err
	}

	var errs []error
	stalled := make(map[string]bool, len(inProgress))
	for _, b := range inProgress {
		detection := beadstall.Detect(b, limits, now)
		if !detection.Stalled {
			continue
		}
		stalled[b.ID] = true
		if err := alarmStalledBead(opts, episodes, detection, now); err != nil {
			errs = append(errs, err)
		}
	}
	for _, id := range tracked {
		if stalled[id] {
			continue
		}
		if err := episodes.Clear(id); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// alarmStalledBead advances the episode of one stalled bead and delivers its
// alarm if it has not been sent.
func alarmStalledBead(opts stallCheckOptions, episodes *beadstall.EpisodeStore, d beadstall.Detection, now time.Time) error {
	var prior *beadstall.Episode
	if ep, ok, err := episodes.Load(d.BeadID); err != nil {
		return err
	} else if ok {
		prior = &ep
	}
	transition := beadstall.Advance(prior, d, now)
	if transition.Changed {
		if err := episodes.Save(transition.Episode); err != nil {
			return err
		}
	}
	if !transition.Alert {
		return nil
	}

	line := fmt.Sprintf("STALL-ALARM bead=%s priority=P%d stalled_for=%s threshold=%s", d.BeadID, d.Priority, d.Age, d.Threshold)
	if opts.escalationTo != "" {
		body := line + "\n\nThe bead is in_progress and has not been updated for that long. Check on it; this alarm is not repeated until its updated_at changes."
		if _, err := opts.mail.Send(controllerMailIdentity, opts.escalationTo, "Stalled bead "+d.BeadID, body); err != nil {
			return fmt.Errorf("mailing stalled-bead alarm for %q to %q: %w", d.BeadID, opts.escalationTo, err)
		}
	}
	_, logErr := fmt.Fprintln(opts.log, line)
	sent := transition.Episode
	sent.AlertDisposition = beadstall.AlertSent
	saveErr := episodes.Save(sent)
	if logErr != nil {
		logErr = fmt.Errorf("writing stalled-bead alarm for %q: %w", d.BeadID, logErr)
	}
	return errors.Join(logErr, saveErr)
}

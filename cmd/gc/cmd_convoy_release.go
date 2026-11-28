package main

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/dispatch"
)

// newConvoyReleaseCmd returns `gc convoy release <control-bead-id>
// (--retry|--fail)`: the operator verb that decides a retry control held open
// by [steps.retry] on_hard_fail = "hold".
func newConvoyReleaseCmd(stdout, stderr io.Writer) *cobra.Command {
	var retry bool
	var fail bool
	cmd := &cobra.Command{
		Use:   "release <control-bead-id>",
		Short: "Release a retry control held for an operator",
		Long: `Release a retry control held open by [steps.retry]
on_hard_fail = "hold" after a hard-classified attempt. --retry grants
exactly one more attempt; --fail settles the run as failed, exactly as
the hold never happened. The decision is recorded on the control and
consumed by the next control dispatch.`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			decision := beadmeta.HoldReleaseFail
			if retry {
				decision = beadmeta.HoldReleaseRetry
			}
			if err := runConvoyRelease(args[0], decision, stdout, stderr); err != nil {
				_, _ = fmt.Fprintf(stderr, "gc convoy release: %v\n", err)
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&retry, "retry", false, "Grant exactly one more attempt of the held control")
	cmd.Flags().BoolVar(&fail, "fail", false, "Settle the run as failed, as the hold never happened")
	cmd.MarkFlagsOneRequired("retry", "fail")
	cmd.MarkFlagsMutuallyExclusive("retry", "fail")
	return cmd
}

// runConvoyRelease resolves the scope owning the control bead, routes it to
// the graph-class store, and records the release decision there.
func runConvoyRelease(beadID string, decision string, stdout, stderr io.Writer) error {
	cityPath, err := resolveCity()
	if err != nil {
		return err
	}
	store, _, err := findBeadScopeAcrossStores(cityPath, beadID, stderr)
	if err != nil {
		return fmt.Errorf("loading bead %s: %w", beadID, err)
	}
	cfg, err := loadCityConfig(cityPath, stderr)
	if err != nil {
		return err
	}
	resolveRigPaths(cityPath, cfg.Rigs)
	return runConvoyReleaseForGraph(cityPath, cliGraphStore(store, cfg, cityPath), beadID, decision, stdout, stderr)
}

// runConvoyReleaseForGraph is runConvoyRelease against the graph store that
// owns the control. The release is only a stamp on the control bead, so
// nothing here spawns or closes: the poked control dispatcher consumes the
// decision.
func runConvoyReleaseForGraph(cityPath string, graph beads.GraphStore, beadID, decision string, stdout, stderr io.Writer) error {
	if err := dispatch.ReleaseHeldControl(graph, beadID, decision); err != nil {
		return err
	}
	verb := "settling the run as failed"
	if decision == beadmeta.HoldReleaseRetry {
		verb = "one more attempt"
	}
	_, _ = fmt.Fprintf(stdout, "released %s: %s (%s on the next dispatch)\n", beadID, decision, verb)
	if err := pokeControlDispatch(cityPath); err != nil && !noteWorkerSitePoke(stderr, "gc convoy release", err) {
		_, _ = fmt.Fprintf(stderr, "warning: gc convoy release: control dispatch not poked: %v\n", err)
	}
	return nil
}

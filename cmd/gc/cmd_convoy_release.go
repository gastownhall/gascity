package main

import (
	"fmt"
	"io"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/dispatch"
	"github.com/spf13/cobra"
)

// convoyReleasePoke is the test seam for the control-dispatch poke a recorded
// release issues. Production always uses pokeControlDispatch.
var convoyReleasePoke = pokeControlDispatch

func newConvoyReleaseCmd(stdout, stderr io.Writer) *cobra.Command {
	var retry, fail bool
	cmd := &cobra.Command{
		Use:   "release <control-bead-id> (--retry | --fail)",
		Short: "Release a retry control held after a hard failure",
		Long: `Release a retry control held after a hard failure.

A retry step with on_hard_fail = "hold" keeps its control open when an
attempt fails hard, so the run stays live instead of settling failed.
After fixing the cause, record the decision: --retry grants one more
attempt, --fail closes the control as a hard failure and lets the run
settle. The control dispatcher carries the decision out on its next pass.
The command prints the held attempt it recorded the decision for.
A held attempt takes one decision: once a release of it is recorded, a
second is refused. On a bead store without conditional writes
([beads] conditional_writes = "off", an exec store, or a bd without
--if-revision), two releases issued at the same moment can both report
success, and only one of them is carried out.`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			decision := beadmeta.HoldReleaseFail
			if retry {
				decision = beadmeta.HoldReleaseRetry
			}
			return exitForCode(cmdConvoyRelease(args[0], decision, stdout, stderr))
		},
	}
	cmd.Flags().BoolVar(&retry, "retry", false, "Spawn one more attempt of the held step")
	cmd.Flags().BoolVar(&fail, "fail", false, "Close the held control as a hard failure")
	cmd.MarkFlagsOneRequired("retry", "fail")
	cmd.MarkFlagsMutuallyExclusive("retry", "fail")
	return cmd
}

// cmdConvoyRelease resolves the control bead's scope across the city's stores
// and records the operator's release decision on it in that scope's graph
// store.
func cmdConvoyRelease(beadID, decision string, stdout, stderr io.Writer) int {
	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy release: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	store, _, err := findBeadScopeAcrossStores(cityPath, beadID, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy release: loading bead %s: %v\n", beadID, err) //nolint:errcheck // best-effort stderr
		return 1
	}
	cfg, err := loadCityConfig(cityPath, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy release: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := releaseHeldControlInGraph(cityPath, cliGraphStore(store, cfg, cityPath), beadID, decision, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "gc convoy release: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return 0
}

// releaseHeldControlInGraph records decision on the held control beadID,
// prints the held attempt it was recorded for, then pokes the control
// dispatcher to carry it out. A refused release writes nothing, prints
// nothing to stdout and issues no poke. A failed poke leaves the recorded
// release for the dispatcher's next pass and is reported as a warning.
func releaseHeldControlInGraph(cityPath string, graph beads.GraphStore, beadID, decision string, stdout, stderr io.Writer) error {
	attempt, err := dispatch.ReleaseHeldControl(graph, beadID, decision)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Released %s attempt %d: %s\n", beadID, attempt, decision) //nolint:errcheck // best-effort stdout
	if err := convoyReleasePoke(cityPath); err != nil && !noteWorkerSitePoke(stderr, "gc convoy release", err) {
		fmt.Fprintf(stderr, "gc convoy release: warning: control dispatcher not poked (%v); the release applies on its next pass\n", err) //nolint:errcheck // best-effort stderr
	}
	return nil
}

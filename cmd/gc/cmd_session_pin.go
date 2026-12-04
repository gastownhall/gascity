package main

import (
	"fmt"
	"io"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/spf13/cobra"
)

func newSessionPinCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "pin <session-id-or-alias>",
		Short: "Keep a session awake",
		Long: `Keep a session awake by setting its durable pin override.

Pinning does not clear suspend holds or other hard blockers. If the target is
a configured named session that has not been materialized yet, pin creates its
canonical bead so the reconciler can start it when unblocked.

A pinned configured named session is never restarted for config drift: it
keeps running its old config. While the session is detached, the reconciler
signals the hold once with a session.config_drift_deferred event, escalated
once more if it outlives [daemon] drift_deferral_escalate_after; while a
terminal is attached, the attachment holds the drift and nothing is signaled.
Apply the change with gc session reset, gc runtime request-restart from the
session (or gc handoff, in mode "always"), or gc session unpin.`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdSessionPin(args, stdout, stderr, jsonOutput) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeSessionIDs,
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSONL")
	return cmd
}

func newSessionUnpinCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "unpin <session-id-or-alias>",
		Short: "Remove a session awake pin",
		Long: `Remove only the durable pin override from a session.

Unpinning does not force an immediate stop. The reconciler will apply the
normal wake/sleep rules on its next pass.`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdSessionUnpin(args, stdout, stderr, jsonOutput) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeSessionIDs,
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSONL")
	return cmd
}

func cmdSessionPin(args []string, stdout, stderr io.Writer, jsonOutput ...bool) int {
	return cmdSessionSetPin(args, true, stdout, stderr, jsonOutput...)
}

func cmdSessionUnpin(args []string, stdout, stderr io.Writer, jsonOutput ...bool) int {
	return cmdSessionSetPin(args, false, stdout, stderr, jsonOutput...)
}

func cmdSessionSetPin(args []string, pinned bool, stdout, stderr io.Writer, jsonOutput ...bool) int {
	asJSON := sessionJSONRequested(jsonOutput)
	action := "unpin"
	if pinned {
		action = "pin"
	}
	store, code := openCityStore(stderr, "gc session "+action)
	if store == nil {
		return code
	}

	cityPath, cityErr := resolveCity()
	var cfg *config.City
	if cityErr == nil {
		cfg, _ = loadCityConfig(cityPath, stderr)
	}
	sessStore := cliSessionStore(store, cfg, cityPath)

	var (
		id                 string
		err                error
		materializedForPin bool
	)
	if pinned {
		id, err = resolveSessionIDWithConfig(cityPath, cfg, sessStore, args[0])
		if err != nil {
			id, err = resolveSessionIDMaterializingNamedWithMetadata(cityPath, cfg, sessStore, args[0], map[string]string{
				"pin_awake":                 "true",
				"pending_create_claim":      "",
				"pending_create_started_at": "",
			})
			materializedForPin = err == nil
		}
	} else {
		id, err = resolveSessionIDWithConfig(cityPath, cfg, sessStore, args[0])
	}
	if err != nil {
		fmt.Fprintf(stderr, "gc session %s: %v\n", action, err) //nolint:errcheck
		return 1
	}

	b, err := sessStore.Get(id)
	if err != nil {
		fmt.Fprintf(stderr, "gc session %s: %v\n", action, err) //nolint:errcheck
		return 1
	}
	if !session.IsSessionBeadOrRepairable(b) {
		fmt.Fprintf(stderr, "gc session %s: %s is not a session\n", action, id) //nolint:errcheck
		return 1
	}
	session.RepairEmptyType(beads.SessionStore{Store: sessStore}, &b)
	if b.Status == "closed" {
		fmt.Fprintf(stderr, "gc session %s: session %s is closed\n", action, id) //nolint:errcheck
		return 1
	}
	if pinned && !materializedForPin && cfg != nil {
		// Pool demand alone starts and keeps a demand-only singleton's session;
		// the reconciler never reads pin_awake for it, so refuse instead of
		// reporting a pin that does nothing (#6858).
		info, err := sessionFrontDoor(sessStore).Get(id)
		if err != nil {
			fmt.Fprintf(stderr, "gc session %s: %v\n", action, err) //nolint:errcheck
			return 1
		}
		if agent := sessionWakeResolveAgentInfo(info, cfg); demandOnlySingletonSessionInfo(info, agent, cfg) {
			fmt.Fprintf(stderr, "gc session %s: cannot pin session %s: %s\n", action, id, session.DemandOnlySingletonExplanation(agent.QualifiedName())) //nolint:errcheck
			return 1
		}
	}

	if !materializedForPin {
		if err := sessionFrontDoor(sessStore).SetPinAwake(id, pinned); err != nil {
			fmt.Fprintf(stderr, "gc session %s: updating metadata: %v\n", action, err) //nolint:errcheck
			return 1
		}
	}
	pokeSessionPinController(cityErr, cityPath, sessionInfoFromBead(b), "gc session "+action, materializedForPin, stderr)

	if asJSON {
		if err := writeSessionActionJSON(stdout, sessionActionResult{
			Action:            action,
			SessionID:         id,
			Pinned:            &pinned,
			MaterializedNamed: materializedForPin,
		}); err != nil {
			fmt.Fprintf(stderr, "gc session %s: %v\n", action, err) //nolint:errcheck
			return 1
		}
		return 0
	}
	if pinned {
		fmt.Fprintf(stdout, "Session %s pinned awake.\n", id) //nolint:errcheck
	} else {
		fmt.Fprintf(stdout, "Session %s unpinned.\n", id) //nolint:errcheck
	}
	return 0
}

// pokeSessionPinController asks the controller that owns cityPath's session
// starts (sessionStartOwnedByReconciler) to reconcile row after its pin
// changed. A failed poke is silent for a row that already existed, since the
// pin is recorded and the next reconcile reads it; on a worker site, where no
// poke finds a controller, it prints the noteWorkerSitePoke notice. A row the
// pin created gets noteDeferredSessionStart's report instead: only a
// controller starts it.
func pokeSessionPinController(cityErr error, cityPath string, row session.Info, command string, created bool, stderr io.Writer) {
	if cityErr != nil {
		return
	}
	owned, err := sessionStartOwnedByReconciler(cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "%s: warning: %v\n", command, err) //nolint:errcheck
		return
	}
	if !owned {
		return
	}
	pokeErr := enqueueController(cityPath, reconcilekey.Session(row.ID))
	if created {
		noteDeferredSessionStart(stderr, command, row, pokeErr)
		return
	}
	noteWorkerSitePoke(stderr, command, pokeErr)
}

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/opjournal"
	"github.com/gastownhall/gascity/internal/opjournal/legacyop"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/lanesubmit"
	"github.com/gastownhall/gascity/internal/shellquote"
	"github.com/gastownhall/gascity/internal/telemetry"
	workdirutil "github.com/gastownhall/gascity/internal/workdir"
	"github.com/gastownhall/gascity/internal/worker"
	"github.com/spf13/cobra"
)

func newSessionCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "session",
		Short: "Manage interactive chat sessions",
		Long: `Create, resume, suspend, and close persistent conversations with agents.

Sessions are conversations backed by agent templates. They can be
suspended to free resources and resumed later with full conversation
continuity.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				fmt.Fprintln(stderr, "gc session: missing subcommand (new, list, attach, submit, suspend, pin, unpin, reset, close, rename, prune, peek, kill, nudge, logs, wake, wait)") //nolint:errcheck // best-effort stderr
			} else {
				fmt.Fprintf(stderr, "gc session: unknown subcommand %q\n", args[0]) //nolint:errcheck // best-effort stderr
			}
			return errExit
		},
	}
	cmd.AddCommand(
		newSessionNewCmd(stdout, stderr),
		newSessionListCmd(stdout, stderr),
		newSessionAttachCmd(stdout, stderr),
		newSessionSubmitCmd(stdout, stderr),
		newSessionSuspendCmd(stdout, stderr),
		newSessionPinCmd(stdout, stderr),
		newSessionUnpinCmd(stdout, stderr),
		newSessionResetCmd(stdout, stderr),
		newSessionCloseCmd(stdout, stderr),
		newSessionRenameCmd(stdout, stderr),
		newSessionPruneCmd(stdout, stderr),
		newSessionPeekCmd(stdout, stderr),
		newSessionKillCmd(stdout, stderr),
		newSessionNudgeCmd(stdout, stderr),
		newSessionLogsCmd(stdout, stderr),
		newSessionWakeCmd(stdout, stderr),
		newSessionWaitCmd(stdout, stderr),
	)
	return cmd
}

func newSessionSubmitCmd(stdout, stderr io.Writer) *cobra.Command {
	var intent, key string
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "submit <id-or-alias> <message...>",
		Short: "Submit a message with semantic delivery intent",
		Long: `Submit a user message to a session without choosing provider transport details.

The runtime decides whether to wake, inject immediately, or queue the message
according to the selected semantic intent.

When the conversation lane delivers messages (message listed in [ops]
authoritative), default already waits for the session's boundary, after the
running turn, which is what follow_up asks for, so the lane records follow_up
as the default request. interrupt_now interrupts the running turn and then
delivers the message.`,
		Example: `  gc session submit mayor "status update"
  gc session submit mayor "after this run, handle docs" --intent follow_up
  gc session submit mayor "stop and do this instead" --intent interrupt_now`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			parsedIntent, err := parseSessionSubmitIntent(intent)
			if err != nil {
				fmt.Fprintf(stderr, "gc session submit: %v\n", err) //nolint:errcheck // best-effort stderr
				return errExit
			}
			if cmdSessionSubmit(args, parsedIntent, key, jsonOutput, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeSessionIDs,
	}
	cmd.Flags().StringVar(&intent, "intent", string(session.SubmitIntentDefault), "submit intent: default, follow_up, or interrupt_now")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "JSON output")
	cmd.Flags().StringVar(&key, "key", "", sessionSubmitKeyUsage)
	return cmd
}

// sessionSubmitKeyUsage is gc session submit's --key help: under lane
// authority the key is recorded whatever the content gate says.
const sessionSubmitKeyUsage = "idempotency key: while the op journal records this command (its [ops] content gate is auto or require, or [ops] authoritative lists message), rerunning with the same key reports the first run's outcome instead of sending again; ignored otherwise (default: a new key each run)"

// newSessionNewCmd creates the "gc session new <template>" command.
func newSessionNewCmd(stdout, stderr io.Writer) *cobra.Command {
	var title string
	var alias string
	var titleHint string
	var noAttach bool
	var jsonOutput bool
	var waitTimeout time.Duration
	cmd := &cobra.Command{
		Use:   "new <template>",
		Short: "Create a new chat session from an agent template",
		Long: `Create a new persistent conversation from an agent template defined
in the loaded city configuration. By default, attaches the terminal
after creation.

When --title-hint is provided without --title, the session title is
auto-generated from the hint text: a short version is set immediately
and refined by the title model in the background.

If the template config sets tmux_alias, it controls the runtime tmux
session_name. --alias still sets the public command and mail alias.

In a worker site, a city whose controller is running, or a city
registered with the supervisor, the reconciler starts the session. That
holds while the supervisor is stopped: the session starts once the
supervisor runs again, provided that is within 10 minutes. The
reconciler rolls back a session no controller has started 10 minutes
after its creation; run gc session new again then. Only a city that is
none of these starts the session directly in this process.`,
		Example: `  gc session new helper
  gc session new helper --alias sky
  gc session new helper --title "debugging auth"
  gc session new helper --title-hint "fix the login redirect loop"
  gc session new helper --no-attach`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdSessionNew(args, alias, title, titleHint, noAttach, jsonOutput, waitTimeout, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&alias, "alias", "", "human-friendly session identifier for commands and mail")
	cmd.Flags().StringVar(&title, "title", "", "human-readable session title")
	cmd.Flags().StringVar(&titleHint, "title-hint", "", "text to auto-generate a session title from")
	cmd.Flags().BoolVar(&noAttach, "no-attach", false, "create session without attaching")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "JSON output")
	cmd.Flags().DurationVar(&waitTimeout, "wait-timeout", defaultSessionNewWaitTimeout, "max time to wait for the reconciler to start the session before attaching")
	return cmd
}

// defaultSessionNewWaitTimeout bounds how long "gc session new" waits for the
// reconciler to start the session before attaching. The session is created
// asynchronously, so this only bounds the attach step; a fresh-wake session on
// a busy controller can take longer than the previous 30s. Override per
// invocation with --wait-timeout.
const defaultSessionNewWaitTimeout = 120 * time.Second

// cmdSessionNew is the CLI entry point for "gc session new".
//
// In a worker site, a city whose controller answers, or a city registered
// with the supervisor (running or not), it creates a session bead and pokes
// the controller; the reconciler starts the session. Only an unregistered
// city with no live controller starts the session in this process.
func cmdSessionNew(args []string, alias, title, titleHint string, noAttach, jsonOutput bool, waitTimeout time.Duration, stdout, stderr io.Writer) int {
	if waitTimeout <= 0 {
		waitTimeout = defaultSessionNewWaitTimeout
	}
	templateName := args[0]
	if jsonOutput && !noAttach {
		fmt.Fprintln(stderr, "gc session new: --json requires --no-attach because attaching is interactive") //nolint:errcheck // best-effort stderr
		return 1
	}

	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	cfg, err := loadCityConfig(cityPath, configWarnWriter(jsonOutput, stderr))
	if err != nil {
		fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Find the template agent. Session creation targets configured templates,
	// not concrete pool member names like worker-2.
	found, ok := resolveSessionTemplate(cfg, templateName, currentRigContext(cfg))
	if !ok {
		fmt.Fprintln(stderr, agentNotFoundMsg("gc session new", templateName, cfg)) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Resolve the provider.
	resolved, err := config.ResolveProvider(&found, &cfg.Workspace, cfg.Providers, exec.LookPath)
	if err != nil {
		fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	sessionTransport := config.ResolveSessionCreateTransport(found.Session, resolved)
	requestedAlias, err := session.ValidateAlias(alias)
	if err != nil {
		fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	alias = requestedAlias
	if alias != "" && found.SupportsMultipleSessions() {
		alias = workdirutil.SessionQualifiedName(cityPath, found, cfg.Rigs, requestedAlias, "")
	}
	cityName := loadedCityName(cfg, cityPath)
	explicitName, err := sessionExplicitNameForNewSession(cityPath, cityName, cfg.Rigs, &found, alias)
	if err != nil {
		fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Open the bead store.
	store, code := openCityStore(stderr, "gc session new")
	if store == nil {
		return code
	}
	// Every store consumer in this root is session-class (alias/session-name
	// availability checks, the session worker handle, the auto-title front door,
	// and the start-wait front door), so route the whole flow through the session
	// coordination-class store for relocation-safety.
	sessStore := cliSessionStore(store, cfg, cityPath)
	sessions := beads.SessionStore{Store: sessStore}

	sp, err := newSessionProvider()
	if err != nil {
		fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := validateSessionTransportAt(cityPath, resolved, sessionTransport, sp); err != nil {
		fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Build the work directory.
	sessionQualifiedName := workdirutil.SessionQualifiedName(cityPath, found, cfg.Rigs, requestedAlias, explicitName)
	workDir, err := resolveWorkDirForQualifiedName(
		cityPath,
		cfg,
		&found,
		sessionQualifiedName,
	)
	if err != nil {
		fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Store the canonical qualified name so the reconciler can match it
	// via findAgentByTemplate (which resolves canonical, V1 dir+name, and
	// legacy bound identities).
	canonicalTemplate := found.QualifiedName()
	configuredOwner := sessionNewAliasOwner(cfg, &found)

	// Fix B: when the template is a configured named session and the user
	// supplied no explicit alias, materialize it under the canonical configured
	// identity so session_name, mail routing, and tmux display all agree.
	if configuredOwner != "" && requestedAlias == "" {
		alias = configuredOwner
		explicitName = config.NamedSessionRuntimeName(cityName, cfg.Workspace, configuredOwner)
	}

	reservationIDs := []string{alias, explicitName}
	reserveConcreteIdentity := found.SupportsMultipleSessions() && strings.TrimSpace(sessionQualifiedName) != ""
	if reserveConcreteIdentity {
		reservationIDs = append(reservationIDs, sessionQualifiedName)
	}

	// Resolve the workspace default provider for title generation. This
	// mirrors api.Server.resolveTitleProvider: use an empty Agent so we
	// get workspace-level title model settings, not the agent's own provider.
	titleProvider, err := config.ResolveProvider(&config.Agent{}, &cfg.Workspace, cfg.Providers, exec.LookPath)
	if err != nil {
		titleProvider = nil
	}
	sessionCommand, err := resolvedSessionCommand(cityPath, resolved, nil, sessionTransport)
	if err != nil {
		fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// A controller owns the start of a session in a worker site, in a city
	// whose controller answers, and in a city registered with the supervisor
	// even while the supervisor is down: create the bead only and let the
	// reconciler start the session. A reachable supervisor socket alone does
	// not make an unregistered ad-hoc city owned; only such a city, with no
	// controller, starts the session in this process.
	owned, err := sessionStartOwnedByReconciler(cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if owned {
		pokeErr := pokeController(cityPath)
		// A controller will reconcile — create bead only, let it start the session.
		kindMeta := map[string]string{
			"agent_name":     sessionQualifiedName,
			"session_origin": sessionOriginForConfiguredNamed(configuredOwner, requestedAlias),
		}
		if configuredOwner != "" && requestedAlias == "" {
			kindMeta[session.NamedSessionMetadataKey] = "true"
			kindMeta[session.NamedSessionIdentityMetadata] = configuredOwner
		}
		if family := resolvedProviderFamilyMetadata(resolved); family != "" {
			kindMeta["provider_kind"] = family
		}
		if resolved.BuiltinAncestor != "" && resolved.BuiltinAncestor != resolved.Name {
			kindMeta["builtin_ancestor"] = resolved.BuiltinAncestor
		}
		kindMeta, err = newSessionStoredMCPMetadata(
			cityPath,
			cfg,
			alias,
			canonicalTemplate,
			resolved.Name,
			workDir,
			sessionTransport,
			kindMeta,
		)
		if err != nil {
			fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		handle, err := newWorkerSessionHandleForResolvedRuntimeWithConfig(
			cityPath,
			sessStore,
			sp,
			cfg,
			alias,
			explicitName,
			canonicalTemplate,
			title,
			sessionCommand,
			found.Provider,
			workDir,
			sessionTransport,
			resolved,
			kindMeta,
		)
		if err != nil {
			fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		var info session.Info
		err = session.WithCitySessionIdentifierLocks(cityPath, reservationIDs, func() error {
			if err := session.EnsureAliasAvailableWithConfigForOwner(sessions, cfg, alias, "", configuredOwner); err != nil {
				return err
			}
			if reserveConcreteIdentity && sessionQualifiedName != alias {
				if err := session.EnsureAliasAvailableWithConfigForOwner(sessions, cfg, sessionQualifiedName, "", configuredOwner); err != nil {
					return err
				}
			}
			if err := session.EnsureSessionNameAvailableWithConfigForOwner(sessions, cfg, explicitName, "", configuredOwner); err != nil {
				return err
			}
			var createErr error
			info, createErr = handle.Create(context.Background(), worker.CreateModeDeferred)
			return createErr
		})
		if err != nil {
			fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}

		titleDone := maybeAutoTitle(sessionFrontDoor(sessStore), info.ID, title, titleHint, titleProvider, info.WorkDir, stderr)
		defer func() { <-titleDone }() // ensure title goroutine completes on all exit paths

		// Enqueue the new session to trigger an immediate reconcile. A
		// worker site has no controller to enqueue to; say so instead.
		reached := noteDeferredSessionStart(stderr, "gc session new", info, enqueueDeferredSessionStart(cityPath, info.ID, pokeErr))

		if jsonOutput {
			if err := writeSessionNewJSON(stdout, stderr, sessionNewJSON{
				SchemaVersion: "1",
				OK:            true,
				SessionID:     info.ID,
				SessionName:   info.SessionName,
				Alias:         info.Alias,
				Template:      canonicalTemplate,
				Transport:     sessionTransport,
				WorkDir:       info.WorkDir,
				DeferredStart: true,
				Attached:      false,
			}); err != nil {
				return 1
			}
		} else {
			fmt.Fprintf(stdout, "Session %s created from template %q (reconciler will start it).\n", info.ID, canonicalTemplate) //nolint:errcheck // best-effort stdout
		}

		if !shouldAttachNewSession(noAttach, sessionTransport) {
			if sessionTransport == config.SessionTransportACP && !noAttach && !jsonOutput {
				fmt.Fprintln(stdout, "Session uses ACP transport; not attaching.") //nolint:errcheck // best-effort stdout
			}
			return 0
		}
		// A worker site's sessions run where its remote controller runs,
		// so this box has nothing to wait for or attach to.
		if onWorkerSite(cityPath) {
			if !jsonOutput {
				fmt.Fprintln(stdout, "Worker site: the remote controller runs this session; not attaching.") //nolint:errcheck // best-effort stdout
			}
			return 0
		}
		// Neither poke reached a controller. One that still answers ping
		// starts the session at its next reconcile, so wait for it as
		// usual; with none, nothing starts it before the wait times out:
		// say how to start and attach instead.
		if !reached && controllerAlive(cityPath) == 0 {
			noteNotAttachingUntilSupervisor(stdout, info)
			return 0
		}

		// Wait for the reconciler to start the session before attaching.
		fmt.Fprintln(stdout, "Waiting for session to start...") //nolint:errcheck // best-effort stdout
		if waitErr := waitForSession(sp, info.SessionName, waitTimeout, sessionFrontDoor(sessStore), info.ID, stderr); waitErr != nil {
			fmt.Fprintf(stderr, "gc session new: %v\n", waitErr) //nolint:errcheck // best-effort stderr
			return 1
		}
		fmt.Fprintln(stdout, "Attaching...") //nolint:errcheck // best-effort stdout
		if err := handle.Attach(context.Background(), sessionActor(session.ActorOperator, cityPath)); err != nil {
			fmt.Fprintf(stderr, "gc session new: attaching: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		return 0
	}

	// An unregistered city with no controller: start the session here.
	kindMeta := map[string]string{
		"agent_name":     sessionQualifiedName,
		"session_origin": sessionOriginForConfiguredNamed(configuredOwner, requestedAlias),
	}
	if configuredOwner != "" && requestedAlias == "" {
		kindMeta[session.NamedSessionMetadataKey] = "true"
		kindMeta[session.NamedSessionIdentityMetadata] = configuredOwner
	}
	if family := resolvedProviderFamilyMetadata(resolved); family != "" {
		kindMeta["provider_kind"] = family
	}
	if resolved.BuiltinAncestor != "" && resolved.BuiltinAncestor != resolved.Name {
		kindMeta["builtin_ancestor"] = resolved.BuiltinAncestor
	}
	kindMeta, err = newSessionStoredMCPMetadata(
		cityPath,
		cfg,
		alias,
		canonicalTemplate,
		resolved.Name,
		workDir,
		sessionTransport,
		kindMeta,
	)
	if err != nil {
		fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	handle, err := newWorkerSessionHandleForResolvedRuntimeWithConfig(
		cityPath,
		sessStore,
		sp,
		cfg,
		alias,
		explicitName,
		canonicalTemplate,
		title,
		sessionCommand,
		found.Provider,
		workDir,
		sessionTransport,
		resolved,
		kindMeta,
	)
	if err != nil {
		fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	var info session.Info
	err = session.WithCitySessionIdentifierLocks(cityPath, reservationIDs, func() error {
		if err := session.EnsureAliasAvailableWithConfigForOwner(sessions, cfg, alias, "", configuredOwner); err != nil {
			return err
		}
		if reserveConcreteIdentity && sessionQualifiedName != alias {
			if err := session.EnsureAliasAvailableWithConfigForOwner(sessions, cfg, sessionQualifiedName, "", configuredOwner); err != nil {
				return err
			}
		}
		if err := session.EnsureSessionNameAvailableWithConfigForOwner(sessions, cfg, explicitName, "", configuredOwner); err != nil {
			return err
		}
		var createErr error
		info, createErr = handle.Create(context.Background(), worker.CreateModeStarted)
		return createErr
	})
	if err != nil {
		fmt.Fprintf(stderr, "gc session new: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	titleDone := maybeAutoTitle(sessionFrontDoor(sessStore), info.ID, title, titleHint, titleProvider, info.WorkDir, stderr)
	defer func() { <-titleDone }() // ensure title goroutine completes on all exit paths

	if jsonOutput {
		if err := writeSessionNewJSON(stdout, stderr, sessionNewJSON{
			SchemaVersion: "1",
			OK:            true,
			SessionID:     info.ID,
			SessionName:   info.SessionName,
			Alias:         info.Alias,
			Template:      canonicalTemplate,
			Transport:     sessionTransport,
			WorkDir:       info.WorkDir,
			DeferredStart: false,
			Attached:      false,
		}); err != nil {
			return 1
		}
	} else {
		fmt.Fprintf(stdout, "Session %s created from template %q.\n", info.ID, canonicalTemplate) //nolint:errcheck // best-effort stdout
	}

	if !shouldAttachNewSession(noAttach, sessionTransport) {
		if sessionTransport == config.SessionTransportACP && !noAttach && !jsonOutput {
			fmt.Fprintln(stdout, "Session uses ACP transport; not attaching.") //nolint:errcheck // best-effort stdout
		}
		return 0
	}

	fmt.Fprintln(stdout, "Attaching...") //nolint:errcheck // best-effort stdout
	if err := handle.Attach(context.Background(), sessionActor(session.ActorOperator, cityPath)); err != nil {
		fmt.Fprintf(stderr, "gc session new: attaching: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return 0
}

func newSessionStoredMCPMetadata(
	cityPath string,
	cfg *config.City,
	alias, template, provider, workDir, transport string,
	metadata map[string]string,
) (map[string]string, error) {
	if strings.TrimSpace(transport) != config.SessionTransportACP {
		return metadata, nil
	}
	mcpServers, err := resolvedRuntimeMCPServersWithConfig(
		cityPath,
		cfg,
		alias,
		template,
		provider,
		workDir,
		transport,
		metadata,
	)
	if err != nil {
		return nil, err
	}
	return session.WithStoredMCPMetadata(
		metadata,
		firstNonEmptyGCString(metadata[session.MCPIdentityMetadataKey], metadata["agent_name"]),
		mcpServers,
	)
}

// maybeAutoTitle runs the auto-title flow for a newly created session.
// The provider should already be resolved by the caller. It returns a
// channel that is closed when background title generation completes.
// Short-lived CLI paths (e.g. --no-attach) should block on it before
// exiting to ensure the model-refined title is persisted.
func maybeAutoTitle(sessFront *session.Store, beadID, userTitle, titleHint string, provider *config.ResolvedProvider, workDir string, stderr io.Writer) <-chan struct{} {
	return api.MaybeGenerateTitleAsync(sessFront.Store(), beadID, userTitle, titleHint, provider, workDir, func(format string, args ...any) {
		fmt.Fprintf(stderr, "session %s: "+format+"\n", append([]any{beadID}, args...)...) //nolint:errcheck // best-effort stderr
	})
}

type acpRouteRegistrar interface {
	RouteACP(name string)
}

// validateSessionTransportAt validates a create's transport for the city at
// cityPath. On a worker site the remote controller's runtime starts the
// session and the box's guard routes no transport, so only the
// configuration is checked there.
func validateSessionTransportAt(cityPath string, resolved *config.ResolvedProvider, transport string, sp runtime.Provider) error {
	if onWorkerSite(cityPath) {
		return validateResolvedSessionTransportConfig(resolved, transport)
	}
	return validateResolvedSessionTransport(resolved, transport, sp)
}

func validateResolvedSessionTransport(resolved *config.ResolvedProvider, transport string, sp runtime.Provider) error {
	if err := validateResolvedSessionTransportConfig(resolved, transport); err != nil {
		return err
	}
	switch transport = strings.TrimSpace(transport); transport {
	case config.SessionTransportTmux:
		if !sessionProviderSupportsTmux(sp) {
			return fmt.Errorf("provider %q requires tmux transport but the session provider cannot route tmux sessions", sessionTransportProviderName(resolved, transport))
		}
	case config.SessionTransportACP:
		if !sessionProviderSupportsACP(sp) {
			return fmt.Errorf("provider %q requires ACP transport but the session provider cannot route ACP sessions", sessionTransportProviderName(resolved, transport))
		}
	}
	return nil
}

// validateResolvedSessionTransportConfig checks a transport against the
// configuration alone: the transport is known, and an ACP transport's
// provider supports ACP.
func validateResolvedSessionTransportConfig(resolved *config.ResolvedProvider, transport string) error {
	switch transport = strings.TrimSpace(transport); transport {
	case "", config.SessionTransportTmux:
		return nil
	case config.SessionTransportACP:
		if resolved != nil && !resolved.SupportsACP {
			return fmt.Errorf("provider %q does not support ACP transport", sessionTransportProviderName(resolved, transport))
		}
		return nil
	default:
		return fmt.Errorf("unknown session transport %q", transport)
	}
}

func sessionTransportProviderName(resolved *config.ResolvedProvider, transport string) string {
	if resolved != nil && resolved.Name != "" {
		return resolved.Name
	}
	return transport
}

func sessionProviderSupportsACP(sp runtime.Provider) bool {
	if sp == nil {
		return false
	}
	if provider, ok := sp.(runtime.TransportCapabilityProvider); ok {
		return provider.SupportsTransport(config.SessionTransportACP)
	}
	if _, ok := sp.(acpRouteRegistrar); ok {
		return true
	}
	return false
}

func sessionProviderSupportsTmux(sp runtime.Provider) bool {
	if provider, ok := sp.(runtime.TransportCapabilityProvider); ok {
		return provider.SupportsTransport(config.SessionTransportTmux)
	}
	return true
}

func resolvedSessionCommand(cityPath string, resolved *config.ResolvedProvider, optionOverrides map[string]string, transport string) (string, error) {
	if resolved == nil {
		return "", fmt.Errorf("resolved provider is nil")
	}
	launchCommand, err := config.BuildProviderLaunchCommand(cityPath, resolved, optionOverrides, transport)
	if err != nil {
		return "", fmt.Errorf("resolving provider launch command: %w", err)
	}
	return launchCommand.Command, nil
}

func resolveSessionTemplate(cfg *config.City, input, currentRigDir string) (config.Agent, bool) {
	input = normalizeNamedSessionTarget(input)
	if strings.HasPrefix(input, templateTargetPrefix) {
		input = normalizeNamedSessionTarget(strings.TrimPrefix(input, templateTargetPrefix))
	}
	if cfg == nil || input == "" {
		return config.Agent{}, false
	}
	if currentRigDir != "" && !strings.Contains(input, "/") && strings.Contains(input, ".") {
		for _, a := range cfg.Agents {
			if a.QualifiedName() == currentRigDir+"/"+input {
				return a, true
			}
		}
	}

	// Inputs that include a rig separator ("/") or a binding prefix (".")
	// must match a qualified name exactly after any current-rig lookup.
	if strings.ContainsAny(input, "/.") {
		for _, a := range cfg.Agents {
			if a.QualifiedName() == input {
				return a, true
			}
		}
		return config.Agent{}, false
	}

	var matches []config.Agent
	for _, a := range cfg.Agents {
		if a.Name != input {
			continue
		}
		if a.Dir == "" || (currentRigDir != "" && a.Dir == currentRigDir) {
			matches = append(matches, a)
		}
	}
	if len(matches) == 1 {
		for _, a := range cfg.Agents {
			if a.QualifiedName() == matches[0].QualifiedName() {
				return a, true
			}
		}
	}
	return config.Agent{}, false
}

// sessionOriginForConfiguredNamed returns "named" when the session is being
// created for a configured named-session identity without a user-supplied
// alias, and "manual" otherwise.
func sessionOriginForConfiguredNamed(configuredOwner, requestedAlias string) string {
	if configuredOwner != "" && requestedAlias == "" {
		return "named"
	}
	return "manual"
}

func sessionNewAliasOwner(cfg *config.City, agent *config.Agent) string {
	if cfg == nil || agent == nil {
		return ""
	}
	for i := range cfg.NamedSessions {
		named := &cfg.NamedSessions[i]
		if named.TemplateQualifiedName() == agent.QualifiedName() && named.IdentityName() == agent.Name {
			return named.QualifiedName()
		}
	}
	return ""
}

// sessionWaitTimeoutError is waitForSession's error for a session whose
// runtime did not run within the timeout.
type sessionWaitTimeoutError struct {
	sessionName, beadID string
	timeout             time.Duration
}

func (e *sessionWaitTimeoutError) Error() string {
	return fmt.Sprintf("session %q did not start within %s (bead %s may be stuck in creating state — check controller logs)", e.sessionName, e.timeout, e.beadID)
}

// waitForSession polls the provider until the session is running or timeout,
// which is a *sessionWaitTimeoutError. If a bead store is provided, it checks
// for early failure (bead transitioned to "closed" state) and logs progress
// every 5 seconds.
func waitForSession(sp runtime.Provider, sessionName string, timeout time.Duration, sessFront *session.Store, beadID string, stderr io.Writer) error {
	deadline := time.Now().Add(timeout)
	lastProgress := time.Now()
	for time.Now().Before(deadline) {
		if sp.IsRunning(sessionName) {
			return nil
		}
		// Check for early failure: bead closed or stuck in creating.
		if sessFront != nil && beadID != "" {
			if b, err := sessFront.Store().Get(beadID); err == nil {
				if b.Status == "closed" {
					return fmt.Errorf("session %q failed to start (bead %s closed)", sessionName, beadID)
				}
			}
		}
		// Log progress every 5 seconds.
		if time.Since(lastProgress) >= 5*time.Second {
			fmt.Fprintf(stderr, "  still waiting for session %q...\n", sessionName) //nolint:errcheck
			lastProgress = time.Now()
		}
		time.Sleep(500 * time.Millisecond)
	}
	return &sessionWaitTimeoutError{sessionName: sessionName, beadID: beadID, timeout: timeout}
}

// newSessionListCmd creates the "gc session list" command.
func newSessionListCmd(stdout, stderr io.Writer) *cobra.Command {
	var stateFilter string
	var templateFilter string
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List chat sessions",
		Long: `List all chat sessions. By default lists every open session; --state
closed or --state all also lists closed ones.

With --json the output is one JSON document that validates against
"gc session list --json-schema=result" and has the same shape on every
route: schema_version "1", ok true, filters, sessions ([] when empty) and
summary. Each row carries id, template, state, created_at, last_active,
attached and closed. A closed session has state "closed" and closed true.
last_active is "" for a session that has not been active. Timestamps are
RFC 3339 in UTC.

When the city's API serves the read (a supervisor-hosted city, a standalone
controller's [api] port, or a remote target such as --city-url), the
document also carries _cache_age_s, and each row carries running (the
server's own observation) plus reason and program_status when the server
reports them. A local read omits those fields; the CLI never computes
running itself. The API does not report command, session_key or the
resume_* fields, so only a local read carries them.

For a local target the read is local when GC_NO_API is set, when no API is
reachable, when the supervisor requires grants, when the API gives an
answer the CLI falls back from (its cache is not live, a server error), or
when the supervisor still runs a gc that predates agent_name on session
rows (restart it after upgrading). A local target also reads locally when
the state filter lists closed sessions (--state closed, --state all): the
API reads the city's whole session history again for every page it
serves, where the local read reads it once. A remote target never reads
locally: an older server's rows print without agent_name, transport,
worker_dir and wake reasons, with a note on stderr. A partial API answer
fails as a failed local read does: exit 1 and, with --json, the
session_list_failed error document.

The REASON column shows a session's lifecycle reason (a hold, sleep,
quarantine or open circuit), else the reasons it is kept awake (session,
config, create, attached, pin, ...), else "-", on every route.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if cmdSessionList(stateFilter, templateFilter, jsonOutput, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&stateFilter, "state", "", `filter by state: "active", "suspended", "closed", "all"`)
	cmd.Flags().StringVar(&templateFilter, "template", "", "filter by template name")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "JSON output")
	return cmd
}

// sessionListAPIClient returns (client, "") when the API path is available,
// or (nil, reason) when the caller should fall back. It routes as apiClient
// does: a supervisor-hosted city lists through the supervisor API, and a
// supervisor that requires grants sends the listing local. A state filter
// that can keep a closed session (session.StateFilterIncludesClosed) lists
// locally wherever the API would have served it, with reason
// sessionListClosedHistoryReason. Both routes print the same document
// (writeSessionListJSON).
func sessionListAPIClient(cityPath, stateFilter string) (*api.Client, string) {
	c := apiClient(cityPath)
	if c == nil {
		return nil, apiClientFallbackReason(cityPath)
	}
	if session.StateFilterIncludesClosed(stateFilter) {
		return nil, sessionListClosedHistoryReason
	}
	return c, ""
}

// sessionListClosedHistoryReason is the fallback reason for a local target's
// listing whose state filter can keep a closed session. The API serves no
// closed row from its cache, so it reads the city's whole session history
// from the store for every page it serves, and ListSessions walks every page
// of up to 1000 rows. The local read reads that history once.
const sessionListClosedHistoryReason = "session-list-closed-history"

// routeSessionList dispatches `session list` to the API when
// sessionListAPIClient resolved a client; otherwise falls back to the local
// iterator. A partial API answer fails as a partial local read does. A local
// target whose supervisor predates agent_name falls back to the local read; a
// remote target prints that server's rows and says what they lack. Emits
// exactly one route=... log line per exit path (gated on GC_DEBUG).
func routeSessionList(_ string, stateFilter, templateFilter string, c *api.Client, nilReason string, jsonOutput bool, stdout, stderr io.Writer) int {
	var cr api.CachedRead[api.SessionList]
	return routeRead(c, "session list", nilReason, stderr,
		func() error {
			var err error
			// Only the table renders wake reasons; they cost the server runtime
			// probes per session, so --json does not ask for them.
			cr, err = c.ListSessions(api.ListSessionsOpts{State: stateFilter, Template: templateFilter, WakeReasons: !jsonOutput})
			if err != nil {
				return err
			}
			if cr.Body.Partial {
				msg := sessionListPartialMessage(cr.Body.PartialErrors)
				return &reportedErrorAfterFetch{Detail: msg, Report: func() int {
					return writeSessionListReadFailure(msg, jsonOutput, stdout, stderr)
				}}
			}
			if cr.Body.AgentNameMissing && !c.IsRemote() {
				return fallbackAfterFetch{Reason: sessionListPredatesAgentNameReason}
			}
			return nil
		},
		func() int {
			if cr.Body.AgentNameMissing {
				fmt.Fprintln(stderr, sessionListPredatesAgentNameNotice) //nolint:errcheck // best-effort stderr
			}
			return renderSessionListFromAPI(api.CachedRead[[]api.SessionListView]{Body: cr.Body.Sessions, AgeSeconds: cr.AgeSeconds, Refresh: cr.Refresh}, stateFilter, templateFilter, jsonOutput, stdout, stderr)
		},
		func() int { return doSessionListFallback(stateFilter, templateFilter, jsonOutput, stdout, stderr) },
	)
}

// sessionListPredatesAgentNameReason is the fallback reason for a local
// target whose supervisor answered GET /sessions without agent_name: it runs
// a gc older than this one, so the CLI reads the city directly instead.
const sessionListPredatesAgentNameReason = "session-list-predates-agent-name"

// sessionListPredatesAgentNameNotice tells the operator of a remote target,
// which has no local read, what that older server's rows leave out.
const sessionListPredatesAgentNameNotice = "gc session list: this city's API predates agent_name; agent_name, transport, worker_dir and the REASON column's wake reasons are left out (restart its supervisor)"

// sessionListPartialMessage is the failure message for a partial API answer:
// the local read's listing-failure message carrying the server's errors.
func sessionListPartialMessage(partialErrors []string) string {
	detail := strings.Join(partialErrors, "; ")
	if detail == "" {
		detail = "the city API answered with a partial session list without naming the failed read"
	}
	return "gc session list: listing sessions: " + detail
}

// writeSessionListReadFailure reports a failed session read on either route
// and returns exit code 1: the session_list_failed error document under
// --json, the message on stderr otherwise.
func writeSessionListReadFailure(message string, jsonOutput bool, stdout, stderr io.Writer) int {
	if jsonOutput {
		return writeJSONError(stdout, stderr, "session_list_failed", message, 1)
	}
	fmt.Fprintln(stderr, message) //nolint:errcheck // best-effort stderr
	return 1
}

// renderSessionListFromAPI formats the API-sourced session list. On --json it
// prints the same document as the local read (writeSessionListJSON) plus the
// API-only _cache_age_s and per-row fields; human output mirrors the local
// table and is followed by the cache-age footer on stderr when the server's
// cache is behind (writeCacheAgeFooter). The cache's age is one whole-read
// value, not a measure of how far a row's STATE lags the runtime.
func renderSessionListFromAPI(cr api.CachedRead[[]api.SessionListView], stateFilter, templateFilter string, jsonOutput bool, stdout, stderr io.Writer) int {
	if jsonOutput {
		age := cr.AgeSeconds
		return writeSessionListJSON(sessionListJSONRowsFromAPI(cr.Body), stateFilter, templateFilter, &age, stdout, stderr)
	}

	if len(cr.Body) == 0 {
		fmt.Fprintln(stdout, "No sessions found.") //nolint:errcheck // best-effort stdout
		return 0
	}

	// The STATUS column (the session program's own report) appears only when
	// the API reports one for some session: with the city's program_status
	// switch off the table is unchanged.
	withStatus := false
	for _, s := range cr.Body {
		withStatus = withStatus || s.ProgramStatus != nil
	}
	header := []string{"ID", "TEMPLATE", "STATE", "REASON", "TARGET", "TITLE", "WORKDIR", "AGE", "LAST ACTIVE", "LAST NUDGE"}
	if withStatus {
		header = slices.Insert(header, 3, "STATUS")
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, strings.Join(header, "\t")) //nolint:errcheck // best-effort stdout
	now := time.Now()
	for _, s := range cr.Body {
		state := s.State
		if state == "" {
			state = string(session.StateClosed)
		}
		row := []string{
			s.ID, s.Template, state, sessionListReasonCell(s.Reason, s.WakeReasons),
			sessionListTargetOf(s.Alias, s.SessionName), sessionListTitleOf(s.Title), sessionListDisplayValue(s.WorkDir),
			sessionListAge(s.CreatedAt, now), sessionListAgo(s.LastActive, now), sessionListAgo(s.LastNudgeDeliveredAt, now),
		}
		if withStatus {
			row = slices.Insert(row, 3, sessionViewProgramStatus(s.ProgramStatus, now))
		}
		fmt.Fprintln(w, strings.Join(row, "\t")) //nolint:errcheck // best-effort stdout
	}
	_ = w.Flush() //nolint:errcheck // best-effort stdout

	writeCacheAgeFooter(stderr, cr.AgeSeconds, cr.Refresh)
	return 0
}

// sessionListAge formats a session's age for the list table; a zero creation
// time renders as "-".
func sessionListAge(createdAt, now time.Time) string {
	if createdAt.IsZero() {
		return "-"
	}
	return formatDuration(now.Sub(createdAt))
}

// sessionListAgo formats a past timestamp as "<duration> ago" for the list
// table; a zero time renders as "-".
func sessionListAgo(at, now time.Time) string {
	if at.IsZero() {
		return "-"
	}
	return formatDuration(now.Sub(at)) + " ago"
}

// sessionViewProgramStatus formats the STATUS column: the state the session
// program reports, its blocked kind after a colon, and how long it has been
// in that state ("working 3m", "blocked:permission 12s"). An absent status is
// unknown and renders as "-", never as idle.
func sessionViewProgramStatus(ps *api.SessionProgramStatus, now time.Time) string {
	if ps == nil {
		return "-"
	}
	status := ps.State
	if ps.Kind != "" {
		status += ":" + ps.Kind
	}
	if ps.Since.IsZero() {
		return status
	}
	return status + " " + formatDuration(max(now.Sub(ps.Since), 0))
}

// cmdSessionList is the CLI entry point for "gc session list". It routes
// through the API when sessionListAPIClient resolves a client for the state
// filter and falls back to the local iterator otherwise.
func cmdSessionList(stateFilter, templateFilter string, jsonOutput bool, stdout, stderr io.Writer) int {
	localClient := func(cityPath string) (*api.Client, string) {
		return sessionListAPIClient(cityPath, stateFilter)
	}
	return routeReadCmd("session list", stderr, localClient, func(cityPath string, c *api.Client, nilReason string) int {
		return routeSessionList(cityPath, stateFilter, templateFilter, c, nilReason, jsonOutput, stdout, stderr)
	})
}

// sortSessionsCreatedDesc orders a session listing newest-first, in place. It is
// the single shared comparator for the CLI session listers (this file and
// completion.go), restoring the created-desc order the retired sorted union feed
// produced now that loadSessionBeadSnapshot loads unsorted (its first-wins
// identity index must stay on store order, so the re-sort lives here in the CLI
// projection, not the loader). It reproduces beads.SortCreatedDesc's comparison
// exactly: CreatedAt descending, ties broken by ID descending — a total order, so
// SliceStable is deterministic.
func sortSessionsCreatedDesc(sessions []session.Info) {
	sort.SliceStable(sessions, func(i, j int) bool {
		if sessions[i].CreatedAt.Equal(sessions[j].CreatedAt) {
			return sessions[i].ID > sessions[j].ID
		}
		return sessions[i].CreatedAt.After(sessions[j].CreatedAt)
	})
}

// doSessionListFallback is the direct-bd path for "gc session list".
func doSessionListFallback(stateFilter, templateFilter string, jsonOutput bool, stdout, stderr io.Writer) int {
	storeStderr := stderr
	if jsonOutput {
		storeStderr = io.Discard
	}
	store, code := openCityStore(storeStderr, "gc session list")
	if store == nil {
		if jsonOutput {
			return writeJSONError(stdout, stderr, "store_open_failed", "gc session list: opening bead store failed", code)
		}
		return code
	}

	providerCtx := loadSessionProviderContext()
	// Every store consumer here is session-class (the ready gc:wait set, the
	// session-bead list, and the session catalog), so route the whole flow through
	// the session coordination-class store for relocation-safety.
	sessStore := cliSessionStore(store, providerCtx.cfg, providerCtx.cityPath)

	// Launch readyWaitSet concurrently with the shared session-bead load,
	// but only on the non-JSON path — JSON output returns early and doesn't
	// need wait-state computation.
	type waitResult struct {
		set map[string]bool
		err error
	}
	var waitCh chan waitResult

	if !jsonOutput {
		waitCh = make(chan waitResult, 1)

		go func() {
			set, err := readyWaitSetForList(sessionFrontDoor(sessStore))
			waitCh <- waitResult{set: set, err: err}
		}()
	}

	// One union scan feeds the whole command: the provider snapshot, the typed
	// session list, and the raw-bead index the reason projection still reads.
	// loadSessionBeadSnapshot routes the type+label union through the session
	// snapshot loader (front-door migration keeps ListAllSessionBeads out of the
	// CLI); it loads unsorted, so restore the created-desc order below.
	sessionBeads, err := loadSessionBeadSnapshot(sessStore)
	if err != nil {
		return writeSessionListReadFailure(fmt.Sprintf("gc session list: listing sessions: %v", err), jsonOutput, stdout, stderr)
	}

	sp, err := withSessionProviderConstructionContext(
		newSessionProviderFromContext(providerCtx, sessionBeads),
	)
	if err != nil {
		message := fmt.Sprintf("gc session list: %v", err)
		if jsonOutput {
			return writeJSONError(stdout, stderr, "session_provider_failed", message, 1)
		}
		fmt.Fprintln(stderr, message) //nolint:errcheck // best-effort stderr
		return 1
	}
	catalog, err := workerSessionCatalogWithConfig("", sessStore, sp, providerCtx.cfg)
	if err != nil {
		if jsonOutput {
			return writeJSONError(stdout, stderr, "session_catalog_failed", fmt.Sprintf("gc session list: %v", err), 1)
		}
		fmt.Fprintf(stderr, "gc session list: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	infos, err := sessionListInfos(sessionFrontDoor(sessStore), sessionBeads, stateFilter)
	if err != nil {
		return writeSessionListReadFailure(fmt.Sprintf("gc session list: %v", err), jsonOutput, stdout, stderr)
	}
	sessions := catalog.ListFromInfos(infos, stateFilter, templateFilter)
	sortSessionsCreatedDesc(sessions)

	if jsonOutput {
		return writeSessionListJSON(sessionListJSONRows(sessions), stateFilter, templateFilter, nil, stdout, stderr)
	}

	// Build the per-session reason-projection index from the one snapshot (no
	// duplicate query). WI-6 R5: the whole reason projection — the wake-reason
	// classifiers AND LifecycleDisplayReasonWithLivenessInfo — now reads the typed
	// Info snapshot (infoIndex, from OpenInfos), so the raw bead index is gone
	// (Info.SessionCircuitState carries the last field the display reason needed).
	openInfos := sessionBeads.OpenInfos()
	infoIndex := make(map[string]session.Info, len(openInfos))
	for _, in := range openInfos {
		infoIndex[in.ID] = in
	}

	waitRes := <-waitCh
	if waitRes.err != nil {
		fmt.Fprintf(stderr, "gc session list: ready wait indicators degraded: %v\n", waitRes.err) //nolint:errcheck // best-effort stderr
	}

	if len(sessions) == 0 {
		fmt.Fprintln(stdout, "No sessions found.") //nolint:errcheck // best-effort stdout
		return 0
	}
	reasonInputs := newSessionListReasonInputs(sessions, infoIndex, providerCtx.cfg, sp, waitRes.set)

	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tTEMPLATE\tSTATE\tREASON\tTARGET\tTITLE\tWORKDIR\tAGE\tLAST ACTIVE\tLAST NUDGE") //nolint:errcheck // best-effort stdout
	for _, s := range sessions {
		state := string(s.State)
		if s.State == "" {
			state = "closed"
		}
		reason := reasonInputs.cell(s)
		target := sessionListTarget(s)
		title := sessionListTitle(s)
		workDir := sessionListWorkDir(s)
		now := time.Now()
		age := formatDuration(now.Sub(s.CreatedAt))
		lastActive := sessionListAgo(s.LastActive, now)
		lastNudge := sessionListAgo(s.LastNudgeDeliveredAt, now)
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", s.ID, s.Template, state, reason, target, title, workDir, age, lastActive, lastNudge) //nolint:errcheck // best-effort stdout
	}
	_ = w.Flush() //nolint:errcheck // best-effort stdout
	return 0
}

// sessionListInfos returns the sessions the local read lists before
// filtering: the open snapshot, or, when the state filter asks for closed
// sessions (session.StateFilterIncludesClosed), the full history including
// closed beads (listSessionHistory), read once for this call. A partial read
// is an error.
func sessionListInfos(front *session.Store, snapshot *sessionBeadSnapshot, stateFilter string) ([]session.Info, error) {
	if !session.StateFilterIncludesClosed(stateFilter) {
		return snapshot.OpenInfos(), nil
	}
	infos, err := listSessionHistory(front)
	if err != nil {
		return nil, fmt.Errorf("listing sessions including closed history: %w", err)
	}
	return infos, nil
}

// listSessionHistory lists every session, closed ones included, newest
// first. A variable so tests can fail the local read's closed-history
// listing.
var listSessionHistory = func(front *session.Store) ([]session.Info, error) {
	return front.ListAll(session.ListAllOptions{IncludeClosed: true, Sort: beads.SortCreatedDesc})
}

// sessionListJSONRow is one `gc session list --json` row. Both routes print
// it: a local read fills command, session_key and the resume fields, which
// the API redacts; an API-served read fills running, reason, last_output and
// program_status, which only the server observes.
type sessionListJSONRow struct {
	ID        string        `json:"id"`
	Name      string        `json:"name,omitempty"`
	Template  string        `json:"template"`
	Provider  string        `json:"provider,omitempty"`
	State     session.State `json:"state"`
	Title     string        `json:"title,omitempty"`
	Rig       string        `json:"rig,omitempty"`
	Alias     string        `json:"alias,omitempty"`
	AgentName string        `json:"agent_name,omitempty"`
	Transport string        `json:"transport,omitempty"`
	Command   string        `json:"command,omitempty"`
	WorkDir   string        `json:"work_dir,omitempty"`
	// WorkerDir is the canonical agent process working directory (the raw
	// worker_dir / gc.work_dir metadata, Info.WorkerDir). It is surfaced
	// alongside the legacy WorkDir so consumers can reliably map an active
	// session to the nested per-bead worktree it is actually working in — the
	// legacy work_dir is stamped at create/dispatch and is often the agent
	// home (depth-1) or empty, which is why the worktree reaper's liveness
	// gate needs the canonical value (gastownhall/gascity#4492 accept-crit #1).
	WorkerDir     string    `json:"worker_dir,omitempty"`
	SessionName   string    `json:"session_name,omitempty"`
	SessionKey    string    `json:"session_key,omitempty"`
	ResumeFlag    string    `json:"resume_flag,omitempty"`
	ResumeStyle   string    `json:"resume_style,omitempty"`
	ResumeCommand string    `json:"resume_command,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	// LastActive is RFC 3339 (sessionListLastActive), "" when the session has
	// not been active.
	LastActive           string     `json:"last_active"`
	LastNudgeDeliveredAt *time.Time `json:"last_nudge_delivered_at,omitempty"`
	Attached             bool       `json:"attached"`
	Closed               bool       `json:"closed"`

	// Running, Reason, LastOutput and ProgramStatus are set only on an
	// API-served read: they are the server's own observations, and the CLI
	// never computes them.
	Running       *bool                     `json:"running,omitempty"`
	Reason        string                    `json:"reason,omitempty"`
	LastOutput    string                    `json:"last_output,omitempty"`
	ProgramStatus *api.SessionProgramStatus `json:"program_status,omitempty"`
}

// sessionListJSON is the `gc session list --json` document on every route.
// CacheAgeS is set only when the API served the read.
type sessionListJSON struct {
	SchemaVersion string               `json:"schema_version"`
	CacheAgeS     *float64             `json:"_cache_age_s,omitempty"`
	Filters       sessionListFilters   `json:"filters"`
	Sessions      []sessionListJSONRow `json:"sessions"`
	Summary       sessionListSummary   `json:"summary"`
}

type sessionListFilters struct {
	State    string `json:"state,omitempty"`
	Template string `json:"template,omitempty"`
}

type sessionListSummary struct {
	Total     int `json:"total"`
	Active    int `json:"active"`
	Suspended int `json:"suspended"`
	Closed    int `json:"closed"`
}

// writeSessionListJSON writes the one `gc session list --json` document for
// rows built by either route. cacheAgeS is nil on a local read.
func writeSessionListJSON(rows []sessionListJSONRow, stateFilter, templateFilter string, cacheAgeS *float64, stdout, stderr io.Writer) int {
	if rows == nil {
		rows = []sessionListJSONRow{}
	}
	result := sessionListJSON{
		SchemaVersion: "1",
		CacheAgeS:     cacheAgeS,
		Filters:       sessionListFilters{State: stateFilter, Template: templateFilter},
		Sessions:      rows,
		Summary:       summarizeSessionList(rows),
	}
	if err := writeCLIJSONLine(stdout, result); err != nil {
		fmt.Fprintf(stderr, "gc session list: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return 0
}

func summarizeSessionList(rows []sessionListJSONRow) sessionListSummary {
	summary := sessionListSummary{Total: len(rows)}
	for _, row := range rows {
		switch {
		case row.Closed:
			summary.Closed++
		case row.State == session.StateActive:
			summary.Active++
		case row.State == session.StateSuspended:
			summary.Suspended++
		}
	}
	return summary
}

type sessionNewJSON struct {
	SchemaVersion string `json:"schema_version"`
	OK            bool   `json:"ok"`
	SessionID     string `json:"session_id"`
	SessionName   string `json:"session_name"`
	Alias         string `json:"alias,omitempty"`
	Template      string `json:"template"`
	Transport     string `json:"transport"`
	WorkDir       string `json:"work_dir"`
	DeferredStart bool   `json:"deferred_start"`
	Attached      bool   `json:"attached"`
}

func writeSessionNewJSON(stdout, stderr io.Writer, result sessionNewJSON) error {
	return writeCLIJSONLineOrErr(stdout, stderr, "gc session new", result)
}

// sessionListJSONRows builds the local read's rows. It fills the fields the
// API redacts (command, session_key, resume_*) and leaves the API-only
// fields empty.
func sessionListJSONRows(sessions []session.Info) []sessionListJSONRow {
	rows := make([]sessionListJSONRow, len(sessions))
	for i, s := range sessions {
		rows[i] = sessionListJSONRow{
			ID:                   s.ID,
			Name:                 sessionListJSONName(s.Alias, s.SessionName, s.ID),
			Template:             s.Template,
			State:                sessionListJSONState(s.State, s.Closed),
			Closed:               s.Closed,
			Title:                s.Title,
			Rig:                  sessionListJSONRig(s.Template, s.SessionName),
			Alias:                s.Alias,
			AgentName:            s.AgentName,
			Provider:             s.Provider,
			Transport:            s.Transport,
			Command:              s.Command,
			WorkDir:              s.WorkDir,
			WorkerDir:            strings.TrimSpace(s.WorkerDir),
			SessionName:          s.SessionName,
			SessionKey:           s.SessionKey,
			ResumeFlag:           s.ResumeFlag,
			ResumeStyle:          s.ResumeStyle,
			ResumeCommand:        s.ResumeCommand,
			CreatedAt:            sessionListTime(s.CreatedAt),
			LastActive:           sessionListLastActive(s.LastActive),
			LastNudgeDeliveredAt: sessionListNudge(s.LastNudgeDeliveredAt),
			Attached:             s.Attached,
		}
	}
	return rows
}

// sessionListJSONRowsFromAPI builds an API-served read's rows with the same
// derivations as the local read (name, rig, state, timestamps). It never
// fills the fields the API redacts, and carries the server's running,
// reason, last_output and program_status.
func sessionListJSONRowsFromAPI(views []api.SessionListView) []sessionListJSONRow {
	rows := make([]sessionListJSONRow, len(views))
	for i, v := range views {
		running := v.Running
		rows[i] = sessionListJSONRow{
			ID:                   v.ID,
			Name:                 sessionListJSONName(v.Alias, v.SessionName, v.ID),
			Template:             v.Template,
			State:                sessionListJSONState(session.State(v.State), v.Closed),
			Closed:               v.Closed,
			Title:                v.Title,
			Rig:                  sessionListJSONRig(v.Template, v.SessionName),
			Alias:                v.Alias,
			AgentName:            v.AgentName,
			Provider:             v.Provider,
			Transport:            v.Transport,
			WorkDir:              v.WorkDir,
			WorkerDir:            strings.TrimSpace(v.WorkerDir),
			SessionName:          v.SessionName,
			CreatedAt:            sessionListTime(v.CreatedAt),
			LastActive:           sessionListLastActive(v.LastActive),
			LastNudgeDeliveredAt: sessionListNudge(v.LastNudgeDeliveredAt),
			Attached:             v.Attached,
			Running:              &running,
			Reason:               v.Reason,
			LastOutput:           v.LastOutput,
			ProgramStatus:        v.ProgramStatus,
		}
	}
	return rows
}

// sessionListJSONState is the state a list row prints: session.StateClosed
// for a closed session (session.Info blanks State on a closed bead).
func sessionListJSONState(state session.State, closed bool) session.State {
	if closed {
		return session.StateClosed
	}
	return state
}

// sessionListTime normalizes a list timestamp to UTC at second precision,
// the precision the API wire carries, so both routes print the same value.
func sessionListTime(t time.Time) time.Time {
	return t.UTC().Truncate(time.Second)
}

// sessionListLastActive renders last_active: "" when the session has not
// been active, otherwise RFC 3339 in UTC at second precision.
func sessionListLastActive(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return sessionListTime(t).Format(time.RFC3339)
}

// sessionListNudge renders last_nudge_delivered_at: nil (omitted) for the zero
// time, otherwise the normalized stamp.
func sessionListNudge(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	stamp := sessionListTime(t)
	return &stamp
}

// sessionListJSONName is the row's display name: the alias, else the session
// name, else the id.
func sessionListJSONName(alias, sessionName, id string) string {
	if alias != "" {
		return alias
	}
	if sessionName != "" {
		return sessionName
	}
	return id
}

// sessionListJSONRig derives the row's rig: the template's leading segment
// before the first '/', else the session name's prefix before "--".
func sessionListJSONRig(template, sessionName string) string {
	template = strings.TrimSpace(template)
	if before, _, ok := strings.Cut(template, "/"); ok {
		return before
	}
	name := strings.TrimSpace(sessionName)
	if before, _, ok := strings.Cut(name, "--"); ok {
		return before
	}
	return ""
}

func sessionListTarget(s session.Info) string {
	return sessionListTargetOf(s.Alias, s.SessionName)
}

// sessionListTargetOf is the TARGET column: the alias, else the session name,
// else "-".
func sessionListTargetOf(alias, sessionName string) string {
	if alias != "" {
		return alias
	}
	if sessionName != "" {
		return sessionName
	}
	return "-"
}

func sessionListTitle(s session.Info) string {
	return sessionListTitleOf(s.Title)
}

// sessionListTitleOf is the TITLE column: "-" when empty, truncated to 30
// characters.
func sessionListTitleOf(title string) string {
	if title == "" {
		title = "-"
	}
	if len(title) > 30 {
		title = title[:27] + "..."
	}
	return title
}

func sessionListWorkDir(s session.Info) string {
	return sessionListDisplayValue(s.WorkDir)
}

func sessionListDisplayValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "-"
	}
	return value
}

// attachmentCachingProvider wraps a runtime.Provider and caches IsAttached
// results to avoid redundant tmux subprocess calls. wakeReasonsInfo calls
// IsAttached per session, but cmdSessionList already queried it.
type attachmentCachingProvider struct {
	runtime.Provider
	cache map[string]bool
}

func (p *attachmentCachingProvider) ObserveLivenessWithError(name string, processNames []string) (runtime.Liveness, error) {
	return runtime.ObserveLivenessWithError(p.Provider, name, processNames)
}

func (p *attachmentCachingProvider) GetMeta(name, key string) (string, error) {
	if p.Provider == nil {
		return "", nil
	}
	return p.Provider.GetMeta(name, key)
}

func (p *attachmentCachingProvider) IsAttached(name string) bool {
	if v, ok := p.cache[name]; ok {
		return v
	}
	if p.Provider == nil {
		return false
	}
	return p.Provider.IsAttached(name)
}

// IsAttachedWithError answers a cached attachment with a nil error and
// forwards anything else, so an uncached probe failure is not read as
// "not attached".
func (p *attachmentCachingProvider) IsAttachedWithError(name string) (bool, error) {
	if v, ok := p.cache[name]; ok {
		return v, nil
	}
	return runtime.IsAttachedWithError(p.Provider, name)
}

func (p *attachmentCachingProvider) SleepCapability(name string) runtime.SessionSleepCapability {
	if scp, ok := p.Provider.(runtime.SleepCapabilityProvider); ok {
		return scp.SleepCapability(name)
	}
	return runtime.SessionSleepCapabilityDisabled
}

func (p *attachmentCachingProvider) Relaunch(ctx context.Context, name string, cfg runtime.Config) error {
	if rp, ok := p.Provider.(runtime.RelaunchProvider); ok {
		return rp.Relaunch(ctx, name, cfg)
	}
	return runtime.ErrRelaunchUnsupported
}

func (p *attachmentCachingProvider) Pending(name string) (*runtime.PendingInteraction, error) {
	if ip, ok := p.Provider.(runtime.InteractionProvider); ok {
		return ip.Pending(name)
	}
	return nil, runtime.ErrInteractionUnsupported
}

func (p *attachmentCachingProvider) Respond(name string, response runtime.InteractionResponse) error {
	if ip, ok := p.Provider.(runtime.InteractionProvider); ok {
		return ip.Respond(name, response)
	}
	return runtime.ErrInteractionUnsupported
}

func sessionAttachedForWakeReason(sp runtime.Provider, name string) bool {
	if sp == nil || strings.TrimSpace(name) == "" {
		return false
	}
	if !sp.IsAttached(name) {
		return false
	}
	// attachmentCachingProvider caches the already-vetted attachment state for
	// the list path, so re-checking IsRunning here would just add the extra
	// tmux probe this shortcut was introduced to avoid.
	if _, ok := sp.(*attachmentCachingProvider); ok {
		return true
	}
	return sp.IsRunning(name)
}

func buildAttachmentCache(sessions []session.Info, observe ...func(session.Info) (bool, error)) map[string]bool {
	cache := make(map[string]bool)
	var observeFn func(session.Info) (bool, error)
	if len(observe) > 0 {
		observeFn = observe[0]
	}
	for _, s := range sessions {
		if s.State == "" || s.SessionName == "" {
			continue
		}
		attached := s.Attached
		if observeFn != nil {
			if observed, err := observeFn(s); err == nil {
				attached = observed
			}
		}
		cache[s.SessionName] = attached
	}
	return cache
}

const (
	resetPendingReason = session.LifecycleReasonResetPending
	circuitOpenReason  = session.LifecycleReasonCircuitOpen
)

// sessionListReasonInputs are the reads the REASON column needs beyond the
// session itself, shared by the local read and the supervisor's
// SessionListWakeReasons so both routes print the same cell.
type sessionListReasonInputs struct {
	infoIndex    map[string]session.Info
	cfg          *config.City
	sp           runtime.Provider
	poolDesired  map[string]int
	readyWaitSet map[string]bool
}

// newSessionListReasonInputs builds the REASON inputs for listed. infoIndex
// is the open sessions' persisted Info by id. The provider is wrapped with an
// attachment cache built from listed: active sessions already carry
// Info.Attached from the runtime overlay, and inactive ones are asked once,
// keeping the "running and attached" semantics, so wakeReasonsInfo does not
// repeat IsAttached per session. The pool counts are the static config
// maximums (cliPoolDesired), not the controller's live demand, so the local
// read and the API route print the same thing.
func newSessionListReasonInputs(listed []session.Info, infoIndex map[string]session.Info, cfg *config.City, sp runtime.Provider, readyWaitSet map[string]bool) sessionListReasonInputs {
	attachedSet := buildAttachmentCache(listed, func(info session.Info) (bool, error) {
		if info.State == session.StateActive || sp == nil {
			return info.Attached, nil
		}
		return sessionAttachedForWakeReason(sp, info.SessionName), nil
	})
	return sessionListReasonInputs{
		infoIndex:    infoIndex,
		cfg:          cfg,
		sp:           &attachmentCachingProvider{Provider: sp, cache: attachedSet},
		poolDesired:  cliPoolDesired(cfg),
		readyWaitSet: readyWaitSet,
	}
}

// parts returns s's REASON parts (sessionListReasonParts).
func (in sessionListReasonInputs) parts(s session.Info) (string, []string) {
	return sessionListReasonParts(s, in.infoIndex, in.cfg, in.sp, in.poolDesired, in.readyWaitSet)
}

// cell returns s's REASON cell.
func (in sessionListReasonInputs) cell(s session.Info) string {
	return sessionListReasonCell(in.parts(s))
}

// sessionReason computes the REASON column for a session in gc session list.
// For awake sessions, shows wake reasons (e.g., "config", "attached").
// For asleep sessions, shows the sleep reason (e.g., "user-hold", "quarantine").
// For closed sessions, shows "-".
func sessionReason(s session.Info, infoIndex map[string]session.Info, cfg *config.City, sp runtime.Provider, poolDesired map[string]int, readyWaitSet map[string]bool) string {
	return sessionListReasonCell(sessionListReasonParts(s, infoIndex, cfg, sp, poolDesired, readyWaitSet))
}

// sessionListReasonCell renders the REASON cell from its parts: the
// lifecycle reason when there is one, else the wake reasons joined by ",",
// else "-". The API route renders the server's reason and wake_reasons
// through it too.
func sessionListReasonCell(lifecycle string, wake []string) string {
	if lifecycle != "" {
		return lifecycle
	}
	if len(wake) > 0 {
		return strings.Join(wake, ",")
	}
	return "-"
}

// sessionListReasonParts computes the two parts of s's REASON cell: the
// lifecycle (sleep, hold, circuit) reason, and otherwise the reasons the
// session is kept awake. A closed session, one without typed session data in
// infoIndex, and an archived session outside continuity have neither.
func sessionListReasonParts(s session.Info, infoIndex map[string]session.Info, cfg *config.City, sp runtime.Provider, poolDesired map[string]int, readyWaitSet map[string]bool) (string, []string) {
	if s.State == "" {
		return "", nil // closed
	}

	// info is the typed reason source of truth — the full snapshot Info projection
	// (OpenInfos mirrors Open one-to-one, same order), not the display Info s, which
	// callers may pass minimally populated. A miss must render "-", never a
	// zero-value Info fed to the reason projection (which would silently emit a
	// wrong REASON cell).
	info, ok := infoIndex[s.ID]
	if !ok {
		return "", nil // no typed session data available
	}

	now := time.Now().UTC()
	lcInput := session.LifecycleInputFromInfo(info)
	lcInput.Now = now
	lifecycle := session.ProjectLifecycle(lcInput)
	if lifecycle.BaseState == session.BaseStateArchived && !lifecycle.ContinuityEligible {
		return "", nil
	}
	var isRunning func(string) bool
	if sp != nil {
		isRunning = sp.IsRunning
	}
	// WI-6 R5: the display reason now reads Info.SessionCircuitState (added this
	// wave) and the other lifecycle markers off the typed snapshot Info.
	if reason := session.LifecycleDisplayReasonWithLivenessInfo(info, now, isRunning); reason != "" {
		return reason, nil
	}

	// If config is available and no lifecycle reason blocks display, compute
	// full wake reasons (including WakeConfig).
	if cfg == nil {
		return "", nil
	}
	reasons := wakeReasonsInfo(info, cfg, sp, poolDesired, nil, readyWaitSet, clock.Real{})
	if pinAwakeWakeReasonVisible(info, cfg, time.Now().UTC()) && !containsWakeReason(reasons, WakePin) {
		reasons = append(reasons, WakePin)
	}
	if len(reasons) == 0 {
		return "", nil
	}
	wake := make([]string, len(reasons))
	for i, r := range reasons {
		wake[i] = string(r)
	}
	return "", wake
}

func pinAwakeWakeReasonVisible(info session.Info, cfg *config.City, now time.Time) bool {
	if strings.TrimSpace(info.PinAwake) != "true" || cfg == nil {
		return false
	}
	state := sessionMetadataStateInfo(info)
	if info.Closed || state == "closed" || state == "suspended" {
		return false
	}
	if isDrainedSessionInfo(info) || info.DependencyOnlyMetadata == "true" || info.WaitHold != "" {
		return false
	}
	if metadataTimeInFuture(info.HeldUntil, now) || metadataTimeInFuture(info.QuarantinedUntil, now) {
		return false
	}
	agent := findAgentByTemplate(cfg, normalizedSessionTemplateInfo(info, cfg))
	if agent == nil {
		return false
	}
	return !citySuspended(cfg) && !isAgentEffectivelySuspended(cfg, agent)
}

func metadataTimeInFuture(raw string, now time.Time) bool {
	if raw == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, raw)
	return err == nil && !t.IsZero() && now.Before(t)
}

// cliPoolDesired computes a static pool desired count from config.
// Uses pool.Max as an approximation since the CLI doesn't run the
// dynamic pool evaluator. This ensures pool sessions within Max
// show "config" as a wake reason. Pools with Max < 0 (unlimited)
// are omitted — without the dynamic evaluator, we can't determine
// their desired count, so they won't show "config" reason.
func cliPoolDesired(cfg *config.City) map[string]int {
	if cfg == nil {
		return nil
	}
	counts := make(map[string]int)
	for _, a := range cfg.Agents {
		sp := scaleParamsFor(&a)
		if a.SupportsInstanceExpansion() && sp.Max > 0 {
			counts[a.QualifiedName()] = sp.Max
		}
	}
	return counts
}

// newSessionAttachCmd creates the "gc session attach <id-or-alias>" command.
func newSessionAttachCmd(stdout, stderr io.Writer) *cobra.Command {
	opts := sessionAttachOpts{waitTimeout: defaultSessionNewWaitTimeout}
	cmd := &cobra.Command{
		Use:   "attach <session-id-or-alias>",
		Short: "Attach to (or resume) a chat session",
		Long: `Attach to a running session or resume a suspended one.

If the session is active with a live runtime session, reattaches: in
tmux that is the tmux session; on the herdr provider it focuses the
session's tab and opens herdr's full UI on this terminal, so mouse
select, copy and link clicks work.
If the session is not running while the city's controller runs,
asks the controller to start it (as "gc session wake" does), waits
up to --wait-timeout for it to run, then attaches; the runtime is
never started from this process. When the controller will not
start it (its agent, rig or city is suspended, for one), attach
exits non-zero with the reason. A session no configured agent runs
(a provider session) is one the controller never starts, so it is
resumed here. With no controller running, a suspended session or
one whose runtime session died is resumed here using the provider's
resume mechanism (if supported) or restarted.

With --no-start, attach only to a running session: a session that
is not running is neither woken nor started, a configured named
session with no open session is not created, and attach exits
non-zero.

A session still waiting for the reconciler to start it, in a city
registered with the supervisor while neither the supervisor nor the
city's controller runs, is not started here: start the supervisor,
then attach once the session runs.

Accepts a session ID (e.g., gc-42) or session alias (e.g., mayor).`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdSessionAttachWith(args, opts, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeSessionIDs,
	}
	cmd.Flags().BoolVar(&opts.noStart, "no-start", false, "attach only if the session is running; never create, start or wake it")
	cmd.Flags().DurationVar(&opts.waitTimeout, "wait-timeout", defaultSessionNewWaitTimeout, "max time to wait for the controller to start a stopped session before attaching")
	return cmd
}

// sessionAttachOpts are the flags of "gc session attach".
type sessionAttachOpts struct {
	// noStart refuses a session that is not running instead of starting it.
	noStart bool
	// waitTimeout bounds the wait for a controller to start the session.
	waitTimeout time.Duration
}

// timeout is the wait for a controller to start the session: waitTimeout,
// or the default for zero or less, as gc session new takes its own.
func (o sessionAttachOpts) timeout() time.Duration {
	if o.waitTimeout <= 0 {
		return defaultSessionNewWaitTimeout
	}
	return o.waitTimeout
}

// cmdSessionAttach is "gc session attach" with its default flags.
func cmdSessionAttach(args []string, stdout, stderr io.Writer) int {
	return cmdSessionAttachWith(args, sessionAttachOpts{waitTimeout: defaultSessionNewWaitTimeout}, stdout, stderr)
}

// cmdSessionAttachWith is the CLI entry point for "gc session attach".
func cmdSessionAttachWith(args []string, opts sessionAttachOpts, stdout, stderr io.Writer) int {
	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "gc session attach: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	cfg, err := loadCityConfig(cityPath, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "gc session attach: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	store, code := openCityStore(stderr, "gc session attach")
	if store == nil {
		return code
	}
	// Every store consumer here is session-class (session-ID resolution, session
	// catalog, session worker handle), so route the whole flow through the session
	// coordination-class store for relocation-safety.
	sessStore := cliSessionStore(store, cfg, cityPath)

	var sessionID string
	if opts.noStart {
		// --no-start creates and starts nothing, so a configured named session
		// with no open session is refused, not materialized: materializing
		// creates or reopens its row and can start it.
		sessionID, err = resolveSessionIDWithConfig(cityPath, cfg, sessStore, args[0])
		if errors.Is(err, session.ErrSessionNotFound) {
			err = fmt.Errorf("%w; not creating or starting one (--no-start)", err)
		}
	} else {
		sessionID, err = resolveSessionIDMaterializingNamed(cityPath, cfg, sessStore, args[0], stderr)
	}
	if err != nil {
		fmt.Fprintf(stderr, "gc session attach: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	sp, err := newSessionProvider()
	if err != nil {
		fmt.Fprintf(stderr, "gc session attach: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	catalog, err := workerSessionCatalogWithConfig(cityPath, sessStore, sp, cfg)
	if err != nil {
		fmt.Fprintf(stderr, "gc session attach: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Get the session to find its template.
	info, err := catalog.Get(sessionID)
	if err != nil {
		fmt.Fprintf(stderr, "gc session attach: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// A start left to the reconciler is not made here while no controller
	// runs: attaching would start the session from this process's environment.
	if awaits, err := pendingStartAwaitsSupervisor(cityPath, info, sp); err != nil {
		fmt.Fprintf(stderr, "gc session attach: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	} else if awaits {
		noteNotAttachingUntilSupervisor(stderr, info)
		return 1
	}
	return sessionAttach{
		cityPath:  cityPath,
		cfg:       cfg,
		sp:        sp,
		id:        sessionID,
		info:      info,
		sessFront: sessionFrontDoor(sessStore),
		// The wake reads assigned work in the city store only: that work
		// overrides an idle latch, which the explicit wake it records
		// overrides first.
		wake: sessionWakeDeps{sp: sp, store: store, cfg: cfg, cityPath: cityPath, cityResolved: true}.withCLIEffects(stderr),
		runtimeHandle: func() (worker.Handle, error) {
			return runtimeWorkerHandleWithConfig(cityPath, sessStore, sp, cfg, info.SessionName, info.Provider, info.Transport, nil)
		},
		sessionHandle: func() (worker.Handle, error) {
			return workerHandleForSessionWithConfig(cityPath, sessStore, sp, cfg, sessionID)
		},
		stdout: stdout,
		stderr: stderr,
	}.run(opts)
}

// sessionAttach is "gc session attach" of a resolved session.
type sessionAttach struct {
	cityPath string
	cfg      *config.City
	sp       runtime.Provider
	id       string
	info     session.Info
	// sessFront reads the session's row.
	sessFront *session.Store
	// wake records the session's wake, as gc session wake does.
	wake sessionWakeDeps
	// runtimeHandle builds the session's runtime-only worker handle, which
	// attaches only while the runtime runs and never starts it;
	// sessionHandle builds its own worker handle, which resumes the session
	// in this process when its runtime does not run.
	runtimeHandle, sessionHandle func() (worker.Handle, error)
	stdout, stderr               io.Writer
}

// run attaches. A viewer never owns a runtime's lifetime: while the city's
// controller runs, a session whose runtime does not run is woken as gc
// session wake and the API's wake do, and started by the controller, never
// from this process. --no-start starts nothing at all.
func (a sessionAttach) run(opts sessionAttachOpts) int {
	if a.sp.IsRunning(a.info.SessionName) {
		if opts.noStart {
			return a.attach(a.runtimeHandle)
		}
		return a.attach(a.sessionHandle)
	}
	switch {
	case opts.noStart:
		fmt.Fprintf(a.stderr, "gc session attach: session %s is not running (state %q); not starting it (--no-start)\n", a.id, a.info.MetadataState) //nolint:errcheck // best-effort stderr
		return 1
	case controllerAlive(a.cityPath) == 0:
		// No controller runs: the session is resumed here.
	case !sessionWakeHasRunnableTemplateInfo(a.info, a.cfg):
		// The controller starts only sessions a configured agent runs, so it
		// never starts this one: it is resumed here, as with no controller.
		fmt.Fprintf(a.stderr, "gc session attach: no configured agent runs session %s's template %q, so the controller never starts it; resuming it here\n", a.id, a.info.Template) //nolint:errcheck // best-effort stderr
	default:
		return a.attachOnceControllerStarts(opts.timeout())
	}
	return a.attach(a.sessionHandle)
}

// attach attaches to the session through the worker handle newHandle builds.
func (a sessionAttach) attach(newHandle func() (worker.Handle, error)) int {
	handle, err := newHandle()
	if err != nil {
		fmt.Fprintf(a.stderr, "gc session attach: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	fmt.Fprintf(a.stdout, "Attaching to session %s (%s)...\n", a.id, a.info.Template) //nolint:errcheck // best-effort stdout
	if err := handle.Attach(context.Background(), sessionActor(session.ActorOperator, a.cityPath)); err != nil {
		fmt.Fprintf(a.stderr, "gc session attach: attaching to session %s: %v\n", a.id, err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return 0
}

// attachOnceControllerStarts asks the city's controller to start the
// session, whose runtime does not run, and attaches once it runs: it records
// the wake gc session wake records, waits up to waitTimeout for the runtime,
// and attaches through the runtime-only handle, so nothing starts in this
// process. A failed wake fails the attach after the wake's own reason, which
// says whether it refused before writing anything or recorded a wake the
// controller will not act on.
func (a sessionAttach) attachOnceControllerStarts(waitTimeout time.Duration) int {
	fmt.Fprintf(a.stdout, "Session %s is not running; asking the controller to start it...\n", a.id) //nolint:errcheck // best-effort stdout
	if doSessionWake(a.id, a.stdout, a.stderr, false, a.wake) != 0 {
		fmt.Fprintf(a.stderr, "gc session attach: the controller will not start session %s; not attaching\n", a.id) //nolint:errcheck // best-effort stderr
		return 1
	}
	fmt.Fprintln(a.stdout, "Waiting for session to start...") //nolint:errcheck // best-effort stdout
	err := waitForSession(a.sp, a.info.SessionName, waitTimeout, a.sessFront, a.id, a.stderr)
	var timedOut *sessionWaitTimeoutError
	switch {
	case errors.As(err, &timedOut):
		state := "its state did not read"
		if row, getErr := a.sessFront.Get(a.id); getErr == nil {
			state = fmt.Sprintf("state %q", row.MetadataState)
		} else {
			state += ": " + getErr.Error()
		}
		fmt.Fprintf(a.stderr, "gc session attach: session %s did not start within %s (%s; check the controller's logs); not attaching\n", a.id, waitTimeout, state) //nolint:errcheck // best-effort stderr
		return 1
	case err != nil:
		fmt.Fprintf(a.stderr, "gc session attach: waiting for the controller to start session %s: %v\n", a.id, err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return a.attach(a.runtimeHandle)
}

// buildResumeCommand constructs the command and runtime.Config for resuming
// a session. Uses provider resume if the session has a session key and the
// provider supports resume; otherwise falls back to the stored command.
//
// cityPath is needed to resolve the --settings flag for Claude sessions.
// Without it, SessionStart hooks defined in .gc/settings.json are not loaded
// when gc session attach starts the process (as opposed to the reconciler).
// For Claude providers, the managed settings file is projected here via
// ensureClaudeSettingsArgs so `gc session attach` on a fresh city still
// emits `--settings` even when the reconciler hasn't run yet.
//
// stderr receives projection errors (use io.Discard to ignore).
//
// sessionKind is the persisted session kind when available. A provider session
// was created from a bare provider name, so agent-template lookup must be
// skipped to avoid agent/provider name collisions.
func buildResumeCommand(cityPath string, cfg *config.City, info session.Info, sessionKind string, metadata map[string]string, stderr io.Writer) (string, runtime.Config) {
	cmd := session.BuildResumeCommand(info)
	if cfg == nil {
		return cmd, runtime.Config{WorkDir: info.WorkDir}
	}

	buildResolved := func(resolved *config.ResolvedProvider) (string, runtime.Config) {
		if resolved == nil {
			return cmd, runtime.Config{WorkDir: info.WorkDir}
		}
		resolvedInfo := info
		// Build command with default args and settings, matching the
		// reconciler's template_resolve.go command construction.
		command := resolved.CommandString()
		resumeCommand := resolved.ResumeCommand
		appendDefaultArgs := func() {
			if defaultArgs := resolved.ResolveDefaultArgs(); len(defaultArgs) > 0 {
				command = command + " " + shellquote.Join(defaultArgs)
			}
		}
		if overrides, err := session.ParseTemplateOverrides(metadata); err == nil {
			transport := strings.TrimSpace(info.Transport)
			launchCommand, err := config.BuildProviderLaunchCommand(cityPath, resolved, overrides, transport)
			if err == nil && strings.TrimSpace(launchCommand.Command) != "" {
				command = launchCommand.Command
			} else {
				appendDefaultArgs()
			}
			if command, err := config.BuildProviderResumeCommand(resolved, overrides); err == nil && strings.TrimSpace(command) != "" {
				resumeCommand = command
			}
		} else {
			appendDefaultArgs()
		}
		// buildResumeCommand is best-effort: log projection failures and
		// continue so `gc session attach` still starts the agent. The strict
		// path is resolveTemplate at reconciler time, which fails agent
		// creation on projection errors.
		providerFamily := resolvedProviderLaunchFamily(resolved)
		sa, saErr := ensureClaudeSettingsArgs(fsys.OSFS{}, cityPath, providerFamily, stderr)
		if saErr == nil && sa != "" && !storedCommandHasSettingsArg(command) {
			command = command + " " + sa
		} else if saErr != nil {
			// Projection failed this tick. Fall back to the last-known-good
			// projection on disk, but require the file to be actually
			// readable — not just Stat-present. Pointing Claude at an
			// unreadable --settings path would fail agent startup worse
			// than launching without --settings at all. On a fresh city
			// with a malformed override, attach therefore launches without
			// --settings; on an older city with a readable prior projection,
			// attach uses that projection.
			if probe := settingsArgsIfReadable(cityPath, providerFamily); probe != "" {
				command = command + " " + probe
			}
		}
		resolvedInfo.Command = command
		resolvedInfo.Provider = resolved.Name
		resolvedInfo.ResumeFlag = resolved.ResumeFlag
		resolvedInfo.ResumeStyle = resolved.ResumeStyle
		resolvedInfo.ResumeCommand = resumeCommand
		return session.BuildResumeCommand(resolvedInfo), runtime.Config{
			WorkDir:                info.WorkDir,
			Lifecycle:              runtime.Lifecycle(resolved.Lifecycle),
			ReadyPromptPrefix:      resolved.ReadyPromptPrefix,
			ReadyDelayMs:           resolved.ReadyDelayMs,
			NotReadyMarkers:        resolved.NotReadyMarkers,
			ProcessNames:           resolved.ProcessNames,
			EmitsPermissionWarning: resolved.EmitsPermissionWarning,
			AcceptStartupDialogs:   resolved.AcceptStartupDialogs,
			Env:                    resolved.Env,
		}
	}

	// Prefer the current resolved agent template/provider config over stale
	// stored command text so submit/restart paths honor provider overrides.
	// Use the same collision guard as the runtime resolver so provider-track
	// sessions do not accidentally resolve through an agent with the same name.
	found, foundAgent := resolveAgentIdentity(cfg, info.Template, "")
	if session.UseAgentTemplateForProviderResolution(sessionKind, metadata, info.Provider, found.Provider, foundAgent) {
		if foundAgent {
			if resolved, err := config.ResolveProvider(&found, &cfg.Workspace, cfg.Providers, exec.LookPath); err == nil {
				return buildResolved(resolved)
			}
		}
	}

	// Fallback for provider-only sessions. Prefer the persisted provider so
	// resumed sessions use the same schema-backed provider selected at create.
	for _, providerName := range []string{info.Provider, info.Template} {
		providerName = strings.TrimSpace(providerName)
		if providerName == "" {
			continue
		}
		if resolved, err := config.ResolveProvider(&config.Agent{Provider: providerName}, &cfg.Workspace, cfg.Providers, exec.LookPath); err == nil {
			return buildResolved(resolved)
		}
	}

	return cmd, runtime.Config{WorkDir: info.WorkDir}
}

// newSessionSuspendCmd creates the "gc session suspend <id-or-alias>" command.
func newSessionSuspendCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	var key string
	cmd := &cobra.Command{
		Use:   "suspend <session-id-or-alias>",
		Short: "Suspend a session (save state, free resources)",
		Long: `Suspend an active session. The session bead persists and can be resumed later.

When a controller manages the city, suspend records an operator hold and
returns without waiting: the controller stops the runtime process when it
drains the hold, so the runtime can still be running when the command exits.
A "gc session wake" before that stop cancels the suspend, and the runtime keeps
running when the wake is allowed to start the session. If a gate stops the
session from starting (a suspended city, rig or agent, for example), the
controller can still stop the runtime. Without a controller, suspend stops the
runtime process itself.

Accepts a session ID (e.g., gc-42) or session alias (e.g., mayor).`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdSessionSuspend(args, key, stdout, stderr, jsonOutput) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeSessionIDs,
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSONL")
	addOpKeyFlag(cmd, &key, cliOpKeyNoModeNote)
	return cmd
}

// The managed `gc session suspend` path's controller calls, as mutable
// global test seams.
var (
	sessionSuspendManagedReconciler = cityUsesManagedReconciler
	sessionSuspendPokeController    = pokeController
	sessionSuspendEnqueueController = enqueueController
)

// cmdSessionSuspend is the CLI entry point for "gc session suspend", recorded
// under the op key key (empty mints one). One suspend op covers both paths.
//
// Phase 2: sets held_until metadata on the session bead and pokes the
// controller. The reconciler handles the actual process stop. Falls back
// to direct suspend via the session manager if the controller isn't running.
func cmdSessionSuspend(args []string, key string, stdout, stderr io.Writer, asJSON bool) int {
	store, code := openCityStore(stderr, "gc session suspend")
	if store == nil {
		return code
	}

	cityPath, cityErr := resolveCity()
	cfg, cfgErr := cliCityConfig(cityPath, cityErr, configWarnWriter(asJSON, stderr))
	// Every store consumer here is session-class (session-ID resolution, held_until
	// suspend patch, session worker handle), so route the whole flow through the
	// session coordination-class store for relocation-safety.
	return doSessionSuspend(args[0], stdout, stderr, asJSON, sessionSuspendDeps{
		opKey: key, cfg: cfg, cfgErr: cfgErr, cityPath: cityPath, cityResolved: cityErr == nil,
		store:                     cliStores(cityPath, cliSessionStore(store, cfg, cityPath)).Sessions(),
		cityUsesManagedReconciler: sessionSuspendManagedReconciler,
		pokeController:            sessionSuspendPokeController,
		now:                       time.Now,
	})
}

// sessionSuspendDeps is what doSessionSuspend works with.
type sessionSuspendDeps struct {
	opKey        string
	cfg          *config.City
	cfgErr       error
	cityPath     string
	cityResolved bool
	store        beads.SessionStore
	provider     runtime.Provider // direct path only; nil builds the configured one
	// The managed path's controller calls, used only when cityResolved.
	cityUsesManagedReconciler func(cityPath string) bool
	pokeController            func(cityPath string) error
	now                       func() time.Time
}

// doSessionSuspend suspends the session target names: by recording the operator
// hold for a controller to drain, or else by stopping the runtime itself.
func doSessionSuspend(target string, stdout, stderr io.Writer, asJSON bool, deps sessionSuspendDeps) int {
	cityPath, cfg, sessStore := deps.cityPath, deps.cfg, deps.store
	sessionID, err := resolveSessionIDWithConfig(cityPath, cfg, sessStore, target)
	if err != nil {
		fmt.Fprintf(stderr, "gc session suspend: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	op, start := startCLIOp(cfg, sessStore, cliOpRequest{
		verb: "gc session suspend", kind: opjournal.KindSuspend, key: deps.opKey, conversation: sessionID,
		cfgErr: deps.cfgErr, asJSON: asJSON, stdout: stdout, stderr: stderr,
	})
	switch start {
	case cliOpRefused:
		return 1
	case cliOpReplayed:
		return emitSessionSuspendResult(stdout, stderr, asJSON, sessionID, "", op)
	}
	defer op.end()

	var (
		managed bool
		pokeErr error
	)
	// One round of the suspend: it decides managed or direct again, so a retry
	// acts on the city and the row as they are then.
	var retry sessionConflictRetry
	err = retry.do(func() error {
		// Try reconciler-first path: set held_until metadata, poke controller.
		// Only use this path when the city is managed by a standalone controller
		// or the machine-wide supervisor — not for unmanaged ad-hoc cities. A
		// worker site takes it too: its remote controller drains the hold.
		managed = false
		if deps.cityResolved && deps.cityUsesManagedReconciler(cityPath) {
			if pokeErr = deps.pokeController(cityPath); controllerWillReconcile(cityPath, pokeErr) {
				// A controller will reconcile — metadata-only suspend: the operator
				// hold (the disposition's Suspend cell), which the reconciler drains.
				managed = true
				_, err := sessionFrontDoor(sessStore).OperatorSuspend(sessionID, deps.now())
				return err
			}
		}

		// Fallback: controller not running — direct suspend via worker handle.
		sp := deps.provider
		if sp == nil {
			var err error
			sp, err = newSessionProvider()
			if err != nil {
				return err
			}
		}
		handle, err := workerHandleForSessionWithConfig(cityPath, sessStore, sp, cfg, sessionID)
		if err != nil {
			return err
		}
		return handle.Stop(context.Background(), sessionActor(session.ActorOperator, cityPath))
	})
	op.finishErr(err)
	if err != nil {
		fmt.Fprintf(stderr, "gc session suspend: %s\n", sessionErrorText(err)) //nolint:errcheck // best-effort stderr
		return 1
	}
	if !managed {
		return emitSessionSuspendResult(stdout, stderr, asJSON, sessionID, "direct", op)
	}
	// Enqueue the held session to trigger an immediate reconcile. A worker site
	// has no controller to enqueue to; say so instead.
	if !noteWorkerSitePoke(stderr, "gc session suspend", pokeErr) {
		_ = sessionSuspendEnqueueController(cityPath, reconcilekey.Session(sessionID))
	}
	return emitSessionSuspendResult(stdout, stderr, asJSON, sessionID, "managed", op)
}

// emitSessionSuspendResult prints a suspend's success output. mode is managed
// or direct; a replay, which does not know which path ran, leaves it empty.
// A managed suspend has only recorded the hold: its output says the runtime
// stop is still pending, since the controller stops the runtime later.
func emitSessionSuspendResult(stdout, stderr io.Writer, asJSON bool, sessionID, mode string, op *cliOp) int {
	runtimeStop := ""
	switch mode {
	case "managed":
		runtimeStop = "pending"
	case "direct":
		runtimeStop = "done"
	}
	if asJSON {
		result := sessionActionResult{
			Action:      "suspend",
			SessionID:   sessionID,
			Mode:        mode,
			State:       "suspended",
			RuntimeStop: runtimeStop,
		}
		op.annotate(&result)
		if err := writeSessionActionJSON(stdout, result); err != nil {
			fmt.Fprintf(stderr, "gc session suspend: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		return 0
	}
	if runtimeStop == "pending" {
		fmt.Fprintf(stdout, "Session %s suspended; the controller stops its runtime when it drains the hold. Resume with: gc session wake %s\n", sessionID, sessionID) //nolint:errcheck // best-effort stdout
		return 0
	}
	fmt.Fprintf(stdout, "Session %s suspended. Resume with: gc session wake %s\n", sessionID, sessionID) //nolint:errcheck // best-effort stdout
	return 0
}

// newSessionCloseCmd creates the "gc session close <id-or-alias>" command.
func newSessionCloseCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	var key string
	cmd := &cobra.Command{
		Use:   "close <session-id-or-alias>",
		Short: "Close a session permanently",
		Long: `End a conversation. Stops the runtime if active and closes the bead.

Open and in-progress work assigned to the closed session (its ID or session
name) is released: it reopens unassigned on the route it carries, and work
with no route of its own takes the session's template as its route. Work whose
route no agent serves stays assigned to the closed session and is reported as
stranded (session.stranded_claims).

A still-configured named session keeps the work assigned to its configured
named identity and its runtime name: that work stays assigned, and the
controller creates the session again to serve it. Once the named session is
removed from config, a close releases that work too. To restart a named
session and keep the same session bead and its assignments, use gc session
kill.

Accepts a session ID (e.g., gc-42) or session alias (e.g., mayor). A rerun
with the same --key replays the close only when it names the session by its
ID: a closed session's alias no longer resolves to it, and once another
session holds the alias (a configured named session is created again under
its name), a rerun by the alias closes that session.`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdSessionClose(args, key, stdout, stderr, jsonOutput) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeSessionIDs,
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSONL")
	addOpKeyFlag(cmd, &key, cliOpKeyNoWithdrawnNote)
	return cmd
}

// configuredNamedSessionStableAddresses names the assignees a close of b
// leaves claimed: when b is a named-session bead whose identity and backing
// template are still configured, the controller re-materializes that
// identity under its configured runtime name, so work addressed to either
// still has an owner. The identity must name its [[named_session]] entry
// exactly: the re-materialized bead serves only the qualified form, so an
// identity that resolves only through the bare-name fallback keeps nothing.
// Any other bead, a removed identity's included, yields nil and its claims
// release as usual.
func configuredNamedSessionStableAddresses(b beads.Bead, cfg *config.City, cityName string) []string {
	if cfg == nil || !isNamedSessionBead(b) {
		return nil
	}
	identity := namedSessionIdentity(b)
	if identity == "" {
		return nil
	}
	spec, ok := findNamedSessionSpec(cfg, cityName, identity)
	if !ok || spec.Named.QualifiedName() != identity {
		return nil
	}
	addresses := []string{identity}
	if runtimeName := strings.TrimSpace(spec.SessionName); runtimeName != "" && runtimeName != identity {
		addresses = append(addresses, runtimeName)
	}
	return addresses
}

// cmdSessionClose is the CLI entry point for "gc session close", recorded
// under the op key key (empty mints one).
func cmdSessionClose(args []string, key string, stdout, stderr io.Writer, asJSON bool) int {
	store, code := openCityStore(stderr, "gc session close")
	if store == nil {
		return code
	}

	cityPath, cityErr := resolveCity()
	cfg, cfgErr := cliCityConfig(cityPath, cityErr, configWarnWriter(asJSON, stderr))
	// SURGICAL route: the session-class consumers (session-ID resolution, session
	// worker handle, session bead read) go through the session coordination-class
	// store for relocation-safety. The post-close work-release below
	// (unclaimWorkAssignedToRetiredSessionBeadVia) releases WORK-class beads
	// through the generic store and clears the session bead's claim back-channel
	// in sessStore.
	return doSessionClose(args[0], stdout, stderr, asJSON, sessionCloseDeps{
		opKey: key, cfg: cfg, cfgErr: cfgErr, cityPath: cityPath, cityResolved: cityErr == nil,
		store:     cliStores(cityPath, cliSessionStore(store, cfg, cityPath)).Sessions(),
		workStore: beads.WorkStore{Store: store},
	})
}

// sessionCloseDeps is what doSessionClose works with.
type sessionCloseDeps struct {
	opKey        string
	cfg          *config.City
	cfgErr       error
	cityPath     string
	cityResolved bool
	store        beads.SessionStore
	workStore    beads.WorkStore  // the city's work store, a leg of the work release
	provider     runtime.Provider // nil builds the configured one
}

// doSessionClose closes the session target names and releases the work it holds.
func doSessionClose(target string, stdout, stderr io.Writer, asJSON bool, deps sessionCloseDeps) int {
	cityPath, cfg, sessStore := deps.cityPath, deps.cfg, deps.store
	sessionID, err := resolveSessionIDWithConfig(cityPath, cfg, sessStore, target)
	if err != nil {
		fmt.Fprintf(stderr, "gc session close: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	sp := deps.provider
	if sp == nil {
		sp, err = newSessionProvider()
		if err != nil {
			fmt.Fprintf(stderr, "gc session close: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
	}
	handle, err := workerHandleForSessionWithConfig(cityPath, sessStore, sp, cfg, sessionID)
	if err != nil {
		fmt.Fprintf(stderr, "gc session close: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// Capture the session bead state BEFORE close so we have its assignment
	// identifiers (session_name, alias, etc.) for the post-close work-release
	// pass. Lookup is best-effort: if the session bead is already missing we
	// fall back to a synthetic shell carrying only the resolved session ID.
	closedSessionBead, sessionBeadErr := sessStore.Get(sessionID)
	if sessionBeadErr != nil {
		closedSessionBead = beads.Bead{ID: sessionID}
	}
	// Without the config no claim's route can be judged, so the close could
	// release none of the session's claims: refuse while it holds any, rather
	// than strand them all. A session holding none closes.
	if deps.cityResolved && cfg == nil {
		scope := releaseScopeOwn(closedSessionBead)
		legs := workLegsFromCensus(cityPath, nil, cityWorkLegOf(deps.workStore), nil)
		if holds, err := seatWorkFor(legs, scope).has(seatWorkQuery{scope: scope, statuses: seatWorkStatuses}); holds || err != nil {
			fmt.Fprintf(stderr, "gc session close: city config did not load (%v); refusing to close %s while it holds claims: they could not be released\n", deps.cfgErr, sessionID) //nolint:errcheck // best-effort stderr
			return 1
		}
	}

	// The close op is proposed after the front-door refusal above, before the
	// close writes the row.
	op, start := startCLIOp(cfg, sessStore, cliOpRequest{
		verb: "gc session close", kind: opjournal.KindClose, key: deps.opKey, conversation: sessionID,
		cfgErr: deps.cfgErr, asJSON: asJSON, stdout: stdout, stderr: stderr,
	})
	switch start {
	case cliOpRefused:
		return 1
	case cliOpReplayed:
		return emitSessionCloseResult(stdout, stderr, asJSON, sessionID, 0, op)
	}
	defer op.end()
	// A round that fails after canceling waits still returns their nudges, and
	// the next round no longer finds those waits, so the nudges accumulate.
	var waitNudgeIDs []string
	var retry sessionConflictRetry
	err = retry.do(func() error {
		closeResult, err := handle.CloseDetailed(context.Background(), sessionActor(session.ActorOperator, cityPath))
		waitNudgeIDs = append(waitNudgeIDs, closeResult.WaitNudgeIDs...)
		return err
	})
	if err != nil {
		op.finishErr(err)
		fmt.Fprintf(stderr, "gc session close: %s\n", sessionErrorText(err)) //nolint:errcheck // best-effort stderr
		return 1
	}
	if deps.cityResolved {
		if err := withdrawQueuedWaitNudges(cityPath, waitNudgeIDs); err != nil {
			fmt.Fprintf(stderr, "gc session close: warning: withdrawing queued wait nudges: %v\n", err) //nolint:errcheck // best-effort stderr
		}
	}

	// Release any work beads still assigned to the closed session so the
	// pool scale-check picks up the freed demand on the next reconcile tick.
	// Each Update fires the bd on_update hook, which emits a bead.updated
	// event the supervisor's CachingStore absorbs — the cache-update event
	// the close path was previously missing (gastownhall/gascity#2625).
	//
	// The legs are the city's work legs over the work store this command
	// opened: claim-time class routing (claim_class_route.go) can leave an
	// in_progress assignee in the graph binding, which is a leg of the plan,
	// and a city that relocates nothing still reads one store.
	var rigStores map[string]beads.Store
	if deps.cityResolved && cfg != nil {
		rigStores = buildStandaloneRigStoresWithConfig(cfg, cityPath, stderr)
	}
	// The session bead lives in the sessions-class store (sessStore), which on a
	// split city is not the work store the sweep leads with; the claim
	// back-channel must be cleared where the session bead actually is.
	// A routeless claim takes the seat's own route, as every controller-side
	// retirement gives it; a claim no lane serves stays on the closed row and
	// raises session.stranded_claims, which the controller's detector repeats.
	// Work addressed to a still-configured named session's stable addresses
	// is left untouched: the identity's next session serves it.
	legs := workLegsFromCensus(cityPath, cfg, cityWorkLegOf(deps.workStore), rigStores)
	preserve := configuredNamedSessionStableAddresses(closedSessionBead, cfg, loadedCityName(cfg, cityPath))
	out := unclaimWorkAssignedToRetiredSessionBeadVia(legs, sessStore, closedSessionBead, retiredSessionFallbackRoute(closedSessionBead), preserve, stderr)
	if deps.cityResolved {
		strand(&strandedClaimAlerts{rec: openCityRecorderAt(cityPath, stderr)}, releaseSeatOfBead(closedSessionBead), "manual", out, time.Now(), stderr)
	}

	// The op closes once the close's cleanup ran: a run killed before here
	// leaves the op to the sweeper, and a same-key rerun is not told the
	// cleanup happened.
	op.finishErr(nil)
	op.noteReplayByID(target)
	return emitSessionCloseResult(stdout, stderr, asJSON, sessionID, len(waitNudgeIDs), op)
}

// emitSessionCloseResult prints a close's success output, a replay's included.
func emitSessionCloseResult(stdout, stderr io.Writer, asJSON bool, sessionID string, withdrawn int, op *cliOp) int {
	if asJSON {
		result := sessionActionResult{
			Action:              "close",
			SessionID:           sessionID,
			State:               "closed",
			WaitNudgesWithdrawn: withdrawn,
		}
		op.annotate(&result)
		if err := writeSessionActionJSON(stdout, result); err != nil {
			fmt.Fprintf(stderr, "gc session close: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		return 0
	}
	fmt.Fprintf(stdout, "Session %s closed.\n", sessionID) //nolint:errcheck // best-effort stdout
	return 0
}

// newSessionRenameCmd creates the "gc session rename <id-or-alias> <title>" command.
func newSessionRenameCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "rename <session-id-or-alias> <title>",
		Short: "Rename a session",
		Args:  cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdSessionRename(args, stdout, stderr, jsonOutput) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeSessionIDs,
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSONL")
	return cmd
}

// cmdSessionRename is the CLI entry point for "gc session rename".
func cmdSessionRename(args []string, stdout, stderr io.Writer, jsonOutput ...bool) int {
	asJSON := sessionJSONRequested(jsonOutput)
	title := args[1]
	if err := session.ValidateTitle(title); err != nil {
		fmt.Fprintf(stderr, "gc session rename: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	store, code := openCityStore(stderr, "gc session rename")
	if store == nil {
		return code
	}

	cityPath, err := resolveCity()
	var cfg *config.City
	if err == nil {
		cfg, _ = loadCityConfig(cityPath, configWarnWriter(sessionJSONRequested(jsonOutput), stderr))
	}
	// Both store consumers here are session-class (session-ID resolution + session
	// worker handle), so route the whole flow through the session coordination-class
	// store for relocation-safety.
	sessStore := cliSessionStore(store, cfg, cityPath)
	sessionID, err := resolveSessionIDWithConfig(cityPath, cfg, sessStore, args[0])
	if err != nil {
		fmt.Fprintf(stderr, "gc session rename: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	sp, err := newSessionProvider()
	if err != nil {
		fmt.Fprintf(stderr, "gc session rename: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	handle, err := workerHandleForSessionWithConfig(cityPath, sessStore, sp, cfg, sessionID)
	if err != nil {
		fmt.Fprintf(stderr, "gc session rename: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := handle.Rename(context.Background(), title); err != nil {
		fmt.Fprintf(stderr, "gc session rename: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	if asJSON {
		if err := writeSessionActionJSON(stdout, sessionActionResult{
			Action:    "rename",
			SessionID: sessionID,
			Title:     title,
		}); err != nil {
			fmt.Fprintf(stderr, "gc session rename: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		return 0
	}
	fmt.Fprintf(stdout, "Session %s renamed to %q.\n", sessionID, title) //nolint:errcheck // best-effort stdout
	return 0
}

// newSessionPruneCmd creates the "gc session prune" command.
func newSessionPruneCmd(stdout, stderr io.Writer) *cobra.Command {
	var beforeStr string
	var statesStr string
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "prune",
		Short: "Close old dormant sessions",
		Long: `Close dormant sessions older than a given age. By default only
suspended sessions are affected — active sessions are never pruned. Pass
--state to opt asleep or drained sessions into the same cleanup pass; multiple
states may be comma-separated.`,
		Example: `  gc session prune --before 7d
  gc session prune --before 24h
  gc session prune --state asleep,suspended,drained --before 1h`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if cmdSessionPrune(beforeStr, statesStr, stdout, stderr, jsonOutput) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&beforeStr, "before", "7d", "prune sessions older than this duration (e.g., 7d, 24h)")
	cmd.Flags().StringVar(&statesStr, "state", "suspended", "comma-separated states to prune (suspended, asleep, drained)")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSONL")
	return cmd
}

// cmdSessionPrune is the CLI entry point for "gc session prune".
func cmdSessionPrune(beforeStr, statesStr string, stdout, stderr io.Writer, jsonOutput ...bool) int {
	asJSON := sessionJSONRequested(jsonOutput)
	dur, err := parsePruneDuration(beforeStr)
	if err != nil {
		fmt.Fprintf(stderr, "gc session prune: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	states, err := parsePruneStates(statesStr)
	if err != nil {
		fmt.Fprintf(stderr, "gc session prune: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	store, code := openCityStore(stderr, "gc session prune")
	if store == nil {
		return code
	}

	// The session catalog and prune are session-class, so route through the
	// session coordination-class store for relocation-safety. cityPath/cfg are
	// resolved here (best-effort, no pack refresh) to key the class store and are
	// reused below to withdraw queued wait nudges after the prune.
	cityPath, cityErr := resolveCity()
	var cfg *config.City
	if cityErr == nil {
		cfg, _ = loadCityConfigWithoutBuiltinPackRefresh(cityPath, io.Discard)
	}
	sessStore := cliSessionStore(store, cfg, cityPath)

	sp, err := newSessionProvider()
	if err != nil {
		fmt.Fprintf(stderr, "gc session prune: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	catalog, err := workerSessionCatalogWithConfig("", sessStore, sp, nil)
	if err != nil {
		fmt.Fprintf(stderr, "gc session prune: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	cutoff := time.Now().Add(-dur)
	result, err := catalog.PruneBefore(cutoff, states...)
	if err != nil {
		fmt.Fprintf(stderr, "gc session prune: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if cityErr == nil {
		if err := withdrawQueuedWaitNudges(cityPath, result.WaitNudgeIDs); err != nil {
			fmt.Fprintf(stderr, "gc session prune: warning: withdrawing queued wait nudges: %v\n", err) //nolint:errcheck // best-effort stderr
		}
	}

	if asJSON {
		if err := writeSessionActionJSON(stdout, sessionActionResult{
			Action: "prune",
			Count:  &result.Count,
			Before: beforeStr,
			Cutoff: cutoff.UTC().Format(time.RFC3339),
			State:  formatPruneStates(states),
		}); err != nil {
			fmt.Fprintf(stderr, "gc session prune: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		return 0
	}
	if result.Count == 0 {
		fmt.Fprintln(stdout, "No sessions to prune.") //nolint:errcheck // best-effort stdout
	} else {
		fmt.Fprintf(stdout, "Pruned %d session(s).\n", result.Count) //nolint:errcheck // best-effort stdout
	}
	return 0
}

// parsePruneStates parses a comma-separated list of session state names
// for `gc session prune --state`. Only terminal-dormant states are accepted
// (suspended, asleep, drained) — active or in-flight states are rejected to
// keep the prune pass safe.
func parsePruneStates(s string) ([]worker.SessionState, error) {
	if strings.TrimSpace(s) == "" {
		return nil, fmt.Errorf("--state must not be empty")
	}
	seen := map[worker.SessionState]struct{}{}
	var out []worker.SessionState
	for _, raw := range strings.Split(s, ",") {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		var st worker.SessionState
		switch name {
		case string(worker.SessionStateSuspended):
			st = worker.SessionStateSuspended
		case string(worker.SessionStateAsleep):
			st = worker.SessionStateAsleep
		case string(worker.SessionStateDrained):
			st = worker.SessionStateDrained
		default:
			return nil, fmt.Errorf("unsupported state %q (allowed: suspended, asleep, drained)", name)
		}
		if _, dup := seen[st]; dup {
			continue
		}
		seen[st] = struct{}{}
		out = append(out, st)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("--state must list at least one state")
	}
	return out, nil
}

func formatPruneStates(states []worker.SessionState) string {
	names := make([]string, 0, len(states))
	for _, state := range states {
		names = append(names, string(state))
	}
	return strings.Join(names, ",")
}

// parsePruneDuration parses a duration string like "7d", "24h", "30m".
// Extends time.ParseDuration with support for "d" (days).
// Rejects negative and zero durations.
func parsePruneDuration(s string) (time.Duration, error) {
	var dur time.Duration
	if strings.HasSuffix(s, "d") {
		numStr := strings.TrimSuffix(s, "d")
		n, err := strconv.Atoi(numStr)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		if n <= 0 {
			return 0, fmt.Errorf("duration must be positive, got %q", s)
		}
		dur = time.Duration(n) * 24 * time.Hour
	} else {
		var err error
		dur, err = time.ParseDuration(s)
		if err != nil {
			return 0, err
		}
		if dur <= 0 {
			return 0, fmt.Errorf("duration must be positive, got %q", s)
		}
	}
	return dur, nil
}

// newSessionPeekCmd creates the "gc session peek <id-or-alias>" command.
func newSessionPeekCmd(stdout, stderr io.Writer) *cobra.Command {
	var lines int
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "peek <session-id-or-alias>",
		Short: "View session output without attaching",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdSessionPeek(args, lines, jsonOutput, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeSessionIDs,
	}
	cmd.Flags().IntVar(&lines, "lines", 50, "number of lines to capture")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSONL result")
	return cmd
}

type sessionPeekJSONResult struct {
	SchemaVersion string `json:"schema_version"`
	SessionID     string `json:"session_id"`
	Target        string `json:"target"`
	Lines         int    `json:"lines"`
	LineCount     int    `json:"line_count"`
	Output        string `json:"output"`
}

// sessionPeekAPIClient returns (client, "") when the API path is available,
// or (nil, reason) when the caller should fall back. Indirected through a
// var so tests can inject one.
var sessionPeekAPIClient = func(cityPath string) (*api.Client, string) {
	if c := apiClient(cityPath); c != nil {
		return c, ""
	}
	return nil, apiClientFallbackReason(cityPath)
}

// routeSessionPeek dispatches `session peek` to the supervisor API when a
// controller is up; otherwise falls back to the local runtime provider.
// Emits exactly one route=... log line per exit path (gated on GC_DEBUG).
// The API path asks the server for gc session peek's own contract
// (Client.PeekSession), so it resolves, peeks and refuses what the local
// path does, with the same message; fallback resolves locally via
// resolveSessionIDWithConfig.
func routeSessionPeek(_, target string, lines int, c *api.Client, nilReason string, jsonOutput bool, stdout, stderr io.Writer) int {
	const cmdName = "session peek"
	if c != nil {
		cr, err := c.PeekSession(target, lines)
		if err == nil {
			logRoute(stderr, cmdName, "api", "")
			return renderSessionPeekFromAPI(cr, target, lines, jsonOutput, stdout, stderr)
		}
		if !api.ShouldFallbackForRead(c, err) {
			logRoute(stderr, cmdName, "api", "error")
			fmt.Fprintf(stderr, "gc session peek: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		logRoute(stderr, cmdName, "fallback", api.FallbackReason(c, err))
	} else {
		logRoute(stderr, cmdName, "fallback", nilReason)
	}
	return doSessionPeekFallback(target, lines, jsonOutput, stdout, stderr)
}

// renderSessionPeekFromAPI writes the API-sourced peek output to stdout.
// Matches the fallback path's text output semantics: trailing newline if the
// preview doesn't already end in one. It prints no cache-age footer because
// the server reads pane output live from the runtime, not from the bead cache.
func renderSessionPeekFromAPI(cr api.CachedRead[api.SessionView], target string, lines int, jsonOutput bool, stdout, stderr io.Writer) int {
	output := cr.Body.LastOutput
	if jsonOutput {
		if err := writeCLIJSONLine(stdout, sessionPeekJSONResult{
			SchemaVersion: "1",
			SessionID:     cr.Body.ID,
			Target:        target,
			Lines:         lines,
			LineCount:     outputLineCount(output),
			Output:        output,
		}); err != nil {
			fmt.Fprintf(stderr, "gc session peek: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		return 0
	}
	fmt.Fprint(stdout, output) //nolint:errcheck // best-effort stdout
	if !strings.HasSuffix(output, "\n") {
		fmt.Fprintln(stdout) //nolint:errcheck // best-effort stdout
	}
	return 0
}

// cmdSessionPeek is the CLI entry point for "gc session peek". It routes
// through the supervisor API when a controller is up and falls back to the
// local runtime provider otherwise.
func cmdSessionPeek(args []string, lines int, jsonOutput bool, stdout, stderr io.Writer) int {
	return routeReadCmd("session peek", stderr, sessionPeekAPIClient, func(cityPath string, c *api.Client, nilReason string) int {
		return routeSessionPeek(cityPath, args[0], lines, c, nilReason, jsonOutput, stdout, stderr)
	})
}

// doSessionPeekFallback is the direct runtime-provider path for
// "gc session peek".
func doSessionPeekFallback(target string, lines int, jsonOutput bool, stdout, stderr io.Writer) int {
	store, code := openCityStore(stderr, "gc session peek")
	if store == nil {
		return code
	}

	cityPath, err := resolveCity()
	var cfg *config.City
	if err == nil {
		cfg, _ = loadCityConfig(cityPath, configWarnWriter(jsonOutput, stderr))
	}
	// Both store consumers here are session-class (session-ID resolution + session
	// worker handle), so route the whole flow through the session coordination-class
	// store for relocation-safety.
	sessStore := cliSessionStore(store, cfg, cityPath)
	sessionID, err := resolveSessionIDWithConfig(cityPath, cfg, sessStore, target)
	if err != nil {
		fmt.Fprintf(stderr, "gc session peek: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	sp, err := newSessionProvider()
	if err != nil {
		fmt.Fprintf(stderr, "gc session peek: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	handle, err := workerHandleForSessionWithConfig(cityPath, sessStore, sp, cfg, sessionID)
	if err != nil {
		fmt.Fprintf(stderr, "gc session peek: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	output, err := handle.Peek(context.Background(), lines)
	if err != nil {
		fmt.Fprintf(stderr, "gc session peek: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	if jsonOutput {
		if err := writeCLIJSONLine(stdout, sessionPeekJSONResult{
			SchemaVersion: "1",
			SessionID:     sessionID,
			Target:        target,
			Lines:         lines,
			LineCount:     outputLineCount(output),
			Output:        output,
		}); err != nil {
			fmt.Fprintf(stderr, "gc session peek: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		return 0
	}

	fmt.Fprint(stdout, output) //nolint:errcheck // best-effort stdout
	if !strings.HasSuffix(output, "\n") {
		fmt.Fprintln(stdout) //nolint:errcheck // best-effort stdout
	}
	return 0
}

func outputLineCount(output string) int {
	if output == "" {
		return 0
	}
	count := strings.Count(output, "\n")
	if !strings.HasSuffix(output, "\n") {
		count++
	}
	return count
}

// newSessionKillCmd creates the "gc session kill <id-or-alias>" command.
func newSessionKillCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOutput bool
	var force bool
	var key string
	cmd := &cobra.Command{
		Use:   "kill <session-id-or-alias>",
		Short: "Force-kill session runtime",
		Long: `Force-kill the runtime process for a session without discarding its work.

The kill syncs the session's lifecycle state to asleep and pokes the controller,
so the reconciler observes the dead process promptly and restarts the session
according to its lifecycle rules. This keeps Gas City bead continuity: hooks,
assignments, and work still point at the same session bead. If the provider has
resume metadata, Gas City may attempt provider resume, but
provider conversation continuity is not guaranteed; confirm it with the agent or
provider after restart.

An idle pool seat (no started work and no ready work) is replaced: the
reconciler releases the routed work it had not started so another seat can
pick it up, closes it, and the pool starts a fresh seat in its slot. A pool seat holding started or ready work
restarts in place on its bead; while its started work is blocked, it holds its
slot asleep. A task assigned directly to the seat with no route is kept, not
released, and the seat holds its slot until that task is ready.

With --key, a rerun after the controller restarted the session under the same
ID reports the first kill, noting the restart, instead of killing the new run.
A pool seat replaced as above is a new session with a new ID, though it may
keep the killed seat's alias: a rerun must name the killed session by its ID,
since by the alias it would kill the replacement.

While the ops.lifecycle gate is require, a kill whose session row cannot be
read, or names no session generation, is refused (op_journal_unavailable,
naming unreadable_target and the read error, or no_generation) and nothing is
killed. At auto, or with GC_OPS_LIFECYCLE=auto set to break glass, it runs the
best-effort kill unrecorded.

A recorded kill (the gate at auto or require) names the session generation it
read before taking the session's runtime lease. If a start runs while it waits
for that lease, the kill stops nothing and exits 1, its op closed
failed{refused:target_moved}: rerun it without --key to kill the new run. A
rerun with the same --key replays that failure, noting the restart.

Accepts a session ID (e.g., gc-42) or session alias (e.g., mayor).`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdSessionKillWithForce(args, key, stdout, stderr, jsonOutput, force) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeSessionIDs,
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "emit JSONL")
	cmd.Flags().BoolVar(&force, "force", false, "destroy a session even when it has live background subagents, or past a hung holder of its runtime lease whose record expired")
	addOpKeyFlag(cmd, &key, cliOpKeyRestartedNote)
	return cmd
}

// sessionKillPokeController is a mutable global test seam over enqueueController.
// Tests that swap it MUST NOT call t.Parallel().
var sessionKillPokeController = enqueueController

// cmdSessionKill is the CLI entry point for "gc session kill".
func cmdSessionKill(args []string, stdout, stderr io.Writer) int {
	return cmdSessionKillWithForce(args, "", stdout, stderr, false, false)
}

// cmdSessionKillWithForce is "gc session kill" recorded under the op key key
// (empty mints one). --force is an execution option outside the op's digest:
// a key reused with another --force replays the first run.
func cmdSessionKillWithForce(args []string, key string, stdout, stderr io.Writer, asJSON, force bool) int {
	store, code := openCityStore(stderr, "gc session kill")
	if store == nil {
		return code
	}

	cityPath, cityErr := resolveCity()
	cfg, cfgErr := cliCityConfig(cityPath, cityErr, configWarnWriter(asJSON, stderr))
	// Every store consumer here is session-class (session-ID resolution, session
	// bead read, session worker handle, circuit-breaker clear, asleep sync), so
	// route the whole flow through the session coordination-class store for
	// relocation-safety.
	sessStore := cliSessionStore(store, cfg, cityPath)
	sessionID, err := resolveSessionIDWithConfig(cityPath, cfg, sessStore, args[0])
	if err != nil {
		fmt.Fprintf(stderr, "gc session kill: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	sp, err := newSessionProvider()
	if err != nil {
		fmt.Fprintf(stderr, "gc session kill: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// Best-effort session read via the session front door (relocation-safe: the
	// generic sessStore is already the session-class store). Unlike the raw
	// sessStore.Get, the front-door Get wraps "loading session %q", returns
	// ErrSessionNotFound for a present-but-non-session bead, and rejects beads
	// failing IsSessionBeadOrRepairable. That stricter rejection must NOT abort a
	// kill the raw path would have attempted: a missing / damaged-past-repair /
	// foreign target lands in the same best-effort branch below (empty identity,
	// runtime treated as active, proceed to handle.Kill) that beadErr != nil used.
	info, infoErr := sessionFrontDoor(sessStore).Get(sessionID)

	handle, err := sessionKillHandle(cityPath, sessStore, sp, cfg, sessionID)
	if err != nil {
		fmt.Fprintf(stderr, "gc session kill: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	// The kill is worker.OperatorKill, the same protocol the API's session
	// kill runs: the live-subagent refusal (--force overrides it), the runtime
	// lease held from the fence write through the stop and the asleep sync
	// (I-LEASE; a controller mid-start keeps it for up to
	// RuntimeLeaseOperatorWait, after which the kill fails retryably, O3, and
	// --force also overrides a hung holder of the flock whose record expired),
	// the kill fence recorded BEFORE the runtime is torn down (stopping first
	// let a controller tick read the kill as a crash), the named-session
	// circuit-breaker clear, the controller poke after the lease ends, and
	// session.stopped with the stop metric. A closed row has no fence and no
	// lifecycle to sync: the kill only stops whatever runtime it left behind.
	// Its warnings are this command's.
	//
	// The kill op (DES-O0API §8.4) is scoped to the generation the row
	// already loaded names, and proposed after the live-subagent refusal,
	// before the lease and the fence (Admit). A row that did not read, or read
	// with no generation, is not recordable. A recorded kill stops only the
	// generation its op is scoped to: a start that ran while the kill waited
	// for the lease has made another run, which the kill refuses (Check)
	// rather than stop under an op that does not name it. The op closes only
	// after the lease is released, so no op store write runs under it.
	scope, unrecordable, unrecordableErr := cliOpSessionScope(info, infoErr)
	var unreplayed []string
	if force {
		unreplayed = []string{"--force"}
	}
	var (
		op                             *cliOp
		start                          cliOpStart
		leaseErr, scopeErr, breakerErr error
	)
	_, killErr := worker.OperatorKill(context.Background(), worker.OperatorKillRequest{
		SessionID: sessionID,
		Handle:    handle,
		Info:      info,
		InfoErr:   infoErr,
		By:        sessionActor(session.ActorOperator, cityPath),
		Force:     force,
		LiveSubagents: func(ctx context.Context) ([]worker.InFlightSubagent, error) {
			guard, err := workerHandleForSessionTargetWithConfig(cityPath, sessStore, sp, cfg, sessionID)
			if err != nil {
				return nil, err
			}
			return liveSubagentsForKill(ctx, guard)
		},
		Admit: func() error {
			op, start = startCLIOp(cfg, sessStore, cliOpRequest{
				verb: "gc session kill", kind: opjournal.KindKill, key: key, conversation: sessionID,
				scope: scope, unrecordable: unrecordable, unrecordableErr: unrecordableErr, cfgErr: cfgErr, unreplayed: unreplayed,
				asJSON: asJSON, stdout: stdout, stderr: stderr,
			})
			if start == cliOpRefused || start == cliOpReplayed {
				return errSessionKillOpAnswered
			}
			return nil
		},
		Lease: func(ctx context.Context, force bool) (*session.RuntimeLease, bool, error) {
			req := session.RuntimeLeaseRequest{City: cityPath, Name: info.SessionName, ID: sessionID, TTL: session.RuntimeLeaseTTLFor(cfg)}
			lease, overridden, err := killRuntimeLease(ctx, sessionFrontDoor(sessStore), req, force, stderr)
			leaseErr = err
			return lease, overridden, err
		},
		Check: func() error {
			scopeErr = op.killScopeMoved(sessionFrontDoor(sessStore), sessionID)
			return scopeErr
		},
		ResetCircuitBreaker: func(identity string) error {
			breakerErr = resetSessionCircuitBreakerAfterExplicitKill(cityPath, sessStore, sessionID, identity)
			return breakerErr
		},
		Settled: func(res worker.OperatorKillResult) {
			outcome := sessionVerbSentinels.SyncResult(opjournal.KindKill, nil, true).Outcome
			if res.AlreadyInactive {
				// The runtime was already gone: nothing was killed.
				outcome = opjournal.Outcome{Arm: opjournal.ArmSkipped, Reason: opjournal.ReasonNotNeeded}
			}
			op.finishOutcome(outcome)
		},
		Poke: func() error { return sessionKillPokeController(cityPath, reconcilekey.Session(sessionID)) },
		// Use the resolved session ID as the canonical Subject for event
		// consumers. This ensures a stable key regardless of how the user
		// specified the target (session ID or alias). The recorder opens only
		// once the kill has landed, as it did before the kill moved.
		Recorder:   lazyRecorder(func() events.Recorder { return openCityRecorder(stderr) }),
		EventActor: eventActor(),
		RecordStop: func() { recordSessionKillStop(info, infoErr, cfg) },
		Warn:       func(msg string) { fmt.Fprintf(stderr, "gc session kill: warning: %s\n", msg) }, //nolint:errcheck // best-effort stderr
		Now:        time.Now,
	})
	var refused *worker.LiveSubagentsError
	switch {
	case errors.Is(killErr, errSessionKillOpAnswered) && start == cliOpReplayed:
		return emitSessionKillResult(stdout, stderr, asJSON, sessionID, op)
	case errors.Is(killErr, errSessionKillOpAnswered):
		return 1
	case errors.As(killErr, &refused):
		printLiveSubagentRefusal("gc session kill", refused.Subagents, refused.At, stderr)
		return 1
	}
	defer op.end()
	if killErr != nil {
		// OperatorKill released the lease before it returned.
		switch {
		case leaseErr != nil:
			op.finishErr(leaseErr)
		case scopeErr != nil:
			op.finishOutcome(cliOpRefusedOutcome(cliOpRefusedTargetMoved))
		case breakerErr != nil:
			op.finishErr(breakerErr)
		default:
			op.finishOutcome(cliOpKillFailure(killErr))
		}
		// An unknown-state row's refusal names what releases it: there is no
		// runtime to kill, and only `gc session close` frees the row (issue
		// #1497). The kill itself, its exit code and its outcome are
		// unchanged.
		killReport := killErr.Error()
		if infoErr == nil && errors.Is(killErr, session.ErrSessionInactive) {
			if why := unknownStateRefusal(info); why != "" {
				killReport += "; " + why
			}
		}
		fmt.Fprintf(stderr, "gc session kill: %s\n", killReport) //nolint:errcheck // best-effort stderr
		return 1
	}
	return emitSessionKillResult(stdout, stderr, asJSON, sessionID, op)
}

// errSessionKillOpAnswered ends gc session kill's OperatorKill once its op's
// start refused the kill or replayed an earlier one: nothing more runs.
var errSessionKillOpAnswered = errors.New("gc session kill: answered by its op")

// emitSessionKillResult prints a kill's success output, a replay's included.
func emitSessionKillResult(stdout, stderr io.Writer, asJSON bool, sessionID string, op *cliOp) int {
	if asJSON {
		result := sessionActionResult{
			Action:    "kill",
			SessionID: sessionID,
		}
		op.annotate(&result)
		if err := writeSessionActionJSON(stdout, result); err != nil {
			fmt.Fprintf(stderr, "gc session kill: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		return 0
	}
	fmt.Fprintf(stdout, "Session %s killed.\n", sessionID) //nolint:errcheck // best-effort stdout
	return 0
}

// recordSessionKillStop records gc.agent.stops.total for a manual
// "gc session kill", beside the SessionStopped emission. The metric reason is
// "killed" to match the adjacent SessionStopped event payload so operators can
// distinguish a manual kill from an ordinary stop. Skip-on-unknown: when the
// session bead failed to load (or carries no bounded session name) nothing is
// recorded — an unknown identity must not become a garbage metric label.
// Purely observational: it never influences control flow or the exit code.
func recordSessionKillStop(info session.Info, beadErr error, cfg *config.City) {
	if beadErr != nil {
		return
	}
	sessionName := strings.TrimSpace(info.SessionNameMetadata)
	if sessionName == "" {
		return
	}
	telemetry.RecordAgentStop(context.Background(), sessionName, sessionAgentMetricIdentityInfo(info, cfg), "killed", nil)
}

// killRuntimeLease is session.KillRuntimeLease for `gc session kill`: it
// waits through sessionKillWaitLease, and its warning goes to stderr.
func killRuntimeLease(ctx context.Context, front *session.Store, req session.RuntimeLeaseRequest, force bool, stderr io.Writer) (lease *session.RuntimeLease, overridden bool, err error) {
	return session.KillRuntimeLease(ctx, front, req, force, sessionKillWaitLease, func(msg string) {
		fmt.Fprintf(stderr, "gc session kill: warning: %s\n", msg) //nolint:errcheck // best-effort stderr
	})
}

// lazyRecorder opens its recorder on the first Record, so a command whose
// event is conditional opens the city's event log only when it records.
type lazyRecorder func() events.Recorder

func (open lazyRecorder) Record(e events.Event) { open().Record(e) }

// sessionKillHandle builds the worker handle `gc session kill` stops through.
// A var so a test can hand the command a handle that cannot fence the kill.
var sessionKillHandle = workerHandleForSessionWithConfig

// sessionKillWaitLease waits for the runtime lease `gc session kill` takes. A
// var so a test can finish a start that holds the lease while the kill waits.
var sessionKillWaitLease = session.WaitOperatorRuntimeLease

// newSessionNudgeCmd creates the "gc session nudge <id-or-alias> <message>" command.
func newSessionNudgeCmd(stdout, stderr io.Writer) *cobra.Command {
	var delivery, key string
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "nudge <id-or-alias> <message...>",
		Short: "Send a text message to a running session",
		Long: `Send text input to a running session via the runtime provider.

The message is delivered as text content to the session's input. This is
equivalent to typing the message into the session's terminal.

Accepts a session ID or session alias. Multi-word messages are
joined automatically.

When [ops] authoritative lists message, a nudge to a session a conversation
lane can type into is recorded as a lane op instead. wait-idle delivers it
as a prompt at an idle boundary only, never into a running turn. immediate
delivers it as a prompt at an idle boundary or, when the session's runtime
can steer, into its running turn; a busy session whose runtime cannot steer
gets it at the next boundary. queue delivers it as a notice at the next
boundary and never wakes the session. When this process can type into the
session, wait-idle and immediate deliver at once what their mode allows
now, with or without a running controller; otherwise the nudge is reported
queued, and the lane host serving the session delivers it as its mode
says. The [ops] content gate does not govern such a nudge, and one whose op
cannot be written is refused.`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			mode, err := parseNudgeDeliveryMode(delivery)
			if err != nil {
				fmt.Fprintf(stderr, "gc session nudge: %v\n", err) //nolint:errcheck // best-effort stderr
				return errExit
			}
			if cmdSessionNudge(args, mode, key, jsonOutput, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
		ValidArgsFunction: completeSessionIDs,
	}
	cmd.Flags().StringVar(&delivery, "delivery", string(nudgeDeliveryWaitIdle), "delivery mode: immediate, wait-idle, or queue")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "JSON output")
	cmd.Flags().StringVar(&key, "key", "", sessionNudgeKeyUsage)
	return cmd
}

// sessionNudgeKeyUsage is gc session nudge's --key help: the op journal also
// records the nudge when [ops] authoritative lists message. The lane and the
// legacy path record different policies for one nudge, so a key does not
// carry across a change to that list.
const sessionNudgeKeyUsage = "idempotency key: while the op journal records this command (its [ops] content gate is auto or require, or [ops] authoritative lists message), rerunning with the same key reports the first run's outcome instead of acting again, except across a change to whether [ops] authoritative lists message, which refuses the rerun as a different request; ignored otherwise (default: a new key each run)"

func parseSessionSubmitIntent(raw string) (session.SubmitIntent, error) {
	switch strings.TrimSpace(raw) {
	case "", string(session.SubmitIntentDefault):
		return session.SubmitIntentDefault, nil
	case "follow-up", string(session.SubmitIntentFollowUp):
		return session.SubmitIntentFollowUp, nil
	case "interrupt-now", string(session.SubmitIntentInterruptNow):
		return session.SubmitIntentInterruptNow, nil
	default:
		return "", fmt.Errorf("unknown submit intent %q (want default, follow_up, or interrupt_now)", raw)
	}
}

type sessionSubmitJSON struct {
	SchemaVersion string `json:"schema_version"`
	OK            bool   `json:"ok"`
	Target        string `json:"target"`
	Intent        string `json:"intent"`
	Queued        bool   `json:"queued"`
	Outcome       string `json:"outcome"`
	// OpID, Key and Replayed name the operation-journal op that backs the
	// run, when one does (DES-O0API §8.3).
	OpID     string `json:"op_id,omitempty"`
	Key      string `json:"key,omitempty"`
	Replayed bool   `json:"replayed,omitempty"`
}

// sessionSubmitAcceptedOutcome is the JSON outcome of a submit whose local
// legacy fallback found its op open under the API: the API accepted the
// message and delivers it. The lane path (message listed) never reports it:
// an open op there is queued, whoever wrote it.
const sessionSubmitAcceptedOutcome = "accepted"

// sessionSubmitOp names the op that backs a submit's success output.
type sessionSubmitOp struct {
	id, key  string
	replayed bool
}

// cmdSessionSubmit is the CLI entry point for "gc session submit". When the
// city's config lists message in [ops] authoritative it accepts the message
// as the API does, through lanesubmit.Accept (submitSessionLane,
// conversation_lane_submit.go): the API first, under --key or a minted key
// whatever ops.content says, then that acceptance locally under the same
// key when the call falls back.
//
// Otherwise it takes the legacy path, recorded under the op key key as a
// message op under the operator principal on both of its paths (DES-O0API
// §8.4). While ops.content records, the key (minted when key is empty) goes
// to the API as its Idempotency-Key, and the API records the op, or
// proposes it as a lane op when its lane host still executes message (W2: a
// rollback of [ops] authoritative before the controller restarts); a call
// that fails so the CLI falls back proposes the same op id locally: absent,
// it delivers (legacy:cli); closed, it reports that outcome; open under the
// API or its lane host, it reports the API accepted the message and exits
// 0, a lane op once the fallback has consumed the session's operator hold,
// as the API's resume: true does (resumeForAcceptedLaneOp), and exits 1
// when that resume fails. The gate is read from the city config before the
// API call, which that config load reports only as the warning that its
// [ops] gates were not read: the local path loads it again, as it always
// has, from the invocation's config memo. Under require the local path
// checks that the op journal can record before it resolves the target,
// which may materialize a named session's row.
func cmdSessionSubmit(args []string, intent session.SubmitIntent, key string, jsonOutput bool, stdout, stderr io.Writer) int {
	defer beginInvocationConfigMemo()()
	target := args[0]
	message := strings.Join(args[1:], " ")

	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "gc session submit: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if onWorkerSite(cityPath) {
		fmt.Fprintf(stderr, "gc session submit: %v\n", errWorkerSiteDeliveryNeedsController) //nolint:errcheck // best-effort stderr
		return 1
	}

	gateCfg, gateErr := loadCityConfig(cityPath, io.Discard)
	if gateErr == nil && cliLaneExecutesMessageAt(cityPath, gateCfg) {
		return submitSessionLane(&sessionSubmitLane{
			cityPath: cityPath, target: target, message: message, intent: intent, key: key,
			asJSON: jsonOutput, stdout: stdout, stderr: stderr,
		})
	}
	if gateErr != nil {
		gateCfg = nil
	}
	lanePolicy := lanesubmit.Policy(intent)
	op := newCLIOp(gateCfg, nil, cliOpRequest{
		verb: "gc session submit", kind: opjournal.KindMessage, key: key,
		payload: message, policy: lanesubmit.LegacyPolicy(intent),
		asOperator: true, acceptsAPIOp: true, lanePolicy: &lanePolicy, cfgErr: gateErr,
		asJSON: jsonOutput, stdout: stdout, stderr: stderr,
	})
	if op.recording() && key == "" {
		minted, err := legacyop.MintKey()
		if err != nil {
			fmt.Fprintf(stderr, "gc session submit: warning: minting an op key: %v; the API call carries none\n", err) //nolint:errcheck // best-effort stderr
		}
		op.req.presetKey = minted
	}

	if c := apiClient(cityPath); c != nil {
		// The key is the API's Idempotency-Key only while the gate records,
		// as --key is ignored when it is off.
		apiKey := ""
		if op.recording() {
			apiKey = op.requestKey()
		}
		if code, fallBack := submitViaAPI(c, target, message, intent, key, apiKey, jsonOutput, stdout, stderr); !fallBack {
			return code
		}
	}

	cfg, err := loadCityConfig(cityPath, configWarnWriter(jsonOutput, stderr))
	if err != nil {
		fmt.Fprintf(stderr, "gc session submit: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	store, code := openCityStore(stderr, "gc session submit")
	if store == nil {
		return code
	}
	// Both store consumers here are session-class (session-ID resolution + session
	// worker handle), so route the whole flow through the session coordination-class
	// store for relocation-safety.
	sessStore := cliSessionStore(store, cfg, cityPath)
	op.sessStore = sessStore
	if !op.preflight() {
		return 1
	}

	sessionID, err := resolveSessionIDMaterializingNamed(cityPath, cfg, sessStore, target, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "gc session submit: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	op.req.conversation = sessionID
	switch op.start() {
	case cliOpRefused:
		return 1
	case cliOpReplayed:
		id, k, replayed := op.jsonFields()
		return emitSessionSubmitResult(stdout, stderr, target, intent, op.replayedQueued(), jsonOutput, sessionSubmitOp{id: id, key: k, replayed: replayed})
	case cliOpAcceptedByAPI:
		if err := resumeForAcceptedLaneOp(sessStore, op.apiOp); err != nil {
			fmt.Fprintf(stderr, "gc session submit: resuming %s for op %s: %v (key %s)\n", target, op.apiOp.ID, err, op.requestKey()) //nolint:errcheck // best-effort stderr
			return 1
		}
		return emitSessionSubmitAccepted(stdout, stderr, target, intent, op.apiOp.ID, op.requestKey(), jsonOutput)
	}
	defer op.end()

	sp, err := newSessionProvider()
	if err != nil {
		op.finishMessage(false, err)
		fmt.Fprintf(stderr, "gc session submit: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := refuseSubmitStartingDeferredSession(cityPath, sessionFrontDoor(sessStore), sp, sessionID, intent); err != nil {
		op.finishMessage(false, err)
		fmt.Fprintf(stderr, "gc session submit: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	programShadowDecideFor(sessionID)
	handle, err := workerHandleForSessionWithConfig(cityPath, sessStore, sp, cfg, sessionID)
	if err != nil {
		op.finishMessage(false, err)
		fmt.Fprintf(stderr, "gc session submit: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	outcome, err := handle.Message(context.Background(), sessionActor(session.ActorOperator, cityPath), worker.MessageRequest{
		Text:     message,
		Delivery: workerDeliveryIntentForSubmitIntent(intent),
	})
	op.finishMessageInterrupted(outcome.Queued, err, outcome.Interrupt)
	if err != nil {
		fmt.Fprintf(stderr, "gc session submit: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	id, k, replayed := op.jsonFields()
	return emitSessionSubmitResult(stdout, stderr, target, intent, outcome.Queued, jsonOutput, sessionSubmitOp{id: id, key: k, replayed: replayed})
}

// submitViaAPI submits message to target through the API client c under
// apiKey ("" for none), key being --key, and reports the answer as gc session
// submit does on both of its paths. fallBack is true, having printed
// nothing, when the call failed so the command falls back to its local path
// (api.ShouldFallback); any other failure is reported, naming the key.
func submitViaAPI(c *api.Client, target, message string, intent session.SubmitIntent, key, apiKey string, jsonOutput bool, stdout, stderr io.Writer) (code int, fallBack bool) {
	resp, err := c.SubmitSessionWithKey(target, message, intent, apiKey)
	if err == nil {
		recorded := sessionSubmitOp{id: resp.OpID, replayed: resp.Replayed}
		if resp.OpID != "" {
			recorded.key = apiKey
		}
		if resp.Replayed {
			fmt.Fprintf(stderr, "gc session submit: replayed op %s; resume was not reapplied (outside the op's request)\n", resp.OpID) //nolint:errcheck // best-effort stderr
		}
		if key != "" && apiKey != "" && resp.OpID == "" && !resp.Replayed {
			fmt.Fprintf(stderr, "gc session submit: warning: --key not recorded (the API ran the message without recording an op), so a rerun acts again\n") //nolint:errcheck // best-effort stderr
		}
		return emitSessionSubmitResult(stdout, stderr, target, intent, resp.Queued, jsonOutput, recorded), false
	}
	if api.ShouldFallback(c, err) {
		return 0, true
	}
	if apiKey != "" {
		fmt.Fprintf(stderr, "gc session submit: %v (key %s)\n", err, apiKey) //nolint:errcheck // best-effort stderr
		return 1, false
	}
	fmt.Fprintf(stderr, "gc session submit: %v\n", err) //nolint:errcheck // best-effort stderr
	return 1, false
}

// resumeForAcceptedLaneOp is the resume: true that gc session submit sends
// with every API call, run for a fallback that found its op, apiOp, open
// under the API's lane host. The API consumes the session's operator hold
// only once it has proposed the op (api.acceptMessageLane), so a request
// that died between the two left the op waiting on the hold: the fallback
// consumes it now, as the API's same-key retry would. Like that retry, it
// consumes only a hold stamped by the op's proposal (its created_at):
// session.Store.ResumeHeld writes nothing once that hold is gone, and a
// hold the operator placed while the message waits stands. An op the API
// recorded for its own delivery (legacy:api) resumes in that delivery, so
// it is left alone. It runs only on the legacy path, in W2 (the CLI's config
// no longer lists message while the controller's latched lane host still
// executes it); with message listed lanesubmit.Accept resumes.
func resumeForAcceptedLaneOp(sessStore beads.Store, apiOp opjournal.Op) error {
	if apiOp.Executor != opjournal.ExecutorLane {
		return nil
	}
	return sessionFrontDoor(sessStore).ResumeHeld(apiOp.Conversation, apiOp.CreatedAt, time.Now().UTC())
}

// refuseSubmitStartingDeferredSession refuses, as a cliMessageRefusal, a
// submit whose intent would start session id's runtime in this process when
// that start is left to a controller none of which runs
// (pendingStartAwaitsSupervisor). Only the follow_up and interrupt_now intents
// start a start-pending row; the default intent queues its message for the
// controller's start (session.Manager.Submit), so it is never refused here.
func refuseSubmitStartingDeferredSession(cityPath string, sessFront *session.Store, sp runtime.Provider, id string, intent session.SubmitIntent) error {
	if intent != session.SubmitIntentFollowUp && intent != session.SubmitIntentInterruptNow {
		return nil
	}
	row, err := sessFront.Get(id)
	if err != nil {
		return err
	}
	awaits, err := pendingStartAwaitsSupervisor(cityPath, row, sp)
	if err != nil || !awaits {
		return err
	}
	return &cliMessageRefusal{why: cliOpRefusedWillNotStart, err: fmt.Errorf("session %s has not started, and only the city's controller starts it while none runs: start the supervisor (\"gc supervisor start\"), or submit with the default intent to queue the message for its start", id)}
}

// emitSessionSubmitAccepted reports a submit whose local fallback found its
// op opID open under the API: the API accepted the message, so this run
// delivers nothing, and a same-key rerun reports the op's outcome.
func emitSessionSubmitAccepted(stdout, stderr io.Writer, target string, intent session.SubmitIntent, opID, key string, jsonOutput bool) int {
	if jsonOutput {
		return writeCLIJSONLineOrExit(stdout, stderr, "gc session submit", sessionSubmitJSON{
			SchemaVersion: "1",
			OK:            true,
			Target:        target,
			Intent:        string(intent),
			Outcome:       sessionSubmitAcceptedOutcome,
			OpID:          opID,
			Key:           key,
		})
	}
	fmt.Fprintf(stdout, "Accepted by the controller for %s (op %s); gc session submit --key %s reports its outcome\n", target, opID, key) //nolint:errcheck // best-effort stdout
	return 0
}

func emitSessionSubmitResult(stdout, stderr io.Writer, target string, intent session.SubmitIntent, queued, jsonOutput bool, recorded sessionSubmitOp) int {
	if jsonOutput {
		outcome := "submitted"
		if queued {
			outcome = "queued"
		} else if intent == session.SubmitIntentInterruptNow {
			outcome = "interrupted"
		}
		return writeCLIJSONLineOrExit(stdout, stderr, "gc session submit", sessionSubmitJSON{
			SchemaVersion: "1",
			OK:            true,
			Target:        target,
			Intent:        string(intent),
			Queued:        queued,
			Outcome:       outcome,
			OpID:          recorded.id,
			Key:           recorded.key,
			Replayed:      recorded.replayed,
		})
	}
	switch {
	case queued:
		fmt.Fprintf(stdout, "Queued follow-up for %s\n", target) //nolint:errcheck // best-effort stdout
	case intent == session.SubmitIntentFollowUp:
		fmt.Fprintf(stdout, "Submitted follow-up to %s\n", target) //nolint:errcheck // best-effort stdout
	case intent == session.SubmitIntentInterruptNow:
		fmt.Fprintf(stdout, "Interrupted and submitted to %s\n", target) //nolint:errcheck // best-effort stdout
	default:
		fmt.Fprintf(stdout, "Submitted to %s\n", target) //nolint:errcheck // best-effort stdout
	}
	return 0
}

type sessionNudgeJSON struct {
	SchemaVersion string `json:"schema_version"`
	OK            bool   `json:"ok"`
	Target        string `json:"target"`
	SessionID     string `json:"session_id,omitempty"`
	SessionName   string `json:"session_name,omitempty"`
	Delivery      string `json:"delivery"`
	Queued        bool   `json:"queued"`
	Outcome       string `json:"outcome"`
	// OpID, Key and Replayed name the operation-journal op that backs the
	// run, when one does (DES-O0API §8.3).
	OpID     string `json:"op_id,omitempty"`
	Key      string `json:"key,omitempty"`
	Replayed bool   `json:"replayed,omitempty"`
}

// cmdSessionNudge is the CLI entry point for "gc session nudge", recorded
// under the op key key (empty mints one). A worker site refuses before it
// resolves the target or writes anything
// (errWorkerSiteDeliveryNeedsController), and so does a require gate whose op
// journal cannot record, or, when [ops] authoritative lists message, a lane
// op that cannot be written (resolveSessionNudgeTarget).
func cmdSessionNudge(args []string, delivery nudgeDeliveryMode, key string, jsonOutput bool, stdout, stderr io.Writer) int {
	target := args[0]
	message := strings.Join(args[1:], " ")

	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "gc session nudge: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if onWorkerSite(cityPath) {
		fmt.Fprintf(stderr, "gc session nudge: %v\n", errWorkerSiteDeliveryNeedsController) //nolint:errcheck // best-effort stderr
		return 1
	}
	targetInfo, err := resolveSessionNudgeTarget(target, sessionNudgeOpRequest(message, delivery, key, jsonOutput, stdout, stderr), stderr)
	if errors.Is(err, errMessageOpRefused) {
		return 1
	}
	if err != nil {
		fmt.Fprintf(stderr, "gc session nudge: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return deliverSessionNudge(targetInfo, message, delivery, key, jsonOutput, stdout, stderr)
}

// resolveWorkDir determines the working directory for a session based on the
// agent config. work_dir overrides dir, while dir still carries rig identity.
func resolveWorkDir(cityPath string, cfg *config.City, agent *config.Agent) (string, error) {
	return resolveWorkDirForQualifiedName(cityPath, cfg, agent, "")
}

func resolveWorkDirForQualifiedName(cityPath string, cfg *config.City, agent *config.Agent, qualifiedName string) (string, error) {
	cityName := loadedCityName(cfg, cityPath)
	var rigs []config.Rig
	if cfg != nil {
		rigs = cfg.Rigs
	}
	return resolveConfiguredWorkDir(cityPath, cityName, qualifiedName, agent, rigs)
}

// resolveWorkDirPathForQualifiedName is resolveWorkDirForQualifiedName
// without creating the directory.
func resolveWorkDirPathForQualifiedName(cityPath string, cfg *config.City, agent *config.Agent, qualifiedName string) (string, error) {
	cityName := loadedCityName(cfg, cityPath)
	var rigs []config.Rig
	if cfg != nil {
		rigs = cfg.Rigs
	}
	return resolveConfiguredWorkDirPath(cityPath, cityName, qualifiedName, agent, rigs)
}

func sessionExplicitNameForNewSession(cityPath, cityName string, rigs []config.Rig, agent *config.Agent, alias string) (string, error) {
	if agent == nil {
		return "", nil
	}
	// tmux_alias takes precedence: when set, the resolved name becomes the
	// explicit session_name regardless of whether --alias was supplied. This
	// is what gives crew sessions readable tmux names like "crew--<rig>".
	if resolved, err := workdirutil.ResolveTmuxAlias(cityPath, cityName, *agent, rigs); err != nil {
		return "", fmt.Errorf("resolving tmux_alias: %w", err)
	} else if resolved != "" {
		return session.ValidateExplicitName(resolved)
	}
	if !agent.SupportsMultipleSessions() || strings.TrimSpace(alias) != "" {
		return "", nil
	}
	return session.GenerateAdhocExplicitName(agent.Name)
}

func shouldAttachNewSession(noAttach bool, transport string) bool {
	return !noAttach && transport != config.SessionTransportACP
}

// formatDuration formats a duration for human display.
func formatDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

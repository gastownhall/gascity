package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/gastownhall/gascity/internal/runtime/boxchannel"
	"github.com/spf13/cobra"
)

// Environment overrides for the box agent's mounted inputs. They exist so a
// process test can point the private command at a fixture; in an image the
// defaults are the fixed mount points.
const (
	boxSecretDirEnv  = "GC_BOX_SECRET_DIR"
	boxPodInfoDirEnv = "GC_BOX_PODINFO_DIR"
)

// newBoxAgentCmd builds the hidden `gc box-agent` group. The core runner is
// injected so argument handling is exercised without a live hub.
func newBoxAgentCmd(_, stderr io.Writer, serve func(context.Context, []string) (int, error)) *cobra.Command {
	group := &cobra.Command{
		Use:    "box-agent",
		Short:  "Runtime channel box agent (internal)",
		Hidden: true,
		Args:   cobra.ArbitraryArgs,
		RunE:   func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	group.AddCommand(&cobra.Command{
		Use:   "serve -- <child> [args...]",
		Short: "Run a child under the runtime channel (internal)",
		Long: `Run "gc box-agent serve -- <child> [args...]" inside a runtime box.

It keeps the authenticated outbound channel to the hub from the mounted
Secret and downward API files while supervising the child. The child's
arguments, output and exit status pass through unchanged. The command does
not read the city, the home directory or any user configuration.`,
		Hidden: true,
		Args:   cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dash := cmd.ArgsLenAtDash()
			if dash < 0 || dash >= len(args) {
				fmt.Fprintln(stderr, "gc box-agent serve: a child command must follow --") //nolint:errcheck // best-effort stderr
				return errExit
			}
			code, err := serve(cmd.Context(), args[dash:])
			if err != nil {
				fmt.Fprintf(stderr, "gc box-agent serve: %v\n", err) //nolint:errcheck // best-effort stderr
				if code == 0 {
					return errExit
				}
			}
			return exitForCode(code)
		},
	})
	return group
}

// boxAgentServeRunner returns the production core runner behind the private
// command: it supervises the child while serving the channel, forwarding
// termination signals to the child.
func boxAgentServeRunner(stdout, stderr io.Writer) func(context.Context, []string) (int, error) {
	return func(ctx context.Context, child []string) (int, error) {
		signals := make(chan os.Signal, 4)
		signal.Notify(signals, syscall.SIGTERM, os.Interrupt)
		defer signal.Stop(signals)
		config := boxchannel.AgentConfig{SecretDir: os.Getenv(boxSecretDirEnv), PodInfoDir: os.Getenv(boxPodInfoDirEnv)}
		return boxchannel.Serve(ctx, config, child, stdout, stderr, signals)
	}
}

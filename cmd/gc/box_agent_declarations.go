package main

import (
	"context"
	"io"

	"github.com/spf13/cobra"
)

// Compile-only constructor declaration for the private command's acceptance
// tests. The core runner is injected so parsing is proved without a live hub.
func newBoxAgentCmd(_, _ io.Writer, _ func(context.Context, []string) (int, error)) *cobra.Command {
	return &cobra.Command{}
}

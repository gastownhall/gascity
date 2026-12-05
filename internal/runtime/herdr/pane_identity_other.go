//go:build !windows

package herdr

import (
	"context"

	"github.com/gastownhall/gascity/internal/runtime/proctable"
)

var processIdentity = proctable.ProcessIdentity

func (p *Provider) boundPaneIdentity(_ context.Context, _ string) map[string]string {
	return nil
}

func (p *Provider) clearPaneBindingPlatform(_ string) {}

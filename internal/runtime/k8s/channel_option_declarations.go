package k8s

import "github.com/gastownhall/gascity/internal/runtime/boxchannel"

// WithChannelHub is the architect-approved provider option. This compile-only
// declaration deliberately does nothing until the provider build wires the hub;
// the RED integration suite calls only the approved public facade.
func WithChannelHub(*boxchannel.Hub) Option {
	return func(*Provider) {}
}

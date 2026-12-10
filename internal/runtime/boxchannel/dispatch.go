package boxchannel

import (
	"context"
	"errors"
)

var errOverloaded = errors.New("runtime channel overloaded")

type dispatcher struct {
	metrics      *channelMetrics
	maxInflight  int
	capabilities []string
	send         func(controlFrame) error
}

func (*dispatcher) exec(_ context.Context, _ execArgs) (execResult, error) { return execResult{}, nil }
func (*dispatcher) complete(_ response)                                    {}
func (*dispatcher) disconnected()                                          {}
func (*dispatcher) connected(_ func(controlFrame) error)                   {}

func (*dispatcher) fail(_ failureFrame) {}

type boxDispatcher struct {
	metrics     *channelMetrics
	maxInflight int
	run         func(context.Context, execArgs) (execResult, error)
}

func (*boxDispatcher) handle(_ context.Context, _ request) (response, error) { return response{}, nil }

type protocolDeclaration struct {
	Version      int      `json:"version"`
	Capabilities []string `json:"capabilities"`
	Locality     string   `json:"locality"`
}

func decodeProtocol(_ []byte) (protocolDeclaration, error) { return protocolDeclaration{}, nil }

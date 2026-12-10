package boxchannel

import (
	"context"
	"crypto/tls"
	"time"
)

type boxLoopOptions struct {
	endpoint  string
	tlsConfig *tls.Config
	key       []byte
	hello     hello
	settings  boxSettings
	random    func() float64
	wait      func(context.Context, time.Duration) error
	run       func(context.Context, execArgs) (execResult, error)
}

func runBox(_ context.Context, _ boxLoopOptions) error { return nil }

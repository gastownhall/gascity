package boxchannel

import (
	"context"
	"errors"
	"os"
	"time"
)

var (
	errOutputTooLarge = errors.New("output_too_large")
	errExecTimeout    = errors.New("exec timeout")
	errExecStart      = errors.New("exec start failed")
)

type execResult struct {
	Exit int
	Out  []byte
	Err  []byte
}

type execOptions struct {
	outputCap   int
	cancelGrace time.Duration
	started     func(int)
	signalGroup func(int, os.Signal) error
	graceTimer  func(time.Duration) (<-chan time.Time, func())
}

func runExec(_ context.Context, _ []string, _ []byte, _ execOptions) (execResult, error) {
	return execResult{}, nil
}

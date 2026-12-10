package boxchannel

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestExecEmptyArgvIsAStartFailure(t *testing.T) {
	options := execOptions{
		outputCap: 512 << 10, cancelGrace: 2 * time.Second,
		started:     func(_ int) { t.Error("empty argv started a process") },
		signalGroup: func(_ int, _ os.Signal) error { t.Error("empty argv signaled a process"); return nil },
		graceTimer: func(_ time.Duration) (<-chan time.Time, func()) {
			t.Error("empty argv created a cancellation timer")
			return nil, func() {}
		},
	}
	result, err := runExec(context.Background(), nil, nil, options)
	if !errors.Is(err, errExecStart) || errors.Is(err, errExecTimeout) || errors.Is(err, errOutputTooLarge) {
		t.Fatalf("empty argv: err=%v, want start failure distinct from timeout/output overflow", err)
	}
	if len(result.Out) != 0 || len(result.Err) != 0 {
		t.Fatal("rejected argv returned process output")
	}
}

func TestExecCanceledBeforeEntryIsATimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := runExec(ctx, []string{"must-not-start"}, nil, execOptions{outputCap: 512 << 10, cancelGrace: 2 * time.Second})
	if !errors.Is(err, errExecTimeout) || errors.Is(err, errExecStart) {
		t.Fatalf("canceled exec: err=%v, want timeout without trying to start argv", err)
	}
}

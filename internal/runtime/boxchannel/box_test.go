package boxchannel

import (
	"context"
	"crypto/tls"
	"errors"
	"testing"
	"time"
)

func TestBoxLoopCanceledBeforeStartupDoesNotRunOrRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, message, vector, _, _ := authFixture(t)
	options := boxLoopOptions{
		endpoint: "wss://127.0.0.1:1", tlsConfig: &tls.Config{MinVersion: tls.VersionTLS13},
		key: vectorBytes(t, vector.Key), hello: message,
		settings: boxSettings{PingInterval: 5 * time.Second, MissedPings: 3, ExecDeadline: 30 * time.Second, CancelGrace: 2 * time.Second, ReconnectMin: time.Second, ReconnectMax: 30 * time.Second, MaxInflight: 2, OutputCap: 512 << 10},
		random:   func() float64 { return 0.5 },
		wait: func(_ context.Context, _ time.Duration) error {
			t.Error("already-canceled box scheduled a reconnect")
			return context.Canceled
		},
		run: func(_ context.Context, _ execArgs) (execResult, error) {
			t.Error("already-canceled box started an operation")
			return execResult{}, context.Canceled
		},
	}
	if err := runBox(ctx, options); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled box loop returned %v, want cancellation", err)
	}
}

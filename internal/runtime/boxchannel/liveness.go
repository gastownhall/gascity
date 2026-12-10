package boxchannel

import (
	"time"

	"github.com/gastownhall/gascity/internal/clock"
)

type heartbeat struct {
	clock     clock.Clock
	interval  time.Duration
	maxMisses int
}

func (*heartbeat) tick() bool { return false }
func (*heartbeat) pong()      {}

func reconnectDelay(_ int, _, _ time.Duration, _ func() float64) (time.Duration, error) {
	return 0, nil
}

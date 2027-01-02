package boxchannel

import (
	"errors"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
)

// heartbeat counts whole ping intervals since the peer was last heard from.
// It is driven by tick calls and an injected clock, never by a timer.
type heartbeat struct {
	clock     clock.Clock
	interval  time.Duration
	maxMisses int

	last    time.Time
	started bool
}

// tick reports whether maxMisses whole intervals passed without a pong. The
// first call starts the observation window.
func (h *heartbeat) tick() bool {
	now := h.clock.Now()
	if !h.started {
		h.started, h.last = true, now
		return false
	}
	return now.Sub(h.last) >= time.Duration(h.maxMisses)*h.interval
}

// pong records that the peer answered, resetting the missed-interval count.
func (h *heartbeat) pong() {
	h.started, h.last = true, h.clock.Now()
}

// reconnectDelay returns a jittered exponential delay in [minimum, maximum].
// random yields a value in [0, 1).
func reconnectDelay(attempt int, minimum, maximum time.Duration, random func() float64) (time.Duration, error) {
	if minimum <= 0 || maximum < minimum {
		return 0, errors.New("reconnect bounds must satisfy 0 < min <= max")
	}
	r := random()
	if r < 0 || r >= 1 {
		return 0, errors.New("reconnect jitter source returned a value outside [0, 1)")
	}
	ceiling := minimum
	for i := 0; i < attempt && ceiling < maximum; i++ {
		ceiling *= 2
	}
	if ceiling > maximum || ceiling < minimum {
		ceiling = maximum
	}
	return minimum + time.Duration(r*float64(ceiling-minimum)), nil
}

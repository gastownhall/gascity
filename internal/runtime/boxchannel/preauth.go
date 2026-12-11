package boxchannel

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
)

var (
	// errHelloTooLarge reports a hello over the configured cap.
	errHelloTooLarge = errors.New("hello over the cap")
	// errHandshakeDeadline reports the whole-handshake deadline expiring.
	errHandshakeDeadline = errors.New("handshake deadline expired")
)

// preAuthBudget bounds unauthenticated work: concurrent connections, the hello
// size and the whole-handshake deadline. Invalid configuration is an error,
// never a silent default.
type preAuthBudget struct {
	clock          clock.Clock
	deadline       time.Duration
	helloCap       int
	maxConnections int

	mu     sync.Mutex
	next   uint64
	active map[uint64]time.Time
}

func (b *preAuthBudget) validate() error {
	switch {
	case b.clock == nil:
		return errors.New("pre-authentication budget has no clock")
	case b.deadline <= 0:
		return fmt.Errorf("pre-authentication deadline %v must be positive", b.deadline)
	case b.helloCap <= 0:
		return fmt.Errorf("pre-authentication hello cap %d must be positive", b.helloCap)
	case b.maxConnections <= 0:
		return fmt.Errorf("pre-authentication concurrency %d must be positive", b.maxConnections)
	}
	return nil
}

// admit reserves one unauthenticated slot and returns its release identity.
func (b *preAuthBudget) admit() (uint64, error) {
	if err := b.validate(); err != nil {
		return 0, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.active) >= b.maxConnections {
		return 0, errors.New("too many unauthenticated connections")
	}
	if b.active == nil {
		b.active = make(map[uint64]time.Time)
	}
	b.next++
	b.active[b.next] = b.clock.Now()
	return b.next, nil
}

// release returns the slot named by id; releasing twice is harmless.
func (b *preAuthBudget) release(id uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.active, id)
}

// checkHello refuses an oversized hello or one arriving at or after the
// whole-handshake deadline.
func (b *preAuthBudget) checkHello(id uint64, size int) error {
	b.mu.Lock()
	start, ok := b.active[id]
	b.mu.Unlock()
	if !ok {
		return errors.New("unknown unauthenticated connection")
	}
	if size > b.helloCap {
		return fmt.Errorf("%w: %d bytes against a %d-byte cap", errHelloTooLarge, size, b.helloCap)
	}
	if b.clock.Now().Sub(start) >= b.deadline {
		return errHandshakeDeadline
	}
	return nil
}

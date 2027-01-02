package boxchannel

import (
	"errors"
	"fmt"
	"net"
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

// preAuthSlotSlack is the fixed part of the hard slot limit.
const preAuthSlotSlack = 2 * time.Second

// slotLimit is the hard limit on holding one slot. It is twice the handshake
// deadline because the pod lookup is bounded separately from the handshake's
// reads, plus slack so the ordinary deadlines answer first.
func (b *preAuthBudget) slotLimit() time.Duration { return 2*b.deadline + preAuthSlotSlack }

// preAuthSlot is one connection's hold on an admitted slot. It is given up
// exactly once: by release, or by the hard limit, which also closes the
// connection whatever its handler is blocked on.
type preAuthSlot struct {
	budget *preAuthBudget
	id     uint64

	mu       sync.Mutex
	released bool
	timer    *time.Timer
}

// arm starts the hard limit on raw, the connection beneath TLS. Closing raw
// rather than the *tls.Conn matters: tls.Conn.Close takes the output lock,
// which a read answering a KeyUpdate can hold while the peer does not read.
func (s *preAuthSlot) arm(raw net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.released {
		return
	}
	s.timer = time.AfterFunc(s.budget.slotLimit(), func() {
		if s.release() {
			_ = raw.Close()
		}
	})
}

// release returns the slot and stops the hard limit. It reports whether this
// call was the one that released it, so a limit that fires just after the
// handshake completed does not close the authenticated connection.
func (s *preAuthSlot) release() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.released {
		return false
	}
	s.released = true
	if s.timer != nil {
		s.timer.Stop() // Never waits for the callback, which may be the caller.
	}
	s.budget.release(s.id)
	return true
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

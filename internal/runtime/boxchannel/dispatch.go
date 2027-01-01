package boxchannel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

var (
	errOverloaded = errors.New("runtime channel overloaded")
	errInternal   = errors.New("runtime channel internal error")
)

// capExec is the one capability P2 declares and the hub requires.
const capExec = "proc.exec"

type pendingExec struct {
	done chan execOutcome
}

type execOutcome struct {
	result execResult
	err    error
}

// dispatcher is the hub side of one session's channel. It multiplexes exec
// calls over the current connection by request id, never replays a request
// onto a new connection, and answers every pending call when the connection
// is lost.
type dispatcher struct {
	metrics      *channelMetrics
	maxInflight  int
	capabilities []string
	send         func(controlFrame) error

	mu         sync.Mutex
	generation uint64 // bumped whenever the installed connection changes
	nextID     uint64
	pending    map[uint64]*pendingExec
	lost       bool
}

// current reports whether gen still names the installed connection.
func (d *dispatcher) current(gen uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.generation == gen && d.send != nil
}

// setCapabilitiesOn records capabilities declared by the connection gen; a
// superseded or disconnected connection cannot declare them for its successor.
func (d *dispatcher) setCapabilitiesOn(gen uint64, capabilities []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.generation == gen && d.send != nil {
		d.capabilities = slices.Clone(capabilities)
	}
}

// completeOn delivers a response read from connection gen, ignoring one from
// a connection that is no longer installed.
func (d *dispatcher) completeOn(gen uint64, answer response) {
	if d.current(gen) {
		d.complete(answer)
	}
}

// failOn delivers a failure read from connection gen, ignoring one from a
// connection that is no longer installed.
func (d *dispatcher) failOn(gen uint64, failure failureFrame) {
	if d.current(gen) {
		d.fail(failure)
	}
}

// ready reports whether connection gen is still installed and has declared
// proc.exec.
func (d *dispatcher) ready(gen uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.generation == gen && d.send != nil && slices.Contains(d.capabilities, capExec)
}

// execOn runs argv on the box through connection gen and waits for its answer.
// A connection that has replaced gen gets nothing and the call reports
// errUnavailable. A canceled ctx sends a matching cancel frame and reports a
// typed timeout.
func (d *dispatcher) execOn(ctx context.Context, gen uint64, args execArgs) (execResult, error) {
	d.mu.Lock()
	switch {
	case !slices.Contains(d.capabilities, capExec):
		d.mu.Unlock()
		return execResult{}, fmt.Errorf("%w: box did not declare %s", errUnavailable, capExec)
	case d.generation != gen || d.send == nil:
		d.mu.Unlock()
		return execResult{}, errUnavailable
	case len(d.pending) >= d.maxInflight:
		d.mu.Unlock()
		return execResult{}, errOverloaded
	}
	d.nextID++
	id, send := d.nextID, d.send
	call := &pendingExec{done: make(chan execOutcome, 1)}
	if d.pending == nil {
		d.pending = make(map[uint64]*pendingExec)
	}
	d.pending[id] = call
	d.mu.Unlock()

	if err := send(controlFrame{Request: &request{ID: id, Op: "exec", Args: args}}); err != nil {
		d.forget(id)
		return execResult{}, fmt.Errorf("%w: sending exec: %w", errUnavailable, err)
	}
	select {
	case outcome := <-call.done:
		return outcome.result, outcome.err
	case <-ctx.Done():
		d.forget(id)
		_ = send(controlFrame{Cancel: &cancelFrame{ID: id}})
		return execResult{}, fmt.Errorf("%w: %w", errExecTimeout, ctx.Err())
	}
}

// forget releases the in-flight slot for id.
func (d *dispatcher) forget(id uint64) *pendingExec {
	d.mu.Lock()
	defer d.mu.Unlock()
	call := d.pending[id]
	delete(d.pending, id)
	return call
}

// complete delivers the box's response to its caller; an unknown id (a late
// answer from a lost connection or a canceled call) is ignored.
func (d *dispatcher) complete(answer response) {
	if call := d.forget(answer.ID); call != nil {
		call.done <- execOutcome{result: execResult{Exit: answer.Exit, Out: answer.Out, Err: answer.Err}}
	}
}

// fail delivers a typed operation failure to its caller.
func (d *dispatcher) fail(failure failureFrame) {
	if call := d.forget(failure.ID); call != nil {
		call.done <- execOutcome{err: failureError(failure.Code)}
	}
}

// failureError maps a wire failure code to its typed error.
func failureError(code failureCode) error {
	switch code {
	case failureOutputTooLarge:
		return errOutputTooLarge
	case failureStart:
		return errExecStart
	case failureTimeout:
		return errExecTimeout
	case failureOverloaded:
		return errOverloaded
	case failureUnavailable:
		return errUnavailable
	case failureSlowConsumer:
		return errSlowConsumer
	}
	return errInternal
}

// disconnected fails every pending call with errUnavailable, forgets the
// declared capabilities and refuses new calls until connected supplies a new
// connection.
func (d *dispatcher) disconnected() {
	d.mu.Lock()
	pending := d.pending
	d.pending, d.send, d.lost = nil, nil, true
	d.capabilities = nil
	d.generation++
	d.mu.Unlock()
	for _, call := range pending {
		call.done <- execOutcome{err: errUnavailable}
	}
}

// install makes send the new connection's writer and returns the generation
// that names it. The new connection starts with no declared capabilities. A
// connection that replaces one still installed (a supersede) answers the old
// connection's pending calls with errUnavailable, since their responses can no
// longer arrive. install never blocks, so the registry can run it while it
// publishes the connection; record, which calls the caller's meter, is run
// after.
func (d *dispatcher) install(send func(controlFrame) error) (generation uint64, record func()) {
	d.mu.Lock()
	reconnect := d.lost || d.send != nil
	var orphaned map[uint64]*pendingExec
	if d.send != nil {
		orphaned = d.pending
		d.pending = nil
	}
	d.send, d.lost = send, false
	d.capabilities = nil
	d.generation++
	generation = d.generation
	d.mu.Unlock()
	for _, call := range orphaned {
		call.done <- execOutcome{err: errUnavailable}
	}
	return generation, func() {
		if reconnect {
			d.metrics.addReconnect()
		}
	}
}

// boxDispatcher is the box side: it enforces its own in-flight cap, runs
// exec operations, and turns panics into redacted errors.
type boxDispatcher struct {
	metrics     *channelMetrics
	maxInflight int
	run         func(context.Context, execArgs) (execResult, error)

	mu      sync.Mutex
	running map[uint64]context.CancelFunc
}

// handle answers one request. An error means the operation failed and the
// caller should send a failure frame; the connection stays up.
func (b *boxDispatcher) handle(ctx context.Context, message request) (answer response, err error) {
	switch message.Op {
	case "protocol":
		out, err := json.Marshal(protocolDeclaration{Version: 0, Capabilities: []string{capExec}, Locality: "remote"})
		if err != nil {
			return response{}, fmt.Errorf("encoding protocol declaration: %w", err)
		}
		return response{ID: message.ID, Out: out}, nil
	case "exec":
		return b.handleExec(ctx, message)
	}
	return response{ID: message.ID, Exit: 2}, nil
}

func (b *boxDispatcher) handleExec(parent context.Context, message request) (answer response, err error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	b.mu.Lock()
	if len(b.running) >= b.maxInflight {
		b.mu.Unlock()
		return response{}, errOverloaded
	}
	if b.running == nil {
		b.running = make(map[uint64]context.CancelFunc)
	}
	b.running[message.ID] = cancel
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.running, message.ID)
		b.mu.Unlock()
	}()
	started := time.Now()
	defer func() {
		b.metrics.observeExec(time.Since(started).Seconds())
		if recovered := recover(); recovered != nil {
			// The panic value can carry operation data, so it is dropped.
			answer, err = response{}, errInternal
		}
	}()
	result, err := b.run(ctx, message.Args)
	if err != nil {
		if errors.Is(err, errOutputTooLarge) {
			b.metrics.addOutputTooLarge()
		}
		return response{}, err
	}
	return response{ID: message.ID, Exit: result.Exit, Out: result.Out, Err: result.Err}, nil
}

// cancel stops the running exec with the given id, if any.
func (b *boxDispatcher) cancel(id uint64) {
	b.mu.Lock()
	cancel := b.running[id]
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

type protocolDeclaration struct {
	Version      int      `json:"version"`
	Capabilities []string `json:"capabilities"`
	Locality     string   `json:"locality"`
}

// decodeProtocol parses the box's answer to the protocol operation. All three
// fields are required; unknown capability names are preserved for negotiation.
func decodeProtocol(data []byte) (protocolDeclaration, error) {
	var raw struct {
		Version      *int      `json:"version"`
		Capabilities *[]string `json:"capabilities"`
		Locality     *string   `json:"locality"`
	}
	if err := strictUnmarshal(data, &raw); err != nil {
		return protocolDeclaration{}, fmt.Errorf("decoding protocol declaration: %w", err)
	}
	if raw.Version == nil || raw.Capabilities == nil || raw.Locality == nil {
		return protocolDeclaration{}, errors.New("decoding protocol declaration: version, capabilities and locality are required")
	}
	return protocolDeclaration{Version: *raw.Version, Capabilities: *raw.Capabilities, Locality: *raw.Locality}, nil
}

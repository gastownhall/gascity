package boxchannel

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/otel/metric"

	"github.com/gastownhall/gascity/internal/clock"
)

// hubMaxHeaderBytes bounds the request line and headers the hub reads before a
// websocket upgrade; a box's upgrade request is a few hundred bytes.
const hubMaxHeaderBytes = 16 << 10

// readyPollInterval is how often WaitReady re-reads in-memory connection state.
const readyPollInterval = 10 * time.Millisecond

// HubConfig is the complete, explicit configuration of one city's hub.
// NewHub defaults, infers and clamps nothing: a missing, non-positive or
// out-of-range value is an error that names its field. Defaults live in the
// config layer.
type HubConfig struct {
	// Endpoint is the wss:// URL boxes dial; it is also written to each box's
	// endpoint file.
	Endpoint string
	// TLSMode is exactly "pinned" or "system"; it is also the content of the
	// box's tls_mode file.
	TLSMode string
	// MasterKeyPath is the 32-byte master key file; it is created with mode
	// 0600 in a 0700 directory when absent.
	MasterKeyPath string
	// IdentityDir holds the persisted self-signed identity. Pinned mode only.
	IdentityDir string
	// CertFile is the operator's certificate chain. System mode only.
	CertFile string
	// KeyFile is the operator's private key. System mode only.
	KeyFile string

	// HandshakeDeadline bounds the TLS handshake, the HTTP request with its
	// refusal response, the authentication handshake and each pod lookup.
	// Reads before the upgrade stop at nine tenths of it, leaving the rest for
	// close_notify. A connection that has not authenticated three of these
	// after accept (30 seconds at the 10-second default) is closed, whatever it
	// is doing. Hub-only.
	HandshakeDeadline time.Duration
	// HelloCap bounds the hello frame in bytes. Hub-only.
	HelloCap int
	// MaxPreAuth bounds concurrent unauthenticated connections, counted from
	// accept; one above it is closed unserved. Hub-only.
	MaxPreAuth int

	// PingInterval, MissedPings, ExecDeadline, CancelGrace, ReconnectMin,
	// ReconnectMax, MaxInflight and OutputCap are written to each box's
	// settings.json; the hub itself uses PingInterval, MissedPings and
	// MaxInflight. Each must not exceed the ceiling the box would clamp to.
	PingInterval time.Duration
	MissedPings  int
	ExecDeadline time.Duration
	CancelGrace  time.Duration
	ReconnectMin time.Duration
	ReconnectMax time.Duration
	MaxInflight  int
	OutputCap    int

	// PodSynced reports whether the pod cache behind VerifyPod is usable; a
	// false answer refuses every hello before verification.
	PodSynced func() bool
	// VerifyPod reports whether the cluster shows a pod with exactly this name
	// and UID carrying this launch id. A false answer is a stale launch and an
	// error is a lookup failure; both refuse the connection. Each call is bounded
	// by HandshakeDeadline.
	VerifyPod func(ctx context.Context, podName, podUID, launchID string) (bool, error)
	// Meter registers the channel's instruments.
	Meter metric.Meter
}

// ExecResult is a finished command. A non-zero Exit is a result, not an error.
type ExecResult struct {
	Exit   int
	Stdout []byte
	Stderr []byte
}

// sessionCalls is one session's dispatcher and its retention bookkeeping.
type sessionCalls struct {
	calls *dispatcher
	// hookGen is the dispatcher generation when the newest connection for the
	// session was admitted to it. The connection is the dispatcher's current
	// one only once the generation has moved past it.
	hookGen uint64
	// markSince and markGen record when the dispatcher was first seen idle at
	// markGen; any connection change restarts the retention clock.
	marked    bool
	markSince time.Time
	markGen   uint64
}

// Hub is one city's authenticated runtime-channel hub: the listener's
// handler, the per-session dispatchers and the per-launch Secret writer. It
// is safe for concurrent use and holds no package-level state.
type Hub struct {
	cfg   HubConfig
	clock clock.Clock // retention clock; real by default, replaced by tests in package
	// afterFunc runs expire once after the duration unless stopped first; it
	// times a connection's pre-authentication lifetime. Unset means
	// time.AfterFunc, never "no lifetime". Replaced by tests in package.
	afterFunc func(after time.Duration, expire func()) (stop func())
	master    []byte
	identity  tls.Certificate
	pin       []byte
	settings  []byte
	metrics   *channelMetrics
	registry  *connectionRegistry
	inner     *hub
	// peers holds a slot for each accepted connection until it authenticates or
	// closes. inner.preauth times the websocket handshake from the upgrade.
	peers *preAuthBudget

	mu       sync.Mutex
	served   bool
	stopping bool
	calls    map[string]*sessionCalls
	conns    map[*trackedConn]struct{}
	handlers sync.WaitGroup
}

// NewHub validates cfg, loads or creates the master key and the TLS identity,
// and returns a hub that has not started serving. It creates no listener,
// goroutine, timer or file other than those the two loaders write.
func NewHub(cfg HubConfig) (*Hub, error) {
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("configuring runtime channel hub: %w", err)
	}
	h := &Hub{cfg: cfg, clock: clock.Real{}, calls: map[string]*sessionCalls{}, conns: map[*trackedConn]struct{}{}}
	var err error
	if h.metrics, err = newChannelMetrics(cfg.Meter); err != nil {
		return nil, err
	}
	if h.master, err = loadOrCreateMasterKey(cfg.MasterKeyPath); err != nil {
		return nil, err
	}
	if h.identity, err = loadTLSIdentity(cfg.IdentityDir, cfg.TLSMode, cfg.CertFile, cfg.KeyFile); err != nil {
		return nil, err
	}
	if cfg.TLSMode == tlsModePinned {
		if h.pin, err = leafPin(h.identity); err != nil {
			return nil, err
		}
	}
	if h.settings, err = json.Marshal(cfg.boxSettings()); err != nil {
		return nil, fmt.Errorf("encoding box settings: %w", err)
	}
	h.registry = &connectionRegistry{metrics: h.metrics}
	newBudget := func() *preAuthBudget {
		return &preAuthBudget{clock: clock.Real{}, deadline: cfg.HandshakeDeadline, helloCap: cfg.HelloCap, maxConnections: cfg.MaxPreAuth}
	}
	h.peers = newBudget()
	h.inner, err = newHub(hub{
		auth: authSession{
			metrics: h.metrics, master: h.master,
			nonce:  func() ([]byte, error) { return randomNonce(rand.Reader) },
			synced: cfg.PodSynced, verify: h.verifyPod, register: h.admitRegistration, onData: func(controlFrame) {},
		},
		registry: h.registry, dispatcher: h.dispatcherFor,
		preauth:      newBudget(),
		pingInterval: cfg.PingInterval, missedPings: cfg.MissedPings,
	})
	if err != nil {
		return nil, err
	}
	return h, nil
}

func (c HubConfig) boxSettings() boxSettings {
	return boxSettings{
		PingInterval: c.PingInterval, MissedPings: c.MissedPings, ExecDeadline: c.ExecDeadline, CancelGrace: c.CancelGrace,
		ReconnectMin: c.ReconnectMin, ReconnectMax: c.ReconnectMax, MaxInflight: c.MaxInflight, OutputCap: c.OutputCap,
	}
}

// leafPin is the SHA-256 of the served leaf's SubjectPublicKeyInfo, computed
// from the certificate bytes.
func leafPin(certificate tls.Certificate) ([]byte, error) {
	if len(certificate.Certificate) == 0 {
		return nil, errors.New("TLS identity has no certificate")
	}
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		return nil, errors.New("TLS identity certificate is unreadable")
	}
	sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	return sum[:], nil
}

// validate reports the first invalid field by name. It never echoes a value.
func (c HubConfig) validate() error {
	for _, check := range []func() error{c.validateEndpoint, c.validateTrust, c.validateLimits, c.validateDependencies} {
		if err := check(); err != nil {
			return err
		}
	}
	return nil
}

func (c HubConfig) validateEndpoint() error {
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Scheme != "wss" || u.Hostname() == "" {
		return errors.New("HubConfig.Endpoint must be a wss:// URL with a host")
	}
	return nil
}

func (c HubConfig) validateTrust() error {
	if c.MasterKeyPath == "" {
		return errors.New("HubConfig.MasterKeyPath is required")
	}
	switch c.TLSMode {
	case tlsModePinned:
		if c.IdentityDir == "" {
			return errors.New("HubConfig.IdentityDir is required in pinned mode")
		}
		if c.CertFile != "" || c.KeyFile != "" {
			return errors.New("HubConfig.CertFile and HubConfig.KeyFile are system-mode only")
		}
	case tlsModeSystem:
		if c.CertFile == "" || c.KeyFile == "" {
			return errors.New("HubConfig.CertFile and HubConfig.KeyFile are required in system mode")
		}
		if c.IdentityDir != "" {
			return errors.New("HubConfig.IdentityDir is pinned-mode only")
		}
	default:
		return errors.New(`HubConfig.TLSMode must be exactly "pinned" or "system"`)
	}
	return nil
}

func (c HubConfig) validateLimits() error {
	for _, row := range []struct {
		name           string
		value, ceiling int64 // a zero ceiling means the value has none
	}{
		{"HandshakeDeadline", int64(c.HandshakeDeadline), 0},
		{"HelloCap", int64(c.HelloCap), maxControlBytes},
		{"MaxPreAuth", int64(c.MaxPreAuth), 0},
		{"PingInterval", int64(c.PingInterval), int64(maxPingInterval)},
		{"MissedPings", int64(c.MissedPings), maxMissedPings},
		{"ExecDeadline", int64(c.ExecDeadline), int64(maxExecDeadline)},
		{"CancelGrace", int64(c.CancelGrace), int64(maxCancelGrace)},
		{"ReconnectMin", int64(c.ReconnectMin), int64(maxReconnect)},
		{"ReconnectMax", int64(c.ReconnectMax), int64(maxReconnect)},
		{"MaxInflight", int64(c.MaxInflight), maxInflightCap},
		{"OutputCap", int64(c.OutputCap), maxOutputCap},
	} {
		if row.value <= 0 {
			return fmt.Errorf("HubConfig.%s must be greater than 0", row.name)
		}
		if row.ceiling > 0 && row.value > row.ceiling {
			return fmt.Errorf("HubConfig.%s is above the ceiling the box enforces", row.name)
		}
	}
	if c.ReconnectMax < c.ReconnectMin {
		return errors.New("HubConfig.ReconnectMax must not be below HubConfig.ReconnectMin")
	}
	return nil
}

func (c HubConfig) validateDependencies() error {
	switch {
	case c.PodSynced == nil:
		return errors.New("HubConfig.PodSynced is required")
	case c.VerifyPod == nil:
		return errors.New("HubConfig.VerifyPod is required")
	case c.Meter == nil:
		return errors.New("HubConfig.Meter is required")
	}
	return nil
}

// verifyPod bounds each pod lookup by the handshake deadline: the lookup runs
// outside the handshake's read deadline, so a hung API server could otherwise
// hold a pre-authentication slot past it.
func (h *Hub) verifyPod(ctx context.Context, podName, podUID, launchID string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, h.cfg.HandshakeDeadline)
	defer cancel()
	return h.cfg.VerifyPod(ctx, podName, podUID, launchID)
}

// admitRegistration refuses a registration once the hub is stopping.
func (h *Hub) admitRegistration(hello) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping {
		return errUnavailable
	}
	return nil
}

// dispatcherFor returns the session's dispatcher, creating it on first use. It
// runs only after a hello has authenticated, so an unauthenticated peer cannot
// grow the table.
func (h *Hub) dispatcherFor(session string) *dispatcher {
	h.mu.Lock()
	defer h.mu.Unlock()
	entry := h.calls[session]
	if entry == nil {
		h.sweepLocked()
		entry = &sessionCalls{calls: &dispatcher{metrics: h.metrics, maxInflight: h.cfg.MaxInflight}}
		h.calls[session] = entry
	}
	entry.hookGen, _ = entry.calls.state()
	return entry.calls
}

// state reports the dispatcher's generation and whether it is idle: no
// installed connection and no pending call.
func (d *dispatcher) state() (generation uint64, idle bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.generation, d.send == nil && len(d.pending) == 0
}

// sweepLocked drops dispatchers that have had no connection and no pending
// call for at least twice ReconnectMax. It runs only when another entry is
// created. A live or pending entry is never dropped.
func (h *Hub) sweepLocked() {
	now := h.clock.Now()
	for session, entry := range h.calls {
		generation, idle := entry.calls.state()
		switch {
		case !idle:
			entry.marked = false
		case !entry.marked || entry.markGen != generation:
			entry.marked, entry.markSince, entry.markGen = true, now, generation
		case now.Sub(entry.markSince) >= 2*h.cfg.ReconnectMax:
			delete(h.calls, session)
		}
	}
}

// readiness reports the stage a launch has reached: whether its connection is
// registered, and whether that same connection has declared proc.exec.
func (h *Hub) readiness(session, launchID string) (connected, ready bool) {
	if _, err := h.registry.lookup(session, launchID); err != nil {
		return false, false
	}
	h.mu.Lock()
	entry := h.calls[session]
	var hookGen uint64
	if entry != nil {
		hookGen = entry.hookGen
	}
	h.mu.Unlock()
	if entry == nil {
		return false, false
	}
	d := entry.calls
	d.mu.Lock()
	defer d.mu.Unlock()
	// Registration precedes the dispatcher reset, so until the generation has
	// moved the dispatcher still shows the previous connection's declaration.
	return true, d.generation > hookGen && d.send != nil && containsCapability(d.capabilities, capExec)
}

func containsCapability(capabilities []string, name string) bool {
	for _, c := range capabilities {
		if c == name {
			return true
		}
	}
	return false
}

func (h *Hub) isStopping() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stopping
}

// WaitReady returns nil once the connection for (session, launchID) is
// registered and has declared proc.exec itself. It polls in-memory state,
// never execs, retries or touches Kubernetes, and leaves nothing running. A
// canceled ctx returns an error wrapping ctx.Err() that names the stage
// reached; a stopped hub returns an error at once.
func (h *Hub) WaitReady(ctx context.Context, session, launchID string) error {
	ticker := time.NewTicker(readyPollInterval)
	defer ticker.Stop()
	for {
		if h.isStopping() {
			return errors.New("runtime channel hub is stopped")
		}
		connected, ready := h.readiness(session, launchID)
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			stage := "no authenticated connection for this launch"
			if connected {
				stage = "connected, no proc.exec declaration yet"
			}
			return fmt.Errorf("waiting for the box agent: %s: %w", stage, ctx.Err())
		case <-ticker.C:
		}
	}
}

// execError is a redacted exec failure: its text names a class only and never
// carries argv, stdin, output or key material.
type execError struct {
	class string
	ctx   error
}

func (e *execError) Error() string { return "runtime channel exec failed: " + e.class }
func (e *execError) Unwrap() error { return e.ctx }

// execClass names a dispatcher failure by its wire failure code.
func execClass(err error) string {
	switch {
	case errors.Is(err, errUnavailable):
		return string(failureUnavailable)
	case errors.Is(err, errOverloaded):
		return string(failureOverloaded)
	case errors.Is(err, errExecTimeout):
		return string(failureTimeout)
	case errors.Is(err, errOutputTooLarge):
		return string(failureOutputTooLarge)
	case errors.Is(err, errExecStart):
		return string(failureStart)
	case errors.Is(err, errSlowConsumer):
		return string(failureSlowConsumer)
	}
	return string(failureInternal)
}

// argvIsUTF8 reports whether every element of argv survives the codec's JSON
// strings unchanged.
func argvIsUTF8(argv []string) bool {
	for _, a := range argv {
		if !utf8.ValidString(a) {
			return false
		}
	}
	return true
}

// checkExec refuses locally, with nothing sent, a request the connection
// could not carry: an empty argv, an ended ctx, or a serialized control frame
// above the codec's limit (stdin travels base64).
func checkExec(ctx context.Context, argv []string, stdin []byte) error {
	if len(argv) == 0 || argv[0] == "" {
		return errors.New("runtime channel exec needs a non-empty argv")
	}
	// The codec carries argv as JSON strings, which replace invalid UTF-8; the
	// facade refuses such an argv before the size probe, which would otherwise
	// count each invalid byte as a six-byte escape.
	if !argvIsUTF8(argv) {
		return errors.New("runtime channel exec needs a valid UTF-8 argv")
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("runtime channel exec not sent: %w", err)
	}
	// The largest request id bounds the real frame from above.
	probe := controlFrame{Request: &request{ID: ^uint64(0), Op: "exec", Args: execArgs{Argv: argv, Stdin: stdin}}}
	if _, err := encodeControl(probe); err != nil {
		return fmt.Errorf("runtime channel exec request exceeds the %d byte control-frame limit", maxControlBytes)
	}
	return nil
}

// Exec runs argv on the box of the launch (session, launchID) and waits for
// its answer. It never waits for a connection, retries or replays: no
// connection, a connection of another launch or a box that has not declared
// proc.exec fails at once. A non-zero exit is returned as a result.
func (h *Hub) Exec(ctx context.Context, session, launchID string, argv []string, stdin []byte) (ExecResult, error) {
	if err := checkExec(ctx, argv, stdin); err != nil {
		return ExecResult{}, err
	}
	if h.isStopping() {
		return ExecResult{}, &execError{class: string(failureUnavailable)}
	}
	if _, ready := h.readiness(session, launchID); !ready {
		return ExecResult{}, &execError{class: string(failureUnavailable)}
	}
	h.mu.Lock()
	entry := h.calls[session]
	h.mu.Unlock()
	if entry == nil {
		return ExecResult{}, &execError{class: string(failureUnavailable)}
	}
	result, err := entry.calls.exec(ctx, execArgs{Argv: argv, Stdin: stdin})
	if err != nil {
		if errors.Is(err, errOutputTooLarge) {
			// The box has no meter; the hub counts the overflow it was told of.
			h.metrics.addOutputTooLarge()
		}
		failure := &execError{class: execClass(err)}
		if ctx.Err() != nil {
			failure.ctx = ctx.Err()
		}
		return ExecResult{}, failure
	}
	return ExecResult{Exit: result.Exit, Stdout: result.Out, Stderr: result.Err}, nil
}

// BoxSecretData returns a fresh map usable as the Secret data of one launch:
// settings.json, endpoint, launch_key, tls_mode and, in pinned mode only,
// tls_pin. The launch key is derived for exactly (session, launchID). Neither
// the master key nor any other key leaves the package.
func (h *Hub) BoxSecretData(session, launchID string) (map[string][]byte, error) {
	if session == "" {
		return nil, errors.New("deriving box secret: session is required")
	}
	if !canonicalLaunchID(launchID) {
		return nil, errors.New("deriving box secret: launch id must be 32 lowercase hex characters")
	}
	key, err := deriveLaunchKey(h.master, session, launchID)
	if err != nil {
		return nil, err
	}
	data := map[string][]byte{
		"settings.json": append([]byte(nil), h.settings...),
		"endpoint":      []byte(h.cfg.Endpoint),
		"launch_key":    []byte(hex.EncodeToString(key)),
		"tls_mode":      []byte(h.cfg.TLSMode),
	}
	if h.cfg.TLSMode == tlsModePinned {
		data["tls_pin"] = []byte(hex.EncodeToString(h.pin))
	}
	return data, nil
}

// lifetimeDeadlines is how long, in handshake deadlines, an accepted
// connection may stay unauthenticated.
const lifetimeDeadlines = 3

// preAuthLifetime is lifetimeDeadlines times deadline, saturating rather than
// wrapping.
func preAuthLifetime(deadline time.Duration) time.Duration {
	if deadline > math.MaxInt64/lifetimeDeadlines {
		return math.MaxInt64
	}
	return lifetimeDeadlines * deadline
}

// connState is where a connection stands with its lifetime. It leaves
// connPending once, for one of the other two.
type connState uint8

const (
	connPending connState = iota
	connAuthenticated
	connClosing
)

// closeNotifyShare is the part of a pre-upgrade phase, one in this many, that
// its reads leave unused, so that a peer still reading gets close_notify before
// the phase ends.
const closeNotifyShare = 10

// trackedConn is an accepted TCP connection beneath the TLS layer, recorded so
// Serve can close every one of them: http.Server never touches a hijacked
// websocket.
//
// Until the peer authenticates, one timer bounds the connection's whole life:
// expiry closes the socket, which ends any read or write blocked on it, whatever
// deadlines are set then.
//
// Until the upgrade it also keeps write deadlines inside the phase they are set
// in. crypto/tls allows close_notify five seconds of its own before it closes
// the socket, which would hold the slot of a peer that stopped reading that far
// past the handshake deadline.
type trackedConn struct {
	net.Conn
	hub      *Hub
	once     sync.Once
	closeErr error
	slot     uint64        // in hub.peers
	reserve  time.Duration // what a phase's reads leave for close_notify

	mu           sync.Mutex // guards the fields below; not held while closing
	upgraded     bool       // from then on deadlines pass through
	phaseEnd     time.Time  // no write deadline is later
	state        connState
	stopLifetime func() // stops the lifetime timer; nil until armed
}

// SetReadDeadline sets t. Before the upgrade a t that is ahead starts a phase
// ending at t, and reads stop short of it by the reserve. net/http also sets
// zero and long-past deadlines, to clear one and to abort a read.
func (c *trackedConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.upgraded && t.After(time.Now()) {
		c.phaseEnd, t = t, t.Add(-c.reserve)
	}
	return c.Conn.SetReadDeadline(t)
}

// SetWriteDeadline sets t, cut short before the upgrade to the end of the
// phase. A write deadline set before any read deadline ends a phase itself.
func (c *trackedConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.upgraded && !t.IsZero() {
		if c.phaseEnd.IsZero() {
			c.phaseEnd = t
		}
		if t.After(c.phaseEnd) {
			t = c.phaseEnd
		}
	}
	return c.Conn.SetWriteDeadline(t)
}

// upgrade ends the phase bounds: the websocket sets its own deadlines.
func (c *trackedConn) upgrade() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.upgraded = true
}

// beneathTLS returns the trackedConn under a connection of Serve's listener,
// which is TLS over trackedListener.
func beneathTLS(conn net.Conn) *trackedConn { return conn.(*tls.Conn).NetConn().(*trackedConn) }

// startLifetime arms the timer that closes c unless it authenticates first.
func (c *trackedConn) startLifetime() {
	arm := c.hub.afterFunc
	if arm == nil {
		arm = func(after time.Duration, expire func()) func() {
			timer := time.AfterFunc(after, expire)
			return func() { timer.Stop() }
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopLifetime = arm(preAuthLifetime(c.hub.cfg.HandshakeDeadline), c.expire)
}

// leavePending moves a pending connection to next and stops its lifetime timer.
// It reports false, changing nothing, once the connection has left connPending.
func (c *trackedConn) leavePending(next connState) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != connPending {
		return false
	}
	c.state = next
	if c.stopLifetime != nil {
		c.stopLifetime()
	}
	return true
}

// expire ends the lifetime of a connection that is still pending. A timer that
// fired as the peer authenticated changes nothing.
func (c *trackedConn) expire() {
	if c.leavePending(connClosing) {
		_ = c.Close()
	}
}

// releaseSlot records that the peer has authenticated: the lifetime ends and
// the MaxPreAuth slot is free. A closing connection keeps its slot until Close
// has closed the socket.
func (c *trackedConn) releaseSlot() {
	if c.leavePending(connAuthenticated) {
		c.hub.peers.release(c.slot)
	}
}

// Close closes the socket and then frees its MaxPreAuth slot, which is not free
// while the socket is open. An overlapping Close waits for the first one.
func (c *trackedConn) Close() error {
	c.once.Do(func() {
		c.leavePending(connClosing)
		c.closeErr = c.Conn.Close()
		c.hub.peers.release(c.slot) // nothing to free once authenticated
		c.hub.mu.Lock()
		delete(c.hub.conns, c)
		c.hub.mu.Unlock()
	})
	return c.closeErr
}

type trackedListener struct {
	net.Listener
	hub *Hub
}

// Accept returns the next connection that fits under MaxPreAuth, closing any
// that does not before it can cost a TLS handshake.
func (l trackedListener) Accept() (net.Conn, error) {
	for {
		raw, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		slot, err := l.hub.peers.admit()
		if err != nil {
			_ = raw.Close()
			continue
		}
		return l.track(&trackedConn{Conn: raw, hub: l.hub, slot: slot, reserve: l.hub.cfg.HandshakeDeadline / closeNotifyShare})
	}
}

// track records conn for Serve to close and starts its lifetime, refusing it
// once the hub is stopping.
func (l trackedListener) track(conn *trackedConn) (net.Conn, error) {
	l.hub.mu.Lock()
	defer l.hub.mu.Unlock()
	if l.hub.stopping {
		_ = conn.Conn.Close()
		return nil, net.ErrClosed
	}
	l.hub.conns[conn] = struct{}{}
	conn.startLifetime()
	return conn, nil
}

// beginServe marks the hub as serving; it reports false if Serve already ran.
func (h *Hub) beginServe() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.served {
		return false
	}
	h.served = true
	return true
}

// admitHandler counts a request handler unless the hub is stopping.
func (h *Hub) admitHandler() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping {
		return false
	}
	h.handlers.Add(1)
	return true
}

// stop refuses later registrations and closes every accepted connection.
func (h *Hub) stop() {
	h.mu.Lock()
	h.stopping = true
	open := make([]*trackedConn, 0, len(h.conns))
	for conn := range h.conns {
		open = append(open, conn)
	}
	h.mu.Unlock()
	for _, conn := range open {
		_ = conn.Close()
	}
}

// Serve serves boxes on listener, which the caller bound, until ctx ends. It
// speaks TLS 1.3 and HTTP/1.1 only and can be called once. When ctx ends it
// stops accepting, closes every accepted connection in every stage, fails
// every pending Exec as unavailable and returns, with the listener closed,
// after the connection handlers have ended. It returns nil when ctx ended and
// an error otherwise.
func (h *Hub) Serve(ctx context.Context, listener net.Listener) error {
	if !h.beginServe() {
		_ = listener.Close()
		return errors.New("runtime channel hub already served")
	}
	tlsConfig := hubTLSConfig(h.identity)
	tlsConfig.NextProtos = []string{"http/1.1"}
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !h.admitHandler() {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			defer h.handlers.Done()
			h.inner.ServeHTTP(w, r)
		}),
		// These bound each phase before the upgrade: the TLS handshake, and the
		// request with its body and response. The upgrade clears them, and the
		// authentication handshake sets its own. trackedConn keeps close_notify
		// inside them. A write crypto/tls makes on its own during a read, or
		// the 101, is outside them: the connection's lifetime ends those.
		ReadTimeout:    h.cfg.HandshakeDeadline,
		WriteTimeout:   h.cfg.HandshakeDeadline,
		MaxHeaderBytes: hubMaxHeaderBytes,
		TLSNextProto:   map[string]func(*http.Server, *tls.Conn, http.Handler){},
		BaseContext:    func(net.Listener) context.Context { return ctx },
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, authenticatedKey{}, beneathTLS(conn).releaseSlot)
		},
		ConnState: func(conn net.Conn, state http.ConnState) {
			if state == http.StateHijacked {
				beneathTLS(conn).upgrade()
			}
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}
	// One request per connection, so no unauthenticated idle phase exists.
	server.SetKeepAlivesEnabled(false)
	failed := make(chan error, 1)
	go func() {
		failed <- server.Serve(tls.NewListener(trackedListener{Listener: listener, hub: h}, tlsConfig))
	}()
	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-failed:
		failed <- serveErr
	}
	h.stop()
	_ = server.Close()
	_ = listener.Close()
	<-failed
	h.handlers.Wait()
	if ctx.Err() != nil {
		return nil
	}
	if serveErr == nil {
		serveErr = errors.New("runtime channel listener stopped")
	}
	return fmt.Errorf("serving runtime channel: %w", serveErr)
}

package boxchannel

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"io"
	"net"

	"github.com/gorilla/websocket"
)

const (
	// authCloseCode is the one websocket close code (policy violation, 1008)
	// every authentication refusal uses, so a peer learns nothing about which
	// check failed.
	authCloseCode = 1008

	failureClassStale     = "stale_launch"
	failureClassMalformed = "malformed_hello"
	failureClassUnsynced  = "pod_cache_unsynced"
	failureClassVerifier  = "pod_verifier_error"
	failureClassProof     = "bad_proof"
	failureClassOrder     = "out_of_order"
	failureClassRegister  = "register_failed"
	failureClassEntropy   = "entropy_failure"
	failureClassExporter  = "exporter_unavailable"

	// Read failures before authentication, by cause.
	failureClassOversize  = "hello_too_large"
	failureClassTimeout   = "handshake_timeout"
	failureClassTransport = "read_failed"
)

// authFailure is a redacted refusal: the close code the peer sees and a
// low-cardinality class for diagnostics. It carries no input or credential.
type authFailure struct {
	closeCode int
	class     string
}

// Error reports the class only.
func (f *authFailure) Error() string { return "box authentication refused: " + f.class }

type authStage int

const (
	stageHello authStage = iota
	stageChallenged
	stageAuthenticated
	stageFailed
)

// authSession is one connection's handshake state machine. It is driven by a
// single goroutine and copied per connection by the hub.
type authSession struct {
	metrics  *channelMetrics
	master   []byte
	exporter []byte
	nonce    func() ([]byte, error)
	synced   func() bool
	verify   func(context.Context, string, string, string) (bool, error)
	register func(hello) error
	onData   func(controlFrame)

	stage  authStage
	key    []byte
	hello  hello
	nonceH []byte
}

// validate reports the first hook or key the handshake cannot run without.
func (s *authSession) validate() error {
	switch {
	case s.metrics == nil:
		return errors.New("authentication needs metrics")
	case len(s.master) == 0:
		return errors.New("authentication needs a master key")
	case s.nonce == nil:
		return errors.New("authentication needs a nonce source")
	case s.synced == nil:
		return errors.New("authentication needs a pod cache sync check")
	case s.verify == nil:
		return errors.New("authentication needs a pod verifier")
	case s.register == nil:
		return errors.New("authentication needs a registration hook")
	case s.onData == nil:
		return errors.New("authentication needs a data hook")
	}
	return nil
}

func (s *authSession) fail(class string) error {
	s.stage = stageFailed
	s.key, s.nonceH = nil, nil
	s.metrics.addAuthFailure(class)
	return &authFailure{closeCode: authCloseCode, class: class}
}

// readFailureClass names why a pre-authentication read ended, so an attacker's
// oversize or stalled connection is not counted as a malformed hello.
func readFailureClass(err error) string {
	var network net.Error
	switch {
	case errors.Is(err, websocket.ErrReadLimit), errors.Is(err, errHelloTooLarge):
		return failureClassOversize
	case errors.Is(err, errHandshakeDeadline), errors.As(err, &network) && network.Timeout():
		return failureClassTimeout
	}
	return failureClassTransport
}

// canonicalLaunchID reports whether id is 32 lowercase hex characters.
func canonicalLaunchID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// acceptHello validates the box's hello, verifies the pod behind it, and
// returns the hub's challenge. Nothing is registered or dispatched yet.
func (s *authSession) acceptHello(ctx context.Context, message hello) (hubProof, error) {
	if s.stage != stageHello {
		return hubProof{}, s.fail(failureClassOrder)
	}
	if message.Session == "" || message.PodName == "" || message.PodUID == "" || message.BootID == "" ||
		len(message.NonceB) != nonceLength || message.BundleDigest != "" {
		return hubProof{}, s.fail(failureClassMalformed)
	}
	if !canonicalLaunchID(message.LaunchID) {
		return hubProof{}, s.fail(failureClassStale)
	}
	if s.synced == nil || !s.synced() {
		return hubProof{}, s.fail(failureClassUnsynced)
	}
	if s.verify == nil {
		return hubProof{}, s.fail(failureClassVerifier)
	}
	ok, err := s.verify(ctx, message.PodName, message.PodUID, message.LaunchID)
	if err != nil {
		return hubProof{}, s.fail(failureClassVerifier)
	}
	if !ok {
		return hubProof{}, s.fail(failureClassStale)
	}
	key, err := deriveLaunchKey(s.master, message.Session, message.LaunchID)
	if err != nil {
		return hubProof{}, s.fail(failureClassMalformed)
	}
	nonceH, err := s.nonce()
	if err != nil || len(nonceH) != nonceLength {
		return hubProof{}, s.fail(failureClassEntropy)
	}
	proof, err := handshakeProof(key, proofLabelHub, message.NonceB, nonceH, s.exporter)
	if err != nil {
		return hubProof{}, s.fail(failureClassExporter)
	}
	s.stage, s.key, s.hello, s.nonceH = stageChallenged, key, message, nonceH
	return hubProof{NonceH: nonceH, ProofH: proof}, nil
}

// acceptProof checks the box's proof in constant time and, only on success,
// registers the connection.
func (s *authSession) acceptProof(message boxProof) error {
	if s.stage != stageChallenged {
		return s.fail(failureClassOrder)
	}
	want, err := handshakeProof(s.key, proofLabelBox, s.nonceH, s.hello.NonceB, s.exporter)
	if err != nil {
		return s.fail(failureClassExporter)
	}
	if !hmac.Equal(want, message.ProofB) {
		return s.fail(failureClassProof)
	}
	if err := s.register(s.hello); err != nil {
		return s.fail(failureClassRegister)
	}
	s.stage, s.key, s.nonceH = stageAuthenticated, nil, nil
	return nil
}

// receiveData admits a post-authentication frame to dispatch; before
// authentication completes, nothing is dispatched.
func (s *authSession) receiveData(frame controlFrame) error {
	if s.stage != stageAuthenticated {
		return errors.New("data frame before authentication")
	}
	if s.onData == nil {
		return errors.New("no data hook to receive the frame")
	}
	s.onData(frame)
	return nil
}

// makeBoxProof verifies the hub's proof and only then returns the box's own,
// so a rogue hub never obtains a proof it can replay.
func makeBoxProof(key []byte, challenge hubProof, nonceB, exporter []byte) ([]byte, error) {
	want, err := handshakeProof(key, proofLabelHub, nonceB, challenge.NonceH, exporter)
	if err != nil {
		return nil, fmt.Errorf("verifying hub proof: %w", err)
	}
	if len(challenge.NonceH) != nonceLength || !hmac.Equal(want, challenge.ProofH) {
		return nil, errors.New("hub proof is not valid for this connection")
	}
	proof, err := handshakeProof(key, proofLabelBox, challenge.NonceH, nonceB, exporter)
	if err != nil {
		return nil, fmt.Errorf("computing box proof: %w", err)
	}
	return proof, nil
}

// randomNonce reads a fresh 32-byte nonce from random.
func randomNonce(random io.Reader) ([]byte, error) {
	nonce := make([]byte, nonceLength)
	if _, err := io.ReadFull(random, nonce); err != nil {
		return nil, fmt.Errorf("generating nonce: %w", err)
	}
	return nonce, nil
}

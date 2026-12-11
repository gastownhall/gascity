package boxchannel

import "errors"

// RED stubs: compiling placeholders that behave wrongly on purpose so the new
// tests fail at runtime. The GREEN commit deletes this file.

const (
	failureClassOversize  = "hello_too_large"
	failureClassTimeout   = "handshake_timeout"
	failureClassTransport = "read_failed"
)

var (
	errHelloTooLarge     = errors.New("hello over the cap")
	errHandshakeDeadline = errors.New("handshake deadline expired")
)

func newHub(h hub) (*hub, error) { return &h, nil }

func readFailureClass(error) string { return failureClassMalformed }

func (d *dispatcher) completeOn(_ uint64, answer response)      { d.complete(answer) }
func (d *dispatcher) failOn(_ uint64, failure failureFrame)     { d.fail(failure) }
func (d *dispatcher) setCapabilitiesOn(_ uint64, caps []string) { d.setCapabilities(caps) }

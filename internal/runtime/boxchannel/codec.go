package boxchannel

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Wire limits that are protocol constants, never operator settings.
const (
	// maxControlBytes bounds one serialized TEXT control frame, inclusive.
	maxControlBytes = 1 << 20
	// maxChunkPayload bounds the payload of one BINARY frame.
	maxChunkPayload = 64 << 10
	// chunkHeaderBytes is the big-endian stream id that starts every BINARY frame.
	chunkHeaderBytes = 4
)

// The frame types below are the wire vocabulary. P2 uses only the protocol
// and exec operations; the codec selects a flat JSON shape per frame.

type execArgs struct {
	Argv  []string `json:"argv,omitempty"`
	Stdin []byte   `json:"stdin,omitempty"`
}

type request struct {
	ID   uint64   `json:"id"`
	Op   string   `json:"op"`
	Args execArgs `json:"args"`
}

type response struct {
	ID   uint64 `json:"id"`
	Exit int    `json:"exit"`
	Out  []byte `json:"out,omitempty"`
	Err  []byte `json:"err,omitempty"`
}

type hello struct {
	Session      string `json:"session"`
	LaunchID     string `json:"launch_id"`
	PodName      string `json:"pod_name"`
	PodUID       string `json:"pod_uid"`
	BootID       string `json:"boot_id"`
	BoxVersion   string `json:"box_version"`
	BundleDigest string `json:"bundle_digest"`
	NonceB       []byte `json:"nonce_b"`
}

type hubProof struct {
	NonceH []byte `json:"nonce_h"`
	ProofH []byte `json:"proof_h"`
}

type boxProof struct {
	ProofB []byte `json:"proof_b"`
}

type cancelFrame struct {
	ID uint64 `json:"id"`
}

type failureCode string

const (
	failureOutputTooLarge failureCode = "output_too_large"
	failureStart          failureCode = "start_failed"
	failureTimeout        failureCode = "timeout"
	failureOverloaded     failureCode = "overloaded"
	failureUnavailable    failureCode = "unavailable"
	failureSlowConsumer   failureCode = "slow_consumer"
	failureInternal       failureCode = "internal_error"
)

type failureFrame struct {
	ID      uint64      `json:"id"`
	Code    failureCode `json:"error"`
	Message string      `json:"message,omitempty"`
}

// controlFrame is a typed sum. Its codec selects the flat wire shape; the Go
// field names here are not a nested JSON envelope.
type controlFrame struct {
	Request  *request
	Response *response
	Hello    *hello
	HubProof *hubProof
	BoxProof *boxProof
	Cancel   *cancelFrame
	Failure  *failureFrame
}

// wireExecArgs is the exec argument record. Pointers keep an absent field
// distinct from an empty one so empty stdin and an empty argv round-trip.
type wireExecArgs struct {
	Argv  *[]string `json:"argv,omitempty"`
	Stdin *[]byte   `json:"stdin,omitempty"`
}

type wireRequest struct {
	ID   uint64       `json:"id"`
	Op   string       `json:"op"`
	Args wireExecArgs `json:"args"`
}

type wireResponse struct {
	ID   uint64  `json:"id"`
	Exit int     `json:"exit"`
	Out  *[]byte `json:"out,omitempty"`
	Err  *[]byte `json:"err,omitempty"`
}

func presentBytes(b []byte) *[]byte {
	if b == nil {
		return nil
	}
	return &b
}

func absentBytes(p *[]byte) []byte {
	if p == nil {
		return nil
	}
	if *p == nil {
		return []byte{}
	}
	return *p
}

// encodeControl serializes exactly one member of the typed sum as a flat JSON
// object and refuses a result above the control limit.
func encodeControl(frame controlFrame) ([]byte, error) {
	var (
		wire any
		n    int
	)
	if frame.Request != nil {
		n++
		args := wireExecArgs{Stdin: presentBytes(frame.Request.Args.Stdin)}
		if frame.Request.Args.Argv != nil {
			args.Argv = &frame.Request.Args.Argv
		}
		wire = wireRequest{ID: frame.Request.ID, Op: frame.Request.Op, Args: args}
	}
	if frame.Response != nil {
		n++
		wire = wireResponse{ID: frame.Response.ID, Exit: frame.Response.Exit, Out: presentBytes(frame.Response.Out), Err: presentBytes(frame.Response.Err)}
	}
	if frame.Hello != nil {
		n++
		wire = *frame.Hello
	}
	if frame.HubProof != nil {
		n++
		wire = *frame.HubProof
	}
	if frame.BoxProof != nil {
		n++
		wire = *frame.BoxProof
	}
	if frame.Cancel != nil {
		n++
		wire = *frame.Cancel
	}
	if frame.Failure != nil {
		n++
		wire = *frame.Failure
	}
	if n != 1 {
		return nil, fmt.Errorf("encoding control frame: exactly one member must be set, got %d", n)
	}
	data, err := json.Marshal(wire)
	if err != nil {
		return nil, fmt.Errorf("encoding control frame: %w", err)
	}
	if len(data) > maxControlBytes {
		return nil, fmt.Errorf("encoding control frame: %d serialized bytes exceed the %d byte limit", len(data), maxControlBytes)
	}
	return data, nil
}

// decodeControl parses one untrusted TEXT frame. The discriminating field set
// selects the member; unknown fields, unknown shapes, trailing data and
// oversize input are refused.
func decodeControl(data []byte) (controlFrame, error) {
	if len(data) > maxControlBytes {
		return controlFrame{}, fmt.Errorf("decoding control frame: %d bytes exceed the %d byte limit", len(data), maxControlBytes)
	}
	var keys frameKeys
	if err := strictUnmarshal(data, &keys); err != nil {
		return controlFrame{}, fmt.Errorf("decoding control frame: %w", err)
	}
	switch {
	case keys.has("op"):
		return decodeRequest(data, keys)
	case keys.has("exit"):
		return decodeResponse(data, keys)
	case keys.has("nonce_b", "session"):
		return decodeHello(data, keys)
	case keys.has("nonce_h", "proof_h"):
		return decodeHubProof(data, keys)
	case keys.has("proof_b"):
		return decodeBoxProof(data)
	case keys.has("error"):
		return decodeFailure(data, keys)
	case len(keys) == 1 && keys.has("id"):
		return decodeCancel(data)
	}
	return controlFrame{}, errors.New("decoding control frame: unknown frame shape")
}

// frameKeys is the set of top-level fields a frame carries.
type frameKeys map[string]json.RawMessage

// has reports whether any of names is present.
func (k frameKeys) has(names ...string) bool {
	for _, name := range names {
		if _, ok := k[name]; ok {
			return true
		}
	}
	return false
}

func decodeRequest(data []byte, keys frameKeys) (controlFrame, error) {
	var w wireRequest
	if err := strictUnmarshalFields(data, &w); err != nil {
		return controlFrame{}, fmt.Errorf("decoding request frame: %w", err)
	}
	if !keys.has("id") || !keys.has("args") {
		return controlFrame{}, errors.New("decoding request frame: id and args are required")
	}
	req := &request{ID: w.ID, Op: w.Op}
	if w.Args.Argv != nil {
		req.Args.Argv = *w.Args.Argv
		if req.Args.Argv == nil {
			req.Args.Argv = []string{}
		}
	}
	req.Args.Stdin = absentBytes(w.Args.Stdin)
	return controlFrame{Request: req}, nil
}

func decodeResponse(data []byte, keys frameKeys) (controlFrame, error) {
	var w wireResponse
	if err := strictUnmarshalFields(data, &w); err != nil {
		return controlFrame{}, fmt.Errorf("decoding response frame: %w", err)
	}
	if !keys.has("id") {
		return controlFrame{}, errors.New("decoding response frame: id is required")
	}
	return controlFrame{Response: &response{ID: w.ID, Exit: w.Exit, Out: absentBytes(w.Out), Err: absentBytes(w.Err)}}, nil
}

func decodeHello(data []byte, keys frameKeys) (controlFrame, error) {
	var h hello
	if err := strictUnmarshalFields(data, &h); err != nil {
		return controlFrame{}, fmt.Errorf("decoding hello frame: %w", err)
	}
	if len(keys) != 8 {
		return controlFrame{}, errors.New("decoding hello frame: every hello field is required")
	}
	return controlFrame{Hello: &h}, nil
}

func decodeHubProof(data []byte, keys frameKeys) (controlFrame, error) {
	var h hubProof
	if err := strictUnmarshalFields(data, &h); err != nil {
		return controlFrame{}, fmt.Errorf("decoding hub proof frame: %w", err)
	}
	if len(keys) != 2 {
		return controlFrame{}, errors.New("decoding hub proof frame: nonce_h and proof_h are required")
	}
	return controlFrame{HubProof: &h}, nil
}

func decodeBoxProof(data []byte) (controlFrame, error) {
	var b boxProof
	if err := strictUnmarshalFields(data, &b); err != nil {
		return controlFrame{}, fmt.Errorf("decoding box proof frame: %w", err)
	}
	return controlFrame{BoxProof: &b}, nil
}

func decodeFailure(data []byte, keys frameKeys) (controlFrame, error) {
	var f failureFrame
	if err := strictUnmarshalFields(data, &f); err != nil {
		return controlFrame{}, fmt.Errorf("decoding failure frame: %w", err)
	}
	if !keys.has("id") || f.Code == "" {
		return controlFrame{}, errors.New("decoding failure frame: id and error are required")
	}
	return controlFrame{Failure: &f}, nil
}

func decodeCancel(data []byte) (controlFrame, error) {
	var c cancelFrame
	if err := strictUnmarshalFields(data, &c); err != nil {
		return controlFrame{}, fmt.Errorf("decoding cancel frame: %w", err)
	}
	return controlFrame{Cancel: &c}, nil
}

// strictUnmarshal decodes exactly one JSON value and nothing after it.
func strictUnmarshal(data []byte, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after the frame")
	}
	return nil
}

// strictUnmarshalFields is strictUnmarshal that also refuses unknown fields.
func strictUnmarshalFields(data []byte, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after the frame")
	}
	return nil
}

// encodeChunk prefixes payload with its big-endian stream id.
func encodeChunk(stream uint32, payload []byte) ([]byte, error) {
	if len(payload) > maxChunkPayload {
		return nil, fmt.Errorf("encoding binary frame: payload %d bytes exceeds the %d byte limit", len(payload), maxChunkPayload)
	}
	wire := make([]byte, chunkHeaderBytes+len(payload))
	binary.BigEndian.PutUint32(wire, stream)
	copy(wire[chunkHeaderBytes:], payload)
	return wire, nil
}

// decodeChunk splits an untrusted BINARY frame into stream id and payload.
// A header-only frame is legal; fewer than four bytes is malformed.
func decodeChunk(wire []byte) (uint32, []byte, error) {
	if len(wire) < chunkHeaderBytes {
		return 0, nil, fmt.Errorf("decoding binary frame: %d bytes is shorter than the %d byte header", len(wire), chunkHeaderBytes)
	}
	if len(wire) > chunkHeaderBytes+maxChunkPayload {
		return 0, nil, fmt.Errorf("decoding binary frame: %d bytes exceeds the %d byte limit", len(wire), chunkHeaderBytes+maxChunkPayload)
	}
	return binary.BigEndian.Uint32(wire), wire[chunkHeaderBytes:], nil
}

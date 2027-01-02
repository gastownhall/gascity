package boxchannel

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"reflect"
	"testing"
)

func controlFramesForTest() []struct {
	name  string
	frame controlFrame
} {
	cases := []struct {
		name  string
		frame controlFrame
	}{
		{"protocol request", controlFrame{Request: &request{ID: 1, Op: "protocol"}}},
		{"exec request", controlFrame{Request: &request{ID: math.MaxUint64, Op: "exec", Args: execArgs{
			Argv: []string{"tool", "雪", "quoted ' argument", "line\nbreak", "--", "-flag", ""}, Stdin: []byte{0, 255, 128, '\n'},
		}}}},
		{"exec without stdin", controlFrame{Request: &request{ID: 2, Op: "exec", Args: execArgs{Argv: []string{"true"}}}}},
		{"exec with empty stdin", controlFrame{Request: &request{ID: 3, Op: "exec", Args: execArgs{Argv: []string{"true"}, Stdin: []byte{}}}}},
		{"protocol response", controlFrame{Response: &response{ID: 1, Exit: 0, Out: []byte(`{"version":0,"capabilities":["proc.exec"],"locality":"remote"}`)}}},
		{"success", controlFrame{Response: &response{ID: 1, Exit: 0}}},
		{"binary output and stderr", controlFrame{Response: &response{ID: math.MaxUint64, Exit: 42, Out: []byte{0, 255, 128}, Err: []byte("error\n雪")}}},
		{"hello", controlFrame{Hello: &hello{Session: "session-a", LaunchID: "00112233445566778899aabbccddeeff", PodName: "pod-a", PodUID: "uid-a", BootID: "ffeeddccbbaa99887766554433221100", BoxVersion: "test", BundleDigest: "", NonceB: bytes.Repeat([]byte{7}, 32)}}},
		{"hub proof", controlFrame{HubProof: &hubProof{NonceH: bytes.Repeat([]byte{8}, 32), ProofH: bytes.Repeat([]byte{9}, 32)}}},
		{"box proof", controlFrame{BoxProof: &boxProof{ProofB: bytes.Repeat([]byte{10}, 32)}}},
		{"cancel", controlFrame{Cancel: &cancelFrame{ID: 2}}},
	}
	for _, code := range []failureCode{failureOutputTooLarge, failureStart, failureTimeout, failureOverloaded, failureUnavailable, failureSlowConsumer, failureInternal} {
		cases = append(cases, struct {
			name  string
			frame controlFrame
		}{"operation error " + string(code), controlFrame{Failure: &failureFrame{ID: 7, Code: code, Message: "operation refused"}}})
	}
	return cases
}

func TestControlFrameRoundTrips(t *testing.T) {
	for _, test := range controlFramesForTest() {
		t.Run(test.name, func(t *testing.T) {
			wire, err := encodeControl(test.frame)
			if err != nil {
				t.Fatal(err)
			}
			got, err := decodeControl(wire)
			if err != nil {
				t.Fatalf("decode encoded frame: %v", err)
			}
			if !reflect.DeepEqual(got, test.frame) {
				t.Fatalf("control frame lost typed fields: got %#v, want %#v", got, test.frame)
			}
		})
	}
}

func TestExecOutputUsesBase64ByteStrings(t *testing.T) {
	out, stderr := []byte{0, 255, 128, '\n'}, []byte{254, 0, 'e'}
	wire, err := encodeControl(controlFrame{Response: &response{ID: 7, Exit: 42, Out: out, Err: stderr}})
	if err != nil {
		t.Fatal(err)
	}
	var fields struct {
		ID   uint64 `json:"id"`
		Exit int    `json:"exit"`
		Out  string `json:"out"`
		Err  string `json:"err"`
	}
	if err := json.Unmarshal(wire, &fields); err != nil {
		t.Fatal(err)
	}
	if fields.ID != 7 || fields.Exit != 42 || fields.Out != base64.StdEncoding.EncodeToString(out) || fields.Err != base64.StdEncoding.EncodeToString(stderr) {
		t.Fatalf("exec wire changed byte strings or result: %+v", fields)
	}
}

func TestControlDecoderRejectsMalformedOrUnknownFrames(t *testing.T) {
	for _, input := range []string{
		"", "{", "[]", "null", "{}", `{"event":"untrusted-new-frame"}`,
		`{"id":1,"op":"protocol","args":{}} {"id":2,"op":"protocol","args":{}}`,
		`{"id":1,"exit":0,"out":"not base64!","err":""}`,
		`{"id":"wrong-type","op":"exec","args":{"argv":["true"]}}`,
		`{"id":-1,"op":"exec","args":{"argv":["true"]}}`,
		`{"id":18446744073709551616,"op":"exec","args":{"argv":["true"]}}`,
	} {
		t.Run(input, func(t *testing.T) {
			if _, err := decodeControl([]byte(input)); err == nil {
				t.Fatalf("accepted malformed/unknown frame %q", input)
			}
		})
	}
}

func TestControlEncoderEnforcesEncodedByteLimit(t *testing.T) {
	for _, rawBytes := range []int{512 << 10, 1 << 20} {
		wire, err := encodeControl(controlFrame{Response: &response{ID: 1, Out: bytes.Repeat([]byte{255}, rawBytes)}})
		if rawBytes == 512<<10 {
			if err != nil || len(wire) == 0 || len(wire) > 1<<20 {
				t.Errorf("512 KiB raw byte output should fit encoded control cap: size=%d err=%v", len(wire), err)
			}
		} else if err == nil {
			t.Error("accepted a response whose base64 encoding exceeds 1 MiB")
		}
	}
}

func TestUnknownOperationDecodesWithoutBecomingUnknownFrame(t *testing.T) {
	frame, err := decodeControl([]byte(`{"id":7,"op":"not-a-P2-operation","args":{}}`))
	if err != nil || frame.Request == nil || frame.Request.ID != 7 || frame.Request.Op != "not-a-P2-operation" {
		t.Fatalf("unknown operation lost its request identity before exit-2 dispatch: frame=%+v err=%v", frame, err)
	}
}

func TestControlLimitCountsSerializedBytes(t *testing.T) {
	// JSON whitespace is legal and lets this exercise the actual byte limit
	// independently of string/base64 escaping or the encoder's field order.
	valid := []byte(`{"id":1,"op":"protocol","args":{}}`)
	for _, size := range []int{(1 << 20) - 1, 1 << 20, (1 << 20) + 1} {
		wire := append(bytes.Clone(valid), bytes.Repeat([]byte{' '}, size-len(valid))...)
		frame, err := decodeControl(wire)
		if size > 1<<20 {
			if err == nil {
				t.Errorf("accepted %d-byte control frame above 1 MiB", size)
			}
		} else if err != nil || frame.Request == nil || frame.Request.Op != "protocol" {
			t.Errorf("%d-byte legal control: frame=%+v err=%v", size, frame, err)
		}
	}
}

func TestBinaryChunkRoundTripAndNetworkByteOrder(t *testing.T) {
	for _, id := range []uint32{0, 1, 0x01020304, math.MaxUint32} {
		for _, payload := range [][]byte{nil, {0}, {0, 255, 128}, bytes.Repeat([]byte{7}, 64<<10)} {
			wire, err := encodeChunk(id, payload)
			if err != nil {
				t.Fatal(err)
			}
			if len(wire) != 4+len(payload) {
				t.Fatalf("binary frame length = %d, want header 4 + payload %d", len(wire), len(payload))
			}
			if binary.BigEndian.Uint32(wire[:4]) != id {
				t.Fatal("stream id is not four-byte big endian")
			}
			gotID, got, err := decodeChunk(wire)
			if err != nil || gotID != id || !bytes.Equal(got, payload) {
				t.Fatalf("binary round trip: id=%d payload=%x err=%v", gotID, got, err)
			}
		}
	}
}

func TestBinaryChunkRejectsTruncatedAndOversizeFrames(t *testing.T) {
	// W1 caps payload at 64 KiB, plus the four-byte stream-id header.
	for _, size := range []int{0, 1, 2, 3, (64 << 10) + 5} {
		if _, _, err := decodeChunk(make([]byte, size)); err == nil {
			t.Errorf("accepted %d-byte binary frame", size)
		}
	}
	if _, err := encodeChunk(1, make([]byte, (64<<10)+1)); err == nil {
		t.Error("encoder accepted payload above 64 KiB")
	}
}

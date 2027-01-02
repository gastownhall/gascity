package boxchannel

import (
	"bytes"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"testing"
)

//go:embed testdata/handshake-vectors.json
var handshakeVectorJSON []byte

// Expected answers were computed independently with Python's hashlib/hmac and
// RFC 5869 extract/expand, with a zero salt, one expansion block and no module.
// The fixture records the actual inputs as well as the intermediate messages,
// so a reviewer can distinguish an encoding change from a hash mismatch.
type handshakeVector struct {
	Session  string `json:"session"`
	LaunchID string `json:"launch_id"`
	Master   string `json:"master"`
	NonceB   string `json:"nonce_b"`
	NonceH   string `json:"nonce_h"`
	Exporter string `json:"exporter"`
	Info     string `json:"info"`
	Key      string `json:"key"`
	HubInput string `json:"hub_input"`
	BoxInput string `json:"box_input"`
	ProofH   string `json:"proof_h"`
	ProofB   string `json:"proof_b"`
}

func readHandshakeVectors(t *testing.T) []handshakeVector {
	t.Helper()
	var fixture struct {
		Vectors []handshakeVector `json:"vectors"`
	}
	if err := json.Unmarshal(handshakeVectorJSON, &fixture); err != nil {
		t.Fatal(err)
	}
	vectors := fixture.Vectors
	if len(vectors) != 2 {
		t.Fatalf("known-answer vectors = %d, want ASCII and Unicode cases", len(vectors))
	}
	return vectors
}

func TestStandardLibraryHKDFMatchesIndependentVectors(t *testing.T) {
	for _, vector := range readHandshakeVectors(t) {
		key, err := hkdf.Key(sha256.New, vectorBytes(t, vector.Master), nil, string(vectorBytes(t, vector.Info)), 32)
		if err != nil || !bytes.Equal(key, vectorBytes(t, vector.Key)) {
			t.Fatalf("pinned toolchain HKDF differs from independent known answer for %q: %v", vector.Session, err)
		}
	}
}

func vectorBytes(t *testing.T, value string) []byte {
	t.Helper()
	data, err := hex.DecodeString(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLaunchKeyKnownAnswers(t *testing.T) {
	for _, vector := range readHandshakeVectors(t) {
		t.Run(vector.Session, func(t *testing.T) {
			key, err := deriveLaunchKey(vectorBytes(t, vector.Master), vector.Session, vector.LaunchID)
			if err != nil {
				t.Fatalf("derive launch key: %v", err)
			}
			if !bytes.Equal(key, vectorBytes(t, vector.Key)) {
				t.Fatalf("launch key = %x, want %s", key, vector.Key)
			}
		})
	}
}

func TestMutualProofKnownAnswers(t *testing.T) {
	for _, vector := range readHandshakeVectors(t) {
		for _, side := range []struct {
			label, first, second, want string
		}{
			{"hub", vector.NonceB, vector.NonceH, vector.ProofH},
			{"box", vector.NonceH, vector.NonceB, vector.ProofB},
		} {
			t.Run(vector.Session+"/"+side.label, func(t *testing.T) {
				proof, err := handshakeProof(vectorBytes(t, vector.Key), side.label,
					vectorBytes(t, side.first), vectorBytes(t, side.second), vectorBytes(t, vector.Exporter))
				if err != nil {
					t.Fatalf("compute proof: %v", err)
				}
				if !bytes.Equal(proof, vectorBytes(t, side.want)) {
					t.Fatalf("%s proof = %x, want %s", side.label, proof, side.want)
				}
			})
		}
	}
}

func TestHandshakeVectorByteLayouts(t *testing.T) {
	// This checks the checked-in packet's intermediate bytes independently of
	// the production helpers. The expected proofs remain literal fixture data.
	for _, vector := range readHandshakeVectors(t) {
		t.Run(vector.Session, func(t *testing.T) {
			fields := []struct {
				name, encoded string
				want          [][]byte
			}{
				{"HKDF info", vector.Info, [][]byte{[]byte("gc-box.v1"), []byte(vector.Session), []byte(vector.LaunchID)}},
				{"hub proof", vector.HubInput, [][]byte{[]byte("hub"), vectorBytes(t, vector.NonceB), vectorBytes(t, vector.NonceH), vectorBytes(t, vector.Exporter)}},
				{"box proof", vector.BoxInput, [][]byte{[]byte("box"), vectorBytes(t, vector.NonceH), vectorBytes(t, vector.NonceB), vectorBytes(t, vector.Exporter)}},
			}
			for _, field := range fields {
				remaining := vectorBytes(t, field.encoded)
				for _, want := range field.want {
					if len(remaining) < 4 {
						t.Fatalf("%s: truncated length prefix", field.name)
					}
					n := binary.BigEndian.Uint32(remaining[:4])
					remaining = remaining[4:]
					if uint64(n) > uint64(len(remaining)) || int(n) != len(want) {
						t.Fatalf("%s: length = %d, want %d UTF-8 bytes", field.name, n, len(want))
					}
					if !bytes.Equal(remaining[:n], want) {
						t.Fatalf("%s: field bytes differ", field.name)
					}
					remaining = remaining[n:]
				}
				if len(remaining) != 0 {
					t.Fatalf("%s: %d unexpected trailing bytes", field.name, len(remaining))
				}
			}
			for _, proof := range []struct{ input, want string }{
				{vector.HubInput, vector.ProofH}, {vector.BoxInput, vector.ProofB},
			} {
				mac := hmac.New(sha256.New, vectorBytes(t, vector.Key))
				if _, err := mac.Write(vectorBytes(t, proof.input)); err != nil {
					t.Fatal(err)
				}
				if !hmac.Equal(mac.Sum(nil), vectorBytes(t, proof.want)) {
					t.Fatal("literal proof disagrees with checked-in HMAC message")
				}
			}
		})
	}
}

func TestLaunchKeySeparatesSessionAndLaunch(t *testing.T) {
	master := vectorBytes(t, readHandshakeVectors(t)[0].Master)
	inputs := []struct{ session, launch string }{
		{"session-a", "00112233445566778899aabbccddeeff"},
		{"session-b", "00112233445566778899aabbccddeeff"},
		{"session-a", "00112233445566778899aabbccddee00"},
		{"session-b", "00112233445566778899aabbccddee00"},
	}
	seen := map[string]bool{}
	for _, input := range inputs {
		key, err := deriveLaunchKey(master, input.session, input.launch)
		if err != nil {
			t.Fatal(err)
		}
		if len(key) != sha256.Size {
			t.Fatalf("derived key has %d bytes, want 32", len(key))
		}
		if seen[string(key)] {
			t.Fatalf("session/launch inputs collided at %q/%q", input.session, input.launch)
		}
		seen[string(key)] = true
	}
}

func TestMutualProofBindsEveryInput(t *testing.T) {
	vector := readHandshakeVectors(t)[0]
	for _, name := range []string{"key", "label", "nonce_b", "nonce_h", "exporter", "nonce_order"} {
		t.Run(name, func(t *testing.T) {
			key := vectorBytes(t, vector.Key)
			first, second := vectorBytes(t, vector.NonceB), vectorBytes(t, vector.NonceH)
			exporter, label := vectorBytes(t, vector.Exporter), "hub"
			switch name {
			case "key":
				key[0] ^= 1
			case "label":
				label = "box"
			case "nonce_b":
				first[0] ^= 1
			case "nonce_h":
				second[len(second)-1] ^= 1
			case "exporter":
				exporter[0] ^= 1
			case "nonce_order":
				first, second = second, first
			}
			proof, err := handshakeProof(key, label, first, second, exporter)
			if err != nil {
				t.Fatal(err)
			}
			if len(proof) != sha256.Size {
				t.Fatalf("proof has %d bytes, want 32", len(proof))
			}
			if hmac.Equal(proof, vectorBytes(t, vector.ProofH)) {
				t.Fatalf("changing %s left the hub proof unchanged", name)
			}
		})
	}
}

func TestLaunchKeyRejectsInvalidMasterKeyLength(t *testing.T) {
	for _, size := range []int{0, 1, 31, 33} {
		if key, err := deriveLaunchKey(make([]byte, size), "session-a", "00112233445566778899aabbccddeeff"); err == nil || len(key) != 0 {
			t.Errorf("%d-byte master key: returned key length=%d err=%v, want rejection", size, len(key), err)
		}
	}
}

func TestMutualProofRejectsWrongExporterWidth(t *testing.T) {
	vector := readHandshakeVectors(t)[0]
	for _, size := range []int{0, 1, 31, 33} {
		proof, err := handshakeProof(vectorBytes(t, vector.Key), "hub", vectorBytes(t, vector.NonceB), vectorBytes(t, vector.NonceH), make([]byte, size))
		if err == nil || len(proof) != 0 {
			t.Errorf("%d-byte exporter: proof length=%d err=%v, want 32-byte exporter required", size, len(proof), err)
		}
	}
}

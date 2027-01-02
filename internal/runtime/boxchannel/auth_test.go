package boxchannel

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// This reference peer constructs proofs independently from the production
// handshake helpers. Literal known answers remain the separate T5 owner.
func referenceProof(key []byte, label string, first, second, exporter []byte) []byte {
	mac := hmac.New(sha256.New, key)
	for _, field := range [][]byte{[]byte(label), first, second, exporter} {
		var prefix [4]byte
		binary.BigEndian.PutUint32(prefix[:], uint32(len(field)))
		_, _ = mac.Write(prefix[:])
		_, _ = mac.Write(field)
	}
	return mac.Sum(nil)
}

func authFixture(t *testing.T) (*authSession, hello, handshakeVector, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	vector := readHandshakeVectors(t)[0]
	registrations, data := new(atomic.Int32), new(atomic.Int32)
	message := hello{Session: vector.Session, LaunchID: vector.LaunchID, PodName: "pod-a", PodUID: "uid-a", BootID: "00112233445566778899aabbccddeeff", BoxVersion: "fixture", NonceB: vectorBytes(t, vector.NonceB)}
	state := &authSession{
		master: vectorBytes(t, vector.Master), exporter: vectorBytes(t, vector.Exporter),
		nonce:  func() ([]byte, error) { return vectorBytes(t, vector.NonceH), nil },
		synced: func() bool { return true },
		verify: func(_ context.Context, pod, uid, launch string) (bool, error) {
			return pod == "pod-a" && uid == "uid-a" && launch == vector.LaunchID, nil
		},
		register: func(_ hello) error { registrations.Add(1); return nil },
		onData:   func(_ controlFrame) { data.Add(1) },
	}
	return state, message, vector, registrations, data
}

func TestAuthenticationRegistersOnlyAfterBothProofs(t *testing.T) {
	state, message, vector, registrations, data := authFixture(t)
	challenge, err := state.acceptHello(context.Background(), message)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(challenge.NonceH, vectorBytes(t, vector.NonceH)) || !bytes.Equal(challenge.ProofH, vectorBytes(t, vector.ProofH)) {
		t.Fatal("hub challenge does not match independent peer proof")
	}
	if registrations.Load() != 0 || data.Load() != 0 {
		t.Fatal("hello registered or dispatched before box proof")
	}
	if err := state.acceptProof(boxProof{ProofB: vectorBytes(t, vector.ProofB)}); err != nil {
		t.Fatal(err)
	}
	if registrations.Load() != 1 {
		t.Fatalf("registrations = %d, want one after proof_b", registrations.Load())
	}
	if err := state.receiveData(controlFrame{Request: &request{ID: 1, Op: "protocol"}}); err != nil || data.Load() != 1 {
		t.Fatalf("authenticated data was not admitted: count=%d err=%v", data.Load(), err)
	}
}

func TestAuthenticationNegativeMatrixSharesGenericCloseAndProcessesNothing(t *testing.T) {
	var genericCode int
	for _, name := range []string{
		"another sessions key", "wrong launch id", "wrong pod UID", "wrong pod name",
		"tampered nonce", "replayed hello proof", "hub proof reflected as box proof",
		"relay with different exporter", "proof before hub challenge",
	} {
		t.Run(name, func(t *testing.T) {
			state, message, vector, registrations, data := authFixture(t)
			key := vectorBytes(t, vector.Key)
			nonceB, exporter := bytes.Clone(message.NonceB), vectorBytes(t, vector.Exporter)
			switch name {
			case "another sessions key":
				key[0] ^= 1
			case "wrong launch id":
				message.LaunchID = "ffeeddccbbaa99887766554433221100"
			case "wrong pod UID":
				message.PodUID = "stale-uid"
			case "wrong pod name":
				message.PodName = "other-pod"
			case "tampered nonce":
				nonceB[0] ^= 1
			case "replayed hello proof":
				// A replay of the same hello/proof on another TLS session
				// meets a different exporter, even when pod identity matches.
				state.exporter = bytes.Repeat([]byte{123}, 32)
			case "relay with different exporter":
				exporter[0] ^= 1
			}
			var err error
			if name == "proof before hub challenge" {
				err = state.acceptProof(boxProof{ProofB: vectorBytes(t, vector.ProofB)})
			} else {
				challenge, helloErr := state.acceptHello(context.Background(), message)
				err = helloErr
				if err == nil {
					proof := referenceProof(key, "box", vectorBytes(t, vector.NonceH), nonceB, exporter)
					if name == "hub proof reflected as box proof" {
						proof = challenge.ProofH
					}
					err = state.acceptProof(boxProof{ProofB: proof})
				}
			}
			var failure *authFailure
			if !errors.As(err, &failure) || failure.closeCode == 0 {
				t.Fatalf("authentication refusal = %v, want generic post-upgrade close", err)
			}
			if failure.class == "" {
				t.Error("authentication failure has no diagnostic class")
			}
			for _, secret := range []string{vector.Key, vector.NonceB, vector.NonceH, vector.ProofH, vector.ProofB, message.Session} {
				if strings.Contains(failure.class, secret) || strings.Contains(err.Error(), secret) {
					t.Error("authentication diagnostics exposed input or credential material")
				}
			}
			if genericCode == 0 {
				genericCode = failure.closeCode
			} else if failure.closeCode != genericCode {
				t.Errorf("close code = %d, want same generic %d", failure.closeCode, genericCode)
			}
			if err := state.receiveData(controlFrame{Request: &request{ID: 9, Op: "exec", Args: execArgs{Argv: []string{"must-not-run"}}}}); err == nil {
				t.Error("failed authentication admitted a following data frame")
			}
			if registrations.Load() != 0 || data.Load() != 0 {
				t.Fatalf("failed authentication processed work: registrations=%d data=%d", registrations.Load(), data.Load())
			}
		})
	}
}

func TestBoxVerifiesHubBeforeEmittingItsProof(t *testing.T) {
	vector := readHandshakeVectors(t)[0]
	for _, valid := range []bool{true, false} {
		challenge := hubProof{NonceH: vectorBytes(t, vector.NonceH), ProofH: vectorBytes(t, vector.ProofH)}
		if !valid {
			challenge.ProofH[0] ^= 1
		}
		proof, err := makeBoxProof(vectorBytes(t, vector.Key), challenge, vectorBytes(t, vector.NonceB), vectorBytes(t, vector.Exporter))
		if valid {
			if err != nil || !bytes.Equal(proof, vectorBytes(t, vector.ProofB)) {
				t.Errorf("valid hub: proof=%x err=%v", proof, err)
			}
		} else if err == nil || len(proof) != 0 {
			t.Errorf("invalid hub elicited proof_b: proof=%x err=%v", proof, err)
		}
	}
}

func TestAuthenticationRejectsNoncanonicalLaunchAsStale(t *testing.T) {
	for _, launch := range []string{
		"", "00112233445566778899aabbccddeef", "00112233445566778899AABBCCDDEEFF",
		"00112233445566778899aabbccddeeff ", "g0112233445566778899aabbccddeeff",
	} {
		t.Run(launch, func(t *testing.T) {
			state, message, _, registrations, data := authFixture(t)
			message.LaunchID = launch
			_, err := state.acceptHello(context.Background(), message)
			var failure *authFailure
			if !errors.As(err, &failure) || failure.class != "stale_launch" || failure.closeCode == 0 {
				t.Fatalf("noncanonical launch = %v, want stale_launch and generic close", err)
			}
			if registrations.Load() != 0 || data.Load() != 0 {
				t.Fatal("noncanonical launch registered or processed data")
			}
		})
	}
}

func TestAuthenticationRefusesUnsyncedOrFailedPodVerification(t *testing.T) {
	for _, name := range []string{"not synced", "verifier error", "verifier negative"} {
		t.Run(name, func(t *testing.T) {
			state, message, _, registrations, _ := authFixture(t)
			if name == "not synced" {
				state.synced = func() bool { return false }
			} else {
				state.verify = func(_ context.Context, _, _, _ string) (bool, error) {
					if name == "verifier error" {
						return false, errors.New("lookup failed")
					}
					return false, nil
				}
			}
			if _, err := state.acceptHello(context.Background(), message); err == nil || registrations.Load() != 0 {
				t.Fatalf("unverified hello accepted: registrations=%d err=%v", registrations.Load(), err)
			}
		})
	}
}

type failedEntropyReader struct{}

func (failedEntropyReader) Read(_ []byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestNonceRandomnessAndEntropyFailure(t *testing.T) {
	first, err := randomNonce(rand.Reader)
	if err != nil || len(first) == 0 {
		t.Fatalf("first security nonce: length=%d err=%v", len(first), err)
	}
	second, err := randomNonce(rand.Reader)
	if err != nil || len(second) != len(first) || bytes.Equal(first, second) {
		t.Fatalf("fresh security nonce: length=%d err=%v", len(second), err)
	}
	if got, err := randomNonce(failedEntropyReader{}); err == nil || len(got) != 0 {
		t.Fatalf("entropy failure fabricated nonce: length=%d err=%v", len(got), err)
	}
}

func TestHubDoesNotAuthenticateAnOrdinaryHTTPRequest(t *testing.T) {
	state, _, _, registrations, data := authFixture(t)
	var verifications atomic.Int32
	state.verify = func(_ context.Context, _, _, _ string) (bool, error) {
		verifications.Add(1)
		return true, nil
	}
	handler := &hub{auth: *state}
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "https://example.invalid/", nil))
	if registrations.Load() != 0 || data.Load() != 0 || verifications.Load() != 0 {
		t.Fatalf("ordinary HTTP request reached authenticated work: registrations=%d data=%d verifier=%d", registrations.Load(), data.Load(), verifications.Load())
	}
}

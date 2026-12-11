package boxchannel

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gorilla/websocket"
)

// validHubTemplate is a hub with every field the constructor requires.
func validHubTemplate(t *testing.T) hub {
	t.Helper()
	state, _, _, _, _ := authFixture(t)
	metrics, _ := channelMetricsFixture(t)
	state.metrics = metrics
	return hub{
		auth:         *state,
		preauth:      &preAuthBudget{clock: clock.Real{}, deadline: time.Minute, helloCap: 4096, maxConnections: 4},
		pingInterval: time.Second, missedPings: 3,
	}
}

func TestNewHubRefusesAnyMissingRequirement(t *testing.T) {
	valid := validHubTemplate(t)
	if built, err := newHub(valid); err != nil || built == nil {
		t.Fatalf("a fully configured hub was refused: %v", err)
	}
	for _, test := range []struct {
		name   string
		mutate func(*hub)
	}{
		{"no pre-auth budget", func(h *hub) { h.preauth = nil }},
		{"budget without a clock", func(h *hub) { h.preauth = &preAuthBudget{deadline: time.Minute, helloCap: 4096, maxConnections: 4} }},
		{"budget without a deadline", func(h *hub) { h.preauth.deadline = 0 }},
		{"budget without a hello cap", func(h *hub) { h.preauth.helloCap = 0 }},
		{"budget without a connection cap", func(h *hub) { h.preauth.maxConnections = 0 }},
		{"no ping interval", func(h *hub) { h.pingInterval = 0 }},
		{"no missed-ping limit", func(h *hub) { h.missedPings = 0 }},
		{"no metrics", func(h *hub) { h.auth.metrics = nil }},
		{"no pod verifier", func(h *hub) { h.auth.verify = nil }},
		{"no cache sync check", func(h *hub) { h.auth.synced = nil }},
		{"no register hook", func(h *hub) { h.auth.register = nil }},
		{"no data hook", func(h *hub) { h.auth.onData = nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			candidate := validHubTemplate(t)
			test.mutate(&candidate)
			if built, err := newHub(candidate); err == nil || built != nil {
				t.Fatalf("newHub accepted a hub with %s", test.name)
			}
		})
	}
}

func TestHubLiteralWithoutValidatedBudgetRefusesBeforeUpgrade(t *testing.T) {
	state, _, _, _, _ := authFixture(t)
	var verified atomic.Int32
	inner := state.verify
	state.verify = func(ctx context.Context, pod, uid, launch string) (bool, error) {
		verified.Add(1)
		return inner(ctx, pod, uid, launch)
	}
	handler := &hub{auth: *state}
	request := httptest.NewRequest(http.MethodGet, "https://hub.example/", nil)
	request.TLS = &tls.ConnectionState{Version: tls.VersionTLS13, HandshakeComplete: true}
	recorder := httptest.NewRecorder()
	defer func() {
		if recovered := recover(); recovered != nil {
			t.Fatalf("hub without a budget went on to the TLS exporter instead of refusing first: %v", recovered)
		}
	}()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("hub without a pre-auth budget answered %d, want 503 before any upgrade", recorder.Code)
	}
	if verified.Load() != 0 {
		t.Fatal("hub without a pre-auth budget reached the pod verifier")
	}
}

func TestAuthenticationRefusesWithoutVerifierOrDataHook(t *testing.T) {
	t.Run("no pod verifier", func(t *testing.T) {
		state, message, _, _, _ := authFixture(t)
		state.verify = nil
		defer func() {
			if recovered := recover(); recovered != nil {
				t.Fatalf("hello without a verifier panicked instead of being refused: %v", recovered)
			}
		}()
		_, err := state.acceptHello(context.Background(), message)
		var refusal *authFailure
		if !errors.As(err, &refusal) || refusal.closeCode != authCloseCode {
			t.Fatalf("hello without a verifier was not refused with the generic close: %v", err)
		}
	})
	t.Run("no data hook", func(t *testing.T) {
		state, _, _, _, _ := authFixture(t)
		state.stage, state.onData = stageAuthenticated, nil
		defer func() {
			if recovered := recover(); recovered != nil {
				t.Fatalf("data without a hook panicked instead of being refused: %v", recovered)
			}
		}()
		if err := state.receiveData(controlFrame{Request: &request{ID: 1, Op: "protocol"}}); err == nil {
			t.Fatal("data was admitted with no hook to receive it")
		}
	})
}

func TestReadFailureClassSeparatesCauses(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want string
	}{
		{"library read limit", websocket.ErrReadLimit, failureClassOversize},
		{"hello over the configured cap", fmt.Errorf("checking hello: %w", errHelloTooLarge), failureClassOversize},
		{"read deadline", &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}, failureClassTimeout},
		{"whole-handshake deadline", fmt.Errorf("checking hello: %w", errHandshakeDeadline), failureClassTimeout},
		{"peer reset", &net.OpError{Op: "read", Err: errors.New("connection reset by peer")}, failureClassTransport},
		{"peer vanished", &websocket.CloseError{Code: websocket.CloseAbnormalClosure}, failureClassTransport},
	} {
		if got := readFailureClass(test.err); got != test.want {
			t.Errorf("%s: class = %q, want %q", test.name, got, test.want)
		}
	}
	if failureClassOversize == failureClassMalformed || failureClassTimeout == failureClassMalformed || failureClassTransport == failureClassMalformed {
		t.Fatal("a read failure shares the malformed_hello class")
	}
}

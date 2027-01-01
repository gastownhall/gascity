//go:build integration

package boxchannel

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
)

func TestHubExecRejectsDistinctLaunchReplacementAfterAdmission(t *testing.T) {
	_, first, _, _, _ := authFixture(t)
	replacement := first
	replacement.LaunchID, replacement.PodUID = strings.Repeat("ab", 16), "replacement-uid"
	// facadeConfig's accepting VerifyPod stub is a scheduling fixture, not
	// evidence of two simultaneously verifiable launches.
	assertAdmittedExecRejectsReplacement(t, first, replacement)
}

func TestHubExecRejectsSameLaunchReconnectAfterAdmission(t *testing.T) {
	_, message, _, _, _ := authFixture(t)
	assertAdmittedExecRejectsReplacement(t, message, message)
}

func assertAdmittedExecRejectsReplacement(t *testing.T, first, replacement hello) {
	t.Helper()
	rig := newFacadeRig(t, nil)
	peerA := rig.handshake(t, first)
	rig.ready(t, first, peerA)
	admitted, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	rig.hub.afterAdmit = sync.OnceFunc(func() { close(admitted); <-resume })
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	paused := make(chan error, 1)
	go func() {
		defer close(paused)
		_, err := rig.hub.Exec(ctx, first.Session, first.LaunchID, []string{"admitted-on-original"}, nil)
		paused <- err
	}()
	t.Cleanup(func() {
		release()
		cancel()
		select {
		case <-paused:
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Error("paused Exec did not finish after release and cancellation")
		}
	})
	select {
	case <-admitted:
	case err := <-paused:
		t.Fatalf("Exec returned before its admission barrier: %v", err)
	case <-ctx.Done():
		t.Fatal("Exec did not reach its admission barrier")
	}

	peerB := rig.handshake(t, replacement)
	rig.ready(t, replacement, peerB)
	observed := answerReplacementExecs(t, peerB)
	release()
	select {
	case err := <-paused:
		var failure *execError
		if !errors.As(err, &failure) || failure.class != string(failureUnavailable) {
			t.Errorf("admitted Exec followed its replacement: err=%v, want unavailable", err)
		}
	case <-ctx.Done():
		t.Fatal("admitted Exec did not return after replacement")
	}
	if _, err := rig.hub.Exec(ctx, replacement.Session, replacement.LaunchID, []string{"replacement-sentinel"}, nil); err != nil {
		t.Fatalf("replacement could not answer its sentinel Exec: %v", err)
	}
	select {
	case got := <-observed:
		if got.err != nil {
			t.Fatalf("reading replacement Exec requests: %v", got.err)
		}
		if !slices.Equal(got.first, []string{"replacement-sentinel"}) {
			t.Errorf("replacement received argv=%q before its sentinel; admitted Exec changed destination", got.first)
		}
	case <-ctx.Done():
		t.Fatal("replacement did not finish recording its sentinel")
	}
}

type replacementExecObservation struct {
	first []string
	err   error
}

// answerReplacementExecs answers every request through the sentinel and records
// the first argv. The sentinel orders the absence assertion without a sleep.
func answerReplacementExecs(t *testing.T, peer *websocket.Conn) <-chan replacementExecObservation {
	t.Helper()
	observed := make(chan replacementExecObservation, 1)
	go func() {
		defer close(observed)
		var first []string
		for {
			frame, err := readPeerControl(peer)
			if err != nil {
				observed <- replacementExecObservation{err: err}
				return
			}
			if frame.Request == nil || frame.Request.Op != "exec" {
				observed <- replacementExecObservation{err: fmt.Errorf("unexpected replacement frame: %+v", frame)}
				return
			}
			if first == nil {
				first = slices.Clone(frame.Request.Args.Argv)
			}
			if err := writePeerControl(peer, controlFrame{Response: &response{ID: frame.Request.ID}}); err != nil {
				observed <- replacementExecObservation{err: err}
				return
			}
			if slices.Equal(frame.Request.Args.Argv, []string{"replacement-sentinel"}) {
				observed <- replacementExecObservation{first: first}
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = peer.Close()
		select {
		case <-observed:
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Error("replacement reader did not finish after closing its connection")
		}
	})
	return observed
}

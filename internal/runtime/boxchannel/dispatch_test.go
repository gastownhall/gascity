package boxchannel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
)

type dispatchAnswer struct {
	result execResult
	err    error
}

func startDispatchedExec(ctx context.Context, dispatcher *dispatcher, argv ...string) <-chan dispatchAnswer {
	done := make(chan dispatchAnswer, 1)
	go func() {
		result, err := dispatcher.exec(ctx, execArgs{Argv: argv})
		done <- dispatchAnswer{result, err}
	}()
	return done
}

func awaitDispatchedRequest(t *testing.T, requests <-chan request, done <-chan dispatchAnswer) request {
	t.Helper()
	select {
	case message := <-requests:
		return message
	case answer := <-done:
		t.Fatalf("exec returned before dispatch: result=%+v err=%v", answer.result, answer.err)
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("exec never dispatched a request")
	}
	return request{}
}

func awaitDispatchedAnswer(t *testing.T, done <-chan dispatchAnswer) dispatchAnswer {
	t.Helper()
	select {
	case answer := <-done:
		return answer
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("pending exec did not complete")
	}
	return dispatchAnswer{}
}

func recordingDispatcher() (*dispatcher, chan request) {
	requests := make(chan request, 8)
	dispatcher := &dispatcher{maxInflight: 2, capabilities: []string{"proc.exec"}, send: func(frame controlFrame) error {
		if frame.Request != nil {
			requests <- *frame.Request
		}
		return nil
	}}
	return dispatcher, requests
}

func TestDispatcherRequiresDeclaredExecAndIgnoresUnknownCapabilities(t *testing.T) {
	for _, capabilities := range [][]string{nil, {}, {"fs.host"}, {"proc.exec"}, {"future.capability", "proc.exec"}} {
		ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
		dispatcher, requests := recordingDispatcher()
		dispatcher.capabilities = capabilities
		if !slices.Contains(capabilities, "proc.exec") {
			if _, err := dispatcher.exec(ctx, execArgs{Argv: []string{"must-not-send"}}); err == nil || len(requests) != 0 {
				t.Errorf("undeclared exec was admitted: capabilities=%v queued=%d err=%v", capabilities, len(requests), err)
			}
		} else {
			done := startDispatchedExec(ctx, dispatcher, "declared-exec")
			message := awaitDispatchedRequest(t, requests, done)
			dispatcher.complete(response{ID: message.ID, Out: []byte("declared")})
			if answer := awaitDispatchedAnswer(t, done); answer.err != nil || string(answer.result.Out) != "declared" {
				t.Errorf("unknown extra capability blocked declared exec: %+v", answer)
			}
		}
		dispatcher.disconnected()
		cancel()
	}
}

func TestDispatcherMultiplexesOutOfOrderReplies(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
	defer cancel()
	dispatcher, requests := recordingDispatcher()
	defer dispatcher.disconnected()
	first := startDispatchedExec(ctx, dispatcher, "first")
	one := awaitDispatchedRequest(t, requests, first)
	second := startDispatchedExec(ctx, dispatcher, "second")
	two := awaitDispatchedRequest(t, requests, second)
	if one.ID == two.ID || one.Op != "exec" || two.Op != "exec" {
		t.Fatalf("multiplexed request identities are invalid: %+v %+v", one, two)
	}
	dispatcher.complete(response{ID: two.ID, Exit: 42, Out: []byte("second"), Err: []byte("stderr")})
	dispatcher.complete(response{ID: one.ID, Out: []byte("first")})
	a, b := awaitDispatchedAnswer(t, first), awaitDispatchedAnswer(t, second)
	if a.err != nil || b.err != nil || string(a.result.Out) != "first" || string(b.result.Out) != "second" || b.result.Exit != 42 || string(b.result.Err) != "stderr" {
		t.Fatalf("out-of-order replies crossed callers: first=%+v second=%+v", a, b)
	}
}

func TestDispatcherDisconnectDoesNotReplayReceivedExec(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
	defer cancel()
	dispatcher, requests := recordingDispatcher()
	defer dispatcher.disconnected()
	first := startDispatchedExec(ctx, dispatcher, "counted-side-effect")
	original := awaitDispatchedRequest(t, requests, first) // box has received it
	dispatcher.disconnected()
	if answer := awaitDispatchedAnswer(t, first); !errors.Is(answer.err, errUnavailable) {
		t.Fatalf("lost connection reported success/exit instead of unavailable: %+v", answer)
	}
	var newSends atomic.Int32
	gen := dispatcher.connected(func(frame controlFrame) error {
		if frame.Request != nil {
			newSends.Add(1)
			if frame.Request.ID == original.ID {
				t.Error("original exec was automatically replayed after reconnect")
			}
			requests <- *frame.Request
		}
		return nil
	})
	dispatcher.setCapabilitiesOn(gen, []string{capExec}) // a new connection declares afresh
	second := startDispatchedExec(ctx, dispatcher, "explicit-new-request")
	message := awaitDispatchedRequest(t, requests, second)
	if message.ID == original.ID || len(message.Args.Argv) != 1 || message.Args.Argv[0] != "explicit-new-request" {
		t.Fatalf("reconnect sent something other than the explicit new request: %+v", message)
	}
	dispatcher.complete(response{ID: original.ID, Out: []byte("late-old-response")})
	dispatcher.complete(response{ID: message.ID, Out: []byte("fresh")})
	if answer := awaitDispatchedAnswer(t, second); answer.err != nil || string(answer.result.Out) != "fresh" {
		t.Fatalf("late old result completed the new call: %+v", answer)
	}
	if newSends.Load() != 1 || len(requests) != 0 {
		t.Fatalf("reconnect replay count: new sends=%d queued extras=%d", newSends.Load(), len(requests))
	}
}

func TestDispatcherEnforcesInflightCapAndReleasesTheSlot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
	defer cancel()
	dispatcher, requests := recordingDispatcher()
	dispatcher.maxInflight = 1
	defer dispatcher.disconnected()
	first := startDispatchedExec(ctx, dispatcher, "first")
	message := awaitDispatchedRequest(t, requests, first)
	if _, err := dispatcher.exec(ctx, execArgs{Argv: []string{"over-cap"}}); !errors.Is(err, errOverloaded) {
		t.Fatalf("hub over-cap admission = %v, want typed overload", err)
	}
	if len(requests) != 0 {
		t.Fatal("hub sent an over-cap request to the box")
	}
	dispatcher.complete(response{ID: message.ID, Out: []byte("done")})
	if answer := awaitDispatchedAnswer(t, first); answer.err != nil {
		t.Fatal(answer.err)
	}
	second := startDispatchedExec(ctx, dispatcher, "after-release")
	message = awaitDispatchedRequest(t, requests, second)
	dispatcher.complete(response{ID: message.ID, Out: []byte("next")})
	if answer := awaitDispatchedAnswer(t, second); answer.err != nil || string(answer.result.Out) != "next" {
		t.Fatalf("completion did not release the slot: %+v", answer)
	}
}

func TestDispatcherCancellationSendsTheMatchingCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cancels := make(chan uint64, 1)
	dispatcher, requests := recordingDispatcher()
	defer dispatcher.disconnected()
	oldSend := dispatcher.send
	dispatcher.send = func(frame controlFrame) error {
		if frame.Cancel != nil {
			cancels <- frame.Cancel.ID
		}
		return oldSend(frame)
	}
	done := startDispatchedExec(ctx, dispatcher, "must-cancel")
	message := awaitDispatchedRequest(t, requests, done)
	cancel()
	if answer := awaitDispatchedAnswer(t, done); !errors.Is(answer.err, errExecTimeout) {
		t.Fatalf("caller cancel = %+v, want typed timeout", answer)
	}
	select {
	case id := <-cancels:
		if id != message.ID {
			t.Fatalf("cancel targeted %d, want %d", id, message.ID)
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("caller cancellation did not emit cancel")
	}
}

func TestDispatcherMapsOperationFailureFramesToTypedErrors(t *testing.T) {
	for _, test := range []struct {
		code failureCode
		want error
	}{
		{failureOutputTooLarge, errOutputTooLarge},
		{failureStart, errExecStart},
		{failureTimeout, errExecTimeout},
		{failureOverloaded, errOverloaded},
		{failureUnavailable, errUnavailable},
		{failureSlowConsumer, errSlowConsumer},
	} {
		t.Run(string(test.code), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
			defer cancel()
			dispatcher, requests := recordingDispatcher()
			defer dispatcher.disconnected()
			done := startDispatchedExec(ctx, dispatcher, "operation")
			message := awaitDispatchedRequest(t, requests, done)
			dispatcher.fail(failureFrame{ID: message.ID, Code: test.code})
			if answer := awaitDispatchedAnswer(t, done); !errors.Is(answer.err, test.want) {
				t.Fatalf("failure frame %s lost its typed cause: %v", test.code, answer.err)
			}
		})
	}
}

func TestBoxDeclaresOnlyP2ExecAndUnknownOpReturnsExit2(t *testing.T) {
	box := &boxDispatcher{maxInflight: 2, run: func(_ context.Context, _ execArgs) (execResult, error) {
		return execResult{Out: []byte("executed")}, nil
	}}
	answer, err := box.handle(context.Background(), request{ID: 1, Op: "protocol"})
	if err != nil || answer.Exit != 0 {
		t.Fatalf("protocol: %+v %v", answer, err)
	}
	var declaration protocolDeclaration
	if err := json.Unmarshal(answer.Out, &declaration); err != nil {
		t.Fatal(err)
	}
	if declaration.Version != 0 || len(declaration.Capabilities) != 1 || declaration.Capabilities[0] != "proc.exec" || declaration.Locality == "" || declaration.Locality == "local" {
		t.Fatalf("P2 capability declaration = %+v", declaration)
	}
	answer, err = box.handle(context.Background(), request{ID: 2, Op: "not-a-shipped-op"})
	if err != nil || answer.ID != 2 || answer.Exit != 2 {
		t.Fatalf("unknown op = %+v %v, want associated exit 2", answer, err)
	}
	answer, err = box.handle(context.Background(), request{ID: 3, Op: "exec", Args: execArgs{Argv: []string{"normal"}}})
	if err != nil || answer.ID != 3 || !bytes.Equal(answer.Out, []byte("executed")) {
		t.Fatalf("unknown op killed the connection's next operation: %+v %v", answer, err)
	}
}

func TestBoxRecoversPerOperationPanicAndKeepsServing(t *testing.T) {
	box := &boxDispatcher{maxInflight: 2, run: func(_ context.Context, args execArgs) (execResult, error) {
		if args.Argv[0] == "panic" {
			panic("secret-panic-canary")
		}
		return execResult{Out: []byte("next-op")}, nil
	}}
	_, err := box.handle(context.Background(), request{ID: 1, Op: "exec", Args: execArgs{Argv: []string{"panic"}}})
	if err == nil || strings.Contains(err.Error(), "secret-panic-canary") {
		t.Fatalf("panic did not become a redacted operation error: %v", err)
	}
	answer, err := box.handle(context.Background(), request{ID: 2, Op: "exec", Args: execArgs{Argv: []string{"normal"}}})
	if err != nil || answer.ID != 2 || string(answer.Out) != "next-op" {
		t.Fatalf("panic killed the loop or leaked its slot: %+v %v", answer, err)
	}
}

func TestBoxEnforcesItsOwnInflightCap(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	box := &boxDispatcher{maxInflight: 1, run: func(ctx context.Context, _ execArgs) (execResult, error) {
		close(started)
		select {
		case <-release:
			return execResult{Out: []byte("done")}, nil
		case <-ctx.Done():
			return execResult{}, ctx.Err()
		}
	}}
	done := make(chan error, 1)
	go func() {
		_, err := box.handle(ctx, request{ID: 1, Op: "exec", Args: execArgs{Argv: []string{"hold"}}})
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("box returned before executing its first operation: %v", err)
	case <-ctx.Done():
		t.Fatal("box did not start the first operation")
	}
	if _, err := box.handle(ctx, request{ID: 2, Op: "exec", Args: execArgs{Argv: []string{"hostile-over-cap"}}}); !errors.Is(err, errOverloaded) {
		t.Fatalf("box over-cap admission = %v, want typed overload", err)
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("first operation did not finish after release")
	}
}

func TestDispatcherForgetsCapabilitiesWhenTheConnectionChanges(t *testing.T) {
	for _, change := range []string{"disconnect and reconnect", "supersede"} {
		t.Run(change, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
			defer cancel()
			dispatcher := &dispatcher{maxInflight: 2}
			sent := make(chan request, 4)
			send := func(frame controlFrame) error {
				if frame.Request != nil {
					sent <- *frame.Request
				}
				return nil
			}
			first := dispatcher.connected(send)
			dispatcher.setCapabilitiesOn(first, []string{capExec})
			if change == "disconnect and reconnect" {
				dispatcher.disconnected()
			}
			second := dispatcher.connected(send)
			if _, err := dispatcher.exec(ctx, execArgs{Argv: []string{"must-not-send"}}); !errors.Is(err, errUnavailable) || len(sent) != 0 {
				t.Fatalf("exec used the previous connection's capabilities: queued=%d err=%v", len(sent), err)
			}
			dispatcher.setCapabilitiesOn(second, []string{capExec})
			done := startDispatchedExec(ctx, dispatcher, "declared-afresh")
			message := awaitDispatchedRequest(t, sent, done)
			dispatcher.completeOn(second, response{ID: message.ID})
			if answer := awaitDispatchedAnswer(t, done); answer.err != nil {
				t.Fatalf("exec failed after the new connection declared %s: %v", capExec, answer.err)
			}
		})
	}
}

func TestDispatcherIgnoresAnswersFromASupersededConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
	defer cancel()
	dispatcher := &dispatcher{maxInflight: 2}
	requests := make(chan request, 4)
	dispatcher.connected(func(controlFrame) error { return nil })
	old := dispatcher.connected(func(controlFrame) error { return nil })
	current := dispatcher.connected(func(frame controlFrame) error {
		if frame.Request != nil {
			requests <- *frame.Request
		}
		return nil
	})
	dispatcher.setCapabilitiesOn(old, []string{capExec})
	if _, err := dispatcher.exec(ctx, execArgs{Argv: []string{"must-not-send"}}); !errors.Is(err, errUnavailable) {
		t.Fatalf("a superseded connection declared capabilities for the current one: %v", err)
	}
	dispatcher.setCapabilitiesOn(current, []string{capExec})
	done := startDispatchedExec(ctx, dispatcher, "current-call")
	message := awaitDispatchedRequest(t, requests, done)
	dispatcher.completeOn(old, response{ID: message.ID, Out: []byte("forged-by-old-connection")})
	dispatcher.failOn(old, failureFrame{ID: message.ID, Code: failureStart})
	select {
	case answer := <-done:
		t.Fatalf("an answer from a superseded connection settled the current call: %+v", answer)
	case <-time.After(50 * time.Millisecond):
	}
	dispatcher.completeOn(current, response{ID: message.ID, Out: []byte("genuine")})
	if answer := awaitDispatchedAnswer(t, done); answer.err != nil || string(answer.result.Out) != "genuine" {
		t.Fatalf("the current connection's answer was lost: %+v", answer)
	}
}

func TestBoxCancelRightAfterStartReachesTheExec(t *testing.T) {
	ran := make(chan error, 1)
	box := &boxDispatcher{maxInflight: 1, run: func(ctx context.Context, _ execArgs) (execResult, error) {
		ran <- ctx.Err()
		return execResult{}, errExecTimeout
	}}
	work := box.start(t.Context(), request{ID: 7, Op: "exec", Args: execArgs{Argv: []string{"canceled-before-it-ran"}}})
	if _, err := box.start(t.Context(), request{ID: 8, Op: "exec"})(); !errors.Is(err, errOverloaded) {
		t.Fatalf("a started exec did not hold its in-flight slot: %v", err)
	}
	box.cancel(7)
	if _, err := work(); !errors.Is(err, errExecTimeout) {
		t.Fatalf("canceled exec = %v, want the runner's typed timeout", err)
	}
	if err := <-ran; !errors.Is(err, context.Canceled) {
		t.Fatalf("runner context = %v, want it already canceled", err)
	}
	if len(box.running) != 0 {
		t.Fatal("finished exec kept its in-flight slot")
	}
}

func TestDispatcherLateDisconnectKeepsTheReplacement(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	dispatcher := &dispatcher{maxInflight: 2}
	first := dispatcher.connected(func(controlFrame) error { return nil })
	requests := make(chan request, 1)
	second := dispatcher.connected(func(frame controlFrame) error {
		if frame.Request != nil {
			requests <- *frame.Request
		}
		return nil
	})
	dispatcher.setCapabilitiesOn(second, []string{capExec})
	dispatcher.disconnectedOn(first)
	done := startDispatchedExec(ctx, dispatcher, "on-replacement")
	message := awaitDispatchedRequest(t, requests, done)
	dispatcher.completeOn(second, response{ID: message.ID, Out: []byte("replacement")})
	if answer := awaitDispatchedAnswer(t, done); answer.err != nil || string(answer.result.Out) != "replacement" {
		t.Fatalf("late disconnect broke the replacement: %+v", answer)
	}
	dispatcher.disconnectedOn(second)
	if _, err := dispatcher.exec(ctx, execArgs{Argv: []string{"must-not-send"}}); !errors.Is(err, errUnavailable) {
		t.Fatalf("disconnecting the current connection = %v, want unavailable", err)
	}
}

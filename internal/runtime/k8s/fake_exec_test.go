package k8s

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/testutil"
)

// testFakeStdinLimit is small so the tests cross it without allocating 8 MiB.
const testFakeStdinLimit = 1024

// endlessReader serves 'x' forever and counts the bytes it handed out.
type endlessReader struct {
	read int64
}

func (r *endlessReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	r.read += int64(len(p))
	return len(p), nil
}

func lastExecCall(fake *fakeK8sOps) (fakeCall, bool) {
	for i := len(fake.calls) - 1; i >= 0; i-- {
		if fake.calls[i].method == "execInPod" {
			return fake.calls[i], true
		}
	}
	return fakeCall{}, false
}

func TestFakeExecInPodRejectsStdinOverLimit(t *testing.T) {
	limit := int64(testFakeStdinLimit)
	cmd := []string{"cat"}

	t.Run("at limit", func(t *testing.T) {
		fake := newFakeK8sOps()
		fake.stdinLimit = limit
		input := strings.Repeat("a", int(limit))
		if _, err := fake.execInPod(context.Background(), "pod", "agent", cmd, strings.NewReader(input)); err != nil {
			t.Fatalf("execInPod with exactly %d bytes: %v", limit, err)
		}
		call, ok := lastExecCall(fake)
		if !ok {
			t.Fatal("execInPod call was not recorded")
		}
		if call.stdin != input {
			t.Fatalf("recorded stdin length = %d, want all %d bytes recorded", len(call.stdin), limit)
		}
	})

	t.Run("one byte over limit", func(t *testing.T) {
		fake := newFakeK8sOps()
		fake.stdinLimit = limit
		fake.setExecResult("pod", cmd, "configured output", nil)
		execFuncCalled := false
		fake.execFunc = func(string, []string) (string, error) {
			execFuncCalled = true
			return "should not run", nil
		}
		input := strings.Repeat("b", int(limit)+1)
		out, err := fake.execInPod(context.Background(), "pod", "agent", cmd, strings.NewReader(input))
		if err == nil {
			t.Fatal("execInPod accepted stdin one byte over the limit")
		}
		msg := err.Error()
		if !strings.Contains(msg, strconv.FormatInt(limit, 10)) {
			t.Errorf("error %q does not name the limit %d", msg, limit)
		}
		if !strings.Contains(msg, "t.TempDir()") {
			t.Errorf("error %q does not name the t.TempDir() remedy", msg)
		}
		if execFuncCalled {
			t.Error("execFunc was called for stdin over the limit")
		}
		if out != "" {
			t.Errorf("execInPod output = %q, want no response", out)
		}
		call, ok := lastExecCall(fake)
		if !ok {
			t.Fatal("rejected execInPod call was not recorded")
		}
		if int64(len(call.stdin)) > limit {
			t.Fatalf("recorded stdin length = %d, want at most %d", len(call.stdin), limit)
		}
		if call.stdin != input[:int(limit)] {
			t.Fatalf("recorded stdin length = %d, want the first %d bytes", len(call.stdin), limit)
		}
	})

	t.Run("endless reader", func(t *testing.T) {
		fake := newFakeK8sOps()
		fake.stdinLimit = limit
		execFuncCalled := false
		fake.execFunc = func(string, []string) (string, error) {
			execFuncCalled = true
			return "", nil
		}
		reader := &endlessReader{}
		type result struct {
			out string
			err error
		}
		done := make(chan result, 1)
		go func() {
			out, err := fake.execInPod(context.Background(), "pod", "agent", cmd, reader)
			done <- result{out: out, err: err}
		}()
		var got result
		select {
		case got = <-done:
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Fatal("execInPod did not return for an endless stdin reader")
		}
		if got.err == nil {
			t.Fatal("execInPod accepted an endless stdin reader")
		}
		if execFuncCalled {
			t.Error("execFunc was called for an endless stdin reader")
		}
		if reader.read > limit+1 {
			t.Errorf("reader served %d bytes, want at most %d", reader.read, limit+1)
		}
	})

	t.Run("nil stdin", func(t *testing.T) {
		fake := newFakeK8sOps()
		fake.stdinLimit = limit
		fake.setExecResult("pod", cmd, "ok", nil)
		out, err := fake.execInPod(context.Background(), "pod", "agent", cmd, nil)
		if err != nil {
			t.Fatalf("execInPod with nil stdin: %v", err)
		}
		if out != "ok" {
			t.Fatalf("execInPod output = %q, want %q", out, "ok")
		}
		call, ok := lastExecCall(fake)
		if !ok || call.stdin != "" {
			t.Fatalf("recorded stdin = %q (recorded=%v), want empty", call.stdin, ok)
		}
	})
}

func TestStartFailsWhenTheFakeExecStdinExceedsItsLimit(t *testing.T) {
	fake := newFakeK8sOps()
	fake.stdinLimit = testFakeStdinLimit
	p := newProviderWithOps(fake)
	p.prebaked = false
	p.postStartSettle = 0

	city := t.TempDir()
	if err := os.WriteFile(filepath.Join(city, "tree.bin"), bytes.Repeat([]byte("x"), 64<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := runtime.Config{
		Command: "claude",
		WorkDir: city,
		Env: map[string]string{
			"GC_AGENT": "mayor",
			"GC_CITY":  city,
		},
	}
	err := p.Start(context.Background(), "gc-test-agent", cfg)
	if err == nil {
		t.Fatal("Start succeeded while the fake exec streamed a tree above its limit")
	}
	if !strings.Contains(err.Error(), "initializing City in pod") {
		t.Fatalf("Start error = %v, want the City initialization context", err)
	}
	if !strings.Contains(err.Error(), strconv.Itoa(testFakeStdinLimit)) || !strings.Contains(err.Error(), "t.TempDir()") {
		t.Fatalf("Start error = %v, want the fake exec stdin guard message", err)
	}
}

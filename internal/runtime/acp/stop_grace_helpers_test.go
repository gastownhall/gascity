package acp

import (
	"testing"
	"time"
)

// testStopGrace is the stop grace the stop tests configure: long enough to see
// a process outlive SIGTERM, short enough to keep the suite fast.
const testStopGrace = 300 * time.Millisecond

// newStopGraceProvider returns a provider rooted at dir with testStopGrace as
// its stop grace. It builds configuration only, so it is portable; the
// SIGTERM-ignoring server the unix-only stop tests pair it with lives in
// stop_grace_test.go.
func newStopGraceProvider(t *testing.T, dir string) *Provider {
	t.Helper()
	return NewProviderWithDir(dir, Config{
		HandshakeTimeout:  5 * time.Second,
		NudgeBusyTimeout:  2 * time.Second,
		OutputBufferLines: 100,
		StopGrace:         testStopGrace,
	})
}

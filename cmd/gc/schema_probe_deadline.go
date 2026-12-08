package main

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/config"
)

// The store schema probe (probeCitySchemaStates) runs one read per scope
// (`bd count`, or under bd 1.3.x a proxied scope's schema cursor read)
// through gc's normal bd runner, whose read timeout is 120s and which may run
// one managed-recovery retry. A probe that waits on that budget would hold gc
// start silent for minutes on one stuck store, so each scope's read has a
// deadline of its own, and gc start says what it is doing when the probe is
// slow.
var (
	// schemaProbeScopeDeadline bounds one scope's read. A scope that does not
	// answer in time is reported unknown (not blocking), like any other
	// unclassified read failure; the start then meets the store itself. A
	// cursor read that does not answer leaves its scope unverified, which
	// blocks, as any cursor read that fails does.
	schemaProbeScopeDeadline = 30 * time.Second
	// schemaProbeSlowNoticeAfter is how long gc start waits on the probe
	// before printing schemaProbeSlowNotice.
	schemaProbeSlowNoticeAfter = 2 * time.Second
)

// schemaProbeSlowNotice is gc start's one line while the probe is slow.
const schemaProbeSlowNotice = "gc start: checking beads stores..."

// errSchemaProbeDeadline marks a scope read that outlived
// schemaProbeScopeDeadline.
var errSchemaProbeDeadline = errors.New("bd did not answer the store schema read")

// schemaProbeReader is one scope's schema read: schemaProbeRead, or under bd
// 1.3.x a proxied scope's schemaProbeCursorRead.
type schemaProbeReader func(cityPath string, cfg *config.City, scope schemaProbeScope, noRecovery bool) ([]byte, error)

// schemaProbeReadBounded is read with schemaProbeScopeDeadline. On the
// deadline it returns at once; the abandoned read is still bounded by bd's
// own read timeout, and it is a read (`bd count`, or the cursor's one
// SELECT), never a write.
func schemaProbeReadBounded(read schemaProbeReader, cityPath string, cfg *config.City, scope schemaProbeScope, noRecovery bool) ([]byte, error) {
	type result struct {
		out []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := read(cityPath, cfg, scope, noRecovery)
		done <- result{out: out, err: err}
	}()
	deadline := schemaProbeScopeDeadline
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.out, r.err
	case <-timer.C:
		return nil, fmt.Errorf("%w within %s", errSchemaProbeDeadline, deadline)
	}
}

// withSchemaProbeSlowNotice runs probe and prints schemaProbeSlowNotice to
// stderr once if it takes longer than schemaProbeSlowNoticeAfter. Nothing is
// written to stderr after it returns.
func withSchemaProbeSlowNotice(stderr io.Writer, probe func() schemaProbeResult) schemaProbeResult {
	var mu sync.Mutex
	finished := false
	timer := time.AfterFunc(schemaProbeSlowNoticeAfter, func() {
		mu.Lock()
		defer mu.Unlock()
		if !finished {
			fmt.Fprintln(stderr, schemaProbeSlowNotice) //nolint:errcheck // best-effort stderr
		}
	})
	res := probe()
	timer.Stop()
	mu.Lock()
	finished = true
	mu.Unlock()
	return res
}

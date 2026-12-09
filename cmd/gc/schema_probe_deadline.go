package main

import (
	"context"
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
	// schemaProbeScopeDeadline bounds one scope's read. gc start reads while
	// no controller runs, so a read may wait out a stopped store's cold start:
	// about 45s for a bd-owned proxied store, the budget
	// providerOwnedProxiedOpMinTimeout floors. A store that has not answered
	// by then is reported unknown (not blocking), like any other unclassified
	// read failure, and gc start names it (reportSchemaScopesUnreadable). A
	// cursor read that does not answer leaves its scope unverified, which
	// blocks, as any cursor read that fails does.
	schemaProbeScopeDeadline = providerOwnedProxiedOpMinTimeout
	// schemaProbeSlowNoticeAfter is how long gc start waits on the probe
	// before printing schemaProbeSlowNotice.
	schemaProbeSlowNoticeAfter = 2 * time.Second
)

// schemaProbeSlowNotice is gc start's one line while the probe is slow.
const schemaProbeSlowNotice = "gc start: checking beads stores..."

// errSchemaProbeDeadline marks a scope read that outlived
// schemaProbeScopeDeadline.
var errSchemaProbeDeadline = errors.New("bd did not answer the store schema read")

// schemaProbeReader is one scope's schema read, bound to ctx: schemaProbeRead,
// or under bd 1.3.x a proxied scope's schemaProbeCursorRead.
type schemaProbeReader func(ctx context.Context, cityPath string, cfg *config.City, scope schemaProbeScope, noRecovery bool) ([]byte, error)

// schemaProbeReadBounded is read with schemaProbeScopeDeadline. The read runs
// on the caller's goroutine under a context that ends at the deadline: bd is
// killed then, and gc's runner starts no managed-Dolt recovery or retry after
// it (bdCommandRunnerWithManagedRetryErrContext). A recovery already under way
// at the deadline runs to its own timeout first. So the read has ended when
// this returns: it holds its slot of the probe's parallelism bound until then,
// and gc start's probe releases the controller lock only after every read has
// ended. It never migrates: the read is `bd count`, or the cursor's one
// SELECT.
func schemaProbeReadBounded(read schemaProbeReader, cityPath string, cfg *config.City, scope schemaProbeScope, noRecovery bool) ([]byte, error) {
	deadline := schemaProbeScopeDeadline
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	out, err := read(ctx, cityPath, cfg, scope, noRecovery)
	if err != nil && ctx.Err() != nil {
		return out, fmt.Errorf("%w within %s: %w", errSchemaProbeDeadline, deadline, err)
	}
	return out, err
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

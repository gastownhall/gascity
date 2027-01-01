package beads

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ApplyGraphPlan creates a bead graph via a single hidden bd command so the
// full graph becomes visible only after the underlying transaction commits.
func (s *BdStore) ApplyGraphPlan(ctx context.Context, plan *GraphApplyPlan) (*GraphApplyResult, error) {
	return s.ApplyGraphPlanWithStorage(ctx, plan, StorageDefault)
}

// ApplyGraphPlanWithStorage creates a bead graph in a storage tier selected by
// policy middleware.
func (s *BdStore) ApplyGraphPlanWithStorage(_ context.Context, plan *GraphApplyPlan, storage StorageClass) (*GraphApplyResult, error) {
	if plan == nil {
		return nil, fmt.Errorf("graph apply plan is nil")
	}
	ephemeral, noHistory, err := graphStorageFlags(storage)
	if err != nil {
		return nil, fmt.Errorf("bd create --graph: %w", err)
	}

	data, err := json.Marshal(plan)
	if err != nil {
		return nil, fmt.Errorf("marshaling graph apply plan: %w", err)
	}

	tmpDir := filepath.Join(s.dir, ".gc", "tmp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("creating graph apply temp dir: %w", err)
	}

	f, err := os.CreateTemp(tmpDir, "graph-apply-*.json")
	if err != nil {
		return nil, fmt.Errorf("creating graph apply temp file: %w", err)
	}
	tmpPath := f.Name()
	defer os.Remove(tmpPath) //nolint:errcheck // best-effort cleanup

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("writing graph apply temp file: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("closing graph apply temp file: %w", err)
	}

	args := []string{"create", "--graph", tmpPath, "--json"}
	if ephemeral {
		args = append(args, "--ephemeral")
	}
	if noHistory {
		args = append(args, "--no-history")
	}
	out, err := s.runGraphCreate(args)
	if err != nil {
		if isBdBatchApplyCapabilityRefusal(err.Error()) {
			return nil, fmt.Errorf("bd create --graph: %w: %w", ErrGraphApplyUnsupported, err)
		}
		return nil, fmt.Errorf("bd create --graph: %w", err)
	}

	var result GraphApplyResult
	if err := json.Unmarshal(extractJSON(out), &result); err != nil {
		return nil, fmt.Errorf("bd create --graph: parsing JSON: %w", err)
	}
	if err := ValidateGraphApplyResult(plan, &result); err != nil {
		return nil, fmt.Errorf("bd create --graph: %w", err)
	}
	return &result, nil
}

// runGraphCreate runs the graph create command, replaying the identical
// command (same argv, same plan file) when bd reports a rolled-back
// serialization conflict. bd applies the whole graph in one transaction, so a
// conflict that rolled back leaves nothing behind and a replay cannot build a
// second graph. An ambiguous failure (a timeout or dropped connection) may
// follow a commit that landed, so it is never replayed: that is the
// gastownhall/gascity#5511 duplicate-workflow hazard. It deliberately does not
// use runBDTransientWriteOutputWhen, which adds --dolt-auto-commit off for
// doltlite stores.
func (s *BdStore) runGraphCreate(args []string) ([]byte, error) {
	shouldRetry := func(err error) bool {
		return isBdTransientWriteError(err) && !isBdAmbiguousWriteError(err)
	}
	operation, id := bdWriteTarget(args)
	var (
		out []byte
		err error
	)
	for attempt := 1; attempt <= bdTransientWriteAttempts; attempt++ {
		out, err = s.runner(s.dir, "bd", args...)
		if err == nil || !shouldRetry(err) || attempt == bdTransientWriteAttempts {
			recordWriteBudget(operation, id, attempt, bdTransientWriteAttempts, err, err != nil && shouldRetry(err))
			return out, err
		}
		time.Sleep(time.Duration(attempt) * 25 * time.Millisecond)
	}
	return out, err
}

// isBdBatchApplyCapabilityRefusal reports whether bd refused `bd create
// --graph` because the server of its `bd connect` (http) workspace does not
// advertise the batch-apply operation, or a batch-apply capability the plan
// needs (isBdCapabilityRefusalText for issues.batchApply). A hosted server
// with no atomic multi-record write never advertises issues.batchApply.
//
// bd's http client checks the server's advertised capabilities before it
// dials, so this refusal writes nothing, and the same beads can still be
// created one at a time (ErrGraphApplyUnsupported).
func isBdBatchApplyCapabilityRefusal(text string) bool {
	return isBdCapabilityRefusalText(text, "issues.batchapply")
}

// isBdCapabilityRefusalText reports whether text is bd's refusal of an
// operation for want of a capability whose token starts with token. It matches
// bd's text because no sentinel crosses the subprocess boundary, the same way
// isBdBlockedUnsupported does. It requires the token, so a refusal naming any
// other capability stays an ordinary failure. The shapes, from bd 1.4:
//
//   - the handshake's refusal: `bd serve at <url> (bd_version <v>) does not
//     advertise capability "<token>", which <op> requires`;
//   - the http store's refusal: `operation "<op>" not supported by the http
//     backend (capability "<token>" not advertised by bd serve at <url>)`, or,
//     from the library's own sentinel, `... (capability "<token>" not
//     advertised)`;
//   - a command-level refusal: `... requires server capability "<token>"; bd
//     serve at <url> does not advertise it`.
func isBdCapabilityRefusalText(text, token string) bool {
	msg := strings.ToLower(text)
	if !strings.Contains(msg, strings.ToLower(token)) {
		return false
	}
	return strings.Contains(msg, "does not advertise capability") ||
		strings.Contains(msg, "requires server capability") ||
		(strings.Contains(msg, "not supported by the") && strings.Contains(msg, "not advertised"))
}

func graphStorageFlags(storage StorageClass) (ephemeral bool, noHistory bool, err error) {
	switch storage {
	case StorageDefault, StorageHistory:
		return false, false, nil
	case StorageNoHistory:
		return false, true, nil
	case StorageEphemeral:
		return true, false, nil
	default:
		return false, false, fmt.Errorf("unknown storage class %q", storage)
	}
}

// SupportsEphemeralGraphApply reports whether this store can apply a whole
// graph directly into ephemeral storage.
func (s *BdStore) SupportsEphemeralGraphApply() bool {
	return true
}

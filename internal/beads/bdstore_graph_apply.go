package beads

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	out, err := s.runner(s.dir, "bd", args...)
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

// isBdBatchApplyCapabilityRefusal reports whether bd refused `bd create
// --graph` because the server of its `bd connect` (http) workspace does not
// advertise the batch-apply operation, or a batch-apply capability the plan
// needs. A Beads Cloud cell is such a server: it serves no atomic
// multi-record write, so it never advertises issues.batchApply.
//
// bd's http client checks the server's advertised capabilities before it
// dials, so this refusal writes nothing, and the same beads can still be
// created one at a time (ErrGraphApplyUnsupported).
//
// It matches bd's text because no sentinel crosses the subprocess boundary,
// the same way isBdBlockedUnsupported does. It requires a batch-apply
// capability token, so a refusal naming any other capability (one that a
// one-at-a-time create would need too) stays an ordinary failure. The
// shapes, from bd 1.4:
//
//   - the handshake's refusal: `bd serve at <url> (bd_version <v>) does not
//     advertise capability "issues.batchApply", which applyBatch requires`;
//   - the http store's refusal of a sub-capability: `operation
//     "BatchApplier.ApplyBatch" not supported by the http backend (capability
//     "issues.batchApply.depAddLineage" not advertised by bd serve at <url>)`;
//   - a command-level refusal: `... requires server capability
//     "issues.batchApply"; bd serve at <url> does not advertise it`.
func isBdBatchApplyCapabilityRefusal(text string) bool {
	msg := strings.ToLower(text)
	if !strings.Contains(msg, "issues.batchapply") {
		return false
	}
	return strings.Contains(msg, "does not advertise capability") ||
		strings.Contains(msg, "requires server capability") ||
		(strings.Contains(msg, "not supported by the http backend") && strings.Contains(msg, "not advertised by bd serve"))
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

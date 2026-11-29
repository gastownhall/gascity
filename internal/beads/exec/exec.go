package exec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/execenv"
)

// Store implements [beads.Store] by delegating each operation to a
// user-supplied script via fork/exec. The script receives the operation
// name as its first argument and communicates via stdin/stdout JSON.
//
// Exit codes: 0 = success, 1 = error (stderr has message), 2 = unknown
// operation (treated as success for forward compatibility).
type Store struct {
	script  string
	timeout time.Duration
	env     map[string]string

	// localMu and localStrings back SetLocalString/GetLocalString. Clone-local
	// data is kept in process only, never routed through the script: unlike
	// every other operation, it must not depend on script latency, since the
	// whole point is cheap high-churn writes. It does not survive process
	// restart, which is an accepted limitation for this delegating store.
	localMu      sync.Mutex
	localStrings map[string]map[string]string

	// payloadBlind is DeclarePayloadBlind's grant.
	payloadBlind bool

	// importMu guards the remembered answer to whether the script offers the
	// optional import op (ImportSupported).
	importMu    sync.Mutex
	importKnown bool
	importOK    bool
}

// SetEnv sets environment variables passed to the script process.
func (s *Store) SetEnv(env map[string]string) {
	s.env = env
}

// IDPrefix returns the bead ID prefix for this exec-backed scope, taken from
// the projected GC_BEADS_PREFIX env. NewCachingStore uses this to key the
// per-scope cache (owner metadata); without it an exec-backed rig store caches
// as "(no-prefix)" and the reconciler's rig-scoped scale-check cannot associate
// routed rig beads with the rig pool, so a direct `gc sling <rig>/<agent>` never
// scales a worker.
func (s *Store) IDPrefix() string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(s.env["GC_BEADS_PREFIX"])
}

// NewStore returns a Store that delegates to the given script.
// The script path may be absolute, relative, or a bare name resolved via
// exec.LookPath.
func NewStore(script string) *Store {
	return &Store{
		script:  script,
		timeout: 30 * time.Second,
	}
}

func execProcessEnv(overrides map[string]string) []string {
	out := make([]string, 0, len(os.Environ())+len(overrides))
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || stripExecEnvKey(key) {
			continue
		}
		out = append(out, entry)
	}
	keys := make([]string, 0, len(overrides))
	for key := range overrides {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		out = append(out, key+"="+overrides[key])
	}
	return out
}

func stripExecEnvKey(key string) bool {
	switch key {
	case "GC_BEADS_PREFIX", "GC_CITY", "GC_CITY_PATH", "GC_CITY_ROOT", "GC_CITY_RUNTIME_DIR", "GC_PROVIDER", "GC_RIG", "GC_RIG_ROOT", "GC_STORE_ROOT", "GC_STORE_SCOPE":
		return true
	}
	return strings.HasPrefix(key, "BEADS_") || strings.HasPrefix(key, "GC_DOLT_")
}

// run executes the script with the given args, optionally piping stdinData
// to its stdin. Returns the trimmed stdout on success.
//
// Exit code 2 is treated as success for unknown operation names. When ready is
// called with contract flags, exit code 2 means the invocation was rejected and
// must surface as an error instead of silently returning empty data.
func (s *Store) run(stdinData []byte, args ...string) (string, error) {
	return s.runContext(context.Background(), stdinData, args...)
}

// runContext is run bounded by parent as well as the store's timeout, so a
// caller's cancellation kills the script instead of waiting out the timeout.
func (s *Store) runContext(parent context.Context, stdinData []byte, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, s.timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, s.script, args...)
	if err := execenv.CheckBatchFileArgs(cmd); err != nil {
		return "", fmt.Errorf("exec beads %s: %w", args[0], err)
	}
	// WaitDelay ensures Go forcibly closes I/O pipes after the context
	// expires, even if grandchild processes still hold them open.
	cmd.WaitDelay = 2 * time.Second

	cmd.Env = execProcessEnv(s.env)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if stdinData != nil {
		cmd.Stdin = bytes.NewReader(stdinData)
	}

	err := cmd.Run()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if exitErr.ExitCode() == 2 {
				if readyExit2IsRejectedInvocation(args) {
					errMsg := strings.TrimSpace(stderr.String())
					if errMsg == "" {
						errMsg = err.Error()
					}
					return "", fmt.Errorf("exec beads %s %s: %s", s.script, strings.Join(args, " "), errMsg)
				}
				return "", nil
			}
		}
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = err.Error()
		}
		return "", fmt.Errorf("exec beads %s %s: %s", s.script, strings.Join(args, " "), errMsg)
	}

	return strings.TrimRight(stdout.String(), "\n"), nil
}

func readyExit2IsRejectedInvocation(args []string) bool {
	return len(args) > 1 && args[0] == "ready"
}

// isNotFoundError reports whether an error from the script indicates a
// bead was not found. Scripts signal this by exiting with code 1 and
// including "not found" or "no issue found" in stderr.
func isNotFoundError(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found") || strings.Contains(msg, "no issue found")
}

// parseBead parses a single bead from JSON output.
func parseBead(data string) (beads.Bead, error) {
	var w beadWire
	if err := json.Unmarshal([]byte(data), &w); err != nil {
		return beads.Bead{}, fmt.Errorf("parsing JSON: %w", err)
	}
	b, err := w.toBead()
	if err != nil {
		if w.ID != "" {
			return beads.Bead{}, fmt.Errorf("parsing bead %s: %w", w.ID, err)
		}
		return beads.Bead{}, err
	}
	return b, nil
}

// parseBeadList parses a JSON array of beads. Returns empty slice for
// empty input (not nil).
func parseBeadList(data string) ([]beads.Bead, error) {
	list, _, err := parseBeadRows(data)
	return list, err
}

// execRowSkipToken is the one decision of which row errors a list read drops a
// row for: a non-string gc.exclude_claimants (beads.ErrMetadataParse) makes
// the row unreadable, so it is skipped rather than failing the list. List and
// SkippedRows both ask it. The token is a closed reason, never the error's
// text.
func execRowSkipToken(err error) (string, bool) {
	if errors.Is(err, beads.ErrMetadataParse) {
		return beads.SkippedRowExcludeClaimantsNotString, true
	}
	return "", false
}

// parseBeadRows parses a JSON array of beads into the readable rows and the
// non-closed unreadable ones, as ID to reason token. An unreadable row is
// skipped (and cannot be claimed) rather than failing the whole list, matching
// the native store; it is reported only while it is not closed.
func parseBeadRows(data string) ([]beads.Bead, map[string]string, error) {
	if data == "" {
		return []beads.Bead{}, nil, nil
	}
	var ws []beadWire
	if err := json.Unmarshal([]byte(data), &ws); err != nil {
		return nil, nil, fmt.Errorf("parsing JSON: %w", err)
	}
	result := make([]beads.Bead, 0, len(ws))
	var skipped map[string]string
	for i := range ws {
		b, err := ws[i].toBead()
		if err != nil {
			if token, skip := execRowSkipToken(err); skip {
				if ws[i].Status != "closed" {
					if skipped == nil {
						skipped = map[string]string{}
					}
					skipped[ws[i].ID] = token
				}
				continue
			}
			id := ws[i].ID
			if id == "" {
				id = fmt.Sprintf("#%d", i)
			}
			return nil, nil, fmt.Errorf("parsing bead %s: %w", id, err)
		}
		result = append(result, b)
	}
	return result, skipped, nil
}

var _ beads.SkippedRowReporter = (*Store)(nil)

// SkippedRows reports the non-closed rows List leaves out because their
// gc.exclude_claimants value is not a string (beads.SkippedRowReporter). It
// runs the script's read-only `list` operation, the one an unfiltered List
// runs, and reads nothing else. A canceled or failed script is an error, never
// an empty report.
func (s *Store) SkippedRows(ctx context.Context) (map[string]string, error) {
	out, err := s.runContext(ctx, nil, "list")
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, fmt.Errorf("exec beads skipped rows: %w", cerr)
		}
		return nil, fmt.Errorf("exec beads skipped rows: %w", err)
	}
	_, skipped, err := parseBeadRows(out)
	if err != nil {
		return nil, fmt.Errorf("exec beads skipped rows: %w", err)
	}
	if skipped == nil {
		skipped = map[string]string{}
	}
	return skipped, nil
}

// decodeOptionalBead validates a script's echoed bead when stdout is JSON.
// Empty output and non-JSON text stay success: update scripts are not
// required to echo the bead they wrote. A single echoed bead with a non-string
// gc.exclude_claimants is rejected, as Get and Create reject it. A list of
// echoed beads is validated the way [parseBeadList] validates one: rows with
// bad metadata are skipped, so the list branch yields no metadata error.
func decodeOptionalBead(out string) error {
	out = strings.TrimSpace(out)
	if out == "" {
		return nil
	}
	var err error
	switch out[0] {
	case '{':
		_, err = parseBead(out)
	case '[':
		_, err = parseBeadList(out)
	default:
		return nil
	}
	if err != nil && errors.Is(err, beads.ErrMetadataParse) {
		return err
	}
	return nil
}

// toBead converts the wire format to a Gas City Bead.
func (w *beadWire) toBead() (beads.Bead, error) {
	var priority *int
	if w.Priority != nil {
		cloned := *w.Priority
		priority = &cloned
	}
	status := w.Status
	if strings.TrimSpace(status) == "" {
		status = "open"
	}
	metadata, err := coerceMetadata(w.Metadata)
	if err != nil {
		return beads.Bead{}, err
	}
	return beads.Bead{
		ID:          w.ID,
		Title:       w.Title,
		Status:      status,
		Type:        w.Type,
		Priority:    priority,
		CreatedAt:   w.CreatedAt,
		UpdatedAt:   w.UpdatedAt,
		Assignee:    w.Assignee,
		From:        w.From,
		ParentID:    w.ParentID,
		Ref:         w.Ref,
		Needs:       w.Needs,
		Description: w.Description,
		Labels:      w.Labels,
		Metadata:    metadata,
		Ephemeral:   w.Ephemeral,
		NoHistory:   w.NoHistory,
		DeferUntil:  cloneTimePtr(w.DeferUntil),
		CloseReason: closeReasonFor(status, w.CloseReason),
	}, nil
}

// closeReasonFor keeps a script's close_reason only on a closed bead: a bead
// that is not closed has no close reason.
func closeReasonFor(status, reason string) string {
	if status != "closed" {
		return ""
	}
	return reason
}

func cloneTimePtr(v *time.Time) *time.Time {
	if v == nil {
		return nil
	}
	cloned := *v
	return &cloned
}

// coerceMetadata converts raw JSON metadata values to strings. Backing stores
// may return numbers or booleans; the domain model is map[string]string.
//
// gc.exclude_claimants is a comma-separated identity list. A non-string JSON
// value must not become its raw text: that text matches no claimant, so the
// exclusion would fail open. It is reported as beads.ErrMetadataParse: Get and
// Create reject the bead, and list reads skip it.
func coerceMetadata(raw map[string]json.RawMessage) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	m := make(map[string]string, len(raw))
	for k, v := range raw {
		if k == beadmeta.ExcludeClaimantsMetadataKey && (len(v) == 0 || v[0] != '"') {
			return nil, fmt.Errorf("metadata %s must be a string: %w", k, beads.ErrMetadataParse)
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			m[k] = s
		} else {
			// Number, boolean, or other non-string — use the raw JSON text.
			m[k] = strings.TrimSpace(string(v))
		}
	}
	return m, nil
}

// Create persists a new bead: script create (stdin: JSON)
func (s *Store) Create(b beads.Bead) (beads.Bead, error) {
	if b.Type == "" {
		b.Type = "task"
	}
	data, err := marshalCreate(b)
	if err != nil {
		return beads.Bead{}, fmt.Errorf("exec beads create: marshaling: %w", err)
	}
	out, err := s.run(data, "create")
	if err != nil {
		return beads.Bead{}, fmt.Errorf("exec beads create: %w", err)
	}
	result, err := parseBead(out)
	if err != nil {
		return beads.Bead{}, fmt.Errorf("exec beads create: %w", err)
	}
	return result, nil
}

// Get retrieves a bead by ID: script get <id>
func (s *Store) Get(id string) (beads.Bead, error) {
	out, err := s.run(nil, "get", id)
	if err != nil {
		if isNotFoundError(err) {
			return beads.Bead{}, fmt.Errorf("getting bead %q: %w", id, beads.ErrNotFound)
		}
		return beads.Bead{}, fmt.Errorf("getting bead %q: %w", id, err)
	}
	result, err := parseBead(out)
	if err != nil {
		return beads.Bead{}, fmt.Errorf("exec beads get: %w", err)
	}
	return result, nil
}

// Update modifies fields of an existing bead: script update <id> (stdin: JSON)
func (s *Store) Update(id string, opts beads.UpdateOpts) error {
	// The exec protocol's update document has no removal field; a script
	// would see only the sets and report success with the keys still set.
	if len(opts.UnsetMetadata) > 0 {
		return fmt.Errorf("exec beads update %q: %w", id, beads.ErrUnsetMetadataUnsupported)
	}
	data, err := marshalUpdate(opts)
	if err != nil {
		return fmt.Errorf("exec beads update: marshaling: %w", err)
	}
	out, err := s.run(data, "update", id)
	if err != nil {
		if isNotFoundError(err) {
			return fmt.Errorf("updating bead %q: %w", id, beads.ErrNotFound)
		}
		return fmt.Errorf("updating bead %q: %w", id, err)
	}
	if err := decodeOptionalBead(out); err != nil {
		return fmt.Errorf("exec beads update: %w", err)
	}
	return nil
}

// Close sets a bead's status to "closed": script close <id>.
//
// This delegate stays bare (no --force). The exec: wrapper scripts
// (contrib/beads-scripts/gc-beads-k8s, gc-beads-br) are the canonical place
// that injects --force for bd's cross-actor close guard
// (gastownhall/beads#3734): they run under the pod/controller actor with
// BEADS_ACTOR stripped while closing agent-owned beads, mirroring the SDK
// BdStore, which always force-closes. Do not add --force here — the wrappers
// read the bead id as their first positional argument, so a leading --force
// would break them. A new exec: wrapper that closes agent-owned beads must
// inject --force itself.
func (s *Store) Close(id string) error {
	_, err := s.run(nil, "close", id)
	if err != nil {
		if isNotFoundError(err) {
			return fmt.Errorf("closing bead %q: %w", id, beads.ErrNotFound)
		}
		return fmt.Errorf("closing bead %q: %w", id, err)
	}
	return nil
}

// Reopen sets a bead's status to "open": script reopen <id>
func (s *Store) Reopen(id string) error {
	// metadata.close_reason is a closer's input; a reopened bead must not hand
	// it to its next close, so it is cleared before the reopen, as BdStore does.
	if b, err := s.Get(id); err == nil && b.Status != "open" && strings.TrimSpace(b.Metadata["close_reason"]) != "" {
		if err := s.SetMetadata(id, "close_reason", ""); err != nil {
			return fmt.Errorf("reopening bead %q: clearing close_reason: %w", id, err)
		}
	}
	_, err := s.run(nil, "reopen", id)
	if err != nil {
		if isNotFoundError(err) {
			return fmt.Errorf("reopening bead %q: %w", id, beads.ErrNotFound)
		}
		return fmt.Errorf("reopening bead %q: %w", id, err)
	}
	return nil
}

// CloseAll closes multiple beads and sets metadata on each.
func (s *Store) CloseAll(ids []string, metadata map[string]string) (int, error) {
	closed := 0
	for _, id := range ids {
		for k, v := range metadata {
			_ = s.SetMetadata(id, k, v)
		}
		if err := s.Close(id); err == nil {
			closed++
		}
	}
	return closed, nil
}

// List returns beads matching the query.
func (s *Store) List(query beads.ListQuery) ([]beads.Bead, error) {
	if !query.HasFilter() && !query.AllowScan {
		return nil, fmt.Errorf("exec beads list: %w", beads.ErrQueryRequiresScan)
	}

	var (
		out string
		err error
	)
	switch {
	case query.ParentID != "":
		out, err = s.run(nil, "children", query.ParentID)
	case query.Label != "":
		out, err = s.run(nil, "list-by-label", query.Label, "0")
	default:
		args := []string{"list"}
		if query.Status != "" {
			args = append(args, "--status="+query.Status)
		}
		if query.Assignee != "" {
			args = append(args, "--assignee="+query.Assignee)
		}
		if query.Type != "" {
			args = append(args, "--type="+query.Type)
		}
		// SeekAfter (like CreatedBefore) is applied Go-side after the script
		// returns, so a script-side limit would cut rows before the boundary
		// filter runs and silently skip page rows.
		if query.Limit > 0 && query.CreatedBefore.IsZero() && query.SeekAfter == nil {
			args = append(args, "--limit="+strconv.Itoa(query.Limit))
		}
		out, err = s.run(nil, args...)
	}
	if err != nil {
		return nil, fmt.Errorf("exec beads list: %w", err)
	}
	list, err := parseBeadList(out)
	if err != nil {
		return nil, err
	}
	return beads.ApplyListQuery(list, query), nil
}

// ListOpen returns non-closed beads by default. The exec protocol's `list`
// command may return all beads, so the store enforces the status filter
// client-side.
func (s *Store) ListOpen(status ...string) ([]beads.Bead, error) {
	query := beads.ListQuery{AllowScan: true}
	if len(status) > 0 {
		query.Status = status[0]
	}
	return s.List(query)
}

// Ready returns actionable open beads (excluding infrastructure types):
// script ready [--include-ephemeral]
func (s *Store) Ready(query ...beads.ReadyQuery) ([]beads.Bead, error) {
	q := beads.ReadyQuery{}
	if len(query) > 0 {
		q = query[0]
	}
	args := []string{"ready"}
	if q.TierMode == beads.TierBoth || q.TierMode == beads.TierWisps {
		args = append(args, "--include-ephemeral")
	}
	out, err := s.run(nil, args...)
	if err != nil {
		return nil, fmt.Errorf("exec beads ready: %w", err)
	}
	all, err := parseBeadList(out)
	if err != nil {
		return nil, err
	}
	result := all[:0]
	now := time.Now().UTC()
	for _, b := range all {
		if beads.IsReadyCandidateForTier(b, now, q.TierMode) {
			result = append(result, b)
		}
	}
	return beads.ApplyListQuery(result, beads.ListQuery{Assignee: q.Assignee, Limit: q.Limit, TierMode: q.TierMode}), nil
}

// Children returns non-closed beads whose ParentID matches by default:
// script children <parent-id>
func (s *Store) Children(parentID string, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	return s.List(beads.ListQuery{
		ParentID:      parentID,
		IncludeClosed: beads.HasOpt(opts, beads.IncludeClosed),
		Sort:          beads.SortCreatedAsc,
	})
}

// ListByLabel returns non-closed beads matching a label by default:
// script list-by-label <label> <limit>
func (s *Store) ListByLabel(label string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	return s.List(beads.ListQuery{
		Label:         label,
		Limit:         limit,
		IncludeClosed: beads.HasOpt(opts, beads.IncludeClosed),
		Sort:          beads.SortCreatedDesc,
		TierMode:      beads.TierModeFromOpts(opts),
	})
}

// ListByAssignee returns beads assigned to the given agent with the specified
// status.
func (s *Store) ListByAssignee(assignee, status string, limit int) ([]beads.Bead, error) {
	return s.List(beads.ListQuery{
		Assignee: assignee,
		Status:   status,
		Limit:    limit,
		Sort:     beads.SortCreatedDesc,
	})
}

// ListByMetadata returns beads whose metadata contains all key-value pairs in
// filters.
func (s *Store) ListByMetadata(filters map[string]string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	return s.List(beads.ListQuery{
		Metadata:      filters,
		Limit:         limit,
		IncludeClosed: beads.HasOpt(opts, beads.IncludeClosed),
		Sort:          beads.SortCreatedDesc,
		TierMode:      beads.TierModeFromOpts(opts),
	})
}

// SetMetadata sets a key-value metadata pair: script set-metadata <id> <key> (stdin: value)
func (s *Store) SetMetadata(id, key, value string) error {
	_, err := s.run([]byte(value), "set-metadata", id, key)
	if err != nil {
		return fmt.Errorf("setting metadata on %q: %w", id, err)
	}
	return nil
}

// SetMetadataBatch sets multiple key-value metadata pairs on a bead.
// Delegates to sequential SetMetadata calls.
func (s *Store) SetMetadataBatch(id string, kvs map[string]string) error {
	for k, v := range kvs {
		if err := s.SetMetadata(id, k, v); err != nil {
			return err
		}
	}
	return nil
}

// SetLocalString sets a clone-local string value for a bead. See
// [beads.Store.SetLocalString]. Kept in an in-process map rather than
// delegated to the script, so it never pays script-invocation latency and
// never validates that id refers to an existing bead — see the interface
// doc comment for why.
func (s *Store) SetLocalString(id, key, value string) error {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	if value == "" {
		delete(s.localStrings[id], key)
		return nil
	}
	if s.localStrings == nil {
		s.localStrings = make(map[string]map[string]string)
	}
	if s.localStrings[id] == nil {
		s.localStrings[id] = make(map[string]string)
	}
	s.localStrings[id][key] = value
	return nil
}

// GetLocalString returns the clone-local string value for a bead. See
// [beads.Store.GetLocalString].
func (s *Store) GetLocalString(id, key string) (string, error) {
	s.localMu.Lock()
	defer s.localMu.Unlock()
	return s.localStrings[id][key], nil
}

// Tx executes fn sequentially against the exec store.
func (s *Store) Tx(_ string, fn func(beads.Tx) error) error {
	if fn == nil {
		return errors.New("beads tx: nil callback")
	}
	return fn(s)
}

// Delete permanently removes a bead by calling the "delete" subcommand.
func (s *Store) Delete(id string) error {
	if _, err := s.run(nil, "delete", "--force", id); err != nil {
		return err
	}
	s.localMu.Lock()
	delete(s.localStrings, id)
	s.localMu.Unlock()
	return nil
}

// Ping verifies the store script is accessible by running a list operation.
func (s *Store) Ping() error {
	_, err := s.run(nil, "list")
	if err != nil {
		return fmt.Errorf("exec store ping: %w", err)
	}
	return nil
}

// DepAdd delegates dependency creation to the script's dep-add operation.
func (s *Store) DepAdd(issueID, dependsOnID, depType string) error {
	_, err := s.run(nil, "dep-add", issueID, dependsOnID, depType)
	if err != nil {
		return fmt.Errorf("adding dep %s→%s: %w", issueID, dependsOnID, err)
	}
	return nil
}

// DepRemove delegates dependency removal to the script's dep-remove operation.
func (s *Store) DepRemove(issueID, dependsOnID string) error {
	_, err := s.run(nil, "dep-remove", issueID, dependsOnID)
	if err != nil {
		return fmt.Errorf("removing dep %s→%s: %w", issueID, dependsOnID, err)
	}
	return nil
}

// DepList delegates dependency listing to the script's dep-list operation.
func (s *Store) DepList(id, direction string) ([]beads.Dep, error) {
	out, err := s.run(nil, "dep-list", id, direction)
	if err != nil {
		return nil, fmt.Errorf("listing deps for %q: %w", id, err)
	}
	if strings.TrimSpace(out) == "" {
		return nil, nil
	}
	var deps []beads.Dep
	if err := json.Unmarshal([]byte(out), &deps); err != nil {
		return nil, fmt.Errorf("exec beads dep-list: parsing JSON: %w", err)
	}
	return deps, nil
}

// DeclarePayloadBlind records that this store's provider keeps no dependency
// payload anywhere it could be read from: the exec protocol has no payload
// field (a create request carries none and dep-add takes three arguments), and
// the provider is not backed by bd, where a graph plan can have written one.
// Whether the provider is bd-backed is the caller's knowledge, not the
// protocol's, so the store declares nothing until the caller that built it
// grants it (cmd/gc's exec store opener).
func (s *Store) DeclarePayloadBlind() {
	s.payloadBlind = true
}

// DepMetadataAbsentByProtocol reports the declaration DeclarePayloadBlind
// granted.
func (s *Store) DepMetadataAbsentByProtocol() (string, bool) {
	if s == nil || !s.payloadBlind {
		return "", false
	}
	return "exec", true
}

// Compile-time interface checks.
var (
	_ beads.Store                       = (*Store)(nil)
	_ beads.DepMetadataAbsentByProtocol = (*Store)(nil)
)

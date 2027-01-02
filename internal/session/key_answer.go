package session

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
)

// ErrKeyUnanswered reports that a start would act on a stored session key its
// caller holds no answer for (WithKeyAnswer). Nothing was started, stopped,
// sent or written: the caller asks the provider about the row's key, outside
// every lock, and calls again.
var ErrKeyUnanswered = errors.New("no answer about the session's stored key")

// KeyAnswer is what a caller learned from a provider that names the
// transcript root of each start itself (transcript_probe_command).
type KeyAnswer struct {
	// Key is the stored session key the answer is about, empty before the
	// caller asked.
	Key string
	// Retire drops Key: the start opens its conversation under NewKey, or
	// under none when NewKey is empty.
	Retire bool
	NewKey string
}

type keyAnswerCtxKey struct{}

// WithKeyAnswer is ctx for a session whose provider must be asked before each
// start. A Manager call under it starts nothing on a stored key other than
// a.Key: it returns ErrKeyUnanswered.
func WithKeyAnswer(ctx context.Context, a KeyAnswer) context.Context {
	return context.WithValue(ctx, keyAnswerCtxKey{}, a)
}

// keyAnswered is ErrKeyUnanswered when ctx holds an answer that is not about
// b's stored key. A row with no key has nothing to ask about.
func keyAnswered(ctx context.Context, b beads.Bead) error {
	a, ok := ctx.Value(keyAnswerCtxKey{}).(KeyAnswer)
	key := strings.TrimSpace(b.Metadata["session_key"])
	if !ok || key == "" || key == a.Key {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrKeyUnanswered, b.ID)
}

// applyKeyAnswer is keyAnswered for a start about to launch b, and retires
// the key when the answer says so, in one write: the mint that follows
// consumes the continuation reset it leaves pending. A row that moved since b
// was read keeps its key, and the caller asks again.
func (m *Manager) applyKeyAnswer(ctx context.Context, id string, b *beads.Bead) error {
	if err := keyAnswered(ctx, *b); err != nil {
		return err
	}
	a, _ := ctx.Value(keyAnswerCtxKey{}).(KeyAnswer)
	if !a.Retire || strings.TrimSpace(b.Metadata["session_key"]) == "" {
		return nil
	}
	patch := MetadataPatch{"session_key": a.NewKey, "started_config_hash": "", "continuation_reset_pending": "true"}
	for _, k := range primingResetKeys {
		patch[k] = ""
	}
	res, err := NewStore(m.store).Commit(Decide(infoFromPersistedBead(*b), FactsDefault), patch)
	if err != nil {
		return fmt.Errorf("retiring the session key of %s: %w", id, err)
	}
	if res != CommitLanded {
		return fmt.Errorf("%w: %s: the row %s", ErrKeyUnanswered, id, res)
	}
	maps.Copy(b.Metadata, patch)
	return nil
}

// LaunchConfig is hints as a start of session id would launch them now, the
// row's work dir and identity env included, for a caller that asks about the
// start before making it. The start mints its own incarnation, so the
// identity here is the one the row records.
func (m *Manager) LaunchConfig(id string, hints runtime.Config) (runtime.Config, error) {
	b, _, err := m.sessionBead(id)
	if err != nil {
		return runtime.Config{}, err
	}
	if hints.WorkDir == "" {
		hints.WorkDir = b.Metadata["work_dir"]
	}
	info := infoFromPersistedBead(b)
	inc := Incarnation{ID: id, Generation: DefaultGeneration, ContinuationEpoch: DefaultContinuationEpoch}
	if f, ok := InputFenceFor(info); ok {
		inc.Generation, inc.ContinuationEpoch, inc.token = f.Generation, f.Epoch, f.Token
	}
	return startConfig(hints, b, inc), nil
}

package extmsg

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/session"
)

// sessionIdentity is the read-time expansion of one session selector into
// every address key that selector's session may have been recorded under:
// the selector itself first, then the live bead ID, the session_name, and
// the alias, each verified to still belong to that same live session.
//
// Bindings, participants, and memberships store whichever selector was
// presented at write time (bead ID, name, alias, or seat). A reader that
// compares only the presented selector treats the same session as a
// stranger when it shows up under a different address of itself. The
// identity rule closes that gap at read time without changing any write:
// a stored record belongs to the reader when its key is one of the
// identity's keys.
//
// The expansion is deliberately conservative. A selector the directory
// cannot resolve (not found), cannot attribute (ambiguous), or that names
// a closed or identity-released session widens nothing: only the exact
// selector matches. A directory that fails outright is an error — never a
// silent narrowing that would strand live conversations.
type sessionIdentity struct {
	// keys are the candidate stored keys, in probe order: the trimmed
	// selector first, then the verified live bead ID, session_name, and
	// alias. Order matters for readers that retry keys in sequence and
	// stop at the first hit.
	keys []string
	// liveID is the directory-verified bead ID of the identity's session
	// (empty when the selector did not resolve to a live session).
	liveID string
	// sessionName is the verified session's raw session_name metadata
	// (empty when the identity did not resolve). Publish-target discovery
	// probes the respawn-surviving session-name labels in addition to the
	// per-key labels, because bindings and participants whose stored bead
	// ID went stale across a respawn are only reachable through it.
	sessionName string
}

// resolveSessionIdentity expands selector per the sessionIdentity contract.
// A nil directory yields the exact selector only, which preserves the
// legacy behavior of readers constructed without a session directory.
func resolveSessionIdentity(directory session.AddressDirectory, selector string) (sessionIdentity, error) {
	selector = strings.TrimSpace(selector)
	identity := sessionIdentity{keys: []string{}}
	if selector == "" {
		return identity, nil
	}
	identity.appendKey(selector)
	if nilAddressDirectory(directory) {
		return identity, nil
	}
	info, err := directory.ResolveAddress(selector, false)
	if err != nil {
		if errors.Is(err, session.ErrSessionNotFound) || errors.Is(err, session.ErrAmbiguous) {
			return identity, nil
		}
		return identity, newSafeOperationError("resolve session identity", err)
	}
	if strings.TrimSpace(info.ID) == "" {
		return identity, fmt.Errorf("%w: session directory returned an empty session ID", ErrInvariantViolation)
	}
	if info.Closed || session.LifecycleIdentityReleasedInfo(info) {
		// A closed or retired identity owns no live alternate addresses.
		return identity, nil
	}
	identity.liveID = strings.TrimSpace(info.ID)
	if err := identity.appendVerifiedKey(directory, identity.liveID); err != nil {
		return identity, err
	}
	for _, candidate := range []string{
		strings.TrimSpace(info.SessionNameMetadata),
		strings.TrimSpace(info.Alias),
	} {
		if err := identity.appendVerifiedKey(directory, candidate); err != nil {
			return identity, err
		}
	}
	// The session-name label probe runs only for a name that verified into
	// the key set; an unattributable name must not widen discovery.
	if identity.matches(strings.TrimSpace(info.SessionNameMetadata)) {
		identity.sessionName = strings.TrimSpace(info.SessionNameMetadata)
	}
	return identity, nil
}

// appendKey adds a non-empty, not-yet-present key.
func (i *sessionIdentity) appendKey(key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	for _, existing := range i.keys {
		if existing == key {
			return
		}
	}
	i.keys = append(i.keys, key)
}

// appendVerifiedKey adds key only when the directory resolves it back to
// the identity's live session. A key that no longer resolves, resolves
// ambiguously, or has been taken over by another session is skipped — the
// expansion narrows, never re-points. An empty key is a no-op.
func (i *sessionIdentity) appendVerifiedKey(directory session.AddressDirectory, key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	verified, err := directory.ResolveAddress(key, false)
	switch {
	case err == nil:
		if strings.TrimSpace(verified.ID) == "" {
			return fmt.Errorf("%w: session directory returned an empty session ID", ErrInvariantViolation)
		}
		if !verified.Closed && !session.LifecycleIdentityReleasedInfo(verified) && verified.ID == i.liveID {
			i.appendKey(key)
		}
	case errors.Is(err, session.ErrSessionNotFound), errors.Is(err, session.ErrAmbiguous):
		// Fail-soft: the candidate key simply does not widen the identity.
	default:
		return newSafeOperationError("verify session identity key", err)
	}
	return nil
}

// matches reports whether a stored record key belongs to the identity's
// session. An empty key never matches.
func (i sessionIdentity) matches(key string) bool {
	key = strings.TrimSpace(key)
	if key == "" {
		return false
	}
	for _, candidate := range i.keys {
		if candidate == key {
			return true
		}
	}
	return false
}

package extmsg

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/session"
)

// sessionIdentity is the set of addresses one caller session answers to.
//
// Participants, 1:1 bindings and transcript memberships are stored under
// whatever selector the binder presented (a seat or session name, an alias, or
// a bead ID), while a running session usually presents its live bead ID. A
// reader that misses on the exact stored key retries with this identity so the
// session is not a stranger to records stored under another of its addresses.
//
// keys[0] is always the trimmed selector the caller presented; any further
// keys are addresses the session address directory confirms belong to the
// same live session.
type sessionIdentity struct {
	keys []string
}

// resolveSessionIdentity expands selector into the addresses of the live
// session it names: the live bead ID, then its session_name and alias, each
// kept only when the directory resolves it back to that same live bead (so
// one session's alias colliding with another session's name never widens the
// key set).
//
// A missing, ambiguous, closed or identity-released session, or a nil
// directory, yields the selector alone. Any other directory failure is
// returned as a safe operation error that carries no selector.
func resolveSessionIdentity(directory session.AddressDirectory, selector string) (sessionIdentity, error) {
	selector = strings.TrimSpace(selector)
	identity := sessionIdentity{keys: []string{selector}}
	if selector == "" || nilAddressDirectory(directory) {
		return identity, nil
	}
	info, err := directory.ResolveAddress(selector, false)
	switch {
	case errors.Is(err, session.ErrSessionNotFound), errors.Is(err, session.ErrAmbiguous):
		return identity, nil
	case err != nil:
		return sessionIdentity{}, newSafeOperationError("resolve session identity", err)
	}
	liveID := strings.TrimSpace(info.ID)
	if liveID == "" {
		return sessionIdentity{}, fmt.Errorf("%w: session directory returned an empty session ID", ErrInvariantViolation)
	}
	if info.Closed || session.LifecycleIdentityReleasedInfo(info) {
		return identity, nil
	}
	identity.add(liveID)
	for _, address := range []string{info.SessionNameMetadata, info.Alias} {
		address = strings.TrimSpace(address)
		if address == "" || identity.matches(address) {
			continue
		}
		owner, err := directory.ResolveAddress(address, false)
		switch {
		case errors.Is(err, session.ErrSessionNotFound), errors.Is(err, session.ErrAmbiguous):
			continue
		case err != nil:
			return sessionIdentity{}, newSafeOperationError("resolve session identity", err)
		}
		if strings.TrimSpace(owner.ID) == liveID {
			identity.add(address)
		}
	}
	return identity, nil
}

func (i *sessionIdentity) add(key string) {
	if key != "" && !slices.Contains(i.keys, key) {
		i.keys = append(i.keys, key)
	}
}

// matches reports whether stored is one of the identity's addresses.
func (i sessionIdentity) matches(stored string) bool {
	stored = strings.TrimSpace(stored)
	return stored != "" && slices.Contains(i.keys, stored)
}

// alternates returns the addresses other than the presented selector, in
// resolution order: live bead ID, session name, alias.
func (i sessionIdentity) alternates() []string {
	if len(i.keys) <= 1 {
		return nil
	}
	return i.keys[1:]
}

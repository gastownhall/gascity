// session_resolve.go provides CLI-level session resolution.
// The core resolution logic lives in internal/session.ResolveSessionID.
package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// resolveSessionID delegates to session.ResolveSessionID.
func resolveSessionID(store beads.Store, identifier string) (string, error) {
	return session.ResolveSessionID(beads.SessionStore{Store: store}, identifier)
}

type namedSessionResolveOptions struct {
	allowClosed         bool
	materialize         bool
	materializeMetadata map[string]string
	// skipExactID skips the bead-id lookup for a caller that has just made it
	// (resolveExactSessionInfo), so a miss is not asked twice.
	skipExactID bool
	// beforeReopen, when materializing, is called with the id of a closed
	// configured named row before it is reopened; an error leaves the row
	// closed and is the resolution's.
	beforeReopen func(id string) error
	// stderr, when materializing, receives the materializer's report of a
	// session start it left to the reconciler (noteDeferredSessionStart); nil
	// discards it, for a caller that reports the start itself.
	stderr io.Writer
	// observeOnly: the resolution writes nothing, not even the empty-type
	// heal of scanned rows (resolveOpenQualifiedAliasBasename).
	observeOnly bool
}

const templateTargetPrefix = "template:"

var errNamedSessionConflict = errors.New("configured named session conflict")

// configuredNamedSessionResolver resolves identifier as a configured named
// session: the id, whether the identifier named a configured session at all,
// and the failure.
type configuredNamedSessionResolver func(cityPath string, cfg *config.City, store beads.Store, identifier string, opts namedSessionResolveOptions) (string, bool, error)

// lookupConfiguredNamedSessionID is resolveConfiguredNamedSessionID that only
// reads: it returns the configured named session's live bead and never reopens
// or creates one, whatever opts asks. A verify-only caller resolves through it.
func lookupConfiguredNamedSessionID(
	cityPath string,
	cfg *config.City,
	store beads.Store,
	identifier string,
	_ namedSessionResolveOptions,
) (string, bool, error) {
	if cfg == nil || store == nil {
		return "", false, fmt.Errorf("%w: %q", session.ErrSessionNotFound, identifier)
	}
	cityName := config.EffectiveCityName(cfg, filepath.Base(cityPath))
	spec, ok, err := findNamedSessionSpecForTarget(cfg, cityName, identifier)
	if err != nil {
		return "", false, err
	}
	if !ok {
		return "", false, fmt.Errorf("%w: %q", session.ErrSessionNotFound, identifier)
	}
	lookup, err := session.LookupConfiguredNamedSession(beads.SessionStore{Store: store}, spec)
	if err != nil {
		return "", true, fmt.Errorf("looking up configured named session: %w", err)
	}
	if lookup.HasCanonical {
		return lookup.Canonical.ID, true, nil
	}
	if lookup.HasConflict {
		return "", true, fmt.Errorf("%w: %q conflicts with configured named session %q via live bead %s", errNamedSessionConflict, identifier, spec.Identity, lookup.Conflict.ID)
	}
	return "", false, fmt.Errorf("%w: %q", session.ErrSessionNotFound, identifier)
}

func resolveConfiguredNamedSessionID(
	cityPath string,
	cfg *config.City,
	store beads.Store,
	identifier string,
	opts namedSessionResolveOptions,
) (string, bool, error) {
	if cfg == nil || store == nil {
		return "", false, fmt.Errorf("%w: %q", session.ErrSessionNotFound, identifier)
	}
	cityName := config.EffectiveCityName(cfg, filepath.Base(cityPath))
	spec, ok, err := findNamedSessionSpecForTarget(cfg, cityName, identifier)
	if err != nil {
		return "", false, err
	}
	if !ok {
		return "", false, fmt.Errorf("%w: %q", session.ErrSessionNotFound, identifier)
	}
	lookup, err := session.LookupConfiguredNamedSession(beads.SessionStore{Store: store}, spec)
	if err != nil {
		return "", true, fmt.Errorf("looking up configured named session: %w", err)
	}
	if lookup.HasCanonical {
		return lookup.Canonical.ID, true, nil
	}
	// When materializing, check for a closed bead with this identity and
	// reopen it (preserves bead ID for reference continuity).
	if opts.materialize {
		if err := beforeConfiguredNamedSessionReopen(store, cfg, cityName, spec, opts.beforeReopen); err != nil {
			return "", true, err
		}
		if bead, _, ok := reopenClosedConfiguredNamedSessionBead(
			cityPath, store, cfg, cityName, spec.Identity, spec.SessionName, "stopped", time.Now().UTC(), opts.materializeMetadata, io.Discard,
		); ok {
			return bead.ID, true, nil
		}
	}
	if lookup.HasConflict {
		return "", true, fmt.Errorf("%w: %q conflicts with configured named session %q via live bead %s", errNamedSessionConflict, identifier, spec.Identity, lookup.Conflict.ID)
	}
	if !opts.materialize {
		return "", false, fmt.Errorf("%w: %q", session.ErrSessionNotFound, identifier)
	}
	id, err := ensureSessionIDForTemplateWithOptions(cityPath, cfg, store, spec.Identity, opts.stderr, ensureSessionForTemplateOptions{
		materializeMetadata: opts.materializeMetadata,
	})
	return id, true, err
}

func resolveSessionIDWithConfig(cityPath string, cfg *config.City, store beads.Store, identifier string) (string, error) {
	return resolveSessionIDWithOptions(cityPath, cfg, store, identifier, namedSessionResolveOptions{})
}

func resolveSessionIDAllowClosedWithConfig(cityPath string, cfg *config.City, store beads.Store, identifier string) (string, error) {
	return resolveSessionIDWithOptions(cityPath, cfg, store, identifier, namedSessionResolveOptions{allowClosed: true})
}

// resolveSessionIDMaterializingNamed resolves identifier, materializing a
// configured named session that has no row yet. stderr receives the
// materializer's report of a start it left to the reconciler; nil discards it.
func resolveSessionIDMaterializingNamed(cityPath string, cfg *config.City, store beads.Store, identifier string, stderr io.Writer) (string, error) {
	return resolveSessionIDWithOptions(cityPath, cfg, store, identifier, namedSessionResolveOptions{materialize: true, stderr: stderr})
}

// resolveSessionIDMaterializingNamedBeforeReopen is
// resolveSessionIDMaterializingNamed calling beforeReopen with a closed
// configured named row's id before it reopens it; an error from beforeReopen
// leaves the row closed and is returned.
func resolveSessionIDMaterializingNamedBeforeReopen(cityPath string, cfg *config.City, store beads.Store, identifier string, beforeReopen func(id string) error) (string, error) {
	return resolveSessionIDWithOptions(cityPath, cfg, store, identifier, namedSessionResolveOptions{materialize: true, beforeReopen: beforeReopen})
}

func resolveSessionIDMaterializingNamedWithMetadata(cityPath string, cfg *config.City, store beads.Store, identifier string, metadata map[string]string) (string, error) {
	return resolveSessionIDWithOptions(cityPath, cfg, store, identifier, namedSessionResolveOptions{
		materialize:         true,
		materializeMetadata: metadata,
	})
}

// isTemplateTarget reports whether identifier is a "template:<name>" target,
// which names a template to start fresh rather than a session to resolve.
func isTemplateTarget(identifier string) bool {
	identifier = strings.TrimSpace(identifier)
	if !strings.HasPrefix(identifier, templateTargetPrefix) {
		return false
	}
	return normalizeNamedSessionTarget(strings.TrimSpace(strings.TrimPrefix(identifier, templateTargetPrefix))) != ""
}

func resolveSessionIDWithOptions(
	cityPath string,
	cfg *config.City,
	store beads.Store,
	identifier string,
	opts namedSessionResolveOptions,
) (string, error) {
	return resolveSessionIDVia(resolveConfiguredNamedSessionID, cityPath, cfg, store, identifier, opts)
}

// resolveObservedSessionID is resolveSessionIDWithOptions for a verify-only
// caller: a configured named session without a live bead is not found rather
// than materialized.
func resolveObservedSessionID(
	cityPath string,
	cfg *config.City,
	store beads.Store,
	identifier string,
	opts namedSessionResolveOptions,
) (string, error) {
	return resolveSessionIDVia(lookupConfiguredNamedSessionID, cityPath, cfg, store, identifier, opts)
}

// resolveSessionIDVia is the resolution both callers share; resolveNamed
// decides whether a configured named session may be reopened or created.
func resolveSessionIDVia(
	resolveNamed configuredNamedSessionResolver,
	cityPath string,
	cfg *config.City,
	store beads.Store,
	identifier string,
	opts namedSessionResolveOptions,
) (string, error) {
	if store == nil {
		return "", fmt.Errorf("session store unavailable")
	}
	sessions := beads.SessionStore{Store: store}
	if isTemplateTarget(identifier) {
		return "", fmt.Errorf("%w: %q", session.ErrSessionNotFound, identifier)
	}
	if !opts.skipExactID {
		if id, err := session.ResolveSessionIDByExactID(sessions, identifier); err == nil {
			return id, nil
		} else if !errors.Is(err, session.ErrSessionNotFound) {
			return "", err
		}
	}
	if id, matched, err := resolveNamed(cityPath, cfg, store, identifier, opts); err == nil {
		return id, nil
	} else if matched || !errors.Is(err, session.ErrSessionNotFound) {
		return "", fmt.Errorf("resolving configured named session %q: %w", identifier, err)
	}
	if id, err := session.ResolveSessionID(sessions, identifier); err == nil {
		if cfg != nil {
			if info, getErr := sessionFrontDoor(store).Get(id); getErr == nil {
				if isNamedSessionInfo(info) {
					identity := namedSessionIdentityInfo(info)
					if identity != "" && config.FindNamedSession(cfg, identity) == nil {
						return "", fmt.Errorf("%w: %q", session.ErrSessionNotFound, identifier)
					}
				}
			}
		}
		return id, nil
	} else if !errors.Is(err, session.ErrSessionNotFound) {
		return "", err
	}
	if id, err := resolveOpenQualifiedAliasBasename(store, identifier, !opts.observeOnly); err == nil {
		return id, nil
	} else if !errors.Is(err, session.ErrSessionNotFound) {
		return "", err
	}
	if opts.allowClosed {
		if cfg != nil {
			cityName := config.EffectiveCityName(cfg, filepath.Base(cityPath))
			if _, ok, err := findNamedSessionSpecForTarget(cfg, cityName, identifier); err != nil {
				return "", err
			} else if ok {
				return "", fmt.Errorf("%w: %q", session.ErrSessionNotFound, identifier)
			}
		}
		if id, err := session.ResolveSessionIDAllowClosed(sessions, identifier); err == nil {
			return id, nil
		} else if !errors.Is(err, session.ErrSessionNotFound) {
			return "", err
		}
	}
	return "", fmt.Errorf("%w: %q", session.ErrSessionNotFound, identifier)
}

// resolveOpenQualifiedAliasBasename resolves identifier as the basename of an
// open session's qualified alias. With heal, a scanned row with an empty type
// has its type repaired; an observe-only caller passes false.
func resolveOpenQualifiedAliasBasename(store beads.Store, identifier string, heal bool) (string, error) {
	identifier = strings.TrimSpace(identifier)
	if store == nil || identifier == "" || strings.Contains(identifier, "/") {
		return "", fmt.Errorf("%w: %q", session.ErrSessionNotFound, identifier)
	}
	sessFront := sessionFrontDoor(store)
	all, err := sessFront.ListAll(session.ListAllOptions{})
	if err != nil {
		return "", fmt.Errorf("listing sessions: %w", err)
	}
	matches := make([]session.Info, 0, 1)
	for _, info := range all {
		// ListAll already filters via IsSessionBeadOrRepairable and excludes
		// closed beads; the info.Closed guard is kept defensively.
		if info.Closed {
			continue
		}
		if heal && info.Type == "" {
			sessFront.RepairTypeBestEffort(info.ID)
		}
		alias := strings.TrimSpace(info.Alias)
		if alias == "" || !strings.Contains(alias, "/") || session.TargetBasename(alias) != identifier {
			continue
		}
		matches = append(matches, info)
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("%w: %q", session.ErrSessionNotFound, identifier)
	case 1:
		return matches[0].ID, nil
	default:
		labels := make([]string, 0, len(matches))
		for _, match := range matches {
			labels = append(labels, fmt.Sprintf("%s (%s)", match.ID, strings.TrimSpace(match.Alias)))
		}
		return "", fmt.Errorf("%w: %q matches %d sessions: %s", session.ErrAmbiguous, identifier, len(matches), strings.Join(labels, ", "))
	}
}

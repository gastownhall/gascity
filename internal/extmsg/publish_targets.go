package extmsg

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
)

// PublishRoute names how HandleOutbound authorizes a publish to a target.
type PublishRoute string

const (
	// PublishRouteBinding means the conversation is bound 1:1 to the session.
	PublishRouteBinding PublishRoute = "binding"
	// PublishRouteGroup means the session is a participant of the group rooted
	// at the conversation, and the conversation has no 1:1 binding.
	PublishRouteGroup PublishRoute = "group"
)

// PublishTarget is a conversation a session may publish to, with the route
// HandleOutbound authorizes that publish through. BindingID is set on the
// binding route; GroupID, ParticipantID and Handle on the group route.
// SessionID is the session the binding or participant currently resolves to.
type PublishTarget struct {
	Conversation  ConversationRef
	Route         PublishRoute
	BindingID     string
	GroupID       string
	ParticipantID string
	Handle        string
	SessionID     string
}

// ListPublishTargets returns every conversation the session named by
// sessionSelector may publish to, one target per conversation, sorted by
// conversation. A binding or participant stored under any address of the
// selector's live session (its bead ID, session name or alias) counts, so a
// session finds the rooms it joined under a seat before it materialized.
//
// A room whose root conversation is bound 1:1 is a binding target when the
// binding is the session's own and is omitted otherwise, since HandleOutbound
// authorizes a bound conversation by its binding alone.
func (s *bindingService) ListPublishTargets(ctx context.Context, sessionSelector string) ([]PublishTarget, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	sessionSelector = strings.TrimSpace(sessionSelector)
	if sessionSelector == "" {
		return nil, fmt.Errorf("%w: session_id required", ErrInvalidInput)
	}
	identity, err := resolveSessionIdentity(s.sessions, sessionSelector)
	if err != nil {
		return nil, err
	}
	targets := make(map[string]PublishTarget)
	if err := s.collectBindingTargets(ctx, identity, targets); err != nil {
		return nil, err
	}
	if err := s.collectGroupTargets(ctx, identity, targets); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(targets))
	for key := range targets {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]PublishTarget, 0, len(keys))
	for _, key := range keys {
		out = append(out, targets[key])
	}
	return out, nil
}

// collectBindingTargets adds a binding target for every conversation whose
// active binding is held by one of the identity's addresses.
func (s *bindingService) collectBindingTargets(ctx context.Context, identity sessionIdentity, targets map[string]PublishTarget) error {
	items, err := s.listByLabels(identity, bindingSessionLabel, bindingSessionNameLabel)
	if err != nil {
		return fmt.Errorf("list bindings by session: %w", err)
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if err := checkContext(ctx); err != nil {
			return err
		}
		if !hasLabel(item, "gc:extmsg-binding") {
			continue
		}
		record, err := decodeBindingBead(item)
		if err != nil {
			return err
		}
		key := conversationLockKey(record.Conversation)
		if seen[key] {
			continue
		}
		seen[key] = true
		active, err := s.ResolveByConversation(ctx, record.Conversation)
		if err != nil {
			return err
		}
		if ownBinding(active, identity) {
			targets[key] = bindingPublishTarget(*active)
		}
	}
	return nil
}

// collectGroupTargets adds a group target for every open group the identity
// participates in under any of its addresses, unless its root conversation
// already has a target or is bound 1:1 to someone else.
func (s *bindingService) collectGroupTargets(ctx context.Context, identity sessionIdentity, targets map[string]PublishTarget) error {
	items, err := s.listByLabels(identity, groupParticipantSessionLabel, groupParticipantSessionNameLabel)
	if err != nil {
		return fmt.Errorf("list group participants by session: %w", err)
	}
	for _, item := range items {
		if err := checkContext(ctx); err != nil {
			return err
		}
		if !hasLabel(item, "gc:extmsg-participant") || item.Status == "closed" {
			continue
		}
		participant, err := decodeParticipantBead(item)
		if err != nil {
			return err
		}
		if err := overlayLiveParticipantSessionID(s.sessions, &participant); err != nil {
			return newSafeOperationError("resolve publish target participant live session", err)
		}
		if !identity.matches(participant.SessionID) {
			continue
		}
		group, ok, err := s.openGroup(participant.GroupID)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		key := conversationLockKey(group.RootConversation)
		if existing, ok := targets[key]; ok && !preferParticipant(existing, participant, identity) {
			continue
		}
		binding, err := s.ResolveByConversation(ctx, group.RootConversation)
		if err != nil {
			return err
		}
		switch {
		case binding == nil:
			targets[key] = PublishTarget{
				Conversation:  group.RootConversation,
				Route:         PublishRouteGroup,
				GroupID:       group.ID,
				ParticipantID: participant.ID,
				Handle:        participant.Handle,
				SessionID:     participant.SessionID,
			}
		case ownBinding(binding, identity):
			targets[key] = bindingPublishTarget(*binding)
		}
	}
	return nil
}

// listByLabels lists the beads labeled, under each label function, with any
// of the identity's addresses, each bead once, in first-seen order.
func (s *bindingService) listByLabels(identity sessionIdentity, labels ...func(string) string) ([]beads.Bead, error) {
	seen := make(map[string]bool)
	var out []beads.Bead
	for _, key := range identity.keys {
		for _, label := range labels {
			items, err := s.store.List(beads.ListQuery{Label: label(key)})
			if err != nil {
				return nil, err
			}
			for _, item := range items {
				if !seen[item.ID] {
					seen[item.ID] = true
					out = append(out, item)
				}
			}
		}
	}
	return out, nil
}

// openGroup returns the group with groupID when it is an open group bead.
func (s *bindingService) openGroup(groupID string) (ConversationGroupRecord, bool, error) {
	if strings.TrimSpace(groupID) == "" {
		return ConversationGroupRecord{}, false, nil
	}
	item, err := s.store.Get(groupID)
	if err != nil {
		return ConversationGroupRecord{}, false, fmt.Errorf("get group %s: %w", groupID, err)
	}
	if !hasLabel(item, "gc:extmsg-group") || item.Status == "closed" {
		return ConversationGroupRecord{}, false, nil
	}
	group, err := decodeGroupBead(item)
	if err != nil {
		return ConversationGroupRecord{}, false, err
	}
	return group, true, nil
}

// preferParticipant reports whether participant should replace the group
// target already recorded for its root: only a participant held under the
// exact selector replaces one held under another address, mirroring
// ResolveOutbound's exact-first match.
func preferParticipant(existing PublishTarget, participant ConversationGroupParticipant, identity sessionIdentity) bool {
	if existing.Route != PublishRouteGroup || existing.GroupID != participant.GroupID {
		return false
	}
	selector := identity.keys[0]
	return existing.SessionID != selector && participant.SessionID == selector
}

// ownBinding reports whether binding is an active session binding held by one
// of the identity's addresses.
func ownBinding(binding *SessionBindingRecord, identity sessionIdentity) bool {
	return binding != nil && binding.AgentName == "" && identity.matches(binding.SessionID)
}

func bindingPublishTarget(binding SessionBindingRecord) PublishTarget {
	return PublishTarget{
		Conversation: binding.Conversation,
		Route:        PublishRouteBinding,
		BindingID:    binding.ID,
		SessionID:    binding.SessionID,
	}
}

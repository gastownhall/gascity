package extmsg

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
)

// PublishRoute says which outbound path a conversation takes.
type PublishRoute string

const (
	// PublishRouteBinding is the 1:1 route: the conversation is bound to
	// the session by an active session binding.
	PublishRouteBinding PublishRoute = "binding"
	// PublishRouteGroup is the room route: the session participates in a
	// conversation group whose root conversation carries no active binding
	// owned by someone else.
	PublishRouteGroup PublishRoute = "group"
)

// PublishTarget is one conversation a session may publish to right now and
// the route that publish takes. Discovery is read-time: it re-derives
// ownership from live state (active bindings, open groups) rather than
// trusting the key a record happened to be written under.
type PublishTarget struct {
	Conversation  ConversationRef `json:"conversation" doc:"Conversation the session may publish to."`
	Route         PublishRoute    `json:"route" doc:"Outbound route: binding (1:1) or group (room participant)."`
	GroupID       string          `json:"group_id,omitempty" doc:"Group behind a group-route target."`
	ParticipantID string          `json:"participant_id,omitempty" doc:"The session's participant row in the group."`
	Handle        string          `json:"handle,omitempty" doc:"The participant's handle in the group."`
	BindingID     string          `json:"binding_id,omitempty" doc:"The active binding behind a binding-route target."`
}

// bindingClaim classifies a conversation's active binding for discovery.
type bindingClaim int

const (
	bindingClaimNone  bindingClaim = iota // no active binding
	bindingClaimOurs                      // active binding owned by the identity
	bindingClaimOther                     // active binding owned by someone else
)

// ListPublishTargets returns every conversation the session named by
// sessionSelector may publish to right now, at most one target per
// conversation, sorted by conversation key.
//
// A target appears when the session owns the conversation's active 1:1
// binding (Route binding) or participates in an open group rooted at it
// (Route group). Room conversations whose root carries an active binding
// owned by another session or by an agent are omitted — that binding is
// the room's current owner, and HandleOutbound would refuse the publish.
//
// Ownership follows the read-time session-identity rule: records written
// under any address of the session (bead ID, session_name, alias, seat)
// are discovered when the selector resolves to that live session, and
// never when it does not.
func (s *bindingService) ListPublishTargets(ctx context.Context, sessionSelector string) ([]PublishTarget, error) {
	if err := checkContext(ctx); err != nil {
		return nil, err
	}
	sessionSelector = strings.TrimSpace(sessionSelector)
	if sessionSelector == "" {
		return nil, nil
	}
	identity, err := resolveSessionIdentity(s.sessions, sessionSelector)
	if err != nil {
		return nil, err
	}
	claims, owned, err := s.publishBindingClaims(ctx, identity)
	if err != nil {
		return nil, err
	}
	groups, err := s.publishGroupTargets(ctx, identity, claims)
	if err != nil {
		return nil, err
	}
	out := make([]PublishTarget, 0, len(owned)+len(groups))
	for _, record := range owned {
		out = append(out, PublishTarget{
			Conversation: record.Conversation,
			Route:        PublishRouteBinding,
			BindingID:    record.ID,
		})
	}
	out = append(out, groups...)
	sort.Slice(out, func(i, j int) bool {
		return conversationLockKey(out[i].Conversation) < conversationLockKey(out[j].Conversation)
	})
	return out, nil
}

// publishBindingClaims scans the identity's binding candidates and returns,
// per conversation key, who owns the conversation's active binding: none,
// the identity, or someone else. Owned conversations come back with their
// active record for target assembly. Conversations the identity has no
// binding candidate for are absent from the map; the group pass resolves
// those lazily, because a room owned by someone else's binding is exactly
// what it must exclude.
func (s *bindingService) publishBindingClaims(ctx context.Context, identity sessionIdentity) (map[string]bindingClaim, map[string]SessionBindingRecord, error) {
	labels := make([]string, 0, len(identity.keys)+1)
	for _, key := range identity.keys {
		labels = append(labels, bindingSessionLabel(key))
	}
	if identity.sessionName != "" {
		labels = append(labels, bindingSessionNameLabel(identity.sessionName))
	}
	items, err := listBeadsByLabel(ctx, s.store, labels)
	if err != nil {
		return nil, nil, fmt.Errorf("list binding candidates: %w", err)
	}
	claims := make(map[string]bindingClaim, len(items))
	owned := make(map[string]SessionBindingRecord)
	for _, item := range items {
		if err := checkContext(ctx); err != nil {
			return nil, nil, err
		}
		if !hasLabel(item, "gc:extmsg-binding") {
			continue
		}
		record, err := decodeBindingBead(item)
		if err != nil {
			return nil, nil, err
		}
		key := conversationLockKey(record.Conversation)
		if _, seen := claims[key]; seen {
			continue
		}
		claim, active, err := s.classifyConversation(ctx, identity, record.Conversation)
		if err != nil {
			return nil, nil, err
		}
		claims[key] = claim
		if claim == bindingClaimOurs {
			owned[key] = *active
		}
	}
	return claims, owned, nil
}

// classifyConversation reports who owns ref's active binding under the
// identity's ownership rule, returning the active record for an owned
// conversation.
func (s *bindingService) classifyConversation(ctx context.Context, identity sessionIdentity, ref ConversationRef) (bindingClaim, *SessionBindingRecord, error) {
	active, err := resolveActiveBinding(ctx, s.locks, s.store, s.delivery, s.transcript, ref, timeNow())
	if err != nil {
		return bindingClaimNone, nil, err
	}
	switch {
	case active == nil:
		return bindingClaimNone, nil, nil
	case active.AgentName != "":
		return bindingClaimOther, nil, nil
	}
	if err := overlayLiveSession(s.sessions, active); err != nil {
		return bindingClaimNone, nil, err
	}
	if identity.matches(active.SessionID) {
		return bindingClaimOurs, active, nil
	}
	return bindingClaimOther, nil, nil
}

// publishGroupTargets scans the identity's group-participant candidates and
// returns one group-route target per conversation that carries no active
// binding at all: the identity's own binding already covers a conversation
// it owns (the binding route wins), and someone else's binding excludes it.
func (s *bindingService) publishGroupTargets(ctx context.Context, identity sessionIdentity, claims map[string]bindingClaim) ([]PublishTarget, error) {
	labels := make([]string, 0, len(identity.keys)+1)
	for _, key := range identity.keys {
		labels = append(labels, groupParticipantSessionLabel(key))
	}
	if identity.sessionName != "" {
		labels = append(labels, groupParticipantSessionNameLabel(identity.sessionName))
	}
	items, err := listBeadsByLabel(ctx, s.store, labels)
	if err != nil {
		return nil, fmt.Errorf("list group participant candidates: %w", err)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	seenConversations := make(map[string]bool, len(items))
	out := make([]PublishTarget, 0, len(items))
	for _, item := range items {
		if err := checkContext(ctx); err != nil {
			return nil, err
		}
		if !hasLabel(item, "gc:extmsg-participant") || item.Status == "closed" {
			continue
		}
		participant, err := decodeParticipantBead(item)
		if err != nil {
			return nil, err
		}
		if err := overlayLiveParticipantSessionID(s.sessions, &participant); err != nil {
			return nil, err
		}
		if !identity.matches(participant.SessionID) {
			continue
		}
		group, err := s.publishTargetGroup(participant.GroupID)
		if err != nil {
			return nil, err
		}
		if group == nil {
			continue
		}
		key := conversationLockKey(group.RootConversation)
		claim, seen := claims[key]
		if !seen {
			var err error
			claim, _, err = s.classifyConversation(ctx, identity, group.RootConversation)
			if err != nil {
				return nil, err
			}
			claims[key] = claim
		}
		if claim != bindingClaimNone {
			continue
		}
		if seenConversations[key] {
			continue
		}
		seenConversations[key] = true
		out = append(out, PublishTarget{
			Conversation:  group.RootConversation,
			Route:         PublishRouteGroup,
			GroupID:       group.ID,
			ParticipantID: participant.ID,
			Handle:        participant.Handle,
		})
	}
	return out, nil
}

// publishTargetGroup loads an open conversation group by bead ID. A missing,
// closed, or non-group bead yields nil (the participant's room is gone).
func (s *bindingService) publishTargetGroup(groupID string) (*ConversationGroupRecord, error) {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return nil, nil
	}
	item, err := s.store.Get(groupID)
	if errors.Is(err, beads.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get group %s: %w", groupID, err)
	}
	if !hasLabel(item, "gc:extmsg-group") || item.Status == "closed" {
		return nil, nil
	}
	record, err := decodeGroupBead(item)
	if err != nil {
		return nil, err
	}
	return &record, nil
}

// listBeadsByLabel lists the union of beads carrying any of labels, deduped
// by bead ID, preserving first-seen order.
func listBeadsByLabel(ctx context.Context, store beads.MailStore, labels []string) ([]beads.Bead, error) {
	seen := make(map[string]bool)
	var out []beads.Bead
	for _, label := range labels {
		if label == "" {
			continue
		}
		if err := checkContext(ctx); err != nil {
			return nil, err
		}
		items, err := store.List(beads.ListQuery{Label: label, IncludeClosed: true})
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if seen[item.ID] {
				continue
			}
			seen[item.ID] = true
			out = append(out, item)
		}
	}
	return out, nil
}

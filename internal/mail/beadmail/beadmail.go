// Package beadmail implements [mail.Provider] backed by [beads.Store].
// This is the built-in default mail backend — messages are stored as beads
// with Type="message". No subprocess needed.
//
// beadmail is the confined bead/storage-row edge for mail: the mail.Message ⇄
// message-bead translation lives only here (createMessageBead, beadToMessage).
// Callers above this package speak mail.Message and never construct a message
// bead directly — see [mail.Provider] for the domain seam.
package beadmail

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/mail"
	"github.com/gastownhall/gascity/internal/session"
)

const (
	fromSessionIDMetadataKey = mail.FromSessionIDMetadataKey
	fromDisplayMetadataKey   = mail.FromDisplayMetadataKey
	toSessionIDMetadataKey   = mail.ToSessionIDMetadataKey
	toDisplayMetadataKey     = mail.ToDisplayMetadataKey

	// messageBeadType is the bead Type every mail message carries. It is the
	// single confined spelling of the message-bead class marker.
	messageBeadType = "message"

	cachedSessionBeadRefreshInterval = 30 * time.Second
)

// Provider implements [mail.Provider] using [beads.Store] as the backend.
//
// store persists message beads (messaging class); sessions serves the
// session-bead reads/writes mail uses for addressing and identity resolution
// (session class). They are the same work store at the single-store bd backend
// and diverge only once [beads.classes.sessions] relocates the session backend.
type Provider struct {
	store        beads.MailStore
	sessions     session.AddressDirectory
	sessionCache *sessionInfoCache
	// sender is the calling session, already resolved by the command; see
	// PinSender.
	sender *session.Info
	// onConsumed, when set, is told each message a read, mark-read or
	// archive consumed; see OnConsumed.
	onConsumed func(id string)
}

type sessionInfoCache struct {
	mu              sync.Mutex
	list            []session.Info
	fetchedAt       time.Time
	refreshInterval time.Duration
	now             func() time.Time
	fetched         bool
}

// NewWithSessionDirectory creates a provider with message persistence on
// msgStore and typed session address/liveness reads from sessions.
//
// The default provider is stateless so long-lived shared users such as the API
// always see fresh session topology.
func NewWithSessionDirectory(msgStore beads.MailStore, sessions session.AddressDirectory) *Provider {
	return &Provider{store: msgStore, sessions: sessions}
}

// NewWithStores returns a stateless beadmail provider whose message beads
// persist in msgStore (messaging class) and whose session reads for mail
// addressing and identity resolution use sessionStore (session class). Each is
// the city's handle for its class, so once a class relocates its reads follow
// it. It is the store form of [NewWithSessionDirectory].
func NewWithStores(msgStore beads.MailStore, sessionStore beads.SessionStore) *Provider {
	return NewWithSessionDirectory(msgStore, session.NewStore(sessionStore))
}

// NewCachedWithSessionDirectory returns a beadmail provider with message
// persistence on msgStore, session addressing on sessions, and a
// provider-local session enumeration cache. Command-scoped callers use this to
// avoid repeated session scans during one command. Long-lived API providers use
// it to keep steady-state mail reads cheap; they refresh session topology after
// a bounded interval so new and closed sessions are observed without controller
// restart.
func NewCachedWithSessionDirectory(msgStore beads.MailStore, sessions session.AddressDirectory) *Provider {
	return &Provider{store: msgStore, sessions: sessions, sessionCache: &sessionInfoCache{refreshInterval: cachedSessionBeadRefreshInterval}}
}

// NewCachedWithStores is the store form of [NewCachedWithSessionDirectory]:
// message persistence on msgStore, session addressing on sessionStore, with
// the provider-local session enumeration cache reading through the typed
// directory over sessionStore.
func NewCachedWithStores(msgStore beads.MailStore, sessionStore beads.SessionStore) *Provider {
	return NewCachedWithSessionDirectory(msgStore, session.NewStore(sessionStore))
}

// cachedSessionBeads returns the full set of session beads (open + closed).
// Cached providers reuse a single enumeration; stateless providers fetch
// fresh results on every call.
func (p *Provider) cachedSessionBeads() ([]session.Info, error) {
	if p.sessions == nil {
		return nil, nil
	}
	if p.sessionCache == nil {
		return p.sessions.ListAddresses(true)
	}
	return p.sessionCache.get(p.sessions)
}

func (c *sessionInfoCache) get(directory session.AddressDirectory) ([]session.Info, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.currentTime()
	if c.fetched && c.isFresh(now) {
		return c.list, nil
	}
	list, err := directory.ListAddresses(true)
	if err != nil {
		return nil, err
	}
	c.list = list
	c.fetchedAt = now
	c.fetched = true
	return list, nil
}

func (c *sessionInfoCache) currentTime() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *sessionInfoCache) isFresh(now time.Time) bool {
	return c.refreshInterval > 0 && now.Sub(c.fetchedAt) < c.refreshInterval
}

// Send creates a message bead with subject in Title and body in Description.
// Returns an error if to is empty: blank recipients produce messages that never
// appear in any inbox but still inflate global counts.
func (p *Provider) Send(from, to, subject, body string) (mail.Message, error) {
	if to == "" {
		return mail.Message{}, fmt.Errorf("beadmail send: recipient is required")
	}
	return p.sendWithExtraMetadata(from, to, subject, body, nil)
}

// sendWithExtraMetadata is the shared body of Send and SendDeduped: resolve
// the sender route, derive title and thread label, merge extra metadata (the
// dedup key), and create the message bead.
func (p *Provider) sendWithExtraMetadata(from, to, subject, body string, extra map[string]string) (mail.Message, error) {
	from, metadata, err := p.resolveSenderRoute(from)
	if err != nil {
		return mail.Message{}, fmt.Errorf("beadmail send: %w", err)
	}
	if len(extra) > 0 {
		if metadata == nil {
			metadata = make(map[string]string, len(extra))
		}
		for k, v := range extra {
			metadata[k] = v
		}
	}
	threadID := generateThreadID()
	labels := []string{"thread:" + threadID}

	title := subject
	if title == "" && body != "" {
		title = strings.SplitN(body, "\n", 2)[0]
		if len(title) > 80 {
			title = title[:77] + "..."
		}
	}

	b, err := p.createMessageBead(title, body, from, to, labels, metadata)
	if err != nil {
		return mail.Message{}, fmt.Errorf("beadmail send: %w", err)
	}
	return beadToMessage(b), nil
}

// SendDeduped implements the optional [mail.DedupSender] capability: it
// creates the message unless a live (un-archived) message carrying the same
// dedup key, addressed to the same mailbox, already exists. "Same mailbox" is
// the inbox's own question, so the probe compares against every route that
// resolves to the recipient rather than the literal string it was given: an
// alias and the session id behind it are one mailbox to [Provider.Inbox], and a
// stream that addresses it both ways must not get two live copies. The probe is
// one metadata-keyed list; a probe error fails the send rather than risking a
// silent duplicate. A route resolution that degrades (an ambiguous or
// unresolvable address) falls back to the literal recipient, exactly as
// [Provider.Inbox] does, so the probe keeps answering the inbox's question: the
// effect is a narrower match, which sends rather than suppresses, and a
// duplicate notification beats a dropped one. The probe reads only open
// messages, and archiving closes one, so an archived notification no longer
// matches: the dedup horizon is the previous message's live lifetime by design
// (see [mail.DedupSender]).
func (p *Provider) SendDeduped(from, to, subject, body, key string) (mail.Message, bool, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return mail.Message{}, false, fmt.Errorf("beadmail send: dedup key is required")
	}
	if to == "" {
		return mail.Message{}, false, fmt.Errorf("beadmail send: recipient is required")
	}
	existing, suppressed, err := p.findLiveDuplicate(to, key, false)
	if err != nil {
		return mail.Message{}, false, fmt.Errorf("beadmail send: dedup probe for key %q: %w", key, err)
	}
	if suppressed {
		return existing, true, nil
	}
	msg, err := p.sendWithExtraMetadata(from, to, subject, body, map[string]string{mail.DedupKeyMetadataKey: key})
	if err != nil {
		return mail.Message{}, false, err
	}
	return msg, false, nil
}

func (p *Provider) findLiveDuplicate(to, key string, pendingHandoffOnly bool) (mail.Message, bool, error) {
	existing, err := p.store.List(beads.ListQuery{
		Type:     messageBeadType,
		Status:   "open",
		Metadata: map[string]string{mail.DedupKeyMetadataKey: key},
		TierMode: beads.TierBoth,
		Live:     true,
	})
	if err != nil {
		return mail.Message{}, false, err
	}
	if len(existing) == 0 {
		return mail.Message{}, false, nil
	}
	routes := p.recipientRoutes(to)
	for _, b := range existing {
		if pendingHandoffOnly && !isUnreadInjectedAutoHandoff(b) {
			continue
		}
		if matchesRecipientRoute(routes, b.Assignee) {
			return beadToMessage(b), true, nil
		}
	}
	return mail.Message{}, false, nil
}

// SendHandoff creates a handoff message from a [mail.HandoffIntent]. It speaks
// mail.Message at the boundary while confining the type=message bead, the
// stable thread label, and the handoff-specific extra labels to this
// implementation. Sender-route metadata is resolved exactly as [Provider.Send]
// does, so handoff mail replies route correctly. When intent.DedupKey is
// non-empty the send is suppressed, returning the existing message with
// suppressed=true, only while an unread archive-after-inject auto-handoff for
// the same recipient and key is pending; a handoff that was read but left open
// does not suppress.
func (p *Provider) SendHandoff(intent mail.HandoffIntent) (mail.Message, bool, error) {
	if intent.To == "" {
		return mail.Message{}, false, fmt.Errorf("beadmail handoff: recipient is required")
	}
	from, metadata, err := p.resolveSenderRoute(intent.From)
	if err != nil {
		return mail.Message{}, false, fmt.Errorf("beadmail handoff: %w", err)
	}
	to := p.handoffRecipient(intent, from, metadata[fromSessionIDMetadataKey])
	dedupKey := strings.TrimSpace(intent.DedupKey)
	if dedupKey != "" {
		existing, suppressed, err := p.findLiveDuplicate(to, dedupKey, true)
		if err != nil {
			return mail.Message{}, false, fmt.Errorf("beadmail handoff: dedup probe for key %q: %w", dedupKey, err)
		}
		if suppressed {
			return existing, true, nil
		}
		withDedup := make(map[string]string, len(metadata)+1)
		for key, value := range metadata {
			withDedup[key] = value
		}
		withDedup[mail.DedupKeyMetadataKey] = dedupKey
		metadata = withDedup
	}
	labels := make([]string, 0, 1+len(intent.ExtraLabels))
	labels = append(labels, "thread:"+intent.ThreadID)
	labels = append(labels, intent.ExtraLabels...)

	b, err := p.createMessageBead(intent.Subject, intent.Body, from, to, labels, metadata)
	if err != nil {
		return mail.Message{}, false, fmt.Errorf("beadmail handoff: %w", err)
	}
	return beadToMessage(b), false, nil
}

// handoffRecipient is the address a handoff is stored under and deduplicated
// against. A self-handoff (gc handoff, and the gc handoff --auto that
// PreCompact fires) names one session on both sides, but resolveSenderRoute can
// re-render that address -- an aliasless pool member addresses itself by its
// raw session ID and resolves to its session_name. Carrying the resolved sender
// form to the recipient keeps the stored row naming one session once, so no
// consumer comparing sender against recipient reads a self-addressed marker as
// agent-to-agent mail (ga-28neu4).
//
// The recipient is normalized only when the resolved display address uniquely
// names the sender's live session. A display address that is ambiguous,
// unresolvable, or resolves to a different session (an alias colliding with
// another session's session_name) would widen delivery to that other mailbox,
// so the caller's recipient -- typically the unique session ID -- is kept.
//
// A recipient that already is the resolved display address has nothing to
// normalize, so the uniqueness probe (three store reads) is skipped: the
// answer is the caller's recipient either way.
func (p *Provider) handoffRecipient(intent mail.HandoffIntent, resolvedFrom, senderSessionID string) string {
	to := strings.TrimSpace(intent.To)
	if resolvedFrom == "" || to != strings.TrimSpace(intent.From) {
		return intent.To
	}
	if to == resolvedFrom {
		return resolvedFrom
	}
	if !p.addressNamesSession(resolvedFrom, senderSessionID) {
		return intent.To
	}
	return resolvedFrom
}

// addressNamesSession reports whether address resolves, as a mailbox address,
// to exactly the live session sessionID.
func (p *Provider) addressNamesSession(address, sessionID string) bool {
	if sessionID == "" || p.sessions == nil {
		return false
	}
	info, err := p.sessions.ResolveMailboxAddress(address, false)
	return err == nil && info.ID == sessionID
}

// createMessageBead is the single confined edge where a mail message becomes a
// type=message bead. Every mail-creating method (Send, SendHandoff, Reply)
// funnels its already-resolved fields through here so the bead shape stays in
// one place.
func (p *Provider) createMessageBead(title, body, from, to string, labels []string, metadata map[string]string) (beads.Bead, error) {
	return p.store.Create(beads.Bead{
		Title:       title,
		Description: body,
		Type:        messageBeadType,
		Assignee:    to,
		From:        from,
		Labels:      labels,
		Metadata:    metadata,
		Ephemeral:   true,
	})
}

// PinSender records the calling session, which the command has already
// resolved from its own bead. A send whose sender names that session — by bead
// id always, and by current alias or session name while the session is open —
// takes its sender route from it rather than resolving the address again.
//
// The pin is the proven sender, so it wins where resolving would not agree: a
// sender address that another live session also claims (its session name equal
// to the pinned session's alias, say) records the pinned session, where
// [session.AddressDirectory.ResolveAddress] could pick the other one. Any other
// sender — a historical alias included — still resolves.
func (p *Provider) PinSender(info session.Info) {
	pinned := info
	p.sender = &pinned
}

// OnConsumed registers fn to be told the id of each message a call consumed:
// a successful Read, MarkRead, Archive (Delete, ArchiveMany and DeleteMany
// included), ArchiveMatching, or archive of an injected auto-handoff
// (ArchiveInjectedAutoHandoffs, ArchiveInjectedAutoHandoffsFromInbox). An
// Archive of a message already archived or already gone
// (mail.ErrAlreadyArchived) reports it again, as a repeated Read does, and so
// does an Archive, ArchiveMatching or auto-handoff archive that loses the
// message to a removal between its read and its close. fn
// runs after the write, on the caller's goroutine, and cannot fail the call.
// Register it before the provider is shared; a later call replaces it.
func (p *Provider) OnConsumed(fn func(id string)) {
	p.onConsumed = fn
}

// consumed reports id to the OnConsumed hook, if any.
func (p *Provider) consumed(id string) {
	if p.onConsumed != nil {
		p.onConsumed(id)
	}
}

// pinnedSenderFor returns the pinned sender when from names it.
func (p *Provider) pinnedSenderFor(from string) (session.Info, bool) {
	if p.sender == nil || from == "" {
		return session.Info{}, false
	}
	info := *p.sender
	if from == strings.TrimSpace(info.ID) {
		return info, true
	}
	if info.Closed {
		return session.Info{}, false
	}
	if from == strings.TrimSpace(info.Alias) || from == strings.TrimSpace(info.SessionNameMetadata) {
		return info, true
	}
	return session.Info{}, false
}

func (p *Provider) resolveSenderRoute(from string) (string, map[string]string, error) {
	from = strings.TrimSpace(from)
	if from == "" || from == "human" || p.sessions == nil {
		return from, nil, nil
	}
	if info, ok := p.pinnedSenderFor(from); ok {
		return senderRouteFromInfo(info, from)
	}
	info, err := p.sessions.ResolveAddress(from, false)
	if err != nil {
		if errors.Is(err, session.ErrSessionNotFound) || errors.Is(err, session.ErrAmbiguous) {
			return from, nil, nil
		}
		return "", nil, fmt.Errorf("resolving sender %q: %w", from, err)
	}
	return senderRouteFromInfo(info, from)
}

// senderRouteFromInfo is the sender route of a resolved sending session.
func senderRouteFromInfo(info session.Info, from string) (string, map[string]string, error) {
	display := senderDisplayAddress(info, from)
	metadata := map[string]string{fromSessionIDMetadataKey: info.ID}
	if display != "" {
		metadata[fromDisplayMetadataKey] = display
	}
	return display, metadata, nil
}

func senderDisplayAddress(info session.Info, fallback string) string {
	if alias := strings.TrimSpace(info.Alias); alias != "" {
		return alias
	}
	fallback = strings.TrimSpace(fallback)
	if fallback != "" && fallback != info.ID {
		return fallback
	}
	if name := strings.TrimSpace(info.SessionNameMetadata); name != "" {
		return name
	}
	if info.ID != "" {
		return info.ID
	}
	return fallback
}

// Inbox returns all unread messages for the recipient.
func (p *Provider) Inbox(recipient string) ([]mail.Message, error) {
	return p.filterMessages(recipient, false)
}

// InboxRecipients returns all unread messages matching any recipient route in
// one message-bead scan.
func (p *Provider) InboxRecipients(recipients []string) ([]mail.Message, error) {
	return p.filterMessagesForRecipients(recipients, false)
}

// getMessageBead loads the bead at id and enforces the message-type boundary
// and removed-message visibility that every ID-addressed mail operation
// (Get, Read, MarkRead, MarkUnread, Reply) must honor identically. Factored
// out so that boundary can't drift between callers the way it did before:
// Get checked b.Type != messageBeadType but Read/MarkRead/MarkUnread did not,
// letting a task/session/other bead be loaded and mutated as mail.
func (p *Provider) getMessageBead(operation, id string) (beads.Bead, error) {
	b, err := p.store.Get(id)
	if err != nil {
		return beads.Bead{}, beadmailError(operation, err)
	}
	if b.Type != messageBeadType {
		return beads.Bead{}, fmt.Errorf("beadmail %s: bead %s is type %q, not message", operation, id, b.Type)
	}
	if isRemovedMessageBead(b) {
		return beads.Bead{}, beadmailError(operation, beads.ErrNotFound)
	}
	return b, nil
}

// Get retrieves a message by ID without marking it read.
// Returns an error if the bead is not a message type.
func (p *Provider) Get(id string) (mail.Message, error) {
	b, err := p.getMessageBead("get", id)
	if err != nil {
		return mail.Message{}, err
	}
	return beadToMessage(b), nil
}

// Read retrieves a message by ID and marks it as read (adds "read" label).
// The message remains in the store (not closed).
func (p *Provider) Read(id string) (mail.Message, error) {
	b, err := p.getMessageBead("read", id)
	if err != nil {
		return mail.Message{}, err
	}
	if !hasLabel(b.Labels, "read") {
		if err := p.store.Update(id, beads.UpdateOpts{
			Labels:   []string{"read"},
			Metadata: map[string]string{"mail.read": "true"},
		}); err != nil {
			return mail.Message{}, fmt.Errorf("beadmail read: marking as read: %w", err)
		}
	}
	p.consumed(id)
	msg := beadToMessage(b)
	msg.Read = true
	return msg, nil
}

// MarkRead marks a message as read (adds "read" label).
func (p *Provider) MarkRead(id string) error {
	if _, err := p.getMessageBead("mark-read", id); err != nil {
		return err
	}
	if err := p.store.Update(id, beads.UpdateOpts{
		Labels:   []string{"read"},
		Metadata: map[string]string{"mail.read": "true"},
	}); err != nil {
		return err
	}
	p.consumed(id)
	return nil
}

// MarkUnread marks a message as unread (removes "read" label).
func (p *Provider) MarkUnread(id string) error {
	if _, err := p.getMessageBead("mark-unread", id); err != nil {
		return err
	}
	return p.store.Update(id, beads.UpdateOpts{
		RemoveLabels: []string{"read"},
		Metadata:     map[string]string{"mail.read": "false"},
	})
}

// ArchiveFilter selects open message beads for bounded archive cleanup.
type ArchiveFilter struct {
	Recipients      []string
	From            string
	SubjectPrefix   string
	SubjectContains string
	EmptyBody       bool
	IncludeRead     bool
	CaseInsensitive bool
	Limit           int
}

// Archive closes a message bead, retaining its body for later retrieval via
// gc mail peek or bd show. A closed message no longer appears in inbox views
// (all listing paths filter Status != "open"). Archiving an already-closed
// message is idempotent and returns ErrAlreadyArchived without mutating it.
func (p *Provider) Archive(id string) error {
	// The cached Get can answer ErrNotFound from a stale tombstone for a bead
	// that is still open in the backing store; read live so archive repairs it.
	b, err := beads.LiveFor(p.store).Get(id)
	if err != nil {
		if errors.Is(err, beads.ErrNotFound) {
			// Gone already (purged after an earlier archive, say): consumed
			// all the same, so a hook whose work failed after that archive
			// gets another chance.
			p.consumed(id)
			return mail.ErrAlreadyArchived
		}
		return fmt.Errorf("beadmail archive: %w", err)
	}
	if b.Type != messageBeadType {
		return fmt.Errorf("beadmail archive: bead %s is not a message", id)
	}
	if b.Status == "closed" {
		// Consumed already, and again: a hook whose work failed after the
		// first archive gets another chance, as a repeated Read gives it.
		p.consumed(id)
		return mail.ErrAlreadyArchived
	}
	if err := p.closeArchived(id, hasLabel(b.Labels, "read")); err != nil {
		if errors.Is(err, beads.ErrNotFound) {
			// Removed under the archive: consumed all the same.
			p.consumed(id)
			return mail.ErrAlreadyArchived
		}
		return fmt.Errorf("beadmail archive: %w", err)
	}
	p.consumed(id)
	return nil
}

// closeArchived marks an unread message read, then closes it. Archive means
// "dismissed", and a dismissed message left unread was lost twice over: it
// kept reading as unread in any history view, and the read-gated retention
// sweep and mail arm (SweepReadMessagesBefore / PurgeReadMessageWisps) never
// select an unread message, so it lingered unreclaimed. Marking read first is the
// same order ArchiveInjectedAutoHandoffs already uses. alreadyRead skips the
// write when the caller has seen the read label.
func (p *Provider) closeArchived(id string, alreadyRead bool) error {
	if !alreadyRead {
		if err := p.store.Update(id, beads.UpdateOpts{
			Labels:   []string{"read"},
			Metadata: map[string]string{mail.ReadMetadataKey: "true"},
		}); err != nil {
			return err
		}
	}
	return p.store.Close(id)
}

// ArchiveCandidates returns open messages that match filter without archiving
// them.
func (p *Provider) ArchiveCandidates(filter ArchiveFilter) ([]mail.Message, error) {
	routes := p.recipientRoutesForAll(filter.Recipients)
	candidates, err := p.messageCandidatesForRoutes(routes)
	if err != nil {
		return nil, fmt.Errorf("beadmail archive matching: %w", err)
	}
	matches := make([]mail.Message, 0, len(candidates))
	for _, b := range candidates {
		if b.Status != "open" {
			continue
		}
		if len(routes) > 0 && !matchesRecipientRoute(routes, b.Assignee) {
			continue
		}
		msg := beadToMessage(b)
		if !filter.IncludeRead && msg.Read {
			continue
		}
		if !archiveExactMatches(msg.From, filter.From, filter.CaseInsensitive) {
			continue
		}
		if !archivePrefixMatches(msg.Subject, filter.SubjectPrefix, filter.CaseInsensitive) {
			continue
		}
		if !archiveContainsMatches(msg.Subject, filter.SubjectContains, filter.CaseInsensitive) {
			continue
		}
		if filter.EmptyBody && strings.TrimSpace(msg.Body) != "" {
			continue
		}
		matches = append(matches, msg)
		if filter.Limit > 0 && len(matches) >= filter.Limit {
			break
		}
	}
	return matches, nil
}

// ArchiveMatching archives open messages selected by filter without per-message
// lookups after the candidate list has already verified them. Matched beads are
// closed rather than deleted, so their bodies stay readable.
func (p *Provider) ArchiveMatching(filter ArchiveFilter) ([]mail.Message, []mail.ArchiveResult, error) {
	candidates, err := p.ArchiveCandidates(filter)
	if err != nil {
		return nil, nil, err
	}
	results := make([]mail.ArchiveResult, len(candidates))
	ids := make([]string, len(candidates))
	for i, msg := range candidates {
		ids[i] = msg.ID
		results[i] = mail.ArchiveResult{ID: msg.ID}
	}
	if len(ids) == 0 {
		return candidates, results, nil
	}
	for i, id := range ids {
		if err := p.closeArchived(id, candidates[i].Read); err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				results[i].Err = mail.ErrAlreadyArchived
				p.consumed(id)
				continue
			}
			results[i].Err = fmt.Errorf("beadmail archive: %w", err)
			continue
		}
		p.consumed(id)
	}
	return candidates, results, nil
}

// ArchiveInjectedAutoHandoffs retires auto-handoff messages after they have been
// injected into a provider hook. Ordinary user mail is left untouched.
//
// It MARKS-READ + CLOSES each handoff (retain-addressable) rather than hard
// store.Delete. The former Delete permanently lost an injected-but-unconsumed
// handoff (dip-6ov51a): "injected" only means gc-prime's stdout write returned
// nil — it says nothing about whether the recycled agent consumed the GO the
// handoff carries before a crash/race/re-cycle. Marking read stops re-injection
// (CheckAutoHandoffs fetches only unread); closing with RetentionSweepCloseReason
// keeps the bead addressable (isRemovedMessageBead treats it as system-aged, not
// user-removed) so an unconsumed handoff stays recoverable, and a purge reclaims
// it later (the opt-in wisp GC mail arm PurgeReadMessageWisps when enabled, or the
// reaper's closed-wisp purge) — one unified retention path, no special-case
// delete, no permanent data loss.
func (p *Provider) ArchiveInjectedAutoHandoffs(ids []string) error {
	var (
		errs     []error
		handoffs []string
	)
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		b, err := p.store.Get(id)
		if err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				continue
			}
			errs = append(errs, fmt.Errorf("loading %s: %w", id, err))
			continue
		}
		if !isInjectedAutoHandoff(b) {
			continue
		}
		handoffs = append(handoffs, id)
	}
	errs = append(errs, p.archiveInjectedAutoHandoffs(handoffs, nil))
	return errors.Join(errs...)
}

// isInjectedAutoHandoff reports whether b is auto-handoff mail that opted into
// being archived once injected.
func isInjectedAutoHandoff(b beads.Bead) bool {
	return b.Type == messageBeadType &&
		hasLabel(b.Labels, mail.AutoHandoffLabel) &&
		hasLabel(b.Labels, mail.ArchiveAfterInjectLabel)
}

func isUnreadInjectedAutoHandoff(b beads.Bead) bool {
	return !hasLabel(b.Labels, "read") && isInjectedAutoHandoff(b)
}

// archiveInjectedAutoHandoffs marks each injected handoff read and closes it,
// retain-addressable, mirroring SweepReadMessagesBefore: mail.read (so a later
// SessionStart does not re-inject it, a read-back reports it read, and the
// read-gated mail arm can reclaim it), the retention close_reason (so
// isRemovedMessageBead keeps the closed handoff addressable — recoverable —
// until a purge reclaims it) and the "read" label. Never a hard
// delete.
//
// It writes in two phases. First every handoff is closed, each by one
// close-with-metadata write ([beads.Store.CloseAll] of its id) carrying
// mail.read and the close_reason. Then each is given the "read" label, which
// is what hides OPEN mail from a label-based inbox read, while mayLabel (nil:
// always) allows it. Stopped before a handoff's close, it is open and unread:
// the next hook delivers it again. A store that applies the metadata and the
// close as two operations underneath can stop between them, leaving the
// handoff open with mail.read=true but no label: a label-based inbox read
// delivers it again, a read-back reports it read, and once past retention
// PurgeReadMessageWisps may delete it. Stopped after the close — or with
// mayLabel refusing — it is closed and read through mail.read, missing the
// label for good: a closed handoff never returns to an inbox, so nothing
// archives it again. That costs nothing a reader sees, which is why a hook
// near its deadline skips the label rather than risk its output.
func (p *Provider) archiveInjectedAutoHandoffs(ids []string, mayLabel func() bool) error {
	var (
		errs   []error
		closed []string
	)
	for _, id := range ids {
		if _, err := p.store.CloseAll([]string{id}, map[string]string{
			mail.ReadMetadataKey: "true",
			"close_reason":       RetentionSweepCloseReason,
		}); err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				// Removed under the archive: consumed all the same, as
				// Archive reports it.
				p.consumed(id)
			} else {
				errs = append(errs, fmt.Errorf("archiving %s: %w", id, err))
			}
			continue
		}
		closed = append(closed, id)
		p.consumed(id)
	}
	for _, id := range closed {
		if mayLabel != nil && !mayLabel() {
			break
		}
		if err := p.store.Update(id, beads.UpdateOpts{Labels: []string{"read"}}); err != nil && !errors.Is(err, beads.ErrNotFound) {
			errs = append(errs, fmt.Errorf("labeling archived %s read: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

func archiveExactMatches(value, exact string, insensitive bool) bool {
	exact = strings.TrimSpace(exact)
	if exact == "" {
		return true
	}
	if insensitive {
		value = strings.ToLower(value)
		exact = strings.ToLower(exact)
	}
	return value == exact
}

func archivePrefixMatches(value, prefix string, insensitive bool) bool {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return true
	}
	if insensitive {
		value = strings.ToLower(value)
		prefix = strings.ToLower(prefix)
	}
	return strings.HasPrefix(value, prefix)
}

func archiveContainsMatches(value, partial string, insensitive bool) bool {
	partial = strings.TrimSpace(partial)
	if partial == "" {
		return true
	}
	if insensitive {
		value = strings.ToLower(value)
		partial = strings.ToLower(partial)
	}
	return strings.Contains(value, partial)
}

// Delete is an alias for Archive.
func (p *Provider) Delete(id string) error {
	return p.Archive(id)
}

// ArchiveMany archives a batch of messages by closing each bead eagerly,
// preserving per-id error reporting that matches [Provider.Archive].
func (p *Provider) ArchiveMany(ids []string) ([]mail.ArchiveResult, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	results := make([]mail.ArchiveResult, len(ids))
	for i, id := range ids {
		results[i] = mail.ArchiveResult{ID: id, Err: p.Archive(id)}
	}
	return results, nil
}

// DeleteMany deletes a batch of messages with the same storage semantics as
// [Provider.ArchiveMany].
func (p *Provider) DeleteMany(ids []string) ([]mail.ArchiveResult, error) {
	return p.ArchiveMany(ids)
}

// All returns all open messages (read and unread) for the recipient.
func (p *Provider) All(recipient string) ([]mail.Message, error) {
	return p.filterMessages(recipient, true)
}

// Check returns unread messages for the recipient without marking them read.
func (p *Provider) Check(recipient string) ([]mail.Message, error) {
	return p.filterMessages(recipient, false)
}

// CheckAutoHandoffs returns unread continuation mail carrying both labels that
// opt it into automatic SessionStart delivery. It deliberately excludes normal
// mail so a recycle does not duplicate the UserPromptSubmit inbox injection.
func (p *Provider) CheckAutoHandoffs(recipients []string) ([]mail.Message, error) {
	routes := p.recipientRoutesForAll(recipients)
	candidates, err := p.messageCandidatesForRoutes(routes)
	if err != nil {
		return nil, fmt.Errorf("beadmail: listing auto-handoff messages: %w", err)
	}
	var messages []mail.Message
	for _, b := range candidates {
		if b.Status != "open" ||
			(len(routes) > 0 && !matchesRecipientRoute(routes, b.Assignee)) ||
			hasLabel(b.Labels, "read") ||
			!hasLabel(b.Labels, mail.AutoHandoffLabel) ||
			!hasLabel(b.Labels, mail.ArchiveAfterInjectLabel) {
			continue
		}
		messages = append(messages, beadToMessage(b))
	}
	sort.Slice(messages, func(i, j int) bool {
		if messages[i].CreatedAt.Equal(messages[j].CreatedAt) {
			return messages[i].ID < messages[j].ID
		}
		return messages[i].CreatedAt.Before(messages[j].CreatedAt)
	})
	return messages, nil
}

// Reply creates a reply to an existing message. Inherits ThreadID from the
// original, sets ReplyTo to the original's ID. Reply is addressed to the
// original sender, except when the replier IS that sender: then the other
// party on the thread is the original's recipient, and the reply goes there.
// A reply is never addressed to its own sender.
func (p *Provider) Reply(id, from, subject, body string) (mail.Message, error) {
	original, err := p.getMessageBead("reply", id)
	if err != nil {
		return mail.Message{}, err
	}
	from, metadata, err := p.resolveSenderRoute(from)
	if err != nil {
		return mail.Message{}, fmt.Errorf("beadmail reply: %w", err)
	}
	if metadata == nil {
		metadata = make(map[string]string)
	}
	to, toSessionID, toDisplay, err := replyRecipient(original, id, from, metadata[fromSessionIDMetadataKey])
	if err != nil {
		return mail.Message{}, err
	}
	if toSessionID != "" {
		metadata[toSessionIDMetadataKey] = toSessionID
	}
	if toDisplay != "" {
		metadata[toDisplayMetadataKey] = toDisplay
	}

	threadID := extractLabel(original.Labels, "thread:")
	if threadID == "" {
		threadID = generateThreadID()
	}

	labels := []string{"thread:" + threadID, "reply-to:" + id}

	b, err := p.store.Create(beads.Bead{
		Title:       deriveReplyTitle(subject, original.Title, body),
		Description: body,
		Type:        messageBeadType,
		Assignee:    to, // the other party on the thread
		From:        from,
		Labels:      labels,
		Metadata:    metadata,
		Ephemeral:   true,
	})
	if err != nil {
		return mail.Message{}, fmt.Errorf("beadmail reply: %w", err)
	}
	return beadToMessage(b), nil
}

// replyRecipient picks the other party on the thread for a reply from from
// (whose resolved session ID is replierSessionID) to original. It is the
// original's sender unless the replier is that sender, in which case it is the
// original's recipient. It errors rather than address a reply to its own sender.
func replyRecipient(original beads.Bead, id, from, replierSessionID string) (to, toSessionID, toDisplay string, err error) {
	parentSessionID := strings.TrimSpace(original.Metadata[fromSessionIDMetadataKey])
	parentFrom := strings.TrimSpace(original.From)
	parentDisplay := strings.TrimSpace(original.Metadata[fromDisplayMetadataKey])
	if parentDisplay == "" {
		parentDisplay = parentFrom
	}

	// Send stamps only the sender's identity, so the original's recipient is
	// known only as its Assignee (plus any to_* metadata a reply carries). The
	// replier owns the parent when both carry the same session ID, or, when
	// either side lacks a session identity, the same address.
	replyingToOwnMessage := (replierSessionID != "" && parentSessionID != "" && replierSessionID == parentSessionID) ||
		((replierSessionID == "" || parentSessionID == "") && from != "" && from == parentDisplay)

	if replyingToOwnMessage {
		to = strings.TrimSpace(original.Assignee)
		toSessionID = strings.TrimSpace(original.Metadata[toSessionIDMetadataKey])
		toDisplay = strings.TrimSpace(original.Metadata[toDisplayMetadataKey])
		if toDisplay == "" {
			toDisplay = to
		}
		if to == "" {
			return "", "", "", fmt.Errorf("beadmail reply: original message %s has no other party to reply to", id)
		}
	} else {
		toSessionID = parentSessionID
		to = toSessionID
		if to == "" {
			to = parentFrom
		}
		toDisplay = parentDisplay
		if to == "" {
			return "", "", "", fmt.Errorf("beadmail reply: original message %s has no sender to reply to", id)
		}
	}
	if (replierSessionID != "" && (toSessionID == replierSessionID || to == replierSessionID)) || (from != "" && (to == from || toDisplay == from)) {
		return "", "", "", fmt.Errorf("beadmail reply: reply to %s would address its own sender %q", id, from)
	}
	return to, toSessionID, toDisplay, nil
}

// beadmailError wraps a store error for the given mail operation, deliberately
// replacing beads.ErrNotFound with mail.ErrNotFound at this bead↔mail boundary
// so a beadmail not-found does not leak beads.ErrNotFound to mail-layer callers.
// This confinement is intentional and differs from the exec seam, which chains
// both errors; callers above beadmail must key on mail.ErrNotFound.
func beadmailError(operation string, err error) error {
	if errors.Is(err, beads.ErrNotFound) {
		err = mail.ErrNotFound
	}
	return fmt.Errorf("beadmail %s: %w", operation, err)
}

// isRemovedMessageBead reports whether b is a message bead that direct-ID
// operations must treat as removed. The eager-delete archive path removes a
// message bead from the store outright, but a store upgraded from a release
// that archived by closing (rather than deleting) can still hold closed
// Type=="message" beads. Those legacy user-removed beads must not stay readable
// or mutable through Get/Read/MarkRead/MarkUnread/Reply/Thread — the same "open
// only" visibility the list views (Inbox/Check/All/Count) already enforce — even
// though Archive can still delete one when it is called explicitly.
//
// Retention-swept read mail is NOT user-removed and must be excluded here. The
// always-on nudge-mail watchdog closes read mail past its TTL (stamping
// [RetentionSweepCloseReason]); the sweep never deletes it, and a purge
// (the opt-in wisp GC mail arm PurgeReadMessageWisps, or the reaper's
// closed-wisp purge) may delete it later. Until then the message is only
// system-aged. Gating on bare
// Status!="open" turned every retention-swept read message into a not-found the
// moment the sweep ran — an always-on regression for any caller that holds a
// message ID and re-reads or replies to it after the TTL (a long-latency human
// approval reply, a persisted molecule handle). Excluding the retention reason
// preserves that pre-sweep addressability while still hiding genuinely
// user-removed beads.
func isRemovedMessageBead(b beads.Bead) bool {
	if b.Type != messageBeadType || b.Status == "open" {
		return false
	}
	// Retention-swept mail is system-aged, not user-removed. A swept bead,
	// read or unread, stays closed and addressable by ID until a purge
	// deletes it: the reaper's closed-wisp purge (bd 1.3.1 or newer) reclaims
	// either class, the opt-in wisp GC mail arm (PurgeReadMessageWisps) only
	// read mail. On an older bd, unread-swept mail is retained indefinitely.
	// Both reasons are system-aged, so neither is hidden here.
	reason := b.Metadata["close_reason"]
	return reason != RetentionSweepCloseReason && reason != UnreadRetentionSweepCloseReason
}

// deriveReplyTitle returns a non-empty title for a reply message. Callers
// that go through bd create fail validation ("title is required") if the
// reply's title is empty, so this fallback chain always returns a usable
// string. Precedence: explicit subject → "Re: <original>" (deduped) →
// first line of reply body → literal "(reply)".
func deriveReplyTitle(subject, originalTitle, body string) string {
	if subject != "" {
		return subject
	}
	if originalTitle != "" {
		trimmed := strings.TrimLeft(originalTitle, " \t")
		if strings.HasPrefix(strings.ToLower(trimmed), "re:") {
			return originalTitle
		}
		return "Re: " + originalTitle
	}
	snippet := strings.SplitN(body, "\n", 2)[0]
	if len(snippet) > 80 {
		snippet = snippet[:77] + "..."
	}
	if snippet != "" {
		return snippet
	}
	return "(reply)"
}

// Thread returns all messages sharing a thread ID, ordered by creation time.
// Callers may pass either an actual thread ID or any message bead ID in the
// thread — the latter is what `gc mail thread <id>` from the CLI hands us.
// If the input resolves to an existing message bead with a `thread:` label,
// that label is used; otherwise the input is treated as a thread ID directly
// so callers that already know the thread ID still work.
func (p *Provider) Thread(id string) ([]mail.Message, error) {
	threadID := id
	msgBead, err := p.store.Get(id)
	switch {
	case err == nil:
		if msgBead.Type != messageBeadType {
			return nil, fmt.Errorf("beadmail thread: bead %q is type %q, want message", id, msgBead.Type)
		}
		if t := extractLabel(msgBead.Labels, "thread:"); t != "" {
			threadID = t
		}
	case errors.Is(err, beads.ErrNotFound):
		// Caller passed a non-bead-id (e.g., a real thread-id); fall through.
	default:
		return nil, fmt.Errorf("beadmail thread: resolving %q: %w", id, err)
	}
	bs, err := p.store.List(beads.ListQuery{
		Label:    "thread:" + threadID,
		Type:     messageBeadType,
		Sort:     beads.SortCreatedAsc,
		TierMode: beads.TierBoth,
	})
	if err != nil {
		return nil, fmt.Errorf("beadmail thread: %w", err)
	}
	msgs := make([]mail.Message, 0, len(bs))
	for _, b := range bs {
		if b.Status != "open" {
			// Thread listings show only open messages, matching the list views
			// and the pre-removal List-without-IncludeClosed behavior: a closed
			// message bead — whether a legacy close-on-archive remnant or a
			// retention-swept read message — stays out of thread views. (A
			// retention-swept message is still resolvable by direct-ID Get, but,
			// like the list views, it is retired from these aggregate views.)
			continue
		}
		msgs = append(msgs, beadToMessage(b))
	}
	// Note: store.List already sorts by SortCreatedAsc with an ID tie-break
	// (see sortBeadsForQuery in internal/beads/query.go), so no post-sort here.
	return msgs, nil
}

// Count returns (total, unread) message counts for a recipient.
func (p *Provider) Count(recipient string) (int, int, error) {
	total, unread, err := p.CountRecipients([]string{recipient})
	if err != nil {
		return 0, 0, fmt.Errorf("beadmail count: %w", err)
	}
	return total, unread, nil
}

// CountRecipients returns deduplicated total and unread counts for all recipient
// routes represented by recipients.
func (p *Provider) CountRecipients(recipients []string) (int, int, error) {
	if len(recipients) == 0 {
		return 0, 0, nil
	}
	routes := p.recipientRoutesForAll(recipients)
	candidates, err := p.messageCandidatesForRoutes(routes)
	if err != nil {
		return 0, 0, fmt.Errorf("listing messages: %w", err)
	}
	var total, unread int
	for _, b := range candidates {
		if b.Status != "open" {
			continue
		}
		if len(routes) > 0 && !matchesRecipientRoute(routes, b.Assignee) {
			continue
		}
		total++
		if !hasLabel(b.Labels, "read") {
			unread++
		}
	}
	return total, unread, nil
}

// filterMessages returns open message beads assigned to the recipient.
// When includeRead is false, messages with the "read" label are excluded.
func (p *Provider) filterMessages(recipient string, includeRead bool) ([]mail.Message, error) {
	return p.filterMessagesForRecipients([]string{recipient}, includeRead)
}

// filterMessagesForRecipients returns open message beads assigned to any
// recipient route represented by recipients. Empty recipients mean all routes.
func (p *Provider) filterMessagesForRecipients(recipients []string, includeRead bool) ([]mail.Message, error) {
	routes := p.recipientRoutesForAll(recipients)
	candidates, err := p.messageCandidatesForRoutes(routes)
	if err != nil {
		return nil, fmt.Errorf("beadmail: listing beads: %w", err)
	}
	var msgs []mail.Message
	for _, b := range candidates {
		if b.Status != "open" {
			continue
		}
		if len(routes) > 0 && !matchesRecipientRoute(routes, b.Assignee) {
			continue
		}
		if !includeRead && hasLabel(b.Labels, "read") {
			continue
		}
		msgs = append(msgs, beadToMessage(b))
	}
	return msgs, nil
}

// IsMessageBead reports whether b is a mail message bead. It is the exported
// form of the message-bead class predicate so a caller that legitimately holds
// a raw bead from a cross-class graph walk (for example the order single-flight
// open-work gate) can test messaging membership without hardcoding the type
// literal. It is deliberately a bare Type check — NOT coordclass.Classify —
// because a message bead that also carries wisp metadata must still report true
// here, matching the historical inline test it replaces (coordclass.Classify
// would route such a bead to ClassGraph).
func IsMessageBead(b beads.Bead) bool {
	return b.Type == messageBeadType
}

// readMessagesBefore lists read message beads created before `before`, oldest
// first — the candidate set for the stale-mail retention sweep. The message-bead
// query shape (Type + "read" label) stays confined to this package, per the
// package invariant that callers above beadmail never construct a message-bead
// query directly. limit == 0 means unbounded.
func readMessagesBefore(store beads.MailStore, before time.Time, limit int) ([]beads.Bead, error) {
	return store.List(beads.ListQuery{
		Type:          messageBeadType,
		Label:         "read",
		CreatedBefore: before,
		Limit:         limit,
		Sort:          beads.SortCreatedAsc,
		TierMode:      beads.TierBoth,
	})
}

// RetentionSweepCloseReason is the canonical close_reason the read-mail
// retention sweep stamps on a message bead before closing it. It is the marker
// that tells isRemovedMessageBead a closed message bead is system-aged
// (retention-swept, still addressable by direct ID until a purge deletes it)
// rather than user-removed. The production sweep — the always-on
// cmd/gc nudge-mail watchdog — passes this constant as SweepReadMessagesBefore's
// closeReason, keeping the writer and the direct-ID reader in lockstep. The
// 20-character floor satisfies validation.on-close=error.
const RetentionSweepCloseReason = "mail gc-swept: read mail bead past gc retention window"

// SweepReadMessagesBefore closes read message beads created before cutoff,
// oldest first, stamping closeReason as "close_reason" metadata on each bead
// before closing it. It is the whole read-mail retention sweep: the candidate
// query and the close-with-reason loop live here because close_reason is
// bead-lifecycle vocabulary the mail.Message domain object deliberately omits,
// and because Provider.Archive/Provider.Delete mean eager delete — a different
// operation from close-with-reason.
//
// Retention callers pass [RetentionSweepCloseReason] as closeReason so beadmail's
// direct-ID gate (isRemovedMessageBead) keeps the swept beads addressable until
// purge instead of treating them as user-removed.
//
// limit caps the number of beads closed (pass 0 for no cap); it bounds both the
// candidate query and the loop so a caller sharing a cross-phase close budget
// (see the nudge+mail sweep) honors it exactly. Beads that are no longer open
// when revisited are skipped without consuming the limit.
//
// Errors are split by severity so callers can preserve fatal-vs-recoverable
// handling: listErr is the fatal candidate-listing failure (no beads were
// swept), while closeErrs holds the per-bead metadata/close failures that do not
// abort the sweep. Returns the number of beads closed.
func SweepReadMessagesBefore(store beads.MailStore, cutoff time.Time, limit int, closeReason string) (closed int, closeErrs []error, listErr error) {
	candidates, err := readMessagesBefore(store, cutoff, limit)
	if err != nil {
		return 0, nil, err
	}
	for _, b := range candidates {
		if limit > 0 && closed >= limit {
			break
		}
		if b.Status != "open" {
			continue
		}
		if err := store.SetMetadata(b.ID, "close_reason", closeReason); err != nil {
			closeErrs = append(closeErrs, fmt.Errorf("mail %s: set close_reason: %w", b.ID, err))
			continue
		}
		if err := store.Close(b.ID); err != nil {
			closeErrs = append(closeErrs, fmt.Errorf("mail %s: close: %w", b.ID, err))
			continue
		}
		closed++
	}
	return closed, closeErrs, nil
}

// CountReadMessagesBefore returns how many read message beads SweepReadMessagesBefore
// would close for the same cutoff and limit, without mutating any bead. It is the
// dry-run twin of the sweep and shares its candidate query and limit semantics so
// the two stay in lockstep.
func CountReadMessagesBefore(store beads.MailStore, cutoff time.Time, limit int) (int, error) {
	candidates, err := readMessagesBefore(store, cutoff, limit)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, b := range candidates {
		if limit > 0 && count >= limit {
			break
		}
		if b.Status != "open" {
			continue
		}
		count++
	}
	return count, nil
}

// unreadMessagesBefore lists message beads without the "read" label created
// before `before`, oldest first — the candidate set for the stale-unread-mail
// retention sweep (gastownhall/gascity#5240). Unlike readMessagesBefore, the
// store cannot filter on label *absence*, so the "read" exclusion is applied
// in memory after the query rather than in the query itself. For that reason
// the query is deliberately unbounded: capping it would let the oldest aged
// read beads (e.g. while the read-mail phase is disabled or its closes keep
// failing) fill the fetch window and starve the unread sweep on every run.
// Callers enforce their own close/count limit over the returned slice.
func unreadMessagesBefore(store beads.MailStore, before time.Time) ([]beads.Bead, error) {
	candidates, err := store.List(beads.ListQuery{
		Type:          messageBeadType,
		CreatedBefore: before,
		Sort:          beads.SortCreatedAsc,
		TierMode:      beads.TierBoth,
	})
	if err != nil {
		return nil, err
	}
	unread := make([]beads.Bead, 0, len(candidates))
	for _, b := range candidates {
		if !hasLabel(b.Labels, "read") {
			unread = append(unread, b)
		}
	}
	return unread, nil
}

// UnreadRetentionSweepCloseReason is the canonical close_reason the
// unread-mail retention sweep stamps on a message bead before closing it.
// The unread sweep is opt-in ([mail] unread_retention_ttl); when enabled it
// is normally given a much longer TTL than read mail so a recipient who has
// not yet checked their inbox still sees it, but without this sweep unread
// mail never matches readMessagesBefore's Label:"read" filter and accumulates
// forever (gastownhall/gascity#5240). Like [RetentionSweepCloseReason], this
// marks the bead as system-aged rather than user-removed; isRemovedMessageBead
// recognizes both reasons. The 20-character floor satisfies
// validation.on-close=error.
//
// Closing is not reclaiming: the sweep closes the bead and never deletes it,
// so an unread-swept bead stays in the store, addressable by ID. Unlike
// [RetentionSweepCloseReason], the wisp GC mail arm never selects it
// (PurgeReadMessageWisps keys on the mail.read=true metadata, which unread
// mail does not carry), reapOrphanedClosedWisps skips it (it has no
// root_bead_id and is not a task), and wisp-compact never sees it. Its only
// reclaim path is the reaper's closed-wisp purge (order Step 3, bd 1.3.1 or
// newer), which purges a closed message wisp older than GC_REAPER_PURGE_AGE;
// on an older supported bd it is retained indefinitely, which is accepted.
// A later Read or MarkRead by ID writes mail.read=true on such a bead, which
// makes it eligible for the read arm too: that is the price of keeping swept
// beads addressable, not a bug. No purge arm for unread-swept mail is planned
// (ga-vujfwq).
const UnreadRetentionSweepCloseReason = "mail gc-swept: unread mail bead past gc retention window"

// SweepUnreadMessagesBefore closes unread message beads created before
// cutoff, oldest first, stamping closeReason as "close_reason" metadata on
// each bead before closing it. It is the unread-mail half of the retention
// sweep, mirroring SweepReadMessagesBefore's candidate-query-then-close-loop
// shape but selecting on label absence via unreadMessagesBefore instead of
// the "read" label.
//
// limit caps the number of beads closed (pass 0 for no cap); the close loop
// enforces it over the full unbounded candidate set (see unreadMessagesBefore)
// so a caller sharing a cross-phase close budget (see the nudge+mail sweep)
// honors it exactly. Beads that are no longer open when revisited are skipped
// without consuming the limit.
//
// Errors are split by severity the same way SweepReadMessagesBefore's are:
// listErr is the fatal candidate-listing failure (no beads were swept), while
// closeErrs holds the per-bead metadata/close failures that do not abort the
// sweep. Returns the number of beads closed.
func SweepUnreadMessagesBefore(store beads.MailStore, cutoff time.Time, limit int, closeReason string) (closed int, closeErrs []error, listErr error) {
	candidates, err := unreadMessagesBefore(store, cutoff)
	if err != nil {
		return 0, nil, err
	}
	for _, b := range candidates {
		if limit > 0 && closed >= limit {
			break
		}
		if b.Status != "open" {
			continue
		}
		if err := store.SetMetadata(b.ID, "close_reason", closeReason); err != nil {
			closeErrs = append(closeErrs, fmt.Errorf("mail %s: set close_reason: %w", b.ID, err))
			continue
		}
		if err := store.Close(b.ID); err != nil {
			closeErrs = append(closeErrs, fmt.Errorf("mail %s: close: %w", b.ID, err))
			continue
		}
		closed++
	}
	return closed, closeErrs, nil
}

// CountUnreadMessagesBefore returns how many unread message beads
// SweepUnreadMessagesBefore would close for the same cutoff and limit,
// without mutating any bead. It is the dry-run twin of the sweep and shares
// its candidate query and limit semantics so the two stay in lockstep.
func CountUnreadMessagesBefore(store beads.MailStore, cutoff time.Time, limit int) (int, error) {
	candidates, err := unreadMessagesBefore(store, cutoff)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, b := range candidates {
		if limit > 0 && count >= limit {
			break
		}
		if b.Status != "open" {
			continue
		}
		count++
	}
	return count, nil
}

// PurgeReadMessageWisps deletes read message beads in the wisp tier (open or
// closed) created before cutoff — the wisp-GC retention sweep for consumed mail.
// It is the opt-in mail arm of the wisp GC: the controller runs it only when
// wisp_gc_interval is positive and [mail] retention_ttl is explicitly positive,
// and the clock is CreatedAt, not the time of the retention close. Beads that
// do not carry mail.read=true (unread-swept mail) are never selected; the
// reaper's closed-wisp purge is their only reclaim path.
// The candidate query and the delete loop live here because wisp-tier delete is
// bead-lifecycle behavior the mail.Message domain object omits. Each bead's
// dependencies are stripped before it is deleted (dependency-free single-row
// message beads make the strip a no-op in practice, but it preserves the
// retention delete semantics). Beads with a zero or not-yet-past CreatedAt are
// skipped. Per-bead delete failures are joined and returned without aborting the
// sweep; returns the number of beads purged.
//
// limit caps DELETE ATTEMPTS per call (pass 0 for no cap), oldest candidate
// first, so a large backlog drains across calls instead of one tick. A delete
// that ran (success or failure) and a live re-verify that failed with anything
// but NotFound each use one attempt; skipped candidates (not yet aged, gone, or
// no longer read) use none. The candidate list itself is unbounded: a
// server-side limit would let skipped rows starve eligible ones behind them.
// capped reports that the limit stopped the sweep with aged candidates left.
func PurgeReadMessageWisps(store beads.MailStore, cutoff time.Time, limit int) (int, bool, error) {
	entries, err := store.List(beads.ListQuery{
		Type:          messageBeadType,
		Metadata:      map[string]string{mail.ReadMetadataKey: "true"},
		IncludeClosed: true,
		TierMode:      beads.TierWisps,
		Sort:          beads.SortCreatedAsc,
	})
	if err != nil {
		return 0, false, fmt.Errorf("listing read message wisps: %w", err)
	}
	purged, attempts := 0, 0
	var deleteErr error
	live := beads.LiveFor(store)
	for _, entry := range entries {
		if entry.CreatedAt.IsZero() || !entry.CreatedAt.Before(cutoff) {
			continue
		}
		if limit > 0 && attempts >= limit {
			return purged, true, deleteErr
		}
		// The candidate list above can answer from the CachingStore's stale
		// view. A message the user just un-read (or that vanished) inside the
		// cache window must not be deleted on the strength of that stale
		// read:true snapshot — re-verify against the live store immediately
		// before the destructive delete.
		current, err := live.Get(entry.ID)
		if errors.Is(err, beads.ErrNotFound) {
			// Deleted by a concurrent path inside the cache window — nothing to do.
			continue
		}
		if err != nil {
			attempts++
			deleteErr = errors.Join(deleteErr, fmt.Errorf("live re-verify of bead %q before delete: %w", entry.ID, err))
			continue
		}
		if current.Metadata[mail.ReadMetadataKey] != "true" {
			continue
		}
		attempts++
		if err := deleteMessageWispBead(store, entry.ID); err != nil {
			deleteErr = errors.Join(deleteErr, fmt.Errorf("deleting expired bead %q: %w", entry.ID, err))
			continue
		}
		purged++
	}
	return purged, false, deleteErr
}

// deleteMessageWispBead removes a message wisp bead, stripping its dependencies
// first, and restores any stripped dependency if a later step fails so a partial
// delete does not orphan the graph. It mirrors the wisp-tier delete semantics
// used by the shared graph GC.
func deleteMessageWispBead(store beads.MailStore, id string) error {
	downDeps, err := store.DepList(id, "down")
	if err != nil {
		return fmt.Errorf("list down deps: %w", err)
	}
	upDeps, err := store.DepList(id, "up")
	if err != nil {
		return fmt.Errorf("list up deps: %w", err)
	}
	removedDown := make([]beads.Dep, 0, len(downDeps))
	for _, dep := range downDeps {
		if err := store.DepRemove(id, dep.DependsOnID); err != nil {
			return withMessageWispDeleteRestore(
				fmt.Errorf("remove down dep %s -> %s: %w", id, dep.DependsOnID, err),
				restoreMessageWispDeps(store, removedDown, nil),
			)
		}
		removedDown = append(removedDown, dep)
	}
	removedUp := make([]beads.Dep, 0, len(upDeps))
	for _, dep := range upDeps {
		if err := store.DepRemove(dep.IssueID, id); err != nil {
			return withMessageWispDeleteRestore(
				fmt.Errorf("remove up dep %s -> %s: %w", dep.IssueID, id, err),
				restoreMessageWispDeps(store, removedDown, removedUp),
			)
		}
		removedUp = append(removedUp, dep)
	}
	if err := store.Delete(id); err != nil {
		return withMessageWispDeleteRestore(
			fmt.Errorf("delete bead: %w", err),
			restoreMessageWispDeps(store, removedDown, removedUp),
		)
	}
	return nil
}

func withMessageWispDeleteRestore(primary, restoreErr error) error {
	if restoreErr == nil {
		return primary
	}
	return errors.Join(primary, fmt.Errorf("rollback failed: %w", restoreErr))
}

func restoreMessageWispDeps(store beads.MailStore, downDeps, upDeps []beads.Dep) error {
	var restoreErr error
	for _, dep := range downDeps {
		if err := store.DepAdd(dep.IssueID, dep.DependsOnID, dep.Type); err != nil {
			restoreErr = errors.Join(restoreErr, fmt.Errorf("restore dep %s -> %s: %w", dep.IssueID, dep.DependsOnID, err))
		}
	}
	for _, dep := range upDeps {
		if err := store.DepAdd(dep.IssueID, dep.DependsOnID, dep.Type); err != nil {
			restoreErr = errors.Join(restoreErr, fmt.Errorf("restore dep %s -> %s: %w", dep.IssueID, dep.DependsOnID, err))
		}
	}
	return restoreErr
}

// Recipient route helpers expand an operator-facing recipient into every
// stable mailbox address that might hold mail for that recipient.
//
// Live sessions are asked first, then closed ones, then alias history — a
// retired session must not shadow the live one that replaced it. An address two
// sessions both claim resolves to neither: the routes collapse to the literal
// recipient, so mail lands where it was addressed instead of in one of two
// mailboxes chosen by lookup order.
func (p *Provider) recipientRoutes(recipient string) []string {
	recipient = strings.TrimSpace(recipient)
	if recipient == "" {
		return nil
	}
	routes := make([]string, 0, 4)
	routes = appendRecipientRoute(routes, recipient)
	if recipient == "human" || p.sessions == nil {
		return routes
	}

	info, err := p.sessions.ResolveMailboxAddress(recipient, false)
	switch {
	case err == nil:
		return appendSessionRecipientRoutes(routes, info)
	case errors.Is(err, session.ErrAmbiguous):
		return []string{recipient}
	case !errors.Is(err, session.ErrSessionNotFound):
		log.Printf("beadmail: resolving current session route %q: %v", recipient, err)
		return routes
	}

	info, err = p.sessions.ResolveMailboxAddress(recipient, true)
	switch {
	case err == nil:
		return appendSessionRecipientRoutes(routes, info)
	case errors.Is(err, session.ErrAmbiguous):
		return []string{recipient}
	case !errors.Is(err, session.ErrSessionNotFound):
		log.Printf("beadmail: resolving closed session route %q: %v", recipient, err)
		return routes
	}

	all, err := p.cachedSessionBeads()
	if err != nil {
		log.Printf("beadmail: listing sessions for historical recipient route %q: %v", recipient, err)
		return routes
	}
	return recipientRoutesByHistoricalAlias(all, recipient, routes)
}

func appendSessionRecipientRoutes(routes []string, info session.Info) []string {
	for _, address := range session.RecipientRoutesFromInfo(info) {
		routes = appendRecipientRoute(routes, address)
	}
	return routes
}

func recipientRoutesByHistoricalAlias(sessions []session.Info, recipient string, routes []string) []string {
	var liveMatches []session.Info
	var closedMatches []session.Info
	for _, info := range sessions {
		if !containsRecipientRoute(info.AliasHistory, recipient) {
			continue
		}
		if info.Closed {
			closedMatches = append(closedMatches, info)
			continue
		}
		liveMatches = append(liveMatches, info)
	}
	matches := liveMatches
	if len(matches) == 0 {
		matches = closedMatches
	}
	if len(matches) > 1 {
		return []string{recipient}
	}
	if len(matches) == 1 {
		return appendSessionRecipientRoutes(routes, matches[0])
	}
	return routes
}

func (p *Provider) recipientRoutesForAll(recipients []string) []string {
	var routes []string
	for _, recipient := range recipients {
		recipientRoutes := p.recipientRoutes(recipient)
		for _, route := range recipientRoutes {
			routes = appendRecipientRoute(routes, route)
		}
	}
	return routes
}

func appendRecipientRoute(routes []string, route string) []string {
	route = strings.TrimSpace(route)
	if route == "" || containsRecipientRoute(routes, route) {
		return routes
	}
	return append(routes, route)
}

func containsRecipientRoute(routes []string, route string) bool {
	route = strings.TrimSpace(route)
	for _, candidate := range routes {
		if candidate == route {
			return true
		}
	}
	return false
}

func matchesRecipientRoute(routes []string, assignee string) bool {
	for _, route := range routes {
		if assignee == route {
			return true
		}
	}
	return false
}

func (p *Provider) messageCandidatesForRoutes(routes []string) ([]beads.Bead, error) {
	return p.messageCandidatesAll(routes)
}

// messageCandidatesAll returns all open message beads matching any route.
// TierBoth is one logical query; BdStore may satisfy it with separate
// issue-tier and wisp-tier reads before deduping. Empty routes return all open
// messages. Live reads are required so command-visible mail sees fresh wisps
// even when the active store cache was primed earlier.
func (p *Provider) messageCandidatesAll(routes []string) ([]beads.Bead, error) {
	query := beads.ListQuery{
		Type:     messageBeadType,
		Status:   "open",
		TierMode: beads.TierBoth,
		Live:     true,
	}
	if len(routes) > 0 {
		query.Assignees = routes
	} else {
		query.AllowScan = true
	}
	all, err := p.store.List(query)
	if err != nil {
		return nil, fmt.Errorf("scanning message beads: %w", err)
	}
	if len(routes) == 0 {
		return all, nil
	}
	out := make([]beads.Bead, 0, len(all))
	for _, b := range all {
		// matchesRecipientRoute is defense-in-depth: HQStore returns exact
		// matches from the index; BdStore multi-route fallback may return excess.
		if matchesRecipientRoute(routes, b.Assignee) {
			out = append(out, b)
		}
	}
	return out, nil
}

// beadToMessage converts a bead to a mail.Message.
func beadToMessage(b beads.Bead) mail.Message {
	from := b.From
	if display := strings.TrimSpace(b.Metadata[fromDisplayMetadataKey]); display != "" {
		from = display
	}
	to := b.Assignee
	if display := strings.TrimSpace(b.Metadata[toDisplayMetadataKey]); display != "" {
		to = display
	}
	read := hasLabel(b.Labels, "read")
	switch b.Metadata["mail.read"] {
	case "true":
		read = true
	case "false":
		read = false
	}
	return mail.Message{
		ID:        b.ID,
		From:      from,
		To:        to,
		Subject:   b.Title,
		Body:      b.Description,
		CreatedAt: b.CreatedAt,
		Read:      read,
		ThreadID:  extractLabel(b.Labels, "thread:"),
		ReplyTo:   extractLabel(b.Labels, "reply-to:"),
		Priority:  extractPriority(b.Labels),
		CC:        extractCC(b.Labels),
	}
}

// hasLabel reports whether labels contains the target string.
func hasLabel(labels []string, target string) bool {
	for _, l := range labels {
		if l == target {
			return true
		}
	}
	return false
}

// extractLabel returns the value after the prefix from the first matching
// label, or "" if none match. E.g. "thread:abc" with prefix "thread:" → "abc".
func extractLabel(labels []string, prefix string) string {
	for _, l := range labels {
		if strings.HasPrefix(l, prefix) {
			return l[len(prefix):]
		}
	}
	return ""
}

// extractPriority parses a "priority:N" label, returning 0 if not found.
func extractPriority(labels []string) int {
	s := extractLabel(labels, "priority:")
	if s == "" {
		return 0
	}
	n, _ := strconv.Atoi(s)
	return n
}

// extractCC extracts CC recipients from "cc:<addr>" labels.
func extractCC(labels []string) []string {
	var result []string
	for _, l := range labels {
		if strings.HasPrefix(l, "cc:") {
			result = append(result, l[3:])
		}
	}
	return result
}

// generateThreadID returns a unique thread identifier.
func generateThreadID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		// Fallback: should never happen.
		return "thread-fallback"
	}
	return fmt.Sprintf("thread-%x", b)
}

// Compile-time interface check.
var _ mail.Provider = (*Provider)(nil)

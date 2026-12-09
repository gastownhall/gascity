package session

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ClaimsLiveRuntime reports whether an open session's persisted state claims a
// live or starting runtime: active, awake, creating or start-pending, or an
// empty legacy state, which the lifecycle treats as active. A closed session
// never claims one. It reads persisted metadata only; it does not probe the
// runtime provider.
func ClaimsLiveRuntime(info Info) bool {
	if info.Closed {
		return false
	}
	state := strings.TrimSpace(info.MetadataState)
	return state == "" || liveMetadataState(state)
}

// MailboxRecipient describes the open session that owns a mailbox address, as
// persisted: whether one exists, whether its state claims a live runtime, and,
// when it does not, the other open sessions of its template whose state does.
type MailboxRecipient struct {
	// Session is the open session that owns the address. It is the zero Info
	// when Found is false.
	Session Info
	// Found reports whether an open session owns the address.
	Found bool
	// Live reports ClaimsLiveRuntime(Session); it is false when Found is false.
	Live bool
	// LiveSiblings lists the other open sessions of Session's template whose
	// state claims a live runtime, sorted by ID. It is filled only when Found
	// is true, Live is false and Session has a template.
	LiveSiblings []Info
}

// DescribeMailboxRecipient reports the persisted state of the open session that
// owns address, resolved by ResolveMailboxAddress (the session whose inbox
// lists mail sent to address). An address no open session owns yields
// Found=false and no error. An ambiguous address or a failed read returns an
// error, and so does a partial session listing, so a short sibling list is
// never reported as complete.
func (s *Store) DescribeMailboxRecipient(address string) (MailboxRecipient, error) {
	owner, err := s.ResolveMailboxAddress(address, false)
	if errors.Is(err, ErrSessionNotFound) {
		return MailboxRecipient{}, nil
	}
	if err != nil {
		return MailboxRecipient{}, fmt.Errorf("describing mailbox recipient %q: %w", address, err)
	}
	recipient := MailboxRecipient{Session: owner, Found: true, Live: ClaimsLiveRuntime(owner)}
	if recipient.Live || owner.Template == "" {
		return recipient, nil
	}
	rows, err := s.ListAll(ListAllOptions{})
	if err != nil {
		return MailboxRecipient{}, fmt.Errorf("listing sessions of template %q for mailbox recipient %q: %w", owner.Template, address, err)
	}
	for _, row := range rows {
		if row.ID == owner.ID || row.Template != owner.Template || !ClaimsLiveRuntime(row) {
			continue
		}
		recipient.LiveSiblings = append(recipient.LiveSiblings, row)
	}
	slices.SortFunc(recipient.LiveSiblings, func(a, b Info) int { return strings.Compare(a.ID, b.ID) })
	return recipient, nil
}

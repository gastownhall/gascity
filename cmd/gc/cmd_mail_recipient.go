package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/gastownhall/gascity/internal/session"
)

// mailRecipientDescriber reports the persisted state of the session that owns
// a mailbox address. gc mail send calls it after a single-recipient send so
// the sender learns when the mail landed on a session that is not running.
type mailRecipientDescriber func(address string) (session.MailboxRecipient, error)

// mailRecipientDescriberFor builds the describer over the session front door.
// It is a variable so tests can count or fail the lookup.
var mailRecipientDescriberFor = func(sessions *session.Store) mailRecipientDescriber {
	return sessions.DescribeMailboxRecipient
}

// mailNotifyOutcome is what the send's --notify attempt did, which decides the
// last sentence of the recipient warning.
type mailNotifyOutcome int

const (
	// mailNotifyNotRequested means --notify was not passed.
	mailNotifyNotRequested mailNotifyOutcome = iota
	// mailNotifyRecorded means --notify recorded a notice for the recipient.
	mailNotifyRecorded
	// mailNotifyFailed means --notify was passed and the notify failed.
	mailNotifyFailed
)

// mailRecipientReport is the --json form of the session that owns a sent
// message's address. SessionID and State are empty when no open session owns
// it.
type mailRecipientReport struct {
	SessionID    string                 `json:"session_id"`
	State        string                 `json:"state"`
	Live         bool                   `json:"live"`
	LiveSiblings []mailRecipientSession `json:"live_siblings"`
}

// mailRecipientSession is one same-template session whose persisted state
// claims a live runtime, in a mailRecipientReport.
type mailRecipientSession struct {
	SessionID   string `json:"session_id"`
	SessionName string `json:"session_name"`
	Address     string `json:"address"`
	State       string `json:"state"`
}

// reportMailRecipient looks up the session that owns the address a message was
// just sent to, warns on stderr when its persisted state does not claim a
// live runtime, and returns the report for --json output. A failed lookup is
// noted on stderr and returns nil. It never changes the send's outcome: the
// message is already stored.
func reportMailRecipient(describe mailRecipientDescriber, to string, notify mailNotifyOutcome, stderr io.Writer) *mailRecipientReport {
	recipient, err := describe(to)
	if err != nil {
		fmt.Fprintf(stderr, "gc mail send: note: could not determine the state of recipient %q: %v\n", to, err) //nolint:errcheck // best-effort stderr
		return nil
	}
	warnMailRecipient(stderr, to, recipient, notify)
	return newMailRecipientReport(recipient)
}

// newMailRecipientReport projects a described recipient to its --json form.
func newMailRecipientReport(recipient session.MailboxRecipient) *mailRecipientReport {
	report := &mailRecipientReport{
		SessionID:    recipient.Session.ID,
		State:        string(recipient.Session.State),
		Live:         recipient.Live,
		LiveSiblings: make([]mailRecipientSession, 0, len(recipient.LiveSiblings)),
	}
	for _, sibling := range recipient.LiveSiblings {
		report.LiveSiblings = append(report.LiveSiblings, mailRecipientSession{
			SessionID:   sibling.ID,
			SessionName: sibling.SessionName,
			Address:     session.MailboxAddressFromInfo(sibling),
			State:       string(sibling.State),
		})
	}
	return report
}

// warnMailRecipient writes the recipient warning lines: nothing when the
// owning session claims a live runtime, otherwise its state and the sessions
// of its template that do claim one.
func warnMailRecipient(stderr io.Writer, to string, recipient session.MailboxRecipient, notify mailNotifyOutcome) {
	if recipient.Live {
		return
	}
	var headline string
	if recipient.Found {
		headline = fmt.Sprintf("recipient %q is session %s, which is %s; it reads this mail when it next runs.", to, recipient.Session.ID, recipient.Session.State)
	} else {
		headline = fmt.Sprintf("recipient %q has no open session; the mail waits until a session holding that address runs.", to)
	}
	fmt.Fprintf(stderr, "gc mail send: warning: %s %s\n", headline, mailNotifyTail(notify)) //nolint:errcheck // best-effort stderr
	if len(recipient.LiveSiblings) == 0 {
		return
	}
	siblings := make([]string, 0, len(recipient.LiveSiblings))
	for _, sibling := range recipient.LiveSiblings {
		siblings = append(siblings, fmt.Sprintf("%s (%s, %s)", sibling.ID, sibling.SessionName, sibling.State))
	}
	fmt.Fprintf(stderr, "gc mail send: warning: sessions of template %q whose state claims a live runtime: %s; address one by ID or session name to reach it now.\n", //nolint:errcheck // best-effort stderr
		recipient.Session.Template, strings.Join(siblings, ", "))
}

// mailNotifyTail is the recipient warning's last sentence for a notify outcome.
func mailNotifyTail(notify mailNotifyOutcome) string {
	switch notify {
	case mailNotifyRecorded:
		return "A --notify notice was recorded for it."
	case mailNotifyFailed:
		return "No wake was requested."
	default:
		return "Unread mail alone does not wake it; pass --notify to request a wake."
	}
}

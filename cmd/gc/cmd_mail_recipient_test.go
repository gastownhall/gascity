package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/session"
)

// mailRecipientCity is the three sessions of template loial in the file-store
// city newMailRecipientCity makes current (GC_CITY): the holder of the bare
// address "loial", an asleep sibling and an active sibling. holderState sets
// the holder's persisted state; "-" leaves the state key off (a legacy row).
type mailRecipientCity struct {
	holder beads.Bead
	asleep beads.Bead
	active beads.Bead
}

func newMailRecipientCity(t *testing.T, holderState string) mailRecipientCity {
	t.Helper()
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_MAIL", "")
	t.Setenv("GC_ALIAS", "")
	t.Setenv("GC_SESSION_ID", "")
	t.Setenv("GC_AGENT", "")

	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
	t.Setenv("GC_CITY", cityPath)

	store, err := openCityStoreAt(cityPath)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	create := func(metadata map[string]string) beads.Bead {
		t.Helper()
		b, err := store.Create(beads.Bead{
			Type:     session.BeadType,
			Labels:   []string{session.LabelSession},
			Metadata: metadata,
		})
		if err != nil {
			t.Fatalf("Create(session %v): %v", metadata, err)
		}
		return b
	}
	holderMeta := map[string]string{"alias": "loial", "session_name": "loial", "template": "loial"}
	if holderState != "-" {
		holderMeta["state"] = holderState
	}
	var city mailRecipientCity
	city.holder = create(holderMeta)
	city.asleep = create(map[string]string{"session_name": "loial-w1", "template": "loial", "state": string(session.StateAsleep)})
	city.active = create(map[string]string{"session_name": "loial-w2", "template": "loial", "state": string(session.StateActive)})
	return city
}

// mailRecipientSendResult is the part of a gc mail send --json result the
// recipient tests read, decoded by its wire names.
type mailRecipientSendResult struct {
	ID      string `json:"id"`
	Message struct {
		ID string `json:"id"`
		To string `json:"to"`
	} `json:"message"`
	Recipient *struct {
		SessionID string `json:"session_id"`
		Live      bool   `json:"live"`
	} `json:"recipient"`
}

// sendMailToLoialJSON sends to the address loial with --json and returns the
// decoded result and stderr, failing unless the result names one stored
// message addressed to loial. It reads the message from the result, not from
// the store: the split-strict gate's work view does not hold mail.
func sendMailToLoialJSON(t *testing.T) (mailRecipientSendResult, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := cmdMailSendJSON([]string{"loial", "body"}, false, false, "human", "", "", "", "", true, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdMailSendJSON() = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	var result mailRecipientSendResult
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decoding %q: %v", stdout.String(), err)
	}
	if result.Message.To != "loial" {
		t.Fatalf("message.to = %q, want the holder's mailbox address loial; stdout=%s", result.Message.To, stdout.String())
	}
	if result.Message.ID == "" || result.ID != result.Message.ID {
		t.Fatalf("id = %q, message.id = %q, want the stored message's ID in both; stdout=%s", result.ID, result.Message.ID, stdout.String())
	}
	return result, stderr.String()
}

func TestCmdMailSendWarnsWhenRecipientSessionAsleep(t *testing.T) {
	city := newMailRecipientCity(t, string(session.StateAsleep))

	_, warn := sendMailToLoialJSON(t)
	for _, want := range []string{city.holder.ID, "asleep", city.active.ID, "loial-w2"} {
		if !strings.Contains(warn, want) {
			t.Fatalf("stderr = %q, want it to name %q", warn, want)
		}
	}
	if strings.Contains(warn, city.asleep.ID) {
		t.Fatalf("stderr = %q, names asleep sibling %s as live", warn, city.asleep.ID)
	}
}

func TestCmdMailSendNoRecipientWarningForLiveStates(t *testing.T) {
	for _, state := range []string{
		string(session.StateActive),
		string(session.StateAwake),
		string(session.StateCreating),
		string(session.StateStartPending),
		"-",
	} {
		t.Run(state, func(t *testing.T) {
			city := newMailRecipientCity(t, state)

			sent, warn := sendMailToLoialJSON(t)
			// The lookup ran and found the holder live, so the missing warning
			// below is not a failed lookup's silence.
			if sent.Recipient == nil || sent.Recipient.SessionID != city.holder.ID || !sent.Recipient.Live {
				t.Fatalf("recipient = %+v, want live holder %s", sent.Recipient, city.holder.ID)
			}
			if strings.Contains(warn, "gc mail send: warning: recipient") || strings.Contains(warn, city.holder.ID) {
				t.Fatalf("stderr = %q, want no recipient warning for holder state %q", warn, state)
			}
		})
	}
}

func TestCmdMailSendAsleepRecipientWithoutNotifySuggestsNotify(t *testing.T) {
	newMailRecipientCity(t, string(session.StateAsleep))

	var stdout, stderr bytes.Buffer
	code := cmdMailSend([]string{"loial", "body"}, false, false, "human", "", "", "", &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdMailSend() = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if !regexp.MustCompile(`^Sent message \S+ to loial\n$`).MatchString(stdout.String()) {
		t.Fatalf("stdout = %q, want only the sent confirmation to loial; the warning belongs on stderr", stdout.String())
	}
	for _, want := range []string{"Unread mail alone does not wake it", "pass --notify to request a wake"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want it to say %q", stderr.String(), want)
		}
	}
}

// asleepRecipient is a describer that reports the address owned by an asleep
// session with no live siblings.
func asleepRecipient(address string) (session.MailboxRecipient, error) {
	return session.MailboxRecipient{
		Session: session.Info{ID: "s-1", Alias: address, Template: "loial", State: session.StateAsleep, MetadataState: string(session.StateAsleep)},
		Found:   true,
	}, nil
}

func TestDoMailSendRecipientWarningNotifyOutcomes(t *testing.T) {
	cases := []struct {
		name     string
		nudge    nudgeFunc
		describe mailRecipientDescriber
		wantSays []string
	}{
		{
			name:     "notify recorded",
			nudge:    func(string, string) (string, error) { return "op-1", nil },
			wantSays: []string{"which is asleep", "A --notify notice was recorded for it."},
		},
		{
			name:  "no open owner with a recorded notice",
			nudge: func(string, string) (string, error) { return "op-9", nil },
			describe: func(string) (session.MailboxRecipient, error) {
				return session.MailboxRecipient{}, nil
			},
			wantSays: []string{"has no open session", "A --notify notice was recorded for it."},
		},
		{
			name:     "notify failed",
			nudge:    func(string, string) (string, error) { return "", errors.New("wake refused") },
			wantSays: []string{"nudge failed: wake refused", "which is asleep", "No wake was requested."},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mp := newTestBeadMail(beads.NewMemStore())
			recipients := map[string]bool{"human": true, "loial": true}

			var stdout, stderr bytes.Buffer
			describe := tc.describe
			if describe == nil {
				describe = asleepRecipient
			}
			code := doMailSendJSONWithRecipient(mp, events.Discard, recipients, "human", []string{"loial", "body"}, tc.nudge, describe, "", false, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("doMailSendJSONWithRecipient = %d, want 0; stderr: %s", code, stderr.String())
			}
			warn := stderr.String()
			last := -1
			for _, want := range tc.wantSays {
				at := strings.Index(warn, want)
				if at < 0 {
					t.Fatalf("stderr = %q, want it to say %q", warn, want)
				}
				if at < last {
					t.Fatalf("stderr = %q, want %q after the preceding lines", warn, want)
				}
				last = at
			}
			if strings.Contains(warn, "pass --notify") {
				t.Fatalf("stderr = %q, suggests --notify although it was passed", warn)
			}
		})
	}
}

func TestMailSendJSONReportsRecipient(t *testing.T) {
	type recipientSession struct {
		SessionID   string `json:"session_id"`
		SessionName string `json:"session_name"`
		Address     string `json:"address"`
		State       string `json:"state"`
	}
	type recipientReport struct {
		SessionID    string             `json:"session_id"`
		State        string             `json:"state"`
		Live         bool               `json:"live"`
		LiveSiblings []recipientSession `json:"live_siblings"`
	}
	send := func(t *testing.T) (recipientReport, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := cmdMailSendJSON([]string{"loial", "body"}, false, false, "human", "", "", "", "", true, &stdout, &stderr)
		if code != 0 {
			t.Fatalf("cmdMailSendJSON() = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
		}
		contentOpValidate(t, "schemas/mail/send/result.schema.json", stdout.String())
		var result struct {
			Recipient *recipientReport `json:"recipient"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
			t.Fatalf("decoding %q: %v", stdout.String(), err)
		}
		if result.Recipient == nil {
			t.Fatalf("stdout = %q, want a recipient object", stdout.String())
		}
		return *result.Recipient, stdout.String()
	}

	t.Run("asleep holder lists its live sibling", func(t *testing.T) {
		city := newMailRecipientCity(t, string(session.StateAsleep))
		got, raw := send(t)
		want := recipientReport{
			SessionID: city.holder.ID,
			State:     string(session.StateAsleep),
			Live:      false,
			LiveSiblings: []recipientSession{{
				SessionID:   city.active.ID,
				SessionName: "loial-w2",
				Address:     city.active.ID,
				State:       string(session.StateActive),
			}},
		}
		if len(got.LiveSiblings) != 1 || got.SessionID != want.SessionID || got.State != want.State || got.Live || got.LiveSiblings[0] != want.LiveSiblings[0] {
			t.Fatalf("recipient = %+v, want %+v; stdout=%s", got, want, raw)
		}
	})

	t.Run("active holder has an empty sibling list", func(t *testing.T) {
		city := newMailRecipientCity(t, string(session.StateActive))
		got, raw := send(t)
		if got.SessionID != city.holder.ID || got.State != string(session.StateActive) || !got.Live || got.LiveSiblings == nil || len(got.LiveSiblings) != 0 {
			t.Fatalf("recipient = %+v, want live holder %s with live_siblings []; stdout=%s", got, city.holder.ID, raw)
		}
		if !strings.Contains(raw, `"live_siblings":[]`) {
			t.Fatalf("stdout = %s, want live_siblings encoded as an empty array", raw)
		}
	})
}

func TestDoMailSendRecipientLookupErrorIsReportedNotFatal(t *testing.T) {
	failing := func(string) (session.MailboxRecipient, error) {
		return session.MailboxRecipient{}, fmt.Errorf("probe: %w", session.ErrAmbiguous)
	}
	for _, jsonOut := range []bool{false, true} {
		t.Run(fmt.Sprintf("json=%t", jsonOut), func(t *testing.T) {
			mp := newTestBeadMail(beads.NewMemStore())
			recipients := map[string]bool{"human": true, "loial": true}

			var stdout, stderr bytes.Buffer
			code := doMailSendJSONWithRecipient(mp, events.Discard, recipients, "human", []string{"loial", "body"}, nil, failing, "", jsonOut, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("doMailSendJSONWithRecipient = %d, want 0; stderr: %s", code, stderr.String())
			}
			for _, want := range []string{"could not determine the state of recipient \"loial\"", "probe"} {
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("stderr = %q, want it to say %q", stderr.String(), want)
				}
			}
			if !jsonOut {
				if !strings.HasPrefix(stdout.String(), "Sent message ") {
					t.Fatalf("stdout = %q, want the sent confirmation", stdout.String())
				}
				return
			}
			contentOpValidate(t, "schemas/mail/send/result.schema.json", stdout.String())
			var result map[string]any
			if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
				t.Fatalf("decoding %q: %v", stdout.String(), err)
			}
			if _, ok := result["recipient"]; ok {
				t.Fatalf("stdout = %s, want no recipient after a failed lookup", stdout.String())
			}
		})
	}
}

func TestCmdMailSendNoRecipientReportForHumanAllOrDedup(t *testing.T) {
	calls := 0
	original := mailRecipientDescriberFor
	t.Cleanup(func() { mailRecipientDescriberFor = original })
	mailRecipientDescriberFor = func(*session.Store) mailRecipientDescriber {
		return func(address string) (session.MailboxRecipient, error) {
			calls++
			return asleepRecipient(address)
		}
	}
	assertNoReport := func(t *testing.T, stdout, stderr string) {
		t.Helper()
		if calls != 0 {
			t.Fatalf("recipient lookups = %d, want 0", calls)
		}
		if strings.Contains(stderr, "warning: recipient") || strings.Contains(stderr, "state of recipient") {
			t.Fatalf("stderr = %q, want no recipient warning", stderr)
		}
		if strings.Contains(stdout, `"recipient"`) {
			t.Fatalf("stdout = %q, want no recipient field", stdout)
		}
	}

	t.Run("human", func(t *testing.T) {
		calls = 0
		newMailRecipientCity(t, string(session.StateAsleep))
		var stdout, stderr bytes.Buffer
		if code := cmdMailSendJSON([]string{"human", "body"}, false, false, "loial", "", "", "", "", true, &stdout, &stderr); code != 0 {
			t.Fatalf("cmdMailSendJSON(human) = %d, want 0; stderr=%s", code, stderr.String())
		}
		assertNoReport(t, stdout.String(), stderr.String())
	})

	t.Run("all", func(t *testing.T) {
		calls = 0
		newMailRecipientCity(t, string(session.StateAsleep))
		var stdout, stderr bytes.Buffer
		if code := cmdMailSendJSON([]string{"broadcast"}, false, true, "human", "", "", "", "", true, &stdout, &stderr); code != 0 {
			t.Fatalf("cmdMailSendJSON(--all) = %d, want 0; stderr=%s", code, stderr.String())
		}
		assertNoReport(t, stdout.String(), stderr.String())
	})

	t.Run("dedup suppressed", func(t *testing.T) {
		newMailRecipientCity(t, string(session.StateAsleep))
		var first, firstErr bytes.Buffer
		if code := cmdMailSendJSON([]string{"loial", "body"}, false, false, "human", "", "", "", "disk-warn", true, &first, &firstErr); code != 0 {
			t.Fatalf("first dedup send = %d, want 0; stderr=%s", code, firstErr.String())
		}
		if calls != 1 {
			t.Fatalf("recipient lookups after the first dedup send = %d, want 1", calls)
		}
		calls = 0
		var stdout, stderr bytes.Buffer
		if code := cmdMailSendJSON([]string{"loial", "body"}, false, false, "human", "", "", "", "disk-warn", true, &stdout, &stderr); code != 0 {
			t.Fatalf("suppressed dedup send = %d, want 0; stderr=%s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), `"already_done":true`) {
			t.Fatalf("stdout = %q, want the second send suppressed", stdout.String())
		}
		assertNoReport(t, stdout.String(), stderr.String())
	})
}

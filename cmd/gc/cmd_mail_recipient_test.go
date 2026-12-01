package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/session"
)

// mailRecipientCity is a file-store city holding three sessions of template
// loial: the holder of the bare address "loial", an asleep sibling and an
// active sibling. holderState sets the holder's persisted state; "-" leaves
// the state key off (a legacy row).
type mailRecipientCity struct {
	path   string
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
	city := mailRecipientCity{path: cityPath}
	city.holder = create(holderMeta)
	city.asleep = create(map[string]string{"session_name": "loial-w1", "template": "loial", "state": string(session.StateAsleep)})
	city.active = create(map[string]string{"session_name": "loial-w2", "template": "loial", "state": string(session.StateActive)})
	return city
}

func TestCmdMailSendWarnsWhenRecipientSessionAsleep(t *testing.T) {
	city := newMailRecipientCity(t, string(session.StateAsleep))

	var stdout, stderr bytes.Buffer
	code := cmdMailSend([]string{"loial", "body"}, false, false, "human", "", "", "", &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdMailSend() = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}

	msg := mailSendTestFindMessage(t, city.path)
	if msg.Assignee != "loial" {
		t.Fatalf("stored assignee = %q, want the holder's mailbox address loial", msg.Assignee)
	}
	if want := "Sent message " + msg.ID + " to loial\n"; stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", stdout.String(), want)
	}
	warn := stderr.String()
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

			var stdout, stderr bytes.Buffer
			code := cmdMailSend([]string{"loial", "body"}, false, false, "human", "", "", "", &stdout, &stderr)
			if code != 0 {
				t.Fatalf("cmdMailSend() = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
			}
			msg := mailSendTestFindMessage(t, city.path)
			if want := "Sent message " + msg.ID + " to loial\n"; stdout.String() != want {
				t.Fatalf("stdout = %q, want %q", stdout.String(), want)
			}
			if strings.Contains(stderr.String(), "gc mail send: warning: recipient") || strings.Contains(stderr.String(), city.holder.ID) {
				t.Fatalf("stderr = %q, want no recipient warning for holder state %q", stderr.String(), state)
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
	for _, want := range []string{"Unread mail alone does not wake it", "pass --notify to request a wake"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want it to say %q", stderr.String(), want)
		}
	}
}

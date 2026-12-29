package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/gastownhall/gascity/internal/session"
)

// hookRotateKeyEnv is set to "1" by a managed provider hook command whose
// payload's session_id is the provider's live conversation id, the id its
// resume command takes. Which providers' hooks set it is hook config data
// (internal/hooks/config); Go only reads the flag.
const hookRotateKeyEnv = "GC_HOOK_ROTATE_KEY"

// maxHookProviderSessionIDLen bounds a provider session id taken from a hook
// payload; real ids are UUID-sized.
const maxHookProviderSessionIDLen = 200

// reconcileHookSessionKey makes the session's session_key follow the provider
// conversation a prompt hook's payload names. A provider that starts a new
// conversation in the same process (Claude's /clear) writes a new transcript
// under a new id, while session_key kept the first one: reads showed the old
// conversation and a restart would resume it. Run on every prompt by an
// opted-in hook (hookRotateKeyEnv), it heals a stale key at the next prompt.
//
// It writes only for the session the hook runs in (GC_SESSION_ID), only from
// the incarnation that bead records (GC_INSTANCE_TOKEN equals its
// instance_token), and only when the id differs, fenced on that incarnation
// and the key it read (FactsHookSessionKey), through the session front door's
// Commit. It never fails the hook: a provider hook's stderr lands in the
// agent's input box, so what it did or why it skipped is written only under
// GC_DEBUG, as gc prime --hook does for its key capture.
//
// Known limit: a provider process the agent starts inside its own session
// inherits GC_SESSION_ID and GC_INSTANCE_TOKEN, and its prompts would move the
// key to its conversation until the session's own next prompt moves it back.
// The hook environment carries no signal that tells the two apart.
func reconcileHookSessionKey(input hookStdinInput, stderr io.Writer) {
	if strings.TrimSpace(os.Getenv(hookRotateKeyEnv)) != "1" {
		return
	}
	debug := func(format string, args ...any) {
		if stderr != nil && gcDebugEnabled() {
			fmt.Fprintf(stderr, "gc hook: session_key: "+format+"\n", args...) //nolint:errcheck // hook diagnostics are best effort.
		}
	}
	gcSessionID := strings.TrimSpace(os.Getenv("GC_SESSION_ID"))
	token := strings.TrimSpace(os.Getenv("GC_INSTANCE_TOKEN"))
	key := strings.TrimSpace(input.SessionID)
	switch {
	case gcSessionID == "" || token == "":
		debug("no GC_SESSION_ID or GC_INSTANCE_TOKEN; not a managed incarnation")
		return
	case !validHookProviderSessionID(key):
		debug("payload session_id %q is not a provider session id", key)
		return
	case key == gcSessionID:
		debug("payload session_id equals GC_SESSION_ID %q", gcSessionID)
		return
	}
	cityPath, err := resolveCity()
	if err != nil {
		debug("resolving city for session %q: %v", gcSessionID, err)
		return
	}
	store, err := openCityStoreAt(cityPath)
	if err != nil {
		debug("opening city store for session %q: %v", gcSessionID, err)
		return
	}
	// Same routing as gc prime --hook's key capture: the session class store,
	// so a relocated session bead is the one written.
	// A config that fails to load leaves cfg nil, which cliSessionStore
	// treats as the default routing; the store read below still decides.
	cfg, cfgErr := loadCityConfigWithoutBuiltinPackRefresh(cityPath, io.Discard)
	if cfgErr != nil {
		debug("loading city config for session %q: %v; using the default session store routing", gcSessionID, cfgErr)
	}
	sessFront := sessionFrontDoor(cliSessionStore(store, cfg, cityPath))
	info, err := sessFront.Get(gcSessionID)
	if err != nil {
		debug("%v", err)
		return
	}
	if strings.TrimSpace(info.InstanceToken) != token {
		debug("session %q is another incarnation now; not writing", gcSessionID)
		return
	}
	existing := strings.TrimSpace(info.SessionKey)
	if existing == key {
		return
	}
	// The write lands only while the row still carries the incarnation and
	// the key this read saw (FactsHookSessionKey): a restart or another key
	// write since refuses it.
	res, err := sessFront.Commit(session.Decide(info, session.FactsHookSessionKey), session.MetadataPatch{"session_key": key})
	switch {
	case err != nil:
		debug("writing session_key for session %q: %v", gcSessionID, err)
		return
	case res != session.CommitLanded:
		debug("session %q moved since the hook read it (%s); not writing", gcSessionID, res)
		return
	}
	debug("session %q now follows conversation %s (was %s)", gcSessionID, key, existing)
}

// reconcileHookSessionKeyFromPayload is reconcileHookSessionKey for a raw hook
// payload: the flag is checked before the payload is decoded, so a hook that
// did not opt in pays nothing.
func reconcileHookSessionKeyFromPayload(payload []byte, stderr io.Writer) {
	if strings.TrimSpace(os.Getenv(hookRotateKeyEnv)) != "1" || len(payload) == 0 {
		return
	}
	var input hookStdinInput
	if err := json.Unmarshal(payload, &input); err != nil {
		if stderr != nil && gcDebugEnabled() {
			fmt.Fprintf(stderr, "gc hook: session_key: decoding hook payload: %v\n", err) //nolint:errcheck // hook diagnostics are best effort.
		}
		return
	}
	reconcileHookSessionKey(input, stderr)
}

// validHookProviderSessionID reports whether id can be a provider session id:
// non-empty, bounded, and free of path separators, whitespace and control
// characters, since it names a transcript file and a resume argument.
func validHookProviderSessionID(id string) bool {
	if id == "" || len(id) > maxHookProviderSessionIDLen || id == "." || id == ".." {
		return false
	}
	return !strings.ContainsFunc(id, func(r rune) bool {
		return r == '/' || r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

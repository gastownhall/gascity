package main

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// hookCurrentSessionID is the session bead id every case in this file resolves;
// the absent-session case deliberately asks for a different one. The session
// also answers to hookCurrentSessionName and hookCurrentAlias.
const (
	hookCurrentSessionID   = "mc-sess1"
	hookCurrentSessionName = "worker-mc-sess1"
	hookCurrentAlias       = "rig/nux"
	// hookCurrentOtherIdentity names no form of the session: the agent a
	// worker hands its bead to.
	hookCurrentOtherIdentity = "rig/reviewer"
)

// hookCurrentClaim is gcg-42, the work bead the cases stamp, claimed by the
// session as `gc hook --claim` leaves it: gc.session_id names the session.
// status and assignee are then set as a case needs them.
func hookCurrentClaim(status, assignee string) beads.Bead {
	return beads.Bead{
		ID:       "gcg-42",
		Type:     "task",
		Title:    "do-work",
		Status:   status,
		Assignee: assignee,
		Metadata: map[string]string{beadmeta.SessionIDMetadataKey: hookCurrentSessionID},
	}
}

// hookCurrentBack builds a claim back-channel over one in-memory store holding
// one session bead carrying claim (empty claim ⇒ nothing stamped) and work, the
// beads a claim can name: a city whose session and work beads share a store.
func hookCurrentBack(t *testing.T, claim string, work ...beads.Bead) claimBackChannel {
	t.Helper()
	meta := map[string]string{
		"state":        string(session.StateActive),
		"session_name": hookCurrentSessionName,
		"alias":        hookCurrentAlias,
		"template":     "rig/worker",
	}
	if claim != "" {
		meta[beadmeta.CurrentClaimBeadIDMetadataKey] = claim
	}
	sessionBead := beads.Bead{
		ID:       hookCurrentSessionID,
		Type:     session.BeadType,
		Status:   "open",
		Title:    "session",
		Labels:   []string{session.LabelSession},
		Metadata: meta,
	}
	store := beads.NewMemStoreFrom(1, append([]beads.Bead{sessionBead}, work...), nil)
	return claimBackChannel{
		sessions: session.NewStore(beads.SessionStore{Store: store}),
		claimed:  store.Get,
	}
}

// TestDoHookCurrentPrintsTheStampedClaim is the primary read-back test: a session
// whose bead carries the claim stamp prints it, and --id-only prints the bare id
// so `$(gc hook current --id-only)` substitutes cleanly into a shell derivation.
func TestDoHookCurrentPrintsTheStampedClaim(t *testing.T) {
	back := hookCurrentBack(t, "gcg-42", hookCurrentClaim("in_progress", hookCurrentSessionID))

	var stdout, stderr bytes.Buffer
	if code := doHookCurrent(back, "mc-sess1", true, &stdout, &stderr); code != 0 {
		t.Fatalf("doHookCurrent(--id-only) = %d, want 0; stderr=%s", code, stderr.String())
	}
	if got := stdout.String(); got != "gcg-42\n" {
		t.Fatalf("--id-only stdout = %q, want exactly the bead id", got)
	}
	if stderr.Len() != 0 {
		t.Errorf("--id-only stderr = %q, want empty", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := doHookCurrent(back, "mc-sess1", false, &stdout, &stderr); code != 0 {
		t.Fatalf("doHookCurrent = %d, want 0; stderr=%s", code, stderr.String())
	}
	got := stdout.String()
	if !strings.HasPrefix(got, "gcg-42") || !strings.Contains(got, "mc-sess1") {
		t.Fatalf("stdout = %q, want the bead id plus the session it was claimed by", got)
	}
}

// TestDoHookCurrentExitsOneWhenNothingIsStamped is the fail-loud half of the
// contract: an unstamped session must NOT print an empty line and exit 0, or a
// caller substituting the output would silently derive an empty bead id — the
// exact fail-open the back-channel exists to close.
func TestDoHookCurrentExitsOneWhenNothingIsStamped(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := doHookCurrent(hookCurrentBack(t, ""), "mc-sess1", true, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doHookCurrent (unstamped) = %d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing printed when there is no claim", stdout.String())
	}
	if !strings.Contains(stderr.String(), "no current claim") {
		t.Errorf("stderr = %q, want a message naming the missing claim", stderr.String())
	}
}

// TestDoHookCurrentExitsOneOnAnUnreadableSession covers the store arm: an id the
// session store cannot resolve is an error, not "nothing claimed", and must not
// print a bead id.
func TestDoHookCurrentExitsOneOnAnUnreadableSession(t *testing.T) {
	var stdout, stderr bytes.Buffer
	back := hookCurrentBack(t, "gcg-42", hookCurrentClaim("in_progress", hookCurrentSessionID))
	code := doHookCurrent(back, "mc-missing", true, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doHookCurrent (absent session) = %d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing printed", stdout.String())
	}
	if !strings.Contains(stderr.String(), "gc hook current:") {
		t.Errorf("stderr = %q, want a gc hook current diagnostic", stderr.String())
	}
}

// TestDoHookCurrentRefusesAClaimThatLeftTheSession pins the hand-off: a worker
// hands its bead on with `gc bd update <bead> --status=open
// --assignee=<other>`, which passes through to bd and leaves both the stamp and
// the bead's gc.session_id naming the worker. A formula step that closes
// "its" bead through `$(gc hook current --id-only)` would then close the other
// agent's bead, so the stamp is judged against the bead and refused, saying
// why. A bead released to the queue, or claimed by another session since, has
// left the session too, and so has a closed one another session claimed
// before it closed it: a step writing to "its" bead would write to the other
// agent's.
func TestDoHookCurrentRefusesAClaimThatLeftTheSession(t *testing.T) {
	released := hookCurrentClaim("open", "")
	takenSince := hookCurrentClaim("in_progress", hookCurrentSessionID)
	takenSince.Metadata[beadmeta.SessionIDMetadataKey] = "mc-sess2"
	closedByItsNewHolder := hookCurrentClaim("closed", hookCurrentOtherIdentity)
	closedByItsNewHolder.Metadata[beadmeta.SessionIDMetadataKey] = "mc-sess2"
	for _, tc := range []struct {
		name string
		work beads.Bead
		why  string
	}{
		{name: "handed to another identity, open", work: hookCurrentClaim("open", hookCurrentOtherIdentity), why: "assigned to " + hookCurrentOtherIdentity},
		{name: "handed to another identity, in progress", work: hookCurrentClaim("in_progress", hookCurrentOtherIdentity), why: "assigned to " + hookCurrentOtherIdentity},
		{name: "released to the queue", work: released, why: "released to the queue"},
		{name: "claimed by another session since", work: takenSince, why: "session mc-sess2 has claimed it since"},
		{name: "handed on, then claimed and closed by another session", work: closedByItsNewHolder, why: "session mc-sess2 has claimed it since"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, idOnly := range []bool{true, false} {
				var stdout, stderr bytes.Buffer
				if code := doHookCurrent(hookCurrentBack(t, "gcg-42", tc.work), hookCurrentSessionID, idOnly, &stdout, &stderr); code != 1 {
					t.Fatalf("doHookCurrent(id-only=%v) = %d, want 1; stdout=%q", idOnly, code, stdout.String())
				}
				if stdout.Len() != 0 {
					t.Errorf("stdout = %q, want no bead id for a claim that left the session", stdout.String())
				}
				if msg := stderr.String(); !strings.Contains(msg, "gcg-42 is no longer session mc-sess1's claim") || !strings.Contains(msg, tc.why) {
					t.Errorf("stderr = %q, want it to name the bead, the session and why (%q)", msg, tc.why)
				}
			}
		})
	}
}

// TestDoHookCurrentPrintsAClaimUnderEachOwnIdentity: every form the session
// answers to is still its own claim, open or in progress, and so is an in
// progress claim with no assignee. The pool template counts: an earlier build
// recorded claims under it.
func TestDoHookCurrentPrintsAClaimUnderEachOwnIdentity(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", Dir: "rig", MaxActiveSessions: intPtr(4)}}}
	for _, tc := range []struct {
		name     string
		status   string
		assignee string
	}{
		{name: "session bead id", status: "in_progress", assignee: hookCurrentSessionID},
		{name: "session name", status: "in_progress", assignee: hookCurrentSessionName},
		{name: "alias", status: "in_progress", assignee: hookCurrentAlias},
		{name: "alias, left open", status: "open", assignee: hookCurrentAlias},
		{name: "pool template", status: "in_progress", assignee: "rig/worker"},
		{name: "no assignee, in progress", status: "in_progress"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			back := hookCurrentBack(t, "gcg-42", hookCurrentClaim(tc.status, tc.assignee))
			back.cfg = cfg
			var stdout, stderr bytes.Buffer
			if code := doHookCurrent(back, hookCurrentSessionID, true, &stdout, &stderr); code != 0 {
				t.Fatalf("doHookCurrent = %d, want 0 for assignee %q; stderr=%s", code, tc.assignee, stderr.String())
			}
			if got := stdout.String(); got != "gcg-42\n" {
				t.Fatalf("stdout = %q, want the claim", got)
			}
		})
	}
}

// TestDoHookCurrentPrintsAClosedClaim: a closed claim is finished, not taken,
// and is printed whoever it was last assigned to, while its gc.session_id
// still names the session (one another session claimed before it closed is
// refused: TestDoHookCurrentRefusesAClaimThatLeftTheSession). A step that runs
// after the close (a drain step naming its workflow root from the claim, say)
// still reads it, as it did before the stamp was judged against the bead.
func TestDoHookCurrentPrintsAClosedClaim(t *testing.T) {
	for _, assignee := range []string{"", hookCurrentSessionID, hookCurrentOtherIdentity} {
		t.Run("assignee="+assignee, func(t *testing.T) {
			back := hookCurrentBack(t, "gcg-42", hookCurrentClaim("closed", assignee))
			var stdout, stderr bytes.Buffer
			if code := doHookCurrent(back, hookCurrentSessionID, true, &stdout, &stderr); code != 0 {
				t.Fatalf("doHookCurrent = %d, want 0 for a closed claim; stderr=%s", code, stderr.String())
			}
			if got := stdout.String(); got != "gcg-42\n" {
				t.Fatalf("stdout = %q, want the closed claim", got)
			}
		})
	}
}

// TestDoHookCurrentExitsOneWhenTheClaimCannotBeRead: a stamp is printed only
// once its bead is read, so a claim no store holds, or one whose read fails, is
// an exit 1 naming it and never a printed id.
func TestDoHookCurrentExitsOneWhenTheClaimCannotBeRead(t *testing.T) {
	t.Run("in no store", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := doHookCurrent(hookCurrentBack(t, "gcg-42"), hookCurrentSessionID, true, &stdout, &stderr); code != 1 {
			t.Fatalf("doHookCurrent = %d, want 1 for a claim no store holds", code)
		}
		if stdout.Len() != 0 || !strings.Contains(stderr.String(), "gcg-42 is in no store") {
			t.Fatalf("stdout = %q, stderr = %q; want no output and a message naming the missing claim", stdout.String(), stderr.String())
		}
	})
	t.Run("read fails", func(t *testing.T) {
		back := hookCurrentBack(t, "gcg-42", hookCurrentClaim("in_progress", hookCurrentSessionID))
		back.claimed = func(string) (beads.Bead, error) { return beads.Bead{}, errors.New("rig store unreachable") }
		var stdout, stderr bytes.Buffer
		if code := doHookCurrent(back, hookCurrentSessionID, true, &stdout, &stderr); code != 1 {
			t.Fatalf("doHookCurrent = %d, want 1 when the claim cannot be read", code)
		}
		if stdout.Len() != 0 || !strings.Contains(stderr.String(), "rig store unreachable") {
			t.Fatalf("stdout = %q, stderr = %q; want no output and the read error", stdout.String(), stderr.String())
		}
	})
}

// hookCurrentCommonNameBack is hookCurrentBack for a session whose row names
// its agent only in common_name, as an older row does: no field of the row
// holds the agent's qualified name, rig/worker, and only the city config
// resolves the row to it (claimOwnAssignees). The row's stamp names work.
func hookCurrentCommonNameBack(t *testing.T, work beads.Bead) claimBackChannel {
	t.Helper()
	sessionBead := beads.Bead{
		ID:     hookCurrentSessionID,
		Type:   session.BeadType,
		Status: "open",
		Title:  "session",
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"state":                                string(session.StateActive),
			"common_name":                          "rig/worker",
			beadmeta.CurrentClaimBeadIDMetadataKey: work.ID,
		},
	}
	store := beads.NewMemStoreFrom(1, []beads.Bead{sessionBead, work}, nil)
	return claimBackChannel{
		sessions: session.NewStore(beads.SessionStore{Store: store}),
		claimed:  store.Get,
	}
}

// TestDoHookCurrentNamesTheConfigThatDidNotLoad: the city config names some of
// the forms a session answers to (here the agent its row names only in
// common_name), so while it does not load, a claim assigned to a name none of
// the other forms match cannot be told from a hand-off. gc hook current still
// exits 1, but says it cannot tell and names the config error, instead of
// calling the claim someone else's. A claim under a form the row itself
// holds, and one its status or gc.session_id ended, is judged as without the
// error.
func TestDoHookCurrentNamesTheConfigThatDidNotLoad(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{{Name: "worker", Dir: "rig", MaxActiveSessions: intPtr(4)}}}
	cfgErr := errors.New("city.toml: expected '=' after a key")
	underTheConfigForm := hookCurrentClaim("in_progress", "rig/worker")

	t.Run("loaded, the config form is the session's", func(t *testing.T) {
		back := hookCurrentCommonNameBack(t, underTheConfigForm)
		back.cfg = cfg
		var stdout, stderr bytes.Buffer
		if code := doHookCurrent(back, hookCurrentSessionID, true, &stdout, &stderr); code != 0 || stdout.String() != "gcg-42\n" {
			t.Fatalf("code=%d stdout=%q stderr=%q, want exit 0 printing gcg-42", code, stdout.String(), stderr.String())
		}
	})
	t.Run("not loaded, a claim under the config form names the error", func(t *testing.T) {
		back := hookCurrentCommonNameBack(t, underTheConfigForm)
		back.cfgErr = cfgErr
		var stdout, stderr bytes.Buffer
		if code := doHookCurrent(back, hookCurrentSessionID, true, &stdout, &stderr); code != 1 || stdout.Len() != 0 {
			t.Fatalf("code=%d stdout=%q, want exit 1 and no output", code, stdout.String())
		}
		msg := stderr.String()
		for _, want := range []string{"cannot tell whether gcg-42 is still session mc-sess1's claim", "assigned to rig/worker", cfgErr.Error()} {
			if !strings.Contains(msg, want) {
				t.Errorf("stderr = %q, want it to say %q", msg, want)
			}
		}
		if strings.Contains(msg, "none of this session's identities") {
			t.Errorf("stderr = %q, want no verdict that the claim is someone else's while the config is unread", msg)
		}
	})
	t.Run("not loaded, a claim under the session's bead id prints", func(t *testing.T) {
		back := hookCurrentCommonNameBack(t, hookCurrentClaim("in_progress", hookCurrentSessionID))
		back.cfgErr = cfgErr
		var stdout, stderr bytes.Buffer
		if code := doHookCurrent(back, hookCurrentSessionID, true, &stdout, &stderr); code != 0 || stdout.String() != "gcg-42\n" {
			t.Fatalf("code=%d stdout=%q stderr=%q, want exit 0 printing gcg-42", code, stdout.String(), stderr.String())
		}
	})
	t.Run("not loaded, a released claim is refused as released", func(t *testing.T) {
		back := hookCurrentCommonNameBack(t, hookCurrentClaim("open", ""))
		back.cfgErr = cfgErr
		var stdout, stderr bytes.Buffer
		if code := doHookCurrent(back, hookCurrentSessionID, true, &stdout, &stderr); code != 1 || stdout.Len() != 0 {
			t.Fatalf("code=%d stdout=%q, want exit 1 and no output", code, stdout.String())
		}
		if msg := stderr.String(); !strings.Contains(msg, "released to the queue") || strings.Contains(msg, cfgErr.Error()) {
			t.Errorf("stderr = %q, want the release named and not the config error, which cannot change it", msg)
		}
	})
}

// TestCmdHookCurrentRequiresASessionIdentity pins the env arm: outside a session
// there is no bead to read, so the command refuses instead of reporting an empty
// claim, and never opens a store.
func TestCmdHookCurrentRequiresASessionIdentity(t *testing.T) {
	t.Setenv("GC_SESSION_ID", "")
	opened := false
	restore := hookCurrentBackChannel
	t.Cleanup(func() { hookCurrentBackChannel = restore })
	hookCurrentBackChannel = func() (claimBackChannel, error) {
		opened = true
		return claimBackChannel{}, errors.New("must not be reached")
	}

	var stdout, stderr bytes.Buffer
	if code := cmdHookCurrent(true, &stdout, &stderr); code != 1 {
		t.Fatalf("cmdHookCurrent (no GC_SESSION_ID) = %d, want 1", code)
	}
	if opened {
		t.Error("cmdHookCurrent opened the session store without a session identity")
	}
	if !strings.Contains(stderr.String(), "no session identity") {
		t.Errorf("stderr = %q, want the missing-identity message", stderr.String())
	}
}

// TestCmdHookCurrentReadsTheCallingSessionFromEnv proves the command resolves the
// CALLING session from GC_SESSION_ID — the same variable the claim path stamped
// under — rather than any other identity variable.
func TestCmdHookCurrentReadsTheCallingSessionFromEnv(t *testing.T) {
	t.Setenv("GC_SESSION_ID", "mc-sess1")
	restore := hookCurrentBackChannel
	t.Cleanup(func() { hookCurrentBackChannel = restore })
	hookCurrentBackChannel = func() (claimBackChannel, error) {
		return hookCurrentBack(t, "gcg-42", hookCurrentClaim("in_progress", hookCurrentSessionID)), nil
	}

	var stdout, stderr bytes.Buffer
	if code := cmdHookCurrent(true, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdHookCurrent = %d, want 0; stderr=%s", code, stderr.String())
	}
	if got := stdout.String(); got != "gcg-42\n" {
		t.Fatalf("stdout = %q, want gcg-42", got)
	}
}

// TestCmdHookCurrentJudgesTheStampInACityOnDisk runs the command through its
// real back-channel (openClaimBackChannel) against a city on disk: the stamp
// the claim protocol writes is printed while the session holds the bead, and
// refused once the bead is handed to another identity the way `gc bd update
// <bead> --status=open --assignee=<other>` hands it on, which leaves the
// stamp and the bead's gc.session_id as they were. Each run composes the city
// config once: the store open, the session front door and the claim's read
// share that load.
//
// Not parallel: composedCityConfigLoads is process-wide.
func TestCmdHookCurrentJudgesTheStampInACityOnDisk(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_BEADS", "file")
	cityDir := writeFenceTestCity(t)
	sessionID := newFenceSessionBead(t, cityDir, session.StateActive, "live-token")
	work := mustOpenCityStore(t, cityDir)
	claim, err := work.Create(beads.Bead{Title: "claimed step", Type: "task"})
	if err != nil {
		t.Fatalf("create the claimed bead: %v", err)
	}
	inProgress := "in_progress"
	if err := work.Update(claim.ID, beads.UpdateOpts{Status: &inProgress, Assignee: &sessionID}); err != nil {
		t.Fatalf("claim the bead: %v", err)
	}
	if err := work.SetMetadata(claim.ID, beadmeta.SessionIDMetadataKey, sessionID); err != nil {
		t.Fatalf("stamp the bead's gc.session_id: %v", err)
	}
	cfg, err := loadCityConfig(cityDir, io.Discard)
	if err != nil {
		t.Fatalf("load city config: %v", err)
	}
	if err := newHookCity(cityDir, cfg).claimOps().StampSessionClaim(sessionID, claim.ID); err != nil {
		t.Fatalf("StampSessionClaim: %v", err)
	}
	t.Setenv("GC_CITY", cityDir)
	t.Setenv("GC_SESSION_ID", sessionID)
	run := func() (code int, stdout, stderr string) {
		t.Helper()
		var out, errOut bytes.Buffer
		before := composedCityConfigLoads.Load()
		code = cmdHookCurrent(true, &out, &errOut)
		if loads := composedCityConfigLoads.Load() - before; loads != 1 {
			t.Errorf("gc hook current composed the city config %d times, want 1", loads)
		}
		return code, out.String(), errOut.String()
	}

	if code, stdout, stderr := run(); code != 0 || stdout != claim.ID+"\n" {
		t.Fatalf("held claim: code=%d stdout=%q stderr=%q, want exit 0 printing %s", code, stdout, stderr, claim.ID)
	}

	open, other := "open", hookCurrentOtherIdentity
	if err := work.Update(claim.ID, beads.UpdateOpts{Status: &open, Assignee: &other}); err != nil {
		t.Fatalf("hand the bead on: %v", err)
	}
	code, stdout, stderr := run()
	if code != 1 || stdout != "" {
		t.Fatalf("handed-off claim: code=%d stdout=%q stderr=%q, want exit 1 and no output", code, stdout, stderr)
	}
	for _, want := range []string{claim.ID + " is no longer session " + sessionID + "'s claim", "assigned to " + other} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr = %q, want it to say %q", stderr, want)
		}
	}
}

// TestHookCurrentIsWiredIntoTheHookCommandFamily proves the subcommand is
// reachable as `gc hook current` with an --id-only flag; a helper that only the
// formula calls is worthless if the CLI never registers it.
func TestHookCurrentIsWiredIntoTheHookCommandFamily(t *testing.T) {
	var stdout, stderr bytes.Buffer
	hook := newHookCmd(&stdout, &stderr)
	sub, _, err := hook.Find([]string{"current"})
	if err != nil || sub == nil || sub.Name() != "current" {
		t.Fatalf("gc hook current not registered: sub=%v err=%v", sub, err)
	}
	if sub.Flags().Lookup("id-only") == nil {
		t.Error("gc hook current has no --id-only flag")
	}
	if sub.Args == nil {
		t.Error("gc hook current accepts arbitrary args; it is scoped to the calling session")
	}
}

// TestHookCurrentDocIdiomPrefersClaimOverTriggerHint pins the documented close
// idiom in the Long help text: it must resolve to the session's own claim
// before ever consulting $GC_TRIGGER_BEAD_ID. That variable is frozen in the
// process environment at exec and is frequently a foreign bead on named
// singleton sessions (mayor, deacon) that also carry it — a step following
// the old chain would close someone else's work. This guards the doc text
// against silently regressing back to preferring the frozen hint.
func TestHookCurrentDocIdiomPrefersClaimOverTriggerHint(t *testing.T) {
	long := newHookCurrentCmd(io.Discard, io.Discard).Long
	if !strings.Contains(long, `BEAD_ID="${GC_BEAD_ID:-$(gc hook current --id-only)}"`) {
		t.Errorf("documented idiom does not prefer the authoritative claim; got:\n%s", long)
	}
	if strings.Contains(long, "${GC_TRIGGER_BEAD_ID:-$(gc hook current") {
		t.Error("documented idiom still consults the frozen GC_TRIGGER_BEAD_ID hint before the claim")
	}
}

// TestHookCurrentDocNamesNoTriggerEnv pins that the Long help text no longer
// documents $GC_TRIGGER_BEAD_ID: no session shell carries a trigger id
// (#5738), so the help must not describe one as present on any seat.
func TestHookCurrentDocNamesNoTriggerEnv(t *testing.T) {
	long := newHookCurrentCmd(io.Discard, io.Discard).Long
	if strings.Contains(long, "GC_TRIGGER_") {
		t.Errorf("help text still documents a GC_TRIGGER_* shell variable; got:\n%s", long)
	}
}

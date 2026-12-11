package session

import (
	"errors"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/processenv"
	"github.com/gastownhall/gascity/internal/runtime"
)

type failingMetaProvider struct {
	runtime.Provider
	failKey string
}

func (p failingMetaProvider) SetMeta(name, key, value string) error {
	if key == p.failKey {
		return errors.New("set denied")
	}
	return p.Provider.SetMeta(name, key, value)
}

func TestRuntimeEnvWithSessionContextAlignsAgentAndBeadsActor(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		alias                string
		configuredIdentity   string
		sessionName          string
		persistedSessionName string
		origin               string
		want                 string
	}{
		{name: "canonical alias", alias: "rig/worker", sessionName: "rig--worker", persistedSessionName: "rig--worker", origin: "ephemeral", want: "rig/worker"},
		{name: "configured named identity fallback", configuredIdentity: "rig/worker", sessionName: "rig--worker", persistedSessionName: "rig--worker", origin: "ephemeral", want: "rig/worker"},
		{name: "unaliased pool-managed session claims under its bead id, not the reusable session name", sessionName: "rig--worker", persistedSessionName: "rig--worker", origin: "ephemeral", want: "session-id"},
		{name: "bead id fallback", sessionName: "s-session-id", origin: "ephemeral", want: "session-id"},
		// The origin is a table field because it SELECTS the branch: only an
		// ephemeral/pool-managed session claims under its bead ID. An unaliased
		// manual session still owns work under its persisted session_name, and
		// with every row pinned to "ephemeral" no row could say so — leaving
		// AssigneeIdentifier's session_name arm assertion-free.
		{name: "unaliased manual session keeps its persisted session name", sessionName: "rig--worker", persistedSessionName: "rig--worker", origin: "manual", want: "rig--worker"},
		{name: "aliased manual session still leads with the alias", alias: "rig/worker", sessionName: "rig--worker", persistedSessionName: "rig--worker", origin: "manual", want: "rig/worker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := Info{
				ID:                      "session-id",
				SessionName:             tc.sessionName,
				SessionNameMetadata:     tc.persistedSessionName,
				Alias:                   tc.alias,
				ConfiguredNamedIdentity: tc.configuredIdentity,
				Template:                "rig/template",
				SessionOrigin:           tc.origin,
			}
			env := RuntimeEnvWithSessionContext(
				info,
				DefaultGeneration,
				DefaultContinuationEpoch,
				"instance-token",
			)

			if got := env["GC_SESSION_NAME"]; got != tc.sessionName {
				t.Fatalf("GC_SESSION_NAME = %q, want %q", got, tc.sessionName)
			}
			for _, key := range []string{"GC_AGENT", "BEADS_ACTOR"} {
				if got := env[key]; got != tc.want {
					t.Fatalf("%s = %q, want %q", key, got, tc.want)
				}
			}
			if got := AssigneeIdentifier(info); got != env["BEADS_ACTOR"] {
				t.Fatalf("AssigneeIdentifier = %q, BEADS_ACTOR = %q", got, env["BEADS_ACTOR"])
			}
		})
	}
}

func TestSyncRuntimeAliasAlignsOwnershipMetadata(t *testing.T) {
	sp := runtime.NewFake()
	assertMeta := func(sessionName, key, want string) {
		t.Helper()
		got, err := sp.GetMeta(sessionName, key)
		if err != nil {
			t.Fatalf("GetMeta(%s): %v", key, err)
		}
		if got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}

	info := Info{ID: "session-id", SessionName: "rig--worker", SessionNameMetadata: "rig--worker", Alias: "rig/worker"}
	if err := SyncRuntimeAlias(sp, info); err != nil {
		t.Fatalf("SyncRuntimeAlias(set): %v", err)
	}
	for _, key := range []string{"GC_ALIAS", "GC_AGENT", "BEADS_ACTOR"} {
		assertMeta(info.SessionName, key, "rig/worker")
	}

	info.Alias = ""
	if err := SyncRuntimeAlias(sp, info); err != nil {
		t.Fatalf("SyncRuntimeAlias(clear): %v", err)
	}
	assertMeta(info.SessionName, "GC_ALIAS", "")
	for _, key := range []string{"GC_AGENT", "BEADS_ACTOR"} {
		assertMeta(info.SessionName, key, "rig--worker")
	}

	repairInfo := Info{ID: "repair-id", SessionName: "s-repair-id"}
	if err := SyncRuntimeAlias(sp, repairInfo); err != nil {
		t.Fatalf("SyncRuntimeAlias(repair): %v", err)
	}
	assertMeta(repairInfo.SessionName, "GC_ALIAS", "")
	for _, key := range []string{"GC_AGENT", "BEADS_ACTOR"} {
		assertMeta(repairInfo.SessionName, key, "repair-id")
	}
}

func TestSyncRuntimeAliasRollsBackOnPartialFailure(t *testing.T) {
	base := runtime.NewFake()
	for _, key := range []string{"GC_ALIAS", "GC_AGENT", "BEADS_ACTOR"} {
		if err := base.SetMeta("rig--worker", key, "old-alias"); err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
	}
	sp := failingMetaProvider{Provider: base, failKey: "BEADS_ACTOR"}
	info := Info{ID: "session-id", SessionName: "rig--worker", SessionNameMetadata: "rig--worker", Alias: "new-alias"}

	if err := SyncRuntimeAlias(sp, info); err == nil {
		t.Fatal("SyncRuntimeAlias() error = nil, want BEADS_ACTOR failure")
	}
	for _, key := range []string{"GC_ALIAS", "GC_AGENT", "BEADS_ACTOR"} {
		got, err := base.GetMeta("rig--worker", key)
		if err != nil {
			t.Fatalf("GetMeta(%s): %v", key, err)
		}
		if got != "old-alias" {
			t.Fatalf("%s after rollback = %q, want old-alias", key, got)
		}
	}
}

// TestRuntimeEnvWithSessionContextProjectsClaimsRoutedWork: a row the
// configured-agent API stamped claims_routed_work=true starts with
// GC_CLAIMS_ROUTED_WORK=true, whatever origin the controller has since given
// it (SESSION-RECON-015). Every other row starts with the variable set and
// empty, so a value inherited from the environment that started the runtime
// never admits it to the work query's routed tier.
func TestRuntimeEnvWithSessionContextProjectsClaimsRoutedWork(t *testing.T) {
	for _, tc := range []struct {
		name string
		meta map[string]string
		want string
	}{
		{name: "marked, reclassified manual", meta: map[string]string{"session_origin": "manual", ClaimsRoutedWorkMetadataKey: "true"}, want: "true"},
		{name: "marked with padding, still ephemeral", meta: map[string]string{"session_origin": "ephemeral", ClaimsRoutedWorkMetadataKey: " true "}, want: "true"},
		{name: "unmarked manual", meta: map[string]string{"session_origin": "manual"}},
		{name: "marker false", meta: map[string]string{"session_origin": "manual", ClaimsRoutedWorkMetadataKey: "false"}},
		{name: "named", meta: map[string]string{"session_origin": "named"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := infoFromPersistedBead(beads.Bead{ID: "session-id", Metadata: tc.meta})
			env := RuntimeEnvWithSessionContext(info, DefaultGeneration, DefaultContinuationEpoch, "instance-token")
			if got, ok := env[ClaimsRoutedWorkEnv]; !ok || got != tc.want {
				t.Fatalf("%s = %q (set %v), want %q and set", ClaimsRoutedWorkEnv, got, ok, tc.want)
			}
		})
	}
}

// TestClaimsRoutedWorkEnvIsAWorkAdmissionKey: the empty pin an unmarked row
// gets withholds the routed work the origin gate admits a marked session to,
// so a runtime that relaunches a session in place must keep it durable. tmux
// does that for processenv.WorkAdmissionEnvKeys (it marks the key removed in
// the session env), which must therefore name ClaimsRoutedWorkEnv.
func TestClaimsRoutedWorkEnvIsAWorkAdmissionKey(t *testing.T) {
	if !processenv.IsWorkAdmissionEnv(ClaimsRoutedWorkEnv) {
		t.Fatalf("processenv.IsWorkAdmissionEnv(%q) = false; a tmux relaunch of an unmarked session would inherit a marked session's value", ClaimsRoutedWorkEnv)
	}
}

package main

import (
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// TestPoolMemberInfoMatchesCollapsedSingletonPredicate pins the session
// package's pool-membership predicate (which the API and `gc session list
// --json` share) to cmd/gc's isCollapsedCanonicalSingletonPoolBead. The
// session package keeps private copies of the pool runtime-name helpers
// because the allocator's //gc:pure decide cannot call into it, so a change
// to either side that the other does not follow fails here.
//
// Kills: the two predicates drifting apart, so `pool_managed` disagrees with
// the reconciler about which rows are pool seats.
func TestPoolMemberInfoMatchesCollapsedSingletonPredicate(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "single", MaxActiveSessions: intPtr(1)},
			{Name: "free", MaxActiveSessions: intPtr(1)},
			{Name: "multi", MaxActiveSessions: intPtr(3)},
			{Name: "bounded", MaxActiveSessions: intPtr(1), Namepool: "names.txt"},
		},
		NamedSessions: []config.NamedSession{{Template: "single", Mode: "on_demand"}},
	}
	for _, tc := range []struct {
		name     string
		template string
		session  string
		want     bool
	}{
		{name: "bead-scoped pool name", template: "single", session: PoolSessionName("single", "gc-1"), want: true},
		{name: "step-aside name", template: "single", session: "single-pool", want: true},
		{name: "reserved named runtime name", template: "single", session: "single"},
		{name: "unrelated name", template: "single", session: "other-gc-1"},
		{name: "empty name", template: "single"},
		{name: "singleton without a named session keeps bare name", template: "free", session: "free"},
		{name: "singleton without a named session, bead name", template: "free", session: PoolSessionName("free", "gc-1"), want: true},
		{name: "multi-session agent never collapses", template: "multi", session: PoolSessionName("multi", "gc-1")},
		{name: "namepool agent never collapses", template: "bounded", session: PoolSessionName("bounded", "gc-1")},
		{name: "unknown template", template: "ghost", session: PoolSessionName("ghost", "gc-1")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bead := beads.Bead{ID: "gc-1", Metadata: map[string]string{"template": tc.template, "session_name": tc.session}}
			info := session.Info{ID: "gc-1", Template: tc.template, SessionName: tc.session, SessionNameMetadata: tc.session, SessionOrigin: "named", ConfiguredNamedSession: true}
			if got := isCollapsedCanonicalSingletonPoolBead(cfg, bead); got != tc.want {
				t.Fatalf("isCollapsedCanonicalSingletonPoolBead = %v, want %v", got, tc.want)
			}
			if got := session.PoolMemberInfo(info, cfg); got != tc.want {
				t.Errorf("session.PoolMemberInfo = %v, want %v (the cmd/gc predicate agrees on %v)", got, tc.want, tc.want)
			}
		})
	}
}

// TestPoolMemberInfoMatchesPoolManagedSessionInfo pins the session package's
// markers to isPoolManagedSessionInfo for rows with no config to consult.
//
// Kills: a marker (pool_managed, pool_slot, ephemeral origin, a slot-shaped
// name) counted by one predicate and not the other.
func TestPoolMemberInfoMatchesPoolManagedSessionInfo(t *testing.T) {
	for _, info := range []session.Info{
		{},
		{PoolManaged: true},
		{PoolSlot: "2"},
		{SessionOrigin: "ephemeral"},
		{SessionOrigin: "named", ConfiguredNamedSession: true},
		{SessionOrigin: "manual"},
		{SessionOrigin: "named", PoolManaged: true},
		{ManualSessionMetadata: "true"},
		{DependencyOnly: true},
		{Template: "worker", AgentName: "worker-3"},
		{Template: "worker", SessionNameMetadata: "worker-gc-4"},
		{Template: "worker", SessionNameMetadata: "worker"},
		{ConfiguredNamedSession: true, Template: "worker", AgentName: "worker-3"},
	} {
		name := strings.TrimSpace(info.Template + "/" + info.AgentName + "/" + info.SessionNameMetadata + "/" + info.SessionOrigin)
		t.Run(name, func(t *testing.T) {
			if got, want := session.PoolMemberInfo(info, nil), isPoolManagedSessionInfo(info); got != want {
				t.Errorf("session.PoolMemberInfo = %v, isPoolManagedSessionInfo = %v", got, want)
			}
		})
	}
}

// TestPoolMemberInfoWithoutConfigRecognizesBeadScopedName pins the one case
// the session package decides without a config: a row that kept its
// bead-ID-scoped pool runtime name is a pool seat, and a named row on the
// reserved name is not.
//
// Kills: a config-less city (one whose config cannot load) reporting every
// collapsed singleton pool seat as a named session.
func TestPoolMemberInfoWithoutConfigRecognizesBeadScopedName(t *testing.T) {
	for _, tc := range []struct {
		name    string
		session string
		want    bool
	}{
		{name: "bead-scoped pool name", session: PoolSessionName("worker", "gc-1"), want: true},
		{name: "reserved named runtime name", session: "worker"},
		{name: "another row's pool name", session: PoolSessionName("worker", "gc-2")},
		{name: "no recorded name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := session.Info{ID: "gc-1", Template: "worker", SessionName: tc.session, SessionNameMetadata: tc.session, SessionOrigin: "named", ConfiguredNamedSession: true}
			if got := session.PoolMemberInfo(info, nil); got != tc.want {
				t.Errorf("session.PoolMemberInfo(nil cfg) = %v, want %v", got, tc.want)
			}
		})
	}
}

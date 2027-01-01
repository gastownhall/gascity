package main

import (
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// identityBefore is how cmdHook assembled a claim's identity before
// hookSessionIdentity: it wrote the session's values into overrides, then read
// them back out of it.
func identityBefore(a *config.Agent, sessionTemplateContext bool, fenced *session.Info, agentForQuery, resolvedAgentName, sessionForQuery string, getenv func(string) string, overrides map[string]string) hookClaimant {
	collapsedIdentity := ""
	runtimeAlias := ""
	if sessionTemplateContext {
		overrides["GC_ALIAS"] = getenv("GC_ALIAS")
		runtimeAlias = overrides["GC_ALIAS"]
		if collapsedIdentity = hookClaimCollapsedIdentity(a, fenced, overrides["GC_ALIAS"]); collapsedIdentity != "" {
			overrides["GC_ALIAS"] = collapsedIdentity
		}
		overrides["GC_SESSION_ID"] = getenv("GC_SESSION_ID")
		overrides["GC_SESSION_ORIGIN"] = getenv("GC_SESSION_ORIGIN")
		overrides["GC_TEMPLATE"] = getenv("GC_TEMPLATE")
	} else {
		overrides["GC_ALIAS"] = resolvedAgentName
		runtimeAlias = resolvedAgentName
		overrides["GC_SESSION_ID"] = ""
		overrides["GC_SESSION_ORIGIN"] = ""
		overrides["GC_TEMPLATE"] = ""
	}
	sessionID := strings.TrimSpace(overrides["GC_SESSION_ID"])
	sessionName := strings.TrimSpace(sessionForQuery)
	alias := strings.TrimSpace(runtimeAlias)
	assignee := hookClaimAssigneeIdentity(alias, sessionID, agentForQuery, resolvedAgentName, sessionName, overrides["GC_SESSION_ORIGIN"])
	return hookClaimant{
		sessionID:  sessionID,
		assignee:   assignee,
		identities: hookClaimIdentityCandidates(assignee, sessionID, sessionName, alias, agentForQuery, collapsedIdentity),
		routes:     hookClaimRouteTargets(hookClaimPrimaryRouteTarget(a), resolvedAgentName, strings.TrimSpace(overrides["GC_TEMPLATE"])),
	}
}

// TestHookSessionIdentityKeysTheMemoAsBefore: reading the session's identity
// from its sources, instead of back out of the work query's overrides (which
// also carry the store's credentials), changes nothing. For every kind of
// session the overrides written, who the claim is recorded and matched as,
// and so the memo key of a read past withheld rows, are what cmdHook computed
// before.
func TestHookSessionIdentityKeysTheMemoAsBefore(t *testing.T) {
	worker := config.Agent{Name: "worker", Dir: "rig", MaxActiveSessions: intPtr(4)}
	singleton := config.Agent{Name: "worker", Dir: "rig", MaxActiveSessions: intPtr(1)}
	for _, tc := range []struct {
		name                   string
		agent                  config.Agent
		sessionTemplateContext bool
		fenced                 *session.Info
		agentForQuery          string
		sessionForQuery        string
		env                    map[string]string
		wantCollapsed          bool
	}{
		{name: "a command line outside any session", agent: worker, agentForQuery: "rig/worker", sessionForQuery: "rig--worker"},
		{name: "a pool session", agent: worker, sessionTemplateContext: true, agentForQuery: "rig--worker-gc-s1", sessionForQuery: "rig--worker-gc-s1", env: map[string]string{
			"GC_SESSION_ID": "gc-s1", "GC_SESSION_NAME": "rig--worker-gc-s1", "GC_SESSION_ORIGIN": "ephemeral", "GC_TEMPLATE": "rig/worker",
		}},
		{name: "a named session", agent: worker, sessionTemplateContext: true, agentForQuery: "rig/mayor", sessionForQuery: "rig--mayor", env: map[string]string{
			"GC_ALIAS": "rig/mayor", "GC_SESSION_ID": "gc-s2", "GC_SESSION_NAME": "rig--mayor", "GC_SESSION_ORIGIN": "named", "GC_TEMPLATE": "rig/worker",
		}},
		{name: "a manual session", agent: worker, sessionTemplateContext: true, agentForQuery: "olivia", sessionForQuery: "olivia", env: map[string]string{
			"GC_SESSION_ID": "gc-s3", "GC_SESSION_NAME": "olivia", "GC_SESSION_ORIGIN": "manual",
		}},
		{name: "a collapsed single-slot session", agent: singleton, sessionTemplateContext: true, fenced: &session.Info{Alias: "rig/worker"}, agentForQuery: "rig/worker-1", sessionForQuery: "rig--worker-1", env: map[string]string{
			"GC_ALIAS": "rig/worker-1", "GC_SESSION_ID": "gc-s4", "GC_SESSION_NAME": "rig--worker-1", "GC_SESSION_ORIGIN": "ephemeral", "GC_TEMPLATE": "rig/worker",
		}, wantCollapsed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			getenv := func(key string) string { return tc.env[key] }
			resolved := tc.agent.QualifiedName()
			credentials := map[string]string{"BEADS_DOLT_PASSWORD": "a-secret", "GC_DOLT_PASSWORD": "a-secret", "BEADS_DIR": "/city/rig/.beads"}

			beforeOverrides := maps.Clone(credentials)
			before := identityBefore(&tc.agent, tc.sessionTemplateContext, tc.fenced, tc.agentForQuery, resolved, tc.sessionForQuery, getenv, beforeOverrides)

			identity := hookSessionIdentityFor(&tc.agent, tc.sessionTemplateContext, tc.fenced, resolved, getenv)
			if collapsed := identity.collapsed != ""; collapsed != tc.wantCollapsed {
				t.Fatalf("collapsed identity = %q, want one: %t", identity.collapsed, tc.wantCollapsed)
			}
			afterOverrides := maps.Clone(credentials)
			identity.writeQueryEnv(afterOverrides)
			after := identity.claimant(&tc.agent, tc.agentForQuery, resolved, tc.sessionForQuery)

			if !reflect.DeepEqual(afterOverrides, beforeOverrides) {
				t.Fatalf("overrides = %v, want what cmdHook wrote before: %v", afterOverrides, beforeOverrides)
			}
			if !reflect.DeepEqual(after, before) {
				t.Fatalf("claimant = %+v, want what cmdHook computed before: %+v", after, before)
			}
			key := func(c hookClaimant) string {
				return hookWithheldMemoKey("/city/rig", "rig", hookClaimOptions{Assignee: c.assignee, IdentityCandidates: c.identities, RouteTargets: c.routes}, "continuation")
			}
			if key(after) != key(before) {
				t.Fatal("the memo key changed for the same session")
			}
		})
	}
}

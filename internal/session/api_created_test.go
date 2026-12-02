package session

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

func TestAPIAgentCreateMetadataMarksOnlyMultiSessionTemplates(t *testing.T) {
	one := 1
	for _, tc := range []struct {
		name  string
		agent config.Agent
		want  string
	}{
		{name: "unbounded", agent: config.Agent{Name: "worker"}, want: "true"},
		{name: "namepool", agent: config.Agent{Name: "worker", MaxActiveSessions: &one, NamepoolNames: []string{"fenrir"}}, want: "true"},
		{name: "single-session", agent: config.Agent{Name: "worker", MaxActiveSessions: &one}, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := APIAgentCreateMetadata(map[string]string{"template_overrides": "{}"}, tc.agent, "worker-adhoc")
			if meta["agent_name"] != "worker-adhoc" || meta["session_origin"] != "ephemeral" || meta["template_overrides"] != "{}" {
				t.Fatalf("meta = %v, want agent_name, ephemeral origin and the caller's keys", meta)
			}
			if got := meta[APICreatedMetadataKey]; got != tc.want {
				t.Fatalf("%s = %q, want %q", APICreatedMetadataKey, got, tc.want)
			}
			if got := infoFromPersistedBead(beads.Bead{ID: "s-1", Metadata: meta}).APICreated; got != (tc.want == "true") {
				t.Fatalf("Info.APICreated = %v, want %v", got, tc.want == "true")
			}
		})
	}
}

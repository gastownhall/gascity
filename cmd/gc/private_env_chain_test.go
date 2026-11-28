package main

import (
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
)

// Keep this literal map identical to controllerLeaseSentinels4b in
// internal/runtime/k8s/secretenv_test.go. These are the controller's values;
// the pod receives the fresh incarnation the real start preparation mints.
func controllerLeaseSentinels4b() map[string]string {
	return map[string]string{
		"GC_INSTANCE_TOKEN":   "CONTROLLER_LEASE_4B_INSTANCE",
		"BEADS_HOLDER_TOKEN":  "CONTROLLER_LEASE_4B_HOLDER",
		"GC_CONTROLLER_TOKEN": "CONTROLLER_LEASE_4B_AUTHORITY",
	}
}

func TestControllerLeaseTokensNeverReachPod(t *testing.T) {
	city := t.TempDir()
	writeTemplateResolveCityConfig(t, city, "file")
	// Keep a fixture city independent of the enclosing controller's routing.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GC_") {
			t.Setenv(key, "")
		}
	}
	for key, value := range controllerLeaseSentinels4b() {
		t.Setenv(key, value)
	}
	const providerCredential = "PRIVATE_4B_ANTHROPIC_x93"
	t.Setenv("ANTHROPIC_API_KEY", providerCredential)
	params := &agentBuildParams{
		cityName: "private-city", cityPath: city, city: &config.City{},
		workspace: &config.Workspace{Provider: "private-probe"},
		providers: map[string]config.ProviderSpec{"private-probe": {Command: "echo", PromptMode: "none"}},
		lookPath:  func(string) (string, error) { return "/bin/echo", nil },
		fs:        fsys.OSFS{}, beaconTime: time.Unix(0, 0),
		beadNames: map[string]string{}, stderr: io.Discard,
	}
	definition := &config.Agent{Name: "session-a"}
	tp, err := resolveTemplate(params, definition, definition.QualifiedName(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if tp.Env["ANTHROPIC_API_KEY"] != providerCredential {
		t.Fatal("provider credential did not reach real template production")
	}
	store := beads.NewMemStore()
	const oldToken = "old-pod-incarnation-4b"
	row, err := store.Create(beads.Bead{
		Title: "session-a", Type: sessionBeadType,
		Metadata: map[string]string{
			"session_name": "private-session", "alias": "session-a", "state": "creating",
			"generation": "1", "continuation_epoch": "1", "instance_token": oldToken,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareStartCandidate(startCandidate{info: sessiontest.SeedBead(t, row), tp: tp}, &config.City{}, store, clock.Real{})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := store.Get(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	token := stored.Metadata["instance_token"]
	if token == "" || token == oldToken || token == controllerLeaseSentinels4b()["GC_INSTANCE_TOKEN"] {
		t.Fatal("start preparation did not mint a new pod incarnation")
	}
	generation, err := strconv.Atoi(stored.Metadata["generation"])
	if err != nil {
		t.Fatal(err)
	}
	epoch, err := strconv.Atoi(stored.Metadata["continuation_epoch"])
	if err != nil {
		t.Fatal(err)
	}
	info := sessiontest.SeedBead(t, stored)
	info.SessionName = prepared.candidate.name()
	minted := sessionpkg.RuntimeEnvWithSessionContext(info, generation, epoch, token)
	for _, key := range []string{"GC_INSTANCE_TOKEN", "BEADS_HOLDER_TOKEN", "GC_RUNTIME_EPOCH", "GC_CONTINUATION_EPOCH"} {
		if minted[key] == "" || prepared.cfg.Env[key] != minted[key] {
			t.Errorf("real start Config.Env[%s] must equal its persisted minted identity", key)
		}
	}
	if got, present := prepared.cfg.Env["GC_CONTROLLER_TOKEN"]; !present || got != "" {
		t.Error("controller authority must remain explicitly blank in the launch environment")
	}
	for key, value := range prepared.cfg.Env {
		for _, controllerValue := range controllerLeaseSentinels4b() {
			if strings.Contains(value, controllerValue) {
				t.Errorf("controller lease material reached prepared Config.Env[%s]", key)
			}
		}
	}
	if prepared.cfg.Env["ANTHROPIC_API_KEY"] != providerCredential {
		t.Error("minting must preserve the provider credential for private transport")
	}
}

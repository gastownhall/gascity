package api

import (
	"bytes"
	"context"
	"log"
	"log/slog"
	"testing"

	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// An option pin the provider's closed option rejects must not be dropped
// silently on API resume: buildSessionResume either returns the error or logs
// it before falling back to the stored command.
func TestBuildSessionResumeSurfacesLaunchCommandError(t *testing.T) {
	fs := newSessionFakeState(t)
	fs.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Providers: map[string]config.ProviderSpec{
			"probe": {
				Command:   "probe-cli",
				PathCheck: "true",
				OptionsSchema: []config.ProviderOption{{
					Key: "permission_mode",
					Choices: []config.OptionChoice{
						{Value: "default", FlagArgs: []string{"--mode", "default"}},
						{Value: "plan", FlagArgs: []string{"--mode", "plan"}},
					},
				}},
			},
		},
	}
	mgr := session.NewManagerWithOptions(beadstest.Sessions(fs.cityBeadStore), fs.sp, session.WithCityPath(fs.cityPath))
	info, err := mgr.CreateSession(context.Background(), session.CreateOptions{
		Template: "probe", Title: "chat", Command: "probe-cli --mode default",
		WorkDir: "/tmp/workdir", Provider: "probe", Hints: runtime.Config{},
		ExtraMeta: map[string]string{"session_origin": "manual"},
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := fs.cityBeadStore.SetMetadata(info.ID, "template_overrides", `{"permission_mode":"bogus"}`); err != nil {
		t.Fatalf("SetMetadata: %v", err)
	}

	srv := New(fs)
	metadata := srv.sessionMetadata(info.ID)
	resolved, _, transport, _ := srv.resolveSessionRuntimeWithMetadata(info, metadata)
	if resolved == nil {
		t.Fatal("provider did not resolve")
	}
	overrides, _ := session.ParseTemplateOverrides(metadata)
	if _, buildErr := config.BuildProviderLaunchCommand(fs.cityPath, resolved, overrides, transport); buildErr == nil {
		t.Fatal("precondition: BuildProviderLaunchCommand should reject the undeclared closed-option value")
	}

	var logBuf, slogBuf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&logBuf)
	prevSlog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&slogBuf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer func() { log.SetOutput(prevOut); log.SetFlags(prevFlags); slog.SetDefault(prevSlog) }()

	cmd, _, resumeErr := srv.buildSessionResume(info)
	if resumeErr == nil && logBuf.Len() == 0 && slogBuf.Len() == 0 {
		t.Fatalf("buildSessionResume dropped the launch-command error silently: err=nil, no log line, resumed with %q", cmd)
	}
}

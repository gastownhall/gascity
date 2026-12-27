package tmux

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// envPane is a tmux executor for an agent pane whose session environment is
// env and whose capture is always screen. Its process is one no sniff matches.
// Reading the variable named failKey reaches no answer.
type envPane struct {
	env     map[string]string
	screen  string
	failKey string
}

func (p *envPane) execute(args []string) (string, error) {
	if row, ok := fakeAgentPaneRowWithPID(args, noPaneProcess); ok {
		return row, nil
	}
	switch tmuxSubcommand(args) {
	case "display-message":
		if args[len(args)-1] == "#{pane_pid}" {
			return noPaneProcess, nil
		}
	case "show-environment":
		key := args[len(args)-1]
		if !strings.HasPrefix(key, "GC_") {
			var all []string
			for k, v := range p.env {
				all = append(all, k+"="+v)
			}
			return strings.Join(all, "\n"), nil
		}
		if key == p.failKey {
			return "", errProviderReadFailed
		}
		if value, ok := p.env[key]; ok {
			return key + "=" + value, nil
		}
		return "", errors.New("unknown variable")
	case "capture-pane":
		return p.screen, nil
	}
	return "", nil
}

func (p *envPane) executeCtx(_ context.Context, args []string) (string, error) {
	return p.execute(args)
}

// paneEnvOf is the session environment of a pane of the provider named
// provider whose launcher published family, "" for none.
func paneEnvOf(provider, family string) map[string]string {
	env := map[string]string{"GC_PROVIDER": provider}
	if family != "" {
		env[ProviderFamilyEnvKey] = family
	}
	return env
}

// Every pane-handling decision takes the family a launcher published, and
// without one of the two published values takes what the provider's name says,
// as it does with the variable unset. Readers of the name still see the name.
func TestPaneHandlingPrefersPublishedProviderFamily(t *testing.T) {
	codexKeys := []string{"Escape", "Enter"}
	enter := []string{"Enter"}
	type handling struct {
		keys         []string
		escapeBefore bool
		verify       bool
		trust        string
		marker       string
		claude       bool
	}
	claude := handling{keys: enter, verify: true, trust: "claude", marker: "claude", claude: true}
	codex := handling{keys: codexKeys, verify: true, trust: "codex", marker: "codex"}
	custom := handling{keys: enter, escapeBefore: true, trust: "my-launcher"}
	for _, tc := range []struct {
		name     string
		provider string
		family   string
		want     handling
	}{
		{"custom name, family codex", "my-launcher", "codex", codex},
		{"custom name, family claude", "my-launcher", "claude", claude},
		{"family over a name that says otherwise", "codex-strip", "claude", claude},
		{"custom name, family unset", "my-launcher", "", custom},
		{"custom name, another family", "my-launcher", "something-else", custom},
		{"codex name, family unset", "codex-strip", "", codex},
		{"codex name, another family", "codex-strip", "something-else", codex},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tm := NewTmux()
			tm.exec = &envPane{env: paneEnvOf(tc.provider, tc.family)}

			if got := tm.nudgeSubmitKeySequence("lab"); !slices.Equal(got, tc.want.keys) {
				t.Errorf("submit keys = %q, want %q", got, tc.want.keys)
			}
			if got := tm.shouldSendEscapeBeforeEnter("lab"); got != tc.want.escapeBefore {
				t.Errorf("Escape before Enter = %t, want %t", got, tc.want.escapeBefore)
			}
			if got := tm.submitVerifyEligible("lab"); got != tc.want.verify {
				t.Errorf("submit check = %t, want %t", got, tc.want.verify)
			}
			if got, err := tm.busyTrustFamily("lab"); err != nil || got != tc.want.trust {
				t.Errorf("busy trust family = %q, %v; want %q", got, err, tc.want.trust)
			}
			if got := tm.isClaudeTarget("lab"); got != tc.want.claude {
				t.Errorf("claude composer handling = %t, want %t", got, tc.want.claude)
			}
			marker, ok := tm.stagedDraftMarkerFor("lab")
			if want, wantOK := stagedDraftMarkerForFamily(tc.want.marker); ok != wantOK || marker != want {
				t.Errorf("staged-draft marker = %+v, %t; want %+v, %t", marker, ok, want, wantOK)
			}
			if got, _ := tm.shadowIdentityOf("lab"); got != tc.want.trust {
				t.Errorf("shadow family = %q, want %q", got, tc.want.trust)
			}
			if name, err := (&Provider{tm: tm}).GetMeta("lab", "GC_PROVIDER"); err != nil || name != tc.provider {
				t.Errorf("provider name = %q, %v; want %q", name, err, tc.provider)
			}
		})
	}
}

// A launcher publishes the ready prompt of the CLI it chose beside the family.
// The composer the idle check then looks for is the one the family's
// staged-draft marker is read on, so a paste left there is found.
func TestPublishedPromptPrefixAgreesWithPublishedFamily(t *testing.T) {
	for _, tc := range []struct {
		family, prefix, drafted string
	}{
		{"claude", DefaultReadyPromptPrefix, "❯ [Pasted text #1 +3 lines]"},
		{"codex", codexPromptPrefix, "› [Pasted Content 2048 chars]"},
	} {
		t.Run(tc.family, func(t *testing.T) {
			env := paneEnvOf("my-launcher", tc.family)
			env[ReadyPromptEnvKey] = tc.prefix
			tm := NewTmux()
			tm.exec = &envPane{env: env, screen: tc.drafted}

			marker, ok := tm.stagedDraftMarkerFor("lab")
			if !ok {
				t.Fatal("no staged-draft marker")
			}
			if got := tm.resolveIdlePromptPrefix("lab"); got != marker.promptPrefix {
				t.Errorf("ready prompt = %q, staged-draft prompt = %q; want the same", got, marker.promptPrefix)
			}
			if obs, err := tm.observeSubmit("lab", marker); err != nil || !obs.drafted {
				t.Errorf("observeSubmit = %+v, %v; want the staged draft found", obs, err)
			}
		})
	}
}

// A read of either variable that reaches no answer is a failed observation,
// never an unknown family. A published family answers on its own.
func TestBusyTrustFamilyFailedReadIsError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		family  string
		failKey string
		want    string
		wantErr bool
	}{
		{name: "family read failed", family: "claude", failKey: ProviderFamilyEnvKey, wantErr: true},
		{name: "family read failed, none published", failKey: ProviderFamilyEnvKey, wantErr: true},
		{name: "name read failed, none published", failKey: "GC_PROVIDER", wantErr: true},
		{name: "name read failed, another family", family: "something-else", failKey: "GC_PROVIDER", wantErr: true},
		{name: "name read failed, family published", family: "claude", failKey: "GC_PROVIDER", want: "claude"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tm := NewTmux()
			tm.exec = &envPane{env: paneEnvOf("my-launcher", tc.family), failKey: tc.failKey}

			got, err := tm.busyTrustFamily("lab")
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Errorf("busyTrustFamily = %q, %v; want %q, error %t", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

// The interrupt boundary is read from a Codex rollout, so a custom name is
// refused unless its launcher published codex.
func TestInterruptBoundaryTakesPublishedProviderFamily(t *testing.T) {
	rollout := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(rollout, []byte(codexAbortedRow), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	for _, tc := range []struct {
		name, provider, family string
		wantErr                error
	}{
		{name: "custom name, family codex", provider: "my-launcher", family: "codex"},
		{name: "custom name, family claude", provider: "my-launcher", family: "claude", wantErr: runtime.ErrInteractionUnsupported},
		{name: "custom name, family unset", provider: "my-launcher", wantErr: runtime.ErrInteractionUnsupported},
		{name: "custom name, another family", provider: "my-launcher", family: "something-else", wantErr: runtime.ErrInteractionUnsupported},
		{name: "codex name, another family", provider: "codex-strip", family: "something-else"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tm := NewTmux()
			tm.exec = &envPane{env: paneEnvOf(tc.provider, tc.family)}
			tm.codexRolloutHeld = func(int) string { return rollout }

			err := tm.WaitForInterruptBoundary(context.Background(), "lab", time.Now().Add(-time.Minute), time.Second)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("WaitForInterruptBoundary = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

// launcherClaudePane is fakeClaudePane for a session of a custom provider
// name whose launcher published family.
type launcherClaudePane struct {
	*fakeClaudePane
	family string
}

func (p *launcherClaudePane) execute(args []string) (string, error) {
	if tmuxSubcommand(args) == "show-environment" {
		return (&envPane{env: paneEnvOf("my-launcher", p.family)}).execute(args)
	}
	return p.fakeClaudePane.execute(args)
}

func (p *launcherClaudePane) executeCtx(_ context.Context, args []string) (string, error) {
	return p.execute(args)
}

// Composer clearing is Claude's: a custom name gets it once its launcher
// publishes claude, and is refused it otherwise.
func TestClearInputTakesPublishedProviderFamily(t *testing.T) {
	for _, tc := range []struct {
		family  string
		wantErr error
	}{
		{family: "claude"},
		{family: "", wantErr: runtime.ErrInteractionUnsupported},
	} {
		t.Run("family "+tc.family, func(t *testing.T) {
			pane := &launcherClaudePane{fakeClaudePane: newFakeClaudePane(claudeRestoredDraft), family: tc.family}
			tm := NewTmux()
			tm.exec = pane

			err := tm.ClearInput(context.Background(), pane.sessionName, 300*time.Millisecond)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ClearInput = %v, want %v", err, tc.wantErr)
			}
			if cleared := pane.draft == ""; cleared != (tc.wantErr == nil) {
				t.Errorf("draft = %q, want cleared %t", pane.draft, tc.wantErr == nil)
			}
		})
	}
}

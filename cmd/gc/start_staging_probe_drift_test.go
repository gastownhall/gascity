package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/hooks"
	"github.com/gastownhall/gascity/internal/overlay"
	"github.com/gastownhall/gascity/internal/runtime"
)

// preGCBinCodexHooks is the managed Codex hooks document a gc built before
// #6579 wrote into every workdir: PATH-prepend wrapper, bare `gc`, bound to the
// city with --city. Its canonical form hashes to 371bc5c5 for the
// /home/jaword/projects/gc-management city — the "stored" side of every
// config-drift the fleet logged after the #6579 deploy (ga-ln5ull).
const preGCBinCodexHooks = `{
  "hooks": {
    "PreCompact": [
      {
        "hooks": [
          {
            "command": "export PATH=\"$HOME/go/bin:$HOME/.local/bin:$PATH\" && gc --city '__CITY__' handoff --auto --hook-format codex \"context cycle\"",
            "type": "command"
          }
        ],
        "matcher": ""
      }
    ],
    "SessionStart": [
      {
        "hooks": [
          {
            "command": "export PATH=\"$HOME/go/bin:$HOME/.local/bin:$PATH\" && GC_MANAGED_SESSION_HOOK=1 GC_HOOK_EVENT_NAME=SessionStart gc --city '__CITY__' prime --hook --hook-format codex",
            "type": "command"
          }
        ],
        "matcher": "startup"
      }
    ],
    "UserPromptSubmit": [
      {
        "hooks": [
          {
            "command": "export PATH=\"$HOME/go/bin:$HOME/.local/bin:$PATH\" && gc --city '__CITY__' hook run --timeout 15s --timeout-exit-code 0 -- nudge drain --inject --hook-format codex",
            "type": "command"
          },
          {
            "command": "export PATH=\"$HOME/go/bin:$HOME/.local/bin:$PATH\" && gc --city '__CITY__' hook run --timeout 15s --timeout-exit-code 0 -- mail check --inject --hook-format codex",
            "type": "command"
          }
        ],
        "matcher": ""
      }
    ]
  }
}
`

// probedCoreFingerprint returns the CoreFingerprint contribution of the
// workdir hook files, computed the way resolveTemplate does it
// (stageHookFiles) for the production city: install_agent_hooks names claude
// and codex, so hooks.Install owns .codex/hooks.json on the tick. Only
// CopyFiles varies in this test, so equal fingerprints here mean equal
// started_config_hash / current-hash values in the reconciler.
func probedCoreFingerprint(cityDir, workDir string) (string, string) {
	owned := hooks.InstalledWorkDirPaths([]string{"claude", "codex"}, nil)
	copyFiles := stageHookFiles(nil, cityDir, workDir, []string{"codex"}, owned)
	hash := ""
	for _, cf := range copyFiles {
		if strings.HasSuffix(cf.RelDst, ".codex/hooks.json") {
			hash = cf.ContentHash
		}
	}
	return runtime.CoreFingerprint(runtime.Config{CopyFiles: copyFiles}), hash
}

// TestSessionStartStagingKeepsProbedHookFingerprint reproduces ga-ln5ull: a
// session start rewrites a content-probed CopyFiles file AFTER the fingerprint
// it commits as started_config_hash, so the first drift check after the start
// sees a different hash and restarts the session it just woke.
//
// Sequence, as production runs it:
//  1. Wake tick: prepareTemplateResolution runs hooks.Install on the home
//     workdir, then resolveTemplate probes .codex/hooks.json (stageHookFiles).
//     buildPreparedStart turns that probe into coreHash; CommitStartedPatch
//     stores it as started_config_hash.
//  2. Session start: the provider stages every PackOverlayDir into the SAME
//     workdir through the non-skipping StageProviderOverlayDir
//     (tmux stageStartFiles; runtime.StageSessionWorkDir for subprocess/acp).
//     The bundled core overlay is merged into .codex/hooks.json.
//  3. Next tick: hooks.Install settles the merged document, the probe runs
//     again, and the reconciler compares it with started_config_hash.
//
// When the workdir already holds the document the current overlay produces,
// 1 and 3 agree. When it holds a document an older gc wrote (here: the
// pre-#6579 shape), the merge in 2 turns it into a different, stable document
// (both SessionStart entries survive; PreCompact/UserPromptSubmit take the new
// wrapper), and 1 and 3 disagree once — one spurious config-drift restart per
// workdir, on its first start after a gc deploy changes the bundled overlay.
func TestSessionStartStagingKeepsProbedHookFingerprint(t *testing.T) {
	overlaySrc := seedCodexOverlay(t)
	startStaging := func(t *testing.T, workDir string) {
		t.Helper()
		cfg := runtime.Config{
			WorkDir:           workDir,
			ProviderName:      "codex",
			InstallAgentHooks: []string{"claude", "codex"},
			PackOverlayDirs:   []string{overlaySrc},
		}
		if err := runtime.StageSessionWorkDirWithWarnings(cfg, nil); err != nil {
			t.Fatalf("session-start staging: %v", err)
		}
	}
	wakeThenNextTick := func(t *testing.T, cityDir, workDir string) (stored, current, storedHook, currentHook string) {
		t.Helper()
		installCodex(t, cityDir, workDir) // wake tick: prepareTemplateResolution
		stored, storedHook = probedCoreFingerprint(cityDir, workDir)
		startStaging(t, workDir)
		installCodex(t, cityDir, workDir) // next tick
		current, currentHook = probedCoreFingerprint(cityDir, workDir)
		return stored, current, storedHook, currentHook
	}

	t.Run("workdir written by an older gc", func(t *testing.T) {
		cityDir := t.TempDir()
		workDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(workDir, ".codex"), 0o755); err != nil {
			t.Fatal(err)
		}
		legacy := strings.ReplaceAll(preGCBinCodexHooks, "__CITY__", cityDir)
		if err := os.WriteFile(filepath.Join(workDir, ".codex", "hooks.json"), []byte(legacy), 0o644); err != nil {
			t.Fatal(err)
		}
		stored, current, storedHook, currentHook := wakeThenNextTick(t, cityDir, workDir)
		if stored != current {
			t.Errorf("session start changed the probed .codex/hooks.json after its fingerprint was taken:\n"+
				"  started_config_hash=%s (hooks.json %s)\n  next-tick hash      =%s (hooks.json %s)\n"+
				"the reconciler reports this as config drift and restarts the session it just woke",
				stored, storedHook[:8], current, currentHook[:8])
		}
		// Whatever the fix, the restart that follows must not drift again.
		stored2, current2, _, _ := wakeThenNextTick(t, cityDir, workDir)
		if stored2 != current2 {
			t.Errorf("second start drifted too: %s -> %s", stored2, current2)
		}
	})

	t.Run("workdir already current", func(t *testing.T) {
		cityDir := t.TempDir()
		workDir := t.TempDir()
		stored, current, _, _ := wakeThenNextTick(t, cityDir, workDir)
		if stored != current {
			t.Errorf("fresh workdir drifted across a start: %s -> %s", stored, current)
		}
	})
}

// readCodexSessionStartEntries returns the raw SessionStart hook entries
// (each a `{"hooks":[{"command":...,"type":"command"}],"matcher":...}`
// object) from a codex hooks.json document, as untyped JSON values — the
// same representation normalizeCodexManagedHookEntries operates on.
func readCodexSessionStartEntries(t *testing.T, path string) []any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	hooksMap, ok := doc["hooks"].(map[string]any)
	if !ok {
		return nil
	}
	entries, _ := hooksMap["SessionStart"].([]any)
	return entries
}

// TestSessionStartTickCollapsesOldAndNewShapeToOne is a regression test for
// the coupled defect in ga-d9y4nr / ga-sf1dpe: normalizeCodexManagedHookEntries
// dedupes SessionStart entries by exact byte-identity only, so an old-shape
// (PATH-prepend, bare `gc`) and a new-shape (post-#6579) managed entry for the
// SAME event — each independently recognized by codexHookValueHasManagedCommand
// as "the managed SessionStart hook" — never collapse into one. A workdir that
// starts pre-#6579 and gets its first post-#6579 start ends up with the stale
// entry #6579 was meant to retire running forever alongside the new one, and
// `gc prime --hook` running twice on every future start.
//
// "Current desired shape" is derived from production code itself (a fresh
// install into an empty workdir), not hardcoded, so this test does not need
// updating if the bundled wrapper shape changes again.
func TestSessionStartTickCollapsesOldAndNewShapeToOne(t *testing.T) {
	cityDir := t.TempDir()

	// Ground truth: what a single managed SessionStart entry looks like today.
	freshWork := t.TempDir()
	installCodex(t, cityDir, freshWork)
	freshEntries := readCodexSessionStartEntries(t, filepath.Join(freshWork, ".codex", "hooks.json"))
	if len(freshEntries) != 1 {
		t.Fatalf("fresh install produced %d SessionStart entries, want exactly 1: %v", len(freshEntries), freshEntries)
	}
	currentShape := freshEntries[0]

	// Old-shape entry, as a gc built before #6579 would have left it.
	legacy := strings.ReplaceAll(preGCBinCodexHooks, "__CITY__", cityDir)
	var legacyDoc map[string]any
	if err := json.Unmarshal([]byte(legacy), &legacyDoc); err != nil {
		t.Fatalf("unmarshal legacy fixture: %v", err)
	}
	legacyEntries := legacyDoc["hooks"].(map[string]any)["SessionStart"].([]any)
	if len(legacyEntries) != 1 {
		t.Fatalf("legacy fixture has %d SessionStart entries, want exactly 1", len(legacyEntries))
	}
	oldShape := legacyEntries[0]

	// Simulate the state a start's post-fingerprint merge produces: both the
	// untouched old-shape entry and the newly-merged current-shape entry
	// present for the same event, before the next tick runs.
	mixedWork := t.TempDir()
	mixedDoc := map[string]any{
		"hooks": map[string]any{
			"SessionStart": []any{oldShape, currentShape},
		},
	}
	mixedData, err := json.Marshal(mixedDoc)
	if err != nil {
		t.Fatalf("marshal mixed doc: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(mixedWork, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mixedWork, ".codex", "hooks.json"), mixedData, 0o644); err != nil {
		t.Fatal(err)
	}

	installCodex(t, cityDir, mixedWork) // the tick

	gotEntries := readCodexSessionStartEntries(t, filepath.Join(mixedWork, ".codex", "hooks.json"))
	if len(gotEntries) != 1 {
		t.Fatalf("after tick: %d SessionStart entries, want exactly 1 (old-shape and new-shape must collapse): %v", len(gotEntries), gotEntries)
	}
	gotCanon, err := overlay.MarshalCanonicalJSON(gotEntries[0])
	if err != nil {
		t.Fatalf("canonicalize got entry: %v", err)
	}
	wantCanon, err := overlay.MarshalCanonicalJSON(currentShape)
	if err != nil {
		t.Fatalf("canonicalize want entry: %v", err)
	}
	if string(gotCanon) != string(wantCanon) {
		t.Errorf("collapsed SessionStart entry = %s, want current desired shape %s", gotCanon, wantCanon)
	}
}

// TestInstallerOwnedHookFileContentIsNotInTheFingerprint is the installer-city
// mirror of TestConfigDrift_RealHookContentChangeStillDrifts: where hooks.Install
// owns the mergeable hook file, its content is not a stable input (session
// start re-merges the overlay into it after the fingerprint), so an edit to it
// must not move CoreFingerprint, while removing the file still does.
func TestInstallerOwnedHookFileContentIsNotInTheFingerprint(t *testing.T) {
	cityDir := t.TempDir()
	workDir := t.TempDir()
	installCodex(t, cityDir, workDir)
	hookPath := filepath.Join(workDir, ".codex", "hooks.json")

	before, _ := probedCoreFingerprint(cityDir, workDir)
	edited := `{"hooks":{"SessionStart":[{"matcher":"","hooks":[{"type":"command","command":"operator-edited"}]}]}}`
	if err := os.WriteFile(hookPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if after, _ := probedCoreFingerprint(cityDir, workDir); after != before {
		t.Errorf("content edit to the installer-owned .codex/hooks.json moved CoreFingerprint: %s -> %s", before, after)
	}
	if err := os.Remove(hookPath); err != nil {
		t.Fatal(err)
	}
	if removed, _ := probedCoreFingerprint(cityDir, workDir); removed == before {
		t.Errorf("removing the installer-owned .codex/hooks.json left CoreFingerprint unchanged: %s", removed)
	}
}

// TestHookInstallToggleStillMovesTheFingerprint pins that presence still enters
// the fingerprint: turning install_agent_hooks on or off for a provider adds or
// removes the hook file's CopyFiles entry, a real config change that restarts
// the session, for both an installer-owned and a staged (not owned) file.
func TestHookInstallToggleStillMovesTheFingerprint(t *testing.T) {
	cityDir := t.TempDir()
	workDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(workDir, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, ".codex", "hooks.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	fp := func(hookProviders []string, owned map[string]bool) string {
		return runtime.CoreFingerprint(runtime.Config{CopyFiles: stageHookFiles(nil, cityDir, workDir, hookProviders, owned)})
	}
	off := fp(nil, nil)
	if on := fp([]string{"codex"}, hooks.InstalledWorkDirPaths([]string{"codex"}, nil)); on == off {
		t.Error("enabling install_agent_hooks for codex (installer-owned file) did not move CoreFingerprint")
	}
	if on := fp([]string{"codex"}, nil); on == off {
		t.Error("codex entering the hook providers (staged, not installer-owned file) did not move CoreFingerprint")
	}
}

// TestStageHookFilesPathOnlyExactlyWhereTheInstallerOwnsTheFile pins the rule
// the fix rests on: a mergeable hook file's content enters the fingerprint only
// when the tick makes it what session start will leave, otherwise presence only.
// "The tick stages it" and "the probe is content-hashed" must be one predicate:
// for every gc-managed mergeable work-dir hook path, with the installer naming
// the provider or not, the entry is path-only exactly when the tick-staging pass
// skips the file (leaving it to hooks.Install).
func TestStageHookFilesPathOnlyExactlyWhereTheInstallerOwnsTheFile(t *testing.T) {
	checked := 0
	for _, provider := range orderedWorkDirHookProviders {
		for _, rel := range provider.relPaths {
			if !overlay.IsMergeablePath(rel) {
				continue
			}
			for _, installerNamesProvider := range []bool{true, false} {
				name := provider.name + "/" + rel + "/installer=" + map[bool]string{true: "names", false: "omits"}[installerNamesProvider]
				t.Run(name, func(t *testing.T) {
					checked++
					cityDir := t.TempDir()
					workDir := t.TempDir()
					var installNames []string
					if installerNamesProvider {
						installNames = []string{provider.name}
					}
					owned := installerOwnedHookPaths(installNames, nil)

					// What stageHookFiles does with the file.
					abs := filepath.Join(workDir, rel)
					if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(abs, []byte("{}"), 0o644); err != nil {
						t.Fatal(err)
					}
					var entry *runtime.CopyEntry
					got := stageHookFiles(nil, cityDir, workDir, []string{provider.name}, owned)
					for i := range got {
						if got[i].Src == abs {
							entry = &got[i]
						}
					}
					if entry == nil {
						t.Fatalf("stageHookFiles did not stage %s", rel)
					}
					if entry.Probed == installerNamesProvider {
						t.Errorf("%s Probed = %v with installer naming provider = %v, want Probed == !owned",
							rel, entry.Probed, installerNamesProvider)
					}
					if entry.Probed != (entry.ContentHash != "") {
						t.Errorf("%s Probed = %v but ContentHash = %q", rel, entry.Probed, entry.ContentHash)
					}

					// What the tick-staging pass does with the same file: it
					// stages every mergeable file except the installer-owned ones.
					overlaySrc := t.TempDir()
					srcFile := filepath.Join(overlaySrc, "per-provider", provider.name, rel)
					if err := os.MkdirAll(filepath.Dir(srcFile), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(srcFile, []byte("{}"), 0o644); err != nil {
						t.Fatal(err)
					}
					dst := t.TempDir()
					err := runtime.StageProviderOverlayDirSkippingInstalledMergeable(
						overlaySrc, dst, []string{provider.name}, func(relPath string) bool { return owned[relPath] }, nil)
					if err != nil {
						t.Fatalf("tick staging: %v", err)
					}
					_, statErr := os.Stat(filepath.Join(dst, rel))
					tickStages := statErr == nil
					if tickStages == !entry.Probed {
						t.Errorf("%s: tick staging stages it = %v, fingerprint path-only = %v; the sets must be complements (staged <=> probed)",
							rel, tickStages, !entry.Probed)
					}
				})
			}
		}
	}
	if checked == 0 {
		t.Fatal("no mergeable work-dir hook path found in orderedWorkDirHookProviders")
	}
}

// TestInstallerOwnedHookPathsResolvesProviderFamily pins the one shared
// resolver: a custom provider whose command is a built-in family is owned
// through that family, the same way for the tick-staging skip and the probe.
func TestInstallerOwnedHookPathsResolvesProviderFamily(t *testing.T) {
	providers := map[string]config.ProviderSpec{"fast-codex": {Command: "codex"}}
	owned := installerOwnedHookPaths([]string{"fast-codex"}, providers)
	if !owned[".codex/hooks.json"] {
		t.Errorf("installerOwnedHookPaths(fast-codex) = %v, want .codex/hooks.json owned via the codex family", owned)
	}
	if got := installerOwnedHookPaths(nil, providers); len(got) != 0 {
		t.Errorf("installerOwnedHookPaths(nil) = %v, want empty", got)
	}
}

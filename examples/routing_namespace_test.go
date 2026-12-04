package examples_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bazeltest"

	"github.com/BurntSushi/toml"
	"gopkg.in/yaml.v3"
)

func TestShippedExamplesDoNotHardcodeShortRoutedToPools(t *testing.T) {
	root := bazeltest.OverrideRoot()
	if root != "" {
		root = filepath.Join(root, "examples")
	} else {
		_, filename, _, _ := runtime.Caller(0)
		root = filepath.Dir(filename)
	}
	badRoutes := []string{
		"gc.routed_to=dog",
		"gc.routed_to=worker",
		"gc.routed_to=<rig>/polecat",
		"gc.routed_to=<rig>/refinery",
		"gc.routed_to={rig}/polecat",
		"gc.routed_to={rig}/refinery",
		"gc.routed_to={rig}/worker",
		"gc.routed_to={rig}/{role}",
		"gc.routed_to={{ .RigName }}/refinery",
		"pool:dog",
	}

	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			// Skip bazel's go_test staging directories (*_test_) and hidden
			// entries; their contents are not shipped example sources.
			if name := entry.Name(); strings.HasPrefix(name, ".") || strings.HasSuffix(name, "_test_") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		body := string(data)
		for _, bad := range badRoutes {
			if strings.Contains(body, bad) {
				t.Errorf("%s contains short-form routed_to target %q", path, bad)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestMigratedExampleAgentsLaunchAgentScript verifies the lifecycle and
// hyperscale example agents launch the built-in YAML agent-script runner
// against a migrated agent-script vendored in the example's own pack. The
// examples are `gc init --from`-copyable, so each script lives under the
// pack's assets/scripts/ and start_command references it via a
// {{.ConfigDir}}-relative path.
//
// Replaces the bash-era TestExamplePoolScriptsUseCanonicalGCTemplateRoutes:
// canonical pool routing moved out of per-example shell scripts and into the
// runner's hook probe, so the example only has to wire the agent up.
func TestMigratedExampleAgentsLaunchAgentScript(t *testing.T) {
	root := examplesRoot(t)

	tests := []struct {
		name      string
		agentTOML string // relative to the examples root
		script    string // expected agent-script filename
	}{
		{
			name:      "lifecycle polecat",
			agentTOML: "lifecycle/packs/lifecycle/agents/polecat/agent.toml",
			script:    "lifecycle-polecat-claim-handoff.yaml",
		},
		{
			name:      "lifecycle refinery",
			agentTOML: "lifecycle/packs/lifecycle/agents/refinery/agent.toml",
			script:    "lifecycle-refinery-merge.yaml",
		},
		{
			name:      "hyperscale worker",
			agentTOML: "hyperscale/packs/hyperscale/agents/worker/agent.toml",
			script:    "hyperscale-worker.yaml",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agentPath := filepath.Join(root, tt.agentTOML)
			got := agentStartCommand(t, agentPath)
			want := "gc agent-script --script {{.ConfigDir}}/assets/scripts/" + tt.script
			if got != want {
				t.Errorf("start_command = %q, want %q", got, want)
			}
			if got := loadAgentConfig(t, agentPath).Lifecycle; got != "one_shot" {
				t.Errorf("lifecycle = %q, want one_shot", got)
			}

			// {{.ConfigDir}} resolves to the pack directory — two levels up
			// from the agent directory. The script must be vendored there for
			// the example to be self-contained after `gc init --from`.
			packDir := filepath.Join(filepath.Dir(agentPath), "..", "..")
			scriptPath := filepath.Join(packDir, "assets", "scripts", tt.script)
			if _, err := os.Stat(scriptPath); err != nil {
				t.Errorf("agent-script not vendored in the example pack: %v", err)
			}
			script := loadAgentScript(t, scriptPath)
			if script.SchemaVersion != "v1" {
				t.Errorf("agent-script schema_version = %q, want v1", script.SchemaVersion)
			}
		})
	}

	// The migration removes the known bash mocks outright without asserting
	// that future unrelated examples can never ship a mock-named script.
	for _, relPath := range []string{
		"hyperscale/packs/hyperscale/assets/scripts/mock-worker.sh",
		"lifecycle/packs/lifecycle/assets/scripts/mock-polecat.sh",
		"lifecycle/packs/lifecycle/assets/scripts/mock-refinery.sh",
	} {
		if _, err := os.Stat(filepath.Join(root, relPath)); err == nil {
			t.Errorf("bash mock survived the migration: %s", relPath)
		} else if !os.IsNotExist(err) {
			t.Fatalf("checking removed bash mock %s: %v", relPath, err)
		}
	}
}

func TestLifecycleRefineryIsSerialized(t *testing.T) {
	cfg := loadAgentConfig(t, filepath.Join(examplesRoot(t),
		"lifecycle/packs/lifecycle/agents/refinery/agent.toml"))
	if cfg.MaxActiveSessions == nil {
		t.Fatal("lifecycle refinery max_active_sessions is unset")
	}
	if *cfg.MaxActiveSessions != 1 {
		t.Fatalf("lifecycle refinery max_active_sessions = %d, want 1", *cfg.MaxActiveSessions)
	}
}

func TestShippedAgentScriptsKeepShellDataInRunnerEnv(t *testing.T) {
	root := examplesRoot(t)
	shellPlaceholder := regexp.MustCompile(`\{(?:bead\.[A-Za-z0-9_.-]+|rig|alias)\}`)
	for _, relPath := range []string{
		"hyperscale/packs/hyperscale/assets/scripts/hyperscale-worker.yaml",
		"lifecycle/packs/lifecycle/assets/scripts/lifecycle-polecat-claim-handoff.yaml",
		"lifecycle/packs/lifecycle/assets/scripts/lifecycle-refinery-merge.yaml",
	} {
		t.Run(relPath, func(t *testing.T) {
			script := loadAgentScript(t, filepath.Join(root, relPath))
			for _, turn := range script.Turns {
				for _, shell := range shellActions(turn) {
					placeholder := shellPlaceholder.FindString(shell)
					if placeholder != "" {
						t.Fatalf("shell action interpolates placeholder %q directly: %q", placeholder, shell)
					}
				}
			}
		})
	}
}

// TestLifecyclePolecatHandsOffToLifecycleRefinery verifies the migrated
// lifecycle polecat script hands a claimed bead to the lifecycle refinery.
// The routing fact the bash mock expressed in a derive_refinery_target shell
// function now lives in the script's has_work turn: a shell action records
// branch metadata, then a bd_update reassigns the bead and a mail_send notifies
// the same address. {rig} is resolved from $GC_RIG by gc agent-script at run time.
//
// Replaces the bash-era TestLifecyclePolecatDerivesRefineryTargetFromCanonicalTemplate.
func TestLifecyclePolecatHandsOffToLifecycleRefinery(t *testing.T) {
	root := examplesRoot(t)
	polecat := loadAgentScript(t, filepath.Join(root,
		"lifecycle/packs/lifecycle/assets/scripts/lifecycle-polecat-claim-handoff.yaml"))

	const refineryAddr = "{rig}/lifecycle.refinery"

	work := hookTurn(t, polecat)

	update := dictAction(t, work, "bd_update")
	if got := stringField(t, update, "assignee"); got != refineryAddr {
		t.Errorf("polecat hands off to assignee %q, want %q", got, refineryAddr)
	}
	shells := strings.Join(shellActions(work), "\n")
	for _, want := range []string{
		"--set-metadata branch=\"$BRANCH\"",
		"--set-metadata branch_head=\"$HEAD_SHA\"",
	} {
		if !strings.Contains(shells, want) {
			t.Fatalf("polecat shell does not durably record %q before handoff: %q", want, shells)
		}
	}
	if metadata, ok := update["metadata"].(map[string]any); ok && metadata["branch"] != nil {
		t.Fatalf("polecat bd_update splits branch metadata ownership with shell action: %#v", metadata)
	}

	mail := dictAction(t, work, "mail_send")
	if got := stringField(t, mail, "to"); got != refineryAddr {
		t.Errorf("polecat mails %q, want the refinery %q", got, refineryAddr)
	}
}

// TestLifecycleRefineryConsumesPolecatHandoff verifies the two halves of the
// lifecycle pipeline agree on the handoff contract: the polecat reassigns the
// bead to a {rig}/lifecycle.refinery address and records branch metadata in
// its shell handoff; the refinery script merges exactly that metadata.branch.
// Drift in either the address or the metadata key strands the bead between the
// two agents.
//
// Replaces the bash-era TestLifecycleRefineryConsumesPolecatHandoffAlias.
func TestLifecycleRefineryConsumesPolecatHandoff(t *testing.T) {
	scriptDir := filepath.Join(examplesRoot(t), "lifecycle/packs/lifecycle/assets/scripts")
	polecat := loadAgentScript(t, filepath.Join(scriptDir, "lifecycle-polecat-claim-handoff.yaml"))
	refinery := loadAgentScript(t, filepath.Join(scriptDir, "lifecycle-refinery-merge.yaml"))

	// The polecat's handoff: record the branch, then reassign to the lifecycle
	// refinery role.
	polecatWork := hookTurn(t, polecat)
	update := dictAction(t, polecatWork, "bd_update")
	handoff := stringField(t, update, "assignee")
	if !strings.HasSuffix(handoff, "/lifecycle.refinery") {
		t.Errorf("polecat handoff target %q does not address the lifecycle refinery", handoff)
	}
	polecatShells := strings.Join(shellActions(polecatWork), "\n")
	for _, want := range []string{
		"--set-metadata branch=\"$BRANCH\"",
		"--set-metadata branch_head=\"$HEAD_SHA\"",
	} {
		if !strings.Contains(polecatShells, want) {
			t.Fatalf("polecat shell does not record %q for the refinery: %q", want, polecatShells)
		}
	}

	// The refinery's merge turn must consume branch metadata through the
	// runner-provided environment variable — the same key the polecat writes
	// above, without splicing an untrusted value into shell source.
	refineryWork := hookTurn(t, refinery)
	usesBranchEnv := false
	usesBranchHeadEnv := false
	for _, shell := range shellActions(refineryWork) {
		if strings.Contains(shell, "GC_SCRIPT_BEAD_METADATA_BRANCH") {
			usesBranchEnv = true
		}
		if strings.Contains(shell, "GC_SCRIPT_BEAD_METADATA_BRANCH_HEAD") {
			usesBranchHeadEnv = true
		}
	}
	if !usesBranchEnv {
		t.Error("refinery merge turn never references GC_SCRIPT_BEAD_METADATA_BRANCH — handoff contract broken")
	}
	if !usesBranchHeadEnv {
		t.Error("refinery merge turn never references GC_SCRIPT_BEAD_METADATA_BRANCH_HEAD — retry recovery contract broken")
	}
}

func TestLifecycleAgentScriptsKeepLoadBearingGitSetup(t *testing.T) {
	root := examplesRoot(t)
	tests := []struct {
		name    string
		script  string
		wantAll []string
	}{
		{
			name:   "polecat",
			script: "lifecycle/packs/lifecycle/assets/scripts/lifecycle-polecat-claim-handoff.yaml",
			wantAll: []string{
				"commit.gpgsign false",
				"GITHUB_TOKEN",
				"github.com",
				"$HOME/.netrc",
				"chmod 600",
				"user.email",
				"user.name",
			},
		},
		{
			name:   "refinery",
			script: "lifecycle/packs/lifecycle/assets/scripts/lifecycle-refinery-merge.yaml",
			wantAll: []string{
				"commit.gpgsign false",
				"GITHUB_TOKEN",
				"github.com",
				"$HOME/.netrc",
				"chmod 600",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script := loadAgentScript(t, filepath.Join(root, tt.script))
			setupShell := strings.Join(stringActionsFromList(script.Setup, "shell"), "\n")
			for _, want := range tt.wantAll {
				if !strings.Contains(setupShell, want) {
					t.Errorf("setup shell actions = %q, want %q", setupShell, want)
				}
			}
		})
	}
}

func TestLifecycleRefineryMergeIsBaseSynchronizedBeforeClose(t *testing.T) {
	script := loadAgentScript(t, filepath.Join(examplesRoot(t),
		"lifecycle/packs/lifecycle/assets/scripts/lifecycle-refinery-merge.yaml"))
	work := hookTurn(t, script)

	mergeShellIndex := -1
	pushShellIndex := -1
	cleanupShellIndex := -1
	bdUpdateIndex := -1
	for i, entry := range work.Do {
		if _, ok := entry["bd_update"]; ok {
			bdUpdateIndex = i
			continue
		}
		shell, ok := entry["shell"].(string)
		if !ok {
			continue
		}
		if strings.Contains(shell, "git merge --no-edit") {
			mergeShellIndex = i
			for _, want := range []string{
				"git fetch origin \"$BASE\"",
				"git checkout -B \"$BASE\" \"origin/$BASE\"",
				"BASE=\"${GC_DEFAULT_BRANCH:-}\"",
				"BASE=\"${BASE:-main}\"",
				"git update-ref \"refs/heads/$BRANCH\" FETCH_HEAD",
				"git check-ref-format --branch",
			} {
				if !strings.Contains(shell, want) {
					t.Errorf("merge shell missing %q: %q", want, shell)
				}
			}
		}
		if strings.Contains(shell, "git push origin --delete") {
			cleanupShellIndex = i
			for _, want := range []string{
				"git branch -d \"$BRANCH\" 2>/dev/null || git branch -D \"$BRANCH\" || true",
				"git push origin --delete \"$BRANCH\" || true",
			} {
				if !strings.Contains(shell, want) {
					t.Errorf("cleanup shell missing best-effort guard %q: %q", want, shell)
				}
			}
		}
		if strings.Contains(shell, "git push origin \"HEAD:$BASE\"") {
			pushShellIndex = i
		}
	}
	if mergeShellIndex == -1 {
		t.Fatal("refinery has_work turn has no merge shell action")
	}
	if pushShellIndex == -1 {
		t.Fatal("refinery has_work turn has no push shell action")
	}
	if cleanupShellIndex == -1 {
		t.Fatal("refinery has_work turn has no branch cleanup shell action")
	}
	if bdUpdateIndex == -1 {
		t.Fatal("refinery has_work turn has no bd_update action")
	}
	if bdUpdateIndex < pushShellIndex {
		t.Fatalf("bd_update index %d runs before push shell index %d; bead must close only after main is synchronized", bdUpdateIndex, pushShellIndex)
	}
	if cleanupShellIndex < bdUpdateIndex {
		t.Fatalf("cleanup shell action index %d runs before bd_update index %d; cleanup must happen after durable close", cleanupShellIndex, bdUpdateIndex)
	}
}

func TestLifecycleRefineryMergeUsesFreshFetchedHandoffBranch(t *testing.T) {
	script := loadAgentScript(t, filepath.Join(examplesRoot(t),
		"lifecycle/packs/lifecycle/assets/scripts/lifecycle-refinery-merge.yaml"))
	work := hookTurn(t, script)
	mergeShell := shellActionContaining(t, work, "git merge --no-edit")
	allShells := strings.Join(shellActions(work), "\n")

	for _, want := range []string{
		"git fetch origin \"$BRANCH\"",
		"git update-ref \"refs/heads/$BRANCH\" FETCH_HEAD",
		"git merge --no-edit \"$BRANCH\"",
		"git push origin \"HEAD:$BASE\"",
	} {
		if !strings.Contains(mergeShell, want) && !strings.Contains(allShells, want) {
			t.Fatalf("refinery script missing %q", want)
		}
	}
	if strings.Contains(mergeShell, "git branch \"$BRANCH\" FETCH_HEAD") {
		t.Fatalf("refinery merge still creates stale-prone local branch fallback: %q", mergeShell)
	}
}

func TestLifecycleRefineryNoOriginPathRequiresBaseBranch(t *testing.T) {
	script := loadAgentScript(t, filepath.Join(examplesRoot(t),
		"lifecycle/packs/lifecycle/assets/scripts/lifecycle-refinery-merge.yaml"))
	mergeShell := shellActionContaining(t, hookTurn(t, script), "is required when no origin remote")
	if !strings.Contains(mergeShell, "git checkout \"$BASE\" ||") {
		t.Fatalf("refinery no-origin path does not fail loudly when main is unavailable: %q", mergeShell)
	}
}

func TestLifecycleRefineryMergeFailureNotificationIsBestEffort(t *testing.T) {
	script := loadAgentScript(t, filepath.Join(examplesRoot(t),
		"lifecycle/packs/lifecycle/assets/scripts/lifecycle-refinery-merge.yaml"))
	mergeShell := shellActionContaining(t, hookTurn(t, script), "MERGE FAILED")
	if !strings.Contains(mergeShell, "gc mail send --to \"$GC_SCRIPT_RIG/lifecycle.polecat\"") ||
		!strings.Contains(mergeShell, "|| true") ||
		!strings.Contains(mergeShell, "exit 1") {
		t.Fatalf("merge failure path should send best-effort mail before explicit exit: %q", mergeShell)
	}
}

func TestLifecycleRefineryCleanupIsIdempotent(t *testing.T) {
	script := loadAgentScript(t, filepath.Join(examplesRoot(t),
		"lifecycle/packs/lifecycle/assets/scripts/lifecycle-refinery-merge.yaml"))
	cleanupShell := shellActionContaining(t, hookTurn(t, script), "git push origin --delete")
	for _, want := range []string{
		"git rev-parse --verify --quiet \"refs/heads/$BRANCH\"",
		"git ls-remote --exit-code --heads origin \"$BRANCH\"",
	} {
		if !strings.Contains(cleanupShell, want) {
			t.Fatalf("cleanup shell missing %q: %q", want, cleanupShell)
		}
	}
}

func TestLifecycleRefineryCleanupRejectsDefaultBranches(t *testing.T) {
	script := loadAgentScript(t, filepath.Join(examplesRoot(t),
		"lifecycle/packs/lifecycle/assets/scripts/lifecycle-refinery-merge.yaml"))
	cleanupShell := shellActionContaining(t, hookTurn(t, script), "git push origin --delete")
	for _, want := range []string{"main", "master"} {
		if !strings.Contains(cleanupShell, want) {
			t.Fatalf("cleanup shell missing default branch guard %q: %q", want, cleanupShell)
		}
	}
}

func TestLifecyclePolecatValidatesBeadIDBeforePathsAndRefs(t *testing.T) {
	script := loadAgentScript(t, filepath.Join(examplesRoot(t),
		"lifecycle/packs/lifecycle/assets/scripts/lifecycle-polecat-claim-handoff.yaml"))
	workShells := strings.Join(shellActions(hookTurn(t, script)), "\n")
	for _, want := range []string{
		"BEAD_ID=\"${GC_SCRIPT_BEAD_ID:-}\"",
		"*[!A-Za-z0-9-]*)",
		"WT=\"/tmp/gc-scripted-wt/$BEAD_ID\"",
		"BRANCH=\"polecat/$BEAD_ID\"",
	} {
		if !strings.Contains(workShells, want) {
			t.Fatalf("polecat shell missing %q: %q", want, workShells)
		}
	}
}

func TestLifecycleRefineryDoesNotReferenceMissingRejectScript(t *testing.T) {
	path := filepath.Join(examplesRoot(t),
		"lifecycle/packs/lifecycle/assets/scripts/lifecycle-refinery-merge.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading refinery script: %v", err)
	}
	if strings.Contains(string(data), "refinery-reject.yaml") {
		t.Fatal("refinery script references missing refinery-reject.yaml")
	}
}

// exampleWorktreeSetupScripts lists the shipped worktree-setup.sh copies that
// demonstrate the agent-worktree provisioning pattern. They are separately
// tracked files that happen to share a name; both must teach the same rule.
func exampleWorktreeSetupScripts(t *testing.T) map[string]string {
	t.Helper()
	root := examplesRoot(t)
	paths := []string{
		"lifecycle/packs/lifecycle/assets/scripts/worktree-setup.sh",
		"t3bridge-gastown/packs/gastown/assets/scripts/worktree-setup.sh",
	}
	out := make(map[string]string, len(paths))
	for _, rel := range paths {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("reading %s: %v", rel, err)
		}
		out[rel] = string(data)
	}
	return out
}

// TestExampleWorktreeSetupScriptsAnchorOnConfiguredDefaultBranch pins the
// pattern the examples exist to demonstrate: a fresh agent worktree is cut
// from origin/<default branch>, never from a possibly-stale local HEAD, and
// the base branch comes from GC_DEFAULT_BRANCH (the rig's configured
// default_branch, handed over by pre_start) before any origin/HEAD probe.
func TestExampleWorktreeSetupScriptsAnchorOnConfiguredDefaultBranch(t *testing.T) {
	// The exact fresh-create line per script: without pinning it, the
	// generic substrings below are all satisfied by the resolve/re-anchor
	// helpers alone, and creation could silently regress to local HEAD.
	creationLine := map[string]string{
		"lifecycle/packs/lifecycle/assets/scripts/worktree-setup.sh":      `create_worktree "$WT" -b "$AGENT_BRANCH" "origin/$BRANCH"`,
		"t3bridge-gastown/packs/gastown/assets/scripts/worktree-setup.sh": `worktree add -b "$agent_branch" "$work_dir" "origin/$BRANCH"`,
	}
	for rel, body := range exampleWorktreeSetupScripts(t) {
		t.Run(rel, func(t *testing.T) {
			for _, want := range []string{
				`GC_DEFAULT_BRANCH`,
				`refs/remotes/origin/HEAD`,
				`fetch origin "$BRANCH"`,
				`"origin/$BRANCH"`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("script does not resolve/anchor on the configured base branch: missing %q", want)
				}
			}
			want, ok := creationLine[rel]
			if !ok {
				t.Fatalf("no pinned fresh-create line for %s; add one to creationLine", rel)
			}
			if !strings.Contains(body, want) {
				t.Errorf("script's fresh-create no longer cuts from origin/$BRANCH: missing %q", want)
			}
		})
	}
}

// TestLifecycleWorktreeSetupRestoresPreStagedEntries is a regression test
// for #9027. gc stages CopyFiles into a pool slot's work dir before
// pre_start, so the lifecycle example's worktree-setup.sh finds
// .gc/settings.json and a sibling .gc/worktrees/ directory there. The
// script moves them aside, creates the worktree, and merges them back with
// the recursive merge_stage_entry. When the recursion shared SRC/DST with
// its caller, the merge of worktrees/ targeted .gc/settings.json/worktrees
// and the script exited 1 with the stage directory left beside the
// worktree.
func TestLifecycleWorktreeSetupRestoresPreStagedEntries(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("worktree-setup.sh is a POSIX sh script")
	}
	script := filepath.Join(examplesRoot(t), "lifecycle", "packs", "lifecycle", "assets", "scripts", "worktree-setup.sh")

	gitEnv := append(os.Environ(), "GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@test",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@test")
	rig := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"commit", "-q", "--allow-empty", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = rig
		cmd.Env = gitEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}

	parent := t.TempDir()
	wt := filepath.Join(parent, "wt")
	staged := map[string]string{
		filepath.Join(".gc", "settings.json"):                        "{}\n",
		filepath.Join(".gc", "worktrees", "x", ".omp", "hooks", "h"): "hook\n",
	}
	for rel, body := range staged {
		path := filepath.Join(wt, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.Command("sh", script, rig, wt, "ws.worker-1")
	cmd.Env = gitEnv
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("worktree-setup.sh on a pre-staged work dir: %v\n%s", err, out)
	}

	for rel, want := range staged {
		got, err := os.ReadFile(filepath.Join(wt, rel))
		if err != nil {
			t.Errorf("pre-staged %s not restored: %v", rel, err)
		} else if string(got) != want {
			t.Errorf("pre-staged %s = %q, want %q", rel, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(wt, ".beads", "redirect")); err != nil {
		t.Errorf("provisioning did not run after the merge: %v", err)
	}
	leaked, err := filepath.Glob(filepath.Join(parent, ".gascity-worktree-stage.*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(leaked) != 0 {
		t.Errorf("stage directories left beside the worktree: %v", leaked)
	}
}

// TestExampleWorktreeSetupScriptsReanchorOnlyWhenLossless pins the reuse rule:
// an existing worktree is re-anchored only on pure git facts (clean tree AND
// HEAD already reachable from the base), never on a heuristic, and the script
// says which path it took. The retired swallowed `git pull --rebase` — which
// silently left agents ~100 commits behind — must stay gone.
func TestExampleWorktreeSetupScriptsReanchorOnlyWhenLossless(t *testing.T) {
	for rel, body := range exampleWorktreeSetupScripts(t) {
		t.Run(rel, func(t *testing.T) {
			for _, want := range []string{
				`status --porcelain`,
				`merge-base --is-ancestor HEAD "origin/$BRANCH"`,
				// The clean+ancestor proofs are about HEAD; checkout -B moves
				// the agent BRANCH ref, so the re-anchor must also refuse when
				// HEAD is detached or on another branch — otherwise unpushed
				// commits on the agent branch are silently orphaned.
				`symbolic-ref --quiet --short HEAD`,
				`left as-is: not on `,
				`checkout -B "$`,
				`left as-is: dirty`,
				`left as-is: unmerged commits`,
				`re-anchored`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("reuse path is not a provably-lossless re-anchor: missing %q", want)
				}
			}
			for _, retired := range []string{
				`pull --rebase`,
				`"$work_dir" HEAD`,
			} {
				if strings.Contains(body, retired) {
					t.Errorf("script still contains retired stale-anchor pattern %q", retired)
				}
			}
		})
	}
}

// TestT3BridgeGastownPreStartPassesDefaultBranch verifies the packs that
// invoke worktree-setup.sh actually hand it the configured branch. Without
// this the plumbing exists but the script always falls back to probing.
func TestT3BridgeGastownPreStartPassesDefaultBranch(t *testing.T) {
	root := filepath.Join(examplesRoot(t), "t3bridge-gastown/packs/gastown/agents")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("reading agents dir: %v", err)
	}
	checked := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(root, entry.Name(), "agent.toml")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		body := string(data)
		if !strings.Contains(body, "worktree-setup.sh") {
			continue
		}
		checked++
		// Single-quoted so an unset default_branch expands to an empty
		// assignment instead of mangling the command line.
		if !strings.Contains(body, `GC_DEFAULT_BRANCH='{{.DefaultBranch}}'`) {
			t.Errorf("%s invokes worktree-setup.sh without passing GC_DEFAULT_BRANCH='{{.DefaultBranch}}'", entry.Name())
		}
	}
	if checked == 0 {
		t.Fatal("no t3bridge-gastown agent invokes worktree-setup.sh; assertion is vacuous")
	}
}

func examplesRoot(t *testing.T) string {
	t.Helper()
	if root := bazeltest.OverrideRoot(); root != "" {
		return filepath.Join(root, "examples")
	}
	_, filename, _, _ := runtime.Caller(0)
	return filepath.Dir(filename)
}

type agentConfig struct {
	StartCommand      string `toml:"start_command"`
	Lifecycle         string `toml:"lifecycle"`
	MaxActiveSessions *int   `toml:"max_active_sessions"`
}

// agentStartCommand decodes the start_command field from an example agent.toml.
func agentStartCommand(t *testing.T, path string) string {
	t.Helper()
	return loadAgentConfig(t, path).StartCommand
}

func loadAgentConfig(t *testing.T, path string) agentConfig {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	var cfg agentConfig
	if _, err := toml.Decode(string(data), &cfg); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	return cfg
}

// agentScript is the subset of the gc agent-script YAML schema these tests
// assert against.
type agentScript struct {
	SchemaVersion string           `yaml:"schema_version"`
	Setup         []map[string]any `yaml:"setup"`
	Turns         []scriptTurn     `yaml:"turns"`
}

// scriptTurn is one entry in a script's turn list: a `when:` predicate and the
// ordered `do:` actions that run when it matches. Each do entry is a
// single-key mapping of action name to argument.
type scriptTurn struct {
	When map[string]any   `yaml:"when"`
	Do   []map[string]any `yaml:"do"`
}

// loadAgentScript reads and parses a YAML agent script.
func loadAgentScript(t *testing.T, path string) agentScript {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading agent script %s: %v", path, err)
	}
	var script agentScript
	if err := yaml.Unmarshal(data, &script); err != nil {
		t.Fatalf("parsing agent script %s: %v", path, err)
	}
	return script
}

// hookTurn returns the turn whose `when:` matches has_work, failing the test if
// no such turn exists.
func hookTurn(t *testing.T, script agentScript) scriptTurn {
	t.Helper()
	for _, turn := range script.Turns {
		if turn.When["hook"] == "has_work" {
			return turn
		}
	}
	t.Fatal("agent script has no has_work hook turn")
	return scriptTurn{}
}

// dictAction returns the argument of the named action (e.g. bd_update,
// mail_send) as a string-keyed mapping, failing if the action is absent from
// the turn or its argument is not a mapping.
func dictAction(t *testing.T, turn scriptTurn, action string) map[string]any {
	t.Helper()
	for _, entry := range turn.Do {
		arg, ok := entry[action]
		if !ok {
			continue
		}
		m, ok := arg.(map[string]any)
		if !ok {
			t.Fatalf("action %q is %T, want a mapping", action, arg)
		}
		return m
	}
	t.Fatalf("turn has no %q action", action)
	return nil
}

// stringField returns m[key] as a string, failing if it is absent or not a string.
func stringField(t *testing.T, m map[string]any, key string) string {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("mapping has no %q field", key)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("field %q is %T, want string", key, v)
	}
	return s
}

func shellActions(turn scriptTurn) []string {
	return stringActionsFromList(turn.Do, "shell")
}

func shellActionContaining(t *testing.T, turn scriptTurn, needle string) string {
	t.Helper()
	for _, shell := range shellActions(turn) {
		if strings.Contains(shell, needle) {
			return shell
		}
	}
	t.Fatalf("turn has no shell action containing %q", needle)
	return ""
}

func stringActionsFromList(actions []map[string]any, action string) []string {
	var out []string
	for _, entry := range actions {
		arg, ok := entry[action]
		if !ok {
			continue
		}
		if s, ok := arg.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

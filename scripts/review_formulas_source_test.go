package scripts_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These are local workflow-contract tests. They execute the checked-in gate
// scripts and interpolate its actual checkout/credential expressions; they do
// not dispatch Actions, fetch GitHub objects, or use farm credentials.
type reviewSourceFixture struct {
	root                         string
	branch, ancestor, tag, other string
}

func newReviewSourceFixture(t *testing.T) reviewSourceFixture {
	t.Helper()
	dir := t.TempDir()
	// "other" exists in the object database and under a pull ref, but no
	// permitted branch or tag contains it. Object existence is insufficient.
	script := `
mkdir -p gastownhall/gascity
git -C gastownhall/gascity init -q --initial-branch=main
git -C gastownhall/gascity -c user.name=Fixture -c user.email=fixture@example.invalid commit -q --allow-empty -m ancestor
git -C gastownhall/gascity rev-parse HEAD >ancestor
git -C gastownhall/gascity -c user.name=Fixture -c user.email=fixture@example.invalid commit -q --allow-empty -m branch
git -C gastownhall/gascity rev-parse HEAD >branch
tree=$(git -C gastownhall/gascity rev-parse 'HEAD^{tree}')
parent=$(cat branch)
tag=$(printf 'tag-only\n' | git -C gastownhall/gascity commit-tree "$tree" -p "$parent")
git -C gastownhall/gascity update-ref refs/tags/trusted "$tag"
printf '%s\n' "$tag" >tag
other=$(printf 'object-only\n' | git -C gastownhall/gascity commit-tree "$tree" -p "$parent")
git -C gastownhall/gascity update-ref refs/pull/7/head "$other"
git -C gastownhall/gascity cat-file -e "$other^{commit}"
test -z "$(git -C gastownhall/gascity for-each-ref --contains="$other" refs/heads refs/tags)"
printf '%s\n' "$other" >other
mkdir -p contributor
git clone -q --bare gastownhall/gascity contributor/gascity
git -C contributor/gascity update-ref refs/heads/topic "$other"
`
	env := reviewSourceGitEnv(dir)
	if log, err := runWorkflowStepScript(t, dir, script, env); err != nil {
		t.Fatalf("create local source refs: %v\n%s", err, log)
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(data))
	}
	return reviewSourceFixture{root: dir, branch: read("branch"), ancestor: read("ancestor"), tag: read("tag"), other: read("other")}
}

func reviewSourceGitEnv(root string) map[string]string {
	return map[string]string{
		"HOME": root, "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.DevNull,
		"GIT_AUTHOR_NAME": "Fixture", "GIT_AUTHOR_EMAIL": "fixture@example.invalid",
		"GIT_COMMITTER_NAME": "Fixture", "GIT_COMMITTER_EMAIL": "fixture@example.invalid",
		"GIT_TERMINAL_PROMPT": "0", "GIT_ALLOW_PROTOCOL": "file",
		"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "url.file://" + root + "/.insteadOf",
		"GIT_CONFIG_VALUE_0": "https://github.com/",
	}
}

func reviewSourceContext(f reviewSourceFixture) map[string]string {
	return map[string]string{
		"github.event_name": "workflow_dispatch", "github.repository": "gastownhall/gascity",
		"github.repository_owner_id": "255961667", "github.sha": f.branch,
		"github.ref": "refs/heads/main", "github.server_url": "file://" + f.root,
		"github.event.pull_request.head.repo.full_name": "gastownhall/gascity",
		"inputs.head_repo": "", "inputs.head_sha": f.branch,
		"vars.RBE_WEST_WORKERS": "true", "secrets.RBE_WEST_EXECUTOR": "fixture-executor",
		"secrets.RBE_TLS_CERT": "fixture-certificate", "secrets.RBE_TLS_KEY": "fixture-key",
	}
}

// runReviewSourceGate executes the source-verification and mode steps in
// workflow order. Checkout and path/routing reporting are outside this proof;
// their source expressions are checked separately. No downloaded action runs.
func runReviewSourceGate(t *testing.T, f reviewSourceFixture, ctx map[string]string) (map[string]string, bool) {
	t.Helper()
	ctx = maps.Clone(ctx)
	dir := t.TempDir()
	ctx["runner.temp"], ctx["github.workspace"] = dir, dir
	wf := readCriticalPathWorkflow(t, "review-formulas.yml")
	modeRan := false
	for _, step := range wf.Jobs["gate"].Steps {
		if step.Uses != "" || step.ID == "gate" || step.Name == "Report routing decision" {
			continue
		}
		if step.If != "" {
			v, err := evalGHExpr(step.If, ctx)
			if err != nil {
				t.Fatalf("gate step %q condition: %v", step.Name, err)
			}
			if !ghTruthy(v) {
				continue
			}
		}
		outFile := filepath.Join(dir, "outputs")
		if err := os.WriteFile(outFile, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		env := reviewSourceGitEnv(f.root)
		env["GITHUB_OUTPUT"], env["GITHUB_STEP_SUMMARY"] = outFile, filepath.Join(dir, "summary")
		env["RUNNER_TEMP"], env["GITHUB_WORKSPACE"] = dir, dir
		for _, layer := range []map[string]string{wf.Env, wf.Jobs["gate"].Env, step.Env} {
			for key, value := range layer {
				env[key] = interpolateGH(t, value, ctx)
			}
		}
		log, err := runWorkflowStepScript(t, dir, interpolateGH(t, step.Run, ctx), env)
		if err != nil && !step.ContinueOnError {
			t.Logf("gate refused at %q: %v\n%s", step.Name, err, log)
			return ctx, false
		}
		data, readErr := os.ReadFile(outFile)
		if readErr != nil {
			t.Fatal(readErr)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			key, value, ok := strings.Cut(line, "=")
			if ok {
				ctx["steps."+step.ID+".outputs."+key] = value
			}
		}
		if step.ID == "mode" {
			modeRan = true
			break
		}
	}
	if !modeRan {
		t.Fatal("gate completed without executing its mode decision")
	}
	for key, value := range wf.Jobs["gate"].Outputs {
		ctx["needs.gate.outputs."+key] = interpolateGH(t, value, ctx)
	}
	return ctx, true
}

func TestReviewFormulasManualSourceMembership(t *testing.T) {
	f := newReviewSourceFixture(t)
	cases := []struct {
		name, repo, sha string
		trusted         bool
	}{
		{"own branch", "", f.branch, true},
		{"own ancestor", "gastownhall/gascity", f.ancestor, true},
		{"own tag only", "", f.tag, true},
		{"object outside own refs omitted repo", "", f.other, false},
		{"object outside own refs explicit repo", "gastownhall/gascity", f.other, false},
		{"unknown omitted repo", "", strings.Repeat("f", 40), false},
		{"unknown explicit repo", "gastownhall/gascity", strings.Repeat("f", 40), false},
		{"invalid commit", "", "not-a-commit", false},
		// The check and the shard's checkout must name one commit, so only a
		// full commit id counts: a name of an own ref can move between them.
		{"own branch name instead of commit id", "", "main", false},
		{"abbreviated own commit id", "", f.branch[:12], false},
		{"explicit fork", "contributor/gascity", f.other, false},
		{"fork spelling with own commit", "contributor/gascity", f.branch, false},
		{"omitted sha uses own github sha", "", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := reviewSourceContext(f)
			ctx["inputs.head_repo"], ctx["inputs.head_sha"] = tc.repo, tc.sha
			got, accepted := runReviewSourceGate(t, f, ctx)
			mode := got["needs.gate.outputs.mode"]
			if tc.trusted && (!accepted || mode != "remote") {
				t.Errorf("verified own source: accepted=%t mode=%q, want remote", accepted, mode)
			}
			if !tc.trusted && accepted && mode != "cache" && mode != "local" {
				t.Errorf("source outside permitted own refs: mode=%q, want a secret-free mode or refusal", mode)
			}
		})
	}
}

func TestReviewFormulasSourceVerificationFailsClosed(t *testing.T) {
	f := newReviewSourceFixture(t)
	for _, name := range []string{"missing requested and fallback commit", "fallback outside own refs", "unreadable own source"} {
		t.Run(name, func(t *testing.T) {
			ctx := reviewSourceContext(f)
			fixture := f
			switch name {
			case "unreadable own source":
				fixture.root = filepath.Join(t.TempDir(), "missing")
				ctx["github.server_url"] = "file://" + fixture.root
			case "fallback outside own refs":
				ctx["inputs.head_sha"], ctx["github.sha"] = "", f.other
			default:
				ctx["inputs.head_sha"], ctx["github.sha"] = "", ""
			}
			got, accepted := runReviewSourceGate(t, fixture, ctx)
			if mode := got["needs.gate.outputs.mode"]; accepted && mode != "cache" && mode != "local" {
				t.Errorf("missing/unreadable source verification: mode=%q, want secret-free mode or refusal", mode)
			}
		})
	}
}

func TestReviewFormulasExecutionModeControls(t *testing.T) {
	f := newReviewSourceFixture(t)
	cases := []struct {
		name, mode string
		context    map[string]string
	}{
		{"push", "remote", map[string]string{"github.event_name": "push"}},
		{"own PR", "remote", map[string]string{"github.event_name": "pull_request"}},
		{"fork PR", "cache", map[string]string{"github.event_name": "pull_request", "github.event.pull_request.head.repo.full_name": "contributor/gascity"}},
		{"label dispatch fork", "cache", map[string]string{"inputs.head_repo": "contributor/gascity", "inputs.head_sha": f.other, "inputs.pr_number": "7", "inputs.head_ref": "topic"}},
		{"RBE disabled", "cache", map[string]string{"vars.RBE_WEST_WORKERS": "false"}},
		{"no executor", "cache", map[string]string{"secrets.RBE_WEST_EXECUTOR": ""}},
		{"fork repository own push", "local", map[string]string{"github.event_name": "push", "github.repository": "contributor/gascity", "github.repository_owner_id": "123"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := reviewSourceContext(f)
			maps.Copy(ctx, tc.context)
			got, accepted := runReviewSourceGate(t, f, ctx)
			if !accepted || got["needs.gate.outputs.mode"] != tc.mode {
				t.Errorf("accepted=%t mode=%q, want %s", accepted, got["needs.gate.outputs.mode"], tc.mode)
			}
			for _, step := range readCriticalPathWorkflow(t, "review-formulas.yml").Jobs["review-formulas-shard"].Steps {
				if step.Uses != "./.github/actions/setup-bazel" {
					continue
				}
				for key, secret := range map[string]string{"BAZEL_REMOTE_EXECUTOR": "secrets.RBE_WEST_EXECUTOR", "RBE_TLS_CERT": "secrets.RBE_TLS_CERT", "RBE_TLS_KEY": "secrets.RBE_TLS_KEY"} {
					want := ""
					if tc.mode == "remote" {
						want = ctx[secret]
					}
					if actual := interpolateGH(t, step.Env[key], got); actual != want {
						t.Errorf("%s credential binding differs from mode %s contract", key, tc.mode)
					}
				}
			}
		})
	}
}

func TestReviewFormulasUnverifiedSourceGetsNoFarmCredentials(t *testing.T) {
	f := newReviewSourceFixture(t)
	wf := readCriticalPathWorkflow(t, "review-formulas.yml")
	ctx := reviewSourceContext(f)
	ctx["inputs.head_sha"] = f.other
	got, accepted := runReviewSourceGate(t, f, ctx)
	if !accepted {
		return // A refused gate prevents the dependent shard from starting.
	}
	checked := 0
	for jobName, job := range wf.Jobs {
		for _, step := range job.Steps {
			for _, layer := range []map[string]string{step.Env, step.With} {
				for key, value := range layer {
					if !strings.Contains(value, "secrets.RBE_") {
						continue
					}
					// HAS_EXECUTOR carries availability, never its secret value.
					if key == "HAS_EXECUTOR" {
						if value != "${{ secrets.RBE_WEST_EXECUTOR != '' }}" {
							t.Errorf("%s/%s: HAS_EXECUTOR must contain only availability", jobName, step.Name)
						}
						continue
					}
					checked++
					if actual := interpolateGH(t, value, got); actual != "" {
						t.Errorf("unverified source receives %s at %s/%s", key, jobName, step.Name)
					}
				}
			}
		}
	}
	if checked < 3 {
		t.Fatalf("checked %d farm secret bindings; expected executor, certificate and key", checked)
	}
}

func TestReviewFormulasCheckoutBindings(t *testing.T) {
	f := newReviewSourceFixture(t)
	wf := readCriticalPathWorkflow(t, "review-formulas.yml")
	for _, inputSHA := range []string{f.ancestor, ""} {
		t.Run(fmt.Sprintf("requested_sha_%s", inputSHA), func(t *testing.T) {
			ctx := reviewSourceContext(f)
			ctx["inputs.head_sha"] = inputSHA
			got, accepted := runReviewSourceGate(t, f, ctx)
			if !accepted {
				t.Fatal("verified source unexpectedly refused")
			}
			wantSHA := inputSHA
			if wantSHA == "" {
				wantSHA = f.branch
			}
			for _, jobName := range []string{"gate", "review-formulas-shard"} {
				checkouts := 0
				for _, step := range wf.Jobs[jobName].Steps {
					if !strings.HasPrefix(step.Uses, "actions/checkout@") {
						continue
					}
					checkouts++
					if repo, sha := interpolateGH(t, step.With["repository"], got), interpolateGH(t, step.With["ref"], got); repo != ctx["github.repository"] || sha != wantSHA {
						t.Errorf("%s checks out %s@%s, want verified %s@%s", jobName, repo, sha, ctx["github.repository"], wantSHA)
					}
					if step.With["persist-credentials"] != "false" {
						t.Errorf("%s checkout must keep persist-credentials=false", jobName)
					}
				}
				if checkouts != 1 {
					t.Errorf("%s: checked %d checkout bindings, want 1", jobName, checkouts)
				}
			}
		})
	}
}

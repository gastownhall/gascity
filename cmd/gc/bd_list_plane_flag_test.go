package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

// bdListHelpWithPlaneFlag is an excerpt of OSS bd v1.3.4's `bd list --help`.
const bdListHelpWithPlaneFlag = `List issues

Usage:
  bd list [flags]

Flags:
      --all                          Show all issues including closed (overrides default filter)
  -a, --assignee string              Filter by assignee
  -h, --help                         help for list
      --include-ephemeral            Include ephemeral wisp-plane rows in output (normally hidden)
      --include-gates                Include gate issues in output (normally hidden)
      --include-infra                Include infrastructure beads (agent/role/message) in output

Global Flags:
      --actor string              Actor name for audit trail (default: $BEADS_ACTOR, git user.name, $USER)
      --json                      Output in JSON format
`

// bdListHelpWithoutPlaneFlag is the same excerpt of OSS bd v1.3.0's, whose
// `bd list` has no --include-ephemeral.
const bdListHelpWithoutPlaneFlag = `List issues

Usage:
  bd list [flags]

Flags:
      --all                          Show all issues including closed (overrides default filter)
  -a, --assignee string              Filter by assignee
  -h, --help                         help for list
      --include-gates                Include gate issues in output (normally hidden)
      --include-infra                Include infrastructure beads (agent/role/message) in output

Global Flags:
      --actor string              Actor name for audit trail (default: $BEADS_ACTOR, git user.name, $USER)
      --json                      Output in JSON format
`

// stubBdListHelp answers every `bd list --help` probe with help and err. It
// returns the binaries the probe was run for.
func stubBdListHelp(t *testing.T, help string, err error) *[]string {
	t.Helper()
	asked := []string{}
	old := initRunBdListHelp
	initRunBdListHelp = func(binary string) (string, error) {
		asked = append(asked, binary)
		return help, err
	}
	t.Cleanup(func() { initRunBdListHelp = old })
	return &asked
}

// writeBdCompatibilityCity writes a city.toml for the given beads provider
// and [beads] bd_compatibility ("" leaves it unset), with one agent, whose
// sessions run the reads that bd-1.0.5 makes pass the flag.
func writeBdCompatibilityCity(t *testing.T, provider, compat string) string {
	t.Helper()
	dir := t.TempDir()
	body := "[workspace]\nname = \"scratch\"\n\n[[agent]]\nname = \"worker\"\nstart_command = \"fake-agent\"\n\n[beads]\nprovider = \"" + provider + "\"\n"
	if compat != "" {
		body += "bd_compatibility = \"" + compat + "\"\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(body), 0o644); err != nil {
		t.Fatalf("writing city.toml: %v", err)
	}
	return dir
}

// planeFlagAgent is one agent of a planeFlagCity: it runs provider "fake",
// or a start_command, with env of its own.
type planeFlagAgent struct {
	name         string
	env          map[string]string
	startCommand bool
}

// planeFlagCity is what decides the PATHs a bd-1.0.5 city's sessions start
// with: [workspace.env], provider "fake"'s env, and its agents.
type planeFlagCity struct {
	workspaceEnv map[string]string
	providerEnv  map[string]string
	agents       []planeFlagAgent
}

// fakeWorker is the city's usual agent, "worker", which runs provider
// "fake".
var fakeWorker = planeFlagAgent{name: "worker"}

// writeEnvTable writes a TOML table of env, if it has any entry.
func writeEnvTable(body *strings.Builder, table string, env map[string]string) {
	if len(env) == 0 {
		return
	}
	fmt.Fprintf(body, "[%s]\n", table)
	for _, key := range slices.Sorted(maps.Keys(env)) {
		fmt.Fprintf(body, "%s = %q\n", key, env[key])
	}
	body.WriteString("\n")
}

// writePlaneFlagCity writes the bd-1.0.5 city.toml city describes and returns
// the city directory. Provider "fake" is declared only when an agent runs it.
func writePlaneFlagCity(t *testing.T, city planeFlagCity) string {
	t.Helper()
	var body strings.Builder
	body.WriteString("[workspace]\nname = \"scratch\"\n\n")
	writeEnvTable(&body, "workspace.env", city.workspaceEnv)
	if slices.ContainsFunc(city.agents, func(a planeFlagAgent) bool { return !a.startCommand }) {
		body.WriteString("[providers.fake]\ncommand = \"fake-agent\"\n\n")
		writeEnvTable(&body, "providers.fake.env", city.providerEnv)
	}
	for _, a := range city.agents {
		fmt.Fprintf(&body, "[[agent]]\nname = %q\n", a.name)
		if a.startCommand {
			body.WriteString("start_command = \"fake-agent\"\n\n")
		} else {
			body.WriteString("provider = \"fake\"\n\n")
		}
		writeEnvTable(&body, "agent.env", a.env)
	}
	body.WriteString("[beads]\nprovider = \"bd\"\nbd_compatibility = \"" + config.BeadsBDCompatibility105 + "\"\n")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(body.String()), 0o644); err != nil {
		t.Fatalf("writing city.toml: %v", err)
	}
	return dir
}

// bdListHelpAnswer is what a fake bd's `bd list --help` probe returns.
type bdListHelpAnswer struct {
	help string
	err  error
}

// planeFlagWorld is one test's view of every place a session's bd may come
// from: gc's own directory, directories for [workspace.env], provider and
// agent env PATHs to pin, gc's PATH, and the home directory whose
// ~/.local/bin the supervisor's PATH puts first. Each starts empty; place puts
// a fake bd in one, and the `bd list --help` probe answers for each fake as
// place was told.
type planeFlagWorld struct {
	gcDir, workspaceDir, providerDir, agentDir, pathDir, home string
	answers                                                   map[string]bdListHelpAnswer
	asked                                                     []string
}

func newPlaneFlagWorld(t *testing.T) *planeFlagWorld {
	t.Helper()
	w := &planeFlagWorld{
		gcDir:        t.TempDir(),
		workspaceDir: t.TempDir(),
		providerDir:  t.TempDir(),
		agentDir:     t.TempDir(),
		pathDir:      t.TempDir(),
		home:         t.TempDir(),
		answers:      map[string]bdListHelpAnswer{},
	}
	t.Setenv("HOME", w.home)
	t.Setenv("PATH", w.pathDir)
	oldGC := bdListPlaneFlagGCBinary
	bdListPlaneFlagGCBinary = func() (string, error) { return filepath.Join(w.gcDir, "gc"), nil }
	t.Cleanup(func() { bdListPlaneFlagGCBinary = oldGC })
	oldHelp := initRunBdListHelp
	initRunBdListHelp = func(binary string) (string, error) {
		w.asked = append(w.asked, binary)
		answer, ok := w.answers[binary]
		if !ok {
			return "", fmt.Errorf("%s is not a fake bd of this test", binary)
		}
		return answer.help, answer.err
	}
	t.Cleanup(func() { initRunBdListHelp = oldHelp })
	return w
}

// place puts a fake bd in dir whose `bd list --help` answers help and err,
// and returns its path.
func (w *planeFlagWorld) place(t *testing.T, dir, help string, err error) string {
	t.Helper()
	if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
		t.Fatalf("creating %s: %v", dir, mkErr)
	}
	path := filepath.Join(dir, "bd")
	if writeErr := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); writeErr != nil {
		t.Fatalf("writing %s: %v", path, writeErr)
	}
	w.answers[path] = bdListHelpAnswer{help: help, err: err}
	return path
}

// workspacePATH is an env PATH that puts dir ahead of the launcher's PATH,
// the way a city pins its bd.
func workspacePATH(dir string) string {
	return dir + string(os.PathListSeparator) + "$PATH"
}

func TestBdListHelpDeclaresPlaneFlag(t *testing.T) {
	for _, tc := range []struct {
		name    string
		help    string
		want    bool
		wantErr bool
	}{
		{name: "bd v1.3.4 declares it", help: bdListHelpWithPlaneFlag, want: true},
		{name: "bd v1.3.0 does not", help: bdListHelpWithoutPlaneFlag, want: false},
		{
			name: "a mention in another flag's usage is not a declaration",
			help: "Usage:\n  bd list [flags]\n\nFlags:\n      --all   Show all issues (see also --include-ephemeral)\n",
			want: false,
		},
		{
			name: "a longer flag sharing the name is not it",
			help: "Flags:\n      --include-ephemeral-only   Only wisp-plane rows\n",
			want: false,
		},
		{
			name: "a global flag is taken by bd list too",
			help: "Flags:\n      --all   Show all\n\nGlobal Flags:\n      --include-ephemeral   Include wisp-plane rows\n",
			want: true,
		},
		{
			name: "a shorthand declaration counts",
			help: "Flags:\n  -E, --include-ephemeral   Include wisp-plane rows\n",
			want: true,
		},
		{
			name:    "output that lists no flags gives no verdict",
			help:    "Error: unknown command \"list\" for \"bd\"\n",
			wantErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := bdListHelpDeclaresPlaneFlag(tc.help)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("bdListHelpDeclaresPlaneFlag = %v, nil; want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("bdListHelpDeclaresPlaneFlag: %v", err)
			}
			if got != tc.want {
				t.Fatalf("bdListHelpDeclaresPlaneFlag = %v, want %v", got, tc.want)
			}
		})
	}
}

// The requirement must not drift from the read that needs it: under
// bd-1.0.5 the generated work query passes exactly bdListPlaneFlag to the
// crash-recovery `bd list`, and otherwise it passes no plane flag there and
// the requirement is off. The read runs a bare `bd`, which is why
// bdListPlaneFlagReaders judges the bds on PATH and never BD_BIN's.
func TestWorkQueryListsBdWispPlaneMatchesTheGeneratedRead(t *testing.T) {
	read := "bd list --status in_progress " + bdListPlaneFlag + " "
	for _, tc := range []struct {
		compat string
		lists  bool
	}{
		{compat: config.BeadsBDCompatibility105, lists: true},
		{compat: config.BeadsBDCompatibility104, lists: false},
		{compat: "", lists: false},
	} {
		t.Run("compat="+tc.compat, func(t *testing.T) {
			cfg := &config.City{Beads: config.BeadsConfig{BDCompatibility: tc.compat}}
			if got := workQueryListsBdWispPlane(cfg); got != tc.lists {
				t.Fatalf("workQueryListsBdWispPlane = %v, want %v", got, tc.lists)
			}
			query := (&config.Agent{Name: "worker"}).EffectiveWorkQueryFor(config.QueryTopology{Beads: cfg.Beads})
			if got := strings.Contains(query, read); got != tc.lists {
				t.Fatalf("work query carries %q = %v, want %v:\n%s", read, got, tc.lists, query)
			}
			if strings.Contains(query, "BD_BIN") {
				t.Fatalf("work query names BD_BIN, but bdListPlaneFlagReaders judges only the bds a bare bd runs; judge BD_BIN's bd too:\n%s", query)
			}
		})
	}
	if workQueryListsBdWispPlane(nil) {
		t.Fatal("workQueryListsBdWispPlane(nil) = true, want false")
	}
}

// TestCheckHardDependenciesRequiresBdListPlaneFlagUnderBD105 pins the
// bd-1.0.5 floor where operators meet it. OSS bd v1.3.0 passes the version
// floor, but its `bd list` lacks --include-ephemeral, so the reads that pass
// it would fail: gc start refuses it and names it. The check reads bd's help
// once per bd, though gc's PATH and the supervisor's expansion of it both find
// this one, and a help it cannot read gives no verdict, as an unreadable
// version line gives none to the floor.
func TestCheckHardDependenciesRequiresBdListPlaneFlagUnderBD105(t *testing.T) {
	for _, tc := range []struct {
		name   string
		help   string
		err    error
		refuse bool
	}{
		{name: "bd lacks the flag", help: bdListHelpWithoutPlaneFlag, refuse: true},
		{name: "bd takes the flag", help: bdListHelpWithPlaneFlag},
		{name: "help unreadable", err: errors.New("exit status 2")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_BEADS", "bd")
			stubInitDependencyChecks(t)
			w := newPlaneFlagWorld(t)
			bd := w.place(t, w.pathDir, tc.help, tc.err)

			missing := assertPlatformFindings(t, checkHardDependencies(writeBdCompatibilityCity(t, "bd", config.BeadsBDCompatibility105)), managedDoltLifecycleDep)
			if !slices.Equal(w.asked, []string{bd}) {
				t.Fatalf("bd list --help ran for %q, want %s once", w.asked, bd)
			}
			if !tc.refuse {
				if len(missing) != 0 {
					t.Fatalf("missing deps = %v, want none", missingDepNames(missing))
				}
				return
			}
			want := bdListPlaneFlagRequirement() + ": " + bd + " (first on gc's PATH) does not take it"
			if len(missing) != 1 || missing[0].name != want {
				t.Fatalf("missing deps = %q, want only %q", missingDepNames(missing), want)
			}
			if missing[0].installHint != bdListPlaneFlagFixHint {
				t.Fatalf("install hint = %q, want %q", missing[0].installHint, bdListPlaneFlagFixHint)
			}
		})
	}
}

// Without bd-1.0.5, or without bd at all, no work query passes the flag, so
// gc start neither asks bd's help nor refuses a bd that lacks it.
func TestCheckHardDependenciesAsksNoBdListHelpWithoutBD105(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider string
		compat   string
	}{
		{name: "bd-1.0.4", provider: "bd", compat: config.BeadsBDCompatibility104},
		{name: "unset", provider: "bd", compat: ""},
		{name: "bd-1.0.5 on a file store", provider: "file", compat: config.BeadsBDCompatibility105},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_BEADS", tc.provider)
			stubInitDependencyChecks(t)
			asked := stubBdListHelp(t, bdListHelpWithoutPlaneFlag, nil)

			missing := assertPlatformFindings(t, checkHardDependencies(writeBdCompatibilityCity(t, tc.provider, tc.compat)), managedDoltLifecycleDep)
			if len(*asked) != 0 {
				t.Fatalf("bd list --help ran for %v, want no probe", *asked)
			}
			for _, name := range missingDepNames(missing) {
				if strings.HasPrefix(name, bdListPlaneFlagRequirement()) {
					t.Fatalf("missing deps = %v, want no %q", missingDepNames(missing), bdListPlaneFlagRequirement())
				}
			}
		})
	}
}

// TestBdListPlaneFlagJudgesTheBdsTheReadsRun pins which bds the requirement
// is judged on, through gc start and gc doctor alike. Only sessions run a
// bd-1.0.5 read, and each runs the first bd on its PATH, never BD_BIN. So the
// bds judged are the first on each PATH an agent's sessions start with (the
// last of [workspace.env], its provider's env and its own env to set PATH,
// expanded under gc's PATH and the supervisor's, else that PATH itself), and
// the bd beside gc, which the reconciler and the API put first. A bd no
// session runs is not judged, however it sits on gc's PATH. Both commands ask
// the same bds, and gc start refuses exactly the bds the doctor reports, each
// named with where gc found it.
func TestBdListPlaneFlagJudgesTheBdsTheReadsRun(t *testing.T) {
	type outcome struct {
		city    planeFlagCity
		probed  []string
		lacking []bdListPlaneFlagReader
		// doctor is the doctor message a city with nothing lacking gets, when
		// the row pins it.
		doctor string
	}
	for _, tc := range []struct {
		name    string
		arrange func(t *testing.T, w *planeFlagWorld) outcome
	}{
		{
			// The iteration-1 failure: the sessions run the pinned bd, which
			// rejects the flag, though gc's own bd takes it.
			name: "workspace PATH pins a bd without the flag ahead of gc's capable one",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				pinned := w.place(t, w.workspaceDir, bdListHelpWithoutPlaneFlag, nil)
				w.place(t, w.pathDir, bdListHelpWithPlaneFlag, nil)
				return outcome{
					city:    planeFlagCity{workspaceEnv: map[string]string{"PATH": workspacePATH(w.workspaceDir)}, agents: []planeFlagAgent{fakeWorker}},
					probed:  []string{pinned},
					lacking: []bdListPlaneFlagReader{{path: pinned, found: "first on [workspace.env] PATH"}},
				}
			},
		},
		{
			// The pin shadows gc's bd on every session's PATH, so no session
			// runs gc's bd and the city is not refused over it.
			name: "workspace PATH pins a capable bd ahead of gc's bd without the flag",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				pinned := w.place(t, w.workspaceDir, bdListHelpWithPlaneFlag, nil)
				w.place(t, w.pathDir, bdListHelpWithoutPlaneFlag, nil)
				w.place(t, filepath.Join(w.home, ".local", "bin"), bdListHelpWithoutPlaneFlag, nil)
				return outcome{
					city:   planeFlagCity{workspaceEnv: map[string]string{"PATH": workspacePATH(w.workspaceDir)}, agents: []planeFlagAgent{fakeWorker}},
					probed: []string{pinned},
				}
			},
		},
		{
			name: "a workspace PATH that does not reach $PATH is all the sessions search",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				pinned := w.place(t, w.workspaceDir, bdListHelpWithPlaneFlag, nil)
				w.place(t, w.pathDir, bdListHelpWithoutPlaneFlag, nil)
				return outcome{
					city:   planeFlagCity{workspaceEnv: map[string]string{"PATH": w.workspaceDir}, agents: []planeFlagAgent{fakeWorker}},
					probed: []string{pinned},
				}
			},
		},
		{
			// A pinned directory holding no bd leaves the search to $PATH.
			name: "workspace PATH pins a directory with no bd ahead of gc's bd without the flag",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				ambient := w.place(t, w.pathDir, bdListHelpWithoutPlaneFlag, nil)
				return outcome{
					city:    planeFlagCity{workspaceEnv: map[string]string{"PATH": workspacePATH(w.workspaceDir)}, agents: []planeFlagAgent{fakeWorker}},
					probed:  []string{ambient},
					lacking: []bdListPlaneFlagReader{{path: ambient, found: "first on [workspace.env] PATH"}},
				}
			},
		},
		{
			// In a session the supervisor starts, $PATH is the supervisor's,
			// which puts ~/.local/bin ahead of gc's PATH.
			name: "workspace PATH reaches a supervisor's ~/.local/bin bd without the flag through $PATH",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				ambient := w.place(t, w.pathDir, bdListHelpWithPlaneFlag, nil)
				local := w.place(t, filepath.Join(w.home, ".local", "bin"), bdListHelpWithoutPlaneFlag, nil)
				return outcome{
					city:    planeFlagCity{workspaceEnv: map[string]string{"PATH": workspacePATH(w.workspaceDir)}, agents: []planeFlagAgent{fakeWorker}},
					probed:  []string{ambient, local},
					lacking: []bdListPlaneFlagReader{{path: local, found: "first on [workspace.env] PATH with $PATH as the supervisor's"}},
				}
			},
		},
		{
			// No read runs BD_BIN, so a capable one does not save the city.
			name: "BD_BIN names a capable bd and PATH has one without the flag",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				pin := w.place(t, t.TempDir(), bdListHelpWithPlaneFlag, nil)
				ambient := w.place(t, w.pathDir, bdListHelpWithoutPlaneFlag, nil)
				return outcome{
					city:    planeFlagCity{workspaceEnv: map[string]string{"BD_BIN": pin}, agents: []planeFlagAgent{fakeWorker}},
					probed:  []string{ambient},
					lacking: []bdListPlaneFlagReader{{path: ambient, found: "first on gc's PATH"}},
				}
			},
		},
		{
			// ...and an incapable one does not fail it.
			name: "BD_BIN names a bd without the flag and PATH has a capable one",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				pin := w.place(t, t.TempDir(), bdListHelpWithoutPlaneFlag, nil)
				ambient := w.place(t, w.pathDir, bdListHelpWithPlaneFlag, nil)
				return outcome{
					city:   planeFlagCity{workspaceEnv: map[string]string{"BD_BIN": pin}, agents: []planeFlagAgent{fakeWorker}},
					probed: []string{ambient},
				}
			},
		},
		{
			// With no env PATH, sessions the installed supervisor starts
			// inherit its PATH, which puts ~/.local/bin ahead of gc's.
			name: "the supervisor's PATH puts a ~/.local/bin bd without the flag first",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				ambient := w.place(t, w.pathDir, bdListHelpWithPlaneFlag, nil)
				local := w.place(t, filepath.Join(w.home, ".local", "bin"), bdListHelpWithoutPlaneFlag, nil)
				return outcome{
					city:    planeFlagCity{agents: []planeFlagAgent{fakeWorker}},
					probed:  []string{ambient, local},
					lacking: []bdListPlaneFlagReader{{path: local, found: "first on the supervisor's PATH"}},
				}
			},
		},
		{
			// The reconciler and the API start a session's PATH with gc's
			// directory, so a bd there shadows the pin.
			name: "a bd beside gc lacks the flag",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				beside := w.place(t, w.gcDir, bdListHelpWithoutPlaneFlag, nil)
				pinned := w.place(t, w.workspaceDir, bdListHelpWithPlaneFlag, nil)
				return outcome{
					city:    planeFlagCity{workspaceEnv: map[string]string{"PATH": workspacePATH(w.workspaceDir)}, agents: []planeFlagAgent{fakeWorker}},
					probed:  []string{beside, pinned},
					lacking: []bdListPlaneFlagReader{{path: beside, found: "beside gc"}},
				}
			},
		},
		{
			// gc session new and the CLI's resume put no directory first, so
			// the sessions they start run the pin, though the reconciler's
			// and the API's run the capable bd beside gc.
			name: "a capable bd beside gc does not cover a workspace pin without the flag",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				beside := w.place(t, w.gcDir, bdListHelpWithPlaneFlag, nil)
				pinned := w.place(t, w.workspaceDir, bdListHelpWithoutPlaneFlag, nil)
				return outcome{
					city:    planeFlagCity{workspaceEnv: map[string]string{"PATH": workspacePATH(w.workspaceDir)}, agents: []planeFlagAgent{fakeWorker}},
					probed:  []string{beside, pinned},
					lacking: []bdListPlaneFlagReader{{path: pinned, found: "first on [workspace.env] PATH"}},
				}
			},
		},
		{
			// The provider's env comes after [workspace.env] in the merge.
			name: "a provider's env PATH pins a bd without the flag ahead of a capable workspace pin",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				w.place(t, w.workspaceDir, bdListHelpWithPlaneFlag, nil)
				provider := w.place(t, w.providerDir, bdListHelpWithoutPlaneFlag, nil)
				return outcome{
					city: planeFlagCity{
						workspaceEnv: map[string]string{"PATH": workspacePATH(w.workspaceDir)},
						providerEnv:  map[string]string{"PATH": workspacePATH(w.providerDir)},
						agents:       []planeFlagAgent{fakeWorker},
					},
					probed:  []string{provider},
					lacking: []bdListPlaneFlagReader{{path: provider, found: `first on the env PATH of provider "fake"`}},
				}
			},
		},
		{
			// ...and a workspace pin it shadows for every agent is run by no
			// session.
			name: "a provider's env PATH pins a capable bd ahead of a workspace pin without the flag",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				w.place(t, w.workspaceDir, bdListHelpWithoutPlaneFlag, nil)
				provider := w.place(t, w.providerDir, bdListHelpWithPlaneFlag, nil)
				return outcome{
					city: planeFlagCity{
						workspaceEnv: map[string]string{"PATH": workspacePATH(w.workspaceDir)},
						providerEnv:  map[string]string{"PATH": workspacePATH(w.providerDir)},
						agents:       []planeFlagAgent{fakeWorker},
					},
					probed: []string{provider},
				}
			},
		},
		{
			// An agent's own env comes last, and governs only its sessions.
			name: "an agent's env PATH pins a bd without the flag while another agent runs the workspace pin",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				pinned := w.place(t, w.workspaceDir, bdListHelpWithPlaneFlag, nil)
				own := w.place(t, w.agentDir, bdListHelpWithoutPlaneFlag, nil)
				return outcome{
					city: planeFlagCity{
						workspaceEnv: map[string]string{"PATH": workspacePATH(w.workspaceDir)},
						agents: []planeFlagAgent{
							{name: "worker", env: map[string]string{"PATH": workspacePATH(w.agentDir)}},
							{name: "helper"},
						},
					},
					probed:  []string{own, pinned},
					lacking: []bdListPlaneFlagReader{{path: own, found: `first on the env PATH of agent "worker"`}},
				}
			},
		},
		{
			// A start_command agent's resolved provider carries no env, so gc
			// session new, the CLI's resume and the API start its sessions
			// without its own PATH, which only the reconciler merges.
			name: "a start_command agent's env PATH reaches only the sessions the reconciler starts",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				own := w.place(t, w.agentDir, bdListHelpWithPlaneFlag, nil)
				ambient := w.place(t, w.pathDir, bdListHelpWithoutPlaneFlag, nil)
				return outcome{
					city: planeFlagCity{agents: []planeFlagAgent{
						{name: "worker", env: map[string]string{"PATH": workspacePATH(w.agentDir)}, startCommand: true},
					}},
					probed:  []string{own, ambient},
					lacking: []bdListPlaneFlagReader{{path: ambient, found: "first on gc's PATH"}},
				}
			},
		},
		{
			name: "a city with no agent runs none of the reads",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				w.place(t, w.gcDir, bdListHelpWithoutPlaneFlag, nil)
				w.place(t, w.pathDir, bdListHelpWithoutPlaneFlag, nil)
				return outcome{doctor: "skipped: no agent of this city can start a session, so none runs these reads"}
			},
		},
		{
			name: "every bd the reads run takes the flag",
			arrange: func(t *testing.T, w *planeFlagWorld) outcome {
				beside := w.place(t, w.gcDir, bdListHelpWithPlaneFlag, nil)
				pinned := w.place(t, w.workspaceDir, bdListHelpWithPlaneFlag, nil)
				w.place(t, w.pathDir, bdListHelpWithoutPlaneFlag, nil)
				return outcome{
					city:   planeFlagCity{workspaceEnv: map[string]string{"PATH": workspacePATH(w.workspaceDir)}, agents: []planeFlagAgent{fakeWorker}},
					probed: []string{beside, pinned},
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_BEADS", "bd")
			stubInitDependencyChecks(t)
			w := newPlaneFlagWorld(t)
			want := tc.arrange(t, w)
			cityDir := writePlaneFlagCity(t, want.city)

			missing := assertPlatformFindings(t, checkHardDependencies(cityDir), managedDoltLifecycleDep)
			if !slices.Equal(w.asked, want.probed) {
				t.Fatalf("gc start asked bd list --help of %q, want %q", w.asked, want.probed)
			}
			var wantMissing []string
			for _, r := range want.lacking {
				wantMissing = append(wantMissing, bdListPlaneFlagRequirement()+": "+r.String()+" does not take it")
			}
			if got := missingDepNames(missing); !slices.Equal(got, wantMissing) {
				t.Fatalf("gc start missing deps = %q, want %q", got, wantMissing)
			}
			for _, dep := range missing {
				if dep.installHint != bdListPlaneFlagFixHint {
					t.Fatalf("install hint = %q, want %q", dep.installHint, bdListPlaneFlagFixHint)
				}
			}

			// gc doctor judges the config gc start loaded.
			w.asked = nil
			cfg, ok := initSessionSelectionConfig(cityDir)
			if !ok {
				t.Fatalf("loading %s failed", filepath.Join(cityDir, "city.toml"))
			}
			r := newBdListPlaneFlagCheck(cfg).Run(&doctor.CheckContext{})
			if !slices.Equal(w.asked, want.probed) {
				t.Fatalf("gc doctor asked bd list --help of %q, want %q, as gc start did", w.asked, want.probed)
			}
			if len(want.lacking) == 0 {
				if r.Status != doctor.StatusOK || r.FixHint != "" {
					t.Fatalf("doctor = %v %q (fix %q), want OK as gc start passed", r.Status, r.Message, r.FixHint)
				}
				if want.doctor != "" && r.Message != want.doctor {
					t.Fatalf("doctor message = %q, want %q", r.Message, want.doctor)
				}
				return
			}
			if r.Status != doctor.StatusError || r.FixHint != bdListPlaneFlagFixHint {
				t.Fatalf("doctor = %v (fix %q), want an error with the fix hint as gc start refused: %s", r.Status, r.FixHint, r.Message)
			}
			if named := "in " + joinBdListPlaneFlagReaders(want.lacking) + "."; !strings.Contains(r.Message, named) {
				t.Fatalf("doctor message = %q, want it to name %q", r.Message, named)
			}
		})
	}
}

func TestBdListPlaneFlagCheck(t *testing.T) {
	const impact = "With bd_compatibility = \"bd-1.0.5\" a single-store city's work queries pass it, so a session that runs such a bd cannot claim or resume work. A split city's reads do not pass it: this check holds one to the flag only because telling the two shapes apart takes the city's storage routes, which it does not open"
	for _, tc := range []struct {
		name    string
		arrange func(t *testing.T, w *planeFlagWorld) (message string, details []string)
		status  doctor.CheckStatus
		fixHint string
		// noAgent leaves the city without its one agent, a start_command
		// one whose sessions inherit gc's PATH or the supervisor's.
		noAgent bool
	}{
		{
			name: "bd lacks the flag",
			arrange: func(t *testing.T, w *planeFlagWorld) (string, []string) {
				bd := w.place(t, w.pathDir, bdListHelpWithoutPlaneFlag, nil)
				return "bd list does not take --include-ephemeral in " + bd + " (first on gc's PATH). " + impact, nil
			},
			status:  doctor.StatusError,
			fixHint: bdListPlaneFlagFixHint,
		},
		{
			name: "bd takes the flag",
			arrange: func(t *testing.T, w *planeFlagWorld) (string, []string) {
				bd := w.place(t, w.pathDir, bdListHelpWithPlaneFlag, nil)
				return "bd list takes --include-ephemeral in " + bd + " (first on gc's PATH)", nil
			},
			status: doctor.StatusOK,
		},
		{
			name: "help unreadable",
			arrange: func(t *testing.T, w *planeFlagWorld) (string, []string) {
				bd := w.place(t, w.pathDir, "", errors.New("exit status 2"))
				return "could not confirm that bd list takes --include-ephemeral, which bd_compatibility = \"bd-1.0.5\" reads pass: running " + bd + " list --help: exit status 2", nil
			},
			status: doctor.StatusWarning,
		},
		{
			// A bd that lacks the flag outweighs one whose help is
			// unreadable, which the details keep.
			name: "one bd lacks the flag and another's help is unreadable",
			arrange: func(t *testing.T, w *planeFlagWorld) (string, []string) {
				beside := w.place(t, w.gcDir, "", errors.New("exit status 2"))
				bd := w.place(t, w.pathDir, bdListHelpWithoutPlaneFlag, nil)
				return "bd list does not take --include-ephemeral in " + bd + " (first on gc's PATH). " + impact,
					[]string{"running " + beside + " list --help: exit status 2"}
			},
			status:  doctor.StatusError,
			fixHint: bdListPlaneFlagFixHint,
		},
		{
			name: "no bd anywhere",
			arrange: func(*testing.T, *planeFlagWorld) (string, []string) {
				return "skipped: no bd beside gc or on a PATH this city's agent sessions start with", nil
			},
			status: doctor.StatusOK,
		},
		{
			// No session runs the reads, so no bd is asked.
			name: "no agent",
			arrange: func(t *testing.T, w *planeFlagWorld) (string, []string) {
				w.place(t, w.gcDir, bdListHelpWithoutPlaneFlag, nil)
				w.place(t, w.pathDir, bdListHelpWithoutPlaneFlag, nil)
				return "skipped: no agent of this city can start a session, so none runs these reads", nil
			},
			status:  doctor.StatusOK,
			noAgent: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newPlaneFlagWorld(t)
			message, details := tc.arrange(t, w)
			cfg := &config.City{Beads: config.BeadsConfig{BDCompatibility: config.BeadsBDCompatibility105}}
			if !tc.noAgent {
				cfg.Agents = []config.Agent{{Name: "worker", StartCommand: "fake-agent"}}
			}

			r := newBdListPlaneFlagCheck(cfg).Run(&doctor.CheckContext{})
			if r.Name != "bd-list-include-ephemeral" {
				t.Fatalf("result name = %q, want bd-list-include-ephemeral", r.Name)
			}
			if r.Status != tc.status {
				t.Fatalf("status = %v, want %v (message %q)", r.Status, tc.status, r.Message)
			}
			if r.Message != message {
				t.Fatalf("message = %q\nwant      %q", r.Message, message)
			}
			if !slices.Equal(r.Details, details) {
				t.Fatalf("details = %q, want %q", r.Details, details)
			}
			if r.FixHint != tc.fixHint {
				t.Fatalf("fix hint = %q, want %q", r.FixHint, tc.fixHint)
			}
			if tc.noAgent && len(w.asked) != 0 {
				t.Fatalf("bd list --help ran for %q, want no probe", w.asked)
			}
		})
	}
}

func TestBuildDoctorChecksRegistersBdListPlaneFlagCheckOnlyUnderBD105(t *testing.T) {
	for _, tc := range []struct {
		name   string
		compat string
		cfgErr error
		want   bool
	}{
		{name: "bd-1.0.5", compat: config.BeadsBDCompatibility105, want: true},
		{name: "bd-1.0.4", compat: config.BeadsBDCompatibility104},
		{name: "unset", compat: ""},
		{name: "config did not load", compat: config.BeadsBDCompatibility105, cfgErr: errors.New("city.toml: parse error")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearInheritedBeadsEnv(t)
			t.Setenv("GC_DOLT", "skip")
			cityDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"demo\"\n"), 0o644); err != nil {
				t.Fatalf("write city.toml: %v", err)
			}
			cfg := &config.City{Workspace: config.Workspace{Name: "demo"}, Beads: config.BeadsConfig{BDCompatibility: tc.compat}}

			names := doctorCheckNames(buildDoctorChecks(cityDir, cfg, tc.cfgErr, buildDoctorChecksOpts{
				SkipCityDoltCheck:    true,
				SkipManagedDoltCheck: true,
				SkipStorePreflight:   true,
			}))
			if got := doctorCheckIndex(names, "bd-list-include-ephemeral") >= 0; got != tc.want {
				t.Fatalf("bd-list-include-ephemeral registered = %v, want %v: %v", got, tc.want, names)
			}
		})
	}
}

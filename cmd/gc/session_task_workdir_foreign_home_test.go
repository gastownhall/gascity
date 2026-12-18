package main

// A session must not launch into another session's home because a claimed
// work bead's legacy work_dir names it (ga-x329t4z; incident gm-25h32c).
//
// Incident: beads/pm claimed a bead the builder had worked. The builder's
// workspace-setup had stamped the legacy `work_dir` key with the builder's own
// persistent slot (.gc/worktrees/beads/builder). The controller later
// re-stamped gc.work_dir to the PM slot but, by design, never the legacy key,
// so every PM start after the claim launched in the builder's slot while the
// PM session bead still recorded the PM slot.
//
// The guard under test rejects a task bead's work dir when it is the home of a
// session other than the candidate: (a) the configured work_dir of another
// configured agent, counting pool instance names, or (b) the work_dir or
// gc.work_dir of another open session bead. The controls pin what must keep
// working.

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
)

type foreignHomeFixture struct {
	cityPath   string
	pmDir      string
	builderDir string
	cfg        *config.City
	store      beads.Store
	session    beads.Bead
	tp         TemplateParams
}

// newForeignHomeFixture builds the incident's shape: two rig-scoped role
// agents, each owning a persistent slot under .gc/worktrees/<rig>/<role>, a PM
// session bead recording the PM slot, and a work bead assigned to the bare PM
// role name (fleet bd identity is role-level) carrying taskMeta.
func newForeignHomeFixture(t *testing.T, taskMeta func(f *foreignHomeFixture) map[string]string) (*foreignHomeFixture, beads.Bead) {
	t.Helper()
	f := &foreignHomeFixture{cityPath: t.TempDir()}
	f.pmDir = filepath.Join(f.cityPath, ".gc", "worktrees", "beads", "pm")
	f.builderDir = filepath.Join(f.cityPath, ".gc", "worktrees", "beads", "builder")
	for _, dir := range []string{f.pmDir, f.builderDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.cfg = &config.City{
		// The rig is what {{.Rig}} in the agents' work_dir expands to.
		Rigs: []config.Rig{{Name: "beads", Path: filepath.Join(f.cityPath, "rigs", "beads")}},
		Agents: []config.Agent{
			{Name: "pm", Dir: "beads", WorkDir: ".gc/worktrees/{{.Rig}}/pm", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(1)},
			{Name: "builder", Dir: "beads", WorkDir: ".gc/worktrees/{{.Rig}}/builder", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(1)},
		},
	}
	f.store = beads.NewMemStore()
	session, err := f.store.Create(beads.Bead{
		Title:  "beads/pm",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:beads/pm"},
		Metadata: map[string]string{
			"template":                  "beads/pm",
			"session_name":              "beads--pm",
			"alias":                     "beads/pm",
			"work_dir":                  f.pmDir,
			beadmeta.WorkDirMetadataKey: f.pmDir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.session = session
	task := f.assignTask(t, "be-ce3oxm", "beads/pm", taskMeta(f))
	// PreStart as resolveTemplate renders it: the pack's user-authored
	// worktree-setup hook with {{.WorkDir}} already expanded to the PM slot,
	// plus gc's own generated materialize-skills entry.
	f.tp = TemplateParams{
		TemplateName: "beads/pm",
		SessionName:  "beads--pm",
		WorkDir:      f.pmDir,
		Hints: agent.StartupHints{PreStart: append(
			[]string{"/city/packs/actual/pm/scripts/worktree-setup.sh /rigs/beads " + f.pmDir + " pm --sync --freshen-commit"},
			appendMaterializeSkillsPreStart(nil, "beads/pm", f.pmDir)...,
		)},
	}
	return f, task
}

// assignTask creates an in_progress work bead for assignee carrying meta.
func (f *foreignHomeFixture) assignTask(t *testing.T, title, assignee string, meta map[string]string) beads.Bead {
	t.Helper()
	task, err := f.store.Create(beads.Bead{Title: title, Metadata: meta})
	if err != nil {
		t.Fatal(err)
	}
	status := "in_progress"
	if err := f.store.Update(task.ID, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
		t.Fatal(err)
	}
	task, err = f.store.Get(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// addSessionBead records an open session bead for another agent.
func (f *foreignHomeFixture) addSessionBead(t *testing.T, template, sessionName string, meta map[string]string) {
	t.Helper()
	all := map[string]string{"template": template, "session_name": sessionName, "alias": template}
	for k, v := range meta {
		all[k] = v
	}
	if _, err := f.store.Create(beads.Bead{
		Title:    template,
		Type:     sessionBeadType,
		Labels:   []string{sessionBeadLabel, "agent:" + template},
		Metadata: all,
	}); err != nil {
		t.Fatal(err)
	}
}

func (f *foreignHomeFixture) candidate(t *testing.T) startCandidate {
	t.Helper()
	return startCandidate{info: sessiontest.SeedBead(t, f.session), tp: f.tp, order: 0}
}

func (f *foreignHomeFixture) mkdir(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func foreignHomeClock() clock.Clock {
	return &clock.Fake{Time: time.Date(2026, 10, 30, 11, 45, 47, 0, time.UTC)}
}

// launchLive prepares the candidate through the live-lookup path, in the
// fixture's city: configured work dirs resolve against its path.
func (f *foreignHomeFixture) launchLive(t *testing.T) *preparedStart {
	t.Helper()
	prepared, err := prepareStartCandidateForCity(f.candidate(t), f.cityPath, "", f.cfg, nil, f.store, foreignHomeClock(), io.Discard, nil, dispatchOptionSources{})
	if err != nil {
		t.Fatalf("prepareStartCandidateForCity: %v", err)
	}
	return prepared
}

// launchSnapshot prepares the candidate through the snapshot resolver built
// over tasks, with the open session rows as the reconciler tick and the v2
// start effect give it.
func (f *foreignHomeFixture) launchSnapshot(t *testing.T, tasks ...beads.Bead) *preparedStart {
	t.Helper()
	resolver := newAssignedTaskWorkDirResolver(f.cityPath, tasks, withTaskWorkDirHomes(func() []sessionpkg.Info {
		return openSessionHomes(loadOpenSessionInfos(f.store))
	}))
	prepared, _, err := buildPreparedStartWithWorkDirResolver(f.candidate(t), f.cityPath, f.cfg, f.store, resolver, dispatchOptionSources{})
	if err != nil {
		t.Fatalf("buildPreparedStartWithWorkDirResolver: %v", err)
	}
	return prepared
}

func foreignHomeMeta(legacy, canonical string) map[string]string {
	return map[string]string{
		beadmeta.LegacyWorkDirMetadataKey: legacy,
		beadmeta.WorkDirMetadataKey:       canonical,
	}
}

// The incident, live-lookup path (resolveTaskWorkDir): the work bead's legacy
// work_dir names the BUILDER's configured slot. The PM session must not launch
// there.
func TestPrepareStartCandidate_ForeignAgentSlotDoesNotRedirectTaskWorkDir_LiveLookup(t *testing.T) {
	f, _ := newForeignHomeFixture(t, func(f *foreignHomeFixture) map[string]string {
		return foreignHomeMeta(f.builderDir, f.pmDir)
	})
	prepared := f.launchLive(t)
	if prepared.cfg.WorkDir != f.pmDir {
		t.Errorf("PM session launches in %q, want its own slot %q: a work bead's legacy work_dir naming another agent's configured work dir must not redirect the launch", prepared.cfg.WorkDir, f.pmDir)
	}
	// Split brain without the guard: the user-authored hook still prepares the
	// PM slot while gc's generated entry was retargeted to the launch dir.
	if len(prepared.cfg.PreStart) == 2 {
		user, generated := prepared.cfg.PreStart[0], prepared.cfg.PreStart[1]
		if strings.Contains(user, f.pmDir) && strings.Contains(generated, f.builderDir) {
			t.Errorf("split brain: user pre_start prepares %q but generated pre_start and the agent target %q", f.pmDir, f.builderDir)
		}
	}
}

// The incident, snapshot path (newAssignedTaskWorkDirResolver, which the
// reconciler tick and the v2 start effect pass when assigned work was read).
func TestPrepareStartCandidate_ForeignAgentSlotDoesNotRedirectTaskWorkDir_Snapshot(t *testing.T) {
	f, task := newForeignHomeFixture(t, func(f *foreignHomeFixture) map[string]string {
		return foreignHomeMeta(f.builderDir, f.pmDir)
	})
	prepared := f.launchSnapshot(t, task)
	if prepared.cfg.WorkDir != f.pmDir {
		t.Errorf("PM session launches in %q, want its own slot %q", prepared.cfg.WorkDir, f.pmDir)
	}
}

// Guard (a) counts pool instance names: another agent's pool slot is that
// agent's home even though no configured work_dir names it literally.
func TestPrepareStartCandidate_ForeignPoolInstanceSlotDoesNotRedirectTaskWorkDir(t *testing.T) {
	var slot string
	f, task := newForeignHomeFixture(t, func(f *foreignHomeFixture) map[string]string {
		slot = f.mkdir(t, filepath.Join(f.cityPath, ".gc", "worktrees", "beads", "worker-2"))
		return foreignHomeMeta(slot, f.pmDir)
	})
	f.cfg.Agents = append(f.cfg.Agents, config.Agent{
		Name: "worker", Dir: "beads", WorkDir: ".gc/worktrees/{{.Rig}}/{{.AgentBase}}",
		MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(3),
	})
	if got := f.launchLive(t).cfg.WorkDir; got != f.pmDir {
		t.Errorf("live lookup: PM session launches in %q, want its own slot %q (pool instance slot %q belongs to worker)", got, f.pmDir, slot)
	}
	if got := f.launchSnapshot(t, task).cfg.WorkDir; got != f.pmDir {
		t.Errorf("snapshot: PM session launches in %q, want its own slot %q (pool instance slot %q belongs to worker)", got, f.pmDir, slot)
	}
}

// Guard (b): the dir is the recorded home of an open session bead whose agent
// is no longer in config, so only the session bead can say it is taken.
func TestPrepareStartCandidate_OpenSessionBeadHomeDoesNotRedirectTaskWorkDir(t *testing.T) {
	for _, key := range []string{"work_dir", beadmeta.WorkDirMetadataKey} {
		t.Run(key, func(t *testing.T) {
			var ghostDir string
			f, task := newForeignHomeFixture(t, func(f *foreignHomeFixture) map[string]string {
				ghostDir = f.mkdir(t, filepath.Join(f.cityPath, ".gc", "worktrees", "beads", "ghost"))
				return foreignHomeMeta(ghostDir, f.pmDir)
			})
			f.addSessionBead(t, "beads/ghost", "beads--ghost", map[string]string{key: ghostDir})
			if got := f.launchLive(t).cfg.WorkDir; got != f.pmDir {
				t.Errorf("live lookup: PM session launches in %q, want its own slot %q (%q is the home of an open session)", got, f.pmDir, ghostDir)
			}
			if got := f.launchSnapshot(t, task).cfg.WorkDir; got != f.pmDir {
				t.Errorf("snapshot: PM session launches in %q, want its own slot %q (%q is the home of an open session)", got, f.pmDir, ghostDir)
			}
		})
	}
}

// A rejected bead is skipped and resolution continues: the snapshot index
// keeps every candidate per assignee, so the next-newest bead's dir wins.
func TestNewAssignedTaskWorkDirResolver_SkipsForeignHomeToNextNewestBead(t *testing.T) {
	var perBead string
	f, newest := newForeignHomeFixture(t, func(f *foreignHomeFixture) map[string]string {
		perBead = f.mkdir(t, filepath.Join(f.cityPath, "rigs", "beads", "worktrees", "be-older"))
		return foreignHomeMeta(f.builderDir, f.pmDir)
	})
	newest.CreatedAt = time.Date(2026, 10, 30, 11, 0, 0, 0, time.UTC)
	older := beads.Bead{
		ID: "be-older", Status: "in_progress", Assignee: "beads/pm",
		CreatedAt: time.Date(2026, 10, 30, 7, 0, 0, 0, time.UTC),
		Metadata:  map[string]string{beadmeta.LegacyWorkDirMetadataKey: perBead},
	}
	if got := f.launchSnapshot(t, newest, older).cfg.WorkDir; got != perBead {
		t.Errorf("launch dir = %q, want the next-newest bead's per-bead worktree %q", got, perBead)
	}
}

// Live path: a rejected bead is skipped and the next assigned bead decides.
func TestPrepareStartCandidate_SkipsForeignHomeToNextAssignedBead(t *testing.T) {
	var perBead string
	f, _ := newForeignHomeFixture(t, func(f *foreignHomeFixture) map[string]string {
		perBead = f.mkdir(t, filepath.Join(f.cityPath, "rigs", "beads", "worktrees", "be-second"))
		return foreignHomeMeta(f.builderDir, f.pmDir)
	})
	f.assignTask(t, "be-second", "beads/pm", map[string]string{beadmeta.LegacyWorkDirMetadataKey: perBead})
	// Whichever bead lists first, the builder-slot one is skipped.
	if got := f.launchLive(t).cfg.WorkDir; got != perBead {
		t.Errorf("launch dir = %q, want the other assigned bead's per-bead worktree %q", got, perBead)
	}
}

// Control: the candidate's own configured slot is never rejected, even when
// the session row records a stale dir.
func TestPrepareStartCandidate_Control_OwnConfiguredSlotIsAccepted(t *testing.T) {
	f, _ := newForeignHomeFixture(t, func(f *foreignHomeFixture) map[string]string {
		return map[string]string{beadmeta.LegacyWorkDirMetadataKey: f.pmDir}
	})
	stale := f.mkdir(t, filepath.Join(f.cityPath, "stale"))
	if err := f.store.SetMetadataBatch(f.session.ID, map[string]string{"work_dir": stale, beadmeta.WorkDirMetadataKey: stale}); err != nil {
		t.Fatal(err)
	}
	f.session, _ = f.store.Get(f.session.ID)
	if got := f.launchLive(t).cfg.WorkDir; got != f.pmDir {
		t.Fatalf("WorkDir = %q, want the candidate's own configured slot %q", got, f.pmDir)
	}
}

// Control, the mayor's intervention: with the legacy key unset, the same bead
// (gc.work_dir still set) leaves the PM in its own slot. Passing proves the
// legacy key alone did the redirect, and that gc.work_dir is not launch
// authority (ga-rpvye5).
func TestPrepareStartCandidate_Control_LegacyKeyUnsetKeepsOwnSlot(t *testing.T) {
	f, _ := newForeignHomeFixture(t, func(f *foreignHomeFixture) map[string]string {
		return map[string]string{beadmeta.WorkDirMetadataKey: f.builderDir}
	})
	if got := f.launchLive(t).cfg.WorkDir; got != f.pmDir {
		t.Fatalf("WorkDir = %q, want %q", got, f.pmDir)
	}
}

// Control, the feature the guard must keep: a legacy work_dir naming a
// per-bead worktree that no session owns still redirects the launch.
func TestPrepareStartCandidate_Control_PerBeadWorktreeStillRedirects(t *testing.T) {
	var perBead string
	f, _ := newForeignHomeFixture(t, func(f *foreignHomeFixture) map[string]string {
		perBead = f.mkdir(t, filepath.Join(f.cityPath, "rigs", "beads", "worktrees", "be-ce3oxm"))
		return map[string]string{beadmeta.LegacyWorkDirMetadataKey: perBead}
	})
	if got := f.launchLive(t).cfg.WorkDir; got != perBead {
		t.Fatalf("WorkDir = %q, want per-bead worktree %q", got, perBead)
	}
}

// Control, disproving the alternative that the pool trigger binding put the PM
// in the builder slot: worktreeSpecForBead never yields the builder slot for
// this bead. Before PM's claim both keys named the builder slot with no
// ownership evidence (unmanaged: nil spec, so the binding uses the PM's
// configured dir); after the re-stamp the keys disagree, but with only the
// hook claim's gc.work_branch published they are two observability stamps, not
// two ownership claims, so the bead is still unmanaged (#8573) and the binding
// still has no builder-slot spec to follow.
func TestWorktreeSpecForBead_Control_PoolBindingCannotChooseBuilderSlot(t *testing.T) {
	builder := "/city/.gc/worktrees/beads/builder"
	pm := "/city/.gc/worktrees/beads/pm"
	before := beads.Bead{ID: "be-ce3oxm", Metadata: map[string]string{
		beadmeta.LegacyWorkDirMetadataKey: builder,
		beadmeta.WorkDirMetadataKey:       builder,
		beadmeta.WorkBranchMetadataKey:    "pm/be-7j3yps-valve-slot",
	}}
	if spec, err := worktreeSpecForBead(before, "rig:beads"); err != nil || spec != nil {
		t.Fatalf("before re-stamp: spec=%+v err=%v, want nil spec (unmanaged) and no error", spec, err)
	}
	after := beads.Bead{ID: "be-ce3oxm", Metadata: map[string]string{
		beadmeta.LegacyWorkDirMetadataKey: builder,
		beadmeta.WorkDirMetadataKey:       pm,
		beadmeta.WorkBranchMetadataKey:    "pm/be-7j3yps-valve-slot",
	}}
	if spec, err := worktreeSpecForBead(after, "rig:beads"); err != nil || spec != nil {
		t.Fatalf("after re-stamp: spec=%+v err=%v, want nil spec (unmanaged) and no error", spec, err)
	}
}

// usePoolCandidate swaps the fixture's candidate for worker-1, one instance of
// a pool template, and returns its own directory. With perInstance each
// instance configures a dir of its own (.gc/worktrees/beads/worker-N);
// otherwise every instance shares .gc/worktrees/beads/shared.
func (f *foreignHomeFixture) usePoolCandidate(t *testing.T, perInstance bool) string {
	t.Helper()
	workDir, own := ".gc/worktrees/{{.Rig}}/shared", "shared"
	if perInstance {
		workDir, own = ".gc/worktrees/{{.Rig}}/{{.AgentBase}}", "worker-1"
	}
	f.cfg.Agents = append(f.cfg.Agents, config.Agent{
		Name: "worker", Dir: "beads", WorkDir: workDir,
		MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(3),
	})
	ownDir := f.mkdir(t, filepath.Join(f.cityPath, ".gc", "worktrees", "beads", own))
	session, err := f.store.Create(beads.Bead{
		Title:  "beads/worker-1",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:beads/worker"},
		Metadata: map[string]string{
			"template":                  "beads/worker",
			"session_name":              "beads--worker-1",
			"alias":                     "beads/worker-1",
			"work_dir":                  ownDir,
			beadmeta.WorkDirMetadataKey: ownDir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.session = session
	f.tp = TemplateParams{TemplateName: "beads/worker", SessionName: "beads--worker-1", WorkDir: ownDir}
	return ownDir
}

// Guard (b) holds for a sibling of the candidate's own template: a pool
// instance's open session bead records that instance's home, and a claimed
// work bead's legacy work_dir naming it must not put this instance in it. The
// sibling's configured dir is among the candidate's own template's instance
// dirs, but only the candidate's own dir is its own.
func TestPrepareStartCandidate_SameTemplateOpenSiblingHomeDoesNotRedirectTaskWorkDir(t *testing.T) {
	for _, key := range []string{"work_dir", beadmeta.WorkDirMetadataKey} {
		t.Run(key, func(t *testing.T) {
			f, _ := newForeignHomeFixture(t, func(_ *foreignHomeFixture) map[string]string { return nil })
			ownDir := f.usePoolCandidate(t, true)
			siblingDir := f.mkdir(t, filepath.Join(f.cityPath, ".gc", "worktrees", "beads", "worker-2"))
			f.addSessionBead(t, "beads/worker", "beads--worker-2", map[string]string{key: siblingDir})
			task := f.assignTask(t, "be-sibling", "beads/worker", foreignHomeMeta(siblingDir, ownDir))
			if got := f.launchLive(t).cfg.WorkDir; got != ownDir {
				t.Errorf("live lookup: worker-1 launches in %q, want its own dir %q (%q is the home of the open sibling worker-2)", got, ownDir, siblingDir)
			}
			if got := f.launchSnapshot(t, task).cfg.WorkDir; got != ownDir {
				t.Errorf("snapshot: worker-1 launches in %q, want its own dir %q (%q is the home of the open sibling worker-2)", got, ownDir, siblingDir)
			}
		})
	}
}

// Control: a pool whose instances share one dir keeps working. The open
// sibling records the shared dir, but it is the candidate's own dir too, so a
// work bead naming it is accepted.
func TestPrepareStartCandidate_Control_PoolSharedDirStaysAcceptedThroughOwnDir(t *testing.T) {
	f, _ := newForeignHomeFixture(t, func(_ *foreignHomeFixture) map[string]string { return nil })
	shared := f.usePoolCandidate(t, false)
	f.addSessionBead(t, "beads/worker", "beads--worker-2", map[string]string{"work_dir": shared, beadmeta.WorkDirMetadataKey: shared})
	task := f.assignTask(t, "be-shared", "beads/worker", foreignHomeMeta(shared, shared))
	if got := f.launchLive(t).cfg.WorkDir; got != shared {
		t.Errorf("live lookup: WorkDir = %q, want the pool's shared dir %q", got, shared)
	}
	if got := f.launchSnapshot(t, task).cfg.WorkDir; got != shared {
		t.Errorf("snapshot: WorkDir = %q, want the pool's shared dir %q", got, shared)
	}
}

// The rejection is logged with what an operator needs to find the bead: the
// session, the bead, the rejected dir and whose home it is. Both resolvers.
func TestPrepareStartCandidate_ForeignHomeRejectionIsLogged(t *testing.T) {
	cases := []struct {
		name   string
		launch func(t *testing.T, f *foreignHomeFixture, task beads.Bead)
	}{
		{"live", func(t *testing.T, f *foreignHomeFixture, _ beads.Bead) { f.launchLive(t) }},
		{"snapshot", func(t *testing.T, f *foreignHomeFixture, task beads.Bead) { f.launchSnapshot(t, task) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, task := newForeignHomeFixture(t, func(f *foreignHomeFixture) map[string]string {
				return foreignHomeMeta(f.builderDir, f.pmDir)
			})
			out := captureCmdOrderLogs(t, func() { tc.launch(t, f, task) })
			for _, want := range []string{"beads--pm", "bead " + strconv.Quote(task.ID), f.builderDir, strconv.Quote("agent beads/builder")} {
				if !strings.Contains(out, want) {
					t.Errorf("rejection log lacks %q:\n%s", want, out)
				}
			}
		})
	}
}

// An accepted per-bead worktree that differs from the session row's dir is
// noted at info with session, bead and row -> launch. Both resolvers.
func TestPrepareStartCandidate_PerBeadWorktreeOverrideIsLogged(t *testing.T) {
	cases := []struct {
		name   string
		launch func(t *testing.T, f *foreignHomeFixture, task beads.Bead)
	}{
		{"live", func(t *testing.T, f *foreignHomeFixture, _ beads.Bead) { f.launchLive(t) }},
		{"snapshot", func(t *testing.T, f *foreignHomeFixture, task beads.Bead) { f.launchSnapshot(t, task) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var perBead string
			f, task := newForeignHomeFixture(t, func(f *foreignHomeFixture) map[string]string {
				perBead = f.mkdir(t, filepath.Join(f.cityPath, "rigs", "beads", "worktrees", "be-ce3oxm"))
				return map[string]string{beadmeta.LegacyWorkDirMetadataKey: perBead}
			})
			out := captureCmdOrderLogs(t, func() { tc.launch(t, f, task) })
			for _, want := range []string{"beads--pm", "bead " + strconv.Quote(task.ID), strconv.Quote(f.pmDir) + " -> " + strconv.Quote(perBead)} {
				if !strings.Contains(out, want) {
					t.Errorf("override log lacks %q:\n%s", want, out)
				}
			}
		})
	}
}

// An agent whose work_dir cannot be resolved is no home the guard can name,
// so the guard fails open for it, and says which agent and why.
func TestPrepareStartCandidate_UnresolvableAgentWorkDirIsLoggedAndFailsOpen(t *testing.T) {
	var perBead string
	f, _ := newForeignHomeFixture(t, func(f *foreignHomeFixture) map[string]string {
		perBead = f.mkdir(t, filepath.Join(f.cityPath, "rigs", "beads", "worktrees", "be-ce3oxm"))
		return map[string]string{beadmeta.LegacyWorkDirMetadataKey: perBead}
	})
	f.cfg.Agents = append(f.cfg.Agents, config.Agent{
		Name: "broken", Dir: "beads", WorkDir: "{{.NoSuchField}}",
		MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(1),
	})
	var got string
	out := captureCmdOrderLogs(t, func() { got = f.launchLive(t).cfg.WorkDir })
	if got != perBead {
		t.Errorf("WorkDir = %q, want per-bead worktree %q: an unresolvable agent work_dir must not stall the start", got, perBead)
	}
	if !strings.Contains(out, "beads/broken") || !strings.Contains(out, "NoSuchField") {
		t.Errorf("log names neither the agent nor the resolution error:\n%s", out)
	}
}

// An agent with no work_dir launches in the shared rig root, which is no
// private home: a work bead naming that dir is not rejected.
func TestPrepareStartCandidate_AgentWithoutWorkDirIsNoForeignHome(t *testing.T) {
	var rigRoot string
	f, task := newForeignHomeFixture(t, func(f *foreignHomeFixture) map[string]string {
		rigRoot = f.mkdir(t, filepath.Join(f.cityPath, "rigs", "beads"))
		return map[string]string{beadmeta.LegacyWorkDirMetadataKey: rigRoot}
	})
	f.cfg.Agents = append(f.cfg.Agents, config.Agent{
		Name: "scribe", Dir: "beads", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(1),
	})
	if got := f.launchLive(t).cfg.WorkDir; got != rigRoot {
		t.Errorf("live lookup: WorkDir = %q, want the rig root %q", got, rigRoot)
	}
	if got := f.launchSnapshot(t, task).cfg.WorkDir; got != rigRoot {
		t.Errorf("snapshot: WorkDir = %q, want the rig root %q", got, rigRoot)
	}
}

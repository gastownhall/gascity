package k8s

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	corev1 "k8s.io/api/core/v1"
)

func TestTarDirStripsOwnership(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "file.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := tarDir(dir, &buf); err != nil {
		t.Fatal(err)
	}

	tr := tar.NewReader(&buf)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Uid != 0 || hdr.Gid != 0 {
			t.Errorf("entry %q: want UID/GID 0/0, got %d/%d", hdr.Name, hdr.Uid, hdr.Gid)
		}
		if hdr.Uname != "" || hdr.Gname != "" {
			t.Errorf("entry %q: want empty Uname/Gname, got %q/%q", hdr.Name, hdr.Uname, hdr.Gname)
		}
	}
}

func TestRelativeCityWorkDir(t *testing.T) {
	city := filepath.Join(t.TempDir(), "city")
	tests := []struct {
		name    string
		workDir string
		want    string
		ok      bool
	}{
		{name: "nested", workDir: filepath.Join(city, "rigs", "team"), want: filepath.Join("rigs", "team"), ok: true},
		{name: "cleaned nested", workDir: city + string(filepath.Separator) + "rigs" + string(filepath.Separator) + ".." + string(filepath.Separator) + "rigs" + string(filepath.Separator) + "team" + string(filepath.Separator), want: filepath.Join("rigs", "team"), ok: true},
		{name: "city root", workDir: city + string(filepath.Separator)},
		{name: "outside", workDir: filepath.Join(filepath.Dir(city), "outside", "work")},
		{name: "shared-prefix sibling", workDir: filepath.Join(city+"-backup", "rigs", "team")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := relativeCityWorkDir(city, tc.workDir)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("relativeCityWorkDir(%q, %q) = (%q, %v), want (%q, %v)", city, tc.workDir, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestTarDirSkippingExactSubtree(t *testing.T) {
	city := t.TempDir()
	for name, content := range map[string]string{
		"rigs/team/active.txt":      "active workdir",
		"rigs/team/nested/file.txt": "nested workdir content",
		"rigs/teamwork/keep.txt":    "shared-prefix sibling",
		"rigs/other/keep.txt":       "ordinary city content",
	} {
		file := filepath.Join(city, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var archive bytes.Buffer
	if err := tarDirSkippingWithWalkComplete(city, filepath.Join("rigs", "team"), &archive, nil, nil); err != nil {
		t.Fatalf("tarDirSkippingWithWalkComplete: %v", err)
	}
	var entries []string
	tr := tar.NewReader(&archive)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, header.Name)
	}
	for _, skipped := range []string{"rigs/team", "rigs/team/active.txt", "rigs/team/nested", "rigs/team/nested/file.txt"} {
		if slices.Contains(entries, skipped) {
			t.Errorf("archive contains skipped subtree entry %q: %v", skipped, entries)
		}
	}
	for _, retained := range []string{"rigs/teamwork/keep.txt", "rigs/other/keep.txt"} {
		if !slices.Contains(entries, retained) {
			t.Errorf("archive omitted ordinary city entry %q: %v", retained, entries)
		}
	}
}

func TestTarFileStripsOwnership(t *testing.T) {
	f := filepath.Join(t.TempDir(), "test.txt")
	if err := os.WriteFile(f, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(f)
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := tarFile(f, info, "test.txt", &buf); err != nil {
		t.Fatal(err)
	}

	tr := tar.NewReader(&buf)
	hdr, err := tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	if hdr.Uid != 0 || hdr.Gid != 0 {
		t.Errorf("want UID/GID 0/0, got %d/%d", hdr.Uid, hdr.Gid)
	}
	if hdr.Uname != "" || hdr.Gname != "" {
		t.Errorf("want empty Uname/Gname, got %q/%q", hdr.Uname, hdr.Gname)
	}
}

func TestStageFilesStagesKiroPackOverlayAtWorkspaceRoot(t *testing.T) {
	workDir := t.TempDir()
	projectInstructions := filepath.Join(workDir, "AGENTS.md")
	if err := os.WriteFile(projectInstructions, []byte("project instructions"), 0o600); err != nil {
		t.Fatalf("WriteFile(%q): %v", projectInstructions, err)
	}

	packOverlay := t.TempDir()
	agentConfig := filepath.Join(packOverlay, "per-provider", "kiro", ".kiro", "agents", "gascity.json")
	if err := os.MkdirAll(filepath.Dir(agentConfig), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(agentConfig), err)
	}
	if err := os.WriteFile(agentConfig, []byte(`{"name":"gascity"}`), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", agentConfig, err)
	}
	fallbackInstructions := filepath.Join(packOverlay, "per-provider", "kiro", "AGENTS.md")
	if err := os.WriteFile(fallbackInstructions, []byte("fallback instructions"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", fallbackInstructions, err)
	}

	ops := newCapturingStageOps()
	_, err := stageFiles(context.Background(), ops, "gc-kiro", runtime.Config{
		WorkDir:         workDir,
		ProviderName:    "kiro",
		PackOverlayDirs: []string{packOverlay},
	}, "", io.Discard)
	if err != nil {
		t.Fatalf("stageFiles: %v", err)
	}

	if got := ops.files["/workspace/.kiro/agents/gascity.json"]; got != `{"name":"gascity"}` {
		t.Fatalf("staged Kiro agent config = %q, want root gascity config", got)
	}
	if _, ok := ops.files["/workspace/per-provider/kiro/.kiro/agents/gascity.json"]; ok {
		t.Fatal("Kiro provider overlay should be flattened, not staged under per-provider/kiro")
	}
	if got := ops.files["/workspace/AGENTS.md"]; got != "project instructions" {
		t.Fatalf("staged AGENTS.md = %q, want project instructions preserved", got)
	}
}

func TestStageFilesStagesKiroPackOverlayAtPodWorkDirForRigWorkDir(t *testing.T) {
	cityRoot := t.TempDir()
	workDir := filepath.Join(cityRoot, "rigs", "team")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", workDir, err)
	}
	rigInstructions := filepath.Join(workDir, "AGENTS.md")
	if err := os.WriteFile(rigInstructions, []byte("rig instructions"), 0o600); err != nil {
		t.Fatalf("WriteFile(%q): %v", rigInstructions, err)
	}
	rigFile := filepath.Join(workDir, "task.txt")
	if err := os.WriteFile(rigFile, []byte("rig payload"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", rigFile, err)
	}

	packOverlay := t.TempDir()
	agentConfig := filepath.Join(packOverlay, "per-provider", "kiro", ".kiro", "agents", "gascity.json")
	if err := os.MkdirAll(filepath.Dir(agentConfig), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(agentConfig), err)
	}
	if err := os.WriteFile(agentConfig, []byte(`{"name":"gascity"}`), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", agentConfig, err)
	}
	fallbackInstructions := filepath.Join(packOverlay, "per-provider", "kiro", "AGENTS.md")
	if err := os.WriteFile(fallbackInstructions, []byte("fallback instructions"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", fallbackInstructions, err)
	}

	ops := newCapturingStageOps()
	_, err := stageFiles(context.Background(), ops, "gc-kiro", runtime.Config{
		WorkDir:         workDir,
		ProviderName:    "kiro",
		PackOverlayDirs: []string{packOverlay},
	}, cityRoot, io.Discard)
	if err != nil {
		t.Fatalf("stageFiles: %v", err)
	}

	if got := ops.files["/workspace/rigs/team/.kiro/agents/gascity.json"]; got != `{"name":"gascity"}` {
		t.Fatalf("staged Kiro agent config = %q, want rig workdir gascity config", got)
	}
	if _, ok := ops.files["/workspace/.kiro/agents/gascity.json"]; ok {
		t.Fatal("rig-mode Kiro agent config should be staged under pod workdir, not workspace root")
	}
	if _, ok := ops.files["/workspace/per-provider/kiro/.kiro/agents/gascity.json"]; ok {
		t.Fatal("Kiro provider overlay should be flattened, not staged under per-provider/kiro")
	}
	if got := ops.files["/workspace/rigs/team/AGENTS.md"]; got != "rig instructions" {
		t.Fatalf("staged rig AGENTS.md = %q, want rig instructions preserved", got)
	}
	if got := ops.files["/workspace/rigs/team/task.txt"]; got != "rig payload" {
		t.Fatalf("staged rig workdir payload = %q, want copied under rig-relative workspace path", got)
	}
}

func TestStageFilesUsesNormalizedPodWorkDirForRigWorkDir(t *testing.T) {
	cityRoot := t.TempDir()
	workDir := filepath.Join(cityRoot, "rigs", "team")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", workDir, err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "task.txt"), []byte("rig payload"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	cfg := runtime.Config{
		WorkDir: cityRoot + "/rigs/./team",
		Env:     map[string]string{"GC_CITY": cityRoot + "/"},
	}
	ops := newCapturingStageOps()
	if _, err := stageFiles(context.Background(), ops, "gc-rig", cfg, cityRoot+"/", io.Discard); err != nil {
		t.Fatalf("stageFiles: %v", err)
	}
	if got := ops.files["/workspace/rigs/team/task.txt"]; got != "rig payload" {
		t.Fatalf("staged rig file = %q, want payload at normalized pod workdir", got)
	}
	if _, ok := ops.files["/workspace/task.txt"]; ok {
		t.Fatal("rig workdir payload was staged at workspace root instead of normalized rig path")
	}
}

func TestStageFilesUsesConcreteProviderOverlayName(t *testing.T) {
	workDir := t.TempDir()
	packOverlay := t.TempDir()

	kiroConfig := filepath.Join(packOverlay, "per-provider", "kiro", ".kiro", "agents", "gascity.json")
	if err := os.MkdirAll(filepath.Dir(kiroConfig), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(kiroConfig), err)
	}
	if err := os.WriteFile(kiroConfig, []byte(`{"name":"gascity"}`), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", kiroConfig, err)
	}
	claudeInstructions := filepath.Join(packOverlay, "per-provider", "claude", "CLAUDE.md")
	if err := os.MkdirAll(filepath.Dir(claudeInstructions), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(claudeInstructions), err)
	}
	if err := os.WriteFile(claudeInstructions, []byte("claude instructions"), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", claudeInstructions, err)
	}

	ops := newCapturingStageOps()
	_, err := stageFiles(context.Background(), ops, "gc-kiro", runtime.Config{
		WorkDir:             workDir,
		ProviderName:        "claude",
		ProviderOverlayName: "kiro",
		PackOverlayDirs:     []string{packOverlay},
	}, "", io.Discard)
	if err != nil {
		t.Fatalf("stageFiles: %v", err)
	}

	if got := ops.files["/workspace/.kiro/agents/gascity.json"]; got != `{"name":"gascity"}` {
		t.Fatalf("staged Kiro agent config = %q, want root gascity config", got)
	}
	if _, ok := ops.files["/workspace/CLAUDE.md"]; ok {
		t.Fatal("staged Claude overlay for Kiro provider inheriting Claude launch behavior")
	}
}

func TestStageFilesSurfacesKiroPreservationWarning(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "AGENTS.md"), []byte("project instructions"), 0o600); err != nil {
		t.Fatalf("write project instructions: %v", err)
	}

	packOverlay := t.TempDir()
	fallbackInstructions := filepath.Join(packOverlay, "per-provider", "kiro", "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(fallbackInstructions), 0o755); err != nil {
		t.Fatalf("mkdir Kiro fallback instructions: %v", err)
	}
	if err := os.WriteFile(fallbackInstructions, []byte("fallback instructions"), 0o644); err != nil {
		t.Fatalf("write Kiro fallback instructions: %v", err)
	}

	var warnings bytes.Buffer
	ops := newCapturingStageOps()
	_, err := stageFiles(context.Background(), ops, "gc-kiro", runtime.Config{
		WorkDir:         workDir,
		ProviderName:    "kiro",
		PackOverlayDirs: []string{packOverlay},
	}, "", &warnings)
	if err != nil {
		t.Fatalf("stageFiles: %v", err)
	}
	if got := ops.files["/workspace/AGENTS.md"]; got != "project instructions" {
		t.Fatalf("staged AGENTS.md = %q, want project instructions preserved", got)
	}
	if got := warnings.String(); !strings.Contains(got, "overlay: preserving existing") || !strings.Contains(got, "AGENTS.md") {
		t.Fatalf("warnings = %q, want Kiro preservation warning", got)
	}
}

// A work dir that already holds gc's own Kiro fallback is seeded into the pod
// stage and then re-staged by the same overlay. Keeping it preserves nothing,
// so pod staging must stage the fallback without a warning.
func TestStageFilesQuietWhenWorkDirHoldsKiroFallback(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "AGENTS.md"), []byte("fallback instructions"), 0o644); err != nil {
		t.Fatalf("write staged Kiro fallback: %v", err)
	}

	packOverlay := t.TempDir()
	fallbackInstructions := filepath.Join(packOverlay, "per-provider", "kiro", "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(fallbackInstructions), 0o755); err != nil {
		t.Fatalf("mkdir Kiro fallback instructions: %v", err)
	}
	if err := os.WriteFile(fallbackInstructions, []byte("fallback instructions"), 0o644); err != nil {
		t.Fatalf("write Kiro fallback instructions: %v", err)
	}

	var warnings bytes.Buffer
	ops := newCapturingStageOps()
	_, err := stageFiles(context.Background(), ops, "gc-kiro", runtime.Config{
		WorkDir:         workDir,
		ProviderName:    "kiro",
		PackOverlayDirs: []string{packOverlay},
	}, "", &warnings)
	if err != nil {
		t.Fatalf("stageFiles: %v", err)
	}
	if got := ops.files["/workspace/AGENTS.md"]; got != "fallback instructions" {
		t.Fatalf("staged AGENTS.md = %q, want the Kiro fallback", got)
	}
	if got := warnings.String(); got != "" {
		t.Fatalf("warnings = %q, want none for a work dir that already holds the fallback", got)
	}
}

func TestStageFilesPropagatesFatalProviderOverlayError(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "AGENTS.md"), []byte("project instructions"), 0o600); err != nil {
		t.Fatalf("write project instructions: %v", err)
	}

	packOverlay := t.TempDir()
	nestedInstructions := filepath.Join(packOverlay, "per-provider", "kiro", "AGENTS.md", "nested.md")
	if err := os.MkdirAll(filepath.Dir(nestedInstructions), 0o755); err != nil {
		t.Fatalf("mkdir Kiro nested instructions: %v", err)
	}
	if err := os.WriteFile(nestedInstructions, []byte("nested instructions"), 0o644); err != nil {
		t.Fatalf("write Kiro nested instructions: %v", err)
	}

	var warnings bytes.Buffer
	ops := newCapturingStageOps()
	_, err := stageFiles(context.Background(), ops, "gc-kiro", runtime.Config{
		WorkDir:         workDir,
		ProviderName:    "kiro",
		PackOverlayDirs: []string{packOverlay},
	}, "", &warnings)
	if err == nil {
		t.Fatal("stageFiles succeeded, want fatal provider overlay error")
	}
	if got := err.Error(); !strings.Contains(got, "staging pack overlay") || !strings.Contains(got, "AGENTS.md") {
		t.Fatalf("stageFiles error = %q, want pack overlay AGENTS.md context", got)
	}
	if strings.Contains(warnings.String(), "staging pack overlay") {
		t.Fatalf("fatal provider overlay error was demoted to warning: %q", warnings.String())
	}
}

func TestStageFilesFailsClosedWhenStreamedCopyFails(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cfg     func(src string) runtime.Config
		wantErr string
	}{
		{
			name:    "workdir",
			cfg:     func(src string) runtime.Config { return runtime.Config{WorkDir: src} },
			wantErr: "staging workdir",
		},
		{
			name: "copy_files directory",
			cfg: func(src string) runtime.Config {
				return runtime.Config{CopyFiles: []runtime.CopyEntry{{Src: src, RelDst: "data"}}}
			},
			wantErr: "staging copy_file",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := t.TempDir()
			if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("first entry"), 0o644); err != nil {
				t.Fatal(err)
			}
			removedDir := filepath.Join(src, "z-dir")
			if err := os.Mkdir(removedDir, 0o755); err != nil {
				t.Fatal(err)
			}
			ops := &streamStageOps{onTarStdin: func(_ context.Context, stdin io.Reader) error {
				// a.txt's header has reached the pod and its producer is blocked
				// on the body, so the walk has not yet reached z-dir.
				if _, err := tar.NewReader(stdin).Next(); err != nil {
					return err
				}
				if err := os.Remove(removedDir); err != nil {
					return err
				}
				_, err := io.Copy(io.Discard, stdin)
				return err
			}}

			var warnings bytes.Buffer
			_, err := stageFiles(context.Background(), ops, "gc-stream", tc.cfg(src), "", &warnings)
			if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("stageFiles error = %v, want %q wrapping the walk failure", err, tc.wantErr)
			}
			if ops.ran("touch", "/workspace/.gc-ready") {
				t.Fatal("stageFiles released the init container onto a partially extracted tree")
			}
			if warnings.Len() != 0 {
				t.Fatalf("warnings = %q, want the copy failure returned instead", warnings.String())
			}
		})
	}
}

func TestStageFilesSkipsAbsentSources(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	ops := &streamStageOps{onTarStdin: func(context.Context, io.Reader) error {
		return errors.New("an absent source was streamed")
	}}

	var warnings bytes.Buffer
	workDirStaged, err := stageFiles(context.Background(), ops, "gc-absent", runtime.Config{
		WorkDir:   missing,
		CopyFiles: []runtime.CopyEntry{{Src: missing, RelDst: "data"}},
	}, "", &warnings)
	if err != nil {
		t.Fatalf("stageFiles: %v", err)
	}
	if workDirStaged {
		t.Fatal("stageFiles reported an absent workdir as staged")
	}
	if !ops.ran("touch", "/workspace/.gc-ready") {
		t.Fatal("stageFiles did not release the init container")
	}
	if warnings.Len() != 0 {
		t.Fatalf("warnings = %q, want absent sources skipped silently", warnings.String())
	}
}

func TestStageFilesReportsWorkDirStagedOnlyAfterSuccessfulCopy(t *testing.T) {
	t.Run("streamed directory copy succeeds", func(t *testing.T) {
		city := t.TempDir()
		workDir := filepath.Join(city, "rigs", "team")
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(workDir, "task.txt"), []byte("task"), 0o644); err != nil {
			t.Fatal(err)
		}
		staged, err := stageFiles(context.Background(), newCapturingStageOps(), "pod", runtime.Config{WorkDir: workDir}, city, io.Discard)
		if err != nil {
			t.Fatalf("stageFiles: %v", err)
		}
		if !staged {
			t.Fatal("stageFiles reported a completed workdir copy as unstaged")
		}
	})

	for _, tc := range []struct {
		name    string
		workDir func(t *testing.T) string
	}{
		{name: "unavailable source", workDir: func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing") }},
		{name: "non-directory source", workDir: func(t *testing.T) string {
			file := filepath.Join(t.TempDir(), "workdir")
			if err := os.WriteFile(file, []byte("not a directory"), 0o644); err != nil {
				t.Fatal(err)
			}
			return file
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			staged, err := stageFiles(context.Background(), newCapturingStageOps(), "pod", runtime.Config{WorkDir: tc.workDir(t)}, "", io.Discard)
			if err != nil {
				t.Fatalf("stageFiles: %v", err)
			}
			if staged {
				t.Fatal("stageFiles authorized an unavailable or non-directory workdir")
			}
		})
	}

	t.Run("streamed copy fails", func(t *testing.T) {
		workDir := t.TempDir()
		copyErr := errors.New("stream rejected")
		ops := &streamStageOps{onTarStdin: func(context.Context, io.Reader) error { return copyErr }}
		staged, err := stageFiles(context.Background(), ops, "pod", runtime.Config{WorkDir: workDir}, "", io.Discard)
		if staged || !errors.Is(err, copyErr) {
			t.Fatalf("stageFiles = (%v, %v), want (false, %v)", staged, err, copyErr)
		}
	})
}

func TestInitCityInPodSkipsSuccessfullyStagedNestedWorkDir(t *testing.T) {
	city := t.TempDir()
	workDir := filepath.Join(city, "rigs", "team")
	for name, content := range map[string]string{
		"active.txt":      "active workdir",
		"nested/task.txt": "nested active workdir content",
	} {
		file := filepath.Join(workDir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"rigs/teamwork/keep.txt": "shared-prefix sibling",
		"rigs/other/keep.txt":    "ordinary city content",
	} {
		file := filepath.Join(city, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	stageOps := newCapturingStageOps()
	workDirStaged, err := stageFiles(context.Background(), stageOps, "pod", runtime.Config{WorkDir: workDir}, city, io.Discard)
	if err != nil {
		t.Fatalf("stageFiles: %v", err)
	}
	if !workDirStaged {
		t.Fatal("nested workdir copy did not complete")
	}
	if stageOps.files["/workspace/rigs/team/active.txt"] != "active workdir" {
		t.Fatal("dedicated workdir copy did not reach its projected workspace path")
	}
	skipRel := cityTemplateSkipRel(workDirStaged, city, workDir)
	if skipRel != filepath.Join("rigs", "team") {
		t.Fatalf("city template exclusion = %q, want %q", skipRel, filepath.Join("rigs", "team"))
	}

	cityOps := newCapturingStageOps()
	if err := initCityInPod(context.Background(), cityOps, "pod", city, skipRel, nil, nil); err != nil {
		t.Fatalf("initCityInPod: %v", err)
	}
	for _, skipped := range []string{"/tmp/city-src/rigs/team/active.txt", "/tmp/city-src/rigs/team/nested/task.txt"} {
		if _, ok := cityOps.files[skipped]; ok {
			t.Errorf("city template recopied successfully staged workdir file %q", skipped)
		}
	}
	for path, want := range map[string]string{
		"/tmp/city-src/rigs/teamwork/keep.txt": "shared-prefix sibling",
		"/tmp/city-src/rigs/other/keep.txt":    "ordinary city content",
	} {
		if got := cityOps.files[path]; got != want {
			t.Errorf("city template file %q = %q, want %q", path, got, want)
		}
	}
}

func TestInitCityInPodKeepsUnstagedWorkDirInTemplate(t *testing.T) {
	city := t.TempDir()
	workDir := filepath.Join(city, "rigs", "team")
	if err := os.MkdirAll(filepath.Dir(workDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workDir, []byte("unstaged workdir"), 0o644); err != nil {
		t.Fatal(err)
	}

	workDirStaged, err := stageFiles(context.Background(), newCapturingStageOps(), "pod", runtime.Config{WorkDir: workDir}, city, io.Discard)
	if err != nil {
		t.Fatalf("stageFiles: %v", err)
	}
	if workDirStaged {
		t.Fatal("non-directory workdir was reported as staged")
	}
	skipRel := cityTemplateSkipRel(workDirStaged, city, workDir)
	if skipRel != "" {
		t.Fatalf("unstaged workdir exclusion = %q, want empty", skipRel)
	}

	cityOps := newCapturingStageOps()
	if err := initCityInPod(context.Background(), cityOps, "pod", city, skipRel, nil, nil); err != nil {
		t.Fatalf("initCityInPod: %v", err)
	}
	if got := cityOps.files["/tmp/city-src/rigs/team"]; got != "unstaged workdir" {
		t.Fatalf("city template workdir = %q, want the unstaged source file", got)
	}
}

func TestWaitForExecReadySucceedsImmediately(t *testing.T) {
	ops := &execReadyOps{}

	if err := waitForExecReady(context.Background(), ops, "pod", time.Second); err != nil {
		t.Fatalf("waitForExecReady: %v", err)
	}
	if got := ops.calls; got != 1 {
		t.Fatalf("exec calls = %d, want 1", got)
	}
	if got := ops.commands[0]; len(got) != 1 || got[0] != "true" {
		t.Fatalf("probe command = %v, want [true]", got)
	}
}

func TestWaitForExecReadyRetriesTransientErrors(t *testing.T) {
	ops := &execReadyOps{
		errors: []error{
			errors.New("container not found"),
			errors.New("container not found"),
			nil,
		},
	}

	if err := waitForExecReady(context.Background(), ops, "pod", 2*time.Second); err != nil {
		t.Fatalf("waitForExecReady: %v", err)
	}
	if got := ops.calls; got != 3 {
		t.Fatalf("exec calls = %d, want 3", got)
	}
}

func TestWaitForExecReadyTimeoutPreservesLastError(t *testing.T) {
	ops := &execReadyOps{errors: []error{errors.New("spdy endpoint unavailable")}}

	err := waitForExecReady(context.Background(), ops, "pod", time.Millisecond)
	if err == nil {
		t.Fatal("waitForExecReady succeeded, want timeout error")
	}
	if !strings.Contains(err.Error(), "exec not ready in pod/stage after 1ms") {
		t.Fatalf("error = %q, want timeout context", err)
	}
	if !errors.Is(err, ops.errors[0]) {
		t.Fatalf("error = %v, want wrapped last exec error %v", err, ops.errors[0])
	}
}

func TestWaitForExecReadyReturnsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ops := &execReadyOps{errors: []error{errors.New("container not found")}}
	cancel()

	err := waitForExecReady(ctx, ops, "pod", time.Second)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("waitForExecReady error = %v, want context.Canceled", err)
	}
	if got := ops.calls; got != 0 {
		t.Fatalf("exec calls after context cancellation = %d, want 0", got)
	}
}

func TestWaitForExecReadyReturnsContextCancellationDuringDelay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	firstProbe := make(chan struct{})
	ops := &execReadyOps{
		errors: []error{errors.New("container not found")},
		afterExec: func() {
			go func() {
				time.Sleep(10 * time.Millisecond)
				cancel()
			}()
		},
		firstProbeCh: firstProbe,
	}

	err := waitForExecReady(ctx, ops, "pod", time.Second)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("waitForExecReady error = %v, want context.Canceled", err)
	}
	select {
	case <-firstProbe:
	default:
		t.Fatal("exec probe was not attempted before cancellation")
	}
	if got := ops.calls; got != 1 {
		t.Fatalf("exec calls = %d, want 1", got)
	}
}

type capturingStageOps struct {
	files map[string]string
}

func newCapturingStageOps() *capturingStageOps {
	return &capturingStageOps{files: make(map[string]string)}
}

func (o *capturingStageOps) createPod(context.Context, *corev1.Pod) (*corev1.Pod, error) {
	return nil, nil
}

func (o *capturingStageOps) getPod(context.Context, string) (*corev1.Pod, error) {
	return &corev1.Pod{
		Status: corev1.PodStatus{
			InitContainerStatuses: []corev1.ContainerStatus{{
				State: corev1.ContainerState{
					Running: &corev1.ContainerStateRunning{},
				},
			}},
		},
	}, nil
}

func (o *capturingStageOps) deletePod(context.Context, string, int64) error {
	return nil
}

func (o *capturingStageOps) listPods(context.Context, string, string) ([]corev1.Pod, error) {
	return nil, nil
}

func (o *capturingStageOps) execInPod(_ context.Context, _, _ string, cmd []string, stdin io.Reader) (string, error) {
	dstDir := ""
	switch {
	case len(cmd) == 6 && cmd[0] == "sh" && cmd[4] != "" && cmd[5] == archiveExtractAck:
		dstDir = cmd[4]
	case len(cmd) == 5 && cmd[0] == "tar" && cmd[3] == "-C":
		dstDir = cmd[4]
	}
	if dstDir != "" && stdin != nil {
		tr := tar.NewReader(stdin)
		for {
			hdr, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return "", err
			}
			if hdr.FileInfo().IsDir() {
				continue
			}
			data, err := io.ReadAll(tr)
			if err != nil {
				return "", err
			}
			o.files[path.Join(dstDir, hdr.Name)] = string(data)
		}
		return archiveExtractAck + "\n", nil
	}
	return "", nil
}

type execReadyOps struct {
	errors       []error
	calls        int
	commands     [][]string
	afterExec    func()
	firstProbeCh chan<- struct{}
}

func (o *execReadyOps) createPod(context.Context, *corev1.Pod) (*corev1.Pod, error) {
	return nil, nil
}

func (o *execReadyOps) getPod(context.Context, string) (*corev1.Pod, error) {
	return nil, nil
}

func (o *execReadyOps) deletePod(context.Context, string, int64) error {
	return nil
}

func (o *execReadyOps) listPods(context.Context, string, string) ([]corev1.Pod, error) {
	return nil, nil
}

func (o *execReadyOps) execInPod(_ context.Context, _, _ string, cmd []string, _ io.Reader) (string, error) {
	o.calls++
	o.commands = append(o.commands, append([]string(nil), cmd...))
	if o.firstProbeCh != nil && o.calls == 1 {
		close(o.firstProbeCh)
	}
	if o.afterExec != nil {
		o.afterExec()
	}
	if o.calls <= len(o.errors) {
		return "", o.errors[o.calls-1]
	}
	return "", nil
}

// streamStageOps is a k8sOps whose tar-extract exec is driven by a test hook,
// so tests control how (and whether) the streamed archive is consumed.
type streamStageOps struct {
	capturingStageOps
	onTarStdin func(ctx context.Context, stdin io.Reader) error
	omitAck    bool
	commands   [][]string
}

type stagingWriteFunc func([]byte) (int, error)

func (f stagingWriteFunc) Write(p []byte) (int, error) { return f(p) }

func (o *streamStageOps) ran(cmd ...string) bool {
	return slices.ContainsFunc(o.commands, func(got []string) bool { return slices.Equal(got, cmd) })
}

func (o *streamStageOps) execInPod(ctx context.Context, pod, container string, cmd []string, stdin io.Reader) (string, error) {
	o.commands = append(o.commands, slices.Clone(cmd))
	if len(cmd) == 6 && cmd[0] == "sh" && stdin != nil {
		if err := o.onTarStdin(ctx, stdin); err != nil {
			return "", err
		}
		if o.omitAck {
			return "", nil
		}
		return archiveExtractAck + "\n", nil
	}
	return o.capturingStageOps.execInPod(ctx, pod, container, cmd, stdin)
}

// writeLargeTree fills dir with files whose archive far exceeds any pipe or
// tar block size, so a producer cannot finish without the consumer reading.
func writeLargeTree(t *testing.T, dir string) {
	t.Helper()
	chunk := bytes.Repeat([]byte("0123456789abcdef"), 64*1024) // 1 MiB
	for i := range 4 {
		if err := os.WriteFile(filepath.Join(dir, "big"+string(rune('0'+i))), chunk, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func runWithin(t *testing.T, name string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not return: producer or consumer left blocked", name)
	}
}

func TestCopyDirToPodStreamsArchiveToExec(t *testing.T) {
	src := t.TempDir()
	writeLargeTree(t, src)
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "small.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := map[string]int{}
	replacement := bytes.Repeat([]byte("changed!"), 128*1024) // 1 MiB
	ops := &streamStageOps{onTarStdin: func(_ context.Context, stdin io.Reader) error {
		// The producer must still be blocked on an earlier entry here. A
		// prebuilt archive would contain the old big3 bytes.
		if err := os.WriteFile(filepath.Join(src, "big3"), replacement, 0o644); err != nil {
			return err
		}
		tr := tar.NewReader(stdin)
		for {
			hdr, err := tr.Next()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			body, err := io.ReadAll(tr)
			if err != nil {
				return err
			}
			got[hdr.Name] = len(body)
			if hdr.Name == "big3" && !bytes.Equal(body, replacement) {
				return errors.New("big3 was archived before exec began consuming stdin")
			}
		}
	}}

	if err := copyDirToPod(context.Background(), ops, "pod", "stage", src, "/dst", nil); err != nil {
		t.Fatalf("copyDirToPod: %v", err)
	}
	for name, want := range map[string]int{"big0": 1 << 20, "big3": 1 << 20, "sub/small.txt": 5} {
		if got[name] != want {
			t.Errorf("entry %q size = %d, want %d (entries: %v)", name, got[name], want, got)
		}
	}
}

func TestCopyDirToPodPreservesArchiveContents(t *testing.T) {
	src := t.TempDir()
	writeLargeTree(t, src)
	ops := newCapturingStageOps()

	if err := copyDirToPod(context.Background(), ops, "pod", "stage", src, "/dst", nil); err != nil {
		t.Fatalf("copyDirToPod: %v", err)
	}
	want, err := os.ReadFile(filepath.Join(src, "big2"))
	if err != nil {
		t.Fatal(err)
	}
	if ops.files["/dst/big2"] != string(want) {
		t.Fatalf("extracted /dst/big2 differs from source (len %d vs %d)", len(ops.files["/dst/big2"]), len(want))
	}
}

func TestCopyDirToPodExecFailureBeforeReadingReleasesProducer(t *testing.T) {
	src := t.TempDir()
	writeLargeTree(t, src)
	execErr := errors.New("tar: not found")
	ops := &streamStageOps{onTarStdin: func(context.Context, io.Reader) error { return execErr }}

	var err error
	runWithin(t, "copyDirToPod", func() {
		err = copyDirToPod(context.Background(), ops, "pod", "stage", src, "/dst", nil)
	})
	if !errors.Is(err, execErr) {
		t.Fatalf("copyDirToPod error = %v, want %v", err, execErr)
	}
}

func TestCopyDirToPodExecFailureMidStreamReleasesProducer(t *testing.T) {
	src := t.TempDir()
	writeLargeTree(t, src)
	execErr := errors.New("stream reset by peer")
	ops := &streamStageOps{onTarStdin: func(_ context.Context, stdin io.Reader) error {
		if _, err := io.ReadFull(stdin, make([]byte, 64*1024)); err != nil {
			return err
		}
		return execErr
	}}

	var err error
	runWithin(t, "copyDirToPod", func() {
		err = copyDirToPod(context.Background(), ops, "pod", "stage", src, "/dst", nil)
	})
	if !errors.Is(err, execErr) {
		t.Fatalf("copyDirToPod error = %v, want %v", err, execErr)
	}
}

func TestCopyDirToPodCancellationReleasesProducer(t *testing.T) {
	src := t.TempDir()
	writeLargeTree(t, src)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ops := &streamStageOps{onTarStdin: func(ctx context.Context, stdin io.Reader) error {
		if _, err := io.ReadFull(stdin, make([]byte, 64*1024)); err != nil {
			return err
		}
		cancel()
		<-ctx.Done() // the real exec stops streaming when its context ends
		return ctx.Err()
	}}

	var err error
	runWithin(t, "copyDirToPod", func() {
		err = copyDirToPod(ctx, ops, "pod", "stage", src, "/dst", nil)
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("copyDirToPod error = %v, want context.Canceled", err)
	}
}

func TestTarDirWalkFailureDoesNotWriteTrailer(t *testing.T) {
	src := t.TempDir()
	payload := bytes.Repeat([]byte("x"), 512)
	if err := os.WriteFile(filepath.Join(src, "a.txt"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	removedDir := filepath.Join(src, "z-dir")
	if err := os.Mkdir(removedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	removed := false
	w := stagingWriteFunc(func(p []byte) (int, error) {
		n, err := archive.Write(p)
		if err == nil && !removed && bytes.Equal(p, payload) {
			removed = true
			if removeErr := os.Remove(removedDir); removeErr != nil {
				return n, removeErr
			}
		}
		return n, err
	})
	err := tarDir(src, w)
	if !os.IsNotExist(err) {
		t.Fatalf("tarDir error = %v, want missing next directory", err)
	}
	if !removed {
		t.Fatal("test did not remove the directory during the walk")
	}
	if archive.Len() != 1024 { // one complete header and 512-byte body, no trailer
		t.Fatalf("archive length = %d, want 1024 without a success trailer", archive.Len())
	}
}

func TestCopyDirToPodShortSuccessfulExecIsIncomplete(t *testing.T) {
	src := t.TempDir()
	writeLargeTree(t, src)
	ops := &streamStageOps{onTarStdin: func(_ context.Context, stdin io.Reader) error {
		_, err := io.ReadFull(stdin, make([]byte, 64*1024))
		return err // an exec that returns success after reading only part of stdin
	}}
	if err := copyDirToPod(context.Background(), ops, "pod", "stage", src, "/dst", nil); !errors.Is(err, errArchiveIncomplete) {
		t.Fatalf("copyDirToPod error = %v, want incomplete archive", err)
	}
}

func TestCopyDirToPodRequiresPodAcknowledgement(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "file"), []byte("contents"), 0o644); err != nil {
		t.Fatal(err)
	}
	ops := &streamStageOps{
		onTarStdin: func(_ context.Context, stdin io.Reader) error {
			_, err := io.Copy(io.Discard, stdin)
			return err
		},
		omitAck: true,
	}
	if err := copyDirToPod(context.Background(), ops, "pod", "stage", src, "/dst", nil); err == nil || !strings.Contains(err.Error(), "did not acknowledge") {
		t.Fatalf("copyDirToPod error = %v, want missing pod acknowledgement", err)
	}
}

func TestCopyDirToPodAcceptsFirstTarTrailerBlock(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "file"), bytes.Repeat([]byte("x"), 512), 0o644); err != nil {
		t.Fatal(err)
	}
	ops := &streamStageOps{onTarStdin: func(_ context.Context, stdin io.Reader) error {
		// Header, 512-byte body, and the first zero trailer block. The tar
		// writer can still be blocked writing its second trailer block.
		_, err := io.CopyN(io.Discard, stdin, 3*512)
		return err
	}}
	if err := copyDirToPod(context.Background(), ops, "pod", "stage", src, "/dst", nil); err != nil {
		t.Fatalf("copyDirToPod: %v", err)
	}
}

func TestStreamArchiveProducerFailureIsReturnedAndConsumerSeesError(t *testing.T) {
	produceErr := errors.New("walk failed")
	extractErr := errors.New("tar: unexpected EOF")
	var readErr error
	err := streamArchive(
		func(w io.Writer, _ func()) error {
			_, _ = w.Write([]byte("partial"))
			return produceErr
		},
		func(r io.Reader) error {
			_, readErr = io.ReadAll(r)
			return extractErr // the extractor's own report of the truncated stream
		})
	if !errors.Is(err, produceErr) || errors.Is(err, extractErr) {
		t.Fatalf("streamArchive error = %v, want the producer error %v instead of the consumer's", err, produceErr)
	}
	if !errors.Is(readErr, produceErr) {
		t.Fatalf("consumer read error = %v, want the producer error", readErr)
	}
}

func TestStreamArchiveConsumerStopsEarlyUnblocksProducer(t *testing.T) {
	var writeErr error
	returned := false
	err := streamArchive(
		func(w io.Writer, _ func()) error {
			defer func() { returned = true }()
			buf := make([]byte, 32*1024)
			for {
				if _, err := w.Write(buf); err != nil {
					writeErr = err
					return err
				}
			}
		},
		func(r io.Reader) error {
			_, err := io.ReadFull(r, make([]byte, 1024))
			return err // returns nil without draining the stream
		})
	if !errors.Is(err, errArchiveIncomplete) {
		t.Fatalf("streamArchive error = %v, want incomplete archive", err)
	}
	if !returned {
		t.Fatal("streamArchive returned while the producer was still running")
	}
	if !errors.Is(writeErr, errArchiveConsumerDone) {
		t.Fatalf("producer write error = %v, want errArchiveConsumerDone", writeErr)
	}
}

func TestStreamArchiveConsumerPanicReleasesProducer(t *testing.T) {
	producerDone := make(chan struct{})
	func() {
		defer func() {
			if recovered := recover(); recovered != "consumer panic" {
				t.Errorf("recovered %v, want consumer panic", recovered)
			}
		}()
		_ = streamArchive(
			func(w io.Writer, _ func()) error {
				defer close(producerDone)
				for {
					if _, err := w.Write(make([]byte, 32*1024)); err != nil {
						return err
					}
				}
			},
			func(r io.Reader) error {
				if _, err := io.ReadFull(r, make([]byte, 1024)); err != nil {
					return err
				}
				panic("consumer panic")
			})
	}()
	select {
	case <-producerDone:
	case <-time.After(10 * time.Second):
		t.Fatal("producer remained blocked after consumer panic")
	}
}

func TestStageFilesProjectsScopedStoreFilesOutsideWorkDir(t *testing.T) {
	cityRoot := t.TempDir()
	storeRoot := filepath.Join(cityRoot, "rigs", "team")
	beadsDir := filepath.Join(storeRoot, ".beads")
	if err := os.MkdirAll(beadsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", beadsDir, err)
	}
	for name, body := range map[string]string{
		"metadata.json": `{"dolt_database":"team"}`,
		"identity.toml": `id = "team-project"`,
		"config.yaml":   "issue_prefix: tm\n",
		"secret.db":     "not part of the identity",
	} {
		if err := os.WriteFile(filepath.Join(beadsDir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("WriteFile(%q): %v", name, err)
		}
	}
	worktree := filepath.Join(cityRoot, ".gc", "worktrees", "team", "worker")
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", worktree, err)
	}

	ops := newCapturingStageOps()
	if _, err := stageFiles(context.Background(), ops, "gc-worktree", runtime.Config{
		WorkDir: worktree,
		Env:     map[string]string{"GC_CITY": cityRoot, "GC_STORE_ROOT": storeRoot, "GC_BEADS_PROJECT_ID": "team-project"},
	}, cityRoot, io.Discard); err != nil {
		t.Fatalf("stageFiles: %v", err)
	}
	for name, want := range map[string]string{
		"metadata.json": `{"dolt_database":"team"}`,
		"identity.toml": `id = "team-project"`,
		"config.yaml":   "issue_prefix: tm\n",
	} {
		if got := ops.files["/workspace/rigs/team/.beads/"+name]; got != want {
			t.Errorf("staged %s = %q, want %q", name, got, want)
		}
	}
	if _, ok := ops.files["/workspace/rigs/team/.beads/secret.db"]; ok {
		t.Error("staged a store file outside the identity set")
	}
}

func TestStageFilesLeavesStoreFilesToWorkDirAndNonHostedScopes(t *testing.T) {
	cityRoot := t.TempDir()
	storeRoot := filepath.Join(cityRoot, "rigs", "team")
	if err := os.MkdirAll(filepath.Join(storeRoot, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storeRoot, ".beads", "metadata.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(cityRoot, ".gc", "worktrees", "team", "worker")
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	ops := newCapturingStageOps()
	if _, err := stageFiles(context.Background(), ops, "gc-local", runtime.Config{
		WorkDir: worktree,
		Env:     map[string]string{"GC_CITY": cityRoot, "GC_STORE_ROOT": storeRoot},
	}, cityRoot, io.Discard); err != nil {
		t.Fatalf("stageFiles: %v", err)
	}
	if _, ok := ops.files["/workspace/rigs/team/.beads/metadata.json"]; ok {
		t.Error("staged store files for a session with no hosted identity")
	}
}

// containmentSentinel is synthetic; fixtures never read an operator-owned path.
const containmentSentinel = "SYNTHETIC-OUTSIDE-ga-cc5ut2kr"

func containmentWrite(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
}

func containmentLink(t *testing.T, target, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func containmentTree(t *testing.T) (string, string) {
	t.Helper()
	base := t.TempDir()
	root, outside := filepath.Join(base, "repo"), filepath.Join(base, "repo-secret")
	containmentWrite(t, filepath.Join(root, "keep.txt"), "retained")
	containmentWrite(t, filepath.Join(outside, "secret.txt"), containmentSentinel)
	return root, outside
}

// Directory keys end in "/" so the exact expected entry set also pins entry types.
func assertContainedArchive(t *testing.T, archive []byte, root string, want map[string]string) {
	t.Helper()
	if bytes.Contains(archive, []byte(containmentSentinel)) {
		t.Error("archive contains synthetic outside bytes")
	}
	got := make(map[string]string)
	tr := tar.NewReader(bytes.NewReader(archive))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("reading archive: %v", err)
		}
		assertContainmentHeader(t, h)
		key := filepath.ToSlash(h.Name)
		if h.Typeflag == tar.TypeDir {
			key += "/"
		}
		if _, expected := want[key]; expected {
			info, err := os.Stat(filepath.Join(root, filepath.FromSlash(h.Name)))
			if err != nil {
				t.Fatal(err)
			}
			if h.Mode&0o777 != int64(info.Mode().Perm()) {
				t.Errorf("entry %q mode = %o, want source mode %o", h.Name, h.Mode, info.Mode().Perm())
			}
		}
		if _, duplicate := got[key]; duplicate {
			t.Errorf("duplicate archive entry %q", key)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		got[key] = string(body)
	}
	if len(got) != len(want) {
		t.Errorf("archive entry count = %d, want %d; got %v", len(got), len(want), got)
	}
	for name, body := range want {
		if actual, ok := got[name]; !ok || actual != body {
			t.Errorf("entry %q = (%q, %v), want %q present", name, actual, ok, body)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("unexpected archive entry %q", name)
		}
	}
}

func assertContainmentHeader(t *testing.T, h *tar.Header) {
	t.Helper()
	if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir {
		t.Errorf("entry %q has type %d, want regular or directory", h.Name, h.Typeflag)
	}
	if h.Linkname != "" || h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
		t.Errorf("entry %q has link/ownership metadata: %+v", h.Name, h)
	}
	if filepath.IsAbs(h.Name) || slices.Contains(strings.Split(filepath.ToSlash(h.Name), "/"), "..") {
		t.Errorf("unsafe archive entry name %q", h.Name)
	}
}

func TestTarDirContainment(t *testing.T) {
	for _, tc := range []struct {
		name     string
		files    map[string]string
		links    map[string]string
		want     map[string]string
		skipRel  string
		rootLink bool
	}{
		{
			name: "T1_relative_in_tree_file", files: map[string]string{"target.txt": "inside"},
			links: map[string]string{"link": "target.txt"},
			want:  map[string]string{"keep.txt": "retained", "target.txt": "inside", "link": "inside"},
		},
		{
			name: "T2_absolute_in_tree_file", files: map[string]string{"target.txt": "inside"},
			links: map[string]string{"link": "@ROOT@/target.txt"},
			want:  map[string]string{"keep.txt": "retained", "target.txt": "inside", "link": "inside"},
		},
		{
			name: "T3_absolute_escape", links: map[string]string{"escape": "@OUTSIDE@/secret.txt"},
			want: map[string]string{"keep.txt": "retained"},
		},
		{
			name: "T4_relative_escape", links: map[string]string{"nested/escape": "../../repo-secret/secret.txt"},
			want: map[string]string{"keep.txt": "retained", "nested/": ""},
		},
		{
			name: "T5_escaping_chain", links: map[string]string{"a": "b", "b": "@OUTSIDE@/secret.txt"},
			want: map[string]string{"keep.txt": "retained"},
		},
		{
			name: "T5b_leaves_then_returns_inside", files: map[string]string{"target.txt": "inside"},
			links: map[string]string{"link": "@OUTSIDE@/return"},
			want:  map[string]string{"keep.txt": "retained", "target.txt": "inside", "link": "inside"},
		},
		{
			name: "T6_repository_shaped_escape",
			links: map[string]string{
				".git/info/escape":          "../../../repo-secret/secret.txt",
				"src/vendor/docs/readme.md": "../../../../repo-secret/secret.txt",
			},
			want: map[string]string{
				"keep.txt": "retained", ".git/": "", ".git/info/": "",
				"src/": "", "src/vendor/": "", "src/vendor/docs/": "",
			},
		},
		{
			name: "T7_in_tree_directory_link", files: map[string]string{"dir/sub/file": "inside"},
			links: map[string]string{"alias": "dir", "root-alias": "."},
			want: map[string]string{
				"keep.txt": "retained", "dir/": "", "dir/sub/": "", "dir/sub/file": "inside",
				"alias/": "", "root-alias/": "",
			},
		},
		{
			name: "T8_outside_directory_link", links: map[string]string{"escape": "@OUTSIDE@"},
			want: map[string]string{"keep.txt": "retained"},
		},
		{
			name:  "T9_broken_links",
			links: map[string]string{"broken": "../repo-secret/missing", "a": "b", "b": "missing"},
			want:  map[string]string{"keep.txt": "retained"},
		},
		{
			name: "T10_looping_links", links: map[string]string{"a": "b", "b": "a"},
			want: map[string]string{"keep.txt": "retained"},
		},
		{
			name: "T11_ordinary_files",
			files: map[string]string{
				"empty": "", "unicode-雪": "雪", "block-511": strings.Repeat("a", 511),
				"block-512": strings.Repeat("b", 512), "block-513": strings.Repeat("c", 513),
			},
			want: map[string]string{
				"keep.txt": "retained", "empty": "", "unicode-雪": "雪", "block-511": strings.Repeat("a", 511),
				"block-512": strings.Repeat("b", 512), "block-513": strings.Repeat("c", 513),
			},
		},
		{
			name: "T12_shared_prefix_sibling", links: map[string]string{"escape": "@OUTSIDE@/secret.txt"},
			want: map[string]string{"keep.txt": "retained"},
		},
		{
			name: "T13_leading_dot_names", files: map[string]string{"..hidden": "inside"},
			links: map[string]string{"..hidden-link": "..hidden"},
			want:  map[string]string{"keep.txt": "retained", "..hidden": "inside", "..hidden-link": "inside"},
		},
		{
			name: "T14_symlinked_configured_root", rootLink: true, files: map[string]string{"target.txt": "inside"},
			links: map[string]string{"link": "target.txt", "escape": "@OUTSIDE@/secret.txt"},
			want:  map[string]string{"keep.txt": "retained", "target.txt": "inside", "link": "inside"},
		},
		{
			name: "T15_link_at_skipRel", skipRel: "omit",
			links: map[string]string{"omit": "@OUTSIDE@/secret.txt"},
			want:  map[string]string{"keep.txt": "retained"},
		},
		{
			name: "T15_link_into_skipped_subtree", skipRel: "skip",
			files: map[string]string{"skip/data": "inside", "skip-more/data": "sibling"},
			links: map[string]string{"kept-link": "skip/data"},
			want: map[string]string{
				"keep.txt": "retained", "kept-link": "inside", "skip-more/": "", "skip-more/data": "sibling",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, outside := containmentTree(t)
			for name, content := range tc.files {
				containmentWrite(t, filepath.Join(root, filepath.FromSlash(name)), content)
			}
			containmentLink(t, filepath.Join(root, "target.txt"), filepath.Join(outside, "return"))
			for name, target := range tc.links {
				target = strings.ReplaceAll(target, "@ROOT@", filepath.ToSlash(root))
				target = strings.ReplaceAll(target, "@OUTSIDE@", filepath.ToSlash(outside))
				containmentLink(t, filepath.FromSlash(target), filepath.Join(root, filepath.FromSlash(name)))
			}
			configuredRoot := root
			if tc.rootLink {
				configuredRoot = filepath.Join(filepath.Dir(root), "configured")
				containmentLink(t, root, configuredRoot)
			}
			var archive bytes.Buffer
			if err := tarDirSkippingWithWalkComplete(configuredRoot, tc.skipRel, &archive, nil, nil); err != nil {
				t.Fatalf("tar directory: %v", err)
			}
			assertContainedArchive(t, archive.Bytes(), root, tc.want)
		})
	}
}

func TestTarDirContainmentEmptyAndMissingRoot(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		var archive bytes.Buffer
		root := t.TempDir()
		if err := tarDir(root, &archive); err != nil {
			t.Fatal(err)
		}
		assertContainedArchive(t, archive.Bytes(), root, map[string]string{})
	})
	t.Run("missing", func(t *testing.T) {
		var archive bytes.Buffer
		completed := false
		err := tarDirWithWalkComplete(filepath.Join(t.TempDir(), "absent"), &archive, func() { completed = true })
		if !os.IsNotExist(err) || completed || archive.Len() != 0 {
			t.Fatalf("missing root: error=%v completed=%v bytes=%d", err, completed, archive.Len())
		}
	})
}

// containmentStageOps retains complete upload bytes as well as extracted files.
type containmentStageOps struct {
	*capturingStageOps
	archives [][]byte
	commands [][]string
}

func newContainmentStageOps() *containmentStageOps {
	return &containmentStageOps{capturingStageOps: newCapturingStageOps()}
}

func (o *containmentStageOps) execInPod(ctx context.Context, pod, container string, cmd []string, stdin io.Reader) (string, error) {
	o.commands = append(o.commands, slices.Clone(cmd))
	if stdin != nil {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return "", err
		}
		o.archives = append(o.archives, data)
		stdin = bytes.NewReader(data)
	}
	return o.capturingStageOps.execInPod(ctx, pod, container, cmd, stdin)
}

func assertNoOutsideStaged(t *testing.T, ops *containmentStageOps) {
	t.Helper()
	if len(ops.archives) == 0 {
		t.Fatal("fixture did not upload an archive")
	}
	for _, data := range ops.archives {
		if bytes.Contains(data, []byte(containmentSentinel)) {
			t.Error("pod tar stdin contains outside bytes")
		}
	}
	for name, data := range ops.files {
		if strings.Contains(data, containmentSentinel) {
			t.Errorf("staged file %q contains outside bytes", name)
		}
	}
}

func assertContainmentWarnings(t *testing.T, warnings, root, outside string, entries []string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(warnings, "\n"), "\n")
	if len(entries) == 0 {
		if warnings != "" {
			t.Errorf("warnings = %q, want none", warnings)
		}
		return
	}
	if len(lines) != len(entries) {
		t.Errorf("warning line count = %d, want %d: %q", len(lines), len(entries), warnings)
	}
	if strings.Contains(warnings, outside) || strings.Contains(warnings, containmentSentinel) {
		t.Errorf("warning disclosed target path or contents: %q", warnings)
	}
	reason := ""
	for _, entry := range entries {
		quoted := strconv.Quote(entry)
		found := false
		for _, line := range lines {
			if !strings.Contains(line, quoted) {
				continue
			}
			found = true
			if !strings.HasPrefix(line, "gc: warning:") || !strings.Contains(line, root) {
				t.Errorf("warning lacks prefix/configured root: %q", line)
			}
			// Normalize names to compare the fixed diagnostic without choosing its wording.
			normalized := strings.ReplaceAll(line, quoted, "<entry>")
			fixed := strings.ReplaceAll(strings.ReplaceAll(strings.TrimPrefix(line, "gc: warning:"), quoted, ""), root, "")
			if strings.Trim(fixed, " \t:\",()") == "" {
				t.Errorf("warning lacks a reason: %q", line)
			}
			if reason != "" && normalized != reason {
				t.Errorf("warning reason varies with entry: %q versus %q", normalized, reason)
			}
			reason = normalized
		}
		if !found {
			t.Errorf("warning lacks safely quoted relative name %q: %q", entry, warnings)
		}
	}
}

func TestStageFilesContainmentWarnings(t *testing.T) {
	for _, tc := range []struct {
		name     string
		entries  []string
		rootLink bool
		relative bool
	}{
		{name: "T3_absolute_escape", entries: []string{"escape"}},
		{name: "T4_relative_escape", entries: []string{"escape"}, relative: true},
		{name: "T14_configured_root", entries: []string{"escape"}, rootLink: true},
		{name: "T21_quoted_entries", entries: []string{"line\nbreak", "tab\tname", "control-\x01-雪"}},
		{name: "T9_T10_broken_and_looping"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, outside := containmentTree(t)
			target := filepath.Join(outside, "secret.txt")
			if tc.relative {
				var err error
				target, err = filepath.Rel(root, target)
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range tc.entries {
				containmentLink(t, target, filepath.Join(root, name))
			}
			containmentLink(t, "../repo-secret/missing", filepath.Join(root, "broken"))
			containmentLink(t, "loop-b", filepath.Join(root, "loop-a"))
			containmentLink(t, "loop-a", filepath.Join(root, "loop-b"))
			configuredRoot := root
			if tc.rootLink {
				configuredRoot = filepath.Join(filepath.Dir(root), "configured")
				containmentLink(t, root, configuredRoot)
			}
			var warnings bytes.Buffer
			ops := newContainmentStageOps()
			if _, err := stageFiles(context.Background(), ops, "gc-containment", runtime.Config{WorkDir: configuredRoot}, "", &warnings); err != nil {
				t.Fatal(err)
			}
			assertNoOutsideStaged(t, ops)
			if ops.files["/workspace/keep.txt"] != "retained" {
				t.Error("ordinary workdir file was not staged")
			}
			assertContainmentWarnings(t, warnings.String(), configuredRoot, outside, tc.entries)
			if strings.Contains(warnings.String(), target) || strings.Contains(warnings.String(), strconv.Quote(target)) {
				t.Error("warning disclosed the symlink's target string")
			}
		})
	}
}

func TestSeedExistingInstructionsContainment(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outside bool
	}{
		{name: "T16_outside", outside: true},
		{name: "T16_in_tree"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, outside := containmentTree(t)
			target := filepath.Join(root, "CLAUDE.md")
			containmentWrite(t, target, "project instructions")
			if tc.outside {
				target = filepath.Join(outside, "secret.txt")
			}
			containmentLink(t, target, filepath.Join(root, "AGENTS.md"))
			stage := t.TempDir()
			var warnings bytes.Buffer
			seedExistingInstructions(root, stage, &warnings)
			data, err := os.ReadFile(filepath.Join(stage, "AGENTS.md"))
			if tc.outside {
				if !os.IsNotExist(err) {
					t.Errorf("outside instruction seed exists: error=%v data=%q", err, data)
				}
				assertContainmentWarnings(t, warnings.String(), root, outside, []string{"AGENTS.md"})
			} else {
				if err != nil || string(data) != "project instructions" {
					t.Errorf("in-tree seed = %q, error=%v", data, err)
				}
				assertContainmentWarnings(t, warnings.String(), root, outside, nil)
			}
		})
	}
	t.Run("empty_and_missing", func(t *testing.T) {
		stage := t.TempDir()
		var warnings bytes.Buffer
		seedExistingInstructions("", stage, &warnings)
		seedExistingInstructions(t.TempDir(), stage, &warnings)
		entries, err := os.ReadDir(stage)
		if err != nil || len(entries) != 0 || warnings.Len() != 0 {
			t.Fatalf("absent instructions: entries=%v error=%v warnings=%q", entries, err, warnings.String())
		}
	})
}

func TestStageFilesConfinesInstructionSeed(t *testing.T) {
	root, outside := containmentTree(t)
	containmentLink(t, filepath.Join(outside, "secret.txt"), filepath.Join(root, "AGENTS.md"))
	var warnings bytes.Buffer
	ops := newContainmentStageOps()
	if _, err := stageFiles(context.Background(), ops, "gc-seed", runtime.Config{
		WorkDir: root, OverlayDir: t.TempDir(), ProviderName: "claude",
	}, "", &warnings); err != nil {
		t.Fatal(err)
	}
	if len(ops.archives) != 2 {
		t.Fatalf("uploads = %d, want workdir and seeded overlay", len(ops.archives))
	}
	assertNoOutsideStaged(t, ops)
	if ops.files["/workspace/keep.txt"] != "retained" {
		t.Error("ordinary file missing")
	}
	if _, exists := ops.files["/workspace/AGENTS.md"]; exists {
		t.Error("outside AGENTS.md was staged")
	}
	// The workdir walk and the independent instruction seed each diagnose their skip.
	assertContainmentWarnings(t, warnings.String(), root, outside, []string{"AGENTS.md", "AGENTS.md"})
}

func TestStageFilesConfinesCopyFilesDirectory(t *testing.T) {
	root, outside := containmentTree(t)
	containmentLink(t, filepath.Join(outside, "secret.txt"), filepath.Join(root, "escape"))
	var warnings bytes.Buffer
	ops := newContainmentStageOps()
	if _, err := stageFiles(context.Background(), ops, "gc-copy", runtime.Config{
		CopyFiles: []runtime.CopyEntry{{Src: root, RelDst: "data"}},
	}, "", &warnings); err != nil {
		t.Fatal(err)
	}
	assertNoOutsideStaged(t, ops)
	if ops.files["/workspace/data/keep.txt"] != "retained" {
		t.Error("directory copy_files lost ordinary content")
	}
	if _, exists := ops.files["/workspace/data/escape"]; exists {
		t.Error("directory copy_files included escape")
	}
	assertContainmentWarnings(t, warnings.String(), root, outside, []string{"escape"})
}

func TestStageFilesAllowsExplicitSingleFileLink(t *testing.T) {
	root, outside := containmentTree(t)
	src := filepath.Join(root, "explicit.txt")
	containmentLink(t, filepath.Join(outside, "secret.txt"), src)
	var warnings bytes.Buffer
	ops := newContainmentStageOps()
	if _, err := stageFiles(context.Background(), ops, "gc-explicit", runtime.Config{
		CopyFiles: []runtime.CopyEntry{{Src: src, RelDst: "data/explicit.txt"}},
	}, "", &warnings); err != nil {
		t.Fatal(err)
	}
	if ops.files["/workspace/data/explicit.txt"] != containmentSentinel {
		t.Error("explicitly authorized single-file link was not copied")
	}
	if warnings.Len() != 0 {
		t.Errorf("explicit source warning = %q", warnings.String())
	}
}

func TestStageFilesCompletesAfterContainmentSkip(t *testing.T) {
	for _, nilWarn := range []bool{false, true} {
		name := "T22_warning_writer"
		if nilWarn {
			name = "T22_nil_writer"
		}
		t.Run(name, func(t *testing.T) {
			root, outside := containmentTree(t)
			containmentLink(t, filepath.Join(outside, "secret.txt"), filepath.Join(root, "escape"))
			var warnings bytes.Buffer
			var warn io.Writer = &warnings
			if nilWarn {
				warn = nil
			}
			ops := newContainmentStageOps()
			staged, err := stageFiles(context.Background(), ops, "gc-skip", runtime.Config{WorkDir: root}, "", warn)
			if err != nil || !staged {
				t.Fatalf("stageFiles = (%v, %v), want (true, nil)", staged, err)
			}
			if !slices.ContainsFunc(ops.commands, func(cmd []string) bool {
				return slices.Equal(cmd, []string{"touch", "/workspace/.gc-ready"})
			}) {
				t.Error("successful containment skip did not release init container")
			}
			if ops.files["/workspace/keep.txt"] != "retained" {
				t.Error("successful containment skip lost ordinary content")
			}
			assertNoOutsideStaged(t, ops)
			if !nilWarn {
				assertContainmentWarnings(t, warnings.String(), root, outside, []string{"escape"})
			}
		})
	}
}

// The swap runs synchronously on first.txt's payload, after Walk listed a/b but
// before it Lstats second.txt. No scheduling or production injection hook is needed.
func containmentSwap(t *testing.T, root, outside string) (string, func() error, *bool) {
	t.Helper()
	payload := strings.Repeat("F", 512)
	dir := filepath.Join(root, "a", "b")
	containmentWrite(t, filepath.Join(dir, "first.txt"), payload)
	containmentWrite(t, filepath.Join(dir, "second.txt"), "inside second")
	containmentWrite(t, filepath.Join(outside, "second.txt"), containmentSentinel)
	swapped := false
	swap := func() error {
		if err := os.Rename(dir, filepath.Join(filepath.Dir(root), "saved-b")); err != nil {
			return err
		}
		if err := os.Symlink(outside, dir); err != nil {
			return err
		}
		swapped = true
		return nil
	}
	return payload, swap, &swapped
}

func assertFailedContainmentStream(t *testing.T, archive []byte, swapped bool) {
	t.Helper()
	if !swapped {
		t.Fatal("fixture did not swap the ancestor during the walk")
	}
	if bytes.Contains(archive, []byte(containmentSentinel)) {
		t.Error("partial stream contains outside payload")
	}
	tr := tar.NewReader(bytes.NewReader(archive))
	for {
		h, err := tr.Next()
		if err != nil {
			break // A failed producer may leave an incomplete tar.
		}
		if filepath.ToSlash(h.Name) == "a/b/second.txt" {
			t.Error("partial stream contains swapped-entry header (must open before header)")
		}
	}
	// The preceding three directory/file headers and 512-byte payload are
	// followed by no trailer on failure. An early successful trailer is unsafe too.
	if len(archive) != 4*512 {
		t.Errorf("partial stream length = %d, want 2048 bytes without second header or trailer", len(archive))
	}
}

func TestTarDirRejectsAncestorSwap(t *testing.T) {
	root, outside := containmentTree(t)
	// The race has an exact partial-stream expectation; omit the unrelated fixture sibling.
	if err := os.Remove(filepath.Join(root, "keep.txt")); err != nil {
		t.Fatal(err)
	}
	payload, swap, swapped := containmentSwap(t, root, outside)
	var archive bytes.Buffer
	w := stagingWriteFunc(func(p []byte) (int, error) {
		n, err := archive.Write(p)
		if err == nil && !*swapped && bytes.Equal(p, []byte(payload)) {
			err = swap()
		}
		return n, err
	})
	err := tarDir(root, w)
	if err == nil {
		t.Error("tarDir succeeded after an ancestor was swapped outside")
	}
	assertFailedContainmentStream(t, archive.Bytes(), *swapped)
}

func TestStageFilesRejectsAncestorSwap(t *testing.T) {
	root, outside := containmentTree(t)
	if err := os.Remove(filepath.Join(root, "keep.txt")); err != nil {
		t.Fatal(err)
	}
	payload, swap, swapped := containmentSwap(t, root, outside)
	var archive bytes.Buffer
	ops := &streamStageOps{onTarStdin: func(_ context.Context, stdin io.Reader) error {
		tr := tar.NewReader(io.TeeReader(stdin, &archive))
		for {
			h, err := tr.Next()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
			// Reading one byte proves the producer opened first.txt and began
			// its payload write; it remains blocked until we read the rest.
			var firstByte []byte
			if filepath.ToSlash(h.Name) == "a/b/first.txt" && !*swapped {
				firstByte = make([]byte, 1)
				if _, err := io.ReadFull(tr, firstByte); err != nil {
					return err
				}
				if err := swap(); err != nil {
					return err
				}
			}
			body, err := io.ReadAll(tr)
			if err != nil {
				return err
			}
			if filepath.ToSlash(h.Name) == "a/b/first.txt" && string(append(firstByte, body...)) != payload {
				return errors.New("unexpected first payload in ancestor-swap fixture")
			}
		}
	}}
	var warnings bytes.Buffer
	_, err := stageFiles(context.Background(), ops, "gc-race", runtime.Config{WorkDir: root}, "", &warnings)
	if err == nil {
		t.Error("stageFiles succeeded after an ancestor was swapped outside")
	}
	if ops.ran("touch", "/workspace/.gc-ready") {
		t.Error("stageFiles released readiness after a confined-open failure")
	}
	if strings.Contains(warnings.String(), containmentSentinel) || strings.Contains(warnings.String(), outside) {
		t.Error("failed staging warning disclosed outside data")
	}
	assertFailedContainmentStream(t, archive.Bytes(), *swapped)
}

// TestStageFilesContainmentDiagnosticsByCase pins the diagnostic half of the
// T5, T6, T8 and T12 cases through the real staging pipeline. TestTarDirContainment
// runs the same trees with no warning writer, and the os.Root-confined read
// withholds outside bytes whatever the classifier decides, so a classifier that
// calls every link inside (or compares by string prefix) leaves those archives
// unchanged and differs only in the diagnostic: these cases are the ones that
// go red for it, one warning per escaping entry and none for ordinary files.
func TestStageFilesContainmentDiagnosticsByCase(t *testing.T) {
	for _, tc := range []struct {
		name    string
		links   map[string]string
		entries []string
	}{
		{
			name:    "T5_escaping_chain",
			links:   map[string]string{"a": "b", "b": "@OUTSIDE@/secret.txt"},
			entries: []string{"a", "b"},
		},
		{
			name: "T6_repository_shaped_escape",
			links: map[string]string{
				".git/info/escape":          "../../../repo-secret/secret.txt",
				"src/vendor/docs/readme.md": "../../../../repo-secret/secret.txt",
			},
			entries: []string{".git/info/escape", "src/vendor/docs/readme.md"},
		},
		{
			name:    "T8_outside_directory_link",
			links:   map[string]string{"escape": "@OUTSIDE@"},
			entries: []string{"escape"},
		},
		{
			name:    "T12_shared_prefix_sibling",
			links:   map[string]string{"escape": "@OUTSIDE@/secret.txt"},
			entries: []string{"escape"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, outside := containmentTree(t)
			for name, target := range tc.links {
				target = strings.ReplaceAll(target, "@OUTSIDE@", filepath.ToSlash(outside))
				containmentLink(t, filepath.FromSlash(target), filepath.Join(root, filepath.FromSlash(name)))
			}
			var warnings bytes.Buffer
			ops := newContainmentStageOps()
			if _, err := stageFiles(context.Background(), ops, "gc-containment", runtime.Config{WorkDir: root}, "", &warnings); err != nil {
				t.Fatal(err)
			}
			assertNoOutsideStaged(t, ops)
			if ops.files["/workspace/keep.txt"] != "retained" {
				t.Error("ordinary workdir file was not staged")
			}
			assertContainmentWarnings(t, warnings.String(), root, outside, tc.entries)
		})
	}
}

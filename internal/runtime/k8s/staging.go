package k8s

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/pathutil"
	"github.com/gastownhall/gascity/internal/runtime"
)

// stageFiles copies overlay, copy_files, and rig workdir into the pod via the
// init container, then signals it to exit. Copies extract in place, so a
// failed copy is returned before that signal: the pod may hold a partial tree,
// and the caller deletes it. The result is true only when a real non-city
// workdir directory completed its dedicated streamed copy. A workdir or
// copy_files source that cannot be stat'ed is skipped silently, whatever the
// error (absent, permission denied, symlink loop), and so is a workdir that is
// not a directory. An overlay dir is skipped only when absent; any other stat
// error, or a non-directory, fails staging.
func stageFiles(ctx context.Context, ops k8sOps, podName string, cfg runtime.Config, ctrlCity string, warn io.Writer) (bool, error) {
	// Wait for init container to be running (up to 60s).
	if err := waitForInitContainer(ctx, ops, podName, 60*time.Second); err != nil {
		return false, err
	}

	// Wait for exec endpoint to be ready. The kubelet reports Running
	// before the CRI exec handler is set up, so we poll a trivial command.
	if err := waitForExecReady(ctx, ops, podName, 120*time.Second); err != nil {
		return false, err
	}

	// Copy the workdir to the same normalized pod path used by the pod spec
	// and agent command.
	workDirCity := strings.TrimSpace(ctrlCity)
	if workDirCity == "" {
		workDirCity = controllerCityPath(cfg.Env)
	}
	podWorkDir := projectedPodWorkDirForCity(workDirCity, cfg.WorkDir)
	workDirStaged := false
	workDirIsCityRoot := ctrlCity != "" && filepath.Clean(cfg.WorkDir) == filepath.Clean(ctrlCity)
	if cfg.WorkDir != "" && !workDirIsCityRoot {
		copied, err := copyDirToPodInternal(ctx, ops, podName, "stage", cfg.WorkDir, podWorkDir, "", warn)
		if err != nil {
			return false, fmt.Errorf("staging workdir %s to %s: %w", cfg.WorkDir, podWorkDir, err)
		}
		workDirStaged = copied
	}

	if err := stageScopedStoreFiles(ctx, ops, podName, cfg, ctrlCity, podWorkDir, warn); err != nil {
		return false, err
	}

	if err := stageProviderOverlaysToPod(ctx, ops, podName, cfg, podWorkDir, warn); err != nil {
		return false, err
	}

	// Copy each copy_files entry.
	for _, entry := range cfg.CopyFiles {
		dst := "/workspace"
		if entry.RelDst != "" {
			dst = "/workspace/" + entry.RelDst
		}
		if err := copyToPod(ctx, ops, podName, "stage", entry.Src, dst, warn); err != nil {
			return false, fmt.Errorf("staging copy_file %s → %s: %w", entry.Src, dst, err)
		}
	}

	// Mirror .gc/ into city volume when GC_CITY differs from work_dir.
	if ctrlCity != "" && ctrlCity != cfg.WorkDir {
		_, _ = ops.execInPod(ctx, podName, "stage",
			[]string{"sh", "-c", "cp -a /workspace/.gc /city-stage/.gc 2>/dev/null || true"}, nil)
	}

	// Signal init container to exit.
	_, err := ops.execInPod(ctx, podName, "stage",
		[]string{"touch", "/workspace/.gc-ready"}, nil)
	if err != nil {
		return false, err
	}
	return workDirStaged, nil
}

// relativeCityWorkDir returns the normalized city-relative path only when
// workDir is a strict descendant of ctrlCity. Cleaning before filepath.Rel
// avoids treating shared-prefix siblings as nested city paths.
func relativeCityWorkDir(ctrlCity, workDir string) (string, bool) {
	if ctrlCity == "" || workDir == "" {
		return "", false
	}
	rel, err := filepath.Rel(filepath.Clean(ctrlCity), filepath.Clean(workDir))
	if err != nil || rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

// cityTemplateSkipRel authorizes omission only after the dedicated workdir
// copy completed. The city template must retain the path for skipped sources.
func cityTemplateSkipRel(workDirStaged bool, ctrlCity, workDir string) string {
	if !workDirStaged {
		return ""
	}
	rel, ok := relativeCityWorkDir(ctrlCity, workDir)
	if !ok {
		return ""
	}
	return rel
}

func stageProviderOverlaysToPod(ctx context.Context, ops k8sOps, podName string, cfg runtime.Config, podWorkDir string, warn io.Writer) error {
	if len(cfg.PackOverlayDirs) == 0 && cfg.OverlayDir == "" {
		return nil
	}
	if podWorkDir == "" {
		podWorkDir = "/workspace"
	}

	stageDir, err := os.MkdirTemp("", "gc-k8s-overlays-")
	if err != nil {
		return fmt.Errorf("preparing provider overlays: %w", err)
	}
	defer os.RemoveAll(stageDir) //nolint:errcheck

	seedExistingInstructions(cfg.WorkDir, stageDir, warn)
	providers := runtime.EffectiveOverlayProviderNames(cfg)
	for _, od := range cfg.PackOverlayDirs {
		if err := stageProviderOverlay(od, stageDir, providers, "pack overlay", warn); err != nil {
			return err
		}
	}
	if cfg.OverlayDir != "" {
		if err := stageProviderOverlay(cfg.OverlayDir, stageDir, providers, "overlay", warn); err != nil {
			return err
		}
	}
	if err := copyDirToPod(ctx, ops, podName, "stage", stageDir, podWorkDir, warn); err != nil {
		return fmt.Errorf("staging provider overlays: %w", err)
	}
	return nil
}

// seedExistingInstructions copies workDir's AGENTS.md into stageDir so a provider
// overlay does not replace it. The file is classified against the canonical
// workDir like a walk entry: a link whose final target is outside is skipped
// with a warning, and an inside target is copied by its resolved in-root path.
func seedExistingInstructions(workDir, stageDir string, warn io.Writer) {
	if workDir == "" {
		return
	}
	if warn == nil {
		warn = io.Discard
	}
	src := filepath.Join(workDir, "AGENTS.md")
	if _, err := os.Stat(src); os.IsNotExist(err) {
		return
	} else if err != nil {
		fmt.Fprintf(warn, "gc: warning: checking existing AGENTS.md: %v\n", err) //nolint:errcheck
		return
	}
	// canonical-path-exception: resolves the configured root once to the
	// concrete directory the instruction file is classified against.
	canon, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		fmt.Fprintf(warn, "gc: warning: checking existing AGENTS.md: %v\n", err) //nolint:errcheck
		return
	}
	rel, class := classifyUnderRoot(canon, filepath.Join(canon, "AGENTS.md"))
	switch class {
	case linkEscapes:
		warnEscapingLink(warn, workDir, "AGENTS.md")
		return
	case linkUnresolvable:
		fmt.Fprintf(warn, "gc: warning: checking existing AGENTS.md: cannot resolve %q\n", "AGENTS.md") //nolint:errcheck
		return
	}
	if err := runtime.StagePath(filepath.Join(canon, rel), filepath.Join(stageDir, "AGENTS.md")); err != nil {
		fmt.Fprintf(warn, "gc: warning: preserving existing AGENTS.md: %v\n", err) //nolint:errcheck
	}
}

func stageProviderOverlay(srcDir, dstDir string, providers []string, label string, warn io.Writer) error {
	var warnings bytes.Buffer
	if err := runtime.StageProviderOverlayDir(srcDir, dstDir, providers, &warnings); err != nil {
		return fmt.Errorf("staging %s %s: %w", label, srcDir, err)
	}
	if warnings.Len() > 0 {
		fmt.Fprintf(warn, "gc: warning: staging %s %s: %s\n", label, srcDir, strings.TrimSpace(warnings.String())) //nolint:errcheck
	}
	return nil
}

// waitForInitContainer waits for the init container to be running.
func waitForInitContainer(ctx context.Context, ops k8sOps, podName string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		pod, err := ops.getPod(ctx, podName)
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		if len(pod.Status.InitContainerStatuses) > 0 {
			state := pod.Status.InitContainerStatuses[0].State
			if state.Running != nil {
				return nil
			}
			if state.Terminated != nil {
				// Already finished (shouldn't happen since it waits for sentinel).
				return nil
			}
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("init container not running in pod %s after %s", podName, timeout)
}

// waitForExecReady polls exec with a trivial command until it succeeds.
// The kubelet reports a container as Running before the CRI exec handler
// (SPDY) is fully set up, causing "container not found" errors if we
// exec too early. This is especially common on K3s with containerd.
func waitForExecReady(ctx context.Context, ops k8sOps, podName string, timeout time.Duration) error {
	const container = "stage"

	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		_, err := ops.execInPod(ctx, podName, container, []string{"true"}, nil)
		if err == nil {
			return nil
		}
		lastErr = err
		if err := ctx.Err(); err != nil {
			return err
		}

		delay := 500 * time.Millisecond
		if remaining := time.Until(deadline); remaining < delay {
			delay = remaining
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
	if lastErr != nil {
		return fmt.Errorf("exec not ready in %s/%s after %s: %w", podName, container, timeout, lastErr)
	}
	return fmt.Errorf("exec not ready in %s/%s after %s", podName, container, timeout)
}

// copyDirToPod copies a local directory into the pod via tar-based exec.
func copyDirToPod(ctx context.Context, ops k8sOps, podName, container, srcDir, dstDir string, warn io.Writer) error {
	_, err := copyDirToPodInternal(ctx, ops, podName, container, srcDir, dstDir, "", warn)
	return err
}

// copyDirToPodSkipping copies a local directory into the pod while omitting the
// exact normalized relative subtree skipRel from the streamed archive.
func copyDirToPodSkipping(ctx context.Context, ops k8sOps, podName, container, srcDir, dstDir, skipRel string, warn io.Writer) error {
	_, err := copyDirToPodInternal(ctx, ops, podName, container, srcDir, dstDir, skipRel, warn)
	return err
}

// copyDirToPodInternal reports copied=true only when srcDir was a directory
// and the streamed copy was acknowledged by the pod. warn receives one line per
// link the walk skipped (see walkTarSkipping); nil discards them.
func copyDirToPodInternal(ctx context.Context, ops k8sOps, podName, container, srcDir, dstDir, skipRel string, warn io.Writer) (bool, error) {
	normalizedSkipRel, err := validateSkipRel(skipRel)
	if err != nil {
		return false, err
	}
	info, err := os.Stat(srcDir)
	if err != nil || !info.IsDir() {
		return false, nil // skip silently if not a directory
	}

	// Create destination directory in the pod.
	_, _ = ops.execInPod(ctx, podName, container,
		[]string{"mkdir", "-p", dstDir}, nil)

	// Stream the tar archive of the source directory straight into the pod's
	// tar extractor so the archive is never held in memory.
	err = streamArchive(
		func(w io.Writer, entriesComplete func()) error {
			if err := tarDirSkippingWithWalkComplete(srcDir, normalizedSkipRel, w, entriesComplete, warn); err != nil {
				return fmt.Errorf("creating tar of %s: %w", srcDir, err)
			}
			return nil
		},
		func(r io.Reader) error {
			output, execErr := ops.execInPod(ctx, podName, container, tarExtractCommand(dstDir), r)
			if execErr != nil {
				return execErr
			}
			if strings.TrimSpace(output) != archiveExtractAck {
				return errors.New("pod tar extraction did not acknowledge completion")
			}
			return nil
		})
	if err != nil {
		return false, fmt.Errorf("copying directory %s to pod %s:%s: %w", srcDir, podName, dstDir, err)
	}
	return true, nil
}

func validateSkipRel(skipRel string) (string, error) {
	if skipRel == "" {
		return "", nil
	}
	cleaned := filepath.Clean(skipRel)
	if filepath.IsAbs(skipRel) || filepath.VolumeName(skipRel) != "" || cleaned != skipRel || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid relative subtree %q", skipRel)
	}
	return cleaned, nil
}

var (
	// errArchiveConsumerDone is delivered to the producer once the consumer
	// returns, so a producer still writing unblocks and stops.
	errArchiveConsumerDone = errors.New("archive consumer finished")
	errArchiveIncomplete   = errors.New("tar archive upload incomplete")
)

const archiveExtractAck = "gc-stage-ok"

func tarExtractCommand(dstDir string) []string {
	return []string{"sh", "-c", `tar xf - -C "$1" && printf '%s\n' "$2"`, "sh", dstDir, archiveExtractAck}
}

// streamArchive pipes what produce writes into consume without buffering the
// whole archive. Memory stays bounded because the pipe is unbuffered: produce
// blocks until consume reads. Once consume returns, it closes the pipe and
// waits for the producer. The pod transport itself may still block before
// consume returns if the remote side stops reading.
//
// A producer failure is returned in preference to the consumer's error, which
// may be caused by the truncated stream. If the consumer returns success before
// the producer finishes the entries, the upload is incomplete. A tar extractor
// may stop reading after the first zero trailer block, so completing the walk
// (rather than writing every trailer byte) is the success boundary.
func streamArchive(produce func(io.Writer, func()) error, consume func(io.Reader) error) error {
	pr, pw := io.Pipe()
	type producerResult struct {
		err             error
		entriesComplete bool
	}
	produced := make(chan producerResult, 1)
	go func() {
		entriesComplete := false
		err := produce(pw, func() { entriesComplete = true })
		_ = pw.CloseWithError(err) // nil closes with io.EOF
		produced <- producerResult{err: err, entriesComplete: entriesComplete}
	}()

	defer pr.CloseWithError(errArchiveConsumerDone) // also release the producer if consume panics
	consumeErr := consume(pr)
	_ = pr.CloseWithError(errArchiveConsumerDone)
	result := <-produced

	if result.err != nil && !errors.Is(result.err, errArchiveConsumerDone) {
		return result.err
	}
	if consumeErr != nil {
		return consumeErr
	}
	if !result.entriesComplete {
		return errArchiveIncomplete
	}
	return nil
}

// stageScopedStoreFiles copies a hosted store's identity files into the pod when
// they would not otherwise arrive. A session's work directory can sit outside its
// store root, such as a managed worktree, and gc init never copies nested .beads
// state, yet startup verifies these files at the store root.
func stageScopedStoreFiles(ctx context.Context, ops k8sOps, podName string, cfg runtime.Config, ctrlCity, podWorkDir string, warn io.Writer) error {
	storeRoot := strings.TrimSpace(cfg.Env["GC_STORE_ROOT"])
	if storeRoot == "" || strings.TrimSpace(cfg.Env["GC_BEADS_PROJECT_ID"]) == "" {
		return nil
	}
	storeRoot = filepath.Clean(storeRoot)
	if storeRoot == filepath.Clean(ctrlCity) || storeRoot == filepath.Clean(cfg.WorkDir) {
		return nil
	}
	podStoreRoot := projectedPodStoreRoot(cfg, podWorkDir)
	for _, rel := range []string{
		filepath.Join(".beads", "metadata.json"),
		contract.ProjectIdentityPath(""),
		filepath.Join(".beads", "config.yaml"),
	} {
		if err := copyToPod(ctx, ops, podName, "stage", filepath.Join(storeRoot, rel), filepath.Join(podStoreRoot, rel), warn); err != nil {
			return fmt.Errorf("staging store file %s: %w", rel, err)
		}
	}
	return nil
}

// copyToPod copies a single file or directory to the pod. A directory is walked
// confined to its root. A single file is followed because the operator named
// that exact file.
func copyToPod(ctx context.Context, ops k8sOps, podName, container, src, dst string, warn io.Writer) error {
	info, err := os.Stat(src)
	if err != nil {
		return nil // skip silently if source doesn't exist
	}

	if info.IsDir() {
		return copyDirToPod(ctx, ops, podName, container, src, dst, warn)
	}

	// Single file: create parent dir, write via tar.
	parentDir := filepath.Dir(dst)
	_, _ = ops.execInPod(ctx, podName, container,
		[]string{"mkdir", "-p", parentDir}, nil)

	var buf bytes.Buffer
	if err := tarFile(src, info, filepath.Base(dst), &buf); err != nil {
		return fmt.Errorf("creating tar of %s: %w", src, err)
	}
	_, err = ops.execInPod(ctx, podName, container,
		[]string{"tar", "xf", "-", "-C", parentDir}, &buf)
	return err
}

// tarDir creates a tar archive of a directory's contents. Links that leave the
// directory are skipped without a diagnostic; stageFiles callers get one through
// copyDirToPod.
//
// The end-of-archive trailer is written only on success. Some tar extractors
// also accept a stream with no trailer, so callers must check the producer error.
func tarDir(dir string, w io.Writer) error {
	return tarDirWithWalkComplete(dir, w, nil)
}

func tarDirWithWalkComplete(dir string, w io.Writer, onComplete func()) error {
	return tarDirSkippingWithWalkComplete(dir, "", w, onComplete, nil)
}

func tarDirSkippingWithWalkComplete(dir, skipRel string, w io.Writer, onComplete func(), warn io.Writer) error {
	normalizedSkipRel, err := validateSkipRel(skipRel)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(w)
	if err := walkTarSkipping(dir, tw, normalizedSkipRel, warn); err != nil {
		return err
	}
	if onComplete != nil {
		onComplete()
	}
	return tw.Close()
}

// confinedWalk archives one directory tree whose configured root is dir. Only
// content that resolves inside canon, the canonical form of dir, is archived.
type confinedWalk struct {
	dir     string // root as configured; named in diagnostics
	canon   string // canonical form of dir; the containment boundary
	root    *os.Root
	tw      *tar.Writer
	skipRel string
	warn    io.Writer
}

// walkTarSkipping archives dir into tw, omitting the exact relative subtree
// skipRel. The operator naming dir authorizes following it once when it is a
// symlink; a link found beneath it is never authority. A link whose final
// target is inside the canonical root is archived as a regular or directory
// entry carrying the target's content. A link whose final target is outside
// adds no entry and one warning line naming only dir and the relative entry.
// Broken and looping links are skipped silently. File bytes are read through
// an os.Root on the canonical root and each header is written only after its
// file opened, so a tree mutated during the walk fails the walk instead of
// archiving content from outside the root.
func walkTarSkipping(dir string, tw *tar.Writer, skipRel string, warn io.Writer) error {
	// canonical-path-exception: resolves the configured root once to the concrete
	// directory the walk and its os.Root use; containment is judged against it.
	canon, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(canon)
	if err != nil {
		return fmt.Errorf("opening staging root %s: %w", dir, err)
	}
	defer root.Close() //nolint:errcheck // read-only handle; nothing to flush
	if warn == nil {
		warn = io.Discard
	}
	w := &confinedWalk{dir: dir, canon: canon, root: root, tw: tw, skipRel: skipRel, warn: warn}
	return filepath.Walk(canon, w.visit)
}

func (w *confinedWalk) visit(path string, info os.FileInfo, err error) error {
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(w.canon, path)
	if err != nil {
		return err
	}
	if rel == "." {
		return nil
	}
	if w.skipRel != "" && rel == w.skipRel {
		if info.IsDir() {
			return filepath.SkipDir
		}
		return nil
	}

	src := rel
	if info.Mode()&os.ModeSymlink != 0 {
		var ok bool
		if src, info, ok = w.followLink(path, rel); !ok {
			return nil
		}
	}

	// Skip sockets and other special file types unsupported by tar. This stays
	// before the open: opening a FIFO blocks.
	if info.Mode()&(os.ModeSocket|os.ModeNamedPipe|os.ModeDevice) != 0 {
		return nil
	}
	return w.archive(src, rel, info)
}

// followLink resolves the link at path. It returns the root-relative concrete
// path and the target's info only for a link whose final target is inside the
// canonical root; an escaping link is reported and every other link is skipped
// silently.
func (w *confinedWalk) followLink(path, rel string) (string, os.FileInfo, bool) {
	src, class := classifyUnderRoot(w.canon, path)
	switch class {
	case linkEscapes:
		warnEscapingLink(w.warn, w.dir, rel)
		return "", nil, false
	case linkUnresolvable:
		return "", nil, false
	}
	info, err := w.root.Stat(src)
	if err != nil {
		return "", nil, false
	}
	return src, info, true
}

// archive writes the entry for src (a path relative to the canonical root) as
// rel. A file is opened through the Root before its header is written, and the
// header comes from the opened handle.
func (w *confinedWalk) archive(src, rel string, info os.FileInfo) error {
	var f *os.File
	if !info.IsDir() {
		var err error
		if f, err = w.root.Open(src); err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		if info, err = f.Stat(); err != nil {
			return err
		}
	}

	header, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	header.Name = rel
	header.Uid = 0
	header.Gid = 0
	header.Uname = ""
	header.Gname = ""

	if err := w.tw.WriteHeader(header); err != nil {
		return err
	}
	if f == nil {
		return nil
	}
	// Limit copy to declared header size to avoid "write too long" if
	// the file grew between stat and read (e.g., events.jsonl).
	_, err = io.CopyN(w.tw, f, header.Size)
	return err
}

// linkClass is where a path's final target lies relative to a canonical root.
type linkClass int

const (
	linkInside       linkClass = iota // final target is the root or beneath it
	linkEscapes                       // final target is outside the root
	linkUnresolvable                  // broken or looping; no final target
)

// classifyUnderRoot resolves path to its final target and reports whether that
// target lies inside canon, the canonical form of a configured root. For an
// inside target it returns the target's path relative to canon. The caller
// reads it through an os.Root on canon: this classification names the entry, the
// Root confines the read.
func classifyUnderRoot(canon, path string) (string, linkClass) {
	// canonical-path-exception: resolves a link to the concrete path the caller
	// then opens through an os.Root; containment is decided on the resolved
	// strings below, so this call makes no race-safety claim.
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", linkUnresolvable
	}
	rel, err := filepath.Rel(canon, resolved)
	if err != nil || pathutil.IsOutsideDir(rel) {
		return "", linkEscapes
	}
	return rel, linkInside
}

// warnEscapingLink reports one skipped link by the configured root and its
// %q-quoted relative name. It never names the link's target or content.
func warnEscapingLink(warn io.Writer, root, rel string) {
	fmt.Fprintf(warn, "gc: warning: staging %s: skipping %q: link target is outside the staged tree\n", root, rel) //nolint:errcheck
}

// tarFile creates a tar archive containing a single file.
func tarFile(path string, info os.FileInfo, name string, w io.Writer) error {
	tw := tar.NewWriter(w)
	defer func() { _ = tw.Close() }()

	header, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	header.Name = name
	header.Uid = 0
	header.Gid = 0
	header.Uname = ""
	header.Gname = ""

	if err := tw.WriteHeader(header); err != nil {
		return err
	}

	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = io.Copy(tw, f)
	return err
}

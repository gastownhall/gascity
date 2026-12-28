//go:build unix

package sqlite

// These cases require POSIX filenames/modes or stable Unix device/inode identity.
// Windows rejects '?' in filenames, exposes DOS rather than POSIX permissions,
// and its file-identity fallback changes with WAL-index reader-mark timestamps.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/platform/livefile"
	"github.com/gastownhall/gascity/internal/storebinding"
)

func TestInspectGraphEscapesURIAndDoesNotMutateStaticSource(t *testing.T) {
	root := filepath.Join(t.TempDir(), "source ? # % spaces")
	graphDir := filepath.Join(root, "graph")
	writer := openGraphSource(t, graphDir)
	if _, err := writer.Create(beads.Bead{Title: "static graph source"}); err != nil {
		t.Fatalf("creating graph bead: %v", err)
	}
	if err := writer.CloseStore(); err != nil {
		t.Fatalf("closing graph writer: %v", err)
	}

	if err := os.Chmod(graphDir, 0o500); err != nil {
		t.Fatalf("making source directory non-writable: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(graphDir, 0o700) })
	before := snapshotGraphSource(t, graphDir)

	inspection, err := InspectGraph(context.Background(), storebinding.BindingSpec{
		Name:     storebinding.BindingName("infra"),
		Provider: ProviderID,
		Path:     root,
	})
	if err != nil {
		t.Fatalf("InspectGraph: %v", err)
	}
	if !inspection.Complete() {
		t.Fatal("InspectGraph returned incomplete for a static source")
	}
	if inspection.Descriptor == nil || len(inspection.Descriptor.Components) != 1 {
		t.Fatalf("InspectGraph descriptor = %#v, want one graph component", inspection.Descriptor)
	}

	after := snapshotGraphSource(t, graphDir)
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("InspectGraph mutated the source:\n--- before ---\n%#v\n--- after ---\n%#v", before, after)
	}
}

func TestGraphSourceFenceComparisonAllowsOnlyWALIndexReaderMarkChurn(t *testing.T) {
	root := t.TempDir()
	graphDir := filepath.Join(root, graphDirectoryName)
	if err := os.MkdirAll(graphDir, 0o700); err != nil {
		t.Fatalf("creating Graph source directory: %v", err)
	}
	databasePath := filepath.Join(graphDir, graphFilename)
	if err := os.WriteFile(databasePath, sqliteRollbackHeaderForTest(), 0o600); err != nil {
		t.Fatalf("writing Graph database: %v", err)
	}
	if err := os.WriteFile(databasePath+"-wal", []byte("authoritative WAL"), 0o600); err != nil {
		t.Fatalf("writing Graph WAL: %v", err)
	}
	shmPath := databasePath + "-shm"
	if err := os.WriteFile(shmPath, sqliteSHMHeaderForTest(), 0o600); err != nil {
		t.Fatalf("writing Graph WAL index: %v", err)
	}
	before, err := captureGraphSource(databasePath)
	if err != nil {
		t.Fatalf("capturing Graph source before read mark: %v", err)
	}
	shm, err := os.OpenFile(shmPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("opening Graph WAL index: %v", err)
	}
	defer shm.Close() //nolint:errcheck
	if _, err := shm.WriteAt([]byte{1}, 100); err != nil {
		t.Fatalf("changing Graph WAL-index reader mark: %v", err)
	}
	// The reader-mark region is deliberately excluded from the WAL-index hash,
	// so the STRICT comparison's sensitivity to this write rests on ModTime
	// alone. Move the mtime explicitly so the assertion does not depend on the
	// filesystem's timestamp granularity (coarse on CI runners).
	markTime := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(shmPath, markTime, markTime); err != nil {
		t.Fatalf("bumping Graph WAL-index mtime: %v", err)
	}
	after, err := captureGraphSource(databasePath)
	if err != nil {
		t.Fatalf("capturing Graph source after read mark: %v", err)
	}
	if before.equal(after) {
		t.Fatal("strict Graph source comparison ignored WAL-index churn")
	}
	if !before.equalForFence(after) {
		t.Fatal("fenced Graph source comparison rejected WAL-index reader-mark churn")
	}
	if _, err := shm.WriteAt([]byte{1}, 120); err != nil {
		t.Fatalf("changing stable Graph WAL-index payload: %v", err)
	}
	stableChanged, err := captureGraphSource(databasePath)
	if err != nil {
		t.Fatalf("capturing Graph source after stable WAL-index change: %v", err)
	}
	if after.equalForFence(stableChanged) {
		t.Fatal("fenced Graph source comparison ignored stable WAL-index payload change")
	}
}

func TestLegacyCombinedFenceComparisonAllowsOnlyWALIndexReaderMarkChurn(t *testing.T) {
	city := t.TempDir()
	sourceDir, err := LegacyCombinedSourceDir(city)
	if err != nil {
		t.Fatalf("LegacyCombinedSourceDir: %v", err)
	}
	if err := os.MkdirAll(sourceDir, 0o700); err != nil {
		t.Fatalf("creating legacy source directory: %v", err)
	}
	databasePath := filepath.Join(sourceDir, legacyCombinedDatabaseFilename)
	if err := os.WriteFile(databasePath, sqliteHeaderForTest(2, 2), 0o600); err != nil {
		t.Fatalf("writing legacy database: %v", err)
	}
	if err := os.WriteFile(databasePath+"-wal", []byte("authoritative WAL"), 0o600); err != nil {
		t.Fatalf("writing legacy WAL: %v", err)
	}
	shmPath := databasePath + "-shm"
	if err := os.WriteFile(shmPath, sqliteSHMHeaderForTest(), 0o600); err != nil {
		t.Fatalf("writing legacy WAL index: %v", err)
	}
	before, err := captureLegacyCombinedSource(sourceDir)
	if err != nil {
		t.Fatalf("capturing legacy source before reader-mark change: %v", err)
	}
	shm, err := os.OpenFile(shmPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("opening legacy WAL index: %v", err)
	}
	defer shm.Close() //nolint:errcheck
	if _, err := shm.WriteAt([]byte{1}, 100); err != nil {
		t.Fatalf("changing legacy WAL-index reader mark: %v", err)
	}
	// The reader-mark region is deliberately excluded from the WAL-index hash,
	// so the STRICT comparison's sensitivity to this write rests on ModTime
	// alone. A same-tick write is invisible on filesystems with coarse
	// timestamp granularity (CI runners), which is a property of the kernel,
	// not of the comparator. Move the mtime explicitly so the test asserts the
	// comparator's field sensitivity deterministically everywhere.
	markTime := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(shmPath, markTime, markTime); err != nil {
		t.Fatalf("bumping legacy WAL-index mtime: %v", err)
	}
	afterReadMark, err := captureLegacyCombinedSource(sourceDir)
	if err != nil {
		t.Fatalf("capturing legacy source after reader-mark change: %v", err)
	}
	if before.equal(afterReadMark) {
		t.Fatal("strict legacy source comparison ignored WAL-index churn")
	}
	if !before.equalForFence(afterReadMark) {
		t.Fatal("fenced legacy source comparison rejected WAL-index reader-mark churn")
	}
	if _, err := shm.WriteAt([]byte{1}, 120); err != nil {
		t.Fatalf("changing stable legacy WAL-index payload: %v", err)
	}
	afterStableChange, err := captureLegacyCombinedSource(sourceDir)
	if err != nil {
		t.Fatalf("capturing legacy source after stable WAL-index change: %v", err)
	}
	if afterReadMark.equalForFence(afterStableChange) {
		t.Fatal("fenced legacy source comparison ignored stable WAL-index payload change")
	}
}

func TestCopyGraphSnapshotMakesReadOnlySourceComponentsOwnerWritable(t *testing.T) {
	for _, sourceMode := range []os.FileMode{0o400, 0o444} {
		t.Run(sourceMode.String(), func(t *testing.T) {
			sourceDir := filepath.Join(t.TempDir(), graphDirectoryName)
			if err := os.MkdirAll(sourceDir, 0o700); err != nil {
				t.Fatalf("creating source directory: %v", err)
			}
			databasePath := filepath.Join(sourceDir, graphFilename)
			if err := os.WriteFile(databasePath, sqliteHeaderForTest(1, 1), 0o600); err != nil {
				t.Fatalf("writing source database: %v", err)
			}
			if err := os.Chmod(databasePath, sourceMode); err != nil {
				t.Fatalf("making source database read-only: %v", err)
			}
			if err := os.Chmod(sourceDir, 0o500); err != nil {
				t.Fatalf("making source directory non-writable: %v", err)
			}
			t.Cleanup(func() { _ = os.Chmod(sourceDir, 0o700) })

			state, err := captureGraphSource(databasePath)
			if err != nil {
				t.Fatalf("capturing read-only source: %v", err)
			}
			pinned := openSQLiteSnapshotFilesForTest(t, sourceDir, graphFilename)
			destinationDir := filepath.Join(t.TempDir(), graphDirectoryName)
			if err := copyGraphSnapshot(context.Background(), sourceDir, destinationDir, state, pinned); err != nil {
				t.Fatalf("copying read-only source snapshot: %v", err)
			}
			info, err := os.Stat(filepath.Join(destinationDir, graphFilename))
			if err != nil {
				t.Fatalf("stating private snapshot database: %v", err)
			}
			if got := info.Mode().Perm(); got != 0o600 {
				t.Fatalf("private snapshot mode = %04o, want 0600", got)
			}
			if private, err := os.OpenFile(filepath.Join(destinationDir, graphFilename), os.O_RDWR, 0); err != nil {
				t.Fatalf("opening private snapshot read-write: %v", err)
			} else if err := private.Close(); err != nil {
				t.Fatalf("closing private snapshot: %v", err)
			}
		})
	}
}

func TestCaptureSQLiteSequenceFloorCensusUsesPinnedDescriptorForValueAndHash(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, graphSequenceFloorFilename)
	const censused = "7\n"
	if err := os.WriteFile(path, []byte(censused), 0o600); err != nil {
		t.Fatalf("writing censused floor: %v", err)
	}
	file, err := livefile.Open(path)
	if err != nil {
		t.Fatalf("opening censused floor: %v", err)
	}
	t.Cleanup(func() { _ = file.Close() })

	replacement := filepath.Join(directory, "replacement")
	if err := os.WriteFile(replacement, []byte("8\n"), 0o600); err != nil {
		t.Fatalf("writing replacement floor: %v", err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatalf("replacing floor path: %v", err)
	}

	state, hash, err := captureSQLiteSequenceFloorCensusFromFile(context.Background(), file)
	if err != nil {
		t.Fatalf("capturing pinned sequence floor census: %v", err)
	}
	if !state.present || state.value != 7 {
		t.Fatalf("pinned sequence floor state = %#v, want present value 7", state)
	}
	wantHash := sha256.Sum256([]byte(censused))
	if hash != hex.EncodeToString(wantHash[:]) {
		t.Fatalf("pinned sequence floor hash = %q, want %x", hash, wantHash)
	}
}

package beads

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/execenv"
	beadslib "github.com/steveyegge/beads"
	"github.com/steveyegge/beads/issueops"
)

// projectionWindowProbeTimeout bounds how long a probe waits for the process
// environment projection window. The window is not reentrant, so a probe made
// from inside an open that holds it waits the whole timeout and fails.
const projectionWindowProbeTimeout = 2 * time.Second

// projectionWindowFree reports whether the process environment projection
// window can be entered now, entering and leaving it at once when it can.
func projectionWindowFree(timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	exit, err := execenv.EnterProjectionWindow(ctx)
	if err != nil {
		return false
	}
	exit()
	return true
}

// windowProbingStorage is a native storage whose issue-prefix read records
// whether the projection window was free while it ran.
type windowProbingStorage struct {
	*nativeDoltMemStorage
	prefixReadWindowFree *bool
}

func (s windowProbingStorage) WorkspaceConfig() (issueops.WorkspaceConfig, error) {
	return windowProbingWorkspaceConfig{storage: s}, nil
}

type windowProbingWorkspaceConfig struct {
	issueops.WorkspaceConfig
	storage windowProbingStorage
}

func (c windowProbingWorkspaceConfig) GetSetting(context.Context, issueops.GetSettingRequest) (issueops.SettingResult, error) {
	*c.storage.prefixReadWindowFree = projectionWindowFree(projectionWindowProbeTimeout)
	return issueops.SettingResult{Value: "hq"}, nil
}

// A library-extension (http) open is network I/O from the handshake through
// the issue-prefix read, and the projection window is one process-wide slot.
// The open must leave the window free, or one slow server would stall every
// other native open in the process, local Dolt scopes included.
func TestOpenNativeStorageLibraryExtensionLeavesTheProjectionWindowFree(t *testing.T) {
	scope := libraryBackendScopeFixture(t)
	t.Setenv("BEADS_CREDENTIALS_FILE", "/ambient/beads/credentials")

	var (
		openWindowFree       bool
		openSawCredentials   string
		prefixReadWindowFree bool
	)
	oldOpen := nativeDoltOpenBestAvailable
	t.Cleanup(func() { nativeDoltOpenBestAvailable = oldOpen })
	nativeDoltOpenBestAvailable = func(context.Context, string) (beadslib.Storage, error) {
		openWindowFree = projectionWindowFree(projectionWindowProbeTimeout)
		openSawCredentials = os.Getenv("BEADS_CREDENTIALS_FILE")
		return windowProbingStorage{nativeDoltMemStorage: newNativeDoltMemStorage(), prefixReadWindowFree: &prefixReadWindowFree}, nil
	}

	storage, prefix, err := openNativeStorage(context.Background(), scope, map[string]string{
		"BEADS_CREDENTIALS_FILE": "/projected/beads/credentials",
	}, true)
	if err != nil {
		t.Fatalf("openNativeStorage() error = %v", err)
	}
	t.Cleanup(func() { _ = storage.Close() })
	if !openWindowFree {
		t.Error("the library open of an http scope ran inside the process environment projection window")
	}
	if !prefixReadWindowFree {
		t.Error("the issue-prefix read of an http scope ran inside the process environment projection window")
	}
	if prefix != "hq" {
		t.Errorf("prefix = %q, want %q", prefix, "hq")
	}
	// The open reads the ambient credential ladder, as every request the store
	// makes afterwards does; the scope env's projection does not apply to it.
	if want := "/ambient/beads/credentials"; openSawCredentials != want {
		t.Errorf("open saw BEADS_CREDENTIALS_FILE = %q, want the ambient %q", openSawCredentials, want)
	}
	if got := os.Getenv("BEADS_CREDENTIALS_FILE"); got != "/ambient/beads/credentials" {
		t.Errorf("BEADS_CREDENTIALS_FILE after the open = %q, want it untouched", got)
	}
}

// A failed library-extension open is returned as it is, without holding the
// window either.
func TestOpenNativeStorageLibraryExtensionFailureLeavesTheProjectionWindowFree(t *testing.T) {
	scope := libraryBackendScopeFixture(t)
	refused := errors.New("server refused the bearer")

	var openWindowFree bool
	oldOpen := nativeDoltOpenBestAvailable
	t.Cleanup(func() { nativeDoltOpenBestAvailable = oldOpen })
	nativeDoltOpenBestAvailable = func(context.Context, string) (beadslib.Storage, error) {
		openWindowFree = projectionWindowFree(projectionWindowProbeTimeout)
		return nil, refused
	}

	if _, _, err := openNativeStorage(context.Background(), scope, nil, true); !errors.Is(err, refused) {
		t.Fatalf("openNativeStorage() error = %v, want %v", err, refused)
	}
	if !openWindowFree {
		t.Error("a failing library open of an http scope ran inside the process environment projection window")
	}
}

// A Dolt scope keeps the windowed open: its open reads the projected Dolt
// connection environment, which only the window makes safe.
func TestOpenNativeStorageDoltScopeStillOpensInsideTheProjectionWindow(t *testing.T) {
	scope := t.TempDir()
	beadsDir := filepath.Join(scope, ".beads")
	if err := os.MkdirAll(beadsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beadsDir, "metadata.json"), []byte(`{"database":"dolt","backend":"dolt","dolt_mode":"server"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var openWindowFree bool
	oldOpen := nativeDoltOpenBestAvailable
	t.Cleanup(func() { nativeDoltOpenBestAvailable = oldOpen })
	nativeDoltOpenBestAvailable = func(context.Context, string) (beadslib.Storage, error) {
		// Short: inside the window this probe waits on itself for the whole
		// timeout.
		openWindowFree = projectionWindowFree(200 * time.Millisecond)
		return newNativeDoltMemStorage(), nil
	}

	storage, _, err := openNativeStorage(context.Background(), scope, map[string]string{}, false)
	if err != nil {
		t.Fatalf("openNativeStorage() error = %v", err)
	}
	t.Cleanup(func() { _ = storage.Close() })
	if openWindowFree {
		t.Error("a Dolt scope opened outside the process environment projection window")
	}
}

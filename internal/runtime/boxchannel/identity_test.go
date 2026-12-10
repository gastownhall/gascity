package boxchannel

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestMasterKeyCreatedPrivatelyAndReused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "channel")
	path := filepath.Join(dir, "master.key")
	first, err := loadOrCreateMasterKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 32 || bytes.Equal(first, make([]byte, 32)) {
		t.Fatalf("new master key length = %d, want 32 random bytes", len(first))
	}
	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(onDisk, first) {
		t.Fatal("published master key differs from returned key")
	}
	second, err := loadOrCreateMasterKey(path)
	if err != nil || !bytes.Equal(second, first) {
		t.Fatalf("restart did not reuse master key: err=%v", err)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != want {
				t.Errorf("%s mode = %o, want %o", filepath.Base(path), info.Mode().Perm(), want)
			}
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "master.key" {
		t.Fatalf("identity creation leaked temporary/state files: %v", entries)
	}
}

func TestMalformedMasterKeyIsNeverReplaced(t *testing.T) {
	for _, size := range []int{0, 1, 31, 33, 64} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "master.key")
			canary := bytes.Repeat([]byte{'k'}, size)
			if err := os.WriteFile(path, canary, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadOrCreateMasterKey(path); err == nil {
				t.Errorf("accepted existing %d-byte master key", size)
			} else if len(canary) >= 16 && strings.Contains(err.Error(), string(canary)) {
				t.Error("identity error exposed secret bytes")
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, canary) {
				t.Fatalf("malformed identity was overwritten: err=%v", err)
			}
		})
	}
}

func TestMountedMasterKeyNeedsNoRewrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.key")
	canary := []byte("0123456789abcdef0123456789abcdef")
	if err := os.WriteFile(path, canary, 0o400); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := loadOrCreateMasterKey(path)
	if err != nil || !bytes.Equal(got, canary) {
		t.Fatalf("read mounted identity: length=%d err=%v", len(got), err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || before.Mode() != after.Mode() {
		t.Fatal("loading a pre-provisioned key rewrote it")
	}
}

func TestMasterKeyIOFailureIsContextualAndSecretFree(t *testing.T) {
	path := filepath.Join(t.TempDir(), "directory-instead-of-key")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrCreateMasterKey(path); err == nil || !strings.Contains(err.Error(), "key") {
		t.Fatalf("invalid key path: err=%v, want contextual failure", err)
	}
}

func TestBootIdentityIsFresh128BitProcessIdentity(t *testing.T) {
	first, err := randomBootID(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := hex.DecodeString(first)
	if err != nil || len(decoded) != 16 || strings.ToLower(first) != first {
		t.Fatalf("boot identity is not 128 random bits in canonical fixture text: bytes=%d err=%v", len(decoded), err)
	}
	second, err := randomBootID(rand.Reader)
	if err != nil || first == second {
		t.Fatalf("process restart reused boot identity: err=%v", err)
	}
	if value, err := randomBootID(failedEntropyReader{}); err == nil || value != "" {
		t.Fatal("entropy failure fabricated a boot identity")
	}
}

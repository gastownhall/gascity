package boxchannel

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func identityPin(t *testing.T, certificate tls.Certificate) []byte {
	t.Helper()
	if len(certificate.Certificate) == 0 || certificate.PrivateKey == nil {
		t.Fatal("TLS identity has no certificate/private key pair")
	}
	leaf, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	pin := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	return pin[:]
}

func identityFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, entry := range entries {
		if entry.IsDir() {
			t.Fatal("identity directory unexpectedly contains a subdirectory")
		}
		contents, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = string(contents)
	}
	return files
}

func TestPinnedTLSIdentityPersistsPrivatelyAcrossRestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "identity")
	first, err := loadTLSIdentity(dir, "pinned", "", "")
	if err != nil {
		t.Fatal(err)
	}
	pin := identityPin(t, first)
	files := identityFiles(t, dir)
	if len(files) == 0 {
		t.Fatal("pinned TLS identity was not persisted")
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{dir: 0o700} {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != want {
				t.Fatalf("identity directory is not private: err=%v", err)
			}
		}
		for name := range files {
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil || info.Mode().Perm()&0o077 != 0 {
				t.Fatalf("identity file %s permits group/other access: err=%v", name, err)
			}
		}
	}
	second, err := loadTLSIdentity(dir, "pinned", "", "")
	if err != nil || !bytes.Equal(identityPin(t, second), pin) || !reflect.DeepEqual(identityFiles(t, dir), files) {
		t.Fatalf("pinned identity rotated or was rewritten across restart: err=%v", err)
	}
}

func TestCorruptPinnedIdentityIsNotSilentlyRegenerated(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "identity")
	certificate, err := loadTLSIdentity(dir, "pinned", "", "")
	if err != nil {
		t.Fatal(err)
	}
	_ = identityPin(t, certificate)
	files := identityFiles(t, dir)
	if len(files) == 0 {
		t.Fatal("identity was not persisted")
	}
	for name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("corrupt-identity-canary"), 0o600); err != nil {
			t.Fatal(err)
		}
		break
	}
	corrupt := identityFiles(t, dir)
	if _, err := loadTLSIdentity(dir, "pinned", "", ""); err == nil || strings.Contains(err.Error(), "corrupt-identity-canary") {
		t.Fatalf("corrupt identity not rejected privately: %v", err)
	}
	if !reflect.DeepEqual(identityFiles(t, dir), corrupt) {
		t.Fatal("a failed load silently replaced the persisted identity")
	}
}

func TestSystemTLSIdentityUsesSuppliedFilesWithoutReplacingThem(t *testing.T) {
	dir := t.TempDir()
	certificate, _, expectedPin := channelTLSIdentity(t, false)
	certPath, keyPath := filepath.Join(dir, "operator.crt"), filepath.Join(dir, "operator.key")
	key, err := x509.MarshalPKCS8PrivateKey(certificate.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	for path, contents := range map[string][]byte{
		certPath: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]}),
		keyPath:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}),
	} {
		if err := os.WriteFile(path, contents, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := identityFiles(t, dir)
	loaded, err := loadTLSIdentity(filepath.Join(dir, "unused-pinned-directory"), "system", certPath, keyPath)
	if err != nil || !bytes.Equal(identityPin(t, loaded), expectedPin) {
		t.Fatalf("system identity did not load the supplied pair: err=%v", err)
	}
	if !reflect.DeepEqual(identityFiles(t, dir), before) {
		t.Fatal("system mode wrote or generated identity files")
	}
	for _, paths := range [][2]string{{"", keyPath}, {certPath, ""}, {certPath, filepath.Join(dir, "missing.key")}} {
		if _, err := loadTLSIdentity(dir, "system", paths[0], paths[1]); err == nil {
			t.Errorf("system mode silently accepted missing operator identity file %q", paths)
		}
	}
}

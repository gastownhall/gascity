package boxchannel

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

const (
	tlsModePinned = "pinned"
	tlsModeSystem = "system"

	pinnedCertFile = "identity.crt"
	pinnedKeyFile  = "identity.key"
)

// writeTempPrivate writes data to a synced 0600 temporary file in dir and
// returns its name; the caller publishes or removes it.
func writeTempPrivate(dir string, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("creating %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("creating temporary file in %s: %w", dir, err)
	}
	fail := func(step string, err error) (string, error) {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("%s temporary file in %s: %w", step, dir, err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail("writing", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail("securing", err)
	}
	if err := tmp.Sync(); err != nil {
		return fail("syncing", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("closing temporary file in %s: %w", dir, err)
	}
	return tmp.Name(), nil
}

// syncDir flushes a directory entry change to disk.
func syncDir(dir string) error {
	handle, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("opening %s: %w", dir, err)
	}
	defer func() { _ = handle.Close() }()
	if err := handle.Sync(); err != nil {
		return fmt.Errorf("syncing %s: %w", dir, err)
	}
	return nil
}

// writePrivateFile publishes data at path atomically with mode 0600: a
// temporary file in the same directory is written, synced and renamed, and
// the directory is synced.
func writePrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := writeTempPrivate(dir, data)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("publishing %s: %w", filepath.Base(path), err)
	}
	return syncDir(dir)
}

// createPrivateFile publishes data at path only if nothing is there: the
// complete file is linked into place, so a concurrent creator either wins
// whole or gets fs.ErrExist, and a reader never sees a partial file.
func createPrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := writeTempPrivate(dir, data)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp) }()
	if err := os.Link(tmp, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fs.ErrExist
		}
		return fmt.Errorf("publishing %s: %w", filepath.Base(path), err)
	}
	return syncDir(dir)
}

// readMasterKey reads and checks the master key file at path.
func readMasterKey(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) != masterKeyLength {
		return nil, fmt.Errorf("master key file %s has %d bytes, want %d", filepath.Base(path), len(data), masterKeyLength)
	}
	return data, nil
}

// loadOrCreateMasterKey reads the hub's 32-byte master key from path, or
// creates it atomically with 0600 inside a 0700 directory. Concurrent callers
// converge on the one key that was linked first. An existing file of any other
// length is an error and is never replaced.
func loadOrCreateMasterKey(path string) ([]byte, error) {
	key, err := readMasterKey(path)
	switch {
	case err == nil:
		return key, nil
	case !errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("reading master key %s: %w", filepath.Base(path), err)
	}
	key = make([]byte, masterKeyLength)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generating master key: %w", err)
	}
	switch err := createPrivateFile(path, key); {
	case err == nil:
		return key, nil
	case errors.Is(err, fs.ErrExist):
		winner, err := readMasterKey(path)
		if err != nil {
			return nil, fmt.Errorf("reading master key %s: %w", filepath.Base(path), err)
		}
		return winner, nil
	default:
		return nil, fmt.Errorf("creating master key: %w", err)
	}
}

// loadTLSIdentity returns the hub's TLS identity. Pinned mode persists a
// self-signed key pair under dir and reuses it; a damaged pair is an error and
// is never regenerated. System mode loads the operator's files and writes
// nothing.
func loadTLSIdentity(dir, mode, certPath, keyPath string) (tls.Certificate, error) {
	switch mode {
	case tlsModeSystem:
		if certPath == "" || keyPath == "" {
			return tls.Certificate{}, errors.New("system TLS mode requires a certificate and a key file")
		}
		certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			return tls.Certificate{}, fmt.Errorf("loading system TLS identity: %w", err)
		}
		return certificate, nil
	case tlsModePinned:
		return loadOrCreatePinnedIdentity(dir)
	}
	return tls.Certificate{}, fmt.Errorf("unknown TLS mode %q", mode)
}

func loadOrCreatePinnedIdentity(dir string) (tls.Certificate, error) {
	certPath, keyPath := filepath.Join(dir, pinnedCertFile), filepath.Join(dir, pinnedKeyFile)
	_, certErr := os.Stat(certPath)
	_, keyErr := os.Stat(keyPath)
	switch {
	case certErr == nil && keyErr == nil:
		certificate, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			return tls.Certificate{}, errors.New("persisted TLS identity is unreadable or corrupt")
		}
		return certificate, nil
	case errors.Is(certErr, fs.ErrNotExist) && errors.Is(keyErr, fs.ErrNotExist):
		return createPinnedIdentity(certPath, keyPath)
	}
	return tls.Certificate{}, errors.New("persisted TLS identity is incomplete")
}

func createPinnedIdentity(certPath, keyPath string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generating TLS key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("generating TLS serial: %w", err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "gc-box-hub"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(10, 0, 0),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true,
		// Loopback names let a local hub be verified by name as well as by pin;
		// a box in pinned mode trusts the SPKI pin and ignores names.
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("creating TLS certificate: %w", err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("encoding TLS key: %w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	certificate, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("assembling TLS identity: %w", err)
	}
	// The key lands first: a crash between the two writes leaves an
	// incomplete identity, which loading reports instead of regenerating.
	if err := writePrivateFile(keyPath, keyPEM); err != nil {
		return tls.Certificate{}, fmt.Errorf("persisting TLS key: %w", err)
	}
	if err := writePrivateFile(certPath, certPEM); err != nil {
		return tls.Certificate{}, fmt.Errorf("persisting TLS certificate: %w", err)
	}
	return certificate, nil
}

// randomBootID returns 16 random bytes as 32 lowercase hex characters: a
// process identity, not the node's boot id.
func randomBootID(random io.Reader) (string, error) {
	var id [16]byte
	if _, err := io.ReadFull(random, id[:]); err != nil {
		return "", fmt.Errorf("generating boot identity: %w", err)
	}
	return hex.EncodeToString(id[:]), nil
}

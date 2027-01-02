package boxchannel

import (
	"crypto/tls"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMountedTLSTrustModeMatrix owns the explicit mounted-input selector in
// architect addendum A1. The core's lower-level TLS/handshake tests remain the
// owners of cryptographic verification and the complete pre-upgrade matrix.
func TestMountedTLSTrustModeMatrix(t *testing.T) {
	certificate, roots, pin := channelTLSIdentity(t, false)
	expiredCertificate, expiredRoots, _ := channelTLSIdentity(t, true)
	expiredCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: expiredCertificate.Certificate[0]}))
	validPin := hex.EncodeToString(pin)
	validCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Certificate[0]}))
	for _, tc := range []struct {
		name, mode, pin, ca, wantFile string
		omitMode, omitPin, omitCA     bool
		expiredCA                     bool
	}{
		{name: "1 pinned", mode: "pinned", pin: validPin, omitCA: true},
		{name: "2 pinned without pin", mode: "pinned", omitPin: true, omitCA: true, wantFile: "tls_pin"},
		{name: "3 malformed pin", mode: "pinned", pin: "DO_NOT_LOG_PIN", omitCA: true, wantFile: "tls_pin"},
		{name: "4 pinned refuses CA", mode: "pinned", pin: validPin, ca: validCA, wantFile: "ca.crt"},
		{name: "4 pinned refuses empty CA", mode: "pinned", pin: validPin, ca: "", wantFile: "ca.crt"},
		{name: "5 system host roots", mode: "system", omitPin: true, omitCA: true},
		{name: "6 system mounted roots", mode: "system", omitPin: true, ca: validCA},
		{name: "6 expired CA is parsed before TLS checks validity", mode: "system", omitPin: true, ca: expiredCA, expiredCA: true},
		{name: "7 malformed CA", mode: "system", omitPin: true, ca: "DO_NOT_LOG_CA", wantFile: "ca.crt"},
		{name: "8 system refuses pin", mode: "system", pin: validPin, omitCA: true, wantFile: "tls_pin"},
		{name: "8 system refuses empty pin", mode: "system", pin: "", omitCA: true, wantFile: "tls_pin"},
		{name: "8 system refuses pin with CA", mode: "system", pin: validPin, ca: validCA, wantFile: "tls_pin"},
		{name: "9 absent mode with pin", omitMode: true, pin: validPin, omitCA: true, wantFile: "tls_mode"},
		{name: "9 absent mode without pin", omitMode: true, omitPin: true, omitCA: true, wantFile: "tls_mode"},
		{name: "10 empty mode", mode: "", pin: validPin, omitCA: true, wantFile: "tls_mode"},
		{name: "10 whitespace mode", mode: " \n\t", pin: validPin, omitCA: true, wantFile: "tls_mode"},
		{name: "10 unknown mode", mode: "DO_NOT_LOG_MODE", pin: validPin, omitCA: true, wantFile: "tls_mode"},
		{name: "10 case sensitive mode", mode: "Pinned", pin: validPin, omitCA: true, wantFile: "tls_mode"},
		{name: "10 no ca alias", mode: "ca", pin: validPin, omitCA: true, wantFile: "tls_mode"},
		{name: "trim mounted mode", mode: " pinned\n", pin: validPin, omitCA: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{}
			if !tc.omitMode {
				files["tls_mode"] = tc.mode
			}
			if !tc.omitPin {
				files["tls_pin"] = tc.pin
			}
			if !tc.omitCA {
				files["ca.crt"] = tc.ca
			}
			config, err := loadMountedTLS(mountedTrustDir(t, files))
			if tc.wantFile != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantFile) {
					t.Errorf("mounted trust = config-present:%t error:%v; want refusal naming %s", config != nil, err, tc.wantFile)
				}
				if config != nil {
					t.Error("refused mounted inputs returned a usable TLS configuration")
				}
				if err != nil {
					for _, marker := range []string{"DO_NOT_LOG_PIN", "DO_NOT_LOG_CA", "DO_NOT_LOG_MODE", validPin, validCA} {
						if strings.Contains(err.Error(), marker) {
							t.Error("refusal disclosed mounted file contents")
						}
					}
				}
				return
			}
			if err != nil || config == nil {
				t.Fatalf("valid mounted trust refused: %v", err)
			}
			if config.MinVersion < tls.VersionTLS13 {
				t.Error("mounted inputs allowed TLS older than 1.3")
			}
			if strings.TrimSpace(tc.mode) == "pinned" {
				if !config.InsecureSkipVerify || config.VerifyConnection == nil {
					t.Error("pinned mode did not install the SPKI verifier")
				}
			} else {
				if config.InsecureSkipVerify {
					t.Error("system mode disabled chain verification")
				}
				if tc.omitCA && config.RootCAs != nil {
					t.Error("system mode without ca.crt must use the host roots")
				}
				expectedRoots := roots
				if tc.expiredCA {
					expectedRoots = expiredRoots
				}
				if !tc.omitCA && (config.RootCAs == nil || !config.RootCAs.Equal(expectedRoots)) {
					t.Error("ca.crt must replace the root pool with exactly its certificates")
				}
			}
		})
	}
}

func mountedTrustDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestMountedTLSStrayDirectoryIsNotAnAbsentPin distinguishes an unreadable
// existing file from absent optional trust material.
func TestMountedTLSStrayDirectoryIsNotAnAbsentPin(t *testing.T) {
	dir := mountedTrustDir(t, map[string]string{"tls_mode": "system"})
	if err := os.Mkdir(filepath.Join(dir, "tls_pin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if config, err := loadMountedTLS(dir); err == nil || config != nil || !strings.Contains(err.Error(), "tls_pin") {
		t.Fatalf("unreadable existing pin = config-present:%t, %v; want a tls_pin refusal", config != nil, err)
	}
}

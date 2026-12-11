package boxchannel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Default mount points of the box's inputs. The Secret carries the typed
// settings, the hub endpoint, the derived launch key and the TLS trust
// material; the downward API volume carries the pod identity.
const (
	DefaultSecretDir  = "/var/run/gc-box/secret"
	DefaultPodInfoDir = "/var/run/gc-box/podinfo"
)

// boxVersion identifies this box implementation in hello.
const boxVersion = "p2"

// Files read by the box. Secret directory: settings.json (typed settings),
// endpoint (wss:// URL), launch_key (64 hex characters), tls_mode ("pinned" or
// "system"), and the trust material that mode requires: tls_pin (64 hex
// characters, SHA-256 of the hub key's SubjectPublicKeyInfo) for pinned trust,
// or an optional ca.crt for system-chain trust that replaces the system roots.
// Downward API directory: session, launch_id, pod_name, pod_uid.
const (
	fileSettings  = "settings.json"
	fileEndpoint  = "endpoint"
	fileLaunchKey = "launch_key"
	fileTLSMode   = "tls_mode"
	fileTLSPin    = "tls_pin"
	fileCA        = "ca.crt"

	filePodSession = "session"
	filePodLaunch  = "launch_id"
	filePodName    = "pod_name"
	filePodUID     = "pod_uid"
)

// AgentConfig locates the box's mounted inputs.
type AgentConfig struct {
	SecretDir  string
	PodInfoDir string
}

// Serve is the box agent: it keeps the authenticated outbound channel to the
// hub while supervising child, and returns the child's exit status. Inputs are
// loaded and validated before the child starts, so a bad Secret fails fast and
// never launches the workload. Stopping the child stops the channel.
func Serve(ctx context.Context, config AgentConfig, child []string, stdout, stderr io.Writer, signals <-chan os.Signal) (int, error) {
	if len(child) == 0 || child[0] == "" {
		return 2, errors.New("box agent: no child command after --")
	}
	options, err := loadBoxLoopOptions(config)
	if err != nil {
		return 2, err
	}
	options.report = func(err error) { fmt.Fprintf(stderr, "gc box-agent: %v\n", err) } //nolint:errcheck // best-effort diagnostics
	loopCtx, stop := context.WithCancel(ctx)
	loopDone := make(chan error, 1)
	go func() { loopDone <- runBox(loopCtx, options) }()
	code, err := Supervise(ctx, child, stdout, stderr, signals)
	stop()
	<-loopDone
	return code, err
}

// loadBoxLoopOptions reads the mounted inputs. Errors name the file and the
// problem, never the file's contents.
func loadBoxLoopOptions(config AgentConfig) (boxLoopOptions, error) {
	secrets, podInfo := config.SecretDir, config.PodInfoDir
	if secrets == "" {
		secrets = DefaultSecretDir
	}
	if podInfo == "" {
		podInfo = DefaultPodInfoDir
	}
	settingsData, err := os.ReadFile(filepath.Join(secrets, fileSettings))
	if err != nil {
		return boxLoopOptions{}, fmt.Errorf("box agent: reading %s: %w", fileSettings, err)
	}
	settings, err := decodeBoxSettings(settingsData)
	if err != nil {
		return boxLoopOptions{}, fmt.Errorf("box agent: %w", err)
	}
	endpoint, err := readMounted(secrets, fileEndpoint)
	if err != nil {
		return boxLoopOptions{}, err
	}
	if !strings.HasPrefix(endpoint, "wss://") {
		return boxLoopOptions{}, fmt.Errorf("box agent: %s must be a wss:// URL", fileEndpoint)
	}
	key, err := readMountedHex(secrets, fileLaunchKey, masterKeyLength)
	if err != nil {
		return boxLoopOptions{}, err
	}
	tlsConfig, err := loadMountedTLS(secrets)
	if err != nil {
		return boxLoopOptions{}, err
	}
	var message hello
	for _, field := range []struct {
		dst  *string
		file string
	}{
		{&message.Session, filePodSession},
		{&message.LaunchID, filePodLaunch},
		{&message.PodName, filePodName},
		{&message.PodUID, filePodUID},
	} {
		if *field.dst, err = readMounted(podInfo, field.file); err != nil {
			return boxLoopOptions{}, err
		}
	}
	message.BoxVersion = boxVersion
	return boxLoopOptions{
		endpoint: endpoint, tlsConfig: tlsConfig, key: key, hello: message, settings: settings,
		random: rand.Float64, wait: sleepContext, run: execRunner(settings),
	}, nil
}

// loadMountedTLS builds the box's trust configuration from the explicit
// tls_mode file. Nothing is inferred from which other files exist: pinned mode
// requires a well-formed tls_pin and refuses ca.crt; system mode refuses
// tls_pin and uses the host roots, or exactly the certificates of an optional
// ca.crt, which REPLACES the system roots. Errors name the file, never its
// contents.
func loadMountedTLS(secrets string) (config *tls.Config, err error) {
	mode, err := readMounted(secrets, fileTLSMode)
	if err != nil {
		return nil, err
	}
	switch mode {
	case tlsModePinned:
		if err := refuseMounted(secrets, fileCA, tlsModePinned); err != nil {
			return nil, err
		}
		pin, err := readMountedHex(secrets, fileTLSPin, 32)
		if err != nil {
			return nil, err
		}
		return boxTLSConfig(tlsModePinned, pin, nil, "")
	case tlsModeSystem:
		if err := refuseMounted(secrets, fileTLSPin, tlsModeSystem); err != nil {
			return nil, err
		}
		var roots *x509.CertPool
		pem, err := os.ReadFile(filepath.Join(secrets, fileCA))
		switch {
		case err == nil:
			roots = x509.NewCertPool()
			if !roots.AppendCertsFromPEM(pem) {
				return nil, fmt.Errorf("box agent: %s holds no certificate", fileCA)
			}
		case !errors.Is(err, fs.ErrNotExist):
			return nil, fmt.Errorf("box agent: reading %s: %w", fileCA, err)
		}
		return boxTLSConfig(tlsModeSystem, nil, roots, "")
	}
	return nil, fmt.Errorf("box agent: %s must name a trust mode (%s or %s)", fileTLSMode, tlsModePinned, tlsModeSystem)
}

// refuseMounted fails when name exists in dir, whatever it holds: the trust
// mode forbids it. A stat error other than absence also refuses.
func refuseMounted(dir, name, mode string) error {
	_, err := os.Stat(filepath.Join(dir, name))
	switch {
	case err == nil:
		return fmt.Errorf("box agent: %s must be absent in %s trust mode", name, mode)
	case errors.Is(err, fs.ErrNotExist):
		return nil
	}
	return fmt.Errorf("box agent: checking %s: %w", name, err)
}

func readMounted(dir, name string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "", fmt.Errorf("box agent: reading %s: %w", name, err)
	}
	value := strings.TrimSpace(string(data))
	if value == "" {
		return "", fmt.Errorf("box agent: %s is empty", name)
	}
	return value, nil
}

func readMountedHex(dir, name string, length int) ([]byte, error) {
	value, err := readMounted(dir, name)
	if err != nil {
		return nil, err
	}
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != length {
		return nil, fmt.Errorf("box agent: %s must be %d hex characters", name, 2*length)
	}
	return decoded, nil
}

// execRunner returns the box's operation runner with its configured bounds.
func execRunner(settings boxSettings) func(context.Context, execArgs) (execResult, error) {
	return func(ctx context.Context, args execArgs) (execResult, error) {
		deadline, cancel := context.WithTimeout(ctx, settings.ExecDeadline)
		defer cancel()
		return runExec(deadline, args.Argv, args.Stdin, execOptions{outputCap: settings.OutputCap, cancelGrace: settings.CancelGrace})
	}
}

// sleepContext waits for delay or ctx, whichever ends first.
func sleepContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

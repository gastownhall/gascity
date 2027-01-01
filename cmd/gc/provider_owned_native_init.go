//go:build linux || windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// The functions in this file are the decisions of the native provider-owned
// init and dispatch, kept free of any platform file so the script can be run
// against them on Linux. The Windows glue in provider_owned_native_windows.go
// does the process work around them.

// nativeBdInitArgv returns the bd argv op_provider_owned_init builds for init
// of dir, or the refusal the script dies with. A refusal creates nothing: the
// caller reaches the anchor and bd only with an argv.
func nativeBdInitArgv(dir, prefix, database string, getenv func(string) string) ([]string, error) {
	if dir == "" || prefix == "" {
		return nil, errors.New("usage: gc-beads-bd init <dir> <prefix> [dolt_database]")
	}
	transport, target := getenv("GC_BEADS_TRANSPORT"), getenv("GC_BEADS_TARGET")
	var argv []string
	switch transport + ":" + target {
	case "direct:local", "direct:external":
		argv = []string{"init", "--init-if-missing", "--quiet", "--server"}
		if target == "external" {
			argv = append(argv, "--external")
			if socket := getenv("BEADS_DOLT_SERVER_SOCKET"); socket != "" {
				argv = append(argv, "--server-socket", socket)
			} else {
				host, port := getenv("GC_DOLT_HOST"), getenv("GC_DOLT_PORT")
				if host == "" || port == "" {
					return nil, errors.New("direct-external init requires GC_DOLT_HOST and GC_DOLT_PORT")
				}
				argv = append(argv, "--server-host", host, "--server-port", port)
			}
		}
	case "proxied:local", "proxied:external":
		idle, err := nativeBdRequireProxiedIdleTimeout(getenv)
		if err != nil {
			return nil, err
		}
		argv = []string{"init", "--init-if-missing", "--quiet", "--proxied-server", "--proxied-server-idle-timeout", idle}
		if target == "external" {
			if socket := getenv("GC_BEADS_PROXY_EXTERNAL_SOCKET"); socket != "" {
				argv = append(argv, "--proxied-server-external-socket-path", socket)
			} else {
				host, port := getenv("GC_BEADS_PROXY_EXTERNAL_HOST"), getenv("GC_BEADS_PROXY_EXTERNAL_PORT")
				if host == "" || port == "" {
					return nil, errors.New("proxied-external init requires GC_BEADS_PROXY_EXTERNAL_HOST and GC_BEADS_PROXY_EXTERNAL_PORT")
				}
				argv = append(argv, "--proxied-server-external-host", host, "--proxied-server-external-port", port)
			}
		}
	default:
		return nil, fmt.Errorf("invalid provider-owned beads transport/target: %s/%s", transport, target)
	}
	argv = append(argv, "-p", prefix, "--skip-hooks", "--skip-agents")
	if database != "" {
		argv = append(argv, "--database", database)
	}
	return append(argv, dir), nil
}

// nativeBdRequireProxiedIdleTimeout returns the idle timeout gc projected for
// a proxied init, which is passed to bd as given. Without it the script dies:
// a proxied init must not fall back to bd's own default or to a value nobody
// configured.
//
// mirrors: gc-beads-bd.sh require_proxied_idle_timeout
func nativeBdRequireProxiedIdleTimeout(getenv func(string) string) (string, error) {
	idle := getenv("GC_BEADS_PROXIED_IDLE_TIMEOUT")
	if idle == "" {
		return "", errors.New("proxied init requires GC_BEADS_PROXIED_IDLE_TIMEOUT (gc projects the resolved [beads] proxied_idle_timeout)")
	}
	return idle, nil
}

// nativeBdAnchorFreshDir makes BEADS_DIR authoritative for a scope bd has not
// initialized yet, by creating an empty .beads/config.yaml: bd honors
// BEADS_DIR only once it holds a project file. It reports true only when it
// created the anchor, so a caller whose bd init fails can release it.
//
// mirrors: gc-beads-bd.sh anchor_fresh_beads_dir
// Exempt on Windows: the umask 077 the script creates the anchor under. The
// anchor is created with mode 0600 and O_EXCL instead, which never truncates
// a config.yaml that appeared after the checks; Windows has no umask.
func nativeBdAnchorFreshDir(dir string) (bool, error) {
	beads := filepath.Join(dir, ".beads")
	if pathExists(filepath.Join(beads, "metadata.json")) || pathExists(filepath.Join(beads, "config.yaml")) ||
		isDirectory(filepath.Join(beads, "dolt")) || isDirectory(filepath.Join(beads, "embeddeddolt")) {
		return false, nil
	}
	// bd's own *.db rule: vc.db and backups do not count. A glob skips
	// dot-names and a dangling link does not exist.
	entries, _ := os.ReadDir(beads)
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".db") || name == "vc.db" || strings.Contains(name, ".backup") {
			continue
		}
		if pathExists(filepath.Join(beads, name)) {
			return false, nil
		}
	}
	if err := nativeBdEnsureBeadsDirPermissions(dir); err != nil {
		return false, err
	}
	config := filepath.Join(beads, "config.yaml")
	f, err := os.OpenFile(config, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		// Lost the race to another writer: its file already anchors the
		// scope, and it is not ours to remove.
		if pathExists(config) {
			return false, nil
		}
		return false, fmt.Errorf("failed to create %s", config)
	}
	if err := f.Close(); err != nil {
		return false, fmt.Errorf("failed to create %s", config)
	}
	return true, nil
}

// nativeBdEnsureBeadsDirPermissions creates dir's .beads private to its owner.
//
// mirrors: gc-beads-bd.sh ensure_beads_dir_permissions
// Exempt on Windows: the chmod 700. Windows has no POSIX mode bits; the
// directory takes its ACL from its parent.
func nativeBdEnsureBeadsDirPermissions(dir string) error {
	beads := filepath.Join(dir, ".beads")
	if err := os.MkdirAll(beads, 0o700); err != nil {
		return fmt.Errorf("failed to create %s", beads)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(beads, 0o700); err != nil {
			return fmt.Errorf("failed to set %s permissions to 700", beads)
		}
	}
	return nil
}

// nativeBdReleaseFreshDirAnchor removes the anchor nativeBdAnchorFreshDir
// created, when it is this run's (owned), its bd init failed and the op was
// not canceled, and only while it is still the empty file this run wrote.
//
// mirrors: gc-beads-bd.sh release_fresh_beads_dir_anchor
func nativeBdReleaseFreshDirAnchor(dir string, owned, failed, canceled bool) {
	if !owned || !failed || canceled {
		return
	}
	config := filepath.Join(dir, ".beads", "config.yaml")
	if info, err := os.Stat(config); err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		return
	}
	if pathExists(filepath.Join(dir, ".beads", "metadata.json")) {
		return
	}
	_ = os.Remove(config) //nolint:errcheck // best-effort, as the script's rm -f
}

// nativeBdProjectIdentityPlan returns the helper binary, its argv and its
// environment for the project-identity step that follows a successful init, or
// no binary when the step is skipped: GC_BIN names no helper, or the scope's
// metadata.json holds no dolt_database (database). env is the op environment;
// a proxied scope's copy carries the shared-server pin.
//
// mirrors: gc-beads-bd.sh ensure_project_identity
// Exempt on Windows: the arm of ensure_project_identity that runs when
// GC_BEADS_PROVIDER_OWNED is not 1. This code runs only for a provider-owned
// op, so the managed-Dolt endpoint forwarding is never reached.
func nativeBdProjectIdentityPlan(dir, database string, env []string) (string, []string, []string) {
	get := func(name string) string { return nativeBdEnvGet(env, name) }
	bin := nativeBdGCHelperBin(get)
	if bin == "" || database == "" {
		return "", nil, nil
	}
	args := []string{"dolt-state", "ensure-project-id", "--city", get("GC_CITY_PATH"), "--metadata", filepath.Join(dir, ".beads", "metadata.json")}
	if get("GC_BEADS_TRANSPORT") == "direct" && get("GC_BEADS_TARGET") == "external" &&
		get("BEADS_DOLT_SERVER_SOCKET") == "" && get("GC_DOLT_PORT") != "" {
		// Reuse the exact endpoint bd received at init.
		host := get("GC_DOLT_HOST")
		if host == "" {
			host = "127.0.0.1"
		}
		args = append(args, "--host", host, "--port", get("GC_DOLT_PORT"))
	}
	user := get("GC_DOLT_USER")
	if user == "" {
		user = "root"
	}
	args = append(args, "--user", user, "--database", database)
	child := append([]string(nil), env...)
	if get("GC_BEADS_TRANSPORT") == "proxied" {
		for _, pair := range pinProxiedSharedServerOff() {
			child = nativeBdEnvSet(child, pair[0], pair[1])
		}
	}
	return bin, args, child
}

// nativeBdInitRunEnv returns the environment of op_provider_owned_init's bd
// child: GC_BEADS_PROVIDER_INIT=1 and BD_NO_REMOTE_ADOPT=1 for this one run
// and, for a proxied init, the shared-server pin run_provider_owned_bd
// applies under that marker. BD_NO_REMOTE_ADOPT keeps bd from adopting a
// remote derived from the scope's git origin, which bd 1.5 refuses to do
// without consent when origin has Dolt history; bd 1.4.x init ignores it.
// The pin a found proxied scope's config asks for is decided in the Windows
// run-bd itself (nativeBdRunPinsSharedServerOff).
func nativeBdInitRunEnv(env []string) []string {
	child := nativeBdEnvSet(append([]string(nil), env...), "GC_BEADS_PROVIDER_INIT", "1")
	child = nativeBdEnvSet(child, "BD_NO_REMOTE_ADOPT", "1")
	if nativeBdEnvGet(child, "GC_BEADS_TRANSPORT") == "proxied" {
		for _, pair := range pinProxiedSharedServerOff() {
			child = nativeBdEnvSet(child, pair[0], pair[1])
		}
	}
	return child
}

// nativeBdGCHelperBin returns the gc binary the script's helpers call, empty
// when GC_BIN names none.
//
// mirrors: gc-beads-bd.sh resolve_gc_helper_bin
func nativeBdGCHelperBin(getenv func(string) string) string {
	return getenv("GC_BIN")
}

// nativeBdGCBinGuard checks the helper binary a provider-owned op was handed.
// A usable (or unset) GC_BIN comes back as it is. A stale one is refused with
// the script's text, except that stop and shutdown warn instead and go on
// without it: refusing would leave the Dolt server running when a stale
// supervisor stops the city. It returns the GC_BIN to use, the warning to
// print, and the refusal.
//
// mirrors: gc-beads-bd.sh require_executable_gc_bin
func nativeBdGCBinGuard(bin, op string, executable func(string) bool) (string, string, error) {
	if bin == "" || executable(bin) {
		return bin, "", nil
	}
	stale := "gc-beads-bd: GC_BIN=" + bin + " is not an executable file. The gc process that launched this helper (usually the supervisor) was started from a gc binary that has since been removed or replaced, so it is still running an old build. Restart the supervisor from the current gc binary; 'gc doctor' (check supervisor-binary) names the restart command for this deployment."
	switch op {
	case "stop", "shutdown":
		return "", stale + " Stopping without it.\n", nil
	}
	return "", "", errors.New(stale)
}

// nativeBdEnvGet reads name from an environment the way a Windows child sees
// it: names compare without case and the last definition wins.
func nativeBdEnvGet(env []string, name string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if key, value, ok := strings.Cut(env[i], "="); ok && strings.EqualFold(key, name) {
			return value
		}
	}
	return ""
}

// nativeBdEnvSet returns env with name set to value and no other definition of
// name left.
func nativeBdEnvSet(env []string, name, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if key, _, ok := strings.Cut(entry, "="); ok && strings.EqualFold(key, name) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, name+"="+value)
}

// pathExists is `[ -e path ]`: a link counts only when its target exists.
func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// isDirectory is `[ -d path ]`.
func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

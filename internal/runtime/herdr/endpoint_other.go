//go:build !windows

package herdr

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"

	"github.com/gastownhall/gascity/internal/runtime"
)

// herdrConfigDir is the base directory herdr's config directory sits under,
// resolved by herdr's own non-Windows rule (src/config/io.rs config_dir and
// platform_config_dir), which does not vary by OS: $XDG_CONFIG_HOME, else
// $HOME/.config, else the temp dir; socketPath adds "herdr". os.UserConfigDir()
// is not that rule: on macOS it ignores XDG_CONFIG_HOME and returns
// $HOME/Library/Application Support, a directory herdr never uses (#5770).
// herdr reads each variable with std::env::var, so a variable that is set
// counts even when it is empty or relative; ensureServer refuses the relative
// socket path that results.
func herdrConfigDir() string {
	if dir, ok := os.LookupEnv("XDG_CONFIG_HOME"); ok {
		return dir
	}
	if home, ok := os.LookupEnv("HOME"); ok {
		return filepath.Join(home, ".config")
	}
	return os.TempDir()
}

// herdrJoin is filepath.Join, as socketPath has always joined herdr's paths on
// these platforms.
func herdrJoin(base string, elem ...string) string {
	return filepath.Join(append([]string{base}, elem...)...)
}

// dialUnix is the production connect, installed on every client by newClient and
// reached through the field of the same name so a test can observe the context the
// dial runs under. That context is the one thing no listener-free test can otherwise
// see: a real unix connect completes or fails at once unless the listener backlog is
// saturated, so a missing bound looks exactly like a present one.
func dialUnix(ctx context.Context, path string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", path)
}

// clearDeadSocket readies the socket path for a new server to bind, and
// refuses when a server may still own it. Nothing at the path, or something
// that is not a socket, needs no clearing. A socket inode is unlinked only when
// serverConfirmedDead proves its server dead. Any other socket fails with
// runtime.ErrRuntimeUnavailable: a server that missed the probe may be live,
// and launching another over it would orphan it and its panes.
func (c *client) clearDeadSocket() error {
	sock := c.socketPath()
	fi, err := os.Stat(sock)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspecting herdr socket %q: %w", sock, err)
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return nil
	}
	if !c.serverConfirmedDead(context.Background()) {
		return fmt.Errorf("%w: herdr socket %q did not answer and its server cannot be confirmed dead; not launching a second server over one that may still be live", runtime.ErrRuntimeUnavailable, sock)
	}
	if err := os.Remove(sock); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing dead herdr socket %q: %w", sock, err)
	}
	return nil
}

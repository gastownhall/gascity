package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/pathutil"
)

// A scope whose backend changed from dolt to http under gc (#10101 item 9).
//
// `gc rig add` gives a rig a bd-supervised proxy and Dolt child. When the
// operator then runs `bd connect --force` in the rig, bd's metadata.json names
// the http backend, and from then on bd refuses every Dolt lifecycle verb on
// that workspace ("not using Dolt backend"). The provider script's stop is
// `bd dolt stop`, so `gc stop` failed for the rig and the proxy and its Dolt
// child stayed resident with nothing left that would ever retire them.
//
// gc therefore does not ask bd. On a retiring op, for an http scope, it reads
// the proxy record bd published under the scope's proxy root (proxy.pid) and,
// only when the recorded process is provably bd's proxy supervisor for THAT
// root (the same argv proof the Dolt reaper uses to protect it), sends it
// SIGTERM. bd's proxy handles SIGTERM by stopping its Dolt child and removing
// its record, so one signal retires the pair. It never escalates to SIGKILL:
// a killed proxy leaves its Dolt child behind, which is the orphan this exists
// to prevent. A scope with no live proxy is already stopped.
//
// Containment: the proxy root is derived from the scope's metadata.json, which
// a repo can carry (dolt_data_dir, or a symlinked .beads/dolt). gc signals only
// a proxy whose root resolves, symlinks included, inside the scope's own
// .beads directory, so an http scope can never steer gc stop at another
// city's or rig's proxy.
//
// Every branch here is gated on the scope's own metadata naming http, so a
// Dolt scope's stop is unchanged.

// httpRebindSignal, httpRebindStopTimeout and httpRebindStopSink are
// injectable so tests drive every branch from a fabricated process table.
var (
	httpRebindSignal                = syscall.Kill
	httpRebindStopTimeout           = 30 * time.Second
	httpRebindStopSink    io.Writer = os.Stderr
)

const httpRebindStopPollInterval = 100 * time.Millisecond

// httpRebindScopeHasBdProxyRecord reports whether an http scope still has a bd
// proxy record under its proxy root: the evidence that a Dolt it no longer
// uses may still be running.
func httpRebindScopeHasBdProxyRecord(scopeRoot string) bool {
	if !scopeSelectsHTTPBackend(scopeRoot) {
		return false
	}
	root, err := proxyendpoint.ProviderRoot(scopeRoot)
	if err != nil || root == "" || !httpRebindProxyRootContained(scopeRoot, root) {
		return false
	}
	_, err = os.Stat(proxyendpoint.PIDPath(root))
	return err == nil
}

// httpRebindProxyRootContained reports whether root resolves (symlinks
// included) inside scopeRoot/.beads: only such a proxy is the scope's own.
func httpRebindProxyRootContained(scopeRoot, root string) bool {
	return pathutil.PathWithin(filepath.Join(scopeRoot, ".beads"), root)
}

// warnHTTPRebindDirectDoltServer warns when an http scope with no bd proxy
// record still names a Dolt server in its metadata.json (dolt_mode "server",
// or a dolt_server_host/port left by bd connect --force). gc keeps no record
// of a server bd started directly, so it cannot verify or stop one; the
// operator has to check by hand. A proxied-server leftover is not warned: with
// its proxy record gone, bd's proxy has already stopped its Dolt child.
func warnHTTPRebindDirectDoltServer(scopeRoot string) {
	data, err := os.ReadFile(scopeMetadataJSONPath(scopeRoot))
	if err != nil {
		return
	}
	var meta struct {
		DoltMode string `json:"dolt_mode"`
		Host     string `json:"dolt_server_host"`
		Port     int    `json:"dolt_server_port"`
	}
	if json.Unmarshal(data, &meta) != nil {
		return
	}
	mode := strings.TrimSpace(meta.DoltMode)
	if mode != "server" && strings.TrimSpace(meta.Host) == "" && meta.Port <= 0 {
		return
	}
	where := "its recorded port"
	if meta.Port > 0 {
		where = fmt.Sprintf("port %d", meta.Port)
	}
	_, _ = fmt.Fprintf(httpRebindStopSink,
		"gc: warning: %s now selects the http backend, but its .beads/metadata.json still names a Dolt server from its former binding; gc keeps no record of a Dolt server bd started directly and cannot verify or stop it. If one is still listening on %s, stop that dolt sql-server process by hand, then remove the stale dolt_* fields from .beads/metadata.json\n",
		scopeRoot, where)
}

// stopHTTPRebindScopeBdProxy retires the bd proxy (and with it the Dolt child)
// left running for an http scope that used to be a proxied Dolt scope.
func stopHTTPRebindScopeBdProxy(cityPath, scopeRoot string) error {
	root, err := proxyendpoint.ProviderRoot(scopeRoot)
	if err != nil {
		return fmt.Errorf("resolve the former Dolt proxy root of http scope %q: %w", scopeRoot, err)
	}
	if root == "" {
		warnHTTPRebindDirectDoltServer(scopeRoot)
		return nil
	}
	if !samePath(scopeRoot, cityPath) {
		// A rig that shares its city's proxy root (migrate-proxied) does not
		// own that proxy; the city scope retires it.
		if cityRoot, cityErr := proxyendpoint.ProviderRoot(cityPath); cityErr == nil && cityRoot != "" && samePath(cityRoot, root) {
			return nil
		}
	}
	if !httpRebindProxyRootContained(scopeRoot, root) {
		_, _ = fmt.Fprintf(httpRebindStopSink,
			"gc: %s: its metadata names a former Dolt proxy root %s outside the scope's .beads; leaving that proxy alone\n",
			scopeRoot, root)
		return nil
	}
	record, err := proxyendpoint.ReadOwnership(root)
	if err != nil {
		if errors.Is(err, proxyendpoint.ErrNoProxy) {
			warnHTTPRebindDirectDoltServer(scopeRoot)
			return nil
		}
		return fmt.Errorf("read the former Dolt proxy record of http scope %q: %w", scopeRoot, err)
	}
	if record.Kind != proxyendpoint.RecordKind || record.PID <= 0 || !bdProxyPIDAlive(record.PID) {
		return nil
	}
	argv, err := bdProxyProcessArgv(record.PID)
	if err != nil {
		if !bdProxyPIDAlive(record.PID) {
			return nil
		}
		return fmt.Errorf("http scope %q: cannot verify recorded bd proxy pid %d: %w", scopeRoot, record.PID, err)
	}
	if !proxyendpoint.ArgvRunsChild(argv) || !proxyendpoint.ArgvNamesRoot(argv, root) {
		// The pid was recycled, or names another root's proxy: not ours.
		return nil
	}
	_, _ = fmt.Fprintf(httpRebindStopSink,
		"gc: %s now selects the http backend, but bd's Dolt proxy (pid %d) from its former Dolt binding is still running; stopping it from gc's records instead of bd\n",
		scopeRoot, record.PID)
	if err := httpRebindSignal(record.PID, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return fmt.Errorf("http scope %q: stop bd proxy pid %d: %w", scopeRoot, record.PID, err)
	}
	deadline := time.Now().Add(httpRebindStopTimeout)
	for bdProxyPIDAlive(record.PID) {
		if time.Now().After(deadline) {
			return fmt.Errorf("http scope %q: bd proxy pid %d (root %s) did not exit within %s of SIGTERM", scopeRoot, record.PID, root, httpRebindStopTimeout)
		}
		time.Sleep(httpRebindStopPollInterval)
	}
	return nil
}

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"

	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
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
// Every branch here is gated on the scope's own metadata naming http, so a
// Dolt scope's stop is unchanged.

// httpRebindSignal, httpRebindStopTimeout and httpRebindStopSink are
// injectable so tests drive every branch from a fabricated process table.
var (
	httpRebindSignal                = func(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }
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
	if err != nil || root == "" {
		return false
	}
	_, err = os.Stat(proxyendpoint.PIDPath(root))
	return err == nil
}

// stopHTTPRebindScopeBdProxy retires the bd proxy (and with it the Dolt child)
// left running for an http scope that used to be a proxied Dolt scope.
func stopHTTPRebindScopeBdProxy(cityPath, scopeRoot string) error {
	root, err := proxyendpoint.ProviderRoot(scopeRoot)
	if err != nil {
		return fmt.Errorf("resolve the former Dolt proxy root of http scope %q: %w", scopeRoot, err)
	}
	if root == "" {
		return nil
	}
	if !samePath(scopeRoot, cityPath) {
		// A rig that shares its city's proxy root (migrate-proxied) does not
		// own that proxy; the city scope retires it.
		if cityRoot, cityErr := proxyendpoint.ProviderRoot(cityPath); cityErr == nil && cityRoot != "" && samePath(cityRoot, root) {
			return nil
		}
	}
	record, err := proxyendpoint.ReadOwnership(root)
	if err != nil {
		if errors.Is(err, proxyendpoint.ErrNoProxy) {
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

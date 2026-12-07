//go:build linux || windows

package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/fsyncprobe"
)

// This file is the platform-neutral part of the native provider's recover:
// the fsync-stall guard that keeps a recover from retiring a Dolt whose
// storage is stalled. The probe, the environment text and the retire come in
// as arguments (only recoverDataRoot looks at the file system), so Linux tests
// can hold it to the scripts. The Windows glue in
// provider_owned_native_windows.go supplies them.
//
// The script is the contract. A stalled fsync freezes Dolt, and a restart adds
// recovery load to storage that is already stalled, so recover skips the retire
// and still pings. On Windows the probe cannot run (internal/fsyncprobe has no
// detached worker there), so the guard fails open with a warning on every
// recover and the retire always goes ahead.
//
// fsync_stall_error_ms is the `gc doctor` threshold and plays no part in
// recover, so it is not mirrored.

// mirrors: dolt-fsync-stall.sh fsync_stall_gc_bin
// Exempt on Windows: the probe runs in this process through fsyncProbeFunc, so there is no gc binary to resolve.

// fsyncStallDefaultWarnMS is the stall threshold and probe bound, in
// milliseconds, when GC_DOLT_FSYNC_WARN_MS does not hold a positive integer.
const fsyncStallDefaultWarnMS = "1000"

// fsyncStallEnvMS mirrors fsync_stall_env_ms: the positive decimal integer in
// value with its leading zeros dropped, or def when value is empty,
// non-numeric or zero. The text is returned as text, however long: whether it
// is a usable bound is the probe's decision.
//
// mirrors: dolt-fsync-stall.sh fsync_stall_env_ms
func fsyncStallEnvMS(value, def string) string {
	// The script reads the variable through $(...), which drops trailing newlines.
	value = strings.TrimRight(value, "\n")
	if value == "" {
		return def
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return def
		}
	}
	value = strings.TrimLeft(value, "0")
	if value == "" {
		return def
	}
	return value
}

// loadFsyncProbe mirrors load_fsync_probe_from_gc with the probe called in
// process. The script runs `gc dolt-state fsync-probe` and reads its output;
// this applies the same command contract to the result directly. On success it
// reports the status, the finished time and the parsed bound; otherwise it
// reports why the probe gave no usable answer.
//
// mirrors: dolt-fsync-stall.sh load_fsync_probe_from_gc
// Exempt on Windows: the probe runs in this process through fsyncProbeFunc, so there is no gc binary to resolve.
func loadFsyncProbe(dir, boundMS string, probe func(string, time.Duration) fsyncprobe.Result) (status string, fsyncMS, bound int64, failReason string) {
	if dir == "" {
		return "", 0, 0, "data directory unknown"
	}
	// The command rejects a bound it cannot parse or that is outside
	// 1..maxFsyncProbeTimeoutMS, and the script reads the rejection as a
	// failed helper.
	bound, err := strconv.ParseInt(boundMS, 10, 64)
	if err != nil || bound < 1 || bound > maxFsyncProbeTimeoutMS {
		return "", 0, 0, "probe helper failed or reported an error"
	}
	res := probe(dir, time.Duration(bound)*time.Millisecond)
	switch res.Status {
	case fsyncprobe.StatusError:
		return "", 0, 0, "probe helper failed or reported an error"
	case fsyncprobe.StatusFinished:
		// The command prints fsync_ms as %d and the script accepts digits only.
		if res.FsyncMS < 0 {
			return "", 0, 0, "probe output did not parse"
		}
		return res.Status, res.FsyncMS, bound, ""
	case fsyncprobe.StatusUnfinished:
		return res.Status, 0, bound, ""
	default:
		return "", 0, 0, "probe output did not parse"
	}
}

// fsyncStallSkips mirrors recovery_should_skip_due_to_fsync_stall: it reports
// whether an fsync on dir's filesystem is stalled, so recovery must not
// restart a live Dolt. warnText is the raw GC_DOLT_FSYNC_WARN_MS value. A stall
// is an unfinished probe, or a finished one at or above the threshold. The
// guard fails open: a probe that cannot run or be read prints one warning to
// stderr and reports no stall.
//
// mirrors: dolt-fsync-stall.sh recovery_should_skip_due_to_fsync_stall
func fsyncStallSkips(dir, warnText string, probe func(string, time.Duration) fsyncprobe.Result, stderr io.Writer) bool {
	warn := fsyncStallEnvMS(warnText, fsyncStallDefaultWarnMS)
	status, fsyncMS, threshold, reason := loadFsyncProbe(dir, warn, probe)
	if reason != "" {
		fmt.Fprintf(stderr, "warning: fsync-stall guard skipped: %s\n", reason) //nolint:errcheck // warning on stderr, as in the script
		return false
	}
	if status == fsyncprobe.StatusUnfinished {
		return true
	}
	return fsyncMS >= threshold
}

// recoverDataRoot mirrors provider_owned_data_root before its final
// `cd root && pwd -P`: the directory whose filesystem a retire of this scope's
// local Dolt would stall on. A proxied scope probes its proxy root (proxyRoot,
// what provider_owned_proxy_root printed; its own .beads when no sidecar names
// one). Any other transport probes the scope's .beads/dolt, else its .beads.
// The text is not cleaned; recoverRetire resolves it.
//
// mirrors: gc-beads-bd.sh provider_owned_data_root
func recoverDataRoot(scope, transport, proxyRoot string) string {
	sep := string(os.PathSeparator)
	if transport == "proxied" {
		if proxyRoot != "" {
			return proxyRoot
		}
		return scope + sep + ".beads"
	}
	root := scope + sep + ".beads" + sep + "dolt"
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		root = scope + sep + ".beads"
	}
	return root
}

// recoverRetire mirrors provider_owned_recover_retire, the retire step of a
// provider-owned recover. While the scope's data root has a stalled fsync it
// retires nothing and returns nil, so the ping that follows still runs and the
// op reports the store's real state. Otherwise it returns retire's error
// unchanged. physical is `cd dir && pwd -P`: the resolved directory, and false
// when there is none, in which case the text is probed as it is.
//
// mirrors: gc-beads-bd.sh provider_owned_recover_retire
func recoverRetire(scope, transport, proxyRoot, warnText string, probe func(string, time.Duration) fsyncprobe.Result, physical func(string) (string, bool), retire func() error, stderr io.Writer) error {
	dataRoot := recoverDataRoot(scope, transport, proxyRoot)
	if resolved, ok := physical(dataRoot); ok {
		dataRoot = resolved
	}
	if fsyncStallSkips(dataRoot, warnText, probe, stderr) {
		fmt.Fprintf(stderr, "skipping dolt retire for %s: storage stall; the data directory's fsync is stalled and a restart cannot fix that\n", scope) //nolint:errcheck // informational, as in the script
		fmt.Fprintln(stderr, "  see docs/troubleshooting/dolt-storage-stalls.md; use gc dolt restart --force only if a restart is still required")      //nolint:errcheck // informational, as in the script
		return nil
	}
	return retire()
}

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/pidutil"
	"github.com/gastownhall/gascity/internal/processgroup"
)

const (
	processArgsPSTimeout = 10 * time.Second
	lsofCommandTimeout   = 2 * time.Second
)

// errManagedDoltIdentityUnavailable reports that a managed Dolt process's
// ownership could not be established.
//
// It is distinct from "this process is not ours". Ownership gates destructive
// work — killing a PID, clearing the recorded runtime state, declaring a data
// directory released — and for each of those, "not ours" and "cannot tell" have
// opposite safe outcomes. Collapsing the second into the first is what lets a
// stop report success while the server keeps running.
var errManagedDoltIdentityUnavailable = errors.New("managed dolt process identity unavailable")

type managedDoltProcessInspection struct {
	ManagedPID              int
	ManagedSource           string
	ManagedOwned            bool
	ManagedDeletedInodes    bool
	PortHolderPID           int
	PortHolderOwned         bool
	PortHolderDeletedInodes bool

	// OwnershipErr is non-nil when a live PID was found but its ownership
	// could not be decided. The Owned booleans are then meaningless and must
	// not be read as "not owned".
	OwnershipErr error
}

func inspectManagedDoltProcess(cityPath, port string) (managedDoltProcessInspection, error) {
	if err := managedDoltNativeIdentitySupported(); err != nil {
		return managedDoltProcessInspection{}, err
	}
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		return managedDoltProcessInspection{}, err
	}
	info := inspectManagedDoltProcessWithLayout(layout, port, true)
	return info, info.OwnershipErr
}

func inspectManagedDoltProcessWithLayout(layout managedDoltRuntimeLayout, port string, removeStalePIDFile bool) managedDoltProcessInspection {
	info := managedDoltProcessInspection{}
	info.ManagedPID, info.ManagedSource = findManagedDoltPIDWithOptions(layout, port, removeStalePIDFile)
	if info.ManagedPID > 0 {
		var err error
		info.ManagedOwned, info.ManagedDeletedInodes, err = inspectManagedDoltOwnership(info.ManagedPID, layout)
		info.OwnershipErr = errors.Join(info.OwnershipErr, err)
	}
	info.PortHolderPID = findPortHolderPID(port, info.ManagedPID)
	if info.PortHolderPID > 0 {
		var err error
		info.PortHolderOwned, info.PortHolderDeletedInodes, err = inspectManagedDoltOwnership(info.PortHolderPID, layout)
		info.OwnershipErr = errors.Join(info.OwnershipErr, err)
	}
	return info
}

func findManagedDoltPID(layout managedDoltRuntimeLayout, port string) (int, string) {
	return findManagedDoltPIDWithOptions(layout, port, true)
}

func findManagedDoltPIDWithOptions(layout managedDoltRuntimeLayout, port string, removeStalePIDFile bool) (int, string) {
	if pid := managedPIDFromPIDFileWithOptions(layout.PIDFile, removeStalePIDFile); pid > 0 {
		return pid, "pid-file"
	}
	if pid := findPortHolderPID(port); pid > 0 {
		return pid, "port-holder"
	}
	if pid := managedPIDFromPSByConfig(layout.ConfigFile); pid > 0 {
		return pid, "config"
	}
	if pid := managedPIDFromPSByDataDir(layout.DataDir); pid > 0 {
		return pid, "data-dir"
	}
	return 0, ""
}

func managedPIDFromPIDFileWithOptions(pidFile string, removeStale bool) int {
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || !pidAlive(pid) {
		if removeStale {
			_ = os.Remove(pidFile)
		}
		return 0
	}
	return pid
}

// findPortHolderPID returns the PID listening on port. candidates are PIDs the
// caller expects to own it (e.g. the PID recorded in runtime state); on Linux
// they are checked first so the common "is it still ours" answer costs one
// /proc/<pid>/fd read instead of a walk of every process. Hosts without
// /proc/net (darwin) fall back to lsof.
func findPortHolderPID(port string, candidates ...int) int {
	pid, _ := findPortHolder(port, candidates...)
	return pid
}

// findPortHolder is findPortHolderPID that also says when the lookup could not
// answer: pid 0 with a nil error means no holder was found, pid 0 with an error
// means the holder is unknown.
func findPortHolder(port string, candidates ...int) (int, error) {
	port = strings.TrimSpace(port)
	if port == "" {
		return 0, nil
	}
	portNum, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return 0, nil
	}
	pid, checked := pidutil.ListenerPID(int(portNum), candidates...)
	if !checked {
		return findPortHolderPIDFromLsof(port)
	}
	if pid > 0 || len(candidates) == 0 {
		return pid, nil
	}
	inodes, _ := pidutil.ListeningSocketInodes(int(portNum))
	return 0, procPortOwnerUnknown(candidates[0], inodes, pidutil.ProcessHoldsSocket)
}

// procPortOwnerUnknown is for a port whose /proc lookup named no holder. It
// returns an error when a socket is listening but pid's descriptors cannot be
// read, so pid may be the holder.
func procPortOwnerUnknown(pid int, inodes map[string]struct{}, holds func(int, map[string]struct{}) (bool, error)) error {
	if len(inodes) == 0 {
		return nil
	}
	_, err := holds(pid, inodes)
	return err
}

// portOwnerLsofFn runs lsof for findPortHolderPIDFromLsof. Tests replace it to
// produce runs that do not complete.
var portOwnerLsofFn = lsofOutput

// findPortHolderPIDFromLsof asks lsof for port's listener. pid 0 with an error
// means a run did not complete, so the holder is unknown rather than nobody.
func findPortHolderPIDFromLsof(port string) (int, error) {
	out, err := portOwnerLsofFn("-nP", "-iTCP:"+port, "-sTCP:LISTEN", "-t")
	if err == nil {
		if pid := pidFromLsofPIDList(string(out)); pid > 0 {
			return pid, nil
		}
	}
	incomplete := lsofRunError(err)

	out, err = portOwnerLsofFn("-nP", "-iTCP:"+port, "-sTCP:LISTEN")
	if err == nil {
		if pid := pidFromPlainPortLsofOutput(string(out), port); pid > 0 {
			return pid, nil
		}
	}
	return 0, errors.Join(incomplete, lsofRunError(err))
}

// lsofRunError returns err when the lsof run did not complete: not on PATH,
// failed to start, cut off by the deadline, or killed by a signal. A normal
// exit of any status is a complete answer (lsof exits 1 when it finds nothing).
func lsofRunError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var exit interface{ ExitCode() int }
	if errors.As(err, &exit) && exit.ExitCode() >= 0 {
		return nil
	}
	return err
}

func pidFromLsofPIDList(output string) int {
	for _, field := range strings.Fields(output) {
		pid, err := strconv.Atoi(field)
		if err == nil && pidAlive(pid) {
			return pid
		}
	}
	return 0
}

func pidFromPlainPortLsofOutput(output, port string) int {
	portSuffix := ":" + strings.TrimSpace(port)
	for _, line := range strings.Split(output, "\n") {
		if !strings.Contains(line, portSuffix) || !strings.Contains(line, "(LISTEN)") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[1])
		if err == nil && pidAlive(pid) {
			return pid
		}
	}
	return 0
}

func cwdFromFormattedLsofOutput(output string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "n") {
			path := normalizeLsofReportedPath(strings.TrimPrefix(line, "n"))
			if path != "" {
				return path, true
			}
		}
	}
	return "", false
}

func cwdFromPlainLsofOutput(output string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 9 || fields[3] != "cwd" {
			continue
		}
		path := plainLsofPath(fields)
		if path != "" {
			return path, true
		}
	}
	return "", false
}

func deletedDataInodeTargetsFromFormattedLsofOutput(output string) []string {
	var targets []string
	var currentName string
	currentDeleted := false
	flush := func() {
		if currentName != "" && currentDeleted {
			targets = append(targets, currentName)
		}
		currentName = ""
		currentDeleted = false
	}

	for _, line := range strings.Split(output, "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'f':
			flush()
		case 'k':
			links := strings.TrimSpace(strings.TrimPrefix(line, "k"))
			if links == "0" {
				currentDeleted = true
			}
		case 'n':
			if currentName != "" {
				flush()
			}
			target := strings.TrimSpace(strings.TrimPrefix(line, "n"))
			if strings.Contains(target, " (deleted)") {
				currentDeleted = true
				target = strings.TrimSuffix(target, " (deleted)")
			}
			currentName = normalizeLsofReportedPath(target)
		}
	}
	flush()
	return targets
}

func deletedDataInodeTargetsFromPlainLsofOutput(output string) []string {
	var targets []string
	for _, line := range strings.Split(output, "\n") {
		if !strings.Contains(line, " (deleted)") {
			continue
		}
		fields := strings.Fields(strings.TrimSuffix(line, " (deleted)"))
		target := plainLsofPath(fields)
		if target != "" {
			targets = append(targets, target)
		}
	}
	return targets
}

func plainLsofPath(fields []string) string {
	if len(fields) < 9 {
		return ""
	}
	return normalizeLsofReportedPath(strings.Join(fields[8:], " "))
}

func normalizeLsofReportedPath(path string) string {
	path = filepath.Clean(strings.TrimSpace(path))
	switch {
	case path == "/private/tmp":
		return "/tmp"
	case strings.HasPrefix(path, "/private/tmp/"):
		return "/tmp/" + strings.TrimPrefix(path, "/private/tmp/")
	case path == "/private/var":
		return "/var"
	case strings.HasPrefix(path, "/private/var/"):
		return "/var/" + strings.TrimPrefix(path, "/private/var/")
	default:
		return path
	}
}

func processCWDFromLsof(pid int) (string, bool) {
	if _, err := exec.LookPath("lsof"); err != nil {
		return "", false
	}
	out, err := lsofOutput("-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn")
	if err == nil {
		if cwd, ok := cwdFromFormattedLsofOutput(string(out)); ok {
			return cwd, true
		}
	}
	out, err = lsofOutput("-a", "-p", strconv.Itoa(pid), "-d", "cwd")
	if err != nil {
		return "", false
	}
	return cwdFromPlainLsofOutput(string(out))
}

func benignManagedDeletedInodeTarget(target string) bool {
	clean := filepath.Clean(strings.TrimSpace(target))
	return strings.HasSuffix(clean, string(filepath.Separator)+".dolt"+string(filepath.Separator)+"noms"+string(filepath.Separator)+"LOCK")
}

func processHasDeletedDataInodes(pid int, dataDir string) bool {
	if pid <= 0 {
		return false
	}
	if cwd, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "cwd")); err == nil && strings.HasSuffix(cwd, " (deleted)") {
		return true
	}
	fdDir := filepath.Join("/proc", strconv.Itoa(pid), "fd")
	entries, err := os.ReadDir(fdDir)
	if err == nil {
		for _, entry := range entries {
			target, readErr := os.Readlink(filepath.Join(fdDir, entry.Name()))
			if readErr != nil || !strings.Contains(target, " (deleted)") {
				continue
			}
			cleanTarget := strings.TrimSuffix(target, " (deleted)")
			if pathWithinOrSame(cleanTarget, dataDir) {
				if benignManagedDeletedInodeTarget(cleanTarget) {
					continue
				}
				return true
			}
		}
		return false
	}
	for _, target := range deletedDataInodeTargetsFromLsof(pid) {
		if pathWithinOrSame(target, dataDir) {
			if benignManagedDeletedInodeTarget(target) {
				continue
			}
			return true
		}
	}
	return false
}

func pathWithinOrSame(path, root string) bool {
	path = normalizePathForCompare(strings.TrimSpace(strings.TrimSuffix(path, " (deleted)")))
	root = normalizePathForCompare(strings.TrimSpace(root))
	if path == "" || root == "" {
		return false
	}
	return path == root || strings.HasPrefix(path, root+string(filepath.Separator))
}

func deletedDataInodeTargetsFromLsof(pid int) []string {
	if _, err := exec.LookPath("lsof"); err != nil {
		return nil
	}
	targets := deletedDataInodeTargetsFromFormattedLsof(pid)
	if len(targets) > 0 {
		return targets
	}
	out, err := lsofOutput("-p", strconv.Itoa(pid))
	if err != nil {
		return nil
	}
	return deletedDataInodeTargetsFromPlainLsofOutput(string(out))
}

func deletedDataInodeTargetsFromFormattedLsof(pid int) []string {
	out, err := lsofOutput("-a", "-p", strconv.Itoa(pid), "+L1", "-Fnk")
	if err != nil {
		return nil
	}
	return deletedDataInodeTargetsFromFormattedLsofOutput(string(out))
}

func lsofOutput(args ...string) ([]byte, error) {
	return lsofOutputWithTimeout(lsofCommandTimeout, args...)
}

// lsofOutputWithTimeout runs lsof under the given deadline with the hardening
// every caller needs: a WaitDelay so a child holding the pipes open cannot
// outlive the deadline, and a cancel that kills the whole process group rather
// than the direct child alone.
//
// A deadline hit is reported as an error wrapping context.DeadlineExceeded so
// callers can distinguish a truncated listing from a complete one; whatever lsof
// buffered before the kill is still returned alongside it.
func lsofOutputWithTimeout(timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "lsof", args...)
	cmd.WaitDelay = 100 * time.Millisecond
	processgroup.StartCommandInNewGroup(cmd)
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Force-kill the whole group, matching the immediate SIGKILL this
		// cancel has always sent: the deadline has passed and a probe holding
		// the output pipes open would otherwise outlive it.
		return processgroup.KillCommandGroup(cmd, 0, processgroup.Options{})
	}
	out, err := cmd.Output()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return out, fmt.Errorf("lsof: %w", ctxErr)
	}
	return out, err
}

func processHasDeletedDataInodesWithin(pid int, dataDir string, timeout time.Duration) bool {
	if processHasDeletedDataInodes(pid, dataDir) {
		return true
	}
	if timeout <= 0 {
		return false
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		if processHasDeletedDataInodes(pid, dataDir) {
			return true
		}
	}
	return false
}

func managedPIDFromPSByConfig(configFile string) int {
	for _, line := range doltPSLines() {
		if !strings.Contains(line, "dolt sql-server") {
			continue
		}
		if !strings.Contains(line, "--config") || !strings.Contains(line, configFile) {
			continue
		}
		if pid := psLinePID(line); pid > 0 {
			return pid
		}
	}
	return 0
}

func managedPIDFromPSByDataDir(dataDir string) int {
	base := filepath.Base(dataDir)
	if base == "." || base == string(filepath.Separator) || base == "" {
		return 0
	}
	for _, line := range doltPSLines() {
		if !strings.Contains(line, "dolt sql-server") {
			continue
		}
		if !strings.Contains(line, "--data-dir") || !strings.Contains(line, base) {
			continue
		}
		if pid := psLinePID(line); pid > 0 {
			return pid
		}
	}
	return 0
}

func doltPSLines() []string {
	out, err := exec.Command("ps", "ax", "-o", "pid,args").Output()
	if err != nil {
		return nil
	}
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	lines := make([]string, 0, 16)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return lines
}

func psLinePID(line string) int {
	fields := strings.Fields(strings.TrimSpace(line))
	if len(fields) == 0 {
		return 0
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || !pidAlive(pid) {
		return 0
	}
	return pid
}

func inspectManagedDoltOwnership(pid int, layout managedDoltRuntimeLayout) (bool, bool, error) {
	if pid <= 0 {
		return false, false, nil
	}

	stateDir := strings.TrimSpace(loadDoltRuntimeStateDataDir(layout.StateFile))
	if stateDir != "" && !samePath(stateDir, layout.DataDir) {
		return false, processHasDeletedDataInodes(pid, layout.DataDir), nil
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		owned, err := managedDoltProcessOwnedWithStateDir(pid, layout, stateDir)
		deleted := processHasDeletedDataInodes(pid, layout.DataDir)
		if err != nil {
			return false, deleted, err
		}
		if owned || deleted || !pidAlive(pid) || time.Now().After(deadline) {
			return owned, deleted, nil
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// managedDoltProcessOwnedWithStateDir reports whether pid is this city's
// managed Dolt server.
//
// A non-nil error means the process's arguments could not be read, so ownership
// is undecided. It is returned rather than folded into a false so a caller
// about to kill the process, or about to erase the record of it, can tell the
// two apart.
func managedDoltProcessOwnedWithStateDir(pid int, layout managedDoltRuntimeLayout, stateDir string) (bool, error) {
	if pid <= 0 {
		return false, nil
	}
	if stateDir != "" && !samePath(stateDir, layout.DataDir) {
		return false, nil
	}

	procArgs, err := processArgs(pid)
	if err != nil {
		// A process that exited between the liveness check and this read is
		// simply gone, and reporting it as not-owned is correct.
		if !pidAlive(pid) {
			return false, nil
		}
		return false, fmt.Errorf("%w: reading arguments of live pid %d: %w", errManagedDoltIdentityUnavailable, pid, err)
	}
	switch {
	case containsProcessConfig(procArgs, layout.ConfigFile):
		return true, nil
	case hasOtherProcessConfig(procArgs):
		return false, nil
	case processDataDirMatches(procArgs, layout.DataDir):
		return true, nil
	case processCWDMatches(pid, layout.DataDir):
		return true, nil
	default:
		return false, nil
	}
}

func loadDoltRuntimeStateDataDir(path string) string {
	state, err := readDoltRuntimeStateFile(path)
	if err != nil {
		return ""
	}
	return state.DataDir
}

func processArgs(pid int) (string, error) {
	if args, err := processArgsFromProc(pid); err == nil && args != "" {
		return args, nil
	}
	return processArgsFromPS(pid, processArgsPSTimeout)
}

func processArgsFromProc(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("invalid pid %d", pid)
	}
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return "", err
	}
	args := strings.TrimSpace(strings.ReplaceAll(string(data), "\x00", " "))
	if args == "" {
		return "", fmt.Errorf("empty cmdline for pid %d", pid)
	}
	return args, nil
}

func processArgsFromPS(pid int, timeout time.Duration) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("invalid pid %d", pid)
	}
	if timeout <= 0 {
		timeout = processArgsPSTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid), "-o", "args=")
	cmd.WaitDelay = 100 * time.Millisecond
	processgroup.StartCommandInNewGroup(cmd)
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Force-kill the whole group, matching the immediate SIGKILL this
		// cancel has always sent: the deadline has passed and a probe holding
		// the output pipes open would otherwise outlive it.
		return processgroup.KillCommandGroup(cmd, 0, processgroup.Options{})
	}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("ps args for pid %d: %w", pid, ctx.Err())
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func containsProcessConfig(args, configFile string) bool {
	return strings.Contains(args, "--config "+configFile) || strings.Contains(args, "--config="+configFile)
}

func hasOtherProcessConfig(args string) bool {
	return strings.Contains(args, "--config")
}

func processDataDirMatches(args, dataDir string) bool {
	index := strings.Index(args, "--data-dir")
	if index < 0 {
		return false
	}
	value := extractFlagValue(args[index:], "--data-dir")
	if value == "" {
		return false
	}
	return samePath(value, dataDir)
}

func extractFlagValue(args, flag string) string {
	fields := strings.Fields(args)
	for i := 0; i < len(fields); i++ {
		field := fields[i]
		if field == flag {
			if i+1 < len(fields) {
				return strings.TrimSpace(fields[i+1])
			}
			return ""
		}
		prefix := flag + "="
		if strings.HasPrefix(field, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(field, prefix))
		}
	}
	return ""
}

func processCWDMatches(pid int, dataDir string) bool {
	cwd, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "cwd"))
	if err == nil {
		return samePath(cwd, dataDir)
	}
	cwd, ok := processCWDFromLsof(pid)
	return ok && samePath(cwd, dataDir)
}

func doltProcessInspectionFields(info managedDoltProcessInspection) []string {
	return []string{
		fmt.Sprintf("managed_pid\t%d", info.ManagedPID),
		"managed_source\t" + info.ManagedSource,
		fmt.Sprintf("managed_owned\t%t", info.ManagedOwned),
		fmt.Sprintf("managed_deleted_inodes\t%t", info.ManagedDeletedInodes),
		fmt.Sprintf("port_holder_pid\t%d", info.PortHolderPID),
		fmt.Sprintf("port_holder_owned\t%t", info.PortHolderOwned),
		fmt.Sprintf("port_holder_deleted_inodes\t%t", info.PortHolderDeletedInodes),
	}
}

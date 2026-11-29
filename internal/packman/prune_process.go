package packman

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// UninspectedProcesses identifies processes whose other-UID permission denials
// prevented complete inspection. UIDs are sorted and unique.
type UninspectedProcesses struct {
	Count int   `json:"count"`
	UIDs  []int `json:"uids"`
}

type processSnapshot struct {
	inspectOverride func(string) (bool, string, error)
	targets         map[string]string
	incomplete      error
	uninspected     UninspectedProcesses
}

type procOps struct {
	uid      int
	owner    func(string) (int, error)
	readlink func(string) (string, error)
	readDir  func(string) ([]os.DirEntry, error)
	open     func(string) (*os.File, error)
}

func inspectCacheSnapshot(root string) processSnapshot {
	if runtime.GOOS != "linux" {
		return processSnapshot{incomplete: fmt.Errorf("live-use inspection is unavailable on %s; retaining candidate", runtime.GOOS), uninspected: UninspectedProcesses{UIDs: []int{}}}
	}
	return scanProc("/proc", root, procOps{uid: os.Geteuid(), owner: processOwner, readlink: os.Readlink})
}

func canonicalPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

func pathWithin(root, path string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimRight(root, string(os.PathSeparator))+string(os.PathSeparator))
}

// scanProc records a single snapshot of paths under the canonical cache root.
// The kernel has already resolved proc link and maps targets via d_path.
func scanProc(procRoot, root string, ops procOps) processSnapshot {
	s := processSnapshot{targets: map[string]string{}, uninspected: UninspectedProcesses{UIDs: []int{}}}
	canonical, err := canonicalPath(root)
	if err != nil {
		s.incomplete = fmt.Errorf("resolving cache root %q: %w", root, err)
		return s
	}
	if ops.readDir == nil {
		ops.readDir = os.ReadDir
	}
	if ops.open == nil {
		ops.open = os.Open
	}
	processes, err := ops.readDir(procRoot)
	if err != nil {
		s.incomplete = fmt.Errorf("reading processes: %w", err)
		return s
	}
	uids := map[int]bool{}
	for _, process := range processes {
		if _, err := strconv.Atoi(process.Name()); err != nil || !process.IsDir() {
			continue
		}
		pid := filepath.Join(procRoot, process.Name())
		var denied bool
		var owner int
		var ownerKnown bool
		recordError := func(path string, err error) {
			if err == nil || os.IsNotExist(err) {
				return
			}
			if ops.uid != 0 && errors.Is(err, os.ErrPermission) {
				if !ownerKnown {
					var ownerErr error
					owner, ownerErr = ops.owner(pid)
					if ownerErr == nil {
						ownerKnown = true
					} else {
						if os.IsNotExist(ownerErr) {
							return
						}
						if s.incomplete == nil {
							s.incomplete = fmt.Errorf("reading owner of %s: %w", pid, ownerErr)
						}
						return
					}
				}
				if owner != ops.uid {
					denied = true
					return
				}
			}
			if s.incomplete == nil {
				s.incomplete = fmt.Errorf("reading %s: %w", path, err)
			}
		}
		recordTarget := func(path, target string) {
			target = strings.TrimSuffix(target, " (deleted)")
			if filepath.IsAbs(target) {
				target = filepath.Clean(target)
				if pathWithin(canonical, target) {
					cause := path + " -> " + target
					for p := target; pathWithin(canonical, p); p = filepath.Dir(p) {
						s.targets[p] = cause
						if p == canonical {
							break
						}
					}
				}
			}
		}
		cwd := filepath.Join(pid, "cwd")
		target, err := ops.readlink(cwd)
		if err == nil {
			recordTarget(cwd, target)
		} else {
			recordError(cwd, err)
		}
		fdDir := filepath.Join(pid, "fd")
		fds, err := ops.readDir(fdDir)
		recordError(fdDir, err)
		for _, fd := range fds {
			path := filepath.Join(fdDir, fd.Name())
			target, err := ops.readlink(path)
			if err == nil {
				recordTarget(path, target)
			} else {
				recordError(path, err)
			}
		}
		mapsPath := filepath.Join(pid, "maps")
		maps, err := ops.open(mapsPath)
		if err != nil {
			recordError(mapsPath, err)
		} else {
			scanner := bufio.NewScanner(maps)
			for scanner.Scan() {
				line := scanner.Text()
				if len(strings.Fields(line)) < 5 {
					if s.incomplete == nil {
						s.incomplete = fmt.Errorf("reading %s: incomplete mapping record", mapsPath)
					}
					continue
				}
				for i := 0; i < 5; i++ {
					line = strings.TrimLeft(line, " \t")
					index := strings.IndexAny(line, " \t")
					if index < 0 {
						line = ""
						break
					}
					line = line[index:]
				}
				recordTarget(mapsPath, strings.ReplaceAll(strings.TrimLeft(line, " \t"), `\012`, "\n"))
			}
			recordError(mapsPath, scanner.Err())
			_ = maps.Close()
		}
		if denied {
			s.uninspected.Count++
			uids[owner] = true
		}
	}
	for uid := range uids {
		s.uninspected.UIDs = append(s.uninspected.UIDs, uid)
	}
	sort.Ints(s.uninspected.UIDs)
	return s
}

func (s processSnapshot) inspect(candidate string) (bool, string, error) {
	if s.inspectOverride != nil {
		return s.inspectOverride(candidate)
	}
	canonical, err := canonicalPath(candidate)
	if err != nil {
		return false, "", fmt.Errorf("resolving candidate %q: %w", candidate, err)
	}
	if cause, ok := s.targets[canonical]; ok {
		return true, cause, nil
	}
	return false, "", s.incomplete
}

// inspectProcUse supports the focused proc fixtures.
func inspectProcUse(procRoot, candidate string) (bool, string, error) {
	s := scanProc(procRoot, filepath.Dir(candidate), procOps{uid: os.Geteuid(), owner: processOwner, readlink: os.Readlink})
	return s.inspect(candidate)
}

func inspectCacheUsePlatform(platform, candidate string) (bool, string, error) {
	if platform != "linux" {
		return false, "", fmt.Errorf("live-use inspection is unavailable on %s; retaining candidate", platform)
	}
	return inspectProcUse("/proc", candidate)
}

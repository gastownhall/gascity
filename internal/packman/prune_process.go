package packman

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func inspectCacheUse(candidate string) (bool, string, error) {
	return inspectCacheUsePlatform(runtime.GOOS, candidate)
}

func inspectCacheUsePlatform(platform, candidate string) (bool, string, error) {
	if platform != "linux" {
		return false, "", fmt.Errorf("live-use inspection is unavailable on %s; retaining candidate", platform)
	}
	return inspectProcUse("/proc", candidate)
}

// inspectProcUse examines cwd, descriptors and mappings for every visible PID.
// Disappearing processes/descriptors are normal; other read failures refuse
// deletion. A definite use takes precedence over an incomplete inspection.
func inspectProcUse(procRoot, candidate string) (bool, string, error) {
	canonical, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return false, "", fmt.Errorf("resolving candidate %q: %w", candidate, err)
	}
	canonical, err = filepath.Abs(canonical)
	if err != nil {
		return false, "", err
	}
	processes, err := os.ReadDir(procRoot)
	if err != nil {
		return false, "", fmt.Errorf("reading processes: %w", err)
	}
	var incomplete error
	for _, process := range processes {
		if _, err := strconv.Atoi(process.Name()); err != nil || !process.IsDir() {
			continue
		}
		pid := filepath.Join(procRoot, process.Name())
		used, cause, err := inspectProcess(pid, canonical)
		if used {
			return true, cause, nil
		}
		if err != nil && incomplete == nil {
			incomplete = err
		}
	}
	return false, "", incomplete
}

func inspectProcess(pid, candidate string) (bool, string, error) {
	var incomplete error
	check := func(path, target string) (bool, string) {
		used, err := processPathWithin(candidate, target)
		if err != nil && incomplete == nil {
			incomplete = fmt.Errorf("resolving %s target %q: %w", path, target, err)
		}
		return used, path + " -> " + target
	}
	cwd := filepath.Join(pid, "cwd")
	target, err := os.Readlink(cwd)
	if err == nil {
		if used, cause := check(cwd, target); used {
			return true, cause, nil
		}
	} else if !os.IsNotExist(err) {
		incomplete = fmt.Errorf("reading %s: %w", cwd, err)
	}
	fdDir := filepath.Join(pid, "fd")
	fds, err := os.ReadDir(fdDir)
	if err != nil && !os.IsNotExist(err) && incomplete == nil {
		incomplete = fmt.Errorf("reading %s: %w", fdDir, err)
	}
	for _, fd := range fds {
		path := filepath.Join(fdDir, fd.Name())
		target, err := os.Readlink(path)
		if err != nil {
			if !os.IsNotExist(err) && incomplete == nil {
				incomplete = fmt.Errorf("reading %s: %w", path, err)
			}
			continue
		}
		if used, cause := check(path, target); used {
			return true, cause, nil
		}
	}
	mapsPath := filepath.Join(pid, "maps")
	maps, err := os.Open(mapsPath)
	if err != nil {
		if !os.IsNotExist(err) && incomplete == nil {
			incomplete = fmt.Errorf("reading %s: %w", mapsPath, err)
		}
		return false, "", incomplete
	}
	defer maps.Close() //nolint:errcheck
	scanner := bufio.NewScanner(maps)
	for scanner.Scan() {
		line := scanner.Text()
		if len(strings.Fields(line)) < 5 {
			if incomplete == nil {
				incomplete = fmt.Errorf("reading %s: incomplete mapping record", mapsPath)
			}
			continue
		}
		// Skip the five fixed columns while retaining spaces in the pathname.
		for i := 0; i < 5; i++ {
			line = strings.TrimLeft(line, " \t")
			index := strings.IndexAny(line, " \t")
			if index < 0 {
				line = ""
				break
			}
			line = line[index:]
		}
		target := strings.ReplaceAll(strings.TrimLeft(line, " \t"), `\012`, "\n")
		if used, cause := check(mapsPath, target); used {
			return true, cause, nil
		}
	}
	if err := scanner.Err(); err != nil && incomplete == nil {
		incomplete = fmt.Errorf("reading %s: %w", mapsPath, err)
	}
	return false, "", incomplete
}

func processPathWithin(candidate, target string) (bool, error) {
	target = strings.TrimSuffix(target, " (deleted)")
	if !filepath.IsAbs(target) {
		return false, nil
	} // sockets, pipes and anonymous maps
	// Deleted files cannot be EvalSymlinks'd in full. Resolve the nearest extant
	// ancestor, then append the vanished suffix before comparing boundaries.
	path := filepath.Clean(target)
	var suffix []string
	for {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			rel, err := filepath.Rel(candidate, resolved)
			return err == nil && (rel == "." || (!filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))), err
		}
		if !os.IsNotExist(err) {
			return false, err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false, err
		}
		suffix = append(suffix, filepath.Base(path))
		path = parent
	}
}

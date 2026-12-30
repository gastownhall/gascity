package git

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// gitVersionPattern splits a git version into major, minor, patch and suffix
// (".windows.1", "-rc1.windows.1").
var gitVersionPattern = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)([-.].*)?$`)

// releaseCandidateSuffix matches the suffix of a release candidate, in both
// the tag ("-rc1") and the `git version` (".rc1") spelling.
var releaseCandidateSuffix = regexp.MustCompile(`^[-.]rc\d`)

// CheckWorktreeRemoveKeepsJunctionTargets returns nil when the installed git
// is known to leave the files behind a Windows directory junction alone while
// it removes a worktree, which Git for Windows does from 2.54.0 on. Older
// versions follow the junction and delete its target's contents. A git that is
// missing, does not answer before ctx is done, or reports a version that
// cannot be read is an error too.
func CheckWorktreeRemoveKeepsJunctionTargets(ctx context.Context) error {
	out, err := New("").runCtx(ctx, "version")
	if err != nil {
		return junctionSafetyError(fmt.Errorf("the Git version is unknown: %w", err))
	}
	if err := checkJunctionSafeVersion(out); err != nil {
		return junctionSafetyError(err)
	}
	return nil
}

// junctionSafetyError adds the danger and the remedies to reason.
func junctionSafetyError(reason error) error {
	return fmt.Errorf("%w; Git older than 2.54.0 deletes the files behind a directory junction when it removes a worktree; install Git for Windows 2.54.0 or later, enable Developer Mode, or run gc in an elevated shell", reason)
}

// checkJunctionSafeVersion parses `git version` output and refuses anything
// before the 2.54.0 release, its release candidates included.
func checkJunctionSafeVersion(output string) error {
	unknown := fmt.Errorf("the Git version is unknown: cannot read %q", strings.TrimSpace(output))
	rest, ok := strings.CutPrefix(strings.TrimSpace(output), "git version ")
	fields := strings.Fields(rest)
	if !ok || len(fields) == 0 {
		return unknown
	}
	match := gitVersionPattern.FindStringSubmatch(fields[0])
	if match == nil {
		return unknown
	}
	var version [3]int
	for i := range version {
		n, err := strconv.Atoi(match[i+1])
		if err != nil {
			return unknown
		}
		version[i] = n
	}
	major, minor, patch := version[0], version[1], version[2]
	tooOld := major < 2 || (major == 2 && minor < 54)
	candidate := major == 2 && minor == 54 && patch == 0 && releaseCandidateSuffix.MatchString(match[4])
	if tooOld || candidate {
		return fmt.Errorf("found Git %s", fields[0])
	}
	return nil
}

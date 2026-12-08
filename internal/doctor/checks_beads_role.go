package doctor

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// BeadsRoleCheck verifies that beads.role resolves to a non-blank value in the
// git config bd will see: the effective config as read from the city
// directory, so values pulled in through include.path or includeIf
// (including gitdir/onbranch/hasconfig:remote conditions) count. A plain
// "git config --global" read ignores includes and cannot evaluate those
// conditions, so it is not used for reads. Writes still target global config.
// bd exits non-zero with "beads.role not configured" (gastownhall/beads#2950)
// when this key is absent, causing the config-set calls in gc-beads-bd's
// op_init to fail silently (they use || true). The silent failures leave
// issue_prefix and types.custom unset in the Dolt database, making every
// subsequent bd-create call fail with "database not initialized".
type BeadsRoleCheck struct{}

// Name returns the check identifier.
func (c *BeadsRoleCheck) Name() string { return "beads-role" }

// runGit runs git in dir (the current directory when empty) and returns
// stdout. A failure carries git's stderr text and wraps the *exec.ExitError.
func runGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return string(out), fmt.Errorf("%s: %w", msg, err)
		}
		return string(out), err
	}
	return string(out), nil
}

func cityDir(ctx *CheckContext) string {
	if ctx == nil {
		return ""
	}
	return ctx.CityPath
}

// readRole reads beads.role from the effective config, run from the city
// directory so conditional includes resolve as they do for bd. found is false
// only when git reports the key missing (exit status 1); every other failure,
// such as a malformed config file, is returned as err.
func readRole(ctx *CheckContext) (role string, found bool, err error) {
	out, err := runGit(cityDir(ctx), "config", "--includes", "--get", "beads.role")
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("reading beads.role: %w", err)
	}
	return strings.TrimSpace(out), true, nil
}

// blankRoleMessage says where the blank beads.role value is set, when git can
// tell. Writing global config cannot fix a blank set in a higher-priority
// scope, so callers report this instead of writing.
func blankRoleMessage(ctx *CheckContext) string {
	where := "unknown location"
	if origin, _, err := roleOrigin(ctx, "--includes"); err == nil {
		where = origin
	}
	return fmt.Sprintf("beads.role is blank in git config (%s)", where)
}

// roleOrigin reads beads.role with --show-origin from the city directory,
// using scope to select the effective config ("--includes") or the global
// file's own entries ("--global"). It returns the origin and trimmed value.
func roleOrigin(ctx *CheckContext, scope string) (origin, value string, err error) {
	out, err := runGit(cityDir(ctx), "config", scope, "--show-origin", "--get", "beads.role")
	if err != nil {
		return "", "", err
	}
	origin, value, _ = strings.Cut(strings.TrimRight(out, "\r\n"), "\t")
	return origin, strings.TrimSpace(value), nil
}

// Run checks that beads.role is set in the effective git config.
func (c *BeadsRoleCheck) Run(ctx *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name(), Status: StatusError}
	role, found, err := readRole(ctx)
	switch {
	case err != nil:
		r.Message = err.Error()
		r.FixHint = "fix the git configuration error above"
	case !found:
		r.Message = "beads.role not set in git config"
		r.FixHint = "run: git config --global beads.role maintainer"
	case role == "":
		r.Message = blankRoleMessage(ctx)
		r.FixHint = "set beads.role to a non-blank value in that file"
	default:
		r.Status = StatusOK
		r.Message = fmt.Sprintf("beads.role = %q", role)
	}
	return r
}

// CanFix returns true — the missing role can be set automatically.
func (c *BeadsRoleCheck) CanFix() bool { return true }

// Fix sets beads.role to "maintainer" in global git config only when the key
// is absent from the effective config. An existing value is left unchanged
// and a read failure is returned without writing. A blank effective value is
// repaired only when the effective blank originates from the global file's
// own direct entry (the repair Fix has always made); a blank set anywhere
// else is returned as an error without writing, since a global write would
// not repair it.
func (c *BeadsRoleCheck) Fix(ctx *CheckContext) error {
	role, found, err := readRole(ctx)
	if err != nil {
		return err
	}
	if found && role != "" {
		return nil
	}
	if found {
		// Repair only when the effective blank comes from the global file's
		// own entry; a blank global value overridden by another blank (repo
		// config or an included file) would not be fixed by this write.
		effOrigin, _, eerr := roleOrigin(ctx, "--includes")
		globOrigin, direct, gerr := roleOrigin(ctx, "--global")
		if eerr != nil || gerr != nil || direct != "" || effOrigin != globOrigin {
			return errors.New(blankRoleMessage(ctx))
		}
	}
	if _, err := runGit("", "config", "--global", "beads.role", "maintainer"); err != nil {
		return fmt.Errorf("setting beads.role: %w", err)
	}
	if found { // blank repaired in global; confirm it is effective now
		if role, _, err = readRole(ctx); err != nil {
			return err
		}
		if role == "" {
			return errors.New(blankRoleMessage(ctx))
		}
	}
	return nil
}

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/gastownhall/gascity/internal/bdflags"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

// bdListPlaneFlag is the `bd list` flag that admits bd's wisp plane. Under
// bd_compatibility = "bd-1.0.5" the work query's `bd list` crash-recovery read
// passes it, because bd-1.0.5 keeps workflow beads on that plane: without it a
// session cannot find work it has already claimed. A bd whose `bd list`
// rejects the flag fails that read, and with it the whole work query.
//
// OSS bd first takes the flag on `bd list` in v1.3.1, one release above gc's
// bd floor (bdMinVersion), while the Enterprise builds that report 1.3.0
// already carry it. A version line cannot tell those apart, so gc asks bd's
// own help (bdListTakesPlaneFlag) instead.
const bdListPlaneFlag = "--include-ephemeral"

// bdListPlaneFlagRequirement names the requirement in gc start's report of
// missing dependencies.
func bdListPlaneFlagRequirement() string {
	return `bd with "bd list ` + bdListPlaneFlag + `" (needed by bd_compatibility = "bd-1.0.5")`
}

// bdListPlaneFlagFixHint is the remedy for a bd-1.0.5 city whose bd lacks
// the flag.
const bdListPlaneFlagFixHint = `https://github.com/gastownhall/beads/releases (bd v1.3.1 or newer), or set [beads] bd_compatibility = "bd-1.0.4"`

// workQueryListsBdWispPlane reports whether work queries generated for cfg
// pass bdListPlaneFlag to `bd list`. It asks the predicate the generator asks
// (config.QueryTopology includes the plane exactly when the city's beads
// config uses bd-1.0.5 ready semantics), so the requirement cannot drift from
// the read that needs it. Only a single-store city's work query passes the
// flag: a split city's sessions read their claims through gc ready, which
// passes none. Telling the two shapes apart takes the city's storage routes
// (cityQueryTopology), which these dependency checks do not open, so they
// hold every bd-1.0.5 city to the flag.
func workQueryListsBdWispPlane(cfg *config.City) bool {
	return cfg != nil && cfg.Beads.UsesBD105ReadySemantics()
}

// initRunBdListHelp runs `<binary> list --help` and returns its standard
// output. Tests can override this.
var initRunBdListHelp = func(binary string) (string, error) {
	var out []byte
	err := runInitProbeWithRetry(context.Background(), binary+" list --help", func(ctx context.Context) error {
		cmd := initRunVersionCommandContext(ctx, binary, "list", "--help")
		cmd.WaitDelay = initProbeWaitDelay
		var runErr error
		out, runErr = cmd.Output()
		return runErr
	})
	return string(out), err
}

// bdHelpFlagLineRE matches a pflag help line that declares bdListPlaneFlag:
// "  -x, --name ..." or "      --name ...". Anchoring on the declaration
// keeps a mention of the flag in another flag's usage text from counting.
var bdHelpFlagLineRE = regexp.MustCompile(`^\s*(?:-[A-Za-z0-9], )?` + regexp.QuoteMeta(bdListPlaneFlag) + `(?:\s|=|$)`)

// bdListHelpDeclaresPlaneFlag reads one `bd list --help` output. It reports
// whether the command's own or global flags declare bdListPlaneFlag, and
// fails when the output lists no flags at all: that is not cobra's help for
// `bd list`, which always has flags, so it says nothing about this one.
func bdListHelpDeclaresPlaneFlag(help string) (bool, error) {
	view := bdflags.ParseHelp(help, false)
	if view.Flags == "" && view.GlobalFlags == "" {
		return false, fmt.Errorf("its output lists no flags")
	}
	for _, block := range []string{view.Flags, view.GlobalFlags} {
		for _, line := range strings.Split(block, "\n") {
			if bdHelpFlagLineRE.MatchString(line) {
				return true, nil
			}
		}
	}
	return false, nil
}

// bdListTakesPlaneFlag reports whether binary's `bd list` declares
// bdListPlaneFlag. An error means the help could not be read, which is no
// verdict either way.
func bdListTakesPlaneFlag(binary string) (bool, error) {
	help, err := initRunBdListHelp(binary)
	if err != nil {
		return false, fmt.Errorf("running %s list --help: %w", binary, err)
	}
	takes, err := bdListHelpDeclaresPlaneFlag(help)
	if err != nil {
		return false, fmt.Errorf("reading %s list --help: %w", binary, err)
	}
	return takes, nil
}

// bdListPlaneFlagGCBinary is the gc whose directory a session's PATH starts
// with when the reconciler or the API starts it: each names its own
// executable GC_BIN. When that cannot be read they put no directory first,
// and these checks look for no bd beside gc either. Tests can override this
// to place a bd beside it.
var bdListPlaneFlagGCBinary = os.Executable

// bdListPlaneFlagReader is one bd that a bd-1.0.5 city's reads may run, and
// where gc found it.
type bdListPlaneFlagReader struct {
	path  string
	found string
}

// String names the bd and where gc found it, for reports.
func (r bdListPlaneFlagReader) String() string {
	return r.path + " (" + r.found + ")"
}

// bdListPlaneFlagReaders returns each bd that may run a bdListPlaneFlag read
// in a city whose agents' sessions start with paths (citySessionPATHs), once,
// in the order found. Only sessions run those reads, through their agent's
// work query (gc hook, the prompt, gc convoy control --serve), and each runs
// a bare `bd` (under sh -c, or genshell's PATH lookup on Windows): the first
// bd on the session's PATH, never BD_BIN, which reaches the read only as a
// variable. So the bds are:
//
//   - the one beside gc, whose directory the reconciler and the API put first
//     on the PATH of every session they start
//     (processenv.PrependGCBinDirToPATH);
//   - the first on each PATH an agent's sessions start with, which sessions
//     run when gc's directory holds no bd, and which gc session new and the
//     CLI's resume always run, because they put no directory first.
//
// A city whose agents can start no session runs none of the reads, so it has
// no reader at all.
func bdListPlaneFlagReaders(paths []sessionPATH) []bdListPlaneFlagReader {
	if len(paths) == 0 {
		return nil
	}
	var readers []bdListPlaneFlagReader
	add := func(path, found string) {
		if path == "" || slices.ContainsFunc(readers, func(r bdListPlaneFlagReader) bool { return r.path == path }) {
			return
		}
		readers = append(readers, bdListPlaneFlagReader{path: path, found: found})
	}
	if gc, err := bdListPlaneFlagGCBinary(); err == nil {
		add(bdInDir(filepath.Dir(gc)), "beside gc")
	}
	for _, p := range paths {
		add(firstBdOnPath(p.list), "first on "+p.origin)
	}
	return readers
}

// bdInDir returns the bd executable in dir, or "" when dir holds none. A
// relative dir names no fixed directory, so it holds none here, as in the
// other session-PATH probes (probeSessionPathGCVersion).
func bdInDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if !filepath.IsAbs(dir) {
		return ""
	}
	path, err := exec.LookPath(filepath.Join(dir, "bd"))
	if err != nil {
		return ""
	}
	return path
}

// firstBdOnPath returns the first bd on the PATH list pathList, or "".
func firstBdOnPath(pathList string) string {
	for _, dir := range filepath.SplitList(pathList) {
		if bd := bdInDir(dir); bd != "" {
			return bd
		}
	}
	return ""
}

// bdListPlaneFlagVerdict is what the bds of bdListPlaneFlagReaders answer:
// those whose `bd list` lacks bdListPlaneFlag, and the probes that could not
// read a help and so give no verdict. noSessions reports that no agent of
// the city can start a session, so no bd was judged.
type bdListPlaneFlagVerdict struct {
	readers    []bdListPlaneFlagReader
	lacking    []bdListPlaneFlagReader
	unreadable []string
	noSessions bool
}

// checkBdListPlaneFlag asks each bd that may run a bd-1.0.5 read of the city
// cfg configures whether its `bd list` takes bdListPlaneFlag. gc start
// (bdListPlaneFlagMissing) and gc doctor (bdListPlaneFlagCheck) both judge
// from it, so they always agree on which bd lacks the flag.
func checkBdListPlaneFlag(cfg *config.City) bdListPlaneFlagVerdict {
	paths := citySessionPATHs(cfg)
	v := bdListPlaneFlagVerdict{readers: bdListPlaneFlagReaders(paths), noSessions: len(paths) == 0}
	for _, r := range v.readers {
		takes, err := bdListTakesPlaneFlag(r.path)
		switch {
		case err != nil:
			v.unreadable = append(v.unreadable, err.Error())
		case !takes:
			v.lacking = append(v.lacking, r)
		}
	}
	return v
}

// bdListPlaneFlagMissing is gc start's half of the requirement: one missing
// dependency for each bd that may run a bd-1.0.5 read of the city cfg
// configures and whose `bd list --help` does not declare bdListPlaneFlag. A
// help that cannot be read gives no verdict, as an unreadable version line
// gives none to the floor check, and a bd found nowhere is the bd entry's
// finding.
func bdListPlaneFlagMissing(cfg *config.City) []missingDep {
	var missing []missingDep
	for _, r := range checkBdListPlaneFlag(cfg).lacking {
		missing = append(missing, missingDep{
			name:        fmt.Sprintf("%s: %s does not take it", bdListPlaneFlagRequirement(), r),
			installHint: bdListPlaneFlagFixHint,
		})
	}
	return missing
}

// joinBdListPlaneFlagReaders lists readers for a report.
func joinBdListPlaneFlagReaders(readers []bdListPlaneFlagReader) string {
	names := make([]string, 0, len(readers))
	for _, r := range readers {
		names = append(names, r.String())
	}
	return strings.Join(names, ", ")
}

// bdListPlaneFlagCheck is gc doctor's half of the requirement gc start
// enforces through bdListPlaneFlagMissing: every bd that may run a bd-1.0.5
// read must take bdListPlaneFlag on `bd list`. Both judge the same bds
// (checkBdListPlaneFlag).
type bdListPlaneFlagCheck struct {
	cfg *config.City
}

// newBdListPlaneFlagCheck returns the check for the city cfg configures.
func newBdListPlaneFlagCheck(cfg *config.City) *bdListPlaneFlagCheck {
	return &bdListPlaneFlagCheck{cfg: cfg}
}

// Name returns the check identifier.
func (c *bdListPlaneFlagCheck) Name() string { return "bd-list-include-ephemeral" }

// Run asks each bd the city's reads may run whether `bd list` takes
// bdListPlaneFlag. A bd that lacks it is an error. A help that cannot be read
// is a warning, because the check then has no verdict to give for that bd. A
// city whose agents start no session runs none of the reads, and one whose
// sessions find no bd is another check's finding.
func (c *bdListPlaneFlagCheck) Run(_ *doctor.CheckContext) *doctor.CheckResult {
	r := &doctor.CheckResult{Name: c.Name(), Status: doctor.StatusOK}
	v := checkBdListPlaneFlag(c.cfg)
	switch {
	case len(v.lacking) > 0:
		r.Status = doctor.StatusError
		r.Message = fmt.Sprintf("bd list does not take %s in %s. With bd_compatibility = \"bd-1.0.5\" a single-store city's work queries pass it, so a session that runs such a bd cannot claim or resume work. A split city's reads do not pass it: this check holds one to the flag only because telling the two shapes apart takes the city's storage routes, which it does not open", bdListPlaneFlag, joinBdListPlaneFlagReaders(v.lacking))
		r.FixHint = bdListPlaneFlagFixHint
		r.Details = v.unreadable
	case len(v.unreadable) > 0:
		r.Status = doctor.StatusWarning
		r.Message = fmt.Sprintf("could not confirm that bd list takes %s, which bd_compatibility = \"bd-1.0.5\" reads pass: %s", bdListPlaneFlag, strings.Join(v.unreadable, "; "))
	case v.noSessions:
		r.Message = "skipped: no agent of this city can start a session, so none runs these reads"
	case len(v.readers) == 0:
		r.Message = "skipped: no bd beside gc or on a PATH this city's agent sessions start with"
	default:
		r.Message = fmt.Sprintf("bd list takes %s in %s", bdListPlaneFlag, joinBdListPlaneFlagReaders(v.readers))
	}
	return r
}

// CanFix reports false: the remedy is a newer bd or another compatibility
// mode, both the operator's choice.
func (c *bdListPlaneFlagCheck) CanFix() bool { return false }

// Fix is a no-op; see CanFix.
func (c *bdListPlaneFlagCheck) Fix(_ *doctor.CheckContext) error { return nil }

// WarmupEligible reports false: gc start enforces the requirement through
// checkHardDependencies before warm-up runs.
func (c *bdListPlaneFlagCheck) WarmupEligible() bool { return false }

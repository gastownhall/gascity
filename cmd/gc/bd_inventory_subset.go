package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/gastownhall/gascity/internal/bdflags"
)

// bdWalkResult is one structural walk: the tree, how deep it went and
// whether the stop predicate ended it, the inventory the tree matches
// exactly (else the differences), the identity probes run and their
// answers, and, when the exact match did not admit the binary, the version
// it reports and the scope gate's answer for it.
type bdWalkResult struct {
	tree    bdflags.HelpTree
	depth   int
	stopped bool
	inv     *bdflags.Inventory
	diffs   map[string][]string
	// identity and probes are inv's identity set and probes; exactIdentity
	// is CheckIdentity's verdict for inv.
	identity      []string
	probes        []bdflags.AliasProbe
	exactIdentity bdflags.IdentityResult
	// answers holds every probe run, for inv and for the subset candidate.
	answers map[string]bdflags.ProbeAnswer
	// versionRead reports that version and gate were read: `bd version`
	// and bdflags.SubsetCandidate's answer for it.
	versionRead bool
	version     string
	gate        bdflags.SubsetGate
	// subsetIdentity and subsetProbes are the subset candidate's
	// (gate.Inv's) identity set and probes, when they were run.
	subsetIdentity []string
	subsetProbes   []bdflags.AliasProbe
	// full reports a walk that never stopped early: every pinned path was
	// read, so the subset rule's failures are complete. A walk is full when
	// an override record names the binary (or `gc storage vouch-bd
	// --override` asks), because an override's quarantine is computed from
	// that list.
	full bool
	// override is the override record for exactly this binary (path and
	// sha256), when there is one; judgeBdSubset admits on it a build the
	// rule refused but an override may admit.
	override *bdOverride
}

// bdWalkRunnerFor makes the walk's runner; tests replace it with an
// in-process fake of bd.
var bdWalkRunnerFor = bdHelpRunnerFor

// bdSplitIdentitySets returns, for inv and the split allowlist, the
// identity set (R plus every pinned child of a forwarding parent) and the
// probes a walk of live runs: every pinned alias of every command on a
// route to a path gc bd forwards, plus each identity-set path the walk did
// not list.
func bdSplitIdentitySets(inv *bdflags.Inventory, live bdflags.HelpTree) (identity []string, probes []bdflags.AliasProbe) {
	required, parents := inv.RouteSets(bdSplitAllowlistPaths())
	identity = inv.IdentitySet(required, parents)
	return identity, inv.IdentityProbes(identity, required, live)
}

// bdSubsetInput is the pinned-subset rule's input for a walk judged against
// inv.
func bdSubsetInput(inv *bdflags.Inventory, w bdWalkResult, probes []bdflags.AliasProbe) bdflags.SubsetInput {
	return bdflags.SubsetInput{Inv: inv, Live: w.tree, Allowlisted: bdSplitAllowlistPaths(), Probes: probes, Answers: w.answers, Words: bdflags.TripwireWords()}
}

// walkBdHelpTree walks the binary's --help tree under one total deadline,
// then runs the identity probes the verdict needs, in the same scratch
// directory and environment.
//
// The walk goes on, level by level, while some pinned inventory still
// matches the tree exactly to that depth, or the scope gate's candidate for
// the version the binary reports (read once, the first time no inventory
// matches exactly) still passes every pinned-subset check the levels read
// so far decide (bdflags.SubsetViable). A new root command no pin has
// therefore no longer ends the walk at the root. It never runs a command
// no inventory knows (bdflags.SkipUnpinnedOrUnparsed).
//
// The probes: an exact match's identity set and aliases; and, when that
// does not admit the binary (no exact match, or an identity failure), the
// subset candidate's, unless the walk already ended because a subset check
// failed.
func walkBdHelpTree(cityPath, bdPath string) (bdWalkResult, error) {
	return walkBdHelpTreeFor(cityPath, bdPath, false)
}

// walkBdHelpTreeFor is walkBdHelpTree; with full, the walk never stops
// early: it reads every pinned path, so the pinned-subset rule's failure
// list is complete (an override's quarantine is computed from it).
func walkBdHelpTreeFor(cityPath, bdPath string, full bool) (bdWalkResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), bdWalkDeadline)
	defer cancel()
	home, err := bdWalkScratchDir(cityPath)
	if err != nil {
		return bdWalkResult{}, bdWalkSetupError{fmt.Errorf("creating a scratch directory for the walk: %w", err)}
	}
	defer os.RemoveAll(home) //nolint:errcheck // best-effort cleanup
	help := bdWalkRunnerFor(bdPath, home)
	w := bdWalkResult{full: full}
	var versionErr error
	readVersion := func() error {
		if !w.versionRead {
			w.versionRead = true
			w.version, versionErr = bdVerdictVersionProbe(ctx, cityPath, bdPath)
			w.gate = bdSubsetGate(bdPath, w.version)
		}
		return versionErr
	}
	w.tree, w.depth, w.stopped, err = bdflags.WalkHelpUntil(func(path []string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", fmt.Errorf("the walk exceeded %s", bdWalkDeadline)
		}
		return help(ctx, path)
	}, bdflags.SkipUnpinnedOrUnparsed, 8, func(tree bdflags.HelpTree, depth int) bool {
		if full {
			return false
		}
		if inv, _ := bdflags.MatchHelpTreeToDepth(tree, depth); inv != nil {
			return false
		}
		if readVersion() != nil || w.gate.Inv == nil {
			return true
		}
		cut := w
		cut.tree = tree
		return !bdflags.SubsetViable(bdSubsetInput(w.gate.Inv, cut, nil))
	})
	if err != nil {
		return w, err
	}
	if versionErr != nil {
		return w, fmt.Errorf("bd version: %w", versionErr)
	}
	if w.stopped {
		w.inv, w.diffs = bdflags.MatchHelpTreeToDepth(w.tree, w.depth)
	} else {
		w.inv, w.diffs = bdflags.MatchHelpTree(w.tree)
	}
	w.answers = map[string]bdflags.ProbeAnswer{}
	if w.inv != nil {
		w.identity, w.probes = bdSplitIdentitySets(w.inv, w.tree)
		if err := runBdProbes(ctx, help, w.probes, w.answers); err != nil {
			return w, err
		}
		w.exactIdentity = bdflags.CheckIdentity(w.inv, w.tree, w.identity, w.probes, w.answers)
		if w.exactIdentity.OK() {
			return w, nil
		}
	}
	if err := readVersion(); err != nil {
		return w, fmt.Errorf("bd version: %w", err)
	}
	if cand := w.gate.Inv; cand != nil && !w.stopped {
		w.subsetIdentity, w.subsetProbes = bdSplitIdentitySets(cand, w.tree)
		if err := runBdProbes(ctx, help, w.subsetProbes, w.answers); err != nil {
			return w, err
		}
	}
	return w, nil
}

// runBdProbes runs every probe answers does not hold yet, up to 8 at a
// time, and files each answer under its spelling.
//
// A probe that did not run to completion (killed at its timeout or by any
// signal, or that could not start) proves nothing about identity: it is a
// walk error, reported and remembered for bdWalkErrorTTL like any other,
// never a cached refusal. A probe bd ran to completion and exited non-zero
// (an alias or command it no longer has) is an answer: its answer carries
// a bdflags.ProbeExit, and the identity check fails it. The two differ
// because a probe names a path the live listing may no longer have, while
// a walked path is one the listing does have, so a walked path whose run
// fails is a failed walk. cobra answers --help before any pre-run hook, so
// in the sandbox a completed non-zero exit is deterministic. probes is
// sorted, so the error named is stable.
func runBdProbes(ctx context.Context, help bdHelpRunner, probes []bdflags.AliasProbe, answers map[string]bdflags.ProbeAnswer) error {
	// The probes to run are chosen before any starts: the goroutines below
	// write answers, so the loop that starts them must not read it.
	var todo []bdflags.AliasProbe
	for _, p := range probes {
		if _, done := answers[p.Path]; !done {
			todo = append(todo, p)
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, p := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func(p bdflags.AliasProbe) {
			defer wg.Done()
			defer func() { <-sem }()
			var a bdflags.ProbeAnswer
			if err := ctx.Err(); err != nil {
				a.Err = fmt.Errorf("the walk exceeded %s", bdWalkDeadline)
			} else {
				out, err := help(ctx, strings.Fields(p.Path))
				var exit bdHelpExitError
				if errors.As(err, &exit) {
					err = bdflags.ProbeExit{Code: exit.code, Line: bdExitReason(out)}
				}
				a = bdflags.ProbeAnswer{View: bdflags.ParseHelp(out, false), Err: err}
			}
			mu.Lock()
			answers[p.Path] = a
			mu.Unlock()
		}(p)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("the walk exceeded %s", bdWalkDeadline)
	}
	for _, p := range probes {
		var exit bdflags.ProbeExit
		if a := answers[p.Path]; a.Err != nil && !errors.As(a.Err, &exit) {
			return fmt.Errorf("bd %s --help: %w", p.Path, a.Err)
		}
	}
	return nil
}

// bdExitReason is the line of a failed bd run's output that says why: the
// first "Error: " line without that prefix, else the first non-blank line,
// cut to fit a difference line.
func bdExitReason(out string) string {
	first := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "Error: "); ok {
			return bdTruncateUTF8(rest, 200)
		}
		if first == "" {
			first = line
		}
	}
	return bdTruncateUTF8(first, 200)
}

// judgeBdWalk turns a walk into a verdict: an exact match of the visible
// tree whose identity holds, then the build-info check; else the
// pinned-subset rule (judgeBdSubset). Every refusal is built on
// newBdRefusedVerdict, so it carries the policy and is served from the
// cache like any other verdict. It fails only when the version the subset
// rule needs could not be read (`bd version` did not run to completion),
// which, like a failed probe, is a walk error.
func judgeBdWalk(cityPath, bdPath, sum string, w bdWalkResult) (bdTrustVerdict, error) {
	if inv := w.inv; inv != nil && w.exactIdentity.OK() {
		record := bdIdentityRecordOf(w.exactIdentity, nil)
		if err := bdBuildInfoCheck(bdPath, inv); err != nil {
			v := bdBuildInfoRefusal(cityPath, bdPath, sum, inv, err)
			v.Identity = record
			return v, nil
		}
		v := newBdExactVerdict(sum, inv)
		v.Identity = record
		return v, nil
	}
	if !w.versionRead {
		var err error
		if w.version, err = bdVerdictVersionProbe(context.Background(), cityPath, bdPath); err != nil {
			return bdTrustVerdict{}, fmt.Errorf("bd version: %w", err)
		}
		w.gate = bdSubsetGate(bdPath, w.version)
	}
	if w.gate.Inv != nil {
		return judgeBdSubset(bdPath, sum, w), nil
	}
	gate := &bdSubsetRecord{Gate: w.gate.Reason}
	if inv := w.inv; inv != nil {
		// The tree matched inv exactly, but identity failed, and the subset
		// rule does not apply to the version this binary reports.
		record := bdIdentityRecordOf(w.exactIdentity, nil)
		var diffs []string
		for _, f := range record.Failures {
			diffs = append(diffs, "identity: "+f)
		}
		v := newBdRefusedVerdict(sum, inv, bdCapVerdictDiffs(diffs))
		v.DiffCount = len(diffs)
		v.Version = w.version
		v.Closest = bdRefusalClosest(inv, v.Version).Name
		v.Identity = record
		v.Subset = gate
		v.TreeMatched = true
		return v, nil
	}
	walked := -1
	if w.stopped {
		walked = w.depth
	}
	v := newBdRefusedVerdict(sum, nil, nil)
	v.Version = w.version
	closest := bdClosestPinned(v.Version)
	v.Closest = closest.Name
	all := bdflags.DiffInventory(closest, w.tree, walked, -1)
	v.DiffCount = len(all)
	v.Diffs = bdCapVerdictDiffs(all)
	v.Subset = gate
	return v, nil
}

// judgeBdSubset applies the pinned-subset rule to a walk whose binary
// reports a version the scope gate admits (w.gate.Inv, the newest pinned
// OSS build of its series): every check (bdflags.CheckSubset), then the
// build-info check, which requires gc's own cobra and pflag (there is no
// subset admission across parser versions). A walk that ended early
// because a subset check failed is refused with the failures it read.
func judgeBdSubset(bdPath, sum string, w bdWalkResult) bdTrustVerdict {
	cand := w.gate.Inv
	var res bdflags.SubsetResult
	var idRes bdflags.IdentityResult
	if w.stopped {
		res = bdflags.CheckSubsetWalked(bdSubsetInput(cand, w, nil))
	} else {
		idRes = bdflags.CheckIdentity(cand, w.tree, w.subsetIdentity, w.subsetProbes, w.answers)
		res = bdflags.CheckSubset(bdSubsetInput(cand, w, w.subsetProbes), idRes)
	}
	record := &bdSubsetRecord{Failures: res.Failures, Tripped: res.Tripped}
	if !res.OK() {
		var diffs []string
		for _, f := range res.Failures {
			diffs = append(diffs, f.String())
		}
		record.NoOverride = bdOverrideBlocker(bdPath, cand)
		record.Overridable = record.NoOverride == ""
		v := newBdRefusedVerdict(sum, cand, bdCapVerdictDiffs(diffs))
		v.DiffCount = len(diffs)
		v.Version = w.version
		v.Closest = cand.Name
		v.Subset = record
		v.TreeMatched = w.inv == cand
		if !w.stopped {
			v.Identity = bdIdentityRecordOf(idRes, nil)
		}
		if record.Overridable && w.override != nil && w.full && !w.stopped {
			return bdOverrideVerdictOf(v, cand)
		}
		return v
	}
	if err := bdBuildInfoCheck(bdPath, cand); err != nil {
		record.NoOverride = "build info: " + err.Error()
		v := newBdRefusedVerdict(sum, cand, []string{bdTruncateUTF8("build info: "+err.Error(), bdDiffDetailCap)})
		v.DiffCount = 1
		v.Version = w.version
		v.Closest = cand.Name
		v.Subset = record
		v.TreeMatched = w.inv == cand
		return v
	}
	// What differs from the pin: the tree's differences, then the identity
	// failures outside what gc bd forwards or routes through, which this
	// rule allows (gc refuses those commands, and help for them).
	inScope := map[string]bool{}
	for _, f := range bdflags.SubsetIdentityFailures(bdSubsetInput(cand, w, w.subsetProbes), idRes) {
		inScope[f.Path] = true
	}
	all := bdflags.DiffInventory(cand, w.tree, -1, -1)
	for _, f := range idRes.Failures {
		if !inScope[f.Path] {
			all = append(all, "identity, on a command gc bd does not forward: "+f.Detail)
		}
	}
	record.DifferenceCount = len(all)
	for i, d := range all {
		if i >= bdSubsetDifferenceKeep {
			break
		}
		record.Differences = append(record.Differences, bdTruncateUTF8(d, bdDiffDetailCap))
	}
	v := newBdNonExactVerdict(sum, bdMatchSubset, cand)
	v.Version = w.version
	v.Identity = bdIdentityRecordOf(idRes, inScope)
	v.Subset = record
	return v
}

// bdIdentityRecordOf records an identity result; with only set, just the
// failures at the paths it names (the ones the verdict rests on).
func bdIdentityRecordOf(r bdflags.IdentityResult, only map[string]bool) *bdIdentityRecord {
	record := &bdIdentityRecord{Paths: r.Paths, Probes: r.Probes, RootUsage: r.RootUsage, RootUsageOK: r.RootUsageOK}
	for _, f := range r.Failures {
		if only != nil && !only[f.Path] {
			continue
		}
		record.Failures = append(record.Failures, bdTruncateUTF8(f.String(), bdDiffDetailCap))
	}
	return record
}

// bdSubsetGate is the scope gate for the binary at bdPath reporting
// version: none for a binary whose build info says it is an Enterprise
// build (admitted on an exact match only), else bdflags.SubsetCandidate
// over the pins gc supports, the same set its remedies name
// (bdSupportedPinnedBuilds).
func bdSubsetGate(bdPath, version string) bdflags.SubsetGate {
	if bdIsEnterpriseBuild(bdPath) {
		return bdflags.SubsetGate{Reason: bdflags.SubsetGateEnterpriseBuild}
	}
	return bdflags.SubsetCandidate(version, bdSupportedPinnedBuilds())
}

// bdIsEnterpriseBuild reports whether the binary at path is an Enterprise
// build by its Go build info (bdBuildInfoIsEnterprise); a binary gc cannot
// read build info from is not one (the build-info check refuses it anyway).
// Tests replace it.
var bdIsEnterpriseBuild = func(path string) bool {
	bi, err := readGoBuildInfo(path)
	return err == nil && bdBuildInfoIsEnterprise(bi)
}

// bdBuildInfoIsEnterprise reports an Enterprise build of bd: built with the
// "enterprise" build tag, as the pinned Enterprise inventory records
// (bdflags.Inventory.Enterprise). OSS and Enterprise bd share their main
// module path, so the tag is what tells them apart.
func bdBuildInfoIsEnterprise(bi *debug.BuildInfo) bool {
	for _, s := range bi.Settings {
		if s.Key != "-tags" {
			continue
		}
		for _, tag := range strings.Split(s.Value, ",") {
			if strings.TrimSpace(tag) == "enterprise" {
				return true
			}
		}
	}
	return false
}

// bdBuildInfoRefusal is the verdict for a binary whose tree matched inv but
// whose build info failed bdBuildInfoCheck: refused, with that one
// difference, against inv (or, when inv is the Enterprise build, the closest
// OSS pin).
func bdBuildInfoRefusal(cityPath, bdPath, sum string, inv *bdflags.Inventory, err error) bdTrustVerdict {
	version, _ := bdVerdictVersionProbe(context.Background(), cityPath, bdPath)
	v := newBdRefusedVerdict(sum, inv, []string{bdTruncateUTF8("build info: "+err.Error(), bdDiffDetailCap)})
	v.DiffCount = 1
	v.Closest = bdRefusalClosest(inv, version).Name
	v.Version = version
	v.TreeMatched = true
	return v
}

// bdVerdictVersionProbe reads the version a binary reports (`bd version`)
// in the walk's sandbox (bdSandboxCommand), within ctx (a walk's deadline)
// and bdWalkCommandTimeout: "" when bd answered with no version gc can
// read. It fails when `bd version` did not run to completion (it could not
// start, or was killed), and with a bdWalkSetupError, never remembered,
// when gc could not create the scratch directory. Tests replace it.
var bdVerdictVersionProbe = func(ctx context.Context, cityPath, bdPath string) (string, error) {
	home, err := bdWalkScratchDir(cityPath)
	if err != nil {
		return "", bdWalkSetupError{fmt.Errorf("creating a scratch directory for bd version: %w", err)}
	}
	defer os.RemoveAll(home) //nolint:errcheck // best-effort cleanup
	ctx, cancel := context.WithTimeout(ctx, bdWalkCommandTimeout)
	defer cancel()
	out, err := bdSandboxCommand(ctx, bdPath, home, "version").Output()
	if err != nil {
		if bdRunIncomplete(ctx, err) {
			return "", err
		}
		return "", nil
	}
	version := parseDepVersionLine(bdFirstLine(string(out)))
	if _, err := bdflags.CompareBdVersions(version, version); err != nil {
		return "", nil
	}
	return version, nil
}

// bdRunIncomplete reports whether a bd run's error means it did not run to
// completion, by the process state, never the error text: its context ended
// (the timeout killed it), it could not start (no *exec.ExitError), or a
// signal ended it (an ExitError whose process did not exit). A normal exit
// with a non-zero status is an answer, and so is a Go panic, which exits
// normally with status 2.
func bdRunIncomplete(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return true
	}
	var exit *exec.ExitError
	return !errors.As(err, &exit) || !exit.Exited()
}

// bdHelpExitError is a `bd <path> --help` run that completed with a
// non-zero exit: bd answered (an unknown command prints an error, not
// help), and the output is what it printed.
type bdHelpExitError struct{ code int }

func (e bdHelpExitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

// bdHelpRunnerFor runs the bd binary at bdPath for a structural walk, in
// home, in the sandbox every judging run shares (bdSandboxCommand): the
// caller's environment never reaches the walk, because CLICOLOR_FORCE,
// BD_NAME, TMPDIR, a BEADS_DIR or a scope's config can all change what
// --help prints. Each run is its own process group, killed whole on timeout.
// A run that completed with a non-zero exit returns its output and a
// bdHelpExitError.
func bdHelpRunnerFor(bdPath, home string) bdHelpRunner {
	return func(ctx context.Context, path []string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, bdWalkCommandTimeout)
		defer cancel()
		out, err := bdSandboxCommand(ctx, bdPath, home, append(append([]string(nil), path...), "--help")...).CombinedOutput()
		if err != nil && !bdRunIncomplete(ctx, err) {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				err = bdHelpExitError{code: exit.ExitCode()}
			}
		}
		return string(out), err
	}
}

package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/convergence"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/fsys"
)

// doctorGateSandboxReadTimeout bounds the single bd fork this check makes.
// Matches the store preflight's bound so a saturated data plane costs doctor
// the same as it already does upstream of this check.
const doctorGateSandboxReadTimeout = 5 * time.Second

// gateSandboxEnv reproduces the environment convergence hands a gate command:
// HOME sandboxed to the city and an explicit whitelist, nothing inherited.
//
// One deliberate addition: BEADS_DOLT_AUTO_START=0. A gate inherits whatever
// the controller has set, but a diagnostic must never start a Dolt server as a
// side effect. The store preflight this check is gated behind already probes
// with auto-start off, so the two probes stay comparable.
//
// Two further divergences come from the sanctioned bd runner the probe forks
// through (defaultGateSandboxRead): it injects BD_BACKUP_ENABLED=false for bd
// and uses a 2s WaitDelay, neither of which a real gate gets. Both are harmless
// for a read-only probe, but the contract this function reproduces is the
// environment, not the runner.
//
// A second deliberate addition: the canonical Dolt target for cityPath is
// resolved and projected over whatever BEADS_DOLT_SERVER_*/GC_DOLT_* the
// doctor process's own env carries. convergence.ConditionEnv.Environ()
// copies those ambient keys verbatim, which is correct for a REAL gate (the
// controller's own environment is the one a gate command should reach), but
// doctor's own process env is the operator's shell, not necessarily the
// controller's. A shell that still carries a different city's connection env
// (two cities on one host, a sourced env left over from another directory)
// would otherwise make the probe connect to the wrong server and report a
// misleading PROJECT IDENTITY MISMATCH as a sandbox failure
// (gastownhall/gascity#8418). applyOrderExecCanonicalDoltEnv is the same
// resolve-and-project helper order-exec environments already use; a scope
// with no resolvable canonical config (externally bound, or none at all) is
// left untouched by it, matching every other caller's no-op behavior there.
// A city whose own config is legacy-minimal (the empty config.yaml
// `gc init --beads-transport direct` writes) has no canonical target, so
// applyGateSandboxLegacyCityManagedEnv projects the managed layout for it
// instead. The result is sorted so the probe env has a stable order.
func gateSandboxEnv(cityPath string) ([]string, error) {
	gateEnv, err := convergence.ConditionEnv{CityPath: cityPath, StorePath: cityPath}.Environ()
	if err != nil {
		return nil, fmt.Errorf("build gate environment: %w", err)
	}
	env := make(map[string]string, len(gateEnv)+1)
	for _, entry := range gateEnv {
		if name, value, ok := strings.Cut(entry, "="); ok {
			env[name] = value
		}
	}
	applyOrderExecCanonicalDoltEnv(cityPath, cityPath, env)
	applyGateSandboxLegacyCityManagedEnv(cityPath, env)
	env["BEADS_DOLT_AUTO_START"] = "0"

	result := make([]string, 0, len(env))
	for name, value := range env {
		result = append(result, name+"="+value)
	}
	slices.Sort(result)
	return result, nil
}

// applyGateSandboxLegacyCityManagedEnv pins the managed Dolt layout for a city
// whose own scope config is legacy-minimal (an empty .beads/config.yaml, as
// `gc init --beads-transport direct` writes). Such a scope has no canonical
// target, so applyOrderExecCanonicalDoltEnv leaves the doctor shell's ambient
// BEADS_DOLT_SERVER_*/GC_DOLT_* in place, and those can belong to a different
// city (gastownhall/gascity#8418). The city's store is gc-managed unless it is
// externally bound through metadata.json (env is then left untouched) or
// city.toml [dolt] names a host or port (that endpoint is then projected over
// the ambient one, without the managed layout). This is doctor-only:
// order-exec environments keep their existing pass-through for this shape.
func applyGateSandboxLegacyCityManagedEnv(cityPath string, env map[string]string) {
	if scopeStoreIsExternallyBoundBestEffort(cityPath, cityPath) {
		return
	}
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, cityPath, "")
	if err != nil || resolved.Kind != contract.ScopeConfigLegacyMinimal {
		return
	}
	if host, port, ok := configuredCityDoltTarget(cityPath); ok {
		if host != "" {
			env["GC_DOLT_HOST"] = host
		}
		if port != "" {
			env["GC_DOLT_PORT"] = port
		}
		mirrorBeadsDoltEnv(env)
		return
	}
	layout, err := resolveManagedDoltOrderRuntimeLayout(cityPath, env)
	if err != nil {
		return
	}
	delete(env, "GC_DOLT_HOST")
	if port := managedDoltPortForLayout(layout); port != "" {
		env["GC_DOLT_PORT"] = port
	} else {
		delete(env, "GC_DOLT_PORT")
	}
	env["GC_DOLT_MANAGED_LOCAL"] = "1"
	applyManagedDoltRuntimeLayoutEnv(env, cityPath)
	applyCanonicalDoltAuthEnv(env, cityPath, cityPath, contract.DoltConnectionTarget{
		User:           strings.TrimSpace(resolved.State.DoltUser),
		EndpointOrigin: contract.EndpointOriginManagedCity,
	})
	mirrorBeadsDoltEnv(env)
}

// gateSandboxReadCheck verifies that a bead read succeeds inside the gate
// sandbox, not just inside the controller's own environment.
//
// Convergence gates run with HOME=<CityPath> so a gate command cannot see the
// controller's home directory (.ssh, .gnupg). Anything a gc/bd read resolves
// from HOME therefore has to be threaded into the whitelist explicitly; when
// something is missed, every read inside every gate fails while the same read
// from the controller succeeds. That asymmetry is invisible without a probe —
// it surfaced only as workflows burning their retry attempts on gates that
// could not see the store (ga-pqlgh).
//
// The probe is the differential: it runs the same read the store preflight
// already ran, changing only the environment. The preflight is the control, so
// this check is registered only when the preflight passed; a failure here means
// the sandbox is blind, not that the store is down.
type gateSandboxReadCheck struct {
	cityPath string
	// probe performs the read. Injectable so tests never fork bd.
	probe func(cityPath string, env []string) error
}

func newGateSandboxReadCheck(cityPath string) *gateSandboxReadCheck {
	return &gateSandboxReadCheck{cityPath: cityPath, probe: defaultGateSandboxRead}
}

// gateSandboxCommandRunnerWithEnvContext is the bd runner the probe forks
// through. The exact-env variant is required: the layering variants merge
// overrides onto a snapshot of the controller's own process environment, which
// would hand the probe the very values the gate sandbox strips and report a
// healthy sandbox while gates are blind.
//
// It is a package-level var so TestGateSandboxRunnerIsTheExactEnvRunner can pin
// it; the check's whole value depends on this one binding, and an inlined call
// makes reverting it invisible to the suite.
var gateSandboxCommandRunnerWithEnvContext = beads.ExecCommandRunnerWithExactEnvContext

// defaultGateSandboxRead runs the store preflight's read under the gate
// environment. Read-only and bounded.
//
// The read forks bd through the sanctioned runner in internal/beads, which owns
// every bd subprocess call.
func defaultGateSandboxRead(cityPath string, env []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), doctorGateSandboxReadTimeout)
	defer cancel()

	exact := make(map[string]string, len(env))
	for _, entry := range env {
		if name, value, ok := strings.Cut(entry, "="); ok {
			exact[name] = value
		}
	}
	run := gateSandboxCommandRunnerWithEnvContext(ctx, exact)
	if _, err := run(cityPath, "bd", "list", "--json", "--limit", "1"); err != nil {
		// The runner already folds bd's stderr/stdout detail into err, so the
		// message is the whole diagnostic; clip it to one readable line.
		return errors.New(doctorClipGateOutput(err.Error()))
	}
	return nil
}

// doctorClipGateOutput keeps a failing probe's output to one readable line.
//
// The cut lands on a rune boundary: bd output is arbitrary text, and slicing a
// multi-byte rune in half would put invalid UTF-8 into the doctor report.
func doctorClipGateOutput(out string) string {
	const maxLen = 300
	out = strings.Join(strings.Fields(out), " ")
	if len(out) <= maxLen {
		return out
	}
	clipped := out[:maxLen]
	// A truncated multi-byte sequence decodes as (RuneError, 1); a real U+FFFD
	// in the input decodes with its full 3-byte size, so this only drops the
	// bytes the cut orphaned.
	for len(clipped) > 0 {
		r, size := utf8.DecodeLastRuneInString(clipped)
		if r != utf8.RuneError || size > 1 {
			break
		}
		clipped = clipped[:len(clipped)-1]
	}
	return clipped + "…"
}

// Name returns the doctor check identifier.
func (c *gateSandboxReadCheck) Name() string { return "gate-sandbox-reads" }

// Run performs a bead read under the gate environment and reports the result.
func (c *gateSandboxReadCheck) Run(_ *doctor.CheckContext) *doctor.CheckResult {
	res := &doctor.CheckResult{Name: c.Name(), Severity: doctor.SeverityAdvisory}
	env, err := gateSandboxEnv(c.cityPath)
	if err != nil {
		res.Status = doctor.StatusError
		res.Message = fmt.Sprintf("cannot build the gate sandbox environment: %v", err)
		return res
	}
	if err := c.probe(c.cityPath, env); err != nil {
		res.Status = doctor.StatusError
		res.Message = fmt.Sprintf("bead read failed inside the gate sandbox (the same read succeeded for the controller): %v", err)
		res.Details = gateSandboxBlindDetails(env)
		res.FixHint = "gate commands get HOME=<city> plus an explicit env whitelist, so anything gc/bd resolves from HOME must be threaded in: " +
			"check that BEADS_CREDENTIALS_FILE and GC_HOME in the details above point at real, readable paths " +
			"(gc threads the resolved beads credentials file into the gate env; set BEADS_CREDENTIALS_FILE in the controller's environment to override). " +
			"Those four are not the whole delta — the controller's read is built by bdRuntimeEnvWithErrorRecoveryContext, so if they look right, " +
			"the cause is likely one of the controller-only keys the details list as absent (a workspace-pinned BD_BIN, or a hosted credential passthrough). " +
			"For an http (`bd connect`) store, the gate runs BEADS_HTTP_TOKEN_COMMAND with HOME=<city> and a narrow PATH, and bd stops when a configured credential fails: " +
			"name the helper by an absolute path and make sure it does not read $HOME or ~"
		return res
	}
	res.Status = doctor.StatusOK
	res.Message = "gate sandbox can read the bead store"
	res.Details = gateSandboxDetails(env)
	return res
}

// gateSandboxDetails reports the whitelisted values that decide whether a gate
// read can resolve its credentials and caches.
func gateSandboxDetails(env []string) []string {
	wanted := []string{"HOME", "GC_HOME", "BEADS_DIR", "BEADS_CREDENTIALS_FILE"}
	values := gateSandboxEnvValues(env)
	details := make([]string, 0, len(wanted))
	for _, name := range wanted {
		value, ok := values[name]
		if !ok {
			value = "(not set)"
		}
		details = append(details, name+"="+value)
	}
	return details
}

// gateSandboxBlindDetails is gateSandboxDetails plus the controller-only keys
// the gate env does not carry. Only the failing branch needs them, and only for
// attribution: the preflight control builds its env with
// bdRuntimeEnvWithErrorRecoveryContext, which can add a workspace-pinned BD_BIN
// and the hosted credential passthrough, while convergence.ConditionEnv.Environ
// threads none of them. Reporting just the four HOME-derived values presents
// them as the whole difference between a working controller read and a blind
// gate, which sends the operator after BEADS_CREDENTIALS_FILE for a failure
// caused by a missing BD_BIN.
func gateSandboxBlindDetails(env []string) []string {
	details := gateSandboxDetails(env)
	absent := gateSandboxControllerOnlyKeys(gateSandboxEnvValues(env))
	if len(absent) == 0 {
		return details
	}
	return append(details, "not threaded into the gate env: "+strings.Join(absent, ", "))
}

// gateSandboxEnvValues indexes an environ slice by variable name.
func gateSandboxEnvValues(env []string) map[string]string {
	values := make(map[string]string, len(env))
	for _, entry := range env {
		if name, value, ok := strings.Cut(entry, "="); ok {
			values[name] = value
		}
	}
	return values
}

// gateSandboxControllerOnlyKeys returns the keys the controller's own bd env
// constructor can set that are absent from the gate env, in declaration order.
//
// Computed against the passed env rather than hard-coded so the list shrinks on
// its own if one of these is ever added to the gate whitelist.
func gateSandboxControllerOnlyKeys(values map[string]string) []string {
	candidates := make([]string, 0, 1+len(hostedBeadsCredentialPassthroughKeys))
	// cmd/gc/bd_env.go: applyWorkspacePinnedBdBinary resolves the bd the
	// controller must use; a gate resolves bd off conditionPATH() instead.
	candidates = append(candidates, "BD_BIN")
	candidates = append(candidates, hostedBeadsCredentialPassthroughKeys...)

	absent := make([]string, 0, len(candidates))
	for _, name := range candidates {
		if _, ok := values[name]; !ok {
			absent = append(absent, name)
		}
	}
	return absent
}

// CanFix reports that this check has no automatic remediation.
func (c *gateSandboxReadCheck) CanFix() bool { return false }

// Fix is a no-op; the remedy is controller-side env threading.
func (c *gateSandboxReadCheck) Fix(_ *doctor.CheckContext) error { return nil }

// WarmupEligible keeps the probe out of `gc start`; it forks bd.
func (c *gateSandboxReadCheck) WarmupEligible() bool { return false }

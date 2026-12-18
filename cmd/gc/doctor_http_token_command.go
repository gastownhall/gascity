package main

import (
	"fmt"
	"os"

	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/execenv"
)

// httpTokenCommandAlwaysPresent are variables a token command may reference
// that every child gc hands it already carries (gates included), so they need
// no forwarding.
var httpTokenCommandAlwaysPresent = map[string]bool{"PATH": true, "TMPDIR": true}

// httpTokenCommandCheck lints the operator's BEADS_HTTP_TOKEN_COMMAND for a
// city with an http scope (#10101 item 7). bd evaluates the command with
// `sh -c` inside gc's children; gc forwards the variables it references
// (execenv.TokenCommandForwardable) and pins the operator's HOME for it in a
// gate, whose own HOME is the city. Forwarding is an allow-list of
// operator-chosen, non-secret BEADS_* names, so the check warns about every
// other variable the command references (HTTPS_PROXY, a secret-named or
// bd-owned BEADS_* name, ...), about a forwardable one gc does not have, and
// about a $HOME or ~ when gc itself has no HOME to pin. It never prints the
// command or any value.
type httpTokenCommandCheck struct{}

func (c *httpTokenCommandCheck) Name() string { return "http-token-command" }

func (c *httpTokenCommandCheck) Run(_ *doctor.CheckContext) *doctor.CheckResult {
	res := &doctor.CheckResult{Name: c.Name(), Severity: doctor.SeverityAdvisory}
	value := os.Getenv("BEADS_HTTP_TOKEN_COMMAND")
	if value == "" {
		res.Status = doctor.StatusOK
		res.Message = "no BEADS_HTTP_TOKEN_COMMAND set"
		return res
	}
	var problems []string
	if execenv.TokenCommandReferencesHome(value) && os.Getenv("HOME") == "" {
		problems = append(problems, "the command reads $HOME or ~, but gc has no HOME to pin for it; gates run with HOME=<city>")
	}
	for _, name := range execenv.TokenCommandReferencedVars(value) {
		switch {
		case name == "HOME" || httpTokenCommandAlwaysPresent[name]:
		case !execenv.TokenCommandForwardable(name):
			problems = append(problems, fmt.Sprintf("$%s is not forwarded to the supervisor unit or gates (gc forwards only non-secret, operator-chosen BEADS_* names)", name))
		case os.Getenv(name) == "":
			problems = append(problems, fmt.Sprintf("$%s is unset in gc's environment, so the command sees it empty", name))
		}
	}
	if len(problems) == 0 {
		res.Status = doctor.StatusOK
		res.Message = "BEADS_HTTP_TOKEN_COMMAND resolves the same in every gc child"
		return res
	}
	res.Status = doctor.StatusWarning
	res.Message = fmt.Sprintf("BEADS_HTTP_TOKEN_COMMAND may fail in gc's children (%d issue(s))", len(problems))
	res.Details = problems
	res.FixHint = "use absolute paths and literal values in BEADS_HTTP_TOKEN_COMMAND, read secrets from a 0600 file by absolute path, " +
		"and export every variable the command reads before `gc start` (the supervisor unit keeps them)"
	return res
}

func (c *httpTokenCommandCheck) CanFix() bool { return false }

func (c *httpTokenCommandCheck) Fix(_ *doctor.CheckContext) error { return nil }

func (c *httpTokenCommandCheck) WarmupEligible() bool { return false }

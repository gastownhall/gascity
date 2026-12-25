package herdr

import (
	"errors"
	"strings"
	"testing"
)

// Unit tests touch no systemd user manager: a provider built by New or
// newClient finds none. Scope tests install their own verdict.
func init() {
	hostScopeProbe = func(string) error { return errors.New("unit tests use no systemd user manager") }
}

func TestAHostWithoutScopesIsProbedAndReportedOnce(t *testing.T) {
	probes := 0
	previous := hostScopeProbe
	hostScopeProbe = func(string) error { probes++; return errors.New("no user manager") }
	t.Cleanup(func() { hostScopeProbe = previous })
	var warnings strings.Builder
	c := newClient("city", t.TempDir())
	c.scopeStderr = &warnings

	if c.paneScopes.Available("") || c.probeHost("a.slice") == nil {
		t.Fatal("scopes reported available on a host without a user manager")
	}
	if probes != 1 || strings.Count(warnings.String(), "no user manager") != 1 {
		t.Fatalf("probes = %d, warnings = %q, want one of each", probes, warnings.String())
	}
}

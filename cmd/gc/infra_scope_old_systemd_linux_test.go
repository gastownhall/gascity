package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestInfraScopeOldSystemdRemainsScoped(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	body := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
for arg do
  if [ "$arg" = --expand-environment=no ]; then
    echo 'unrecognized option --expand-environment=no' >&2
    exit 64
  fi
done
exit 0
`, log)
	if err := os.WriteFile(filepath.Join(dir, "systemd-run"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv(infraSessionIdentityEnv, "test-old-systemd")
	t.Setenv(infraSliceEnv, "test-old-infra.slice")
	cgroup := filepath.Join(dir, "cgroup")
	if err := os.WriteFile(cgroup, []byte(fmt.Sprintf("0::/user.slice/user-%d.slice/user@%d.service/app.slice/test.scope\n", os.Getuid(), os.Getuid())), 0o644); err != nil {
		t.Fatal(err)
	}
	oldScope, oldCgroup := infraScope, infraProcCgroupPath
	infraScope, infraProcCgroupPath = newInfraScope(), cgroup
	t.Cleanup(func() { infraScope, infraProcCgroupPath = oldScope, oldCgroup })
	infraScope.Unavailable = func(slice string, err error) {
		t.Errorf("working old-systemd scopes reported unavailable: %s: %v", slice, err)
	}
	argv := []string{"dolt", "sql-server", "${LITERAL}", "$$"}
	for i := 0; i < 3; i++ {
		got, unit := infraArgv("old-systemd test", argv)
		want := []string{"systemd-run", "--user", "--scope", "--slice=test-old-infra.slice", "--collect", "--quiet", "--unit=" + unit, "--description=old-systemd test", "--"}
		want = append(want, argv...)
		if unit == "" || !slices.Equal(got, want) {
			t.Errorf("infraArgv call %d = %q, unit=%q; want scoped without the unsupported option: %q", i, got, unit, want)
		}
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(calls) != 2 || !strings.Contains(calls[0], "--expand-environment=no") || strings.Contains(calls[len(calls)-1], "--expand-environment") {
		t.Errorf("infraScopeProbe did not preserve the negotiated capability through its wrapper: %q", calls)
	}
}

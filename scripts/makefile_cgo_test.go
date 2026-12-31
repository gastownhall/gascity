package scripts_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMakefileLinuxCGOPathsIncludeExistingSystemLibLayouts(t *testing.T) {
	t.Setenv("CGO_CPPFLAGS", "-Iambient")
	t.Setenv("CGO_LDFLAGS", "-Lambient")

	repoRoot := repoRoot(t)
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	sysInclude := filepath.Join(tmp, "sysinclude")
	if err := os.MkdirAll(filepath.Join(sysInclude, "unicode"), 0o755); err != nil {
		t.Fatalf("mkdir unicode include: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sysInclude, "unicode", "uregex.h"), []byte(""), 0o644); err != nil {
		t.Fatalf("write ICU header: %v", err)
	}
	sysLib := filepath.Join(tmp, "syslib")
	sysLib64 := filepath.Join(tmp, "syslib64")
	for _, dir := range []string{filepath.Join(sysLib, "riscv64-linux-gnu"), sysLib, sysLib64} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	writeExecutable(t, filepath.Join(binDir, "uname"), "#!/usr/bin/env sh\necho Linux\n")
	writeExecutable(t, filepath.Join(binDir, "dpkg-architecture"), "#!/usr/bin/env sh\nexit 1\n")
	writeExecutable(t, filepath.Join(binDir, "cc"), `#!/usr/bin/env sh
case " $* " in
  *" -print-multiarch "*)
    echo riscv64-linux-gnu
    exit 0
    ;;
esac
printf '%s\n' '#include <...> search starts here:' ' /nix/store/include' 'End of search list.' >&2
`)

	out := runMakefileCGOPrintTarget(t, repoRoot, tmp, binDir,
		"SYS_USR_INCLUDE="+sysInclude,
		"SYS_USR_LIB_ROOT="+sysLib,
		"SYS_USR_LIB64_ROOT="+sysLib64,
		"CC=cc",
	)
	assertContains(t, out, "CGO_CPPFLAGS=-I"+sysInclude)
	assertContains(t, out, "-L"+filepath.Join(sysLib, "riscv64-linux-gnu"))
	assertContains(t, out, "-L"+sysLib64)
	assertContains(t, out, "-L"+sysLib)
	assertContains(t, out, "Linux system CGO fallback active:")
	if strings.Contains(out, "x86_64-linux-gnu") {
		t.Fatalf("CGO paths should not hardcode the x86_64 Debian fallback:\n%s", out)
	}
	if strings.Contains(out, "ambient") {
		t.Fatalf("Makefile CGO test helper should filter ambient CGO flags:\n%s", out)
	}
}

func TestMakefileLinuxCGOPathsCanBeDisabled(t *testing.T) {
	repoRoot := repoRoot(t)
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	sysInclude := filepath.Join(tmp, "sysinclude")
	if err := os.MkdirAll(filepath.Join(sysInclude, "unicode"), 0o755); err != nil {
		t.Fatalf("mkdir unicode include: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sysInclude, "unicode", "uregex.h"), []byte(""), 0o644); err != nil {
		t.Fatalf("write ICU header: %v", err)
	}
	sysLib := filepath.Join(tmp, "syslib")
	if err := os.MkdirAll(sysLib, 0o755); err != nil {
		t.Fatalf("mkdir syslib: %v", err)
	}

	writeExecutable(t, filepath.Join(binDir, "uname"), "#!/usr/bin/env sh\necho Linux\n")
	writeExecutable(t, filepath.Join(binDir, "dpkg-architecture"), "#!/usr/bin/env sh\necho x86_64-linux-gnu\n")
	writeExecutable(t, filepath.Join(binDir, "cc"), `#!/usr/bin/env sh
case " $* " in
  *" -print-multiarch "*)
    echo x86_64-linux-gnu
    exit 0
    ;;
esac
printf '%s\n' '#include <...> search starts here:' ' /nix/store/include' 'End of search list.' >&2
`)

	out := runMakefileCGOPrintTarget(t, repoRoot, tmp, binDir,
		"SYS_USR_INCLUDE="+sysInclude,
		"SYS_USR_LIB_ROOT="+sysLib,
		"SYS_USR_LIB64_ROOT="+filepath.Join(tmp, "syslib64"),
		"SYS_USR_CGO_FALLBACK=0",
		"CC=cc",
	)
	if out != "CGO_CPPFLAGS=\nCGO_LDFLAGS=\n" {
		t.Fatalf("CGO flags should stay empty when the Linux system fallback is disabled:\n%s", out)
	}
	assertNotContains(t, out, "Linux system CGO fallback active:")
}

func TestMakefileLinuxCGOPathsStayEmptyWhenCompilerSeesSystemRoot(t *testing.T) {
	repoRoot := repoRoot(t)
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	sysInclude := filepath.Join(tmp, "sysinclude")
	if err := os.MkdirAll(filepath.Join(sysInclude, "unicode"), 0o755); err != nil {
		t.Fatalf("mkdir unicode include: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sysInclude, "unicode", "uregex.h"), []byte(""), 0o644); err != nil {
		t.Fatalf("write ICU header: %v", err)
	}
	sysLib := filepath.Join(tmp, "syslib")
	if err := os.MkdirAll(sysLib, 0o755); err != nil {
		t.Fatalf("mkdir syslib: %v", err)
	}

	writeExecutable(t, filepath.Join(binDir, "uname"), "#!/usr/bin/env sh\necho Linux\n")
	writeExecutable(t, filepath.Join(binDir, "dpkg-architecture"), `#!/usr/bin/env sh
touch "$(dirname "$0")/dpkg.ran"
echo x86_64-linux-gnu
`)
	writeExecutable(t, filepath.Join(binDir, "cc"), `#!/usr/bin/env sh
case " $* " in
  *" -print-multiarch "*)
    touch "$(dirname "$0")/cc-multiarch.ran"
    echo x86_64-linux-gnu
    exit 0
    ;;
esac
printf '%s\n' '#include <...> search starts here:' ' `+sysInclude+`' 'End of search list.' >&2
`)

	out := runMakefileCGOPrintTarget(t, repoRoot, tmp, binDir,
		"SYS_USR_INCLUDE="+sysInclude,
		"SYS_USR_LIB_ROOT="+sysLib,
		"SYS_USR_LIB64_ROOT="+filepath.Join(tmp, "syslib64"),
		"CC=cc",
	)
	if out != "CGO_CPPFLAGS=\nCGO_LDFLAGS=\n" {
		t.Fatalf("CGO flags should stay empty when the compiler already sees the system include root:\n%s", out)
	}
	for _, name := range []string{"dpkg.ran", "cc-multiarch.ran"} {
		if _, err := os.Stat(filepath.Join(binDir, name)); err == nil {
			t.Fatalf("Makefile should not run %s when the compiler already sees the system include root", strings.TrimSuffix(name, ".ran"))
		} else if !os.IsNotExist(err) {
			t.Fatalf("stat %s: %v", name, err)
		}
	}
	assertNotContains(t, out, "Linux system CGO fallback active:")
}

func TestMakefileLinuxCGOPathsDeduplicateSystemLibDirs(t *testing.T) {
	repoRoot := repoRoot(t)
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	sysInclude := filepath.Join(tmp, "sysinclude")
	if err := os.MkdirAll(filepath.Join(sysInclude, "unicode"), 0o755); err != nil {
		t.Fatalf("mkdir unicode include: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sysInclude, "unicode", "uregex.h"), []byte(""), 0o644); err != nil {
		t.Fatalf("write ICU header: %v", err)
	}
	sysLib := filepath.Join(tmp, "syslib")
	multiarchLib := filepath.Join(sysLib, "x86_64-linux-gnu")
	for _, dir := range []string{multiarchLib, sysLib} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	writeExecutable(t, filepath.Join(binDir, "uname"), "#!/usr/bin/env sh\necho Linux\n")
	writeExecutable(t, filepath.Join(binDir, "dpkg-architecture"), "#!/usr/bin/env sh\necho x86_64-linux-gnu\n")
	writeExecutable(t, filepath.Join(binDir, "cc"), `#!/usr/bin/env sh
case " $* " in
  *" -print-multiarch "*)
    echo x86_64-linux-gnu
    exit 0
    ;;
esac
printf '%s\n' '#include <...> search starts here:' ' /nix/store/include' 'End of search list.' >&2
`)

	out := runMakefileCGOPrintTarget(t, repoRoot, tmp, binDir,
		"SYS_USR_INCLUDE="+sysInclude,
		"SYS_USR_LIB_ROOT="+sysLib,
		"SYS_USR_LIB64_ROOT="+sysLib,
		"CC=cc",
	)
	ldflags := strings.TrimPrefix(lineWithPrefix(t, out, "CGO_LDFLAGS="), "CGO_LDFLAGS=")
	if count := countExactField(ldflags, "-L"+multiarchLib); count != 1 {
		t.Fatalf("multiarch lib dir appears %d times, want 1:\n%s", count, out)
	}
	if count := countExactField(ldflags, "-L"+sysLib); count != 1 {
		t.Fatalf("system lib dir appears %d times, want 1:\n%s", count, out)
	}
	assertFieldsInOrder(t, ldflags, "-L"+multiarchLib, "-L"+sysLib)
}

func TestMakefileLinuxCGOPathsTreatNestedIncludeAsMissingSystemRoot(t *testing.T) {
	repoRoot := repoRoot(t)
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	sysInclude := filepath.Join(tmp, "sysinclude")
	if err := os.MkdirAll(filepath.Join(sysInclude, "unicode"), 0o755); err != nil {
		t.Fatalf("mkdir unicode include: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sysInclude, "unicode", "uregex.h"), []byte(""), 0o644); err != nil {
		t.Fatalf("write ICU header: %v", err)
	}
	sysLib := filepath.Join(tmp, "syslib")
	if err := os.MkdirAll(sysLib, 0o755); err != nil {
		t.Fatalf("mkdir syslib: %v", err)
	}

	writeExecutable(t, filepath.Join(binDir, "uname"), "#!/usr/bin/env sh\necho Linux\n")
	writeExecutable(t, filepath.Join(binDir, "dpkg-architecture"), "#!/usr/bin/env sh\nexit 1\n")
	writeExecutable(t, filepath.Join(binDir, "cc"), `#!/usr/bin/env sh
case " $* " in
  *" -print-multiarch "*)
    exit 0
    ;;
esac
printf '%s\n' '#include <...> search starts here:' ' `+sysInclude+`/x86_64-linux-gnu' 'End of search list.' >&2
`)

	out := runMakefileCGOPrintTarget(t, repoRoot, tmp, binDir,
		"SYS_USR_INCLUDE="+sysInclude,
		"SYS_USR_LIB_ROOT="+sysLib,
		"SYS_USR_LIB64_ROOT="+filepath.Join(tmp, "syslib64"),
		"CC=cc",
	)
	assertContains(t, out, "CGO_CPPFLAGS=-I"+sysInclude)
	assertContains(t, out, "-L"+sysLib)
}

func TestMakefileLinuxCGOPathsSkipDetectionWhenICUHeaderMissing(t *testing.T) {
	repoRoot := repoRoot(t)
	tmp := t.TempDir()
	binDir := filepath.Join(tmp, "bin")
	if err := os.Mkdir(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	sysInclude := filepath.Join(tmp, "sysinclude")
	if err := os.MkdirAll(sysInclude, 0o755); err != nil {
		t.Fatalf("mkdir sysinclude: %v", err)
	}
	writeExecutable(t, filepath.Join(binDir, "uname"), "#!/usr/bin/env sh\necho Linux\n")
	writeExecutable(t, filepath.Join(binDir, "dpkg-architecture"), `#!/usr/bin/env sh
touch "$(dirname "$0")/dpkg.ran"
echo x86_64-linux-gnu
`)
	writeExecutable(t, filepath.Join(binDir, "cc"), `#!/usr/bin/env sh
touch "$(dirname "$0")/cc.ran"
exit 0
`)

	out := runMakefileCGOPrintTarget(t, repoRoot, tmp, binDir,
		"SYS_USR_INCLUDE="+sysInclude,
		"SYS_USR_LIB_ROOT="+filepath.Join(tmp, "syslib"),
		"SYS_USR_LIB64_ROOT="+filepath.Join(tmp, "syslib64"),
		"CC=cc",
	)
	if out != "CGO_CPPFLAGS=\nCGO_LDFLAGS=\n" {
		t.Fatalf("CGO flags should stay empty when the ICU header is absent:\n%s", out)
	}
	for _, name := range []string{"dpkg.ran", "cc.ran"} {
		if _, err := os.Stat(filepath.Join(binDir, name)); err == nil {
			t.Fatalf("Makefile should not run %s when the ICU header is absent", strings.TrimSuffix(name, ".ran"))
		} else if !os.IsNotExist(err) {
			t.Fatalf("stat %s: %v", name, err)
		}
	}
}

func runMakefileCGOPrintTarget(t *testing.T, repoRoot, tmp, binDir string, args ...string) string {
	t.Helper()
	makefile, err := os.ReadFile(filepath.Join(repoRoot, "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	testMakefile := filepath.Join(tmp, "Makefile")
	makefileContent := string(makefile) + `
.PHONY: print-cgo-flags
print-cgo-flags:
	@printf 'CGO_CPPFLAGS=%s\n' '$(CGO_CPPFLAGS)'
	@printf 'CGO_LDFLAGS=%s\n' '$(CGO_LDFLAGS)'
`
	if err := os.WriteFile(testMakefile, []byte(makefileContent), 0o644); err != nil {
		t.Fatalf("write test Makefile: %v", err)
	}

	// Write a fake gc stub so the Nix/Flox ICU detection block (which runs
	// `ldd $(command -v gc)`) finds a shell script rather than the real binary.
	// ldd on a shell script emits nothing useful, so _NIX_ICU_RT resolves to ""
	// and the Nix block stays inert — letting the SYS_USR_CGO_FALLBACK logic
	// under test run unobstructed.
	writeExecutable(t, filepath.Join(binDir, "gc"), "#!/bin/sh\n")

	cmdArgs := append([]string{"--no-print-directory", "-f", testMakefile, "print-cgo-flags"}, args...)
	cmd := makeCommand(cmdArgs...)
	cmd.Dir = repoRoot
	cmd.Env = append(filteredMakefileCGOTestEnv(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"HOME="+filepath.Join(tmp, "home"),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make print-cgo-flags failed: %v\n%s", err, out)
	}
	return string(out)
}

func makeCommand(args ...string) *exec.Cmd {
	cmd := testCommand("make", args...)
	if os.Getenv("TEST_TMPDIR") != "" {
		cmd.Env = withSharedGoModuleCache(os.Environ())
	}
	return cmd
}

func testCommand(name string, args ...string) *exec.Cmd {
	return exec.Command(name, args...)
}

func filteredMakefileCGOTestEnv() []string {
	env := os.Environ()
	filtered := make([]string, 0, len(env))
	for _, entry := range env {
		if strings.HasPrefix(entry, "CGO_") {
			continue
		}
		filtered = append(filtered, entry)
	}
	// The Makefile's CGO probes invoke `go env`; with an isolated HOME that
	// would download a toolchain into t.TempDir(), whose read-only module
	// cache files then defeat TempDir cleanup. Pin the local toolchain and
	// keep any module-cache writes out of the temp home.
	return append(filtered,
		"GOTOOLCHAIN=local",
		"GOMODCACHE="+filepath.Join(os.TempDir(), "gc-makefile-cgo-gomodcache"),
	)
}

func assertContains(t *testing.T, haystack, needle string) {
	t.Helper()
	if !strings.Contains(haystack, needle) {
		t.Fatalf("output missing %q:\n%s", needle, haystack)
	}
}

func assertNotContains(t *testing.T, haystack, needle string) {
	t.Helper()
	if strings.Contains(haystack, needle) {
		t.Fatalf("output contains %q:\n%s", needle, haystack)
	}
}

func lineWithPrefix(t *testing.T, output, prefix string) string {
	t.Helper()
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	t.Fatalf("output missing line prefix %q:\n%s", prefix, output)
	return ""
}

func countExactField(fields, want string) int {
	count := 0
	for _, field := range strings.Fields(fields) {
		if field == want {
			count++
		}
	}
	return count
}

func assertFieldsInOrder(t *testing.T, fields string, want ...string) {
	t.Helper()
	allFields := strings.Fields(fields)
	next := 0
	for _, field := range allFields {
		if field == want[next] {
			next++
			if next == len(want) {
				return
			}
		}
	}
	t.Fatalf("fields are not in required order %v:\n%s", want, fields)
}

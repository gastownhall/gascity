// Package testunit decides which compile units may judge a whole package.
//
// Bazel compiles a Go package twice when it has internal tests: the library
// alone (go_library) and the library plus its _test.go files (go_test's
// internal archive). nogo analyzes both. golangci-lint, like `go vet`, analyzes
// only the test variant of a package that has tests, so an unexported helper
// or parameter used only from tests is not "unused" there. Analyzers whose
// verdict depends on every caller in the package (unused, unparam) therefore
// report from units that contain test files.
//
// A package with no internal test files has no such unit, and nothing outside
// its library can use an unexported name, so they report from its library unit
// too. A library unit cannot tell the two cases apart by itself (its sandbox
// holds only its own files), so the packages without internal tests are listed
// in Untested.
package testunit

import (
	"strings"

	"golang.org/x/tools/go/analysis"
)

// hasTestFiles reports whether the pass's compile unit includes _test.go files.
func hasTestFiles(pass *analysis.Pass) bool {
	for _, f := range pass.Files {
		if strings.HasSuffix(pass.Fset.File(f.Pos()).Name(), "_test.go") {
			return true
		}
	}
	return false
}

// SeesEveryCaller reports whether the pass's compile unit holds every file
// that can use the package's unexported names.
func SeesEveryCaller(pass *analysis.Pass) bool {
	return hasTestFiles(pass) || Untested[pass.Pkg.Path()]
}

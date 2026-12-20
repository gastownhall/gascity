package formula

import (
	"fmt"

	semver "github.com/Masterminds/semver/v3"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// inputLifecycleCompilerCapability is the first formula compiler capability
// that compiles input_lifecycle; lastCompilerWithoutInputLifecycle is the
// graph compiler before it, which ignores the top-level key and would compile
// the workflow as externally owned.
const (
	inputLifecycleCompilerCapability  = "2.1.0"
	lastCompilerWithoutInputLifecycle = "2.0.0"
	inputLifecycleRequirement         = ">=" + inputLifecycleCompilerCapability
)

// validateInputLifecycleDeclaration checks one formula's own input_lifecycle
// declaration: the value is external or graph, and only a workflow declares
// it (expansions and aspects contribute steps to another formula's root and
// own no input).
func validateInputLifecycleDeclaration(f *Formula) []string {
	switch f.InputLifecycle {
	case "":
		return nil
	case beadmeta.InputLifecycleExternal, beadmeta.InputLifecycleGraph:
	default:
		return []string{fmt.Sprintf("input_lifecycle: invalid value %q (must be %s or %s)",
			f.InputLifecycle, beadmeta.InputLifecycleExternal, beadmeta.InputLifecycleGraph)}
	}
	if f.Type == TypeExpansion || f.Type == TypeAspect {
		return []string{fmt.Sprintf("input_lifecycle: not allowed on %s formulas (declare it on the workflow)", f.Type)}
	}
	return nil
}

// validateInputLifecycleRequirement checks a resolved formula's
// input_lifecycle against its composed compiler requirements: a declaration
// needs a graph-compiler requirement that also excludes every compiler older
// than inputLifecycleCompilerCapability, so no compiler that would drop the
// declaration can compile the formula.
func validateInputLifecycleRequirement(f *Formula) error {
	if f == nil || f.InputLifecycle == "" {
		return nil
	}
	excludesOlder, err := compilerConstraintsExclude(f, lastCompilerWithoutInputLifecycle)
	if err != nil {
		return err
	}
	if UsesGraphCompiler(f) && excludesOlder {
		return nil
	}
	return fmt.Errorf("formula %q: input_lifecycle = %q requires [requires] formula_compiler = %q; compilers before %s ignore the declaration and would compile the workflow without it",
		f.Formula, f.InputLifecycle, inputLifecycleRequirement, inputLifecycleCompilerCapability)
}

// compilerConstraintsExclude reports whether f's compiler requirements reject
// the compiler capability version.
func compilerConstraintsExclude(f *Formula, version string) (bool, error) {
	v, err := semver.NewVersion(version)
	if err != nil {
		return false, fmt.Errorf("formula %q: parsing compiler capability %q: %w", f.Formula, version, err)
	}
	constraints, err := formulaCompilerConstraints(f)
	if err != nil {
		return false, err
	}
	for _, candidate := range constraints {
		constraint, err := semver.NewConstraint(candidate.Raw)
		if err != nil {
			return false, invalidFormulaCompilerRequirement(candidate.Raw, err)
		}
		if !constraint.Check(v) {
			return true, nil
		}
	}
	return false, nil
}

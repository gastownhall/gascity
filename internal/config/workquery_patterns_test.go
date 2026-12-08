package config

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/pattern"
	"mvdan.cc/sh/v3/syntax"
)

// TestGeneratedQueryPatternsCompile translates every shell pattern in the
// default generated queries the way the embedded interpreter (internal/genshell,
// which runs these programs in-process on Windows) translates it, and compiles
// the result. The interpreter compiles that translation with
// regexp.MustCompile, so a pattern it mistranslates panics the whole query:
// mvdan.cc/sh/v3 v3.13.1 dropped the closing bracket of a negated bracket
// expression that holds a character class, and the identity loop's
// *[![:space:]]* then crashed every `gc hook` on Windows.
func TestGeneratedQueryPatternsCompile(t *testing.T) {
	bd105 := BeadsConfig{BDCompatibility: BeadsBDCompatibility105}
	topologies := []struct {
		name string
		topo QueryTopology
	}{
		{"bd104", QueryTopology{}},
		{"bd105", QueryTopology{Beads: bd105}},
		{"bd105-federated", QueryTopology{Beads: bd105, FederatedReady: true}},
	}
	seen := map[shellPattern]bool{}
	for _, shape := range parityAgentShapes() {
		for _, v := range parityVariants() {
			if v.override(shape.agent) != "" {
				continue
			}
			for _, tt := range topologies {
				name := shape.name + "/" + v.name + "/" + tt.name
				script := generatedQueryScript(t, name, v.forTopo(shape.agent, tt.topo))
				for _, p := range shellPatterns(t, name, script) {
					if seen[p] {
						continue
					}
					seen[p] = true
					if err := compileShellPattern(p.text, p.mode); err != nil {
						t.Errorf("%s: pattern %q does not compile: %v", name, p.text, err)
					}
				}
			}
		}
	}
	if !seen[shellPattern{text: "*[![:space:]]*", mode: pattern.EntireString | pattern.ExtendedOperators}] {
		t.Fatalf("the identity loop's whitespace pattern was not among the %d patterns found; the walk is not reaching the generated queries", len(seen))
	}
	t.Logf("checked %d distinct patterns", len(seen))
}

// generatedQueryScript returns the script a generated command runs: the
// SCRIPT of `sh -c SCRIPT ...`, or the command itself for a recovery hook,
// which runs whole as `sh -c command`.
func generatedQueryScript(t *testing.T, name, command string) string {
	t.Helper()
	file, err := syntax.NewParser(syntax.Variant(syntax.LangPOSIX)).Parse(strings.NewReader(command), "")
	if err != nil {
		t.Fatalf("%s: parsing command: %v", name, err)
	}
	if len(file.Stmts) == 1 {
		if call, ok := file.Stmts[0].Cmd.(*syntax.CallExpr); ok && len(call.Args) >= 3 {
			args, err := expand.Fields(&expand.Config{}, call.Args[:3]...)
			if err == nil && len(args) == 3 && args[0] == "sh" && args[1] == "-c" {
				return args[2]
			}
		}
	}
	return command
}

type shellPattern struct {
	text string
	mode pattern.Mode
}

// shellPatterns returns every pattern in script with the translation mode the
// interpreter uses for it: case items and [[ == ]] / [[ != ]] match the whole
// string with extended operators, and ${x#p} / ${x%p} trims translate p alone.
func shellPatterns(t *testing.T, name, script string) []shellPattern {
	t.Helper()
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(script), "")
	if err != nil {
		t.Fatalf("%s: parsing script: %v", name, err)
	}
	var out []shellPattern
	add := func(word *syntax.Word, mode pattern.Mode) {
		text, err := expand.Pattern(&expand.Config{}, word)
		if err != nil {
			t.Errorf("%s: expanding pattern word: %v", name, err)
			return
		}
		out = append(out, shellPattern{text: text, mode: mode})
	}
	const whole = pattern.EntireString | pattern.ExtendedOperators
	syntax.Walk(file, func(node syntax.Node) bool {
		switch x := node.(type) {
		case *syntax.CaseClause:
			for _, item := range x.Items {
				for _, word := range item.Patterns {
					add(word, whole)
				}
			}
		case *syntax.BinaryTest:
			if x.Op == syntax.TsMatch || x.Op == syntax.TsNoMatch {
				if word, ok := x.Y.(*syntax.Word); ok {
					add(word, whole)
				}
			}
		case *syntax.ParamExp:
			if x.Exp != nil {
				switch x.Exp.Op {
				case syntax.RemSmallPrefix, syntax.RemSmallSuffix:
					add(x.Exp.Word, pattern.Shortest)
				case syntax.RemLargePrefix, syntax.RemLargeSuffix:
					add(x.Exp.Word, 0)
				}
			}
			if x.Repl != nil {
				add(x.Repl.Orig, 0)
			}
		}
		return true
	})
	return out
}

// compileShellPattern translates pat as the interpreter does and compiles the
// translation. A !(...) group is left to the interpreter's own matcher.
func compileShellPattern(pat string, mode pattern.Mode) error {
	expr, err := pattern.Regexp(pat, mode)
	var negated *pattern.NegExtGlobError
	if errors.As(err, &negated) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = regexp.Compile(expr)
	return err
}

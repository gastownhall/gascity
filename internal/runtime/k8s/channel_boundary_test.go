package k8s

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bazeltest"
)

// TestChannelSteadyExecUsesOneChokePoint owns T23. Start, staging, CopyTo's
// staging helpers and warm-pod Relaunch deliberately remain on SPDY at P2.
func TestChannelSteadyExecUsesOneChokePoint(t *testing.T) {
	startPath := map[string]bool{
		"Start": true, "runPodPostLaunchSetup": true, "Relaunch": true,
		"waitForTmux": true, "initCityInPod": true, "applyPodRigProjection": true,
		"writePodCityPrefix": true, "writeRemoteStageInPod": true,
		"initBeadsInPod": true, "verifyBeadsInPod": true,
		"stageFiles": true, "waitForExecReady": true,
		"copyDirToPodInternal": true, "copyToPod": true,
	}
	steady := map[string]bool{
		"IsRunning": true, "ObserveLivenessWithError": true, "IsAttached": true,
		"ProcessAlive": true, "SetMeta": true, "GetMeta": true,
		"getPodIdentityMeta": true, "RemoveMeta": true,
		"probeTmuxLiveness": true, "Exec": true,
	}
	dir := filepath.Join(bazeltest.RepoRoot(t), "internal", "runtime", "k8s")
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("listing declared provider sources: %v (%d files)", err, len(paths))
	}
	fset := token.NewFileSet()
	chokePoints := map[string]bool{}
	seenSteady := map[string]bool{}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", path, err)
		}
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Body == nil {
				continue
			}
			name := function.Name.Name
			if steady[name] {
				seenSteady[name] = true
			}
			ast.Inspect(function.Body, func(node ast.Node) bool {
				selector, ok := node.(*ast.SelectorExpr)
				if !ok || selector.Sel.Name != "execInPod" || startPath[name] {
					return true
				}
				if steady[name] {
					t.Errorf("%s: %s bypasses channel selection with direct execInPod", fset.Position(selector.Pos()), name)
					return true
				}
				if function.Recv == nil || ast.IsExported(name) {
					t.Errorf("%s: direct execInPod outside start path must belong to one unexported Provider choke point", fset.Position(selector.Pos()))
					return true
				}
				receiver := function.Recv.List[0].Type
				if pointer, ok := receiver.(*ast.StarExpr); ok {
					receiver = pointer.X
				}
				if ident, ok := receiver.(*ast.Ident); !ok || ident.Name != "Provider" {
					t.Errorf("%s: direct execInPod outside Provider/start path", fset.Position(selector.Pos()))
					return true
				}
				chokePoints[name] = true
				return true
			})
		}
	}
	for name := range steady {
		if !seenSteady[name] {
			t.Errorf("source scan did not find required steady-state site %s", name)
		}
	}
	if len(chokePoints) != 1 {
		t.Errorf("direct SPDY exec owners outside start path = %v, want exactly one unexported Provider choke point", chokePoints)
	}
}

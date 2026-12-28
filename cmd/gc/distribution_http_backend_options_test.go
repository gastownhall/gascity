package main

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"os"
	"strings"
	"testing"
)

// internal/beads' delegated-auth integration test
// (library_backend_delegated_auth_integration_test.go) registers the http
// backend itself, because that package cannot import cmd/gc, with a copy of
// registerHTTPBackend's bdhttp.Options in delegatedAuthGCHTTPOptions.
//
// This test pins registerHTTPBackend's Options literal, compared token by
// token (layout, line breaks and a trailing comma are ignored) so
// reformatting alone does not trip it. A change to
// the Options fails it, naming the copy to update along with the expectation
// below. It reads only gc's side: it cannot see the copy itself.
func TestRegisterHTTPBackendOptionsMatchTheDelegatedAuthMirror(t *testing.T) {
	const want = `bdhttp.Options{UserAgent: "gc/" + version + " " + bdhttp.UserAgentSuffix}`
	src, err := os.ReadFile("distribution_http_backend.go")
	if err != nil {
		t.Fatalf("reading distribution_http_backend.go: %v", err)
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "distribution_http_backend.go", src, 0)
	if err != nil {
		t.Fatalf("parsing distribution_http_backend.go: %v", err)
	}
	var got []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Register" {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "bdhttp" || len(call.Args) != 1 {
			return true
		}
		arg := call.Args[0]
		got = append(got, goTokens(src[fset.Position(arg.Pos()).Offset:fset.Position(arg.End()).Offset]))
		return true
	})
	if len(got) != 1 {
		t.Fatalf("distribution_http_backend.go calls bdhttp.Register %d times, want 1", len(got))
	}
	if normalized := goTokens([]byte(want)); got[0] != normalized {
		t.Fatalf("registerHTTPBackend's Options changed:\n  %s\nwant:\n  %s\nUpdate delegatedAuthGCHTTPOptions in internal/beads/library_backend_delegated_auth_integration_test.go to match, then this expectation.", got[0], normalized)
	}
}

// goTokens renders Go source as its tokens joined by single spaces, dropping
// automatic semicolons and a comma that only precedes a closing brace, so
// two layouts of the same expression compare equal.
func goTokens(src []byte) string {
	var s scanner.Scanner
	fset := token.NewFileSet()
	s.Init(fset.AddFile("", fset.Base(), len(src)), src, nil, 0)
	var toks []string
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.SEMICOLON && lit == "\n" {
			continue
		}
		if tok == token.RBRACE && len(toks) > 0 && toks[len(toks)-1] == "," {
			toks = toks[:len(toks)-1]
		}
		if lit == "" {
			lit = tok.String()
		}
		toks = append(toks, lit)
	}
	return strings.Join(toks, " ")
}

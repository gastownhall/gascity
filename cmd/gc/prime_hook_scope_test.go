package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// buildPrimeHookScopeCity builds a city directory and a config whose declared
// rigs carry raw paths exactly as a city load would (relative paths resolve
// against the city; the classifier resolves them itself). Each rig is a
// {name, path} pair. The worktree-root overrides are cleared so the default
// <city>/.gc/worktrees root applies unless a test sets one.
func buildPrimeHookScopeCity(t *testing.T, rigs ...[2]string) (*config.City, string) {
	t.Helper()
	for _, key := range []string{"GC_WORKTREES_DIR", "T3CODE_WORKTREES_DIR", "T3CODE_HOME"} {
		t.Setenv(key, "")
	}
	td := t.TempDir()
	city := &config.City{Rigs: make([]config.Rig, 0, len(rigs))}
	for _, r := range rigs {
		path := r[1]
		if !filepath.IsAbs(path) {
			path = filepath.Join(td, path)
		}
		city.Rigs = append(city.Rigs, config.Rig{Name: r[0], Path: path})
	}
	return city, td
}

func TestPrimeHookDirScope(t *testing.T) {
	newCase := func(t *testing.T) (*config.City, string) {
		t.Helper()
		return buildPrimeHookScopeCity(t,
			[2]string{"rig-a", "rigs/a"},
			[2]string{"rig-b", "rigs/b"},
		)
	}
	ensureDir := func(t *testing.T, dirs ...string) {
		t.Helper()
		for _, d := range dirs {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatalf("MkdirAll(%s): %v", d, err)
			}
		}
	}

	t.Run("rig checkout inside the city", func(t *testing.T) {
		cfg, td := newCase(t)
		ensureDir(t, filepath.Join(td, "rigs", "a", "w"))
		if got := primeHookDirScope(cfg, td, filepath.Join(td, "rigs", "a", "w")); got.kind != primeHookScopeRig || got.rig != "rig-a" {
			t.Fatalf("scope = %+v, want rig rig-a", got)
		}
	})

	t.Run("city root and city-only paths classify city", func(t *testing.T) {
		cfg, td := newCase(t)
		ensureDir(t, filepath.Join(td, "docs"))
		for _, dir := range []string{td, filepath.Join(td, "docs"), filepath.Join(td, ".gc", "agents", "x")} {
			if got := primeHookDirScope(cfg, td, dir); got.kind != primeHookScopeCity {
				t.Fatalf("scope(%s) = %+v, want city", dir, got)
			}
		}
	})

	t.Run("rig outside the city", func(t *testing.T) {
		cfg, td := newCase(t)
		outside := t.TempDir()
		rigPath := filepath.Join(outside, "ext-rig")
		cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "ext", Path: rigPath})
		ensureDir(t, filepath.Join(rigPath, "sub"))
		if got := primeHookDirScope(cfg, td, filepath.Join(rigPath, "sub")); got.kind != primeHookScopeRig || got.rig != "ext" {
			t.Fatalf("scope = %+v, want rig ext", got)
		}
	})

	t.Run("nested rigs longest match wins", func(t *testing.T) {
		cfg, td := newCase(t)
		cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "rig-a-nested", Path: filepath.Join(td, "rigs", "a", "nested")})
		ensureDir(t, filepath.Join(td, "rigs", "a", "nested", "w"))
		if got := primeHookDirScope(cfg, td, filepath.Join(td, "rigs", "a", "nested", "w")); got.rig != "rig-a-nested" {
			t.Fatalf("scope = %+v, want the nested (longest) rig rig-a-nested", got)
		}
		if got := primeHookDirScope(cfg, td, filepath.Join(td, "rigs", "a", "w")); got.rig != "rig-a" {
			t.Fatalf("scope = %+v, want enclosing rig rig-a", got)
		}
	})

	t.Run("sibling rig boundary", func(t *testing.T) {
		cfg, td := buildPrimeHookScopeCity(t,
			[2]string{"alpha", "alpha"},
			[2]string{"alpha2", "alpha2"},
		)
		ensureDir(t, filepath.Join(td, "alpha", "w"), filepath.Join(td, "alpha2", "w"))
		if got := primeHookDirScope(cfg, td, filepath.Join(td, "alpha2", "w")); got.rig != "alpha2" {
			t.Fatalf("scope = %+v, want rig alpha2 (prefix boundary respected)", got)
		}
	})

	t.Run("rig worktree roots", func(t *testing.T) {
		cfg, td := newCase(t)
		ensureDir(t, filepath.Join(td, ".gc", "worktrees", "rig-b", "p1"))
		if got := primeHookDirScope(cfg, td, filepath.Join(td, ".gc", "worktrees", "rig-b", "p1")); got.kind != primeHookScopeRig || got.rig != "rig-b" {
			t.Fatalf("scope = %+v, want rig rig-b", got)
		}
	})

	t.Run("rig worktree root with sanitized rig name", func(t *testing.T) {
		cfg, td := buildPrimeHookScopeCity(t, [2]string{"team.rig", "rigs/team-rig"})
		ensureDir(t, filepath.Join(td, ".gc", "worktrees", "team__rig", "p1"))
		if got := primeHookDirScope(cfg, td, filepath.Join(td, ".gc", "worktrees", "team__rig", "p1")); got.kind != primeHookScopeRig || got.rig != "team.rig" {
			t.Fatalf("scope = %+v, want rig team.rig via its sanitized worktree name", got)
		}
	})

	t.Run("rig rooted at the city cedes a nested rig's worktrees", func(t *testing.T) {
		cfg, td := buildPrimeHookScopeCity(t,
			[2]string{"rig-a", "."},
			[2]string{"rig-b", "rigs/b"},
		)
		cwd := filepath.Join(td, ".gc", "worktrees", "rig-b", "p1")
		ensureDir(t, cwd)
		if got := primeHookDirScope(cfg, td, cwd); got.kind != primeHookScopeRig || got.rig != "rig-b" {
			t.Fatalf("scope = %+v, want rig rig-b: its worktree root is a longer match than rig-a's checkout at the city root", got)
		}
	})

	t.Run("configured worktrees root outside the city", func(t *testing.T) {
		cfg, td := newCase(t)
		wts := t.TempDir()
		t.Setenv("GC_WORKTREES_DIR", wts)
		ensureDir(t, filepath.Join(wts, "rig-a", "p1"))
		if got := primeHookDirScope(cfg, td, filepath.Join(wts, "rig-a", "p1")); got.kind != primeHookScopeRig || got.rig != "rig-a" {
			t.Fatalf("scope = %+v, want rig rig-a under the configured worktrees root", got)
		}
	})

	t.Run("beads redirect names the rig", func(t *testing.T) {
		cfg, td := newCase(t)
		ensureDir(t, filepath.Join(td, "rigs", "a", ".beads"), filepath.Join(td, "wt", "x", ".beads"))
		redirect := filepath.Join(filepath.Join(td, "wt", "x"), ".beads", "redirect")
		if err := os.WriteFile(redirect, []byte(filepath.Join(td, "rigs", "a", ".beads")), 0o644); err != nil {
			t.Fatalf("WriteFile(redirect): %v", err)
		}
		if got := primeHookDirScope(cfg, td, filepath.Join(td, "wt", "x")); got.kind != primeHookScopeRig || got.rig != "rig-a" {
			t.Fatalf("scope = %+v, want rig rig-a via the redirect", got)
		}
	})

	t.Run("redirect to the city store stays city", func(t *testing.T) {
		cfg, td := newCase(t)
		ensureDir(t, filepath.Join(td, ".beads"), filepath.Join(td, "wt2", "x", ".beads"))
		if err := os.WriteFile(filepath.Join(td, "wt2", "x", ".beads", "redirect"), []byte(filepath.Join(td, ".beads")), 0o644); err != nil {
			t.Fatalf("WriteFile(redirect): %v", err)
		}
		if got := primeHookDirScope(cfg, td, filepath.Join(td, "wt2", "x")); got.kind != primeHookScopeCity {
			t.Fatalf("scope = %+v, want city for a redirect to the city's own store", got)
		}
	})

	t.Run("redirect to an undeclared store stays city", func(t *testing.T) {
		cfg, td := newCase(t)
		undeclared := t.TempDir()
		ensureDir(t, filepath.Join(undeclared, ".beads"), filepath.Join(td, "wt3", "x", ".beads"))
		if err := os.WriteFile(filepath.Join(td, "wt3", "x", ".beads", "redirect"), []byte(filepath.Join(undeclared, ".beads")), 0o644); err != nil {
			t.Fatalf("WriteFile(redirect): %v", err)
		}
		if got := primeHookDirScope(cfg, td, filepath.Join(td, "wt3", "x")); got.kind != primeHookScopeCity {
			t.Fatalf("scope = %+v, want city when the redirect points outside declared rigs", got)
		}
	})

	t.Run("unrelated directory classifies none", func(t *testing.T) {
		cfg, td := newCase(t)
		elsewhere := t.TempDir()
		if got := primeHookDirScope(cfg, td, filepath.Join(elsewhere, "w")); got.kind != primeHookScopeNone {
			t.Fatalf("scope = %+v, want none", got)
		}
	})

	t.Run("symlinked prefix both directions", func(t *testing.T) {
		cfg, td := newCase(t)
		ensureDir(t, filepath.Join(td, "rigs", "a", "w"))
		link := filepath.Join(t.TempDir(), "link-to-rig-a")
		if err := os.Symlink(filepath.Join(td, "rigs", "a"), link); err != nil {
			t.Skipf("symlink: %v", err)
		}
		viaLink := primeHookDirScope(cfg, td, filepath.Join(link, "w"))
		physical := primeHookDirScope(cfg, td, filepath.Join(td, "rigs", "a", "w"))
		if viaLink.kind != primeHookScopeRig || viaLink.rig != "rig-a" {
			t.Fatalf("scope via link = %+v, want rig rig-a", viaLink)
		}
		if viaLink != physical {
			t.Fatalf("scope via link %+v and physical %+v disagree", viaLink, physical)
		}
	})

	t.Run("symlink loop is deterministic and terminal", func(t *testing.T) {
		cfg, td := newCase(t)
		home := t.TempDir()
		loop := filepath.Join(home, "loop")
		if err := os.Symlink(loop, loop); err != nil {
			t.Skipf("symlink: %v", err)
		}
		got := primeHookDirScope(cfg, td, filepath.Join(loop, "x"))
		if got.kind != primeHookScopeNone {
			t.Fatalf("scope = %+v, want none for a lexical path outside the city", got)
		}
	})

	t.Run("unreadable parent classifies lexically", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root reads through chmod 000; the row only exercises the non-root fallback")
		}
		cfg, td := newCase(t)
		secret := filepath.Join(td, "secret", "rig-a")
		if err := os.MkdirAll(secret, 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", secret, err)
		}
		if err := os.Chmod(filepath.Join(td, "secret"), 0o000); err != nil {
			t.Fatalf("chmod: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(td, "secret"), 0o755) })
		cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "secret-rig", Path: secret})
		got := primeHookDirScope(cfg, td, filepath.Join(secret, "w"))
		if got.kind != primeHookScopeRig || got.rig != "secret-rig" {
			t.Fatalf("scope = %+v, want rig secret-rig by lexical containment", got)
		}
	})

	t.Run("not-yet-existing subdirectory of a rig", func(t *testing.T) {
		cfg, td := newCase(t)
		ensureDir(t, filepath.Join(td, "rigs", "a"))
		if got := primeHookDirScope(cfg, td, filepath.Join(td, "rigs", "a", "notyet", "deep")); got.kind != primeHookScopeRig || got.rig != "rig-a" {
			t.Fatalf("scope = %+v, want rig rig-a", got)
		}
	})
}

func TestPrimeHookIdentityMismatch(t *testing.T) {
	build := func(t *testing.T) (*config.City, string) {
		t.Helper()
		return buildPrimeHookScopeCity(t,
			[2]string{"rig-a", "rigs/a"},
			[2]string{"rig-b", "rigs/b"},
		)
	}
	ensureDir := func(t *testing.T, dirs ...string) {
		t.Helper()
		for _, d := range dirs {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatalf("MkdirAll(%s): %v", d, err)
			}
		}
	}

	t.Run("same directory in every scope kind never mismatches", func(t *testing.T) {
		cfg, td := build(t)
		ensureDir(t,
			filepath.Join(td, "rigs", "a", "w"),
			filepath.Join(td, ".gc", "worktrees", "rig-b", "p1"),
		)
		for _, dir := range []string{
			td,
			filepath.Join(td, "rigs", "a", "w"),
			filepath.Join(td, ".gc", "worktrees", "rig-b", "p1"),
		} {
			cwdScope, selfScope, mismatch := primeHookIdentityMismatch(cfg, td, dir, dir)
			if mismatch {
				t.Fatalf("dir %s: cwdScope %+v vs selfScope %+v reported a mismatch for identical directories", dir, cwdScope, selfScope)
			}
		}
	})

	t.Run("city self with rig cwd mismatches", func(t *testing.T) {
		cfg, td := build(t)
		ensureDir(t, filepath.Join(td, "rigs", "b", "w"), filepath.Join(td, ".gc", "worktrees", "rig-b", "p1"))
		for _, cwd := range []string{
			filepath.Join(td, "rigs", "b", "w"),
			filepath.Join(td, ".gc", "worktrees", "rig-b", "p1"),
		} {
			if _, _, mismatch := primeHookIdentityMismatch(cfg, td, cwd, td); !mismatch {
				t.Fatalf("cwd %s with city self dir: want mismatch", cwd)
			}
		}
	})

	t.Run("one rig self with another rig cwd mismatches", func(t *testing.T) {
		cfg, td := build(t)
		ensureDir(t, filepath.Join(td, "rigs", "a", "w"), filepath.Join(td, "rigs", "b", "w"))
		if _, _, mismatch := primeHookIdentityMismatch(cfg, td, filepath.Join(td, "rigs", "b", "w"), filepath.Join(td, "rigs", "a", "w")); !mismatch {
			t.Fatal("want mismatch between two different rigs")
		}
	})

	t.Run("a rig checkout and that rig's worktree are one identity", func(t *testing.T) {
		cfg, td := build(t)
		ensureDir(t, filepath.Join(td, "rigs", "a", "w"), filepath.Join(td, ".gc", "worktrees", "rig-a", "p1"))
		cwdScope, selfScope, mismatch := primeHookIdentityMismatch(cfg, td, filepath.Join(td, ".gc", "worktrees", "rig-a", "p1"), filepath.Join(td, "rigs", "a", "w"))
		if mismatch {
			t.Fatalf("cwdScope %+v vs selfScope %+v: a rig's worktree and checkout are the same identity", cwdScope, selfScope)
		}
	})

	t.Run("no opinion without either side", func(t *testing.T) {
		cfg, td := build(t)
		ensureDir(t, filepath.Join(td, "rigs", "a", "w"))
		if _, _, mismatch := primeHookIdentityMismatch(cfg, td, "", filepath.Join(td, "rigs", "a", "w")); mismatch {
			t.Fatal("empty hook cwd must leave the guard without an opinion")
		}
		if _, _, mismatch := primeHookIdentityMismatch(cfg, td, filepath.Join(td, "rigs", "b", "w"), ""); mismatch {
			t.Fatal("empty self dir must leave the guard without an opinion")
		}
	})

	t.Run("no opinion when the cwd classifies to none", func(t *testing.T) {
		cfg, td := build(t)
		ensureDir(t, filepath.Join(td, "rigs", "a", "w"))
		elsewhere := t.TempDir()
		if _, _, mismatch := primeHookIdentityMismatch(cfg, td, filepath.Join(elsewhere, "w"), filepath.Join(td, "rigs", "a", "w")); mismatch {
			t.Fatal("a cwd outside the city and its rigs must leave the guard without an opinion")
		}
	})
}

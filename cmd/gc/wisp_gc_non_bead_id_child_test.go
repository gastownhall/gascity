package main

import (
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

// A closed root on a bd store whose closure holds an open child with an id
// the store never addresses as a bead id ("tst-e/f": bd accepts it given
// explicitly, and bd 1.5 reads it back as a path rather than a bead id). The
// level walk cannot read that child by id, so the purge must fail rather than
// read it as gone: deleting the root and its closed members would strand the
// open child.
func TestWispGCClosureDeleteKeepsARootWhoseChildCannotBeReadByID(t *testing.T) {
	fb := beadstest.NewFakeBd()
	bd := beads.NewBdStore("/fake-bd", fb.Run)
	mk := func(b beads.Bead) beads.Bead {
		t.Helper()
		c, err := bd.Create(b)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	root := mk(beads.Bead{Title: "root", Type: "molecule"})
	closedStep := mk(beads.Bead{Title: "closed step", Type: "step", ParentID: root.ID})
	openChild := mk(beads.Bead{ID: "tst-e/f", Title: "open child", Type: "step", ParentID: root.ID})
	if openChild.ID != "tst-e/f" {
		t.Fatalf("fixture child id = %q, want tst-e/f", openChild.ID)
	}
	for _, id := range []string{closedStep.ID, root.ID} {
		if err := bd.Close(id); err != nil {
			t.Fatalf("close %s: %v", id, err)
		}
	}
	cache := beads.NewCachingStore(bd, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !childrenFollowParentChildDeps(cache) {
		t.Fatal("a cached bd store must take the level walk")
	}

	if err := deleteExpiredBeadClosureFrom(cache, root.ID, nil); err == nil {
		t.Fatal("deleteExpiredBeadClosureFrom succeeded over a closure whose open child it cannot read by id")
	}
	for _, id := range []string{root.ID, closedStep.ID, openChild.ID} {
		if _, err := fb.Bead(id); err != nil {
			t.Errorf("bead %s is gone after a refused purge: %v", id, err)
		}
	}
}

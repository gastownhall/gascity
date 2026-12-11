//go:build integration

package main

// PHASE3 P3-20 against a real bd: the proxied-native lane opens a bd 1.4 proxy
// natively through the linked beads library's own proxied arm, which speaks
// bd's BDPROXY1 handshake, rather than plain-dialing a data port bd 1.4 serves
// to the handshake alone.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/config"
)

// TestProxiedNativeLaneOpensABDPROXY1ProxyThroughTheLibrary drives the
// production opener (admission, the hermetic window, the library open, the bd
// leaf and the split store) against a real `bd init --proxied-server`
// workspace run by the pinned bd, whose proxy serves its data port to
// BDPROXY1 alone.
//
// What proves the handshake is the proxy itself: it sends a client that opens
// with no BDPROXY1 hello nothing at all and closes it, so a native read that
// answers came over a connection that spoke the handshake. The opener's own
// probe (plain MySQL) is wired to fail the test, so the lane may not dial the
// data port itself either.
//
// The rows are the reads `gc storage migrate` needs (beads and their
// dependency edges, with payloads) and a write through the split store's bd
// leaf that the native leaf then reads back.
func TestProxiedNativeLaneOpensABDPROXY1ProxyThroughTheLibrary(t *testing.T) {
	ws, read, must := realBdWorkspace(t, "--proxied-server")
	t.Cleanup(func() {
		if out, err := read("dolt", "stop"); err != nil {
			t.Logf("stopping the workspace's proxy: %v\n%s", err, out)
		}
	})
	upstream := realBdCreate(t, must, "--title", "upstream")
	downstream := realBdCreate(t, must, "--title", "downstream", "--deps", upstream)

	root, err := proxyendpoint.ProviderRoot(ws)
	if err != nil {
		t.Fatalf("resolving bd's proxy root: %v", err)
	}
	record, err := proxyendpoint.Read(root)
	if err != nil {
		t.Fatalf("reading bd's proxy record under %s: %v", root, err)
	}
	if record.ControlProto != proxyendpoint.LinkedLibraryControlProto {
		t.Fatalf("bd's proxy record carries control_proto=%d, want %d: this row needs a bd whose proxy serves BDPROXY1 only",
			record.ControlProto, proxyendpoint.LinkedLibraryControlProto)
	}

	var meta struct {
		Database string `json:"dolt_database"`
	}
	body, err := os.ReadFile(filepath.Join(ws, ".beads", "metadata.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &meta); err != nil || meta.Database == "" {
		t.Fatalf("decoding the workspace's dolt_database: %v (%q)", err, body)
	}

	// A healthy proxy is worth no bd verb; any the lane spends is recorded
	// instead of run.
	ops := &scriptedProviderOps{}
	restore := providerOwnedScopeLifecycleOp
	providerOwnedScopeLifecycleOp = func(_ context.Context, _, _, op string, _ func() error) error { return ops.run(op) }
	t.Cleanup(func() { providerOwnedScopeLifecycleOp = restore })
	opener := newProxiedNativeOpener(ws, ws, &config.City{Workspace: config.Workspace{Name: "demo"}},
		func() (beads.Store, error) {
			return beads.NewBdStore(ws, func(_, _ string, args ...string) ([]byte, error) { return read(args...) }), nil
		})
	opener.database = meta.Database
	opener.observed = beads.NewGenerationSet()
	opener.recovered = beads.NewGenerationSet()
	opener.ops = proxiedProviderOps{cityPath: ws, observed: opener.observed}
	opener.probe = func(context.Context, proxyendpoint.Endpoint, string) proxyendpoint.ProbeResult {
		t.Fatal("the lane probed a data port that serves bd's BDPROXY1 handshake only")
		return proxyendpoint.ProbeResult{}
	}
	beads.ForgetProxiedPin(ws, meta.Database)
	t.Cleanup(func() { beads.ForgetProxiedPin(ws, meta.Database) })

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	opened, _, err := opener.open(ctx, false)
	if err != nil {
		t.Fatalf("the proxied-native lane refused a healthy bd 1.4 proxy: %v", err)
	}
	t.Cleanup(func() { closeProxiedLeafQuietly(opened) })
	store, ok := opened.(*beads.ProxiedStore)
	if !ok {
		t.Fatalf("opened %T, want the split *beads.ProxiedStore", opened)
	}
	if store.Demoted() {
		t.Fatalf("the split store opened demoted: %v", store.Verdict())
	}
	if spent := ops.spent(); len(spent) != 0 {
		t.Errorf("a healthy proxy cost bd verbs %v", spent)
	}
	// P3-21: the library pin's cursor gate ran after the open, over the
	// library's own BDPROXY1 pool, and the store reports the pair it read.
	main, ignored := beads.PinnedSchemaCursors()
	if got := store.Report().Cursors; got.Main != main || got.Ignored != ignored {
		t.Fatalf("the store reports cursors %s, want the pinned pair main=%d ignored=%d read over the library pool", got, main, ignored)
	}

	for _, id := range []string{upstream, downstream} {
		got, err := store.Get(id)
		if err != nil || got.ID != id {
			t.Fatalf("native Get(%s) = (%+v, %v)", id, got, err)
		}
	}
	deps, err := store.DepList(downstream, "down")
	if err != nil {
		t.Fatalf("native DepList(%s): %v", downstream, err)
	}
	if !slices.ContainsFunc(deps, func(d beads.Dep) bool { return d.DependsOnID == upstream }) {
		t.Fatalf("native DepList(%s) = %+v, want the edge to %s", downstream, deps, upstream)
	}
	if _, _, err := store.DepMetadata(downstream, upstream); err != nil {
		t.Fatalf("native DepMetadata(%s -> %s): %v; the storage migration reads every edge's payload", downstream, upstream, err)
	}

	// A write goes through the bd leaf; the native leaf reads it back.
	created, err := store.Create(beads.Bead{Title: "written through the split", Type: "task"})
	if err != nil {
		t.Fatalf("Create through the split store: %v", err)
	}
	if err := store.DepAdd(created.ID, upstream, "blocks"); err != nil {
		t.Fatalf("DepAdd through the split store: %v", err)
	}
	if got, err := store.Get(created.ID); err != nil || got.Title != "written through the split" {
		t.Fatalf("native Get of the bd-written bead = (%+v, %v)", got, err)
	}
	if deps, err := store.DepList(created.ID, "down"); err != nil ||
		!slices.ContainsFunc(deps, func(d beads.Dep) bool { return d.DependsOnID == upstream }) {
		t.Fatalf("native DepList of the bd-written edge = (%+v, %v)", deps, err)
	}
	if store.Demoted() {
		t.Fatalf("the split store stood down while serving: %v", store.Verdict())
	}
}

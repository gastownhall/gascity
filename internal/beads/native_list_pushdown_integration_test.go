//go:build integration

package beads

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The list pushdown against REAL upstream native storage. The unit property
// proves the plan against an oracle of the reader role; this proves the role
// itself agrees: every query answers exactly what ApplyListQuery answers over
// the whole ledger, with and without the scope's type vocabulary registered.

func seedPushdownLedger(t *testing.T, store *NativeDoltStore) {
	t.Helper()
	type seed struct {
		typ, assignee, status string
		ephemeral             bool
		labels                []string
	}
	var seeds []seed
	for _, typ := range []string{"message", "session", "molecule", "step", "task"} {
		for _, assignee := range []string{"", "planner-a", "gc-route", "worker"} {
			for _, status := range []string{"open", "in_progress", "closed"} {
				for _, ephemeral := range []bool{false, true} {
					s := seed{typ: typ, assignee: assignee, status: status, ephemeral: ephemeral}
					if typ == "session" {
						s.labels = []string{"gc:session"}
					}
					seeds = append(seeds, s)
				}
			}
		}
	}
	for i, s := range seeds {
		created, err := store.Create(Bead{
			Title:     fmt.Sprintf("%s %s %s %d", s.typ, s.assignee, s.status, i),
			Type:      s.typ,
			Assignee:  s.assignee,
			Ephemeral: s.ephemeral,
			Labels:    s.labels,
		})
		if err != nil {
			t.Fatalf("Create(%+v): %v", s, err)
		}
		switch s.status {
		case "in_progress":
			status := s.status
			if err := store.Update(created.ID, UpdateOpts{Status: &status}); err != nil {
				t.Fatalf("Update(%s, in_progress): %v", created.ID, err)
			}
		case "closed":
			if err := store.Close(created.ID); err != nil {
				t.Fatalf("Close(%s): %v", created.ID, err)
			}
		}
	}
}

func pushdownIntegrationQueries() []ListQuery {
	routes := []string{"planner-a", "gc-route"}
	var out []ListQuery
	for _, tier := range []TierMode{TierIssues, TierWisps, TierBoth} {
		out = append(out,
			ListQuery{Type: "message", Status: "open", Assignees: routes, TierMode: tier},
			ListQuery{Type: "message", Assignees: routes, IncludeClosed: true, TierMode: tier},
			ListQuery{Type: "molecule", Status: "in_progress", Assignees: routes, TierMode: tier},
			ListQuery{Status: "in_progress", Assignees: routes, TierMode: tier},
			ListQuery{Type: "session", Status: "open", TierMode: tier},
			ListQuery{Type: "session", Status: "closed", TierMode: tier},
			ListQuery{Label: "gc:session", Status: "closed", IncludeClosed: true, TierMode: tier},
			ListQuery{Type: "step", Assignee: "worker", Status: "in_progress", TierMode: tier},
			ListQuery{Type: "task", Assignees: []string{"worker", ""}, IncludeClosed: true, TierMode: tier},
		)
	}
	return out
}

func assertPushdownAnswersTheUnpushedQuery(t *testing.T, store *NativeDoltStore) {
	t.Helper()
	all, err := store.List(ListQuery{AllowScan: true, IncludeClosed: true, TierMode: TierBoth})
	if err != nil {
		t.Fatalf("List(all): %v", err)
	}
	if len(all) == 0 {
		t.Fatal("seeded ledger listed empty")
	}
	for _, query := range pushdownIntegrationQueries() {
		got, err := store.List(query)
		if err != nil {
			t.Fatalf("List(%+v): %v", query, err)
		}
		want := ApplyListQuery(all, query)
		if gotIDs, wantIDs := sortedBeadIDs(got), sortedBeadIDs(want); !slices.Equal(gotIDs, wantIDs) {
			t.Errorf("List(%+v)\n got  %v\n want %v", query, gotIDs, wantIDs)
		}
	}
}

func TestNativeDoltStoreListPushdownAgainstRealStorage(t *testing.T) {
	store := openRealNativeDoltStoreForFacade(t, "pushdown-test")
	if err := store.storage.SetConfig(context.Background(), "types.custom", strings.Join(RequiredCustomTypes, ",")); err != nil {
		t.Fatalf("register gc types: %v", err)
	}
	store.loadListPushableTypes(context.Background())
	var logs bytes.Buffer
	store.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	seedPushdownLedger(t, store)

	assertPushdownAnswersTheUnpushedQuery(t, store)
	if store.typePushdownOff.Load() {
		t.Fatalf("a scope carrying gc's types refused a pushed type:\n%s", logs.String())
	}
	// The whole-ledger reads are the test's own List(all) and the queries
	// whose plan cannot be keyed (an "unassigned" assignee with an unpushable
	// type); every other query must have been served by keyed requests.
	wantUnkeyed := int64(1)
	for _, query := range pushdownIntegrationQueries() {
		for _, req := range NativeListPlan(query) {
			if !NativeListRequestKeyed(req) {
				wantUnkeyed++
			}
		}
	}
	if stats := listRequestStatsForTest(t, store); stats.Unkeyed != wantUnkeyed {
		t.Fatalf("ListRequestStatsOf = %+v, want %d whole-ledger reads", stats, wantUnkeyed)
	}
}

// A scope that has lost gc's types refuses a pushed type. The answers stay
// exact, the store falls back once and says so. The rows are written while the
// vocabulary is registered (the write path validates too) and the registration
// is then withdrawn.
func TestNativeDoltStoreListPushdownFallsBackOnAScopeWithoutGCTypes(t *testing.T) {
	store := openRealNativeDoltStoreForFacade(t, "pushdown-test")
	ctx := context.Background()
	if err := store.storage.SetConfig(ctx, "types.custom", strings.Join(RequiredCustomTypes, ",")); err != nil {
		t.Fatalf("register gc types: %v", err)
	}
	seedPushdownLedger(t, store)
	if err := store.storage.SetConfig(ctx, "types.custom", "message"); err != nil {
		t.Fatalf("withdraw gc types: %v", err)
	}
	store.loadListPushableTypes(ctx)
	var logs bytes.Buffer
	store.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))

	assertPushdownAnswersTheUnpushedQuery(t, store)
	if !store.typePushdownOff.Load() {
		t.Skip("this storage accepts unregistered types on a listing; the fallback is covered by the unit tier")
	}
	if n := strings.Count(logs.String(), "level=WARN"); n != 1 {
		t.Fatalf("warned %d times, want once:\n%s", n, logs.String())
	}
}

// A scope whose types.infra setting names a type gc would otherwise push. The
// server routes a listing naming it to the ephemeral plane alone, so a pushed
// type would lose that type's durable rows. Every pushable type is seeded in
// both tiers while the setting is unset (a durable create of an infra type is
// routed to the wisps), the setting is then written, and every pushable type's
// listings must still answer exactly what the unpushed query answers.
func TestNativeDoltStoreListPushdownHonorsTheScopeInfraTypes(t *testing.T) {
	store := openRealNativeDoltStoreForFacade(t, "pushdown-test")
	ctx := context.Background()
	if err := store.storage.SetConfig(ctx, "types.custom", strings.Join(RequiredCustomTypes, ",")); err != nil {
		t.Fatalf("register gc types: %v", err)
	}
	var pushable []string
	for _, typ := range RequiredCustomTypes {
		if nativeListDefaultPushableTypes[typ] {
			pushable = append(pushable, typ)
		}
	}
	if len(pushable) < 2 {
		t.Fatalf("pushable set %v is too small to make one of them infra and keep another pushed", pushable)
	}
	for i, typ := range pushable {
		for _, ephemeral := range []bool{false, true} {
			for _, status := range []string{"open", "in_progress"} {
				created, err := store.Create(Bead{
					Title:     fmt.Sprintf("%s %s %v %d", typ, status, ephemeral, i),
					Type:      typ,
					Assignee:  "worker",
					Ephemeral: ephemeral,
				})
				if err != nil {
					t.Fatalf("Create(%s, ephemeral=%v): %v", typ, ephemeral, err)
				}
				if created.Ephemeral != ephemeral {
					t.Fatalf("Create(%s, ephemeral=%v) landed ephemeral=%v; the seed is not in both tiers", typ, ephemeral, created.Ephemeral)
				}
				if status == "in_progress" {
					if err := store.Update(created.ID, UpdateOpts{Status: &status}); err != nil {
						t.Fatalf("Update(%s, in_progress): %v", created.ID, err)
					}
				}
			}
		}
	}
	infra := pushable[0]
	if err := store.storage.SetConfig(ctx, nativeTypesInfraConfigKey, "agent,role,message,"+infra); err != nil {
		t.Fatalf("set types.infra: %v", err)
	}
	store.loadListPushableTypes(ctx)
	if store.listPushableTypes[infra] {
		t.Fatalf("the store still pushes %q, which its scope makes infra", infra)
	}
	if !store.listPushableTypes[pushable[1]] {
		t.Fatalf("the store stopped pushing %q, which its scope keeps durable", pushable[1])
	}

	all, err := store.List(ListQuery{AllowScan: true, IncludeClosed: true, TierMode: TierBoth})
	if err != nil {
		t.Fatalf("List(all): %v", err)
	}
	for _, typ := range pushable {
		for _, query := range []ListQuery{
			{Type: typ, TierMode: TierBoth},
			{Type: typ, TierMode: TierIssues},
			{Type: typ, Status: "in_progress", TierMode: TierBoth},
			{Type: typ, Status: "open", Assignees: []string{"worker", "planner-a"}, TierMode: TierBoth},
		} {
			got, err := store.List(query)
			if err != nil {
				t.Fatalf("List(%+v): %v", query, err)
			}
			want := ApplyListQuery(all, query)
			if len(want) == 0 {
				t.Fatalf("List(%+v): the unpushed answer is empty; the seed does not exercise it", query)
			}
			if gotIDs, wantIDs := sortedBeadIDs(got), sortedBeadIDs(want); !slices.Equal(gotIDs, wantIDs) {
				t.Errorf("List(%+v)\n got  %v\n want %v", query, gotIDs, wantIDs)
			}
		}
	}
}

// On a real Dolt server, a full scan that does not want closed rows answers the
// rows of the same scan with them, in the same order and field for field,
// without the closed ones: for every stored status, in each tier.
func TestNativeDoltStoreFullScanLeavesOnlyClosedRowsOut(t *testing.T) {
	store, db := openServerNativeStoreForTest(t)
	for table, ephemeral := range map[string]bool{"issues": false, "wisps": true} {
		for _, status := range []string{"open", "in_progress", "blocked", "deferred", "closed"} {
			made, err := store.Create(Bead{Title: status, Labels: []string{"area:one"}, Ephemeral: ephemeral})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if status == "closed" {
				err = store.Close(made.ID)
			} else {
				_, err = db.Exec("UPDATE "+table+" SET status = ? WHERE id = ?", status, made.ID)
			}
			if err != nil {
				t.Fatalf("make %s %s: %v", made.ID, status, err)
			}
		}
	}
	for _, tc := range []struct {
		name         string
		query        ListQuery
		rows, closed int
	}{
		{"the cache's scan", cacheFullScanQuery(), 8, 2},
		{"the issues tier", ListQuery{AllowScan: true}, 4, 1},
		{"the wisps tier", ListQuery{AllowScan: true, TierMode: TierWisps}, 4, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withClosed := tc.query
			withClosed.IncludeClosed = true
			all, err := store.List(withClosed)
			if err != nil {
				t.Fatalf("List with closed rows: %v", err)
			}
			want := slices.DeleteFunc(slices.Clone(all), func(b Bead) bool { return b.Status == "closed" })
			if len(want) != tc.rows || len(all)-len(want) != tc.closed {
				t.Fatalf("the ledger holds %d active and %d closed rows for this scan, want %d and %d", len(want), len(all)-len(want), tc.rows, tc.closed)
			}
			got, err := store.List(tc.query)
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("List = %+v\nwant %+v", got, want)
			}
		})
	}
}

// plantBeadCopies copies the issues row of the bead id n times, as id-0, id-1
// and so on: a ledger that has been in use for a while, without a create for
// every bead.
func plantBeadCopies(tb testing.TB, db *sql.DB, id string, n int) {
	tb.Helper()
	rows, err := db.Query("SELECT column_name, extra FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = 'issues' ORDER BY ordinal_position")
	if err != nil {
		tb.Fatalf("read the columns of issues: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var into, from []string
	for rows.Next() {
		var name string
		var extra sql.NullString
		if err := rows.Scan(&name, &extra); err != nil {
			tb.Fatalf("scan a column: %v", err)
		}
		if kind := strings.ReplaceAll(strings.ToUpper(extra.String), "DEFAULT_GENERATED", ""); strings.Contains(kind, "GENERATED") {
			continue
		}
		value := "t.`" + name + "`"
		if name == "id" {
			value = "CONCAT(t.id, '-', n.i)"
		}
		into, from = append(into, "`"+name+"`"), append(from, value)
	}
	if err := rows.Err(); err != nil {
		tb.Fatalf("read the columns of issues: %v", err)
	}
	const digit = "(SELECT 0 d UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3 UNION ALL SELECT 4 UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9)"
	numbers := "(SELECT a.d + 10*b.d + 100*c.d + 1000*e.d + 10000*f.d AS i FROM " + digit + " a, " + digit + " b, " + digit + " c, " + digit + " e, " + digit + " f) n"
	res, err := db.Exec("INSERT INTO issues ("+strings.Join(into, ", ")+") SELECT "+strings.Join(from, ", ")+" FROM issues t, "+numbers+" WHERE t.id = ? AND n.i < ?", id, n)
	if err != nil {
		tb.Fatalf("copy %s: %v", id, err)
	}
	if got, err := res.RowsAffected(); err != nil || got != int64(n) {
		tb.Fatalf("copied %d rows (%v), want %d", got, err, n)
	}
}

// BenchmarkNativeDoltStoreFullScan measures the cache's scan on a real Dolt
// server: active beads beside a closed history, each with about 1 KiB of text.
func BenchmarkNativeDoltStoreFullScan(b *testing.B) {
	text := strings.Repeat("What was asked for, and what came of it. ", 25)
	for _, ledger := range []struct{ active, closed int }{{500, 0}, {500, 2000}, {500, 8000}, {500, 16000}, {5000, 0}, {5000, 16000}} {
		b.Run(fmt.Sprintf("active=%d/closed=%d", ledger.active, ledger.closed), func(b *testing.B) {
			store, db := openServerNativeStoreForTest(b)
			for i, n := range []int{ledger.active, ledger.closed} {
				if n == 0 {
					continue
				}
				made, err := store.Create(Bead{Title: "work", Description: text})
				if err == nil && i == 1 {
					err = store.Close(made.ID)
				}
				if err != nil {
					b.Fatalf("make the bead to copy: %v", err)
				}
				plantBeadCopies(b, db, made.ID, n-1)
			}
			b.ReportAllocs()
			for b.Loop() {
				rows, err := ListFullScan(store, cacheFullScanQuery())
				if err != nil || len(rows) != ledger.active {
					b.Fatalf("list = (%d beads, %v), want %d", len(rows), err, ledger.active)
				}
			}
		})
	}
}

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/dispatch"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/storeref"
	"github.com/spf13/cobra"
)

type convoyActionResult struct {
	SchemaVersion string   `json:"schema_version"`
	OK            bool     `json:"ok"`
	Command       string   `json:"command"`
	Action        string   `json:"action"`
	ConvoyID      string   `json:"convoy_id,omitempty"`
	Title         string   `json:"title,omitempty"`
	IssueIDs      []string `json:"issue_ids,omitempty"`
	Target        string   `json:"target,omitempty"`
	Closed        *int     `json:"closed,omitempty"`
	Stranded      *int     `json:"stranded,omitempty"`
	TotalChildren *int     `json:"total_children,omitempty"`
	OpenChildren  *int     `json:"open_children,omitempty"`
	DryRun        bool     `json:"dry_run,omitempty"`
	AlreadyClosed bool     `json:"already_closed,omitempty"`
	Forced        bool     `json:"forced,omitempty"`
	Notify        string   `json:"notify,omitempty"`
}

func intRef(value int) *int {
	return &value
}

func newConvoyCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "convoy",
		Short: "Manage convoys — graphs of related work",
		Long: `Manage convoys — graphs of related work beads.

A convoy is a named graph of beads with dependencies. Convoys
group related issues via tracks dependencies.

Convoys are distinct from workflows — the DAGs compiled from
v2 formulas and managed by the dispatch
subsystem. The convoy lifecycle subcommands (create, list, status,
target, add, close, check, stranded, land) do not operate on
workflow roots; the dispatch subcommands (control, delete,
delete-source, reopen-source) manage workflow trees and their
control beads.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 {
				fmt.Fprintln(stderr, "gc convoy: missing subcommand (create, list, status, target, add, close, check, stranded, land)") //nolint:errcheck // best-effort stderr
			} else {
				fmt.Fprintf(stderr, "gc convoy: unknown subcommand %q\n", args[0]) //nolint:errcheck // best-effort stderr
			}
			return errExit
		},
	}
	cmd.AddCommand(
		newConvoyCreateCmd(stdout, stderr),
		newConvoyListCmd(stdout, stderr),
		newConvoyStatusCmd(stdout, stderr),
		newConvoyTargetCmd(stdout, stderr),
		newConvoyAddCmd(stdout, stderr),
		newConvoyCloseCmd(stdout, stderr),
		newConvoyCheckCmd(stdout, stderr),
		newConvoyStrandedCmd(stdout, stderr),
		newConvoyAutocloseCmd(stdout, stderr),
		newConvoyLandCmd(stdout, stderr),
	)
	cmd.AddCommand(convoyDispatchSubcommands(stdout, stderr)...)
	return cmd
}

type convoyCreateOptions struct {
	Fields ConvoyFields
	Owned  bool
}

func newConvoyCreateCmd(stdout, stderr io.Writer) *cobra.Command {
	var owner, notify, merge, target string
	var owned, jsonOut bool
	cmd := &cobra.Command{
		Use:   "create <name> [issue-ids...]",
		Short: "Create a convoy and optionally track issues",
		Long: `Create a convoy and optionally link existing issues to it.

Creates a convoy bead and tracks any provided issue IDs. Issues can
also be added later with "gc convoy add", which finds them in the
convoy's own store.

The convoy lands in the store of the rig named by --rig (a rig name).
Every issue's ID prefix must route to that same store. Without --rig it
lands in the first issue's store, or in the city store when no issues
are given; GC_RIG and the working directory do not choose the store.`,
		Example: `  gc convoy create sprint-42
  gc convoy create sprint-42 issue-1 issue-2 issue-3
  gc --rig frontend convoy create frontend-batch
  gc convoy create deploy --owner mayor --notify mayor --merge mr
  gc convoy create auth-rewrite --owned --target integration/auth-rewrite`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			opts := convoyCreateOptions{
				Fields: ConvoyFields{
					Owner:  owner,
					Notify: notify,
					Merge:  merge,
					Target: target,
				},
				Owned: owned,
			}
			code := 0
			if jsonOut {
				code = cmdConvoyCreateWithOptionsJSON(args, opts, true, stdout, stderr)
			} else {
				code = cmdConvoyCreateWithOptions(args, opts, stdout, stderr)
			}
			if code != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&owner, "owner", "", "convoy owner (who manages it)")
	cmd.Flags().StringVar(&notify, "notify", "", "notification target on completion")
	cmd.Flags().StringVar(&merge, "merge", "", "merge strategy: direct, mr, local")
	cmd.Flags().StringVar(&target, "target", "", "target branch inherited by child work beads")
	cmd.Flags().BoolVar(&owned, "owned", false, "mark convoy as owned (manual lifecycle, no auto-close)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSONL result")
	return cmd
}

func cmdConvoyCreateWithOptions(args []string, opts convoyCreateOptions, stdout, stderr io.Writer) int {
	return cmdConvoyCreateWithOptionsJSON(args, opts, false, stdout, stderr)
}

func cmdConvoyCreateWithOptionsJSON(args []string, opts convoyCreateOptions, jsonOut bool, stdout, stderr io.Writer) int {
	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy create: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	cfg, prov, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy create: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	emitLoadCityConfigWarnings(configWarnWriter(jsonOut, stderr), prov)

	issueIDs := []string(nil)
	if len(args) > 1 {
		issueIDs = args[1:]
		if err := validateConvoyCreateStoreScope(cfg, cityPath, issueIDs); err != nil {
			fmt.Fprintf(stderr, "gc convoy create: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
	}

	storeDir, err := convoyCreateStoreDir(cfg, cityPath, rigFlag, issueIDs)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy create: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	store, err := openStoreAtForCity(storeDir, cityPath)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy create: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	rec := openCityRecorderAt(cityPath, stderr)
	return doConvoyCreateWithOptionsJSON(store, cfg, cityPath, rec, args, opts, jsonOut, stdout, stderr)
}

// doConvoyCreate creates a convoy bead and optionally adds issues to it.
// When cfg/cityPath are nil/empty, all beads are assumed to be in the same store.
func doConvoyCreate(store beads.Store, rec events.Recorder, args []string, stdout, stderr io.Writer) int {
	return doConvoyCreateWithOptions(store, rec, args, convoyCreateOptions{}, stdout, stderr)
}

func convoyCreateStoreRoot(cfg *config.City, cityPath, beadID string) string {
	if cfg != nil {
		if rd := rigDirForBead(cfg, beadID); rd != "" {
			return resolveStoreScopeRoot(cityPath, rd)
		}
	}
	return cityPath
}

// convoyCreateStoreDir picks the store a new convoy lands in. A non-empty
// rigName selects that rig's store, matched by name as gc bd and gc formula
// match --rig, and every issue must route to the store an open of that rig
// reaches. Without one the convoy shares the first issue's store, so convoy
// and issues share a database, else it lands in the city store.
func convoyCreateStoreDir(cfg *config.City, cityPath, rigName string, issueIDs []string) (string, error) {
	if name := strings.TrimSpace(rigName); name != "" {
		rig, ok := rigByName(cfg, name)
		if !ok {
			return "", fmt.Errorf("rig %q not found", name)
		}
		if strings.TrimSpace(rig.Path) == "" {
			return "", fmt.Errorf("rig %q is declared but has no path binding — run `gc rig add <dir> --name %s` to bind it", rig.Name, rig.Name)
		}
		root := resolveStoreScopeRoot(cityPath, rig.Path)
		provider, store := openedStoreForScope(cityPath, root)
		for _, id := range issueIDs {
			routedProvider, routed := openedStoreForScope(cityPath, convoyCreateStoreRoot(cfg, cityPath, id))
			if routedProvider != provider || !samePath(routed, store) {
				return "", fmt.Errorf("--rig %q conflicts with issue %s, which routes to store %q; a convoy and its issues must share one store", name, id, routed)
			}
		}
		return root, nil
	}
	if len(issueIDs) > 0 {
		return convoyCreateStoreRoot(cfg, cityPath, issueIDs[0]), nil
	}
	return cityPath, nil
}

// openedStoreForScope names the store an open of scopeRoot reaches: the
// provider that opens it and the root of the store it opens. A file scope
// opens the city store on the legacy shared layout unless it has a store of
// its own (compatibleFileStoreRoot); every other scope opens its own root.
func openedStoreForScope(cityPath, scopeRoot string) (provider, root string) {
	provider = rawBeadsProviderForScope(scopeRoot, cityPath)
	if provider != "file" {
		return provider, scopeRoot
	}
	root, _ = compatibleFileStoreRoot(scopeRoot, cityPath)
	return provider, root
}

func validateConvoyCreateStoreScope(cfg *config.City, cityPath string, issueIDs []string) error {
	if cfg == nil || cityPath == "" || len(issueIDs) < 2 {
		return nil
	}
	want := convoyCreateStoreRoot(cfg, cityPath, issueIDs[0])
	for _, id := range issueIDs[1:] {
		got := convoyCreateStoreRoot(cfg, cityPath, id)
		if !samePath(got, want) {
			return fmt.Errorf("issues span multiple stores; create separate convoys per scope")
		}
	}
	return nil
}

func doConvoyCreateWithOptions(store beads.Store, rec events.Recorder, args []string, opts convoyCreateOptions, stdout, stderr io.Writer) int {
	return doConvoyCreateWithOptionsJSON(store, nil, "", rec, args, opts, false, stdout, stderr)
}

func doConvoyCreateWithOptionsJSON(store beads.Store, cfg *config.City, cityPath string, rec events.Recorder, args []string, opts convoyCreateOptions, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "gc convoy create: missing convoy name") //nolint:errcheck // best-effort stderr
		return 1
	}
	name := args[0]
	issueIDs := args[1:]
	if err := validateConvoyCreateStoreScope(cfg, cityPath, issueIDs); err != nil {
		fmt.Fprintf(stderr, "gc convoy create: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	b := beads.Bead{Title: name, Type: "convoy"}
	if opts.Owned {
		b.Labels = []string{"owned"}
	}
	applyConvoyFields(&b, opts.Fields)

	convoy, err := store.Create(b)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy create: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Ensure metadata is persisted on all backends. MemStore carries Metadata
	// through Create, but BdStore/exec.Store may not. setConvoyFields uses
	// SetMetadata which works across all backends.
	if err := setConvoyFields(beads.WorkStore{Store: store}, convoy.ID, opts.Fields); err != nil {
		fmt.Fprintf(stderr, "gc convoy create: warning: setting fields: %v\n", err) //nolint:errcheck // best-effort stderr
		// Non-fatal: convoy already created and event will be emitted.
	}

	for _, id := range issueIDs {
		// Resolve the correct store for this child bead. Children may
		// live in a rig store (different from the city root store where
		// the convoy was created).
		childStore := store
		if cfg != nil {
			if rd := rigDirForBead(cfg, id); rd != "" {
				if rs, err := openStoreAtForCity(rd, cityPath); err == nil {
					childStore = rs
				}
			}
		}
		if _, err := childStore.Get(id); err != nil {
			fmt.Fprintf(stderr, "gc convoy create: issue %s: %v\n", id, err) //nolint:errcheck // best-effort stderr
			return 1
		}
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beads.WorkStore{Store: childStore}}, convoy.ID, id); err != nil {
			fmt.Fprintf(stderr, "gc convoy create: tracking %s: %v\n", id, err) //nolint:errcheck // best-effort stderr
			return 1
		}
	}

	rec.Record(events.Event{
		Type:    events.ConvoyCreated,
		Actor:   eventActor(),
		Subject: convoy.ID,
		Message: name,
	})

	switch {
	case jsonOut:
		return writeCLIJSONLineOrExit(stdout, stderr, "gc convoy create", convoyActionResult{SchemaVersion: "1", OK: true, Command: "convoy.create", Action: "create", ConvoyID: convoy.ID, Title: name, IssueIDs: issueIDs})
	case len(issueIDs) > 0:
		fmt.Fprintf(stdout, "Created convoy %s %q tracking %d issue(s)\n", convoy.ID, name, len(issueIDs)) //nolint:errcheck // best-effort stdout
	default:
		fmt.Fprintf(stdout, "Created convoy %s %q\n", convoy.ID, name) //nolint:errcheck // best-effort stdout
	}
	return 0
}

func newConvoyListCmd(stdout, stderr io.Writer) *cobra.Command {
	var opts convoyListOptions
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List open convoys with progress",
		Long: `List all open convoys with completion progress.

Shows each convoy's ID, title, and the number of closed vs total
child issues.

Synthetic convoys (metadata gc.synthetic=true) are hidden by default:
the system mints one per formula launch on a single bead and per
drained work unit, so a busy city holds thousands of them. The output
says how many were hidden; --include-synthetic lists them too.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if cmdConvoyList(opts, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&opts.jsonOut, "json", false, "emit JSONL result")
	cmd.Flags().BoolVar(&opts.includeSynthetic, "include-synthetic", false, "also list synthetic convoys (gc.synthetic=true), minted for formula launches and drained work units")
	return cmd
}

// convoyListOptions carries gc convoy list's flags.
type convoyListOptions struct {
	jsonOut          bool
	includeSynthetic bool
}

// withoutSyntheticConvoys drops the synthetic convoys (convoycore.IsSynthetic)
// from convoys unless include is set, and reports how many it dropped. Callers
// filter before reading any convoy's members, so a hidden convoy costs no
// membership read.
func withoutSyntheticConvoys[T any](convoys []T, beadOf func(T) beads.Bead, include bool) (kept []T, hidden int) {
	if include {
		return convoys, 0
	}
	kept = make([]T, 0, len(convoys))
	for _, c := range convoys {
		if convoycore.IsSynthetic(beadOf(c)) {
			hidden++
			continue
		}
		kept = append(kept, c)
	}
	return kept, hidden
}

// writeHiddenSyntheticNote tells a human reader how many synthetic convoys
// the listing left out, so a short or empty table is not mistaken for every
// open convoy in the city.
func writeHiddenSyntheticNote(stdout io.Writer, hidden int) {
	if hidden == 0 {
		return
	}
	fmt.Fprintf(stdout, "(%d synthetic convoy(s) hidden; --include-synthetic lists them)\n", hidden) //nolint:errcheck // best-effort stdout
}

// cmdConvoyList is the CLI entry point for listing convoys.
func cmdConvoyList(opts convoyListOptions, stdout, stderr io.Writer) int {
	return routeReadCmd("convoy list", stderr, convoyListAPIClient, func(cityPath string, c *api.Client, nilReason string) int {
		return routeConvoyList(cityPath, c, nilReason, opts, stdout, stderr)
	})
}

// convoyListAPIClient returns (client, "") when the API path is available,
// or (nil, reason) when the caller should fall back. Indirected through a
// var so tests inject a client pointed at httptest.Server or force a
// specific fallback reason without spinning up a real controller.
var convoyListAPIClient = func(cityPath string) (*api.Client, string) {
	if c := apiClient(cityPath); c != nil {
		return c, ""
	}
	return nil, apiClientFallbackReason(cityPath)
}

// routeConvoyList dispatches `convoy list` to the supervisor API when a
// controller is up; otherwise falls back to the local multi-store iterator.
// Emits exactly one route=... log line per exit path (gated on GC_DEBUG).
//
// The API path queries every page of /convoys for the convoy list and
// /convoy/{id}/check for the progress counts of each convoy it lists (not of
// the synthetic convoys it hides). If the per-convoy check returns a
// fallbackable error, the whole operation falls back to local reads so
// output is consistent (partial failure would produce surprising gaps).
//
// Rows are sorted by ID (sortConvoysForListing) and rendered by the local
// route's writer, so both routes print the same output. A /convoys answer the
// server marks partial is an error (exit 1), as a failed store read is on the
// local route. A local target whose server predates child_ids falls back to
// the local read (reason convoy-check-predates-child-ids); a remote target,
// which has no local read, prints without them (renderConvoyListFromAPI).
//
// Two stores' convoys under one ID are both listed, as the local route lists
// them, but /convoy/{id}/check answers an ID from one store, so it cannot give
// each its own progress. A local target then reads the stores directly
// (reason convoy-id-in-several-stores), before any check; a remote target
// prints the one answer for each and says so.
func routeConvoyList(cityPath string, c *api.Client, nilReason string, opts convoyListOptions, stdout, stderr io.Writer) int {
	var cr api.CachedRead[[]beads.Bead]
	var hidden int
	var progress []api.ConvoyCheckView
	var sharedIDs []string
	return routeRead(c, "convoy list", nilReason, stderr,
		func() error {
			var err error
			if cr, err = c.ListConvoys(); err != nil {
				return err
			}
			if sharedIDs = repeatedConvoyIDs(cr.Body); len(sharedIDs) > 0 && !c.IsRemote() {
				return fallbackAfterFetch{Reason: "convoy-id-in-several-stores"}
			}
			beadOf := func(b beads.Bead) beads.Bead { return b }
			cr.Body, hidden = withoutSyntheticConvoys(cr.Body, beadOf, opts.includeSynthetic)
			sortConvoysForListing(cr.Body, beadOf)
			if progress, err = fetchConvoyProgress(c, cr.Body); err != nil {
				return err
			}
			if !c.IsRemote() && convoyChecksLackChildIDs(progress) {
				return fallbackAfterFetch{Reason: "convoy-check-predates-child-ids"}
			}
			return nil
		},
		func() int {
			return renderConvoyListFromAPI(cr, progress, hidden, sharedIDs, opts.jsonOut, stdout, stderr)
		},
		func() int { return doConvoyListFallback(cityPath, opts, stdout, stderr) },
	)
}

// repeatedConvoyIDs returns, sorted, each ID more than one of convoys carries.
// ListConvoys returns an identical row once, so these are different convoys
// that different stores hold under one ID.
func repeatedConvoyIDs(convoys []beads.Bead) []string {
	rows := make(map[string]int, len(convoys))
	for _, convoy := range convoys {
		rows[convoy.ID]++
	}
	var repeated []string
	for id, n := range rows {
		if n > 1 {
			repeated = append(repeated, id)
		}
	}
	sort.Strings(repeated)
	return repeated
}

// convoyChecksLackChildIDs reports whether a /convoy/{id}/check answer came
// from a server that predates child_ids: such a server leaves the field out
// even for a convoy with members, while a current one lists every member
// Total counts.
func convoyChecksLackChildIDs(checks []api.ConvoyCheckView) bool {
	for _, check := range checks {
		if check.Total > 0 && len(check.ChildIDs) == 0 {
			return true
		}
	}
	return false
}

// fetchConvoyProgress calls /convoy/{id}/check for each convoy in list and
// returns a parallel slice of progress views. Returns the first fallbackable
// error encountered so the caller can surface it for the whole operation.
func fetchConvoyProgress(c *api.Client, convoys []beads.Bead) ([]api.ConvoyCheckView, error) {
	out := make([]api.ConvoyCheckView, len(convoys))
	for i, convoy := range convoys {
		cr, err := c.CheckConvoy(convoy.ID)
		if err != nil {
			return nil, err
		}
		out[i] = cr.Body
	}
	return out, nil
}

// renderConvoyListFromAPI renders the API-sourced convoy list through the
// same writer as the local route (writeConvoyList), so both print one schema
// with one content. hidden is the number of synthetic convoys left out. A
// non-empty human listing is followed by the cache-age footer on stderr when
// the server's cache is behind (writeCacheAgeFooter). Two cases reach it only on a remote target, which
// has no local route, and each is named on stderr: a server that predates
// child_ids, and sharedIDs, the IDs that more than one store's convoy carries,
// whose rows all show the one store's progress /convoy/{id}/check reports.
func renderConvoyListFromAPI(cr api.CachedRead[[]beads.Bead], progress []api.ConvoyCheckView, hidden int, sharedIDs []string, jsonOut bool, stdout, stderr io.Writer) int {
	if convoyChecksLackChildIDs(progress) {
		fmt.Fprintln(stderr, "gc convoy list: this city's API predates child_ids; child_ids and dangling-track counts are left out") //nolint:errcheck // best-effort stderr
	}
	for _, id := range sharedIDs {
		fmt.Fprintf(stderr, "gc convoy list: more than one store holds a convoy %s; this city's API checks one of them, so every %s row shows that convoy's progress\n", id, id) //nolint:errcheck // best-effort stderr
	}
	rows := make([]convoySummaryJSON, 0, len(cr.Body))
	for i, convoy := range cr.Body {
		rows = append(rows, convoySummaryFromAPI(convoy, progress[i]))
	}
	if code := writeConvoyList(rows, hidden, jsonOut, stdout, stderr); code != 0 {
		return code
	}
	if !jsonOut && len(rows) > 0 {
		writeCacheAgeFooter(stderr, cr.AgeSeconds, cr.Refresh)
	}
	return 0
}

func convoySummaryFromAPI(convoy beads.Bead, check api.ConvoyCheckView) convoySummaryJSON {
	return convoySummaryJSON{
		ID:       convoy.ID,
		Title:    convoy.Title,
		Status:   convoy.Status,
		Progress: convoyProgressFromAPI(check),
		Owned:    hasLabel(convoy.Labels, "owned"),
		Fields:   convoyFieldsFromBead(convoy),
		ChildIDs: check.ChildIDs,
	}
}

func convoyProgressFromAPI(check api.ConvoyCheckView) convoyProgressJSON {
	return convoyProgressJSON{
		Closed:         check.Closed,
		Total:          check.Total,
		DanglingTracks: check.DanglingTracks,
	}
}

// doConvoyListFallback is the direct-bd path for "gc convoy list". A store it
// cannot open or list fails the listing, naming the store: the supervisor
// reports the same store as a partial answer, which the API route refuses, so
// both routes fail rather than print part of the city's convoys as all of them.
// A store only suspended rigs reach is left out, and its rigs named, on both
// routes (openEveryStoreAt), so a suspended rig fails neither.
func doConvoyListFallback(cityPath string, opts convoyListOptions, stdout, stderr io.Writer) int {
	stores, code := openEveryStoreAt(cityPath, stderr, "gc convoy list", "convoy", true)
	if stores == nil {
		return code
	}
	stores = convoyStoreViewsForRead(cityPath, stores, stderr, "gc convoy list")
	return doConvoyListAcrossStores(stores, opts, stdout, stderr)
}

func convoyStoreCandidates(cfg *config.City, cityPath, beadID string) []string {
	return convoyStoreCandidatesWithProvider(cfg, cityPath, beadID, func(scopeRoot string) string {
		return rawBeadsProviderForScope(scopeRoot, cityPath)
	})
}

func convoyStoreCandidatesWithProvider(cfg *config.City, cityPath, beadID string, providerForScope func(string) string) []string {
	if providerForScope(cityPath) == "file" && !fileStoreUsesScopedRoots(cityPath) {
		legacyCityOnly := true
		if cfg != nil {
			for _, rig := range cfg.Rigs {
				if strings.TrimSpace(rig.Path) == "" {
					continue
				}
				scopeRoot := resolveStoreScopeRoot(cityPath, rig.Path)
				if providerForScope(scopeRoot) != "file" || (!samePath(scopeRoot, cityPath) && scopeUsesFileStoreContract(scopeRoot)) {
					legacyCityOnly = false
					break
				}
			}
		}
		if legacyCityOnly {
			return []string{cityPath}
		}
	}
	capacity := 2
	if cfg != nil {
		capacity += len(cfg.Rigs)
	}
	candidates := make([]string, 0, capacity)
	add := func(dir string) {
		if dir == "" {
			return
		}
		for _, existing := range candidates {
			if existing == dir {
				return
			}
		}
		candidates = append(candidates, dir)
	}
	if cfg != nil {
		if rd := rigDirForBead(cfg, beadID); rd != "" {
			add(resolveStoreScopeRoot(cityPath, rd))
		}
	}
	add(cityPath)
	if cfg != nil {
		for _, rig := range cfg.Rigs {
			if strings.TrimSpace(rig.Path) == "" {
				continue
			}
			add(resolveStoreScopeRoot(cityPath, rig.Path))
		}
	}
	return candidates
}

type convoyStoreView struct {
	path  string
	store beads.Store
	role  convoyViewRole
}

// convoyViewRole says how a view's rows relate to the other views' rows. It is
// the only thing a fan-out merge needs to know about where a store came from.
type convoyViewRole int

const (
	// convoyViewOrdinary is a store the directory scan enumerated. Its ids are
	// its own: a city and a rig that each mint "gc-1" hold two different beads,
	// and a merge that collapsed them would delete one from the output.
	convoyViewOrdinary convoyViewRole = iota
	// convoyViewClassBinding is the city's relocated class binding — the store
	// `gc storage migrate` moved the infrastructure classes INTO, and the one
	// the city has gone on mutating since.
	convoyViewClassBinding
	// convoyViewMigrationSource is the city store the migration copied OUT of.
	// The copies it retained are frozen at cutover and share their ids with the
	// binding's live rows, so they are the one duplicate a merge can safely
	// collapse.
	convoyViewMigrationSource
)

// convoyBindingViewPath is what the class binding is called in fan-out output.
//
// It is deliberately not a directory. No `bd` invocation can be rooted there
// and no lock can be taken on it, so a caller that treats a view's path as a
// working directory has to check the view's role first.
const convoyBindingViewPath = "city (class binding)"

// isClassBinding reports whether this view is the city's relocated class
// binding rather than one of the directories the scan enumerated.
func (v convoyStoreView) isClassBinding() bool {
	return v.role == convoyViewClassBinding
}

// classBindingStore is the store of the class-binding view among views, or nil
// when they federate none: a city that relocates no class.
func classBindingStore(views []convoyStoreView) beads.Store {
	for _, view := range views {
		if view.isClassBinding() {
			return view.store
		}
	}
	return nil
}

// scopePath is the directory whose SCOPE owns the view's rows.
//
// Every view but the class binding is itself a scope root, so this is usually
// the view's own path. The binding is not a directory at all — it is where the
// city's infrastructure classes were relocated to — and its rows belong to the
// city scope, which is the answer three separate questions need: which store ref
// a workflow root implies when it carries none, which scope a source-workflow
// lock is keyed on, and whether two matched views are one scope or two.
func (v convoyStoreView) scopePath(cityPath string) string {
	if v.isClassBinding() {
		return cityPath
	}
	return v.path
}

// convoyStoreViewsWithBinding federates a directory scan's views with the
// city's relocated class binding, and reports a refusal rather than deciding
// what to do about it.
//
// The scan enumerates DIRECTORIES, and a relocated binding is not one of them.
// On a converged city that makes every fan-out read the copies `gc storage
// migrate` retained — frozen at cutover, never mutated since — while the rows
// the city actually works are invisible. Appending the binding as one more view
// is what closes that, and marking the city's view as the migration source is
// what lets the merge collapse the resulting duplicate.
//
// A REFUSED binding comes back as an error with the views unchanged, because
// the two kinds of caller need opposite things from it. A read can print what
// it has and say what is missing; a destructive sweep cannot, because reaching
// only some of the rows it was asked to delete is worse than deleting nothing.
// Deciding that here would force one of them to be wrong.
//
// Both shapes of refusal arrive as an error and neither arrives as "this city
// relocates nothing". A city configured for a binding it has not converged on
// resolves to a refusedClassStore carrying the boot gate's sentence; a city
// serving its classes from more than one binding is a topology this build
// refuses outright, and that is a STANDING verdict about the city rather than a
// fault this read ran into, so it is marked as one. Reporting either as
// unrelocated would send the fan-out to the directory scan alone — the retained
// pre-migration copies, printed as live rows — which is the confidently stale
// answer this federation exists to close.
func convoyStoreViewsWithBinding(cityPath string, views []convoyStoreView) ([]convoyStoreView, error) {
	relocated, isRelocated, err := cliSoleClassBinding(cityPath)
	if err != nil {
		return views, standingStorageRefusal{err: err}
	}
	binding := relocated.Store
	if !isRelocated || binding == nil {
		return views, nil
	}
	if refusal, refused := binding.(refusedClassStore); refused {
		return views, refusal.err
	}
	for _, view := range views {
		// The scan already opened this exact store, so the binding is not a
		// second leg — it is the one that is there. Adding it would duplicate
		// every row against itself. This is relocatedGraphLegFrom's identity
		// gate, applied to a list of views.
		//
		// Both operands are pointer-typed HERE, which is what keeps the `==`
		// away from the non-comparable dynamic type that panics an interface
		// compare: the scan side is whatever opener openConvoyStores was handed,
		// and every production opener ends in a pointer store —
		// openStoreAtForCity and openOneShotStoreAtForCityWithConfig through
		// wrapStoreWithBeadPolicies, openControlStoreAtForCity through
		// that or the *beads.BdStore control factory — while the binding side is
		// constructor-opened and its one value-typed route, refusedClassStore,
		// already returned above. relocatedGraphLegFrom carries the same
		// argument, but its own doc says production no longer calls it, so the
		// operand set is named here rather than only by reference to a function
		// documented as dead.
		if view.store == binding {
			return views, nil
		}
	}

	merged := make([]convoyStoreView, 0, len(views)+1)
	for _, view := range views {
		if samePath(view.path, cityPath) {
			view.role = convoyViewMigrationSource
		}
		merged = append(merged, view)
	}
	return append(merged, convoyStoreView{
		path:  convoyBindingViewPath,
		store: binding,
		role:  convoyViewClassBinding,
	}), nil
}

// convoyStoreViewsForRead is convoyStoreViewsWithBinding for the surfaces that
// only READ, which continue past a refusal and say so.
//
// A refused city still serves work from its work ledger, so failing the whole
// listing would take `gc beads list` and `gc convoy list` away from every city
// whose storage configuration is mid-repair. The rows the binding holds are
// missing from that output, though, so the omission is announced — every run,
// not once per process, because each invocation is a fresh answer and has to
// carry its own caveat.
//
// The caveat says both halves, because on a converged city the omission is not
// the whole hazard. The migration RETAINED a frozen copy of every row it moved,
// and it is the binding's answer that supersedes those copies — so while the
// refusal stands they are no longer superseded and print as live rows in place
// of the ones that are missing. A convoy the city closed in the binding lists
// open again for exactly as long as the binding cannot be read.
//
// "Only READ" is the whole precondition, so the caller set is named rather than
// assumed: `gc beads list`, `gc convoy list`, and `gc convoy stranded`, none of
// which write. A caller that mutates takes convoyStoreViewsWithBinding directly
// and refuses — doConvoyCheckFallback does, and federateSweepViews does it for
// the sweeps — because the frozen rows this tolerates printing are rows a
// mutation would act on.
func convoyStoreViewsForRead(cityPath string, views []convoyStoreView, stderr io.Writer, cmdName string) []convoyStoreView {
	merged, err := convoyStoreViewsWithBinding(cityPath, views)
	if err != nil {
		fmt.Fprintf(stderr, "%s: the city's relocated class binding is unreadable, so any beads it holds are missing from this output and retained pre-migration copies of them may appear in their place as stale open rows: %v\n", cmdName, err) //nolint:errcheck // best-effort stderr
	}
	return merged
}

// convoyOwnershipProbeBatch bounds how many ids one ownership probe puts on the
// wire, because an unbounded IN-list is a query no sqlite binding can run.
//
// The IDs filter compiles to one bound variable per id (`b.id IN (?,...,?)` in
// sqliteListSQL, with no chunking of its own) and modernc sqlite refuses any
// statement carrying more than 32766 of them. The candidate set is every
// migration-source row matching the caller's query and `gc beads list` runs
// unbounded, so on a converged city with a long history the probe would carry
// the whole work ledger and come back "too many SQL variables" — failing the
// read outright on exactly the large migrated cities the federation exists for.
// Batching under the cap keeps the probe O(candidates/batch) round trips rather
// than the one-per-row it replaced.
const convoyOwnershipProbeBatch = 30000

// convoyBindingOwnedIDs asks the class binding which of these ids it HOLDS.
//
// This is deliberately not "which of these ids did the binding return for the
// caller's query". Those are different questions, and answering the second one
// is how a migrated city ends up serving frozen rows: `gc convoy list` asks
// every store for its OPEN convoys, so the moment the city closes a relocated
// convoy in the binding — the normal end of every migrated workflow, not an edge
// case — the binding stops answering for that id, the retained copy stops
// looking superseded, and a convoy the city finished prints open forever.
//
// So the ownership probe carries only the ids it is asking about and
// IncludeClosed, and no filter of the caller's reaches it. ListQuery.IDs is the
// IN-list form of a batch of Gets and counts as a filter, so it needs no
// AllowScan and costs one query per batch rather than one per row.
//
// A probe that FAILS is an error, never an empty answer. Reading a fault as "the
// binding holds none of these" would serve every frozen twin as live data and
// say nothing about why.
func convoyBindingOwnedIDs(binding beads.Store, ids []string) (map[string]bool, error) {
	owned := make(map[string]bool, len(ids))
	if binding == nil || len(ids) == 0 {
		return owned, nil
	}
	for start := 0; start < len(ids); start += convoyOwnershipProbeBatch {
		batch := ids[start:min(start+convoyOwnershipProbeBatch, len(ids))]
		held, err := binding.List(beads.ListQuery{IDs: batch, IncludeClosed: true})
		if err != nil {
			return nil, fmt.Errorf("asking %s which ids it holds: %w", convoyBindingViewPath, err)
		}
		for _, b := range held {
			owned[b.ID] = true
		}
	}
	return owned, nil
}

// mergeConvoyViewRows folds one row set per view into one, dropping the frozen
// copies a class binding supersedes.
//
// Ids are unique only WITHIN a store, so this is not an id dedupe: a city and a
// rig that each mint "gc-1" hold two different beads and both belong in the
// output. The one place an id means the same bead twice is the migration, which
// copies a class into the binding with ids preserved and deletes nothing — so
// the migration source's copy is a frozen duplicate of a row the binding now
// owns. That pair, and only that pair, collapses, with the binding winning.
//
// Which is why the supersede question is asked of the BINDING and only about the
// migration source's ids, rather than read off the two row sets. A rig's id is
// never put to the binding at all, so the role scoping is structural; and the
// answer does not depend on whether the binding's own row happened to survive
// the caller's filter, so a relocated bead the city has since closed still
// supersedes its twin.
func mergeConvoyViewRows[T any](views []convoyStoreView, rows [][]T, idOf func(T) string) ([]T, error) {
	var binding beads.Store
	for i, view := range views {
		if view.role == convoyViewClassBinding && len(rows) > i {
			binding = view.store
		}
	}
	var candidates []string
	for i, view := range views {
		if view.role != convoyViewMigrationSource || len(rows) <= i {
			continue
		}
		for _, row := range rows[i] {
			candidates = append(candidates, idOf(row))
		}
	}
	owned, err := convoyBindingOwnedIDs(binding, candidates)
	if err != nil {
		return nil, err
	}
	merged := make([]T, 0)
	for i, view := range views {
		if len(rows) <= i {
			continue
		}
		for _, row := range rows[i] {
			if view.role == convoyViewMigrationSource && owned[idOf(row)] {
				continue
			}
			merged = append(merged, row)
		}
	}
	return merged, nil
}

func openConvoyStores(cfg *config.City, cityPath, beadID string, openStore func(string) (beads.Store, error)) ([]convoyStoreView, error) {
	var firstErr error
	stores := openConvoyStoreDirs(convoyStoreCandidates(cfg, cityPath, beadID), openStore, func(_ string, err error) {
		if firstErr == nil {
			firstErr = err
		}
	})
	if len(stores) > 0 {
		return stores, nil
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, fmt.Errorf("no convoy stores available")
}

// openConvoyStoreDirs opens each of dirs as an ordinary convoy store view and
// hands every dir that fails to open to onErr, so each caller states its own
// policy for a store it could not open.
func openConvoyStoreDirs(dirs []string, openStore func(string) (beads.Store, error), onErr func(dir string, err error)) []convoyStoreView {
	var stores []convoyStoreView
	for _, dir := range dirs {
		store, err := openStore(dir)
		if err != nil {
			onErr(dir, err)
			continue
		}
		stores = append(stores, convoyStoreView{path: dir, store: store, role: convoyViewOrdinary})
	}
	return stores
}

func resolveConvoyStore(convoyID string, cfg *config.City, cityPath string, openStore func(string) (beads.Store, error)) (beads.Store, error) {
	store, _, err := resolveOwningStoreDir(convoyID, cfg, cityPath, openStore)
	return store, err
}

// resolveOwningStoreDir resolves the store that owns beadID and the candidate
// store directory it was found in, probing each prefix-aware convoy store
// candidate rooted at cityPath. It returns an error when beadID resolves in
// more than one store (ambiguous) and beads.ErrNotFound when no candidate
// holds it.
//
// The candidate set is the convoy class-store ordering (the graph store the
// convoy bead lives in, plus the per-rig work stores its members may live in).
// The scan does not stop at the first hit: it probes every candidate so a bead
// present in more than one store is rejected rather than silently resolved to
// one, enforcing the "resolution requires a uniquely addressable bead id"
// contract. A candidate's not-found probe is skipped; any other error is
// returned immediately. The returned directory maps back to the owning
// candidate.
//
// A suspended rig's store is not probed unless beadID routes to that rig (see
// byIDStoreOpener): uniqueness is enforced among the stores something awake
// reads, and suspension stays quiescence for every by-id caller.
//
// # The binding leg comes first, and it short-circuits the uniqueness contract
//
// A relocated class binding is not one of the city's directories, so the scan
// below cannot reach it. On a converged city that means an infrastructure bead
// is answered by the copy `gc storage migrate` RETAINED in the city store —
// frozen at migration time — and the caller then writes through it. So the
// binding is resolved first, through the shared residency contract.
//
// A binding hit returns without consulting the ambiguity rule, deliberately.
// Dual residency is not ambiguity: the migration copies with ids preserved and
// deletes nothing, so a relocated bead is SUPPOSED to exist twice and there is
// a known winner. Refusing it as ambiguous would break every convoy command on
// exactly the cities that completed the migration.
//
// The directory reported for a binding hit is the CITY's, not the binding's,
// and that is not a fudge. Callers map this directory to a store-ref
// ("city:<name>" / "rig:<name>") that scopes molecule-root lookups. These beads
// lived in the city store and carried the city's ref before the migration moved
// them; a binding is not a rig and has no ref of its own, and inventing one
// would strand every root recorded before the move.
func resolveOwningStoreDir(beadID string, cfg *config.City, cityPath string, openStore func(string) (beads.Store, error)) (beads.Store, string, error) {
	owner, ownedByBinding, err := cliByIDBindingOwner(cityPath, beadID)
	if err != nil {
		return nil, "", err
	}
	openStore = byIDStoreOpener(cfg, cityPath, beadID, openStore)
	if ownedByBinding {
		if err := refuseBindingRigCollision(beadID, cfg, cityPath, openStore); err != nil {
			return nil, "", err
		}
		return owner.Store, cityPath, nil
	}

	candidates, err := openConvoyStores(cfg, cityPath, beadID, openStore)
	if err != nil {
		return nil, "", err
	}
	var (
		foundStore beads.Store
		foundDir   string
	)
	for _, candidate := range candidates {
		if candidate.store == nil {
			continue
		}
		if _, err := candidate.store.Get(beadID); err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				continue
			}
			return nil, "", err
		}
		if foundStore != nil {
			return nil, "", fmt.Errorf("bead %s exists in multiple stores (%s and %s); resolution requires a uniquely addressable bead id", beadID, foundDir, candidate.path)
		}
		foundStore = candidate.store
		foundDir = candidate.path
	}
	if foundStore == nil {
		return nil, "", beads.ErrNotFound
	}
	return foundStore, foundDir, nil
}

// byIDStoreOpener wraps openStore for a by-id probe so that a suspended rig's
// store is left closed: the wrapped opener returns a nil store for it, which
// the probes skip. A store the city or an awake rig also reads stays open, as
// in convoyCheckStoreCandidates.
//
// By-id resolution runs unattended — bd's on-close autoclose hooks, the
// supervisor's autoclose sweep, execution-fact emission on a primary-store
// miss, and gc convoy status run by orders — and its uniqueness probe reads
// every candidate. On a bd-owned proxied rig that read restarts the pair the
// controller stopped when the rig was suspended (beads_quiescence.go), so the
// probe alone would keep a suspended rig warm. An id whose prefix routes to a
// suspended rig is a question about that rig's bead, so that rig's store is
// still read.
func byIDStoreOpener(cfg *config.City, cityPath, beadID string, openStore func(string) (beads.Store, error)) func(string) (beads.Store, error) {
	asleep := byIDSuspendedStoreRoots(cfg, cityPath, beadID)
	if len(asleep) == 0 {
		return openStore
	}
	return func(dir string) (beads.Store, error) {
		if len(asleep[normalizePathForCompare(dir)]) > 0 {
			return nil, nil
		}
		return openStore(dir)
	}
}

// byIDSuspendedStoreRoots is suspendedRigStoreRoots less the store root of the
// rig beadID's prefix routes to: the suspended stores a by-id probe of beadID
// leaves unopened.
func byIDSuspendedStoreRoots(cfg *config.City, cityPath, beadID string) map[string][]string {
	asleep := suspendedRigStoreRoots(cfg, cityPath)
	if len(asleep) == 0 {
		return asleep
	}
	if rd := rigDirForBead(cfg, beadID); rd != "" {
		delete(asleep, normalizePathForCompare(resolveStoreScopeRoot(cityPath, rd)))
	}
	return asleep
}

// refuseBindingRigCollision restores the uniqueness contract to the one case
// the binding short-circuit takes it away from without meaning to.
//
// A binding hit returns before the scan runs, and the scan is where "this id
// exists in more than one store" is refused. Skipping it is right for the CITY
// store, whose copy of a relocated id is the migration working as designed, and
// wrong for a RIG: a rig is never a migration target, so it has no retained copy
// to be excused, and one holding the same id is two ledgers disagreeing by
// accident. Answering that silently from the binding means whichever caller
// follows — a close, a land, a convoy walk — acts on one copy while the other
// stays open forever, which is the failure the contract was written for.
//
// So the probe is the rigs and only the rigs, and only for an id no reserved
// class prefix claims. A reserved prefix is minted by the binding and by nothing
// else, so a rig cannot hold one legitimately and the walk would cost every
// reserved-id resolution — bd's on-close hook among them, and it closes in
// bursts — to learn nothing.
//
// Read faults are refusals, not skips. This fronts resolveOwningStoreDir, whose
// callers are the mutations reached through resolveConvoyStore — `gc convoy
// target`/`add`/`close`/`land` — and autocloseOwningStore, which absorbs the
// refusal into its own ok=false, but ALSO the pure read `gc convoy status`. It
// refuses there too: a rig that cannot answer has not established the id is
// uniquely addressable, and a read served from one of two disagreeing ledgers is
// the same wrong answer whether or not a write follows it. The error policy is
// the scan's own, one function down, for the same probe.
func refuseBindingRigCollision(beadID string, cfg *config.City, cityPath string, openStore func(string) (beads.Store, error)) error {
	if bdIDIsClassReserved(beadID) {
		return nil
	}
	candidates, err := openConvoyStores(cfg, cityPath, beadID, openStore)
	if err != nil {
		return err
	}
	for _, candidate := range candidates {
		if candidate.store == nil || samePath(candidate.path, cityPath) {
			continue
		}
		if _, err := candidate.store.Get(beadID); err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				continue
			}
			return err
		}
		return fmt.Errorf("bead %s exists in multiple stores (%s and %s); resolution requires a uniquely addressable bead id", beadID, convoyBindingViewPath, candidate.path)
	}
	return nil
}

// openAllConvoyStoresAt opens every convoy store for a pre-resolved cityPath,
// used by routed callers that already resolved the city before dispatching
// to the fallback path. A store it cannot open is skipped, so gc beads show's
// lookup by id and gc convoy stranded still read the healthy stores.
func openAllConvoyStoresAt(cityPath string, stderr io.Writer, cmdName string) ([]convoyStoreView, int) {
	cfg, prov, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", cmdName, err) //nolint:errcheck // best-effort stderr
		return nil, 1
	}
	emitLoadCityConfigWarnings(stderr, prov)
	// Each open reuses this invocation's cfg rather than reloading city.toml
	// and every pack include once per store.
	stores, err := openConvoyStores(cfg, cityPath, "", func(storeDir string) (beads.Store, error) {
		return openOneShotStoreAtForCityWithConfig(storeDir, cityPath, cfg)
	})
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", cmdName, err)                   //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, "hint: run \"gc doctor\" for diagnostics") //nolint:errcheck // best-effort stderr
		return nil, 1
	}
	return stores, 0
}

// openEveryStoreAt is openAllConvoyStoresAt for a listing that must not come
// out short (gc convoy list, gc beads list). Any store it cannot open is named
// on stderr, as the storeNoun store at its directory, and fails the command: a
// listing that silently left out a rig's rows would read as the city's
// complete answer, while the supervisor reports that same store as a partial
// answer the API route refuses. With skipSuspendedRigs, a store only suspended
// rigs reach is left unopened and its rigs named on stderr, as gc convoy check
// leaves it (convoyCheckStoreCandidates): the supervisor's /convoys leaves the
// same stores out, while its /beads still reads them. It opens through
// openStoreForCity, which adds no raw-store debt but loads the city config
// again for each store it opens.
func openEveryStoreAt(cityPath string, stderr io.Writer, cmdName, storeNoun string, skipSuspendedRigs bool) ([]convoyStoreView, int) {
	cfg, prov, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", cmdName, err) //nolint:errcheck // best-effort stderr
		return nil, 1
	}
	emitLoadCityConfigWarnings(stderr, prov)
	var candidates, suspended []string
	if skipSuspendedRigs {
		candidates, suspended = convoyCheckStoreCandidates(cfg, cityPath)
	} else {
		candidates = convoyStoreCandidates(cfg, cityPath, "") // residency:allow — openAllConvoyStoresAt's own enumeration, re-walked so a store that cannot open fails the listing instead of vanishing from it (the supervisor reports the same store as a partial answer)
	}
	for _, rig := range suspended {
		fmt.Fprintf(stderr, "%s: rig %q is suspended; its %ss are listed once it resumes\n", cmdName, rig, storeNoun) //nolint:errcheck // best-effort stderr
	}
	failed := 0
	stores := openConvoyStoreDirs(candidates, openStoreForCity(cityPath), func(dir string, err error) {
		fmt.Fprintf(stderr, "%s: opening the %s store at %s: %v\n", cmdName, storeNoun, dir, err) //nolint:errcheck // best-effort stderr
		failed++
	})
	if failed == 0 && len(stores) > 0 {
		return stores, 0
	}
	if failed == 0 {
		fmt.Fprintf(stderr, "%s: no %s stores available\n", cmdName, storeNoun) //nolint:errcheck // best-effort stderr
	}
	fmt.Fprintln(stderr, "hint: run \"gc doctor\" for diagnostics") //nolint:errcheck // best-effort stderr
	return nil, 1
}

// convoyCheckStoreCandidates is convoyStoreCandidates without the suspended
// rigs' stores, which it names in skipped. A store the city or an awake rig
// also reads stays in: suspension retires a rig, not a store something awake
// reads from. gc convoy check and gc convoy list both read this set.
func convoyCheckStoreCandidates(cfg *config.City, cityPath string) (candidates, skipped []string) {
	candidates = convoyStoreCandidates(cfg, cityPath, "") // residency:allow — the list openConvoyStores walks, minus suspended rigs; decides no binding, namespace or leg order
	asleep := suspendedRigStoreRoots(cfg, cityPath)
	if len(asleep) == 0 {
		return candidates, nil
	}
	kept := make([]string, 0, len(candidates))
	for _, dir := range candidates {
		if names := asleep[normalizePathForCompare(dir)]; len(names) > 0 {
			skipped = append(skipped, names...)
			continue
		}
		kept = append(kept, dir)
	}
	return kept, skipped
}

// suspendedRigStoreRoots maps the normalized store root of each suspended rig
// to the suspended rigs rooted there, leaving out a root the city or an awake
// rig also reads: suspension retires a rig, not a store something awake reads
// from. It returns an empty map when no rig is suspended.
func suspendedRigStoreRoots(cfg *config.City, cityPath string) map[string][]string {
	asleep := map[string][]string{}
	suspended := buildEffectiveSuspendedRigNames(cfg, loadSuspensionStateBestEffort(cityPath))
	if len(suspended) == 0 {
		return asleep
	}
	awake := map[string]bool{normalizePathForCompare(cityPath): true}
	for _, rig := range cfg.Rigs {
		if strings.TrimSpace(rig.Path) == "" {
			continue
		}
		root := normalizePathForCompare(resolveStoreScopeRoot(cityPath, rig.Path))
		if suspended[rig.Name] {
			asleep[root] = append(asleep[root], rig.Name)
		} else {
			awake[root] = true
		}
	}
	for root := range awake {
		delete(asleep, root)
	}
	return asleep
}

// openConvoyCheckStoresAt opens the stores gc convoy check walks: it is
// openAllConvoyStoresAt for a command that also runs unattended (the core
// pack's convoy-autoclose-backstop order, hourly). A suspended rig's store is
// left unopened and named on stderr, since suspension is quiescence
// (beads_quiescence.go). A store that fails to open is named and counted in
// unopened rather than dropped, so the check reports itself incomplete instead
// of claiming a sweep it did not make.
func openConvoyCheckStoresAt(cityPath string, stderr io.Writer) (stores []convoyStoreView, unopened, code int) {
	cfg, prov, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy check: %v\n", err) //nolint:errcheck // best-effort stderr
		return nil, 0, 1
	}
	emitLoadCityConfigWarnings(stderr, prov)
	candidates, suspended := convoyCheckStoreCandidates(cfg, cityPath)
	for _, rig := range suspended {
		fmt.Fprintf(stderr, "gc convoy check: rig %q is suspended; its convoys are checked once it resumes\n", rig) //nolint:errcheck // best-effort stderr
	}
	stores = openConvoyStoreDirs(candidates, func(dir string) (beads.Store, error) {
		return openStoreAtForCity(dir, cityPath)
	}, func(dir string, err error) {
		fmt.Fprintf(stderr, "gc convoy check: opening the store at %s: %v\n", dir, err) //nolint:errcheck // best-effort stderr
		unopened++
	})
	if len(stores) == 0 {
		fmt.Fprintln(stderr, "gc convoy check: no convoy store could be opened") //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, "hint: run \"gc doctor\" for diagnostics")          //nolint:errcheck // best-effort stderr
		return nil, unopened, 1
	}
	return stores, unopened, 0
}

type convoyWithStore struct {
	store beads.Store
	bead  beads.Bead
}

type convoyProgressJSON struct {
	Closed         int `json:"closed"`
	Total          int `json:"total"`
	DanglingTracks int `json:"dangling_tracks,omitempty"`
}

type convoyFieldsJSON struct {
	Owner  string `json:"owner,omitempty"`
	Notify string `json:"notify,omitempty"`
	Merge  string `json:"merge,omitempty"`
	Target string `json:"target,omitempty"`
}

type convoySummaryJSON struct {
	ID       string             `json:"id"`
	Title    string             `json:"title"`
	Status   string             `json:"status"`
	Progress convoyProgressJSON `json:"progress"`
	Owned    bool               `json:"owned"`
	Fields   convoyFieldsJSON   `json:"fields,omitempty"`
	ChildIDs []string           `json:"child_ids,omitempty"`
}

type convoyListSummaryJSON struct {
	Total int `json:"total"`
	// HiddenSynthetic counts the synthetic convoys left out of Convoys;
	// --include-synthetic lists them.
	HiddenSynthetic int `json:"hidden_synthetic,omitempty"`
}

type convoyListResultJSON struct {
	SchemaVersion string                `json:"schema_version"`
	Convoys       []convoySummaryJSON   `json:"convoys"`
	Summary       convoyListSummaryJSON `json:"summary"`
}

type convoyChildJSON struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Status        string `json:"status"`
	Type          string `json:"type"`
	Assignee      string `json:"assignee,omitempty"`
	DanglingTrack bool   `json:"dangling_track,omitempty"`
}

type convoyDetailJSON struct {
	ID     string           `json:"id"`
	Title  string           `json:"title"`
	Status string           `json:"status"`
	Owned  bool             `json:"owned"`
	Fields convoyFieldsJSON `json:"fields,omitempty"`
	Labels []string         `json:"labels,omitempty"`
}

type convoyStatusResultJSON struct {
	SchemaVersion string             `json:"schema_version"`
	Convoy        convoyDetailJSON   `json:"convoy"`
	Progress      convoyProgressJSON `json:"progress"`
	Children      []convoyChildJSON  `json:"children"`
}

// collectOpenConvoys lists the open convoys across stores, failing at the
// first store whose list fails.
func collectOpenConvoys(stores []convoyStoreView) ([]convoyWithStore, error) {
	return collectConvoysAcross(stores, func(view convoyStoreView, err error) error {
		return fmt.Errorf("listing convoys in %s: %w", view.path, err)
	})
}

// collectConvoysForCheck is collectOpenConvoys for gc convoy check, which goes
// on past an ordinary store whose list fails: it names the store on stderr,
// counts it in unlisted and leaves its convoys out, so nothing in it is
// closed. A class binding whose list fails still fails the check, as
// doConvoyCheckFallback refuses a binding it cannot read: the binding holds the
// city's relocated convoys and is what supersedes the migration source's
// frozen copies of them, so the check does not run without it.
func collectConvoysForCheck(stores []convoyStoreView, stderr io.Writer) (convoys []convoyWithStore, unlisted int, err error) {
	convoys, err = collectConvoysAcross(stores, func(view convoyStoreView, listErr error) error {
		if view.isClassBinding() {
			return fmt.Errorf("listing convoys in %s: %w", view.path, listErr)
		}
		fmt.Fprintf(stderr, "gc convoy check: listing convoys in the store at %s: %v\n", view.path, listErr) //nolint:errcheck // best-effort stderr
		unlisted++
		return nil
	})
	return convoys, unlisted, err
}

// collectConvoysAcross lists the open convoys in every store, merges them
// across the views (mergeConvoyViewRows) and sorts them by ID. A store whose
// list fails goes to onListErr: a nil return leaves that store's convoys out,
// and an error ends the collection with it.
func collectConvoysAcross(stores []convoyStoreView, onListErr func(convoyStoreView, error) error) ([]convoyWithStore, error) {
	rows := make([][]convoyWithStore, len(stores))
	for i, candidate := range stores {
		all, err := candidate.store.List(beads.ListQuery{Type: "convoy"})
		if err != nil {
			if stop := onListErr(candidate, err); stop != nil {
				return nil, stop
			}
			continue
		}
		for _, b := range all {
			rows[i] = append(rows[i], convoyWithStore{store: candidate.store, bead: b})
		}
	}
	convoys, err := mergeConvoyViewRows(stores, rows, func(c convoyWithStore) string { return c.bead.ID })
	if err != nil {
		return nil, err
	}
	sortConvoysForListing(convoys, func(c convoyWithStore) beads.Bead { return c.bead })
	return convoys, nil
}

// sortConvoysForListing orders convoys the way every convoy listing prints
// them, on every route: by ID, then by title for two stores' convoys that
// share an ID.
func sortConvoysForListing[T any](convoys []T, beadOf func(T) beads.Bead) {
	sort.SliceStable(convoys, func(i, j int) bool {
		a, b := beadOf(convoys[i]), beadOf(convoys[j])
		if a.ID == b.ID {
			return a.Title < b.Title
		}
		return a.ID < b.ID
	})
}

func convoyProgressFromChildren(children []beads.Bead) convoyProgressJSON {
	progress := convoyProgressJSON{Total: len(children)}
	for _, ch := range children {
		if convoycore.IsTerminalStatus(ch.Status) {
			progress.Closed++
		}
		if convoycore.IsUnresolvedTrackedItem(ch) {
			progress.DanglingTracks++
		}
	}
	return progress
}

func formatConvoyProgress(progress convoyProgressJSON) string {
	text := fmt.Sprintf("%d/%d closed", progress.Closed, progress.Total)
	if progress.DanglingTracks > 0 {
		suffix := "tracks"
		if progress.DanglingTracks == 1 {
			suffix = "track"
		}
		text += fmt.Sprintf(" (%d dangling %s)", progress.DanglingTracks, suffix)
	}
	return text
}

func openConvoyStoreByID(convoyID string, stderr io.Writer, cmdName string) (beads.Store, int) {
	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", cmdName, err) //nolint:errcheck // best-effort stderr
		return nil, 1
	}
	return openConvoyStoreByIDAt(convoyID, cityPath, stderr, cmdName)
}

// openConvoyStoreByIDAt is openConvoyStoreByID with a pre-resolved cityPath,
// used by routed callers that already resolved the city before dispatching
// to a fallback or mutation path.
func openConvoyStoreByIDAt(convoyID, cityPath string, stderr io.Writer, cmdName string) (beads.Store, int) {
	cfg, prov, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", cmdName, err) //nolint:errcheck // best-effort stderr
		return nil, 1
	}
	emitLoadCityConfigWarnings(stderr, prov)
	// Each probed store reuses this invocation's cfg; see openAllConvoyStoresAt.
	store, err := resolveConvoyStore(convoyID, cfg, cityPath, func(storeDir string) (beads.Store, error) {
		return openOneShotStoreAtForCityWithConfig(storeDir, cityPath, cfg)
	})
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", cmdName, err)                   //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, "hint: run \"gc doctor\" for diagnostics") //nolint:errcheck // best-effort stderr
		return nil, 1
	}
	return store, 0
}

// doConvoyList lists open convoys with progress counts.
func doConvoyList(store beads.Store, stdout, stderr io.Writer) int {
	return doConvoyListAcrossStores([]convoyStoreView{{store: store}}, convoyListOptions{}, stdout, stderr)
}

func listConvoyChildren(store beads.Store, convoyID string, includeClosed bool) ([]beads.Bead, error) {
	return convoycore.MembersIn(convoycore.MemberClasses{Convoy: beads.WorkStore{Store: store}}, convoyID, includeClosed)
}

func doConvoyListAcrossStores(stores []convoyStoreView, opts convoyListOptions, stdout, stderr io.Writer) int {
	openConvoys, err := collectOpenConvoys(stores)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy list: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	convoys, hidden := withoutSyntheticConvoys(openConvoys, func(c convoyWithStore) beads.Bead { return c.bead }, opts.includeSynthetic)
	rows, err := convoyListRows(convoys)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy list: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return writeConvoyList(rows, hidden, opts.jsonOut, stdout, stderr)
}

// convoyListRows reads each convoy's members from the store it was listed
// from and summarizes it as a gc convoy list row.
func convoyListRows(convoys []convoyWithStore) ([]convoySummaryJSON, error) {
	rows := make([]convoySummaryJSON, 0, len(convoys))
	for _, c := range convoys {
		children, err := listConvoyChildren(c.store, c.bead.ID, true)
		if err != nil {
			return nil, fmt.Errorf("children of %s: %w", c.bead.ID, err)
		}
		rows = append(rows, convoySummaryFromBead(c.bead, children))
	}
	return rows, nil
}

// writeConvoyList prints gc convoy list's rows: the schema-v1 JSON result, or
// the ID/TITLE/PROGRESS table followed by the hidden-synthetic note. Both
// routes render through it, so they print the same thing for the same rows.
func writeConvoyList(rows []convoySummaryJSON, hidden int, jsonOut bool, stdout, stderr io.Writer) int {
	if jsonOut {
		if err := writeCLIJSONLine(stdout, convoyListResultJSON{
			SchemaVersion: "1",
			Convoys:       rows,
			Summary:       convoyListSummaryJSON{Total: len(rows), HiddenSynthetic: hidden},
		}); err != nil {
			fmt.Fprintf(stderr, "gc convoy list: writing JSON: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
		return 0
	}
	if len(rows) == 0 {
		fmt.Fprintln(stdout, "No open convoys") //nolint:errcheck // best-effort stdout
		writeHiddenSyntheticNote(stdout, hidden)
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tTITLE\tPROGRESS") //nolint:errcheck // best-effort stdout
	for _, row := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", row.ID, row.Title, formatConvoyProgress(row.Progress)) //nolint:errcheck // best-effort stdout
	}
	tw.Flush() //nolint:errcheck // best-effort stdout
	writeHiddenSyntheticNote(stdout, hidden)
	return 0
}

func convoySummaryFromBead(convoy beads.Bead, children []beads.Bead) convoySummaryJSON {
	childIDs := make([]string, 0, len(children))
	for _, ch := range children {
		childIDs = append(childIDs, ch.ID)
	}
	return convoySummaryJSON{
		ID:       convoy.ID,
		Title:    convoy.Title,
		Status:   convoy.Status,
		Progress: convoyProgressFromChildren(children),
		Owned:    hasLabel(convoy.Labels, "owned"),
		Fields:   convoyFieldsFromBead(convoy),
		ChildIDs: childIDs,
	}
}

func convoyFieldsFromBead(convoy beads.Bead) convoyFieldsJSON {
	fields := getConvoyFields(convoy)
	return convoyFieldsJSON{
		Owner:  fields.Owner,
		Notify: fields.Notify,
		Merge:  fields.Merge,
		Target: fields.Target,
	}
}

func newConvoyStatusCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status <id>",
		Short: "Show detailed convoy status",
		Long: `Show detailed status of a convoy and all its child issues.

Displays the convoy's ID, title, status, completion progress, and a
table of all child issues with their status and assignee.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if cmdConvoyStatus(args, jsonOut, stdout, stderr) != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSONL result")
	return cmd
}

// cmdConvoyStatus is the CLI entry point for convoy status.
func cmdConvoyStatus(args []string, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		return doConvoyStatusWithJSON(nil, args, jsonOut, stdout, stderr)
	}
	convoyID := args[0]
	return routeReadCmd("convoy status", stderr, convoyStatusAPIClient, func(cityPath string, c *api.Client, nilReason string) int {
		return routeConvoyStatus(cityPath, convoyID, c, nilReason, jsonOut, stdout, stderr)
	})
}

// convoyStatusAPIClient returns (client, "") when the API path is available,
// or (nil, reason) when the caller should fall back.
var convoyStatusAPIClient = func(cityPath string) (*api.Client, string) {
	if c := apiClient(cityPath); c != nil {
		return c, ""
	}
	return nil, apiClientFallbackReason(cityPath)
}

// routeConvoyStatus dispatches `convoy status` to the supervisor API when a
// controller is up; otherwise falls back to the local store resolver.
// Emits exactly one route=... log line per exit path (gated on GC_DEBUG).
func routeConvoyStatus(cityPath, convoyID string, c *api.Client, nilReason string, jsonOut bool, stdout, stderr io.Writer) int {
	var cr api.CachedRead[api.ConvoyStatusView]
	return routeRead(c, "convoy status", nilReason, stderr,
		func() error {
			var err error
			if cr, err = c.GetConvoy(convoyID); err != nil {
				return err
			}
			// Graph/workflow convoys return an empty Convoy.ID — force a fallback
			// so the workflow-aware local path can render it.
			if cr.Body.Convoy.ID == "" {
				return fallbackAfterFetch{Reason: "workflow-convoy"}
			}
			return nil
		},
		func() int { return renderConvoyStatusFromAPI(cr, jsonOut, stdout, stderr) },
		func() int { return doConvoyStatusFallback(cityPath, convoyID, jsonOut, stdout, stderr) },
	)
}

// renderConvoyStatusFromAPI renders the API-sourced convoy detail through the
// same writers as the local route. Progress is summarized from the members the
// server returned, exactly as the local route summarizes its own read
// (convoyProgressFromChildren), so it carries dangling_tracks too. The human
// output is followed by the cache-age footer on stderr when the server's cache
// is behind (writeCacheAgeFooter).
func renderConvoyStatusFromAPI(cr api.CachedRead[api.ConvoyStatusView], jsonOut bool, stdout, stderr io.Writer) int {
	convoy := cr.Body.Convoy
	children := cr.Body.Children
	progress := convoyProgressFromChildren(children)
	if jsonOut {
		return writeConvoyStatusJSON(convoy, children, progress, stdout, stderr)
	}
	writeConvoyStatusText(stdout, convoy, children, progress)
	writeCacheAgeFooter(stderr, cr.AgeSeconds, cr.Refresh)
	return 0
}

// convoyStatusLocalReadTimeout bounds the local read of "gc convoy status":
// the city config load, the by-id store open and resolution probe (including
// the one-shot storage-routes resolution it enters), the convoy Get and the
// member listing. beads.Store takes no context, so a stalled store call would
// otherwise hang the command and every formula step that calls it. 2m sits
// above the native store's 90s read-retry budget (beads.NativeReadRetryBudget),
// so a read that rides out a managed Dolt restart still completes.
//
// It does not sit above the bd fallback lane's budget (120s per read command,
// up to three attempts), so a read on that lane can be cut. Nothing cancels
// the abandoned read, so gc exits without the process-group kill that reaps a
// timed-out bd command: on Linux the parent-death signal still kills the bd
// process itself, on darwin it outlives gc. It is a var so tests can shorten
// it.
var convoyStatusLocalReadTimeout = 2 * time.Minute

// convoyStatusLocalResult is the outcome of the local convoy status read.
// A non-zero code means the store open already wrote its message (and the
// gc doctor hint) to the diagnostics writer; err is a read error the caller
// prints as "gc convoy status: <err>".
type convoyStatusLocalResult struct {
	convoy   beads.Bead
	children []beads.Bead
	code     int
	err      error
}

// convoyStatusLocalRead is the test seam for the bounded local read.
var convoyStatusLocalRead = readConvoyStatusLocal

// readConvoyStatusLocal opens the store that owns convoyID and reads the
// convoy and its members. Open diagnostics go to diag.
func readConvoyStatusLocal(cityPath, convoyID string, diag io.Writer) convoyStatusLocalResult {
	store, code := openConvoyStoreByIDAt(convoyID, cityPath, diag, "gc convoy status")
	if store == nil {
		return convoyStatusLocalResult{code: code}
	}
	convoy, children, err := readConvoyStatus(convoyID, store.Get, func(id string) ([]beads.Bead, error) {
		return listConvoyChildren(store, id, true)
	})
	return convoyStatusLocalResult{convoy: convoy, children: children, err: err}
}

// doConvoyStatusFallback is the direct-bd path for "gc convoy status". The
// read runs under convoyStatusLocalReadTimeout on its own goroutine writing
// to a private buffer; rendering happens here on the caller's writers. When
// the bound expires it reports the convoy, city and bound with the gc doctor
// hint and returns 1. The abandoned read's late output to that buffer is
// dropped, and run()'s exit path does not wait for the read: it leaves a
// storage-routes resolution still in flight to close its own routes
// (closeCLIStorageRoutes). Output the read sends to a process-wide writer
// instead, such as the storage-routes funnel's refusal and degraded-serving
// lines on cliStorageStderr, still appears if it arrives before the process
// exits.
func doConvoyStatusFallback(cityPath, convoyID string, jsonOut bool, stdout, stderr io.Writer) int {
	type readOutcome struct {
		result convoyStatusLocalResult
		diag   *bytes.Buffer
	}
	// Read the seam and the bound before spawning: an abandoned read can
	// outlive the caller, and with it a test's restore of the package vars.
	read := convoyStatusLocalRead
	bound := convoyStatusLocalReadTimeout
	done := make(chan readOutcome, 1)
	go func() {
		var diag bytes.Buffer
		result := read(cityPath, convoyID, &diag)
		done <- readOutcome{result: result, diag: &diag}
	}()

	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case out := <-done:
		stderr.Write(out.diag.Bytes()) //nolint:errcheck // best-effort stderr
		if out.result.code != 0 {
			return out.result.code
		}
		if out.result.err != nil {
			fmt.Fprintf(stderr, "gc convoy status: %v\n", out.result.err) //nolint:errcheck // best-effort stderr
			return 1
		}
		return renderConvoyStatus(out.result.convoy, out.result.children, jsonOut, stdout, stderr)
	case <-timer.C:
		fmt.Fprintf(stderr, "gc convoy status: local store read of convoy %s in %s did not finish within %s\n", convoyID, cityPath, bound) //nolint:errcheck // best-effort stderr
		fmt.Fprintln(stderr, "hint: run \"gc doctor\" for diagnostics")                                                                    //nolint:errcheck // best-effort stderr
		return 1
	}
}

// doConvoyStatus shows detailed status of a convoy and its children.
func doConvoyStatus(store beads.Store, args []string, stdout, stderr io.Writer) int {
	return doConvoyStatusWithJSON(store, args, false, stdout, stderr)
}

func doConvoyStatusWithJSON(store beads.Store, args []string, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "gc convoy status: missing convoy ID") //nolint:errcheck // best-effort stderr
		return 1
	}
	convoy, children, err := readConvoyStatus(args[0], store.Get, func(id string) ([]beads.Bead, error) {
		return listConvoyChildren(store, id, true)
	})
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy status: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return renderConvoyStatus(convoy, children, jsonOut, stdout, stderr)
}

// readConvoyStatus reads convoy id through get and its members (closed ones
// included) through members. It fails when the bead is not a convoy. The
// reads are passed as functions, not a store, so the bounded local route and
// doConvoyStatusWithJSON share it without another raw-store parameter.
func readConvoyStatus(id string, get func(string) (beads.Bead, error), members func(string) ([]beads.Bead, error)) (beads.Bead, []beads.Bead, error) {
	convoy, err := get(id)
	if err != nil {
		return beads.Bead{}, nil, err
	}
	if convoy.Type != "convoy" {
		return beads.Bead{}, nil, fmt.Errorf("bead %s is not a convoy", id)
	}
	children, err := members(id)
	if err != nil {
		return beads.Bead{}, nil, err
	}
	return convoy, children, nil
}

// renderConvoyStatus writes gc convoy status's text or JSON output for a
// convoy and its members and returns the exit code.
func renderConvoyStatus(convoy beads.Bead, children []beads.Bead, jsonOut bool, stdout, stderr io.Writer) int {
	progress := convoyProgressFromChildren(children)
	if jsonOut {
		return writeConvoyStatusJSON(convoy, children, progress, stdout, stderr)
	}
	writeConvoyStatusText(stdout, convoy, children, progress)
	return 0
}

// writeConvoyStatusText prints gc convoy status's human output for a convoy
// and its members. Both routes render through it.
func writeConvoyStatusText(stdout io.Writer, convoy beads.Bead, children []beads.Bead, progress convoyProgressJSON) {
	w := func(s string) { fmt.Fprintln(stdout, s) } //nolint:errcheck // best-effort stdout
	w(fmt.Sprintf("Convoy:   %s", convoy.ID))
	w(fmt.Sprintf("Title:    %s", convoy.Title))
	w(fmt.Sprintf("Status:   %s", convoy.Status))
	w(fmt.Sprintf("Progress: %s", formatConvoyProgress(progress)))
	fields := getConvoyFields(convoy)
	if hasLabel(convoy.Labels, "owned") {
		w("Lifecycle: owned")
	}
	if fields.Target != "" {
		w(fmt.Sprintf("Target:   %s", fields.Target))
	}
	if fields.Owner != "" {
		w(fmt.Sprintf("Owner:    %s", fields.Owner))
	}
	if fields.Notify != "" {
		w(fmt.Sprintf("Notify:   %s", fields.Notify))
	}
	if fields.Merge != "" {
		w(fmt.Sprintf("Merge:    %s", fields.Merge))
	}
	if len(children) == 0 {
		return
	}
	w("")
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tTITLE\tSTATUS\tASSIGNEE") //nolint:errcheck // best-effort stdout
	for _, ch := range children {
		assignee := ch.Assignee
		if assignee == "" {
			assignee = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", ch.ID, ch.Title, ch.Status, assignee) //nolint:errcheck // best-effort stdout
	}
	tw.Flush() //nolint:errcheck // best-effort stdout
}

func writeConvoyStatusJSON(convoy beads.Bead, children []beads.Bead, progress convoyProgressJSON, stdout, stderr io.Writer) int {
	childItems := make([]convoyChildJSON, 0, len(children))
	for _, ch := range children {
		childItems = append(childItems, convoyChildJSON{
			ID:            ch.ID,
			Title:         ch.Title,
			Status:        ch.Status,
			Type:          ch.Type,
			Assignee:      ch.Assignee,
			DanglingTrack: convoycore.IsUnresolvedTrackedItem(ch),
		})
	}
	if err := writeCLIJSONLine(stdout, convoyStatusResultJSON{
		SchemaVersion: "1",
		Convoy: convoyDetailJSON{
			ID:     convoy.ID,
			Title:  convoy.Title,
			Status: convoy.Status,
			Owned:  hasLabel(convoy.Labels, "owned"),
			Fields: convoyFieldsFromBead(convoy),
			Labels: convoy.Labels,
		},
		Progress: progress,
		Children: childItems,
	}); err != nil {
		fmt.Fprintf(stderr, "gc convoy status: writing JSON: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return 0
}

func newConvoyTargetCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "target <convoy-id> <branch>",
		Short: "Set the target branch on a convoy",
		Long: `Set the target branch metadata on a convoy.

Child work beads can inherit this target branch when slung with
feature-branch formulas such as mol-polecat-work.`,
		Args: cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			code := 0
			if jsonOut {
				code = cmdConvoyTargetJSON(args, true, stdout, stderr)
			} else {
				code = cmdConvoyTarget(args, stdout, stderr)
			}
			if code != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSONL result")
	return cmd
}

func cmdConvoyTarget(args []string, stdout, stderr io.Writer) int {
	return cmdConvoyTargetJSON(args, false, stdout, stderr)
}

func cmdConvoyTargetJSON(args []string, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		return doConvoyTargetJSON(nil, args, jsonOut, stdout, stderr)
	}
	convoyID := ""
	if len(args) > 0 {
		convoyID = args[0]
	}
	store, code := openConvoyStoreByID(convoyID, stderr, "gc convoy target")
	if store == nil {
		return code
	}
	return doConvoyTargetJSON(store, args, jsonOut, stdout, stderr)
}

func doConvoyTarget(store beads.Store, args []string, stdout, stderr io.Writer) int {
	return doConvoyTargetJSON(store, args, false, stdout, stderr)
}

func doConvoyTargetJSON(store beads.Store, args []string, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "gc convoy target: missing convoy ID or branch") //nolint:errcheck // best-effort stderr
		return 1
	}
	id := args[0]
	target := strings.TrimSpace(args[1])
	if target == "" {
		fmt.Fprintln(stderr, "gc convoy target: target branch cannot be empty") //nolint:errcheck // best-effort stderr
		return 1
	}

	convoy, err := store.Get(id)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy target: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if convoy.Type != "convoy" {
		fmt.Fprintf(stderr, "gc convoy target: bead %s is not a convoy\n", id) //nolint:errcheck // best-effort stderr
		return 1
	}
	if err := setConvoyFields(beads.WorkStore{Store: store}, id, ConvoyFields{Target: target}); err != nil {
		fmt.Fprintf(stderr, "gc convoy target: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	if jsonOut {
		return writeCLIJSONLineOrExit(stdout, stderr, "gc convoy target", convoyActionResult{SchemaVersion: "1", OK: true, Command: "convoy.target", Action: "target", ConvoyID: id, Target: target})
	}
	fmt.Fprintf(stdout, "Set target of convoy %s to %s\n", id, target) //nolint:errcheck // best-effort stdout
	return 0
}

func newConvoyAddCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "add <convoy-id> <bead-ids...>",
		Short: "Add one or more issues to a convoy",
		Long: `Link one or more existing issue beads to a convoy.

Adds a tracks dependency from the convoy to each issue, making it appear
in the convoy's progress tracking without changing the issue parent.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			code := 0
			if jsonOut {
				code = cmdConvoyAddJSON(args, true, stdout, stderr)
			} else {
				code = cmdConvoyAdd(args, stdout, stderr)
			}
			if code != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSONL result")
	return cmd
}

// cmdConvoyAdd is the CLI entry point for adding an issue to a convoy.
func cmdConvoyAdd(args []string, stdout, stderr io.Writer) int {
	return cmdConvoyAddJSON(args, false, stdout, stderr)
}

func cmdConvoyAddJSON(args []string, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		return doConvoyAddJSON(nil, args, jsonOut, stdout, stderr)
	}
	convoyID := ""
	if len(args) > 0 {
		convoyID = args[0]
	}
	store, code := openConvoyStoreByID(convoyID, stderr, "gc convoy add")
	if store == nil {
		return code
	}
	return doConvoyAddJSON(store, args, jsonOut, stdout, stderr)
}

// doConvoyAdd adds an issue to a convoy by recording a tracks dependency.
func doConvoyAdd(store beads.Store, args []string, stdout, stderr io.Writer) int {
	return doConvoyAddJSON(store, args, false, stdout, stderr)
}

func doConvoyAddJSON(store beads.Store, args []string, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "gc convoy add: usage: gc convoy add <convoy-id> <bead-ids...>") //nolint:errcheck // best-effort stderr
		return 1
	}
	convoyID := args[0]
	issueIDs := args[1:]

	convoy, err := store.Get(convoyID)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy add: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if convoy.Type != "convoy" {
		fmt.Fprintf(stderr, "gc convoy add: bead %s is not a convoy\n", convoyID) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Mirrors doConvoyCreateWithOptionsJSON's loop: every id given is
	// validated and tracked in turn, stopping on the first error, so a
	// multi-id call either fully succeeds or fails loudly instead of
	// silently dropping everything after the first id (GH#8422).
	for _, issueID := range issueIDs {
		if _, err := store.Get(issueID); err != nil {
			fmt.Fprintf(stderr, "gc convoy add: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}

		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beads.WorkStore{Store: store}}, convoyID, issueID); err != nil {
			fmt.Fprintf(stderr, "gc convoy add: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
	}

	if jsonOut {
		return writeCLIJSONLineOrExit(stdout, stderr, "gc convoy add", convoyActionResult{SchemaVersion: "1", OK: true, Command: "convoy.add", Action: "add", ConvoyID: convoyID, IssueIDs: issueIDs})
	}
	if len(issueIDs) == 1 {
		fmt.Fprintf(stdout, "Added %s to convoy %s\n", issueIDs[0], convoyID) //nolint:errcheck // best-effort stdout
	} else {
		fmt.Fprintf(stdout, "Added %d issue(s) to convoy %s\n", len(issueIDs), convoyID) //nolint:errcheck // best-effort stdout
	}
	return 0
}

func newConvoyCloseCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "close <id>",
		Short: "Close a convoy",
		Long: `Close a convoy bead manually.

Marks the convoy as closed regardless of child issue status. Use
"gc convoy check" to auto-close convoys where all issues are resolved.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			code := 0
			if jsonOut {
				code = cmdConvoyCloseJSON(args, true, stdout, stderr)
			} else {
				code = cmdConvoyClose(args, stdout, stderr)
			}
			if code != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSONL result")
	return cmd
}

// cmdConvoyClose is the CLI entry point for closing a convoy.
func cmdConvoyClose(args []string, stdout, stderr io.Writer) int {
	return cmdConvoyCloseJSON(args, false, stdout, stderr)
}

func cmdConvoyCloseJSON(args []string, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		return doConvoyCloseJSON(nil, events.Discard, args, jsonOut, stdout, stderr)
	}
	convoyID := ""
	if len(args) > 0 {
		convoyID = args[0]
	}
	store, code := openConvoyStoreByID(convoyID, stderr, "gc convoy close")
	if store == nil {
		return code
	}
	rec := openCityRecorder(stderr)
	return doConvoyCloseJSON(store, rec, args, jsonOut, stdout, stderr)
}

// doConvoyClose closes a convoy bead.
func doConvoyClose(store beads.Store, rec events.Recorder, args []string, stdout, stderr io.Writer) int {
	return doConvoyCloseJSON(store, rec, args, false, stdout, stderr)
}

func doConvoyCloseJSON(store beads.Store, rec events.Recorder, args []string, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "gc convoy close: missing convoy ID") //nolint:errcheck // best-effort stderr
		return 1
	}
	id := args[0]

	convoy, err := store.Get(id)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy close: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if convoy.Type != "convoy" {
		fmt.Fprintf(stderr, "gc convoy close: bead %s is not a convoy\n", id) //nolint:errcheck // best-effort stderr
		return 1
	}

	if err := closeConvoyWithReason(store, id, convoyManualCloseReason); err != nil {
		fmt.Fprintf(stderr, "gc convoy close: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	rec.Record(events.Event{
		Type:    events.ConvoyClosed,
		Actor:   eventActor(),
		Subject: id,
	})

	if jsonOut {
		return writeCLIJSONLineOrExit(stdout, stderr, "gc convoy close", convoyActionResult{SchemaVersion: "1", OK: true, Command: "convoy.close", Action: "close", ConvoyID: id})
	}
	fmt.Fprintf(stdout, "Closed convoy %s\n", id) //nolint:errcheck // best-effort stdout
	return 0
}

func newConvoyCheckCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Auto-close convoys where all issues are closed",
		Long: `Scan open convoys and auto-close any where all child issues are resolved.

Evaluates each open convoy's children. If all children have status
"closed", the convoy is automatically closed and an event is recorded.

A drain's unit convoy is closed once its drain control has closed,
whatever the status of the item it tracks, with that item's verdict as
gc.outcome: a drain never closes the items its unit convoys track.

The check skips a suspended rig's store, naming the rig on stderr, and
checks its convoys once the rig resumes. A store it cannot open or list,
or a convoy it cannot read or close, is named on stderr and the check
goes on with the rest, then exits 1. The exception is a city whose
convoys moved to a class binding: if the binding cannot be read, the
check closes nothing and exits 1. A convoy that changed or disappeared
after the check listed it is left for the next run and does not fail
the check.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			code := 0
			if jsonOut {
				code = cmdConvoyCheckJSON(true, stdout, stderr)
			} else {
				code = cmdConvoyCheck(stdout, stderr)
			}
			if code != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSONL result")
	return cmd
}

// cmdConvoyCheck is the CLI entry point for auto-closing completed convoys.
// It routes through the supervisor API to discover convoys + completion
// state, then performs the close mutations via local bd. Falls back to the
// all-local multi-store iterator when the API is unavailable.
func cmdConvoyCheck(stdout, stderr io.Writer) int {
	return cmdConvoyCheckJSON(false, stdout, stderr)
}

func cmdConvoyCheckJSON(jsonOut bool, stdout, stderr io.Writer) int {
	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy check: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return routeConvoyCheck(cityPath, nil, "requires-live-read", jsonOut, stdout, stderr)
}

// routeConvoyCheck always uses the local live store path because the command
// may auto-close convoys. The supervisor API is cache-backed, and cached data
// must not drive state mutations.
func routeConvoyCheck(cityPath string, _ *api.Client, nilReason string, jsonOut bool, stdout, stderr io.Writer) int {
	const cmdName = "convoy check"
	reason := nilReason
	if reason == "" {
		reason = "requires-live-read"
	}
	logRoute(stderr, cmdName, "fallback", reason)
	return doConvoyCheckFallback(cityPath, jsonOut, stdout, stderr)
}

// doConvoyCheckFallback is the direct-bd path for "gc convoy check".
//
// It federates through convoyStoreViewsWithBinding rather than through
// convoyStoreViewsForRead, because this command CLOSES convoys. A refusal hands
// back the views unchanged, which leaves the city's retained pre-migration
// copies unsuperseded and walks them as live rows — and their children were
// frozen at cutover, so a convoy the city is still working reads as complete.
// Degrading here would auto-close it and report that as success while the
// binding's open row went untouched, so the check refuses instead: a mutation
// on a view this build could not prove is worse than no mutation.
//
// It walks every store but a suspended rig's (openConvoyCheckStoresAt), and a
// store it could not open makes the check exit non-zero once the stores it did
// open have been checked.
func doConvoyCheckFallback(cityPath string, jsonOut bool, stdout, stderr io.Writer) int {
	stores, unopened, code := openConvoyCheckStoresAt(cityPath, stderr)
	if stores == nil {
		return code
	}
	stores, err := convoyStoreViewsWithBinding(cityPath, stores)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy check: the city's relocated class binding is unreadable, so this refuses rather than auto-close convoys from the retained pre-migration copies it cannot supersede: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	rec := openCityRecorderAt(cityPath, stderr)
	return doConvoyCheckAcrossStoresJSON(stores, unopened, rec, jsonOut, stdout, stderr)
}

// hasLabel reports whether the labels slice contains the target label.
func hasLabel(labels []string, target string) bool { //nolint:unparam // general-purpose helper
	for _, l := range labels {
		if l == target {
			return true
		}
	}
	return false
}

// convoyAutocloseReason is the close_reason metadata value stamped on
// convoys auto-closed because all of their children are closed. The
// 38-character form satisfies bd's validation.on-close=error length
// requirement while remaining a meaningful audit-trail entry.
const convoyAutocloseReason = "convoy autoclose: all children closed"

const convoyManualCloseReason = "convoy close: requested by operator"

const convoyLandCloseReason = "convoy land: completed owned convoy"

type explicitReasonCloser interface {
	CloseWithReason(id, reason string) error
}

// closeConvoyWithReason closes a convoy bead with an auditable reason. The
// behavior lives in the convoy domain package so the sling reap path and this
// CLI projection share one implementation.
func closeConvoyWithReason(store beads.Store, id, reason string) error {
	return convoycore.CloseWithReason(beads.WorkStore{Store: store}, id, reason)
}

// doConvoyCheck auto-closes convoys where all children are closed.
// Convoys with the "owned" label are skipped — their lifecycle is
// managed manually.
func doConvoyCheck(store beads.Store, rec events.Recorder, stdout, stderr io.Writer) int {
	return doConvoyCheckAcrossStores([]convoyStoreView{{store: store}}, rec, stdout, stderr)
}

func doConvoyCheckAcrossStores(stores []convoyStoreView, rec events.Recorder, stdout, stderr io.Writer) int {
	return doConvoyCheckAcrossStoresJSON(stores, 0, rec, false, stdout, stderr)
}

// doConvoyCheckAcrossStoresJSON auto-closes the completed convoys in stores.
// unopened counts the stores the caller could not open. An ordinary store whose
// convoys cannot be listed, or a convoy that cannot be checked, is named on
// stderr and the walk goes on to the next one; the check then exits non-zero,
// writing no JSON result, if any convoy or store went unchecked. A class
// binding whose convoys cannot be listed fails the check before it closes
// anything (collectConvoysForCheck).
//
// A convoy's legacy children are counted in the class binding too, when stores
// federate one: on a split city a graph root poured under a work convoy lives
// there, and the convoy is not complete while that root is open. The reactive
// autoclose counts them the same way (doConvoyAutocloseWith).
func doConvoyCheckAcrossStoresJSON(stores []convoyStoreView, unopened int, rec events.Recorder, jsonOut bool, stdout, stderr io.Writer) int {
	convoys, unlisted, err := collectConvoysForCheck(stores, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy check: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	closed, failed := 0, 0
	for _, item := range convoys {
		ok, err := closeConvoyIfDone(stores, item)
		switch {
		case errors.Is(err, errAutocloseRefused), errors.Is(err, beads.ErrNotFound):
			// The convoy changed or went away after the list; the next check decides it again.
		case err != nil:
			fmt.Fprintf(stderr, "gc convoy check: %v\n", err) //nolint:errcheck // best-effort stderr
			failed++
		case ok:
			rec.Record(events.Event{
				Type:    events.ConvoyClosed,
				Actor:   eventActor(),
				Subject: item.bead.ID,
			})
			if !jsonOut {
				fmt.Fprintf(stdout, "Auto-closed convoy %s %q\n", item.bead.ID, item.bead.Title) //nolint:errcheck // best-effort stdout
			}
			closed++
		}
	}

	if !jsonOut {
		fmt.Fprintf(stdout, "%d convoy(s) auto-closed\n", closed) //nolint:errcheck // best-effort stdout
	}
	if unchecked := unopened + unlisted; failed > 0 || unchecked > 0 {
		fmt.Fprintf(stderr, "gc convoy check: incomplete: %d convoy(s) and %d store(s) could not be checked\n", failed, unchecked) //nolint:errcheck // best-effort stderr
		return 1
	}
	if jsonOut {
		if err := writeCLIJSONLine(stdout, convoyActionResult{SchemaVersion: "1", OK: true, Command: "convoy.check", Action: "check", Closed: intRef(closed)}); err != nil {
			fmt.Fprintf(stderr, "gc convoy check: writing JSON result: %v\n", err) //nolint:errcheck // best-effort stderr
			return 1
		}
	}
	return 0
}

// closeConvoyIfDone closes item when the check finds it done, and reports
// whether this call closed it: a drain unit convoy whose drain control has
// closed (retireDrainUnitOfClosedDrain), and otherwise a convoy whose children
// are all closed (closeCompletedConvoyAcross).
func closeConvoyIfDone(views []convoyStoreView, item convoyWithStore) (bool, error) {
	if retired, err := retireDrainUnitOfClosedDrain(views, item); err != nil || retired {
		return retired, err
	}
	// One frame per convoy store: the children plan reads the convoy's own
	// store and the binding, and plans over no route (scopeStores).
	return closeCompletedConvoyAcross(scopeStores("", nil, item.store), item.store, classBindingStore(views), item.bead)
}

// retireDrainUnitOfClosedDrain retires item when it is a drain unit convoy
// whose drain control has closed (dispatch.DrainUnitConvoyRetirement), and
// reports whether this call closed it. A drain never closes the members its
// unit convoys track, so the children rule would leave such a unit open for
// good, and only the closes a drain makes itself retire its units: a drain
// closed under a canceled or settled workflow root, by a scope abort, a
// dispatcher quarantine, the finalizer's sweep, run cancel or an operator
// leaves them open. This retires them whichever path closed the drain, and
// also the units a closed drain left open before drains retired their units.
//
// The close carries the unit's row verdict as gc.outcome and
// dispatch.DrainUnitRetiredCloseReason, through the same live re-read and fence
// as the children rule's close.
func retireDrainUnitOfClosedDrain(views []convoyStoreView, item convoyWithStore) (bool, error) {
	controlID := dispatch.DrainUnitConvoyControlID(item.bead)
	if controlID == "" || !convoyStillAutocloses(item.bead) {
		return false, nil
	}
	control, found, err := drainUnitControl(views, item, controlID)
	if err != nil || !found {
		return false, err
	}
	outcome, due, err := dispatch.DrainUnitConvoyRetirement(item.bead, control)
	if err != nil || !due {
		return false, err
	}
	closed, err := autocloseCloseIfStill(item.store, item.bead.ID, dispatch.DrainUnitRetiredCloseReason,
		map[string]string{beadmeta.OutcomeMetadataKey: outcome}, convoyStillAutocloses, func() error {
			if err := item.store.SetMetadata(item.bead.ID, beadmeta.OutcomeMetadataKey, outcome); err != nil {
				return fmt.Errorf("stamping drain unit convoy %s outcome: %w", item.bead.ID, err)
			}
			return closeConvoyWithReason(item.store, item.bead.ID, dispatch.DrainUnitRetiredCloseReason)
		})
	if err != nil {
		return false, fmt.Errorf("retiring drain unit convoy %s: %w", item.bead.ID, err)
	}
	return closed, nil
}

// drainUnitControl reads controlID, the drain control of item's unit convoy,
// and reports whether a store holds it. A drain control is graph class: on a
// city that relocated its classes it lives in the class binding, which is read
// first, as every by-id read on a split city reads the binding before the work
// ledger, and otherwise in the store that holds the unit. A control no store
// holds is no proof that its drain closed, so the caller leaves the unit alone.
func drainUnitControl(views []convoyStoreView, item convoyWithStore, controlID string) (beads.Bead, bool, error) {
	for _, store := range []beads.Store{classBindingStore(views), item.store} { // residency:allow — the check's own two handles, binding first: the class binding its views already federate, then the store it listed the unit from; no topology, binding census or namespace is consulted
		if store == nil {
			continue
		}
		control, err := beads.HandlesFor(store).Live.Get(controlID)
		if errors.Is(err, beads.ErrNotFound) {
			continue
		}
		if err != nil {
			return beads.Bead{}, false, fmt.Errorf("reading drain control %s of unit convoy %s: %w", controlID, item.bead.ID, err)
		}
		return control, true, nil
	}
	return beads.Bead{}, false, nil
}

func newConvoyStrandedCmd(stdout, stderr io.Writer) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "stranded",
		Short: "Find convoys with ready work but no workers",
		Long: `Find open issues in convoys that have no assignee.

Lists issues that are ready for work but not claimed by any agent.
Useful for identifying bottlenecks in convoy processing.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			code := 0
			if jsonOut {
				code = cmdConvoyStrandedJSON(true, stdout, stderr)
			} else {
				code = cmdConvoyStranded(stdout, stderr)
			}
			if code != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSONL result")
	return cmd
}

// cmdConvoyStranded is the CLI entry point for finding stranded convoys.
func cmdConvoyStranded(stdout, stderr io.Writer) int {
	return cmdConvoyStrandedJSON(false, stdout, stderr)
}

func cmdConvoyStrandedJSON(jsonOut bool, stdout, stderr io.Writer) int {
	cityPath, err := resolveCity()
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy stranded: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	return doConvoyStrandedFallback(cityPath, jsonOut, stdout, stderr)
}

// doConvoyStrandedFallback is the direct-bd path for "gc convoy stranded".
//
// This is a pure read, so it takes the tolerant helper its list sibling takes.
// It needs the helper at all because an unfederated stranded query is wrong in
// both directions at once on a migrated city: a retained copy still carries the
// assignees and open children it had at cutover and reports work that is not
// stranded, while a convoy living in the binding is never walked and genuinely
// stranded work stays invisible.
func doConvoyStrandedFallback(cityPath string, jsonOut bool, stdout, stderr io.Writer) int {
	stores, code := openAllConvoyStoresAt(cityPath, stderr, "gc convoy stranded")
	if stores == nil {
		return code
	}
	stores = convoyStoreViewsForRead(cityPath, stores, stderr, "gc convoy stranded")
	return doConvoyStrandedAcrossStoresJSON(stores, jsonOut, stdout, stderr)
}

// doConvoyStranded finds open convoys with open children that have no assignee.
func doConvoyStranded(store beads.Store, stdout, stderr io.Writer) int {
	return doConvoyStrandedAcrossStores([]convoyStoreView{{store: store}}, stdout, stderr)
}

func doConvoyStrandedAcrossStores(stores []convoyStoreView, stdout, stderr io.Writer) int {
	return doConvoyStrandedAcrossStoresJSON(stores, false, stdout, stderr)
}

func doConvoyStrandedAcrossStoresJSON(stores []convoyStoreView, jsonOut bool, stdout, stderr io.Writer) int {
	convoys, err := collectOpenConvoys(stores)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy stranded: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	type strandedItem struct {
		convoyID string
		issue    beads.Bead
	}
	var items []strandedItem

	for _, item := range convoys {
		children, err := listConvoyChildren(item.store, item.bead.ID, false)
		if err != nil {
			fmt.Fprintf(stderr, "gc convoy stranded: children of %s: %v\n", item.bead.ID, err) //nolint:errcheck // best-effort stderr
			return 1
		}
		for _, ch := range children {
			if convoycore.IsUnresolvedTrackedItem(ch) {
				continue
			}
			if !convoycore.IsTerminalStatus(ch.Status) && ch.Assignee == "" {
				items = append(items, strandedItem{convoyID: item.bead.ID, issue: ch})
			}
		}
	}

	if len(items) == 0 {
		if jsonOut {
			return writeCLIJSONLineOrExit(stdout, stderr, "gc convoy stranded", convoyActionResult{SchemaVersion: "1", OK: true, Command: "convoy.stranded", Action: "stranded", Stranded: intRef(0)})
		}
		fmt.Fprintln(stdout, "No stranded work") //nolint:errcheck // best-effort stdout
		return 0
	}
	if jsonOut {
		return writeCLIJSONLineOrExit(stdout, stderr, "gc convoy stranded", convoyActionResult{SchemaVersion: "1", OK: true, Command: "convoy.stranded", Action: "stranded", Stranded: intRef(len(items))})
	}

	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "CONVOY\tISSUE\tTITLE") //nolint:errcheck // best-effort stdout
	for _, item := range items {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", item.convoyID, item.issue.ID, item.issue.Title) //nolint:errcheck // best-effort stdout
	}
	tw.Flush() //nolint:errcheck // best-effort stdout
	return 0
}

// --- gc convoy land ---

func newConvoyLandCmd(stdout, stderr io.Writer) *cobra.Command {
	var force, dryRun, jsonOut bool
	cmd := &cobra.Command{
		Use:   "land <convoy-id>",
		Short: "Land an owned convoy (terminate + cleanup)",
		Long: `Land an owned convoy, verifying all children are closed.

Landing is the natural lifecycle termination for owned convoys created
via "gc sling --owned". It verifies all children are closed (or uses
--force), closes the convoy bead, and records a ConvoyClosed event.`,
		Example: `  gc convoy land gc-42
  gc convoy land gc-42 --force
  gc convoy land gc-42 --dry-run`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			opts := landOpts{
				Force:  force,
				DryRun: dryRun,
			}
			code := 0
			if jsonOut {
				code = cmdConvoyLandJSON(args, opts, true, stdout, stderr)
			} else {
				code = cmdConvoyLand(args, opts, stdout, stderr)
			}
			if code != 0 {
				return errExit
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "land even with open children")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "preview what would happen")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit JSONL result")
	return cmd
}

// landOpts controls the behavior of the land command.
type landOpts struct {
	Force  bool
	DryRun bool
}

// cmdConvoyLand is the CLI entry point for landing a convoy.
func cmdConvoyLand(args []string, opts landOpts, stdout, stderr io.Writer) int {
	return cmdConvoyLandJSON(args, opts, false, stdout, stderr)
}

func cmdConvoyLandJSON(args []string, opts landOpts, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		return doConvoyLandJSON(nil, events.Discard, args, opts, jsonOut, stdout, stderr)
	}
	convoyID := ""
	if len(args) > 0 {
		convoyID = args[0]
	}
	store, code := openConvoyStoreByID(convoyID, stderr, "gc convoy land")
	if store == nil {
		return code
	}
	rec := openCityRecorder(stderr)
	return doConvoyLandJSON(store, rec, args, opts, jsonOut, stdout, stderr)
}

// doConvoyLand verifies an owned convoy's children are closed, optionally
// cleans up worktrees, closes the convoy bead, and records an event.
func doConvoyLand(store beads.Store, rec events.Recorder, args []string, opts landOpts, stdout, stderr io.Writer) int {
	return doConvoyLandJSON(store, rec, args, opts, false, stdout, stderr)
}

func doConvoyLandJSON(store beads.Store, rec events.Recorder, args []string, opts landOpts, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "gc convoy land: missing convoy ID") //nolint:errcheck // best-effort stderr
		return 1
	}
	convoyID := args[0]

	convoy, err := store.Get(convoyID)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy land: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}
	if convoy.Type != "convoy" {
		fmt.Fprintf(stderr, "gc convoy land: bead %s is not a convoy\n", convoyID) //nolint:errcheck // best-effort stderr
		return 1
	}
	if !hasLabel(convoy.Labels, "owned") {
		fmt.Fprintf(stderr, "gc convoy land: convoy %s is not owned (missing 'owned' label)\n", convoyID) //nolint:errcheck // best-effort stderr
		return 1
	}

	// Already closed → idempotent success.
	if convoycore.IsTerminalStatus(convoy.Status) {
		if jsonOut {
			return writeCLIJSONLineOrExit(stdout, stderr, "gc convoy land", convoyActionResult{SchemaVersion: "1", OK: true, Command: "convoy.land", Action: "land", ConvoyID: convoyID, Title: convoy.Title, AlreadyClosed: true, DryRun: opts.DryRun, Forced: opts.Force})
		}
		fmt.Fprintf(stdout, "Convoy %s already closed\n", convoyID) //nolint:errcheck // best-effort stdout
		return 0
	}

	// Check children.
	children, err := listConvoyChildren(store, convoyID, true)
	if err != nil {
		fmt.Fprintf(stderr, "gc convoy land: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	var openChildren []beads.Bead
	for _, ch := range children {
		if !convoycore.IsTerminalStatus(ch.Status) {
			openChildren = append(openChildren, ch)
		}
	}

	if len(openChildren) > 0 && !opts.Force {
		fmt.Fprintf(stderr, "gc convoy land: %d open child(ren):\n", len(openChildren)) //nolint:errcheck // best-effort stderr
		for _, ch := range openChildren {
			fmt.Fprintf(stderr, "  %s %s (%s)\n", ch.ID, ch.Title, ch.Status) //nolint:errcheck // best-effort stderr
		}
		fmt.Fprintln(stderr, "Use --force to land anyway") //nolint:errcheck // best-effort stderr
		return 1
	}

	// Dry-run: preview what would happen.
	if opts.DryRun {
		if jsonOut {
			return writeCLIJSONLineOrExit(stdout, stderr, "gc convoy land", convoyActionResult{SchemaVersion: "1", OK: true, Command: "convoy.land", Action: "land", ConvoyID: convoyID, Title: convoy.Title, TotalChildren: intRef(len(children)), OpenChildren: intRef(len(openChildren)), DryRun: true, Forced: opts.Force})
		}
		fmt.Fprintf(stdout, "Would land convoy %s %q\n", convoyID, convoy.Title)                 //nolint:errcheck // best-effort stdout
		fmt.Fprintf(stdout, "  Children: %d total, %d open\n", len(children), len(openChildren)) //nolint:errcheck // best-effort stdout
		return 0
	}

	// Close the convoy.
	if err := closeConvoyWithReason(store, convoyID, convoyLandCloseReason); err != nil {
		fmt.Fprintf(stderr, "gc convoy land: closing convoy: %v\n", err) //nolint:errcheck // best-effort stderr
		return 1
	}

	rec.Record(events.Event{
		Type:    events.ConvoyClosed,
		Actor:   eventActor(),
		Subject: convoyID,
	})

	// Notification.
	fields := getConvoyFields(convoy)
	switch {
	case jsonOut:
		return writeCLIJSONLineOrExit(stdout, stderr, "gc convoy land", convoyActionResult{SchemaVersion: "1", OK: true, Command: "convoy.land", Action: "land", ConvoyID: convoyID, Title: convoy.Title, TotalChildren: intRef(len(children)), OpenChildren: intRef(len(openChildren)), Forced: opts.Force, Notify: fields.Notify})
	case fields.Notify != "":
		fmt.Fprintf(stdout, "Landed convoy %s %q (notify: %s)\n", convoyID, convoy.Title, fields.Notify) //nolint:errcheck // best-effort stdout
	default:
		fmt.Fprintf(stdout, "Landed convoy %s %q\n", convoyID, convoy.Title) //nolint:errcheck // best-effort stdout
	}
	return 0
}

// --- gc convoy autoclose (hidden — called by bd on_close hook) ---

func newConvoyAutocloseCmd(stdout, stderr io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:    "autoclose <bead-id>",
		Short:  "Auto-close completed convoys for a closed bead",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			doConvoyAutoclose(args[0], stdout, stderr)
			return nil // always succeed — best-effort infrastructure
		},
	}
}

// doConvoyAutoclose is the CLI entry point for convoy autoclose.
// It resolves the store that owns the closed bead and delegates to the
// testable core.
func doConvoyAutoclose(beadID string, stdout, stderr io.Writer) {
	cwd, err := os.Getwd()
	if err != nil {
		return
	}
	storeRoot := convoyAutocloseStoreRoot(cwd)
	cityPath := autocloseCityPathForStoreRoot(storeRoot)
	rec := openCityRecorderAt(cityPath, stderr)

	// The bd on_close hook is spawned from the supervisor and inherits its
	// cwd/env, so storeRoot resolves to the supervisor's (city) store even
	// when the closed bead lives in a rig store. Resolve the store that
	// actually owns the bead — prefix-aware, across the city and every rig —
	// so rig-store closes autoclose their convoys instead of silently
	// no-op'ing (#3411).
	//
	// The hook's frame is the one store bd ran it for (scopeStores over no
	// route and no city path: no worker-site descriptor is read): that store
	// is its work store, so its Convoy(Parent) plan reads no work home, and
	// it passes no cross-store homes (convoyAutocloseHomes{}): bd runs
	// it for the stores bd serves, which on a split city are the work ledgers,
	// and resolving a parent's or a binding child's store here would open a
	// second handle on the binding per close. The controller's reactive
	// autoclose and its sweep (beadCloseAutoclose) cover binding rows and the
	// cross-store convoy children on a split city.
	if store, _, ok := autocloseOwningStore(beadID, cityPath); ok {
		doConvoyAutocloseWith(store, scopeStores("", nil, store), convoyAutocloseHomes{}, rec, beadID, stdout, stderr)
		return
	}

	// Fallback: a standalone store reachable only via cwd/BEADS_DIR/
	// GC_STORE_ROOT (e.g. an external rig checkout with no city.toml), or a
	// city whose config could not be loaded. Preserve the original
	// single-store resolution.
	store, err := openStoreAtForCity(storeRoot, cityPath)
	if err != nil {
		return
	}
	doConvoyAutocloseWith(store, scopeStores("", nil, store), convoyAutocloseHomes{}, rec, beadID, stdout, stderr)
}

// autocloseOwningStore resolves the store that owns beadID, and the store
// directory it was found in, by probing each prefix-aware convoy store
// candidate (city + rigs) rooted at cityPath. It returns ok=false when the
// city config cannot be loaded or no candidate store holds the bead, so the
// caller can fall back to cwd-rooted resolution. The store directory lets
// molecule autoclose derive the matching store-ref label.
//
// A resolution that FAILED is still ok=false — the hooks cannot be made fatal
// without wedging every close on a city with a sick store — but it is announced
// first. See warnAutocloseResolutionFault.
func autocloseOwningStore(beadID, cityPath string) (beads.Store, string, bool) {
	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		return nil, "", false
	}
	store, dir, err := resolveOwningStoreDir(beadID, cfg, cityPath, func(storeDir string) (beads.Store, error) {
		return openStoreAtForCity(storeDir, cityPath)
	})
	if err != nil {
		if !errors.Is(err, beads.ErrNotFound) {
			warnAutocloseResolutionFault(beadID, err)
		}
		return nil, "", false
	}
	return store, dir, true
}

// autocloseFaultOnce bounds warnAutocloseResolutionFault to one line per
// process.
var autocloseFaultOnce sync.Once

// warnAutocloseResolutionFault announces a by-id resolution that failed rather
// than missed, once per process.
//
// The autoclose hooks are best-effort by design: bd's on_close must not fail
// because a molecule root could not be found, so every error here is swallowed
// and the caller falls back to the cwd-rooted store. That is right for absence
// and wrong for a fault. A binding that cannot be read, or an id the scan
// refuses as ambiguous, makes the fallback close a root in a ledger that may
// not hold it — the silent wrong-store write this lane exists to end — and it
// cannot be made fatal without wedging closes on a city whose binding is sick.
// So it is made LOUD instead.
//
// Once per process, because bd closes beads in bursts: a persistent fault would
// otherwise print the same line on every close of a drain and bury the hook log
// it is trying to be seen in.
func warnAutocloseResolutionFault(beadID string, err error) {
	autocloseFaultOnce.Do(func() {
		fmt.Fprintf(cliStorageStderr, "gc autoclose: resolving the store that owns %s failed (%v); falling back to the cwd-rooted store, which may not hold it. Further occurrences this process are not repeated.\n", beadID, err) //nolint:errcheck // best-effort stderr
	})
}

func convoyAutocloseStoreRoot(cwd string) string {
	if root := strings.TrimSpace(os.Getenv("GC_STORE_ROOT")); root != "" {
		if !filepath.IsAbs(root) {
			root = filepath.Join(cwd, root)
		}
		return filepath.Clean(root)
	}
	if beadsDir := strings.TrimSpace(os.Getenv("BEADS_DIR")); beadsDir != "" {
		if !filepath.IsAbs(beadsDir) {
			beadsDir = filepath.Join(cwd, beadsDir)
		}
		// Clean beadsDir BEFORE taking Dir: filepath.Dir on a trailing-slash
		// path (e.g. "/root/.beads/") does not strip the final element the
		// way a shell's dirname would, so an uncleaned beadsDir yields
		// beadsDir itself instead of its parent. filepath.Join above already
		// cleans the relative-path case; Clean here also covers an
		// already-absolute BEADS_DIR passed in with a trailing slash.
		return filepath.Dir(filepath.Clean(beadsDir))
	}
	return cwd
}

// autocloseCityPathForStoreRoot resolves the runtime city for bd hook cleanup.
// Precedence: a city.toml-backed discovery result from the store root wins
// outright; otherwise a validated explicit GC_CITY from the supervising
// process is preferred over a legacy `.gc/`-only discovery result (an external
// rig checkout with runtime state but no city.toml); the legacy runtime root
// is used when no explicit city is set; cityForStoreDir is the final fallback
// when discovery fails entirely.
func autocloseCityPathForStoreRoot(storeRoot string) string {
	if cityPath, err := findCity(storeRoot); err == nil {
		if _, statErr := os.Stat(filepath.Join(cityPath, "city.toml")); statErr == nil {
			return cityPath
		}
		if explicitCity, ok := resolveExplicitCityPathEnv(); ok {
			return explicitCity
		}
		return cityPath
	}
	return cityForStoreDir(storeRoot)
}

// convoyAutocloseHomes tells doConvoyAutocloseWith where a split city keeps
// what the closed bead's own store does not hold. The zero value is a store
// that holds everything: the bd on_close hook path and a single-store city.
type convoyAutocloseHomes struct {
	// children is the class binding whose legacy children of a work convoy
	// are counted too, or nil when the city relocates no class.
	children beads.Store
}

// doConvoyAutocloseWith checks whether the closed bead's legacy parent or
// tracks dependents are convoys with all children closed, and if so closes
// them. All errors are swallowed — this is best-effort infrastructure called
// from a bd hook script — but reported in the returned run, so the controller
// can retry a run a read failure or a refused close left undecided.
//
// A convoy is work class, so on a split city it stays on the work ledger while
// a graph row parented under it (a graph root poured with a parent) lives in
// the class binding. The parent is read from the closed bead's own store first
// and then from its work home (storeref.ConvoyParent over stores: the rig its
// id's prefix names, else the city; none for a work store's row or a
// reserved id), and the convoy is decided and
// closed where it lives. The own store leads as every by-id read on a split
// city reads the binding before the work ledger: a relic (a row migrated into
// the binding under its work-ledger id) keeps the parent it migrated with, and
// so does a row minted beside it since (a retry copies its predecessor's
// parent), so a frozen pre-migration copy or a reused id on the work ledger
// must not answer for that parent. The convoy's legacy children are counted in
// the binding too (homes.children), so a child still open there keeps a
// work-ledger convoy open, whichever child closed last.
func doConvoyAutocloseWith(store beads.Store, stores storeref.Stores, homes convoyAutocloseHomes, rec events.Recorder, beadID string, stdout, _ io.Writer) autocloseRun {
	var run autocloseRun
	bead, err := store.Get(beadID)
	if err != nil {
		run.note(err)
		return run
	}

	seen := make(map[string]bool)
	if bead.ParentID != "" {
		// The epoch's Convoy(Parent) plan: the row's own store, then the
		// parent id's work home. The owner's store is taken raw, because the
		// convoy's child-store choice (convoyChildStore) compares it with
		// the row's store. Only a not-found moves the lookup on.
		var parent beads.Bead
		var parentStore beads.Store
		plan, err := stores.Plan(storeref.Convoy{Kind: storeref.ConvoyParent, ID: bead.ParentID, Near: store, NearRef: autocloseNearRef})
		if err == nil {
			var owner storeref.Owner
			owner, err = storeref.ResolveOwnerRow(plan, bead.ParentID)
			parent, parentStore = owner.Bead, owner.Store
		}
		run.note(err)
		if err == nil {
			seen[parent.ID] = true
			autocloseConvoyIfCompleteAcross(stores, parentStore, convoyChildStore(parentStore, store, homes), rec, parent, stdout, &run)
		}
	}

	// store is the closed bead's store, which the autoclose callers hand over
	// as the graph store: convoys are work class, so this read can miss them
	// (typed-store design misroute #3; T9(d)).
	trackingConvoys, err := convoycore.TrackingConvoysForItem(beads.WorkStore{Store: store}, beadID)
	if err != nil {
		run.note(err)
		return run
	}
	for _, convoy := range trackingConvoys {
		if seen[convoy.ID] {
			continue
		}
		seen[convoy.ID] = true
		autocloseConvoyIfCompleteAcross(stores, store, convoyChildStore(store, store, homes), rec, convoy, stdout, &run)
	}
	return run
}

// convoyChildStore is the second store a convoy in convoyStore has legacy
// children in: the closed bead's own store when the convoy lives elsewhere
// (a class row closed under a work convoy), else the class binding. nil when
// that is the convoy's own store.
func convoyChildStore(convoyStore, rowStore beads.Store, homes convoyAutocloseHomes) beads.Store {
	other := homes.children
	if !sameBeadStore(convoyStore, rowStore) {
		other = rowStore
	}
	if other == nil || sameBeadStore(other, convoyStore) {
		return nil
	}
	return other
}

// convoyStillAutocloses is autoclose's premise about the convoy row itself.
func convoyStillAutocloses(convoy beads.Bead) bool {
	return convoy.Type == "convoy" && !convoycore.IsTerminalStatus(convoy.Status) && !hasLabel(convoy.Labels, "owned")
}

// closeCompletedConvoyAcross closes convoy, which lives in store, when it still
// autocloses and every member is terminal, for the reactive autoclose and gc
// convoy check alike. Its legacy children may also sit in childStore (nil, or
// store itself: none elsewhere); a child in either store that is not terminal
// keeps the convoy open. The children are the epoch's Convoy(Children) plan,
// walked lazily: childStore is read only once every child in store is
// terminal, so on the common path (an open sibling) it costs nothing. The row
// it decided from may be stale (a cached row; a convoy labeled owned or closed
// by an operator since), so the close goes through the autoclose fence, which
// re-reads the convoy live first. It reports whether this call closed it; a
// fenced close that lost its CAS returns errAutocloseRefused.
func closeCompletedConvoyAcross(stores storeref.Stores, store, childStore beads.Store, convoy beads.Bead) (bool, error) {
	if !convoyStillAutocloses(convoy) {
		return false, nil
	}
	plan, err := stores.Plan(storeref.Convoy{Kind: storeref.ConvoyChildren, Near: store, NearRef: convoyStoreRef, Elsewhere: childStore})
	if err != nil {
		return false, fmt.Errorf("children of %s: %w", convoy.ID, err)
	}
	var children []beads.Bead
	var readErr error
	open := false
	_, err = storeref.TypedWalk(plan, func(leg storeref.TypedLeg) (bool, error) {
		var got []beads.Bead
		var err error
		if leg.Role == storeref.RoleNear {
			got, err = convoycore.MembersOn(leg.Reader, convoy.ID, true)
		} else {
			// The second leg: children that live in the convoy's own store
			// were counted above. It states its tier, as every leg of a
			// federation does (beads.FederatedReadTier): the class binding is
			// the raw engine, with no policy layer to widen a TierIssues list,
			// and an open ephemeral child it left out would close the convoy.
			got, err = leg.Reader.List(beads.ListQuery{
				ParentID:      convoy.ID,
				IncludeClosed: true,
				Sort:          beads.SortCreatedAsc,
				TierMode:      beads.FederatedReadTier,
			})
		}
		if err != nil {
			// Kept on this side of the walk, so the error reads as it always
			// has (gc convoy check prints it).
			readErr = err
			return true, nil
		}
		for _, ch := range got {
			if !convoycore.IsTerminalStatus(ch.Status) {
				open = true
				return true, nil
			}
		}
		children = append(children, got...)
		return false, nil
	})
	switch {
	case err != nil:
		return false, fmt.Errorf("children of %s: %w", convoy.ID, err)
	case readErr != nil:
		return false, fmt.Errorf("children of %s: %w", convoy.ID, readErr)
	case open || len(children) == 0:
		return false, nil
	}
	closed, err := autocloseCloseIfStill(store, convoy.ID, convoyAutocloseReason, nil, convoyStillAutocloses, func() error {
		return closeConvoyWithReason(store, convoy.ID, convoyAutocloseReason)
	})
	if err != nil {
		return false, fmt.Errorf("closing %s: %w", convoy.ID, err)
	}
	return closed, nil
}

// convoyStoreRef names a convoy's own store in its children plan.
const convoyStoreRef = storeref.StoreRef("the convoy's store")

// autocloseConvoyIfCompleteAcross closes convoy when it is complete, counting
// its legacy children in childStore too (closeCompletedConvoyAcross; nil: in
// store only), and announces the close.
func autocloseConvoyIfCompleteAcross(stores storeref.Stores, store, childStore beads.Store, rec events.Recorder, convoy beads.Bead, stdout io.Writer, run *autocloseRun) {
	closed, err := closeCompletedConvoyAcross(stores, store, childStore, convoy)
	run.note(err)
	if err != nil || !closed {
		return
	}

	rec.Record(events.Event{
		Type:    events.ConvoyClosed,
		Actor:   eventActor(),
		Subject: convoy.ID,
	})

	fmt.Fprintf(stdout, "Auto-closed convoy %s %q\n", convoy.ID, convoy.Title) //nolint:errcheck // best-effort stdout
}

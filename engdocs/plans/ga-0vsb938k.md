# Explicit-city startup store isolation

Root: `ga-0vsb938k` · Priority: P1 · Planned: 2026-12-31
Planning base: `fcd6c055e8f` · Scope: requirements and work breakdown

Starting a disposable city while the working directory belongs to another
city must never open that other city's stores. The reported startup reached
both the main/HQ Dolt store and the SQLite graph store, despite a private
environment and an explicit city argument. Main-store version refusal did
not protect the graph store. The incident inspection found no foreign writes
or deletes; that finding does not establish that every possible write was
excluded.

## Acceptance

1. The explicit positional city X selects every startup store scope,
   including main/HQ, graph bindings and native-to-bd fallback, independently
   of cwd or an inherited GC_CITY selector naming city Y. Explicit --city
   controls are covered too; the flag workaround does not narrow the fix.
2. An attempted second-city scope is refused before its store is opened or
   migrated. The error identifies X and Y. Read-only foreign access also
   violates the boundary.
3. Regression evidence uses two disposable cities and private HOME/GC_HOME.
   It covers cwd in X, cwd in Y, outside every city, and inherited selectors
   naming disposable Y. Verify target access, no foreign access, unchanged
   foreign data/schema and bd-wrapper target, and the refusal diagnostic.
   No initialization may repoint Y's `.gc/scripts/gc-beads-bd.sh` into X's
   private home. Open-file snapshots and unchanged data alone are each
   insufficient: subprocess access and wrapper side effects are observed too.
4. The actual opener and owning boundary are established by the architect
   before implementation. Existing investigation leads remain hypotheses.
5. Named tests run through Bazel, including the applicable process tier.
   Implementation updates owning AGENTS guidance and passes required checks.
   Complexity has zero growth against the pinned gate base under the city
   pack's `complexity-zero-growth.md.tmpl` rule: a green base requires a green
   merge check; a red base requires no worse measured rows and no new or
   regressed diff rows, or deleted rows for functions that still live.
   The feature never edits `engdocs/complexity-baseline.json`.

## Work packages

| Bead | Scope | Intake | Target | Prerequisite |
|---|---|---|---|---|
| `ga-0vjdt0ti` | Reproduce safely, identify every opener, and establish the architect's boundary/refusal contract | `needs-architecture` | gascity/architect | None |
| `ga-2ib11j4g` | Test and implement explicit-city authority and early foreign-city refusal across both stores | `needs-tests` | gascity/validator, then builder on the same bead | `ga-0vjdt0ti` |
| `ga-3p69tz3b` | Add process-level two-city regression coverage and retain exact-tree evidence | `needs-tests` | gascity/validator, then builder on the same bead | `ga-2ib11j4g` |

Each bead carries measurable acceptance criteria, the implementation scope
where applicable, the `source:actual-pm` and `plan:ga-0vsb938k` labels, and a
`discovered-from` edge to the root. Blocking edges stay in the gascity store.
The validator hands each test-first bead itself to the builder.

```text
ga-0vjdt0ti  diagnosis and boundary contract
     |
     v
ga-2ib11j4g  focused regressions and boundary repair
     |
     v
ga-3p69tz3b  process-level acceptance coverage
```

The diagnosis has no production-code scope. The fix and process coverage can
land as independent, ordered PRs; no ADR or three-child code rollup is requested.
The regression suite must demonstrate the defect against the pre-fix planning
base even if the prerequisite fix is already available when testing begins.
Before consuming a prerequisite, verify its actual outcome and usable design
or exact commit; a closed blocked/abandoned bead is not completion evidence.

## Risks and handoff

- The opening call chain is unknown. Leads in the root's architect notes
  include eager resolution and CLI storage routing; this plan selects none.
- Configured storage bindings need an architect-defined ownership contract
  so a valid target-city binding is not confused with ambient foreign scope.
- A main-store refusal can fall through to bd; graph-only file checks miss
  that access. Both layers and subprocess paths belong in the proof.
- Tests operate only on disposable cities and clean up only their own
  processes. Deliberate negative coverage of positional resolution uses two
  fully disposable cities and synthetic selectors, never production.
- Architect correction `gcg-61447169` supersedes the older cwd-only recipe:
  inherited GC_CITY selectors can still choose a foreign city and repoint its
  bd wrapper. Routine private-home commands clear the environment with
  `env -i`, allowlist PATH plus private HOME/GC_HOME, and always name the
  disposable city with `--city`. Start with
  `gc start --foreground --city <disposable-city>`, and use --city for every
  other gc invocation with that private home too. Keep executable/cwd outside
  every city and retain open-file, mapped-file and foreign-log-scope checks.
- Keep that operating workaround until the fix is confirmed landed and
  deployed. The mayor owns retiring the stored workaround memories afterwards.
  The original positional-authority bug remains a required product fix.

The root contains the incident artifact paths and the architect/mayor's
read-only inspection findings. Tracker import was a skip-safe no-op because
the documented importer is absent. Routing receipts must distinguish admission,
route, claimability and an independently observed target claim.

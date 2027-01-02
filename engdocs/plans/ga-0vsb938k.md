# Explicit-city startup store isolation

Root: `ga-0vsb938k` · Priority: P1 · Planned: 2026-12-31
Planning base: `fcd6c055e8f` · Scope: requirements and work breakdown

Starting a disposable city while the working directory or ambient environment
names another city must never open that other city's stores. The original
incident reached both main/HQ and graph stores; its database inspection found
no foreign row writes or deletes. The architect's later disposable-city
reproduction confirmed foreign store access, Dolt startup and file writes,
including bd-wrapper replacement. Design is delivered on `ga-0vjdt0ti`;
implementation and independent process proof remain pending.

## Completed architecture handoff

The architect closed `ga-0vjdt0ti` with a no-op outcome after recording the
reproduction, verified call chains, D1-D4, corrections and rule. That closes
the design prerequisite and makes `ga-2ib11j4g` eligible for test authoring.
It does not establish a product fix or execution of the remaining cases.

- Warm-up doctor construction reselected the ambient city through the
  session-provider helper, loaded its config, rewrote assets, and reached
  graph storage and HQ native-to-bd fallback. Controller mail construction
  also reselected ambient config; the supervisor variant is source-derived.
- D1 binds a standalone process before config/assets are loaded, treating
  the four GC_CITY/runtime-directory variables as a group and restoring them
  on return. A foreign runtime directory must not become trusted merely
  because GC_CITY was rewritten.
- D2 refuses disagreeing positional, --city and --rig references. D3 guards
  builtin assets, scoped store opens and the storage boot gate before foreign
  access, and logs refusal so a swallowed config error cannot hide it.
- D4 passes the city explicitly into session/mail provider choices, including
  the multi-city supervisor. A supervisor is not globally bound to one city.
  Store ownership follows the declaring city's config, not path containment;
  legitimate configured cross-directory bindings and path aliases remain.

Use the full design and its following CORRECTION on the bead. Constructor
counts in the initial design were corrected, and logging is part of D3.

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

The completed diagnosis has no production-code scope. The fix and process
coverage can land as independent, ordered PRs; no three-child code rollup is requested.
The regression suite must demonstrate the defect against the pre-fix planning
base even if the prerequisite fix is already available when testing begins.
Before consuming a prerequisite, verify its actual outcome and usable design
or exact commit; a closed blocked/abandoned bead is not completion evidence.

## Risks and handoff

- The two verified ambient readers and the binding/refusal boundary are now
  specified by the architect. Follow the full D1-D4 contract rather than the
  initial investigation hypotheses.
- Supervisor-mode start, reload, later reconciliation cycles, restart and
  the full inherited session environment with the positional form remain
  unexercised. Keep these checks in the existing fix/process scopes. D4's
  supervisor mail selection requires coverage even though it was diagnosed
  from source. Do not count intentionally managed supervisor cities as
  accidental foreign opens.
- A short run can miss the old storage gate, reached after 80-100 seconds in
  the architect's sandbox. Retain phase/readiness evidence and an adequate
  recorded window. Stop foreign disposable Y for write assertions so its own
  background activity cannot contaminate the result.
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

## Separate nonblocking follow-up

Legitimate selected-city commands from another GC_HOME/build can replace
that city's shared bd shim with a caller-home cache path. This is already
tracked by `ga-6jjpix4f` for issue #10188; the new disposable reproduction is
appended there. `ga-8vri8xpc` is one architecture action to define the bounded
shim ownership/refresh contract and verification before any separate repair.
It does not duplicate the bug record or block/expand `ga-2ib11j4g`.

The root contains the incident artifact paths and the architect/mayor's
read-only inspection findings. Tracker import was a skip-safe no-op because
the documented importer is absent. Routing receipts must distinguish admission,
route, claimability and an independently observed target claim.

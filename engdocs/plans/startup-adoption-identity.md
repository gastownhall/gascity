# Preserve runtime identity after an unanswered startup probe

- Goal: `ga-8h4v330g` · [Issue #10484](https://github.com/gastownhall/gascity/issues/10484)
- Architecture: the decision recorded on `ga-8h4v330g`, returned 2027-01-01.
- Architecture reading base: `a205f986424a576c7dfb76c29155f13d847d32a2`.

This plan packages the architect's decision into three test-first scopes. The
finding and design are source-read only: no reproduction or runtime result is
claimed. Implementation begins with the failing regression below, after the
prerequisite fix actually lands. This document and its PR are planning artifacts;
the bug remains open until the code and its evidence land.

## User outcome

A session surviving controller startup must keep the identity already carried by
its live runtime. If startup observation cannot answer, report the name and cause
and retry it. After observation recovers, the session record and runtime agree,
so a token-fenced drain can address that same instance without a controller restart.

The identified legacy path currently skips an unanswered startup probe and can
later create a record with a fresh token. The runtime still carries its existing
token. Unconfigured runtimes skipped at boot have no later adoption pass. These
are source-derived findings, not a measured incident for this trigger.

Related public issues have different triggers: #5527 concerns forced-shutdown
survivors/stale records; #7475 concerns wake precommit followed by warm reuse.
Neither is claimed resolved by this plan.

## Required behavior

- A running runtime with no open record is recorded with its own non-empty
  `GC_INSTANCE_TOKEN`, or reported by name/cause and retried.
- An unanswered create probe or failed recovery-path token read writes no new
  record and does not mint an identity for a runtime that may be running.
- Configured and unconfigured sessions recover without restarting the controller;
  after recovery, the row token matches the runtime and the drain fence accepts it.
- Existing `GC_SESSION_ID` and non-empty runtime tokens are never overwritten.
- Known-absent, dead/corpse and pool-entry behavior stays as specified by the architect.
- An empty unresolved set adds zero provider or store calls. Create and named
  reopen replace today's probe with one error-aware probe, without a second one.
- Persistent unknown is visible on change and slow repeat, not logged every tick.
  Logs contain names and causes, never token values.
- Unresolved names live only in controller memory, rebuilt at boot. Add no status
  file, provider/session API, config key, dependency or destructive action.

## Architecture boundaries

The architect selected these three paths:

1. **Legacy create:** use the one error-aware probe and shared identity capture.
   A running row takes the runtime's token; only a clean empty read permits mint
   and stamp. An unanswered probe or failed token read defers this create pass.
2. **Legacy named reopen:** do not defer reopen because closed-row reaping runs
   first. Read a token unless known not running and put a readable token into
   the reopen write. Preserve the specified old-token behavior on read error or
   empty token while unanswered. Keep any foreign `GC_SESSION_ID`.
3. **Boot-unresolved retry:** report unresolved names and make `passed` false
   while any remain. Remember only those names and retry them in a non-session
   phase after reap phases and before `demand_desired_state_and_sync`, including
   v2 maintenance. Recheck under the existing identifier lock. Do not rescan the
   whole live runtime population mid-life.

Production scope is `cmd/gc/adoption_barrier.go`, `session_beads.go`,
`city_runtime.go` and `cmd_start.go`, plus tests and generated build manifests.
Providers, `internal/runtime`, the v2 allocator, reapers and CLI materialize are
outside scope. Keep `runAdoptionBarrier`'s existing signature. No new lifecycle,
provider or store interface is needed. Respect the existing typed-store and
worker boundaries; wider changes return to architect and PM.

Boot's existing behavior on a token read error remains an empty-token row with
its existing diagnostic. A retry-pass token read error instead retains the
unresolved name and creates no row. The shared helper must preserve that distinction.

## Work packages and dependency graph

| Order | Bead | Routing | Scope and decisive evidence |
|---|---|---|---|
| Gate | `ga-1xhbzjxv` | Unassigned, unrouted `parent-record` | Verify actual `ga-0srruwow` main landing; close only with recorded landing evidence. |
| 1 | `ga-8gf5bqxx` | `needs-tests` → validator → same bead to builder | Shared capture and legacy create; reproduce token mismatch and prove the same runtime can be drained after repair. |
| 2 | `ga-7eju9rnv` | `needs-tests` → validator → same bead to builder | Atomic named reopen identity; never defer reopen or overwrite another record's runtime identity. |
| 3 | `ga-bvkc1l03` | `needs-tests` → validator → same bead to builder | Report and retry only boot-unresolved names in legacy/v2; prove recovery, one row under concurrency, and zero calls for an empty set. |

```mermaid
flowchart LR
  P["ga-0srruwow actually on main"] --> L["ga-1xhbzjxv: landing evidence"]
  L --> A["ga-8gf5bqxx: legacy create"]
  L --> B["ga-7eju9rnv: named reopen"]
  L --> C["ga-bvkc1l03: unresolved retry"]
  A --> B --> C
```

The landing gate is a same-store condition, not an implementation task or a fix
bead that closes when built. A closed build, review PASS, open PR or source branch
is insufficient. Record the final reviewed correction's merge/squash commit,
prove its reachability from current `origin/main` and confirm the probe/helper
correction is present. Then close the condition as satisfied and notify PM.
If the prerequisite is abandoned or superseded, return the ordering decision to
architect/PM instead of silently releasing the gate.

Every child has a real `blocks` edge on the landing condition; the latter two
also depend on the previous workstream. Each carries its required
`discovered-from:ga-8h4v330g` origin edge. Beads permits one edge type per pair,
so no redundant parent-child edge is added to the same origin pair. The package
is discoverable by `pm.plan_goal=ga-8h4v330g`.

Serialize the workstreams because they share the capture helper and legacy
reconciliation files. Verify each preceding scope actually landed before the
next starts; mere build closure is not landing. Pin the actual fresh main base
at execution time. The historical architecture reading SHA is not a build pin.

This is outside the named17 B-program list and does not add a B authority edge,
builder slot, budget exemption or review round. Use normal admission and respect
any refusal. All test/build work waits on the landing gate. No dependency is
added to default-off P2, no source is folded into its A8d gate, and no channel
enablement or publication clearance follows from this plan.

## Test and acceptance plan

Each scope is one bead through validator and builder. Do not create a separate
implementation successor for its tests. Author a real assertion RED on the actual
pre-fix base, then GREEN on a committed head. Compile/setup failures, empty
filters and SKIPs do not establish RED. Existing negative controls must pass before
and after the change; preserve exact base/test/fix SHAs and logs.

### Scope 1: create identity

Reproduce a configured live runtime carrying `T-live` with no open row. Its boot
probe errors, then observation recovers and sync runs. Before the repair the row
and runtime disagree; after repair the row carries `T-live` and the token-fenced
drain-ack stop addresses that same fake runtime. Also cover unanswered sync and
failed token reads creating no row, and recovery retaining `T-live`.

Controls include absent/corpse start-pending semantics, clean tokenless mint and
stamp, preserved non-empty token/foreign session ID, unchanged pool entries,
existing adoption tests and boot token-read-error behavior. Assert one replacement
probe and no extra provider observation.

### Scope 2: named reopen

Show a closed named row reopening with the running runtime's token in the same
write and subsequently passing its drain fence. Cover unanswered observation
with another record's `GC_SESSION_ID`, without overwriting it or delaying reopen.
Controls cover known-absent/dead behavior, clean tokenless running runtime,
unreadable token and empty token while unanswered preserving old behavior,
existing identities and pool entries. Assert the single replacement probe.

### Scope 3: unresolved retry

Show a failed boot probe reported as unresolved/not passed, followed by an
unconfigured runtime recovering on a later tick with `T-live` and a working drain
fence. Persistent unknown, unreadable retry token and failed creation retain
the name; failed/partial listing or failed row lookup must not discard it.

An existing open row, complete-listing absence or a known not-alive result removes
a remembered name. An empty set adds zero provider/store calls. Retry racing with
the v2 allocator yields exactly one row under the existing lock. Update named
phase-order/v2-maintenance expectations and CLI unresolved reporting tests.
Original adoption and absent/dead/tokenless/foreign-ID/pool controls remain green.

## Validation and implementation gates

Use authoritative Bazel targets and the actual `BUILD.bazel` test inventory,
including relevant cmd/gc corpora. Filtered evidence uses
`--test_env=GO_TEST_WRAP_TESTV=1 --test_output=all`, with named `--- PASS:` lines
checked. Run `make check`, `make check-hooks` and the matching integration or
acceptance tiers for changed runtime/controller/CLI behavior under `TESTING.md`.
Use `bazel run` for generators and commit `make bazel-sync` output for new tests
or imports. The new regression scenarios remain unexecuted, and planning authors no product fix.
Repository validation of this document is recorded in the planning PR.

Complexity acceptance means zero growth against pinned `GATE_BASE_SHA` (merge
base against target outside a gate). If `make complexity-check` is green at that
base, require it green on the canonical merge. Otherwise retain base and merge
stderr rows with none worse, plus measured
`COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff` output naming its base and
showing no `new:`, `regressed:` or deletion of a still-live function. Exit0 alone
is insufficient. Never change `engdocs/complexity-baseline.json` in these scopes.

## Accepted residuals and limits

- Boot listing/bead-list failure or partial listing may leave names unknown to
  retry; doctor remains the existing way to report unowned runtimes.
- A permanently unanswered provider remains visible and unresolved.
- k8s can read an empty token after an exec failure, so its existing mint-on-empty
  risk remains; shared-namespace same-name ownership risk also remains. These are
  the architect's `ga-57fgl88z` flags, not fixes delivered here.
- Runtime claims of a closed bead, possible extra pool instance before retry,
  and CLI materialize are unchanged/out of scope.
- Unanswered named reopen with unreadable token retains the old token; the
  architect accepted that behavior. The foreign-ID rollback/reopen path needs
  the prescribed regression, not a source-only success claim.
- The original analysis did not measure this trigger or fully check orphan
  sweeping on non-tmux providers. No broad runtime/provider coverage is implied.

## Completion and follow-through

After verified document commit/publication, release PM's claim and keep the actual
bug OPEN/unassigned/unrouted as a `parent-record`. Record child IDs, source/PR and
landing conditions. Request notification on the predecessor's actual shipment
and each child's real review/landing milestone. Read routing and target
claimability independently; an admitted/routed blocked child is not queued or held.

The planning PR references #10484 and fixes no code. The first two implementation
scopes reference the issue without closing it; the final scope may close it only
when earlier scopes are actually landed and complete issue acceptance is shown.
Close the root as shipped only on actual main landing of the complete fix and its
evidence, not on this document, a build, review PASS or open PR.

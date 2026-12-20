---
title: Replace the MemStore and FileStore ready-parity waiver
description: December 20 checkpoint, one test-first replacement scope, and the December 30 landing deadline.
---

## Decision and deadline

Start the normal **P2** replacement work for the `ga-gmf8r` conformance
waiver. Both store suites must run the existing cached-readiness contract
without their skip, and the completed replacement must delete the single
ledger row. MPR retains review and merge authority.

The waiver's last valid UTC day was December 15, 2026. The existing
14-day grace period warns through December 29; from
**2026-12-30T00:00:00Z**, its never-cached expiry check fails every lane
and gate. The target is actual landing by December 28, leaving a two-day
buffer. A built branch or completed review is not landing.

There is no authority to re-date the waiver now or to change the clock,
grace period, mode, tests, or other ledger rows. The existing policy permits
a non-owner standalone re-date only once the lapse is fleet-fatal, citing
its owner; that is a later dated decision, while replacement work continues.
The separately tracked December 31 lapses remain outside this scope.

## December 20 checkpoint evidence

Authority is mayor mail `gcg-37155841` and checkpoint bead `ga-0zfou6ae`.
The fetched upstream main is
`77fde84e822c3c59d5b1741d57413aae5d684f85`.

| Check | Observed result |
|---|---|
| `internal/beads/beadstest/conformance_skips.go` | `ga-gmf8r` row remains, expiring December 15 |
| `TestMemStoreReadyParityConformance` | Still sets `SkipCachedReadyParity: true` |
| `TestFileStoreReadyParityConformance` | Still sets `SkipCachedReadyParity: true` |
| Open upstream PR file-map scan at 2026-12-20T00:06:56Z | 897 PRs inspected using paginated file maps and rename checks |
| File-map coverage audit | Maximum 948 changed files, below the REST 3,000-file ceiling |
| Only ledger-change candidate, [PR #9755](https://github.com/gastownhall/gascity/pull/9755) | OPEN head `8154054a9abcf947f99a2edb589a4c2df4bf23e6` retains the row and both skip settings |

No qualifying replacement was found in that scan. This is a snapshot of
actual changed files and candidate source, not an absence claim based on PR
titles. If an upstream replacement appears later, coordinate with its owner
instead of creating another implementation.

History was read before packaging: [PR #6863](https://github.com/gastownhall/gascity/pull/6863),
commit `9a396fca22e`, deliberately introduced the waived MemStore/FileStore
gap while providing SQLite/cache parity. The waiver owner is an upstream
reference; `ga-gmf8r` is absent from this city's store and is not a local
blocking dependency.

## Current behavior and work package

`MemStore.readyLocked` checks its backing dependency state but returns
insertion order and applies `Limit` during its scan. It has no
`enrichReadyProjectionForCache` implementation. `FileStore.Ready` refreshes
disk state and delegates to MemStore. CachingStore already has the private
ready-projection capability and established backing-store implementations.
These are source observations, not new functional test results.

| Bead | Work and routing |
|---|---|
| `ga-0zfou6ae` | Same dated PM checkpoint; remains open, unassigned, `needs-pm`, with the next explicit daily check |
| `ga-4nw6yqyv` | One P2 `needs-tests` scope, validator first, then the same bead to builder; target landing December 28 |

The replacement carries `discovered-from:ga-0zfou6ae`. There is no test/build
twin, no dependency on the foreign waiver owner, and no blocking edge that
would prevent the PM's next dated decision. The checkpoint remains ordinary
dated work rather than a standing parent record or a held tracking claim.

## Acceptance and build boundary

The committed replacement requirement and current conformance harness fix
the contract; PM selects no new cache architecture or public interface.
The complete Acceptance and Build blocks are on `ga-4nw6yqyv`.

1. Both existing conformance bindings run `CachedReadyParity` unwaived.
   Preserve all fixtures, six query shapes, and seeds 1, 2, and 3 with 200
   randomized mutations each. Check priming and re-scans after writes
   through and behind the cache.
2. Backing and cached stores return identical ready IDs in canonical
   `(priority, created_at, id)` order, with nil priority treated as 2.
   Apply `Limit` after eligibility, filters, and ordering. Include a
   discriminating prefix where insertion and canonical order differ.
3. Missing/deleted/foreign blockers, live blockers, ordinary closed
   prerequisites, and closed `gc.work_outcome=blocked` prerequisites agree
   with the existing backing policy. Preserve dependency-type and
   control-plane `ReadinessWorkOutcome` behavior.
4. Preserve FileStore freshness, MemStore context cancellation and locking,
   snapshot/copy isolation, dependency completeness, and current
   defer/tier/type/label/assignee rules. Validate the FileStore wrapper and
   embedded capability rather than treating method promotion as proof.
5. At GREEN, delete only the `ga-gmf8r` skip entry and update obsolete
   binding/readiness comments. Do not weaken cached readiness, delete
   coverage, add a substitute skip, move expiry dates, change waiver-clock
   policy, or alter other owners' rows.

Production scope starts in `internal/beads/memstore.go` and FileStore's
existing wrapper/capability only as needed for correctness. Test/ledger
scope is the two conformance bindings, existing parity harness and structural
ledger tests. Reuse the private projection capability. Broader cache policy,
new interfaces, locking/freshness conflicts, or an ambiguous contract return
to the architect before widening the work.

Proxied BdStore health, SQLite redesign, dashboard/API work, unrelated
waivers, quota bypass, and runtime deployment are excluded. Ordinary
admission and all required review, gate, CI, and actual-landing obligations
remain in force.

## Test-first evidence

RED must show real readiness, ordering, or parity failure with the existing
two suites unwaived against the current base. A missing-ledger error,
compilation failure, or the already-known strict clock lapse is insufficient.
Keep the row during this functional RED; remove it with the working final
proof.

At GREEN, bounded negative controls independently remove projection
enrichment, restore insertion ordering, and apply `Limit` before ordering.
The relevant parity/prefix assertions must fail. Record names and output,
restore the mutations, and verify the reviewed tree is unchanged. Reuse
existing tests before adding new cases that distinguish missing behavior.

Use Bazel exclusively. Filter both named conformance suites with
`--test_sharding_strategy=disabled`,
`--test_env=GO_TEST_WRAP_TESTV=1`, and `--test_output=all`; verify literal
PASS lines for their fixture and randomized cases, with no SKIP. Then run
the complete beads and beadstest targets, the normal waiverexpiry target,
and `make check`. Report other strict-mode waiver owners separately: this
proof does not promise global strict-mode GREEN.

Complexity is zero growth against the pinned base under the full
`complexity-zero-growth` rule. Never edit
`engdocs/complexity-baseline.json` for the feature. Run `make bazel-sync`
for changed Go files, imports, or added files and commit legitimate generated
changes. Expand verification if the implementation reaches a lifecycle or
API boundary; this plan prescribes no such expansion.

## Daily checkpoint and completion

The next checkpoint is **2026-12-21T00:00:00Z** on the same
`ga-0zfou6ae`, retaining its PM route and intake label and releasing the
claim. At each checkpoint, check actual upstream main and the exact
replacement's progress. Preserve the December 30 boundary; escalate a
slipping landing to the mayor without retrying refused admission or
inventing a budget exception.

Complete this programme only after the actual merged replacement is
reachable from fetched main, both skip settings are disabled, the ledger
row is gone, and named unwaived proof is recorded. A waiver re-date alone
does not complete it. Any later policy fallback is its own explicit commit
and does not replace the proof.

PM publishes this plan on its dedicated documentation branch and verifies
the exact committed path and PR before releasing today's claim. The
validator handoff receipt reports route and target visibility separately;
normal admission does not by itself prove the bead is claimable or held.

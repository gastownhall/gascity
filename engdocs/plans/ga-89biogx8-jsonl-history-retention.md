# Local JSONL archive retention decision

Work bead: `ga-89biogx8`, operator-requested P2 bug.
Public tracker: [existing issue #8931](https://github.com/gastownhall/gascity/issues/8931).
No duplicate issue is needed. Main at intake is
`ef23c881d38ba5b11a5d4b68909b9d62a90e3452`.

The operator requested a seven-day trim of this city's export archive and a
durable fix for its recurring growth. The mayor reports 13,131 commits,
22.33 GiB of packs and roughly 0.5 GiB/day of recent growth. These are the
handoff's measurements, not new PM measurements. The city's weekly interim
trim and timer are explicitly outside this product-repair bead.

## Findings and existing work

The core-pack jsonl-export order commits snapshots every 15 minutes.
Current maintenance threshold-repacks objects but never limits reachable
history. The script's per-scope temporary files can survive interruption;
the sole EXIT trap currently writes the order outcome. It also intentionally
writes a flat scope.jsonl mirror for legacy readers. Removing that mirror
requires a compatibility decision, rather than treating it as an abandoned
temporary file.

Search-before-rebuild found these relevant records:

| Record | Meaning for this scope |
|---|---|
| ga-oyf5myf, original ruling plus November 11 amendment | Existing lossless writer/settle/alarm policy; history dropping is operator opt-in with cold-bundle and host USB guard implications. Section 9 explicitly permits reopening when the operator wants a window. That condition is now met; growth-after-settle triggers have not been independently established. |
| ga-gu38isb → ga-bm4ur161, builder/ga-gu38isb at bf998ef95d5352bb2206a14574a1e5981000972b | Unlanded lossless compaction work, currently returned to builder and budget-deferred. Do not expand it, retry its admission or bypass the deferral. Decide compatibility and sequencing explicitly. |
| ga-arny43bo, builder/ga-aa8ysou at c27c76fc3009e9d79ff45133c4b8b884b6e0edc4 | Unlanded maintenance-failure escalation/bounds at deploy. Preserve its ownership and state semantics. |
| d82958de2fbaee569102a313049181ef0e9cdb50 | Historical cleanup/signal-trap implementation and tests, not an ancestor of current main. It also adds an unrelated export row cap and does not by itself establish coverage of the reported dot-prefixed stale-file variant. Reuse only the justified part after review. |

The old ruling initially attributed most growth to poor delta storage. Its
amendment corrected that estimate and identified recurring boundary deltas.
The new operator request reopens the retention question; it does not prove
that all prior performance measurements or safeguards are obsolete.

## Architecture handoff on the same bug

Route this existing bead to architect with needs-architecture, preserving
operator-ask and source:mayor. Do not close the product bug or mint a parallel
implementation scope before the contract is decided. The architect returns
a bounded test-first Build/Acceptance contract to PM on this same lineage.
The next stage uses one needs-tests bead per real implementation scope,
validator then builder on that same bead.

Required decisions and measurable acceptance:

1. Define the supported local-history bound and its owner: knob name,
   units, validation, default, disable/override behavior, cutoff boundary,
   cadence, and upgrade behavior for existing archives. Reconcile a finite
   product default with the old keep-history default and the operator's
   requested seven-day city window. The interim city's trim is already
   assigned elsewhere and is not a substitute for this decision.
2. Choose a mechanism and state what remains recoverable: preserve the
   newest complete snapshot and every promised in-window restore point,
   including sparse/no-change archives. Resolve whether old snapshots need
   sealed bundles and how existing USB object-id guards are satisfied.
   Do not infer that the city-only trim authorization waives these product
   safeguards. No force push, remote-history rewrite or implicit live apply.
3. Specify genuinely local-only eligibility, all remote/mode transitions,
   branch/detached/multiple-ref and merge handling, and unreadable or corrupt
   repository behavior. Push-mode snapshots, replay/rebase and pending push
   state must remain correct. Unknown safety state must not trigger a
   history rewrite.
4. Define atomicity, concurrency and interruption behavior with an exporter
   or the pending settle work. A competing snapshot commit must win over a
   stale prune decision. Preserve payload trees, worktree/index correctness,
   spike baselines, pending alerts and future export/restore usability.
   State the low-free-space/memory/time bounds and how old objects are
   actually reclaimed; hiding commits while retaining all pack bytes does
   not satisfy the disk-space outcome. Separate a bounded test fixture from
   any later operator-controlled live application.
5. Bound stale-temp cleanup by proven script-owned names, location and
   lifetime. Cover current export.jsonl.tmp/issues.jsonl.tmp, the reported
   .~export.jsonl.tmp variant if its provenance is confirmed, and interrupted
   per-run directories if that historical approach is reused. Never delete
   an active run's files, committed snapshots, user files or unrelated paths.
   Pin EXIT/TERM/INT/HUP and next-run recovery with executable tests.
6. Decide whether the optional flat-mirror removal stays separate or has a
   proven reader/migration contract. Do not combine it with unrelated row
   limits, settlement tuning, storage retention or maintenance defaults.
   Name the owning work when reusing or depending on unlanded changes.
7. Return exact behavioral tests and end-to-end evidence: synthetic archive
   histories with controlled dates across the cutoff; real retained-tree
   restore checks; physical object reclamation under the chosen policy;
   default/override/invalid settings; push mode and transition guards;
   concurrent writers, interrupts and cleanup; space/maintenance failure
   paths; and a successful subsequent export. Existing JSONL spike/replay,
   archive-branch, legacy-path, order-outcome and packing tests stay passing.
   Assertions must exercise behavior, not grep for a knob or deleted line.
8. Document the decided operator configuration and recovery semantics in the
   relevant troubleshooting section from its actual source. Prefer the
   pack script/order layer, with no new Go/platform primitive or provider
   interface. If new surface is necessary, return its justification before
   expanding the implementation.

## Gates, publication and ownership

The existing executable fixtures are under examples/gastown maintenance
tests; embedded pack contract tests are under internal/bootstrap/packs/core.
The architect names the exact owners after fixing the build scope. Follow
TESTING.md: Bazel only, named RED/GREEN logs and an owned synthetic/scratch
archive. Never exercise a destructive test against this city's archive,
operator history, cold bundle, timer or host backup tooling.

Register changed files/imports with make bazel-sync, run the owning Bazel
targets and matching tiers, and finish with make check and active hooks.
Complexity must show zero growth against the pinned implementation base;
never edit engdocs/complexity-baseline.json. A green base requires a green
canonical-merge check; otherwise compare base/merge output with no worse
row and require complexity-diff to print no new/regressed row or deleted
function that still exists.

This handoff publishes requirements and evidence only. The architecture
answer, future implementation, actual deployment and verification that the
city no longer needs its interim trim remain distinct outcomes. Link #8931
through that work; do not claim the public issue fixed by this plan.

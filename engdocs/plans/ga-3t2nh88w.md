# Refresh the reviewed herdr launch diagnostic

An operator whose herdr raw launch never becomes visible needs the reviewed
diagnostic to explain the outcome. The reviewed Unix change has waited for a
gate since November 25 and no longer merges into current main. Its separate
Windows counterpart cannot start until this change actually lands.

The mayor authorized this refresh in `gcg-40656897` on December 23, 2026.
Priority stays P3 and normal weekly admission applies, without an override.

## Work package and order

| Record | Responsibility | Completion evidence |
| --- | --- | --- |
| `ga-2ptj0750` | Builder: rebase the reviewed source onto current main and retain its behavior and tests | Published per-bead source branch, full target and head SHAs, required checks |
| Independent delta review | Reviewer: assess the exact refreshed head and conflict resolutions | PASS bound to that head, with the original reviewer tests retained |
| `ga-3t2nh88w` | Existing deploy item, kept open while the refresh is built and reviewed | PM/mayor retarget this same item before a fresh deploy gate |
| `ga-dy3xojt6` | Existing Windows followup, outside this refresh | Existing blocks dependency remains; resume only after checking actual main |

This is one refresh scope with existing tests, so `ga-2ptj0750` carries
`ready-to-build` and `source:actual-pm`. It has a same-store `discovered-from`
edge to the existing deploy. There is no execution dependency between the
refresh and that deliberately inactive deploy record, and no duplicate test
or build bead. The Windows bead's existing blocks edge to the deploy remains.

## Source and evidence

- Existing reviewed source:
  `3f0b0fcc812e649f0284ec15fbcc68eba8109e90`, provenance branch
  `builder/ga-1blofdcc`, review `ga-838sgcm7`.
- PM's freshly fetched target:
  `ae8e359b942fc48e74668854473383e8733835e1` on `origin/main`.
- `git grep reportRawLaunch origin/main -- internal/runtime/herdr` returned
  no match, exit 1. The reviewed diagnostic is absent there.
- `git merge-tree --write-tree --messages origin/main <reviewed-source>`
  returned 1, naming conflicts in `provider.go` and
  `panebinding_provider_test.go`. The log is
  `$GC_CITY_ROOT/.gc/artifacts/gascity/ga-3t2nh88w/pm-source-merge-check.log`.
- Windows test-binary compile fix `ga-3jwum92d` records shipped commit
  `88ae6fd2f8d50d64911df6f149204ca129f688b8`; PM confirmed it is an ancestor
  of this main. Previous Windows compile-failure notes need a fresh reading.

These are source and conflict checks, not runtime test results. Historical
review evidence remains on the original deploy and review records.

## Acceptance criteria

1. Rebase the reviewed source onto freshly fetched and pinned main, resolving
   only the required conflicts and generated bookkeeping. Preserve the
   reviewed launch behavior and current-main behavior. Publish a new per-bead
   builder branch; do not rewrite the original shared/provenance branch.
   Record the old source, target, refreshed branch and full resulting head.
2. Preserve the reviewed diagnostic: one bounded message for an unconfirmed
   raw launch, naming session, pane and bound, while `Start` returns nil.
   Confirmed launches, gone panes and canceled contexts stay silent. Raw
   commands, encoded statements, environment values and canary secrets never
   appear in the diagnostic. Preserve the reviewed pane-replacement and
   pane-command behavior across the conflict resolutions.
3. Retain all reviewed tests, including the reviewer's three additions in
   `rawlaunch_test.go`: default-bound confirmation, gone-pane silence and
   session/pane labeling. Preserve unconfirmed-launch, confirmed-launch and
   canceled-context coverage. Keep these files in the actual Bazel target.
4. Run authoritative Bazel checks, including
   `//internal/runtime/herdr:herdr_test`, other affected package targets,
   `make check`, normal hooks and matching changed integration/acceptance
   tiers. Filtered results require real named PASS lines. Report platform
   absences and skips honestly; use current policy for the original
   Windows-only `TestLaunchRawRefusesPOSIXShell`, with no claim that stale
   Wine evidence proves this head. No new workflow dispatch is authorized.
5. Obtain an independent exact-head delta review even if mechanical review
   carryover is available. Review the original-to-refreshed change,
   conflict resolutions, retained reviewer tests and current-main
   regressions. Record the review bead, exact SHA and evidence. A head change
   requires review of the new head; the historical PASS does not approve
   newly resolved source or test conflicts.
6. Return that reviewed head to the same deploy item `ga-3t2nh88w`. Do not
   create another upstream deploy gate, close/supersede this one, or open an
   implementation PR from the builder branch. Notify PM and mayor with
   `--notify`; they retarget this item's reviewed head, source metadata and
   description before restoring deploy intake and routing it.
7. Keep Windows implementation in `ga-dy3xojt6`, with its current dependency.
   A built or reviewed refresh does not prove landing. Before Windows work
   resumes, confirm the diagnostic is on actual main. The mayor confirms its
   first December 23 intake wrote no code; if a cap asks, do not treat that
   no-code intake as an implementation round. No cap-record edit is needed
   until that question arises.
8. Complexity has zero growth against the pinned target/gate base under
   `complexity-zero-growth.md.tmpl`: a green base requires a green canonical
   merge; a red base requires base/merge row comparison and no new or
   regressed threshold rows, or deleted function that still lives, in
   `complexity-diff`. Do not edit `engdocs/complexity-baseline.json`.

## Return to the same deploy item

The child carries the original `gc.deploy_commit` and `gc.deploy_branch` as
source-fork hints for the builder, not authorization to gate that old source.
Its deployment route is:

`gc.deploy_ref=existing-deploy-ga-3t2nh88w:pm-retargets-after-exact-head-delta-review`

The established deployment-ref reader treats this non-upstream value as a
fork path. Carry it through the review lineage so the generic mint cannot
dispatch a second upstream gate. If the standard reviewer mint requires a
single `needs-fork-land` receipt, it remains an inert return receipt, not a
new gate. Automatic fork landing stays disabled.

After the plan is committed, verified clean and handed on, leave the
original deploy open, unassigned and unrouted with `parent-record`, removing
`needs-deploy` and claim/session stamps. Keep its old source fields and the
Windows dependency unchanged. This state deliberately withholds stale-head
gating while the refresh proceeds. PM/mayor restore that same deploy only
after verifying the independent review and retargeting its exact head.

## Limits and verification

The refresh does not add Windows parity, expand launch behavior, or assert
that the diagnostic is already present on main. It counts against the normal
weekly budget; a refused admission waits for deacon, without retry or
override. No external tracker import is available in this session.

PM validation covers this plan, its bead graph and the source observations
above. Runtime and refreshed-head evidence belong to the builder, reviewer
and original deploy gate.

# Stage the rig task-store data needed by descendant pod workdirs

Operator goal: ga-7h8vbxl4. Architecture prerequisite: ga-39ct2qap.
Related work: #9597, ga-61pa5gih.3, ga-61pa5gih.8 and ga-61pa5gih.15.

A staged rig worker whose work directory sits below its rig root must be able
to start without an operator-supplied `GC_BEADS_PREFIX` and use that rig's
existing task store. The operator chose to accept #9597's fail-closed behavior
and add missing rig-data staging as a follow-up. That choice permits planning;
it does not supply a staging design or weaken the accepted startup guard.

## Evidence and baseline

Fresh main is `20dfdcfb68ef307b35eebd161492edb78b453975`. A primary read of
PR #9597 reports OPEN, not merged, at
`cf33d1293e60b9133c1f54d13450162921768eef`. Its accepted head is review
context, not an implementation base. Closed build/deploy records do not prove
the guard has landed on main.

On current main, `stageFiles` copies the workdir, provider overlays and
configured copy entries. `projectedPodStoreRoot` chooses from existing
store/workdir/city inputs. At the reviewed #9597 head, the later init checks
the projected store root's `.beads/metadata.json` when no prefix is available,
and confirmation checks both metadata and config files. These source facts
explain why copying only a descendant workdir may miss rig-level store data;
they do not establish the correct payload, identity source or destination.

History search found existing store-root/projection work; this goal adds the
missing staging contract rather than rebuilding that machinery. No runtime or
cluster result was obtained during PM intake.

## Product acceptance

1. In the supported reported topology, a staged worker with a strict
   descendant workdir and no `GC_BEADS_PREFIX` starts and completes a task
   through its rig's existing task store.
2. The worker opens the intended rig store, without falling back to the city,
   another rig, a guessed database/project identity or a newly created store.
   A second rig provides a distinct identity control.
3. The design identifies the minimum necessary portable rig data, its
   authoritative source, pod destination and validity/freshness contract.
   Missing, inconsistent, unreadable or unsafe inputs remain visible failures;
   staging failure never releases a partially initialized worker.
4. The accepted fail-closed bootstrap and cleanup behavior remains for every
   uncovered case. Existing city-root, rig-root, explicit-prefix and prebaked
   behavior, remote-stage identity and private-env boundaries stay intact.
5. Tests distinguish successful rig staging from missing/wrong metadata and
   staging failures. A later owned-harness proof demonstrates actual startup
   and task completion on the same ledger; source or fake-exec tests alone do
   not establish this result.

Architecture must identify the actual reported topology before defining
implementation coverage. It must distinguish in-city and external rigs and
supported storage modes. External-rig collisions/absolute pack imports belong
to ga-61pa5gih.8, while split-storage remote-stage transport is ga-61pa5gih.15.
Neither those repairs nor universal backend support is silently included here.
An overlap is related context until a real dependency is established.

## Lane and dependency plan

The immediate lane is **architect**, through ga-39ct2qap. Its same-store
`discovered-from` edge carries operator provenance; the parent has a
same-store `blocks` edge to this design prerequisite. Related links to the
external-rig, split-storage and C pod-init work are nonblocking.

The architect returns a source-grounded design and concrete Build/test scopes
to PM before implementation admission. It evaluates existing configuration
and staging helpers first. PM has not chosen a layout, new interface or
prefix/database-discovery mechanism.

The expected implementation lane is `needs-tests` to validator, then the
**same** scope bead to builder. There is no test bead plus a second builder
bead for one scope. Scope count and any configuration-only alternative follow
the design. No implementation or live-proof task is created now.

Design work may start before #9597 lands. Implementation starts only from
actual main carrying its accepted fail-closed guard, or verified equivalent
merged behavior, with the design accepted. This follow-up adds no blocker to
the accepted #9597 PR, C, private-env 4b or Windows work. Overlapping bootstrap
and pod-init changes rebase and re-read current source when they land.

## Handoff and return

Commit and publish this plan, verify the exact remote SHA and clean scoped
path, then sling the design bead to architect with `--nudge`. Read back its
route and independently check claimability before recording a queue receipt;
send verified context mail.

The parent becomes open, unassigned, unrouted `parent-record`, with PM intake
and claim stamps removed together. It tracks the design rather than holding a
PM claim. The architect returns this same parent to PM intake with its report,
verified notification and normal ruling completion. The design dependency is
retained until that completion; no readiness miss permits removing it.

This plan is the current PM artifact. Future code/test criteria require the
returned design and actual-main baseline; plan validation is separate from
future implementation and runtime evidence.

## Issued architecture scope

The complete scope of ga-39ct2qap follows.

Design-only prerequisite for operator follow-up ga-7h8vbxl4. Operator explicitly chose accept + follow up for #9597's fail-closed change (source text and Discord provenance on parent). Keep that approved guard; plan the missing rig-data staging without changing the accepted PR or silently restoring warning-only Start. Parent input asks for no presumed design.

Source/receipt: freshly fetched origin/main20dfdcfb68ef307b35eebd161492edb78b453975. gh pr view9597 reports OPEN/unmerged at cf33d1293e60b9133c1f54d13450162921768eef; read that head with git show for the accepted fail-closed behavior, never implement on it. Existing ga-61pa5gih.3/ga-2r3bx9la closures are not landing evidence. Source locations: staging.go stageFiles copies cfg.WorkDir, overlays and CopyFiles; pod.go projectedPodStoreRoot uses existing store/workdir/city inputs. At #9597 head provider.go1218+ the fallback requires metadata at projected storeRoot when GC_BEADS_PREFIX is absent, and confirmation names both metadata.json/config.yaml. These are investigation anchors, not a prescribed payload/layout.

Product acceptance to design against:
1. A staged rig worker whose workdir is a strict descendant of its rig root, with GC_BEADS_PREFIX genuinely absent, can start using that rig's existing task store and complete a task on the same store. Neither the city store nor another rig is a fallback success. No guessed prefix/database/project identity, implicit new store, required operator prefix workaround or weakening of #9597's fail-closed bootstrap.
2. The staged data corresponds to the authoritative rig/store identity selected by existing config. Explain minimum necessary portable files/fields, source and pod destination, remapped references, validation, freshness and handling of missing/inconsistent/unreadable/escaping inputs. An uncovered or unsuccessful stage remains a visible failure before launch is released; preserve the accepted cleanup behavior. This is an architectural contract to return, not permission to write code.
3. Preserve existing city-root, rig-root, explicitly configured-prefix and prebaked behavior, metadata patch/identity invariants, remote-stage marking, private-env boundaries and data isolation. No live credential/Secret, backend data snapshot, Pod-spec/argv secret or another rig's metadata is needed for this design review. If safe staging requires a new credential or unsupported backend path, report that gap instead of inventing a transport.
4. Separate the actual reported topology from other shapes. ga-61pa5gih.8 already owns external rig/city path collisions, absolute pack imports and outside-city scope roots (related ga-2awgarin); ga-61pa5gih.15 owns split-storage remote-stage/CN-2 refusal. Read them. Name in-city versus external-rig outcomes and supported storage modes; do not silently assume the report was in-city or claim universal rig/backend support. Reuse/link an existing scope if it truly owns the fix; do not duplicate, absorb unrelated repairs or add new blockers to #9597/B/C/private-env4b/Windows.
5. Evaluate the lowest working rung first: existing pack/runtime staging configuration and helpers before provider changes; no new primitive, provider interface, config/capability flag or hardcoded role. Root-to-payload selection must have an explicit config/identity contract, not a heuristic that guesses from arbitrary ancestors.
6. Return a current-source/reviewed-head trace of the failure and a bounded design: authoritative source, staged representation and destination mapping, ordering relative to validation/bootstrap/entrypoint release, failure propagation, and compatibility/identity/security boundaries. State evidence as source reading vs observed vs UNKNOWN. No new runtime, filesystem copy, Dolt, pod, tmux or cluster probe is authorized by this task; inspect files/git only.
7. Return measurable test-first cases with actual existing entry points and named owning files, plus a future end-to-end proof shape on an owned harness: descendant workdir/no prefix opens the rig ledger; city/second rig remain distinct; missing/invalid/failed/ambiguous staging remains fail-closed; root/prebaked/explicit-prefix controls remain. Explain which are hermetic unit/stream-copy tests and which require a live run later. No test authoring, production stub/seam or authored probe now.
8. Name overlaps and exact implementation prerequisites. #9597's accepted guard must be on actual main (or explicitly superseded by equivalent merged code verified there) before implementation begins. Do not make this read-only design wait for that landing. Coordinate .3 bootstrap, C's pod init child ga-5fo9szpf and private-env4b without turning mere related context into blocking edges; whichever overlap lands second must rebase/re-read current source. No PR merge/review/hold change.
9. Output the full ruling/design and proposed Build/acceptance scopes in this bead's notes and notify gascity/pm --notify with parent+evidence. Do not create or route implementation/test tasks; PM owns the next test-first package after design. Reply with a concrete decision/gap if source cannot fix a boundary. No repository/doc/code/test/cluster change is needed for the design output.
10. Return SAME parent ga-7h8vbxl4 to PM intake when the design is recorded: remove parent-record, add needs-pm, sling gascity/pm ga-7h8vbxl4 --nudge and independently check route/claimability; mail PM --notify, peek-verify before claiming delivery. Parent has a same-store blocks edge to this design task; if it is still open at the check, record expected UNCONFIRMED, never re-sling or remove the edge to make it ready. Close your ruling record through your normal completion protocol so the prerequisite releases. No implementation or shipment claim.

Priority P2, source operator. Related issue #9522 / accepted PR #9597. No claim that #9597 or this follow-up has shipped. Initial lane is architect for this report; expected downstream lane is one needs-tests scope per implementation scope through validator then the SAME bead to builder, with no duplicate build successor. Scope count and code/config choice come back to PM from the design.

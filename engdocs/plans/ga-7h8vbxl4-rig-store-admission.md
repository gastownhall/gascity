# Rig task-store projection: delivery admission

Goal `ga-7h8vbxl4` lets a staged Kubernetes worker below an in-city rig root
start without `GC_BEADS_PREFIX` and use that rig's existing task store. The
operator accepted the fail-closed fix in #9597 and requested this follow-up.
Architecture `ga-39ct2qap` and the prior PM disposition are accepted. This
plan admits their two implementation scopes and records the later acceptance
disposition; it makes no runtime completion claim.

This supersedes the pending-guard delivery phase of the plan at
`b823354628cf99891db7f79ac4f590279da9320a`, on
`docs/ga-7h8vbxl4-rig-store-projection-plan`. The prior artifact stays on its
original branch. Mayor's verified re-entry is `gcg-20520961`.

## Merged prerequisite

Freshly fetched main is `a7ad157ff8e9cf889f2eef3d9519ea669888ecd1`.
[PR #9597](https://github.com/gastownhall/gascity/pull/9597) merged at
`2026-12-01T00:38:29Z`, from reviewed head
`cf33d1293e60b9133c1f54d13450162921768eef`. PM checked the six P1 content
requirements on the merged source, independently of the PR state:

| P1 requirement | Observed on the pinned main |
| --- | --- |
| Pre-pod staged-ledger check exists | `provider.go:1020`, `checkStagedLedgerInput` |
| Authoritative controller store selection exists | `pod.go:183`, `controllerStoreRoot` |
| Non-prebaked ledger-init errors fail startup | `provider.go:1055`, `ensurePodBeads`; error returned after the prebaked-only warning branch |
| Ledger repair precedes entrypoint release | `Start` calls `ensurePodBeads` at line 290, cleans up and returns on error, then touches `.gc-workspace-ready` at line 298 |
| Missing metadata and empty prefix are refused in the in-pod create branch | `provider.go:1250`, exact required message present |
| Old unconditional Go-side empty-prefix return is absent | Exact forbidden-return grep exits 1 |

The merged helpers and their existing tests were re-read. `stageFiles` still
copies workdir, overlays and copy entries without the separate rig projection;
`ensurePodBeads` still has no production verification call. History search
found no existing `rigStoreStageEligible` implementation. These are source
observations, not test or cluster results. B1/B2 must rebase and repeat P1 on
the main they actually use; provenance branches are never their base.

## Scope and product decisions

U14 remains answered: this is a generic in-city capability derived from code
review, with no reported deployment or waiting cluster. This city's external
rigs and below-rig worktrees remain owned by `ga-61pa5gih.8` and its related
facet `ga-2awgarin`. Split-storage transport remains `ga-61pa5gih.15`.
Windows work retains its existing precedence; this plan adds no Windows
dependency and does not preempt a held Windows scope.

The existing D1–D4 decisions remain:

| Decision | Required outcome |
| --- | --- |
| D1: eligible explicit prefix | Empty or matching is accepted and ignored; a differing value refuses before pod creation. Ineligible prefix behavior stays unchanged. |
| D2: #8158 ordering | No dependency in either direction. Whichever lands second reuses the shared writer and rechecks projection/patch semantics. #8158 remains open at `481e6b37c247810466339e7a10242e18a8ef66fd` at this admission. |
| D3: external rigs | Existing scope remains P2 behind Windows; no duplicate or widened support claim. |
| D4: eligibility | Keep all six DS-1′ conditions, sibling-workdir shape A′ and conditional city-root-workdir shape C. |

DS-1′ requires a staged, non-prebaked pod with a controller city, projected
Dolt endpoint, explicit store root strictly inside that city, and a workdir
copy that does not already carry the store. The selected root follows the
existing explicit contract; nothing searches workdir ancestors or guesses an
identity from a name or prefix.

## Issued work and dependency graph

Every scope carries `discovered-from:ga-7h8vbxl4`, the architecture reference,
and `plan:ga-7h8vbxl4`. These edges carry the operator request's provenance.
The store permits only one relation for the same ordered pair: the attempted
combination of a hierarchy parent and a discovered-from edge was refused
without creating a bead. The issued scopes use the required discovered-from
relation and the explicit same-store blocks graph below.

| Scope | Bead | Initial lane | Start condition |
| --- | --- | --- | --- |
| B1: validated portable projection | `ga-7qv5ypvf` | `needs-tests` → validator → same bead to builder | Merged P1; admitted now |
| B2: staging/startup integration | `ga-b73hj5y6` | `needs-tests` → validator → same bead to builder | P1 and B1 actually on main; blocks edge to B1 |
| A1: qualify, authorize, then execute live acceptance | `ga-02og30hs` | `needs-pm` for later acceptance disposition | Both B1 and B2 actually on main; blocks edges to both |

The graph is B1 → B2 → A1, with an additional B1 → A1 edge. All ends live
in the gascity store, and the stored edges were read back. A closed build or
deployment record is not a landing witness. Each later scope explicitly
checks merged source before starting, even if a ready reader admits it.
Nothing depends on a foreign-store edge, an unrelated overlap, or a rewritten
prerequisite outcome.

B1/B2 each remain one test-first scope from validator to builder. No second
implementation bead duplicates a validator's scope. A1 is an evidence scope
outside that test-first lane: PM first makes its harness procedure concrete
and obtains the operator's direct authorization, or mayor's relay quoting
that source. The same A1 bead can then be relabeled and routed to the named
execution owner. No live-proof molecule, cluster selection or harness action
is authorized now.

## Acceptance carried in the beads

Each bead contains its own Build scope and measurable criteria, including the
architecture's exact applicable case definitions and fixtures. Downstream
work does not depend on finding this plan or an uncommitted local file.

**B1** owns T-01–T-04 and T-14: independent eligibility controls, exact
three-file/key allow-lists, deterministic rendering, R01–R09 refusals,
1 MiB boundaries, source-tree immutability, and the real unchanged shell
patch. It adds the projection unit and its tests, with generated BUILD
entries. It adds no startup wiring. The rendered identity goes through the
existing contract writer; the source rig is never written.

T-14 requires actual named PASS output with real Python and the failing
`bd` stub. It must preserve the existing database binding, apply the endpoint
patch, preserve the current metadata `project_id` pop, and avoid the create
branch for eligible sessions. Its negative rows distinguish empty-prefix
refusal from the documented nonempty-prefix create branch. A Python-missing
SKIP is not completion. Any current contract-reader policy conflict, import
restriction U7 or unsatisfied test-runtime prerequisite U15 returns to
architect/PM before a new seam, relaxed policy or GREEN handoff.

**B2** owns T-05–T-13 and T-15: actual stream contents and acknowledgement,
stage ordering, independent stage-time validation, pre-pod refusals,
patch/verification/entrypoint ordering, failures and cleanup, distinct city
and two-rig identities, and unchanged environment/Pod-spec boundaries.
T-07/T-12/T-15 are captured as baseline characterizations and their bodies
stay unchanged. The projection precedes the existing `.gc` mirror and
`.gc-ready`; the production verification precedes `.gc-workspace-ready`.
The eligible init receives a cloned environment without the prefix, never
a mutation of shared configuration. Existing cleanup and prebaked behavior
remain. No private-env or credential path is widened.

**A1** requires actual A1-01–A1-10 runtime evidence: successful Start and
readiness, seeded task body hash, a new rig-prefix bead visible on the same
ledger from the orchestrator, unchanged city/second-rig stores and counts,
completion read back from the rig, normalized Pod-spec control, corrupt-input
refusal before pod creation, interrupted-stream cleanup without release,
mismatched-prefix refusal, and unchanged baseline controls including Relaunch.
It identifies concrete source/image/tool versions and an owned, authorized
harness first. Scripts and logs belong under its city-root artifact
directory; reports contain commands, results, identifiers and hashes without
credentials, file-content or environment dumps. Unknowns remain explicit.
No repository implementation or test change belongs to this proof scope.

## Validation and unresolved limits

Implementation criteria require recorded RED/GREEN and a real `--- PASS:`
line for each owned named case, using Bazel's verbose wrapper flags. Empty
filters and owned skips are insufficient. Run the unfiltered owning target,
default-config nogo checks, required BUILD synchronization, `make check`,
and active commit hooks. Test-resource growth is not approved by the design;
the normal TESTING.md ratchet and policy process still applies to the actual
diff. No new flag, interface, primitive, env, Secret or Pod-spec field is
authorized by these packages.

Complexity acceptance is zero growth against the pinned base. A green pinned
base requires a green canonical merge. Otherwise the base/merge measured rows
must not worsen, and `COMPLEXITY_BASE_REF=<pinned SHA> make complexity-diff`
must produce no new/regressed row or deleted function that still exists
outside the scan. Its exit status alone proves nothing. No feature changes
`engdocs/complexity-baseline.json`.

Runtime sufficiency of the allow-list, image `bd`/Python versions, the
metadata-id pop alongside the retained identity file, and preservation through
`gc init --from` remain A1 qualifications. The architecture's bounded ordering
contingency needs observed evidence and disposition before a change; a proof
runner does not move streams to make the result pass. Existing raw-copy
exposure on ineligible shapes is not repaired or claimed safe here.

## Publication and handoff

Commit this exact artifact on `docs/ga-7h8vbxl4-rig-store-admission`, run the
required checks and active hooks, push normally, then independently match
the remote SHA and recheck the exact tracked path is clean. Publish the plan
references on the three scope beads before sling. Route B1/B2 to validator
with `--nudge`; route A1 raw to PM with `--no-formula --nudge`, preserving its
implementation dependencies. Read back routes and use each target's own
ready-visibility result for the claimability receipt. A successful admission
is not a claim that a dependent scope is queued.

After the verified handoff, leave `ga-7h8vbxl4` open, unassigned, unrouted and
labeled `parent-record`, dropping PM intake and claim stamps in the same edit.
Keep the completed design dependency and artifact references. The operator
goal remains unfinished until actual acceptance proves the runtime outcome;
planning completion does not close it. A1 supplies the named PM re-entry
after implementation landings, without a passive tracking claim or a second
topology question.

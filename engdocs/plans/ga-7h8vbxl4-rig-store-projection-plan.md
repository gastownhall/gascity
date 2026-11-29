# Rig task-store projection: PM disposition

Operator goal `ga-7h8vbxl4` is to start a staged Kubernetes worker below its
rig root without `GC_BEADS_PREFIX`, using that rig's existing task store. The
operator accepted #9597's fail-closed change and requested this follow-up.
Architecture design `ga-39ct2qap` is complete, recorded in its notes, and closed
with outcome `no-op`. No implementation has shipped from that design.

This plan records the returned design's product decisions and three proposed
delivery scopes. It supersedes the architecture-intake phase of the earlier
plan on `docs/ga-7h8vbxl4-rig-store-staging` at
`50bd959e87b86e957be6a15aff5dd77c4c2ea60f`. It does not activate test, code or
live-harness work before the prerequisites below are satisfied. Windows work
retains precedence under `ga-6mn5ae52`.

## Current evidence and start conditions

Fetched main: `2405adbcce81a0276aeb13ab770818f901bc556c`.
Primary PR read: #9597 is OPEN at
`cf33d1293e60b9133c1f54d13450162921768eef`, with `mergedAt: null`.
The source check at 2026-11-29T16:17:59Z and the subsequent six-check review
found the design's P1 prerequisite unmet. A closed deployment record is not
evidence of landing.

| P1 content requirement on freshly fetched main | Observed |
| --- | --- |
| `func (p *Provider) checkStagedLedgerInput` in `internal/runtime/k8s` | No match, exit 1 |
| `func controllerStoreRoot` in that package | No match, exit 1 |
| `func (p *Provider) ensurePodBeads`, returning required non-prebaked failures | No match, exit 1 |
| `Start` repairs/verifies the pod ledger before `.gc-workspace-ready` | Opposite order: readiness at lines 291–293, warning-only init at line 300 |
| In-pod `missing GC_BEADS_PREFIX and no .beads/metadata.json` check | No match, exit 1 |
| No Go-side `return fmt.Errorf("missing projected GC_BEADS_PREFIX")` | Forbidden return still present at line 1088, grep exit 0 |

All six must be checked against merged content before either implementation
scope starts. Equivalent merged behavior may satisfy the contract after a
source review; a PR state, commit ancestry or closed bead alone cannot.
Re-read merged functions and tests before freezing the implementation package.
Never build on #9597's review head or its provenance branch.

U14 is resolved by mayor mail `gcg-19724289` and the answer on the parent. This
is a **generic in-city capability**, derived from #9597's code review, with no
reported deployment or waiting cluster. The operator supplied no topology.
This city's own rigs are external, and its per-bead worktrees are below the
rig roots; that separate shape remains owned by `ga-61pa5gih.8`. This bounded
design carries no claim to fix this city's deployment. Mayor also concurred
with D1–D4 and the mandatory T-14 PASS requirement.

## Product decisions returned to architecture

| Decision | PM disposition | Effect |
| --- | --- | --- |
| D1: differing explicit prefix | Refuse before creating the pod. Equal or empty is accepted and ignored on an eligible shape. | The intended rig identity remains authoritative; no implicit new store or successful fallback. Ineligible shapes keep their existing prefix behavior. |
| D2: #8158 ordering | No dependency in either direction. The later lander rebases, re-reads and reuses the shared writer; it rechecks projection and patch semantics. | No duplicate writer and no new blocker on the accepted #9597 change. #8158 was OPEN at `481e6b37c247810466339e7a10242e18a8ef66fd` at this review. A conflicting policy returns to architect. |
| D3: external-rig priority | Existing `ga-61pa5gih.8` stays P2, behind Windows. `ga-2awgarin` is already a related facet of that record. | No duplicate external-rig scope, no assumption of universal support, and no new route or readiness claim for the currently unassigned external work. U14 confirms this goal is the generic in-city capability. |
| D4: eligibility breadth | Keep architect's authoritative DS-1′, including A′ and conditional C. | The explicit store-root contract supports descendant and sibling workdirs without an ancestor search. All six conditions and the exclusion controls remain mandatory. |

DS-1′ applies only when the pod is not prebaked, `GC_CITY` is set, a Dolt
endpoint is projected, staging is needed, the explicit store root is strictly
inside the city, and the unfiltered workdir copy does not already carry that
store. Store-root selection is the architect's fixed precedence, not a
PM-selected discovery mechanism. A/A′/C eligibility never permits selection
of the city or another rig as a fallback. External roots, split storage and
unprojected endpoints retain their existing outcomes and separate owners.

## Proposed delivery packages

These are draft scope definitions, not admitted child beads. The parent
remains the released tracking record until P1 permits packaging for the agreed
generic in-city scope. The merged baseline may change source names, helpers and
overlap decisions. Creating or routing active validator/build work now would
get ahead of the explicit start condition.

| Scope | User outcome and fixed Build scope | Acceptance and lane | Dependency |
| --- | --- | --- | --- |
| B1: project the selected rig identity | The selected rig contributes exactly the allow-listed `metadata.json`, `identity.toml` and `config.yaml` representation. Use the design's shared eligibility predicate, capped/validated reader and deterministic renderer. Authoritative identity is regenerated through the contract writer; the controller tree is never written. | One `needs-tests` bead to validator, then the same bead to builder. Own T-01..T-04 and T-14. Every named new test must actually PASS, including the unchanged-shell-patch proof. Preserve the source's exact key allow-lists, 1 MiB limits and R01..R09 refusal cases. | P1, using the accepted generic in-city coverage. If the contract import is forbidden, return U7 to architect/PM before adding the proposed cmd/gc seam or splitting scope. |
| B2: bind startup to the staged rig identity | Compose the projection with the existing stage stream, pre-pod validation, cloned environment without the eligible prefix, patch and production verification before entrypoint release. Failures follow existing cleanup paths. | One `needs-tests` bead through validator to builder. Own T-05..T-13 and T-15. Preserve characterization bodies T-07/T-12/T-15 once recorded; no new env, argv, Pod-spec field, credential transport or fallback. Stage bytes and destination agree with the selected rig, while city and second-rig identities remain distinct. | P1 plus B1. The actual later baseline must contain B1's required code; a closed build record is insufficient. |
| A1: demonstrate startup and task completion on the same ledger | Evidence-only acceptance after both implementations land: an authorized owned harness, distinct city/rig/second-rig stores, known beads, a descendant workdir with no prefix and the intended pod image. | Later acceptance/proof lane, outside the test-first handoff. The ten A1 assertions below need actual runtime evidence; hermetic tests alone do not establish the user outcome. Select the concrete owner and request harness authorization only when the proof is reviewable. | B1 and B2 actually merged; image `bd`/Python prerequisites known; operator-owned harness and explicit authorization. |

The two implementation scopes stay separate to limit overlap: B1 primarily
adds projection files, while B2 changes existing startup/staging files. There
is no validator bead plus a second builder bead for a single scope. A future
dependency graph is P1 → B1 → B2 → A1, with P1 also checked by B2. Existing
overlap records remain related context rather than invented blocking edges.

## Measurable test and runtime acceptance

The full T-01..T-15 definitions, fixtures, entry points and expected REDs are in
`ga-39ct2qap`. The following requirements govern their later packaging:

1. T-01 distinguishes every eligibility condition and all A/A′/B/C/D/E/F
   controls. T-02 proves exact file/key allow-lists and deterministic identity;
   sentinel content from excluded fields/files never reaches streams, argv or
   env. T-03 proves R01..R09 and boundary cases; T-04 proves no controller-tree
   write on success or refusal.
2. T-05/T-06 prove actual stream contents, acknowledgement, order and cleanup.
   T-08 proves stage-time validation independent of the pre-pod result. T-09
   refuses each invalid rig before any pod or exec. T-10/T-11 pin patch,
   verification and entrypoint ordering, the empty effective prefix and
   existing failure cleanup. T-13 keeps two rigs and the city distinct.
3. T-07/T-12/T-15 preserve the existing controls, production inputs and Pod-spec
   boundary. These characterization cases are green before/after; their
   bodies are not edited to make a production change pass.
4. T-14 must run the real unchanged shell patch and produce named PASS output.
   Its positive projection opens the existing binding without invoking the
   failing `bd` stub; negative rows distinguish missing metadata with empty
   prefix from the create branch with a nonempty prefix. The proposed
   Python-missing SKIP is not accepted as completion: this is a newly owned
   test, and later live proof cannot replace its real PASS. If the dependency
   cannot be supplied under the approved test environment, report the gap to
   architect/PM before a GREEN handoff. PM does not prescribe a new toolchain.
5. Preserve TDD RED/GREEN evidence and named `--- PASS:` lines, using Bazel's
   verbose wrapper flags. A filter matching nothing or a skipped test does
   not count. Run the owning unfiltered target, default-config nogo checks,
   required BUILD synchronization and `make check`.
6. Test-resource growth is not authorized by the architecture report. Reuse
   existing proof/helper sites where valid; additions to subprocess, env,
   sleep or other counted resources need the normal TESTING.md ratchet and
   policy/council process on the actual staged diff. No blanket baseline or
   resource-policy increase is implied by this PM plan.
7. Complexity acceptance is **zero growth against the pinned base**, under the
   shared rule. A green base requires a green merge; otherwise compare the
   base/merge rows and a measured diff with no new/regressed row or deleted
   function that still lives. Do not edit `engdocs/complexity-baseline.json`.

A1's actual proof must record all ten outcomes: successful Start and readiness;
the seeded rig bead's matching body hash; a newly created rig-prefix bead read
by the controller on the same ledger; unchanged city/second-rig stores;
completion read back from the rig; the normalized Pod-spec control; malformed
metadata refused before pod creation; broken stage stream cleaned up without
release; a mismatching explicit prefix refused; and baseline-equivalent
city-root, rig-root, ineligible explicit-prefix, prebaked and Relaunch controls.
Capture baseline controls before the change. Record identifiers, hashes and
exit codes, without file contents, credentials or env dumps. Timing is measured
as data until a justified threshold exists.

## Remaining qualifications and re-entry

The allow-list's runtime sufficiency, exact pod `bd`/Python versions, the
unchanged metadata `project_id` pop alongside `identity.toml`, and preservation
through `gc init --from` remain unproven runtime facts. A1 is required before
calling the goal delivered. U7 import policy and U15 test-runtime dependency
are future packaging/validation checks, not assumed permission for a new seam
or a skipped owner test.

Raw `.beads` carriage in pre-existing rig-root/workdir-contains-store shapes
is a separate reported risk. This plan does not widen those copies or claim
they are safe. It does not create a new sweep, alter credentials or absorb
external-rig/split-storage repairs. The corresponding observations remain in
the architect's risk and UNKNOWN registers.

After this plan is committed, pushed, remote-verified and exact-path clean,
release `ga-7h8vbxl4` open/unassigned as an unrouted `parent-record`, dropping
`needs-pm` and PM claim stamps in the same edit. Retain the completed design
dependency and artifact references. Do not close the operator goal merely
because planning is complete.

The next PM action requires a source recheck of P1. U14 is answered; no second
topology confirmation is needed. Mayor should return the same parent to PM
intake and notify it with verified guard-landing evidence. PM then re-reads
the design and merged source, creates the bounded
scope beads and real same-store dependencies, routes them and records actual
claimability. No current test/build/proof queue is claimed by this document.

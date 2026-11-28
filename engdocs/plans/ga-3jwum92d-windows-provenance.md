# Repair Windows deploy provenance without changing the feature

Existing deploy/rework bead: ga-3jwum92d, P1. Build lineage: ga-52lxm5zi,
ga-abwbawxz. Review PASS: ga-0d9apf50. PM base:
`aa76ef5838d3edbe77dbfd2bc88f378b56f119e4`.

The deploy gate correctly refused publication because the original failing-test
commit carries no bead citation. The code belongs to the reviewed Windows
runtime repair. Prepare a fresh, correctly attributed source artifact with the
same feature content, retain the original history and failure record, and get
the new source reviewed and gated. Do not change the ancestry guard or broaden
this into the Windows port or the separate whole-module CI work.

## Verified failure and scope

The reviewed source is `2a52eec9e236b9c1e99f2db84798813d5133b950`.
Against gate base `aa76ef5838d3edbe77dbfd2bc88f378b56f119e4`, its merge base
is `b31d0b119475eaa944423c739ad4e884cdb7a97f`. Its three non-merge commits are:

| Commit | Ownership evidence |
| --- | --- |
| `853698580c711561bb075efbc2cd913046d10410` | Original proctable RED test, explicitly recorded as ga-52lxm5zi's `tdd_red_sha`; message has no bead ID |
| `9bf245ff7f189b2fa17d143221821643b2dcc001` | Windows runtime implementation, ga-52lxm5zi |
| `2a52eec9e236b9c1e99f2db84798813d5133b950` | Reviewed test-build inventory correction, ga-abwbawxz |

The RED commit adds only proctable's definition-per-GOOS test and its BUILD
registration. The net reviewed feature changes 13 files, +156/-16. The
deployer explicitly found no unrelated theme. Its mandatory ancestry check
returned 21 with accepted IDs ga-3jwum92d, ga-52lxm5zi and ga-abwbawxz. A
commit with no bead citation cannot be repaired by naming another sibling ID
or appending a new commit above the same uncited ancestry.

The retained gate record is
`/var/tmp/gc-gate-ga-3jwum92d-2jxlh_hz/release-gates/windows-runtime-compile-ga-3jwum92d-gate.md`,
SHA-256 `718db2d4a15fc81aa952f3614fbc964cdef2c4ee8c6b51bd5e624f74a2ec77ed`.
Its clean materialized merge is `a004210c21883af4ffcf7257633f8d9cfacc5b88`,
tree `c29b8da4b4be27c54219b4ac9240df3fe2b36bcb`. C6 built all 1505 targets
with nogo; the full test/fast lanes did not run after the provenance refusal.
This is a gate FAIL, not a full-suite PASS or deploy clearance. No deploy
branch, push, PR, or reviewed-history rewrite occurred.

Preserve the criteria owner's 2026-11-20 restatement on ga-52lxm5zi: this
repair owes Windows production build/vet coverage of
`internal/runtime/{exec,proctable,runtimecontract,runtimetest}`, their compile
inventory, Linux/Darwin behavior, and the definition-per-GOOS regression.
The owner explicitly descoped whole cmd/gc compilation and clarified vet over
non-test files. The reviewed artifact includes proctable's test compilation;
the other test variants encounter the separate `reference.OnFirstOp` Windows
port gap. Do not silently amend that scope or remove its remaining checks.
The later whole-module CI task ga-c6388sbg and its actual prerequisites remain
separate. No contributor branch is transferred to this repair.

## Build scope after the round-cap decision

Use this same existing rework bead. No duplicate test or implementation child,
new public issue, guard change, or generic provenance framework is needed.

1. In a newly owned builder worktree/feature branch, reconstruct just the
   reviewed feature against a pinned current target base. Keep the original
   reviewed refs and commits untouched; do not force-push or reword the old
   shared/provenance branch. This is a new source artifact, not permission to
   create a deploy branch before its guard passes.
2. Prove the candidate's tree equals the clean merge of the original reviewed
   source into that same pinned base. Record both tree IDs and a zero-content
   comparison. At the already recorded gate base, the canonical tree above is
   a witness; when the base changes, rematerialize the comparison at the new
   pin rather than treating the old merge as current evidence. If conflicts
   require content changes, return to the normal reviewed implementation path
   and describe those changes explicitly.
3. Every non-merge commit introduced by the new candidate must genuinely cite
   the existing owning bead(s). Preserve author/contributor attribution and a
   mapping to the original RED, implementation, reviewed tip, and PASS. Retain
   original TDD evidence as original evidence, and record any new coordinates
   accurately; do not point RED metadata at a green/squashed source merely to
   make the history look uniform.
4. Independently verify that the net feature contains only the reviewed
   Windows repair and its tests/build inventory. Run the actual ancestry
   scope function over the new candidate and true target base with confirmed
   existing bead IDs. Both citation and denylisted-path checks must pass.
   Never fake an accepted ID, move the base to exclude the uncited commit,
   use git replace/grafts, or suppress a guard result.
5. Publish the new source on its newly owned builder branch with the normal
   ownership/hooks policy. Bind the new SHA to an exact-source review through
   the existing lineage; the old PASS is provenance, not automatic approval
   for a different source. The refresh-only PR carryover rule does not apply:
   no approved open PR exists here. Preserve all cap keys and obtain the
   required authority rather than creating a new lineage to reset counts.
6. On renewed PASS, update the existing deploy record through the canonical
   reviewer handoff where its dedup rules apply, preserving the old failed
   gate as history. Verify description, source SHA, branch, route and label
   agree. Re-run the normal gate on the fresh canonical merge. C6 at the old
   merge cannot substitute for tests or clearance on the replacement source.
   Do not open a PR on FAIL; merging remains mayor/MPR authority.

No feature code or new tests are requested. Existing tests and package/CI
coverage still run under the repository's Bazel and platform accounting rules;
the normal stage owners choose and record their exact commands and results.
If reconstruction changes imports/files, regenerate BUILD files. Preserve
check-hooks, staged pre-commit, make check and the existing Windows/Darwin
coverage obligations. Do not fix unrelated port defects or change the
complexity baseline as part of provenance work.

## Round-cap disposition

Read-only `round-cap.sh status --bead ga-3jwum92d` at intake reported cap 2:
ga-52lxm5zi has build=2, review=2, gate=1 and grants=0. The deploy bead's own
gate count is also 1. A third build or review must not start without the
mayor's grant. PM cannot grant an exception or count this as a new lineage.

Recommended concrete decision: authorize one narrowly bounded source-repair
build round and one exact-source review round on the existing lineage; keep
the ordinary remaining gate round and every substantive check. The mayor can
use the canonical `round-cap.sh grant` for `--lane build` and `--lane review`
with `--rounds 1`, this bead, and the reason above, then release the canonical
hold/decision and restore ready-to-build routing. No grant is claimed by PM.
If the mayor chooses a different disposition, record it before work resumes.

Publish and verify this plan, append the bounded Build scope/evidence to the
existing bead, and call the canonical build round-cap boundary. Its expected
cap refusal parks the real work with the mayor, creates the same-store
decision blocker and sends the counted-round receipt. Verify that parking;
do not route the blocked third build directly to the builder, close the
deploy bead, or claim any code or landing result from this PM plan.

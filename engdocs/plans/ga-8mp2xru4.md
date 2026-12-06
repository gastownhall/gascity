# Native Windows test hygiene after session graduation

Work unit: `ga-8mp2xru4`. PM disposition: 2026-12-06. Architecture source:
the **ARCHITECT RULING** in this bead, sections 1–7. This revises the earlier
coordination-only plan at `6f09b0f13fcec5b84249778dcba0aab646f30211`.

## Outcome and carrier

Correct the ACP scan comments, PowerShell fixture quoting and two Unix
comment headers while preserving the session test coverage and assertions.
Keep this as one work bead; no separate validator or implementation child.
It is ready-to-build work because its changes are test fixtures and comments.

PM accepts the architect's bounded carrier revision: one test-only follow-up
after BOTH the existing port and full native package graduation land. Its
own ordinary PR then runs the full session package in the Windows lane.
This replaces the earlier tentative requirement to ride another change.
It avoids amending the pinned port or widening graduation's two-list-line
contract, and it requires no scratch PR or separate native trial. Neither
existing train is reopened or edited by this planning work.

P3, normal admission/budget/review/deploy rules, and no pilot remain in force.
No test or implementation work starts while the landing guard is open.

## Exact scope

Five existing Go test files; zero production files, new files, assertion
changes, top-level test additions, list edits or BUILD changes:

| File under internal/session/ | Required change |
|---|---|
| transcript_acp_compose_test.go | Correct the comment on acpWithoutProcessScan: ACP implements process-table scanning in production; this test hides it because the live-host test guard refuses scans. Preserve the embedded provider/capture behavior. Remove the elevation-based explanation. |
| elevation_windows_test.go | Comment only: remove the false `such as ACP` example from scanlessProvider. |
| transcript_acp_compose_windows_test.go | Apply the architect's file-local one-pass replacement for U+0027, U+2018, U+2019, U+201A and U+201B, each doubled. Name production psSingleQuoted as its source. Do not export or change a production helper or add a top-level test. |
| submit_pi_restore_unix_test.go | Move the existing Unix-only/gap block verbatim immediately below the build tag and blank line, with a blank line before package. |
| transcript_meta_legacy_unix_test.go | Make the same verbatim header move. |

Use acp_permission_unix_test.go and exited_after_start_exec_unix_test.go as
header references; they are not edit targets. Preserve test names, assertions,
constraints and ownership. An extra file or behavioral/assertion change
returns to PM/architect before proceeding. Native unavailability remains
UNVERIFIED and does not authorize reducing the required account.

## Actual-main gates

Same-store landing guard `ga-2wg0vh3b` blocks this bead. It is a record:
gate-tracker/source:actual-pm, release_owner gascity/pm, open, unassigned and
unrouted, never slung or claimed. PM independently verifies all of the
following on a fresh fetched main SHA before closing it:

1. `./internal/session` is in `.github/windows-lane/test.txt` and absent from
   `.github/windows-lane/test-windows-only.txt`. Use anchored
   `git grep -q -E -e '^\./internal/session$'` for each. Success is exit 0;
   absence is exit 1, never an error. `git grep -x` is unsupported.
2. `acpWithoutProcessScan` exists in
   `internal/session/transcript_acp_compose_test.go` on main.
3. All five port prerequisite paths exist on main:
   transcript_acp_compose_windows_test.go, submit_pi_restore_unix_test.go,
   transcript_meta_legacy_unix_test.go, acp_permission_unix_test.go, and
   exited_after_start_exec_unix_test.go.
4. Actual port and graduation landings are identified by merged PR and final
   SHA, ancestry or squash-aware content evidence. Read the merged nit sites
   before release; changed or renamed sites return to the architect.

Port build ga-2qjbms9z, review ga-6t0c8qeu and deploy ga-6p0y81nz remain their
own train. Graduation is ga-3rddqbj8. A source branch, approval, PR publication
or closed build/review/deploy is not a landing witness. Landing owners notify
PM with the main SHA, content/ancestry proof and graduation baseline native
artifact/run/job/head/log hash. The follow-up's own final-head native account
remains owed after the guard is released.

If the builder sees a failing gate, it stops without building, releases its
claim, preserves the route and reports the command/output to PM. It does not
clear the guard or use an unlanded branch as its base.

## Acceptance and evidence

- ACP comments accurately distinguish production scanning from the test
  wrapper and the live-host guard. The five-quote fixture replacement mirrors
  the existing production rule without introducing a production export.
- `head -3` of each moved-header file shows the Unix build tag, a blank line,
  then the existing comment. The block's words are unchanged.
- Run `bazel test //internal/session:session_test` and any other applicable
  package targets listed in BUILD.bazel, then `make check`. Tests use Bazel.
- The PR's OWN `windows-lane-test-<final-head-sha>-<attempt>` artifact supplies
  windows-native.log at the FINAL head, with its header ending `cgo=0`.
  Require 0 FAIL, 0 SKIP delta, no panic, and the same set of top-level
  `--- PASS:` lines as the recorded baseline artifact from graduation's final
  run or a later main-based PR run. Show both sets and identify both artifacts,
  heads, runs/jobs and log hashes. An earlier head, compile-only result,
  Linux run, Wine or a skip is not the required native PASS.
- Preserve the complete existing test-name/coverage set. This work adds no
  top-level test and changes no assertion. A failing or missing named native
  account returns through review; no evidence waiver is introduced.
- Complexity has ZERO GROWTH against the pinned base. With a green base the
  canonical merge check must pass; otherwise show base/merge rows with none
  worse and `COMPLEXITY_BASE_REF=<base> make complexity-diff` without new,
  regressed or deleted-still-live functions. Judge the output lines, not
  exit 0. Never edit engdocs/complexity-baseline.json.

## Graduation coordination

PM recorded the architect's two corrections on existing ga-3rddqbj8:

- The old build.txt/test-build.txt sentence is obsolete; those files were
  removed. Its code scope remains only the two lines in test.txt and
  test-windows-only.txt. No ci.yml, policy, Go or extra list edits.
- New same-store actual-main guard `ga-62qik1ls` prevents closed build edges
  from counting as landed production prerequisites. It requires BOTH
  `internal/session/runtime_lease_boot_windows.go` for ga-7ymq56qk and
  `createdAfterTies` in internal/nudgequeue/state_file_queue.go for
  ga-0bv0le84 on verified main, with actual landing/content proof. Its release
  owner is PM; the guard is open, unassigned, unrouted and never slung.

Graduation retains its separate port/SQLite gates, all 20 native owners and
13 formerly failing names, native RED/GREEN artifact contract and duration
bound. No owner row or production/native obligation is removed. The new
production guard does not depend on graduation and introduces no cycle.

## Snapshot and handoff

At fetched main `d09e65d22d846e05c072bef38846c8f8eb686807`, 2026-12-06,
the full-list grep exits 1, Windows-only grep exits 0, wrapper grep exits 1,
and all five port-path checks exit 128. The lease witness is absent (128)
and queue witness absent (1). Both guards therefore remain open. These are
source checks, not native tests or a shipment claim.

After committing and independently verifying this plan, relabel the SAME
bead ready-to-build and use a normal `gc sling gascity/builder ... --nudge`.
Release the PM claim. Read back route and target-own claimability separately:
an admitted route behind this open guard is not queued claimable work.
On admission refusal, preserve and report the refusal; do not force, retry
or hand-stamp a route to bypass it. Keep the content bead open for downstream
work and its eventual verified landing.

This PM step authors no implementation or tests and runs no native, lab,
host or deployment operation. Normal gates and reviewer/deployer ownership
apply when the gated change eventually proceeds.

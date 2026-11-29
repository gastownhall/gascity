# Enable lint validation for the tagged test lanes

Work record: `ga-70y4owm1`. Architect ruling: `ga-dluj8u23`.
Planning baseline: `3c50c8bcfa9beca26eb6797de7509611ee2657eb`.

Tagged integration and acceptance sources currently compile in lanes that
set `--norun_validations`. Findings can therefore merge without nogo rejecting
them. The architect chose option (a): measure the full set, fix the findings,
then remove the temporary skip in two separate PRs, integration first.

## Scope and evidence boundary

The earlier review measured 44 diagnostics at 41 positions in 15 files of
`test/integration`, on `2405adbcce81`. Those are historical observations from
one target, not the full current debt. The architect's source census at
`3c50c8bcfa9b` found 194 integration-only files: 29 apparently covered by
transition targets, and 165 whose define lanes skip validation, including
111 outside `test/integration`. The 52 acceptance_a files have no measured
finding count. Transition validation reachability, other custom tags, action
keys and full-lane cost remain unproven. This plan reports no new lint build,
new census or performance measurement by PM.

Analyzer-pin work can change the finding set. Each report pins the actual
main revision and analyzer versions at execution; the joint packet must
reconcile drift before PM creates fix work. The six transition targets and
complete tag list are fixed in the coverage child's acceptance criteria.

## First-stage work packages

| Bead | Owner / intake | Deliverable | Prerequisite |
| --- | --- | --- | --- |
| `ga-927eswbm` | builder / ready-to-build | Integration nogo findings, coverage, timings and raw logs; cmd/gc reported separately | none |
| `ga-2ly0qiw9` | builder / ready-to-build | Acceptance_a nogo findings, coverage, timings and comparison of source/analyzer pins | `ga-927eswbm` complete |
| `ga-b4grdikx` | builder / ready-to-build | Transition-action proof, all-tag file/target/lane map, combined finding groups and UNKNOWNs | `ga-2ly0qiw9` complete |

All three carry `source:actual-pm`, `plan:ga-70y4owm1` and a real
`discovered-from` edge to the work record. The `blocks` edges are same-store
and read back with both ids. The sequence serializes remote-build probes;
cache state is recorded, never presented as a cold CI measurement.

These are report-only tasks. The integration report uses the existing
`mol-polecat-report` workflow, whose v2 executable steps carry the claim route;
the original work bead carries `gc.execution_routed_to`. Acceptance and coverage
are routed with `--no-formula` and follow their explicit report contracts
directly, so their same-store prerequisites gate the actual claims. They do
not create a default/TDD workflow or feature worktree when molecule_id is
absent. The integration workflow is retained as launched, never recooked to
make its original work bead appear claimable.

The reports produce bead notes and city artifact logs. No source, config,
BUILD file, test, baseline, commit or PR is produced by them. The routing
label selects the builder requested by the architect; it does not authorize
implementation. No new test stage or synthetic RED is needed for observation.

The exact initial builds are:

```sh
bazel build --config=remote-exec --keep_going --output_groups=nogo_fix \
  --define=gotags=integration \
  //test:integration_packages //test/integration:integration_test

bazel build --config=remote-exec --keep_going --output_groups=nogo_fix \
  --define=gotags=acceptance_a \
  //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests
```

Each report records raw diagnostics and normalized directory/linter groups,
diagnostics versus unique sites, exact commands/exits, source/analyzer pins,
UTC interval, Elapsed time, Critical Path and executor/cache/process context.
Nogo findings can yield an expected nonzero exit; compile, loading or remote
failures leave the affected inventory UNPROVEN. Missing analysis is never
zero findings. Nogo-only build times are not full CI-lane costs.

The coverage report accounts for every current tagged source, including files
no target builds, platform/combined-tag conditions and the custom tags named
in the ruling. It maps configured compiles to RunNogo/ValidateNogo actions,
not merely to a target name. The historical 29-file claim is checked, not
assumed. This Linux inventory is not native Windows execution evidence.

## Second stage: fix the measured findings

PM re-enters after the reports, reviews the combined packet and cuts bounded
fix beads by directory or linter, with the measured file/finding set in each
Build scope. Creating those implementation scopes now would guess their
size and ownership; no placeholder fix or duplicate test/build pair is
admitted before the packet exists. New behavioral tests, where required,
travel on the same `needs-tests` scope through validator to builder.

Fix code or use a justified site-specific `//nolint:<linter> // <reason>`.
There is no generic baseline. Read the dropped return value in
`test/integration/dolt_config_test.go` and trace workspace2's `env` versus
`bdEnv` before deleting an assignment: whether Phase3 is weakened is still
UNKNOWN. The fix owner preserves the test's intended proof and escalates an
unsettled semantic boundary rather than making it silently weaker.

Each fix shows its affected tag's full nogo command clean and actual touched
test PASS results in the proper tagged tier, including tests outside the
smoke subset. A skip, omitted source or unmatched filter is not a pass.
Ordinary review, source/resource ratchets and zero complexity growth against
the pinned merge base apply. No feature edits the complexity baseline.

Thousands of findings or an impractical directory come back to the architect
with measurements. The ruling labels the path-exclusion/shrink fallback a
PROPOSAL; this plan grants no automatic exclusion or new baseline facility.
No guessed cost or materiality threshold is introduced.

## Third stage: one gate-flip PR per tag

Integration flips first; acceptance follows it. PM creates one `needs-tests`
bead for each flip when its tag's fixes are actually on main. Its Build scope
includes implementation, so no second ready-to-build bead duplicates it.
A closed build bead alone is not a fix landing witness.

Each flip must meet the architect's complete contract:

1. The validator authors the config-reachability guard beside
   `TestLintAndVetRunAsNogoInBazel`. It reads the lane `--config` arguments in
   bazel.yml and review-formulas.yml, follows the .bazelrc aliases, and rejects
   `--norun_validations` in every reached config for each tag flipped so far.
   Show actual RED with the line present and GREEN with it removed. No
   exception list for a flipped tag; race-only release-gate command arguments
   remain a separate condition.
2. Delete only the intended `test:<tag> --norun_validations` line; update its
   temporary-debt comment, the stale `and validations` wording, and TESTING.md's
   lint clause to name the tagged lanes. The tag's full nogo build is clean.
3. Run the tag's actual gating lanes. Record Elapsed time and Critical Path
   beside the last green main run of each same lane, with exact CI run/artifact
   links and matching revisions. `ci-analytics-integration-packages-1` is the
   named integration-packages artifact; other lanes use their own matching
   artifacts. Record a cold first run and a run after a one-package change,
   with cache state stated. These measurements happen on the flip PR before
   merge, not on a PM plan or a nogo-only probe.
4. Compare action keys by the parity-test method and state any one-time cache
   re-execution before it happens. Do not assume the flag is key-neutral.
   Send any material integration-packages movement to mayor with the measured
   numbers before merge. No threshold is invented in this plan.
5. Required checks, active hooks, BUILD sync when applicable, actual named
   owned-test PASS evidence and zero complexity growth against the pinned
   gate base accompany normal review/deploy. No baseline edit or gate waiver.

Pre-commit and `make lint` keep their default configuration. No extra lint
job, analyzer, baseline mechanism or unit-lane variant stanza is introduced.
The separate race-configuration problem is not repaired by this rollout.

## Return and completion

PM publishes this plan on its own docs branch, verifies exact remote SHA and
scoped-clean tracked artifact, and routes each child with `--nudge`. The work
record stays OPEN as an unassigned, unrouted `parent-record`, with needs-pm
and claim stamps removed in the same release. It is not closed to imply the
rollout is done while measurement/fix/flip work is outstanding.

After the three reports, the coverage owner restores this SAME record to PM
intake and slings/notifies PM with the complete packet, preserving any active
claim. PM reads the live phase and measurements, creates the real fix groups
and preserves the two later flip gates. A partial probe returns its explicit
gap rather than asserting a clean queue or releasing held work.

Priority remains P3 behind approved Windows work. Each child keeps its true
origin chain through this work record and `ga-dluj8u23`; there is no invented
operator/Windows bypass. No external tracker skill is installed, so tracker
import is a no-op and no sync manifest changes. The earlier ten PM hook items
retain their own source prerequisites.

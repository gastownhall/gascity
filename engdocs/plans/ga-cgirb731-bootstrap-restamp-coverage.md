# Characterize bootstrap project identity restamping

Work item: ga-cgirb731, P3. Source: passed review ga-0aszgjh5 of
ga-61pa5gih.11, related to issue #9522. This is one existing bead for test
coverage and the event-source comment. Preserve its original description.

A verified-empty first-start bootstrap can replace bd's newly minted
database project ID with the requested canonical ID. The existing end-to-end
owners cover first-start success and ordinary mismatch refusal, but do not
pin the restamp event or each false branch condition. The event payload
comment also omits the already emitted source `bootstrap_restamp`.

## Baselines and ordering guard

Reviewed implementation/provenance:
`e40ee37fcadf10b99256807807a4430285fc3b07`, branch
`builder/ga-61pa5gih.11`, review ga-0aszgjh5 PASS, existing deploy
ga-dq5kfc4g. PM read this source without changing the branch.

PM intake main is `20dfdcfb68ef307b35eebd161492edb78b453975`.
It has `ensureManagedDoltProjectIDAtTarget` with the old signature, no
`bootstrapped` parameter or `restampBootstrappedDatabaseProjectID`, and no
`cmd/gc/init_hosted_dolt_first_start_integration_test.go`. It cannot serve
as an implementation baseline for a test of the new branch.

Before test authoring or builder execution, fetch main and verify all of:
the restamp helper and the bootstrapped compound branch in
`cmd/gc/dolt_project_id.go`; the first-start integration owner file; and
the event payload/comment in `internal/api/event_payloads.go`. Read the
merged source and record its exact SHA as the execution baseline before
branching. If the merged behavior changed, return the concrete differences
to PM rather than testing a stale reviewed shape. A deploy closure or
review PASS is not an actual-main witness. Do not copy the implementation
from the reviewed branch onto this plan or use that branch as the base.

The same bead carries a same-store blocks edge to existing deploy
ga-dq5kfc4g and a mayor hold. The mayor owns the exit: verify fresh main
with those source witnesses, record SHA/locations, clear hold and
needs-mayor, then route this same needs-tests bead to gascity/validator.
If the deploy closes without landing, retain the hold and resolve the
landing; never rewrite an upstream blocked outcome to fabricate readiness.

## Product scope decisions

The optional populated-store Go guard is declined in this follow-up. The
reviewed shell path already serializes and freshly verifies empty-store
initialization, and the review established no failing supported flow.
Adding a second SQL refusal would change behavior beyond the missing
characterization and source comment. This decision does not establish that
direct misuse of `--bootstrapped` is safe: the Go side still trusts the
assertion and can replace a foreign stamp if misused. No test in this scope
promises independent Go-side empty-store validation.

The timing observation is informational. An approximately 32-second shared
run and approximately 9-second isolated run do not establish sustained
slow work. Leave solo-target membership, shards, budgets, timeouts and
resource ceilings alone; do not add a wall-time assertion or rerun a timing
campaign here. The passed foundation review and deployment remain unblocked
by this P3 follow-up.

## Build:

Add focused real-Dolt characterization beside the existing project identity
composition/recorder tests in `cmd/gc/dolt_project_id_test.go`. Exercise the
real `ensureManagedDoltProjectIDAtTarget(..., bootstrapped=true)` path with
the existing typed event recorder and helpers. Reuse one owned server
fixture across the cases where practical; isolate/reset test-owned logical
databases and filesystem fixtures. Do not create a new process harness,
production interface or E2E stack.

Keep all restamp/reconciliation behavior and the verified-empty shell
classification unchanged. Correct the `ProjectIdentityStampedPayload`
comment in `internal/api/event_payloads.go` to include
`bootstrap_restamp` alongside its four existing sources. The payload
fields and wire type remain unchanged. If tests discover a behavior defect,
return its reproduction to PM/architect rather than expanding this scope.

Correct production code is expected to pass the new characterization.
The required RED is controlled temporary mutation evidence, not a deliberate
failure against correct behavior or a requirement to rewrite production.

## Acceptance criteria

1. Positive fixture: canonical L1 identity and L2 metadata agree on one
   synthetic ID, and L3 holds a different synthetic bd-minted ID. With
   bootstrapped=true, the real entry point succeeds, leaves all three
   identities canonical, and emits exactly one
   `events.ProjectIdentityStamped` record with typed
   `ProjectIdentityStampedPayload`: Source=`bootstrap_restamp`,
   Layer=`L3`, OldID=the original L3 ID, NewID=the canonical ID. Assert
   the expected scope/envelope using the existing recorder contract.
   Unrelated fixture state is unchanged; setup/pre-seeding events cannot
   satisfy the one event from the call under test.
2. Missing canonical identity fixture: L1 is absent, while L2 and L3
   agree on a legacy ID. With bootstrapped=true there is no restamp,
   no `bootstrap_restamp` event and no L3 replacement. Preserve normal
   reconciliation: it may create L1 from the existing agreed identity,
   emitting the existing `migrated_from_metadata` L1 event. Assert that
   normal result explicitly rather than imposing a false no-write rule
   on the whole call.
3. Missing L3 row fixture: L1 and L2 agree on a canonical ID and the
   existing metadata table has no `_project_id` row. With
   bootstrapped=true there is no restamp event. Normal reconciliation
   seeds L3 with the canonical ID and emits the existing
   `cache_repair` L3 event with empty OldID. Assert the exact resulting
   event set and identity state; do not confuse allowed initial seeding
   with a forbidden replacement of an existing stamp.
4. Already matching fixture: L1, L2 and L3 all hold the same canonical
   ID. With bootstrapped=true there is no event, no change to the
   identity layers or unrelated store state, and update flags remain
   false. Each negative case must actually reach the real entry point
   with the stated setup; a skipped test or an early fixture error is
   not branch coverage. Preserve existing non-bootstrapped mismatch
   refusal without mutation.
5. Capture controlled RED evidence for an omitted/incorrect/duplicated
   restamp event and for loosening each of the three negative guards
   (identityOK, existing L3 row and unequal IDs). Each mutation must make
   its corresponding named characterization fail. Restore every
   mutation; final correct-source characterization passes, with exact
   named/subcase output. Keep mutation diffs and invocation/log references,
   and commit no mutation or production behavior change. Test authoring
   may complete the coverage repair; a separate implementation stage is
   only the same bead's workflow, never a duplicate build task.
6. The payload comment lists generated, migrated_from_metadata,
   migrated_from_database, cache_repair and bootstrap_restamp. No new
   source value, struct field, event registry entry, schema enum or
   generated-client edit is introduced by this comment correction.
   Follow `internal/api/AGENTS.md`, API control-plane and Huma guidance;
   use existing typed event payloads rather than hand-written wire JSON.
7. Evidence uses Bazel. The existing real-Dolt helper skips in the fast
   lane, so run the new named cases with `--config=integration` against
   `//cmd/gc:gc_test`, the chosen exact `--test_filter`,
   `--test_sharding_strategy=disabled`,
   `--test_env=GO_TEST_WRAP_TESTV=1` and `--test_output=all`.
   Check actual named PASS/FAIL lines with unanchored text-mode matching;
   zero exit with no match or skips is not proof. Record final owner
   names and verify BUILD includes their source. Run the three unchanged
   first-start owners in the integration tier, including derived/explicit
   identity cases: KeepsRequestedProjectIdentity,
   AcceptsExistingMatchingIdentity and RejectsMismatchWithoutStoreMutation
   (their merged names must be verified). Run the matching integration
   package gate `bazel test --config=integration //test:integration_packages`,
   a default-config `bazel build //cmd/gc:gc_test` for nogo, and
   `make check`. Run `make bazel-sync` for changed files/imports and
   retain `make check-hooks`, staged pre-commit and normal pre-push evidence.
8. Because the comment touches `internal/api/`, retain the required
   `make dashboard-check` evidence and a local dashboard preview/serve
   check with its process cleaned up. Follow the owning guide for
   schema/client drift verification; no generator output is hand-edited.
   State exactly which checks ran. No production API or dashboard
   behavior is added by this work.
9. Use test-owned temporary filesystem data and logical databases only.
   Reuse the existing Dolt fixture, pool and recorder; add no
   os.Setenv, exec.Command or time.Sleep sites, listeners, tmux
   resources, live-city/cluster mutations or new process infrastructure.
   Do not raise resource baselines, alter policy, reduce coverage/shards,
   skip new cases, retry a deterministic failure into green or change
   solo membership to admit this scope. Keep full failure evidence.
10. Complexity has zero growth against the execution gate's pinned base.
    If that base is green, the canonical merge's complexity check must
    pass. Otherwise capture check output at base and merge with no worse
    merge row, plus a measured
    `COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff` with no
    new, regressed or deleted-still-existing function lines. Judge
    measured output rather than exit zero; outside a gate use the merge
    base with the target. Never edit `engdocs/complexity-baseline.json`.
11. Keep this same bead through validator -> builder as required by its
    workflow. Preserve the original description and append this complete
    Build/criteria/guard in notes as well as acceptance_criteria.
    Public delivery says `Refs #9522`, not `Closes #9522`; the umbrella
    remains open. Identify reviewed provenance, actual execution baseline,
    final commit, real-Dolt integration proof and known guard limitation.
    Do not reopen the passed foundation review or make this follow-up its
    blocker.

## PM delivery boundary

PM supplies requirements and the published plan, not tests or implementation.
Plan checks do not satisfy the future real-Dolt, mutation, dashboard preview
or baseline criteria. Publication, hold and mail receipts are appended to
ga-cgirb731 after verification.

# Stabilize the Python fallback passthrough proof

Work bead: `ga-dlbcnlpw`. Source tracker: `ga-vkhfnj`. Baseline:
`3c50c8bcfa9beca26eb6797de7509611ee2657eb`.

The existing passthrough test asserts exit code 3 and both output streams, but
shares a helper that invokes `run_bounded 1`. Under contention the one-second
input expires before that unrelated contract can be observed. The repair
separates the non-timeout test's allowance from the timeout-specific cases.

## Evidence and classification

The historical MPR log for #4866, run `20260815T131429Z`, was opened at
`fix-executor.stderr.txt:641–645`: the named test failed with exit 124 rather
than 3; its package took 86.081 seconds. This is a recorded failure, not a new
PM reproduction. Current source still shares the one-second helper input.
Closed `ga-mudj9g` was consolidated into the existing open condition tracker;
it is not an independent fix. #5454 stabilized the SIGTERM sibling, not this
passthrough scenario. The tracker's current promotion note names this test
and this sole fix bead.

This is a test-fixture scenario correction. The passthrough case is not
asserting a timeout duration. The SIGTERM and SIGKILL cases do assert timeout
behavior, so their explicit one-second inputs and assertions remain fixed.
No production watchdog, outer suite timeout or runtime script changes.

## One scope, same bead

Route the existing bead `ready-to-build` to builder through the existing
`mol-build-from-spec` non-TDD formula; do not create a second
test/build pair or another tracker. No new test-authoring step is needed:
the existing test already asserts the desired output/status contract.
The fix is stamped `gc.fixes_tracker=ga-vkhfnj` on this same bead, as the
trackable fix described by the mayor's promotion.

Build: let the passthrough case select a generous explicit non-timeout input
(the mayor suggested 30 seconds), through the allowed helper parameter or
variant. Preserve the existing helper's one-second behavior for the timeout
callers, their bodies, the forced Python fallback and PATH isolation. Preserve
the passthrough child script and both output assertions. The full Build and
acceptance contract is appended to the work bead.

## Acceptance and evidence

1. Five actual executions of the passthrough proof show named PASS, no SKIP,
   FAIL or retry-masked failure. Exit 3 and both stream assertions remain.
2. Both timeout-path tests show real named PASS with unchanged inputs and
   bodies: `TestRunBoundedPython3FallbackSendsSigtermBeforeKill` and
   `TestRunBoundedPython3FallbackEscalatesToSigkillAfterGrace`. Their readiness,
   retries, exit 124 and elapsed checks are preserved.
3. The repeated proof is exercised in a comparable whole-suite/contention
   shape. Record runner, OS, architecture and executor/load context. An idle
   isolated pass is diagnostic evidence only. If only a different environment
   is available, record that gap rather than claim loaded-host acceptance.
4. Bazel is authoritative. The root's legacy Go-native command expresses the
   required contention/repetition shape, not an exemption from AGENTS.md.
   A focused diagnostic uses the real target, anchored name, disabled
   sharding, five separate runs, verbose output and disabled result cache as
   TESTING.md permits for timing checks. Inspect five actual name lines.
5. A whole-suite candidate, verified against local Bazel help, repeats only
   the affected six-sharded target while keeping competing tests active:

   ```sh
   bazel test //... \
     --runs_per_test='^//examples/bd/dolt:dolt_test$@5' \
     --nocache_test_results --flaky_test_attempts=1 \
     --test_env=GO_TEST_WRAP_TESTV=1 --test_output=all
   ```

   This is a proposed bounded validation shape, not proof of a particular
   host's load. Never apply a narrow global filter that removes the competing
   tests. Do not create unbounded stress, change host configuration or claim
   remote execution reproduced the historical host without evidence.
6. Existing package/default-config checks and `make check` pass. No invented
   new RED result: keep historical and fresh results distinct. A base run
   that does not reproduce a flake is inconclusive, not proof of causation.
7. Source-resource counts and test targets do not grow; no ledger/policy or
   baseline edit. Complexity means zero growth against the pinned base under
   the shared rule. A stale-baseline exit alone is not the criterion.

## Handoff and completion

PM commits and pushes this plan on its dedicated branch, verifies the exact
remote SHA and scoped clean path, then relabels/slings this same fix bead and
releases the PM claim. The builder implements the existing-test repair and
carries the fix stamp, exact head and evidence through normal review/deploy.
The PM phase does not close the fix bead or claim a native/runtime result.

`ga-vkhfnj` remains an unrouted condition record and stays open for its wider
conditions. Neither a built patch nor this one partial stabilization is a
reason to close it. No new dependency is added that would make this fix wait
on the condition it is intended to repair. This work adds no blocker to the
Windows, k8s or contributor-reply chains.

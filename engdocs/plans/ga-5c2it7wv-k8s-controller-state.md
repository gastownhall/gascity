# In-cluster controller staging and persistent city state

Work bead: ga-5c2it7wv (S1, bug, P1). Architecture: ga-61pa5gih.5.
Public context: [Refs #9522](https://github.com/gastownhall/gascity/issues/9522),
never Closes. Pinned PM base: `0d4388bcb772fbe05abd3c1fefde48ca2ce17569`.

Deploy must initialize a fresh in-cluster city without importing the host's
runtime or ledger state, then preserve that city's identity and ledger across
pod recreation. The architecture's S1 contract is the implementation boundary.
Reuse this existing bug as the single test-first scope: validator then builder
on the same bead. PM completion means a published plan and verified handoff;
the bug stays open for implementation.

## Evidence and ownership

At the pinned base, `gc-controller-k8s deploy` copies the host city directly
into `/city`, while `Dockerfile.controller` tries to initialize that same
destination from `/tmp/city-src`. A fresh copied city is already initialized
for the purpose of `gc init --from`; a host-initialized source brings absolute
ownership-journal paths that correctly fail the drift guard. The existing
manifest uses emptyDir for `/city`. The architect measured those startup
failures at `c2027dae0ac5`; the partial-copy startup race is code-reading
evidence, not a measured failure. This plan has not run a new cluster.

Architecture already fixes the solution: a separate stage and completion
fence; a new instance initialized once with an explicit name; a persistent
claim; and a startup path that needs no operator signal when state exists.
Keep `gc init`, scope-ownership validation, the provider, API, and agent pods
outside S1. Preserve tini as PID 1 and `exec gc start --foreground`.

PM contributor decision: S1 proceeds without adding an edge to ga-1rvfjlfb.
Read-only inspection at intake found #7306 still open at
`09f32edc0e146c7d4d0481f12d1bd4434b8b5c3c` and #7568 still open at
`e726c6291ee9055e35a1f74f0722daeae40e9f3d`. The latter adds optional agent
identity env entries and a neighboring script test; it does not own the
city-volume/staging region. This follows the architect's explicit plan-level
choice for independently owned S1-S4, without waiving the existing landing
guard or changing any of its other edges. Do not edit, comment on, or take
over either contributor PR. Re-read their status/diffs and landed source
before work. Whichever lands second rebases; preserve their optional identity
env entries and `TestControllerScriptDeployPassesOptionalAgentPodIdentity`.
If overlapping hunks change the contract, stop and return the conflict to PM
and architecture rather than guessing. S5 retains its contributor prerequisite.

Related scopes remain separate: ga-61pa5gih.12 owns `sync_creds`,
ga-61pa5gih.7 owns shipped manifests/apply ordering, ga-61pa5gih.13 owns adapter
copy waste. S2 ga-3r60ly1e depends on S1; S3 ga-1oa1edx4 follows S2;
S4 ga-2x2y0z25 owns the combined live proof. Preserve those existing edges.
The reviewed example-city change ga-4ccf48v7 is not assumed landed: use its
host-initialized source shape as the stream regression fixture, and preserve
its eventual example/config work. Regenerate BUILD files after rebasing.

## Acceptance and Build

C1. Build the archive on the host and extract it into a stage outside `/city`,
on the pod's writable `/tmp` volume. Match `initFromSkip`: exclude the
top-level `.gc`, every `.beads` path component, and files ending `_test.go`;
retain nested `.gc` and ordinary definition files. The root body names the
first two exclusions; the third follows its explicit requirement to mirror
`initFromSkip`, confirmed at the pinned base. Correct initialization still
applies its own exclusions. No `kubectl cp` into `/city` remains. Write the
completion fence last, outside the stage so it is never copied by init.
An incomplete/failed transfer must not expose a completed stage. The entrypoint
waits on that fence, never on the early appearance of city.toml.

C2. The initialization decision is exactly whether `/city/.gc` exists.
Absent: invoke `gc init --from <stage> <city> --no-start
--skip-provider-readiness --name <name>` into a destination that does not hold
city.toml. An init failure exits nonzero without starting. Present: no init,
no stage/fence/start-signal wait, and final `exec gc start --foreground <city>`.
Never delete `.gc`, reinitialize automatically, weaken the path-drift guard,
or pass `--remote-stage` or `--preserve-existing`.

C3. Replace only the city emptyDir with a ReadWriteOnce PVC. Deploy gets the
claim and creates it only when absent; never applies over, resizes, or deletes
an existing claim. Claim name, size, and storageClassName are env-overridable;
default size is 1Gi. Stop and repeated deploy preserve it. The operator's
kubeconfig creates the claim; leave controller-rbac.yaml unchanged. Claim
errors remain visible. The controller pod mounts the claim at `/city` with
its existing uid/gid/fsGroup 1001, non-root enforcement, read-only root
filesystem, capability drop, writable tmp/home, and RuntimeDefault seccomp.

C4. Immediately after the container runs, deploy probes for `/city/.gc`.
Existing state skips archive/fence setup and prints the architecture's exact
operator message: `existing city state on /city; definition changes are not
applied; delete the PVC to re-initialize`. Startup itself remains independent
of this probe. The fresh path may retain `.gc-init-done`/`.gc-start` until S2
removes their only consumer. Test both paths and preserve the current fresh
bootstrap ordering; do not remove S2's seven bootstrap tests in S1.

C5. Resolve host config and its workspace name before creating a pod, using
the existing config-resolution behavior and fallback to the host directory's
basename. A resolution failure creates no pod. Hoist the existing extraction
so S2 can reuse it. Pass the name through an env key that gc itself does not
consume; `GC_CONTROLLER_CITY_NAME` had no existing reader at PM intake, and
the builder must recheck. The entrypoint receives the name, never parses TOML,
and supplies `--name`, preserving the definition's name and derived identity.
Do not copy the host's ledger. The result is a new instance of the definition;
the host controller for that city must be stopped first.

C6. Move the entrypoint into a script under contrib/k8s, copied by the
Dockerfile and called by its one-line CMD. Retain tini ENTRYPOINT and final
exec behavior. City/stage/fence paths have production defaults and env
overrides for hermetic tests. Emit stable, distinct fresh/existing path lines;
pin their literal strings in tests and give them to S4 for harness use.
Document the explicit recovery: an interrupted first init can leave `.gc`,
which the next start treats as existing state and fails loudly; deleting the
PVC is the deliberate reinitialization path and destroys that instance's
retained state. A deploy does not apply definition changes to existing state.

C7. Preserve `GC_SESSION`, `GC_BEADS`, `GC_EVENTS`, `GC_MAIL`, existing
`GC_K8S_*`, and `sync_creds` behavior in S1. Keep partial canonical Dolt target
rejection and existing numeric controller identity/writable-home guarantees.
The runtime remains a bare Pod with restartPolicy Never; S1 promises state
survival when it is recreated, not automatic recreation after a node drain.
Hosted Dolt inputs/provider choice and removal of `init_controller_beads`
belong to S2; API/readiness to S3. External host rig paths, split in-cluster
storage, supervisor registration, and the independent host-orchestrated
deployment guide are outside this scope.

Build: implement C1-C7 in gc-controller-k8s, Dockerfile.controller, the new
entrypoint and repository-owned tests using existing script seams. Generate
the claim with the current jq manifest pattern or a checked-in YAML as the
architecture permits; if choosing YAML, update the hardened-runbook pointer.
No new production Go surface, config field, provider interface, or test bridge.
Preserve the original architectural contract in the bead description.

## Test-first proof

The validator authors meaningful named regressions, observes RED on current
main, and hands this same bug to the builder. Proposed test names from the
architecture are the evidence map, not permission to claim a filtered pass
without seeing the test run:

| Test | Required observation |
| --- | --- |
| TestControllerScriptStagesOutsideCityAndExcludesRuntimeState | Actual streamed tar lists include city.toml, nested `.gc`, and ordinary files, exclude host top-level `.gc`, any `.beads`, and `_test.go`; extraction outside city; fence last; no cp into city |
| TestControllerScriptDeploySkipsStagingWhenCityStateExists | No stage, fence, claim deletion, or init wait; exact existing-state message |
| TestControllerScriptDeployCreatesCityClaimOnceAndNeverDeletesIt | Absent/create once, existing/no create or apply, stop/redeploy preserve, requested overrides, PVC mount replaces city emptyDir |
| TestControllerScriptDeployPassesResolvedWorkspaceName | Workspace name and basename fallback passed to pod; config failure before pod creation |
| TestControllerEntrypointInitsFromStageOutsideCity | Stub sees an uninitialized destination and exact approved init arguments, including explicit name |
| TestControllerEntrypointWaitsForFenceNotForCityToml | A partial stage containing city.toml never calls gc before the fence |
| TestControllerEntrypointSkipsInitWhenCityStateExists | Existing `.gc` starts directly with no operator signal or stage requirement |
| TestControllerEntrypointFreshPathInitsThenStarts | Successful init precedes start; failed init exits nonzero with no start |
| TestControllerEntrypointDoesNotParseToml | Name comes only from the provided env input |

Exercise the actual entrypoint locally against a stub gc, recording argv,
destination state and exit results, not just Dockerfile string matching.
Update existing fake kubectl gate responses and contradicted signal-order
assertions while keeping `TestControllerScriptDeployRejectsPartialCanonicalDoltTarget`
and `TestControllerScriptDeployRunsAsBakedGcagentUIDWithWritableHome` passing.
The scripts container-tool security test still validates the controller image.
Reuse helpers without new Go sleep/process sites; any unavoidable source-level
resource-policy change requires TESTING.md's exact census regeneration and
staged-diff council, not a hand-edited ceiling. Use sentinels only; no live
secrets, OperatorEnv values, host ledger mutations, or shared-cluster cleanup.

Run `bazel test //internal/runtime/k8s:k8s_test`, with verbose output for
filtered evidence and a visible `--- PASS: <Name>` for each named case;
run the scripts container-tool security coverage, bazel-sync, active staged
pre-commit/check-hooks and make check. Changed behavior gets the matching
integration/acceptance tier under repository instructions. Complexity has zero
growth against the pinned gate base; follow the base/merge comparison when
the baseline is already red and never refresh engdocs/complexity-baseline.json
to hide growth. Re-read TESTING.md and owning instructions before editing.

S1 accepts unit plus local stub proof. S4 owns live E1 fresh deploy, E3 PVC
restart with preserved identity/closed bead, and E5 host-initialized source
without path drift, along with the other slices' ledger/API proofs. Keep
ga-61pa5gih.5 and the mode-B evidence bead open until their actual successors
and landed combined-tree evidence satisfy the architecture. A PM handoff or
closed implementation bead does not prove cluster delivery.

## Handoff

Publish on docs/ga-5c2it7wv-k8s-controller-state. Verify the exact remote SHA,
tracked/present plan and clean scope, then relabel this same open bug from
needs-pm to needs-tests, explicitly sling/nudge gascity/validator, release the
PM claim, and verify its own work-query visibility. Include the unchanged
architectural body, Build scope, gate evidence and no-new-contributor-edge
decision in notes. Notify the validator, architect and mayor with verified
gc-mail receipts. Never close the content bug or the stale unrelated formula
step as a substitute for this handoff.

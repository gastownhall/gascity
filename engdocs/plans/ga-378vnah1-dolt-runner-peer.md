# Preserve the beads runner's Dolt access in PR #10056

Work item: ga-378vnah1, P2. Design: ga-1s0osmz7, architecture amendment
2026-12-16, following mayor gcg-34018305. Existing PR: gastownhall/gascity#10056.
This is one bounded amendment on one bead through tests and implementation.

## User outcome and decision

An operator applying the shipped policy must retain the supported exec beads
provider's access to Dolt. The runner pod is that provider's SQL client and
carries `gc/component=beads-runner`; the original two-peer policy excludes it.
Accept the architect's three-peer amendment. Keep the controller peer and
existing default-on decision. This changes selectors and shape tests; live
network enforcement remains scope F and is not authorized here.

## Exact source and publication

Build base: `fork/deploy/ga-65x4gm7i-gate` at `158bd652bf57fb27d7fd901e7684387073658e34`,
independently fetched and matched to the OPEN PR's GitHub head. Preserve all
three original PR commits, their order and content. An actual newer PR head
must be fetched and identified before starting; a source-label or contract
mismatch returns to PM/architect, rather than silently choosing main.

Deliver one additional amendment commit above the accepted PR head, containing
only `internal/runtime/k8s/dolt_networkpolicy_test.go` and
`contrib/k8s/dolt-networkpolicy.yaml`. Real assertion RED evidence must precede
the manifest change and remain retrievable separately from the final candidate.
The final delivery shape does not authorize losing RED evidence, faking TDD
fields, changing the original three commits or bypassing a workflow refusal.
A workflow that cannot satisfy both requirements returns the precise conflict.

The deployment interlock is `existing-pr-10056:mayor-pushes-the-reviewed-sha-to-quad341/gascity/deploy/ga-65x4gm7i-gate-then-scoped-regate`.
This is an established existing-PR marker, not a Git ref or landing claim.
Validator and builder publish nothing. Review the corrected local candidate;
only the mayor fast-forwards the reviewed SHA onto the SAME fork PR branch.
No second PR, origin/main push, force push or rig-agent merge is authorized.
After publication, a scoped deployer re-gate verifies the new exact head,
regenerates the existing gate report and corrects the PR body. Old-head gate
PASS/clearance does not approve the amendment. Any later review/deploy record
must carry the same existing-PR publication limit.

## One test-first scope

The same bead goes `needs-tests` to validator, then `ready-to-build` to builder.
No parallel implementation bead is created. Validator changes only the test
file on the exact fork base and records compiling assertion RED in
`TestDoltNetworkPolicy/peers` (two peers, want three) and
`TestDoltNetworkPolicy/sources/beads-runner` (zero matches, want one), before
any manifest edit. Preserve strict readers, helpers, destination, object and
ingress checks. Test-only preparation is not a green implementation or a
shipping artifact. Preserve actual RED commit/branch/bundle evidence locally;
normal failing-test commit/publication policy still applies.

RED execution is limited to the focused `//internal/runtime/k8s:k8s_test`
target with filter `^TestDoltNetworkPolicy$`, sharding disabled and named
verbose output, through the normal `isolated-test-run.sh --rbe` path with
`--config=remote-exec --noremote_local_fallback --config=ci`. Verify actual
remote execution. No full local `make check` or `//...` preflight belongs to
this RED phase. A remote/source/toolchain/admission refusal stops and returns
the exact evidence to PM; it cannot count as an assertion failure or authorize
local fallback, a repin or a policy change.

Mayor execution ruling `gcg-34111489` voids the validator's interrupted full
local run across the December 16 host freeze. It provides neither RED, GREEN
nor baseline evidence. Its owner must confirm the old driver/actions ended
before a fresh run and preserve the logs as VOID. Broader package, nogo,
`make check`, mutation, review and deploy checks below remain required for
GREEN and later stages, using the normal remote path. A future full local
run additionally requires at least 45 GiB available on `/` and unexhausted
swap under that ruling, plus every stricter ordinary admission/floor; this
plan grants no present local-run permission or host/cgroup change.

After real RED, validator returns this same open bead and its exact local
RED commit/branch/bundle evidence to PM with `needs-pm`, removing `needs-tests`,
using a normal raw `gc sling gascity/pm` with `--no-formula --nudge`, verified
context mail and claim release. This is a coordination checkpoint on one scope,
not a second implementation bead. PM owns the fork-path build cook requested
by the architect: preserve `base_ref`, `base_branch`, `target`, the base SHA
and `gc.deploy_ref`, and explicitly cook `mol-tdd-build` with
`base_branch=fork/deploy/ga-65x4gm7i-gate`, `commit_scope=fix`, and `--nudge`.
Verify the rendered workspace/submit contracts before the builder intake is
restored: recorded fork base, retained RED and a local-only existing-PR source
handoff. Default source, publication or duplicate-PR instructions cannot
override this scope. A genuine contract conflict returns before publication.
Normal weekly budget and round caps remain; P2 gets no bypass or priority lift.

## Measurable acceptance

1. Strict decode still accepts exactly one NetworkPolicy. Its single ingress
   rule has exactly three podSelector-only, single-key peers, each once:
   `app=gc-agent`, `app=gc-controller`, `gc/component=beads-runner`. No
   namespaceSelector, ipBlock, matchExpressions, extra peer or port; retain
   Ingress and TCP 3307.
2. `sources` reads and pins the shipped runner's `gc/component=beads-runner`
   label, failing at the parent test with the script name if absent. Rename
   legacy-runner to beads-runner and require one match. Add managed-by-only
   requiring zero; all other source, destination and ingress expectations stay.
   Require named PASS for peers, agent, controller, beads-runner, mcp-mail,
   managed-by-only, unlabelled, unrelated and object-metadata-only. Filtered
   success without named execution, owned skips and compile failures do not count.
3. The manifest header accurately names all three clients. Explain that agents
   connect directly, exec-provider controller calls run in the runner, and the
   runner has no credential path. Keep CNI/pod-label caveats, say any allowed
   label, and say the runner peer goes when server accounts make it unusable.
   No stale exclusion claim, bead IDs or claimed live isolation in the header.
4. Final amendment diff against the identified fork base contains exactly the
   two named files. No production Go, helper, BUILD, runner/controller script,
   release-gate or baseline changes. Normal conventional commit includes
   `Refs #9522`, never `Closes`, and a truthful work-bead citation.
5. Required temporary mutations produce assertion failures, are reverted and
   never ship: remove runner peer (peers and beads-runner); replace it with
   managed-by (peer set and managed-by-only); add namespaceSelector inside the
   runner peer; add a fourth namespace-only peer; change the runner script's
   label (fatal source pin before subtests). Re-run applicable original scope-B
   mutations: empty/remove from, namespaceSelector, alternate port/protocol,
   added Egress policy type, renamed agent label and wrong destination. Retain
   named failure logs and final GREEN.
6. Bazel-only validation: focused named `TestDoltNetworkPolicy` with verbose
   log, full `//internal/runtime/k8s/...`, default-config nogo and `make check`,
   active hooks and relevant unchanged policy coverage. No new process/server/
   sleep/listener resources, resource ceiling or policy growth. Complexity is
   zero growth against the pinned base, judged from actual base/merge and
   measured diff output under the full rule; never edit the baseline.

## Follow-through and limits

The architect's amendment supersedes the original two-client assumption in B;
it does not authorize other architecture changes. Credential scope A removes
the runner peer and restores its zero-match expectation when the runner has no
credential path. Keep this explicit exit criterion on ga-0dww4rq4. Authentication,
TLS, egress, opt-in policy choice and owned-cluster/CNI/probe/port-forward proof
are outside this amendment. A fourth shipped excluded client, changed/missing
runner discriminator, third file or second package returns to architect.

Publication must also update
`release-gates/ga-65x4gm7i-dolt-network-policy-gate.md` and the PR body's source
list, stale legacy-runner exclusion and test names. Those are deployer-owned
publication work after the reviewed candidate, not extra implementation files.
MPR reruns on the actual new head; normal CI, exact-head clearance and
mayor/MPR merge authority remain. Scheduled Container Scan/kind smoke red is
not automatically attributable from its workflow name: any gate failure still
needs its own actual evidence and normal protocol.

At intake no test, code change, corrected source, review PASS, new publication
or admission is claimed. The builder's known 80/80 weekly budget remains a
normal deferral condition; do not start another scope or transfer a P0 lever.

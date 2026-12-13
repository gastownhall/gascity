# In-city rig task-store staging: current-main disposition

Operator goal: `ga-7h8vbxl4`. Governing design: the parent's
`ARCHITECT RULING 2026-12-13` and its errata, notified in `gcg-30846977`.
Source pin: `6ef35bae4953b4247561154f6198bc00d23d54f3`.

Main provides the staging mechanism by a different design. The remaining
product requirement is observed proof that a worker below an in-city rig
root starts and completes work on that rig's existing ledger. The goal
stays open until that evidence exists. This disposition includes source
reading and the builder's reported refresh failure; it includes no test,
pod, cluster or live-ledger result.

This addendum governs conflicting requirements in the earlier admission
plan at `90a02895f4d9978aaf1e7db3b3bd3361a2e35083`, branch
`docs/ga-7h8vbxl4-rig-store-admission`. Earlier plans, reviewed commits and
test evidence remain historical artifacts.

## Scope disposition

| Scope | Disposition | Owner and next action |
| --- | --- | --- |
| B1 `ga-7qv5ypvf` | Superseded; no rework build | Keep the old blocked/unlanded work record and reviewed commit as history. |
| B2 `ga-b73hj5y6` | Closed as superseded/abandoned, 2026-12-13T00:40:17Z | Validator retires its specific unstarted wrapper `ga-5jvbl3xm`; no tests or builder handoff. |
| Deploy `ga-1rm21d6z` | Closed by mayor as superseded after B2 | Keep its historical review/deploy references. |
| A1 `ga-02og30hs` | Retained against current main | PM qualifies the harness and procedure; direct operator authorization precedes execution on this same bead. |
| CH-1/CH-2 `ga-6rgmgmrm` | Funded P3 characterization scope; admission classification pending | Mayor resolves the machinery-budget condition before builder admission; no production change. |

B2 was closed before notifying mayor that the old deploy could be
superseded. A1's two obsolete `blocks` edges to B1 and B2 were removed under
the new ruling. Its parent provenance and architecture-related links remain.
The original B1 work is not reclassified as shipped. Mayor requires retaining
`builder/ga-7qv5ypvf` and `feat/ga-7qv5ypvf-store-projection-tests` until the
plan closes. Only the former contains reviewed commit `ca478d8f2d79`; the
latter's separate test-only tip is `85ef8f2fb92` (errata E1).

## Governing current-main contract

PR #8158 (`d58440a06326`) selects and validates the rig store identity before
a session exists. The metadata `project_id` mirror is required and retained;
the authoritative prefix is projected by normal resolution. The provider
requires the scoped identity, stages the three identity files through
`stageScopedStoreFiles`, and verifies the existing store in the pod. A
verification or staging failure removes the pod. The old create branch,
prefix-removal path and `project_id` pop are retired requirements.

B1 would add a second writer beside that mechanism. Its reported refresh
onto the source pin did not compile because `derivedDatabasePrefix` was
removed. A discarded local compile fixup then exposed three binding-test
failures for missing projected `GC_BEADS_PROJECT_ID` (builder report
`gcg-30831617`). Adding the missing fixture environment would not repair the
old design's conflicting identity contract. No rebase-only refresh or fresh
B1 production scope is planned.

PR #8269 (`0bb1c61a499a`) overlaps Start ordering. Errata E3 limits any
characterization to staging preceding `initBeadsInPod`; it does not permit
an assertion or change to the relative order of rig projection and that
initialization. Existing Start wiring remains the source of truth.

## Remaining runtime acceptance on A1

The topology is the agreed generic in-city case, U14. The workdir must be a
strict descendant of a purpose-built in-city rig root. Cover both an
existing directory and a per-bead descendant absent on the controller,
which the pod entrypoint creates. This city's external rigs are unsuitable
controls for that topology. External-rig scope `ga-61pa5gih.8` and split
storage scope `ga-61pa5gih.15` remain separate.

Use the selected current-main image and record its exact source/image
SHAs and `bd`/Python versions. Capture controls on that same image before
failure injections. Normal resolution supplies the prefix; no operator
prefix workaround is needed and required identity env must remain present.

| Row | Required observation |
| --- | --- |
| A1-01 | Start succeeds, the pod runs and `.gc-workspace-ready` exists for both descendant-workdir variants. |
| A1-02 | In-pod `bd show` of seeded K1 returns its seeded body SHA256 hash. |
| A1-03 | A new in-pod bead has the rig prefix and is independently read from the controller's same rig ledger. |
| A1-04 | That id is absent from the city and second-rig stores, whose counts remain unchanged. |
| A1-05 | The controller reads the worker's completed task as closed on the same rig ledger. |
| A1-06 | Normalized Pod spec differs from the same-image root-shape control only in name and WorkDir-derived fields; the proof adds no env, volume, Secret or argv field. |
| A1-07 | Missing/corrupt metadata or project identity, or a missing/inconsistent metadata `project_id` mirror, is refused at template resolution before any session or pod exists. |
| A1-08 | A severed staging stream errors, removes the created pod and never releases the entrypoint. |
| A1-09 | Void: normal resolution projects the prefix. If the qualified harness can seed a database-prefix mismatch, add a separate negative row proving in-pod refusal and pod removal; otherwise report that optional row UNPROVEN. |
| A1-10 | City-root, rig-root, ineligible explicit-prefix, prebaked and Relaunch controls match the same-image baseline captured before proof mutations. |

Every retained required row needs commands, observed results, true
identifiers and hashes. A void row is not a PASS. Source reading and hermetic
tests do not establish these runtime results.

Before execution, PM must name the operator-owned isolated harness and
execution owner, separate existing city/rig/second-rig stores, seeded beads,
versions, resource/time bounds, exact failure injections and cleanup.
The exact procedure must be reviewable, then directly authorized by the
operator or a mayor relay quoting that authorization. No runtime action is
authorized by this addendum. The same A1 bead later changes to its execution
intake; no second A1 run bead is created.

Evidence belongs under city-root `.gc/artifacts/gascity/ga-02og30hs/`.
Reports exclude credential, file-content and environment dumps. A proof
runner reports defects to PM/architect and does not patch production, move
streams, weaken a guard or widen the staged payload to obtain a pass.

## Bounded kind proposal and preparation handoff

Mayor `gcg-30852097` requests a proposal using the existing bounded kind
pattern from AC7 `ga-aj6ca6wc`, with a purpose-built in-city rig. Proposed
execution and script-preparation owner: `gascity/builder`, on A1 itself.
Preparation may write the durable script and report its hash; it may not
create a cluster, build images, seed stores or execute the proof. PM reviews
the prepared procedure and mayor presents harness qualification plus that
exact run to the operator as one question. There is no run authorization yet.

The preparation deliverable is one complete script in a private, durable
`/var/tmp/gc-a1-ga-02og30hs-<run>/` directory with a `.gc-no-reap` explanation.
Record its absolute path and SHA256, all supporting file hashes, pinned
source/image inputs, executable versions and exact invocation on A1. Any
edit after approval needs a new approval on the changed procedure. Reuse
the existing kind harness's setup/build/load/teardown mechanisms where
appropriate; its advisory probe alone does not cover rig identity.

The proposed script must make these stages reviewable before approval:

1. Refuse existing names/resources rather than adopt them. Use one new
   uniquely named rootless-Podman kind cluster, a dedicated kubeconfig inside
   the run directory on every kind/kubectl call, and no existing context,
   operator login, live-city file or credential. No sudo, firewall, sysctl
   or host-wide Podman changes. Avoid concurrency with the AC7 cluster.
2. Refuse to start below 55 GiB free on `/` or 24 GiB MemAvailable. Bound the
   whole invocation, including cleanup, to 60 minutes; cap each external
   command by the remaining time and reserve time for teardown.
3. Build/load only run-tagged images from the selected source pin, record
   their resulting image digests and in-image `gc`/`bd`/Python versions, and
   create a separate synthetic city with two in-city rigs. Establish three
   distinct existing store identities and seed K1 before Start. Use synthetic
   credentials only. Store roots must not refer to this operational city.
4. Exercise the normal session/provider startup for the present and absent
   descendant-workdir variants. Collect A1-01 through A1-06 and the same-image
   A1-10 controls with independent controller-side ledger reads and counts.
5. Exercise each A1-07 input refusal and A1-08 stream failure through those
   same real entry points. Specify the exact fault injection in the script;
   a missing injection capability is UNPROVEN and returns for disposition.
   A1-09 is void; include the separate database-prefix negative only if the
   harness can construct it without changing production behavior.
6. In an EXIT/INT/TERM/timeout cleanup path, delete only the run's cluster,
   image tags, kubeconfig and synthetic city/store resources. Independently
   read kind's cluster list, labeled Podman objects and scoped processes to
   prove no run resource remains. Preserve only sanitized evidence/scripts.

The qualification inventory found host executables kind 0.33.0, kubectl
1.37.3, Podman 5.8.9, bd 1.4.0 (`98652e20e`), Dolt 2.6.0 and Python 3.14.10.
These read-only version results do not qualify an image or prove a cluster
works. The script must pin/check its actual tools and re-read resources at
the authorized run's start. No host runtime action was taken for this plan.

## Funded characterization

Mayor funded P3 scope `ga-6rgmgmrm` in `gcg-30848001` and `gcg-30852097`,
requiring the ordinary weekly machinery budget with no bypass. It is one
characterization-only build, with no forced-RED predecessor or production
change. CH-1 covers a workdir strictly below an in-city store root, present
and absent on the controller, with normal identity env. It proves the three
identity files reach the rig's pod store root, `secret.db` does not, and the
workdir copy does not carry the store.

CH-2 uses the existing Start test shape to prove staging precedes
`initBeadsInPod`, whose target has the rig's root, project id, prefix and
database while `GC_K8S_CITY_*` remains the city's. It asserts no relative
ordering between rig projection and `initBeadsInPod` (errata E3).

These characterize existing behavior and should be green on the first run.
There is no forced RED or production stub. A failure returns to architect
with the exact command, SHA and output; the test scope does not fix it.
Require actual named PASS evidence using Bazel's verbose wrapper flags,
the unfiltered owning target, applicable nogo and normal required checks.
Resource-count/policy changes require the existing approval process and
are not authorized by the recommendation.

Complexity acceptance is zero growth against the pinned base: when that
base is green, the canonical merge must pass; otherwise compare measured
base/merge rows and require no new/regressed row or surviving function
hidden by a deletion in the diff output. Judge
`COMPLEXITY_BASE_REF=<pinned SHA> make complexity-diff` by its printed
measurement, not its exit status. Never edit
`engdocs/complexity-baseline.json` in this scope.

The admission shim currently classifies descendants of this mayor-created
`operator-ask` parent as operator work, which skips that weekly budget.
This conflicts with the explicit machinery condition. The scope keeps its
honest `discovered-from` link and is open, unassigned, `needs-mayor`, routed
to mayor pending a supported disposition (`gcg-30854145`). No parent-label,
budget, ancestry or policy override was applied. After the decision, route
this same scope to builder through normal admission. It is not queued for
builder and no admission has been claimed. CH is not a new A1 prerequisite.

## Remaining decisions and exclusions

Mayor resolves CH's admission classification and presents the prepared A1
procedure for operator qualification and exact-run authorization, then
relays the plan reduction to the operator.
The parent stays open, unassigned and `parent-record`; no passive PM claim
or runtime completion is recorded. Validator's workflow retirement and
mayor's deploy closure require their own readbacks before being reported
as completed.

The ruling accepts the legacy-key raw-copy and missing-source-file gaps
without a new task. Staging-wide symlink hardening is a separate mayor
triage question. No credential scrub, second projection helper, new
primitive, config field, backend support or external-rig repair is bundled
into the remaining acceptance.

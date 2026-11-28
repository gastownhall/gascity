# Kubernetes private environment delivery

Goal: `ga-4k5yqrk9`, slice 4b of the architect decision on `ga-61pa5gih.4`.
Public context: [RFC #9522](https://github.com/gastownhall/gascity/issues/9522),
Refs only. The contract uses existing runtime/envsecret.go behavior and adds
no provider method, config field, Secret object or RBAC permission.

Pod-spec environment and exec argv currently expose credential values and
the pod's own incarnation tokens. Those tokens must reach the agent and tmux
unchanged for fencing and claims. This repair changes their transport while
preserving the environment each intended process receives.

## One work package

Implementation child `ga-cb5qmy9t`, P1 `needs-tests`, owns the complete
private-delivery slice, including
the launcher and exec sites. The validator writes tests and hands this SAME
bead to the builder. There is no separate implementation successor and no
rollup-ship placeholder. One focused PR carries the complete lifecycle;
omitting delivery while hiding values would silently disable the fence.

The child copies the full architect contract, including I1-I10, proposed
tests, positive cases, audit and residuals. Its discovered-from edge points
to this goal. Slice 4a's implementation is `ga-dwj6o3el`: recommended first,
with no hard edge. If 4a is absent, split the existing forwarding loop;
otherwise consume its forwarding seam. The second slice to land rebases.
There is no blocker on contributor #7306 or #7568, and no edits or comments
on either. Keep pod.go changes thin; logic belongs in secretenv.go and
secretenv_test.go. Do not create k8s/AGENTS.md, which #7568 owns.

Dependency graph: the child's discovered-from edge points to this goal;
related edges point to `ga-dwj6o3el` and `ga-61pa5gih.3`. These are context,
not blocking prerequisites. There is no test/build successor dependency and
no hard edge to 4a, the ledger-bootstrap repair or contributor PRs. Final
integration still runs the complete k8s owner suite against the merged tree.

## Acceptance and Build scope

1. Classify the forwarded set using the existing shared
   runtime.ArgvSecretEnvValue/SplitEnvByArgvSafety predicate. Empty values
   remain governed by that predicate. The private set excludes the exact
   keep-in-spec entries of I8 below. Never widen the runtime-wide allow list
   or invent a token-name classifier.
2. Private values appear in no Pod field and no exec argv. Initial delivery
   uses execInPod stdin before agent startup, into an agent-owned 0700
   directory and 0600 file, removed once read on success or failure. Failure
   of initial delivery fails Start, deletes the pod and releases no gate;
   there is no argv fallback.
3. Agent and tmux environment values match the previous form byte-for-byte.
   GetMeta and respawn see the delivered token. Any name already defined in
   the shell wins, including empty values, Pod-spec pins, GITHUB_TOKEN's
   secretKeyRef, future #7306 references and userSetup's HOME export.
4. Both staged and prebaked launches wait for delivery. On staged pods,
   deliver after remote-stage recording and before releasing the existing
   workspace gate. Add a gate for prebaked pods. Read private env after the
   gate and before enterWorkDir/pre_start, with userSetup and credential copy
   earlier. LINUX_USERNAME reads it inside the su script as the agent user;
   preserve the default/numeric-user launch shape and writable ownership.
5. Payload is LF-only for a Windows controller. Quotes, newlines, dollar
   signs and backticks round-trip without execution or corruption. Compare
   maps as sets. Use synthetic sentinels only; never print live values.
6. Preserve the two authorized later consumers: bd init --server and every
   session_setup command/script receive the private set over their own
   stdin through one adapter helper. Keep their existing best-effort failure
   behavior, with no argv fallback and nothing left on disk. Inventory every
   execInPod call so an added credential consumer cannot silently miss it.
7. Keep the four ledger-identity values GC_DOLT_DATABASE,
   GC_BEADS_PROJECT_ID, GC_BEADS_PREFIX and BEADS_DOLT_SERVER_DATABASE in
   the Pod spec. They are identifiers and may appear in exec argv. Credential
   members GC_DOLT_USER/PASSWORD and BEADS_DOLT_SERVER_USER/PASSWORD use
   the private channel. Adapter-computed paths, Dolt endpoints, remote-stage
   fields and pins also stay in the spec, as do explicitly authored host
   context keys the container needs before launch. Preserve the exact I8
   table from the copied architect contract; extend only with a test.
8. Add a requirements row with named tests at the next free
   RUNTIME-CONTRACT id in internal/runtime/REQUIREMENTS.md. Do not hardcode
   an id from the intake snapshot if main has moved. No new SDK surface.

The proposed test wording saying each sentinel occurs exactly once across
the whole Start sequence is read with normative I10: private credentials
are intentionally reused by the authorized later exec consumers. Assert one
copy per intended stdin payload, required delivery to each authorized
consumer, and no occurrence in any argv or unauthorized exec. Do not omit
I10 consumers to satisfy an aggregate single-occurrence assertion.

## Coverage and evidence

| Cases | Required observation |
|---|---|
| Tokens, provider keys, Dolt credentials and authored MY_SERVICE_TOKEN | Absent from all Pod fields and all exec argv; delivered to intended consumers. |
| Whole Start, staged and prebaked | Initial stdin delivery precedes gate release and agent startup. |
| Generated launcher under /bin/sh with a stub tmux | Exact round trip, 0700/0600 ownership/modes, precedence, LF-only payload and cleanup on success/failure. |
| Initial delivery failure | Start fails, pod is removed, no gate release or agent launch. |
| Later init/setup delivery failure | Existing warning/best-effort behavior, with no argv fallback or residual file. |
| Controller ambient lease sentinels versus minted pod tokens | Only minted incarnation values reach the pod's launched environment; controller-only keys remain absent/empty. |
| Every execInPod site | Only the initial launcher delivery and I10 consumers receive the private set. |
| Pre-start ordering and LINUX_USERNAME | Credential setup precedes private read; read happens after gate and before pre_start, inside the correct user shell. |
| I8 ledger identity, remaps/endpoints, pins and explicit host context | Remain correct Pod-spec entries. |

Use the source goal's seven proposed test names or record their exact
replacements in a coverage map. Include default, LINUX_USERNAME, numeric-user
shape, staged and prebaked variants. Positive cases preserve identity/epoch
vars, the Claude credential mount, GITHUB_TOKEN reference, pre_start and
session_setup credentials, bd-init Dolt credentials and all I8 values.
An empty private set and existing guards retain normal behavior. Record
actual RED results; an already-passing case is a guard, never fabricated RED.

The architecture ruling in `gcg-18671617` applies to cross-package tests:
use cmd/gc and k8s halves bound to one literal sentinel list. There is no
production export/interface/Option or new bridge just for tests. A concrete
case the two halves cannot catch returns to architecture.

The owned kind-harness run compares live values only by hashes. Sanitized
Pod JSON contains no private credential/token; the harness's configured
ledger database/project id remain readable by in-pod init. The tmux token is
nonempty and its hash matches the mint; a slung bead is claimed and closed;
forced initial delivery failure never launches an agent. Preserve the
investigator's original harness and name every retained workaround. This
slice makes no claim to fix the env-leak workaround owned by 4a.

Use pinned intake base `ef23c881d38ba5b11a5d4b68909b9d62a90e3452` for RED
and record the actual integration base. Run the entire
`//internal/runtime/k8s:k8s_test`, not only filtered new tests: this scope
shares ledger identity with `ga-61pa5gih.3`, and whichever lands second must
run the other's landed tests, including pod_bootstrap_test.go. Run
`//cmd/gc:gc_test` if touched and every other changed owner/matching tier.
Filtered evidence uses GO_TEST_WRAP_TESTV=1 and --test_output=all, with
`--- PASS: <Name>` seen for each claim. Record commands, SHAs, exit statuses
and sanitized log paths. Register sources/data with make bazel-sync; final
make check and active pre-commit hooks must pass. API changes also require
its owner guide and dashboard checks/preview.

Complexity shows zero growth against the pinned integration base; never edit
engdocs/complexity-baseline.json. A green base requires a green canonical
merge check. Otherwise compare base/merge output with no worse row and
require COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff to print no
new/regressed row or deleted function that still exists.

## Landing and limits

Guide-readiness record `ga-8uhvrzs1` follows actual landing of 4a and this
implementation on freshly fetched main. Closing this planning goal is not
shipment; 4c is not a guide-readiness prerequisite.

Record the architect's residuals: a human with pods/exec can read the agent's
environment; the private file exists briefly; ordinary kubectl exec shells
do not inherit the private set, but tmux retains it. Warm relaunch's existing
token-refresh gap, GetMeta's empty success on exec failure, secret values in
SetMeta/RemoveMeta argv and argv-safe env restoration after su are outside
this repair. No runtime-v2 credential broker, worker-site transport, CN-2 or
per-incarnation Secret lifecycle is authorized.

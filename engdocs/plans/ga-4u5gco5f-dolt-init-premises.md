# Establish Dolt init credential routes before scope C implementation

Work record: ga-4u5gco5f, P2, scope C of architect design ga-1s0osmz7.
Evidence task: ga-44hg5mv4, routed to the investigator after publication.
Related issue: #9522.

An operator using an authenticated in-cluster Dolt needs every reachable
`bd init` to use the configured ledger account. The architect observed
that bd 1.3.2 uses root when only the environment supplies the user, while
`--server-user` selects the account. The shipped agent image pins bd
v1.3.4, whose behavior has been read from source but not exercised in
that investigation. The existing init sites also differ in how they
receive credentials and select server mode. Scope C requires that evidence
before changing code.

## PM disposition

Select design option (a), the proposed `--server-user` route, subject to
the existing pre-code trace confirming its premises. Authorize only the
report task now. The parent retains its complete architecture contract;
this plan adds no implementation mechanism or test interface.

Accept the existing bd-child username visibility in argv/exec telemetry
described in C's constraints. Passwords remain outside argv and output.
For in-pod init, the controller-built command contains neither credential
value; any username expansion happens inside the pod as the design
requires. This does not change `envArgvSafe` or the private-env contract.

Scope C's eventual implementation does not wait for A, B or D. Applying
A's account convergence to a cluster waits for C at every reachable init
site, together with the credential route, because dropping remote root
otherwise prevents initialization. No cluster rollout is authorized here.
The database-list, manifest-rollout and remaining A/D product choices
stay with their existing scope records.

## Source and ordering evidence

Freshly fetched main: `20dfdcfb68ef307b35eebd161492edb78b453975`.

| Scope | Witness on main | Current result | Consequence |
|---|---|---|---|
| C Step 1 | No landing prerequisite | Available | Run the evidence task now |
| Provider-script hunks 2c/2d | `cmd/gc/init_hosted_dolt_first_start_integration_test.go` | `git cat-file -e` exits 128; absent | Preserve the .11 actual-main gate on those hunks |
| In-pod hunk 2e | `func TestStagedBootstrapHasUsableLedgerInput` under `internal/runtime/k8s` | Exact grep exits 1; absent | Coordinate with .3; whichever lands second rebases |
| Go/pod hunks 2a/2b/2e | No blanket .11 prerequisite | As specified by the architect | Their early work is not held behind the script gate |

The last row does not authorize implementation before Step 1. It keeps
the source's per-hunk distinctions intact. A closed bead or a provenance
branch supplies no actual-main witness. Use merged source when a gated
hunk becomes eligible.

## Evidence work package

Task ga-44hg5mv4 has `needs-investigation`, `source:actual-pm` and a
same-store `discovered-from` edge to C. The report is a separate prerequisite
scope. There is no test bead plus a duplicate implementation bead. After
PM accepts the report, the existing C record remains the future test-first
scope, with any further splitting justified by the findings.

The investigator executes C's complete CONTRACT Step 1(i)-(v):

1. Exercise image-pinned bd v1.3.4 against private throwaway Dolt 2.6.0
   using the existing probe variants and generated sentinels. Record
   versions, env-only versus flag-selected user behavior, password
   environment and persisted metadata. Verify owned-server cleanup.
2. Produce one current-source init-site census covering all five named
   sites and additional production callers found. Record credential
   sources, server/database/endpoint flags, direct-topology reachability
   and existing-user/unset-user compatibility. Include effective root,
   local city/rig and hosted `--dolt-user` flows. Leave unused
   `BdStore.Init` unchanged.
3. Trace agent and controller startup separately, including
   `GC_DOLT=skip`, current pre-S2 and intended post-S2 paths, and the
   exact in-pod `GC_DOLT_*`/`BEADS_DOLT_*` names. Mark conclusions that
   depend on unmerged source. Identify an existing hosted-user route
   before proposing another one.
4. Return supported, contradicted or UNPROVEN for each design premise.
   A missing capability is UNPROVEN. A parent REOPEN trigger is reported
   immediately to PM and architect. An interface gap remains a finding;
   the investigator does not fill it or select a replacement mechanism.

The output is a bead note with the site table, commands/results, versions,
SHAs and premise verdicts, backed by scripts/logs/README under the city-root
`.gc/artifacts/gascity/ga-44hg5mv4/`. Reuse copies of the existing design's
probes outside the repository. No repository change, test authoring, PR,
real credential/Secret/login-file access, shared Dolt or cluster operation
belongs to this task. The evidence supports a future PR description that
says `Refs #9522`.

## Return and record lifecycle

After publication and handoff, keep C open, unassigned, unrouted and
labelled `parent-record`; remove `needs-pm` and the PM claim's routing
stamps in the same update. It records unfinished work while the
investigator owns the evidence task. Do not close C as though its repair
had shipped, or hold a PM claim merely to follow the chain.

When the report completes, the investigator returns the same parent to
PM intake: remove `parent-record`, add `needs-pm`, then sling C to
`gascity/pm` with `--nudge`. Send a context mail with `--notify`, naming
both records and the evidence; verify its message with `gc mail peek`.
Verify the route and target query independently. Contradicted or UNPROVEN
findings also return to PM; neither permits automatic implementation.

PM then accepts the supported scope or returns the specific gap to the
architect. Re-read current main and retain the .11 script gate and .3
overlap guard when supplying the test-first Build criteria. Do not create
new deployment/landing records or weaken any existing outcome/dependency
to make the queue appear ready.

## Plan validation

This artifact changes only an internal plan. Verify the child record,
provenance edge, actual-main witnesses and report-only scope. Run the
repository docs/full checks, active hooks and normal commit/push gates.
Record the committed plan SHA, exact remote SHA and clean scoped status
before releasing the parent claim. Report execution, test RED/GREEN and
runtime protection remain downstream evidence; this plan claims none.

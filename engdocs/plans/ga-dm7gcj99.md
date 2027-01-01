# Kubernetes attachment counts

Root: `ga-dm7gcj99`

Child: `ga-dwkpim83`

Prepared: 2027-01-01 UTC

Source inspected: `920375bbb5a26afd35d380bd41b63fc9c32e16e2`

## User outcome

A Kubernetes session with two or more attached terminal clients should remain
attached in the existing boolean attachment read. Today, the read reports true
only for one client. The correction preserves the existing best-effort contract
and the provider's capability limits.

## Evidence and boundaries

At the inspected commit, `internal/runtime/k8s/provider.go` implements
`Provider.IsAttached` by finding a running pod, executing tmux's
`#{session_attached}` query, trimming the result and comparing it with `"1"`.
That value is a client count. The tmux provider's corresponding observation
parses the count and reports whether it is positive.

The Kubernetes boolean is also returned through
`k8sAttachment.Observe` in `internal/runtime/k8s/seams.go` and
`seamProvider.IsAttached` in `internal/runtime/seam_adapter.go`. This makes the
production seam path part of the verification scope. The session wake-reason
helper in `cmd/gc/cmd_session.go` consumes the boolean, but this plan does not
change that caller's policy.

PM inspected current source, call sites and the history of the equality check.
This is source evidence; PM has not reproduced the symptom in a live cluster.
The open-work title search found no other child covering this legacy method.
The original finding came from the separate typed-observer work `ga-47thdp9h`.
That work explicitly excludes this method, and its source commit
`d20179ae0406cf99e808e101743e69284883dc90` was not on the inspected main.
It supplies context, not a prerequisite or a helper this plan assumes exists.

Keep `CanReportAttachment=false` and `SleepCapability=TimedOnly`. This scope
does not change typed observation/error semantics, enable stop-fence or reliable
attachment safety claims, introduce interfaces or deadlines, or alter informer,
pod discovery or session lifecycle policy. The builder chooses the minimal
implementation within the existing architecture.

## Work package

| Child | User story | Route | Priority |
|---|---|---|---|
| `ga-dwkpim83` | As a Kubernetes session user, retain attached status with multiple terminal clients | `needs-tests` to validator; the same bead then goes to builder | P3 |

This is one bounded correction. The test-first handoff retains the same bead
and its `Build:` scope; there is no separate implementation successor or design
task. No architectural decision or rollup shipment is needed.

## Acceptance

Successful observations through the real legacy method satisfy this table.
Surrounding whitespace is ignored.

| Query output | Attached |
|---|---|
| `0` | false |
| `1` | true |
| `2` | true |
| A further positive multi-client count, such as `12` | true |
| Empty, malformed or negative output | false |

No eligible running pod, failed pod discovery/listing and failed pod exec retain
the existing false result. Tests cover these controls and exercise the
production seam-backed boolean path with a multi-client count and zero. A
detached parsing helper alone is insufficient evidence.

Before implementation, named multi-client assertions fail on the recorded
unmodified baseline for the intended boolean mismatch. Zero/one, malformed
output and failure controls pass. After implementation, those same assertions
and controls pass. Record exact baseline, test and final commits, commands,
named cases and PASS/FAIL/SKIP counts. Setup or compilation errors, empty filters
and skipped assertions do not establish RED or PASS.

Use Bazel and the package target `//internal/runtime/k8s:k8s_test`. Named filtered
evidence uses `--test_env=GO_TEST_WRAP_TESTV=1 --test_output=all` and checks actual
case output. Reuse existing fake Kubernetes operations. This correction needs
no live cluster, pods, new servers, sleeps, subprocesses or parallel load.
Regenerate BUILD files if test files or imports require it. The final
implementation also satisfies the owning `AGENTS.md` and `TESTING.md` gates,
including the package suite and normal `make check`.

Complexity has zero growth against the pinned base. If `make complexity-check`
passes at that base, it must pass on the canonical merge. Otherwise, quote the
base and merge rows with none worse, and run
`COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff`. Its output must contain
the comparison header and no new or regressed row, or deleted function that
still lives elsewhere. Exit status alone does not establish this. Never edit
`engdocs/complexity-baseline.json`. Outside a deployment gate, use the merge base
with the target branch; the deployment gate uses its own pinned base.

## Dependencies and handoff

The child's `discovered-from:ga-dm7gcj99` edge records its origin. There are no
blocking dependencies and no second same-scope child. In particular,
`ga-47thdp9h` is context only. The single-node implementation graph is acyclic.

Validator starts from the actual recorded main baseline, re-reads current
source and history, and establishes the behaviorally failing assertions. Builder
then receives this same bead with the complete acceptance and Build scope. Do
not stack on the unlanded typed-observer commit. If that work lands first,
preserve its typed contract; if it already fixes this exact behavior, show the
named evidence rather than duplicate it.

All ordinary admission, build/review round and publication gates apply. This
finding is outside the paced 17 B scopes and grants no operator-authority edge
or budget exemption. Admission, routing and claimability are read separately;
a refused admission is recorded without a forced retry. Completing this plan
closes the PM root only; the implementation child remains open through its
normal downstream lifecycle.

No external tracker skill or importer is installed, so tracker import is the
formula's skip-safe no-op and no tracker-sync manifest is changed.

# SSH verb-bound documentation follow-up

Goal `ga-5toj036c` makes the SSH provider's comments describe its existing
timeout behavior accurately. This is one small builder pass on the same bead,
with `ready-to-build` intake. No test-first child or separate implementation
scope is needed for three comment corrections.

## Source and scope

PM checked main `d9f36615124d486b024a4f3d268c2cafa8c80e64`, which includes
PR #9660. At that base, `internal/runtime/ssh/provider.go` still has the three
documentation gaps identified by review `ga-6sipfnfk`, observation 3:

| Comment | Required result |
| --- | --- |
| `Provider` type documentation, line 57 | State the default per-verb bound, currently 30 seconds, and Attach's exemption. |
| `Provider.Attach`, line 620 | Explain in one sentence that interactive, long-lived Attach is exempt from the per-verb bound. |
| `defaultVerbTimeout`, line 96 | Describe the methods actually bounded; remove the claim that every method without a context is bounded. |

The constant is `30 * time.Second`; `verbContext` applies the bound, while
Attach runs its interactive SSH process without it. History points to PR
#8589 for the existing bounded-verb behavior. Source reading establishes the
documentation mismatch; PM has not changed or exercised SSH behavior.

## Acceptance and validation

1. All three statements match the builder's current base. The patch changes
   comments only: declarations, values, method bodies, imports, tests and
   runtime behavior remain unchanged.
2. Preserve the existing timeout errors wrapping `runtime.ErrRuntimeUnavailable`
   and `context.DeadlineExceeded`, and the rule that a Stop error does not
   mean the session is gone. Keep the existing reviewer-added tests unchanged.
3. Run default-config `bazel test //internal/runtime/ssh:ssh_test`; its nogo
   checks provide vet/lint coverage. Verify actual PASS lines for
   `TestProvider_VerbsAreBounded`,
   `TestProvider_EveryVerbReturnsAtItsInjectedBound`, and
   `TestProvider_VerbBoundResolvesToTheDefaultWhenUnset` with the verbose
   wrapper flags, then run the owning target unfiltered and `make check`.
   No new test, resource count, timeout increase or infrastructure run is
   needed. Never use `go test` or a separate `go vet` as CI evidence.
4. Complexity acceptance is zero growth against the pinned base, under the
   shared complexity rule. Do not edit `engdocs/complexity-baseline.json`.
5. The PR description says “documentation only; no behavior change,” credits
   the review follow-up, and distinguishes this scope from #9660's liveness
   fix. Do not post to issue #7170 or PR #6164, close an upstream issue, or
   file anything upstream.

## Delivery and budget

Preserve the existing `discovered-from:ga-nnmbjm` provenance and P3 priority.
Mayor mail `gcg-20647937` explicitly classifies this as machinery work that
waits for budget room. No operator exemption, new blocker or extra work scope
is created. Publish and independently verify this plan before handing the
same bead to builder with `--nudge`, then release the PM claim. Read back the
route and the builder's own ready-visibility result; a successful admission
alone does not prove claimability.

The normal admission path decides whether the weekly budget defers the
builder. Record its exact result and preserve the wait. Do not force, retry
a refusal, change provenance or manually perform the held work. The PM plan
and its checks are planning evidence; delivery is complete only when the
comment correction has passed its normal review and landing process.

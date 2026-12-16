# Keep configured rig formulas available during confined staging

Work item: ga-77n7su3u, P2, one test-first amendment of existing PR #10060.
Parent: ga-0iw2cqij. Accepted architecture: ga-7nprahob, returned in
mail gcg-34310145. The complete 13-section ruling is copied byte-for-byte
into the work bead, SHA256
`00fd1867d7992b5296098f1d7215463a9526799c0d096543dd4cde07294d5e37`.
That ruling and the repository's normative testing rules govern the scope.

## Outcome and authority

A rig-root pod workdir must retain the configured formula winners that
external bd consumes, including rig-only formulas and rig overrides of city
formulas. The architect's host scratch experiment established that missing
rig files can silently select the city version; it was not a pod experiment.

Accept option (a) as a grant for a specific configured winner. An exact
`.beads/formulas/<name>.toml` or `<name>.formula.toml` symlink in the
session's own rig-root workdir supplies a name only. If that name is a winner
of `formula.ResolveAll` over the controller config's rig layers, staging
reads the winner through its layer's `os.Root` and archives a regular file
at the link's relative name. It never follows the link. Unavailable or
nonregular winners cost one skipped entry and one warning containing only
the quoted relative name; `Start` continues. Tar write errors still fail.

The grant neither synthesizes absent links nor replaces real files. Unknown
names, nested locations, different workdirs or sessions and all other walkers
retain the existing containment rule. A directory or FIFO is refused before
open. No new exported API, config field, runtime contract or producer move is
part of this amendment. Only the k8s-to-internal/formula dependency is added.

## Source and one-bead handoff

The source is the existing fork PR branch
`fork/deploy/ga-a42azopm-gate` at
`8ccc731707d72d7a664a721917e4d22af31c70f5`, independently matched to the
OPEN PR. Preserve that reviewed containment work and all original commits.

Before RED, the validator prepares a clean local merge of fresh main into
that head in its sanctioned checkout. Preserve the PR head as first parent;
record the actual main and merged-base SHAs and separate imported changes
from the amendment. A moved head, conflict or hook refusal returns to PM
without hand resolution, rebase, force or publication. Compare the tree's
worker-environment pin with freshly fetched main before every remote step;
a mismatch stops execution without local fallback.

The validator owns the two tests, actual compiling assertion RED and local
commit/branch/bundle evidence. It then returns this SAME open bead to PM
with `needs-pm`, removing its old intake, using a raw `--no-formula --nudge`
handoff and verified mail. PM explicitly cooks the builder workflow from
the actual refreshed base and retained RED. The same bead then reaches the
builder for GREEN. There is no separate implementation successor and no
empty or synthetic RED. Original `build_bead=ga-cc5ut2kr` remains the
one-hop counter lineage; no round or budget is reset.

## Test contract and bounded build

PM accepts the architect's paired fixture as the real-layout proof:

- The actual cmd/gc producer runs real config loading and `ResolveFormulas`
  on layered city/rig input. Literal expected winners pin absolute outside
  targets, exact canonical and legacy names, rig shadowing and legacy files.
- The k8s fixture uses real config and real `ResolveAll` winners, creates the
  same absolute outside links with one helper, asserts their shape, and drives
  real `Provider.Start` through existing capturing ops. Both names of all four
  formulas must arrive as regular files with the correct winner bytes at the
  captured pod's `BEADS_DIR/formulas`, with no happy-path warnings.

The unamended refreshed source must fail that consumer contract: missing
formula files and eight escape warnings. Record named assertion failures,
not compile errors or skipped tests. If the validator rejects the pairing or
needs a production export, return the concrete conflict before implementation;
moving the producer is outside the accepted scope.

All F1-F12 rows are mandatory: missing grant; unknown and retargeted links;
escaping, deleted or nonregular winners; real-file precedence; stale names;
absent links; nested/wrong locations; wrong sessions/workdirs; and unchanged
other walkers. Sentinel bytes must never reach captured input on denied
paths. Existing containment, ancestor-swap, seed and provider tests remain
unmodified. Synthetic fixture evidence proves captured bytes, not a live
pod, bd execution, network isolation or cluster behavior.

Implementation files are `internal/runtime/k8s/staging.go`, new
`formula_grant.go`, `provider.go`, `BUILD.bazel` and `AGENTS.md`. Tests are new
`internal/runtime/k8s/staging_formula_test.go` and the producer pin in
`cmd/gc/pack_import_formula_order_test.go`, with generated BUILD registration
when required. Use the exact owning-rule text from section 9 of the ruling.
No producer/config/runtime interface refactor or unrelated source belongs here.

Named Bazel tests in both packages, default nogo, `make check`, active hooks
and the required generated/resource/dependency checks must pass. Complexity
has zero growth against the pinned refreshed base under the full repository
rule, including measured diff lines and base/merge check outputs. Never edit
the complexity baseline. Section 8 also forbids branch growth in the four
existing offenders, keeps `stageFiles` at 16, limits `visit` to 12 and keeps
new functions below 20. Record real before/after measurements.

## Review, publication and remaining gates

Keep source local through validator, builder and independent amendment review.
Carry exact source/base/RED/GREEN, the original counter lineage, amendment
provenance and the existing-PR publication marker into every handoff. After
independent PASS, PM/deployer coordinates publication to the SAME PR; no
new PR, generic upstream publication, original-history rewrite or merge
permission is granted by this plan.

The image/CDN repair in #10058 stays first under normal machinery admission;
this P2 receives no priority, cap, cold-slot or resource override. It must
land before the dependent image/kind re-gate. After amendment publication,
run a fresh gate on the actual corrected head refreshed against main:
`bazel test //...`, both integration tiers, kind probe/summary and every
required current-head CI job. A surviving image-build failure blocks the
merge request. Refresh the report and PR description, then send a NEW
MERGE-REQUEST to mayor/MPR. Old gate clearance and the previous MPR run
approve no corrected head. The internal MPR packet is never posted publicly.

Per-root warning aggregation is deferred; file no speculative follow-up
without observed floods. Seed check-then-use, provider-overlay/seed work,
the build-image walker and live-cluster probes stay in their existing scopes.
Parent ga-0iw2cqij stays open until its actual landing and closure conditions.

At packaging, no amendment test, implementation, source publication or shipping
result is claimed. Checks on this plan branch validate the plan artifact only.

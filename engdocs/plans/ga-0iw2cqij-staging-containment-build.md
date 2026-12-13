# Kubernetes staging containment: accepted scope and remaining design

Goal: `ga-0iw2cqij`. Accepted architecture: `ga-9rabyvg6`, Parts A–C,
source pin `6ef35bae4953b4247561154f6198bc00d23d54f3`. The ruling text,
normalized with one trailing newline, is SHA256
`c4783a6ceb4a62cf16e2feab2e422919f447ca43b624f5b2944fa2ff7031c7ca`.
Its complete 42,950-byte content is copied to the test-first scope and the
copy's hash was independently verified.

The accepted fix confines each native Kubernetes staging directory walk
to its configured canonical root. It also addresses the instruction seed's
static link classification. Provider-overlay source reads need a separate
design because they happen before the archive walk. The parent stays open
after the bounded fix; neither design notes nor a closed build prove a
landed security outcome.

## Issued work

| Record | Scope | Lane | Prerequisite |
| --- | --- | --- | --- |
| `ga-cc5ut2kr` | One containment fix, its test matrix, writer plumbing and owning invariant | `needs-tests` → validator → builder on the same bead | Accepted design `ga-9rabyvg6`, closed `no-op` as a ruling-only completion |
| `ga-b8ij0c3y` | Provider-overlay source policy and instruction-seed residual assessment | `needs-architecture` → architect | No primary-fix landing required for source-only design |
| `ga-2i0smfcb` | Separate build-image context observation and funding/ownership triage | `needs-mayor` → mayor | Independent; not a prerequisite of the k8s fix |

All records carry their real `discovered-from` origin. The primary fix's
same-store `blocks` edge to the completed design is read back. Its links to
classification sweep `ga-3rkhtqsq` and CI guard `ga-iawy13.9` are related-only.
The overlay design has no blocker on the primary fix. The parent's original
design edge remains, and a new same-store design edge names the overlay
return; no dependency on the primary unlanded build serializes that design.

## Accepted architecture R1

An explicit directory source authorizes its root, followed once if that
root is a symlink. A link found beneath it grants no further authority.
An in-root final target keeps today's dereferenced regular/directory
representation, with no tar link header. An escaping final target adds no
entry or content and produces one safely quoted relative-entry diagnostic,
without the resolved target path or contents. Broken and looping links
remain silently skipped.

The design chooses Root-confined reads and open-before-header ordering to
protect the actual file read. A path-resolution comparison alone is not
the read guarantee. Ordinary-file content, normalized archive ownership,
special-file skips and exact-subtree omission retain their contracts.
A skipped escaping link does not fail staging. A real read/walk/stream
error propagates through existing cleanup and cannot release readiness.

The one implementation scope owns `staging.go`, its tests, warning-writer
plumbing in `provider.go`, a provider failure-propagation test and the owning
`internal/runtime/k8s/AGENTS.md` invariant. It adds no new config, interface,
exported surface, target-root allowlist or tar-link policy. It adds no
branches to `Provider.Start` and never edits the complexity baseline.

Compatibility costs are explicit: outward links disappear with diagnostics;
a configured symlinked directory now contributes real content rather than
the currently derived empty archive; in-tree directory links retain their
empty-directory behavior. These are source/design conclusions awaiting
test evidence. No live behavior has been demonstrated by PM or architect.

## Measurable test-first acceptance

The primary bead contains the exact T1–T23 matrix and mutation definitions.
PM requires the design's optional diagnostic-quoting T21 and recommended
provider-cleanup T23 as well, because they pin stated behavior. The groups
cover safe relative/absolute links, absolute/relative escapes and chains,
synthetic checked-out-content paths, directory/broken/loop links, normal
files, shared-prefix siblings, `..hidden`, symlinked roots, subtree omission,
instruction seeding, city-template and directory-copy sources, the explicit
single-file boundary, deterministic ancestor swaps, skip-success and
provider failure cleanup. T5b preserves the final-target-inside rule.

Require assertion-level RED for designated failing cases, actual named
PASS output for every owned case, and M1–M6/M2b mutation kills on the named
test's own failure. Compile failures do not prove a mutation kill. Keep
archive-unit bytes, fake pipeline/stream evidence, provider propagation
and live evidence separate. Use synthetic `t.TempDir`/symlink fixtures,
without a git subprocess, real host paths or credentials.

Validator authors the compiling RED suite on the same bead. Builder owns
production writer plumbing and signature changes inside that fix; there
is no second plumbing/build prerequisite. Diagnostic tests should use
existing writer-bearing entry points where possible. If a particular RED
cannot compile without a missing production symbol, validator returns
that precise API/case gap to PM/architect before touching production or
bypassing hooks. The implementation matrix is not permission for validator
to write production code.

Run named Bazel tests with verbose wrapper evidence, the unfiltered owning
target, applicable nogo/default build, resource census, required checks and
active hooks. Synchronize BUILD files when imports/files require it. Existing
controls retain their bodies except mechanical signature updates. No
subprocess, sleep, listener, new test target or resource-policy increase is
presumed authorized. Record the existing performance-canary durations as
data; introduce no new timing gate.

Complexity acceptance is zero growth against the implementation/gate's
pinned base under the full rule. A green base requires a green canonical
merge; otherwise compare measured base/merge rows and require a measured
diff without new/regressed rows or a surviving function hidden by deletion.
Judge the printed measurement, not the diff command's status. Never edit
`engdocs/complexity-baseline.json`. The design source pin remains evidence;
record the actual fresh implementation/merge base independently.

## PM decisions on the returned gaps

**D1, closure:** retain the parent until the primary fix is confirmed on the
consumer ref and the unresolved k8s source vectors have an explicit policy
and implementation or properly authorized residual disposition. A build,
review or unmerged branch is not that landing. The overlay design remains
part of the named unfinished chain.

**D3, overlay sources:** issue `ga-b8ij0c3y` as a bounded source-only design,
without widening or blocking the primary fix. It traces operator-authored
and fetched-pack overlay sources, the shared copier, other-provider
compatibility and read/open races. It also assigns the instruction seed's
named `runtime.StagePath` check-then-use residual, R9, rather than claiming
that the primary seed classification is race-proof. Architect returns the
least-scope policy, tests and Build proposal before any shared-copier change.

**D4, image context:** `ga-2i0smfcb` is a separate P3 mayor triage record.
The sibling dereference pattern is source-only; exploitability and outer
guards are unverified. Mayor chooses whether to fund its own assessment,
accept/decline it with rationale or name an existing owner. It does not
expand this parent or become its closure dependency.

**D2** links-as-links harmonization stays deferred. **D5** a strict resolver
is conditional on an actual marker-guard incompatibility at landing, not a
speculative new helper. Whichever work lands second re-reads the call and
keeps one accurate marker; it makes no TOCTOU claim about the resolution
call. The unrelated classification refresh is not a security prerequisite.

## Publication and returns

This artifact has its own branch,
`docs/ga-0iw2cqij-staging-containment-build`. The earlier intake plan at
`4b68afc37e635b7afbef50ea403dc17dc690c929` remains historical. Commit,
push normally, independently match the remote SHA and recheck the tracked
exact path before publishing references and routing the new scopes.

Sling validator and architect with `--nudge`; read routes and each target's
own ready-visibility result separately. The mayor singleton triage route
uses `needs-mayor` plus its read-back route, without a sling. Send verified
context once per distinct recipient.

Release the parent open, unassigned, unrouted and `parent-record`. Architect
returns that same parent after the overlay ruling, while the primary scope
tracks its own tests/build/review/landing. No passive PM claim, live probe,
cluster run, public exploit explanation or implementation code belongs to
this PM handoff. Original `ga-7h8vbxl4`/A1/CH, external rigs and split
storage retain their independent scopes and authorization gates.

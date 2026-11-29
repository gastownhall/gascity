# Identify rows omitted from bead lists

PM scope `ga-6s8kwdn0`, from architect ruling `ga-5jadk54b`.
Planning base: `3c50c8bcfa9beca26eb6797de7509611ee2657eb`.
Public context: [@rjgeng's #8571 feedback](https://github.com/gastownhall/gascity/pull/8571#issuecomment-7231227222).

An operator cannot identify every row a store omits for unreadable metadata.
The architect chose one mechanism: a read-only optional store capability
feeding one bounded advisory `gc doctor` check. List and claim semantics
remain fixed. Concrete helper/type/token names belong to the implementers.

The source ruling is a code-reading decision, with one limited live probe;
PM ran no list/doctor/native-store probe and claims no new runtime evidence.
The architect's zero-row probe covers one exec trigger in one rig, not other
triggers, stores or deployments. Priority remains P3 behind Windows work.

## Work packages and ordering

| Bead | Test-first Build scope | Prerequisite |
| --- | --- | --- |
| `ga-59229v9v` | A9-first real-chain proof, optional capability, exec/native shared skip helpers and reader conformance | none |
| `ga-0v73glzs` | City/active-rig advisory check, bounded/no-leak output, unknown and cancellation behavior | foundation actually on main |
| `ga-1whbs074` | bd-backed capability through the same check, unchanged partial-list/Get semantics and all-family regression | doctor and foundation actually on main |

All three are `needs-tests`, `source:actual-pm`, `plan:ga-6s8kwdn0`, with a
real discovered-from edge to this goal. Same-store blocks edges form the
sequence shown. Each scope is ONE bead: validator authors tests and hands
that same bead to builder; no separate implementation duplicate exists.

Later scopes require both the dependency and actual main content. The first
owner records chosen contract names and exact A9/conformance tests; the
second records the actual check/registration tests. The next owner verifies
those precise definitions/tests on current main. Closing a build is not
landing. No guessed PM symbol or closure-only gate substitutes for source.

## First test and typed boundary

A9 is first, before refactoring skip loops: discover the capability through
`beads.As` on the real doctor's storeFactory result, for provider kinds with
fixtures, through policy/class/cache layers that are actually present.
A bare store or source read alone does not prove reach. Record real RED and
GREEN rather than fabricating a compile/runtime failure.

Section2a sanctions the new exact reader-allowlist entry and capability
conformance probe, following the CacheStatsReporter precedent. It sanctions
no general class-gate weakening, raw-store debt or storeclass baseline growth.
If the actual chain needs those changes, stop and return the same scope to
architect with evidence. Likewise, return if sharing the skip decision
changes List's output. The architect ruled this an adapter on existing
provider machinery plus an existing surface, with no new primitive/public
SDK or wire surface; PM does not reopen that ruling.

## Behavior contract and acceptance map

| Criterion | Required evidence / owner |
| --- | --- |
| A1 mixed M/U | Exact skippedU and pre-change readableM/order; capability foundation, doctor output, then bd-backed parity |
| A2 clean/closed-only | No closed-row scan; OK explicitly says closed beads are not scanned |
| A3 above20 | Exact totalU, exactly20 sorted IDs/tokens and exact U-20 remainder |
| A4 no leak | Sentinels and decoder text absent from capability payload and doctor message/details/JSON |
| A5 unknown | Unsupported, non-forwarding cache or failed open/list/scan is WARN unknown, never none/OK |
| A6 policy parity | Different exec/native triggers remain different; record actual bd-backed Get before pinning it |
| A7 read-only | Recording store sees zero writes during Check |
| A8 regressions | Existing unreadable claim-refusal and #8571 assertions pass unedited |
| A9 real chain | First foundation test, then registered doctor/provider-chain fixtures |
| A10 cancellation | Prompt return on CheckContext.Done under existing bounded-check test budget, without OK |

Exec's non-string `gc.exclude_claimants` trigger differs from native's
non-object-metadata trigger. Existing native/bd coercion is not changed to
match exec. Each family's List and report share its skip decision while
List discards report diagnostics and preserves survivors, order and errors.
The bd-backed partial-list/plain-error paths stay as they are.

The check is WARN-only, advisory, CanFix=false, once per eligible city/active
rig behind the existing store gate. No --fix. It asks backing storage via
the capability, never cached List survivors. Until the third scope lands,
a bd-backed scope says skipped-row report not available for this store kind,
never none. Fixed token-specific hints must be verified on fixtures before
printing; repairability is not assumed and no live row is repaired.

Output contains only counts, IDs, closed reason tokens and fixed guidance;
no actual metadata key/value, title, description or decoder error text.
Repeated manual doctor runs repeat the same bounded report. No per-list log,
metric, event, scheduling order, wire field or new command is introduced.

## Verification and limits

The full Build and measurable acceptance live on each child. Required proof
is named actual Bazel PASS/no SKIP, including the native-tag fixture target,
with meaningful RED/GREEN and a fixture baseline for unchanged List behavior.
Examples of preserved regressions include
`TestGetRejectsAndListSkipsNonStringExcludeClaimants` and the bd-backed partial
list tests; the owners identify and retain all applicable existing bodies.
No omitted file, unmatched filter or provider skip satisfies acceptance.

Run required package/tier checks, make check, active hooks and BUILD sync.
Respect resource ratchets and use fixtures, never live-city corruption or
repair. Complexity is zero growth against the pinned gate base under the
shared rule; no feature baseline refresh or storeclass baseline increase.
Scan cost, repair hints and wrapper reach remain UNKNOWN until the owners
produce their specified evidence; no cheap-scan or deployment claim is made
from this plan.

Excluded: cache-after-corruption behavior, broader metadata coercion,
PartialResultError changes for exec/native, new API fields/events/telemetry,
repairing rows or an unmeasured scheduler/rate limiter. These need their own
architecture decisions, not incidental code in this feature.

## Publication and completion

PM keeps its authoring claim until this final plan commit and normal push
are verified at the exact remote SHA and clean tracked path, then closes the
PM decomposition record with that evidence and hands each child to validator.
The close describes planning completion, never delivered functionality.

The source goal's public limit is preserved through review/deploy: no merge
or auto-merge under this handoff and no review verdict on the original
contributor threads. Internal review still runs; the publication owner carries
the limit, credits @rjgeng and links the original feedback. Do not reopen
`ga-9m0xtcnk` for this optional P3 scope or block its two outstanding doc-PR
replies, Windows work, k8s work or lint measurements.

CONTRIBUTING asks for public issue context for a change spanning PRs. A draft
using the feature form is prepared at city artifact
`.gc/artifacts/gascity/ga-6s8kwdn0/public-issue-draft.md`, with unknowns stated
and the human-read checkbox left unchecked. Publication owns final duplicate
reconciliation, actual human-endorsement truth and the shared issue URL before
PR publication; PM has not filed an issue or asserted human review. Use
References for intermediate PRs and close an actual issue only when the whole
feature lands under separate merge authority, not at this planning close.

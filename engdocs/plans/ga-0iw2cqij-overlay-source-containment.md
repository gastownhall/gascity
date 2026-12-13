# K8s overlay-source containment and instruction-seed follow-up

Goal: ga-0iw2cqij. Design: ga-b8ij0c3y. PM disposition: 2026-12-13.
Source/design pin: 6ef35bae4953b4247561154f6198bc00d23d54f3.
Normalized architecture document plus post-design addendum SHA256:
0f8786e55b9b0c3ccbce57a533a1537fb073a600845971e163317d9bffc849ea.

The primary directory-walk fix does not see overlay source links: the shared
overlay copier has already dereferenced them into ordinary files before the
contained archive walk. This plan accepts the architect's k8s-local contained
snapshot design and closes the remaining instruction-seed copy race in a
separate ordered scope. The shared copier retains layering and merge behavior.

This is accepted source/design, not runtime evidence or a shipped security fix.
The full architecture and addendum are copied into both test-first beads and
independently hash-verified. Their [V] source facts, [D] documentation/derivations,
[U] unknowns and residuals DR1-DR10 remain explicit.

## Dispositions

| Decision | Accepted disposition |
|---|---|
| D-1 overlay policy | Refuse the first unsafe overlay entry. Skipping a settings/hook or later layer can silently drop a guardrail. A bad pack overlay can refuse every k8s session that stages it; this availability cost is accepted. |
| D-2 explicit configured paths | Separate P3 config-trust triage ga-6qi3yi8b; no fix admitted and no blocker on this plan. |
| D-3 constant reuse | Accept architect recommendation to import internal/overlay.PerProviderDir inside k8s; BUILD synchronization required. No shared-copier change. |
| D-4 root-link rule | Accept canonical(root) within canonical(parent of cleaned configured path). A root linked to a sibling pack is refused; remedy: name the real directory. |
| D-5 characterization | CP-03 remains optional and is not required/admitted here. CP-01 and CP-02 are required. |
| D-6 work shape | Two ordered test-first scopes, overlays then seed, because the primary seed edit has not landed at intake. Each is one bead through validator and builder. |

The architect selected OPT-M, strict final-target classification, Root-confined
reads and one unexported nil-default race-test hook. PM accepts that design
without introducing a second classifier, new config/provenance field, flag,
export, interface or capability. A link that leaves and returns to an in-root
final regular file retains the R1 contract. Ordinary nested directory links
refuse; selected per-provider path components follow the design's explicit
in-root-directory rule.

## Work packages and ordering

| Bead | Scope / route | Start gate |
|---|---|---|
| ga-cc5ut2kr | Existing primary directory-walk containment, currently under review ga-2n56eqh8 | Existing independent pipeline; this plan never blocks or widens it |
| ga-7laj5cjj | A: overlay-source containment; needs-tests to validator, same bead to builder | Primary must land on actual main |
| ga-c68l5a62 | B: final instruction-seed read; needs-tests to validator, same bead to builder | Primary and A must land on actual main |
| ga-6qi3yi8b | D6: pack-declared explicit host-path authority; needs-mayor triage | Separate funding/owner decision; no implementation admitted |

```mermaid
flowchart LR
  P["Primary ga-cc5ut2kr actual landing"] --> A["A ga-7laj5cjj overlays"]
  A --> B["B ga-c68l5a62 seed"]
  P --> B
  D["D6 ga-6qi3yi8b separate triage"]
```

Same-store blocks edges are A to primary and completed design; B to primary
and A. They never run in reverse. The intake snapshot is primary CLOSED with
gc.work_outcome=blocked, green commit 7c38c599198593d510bf1a2de12d0642f34b4d28
on builder/ga-cc5ut2kr, review ga-2n56eqh8 in progress, actual main still at
the source pin. Closed, pushed, reviewed and GREEN do not establish landing.
Both scopes independently verify actual-main landing/source before any test or
build work and pin the real base then. They cannot build on an unmerged branch,
rewrite a prerequisite outcome or remove a dependency to obtain readiness.

### A: overlay-source acceptance

- For each source, read exactly the shared copier's selected read set through
  the architect's contained private snapshot, then run the unchanged copier.
  Preserve link-free names, bytes, exact modes, empty directories, merge,
  Kiro instruction preservation and source ordering.
- Refuse escaping/unresolvable/unsupported entries with the design's bounded
  constant-reason diagnostic. No target, link string, content or snapshot path
  disclosure. Refusal precedes all overlay streaming, including earlier valid
  sources; observe host temp cleanup, pod cleanup and no readiness signal.
- All OV-01 through OV-29 and required CP-01/CP-02 are covered. OV-19 mode
  evidence is required; unsafe provider names in OV-20 refuse before a write
  outside the private snapshot. Existing overlay behavior tests stay green.
- Carry addendum RA reason-class assertions for OV-01/02/03/05(a)/06(a)/07/14
  by package-private equality/errors.Is, not wording. A Root-open refusal cannot
  stand in for evidence that classification rejected the input.
- Require MU-01 through MU-13, MU-15 and the OV-03 one-hop-chain mutant, each
  killed by its designated test's assertion FAIL. Specifically MU-02 uses RA
  OV-14, MU-07 uses RA OV-02, MU-15 uses RA OV-01 through OV-03. A masked,
  skipped or noncompiling mutant is a gap.
- Reuse the landed primary classifier; retain exactly the architect's one
  nil-default unexported race seam with no production setter. Update the owning
  k8s AGENTS invariant in the same PR. Seed R9 final copy remains B's scope.

### B: instruction-seed acceptance

- Read AGENTS.md through the architect's workdir Root single-file path,
  replacing the final runtime.StagePath copy. Preserve missing/empty silence,
  in-root relative/absolute links, owner-write mode and Kiro preservation.
- An outside, broken, looping, directory, special or unreadable seed skips
  non-fatally with the safe existing warning and no outside bytes. A
  directory-valued seed is now skipped, a documented compatibility delta.
- All SD-01 through SD-05 run through actual staging/seed paths. SD-03
  deterministically swaps classification-to-open via the existing A seam.
  MU-14 must fail SD-03's assertion; the seed MU-09 variant must fail SD-05.
- CP-01/CP-02 and A regressions stay green. Reuse A's primitive/seam rather than
  creating another. Update the invariant and remaining R9 disposition accurately.

## Test-first and verification contract

Each scope is ONE needs-tests bead. Validator authors compiling assertion REDs
against real existing entry points, then hands that same bead to builder.
Production walker, seam or reason-class plumbing belongs to builder. If a
required case cannot compile without a future API, validator returns the exact
case/API gap to PM before production edits or partial handoff. No extra plumbing
bead, silent omitted case, compile-failure RED or no-verify push is authorized.

Use synthetic temporary roots and sentinel strings, Bazel only, named verbose
execution evidence, and the architecture's race/failure/read-set/mutation matrix.
Skips, zero matches and compile errors are not PASS. No subprocess, cluster,
live host credential path or runtime probe is admitted.

Required gates: owning unfiltered k8s target, unchanged overlay/runtime/tmux
suites, default nogo/errorlint, resource census, make bazel-sync, make check,
active staged pre-commit and make check-hooks. CP-01 allows changes only inside
internal/runtime/k8s, including that directory's BUILD and AGENTS files.

Complexity is zero growth against the actual pinned build/gate base. Never edit
engdocs/complexity-baseline.json. New helpers stay below threshold 20 (at most 19);
Start gains no branch or measured growth. The design's old Start=27 wording is
superseded by its addendum: base and head measured 48 against baseline 27, unchanged.
If the pinned base check is green, the merge check must pass. Otherwise compare
complete base/merge complexity-check output and the printed complexity-diff
comparison, allowing no worse/new/regressed or relocated-live deleted row.
Exit0 alone is not evidence; an unmeasurable comparison fails closed.

## Parent closure, residuals and independent lanes

Parent ga-0iw2cqij stays open as an unclaimed, unrouted parent-record after this
package is handed on. It closes only after primary, A and B actual landings and
PM verification of the named source-vector policy/disposition. A build/design
close or an unmerged review cannot close the security goal. Notify PM on actual
landing or a material source/API gap so it returns to intake without a passive
PM claim.

G1 is source confinement, not in-root integrity or safety of untrusted packs.
The source design derives os.Root behavior from documentation and has not run
it. Ancestor replacement, blocking FIFO swaps, mounts/platform limits, hard
links, size, provider-name oracle and explicit configured-path authority remain
named residuals. Nothing here claims a live security result.

D6 triage is separate from funded image-context D4 ga-2i0smfcb. Neither blocks
this work. D2 exec-provider harmonization stays deferred; D5 resolver work stays
conditional. ga-7h8vbxl4, A1 and CH keep their own gates; no harness/run/cluster
authorization or new dependency is created. Public wording remains neutral
containment hardening, with no sensitive host path or exploitation recipe.

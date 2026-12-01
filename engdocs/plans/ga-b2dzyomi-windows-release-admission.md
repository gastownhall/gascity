# Windows work admission and release preparation

This plan releases the existing Windows scopes whose source prerequisites have
landed and starts release configuration preparation before the last compile
repair merges. It implements mayor mail `gcg-20886529` of December 1, 2026,
under PM coordination bead `ga-b2dzyomi`.

The operator restated Windows as first priority at 15:35 UTC on December 1:
no quotas apply until Windows builds ship in a Gas City release. Standing
record `ga-6mn5ae52` carries that direction and its end condition. Every
implementation scope below retains a direct discovered-from edge to it.
No additional implementation scope duplicates the six existing beads.

## Current evidence

The source snapshot is freshly fetched `origin/main`
`c157b0e61e49062f8b6eceebae5720d9af2aed1b`, checked at 15:56 UTC on
December 1. These are source checks, not native Windows execution.

| Witness | Result |
|---|---|
| `actions/upload-artifact@` in `.github/workflows/ci.yml` | Present; grep exit 0. Native per-test logs landed through #9640. |
| `TestScanEntryPointsDefinedExactlyOncePerGOOS` in `internal/runtime/proctable` | Present; grep exit 0. |
| `runNativeBdProviderOwnedOp` in `cmd/gc/provider_owned_native_windows.go` | Present; grep exit 0. #9592 squash is `8b1c5045e04840631575ac0d9d7f3634ba530e74`. |
| `TestNativeBdProviderMirrorsTheScript` in `cmd/gc` | Present; grep exit 0. #9645 is merged at `4d7ccde70534ab473e935f42f13661362de02f1c`. |
| Typed store wrappers in the Windows session/sling owner tests | Their exact wrapper greps still exit 1. The existing joins must carry the reviewed owner hunks. |
| `.github/windows-lane/test-windows-only.txt` | Absent; cat-file exit 128. The selector scope remains necessary. |
| `cmd/gc/storage_containment_stamp_windows.go` | Absent; cat-file exit 128. The long-path follow-up cannot start. |
| Exact `./internal/platform/livefile` line in `.github/windows-lane/test.txt` | Absent; grep exit 1. The native-join landing prerequisite remains false. |

The mirror-guard build bead `ga-ckf9l493` initially read closed with
`gc.work_outcome=blocked`, despite its verified #9645 landing. PM reported
the discrepancy in peek-verified mail `gcg-20888577`. Mayor corrected it
to shipped on the squash, confirmed in `gcg-20892673` at 16:00 UTC and
independently read back from the bead. No prerequisite edge was removed.
That publication-record obstruction is cleared. The final receipt still
distinguishes source eligibility, route and target claimability.

## Existing scopes released

The architect's descriptions, named acceptance cases and reopen conditions
on each original bead remain authoritative. PM adds a Build handoff and the
current source receipt to each same bead.

| Bead | User result | Route |
|---|---|---|
| `ga-c9fooii1` | Native session coverage with the three reviewed typed-store owner repairs | `ready-to-build` to builder |
| `ga-8493vzq8` | Native sling coverage with the reviewed typed-store owner repair | `ready-to-build` to builder |
| `ga-4cdgrbt6` | Transitional selection and strict by-name verification for default-tag Windows-only tests | `needs-tests` to validator, then the same bead to builder |
| `ga-979ytp0s` | Recovery follows the script's data-root and storage-stall behavior | `needs-tests` to validator, then the same bead to builder |
| `ga-dio5jg1p` | Config classification and child shared-server pin follow the script | `needs-tests` to validator, then the same bead to builder |
| `ga-bu9gyjjq` | Init, fresh-directory anchor, identity and helper guard follow the script | `needs-tests` to validator, then the same bead to builder |

The joins measure on scratch draft PRs closed unmerged, preserve the existing
per-test POSIX constraint rules, and deliver their own PR-head native logs.
Session must account for all 20 named owners; sling must account for both
named owners. Whole-package failures that require a port return to the
architect rather than growing the join. List edits rebase over each other.

The selector retains its default-tag-only scope and architect ruling 3
amendment; tagged files are not silently added. Workflow and hash changes
remain limited to the architect's specified step. Its real successful and
deliberately failing scratch runs remain acceptance evidence.

The provider reconciliation scopes use the script as the Linux oracle,
untagged helpers and thin Windows glue. They add no Windows-only cmd/gc
test. Recovery keeps the documented fail-open warning on Windows today.
Init and config share one pin helper; the later landing rebases and removes
any duplicate as their existing contracts require. The three scopes may
proceed independently and must refresh their common mirror tables when
landing.

Tests precede implementation on each needs-tests bead; validator hands the
same bead onward. There is no second build bead behind a test bead.
Required checks remain Bazel-based, with exact named PASS evidence,
`make check`, active hooks and required real CI accounts. Complexity is
zero growth against the pinned base under the applicable base-green or
base-red comparison rule; no feature edits
`engdocs/complexity-baseline.json`.

## Release preparation begins now

Original release goal `ga-7y1y2b5t` becomes an unclaimed parent record for
landing and shipment. Its existing prerequisite edges remain. Its sole
release-configuration implementation scope is `ga-2qmjd8um`, routed
`ready-to-build` to builder, with discovered-from provenance to the
release goal and standing operator record. It has no start dependency on
the remaining compile landing or behavior reconciliation.

The requested product artifacts are Windows amd64 and arm64 zip archives
containing `gc.exe` and `gc-write-mint.exe`. The write-grant minter is
useful to Windows clients and has no platform source restriction.
`gc-osc7501` remains on its existing Linux/darwin platforms: its command
source explicitly requires those platforms and provides the PTY companion.
`gc-archive` is an archive ID in GoReleaser, not a fourth command.

Acceptance for the preparation scope:

1. Windows zip selection is present for both architectures; Linux/darwin
   archives and all existing version, linker, snapshot and checksum
   conventions retain their behavior.
2. A non-publishing snapshot produces both Windows zips and checksums.
   Inspect the archive contents and record the exact source commit and
   architectures.
3. Required Windows lane checks are green at the final PR head. Native
   evidence is described only for what actually ran.
4. Start configuration and available checks now. If the snapshot encounters
   the baseline containment compile failure, retain the prepared work and
   record the failure; after `ga-3ail4o4w` lands, refresh and finish the
   snapshot and final-head checks before reporting PASS.
5. Carry the release parent's existing behavior and shipment guards into
   review/deploy. A prepared configuration or PR is not a shipped release.

The parent still waits on provider reconciliation `ga-bu9gyjjq`,
`ga-dio5jg1p`, `ga-979ytp0s` and their architecture record
`ga-3sj6rd1a`, unless mayor explicitly supersedes those shipping guards.
This plan does not reinterpret the instruction to start now as authority to
publish before those guards hold. Mayor/MPR owns merges and release
authorization; this work creates no release tag or upload.

## Work that remains gated

`ga-6xradhwf` retains its two actual-main witnesses: the livefile list
membership and the containment stamp file. They are both still absent at
this snapshot. Existing PR #9646 evidence does not satisfy a landing
witness. PM neither starts that follow-up nor duplicates it.

The last compile repair `ga-3ail4o4w` remains on its existing deploy path;
its hold clearance is not a source landing. The release preparation can
start while it is in flight.

## Completion evidence

The PM coordination bead closes only after this exact artifact is
committed and scoped-clean, its branch is pushed and independently
verified, each handoff route is read back, and target claimability is
reported with the target check's time. Mail receipts are peek-verified.
The release parent retains no PM claim or needs-pm intake label.


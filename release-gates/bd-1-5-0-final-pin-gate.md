**Verdict:** **PENDING** (release assets, inventory regeneration, review and PR CI outstanding)

# bd / beads v1.5.0 pin release gate

Evaluated 2026-12-30 for gc 1.6.0: move gc's bd and beads pins from
v1.5.0-rc.3 to the v1.5.0 release. The rc.3 pin and its gate are
gascity#10433 (`release-gates/bd-1-5-0-rc-3-pin-gate.md`); this change is
stacked on its backport to release/v1.6.0.

- Base: `release/v1.6.0@00bfc917ff` (after gascity#10439, on the backports of
  gascity#10422 and gascity#10433).
- Linked beads: `v1.5.0` (tag object `51857b1576`, commit
  `2d9668b9468081f21b0c1d73fe0afb8672348f3d` on release/1.5.0). v1.5.0
  is v1.5.0-rc.3 plus its version bump.
- `merge_validation`: PR CI must validate the merge against the base current
  at merge time.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PENDING. |
| 2 | Acceptance | PENDING. See "Acceptance" below. |
| 3 | Tests and required CI | PENDING. |
| 4 | Review findings | PENDING. |
| 5 | Clean branch | PENDING. |
| 6 | Merge and build | PENDING. |
| 7 | One theme | PASS. One pin move, rc.3 to the release. |

## Acceptance

- Pins: go.mod/go.sum (`v1.5.0`), deps.env `BD_VERSION` and
  `BD_CURRENT_VERSION` (`v1.5.0`) and `BD_CURRENT_REF`, the five workflows'
  `BD_VERSION` (cipolicy's nightly execution hash recomputed, `BD_VERSION`
  value only), the devcontainer note, the docs pins, and the integration
  suite's module literal.
  - `install-bd-archive.sh` gains the four v1.5.0 SHAs from the release's
    `checksums.txt`, each to be verified by download. Earlier releases' rows
    stay.
  - The Bazel current cell `bd_bin_v1_5_0` (the release's `linux_amd64`
    tarball) replaces `bd_bin_v1_5_0_rc_3` in every label and runfile name.
  - The agent image builds bd from the tag commit's source archive
    (`BD_SOURCE_SHA256` from two downloads that agree).
- Inventory: `internal/bdflags/inventory/bd-1.5.0.json(.gz)` is to be the
  unedited output of `internal/bdflags/inventorygen/generate.sh` at the tag.
  Expected: only `version` (1.5.0) and the provenance commit differ from
  rc.3's.
- The pinned build label follows the inventory's `version`, so the tests
  that name it as a literal name 1.5.0. A 1.5.0 prerelease is below the new
  pin for the pinned-subset rule; one whose help matches the pinned tree is
  still an exact match.
- Schema: expected unchanged (v75/32, series "1.5", floor 75).

## Test evidence

Pending.

## Required CI accounting

Pending the PR's first CI run.

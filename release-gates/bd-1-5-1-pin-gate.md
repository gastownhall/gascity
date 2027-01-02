**Verdict:** **PENDING** (release assets, inventory regeneration, review and PR CI outstanding)

# bd / beads v1.5.1 pin release gate

Evaluated 2026-12-30 for gc main: move gc's bd and beads pins from
v1.5.0-rc.3 to v1.5.1. main pins rc.3 (gascity#10433); the v1.5.0 pin went
to release/v1.6.0 only (gascity#10445), so this moves main from rc.3 to
v1.5.1 directly.

- Base: `origin/main@2e721f6199`.
- Linked beads: `v1.5.1` (tag object `4d3a298eb1`, commit
  `cdca88866aa12d50bbee4dd5fdef70593828c735`, the release/1.5.0 tip). v1.5.1
  is v1.5.0 plus beads#9063 (`internal/managedroot`), which fixes a race in
  how bd re-binds a proxied-server workspace's Dolt root password.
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
| 7 | One theme | PASS. One pin move, rc.3 to v1.5.1. |

## Acceptance

- Pins: go.mod/go.sum (`v1.5.1`), deps.env `BD_VERSION`,
  `BD_CURRENT_VERSION` (`v1.5.1`) and `BD_CURRENT_REF`, the five workflows'
  `BD_VERSION` (cipolicy's nightly execution hash recomputed, `BD_VERSION`
  value only), the devcontainer note, the docs pins, and the integration
  suite's module literal.
  - `install-bd-archive.sh` gains the four v1.5.1 SHAs from the release's
    `checksums.txt`, each verified by download. Earlier releases' rows stay.
  - The Bazel current cell `bd_bin_v1_5_1` (the release's `linux_amd64`
    tarball) replaces `bd_bin_v1_5_0_rc_3` in every label and runfile name,
    `GC_TEST_BD_BIN` included.
  - The agent image builds bd from the tag commit's source archive
    (`BD_SOURCE_SHA256` from two downloads that agree).
- Inventory: the bd 1.5 inventory moves from `bd-1.5.0.json(.gz)` to
  `internal/bdflags/inventory/bd-1.5.1.json(.gz)`, since an inventory id names
  the release it records (`TestEveryInventoryVersionIsInItsSeries`). Its
  content is the unedited output of `internal/bdflags/inventorygen/generate.sh`
  at the tag: against the previous bd 1.5 inventory only `version` (1.5.1) and
  the provenance commit differ. Every reference to the id moves to
  `bd-1.5.1`.
- The pinned build label follows the inventory's `version`, so the tests
  that name it as a literal name 1.5.1. Older bd 1.5 builds with the pinned
  tree (1.5.0, 1.5.0-rc.3, 1.5.0-rc.2) are below the new pin for the
  pinned-subset rule and are still exact matches of `bd-1.5.1`
  (`TestBdOlder15BuildsStayExactMatchesOfBd151`).
- An override record is found by the binary's path and digest; its
  `series_inventory` is a label. A record naming `bd-1.5.0` still admits a
  build that reports 1.5.1 or later, judged against `bd-1.5.1`; a build
  below the new pin whose tree differs is refused, with no override offered
  (`TestBdOverrideRecordNamingTheOldSeriesInventory`). The CHANGELOG's
  Upgrading Notes say so.
- Schema: expected unchanged (v75/32, series "1.5", floor 75).

## Test evidence

Pending.

## Required CI accounting

Pending the PR's first CI run.

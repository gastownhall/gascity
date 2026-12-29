**Verdict:** **PENDING** (review and PR CI outstanding)

# bd / beads v1.5.0-rc.3 pin release gate

Evaluated 2026-12-29 for gc 1.6.0: move gc's bd and beads pins from
v1.5.0-rc.2 to v1.5.0-rc.3. The rc.2 pin and its gate are gascity#10349
(`release-gates/bd-1-5-0-rc-2-pin-gate.md`); this change follows it.

- Base: `origin/main@b2939fa6fd`.
- Linked beads: `v1.5.0-rc.3` (tag object `07bef39151`, commit
  `46c1415cb778952fc34498d1d4082e5d2ce3b8c6` on release/1.5.0). Since rc.2
  (`441f485f2fb9`), release/1.5.0 gained the backports beads#9015, #9022,
  #9024, #9028, #9029, #9033 and #9035, the test-only backports #9017,
  #9027 and #9032, and the rc.3 release-prep commit the tag points at
  (beads#9049).
- `merge_validation`: PR CI must validate the merge against the base current
  at merge time.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PENDING. |
| 2 | Acceptance | PASS. See "Acceptance" below. |
| 3 | Tests and required CI | Local runs below. PR CI PENDING. |
| 4 | Review findings | PENDING. |
| 5 | Clean branch | PASS. The worktree was clean apart from this change when it was committed. |
| 6 | Merge and build | PASS. `go build ./...`, `go vet ./...` and `GOOS=windows go vet ./cmd/gc` are clean; Bazel builds `//cmd/gc:gc` and the beads module with both patches applying unchanged. |
| 7 | One theme | PASS. One pin move, rc.2 to rc.3, and the adopt-notice wording it forces. |

## Acceptance

- Pins: go.mod/go.sum (`v1.5.0-rc.3`), deps.env `BD_VERSION` and
  `BD_CURRENT_VERSION` (`v1.5.0-rc.3`) and `BD_CURRENT_REF` (`46c1415cb778`),
  the five workflows' `BD_VERSION` (cipolicy's nightly execution hash
  recomputed, `BD_VERSION` value only), the devcontainer note, the docs pins,
  and the integration suite's module literal.
  - `install-bd-archive.sh` gains the four rc.3 SHAs from the release's
    `checksums.txt` (sha256 `bef151e7c86e9aac...`, 9 lines), each matching a
    `sha256sum` of a fresh download. Earlier releases' rows stay.
  - The Bazel current cell `bd_bin_v1_5_0_rc_3` (the release's `linux_amd64`
    tarball) replaces `bd_bin_v1_5_0_rc_2` in every label and runfile name,
    `GC_TEST_BD_BIN` included. The prev cell stays on bd 1.4.0.
  - The agent image builds bd from the tag commit's source archive
    (`BD_SOURCE_SHA256` from two downloads that agree), with its security
    test.
- Module graph: beads' go.mod is unchanged between rc.2 and rc.3, so gc's
  go.mod changes only the beads line and go.sum only beads' two lines;
  `go mod tidy -diff` is empty.
- Schema: rc.3 adds no migration (the newest main and ignored migrations are
  still 0075 and 0032). The cursors stay v75/32, the series "1.5" and the
  floor 75.
- Inventory: `internal/bdflags/inventory/bd-1.5.0.json(.gz)` is the unedited
  output of `internal/bdflags/inventorygen/generate.sh` at the tag. It
  differs from rc.2's only in `version` (1.5.0-rc.3) and the provenance
  commit; the Go version (go1.27.5), cobra (v1.10.2), pflag (v1.0.10) and
  build tags (`gms_pure_go`) are unchanged, and so is every command, alias
  and flag. rc.3 changes no command, flag or help text.
- The pinned build label moves with the inventory's `version`: tests of the
  pinned-subset rule and of the operator override that name it as a literal
  now name 1.5.0-rc.3. A bd 1.5.0-rc.2 is below the new pin, so the
  pinned-subset rule no longer applies to it, but its help is byte-identical
  to rc.3's and it is still admitted as an exact match of bd-1.5.0.
- Contract corpus: re-vendored from the release's corpus tarball, verified
  against `checksums.txt`. It is byte-identical to rc.2's.

## Beads changes since rc.2, and what each means for gc

- beads#9033 (backport of #9025) rewrites the remote-migrate adopt stops. A
  plain adopt now says this bd's `bd dolt pull` stops on the same refusal
  and names the pull of the bd release the clone was upgraded from; a
  lossless adopt names this bd's `bd dolt pull` when that pull fast-forwards,
  and otherwise the older release's pull. None suggests `bd bootstrap` any
  more. gc's adopt notice used to name `bd dolt pull` and add that bd's
  suggested `bd bootstrap` re-clone fails on a shared server. It now reads
  bd's message: when the message suggests `bd bootstrap` (a line, or a
  `--json` options command, that is exactly that command, as bd 1.4.x and
  1.5.0-rc.2 print it), the notice is unchanged; otherwise it defers to the
  pull bd names. A mention of bootstrap that is not a suggestion (rc.3's
  agent directive) does not count.
- beads#9029 (backport of #9021) adds a note to the consent and gate
  refusals when a pull skipped fetching a peer-backed `origin`, and
  dolt.local-only wording for the remedies. Every rc.3 rendering of the
  gate and consent messages classifies as the matching rc.2 fixture does
  (the ten fixtures, plus twelve rc.3-only variants), the consent strip
  still removes only the recommendation lines, and every phrase gc matches
  on is still in rc.3.
- beads#9028 (backport of #9011) leases a held claim that has no lease. gc's
  claim tests pass against the rc.3 library.
- beads#9015 (backport of #9009) bounds `GOMAXPROCS` at 4 for short bd
  commands; `bd serve` and `db-proxy-child` keep the runtime default. gc
  never sets `GOMAXPROCS` for bd.
- beads#9035 (backport of #9020) prints remote URLs without credentials;
  beads#9022 and #9024 fix `bd auth status` and `bd remote logout`. A split
  city's `gc bd` refuses `auth` and `remote`.

## Test evidence

All runs are local, on the host toolchain (Go 1.27.5); Bazel ran locally.
"rc.3 bin" is the published v1.5.0-rc.3 `linux_amd64` binary (`bd version
1.5.0-rc.3 (46c1415cb: HEAD@46c1415cb778)`).

| Lane | Command (abridged) | Result |
|---|---|---|
| Build | `go build ./...`, `go vet ./...`, `GOOS=windows go vet ./cmd/gc`, `go mod tidy -diff` | PASS |
| Unit | `go test -count=1` over `internal/bdflags/...`, `internal/testenv/...`, `internal/beads/contract/...`, `scripts/...`, `test/docsync/...` | PASS |
| Unit | `go test ./cmd/gc` for the inventory, pinned-subset, override, split-allowlist, class-flip, doctor and schema-notice families | PASS |
| Adopt notice | `TestBdAdoptNoticeFollowsTheRemedyBdNames`: rc.3 adopt stops (plain, lossless by pull, lossless by the older release; direct and proxied; remote sync on and off; text, text with the agent directive, and `--json`) defer, and a lossless adopt by the older release gets exactly the deferral, with no claim that this bd's pull adopts it; rc.2's verbatim text and `--json` adopt stops keep the caveat. `TestBdStopAdoptLineOnlyForAnAlreadyMigratedRemote` keeps a forked schema free of both lines | PASS; the substring, bare-line-only, caveat-always and caveat-never mutants each fail it |
| Real binary | gc's own resolution on a scratch city: rc.3 bin, published rc.2 bin, source-built rc.2 | PASS: each an exact match of bd-1.5.0, 333 help paths, 8 identity probes, 0 failures, 0 differences; cobra v1.10.2 and pflag v1.0.10 as released modules |
| Real binary | `gc bd` on a split city whose bd is the rc.3 bin | PASS |
| Pin ties | `TestBDVersionPins`, `TestCheckBDRangeCeiling`, `TestBdContractCellsRunTheDepsEnvPins`, `TestAgentImageRebuildsBDAndGCWithPatchedGRPC`, cipolicy | PASS |

## Required CI accounting

Pending the PR's first CI run.

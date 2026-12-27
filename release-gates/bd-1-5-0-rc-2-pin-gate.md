**Verdict:** **PENDING** (review and PR CI outstanding)

# bd / beads v1.5.0-rc.2 pin release gate

Evaluated 2026-12-27 for gc 1.6.0: move gc's bd and beads pins from
v1.5.0-rc.1 to v1.5.0-rc.2. The beads 1.5 link itself, and its gate, are
gascity#10314 (`release-gates/bd-1-5-0-pin-gate.md`); this change is stacked
on it.

- Base: `origin/main@974c790fd73bee4be74aee27f16089f0f26d638d` plus
  gascity#10314 at `2c8202c4cdbf181b0a5d3ea7c84cf30a1391ba1e`.
- Linked beads: `v1.5.0-rc.2` (tag object `38883fcad7`, commit
  `441f485f2fb9f6bf6fe3fdfa81b92165c682a394` on release/1.5.0). Since rc.1
  (`47964734fc0a`), release/1.5.0 gained beads#8978, #8980, #8971,
  #8990 and #8993, and the rc.2 release-prep commit the tag points at
  (beads#8999).
- `merge_validation`: PR CI must validate the merge against the base current
  at merge time.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PENDING. |
| 2 | Acceptance | PASS. See "Acceptance" below. |
| 3 | Tests and required CI | Local container runs below. PR CI PENDING. |
| 4 | Review findings | PENDING. |
| 5 | Clean branch | PASS. The worktree was clean apart from this change when it was committed. |
| 6 | Merge and build | PASS. `go build ./...`, `go vet ./...` and `GOOS=windows go vet ./cmd/gc` are clean; Bazel builds `//cmd/gc:gc`, the beads module (both patches applying unchanged) and its drift filegroups. |
| 7 | One theme | PASS. One pin move, rc.1 to rc.2, and the command-tree decisions it forces. |

## Acceptance

- Pins: go.mod/go.sum (`v1.5.0-rc.2`), deps.env `BD_VERSION` and
  `BD_CURRENT_VERSION` (`v1.5.0-rc.2`) and `BD_CURRENT_REF` (`441f485f2fb9`),
  the five workflows' `BD_VERSION` (cipolicy's nightly execution hash
  recomputed, `BD_VERSION` value only), the devcontainer note, and the
  integration suite's module literal.
  - `install-bd-archive.sh` gains the four rc.2 SHAs from the release's
    `checksums.txt`, each verified by download.
  - The Bazel current cell `bd_bin_v1_5_0_rc_2` (the release's `linux_amd64`
    tarball) replaces `bd_bin_v1_5_0_rc_1` in every label and runfile name,
    `GC_TEST_BD_BIN` included. The prev cell stays on bd 1.4.0.
  - The agent image builds bd from the tag commit's source archive
    (`BD_SOURCE_SHA256` from two downloads that agree), with its security
    test.
- Module graph: beads' go.mod adds `github.com/zalando/go-keyring`,
  `github.com/godbus/dbus/v5` and `github.com/danieljoos/wincred` for bd's
  keychain support. No package gc links imports them, so gc's go.mod changes
  only the beads line and go.sum only beads' two lines; gascity is still
  beads' only requirer.
- Schema: rc.2 adds no migration. The cursors stay v75/32 and the series
  floor 75, and the drift tests pass against the rc.2 module.
- Inventory: `internal/bdflags/inventory/bd-1.5.0.json(.gz)` is the unedited
  output of `internal/bdflags/inventorygen/generate.sh` at the tag. It adds
  `disconnect`, `remote` with `add`, `default`, `list`, `login`, `logout`,
  `providers`, `remove`, `show`, `status` and `whoami`, and the global
  persistent `-R`/`--remote`; `call` and `bdp call` gain
  `--named-arguments`. The published rc.2 binary matches it (333 visible
  commands). A bd 1.5.0-rc.1 binary no longer matches the pinned bd-1.5.0
  tree, so a split city's `gc bd` refuses it; rc.1 shipped in no gc release.
- `-R` and `--remote` join gc's global value flags
  (`TestGlobalValueFlagsIsComplete`), so a verb scanner skips the flag's
  value instead of reading it as the verb. The per-command flag manifest
  needs no change (`TestBdFlagManifestCurrent` passes against the published
  binary).
- Split cities refuse `remote` and `disconnect` until vetted, and
  `remote login` with its own reason (it can read a token from stdin or run
  a credential helper's login, input no agent session answers). The global
  `-R`/`--remote` is refused wherever it appears, as `--remote` already
  was; the split-storage runbook's refusal table names it.
- rc.2 has a second way to send one command to a named service: a qualified
  `//NAME/ID` operand of `show`, `update`, `close` or `delete` (beads
  `cmd/bd/qualified.go`, `planQualified`), which bd honours even with
  `BEADS_DIR` and `BD_NO_PERSONAL_REMOTES` set. Review found that split
  cities forwarded it. Split cities now refuse such an operand wherever it
  appears among those verbs' operands, under their aliases and after `--`
  too. `planQualified` reads only positional operands: a `show --id` value is
  a literal local id, and bd itself refuses a `//` line in
  `delete --from-file`. The `bdp` verbs it also reads are refused outright.
- Contract corpus: re-vendored from the release's corpus tarball, verified
  against `checksums.txt`. It is byte-identical to rc.1's.

## Beads changes since rc.1, and what each means for gc

- beads#8971 (named services and accounts for v0 HTTP and BDP): the `remote` and
  `disconnect` commands and the global `-R`/`--remote`, handled above.
- beads#8993 makes the beads HTTP client re-apply metadata filters a server
  ignored, and refuse a metadata-filtered count from such a server with an
  unsupported-operation error. gc's own refusal to act on rows outside a
  requested metadata filter (gascity#10334) and its reading of a federated
  leg that refuses a metadata-filtered read as empty (gascity#10340) compose
  with it: their tests pass against the rc.2 library.
- beads#8978 rewrites bd's migrate remedies to name `bd migrate schema --force`.
  gc's product code does not parse that text, and its own remedies already
  name `bd migrate schema` and `bd migrate schema --force`. The refusal
  phrases the open schema-notice change (gascity#10295) classifies on are
  unchanged in rc.2.
- beads#8980 lets `bd dolt pull` adopt a remote another clone migrated. gc never
  runs `bd dolt pull`, and a split city's `gc bd` refuses it.
- beads#8990 holds `bd serve`'s server-mode proxy child by serve's process
  identity (`db-proxy-child --owner-pid/--owner-birth`). gc never launches
  `bd serve`, proxied-server workspaces are unchanged, and gc's proof that a
  sql-server belongs to a live bd proxy reads only the `db-proxy-child` verb
  and `--root`, so the extra flags do not change it.

## Required riders

No gc release may pin rc.2 without both of these merged:

- gascity#10294 keeps an exported `BD_REMOTE` out of gc's bd and its agent
  sessions;
- gascity#10335 pins bd's personal-remote opt-out (`BD_NO_PERSONAL_REMOTES`)
  for gc's bd, its agents, orders and gates.

Together they close bd 1.5's ambient named-remote selection for gc's own
processes. Without `-R`, bd 1.5 picks a named remote from `BD_REMOTE`, from a
directory's `bd connect NAME` binding, or, outside a workspace, from the
user's default remote. It skips that only when `BEADS_DIR` (or `BEADS_DB` or
`BD_DB`) names a workspace or `BD_NO_PERSONAL_REMOTES` is set (beads
`cmd/bd/remote.go`, `ambientRemote`). A city-scoped agent session runs raw bd
with `BEADS_DIR` explicitly unset (`cmd/gc/template_resolve.go`), so without
the riders a user's personal registry can redirect that session's bd to
another service.

## Test evidence

All runs are local and in containers: `golang:1.27.5-bookworm` with
`libicu-dev`, `GOTOOLCHAIN=local`, `GOEXPERIMENT=nogreenteagc`. Bazel 9.3.1
ran locally with no remote execution. "rc.2 bin" is the published
v1.5.0-rc.2 `linux_amd64` binary.

| Lane | Command (abridged) | Result |
|---|---|---|
| Build | `go build ./...`, `go vet ./...`, `GOOS=windows go vet ./cmd/gc` | PASS |
| Unit | `go test -count=1` over readywork, `internal/beads/...`, `internal/bdflags/...`, `internal/doctor/...`, `internal/testenv/...`, `test/docsync/...` | PASS |
| Unit | `go test ./cmd/gc` for the split-allowlist, class-flip, inventory, metadata-defense, ready-leg, claim, HTTP-backend and `bd init` families (605 tests selected by name), including `TestGcBdSplitAllowlistIsDocumented` | PASS |
| Pin ties | `TestBDVersionPins`, `TestCheckBDRangeCeiling`, `TestBdContractCellsRunTheDepsEnvPins`, `TestAgentImageRebuildsBDAndGCWithPatchedGRPC`, cipolicy | PASS |
| bdflags integration | `go test -tags integration ./internal/bdflags` with the rc.2 bin | PASS: matches bd-1.5.0 (333 visible commands); flag and verb freshness pass |
| Conditional release | `TestBdStoreReleaseIfCurrentAgainstRealBd`, `GC_REQUIRE_BD_CONDITIONAL_RELEASE=1`, rc.2 bin | PASS |
| Split judge | `TestInitJudgeSplitBDMatchesGcBdVerdictOnRealBinaries` with the rc.2 bin (emulated runfiles) | PASS: judged bd-1.5.0; module metadata `v1.5.0-rc.2` |
| `bd init` adoption | `TestGcBeadsBdProviderOwnedRealInitDoesNotAdoptOriginDoltHistory` and `...IgnoresAncestorBeadsWorkspace`, rc.2 bin and Dolt 2.6.0, `GC_FAST_UNIT=0` | PASS, direct and proxied |
| Unchanged by this PR | `go test ./internal/config/` | 7 tests fail identically on main `974c790fd7`, on gascity#10314 and here in this root container (site-binding failure injection, federated work-query shells); CI runs them |
| Bazel | build of `@com_github_steveyegge_beads//:beads`, the five drift filegroups, `@bd_bin_v1_5_0_rc_2//:bd` and `//cmd/gc:gc`; gazelle sync; `//:go_format_test` | PASS; no BUILD drift |

## Required CI accounting

Pending the PR's first CI run.

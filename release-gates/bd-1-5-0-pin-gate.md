**Verdict:** **PASS**

# bd / beads 1.5 link release gate

Evaluated 2026-12-27 for gc 1.6.0: link the beads 1.5 library and move every
bd anchor gc keeps with it.

- Base: `origin/main@974c790fd73bee4be74aee27f16089f0f26d638d`. The branch
  was rebased from `a389789c5255f9262bc4fe39695c03d2efab9641` to
  `d485bc27a20ed275c700351265be46db8b164af7` and then to this base. Both
  rebases applied without a conflict, and each left every file's diff and the
  whole diff unchanged. The patch-ids below are
  `git diff --full-index <base> <head> | git patch-id --stable`. They use
  `--full-index` because the branch carries a binary `.gz`, and an
  abbreviated `index` line makes the value depend on the clone.
  - First rebase: `a389789c52..2f7ce49505` and `d485bc27a2..52821ff8ab` are
    both `37f21b2441fdcdce8613a955f0f8e74c876aca58`.
  - Second rebase: `d485bc27a2..bb74016ee0` and `974c790fd7..55e5cb3fb1` are
    both `15c525cdf6290cddb9b58bbd5da6da7bc1ca7ec2`.
  - Between the rebases, the delta-review fold commit changed the diff from
    `37f21b2441` to `15c525cdf6`.
  - The merged head, `974c790fd7..2c8202c4cd`, is
    `ace0bfd887b8728bb9bc180f32db5c283febea33`, because its PASS commit edits
    this record.
- Linked beads: `v1.5.0-rc.1` (tag object `f8eeea3c79`, commit
  `47964734fc0a132cfaf95fc64f88cd53a36acd3a` on release/1.5.0). release/1.5.0
  was cut at `eaf5b2b835d55dffa586855d217f6dbbd76aa45a`; after the cut it
  gained only a CI-only BUILD env pin (`ba38898b5934`) and the release-prep
  commit (CHANGELOG, `cmd/bd/info.go`, version stamps) the tag points at.
- The release's published assets back every binary pin:
  - `BD_VERSION`, the five workflows and the devcontainer note;
  - the four `install-bd-archive.sh` SHAs, taken from the release's
    `checksums.txt` and each verified by download;
  - the Bazel current cell `bd_bin_v1_5_0_rc_1` (`linux_amd64`);
  - the vendored contract corpus, from the release's corpus tarball, verified
    against `checksums.txt`.
- `merge_validation`: PR CI must validate the merge against the base current
  at merge time.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS. An independent review at `391436294a` approved with nits and no must-fix ([review](https://github.com/gastownhall/gascity/pull/10314#issuecomment-8117880072)); a delta review at `2f7ce49505` approved with nits ([delta](https://github.com/gastownhall/gascity/pull/10314#issuecomment-8118605626)). Every later change is a rebase that left the diff unchanged (the same full-index patch-id) or a docs-only fold of those nits. |
| 2 | Acceptance | PASS. See "Acceptance" below. |
| 3 | Tests and required CI | PASS on the local container runs and the real-bd lanes below, and on PR CI at every reviewed head (see "Required CI accounting"). |
| 4 | Review findings | PASS. No must-fix. The nits are folded in, or explained in the PR body. |
| 5 | Clean branch | PASS. The worktree was clean apart from this change when it was committed. |
| 6 | Merge and build | PASS. Builds clean on the base: `go build ./...`, `go vet ./...`, and Bazel `//cmd/gc:gc` with both beads patches applying unchanged. |
| 7 | One theme | PASS. One dependency link and the changes it forces. The operator-facing consent notice, the BD_REMOTE scrub and the docs follow in stacked PRs. |

## Acceptance

- Pin: go.mod/go.sum (`v1.5.0-rc.1`), and deps.env
  `BD_VERSION`/`BD_CURRENT_VERSION=v1.5.0-rc.1` and `BD_CURRENT_REF`
  (`47964734fc0a`).
  - The agent image's bd source (`BD_SOURCE_REF`, `BD_SOURCE_SHA256`,
    `BD_BUILD`) and its security test.
  - `install-bd-archive.sh`, the Bazel `bd_bin_v1_5_0_rc_1` archive, and every
    label and runfile name that named `bd_bin_v1_4_2`.
  - The five workflows' `BD_VERSION`, with the cipolicy nightly execution hash
    recomputed (`BD_VERSION` value only).
  - The integration suite's module literal, and `GC_TEST_BD_BIN` for
    `//internal/beads:beads_test`.
  - `go mod graph` lists gascity as the only requirer of beads. beads' go.mod
    is byte-identical to v1.4.2's, so no other module moves.
  - The link was first made as the pseudo-version of release/1.5.0's tip, and
    moved to the tag once it existed; the code is the same commit.
- Contract corpus: re-vendored from the release (`make sync-bd-corpus`'s
  steps). The 34 blobs gc had are byte-identical to v1.4.2's. 1.5 adds 62
  blobs, and the manifest grows accordingly.
- Binary size: CI measured the hermetic `//cmd/gc` at 231,165,584 bytes for
  the PR merged onto main, over the 230,000,000 cap that main itself still
  met. On current main the link adds about 1.2-1.7 MB, mostly beads 1.5's
  larger HTTP client (`internal/httpapi/spec` and the `httpclient` packages),
  which main links since #10174. Against the PR's first base
  (`a389789c52`, from before #10174) it adds only about 250 KB in the
  hermetic build (this PR's first local measurement: 228,210,512 to
  228,460,464 bytes), or about 330 KB in a release-shape
  (`CGO_ENABLED=0 go build -trimpath`) build.
  `check_native_dependency_surface_test` is re-baselined to 244,000,000, the
  same ~5.5% headroom over the CI measurement.
- `BD_PREV_VERSION` and the floor stay at v1.4.0. gc never migrates a store
  across a beads series, so a bd 1.4.x store stays at v74/31. The native-store
  preflight blocks a store behind the linked v75/32 and falls back to the
  city's bd, and a bd 1.4.x keeps serving that store.
- Bazel patches: `beads_pure.patch` and `beads_migrations.patch` apply
  unchanged.
  - Gazelle's generated root deps are identical at the new commit.
  - Every file the drift filegroups name still exists.
  - `embeddeddolt` is still imported only by `beads_cgo.go`.
  - `embeddeddolt` drops out of `deps(@com_github_steveyegge_beads//:beads, 1)`
    under `--@rules_go//go/config:pure`.
- Ceiling: `bdSupportedMaxExclusive` is now 1.6.0, the linked series plus one
  minor (`checkBDRangeCeiling`, with rows for the 1.5 tag, rc and
  pseudo-version shapes).
- Inventory: `internal/bdflags/inventory/bd-1.5.0.json(.gz)` is the unedited
  output of `internal/bdflags/inventorygen/generate.sh` at the tag commit.
  - It is identical, except for `version` and `provenance.commit`, to a dump
    of the release-branch tip before the prep.
  - It covers `bd auth status|token|login|logout`.
  - It has no `bd remote` and no global `-R/--remote`.
- The flag manifest gains `list --include-all-types`, `show --head`,
  `ready --ttl` and `update --ttl`.
- Split cities refuse bd 1.5's new `auth`, `bdp`, `call`, `pull`, `reflect`,
  `asbuilt` and `stdlib` until vetted. `auth login` carries its own reason.
- Schema cursors are 75/32, series "1.5", floor 75. The proxied lane's pinned
  pair is the same constants. The ignored-lane sentinels are unchanged from
  1.4.2.
- `bd init`: every bd init gc spawns runs with `BD_NO_REMOTE_ADOPT=1`, and no
  other bd command gets it. bd 1.4.x has no `--no-adopt` flag on init and
  ignores the variable.
- Consent: see "Real-bd lanes" for the fixtures checked.

## Test evidence

All runs are local and in containers: `golang:1.27.5-bookworm` with
`libicu-dev`, `GOTOOLCHAIN=local`, `GOEXPERIMENT=nogreenteagc`. Bazel 9.3.1
ran locally with no remote execution. The real bd 1.5 is a source build of the
pinned commit (cgo, `gms_pure_go`, as the release builds it). bd 1.4.0, bd
1.4.2 and Dolt 2.6.0 are the SHA-verified release archives.

| Lane | Command (abridged) | Result |
|---|---|---|
| Build | `go build ./...`, `go vet ./...`, `GOOS=windows go vet ./cmd/gc` | PASS |
| Unit | `go test -count=1` over `./internal/beads/...`, `./internal/bdflags/...`, `./internal/doctor/...`, `./internal/testenv/...`, `./internal/rollout/...`, `./cmd/genschema/...`, `./test/docsync/...` | PASS |
| Unit | `go test -count=1 ./scripts/...`, `./scripts/cipolicy` | PASS, except seven go-test-observable timing tests that fail identically on the base in this image |
| Unit | `go test ./cmd/gc` for the range, credential-method, supervisor, readiness, split allowlist, class-flip and inventory families (340 tests), and the `bd init` families | PASS |
| Unit | `GC_FAST_UNIT=1 go test ./cmd/gc` (whole package) | 267 failures in a root container. 266 fail identically on the untouched base when rerun in the same image. The other one (`TestOrderRunAcceptsSuppliedRequiredVar`) passes on rerun, both on base and with this change. No failure is attributable to the change. |
| bdflags integration | `go test -tags integration ./internal/bdflags` with the real bd 1.5 | PASS: `TestBdCommandInventoryCurrent` matches bd-1.5.0; `TestBdFlagManifestCurrent` and `TestBdTopLevelVerbsCurrent` pass |
| Release bd | The published v1.5.0-rc.1 `linux_amd64` binary: `TestBdCommandInventoryCurrent`/`TestBdFlagManifestCurrent`/`TestBdTopLevelVerbsCurrent`, `go version -m`, `TestInitJudgeSplitBDMatchesGcBdVerdictOnRealBinaries` (emulated runfiles) | PASS: it matches bd-1.5.0 (321 visible commands), its module metadata is `v1.5.0-rc.1`, and the judge picks bd-1.5.0 |
| Real bd init | `TestGcBeadsBdProviderOwnedRealInitDoesNotAdoptOriginDoltHistory`, bd 1.5 and Dolt 2.6.0, direct and proxied | PASS. With the opt-out removed, direct init exits 1 ("bd init refuses: git origin already has Dolt history") and proxied init wires origin as its Dolt remote. |
| Guards | `make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary` | PASS |
| Bazel sync | `bazel run //:gazelle` plus `tools/bazel/{repo_tree,hermetic_tags,integration_suite,darwin_check}.py` | no drift |
| Bazel lint | `bazel build --keep_going --output_groups=nogo_fix //...` | PASS, 1533 targets |
| Bazel format | `bazel test //:go_format_test` | PASS |
| Bazel beads | `bazel build` of `@com_github_steveyegge_beads//:beads` (default and pure) and the five drift filegroups; `bazel build //cmd/gc:gc`; `bazel test //internal/beads/contract:contract_test --test_filter=TestMigrateJournalFileMatchesPinnedBeads` | PASS |
| Bazel beads drift | `TestSchemaCursorsMatchPinnedBeads`, `TestSchemaCursorSeriesFloorMatchesPinnedSeries`, `TestIgnoredSentinelsMatchPinnedBeads` from the Bazel-built `beads_test` | PASS. They ran in an Ubuntu 24.04 container because the binary links the noble sysroot's ICU 74, which the bookworm image lacks. |

The pin ties (`TestBDVersionPins`, `TestCheckBDRangeCeiling`,
`TestBdContractCellsRunTheDepsEnvPins`, `TestAgentImageRebuildsBDAndGCWithPatchedGRPC`)
pass on the final pins. Bazel fetches `@bd_bin_v1_5_0_rc_1//:bd`.

## Real-bd lanes

Run against the real bd 1.5 (a source build of release/1.5.0, and the
published v1.5.0-rc.1 binary, "rc.1 bin") and Dolt 2.6.0, with bd 1.4.2 and
bd 1.4.0 where a cell names them:

| Lane | bd | Result |
|---|---|---|
| Conditional-release contract, strict (`GC_REQUIRE_BD_CONDITIONAL_RELEASE=1`) | 1.5, rc.1 bin, 1.4.2, 1.4.0 | PASS, all six legs |
| bd CLI contract, current cell (`BD_CLI_CONTRACT_RUN`) | 1.5, rc.1 bin | PASS 6/6, no skips |
| bd CLI contract, prev cell | 1.4.0 | PASS 6/6, no skips |
| `go test -tags integration ./internal/beads/...` | 1.5 | PASS, 11 packages. No consent, migrate or cursor error. Skips are identical with 1.4.2 and are standing or environmental. |
| cmd/gc real-bd tests (41 integration tests and 11 process tests) | rc.1 bin on the final pins | 51 PASS, 1 SKIP (systemd) |
| `go test -tags integration ./internal/bdflags` | 1.5, rc.1 bin, 1.4.2, 1.4.0 | PASS. Each bd matches its own inventory. |
| test/integration, full suite | 1.5 | 244 PASS, 13 SKIP (standing), 1 FAIL that is environmental (a uid 65534 fork in a root container; same on base) |
| test/integration, real-bd subset | 1.4.0 | 24 PASS, 1 SKIP (standing) |
| examples/bd/dolt, examples/gastown | 1.5, 1.4.2 | PASS once netcat is installed in the image |
| conversationlane bd-dolt arm | 1.5, 1.4.2 | PASS. One flaky cleanup race that also passes on base. |
| Acceptance native lane (NativeLane, NativeLifecycle, NativeSafety) | 1.5, rc.1 bin | PASS 3/3 |
| Acceptance topology matrix M1 (the shape CI runs) | 1.5, rc.1 bin | PASS, all nine phases |
| Other beads acceptance (proxied default, adopt-loopback, blocked repair, doctor, shared server, health, migrate) | 1.5 | 16 PASS, 2 SKIP (need a legacy gc, as in CI) |
| Acceptance proxied idle timeout | 1.5 | PASS |

The matrix shapes CI does not run (M2, M3b, M6), the manual `chaos_dolt`
tag, and the root-only permission tests fail identically on the base.

While the Bazel pins were still on bd 1.4.2, eleven cmd/gc real-bd tests and
acceptance's TestMain failed: bd 1.4.2's v74 stores against the linked v75
library. The native lane declined as designed, and one fixture's native open
of a v74 store met bd 1.5's consent refusal. The same tests pass once the pinned
bd is v1.5.0-rc.1: fixtures that create stores with the pinned bd now start
fresh at v75/32.

## Required CI accounting

CI was complete and green, with `CI / required` and no failures, at every
reviewed head and at the merged head:

| Head | bazel run | CI run |
|---|---|---|
| `5d00e10569` (the final pins) | [52086160003](https://github.com/gastownhall/gascity/actions/runs/52086160003) | [52086160012](https://github.com/gastownhall/gascity/actions/runs/52086160012) |
| `391436294a` | [52088678844](https://github.com/gastownhall/gascity/actions/runs/52088678844) | [52088678863](https://github.com/gastownhall/gascity/actions/runs/52088678863) |
| `2f7ce49505` | [52096527841](https://github.com/gastownhall/gascity/actions/runs/52096527841) | [52096527920](https://github.com/gastownhall/gascity/actions/runs/52096527920) |
| `bb74016ee0` | [52100869811](https://github.com/gastownhall/gascity/actions/runs/52100869811) | [52100869758](https://github.com/gastownhall/gascity/actions/runs/52100869758) |
| `2c8202c4cd` (merged) | [52160474567](https://github.com/gastownhall/gascity/actions/runs/52160474567) attempt 2, then [52168878020](https://github.com/gastownhall/gascity/actions/runs/52168878020) after it was marked ready | [52160474633](https://github.com/gastownhall/gascity/actions/runs/52160474633), then [52168877173](https://github.com/gastownhall/gascity/actions/runs/52168877173) |

The first attempt of bazel run 52160474567 hit remote-cache errors in three
lanes and one acceptance timing flake
(`proxied_suspended_rig_quiescence_test`). Its re-run of the failed jobs
passed, with that test executed rather than cached.

`bb74016ee0` is the head before the rebase onto `974c790fd7`, with the same
full-index patch-id as `55e5cb3fb1` (see "Base" above). On the rebased tree,
`go build`/`go vet` are clean, the Bazel sync leaves no drift, and these
pass: readywork, `internal/beads/...`, bdflags, doctor, docsync, the cmd/gc
metadata-defense, ready-leg and claim tests together with this PR's
families, the `scripts` pin ties and cipolicy.

PR head `5d00e10569bc15d2afde3920525c2ac770e8348e` (the final pins) ran 48
checks green, 17 skipped (Mac lanes not routed for this PR) and 1 neutral
(govulncheck), with no failures. That includes `CI / required` and the Bazel
unit, integration-packages, acceptance, split-strict and side-by-side lanes,
and the kind smoke probe:
[bazel run 52086160003](https://github.com/gastownhall/gascity/actions/runs/52086160003),
[CI run 52086160012](https://github.com/gastownhall/gascity/actions/runs/52086160012).

The earlier head `94115eab0d` linked the library while the binary pins waited
for the release assets. Its failures were the bd 1.4.2/library 1.5 mix and the
binary-size cap, both described above.

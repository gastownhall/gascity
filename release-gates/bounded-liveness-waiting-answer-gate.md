**Verdict:** **PASS**

# Bounded liveness: honor an answer already waiting

- Deploy bead: ga-dw2o81y2; build bead: ga-nnmbjm; review bead: ga-6sipfnfk.
- Reviewed source: `85af8a07cd1fa92477e527325410869ee25297e9` (resolved with git).
- Branch: `deploy/ga-dw2o81y2-gate`, cut at that exact reviewed source; no rebase.
- DEPLOY_MODE: remote; BASE_REF: origin/main; PUSH_REMOTE: fork.
- gate_base: `517ec797128824c205be21f68e23c4f5478e158a`.
- gate_head: `85af8a07cd1fa92477e527325410869ee25297e9`.
- Validated merge: `5cc2573f00a02879d1c5f8a4fdda58439051575c`; tree `6a5b64e8f186af9486bb27678a3a7ce6b3e03df3`.
- merge_state: clean (origin/main@517ec7971288), measured before the suite.
- gate_base_kind: current-tip.
- merge_validation: merge result built and vetted here; PR CI and merge authority validate the eventual merge.
- Ancestry scope check: PASS, accepting ga-dw2o81y2 and its documented build sibling ga-nnmbjm; no stack.
- Preflight: reviewed commit unpublished (GitHub commit-to-PR lookup HTTP422); provenance-branch PR lookup empty.
- Authorization: closed decision ga-cmi39mcz permits isolated validation builds and fixtures. No built gc was installed, deployed, or used as this city's gc.

| Criterion | Result | Evidence |
| --- | --- | --- |
| 1. Review PASS | PASS | ga-6sipfnfk records verdict pass. Reviewer-added test-only commit independently verified below. |
| 2. Acceptance criteria | PASS | The separately shippable liveness item honors a waiting provider answer under both classifications and preserves the empty-channel context-error result. Deterministic repeated tests and four SSH-bound tests all execute and pass. |
| 3. Tests and CI-equivalent coverage | PASS | Complete five-phase remote chain, native floor and by-name checks passed; 160505 PASS, 0 FAIL, 618 non-owned SKIP. Required CI jobs accounted below. |
| 4. No unresolved HIGH review finding | PASS | Security review reports no blocker; no unresolved HIGH finding. |
| 5. Clean branch | PASS | Clean source and worktree verified at the exact reviewed SHA before adding this record; the gate record is the only publication addition. |
| 6. Merge state and build/vet | PASS | Clean merge above; bazel build //... completed successfully in 599.583s, including nogo lint/vet. Detached build exit0. |
| 7. Single feature theme | PASS | Runtime waiting-answer fix plus tests of bounded runtime observations/SSH verbs: three files, +389/-9; no unrelated production feature. |

reviewer_tests_verified: a4d9f5965072d6d15e92df66ff219e3864d908ee -> 85af8a07cd1fa92477e527325410869ee25297e9 files=internal/runtime/ssh/transport_test.go

Acceptance scope: required item 5 of ga-nnmbjm expressly permits its own PR. SSH ConnectTimeout/ServerAlive options and verb deadlines already landed in #8589; this change carries their regression tests, not another SSH production change. The unchanged SSH Provider/Attach documentation is a follow-up candidate already reported in review, not claimed here. PR text must use Refs #7170, leave that issue open, name the four actual callers, and omit a per-verb SSH table. Its supplied PR-DESCRIPTION block was checked against the pinned source; the allocator's post-read context check and Since freshness dispatch remain present.

## Fast lane, before suite launch

policy_lane: make lint with NOGO_BUILD_FLAGS="--keep_going --output_groups=nogo_fix --config=remote-exec --noremote_local_fallback", plus make check-release-dist-ignore check-routed-test-rows check-split-topology-rows check-residency-boundary check-hooks: PASS, exit0. Bazel //:go_format_test: PASS. Nogo is the repo's pinned analyzer bundle; no host golangci-lint executable is used.

drift_lane: make bazel-sync BAZEL_SYNC_FLAGS="--config=remote-exec --noremote_local_fallback", then git diff --exit-code: PASS, exit0. Exact CI regeneration/drift check, in a different fresh view from policy.

fast_lane: PASS before any suite setup/launch, merge_head=5cc2573f00a0.
known_red_precheck: proceed reason=nothing-known-red; check-routed-test-rows passes; tracker ga-1ptv4jey is stale for this tree (not modified).
policy_attribution: none. ci_lane_run: n/a (no CI-config change). heavy_mode: none.

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.MYaZtE head=5cc2573f00a0 tree=6a5b64e8f186 dir=/var/tmp/gc-fresh-tree.uVU8kD modified=0 untracked=0 ignored=5 ignored_names=.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.MYaZtE,bazel-out,bazel-testlogs
GATE_BASE_RECORD base=517ec797128824c205be21f68e23c4f5478e158a knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.uVU8kD
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.MYaZtE head=5cc2573f00a0 tree=6a5b64e8f186 dir=/var/tmp/gc-fresh-tree.2N0SoY modified=0 untracked=0 ignored=5 ignored_names=.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.MYaZtE,bazel-out,bazel-testlogs
```

## Full suite and independent log verification

test_cmd_scope: full-suite.
test_exec_mode: remote-exec (BEP-derived); fallback_reason: none.
waiver_ref: none (no gascity waiver path).
test_counts: PASS=160505 FAIL=0 SKIP=618, top-level result lines summed over 573 retained logs, one count per job execution. No narrowing; delta shadow plan chose full because this is not a re-gate PR.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/logs.
platform_lane_log: n/a (no Windows-only diff-owned test).
farm_test_seconds: 13209.787.

The canonical gate-criterion3.sh ran detached through its isolation wrapper: unit make -k check (310 targets), acceptance (8 targets), integration-packages (38 targets), integration-full (all 16 shards), and integration-latency. Every BEP result was remote, attempt1, inside its phase window, with zero local/remote cache-credited, other-strategy or retried results. The native floor completed all 16 steps with exit0, including environment-absence top-ups, beadstest, Darwin compilation and runner self-tests. owned_topup: [] (none needed).

```text
unit: bazel test --client_env=XDG_CONFIG_HOME=/home/jaword/.config --client_env=PWD=/var/tmp/gc-merge-validate.MYaZtE --client_env=HOME=/home/jaword --client_env=LANG=C.UTF-8 --client_env=GC_GATE_ADMISSION_HELD=remote --client_env=USER=jaword --client_env=SHLVL=0 --client_env=XDG_STATE_HOME=/home/jaword/.local/state --client_env=XDG_RUNTIME_DIR=/run/user/1000 --client_env=GC_GATE_ADMISSION_ROOT=/var/tmp/gc-heavy-gate --client_env=PATH=/home/jaword/.cache/bazelisk/downloads/sha256/7f775b54bbec487efaf0f49ccda1d2ed02cd34f582edfdd6aeeec76e39ef585c/bin:/home/jaword/.local/bd-versions/v1.3.4:/usr/local/lib/node_modules/@openai/codex/node_modules/@openai/codex-linux-x64/vendor/x86_64-unknown-linux-musl/codex-path:/home/jaword/.codex/tmp/arg0-linux/codex-arg02yVKjE:/home/jaword/.local/bin:/home/jaword/bin:/home/jaword/.cargo/bin:/home/jaword/go/bin:/home/jaword/.local/wrappers:/usr/lib64/ccache:/usr/local/bin:/usr/bin:/var/lib/snapd/snap/bin:/home/jaword/mayor-claude/.claude/plugins/cache/claude-plugins-official/gopls-lsp/1.0.0/bin:/home/jaword/mayor-claude/.claude/plugins/cache/zoharbabin-claude-tools/message-timestamps/1.1.0/bin:/home/jaword/mayor-claude/.claude/plugins/cache/claude-plugins-official/clangd-lsp/1.0.0/bin:/snap/bin:/home/linuxbrew/.linuxbrew/bin:/home/linuxbrew/.linuxbrew/sbin --client_env=BAZELISK_SKIP_WRAPPER=true --client_cwd=/var/tmp/gc-merge-validate.MYaZtE --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/unit.bep.json --keep_going //...
acceptance: bazel test --client_env=XDG_CONFIG_HOME=/home/jaword/.config --client_env=PWD=/var/tmp/gc-merge-validate.MYaZtE --client_env=HOME=/home/jaword --client_env=LANG=C.UTF-8 --client_env=GC_GATE_ADMISSION_HELD=remote --client_env=USER=jaword --client_env=SHLVL=0 --client_env=XDG_STATE_HOME=/home/jaword/.local/state --client_env=XDG_RUNTIME_DIR=/run/user/1000 --client_env=GC_GATE_ADMISSION_ROOT=/var/tmp/gc-heavy-gate --client_env=PATH=/home/jaword/.cache/bazelisk/downloads/sha256/7f775b54bbec487efaf0f49ccda1d2ed02cd34f582edfdd6aeeec76e39ef585c/bin:/home/jaword/.local/bd-versions/v1.3.4:/usr/local/lib/node_modules/@openai/codex/node_modules/@openai/codex-linux-x64/vendor/x86_64-unknown-linux-musl/codex-path:/home/jaword/.codex/tmp/arg0-linux/codex-arg02yVKjE:/home/jaword/.local/bin:/home/jaword/bin:/home/jaword/.cargo/bin:/home/jaword/go/bin:/home/jaword/.local/wrappers:/usr/lib64/ccache:/usr/local/bin:/usr/bin:/var/lib/snapd/snap/bin:/home/jaword/mayor-claude/.claude/plugins/cache/claude-plugins-official/gopls-lsp/1.0.0/bin:/home/jaword/mayor-claude/.claude/plugins/cache/zoharbabin-claude-tools/message-timestamps/1.1.0/bin:/home/jaword/mayor-claude/.claude/plugins/cache/claude-plugins-official/clangd-lsp/1.0.0/bin:/snap/bin:/home/linuxbrew/.linuxbrew/bin:/home/linuxbrew/.linuxbrew/sbin --client_env=BAZELISK_SKIP_WRAPPER=true --client_cwd=/var/tmp/gc-merge-validate.MYaZtE --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/acceptance.bep.json --config=acceptance //test/acceptance:acceptance_test //test/acceptance:acceptance_solo_tests
integration-packages: bazel test --client_env=XDG_CONFIG_HOME=/home/jaword/.config --client_env=PWD=/var/tmp/gc-merge-validate.MYaZtE --client_env=HOME=/home/jaword --client_env=LANG=C.UTF-8 --client_env=GC_GATE_ADMISSION_HELD=remote --client_env=USER=jaword --client_env=SHLVL=0 --client_env=XDG_STATE_HOME=/home/jaword/.local/state --client_env=XDG_RUNTIME_DIR=/run/user/1000 --client_env=GC_GATE_ADMISSION_ROOT=/var/tmp/gc-heavy-gate --client_env=PATH=/home/jaword/.cache/bazelisk/downloads/sha256/7f775b54bbec487efaf0f49ccda1d2ed02cd34f582edfdd6aeeec76e39ef585c/bin:/home/jaword/.local/bd-versions/v1.3.4:/usr/local/lib/node_modules/@openai/codex/node_modules/@openai/codex-linux-x64/vendor/x86_64-unknown-linux-musl/codex-path:/home/jaword/.codex/tmp/arg0-linux/codex-arg02yVKjE:/home/jaword/.local/bin:/home/jaword/bin:/home/jaword/.cargo/bin:/home/jaword/go/bin:/home/jaword/.local/wrappers:/usr/lib64/ccache:/usr/local/bin:/usr/bin:/var/lib/snapd/snap/bin:/home/jaword/mayor-claude/.claude/plugins/cache/claude-plugins-official/gopls-lsp/1.0.0/bin:/home/jaword/mayor-claude/.claude/plugins/cache/zoharbabin-claude-tools/message-timestamps/1.1.0/bin:/home/jaword/mayor-claude/.claude/plugins/cache/claude-plugins-official/clangd-lsp/1.0.0/bin:/snap/bin:/home/linuxbrew/.linuxbrew/bin:/home/linuxbrew/.linuxbrew/sbin --client_env=BAZELISK_SKIP_WRAPPER=true --client_cwd=/var/tmp/gc-merge-validate.MYaZtE --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/integration-packages.bep.json --config=integration //test:integration_packages
integration-full: bazel test --client_env=XDG_CONFIG_HOME=/home/jaword/.config --client_env=PWD=/var/tmp/gc-merge-validate.MYaZtE --client_env=HOME=/home/jaword --client_env=LANG=C.UTF-8 --client_env=GC_GATE_ADMISSION_HELD=remote --client_env=USER=jaword --client_env=SHLVL=0 --client_env=XDG_STATE_HOME=/home/jaword/.local/state --client_env=XDG_RUNTIME_DIR=/run/user/1000 --client_env=GC_GATE_ADMISSION_ROOT=/var/tmp/gc-heavy-gate --client_env=PATH=/home/jaword/.cache/bazelisk/downloads/sha256/7f775b54bbec487efaf0f49ccda1d2ed02cd34f582edfdd6aeeec76e39ef585c/bin:/home/jaword/.local/bd-versions/v1.3.4:/usr/local/lib/node_modules/@openai/codex/node_modules/@openai/codex-linux-x64/vendor/x86_64-unknown-linux-musl/codex-path:/home/jaword/.codex/tmp/arg0-linux/codex-arg02yVKjE:/home/jaword/.local/bin:/home/jaword/bin:/home/jaword/.cargo/bin:/home/jaword/go/bin:/home/jaword/.local/wrappers:/usr/lib64/ccache:/usr/local/bin:/usr/bin:/var/lib/snapd/snap/bin:/home/jaword/mayor-claude/.claude/plugins/cache/claude-plugins-official/gopls-lsp/1.0.0/bin:/home/jaword/mayor-claude/.claude/plugins/cache/zoharbabin-claude-tools/message-timestamps/1.1.0/bin:/home/jaword/mayor-claude/.claude/plugins/cache/claude-plugins-official/clangd-lsp/1.0.0/bin:/snap/bin:/home/linuxbrew/.linuxbrew/bin:/home/linuxbrew/.linuxbrew/sbin --client_env=BAZELISK_SKIP_WRAPPER=true --client_cwd=/var/tmp/gc-merge-validate.MYaZtE --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/integration-full.bep.json --config=integration --test_arg=-test.v '--test_arg=-test.skip=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$' //test/integration:integration_test
integration-latency: bazel test --client_env=XDG_CONFIG_HOME=/home/jaword/.config --client_env=PWD=/var/tmp/gc-merge-validate.MYaZtE --client_env=HOME=/home/jaword --client_env=LANG=C.UTF-8 --client_env=GC_GATE_ADMISSION_HELD=remote --client_env=USER=jaword --client_env=SHLVL=0 --client_env=XDG_STATE_HOME=/home/jaword/.local/state --client_env=XDG_RUNTIME_DIR=/run/user/1000 --client_env=GC_GATE_ADMISSION_ROOT=/var/tmp/gc-heavy-gate --client_env=PATH=/home/jaword/.cache/bazelisk/downloads/sha256/7f775b54bbec487efaf0f49ccda1d2ed02cd34f582edfdd6aeeec76e39ef585c/bin:/home/jaword/.local/bd-versions/v1.3.4:/usr/local/lib/node_modules/@openai/codex/node_modules/@openai/codex-linux-x64/vendor/x86_64-unknown-linux-musl/codex-path:/home/jaword/.codex/tmp/arg0-linux/codex-arg02yVKjE:/home/jaword/.local/bin:/home/jaword/bin:/home/jaword/.cargo/bin:/home/jaword/go/bin:/home/jaword/.local/wrappers:/usr/lib64/ccache:/usr/local/bin:/usr/bin:/var/lib/snapd/snap/bin:/home/jaword/mayor-claude/.claude/plugins/cache/claude-plugins-official/gopls-lsp/1.0.0/bin:/home/jaword/mayor-claude/.claude/plugins/cache/zoharbabin-claude-tools/message-timestamps/1.1.0/bin:/home/jaword/mayor-claude/.claude/plugins/cache/claude-plugins-official/clangd-lsp/1.0.0/bin:/snap/bin:/home/linuxbrew/.linuxbrew/bin:/home/linuxbrew/.linuxbrew/sbin --client_env=BAZELISK_SKIP_WRAPPER=true --client_cwd=/var/tmp/gc-merge-validate.MYaZtE --config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/integration-latency.bep.json --config=integration --test_arg=-test.v '--test_filter=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$' --test_sharding_strategy=disabled '--run_under=<probe text retained in phase-commands.txt; SHA256 7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27>' //test/integration:integration_test
unit entry point: make -k check
```

load_threshold: 15; load_waited_seconds: 0; load_wait_timed_out: 0.
run_start_load: 8.63; run_max_load: 10.38; run_mean_load: 9.8; run_readings: 7 (native floor).
admission: remote, floor25GiB, free68.1205GiB, cap2, waited0.001s; released before the native floor.
latency_leg: measured, first attempt; clear probe after10s (load1=47.95, threshold50); both named budget tests PASS. No latency test ran in integration-full.

```text
diff_tests_executed:
  TestAwaitObservationHonorsAnAnswerAlreadyWaiting PASS (unit-12382fa48a81def0b895.log)
  TestAwaitObservationWithNothingWaitingReportsTheContextError PASS (unit-12382fa48a81def0b895.log)
  TestProvider_EveryVerbReturnsAtItsInjectedBound PASS (integration-packages-60ebdfafc6cd70feb3b1.log, unit-2bcef1812fd4601703ff.log)
  TestProvider_ProcessAliveSharesOneBoundAcrossNames PASS (integration-packages-60ebdfafc6cd70feb3b1.log, unit-2bcef1812fd4601703ff.log)
  TestProvider_SetMetaSecretRemovesItsStagedDirAfterTheBoundExpires PASS (integration-packages-60ebdfafc6cd70feb3b1.log, unit-2bcef1812fd4601703ff.log)
  TestProvider_VerbBoundResolvesToTheDefaultWhenUnset PASS (integration-packages-60ebdfafc6cd70feb3b1.log, unit-2bcef1812fd4601703ff.log)
GATE_TEST_EVIDENCE_RESULT ok: 6 diff-owned tests verified by name

```

skip_justification: no diff-owned test skipped. The farm inventory contains 604 rows (514 other, 90 environment-absence); raw top-level counts above also include native-check skips. These are unchanged platform/capability/helper/opt-in guards, deferred existing contracts, unavailable external fixtures and non-selected simulation setup. All environment-absence packages were run in the native floor; remaining non-owned skips are retained by test and reason. The runtime package's two fixture skips originate in unchanged program-status/stop-contract helpers. The SSH package's four skips are independently reproduced at the pinned base with identical commands and reasons: three missing fenced-input capabilities and unavailable passwordless localhost SSH. --site reports all six relevant sites UNCHANGED, line_in_hunk=no. SSH SHARED-HUNKS are the synctest import and new blocking-runner test helpers; the base comparison discharges their skip-reach question.

Supplementary skip proof scope: focused, not a substitute for the full suite. Base and head both ran the same remote Bazel integration command, filtered to TestSSHConformance and TestConn_ExecOverRealLocalhost, exit0, with fresh remote BEP predicates. Raw stdout retained; only Bazel/Go synchronization byte0x16 removed for parsing (same normalization as canonical log retention). The first parser invocation lacked required refs; corrected offline. No tests failed or were retried. Result: head_skips=4 judged=4 pre-existing=4 new=0 reason-changed=0 diff-owned=0 no-reason=0 not-judged=0, ALL PRE-EXISTING.

## Required CI job accounting

ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.MYaZtE 517ec797128824c205be21f68e23c4f5478e158a 85af8a07cd1fa92477e527325410869ee25297e9 fork, exit0; merged ci.yml blob75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1; 6 LEAF jobs. Runner expressions resolved to Ubuntu for cross-compilation and Windows2025 for native tests. check is an aggregator, not an unaccounted leaf.

| LEAF job | Status | Command/evidence |
| --- | --- | --- |
| changes | LOCAL-PASS | Closure tool above, exit0; packs/credential_provider/shared filters do not match. |
| runner-policy | LOCAL-PASS | EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=<retained file> python3 .github/workflows/scripts/runner_policy.py, exit0; retained runner-policy.log/output. |
| credential-provider-windows | NOT-TRIGGERED | Tool row: needs.changes.outputs.credential_provider == 'true', no matching path. |
| pack-gate | NOT-TRIGGERED | Tool row: needs.changes.outputs.packs == 'true', no matching path. |
| windows-lane | LOCAL-PASS | All four CI cross-compilation steps below, exact commands, detached fresh merge view, load gate + isolation wrapper, exit0; windows-lane/units/gate.w1 logs. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Native Windows job; its own test-binary import closures reach none of this diff's production inputs, default/integration tags. |

```sh
GOOS=windows go build $(cat .github/windows-lane/build.txt)
GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true $(cat .github/windows-lane/test-build.txt)
(
  cd tools/nogo
  GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/...
)
GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./...

```

```text
FRESH_TREE_RECORD from=/var/tmp/gc-merge-validate.MYaZtE head=5cc2573f00a0 tree=6a5b64e8f186 dir=/var/tmp/gc-fresh-tree.A1JIG0 modified=0 untracked=0 ignored=6 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/,bazel-bin,bazel-gc-merge-validate.MYaZtE,bazel-out
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=9.17 run_max_load=13.62 run_mean_load=12.36 run_readings=3 wait_first_load=9.17 wait_max_load=9.17 wait_mean_load=9.17 wait_readings=1 read_errors=0
```

windows_reach: none for windows-lane-test, computed from its own three package lists (credentialprovider, genshell/..., processgroup); proof retained. credential-provider-windows is not triggered.
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none.

This PASS authorizes PR-open. Merge readiness also requires CI / required green on the published head and the deferred Windows native job successful. MPR owns the merge; the deployer does not merge.

## Retained evidence

Full complete per-phase commands retained: 150 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/phase-commands.txt; SHA256 6f530105354b1ee97d3798f44e12be9e6bade2e7bb49ceaaf6df30887a5d4359.


Full execution record retained: 6084 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/execution.json; SHA256 04e39cd66d99df4298acf0780a2cee1fc771066fe325534eb170846b8deaef1a.

Full farm skip inventory retained: 4834 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/skip-inventory.json; SHA256 8b7619640543ed6976a679e558efe047f4dd0240db5591cba06c025581d032fd.

Full native floor steps retained: 1074 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/floor-topup.json; SHA256 90a9cb4436649bdd803adb3f9f956d2db0b3c5c0669f20596dbb2734948f6899.

Full ownership and shared-hunk proof retained: 50 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/ownership-explain.txt; SHA256 b7fbe938d77ceb04ef3b505a4365f432b8aa5bcdb30343c489b88353650311af.

Full runtime skip-site proof retained: 11 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/skip-sites.txt; SHA256 6a99a9454c2497315dc94fe3c76e60617523273122c0f821cb9a37f8b898ddb5.

Full SSH base comparison retained: 5 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/skip-proof/compare-verified.txt; SHA256 f384d339e5f27926e18b711f5d3471a3dea4f2334106b8489df6e313dcb695c5.

Full SSH raw-output normalization hashes retained: 14 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/skip-proof/normalization.json; SHA256 2235663a78165a9fd68808c09942212107db8f390fe9e7d87aaf8fcf749290ec.

Full independent by-name read retained: 12 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/by-name-deployer.txt; SHA256 1c29287ae190aaeb610d47b5a53d2c7276b77695d8f9363f852d2d170b2a8a92.

Full CI closure retained: 17 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.ci-required/closure.txt; SHA256 1d16982de29b5347ea98fcfa6319bf416d9fc0ee6d916d7035a4e1c9c51e5ef4.

Full Windows-native import reach retained: 25 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.ci-required/windows-native-reach.json; SHA256 0c82362e2cf38bd9be4c406a873cd2b1381bccccfc7f5234594e875b97085156.

Full C6 build output retained: 467 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/supporting-evidence/c6.stderr.log; SHA256 c0ce5c684b83ab9bd3914735ccd4f3384af80d75644cf293b920021abd70a754.

Full policy and drift output retained: 19 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/supporting-evidence/fastlane.stdout.log; SHA256 b59593656da6410156d6dd9caa3900560068f4d75c8ce14dec0638aa5122f564.

Full unit log digest manifest retained: 11986 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/unit-artifacts.json; SHA256 3a3ea9f80b979c8a5e65e4727b60b4f695dc72335fb61e5af012a4ecdf3647ea.

Full acceptance log digest manifest retained: 702 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/acceptance-artifacts.json; SHA256 49751d23b1426fad085bc5a58b3914b9e1f37d5850291ff0803e6fc0d18b9241.

Full integration-packages log digest manifest retained: 2438 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/integration-packages-artifacts.json; SHA256 b5294b698c97dd38501b8be0a85ceb2b27172d9d2b4f49ba4d83a26bf4fe09ef.

Full integration-full log digest manifest retained: 450 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/integration-full-artifacts.json; SHA256 9e21ed958ade09bc52026286ebd392e7817d3407d0fdd9342c2bec01aa1032c9.

Full integration-latency log digest manifest retained: 30 lines; /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/integration-latency-artifacts.json; SHA256 e32a74ce038f4182576d5784c80ce080f0ebf64f8749035fb296c1d4b21bfab0.

## Compact execution record

```json
{"test_exec_mode":"remote-exec","fallback_reason":null,"exit_code":0,"test_cmd_scope":"full-suite","evidence_dir":"/var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote","gate_base":"517ec797128824c205be21f68e23c4f5478e158a","gate_head":"85af8a07cd1fa92477e527325410869ee25297e9","admission":{"class":"remote","floor_gib":25.0,"free_gib":68.12052154541016,"waited_seconds":0.001,"cap":2},"rbe_state":{"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"},"delta_gate":{"mode":"shadow","decision":"full","reason":"not-gate-pr","detail":"no PR record (pr.json)","applied":false,"base":"517ec797128824c205be21f68e23c4f5478e158a","head":"85af8a07cd1fa92477e527325410869ee25297e9","merge":"5cc2573f00a02879d1c5f8a4fdda58439051575c","prior":null,"delta":{},"changed_labels":[],"changed_label_count":0,"tests":{},"phases":{},"plan_sha256":"eeefc142ad3363d732c81bdf62e71360adc681526fad5e91e64f9bdb56b5e14f"},"test_exec_bep":{"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}},"farm_test_seconds":13209.787,"criterion3_valid":true,"latency_leg":{"complete":true,"phase":"integration-latency","tests":["TestGcBdLatencyBudget","TestGcSeatHookLatencyBudget"],"attempts_allowed":2,"attempts":[{"attempt":1,"rc":0,"probe_verdict":"clear","phase":["GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$","GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"],"results":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"farm_test_seconds":58.162,"evidence_errors":[],"probe":["GATE_FARM_PROBE waiting waited=0s load1=56.67 load5=57.38 load15=30.57 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE verdict=clear waited=10s load1=47.95 load5=55.49 load15=30.24 cpus=32 threshold=50 max_wait=600s","GATE_FARM_PROBE window readings=6 max_load1=47.95 over_threshold=0 threshold=50"],"test":["stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.97 50.63 29.42 7/913 55601"],"window":{"readings":6,"max_load1":"47.95","over_threshold":0,"threshold":50}}],"retired_farm_test_seconds":0.0,"main_leg":["GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"],"main_leg_verdicts":{"TestGcBdLatencyBudget":{},"TestGcSeatHookLatencyBudget":{}},"verdicts":{"TestGcBdLatencyBudget":{"PASS":1},"TestGcSeatHookLatencyBudget":{"PASS":1}},"verdict":"measured","message":"measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS","rc":0},"owned_topup":[],"floor_topup":{"complete":true,"steps":{"elided_array":{"items":16,"bytes":38511}},"log_dir":"/var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence/remote/floor-logs","load":{"threshold":15,"waited_seconds":0,"wait_timed_out":0,"run_start_load":8.63,"run_max_load":10.38,"run_mean_load":9.8,"run_readings":7,"wait_first_load":8.63,"wait_max_load":8.63,"wait_mean_load":8.63,"wait_readings":1,"read_errors":0},"remote_slot":{"released":true,"outcome":"released"}},"skip_inventory":{"counts_by_reason_class":{"other":514,"environment-absence":90},"top_level_counts_by_reason_class":{"other":256,"environment-absence":43},"tests":{"elided_array":{"items":604,"bytes":216206}}},"test_cmd":{"elided_array":{"items":5,"bytes":2054}},"test_counts":{"PASS":160505,"FAIL":0,"SKIP":618},"diff_tests_executed":"diff_tests_executed:\n  TestAwaitObservationHonorsAnAnswerAlreadyWaiting PASS (unit-12382fa48a81def0b895.log)\n  TestAwaitObservationWithNothingWaitingReportsTheContextError PASS (unit-12382fa48a81def0b895.log)\n  TestProvider_EveryVerbReturnsAtItsInjectedBound PASS (integration-packages-60ebdfafc6cd70feb3b1.log, unit-2bcef1812fd4601703ff.log)\n  TestProvider_ProcessAliveSharesOneBoundAcrossNames PASS (integration-packages-60ebdfafc6cd70feb3b1.log, unit-2bcef1812fd4601703ff.log)\n  TestProvider_SetMetaSecretRemovesItsStagedDirAfterTheBoundExpires PASS (integration-packages-60ebdfafc6cd70feb3b1.log, unit-2bcef1812fd4601703ff.log)\n  TestProvider_VerbBoundResolvesToTheDefaultWhenUnset PASS (integration-packages-60ebdfafc6cd70feb3b1.log, unit-2bcef1812fd4601703ff.log)\nGATE_TEST_EVIDENCE_RESULT ok: 6 diff-owned tests verified by name\n"}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-dw2o81y2.c3/evidence

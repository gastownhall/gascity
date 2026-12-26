# Closed named-session metadata prefilter — release gate

**Verdict:** **PASS**

Gate PASS authorizes opening the PR. Native Windows execution remains with PR CI. Live after-change timing is deferred to a post-merge observation, not met or waived. The observation id is recorded on the deploy bead and merge-request after the PR exists.

```json
{
  "bead": "ga-3nq1v7xm",
  "build_bead": "ga-d50odg",
  "review_bead": "ga-7ecjf07v",
  "reviewed_commit": "a186329e701e32ea67118973e4de9b40b9ef4826",
  "reviewed_merge_base": "1c10ef12a5d6c6002b695c876a7747c476a2c691",
  "deploy_mode": "remote",
  "base_ref": "origin/main",
  "gate_base": "bed0f70e2bc18b97bde56696d16e73bbea236cc4",
  "merge_head": "a160fad576f07c623372b172946433700e4b115b",
  "merge_tree": "5663ca8a9a3954b82194d5fea08f5260ac6f4e05",
  "gate_base_kind": "current-tip",
  "merge_state": "clean (origin/main@bed0f70e2bc18b97bde56696d16e73bbea236cc4)",
  "merge_validation": "MPR handles the current merge/CI guarantee at merge time",
  "artifact_root": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v"
}
```
The base was fetched and pinned before criterion 6; later main movement does not change this gate pin. Evaluation order: 6, 1, 2, 3, 4, 5, 7. Preflight found no associated PR; aging and round-cap checks allowed the run. Source ancestry contains only this feature (accepted ids ga-3nq1v7xm, ga-d50odg, ga-41nq62l); cascade and stack are absent.

| # | Result | Evidence |
|---|---|---|
| 1 | PASS | Review ga-7ecjf07v explicitly passes the resolved reviewed commit; full findings read. |
| 2 | PASS | AC map below; AC7 after timing is a post-merge observation. |
| 3 | PASS | Full uncached ordinary chain: 167151 PASS, 0 FAIL, 630 SKIP; all 21 owned tests and 6 acceptance controls pass by name. Required split-strict workflow judge passes on 30 shards with zero new failing tests and zero ratchet failures. Every skip is accounted below. CI closure has six accounted leaves. |
| 4 | PASS | Zero unresolved HIGH findings in the review. Existing minor style/diagnostic notes remain nonblocking. |
| 5 | PASS | Reviewed source and materialized merge have no tracked or untracked changes. Publication adds only this record, with normal commit hooks. |
| 6 | PASS | Clean merge onto the fetched pin; Bazel build/nogo exit 0, remote execution, no local fallback. |
| 7 | PASS | One feature: metadata-existence narrowing for the closed named-session index, including backend filter/limit/count correctness. |

## Acceptance criteria

1. Recorded RED fb8bcef7cfd8761929c36537351815c85829c117 has assertion failures for forwarding, matcher, limit/count gates and all five metadata-conformance runners; GREEN 649da2e58ec8892a44ba4dd0817bdca07e334c06 implements the filter. The rebased session fixture compiles only after the final typed-store wrapper correction; its earlier assertion RED is retained in the review lineage. Fresh final GREEN evidence is the full gate and owned-name reader.
2. HasMetadataKey is an existence filter that accepts an empty value; exact Metadata remains conjunctive. New matcher/filter tests pass.
3. BdStore sends the flag on List; Ready remains unchanged. Pinned/current bd 1.4.0 and compatibility binaries 1.3.4 and 1.3.2 independently advertise the flag. Current merged-source minimum is 1.4.0 (the older review described its earlier 1.3.0 floor). Existing bdflags list registry already contains the flag.
4. Mem/File/SQLite/proxied conformance, cache/backing behavior, doltlite, native count/limit gates and exec residual filtering are covered. Backends with Go-side filtering keep the full candidate set before limits.
5. Both index legs retain their sort and union behavior and carry the key prefilter. Empty/whitespace identity exclusion, partial-result folding, hard-error zero index and the unchanged equivalence oracle pass.
6. No recency limit, cross-build memo, pruning, per-identity lookup, eligibility/newest-session/on-demand change.
7. Builder argv replay remains labelled as such: type 4659 rows /20315758B/0.70s →303/1483570B/0.46s; label 4657/20304216B/1.38s →301/1472028B/1.13s, measured with bd1.1.0. Independent live before samples are below. After timing is deferred to post-merge observation, not met or waived; no production deployment is requested.
8. Complexity scores zero growth by clause(ii), with two improvements and no baseline edit. New tests add no sleep or polling.
9. New/changed function declarations have doc comments. Formatting, nogo, full tests, hook ownership and BUILD sync pass.
10. PR body carries Refs #7170, actual source/gate bases, RED/GREEN facts, replay/live distinctions and the superseded ga-cge2ii reference. Its tracker close remains a separate decision. Post-merge callback to mayor and gascity/architect is assigned in the merge-request. No issue or public comment is created.

## Criterion 6 and fast lanes

Criterion 6 command: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/criterion6 --key 5663ca8a9a3954b82194d5fea08f5260ac6f4e05-c6 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-step-run.py --threshold 15 --max-wait 1800 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-3nq1v7xm -- bazel build --config=remote-exec --noremote_local_fallback //.... Exit 0; full log /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/c6-output.txt. The reviewed source contains the resolved build-hazard fix 56d8e6aa47c465abe67cba110c13f622a9a7e4b0.

### fast-format — PASS
Command: launch command: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-format --key 5663ca8a9a3954b82194d5fea08f5260ac6f4e05-fast-format -- env ISOLATED_TEST_MIN_FREE_GB=45 /home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh -- /home/jaword/projects/gc-management/packs/actual/deployer/scripts/gate-base.sh run -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 1800 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-3nq1v7xm -- /home/jaword/projects/gc-management/packs/actual/all/scripts/run-pinned-lint.sh -- make fmt-check
LAUNCHED pid=2928616 run_dir=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-format key=5663ca8a9a3954b82194d5fea08f5260ac6f4e05-fast-format-7e54b96c38 detach=service unit=gc-heavy-fast-format-1797318621-2928551.service survives_recycle=yes

```text
GLT_RECORD: {"golangci_lint":{"pin":"2.14.0","resolved":"2.14.0","mismatch":false}}
FRESH_TREE_RECORD from=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/merge head=a160fad576f0 tree=5663ca8a9a39 dir=/var/tmp/gc-fresh-tree.4i1Rfo modified=0 untracked=0 ignored=1 ignored_names=.bazelrc.local
GATE_BASE_RECORD base=bed0f70e2bc18b97bde56696d16e73bbea236cc4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.4i1Rfo
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=8.87 run_max_load=10.00 run_mean_load=9.59 run_readings=7 wait_first_load=8.87 wait_max_load=8.87 wait_mean_load=8.87 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-format/telemetry/gate.w1-2930094 sweeps=231 gaps=0 source_errors=0 unsupported=6 bytes=797539 overhead_cpu_ms=1673
```
Log: /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-format-output.txt

### fast-policy — PASS
Command: launch command: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-policy --key 5663ca8a9a3954b82194d5fea08f5260ac6f4e05-fast-policy -- env ISOLATED_TEST_MIN_FREE_GB=45 /home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh -- /home/jaword/projects/gc-management/packs/actual/deployer/scripts/gate-base.sh run -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 1800 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-3nq1v7xm -- bash /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-policy.sh
LAUNCHED pid=3253829 run_dir=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-policy key=5663ca8a9a3954b82194d5fea08f5260ac6f4e05-fast-policy-5576760468 detach=service unit=gc-heavy-fast-policy-1797318862-3253819.service survives_recycle=yes

```text
FRESH_TREE_RECORD from=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/merge head=a160fad576f0 tree=5663ca8a9a39 dir=/var/tmp/gc-fresh-tree.3mJP2H modified=0 untracked=0 ignored=2 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/
GATE_BASE_RECORD base=bed0f70e2bc18b97bde56696d16e73bbea236cc4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.3mJP2H
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=9.77 run_max_load=10.83 run_mean_load=10.83 run_readings=1 wait_first_load=9.77 wait_max_load=9.77 wait_mean_load=9.77 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-policy/telemetry/gate.w1-3254134 sweeps=57 gaps=0 source_errors=0 unsupported=6 bytes=202318 overhead_cpu_ms=477
```
Log: /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-policy-output.txt

### fast-drift — PASS
Command: launch command: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-drift --key 5663ca8a9a3954b82194d5fea08f5260ac6f4e05-fast-drift -- env ISOLATED_TEST_MIN_FREE_GB=45 /home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh -- /home/jaword/projects/gc-management/packs/actual/deployer/scripts/gate-base.sh run -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 1800 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-3nq1v7xm -- bash /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-drift.sh
LAUNCHED pid=3295729 run_dir=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-drift key=5663ca8a9a3954b82194d5fea08f5260ac6f4e05-fast-drift-89628366c8 detach=service unit=gc-heavy-fast-drift-1797318922-3295711.service survives_recycle=yes

```text
FRESH_TREE_RECORD from=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/merge head=a160fad576f0 tree=5663ca8a9a39 dir=/var/tmp/gc-fresh-tree.dq5eNW modified=0 untracked=0 ignored=2 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/
GATE_BASE_RECORD base=bed0f70e2bc18b97bde56696d16e73bbea236cc4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.dq5eNW
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=10.71 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=10.71 wait_max_load=10.71 wait_mean_load=10.71 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-drift/telemetry/gate.w1-3296187 sweeps=14 gaps=0 source_errors=0 unsupported=6 bytes=51615 overhead_cpu_ms=120
```
Log: /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/fast-drift-output.txt

### complexity — PASS
Command: launch command: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/complexity --key 5663ca8a9a3954b82194d5fea08f5260ac6f4e05-complexity -- env ISOLATED_TEST_MIN_FREE_GB=45 /home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh -- /home/jaword/projects/gc-management/packs/actual/deployer/scripts/gate-base.sh run -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 1800 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-3nq1v7xm -- bash /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/complexity.sh
LAUNCHED pid=3313295 run_dir=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/complexity key=5663ca8a9a3954b82194d5fea08f5260ac6f4e05-complexity-646b6e520b detach=service unit=gc-heavy-complexity-1797318943-3313269.service survives_recycle=yes

```text
FRESH_TREE_RECORD from=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/merge head=a160fad576f0 tree=5663ca8a9a39 dir=/var/tmp/gc-fresh-tree.qnqECl modified=0 untracked=0 ignored=2 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/
GATE_BASE_RECORD base=bed0f70e2bc18b97bde56696d16e73bbea236cc4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.qnqECl
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.67 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=11.67 wait_max_load=11.67 wait_mean_load=11.67 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/complexity/telemetry/gate.w1-3314071 sweeps=8 gaps=0 source_errors=0 unsupported=6 bytes=35423 overhead_cpu_ms=85
```
Log: /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/complexity-output.txt

### runtime — PASS
Command: launch command: /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/runtime --key 5663ca8a9a3954b82194d5fea08f5260ac6f4e05-runtime -- env ISOLATED_TEST_MIN_FREE_GB=45 /home/jaword/projects/gc-management/packs/actual/all/scripts/fresh-tree-run.sh -- /home/jaword/projects/gc-management/packs/actual/deployer/scripts/gate-base.sh run -- /home/jaword/projects/gc-management/packs/actual/all/scripts/load-gate-run.sh --threshold 15 --max-wait 1800 --poll-interval 30 -- /home/jaword/projects/gc-management/packs/actual/all/scripts/isolated-test-run.sh --bead ga-3nq1v7xm -- bash /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/runtime-preflight.sh
LAUNCHED pid=3322625 run_dir=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/runtime key=5663ca8a9a3954b82194d5fea08f5260ac6f4e05-runtime-9f3e7bf87c detach=service unit=gc-heavy-runtime-1797318953-3322553.service survives_recycle=yes

```text
rootless_podman_socket=/run/user/1000/podman/podman.sock
rootless=true
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
FRESH_TREE_RECORD from=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/merge head=a160fad576f0 tree=5663ca8a9a39 dir=/var/tmp/gc-fresh-tree.bAoX0X modified=0 untracked=0 ignored=2 ignored_names=.bazelrc.local,.github/workflows/scripts/__pycache__/
GATE_BASE_RECORD base=bed0f70e2bc18b97bde56696d16e73bbea236cc4 knobs=CI_BEADS_DIFF_BASE,BASE_SHA,COMPLEXITY_BASE_REF,LINT_BASE dir=/var/tmp/gc-fresh-tree.bAoX0X
LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=11.63 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=11.63 wait_max_load=11.63 wait_mean_load=11.63 wait_readings=1 read_errors=0
LOAD_GATE_TELEMETRY v1 state=complete reason=ok mode=on mode_source=default mode_word=- dir=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/runtime/telemetry/gate.w1-3324324 sweeps=1 gaps=0 source_errors=0 unsupported=6 bytes=5466 overhead_cpu_ms=33
```
Log: /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/runtime-output.txt

Policy ran make lint with remote nogo and all four make-check shell guards. Drift reproduced make bazel-sync plus git diff --exit-code. Every fast lane used its own fresh committed view.

```json
{
  "base": "bed0f70e2bc18b97bde56696d16e73bbea236cc4",
  "merge_head": "a160fad576f07c623372b172946433700e4b115b",
  "clause": "ii",
  "base_exit": 2,
  "merge_exit": 2,
  "diff_exit": 0,
  "base_offender_rows": 294,
  "merge_offender_rows": 293,
  "all_merge_rows_no_worse": true,
  "rows_identical": false,
  "diff_stdout": "complexity: diff against bed0f70e2bc18b97bde56696d16e73bbea236cc4\nimproved: 17 beads (*BdStore).fetchViaBDList internal/beads/bdstore.go (base 20)\nimproved: 29 beads (ListQuery).Matches internal/beads/query.go (base 30)\n",
  "base_stderr_sha256": "f4d6111358c032df28c632f8e87bf0ba148d3092aeef8b65fe722a2e4a03ed90",
  "merge_stderr_sha256": "e44f1176d1546055f54acc27ddc8e5bfde612069381b0e44c6b80fe178bd90e6"
}
```
## Full criterion-3 chain

test_cmd_scope: full-suite

heavy_mode: none

waiver_ref: none

failure_attribution: none

ci_lane_run: n/a (no CI configuration change)

platform_lane_log: n/a (no Windows-only owned tests)

test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/logs

```text
/home/jaword/projects/gc-management/packs/actual/all/scripts/gate-detached-run.sh start --run-dir /var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3 --key 5663ca8a9a3954b82194d5fea08f5260ac6f4e05 -- env GC_GATE_REMOTE_ENABLED=1 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-3nq1v7xm GC_GATE_DELTA=shadow GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/merge --base bed0f70e2bc18b97bde56696d16e73bbea236cc4 --bead-json /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/bead-before-c3.json --owned /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence
```
test_cmd: phase=acceptance BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/acceptance.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

test_cmd: phase=integration-full BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/integration-full.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

test_cmd: phase=integration-latency BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/integration-latency.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

test_cmd: phase=integration-packages BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/integration-packages.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

test_cmd: phase=unit BAZEL_FLAGS=--config=remote-exec --keep_going --config=ci --nocache_test_results --noremote_local_fallback --rewind_lost_inputs --remote_download_outputs=toplevel --test_env=GO_TEST_WRAP_TESTV=1 --build_event_json_file=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/unit.bep.json NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix --config=remote-exec

Actual scope comes from the canonical five phases plus the required split-strict targets. Integration-full excludes only the two latency tests, both of which run in the separate clear-probe latency lane.

test_counts:
```json
{
  "PASS": 167151,
  "FAIL": 0,
  "SKIP": 630
}
```
test_exec_mode:
```json
remote-exec
```
test_exec_bep:
```json
{
  "unit": {
    "results": 451,
    "remote_executed": 451,
    "cached_remotely": 0,
    "cached_locally": 0,
    "other_strategy": 0,
    "retried": 0,
    "window_ok": true
  },
  "acceptance": {
    "results": 25,
    "remote_executed": 25,
    "cached_remotely": 0,
    "cached_locally": 0,
    "other_strategy": 0,
    "retried": 0,
    "window_ok": true
  },
  "integration-packages": {
    "results": 97,
    "remote_executed": 97,
    "cached_remotely": 0,
    "cached_locally": 0,
    "other_strategy": 0,
    "retried": 0,
    "window_ok": true
  },
  "integration-full": {
    "results": 17,
    "remote_executed": 17,
    "cached_remotely": 0,
    "cached_locally": 0,
    "other_strategy": 0,
    "retried": 0,
    "window_ok": true
  },
  "integration-latency": {
    "results": 1,
    "remote_executed": 1,
    "cached_remotely": 0,
    "cached_locally": 0,
    "other_strategy": 0,
    "retried": 0,
    "window_ok": true
  }
}
```
rbe_state:
```json
{
  "rc_marker_present": true,
  "kill_switch_absent": true,
  "cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT",
  "worker_env_tree": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021",
  "worker_env_origin_main": "sha256:8c348277dff9e5cb0c48da6cfc98b8541b51a718499e5fd562ce9cf9e89fa021"
}
```
fallback_reason:
```json
null
```
admission:
```json
{
  "class": "remote",
  "floor_gib": 25.0,
  "free_gib": 53.26266098022461,
  "waited_seconds": 0.001,
  "cap": 2
}
```
farm_test_seconds:
```json
14866.198
```
owned_topup:
```json
[]
```
latency_leg:
```json
{
  "complete": true,
  "phase": "integration-latency",
  "tests": [
    "TestGcBdLatencyBudget",
    "TestGcSeatHookLatencyBudget"
  ],
  "attempts_allowed": 2,
  "attempts": [
    {
      "attempt": 1,
      "rc": 0,
      "probe_verdict": "clear",
      "phase": [
        "GATE_LATENCY phase=integration-latency tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$",
        "GATE_LATENCY threshold=50 hold_max=600 poll=10 probe_text_sha256=7041e58bf7cf14360855d1b0246f923ff113bebe9eed60df14d6696752707b27"
      ],
      "results": {
        "TestGcBdLatencyBudget": {
          "PASS": 1
        },
        "TestGcSeatHookLatencyBudget": {
          "PASS": 1
        }
      },
      "farm_test_seconds": 40.097,
      "evidence_errors": [],
      "probe": [
        "GATE_FARM_PROBE verdict=clear waited=0s load1=47.97 load5=46.67 load15=30.86 cpus=32 threshold=50 max_wait=600s",
        "GATE_FARM_PROBE window readings=6 max_load1=47.97 over_threshold=0 threshold=50"
      ],
      "test": [
        "stores: city proxied-server, rig proxied-server; cpus 32; loadavg 33.15 43.28 30.16 7/872 40507"
      ],
      "window": {
        "readings": 6,
        "max_load1": "47.97",
        "over_threshold": 0,
        "threshold": 50
      }
    }
  ],
  "retired_farm_test_seconds": 0.0,
  "main_leg": [
    "GATE_LATENCY phase=integration-full tests=TestGcBdLatencyBudget,TestGcSeatHookLatencyBudget regex=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"
  ],
  "main_leg_verdicts": {
    "TestGcBdLatencyBudget": {},
    "TestGcSeatHookLatencyBudget": {}
  },
  "verdicts": {
    "TestGcBdLatencyBudget": {
      "PASS": 1
    },
    "TestGcSeatHookLatencyBudget": {
      "PASS": 1
    }
  },
  "verdict": "measured",
  "message": "measured under probe clear: TestGcBdLatencyBudget=PASS TestGcSeatHookLatencyBudget=PASS",
  "rc": 0
}
```
split_strict:
```json
{
  "decision": "required",
  "reason": "the change touches internal/beads/BUILD.bazel",
  "owed": true,
  "ok": true,
  "result": "pass",
  "result_reason": "the workflow's Split-strict verdicts step exited 0",
  "shards": 30,
  "targets": [
    "//cmd/gc:gc_split_strict_test",
    "//internal/api:api_split_strict_test"
  ],
  "evidence_errors": [],
  "farm_test_seconds": 1690.194
}
```
The required strict workflow reports ratchet PASS, tests PASS (zero new failing tests), and no missing shard reports. Its raw diagnostic reader records 21057 PASS /385 FAIL /155 SKIP lines under the committed known-failure model; the workflow judge is the criterion for this lane (mol-deployer-gate SPLIT-STRICT LANE). These baseline diagnostics are kept in /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/strict-diagnostics-account.json and /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/strict-reader.txt.

### Owned tests and acceptance controls

- internal/beads / TestBdStoreListForwardsHasMetadataKey: PASS
- internal/beads / TestBdStoreListKeepsExactMetadataBesideHasMetadataKey: PASS
- internal/beads / TestBdStoreListOmitsHasMetadataKeyWhenUnset: PASS
- internal/beads / TestBdStoreReadyNeverCarriesHasMetadataKey: PASS
- internal/beads / TestCachingStoreHasMetadataKeyIncludeClosed: PASS
- internal/beads / TestDoltliteBoundedTopNDisqualifiesHasMetadataKey: PASS
- internal/beads / TestDoltliteCountUnsupportedForHasMetadataKey: PASS
- internal/beads / TestDoltliteListHasMetadataKey: PASS
- internal/beads / TestDoltliteWispsOnlyLimitedListHasMetadataKeyFindsOlderMatch: PASS
- internal/beads / TestHasMetadataKeyMakesNativeCountUnsupported: PASS
- internal/beads / TestHasMetadataKeyStripsBackingLimit: PASS
- internal/beads / TestListQueryHasMetadataKeyIsAFilter: PASS
- internal/beads / TestListQueryHasMetadataKeyIsConjunctiveWithMetadata: PASS
- internal/beads / TestListQueryHasMetadataKeyMatches: PASS
- internal/beads/exec / TestListWithHasMetadataKeyDoesNotForwardLimitBeforeClientFilter: PASS
- internal/beads/exec / TestListWithHasMetadataKeyFindsMatchBeyondAScriptSideLimit: PASS
- internal/session / TestBuildClosedNamedSessionBeadIndexExcludesEmptyValuedIdentityRows: PASS
- internal/session / TestBuildClosedNamedSessionBeadIndexHardErrorReturnsZeroIndex: PASS
- internal/session / TestBuildClosedNamedSessionBeadIndexIgnoredPrefilterBuildsSameIndex: PASS
- internal/session / TestBuildClosedNamedSessionBeadIndexPartialLegStillFoldsRows: PASS
- internal/session / TestBuildClosedNamedSessionBeadIndexPrefiltersBothLegsByIdentityKey: PASS

Supplemental acceptance controls (not additional owned tests):

- internal/beads / TestMemStore/ListHasMetadataKeyMatchesPresentWithAnyValue: PASS
- internal/beads / TestFileStore/ListHasMetadataKeyMatchesPresentWithAnyValue: PASS
- internal/beads / TestMemStoreHonoringIDsPassesStoreConformance/ListHasMetadataKeyMatchesPresentWithAnyValue: PASS
- internal/beads / TestSQLiteStoreConformance/ListHasMetadataKeyMatchesPresentWithAnyValue: PASS
- internal/beads / TestProxiedStoreMetadataConformance/ListHasMetadataKeyMatchesPresentWithAnyValue: PASS
- internal/session / TestClosedNamedSessionBeadIndexMatchesPerIdentityLookup: PASS

Readers: /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/reader-whole.txt and /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/acceptance-controls-reader.txt.

### Skip accounting

```json
{
  "raw_skip_events": 886,
  "unique_unchanged_sites": 323,
  "core_base_units": 40,
  "strict_base_units": 2,
  "native_unreached_packages": [
    "internal/runtime/herdr",
    "internal/runtime/runtimetest"
  ],
  "unreached_native_events": 28,
  "source_explain": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/diff-owned-explain.txt",
  "reach_proof": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/shared-helper-reach.json",
  "strict_proof": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/skip-strict-base-2/proof.json",
  "core_proof": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/skip-base/proof.json"
}
```
The detailed inventory has 886 remote/native/strict skip events, including nested cases; the canonical ordinary-chain count remains 630. All 323 unique source sites read UNCHANGED. SHARED-HUNKS are listArgsFor, listRecorder.List and closedIndexFixture, used by the new passing tests. HELPER-HUNKS is the new RunMetadataTests conformance case, which passes on all five runners. For each reachable package/tag/phase, fresh base runs reproduce the same skip reason. The remaining unreachable packages have computed test-binary closures for all applicable tag sets; native herdr/runtimetest account for 28 such events. Reasons and source sites are retained per event in /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/skip-inventory-all-lanes.json and the two all-lanes site proofs.

Core base proof: 36 remote groups plus four exact native floor commands; strict proof: two additional remote groups. Every comparison is ALL PRE-EXISTING, with zero new/reason-changed/diff-owned/no-reason/not-judged entries. Proofs: /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/skip-base/proof.json and /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/skip-strict-base-2/proof.json. The first extra strict proof was refused before tests because of evidence-directory permissions; its logs are retained, corrected 0700 directories were used for the completed proof.

### Native floor and load

All 14 canonical native-floor steps completed with exit 0.

```json
{
  "load": {
    "threshold": 15,
    "waited_seconds": 0,
    "wait_timed_out": 0,
    "run_start_load": 9.77,
    "run_max_load": 13.64,
    "run_mean_load": 12.72,
    "run_readings": 7,
    "wait_first_load": 9.77,
    "wait_max_load": 9.77,
    "wait_mean_load": 9.77,
    "wait_readings": 1,
    "read_errors": 0
  },
  "remote_slot": {
    "released": true,
    "outcome": "released"
  }
}
```
- cmd/gc: ['go', 'test', '-tags', 'integration', '-count=1', '-v', '-run', '^(TestCollectInputConvoyRootsAgreesWithTheFrozenReference|TestConvoyAutocloseAgreesWithTheFrozenReference|TestIsStaleCmdGCTestConfigPathKeepsLiveTempDirConfigSeenOnlyInItsOwnMountNamespace|TestIsStaleCmdGCTestConfigPathKeepsOwnerRootWhoseSentinelIsHeldInAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathKeepsSentinellessOwnerRootFromAnotherPIDNamespace|TestIsStaleCmdGCTestConfigPathReapsOwnerRootWhoseSentinelIsFree|TestIsStaleCmdGCTestConfigPathReapsSentinellessOwnerRootInThisPIDNamespaceOnlyWhenOwnerIsDead|TestIsStaleCmdGCTestConfigPathReapsTempDirConfigGoneInItsOwnMountNamespace|TestMoleculeAutocloseAgreesWithTheFrozenReference|TestReplay|TestSessionEventPumpLiveHerdr|TestSimCoverageGate|TestSweepStaleTmuxServers_KeepsServerWhoseRootExistsInItsOwnMountNamespace|TestSweepStaleTmuxServers_ReapsServerWhoseRootIsGoneInItsOwnMountNamespace)$', './cmd/gc']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-0.log
- examples/gastown: ['go', 'test', '-tags', 'integration', '-count=1', '-v', '-run', '^(TestAttachedRigScopeShellToken|TestJsonlExportPushRetryDelayIsLocaleIndependent)$', './examples/gastown']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-1.log
- internal/beads: ['go', 'test', '-tags', 'integration', '-count=1', '-v', '-run', '^(TestMetadataEmptyStringClearContract|TestNativeDoltStoreNormalizesRealUpstreamMissingIssueErrors|TestProbeVersionsAgainstHostBinaries)$', './internal/beads']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-2.log
- internal/beads/beadstest: ['go', 'test', '-tags', 'integration', '-count=1', '-v', '-run', '^(TestPinnedBeadsModuleDirResolvesThisBuildsOwnCache)$', './internal/beads/beadstest']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-3.log
- internal/beads/exec: ['go', 'test', '-tags', 'integration', '-count=1', '-v', '-run', '^(TestBrProviderConformance)$', './internal/beads/exec']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-4.log
- internal/doctor: ['go', 'test', '-tags', 'integration', '-count=1', '-v', '-run', '^(TestCustomTypesCheck_ServerBackedStoreIgnoresAmbientEndpoint|TestCustomTypesCheck_TableDrift|TestCustomTypesCheck_TableDriftUsesTestOwnedDoltContext)$', './internal/doctor']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-5.log
- internal/runtime/herdr: ['go', 'test', '-tags', 'integration', '-count=1', '-v', '-run', '^(TestActivityLive|TestHerdrConformance|TestProviderLive|TestProviderLiveClaudeKindPath|TestProviderLiveOccupantSwapKeepsLiveness|TestSessionEventsLive|TestShellIsolationLiveHerdr)$', './internal/runtime/herdr']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-6.log
- internal/runtime/runtimetest: ['go', 'test', '-tags', 'integration', '-count=1', '-v', '-run', '^(TestRunProviderTestsWithOptionsSkipsClassifiedStartErrors)$', './internal/runtime/runtimetest']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-7.log
- internal/runtime/tmux: ['go', 'test', '-tags', 'integration', '-count=1', '-v', '-run', '^(TestGetKeyBinding_CapturesUserBinding|TestGetKeyBinding_SkipsGasTownBindings|TestIsGTBinding_DetectsGasTownBindings|TestSetBindings_PreserveFallbackOnRepeatedCalls)$', './internal/runtime/tmux']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-8.log
- test/acceptance/helpers: ['go', 'test', '-tags', 'integration', '-count=1', '-v', '-run', '^(TestBdLatestSchemaVersionIsolatesHOMEFromSharedServerConfig|TestBdLatestSchemaVersionLeavesNothingInItsTempRoot|TestRealBdProvisionLeavesTheHostHomeAlone)$', './test/acceptance/helpers']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-9.log
- test/integration: ['go', 'test', '-tags', 'integration', '-count=1', '-v', '-run', '^(TestStartDrift_SystemdManaged_RestartsToNewBuildID)$', './test/integration']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-10.log
- stage: ['make', 'test-fsys-darwin-compile']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-11.log
- stage: ['bash', 'scripts/test-push-gate-lock.sh']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-12.log
- stage: ['bash', 'scripts/test-local-concurrency.sh']; exit=0; log=/var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence/remote/floor-logs/floor-13.log

All load summaries and telemetry remain in the C3/floor and base-proof logs. The gate retains each observed load; a farm leg has no host load wait. Independent digest audit covers 1847 retained files over six phase manifests, including strict. Core base proof retains1129 additional evidence files; strict proof files and full raw before trace are retained separately.

## Required CI job accounting

```json
{
  "ci_required_closure": [
    "python3",
    "/home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py",
    "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/merge",
    "bed0f70e2bc18b97bde56696d16e73bbea236cc4",
    "a186329e701e32ea67118973e4de9b40b9ef4826",
    "fork"
  ],
  "workflow_blob": "3e3d862bca69271ddf02df0848da25899b5a3293",
  "leaf_jobs": 6,
  "deferred_to_pr_ci": [
    "credential-provider-windows (non-linux-runner)",
    "windows-lane-test (non-linux-runner)"
  ],
  "not_covered": [],
  "host_gaps": []
}
```
```json
{
  "job": "runner-policy",
  "status": "LOCAL-PASS",
  "exit_code": 0,
  "command": "EVENT_NAME=pull_request PR_AUTHOR=quad341 FORCE_BLACKSMITH= GITHUB_OUTPUT=/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/runner-policy.outputs python3 .github/workflows/scripts/runner_policy.py",
  "log": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/runner-policy.log"
}
```
```json
{
  "job": "changes",
  "status": "LOCAL-PASS",
  "exit_code": 0,
  "command": "python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/merge bed0f70e2bc18b97bde56696d16e73bbea236cc4 a186329e701e32ea67118973e4de9b40b9ef4826 fork",
  "log": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/closure-final.txt"
}
```
```json
{
  "job": "credential-provider-windows",
  "status": "DEFERRED-TO-PR-CI",
  "reason": "non-linux-runner",
  "reach": "none",
  "log": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/credential-windows-reach.txt"
}
```
```json
{
  "job": "pack-gate",
  "status": "LOCAL-PASS",
  "exit_code": 0,
  "commands": [
    {
      "name": "Bundled gastown pack pin check",
      "working-directory": ".",
      "env": {},
      "script": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/pack-gate-step-3.sh",
      "run": "for attempt in 1 2 3; do\n  if scripts/update-bundled-gastown-pack --check; then\n    exit 0\n  fi\n  if [ \"$attempt\" = \"3\" ]; then\n    exit 1\n  fi\n  sleep $((attempt * 10))\ndone\n",
      "exit_code": 0,
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/pack-gate-0.log"
    },
    {
      "name": "Live registry smoke",
      "working-directory": ".",
      "env": {
        "GC_TEST_GASCITY_PACKS_REGISTRY": "main"
      },
      "script": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/pack-gate-step-4.sh",
      "run": "for attempt in 1 2 3; do\n  if make test-pack-registry-live; then\n    exit 0\n  fi\n  if [ \"$attempt\" = \"3\" ]; then\n    exit 1\n  fi\n  sleep $((attempt * 10))\ndone\n",
      "exit_code": 0,
      "log": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/pack-gate-1.log"
    }
  ],
  "log": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/pack-gate-output.txt"
}
```
```json
{
  "job": "windows-lane",
  "status": "LOCAL-PASS",
  "exit_code": 0,
  "commands": [
    {
      "name": "Build every package for Windows",
      "working-directory": ".",
      "env": {},
      "script": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/windows-lane-step-3.sh",
      "run": "GOOS=windows go build ./..."
    },
    {
      "name": "Compile every package's tests for Windows",
      "working-directory": ".",
      "env": {},
      "script": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/windows-lane-step-4.sh",
      "run": "GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./..."
    },
    {
      "name": "Build the nogo analyzers and their tests for Windows",
      "working-directory": "tools/nogo",
      "env": {},
      "script": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/windows-lane-step-5.sh",
      "run": "GOOS=windows go build ./analyzers/... && GOOS=windows go test -count=1 -vet=off -run '^$' -exec /bin/true ./analyzers/..."
    },
    {
      "name": "Build every package and its tests for macOS",
      "working-directory": ".",
      "env": {},
      "script": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/windows-lane-step-6.sh",
      "run": "GOOS=darwin go build ./... && GOOS=darwin go test -count=1 -vet=off -run '^$' -exec /bin/true ./..."
    }
  ],
  "log": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/windows-lane-output.txt"
}
```
```json
{
  "job": "windows-lane-test",
  "status": "DEFERRED-TO-PR-CI",
  "reason": "non-linux-runner",
  "reach": [
    "internal/beads/BUILD.bazel",
    "internal/beads/bdstore.go",
    "internal/beads/beadstest/conformance.go",
    "internal/beads/doltlite_count.go",
    "internal/beads/doltlite_read_store.go",
    "internal/beads/exec/exec.go",
    "internal/beads/native_dolt_store.go",
    "internal/beads/native_dolt_store_count.go",
    "internal/beads/native_dolt_store_read_roles.go",
    "internal/beads/query.go",
    "internal/beads/sqlite_store.go",
    "internal/session/BUILD.bazel",
    "internal/session/named_config.go"
  ],
  "cross_vet": [
    {
      "command": [
        "go",
        "vet",
        "./internal/beads"
      ],
      "exit_code": 0
    },
    {
      "command": [
        "go",
        "vet",
        "-tags=integration",
        "./internal/beads"
      ],
      "exit_code": 0
    },
    {
      "command": [
        "go",
        "vet",
        "./internal/beads/beadstest"
      ],
      "exit_code": 0
    },
    {
      "command": [
        "go",
        "vet",
        "-tags=integration",
        "./internal/beads/beadstest"
      ],
      "exit_code": 0
    },
    {
      "command": [
        "go",
        "vet",
        "./internal/beads/exec"
      ],
      "exit_code": 0
    },
    {
      "command": [
        "go",
        "vet",
        "-tags=integration",
        "./internal/beads/exec"
      ],
      "exit_code": 0
    },
    {
      "command": [
        "go",
        "vet",
        "./internal/session"
      ],
      "exit_code": 0
    },
    {
      "command": [
        "go",
        "vet",
        "-tags=integration",
        "./internal/session"
      ],
      "exit_code": 0
    }
  ],
  "log": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/ci-required/windows-native-reach.json"
}
```
These LOCAL-PASS rows ran each job’s literal commands and environment sequentially, behind load/isolation wrappers in fresh trees. Their Go-native commands are the explicit criterion-3e CI-job exception; they supplement the full Bazel suite. Native Windows jobs retain DEFERRED-TO-PR-CI status after successful reach/build/vet checks. Merge authority requires CI / required and both deferred jobs green on the exact PR head.

## Live observation and handoff

```json
{
  "kind": "pre-change live controller trace observation, not argv replay and not an after measurement",
  "matching_records": 4878,
  "duration_units": "milliseconds per closed_named_index store-read operation, not whole demand builds",
  "groups": [
    {
      "gc_commit": "f96e0118057220dde080ae993b618faaa2df35b9",
      "controller": "roglet:1352777",
      "leg": "class:gmnos",
      "tier": "cached",
      "outcome": "complete",
      "count": 4878,
      "mean_ms": 1370.32,
      "median_ms": 1258.5,
      "max_ms": 13643,
      "first_ts": "2026-12-14T07:24:35.930560036Z",
      "last_ts": "2026-12-15T07:24:14.346684747Z"
    }
  ],
  "rows": "operation omits row count (read(...,-1,...)); no live row-count estimate inferred",
  "after": "not measured; requires verified running change, remains post-merge observation",
  "source": "/home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/live-closed-index-before.json",
  "source_contract": "resolved gc_commit source contains no HasMetadataKey in internal/session/named_config.go; captured records all identify the same controller and clean commit"
}
```
The raw before trace is retained losslessly as /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/live-operation-before.json.gz, with raw digest and byte counts in /home/jaword/projects/gc-management/.gc/artifacts/deployer-ga-3nq1v7xm-5e8des3v/live-baseline-retention.json. After timing remains a post-merge observation; its named check reads the operation trace, verifies the running commit contains the actual merge, and reports the same point/tier/store sample statistics. An absent or unreadable after sample is inconclusive. This gate performs no production installation, deployment, pruning or cutover.


## Machine-readable evidence fields

policy_lane: make lint with remote nogo plus check-release-dist-ignore/check-routed-test-rows/check-split-topology-rows/check-residency-boundary — PASS

drift_lane: make bazel-sync then git diff --exit-code in a fresh view — PASS

skip_justification: 886 detailed ordinary/native/strict events at 323 unchanged sites; 42 fresh base comparison groups, with remaining native and ordinary packages proven unreachable by test-binary import closure. Full per-event reasons and helper-hunk reach proof are retained.

ci_required_accounting: all six leaves are recorded above and in ci-required/accounting.json.

windows_reach: credential-provider-windows none; windows-lane-test reaches the changed beads/beadstest/exec/session dependencies, each cross-vetted for Windows default and integration tags, all eight commands exit0.

deferred_to_pr_ci: credential-provider-windows (non-linux-runner), windows-lane-test (non-linux-runner)

not_covered: none

host_gaps: none

diff_tests_executed:
  TestBdStoreListForwardsHasMetadataKey PASS (integration-packages-a9e2a6fbbc2774327994.log, unit-363a36f2662d541bc75e.log)
  TestBdStoreListKeepsExactMetadataBesideHasMetadataKey PASS (integration-packages-50e5e5740ff056c0f347.log, unit-a93729df64a652fced43.log)
  TestBdStoreListOmitsHasMetadataKeyWhenUnset PASS (integration-packages-9ba15fc4ea01a6e0b979.log, unit-0b74cd4d9bd61207e1fd.log)
  TestBdStoreReadyNeverCarriesHasMetadataKey PASS (integration-packages-8bbf7edcbd8dd14122ba.log, unit-8c9c804909a3bb579837.log)
  TestCachingStoreHasMetadataKeyIncludeClosed PASS (integration-packages-1f1f1fd03d13de1a8e5a.log, unit-ea4511196531bb4b8c55.log)
  TestDoltliteBoundedTopNDisqualifiesHasMetadataKey PASS (unit-35d4257b123ff37e4aad.log)
  TestDoltliteCountUnsupportedForHasMetadataKey PASS (unit-35d4257b123ff37e4aad.log)
  TestDoltliteListHasMetadataKey PASS (unit-35d4257b123ff37e4aad.log)
  TestDoltliteWispsOnlyLimitedListHasMetadataKeyFindsOlderMatch PASS (unit-35d4257b123ff37e4aad.log)
  TestHasMetadataKeyMakesNativeCountUnsupported PASS (integration-packages-8bbf7edcbd8dd14122ba.log, unit-b398920224b769833cd5.log)
  TestHasMetadataKeyStripsBackingLimit PASS (integration-packages-50e5e5740ff056c0f347.log, unit-9a6a09bab414814cab53.log)
  TestListQueryHasMetadataKeyIsAFilter PASS (integration-packages-9ba15fc4ea01a6e0b979.log, unit-364160de6f2f808aa619.log)
  TestListQueryHasMetadataKeyIsConjunctiveWithMetadata PASS (integration-packages-a9e2a6fbbc2774327994.log, unit-7f2c404ca64cd2da0395.log)
  TestListQueryHasMetadataKeyMatches PASS (integration-packages-20cfdbabba8f52b16e0b.log, unit-67ebac86e290642784ea.log)
  TestListWithHasMetadataKeyDoesNotForwardLimitBeforeClientFilter PASS (integration-packages-64046beff95fb28ccd66.log, unit-03f7181e31e1fa467e61.log)
  TestListWithHasMetadataKeyFindsMatchBeyondAScriptSideLimit PASS (integration-packages-64046beff95fb28ccd66.log, unit-03f7181e31e1fa467e61.log)
  TestBuildClosedNamedSessionBeadIndexExcludesEmptyValuedIdentityRows PASS (integration-packages-1a2f03374de01d151211.log, unit-723353f4f1923fba5e16.log)
  TestBuildClosedNamedSessionBeadIndexHardErrorReturnsZeroIndex PASS (integration-packages-1a2f03374de01d151211.log, unit-723353f4f1923fba5e16.log)
  TestBuildClosedNamedSessionBeadIndexIgnoredPrefilterBuildsSameIndex PASS (integration-packages-1a2f03374de01d151211.log, unit-723353f4f1923fba5e16.log)
  TestBuildClosedNamedSessionBeadIndexPartialLegStillFoldsRows PASS (integration-packages-1a2f03374de01d151211.log, unit-723353f4f1923fba5e16.log)
  TestBuildClosedNamedSessionBeadIndexPrefiltersBothLegsByIdentityKey PASS (integration-packages-1a2f03374de01d151211.log, unit-723353f4f1923fba5e16.log)
GATE_TEST_EVIDENCE_RESULT ok: 21 diff-owned tests verified by name


Actual phase targets and relevant flags from their BEPs:
```json
{
  "unit": {
    "patterns": [
      "//..."
    ],
    "relevant_explicit_options": [
      "--noremote_local_fallback",
      "--test_env=GO_TEST_WRAP_TESTV=1"
    ]
  },
  "acceptance": {
    "patterns": [
      "//test/acceptance:acceptance_test",
      "//test/acceptance:acceptance_solo_tests"
    ],
    "relevant_explicit_options": [
      "--noremote_local_fallback",
      "--test_env=GO_TEST_WRAP_TESTV=1"
    ]
  },
  "integration-packages": {
    "patterns": [
      "//test:integration_packages"
    ],
    "relevant_explicit_options": [
      "--noremote_local_fallback",
      "--test_env=GO_TEST_WRAP_TESTV=1"
    ]
  },
  "integration-full": {
    "patterns": [
      "//test/integration:integration_test"
    ],
    "relevant_explicit_options": [
      "--noremote_local_fallback",
      "--test_env=GO_TEST_WRAP_TESTV=1",
      "--test_arg=-test.v",
      "--test_arg=-test.skip=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"
    ]
  },
  "integration-latency": {
    "patterns": [
      "//test/integration:integration_test"
    ],
    "relevant_explicit_options": [
      "--noremote_local_fallback",
      "--test_env=GO_TEST_WRAP_TESTV=1",
      "--test_arg=-test.v",
      "--test_filter=^(TestGcBdLatencyBudget|TestGcSeatHookLatencyBudget)$"
    ]
  }
}
```

Observed load by actual lane (farm-only legs use remote admission instead of host load waits):
```json
{
  "fast-format": {
    "run_start_load": 8.87,
    "run_max_load": 10.0,
    "run_mean_load": 9.59,
    "run_readings": 7,
    "wait_first_load": 8.87,
    "wait_max_load": 8.87,
    "wait_mean_load": 8.87,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  },
  "fast-policy": {
    "run_start_load": 9.77,
    "run_max_load": 10.83,
    "run_mean_load": 10.83,
    "run_readings": 1,
    "wait_first_load": 9.77,
    "wait_max_load": 9.77,
    "wait_mean_load": 9.77,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  },
  "fast-drift": {
    "run_start_load": 10.71,
    "run_max_load": "NA",
    "run_mean_load": "NA",
    "run_readings": 0,
    "wait_first_load": 10.71,
    "wait_max_load": 10.71,
    "wait_mean_load": 10.71,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  },
  "complexity": {
    "run_start_load": 11.67,
    "run_max_load": "NA",
    "run_mean_load": "NA",
    "run_readings": 0,
    "wait_first_load": 11.67,
    "wait_max_load": 11.67,
    "wait_mean_load": 11.67,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  },
  "runtime": {
    "run_start_load": 11.63,
    "run_max_load": "NA",
    "run_mean_load": "NA",
    "run_readings": 0,
    "wait_first_load": 11.63,
    "wait_max_load": 11.63,
    "wait_mean_load": 11.63,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  },
  "criterion3-driver": {
    "run_start_load": 10.12,
    "run_max_load": 13.54,
    "run_mean_load": 10.68,
    "run_readings": 43,
    "wait_first_load": 10.12,
    "wait_max_load": 10.12,
    "wait_mean_load": 10.12,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  },
  "base-core": {
    "run_start_load": 11.68,
    "run_max_load": 16.13,
    "run_mean_load": 12.75,
    "run_readings": 22,
    "wait_first_load": 11.68,
    "wait_max_load": 11.68,
    "wait_mean_load": 11.68,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  },
  "ci-runner-policy": {
    "run_start_load": 13.57,
    "run_max_load": "NA",
    "run_mean_load": "NA",
    "run_readings": 0,
    "wait_first_load": 13.57,
    "wait_max_load": 13.57,
    "wait_mean_load": 13.57,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  },
  "ci-pack-gate": {
    "run_start_load": 13.41,
    "run_max_load": 15.35,
    "run_mean_load": 14.99,
    "run_readings": 4,
    "wait_first_load": 13.41,
    "wait_max_load": 13.41,
    "wait_mean_load": 13.41,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  },
  "ci-windows-lane": {
    "run_start_load": 14.44,
    "run_max_load": 20.6,
    "run_mean_load": 18.14,
    "run_readings": 7,
    "wait_first_load": 14.44,
    "wait_max_load": 14.44,
    "wait_mean_load": 14.44,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  },
  "criterion3-floor-record": {
    "run_start_load": 9.77,
    "run_max_load": 13.64,
    "run_mean_load": 12.72,
    "run_readings": 7,
    "wait_first_load": 9.77,
    "wait_max_load": 9.77,
    "wait_mean_load": 9.77,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  },
  "base-native-0": {
    "run_start_load": 10.47,
    "run_max_load": 16.45,
    "run_mean_load": 15.54,
    "run_readings": 3,
    "wait_first_load": 10.47,
    "wait_max_load": 10.47,
    "wait_mean_load": 10.47,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  },
  "base-native-2": {
    "run_start_load": 14.38,
    "run_readings": 0,
    "wait_first_load": 16.74,
    "wait_max_load": 16.74,
    "wait_mean_load": 15.51,
    "wait_readings": 3,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 60,
    "load_wait_timed_out": 0
  },
  "base-native-4": {
    "run_start_load": 14.17,
    "run_readings": 0,
    "wait_first_load": 14.17,
    "wait_max_load": 14.17,
    "wait_mean_load": 14.17,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  },
  "base-native-8": {
    "run_start_load": 14.17,
    "run_readings": 0,
    "wait_first_load": 14.17,
    "wait_max_load": 14.17,
    "wait_mean_load": 14.17,
    "wait_readings": 1,
    "read_errors": 0,
    "load_threshold": 15,
    "load_waited_seconds": 0,
    "load_wait_timed_out": 0
  }
}
```

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-3nq1v7xm.c3/evidence

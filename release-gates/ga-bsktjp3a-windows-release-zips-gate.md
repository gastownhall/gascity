# Release gate: Windows amd64 and arm64 release ZIPs

**Verdict:** **PASS**

bead: ga-bsktjp3a; build: ga-2qmjd8um; review: ga-75lfq9sq
gate_utc: 2026-12-02T00:25:53.475020+00:00
reviewed_source: e9d55956706121f19d44c653f8157c0f58fe4051
gate_base: b23d0b941e821abcfac61999435abe5e7e01cebc; gate_base_kind: current-tip
merge_head: bf31a6a88798b837e36c965792065b92f1c49df4; merge_tree: f4835b5f776c030be3fb34f11a3e29e773fd9451
merge_state: clean (origin/main@b23d0b941e821abcfac61999435abe5e7e01cebc)
merge_validation: the merged tree builds and passes the independent suite; MPR owns merge-time validation.
deploy_mode: remote; isolated branch: deploy/ga-bsktjp3a-gate; push remote: fork

This PASS authorizes PR preparation only. PR #9701 stays draft. Merge and release remain held for ga-7y1y2b5t, ga-3sj6rd1a, ga-a7evfzqd and the unlanded Windows siblings. No tag, release upload or installation is authorized. The gate-record commit changes the PR head: current-head CI, snapshot and full-suite verification must complete before clearance, with that evidence retained on this bead.

| # | Criterion | Result | Evidence |
|---|---|---|---|
| 1 | Review PASS | PASS | Reviewer ga-75lfq9sq passed this exact source and all three commits; no carryover or repin. |
| 2 | Acceptance criteria | PASS | Both Windows ZIPs contain the two expected executables, with correct PE architectures and checksums; four Unix archives retain all three binaries. Independent non-publishing snapshot and full suite passed on the merged source. Source-head Windows jobs and CI / required passed; native artifact has 95 PASS, 0 FAIL, 0 SKIP. Compile fix ga-3ail4o4w is landed and is an ancestor of both source and base. Draft/release hold retained. |
| 3 | Tests, policy and CI evidence | PASS | Fresh five-phase remote suite plus all 16 native floor steps; counts and required-job accounts below. No waiver or failure attribution. |
| 4 | No unresolved HIGH implementation findings | PASS | Review reports no blocker; release hold and non-blocking NTFS ACL, unsigned executable and archive-count follow-ups remain explicit in the PR. |
| 5 | Source and index clean | PASS | Reviewed source checkout/index clean; this record is the sole publication change. Publication checks require a clean committed head. |
| 6 | Merge state and build | PASS | Clean merge against the pinned main base; detached bazel build --config=remote-exec --noremote_local_fallback //... exited 0 (64.514 s). |
| 7 | Single feature theme | PASS | Three reviewed files, +40/-4, implement and document Windows release packaging and its guard. No agent-internal paths or independent feature. |

test_cmd: gate-criterion3.sh --repo /var/tmp/gc-merge-validate.W4TMvi --base b23d0b941e821abcfac61999435abe5e7e01cebc --bead-json /var/tmp/gc-heavy-gate/runs/ga-bsktjp3a.c3/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-bsktjp3a.c3/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-bsktjp3a.c3/evidence
test_cmd_scope: full-suite
test_counts: {"PASS":160625,"FAIL":0,"SKIP":618} (top-level results summed per job, including the native floor)
diff_tests_executed: no diff-owned Go tests; //:goreleaser_check_test PASS (fresh remote attempt1, correct phase window, no cached flags; retained log and BEP proof in release-config-target-proof.txt).
test_exec_mode: remote-exec
test_exec_bep: {"unit":{"results":428,"remote_executed":428,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"acceptance":{"results":25,"remote_executed":25,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-packages":{"results":87,"remote_executed":87,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-full":{"results":16,"remote_executed":16,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true},"integration-latency":{"results":1,"remote_executed":1,"cached_remotely":0,"cached_locally":0,"other_strategy":0,"retried":0,"window_ok":true}}
farm_test_seconds: 13980.378
rbe_state: {"rc_marker_present":true,"kill_switch_absent":true,"cert_notAfter":"notAfter=Jan  9 20:13:22 2027 GMT","worker_env_tree":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72","worker_env_origin_main":"sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"}
fallback_reason: none
admission: {"class":"remote","floor_gib":25.0,"free_gib":64.04904174804688,"waited_seconds":0.001,"cap":2}
heavy_mode: none; delta_gate: shadow/full (not a narrowed gate)
owned_topup: []
floor_topup: complete, 16/16 steps exited 0; remote slot released before native floor.
load_scope: native floor (local tests; remote admission has no host-load wait)
load_threshold: 15
load_waited_seconds: 600
load_wait_timed_out: 1
run_start_load: 117.17
run_max_load: 130.53
run_mean_load: 120.24
run_readings: 16
floor_topup_load: {"threshold":15,"waited_seconds":600,"wait_timed_out":1,"run_start_load":117.17,"run_max_load":130.53,"run_mean_load":120.24,"run_readings":16,"wait_first_load":65.53,"wait_max_load":119.26,"wait_mean_load":83.69,"wait_readings":21,"read_errors":0}
latency_leg: measured, attempt1, both tests PASS under clear probe; 9 readings, max load1 47.18, 0 over threshold50; retired farm seconds0.
skip_inventory: 618 top-level SKIPs, 676 unique events, 331 source sites all UNCHANGED; no Go/helper/shared hunk. Changed release-input readers passed by name; shell target passed freshly. No manual reason binding required.
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-bsktjp3a.c3/evidence/remote/logs (573 retained logs); native originals: /var/tmp/gc-heavy-gate/runs/ga-bsktjp3a.c3/evidence/remote/floor-logs
ci_lane_run: n/a (no CI job, matrix, timeout or required-check-list change)
platform_lane_log: run=46773137777 attempt=1 job=Windows_lane___native_tests#143091780207 conclusion=success head_sha=e9d55956706121f19d44c653f8157c0f58fe4051 base_sha=none artifact=windows-lane-test-e9d55956706121f19d44c653f8157c0f58fe4051-1#15553384211 file=Windows_lane___native_tests__windows-native.log sha256=f8410056591858e304f1cf7082795c3fd991727e4224e6cdc86759fa39332078
platform_limits: native CI is the Windows/amd64 allowlist; no whole cmd/gc or ARM64 native runtime claim. Windows reach is none for both computed closures.
ci_required_closure: ci_required_triggers.py /var/tmp/gc-merge-validate.W4TMvi b23d0b941e821abcfac61999435abe5e7e01cebc e9d55956706121f19d44c653f8157c0f58fe4051 fork; workflow blob 75b76e54f90ee4fe979ee03c5cd69079ccf0dcd1; 6 LEAF jobs
ci_required_accounting: runner-policy | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46773137777/job/143091598996
ci_required_accounting: changes | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46773137777/job/143091780176
ci_required_accounting: credential-provider-windows | NOT-TRIGGERED | credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
ci_required_accounting: pack-gate | NOT-TRIGGERED | pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
ci_required_accounting: windows-lane | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46773137777/job/143091780212
ci_required_accounting: windows-lane-test | CI-PASS | https://github.com/gastownhall/gascity/actions/runs/46773137777/job/143091780207
deferred_to_pr_ci: none
not_covered: none

Fast lanes: format, lint/nogo plus four shell guards, generated BUILD drift, complexity zero growth all PASS in separate fresh views. Complexity form(ii): identical base/merge offenders, pinned complexity-diff reports no threshold changes; baseline unchanged. Isolation wrapper reports PASS-THROUGH for gascity; fresh-view records are retained, with no clean-ambient-environment claim. Source audit finds no testcontainers/dockertest dependency. ICU check before the suite:

```text
GATE_ICU74 lib=libicui18n.so.74 file="/usr/local/lib64/icu74-compat/libicui18n.so.74.2" sha256=d90d62f0d7b6c6fbc279ae5e433cc7004aa47cdb106a71a02350099f8df9ae51 recorded=yes
GATE_ICU74 lib=libicuuc.so.74 file="/usr/local/lib64/icu74-compat/libicuuc.so.74.2" sha256=33499dd97a5393926b32e0b535f5340f7dae14b35e59025b572e6bd9ad48a2ae recorded=yes
GATE_ICU74 lib=libicudata.so.74 file="/usr/local/lib64/icu74-compat/libicudata.so.74.2" sha256=c891c5fdb45e3cf756b728abe256be7af1bfc97f00ca2f2fac450c96c09bd4b7 recorded=yes
GATE_ICU74 verdict=OK provenance=recorded sonames="libicui18n.so.74 libicuuc.so.74 libicudata.so.74"
```

Snapshot: pinned GoReleaser v2.18.2, GORELEASER_CURRENT_TAG=v0.0.0-snapshot, release --snapshot --clean --skip=publish,announce,sbom --parallelism 4. Actual snapshot commit bf31a6a88798b837e36c965792065b92f1c49df4; six archive checksums verified, Windows PE machine types 0x8664/0xaa64, CGO_ENABLED=0, vcs.modified=false. Linux metadata verifier passed. gc-osc7501 remains excluded on Windows because cmd/gc-osc7501/main.go is linux || darwin (PTY companion).
snapshot_archive: gascity_0.0.0-snapshot_windows_amd64.zip SHA256 bd9ba59907410948dbda942704be229251935defcf0f84565c9a10479884deeb
snapshot_archive: gascity_0.0.0-snapshot_windows_arm64.zip SHA256 4940d94adc1e0f7cce8d5af57fe9b359c0d390d90cc1b0e757918d3de91e921d
Full execution record retained: 6084 lines; /var/tmp/gc-heavy-gate/runs/ga-bsktjp3a.c3/evidence/execution.json; SHA256 d90d4ece83b2fc714b0e3f7e35afd3be4243b46fd2582d1de3608632b1afecc3.
Full skip inventory retained: 5410 lines; /var/tmp/gc-heavy-gate/runs/ga-bsktjp3a.context/complete-skip-inventory.json; SHA256 ab2df15d720a5351e3379b33ae474de1bad786cc0c53e2e65bacb1eb55f17880.
Full skip-site proof retained: 334 lines; /var/tmp/gc-heavy-gate/runs/ga-bsktjp3a.context/skip-sites.txt; SHA256 29fd4a5cc16d2d0515770a46a3713e8230c74b0023f2b9646bc8bcb53da62f4c.
Full CI accounts retained: 59 lines; /var/tmp/gc-heavy-gate/runs/ga-bsktjp3a.context/ci-source-accounting.json; SHA256 54b45a452ca6c7baf904288d2e8c822c2f967a492055af8f69b9a94e1f38f6ed.
Full archive inspection retained: 101 lines; /var/tmp/gc-heavy-gate/runs/ga-bsktjp3a.context/snapshot-2/payload/archive-inspection.json; SHA256 12329906ce2d28f40bb997949c2263d42ccfc123da2abf6e9da38ca5db8f97d4.
Evidence root: /var/tmp/gc-heavy-gate/runs/ga-bsktjp3a.context. Native CI synthetic merge resolved and has exactly the local merge tree (ci-source-merge-proof.json).

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-bsktjp3a.c3/evidence

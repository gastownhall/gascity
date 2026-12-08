**Verdict:** **PASS**

# Nogo race-mode standard-library importer

Bead: ga-6oqfb2nl; build: ga-2ra4g7s6; review: ga-4nc8tyil.
Reviewed source: cab026d2c2a24694162e6969d9ee82af7ec0a930
Gate base: origin/main@edaf4e5f93fd68b927b0e257c4776cee25b42e8f
merge_state: clean (origin/main@edaf4e5f93fd68b927b0e257c4776cee25b42e8f; files: none)
gate_base_kind: current-tip
gate_base_sha: edaf4e5f93fd68b927b0e257c4776cee25b42e8f
Canonical merge: ffa3f50c39d94d80847178777f58413f1c16bba4; tree: aa2ae9f6e74b3a94bff86ab0dc2f021e6c702ef3
Evidence root: /var/tmp/gc-gate-ga-6oqfb2nl-20261206.aJQq02Ox
Written: 2026-12-06T20:36:42.223184+00:00

| # | Criterion | Evidence |
|---|---|---|
| 1 | PASS — Review | ga-4nc8tyil PASS explicitly binds to the resolved reviewed source. No review carryover or reviewer-added tests. |
| 2 | PASS — Acceptance | Pinned-base RED reproduces the tracked gocritic loader failure; identical patched-merge build GREEN; default and race both report the temporary sloppyLen witness at the same source position. The importer bodies are identical, plain/race/msan order and fallback are retained, and MODULE.bazel.lock is unchanged. |
| 3 | PASS — Tests and CI accounting | Full canonical C3 rc0, 563 uncached remote first-attempt results, every native floor step rc0. Named reader and skip-source audit complete. All six required CI leaves accounted below; native Windows tests remain explicitly deferred to PR CI. |
| 4 | PASS — Findings | Review has no unresolved HIGH/security blockers. |
| 5 | PASS — Clean | Assigned role worktree and canonical merged source are clean before the isolated record-only publication commit. |
| 6 | PASS — Merge/build/vet | Clean materialized merge on the pinned current tip; all-target remote-only Bazel build/nogo/vet succeeded (1526 targets, 229.132 s). |
| 7 | PASS — Theme | Two coupled external-module patches fix the same archive lookup in nogo. No repo Go/config/API/CLI or dependency-version change. |

test_cmd_scope: full-suite
test_cmd: gate-base.sh run -- gate-criterion3.sh (unit make -k check / bazel test //...; acceptance; integration-packages; full integration minus the separate latency inventory; the latency lane alone under its farm probe).
test_counts: {"PASS": 163486, "FAIL": 0, "SKIP": 624} (top-level result lines; repeated jobs count repeatedly).
diff_tests_executed: none (diff-owned-tests.py and --tag-platforms rc0, no tests added or modified).
platform_lane_log: n/a (no Windows-tagged owned test).
ci_lane_run: n/a (no CI-configuration change).
waiver_ref: none; Gas City has no waiver path.
failure_attribution: none. Expected RED/probe command failures are acceptance witnesses, not failed suite tests.
test_log_dir: /var/tmp/gc-gate-ga-6oqfb2nl-20261206.aJQq02Ox/runs/ga-6oqfb2nl.c3/evidence/remote/logs
Native logs: /var/tmp/gc-gate-ga-6oqfb2nl-20261206.aJQq02Ox/runs/ga-6oqfb2nl.c3/evidence/remote/floor-logs
load_threshold: 15
load_waited_seconds: 0
load_wait_timed_out: 0
run_start_load: 13.90
run_max_load: 93.00
run_mean_load: 48.72
run_readings: 64
Main load record: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=13.90 run_max_load=93.00 run_mean_load=48.72 run_readings=64 wait_first_load=13.90 wait_max_load=13.90 wait_mean_load=13.90 wait_readings=1 read_errors=0
Native floor load record: {"threshold": 15, "waited_seconds": 600, "wait_timed_out": 1, "run_start_load": 90.98, "run_max_load": 91.94, "run_mean_load": 89.0, "run_readings": 12, "wait_first_load": 46.37, "wait_max_load": 93.15, "wait_mean_load": 73.36, "wait_readings": 21, "read_errors": 0}
CI cross-compile load record: LOAD_GATE_SUMMARY threshold=15 waited_seconds=1801 wait_timed_out=1 run_start_load=26.59 run_max_load=25.36 run_mean_load=24.59 run_readings=7 wait_first_load=80.35 wait_max_load=80.35 wait_mean_load=49.97 wait_readings=61 read_errors=0
Isolation: PASS-THROUGH / NOT ISOLATED as the wrapper reported; no claim of a scrubbed ambient environment.
Policy lane: make lint, go_format_test, shell guards and make check-hooks rc0.
Drift lane: make bazel-sync then git diff --exit-code rc0, and make check-schema rc0.
Complexity: zero-growth form (ii), pinned-base and merge raw outputs byte-identical (both raw commands rc2); complexity-diff prints the pinned base then no threshold changes. No baseline edit or waiver.
Preflight: age check clean; source commit/pulls returned []; no prior target PR. Ancestry scope rc0 for the confirmed deploy/build IDs; no stack.

## Acceptance evidence

The two extracted defaultGcImporter bodies are byte-identical (importer-static-proof.json).
Pinned-base RED exits 1 with the actual gocritic embedded-rule loader diagnostic, can't load fmt.
The identical race/validation build on the patched merge exits 0, Build completed successfully.
A temporary len(xs) >= 0 probe reports sloppyLen in both default and race modes at 102:12.
Those probe commands correctly exit 1; the probe existed only in a disposable fresh view.
Logs and original outcomes: acceptance-proof.json and acceptance/{red,green,probe-default,probe-race}.log.
No source, analyzer rule set, .bazelrc or MODULE.bazel.lock edit was carried out of those views.
Only race and msan archive suffixes are searched beyond the plain directory; other mode suffixes keep the fallback.
The linked condition ga-38b2nor remains open until the fix lands; this deploy does not close it.

## Retention and skips

1126 retained raw test.log/test.xml artifacts were independently SHA256-verified: no mismatches.
All 682 inventoried SKIP events are non-owned; their full reasons are retained in all-skip-inventory.json.
Every one of 328 source-site candidates is UNCHANGED, outside a changed function/hunk, with zero file-level shared hunks.
The source comparison is the actual canonical merged head against its pinned base, so files introduced on main after the reviewed source's older base are present.
Ambiguous bare helper filenames are retained with every candidate checked unchanged; no candidate was silently selected.
No repo Go test/helper/build-tag code changes, so no changed test helper or skip condition can account for these skips.
Environment-absence parents received the runner's native top-ups; remaining reasons are unchanged platform, fixture, opt-in or unavailable-tool conditions.
Audit: evidence-audit.json and skip-source-sites.txt. No failed candidate test was retried.

## Required CI leaf accounting

ci_required_closure: ci_required_triggers.py on the merged tree, pinned base and reviewed source, fork mode; rc0; workflow blob fbfaf408ae3231abc3cf786065b880f3e49fed47; 6 LEAF jobs.
ci_required_accounting:

| Job | Status | Evidence |
|---|---|---|
| runner-policy | LOCAL-PASS | Exact EVENT_NAME=pull_request, PR_AUTHOR=quad341, FORCE_BLACKSMITH= runner_policy.py; rc0; ci-required/runner-policy.log. |
| changes | LOCAL-PASS | Closure tool rc0, exact merged path filters; ci-required/closure.txt. |
| credential-provider-windows | NOT-TRIGGERED | Closure row: needs.changes.outputs.credential_provider == 'true' is not triggered. |
| pack-gate | NOT-TRIGGERED | Closure row: needs.changes.outputs.packs == 'true' is not triggered. |
| windows-lane | LOCAL-PASS | Every merged job run command, including tools/nogo working-directory steps and Windows/macOS cross-compiles; rc0; ci-required/windows-lane.sh and windows-lane-result.txt. |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | Resolves to the Blacksmith Windows runner. Its actual allowlist/transitional package closure was computed under Windows/cgo=0; no changed input is in reach; ci-required/windows-native-reach.json. |

windows_reach: none (native job closure computed from its actual lists; credential-provider reach also rc0/empty).
deferred_to_pr_ci: windows-lane-test (non-linux-runner).
not_covered: none.

This PASS authorizes PR-open. Merge authority must still require CI / required green on the exact PR head and the deferred native Windows job successful.
Publication is a record-only commit above the reviewed source; no merge is performed by the deployer.

## Execution detail

```json
{
  "test_exec_mode": "remote-exec",
  "fallback_reason": null,
  "test_cmd_scope": "full-suite",
  "test_exec_bep": {
    "unit": {
      "results": 433,
      "remote_executed": 433,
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
      "results": 87,
      "remote_executed": 87,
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
  },
  "rbe_state": {
    "rc_marker_present": true,
    "kill_switch_absent": true,
    "cert_notAfter": "notAfter=Jan  9 20:13:22 2027 GMT",
    "worker_env_tree": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72",
    "worker_env_origin_main": "sha256:54ea5bdd4c5c8a43f1cb376bd2f5888749e198a398cd8893006d48d8a4c48e72"
  },
  "admission": {
    "class": "remote",
    "floor_gib": 25.0,
    "free_gib": 59.946651458740234,
    "waited_seconds": 0.001,
    "cap": 2
  },
  "farm_test_seconds": 13264.546,
  "owned_topup": [],
  "split_strict": {
    "decision": "not-required",
    "reason": "the change touches none of the 17 storage path globs",
    "owed": false,
    "ok": true,
    "result": null,
    "result_reason": null,
    "shards": null,
    "targets": [
      "//cmd/gc:gc_split_strict_test",
      "//internal/api:api_split_strict_test"
    ],
    "evidence_errors": null,
    "farm_test_seconds": null
  },
  "delta_gate": {
    "mode": "shadow",
    "decision": "full",
    "reason": "not-gate-pr",
    "detail": "no PR record (pr.json)",
    "applied": false,
    "base": "edaf4e5f93fd68b927b0e257c4776cee25b42e8f",
    "head": "cab026d2c2a24694162e6969d9ee82af7ec0a930",
    "merge": "ffa3f50c39d94d80847178777f58413f1c16bba4",
    "prior": null,
    "delta": {},
    "changed_labels": [],
    "changed_label_count": 0,
    "tests": {},
    "phases": {},
    "plan_sha256": "2cef6a60b47ae17b3704dc4d00f23925d605b01f32f13c100a3d9417b1879f1b"
  },
  "floor_topup": {
    "complete": true,
    "steps": 14,
    "all_exit_codes_zero": true,
    "load": {
      "threshold": 15,
      "waited_seconds": 600,
      "wait_timed_out": 1,
      "run_start_load": 90.98,
      "run_max_load": 91.94,
      "run_mean_load": 89.0,
      "run_readings": 12,
      "wait_first_load": 46.37,
      "wait_max_load": 93.15,
      "wait_mean_load": 73.36,
      "wait_readings": 21,
      "read_errors": 0
    },
    "remote_slot": {
      "released": true,
      "outcome": "released"
    }
  },
  "latency_leg": {
    "complete": true,
    "verdict": "measured",
    "rc": 0,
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
        "farm_test_seconds": 55.145,
        "evidence_errors": [],
        "probe": [
          "GATE_FARM_PROBE waiting waited=0s load1=55.70 load5=62.78 load15=32.65 cpus=32 threshold=50 max_wait=600s",
          "GATE_FARM_PROBE verdict=clear waited=10s load1=47.13 load5=60.71 load15=32.30 cpus=32 threshold=50 max_wait=600s",
          "GATE_FARM_PROBE window readings=6 max_load1=47.13 over_threshold=0 threshold=50"
        ],
        "test": [
          "stores: city proxied-server, rig proxied-server; cpus 32; loadavg 30.37 55.35 31.42 9/952 55508"
        ],
        "window": {
          "readings": 6,
          "max_load1": "47.13",
          "over_threshold": 0,
          "threshold": 50
        }
      }
    ]
  },
  "skip_inventory": "/var/tmp/gc-gate-ga-6oqfb2nl-20261206.aJQq02Ox/all-skip-inventory.json"
}
```
Full canonical execution retained: 6155 lines; /var/tmp/gc-gate-ga-6oqfb2nl-20261206.aJQq02Ox/runs/ga-6oqfb2nl.c3/evidence/execution.json; SHA256 5741db685443b88c79c1bbb59ecb41eef4d86b2d7150acb2d8b51753de8a8bb0.
Full all skip rows retained: 5458 lines; /var/tmp/gc-gate-ga-6oqfb2nl-20261206.aJQq02Ox/all-skip-inventory.json; SHA256 47f19df99bdb2a730e238089978c2626c8c5afff86ae30d225b809ace32daaaa.
Full skip source-site proof retained: 328 lines; /var/tmp/gc-gate-ga-6oqfb2nl-20261206.aJQq02Ox/skip-source-sites.txt; SHA256 49116ffba7c87fcb5dff91a9d7b94f7c2b4b8a3854b5305282ff12174fe03ca7.
Full independent retention audit retained: 387 lines; /var/tmp/gc-gate-ga-6oqfb2nl-20261206.aJQq02Ox/evidence-audit.json; SHA256 60cb4970d1fdd4f6d7a27cf83ddb41890d6d9875480df0b1ddd81bded4b2bc5e.
Full exact CI job result retained: 530 lines; /var/tmp/gc-gate-ga-6oqfb2nl-20261206.aJQq02Ox/ci-required/windows-lane-result.txt; SHA256 1cec17e2ae36b3a0a43f0d1be68434d885cd8b56700a4334c552881a3158db20.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-gate-ga-6oqfb2nl-20261206.aJQq02Ox/runs/ga-6oqfb2nl.c3/evidence

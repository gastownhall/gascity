# Dependency security floors and lockfile fixes

**Prepublication checks:** **PASS**.

**Verdict:** **PASS**

Completed gate checks are accepted for guarded PR publication after GitHub restoration gcg-61687809 and mayor next-item instruction gcg-61915137. The P0 clearance/handoff is complete. Authenticated preflight finds no existing target PR for this source; source/base/tree and retained full-suite receipts were independently rechecked. Source ancestry guard PASS. This gate PASS authorizes PR publication; required native Windows CI and merge-time checks remain with the merge authority. The attributed security scanner result remains red and is disclosed below.

- Deploy bead: ga-bxqw7o70; build: ga-7xuqwu0o; review: ga-4kt2aau9 CLOSED/PASS.
- Reviewed source: `e3adf1413bff9fe81d367418bac6752b4a3fa279`; source branch builder/ga-7xuqwu0o is provenance only.
- DEPLOY_MODE: remote; BASE_REF: origin/main; gate_base: `b463ed37e577286c676ddbb3c5d983ff1c5d4c20`.
- Pinned clean validation merge: `04438d90ad7dd5ad5c21627f6fc6ab04db11530a`; tree: `135ef772a5e0bab4434fddf25f740a3d4dd2afe8`.
- merge_state: clean (origin/main@b463ed37e577286c676ddbb3c5d983ff1c5d4c20; files:none); gate_base_kind: current-tip.
- merge_validation: the standard merge authority rechecks merge state and CI on the exact published PR head; deployer does not merge or rebase.
- PUSH_REMOTE: fork, selected by the read-only origin push capability probe; CI closure computed for origin/fork and identical.
- Updated: 2026-12-30T22:44:58.870000+00:00.

## Release criteria

| # | Prepublication check | Evidence |
|---|---|---|
| 1 | PASS | Both reviewed commits 267b05a0b3007f597068b3edba9c6562fe6e2aa5 and e3adf1413bff9fe81d367418bac6752b4a3fa279 are in the source range; reviewer read both and recorded PASS at the exact source. SHA resolved against git; no branch-tip substitution or carryover. |
| 2 | PASS for local acceptance; PR-description delivery pending push | Lockfiles resolve es-toolkit1.54.0 and domutils4.1.2; npm/pnpm overrides agree; current full Python floor target passed all5 named cases. Fresh CI-pinned OSV2.7.0 plus security_scan_gate.py confirm nine targeted rows removed (BASE19 to HEAD10); ten unchanged BASE-reproduced rows are attributed by the four-clause protocol below. The historical two-orjson count is superseded by the fresh result. PR-DESCRIPTION retained verbatim for eventual publication. |
| 3 | PASS | Complete canonical C3 rc0/full-suite with fresh remote predicates; local floor complete; all current required-CI leaves accounted. Counts, scope, SKIPs and Python case evidence below. |
| 4 | PASS: recorded review | No unresolved HIGH review findings. Informational major-version-override compatibility analysis is in ga-4kt2aau9. Remaining scanner rows, if any, are disclosed separately and never called green. Live PR objections remain to be read at the push. |
| 5 | PASS: gated tree | Independently empty git status in pinned merge scratch; assigned worktree has no source edits. Isolated branch/record commit and publish guards remain at publication. |
| 6 | PASS | Clean merge; bazel build --config=remote-exec --noremote_local_fallback //... rc0, including build/nogo/vet, receipt `/var/tmp/gc-gate-ga-bxqw7o70.5z33ucdg/independent-c6.output`. Hooks disabled only when materializing the scratch commit. |
| 7 | PASS | Six files, one dependency-security theme: two manifests, three lockfiles and the existing floor module's two added floor rows. No Go change, workflow change, new feature or internal document contamination. |

## Acceptance and the security report

The unchanged bridge/ink/openclaw versions remain in place. domutils4.1.2 intentionally crosses htmlparser2 10's ^3.2.2 range; the reviewer verified linkedom ESM/CJS, htmlparser2 and ink compatibility, and the canonical current unit phase includes the bridge's tests. The fresh floor/parity evidence below independently exercises every committed lockfile. Static lock proof: `/var/tmp/gc-gate-ga-bxqw7o70.5z33ucdg/lock-static-audit.json`.

scanner_pin: `/var/tmp/gc-gate-ga-bxqw7o70.5z33ucdg/scanner-pin.json`; CI SHA256160c6253e2922e9e0a6a9771c5c4c40a4b3c6090b34a3cdd5e80c96cc2e4218b was rechecked against the reused executable; version2.7.0 verified. It is the current merged workflow's pin, not an unverified old result.

scanner command: osv-scanner scan source -r . -L requirements.txt:.github/requirements/mcp-agent-mail.txt --config <explicit empty TOML> --no-call-analysis=all --format <json|sarif> --output-file <retained report>. Both formats completed with scanner exit0 or1 (a finding is not scanner setup failure). Then the workflow's security_scan_gate.py ran with the current allowlist, both raw reports, a filtered SARIF output and a Markdown summary.

security_scan_gate_exit: 1
remaining_blocking_rows: 10
security_scan_acceptance: targeted domutils/es-toolkit advisories absent; nine blocking rows removed (BASE19 -> HEAD10), zero new blocking signatures. The old two-orjson report is historical. Every remaining HEAD signature reproduces in a full same-command scan of the pinned BASE during this gate. **The scanner stays red: actual exit1 on HEAD and BASE.** No allowlist, expiry, policy or threshold changed; no waiver.

Attribution proof: `/var/tmp/gc-gate-ga-bxqw7o70.5z33ucdg/proof/security-attribution/comparison.json`. Clause1: scanner/workflow/allowlist and remaining vulnerable versions are unchanged; none is diff-owned. Clause2: three new condition trackers use the gm-sf3238 discovering-run exception only after BASE proof landed with clauses1/4 clear. Clause3d: same scanner pin, commands, settings and allowlist reproduce all10 HEAD signatures without this diff at `b463ed37e577286c676ddbb3c5d983ff1c5d4c20`; raw BASE JSON/SARIF and summary retained under `/var/tmp/gc-gate-ga-bxqw7o70.5z33ucdg/proof/security-scan-base/`. Clause4: no new test file, test target, census bump or policy change; BASE proof supplies the stronger same-directory proof for overlapping lockfiles. One tracker per package/version condition.

failure_attribution: Security Scan ws@8.23.1 -> ga-06j76sqp | clause3:d — exact BASE signatures reproduced (6 rows,2 advisories).
failure_attribution: Security Scan tar@8.1.4 -> ga-25dfz9ru | clause3:d — exact BASE signatures reproduced (2 rows,1 advisory).
failure_attribution: Security Scan js-yaml@4.3.2 -> ga-c3onml9n | clause3:d — exact BASE signatures reproduced (2 rows,1 advisory).
clause-4-guard: proof=d; added_test_load=no; new_test_file=no; new_test_target=no; census_bump=no.
scanner_is_green:false
base_scan_gate_exit:1
base_scan_blocking_rows:19

```text
| osv-scanner | `contrib/mayor-chat/package-lock.json` | ws@8.23.1 | GHSA-rx28-c24h-x234, CVE-2026-162253 | HIGH 7.5 | blocking |
| osv-scanner | `contrib/mayor-chat/package-lock.json` | ws@8.23.1 | GHSA-w7p6-25gg-jppr, CVE-2026-162252 | HIGH 7.5 | blocking |
| osv-scanner | `contrib/openclaw-bridge/package-lock.json` | tar@8.1.4 | GHSA-qxp6-2fh7-hvwj, CVE-2026-162048 | HIGH 7.5 | blocking |
| osv-scanner | `contrib/openclaw-bridge/package-lock.json` | ws@8.23.1 | GHSA-rx28-c24h-x234, CVE-2026-162253 | HIGH 7.5 | blocking |
| osv-scanner | `contrib/openclaw-bridge/package-lock.json` | ws@8.23.1 | GHSA-w7p6-25gg-jppr, CVE-2026-162252 | HIGH 7.5 | blocking |
| osv-scanner | `contrib/openclaw-bridge/pnpm-lock.yaml` | tar@8.1.4 | GHSA-qxp6-2fh7-hvwj, CVE-2026-162048 | HIGH 7.5 | blocking |
| osv-scanner | `contrib/openclaw-bridge/pnpm-lock.yaml` | ws@8.23.1 | GHSA-rx28-c24h-x234, CVE-2026-162253 | HIGH 7.5 | blocking |
| osv-scanner | `contrib/openclaw-bridge/pnpm-lock.yaml` | ws@8.23.1 | GHSA-w7p6-25gg-jppr, CVE-2026-162252 | HIGH 7.5 | blocking |
| osv-scanner | `internal/api/dashboardspa/web/package-lock.json` | js-yaml@4.3.2 | GHSA-2xrw-5p2q-h55j, CVE-2026-162278 | HIGH 7.5 | blocking |
| osv-scanner | `internal/api/dashboardspa/web/pnpm-lock.yaml` | js-yaml@4.3.2 | GHSA-2xrw-5p2q-h55j, CVE-2026-162278 | HIGH 7.5 | blocking |
```

Full raw JSON/SARIF, gate output and exact own-script command: `/var/tmp/gc-gate-ga-bxqw7o70.5z33ucdg/proof/security-scan/`, `/var/tmp/gc-gate-ga-bxqw7o70.5z33ucdg/security-scan.sh` and `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.ci-1798667111/proof/security-scan/output.txt`.

## Full C3 execution

```text
env GC_GATE_REMOTE_ENABLED=1 LOAD_GATE_MAX_WAIT=60 GC_REMOTE_GATE_FLOOR_GIB=25 GC_REMOTE_GATE_CAP=2 ISOLATED_TEST_BEAD=ga-bxqw7o70 GC_GATE_DELTA=off GC_GATE_LOAD_DEFER_MAX=3 DOCKER_HOST=unix:///run/user/1000/podman/podman.sock TESTCONTAINERS_RYUK_DISABLED=true BEADS_ALLOW_UNREAPED_TESTCONTAINERS=1 /home/jaword/projects/gc-management/packs/actual/all/scripts/gate-criterion3.sh --repo /var/tmp/gc-merge-validate.ga-bxqw7o70.dw06j0zr --base b463ed37e577286c676ddbb3c5d983ff1c5d4c20 --bead-json /var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/bead.json --owned /var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/diff-owned.txt --run-dir /var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence
```

test_cmd_scope: full-suite
test_exec_mode: remote-exec
test_counts: {"PASS": 177664, "FAIL": 0, "SKIP": 629}
tests_green: true
waiver_ref: none
failure_attribution: scanner conditions attributed above; C3 test failures:none
heavy_mode: none (`/var/tmp/gc-gate-ga-bxqw7o70.5z33ucdg/heavy-classify.txt`)
fallback_reason: none
farm_test_seconds: 13311.728
test_exec_bep: /var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/<phase>.bep.json
execution_receipt: /var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/execution.json
test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/logs
floor_test_log_dir: /var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs
owned_topup: []
diff_tests_executed (Go): none (no Go test/body/helper/skip-guard hunk).
diff_tests_executed (Python): no function-body change; the two module-level FLOORS input entries are covered by all5 unchanged named floor cases below. The full-suite unit phase contains that entire target.
platform_lane_log (Windows-tagged diff-owned test): n/a (none).
ci_lane_run: n/a (no CI-config change).

Every main phase forced --nocache_test_results and --noremote_local_fallback. Every result was remote, uncached, attempt1 and inside its phase window with a terminal verdict. No result from the old held gate is credited here, and no phase is stitched from another run. Python cases are reported separately below; their supplemental name-reporting run does not replace any phase or alter these canonical counts.

| Phase | Fresh remote results | Cached local/remote | Retried/other strategy | Window |
|---|---:|---|---|---|
| unit | 454 |0/0|0/0|valid|
| acceptance | 26 |0/0|0/0|valid|
| integration-packages | 96 |0/0|0/0|valid|
| integration-full | 17 |0/0|0/0|valid|
| integration-latency | 1 |0/0|0/0|valid|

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

admission:
```json
{
  "class": "remote",
  "floor_gib": 25.0,
  "free_gib": 326.75395584106445,
  "waited_seconds": 0.001,
  "cap": 2
}
```

split_strict:
```json
{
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
}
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
      "farm_test_seconds": 84.18,
      "evidence_errors": [],
      "probe": [
        "GATE_FARM_PROBE waiting waited=0s load1=61.91 load5=65.77 load15=37.68 cpus=32 threshold=50 max_wait=600s",
        "GATE_FARM_PROBE verdict=clear waited=20s load1=44.34 load5=61.51 load15=36.87 cpus=32 threshold=50 max_wait=600s",
        "GATE_FARM_PROBE window readings=8 max_load1=45.59 over_threshold=0 threshold=50"
      ],
      "test": [
        "stores: city proxied-server, rig proxied-server; cpus 32; loadavg 39.18 58.16 36.79 29/2115 39123"
      ],
      "window": {
        "readings": 8,
        "max_load1": "45.59",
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

floor_topup: complete, all14 jobs exit0. Remote admission was released according to floor_topup.remote_slot: {"released": true, "outcome": "released"}. The native floor is required additional coverage, not remote-execution credit.

| Native floor step | Exit | Log |
|---|---:|---|
| cmd/gc | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-0.log` |
| examples/gastown | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-1.log` |
| internal/beads | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-2.log` |
| internal/beads/beadstest | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-3.log` |
| internal/beads/exec | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-4.log` |
| internal/doctor | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-5.log` |
| internal/runtime/herdr | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-6.log` |
| internal/runtime/runtimetest | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-7.log` |
| internal/runtime/tmux | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-8.log` |
| test/acceptance/helpers | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-9.log` |
| test/integration | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-10.log` |
| step 11 | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-11.log` |
| step 12 | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-12.log` |
| step 13 | 0 | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/floor-logs/floor-13.log` |

## Python by-name and remaining SKIP evidence

The canonical fresh unit run included //tools/bazel/rules:lockfile_security_floors_test and recorded5 tests, OK, no skips. Since its normal unittest reporter prints dots, an additional Bazel run of that unchanged entire target and the bridge parity target uses run_under only to set unittest.main verbosity2. It changes no selection, assertion or verdict; no file in the tested tree is rewritten. This is focused supplemental name/reason evidence, not a substitute suite. Command: `/var/tmp/gc-gate-ga-bxqw7o70.5z33ucdg/named-floor-command.json`; full retained receipt: `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.ci-1798667111/proof/named-floor/output.txt`.

```text
test_version_key_orders_semver (__main__.LockfileSecurityFloorsTest.test_version_key_orders_semver) ... ok
test_below_floor_flags_only_low_copies (__main__.LockfileSecurityFloorsTest.test_below_floor_flags_only_low_copies) ... ok
test_package_lock_floors (__main__.LockfileSecurityFloorsTest.test_package_lock_floors) ... ok
test_pnpm_lock_floors (__main__.LockfileSecurityFloorsTest.test_pnpm_lock_floors) ... ok
test_every_listed_lockfile_exists (__main__.LockfileSecurityFloorsTest.test_every_listed_lockfile_exists) ... ok
```

The bridge parity module has an unchanged skip guard for its optional TypeScript-rule comparison. The target does not supply --rules-ts-typescript; the module and test body are unchanged, and the changed floor module is not imported or consulted by this skip. Exact runtime name/reason, source/guard and reach proof:
```json
{
  "canonical_log": "/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.c3-1798667111/evidence/remote/logs/unit-32b367f5e260cf1916f9.log",
  "target": "//contrib/openclaw-bridge:lockfiles_in_sync_test",
  "test": "test_rules_ts_typescript_matches_lock",
  "site": "tools/bazel/rules/pnpm_lock_in_sync_test.py:155",
  "unchanged_entire_module": true,
  "source_reason": "no --rules-ts-typescript",
  "guard": "CHECK_RULES_TS parsed from original argv; target supplies only contrib/openclaw-bridge positional path",
  "helper_reach": "pnpm parity module does not import changed floor module or consult FLOORS; only stdlib and its unchanged functions",
  "reporting_evidence": "VERIFIED: actual unchanged bridge target printed the name and identical optional-mode reason",
  "runtime_skip_lines": [
    "test_rules_ts_typescript_matches_lock (__main__.LockfilesInSyncTest.test_rules_ts_typescript_matches_lock) ... skipped 'no --rules-ts-typescript'"
  ],
  "reporting_receipt": "/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.ci-1798667111/proof/named-floor/output.txt"
}
```

skip_inventory: `/var/tmp/gc-gate-ga-bxqw7o70.5z33ucdg/proof/skip-audit/inventory-final.json`.
Strict Go-event SKIP audit: 687 retained raw events across608 logs; every event has its unchanged unique source site/function/guard and printed reason, with no changed Go helper in reach. Unresolved0. There is no changed Go helper anywhere in this six-file diff; the changed Python floor module is covered above. Canonical counts are the runner's counts, not a sum of repeated raw diagnostics or supplemental cases.

## Fast lanes and observed load

3b: format, make lint and make bazel-sync followed by git diff --exit-code ran first, each in its own fresh view with the recorded numeric base through gate-base.sh, through isolation and a private bd namespace. Every fast command exit0. No fast lane wrote the later C3 merge tree. No policy attribution or waiver used.

```text
c6: GATE_STEP_RUN v1 verdict=no-wait class=farm reason=executor-rc
format: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=1 run_start_load=18.93 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=21.60 wait_max_load=21.60 wait_mean_load=19.95 wait_readings=4 read_errors=0 prewait_s=60
policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=1 run_start_load=21.70 run_max_load=23.47 run_mean_load=23.47 run_readings=1 wait_first_load=19.45 wait_max_load=22.06 wait_mean_load=21.23 wait_readings=4 read_errors=0 prewait_s=60
drift: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=1 run_start_load=20.14 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=22.23 wait_max_load=22.23 wait_mean_load=20.93 wait_readings=4 read_errors=0 prewait_s=60
runner-policy: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=1 run_start_load=31.95 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=23.14 wait_max_load=31.95 wait_mean_load=26.32 wait_readings=4 read_errors=0 prewait_s=60
windows-lane: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=1 run_start_load=27.10 run_max_load=40.17 run_mean_load=34.87 run_readings=11 wait_first_load=31.38 wait_max_load=31.38 wait_mean_load=29.49 wait_readings=4 read_errors=0 prewait_s=60
named-floor: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=1 run_start_load=23.80 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=25.50 wait_max_load=25.50 wait_mean_load=24.39 wait_readings=4 read_errors=0 prewait_s=60
security-scan: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=1 run_start_load=23.20 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=23.75 wait_max_load=23.88 wait_mean_load=23.51 wait_readings=4 read_errors=0 prewait_s=60
base-scan: LOAD_GATE_SUMMARY threshold=15 waited_seconds=60 wait_timed_out=1 run_start_load=27.00 run_max_load=NA run_mean_load=NA run_readings=0 wait_first_load=25.01 wait_max_load=27.00 wait_mean_load=26.22 wait_readings=4 read_errors=0 prewait_s=60
C3 wrapper: LOAD_GATE_SUMMARY threshold=15 waited_seconds=0 wait_timed_out=0 run_start_load=19.69 run_max_load=27.84 run_mean_load=21.44 run_readings=46 wait_first_load=19.69 wait_max_load=19.69 wait_mean_load=19.69 wait_readings=1 read_errors=0
```

floor_topup.load:
```json
{
  "threshold": 15,
  "waited_seconds": 60,
  "wait_timed_out": 1,
  "run_start_load": 22.44,
  "run_max_load": 27.95,
  "run_mean_load": 26.52,
  "run_readings": 10,
  "wait_first_load": 21.51,
  "wait_max_load": 22.5,
  "wait_mean_load": 22.15,
  "wait_readings": 3,
  "read_errors": 0
}
```

LOAD_GATE_MAX_WAIT60 and CPUWeight100 were used under mayor gcg-60086273; ordinary timed-out waits are recorded above. Standard admission, memory/disk floors, rootless runtime probe, pinned bd in private test storage, blocker rechecks and source/tree binding remain in force. No workload on /mnt/fast and no synthetic host load. The isolation wrapper reports PASS-THROUGH for /var/tmp fresh views: it makes no second clone and strips no ambient variables. Each view is independently the exact clean merge tree, and each wrapped job creates private BEADS_DIR and receives the pinned test bd. Retained GC_GATE_DELTA=shadow and GC_GATE_REMOTE_ENABLED=1 are orchestration flags, absent from the own post scripts/production sources; ambient GOFLAGS/GOOS/GOARCH/CGO_ENABLED/GOWORK/GOCACHE overrides are unset. The Windows job only builds and compiles tests. See `/var/tmp/gc-gate-ga-bxqw7o70.5z33ucdg/post-environment-account.json`; no clean-environment claim is inferred from the wrapper.

## ci-required accounting

ci_required_closure: python3 /home/jaword/projects/gc-management/packs/actual/deployer/scripts/ci_required_triggers.py /var/tmp/gc-merge-validate.ga-bxqw7o70.dw06j0zr b463ed37e577286c676ddbb3c5d983ff1c5d4c20 e3adf1413bff9fe81d367418bac6752b4a3fa279 <origin|fork>
workflow_blob: 3e3d862bca69271ddf02df0848da25899b5a3293
Both modes produced identical closure output, so final push permission selection does not change the local job account.

```text
diff b463ed37e577286c676ddbb3c5d983ff1c5d4c20...e3adf1413bff9fe81d367418bac6752b4a3fa279: 6 changed files
  filter packs                no match
  filter credential_provider  no match
  filter shared               no match
suite_mode: filtered  (shared filter did not match)

ci-required needs 7 jobs; transitive closure 7 jobs
job key                                  kind       runs-on                    trigger
runner-policy                            LEAF       linux                      EVERY-PR
changes                                  LEAF       linux                      EVERY-PR
check                                    AGGREGATOR linux                      EVERY-PR
  credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'
  pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'
  windows-lane                           LEAF       linux                      EVERY-PR
  windows-lane-test                      LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} EVERY-PR

6 LEAF jobs need a status; the rest are rolled up through their needs.
```

ci_required_accounting:

| LEAF | Status | Evidence |
|---|---|---|
| changes | LOCAL-PASS | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.ci-1798667111/closure.txt` |
| credential-provider-windows | NOT-TRIGGERED | `  credential-provider-windows            LEAF       NON-LINUX ${{ needs.runner-policy.outputs.runner_windows }} NOT-TRIGGERED  if: needs.changes.outputs.credential_provider == 'true'` |
| pack-gate | NOT-TRIGGERED | `  pack-gate                              LEAF       linux                      NOT-TRIGGERED  if: needs.changes.outputs.packs == 'true'` |
| runner-policy | LOCAL-PASS | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.ci-1798667111/proof/runner-policy/output.txt` |
| windows-lane | LOCAL-PASS | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.ci-1798667111/proof/windows-lane/output.txt` |
| windows-lane-test | DEFERRED-TO-PR-CI reason=non-linux-runner | `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.ci-1798667111/windows-native-reach.json` |

Own workflow commands are retained in `/var/tmp/gc-gate-ga-bxqw7o70.5z33ucdg/ci-job-command-plan.json`. Windows-lane ran its exact four steps (whole Windows build, tests compile, nogo Windows build/tests compile and whole Darwin build/tests compile) in a fresh view, serially with the other post commands, through normal admission/load/isolation/private bd and blocker checks. LOCAL-PASS means those own commands exit0, not native OS tests. runner-policy used EVENT_NAME=pull_request, PR_AUTHOR=quad341, FORCE_BLACKSMITH empty and a fresh GITHUB_OUTPUT; changes is the closure tool account.

windows_reach (windows-lane-test): none; independent native allowlist import-closure computation, both ordinary/integration tag sets, exit0; `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.ci-1798667111/windows-native-reach.json`. Its runs-on expression was traced to the runner_windows output, a native Windows runner. credential-provider-windows is NOT-TRIGGERED; it is not a deferred test.

deferred_to_pr_ci: windows-lane-test (non-linux-runner)
not_covered: none
host_gap: none

PR Test plan line, derived from this completed account:
- [ ] Not run before this PR, must be green in its CI: windows-lane-test (non-linux-runner); not run anywhere: none. Merge only when "CI / required" is green on this head.

## Earlier hold and publication seam

The earlier December28 gate stopped on the repeated TestGcBdFixtureStopsCancelledOrderWriters teardown-barrier condition and retained its receipts. Its tracker ga-2urmcvbk is closed with a landed repair; this entire gate is fresh at the fetched base above. No old build, suite phase or scan was adopted. Only the scanner executable was reused after current-pin SHA256/version verification; its reports were regenerated here.

**Publication preflight:** authenticated commit-to-PR lookup found no associated target; scope/ancestry and source identity checks PASS. The eventual PR will be verified at the exact published head, with the mandatory current and historical scanner evidence delivered in its body.

GitHub restoration and P0-first prerequisites are satisfied. Publish this exact reviewed source plus this record through the ordinary isolated-branch guards; verify the PR body and exact head before handoff. If the target changed, already merged/closed or receives outside engagement, follow the applicable disposition protocol; never assume absent objections from this offline record. No rebase/force push/shared builder branch. Final branch clean/ancestry/record-fit/qualifier checks and PR existence/head verification belong at that publication boundary. No status/merge-request before exact-head clearance; merge belongs to MPR.

Current scan update to accompany mandatory PR-DESCRIPTION: The fresh CI-pinned scan removes all targeted domutils/es-toolkit findings (19 BASE blocking rows to10 after this change). The10 remaining rows affect unchanged ws8.23.1,tar8.1.4 and js-yaml4.3.2. Every row reproduces on the base; tracked separately. Both scans still exit1. The older orjson count below is review-time evidence, superseded by this current result.

Required PR-DESCRIPTION retained verbatim for eventual Maintainer notes, explicitly labelled historical review-time evidence and accompanied by this current scan update:

- A lockfile-only change does not start the Security Scan workflow, so it was run locally at this head with the CI pins (osv-scanner v2.7.0, then `security_scan_gate.py`). 2 blocking rows remain, both `orjson@3.11.8` in `.github/requirements/mcp-agent-mail.txt` (PYSEC-2026-4403, PYSEC-2026-4406). They predate this change and are handled separately, so the scan stays red until that lands.
- The `domutils` override crosses a major under `htmlparser2` 10.1.0 (which asks for `^3.2.2`), reached through openclaw's `linkedom`. Neither fix exists on 3.x.
- Runtime checks made with this same lockfile change on main 68a2d72dbdc: linkedom (ESM and CJS) and htmlparser2 10 on domutils 4.1.2, ink on es-toolkit 1.54.0, and both packages' own tests after `npm ci` from the new locks.

## Resumed publication audit

- Resumed: 2026-12-31T17:02:57.265939+00:00.
- Actual gate base remains `b463ed37e577286c676ddbb3c5d983ff1c5d4c20`; the live base before publication is `920375bbb5a26afd35d380bd41b63fc9c32e16e2`. No retained result is relabelled as a run on that newer base.
- Retained 6 receipt hashes, all five remote phase predicates, canonical by-name reader (177664 PASS,0 FAIL,629 SKIP), named Python floor5, scanner BASE19/HEAD10 exact signatures, current open condition trackers and terminal service handles independently verified again.
- Audit: `/var/tmp/gc-gate-ga-bxqw7o70.5z33ucdg/resume-publication-audit-20261231T1658.json`. Detailed logs and scanner proof remain at `/var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.e3adf1413bff.ci-1798667111/proof/final-audit`.
- Mandatory reviewer PR-DESCRIPTION retained verbatim, explicitly labelled historical and paired with current scanner19->10 result; PR delivery/readback is required before the deploy bead closes.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-heavy-gate/runs/ga-bxqw7o70.c3-dependency-security/evidence

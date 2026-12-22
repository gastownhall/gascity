# Darwin Go compile and nogo release gate

**Verdict:** **PASS**

- Bead: ga-ch0qskxj; build ga-i7u4r3t; exact-source review PASS ga-aujhlapz.
- Reviewed source: `4c4d655005dfdb2acc1c26cee5fb3bfc7c20f61e`. Provenance `builder/ga-i7u4r3t` was never a push target.
- Base: `origin/main@51edabb809b9b6ac439f55659ac5b573222ae7d1`.
- Merge validation commit: `a595982a6f7874fab4af478bc6fbb45f662cfc4d`; tree `fbfffaad78a247b7c634cf0dbaccf214142de543`.
- Deploy branch: `deploy/ga-ch0qskxj-gate`; PR https://github.com/gastownhall/gascity/pull/9858.
- Criteria authority: supplied release-gate-criteria protocol, root AGENTS.md, TESTING.md and contributor release-gate conventions. This checkout has no docs/PROJECT_MANIFEST.md.

| # | Criterion | Result and evidence |
|---|---|---|
| 1 | Review PASS | PASS. Review ga-aujhlapz names the exact reviewed source above. No carryover or substitute branch tip. |
| 2 | Acceptance criteria | PASS. Architect ruling ga-3m5jrx AC1–AC9 verified below; deferred CI timings measured and the SDK-fetch premise resolved from client resolution plus byte-identical Linux/Darwin SDK inputs. |
| 3 | Tests pass | PASS. One full fresh remote source chain, all phases and split-strict pass, both owned tests pass by name; all skips accounted. Required CI jobs pass on the reviewed source. |
| 4 | High findings | PASS. Exact-source review has zero unresolved HIGH findings. |
| 5 | Clean branch | PASS. Clean reviewed branch before recording; publication adds only this gate record, commits it with normal hooks and verifies a clean worktree before pushing. |
| 6 | Merge validation | PASS. Clean hooks-off merge onto the frozen base; remote-only build/nogo/vet of all 1,527 targets passed in 159.547 s. No deployer rebase. |
| 7 | Feature theme | PASS. One CI feature: compile and analyze Darwin Go inputs in the existing Bazel unit lane. The generator, pure-mode dependency patch, dashboard embed selection and documentation implement that feature. |

## Acceptance evidence

- AC1: undefined parseProcArgs3 in cmdline_darwin.go is rejected; Linux pidutil control passes.
- AC2: unnecessary int64 conversion in hostboot_darwin.go is rejected by unconvert; Linux control passes. make lint rejects it; make lint-changed passes, matching TESTING.md.
- AC3: an added ProcessEnvValue parameter is rejected at cross-package callers; Linux proctable/acp controls pass.
- AC4: PID format %d changed to %s yields SA5009 in the Darwin file; Linux control passes.
- AC5: traversal from the TestRunner through input artifacts to their producing actions finds 5,914 required actions: Darwin GoCompilePkg 2,157, RunNogo 2,461, ValidateNogo 878, GoStdlib 1, GoLink **0**. All seven Darwin configurations specify darwin_arm64, pure=true and collect_code_coverage=false. Registered Darwin GoLink actions (269) are not required. A filegroup dependency fails analysis with the rule's no-validation-output diagnostic.
- AC6: adding a valid Go package makes --check reject the stale list; make bazel-sync includes it and a second sync is a byte-identical fixed point. An uncovered private target is rejected. Both owned fixture tests passed in the source suite.
- AC7: make check passes (315 targets), make dashboard-check passes, npm production build passes, and an actual npm run preview returns HTTP200. Coverage passes; its parent has coverage=true while every Darwin configuration remains false. Linux rebuild explains seven changed actions: three metadata actions and four remote cache-hit spawns (patched beads compile/nogo and two gc links); zero uncached or changed first-party Linux compiles.
- AC8: independent profiles below; cold forces remote cache acceptance off and uses a new output base plus initially empty private repository cache. Execution logs verify all 5,497 Darwin spawns executed remotely without cache hits. Warm runs use clean local state. Fork-cache deep source-input probe appends a comment to internal/beads/beads.go: 342 Darwin compile/nogo spawns re-execute locally; no Darwin linking. All source changes are restored.
- AC9: the real patch applies; a deliberately mismatched hunk is rejected with Error applying patch, and restoration makes analysis pass. TESTING.md carries the scope and regeneration recipe.

Three temporary caller/probe setup errors are preserved, rather than erased: an errorlint fixture substituted for the requested SA5009 fixture, and test-only ci presets supplied to aquery and a dashboard build. Their corrected invocations resume only unfinished checks. No clean-source test failed, no source suite was retried, no failure was attributed, and no waiver was used.

## SDK resolution and the deferred cold-fetch question

The Go SDK extension selects the **host** when MODULE.bazel omits goos/goarch. Its materialized repository declares linux/amd64 Go1.27.4; changing the target to darwin_arm64 creates no Darwin SDK repository. Both the required-action closure and execution logs contain only Linux-host SDK tools.

The empty-cache cold client materialized Go1.27.4's Linux archive (70,680,823 bytes), SHA256 `7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840`, and completed the Darwin check. The fresh PR client also materialized the SDK repository through the remote repository-contents cache.

A byte-for-byte input comparison is the worker-boundary proof: all **5,948** raw SDK inputs in the cold Darwin execution are already present with identical digests in the baseline Linux build; added inputs=0, mismatches=0. SDK repository download/materialization is client-side, and workers receive declared SDK inputs through the existing CAS path. Thus this feature introduces no SDK fetch for a network-restricted fork worker. This resolves the separate-Darwin-SDK premise through measured input identity and the repository-rule implementation; it does **not** claim a newly provisioned physical cold fork-worker observation.

## Timing evidence

| Check | Bazel elapsed seconds | Evidence |
|---|---:|---|
| Cold remote | 231.311 | 5,858 remote spawns; 5,497 Darwin spawns, zero cache hits, zero Darwin links |
| Warm, clean local state / remote cache | 19.439 | All Darwin spawns cache hits |
| Fork-cache warm | 20.802 | Read-only cache, local test body |
| Fork-cache after deep source-input change | 99.825 | 342 Darwin compile/nogo spawns executed, 343 total local spawns |

The architect budget is cold <=360 s, warm PR unit-job p50 <=159 s. Five before samples have job p50=112 s; five after samples p50=60 s (Bazel-step medians 75 / 29 s). Baseline mode is fork-rw; after mode is remote. This is an observed comparison, not a controlled same-pool estimate. After samples are the initial successful PR workflow plus four serialized timing-only reruns of its successful unit job; no failed CI job was retried.

| Sample | Before run/job, seconds | After attempt/job, seconds |
|---|---|---|
| 1 | [47671565465/146151743147](https://github.com/gastownhall/gascity/actions/runs/47671565465/job/146151743147), 264 | [1/146403144481](https://github.com/gastownhall/gascity/actions/runs/47750837683/job/146403144481), 101 |
| 2 | [47658336969/146109969581](https://github.com/gastownhall/gascity/actions/runs/47658336969/job/146109969581), 65 | [2/146404128003](https://github.com/gastownhall/gascity/actions/runs/47750837683/job/146404128003), 60 |
| 3 | [47689286957/146207924012](https://github.com/gastownhall/gascity/actions/runs/47689286957/job/146207924012), 66 | [3/146404865000](https://github.com/gastownhall/gascity/actions/runs/47750837683/job/146404865000), 56 |
| 4 | [47701389959/146246115724](https://github.com/gastownhall/gascity/actions/runs/47701389959/job/146246115724), 178 | [4/146405480758](https://github.com/gastownhall/gascity/actions/runs/47750837683/job/146405480758), 61 |
| 5 | [47698842333/146238054994](https://github.com/gastownhall/gascity/actions/runs/47698842333/job/146238054994), 112 | [5/146406083970](https://github.com/gastownhall/gascity/actions/runs/47750837683/job/146406083970), 56 |

## Full-source test integrity

- test_cmd_scope: full-suite
- test_exec_mode: remote-exec; fallback_reason: none
- test_cmd: gate-criterion3.sh over the five documented unit, acceptance, integration-packages, full integration minus the separate latency tests, and latency phases. Each forces nocache_test_results and no remote-local fallback; every result is remote, uncached, attempt1, within its phase window. Required split-strict adds 30 successful shards.
- test_counts: PASS=163681, FAIL=0, SKIP=624 (top-level result lines; repeated jobs count separately).
- diff_tests_executed: TestDarwinCheckGeneratesTheDepListAndTracksDrift PASS; TestDarwinCheckRefusesARestrictedTargetNothingCovers PASS. The non-Go darwin_check_test also actually passes remotely.
- test_exec_bep: unit434 + acceptance25 + integration-packages87 + full integration17 + latency1 =564 fresh results; plus30 split-strict shards =594.
- floor_topup: all14 native invocations exit0. Load5 start12.48, threshold15, waited0 s, max48.44, mean29.39; remote admission released before the floor.
- latency_leg: both named budgets PASS after a clear worker probe, max load1=42.60 below50.
- admission: remote floor25GiB, free46.82GiB, cap2, waited0.001 s. Worker-env and origin/main pins match; certificate valid.
- skip_justification: 880 raw skip events including subtests, 329 unchanged source sites, no unresolved locations. All ambiguous filename candidates are unchanged. Twelve complete tag/cgo test-binary import graphs show only scripts reaches the added helper hunks; no skip comes from scripts, so no BASE control is required. Both owned tests actually pass.
- raw evidence: 1,188 retained log/XML artifacts; all manifest hashes verified, no unfinished native logs. test_log_dir: /var/tmp/gc-gate-ga-ch0qskxj-20261206.auv4t0xr/runs/ga-ch0qskxj.c3/evidence/remote/logs
- execution.json SHA256: fcbff39f83ed38085b267bdeb22c60a5bbe59371cce966ddcebeb51b5bc84fed
- failure_attribution: none; waiver_ref: none.
- heavy_mode: none; delta shadow selects full, no narrowing.

Fast lanes passed before the suite: make lint/nogo, format, four shell guards, hook ownership, BUILD generation fixed point, schema drift, and complexity zero-growth form(ii) with identical raw head/base findings. Scratch commits disable hooks; the publication commit uses the normal hooks.

## CI accounting

ci_required_closure: ci_required_triggers.py on the merge scratch, frozen base and reviewed source with origin mode; ci.yml blob 3e3d862bca69271ddf02df0848da25899b5a3293; 6 LEAF jobs need a status.

| Leaf job | Status | Exact-source run |
|---|---|---|
| runner-policy | CI-PASS | [146403049463](https://github.com/gastownhall/gascity/actions/runs/47750837759/job/146403049463) |
| changes | CI-PASS | [146403180750](https://github.com/gastownhall/gascity/actions/runs/47750837759/job/146403180750) |
| credential-provider-windows | CI-PASS | [146403273204](https://github.com/gastownhall/gascity/actions/runs/47750837759/job/146403273204) |
| pack-gate | CI-PASS | [146403273187](https://github.com/gastownhall/gascity/actions/runs/47750837759/job/146403273187) |
| windows-lane | CI-PASS | [146403180669](https://github.com/gastownhall/gascity/actions/runs/47750837759/job/146403180669) |
| windows-lane-test | CI-PASS | [146403180733](https://github.com/gastownhall/gascity/actions/runs/47750837759/job/146403180733) |

ci_lane_run: [47750837683 attempt1](https://github.com/gastownhall/gascity/actions/runs/47750837683/attempts/1) PASS, draft-PR-triggered under the standing 3c ruling for the required Darwin validation graph consumed by unchanged bazel.yml. Lookup used ci-lane-run.sh by PR number. All later attempts are successful timing-only repetitions.

CI / required: [success](https://github.com/gastownhall/gascity/actions/runs/47750837759/job/146404125359) on the exact reviewed source. deferred_to_pr_ci: none. not_covered: none. Windows reach: n/a, the Windows jobs actually ran and passed. The gate-file-only publication produces a new PR head; its CI must be green before merge.

merge_state: clean (origin/main@51edabb809b9b6ac439f55659ac5b573222ae7d1)
gate_base_kind: current-tip
merge_validation: the clean synthetic merge tree was built/nogo-checked and ran the full source chain; merge authority checks the current PR head/base and CI at merge time. Deployer never merges.

All command logs, mutation/restoration records, profiles, SDK digests, source-site/import proofs and correction journals remain in `/var/tmp/gc-gate-ga-ch0qskxj-20261206.auv4t0xr`. Their compact audit records are acceptance-probes-adjudication.json, action-closure-normal.json, action-closure-coverage.json, profile-execution-audit.json, linux-keys-and-sdk-audit.json, sdk-cold-archive-evidence.json and ci-required-accounting.json.

prepush_suite: skipped
prepush_suite_c3_evidence: /var/tmp/gc-gate-ga-ch0qskxj-20261206.auv4t0xr/runs/ga-ch0qskxj.c3/evidence

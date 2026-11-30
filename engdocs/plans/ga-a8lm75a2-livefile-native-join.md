# Measure livefile before joining the native Windows lane

Owner: PM. Work bead: `ga-a8lm75a2` (scope J, P1).
Architecture: `ga-dezoodk5`, rulings R1–R8. Operator provenance:
`ga-6mn5ae52`; portfolio label `plan:ga-0k59jusl` remains in place.

The later long-path stamp repair (`ga-6xradhwf`) edits the body of the
Windows-only `TestExtendedLengthPath`. Its own reviewed PR needs a retained
native PASS for that test. Scope J first measures the existing livefile tests
and, if eligible, makes the package part of the native lane. It changes lane
membership only. PM packages this existing scope for builder; no duplicate
test or implementation child is needed.

## Start witness and current source

Freshly fetched main is `141b2f8bf5b201298a3bfd6bd04029880a8bbb8f`
(2026-11-30). PR #9640 landed retained verbose Windows test logs. W1 passed:

```sh
git fetch origin main
git grep -q -F 'actions/upload-artifact@' origin/main -- .github/workflows/ci.yml
```

Source inspection confirms `windows-lane-test` runs verbose native tests and
retains `windows-native.log` under an artifact name carrying the PR head SHA.
This observes the landed logging implementation; it does not establish any
livefile native result. Eligibility remains unknown until the measurement.

All three existing lists (`build.txt`, `test-build.txt`, `test.txt`) under
`.github/windows-lane/` currently omit livefile. The transitional
`test-windows-only.txt` list is absent. The containment-stamp source file is
also absent. Builder rechecks current main before starting and uses the lists
that exist then; scope A may retire the two compile lists independently.

## One scope, measured before publication

| Stage | Required result | Next action |
| --- | --- | --- |
| Whole-package scratch draft | All 11 names below PASS, no SKIP or FAIL; package `ok`; native job at most 15 minutes | Close the scratch PR unmerged and delete its branch; publish the identical join through the ordinary lane |
| Shared names alone fail or skip | Both Windows-only names PASS, no SKIP or FAIL; per-test log present; native job at most 15 minutes | Report the shared finding and check W3 before attempting the by-name fallback |
| By-name scratch draft, only after W3 | Both Windows-only names PASS, no SKIP or FAIL; native job at most 15 minutes | Close the fresh scratch PR unmerged and delete its branch; publish that identical by-name join |
| Any reopen condition below | Exact failure and retained log recorded | Return this same bead to architect; change nothing else |

For the first scratch draft, add `./internal/platform/livefile` to `test.txt`
and to `build.txt` and `test-build.txt` if they still exist. Preserve their
nesting: a package in the native-test list is also in each existing compile
list. The scratch draft contains only this membership change. It is never
marked ready, never given auto-merge, and is closed unmerged with its branch
deleted whatever the outcome. This cleanup does not authorize deleting any
other branch or worktree.

Read the retained native log for that scratch PR's actual head SHA. A test
name, package summary, cross-compile, or local Linux run is insufficient.

The fallback uses the existing transitional-list design from `ga-4cdgrbt6`
and requires its actual-main witness, W3:

```sh
git cat-file -e origin/main:.github/windows-lane/test-windows-only.txt
```

If fallback is needed while W3 is unmet, stop and return this bead to
architect with the shared-test finding and raw log. When W3 holds, measure
again on a fresh scratch draft selecting `TestExtendedLengthPath` and
`TestLongPath`. A package belongs to `test.txt` or `test-windows-only.txt`,
never both. Do not implement new selection machinery here.

## Acceptance by name

The whole-package form requires all of these existing top-level tests:

| Source | Required names |
| --- | --- |
| Shared `livefile_test.go` | `TestStatPinsIdentityAtSnapshot`, `TestStatUnixSocket`, `TestStatMissingIsNotExist`, `TestOpenAllowsRenameAndRemove`, `TestOpenMissingIsNotExist`, `TestOpenFileAppendAllowsRenameAndRemove`, `TestOpenFileAppendsFromEveryHandle`, `TestOpenFileReadWriteMissingIsNotExist`, `TestOpenFileRejectsUnsupportedFlags` |
| Windows-only `livefile_windows_test.go` | `TestExtendedLengthPath`, `TestLongPath` |

1. Each selected name has a real `--- PASS:` line, no SKIP and no FAIL; the
   package has an `ok` line; `windows-lane-test` finishes within 15 minutes.
   `TestStatUnixSocket` may skip when AF_UNIX is unavailable. That is a SKIP,
   so the whole-package form is then ineligible and the measured fallback
   rules apply. Do not weaken or suppress it.
2. The real PR contains the identical accepted join. Its own head-SHA artifact
   repeats the selected-name evidence; the scratch result never substitutes
   for that PR. Before/after evidence shows absence of livefile from the
   previous native log and presence of the required PASS lines after the join.
3. On this same bead, record each scratch and real PR number, run ID, job ID,
   head SHA, SHA-256 of the raw log, and native-job duration. Report the
   receipt and any shared-test finding to PM; send the shared finding to
   architect as required by the source contract. Identify scratch cleanup
   explicitly. Never claim landing from bead closure.
4. Only list membership changes. No Go source, test body, workflow command,
   BUILD file, policy-hash edit, new skip, baseline change, sharding, tagged-test
   definition, or evidence waiver. If any is needed, reopen to architect.
5. Run `make check` using Bazel; never invoke `go test` from the agent.
   The native Windows workflow supplies the platform run. No policy-hash
   change is expected because no step command changes; report a contrary
   check result rather than editing the hash. Use the normal review/deploy
   lane for the real PR and retain its required CI results.
6. Complexity has zero growth against the pinned base, with
   `engdocs/complexity-baseline.json` untouched. Follow the full
   `complexity-zero-growth.md.tmpl` rule: a green base requires a green
   canonical-merge check; otherwise compare base and merge check output with
   no worse row and run `COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff`
   with no new/regressed row or deleted function still present. Judge its
   lines, not exit status alone. PM's packaging base is the SHA above;
   deployer pins its own actual gate base.

## Landing and reopen boundaries

W4 is the accepted livefile entry on actual main, in `test.txt` or the
transitional list as appropriate:

```sh
git show origin/main:.github/windows-lane/test.txt | grep -qxF './internal/platform/livefile'
# By-name form: use test-windows-only.txt instead.
```

`ga-6xradhwf` remains unclaimed until W4 and its independent W5 stamp-file
witness both hold. Its later test-body edit requires native evidence at its
own reviewed head. Scope J's measurement proves eligibility of the earlier
tests only. Add no blocks edge from that bead to this one.

Return this same scope to architect with the retained log if either
Windows-only test fails or skips; a production/test change or new skip is
needed; the native job exceeds 15 minutes; per-test lines are missing;
transitional-list derivation disagrees with the gate's Windows tag on a
default-tag file; or the artifact route cannot serve (`platform-lane-log.py`
exit 5, the existing `hold:mayor` condition). Apply the existing routing/hold
protocol; invent no bypass.

Keep `ga-4t1d57sy` as the single evidence tracker. No new tracker, per-test
child, machinery, or blocker to the foundation deployment (`ga-3ail4o4w`),
scope A (`ga-c6388sbg`), session/sling joins (`ga-c9fooii1`, `ga-8493vzq8`),
Kubernetes work, or release. The completed portfolio bead `ga-agve8y1x`
stays closed. PM does not edit implementation, run the native measurement,
or claim an eligibility result in this plan.

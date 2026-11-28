# Read-only local-history retention planner

Existing S2a task: ga-5msudh98, P2. Architecture source: ga-89biogx8.
Pinned intake base: `aa76ef5838d3edbe77dbfd2bc88f378b56f119e4`.
Public context: [Refs #8931](https://github.com/gastownhall/gascity/issues/8931),
never Closes.

An operator must be able to inspect a retention plan before any history is
changed. This slice adds only the planner and its asset/test registration.
It changes no exporter, order, state, docs or live archive, and contains no
apply, replay, locking, sealing or reclamation behavior. Unset/empty/zero days
continues to mean disabled; there is no finite product default.

Keep S2a whole on this same existing test-first bead, validator -> builder.
No duplicate implementation child. Preserve the architect's full description
and every normative contract; the acceptance map here is a handoff summary.

## Clarification incorporated

Architect reply gcg-18898945 and S2a AMENDMENT 1 settle validation precedence
and correct the proposed one-second clock control. Parse arguments in order
(help exits 0; unknown flags or missing values exit 2), then check git/jq,
then validate DAYS. Zero days exits disabled before resolving or checking
archive, branch, state or seal. Only positive days checks seal, then archive,
then state source, then eligibility. A one-second earlier clock selects the
previous anchor at an exact boundary; a one-second later clock leaves that
anchor unchanged. No normative cutoff rule changed.

## Build and acceptance

P1. Add executable `internal/bootstrap/packs/core/assets/scripts/jsonl-archive-retain.sh`
using the settled Bash shape and existing dependencies: bash, git, jq, date,
awk and sort. Supported flags are --archive, --branch, --state-file, --days,
--seal and help. No force flag and no --apply implementation. Unknown flags
and invalid invocation/knobs return 2; help returns 0. Missing git/jq is a
named one-line invocation error. Human diagnostics go to stderr; successful
planning output is exactly one JSON object with status and reason. Planner
statuses return 0; it uses no exit-1 failure path.

P2. Flags override environment. Resolve archive, branch and state exactly as
the source contract: archive flag, GC_JSONL_ARCHIVE_REPO, then the pack state
archive; branch flag, GC_JSONL_ARCHIVE_BRANCH, then attached HEAD; state flag
or the pack state's jsonl-export-state.json. With active retention, missing
state source or absent .git is a bad invocation. A named nonexistent state
file is allowed. Detached HEAD and an explicit branch mismatch are separate
eligibility skips rather than a fallback to main.

P3. Validate digits and the existing 64-bit boundary, force base 10 so 08 is
8, and reject values above 36500 with the distinct named message. Zero prints
disabled/days-zero with no git invocation and does not inspect the seal.
For positive days, missing/empty seal is the exact named usage error from
the architecture; literal none is accepted. Relative paths are rejected.
Absolute directory seals are not implemented in S2a; do not pin that temporary
rejection in a test, because S2d will add them. Likewise test a generic unknown
flag rather than permanently pinning rejection of --apply.

P4. Every git call targets the explicit archive with `git -C`, unsetting
GIT_DIR, GIT_WORK_TREE, GIT_INDEX_FILE, GIT_OBJECT_DIRECTORY and
GIT_ALTERNATE_OBJECT_DIRECTORIES. Use command-line -c for configuration, never
GIT_CONFIG_* injection or an archive config write. Do not inherit an ambient
repository selector. All probes are read-only; a failed probe or unreadable
state yields skipped/unreadable. No git status, add, commit-tree, update-ref,
repack, prune, gc, reflog expire, fetch or push is permitted in this slice.

P5. Preserve the exact first-applicable reason order in the architectural
body; do not merge distinct states or evaluate a later reason first:

| Result | Ordered reasons |
| --- | --- |
| skipped | unreadable; remote-configured; detached-head; branch-mismatch; extra-ref; merge-in-history; keep-pack; alternates; linked-worktree; spike-alert-pending; clock-behind-tip; tip-outside-window |
| not-due | history-inside-window; already-rooted; hysteresis-not-reached |
| skipped when otherwise due | unreplayable-commit |
| planned | due |

The intended branch must be the only ref, ignoring only the reserved
refs/jsonl-archive-retain/ namespace. Tags, other branches, remote refs, stash
and notes count. Preserve linear-history, keep-pack, alternates and linked
worktree exclusions. Refuse retained commits with any raw header beyond tree,
parent, author and committer, including continued headers, only when otherwise
due. No mutation is justified by a successful eligibility probe.

P6. State precedence is primary valid JSON object, then valid .bak. Existing
files with no valid object skip unreadable; neither existing means no pending
alert. A nonempty pending_spike_alerts object or legacy pending_spike_alert
prevents trimming eligibility, preserving historical spike evidence. The
permanently set local pending_archive_push is not an eligibility input.
last_push_at affects only the informational pushed_before field.

P7. Read the clock only with date +%s. Compute cutoff = now - DAYS*86400 on
committer time. Scan the first-parent chain from root toward tip: the anchor
is the last commit in the leading consecutive run at or before cutoff; stop
at the first newer commit. Exact cutoff qualifies. A backdated near-tip commit
cannot move the anchor beyond that stopping point; a future-dated middle
commit conservatively stops the scan early. A tip after now or at/before
cutoff is skipped in the specified earlier order. An absent anchor, anchor
already at root, or root not strictly older than cutoff minus 86400 is not due.

P8. A planned object includes mode=local-only, days, cutoff_epoch, now_epoch,
tip, root, anchor, anchor_committed_at, dropped_commits, retained_commits,
pushed_before and seal=none with the exact types in the source contract.
Dropped commits are strictly before the anchor; retained includes anchor
through tip; their sum is the observed first-parent chain length. Skips and
not-due cases include known fields, including computed epochs/days. A shallow
archive stays eligible, with its shallow boundary as the observed root; never
hand-write its shallow file or assume it is a merge exclusion.

P9. Prove no file changes anywhere in the archive, including .git, worktree,
primary state or backup state. No lock or marker is created. Real git remains
under small synthetic fixtures; wrappers only observe/intercept the specified
clock or a controlled failing probe. No network, live-city archive, timers,
cold storage or host backup tooling is touched.

Build: implement P1-P9 and register the executable in the core BUILD asset
list and TestCoreMaintenanceExecAssets. Add separate helper/plan test files in
examples/gastown and the required resource-census entries. Reuse existing
helpers without editing maintenance_scripts_test.go or changing
TestJSONLExportMaintainsArchiveObjectDatabase. Keep both new helpers used:
dated synthetic histories and the date +%s pass-through wrapper. No exporter,
order, documentation, public Go surface, provider interface or common lock
implementation belongs here.

## Test-first evidence and downstream gate

Require named RED on the absent script, then behavioral GREEN and rule
mutations, rather than treating script existence as sufficient proof:

- Knob validation and TestJsonlArchiveRetainPlanValidationPrecedence: flag
  parsing/help, missing dependencies, invalid DAYS, disabled/no-git with absent
  archive/state and invalid seal, then active seal/archive/state checks;
  base-10/range/flag precedence and a generic unknown flag.
- Exact cutoff, corrected one-second control, backdated/future dates, sixteen
  daily commits retaining eight for the declared fixture, sparse histories,
  quiet tip, empty/single-commit history and strict hysteresis boundary.
- Every named ineligible shape, reason precedence and raw extra commit headers.
- Real local-only pending-push shape remains planned; state fallback and
  spike evidence remain protected; last_push_at is informational.
- Dry-run before/after hashing in planned, skipped and not-due cases, genuine
  shallow clone behavior, and immunity to ambient GIT_DIR.

Preserve the architecture's proposed test names, especially
TestJsonlArchiveRetainPlanDryRunMutatesNothing. Keep that proof in the last
part if the scope is ever split. S2b must verify that test actually landed on
fresh origin/main; a closed S2a bead or pushed test branch is insufficient.
Do not start S2b apply work or weaken that gate because this PM plan exists.

Run the owning Bazel targets with named verbose evidence and no owned SKIPs;
read actual shard logs if console truncation hides a name. Run bazel-sync,
the exact resource census/update flow and any required staged-diff council,
default-configuration test-target builds for nogo, active staged pre-commit,
check-hooks and make check. Never hand-raise resource counts. Complexity has
zero growth against the pinned gate base, with the prescribed base/merge
comparison if the baseline is already red; never edit its baseline here.
The builder records a real scratch-archive due/not-due/skip JSON demonstration
and before/after hashes. Existing exporter regression tests remain unchanged
and green; derive their inventory rather than treating an old count as fixed.

Keep the related edge to budget-deferred ga-bm4ur161; never retry or expand
its admission. Do not create jsonl_archive_common.sh or a lock here. Whichever
registration change lands second rebases and merges its asset/test entries.
No finite default, city deployment, SEAL=none authorization or live application
is implied; operator-gated ga-08ix0nqq remains outside this scope.

Publish this finalized plan on its own docs branch,
verify exact remote SHA and tracked/present clean file, append the finalized
Build/acceptance to this same open bead, relabel needs-tests, explicitly
sling/nudge validator, release PM's claim and verify target-query visibility.
Send verified coordination receipts. Leave implementation and #8931 open.

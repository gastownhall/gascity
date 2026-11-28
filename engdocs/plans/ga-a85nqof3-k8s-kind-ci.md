# Optional Kubernetes kind smoke lane

Root: `ga-a85nqof3`, operator-approved P1 feature. Refs
[RFC #9522](https://github.com/gastownhall/gascity/issues/9522); this scope
does not close the RFC. Intake main:
`0d4388bcb772fbe05abd3c1fefde48ca2ce17569`.

Current CI exercises Kubernetes unit tests and an emulated pod API, but no
real kind cluster smoke path was found. The production-provider ledger still
names the live-constructor coverage gap; merged PR #6274 documented that gap.
The new lane adds real-cluster evidence and a workaround progress measure,
while remaining independent of required merge checks.

## Work packages and activation

| Scope | Routing | Result |
|---|---|---|
| ga-2uj3sh46: harness port, optional workflow and policy/report tests | P1 needs-tests, validator then builder on that SAME bead | One focused gascity code PR and reproducible real-cluster smoke. |
| ga-cxsrr9yy: investigator ownership, inventory reconciliation and failed-run intake | P1 needs-investigation to gascity/investigator | Proven enrollment for this optional workflow and a red-triage procedure. |
| ga-d1jggu84: actual activation record | Open/unassigned/unrouted parent-record | Stays open until code is landed, triggers execute and investigator intake is proven. |

Both working scopes may prepare independently. Investigator enrollment's
final proof waits for the actual published workflow; code closure or an owner
name alone does not activate a lane. The standing record follows true
implementation/enrollment descendants if the investigator needs a narrow
pack-author follow-up. It is never slung or held by PM to monitor progress.
All records keep discovered-from links to this operator-origin root.
The owner scope has a related-only link to the code scope; the activation
record has related-only links to both. There are no blocking edges between
preparation scopes and no rollup-ship placeholder. The record's explicit
live-evidence criteria preserve the activation milestone across normal
build/investigation handoffs, including cross-store implementation work.

## Code scope: Acceptance and Build

1. Port an owned copy of the investigator's
   `.gc/artifacts/gascity/ga-61pa5gih/k8s-kind-harness.sh` into the repository;
   preserve the original artifact and its provenance. Provide one documented
   local/CI entry point. Preserve local kind-on-podman support and report the
   engine selected in CI; use a real cluster and the actual runtime path,
   never substitute the containerhost emulator for this lane.
2. Baseline PR/nightly execution uses the existing deterministic probe:
   the controller launches a pod, a real bead is slung, the in-pod probe
   claims it through gc hook and closes it in the same ledger, and the host
   independently verifies that specific bead is closed. No model/OAuth
   credentials or paid inference are needed. Explicitly report probe mode
   and its coverage limits; it is not evidence of Claude login, trust,
   inference or complete runtime conformance. Keep optional credentialed
   local mode distinct and never publish its credential files or values.
3. Use a separate advisory workflow, following the existing advisory-probes
   pattern. Relevant PR/code changes trigger it, daily schedule runs the
   default branch regardless of path-filter output, and workflow_dispatch
   permits a targeted replay. The documented/tested path table covers k8s
   runtime/provider/contrib changes plus the harness, workflow and build/pin
   inputs. An unrelated change skips the expensive PR smoke.
4. Keep it outside CI / required, its dependency graph, branch-protection
   required contexts, merge-queue gates and release aggregates. A failure
   remains a visible red job/workflow for triage; do not make it look green
   with a blanket continue-on-error. Preserve required-CI behavior.
5. Set an explicit workflow/job cap no greater than 60 minutes, with bounded
   install, image-build, cluster readiness, smoke, diagnostics and cleanup
   stages. Reserve time for cleanup/artifacts. Cancel superseded PR attempts
   using a lane-specific concurrency key; avoid unbounded retry or a growing
   cluster matrix. Record cold-run wall times and prove the cap is viable.
6. Use existing runner-policy and pinned tools/images/actions/dependency
   installers. Keep the default lane usable for ordinary/fork PRs without
   privileged repository secrets or executing untrusted code in a privileged
   workflow context. Follow repository action/permissions/build policy;
   authoritative tests remain Bazel, not a go-test substitute.
7. Every run has isolated scratch HOME/GC_HOME, kubeconfig, city, names,
   ports and owned resources. Port away the source's PID files and persisted
   PID records: discover processes from the system and use scoped gc stop.
   Do not reuse or modify a pre-existing user cluster/city/namespace, kill a
   global engine/server, prune unrelated images or remove another run's data.
   No PID/status file is the source of truth for a running process.
8. Emit durable, sanitized diagnostics before teardown, on success/failure
   and cancellation where the runner permits: tested SHA/run/attempt,
   versions/engine, stage timings, controller/pod logs and events, the smoke
   bead result, cleanup outcome and workaround report. Set artifact retention.
   Cleanup failure stays visible, and failure before report generation has
   an explicit incomplete-report outcome rather than a false zero count.
9. Produce a machine-readable workaround inventory and a readable summary.
   Derive IDs and active counts; never hardcode 15 or count comments as proof
   of necessity. Each entry names the owning defect, mode applicability and
   removal/verification condition. Show applied, verified-needed,
   unverified/not-exercised and removed-with-proof states separately.
   A workaround count decreases only when its removal is exercised on the
   relevant path and the run still passes. Known workarounds remain until
   verified fixes land; do not require every baseline repair to land first.
10. Add meaningful test-first policy/fixture coverage: event/path matrix,
    daily schedule despite empty PR diff, optional-check isolation, bounds,
    failure/artifact/cleanup behavior, unique ownership and pre-existing
    resource refusal, probe claim/close evidence, inventory parsing and
    mode-aware counts including missing/duplicate/malformed IDs. Record named
    RED and GREEN, plus an actual local real-cluster run and CI run URL/SHA
    after publication. A marker grep or YAML file-exists check is insufficient.

## Investigator ownership scope

The investigator built the original harness and is the explicit lane owner.
The source currently contains 11 distinct IDs when comma-qualified markers
are parsed; the request reports 15 workarounds. Reconcile FINDINGS.md,
journal.md, manual steps, current code and mode applicability. Supply the
code scope with the verified inventory and acceptance cases; do not invent
missing IDs or reduce a count by dropping an unexercised path.

The current main-ci-watcher cannot enroll this lane unchanged: it filters
required push checks and excludes schedule/dispatch suites. Inspect existing
PR/nightly routing and arrange an explicit intake for this one optional
workflow across required events, including failures and timeouts before
artifacts exist. Preserve the watcher scope for unrelated workflows. Reuse
an existing supported signal path; a narrowly scoped city-pack change belongs
to the existing pack-author process, with correct store/origin tracking.
Do not add a new SDK notification system or silently promote the lane to
required to make the old watcher see it.

Acceptance:

- A stable workflow identity/report contract is agreed with the code scope;
  lookup/API failure is an unknown intake state, not an all-green result.
- A failed run is delivered to gascity/investigator with run URL/id/attempt,
  SHA/event, failed stage and available evidence. Replays/retries deduplicate
  correctly and preserve incident history; superseded/manual cancellations
  receive an explicit disposition rather than an alert storm.
- Exercise a failed-run delivery through the actual enrollment boundary.
  Label fixture-only evidence honestly; do not claim live enrollment from a
  unit fixture or a label on a bead. Enrollment is not complete until the
  published lane and the run-to-investigator route are verified. If the
  investigator exits through an evidenced fix-spec/pack-owner handoff, name
  the successor in the activation record and release the investigation claim;
  that handoff does not satisfy the enrollment milestone.
- Each red receives a diagnosis and a linked bug, existing incident or
  concrete evidence-backed follow-up. Coverage includes PR, scheduled and
  dispatch runs. This ownership does not authorize reviewing, editing or
  commenting on a contributor's PR or merging/retriggering pinned deploy
  branches. Follow the investigator's existing authority and handoff rules.
- Document reproduction, logs, workaround removal, red classification,
  deduplication and escalation. If a fleet/pack implementation is needed,
  identify and route it through the existing owner, preserving origin and a
  same-store tracker when a cross-store prerequisite is required. The
  activation record follows that real work, not an investigation's closure.

## Verification and completion

Use scripts/AGENTS.md and TESTING.md for scripts/workflow tests. Register new
files/data/imports with make bazel-sync; run owning Bazel targets with named
RED/GREEN, the matching integration tier for harness behavior, make check,
and active pre-commit hooks. Live smoke evidence is additional to Bazel
policy/fixture checks, not a replacement for them. Keep existing Windows,
API/dashboard and other required coverage unchanged. Do not change the
provider-ledger waiver to proved solely because a smoke lane exists.

Complexity shows zero growth against the pinned integration base. Never edit
engdocs/complexity-baseline.json. A green base requires a green canonical
merge check; otherwise compare base/merge output with no worse row and
require complexity-diff to show no new/regressed row or deleted function
that still exists.

The activation record requires freshly fetched main containing the reviewed
code, an actual relevant-change run and daily trigger registration, real
claim/close and count artifacts, non-required status verified from the live
required-check graph, viable bounded runtime, and proven investigator
failure intake. Record SHAs, run URLs/times and enrollment evidence. Closing
this PM root completes planning only; the record stays open until activation.

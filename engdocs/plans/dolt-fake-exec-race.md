# Prevent ETXTBSY in executable test fixtures

Work bead: `ga-4xd4ctpb`. Goal class: bug. Priority remains P2.
Planning base: `7d8f39810b575b316f67bd7b10701f5f049f1c00`.
Source: mayor `gcg-38919169` and the investigator's 2026-12-21 scope
correction on the same bead.

Parallel tests can fork while another test has a generated executable open
for writing. A child inheriting that descriptor can make a later exec fail
with `Text file busy`. Recorded sightings affected the sync fixture on
PR #9806 and a different pull fixture on PR #10162. The package reruns for
core-pack changes, so this harness flake repeatedly interrupts unrelated work.

## One correction scope

Hand this same bead to the builder as `ready-to-build`. Existing failing
tests and the source-grounded investigation supply the regression context;
no separate implementation copy or new product feature is needed.

Audit every generated executable writer in `examples/bd/dolt`, including
the sync, fast-forward classification, pull, health and fake bd/gc/mktemp
families, plus integration-tagged fixtures. Preserve safe immutable fixtures
and explain exemptions. The final file/function/site inventory must account
for all paths that write files later executed by the tests.

The investigator's direction is to coordinate the complete open/write/close
interval with Go's fork lock. PM checked the pinned Go 1.27.5 source: fork
acquires its write side, and releases it before reading the child's exec
status. The required property is exclusion of forks while a fixture's write
descriptor is open. The builder verifies the supported platform path and
owns the concrete helper arrangement. A mismatch returns this same bead to
the architect with evidence.

Renaming the same written inode does not by itself remove an inherited
writer. The history contains an immutable pull-fixture patch, `8deb4225854`,
and a separate scripts-flake precedent, `ga-zdhadv`; inspect those as evidence
rather than assuming either already fixes this package. PR #10145 is open
and adds sync callers: fixing their shared helpers should cover them without
stacking on that PR.

## Acceptance and evidence

1. Every executable fixture writer has a documented safe publication path.
   For the proposed fork-lock protocol, protection covers open through
   close, releases on errors, and ends before any command or fork-capable
   operation. Retain test isolation and surface write errors.
2. Preserve assertions, names, tags, fake outputs, logs and parallelism.
   Keep production scripts and behavior unchanged. Do not hide the race
   through skipped tests, serial execution, sleeps or command retries.
3. Retain both recorded CI RED cases. A pre-fix passing stress run does not
   disprove the race, and no fresh reproduction is claimed unless observed.
   Include the inventory and pinned-toolchain mechanism proof alongside
   execution evidence.
4. Run the two observed cases under Bazel race instrumentation for 50
   repetitions, with verbose named PASS evidence. Run the full
   `//examples/bd/dolt:dolt_test` with race instrumentation,
   `-test.count=3` and `-test.parallel=8`; require no ETXTBSY. Use the public
   rules_go setting `--@rules_go//go/config:race=true`, not a runtime `-race`
   argument. Run the matching integration configuration for affected tagged
   owners and report actual execution and any infrastructure limits.
5. Complete normal repository checks and hooks. Add no persistent test
   resource load or whole-journey target, and regenerate BUILD files when
   imports or files change. Production complexity has zero growth against
   the pinned base; leave `engdocs/complexity-baseline.json` unchanged.

The complete Acceptance and Build contract is in bead notes. Concrete code
and verification belong to the builder and normal reviewer/deployer chain;
PM authors only this package of work.

## Handoff

Keep the existing `test-flake` label, add `ready-to-build`, route with the
normal builder sling and release the PM claim. Read back the route and the
builder's own readiness. If machinery admission is deferred, preserve the
deferral and let normal redispatch handle it; no priority or budget override.
The bug remains open until its actual correction is completed.

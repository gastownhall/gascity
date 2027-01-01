# Gas City Testing Policy

This file is the canonical, normative source for how Gas City tests are
designed, placed, reviewed, and timed. If an older plan, audit, or contributor
document conflicts with this policy, this file wins. Existing exceptions are
debt, not precedent. In this document, an **owner** is a tracking bead with a
current assignee. An approved waiver must also name its reason, replacement
proof, and expiry.

The
[testing efficiency operating corpus](engdocs/contributors/testing-efficiency-workflow-corpus.md)
is the non-normative workflow, evidence catalog, and team handoff for applying
this policy.

### Policy versus enforcement today

The rules below are normative even where automation is still being built. Do
not describe a target as an existing gate.

| Policy area | Mechanical status today |
|---|---|
| Sleep/process/listener/tmux/env/CWD growth | Checked by the source-resource ledger below |
| Runtime constructor and `runtime.Fake` conformance binding | Checked by the runtime provider ledger below; several explicit waivers remain |
| Other provider conformance | Shared suites exist, but exact production-constructor coverage is still a manual audit with known gaps |
| Sub-five-minute PR feedback and timing ratchets | Target; current Go timing artifacts measure test execution, not workflow queue/bootstrap/graph time (`ga-80po0c.4`) |
| Large/E2E ownership and cadence | Target; the executable manifest is owned by `ga-80po0c.6` |
| First-attempt flake and quarantine policy | Target; required Playwright retry and legacy unledgered skips remain noncompliant debt under `ga-80po0c` |

## Building and testing: Bazel is the gate

Bazel is how Gas City is built and tested. CI gates on `bazel test`
(`.github/workflows/bazel.yml`): its lanes run every Go test, nogo (go
vet's analyzers plus the linters `.golangci.yml` enables), formatting,
generated-artifact drift and the repo-policy guards as Bazel targets on
rbe-west. The policy in the rest of this file applies to tests however they
are run; Bazel is the runner that enforces it.

| Tier | CI lane | Command | `make` alias |
|---|---|---|---|
| Unit, nogo, format, generated artifacts, policy | `unit` | `bazel test //...` | `make test` (`make check` adds the shell guards) |
| Acceptance Tier A | `acceptance` (sharded) | `bazel test --config=acceptance //test/acceptance:acceptance_test` | `make test-acceptance` |
| Integration-tagged packages outside `test/integration` | `integration-packages` (gating) | `bazel test --config=integration //test:integration_packages` | part of `make test-integration` |
| `test/integration` | `integration` (evidence-only) | `bazel test --config=integration //test/integration:integration_test` | part of `make test-integration` |
| Split-strict projection gate: violation-key ratchet (fixture rows bound to the tests that reach them) and known-failures check (every entry with a reason, a regenerated one `UNTRIAGED:` until someone classifies it; flakes only in `split_strict_known_flaky.list` with an owner bead, never retried; a failed TestMain guard fails it too), reported apart; nightly downward ratchet fails on unreached rows and now-passing known failures (`GC_TEST_SPLIT_STRICT=1`; `internal/beads/splittest/projection.go`, `gate.go`) | `split-strict` (gating; mode remote: nightly, dispatch, PRs and merge-queue entries touching the store layer or routing code: cmd/gc, api, session, sling, molecule, orders, dispatch, readywork, executionevent, mail, nudgequeue, sourceworkflow; every file a baseline row names) | `bazel test //cmd/gc:gc_split_strict_test //internal/api:api_split_strict_test`; regenerate inputs from two or more full runs with `scripts/split-strict-baseline` (refuses inconsistent tests); check with `scripts/split-strict-baseline --check` | none |
| Docs sync | `unit` | `bazel test //test/docsync:docsync_test` | `make check-docs` |
| Coverage (push to main) | `coverage` | `bazel coverage //... --combined_report=lcov` | none |

Split-strict ratchet limit: a key names the offending function and its
nearest caller in the package under test, and its caps count that function's
and that caller's distinct lines. A NEW production path one level further up
(another function calling the same baselined caller at an already-counted
line) is absorbed by a `*`-scoped row: it changes neither the key nor a cap.
The misroute, known-violation and relic rows that are `*`-scoped go as S3c
and S4 fix the paths; fixture rows are bound to their tests and do not have
this gap.

Split-strict graph-apply limit: a graph plan is judged whole (a plan of the
other side's class is flagged), but its references to rows that already exist
(a node's `ParentID`, an edge's `FromID`/`ToID`) are not checked against the
other side yet (`GraphApplyHandle` in `projection.go`), so a plan that wires a
row to the wrong side's row passes the gate.

Split-strict lane gating: the lane is a leg of the matrix the required
`bazel test (side-by-side)` check needs, so a red split-strict (a NEW ratchet
key, a NEW FAILING test, a hung shard) fails that check, and on a pull request
or merge group that runs it the required check reports when it ends (about 5
minutes on a warm farm; 19 were seen cold). It starts only in mode remote, for
same-repo pull requests touching the storage paths, merge-queue entries whose
change touches them (`merge_group.base_sha` diffed against the entry's head
with the same path list; a stopgap for fork PRs merging storage changes
without the lane ever running — it starts only in mode remote and never on a
merge group otherwise, and fork PRs run in mode fork-ro/fork-rw, not remote —
until T7j gates the lane by role in the queue instead), the nightly and
dispatches (RC Gate included); fork, Dependabot and cache-mode PRs, and pushes
do not run it. A regression landed that way turns the next run that reaches
the lane red on files it never touched: check the open `split-strict-nightly`
issue (a red nightly run opens or comments on it; bazel.yml's
split-strict-alert job) before debugging your own change. Fix a red lane with
`scripts/split-strict-baseline`: a new failure is classified as a product bug
(fix the code), a fixture that does not model split stores (fix the fixture),
or a gate artifact (list it with the reason). The downward ratchet
(now-passing or unreached entries) gates the nightly only.

Narrow while iterating: `bazel test //internal/config:config_test`, or
`bazel test //internal/beads/...` for a subtree;
`--test_filter=TestName` selects tests inside a target. The CI lanes add
`--config=ci` (result policy and scheduling only, no action-key change:
tests start beside nogo rather than after it) and the per-run
transport config. Passing `--config=acceptance` or `--config=integration`
matters: they set the `gotags` define, the timeout and, for integration,
`GC_FAST_UNIT=0`, exactly as the lanes do (`.bazelrc`).

**Where actions run** (details in "Bazel cache tiers" below):

- **Contributors:** `--config=fork-cache` reads rbe-west's anonymous,
  read-only cache, so anything CI already ran is a hit; misses build and run
  on your machine, nothing is uploaded, no credential is needed.
- **Maintainers:** `--config=remote-exec` with an rbe-west mTLS client
  certificate executes on rbe-west's `oss` pool.
- **Agent hosts:** the operator's `~/.bazelrc` names the executor and
  certificate, so plain `bazel test` executes remotely. Agents there run
  `bazel test` only, never `go test`.

Put `build --config=fork-cache` or `build --config=remote-exec` in the
gitignored `.bazelrc.local` to make it your default, or pass it per command
(`make test BAZEL_FLAGS=--config=fork-cache`). After changing imports or
adding packages or files, run `make bazel-sync` and commit the regenerated
BUILD files (the `BUILD files in sync` gate checks this). See
`engdocs/bazel-quickstart.md` for setup and `engdocs/bazel-ci-budget.md` for
the CI optimization loop.

**Plain `go test` is not the gate, and agents do not run it.** Iterate on
one package with `bazel test //internal/config:config_test`, narrowed to the
tests you changed with `--test_filter='^<TestName>$'`: only changed inputs
re-run, and an unchanged target returns its cached result. A filter that
matches no test still passes, so when the run is your evidence, add
`--test_env=GO_TEST_WRAP_TESTV=1 --test_output=all` and check that the log
shows `--- PASS` for the named tests. Keep the same flags when you re-run:
`--test_output` and `--test_summary` are display only, while every change to
`--test_arg`, `--test_env` or `--test_filter` is a new cache key.
AGENTS.md "Build and test" maps the other `go test` flags onto Bazel's.
`go test ./internal/config -run '^<TestName>$'` remains a convenience for a
human working offline. It runs none of the nogo, format,
generated-artifact or policy targets, uses your host's environment instead
of the pinned one, and a pass there is not evidence for CI. The Go-native
make targets (`make test-go`, `make check-go`, `make test-acceptance-go`,
`make test-integration-go`, `make check-docs-go`, and the sharded runners
under "Cross-category runners" below) exist for offline work and for hosts
Bazel does not serve, such as the macOS jobs. Workflow jobs that still run a
Go-native suite call these `-go` names explicitly, so each workflow says
which engine it uses.

`make check-affected` is the pre-flight sized to a branch. It diffs the
working tree against the merge base with `AFFECTED_BASE` (default
`origin/HEAD`), untracked files included, and runs:

- `make check-go`'s shell guards, with formatting limited to the changed Go files;
- nogo over the changed packages and every package that imports them (`make lint-targets`);
- `go test` over the changed packages, test targets that list a changed file, importers while
  there are at most `AFFECTED_MAX_RDEP_TESTS` (5), and test targets that read a changed file
  through a filegroup, such as the repository-wide scanners, while there are at most
  `AFFECTED_MAX_READER_TESTS` (5) (`make test-go-pkgs`); a selected test target that `go test`
  cannot run goes to `make test-bazel-targets`.

A diff that touches the Go module, Bazel's module or workspace configuration,
a `.bzl` file, `tools/`, `third_party/`, the Makefile, the linter
configuration, the root BUILD file, or a BUILD file outside a Go package runs
the full `make check-go` instead. The same holds for a Go file outside every
package and for any selection step that fails. A changed package without a
BUILD file fails the run until `make bazel-sync` writes one.
`make check-affected AFFECTED_ACTION=plan` prints the selection without
running it. The selector is `scripts/affected-preflight`.
`GO_TEST_BUDGET` (default `15m`) bounds the `go test` step, and a clone
without an `origin/HEAD` symref should pass `AFFECTED_BASE=origin/main`.

`//go:build integration` tests outside `test/integration` run in the
`integration-packages` lane, the Bazel form of `go test -tags integration`
with `GC_FAST_UNIT=0`:

```bash
bazel test --config=integration //test:integration_packages
bazel test --config=integration //internal/runtime/tmux:tmux_test
```

`//test/integration` itself gates only through the `integration-smoke`
lane (`bazel test --config=integration //test/integration:integration_smoke_test`,
a `go_variant_test` over `integration_test` whose `args` carries the filter):
the bdstore and REST smoke tests `scripts/test-integration-shard` names. The
full suite runs evidence-only on pushes until its flaky tests are fixed.

`make bazel-sync` lists every package with an integration-tagged file (or a
`GC_FAST_UNIT=0` process gate) in that suite. Tools those tests run by name
come from pinned data deps, not the host: a go_test passes their
`$(rootpath)`s in `GC_TEST_TOOL_PATHS` (prepended to `PATH` by
`internal/testenv`), and Bazel-built helper binaries by `$(rootpath)` in an
env var the test reads with `bazeltest.DataPath` instead of `go build`.

### Darwin compile and lint check

A Go file that build constraints keep out of a Linux build (`_darwin.go`,
`//go:build !linux`) is neither compiled nor linted by the unit lane, so a
change can be green there and break the macOS tier. One test target closes
that gap on Linux:

```bash
bazel test --config=ci //tools/darwincheck:darwin_check_test
```

It runs in the unit lane with the rest of `bazel test //...`. The test body is
`exit 0`; the check happens while Bazel builds its inputs. Every first-party
`go_library`, `go_binary` and `go_test` is built for `darwin_arm64` in rules_go's
pure mode (no cgo, as the release build) and never linked, and the nogo
validation of each compile (the type check plus every analyzer `tools/nogo`
bundles) runs on the darwin file set. `go_darwin_check_test`
(`tools/bazel/rules/go_darwin_check.bzl`) applies that configuration to its
deps only, so the Linux build of the same targets is untouched and shares its
cache with everything else.

**Reading a red result.** A failure shows up as
`//tools/darwincheck:darwin_check_test FAILED TO BUILD`, never as a test
failure, and the build log above it names the file and line, for example
`internal/hostboot/hostboot_darwin.go:21:24: unnecessary conversion (unconvert)`
(an analyzer finding, from a `Validating nogo output for //pkg:pkg` error) or
`internal/runtime/acp/proctable.go:117:58: not enough arguments in call to
proctable.ProcessEnvValue` (a type error in a darwin-only file's caller). Fix
the file, or its caller, as for any Linux nogo finding; `//nolint:<linter>`
works the same way. To rebuild only the failing package for darwin:
`bazel build --platforms=@rules_go//go/toolchain:darwin_arm64
--@rules_go//go/config:pure //internal/hostboot:hostboot` (no `--config=ci`:
that config is defined for `test` only; the build still prints the nogo finding).

**The target list is generated.** `tools/darwincheck/BUILD.bazel` is written by
`tools/bazel/darwin_check.py` (run by `make bazel-sync`, which the "BUILD files
in sync" CI job checks, so a new Go package joins the check without a hand
edit; `python3 tools/bazel/darwin_check.py --check` reports drift without
writing). Its deps are every `go_library`, `go_binary` and `go_test` that is
visible to `//tools/darwincheck`; `REPO.bazel` makes every target without
explicit visibility visible to that package. A target that sets its own
restricted visibility is left out, and the generated file lists it in a
comment, only when something listed already builds it (a binary's `*_lib`
library, a nogo analyzer's test-only internals) or it is one of the
`//cmd/gc` test variants `//cmd/gc:gc` covers. Any other restricted target
makes the generator exit 1 naming it: add `//tools/darwincheck:__pkg__` to its
visibility. Never list a `go_test_run`, `go_variant_test` or a sim-corpus
target by hand; the rule fails at analysis when a dep contributes no nogo
validation, so a target of another kind cannot sit in the list unchecked.

**What it covers, and what it does not.** It catches compile errors (types,
undefined names, wrong arity) and every nogo finding in the darwin file set of
a package: the class of failure behind ga-47doqg. It does not run anything
darwin, so runtime behavior stays with the Mac tier (`mac-regression.yml`,
`mac-quality`, on `needs-mac` PRs). It does not cover code behind cgo on darwin
(pure mode compiles the no-cgo variant), a failure that only appears when
linking, or `darwin_amd64`: a file named `*_darwin_amd64.go` or behind a
`//go:build` pairing darwin with `amd64` is never compiled by it. The
`dashboardspa` package embeds its committed `dist/` copy on darwin
(`dist_in_sync_test` keeps it identical to the Bazel-built bundle) because the
Vite build does not run under a darwin target platform.

**In `make lint`, not in `make lint-changed`.** `make lint` requests the darwin
validations: with `time.Unix(tv.Sec,` changed to `time.Unix(int64(tv.Sec),` at
`internal/hostboot/hostboot_darwin.go:21` it exits 2 with `unnecessary
conversion (unconvert)`, and `bazel build --output_groups=nogo_fix
//tools/darwincheck:darwin_check_test` fails the same way in seconds.
`make lint-changed` does not: it builds `//<dir>:all` for the directory of each
changed Go file, and no Go file lives in `tools/darwincheck/`, so a change that
touches only a darwin file is not seen by it. For such a change run `make lint`,
`bazel test //tools/darwincheck:darwin_check_test`, or the unit lane (`make
test`, the pre-push hook). The darwin check is the Linux-hosted substitute for
the macOS job's golangci-lint and `go vet`, not a replacement for them, so `.golangci.yml` and `tools/nogo/config.json` still
have to be kept in step with each other as before. When you reproduce a
golangci-lint result for a darwin file by hand
(`GOOS=darwin GOARCH=arm64 golangci-lint run ./...`), give it a fresh cache,
`GOLANGCI_LINT_CACHE=$(mktemp -d)`: it replays stale cached results and a
cold run over the whole tree takes tens of minutes, which is why this check
runs nogo in Bazel instead.

**Beads and cgo.** `github.com/steveyegge/beads`' root library depends on its
`embeddeddolt` package, whose cgo dependencies cannot cross-compile without a
darwin C toolchain. `third_party/patches/beads_pure.patch` (listed in
`MODULE.bazel`'s beads `go_deps.module_override`) makes that one dep a `select`
on rules_go's `pure` flag, dropped in pure mode and kept everywhere else, so
Linux builds are unchanged. A beads bump that moves the patched lines makes the
patch fail to apply, which fails the whole Bazel build of the bump PR at
repository fetch; that is intended (Bazel tolerates a moved hunk and a changed outer context line,
but not a removed `-` line that no longer exists, which is what a bump that
touches the `embeddeddolt` dep does), and the fix is to regenerate the patch:

```bash
# 1. Find the unpatched root BUILD.bazel gazelle generates for the new beads
#    (it is under the repository's external directory after a fetch):
d=$(bazel info output_base)/external/gazelle++go_deps+com_github_steveyegge_beads
mkdir -p /tmp/beads-pure/a /tmp/beads-pure/b
# 2. a/ is that file with the beads_pure.patch hunks reverted (or the file as
#    fetched when the patch fails to apply), b/ the same file with:
#    - a `config_setting(name = "pure_go", flag_values =
#      {"@io_bazel_rules_go//go/config:pure": "true"})` above `go_library(name = "beads")`;
#    - "//internal/storage/embeddeddolt" removed from that library's deps and
#      added back as `+ select({":pure_go": [], "//conditions:default":
#      ["//internal/storage/embeddeddolt"]})`.
cp "$d/BUILD.bazel" /tmp/beads-pure/a/BUILD.bazel   # then edit b/BUILD.bazel
(cd /tmp/beads-pure && diff -u a/BUILD.bazel b/BUILD.bazel) \
  | sed -e '1s/\t.*//' -e '2s/\t.*//' > third_party/patches/beads_pure.patch
```

Inside beads' own repository the flag is `@io_bazel_rules_go//go/config:pure`;
from this module it is `@rules_go//go/config:pure`. A `config_setting` on a
flag needs `flag_values`, and `REPO.bazel`'s `default_visibility` reaches only
targets that set no `visibility` of their own.

### Nightly fresh test run

`bazel-nightly.yml` passes `fresh-test-results: true` to every `bazel.yml`
lane it runs, which appends `--config=fresh` (`.bazelrc`:
`--nocache_test_results`) to each lane's `bazel test`. This exists because
the worker-env measurement (`worker/worker-env` in `gastownhall/rbe-worker`)
keys `git` and `yq` at major version only: a minor
upgrade of either tool on the rbe-west workers moves no action key, so a PR
or push run reuses its cached `PASS` forever and a regression that upgrade
introduced never shows up (the 2026-10-07 worker-env outage review). The
nightly run re-executes every test once a day instead, exercising the real
worker toolchain, exactly as beads' nightly does
(`gastownhall/beads` `.bazelrc`'s `test:fresh`). It still writes the shared
remote cache: `--nocache_test_results` only skips reading a cached result,
and rbe-west's workers upload their own results regardless of this flag.
The v2 simulator corpus ranges are build actions, not test actions
(`go_test_run`, `cmd/gc/BUILD.bazel`), so `--nocache_test_results` does not
reach them; `--config=fresh` also passes
`--modify_execution_info=GoTestRun=+no-cache`, which re-executes them.
Run the same thing locally with:

```bash
bazel test //... --config=fresh
```

### Real-timer lanes

Two lanes run timer-bound tests at their real timers, beside the lanes that
run the same tests on every pull request:

| Lane | Runs | What PR runs do instead |
|---|---|---|
| `acceptance-realtime` | `//test/acceptance:acceptance_realtime_tests` (`REALTIME_TESTS`) | shorten the quiescence window and the proxy idle timeout (next section) |
| `integration-packages-realtime` | `//test/conversationlane:conversationlane_realtime_tests` (`REALTIME_TWINS`) | run the same X2 host (both store arms) and X8 targets, at the same 2-minute controller lane lease for now |

`bazel.yml` starts both on the nightly schedule (`bazel-nightly.yml`), on
every dispatch, RC Gate's included, and on fresh runs, in every execution
mode. They never start on a pull request, merge group or push, and they are
never path-gated. They gate like any other lane, so a red one fails the
nightly, a dispatch and RC Gate. On the nightly, the `realtime-alert` job
opens, or comments on, the open `realtime-nightly` issue. The issue names the
red lanes and links the commits since the last green nightly. Check that
issue before you debug a red dispatch.

The conversation-lane twins run their targets' exact flags (`SOLO_ARGS` in
`test/conversationlane/BUILD.bazel`) with no extra env. The suite's name must
not end in `_integration_solo_tests`: `tools/bazel/integration_suite.py` adds
every suite with that suffix to `//test:integration_packages`, and the twins
would then run on every pull request.
`scripts/conversationlane_targets_test.go` keeps the suite name off that
suffix. To run a lane on a branch, or by hand:

```bash
gh workflow run bazel.yml --ref <branch>
bazel test --config=ci --config=acceptance //test/acceptance:acceptance_realtime_tests
bazel test --config=ci --config=integration-packages //test/conversationlane:conversationlane_realtime_tests
```

### Test-only timer hooks

A few acceptance rows assert what a running city does *not* do over a window
long enough for the controller's periodic backstops to come round several
times. To keep them out of the lane's critical path they run shortened on PRs
and pushes, through these variables. `GC_TEST_BACKSTOP_SPEEDUP` is read by
non-test code, so it is in the GC_* env-read inventory
(`internal/testenv/testdata/gc_env_read_baseline.golden`);
`GC_ACCEPTANCE_PROXIED_IDLE_TIMEOUT` is read only by a test file, which that
inventory does not scan.

| Variable | Read by | Effect |
|---|---|---|
| `GC_TEST_BACKSTOP_SPEEDUP` | gc (`internal/clock.Backstop`) and the quiescence rows | A whole number N, clamped to 30, divides every controller duration that goes through `internal/clock.Backstop`, directly or by deriving from the city's patrol interval (which `DaemonConfig.PatrolIntervalDuration` returns divided). The `BackstopSpeedupEnv` doc in `internal/clock/backstop.go` is the inventory of what is divided and what keeps its real period. The rows divide their 3-minute window by the same N. A cadence that keeps its real period comes round fewer times in the shortened window; the nightly real-timer rows cover it. |
| `GC_ACCEPTANCE_PROXIED_IDLE_TIMEOUT` | the idle-timeout row only | The proxy idle timeout the row configures: 20 s when unset; a value that is not a duration of at least 5 s fails the row. |

`GC_TEST_BACKSTOP_SPEEDUP` cannot be turned on in a binary users run: gc
honors it only when linked with
`-X github.com/gastownhall/gascity/internal/clock.testHooks=enabled`, which
only the testonly `//cmd/gc:gc_testhooks` target does
(`scripts/cmd_gc_testhooks_test.go` keeps the stamp out of every other link,
`.goreleaser.yml` and the Makefile). Any gc run with the variable set prints a
`gc: WARNING: GC_TEST_BACKSTOP_SPEEDUP=...` line on stderr at startup saying
whether the hook is active or ignored, and the quiescence rows fail unless gc
reports it active. They also fail unless the `gc` on their PATH, the one exec
orders and pack scripts run, is the binary under test, and whenever an order
they run fails. `test/acceptance/BUILD.bazel` sets both variables
(`SOLO_ENV`); its `REALTIME_TESTS` run the same rows with neither, in the
`acceptance-realtime` lane (Real-timer lanes, above).

### Lane failpoints

`GC_LANE_FAILPOINT=<host>:<stage>[:<n>]` makes a gc process kill itself with
SIGKILL at one crash point of one of its conversation lanes, so the X2 kill
matrix can show what a crash there leaves behind and that the next lane host
recovers it. Only `//test/conversationlane` uses it.

- `host` is `ctl`, the controller's lane host, or `cli`, the inline pass of
  `gc session nudge`. A gc that hosts no such lane never fires.
- `stage` is `propose` (`cli` only: the op is durable and nothing is taken),
  `take` (the Take's guarded batch landed and the effect has not started),
  `effect` (the effect returned and its Done is not written) or `done` (a
  pass's Done landed accepted).
- `n` fires on the n-th hit of that host and stage in the process; it
  defaults to 1.

Like `GC_TEST_BACKSTOP_SPEEDUP`, it is honored only by the
`//cmd/gc:gc_testhooks` link. Any other gc ignores it and prints one
`gc: WARNING: GC_LANE_FAILPOINT=...: ignored: ...` line. An armed failpoint
prints one `gc: WARNING: GC_LANE_FAILPOINT=...: TEST HOOK ACTIVE: ...` line
when the lane first consults it, and the evidence tests check for that line,
so a gc that ignored the variable fails them instead of passing vacuously. A
malformed value is ignored with a notice naming why. The variable is in the
GC_* env-read inventory and in `internal/testenv.LeakVectorVars`, so a shell
value never reaches a test's gc child; a test sets it on the child it means
to kill.

### Op recording failpoints

`GC_OPS_FAILPOINT=<surface>:<point>[:<kind>][:<n>]` acts at one crash point of
one recorded legacy execution (`legacyop.CrashPoint`), so the X12 kill matrix
can show what a crash there leaves behind and how a same-key retry, the op
sweeper or a rerun settles it. Only `//test/conversationlane` uses it.

- `surface` is `api`, the controller's or supervisor's API, or `cli`, a CLI
  verb's recorder. A gc that records for the other surface never fires.
- `point` is `k1` (the op row is durable and nothing has run: kill), `k2`
  (`api` only: the 202 is answered and the delivery has not started: the
  request parks, and the test kills the process holding the 202), `k3` (the
  effect ran and nothing about the op is written: kill), `k4` (the close
  landed and nothing is answered: kill) or `k5` (`api` only: every close of
  one op fails, foreground and background, so the client holds its answer
  while the op stays open).
- `kind`, optional, counts only ops of that kind (`message`, `kill`, ...).
- `n`, optional and last, fires on the n-th op of that surface (and kind) to
  reach the point in the process; it defaults to 1. For `k5` it is the n-th
  distinct op to reach a close attempt.

It is gated, announced and scrubbed like `GC_LANE_FAILPOINT`: only the
`//cmd/gc:gc_testhooks` link honors it, an armed value prints one
`gc: WARNING: GC_OPS_FAILPOINT=...: TEST HOOK ACTIVE: ...` line when the
process first builds a recorder, `k2` and `k5` print one more line naming the
op they parked or fault, and the variable is in the GC_* env-read inventory
and in `internal/testenv.LeakVectorVars`.

The X12 tests in `//test/conversationlane` run a gating subset (SQLite, no
15-minute waits) in `conversationlane_x12_test`, one of the six targets the
integration build splits the package into
(`test/conversationlane/BUILD.bazel`); `TestBdDoltArmProvisionsAndRecords`,
which keeps the bd-dolt arm's provisioning and recording in the gating run,
runs in `conversationlane_test`. The full evidence runs in four manual
variants, a matrix part and a load part on two backends each. The matrix
part, the crash arms, runs on SQLite and embedded Dolt: every kill-matrix cell at production
timing, waiting out each op's `finish_by`, and, on embedded Dolt, the
incapable-store arm. The load part runs the six-round fault-free load on
SQLite and on `bd-dolt`, requires every well-formed request to succeed and
the load to finish within its 90-minute budget, and reports its latency per
backend and its op-row growth. `bd-dolt` is a workspace the pinned bd's
`bd init --server` provisioned on a `dolt sql-server` the harness runs
(automatic GC and the stats workers off, so its growth is what the city
wrote), served natively through a `beads-workspace` binding: bd runs only to
provision it. That is the store a city bound directly to a Dolt server gets,
not the default topology, whose sessions are served through BdStore; with
the pinned bd, which lacks `--if-revision`, a BdStore makes no conditional
writes and records no ops (ga-ve3tjw). So `bd-dolt` stands in for the load
arm the maintainers' 2026-10-23 ruling on #8217 asked for, a bd-served Dolt
arm on the topology real cities run, until a maintainer accepts the
substitute or ga-ve3tjw adds that arm. Each part writes
`x12-report-<backend>-<part>.{json,md}` to the test's undeclared outputs.
A part takes from 30 minutes to well over an hour, past the remote
executor's action timeout, so run them locally:

```bash
bazel test --config=ci --config=integration --strategy=TestRunner=local \
  --test_timeout=7200 --test_env=GC_X12_SOURCE="$(git rev-parse HEAD)" \
  //test/conversationlane:x12_evidence_matrix
bazel test --config=ci --config=integration --strategy=TestRunner=local \
  --local_test_jobs=1 \
  --test_timeout=7200 --test_env=GC_X12_SOURCE="$(git rev-parse HEAD)" \
  //test/conversationlane:x12_evidence_load
```

`GC_X12_SOURCE` names the source revision in the report; the test-hooks gc
is not stamped.

The load parts run one at a time (`--local_test_jobs=1`): their latency (R2)
is measured with nothing beside them, and the 90-minute budget leaves about
16 minutes over the slowest bd-dolt load that ran alone (1h13m49s). Beside
the matrix parts a load can run past it, so no suite runs the two together.

X6's fan-in (`TestX6FanIn`, in `conversationlane_test`) asserts its
correctness on every run: every notice delivered once, one injection per
boundary of at most `MaxBatchOps` notices, injections in order. Its steady
phase also always holds the last injection to within 3 s of the rest's max
(relative, so it scales with load) and every notice to a 30 s ceiling, which
catches whole-path stalls (the 130 s lane lease recovery, the 60 s failed-pass
backoff cap, the 60 s held-wake recheck) but not a lost wake, which the
harness's 5 s anti-entropy scan recovers.
The absolute SLO (p99 <= 5 s, max <= 7 s) is wall clock on a shared
executor, which a loaded rbe-west worker broke 12 times in the merge queue
in two weeks (#8240). It is logged on every run and asserted only on opt-in:

| variable | selects | who needs it |
| --- | --- | --- |
| `GC_LANE_X6_PERF` | `1` turns X6 steady's absolute latency SLO from a log line into an assertion. No CI job sets it, so no CI job enforces the SLO: the nightly lanes share the same executors. Set it only in a local run on a host the run owns, with nothing beside it (command below) | `TestX6FanIn/steady` only |
| `GC_LANE_X6_FULL` | `1` runs DES-O1's literal line (5,000 notices in 60 s), a manual measurement a keystroke runtime is expected to miss | `TestX6FanIn/full` only |

Run the opted-in SLO locally, on a host the run owns with nothing beside it
(not a shared executor or a shared development box). Bazel defaults to remote
execution on the maintainers' hosts, so keep the test runner local:

```bash
bazel test --config=ci --config=integration --strategy=TestRunner=local \
  --test_env=GC_LANE_X6_PERF=1 --test_filter='^TestX6FanIn$/^steady$' \
  //test/conversationlane:conversationlane_test
```

Replacement coverage for the SLO, under "Flakes are defects": the busy
re-probe cadence (`TestLaneHostReprobesBusyRuntimeWithoutRows`,
`TestLaneWorkerNextDelay`) and the wake at a boundary's quiescence deadline
(#8308's executor, planner and host tests) are pinned by deterministic unit
tests, and the always-on ceiling and drain bound fail a run where a notice
stalls. #8240 stays the tracking issue.

### Git auto-maintenance in test repos

Git 2.55 starts `git maintenance run --auto` detached, in the background, after
`commit`, `merge`, `am`, `fetch` and `pull`. In a test repo that process is
still writing under the repo when `t.TempDir`'s cleanup removes it, and the
cleanup fails with `directory not empty` (ga-zoe1wr). So at test-binary init
`internal/testenv` sets `GIT_TEMPLATE_DIR` to a template whose config holds
`maintenance.auto = false`, and every repo the binary, or a child it spawns,
creates with `git init` or `git clone` starts with auto-maintenance off. The
variable replaces any ambient one that is not already the template and beats
`init.templateDir`, so a developer's own template cannot bring the daemon back;
only an explicit `--template` does.

The template is `gc-test-gittemplate-<uid>-<digest>` under `$TEST_TMPDIR` when
Bazel sets it, else the temp dir, and holds the config, an empty `hooks/` and an
empty `info/exclude`. Git copies a template's `hooks/` into every repo it makes,
so a planted template would run code in every test repo. Init therefore writes
the template once, by atomic rename, and checks any existing one entry by entry,
byte for byte, and on unix for owner and mode. A template that differs is never
used: the test binary panics at init, naming the directory to remove.

- A test binary that another one re-execs inherits `GIT_TEMPLATE_DIR`, and
  keeps it when it is an absolute path that passes the same checks, so a child
  started with a `TMPDIR` of its own creates nothing there. A test that expects
  such a directory to stay empty relies on this.
- A test that builds a child env from scratch, with an explicit `cmd.Env` list
  or `helpers.NewEnv` for acceptance tests, must carry `GIT_TEMPLATE_DIR` into
  it, or the repos that child creates lose the guard, and a child that is a
  test binary installs a template of its own in its temp dir.
  `internal/git`'s `SanitizedEnv` and `HermeticEnv` keep it.
- Go-native runs (the Makefile's `TEST_ENV` and the shard runners) also
  point `GIT_CONFIG_GLOBAL` at a seed that sets `maintenance.auto = false`
  and `gc.auto = 0` (`scripts/test-gitconfig-path`), which every git process
  that keeps the variable reads, whatever repo it works in. Bazel runs have
  no seed and rely on the template alone.
- A script that rebuilds git's environment, pinning `GIT_CONFIG_GLOBAL` and
  unsetting the other `GIT_*` variables, gets neither guard. It must pass
  `-c maintenance.auto=false -c gc.auto=0` on its own git calls, as
  `.github/actions/rbe-worker/fetch.sh` does through its `git()` wrapper
  (`TestRBEWorkerFetchScriptInvariants`).
- A testscript subcommand (the test binary re-invoked as `gc` or `bd`) is not
  seeded; the testscript owns that env.
- To check that a test path spawns no auto-maintenance (for humans working
  offline), make every check due and trace git: set `GIT_CONFIG_COUNT=1`,
  `GIT_CONFIG_KEY_0=maintenance.geometric-repack.auto` and
  `GIT_CONFIG_VALUE_0=-1` in the environment of a direct `go test`, and point
  `GIT_TRACE` at a file. Each `built-in: git maintenance run` line is one spawn.
  Under remote execution, agent hosts' default, `--test_env` delivers them to
  the worker and the trace is written there, so an empty local trace proves
  nothing.
  Naming these variables in `EXTRA_TEST_ENV` does not reach the test binaries
  of `make test-fast-parallel`: the per-job `env -i` blocks in
  `scripts/test-local-parallel` and `scripts/test-go-test-shard` forward only
  their own allowlists.

### Merge queue

The main ruleset's `merge_queue` rule sends every merge to `main` through
the queue. `bazel.yml`, `ci.yml` and `codeql.yml` run on
`merge_group: [checks_requested]`, so every required check reports on a
queue entry's merge-group commit: `Check` and `CI / required` (`ci.yml`),
the four `Analyze (...)` (`codeql.yml`), `bazel test (side-by-side)` and
`BUILD files in sync` (`bazel.yml`). `scripts/ci_merge_queue_test.go` pins
this:

- **Same-repo trust.** A merge group has no `github.event.pull_request`, so
  the `rbe` job takes the same-repo path (mode `remote`, no mint), whoever
  queued the entry. Every expression in the three workflows that reads the
  event is listed in the test with its `merge_group` value. A new one fails
  the test until someone checks that value.
- **The tested tree is the queue ref.** `fresh-merge` and the `rbe` job's
  `base` step run on `pull_request` only, because the merge-group commit is
  already the merge. The OpenAPI breaking-change gate compares the spec
  against `merge_group.base_sha`, the commit the entry is queued onto (main
  or the entry ahead of it). `ci.yml`'s path filter diffs `base_sha` to
  `head_sha`, which is the entry's own change, as on a PR.
- **Queue runs are never canceled.** `bazel.yml` and `ci.yml` key a merge
  group's concurrency group on its own `gh-readonly-queue/*` ref, which is
  unique per entry and base, with `cancel-in-progress` false. A PR's runs,
  keyed on its number, never share a queue entry's group.
- **Advisory probes run beside, never inside, the required workflows.**
  `advisory-probes.yml` (the contract radar against beads main HEAD, MCP
  mail conformance) runs on `ci.yml`'s events except `merge_group`: none of
  its checks is required, so no queue entry waits on it, and the push to
  `main` runs it on the commit the queue merges. It is not
  part of `ci.yml`, so a red probe never shares a run with `Check` and
  `CI / required`: every `ci.yml` job feeds `CI / required`
  (`scripts/ci_required_coverage_test.go`).
- **CodeQL reports without analyzing.** Each `Analyze (...)` leg of a merge
  group runs one step, on a 2 vCPU runner, that says why: each queued pull
  request's own run analyzed it, and the ruleset's `code_scanning` rule
  gated it there (GitHub applies that rule to pull requests, never to merge
  queue groups); the push to `main` analyzes the merged commit
  (`scripts/codeql_merge_group_test.go`). What a group gives up is a CodeQL
  run on the combined commit (up to five pull requests over a `main` that
  may have moved) before it merges: an alert only that combination creates
  surfaces on the push to `main`, after the merge. The `code_scanning` rule
  is what still proves each pull request was analyzed, so it stays.
- **The lanes match a PR's.** Unit, acceptance, integration-packages and
  integration-smoke run, and a queue run reuses cached test results like
  any other run. split-strict also runs when the entry touches the storage
  paths, by the same diff the PR step uses (`merge_group.base_sha` against
  the entry's head); this is a stopgap
  (`ga-splitstrict-mergegroup-stopgap`) for fork PRs that merged storage
  changes with the lane never run — it starts in mode `remote` only, and a
  fork PR's own run is mode `fork-ro`/`fork-rw`, never `remote`, so it never
  ran there either — until T7j gates the lane by role in the queue instead.
  The `integration` lane can later be gated on `merge_group` only (G3).

**Queue settings** (for 60-70 merges a day, with a peak of 7 an hour from
2026-10-05 to 10-07). A queue run costs about what a push run
does, 6-10 minutes, so 4 parallel builds clear about 24 entries an hour:

| Setting | Value | Why |
|---|---|---|
| Merge method | `SQUASH` | The ruleset allows merge and squash; `main` history is squash-shaped |
| Grouping strategy | `ALLGREEN` | Every group's checks must pass; a red entry is ejected, not merged with the rest |
| Build concurrency (`max_entries_to_build`) | 4 | About 3x the hourly peak. Each entry runs 4 remote lanes, 5 when the entry touches the split-strict paths, so going higher mostly adds rbe-west load |
| Group size (`max_entries_to_merge`) | 5 | Bursts merge together |
| `min_entries_to_merge` / wait | 1 / 5 min | Never wait for a batch (the wait is inert at 1) |
| Status check timeout (`check_response_timeout_minutes`) | 60 | A cold rbe-west scale-up plus a queued Windows job can pass 30 minutes; a timeout ejects the entry and rebuilds everything behind it |
| Required checks | the ruleset's 7 contexts, unchanged | Classic branch protection keeps `CI / required`, which also reports on `merge_group` |

Repository auto-merge is on, so `gh pr merge --auto` queues a PR. Watch
`merge_group` run times when changing the build concurrency.

**Security.** A queue run executes the queued commit's own workflows with
CI secrets, including the rbe-west executor credentials. Queueing a fork PR
is therefore the same trust decision as merging it. Review a fork PR's
changes to `.github/**`, `.bazelrc`, `tools/**`, `MODULE.bazel` and BUILD
files before you queue it.

### Measuring cache hits (BEP cache report)

To check whether a run actually reused results, write a Build Event
Protocol file and summarize it:

```bash
bazel test //... --build_event_json_file=/var/tmp/bep-unit.json
go run ./scripts/bazel-bep-summary.go --context local unit=/var/tmp/bep-unit.json
```

The report counts test targets as **cached** (local action cache, remote
cache, or disk cache; bazel's `(cached) PASSED`) or **executed** (remote
executor or a local strategy), gives passed/flaky/failed totals, the hit
rate, test time run versus skipped, the action-level runner counts
(`remote cache hit`, `remote`, `linux-sandbox`, ...) and the slowest
executed tests. Pass one `PHASE=FILE` per invocation; `--json-out PATH`
writes the machine-readable report (schema 1), `--allow-missing` shows an
absent file as "no BEP file" instead of failing, and `--top N` sizes the
slowest list. In CI, each `bazel.yml` lane (unit, acceptance,
integration-packages, integration-smoke, integration, split-strict,
acceptance-realtime, integration-packages-realtime) uploads its BEP file, redacted to the fields the report reads
(`internal/testpolicy/bepsummary/redact.jq`: a raw BEP file holds the
expanded command line, including `--remote_executor`), and the
`bazel / test cache report` job reports them in one table in its job
summary (one phase per lane, context `<event>/<mode>`) and uploads the JSON
as `bazel-yml-bep-summary-<attempt>`, so hit rates can be compared across
pre-push, PR, and main runs. `scripts/bazel_bep_summary_workflow_test.go`
fails if a `bazel test` runs outside the lanes or a lane stops writing a
BEP file the report reads.

### Flame graphs (Bazel profiles)

Every `bazel.yml` lane and the nightly `bazel / coverage` job upload their
Bazel JSON trace profile (`--profile`), gzipped, as the artifact
`bazel-profile-<lane>-<attempt>` (one `bazel-profile-<lane>.json.gz`
inside), kept 7 days. To see where a slow lane spent its time:

```bash
gh run download <run-id> -R gastownhall/gascity -p 'bazel-profile-*' -D /tmp/prof
```

Open the `.json.gz` in <https://ui.perfetto.dev> ("Open trace file"; it
reads gzip directly and parses in the browser, nothing is uploaded) or in
`chrome://tracing` ("Load"). For text, run
`python3 tools/bazel/critpath.py <(zcat /tmp/prof/*/bazel-profile-unit.json.gz)`
or `bazel analyze-profile`. Locally, Bazel already keeps the last five
profiles of each output base as `$(bazel info output_base)/command-<id>.profile.gz`.

These artifacts are public, like every artifact of this repo. A profile
holds timings, mnemonics, target labels and the runner's output base path;
it carries no command line, environment value or endpoint. The prepare step
still refuses a profile with anything secret-shaped (credentials in a URL, a
PEM block, `token=`/`secret=`/`password=`/`api_key=` in any case, a GitHub
(`ghs_`/`ghp_`/`gho_`/`ghu_`/`ghr_`/`github_pat_`), AWS (`AKIA…`) or Slack
(`xox[abp]-`) token, a JWT, an `ops.gascity.com` host) or over 20 MB
gzipped, with a warning. The upload never fails or holds up a lane
(`continue-on-error`, 2-minute bounds);
`TestBazelProfileArtifactStepsAreSafeAndBounded` pins that.

### Bazel cache tiers

A result is reused only by a run that hashes the action identically, so
every flag that can change an action key is committed, unconditionally, in
`.bazelrc` (notably the pinned test `PATH`, with Go at `/usr/local/go`). The
per-mode configs and the gitignored `.bazelrc.local` carry transport only:
endpoints, credentials, timeouts, download and parallelism policy.
`scripts/bazel_key_parity_test.go` enforces this, including against the rc
`setup-bazel` writes and the lines `bazel.yml`'s lanes add to
`.bazelrc.local`, so pre-push, PR and main runs compute the same keys.

| tier | how | executes | writes the shared cache |
|---|---|---|---|
| contributor (default) | `--config=fork-cache` | locally, on cache misses | never |
| maintainer (opt-in, allowlisted; not live yet) | `--config=remote-exec` + a client certificate | rbe-west, `oss` instance | only rbe-west's own workers |
| CI (`bazel.yml`) | `--config=remote-exec` + CI secrets | rbe-west, `oss` instance | only rbe-west's own workers |

- **Contributor.** `fork-cache` reads rbe-west's anonymous, read-only cache
  (`rbe-cache.ops.gascity.com:8443`, instance `oss`): anything CI already ran
  for the same inputs is a hit, misses run on your machine, and nothing is
  ever uploaded. If the endpoint is closed or slow, Bazel falls back to local
  execution. No credential, no remote compute.
- **Maintainer.** *Not live yet; rbe-west will announce go-live.* Until
  then nothing below works, and pre-push uses the contributor tier. Remote
  execution is opt-in and needs an mTLS client certificate for rbe-west's
  maintainer endpoint; without one nothing tries to execute remotely. Use
  it for gastownhall OSS repositories only (gascity, beads): everything it
  runs lands in the `oss` action cache, which anyone can read anonymously
  by digest, and the Blacksmith-donated pool serves OSS work only. Never
  point it at a private repository. There is no self-service path in this
  repo (the `rbe-fork` mint used by
  `.github/actions/setup-bazel/fork-credential.sh` certifies only
  in-progress PR runs): an rbe-west operator signs your
  certificate (infra `nativelink-cas/west`, README "rbe-maint").

  Your GitHub account must be on `.github/rbe-fork-allowlist.txt` (its
  numeric id, with the login as the comment), the allowlist the fork mint
  uses for read/write PR runs. Because a CSR can name any login, rbe-west
  signs one only with proof from the account it names: an SSH signature,
  made with a key on your GitHub account, over your login, a hash of the
  CSR's public key and today's date (UTC). Use any SSH key listed at `https://github.com/<login>.keys`
  (or one of your account's SSH signing keys); a hardware key or ssh-agent
  works too (`-f` takes the public key file then). Generate the TLS key
  locally (it never leaves your machine):

  ```bash
  L=<your-github-login>   # exactly as on your GitHub profile, case included
  S=~/.ssh/id_ed25519     # a key whose public half is on github.com/$L.keys
  install -d -m 0700 ~/.config/rbe && cd ~/.config/rbe
  # PKCS#8 EC key: Bazel's Netty TLS refuses a SEC1 "EC PRIVATE KEY".
  openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out rbe-maint.key
  chmod 600 rbe-maint.key
  head -1 rbe-maint.key   # -----BEGIN PRIVATE KEY----- (PKCS#8)
  # Exactly these two RDNs: CN = your login, O = gascity-maintainers.
  openssl req -new -key rbe-maint.key -subj "/CN=$L/O=gascity-maintainers" -out rbe-maint.csr
  # The proof: sign "login + sha256 of the CSR's public key + today (UTC)" with your GitHub SSH key.
  spki=$(openssl req -in rbe-maint.csr -noout -pubkey | openssl pkey -pubin -outform DER | openssl dgst -sha256 | awk '{print $NF}')
  date=$(date -u +%F)
  printf 'rbe-maint-csr v2\ncn=%s\nspki-sha256=%s\ndate=%s\n' "$L" "$spki" "$date" >rbe-maint.csr.msg
  ssh-keygen -Y sign -n rbe-maint-csr -f "$S" rbe-maint.csr.msg   # writes rbe-maint.csr.msg.sig
  ```

  Send `rbe-maint.csr` and `rbe-maint.csr.msg.sig` to an rbe-west operator.
  Both are public, and the operator trusts the signature, not the channel:
  rbe-west checks it against the keys GitHub publishes for your login and
  refuses the CSR if it does not verify (the refusal shows the exact text
  the signature must cover). The signature is dated, so it is accepted
  only within 3 days of the date it names: if the operator signs later,
  run the last three commands again (same key and CSR) and send the new
  `.sig`. An undated signature from an earlier version of these commands
  (`rbe-maint-csr v1`) is refused. Never send `rbe-maint.key`. The commands
  work with OpenSSH 8.1 or later and with macOS's LibreSSL `openssl`.

  You get back `rbe-maint.crt` (save it as `~/.config/rbe/rbe-maint.crt`):
  client-auth only, valid for 90 days, pinned on the farm by its
  fingerprint. It works only on the maintainer endpoint, only for instance
  `oss`, and it never writes the cache: results are written by rbe-west's
  workers alone. Then add to `.bazelrc.local` (absolute paths; nothing else
  belongs there):

  ```
  build:remote-exec --remote_executor=grpcs://rbe-maint.ops.gascity.com:8445
  build:remote-exec --remote_instance_name=oss
  build:remote-exec --tls_client_certificate=/home/<you>/.config/rbe/rbe-maint.crt
  build:remote-exec --tls_client_key=/home/<you>/.config/rbe/rbe-maint.key
  ```

  The endpoint serves a public Let's Encrypt certificate, so no
  `--tls_certificate` line. **Never set `--remote_cache_compression`** for
  it, in `.bazelrc.local` or any other rc: the maintainer endpoint does not
  advertise zstd, and Bazel refuses a remote that doesn't. Do not add
  `--remote_execution_priority` either. `--remote_cache` defaults to the
  executor, and the other transport flags come from `.bazelrc`'s
  `build:remote-exec`.

  An operator can revoke a certificate at any time: its new requests then
  fail with `UNAUTHENTICATED`. Revoking a certificate revokes its key:
  every certificate on that key stops working, and the key is never
  certified again. It is also revoked within the hour once your account
  leaves the allowlist. To renew, make a new key, CSR and signature (the
  same commands) before day 90. You may hold at most two live
  certificates, so you can switch without a gap; the same key is
  re-certified only in the last 14 days of its certificate, with a fresh
  signature. Once a certificate has expired, its key is never certified
  again: make a new key. If your key leaks, tell an operator.

  Allowlisted maintainers working on this OSS project run on the
  Blacksmith-donated OSS pool (`--remote_instance_name=oss`). Their actions
  land in the `oss` action cache that CI and contributors read, so a
  pre-push result is a PR and main hit. Pre-push executes remotely only on
  main's current `worker-env` pin (see **Pre-push** below).
- **CI.** `bazel.yml` is the trusted writer: its actions execute on
  rbe-west's `oss` workers, which alone write the `oss` action cache that
  contributors and fork PRs read. Fork PRs get `rbe-fork` remote execution
  with a certificate minted for that run, or, when the mint is closed or
  refuses, the read-only cache with execution on the runner; either way
  every lane runs and gates. A fork repository's own CI (a push to your
  fork, or a PR within it: `github.repository_owner` is not `gastownhall`)
  runs in mode `local`, executing on the runner without rbe-cache, so it
  never spends the farm's anonymous-cache budget; your PRs into gascity are
  unaffected.

**Pre-push.** `.githooks/pre-push` runs the suite through
`.githooks/lib/push-suite.sh` when a push changes Go sources. Mode by
`GC_PREPUSH_SUITE` (default `auto`):

| `GC_PREPUSH_SUITE` | runs |
|---|---|
| `auto` | `bazel test //... --config=remote-exec` when any rc file Bazel reads names a remote executor and the checkout's `worker-env` pin is current; `bazel test //... --config=fork-cache` otherwise; `make test-fast-parallel` when bazel is not installed, or for `fork-cache` when the pinned test `PATH` has no `go` or this host's loader cannot resolve the pinned ICU runtime (or cannot say; see "Hosts that cannot load the pinned ICU runtime") |
| `rbe` | `bazel test //... --config=remote-exec`; fails when no rc file names an executor or the `worker-env` pin is not current |
| `cache` | `bazel test //... --config=fork-cache` |
| `go` | `make test-fast-parallel` (plain `go test`, the pre-Bazel suite), behind a banner saying it is not what CI enforces |

Whenever the push runs `make test-fast-parallel` instead of Bazel, whether
by `auto`'s fallback or an explicit `go`, it prints a banner before running
anything. The banner names the engine, the reason, what CI still enforces and
the knob that forces Bazel, and says CI runs `bazel test //...`: a push that
passes the go suite can still fail nogo, formatting or a generated-artifact
target. A green go run is not the Bazel suite; read it as "the go tests
passed", never as "the push is clean". There is no value that skips the
suite.

Under either engine, a suite that exits 141 (SIGPIPE) fails the push with a
named error. A 141 means a writer hit a closed pipe, which can follow a
passing suite as easily as a failing one, so it is never read as a verdict.

`auto` asks Bazel which options its rc files set (`bazel info --announce_rc
--config=remote-exec`, which contacts no remote): a non-empty
`--remote_executor` in the system rc, the workspace rc with `.bazelrc.local`
(a maintainer's `build:remote-exec` lines), or `~/.bazelrc` selects
`remote-exec`. Agent hosts whose `~/.bazelrc` sets `build
--remote_executor=...` with the operator certificate therefore push with
remote execution: compiles and tests run on rbe-west, and the host only
analyzes, which keeps `go test` fan-out off shared machines.
`--config=remote-exec` adds transport only on top of such an rc (minimal
downloads, `--jobs=64`, a long timeout, no uploads of local results), so
actions hash like CI's. An explicit `rbe`/`cache` without bazel installed,
`rbe` with no executor in any rc (the suite would build and run locally at
`--jobs=64`), an option set Bazel cannot read, or an unknown value fails the
push. `fork-cache` resets `--remote_executor`, so the cache mode never
executes remotely. Locally
executed tests use the pinned test `PATH`, so Go must be at `/usr/local/go`
(`sudo ln -s "$(go env GOROOT)" /usr/local/go`; without it `auto` runs
`make test-fast-parallel` instead of the cache mode); overriding
`--test_env=PATH` in `.bazelrc.local` works but gives your machine its own
action keys, so nothing CI ran is a hit.

**Hosts that cannot load the pinned ICU runtime.** Bazel-built test binaries
load the ICU 74 runtime (`libicui18n.so.74`, `libicuuc.so.74`,
`libicudata.so.74`) that `MODULE.bazel`'s pinned sysroot ships. A Linux x86_64
host whose dynamic loader cannot resolve them (Fedora with only ICU 77, Debian
12, Ubuntu 22.04) fails every locally executed test at startup, so the
hooks do not launch Bazel there. Before choosing a local Bazel run they ask
the loader itself (`.githooks/lib/local-runtime.sh`): it preloads the three
sonames, plus a library that cannot exist, into `/usr/bin/true` and reads
which preloads the loader refuses, bounded to 10s, without starting Bazel.
The verdict is one of:

| Verdict | Meaning | Hook acts as |
|---|---|---|
| `ok` | the loader resolves all three | the Bazel path |
| `missing <sonames>` | the loader cannot resolve those | the go twin, behind a banner naming them |
| `unknown <reason>` | no `timeout`/`gtimeout`/`perl` to bound the probe, no probe carrier (NixOS has no `/usr/bin/true`), a timeout, or loader output it does not recognize | the go twin, behind a banner naming the reason; never read as `ok` |
| `n/a <os>/<arch>` | macOS and Linux arm64 are not probed: they build against their own libraries and their action keys never matched CI's | the Bazel path, as before |

Only `auto` probes, and only on the local path: a remote executor needs
nothing from the host loader, so `rbe` (and `auto` when it picks remote
execution) never probes, and an explicit `rbe`, `cache`, `bazel` or `go` is
never replaced. The probe checks the hook's own environment, so a Bazel
server started earlier outside a private runtime can still differ. It does
not detect other local-run failures, such as a host glibc older than the
sysroot's.

What each hook runs, by `auto`:

| Host | Pre-push (`GC_PREPUSH_SUITE`) | Pre-commit docs (`GC_PRECOMMIT_DOCS`) |
|---|---|---|
| bazel not installed | `make test-fast-parallel` | `make check-docs-go` |
| remote executor in an rc file, `worker-env` pin current | `bazel test //... --config=remote-exec` | probes anyway: `make check-docs` only if the local runtime is `ok` |
| no executor, `go` absent from the pinned test `PATH` | `make test-fast-parallel` | not affected by the pinned `PATH`; decided by the probe, as in the rows below |
| no executor, runtime `ok` or `n/a` | `bazel test //... --config=fork-cache` | `make check-docs` |
| no executor, runtime `missing` or `unknown` | `make test-fast-parallel` | `make check-docs-go` |

`GC_PRECOMMIT_DOCS` takes `auto`, `bazel` or `go` and, like
`GC_PREPUSH_SUITE`, has no value that skips the check. With `go`, or when
`auto` falls back, the hook runs `make check-docs-go` (`go test
./test/docsync`) behind a banner of the same shape. A real docs failure still
blocks the commit. What does not carry over: the Bazel target runs
hermetically on its declared inputs, while the go run reads this host's whole
tree and ICU, so a commit can pass here and still fail in CI
(`TestNestedAgentsFilesHaveClaudeSymlink` is stricter under go, but an
undeclared-input regression passes under go and fails under Bazel). Nothing
on this path runs the rest of `bazel test //...`: nogo, formatting,
generated-artifact and policy targets stay CI-only until you can run Bazel.
The docs gate is the only pre-commit step that depends on the ICU runtime.

What a banner looks like, from `.githooks/lib/push-suite.sh` run on a Fedora
host with only ICU 77 and no remote executor (bazel and make stubbed so
nothing built):

```text
pre-push: ========================================================================
pre-push: running make test-fast-parallel (plain go test): NOT the bazel suite CI gates on.
pre-push: why: this host cannot load libicui18n.so.74 libicuuc.so.74 libicudata.so.74, the ICU runtime that MODULE.bazel's sysroot pins (libicu74) and every Bazel-built test binary needs, so a local bazel test fails at startup
pre-push: CI runs bazel test //... (.github/workflows/bazel.yml); a push that passes
pre-push: here can still fail there (nogo lint/vet, formatting, generated artifacts).
pre-push: fix: use a remote executor (GC_PREPUSH_SUITE=rbe, or build:remote-exec in .bazelrc.local), or make libicu74 resolvable to the loader (a side-by-side libicu74 install, or a private runtime with bazel --batch); GC_PREPUSH_SUITE=cache forces the local bazel suite regardless
pre-push: ========================================================================
```

Pre-commit prints the same shape with a `pre-commit:` prefix for
`make check-docs-go`. The fixes that yield a passing local Bazel suite, in the
order to try them:

1. A remote executor. For the push, `GC_PREPUSH_SUITE=rbe` or `build:remote-exec`
   in `.bazelrc.local`. For commits that stage docs, `GC_PRECOMMIT_DOCS=bazel`
   (`make check-docs` carries no `--config`, so a host whose rc files already
   make plain `bazel` remote needs nothing else), plus
   `BAZEL_FLAGS=--config=remote-exec` when the executor lives under
   `build:remote-exec`. Pre-commit's `auto` does not look for an executor, so
   such a host falls back to the go twin until `GC_PRECOMMIT_DOCS=bazel` is set.
2. Make ICU 74 resolvable to the host loader: a side-by-side `libicu74`
   install, which is the host operator's decision, or a process-private
   runtime, running Bazel under it with `--batch` so Bazel starts a fresh
   server in that environment instead of reusing one started outside it.

`GC_PREPUSH_SUITE=cache` and `GC_PRECOMMIT_DOCS=bazel` force the local Bazel
run regardless of the probe. On a host the probe called `missing`, the tests
then fail at startup, so use them only after one of the fixes above.

Do not work around a banner with a blanket `git commit --no-verify` or `git
push --no-verify`: that skips every gate, including the ones that still work
on this host. Do not edit the sysroot pin in `MODULE.bazel` or install host
packages without the host operator's say-so.

`TestBazelLocalRuntimePinMatchesProbe` fails when the probe's ICU major, the
`MODULE.bazel` sysroot pin and `engdocs/bazel-quickstart.md`'s runtime line
disagree; change them together.

**Stale `worker-env` pin.** Every remote action requests
`//platforms:rbe_worker`'s `worker-env` pin, and rbe-west's workers
advertise only the pin on main ("Re-pinning the RBE worker host" below).
A branch that predates a re-pin, or that moves the pin itself, would queue
every remote action forever while the pool scaler starts Blacksmith VMs
that cannot take them. So before executing remotely, `push-suite.sh`
fetches main (bounded to 30s, no prompts) from the remote whose URL is
`github.com/gastownhall/gascity` (`origin`, then `upstream`, then any other;
`origin` if none is; `GC_PREPUSH_MAIN_REMOTE` names it explicitly), so a
fork's stale main never stands in for gascity's. Offline it uses that
remote's last fetched `main`. It compares the checkout's pin with main's
(`tools/rbe/worker-env-drift pin`). When that remote is on GitHub and `gh`
is installed, it also runs `worker-env-drift preflight` (bounded to 20s,
best effort: a failed lookup only warns) to
find an open `rbe-worker-env-drift` issue for main's pin, which means no
live worker serves even main. On a pin that differs from main's, no
readable main, or an open drift issue, `auto` prints why and runs the
non-remote mode instead (`fork-cache`, or `make test-fast-parallel` by the
rules above), and `rbe` fails the push. Rebase onto main to execute
remotely again; a change that moves the pin runs its remote suite in CI
after it merges, as `bazel.yml`'s own preflight does.

In CI, `bazel.yml`'s lanes tell the two reasons a checkout's pin differs
from main's apart. A change that moves the pin skips its remote suite, as
above. A pull request run whose base predates a re-pin does not move the
pin: the run chose its base commit (`base-sha`) before main re-pinned, and
"Re-run failed jobs" keeps that base. A remote lane on it fails its
`worker-env` preflight with `rbe worker-env stale base`, because no pool
worker serves its pin; **Re-run all jobs** (not "Re-run failed jobs") or push
a commit, either of which resolves a fresh base. A lane that is not remote
runs, and push, schedule and dispatch runs, which have no `base-sha`, keep
the skip.

### Remote repo contents cache (CI lanes)

A cold lane client spends 15-38 s re-running repository rules (go_deps,
npm, debs) before its first action. Bazel's remote repo contents cache
serves those extracted trees from rbe-west's `oss` action cache instead
(`engdocs/design/bazel-remote-repo-contents-cache.md`). The repository
variable `RBE_REPO_CONTENTS_CACHE` rolls it out in mode `remote` only:

| value | effect |
|---|---|
| unset / `off` | nothing (default) |
| `seed` | each push to main runs `bazel.yml`'s `rrc-seed` job: every lane's command with `--nobuild`, uploading repository trees with a 30-minute `rbe-rrc-writer` certificate rbe-west's mint signs only for that job (GitHub OIDC; `.github/scripts/rrc-writer-credential.sh`). rbe-west's `rrc-gate` admits only repo-contents entries from it |
| `canary` | `seed`, and the `unit` lane reads the cache |
| `on` | `seed`, and every lane reads the cache |

Readers add `startup --experimental_remote_repo_contents_cache` and
`common --loading_phase_threads=64` to `.bazelrc.local` (key neutral,
`scripts/bazel_key_parity_test.go`) and still upload nothing. Developer
machines and macOS/Windows jobs never read it. Rollback for these lanes:
set the variable to `off`; their next runs fetch as before. The variable
does not reach the fork-cache lanes below.

Lanes on the read-only fork cache (mode `cache`) see no repository
variables. Mode `cache` covers fork PRs without an rbe-fork certificate,
`rbe=cache` dispatches, and, while `RBE_WEST_WORKERS` is not `true`, every
PR, push and merge group (`bazel.yml`'s rbe job), never a fork
repository's own CI (mode `local`). They read the same
entries through rbe-cache's anonymous AC and CAS reads, with the same two
lines, whenever `tools/rbe/cache-rrc-probe.sh` gets a GetCapabilities
answer from rbe-cache, then NOT_FOUND for a GetActionResult key no action
has and for a ByteStream Read of a blob the CAS does not hold. Each such
lane's step summary records whether it reads, and rbe-cache's TCP connect
time (DNS lookup excluded). rbe-cache refuses every write, and fork-cache
uploads nothing.

An unreachable cache with the startup flag set costs every repository a
retry, so a cache that is closed or down when the probe runs writes no
lines, and the lane fetches as before. That holds at probe time only.
After loading, Bazel fetches a cached repository's files lazily from
rbe-cache (:8443). If the cache goes away mid-run (rbe-cache-gate closes,
the runner's IP is banned, or the breaker opens), the command fails, and
Bazel does not re-fetch the repository (bazel#30218, design R4).

To stop fork-cache lanes reading:

1. Commit `fork_rrc_read=off` in both probe scripts: gascity's
   `tools/rbe/cache-rrc-probe.sh` and beads'
   `.github/actions/setup-bazel/cache-rrc-probe.sh`. This is the preferred
   way: lanes that already read finish, and later runs fetch for
   themselves. gascity's fresh-merge gives every new run main's switch.
   beads has no fresh-merge, so an open fork PR keeps its old switch until
   it is pushed again.
2. For immediate server-side containment, an operator runs
   `rbe-cache-gate close` on core. That stops all fork-cache, cache hits
   included, and fails the lanes that are reading at that moment. While
   `RBE_WEST_WORKERS` is not `true`, every PR, push and merge group runs in
   mode `cache`, so closing the gate also fails in-flight required lanes on
   main and in the merge queue.
3. The trusted lanes read the same entries: rbe-cache serves the same `oss`
   action cache. On an `rrc-verify` mismatch, set `RBE_REPO_CONTENTS_CACHE`
   to `seed`. That stops every mode `remote` reader, while `rrc-seed` and
   `rrc-verify` keep running. Set it to `off` only to stop seeding too;
   that also stops `rrc-verify`. If the run only says it could not check
   the cache, leave the variable as it is.

Known limit (design R4): rbe-cache's anonymous CAS is a size partition
whose upper store, for blobs of 512 MiB or more, is a noop. A cached
repository with a file that large is a hit whose download always fails.
rrc-gate does not refuse such entries today.

Nothing on a reader checks a cached tree against what its repository rule
produces, so `bazel.yml`'s `rrc-verify` job (from `bazel-nightly.yml`, or a
dispatch, whenever the variable is not `off`) fetches every lane's
repositories cold and compares each tree and marker file with the entry a
lane would read (`tools/bazel/rrc_verify.py`). A mismatch, a poisoned entry
or a rule falsely marked reproducible, fails the job and opens an issue
labeled `rrc-verify`: contain the readers with the steps above (the
issue lists them), then investigate.

### Re-pinning the RBE worker host

Every action's key carries `worker-env`, the sha256 of
`tools/rbe/worker-env.txt` (`//platforms:rbe_worker`). That file is the
toolchain manifest of the Blacksmith host the pool workers run on. rbe-west's
oss and oss-fork schedulers match `worker-env` exactly. The default instance
ignores it. Each worker advertises the hash of the host it measures
(`worker/worker-env` in `gastownhall/rbe-worker`, "Bumping the rbe-worker
pin" below). An action runs only on a worker whose toolchain is the pinned
one. gastownhall/beads shares the pools and carries a byte-identical copy of
the manifest and the same pin.

beads' actions send the full `worker-env` too, so every re-pin moves
beads' pin. (rbe-reexecution-design.md (c) has the pool workers also
advertise `worker-env-base`, the manifest without its `go` and `dolt`
lines, for beads alone; rbe-worker reverted it before any gascity pin
carried it, rbe-worker#7, until it can canary.) gascity's platform keeps the
full `worker-env` (`scripts/rbe_worker_env_base_policy_test.go`): its tests
run the host go and dolt. A re-pin that moves only the `go` line gets a
grace window for beads ("Grace window for Go re-pins" below).

The manifest records what can change an action's result, and nothing else.
We don't control the Blacksmith image, and it takes Ubuntu security updates
on its own schedule:

- **Kept in full:** the arch, the OS release (`ubuntu 24.04`), and the Go
  and dolt the worker installs by checksum.
- **Kept as the upstream release:** each measured package
  (rbe-worker `worker/worker-env`'s `measured` list). The Debian epoch and the
  Ubuntu revision are dropped, so `9.4-3ubuntu6.1` and `9.4-3ubuntu6.2`
  both measure `9.4`.
  - The libraries the hermetic toolchain and test binaries load (glibc,
    libstdc++, libgcc_s, ICU, zlib, libxml2, liblzma) are cut to
    major.minor, their ABI.
  - The tools that tests, genrules and test wrappers run (bash, dash,
    coreutils, python3, tmux, jq, ...) are cut to major.minor too. The
    archive holds that fixed for a release.
  - git comes from the git-core PPA, which ships every upstream minor as a
    security update, so it is cut to its major.
  - yq is not a dpkg package; it is measured from `yq --version` and cut
    to its major.
- **Not measured:** the kernel; the `-dev` headers and cmake (no action
  reads host headers or runs cmake); and every other image package.

So a glibc minor, another arch or OS release, a library or archive tool
minor, a git or yq major, or a Go or dolt bump is a new manifest. A
security patch of the same releases is not. The measurement changes with
an image refresh only when the refresh changes one of those.
rbe-worker's `worker/worker-env --raw` prints dpkg's versions as installed.
That listing is for diagnosis and is never hashed. When the measurement does
change, that is drift, and it is loud (`worker/worker-env-drift` in
rbe-worker for the pools and the canary; gascity's own
`tools/rbe/worker-env-drift` keeps only its client half, `pin` and
`preflight`, for `bazel.yml` and the pre-push hook):

- A drifted worker still registers, advertising the hash it measured.
  Actions that send no `worker-env` still run on it. Actions that carry
  the pin (gascity's and beads') never match it.
- The pool run's measurement step fails. The step summary has the diff,
  the manifest and pin to commit, and the raw listing. The worker keeps
  serving. The run's `await-drift` and `report-drift` jobs open or update
  the GitHub issue labelled `rbe-worker-env-drift`, titled
  `rbe worker-env drift: <pin>`.
- That issue is the farm's signal too. While any open
  `rbe-worker-env-drift` issue exists, each rbe-west pool scaler caps
  its pool at `NLPOOL_DRIFT_MAX_WORKERS` (default 2), so the unmatched
  queue can't drive the pool to 16 VMs. Keep that label, and keep the
  issue open until the re-pin lands.
- While the issue is open, remote `bazel.yml` runs on its pin fail at
  their preflight instead of queueing.
- Pull request runs whose base predates the re-pin fail their remote
  lanes at the preflight with "rbe worker-env stale base" once it merges;
  they want Re-run all jobs, not Re-run failed jobs.
- `rbe-worker-env-canary.yml` measures a Blacksmith runner every six
  hours, so drift usually opens the issue before CI meets it.
- A change to the worker host (`tools/rbe/worker-env.txt`,
  `platforms/BUILD.bazel`, or the rbe-worker `pin`, `action.yml`,
  `fetch.sh` or `isolation-probe.sh` under `.github/actions/rbe-worker/`)
  is measured on the Blacksmith image in bazel.yml's `worker-host` job,
  which the required `bazel test (side-by-side)` gate fans in. If the PR's
  manifest is not what that image measures, the job fails.

To re-pin, anyone with write access:

1. Take the manifest and pin line from the drift issue, or from the
   failed run's step summary.
2. Commit the manifest as `tools/rbe/worker-env.txt` and the pin in
   `platforms/BUILD.bazel`. `bazel test //scripts:scripts_test
   --test_filter='^TestRBEWorker(PlatformPins|Env)'` checks that they agree
   with each other and with `go.mod`. The PR's `worker-host` job runs the
   pinned rbe-worker's `cmd/product-check` (worker items) against this
   checkout on every PR, and fails if the manifest does not match the
   worker: its measured package list, its dolt, the test `PATH`, the pin.
   rbe-worker's own CI runs the same check against gascity's main, but
   only as information, and it gates nothing here.
   gastownhall/beads, which carries a byte-identical copy of both, follows
   on its own once this merges (below).
3. Open the PR. Pool workers run the default branch's provisioning, so
   the new pin isn't reliably served before it merges, and every
   bazel.yml lane skips the remote suite. The worker-host job measures
   its own Blacksmith host against the new manifest instead, and fails
   if they differ.
4. Merge. The canary runs on the merge and closes the issues of
   superseded pins, which lifts the farm's cap. Don't close the drift
   issue before the re-pin lands.

Once main's pin moves, beads' copy is out of step, and every beads PR
fails at `Bazel / execution mode` (its preflight compares the copy with
gascity's main) until beads' sync PR lands, unless the re-pin moved only
the Go ("Grace window for Go re-pins" below). While a PR moves the pin,
`worker-env-notify-beads-pr.yml` keeps one comment on it saying so. On the
push that merges it, `worker-env-notify-beads.yml` sends gastownhall/beads
the repository dispatch `gascity-worker-env-repinned` (the main commit and
its pin), and beads' `worker-env-autosync.yml` opens the sync PR within a
minute or two of the merge. It lands as soon as its CI passes (auto-merge)
or after beads' automated review. Its CI runs fully uncached after a
re-pin, so it takes about an hour, sometimes more: on 2026-10-21
(beads#7746) it took 50 minutes, gated by the release cross-compile lane
(about 24k remote actions), and on beads#7411 and beads#7732 that lane's
first attempt hit its 90-minute timeout (beads now re-runs a failed first
attempt once). autosync's 15-minute cron is the backstop. If the dispatch
fails, its run fails and prints
`gh workflow run worker-env-autosync.yml -R gastownhall/beads`, which
starts autosync at once.

A re-pin is a new key for every action. The first runs after it miss
the cache entirely and re-execute everything on the new host, which is
the point: no result from the old host is served for the new one.

A worker that measures an earlier pin is on a stale image (the tail of
a rollout, or a rollback). It still serves, and opens no issue. If
every worker is stale, Blacksmith rolled the image back: revert the
re-pin.
If an issue stays open for the current pin while hosts match again,
close it by hand.

### Grace window for Go re-pins

A re-pin that moves only the manifest's `go` line (a Go release: gascity#7387
and #8165 left beads red for 99 and 89 minutes) can be undone on today's
Blacksmith image, because the pinned rbe-worker installs `go.mod`'s Go. So
after such a re-pin beads' preflight accepts the previous pin for two hours,
rbe-west serves it for about three (the last hour for the beads runs it
accepted near the end), and beads keeps building until its sync PR lands:

1. On the push that moves the pin, `worker-env-notify-beads.yml`'s `grace`
   job writes a record (`tools/rbe/worker-env-grace record`) and commits it
   as `worker-env-grace.txt` to the branch `rbe/worker-env-grace`
   (`publish`, with GITHUB_TOKEN's `contents: write`). It holds the previous
   pin, its Go, `since` (the re-pin commit's time; a merge-queue commit is
   made a few minutes before it lands), `until` (`since` + 2 h) and
   `serve-until` (`until` + 1 h). Any other re-pin (an image release, a dolt
   or measurement change, a manifest that does not hash to its pin) gets
   `previous none` and a reason: the old host cannot be rebuilt, so beads
   waits for its sync PR as before. The previous pin is that of main before
   the push (`github.event.before`), never of the pushed commit's parent: in
   a merge-queue group the two differ. If main before the push cannot be
   fetched, the job fails and publishes nothing (re-run it). `publish`
   writes only a record for the pin main has when it runs, and not one the
   branch already has, so a re-run, or two re-pins in a row, never puts an
   older record back. The branch's history is the history of windows.
2. rbe-west's OSS pool scaler reads the record and, while the window is
   open, dispatches `rbe-worker-legacy.yml`: a floor of previous-pin workers
   until `until`, and more while a queue persists that no registered
   current-pin worker can take, until `serve-until` (infra
   `nativelink-cas/west`, README "Pool scalers: worker-env grace window").
   Each run fetches the record (`fetch`), writes this main's manifest with
   the previous Go as the product files the rbe-worker reads (`host`),
   refuses unless they hash to the previous pin, measures its host against
   that pin (a host that measures anything else fails and never registers)
   and serves the previous pin until idle, max age or about `serve-until`.
   A run dispatched with no open window fails too, and the scaler's breaker
   for these runs stops dispatching them. It runs the same pinned
   rbe-worker as the pool. NativeLink keeps one value per platform property
   per worker, and a host has one Go, so previous-pin workers are separate
   VMs.
3. beads' preflight (its `tools/rbe/worker-env-sync`, `bazel.yml`'s
   `execution mode`) reads the record from the same branch and, in mode
   `remote` while the beads repository variable `RBE_WORKER_ENV_GRACE` is
   `true`, accepts beads' pin from `since` (less 5 minutes of clock skew)
   until `until` when it is the record's previous pin, gascity main's pin is
   the record's pin, and the two manifests differ only in the `go` line.
   beads' sync PR still opens and lands as before; its own CI runs on the
   new pin.

The record is the one contract between the three: printable ASCII, one
`key value` per line, the same strict rules in each reader; change it in
all of them. The two hours are part of it (the scaler and beads refuse a
longer window): they cover beads' sync PR (about an hour) with room to
spare, but not a sync PR whose release lane times out (90 minutes) and
re-runs, after which beads goes red until the sync lands, as before.
Rollback: unset `RBE_WORKER_ENV_GRACE` in beads (strict again at once), and
set `NLPOOL_GRACE_WORKFLOW` empty on rbe-west (no previous-pin workers).
With neither, records go on being published and nothing reads them.

### Bumping the rbe-worker pin

The worker code the pools run (`blacksmith-worker.sh`, `worker-env`, the
farm half of `worker-env-drift` and the `rbe-action-*` launcher) lives in
[`gastownhall/rbe-worker`](https://github.com/gastownhall/rbe-worker)
under `worker/`, with its own tests. gascity keeps no copy. Its pool and
canary workflows (`rbe-worker-pool.yml`, `rbe-fork-pool.yml`,
`rbe-worker-legacy.yml`, `rbe-worker-env-canary.yml`) are shims: each job fetches the commit named in
`.github/actions/rbe-worker/pin` anonymously, from `refs/heads/main` only,
verifies that the commit is in main's history, and runs `worker/` from it.
gascity keeps only the product side of the contract: `go.mod`,
`platforms/BUILD.bazel`'s pin, the manifest `tools/rbe/worker-env.txt`, the
client half of `tools/rbe/worker-env-drift` (`pin` and `preflight`, run by
`bazel.yml`, `review-formulas.yml` and `.githooks/lib/push-suite.sh`), and
`tools/rbe/cache-zstd-probe.sh`. A change to the worker lands in
rbe-worker first and reaches gascity's pools only through a pin bump.

`pin` names the rbe-worker commit (not to be confused with the worker-env
manifest pin above). Bumping it is a one-line PR titled
`chore(rbe): bump rbe-worker to <sha8> (<subject>)`:

1. Merge the change into rbe-worker's main.

   Canary it on real pool VMs before the bump, by hand: a dispatch by
   any App or bot (`*[bot]`, the pool scalers' `bazel-allocator[bot]`
   included) with the input is refused. Two limits:
   - A commit that changes what the worker measures (`worker-env`) cannot
     be canaried this way: the canary skips the drift jobs (a drift issue
     would cap both pools for the pin and fail remote-mode PRs), so its
     worker serves only actions that send no worker-env. Re-pin the host in
     the bump PR instead (step 3).
   - A hand dispatch of the fork pool bypasses rbe-west's fork off switch
     (`/etc/rbe-fork/enabled` on the core, which the fork scaler obeys):
     check that it is on before a fork canary, and do not run one while the
     fork edge is off on purpose.

   Dispatch a pool workflow on main with the new commit as `rbe_worker_sha`:

   ```
   gh workflow run rbe-worker-pool.yml -R gastownhall/gascity -f rbe_worker_sha=<sha> -f idle_minutes=10 -f max_minutes=30
   gh workflow run rbe-fork-pool.yml -R gastownhall/gascity -f rbe_worker_sha=<sha> -f idle_minutes=10 -f max_minutes=30
   ```

   The run is named `(canary, idle Nm) rbe-worker <sha>`, and its
   `max_minutes` is capped at 60. The scalers' breaker ignores it (it counts
   `bazel-allocator[bot]`'s runs alone). Their pool size counts it like any
   unfinished run (max workers, the floor, booting, the drift cap, the fork
   daily budget): one worker more, harmless.
   The fetch takes the commit only if it is on rbe-worker main's first-parent
   line and descends from the pin. Before any of its code runs, H5
   (`h5.sh pin..sha`) checks every commit in between is signed, merged and
   verified. A canary worker serves real actions like any other. Look for
   `isolation: probe`, `worker ... started` and `rbe-first-exec: ... actions=N`
   with N above 0, and for no `isolation:` failure. Empty `rbe_worker_sha`
   (the default) is the pin.
2. Change the 40-hex sha in `.github/actions/rbe-worker/pin` to the new
   commit. Use rbe-worker's `bin/bump-summary OLD NEW` output as the PR
   body: the compare URL, the commit list, and whether the bump touches the
   measurement, isolation or microVM files.
3. If the bump changes what the worker measures, re-pin the worker host in
   the same PR ("Re-pinning the RBE worker host" above); beads follows on
   its own.
4. Open the PR and merge it once `worker-host` is green. The canary runs
   on the merge, and new pool runs pick the pin up at their next dispatch.
   Workers already running keep their revision until they retire.

`bazel.yml`'s `worker-host` job checks the bump before it lands, in this
order. It fetches the PR's pinned commit anonymously (no secret,
`refs/heads/main` only). H5 then walks every commit between the default
branch's pin and the PR's: each one must be a GitHub-verified, signed
commit, authored by `web-flow` (GitHub's merge-button identity), with an
associated pull request merged into `rbe-worker`'s main. Because the pin
moved, the job then measures this Blacksmith host against the PR's
manifest. Last, it runs the new commit's `cmd/product-check` against this
checkout. A direct push to `rbe-worker`
main, however it's signed, fails this check: only a squash-merged PR
reaches it. A rollback (a new pin that is not a descendant of the old one)
warns instead of failing, so reverting a bad rbe-worker commit isn't
blocked on rewriting its own history. To roll the pools back, revert the
bump PR.

The range check is dormant on a PR that doesn't move the pin: H5 has
nothing to walk. Every `worker-host` run still fetches the pin and runs
its `cmd/product-check`, which is stdlib-only and quick. It measures only
when the change touches the worker host. product-check is skipped if H5 or
the fetch failed, and still runs if the measurement failed.

### Setup download mirror (RBE_DIST_MIRROR)

Each pool VM downloads three pinned artifacts in setup: NativeLink, Go and
dolt. rbe-worker's `worker/rbe-fetch` retries each download. If the
repository variable `RBE_DIST_MIRROR` (the fork pool: `RBE_FORK_DIST_MIRROR`)
is `https://rbe-warm.ops.gascity.com/dist`, it tries the copy on rbe-west's
warm bucket first (infra `nativelink-cas/west` README, "Pinned setup
downloads on R2"). The copy is transport only: every file is checked against
the sha256 pinned in the rbe-worker tree, and a miss or mismatch falls back
to upstream. The pool workflows pass the variable to their measure and
worker steps, `rbe-worker-legacy.yml` does the same, and
`rbe-worker-env-canary.yml` passes it to its measure step. Unset, every
download comes from upstream, still retried. Before a pin bump that moves
NativeLink, Go (`go.mod`) or dolt, the core's `rbe-dist-publish.sh` puts the
new artifact on the mirror; until it does, workers fall back to upstream.
Each VM prints one `rbe-fetch:` line per artifact (`source=mirror|upstream`,
`mirror=hit|off|miss|bad-sha256`). To roll back, unset the variable.

### The hot tier's B3 pre-check (rbe-fork-pool.yml hot_precheck_digest)

Before the fork pool reads big blobs from rbe-west's R2 hot tier
(`RBE_FORK_HOT_URL`; infra `nativelink-cas/west` README "Hot blobs on R2"),
the edge is checked once from a Blacksmith runner: the WAF admits
Blacksmith alone, and the promotion needs the fork worker certificate. By
hand, on main:

```
gh workflow run rbe-fork-pool.yml -R gastownhall/gascity -f hot_precheck_digest=<64-hex sha256>-<size>
```

The digest is a blob of 64 MiB or more that the fork tier holds (rbe-west's
`fork-big` or `cas-big`) and that R2 does not hold yet: the check aborts on
one already promoted. The run (named `hot-precheck`) starts no worker and no
drift job. It runs infra's `rbe-hot-precheck.sh`, vendored in
`.github/rbe-hot/` with its sha256 (infra is private; the job checks the
sha256 first) and one fix infra does not have yet: the decode check also
fails when zstd rejects the stream. The fork worker certificate is in 0600
files for that one step, and the job fails unless the script prints
`precheck: ok`. The promotion is real: one PUT of about a quarter of the
blob's size. A dispatch by any `*[bot]`, or together with `rbe_worker_sha`,
is refused. Two cautions before you dispatch it:

- The fork scaler counts the run in its pool size like any unfinished run,
  and for its first 3 minutes also as a booting worker, one that never
  registers: for those minutes it can dispatch one worker fewer for a fork
  queue. Run the pre-check while the fork queue is quiet.
- rbe-west's fork off switch (`/etc/rbe-fork/enabled`, which the fork scaler
  obeys) does not stop a hand dispatch, but the promotion goes through the
  fork edge's `:8444`, which the switch closes: while the edge is dark the
  pre-check fails, and nothing is promoted.

A new infra version of the script: copy it, keep the decode fix until infra
has it (the test's decode cases fail without it), update
`rbe-hot-precheck.sha256`, and update the two constants in
`scripts/rbe_fork_pool_test.go`.

## The outcome: protected PR feedback in under five minutes

The developer-visible service-level objective is p95 **under five minutes**
from GitHub Actions PR-workflow creation until the required automated `CI`
summary reaches a terminal conclusion. Compare the latest 20 non-superseded
full-union runs on the same runner-policy cohort; include failed and timed-out
attempts, and exclude only obsolete-SHA concurrency cancellations. Queueing is
part of the developer-visible metric and is also reported separately. The
execution sub-budget, from the first required job entering `in_progress` until
`CI / required` completes, is p95 at most 4m30s. Current telemetry does not yet
enforce this SLO; `ga-80po0c.4` owns that gap.

The budget changes where a proof runs, never whether an important risk is
proved:

- Required PR lanes should contain fast, deterministic proofs plus the
  relevant real boundaries. Current integration routing is coarse and the
  dashboard job is unconditional; treat that as optimization debt, not the
  desired endpoint.
- Broader real-provider and full-composition proofs run on `main` when they
  cannot fit the PR budget.
- Credentialed, live-inference, cloud, and soak journeys belong in scheduled
  or explicit profile lanes. The full live-inference profile matrix is
  currently local-only; do not claim nightly coverage for it.

A slow PR test may move to a later lane only after lower layers own its branch
and error-detail matrix. The later lane must retain any unique real-composition
risk. Moving a test without that ownership map is deleting quality, not
improving feedback.

## The authoring rule: one risk, one smallest owning proof

Start with a single sentence describing the regression the test must catch.
Then put that assertion at the smallest layer that can fail for the intended
reason. A higher layer may prove wiring across a boundary, but it must not
repeat the lower layer's branch matrix.

Classify the observable promise first:

1. **Behavior promised by a provider interface?** Add the case once to its
   shared conformance suite and run that suite against every production
   implementation with distinct behavior and every reusable fast substitute.
2. **Implementation-only decision or domain transition?** Write a unit test
   next to the code.
3. **User-visible CLI parsing, output, or exit status?** Use testscript with
   fast providers.
4. **Ordering or argument plumbing between components?** Write one focused
   coordination test with recording collaborators.
5. **Real process, protocol, filesystem, database, browser, or provider
   composition?** Keep one integration or end-to-end proof for that boundary.
6. **Documentation-to-code agreement?** Put the invariant in `test/docsync`.

The question is not “where can this test be made to pass?” It is “which layer
uniquely owns this risk?” Search for an existing owner before adding a test. If
one exists, strengthen or parameterize it instead of creating another journey.
Conformance is a reusable testing pattern rather than a sixth execution tier:
one contract suite is intentionally executed against multiple implementations.

### RED, GREEN, refactor, measure

Every behavior change and bug fix follows this loop:

1. **RED:** add the smallest owning test and observe it fail for the intended
   reason. For a bug, reproduce the reported failure before changing code.
2. **GREEN:** make the narrowest production change that satisfies the test.
3. **Refactor:** improve names and boundaries, remove duplicate assertions,
   and replace expensive collaborators with proved substitutes.
   A behavior-neutral migration records a PR-description table from every
   retired assertion to its new owner and retained real-boundary proof. Before
   commit, delegate independent reviews of semantic parity, speed/resource
   policy, and repository accuracy/enforceability.
4. **Measure:** repeat the focused test and run the affected shard. Record
   before/after wall time when adding, moving, or materially changing tests.
5. **Verify the boundary:** run the focused owner plus the relevant
   conformance, coordination, or integration owner.

Never write the large end-to-end test first merely because the production code
has no seam. Refactor the code so the policy can be exercised directly, then
retain the smallest real-boundary proof that demonstrates the wiring.

## Design production code for fast proofs

Core logic receives dependencies; outer constructors choose production
implementations. Prefer an existing provider port. For one isolated side
effect, inject a function value. Introduce a new interface only when it is a
stable domain boundary **and** has at least two real implementations,
consistent with Gas City's no-premature-abstraction rule.

| Source of nondeterminism | Fast seam | Keep real coverage for |
|---|---|---|
| Bead or domain persistence | `beads.Store`, usually `beads.MemStore` in consumer tests | Store conformance and provider lifecycle |
| Wall-time/deadline decisions | Injected clock, including `clock.Fake` | The real-clock adapter, not every consumer |
| Timers, sleeps, scheduling, backoff | Injected timer/sleeper/scheduler or `testing/synctest` | The timer adapter, not every consumer |
| Asynchronous completion | Channel, callback, event watcher, or notifier | One public protocol/event-stream composition |
| Subprocess execution | Narrow executor function/interface with scripted results | Argument-to-real-binary compatibility |
| Generated IDs or randomness | Injected generator with deterministic values | Format/entropy adapter contract |
| Filesystem operations | `fsys.FS`, normally `fsys.Fake` for consumer logic | `fsys.OSFS` conformance and OS-specific semantics |

Environment variables, current working directory, global clocks, package-level
mutable state, and executable discovery belong at composition edges. Unit tests
must not need them to steer domain behavior. Use `t.TempDir()` when the real
filesystem is itself relevant; otherwise prefer `fsys.Fake`.

## Choose meaningful failure edges, not Cartesian products

Test each distinct obligation at its owner. For a typical operation, consider
only the applicable boundaries:

- invalid input or an absent required value;
- collaborator unavailable before any side effect;
- partial success requiring rollback, idempotency, or recovery;
- cancellation or deadline propagation;
- a concurrency conflict or lost-update boundary;
- serialization or protocol incompatibility;
- restart/reconnect behavior at a real provider lifecycle boundary.

Equivalence classes beat exhaustive combinations. If five commands use the
same store port, test the shared store failures in conformance, each command's
distinct response in a unit test, and one command-to-real-store composition.
Do not multiply every command by every provider by every error. Add another
combination only when it represents a different contract. An escaped
regression must first populate the missing equivalence class at the smallest
owner; retain its high-level reproduction only when the defect uniquely
depends on that composition.

## Asynchronous tests wait for facts, not elapsed time

New or modified tests must not use `time.Sleep` to wait for work to “probably”
finish, and must not add open-coded polling loops. Instead:

- expose a completion/error notification and select on it with a context;
- capture the event cursor and subscribe before triggering work, then correlate
  terminal success or failure by request/resource ID, close the subscription,
  and reread durable state;
- use a fake clock or `testing/synctest` for timers, retries, and backoff;
- use a barrier/channel to prove a goroutine reached a state before releasing
  it; and
- assert the terminal state immediately after the notification.

Polling is allowed only at a true black-box boundary that exposes no completion
signal and where adding one would change the public contract. Such polling must
use a shared helper with a context-aware ticker or bounded backoff, fail with
the last observed state, and have one named boundary owner. Busy loops and a
fixed sleep before the helper are forbidden. The deadline rule below supplies
safety timeouts; those deadlines must not determine the normal test duration.

### A fixture that picks a port holds it

Remote Bazel executors share one loopback port space, so a number picked by
bind-and-close can be handed to another action's `bind(0)` before the fixture
binds it. In `cmd/gc`, a fixture that needs a port number before its child or
server binds it takes it from `holdLoopbackPort`, `reserveRandomTCPPort` or
`listenOnRandomPort`, which keep the number held until `t.Cleanup` (on Linux,
bound on `127.0.0.1` and `[::1]` with `SO_REUSEADDR`, so the fixture's own
SO_REUSEADDR bind still succeeds). Do not close a picked port and re-bind it by
number. A fixture that starts a python listener child reports a failed start
through `listenerChildFailure`, which carries the child's exit status and
stderr. `pidutil.ListenerPID` returns the first holder it finds and does not
distinguish address families, so a foreign `[::1]:P` listener can answer for a
`127.0.0.1:P` lookup; the held twin keeps a fixture's own number off that path.

## Test doubles and conformance are one contract

A fast substitute is trustworthy only when it is held to the same observable
contract as production. When a provider method or invariant changes:

1. change the shared conformance suite first;
2. run it against every behaviorally distinct production implementation or
   composition for that port;
3. run it against every reusable fast substitute; and
4. keep implementation-specific tests only for behavior outside the shared
   contract.

Thin aliases that add no state, transformation, or behavior may use a focused
exact-constructor wiring proof instead of repeating the full suite. The checked
runtime ledger remains authoritative for runtime compositions.

Skips do not count as conformance. A temporary incompatibility must be recorded
as an explicit waiver with a tracking-bead owner, reason, replacement proof,
and expiry. Constructor wrappers and provider compositions need coverage for the
actual production path; proving a nearby raw implementation is not
enough.

Fakes need only model observable contract behavior used by consumers. They do
not simulate implementation internals. Add recording only when call order or
arguments are themselves the contract; a stateful fake is not automatically a
spy.

## Keep the critical end-to-end portfolio deliberately small

An end-to-end test is admitted only when all of these are true:

- it protects a high-value user journey or high-blast-radius recovery path;
- the risk exists only when multiple real boundaries are composed;
- lower layers already own the branch and error-detail matrix;
- its assertions use stable public outcomes rather than internal timing;
- it has hermetic setup, targeted cleanup, actionable diagnostics, and a named
  owner; and
- its lane and measured duration fit the cadence above.

Each major effort must point to an existing critical journey or add the one
missing composition proof. It does not receive a new E2E for every acceptance
criterion. Before admitting an E2E, list the lower-layer owners it relies on
and the unique cross-boundary failure it catches. When two journeys catch the
same regression, keep the clearer and faster one.

Record the journey, unique risk, lower-layer owners, path triggers, lane,
budget, diagnostics, and owner in the checked E2E/provider manifest owned by
`ga-80po0c.6`. Until that manifest lands, put the same fields in the PR
description. On-demand coverage does not count as a release proof without a
freshness gate for the exact release SHA.

## Flakes are defects

A deterministic product-test failure may not be retried into green on the same
tested SHA. Repetition is useful for diagnosis, but a required gate must retain
the worst product-test status across attempts. A pre-test runner/service outage
may be retried only when classified with attached infrastructure evidence; it
is reported separately. A code change produces a new SHA and a new result. The
failure has one tracking-bead owner until fixed.

Quarantine is forbidden until a checked ledger exists. Any future quarantine
must include a tracking-bead owner, captured failure evidence, nonblocking
still-failing lane, replacement coverage, and expiry that fails CI;
quarantined coverage cannot satisfy a required gate. Capability-based local
skips likewise require an equipped CI execution or an explicit waiver. Do not
weaken assertions, increase sleeps, or broaden retries to hide an unknown race.
Remove redundant tests; repair unique tests.

## Timing objectives and resource ratchets

Test performance claims require evidence. For a focused change, run the test
repeatedly with the result cache disabled (for example, the command below) and
time the relevant sharded target. This is focused diagnostic evidence, not an
authoritative p95; the history format requires twenty comparable successful
samples for an authoritative p95.

```bash
bazel test //<dir>:<leaf>_test --test_filter='^<TestName>$' --test_sharding_strategy=disabled --runs_per_test=10 --nocache_test_results
```

`--runs_per_test=10` runs ten separate actions, so Bazel reports their spread
(`Stats over 10 runs`). `--nocache_test_results` keeps a cached result from
standing in for a run, and `--test_sharding_strategy=disabled` keeps a sharded
target's empty shards out of those numbers. (`--test_arg=-test.count=10`
repeats the test inside one action instead, which yields one time.)

Compare like runner, OS, architecture, CPU count, cache condition, and suite
variant. A single warm-cache run is diagnostic, not a regression baseline.

No change may knowingly push the protected graph above its SLO. Once trusted
history and workflow telemetry are authoritative, checked per-profile
baselines must fail material regressions and lower after sustained
improvements; increases require an expiring waiver. Until then, include
before/after observations in the PR and treat the timing tools below as
shard-balancing evidence rather than enforcement.

The checked source-resource ledgers below are anti-growth ratchets for sleeps,
processes, listeners, environment mutation, and CWD mutation. Reductions lower
the checked baseline; new debt requires the same explicit, expiring policy
change as any other waiver.

## Waiver expiry clocks

Two checked ledgers carry dated waivers: the runtime provider ledger
(`internal/testutil/providerledger`) and the resource census
(`internal/testpolicy/resourcecensus`). Both are untagged, both land in the
unit-core job, and that job runs in `.githooks/pre-push`. A date passing is
therefore enough on its own to turn every Go-touching push in the fleet red with
no code change involved. That happened on 2026-08-12 and again on 2026-08-26,
and both times it was cleared by whoever happened to be blocked rather than by
the waiver's owner.

**One clock.** Every dated ledger asks `internal/testpolicy/waiverclock` and
never reads `time.Now()` itself. A ledger that computes its own answer is a
second policy, and a shared expiry date drifting between two ledgers is what two
policies look like from the outside.

**Structural defects are not on the clock.** A missing owner, a malformed or
absent date, an expiry parked past the horizon ceiling — none of these can
appear without a code change, so they are fatal in every mode and belong to
whoever wrote them. The clock governs one thing: a date that passed while the
code sat still.

**Mode ownership.** `GC_WAIVER_CLOCK` selects `grace` or `strict`. Grace is the
fleet mode: it is what pre-commit, pre-push, and PR CI run, and it is what an
unset environment gets, so a lane that scrubs its environment fails safe instead
of silently strict. Strict belongs only to scheduled lanes the owner is
answerable for — `scripts/waiver-clock-audit`, reached by the nightly
`waiver-clock` job and by the maintainer city's audit order. Do not wire strict
into pre-commit, pre-push, or any PR-blocking check. That is precisely the shape
of the two incidents above.

**The timeline.** A waiver warns from 14 days before its expiry, so its owner
hears about it while there is still time to land the proof. Past the expiry it
warns for another 14 days, naming its owner in every message. Past that it is
fatal in every mode, grace included. Twenty-eight days of runway, and then the
ratchet has its teeth back — grace bounds what a bystander pays for someone
else's missed date, it does not repeal the ratchet.

**Waivers do not become permanent through inaction.** A lapse has exactly two
resolutions: land the replacement proof and delete the row, or re-date it as an
explicit policy change citing the owner bead, reviewed like any other ledger
edit. Doing neither is bounded, not stable — it ends on the fleet-fatal day the
failure message prints.

**If the clock blocks you and you are not the owner.** The message names the
owner, the fleet-fatal day, and the `bd show` that gives you context; reproduce
it with `GC_WAIVER_CLOCK=strict`. Once a lapse is fleet-fatal, anyone may land
the re-date — as its own commit, citing the owner bead, updating the open
`source:waiver-clock-audit` alert. What is forbidden is folding the new date
silently into an unrelated change. That is how an expiry moves with no reviewer
seeing it, and it is how the last two rollovers got "fixed".

## Checked source-level resource ratchets

`test/test-resources.toml` is the checked P0.4 resource ledger, and
`test/test-resource-counts.toml` holds its counts. The ledger scans tracked
Go source through parsed syntax and import identity, while only `*_test.go`
files contribute resource occurrences. The raw audit and source-debt rows
freeze process, sleep, environment, CWD, slow-process, HTTP test-server, and
package-level `net` stream/packet listeners, `net.ListenConfig` listeners,
direct `syscall.Listen`, explicit listener-owning helper identities, and typed
or literal tmux dependency call/file totals.
Exact Medium rows name a repository-relative directory, package clause,
top-level runnable owner, and resource list. Small-debt rows apply those exact
owners without weakening the raw anti-growth ratchets.

The Go-owned `bootstrapPolicy` (`internal/testpolicy/resourcecensus/policy.go`)
pins every row's scope, resource, historical totals, owner, invariant,
resource owner, migration, and expiry. It stores no counts: the ceilings are
the per-file records of the generated `test/test-resource-counts.toml`, one
record per file and resource that a counted row governs. Ordinary source
growth fails against those records, and TOML-only normalization, relabeling, or
metadata edits fail against the policy before the live census is compared.

Changing `bootstrapPolicy` together with the TOML and generated table is an
explicit policy change that requires the same staged-diff council review as
other test-infrastructure changes. The guard makes ordinary drift visible; it
does not claim that self-modifying source can be cryptographically forbidden.

`[[reviewed_hermetic_body]]` rows record a narrower fact than a Small-test
classification: the exact untagged top-level test body and every statically
resolved receiverless helper in the same package contain none of the resource
identities cataloged below. A row is exact, code-owned, and stale-checked; it
cannot use a wildcard, silently move to another test, or claim an effective
Small size while package setup remains Medium. The checked call graph follows
direct helper calls and references used as local function aliases across Go
files in the same package, and terminates safely on cycles.

This is intentionally not a universal hermeticity proof. Cross-package calls,
method and interface dispatch, package-level callback indirection, and
resources absent from the catalog remain manual-review boundaries. In
particular, `TestPrepareWaitWakeState_ResolvesRigDependencyBeads` and
`TestDoSessionWake_PokesManagedControllerAfterStateChange` have reviewed
hermetic bodies but still run as Medium because `cmd/gc` owns a process-mutating
`TestMain`. `TestDoSessionWait_RegistersReadyWaitForRigDependency` has the same
reviewed-hermetic guarantee for the wait-registration use case.
`TestCmdSessionWait_AllowsRigDependencyBeads` remains the singular
CLI/config/file-store split-store composition proof for wait, while
`TestManagedBdRigProviderStoreRecoversAfterHardKillPortRebind` owns the real
managed-provider hard-kill/port-rebind boundary. Likewise,
`TestCmdSessionWake_PokesManagedControllerAndRequestsSuspendedStart` remains the
singular CLI/config/file-store/controller-socket composition proof for wake.
`TestDoMailInbox_RendersMessagesFromReader` owns inbox rendering through the
consumer's one-method reader port, while
`TestCmdMailInbox_NormalizesCanonicalManagedProviderEnvAndReadsInbox` remains
the singular CLI/mail/canonical-`GC_BEADS`/real-Dolt store-factory composition
proof. Full managed-city lifecycle and recovery stay with their focused
provider-store owners instead of being repeated by each command consumer. Body
review is not a reason to remove a retained boundary test.

`TestDockerSessionProtocol` owns fast Docker CLI mapping, injected failures,
and cleanup transitions through a strict `PATH`-injected executable.
`TestDockerSessionScript` (`//test/containerhost`, integration tier) is the
composition owner: it drives `scripts/gc-session-docker` through every
session operation against `test/containerhost`, an emulated container host
that runs each container as a tagged group of host processes with its own
`/run`, an image-defined `PATH` and the adapter's real in-container tmux. It
needs no Docker daemon, privileges or user namespaces, so it runs on every
rbe-west lane, fork lanes included. What it does not prove is Docker itself
(image builds, pulls, cgroups, namespaces).

The canonical identity is package directory plus package clause plus top-level
`Test`, `Benchmark`, `Fuzz`, or `TestMain` name. Nested function literals and
subtests retain that top-level lexical owner. Methods, wrong signatures, and
helper functions are not runnable owners; resources lexically inside helpers
remain Small debt even when a Medium test calls the helper. Likewise, a
`TestMain` row classifies inherited package setup but exempts only matching
calls inside `TestMain`, never sibling tests.

This bootstrap does **not** infer resources recursively through arbitrary
helper calls or claim a complete shared-resource inventory. P0.4c currently
covers the three `net/http/httptest` constructors that open loopback servers
and the exact package-level stream constructors `net.Listen`, `net.ListenTCP`,
and `net.ListenUnix`; packet constructors `net.ListenPacket`, `net.ListenUDP`,
`net.ListenIP`, `net.ListenUnixgram`, and `net.ListenMulticastUDP`;
`net.ListenConfig.Listen` and `ListenPacket` on lexically identified receivers;
and direct `syscall.Listen`. The tmux catalog recognizes canonical `test/tmuxtest`
namespace/lifecycle helpers, imported `internal/runtime/tmux` production
constructors, and literal `os/exec` tmux commands and probes. Its untagged
source census is owned by exact Medium `TestMain` rows; build-tagged calls
remain E1 Large inventory rather than being relabeled Medium. `NewSocketParentDir`, `HoldAliveSentinel`, and the PID-directory
helpers remain part of the separate shared-host resource tail. Direct
`syscall.Socket`/`Bind` setup calls remain outside this catalog.

The listener-helper catalog is an explicit function-identity proxy, not
recursive call-graph inference. It recognizes same-package calls to the
`cmd/gc` package `main` helpers `runSupervisor`, `startControllerSocket`,
`runController`, `registryBrowserLogin`,
`managedDoltPortAvailableForHost`, and `startNudgeWakeListener`; the
`test/dashport` package `dashport_test` helper `newHarness`; and same-package
or import-identified calls to `internal/runtime/runtimecapability.Run` and
`test/acceptance/helpers.WriteSupervisorConfig`. Same-package identity requires
the exact directory, package clause, receiverless function declaration, and
name; lexical shadows, same-named function values, wrong directories/packages,
and foreign imports do not count. Its untagged source and Small-debt census,
and the tagged calls that stay in E1 Large inventory with no Medium
exemption, are the records of `test/test-resource-counts.toml`.

`net.FileListener`/`FilePacketConn` descriptor duplication, method-backed
`acp.(*Provider).Start` and `subprocess.(*Provider).Start` listeners,
conditional `cliauth.Client.Login` and `supervisor.LoadConfig` listener paths,
Dolt, and other shared-host resources remain explicit follow-up catalogs. A
Medium resource may describe a helper-backed runtime
cost, but only syntax-owned calls in that exact runnable declaration
leave Small-debt accounting. The `ListenConfig` matcher uses lexical Go types
to follow same-file values, pointers, parameters, aliases, and typed factory
results rooted in the imported `net.ListenConfig` type; it does not load
cross-file package bodies or host toolchain export data.
The tmux helper match is an explicit dependency/namespace proxy; it does not
claim a recursive inventory of the helper's environment mutations. Function
aliases and wrappers, variable or absolute command names, `sh -c`, `exec.Cmd`
literals, `Guard` methods, and same-package bare constructors remain deliberate
manual-review boundaries. `ga-cp3hwi` owns the listener, tmux, Dolt, and
shared-host catalogs. E1
separately owns Large journey and provider entries.

The scanner recognizes direct calls to `os/exec.Command{,Context}` and
`time.Sleep`; package-level `net.Listen`, `ListenTCP`, `ListenUnix`,
`ListenPacket`, `ListenUDP`, `ListenIP`, `ListenUnixgram`, and
`ListenMulticastUDP`; `net.ListenConfig.Listen` and `ListenPacket` on identified
receivers; direct `syscall.Listen`;
`net/http/httptest.NewServer`,
`NewTLSServer`, and `NewUnstartedServer`; and `os.Setenv`, `os.Unsetenv`,
`os.Clearenv`, and `os.Chdir`. `Setenv` and `Chdir` on a `testing.T` or
`testing.TB` receiver are deliberately excluded: they restore the prior value
when the test ends, so they are not ambient environment or cwd debt. A receiver
identifier for those two methods that cannot be resolved lexically still fails
closed with a scan error rather than being silently skipped. For tmux it
recognizes `ConfigureProcessEnv`,
`KillAllTestSessions`, `NewGuard`, `NewGuardWithSocket`, and `RequireTmux` from
`test/tmuxtest`; `NewProvider`, `NewProviderWithConfig`,
`NewSeamBackedWithConfig`, `NewTmux`, and `NewTmuxWithConfig` from
`internal/runtime/tmux`; and literal `os/exec.Command("tmux", ...)`,
`CommandContext(ctx, "tmux", ...)`, and `LookPath("tmux")` calls. It also
recognizes the listener-helper identities listed above and the receiverless
`skipSlowCmdGCTest(*testing.T, string)` definition and its same-package calls.
An unresolved cross-file call counts only when that directory and package own
the canonical helper. Import, parameter, and same-file helper matches use
lexical object identity; top-level sibling declarations are indexed by
directory and package so cross-file shadows do not masquerade as resources.
Local shadows and wrong signatures do not count. Parenthesized call
expressions retain the same ownership.

Targeted dot imports of `net`, `os/exec`, `time`, `os`, `syscall`, `testing`,
`net/http/httptest`, `internal/runtime/runtimecapability`,
`internal/runtime/tmux`, `test/acceptance/helpers`, or `test/tmuxtest` are
rejected with file and import context because their resources cannot be
attributed safely; blank imports remain harmless.
Explicit constraints follow Go's leading-header
rules: a pre-package `//go:build` line is effective, while a legacy
`// +build` line must live in a leading `//` comment block separated from the
package clause by a blank line.
Misplaced and directive-like comments do not tag a file. An untagged scope
means the source file has neither an effective explicit constraint nor a
recognized `_GOOS`, `_GOARCH`, or `_GOOS_GOARCH` filename suffix. Implicit
filename constraints use the portion before the first dot, matching Go's
filename semantics. The code-owned platform set mirrors the Go standard
library's [`internal/syslist.KnownOS` and `KnownArch`](https://go.dev/src/internal/syslist/syslist.go):
the past, present, and future values Go owns for filename matching. Scanning
does not invoke the Go tool or network. The `cmd/gc+untagged` scope additionally
requires the source path to be beneath `cmd/gc/`.

Run the focused check with:

```bash
bazel test //internal/testpolicy/resourcecensus:resourcecensus_test --test_filter='^TestRepositoryLedgerMatchesCensusAndDocumentation$'
```

The historical regex totals remain visible as point-in-time audit evidence.
They can be higher because comments and strings matched, or because the needle
counted testing-receiver helpers such as `t.Setenv` and `t.Chdir` that the AST
census deliberately excludes — which is why the historical environment and cwd
needles now sit far above the live baselines. They can also be lower where the
old needle covered only one spelling and the AST census now recognizes the full
`os` families above. Historical `cmd/gc` needles also included
build-tagged files; the live `cmd/gc+untagged` ratchets do not.
`internal/bdflags/freshness_test.go` is integration-tagged because it invokes
the externally installed `bd` CLI; its process call remains visible in the
all-source audit while staying outside untagged and Small debt.

<!-- BEGIN CHECKED TEST RESOURCE LEDGER -->
| Ledger kind | Source scope | Resource baseline | Tracking owner | Invariant / resource owner | Migration | Expiry |
| --- | --- | --- | --- | --- | --- | --- |
| Audit baseline | all tracked test source | fixed_sleep | ga-cp3hwi | tracked test source totals remain visible as audit evidence; ga-cp3hwi owns this point-in-time source census | P0.4a | 2027-02-28 |
| Audit baseline | all tracked test source | listener_helper | ga-cp3hwi | all-source listener-helper call/file totals cannot drift without an explicit checked policy update; ga-cp3hwi owns this all-source audit; tagged calls stay Large and receive no Medium exemption | P0.4c-listener-helper | 2027-02-28 |
| Audit baseline | all tracked test source | subprocess | ga-cp3hwi | tracked test source totals remain visible as audit evidence; ga-cp3hwi owns this point-in-time source census | P0.4a | 2027-02-28 |
| Medium owner | `cmd/gc` package `main` | TestGcBeadsBdProviderOwnedLifecycleUsesBdBoundary: subprocess | ga-p9iuv.30 | the provider-owned script boundary proof is a checked Medium subprocess owner; the test executes the copied provider script only with a test-owned BD executable and verifies its lifecycle delegation without a host service | GC6011 | 2027-02-28 |
| Medium owner | `cmd/gc` package `main` | TestGcBeadsBdProviderOwnedRealLifecycleStopsOwnedProcesses: slow_process_gate, subprocess | ga-p9iuv.30 | the provider-owned BD lifecycle proof is a checked Medium process owner; the test runs the pinned real bd direct and proxied lifecycles under deadlines, records only provider-published identities, and stops its own scope before asserting those children are absent | GC6011 | 2027-02-28 |
| Medium owner | `cmd/gc` package `main` | TestGcBeadsBdReadyScopeLifecycleReadsItsPersistedTopology: subprocess | ga-p9iuv.30 | the ready-scope topology boundary proof is a checked Medium subprocess owner; the test executes the shipped provider script once per init shape with a test-owned BD executable and a scope built from files alone, so no Dolt, no bd and no host service are involved | GC6011 | 2027-02-28 |
| Medium owner | `cmd/gc` package `main` | TestMain: environment, tmux | ga-cp3hwi | cmd/gc TestMain is the checked package-level Medium owner for process environment and tmux namespace setup; only declared environment and tmux calls lexically inside TestMain leave Small debt | P0.4b/P0.4c-tmux | 2027-02-28 |
| Medium owner | `cmd/gc` package `main` | TestPassthroughEnvWithholdsControllerTokenFromChildProcess: subprocess | ga-cp3hwi | the controller-token withholding proof is a checked Medium subprocess owner; the one /bin/sh subprocess is confined to TestPassthroughEnvWithholdsControllerTokenFromChildProcess, which exists to read a credential back out of a real child process: the session env is an overlay, so only a real child can prove GC_CONTROLLER_TOKEN is absent rather than merely missing from a map | P0.4b | 2027-02-28 |
| Medium owner | `cmd/gc` package `main` | TestRuntimeLeaseCLIVsLegacyStart: subprocess | ga-cp3hwi | the CLI-vs-legacy runtime lease harness is a checked Medium subprocess owner; the CLI process is confined to TestRuntimeLeaseCLIVsLegacyStart, which re-execs the test binary as a gc session CLI starting a row through its Manager: the lease's flock and record must exclude a second process, so only a real one proves the controller's legacy start defers to it | P0.4b | 2027-02-28 |
| Medium owner | `internal/api/apierr` package `apierr` | TestEveryEmittedErrorCodeIsRegistered: subprocess | ga-cp3hwi | internal/api tracked-source error URN guard is a checked Medium owner; only the git ls-files call lexically inside TestEveryEmittedErrorCodeIsRegistered leaves Small debt | P0.4b | 2027-02-28 |
| Medium owner | `internal/doctor` package `doctor` | TestCustomTypesCheck_ServerBackedStoreIgnoresAmbientEndpoint: subprocess | ga-cp3hwi | doctor custom-types configured-store targeting regression proof is a checked Medium owner; the bd subprocess is confined to TestCustomTypesCheck_ServerBackedStoreIgnoresAmbientEndpoint, which runs two disposable loopback Dolt servers and proves ambient endpoint variables cannot redirect detection or repair | P0.4b | 2027-02-28 |
| Medium owner | `internal/doctor` package `doctor` | TestCustomTypesCheck_TableDrift: subprocess | ga-cp3hwi | doctor custom-types config-CSV-vs-table drift detect+heal proof is a checked Medium owner; the bd and dolt subprocesses are confined to TestCustomTypesCheck_TableDrift, which manufactures and heals real table drift against a throwaway store | P0.4b | 2027-02-28 |
| Medium owner | `internal/doctor` package `doctor` | TestCustomTypesCheck_TableDriftUsesTestOwnedDoltContext: subprocess | ga-cp3hwi | doctor custom-types test-owned-HOME dolt-isolation regression proof is a checked Medium owner; the bd subprocess is confined to TestCustomTypesCheck_TableDriftUsesTestOwnedDoltContext, which proves bd routes to an embedded, test-owned dolt store rather than a machine-level shared server | P0.4b | 2027-02-28 |
| Medium owner | `internal/hooks` package `hooks` | TestProviderPluginNodeSuite: subprocess | ga-cp3hwi | the embedded provider-plugin behavior proof is a checked Medium subprocess owner; the one node subprocess is confined to TestProviderPluginNodeSuite, which exists to run the embedded OpenCode and MiMo Code plugins under node against a GC_BIN fake gc: the plugins are JavaScript the provider loads, so only a real node run can prove the system-prompt shape and the once-per-turn drain they produce | P0.4b | 2027-02-28 |
| Medium owner | `internal/runtime/exec` package `exec` | TestMain: tmux | ga-cp3hwi | runtime exec TestMain is the checked Medium owner that confines the exec op's tmux clients to a private socket root; TestMain points the binary at a private TMUX_TMPDIR and drops TMUX/TMUX_PANE before any test runs, so the tmux commands the exec provider sends over a host-run exec op never reach the developer's tmux server; TestExecOpTmuxClientsCannotReachTheHostServer guards it | P0.4c-tmux | 2027-02-28 |
| Medium owner | `internal/runtime/herdr` package `herdr` | TestServerAliveDetectsLiveServer: net_listen | ga-cp3hwi | herdr live-server liveness regression is a checked Medium stream-listener owner; the Unix stream listener is confined to TestServerAliveDetectsLiveServer and closed by test cleanup | P0.4c-listener | 2027-02-28 |
| Medium owner | `internal/runtime/herdr` package `herdr` | TestServerAliveRejectsStaleSocket: net_listen | ga-cp3hwi | herdr stale-socket liveness regression is a checked Medium stream-listener owner; the Unix stream listener is confined to TestServerAliveRejectsStaleSocket and closed before liveness detection | P0.4c-listener | 2027-02-28 |
| Medium owner | `internal/runtime/k8s` package `k8s` | TestCredCopyAndClaudeConfigDirShareOneValue: subprocess | ga-dwj6o3el | credential copy and the adapter config pin share one destination through the emitted shell; one lexical CommandContext executes the generated entrypoint with private fake tools and owned path remapping; cp only records its destination and base64/su stop before launcher writes, with no live Secret or inherited environment | retain the real shell expansion boundary across default, dynamic, explicit and numeric-user HOME shapes | 2027-02-28 |
| Medium owner | `internal/runtime/k8s` package `k8s` | TestDynamicUserWrapperPreservesCommand: subprocess | ga-cp3hwi | Kubernetes launch-command transport regression is a checked Medium subprocess owner; the /bin/sh executions are confined to TestDynamicUserWrapperPreservesCommand; test-owned su and tmux scripts receive a private PATH and temporary files, so a real shell verifies the decoded command reaches tmux as one argument | P0.4b | 2027-02-28 |
| Medium owner | `internal/runtime/k8s` package `k8s` | TestPodClaudeTrustBeforeLaunch: subprocess | ga-61pa5gih.6 | pod trust preparation is a checked Medium shell and provider-state composition owner; only TestPodClaudeTrustBeforeLaunch starts shells; test-owned provider and tmux doubles observe actual work directories in private HOME, config and mount paths, with no real provider or Kubernetes process | retained shell/provider-state boundary | 2027-02-28 |
| Medium owner | `internal/runtime/tmux` package `tmux` | TestMain: environment, tmux | ga-cp3hwi | runtime tmux TestMain is the checked Medium owner for isolated tmux process and socket cleanup; only declared environment and tmux calls lexically inside TestMain leave Small debt | P0.4c-tmux | 2027-02-28 |
| Medium owner | `internal/session/sessiontest` package `sessiontest_test` | TestNoCityRefusalWithoutTheGateExits: subprocess | ga-cp3hwi | the no-city gate's unarmed self-test is a checked Medium subprocess owner; the probe process is confined to TestNoCityRefusalWithoutTheGateExits, which re-execs the test binary on its own probe: a refusal in a binary that does not run the gate exits that binary, so only a real child run shows it failing before its test can pass | P0.4b | 2027-02-28 |
| Medium owner | `internal/session` package `session` | TestNoCityGateFailsTheRun: subprocess | ga-cp3hwi | the no-city gate's self-test is a checked Medium subprocess owner; the probe processes are confined to TestNoCityGateFailsTheRun, which re-execs the test binary on its own probe: the gate decides the exit code of a whole test binary after its last test, so only a real child run shows an undeclared refusal failing a run whose tests all pass | P0.4b | 2027-02-28 |
| Medium owner | `internal/session` package `session` | TestRuntimeLeaseCrossProcess: subprocess | ga-cp3hwi | the runtime lease cross-process harness is a checked Medium subprocess owner; the role processes are confined to TestRuntimeLeaseCrossProcess, which re-execs the test binary to prove the lease across real processes: a flock dies with its process, so only a killed process proves crash release, and the store record must fence a second process that shares nothing but the store | P0.4b | 2027-02-28 |
| Medium owner | `internal/workrecord` package `workrecord` | TestCommitReachableOnBranch: subprocess | ga-cp3hwi | the ADR-0009 commit-reachability oracle is a checked Medium subprocess owner; the git processes are confined to TestCommitReachableOnBranch, which exists to ask a real repository whether a commit is an ancestor of a branch: CommitReachableOnBranch is that git invocation, so a fake oracle would only prove itself | P0.4b | 2027-02-28 |
| Medium owner | `scripts` package `scripts_test` | TestAddTestenvImportSkipsNestedGitWorktrees: subprocess | ga-t00ejy | the nested-git-worktree walk-skip regression proof is a checked Medium subprocess owner; the one go run subprocess is confined to TestAddTestenvImportSkipsNestedGitWorktrees, which exists to exercise add-testenv-import.go end to end: the script is package main, so only a real subprocess run can prove its directory walk skips linked git worktrees | P0.4b | 2027-02-28 |
| Medium owner | `scripts` package `scripts_test` | TestBazelLaneWorkerEnvStepStaleBase: subprocess | ga-cp3hwi | the bazel lane worker-env stale-base proof is a checked Medium subprocess owner; the git and bash subprocesses are confined to TestBazelLaneWorkerEnvStepStaleBase (ga-s9mdfm), which exists to run bazel.yml's lane worker-env preflight step itself against a scratch git origin whose main re-pins after the run chose its base (a stale base, a moved pin, a re-pinning PR, a lane that is not remote, no base-sha): the step is git plumbing feeding tools/rbe/worker-env-drift, so only real git and a real shell can prove a stale base fails a remote lane instead of skipping bazel green | P0.4b | 2027-02-28 |
| Medium owner | `scripts` package `scripts_test` | TestBazelNightlyFreshDecision: subprocess | ga-cp3hwi | the nightly fresh-on-drift decision proof is a checked Medium subprocess owner; the bash subprocess per case is confined to TestBazelNightlyFreshDecision, which exists to run bazel-nightly.yml's decide step script against a PATH-injected stub gh (shadow mode, a covered week, a new fingerprint, a key prefix, a PR-scoped cache entry, a dispatch, no canary run, a malformed fingerprint): the decision is shell and gh, so only a real shell run can prove when the nightly re-executes every test and that it fails open to fresh | P0.4b | 2027-02-28 |
| Medium owner | `scripts` package `scripts_test` | TestCacheProbes: http_test_server | ga-cp3hwi | the anonymous-cache probes' behavior proof is a checked Medium HTTP test server owner; the loopback TLS HTTP/2 servers are confined to TestCacheProbes, whose one stand-in rbe-cache runs tools/rbe/cache-zstd-probe.sh (zstd advertised or not) and tools/rbe/cache-rrc-probe.sh (an answer or none, the action cache's and the CAS's NOT_FOUND or not, the kill switch off) through gRPC and HTTP errors, malformed answers and timeouts: the probes are curl's HTTP/2 and gRPC trailers, so only a real server can prove when fork-cache asks for zstd and when fork-cache lanes read the remote repo contents cache | P0.4b | 2027-02-28 |
| Medium owner | `scripts` package `scripts_test` | TestDockerSessionProtocol: subprocess | ga-cp3hwi | Docker session adapter protocol proof is a checked Medium owner; the one adapter subprocess is confined to TestDockerSessionProtocol and Docker itself is a strict PATH-injected fake | W6 | 2027-02-28 |
| Medium owner | `scripts` package `scripts_test` | TestFreshMergeActionBehaviour: subprocess | ga-cp3hwi | the fresh-merge composite action's behavior proof is a checked Medium subprocess owner; the git and bash subprocesses are confined to TestFreshMergeActionBehaviour, which exists to run .github/actions/fresh-merge's own bash script against a scratch git origin (clean merge, workflow skew, conflict, head already containing the tip, unfetchable base): the script is git plumbing, so only real git can prove what it merges and when it fails | P0.4b | 2027-02-28 |
| Medium owner | `scripts` package `scripts_test` | TestGoModDownloadRetryScriptRetriesTransientFailures: subprocess | ga-cp3hwi | the CI go mod download retry proof is a checked Medium subprocess owner; the one bash subprocess per case is confined to TestGoModDownloadRetryScriptRetriesTransientFailures, which exists to run .github/scripts/go-mod-download-retry.sh against a PATH-injected fake go: the retry loop and GOPROXY selection are shell, so only a real shell run can prove a transient proxy error is retried and a persistent one fails | P0.4b | 2027-02-28 |
| Medium owner | `scripts` package `scripts_test` | TestGoModVerifyCacheDetectsTamperedModules: subprocess | ga-cp3hwi | the CI Go module cache verification proof is a checked Medium subprocess owner; the go and bash subprocesses are confined to TestGoModVerifyCacheDetectsTamperedModules, which exists to run .github/scripts/go-mod-download-retry.sh and .github/scripts/go-mod-verify-cache.sh with the real go command against a file:// module proxy and an isolated module cache, then tamper with the cached zip: the claim under test is the go command's own trust of a cached .ziphash, so only the real go command can prove the verify step catches what it accepts | P0.4b | 2027-02-28 |
| Medium owner | `scripts` package `scripts_test` | TestMakeInstallOapiCodegenRetriesTransientGoInstallFailure: subprocess | ga-6hg5mi | the install-oapi-codegen retry proof is a checked Medium subprocess owner; the make subprocess is confined to TestMakeInstallOapiCodegenRetriesTransientGoInstallFailure, which exists to exercise the install-oapi-codegen recipe end to end: a Make recipe is shell, so only a real make run against a PATH-injected fake go can prove the retry and fail-closed paths | P0.4b | 2027-02-28 |
| Medium owner | `scripts` package `scripts_test` | TestProviderOverridesAndSuiteContractsCrossMakeIsolation: subprocess | ga-cp3hwi | Make/provider and suite-contract proof is a checked Medium owner; the six isolated Make invocations are confined to TestProviderOverridesAndSuiteContractsCrossMakeIsolation | P0.1 | 2027-02-28 |
| Medium owner | `scripts` package `scripts_test` | TestWindowsCompileJobDiscoversAllPackagesAndPropagatesFailures: subprocess | ga-c6388sbg | the checked-in Windows compile job selects complete module package sets and propagates compiler failures; one lexical CommandContext runs the actual job shell in an owned module fixture with a private recording Go CLI double, synthetic inputs, bounded execution and no compiler/network/credential access | retain the real shell selection and exit-status boundary; real Windows Actions proof remains separate | 2027-02-28 |
| Medium owner | `scripts` package `scripts_test` | TestWindowsRequiredAggregatesRejectNonSuccess: subprocess | ga-c6388sbg | the actual required aggregate scripts fail closed on every non-success Windows result; one lexical CommandContext executes each checked-in aggregate script with owned summary paths, synthetic NEEDS_JSON, a private environment and a bounded deadline; no live Actions or repository setting is changed | retain execution of the exact source aggregate rather than duplicating its decision algorithm | 2027-02-28 |
| Medium owner | `tools/nogo/nolinttest` package `nolinttest_test` | TestNolintNeverSuppressesStoreclass: subprocess | ga-cp3hwi | the storeclass nolint-suppression proof is a checked Medium subprocess owner; the nogo subprocess per case is confined to TestNolintNeverSuppressesStoreclass, which exists to run the Bazel-built nogo binary over a fixture under every nolint spelling and placement: nolint handling lives in rules_go's patched nogo driver, not in the storeclass analyzer, so only a real nogo run can prove that no directive suppresses a storeclass finding | P0.4b | 2027-02-28 |
| Small debt ratchet | `cmd/gc` untagged test source | cwd | ga-cp3hwi | untagged Small cmd/gc cwd call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; non-Medium lexical owners restore or eliminate every cwd mutation | D5/D6 | 2027-02-28 |
| Small debt ratchet | `cmd/gc` untagged test source | environment | ga-cp3hwi | untagged Small cmd/gc environment call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; non-Medium lexical owners restore or eliminate every process-environment mutation | D5/D6/E6 | 2027-02-28 |
| Small debt ratchet | `cmd/gc` untagged test source | slow_process_gate | ga-cp3hwi | untagged Small cmd/gc slow-process marker totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; each non-Medium marked caller retains an explicit process-suite migration owner | D5/D6/E6 | 2027-02-28 |
| Small debt ratchet | all untagged test source | fixed_sleep | ga-cp3hwi | untagged Small fixed-sleep call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; non-Medium lexical owners replace elapsed wall time with lifecycle signals | W1-W5 | 2027-02-28 |
| Small debt ratchet | all untagged test source | http_test_server | ga-cp3hwi | untagged Small HTTP test server call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; non-Medium lexical owners move server-backed tests to exact Medium ownership or replace the listener | P0.4c | 2027-02-28 |
| Small debt ratchet | all untagged test source | listener_helper | ga-cp3hwi | untagged Small listener-helper call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; non-Medium lexical owners replace helper-backed listeners or declare exact isolated ownership | P0.4c-listener-helper | 2027-02-28 |
| Small debt ratchet | all untagged test source | net_listen | ga-cp3hwi | untagged Small stream-listener call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; non-Medium lexical owners move stream-listener tests to exact Medium ownership or replace the listener | P0.4c-listener | 2027-02-28 |
| Small debt ratchet | all untagged test source | net_listen_config | ga-cp3hwi | untagged Small net.ListenConfig listener call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; non-Medium lexical owners move ListenConfig-backed tests to exact Medium ownership or replace the listener | P0.4c-listener | 2027-02-28 |
| Small debt ratchet | all untagged test source | net_listen_packet | ga-cp3hwi | untagged Small packet-listener call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; non-Medium lexical owners move packet-listener tests to exact Medium ownership or replace the listener | P0.4c-listener | 2027-02-28 |
| Small debt ratchet | all untagged test source | subprocess | ga-cp3hwi | untagged Small subprocess call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; non-Medium lexical owners remove or replace each process call site | D1/D2/D5/D6/E6 | 2027-02-28 |
| Small debt ratchet | all untagged test source | syscall_listen | ga-cp3hwi | untagged Small syscall.Listen call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; non-Medium lexical owners move syscall-backed listener tests to exact Medium ownership or replace the listener | P0.4c | 2027-02-28 |
| Small debt ratchet | all untagged test source | tmux | ga-cp3hwi | untagged Small tmux dependency call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; non-Medium lexical owners replace tmux with a fake executor or declare exact isolated ownership | P0.4c-tmux | 2027-02-28 |
| Source debt ratchet | `cmd/gc` untagged test source | cwd | ga-cp3hwi | untagged cmd/gc cwd call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; cmd/gc callers restore or eliminate every recognized cwd mutation | D5/D6 | 2027-02-28 |
| Source debt ratchet | `cmd/gc` untagged test source | environment | ga-cp3hwi | untagged cmd/gc environment call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; cmd/gc callers restore or eliminate every recognized process-environment mutation | D5/D6/E6 | 2027-02-28 |
| Source debt ratchet | `cmd/gc` untagged test source | slow_process_gate | ga-cp3hwi | untagged cmd/gc slow-process marker totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; the helper definition and every marked caller retain an explicit process-suite migration owner | D5/D6/E6 | 2027-02-28 |
| Source debt ratchet | all untagged test source | fixed_sleep | ga-cp3hwi | untagged fixed-sleep call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; each owning test replaces elapsed wall time with its lifecycle signal | W1-W5 | 2027-02-28 |
| Source debt ratchet | all untagged test source | http_test_server | ga-cp3hwi | untagged HTTP test server call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; each owning test closes its loopback server and removes duplicate server-backed coverage | P0.4c | 2027-02-28 |
| Source debt ratchet | all untagged test source | listener_helper | ga-cp3hwi | untagged listener-helper call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; each owning test replaces helper-backed listeners or moves the retained boundary to exact Medium ownership | P0.4c-listener-helper | 2027-02-28 |
| Source debt ratchet | all untagged test source | net_listen | ga-cp3hwi | untagged stream-listener call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; each owning test closes its stream listener and removes duplicate listener-backed coverage | P0.4c-listener | 2027-02-28 |
| Source debt ratchet | all untagged test source | net_listen_config | ga-cp3hwi | untagged net.ListenConfig listener call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; each owning test closes its configured listener and removes duplicate listener-backed coverage | P0.4c-listener | 2027-02-28 |
| Source debt ratchet | all untagged test source | net_listen_packet | ga-cp3hwi | untagged packet-listener call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; each owning test closes its packet listener and removes duplicate listener-backed coverage | P0.4c-listener | 2027-02-28 |
| Source debt ratchet | all untagged test source | subprocess | ga-cp3hwi | untagged subprocess call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; each process-owning test removes or replaces its source call site | D1/D2/D5/D6/E6 | 2027-02-28 |
| Source debt ratchet | all untagged test source | syscall_listen | ga-cp3hwi | untagged syscall.Listen call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; each owning test closes its listening file descriptor and removes duplicate listener-backed coverage | P0.4c | 2027-02-28 |
| Source debt ratchet | all untagged test source | tmux | ga-cp3hwi | untagged tmux dependency call/file totals cannot grow; reductions are banked by regenerating test/test-resource-counts.toml; each owning test confines tmux processes and sockets to its isolated namespace and cleanup | P0.4c-tmux | 2027-02-28 |
| Source debt ratchet | build_targets | test_target | ga-4ag4p2.1 | declared go-test invocation sites in tracked build-orchestration files (Makefile, CI workflow YAML) cannot grow without an explicit, reviewed baseline update; each new test target's author declares it via a baseline bump with real ownership fields — same contract as every other resource dimension (ga-hpcma0) | n/a — preventive dimension, not paying down inherited debt | 2027-02-28 |

| Reviewed hermetic body | Effective runnable size | Medium reason | Retained real composition owner |
| --- | --- | --- | --- |
| `cmd/gc` package `main` — TestDoMailInbox_RendersMessagesFromReader | medium | package TestMain mutates process state | `cmd/gc` package `main` — TestCmdMailInbox_NormalizesCanonicalManagedProviderEnvAndReadsInbox |
| `cmd/gc` package `main` — TestDoSessionWait_RegistersReadyWaitForRigDependency | medium | package TestMain mutates process state | `cmd/gc` package `main` — TestCmdSessionWait_AllowsRigDependencyBeads |
| `cmd/gc` package `main` — TestDoSessionWake_PokesManagedControllerAfterStateChange | medium | package TestMain mutates process state | `cmd/gc` package `main` — TestCmdSessionWake_PokesManagedControllerAndRequestsSuspendedStart |
| `cmd/gc` package `main` — TestPrepareWaitWakeState_ResolvesRigDependencyBeads | medium | package TestMain mutates process state | `cmd/gc` package `main` — TestCmdSessionWait_AllowsRigDependencyBeads |
<!-- END CHECKED TEST RESOURCE LEDGER -->

### Updating the resource census

The generated table above lists the policy rows and their owners but no counts.
The counts are in `test/test-resource-counts.toml`, a generated file of
`[[count]]` records (path, resource, calls, plus `medium` and `tagged` where
they apply). Never edit it by hand. When a test change moves a count, regenerate
the file from the repository root with:

```bash
GC_TEST_REPO_ROOT="$PWD" bazel run //internal/testpolicy/resourcecensus:resourcecensus_test -- -test.run='^TestRepositoryLedgerMatchesCensusAndDocumentation$' -update
```

`bazel run` executes the test binary on your machine, and `GC_TEST_REPO_ROOT`
points it at your checkout, so the rewrite lands there. `bazel test` cannot
regenerate: it runs the test in a sandbox, so adding `--test_arg=-update` to a
`bazel test` run passes and changes nothing in your checkout. A human working
offline can run the same generator with `go test`:

```bash
go test ./internal/testpolicy/resourcecensus -run '^TestRepositoryLedgerMatchesCensusAndDocumentation$' -update
```

`-update` checks the policy rows first, then rewrites the counts file and the
generated table above, and writes nothing when the bytes already match. It banks
growth as readily as shrinkage, by design: the diff of
`test/test-resource-counts.toml` is the review surface, and each changed line is
a ceiling change a reviewer can read. A reduction must be banked too, because a
stale file fails the census check.

Two branches that change different test files merge as plain text. Two
branches that change the same file's count conflict in the counts file, or fail
the census after the merge; both are resolved the same way. On a rebase or
merge conflict:

1. discard your edits to `bootstrapPolicy`, to the count fields of
   `test/test-resources.toml` and to the generated table, taking main's
   versions;
2. re-apply any `[[medium]]` or `[[reviewed_hermetic_body]]` row you added by
   hand, in both `policy.go` and `test/test-resources.toml`, keeping each list
   sorted by package directory, package name, then owner;
3. run the `-update` command above; and
4. commit `test/test-resource-counts.toml`. Never hand-merge it: take main's
   copy and regenerate.

A ledger that still carries a leftover per-row count from before policy version
3 fails to parse with a message naming the key. Delete the key and regenerate;
the count it held now lives in the counts file.

Every pull request gets a census growth report, produced by
`scripts/census-growth.go` from the base and head copies of the counts file and
`test/test-resources.toml` and written to the job summary (same-repo pull
requests also get one updatable comment). For each counted policy row it shows
the aggregate and Small calls and files before and after, then the changed
records, and labels a decrease matched by an equal increase of the same resource
elsewhere as moved. **GROWTH** means a figure increased or a record was added;
**POLICY-ROW** means any policy row was added, removed or changed, including
`expires` and `owner_bead`, which the counts do not cover. The workflow is
report-only: it never fails a run for growth and decides nothing. To make it blocking, add
`--enforce` to the command in `.github/workflows/census-growth.yml`; a maintainer
then clears a flagged pull request with the `ledger-growth-approved` label.

## Five test categories, clear boundaries

### 1. Unit tests (`*_test.go` next to the code)

Test what the CODE does. Internal behavior, edge cases, precise failure
injection. These are fast and run everywhere.

- Use `fsys.Fake` for consumer logic; use `t.TempDir()` when real filesystem
  semantics own the risk
- Use `require` for preconditions (fail immediately), `assert` for checks
- Construct exact broken states in Go — corrupt files, concurrent writes,
  duplicate IDs, missing directories
- No env vars for controlling behavior — pass dependencies directly
- Same package as the code under test (access to unexported functions)

```go
func TestFileStoreOpenCorruptedJSON(t *testing.T) {
    f := fsys.NewFake()
    f.Files["/city/.gc/beads.json"] = []byte("{not json!!!")

    _, err := beads.OpenFileStore(f, "/city/.gc/beads.json")
    require.Error(t, err)
    assert.ErrorContains(t, err, "opening file store")
}
```

When to use: corrupted data, concurrent writes, specific error types,
double-claim conflicts, rollback behavior, boundary conditions.

`make test` (`bazel test //...`), `make test-go` and `make test-cover`
follow this boundary strictly: they run the fast unit loop only, with
`GC_FAST_UNIT=1` gating slow `cmd/gc` process scenarios. Slow process-backed cases
such as managed Dolt recovery, real `bd` lifecycle, tutorial regression
scripts, and the large `gc-beads-bd` provider suite are routed out of the
default path so local `make check` and the CI unit lane stay focused on quick
feedback. If you need that full `cmd/gc` scenario coverage locally, run
`make test-cmd-gc-process`, or `bazel test --config=integration
//cmd/gc:gc_test`. In CI, the required non-short path is that target in
bazel.yml's gating integration-packages lane, for every PR, fork ones
included. The generic integration package
shards keep `GC_FAST_UNIT=1` for `cmd/gc` unless explicitly overridden,
so they exercise the fast package sweep without duplicating the slow
process-backed suite. If you need the heavier package
coverage sweep locally, use `make test-integration-packages-cover` or
`make test-integration-shards-cover`. As a result, `coverage.txt` is the
fast unit-only baseline; the integration contribution comes from the
shard-specific `coverage.integration-*.txt` profiles and their matching
Codecov flags.

### Cross-category runners, timing, and resource isolation

These are the Go-native runners: for offline work, hosts Bazel does not
serve, and the CI jobs that have not moved to Bazel yet. The gate is still
`bazel test` ("Building and testing" above). When you do run Go-native
sweeps, prefer the repo's sharded wrappers over raw `go test` commands. They use the same buckets as CI, run under a scrubbed environment,
and split single-package bottlenecks such as `cmd/gc` across multiple
processes.

Use these as the default entry points:

```bash
# Fast unit baseline, with cmd/gc split into shards.
make test-fast-parallel

# Full process-backed cmd/gc suite, sharded.
make test-cmd-gc-process-parallel

# Focused product-metrics testhook profile.
make test-productmetrics-testhook

# CI integration buckets, sharded.
make test-integration-shards-parallel

# Fast + process-backed cmd/gc + integration shards.
make test-local-full-parallel
```

By default, the local runners bound concurrency by both detected CPUs and
available memory, budgeting 4 GiB per job and capping automatic fan-out at 16.
If memory cannot be detected, they use three jobs. An explicit override always
wins:

```bash
LOCAL_TEST_JOBS=48 CMD_GC_PROCESS_TOTAL=12 make test-local-full-parallel
```

Both `go test` jobs in `make test-fast-parallel` — the `unit-core` package sweep
and the `cmd/gc` shards — share one 20m per-package budget. A package's wall
time under the fan-out is well above its runtime in isolation, so with Go's
built-in 10m default (which the unit sweep alone used to inherit) contention
panicked six packages with `test timed out after 10m0s` while they were still
working through their test lists. The unit sweep and the shards contend for the
same box, so they share one number rather than drifting onto two. The
integration shards keep `scripts/test-integration-shard`'s own 30m default, and
the `productmetrics-testhook` job scheduled by `full`/`cmd-gc-process` still
inherits Go's 10m. Raise it on a slow or heavily shared host:

```bash
GO_TEST_TIMEOUT=30m make test-fast-parallel
```

For one package, shard top-level Go tests directly:

```bash
GO_TEST_COUNT=1 GO_TEST_TIMEOUT=20m ./scripts/test-go-test-shard ./cmd/gc 1 6
GO_TEST_TAGS=acceptance_b GO_TEST_TIMEOUT=10m ./scripts/test-go-test-shard ./test/acceptance/tier_b 2 3
```

For integration buckets, use the named shard runner:

```bash
./scripts/test-integration-shard packages-cmd-gc-3-of-6
./scripts/test-integration-shard review-formulas-retries-1-of-2
./scripts/test-integration-shard rest-full-4-of-8
```

To force the process-backed `cmd/gc` tests through the package shard for
diagnostics, override the default explicitly:

```bash
GC_FAST_UNIT=0 ./scripts/test-integration-shard packages-cmd-gc-3-of-6
```

A focused package or a single failing test runs on its Bazel target with
`--test_filter` (AGENTS.md "Build and test"). Raw `go test` is a human's
offline shortcut, never the default for a full local sweep when a sharded
target exists.

The `productmetrics_testhook` profile has six named owners, including the
real CLI re-exec process contract. In CI it is the Bazel target
`//cmd/gc:gc_productmetrics_testhook_test` (gc_test built with the tag), in
bazel.yml's required unit lane. Its tagged
process owner is intentionally absent from ordinary untagged `cmd/gc` shard
enumeration. The serial `make test-cmd-gc-process` target runs the ordinary
suite and then this profile; `make test-cmd-gc-process-parallel` and
`make test-local-full-parallel` add one independent
`productmetrics-testhook` job beside the ordinary shards.
The existing macOS `mac-cmd-gc-process` matrix runs the same profile once on
shard 6 so the Darwin production composition remains covered without another
Mac runner.

#### Lint and vet (nogo)

Lint and vet run as [nogo](https://github.com/bazel-contrib/rules_go/blob/master/go/nogo.rst)
inside the Bazel build. `//tools/nogo` bundles `go vet`'s analyzer suite and
the linters `.golangci.yml` enables (errcheck, ineffassign, staticcheck,
unused, errorlint, misspell, gocritic, revive, unconvert, unparam) with
golangci-lint's default settings; `MODULE.bazel` registers it with
`go_sdk.nogo`. Every first-party Go compile is validated, so a finding fails
`bazel build`/`bazel test` wherever it runs, including bazel.yml's unit lane on
rbe-west. There is no changed-scope selection: the action cache re-analyzes
only packages whose inputs changed. `//nolint:<linter>` directives work as with
golangci-lint; staticcheck findings are suppressed by check name
(`//nolint:SA1019`).

| Target | What it runs |
| --- | --- |
| `make lint` (= `make vet`) | `bazel build --keep_going --output_groups=nogo_fix //...`: every package's nogo analysis, no linking. |
| `make lint-changed` | The same for the Bazel packages of changed Go files (`LINT_CHANGED_SCOPE=staged\|tracked\|worktree`); pre-commit uses `staged`. |
| `make lint-golangci`, `make vet-go` | golangci-lint and `go vet` outside Bazel, for the macOS quality job. The Linux nogo build does not compile darwin-only files; `//tools/darwincheck:darwin_check_test` ("Darwin compile and lint check" above) does, in the unit lane, so these two are the macOS job's own whole-tree pass. |

`tools/nogo/config.json` scopes the analyzers the way golangci-lint saw the
tree (no external repos, generated `_gen.go` files, testdata) and carries the
path/text exclusions from `.golangci.yml`; keep the two in step while the
macOS job still runs golangci-lint. `unused` and `unparam` report only from
compile units that include test files, because golangci-lint analyzes a tested
package together with its tests; see `tools/nogo/analyzers/internal/testunit`.

The analyzer modules in `tools/nogo/go.mod` equal what the golangci-lint
release pinned in the Makefile (`GOLANGCI_LINT_VERSION`) compiles in. The
bundle record `tools/nogo/golangci-lint-bundle.txt` lists those versions,
including gofumpt's, which `MODULE.bazel` pins. It is generated, never edited
by hand, and covers the pinned version only. `TestAnalyzerPinsMatchGolangciLintBundle`
(`tools/nogo/bundle_test.go`) reads the record, the Makefile, `go.mod` and
`MODULE.bazel` offline and fails on every disagreement, naming the file to
edit; there is no waiver list. When Renovate or a person bumps
`GOLANGCI_LINT_VERSION`, run `scripts/nogo-bundle-record.sh` to rewrite the
record and print the `go mod edit` and `MODULE.bazel` edits it implies, apply
them (then `go mod tidy` in `tools/nogo`), and fix what the newer analyzers
now report. A reviewer re-derives the record online with
`scripts/nogo-bundle-record.sh --check`. That script needs the network, so run
it by hand and never under `bazel test`.

`make test-ci-policy` runs the focused lint-placement and formatting-scope
contracts. A self-binding test in the CI policy package rejects any Makefile
change that removes this focused Go suite from the target.

#### Historical timing summaries

The opt-in timing artifacts produced by `scripts/go-test-observable` can be
aggregated offline across caller-curated successful `main` push runs:

```bash
go run ./scripts/test-timing-summary.go /path/to/downloaded-artifacts \
  >> "$GITHUB_STEP_SUMMARY"
```

Use the same strict parser to emit the versioned machine-readable history
snapshot:

```bash
go run ./scripts/test-timing-summary.go --format=json \
  /path/to/downloaded-artifacts > timing-history-v1.json
```

The summarizer recursively reads schema-v1 JSON artifacts, deduplicates
identical downloads, and rejects conflicting artifacts with the same workflow,
run, attempt, job, shard, and variant identity. It emits the ten slowest
top-level tests by observed p95 and the ten highest-variance top-level tests
for each comparable `(job, variant, runner label, OS, architecture, CPU count)`
profile. Ephemeral runner names do not split profiles. Package terminal rows
are shard totals rather than independently scheduled work, and nested subtests
are diagnostic until the shard manifest explicitly promotes them, so neither
is ranked. Statistics use successful durations only while retaining failure
and skip counts. Percentiles use the empirical nearest-rank method, variance
is population variance in seconds squared, and samples are not trimmed.

The JSON snapshot groups units by that same comparable profile and preserves
every successful observation with its exact artifact identity and tested SHA.
Profiles and units have canonical ordering. Observations compare the raw string
tuple `(workflow, run_id, run_attempt, job, shard_id, variant)` lexically, then
tested SHA and duration; run IDs and attempts are opaque strings, so `002`,
`10`, and `2` remain distinct and sort in that order. Identical artifact
downloads increment `duplicate_artifact_count` without duplicating samples.
Units that have only failed or skipped remain present with empty successful
observations and `null` statistics. `p75_authoritative` becomes true at five
successful samples and `p95_authoritative` at twenty. `last_success_sha` is the
SHA of the final successful observation in canonical artifact-identity order;
schema v1 has no trustworthy timestamp, so this field is deterministic but not
a claim about chronological recency.

Timing artifact schema v1 does not record the event, ref, or workflow
conclusion, so the tool
cannot prove protected-branch provenance. The caller must supply artifacts
from successful `main` push runs. The JSON snapshot is workflow-neutral input,
not a protected store or planner decision. An observed p75 with fewer than five
successful samples and p95 with fewer than twenty are diagnostic, not
planner-authoritative. The seven-day artifact retention window is not a
protected historical timing database, and this one-shot builder does not prune
observations. Renamed tests remain separate histories.

The storage-boundary mutation mode persists caller-authenticated cohorts
without merging report snapshots:

```bash
go run ./scripts/test-timing-summary.go \
  --update-history timing-history-db-v1.json \
  --run-envelope trusted-run-v1.json \
  --retain-runs 50 \
  --format=json \
  /path/to/this-run-artifacts > timing-history-v1.json
```

All three mutation flags are required together, and retention has no hidden
default. The versioned run envelope names the repository, event, ref, workflow,
run ID, run attempt, tested SHA, conclusion, and RFC3339 completion time. The
database stores each envelope and artifact once, then stores normalized
pass/fail/skip samples by artifact reference. Replaying identical artifacts is
therefore a byte-for-byte no-op; conflicting copies or envelope metadata fail
before the existing database changes. Retention removes whole oldest cohorts
by parsed completion time and recomputes snapshot statistics and the 5/20
authority thresholds from the retained evidence. Publication uses a synced
temporary sibling and atomic rename.

This command validates envelope shape and checks each timing artifact's
`workflow`, `run_id`, `run_attempt`, and `tested_sha` against it. It does not
authenticate who supplied the envelope, prove that the cohort contains every
expected shard, serialize multiple writers, publish `ci-metrics`, or make the
result planner-authoritative. Those are responsibilities of the later trusted
default-branch workflow. Until that workflow lands, use the database as
deterministic storage-boundary evidence only.

#### Local timing-plan dry runs

The local planner consumes the current runnable inventory, the canonical
schema-v1 timing snapshot above, and planner configuration without changing
the active shard topology:

```bash
go run ./scripts/test-timing-plan.go \
  --inventory runnable-inventory-v1.json \
  --history timing-history-v1.json \
  --config timing-plan-config-v1.json \
  > timing-plan-v1.json
```

Inventory and configuration are independently versioned. The minimal inventory
is `{"schema":1,"units":[{"unit_id":"package:TestName"}]}`. Configuration
schema v1 supplies one exact comparable profile, a shard count, a p95 cap, and
shared conservative fallback estimates for that suite/profile invocation. The
profile key is the complete `(job, variant, runner label, OS, architecture,
CPU count)` tuple; profiles are never merged or selected by a nearest-runner
heuristic. All three inputs reject missing or unsupported schemas, unknown
fields, trailing JSON values, and `null` where a contractual array is required.

The current inventory is the only authority for runnable membership. Every
inventory unit is assigned exactly once, and stale timing rows cannot add work.
An exact profile match contributes history. If the requested profile is absent,
the command still produces a complete static plan and records
`history_profile_status: "profile-missing"`; multiple copies of one comparable
profile are malformed and fail. Snapshot counts, identities, nullable
statistics, observations, and authority flags are validated before planning,
including rows for units no longer in the inventory.

History becomes planner-usable in two stages:

- Before five successful samples, p50, p75, and variance use the configured
  static fallback. At five samples, the empirical values become usable.
- Before twenty successful samples, p95 is
  `max(static_p95, 1.5 * selected_p75)`. At twenty samples, empirical p95
  becomes usable.

Units are sorted deterministically by descending p75, p95, variance, and p50,
then stable unit ID, and placed in the shortest p75 shard that remains within
the aggregate p95 cap. No unit is dropped: an individually oversized unit is
marked `p95-cap-exceeded`, while unavoidable aggregate overflow is marked
`shard-p95-cap-exceeded`. Equivalent shuffled inputs therefore emit identical
canonical JSON.

The output is explicitly marked `authority: "dry-run"`. This command reads only
the three named files and writes the plan to stdout. It does not read GitHub
state, authenticate protected provenance, write timing history, publish
`ci-metrics`, perform path gating or hysteresis, decide required lanes, or
activate workflow/shard execution. Those remain deferred to the trusted
control-plane workflow.

In timing artifact schema v1, `commit_sha` is the exact Git revision checked out and tested
(`GITHUB_SHA`). On `pull_request` runs, GitHub sets it to the synthetic merge
commit, not the contributor branch head. Consumers must not interpret it as
source/head identity. A future schema that needs both identities must add
distinct `tested_sha` and `source_sha` fields; schema v1 must not be
reinterpreted.

Tier A command acceptance and external-provider compatibility are separate
gates. `make test-acceptance` uses controlled subprocess and file providers; it
does not require inference or a `bd` executable. `make test-bd-cli-contract`
runs the four version-sensitive `bd` CLI contracts under the dedicated
`acceptance_bd_contract` build tag. CI applies that focused manifest to the
minimum-supported, current, and main-HEAD `bd` versions without repeating the
unrelated Tier A flows.

#### Beads topology tests (`GC_ACCEPTANCE_BD_BIN`, `GC_ACCEPTANCE_LEGACY_GC_BIN`)

Two groups of Tier A tests drive a real `bd` and a real `dolt` instead of the
hermetic providers: the `TestBeadsProxiedDefault*` tests, which prove the
proxied-local default (independent top-level tests, so the sharded Bazel lane
can spread them), and `TestBeadsInitTopologyMatrix`, which walks every
supported way to initialise a beads scope. Both skip typed when their tooling is absent, so the
default `make test-acceptance` run is unaffected.

| variable | selects | who needs it |
| --- | --- | --- |
| `GC_ACCEPTANCE_BD_BIN` | the `bd` binary under test; must have `--proxied-server`, so bd >= 1.3.0 | both tests, all shapes |
| `GC_ACCEPTANCE_LEGACY_GC_BIN` | a `gc` built before the scope-ownership journal | the matrix's legacy GC-managed shape only |
| `GC_ACCEPTANCE_TOPOLOGY_MATRIX` | opts a run in to the matrix; it is too slow for the Tier A smoke budget and skips without this | `TestBeadsInitTopologyMatrix` only |
| `GC_ACCEPTANCE_PERF` | turns the proxied-native `gc status --json` wall-clock line (0.5s target, gated at 3x) from a log line into an assertion; the nightly `Beads / proxied-native perf lane` job sets it, and `make test-acceptance` passes it through as `ACCEPTANCE_PERF` | `TestBeadsProxiedDefaultNativeLane` only |

`make test-beads-topology-matrix` sets the matrix opt-in and
`GC_REQUIRE_ACCEPTANCE_TOOLING=1` itself, so a missing `bd` or `dolt` fails the
target instead of turning it into a green no-op. Through the general
`make test-acceptance` seam you have to pass `ACCEPTANCE_TOPOLOGY_MATRIX=1`
yourself — `TEST_ENV` is `env -i`, so exporting the variable in your shell is
not enough.

In CI these rows run in Bazel's required acceptance lane
(`bazel test --config=acceptance //test/acceptance:acceptance_test
//test/acceptance:acceptance_solo_tests`). `test/acceptance/BUILD.bazel`
gives `acceptance_test` the pinned `bd` and `dolt` (first on `PATH`, so every
`dolt sql-server` the rows start is a loopback child of the test on the remote
worker), `GC_ACCEPTANCE_TOPOLOGY_MATRIX=1` and
`GC_REQUIRE_ACCEPTANCE_TOOLING=1`. The few rows that wait out minutes of real
Dolt lifecycle (the topology matrix's M1 and M5 shapes, the proxied idle
timeout, the two suspension-quiescence rows) are its `SOLO_TESTS`: each runs
alone in a target of its own, and `acceptance_test` skips them.

The same switch covers a row's own precondition. The lane runs
`TestProxiedNativeLifecycle` and `TestProxiedNativeSafety` under
`GC_REQUIRE_ACCEPTANCE_TOOLING=1`, and a row there whose precondition the
`bd` under test does not produce (a database with no ignored-lane row to
remove, a proxy record `bd` cleaned up after a SIGKILL) calls
`helpers.MissingPrecondition`, which skips locally and fails in the lane.
Those files never call `t.Skip` in a row;
`scripts/acceptance_run_selection_test.go` enforces it.

The legacy shape needs its own binary because no `gc init` on this tree can
produce it: every fresh scope is journaled provider-owned. Build one from a
commit that predates the journal and point the variable at it; without it that
one shape skips and the rest still run.

`dolt` has to be on `PATH`. The matrix runs eight shapes of real Dolt
lifecycle back to back, which takes about an hour, so give it a timeout:

```bash
GC_ACCEPTANCE_BD_BIN=/path/to/bd-1.3.0 \
GC_ACCEPTANCE_LEGACY_GC_BIN=/path/to/gc-pre-journal \
TMPDIR=/data/tmp make test-beads-topology-matrix
```

`make test-beads-topology-matrix` is `make test-acceptance` narrowed to that
test with a 90m timeout. To narrow further — one shape while iterating — use
the same seam directly:

```bash
GC_ACCEPTANCE_BD_BIN=... TMPDIR=/data/tmp make test-acceptance \
  ACCEPTANCE_TIMEOUT=20m \
  ACCEPTANCE_TOPOLOGY_MATRIX=1 \
  ACCEPTANCE_GO_TEST_FLAGS='-count=1 -v -run TestBeadsInitTopologyMatrix/M4'
```

Never point `TMPDIR` at tmpfs: these tests start real Dolt servers, and their
data directories have to survive on a real filesystem.

##### The legacy shapes' one init path

Both legacy fixtures — the matrix's M5 shape and AC-X — initialise through one
helper, `helpers.LegacyInitEnv`, which adds `BD_ALLOW_REMOTE_MIGRATE=1`: bd's
documented scripted/CI consent for its shared-store schema gate.

Without it the old-way `gc init` does not reliably complete. gc's bd pack
pre-creates the city's database and pre-seeds a metadata stub, so its `bd init`
takes the `--force`/`--reinit-local` arm against an existing empty database —
and **that arm bounds its schema migration at five seconds**. A full migration
takes about thirty seconds on a loaded box, so it stops partway and the next
open is refused by bd's own `#5920` gate with "This workspace was NOT created".
The bound is why the same binaries were green on an idle box: the whole
migration used to fit inside it. It reproduces without gc — `bd init --server`
against a fresh database takes ~30s and reaches the current schema,
`bd init --server --force` against an empty one is pinned at ~5.5s and does
not.

#### Observable test logs

`scripts/go-test-observable` runs `go test -json` and writes the raw JSON event
stream to a log, so a gate can read named `PASS` events after a green run and a
failure keeps its full output for diagnosis. This applies to the Go-native
wrapper and the `make` targets that call it (`make test-go`, `make test-mac`,
`make test-cmd-gc-process`); the Bazel test engine does not necessarily go
through it. The wrapper always prints `observable go test: log=<path>` on
stderr before running tests (housekeeping messages may come before it), so the
path of the log it wrote is always recorded.

The run's own output keeps every terminal result, so a CI job log is evidence
without the raw file. Before the tests start the wrapper prints one
`observable go test: identity: checkout_sha=<sha> run_id=<id> run_attempt=<n> job=<job> shard=<name>`
line. The SHA is `git rev-parse HEAD` of the checkout the tests run in, never
`OBSERVABLE_COMMIT_SHA`, because a dispatched run checks out an input head, not
the ref that started it; `unknown` means no checkout or no value. After the run
it prints one `observable go test: result: PASS|FAIL|SKIP <package> [<test>]`
line per terminal test, subtest and package event, short passes included, with
a `SKIP` never rendered as a `PASS`. The echoed `command=` line is cut at 4,096
characters, because `gh run view --log` stops at a very long line; `go test`
still receives the full arguments. The Mac lanes (`mac-unit`,
`mac-cmd-gc-process`) hand the run, attempt and job to the wrapper through
`EXTRA_TEST_ENV`, since `make`'s `env -i` allowlist drops the runner's
variables; `TestMacTestStepsCarryRunIdentityIntoTheWrapper` pins that.
`scripts/test-go-test-shard` runs plain `go test` unless it has a timing file
or `GO_TEST_RETAIN_RESULTS=1`, which the Mac shard step sets to get these
lines; `TestMacCmdGCJobStepsRetainNamedResultsWithoutTiming` runs the job's
`make` recipes to pin that.

Who owns the log decides who may delete it:

| Run | Log path | Owner | Lifetime |
|---|---|---|---|
| Default (no `OBSERVABLE_TEST_LOG`) | `${TMPDIR:-/var/tmp}/gascity-observable-logs-<uid>/gascity-<name>.jsonl.XXXXXX` | The wrapper | Pruned once older than 72 hours |
| `OBSERVABLE_TEST_LOG=<path>` | `<path>` | The caller | Never removed by the wrapper |

The default directory is private to the user: the wrapper creates it with mode
`0700`, tightens an existing one, and uses it only if it is a real directory
(not a symlink) owned by the current user. If it cannot establish that
directory it warns, writes the log directly under the scratch root, and prunes
nothing.

**The 72 hour floor.** A wrapper-owned log is kept at least 72 hours (4320
minutes) after its last write. This is the wrapper's own pruning policy; if
`TMPDIR` points at a directory with independent cleanup (such as a daily `/tmp`
sweep), that cleanup can remove logs sooner. Pruning is opportunistic: it runs at the start
of a later wrapper invocation, before the new log is allocated, and removes
only regular files directly inside the wrapper's own directory that are older
than the floor. It is not a scheduled job, so a log in an idle directory
stays until the next wrapper run, and nothing outside that directory is ever
touched. When it removes anything it prints
`observable go test: pruned <N> expired log(s) older than 72h from <dir>`. Every
housekeeping step is advisory: a failure is a warning and never changes the
exit status of `go test`.

**An explicit `OBSERVABLE_TEST_LOG` is caller-owned.** The wrapper deletes the
file once, at the start of that run, and writes the new stream in its place, so
a second run to the same path overwrites the first. It never creates the
file's directory and never removes the file afterward. A run with an explicit
path still prunes the default directory when that directory already exists and is
usable (see above).
The wrapper prints
`observable go test: log-retention: caller-owned, never removed by the wrapper`
for these runs and
`observable go test: log-retention: wrapper-owned, pruned after 72h (set OBSERVABLE_TEST_LOG to keep a log)`
for default ones. A run that falls back to the scratch root prints no
retention note.

**Keeping a log.** Give each run you want to keep its own path, in a directory
you own and outside `gascity-observable-logs-<uid>`:

```bash
mkdir -p "$HOME/test-evidence"
OBSERVABLE_TEST_LOG="$HOME/test-evidence/cmd-gc-$(date -u +%Y%m%dT%H%M%SZ).jsonl" \
  make test-cmd-gc-process
```

A log from a default run can also be copied out (`cp -f <path> <your-path>`)
within the 72 hours. Delete only logs you named yourself; the files in the
wrapper's directory are the wrapper's to prune.

**Gate records embed derived evidence.** A reviewer or deployer record states
the counts and the named test results it read (for example, which `PASS`
events it found and how many tests ran), not only a log path. A scratch path is
a locator that is valid for the retention window; read the log in the same
gate session that produced it, and do not rely on the path as the durable
record.

#### Resource isolation via gascity-test.slice

On hosts that provision a `gascity-test.slice` systemd user slice (resource
limits for test workloads), the test entrypoints — `scripts/go-test-observable`
(behind `make test` and `make test-cmd-gc-process`), `scripts/test-go-test-shard`,
`scripts/test-integration-shard`, and `scripts/test-local-parallel` — re-exec
themselves inside that slice via
`systemd-run --user --slice=gascity-test.slice --scope --collect --quiet --`.

Enrollment is automatic and strictly best-effort: it only happens when
`systemd-run` exists, the user manager responds, the slice unit is present
(`systemctl --user list-unit-files gascity-test.slice`), and a pre-flight
scope allocation succeeds. Everywhere else (CI runners, macOS, containers)
the entrypoints run unchanged. Nested runners detect existing slice
membership through `/proc/self/cgroup` and never double-wrap. Set
`GC_TEST_NO_SLICE=1` to opt out explicitly. The decision matrix is covered
by `scripts/test-slice-enroll-test` (run by
`bazel test //scripts:scripts_test --test_sharding_strategy=disabled --test_filter='^TestSliceEnrollFallbackMatrix$'`).

Only the wrapped entrypoints listed above are enrolled. Makefile targets
that invoke `go test` directly — `test-acceptance*`, `test-integration`,
`test-integration-huma`, `test-worker-*`, `test-cover`, and similar — run
unconfined even on slice-provisioned hosts.

#### Cross-invocation concurrency bound via push-gate slots

The three resource-control axes are orthogonal: (1) within-run job sizing
(`LOCAL_TEST_JOBS`/`scripts/test-local-job-count`, above), (2) per-invocation
resource isolation (`gascity-test.slice`, above), (3) cross-invocation
concurrency bound — this section. Axes 1 and 2 both operate *within* a
single `test-local-parallel` invocation; neither stops multiple invocations
(a push, a direct `make`, and a CI job, say) from landing on the same host
at once. Two measured incidents (2026-07-14, load 88.07 with 5 concurrent
`test-fast-parallel` runs + 2 gates + 1 `make test`; a later run at load
53.6-82.1 with ~20 concurrent gate processes) showed exactly that: nothing
bounded how many heavy-suite invocations could run concurrently, producing
false-red failures (timeouts, OOM-adjacent slowdowns) indistinguishable
from real regressions.

`scripts/test-local-parallel` — the one place all four heavy targets
(`fast`, `cmd-gc-process`, `integration`, `full`) funnel through — acquires
one of `PUSH_GATE_MAX_CONCURRENT` (default 2) numbered `flock(1)` slots
under `<city_root>/.gc/gate-slots` (or, outside a city, the repository's
common git dir — `<repo>/.git/gate-slots` in a normal clone, and the one
shared common dir for all of a repo's linked worktrees) before running any
jobs, and holds it for the invocation's entire
lifetime. The mechanism (`scripts/push-gate-lock-lib.sh`) is adapted from
`packs/maintainer-pr-review/scripts/run-lock-lib.sh`'s
`mpr_acquire_global_slot` in the gc-management meta-repo, with one
deliberate difference: mpr's caller fails fast, but this gate's caller is
synchronous and human/agent-facing, so on contention it polls with a
bounded wait (`PUSH_GATE_MAX_WAIT_SECONDS`, default 600s; polling every
`PUSH_GATE_POLL_SECONDS`, default 15s), printing an immediate diagnostic
naming current slot holders the moment it starts waiting. Exhausting the
wait maps to `exit 75` (`EX_TEMPFAIL`) — distinct from a real test failure
and from `scripts/push-ownership-guard.sh`'s unrelated `exit 1` contract for
bead-ownership staleness. That 75 is only visible to callers that invoke
`scripts/test-local-parallel` directly: the four Makefile targets and
`.githooks/pre-push` (`make test-fast-parallel` via `.githooks/lib/push-suite.sh`
when bazel is absent or `GC_PREPUSH_SUITE=go`) run it under `make`,
which reports `make: *** [test-fast-parallel] Error 75` and then exits 2.
Through those paths the distinguishing signal is the stderr text, not the
process exit code. The kernel releases the lock automatically when the
holding process exits — success, failure, or crash alike — so a stale slot
can never survive a dead holder that still owns the descriptor. FD
inheritance into test jobs is severed at the fan-out boundary, so a slot
that stays locked past its gate means a leaked descendant is still holding
the descriptor, not a stale file to delete. When every slot is busy and one
is locked under a stamped PID that is gone, acquire reaps those leaked
descendants (the processes `lsof`/`fuser` show with the slot file open)
instead of waiting out the bound. It first waits one second and checks
again, and signals only a process that still has the file open under the
same dead stamp: a new holder rewrites the stamp just after it wins the
lock, and a waiter probing the slot holds the file only for an instant.
Never delete the slot file to "unlock" it. The gate needs `flock(1)`,
which `docs/getting-started/installation.md` already lists as required; if
it is absent the run proceeds uncapped with a warning rather than blocking.
The run likewise proceeds uncapped, with a diagnostic, if no descriptor in
`[PUSH_GATE_FD_BASE, PUSH_GATE_FD_BASE + PUSH_GATE_FD_SPAN)` is free — an
environment defect is never misreported as contention.
`GC_PUSH_GATE_NO_CAP=1` bypasses the cap entirely for one invocation.

The slot mechanics are covered by `scripts/test-push-gate-lock.sh`, run
directly as the `push-gate-lock-selftest` job inside `test-local-parallel`
itself (`fast` and `full` modes) rather than through a `go test` trampoline.
A trampoline's `exec.Command` call would itself add a tracked subprocess
occurrence to `internal/testpolicy/resourcecensus`'s baselines — including
the `scope=all` audit row, which fails on any change, growth or shrinkage
alike, with no per-file exemption available — so driving the script as a
plain shell job avoids that ratchet entirely instead of bumping it.

Only `scripts/test-local-parallel` is wired to this gate — the same targets
axis 2 leaves unconfined (`test-acceptance*`, `test-integration`,
`test-integration-huma`, `test-worker-*`, `test-cover`, and similar direct
`go test` invocations) are outside this bound too.

This mechanism does not extend `bd` claim-lease heartbeats across the
wait+run phases. An earlier draft of the originating bead (`ga-owh20p`)
assumed an existing bd-heartbeat workaround needed extending for this
purpose; no such mechanism exists in this codebase (`bd heartbeat` leases
are node-local and ephemeral, never committed to Dolt, so extending them
here would be a no-op). The underlying claim-staleness concern this would
have addressed is tracked separately under `ga-aw5356`, not here.

#### Fail-fast scheduling and progress summaries

`scripts/test-local-parallel` owns the per-invocation job scheduler directly
rather than piping jobspecs through `xargs`. It starts at most
`LOCAL_TEST_JOBS` jobs and exits with the first failing jobspec's own exit
status, never `xargs`' blanket 123.

By default every queued job still runs after a failure, so one run reports
every broken job. Set `LOCAL_TEST_FAIL_FAST=1` to stop launching queued jobs
as soon as the first jobspec exits nonzero; the runner then drains whatever was
already running under the existing supervised process group. A
`LOCAL_TEST_JOBS=1` fail-fast run therefore fails without starting any later
job, while a `LOCAL_TEST_JOBS>1` run may finish sibling jobs that had already
started before the failure was observed. `make test-fast-parallel` forwards the
variable through its `env -i`; the other `*-parallel` targets inherit it.

```bash
LOCAL_TEST_FAIL_FAST=1 make test-fast-parallel
```

The runner prints top-level progress lines outside per-job logs:

```text
test-local-progress timestamp=2026-08-15T03:00:00Z mode=fast total=11 started=4 completed=3 failed=1 skipped=7
```

Those lines are intentionally plain text so a live session can see started,
completed, failed, and skipped counts without opening shard logs. The contract
is covered by `scripts/test-local-fail-fast.sh`, run directly as the
`local-fail-fast-selftest` job in `fast` and `full` modes; it checks both the
default and the `LOCAL_TEST_FAIL_FAST=1` schedules.

### 2. Testscript (`.txtar` files in `cmd/gc/testdata/`)

Test what the USER sees. Exercise the real CLI entrypoint by re-executing the
package test binary, then assert on stdout/stderr. These are tutorial regression
tests, not production-binary integration tests.

- Uses `github.com/rogpeppe/go-internal/testscript`
- Testscript defaults missing backend env vars to local fakes:
  `GC_SESSION=fake`, `GC_BEADS=file`, `GC_DOLT=skip`
- Fakes have at most three modes per dependency:
  - `GC_SESSION=fake` — works, but in-memory
  - `GC_SESSION=fail` — all operations return errors
  - `GC_SESSION=tmux` — use real tmux explicitly
- `!` prefix means command should fail
- `stdout` / `stderr` assert on output
- `-- filename --` blocks create test fixtures

```
env GC_SESSION=fake

exec gc init $WORK/bright-lights
stdout 'City initialized'

exec gc rig add $WORK/tower-of-hanoi
stdout 'Adding rig'

exec gc bd create 'Build a Tower of Hanoi app'
stdout 'status: open'

-- $WORK/tower-of-hanoi/.git/HEAD --
ref: refs/heads/main
```

When to use: CLI output format, command success/failure, user-facing error
messages, and tutorial CLI flows.

**The env var rule:** if you need more than two env vars to set up a failure
scenario, it's a unit test, not a testscript. In testscript, omitting the
session/beads env vars now means "use the fake defaults," not "use real tmux."

### 3. Integration tests (`//go:build integration`)

Test that real pieces fit together. These may need real tmux, a real
filesystem, real agent sessions, or a real server. Integration shards currently
run behind a coarse Go/shared-path gate; broader REST coverage runs on `main`.
Use explicit profile commands for credentialed live providers until their
scheduled matrix is wired.

```go
//go:build integration

func TestRealTmuxSession(t *testing.T) {
    // actually creates and kills tmux sessions
}
```

When to use: proving real-boundary composition and testing lifecycle behavior
that exists only with real processes. Shared conformance proves fake parity.

For the broad suite, run `make test-integration` (its Go-native runner is
`make test-integration-shards-parallel`). A focused package or test runs on
its Bazel target, for example:

```bash
bazel test --config=integration //test/integration:integration_test --test_filter='^TestHumaBinary_'
```

**Supervisor binary smoke test** (`test/integration/huma_binary_test.go`):
builds `gc`, boots the supervisor against an isolated `GC_HOME`, waits
for `/health`, fetches `/openapi.json`, and runs `gc cities` as a
subprocess. Proves the whole stack — build tags, Huma registration,
listener bootstrap, socket paths — wires end-to-end through a real
binary. Run it with the `bazel test` command above;
`make test-integration-huma` is its Go-native twin.

**Supervisor API contract tests** (`test/integration/gc_live_contract_test.go`
and focused cases in `test/integration/huma_binary_test.go`): build the real
`gc` binary, start `gc supervisor run` against an isolated `GC_HOME` and
runtime dir, then exercise the HTTP API as a client would. These tests are
not handler unit tests and are not CLI tutorial tests; they prove that the
published API contract survives the full control plane: Huma registration,
OpenAPI generation, supervisor routing, city lifecycle, event publication,
storage providers, and asynchronous request completion.

The live API contract test has a few load-bearing rules:

- Validate responses against the supervisor's live `/openapi.json`. If the
  server says a route returns a schema, the integration test should prove the
  real response matches that schema.
- Exercise API mutations through HTTP only. Set `X-GC-Request` for mutating
  calls and observe durable results through API reads or events, not by
  reaching into internal Go state.
- Treat asynchronous operations as two-step contracts: the HTTP call returns
  quickly with `202 Accepted` and a `request_id`, then a `request.result.*`
  or `request.failed` event appears. Subscribe to `/v0/events/stream` before
  the mutation and wait for the correlated terminal event. If the event-list
  API itself is under test, query it once after that notification.
- Prefer self-provisioned fixtures. The test should create its own city, rig,
  provider/agent/session, beads, mail, formulas, convoys, and order-history
  fixtures where practical, then clean them up through the API.
- Keep the test hermetic. It must not depend on the developer's machine-wide
  supervisor, personal `~/.gc`, default tmux server, or a pre-existing city.
  Use isolated `GC_HOME`, runtime dir, ports, and process cleanup.
- Lock compatibility surfaces explicitly. If generated clients rely on an
  operation ID, method, path template, status code, or response schema, add an
  assertion for that contract rather than relying only on incidental behavior.
- Keep generated-read sweeps read-only. A sweep over OpenAPI GET routes is
  useful for schema and routing drift, but any GET route with unbound identity
  parameters still needs an explicit fixture-backed test.

Use supervisor API contract tests for externally visible behavior that only
exists when the real supervisor process is running: async city/session request
results, event streams, OpenAPI/response agreement, cross-route lifecycle
coherence, and end-to-end provider wiring. Do not put low-level edge cases
here. Corrupt files, exact parser failures, request validation branches, and
single handler error cases belong in unit tests next to the implementation.

#### Infrastructure scope PID identity (`cmd/gc/infra_scope_integration_test.go`)

`TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd` wraps a stand-in
managed Dolt server in a throwaway systemd user scope and checks that the PID
gc records is the post-exec server, alone in its scope, and accepted by gc's
start-identity and command-line ownership checks. It needs a reachable
systemd user manager and the user bus passed into the test, so it skips in
every CI lane and in default local sweeps. Run it locally:

```bash
bazel test --config=ci --config=integration --strategy=TestRunner=local \
  --test_env=XDG_RUNTIME_DIR --test_env=DBUS_SESSION_BUS_ADDRESS \
  --test_filter=TestInfraScopedManagedDoltPIDIdentityUnderRealSystemd \
  //cmd/gc:gc_test
```

Its scope is created under `gascity-test.slice`, so on hosts that define that
slice the slice's limits bound it. It starts no real Dolt, city or supervisor,
and it does not cover PID-namespace (bwrap `--unshare-pid`) seats.

#### Dashboard serve-level projection tests (`test/dashport`)

`test/dashport` is the Go serve-level (Layer A) e2e for the dashboard. It stands
up the real supervisor stack — the typed `/v0` API, the host-side `/api` plane,
and the embedded SPA — over a **seeded event log + bead store** via the exported
`api.ServeSeededCity` seam, then drives the exact endpoints each dashboard view
consumes and asserts the projected JSON. It is the layer that catches the
run-view class of regression: a projection break is visible at the Go wire level
here even when every request still returns 200.

The anchor test (`TestAnchorRunProjection`) seeds one run two ways from a single
`testdata/dashport/` corpus — as a store-resident graph.v2 molecule (the
`/workflow/{id}` read) **and** as a `bead.*` event stream in
`<cityPath>/.gc/events.jsonl` (the runproj-backed `/api/city/{c}/runs/summary`
and `/runs/{id}/detail` routes) — and asserts the run is present and non-empty on
both paths. Responses decode into the generated Go wire types
(`internal/api/genclient`) and the `internal/runproj` projection structs, never
`map[string]any`, so a wire-shape drift fails compilation.

Run it in isolation with
`bazel test --config=integration //test/dashport:dashport_test` (add
`--test_filter='^TestAnchorRunProjection$'` for the anchor test alone);
`make dashboard-e2e-go` is its Go-native twin. It is a Tier 3 integration
package: the CI `packages` integration shard (`go list ./...` under
`scripts/test-integration-shard packages`, invoked by
`make test-integration-shards-parallel`) picks it up automatically alongside the
REST/formula shards — no dedicated shard registration is needed. Its structured
transcript coverage verifies REST-to-SSE cursor handoff, exact replay
suppression, inclusive-tail upserts, and reset parity through the real supervisor
wire.

The opt-in browser layer runs the embedded production SPA in Chromium against
that same `test/dashport` listener. Run it with `make dashboard-e2e-play` after
installing the pinned Playwright browser, or run both layers with `make
dashboard-e2e`. `TestStructuredTranscriptBrowser` asserts the rendered DOM,
request URLs, SSE upsert/reset behavior, duplicate suppression, and a clean
console/network/error-boundary surface. It adds no second HTTP listener and is
not part of the default integration shard because browser binaries are an
explicit local/CI provisioning choice.

#### Dashboard Playwright render smoke (`internal/api/dashboardspa/web/frontend/e2e`)

Layer B is a Chromium render smoke over the **same** `testdata/dashport/` corpus,
loaded through the same importable loader (`test/dashport/corpus`) that Layer A
uses — one fixture source of truth. A small `//go:build integration` binary,
`test/dashport/cmd/fakesupervisor`, serves the seeded stack via
`api.ServeSeededCity` on a loopback listener; the Playwright `webServer` launches
it and points `baseURL` at it, so the SPA and its same-origin `/v0` + `/api`
surfaces are hosted by one handler (no CORS or base-URL override). Each spec
drives a route (Home, Runs, the seeded run detail — the regression view —,
Agents, Beads, Mail, Activity, Health) and asserts three things: the seeded
content renders, **no** React error boundary
(`components/ErrorBoundary.tsx`) is shown, and **no** client-error POST
(`/api/client-errors`) fires. It removes all vitest mocks — the built bundle runs
in a real browser against a real HTTP supervisor, so it exercises the full
fetch → generated client → projection helper → render path.

It is a **Tier 3** browser tier — it needs a built SPA bundle + Chromium, so it
is NOT in the Go integration shard set. In CI it is the Bazel target
`//internal/api/dashboardspa/web/frontend:playwright_test`, which `bazel test
//...` runs remotely like any other test: the fakesupervisor builds with the
`integration` tag (`gotags`) and embeds the Bazel-built SPA bundle, Chromium is
Playwright's pinned `chrome-headless-shell` build, and the shared libraries it
needs beyond the worker host are pinned Ubuntu packages (`MODULE.bazel`). The
HTML report and traces land in the test's undeclared outputs. Locally, run it
with that `bazel test` target, or with `make dashboard-e2e-play` through npm
(builds the SPA, builds the fakesupervisor with `-tags integration`, installs
Chromium via `npx playwright install chromium`, then runs the specs);
`make dashboard-e2e` runs both layers. Add new
routes/assertions by editing `e2e/render-smoke.spec.ts`; keep
`e2e/fixtures/expected.ts` aligned **manually** with the exported constants in
`test/dashport/corpus/corpus.go` (there is no automated parity check — the two
are kept in sync by convention).

The current CI Playwright configuration retries once. That is legacy,
noncompliant debt under `ga-80po0c`; do not copy it or treat a retry-pass as
first-attempt reliability.

#### Live worker inference tests (`//go:build acceptance_c`)

`test/acceptance/worker_inference` runs live Claude, Codex, Cursor, Gemini,
Kimi, OpenCode, Mimo Code, Pi, and Antigravity CLI sessions through tmux and
requires local or CI-provided provider auth. It is not part of PR CI. Run it
deliberately when validating provider behavior:

```bash
make setup-worker-inference PROFILE=claude/tmux-cli
make test-worker-inference PROFILE=claude/tmux-cli
```

Supported profiles are `claude/tmux-cli`, `codex/tmux-cli`,
`cursor/tmux-cli`, `gemini/tmux-cli`, `kimi/tmux-cli`,
`opencode/tmux-cli`, `mimocode/tmux-cli`, `pi/tmux-cli`, and
`antigravity/tmux-cli`. Cursor requires a preinstalled `cursor-agent` binary;
stage auth with `GC_WORKER_INFERENCE_CURSOR_API_KEY`,
`GC_WORKER_INFERENCE_CURSOR_API_KEY_FILE`, or `CURSOR_API_KEY`. OpenCode live
tests use Gemini via `--model google/gemini-2.5-flash` by default; set
`GC_WORKER_INFERENCE_OPENCODE_MODEL` to override it and provide
`GOOGLE_GENERATIVE_AI_API_KEY`, `GEMINI_API_KEY`, or `GOOGLE_API_KEY` for auth.
The full profile matrix is not wired into nightly CI today. Nightly runs a
separate focused Ollama Tier C subset; use the commands above for these live
profiles until scheduled coverage is added.

### 4. Documentation sync tests (`test/docsync`)

These tests keep the public docs surface honest.

They currently verify:

- tutorial command coverage against the corresponding txtar tests
- local Markdown link targets across the repo docs
- Mintlify navigation page references in `docs/docs.json`

Run them with `make check-docs`, which is:

```
bazel test //test/docsync:docsync_test
```

(`go test ./test/docsync`, a human's offline shortcut, is also what the
pre-commit hook runs, behind a banner, on a host that cannot run Bazel's test
binaries. See "Hosts that cannot load the pinned ICU runtime".)

### Additional integration guidance

**Low-level** (`internal/runtime/tmux/tmux_test.go`): test raw tmux
operations (NewSession, HasSession, KillSession) directly against the
tmux library. Session names use the `gt-test-` prefix.

**End-to-end** (`test/integration/`): build the real `gc` binary and
run it against real tmux. Validates the tutorial experience: `gc init`,
`gc start`, `gc stop`, bead CRUD.

**BdStore conformance** (`test/integration/bdstore_test.go`): runs the
beads conformance suite against `BdStore` backed by a real dolt server.
Proves the full stack: dolt server → bd CLI → BdStore → beads.Store.
Its current caller skips before the suite because of the pinned `bd` version,
so it is a known gap, not a passing production-constructor proof. A local
capability skip is only convenience; required coverage needs an equipped lane
or an explicit expiring waiver.

#### Session safety for end-to-end tests

Test cities use a **`gctest-<8hex>` naming prefix** so sessions are
visually distinct from real gascity sessions (`gc-<cityname>-<agent>`).

Three layers prevent orphan sessions:

1. **Pre-sweep** (TestMain): `KillAllTestSessions()` kills all
   `gc-gctest-*` sessions from prior crashed runs.
2. **Per-test** (`t.Cleanup`): the `tmuxtest.Guard` kills sessions
   matching its specific city prefix.
3. **Post-sweep** (TestMain defer): final sweep after all tests.

#### The `tmuxtest.Guard` pattern

```go
guard := tmuxtest.NewGuard(t) // generates "gctest-a1b2c3d4", registers cleanup
cityDir := setupRunningCity(t, guard)

session := guard.SessionName("mayor") // "gc-gctest-a1b2c3d4-mayor"
if !guard.HasSession(session) { ... }
```

- `test/tmuxtest/guard.go` — reusable session guard helper
- `RequireTmux(t)` — skips test if tmux not installed
- `KillAllTestSessions(t)` — package-level sweep for TestMain

### 5. Coordination tests (`cmd/gc/lifecycle_coordination_test.go`)

Test that components are **called in the right order**. Conformance tests
verify each component's contract in isolation; coordination tests verify
the wiring between components.

**What coordination tests prove:**
- Lifecycle ordering (ensure-ready before init, shutdown after agents stop)
- Hook survival (hooks reinstalled after init wipes them)
- Qualification consistency (all effective methods use the same name form)

**What they don't prove:**
- Component correctness — that's what conformance tests cover
- Full E2E behavior — that's integration tests

**The `exec:<spy>` pattern:**

```go
t.Setenv("GC_BEADS", "exec:"+spyScript)
```

The spy script logs every operation (`ensure-ready`, `init <dir> <prefix>`,
`shutdown`) to a file. Tests read the log and assert on ordering and
arguments. This exercises the real lifecycle code paths in
`beads_provider_lifecycle.go` without needing Dolt.

```go
// Verify ensure-ready precedes init.
ops := readOpLog(t, logFile)
if !strings.HasPrefix(ops[0], "ensure-ready") {
    t.Fatalf("first op should be ensure-ready, got: %s", ops[0])
}
```

**When to write a coordination test vs conformance test:**

| Question | Test type |
|---|---|
| Does `Store.Get` return `ErrNotFound` for a missing ID? | Conformance |
| Does `gc start` call ensure-ready before init? | Coordination |
| Does the mail provider deliver to the right inbox? | Conformance |
| Do all three Effective* methods use the qualified name? | Coordination |
| Does the session provider start a session correctly? | Conformance |
| Does `gc stop` shut down beads after agents? | Coordination |

**The overtesting line:** don't re-verify contracts that an executable
constructor-bound conformance proof already covers. Coordination tests check
call ordering and argument plumbing, not that individual operations produce
correct results.

### Conformance testing

Provider interfaces may expose shared conformance suites in
`*test/conformance.go` packages. Suite availability does not prove exact
production-path coverage. Each behaviorally distinct implementation or
composition must execute the suite without a pre-run skip; thin aliases may use
a focused exact-constructor wiring proof. The table names current callers, not
proof status. The runtime ledger below is the only mechanically checked
constructor-specific inventory today.

| Interface | Conformance suite | Current suite callers |
|---|---|---|
| `beads.Store` | `internal/beads/beadstest/conformance.go` | MemStore, FileStore, exec-backed stores; BdStore caller currently skips; NativeDolt caller uses a test-only storage fixture |
| `runtime.Provider` | `internal/runtime/runtimetest/conformance.go` | See the checked runtime ledger below |
| `mail.Provider` | `internal/mail/mailtest/conformance.go` | beadmail, exec, Fake |
| `events.Provider` | `internal/events/eventstest/conformance.go` | FileRecorder, exec, Fake |
| `fsys.FS` | `internal/fsys/fsystest/conformance.go` | OSFS, Fake |

The `fsys.FS` suite currently proves the portable namespace core: parent and
file/directory collisions, regular-file copying and modes, `ReadDir` errors,
file and directory-tree rename, empty/non-empty removal, and chmod. Symlink
resolution/replacement, atomic-write composition, and operation-scoped fault
and recording decorators remain follow-up contract slices; do not delete their
OS-backed coverage based on the namespace suite alone.

Builtin runtime production compositions are source-bound to `cmd/gc`'s
registry, their constructor-specific contract dispositions, and the table
below. The auto composition lives outside that registry and is bound to the
exact production function and `runtime/auto.New` result it returns. A waiver is
a visible contract gap, not evidence that conformance passes.

A proved row names one runnable test whose final top-level statement invokes
the declared shared contract with an inline factory. The source guard requires
that factory to return the row's exact constructor directly, rejects pre-run
helper gates and direct skip syntax, and permits only named testing operations
plus explicitly ledgered setup functions. E1 separately proves that
build-tagged rows execute in their required CI lane; a source-bound proof does
not claim cadence ownership by itself.

Reusable-double discovery is intentionally bounded, not repository-wide. The
designated boundary is `internal/runtime/fake.go` for the `runtime.Provider`
port. The guard type-checks its declared runtime type context, discovers every
exported concrete type in that file whose value or pointer implements
`runtime.Provider`, and scans the package's buildable non-test files for each
exported receiverless function whose first result itself implements
`runtime.Provider` and resolves to that exact type, either as the value or its
pointer. Constructors may return additional results such as `error`; function
bodies are outside the source guard. A value-returning constructor counts only
when the value method set implements the port. The current surface is
`runtime.Fake` through `runtime.NewFake` and `runtime.NewFailFake`. Aliases do
not create a second double type and collapse to their tracked concrete type; an
exported provider alias that exposes an otherwise-untracked type fails closed.
Caller-local types, methods, unexported helpers, and provider types declared in
other files are outside this boundary. An exported generic concrete type in the
boundary fails closed because an uninstantiated generic has no single provider
method set to inventory.

Other reusable-support boundaries remain explicit follow-up work:
`beadstest.RecordingStore`, the events and mail fakes, `fsys.Fake`, and
`clock.Fake` are not claimed by this table.

The hybrid row deliberately chooses `cmd/gc.newHybridProvider` as its
construction boundary because that is the wrapper returned directly by the
runtime registry. This ledger does not recursively claim the wrapper's internal
tmux or K8s constructors, and the wrapper itself stays waived: it builds the K8s
backend before it consults its routing predicate, so the shared contract cannot
run against it without a Kubernetes client configuration. The separate
`runtime.composition.hybrid` row proves only `hybrid.New` over two in-memory
fakes with every session routed locally; the remote route is covered by the
package's fake-backed routing tests, and the wrapper's conditional construction
remains ungated.

`runtime.NewFake`, `auto.New`, `exec.NewSeamBackedForCity`,
`subprocess.NewSeamBackedWithDir`, and `acp.NewSeamBackedWithDir` are
source-bound to the shared runtime contract below. The auto proof runs the
exact production composition once with two fresh in-memory fakes and owns no
subprocess or listener; focused auto tests retain base-versus-ACP routing and
optional-capability coverage instead of duplicating the full suite for each
route. The seam-backed proofs are the only full exec, subprocess, and ACP
runtime contracts: duplicate raw contracts are avoided, and parent-owned
fixtures are reused while each contract case receives a fresh production
wrapper. `TestSeamBackedCapabilitiesParity` separately guards exec's
handshake-derived stream and TTY flags because the shared contract does not
assert optional capability fidelity. Focused raw provider and seam tests remain
for these packages, including legacy overlap that later consolidation may
remove case by case. The default subprocess constructor remains a separate
H5-owned gap because its reachable empty-city-path branch uses shared temporary
state. The default ACP constructor is also an H5-owned gap because it always
uses shared `os.TempDir()/gc-acp-<euid>` state. E1 (`ga-80po0c.6`) owns the Large
provider/E2E manifest and required lane/cadence execution; it does not own
constructor-to-contract source binding.

<!-- BEGIN CHECKED RUNTIME PROVIDER LEDGER -->
This table is rendered from `internal/testutil/providerledger` and checked by `bazel test //internal/testutil/providerledger:providerledger_test`; edit the Go ledger, then regenerate this block from the repository root with `GC_TEST_REPO_ROOT="$PWD" bazel run //internal/testutil/providerledger:providerledger_test -- -test.run='^TestCatalogMatchesProductionWiringAndDocumentation$' -update` (or paste the expected block printed on drift).

| Provider path | Roles | Reusable type | Port | Constructor | Discovery | Contract | Status |
|---|---|---|---|---|---|---|---|
| `runtime.builtin.acp` | production_provider | — | `runtime.Provider` | `internal/runtime/acp.NewSeamBacked` | runtime.builtin/exact:acp | `runtime.Provider` | waived by ga-80po0c.3 through 2027-02-03: TestACPDefaultDirConformance (internal/runtime/acp/conformance_test.go) calls NewSeamBacked directly through runtimetest.RunProviderTests with no dir injection, reusing the fakeacp fixture; verified clean on Linux (single run, -count=3 repeated, -race, and two concurrent OS-process runs against the shared default euid-scoped directory). The one remaining proof capability is a clean Darwin-lane run: ga-csh74h (Mac CI fleet-wide broken — setup-gascity-macos's go-version default is stale against go.mod's `go 1.26.6` requirement, failing mac-quality and skipping every downstream job including the packages-core shard this test would run in) currently blocks that evidence. Promote to proved once ga-csh74h is fixed and a clean Darwin run of TestACPDefaultDirConformance is recorded. Renewed by owner decision 2026-10-05 to unblock gc 1.5.1 validation, and again on 2026-11-07; the underlying test gap must be fixed separately. Re-dated as a backstop for the gc 1.6.0 release window because owner ga-80po0c.3 had not renewed it. |
| `runtime.builtin.acp` | production_provider | — | `runtime.Provider` | `internal/runtime/acp.NewSeamBackedWithDir` | runtime.builtin/exact:acp | `runtime.Provider` | proved by internal/runtime/acp/conformance_test.go#TestACPConformance |
| `runtime.builtin.exec` | production_provider | — | `runtime.Provider` | `internal/runtime/exec.NewSeamBackedForCity` | runtime.builtin/prefix:exec: | `runtime.Provider` | proved by internal/runtime/exec/exec_test.go#TestExecConformance |
| `runtime.builtin.exec` | production_provider | — | `runtime.Provider` | `internal/runtime/t3bridge.NewSeamBacked` | runtime.builtin/prefix:exec: | `runtime.Provider` | proved by internal/runtime/t3bridge/conformance_test.go#TestT3Bridge_RunProviderConformance |
| `runtime.builtin.fail` | production_provider, reusable_double | `internal/runtime.Fake` | `runtime.Provider` | `internal/runtime.NewFailFake` | runtime.builtin/exact:fail; reusable: internal/runtime/fake.go | `runtime.Provider` | not applicable: intentional faulting double: a successful lifecycle cannot be exercised, so the successful-provider contract is not applicable |
| `runtime.builtin.fake` | production_provider, reusable_double | `internal/runtime.Fake` | `runtime.Provider` | `internal/runtime.NewFake` | runtime.builtin/exact:fake; reusable: internal/runtime/fake.go | `runtime.Provider` | proved by internal/runtime/fake_conformance_test.go#TestFakeConformance |
| `runtime.builtin.herdr` | production_provider | — | `runtime.Provider` | `internal/runtime/herdr.New` | runtime.builtin/exact:herdr | `runtime.Provider` | waived by ga-80po0c.3 through 2027-02-13: the full conformance run is an opt-in live journey (make test-herdr-live, or GC_FAST_UNIT=0) and skips in the unit lane, in short mode, and when the herdr executable is absent. Re-dated as a backstop for the gc 1.6.0 release window because owner ga-80po0c.3 had not renewed it. |
| `runtime.builtin.hybrid` | production_provider | — | `runtime.Provider` | `cmd/gc.newHybridProvider` | runtime.builtin/exact:hybrid | `runtime.Provider` | waived by ga-80po0c.3 through 2027-02-08: cmd/gc.newHybridProvider is the selected registry construction boundary. It builds the K8s backend before it consults its routing predicate, so the shared runtime contract cannot run against the wrapper without a Kubernetes client configuration. Its tmux and K8s constructors are not claimed here; internal/runtime/hybrid.New is proved separately by runtime.composition.hybrid, and the wrapper's own conditional construction stays ungated. Renewed by owner decision 2026-10-05 to unblock gc 1.5.1 validation, and again on 2026-11-07; the underlying test gap must be fixed separately. Re-dated as a backstop for the gc 1.6.0 release window because owner ga-80po0c.3 had not renewed it. |
| `runtime.builtin.k8s` | production_provider | — | `runtime.Provider` | `cmd/gc.k8sProviderFromSession` | runtime.builtin/exact:k8s | `runtime.Provider` | waived by ga-80po0c.3 through 2027-01-29: no runnable harness proves k8sProviderFromSession() against a live Kubernetes API plus pod exec lifecycle; focused secret-projection tests use fake K8s ops, and no kind/integration-tagged harness exists in internal/runtime/k8s. Renewed by owner decision 2026-11-07; the underlying test gap must be fixed separately. Re-dated as a backstop under ga-a9my3dm9 because owner ga-80po0c.3 had not renewed it. |
| `runtime.builtin.ssh` | production_provider | — | `runtime.Provider` | `internal/runtime/ssh.NewSeamBacked` | runtime.builtin/prefix:ssh: | `runtime.Provider` | proved by internal/runtime/ssh/conformance_integration_test.go#TestSSHConformance (hermetic ssh-client boundary; real-client transport behavior (exit-255 collapse, BatchMode/known_hosts, interactive attach) not covered) |
| `runtime.builtin.subprocess` | production_provider | — | `runtime.Provider` | `internal/runtime/subprocess.NewSeamBacked` | runtime.builtin/exact:subprocess | `runtime.Provider` | proved by internal/runtime/subprocess/seam_conformance_test.go#TestSubprocessDefaultDirSeamConformance |
| `runtime.builtin.subprocess` | production_provider | — | `runtime.Provider` | `internal/runtime/subprocess.NewSeamBackedWithDir` | runtime.builtin/exact:subprocess | `runtime.Provider` | proved by internal/runtime/subprocess/seam_conformance_test.go#TestSubprocessSeamConformance |
| `runtime.builtin.t3bridge` | production_provider | — | `runtime.Provider` | `internal/runtime/t3bridge.NewSeamBacked` | runtime.builtin/exact:t3bridge | `runtime.Provider` | proved by internal/runtime/t3bridge/conformance_test.go#TestT3Bridge_RunProviderConformance |
| `runtime.builtin.tmux` | production_provider | — | `runtime.Provider` | `internal/runtime/tmux.NewSeamBackedWithConfig` | runtime.builtin/exact:tmux | `runtime.Provider` | proved by internal/runtime/tmux/adapter_test.go#TestTmuxConformance |
| `runtime.composition.auto` | production_provider | — | `runtime.Provider` | `internal/runtime/auto.New` | source: cmd/gc/providers.go#resolveSessionTransportProvider — conditional transport composition is outside the runtime registry | `runtime.Provider` | proved by internal/runtime/auto/conformance_test.go#TestAutoConformance (default-route conformance; ACP route covered by focused auto routing tests) |
| `runtime.composition.hybrid` | production_provider | — | `runtime.Provider` | `internal/runtime/hybrid.New` | source: cmd/gc/providers.go#newHybridProvider — conditional local/remote composition is constructed inside the wrapper, not the runtime registry | `runtime.Provider` | proved by internal/runtime/hybrid/conformance_test.go#TestHybridConformance (local-route conformance via RunProviderTests; remote-route delegation covered separately by internal/runtime/hybrid's fake-backed unit tests) |
| `runtime.worker-site.guard` | production_provider | — | `runtime.Provider` | `internal/runtime/guard.New` | source: cmd/gc/providers.go#resolveWorkerSpec — a worker site's control-plane descriptor selects the guard, outside the runtime registry | `runtime.Provider` | not applicable: worker-site guard: it refuses every runtime operation, so the successful-provider contract is not applicable |
<!-- END CHECKED RUNTIME PROVIDER LEDGER -->

Rows reading `waived by <bead> through <date>` are governed by "Waiver expiry
clocks" above: the date is enforced through `internal/testpolicy/waiverclock`,
it warns for 14 days on either side, and past that it is fatal in every mode.

Conformance tests verify the behavioral contract (create/read/update/delete,
error handling, concurrency). They deliberately don't test lifecycle ordering
or cross-provider coordination — that's what coordination tests are for.

For the new 0.15 config surface, use
`engdocs/design/packv2/doc-conformance-matrix.md` as the release-gating ledger for
what should block CI now, what should start blocking once warning plumbing
lands, and what remains tracked but non-gating.

### Provider seam inventory

Core provider and lifecycle seams, their dependencies, and coordination test
coverage. This table is a checklist for new provider implementations; the
shared-suite callers and checked runtime ledger above are the conformance
source of truth.

| Seam | Implementations | Lifecycle deps | Coordination tested? |
|---|---|---|---|
| **Runtime** (`runtime.Provider`) | See checked runtime ledger above | None (stateless start/stop) | Via lifecycle start order test |
| **Beads** (`beads.Store`) | See shared-suite callers above; production selection includes NativeDoltStore and BdStore | ensure-ready → init → hooks | `TestLifecycleCoordination_*` |
| **Mail** (`mail.Provider`) | beadmail, exec, Fake | Depends on beads store | No — not a lifecycle seam; conformance sufficient |
| **Events** (`events.Provider`) | FileRecorder, exec, Fake | None | No — provider conformance covers record, query, and watch behavior |
| **Managed beads lifecycle** (`cmd/gc`) | `ensureBeadsProvider`, `shutdownBeadsProvider` | ensure → init, stop after agents | Covered by beads lifecycle (exec spy) |

**Adding a new provider:** When adding a new implementation of any seam:
1. Run the conformance suite against it (mandatory)
2. If the provider has lifecycle dependencies (startup ordering, shutdown
   sequencing), add a coordination test using the `exec:<spy>` pattern
3. Update this table

## Test deadline rule

Any test timer that races a goroutine, exec, or socket start must be ≥ 10s.
Use `testutil.GoroutineRaceTimeout` or `testutil.ExecRaceTimeout` from
`internal/testutil/timeout.go`.

A sub-second constant for such a timer is a CI reliability defect: the
operation completes in < 1s on an idle machine but fails under CI CPU
saturation. The only exception is a timer that is itself the subject under
test (e.g., testing that a function honours a 100ms deadline).

### Floors, ceilings, and inputs

`GoroutineRaceTimeout` and `ExecRaceTimeout` are **floors** — the minimum a
deadline may be. They are not a target to set every wait to.

Some packages additionally define a **hang budget**: the point at which the
package gives up and declares a wait wedged. `cmd/gc` has one (`hangBudget` in
`cmd/gc/hangbudget_test.go`), derived from `GoroutineRaceTimeout` rather than
declared independently, so there is one source of truth. Which to reach for:

- **Does any assertion depend on how long the wait took?** Keep an explicit
  deadline and comment which bound it asserts. This is the "subject under test"
  exception above.
- **Is the wait purely a hang detector** — the real assertions come after it
  returns? Use the package's hang budget (`awaitClose`/`awaitCond` in `cmd/gc`).
  Sizing it is not a correctness knob: these helpers return the instant their
  condition is met, so raising the budget does not slow a passing run and
  lowering it does not make the suite stricter. It only changes how long a
  genuinely wedged test takes to report.
- **Otherwise**, use `GoroutineRaceTimeout` / `ExecRaceTimeout` directly.

Two things are never migrated to a hang budget:

- **A value the test feeds the system** — a timeout passed *into* the code under
  test defines the scenario being exercised, not how patiently the test watches.
  Widening one makes the test prove less.
- **The window of a negative assertion** ("nothing arrived within X"). There the
  window *is* the assertion; budget-governing it makes the test slower and
  weaker.

## Decision guide

| Question you're testing | Tier |
|---|---|
| Does `gc bd create` print the right output? | Testscript |
| Does `gc start` fail gracefully without tmux? | Testscript (`GC_SESSION=fail`) |
| Does `gc rig add` fail for a missing path? | Testscript (real missing path) |
| Does FileStore reject corrupted JSON? | Unit test |
| Does FileStore roll back after a save failure? | Unit test |
| Does concurrent bead creation avoid corruption? | Unit test |
| Does startup roll back if step 3 of 5 fails? | Unit test |
| Does a real tmux session start and respond to send-keys? | Integration |

## Dependencies

| Package | Purpose |
|---|---|
| `testing` (stdlib) | `t.TempDir()`, `t.Run()`, subtests, build tags |
| `github.com/stretchr/testify` | `assert` and `require` — cleaner assertions |
| `github.com/rogpeppe/go-internal/testscript` | Tutorial regression from `.txtar` files |

## Test doubles

No mock libraries. No `gomock`. No `mockgen`. Reusable test doubles are
hand-written concrete types kept beside the port they implement. Small
consumer-local stubs and function fakes may remain beside their consumer when
they are not reusable provider implementations.

### Reusable fast substitutes

| Double | Interface | Package | Strategy |
|---|---|---|---|
| `runtime.Fake` | `runtime.Provider` | `internal/runtime` | In-memory state + spy + broken mode |
| `fsys.Fake` | `fsys.FS` | `internal/fsys` | In-memory maps + spy + per-path error injection |
| `beads.MemStore` | `beads.Store` | `internal/beads` | Real logic, in-memory backing (also used by `FileStore` internally) |
| `mail.Fake` | `mail.Provider` | `internal/mail` | In-memory message state + broken mode |
| `events.Fake` | `events.Provider` | `internal/events` | In-memory event log + event-driven watchers + read/watch failure mode |

### Spy pattern

Some fakes also record calls as `[]Call` structs. Verify interactions only when
the arguments or ordering are the behavior under test; otherwise assert the
resulting state. Use a synchronized snapshot accessor when calls may still be
concurrent:

```go
sp := runtime.NewFake()
_ = sp.Start(context.Background(), "worker-a", runtime.Config{})
_ = sp.Attach("worker-a")

// Verify call sequence recorded by the fake runtime.
want := []string{"Start", "Attach"}
for i, c := range sp.SnapshotCalls() {
    if c.Method != want[i] { ... }
}
```

### Error injection strategies

Use the narrowest pattern that expresses the failure boundary:

**Per-path errors** (`fsys.Fake`) — fine-grained, fail specific operations:
```go
f := fsys.NewFake()
f.Errors["/city/rigs"] = fmt.Errorf("disk full")
```

**Modal errors** (`runtime.Fake`, `mail.Fake`) — whole-provider
unavailability. `events.NewFailFake()` fails reads and watches but still records
events because `Recorder.Record` cannot return an error:
```go
f := runtime.NewFailFake()
```

### Compile-time interface checks

An explicit compile-time assertion is useful for a provider or adapter:

```go
var _ Provider = (*Fake)(nil)
```

The conformance factory also proves interface assignability. Neither form
proves behavioral parity by itself; the shared conformance suite does.

### Fakes live next to the interface

Reusable provider fakes are exported types in the same package as their
interface. This makes them importable by cross-package unit tests (for example,
`cmd/gc` imports `runtime.NewFake()`). One-off stubs stay local to avoid growing
a global support API.

## The do*() function pattern

Many CLI commands use this split when command wiring and testable behavior need
separate owners:

- **`cmdFoo()`** — wires up real dependencies (reads cwd, loads config,
  calls `newSessionProvider()`), then calls `doFoo()`.
- **`doFoo()`** — pure logic. Accepts all dependencies as arguments.
  Returns an exit code.

Unit tests call `doFoo()` directly with fakes:
```go
mp := mail.NewFake()
_, _ = mp.Send("alice", "worker-a", "Build complete", "Ready for review")
code := doMailInbox(mp, "worker-a", &stdout, &stderr)
```

Testscript tests call `gc foo` through the real command construction path. Do
not introduce a `do*()` wrapper mechanically when a smaller injected function
or existing domain API is the clearer seam.

### When to use each

| I want to test... | Call |
|---|---|
| Pure logic with injected failures | `doFoo()` with a fake |
| CLI output format, exit codes | `exec gc foo` in txtar |
| That the factory wiring is correct | `exec gc foo` in txtar with `GC_SESSION=fake` |

## The executor interface pattern

When a function's **argument construction** is the behavior under test
(flag injection, command building), extract the subprocess call behind
an executor interface. This separates "what arguments are built" from
"running a real binary."

**When to use:** Code that constructs `exec.Command` arguments
conditionally (socket flags, env vars, flag lists). The test verifies
the args array, not the subprocess outcome.

**When NOT to use:** When the logic under test is the orchestration
sequence (which methods are called in what order). Use a narrow coordination
port or recording collaborator instead.

**Example:** `tmux.executor` — `fakeExecutor` captures the `[]string`
args passed to each tmux command. Tests verify socket flags, UTF-8
flags, and argument ordering without a tmux binary.

## Env var fakes for testscript

Testscript needs fakes too, but can't inject Go objects. The CLI has
factory functions that check env vars and return the appropriate
implementation.

**Current env vars:**

| Env var | Values | Factory | Used by |
|---|---|---|---|
| `GC_SESSION` | `fake`, `fail`, (absent) | `newSessionProvider()` in `cmd/gc/providers.go` | `cmd_start.go`, `cmd_stop.go`, `cmd_agent.go` |
| `GC_BEADS` | `file`, `bd`, (absent) | `beadsProvider()` in `cmd/gc/providers.go` | bead commands, `cmd_init.go`, `cmd_start.go` |
| `GC_DOLT` | `skip`, (absent) | N/A (checked inline) | dolt lifecycle in `cmd_init.go`, `cmd_start.go`, `cmd_stop.go` |

**Design rules for env var fakes:**
- The fake never reads env vars itself — the factory function does
- At most three modes per dependency: works, fails, real
- If you need more than two env vars to set up a test scenario, it
  belongs in a unit test, not testscript

## MemStore: real implementation, not a fake

`beads.MemStore` is not a test-only fake — it's a real `Store`
implementation backed by a slice. `FileStore` composes `MemStore`
internally for its in-memory state and adds persistence on top. This
makes `MemStore` usable both as a production building block and as a
test double for code that needs a `Store` without disk I/O.

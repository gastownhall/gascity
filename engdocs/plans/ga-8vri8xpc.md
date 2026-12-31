# A usable city bd entrypoint across homes and builds

Planning bead: `ga-8vri8xpc` · Defect record: `ga-6jjpix4f` / issue #10188
Priority: P2 · Planned: 2026-12-31
Design and regression base: `fcd6c055e8f41294f39a6bb190605041227c5f0d`

A command using another GC home or binary build can replace a city's shared bd
wrapper with a pointer into that caller's cache. The running controller then
uses another build's script; deleting the caller's home can leave its lifecycle
operations without an executable target. The repair keeps the shared entrypoint
usable and makes each gc process's script match its executing build.

The architect's full decision, code-path analysis and R1-R3 contract are on
`ga-8vri8xpc`, returned in mail `gcg-61527041`. This plan packages that decision;
it introduces no architecture choice. The separate startup-isolation repair
`ga-2ib11j4g` and process coverage `ga-3p69tz3b` remain independent.

## Evidence and priority

The architect reused the two-disposable-city reproduction on `ga-0vjdt0ti`:
an ordinary selected-city status command under another GC_HOME rewrote the
wrapper. The earlier `ga-5korc0` incident measured provider health failure after
a stale binary selected an older bundle. Issue #10188 describes the shared-volume
case; its current upstream state was not queried during this handoff.

Temporary-home deletion, cross-build upgrade windows and pod-specific target
visibility still need the proposed proofs. The architect's production mtime
observations have no identified writer and are not reproduction evidence. Keep
the existing P2 priority and normal admission. No operator-authority edge or
budget exception is requested.

## Required behavior

1. **City-local entrypoint.** Follow R1: materialize the complete bundled bd
   `assets/scripts/` set in the specified city-local digest directory. The
   stable generated wrapper keeps its path and executes a city-relative target.
   Stage and rename atomically, verify bytes on first materialization or find,
   and restore corrupted digest-named content. No pruning or home/cache pointer
   in files under the city's `.gc/scripts`.
2. **Each process uses its build.** Follow R2 at the specified three lifecycle
   exec sites and pack/order/doctor launches. Use the existing
   `GC_BEADS_BD_SCRIPT` plumbing with the architect's selected-city check.
   Preserve configuration, identity checks, provider pins, GC_BIN, and the
   environment contract. If city materialization is read-only, use only that
   process's own cache or expose the error. Never fall back to the shared
   wrapper or hide schema/version errors.
3. **Controller ownership.** Follow R3: only the city's controller replaces a
   healthy wrapper, after acquiring its lock. A supervisor applies this per
   managed city. Later readiness passes restore the controller's wrapper;
   visitors repair only the precisely defined unhealthy forms. Ownership is
   in-process state. No new owner/status file, config field, command, API or
   environment variable is introduced. Warm readiness retains a process-cached
   digest and one small wrapper read/compare.
4. **Compatibility and proof.** Preserve custom providers, non-bd cities,
   Windows native dispatch, the stable path and existing configured pins. Record
   named baseline RED and repaired GREEN evidence for applicable regressions,
   with compatibility controls distinguished from failing cases. Return
   contradictory evidence to the architect; do not call an unrun expectation
   RED. Run the required owning Bazel checks and update owning AGENTS guidance.
5. **Complexity.** Zero growth against the pinned gate base under the full pack
   rule: a green base requires a green canonical merge check. For a red base,
   quote base/merge rows with none worse and a measured complexity diff with no
   new/regressed row or deleted row for a still-live function. Judge printed
   measurements, not exit zero. Never edit `engdocs/complexity-baseline.json`.

The repair scope is the architect's specified materialization/controller
ownership, provider exec substitution, shell/environment plumbing and two
overclaiming comments. It is one coherent scope, so it remains ONE bead through
validator and builder; splitting test and implementation work would duplicate
the repair.

## Work package and dependencies

| Bead | User outcome | Intake | Owner sequence | Blocking prerequisite |
|---|---|---|---|---|
| `ga-1unl1kaw` | Keep the city bd entrypoint usable across caller homes and builds | `needs-tests` | validator, then builder on the same bead | None |

`ga-1unl1kaw` carries `source:actual-pm`, `plan:ga-8vri8xpc` and a same-store
`discovered-from` edge to this planning bead. The planning bead already traces
to the existing defect watch and startup diagnosis. No blocking edge is added
to either startup-isolation scope. Both repairs touch
`EnsureBuiltinRuntimeAssets`: whichever lands second rebases and verifies
integration against the first. No accepting P2 source change is commissioned.

## Architect's verification matrix

All outcomes below are requirements or expected baseline failures, not results
already measured by the design. Use the smallest owning proofs and admitted
disposable process tests; do not multiply the table into a Cartesian suite.

| Row | Setup | Expected baseline or control | Required repaired behavior |
|---|---|---|---|
| 1 | Same binary, city from home A, status from B | Wrapper names B's cache | Healthy wrapper byte-identical; no home path |
| 2 | Controller A, temporary caller T, delete T; wrapper health and gc stop | Proposed exit 127 | Both operations succeed |
| 3 | Builds N/N+1 with one script-comment difference; controller N, status N+1 | Wrapper names N+1 | Wrapper remains N; visitor uses own copy; both digests present |
| 4 | New controller followed by a pre-change binary | Controller operations use old script | Controller uses own build; next readiness pass restores wrapper |
| 5 | Builds N/N+1 with no controller | Second build rewrites wrapper | Healthy wrapper stays; each process uses own copy |
| 6 | Legacy wrapper; stop N, start N+1 | Compatibility control | Relative wrapper follows N+1; configured GC_BEADS unchanged |
| 7 | Missing/non-executable/replaced wrapper or deleted target | Compatibility controls | Any gc process repairs each unhealthy form |
| 8 | Custom provider, non-bd city, Windows native operations | Compatibility controls | Existing behavior; no non-bd materialization; platform evidence labelled accurately |
| 9 | Dolt status/start/restart/recover from N+1 against controller N, then foreign-city script override | Shared-target selection | N+1 copy and both helpers; foreign override ignored |
| 10 | Concurrent materialization; city path with space and dollar sign | Compatibility controls | Complete usable directory; no fsync-stall guard-skipped warning |
| 11 | Read-only scripts directory; script schema/version error | Compatibility controls | Own cache or loud failure; original error; no other build's script |

Private-home commands use the corrected operating recipe: executable and cwd
outside every city, `env -i`, allowlisted PATH, private HOME/GC_HOME, and explicit
`--city` on every routine gc invocation. Intentional foreign-environment cases
name only disposable cities. Retain open/mapped-file and foreign-log isolation
checks. No production probe or repair is requested.

## Accepted trade-offs and handoff

- Direct callers that gc did not launch follow the controller's build. A CLI
  upgrade reaches them at controller restart, not immediately. A controllerless
  city keeps its healthy wrapper until it breaks or a controller starts.
- Digest directories accumulate, about 285 KB per distinct build; pruning is
  outside this change. A pre-change binary can still replace the pointer until
  the new controller restores it. Rollback resumes the old behavior and leaves
  unused materialized content.
- Validator writes the real RED rows first, then relabels and hands this SAME
  bead to builder. No second implementation bead, test authoring by PM, live
  run by PM or additional architecture decision is needed.
- Keep `ga-6jjpix4f` open for actual verified implementation landing/upstream
  disposition. A design, local build or closed blocked work record is not that
  evidence. The architect's decision is retained on this planning bead after
  its planning phase closes.
- The publication pause remains: local work only, no push, PR or gh operation.
  Routing receipts must distinguish admission, route and target claimability.
  Tracker import is a skip-safe no-op: the documented importer is absent.

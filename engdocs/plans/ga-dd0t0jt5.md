# Safe cleanup after ZCode heartbeat expiry

Root: `ga-dd0t0jt5`

Child: `ga-0bni4bft`

Prepared: 2027-01-01 UTC

Source inspected: `920375bbb5a26afd35d380bd41b63fc9c32e16e2`

## User outcome

Finishing a long ZCode turn must leave unrelated processes alone after the
turn's heartbeat has expired. A heartbeat that is still the adapter's running
job must continue to stop and reap normally.

The finding is P3. It requires both a turn beyond the heartbeat lifetime
(four hours by default) and reuse of the expired heartbeat's numeric PID before
cleanup. Test settings can shorten that lifetime.

## Source and evidence

At the inspected commit,
`internal/worker/adapters/zcode/zcode-repl` saves the heartbeat PID when it
starts. The heartbeat can exit at its own configured maximum while the turn
continues. When the turn finishes, `stop_heartbeat` sends TERM to the saved
number, waits, and clears it. The cleanup caller uses the same function. There
is no running-job ownership check before that signal.

The investigator reports reproducing reuse with Bash 3.2.57 in a private PID
namespace: a two-second heartbeat limit, an eight-second turn, and a test-owned
bystander taking the expired PID. That bystander received signal 15 at turn
completion. PM read the reproduction driver and inspected the source; PM did
not rerun that experiment. The temporary reproduction directory is supporting
evidence, not a durable test dependency.

History identifies the heartbeat introduction at `a5e8598acbc`. Existing
`TestTurnHeartbeatExpiresBeforeTheChildCompletes` checks redraw expiry and
normal completion, but does not observe the cleanup signal attempt. The new
regression must detect that attempt even when the stale numeric PID would
otherwise yield a harmless failed `kill`.

The original finding's `discovered-from:ga-07c8r3ff` records provenance. That
record now tracks a separate tmux test's fake-pane PID repair. Its failure was
not caused by this heartbeat bug. This work neither depends on that repair nor
inherits its P0 priority or an admission exemption.

## Work package and dependencies

| Child | User story | Route | Priority |
|---|---|---|---|
| `ga-0bni4bft` | As a ZCode user, finish long turns without signalling an expired heartbeat PID | `needs-tests` to validator; the same bead then goes to builder | P3 |

The child has `discovered-from:ga-dd0t0jt5` and no blocking dependencies. Its
single-scope execution graph is acyclic. There is no separate implementation
successor, design task, architecture decision or rollup shipment.

Start from the actual recorded main baseline and re-read source/history at
intake. Preserve unrelated work that lands before integration. Do not stack on
the unlanded tmux sibling or duplicate an already landed fix.

## Acceptance

| Situation | Required observable behavior |
|---|---|
| Heartbeat expires and is reaped before turn completion | Completing the turn sends no cleanup signal to its saved expired identifier, including a reused PID |
| Heartbeat remains the adapter's running job | Turn completion stops and reaps it normally; no heartbeat or nap is orphaned |
| No heartbeat, including non-tty operation | No heartbeat cleanup signal is sent |
| Cleanup repeats | Cleanup remains safe |
| Turn completes or is interrupted | Replies, ready markers, session continuation and existing INT/TERM/EXIT behavior remain correct |

The new test drives the shipped script's cleanup path through the existing
real-script/stub-CLI/pty harness. It establishes actual heartbeat exit before
finishing the controlled turn, observes signalling or a strictly sandbox-owned
reused-PID bystander, and fails on the recorded baseline for the intended
expired-identifier signal. A copied replacement helper, fixture-cleared saved
state or merely observing that no process currently has the number is
insufficient.

Keep supported Bash 3.2 and modern Bash behavior. Record the actual interpreter
version and platform used. Existing Bash 3.2-shaped read shims and compilation
checks are compatibility controls, not actual Bash 3.2/macOS execution proof.
Use existing supported runtimes or CI paths for applicable platform evidence;
missing execution is reported as NOT RUN.

No command or process substitution, including `$(<file)`, may execute while
the signal traps are armed. This includes helpers defined before the traps.
Retain `TestNoSubstitutionsWhileSignalTrapsAreArmed`: its current lexical scan
starts at the top-level trap declarations, so any changed earlier helper must
also respect the invariant and receive meaningful coverage if needed.

Preserve the default intervals, finite lifetime and configuration validation,
tty-only redraw, rendering and existing interruption/termination tests. The
builder chooses the minimal Bash 3.2-compatible implementation. This scope
introduces no PID/status files, process-name-based ownership lookup, public
test hook, lifecycle/config/provider interface or heartbeat-policy redesign.

## Verification and fixture ownership

Validator records named behavioral RED against the exact unmodified production
baseline and passing controls. Builder makes the same assertions and controls
GREEN on the same bead. Record baseline/test/final commits, commands,
interpreter versions, named cases and PASS/FAIL/SKIP counts. Compilation or
setup failure, an empty filter, admission deferral and SKIP do not establish
RED or PASS.

Use Bazel target `//internal/worker/adapters/zcode:zcode_test`, with
`--test_env=GO_TEST_WRAP_TESTV=1 --test_output=all` for named evidence. The final
repair also satisfies the owning `AGENTS.md` and `TESTING.md` gates, package
suite, normal `make check`, active hooks and required BUILD regeneration.
Keep existing expiry, redraw, non-tty, malformed-setting, interruption and
clean-termination controls.

Fixtures own every signalled process and all cleanup. Use bounded controlled
turns, the stub CLI and private HOME. A real PID-reuse experiment belongs only
in an explicitly test-owned PID namespace/process sandbox with an owned
bystander. Never recycle or reserve host PIDs, write host PID-allocation
controls, target arbitrary/fixed live host PIDs or use broad process kills.
Ordinary-suite coverage must remain safe on a shared host. Follow the resource
ledger and ownership rules without reducing allowances or claiming waivers.

Complexity has zero growth against the pinned base. A green base requires a
green canonical-merge `make complexity-check`. Otherwise quote base and merge
rows with none worse, and run
`COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff`; its comparison header
and measured lines must show no new or regressed row or deletion of a function
that still lives elsewhere. Exit status alone is insufficient. Never edit
`engdocs/complexity-baseline.json`. Use the gate's actual pin, or outside a gate
the merge base with the target branch.

## Handoff

Commit and verify this plan before closing the PM root. Validator receives the
one child with its full acceptance and `Build:` scope, then relabels and hands
that same bead to builder. Ordinary P3 admission, round limits and publication
gates apply. Read routing and claimability separately; a refused admission
does not authorize a forced retry or manual implementation.

No external tracker/importer is installed, so tracker import is the formula's
skip-safe no-op and no tracker-sync manifest changes.

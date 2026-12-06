# Herdr pane ownership: bounded scope and release conditions

Work unit: `ga-cjb1oc4q` (D-F6-4). Programme: `gm-cq7md9`.
PM scope disposition: 2026-12-06. Architecture source: the five-part design
and **D-F6-4 DELTA RECONCILIATION** on the work unit.

## User outcome

Pane input, reads and non-Windows teardown should respect the incarnation a
session owns. A reused pane number or process id must not authorize an action
against another session. An unreadable identity must remain an unavailable
observation; it must not become proof that a session disappeared or that input
was delivered.

This plan accepts a bounded first slice of the architect's proposal. It does
not authorize test or implementation work before the landing checks below.
The same bead continues from design through validator and builder. Creating
separate test and build beads would duplicate its scope.

## PM disposition of the returned options

| Decision | Disposition |
|---|---|
| PD-1: native scope | Accept B-move for packaging. Move `paneID` verbatim into `provider_stop_windows.go`; keep the Windows Stop body byte-identical. Add or edit no Windows-only test body. Scope A has no native evidence owner or authorized execution path and is excluded. |
| PD-2: envelope | Accept the per-file, class and slice caps below as hard stops. Gross means added plus deleted lines, not net growth. |
| PD-3: list reach | Exclude L-opt. D2's H14 remains the ListRunning contract; this bead introduces no partial-list rollout or extra caller inventory. |
| PD-4: unknown input | Accept the architect's R-typed recommendation as the product requirement: Unknown Interrupt/SendKeys returns unavailable, never a successful no-op. Preserve the cause and the error class. The documented I-05 submit behavior fails fast instead of waiting and attempting a refused restart. No caller production edit enters this scope. |
| PD-5: order | Keep S1 as one PR, after F6 and D2 actually land. Do not split C2 into a second work unit or implement a private copy of D2's helper. |
| PD-6: agent mode | Exclude S2 until an authorized UA1 measurement establishes root-pid stability. No S2 bead, placeholder or held claim now. An unstable root means S2 is not built; a stable root requires a new PM scope disposition. |
| PD-7: live evidence | No live-run window, native operation, CI expansion or inherited F6 grant. N1, N2 and N4 remain separate evidence obligations. A skip is not a PASS. |
| PD-8: technical records | Approval here covers scope, evidence, envelope and ordering. OD-1..OD-6, the ADR and the rule remain PROPOSED technical records owned by the architect; no ADR/rule sync is authorized by this plan. Resolve their final consistency with B-move before an eventual validator handoff. |

The architect's offered fail-closed/no-timestamp design supplies the proposed
mechanism. This plan adds no competing technical design. An alternative to
those supplied semantics returns for an architect map before scope approval.

## One owner for each shared change

| Work | Owner and ordering |
|---|---|
| Identity pair, root classification and restored-shell recovery | F6, `ga-bfxv8q21`; actual-main condition `ga-chydi5kl`. |
| `serverEndpointAbsent`, `readFailure`, the error-bearing liveness seam, start uncertainty, typed gone read and fake-profile parity | D2, `ga-3pkqth5j`; actual-main condition `ga-5qqgzxd1`. D-F6-4 consumes `readFailure` and never duplicates it. |
| Proof carried through classification, input/read refusal, claim scan, non-Windows Stop gate and reap gate | This work unit, within S1. |
| Raw activity/status and `ownedBinding` | F7, `ga-8yic28h4`; use its accepted NOTE 7 contract. No ordering edge merely for shared filenames. |

Observation, input and reads reuse D2's dial-only absence classification.
Non-Windows Stop keeps its stronger existing `serverConfirmedDead` contract.
Unreadable identity never invokes the dial-only shortcut. ListRunning remains
outside this work unit. These are the architect's reconciled boundaries.

The second lander of F7 and this work owes the agreement test
`ownedBinding == (proof == proofRoot)` once both symbols exist. It belongs to
that lander's own envelope and creates no dependency by itself.

## Measurable acceptance

1. Preserve all five shapes and their controls: stale/renumbered pane id,
   reused pid with another start identity, registry precedence, live owned,
   and unknown/legacy. Registry proof retains precedence without a root probe;
   the corresponding unregistered mismatch refuses the action. Owned and
   permitted legacy fixtures remain positive delivery controls.
2. Mismatch and Claimed input/read cases perform no herdr action and return
   the method's specified absent answer with the architect's diagnostic.
   Unknown returns an error wrapping `ErrRuntimeUnavailable` with its cause,
   never `ErrSessionNotFound`; no failed read clears the binding. Confirmed
   endpoint absence follows D2's agreed classification. Resolve once per action.
3. Non-Windows Stop follows the complete architect A3 outcome table, including
   idempotence and the confirmed-dead-server override. It never closes a
   Mismatch pane. Legacy teardown requires the foreign-claim scan; scan or
   process-read failure preserves the binding. The reap rechecks ownership
   and stands down at another session's claim.
4. Record genuine RED, GREEN and the architect's meaningful compiling mutation
   evidence. A stub RED is not a mutation kill. Preserve the existing capability
   and Stop tests; do not trim controls, skip behavior rows or reduce coverage
   to meet the envelope. A filtered Bazel result requires each named literal
   `--- PASS:` line; an empty filter or SKIP proves no behavior.
5. Preserve the platform boundaries below. Add no interface, exported helper,
   other-provider/reset/timer scope, caller production change or role logic.
   Any repository rule requiring an additional owning AGENTS update returns
   for an explicit file/envelope amendment rather than silently adding a file.
6. Complexity has ZERO GROWTH against the pinned base. If the base's
   `make complexity-check` passes, the canonical merge check must pass.
   Otherwise quote base/merge rows with none worse, and require
   `COMPLEXITY_BASE_REF=<base> make complexity-diff` to print no `new:`,
   `regressed:` or `deleted:` still-live function. Inspect lines, not exit 0.
   Never edit `engdocs/complexity-baseline.json`. Keep the architect's budgets:
   paneFor 8, stopDecision/foreignClaim 10, claim helpers 6, reapExitedPane 8,
   recordedIncarnationAlive 6, refusalNote 3, unavailable 1; runCycle and start
   do not grow; new functions stay at or below gocyclo 20.

## S1 hard-stop envelope

Paths are under `internal/runtime/herdr/` unless written in full. Added and
deleted caps are checked separately at each commit boundary against the
pre-handoff pinned base, using `git diff --numstat BASE...HEAD`.

| File | Class | Added cap | Deleted cap | Gross cap |
|---|---|---:|---:|---:|
| ownership.go (new) | helper | 235 | 0 | 235 |
| attach.go | production | 5 | 5 | 10 |
| panebinding.go | production | 45 | 15 | 60 |
| provider.go | production | 50 | 40 | 90 |
| provider_stop_other.go | production, !windows | 10 | 0 | 10 |
| provider_stop_windows.go | production, windows, verbatim move only | 15 | 0 | 15 |
| ownership_test.go (new) | pure tests | 260 | 0 | 260 |
| ownership_provider_other_test.go (new) | !windows tests | 310 | 0 | 310 |
| ownership_stop_other_test.go (new) | !windows tests | 220 | 0 | 220 |
| ownership_live_other_test.go (new) | !windows live tests | 130 | 0 | 130 |
| panebinding_provider_test.go | shell fake only | 10 | 0 | 10 |
| internal/runtime/REQUIREMENTS.md | support | 5 | 0 | 5 |
| docs/reference/herdr-provider.md | support | 15 | 0 | 15 |
| internal/runtime/herdr-provider-design.md | support | 15 | 10 | 25 |
| BUILD.bazel | generated support | 5 | 0 | 5 |

Caps: 15 files, 11 Go files; Go +1,290/-60, gross 1,350. Production with the
new helper: six files, gross 420. Pure/behavior/live tests: four files, gross
920. Fake: one file, gross 10. Support: four files, gross 50. All files: gross
1,400. Existing test bodies edited: zero. New/edited Windows-only test rows: zero.

If this bead lands second after F7, the agreement test may add 30 lines to
ownership_test.go (its cap becomes 290); Go gross becomes 1,380 and all-file
gross 1,430, with the same file counts. This conditional allowance is solely
for that agreement test and must be identified in the measured receipt.

Exceeding a per-file added/deleted cap, class/slice cap or file count is a
STOP and return to PM with measured numbers. Any Windows-only test change,
additional Windows-only file or non-verbatim Windows move also returns to PM
and then mayor under the native-evidence protocol. Do not delete a shape or
control to fit. L-opt and S2 are not covered by these numbers. S2's proposed
90-line envelope remains unapproved until its own measurement and disposition.

## Platform and live evidence

B-move still touches one Windows-only production file. The unchanged Stop
body retains its current best-effort nil return, unconditional sidecar clear
and pane close, including a pane resolved as Mismatch or Claimed. The tree
kill keeps its existing start-identity fence. Windows pane-close ownership is
a documented residual; this slice makes no claim to repair it. Final ADR,
rule, REQUIREMENTS wording and user reference must carry that exception.

The architect's ledger identifies 54 existing Windows-only tests in 17 files:
17 name changed methods, 37 do not. Their native verdict remains UNVERIFIED.
Compile/link, Linux-injected shapes and Wine are not native execution. There
is no new or edited Windows-only behavior row for PM to waive; introducing
one requires a named evidence owner and an authorized path before scope changes.

The three new behavior/live `_other_test.go` files need explicit !windows
build constraints. The pure ownership_test.go is platform-neutral. The shell
fake flag does not edit the Windows fake or claim Windows behavior parity.

N1 (existing live suite/conformance), N2 (TestLiveOwnership) and N4 (lab
Phase C after deploy) remain owed in their own authorized execution path.
Readiness `ga-5elpiz28`, published GREEN, resolved D7 and a fresh mayor window
precede the investigator. Preserve the owned lab drivers, actual backstop
deadline, disk guard, main L0, T8 teardown, and mayor-reserved T10 decision.
This plan requests no host action and starts no lab.

## Release checks and durable dependencies

The source remains open, needs-pm and PM-routed, unassigned after this
disposition. Same-store blocking edges are:

- `ga-chydi5kl`: actual F6 landing, not its closed build.
- `ga-3pkqth5j`: D2 work order.
- `ga-5qqgzxd1`: actual D2 landing; this survives closure of the work order.

The landing trackers are records, with no assignee, intake route or sling.
PM owns their independent release checks and the consumer callback.

Before any validator or builder handoff, PM fetches main and records W1-W4:

1. W1: pin main and F6's final reviewed/PR head; prove actual merge ancestry,
   or identify the squash/rewrite landing and compare content file by file,
   explaining any later changes. A changed blob without that explanation is
   a return, not a landing claim.
2. W2: verify non-test startGuard, classifyBinding, classifyRoot, probePaneRoot,
   errRootIdentityUnknown, rootOwned, rootMismatch and bindingMismatch, plus
   pane_identity.go, on that pin.
3. W3: each of TestClassifyBinding, TestProviderRootIdentityUnknown and
   TestStartReplacesRestoredShellPane has its literal named Bazel PASS on the
   exact pin. No zero-match run, compile-only result or SKIP satisfies this.
4. W4: append the pin, final head, ancestry/content/PR evidence, symbol counts
   and named PASS lines to ga-chydi5kl before releasing it.

Apply the same actual-landing standard to D2 in ga-5qqgzxd1: its three shared
symbols, its final accepted behavioral rows and unchanged
TestFakeProfilesMatchTheirBackends must have named PASS evidence on the
eventual base. D2 retains K5's inventory and its own scope decisions. Resolve
the final technical-record consistency noted in PD-8 before handoff. Re-read
the consumer's current phase before authoring; no closed bead substitutes
for landing, and no reverse dependency blocks F6 or D2.

Only then relabel and sling this SAME scope needs-tests to the validator;
the validator hands the same bead to the builder. Preserve normal admission,
budget, rounds and pilot limits. Read back route and target-own claimability
before claiming it is queued. Do not close this content bead for a plan alone.

Eventual implementation uses Bazel, default-config nogo, make bazel-sync for
new files/imports, make check, docsync for the public reference, and the
actual touched-scope gates. Required live/native evidence remains separately
accounted for. This planning change authors no production code or tests.

## Current evidence

On fetched origin/main `5fbb9d20a0de6368a97511a5cab37ea10db7d931`, F6 head
`e18412e91da83b7afcafbe7c167d6b8ebdcdd0bf` is not an ancestor; each of the
eight F6 patterns and the three D2 patterns is absent, as is pane_identity.go.
F6 review `ga-4hwn39d9` is open. W1/W2 do not hold, and W3 was not run against
absent tests. Neither landing tracker is satisfied and no validator/build
handoff is authorized now.

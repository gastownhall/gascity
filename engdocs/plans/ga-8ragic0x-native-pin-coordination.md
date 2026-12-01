# Plan: reconcile the native shared-server pin API

PM root: `ga-8ragic0x`

Source: architect ruling on that bead, 2026-12-01; current main at intake
`b23d0b941e821abcfac61999435abe5e7e01cebc`.

## Decision and work ownership

Keep the init implementation's ordered-pair API. INIT PR #9699 lands first;
the original config build `ga-dio5jg1p` is reopened for the compatibility
rework. Its existing script-oracle tests already cover the behavior. There
is one implementation scope, with the narrowly authorized test-loop edit;
no duplicate builder or validator task is created.

The API, exact edits and merge resolution are architect decisions, not PM
design. The canonical file is `cmd/gc/provider_owned_native_pin.go`, git blob
`663738a56430365bf318f42503d8e51d65842608`, returning ordered name/value pairs
as `[][2]string`. The order matches the script's exports:
`BEADS_DOLT_SHARED_SERVER=0`, then `BD_DOLT_SHARED_SERVER=false`. Both callers
apply them only to the child environment.

| Record | Role and disposition |
| --- | --- |
| `ga-bu9gyjjq` / review `ga-d6t9e152` / deploy `ga-dj8569x1` | Existing INIT work; no change from this ruling |
| PR #9699 | Published INIT head `3c4127858fd3c62d939eca03f8ccd39b52f97491`; draft hold's API exit is satisfied by the ruling; mayor owns ready/MPR/current-CI decisions |
| `ga-8qlwhaqu` | Unrouted landing-condition tracker; mayor closes after the actual-main witness |
| `ga-dio5jg1p` | Reuse the original config scope, after that witness; fresh branch/head, review and complete gate |
| `ga-8ragic0x` | Retain failed deployment history and this PM package; retire the obsolete deployment attempt, never report its old gate as PASS |

The blocking edge is same-store:

```text
ga-8qlwhaqu (INIT actually landed) -> ga-dio5jg1p (config rework)
```

The existing landed mirror guard remains the config build's other
prerequisite. Origin links are not blocking edges. The release parent's
existing dependency on the original config build continues to represent its
behavioral shipment requirement.

## Landing witness and order

At intake, PR #9699 is OPEN/draft at the unchanged published head above.
Main lacks the pin file. A gate PASS, closed build/deploy, draft removal or
the API ruling alone is not a landing.

Mayor owns the tracker exit through the existing MPR/publication path:

1. Verify #9699 MERGED, record its merge/squash SHA and show it reachable
   from freshly fetched `origin/main`.
2. Read the main pin file and verify its exact blob above, one helper
   declaration and one helper mirror marker.
3. Record that evidence and close `ga-8qlwhaqu` truthfully as a resolved
   coordination condition. The tracker is never slung or claimed as work.

PM elects to wait the entire config rework for this base, rather than use
the ruling's optional pre-landing preparation of edits (a)–(c). This avoids
preparing another branch whose final base immediately changes. No person
holds a build claim to watch the landing.

The ruling does not invalidate INIT's review/gate on account of the API:
reviewed source is `50bd81fdf606a7e1f26bc190d8de805f5944d97c`, published head
includes its gate record, and clearance is bound to that head. It is not a
waiver of current CI, merge freshness or MPR. Mayor has the concrete ruling
and tracker receipts; PM performs no ready/merge operation.

Reverse order is a mayor-only fallback, not the default. It changes INIT's
head and therefore needs its own new review and fresh gate; return that
coordination to PM/architect instead of clearing the wait locally.

## Config rework and preserved behavior

The config source
`77d65dd516194173d60a21be99f4fd2d2abf989e` is provenance for the original
change. Its PASS under `ga-4j0rgsht` does not authorize a changed head.
Prepare the rework on the landed INIT base in a fresh branch, preserving
the original reviewed branch and failed-gate artifact. No force-push of the
old reviewed branch is needed.

The existing build's notes and acceptance field carry the full rework
contract from ruling 2(a)–(f):

- Use the exact INIT pin file; on the final base it comes from main rather
  than being a second config-owned copy.
- Adapt the Windows run-bd caller to consume each pair through its existing
  child environment setter.
- Change only the authorized three-line pair iteration in the validator's
  config acceptance test. Compare against test commit
  `7c6a97d77199e3f7185368e83fea7fa1a82c95bd`; preserve its length check,
  script execution, comparison and all other assertions.
- Keep one pin row in the mirror table. Its checker sees a map, so it
  cannot establish that duplicate source rows are absent.
- Regenerate `cmd/gc/BUILD.bazel` with `make bazel-sync`; do not hand-merge it.
- Resolve the shared Windows file's tail exactly as ruled: no
  `isDirectory`, `firstLineAfter` or `isRegularFile` declaration there; one
  `isDirectory` in init, one `isRegularFile` in config; no declaration of
  `firstLineAfter` or `configDoltModeKey` anywhere. Preserve the config text
  helper moves and INIT's behavior/tests.

No script or guard-checker edit, alternate API, shared-env-setter cleanup,
unrelated validator-test edit or extra Windows-only test is included.

## Required evidence on the new merged tree

The architect's P1–P6 predicates remain exact acceptance:

| Predicate | Evidence |
| --- | --- |
| P1/P2 | One pin helper declaration, one helper mirror marker, exact whole-file blob |
| P3 | Exactly one `pin_proxied_shared_server_off` source row in the mirror table |
| P4 | Only the two permitted file-helper declarations in their intended files; no conflict markers or obsolete declarations |
| P5 | Regenerated BUILD files; repeated synchronization leaves no diff |
| P6 | Windows go/packages type-check of base and canonical merged rework, with tests, no new error and none in either build's changed/added files |

All original behavior is still required. The three named config,
scope-classification and shared-pin oracle tests and
`TestNativeBdProviderMirrorsTheScript` must show actual named PASS under
Bazel. Keep the original default-config target, resource constraints,
`make check`, active staged/pre-push gates and Windows proof limits. A
filter matching nothing or a skipped owned test is not a pass.

Complexity is zero growth against the pinned gate base. Use the green-base
shortcut, or measured base/merge check output with no worse row plus
`COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff` with no new,
regressed or deleted-still-existing function. Never edit the feature
complexity baseline.

The adapted validator test needs a fresh review comparison, and the new
head needs a NEW review PASS and a FRESH complete gate on the INIT-containing
base. The earlier criterion-3 run was stopped when criterion 2 failed; it
is incomplete, not a reported test failure or partial successful evidence.

Proof text must distinguish Linux oracle behavior, Windows type-checking
and Windows runtime. Nothing in this PM work or the architect's text merge
ran on Windows or built the new merged result. No clean Windows-build or
Windows-release claim follows from type-checking.

## Delivery boundary

Windows-first operator provenance stays with existing `ga-6mn5ae52`; it
does not waive evidence or merge guardrails. INIT's published head and
reviewed artifacts are preserved. The failed-gate local record
`4b5e3dc027ed19a39da647c15d0135de859cfa2e` remains history. After PM publishes
and verifies this plan, the obsolete deploy attempt is closed as abandoned,
the same original config bead is reopened/routed for rework, and its
landing wait remains visible and unclaimed until its source prerequisite.

This plan changes no implementation or test. Publication, routing,
claimability and verified mail receipts are recorded on the work beads;
they are separate from future code, gate and shipment evidence.

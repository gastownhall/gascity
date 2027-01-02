# Preserve a buffered Discord message during refused replay

Root: `ga-9fn8ss85` · Priority: P3 · Date: 2026-12-31

A Discord redelivery can erase a message that is waiting for gc to recover.
The replay thread holds an ingress process lock while delivery retries. Before
checking that lock, the redelivery path can reclaim the receipt, replace its
targets with an empty list and mark it processing. It then returns duplicate.
When replay ends with a refused connection, its intended no-write behavior
leaves that overwritten receipt behind.

This is a narrow follow-up to an approved change, not a regression on public
main: main does not yet retain refused messages. Keep the existing predecessor
review and delivery nonblocking.

## Repository and source

Implementation belongs to **`gastownhall/gascity-packs`**, in
`discord/scripts/discord_gateway_service.py` and its tests. This plan alone
lives in the sanctioned Gas City PM worktree. The two repositories have
different test gates; a Gas City plan check proves no Discord implementation.

| Record | Exact source or state read |
| --- | --- |
| Accepted predecessor | `8ab4e5db5e0fd0b050cbb6307c97314183988e61`, branch `builder/ga-17nmymf4` |
| Review | `ga-9n5rbeio`, closed/PASS; the reviewer reproduced the race with a real refused connection |
| Existing publisher | `ga-b4bkot9n`, open, deploy source is that predecessor |
| Public pack main | `d2eca32560b1669c20eca3fd1f20cdeaaf4b163c`, independently read at 2026-12-31 17:41 UTC |
| Source-order result | Original ancestry check returned 1; actual main lacks the refused-replay preservation handler |

PM read the committed reclaim and replay paths, existing review evidence and
the pack CI definition. No pack test, Python import, service action or live
working-tree change was performed. The review's historical 488 Discord passes
are not RED/GREEN evidence for this follow-up.

The reviewer identified the sequence around predecessor lines 2259 and 2283
in `process_inbound_message`, and the refusal handler around line 1301 in
`replay_buffered_ingress_deliveries`. Resolve current line numbers at build
time. Existing per-request retries can keep replay in flight for about 62
seconds; changing those timings or the outage policy is outside this scope.

## Work packages

| Bead | Scope | Owner and current state |
| --- | --- | --- |
| `ga-4x0ajijb` | Verify the predecessor's actual landing on pack main | Concrete PM checkpoint, preassigned/open with native defer to **2027-01-01 17:00 UTC**; no active claim or immediate sling |
| `ga-1tk2bohv` | Test and correct the replay/redelivery receipt race | Intended `needs-tests` → validator → same bead to builder; currently open/unassigned/unrouted parent record, intake off |

This one bounded bug needs one implementation scope and one source-order
witness. No separate coverage project, implementation successor, design task,
rollup or unrelated documentation scope is created. Both children carry
`discovered-from` edges to the root.

The execution edge, read back in the same Gas City bead store, is:

```text
ga-1tk2bohv (one test-first fix)
  blocked-by ga-4x0ajijb (actual pack-main landing witness)
```

The witness has no blocking edge to the publisher: a publishing bead can close
before merge. The dependency cycle audit returned no cycles.

## Acceptance and build boundary

1. On the actual landed pack base, a deterministic test starts with a buffered
   ingress receipt, holds its replay in the refused-connection path, and
   redelivers the same Discord message through the real entrypoint. The
   duplicate path must preserve the buffered target/message, original
   idempotency key and replay-attempt state. It must not erase another target
   or leave the held delivery as `processing` with `targets=[]`.
2. After the refused replay exits, the original buffered delivery remains
   eligible. A later controlled successful replay delivers it once under its
   original key. Use bounded coordination fixtures rather than a timing guess
   or a 62-second sleep as the observation.
3. Record named assertion-level RED before the correction and GREEN after it.
   Reversing the receipt-preservation correction must fail a named regression.
   Keep existing refused-replay/no-attempt-spent, normal duplicate/reclaim,
   success and fanout controls. A timeout, dropped connection or other unknown
   result must not become a definitely-unsent replay; terminal outcomes retain
   their current behavior.
4. Correct only receipt consistency in the observed reclaim/replay scope and
   its tests. Preserve existing lock policy, retry/backoff, retention,
   idempotency, authentication and message routing. Do not amend the accepting
   predecessor, its passed review or its current delivery.

All Discord tests and imports must run under **`env -i`** with isolated HOME
and temporary receipt data, without `GC_CITY_ROOT` or inherited live-city and
provider credentials. The reviewer found that inherited city context can make
these tests write live Discord data. Use the approved isolation/network
fixture so the live gc API is unreachable. No real Discord message, service
restart or live data operation is authorized.

Use the role's approved isolated cross-repository workflow and keep the session
gc-visible. `/home/jaword/projects/gascity-packs` is read-only source provenance,
not an implementation destination. Report a concrete isolation/workflow blocker
instead of editing that live primary checkout or the Gas City code repository.

Pack CI pins Python **3.12.16**. The implementation runs the focused gateway
regression, `discord/tests`, and applicable repository CI checks under the
isolated environment. Read the pack's current CI and owning rules at start.
Do not substitute the Gas City plan's Bazel run for pack evidence or change
unrelated modules and registry pins to make this fix pass.

Any Gas City complexity criterion is zero growth against its actual pinned
base, following the full complexity rule; an absolute green claim against a
red baseline is insufficient. This plan authorizes no change to
`engdocs/complexity-baseline.json`. The Python implementation follows its own
repository's actual quality gates.

## Landing witness and resume

At the native checkpoint, read the current predecessor phase and public pack
main. Prove the original commit is an ancestor or independently prove its
accepted squash-equivalent receipt/replay behavior on the exact main SHA.
Helper names, a branch tip, review PASS, a PR or a closed publisher alone do
not establish that exit.

If absent, retain the same witness, release any active claim and set the next
dated P3 checkpoint, normally the next day. No polling loop, extra plan or
early build. If the predecessor is abandoned or narrowed, rescope this same
follow-up from evidence.

After positive proof, append exact main/PR/source evidence to both records,
close the witness, remove the implementation child's temporary parent-record
label, restore `needs-tests`, and normal-sling that same child to
`gascity/validator` with `--nudge`. Read back route/label and independent target
visibility before claiming it is queued. The same bead later reaches builder.

Until then the child stores `pm.resume_label=needs-tests` and
`pm.resume_target=gascity/validator`, with no active intake or route. This keeps
the witness effective while the deacon ignores blockers (`gm-nrzzf4`). No
visibility miss permits an admission retry or changes to another outcome.

The checkpoint is a concrete preassigned future PM action, not an in-progress
tracking claim or a reserved build slot. At packaging, neither child is slung
or admitted to an implementation stage. Normal future admission and
publication rules still apply. Prior pack PR #625 is related context; this
follow-up does not close or modify that earlier work.

Before closing the planning root, commit this exact artifact and recheck it
tracked and clean. Normal Gas City documentation hooks and required checks
validate the plan. No implementation, runtime success or shipment is claimed
by those checks.

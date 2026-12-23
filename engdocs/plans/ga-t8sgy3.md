# Plan: bound city-config composition for short mail and session commands

Root: `ga-t8sgy3` · Priority: P1 · Goal class: bug

Public issue: [#7166](https://github.com/gastownhall/gascity/issues/7166)

## User impact and decision

The mayor's December profile reports 22 full config loads for `mail count`,
14–15 for `mail read`, and 11 for `session list`. Under the reported host
load, short CLI calls take 15–54 seconds and hook/slings time out. These are
reported measurements; PM has not repeated the live profile.

The architect's ruling is in the root notes, based on main
`72ea1ccb9349d1be71a5c1b73c8f8bc6f5f5ecf1`. PM selects its narrow option A,
including `mail inbox`. Reuse the existing invocation memo for the selected
short commands and preserve its explicit lifetime and isolation contracts.
The product target is at most two real full compositions per invocation.
Predicted source-level counts are not measured performance results, and
meeting that count alone does not prove hook timeouts are gone.

## Work package

| Bead | User story | Initial route | Scope |
| --- | --- | --- | --- |
| `ga-ddkgya6o` | As an agent, mail and session commands compose city configuration at most twice per invocation | `needs-tests` → validator | Regression tests and the architect's narrow implementation remain on this same P1 bead. |

The child includes the full architecture ruling and both `Build:` and
acceptance notes. One coherent scope needs no second implementation bead,
inter-child edge, design handoff or rollup-ship bead. Its only dependency is
nonblocking `discovered-from:ga-t8sgy3` provenance; the graph is acyclic.

## Architecture fixed by the ruling

The architect specifies four changes, with the existing memo as their owner:

1. Open an invocation scope from `run()` for exactly `mail count`,
   `mail read`, `mail inbox` and `session list`. The helper returns a no-op
   for other commands and scope closure is deferred across every exit.
2. Skip eager pack-command discovery for the core `session` command.
3. Read the file-store prefix through the composed-config memo.
4. Instrument the actual `internal/config.LoadWithIncludesOptions` entry,
   including callers that bypass the CLI memo wrapper.

The deliberately isolated storage-routing composition remains direct and
accounts for the allowed second load. Retain the existing filesystem/option
key, successful-only caching, shallow caller copies and shared nested
config/Provenance no-write-through rule. No new cache, broad opt-out policy,
light rig reader or configuration-threading redesign is in scope.

Only one-shot verbs with no serve/poll/follow loop and no configuration
write/read cycle may enter the allowlist. Long-lived hosts must continue
observing edits. Update the memo's owning contract and any applicable
`AGENTS.md` if its boundary changes.

## Measurable acceptance

1. Count deltas at the real composition entry, including root construction
   and direct loads. After warming builtin caches, each opted-in invocation
   on unchanged valid fixtures composes at most twice. Serial controls with
   the optimization absent exceed two for the three headline local paths;
   observe genuine pre-fix RED before implementation. Wrapper hit counts
   alone are insufficient evidence.
2. Preserve correct city/rig identity, stdout, stderr and exit status for
   city-root, rig, sanctioned worktree and outside-city explicit-context
   calls. Cover `GC_DIR`/cwd fallback, site bindings, includes/packs and
   `--rig`; each context retains its own correct answer.
3. Cover file and bd stores, builtin and fake exec mail providers, and
   session API and local fallback. Use separate sacrificial mail fixtures
   for destructive control/candidate reads. The command matrix includes
   `mail count`, `mail read`, `mail inbox` and `session list`.
4. Scope ends on success and failure. Successive invocations see config
   edits; distinct cities do not leak into each other. Broken includes
   retain their error/nonzero behavior. Failed loads and repair paths are
   not cached, hidden or replaced by empty/default answers.
5. Audit widened consumers for mutations through shared nested config and
   Provenance. The architect's equality canary is required for every
   opted-in verb: first establish that two fresh compositions agree, then
   compare retained memo entries with a fresh composition after the verb.
   A text search for indexed writes is insufficient.
6. Preserve existing memo option/FS/error tests without duplicating them.
   Prove the allowlist resolves to real command paths and excludes
   long-lived operations. Named regression tests pass after the fix, and
   disabling the guard/optimization reproduces the count failure.
7. Report deterministic counts separately from bounded interleaved wall/CPU
   measurements, including host load and fixture shape. Do not consume
   another recipient's unread mail or equate composition reduction with a
   measured timeout resolution.
8. Run named Bazel checks, then
   `bazel test //cmd/gc:gc_test //internal/config:config_test`, `make check`,
   `make bazel-sync` for new files/imports and normal hooks. Check actual
   PASS evidence for filtered runs. Preserve API/dashboard gates if scope
   reaches them; the approved source changes do not require that expansion.
9. Complexity has **zero growth against the pinned target/gate base**;
   never edit `engdocs/complexity-baseline.json`. A green base requires a
   green merge check. With a red base, compare rows and real diff output:
   no new/regressed row or deleted function still existing elsewhere.

## Related work and ordering

Contributor PR [#7832](https://github.com/gastownhall/gascity/pull/7832)
proposes a broader every-one-shot policy and was OPEN/conflicting when
checked. PR [#9469](https://github.com/gastownhall/gascity/pull/9469) defines
freshness and was OPEN/clean. Neither blocks this child and PM has not
commented on, reviewed or changed either contribution.

If #9469 lands first, the ruling says this work is compatible. If #7832
lands first, rebase and retain only still-needed discovery, prefix,
instrumentation and test work. Check current source before rebuilding any
already-landed part. The implementation PR says **Refs #7166**, rather than
closing the broader issue, and identifies both related PRs without
unsolicited contributor comments or mentions.

Timeout increases, fail-open changes, dependency-pin reversions, other
commands' counts and folding storage-route isolation are outside this scope.

## Completion and handoff

PM commits and publishes this plan on its own branch, verifies the exact
document is tracked and clean, and closes the root for completed planning.
PM slings the child to `gascity/validator --nudge`, reads its route and
target-own ready visibility, and mails a receipt limited to those facts.
The validator authors RED tests and passes **the same child** to the
builder as `ready-to-build`. Planning completion is not an implementation,
performance, review, deployment or shipment claim.

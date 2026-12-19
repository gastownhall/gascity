# Plan 0001 — Docs quality improvements

**Status:** Active as of 2026-12-15. Items 1 and 2 shipped in
[#4148](https://github.com/gastownhall/gascity/pull/4148). Items 3, 4,
verification of 5, item 6 and the vocabulary comparison remain open.
See the [release documentation plan](../../engdocs/plans/release-documentation.md)
for the 1.5.2 upgrade, agent setup and team Quickstart on
[unmerged PR #10052](https://github.com/gastownhall/gascity/pull/10052).

**Source:** fresh comparative assessment of the Gas City docs vs the beads docs
(2026-07-10). The gaps below were validated against the live corpus; the
back-ported items come from beads' docs machinery.

## Context

The docs program (PRs #3168, #3461, #3539) gave `docs/` disciplined IA, prose
doctrine, 16 concept diagrams, generated-at-source reference, and CI gates. A
side-by-side assessment against the beads project surfaced the remaining gaps
(items 1–5) and two beads strengths worth adopting (items 4 and 6 draw on them).

**Settled decisions (recorded so they are not re-litigated):**

- **Hosting stays Mintlify.** The Starter tier covers everything the site uses
  today; beads is being ported to Mintlify separately (in the beads repo), so
  both projects converge on the same hosting and authoring conventions.
- **Versioning.** The 1.0 milestone has passed. #10052 identifies the
  release in a banner and links to the tagged reference. A version
  switcher remains a proposal.
- **Deferred: splitting `understanding-formulas.md`.** The page is dense
  because it is earning its density; revisit only on reader complaints.
- **Deferred: more terminal screenshots.** The diagram-first stance is right;
  add screenshots only where a specific flow demonstrably confuses readers.

## Work items

### 1. FAQ page (finished)

The [FAQ](../../docs/getting-started/faq.md), navigation and landing page
links shipped in #4148. Its verification record covers Mintlify rendering
and docsync. The 1.5.2 revisions were also rendered on #10052.

A comparison-first FAQ in Getting Started, modeled on the beads FAQ's
newcomer-conversion framing. Questions grounded in existing pages (link, don't
re-explain): why not just an interactive coding-agent session; why not a bash
loop or CI; relation to Gas Town; do I need tmux/dolt; which coding-agent CLIs
work; do I have to write Go; what survives a crash; license.

- New page `docs/getting-started/faq.md`; add to `docs.json` nav (Getting
  Started group) and to the page list on `docs/index.mdx` (the section
  Overview).
- Every claim fact-checked against the page it links to.
- **Acceptance:** `make check-docs` passes; page renders in `./mint.sh dev`.

### 2. AI-friendliness config (finished)

The [agent index](https://docs.gascity.com/llms.txt) is live. The
[site config](../../docs/docs.json) uses the canonical domain and has no
`contextual` menu. The navigation checks pass.

- **Decision (2026-07-10): no `contextual` menu.** It was added on this
  branch and rejected on review — redundant with `llms.txt` (agents ingest
  the corpus or fetch any page as markdown by URL) and visual clutter on
  every page. Do not re-propose the copy-page/open-in-X menu.
- Keep `logo.href` at `https://docs.gascity.com`.
- **Acceptance:** `docs.json` still validates (check-docs nav tests pass).

### 3. Dashboard screenshot pass (needs Chris in the loop)

[The cockpit](../architecture/city-cockpit.md) shipped. The
[dashboard page](../../docs/getting-started/dashboard.md) still has no
screenshots. Run the dashboard against a live city, capture the main views,
embed annotated screenshots. Per the docs skill, images cannot be reviewed in a
text diff — capture, show Chris each one, commit only on approval.

- **Acceptance:** dashboard.md shows the primary views; images approved by
  Chris before commit.

### 4. Troubleshooting expansion (ongoing)

The [diagnosis index](../../docs/troubleshooting/index.md) covers failed
startup, Dolt bloat and backup cleanup. The [endpoint runbook](../../docs/runbooks/managed-city-endpoints.md)
also covers connection recovery. Check for gaps around `issue_prefix` on
first boot and idle CPU use before adding pages. Session loops, duplicate
dispatch and idle work still lack dedicated walkthroughs. #10052 covers
two narrower 1.5.2 symptoms, [refused step notes](../../docs/getting-started/troubleshooting.md#a-workflow-step-refuses-notes)
and [stalled finalization](../../docs/getting-started/troubleshooting.md#finalize-workflow-is-stuck).

Adopt beads' pattern-coded runbook shape. The issue tracker was mined
(2026-07-10, most-discussed issues) and five recurring failure themes fell
out — these are the candidate Diagnose pages, in rough frequency order:

1. **Fresh city won't boot / `issue_prefix` not seeded** — `gc init` +
   `gc start` leaving a non-functional install; `gc sling` and
   `gc session attach` failing on clean installs.
2. **Dolt/bd resource usage and connection failures** — idle cities running
   bd subprocesses continuously, battery/CPU drain, dolt server port drift
   and stale runtime state breaking bd connections.
3. **Stuck sessions and reconciler loops** — drain-log loops from orphaned
   in-progress beads, sessions ignoring unread mail, config-drift draining
   active sessions; distill the user-facing half of
   `engdocs/contributors/reconciler-debugging.md`.
4. **Pool dispatch anomalies** — two sessions executing the same bead,
   spawn-without-assign, implicit pool agents clobbering a shared worktree.
5. **Idle city consuming resources / bead leaks** — excess agent activity
   with no work pending.

Write user-facing Diagnose pages for the top 3–5, each following the
existing walkthrough shape (symptom → confirm → cause → fix → verify).

- **Acceptance:** each new page follows the existing Diagnose walkthrough
  shape; `make check-docs` passes.

### 5. Docs-autofix bot for generated docs (verification open)

The [workflow](../../.github/workflows/docs-autofix.yml) and
[allowlist](../../scripts/docs-autofix-push.sh) shipped. #4148 records
lint and a deliberate drift test. [#9488](https://github.com/gastownhall/gascity/pull/9488)
shows the [fork comment](https://github.com/gastownhall/gascity/pull/9488#issuecomment-7144268468).
The bot's same-repository path still needs evidence. Link the failing
Bazel run, the bot's regeneration commit and the checks on that new SHA.
A successful workflow with no patch to apply does not exercise the push.

Beads' `.github/workflows/docs-autofix.yml` pushes the regenerated-docs commit
to a stale same-repo PR instead of just failing CI. Port the pattern for this
repo's `cmd/genschema` outputs (`docs/reference/cli.md`, `config.md`,
`schema/*`). The security model is the non-negotiable part: never execute PR
code, anchored path allowlist, fork PRs get a comment with the regen recipe
instead of a push.

- **Acceptance:** workflow lints (`actionlint` if available); dry-run
  reasoning documented in the PR description; behavior verified on a real
  stale PR after merge.

### 6. Ecosystem page (low priority)

A "Related projects / articles" page modeled on beads' `RELATED_PROJECTS.md` /
`ARTICLES.md`. The [Beads Mintlify config](https://github.com/gastownhall/beads/blob/main/docs/docs.json)
has landed. The page and reciprocal links are still open.

## Cross-repo coordination

The [Beads docs skill](https://github.com/gastownhall/beads/blob/main/.claude/skills/beads-docs/SKILL.md)
now describes both projects' usage. Complete the comparison for molecule,
formula, wisp and gate in `.claude/skills/gascity-docs/SKILL.md`.
Gas City treats molecule and wisp as v1 implementation details. Beads
exposes them as user concepts.

## Completion

On completion: archive to `specs/plans/archive/` via `git mv`; distill anything
permanently true (e.g. the contextual-menu config convention, the autofix-bot
security rules) into the gascity-docs skill or AGENTS.md; sweep for
unimplemented items per the spec-lifecycle conventions.

# Repair hyperscale configuration and guard shipped examples

Root: `ga-3hj3lcix` · Priority: P3 · Intake: 2026-11-28.

Users copying the hyperscale example inherit `workspace.isolation`, which has
no corresponding configuration field. Repair that example and catch the same
defect across shipped example configurations in the normal Bazel suite.

## Evidence and scope

- Reviewer mail `gcg-18185217` identified
  `examples/hyperscale/city.toml:16` outside the Kubernetes repair's scope.
  The mayor placed that finding in this root bead.
- Intake base: `ef23c881d38ba5b11a5d4b68909b9d62a90e3452`. HEAD and
  `origin/main` matched GitHub's main ref after the freshener's fetch timed
  out. The invalid key remains present; no workspace isolation field exists.
- History places the key in the original hyperscale example,
  `10c18aa90f0`. This is a shipped-example repair, not a new config feature.
- The related Kubernetes repair has passed review as `ga-c7fz7c4s` and is
  with deployer as `ga-1mbc9945`, at reviewed source `431a433ea1ec`.
  Do not expand or rewrite that reviewed branch.
- `test/acceptance/example_cities_test.go` already discovers example cities
  in the acceptance tier. `internal/config/storage_example_test.go` loads
  one shipped example in the normal suite. Extend suitable existing coverage
  rather than adding another end-to-end initialization suite.

Two implementation scopes keep the immediate repair independent of broader
coverage and of the Kubernetes landing. Each is one test-first bead, passed
from validator to builder without creating a second implementation bead.
A third bead is a standing landing record, never routed as work.

## Work packages

| Bead | Deliverable | Route | Prerequisites |
|---|---|---|---|
| `ga-4wmne2p6` | Correct the hyperscale example with a focused loader regression | `needs-tests` → validator → builder | None |
| `ga-d0lsylom` | Discover and validate the complete shipped city-example corpus in the normal Bazel suite | `needs-tests` → validator → builder | `ga-4wmne2p6` and `ga-5qzkxb5a` |
| `ga-5qzkxb5a` | Record actual landing of the hyperscale repair and existing Kubernetes example repair | Open, unassigned, unrouted `parent-record` | Evidence from `ga-4wmne2p6` and `ga-1mbc9945` |

Every new bead has a `discovered-from` edge to the root. Both blocking edges
on `ga-d0lsylom` live in the gascity store and were read back with
`bd dep list <id> <id>`. There is no blocking edge from the immediate repair
to the Kubernetes work.

## Acceptance

The detailed Acceptance and Build sections are on the two work beads.

For the immediate repair:

1. The shipped hyperscale configuration contains no unsupported
   `workspace.isolation`; existing valid provider, pack, storage, Kubernetes
   and resource settings retain their behavior.
2. A named regression uses the real shipped file and supported loader path.
   It fails on the original key, passes after repair, and rejects an owned
   mutation reintroducing it with the source path and dotted key identified.
3. Demonstrate the documented scratch initialization/config-load path using
   existing hermetic import setup. No live city or cluster is needed.
4. Do not add an isolation field, weaken unknown-key handling, or modify the
   already reviewed Kubernetes example branch.

For the broader guard:

1. Discover every `examples/**/city.toml` and
   `contrib/k8s/example-city.toml`, together with their local fragments,
   root/sibling pack configurations and referenced local pack/agent configs.
   The six current examples are gastown, hyperscale, lifecycle, storage,
   swarm and t3bridge-gastown. New entry points enter coverage automatically.
2. Run in `bazel test //...`, with real source inputs available in the
   sandbox. An empty corpus, unreadable input or omitted new entry point
   cannot pass. Use the applicable existing loaders; formula/order/command/
   doctor TOML is not City configuration.
3. Unknown keys fail with file and dotted-key diagnostics. Negative controls
   cover `workspace.isolation`, a different unknown key, a referenced local
   configuration and an added example. Preserve the loader's legitimate
   compatibility warnings rather than banning every warning.
4. Keep validation offline and bounded. Reuse existing import fixtures; do
   not require a cluster, image build, provider login, live ledger or network
   fetch. Do not suppress a failing example or alter production parsing to
   make the guard pass.
5. Record additional independent example defects precisely and coordinate
   their scope instead of silently enlarging the repair or excluding them.

Both scopes require real named RED/GREEN evidence, synchronized Bazel files,
the owning tests and `make check`. Changes to acceptance tests also require
the matching acceptance tier. A passing filter that ran no test is no proof.
Follow `TESTING.md` and the owning `AGENTS.md`; `go test` is not CI evidence.

Complexity is zero growth against the pinned base. Never edit
`engdocs/complexity-baseline.json`. Follow the complete
`complexity-zero-growth.md.tmpl` rule in the Actual pack: a green base
requires a green canonical-merge check; otherwise compare base/merge output
with no worse row and require
`COMPLEXITY_BASE_REF=<pinned-base> make complexity-diff` to show no new or
regressed row, or deleted function that still exists.

## Landing and coordination

The landing record stays open until both prerequisite repairs actually reach
freshly fetched main. Mayor owns coordination through their existing delivery
chains. Record merge SHAs, ancestry/content verification, shipped work records
where present, and check time before closing it. Closed builds, passed reviews
and deploys awaiting merge do not establish landing.

Do not duplicate contributor PRs #7306/#7568 or change their ownership.
Normal P3 admission and budget deferral apply. Sling each implementation bead
once with `--nudge`, then read its label/route and run the target's
`ready-visibility` check. Record admitted/routed work separately from claimable
or held work; a blocked receipt never authorizes re-sling or dependency edits.

Tracker import is a no-op: no tracker companion or tracker-to-beads skill is
installed in the checked skill locations. No tracker manifest changes.

This artifact defines work and ordering. PM authored no implementation or
tests, and its publication establishes no product shipment.

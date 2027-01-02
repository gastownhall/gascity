---
title: Contributors
description: The shortest path for new contributors to get productive in Gas City.
---

## Read These First

- [Codebase Map](codebase-map.md)
- [Docs Organization](docs-organization.md) when adding or moving pages in
  the published `docs/` tree
- [Architecture Overview](../architecture/index.md)
- [Primitive Test](primitive-test.md)
- [PR Review Handoff Notes](pr-review-handoff.md)
- [Reconciler Debugging](reconciler-debugging.md)
- [CPU Profiling a gc Invocation](cpu-profiling.md) when a one-shot `gc`
  command is slower or hungrier than it should be
- [Infra-Class Store Routing Audit](infra-class-store-routing-audit.md) when
  opening a store on a bead id — which class a bead belongs to decides which
  store answers, and the audit inventories the sites that got it wrong
- [Bazel Test Hermeticity Audit](bazel-test-hermeticity-audit.md) when a
  test reads the network, the calendar, host tools, or shared paths — what
  a cached `bazel test` PASS can and cannot vouch for, and how the
  `test/bazel-hermeticity.toml` ledger tags such tests
- [Huma Usage Notes](huma-usage.md) when touching `internal/api/`,
  OpenAPI generation, or SSE registration
- [Excalidraw Setup](excalidraw-setup.md) when authoring diagrams for the docs
- [Hold and Blocked Label Conventions](hold-label-conventions.md) when a bead
  needs to pause on a specific actor or condition — only `hold:mayor` and
  `hold:external` are canonical
- [Early-Exit Readers Under pipefail](shell-pipefail-early-exit.md) when a
  shell pipeline ends in `grep -q`, `head`, `sed ...q` or `awk ...exit` under
  `set -o pipefail` — the producer can die of SIGPIPE and flip a match into a
  miss; the guard test and the one-token rewrites are here
- [Release Gate Criteria Conventions](release-gate-criteria-conventions.md)
  when signing off the "Tests pass" criterion on a `release-gates/*.md`
  deploy gate — it must cite the CI jobs `ci-required` actually gates on
- [Contributor Response and Attribution Conventions](contributor-response-conventions.md)
  when replying to, superseding, adopting, or closing someone else's issue or
  PR — what the contributor is owed and how credit is recorded
- [Maintainer Environment](maintainer-environment.md) for maintainers on the
  shared build hosts or the internal bd ledger — contributors can skip it
- [`CONTRIBUTING.md`](https://github.com/gastownhall/gascity/blob/main/CONTRIBUTING.md)
- [`TESTING.md`](https://github.com/gastownhall/gascity/blob/main/TESTING.md)

## Expectations

- Keep current-state behavior in the architecture docs and future changes in
  the design docs.
- Treat the [Primitive Test](primitive-test.md) as the gate before adding new
  SDK surface area.
- Run `make check` before you open a PR.
- Run `make check-docs` when changing navigation, cross-links, or docs
  structure.

## Active Proposals

- [Testing Pyramid Audit and Hardening Plan](testing-pyramid-hardening-plan.md)
  for the proposed test-size, ownership, doubles, synchronization, and E2E
  direction

## When to Update Docs

- Update architecture docs when code behavior changes.
- Update design-doc status when a proposal is accepted, implemented, or
  superseded.
- Move exploratory notes, audits, and roadmaps into the archive instead of
  presenting them as current onboarding material.

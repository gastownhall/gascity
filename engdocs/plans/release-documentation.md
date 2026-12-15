# Release documentation and first run

Status: Active on 2026-12-15. [PR #10052](https://github.com/gastownhall/gascity/pull/10052)
contains the changes through `5096726df`. The comparison is with `main` at
`fddac02db` and the [1.5.2 release](https://github.com/gastownhall/gascity/releases/tag/v1.5.2).
The [docs quality plan](../../specs/plans/0001-docs-quality-improvements.md)
tracks the broader backlog.

## What the branch proves

| Goal | Evidence | Limit |
|---|---|---|
| Protect existing stores | [Upgrading](../../docs/getting-started/upgrading.md) covers staying on Beads 1.3, Homebrew, backups, Kubernetes and explicit migration. Two proxied stores refused v66, migrated to v74 and reopened. Restored copies worked with 1.3.4. | The drill used Dolt 2.6.0 throughout, with SQLite for infrastructure. |
| Tell readers which version applies | [Site banner](../../docs/docs.json), [installation matrix](../../docs/getting-started/installation.md) and [tagged reference link](../../docs/reference/index.md). Mintlify rendered the changed pages and their section links. | Generated reference follows `main`. Maintainers update the release labels by hand. |
| Support "set this up" inside a clone or from a URL | [AGENTS.md](../../AGENTS.md) routes to the standalone [README](../../README.md#get-it-running). [TestAgentSetupFromReadme](../../test/docsync/agent_instructions_test.go) checks the route, provider alternatives, ordered examples and run link fallback. The API reported `completed` and Git contained `hello.sh`. | The test inspects Markdown. The CLI drill used scripted providers. |
| Show parallel work immediately | [Quickstart](../../docs/getting-started/quickstart.md#4-run-the-team) reuses the README rig. Both workers claimed tasks together. Review started after both closed. The API reported `completed`, the test passed and the greeting script printed `Hello, Ada!`. | Both examples needed the [final step recovery](../../docs/getting-started/troubleshooting.md#finalize-workflow-is-stuck) on 1.5.2. |

## Remaining work

1. **Verify the standalone handoff.** Repeat the [live trials](../../CONTRIBUTING.md#keep-the-readme-setup-self-contained)
   from [#8749](https://github.com/gastownhall/gascity/pull/8749) on the PR revision.
   Use three prompt variants each from a URL and a fresh clone. Record the
   revision, provider, run link, completed API state and committed script.
   Require no questions with prerequisites present. Check the script prints
   `hello world`. Separately, give the agent a disposable mismatched store
   and confirm it reports the refusal without migrating or modifying the store.
2. **Review, merge and check publication.** On 2026-12-15 the live
   [upgrade guide](https://docs.gascity.com/getting-started/upgrading) still
   told users already on 1.3 to skip migration. After merge, verify the
   backup warning precedes Homebrew commands, the 1.4 migration is explicit,
   the banner links work, and the [live Quickstart](https://docs.gascity.com/getting-started/quickstart)
   and [agent index](https://docs.gascity.com/llms.txt) describe the team.
3. **Run the published path with a real provider.** Start with Homebrew
   and a signed-in CLI. Follow the Quickstart and Tutorials 01-07 on the
   release. Check the two independent steps, review, report and actual test
   result. Record any recovery needed. The [RC manifests](../../test/acceptance/tutorial_goldens/manifests_test.go)
   were updated for #8749 in [#8912](https://github.com/gastownhall/gascity/pull/8912).
   They cover tutorials separately from the README and Quickstart.
4. **Check the next release before removing the workaround.**
   [#8564](https://github.com/gastownhall/gascity/pull/8564) fixed the proxied
   query on `main`. Verify both examples finish automatically on a released
   binary containing the fix. Retain the 1.5.2 instructions for affected users.
5. **Make release drift visible.** Assign the release check to a maintainer.
   Compare 1.5.1, 1.5.2 and `main` for Beads and Dolt ranges, generated
   storage defaults, refusal messages and doctor checks. Use the installation
   matrix as the source for repeated guidance. A regression check should
   catch the old v66 advice and the incorrect storage default on the baseline
   and pass on the corrected pages. Include an actual Dolt upgrade and
   shared-store restore in future upgrade drills before claiming that coverage.

## Proposals outside this PR

- Consider shipping `hello-team` in the default pack and publishing separate
  stable and development references. The copyable formula and tagged links
  work without either change.
- Keep the first-run symptom index short. Move service and archive operations
  to runbooks with redirects, and lead task searches to guides.
- Test a walkthrough showing parallel steps, one failed check and a selective
  retry with five new readers. Observe setup through Git verification. Check
  whether four can explain the next step within a minute.

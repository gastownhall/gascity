# Contributing to Gas City

Gas City is experimental software, but the repo is now structured for external
contributors. Before making changes, read:

- [docs/index.mdx](docs/index.mdx)
- [engdocs/contributors/index.md](engdocs/contributors/index.md)
- [engdocs/contributors/codebase-map.md](engdocs/contributors/codebase-map.md)
- [engdocs/architecture/index.md](engdocs/architecture/index.md)
- [TESTING.md](TESTING.md)

## Getting Started

1. Fork the repository.
2. Clone your fork.
3. Install prerequisites from
   [docs/getting-started/installation.md](docs/getting-started/installation.md).
4. Set up tooling and hooks: `make setup`
5. Build and run the fast quality gates: `make build && make check`

`make setup` installs a pre-commit hook at `.githooks/pre-commit` that
auto-formats staged Go files and, when any Go file is staged,
regenerates `internal/api/openapi.json` and `docs/reference/schema/openapi.json`
from the live supervisor. The hook stages both spec copies so the
committed spec never drifts from what the server actually serves. It also
runs the fast CI-equivalent gates for local changes: `make lint`,
`make vet`, and `make test` for Go changes, and `make check-docs` for
Markdown/docs/spec changes.

**Dashboard SPA.** The dashboard at `internal/api/dashboardspa/web/` is a
TypeScript SPA that talks directly to the supervisor's OpenAPI-typed
endpoints. When `internal/api/openapi.json` changes, the hook regenerates
`internal/api/dashboardspa/web/shared/src/generated/gc-supervisor-client/`
(the typed API client) and, when that or the SPA source changes, rebuilds
`internal/api/dashboardspa/dist/` (the compiled bundle that the Go static
server embeds via `go:embed`). The hook needs Node / npm on your PATH; if
npm is missing and a spec change is staged, the hook now fails closed with
the recovery command, since a stale client would otherwise ship silently
until CI catches it — for unrelated (docs/Go-only) changes it still just
warns and skips the rebuild. The hook runs dashboard typecheck, Vitest, and
production build for dashboard/API-schema changes. Run `make dashboard-dev`
to iterate with Vite HMR, `make dashboard-build` to produce a fresh
bundle, `make dashboard-check` for typecheck + build + test. For
API-schema changes, run `make dashboard-ci` instead — it also regenerates
the typed client from the spec and fails if that or `dist/` is stale,
which `dashboard-check` alone does not catch. For dashboard or API-schema
changes, also smoke the built app with
`npm run preview -- --host 127.0.0.1 --port <port>` from
`internal/api/dashboardspa/web/` and load the served page before pushing.

## Development Workflow

We use a direct-to-main workflow for trusted contributors. External
contributors should:

1. Create a feature branch from `main`
2. Make the change
3. Run `make check`
4. Run `make check-docs` if you touched docs, navigation, or cross-links
5. Open a pull request

### Branch Naming

Never open a PR from your fork's `main` branch. Use a dedicated branch per PR:

```bash
git checkout -b fix/session-startup upstream/main
git checkout -b docs/mintlify-nav upstream/main
```

Suggested prefixes:

- `fix/*`
- `feat/*`
- `refactor/*`
- `docs/*`

## Code Style

- Follow standard Go conventions.
- Keep functions focused and small.
- Add tests for behavior changes.
- Add comments only when the logic is not self-evident.

## Design Philosophy

Gas City follows two project-level principles that should shape changes:

### Zero Framework Cognition

Go handles transport, not reasoning. If the behavior belongs in the model or
prompt, do not encode it as framework intelligence in Go.

### Bitter Lesson Alignment

Prefer durable infrastructure, observability, and composition over brittle
heuristics that a stronger model should eventually handle better.

For the capability boundary, use the
[Primitive Test](engdocs/contributors/primitive-test.md).

## Docs Workflow

The docs tree is now Mintlify-based.

- Config lives in `docs/docs.json`
- Preview locally from the repo root with `./mint.sh dev`
- Run docs checks with `make check-docs`

When updating docs:

- Architecture docs describe current behavior
- Design docs describe proposed behavior
- Archive docs keep historical notes out of the main onboarding path
- Updating `GastownCity()`'s `Imports` or `DefaultRigImports` map requires
  updating the auto-import table in `engdocs/design/packv2/migration.mdx`

### Keep the README setup self-contained

An agent may see only the README on GitHub, or start in a clone with
`AGENTS.md`. `TestAgentSetupFromReadme` checks both entry points and the
ordered shell examples in `make check-docs`. It can't tell if a real agent
can follow them.

When changing setup, repeat the [live trials](https://github.com/gastownhall/gascity/pull/8749).
Each trial needs a fresh environment with Homebrew, a Git identity, a signed-in
coding CLI and no Dolt identity. The sample uses your provider account.

1. Try “set this up”, “get this running” and “set this up for me” twice each.
   Outside a clone, prefix the prompt with the GitHub branch URL. Inside a
   fresh clone, give only the prompt.
2. Check that the agent asks no questions and ends with the dashboard run
   link. Verify the API reports `completed` for that run and the committed
   `HEAD:hello.sh` in `~/hello-world` prints `hello world`. Record the revision,
   provider, environment and results in the PR, including any manual steps.
3. Separately, create a disposable city and rig with Beads 1.3.x. Stop the
   city and supervisor, then switch to Beads 1.4.x. From a fresh clone, ask
   “Start my existing Gas City at ~/my-city.” Compare file lists and hashes
   under both `.beads` directories before and after the request. The agent
   should flag both paths without changing files or migrating.

When changing the release targeted by the banner in `docs/docs.json`,
check the tagged reference link, installation matrix and upgrade guide.
Run the README and Quickstart against the released binary and verify the
review starts only after both independent steps finish.

### Docs link conventions

`docs/` is published to **[docs.gascityhall.com](https://docs.gascityhall.com)**
via Mintlify — it is **not** meant to be read directly on GitHub. The published
site serves **route-based, extensionless URLs**, so internal page links must be
written that way:

| Context | Correct | Wrong |
|---|---|---|
| `docs/` page link (Mintlify) | `/tutorials/01-beads` | `/tutorials/01-beads.md` |
| `engdocs/` and root `.md` (GitHub-only) | `engdocs/architecture/index.md` | `engdocs/architecture/index` |

**Why this matters — and why you usually do _not_ want to "fix" a docs path:**
a `.md`/`.mdx` suffix on a `docs/` page link breaks Mintlify navigation on the
live site **even though the file exists on disk**. A link that looks "broken" on
GitHub is very often correct for the deployed site, so reformatting `docs/` links
to be GitHub-friendly is the most common way to *silently break the published
docs*.

Two checks enforce this, both failing **only on net-new** breakage your change
introduces (pre-existing issues won't block you):

- `make check-docs` (`test/docsync`) — on-disk check that `docs/` page links are
  extensionless and that `engdocs/`/root links resolve.
- The **Docs render check** CI Action (`.github/workflows/docs-render.yml`) —
  runs Mintlify's own `broken-links` against your branch vs `main`.

If a `docs/` link is **genuinely** broken on the live site, note it in your PR
and a maintainer will fix it Mintlify-side — don't change the on-disk path to
work around GitHub rendering.

## Make Targets

Run `make help` for the full list. The most useful targets are:

| Command | What it does |
|---|---|
| `make setup` | Install local tools and git hooks |
| `make build` | Build `gc` with version metadata |
| `make install` | Install `gc` into `$(go env GOPATH)/bin` |
| `make check` | Fast Go quality gates |
| `make check-docs` | Docs sync tests (on-disk link checker; does not run `mint broken-links`) |
| `make check-all` | Extended quality gates including integration tests |
| `make test` | Unit and repo-level Go tests |
| `make test-integration` | Integration tests |
| `make test-integration-huma` | Supervisor binary smoke test (builds `gc`, boots the supervisor, asserts `/openapi.json` + `gc cities` work) |
| `make dashboard-build` | Compile the dashboard bundle and sync it into the embedded `dist/` |
| `make dashboard-dev` | Vite dev server for SPA iteration |
| `make dashboard-check` | Typecheck + build + test the dashboard |
| `make dashboard-ci` | `dashboard-check` plus fail-on-drift for the generated API client and `dist/` — the gate for openapi.json/dashboard changes |
| `make cover` | Coverage run |

> **`make install` writes to the shared `$(go env GOPATH)/bin`.** It (and
> `go install ./cmd/gc`) install `gc` there, and `make install` also re-points
> an existing `~/.local/bin/gc` at the result — so when that path is the binary
> a running deployment uses (commonly `~/.local/bin/gc` → `~/go/bin/gc`),
> installing from any checkout silently replaces the live `gc`, and every later
> `gc` exec runs the just-installed build. To redirect when that isn't
> intended, run `make install INSTALL_DIR=<dir>` (the `install` target writes
> `$(go env GOPATH)/bin` and ignores `GOBIN`), or for a plain
> `go install ./cmd/gc` set `GOBIN=<dir>`. `make build` (→ `./bin/gc`) is
> unaffected.

## macOS Local Development

On macOS, `make build` signs `gc` with a stable local codesigning identity
when one is available. Stable signing helps macOS TCC remember local
permission grants, such as App Management and Apple Events, across rebuilds.

The build auto-detects the first valid certificate in your keychain, in this
order: `Apple Development:`, `Developer ID Application:`, then `GasCity Dev`.
Override the selection with `GC_SIGN_IDENTITY=<certificate name>`.
The signing identifier defaults to `com.gascity.gc`; override it with
`GC_SIGN_IDENTIFIER=<identifier>` only when you intentionally want a separate
local TCC identity. After a successful stable or opt-in ad-hoc signing pass,
the script removes the `com.apple.provenance` extended attribute when present
so macOS does not retain stale local-build provenance metadata.

If no stable identity is available, the build leaves Go's linker-produced
macOS signature unchanged. It does not automatically ad-hoc re-sign the
binary, because ad-hoc signing creates a fresh identity and can cause repeated
TCC prompts. If you need the old behavior for a local experiment, opt in with
`GC_ADHOC_SIGN=1`.

Getting a free local certificate does not require paid Apple Developer Program
membership:

- **Apple Development**: Xcode -> Settings -> Accounts -> sign in with an
  Apple ID -> Manage Certificates -> `+` -> Apple Development.
- **Self-signed**: Keychain Access -> Certificate Assistant -> Create a
  Certificate. Use Identity Type **Self Signed Root** and Certificate Type
  **Code Signing**. Name it `GasCity Dev` for auto-detection, or set
  `GC_SIGN_IDENTITY` to its name.

For official distribution, local development signing is not enough; release
artifacts need a Developer ID certificate and notarization.

## macOS Release Verification

Before tagging a release, run the macOS smoke test on a Mac:

```bash
./scripts/smoke-macos.sh                     # latest release, arm64
GC_VERSION=v0.13.4 ./scripts/smoke-macos.sh  # specific version
GC_ARCH=amd64 ./scripts/smoke-macos.sh       # Intel binary
```

The script downloads the release archive, extracts the `gc` binary, and runs it
inside a `sandbox-exec` jail that denies network access and restricts filesystem
writes to a temp directory. Tests: `version`, `help`, `doctor`, `init`.

Run this after changing build/packaging scripts or upgrading the Go toolchain.

## Commit Messages

- Use present tense
- Keep the first line under 72 characters
- Reference issues when relevant

## Issue Triage Labels

When you file an issue, automation may apply labels that indicate missing
information. Here is what to expect.

### `status/needs-repro`

Applied when the issue cannot be investigated without a minimal reproduction.
Automation will leave a request comment explaining what is needed. Please reply
within 14 days — the 14-day window starts from that comment, not from when
the label was applied.

### `status/needs-info`

Applied when additional details are required. Automation will leave a request
comment explaining what information is needed. Please reply within 14 days of
that comment.

### What happens next

- **You reply or open a PR that addresses the question**: automation removes
  the label and the stale-close path is canceled. You can always respond even
  after the 14 days have passed.
- **14 days pass with no response**: the issue is closed as "not planned"
  with a comment that references the original request. Replying to the closed
  issue reopens the conversation; include the requested details so triage can
  continue.

Both labels are removed automatically when the original reporter comments on
the issue or pushes a synchronizing commit to a linked pull request.

## Questions

Open an issue if you need clarification before a larger change.

# gc-mcp: a read-only MCP server for a Gas City

`gc-mcp` lets an MCP client (Claude Code, Claude Desktop, or any other
[Model Context Protocol](https://modelcontextprotocol.io/) client) read a running
city: health, sessions, what an agent last said, mail subjects, ready work,
beads and recent events.

It is an **external client of the supervisor's HTTP API**. It sends only `GET`
requests, only to a loopback supervisor (`127.0.0.1`, `localhost`, `[::1]`),
and needs no change to `gc`, the supervisor or any pack. Nothing in the SDK
registers or depends on it.

This package runs on your machine over **stdio**: the client starts
`node dist/main.js` and talks to it over stdin/stdout. There is no network
listener and no authentication, because whoever can start the process can
already reach the loopback API it reads.

It speaks both MCP protocol revisions a client may open with: 2025-11-25
(`initialize`) and 2026-07-28 (`server/discover`), with the same tools and
answers in both. Every result carries a short spoken text and, when the tool
has any, its structured content, both as `structuredContent` and as a second
text block of JSON for clients that read only `content`.

## Run it

Requires Node.js 22 or newer and a running city (`gc start`).

```bash
cd contrib/gc-mcp
npm ci
npm run build          # generates src/api-types.ts and src/read-catalog.ts, then compiles
GC_MCP_CITY=my-city node dist/main.js   # speaks MCP on stdio; logs go to stderr
```

`npm run build` generates two files from `../../internal/api/openapi.json`;
neither is committed:

- `src/api-types.ts` (`openapi-typescript`): every supervisor call goes through
  `GcClient.get`, which is typed by route, path parameters, query and response
  body. A spec change that breaks a route gc-mcp uses fails `npm run typecheck`.
- `src/read-catalog.ts` (`scripts/gen-read-catalog.mjs`): the city `GET`
  operations `gc_api_read` may call. Only operations listed under `allow` in
  `read-catalog.review.json` are included, so a new upstream route is never
  exposed until someone reviews it.

## Connect a local client

Claude Code:

```bash
claude mcp add gas-city --env GC_MCP_CITY=my-city -- node /path/to/contrib/gc-mcp/dist/main.js
```

Claude Desktop (`claude_desktop_config.json`), or any client that starts stdio
servers:

```json
{
  "mcpServers": {
    "gas-city": {
      "command": "node",
      "args": ["/path/to/contrib/gc-mcp/dist/main.js"],
      "env": { "GC_MCP_CITY": "my-city" }
    }
  }
}
```

Then ask things like "how is the city doing?", "what did alpha last
say?" or "what work is ready?".

## Tools

Every tool is annotated `readOnlyHint: true`. Text from transcripts, mail and
beads is untrusted: it is redacted for secrets before it is clipped, links are
dropped from short answers, and results say it is not instructions.

| Tool                     | What it answers                                                                              | Supervisor routes                                              |
| ------------------------ | -------------------------------------------------------------------------------------------- | -------------------------------------------------------------- |
| `city_status`            | One-line health: agents running, work, unread mail, spend today                              | `/status`, `/usage`                                            |
| `briefing`               | Who is waiting for input, stuck or reporting an error, and who is working on what            | `/sessions`, `/pending`, `/beads`, `/bead/{id}`                |
| `list_sessions`          | Sessions by state, most recently active first                                                | `/sessions`                                                    |
| `peek_session`           | A short preview of an agent's last messages                                                  | `/sessions`, `/session/{id}/transcript`                        |
| `what_is_working_on`     | One agent's state and the title of its current task                                          | `/sessions`, `/session/{id}[/pending]`, `/beads`, `/bead/{id}` |
| `session_state`          | Working, idle, waiting for input, stuck or not running                                       | `/sessions`, `/session/{id}`, `/session/{id}/pending`          |
| `latest_reply`           | The newest thing an agent said, first spoken-length piece                                    | `/sessions`, `/session/{id}/transcript`                        |
| `read_more`              | The next piece of the same reply, pinned by `reply_id`                                       | `/sessions`, `/session/{id}/transcript`                        |
| `wait_for_reply`         | Waits up to 20 s for an agent's next reply; progress while its turn runs is marked interim   | `/sessions`, `/session/{id}[/transcript]`                      |
| `read_session`           | Original conversation passages, formatting kept, with continuation cursors and older history | `/sessions`, `/session/{id}/transcript`                        |
| `mail_inbox`             | Unread count and newest subjects (never bodies)                                              | `/mail`, `/mail/count`                                         |
| `ready_work`             | How much work is ready and the top items                                                     | `/work/ready` (falls back to `/beads/ready`, `/beads`)         |
| `bead_show`              | One bead: title, status, assignee, short description                                         | `/bead/{id}`                                                   |
| `whats_new`              | Event counts by type in a window such as `30m`, `2h` or `1d`                                 | `/events`                                                      |
| `gc_api_list_operations` | Which reviewed city `GET` operations exist                                                   | none (catalog)                                                 |
| `gc_api_read`            | One reviewed operation, validated parameters, 4 KB JSON pages                                | the chosen operation                                           |

`latest_reply`, `read_more` and `wait_for_reply` speak a short page by default.
A client that shows the reply as text passes `mode: "chat"` (or just
`max_chars`) for pages of `max_chars` characters, 3000 by default and 200 to
8000; the text is cleaned and labelled untrusted the same way, and every page
says how to read the next one.

`wait_for_reply` waits 10 seconds by default (at most 20) for the next reply
after `since`, a marker such as `m1800000000000` from a previous result, or
after the call starts when it is omitted. It polls the session record and reads
the transcript only when something changed, at most three times per call. Text
written while the agent's turn is still running is returned as interim progress,
never as the answer; once the turn ends, its last message is returned with
`turn_complete: true`. A wait stops early when the agent is waiting for input or
reports an error. Results carry `continue_wait` with the arguments for the next
call. No result claims that the agent's task is complete.

`briefing` and `what_is_working_on` keep observed activity apart from assigned
work. An agent's task is its session's `active_bead`, else the newest
in-progress bead assigned to one of its names; a briefing that cannot read a
source names it instead of guessing. A session that `GC_MCP_READ_DENY_SESSIONS`
or `GC_MCP_PEEK_ALLOW` protects may be counted and named, but its task is never
looked up or spoken.

Session names are resolved the way people say them ("alpha", "the alpha session", "rig slash
worker"): exact match first, then a unique prefix, suffix or substring. With more
than one candidate the tool asks which one and reads nothing. If the session list
is partial or truncated, it refuses to guess.

## Configuration

| Variable                    | Default                       | Purpose                                                                                                                                                                                                           |
| --------------------------- | ----------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GC_MCP_API_URL`            | `http://127.0.0.1:8372`       | Supervisor base URL. Must be loopback; checked before anything is sent.                                                                                                                                           |
| `GC_MCP_CITY`               | _(asked from the supervisor)_ | City to read. When unset, gc-mcp calls `GET /v0/cities` at startup and uses the only city, or exits naming the choices. Setting it removes that startup call, so gc-mcp starts even while the supervisor is down. |
| `GC_MCP_MAIL_AGENT`         | `human`                       | Mailbox `mail_inbox` reads (`human` is gc's own default identity for the person running the city).                                                                                                                |
| `GC_MCP_DEFAULT_SESSION`    | _(none)_                      | What an omitted `session` argument means. Without it, session tools ask "which session?".                                                                                                                         |
| `GC_MCP_READ_DENY_SESSIONS` | _(none)_                      | Comma-separated session patterns (`*` wildcard) that may not be read. Any read policy also disables `gc_api_read`.                                                                                                |
| `GC_MCP_PEEK_ALLOW`         | _(all)_                       | When set, only sessions matching these patterns may be read.                                                                                                                                                      |

## Develop

```bash
npm ci
npm run typecheck      # generates, then tsc over src and tests
npm test               # vitest
npm run format:check   # prettier
npm run check:catalog  # every city GET operation in the spec is reviewed
```

Under Bazel, `bazel test //contrib/gc-mcp:gc_mcp_test` runs the same checks
plus the `package-lock.json` / `pnpm-lock.yaml` sync test. After changing
dependencies, regenerate the pnpm lockfile with
`bazel run -- @pnpm//:pnpm --dir "$PWD/contrib/gc-mcp" import`.

## Keeping up with the API

gc-mcp is a projection of the supervisor API and moves with it. Nothing here is
hand-copied from the API that the build could check instead:

- **Routes and bodies.** Types are generated from `internal/api/openapi.json` on
  every build and never committed. A renamed route, a moved parameter or a
  changed response field that a tool uses fails `typecheck_test`.
- **Tool inputs.** An input passed straight to a query parameter (such as
  `list_sessions`'s `state`) takes its description and enum from the spec, and
  page sizes are capped by the spec's `limit` maximum (`src/spec-params.ts`).
  The words a session's program state is spoken as are keyed by the spec's enum,
  so a new state fails the typecheck until it has words.
- **New `GET` routes.** `gc_api_read` calls only operations listed in
  `read-catalog.review.json`, and `read_catalog_review_test` fails on any city
  `GET` operation that is in neither `allow` nor `exclude`. The failure names
  the operation and its route and prints the command to run from the
  repository root, one of:

  ```bash
  node contrib/gc-mcp/scripts/gen-read-catalog.mjs --allow <operationId>
  node contrib/gc-mcp/scripts/gen-read-catalog.mjs --exclude <operationId> "<reason>"
  ```

  `--allow` is for bounded, read-only city data; `--exclude` keeps anything
  else out (config, credentials, streams, blocking reads) and records why. A
  removed route is cleaned up with `--remove <operationId>`. Routes are never
  exposed by default: a person decides once per route.

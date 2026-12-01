---
title: gc events Output Formats
description: Exact output formats emitted by `gc events`.
---

`gc events` is a CLI reflection of the supervisor event APIs. The API is the
source of truth, but this page documents the CLI output contract explicitly so
users can consume `gc events` without reverse-engineering it from the OpenAPI
document.

## Source of Truth

These CLI formats are projections of the supervisor API and SSE contract:

- City list API: `GET /v0/city/{cityName}/events`
- City SSE API: `GET /v0/city/{cityName}/events/stream`
- Supervisor list API: `GET /v0/events`
- Supervisor SSE API: `GET /v0/events/stream`

The underlying DTOs come from the published OpenAPI document:

- `WireEvent`
- `WireTaggedEvent`
- `TypedEventStreamEnvelope`
- `TypedTaggedEventStreamEnvelope`
- `EventStreamEnvelope`
- `TaggedEventStreamEnvelope`
- `HeartbeatEvent`

Download the canonical supervisor spec and the `gc events` JSONL line schema
from [Schemas](/reference/schema), or read the broader event-bus notes in the
[Supervisor REST API](/reference/api).

## Output Modes

`gc events` has two output families:

- List mode: `gc events`
- Stream mode: `gc events --watch` and `gc events --follow`

There is one exception:

- Cursor mode: `gc events --seq`

### List Mode

`gc events` writes **JSON Lines** to stdout.

- Each line is exactly one JSON object.
- There is no outer array or wrapper object.
- If nothing matches, stdout is empty.

#### City Scope

When a city is in scope, each output line is one `TypedEventStreamEnvelope`
object from `GET /v0/city/{cityName}/events`.

Example:

```json
{"actor":"human","message":"hello","seq":21,"subject":"mayor","ts":"2026-04-17T15:20:52.136314-07:00","type":"mail.sent"}
```

#### Supervisor Scope

When no city is in scope and the supervisor API is being used, each output line
is one `TypedTaggedEventStreamEnvelope` object from `GET /v0/events`.

Example:

```json
{"actor":"human","city":"mc-city","message":"hello","seq":21,"subject":"mayor","ts":"2026-04-17T15:20:52.136314-07:00","type":"mail.sent"}
```

The supervisor form adds `city` because the merged event bus spans multiple
cities.

### Stream Mode

`gc events --watch` and `gc events --follow` also write **JSON Lines** to
stdout, but the line schema is different from list mode.

- Each line is exactly one SSE event envelope serialized as JSON.
- The CLI only emits matching event envelopes.
- Heartbeat SSE frames are consumed internally and are **not** written to
  stdout.
- A `stream_reset` frame (a resume cursor above a city's event head, after
  its event log was recreated) is **not** written to stdout either. The
  command writes a notice to stderr, adopts the frame's lower cursor for its
  next reconnect, and keeps streaming. See
  [Stream reset](/reference/api#stream-reset).
- If `--watch` times out without a match, stdout is empty and the command exits
  successfully.
- API streams without `after_seq`, `after_cursor`, or `Last-Event-ID` start
  at the current event head. Pass the `event_cursor` returned by async POST
  responses when waiting for request-result events after the POST returns.

#### City Scope

Each line is one `EventStreamEnvelope` object, matching the API's
`event: event` SSE payload.

Example:

```json
{"actor":"human","message":"hello","seq":21,"subject":"mayor","ts":"2026-04-17T15:20:52.136314-07:00","type":"mail.sent"}
```

#### Supervisor Scope

Each line is one `TaggedEventStreamEnvelope` object, matching the API's
`event: tagged_event` SSE payload.

Example:

```json
{"actor":"human","city":"mc-city","message":"hello","seq":21,"subject":"mayor","ts":"2026-04-17T15:20:52.136314-07:00","type":"mail.sent"}
```

### Cursor Mode

`gc events --seq` does **not** emit JSONL. It prints a single plain-text cursor
to stdout.

#### City Scope

The value is the current `X-GC-Index` head for that city's event log.

Example:

```text
21
```

#### Supervisor Scope

The value is the composite supervisor cursor used by `--after-cursor`.

Example:

```text
alpha:4,beta:9,mc-city:21
```

## Filtering and Shape

The following flags only filter which objects are emitted. They do not change
the JSON shape:

- `--type`
- `--since`
- `--payload-match`
- `--after`
- `--after-cursor`

The same rule applies to both list mode and stream mode.

`--payload-match` accepts top-level fields and dotted paths into nested
payload objects. Which form matches depends on the payload's shape on the
path you are reading, and the two paths differ for `bead.*` events:

- Against a running city, `gc events` reads through the API, which re-projects
  a registered payload into its typed variant. `bead.*` decodes to
  `BeadEventPayload`, whose single field is `bead`, so use
  `--payload-match bead.issue_type=task` there.
- Against a stopped city, `gc events` falls back to reading the local event
  journal and passes each stored payload through verbatim. `bead.*` payloads
  are stored as a raw bead snapshot, so their fields are top level: use
  `--payload-match issue_type=task` there.

A path that does not resolve is not an error — the record simply does not
match — so the wrong form for the path returns nothing rather than reporting
a problem.

## Machine-Readable Schema

The <a href="https://raw.githubusercontent.com/gastownhall/gascity/main/docs/reference/schema/events.json" target="_blank" rel="noopener">events.json</a>
schema validates one JSON object line from list, watch, or follow mode. It
contains only framing metadata and `$ref`s into `openapi.json`:

- City list lines use `TypedEventStreamEnvelope`.
- Supervisor list lines use `TypedTaggedEventStreamEnvelope`.
- City stream lines use `EventStreamEnvelope`.
- Supervisor stream lines use `TaggedEventStreamEnvelope`.

`gc events --seq` is not covered by the JSON Schema because it writes plain
text, not JSON.

## Transport vs Semantic Type

For stream mode, keep these separate:

- The SSE `event:` value is the transport envelope name:
  `event`, `tagged_event`, `heartbeat`, or `stream_reset`.
- The JSON object's `type` field is the semantic event type:
  `bead.created`, `mail.sent`, `session.woke`, and so on.

`gc events` outputs the JSON payloads and envelopes, not the raw SSE frame text.

## The `actor` Field

`actor` names who recorded the event, which is not always who made the change
it reports. The orchestrator records `bead.*` events from its bead cache under
one of two actors:

| Actor | Meaning |
|-------|---------|
| `cache-local` | A write the orchestrator made through its cache. |
| `cache-reconcile` | A change the cache noticed when it re-read the store, such as a bead another process closed. |

Neither names the agent or person who closed or changed the bead.

## Errors

Successful event queries write only data to stdout.

Operational failures are written to stderr as human-readable text and return a
non-zero exit status. Examples include:

- API discovery failure
- invalid flag combinations such as `--after` with `--after-cursor`
- stream setup failures returned by the API as Problem Details
- malformed or undecodable stream payloads

## Stability Contract

The CLI does not define independent event DTOs. Its stability contract is:

- the published supervisor OpenAPI schemas for `TypedEventStreamEnvelope`,
  `TypedTaggedEventStreamEnvelope`, `EventStreamEnvelope`, and
  `TaggedEventStreamEnvelope`
- the explicit CLI framing rules on this page:
  JSONL for list and stream modes, plain text for `--seq`, empty stdout for
  no-match list queries, and heartbeat and `stream_reset` suppression in
  stream mode

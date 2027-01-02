// Synthetic fixtures in the shapes internal/api/openapi.json declares, and a fake
// loopback supervisor shared by every test. Values are invented: no real mail or
// transcripts.
import { expect } from "vitest";
import { GcClient } from "../src/gc-client.js";
import type { SessionRef } from "../src/sessions.js";
import {
  buildTools,
  type CallerCtx,
  type Deps,
  type ToolDef,
  type ToolResult,
} from "../src/tools.js";

export const T0 = 1_800_000_000_000;
export const iso = (ms: number): string => new Date(ms).toISOString();

/** A complete session record; tests override only what they care about. */
export function session(over: Partial<SessionRef> & { id: string }): SessionRef {
  return {
    template: over.alias ?? over.id,
    state: "active",
    title: "",
    provider: "claude",
    session_name: over.id,
    created_at: iso(T0),
    attached: false,
    running: true,
    ...over,
  };
}

export const status = {
  name: "demo-city",
  path: "/srv/demo-city",
  version: "1.2.3",
  uptime_sec: 90061,
  suspended: false,
  agent_count: 40,
  rig_count: 9,
  running: 23,
  agents: { total: 40, running: 23, suspended: 5, quarantined: 1 },
  rigs: { total: 9, suspended: 0 },
  work: { in_progress: 12, ready: 1171, open: 3000 },
  mail: { unread: 29, total: 400 },
};

const totals = (invocations: number, cost: number) => ({
  invocations,
  compute_facts: 0,
  input_tokens: 1_000_000,
  output_tokens: 50_000,
  cache_read_tokens: 0,
  cache_creation_tokens: 0,
  wall_seconds: 60,
  cost_usd_estimate: cost,
  unpriced: 0,
});

export const usage = {
  available: true,
  recording: true,
  source: "x",
  today: totals(80, 12.5),
  recent: totals(10, 1),
  recent_window_secs: 3600,
  updated_at: iso(T0),
  partial: false,
};

export const sessions = {
  total: 3,
  items: [
    session({
      id: "city-wisp-aaa",
      alias: "architect",
      template: "backend/architect",
      last_active: "2026-11-21T16:30:00Z",
      rig: "backend",
    }),
    session({
      id: "city-wisp-bbb",
      state: "asleep",
      running: false,
      alias: "ops",
      template: "infra/ops",
      provider: "codex",
      last_active: "2026-11-21T10:00:00Z",
      rig: "infra",
    }),
    session({
      id: "city-wisp-ccc",
      alias: "coordinator",
      template: "coordinator",
      last_active: "2026-11-21T16:31:00Z",
    }),
  ],
};

export const transcript = {
  id: "city-wisp-aaa",
  template: "backend/architect",
  provider: "claude",
  format: "conversation",
  turns: [
    { role: "user", text: "please check the build", timestamp: "2026-11-21T16:00:00Z" },
    {
      role: "assistant",
      text:
        "Build is green. Using Bearer abcdefghijklmnop1234567890 for the call. " + "x".repeat(600),
      timestamp: "2026-11-21T16:01:00Z",
    },
    { role: "result", text: "[result] done", timestamp: "2026-11-21T16:02:00Z" },
  ],
  pagination: { has_older_messages: false, total_message_count: 3, returned_message_count: 3 },
};

const message = (
  id: string,
  from: string,
  subject: string,
  body: string,
  at: string,
  read: boolean,
) => ({
  id,
  from,
  to: "human",
  subject,
  body,
  created_at: at,
  read,
  thread_id: `t-${id}`,
});

export const mail = {
  total: 2,
  items: [
    message("m1", "coordinator", "Campaign phase 1 done", "details", "2026-11-21T16:20:00Z", false),
    message("m2", "ops", "Deploy ok", "x", "2026-11-21T15:00:00Z", true),
  ],
};

const bead = (id: string, title: string, priority: number) => ({
  id,
  title,
  status: "open",
  issue_type: "task",
  priority,
  created_at: "2026-11-21T12:00:00Z",
});

export const readyBeads = {
  total: 3,
  items: [bead("bd-1", "Fix the thing", 1), bead("bd-2", "Write the docs", 2)],
};

export const oneBead = {
  ...bead("bd-101", "Gas City MCP server for remote assistants", 1),
  assignee: "architect",
  is_blocked: false,
  updated_at: "2026-11-21T15:49:26Z",
  description: "GOAL: voice. Use token=abcdef123456 never. " + "d".repeat(900),
};

const event = (seq: number, type: string, ts: string, actor: string, subject: string) => ({
  seq,
  type,
  ts,
  actor,
  subject,
  payload: {},
});

export const events = {
  total: 3,
  next_cursor: "9",
  items: [
    event(7, "bead.closed", "2026-11-21T16:25:00Z", "worker-1", "bd-9"),
    event(8, "mail.sent", "2026-11-21T16:26:00Z", "coordinator", "m9"),
    event(9, "bead.closed", "2026-11-21T16:27:00Z", "worker-2", "bd-10"),
  ],
};

/** A route answer: a JSON body, a Response, or a function of the request producing either. */
export type Route = unknown | ((url: URL) => unknown);

/** One request the fake supervisor saw. */
export interface Call {
  method: string;
  url: URL;
  /** The path below /v0/city/<city>. */
  path: string;
  redirect?: RequestRedirect;
}

/**
 * A fake loopback supervisor. Routes are keyed by the path below /v0/city/<city>;
 * an exact key wins, then the longest key the path ends with, then a key ending
 * in "/" that the path starts with. Unknown paths answer 404.
 */
export function fakeGc(routes: Record<string, Route> = {}, city = "demo-city") {
  const calls: Call[] = [];
  const keys = Object.keys(routes).sort((a, b) => b.length - a.length);
  const fetchImpl = (async (input: string | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const path = url.pathname.replace(/^\/v0\/city\/[^/]+/, "");
    calls.push({ method: String(init?.method), url, path, redirect: init?.redirect });
    const key =
      path in routes
        ? path
        : (keys.find((k) => path.endsWith(k)) ??
          keys.find((k) => k.endsWith("/") && path.startsWith(k)));
    if (key === undefined) return Response.json({ detail: "nope" }, { status: 404 });
    const route = routes[key];
    const body = typeof route === "function" ? (route as (u: URL) => unknown)(url) : route;
    // Clone, so a Response given as a fixed route can answer more than once.
    return body instanceof Response ? body.clone() : Response.json(body);
  }) as typeof fetch;
  const gc = new GcClient({ baseUrl: "http://127.0.0.1:1", city, fetchImpl });
  return { gc, calls, fetchImpl };
}

/** A clock that moves only when slept on, so a bounded wait runs instantly in tests. */
export function fakeClock(start = T0, onSleep?: (t: number) => void) {
  const clock = {
    t: start,
    now: () => clock.t,
    sleep: async (ms: number) => {
      clock.t += ms;
      onSleep?.(clock.t);
    },
  };
  return clock;
}

/** Dependencies around a fake supervisor. */
export function fakeDeps(routes: Record<string, Route> = {}, extra: Partial<Deps> = {}) {
  const f = fakeGc(routes);
  const deps: Deps = {
    gc: f.gc,
    mailAgent: "human",
    now: () => new Date("2026-11-21T16:30:00Z"),
    ...extra,
  };
  return { ...f, deps };
}

/** Find one tool by name, failing the test when it is missing. */
export function toolNamed(tools: ToolDef[], name: string): ToolDef {
  const t = tools.find((x) => x.name === name);
  expect(t, name).toBeDefined();
  return t!;
}

/** Call one tool of a fresh tool set. */
export function call(
  deps: Deps,
  name: string,
  args: Record<string, unknown> = {},
  who?: CallerCtx,
): Promise<ToolResult> {
  return toolNamed(buildTools(deps, who), name).handler(args);
}

/** A structured field, typed by the caller. */
export const field = <T = unknown>(r: ToolResult, key: string): T => r.structured[key] as T;

/** Continuation arguments a tool returned under `key` (continue_read, older_read). */
export const nextArgs = (r: ToolResult, key: string): Record<string, unknown> =>
  field<{ arguments: Record<string, unknown> }>(r, key).arguments;

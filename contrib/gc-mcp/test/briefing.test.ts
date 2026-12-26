import { describe, expect, it } from "vitest";
import { SPOKEN_MAX } from "../src/session-tools.js";
import type { SessionRef } from "../src/sessions.js";
import type { Deps } from "../src/tools.js";
import { T0, call, fakeDeps, field, iso, session, type Route } from "./fixtures.js";

const SESS: SessionRef[] = [
  session({
    id: "city-wisp-a1",
    template: "rig-a/alpha",
    activity: "working",
    active_bead: "bd-1",
    last_active: iso(T0 - 10_000),
  }),
  session({
    id: "city-wisp-b1",
    template: "rig-a/beta",
    turn: { generation: 1, state: "running" },
    last_active: iso(T0 - 20_000),
  }),
  session({ id: "city-wisp-c1", alias: "coordinator", activity: "idle" }),
  session({ id: "city-wisp-q1", alias: "asker", activity: "idle" }),
  session({ id: "city-wisp-x1", alias: "broken", state: "stranded" }),
  session({ id: "city-wisp-sl", alias: "sleeper", state: "asleep", running: false }),
];

const bead = (id: string, title: string, over: Record<string, unknown> = {}) => ({
  id,
  title,
  status: "in_progress",
  issue_type: "task",
  created_at: iso(T0),
  ...over,
});

const BEADS: Record<string, ReturnType<typeof bead>> = {
  "bd-1": bead("bd-1", "Fix the login redirect"),
};
const IN_PROGRESS = [bead("bd-2", "Write the release notes", { assignee: "rig-a/beta" })];
const PENDING = [{ kind: "question", request_id: "q-1", session_id: "city-wisp-q1" }];

interface WorldOpts {
  sessions?: SessionRef[];
  /** The total the session list reports, when it differs from what it returns. */
  sessionsTotal?: number;
  pending?: unknown[];
  inProgress?: unknown[];
  beads?: Record<string, unknown>;
  detail?: Record<string, Partial<SessionRef>>;
  sessionPending?: Record<string, Record<string, unknown>>;
  /** Routes that answer 503. */
  fail?: string[];
  extra?: Partial<Deps>;
}

const down = () => Response.json({ detail: "down" }, { status: 503 });

function world(o: WorldOpts = {}) {
  const sessions = o.sessions ?? SESS;
  const beads = o.beads ?? BEADS;
  const failing = (key: string, r: Route): Route => (o.fail?.includes(key) ? down : r);
  const byId = (u: URL, suffix = "") =>
    sessions.find((s) => u.pathname.endsWith(`/session/${s.id}${suffix}`));
  return fakeDeps(
    {
      "/sessions": failing("sessions", {
        items: sessions,
        total: o.sessionsTotal ?? sessions.length,
      }),
      "/pending": failing("pending", (u: URL) => {
        const s = byId(u, "/pending");
        if (s) return { supported: true, pending: o.sessionPending?.[s.id] };
        const items = o.pending ?? PENDING;
        return { items, total: items.length };
      }),
      "/beads": failing("beads", () => {
        const items = o.inProgress ?? IN_PROGRESS;
        return { items, total: items.length };
      }),
      "/bead/": failing("bead", (u: URL) => {
        const id = decodeURIComponent(u.pathname.split("/bead/")[1] ?? "");
        return beads[id] ?? Response.json({ detail: "no bead" }, { status: 404 });
      }),
      "/session/": (u: URL) => {
        const s = byId(u);
        return s ? { ...s, ...o.detail?.[s.id] } : Response.json({}, { status: 404 });
      },
    },
    { defaultSession: "coordinator", ...o.extra },
  );
}

const spoken = (t: string) => expect(t.length).toBeLessThanOrEqual(SPOKEN_MAX);

describe("briefing: how are the agents doing", () => {
  it("says who needs the person, who is working on what, and the rest, within the spoken cap", async () => {
    const w = world();
    const r = await call(w.deps, "briefing");
    spoken(r.text);
    expect(r.text).toMatch(/^Needs you: /);
    expect(r.text).toMatch(/asker is waiting for input/);
    expect(r.text).toMatch(/broken looks stuck/);
    expect(r.text).toMatch(
      /2 agents are working: rig a alpha on Fix the login redirect and rig a beta on Write the release notes\./,
    );
    expect(r.text).toMatch(/1 idle/);
    expect(r.text).toMatch(/1 not running/);
    expect(r.text).not.toMatch(/city-wisp|bd-\d/);
    expect(field(r, "counts")).toEqual({
      working: 2,
      idle: 1,
      waiting: 1,
      stuck: 1,
      not_running: 1,
      reported_error: 0,
      unknown: 0,
    });
    const agents = field<{ id: string; state: string; task?: { id: string; title: string } }[]>(
      r,
      "agents",
    );
    expect(agents.find((a) => a.id === "city-wisp-a1")).toMatchObject({
      state: "working",
      task: { id: "bd-1", title: "Fix the login redirect" },
    });
    expect(agents.find((a) => a.id === "city-wisp-b1")?.task).toMatchObject({ id: "bd-2" });
    expect(r.structured).toMatchObject({ untrusted: true, unavailable: [] });
    expect(w.calls.every((c) => c.method === "GET")).toBe(true);
    const inProgress = w.calls.find((c) => c.path === "/beads");
    expect(inProgress?.url.searchParams.get("status")).toBe("in_progress");
  });

  it("an empty city says so plainly", async () => {
    const r = await call(world({ sessions: [], pending: [], inProgress: [] }).deps, "briefing");
    expect(r.text).toBe("There are no sessions in this city right now.");
    expect(field(r, "attention")).toEqual([]);
  });

  it("says plainly when nothing needs the person and nobody is seen working", async () => {
    const quiet = [SESS[2], SESS[5]];
    const r = await call(world({ sessions: quiet, pending: [], inProgress: [] }).deps, "briefing");
    expect(r.text).toBe(
      "Nothing needs you right now. Nobody is seen working. 1 idle, 1 not running.",
    );
  });

  it("keeps assigned work apart from observed activity", async () => {
    const holder = session({ id: "city-wisp-h1", alias: "holder", activity: "idle" });
    const r = await call(
      world({
        sessions: [holder],
        pending: [],
        inProgress: [bead("bd-7", "Tidy the docs", { assignee: "holder" })],
      }).deps,
      "briefing",
    );
    expect(field(r, "counts")).toMatchObject({ working: 0, idle: 1 });
    expect(r.text).toMatch(/1 agent not seen working holds assigned work\./);
    expect(field<{ task?: { id: string } }[]>(r, "agents")[0].task).toMatchObject({ id: "bd-7" });
  });

  it("stays within the spoken cap for a big city and still leads with what needs the person", async () => {
    const many = Array.from({ length: 60 }, (_, i) =>
      session({
        id: `city-wisp-m${i}`,
        template: `a-rig-with-a-long-name/agent-number-${i}`,
        activity: "working",
        active_bead: `bd-m${i}`,
        last_active: iso(T0 - i * 1000),
      }),
    );
    const beads = Object.fromEntries(
      many.map((s, i) => [
        s.active_bead!,
        bead(s.active_bead!, `A very long title about task number ${i} that goes on and on`),
      ]),
    );
    const pending = many
      .slice(0, 10)
      .map((s) => ({ kind: "question", request_id: "x", session_id: s.id }));
    const r = await call(
      world({ sessions: many, beads, pending, inProgress: [] }).deps,
      "briefing",
    );
    spoken(r.text);
    expect(r.text).toMatch(/^Needs you: 10 agents are waiting for input/);
    expect(r.text).toMatch(/\.$/); // whole sentences dropped to fit, never cut mid-sentence
    expect(field(r, "counts")).toMatchObject({ waiting: 10, working: 50 });
  });

  it("never reads or speaks the task of a session on the protected list", async () => {
    const w = world({ extra: { readDeny: ["rig-a/*"] } });
    const r = await call(w.deps, "briefing");
    spoken(r.text);
    expect(JSON.stringify(r)).not.toMatch(/Fix the login redirect|Write the release notes/);
    expect(JSON.stringify(r)).not.toMatch(/bd-1|bd-2/);
    expect(w.calls.some((c) => c.path.startsWith("/bead/"))).toBe(false);
    expect(r.text).toMatch(/2 agents are working: rig a alpha and rig a beta\./);
    const agents = field<{ id: string; protected?: boolean; task?: unknown }[]>(r, "agents");
    expect(agents.find((a) => a.id === "city-wisp-a1")).toMatchObject({ protected: true });
    expect(agents.find((a) => a.id === "city-wisp-a1")?.task).toBeUndefined();
  });

  it("an allow list protects every session not on it", async () => {
    const w = world({ extra: { peekAllow: ["coordinator"] } });
    const r = await call(w.deps, "briefing");
    expect(JSON.stringify(r)).not.toMatch(/Fix the login redirect|Write the release notes/);
    expect(w.calls.some((c) => c.path.startsWith("/bead/"))).toBe(false);
  });

  it("still briefs when one read fails, and says what it could not read", async () => {
    const r = await call(world({ fail: ["pending"] }).deps, "briefing");
    spoken(r.text);
    expect(field(r, "unavailable")).toEqual(["agents waiting for input"]);
    expect(r.text).toMatch(/I couldn't read the agents waiting for input\.$/);
    expect(r.text).toMatch(/2 agents are working/);
    expect(r.text).not.toMatch(/Nothing needs you/);
    expect(r.text).not.toMatch(/asker is waiting/);
  });

  it("without the session list it names what is missing and guesses nothing", async () => {
    const r = await call(world({ fail: ["sessions", "beads"] }).deps, "briefing");
    spoken(r.text);
    expect(field(r, "unavailable")).toEqual(["sessions", "work in progress"]);
    expect(r.text).toMatch(/I couldn't read the sessions and the work in progress\./);
    expect(r.text).not.toMatch(/working|Nobody|idle/);
    const none = await call(world({ fail: ["sessions", "pending", "beads"] }).deps, "briefing");
    expect(none.text).toBe(
      "I couldn't read the sessions, the agents waiting for input and the work in progress, so I can't tell how things are.",
    );
  });

  it("says when the session list came back incomplete", async () => {
    const r = await call(world({ sessionsTotal: 900 }).deps, "briefing");
    spoken(r.text);
    expect(r.text).toMatch(/The session list was incomplete\.$/);
    expect(field(r, "sessions")).toMatchObject({ counted: 6, total: 900, truncated: true });
  });

  it("a task title that cannot be read is reported, not invented", async () => {
    const r = await call(world({ fail: ["bead"] }).deps, "briefing");
    expect(r.text).toMatch(/working: rig a beta on Write the release notes and rig a alpha\./);
    const a1 = field<{ id: string; task?: Record<string, unknown> }[]>(r, "agents").find(
      (a) => a.id === "city-wisp-a1",
    );
    expect(a1?.task).toMatchObject({ id: "bd-1", title_unavailable: true });
  });

  it("redacts secrets and drops links from task titles", async () => {
    const beads = {
      "bd-1": bead("bd-1", "Rotate token=abcdef1234567890 see https://example.test/x"),
    };
    const r = await call(world({ beads, inProgress: [] }).deps, "briefing");
    const all = JSON.stringify(r);
    expect(all).not.toContain("abcdef1234567890");
    expect(all).not.toContain("https://example.test");
    expect(r.text).toMatch(/Rotate token=\[redacted\] see \[link\]/);
  });
});

describe("what_is_working_on: one agent's current task", () => {
  it("names the task of a working agent with an active bead", async () => {
    const r = await call(world().deps, "what_is_working_on", { session: "alpha" });
    expect(r.text).toBe("rig a alpha is working on Fix the login redirect.");
    expect(r.structured).toMatchObject({
      found: true,
      id: "city-wisp-a1",
      state: "working",
      derived: true,
      task: { id: "bd-1", title: "Fix the login redirect" },
      untrusted: true,
    });
  });

  it("falls back to in-progress work assigned to the agent", async () => {
    const r = await call(world().deps, "what_is_working_on", { session: "beta" });
    expect(r.text).toBe("rig a beta is working on Write the release notes.");
    expect(r.structured).toMatchObject({ task: { id: "bd-2", source: "assignee" } });
  });

  it("says plainly when an agent has no task", async () => {
    const r = await call(world().deps, "what_is_working_on", {});
    expect(r.text).toBe("coordinator is idle, with no task assigned.");
    expect(r.structured).toMatchObject({ found: true, state: "idle" });
    expect(r.structured.task).toBeUndefined();
  });

  it("says what a waiting agent asks and keeps its task", async () => {
    const r = await call(
      world({
        sessionPending: {
          "city-wisp-a1": { kind: "question", request_id: "q-9", prompt: "Ship it now?" },
        },
      }).deps,
      "what_is_working_on",
      { session: "alpha" },
    );
    expect(r.text).toBe(
      "rig a alpha is waiting for input: Ship it now? Its task is Fix the login redirect.",
    );
    spoken(r.text);
  });

  it("says what a not-running agent was assigned and never claims activity it cannot see", async () => {
    const sleeper = await call(world().deps, "what_is_working_on", { session: "sleeper" });
    expect(sleeper.text).toBe("sleeper is not running, with no task assigned.");
    const unknown = session({ id: "city-wisp-u1", alias: "quiet" });
    const r = await call(world({ sessions: [unknown] }).deps, "what_is_working_on", {
      session: "quiet",
    });
    expect(r.text).toBe("I can't tell what quiet is doing, and it has no task assigned.");
  });

  it("asks which one for an ambiguous name and reads nothing for an unknown one", async () => {
    const w = world();
    const many = await call(w.deps, "what_is_working_on", { session: "rig-a" });
    expect(many.text).toMatch(/which one\?$/);
    expect(many.structured).toMatchObject({ found: false, ambiguous: true });
    const none = await call(w.deps, "what_is_working_on", { session: "nobody-here" });
    expect(none.structured).toMatchObject({ found: false, reason: "no_match" });
    expect(w.calls.some((c) => c.path.startsWith("/bead"))).toBe(false);
  });

  it("refuses a protected session without reading its task", async () => {
    const w = world({ extra: { readDeny: ["rig-a/alpha"] } });
    const r = await call(w.deps, "what_is_working_on", { session: "alpha" });
    expect(r.structured).toMatchObject({ found: true, allowed: false, reason: "denied_session" });
    expect(JSON.stringify(r)).not.toMatch(/Fix the login redirect|bd-1/);
    expect(w.calls.some((c) => c.path.startsWith("/bead") || c.path.startsWith("/session/"))).toBe(
      false,
    );
  });

  it("reports a task whose title cannot be read instead of guessing", async () => {
    const r = await call(world({ fail: ["bead"] }).deps, "what_is_working_on", {
      session: "alpha",
    });
    expect(r.text).toBe("rig a alpha is working on bead bd-1, but I couldn't read its title.");
    expect(r.structured).toMatchObject({ task: { id: "bd-1", title_unavailable: true } });
  });

  it("redacts secrets and drops links from the task title, within the spoken cap", async () => {
    const beads = {
      "bd-1": bead(
        "bd-1",
        `Use Bearer abcdefghijklmnop1234567890 at https://example.test/${"y".repeat(400)}`,
      ),
    };
    const r = await call(world({ beads }).deps, "what_is_working_on", { session: "alpha" });
    spoken(r.text);
    expect(JSON.stringify(r)).not.toMatch(/abcdefghijklmnop1234567890|example\.test/);
    expect(r.text).toMatch(/\[redacted\] at \[link\]/);
  });
});

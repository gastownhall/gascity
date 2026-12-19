import { describe, expect, it } from "vitest";
import { z } from "zod";
import { SPOKEN_MAX, chunkAt, deriveState, replyId } from "../src/session-tools.js";
import type { SessionRef } from "../src/sessions.js";
import type { ToolResult } from "../src/tools.js";
import { buildTools } from "../src/tools.js";
import { T0, call, fakeDeps, field, iso, session } from "./fixtures.js";

const SESS: SessionRef[] = [
  session({ id: "city-wisp-own", alias: "owner-agent", attached: true }),
  session({ id: "city-wisp-a1", template: "rig-a/alpha", agent_name: "rig-a/alpha" }),
  session({ id: "city-wisp-b1", template: "rig-a/beta", agent_name: "rig-a/beta" }),
  session({ id: "city-wisp-c1", alias: "coordinator" }),
  session({ id: "city-wisp-sl", alias: "sleeper", state: "asleep", running: false }),
];

type Turn = { id?: string; role: string; text: string; timestamp?: string };
const asst = (ms: number, text: string): Turn => ({ role: "assistant", text, timestamp: iso(ms) });

interface WorldOpts {
  transcripts?: Record<string, Turn[]>;
  /** The transcript format the supervisor serves per session; "conversation" when unset. */
  formats?: Record<string, string>;
  detail?: Record<string, Partial<SessionRef>>;
  pending?: Record<string, Record<string, unknown>>;
  peekAllow?: string[];
}

function world(o: WorldOpts = {}) {
  const transcripts = o.transcripts ?? {};
  const byId = (u: URL, suffix = "") =>
    SESS.find((s) => u.pathname.endsWith(`/session/${s.id}${suffix}`));
  return fakeDeps(
    {
      "/sessions": { items: SESS, total: SESS.length },
      "/transcript": (u: URL) => {
        const s = byId(u, "/transcript");
        return {
          id: s?.id,
          format: o.formats?.[s?.id ?? ""] ?? "conversation",
          turns: transcripts[s?.id ?? ""] ?? [],
        };
      },
      "/pending": (u: URL) => ({
        supported: true,
        pending: o.pending?.[byId(u, "/pending")?.id ?? ""],
      }),
      "/session/": (u: URL) => {
        const s = byId(u);
        return s ? { ...s, ...o.detail?.[s.id] } : Response.json({}, { status: 404 });
      },
    },
    { defaultSession: "owner-agent", peekAllow: o.peekAllow },
  );
}

describe("session_state: working, idle, waiting for input", () => {
  it("reports each state from the supervisor's own fields in one short sentence", async () => {
    const w = world({
      detail: {
        "city-wisp-a1": { turn: { generation: 1, state: "running" } },
        "city-wisp-b1": { program_status: { state: "idle", since: iso(T0), working_children: 0 } },
        "city-wisp-c1": {
          program_status: {
            state: "blocked",
            kind: "permission",
            since: iso(T0),
            working_children: 0,
          },
        },
      },
      pending: {
        "city-wisp-own": {
          request_id: "q1",
          kind: "question",
          prompt: "Which branch should I use?",
          options: ["main", "dev"],
        },
      },
    });
    const state = async (s?: string) =>
      field<string>(await call(w.deps, "session_state", { session: s }), "state");
    expect(await state("alpha")).toBe("working");
    expect(await state("beta")).toBe("idle");
    expect(await state("coordinator")).toBe("waiting for input");
    expect(await state("sleeper")).toBe("not running");
    const waiting = await call(w.deps, "session_state", {});
    expect(waiting.structured).toMatchObject({
      state: "waiting for input",
      source: "pending interaction",
      waiting_for: { request_id: "q1", prompt: "Which branch should I use?" },
    });
    expect(waiting.text).toMatch(/waiting for input\. It asks: Which branch/);
    expect(waiting.text.length).toBeLessThanOrEqual(SPOKEN_MAX);
  });

  it("does not infer idle from a running session without observed activity", async () => {
    const w = world();
    const r = await call(w.deps, "session_state", { session: "alpha" });
    expect(r.structured.state).toBe("unknown");
    expect(r.text).not.toMatch(/is idle/);
  });

  it("keeps an explicit program error as an observation, not task failure or idle", async () => {
    const w = world({
      detail: {
        "city-wisp-a1": {
          program_status: { state: "error", since: iso(T0), working_children: 0 },
          activity: "idle",
        },
      },
    });
    const r = await call(w.deps, "session_state", { session: "alpha" });
    expect(r.structured).toMatchObject({ state: "reporting an error", source: "program_status" });
    expect(r.text).not.toMatch(/task failed|is idle/);
  });

  it("falls back to the list entry when the detail read fails", async () => {
    const { deps, calls } = fakeDeps({
      "/sessions": { items: SESS, total: SESS.length },
      "/session/": Response.json({ detail: "down" }, { status: 503 }),
    });
    const r = await call(deps, "session_state", { session: "sleeper" });
    expect(r.structured).toMatchObject({ found: true, state: "not running" });
    expect(calls.some((c) => c.path === "/session/city-wisp-sl")).toBe(true);
  });

  it("deriveState treats stranded or quarantined lifecycle states as stuck", () => {
    for (const state of ["stranded", "quarantined", "crashed"]) {
      expect(deriveState(session({ id: "x", state }), false), state).toBe("stuck");
    }
  });
});

describe("latest_reply and read_more: long replies in speakable pieces", () => {
  const long = Array.from(
    { length: 40 },
    (_, i) => `Sentence number ${i + 1} explains one more detail of the change.`,
  ).join(" ");

  it("latest_reply speaks the first piece and read_more continues to the end", async () => {
    const w = world({ transcripts: { "city-wisp-own": [asst(T0, long)] } });
    const first = await call(w.deps, "latest_reply", {});
    expect(first.text.length).toBeLessThanOrEqual(SPOKEN_MAX);
    expect(first.text).toContain("untrusted");
    expect(first.structured).toMatchObject({
      found: true,
      done: false,
      offset: 0,
      untrusted: true,
    });
    expect(field<string>(first, "page").length).toBeLessThanOrEqual(SPOKEN_MAX);
    expect(first.structured.total_chars).toBe(long.length);
    const id = field<string>(first, "reply_id");
    expect(id).toBe(replyId(iso(T0), long));
    expect(first.structured.read_original).toEqual({
      tool: "read_session",
      arguments: { session: "city-wisp-own", reply_id: id },
    });
    const pieces = [field<string>(first, "page")];
    let offset = field<number>(first, "next_offset");
    for (let n = 0; ; n++) {
      expect(n).toBeLessThan(40);
      const more = await call(w.deps, "read_more", { offset, reply_id: id });
      expect(more.text.length).toBeLessThanOrEqual(SPOKEN_MAX);
      pieces.push(field<string>(more, "page"));
      offset = field<number>(more, "next_offset");
      if (more.structured.done) break;
    }
    expect(pieces.join(" ")).toBe(long);
    const end = await call(w.deps, "read_more", { offset, reply_id: id });
    expect(end.text).toBe("That was the end of the reply.");
  });

  it("asks the transcript for one segment (tail=1), never more", async () => {
    const w = world({ transcripts: { "city-wisp-own": [asst(T0, "Hello there.")] } });
    await call(w.deps, "latest_reply", {});
    const reads = w.calls.filter((c) => c.path.endsWith("/transcript"));
    expect(reads.length).toBe(1);
    expect(reads[0].url.searchParams.get("tail")).toBe("1");
  });

  it("read_more stays on the selected reply when a newer reply exists", async () => {
    const longReply = "The first long reply continues with useful words. ".repeat(25);
    const turns = [asst(T0 + 10, longReply)];
    const w = world({ transcripts: { "city-wisp-own": turns } });
    const first = await call(w.deps, "latest_reply", {});
    const id = field<string>(first, "reply_id");
    expect(first.structured.done).toBe(false);
    turns.push(asst(T0 + 20, "A newer reply exists too."));

    const pieces = [field<string>(first, "page")];
    let page: ToolResult = first;
    for (let n = 0; !page.structured.done; n++) {
      expect(n).toBeLessThan(30);
      page = await call(w.deps, "read_more", {
        reply_id: id,
        offset: field<number>(page, "next_offset"),
      });
      expect(page.structured.reply_id).toBe(id);
      expect(page.structured.changed).toBeUndefined();
      pieces.push(field<string>(page, "page"));
    }
    expect(pieces.join(" ")).toBe(longReply.trim());

    const latest = await call(w.deps, "read_more", { offset: 0 });
    expect(latest.structured.page).toBe("A newer reply exists too.");

    turns.shift();
    const missing = await call(w.deps, "read_more", {
      reply_id: id,
      offset: field<number>(first, "next_offset"),
    });
    expect(missing.structured).toMatchObject({
      changed: true,
      reason: "reply_unavailable",
      reply_id: id,
    });
    expect(missing.text).toMatch(/reply changed/);
    expect(missing.structured.page).toBeUndefined();

    turns.length = 0;
    const gone = await call(w.deps, "read_more", { reply_id: id, offset: 0 });
    expect(gone.structured).toMatchObject({ reason: "reply_unavailable" });
    expect(gone.structured.done).toBeUndefined();
  });

  it("chunkAt breaks at sentence or word boundaries and never loses characters", () => {
    let off = 0;
    let out = "";
    for (let i = 0; i < 100 && off < long.length; i++) {
      const c = chunkAt(long, off, 200);
      out += (out ? " " : "") + c.chunk;
      off = c.next;
      if (c.done) break;
    }
    expect(out.replace(/\s+/g, " ")).toBe(long);
    expect(chunkAt("short one", 0, 200)).toMatchObject({ chunk: "short one", done: true });
  });

  it("redacts secrets and drops links before anyone hears the reply", async () => {
    const secret = ["gh", "p_", "A1b2C3d4E5f6G7h8I9j0K1l2M3n4"].join("");
    const w = world({
      transcripts: {
        "city-wisp-own": [asst(T0, `Use ${secret} and see https://evil.example/x for details.`)],
      },
    });
    const r = await call(w.deps, "latest_reply", {});
    expect(r.text).not.toContain(secret);
    expect(r.text).not.toContain("evil.example");
    expect(JSON.stringify(r.structured)).not.toContain(secret);
  });

  it("a session that has said nothing yet is spoken as such", async () => {
    const r = await call(world().deps, "latest_reply", {});
    expect(r.text).toMatch(/has not said anything yet/);
  });

  it("a terminal-preview fallback is reported as unreadable, never as 'no reply'", async () => {
    const owner = SESS.find((x) => x.alias === "owner-agent")!;
    const w = world({
      formats: { [owner.id]: "text" },
      transcripts: {
        [owner.id]: [{ role: "output", text: "$ make test\nok", timestamp: iso(T0) }],
      },
    });
    for (const [tool, args] of [
      ["latest_reply", {}],
      ["read_more", { offset: 0 }],
    ] as const) {
      const r = await call(w.deps, tool, args);
      expect(r.text, tool).toMatch(/transcript is unavailable/);
      expect(r.text, tool).not.toMatch(/has not said anything|end of the reply/);
      expect(r.structured, tool).toMatchObject({
        reply_available: false,
        reason: "conversation_unavailable",
        available_projection: "terminal_preview",
        preview: { tool: "peek_session", arguments: { session: owner.id } },
      });
    }
    // peek_session is the preview: it still shows the terminal output.
    const peek = await call(w.deps, "peek_session", {});
    expect(peek.text).toContain("make test");
  });

  it("an unknown projection is unreadable too", async () => {
    const owner = SESS.find((x) => x.alias === "owner-agent")!;
    const r = await call(world({ formats: { [owner.id]: "structured" } }).deps, "latest_reply", {});
    expect(r.structured).toMatchObject({
      reason: "conversation_unavailable",
      available_projection: "unknown",
    });
  });

  it("ambiguous and unknown names are asked about and read nothing", async () => {
    const w = world();
    const amb = await call(w.deps, "latest_reply", { session: "rig-a" });
    expect(amb.text).toMatch(/which one\?/);
    expect(w.calls.some((c) => c.path.endsWith("/transcript"))).toBe(false);
  });
});

describe("every per-session tool: read-only, optional session, speakable", () => {
  it("annotations, optional session, and spoken text within 280 chars", async () => {
    const w = world({ transcripts: { "city-wisp-own": [asst(T0, "x".repeat(2000))] } });
    const tools = buildTools(w.deps);
    for (const name of ["session_state", "latest_reply", "read_more"]) {
      const t = tools.find((x) => x.name === name)!;
      expect(t.annotations.readOnlyHint).toBe(true);
      expect(z.object(t.inputShape).safeParse({}).success, name).toBe(name !== "read_more");
      expect(z.object(t.inputShape).safeParse({ offset: 0 }).success, name).toBe(true);
      const r = await t.handler(name === "read_more" ? { offset: 0 } : {});
      expect(r.text.length, name).toBeLessThanOrEqual(SPOKEN_MAX);
    }
  });
});

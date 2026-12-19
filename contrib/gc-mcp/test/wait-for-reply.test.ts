import { describe, expect, it } from "vitest";
import { z } from "zod";
import { GcClient } from "../src/gc-client.js";
import { CHAT_PAGE_CHARS, SPOKEN_MAX, replyId } from "../src/session-tools.js";
import type { SessionRef } from "../src/sessions.js";
import { buildTools, type ToolResult } from "../src/tools.js";
import { MAX_WAIT_S, POLL_MS, WAIT_DEFAULT_S } from "../src/wait-for-reply.js";
import { T0, fakeClock, fakeDeps, field, iso, nextArgs, session } from "./fixtures.js";

const OWN = "city-wisp-own";
const SESS: SessionRef[] = [
  session({ id: OWN, alias: "owner-agent" }),
  session({ id: "city-wisp-a1", alias: "alpha" }),
];

type Turn = { id?: string; role: string; text: string; timestamp?: string };
const asst = (ms: number, text: string, id?: string): Turn => ({
  id,
  role: "assistant",
  text,
  timestamp: iso(ms),
});

interface WorldOpts {
  transcripts?: Record<string, Turn[]>;
  formats?: Record<string, string>;
  detail?: Record<string, Partial<SessionRef>>;
  /** Called after every fake sleep with the new time. */
  onSleep?: (t: number) => void;
  /** When false, the fake supervisor ignores the `after` cursor and serves the whole segment. */
  honorAfter?: boolean;
}

/** A fake supervisor whose clock moves only when the wait sleeps; a live agent's last_active moves with it. */
function world(o: WorldOpts = {}) {
  const transcripts = o.transcripts ?? {};
  const detail = o.detail ?? {};
  const clock = fakeClock(T0, (t) => o.onSleep?.(t));
  const idIn = (u: URL) => SESS.find((s) => u.pathname.includes(`/session/${s.id}`))?.id ?? "";
  const f = fakeDeps(
    {
      "/sessions": { items: SESS, total: SESS.length },
      "/transcript": (u: URL) => {
        const id = idIn(u);
        const turns = transcripts[id] ?? [];
        const after = o.honorAfter === false ? null : u.searchParams.get("after");
        return {
          id,
          template: id,
          provider: "claude",
          format: o.formats?.[id] ?? "conversation",
          turns: after ? turns.slice(turns.findIndex((t) => t.id === after) + 1) : turns,
        };
      },
      "/session/": (u: URL) => {
        const s = SESS.find((x) => x.id === idIn(u))!;
        return { ...s, last_active: iso(clock.t), ...detail[s.id] };
      },
    },
    { defaultSession: "owner-agent", clock, now: () => new Date(clock.t) },
  );
  const wait = (args: Record<string, unknown> = {}): Promise<ToolResult> =>
    buildTools(f.deps)
      .find((t) => t.name === "wait_for_reply")!
      .handler(args);
  const transcriptReads = () => f.calls.filter((c) => c.path.endsWith("/transcript"));
  return { ...f, clock, transcripts, detail, wait, transcriptReads };
}

const waited = (r: ToolResult) => field<number>(r, "waited_ms");

describe("wait_for_reply: bounded, from a boundary, never the answer while the turn runs", () => {
  it("with no reply, says so after the default 10 s with a bounded number of reads", async () => {
    const w = world();
    const r = await w.wait();
    expect(WAIT_DEFAULT_S).toBe(10);
    expect(waited(r)).toBe(WAIT_DEFAULT_S * 1000);
    expect(r.text).toMatch(/^No new reply from owner-agent yet/);
    expect(r.text.length).toBeLessThanOrEqual(SPOKEN_MAX);
    expect(r.structured).toMatchObject({
      found: true,
      complete: false,
      completion: "not_proven",
      reply_available: false,
      page: "",
      since: `m${T0}`,
    });
    expect(nextArgs(r, "continue_wait")).toEqual({
      session: OWN,
      since: `m${T0}`,
      max_seconds: WAIT_DEFAULT_S,
    });
    expect(field<number>(r, "fetches")).toBeLessThanOrEqual(3);
    expect(w.transcriptReads().length).toBeLessThanOrEqual(3);
    expect(w.transcriptReads().every((c) => c.url.searchParams.get("tail") === "1")).toBe(true);
    // A cheap session read per poll, the session lookup and at most three transcripts.
    expect(w.calls.length).toBeLessThanOrEqual(Math.ceil(10_000 / POLL_MS) + 1 + 1 + 3);
  });

  it("max_seconds is 1..20: the schema refuses more, a direct call is clamped", async () => {
    const w = world();
    const t = buildTools(w.deps).find((x) => x.name === "wait_for_reply")!;
    const shape = z.object(t.inputShape);
    expect(shape.safeParse({ max_seconds: MAX_WAIT_S + 1 }).success).toBe(false);
    expect(shape.safeParse({ max_seconds: 0 }).success).toBe(false);
    expect(shape.safeParse({ max_seconds: MAX_WAIT_S }).success).toBe(true);
    expect(waited(await t.handler({ max_seconds: 9999 }))).toBe(MAX_WAIT_S * 1000);
    expect(waited(await t.handler({ max_seconds: 3 }))).toBe(3000);
  });

  it("returns a reply written after the boundary, never an older one", async () => {
    const old = asst(T0 - 60_000, "An OLD reply from before the wait.");
    const w = world({
      transcripts: { [OWN]: [old] },
      onSleep: (t) => {
        if (t >= T0 + 3000 && w.transcripts[OWN].length === 1) {
          w.transcripts[OWN].push(asst(T0 + 2500, "Done. All 160 tests pass."));
        }
      },
    });
    const r = await w.wait();
    expect(r.structured).toMatchObject({
      complete: false,
      completion: "not_proven",
      reply_available: true,
      page: "Done. All 160 tests pass.",
    });
    expect(r.text).toContain("completion unverified");
    expect(r.text).not.toContain("OLD reply");
    expect(r.text.length).toBeLessThanOrEqual(SPOKEN_MAX);
    expect(waited(r)).toBeLessThan(WAIT_DEFAULT_S * 1000);
  });

  it("honours since from a previous result, so an earlier reply is still found", async () => {
    const w = world({ transcripts: { [OWN]: [asst(T0 - 5000, "Finished a moment ago.")] } });
    const r = await w.wait({ since: `m${T0 - 10_000}`, max_seconds: 2 });
    expect(r.structured).toMatchObject({ reply_available: true, since: `m${T0 - 10_000}` });
    expect(r.text).toContain("Finished a moment ago");
    const later = await w.wait({ since: `m${T0}`, max_seconds: 2 });
    expect(later.structured).toMatchObject({ reply_available: false, page: "" });
  });

  it("a malformed since is refused by the schema and ignored by the handler", async () => {
    const w = world({ transcripts: { [OWN]: [asst(T0 - 5000, "Older than now.")] } });
    const t = buildTools(w.deps).find((x) => x.name === "wait_for_reply")!;
    for (const bad of ["yesterday", "m123", `m${T0}x`, `x${T0}`]) {
      expect(z.object(t.inputShape).safeParse({ since: bad }).success, bad).toBe(false);
      const r = await t.handler({ since: bad, max_seconds: 1 });
      expect(r.structured, bad).toMatchObject({ reply_available: false, page: "" });
      expect(field<string>(r, "since"), bad).toBe(`m${w.clock.t - 1000}`);
    }
  });

  it("text written while the turn runs is interim progress, and the final message once it ends", async () => {
    const w = world({
      transcripts: { [OWN]: [asst(T0 + 500, "I'll check the tests.")] },
      detail: { [OWN]: { turn: { generation: 1, state: "running" } } },
    });
    const interim = await w.wait({ max_seconds: 3 });
    expect(interim.structured).toMatchObject({
      interim: true,
      turn_complete: false,
      turn_state: "running",
      reply_available: false,
      completion: "not_proven",
      page: "I'll check the tests.",
    });
    expect(interim.text).toMatch(/still working; interim progress, not its answer/);
    expect(interim.text.length).toBeLessThanOrEqual(SPOKEN_MAX);
    const next = nextArgs(interim, "continue_wait");
    expect(next).toEqual({ session: OWN, since: `m${T0}`, max_seconds: 3 });

    w.transcripts[OWN].push(asst(T0 + 4000, "Tests pass; here is the result."));
    w.detail[OWN] = { turn: { generation: 1, state: "ended" } };
    const final = await w.wait(next);
    expect(final.structured).toMatchObject({
      turn_complete: true,
      interim: false,
      turn_state: "ended",
      reply_available: true,
      complete: false,
      completion: "not_proven",
      page: "Tests pass; here is the result.",
    });
    expect(final.text).toMatch(/finished its turn/);
    expect(final.text).toMatch(/task completion unverified/);
  });

  it("a reply still growing at the deadline is interim progress, not the answer", async () => {
    let n = 0;
    const w = world({
      detail: { [OWN]: { activity: "working" } },
      onSleep: (t) => {
        n++;
        w.transcripts[OWN] = [asst(t - 100, "Working on it " + "step ".repeat(n))];
      },
    });
    const r = await w.wait({ max_seconds: 6 });
    expect(r.structured).toMatchObject({ interim: true, complete: false, turn_complete: false });
    expect(field<string>(r, "page")).toContain("Working on it");
    expect(r.text).toMatch(/untrusted/);
    expect(field<number>(r, "fetches")).toBeLessThanOrEqual(3);
  });

  it("without a turn signal, continue_wait skips the reply it returned via after_reply_id", async () => {
    const w = world({ transcripts: { [OWN]: [asst(T0 + 1, "I'll inspect the PR.")] } });
    const first = await w.wait({ max_seconds: 1 });
    const id = replyId(iso(T0 + 1), "I'll inspect the PR.");
    expect(first.structured).toMatchObject({ reply_available: true, reply_id: id });
    expect(first.structured.turn_complete).toBeUndefined();
    expect(nextArgs(first, "continue_wait")).toEqual({
      session: OWN,
      since: `m${T0}`,
      after_reply_id: id,
      max_seconds: 1,
    });
    // Nothing new: the 1 s budget is spent polling, not returned at once in a hot loop.
    const unchanged = await w.wait(nextArgs(first, "continue_wait"));
    expect(unchanged.structured).toMatchObject({ reply_available: false, page: "" });
    expect(waited(unchanged)).toBe(1000);
    expect(unchanged.text).not.toContain("inspect the PR");
    expect(nextArgs(unchanged, "continue_wait")).toEqual(nextArgs(first, "continue_wait"));

    w.transcripts[OWN].push(asst(T0 + 2, "It adds a column toggle."));
    const second = await w.wait(nextArgs(unchanged, "continue_wait"));
    expect(second.structured.page).toBe("It adds a column toggle.");
  });

  it("an acknowledged reply that is gone reports unknown continuity and stops", async () => {
    const w = world({ transcripts: { [OWN]: [asst(T0 + 1, "Something else.")] } });
    const r = await w.wait({ after_reply_id: "0123456789ab", max_seconds: 1 });
    expect(r.structured).toMatchObject({
      reason: "reply_cursor_unavailable",
      reply_available: false,
      page: "",
    });
    expect(r.structured.continue_wait).toBeUndefined();
    expect(r.text).toMatch(/Continuity is unknown/);
  });

  it("reads the transcript after a stable cursor, and stops when its continuity is lost", async () => {
    const segment = [
      { id: "e1", role: "user", text: "please check", timestamp: iso(T0 - 3000) },
      asst(T0 - 2000, "Earlier answer.", "e2"),
      { id: "e3", role: "user", text: "and now this", timestamp: iso(T0 - 1000) },
    ];
    const ok = world({
      transcripts: { [OWN]: [...segment] },
      onSleep: (t) => {
        if (ok.transcriptReads().length === 1) {
          ok.transcripts[OWN].push(asst(t, "Fresh answer.", "e4"));
        }
      },
    });
    const r = await ok.wait({ max_seconds: 5 });
    expect(r.structured.page).toBe("Fresh answer.");
    const reads = ok.transcriptReads();
    expect(reads[0].url.searchParams.get("after")).toBeNull();
    expect(reads[1].url.searchParams.get("after")).toBe("e2");

    const lost = world({ transcripts: { [OWN]: [...segment] }, honorAfter: false });
    const gap = await lost.wait({ max_seconds: 5 });
    expect(gap.structured).toMatchObject({
      reason: "reply_cursor_unavailable",
      complete: false,
      completion: "not_proven",
      reply_available: false,
    });
    expect(gap.text).toMatch(/do not resend/i);
    expect(gap.structured.continue_wait).toBeUndefined();
  });

  for (const [state, reason, words] of [
    ["blocked", "agent_needs_input", "waiting for input"],
    ["error", "agent_reported_error", "reporting an error"],
  ] as const) {
    it(`stops at once when the program reports ${state}`, async () => {
      const w = world({
        detail: {
          [OWN]: {
            program_status: { state, kind: "permission", since: iso(T0), working_children: 0 },
          },
        },
      });
      const r = await w.wait({ max_seconds: 20 });
      expect(r.structured).toMatchObject({
        reason,
        wait_stopped: true,
        complete: false,
        completion: "not_proven",
        reply_available: false,
        agent_observation: { state: words, source: "program_status" },
      });
      expect(waited(r)).toBe(0);
      expect(r.text).toContain(`owner-agent is ${words}`);
      expect(r.text.length).toBeLessThanOrEqual(SPOKEN_MAX);
    });
  }

  it("returns a candidate available while blocked, with the blocker reported beside it", async () => {
    const w = world({
      transcripts: { [OWN]: [asst(T0 + 1, "Which branch?")] },
      detail: {
        [OWN]: {
          program_status: {
            state: "blocked",
            kind: "question",
            since: iso(T0),
            working_children: 0,
          },
        },
      },
    });
    const r = await w.wait({ max_seconds: 20 });
    expect(r.structured).toMatchObject({
      page: "Which branch?",
      complete: false,
      agent_observation: { state: "waiting for input", source: "program_status", kind: "question" },
    });
    expect(r.structured.continue_wait).toBeUndefined();
  });

  it("a terminal-preview fallback stops the wait as unreadable, never 'no reply'", async () => {
    const w = world({
      formats: { [OWN]: "text" },
      transcripts: { [OWN]: [{ role: "output", text: "$ make test\nok", timestamp: iso(T0 + 1) }] },
    });
    const r = await w.wait({ max_seconds: 20 });
    expect(r.structured).toMatchObject({
      found: true,
      reply_available: false,
      complete: false,
      completion: "not_proven",
      reason: "conversation_unavailable",
      available_projection: "terminal_preview",
      wait_stopped: true,
      since: `m${T0}`,
      preview: { tool: "peek_session", arguments: { session: OWN } },
    });
    expect(waited(r)).toBeLessThan(POLL_MS);
    expect(r.structured.continue_wait).toBeUndefined();
    expect(r.text).not.toMatch(/No new reply/);
    expect(JSON.stringify(r.structured)).not.toContain("make test");

    const unknown = await world({ formats: { [OWN]: "structured" } }).wait({ max_seconds: 5 });
    expect(unknown.structured).toMatchObject({
      reason: "conversation_unavailable",
      available_projection: "unknown",
    });
  });

  it("a transcript read that times out is reported as unknown, not as no reply", async () => {
    const w = world();
    const inner = w.fetchImpl;
    const fetchImpl = (async (input: string | URL, init?: RequestInit) => {
      if (String(input).includes("/transcript")) throw new DOMException("aborted", "AbortError");
      return inner(input, init);
    }) as typeof fetch;
    w.deps.gc = new GcClient({ baseUrl: "http://127.0.0.1:1", city: "demo-city", fetchImpl });
    const r = await w.wait({ max_seconds: 5 });
    expect(r.structured).toMatchObject({
      complete: false,
      completion: "not_proven",
      reply_available: false,
      reason: "read_timeout",
    });
    expect(r.text).toMatch(/do not resend/);
  });

  it("chat mode returns a chat page and keeps the mode in continue_wait", async () => {
    const long = "A sentence with a few more words in it. ".repeat(200).trim();
    const w = world({ transcripts: { [OWN]: [asst(T0 + 1, long)] } });
    const r = await w.wait({ mode: "chat", max_seconds: 1 });
    const page = field<string>(r, "page");
    expect(page.length).toBeLessThanOrEqual(CHAT_PAGE_CHARS);
    expect(page.length).toBeGreaterThan(SPOKEN_MAX);
    expect(r.structured).toMatchObject({ mode: "chat", max_chars: CHAT_PAGE_CHARS });
    expect(r.text).toMatch(/untrusted/);
    expect(nextArgs(r, "continue_wait")).toMatchObject({
      mode: "chat",
      max_chars: CHAT_PAGE_CHARS,
    });
    const spoken = await w.wait({ max_seconds: 1 });
    expect(spoken.text.length).toBeLessThanOrEqual(SPOKEN_MAX);
    expect(spoken.structured.mode).toBeUndefined();
  });

  it("is read-only, takes an optional session, and resolves names like the other tools", async () => {
    const w = world();
    const t = buildTools(w.deps).find((x) => x.name === "wait_for_reply")!;
    expect(t.annotations.readOnlyHint).toBe(true);
    expect(z.object(t.inputShape).safeParse({}).success).toBe(true);
    expect(t.description.length).toBeLessThanOrEqual(420);
    const named = await w.wait({ session: "alpha", max_seconds: 1 });
    expect(named.structured).toMatchObject({ id: "city-wisp-a1", reply_available: false });
    const none = await w.wait({ session: "nobody", max_seconds: 1 });
    expect(none.structured).toMatchObject({ found: false, waited_ms: 0 });
    expect(w.transcriptReads().every((c) => c.path.includes("city-wisp-a1"))).toBe(true);
  });
});

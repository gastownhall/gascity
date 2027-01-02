import { describe, expect, it } from "vitest";
import { globMatch, readVerdict, validatePatterns } from "../src/access.js";
import type { Deps } from "../src/tools.js";
import { T0, call, fakeDeps, iso, session } from "./fixtures.js";

const SESS = [
  session({ id: "city-wisp-own", alias: "owner-agent", activity: "idle" }),
  session({ id: "city-wisp-b2", alias: "private-worker-2", activity: "in-turn" }),
  session({ id: "city-wisp-alp", template: "rig-a/alpha", activity: "idle" }),
  session({ id: "city-wisp-crd", alias: "coordinator", activity: "idle" }),
];
const TURNS = [{ role: "assistant", text: "Here is what I did.", timestamp: iso(T0 + 1000) }];

function world(over: Partial<Pick<Deps, "peekAllow" | "readDeny">> = {}) {
  const f = fakeDeps(
    {
      "/sessions": { items: SESS, total: SESS.length },
      "/transcript": { id: "x", format: "conversation", turns: TURNS },
      "/pending": { supported: true },
      "/session/": (u: URL) => SESS.find((s) => u.pathname.endsWith(`/${s.id}`)) ?? {},
    },
    { defaultSession: "owner-agent", ...over },
  );
  return f;
}

// Every tool that reads one session's content.
const READ_TOOLS: [string, Record<string, unknown>][] = [
  ["peek_session", {}],
  ["session_state", {}],
  ["latest_reply", {}],
  ["read_more", { offset: 0 }],
  ["read_session", {}],
];

describe("by default no session is denied", () => {
  it("every session-reading tool reads any session", async () => {
    const w = world();
    for (const s of ["private-worker-2", "alpha", "coordinator", "owner-agent"]) {
      for (const [name, args] of READ_TOOLS) {
        const r = await call(w.deps, name, { session: s, ...args });
        expect(r.structured.allowed, `${name} ${s}`).not.toBe(false);
        expect(r.text, `${name} ${s}`).not.toMatch(/protected|not on the list|will not read/i);
      }
    }
    const r = await call(w.deps, "latest_reply", { session: "private-worker-2" });
    expect(r.text).toMatch(/private-worker-2 said/);
  });

  it("readVerdict allows without lists, and an empty allow list allows everything", async () => {
    expect(readVerdict(world().deps, SESS[1])).toEqual({ ok: true });
    const w = world({ peekAllow: [] });
    expect((await call(w.deps, "latest_reply", { session: "alpha" })).text).toMatch(
      /rig-a slash alpha said/,
    );
  });
});

describe("operator lists refuse with a speakable and a machine reason", () => {
  it("GC_MCP_READ_DENY_SESSIONS blocks every session-reading tool for matching sessions", async () => {
    const w = world({ readDeny: ["private-*"] });
    for (const [name, args] of READ_TOOLS) {
      const r = await call(w.deps, name, { session: "private-worker-2", ...args });
      expect(r.text, name).toBe(
        "private worker 2 is on the protected list, so I will not read it. Ask the owner to change the list if you want that.",
      );
      expect(r.structured, name).toMatchObject({
        found: true,
        allowed: false,
        reason: "denied_session",
        name: "private worker 2",
      });
    }
    expect(w.calls.some((c) => c.path.endsWith("/transcript"))).toBe(false);
    expect((await call(w.deps, "latest_reply", { session: "alpha" })).text).toMatch(
      /rig-a slash alpha said/,
    );
  });

  it("GC_MCP_PEEK_ALLOW restricts reading to the listed sessions", async () => {
    const w = world({ peekAllow: ["coordinator"] });
    for (const [name, args] of READ_TOOLS) {
      const r = await call(w.deps, name, { session: "alpha", ...args });
      expect(r.structured, name).toMatchObject({
        found: true,
        allowed: false,
        reason: "not_in_allow_list",
        name: "rig a alpha",
      });
      expect(r.text, name).toBe(
        "rig a alpha is not on the list of agents I may read. Ask the owner to add it.",
      );
    }
    expect((await call(w.deps, "latest_reply", { session: "coordinator" })).text).toMatch(
      /coordinator said/,
    );
    // The default session is not exempt.
    expect((await call(w.deps, "latest_reply", {})).structured).toMatchObject({
      reason: "not_in_allow_list",
    });
  });

  it("gc_api_read is refused whenever either list is set, before any supervisor call", async () => {
    for (const over of [{ readDeny: ["private-*"] }, { peekAllow: ["coordinator"] }]) {
      const w = world(over);
      const r = await call(w.deps, "gc_api_read", {
        operation: "get-v0-city-by-city-name-sessions",
      });
      expect(r.structured).toMatchObject({ error: true });
      expect(w.calls).toHaveLength(0);
    }
  });
});

describe("patterns", () => {
  it("glob with * only, anchored and case-insensitive", () => {
    expect(globMatch("private-*", "Private-Worker")).toBe(true);
    expect(globMatch("private-*", "my-private-worker")).toBe(false);
    expect(globMatch("rig-a/*", "rig-a/alpha")).toBe(true);
    expect(globMatch("a.b", "aXb")).toBe(false);
  });

  it("validatePatterns refuses anything that could be a regex or a path trick", () => {
    expect(validatePatterns(["a*", "rig/b", "x:y"], "L")).toEqual(["a*", "rig/b", "x:y"]);
    for (const bad of ["(a)", "a b", "a?", "", "x".repeat(129)]) {
      expect(() => validatePatterns([bad], "L"), bad).toThrow(/^L: /);
    }
  });
});

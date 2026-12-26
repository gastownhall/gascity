import { describe, expect, it } from "vitest";
import {
  disambiguation,
  listPages,
  normalize,
  resolveIn,
  resolveSession,
  spokenName,
  type SessionRef,
} from "../src/sessions.js";
import { SPOKEN_MAX } from "../src/session-tools.js";
import { call, fakeDeps, fakeGc, session } from "./fixtures.js";

const SESS: SessionRef[] = [
  session({ id: "city-wisp-own", alias: "owner-agent", template: "owner-agent" }),
  session({ id: "city-wisp-a1", template: "rig-a/alpha", agent_name: "rig-a/alpha" }),
  session({ id: "city-wisp-b1", template: "rig-a/beta", agent_name: "rig-a/beta" }),
  session({ id: "city-wisp-c1", alias: "coordinator", template: "coordinator" }),
  session({ id: "city-wisp-c2", template: "backend/coordinator-helper" }),
  session({ id: "city-wisp-sl", alias: "sleeper", template: "sleep", state: "asleep" }),
];

const hitsOf = (r: ReturnType<typeof resolveIn>) => (r.kind === "many" ? r.hits : []);

describe("name resolution: a spoken name becomes one live session or a question", () => {
  it("normalises speech: case, 'slash', separators, 'the', trailing 'session'", () => {
    expect(normalize("Rig A slash Alpha")).toBe("rig-a-alpha");
    expect(normalize("rig-a/alpha")).toBe("rig-a-alpha");
    expect(normalize("the coordinator")).toBe("coordinator");
    expect(normalize("Owner Agent session")).toBe("owner-agent");
    expect(normalize("city_wisp.aaa")).toBe("city-wisp-aaa");
  });

  it("an exact match wins over a session that merely contains the name", () => {
    expect(resolveIn(SESS, "coordinator")).toMatchObject({
      kind: "one",
      hit: { id: "city-wisp-c1" },
    });
    expect(resolveIn(SESS, "the coordinator")).toMatchObject({
      kind: "one",
      hit: { id: "city-wisp-c1" },
    });
    expect(resolveIn(SESS, "CITY-WISP-A1")).toMatchObject({
      kind: "one",
      hit: { id: "city-wisp-a1" },
    });
  });

  it("a unique prefix, suffix or contains match resolves", () => {
    expect(resolveIn(SESS, "alpha")).toMatchObject({ kind: "one", hit: { id: "city-wisp-a1" } });
    expect(resolveIn(SESS, "rig-a slash alpha")).toMatchObject({
      kind: "one",
      hit: { id: "city-wisp-a1" },
    });
    expect(resolveIn(SESS, "owner")).toMatchObject({ kind: "one", hit: { id: "city-wisp-own" } });
    expect(resolveIn(SESS, "helper")).toMatchObject({ kind: "one", hit: { id: "city-wisp-c2" } });
  });

  it("several candidates at the deciding tier are all returned, and asked about", () => {
    const r = resolveIn(SESS, "rig-a");
    expect(r.kind).toBe("many");
    expect(
      hitsOf(r)
        .map((h) => h.id)
        .sort(),
    ).toEqual(["city-wisp-a1", "city-wisp-b1"]);
    expect(disambiguation(hitsOf(r))).toMatch(
      /^I found rig-a slash (alpha|beta) and rig-a slash (alpha|beta), which one\?$/,
    );
  });

  it("unknown, too short and unsafe names never match", () => {
    expect(resolveIn(SESS, "nobody")).toMatchObject({ kind: "none" });
    expect(resolveIn(SESS, "al")).toMatchObject({ kind: "none" });
    expect(resolveIn(SESS, "a;b")).toMatchObject({ kind: "bad" });
    expect(resolveIn(SESS, "")).toMatchObject({ kind: "bad" });
  });

  it("disambiguation is short and caps long lists", () => {
    const many = Array.from({ length: 7 }, (_, i) =>
      session({ id: `x${i}`, template: `rig/agent${i}` }),
    );
    const s = disambiguation(many);
    expect(s).toContain("and 3 more");
    expect(s.length).toBeLessThan(SPOKEN_MAX);
  });

  it("a session is never announced by its id", () => {
    expect(spokenName(session({ id: "s", alias: "rig-a/alpha" }))).toBe("rig a alpha");
    expect(spokenName(session({ id: "s", template: "", alias: "" }))).toBe("an unnamed agent");
    expect(spokenName(session({ id: "s", template: "city-wisp-k2j4" }))).toBe("an unnamed agent");
  });

  it("an unsafe name is refused before any supervisor call", async () => {
    const f = fakeGc({ "/sessions": { items: SESS, total: SESS.length } });
    expect(await resolveSession(f.gc, "a;b")).toMatchObject({ kind: "bad" });
    expect(await resolveSession(f.gc, undefined)).toEqual({ kind: "nodefault" });
    expect(f.calls).toHaveLength(0);
    expect(await resolveSession(f.gc, undefined, "coordinator")).toMatchObject({ kind: "one" });
  });
});

describe("lists are read across pages and never silently truncated", () => {
  it("listPages follows next_cursor, passes total and partial through, and says it stopped early", async () => {
    const seen: string[] = [];
    const f = fakeGc({
      "/sessions": (u: URL) => {
        const c = u.searchParams.get("cursor");
        seen.push(c ?? "");
        if (c === "p2") return { total: 450, items: [session({ id: "c" })] };
        if (c === "p1") {
          return {
            total: 450,
            next_cursor: "p2",
            partial: true,
            partial_errors: ["rig x"],
            items: [session({ id: "b" })],
          };
        }
        return { total: 450, next_cursor: "p1", items: [session({ id: "a" })] };
      },
    });
    const all = await listPages(f.gc, "/sessions");
    expect(all.items.map((i) => i.id)).toEqual(["a", "b", "c"]);
    expect(all).toMatchObject({
      total: 450,
      partial: true,
      partial_errors: ["rig x"],
      truncated: true,
    });
    expect(seen).toEqual(["", "p1", "p2"]);
    expect(f.calls[0].url.searchParams.get("limit")).toBe("200");
    const cut = await listPages(f.gc, "/sessions", {}, { maxPages: 1 });
    expect(cut).toMatchObject({ truncated: true, next_cursor: "p1", total_known: true });
  });

  it("name resolution sees sessions beyond the first page", async () => {
    const f = fakeGc({
      "/sessions": (u: URL) =>
        u.searchParams.get("cursor") === "p1"
          ? { total: 3, items: [session({ id: "city-wisp-zz", template: "late/arrival" })] }
          : {
              total: 3,
              next_cursor: "p1",
              items: [
                session({ id: "city-wisp-a", alias: "alpha" }),
                session({ id: "city-wisp-b", alias: "beta" }),
              ],
            },
    });
    expect(await resolveSession(f.gc, "late arrival")).toMatchObject({
      kind: "one",
      hit: { id: "city-wisp-zz" },
    });
  });
});

describe("session name resolution needs a complete list", () => {
  for (const mode of ["partial", "total-mismatch", "page-cap"]) {
    it(`refuses session reads on ${mode}, even with one visible exact match`, async () => {
      const f = fakeDeps({
        "/sessions": (u: URL) => {
          const page = Number(u.searchParams.get("cursor") ?? 0);
          const item =
            page === 0
              ? session({ id: "s1", alias: "alpha" })
              : page === 5
                ? session({ id: "s6", alias: "alpha" })
                : session({ id: `s${page + 1}`, alias: `other${page}` });
          return {
            items: [item],
            total: mode === "page-cap" ? 6 : mode === "total-mismatch" ? 2 : 1,
            partial: mode === "partial",
            next_cursor: mode === "page-cap" && page < 5 ? String(page + 1) : undefined,
          };
        },
      });
      for (const name of ["peek_session", "session_state", "latest_reply", "read_session"]) {
        const r = await call(f.deps, name, { session: "alpha" });
        expect(r.structured, name).toMatchObject({ found: false, reason: "incomplete_sessions" });
      }
      expect(f.calls).toHaveLength(mode === "page-cap" ? 20 : 4);
      expect(f.calls.every((c) => c.path === "/sessions")).toBe(true);
    });
  }

  it("still resolves an exact name after reading a complete paginated list", async () => {
    const f = fakeGc({
      "/sessions": (u: URL) =>
        u.searchParams.has("cursor")
          ? { items: [session({ id: "s2", alias: "beta" })], total: 2 }
          : { items: [session({ id: "s1", alias: "alpha" })], total: 2, next_cursor: "next" },
    });
    expect(await resolveSession(f.gc, "alpha")).toMatchObject({ kind: "one", hit: { id: "s1" } });
  });
});

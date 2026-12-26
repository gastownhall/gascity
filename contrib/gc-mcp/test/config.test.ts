import { describe, expect, it } from "vitest";
import { createDeps, list, loadCoreConfig } from "../src/config.js";

describe("loadCoreConfig", () => {
  it("has loopback defaults and no city, session or lists", () => {
    expect(loadCoreConfig({})).toEqual({
      apiUrl: "http://127.0.0.1:8372",
      city: undefined,
      mailAgent: "human",
      defaultSession: undefined,
      readDeny: undefined,
      peekAllow: undefined,
    });
  });

  it("reads every setting", () => {
    const c = loadCoreConfig({
      GC_MCP_API_URL: "http://localhost:9000",
      GC_MCP_CITY: " demo ",
      GC_MCP_MAIL_AGENT: "ops/inbox",
      GC_MCP_DEFAULT_SESSION: "rig-a/alpha",
      GC_MCP_READ_DENY_SESSIONS: "private-*, secret",
      GC_MCP_PEEK_ALLOW: "alpha,beta",
    });
    expect(c).toMatchObject({
      apiUrl: "http://localhost:9000",
      city: "demo",
      mailAgent: "ops/inbox",
      defaultSession: "rig-a/alpha",
      readDeny: ["private-*", "secret"],
      peekAllow: ["alpha", "beta"],
    });
  });

  it("refuses a supervisor that is not loopback", () => {
    for (const url of ["http://10.0.0.5:8372", "http://example.com", "http://127.0.0.1.evil.com"]) {
      expect(() => loadCoreConfig({ GC_MCP_API_URL: url }), url).toThrow(/loopback/);
    }
  });

  it("refuses patterns that are not plain session names", () => {
    expect(() => loadCoreConfig({ GC_MCP_READ_DENY_SESSIONS: "a,(b)" })).toThrow(
      /GC_MCP_READ_DENY_SESSIONS/,
    );
    expect(() => loadCoreConfig({ GC_MCP_PEEK_ALLOW: "x y" })).toThrow(/GC_MCP_PEEK_ALLOW/);
  });

  it("refuses a bad default session or mailbox", () => {
    expect(() => loadCoreConfig({ GC_MCP_DEFAULT_SESSION: "a;rm -rf" })).toThrow(
      /GC_MCP_DEFAULT_SESSION/,
    );
    expect(() => loadCoreConfig({ GC_MCP_MAIL_AGENT: "../etc" })).toThrow(/GC_MCP_MAIL_AGENT/);
  });

  it("treats empty lists as unset", () => {
    expect(list(" , ,")).toBeUndefined();
    expect(list("a, b")).toEqual(["a", "b"]);
  });
});

describe("createDeps", () => {
  const recorder = (names: string[]) => {
    const urls: string[] = [];
    const fetchImpl = (async (url: string) => {
      urls.push(url);
      return Response.json({ items: names.map((name) => ({ name })), total: names.length });
    }) as typeof fetch;
    return { urls, fetchImpl };
  };

  it("with GC_MCP_CITY set, makes no supervisor call at startup", async () => {
    const r = recorder([]);
    const d = await createDeps(loadCoreConfig({ GC_MCP_CITY: "demo" }), r.fetchImpl);
    expect(d.gc.city).toBe("demo");
    expect(r.urls).toEqual([]);
  });

  it("without GC_MCP_CITY, asks the supervisor once for its city list", async () => {
    const r = recorder(["only"]);
    const d = await createDeps(
      loadCoreConfig({ GC_MCP_API_URL: "http://127.0.0.1:8999", GC_MCP_PEEK_ALLOW: "alpha" }),
      r.fetchImpl,
    );
    expect(d.gc.city).toBe("only");
    expect(d).toMatchObject({ mailAgent: "human", peekAllow: ["alpha"] });
    expect(r.urls).toEqual(["http://127.0.0.1:8999/v0/cities"]);
  });
});

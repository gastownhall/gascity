import { describe, expect, it } from "vitest";
import { resolveCity } from "../src/city.js";

const cities = (names: string[]) =>
  (async () =>
    Response.json({ items: names.map((name) => ({ name })), total: names.length })) as typeof fetch;
const base = "http://127.0.0.1:1";

describe("resolveCity", () => {
  it("uses GC_MCP_CITY without contacting the supervisor", async () => {
    let called = false;
    const fetchImpl = (async () => {
      called = true;
      return Response.json({});
    }) as typeof fetch;
    expect(await resolveCity({ baseUrl: base, fetchImpl }, "  mine ")).toBe("mine");
    expect(called).toBe(false);
  });

  it("uses the supervisor's only city", async () => {
    expect(await resolveCity({ baseUrl: base, fetchImpl: cities(["only"]) })).toBe("only");
  });

  it("refuses to guess between several cities and names them", async () => {
    await expect(resolveCity({ baseUrl: base, fetchImpl: cities(["a", "b"]) }, "")).rejects.toThrow(
      /runs 2 cities \(a, b\); set GC_MCP_CITY/,
    );
  });

  it("says when there are no cities or the list cannot be read", async () => {
    await expect(resolveCity({ baseUrl: base, fetchImpl: cities([]) })).rejects.toThrow(
      /no cities/,
    );
    const down = (async () => {
      throw new Error("down");
    }) as typeof fetch;
    await expect(resolveCity({ baseUrl: base, fetchImpl: down })).rejects.toThrow(
      /could not be read/,
    );
  });

  it("validates loopback before any request, even with GC_MCP_CITY set", async () => {
    let called = false;
    const fetchImpl = (async () => {
      called = true;
      return Response.json({ items: [{ name: "x" }] });
    }) as typeof fetch;
    await expect(resolveCity({ baseUrl: "http://10.0.0.5", fetchImpl })).rejects.toThrow(
      /loopback/,
    );
    await expect(resolveCity({ baseUrl: "http://10.0.0.5", fetchImpl }, "mine")).rejects.toThrow(
      /loopback/,
    );
    expect(called).toBe(false);
  });
});

import fs from "node:fs";
import { describe, expect, it } from "vitest";
import { validQueryValue } from "../src/api-read.js";
import { READ_CATALOG } from "../src/read-catalog.js";
import type { CallerCtx, ToolResult } from "../src/tools.js";
import { call, fakeDeps, field } from "./fixtures.js";

const spec = JSON.parse(
  fs.readFileSync(new URL("../../../internal/api/openapi.json", import.meta.url), "utf8"),
) as { paths: Record<string, { get?: { operationId: string } }> };
const review = JSON.parse(
  fs.readFileSync(new URL("../read-catalog.review.json", import.meta.url), "utf8"),
) as { allow: string[]; exclude: Record<string, string> };

interface Operation {
  operation: string;
  path: string;
}

function world() {
  const f = fakeDeps({
    "/": {
      items: [{ id: "b1", title: "hello", secret: "sensitive", description: '漢"\\'.repeat(3000) }],
      total: 42,
      next_cursor: "upstream-next",
      partial: true,
    },
  });
  const as = (principal: string): CallerCtx => ({ principal, client: "same display name" });
  const read = (args: Record<string, unknown>, principal = "alice") =>
    call(f.deps, "gc_api_read", args, as(principal));
  const list = (args: Record<string, unknown>) =>
    call(f.deps, "gc_api_list_operations", args, as("alice"));
  return { ...f, read, list };
}

const json = (r: ToolResult) => JSON.parse(field<string>(r, "page")) as Record<string, unknown>;
const bytes = (r: ToolResult) => Buffer.byteLength(JSON.stringify(r.structured), "utf8");

describe("the read catalog", () => {
  it("holds exactly the reviewed `allow` operations, each a real city GET", () => {
    expect(READ_CATALOG.map((o) => o.operation).sort()).toEqual([...review.allow].sort());
    for (const op of READ_CATALOG) {
      expect(spec.paths[`/v0/city/{cityName}${op.path}`]?.get?.operationId).toBe(op.operation);
      expect(review.exclude).not.toHaveProperty(op.operation);
    }
  });

  it("gc_api_list_operations pages within 4 KB and never offers excluded or streaming routes", async () => {
    const w = world();
    const ops: Operation[] = [];
    let offset: number | undefined = 0;
    while (offset !== undefined) {
      const r = await w.list({ limit: 100, offset });
      expect(bytes(r)).toBeLessThanOrEqual(4096);
      ops.push(...field<Operation[]>(r, "operations"));
      offset = field<number | undefined>(r, "next_offset");
    }
    expect(ops.length).toBe(review.allow.length);
    for (const op of ops) expect(op.path).not.toMatch(/config|patches|provider|extmsg|stream/);
    const found = await w.list({ search: "transcript" });
    expect(field<Operation[]>(found, "operations").map((o) => o.path)).toContain(
      "/session/{id}/transcript",
    );
    expect(w.calls).toHaveLength(0);
  });
});

describe("gc_api_read", () => {
  it("sends repeated query parameters and keeps their values", async () => {
    const w = world();
    await w.read({
      operation: "get-v0-city-by-city-name-work-active-step",
      query: { assignee: ["backend/worker", "alpha"] },
    });
    expect(w.calls.at(-1)!.url.searchParams.getAll("assignee")).toEqual([
      "backend/worker",
      "alpha",
    ]);
  });

  it("validates operation, path components and query parameters before sending anything", async () => {
    const w = world();
    for (const a of [
      { operation: "submit-session" },
      { operation: "get-v0-city-by-city-name-config" },
      { operation: "get-v0-city-by-city-name-bead-by-id", path: { id: "../config" } },
      { operation: "get-v0-city-by-city-name-bead-by-id", path: { id: "a%2Fb" } },
      { operation: "get-v0-city-by-city-name-bead-by-id", path: { id: "x", extra: "y" } },
      { operation: "get-v0-city-by-city-name-bead-by-id" },
      { operation: "get-v0-city-by-city-name-beads", query: { nonsense: "yes" } },
      { operation: "get-v0-city-by-city-name-beads", query: { limit: "ten" } },
      { operation: "get-v0-city-by-city-name-work-active-step" },
    ]) {
      const r = await w.read(a);
      expect(r.structured.error, JSON.stringify(a)).toBe(true);
    }
    expect(w.calls).toHaveLength(0);
  });

  it("fills a validated path parameter", async () => {
    const w = world();
    await w.read({ operation: "get-v0-city-by-city-name-bead-by-id", path: { id: "bd-1" } });
    expect(w.calls.at(-1)!.path).toBe("/bead/bd-1");
  });

  it("passes query, redacts, and returns bounded pages that reconstruct the JSON", async () => {
    const w = world();
    let r = await w.read({
      operation: "get-v0-city-by-city-name-beads",
      query: { rig: "backend", limit: 2 },
    });
    expect(w.calls.at(-1)!.url.searchParams.get("rig")).toBe("backend");
    expect(r.text).toMatch(/untrusted/);
    let joined = field<string>(r, "page");
    let cursor = field<string | undefined>(r, "next_cursor");
    expect(cursor).toBeTypeOf("string");
    for (let n = 0; cursor; n++) {
      expect(n).toBeLessThan(50);
      expect(bytes(r)).toBeLessThanOrEqual(4096);
      r = await w.read({ cursor });
      joined += field<string>(r, "page");
      cursor = field<string | undefined>(r, "next_cursor");
    }
    const data = JSON.parse(joined) as { items: { secret: string }[]; next_cursor: string };
    expect(data).toMatchObject({ total: 42, partial: true });
    expect(data.items[0].secret).toBe("[redacted]");
    expect(joined).not.toContain("sensitive");
  });

  it("swaps the upstream cursor for an operation-bound handle and maps it back", async () => {
    const w = world();
    const r = await w.read({
      operation: "get-v0-city-by-city-name-beads",
      fields: ["total", "partial", "next_cursor"],
    });
    const data = json(r);
    expect(data).toMatchObject({ total: 42, partial: true });
    expect(data.next_cursor).toMatch(/^[0-9a-f-]{36}$/);
    await w.read({
      operation: "get-v0-city-by-city-name-beads",
      query: { cursor: data.next_cursor },
    });
    expect(w.calls.at(-1)!.url.searchParams.get("cursor")).toBe("upstream-next");

    const n = w.calls.length;
    const wrongOp = await w.read({
      operation: "get-v0-city-by-city-name-sessions",
      query: { cursor: data.next_cursor },
    });
    expect(wrongOp.structured).toMatchObject({ error: true });
    expect(w.calls).toHaveLength(n);
  });

  it("projects only requested top-level fields", async () => {
    const w = world();
    const r = await w.read({
      operation: "get-v0-city-by-city-name-beads",
      fields: ["total", "nope"],
    });
    expect(json(r)).toEqual({ total: 42 });
  });

  it("binds result and upstream cursors to the principal, not the display name", async () => {
    const w = world();
    const first = await w.read({ operation: "get-v0-city-by-city-name-beads" }, "oauth-a");
    const pageCursor = field<string>(first, "next_cursor");
    expect((await w.read({ cursor: pageCursor }, "oauth-b")).structured.error).toBe(true);
    expect((await w.read({ cursor: pageCursor }, "oauth-a")).structured.error).not.toBe(true);

    const small = await w.read(
      { operation: "get-v0-city-by-city-name-beads", fields: ["next_cursor"] },
      "oauth-a",
    );
    const handle = json(small).next_cursor;
    const n = w.calls.length;
    const stolen = await w.read(
      { operation: "get-v0-city-by-city-name-beads", query: { cursor: handle } },
      "oauth-b",
    );
    expect(stolen.structured).toMatchObject({
      error: true,
      reason: "unknown or expired API cursor",
    });
    expect(w.calls).toHaveLength(n);
  });
});

describe("validQueryValue", () => {
  it("checks type, enum, bounds and array size", () => {
    expect(validQueryValue(3, { type: "integer", minimum: 1, maximum: 5 })).toBe(true);
    expect(validQueryValue(9, { type: "integer", maximum: 5 })).toBe(false);
    expect(validQueryValue(1.5, { type: "integer" })).toBe(false);
    expect(validQueryValue("a", { type: "string", enum: ["a", "b"] })).toBe(true);
    expect(validQueryValue("c", { type: "string", enum: ["a", "b"] })).toBe(false);
    expect(validQueryValue(true, { type: "boolean" })).toBe(true);
    expect(validQueryValue("x".repeat(2049), { type: "string" })).toBe(false);
    const arr = { type: ["array", "null"], items: { type: "string" } };
    expect(validQueryValue(["a", "b"], arr)).toBe(true);
    expect(validQueryValue(Array(21).fill("a"), arr)).toBe(false);
    expect(validQueryValue(["a"], { type: "string" })).toBe(false);
  });
});

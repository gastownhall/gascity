import fs from "node:fs";
import { describe, expect, it } from "vitest";
import { GcClient, GcError, listCities } from "../src/gc-client.js";
import { gcErrorResult } from "../src/text.js";

const spec = JSON.parse(
  fs.readFileSync(new URL("../../../internal/api/openapi.json", import.meta.url), "utf8"),
) as { paths: Record<string, { get?: unknown }> };

const client = (fetchImpl: typeof fetch, extra: { maxBytes?: number; timeoutMs?: number } = {}) =>
  new GcClient({ baseUrl: "http://127.0.0.1:1", city: "c", fetchImpl, ...extra });

const failWith = async (p: Promise<unknown>): Promise<GcError> => {
  const e = await p.catch((x: unknown) => x);
  expect(e).toBeInstanceOf(GcError);
  return e as GcError;
};

// Every route template a built-in tool reads, kept in step with src/*-tools.ts.
const ROUTES = [
  "/status",
  "/usage",
  "/sessions",
  "/session/{id}",
  "/session/{id}/transcript",
  "/session/{id}/pending",
  "/pending",
  "/mail",
  "/mail/count",
  "/work/ready",
  "/beads/ready",
  "/beads",
  "/bead/{id}",
  "/events",
];

describe("GcClient hardening", () => {
  it("every route the tools read is a GET operation in internal/api/openapi.json", () => {
    for (const route of ROUTES) {
      const full = `/v0/city/{cityName}${route}`;
      expect(spec.paths[full]?.get, full).toBeDefined();
    }
    for (const file of fs.readdirSync(new URL("../src/", import.meta.url))) {
      if (!file.endsWith(".ts") || file === "api-types.ts" || file === "read-catalog.ts") continue;
      const source = fs.readFileSync(new URL(`../src/${file}`, import.meta.url), "utf8");
      // Supervisor calls only (gc.get / d.gc.get), not the remote server's own routes.
      for (const m of source.matchAll(/\bgc\.get\("(\/[^"]+)"/g)) {
        expect(ROUTES, file).toContain(m[1]);
      }
    }
  });

  it("exposes no mutation method", () => {
    const methods = Object.getOwnPropertyNames(GcClient.prototype).filter(
      (n) => n !== "constructor",
    );
    expect(methods.length).toBeGreaterThan(0);
    for (const m of methods) expect(m).not.toMatch(/post|put|patch|delete|send|write|create/i);
  });

  it("refuses non-loopback hosts, look-alikes, credentials and other schemes", () => {
    for (const u of [
      "http://x",
      "http://127.0.0.1.evil.com",
      "http://evil.com",
      "http://127.0.0.1@evil.com",
      "http://user:pw@127.0.0.1:8372",
      "http://10.0.0.5:8372",
      "file:///etc/passwd",
      "not a url",
    ]) {
      expect(() => new GcClient({ baseUrl: u, city: "c" }), u).toThrow();
    }
  });

  it("accepts real loopback", () => {
    for (const u of ["http://127.0.0.1:8372", "http://localhost:8372", "http://[::1]:8372"]) {
      expect(() => new GcClient({ baseUrl: u, city: "c" })).not.toThrow();
    }
  });

  it("sends GET with redirect: error, fills path parameters and encodes the city", async () => {
    const seen: { url: string; init?: RequestInit }[] = [];
    const gc = new GcClient({
      baseUrl: "http://127.0.0.1:1/",
      city: "my city",
      fetchImpl: (async (url: string, init?: RequestInit) => {
        seen.push({ url, init });
        return Response.json({});
      }) as typeof fetch,
    });
    await gc.get("/bead/{id}", { params: { id: "a/b" } });
    expect(seen[0].url).toBe("http://127.0.0.1:1/v0/city/my%20city/bead/a%2Fb");
    expect(seen[0].init).toMatchObject({ method: "GET", redirect: "error" });
  });

  it("caps a declared oversized response", async () => {
    const big = "x".repeat(3_000_000);
    const e = await failWith(
      client((async () => new Response(big)) as typeof fetch).get("/status"),
    );
    expect(e.kind).toBe("too_large");
  });

  it("enforces the byte limit on undeclared multi-byte bodies, not characters", async () => {
    const payload = JSON.stringify({ text: "漢".repeat(20) });
    expect(payload.length).toBeLessThan(60);
    expect(Buffer.byteLength(payload)).toBeGreaterThan(60);
    const body = new ReadableStream<Uint8Array>({
      start(c) {
        c.enqueue(new TextEncoder().encode(payload));
        c.close();
      },
    });
    const gc = client((async () => new Response(body)) as typeof fetch, { maxBytes: 60 });
    expect((await failWith(gc.get("/status"))).kind).toBe("too_large");
  });

  it("cancels an oversized chunked response before consuming the rest", async () => {
    let cancelled = false;
    let pulls = 0;
    const body = new ReadableStream<Uint8Array>({
      pull(c) {
        pulls++;
        c.enqueue(new TextEncoder().encode("x".repeat(80)));
        if (pulls === 10) c.close();
      },
      cancel() {
        cancelled = true;
      },
    });
    const gc = client((async () => new Response(body)) as typeof fetch, { maxBytes: 100 });
    expect((await failWith(gc.get("/status"))).kind).toBe("too_large");
    expect(cancelled).toBe(true);
    expect(pulls).toBeLessThan(10);
  });

  it("cancels a stalled body on the deadline even after fetch returned", async () => {
    let cancelled = false;
    const body = new ReadableStream<Uint8Array>({
      cancel() {
        cancelled = true;
      },
    });
    const gc = client((async () => new Response(body)) as typeof fetch, { timeoutMs: 20 });
    expect((await failWith(gc.get("/status"))).kind).toBe("timeout");
    expect(cancelled).toBe(true);
  });

  it("maps a thrown network error to GcError status 0", async () => {
    const gc = client((async () => {
      throw new Error("boom");
    }) as typeof fetch);
    expect(await failWith(gc.get("/status"))).toMatchObject({ status: 0, kind: "unavailable" });
  });

  it("tells not found, too large, down, refused and timed out apart", async () => {
    const cases: [Response | Error, string, RegExp][] = [
      [Response.json({ detail: "no such session" }, { status: 404 }), "not_found", /was not found/],
      [Response.json({ detail: "x" }, { status: 413 }), "too_large", /too large to read/],
      [
        Response.json({ detail: "boom" }, { status: 503 }),
        "unavailable",
        /not responding right now \(503\)/,
      ],
      [
        Response.json({ detail: "bad id" }, { status: 400 }),
        "refused",
        /refused that \(400: bad id\)/,
      ],
      [Object.assign(new Error("t"), { name: "AbortError" }), "timeout", /took too long/],
      [new Error("ECONNREFUSED"), "unavailable", /not responding/],
    ];
    for (const [res, kind, say] of cases) {
      const gc = client((async () => {
        if (res instanceof Error) throw res;
        return res.clone();
      }) as typeof fetch);
      const e = await failWith(gc.get("/status"));
      expect(e.kind, kind).toBe(kind);
      const r = gcErrorResult(e);
      expect(r.text).toMatch(say);
      expect(r.structured).toMatchObject({ error: true, kind });
    }
  });
});

describe("listCities", () => {
  it("reads GET /v0/cities through the same bounded transport", async () => {
    const seen: string[] = [];
    const fetchImpl = (async (url: string, init?: RequestInit) => {
      seen.push(`${init?.method} ${url} ${init?.redirect}`);
      return Response.json({ items: [{ name: "one" }], total: 1 });
    }) as typeof fetch;
    const r = await listCities({ baseUrl: "http://127.0.0.1:9/", fetchImpl });
    expect(r.items?.map((c) => c.name)).toEqual(["one"]);
    expect(seen).toEqual(["GET http://127.0.0.1:9/v0/cities error"]);
  });

  it("refuses a non-loopback supervisor before sending anything", async () => {
    let called = false;
    const fetchImpl = (async () => {
      called = true;
      return Response.json({});
    }) as typeof fetch;
    await expect(listCities({ baseUrl: "http://10.0.0.5:8372", fetchImpl })).rejects.toThrow(
      /loopback/,
    );
    expect(called).toBe(false);
  });
});

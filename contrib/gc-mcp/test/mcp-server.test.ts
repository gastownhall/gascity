import { spawnSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import type { AddressInfo } from "node:net";
import { Client, InMemoryTransport } from "@modelcontextprotocol/client";
import { StdioClientTransport } from "@modelcontextprotocol/client/stdio";
import { serveStdio } from "@modelcontextprotocol/server/stdio";
import { describe, expect, it } from "vitest";
import { createMcpServer, toContent, type CallInfo } from "../src/server.js";
import * as F from "./fixtures.js";
import { fakeDeps } from "./fixtures.js";

// Built by `npm test`'s pretest step, and by //contrib/gc-mcp:build under Bazel.
const MAIN = new URL("../dist/main.js", import.meta.url).pathname;

async function connect(routes: Record<string, F.Route>, onCall?: (c: CallInfo) => void) {
  const f = fakeDeps(routes);
  const server = createMcpServer(f.deps, undefined, onCall);
  const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
  const client = new Client({ name: "test", version: "0" });
  await Promise.all([server.connect(serverSide), client.connect(clientSide)]);
  return { client, server, calls: f.calls };
}

describe("MCP server", () => {
  it("lists every tool as read-only with instructions, and calls one end to end", async () => {
    const seen: CallInfo[] = [];
    const { client, calls } = await connect({ "/status": F.status, "/usage": F.usage }, (c) =>
      seen.push(c),
    );
    expect(client.getInstructions()).toMatch(/read-only/);
    const { tools } = await client.listTools();
    expect(tools).toHaveLength(14);
    for (const t of tools) {
      expect(t.annotations, t.name).toMatchObject({
        readOnlyHint: true,
        destructiveHint: false,
        openWorldHint: false,
      });
    }
    const r = await client.callTool({ name: "city_status", arguments: {} });
    expect(r.content).toEqual([
      { type: "text", text: expect.stringMatching(/23 of 40 agents/) },
      { type: "text", text: JSON.stringify(r.structuredContent) },
    ]);
    expect(r.structuredContent).toMatchObject({ name: "demo-city" });
    expect(seen).toMatchObject([{ tool: "city_status", ok: true }]);
    expect(calls.every((c) => c.method === "GET")).toBe(true);
    await client.close();
  });

  it("a text-only client can read the structured content: it follows the spoken text as JSON", async () => {
    const { client } = await connect({ "/status": F.status, "/usage": F.usage });
    const r = await client.callTool({ name: "city_status", arguments: {} });
    const texts = (r.content as { type: string; text: string }[]).map((c) => c.text);
    expect(texts).toHaveLength(2);
    expect(JSON.parse(texts[1])).toEqual(r.structuredContent);
    await client.close();
  });

  it("toContent adds no second block when there is no structured content", () => {
    expect(toContent({ text: "hi", structured: {} })).toEqual([{ type: "text", text: "hi" }]);
  });

  it("validates arguments against the tool schema before the handler runs", async () => {
    const { client, calls } = await connect({});
    const r = await client.callTool({ name: "bead_show", arguments: { id: 7 } });
    expect(r.isError).toBe(true);
    expect(calls).toHaveLength(0);
    await client.close();
  });
});

describe("both MCP handshakes", () => {
  // 2025-11-25 clients open with `initialize`; 2026-07-28 clients use `server/discover`
  // with a per-request `_meta` envelope. Both must see the same tools and answers.
  async function connectAs(mode: "legacy" | { pin: string }) {
    const f = fakeDeps({ "/status": F.status, "/usage": F.usage });
    const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
    // The same entry main.ts uses, over an in-memory transport instead of the process's stdio.
    serveStdio(() => createMcpServer(f.deps), { transport: serverSide });
    const client = new Client(
      { name: "test", version: "0" },
      typeof mode === "string" ? {} : { versionNegotiation: { mode } },
    );
    await client.connect(clientSide);
    return client;
  }

  it("negotiates 2025-11-25 and 2026-07-28, with the same tools and answers", async () => {
    const legacy = await connectAs("legacy");
    const modern = await connectAs({ pin: "2026-07-28" });
    try {
      expect(legacy.getNegotiatedProtocolVersion()).toBe("2025-11-25");
      expect(modern.getNegotiatedProtocolVersion()).toBe("2026-07-28");
      expect((await modern.listTools()).tools).toEqual((await legacy.listTools()).tools);
      const [a, b] = await Promise.all(
        [legacy, modern].map((c) => c.callTool({ name: "city_status", arguments: {} })),
      );
      expect(b.content).toEqual(a.content);
      expect(b.structuredContent).toEqual(a.structuredContent);
    } finally {
      await legacy.close();
      await modern.close();
    }
  });
});

describe("stdio entry point (dist/main.js)", () => {
  it("is built", () => {
    expect(fs.existsSync(MAIN), "run npm run build first").toBe(true);
  });

  it("exits non-zero with a message when the supervisor is not loopback", () => {
    const r = spawnSync(process.execPath, [MAIN], {
      env: { ...process.env, GC_MCP_API_URL: "http://10.0.0.5:8372", GC_MCP_CITY: "demo" },
      encoding: "utf8",
      timeout: 10_000,
    });
    expect(r.status).toBe(2);
    expect(r.stderr).toMatch(/gc-mcp: .*loopback/);
    expect(r.stdout).toBe("");
  });

  it("exits non-zero when the city cannot be resolved", () => {
    const r = spawnSync(process.execPath, [MAIN], {
      env: { ...process.env, GC_MCP_API_URL: "http://127.0.0.1:9", GC_MCP_CITY: "" },
      encoding: "utf8",
      timeout: 10_000,
    });
    expect(r.status).toBe(2);
    expect(r.stderr).toMatch(/set GC_MCP_CITY/);
  });

  it("serves MCP over stdio against a loopback supervisor", async () => {
    const supervisor = http.createServer((req, res) => {
      const body = req.url?.endsWith("/status") ? F.status : { detail: "nope" };
      res.writeHead(req.url?.endsWith("/status") ? 200 : 404, {
        "content-type": "application/json",
      });
      res.end(JSON.stringify(body));
    });
    await new Promise<void>((resolve) => supervisor.listen(0, "127.0.0.1", resolve));
    const port = (supervisor.address() as AddressInfo).port;
    const transport = new StdioClientTransport({
      command: process.execPath,
      args: [MAIN],
      env: {
        ...(process.env as Record<string, string>),
        GC_MCP_API_URL: `http://127.0.0.1:${port}`,
        GC_MCP_CITY: "demo-city",
      },
      stderr: "pipe",
    });
    let stderr = "";
    transport.stderr?.on("data", (chunk: Buffer) => (stderr += chunk.toString()));
    const client = new Client({ name: "test", version: "0" });
    try {
      await client.connect(transport).catch((e: Error) => {
        throw new Error(`${e.message}; server stderr: ${stderr}`);
      });
      const r = await client.callTool({ name: "city_status", arguments: {} });
      expect(r.content).toEqual([
        { type: "text", text: expect.stringMatching(/^demo-city: 23 of 40 agents running/) },
        { type: "text", text: JSON.stringify(r.structuredContent) },
      ]);
    } finally {
      await client.close();
      supervisor.close();
    }
  });
});

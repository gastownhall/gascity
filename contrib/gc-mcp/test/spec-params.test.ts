import fs from "node:fs";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { InMemoryTransport } from "@modelcontextprotocol/sdk/inMemory.js";
import { describe, expect, it } from "vitest";
import { SPEC_PARAMS } from "../src/read-catalog.js";
import { deriveState } from "../src/session-tools.js";
import { specPageSize, specParam, specString } from "../src/spec-params.js";
import { createMcpServer } from "../src/server.js";
import { fakeDeps, session } from "./fixtures.js";

interface SpecParam {
  name: string;
  in: string;
  schema?: { description?: string; enum?: unknown[]; maximum?: number };
}
interface Spec {
  paths: Record<string, { get?: { parameters?: SpecParam[] } }>;
  components: { schemas: Record<string, { properties?: Record<string, { enum?: string[] }> }> };
}
const spec = JSON.parse(
  fs.readFileSync(new URL("../../../internal/api/openapi.json", import.meta.url), "utf8"),
) as Spec;
const CITY = "/v0/city/{cityName}";
const fromSpec = (route: string, name: string) =>
  spec.paths[`${CITY}${route}`].get?.parameters?.find((p) => p.in === "query" && p.name === name);

describe("tool inputs derived from the spec", () => {
  it("SPEC_PARAMS covers every city GET route in the spec, parameter for parameter", () => {
    const routes = Object.keys(spec.paths)
      .filter((p) => p.startsWith(`${CITY}/`) && spec.paths[p].get)
      .map((p) => p.slice(CITY.length))
      .sort();
    expect(Object.keys(SPEC_PARAMS).sort()).toEqual(routes);
    for (const route of routes) {
      const want = (spec.paths[`${CITY}${route}`].get?.parameters ?? [])
        .filter((p) => p.name !== "cityName" && (p.in === "query" || p.in === "path"))
        .map((p) => `${p.in}:${p.name}`);
      expect(
        SPEC_PARAMS[route].map((p) => `${p.in}:${p.name}`),
        route,
      ).toEqual(want);
    }
  });

  it("describes a pass-through input to MCP clients exactly as the spec describes it", async () => {
    const description = fromSpec("/sessions", "state")?.schema?.description;
    expect(description).toBeTruthy();
    expect(specString("/sessions", "state", 32).description).toBe(description);
    const server = createMcpServer(fakeDeps({}).deps);
    const client = new Client({ name: "test", version: "0" });
    const [clientSide, serverSide] = InMemoryTransport.createLinkedPair();
    await Promise.all([server.connect(serverSide), client.connect(clientSide)]);
    const { tools } = await client.listTools();
    const listSessions = tools.find((t) => t.name === "list_sessions");
    expect(listSessions?.inputSchema.properties?.state).toMatchObject({
      type: "string",
      description,
      maxLength: 32,
    });
    await client.close();
  });

  it("takes an enum from the spec rather than a copy", () => {
    const values = fromSpec("/work/ready", "sort")?.schema?.enum;
    expect(values?.length).toBeGreaterThan(0);
    const s = specString("/work/ready", "sort", 16);
    for (const v of values ?? []) expect(s.safeParse(v).success).toBe(true);
    expect(s.safeParse("sideways").success).toBe(false);
  });

  it("bounds a free string by the tool's own cap", () => {
    const s = specString("/sessions", "state", 32);
    expect(s.safeParse("active").success).toBe(true);
    expect(s.safeParse("x".repeat(33)).success).toBe(false);
    expect(s.safeParse("").success).toBe(false);
  });

  it("never asks for a page larger than the spec allows", () => {
    const max = fromSpec("/sessions", "limit")?.schema?.maximum;
    expect(max).toBeGreaterThan(0);
    expect(specPageSize("/sessions", 50)).toBe(50);
    expect(specPageSize("/sessions", (max ?? 0) + 1)).toBe(max);
    // /work/ready declares no maximum: the caller's size stands.
    expect(fromSpec("/work/ready", "limit")?.schema?.maximum).toBeUndefined();
    expect(specPageSize("/work/ready", 5000)).toBe(5000);
  });

  it("refuses a parameter the spec does not declare", () => {
    // @ts-expect-error not a query parameter of /sessions, so it does not compile either
    expect(() => specParam("/sessions", "no_such_param")).toThrow(/no query parameter/);
  });

  it("puts every program state the API can report into words", () => {
    const states = spec.components.schemas.SessionProgramStatus.properties?.state?.enum ?? [];
    expect(states.length).toBeGreaterThan(0);
    for (const state of states) {
      const said = deriveState(
        session({ id: "s", state: "active", running: true, program_status: { state } as never }),
        false,
      );
      expect(said, state).not.toBe("unknown");
    }
  });
});

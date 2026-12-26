// Builds the MCP server: every tool registered with its schema and annotations.
import { McpServer } from "@modelcontextprotocol/server";
import { z } from "zod";
import { INSTRUCTIONS } from "./instructions.js";
import { buildTools, type CallerCtx, type Deps } from "./tools.js";

/** What one tool call did, for an audit hook. Never includes the result text. */
export interface CallInfo {
  tool: string;
  args: unknown;
  ok: boolean;
  ms: number;
  chars: number;
}

/**
 * The spoken text first, then the structured content serialized as text. The
 * MCP spec says a tool that returns structured content SHOULD also return it as
 * text, for clients that read only `content`: without it, a text-only client
 * never sees the ids, offsets, cursors or lists the spoken text refers to.
 */
export function toContent(r: {
  text: string;
  structured: Record<string, unknown>;
}): { type: "text"; text: string }[] {
  const structured = Object.keys(r.structured ?? {}).length
    ? [{ type: "text" as const, text: JSON.stringify(r.structured) }]
    : [];
  return [{ type: "text", text: r.text }, ...structured];
}

/** A server exposing every tool to one caller. */
export function createMcpServer(
  deps: Deps,
  who?: CallerCtx,
  onCall?: (c: CallInfo) => void,
): McpServer {
  const server = new McpServer(
    { name: "gas-city", version: "0.1.0" },
    { instructions: INSTRUCTIONS },
  );
  for (const t of buildTools(deps, who)) {
    server.registerTool(
      t.name,
      {
        title: t.title,
        description: t.description,
        inputSchema: z.object(t.inputShape),
        annotations: t.annotations,
      },
      async (args: Record<string, unknown>) => {
        const t0 = Date.now();
        try {
          const r = await t.handler(args ?? {});
          onCall?.({ tool: t.name, args, ok: true, ms: Date.now() - t0, chars: r.text.length });
          return {
            content: toContent(r),
            structuredContent: r.structured,
          };
        } catch (e) {
          onCall?.({ tool: t.name, args, ok: false, ms: Date.now() - t0, chars: 0 });
          throw e;
        }
      },
    );
  }
  return server;
}

// The tool set. Every tool is read-only and reads only the configured city.
import type { z } from "zod";
import { buildApiReadTools } from "./api-read.js";
import { buildCityTools } from "./city-tools.js";
import type { GcClient } from "./gc-client.js";
import { buildSessionTools } from "./session-tools.js";
import { READ_ONLY, type ToolResult } from "./text.js";
import { buildTranscriptTools } from "./transcript-reader.js";

export type { ToolResult };

/** What every tool reads through, plus the operator's settings. */
export interface Deps {
  gc: GcClient;
  /** Mailbox identity read by mail_inbox (GC_MCP_MAIL_AGENT). */
  mailAgent: string;
  now: () => Date;
  /** What an omitted `session` argument means (GC_MCP_DEFAULT_SESSION). */
  defaultSession?: string;
  /** Session patterns that may not be read (GC_MCP_READ_DENY_SESSIONS). */
  readDeny?: string[];
  /** When set, only these session patterns may be read (GC_MCP_PEEK_ALLOW). */
  peekAllow?: string[];
}

/** Who is calling. Continuation state (cursors, snapshots) is bound to `principal`. */
export interface CallerCtx {
  principal: string;
  /** Display name of the client, for logs. */
  client?: string;
}

/** The single local principal of a stdio server. */
export const LOCAL_CALLER: CallerCtx = { principal: "local", client: "local" };

/** One MCP tool. */
export interface ToolDef<S extends z.ZodRawShape = z.ZodRawShape> {
  name: string;
  title: string;
  description: string;
  inputShape: S;
  annotations: typeof READ_ONLY;
  handler: (args: z.infer<z.ZodObject<S>>) => Promise<ToolResult>;
}

/** Declare a tool with its argument type inferred from its input shape. */
export function defineTool<S extends z.ZodRawShape>(t: Omit<ToolDef<S>, "annotations">): ToolDef {
  return { ...t, annotations: READ_ONLY } as unknown as ToolDef;
}

/** Every tool, bound to one caller. */
export function buildTools(d: Deps, who: CallerCtx = LOCAL_CALLER): ToolDef[] {
  return [
    ...buildCityTools(d),
    ...buildSessionTools(d),
    ...buildTranscriptTools(d, who),
    ...buildApiReadTools(d, who),
  ];
}

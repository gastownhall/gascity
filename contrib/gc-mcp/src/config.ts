// Environment settings shared by every entry point, validated in one place so
// the process refuses to start in a bad shape.
import { validatePatterns } from "./access.js";
import { resolveCity } from "./city.js";
import { assertLoopback, GcClient } from "./gc-client.js";
import type { Deps } from "./tools.js";

/** Settings for reading one city. */
export interface CoreConfig {
  apiUrl: string;
  city?: string;
  mailAgent: string;
  defaultSession?: string;
  readDeny?: string[];
  peekAllow?: string[];
}

const SESSION_NAME = /^[A-Za-z0-9][A-Za-z0-9._:/ -]{0,127}$/;
const MAIL_AGENT = /^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$/;

/** A comma-separated list, or undefined when unset or empty. */
export function list(v: string | undefined): string[] | undefined {
  const items = (v ?? "")
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
  return items.length ? items : undefined;
}

/** Read and validate the core settings. Throws with a message naming the variable. */
export function loadCoreConfig(env: Record<string, string | undefined>): CoreConfig {
  const apiUrl = (env.GC_MCP_API_URL ?? "http://127.0.0.1:8372").trim();
  assertLoopback(apiUrl);
  const defaultSession = (env.GC_MCP_DEFAULT_SESSION ?? "").trim() || undefined;
  if (defaultSession && !SESSION_NAME.test(defaultSession)) {
    throw new Error("GC_MCP_DEFAULT_SESSION must be a plain session name");
  }
  // "human" is gc's own default mailbox identity for the person running the city.
  const mailAgent = (env.GC_MCP_MAIL_AGENT ?? "human").trim();
  if (!MAIL_AGENT.test(mailAgent))
    throw new Error("GC_MCP_MAIL_AGENT must be a plain mailbox name");
  const deny = list(env.GC_MCP_READ_DENY_SESSIONS);
  const allow = list(env.GC_MCP_PEEK_ALLOW);
  return {
    apiUrl,
    city: (env.GC_MCP_CITY ?? "").trim() || undefined,
    mailAgent,
    defaultSession,
    readDeny: deny && validatePatterns(deny, "GC_MCP_READ_DENY_SESSIONS"),
    peekAllow: allow && validatePatterns(allow, "GC_MCP_PEEK_ALLOW"),
  };
}

/** Resolve the city and build the tool dependencies. */
export async function createDeps(c: CoreConfig, fetchImpl?: typeof fetch): Promise<Deps> {
  const city = await resolveCity({ baseUrl: c.apiUrl, fetchImpl }, c.city);
  return {
    gc: new GcClient({ baseUrl: c.apiUrl, city, fetchImpl }),
    mailAgent: c.mailAgent,
    now: () => new Date(),
    defaultSession: c.defaultSession,
    readDeny: c.readDeny,
    peekAllow: c.peekAllow,
  };
}

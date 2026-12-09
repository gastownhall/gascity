// Session read policy. No session is denied by default. An operator may deny
// sessions (GC_MCP_READ_DENY_SESSIONS) or allow only some (GC_MCP_PEEK_ALLOW).
// A refusal says why in one short sentence, with a machine reason.
import {
  disambiguation,
  identifiers,
  labelOf,
  resolveSession,
  spokenName,
  type ListOpts,
  type SessionRef,
} from "./sessions.js";
import { clean, clip, type ToolResult } from "./text.js";
import type { Deps } from "./tools.js";

/** Why a read was refused. */
export type ReadReason = "denied_session" | "not_in_allow_list";

/** Whether a session may be read, and if not, what to say. */
export type Verdict =
  | { ok: true }
  | { ok: false; reason: ReadReason; text: string; structured: Record<string, unknown> };

const PATTERN = /^[A-Za-z0-9._:/*-]{1,128}$/;

/** Glob with `*` only, anchored, case-insensitive. Patterns are validated, so nothing here is a regex. */
export function globMatch(pattern: string, value: string): boolean {
  const body = pattern
    .split("*")
    .map((p) => p.replace(/[.*+?^${}()|[\]\\:/-]/g, "\\$&"))
    .join(".*");
  return new RegExp(`^${body}$`, "i").test(value);
}

/** Validate operator-supplied session patterns at startup. */
export function validatePatterns(list: string[], what: string): string[] {
  for (const p of list) {
    if (!PATTERN.test(p)) {
      throw new Error(
        `${what}: ${JSON.stringify(p).slice(0, 60)} is not a plain session pattern (letters, digits and ._:/*- only)`,
      );
    }
  }
  return list;
}

/** True when any session read policy is configured. */
export const hasReadPolicy = (d: Deps): boolean => !!d.readDeny?.length || !!d.peekAllow?.length;

/** Whether this session may be read under the configured lists. */
export function readVerdict(d: Deps, hit: SessionRef): Verdict {
  const name = spokenName(hit);
  const refuse = (reason: ReadReason, text: string): Verdict => ({
    ok: false,
    reason,
    text,
    structured: { found: true, allowed: false, reason, name },
  });
  const ids = identifiers(hit);
  if (d.readDeny?.some((p) => ids.some((n) => globMatch(p, n)))) {
    return refuse(
      "denied_session",
      `${name} is on the protected list, so I will not read it. Ask the owner to change the list if you want that.`,
    );
  }
  if (d.peekAllow?.length && !d.peekAllow.some((p) => ids.some((n) => globMatch(p, n)))) {
    return refuse(
      "not_in_allow_list",
      `${name} is not on the list of agents I may read. Ask the owner to add it.`,
    );
  }
  return { ok: true };
}

/** A readable session, or what to say instead. */
export type Found = { hit: SessionRef } | { say: ToolResult };

/** Resolve a spoken name (or the default session) and check that it may be read. */
export async function readableSession(
  d: Deps,
  session: string | undefined,
  o: ListOpts = {},
): Promise<Found> {
  const res = await resolveSession(d.gc, session, d.defaultSession, o);
  const say = (text: string, structured: Record<string, unknown>): Found => ({
    say: { text, structured },
  });
  switch (res.kind) {
    case "incomplete":
      return say("The session list is incomplete, so I cannot safely choose an agent.", {
        found: false,
        reason: "incomplete_sessions",
      });
    case "nodefault":
      return say("Which session? No default session is set.", {
        found: false,
        reason: "no_session",
      });
    case "bad":
      return say("That is not a valid session name.", { found: false, reason: "bad_name" });
    case "none":
      return say(`No session matches "${clip(clean(res.query), 40)}".`, {
        found: false,
        reason: "no_match",
      });
    case "many":
      return say(disambiguation(res.hits), {
        found: false,
        ambiguous: true,
        candidates: res.hits.slice(0, 6).map(labelOf),
      });
  }
  const v = readVerdict(d, res.hit);
  return v.ok ? { hit: res.hit } : say(v.text, v.structured);
}

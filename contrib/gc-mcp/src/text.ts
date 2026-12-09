// Shared output helpers: clipping, untrusted-content cleaning, tool annotations
// and the guard that maps supervisor errors to one honest sentence.
import { GcError } from "./gc-client.js";
import { redactDeep, redactText } from "./redact.js";

/** Every tool is read-only and touches only the local supervisor. */
export const READ_ONLY = {
  readOnlyHint: true,
  destructiveHint: false,
  openWorldHint: false,
} as const;

/** What a tool returns: one short sentence and the structured detail. */
export interface ToolResult {
  text: string;
  structured: Record<string, unknown>;
}

/** Clip to n characters, marking the cut with an ellipsis. */
export const clip = (s: string, n: number): string =>
  s.length > n ? s.slice(0, n - 1).trimEnd() + "…" : s;

/**
 * Free text from transcripts, mail and beads is attacker-influenceable: redact
 * FIRST (a clipped secret can fall under a pattern threshold), drop links,
 * collapse whitespace.
 */
export const clean = (s: unknown): string =>
  redactText(String(s ?? ""))
    .replace(/https?:\/\/\S+/gi, "[link]")
    .replace(/\s+/g, " ")
    .trim();

/** clean, then clip. */
export const untrusted = (s: unknown, n: number): string => clip(clean(s), n);

/** "1 session", "2 sessions". */
export const plural = (n: number, word: string): string => `${n} ${word}${n === 1 ? "" : "s"}`;

/** Say a name aloud: "rig-a/alpha" is read "rig-a slash alpha". */
export const speakName = (s: string): string => s.replace(/\//g, " slash ");

/** One honest sentence per kind of failure, never "unavailable" for everything. */
export function gcErrorResult(e: GcError): ToolResult {
  const detail = redactText(e.message).slice(0, 120);
  const text = {
    not_found: "Gas City has no such thing: it was not found.",
    too_large: "That is too large to read in one go, so I did not read it.",
    timeout: "Gas City took too long to answer, so I stopped waiting.",
    unavailable: `Gas City is not responding right now${e.status ? ` (${e.status})` : ""}.`,
    refused: `Gas City refused that (${e.status}: ${detail}).`,
  }[e.kind];
  return { text, structured: { error: true, kind: e.kind, status: e.status } };
}

/** Every handler goes through guard(): redaction and speakable error mapping. */
export function guard<A>(fn: (a: A) => Promise<ToolResult>): (a: A) => Promise<ToolResult> {
  return async (args) => {
    try {
      const r = await fn(args);
      return { text: redactText(r.text), structured: redactDeep(r.structured) };
    } catch (e) {
      if (e instanceof GcError) return gcErrorResult(e);
      throw e;
    }
  };
}

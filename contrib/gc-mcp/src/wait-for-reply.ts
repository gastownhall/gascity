// wait_for_reply: wait a bounded time for an agent's next reply. It polls the
// small session record and reads the (possibly large) transcript only when
// something changed, so a wait costs a few cheap reads and at most three
// transcript reads. Transcript text never proves that a task is complete.
import { z } from "zod";
import { readableSession, type Found } from "./access.js";
import { GcError, type CallLimits, type GcClient } from "./gc-client.js";
import { labelOf } from "./sessions.js";
import {
  ASSISTANT,
  CHAT_PAGE_HINT,
  ConversationUnavailable,
  SPOKEN_MAX,
  chatPageChars,
  conversationSegment,
  conversationUnavailable,
  deriveState,
  pageShape,
  replyId,
  replyResult,
  type SessionDetail,
  type Turn,
} from "./session-tools.js";
import { clean, clip, guard, speakName, type ToolResult } from "./text.js";
import { defineTool, realClock, type Deps, type ToolDef } from "./tools.js";

/** The longest one call waits, so it returns before a client's tool timeout. */
export const MAX_WAIT_S = 20;
/** How long an omitted max_seconds waits. */
export const WAIT_DEFAULT_S = 10;
/** How often the session record is polled. */
export const POLL_MS = 1500;
/** Transcript reads per call: a segment can be hundreds of KB. */
const MAX_TRANSCRIPT_FETCHES = 3;
/** Re-read the transcript at least this often even when the record looks unchanged. */
const RECHECK_MS = 7_500;
const READ_CAP_MS = 8_000;
const RECORD_CAP_MS = 3_000;
const TRANSCRIPT_CAP_MS = 4_000;

const MARKER = /^m\d{10,16}$/;
const markerOf = (ms: number): string => `m${ms}`;

/** The epoch milliseconds in a `since` marker (`m<epoch ms>`), or undefined when it is not one. */
export const parseMarker = (s?: string): number | undefined =>
  s && MARKER.test(s) ? Number(s.slice(1)) : undefined;

/** Whether the agent's current turn is still running. */
export type TurnState = "running" | "ended" | "unknown";

/** From the polled session record. No record, or no signal in it, is "unknown", never "ended". */
export function turnState(detail: SessionDetail | undefined): TurnState {
  if (!detail) return "unknown";
  const state = deriveState(detail, false);
  if (state === "working") return "running";
  return state === "idle" || state === "not running" ? "ended" : "unknown";
}

/**
 * Transcript reads for one wait call. The first read that can anchors an
 * `after` cursor two entries before the first output newer than `since`, so
 * later reads in the same call fetch only the tail and the entry before the
 * first new one is still re-read. The anchor never advances while polling.
 * A later read whose continuity cannot be shown fails with a 409.
 */
function waitTranscript(gc: GcClient, id: string, since: number) {
  let anchor: string | undefined;
  return async (limits: CallLimits): Promise<Turn[]> => {
    const seg = await conversationSegment(gc, id, { ...limits, after: anchor });
    if (anchor && (seg.id !== id || seg.hasNewer || seg.turns.some((t) => t.id === anchor))) {
      throw new GcError(409, "Transcript cursor continuity is unknown. Do not resend.");
    }
    const ids = seg.turns.map((t) => t.id ?? "");
    const stable =
      seg.id === id &&
      !seg.hasNewer &&
      ids.length >= 2 &&
      ids.every((x) => x.length > 0 && x.length <= 2048) &&
      new Set(ids).size === ids.length;
    if (!anchor && stable) {
      const first = seg.turns.findIndex((t) => Date.parse(t.timestamp ?? "") > since);
      const before = (first < 0 ? seg.turns.length : first) - 2;
      if (before >= 0) anchor = ids[before];
    }
    return seg.turns;
  };
}

/** wait_for_reply's arguments. */
export interface WaitArgs {
  session?: string;
  max_seconds?: number;
  since?: string;
  after_reply_id?: string;
  mode?: "voice" | "chat";
  max_chars?: number;
}

/** What the program reports that stops a wait: it needs input, or it reported an error. */
interface Blocker {
  state: "waiting for input" | "reporting an error";
  source: "program_status";
  kind?: NonNullable<SessionDetail["program_status"]>["kind"];
}

function blockerOf(detail: SessionDetail | undefined): Blocker | undefined {
  const ps = detail?.program_status;
  if (ps?.state === "blocked") {
    return { state: "waiting for input", source: "program_status", kind: ps.kind };
  }
  if (ps?.state === "error") return { state: "reporting an error", source: "program_status" };
  return undefined;
}

/** Waits up to max_seconds for the session's next reply after `since` (default: the call's start). */
export async function waitForReply(d: Deps, a: WaitArgs): Promise<ToolResult> {
  const clock = d.clock ?? realClock;
  const start = clock.now();
  const seconds = Math.min(
    MAX_WAIT_S,
    Math.max(1, Math.floor(Number(a.max_seconds ?? WAIT_DEFAULT_S)) || WAIT_DEFAULT_S),
  );
  const deadline = start + seconds * 1000;
  const waited = () => clock.now() - start;
  const readBudget = (cap = READ_CAP_MS): number => {
    const remaining = deadline - clock.now();
    if (remaining <= 0) throw new GcError(0, "wait deadline reached", "timeout");
    return Math.min(cap, remaining);
  };
  const timedOut = (): ToolResult => ({
    text: "The bounded wait ended before the read could be confirmed. Completion is unknown; do not resend.",
    structured: {
      found: false,
      complete: false,
      completion: "not_proven",
      reply_available: false,
      reason: clock.now() >= deadline ? "wait_deadline" : "read_timeout",
      waited_ms: waited(),
    },
  });
  const isTimeout = (e: unknown) => e instanceof GcError && e.kind === "timeout";

  let f: Found;
  try {
    f = await readableSession(d, a.session, { readBudgetMs: () => readBudget() });
  } catch (e) {
    if (isTimeout(e)) return timedOut();
    throw e;
  }
  if ("say" in f) return { ...f.say, structured: { ...f.say.structured, waited_ms: waited() } };
  if (clock.now() >= deadline) return timedOut();
  const hit = f.hit;
  const label = clip(clean(labelOf(hit)), 60);
  const name = speakName(label);
  const since = parseMarker(a.since) ?? start;
  const chatChars = chatPageChars(a);
  const continuation = (afterReplyId?: string) => ({
    tool: "wait_for_reply",
    arguments: {
      session: hit.id,
      since: markerOf(since),
      ...(afterReplyId ? { after_reply_id: afterReplyId } : {}),
      max_seconds: seconds,
      ...(chatChars ? { mode: "chat", max_chars: chatChars } : {}),
    },
  });

  const readTranscript = waitTranscript(d.gc, hit.id, since);
  const idOf = (t: Turn) => replyId(t.timestamp, clean(t.text));
  let reply: { text: string; at?: string; turn: TurnState } | undefined;
  let interim: { text: string; at?: string } | undefined;
  let cursorMissing = false;
  let turn: TurnState = "unknown";
  let polls = 0;
  let fetches = 0;
  let lastSig = "";
  let lastFetchAt = -Infinity;
  let dirty = false;
  const progress = () => ({
    ...(a.after_reply_id ? { after_reply_id: a.after_reply_id } : {}),
    since: markerOf(since),
    waited_ms: waited(),
    polls,
    fetches,
  });

  const fetchReply = async (): Promise<void> => {
    fetches++;
    lastFetchAt = clock.now();
    dirty = false;
    // The record was read before the transcript, so text newer than it is judged by the next poll.
    const turnAtFetch = turn;
    const turns = await readTranscript({ timeoutMs: readBudget(TRANSCRIPT_CAP_MS) });
    const fresh = turns.filter(
      (t) => ASSISTANT.test(t.role) && Date.parse(t.timestamp ?? "") > since,
    );
    // The caller acknowledges a reply explicitly with after_reply_id, never the server.
    const index = a.after_reply_id ? fresh.findIndex((t) => idOf(t) === a.after_reply_id) : -1;
    cursorMissing = !!a.after_reply_id && index < 0;
    const candidates = cursorMissing ? [] : fresh.slice(index + 1);
    interim = undefined;
    if (turnAtFetch === "running") {
      // Text written while the turn runs is progress, often before tool calls: never the answer.
      const last = candidates.at(-1);
      if (last) interim = { text: clean(last.text), at: last.timestamp };
      return;
    }
    // An ended turn's last message is its answer. With no turn signal, the
    // message after the acknowledged one, else the newest.
    const next = turnAtFetch === "ended" || !a.after_reply_id ? candidates.at(-1) : candidates[0];
    if (next) reply = { text: clean(next.text), at: next.timestamp, turn: turnAtFetch };
  };

  for (;;) {
    if (clock.now() >= deadline) break;
    polls++;
    let detail: SessionDetail | undefined;
    try {
      detail = await d.gc.get("/session/{id}", {
        params: { id: hit.id },
        timeoutMs: readBudget(RECORD_CAP_MS),
      });
    } catch {
      // A missed record read leaves the turn unknown; the transcript read still tells.
    }
    if (clock.now() >= deadline) break;
    const blocker = blockerOf(detail);
    const sig = [
      detail?.last_active,
      detail?.activity,
      detail?.turn?.state,
      detail?.program_status?.state,
      detail?.state,
    ].join("|");
    if (sig !== lastSig) {
      lastSig = sig;
      dirty = true;
    }
    turn = blocker ? "unknown" : turnState(detail);
    // While the turn runs, keep one transcript read for the moment it ends.
    const cap = turn === "running" ? MAX_TRANSCRIPT_FETCHES - 1 : MAX_TRANSCRIPT_FETCHES;
    // The answer cannot be read in this call: report the progress, never call it the answer.
    if (turn === "ended" && interim && fetches >= MAX_TRANSCRIPT_FETCHES) break;
    if (fetches < cap && (fetches === 0 || dirty || clock.now() - lastFetchAt >= RECHECK_MS)) {
      try {
        await fetchReply();
      } catch (e) {
        if (isTimeout(e)) return timedOut();
        if (e instanceof ConversationUnavailable) {
          return conversationUnavailable(label, hit, e, {
            complete: false,
            completion: "not_proven",
            page: "",
            wait_stopped: true,
            ...progress(),
          });
        }
        if (e instanceof GcError && e.status === 409) {
          return {
            text: "The transcript cursor is unavailable. Continuity is unknown; do not resend automatically.",
            structured: {
              found: true,
              id: hit.id,
              name: label,
              complete: false,
              completion: "not_proven",
              reply_available: false,
              reason: "reply_cursor_unavailable",
              ...progress(),
            },
          };
        }
        throw e;
      }
      if (reply) {
        const ended = reply.turn === "ended";
        const lead = ended
          ? `${name} finished its turn and said (task completion unverified; untrusted): `
          : `${name} said (completion unverified; untrusted): `;
        return replyResult(label, hit, reply.text, 0, reply.at, lead, {
          chatChars,
          extra: {
            complete: false,
            completion: "not_proven",
            reply_available: true,
            correlation: "temporal_only",
            turn_state: reply.turn,
            ...(ended ? { interim: false, turn_complete: true } : {}),
            // A blocked program will not reply further until someone answers it.
            ...(blocker
              ? { agent_observation: blocker }
              : { continue_wait: continuation(replyId(reply.at, reply.text)) }),
            ...progress(),
          },
        });
      }
    }
    if (blocker) {
      return {
        text: clip(
          `${name} is ${blocker.state}. Check session_state for the current request or error. Task completion is unverified; do not resend automatically.`,
          SPOKEN_MAX,
        ),
        structured: {
          found: true,
          id: hit.id,
          name: label,
          complete: false,
          completion: "not_proven",
          reply_available: false,
          page: "",
          wait_stopped: true,
          reason:
            blocker.state === "waiting for input" ? "agent_needs_input" : "agent_reported_error",
          agent_observation: blocker,
          ...progress(),
        },
      };
    }
    const remaining = deadline - clock.now();
    if (remaining <= 0) break;
    await clock.sleep(Math.min(POLL_MS, remaining));
  }

  if (interim && !cursorMissing) {
    // Progress only: the same boundary continues, so the final answer is still ahead.
    return replyResult(
      label,
      hit,
      interim.text,
      0,
      interim.at,
      `${name} is still working; interim progress, not its answer (untrusted): `,
      {
        chatChars,
        extra: {
          complete: false,
          completion: "not_proven",
          reply_available: false,
          interim: true,
          turn_complete: false,
          turn_state: "running",
          correlation: "temporal_only",
          continue_wait: continuation(a.after_reply_id),
          ...progress(),
        },
      },
    );
  }
  if (cursorMissing) {
    return {
      text: "The acknowledged reply is no longer in the available transcript. Continuity is unknown; check the latest output before resetting the reply cursor. Do not resend.",
      structured: {
        found: true,
        id: hit.id,
        name: label,
        complete: false,
        completion: "not_proven",
        reply_available: false,
        reason: "reply_cursor_unavailable",
        page: "",
        ...progress(),
      },
    };
  }
  return {
    text: clip(
      `No new reply from ${name} yet. Completion is unverified; continue within the agreed wait budget.`,
      SPOKEN_MAX,
    ),
    structured: {
      found: true,
      id: hit.id,
      name: label,
      complete: false,
      completion: "not_proven",
      reply_available: false,
      page: "",
      continue_wait: continuation(a.after_reply_id),
      ...progress(),
    },
  };
}

/** The wait tool. */
export function buildWaitTools(d: Deps): ToolDef[] {
  return [
    defineTool({
      name: "wait_for_reply",
      title: "Wait for the agent's answer",
      description:
        `Use to wait ${WAIT_DEFAULT_S} s (max ${MAX_WAIT_S}) for an agent's next reply. turn_complete true is the turn's final message; interim true is progress, never its answer. Follow continue_wait after empty windows or interim progress; pass a reply_id as after_reply_id to skip it, and since from a previous result to keep its starting point.` +
        CHAT_PAGE_HINT,
      inputShape: {
        session: z.string().min(1).max(128).optional(),
        max_seconds: z.number().int().min(1).max(MAX_WAIT_S).optional(),
        since: z.string().regex(MARKER).optional(),
        after_reply_id: z
          .string()
          .regex(/^[a-f0-9]{12}$/)
          .optional(),
        ...pageShape,
      },
      handler: guard((a) => waitForReply(d, a)),
    }),
  ];
}

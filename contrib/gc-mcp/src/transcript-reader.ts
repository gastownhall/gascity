// read_session: faithful conversation passages. The text keeps its formatting;
// only secrets are redacted, over the whole message before it is sliced. A read
// is a snapshot held briefly for its caller, so continuation cursors page
// through exactly what was read, not whatever the transcript says later.
import crypto from "node:crypto";
import { z } from "zod";
import { readableSession } from "./access.js";
import { scopedCache, CURSOR_TTL_MS, type Owned, type TtlCache } from "./cursor-cache.js";
import { GcError, TRANSCRIPT_MAX_BYTES } from "./gc-client.js";
import { redactDeep, redactDocument, redactText, type RedactedDocument } from "./redact.js";
import { replyId, type Turn } from "./session-tools.js";
import { clean, clip, guard, type ToolResult } from "./text.js";
import { defineTool, type CallerCtx, type Deps, type ToolDef } from "./tools.js";

const MAX_SNAPSHOTS = 16;
const MAX_CACHE_BYTES = 16_000_000;
const MAX_TOKENS_PER_SNAPSHOT = 2048;
const READ_DEADLINE_MS = 8_000;
const SESSION_ID = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/;
const PLACEHOLDER_CURSOR = "00000000-0000-4000-8000-000000000000";

interface Entry {
  /** The transcript's own turn id, used to read older history. */
  native?: string;
  /** Our opaque reference for the entry. */
  ref: string;
  role: string;
  at?: string;
  text: RedactedDocument;
}

interface Position {
  index: number;
  offset: number;
}

interface Snapshot extends Owned {
  session: string;
  name: string;
  observed: string;
  budget: number;
  last: number;
  olderOmitted: number;
  newerOmitted: number;
  older: "available" | "none_reported" | "unknown";
  entries: Entry[];
  tokens: Map<string, Position>;
  positions: Map<string, string>;
}

const unavailable = (): ToolResult => ({
  text: "That transcript reference expired or is unavailable for this connection. Start a fresh read; no output was substituted.",
  structured: { found: false, reason: "cursor_unavailable", fresh_read_required: true },
});

const refused = (text: string, reason: string): ToolResult => ({
  text,
  structured: { found: false, reason },
});

function cursorFor(s: Snapshot, p: Position): string {
  const key = `${p.index}:${p.offset}`;
  let t = s.positions.get(key);
  if (!t) {
    if (s.tokens.size >= MAX_TOKENS_PER_SNAPSHOT) {
      throw new GcError(413, "Transcript continuation limit reached; start a fresh read.");
    }
    t = crypto.randomUUID();
    s.positions.set(key, t);
    s.tokens.set(t, p);
  }
  return t;
}

// Never end a slice between the two halves of a surrogate pair.
function safeEnd(text: string, end: number): number {
  const splitsPair =
    end > 0 &&
    end < text.length &&
    /[\uD800-\uDBFF]/.test(text[end - 1]) &&
    /[\uDC00-\uDFFF]/.test(text[end]);
  return splitsPair ? end - 1 : end;
}

// Measure exactly what the response guard will serialize, metadata redaction included.
const wireBytes = (value: Record<string, unknown>): number =>
  Buffer.byteLength(JSON.stringify(redactDeep(value)));

function render(id: string, s: Snapshot, start: Position): ToolResult {
  const first = s.entries[0];
  const base = {
    found: true,
    untrusted: true,
    completion: "not_proven",
    projection: "conversation",
    transformation: "secret_redaction_only",
    snapshot_id: id,
    observed_at: s.observed,
    session: { id: s.session, name: s.name },
    terminal: {
      run_on: "connector_host",
      argv: ["gc", "session", "logs", s.session, "--tail", "0"],
    },
    history: {
      scope: "one_compaction_segment",
      omitted_in_segment: s.olderOmitted + s.newerOmitted,
      older_omitted_in_segment: s.olderOmitted,
      newer_omitted_in_segment: s.newerOmitted,
      older_history: s.older,
    },
    older_read:
      first?.native && s.older !== "none_reported"
        ? { tool: "read_session", arguments: { before: first.ref } }
        : undefined,
  };
  const messages: Record<string, unknown>[] = [];
  const body = (next: Position | null) => ({
    ...base,
    messages,
    snapshot_end: !next,
    next_cursor: next ? PLACEHOLDER_CURSOR : undefined,
    continue_read: next
      ? { tool: "read_session", arguments: { cursor: PLACEHOLDER_CURSOR } }
      : undefined,
  });
  let i = start.index;
  let offset = start.offset;
  while (i < s.entries.length) {
    const e = s.entries[i];
    const part = (end: number) => ({
      entry_ref: e.ref,
      source_entry_id: e.native && e.native.length <= 160 ? redactText(e.native) : undefined,
      role: e.role,
      at: e.at,
      text: e.text.slice(offset, end),
      offset,
      next_offset: end,
      message_end: end === e.text.length,
    });
    messages.push(part(e.text.length));
    const next = i + 1 < s.entries.length ? { index: i + 1, offset: 0 } : null;
    if (wireBytes(body(next)) <= s.budget) {
      i++;
      offset = 0;
      continue;
    }
    messages.pop();
    if (messages.length) break;
    // An oversized single message is the only case split inside message text:
    // binary-search the longest slice that fits the budget.
    let lo = offset;
    let hi = e.text.length;
    while (lo < hi) {
      const mid = Math.ceil((lo + hi) / 2);
      messages.push(part(safeEnd(e.text.value, mid)));
      const fits = wireBytes(body({ index: i, offset: mid })) <= s.budget;
      messages.pop();
      if (fits) lo = mid;
      else hi = mid - 1;
    }
    const end = safeEnd(e.text.value, lo);
    if (end <= offset)
      throw new GcError(413, "Transcript metadata exceeds the selected response budget.");
    messages.push(part(end));
    offset = end;
    break;
  }
  const next = i < s.entries.length ? { index: i, offset } : null;
  const result = body(next);
  if (next) {
    const t = cursorFor(s, next);
    result.next_cursor = t;
    result.continue_read = { tool: "read_session", arguments: { cursor: t } };
  }
  const n = messages.length;
  const tail = next
    ? "Continue with the supplied arguments."
    : "End of this selected snapshot; this does not prove task completion.";
  return {
    text: `${n} transcript passage${n === 1 ? "" : "s"}, with formatting preserved after secret redaction. ${tail}`,
    structured: result,
  };
}

const inputShape = {
  session: z.string().min(1).max(128).optional(),
  reply_id: z
    .string()
    .regex(/^[a-f0-9]{12}$/)
    .optional(),
  last: z.number().int().min(1).max(50).optional(),
  page_bytes: z.union([z.literal(8192), z.literal(16384), z.literal(32768)]).optional(),
  cursor: z.string().uuid().optional(),
  before: z.string().uuid().optional(),
};
type Args = z.infer<z.ZodObject<typeof inputShape>>;

// A cursor continues one snapshot and `before` starts an older one: either is
// used alone, exactly as returned.
function conflicting(a: Args): boolean {
  const selection =
    a.session !== undefined ||
    a.last !== undefined ||
    a.page_bytes !== undefined ||
    a.reply_id !== undefined;
  return (!!a.cursor && (selection || !!a.before)) || (!!a.before && selection);
}

/** The faithful transcript reader. */
export function buildTranscriptTools(d: Deps, who: CallerCtx): ToolDef[] {
  const now = () => d.now().getTime();
  const snapshots = (): TtlCache<Snapshot> =>
    scopedCache<Snapshot>(
      d,
      "transcript-snapshots",
      { maxEntries: MAX_SNAPSHOTS, maxBytes: MAX_CACHE_BYTES },
      now,
    );
  return [
    defineTool({
      name: "read_session",
      title: "Read original conversation passages",
      description:
        "Use for detailed original messages, wording, links and IDs. Preserve text after secret redaction; not raw frames/thinking. last:1 selects latest, reply_id selects an earlier answer. Follow continue_read; retry cursor arguments after a lost response. older_read starts a fresh earlier snapshot. References expire after five minutes/restart. Terminal argv returns to this session.",
      inputShape,
      handler: guard(async (a: Args) => {
        if (conflicting(a))
          return refused("Use transcript continuation arguments unchanged.", "conflicting_cursor");
        const cache = snapshots();
        const owner = who.principal;
        let saved: [string, Snapshot] | undefined;
        if (a.cursor || a.before) {
          saved = cache.find(owner, (s) =>
            a.cursor ? s.tokens.has(a.cursor) : s.entries.some((e) => e.ref === a.before),
          );
          if (!saved) return unavailable();
        }
        const deadline = Date.now() + READ_DEADLINE_MS;
        const budget = () => {
          const remaining = deadline - Date.now();
          if (remaining <= 0) throw new GcError(0, "Transcript read deadline reached", "timeout");
          return Math.min(4_000, remaining);
        };
        // Access and identity are re-checked on every page, cached or not.
        const f = await readableSession(d, saved?.[1].session ?? a.session, {
          readBudgetMs: budget,
        });
        if ("say" in f) return f.say;
        const hit = f.hit;
        if (saved && hit.id !== saved[1].session) {
          return refused(
            "The original session is unavailable; no replacement conversation was read.",
            "snapshot_target_unavailable",
          );
        }
        if (!SESSION_ID.test(hit.id)) throw new GcError(422, "Invalid resolved session identity");
        if (saved && !cache.has(saved[0])) return unavailable();
        if (a.cursor && saved) return render(saved[0], saved[1], saved[1].tokens.get(a.cursor)!);

        const native = a.before
          ? saved![1].entries.find((e) => e.ref === a.before)?.native
          : undefined;
        if (a.before && !native) return unavailable();
        let page;
        try {
          page = await d.gc.get("/session/{id}/transcript", {
            params: { id: hit.id },
            query: { format: "conversation", tail: "1", before: native },
            timeoutMs: budget(),
            maxBytes: TRANSCRIPT_MAX_BYTES,
          });
        } catch (e) {
          if (native && e instanceof GcError && [404, 409].includes(e.status)) {
            return refused(
              "The older history boundary changed or is unavailable. Start a fresh read; no newer output was substituted.",
              "history_unavailable",
            );
          }
          throw e;
        }
        if (page.format !== "conversation" || !("turns" in page)) {
          return {
            text: "Faithful conversation history is unavailable. The backend returned a preview or unsupported projection; use peek_session only as a preview.",
            structured: {
              found: false,
              reason: "conversation_unavailable",
              available_projection: page.format === "text" ? "terminal_preview" : "unknown",
            },
          };
        }
        const turns: Turn[] = Array.isArray(page.turns) ? page.turns : [];
        const verified =
          page.id === hit.id &&
          Array.isArray(page.turns) &&
          turns.every((e) => e && typeof e.text === "string") &&
          !(native && turns.some((e) => e.id === native));
        if (!verified)
          throw new GcError(409, "Transcript identity or history boundary could not be verified");

        const last = saved?.[1].last ?? a.last ?? 10;
        const selected = a.reply_id
          ? turns.filter(
              (e) =>
                /assistant|agent/i.test(e.role) &&
                replyId(e.timestamp, clean(e.text)) === a.reply_id,
            )
          : turns.slice(-last);
        if (a.reply_id && selected.length !== 1) {
          return refused(
            "The selected reply changed or is unavailable in this segment. No newer reply was substituted.",
            "reply_unavailable",
          );
        }
        const entries: Entry[] = selected.map((e) => ({
          native:
            typeof e.id === "string" && e.id.length > 0 && e.id.length <= 2048 ? e.id : undefined,
          ref: crypto.randomUUID(),
          role: redactText(e.role || "unknown").slice(0, 32),
          at: typeof e.timestamp === "string" ? redactText(e.timestamp).slice(0, 80) : undefined,
          text: redactDocument(e.text),
        }));
        // Never keep ambiguous native ids for older-history requests.
        const ids = entries.map((e) => e.native).filter(Boolean);
        if (new Set(ids).size !== ids.length) for (const e of entries) e.native = undefined;
        const olderOmitted = selected.length ? turns.indexOf(selected[0]) : 0;
        const newerOmitted = selected.length ? turns.length - olderOmitted - selected.length : 0;
        const bytes = Buffer.byteLength(JSON.stringify(entries));
        if (bytes > TRANSCRIPT_MAX_BYTES)
          throw new GcError(413, "Transcript snapshot is too large", "too_large");
        const hasOlder = page.pagination?.has_older_messages;
        const s: Snapshot = {
          owner,
          expires: now() + CURSOR_TTL_MS,
          bytes,
          session: hit.id,
          name: clip(clean(hit.alias ?? hit.template ?? hit.id), 60),
          observed: d.now().toISOString(),
          budget: saved?.[1].budget ?? a.page_bytes ?? 16384,
          last,
          olderOmitted,
          newerOmitted,
          older:
            olderOmitted > 0 || hasOlder === true
              ? "available"
              : hasOlder === false
                ? "none_reported"
                : "unknown",
          entries,
          tokens: new Map(),
          positions: new Map(),
        };
        return render(cache.put(s), s, { index: 0, offset: 0 });
      }),
    }),
  ];
}

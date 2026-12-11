import { expect, it } from "vitest";
import { redactText } from "../src/redact.js";
import { replyId } from "../src/session-tools.js";
import type { SessionRef } from "../src/sessions.js";
import { clean } from "../src/text.js";
import type { Deps, ToolResult } from "../src/tools.js";
import { fakeDeps, field, nextArgs, session, toolNamed } from "./fixtures.js";
import { buildTools } from "../src/tools.js";

interface Row {
  id?: string;
  role: string;
  text: string;
  timestamp?: string;
}

interface Message {
  text: string;
  offset: number;
  next_offset: number;
}

const AT = "2026-11-23T12:48:07Z";
const row = (id: string, text: string): Row => ({ id, role: "assistant", text, timestamp: AT });

function world(rows: Row[]) {
  let now = 1_800_000_000_000;
  const sessions: SessionRef[] = [session({ id: "s1", alias: "helper" })];
  const state: { rows: Row[]; format?: string; response?: unknown } = {
    rows,
    format: "conversation",
  };
  const f = fakeDeps({
    "/sessions": () => ({ items: sessions, total: sessions.length }),
    "/transcript": (u: URL) => {
      if ("response" in state) return state.response;
      const before = u.searchParams.get("before");
      if (before && !state.rows.some((r) => r.id === before)) {
        return Response.json({ detail: "cursor invalidated" }, { status: 409 });
      }
      const source = before
        ? state.rows.slice(
            0,
            state.rows.findIndex((r) => r.id === before),
          )
        : state.rows;
      return {
        id: "s1",
        template: "helper",
        provider: "claude",
        format: state.format,
        turns: source,
        pagination: {
          has_older_messages: false,
          total_message_count: source.length,
          returned_message_count: source.length,
        },
      };
    },
  });
  const d: Deps = { ...f.deps, now: () => new Date(now), defaultSession: "helper" };
  const read = (
    args: Record<string, unknown>,
    principal = "a",
    deps: Deps = d,
  ): Promise<ToolResult> =>
    toolNamed(buildTools(deps, { principal, client: "same display" }), "read_session").handler(
      args,
    );
  const transcriptReads = () => f.calls.filter((c) => c.path.endsWith("/transcript"));
  return {
    read,
    d,
    calls: f.calls,
    transcriptReads,
    state,
    sessions,
    advance: () => {
      now += 300_001;
    },
  };
}

const messages = (r: ToolResult) => field<Message[]>(r, "messages");
const bytes = (r: ToolResult) => Buffer.byteLength(JSON.stringify(r.structured));

// Page through a whole snapshot, checking every page against its budget and offsets.
async function readAll(w: ReturnType<typeof world>, first: ToolResult, budget: number) {
  let r = first;
  let joined = "";
  for (let pages = 0; ; pages++) {
    expect(pages).toBeLessThan(100);
    expect(bytes(r)).toBeLessThanOrEqual(budget);
    for (const m of messages(r)) {
      expect(m.offset).toBe(joined.length);
      expect(m.text).not.toMatch(/[\uD800-\uDBFF]$/);
      joined += m.text;
      expect(m.next_offset).toBe(joined.length);
    }
    if (r.structured.snapshot_end) return joined;
    r = await w.read(nextArgs(r, "continue_read"));
  }
}

it("reads a long report once without flattening, clipping links or inventing summaries", async () => {
  const text =
    "# PR #42 — toggle summary column\n\n- Diagnosis confidence: moderate.\n- Evidence: https://example.com/pr/42\n\n```text\n  keep whitespace\n```\n" +
    "Useful evidence. ".repeat(300);
  const w = world([row("native-entry", text)]);
  const r = await w.read({ last: 1 });
  expect(r.structured.messages).toMatchObject([
    { text, source_entry_id: "native-entry", message_end: true },
  ]);
  expect(r.structured).toMatchObject({
    snapshot_end: true,
    completion: "not_proven",
    projection: "conversation",
    transformation: "secret_redaction_only",
  });
  expect(field<{ argv: string[] }>(r, "terminal").argv).toEqual([
    "gc",
    "session",
    "logs",
    "s1",
    "--tail",
    "0",
  ]);
  expect(r.text.length).toBeLessThanOrEqual(280);
  expect(bytes(r)).toBeLessThanOrEqual(16384);
  expect(w.transcriptReads()[0].url.searchParams.get("tail")).toBe("1");
});

it("splits only oversized messages, reconstructs Unicode and escapes, and redacts before slicing", async () => {
  for (const page_bytes of [8192, 16384, 32768]) {
    const text = '漢字 😀 "\\\n'.repeat(7000) + "\nBearer abcdefghijklmnopqrstuvwxyz012345";
    const w = world([row("e", text)]);
    const joined = await readAll(w, await w.read({ last: 1, page_bytes }), page_bytes);
    expect(joined).toBe(redactText(text));
    expect(joined).not.toContain("abcdefghijklmnopqrstuvwxyz012345");
  }
});

it("pins snapshot pages across transcript growth, compaction and lost-response retries", async () => {
  const w = world([row("e", "old passage ".repeat(4000))]);
  const first = await w.read({ last: 1, page_bytes: 8192 });
  const args = nextArgs(first, "continue_read");
  w.state.rows = [row("new", "different conversation segment")];
  const a = await w.read(args);
  const b = await w.read(args);
  expect(a).toEqual(b);
  expect(JSON.stringify(a)).not.toContain("different conversation segment");
  expect(w.transcriptReads()).toHaveLength(1);
});

it("keeps cursors private to the principal, expires them, and loses them honestly on restart", async () => {
  const w = world([row("e", "long ".repeat(9000))]);
  const first = await w.read({ page_bytes: 8192 });
  const args = nextArgs(first, "continue_read");
  expect((await w.read(args, "b")).structured.reason).toBe("cursor_unavailable");
  // A new dependency object is a restarted server: its caches start empty.
  expect((await w.read(args, "a", { ...w.d })).structured.reason).toBe("cursor_unavailable");
  expect((await w.read(args)).structured.reason).toBeUndefined();
  w.advance();
  expect((await w.read(args)).structured).toMatchObject({
    reason: "cursor_unavailable",
    fresh_read_required: true,
  });
});

it("rechecks access and the exact session identity before returning cached pages", async () => {
  const w = world([row("e", "long ".repeat(9000))]);
  const first = await w.read({ page_bytes: 8192 });
  const args = nextArgs(first, "continue_read");
  w.d.readDeny = ["helper"];
  expect((await w.read(args)).structured.reason).toBe("denied_session");
  w.d.readDeny = [];
  w.sessions.splice(0, 1, session({ id: "replacement", alias: "s1" }));
  expect((await w.read(args)).structured.reason).toBe("snapshot_target_unavailable");
});

it("keeps window and message boundaries, and offers a principal-bound older-history read", async () => {
  const w = world([row("a", "older"), row("b", "middle"), row("c", "latest")]);
  const r = await w.read({ last: 1 });
  expect(r.structured.messages).toMatchObject([{ text: "latest", message_end: true }]);
  expect(field<{ omitted_in_segment: number }>(r, "history").omitted_in_segment).toBe(2);
  const older = await w.read(nextArgs(r, "older_read"));
  expect(older.structured.messages).toMatchObject([{ text: "middle" }]);
  expect(w.transcriptReads().at(-1)?.url.searchParams.get("before")).toBe("c");
  expect((await w.read(nextArgs(r, "older_read"), "b")).structured.reason).toBe(
    "cursor_unavailable",
  );
});

it("discloses missing native ids and refuses conflicting continuation arguments", async () => {
  const w = world([{ role: "assistant", text: "no stable native id" }]);
  const r = await w.read({});
  expect(r.structured.older_read).toBeUndefined();
  expect(messages(r)[0]).toMatchObject({ source_entry_id: undefined });

  const l = world([row("e", "x".repeat(40000))]);
  const first = await l.read({});
  const cursor = nextArgs(first, "continue_read").cursor;
  for (const extra of [{ session: "other" }, { last: 2 }, { page_bytes: 8192 }]) {
    expect((await l.read({ cursor, ...extra })).structured.reason).toBe("conflicting_cursor");
  }
  expect(l.calls.filter((c) => c.path.endsWith("/transcript"))).toHaveLength(1);
});

it("reads the selected older reply faithfully and never substitutes a newer one after compaction", async () => {
  const original = "## Evidence\n\nPR #42 — toggle summary column. https://example.com/pr/42";
  const w = world([row("a", original), row("b", "newer")]);
  const id = replyId(AT, clean(original));
  const selected = await w.read({ reply_id: id });
  expect(selected.structured.messages).toMatchObject([{ text: original }]);
  w.state.rows = [row("b", "newer")];
  const missing = await w.read({ reply_id: id });
  expect(missing.structured.reason).toBe("reply_unavailable");
  expect(missing.structured.messages).toBeUndefined();
});

it("evicts bounded snapshots explicitly instead of silently replacing an old passage", async () => {
  const w = world([row("e", "content ".repeat(7000))]);
  const first = await w.read({ page_bytes: 8192 });
  const args = nextArgs(first, "continue_read");
  for (let i = 0; i < 16; i++) await w.read({ page_bytes: 8192 });
  expect((await w.read(args)).structured.reason).toBe("cursor_unavailable");
});

it("reports an invalidated older-history boundary apart from an empty snapshot", async () => {
  const w = world([row("a", "older"), row("b", "latest")]);
  const first = await w.read({ last: 1 });
  const args = nextArgs(first, "older_read");
  w.state.rows = [row("replacement", "compacted segment")];
  const gone = await w.read(args);
  expect(gone.structured).toMatchObject({ found: false, reason: "history_unavailable" });
  expect(gone.structured.snapshot_end).toBeUndefined();
  expect(gone.structured.messages).toBeUndefined();
});

it("reconstructs context-sensitive redaction boundaries without losing long URL text", async () => {
  const text = "https://example.com/" + "Gq9".repeat(10000) + "/file";
  expect(redactText(text)).toBe(text);
  for (const page_bytes of [8192, 16384, 32768]) {
    const w = world([row("e", text)]);
    expect(await readAll(w, await w.read({ last: 1, page_bytes }), page_bytes)).toBe(text);
  }
});

it("refuses terminal-pane fallbacks and unsupported or missing projections", async () => {
  for (const format of ["text", "raw", "structured", undefined]) {
    const w = world([{ role: "output", text: "A clipped terminal-pane preview" }]);
    w.state.format = format;
    const r = await w.read({});
    expect(r.structured, String(format)).toMatchObject({
      found: false,
      reason: "conversation_unavailable",
    });
    expect(r.structured.messages).toBeUndefined();
    expect(r.structured.snapshot_end).toBeUndefined();
    expect(r.structured.history).toBeUndefined();
  }
  const malformed = world([]);
  malformed.state.response = {};
  expect((await malformed.read({})).structured.reason).toBe("conversation_unavailable");
});

it("refuses a transcript that names a different session", async () => {
  const w = world([row("e", "text")]);
  w.state.response = { id: "someone-else", format: "conversation", turns: [row("e", "text")] };
  const r = await w.read({});
  expect(r.structured).toMatchObject({ error: true, kind: "refused", status: 409 });
});

it("separates excluded older entries from newer entries when selecting a reply", async () => {
  const w = world([row("a", "first"), row("b", "second")]);
  const r = await w.read({ reply_id: replyId(AT, "first") });
  expect(r.structured.history).toMatchObject({
    omitted_in_segment: 1,
    older_omitted_in_segment: 0,
    newer_omitted_in_segment: 1,
    older_history: "none_reported",
  });
  expect(r.structured.older_read).toBeUndefined();
});

it("measures the final guarded representation when metadata expands under redaction", async () => {
  const w = world([
    { ...row("e", "readable words ".repeat(3000)), role: "r".repeat(17) + " token: fixture-value" },
  ]);
  const r = await w.read({ last: 1, page_bytes: 8192 });
  expect(bytes(r)).toBeLessThanOrEqual(8192);
  expect(JSON.stringify(r.structured)).not.toContain("fixture-value");
});

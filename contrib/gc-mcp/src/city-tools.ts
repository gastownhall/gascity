// City-wide summaries: health, sessions, mail, ready work, one bead, recent events.
import { z } from "zod";
import type { components } from "./api-types.js";
import { GcError } from "./gc-client.js";
import { listPages, type Page } from "./sessions.js";
import { specString } from "./spec-params.js";
import { guard, plural, untrusted } from "./text.js";
import { defineTool, type Deps, type ToolDef } from "./tools.js";

type ReadyBead = components["schemas"]["ReadyBead"];
type Bead = components["schemas"]["Bead"];

const BEAD_ID = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/;

/** "30m", "2h", "1d" as a Go duration ("1d" is "24h"), or undefined when it is none of those. */
export function toGoDuration(s: string): string | undefined {
  const m = /^(\d+)\s*([smhd])$/.exec(s.trim());
  if (!m) return undefined;
  const n = Number(m[1]);
  return m[2] === "d" ? `${n * 24}h` : `${n}${m[2]}`;
}

/** How much of a paged list was counted, for the structured result. */
function completeness<T>(r: Page<T>) {
  return {
    total: r.total_known ? r.total : undefined,
    total_known: r.total_known,
    counted: r.items.length,
    truncated: r.truncated,
    partial: r.partial,
    partial_errors: r.partial_errors,
    next_cursor: r.next_cursor,
  };
}

/** City-wide summary tools. */
export function buildCityTools(d: Deps): ToolDef[] {
  const { gc } = d;
  return [
    defineTool({
      name: "city_status",
      title: "Quick health check of the city",
      description:
        "Use when the person wants a one-line health check of the whole city: agents running, work in progress, unread mail and spend today.",
      inputShape: {},
      handler: guard(async () => {
        const s = await gc.get("/status");
        let u: components["schemas"]["UsageBody"] | undefined;
        try {
          u = await gc.get("/usage", { query: { aggregate_only: true } });
        } catch {
          // Usage is optional: a city without usage recording still has a status.
        }
        const parts = [
          `${s.agents.running} of ${s.agents.total} agents running`,
          s.agents.quarantined ? `${s.agents.quarantined} quarantined` : "",
          `${s.work.in_progress} in progress, ${s.work.ready} ready`,
          `${s.mail.unread} unread mail`,
        ].filter(Boolean);
        let text = `${s.name}: ${parts.join("; ")}.`;
        const today = u?.available ? u.today : undefined;
        if (today && today.cost_usd_estimate > 0 && !today.unpriced) {
          text += ` About $${Math.round(today.cost_usd_estimate)} spent today.`;
        } else if (today?.invocations) {
          text += ` ${today.invocations} model calls today.`;
        }
        return {
          text,
          structured: {
            name: s.name,
            agents: s.agents,
            work: s.work,
            mail: s.mail,
            uptime_sec: s.uptime_sec,
            cost_today_usd: today?.cost_usd_estimate,
            partial: s.partial || undefined,
          },
        };
      }),
    }),
    defineTool({
      name: "list_sessions",
      title: "Who is around",
      description:
        "Use when the person asks which sessions exist or have an active lifecycle, not proof they are executing right now. Says how many there are by state and names the most recently active ones.",
      inputShape: {
        limit: z.number().int().min(1).max(20).optional(),
        state: specString("/sessions", "state", 32).optional(),
      },
      handler: guard(async (a) => {
        const r = await listPages(gc, "/sessions", { state: a.state });
        const byState: Record<string, number> = {};
        for (const i of r.items) byState[i.state] = (byState[i.state] ?? 0) + 1;
        const recent = [...r.items]
          .sort((x, y) => String(y.last_active ?? "").localeCompare(String(x.last_active ?? "")))
          .slice(0, a.limit ?? 5);
        const counts = Object.entries(byState)
          .map(([k, v]) => `${v} ${k}`)
          .join(", ");
        const head = !r.truncated
          ? plural(r.total, "session")
          : r.total_known
            ? `${plural(r.total, "session")}, counted ${r.items.length} of them`
            : `at least ${plural(r.items.length, "session")} (more exist)`;
        const names = recent.map((i) => i.alias || i.template || i.id).join(", ");
        const incomplete = r.partial ? " Some of the data was incomplete." : "";
        return {
          text: r.items.length
            ? `${head}: ${counts}. Most recent: ${names}.${incomplete}`
            : `No sessions${a.state ? " in that state" : ""}.${incomplete}`,
          structured: {
            ...completeness(r),
            by_state: byState,
            recent: recent.map((i) => ({
              id: i.id,
              name: i.alias || i.template,
              state: i.state,
              last_active: i.last_active,
              provider: i.provider,
            })),
          },
        };
      }),
    }),
    defineTool({
      name: "mail_inbox",
      title: "Check my mail",
      description:
        "Use when the person asks about their mail. Says how many are unread and who the newest are from (subjects only, never the body).",
      inputShape: { limit: z.number().int().min(1).max(10).optional() },
      handler: guard(async (a) => {
        const r = await gc.get("/mail", {
          query: { agent: d.mailAgent, status: "unread", limit: 50 },
        });
        let unreadCount: number | undefined;
        try {
          unreadCount = (await gc.get("/mail/count", { query: { agent: d.mailAgent } })).unread;
        } catch {
          // Fall back to counting the page.
        }
        const unread = (r.items ?? []).filter((m) => !m.read);
        const n = unreadCount ?? unread.length;
        const top = [...unread]
          .sort((x, y) => y.created_at.localeCompare(x.created_at))
          .slice(0, a.limit ?? 5);
        const newest = top
          .map((m) => `${untrusted(m.subject, 70)} from ${untrusted(m.from, 40)}`)
          .join("; ");
        return {
          text: n ? `${n} unread. Newest: ${newest}.` : "No unread mail.",
          structured: {
            unread: n,
            subjects: top.map((m) => ({
              id: m.id,
              from: untrusted(m.from, 60),
              subject: untrusted(m.subject, 120),
              at: m.created_at,
            })),
          },
        };
      }),
    }),
    defineTool({
      name: "ready_work",
      title: "What work is ready to start",
      description:
        "Use when the person asks what work is ready or waiting to be picked up. Says how many pieces are ready and the top few titles.",
      inputShape: { limit: z.number().int().min(1).max(10).optional() },
      handler: guard(async (a) => readyWork(d, a.limit ?? 3)),
    }),
    defineTool({
      name: "bead_show",
      title: "Look up one piece of work",
      description:
        "Use when the person asks about one specific piece of work by its id. Gives its title, status, who has it and a short description.",
      inputShape: { id: z.string().min(1).max(128) },
      handler: guard(async (a) => {
        if (!BEAD_ID.test(a.id)) {
          return {
            text: "That is not a valid bead id.",
            structured: { error: true, reason: "bad_id" },
          };
        }
        const b = await gc.get("/bead/{id}", { params: { id: a.id } });
        const desc = untrusted(b.description, 220);
        const who = b.assignee ? `, assigned to ${untrusted(b.assignee, 40)}` : "";
        const blocked = b.is_blocked ? ", blocked" : "";
        return {
          text: `${untrusted(b.id, 40)}: ${untrusted(b.title, 120)}. Status ${b.status}${who}${blocked}.${desc ? ` ${desc}` : ""}`,
          structured: {
            id: untrusted(b.id, 40),
            title: untrusted(b.title, 120),
            status: b.status,
            priority: b.priority,
            assignee: b.assignee,
            is_blocked: b.is_blocked,
            updated_at: b.updated_at,
            description: desc,
          },
        };
      }),
    }),
    defineTool({
      name: "whats_new",
      title: "What happened recently",
      description:
        "Use when the person asks what happened or what is new in a window like 30m, 2h or 1d. Summarises the recent changes in the city.",
      inputShape: { since: z.string().max(8).optional() },
      handler: guard(async (a) => {
        const window = a.since ?? "30m";
        const since = toGoDuration(window);
        if (!since) {
          return {
            text: "Say the window like 30m, 2h or 1d.",
            structured: { error: true, reason: "bad_since" },
          };
        }
        // The API pages events at 100; up to 3 pages, and the real total is passed through.
        const r = await listPages(gc, "/events", { since }, { maxPages: 3, perPage: 100 });
        const byType: Record<string, number> = {};
        for (const e of r.items) byType[e.type] = (byType[e.type] ?? 0) + 1;
        const top = Object.entries(byType)
          .sort((x, y) => y[1] - x[1])
          .slice(0, 5);
        const scope = !r.truncated
          ? ""
          : r.total_known
            ? `, from the newest ${r.items.length} of ${r.total} events`
            : `, from the newest ${r.items.length} events (more exist)`;
        const text = r.items.length
          ? `In the last ${window}${scope}: ${top.map(([k, v]) => `${v} ${k}`).join(", ")}.`
          : `Nothing new in the last ${window}.`;
        return { text, structured: { ...completeness(r), by_type: byType } };
      }),
    }),
  ];
}

interface WorkRow {
  id: string;
  title: string;
  priority?: number | null;
  issue_type?: string;
}

const toRow = (b: WorkRow) => ({
  id: untrusted(b.id, 40),
  title: untrusted(b.title, 120),
  priority: b.priority,
  type: b.issue_type,
});
const topLine = (xs: WorkRow[]) =>
  xs.map((b) => `${untrusted(b.id, 40)} ${untrusted(b.title, 70)}`).join("; ");

// GET /work/ready?limit=N is the bounded primary. A supervisor without it (404,
// 503) falls back to GET /beads/ready, which is unbounded: when that is over the
// byte cap, the count from /status and a bounded page of open beads are reported
// instead, and the result says so.
async function readyWork(d: Deps, limit: number) {
  const { gc } = d;
  const statusReady = gc.get("/status").then(
    (s) => s.work.ready,
    () => undefined,
  );
  try {
    const top: ReadyBead[] = (
      (await gc.get("/work/ready", { query: { limit } })).items ?? []
    ).slice(0, limit);
    const count = await statusReady;
    const totalKnown = count !== undefined || top.length < limit;
    const total = count ?? top.length;
    const phrase = totalKnown ? `${total} ready` : `At least ${top.length} ready`;
    return {
      text: top.length ? `${phrase}. Top: ${topLine(top)}.` : `${phrase}.`,
      structured: {
        total: totalKnown ? total : undefined,
        total_known: totalKnown,
        source: "work_ready",
        top: top.map(toRow),
      },
    };
  } catch (err) {
    if (!(err instanceof GcError) || ![404, 503].includes(err.status)) throw err;
  }
  try {
    const r = await gc.get("/beads/ready");
    const items: Bead[] = r.items ?? [];
    const total = (await statusReady) ?? r.total;
    const top = items.slice(0, limit);
    return {
      text: top.length ? `${total} ready. Top: ${topLine(top)}.` : `${total} ready.`,
      structured: {
        total,
        total_known: true,
        source: "beads_ready",
        partial: r.partial || undefined,
        top: top.map(toRow),
      },
    };
  } catch (err) {
    if (!(err instanceof GcError) || err.kind !== "too_large") throw err;
  }
  const count = await statusReady;
  let open: Bead[] = [];
  try {
    open = ((await gc.get("/beads", { query: { status: "open", limit } })).items ?? []).slice(
      0,
      limit,
    );
  } catch {
    // Report the count alone if open beads cannot be read either.
  }
  const phrase = count !== undefined ? `${count} ready` : "Ready work list is too large to read";
  const text = open.length
    ? `${phrase} (the full ready list was too large to read; showing ${open.length} open beads instead): ${topLine(open)}.`
    : count !== undefined
      ? `${count} ready, but the full ready list was too large to read.`
      : "The ready work list was too large to read.";
  return {
    text,
    structured: {
      total: count,
      total_known: count !== undefined,
      partial: true,
      source: open.length ? "open_beads_fallback" : "status_only",
      top: open.map(toRow),
    },
  };
}

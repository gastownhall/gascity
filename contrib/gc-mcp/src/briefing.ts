// How the agents are doing, and what one agent is working on: short spoken
// answers built only from what the supervisor reports (sessions, pending
// interactions, in-progress work, bead titles). Observed activity and assigned
// work are kept apart. A source that cannot be read is named, never guessed.
// Task titles are untrusted text, and a session the read policy protects never
// has its task read or spoken.
import { z } from "zod";
import type { components } from "./api-types.js";
import { readVerdict, readableSession } from "./access.js";
import { GcError, type GcClient } from "./gc-client.js";
import {
  SPOKEN_MAX,
  deriveState,
  stateSource,
  type AgentState,
  type SessionDetail,
} from "./session-tools.js";
import { identifiers, labelOf, listPages, spokenName, type SessionRef } from "./sessions.js";
import { clean, clip, guard, plural, untrusted } from "./text.js";
import { defineTool, type Deps, type ToolDef } from "./tools.js";

type Bead = components["schemas"]["Bead"];
type Pending = components["schemas"]["PendingInteraction"];

/** In-progress work read per call: one page, the API's largest. */
const WORK_PAGE = 200;
/** Bead titles fetched per briefing, for working agents whose bead is not in that page. */
const MAX_TITLE_READS = 5;
/** Agents listed in a briefing's structured content. */
const MAX_AGENTS_LISTED = 100;
/** A task title as spoken in the briefing. */
const BRIEF_TITLE = 48;
/** A task title as spoken by what_is_working_on. */
const TASK_TITLE = 120;

/** One agent's task: its bead, where it was found, and the title when it could be read. */
export interface Task {
  id: string;
  source: "active_bead" | "assignee";
  title?: string;
  title_unavailable?: true;
}

/** In-progress beads by every assignee name, newest first. */
type Assignments = Map<string, Bead>;

async function readAssignments(gc: GcClient) {
  const page = await listPages(
    gc,
    "/beads",
    { status: "in_progress" },
    { maxPages: 1, perPage: WORK_PAGE },
  );
  const byAssignee: Assignments = new Map();
  const byId = new Map<string, Bead>();
  const newest = [...page.items].sort((x, y) =>
    String(y.updated_at ?? "").localeCompare(String(x.updated_at ?? "")),
  );
  for (const b of newest) {
    byId.set(b.id, b);
    if (b.assignee && !byAssignee.has(b.assignee)) byAssignee.set(b.assignee, b);
  }
  return { byAssignee, byId, truncated: page.truncated, partial: page.partial };
}

/** The bead a session's own record names, else in-progress work assigned to any of its names. */
function taskFrom(
  s: SessionRef,
  byAssignee: Assignments | undefined,
  byId: Map<string, Bead> | undefined,
): Task | undefined {
  if (s.active_bead) {
    const b = byId?.get(s.active_bead);
    return { id: s.active_bead, source: "active_bead", ...(b ? { title: b.title } : {}) };
  }
  for (const n of identifiers(s)) {
    const b = byAssignee?.get(n);
    if (b) return { id: b.id, source: "assignee", title: b.title };
  }
  return undefined;
}

/** Fill in a task's title from GET /bead/{id}; a failed read is marked, never guessed. */
async function readTitle(gc: GcClient, t: Task): Promise<void> {
  if (t.title !== undefined) return;
  try {
    t.title = (await gc.get("/bead/{id}", { params: { id: t.id } })).title;
  } catch (e) {
    if (!(e instanceof GcError)) throw e;
    t.title_unavailable = true;
  }
}

/** A task for structured content: untrusted title cleaned and clipped. */
const taskOut = (t: Task) => ({
  id: clip(clean(t.id), 128),
  source: t.source,
  ...(t.title !== undefined ? { title: untrusted(t.title, 300) } : {}),
  ...(t.title_unavailable ? { title_unavailable: true } : {}),
});

const andList = (xs: string[]): string =>
  xs.length < 2 ? xs.join("") : `${xs.slice(0, -1).join(", ")} and ${xs[xs.length - 1]}`;

/** "asker is waiting for input", or "3 agents are waiting for input (a, b and 1 more)". */
function needPhrase(names: string[], show: number, one: string, many: string): string {
  if (names.length === 1 && show > 0) return `${names[0]} ${one}`;
  const shown = names.slice(0, show);
  const rest = names.length - shown.length;
  const list = shown.length ? ` (${andList(rest ? [...shown, `${rest} more`] : shown)})` : "";
  return `${names.length} agents ${many}${list}`;
}

const SOURCES = ["sessions", "agents waiting for input", "work in progress"] as const;
type Source = (typeof SOURCES)[number];

interface Agent {
  s: SessionRef;
  state: AgentState;
  readable: boolean;
  task?: Task;
}

/** The briefing and what_is_working_on tools. */
export function buildBriefingTools(d: Deps): ToolDef[] {
  const { gc } = d;
  return [
    defineTool({
      name: "briefing",
      title: "Ask how the agents are doing",
      description:
        "Use when the person asks how the agents are doing, how things are, or whether anything needs them. A short spoken overview: who is waiting for input, stuck or reporting an error, who is working and on what. Use what_is_working_on or session_state for one agent.",
      inputShape: {},
      handler: guard(async () => {
        const unavailable: Source[] = [];
        const read = async <T>(name: Source, f: () => Promise<T>): Promise<T | undefined> => {
          try {
            return await f();
          } catch (e) {
            if (!(e instanceof GcError)) throw e;
            unavailable.push(name);
            return undefined;
          }
        };
        const [sess, pend, work] = await Promise.all([
          read("sessions", () => listPages(gc, "/sessions")),
          read("agents waiting for input", () => gc.get("/pending")),
          read("work in progress", () => readAssignments(gc)),
        ]);
        unavailable.sort((a, b) => SOURCES.indexOf(a) - SOURCES.indexOf(b));

        const pending = pend?.items ?? [];
        const waitingIds = new Set(pending.map((p) => p.session_id));
        const agents: Agent[] = (sess?.items ?? []).map((s) => {
          const readable = readVerdict(d, s).ok;
          return {
            s,
            state: deriveState(s, waitingIds.has(s.id)),
            readable,
            task: readable ? taskFrom(s, work?.byAssignee, work?.byId) : undefined,
          };
        });
        const recent = (a: Agent, b: Agent) =>
          String(b.s.last_active ?? "").localeCompare(String(a.s.last_active ?? ""));
        const inState = (st: AgentState) => agents.filter((a) => a.state === st).sort(recent);
        const working = inState("working");
        await Promise.all(
          working
            .filter((a) => a.task && a.task.title === undefined)
            .slice(0, MAX_TITLE_READS)
            .map((a) => readTitle(gc, a.task!)),
        );

        const known = new Set(agents.map((a) => a.s.id));
        const waitingNames = [
          ...inState("waiting for input").map((a) => spokenName(a.s)),
          ...pending.filter((p) => !known.has(p.session_id)).map(() => "an unnamed agent"),
        ];
        const counts = {
          working: working.length,
          idle: inState("idle").length,
          waiting: waitingNames.length,
          stuck: inState("stuck").length,
          not_running: inState("not running").length,
          reported_error: inState("reporting an error").length,
          unknown: inState("unknown").length,
        };
        const attention = [
          {
            kind: "waiting_for_input",
            names: waitingNames,
            one: "is waiting for input",
            many: "are waiting for input",
          },
          {
            kind: "stuck",
            names: inState("stuck").map((a) => spokenName(a.s)),
            one: "looks stuck",
            many: "look stuck",
          },
          {
            kind: "reported_error",
            names: inState("reporting an error").map((a) => spokenName(a.s)),
            one: "is reporting an error",
            many: "are reporting an error",
          },
        ].filter((x) => x.names.length);

        // Working agents whose task can be said come first, most recently active first.
        const spokenWork = [...working]
          .sort((a, b) => Number(!!b.task?.title) - Number(!!a.task?.title))
          .map((a) =>
            a.task?.title
              ? `${spokenName(a.s)} on ${untrusted(a.task.title, BRIEF_TITLE)}`
              : spokenName(a.s),
          );
        const holders = agents.filter((a) => a.task && a.state !== "working").length;

        const needs = (show: number) => {
          if (attention.length) {
            const parts = attention.map((x) => needPhrase(x.names, show, x.one, x.many));
            return `Needs you: ${parts.join("; ")}.`;
          }
          return sess && pend ? "Nothing needs you right now." : "";
        };
        const workLine = (show: number) => {
          if (!sess) return "";
          if (!working.length) return "Nobody is seen working.";
          const xs = spokenWork.slice(0, show);
          const rest = working.length - xs.length;
          const head =
            working.length === 1 ? "1 agent is working" : `${working.length} agents are working`;
          if (!xs.length) return `${head}.`;
          return `${head}: ${andList(rest ? [...xs, `${rest} more`] : xs)}.`;
        };
        const holdLine = () =>
          holders
            ? `${plural(holders, "agent")} not seen working ${holders === 1 ? "holds" : "hold"} assigned work.`
            : "";
        const restLine = () => {
          const parts = [
            counts.idle ? `${counts.idle} idle` : "",
            counts.not_running ? `${counts.not_running} not running` : "",
            counts.unknown ? `${counts.unknown} with unknown activity` : "",
          ].filter(Boolean);
          return parts.length ? `${parts.join(", ")}.` : "";
        };
        const couldNot = unavailable.length
          ? `I couldn't read ${andList(unavailable.map((u) => `the ${u}`))}`
          : "";
        const incomplete =
          sess && (sess.partial || sess.truncated) ? "The session list was incomplete." : "";

        let text: string;
        if (sess && pend && !incomplete && !agents.length && !pending.length) {
          text = "There are no sessions in this city right now.";
        } else {
          // Shorter and shorter until it fits: names first, then the minor lines.
          const shapes: [number, number, boolean, boolean][] = [
            [2, 3, true, true],
            [2, 3, true, false],
            [2, 2, true, false],
            [1, 2, false, false],
            [1, 1, false, false],
            [0, 1, false, false],
            [0, 0, false, false],
          ];
          text = "";
          for (const [show, shownWork, withRest, withHolds] of shapes) {
            const said = [
              needs(show),
              workLine(shownWork),
              withHolds ? holdLine() : "",
              withRest ? restLine() : "",
            ].filter(Boolean);
            text = said.length
              ? [...said, incomplete, couldNot ? `${couldNot}.` : ""].filter(Boolean).join(" ")
              : `${couldNot}, so I can't tell how things are.`;
            if (text.length <= SPOKEN_MAX) break;
          }
          text = clip(text, SPOKEN_MAX);
        }

        const listed = [...agents].sort(recent).slice(0, MAX_AGENTS_LISTED);
        return {
          text,
          structured: {
            counts,
            attention: attention.map((x) => ({
              kind: x.kind,
              count: x.names.length,
              names: x.names.slice(0, 20),
            })),
            waiting_for_input: pending.slice(0, 50).map((p) => ({
              session_id: p.session_id,
              kind: clip(clean(p.kind), 40),
            })),
            agents: listed.map((a) => ({
              id: a.s.id,
              name: clip(clean(labelOf(a.s)), 60),
              state: a.state,
              ...(a.readable ? {} : { protected: true }),
              ...(a.task ? { task: taskOut(a.task) } : {}),
            })),
            agents_listed: listed.length,
            sessions: sess
              ? {
                  counted: sess.items.length,
                  total: sess.total_known ? sess.total : undefined,
                  truncated: sess.truncated,
                  partial: sess.partial,
                }
              : undefined,
            work_in_progress: work
              ? { truncated: work.truncated, partial: work.partial }
              : undefined,
            unavailable,
            derived: {
              states:
                "each session's state is derived from program_status, turn, activity and lifecycle state, in that order; a session with a pending interaction is waiting for input",
              tasks:
                "a task is the session's active_bead, else the newest in-progress bead assigned to one of its names; protected sessions are not looked up",
            },
            read_at: d.now().toISOString(),
            untrusted: true,
          },
        };
      }),
    }),
    defineTool({
      name: "what_is_working_on",
      title: "What is an agent working on",
      description:
        "Use when the person asks what an agent is working on or doing right now. One or two sentences: its state and its task's title. Say a name, or leave it out for the default session.",
      inputShape: { session: z.string().min(1).max(128).optional() },
      handler: guard(async (a) => {
        const f = await readableSession(d, a.session);
        if ("say" in f) return f.say;
        const hit = f.hit;
        const name = spokenName(hit);
        let full: SessionDetail = hit;
        try {
          full = await gc.get("/session/{id}", { params: { id: hit.id } });
        } catch {
          // The list entry is the same shape; use it when the detail read fails.
        }
        let pending: Pending | undefined;
        try {
          const p = await gc.get("/session/{id}/pending", { params: { id: hit.id } });
          if (p.pending && (p.pending.request_id || p.pending.prompt)) pending = p.pending;
        } catch {
          // Not supported by this runtime, or nothing pending.
        }
        const state = deriveState(full, !!pending);

        let workUnreadable = false;
        let task = taskFrom(full, undefined, undefined);
        if (!task) {
          try {
            const w = await readAssignments(gc);
            task = taskFrom(full, w.byAssignee, w.byId);
          } catch (e) {
            if (!(e instanceof GcError)) throw e;
            workUnreadable = true;
          }
        }
        if (task) await readTitle(gc, task);

        const what =
          task &&
          (task.title !== undefined
            ? untrusted(task.title, TASK_TITLE)
            : `bead ${clip(clean(task.id), 40)}, but I couldn't read its title`);
        const noTask = workUnreadable
          ? "and I couldn't read the work in progress to see its task"
          : "with no task assigned";
        const ask = pending
          ? untrusted(pending.prompt ?? pending.kind, 140).replace(/([^.?!…])$/, "$1.")
          : "";
        let text: string;
        if (state === "working") {
          text = what ? `${name} is working on ${what}.` : `${name} is working, ${noTask}.`;
        } else if (state === "unknown") {
          text = what
            ? `I can't tell what ${name} is doing. Its task is ${what}.`
            : `I can't tell what ${name} is doing, ${noTask.replace(/^with no/, "and it has no")}.`;
        } else {
          const lead = `${name} is ${state}${ask ? `: ${ask}` : ""}`;
          text = what
            ? `${lead}${ask ? "" : "."} Its task is ${what}.`
            : ask
              ? lead
              : `${lead}, ${noTask}.`;
        }
        return {
          text: clip(text, SPOKEN_MAX),
          structured: {
            found: true,
            id: hit.id,
            name: clip(clean(labelOf(hit)), 60),
            state,
            derived: true,
            source: stateSource(full, !!pending),
            ...(task ? { task: taskOut(task) } : {}),
            ...(workUnreadable ? { unavailable: ["work in progress"] } : {}),
            waiting_for: pending
              ? { kind: pending.kind, prompt: untrusted(pending.prompt, 400) }
              : undefined,
            read_at: d.now().toISOString(),
            untrusted: !!(task?.title || pending),
          },
        };
      }),
    }),
  ];
}

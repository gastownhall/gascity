// Resolving what a person said ("alpha", "the alpha session", "rig slash worker")
// to one live session, and refusing to guess. Exact match first, then a unique
// case-insensitive prefix, suffix or contains match against every identifier of
// every session. More than one candidate at the deciding tier, or none: the
// caller gets a short speakable question and must not act.
import type { components } from "./api-types.js";
import type { CityGetQuery, CityGetResponse, GcClient } from "./gc-client.js";
import { specPageSize } from "./spec-params.js";
import { clip, speakName } from "./text.js";

/** A session as the supervisor lists it. */
export type SessionRef = components["schemas"]["SessionResponse"];

const QUERY = /^[\p{L}\p{N} .:/_-]{1,128}$/u;
const MIN_PARTIAL = 3; // a 1-2 letter fragment is never a partial match

/** Spoken and typed forms compare equal: case, "slash" and every separator collapse to one hyphen. */
export function normalize(s: string): string {
  return s
    .toLowerCase()
    .trim()
    .replace(/\s+slash\s+/g, "/")
    .replace(/^(the|my)\s+/, "")
    .replace(/\s+(session|agent)$/, "")
    .replace(/[\s/_.:-]+/g, "-")
    .replace(/^-|-$/g, "");
}

/** Every name a session answers to. */
export const identifiers = (s: SessionRef): string[] =>
  [s.id, s.alias, s.session_name, s.template, s.agent_name].filter((x): x is string => !!x);

/** The name a session is shown by. */
export const labelOf = (s: SessionRef): string => s.alias || s.template || s.id;

/** The outcome of resolving a spoken or typed session name. */
export type Resolution =
  | { kind: "one"; hit: SessionRef }
  | { kind: "many"; hits: SessionRef[] }
  | { kind: "none"; query: string }
  | { kind: "bad"; query: string }
  | { kind: "nodefault" }
  | { kind: "incomplete"; query: string };

/** Resolve a query against a complete session list. */
export function resolveIn(items: SessionRef[], rawQuery: string): Resolution {
  const q = rawQuery.trim();
  if (!QUERY.test(q)) return { kind: "bad", query: q.slice(0, 40) };
  const key = normalize(q);
  if (!key) return { kind: "none", query: q };
  const keys = items.map((s) => ({ s, ks: identifiers(s).map(normalize).filter(Boolean) }));
  const tiers: ((k: string) => boolean)[] = [(k) => k === key];
  if (key.length >= MIN_PARTIAL) {
    tiers.push(
      (k) => k.startsWith(key),
      (k) => k.endsWith(key),
      (k) => k.includes(key),
    );
  }
  for (const test of tiers) {
    const hits = keys.filter((x) => x.ks.some(test)).map((x) => x.s);
    const uniq = [...new Map(hits.map((h) => [h.id, h])).values()];
    if (uniq.length === 1) return { kind: "one", hit: uniq[0] };
    if (uniq.length > 1) return { kind: "many", hits: uniq };
  }
  return { kind: "none", query: q };
}

interface ListBodies {
  "/sessions": CityGetResponse<"/sessions">;
  "/events": CityGetResponse<"/events">;
  "/beads": CityGetResponse<"/beads">;
  "/mail": CityGetResponse<"/mail">;
}

interface ListQueries {
  "/sessions": CityGetQuery<"/sessions">;
  "/events": CityGetQuery<"/events">;
  "/beads": CityGetQuery<"/beads">;
  "/mail": CityGetQuery<"/mail">;
}

/** Paged list routes the tools read. */
export type ListRoute = keyof ListBodies;

/** One item of a paged list route. */
export type ListItem<P extends ListRoute> = NonNullable<ListBodies[P]["items"]>[number];

/** Filters of a paged list route; listPages sets cursor and limit itself. */
export type ListFilter<P extends ListRoute> = Omit<ListQueries[P], "cursor" | "limit">;

/** A list read across pages, with what the API said about completeness passed through. */
export interface Page<T> {
  items: T[];
  total: number;
  total_known: boolean;
  partial: boolean;
  partial_errors: string[];
  next_cursor?: string;
  truncated: boolean;
}

/** Read limits for listPages. */
export interface ListOpts {
  maxPages?: number;
  perPage?: number;
  readBudgetMs?: () => number;
  signal?: AbortSignal;
}

/** Read a paged list, never reporting a silently truncated count. */
export async function listPages<P extends ListRoute>(
  gc: GcClient,
  path: P,
  query: ListFilter<P> = {} as ListFilter<P>,
  o: ListOpts = {},
): Promise<Page<ListItem<P>>> {
  const maxPages = o.maxPages ?? 5;
  const items: ListItem<P>[] = [];
  let cursor: string | undefined;
  let reportedTotal: number | undefined;
  let partial = false;
  const errors: string[] = [];
  for (let i = 0; i < maxPages; i++) {
    const page = await getPage(
      gc,
      path,
      { ...query, limit: specPageSize(path, o.perPage ?? 200), cursor },
      o,
    );
    items.push(...((page.items ?? []) as ListItem<P>[]));
    reportedTotal = page.total;
    if (page.partial) {
      partial = true;
      errors.push(...(page.partial_errors ?? []).map(String));
    }
    cursor = page.next_cursor || undefined;
    if (!cursor) break;
  }
  const hasLargerTotal = reportedTotal !== undefined && reportedTotal > items.length;
  // Some filtered endpoints (GET /events?since=...) report a per-page count in
  // `total` rather than a collection total. Never report a total smaller than
  // the items already fetched, and say total_known: false when more pages exist
  // without an authoritative larger total.
  return {
    items,
    total: hasLargerTotal ? reportedTotal! : items.length,
    total_known: !cursor || hasLargerTotal,
    partial,
    partial_errors: errors.slice(0, 5),
    next_cursor: cursor,
    truncated: !!cursor || hasLargerTotal,
  };
}

interface ListBody {
  items?: unknown[] | null;
  total: number;
  next_cursor?: string;
  partial?: boolean;
  partial_errors?: (string | null)[] | null;
}

function getPage(gc: GcClient, path: ListRoute, query: object, o: ListOpts): Promise<ListBody> {
  const limits = { timeoutMs: o.readBudgetMs?.(), signal: o.signal };
  // One typed call per route: the route literal selects the query and response
  // types from the generated spec.
  switch (path) {
    case "/sessions":
      return gc.get("/sessions", { ...limits, query: query as ListQueries["/sessions"] });
    case "/events":
      return gc.get("/events", { ...limits, query: query as ListQueries["/events"] });
    case "/beads":
      return gc.get("/beads", { ...limits, query: query as ListQueries["/beads"] });
    case "/mail":
      return gc.get("/mail", { ...limits, query: query as ListQueries["/mail"] });
  }
}

/** Resolve against the live session list. An empty query means the configured default session. */
export async function resolveSession(
  gc: GcClient,
  query: string | undefined,
  defaultSession?: string,
  o: ListOpts = {},
): Promise<Resolution> {
  const q = (query ?? "").trim() || (defaultSession ?? "").trim();
  if (!q) return { kind: "nodefault" };
  // Checked before any call: an unsafe name never leaves the process.
  if (!QUERY.test(q)) return { kind: "bad", query: q.slice(0, 40) };
  // Every page (up to 1000 sessions), not just the first 200.
  const r = await listPages(gc, "/sessions", {}, { ...o, maxPages: 5, perPage: 200 });
  if (r.partial || r.truncated) return { kind: "incomplete", query: q };
  return resolveIn(r.items, q);
}

/** The short question asked when more than one session fits. */
export function disambiguation(hits: SessionRef[]): string {
  const names = hits.slice(0, 4).map((h) => speakName(clip(labelOf(h), 40)));
  const more = hits.length > 4 ? ` and ${hits.length - 4} more` : "";
  const list =
    names.length > 1 ? `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}` : names[0];
  return `I found ${list}${more}, which one?`;
}

const UUID = /\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b/i;
const WISP = /\b[a-z0-9]+-wisp-[a-z0-9]+\b/i;
const ID_TOKEN = /\b(?:gc[a-z0-9]{0,3}|[a-z]{2,4})-(?=[a-z0-9]*\d)[a-z0-9]{4,12}\b/i;
const looksLikeId = (s: string) => UUID.test(s) || WISP.test(s) || ID_TOKEN.test(s);

/** "rig/alpha" is said "rig alpha"; a session with no name of its own is never announced by its id. */
export function spokenName(s: SessionRef): string {
  const label = String(s.alias || s.template || s.agent_name || "")
    .replace(/[0-9a-f]{10,}/gi, "")
    .trim();
  if (!label || looksLikeId(label)) return "an unnamed agent";
  return clip(
    label
      .replace(/[/_.-]+/g, " ")
      .replace(/\s+/g, " ")
      .trim(),
    40,
  );
}

// Read-only transport to the Gas City supervisor's loopback HTTP API.
//
// Every built-in call goes through GcClient.get, which is generic over the
// `paths` type generated from internal/api/openapi.json: the route template,
// its path parameters, its query parameters and its 200 application/json body
// are all checked at compile time, so a spec change that breaks a tool breaks
// the build. Only GET is ever sent, only to loopback, never following redirects,
// with a deadline and a byte cap on the body.
import type { paths } from "./api-types.js";

type CityPrefix = "/v0/city/{cityName}";
type StripCityPrefix<S extends string> = S extends `${CityPrefix}${infer Rest}` ? Rest : never;

/** Every city-scoped GET route template declared in internal/api/openapi.json. */
export type CityGetPath = {
  [P in keyof paths]: paths[P] extends { get: object } ? StripCityPrefix<P & string> : never;
}[keyof paths];

type CityGetOp<P extends CityGetPath> = paths[`${CityPrefix}${P}` & keyof paths]["get"];

type PathParams<P extends CityGetPath> =
  CityGetOp<P> extends { parameters: { path: infer T } } ? Omit<T, "cityName"> : never;

/** Path parameters of a city GET route, without cityName (the client supplies it). */
export type CityGetParams<P extends CityGetPath> = [keyof PathParams<P>] extends [never]
  ? undefined
  : PathParams<P>;

/** Query parameters of a city GET route. */
export type CityGetQuery<P extends CityGetPath> =
  CityGetOp<P> extends { parameters: { query?: infer Q } } ? NonNullable<Q> : never;

/** The 200 application/json body of a city GET route. */
export type CityGetResponse<P extends CityGetPath> =
  CityGetOp<P> extends { responses: { 200: { content: { "application/json": infer R } } } }
    ? R
    : never;

/** Per-call limits, shared by every request. */
export interface CallLimits {
  timeoutMs?: number;
  maxBytes?: number;
  signal?: AbortSignal;
}

/** Options for one typed GET call. */
export type GetOptions<P extends CityGetPath> = CallLimits & {
  query?: CityGetQuery<P>;
} & (CityGetParams<P> extends undefined ? { params?: undefined } : { params: CityGetParams<P> });

type GetArgs<P extends CityGetPath> =
  CityGetParams<P> extends undefined ? [opts?: GetOptions<P>] : [opts: GetOptions<P>];

/** Query values accepted on the wire. */
export type QueryValue = string | number | boolean | readonly string[] | undefined;

/** What went wrong, split so a caller is told the truth. */
export type GcErrorKind = "not_found" | "too_large" | "timeout" | "unavailable" | "refused";

/** A failed supervisor call. `status` is 0 when no HTTP response was received. */
export class GcError extends Error {
  readonly kind: GcErrorKind;
  readonly status: number;

  constructor(status: number, message: string, kind?: GcErrorKind) {
    super(message);
    this.status = status;
    this.kind = kind ?? kindForStatus(status);
  }
}

function kindForStatus(status: number): GcErrorKind {
  if (status === 404) return "not_found";
  if (status === 413) return "too_large";
  if (status === 0 || status >= 500) return "unavailable";
  return "refused";
}

/** Connection settings for the supervisor API. */
export interface SupervisorOpts {
  /** Base URL of the supervisor, e.g. http://127.0.0.1:8372. Must be loopback. */
  baseUrl: string;
  timeoutMs?: number;
  maxBytes?: number;
  /** Tests inject this; the loopback check still applies. */
  fetchImpl?: typeof fetch;
}

/** Connection settings for one city. */
export interface GcClientOpts extends SupervisorOpts {
  city: string;
}

/** A transcript segment can be large: it is read with a higher cap. */
export const TRANSCRIPT_MAX_BYTES = 8_000_000;
const DEFAULT_MAX_BYTES = 2_000_000;
const DEFAULT_TIMEOUT_MS = 8_000;
const LOOPBACK = new Set(["127.0.0.1", "localhost", "[::1]"]);

/** Throws unless the URL's host is loopback. Call before any request is made. */
export function assertLoopback(baseUrl: string): URL {
  let url: URL;
  try {
    url = new URL(baseUrl);
  } catch {
    throw new Error(`GC_MCP_API_URL is not a URL: ${JSON.stringify(baseUrl)}`);
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") {
    throw new Error(`gc-mcp only talks to an http(s) supervisor, refusing ${url.protocol}`);
  }
  if (url.username || url.password) {
    throw new Error("gc-mcp refuses a supervisor URL that carries credentials");
  }
  if (!LOOPBACK.has(url.hostname)) {
    throw new Error(`gc-mcp only talks to a loopback supervisor, refusing ${url.hostname}`);
  }
  return url;
}

/** The supervisor's city list (GET /v0/cities). */
export type CitiesResponse =
  paths["/v0/cities"]["get"]["responses"][200]["content"]["application/json"];

/** GET /v0/cities through the same bounded transport as every city call. */
export async function listCities(o: SupervisorOpts): Promise<CitiesResponse> {
  const base = assertLoopback(o.baseUrl).href.replace(/\/$/, "");
  return (await boundedGet(o, `${base}/v0/cities`, { timeoutMs: 5_000 })) as CitiesResponse;
}

/** Read-only client for one city. */
export class GcClient {
  private readonly base: string;

  constructor(private readonly o: GcClientOpts) {
    this.base = assertLoopback(o.baseUrl).href.replace(/\/$/, "");
  }

  /** The city this client reads. */
  get city(): string {
    return this.o.city;
  }

  /** Typed GET of a city route declared in internal/api/openapi.json. */
  async get<P extends CityGetPath>(path: P, ...args: GetArgs<P>): Promise<CityGetResponse<P>> {
    const opts = args[0] as
      | (CallLimits & { params?: Record<string, string>; query?: Record<string, QueryValue> })
      | undefined;
    return (await this.fetchRoute(path, opts?.params, opts?.query, opts)) as CityGetResponse<P>;
  }

  /**
   * GET of a route chosen at run time from the reviewed read catalog
   * (src/read-catalog.ts, itself checked against internal/api/openapi.json).
   * The body's shape is not known statically, so it is returned as unknown.
   */
  async getCatalogRoute(
    template: string,
    params: Record<string, string>,
    query: Record<string, QueryValue>,
    limits: CallLimits = {},
  ): Promise<unknown> {
    return this.fetchRoute(template, params, query, limits);
  }

  private fetchRoute(
    template: string,
    params: Record<string, string> | undefined,
    query: Record<string, QueryValue> | undefined,
    limits: CallLimits | undefined,
  ): Promise<unknown> {
    let path = template;
    for (const [k, v] of Object.entries(params ?? {})) {
      path = path.replace(`{${k}}`, encodeURIComponent(v));
    }
    if (/[{}]/.test(path)) throw new Error(`unfilled path parameter in ${template}`);
    const u = new URL(`${this.base}/v0/city/${encodeURIComponent(this.o.city)}${path}`);
    for (const [k, v] of Object.entries(query ?? {})) {
      if (v === undefined) continue;
      if (Array.isArray(v)) for (const item of v) u.searchParams.append(k, String(item));
      else u.searchParams.set(k, String(v));
    }
    return boundedGet(this.o, u.href, limits ?? {});
  }
}

async function boundedGet(o: SupervisorOpts, url: string, limits: CallLimits): Promise<unknown> {
  const f = o.fetchImpl ?? fetch;
  const max = limits.maxBytes ?? o.maxBytes ?? DEFAULT_MAX_BYTES;
  const ctl = new AbortController();
  const abort = () => ctl.abort();
  limits.signal?.addEventListener("abort", abort, { once: true });
  if (limits.signal?.aborted) ctl.abort();
  const timer = setTimeout(abort, limits.timeoutMs ?? o.timeoutMs ?? DEFAULT_TIMEOUT_MS);
  try {
    // redirect: "error": a loopback API has no business redirecting us anywhere.
    const res = await f(url, {
      method: "GET",
      headers: { accept: "application/json" },
      signal: ctl.signal,
      redirect: "error",
    });
    if (Number(res.headers.get("content-length") ?? 0) > max) {
      ctl.abort();
      void res.body?.cancel().catch(() => {});
      throw new GcError(0, "response too large", "too_large");
    }
    const text = await readCapped(res, ctl, max);
    if (!res.ok) throw new GcError(res.status, problemDetail(text) ?? res.statusText);
    return JSON.parse(text);
  } catch (e) {
    if (e instanceof GcError) throw e;
    const err = e as Error;
    if (err.name === "AbortError") throw new GcError(0, "timed out", "timeout");
    throw new GcError(0, err.message, "unavailable");
  } finally {
    clearTimeout(timer);
    limits.signal?.removeEventListener("abort", abort);
  }
}

// Bound the actual UTF-8 bytes read, chunked responses included. A stalled
// body obeys the same deadline and cancellation as the request.
async function readCapped(res: Response, ctl: AbortController, max: number): Promise<string> {
  const reader = res.body?.getReader();
  if (!reader) return "";
  const decoder = new TextDecoder();
  const cancelBody = () => void reader.cancel().catch(() => {});
  ctl.signal.addEventListener("abort", cancelBody, { once: true });
  if (ctl.signal.aborted) cancelBody();
  let text = "";
  let received = 0;
  try {
    for (;;) {
      if (ctl.signal.aborted) throw new DOMException("aborted", "AbortError");
      const { done, value } = await reader.read();
      if (ctl.signal.aborted) throw new DOMException("aborted", "AbortError");
      if (done) break;
      received += value.byteLength;
      if (received > max) {
        ctl.abort();
        throw new GcError(0, "response too large", "too_large");
      }
      text += decoder.decode(value, { stream: true });
    }
    return text + decoder.decode();
  } finally {
    ctl.signal.removeEventListener("abort", cancelBody);
    reader.releaseLock();
  }
}

function problemDetail(text: string): string | undefined {
  try {
    const body: unknown = JSON.parse(text);
    if (body && typeof body === "object" && "detail" in body && typeof body.detail === "string") {
      return body.detail;
    }
  } catch {
    // Not JSON: fall back to the status text.
  }
  return undefined;
}

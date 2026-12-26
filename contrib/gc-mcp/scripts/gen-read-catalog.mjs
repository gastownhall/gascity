// Generate src/read-catalog.ts, the operations gc_api_read may call, from
// internal/api/openapi.json and the reviewed decisions in read-catalog.review.json.
//
// Only operations listed under `allow` enter READ_CATALOG: a GET route added
// upstream is never exposed until someone reviews it. SPEC_PARAMS carries the
// parameter schemas of every city GET route, so the built-in tools take their
// API-facing input schemas from the spec instead of copying them; it exposes
// nothing by itself.
//
// With --check nothing is written; the script fails when any city-scoped GET
// operation is in neither `allow` nor `exclude`, or when either list names an
// operation the spec no longer has, and says exactly what to run.
//
// --allow ID, --exclude ID REASON and --remove ID record one review decision in
// read-catalog.review.json and write nothing else.
//
// Usage: node scripts/gen-read-catalog.mjs [--check] [--spec F] [--review F] [--out F]
//        node scripts/gen-read-catalog.mjs --allow ID | --exclude ID REASON | --remove ID
import fs from "node:fs";
import path from "node:path";

const args = process.argv.slice(2);
const flag = (name, fallback) => {
  const i = args.indexOf(name);
  return i >= 0 && i + 1 < args.length ? args[i + 1] : fallback;
};
const here = path.dirname(new URL(import.meta.url).pathname);
const specPath = flag("--spec", path.join(here, "../../../internal/api/openapi.json"));
const reviewPath = flag("--review", path.join(here, "../read-catalog.review.json"));
const outPath = flag("--out", path.join(here, "../src/read-catalog.ts"));
const check = args.includes("--check");
const SCRIPT = "contrib/gc-mcp/scripts/gen-read-catalog.mjs";
const REVIEW_FILE = "contrib/gc-mcp/read-catalog.review.json";
const CHECK_TARGET = "bazel test //contrib/gc-mcp:read_catalog_review_test";

const CITY_PREFIX = "/v0/city/{cityName}";
const SCHEMA_KEYS = ["type", "enum", "minimum", "maximum", "items", "description"];

const spec = JSON.parse(fs.readFileSync(specPath, "utf8"));
const review = JSON.parse(fs.readFileSync(reviewPath, "utf8"));
review.allow ??= [];
review.exclude ??= {};
if (!Array.isArray(review.allow) || !review.allow.every((x) => typeof x === "string")) {
  fail(`${REVIEW_FILE}: \`allow\` must be an array of operationIds`);
}
const pick = (schema) =>
  Object.fromEntries(Object.entries(schema ?? {}).filter(([k]) => SCHEMA_KEYS.includes(k)));

const operations = new Map();
for (const [full, item] of Object.entries(spec.paths ?? {})) {
  if (!full.startsWith(`${CITY_PREFIX}/`) || !item.get) continue;
  const op = item.get;
  operations.set(op.operationId, {
    operation: op.operationId,
    path: full.slice(CITY_PREFIX.length),
    summary: blurb(op),
    params: (op.parameters ?? [])
      .filter((p) => p.name !== "cityName" && (p.in === "path" || p.in === "query"))
      .map((p) => ({
        name: p.name,
        in: p.in,
        required: !!p.required,
        schema: { ...pick(p.schema), items: p.schema?.items ? pick(p.schema.items) : undefined },
      })),
  });
}

const decision = ["--allow", "--exclude", "--remove"].find((f) => args.includes(f));
if (decision) {
  const id = flag(decision);
  if (!id || id.startsWith("--")) fail(`usage: node ${SCRIPT} ${decision} <operationId>`);
  delete review.exclude[id];
  review.allow = review.allow.filter((x) => x !== id);
  if (decision === "--remove") {
    if (operations.has(id)) fail(`${id} is still in the spec; use --allow or --exclude instead`);
  } else if (!operations.has(id)) {
    fail(`${id} is not a city GET operation in ${specPath}`);
  } else if (decision === "--allow") {
    review.allow.push(id);
  } else {
    const reason = args[args.indexOf(decision) + 2];
    if (!reason || reason.startsWith("--")) {
      fail(`usage: node ${SCRIPT} --exclude ${id} "<why gc_api_read must not call it>"`);
    }
    review.exclude[id] = reason;
  }
  review.allow = [...new Set(review.allow)].sort();
  review.exclude = Object.fromEntries(
    Object.entries(review.exclude).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)),
  );
  fs.writeFileSync(reviewPath, `${JSON.stringify(review, null, 2)}\n`);
  console.log(
    `${REVIEW_FILE}: ${id} ${decision === "--allow" ? "allowed" : decision === "--exclude" ? "excluded" : "removed"}`,
  );
  process.exit(0);
}

const allow = review.allow;
const exclude = Object.keys(review.exclude);
if (allow.join("\n") !== [...new Set(allow)].sort().join("\n")) {
  fail(`${REVIEW_FILE}: \`allow\` must be sorted and free of duplicates`);
}
const both = allow.filter((id) => exclude.includes(id));
if (both.length) fail(`${REVIEW_FILE} lists ${both.join(", ")} as both allowed and excluded`);

const reviewed = new Set([...allow, ...exclude]);
const unreviewed = [...operations.keys()].filter((id) => !reviewed.has(id)).sort();
const stale = [...reviewed].filter((id) => !operations.has(id)).sort();

if (check) {
  const problems = [];
  if (unreviewed.length) {
    const rows = unreviewed.map((id) => {
      const op = operations.get(id);
      return `    ${id}\n      GET ${CITY_PREFIX}${op.path}${op.summary ? ` (${op.summary})` : ""}`;
    });
    problems.push(
      [
        `${plural(unreviewed.length, "city GET operation")} in internal/api/openapi.json ` +
          `${unreviewed.length === 1 ? "has" : "have"} not been reviewed for gc-mcp:`,
        ...rows,
        "",
        "  gc-mcp (contrib/gc-mcp) is an MCP server whose gc_api_read tool may call reviewed",
        "  city GET routes, and nothing else. Nothing new is exposed until you choose; pick one",
        "  line per operation and run it from the repository root:",
        "",
        ...unreviewed.flatMap((id) => [
          `    node ${SCRIPT} --allow ${id}`,
          `    node ${SCRIPT} --exclude ${id} "<reason>"`,
        ]),
        "",
        "  --allow:   read-only, bounded city data that is safe to hand to an MCP client.",
        "  --exclude: anything else (config, credentials, streams, unbounded or blocking reads);",
        "             the reason is kept in the file for the next reviewer.",
        `  Either edits ${REVIEW_FILE}; commit it with your API change.`,
      ].join("\n"),
    );
  }
  if (stale.length) {
    problems.push(
      [
        `${REVIEW_FILE} names ${plural(stale.length, "operation")} the spec no longer has:`,
        ...stale.map((id) => `    node ${SCRIPT} --remove ${id}`),
      ].join("\n"),
    );
  }
  if (problems.length) fail(`${problems.join("\n\n")}\n\nThen re-run: ${CHECK_TARGET}`);
  console.log(`read catalog: ${allow.length} allowed, ${exclude.length} excluded, all reviewed`);
  process.exit(0);
}

const strip = ({ summary: _summary, ...entry }) => entry;
const entries = allow.filter((id) => operations.has(id)).map((id) => strip(operations.get(id)));
const specParams = Object.fromEntries(
  [...operations.values()]
    .sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0))
    .map((op) => [op.path, op.params]),
);
const out = `// Generated by scripts/gen-read-catalog.mjs from internal/api/openapi.json and
// read-catalog.review.json. Do not edit.
import type { operations } from "./api-types.js";

/** The parts of a parameter schema gc_api_read validates against. */
export interface CatalogParamSchema {
  readonly type?: string | readonly string[];
  readonly enum?: readonly unknown[];
  readonly minimum?: number;
  readonly maximum?: number;
  readonly items?: CatalogParamSchema;
  readonly description?: string;
}

/** One path or query parameter of a catalog operation. */
export interface CatalogParam {
  readonly name: string;
  readonly in: "path" | "query";
  readonly required: boolean;
  readonly schema: CatalogParamSchema;
}

/** One reviewed city GET operation. */
export interface CatalogEntry {
  readonly operation: keyof operations;
  readonly path: string;
  readonly params: readonly CatalogParam[];
}

export const READ_CATALOG: readonly CatalogEntry[] = ${JSON.stringify(entries, null, 2)};

/**
 * The path and query parameters of every city GET route, keyed by the route
 * template without /v0/city/{cityName}. Schemas only: what gc_api_read may call
 * is READ_CATALOG.
 */
export const SPEC_PARAMS: Readonly<Record<string, readonly CatalogParam[]>> = ${JSON.stringify(specParams, null, 2)};
`;
fs.mkdirSync(path.dirname(outPath), { recursive: true });
fs.writeFileSync(outPath, out);

function blurb(op) {
  const first = (op.description ?? "").split(/(?<=\.)\s/)[0].trim() || op.summary || "";
  return first.length > 100 ? `${first.slice(0, 99)}…` : first;
}

function plural(n, word) {
  return `${n} ${word}${n === 1 ? "" : "s"}`;
}

function fail(message) {
  console.error(message);
  process.exit(1);
}

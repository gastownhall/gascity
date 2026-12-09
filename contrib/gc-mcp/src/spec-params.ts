// Tool inputs that are handed straight to a supervisor query parameter take
// their schema from internal/api/openapi.json (via the generated SPEC_PARAMS)
// instead of copying it, so a changed description, enum or limit in the API
// reaches the MCP client on the next build. The route and parameter names are
// type-checked against the generated `paths` type.
import { z } from "zod";
import type { CityGetPath, CityGetQuery } from "./gc-client.js";
import { SPEC_PARAMS, type CatalogParam } from "./read-catalog.js";

/** A query parameter name of a city GET route, as the spec declares it. */
export type QueryName<P extends CityGetPath> = keyof CityGetQuery<P> & string;

/** The spec's declaration of one query parameter of a city GET route. */
export function specParam<P extends CityGetPath>(route: P, name: QueryName<P>): CatalogParam {
  const found = SPEC_PARAMS[route]?.find((p) => p.in === "query" && p.name === name);
  if (!found) throw new Error(`internal/api/openapi.json has no query parameter ${route}?${name}`);
  return found;
}

/**
 * A tool input for a string query parameter: the spec's enum when it has one,
 * otherwise a string of at most maxLength characters, described as the spec
 * describes it.
 */
export function specString<P extends CityGetPath>(
  route: P,
  name: QueryName<P>,
  maxLength: number,
): z.ZodType<string> {
  const { schema } = specParam(route, name);
  const values = (schema.enum ?? []).filter((v): v is string => typeof v === "string");
  const base = values.length
    ? z.enum(values as [string, ...string[]])
    : z.string().min(1).max(maxLength);
  return schema.description ? base.describe(schema.description) : base;
}

/** A page size no larger than the spec's maximum for the route's `limit`. */
export function specPageSize<P extends CityGetPath>(route: P, wanted: number): number {
  const p = SPEC_PARAMS[route]?.find((x) => x.in === "query" && x.name === "limit");
  const max = p?.schema.maximum;
  return max !== undefined && max > 0 ? Math.min(wanted, max) : wanted;
}

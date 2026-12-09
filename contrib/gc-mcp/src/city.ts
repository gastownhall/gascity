// Which city this server reads: never a hard-coded name. GC_MCP_CITY if set;
// otherwise the supervisor's city list (GET /v0/cities), and only when it has
// exactly one city. With several, the operator must say which.
import { assertLoopback, listCities, type SupervisorOpts } from "./gc-client.js";

/** Resolve the city name. The supervisor URL is checked before anything is sent. */
export async function resolveCity(o: SupervisorOpts, envCity?: string): Promise<string> {
  assertLoopback(o.baseUrl);
  const set = (envCity ?? "").trim();
  if (set) return set;
  let names: string[];
  try {
    names = ((await listCities(o)).items ?? []).map((c) => c.name).filter(Boolean);
  } catch (e) {
    throw new Error(
      `GC_MCP_CITY is not set and the supervisor's city list could not be read (${(e as Error).message}); set GC_MCP_CITY`,
    );
  }
  if (names.length === 1) return names[0];
  throw new Error(
    names.length
      ? `GC_MCP_CITY is not set and the supervisor runs ${names.length} cities (${names.join(", ")}); set GC_MCP_CITY to one of them`
      : "GC_MCP_CITY is not set and the supervisor lists no cities",
  );
}

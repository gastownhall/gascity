// Local entry point: an MCP server on stdin/stdout for a client on the same
// machine (Claude Code, Claude Desktop, any stdio MCP client). No network
// listener and no authentication: whoever can start this process can already
// reach the loopback supervisor API it reads. Logs go to stderr; stdout carries
// only MCP messages.
import { StdioServerTransport } from "@modelcontextprotocol/sdk/server/stdio.js";
import { createDeps, loadCoreConfig } from "./config.js";
import { createMcpServer } from "./server.js";

async function main(): Promise<void> {
  const deps = await createDeps(loadCoreConfig(process.env));
  const server = createMcpServer(deps);
  await server.connect(new StdioServerTransport());
  console.error(`gc-mcp: city ${deps.gc.city}; serving on stdio`);
}

main().catch((e: unknown) => {
  console.error(`gc-mcp: ${(e as Error).message}`);
  process.exit(2);
});

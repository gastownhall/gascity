// Local entry point: an MCP server on stdin/stdout for a client on the same
// machine (Claude Code, Claude Desktop, any stdio MCP client). No network
// listener and no authentication: whoever can start this process can already
// reach the loopback supervisor API it reads. Logs go to stderr; stdout carries
// only MCP messages.
import { serveStdio } from "@modelcontextprotocol/server/stdio";
import { createDeps, loadCoreConfig } from "./config.js";
import { createMcpServer } from "./server.js";

async function main(): Promise<void> {
  const deps = await createDeps(loadCoreConfig(process.env));
  // serveStdio picks the protocol era from the client's opening message: an
  // `initialize` (2025-11-25) or `server/discover` (2026-07-28). One server from
  // the factory then serves that connection.
  serveStdio(() => createMcpServer(deps));
  console.error(`gc-mcp: city ${deps.gc.city}; serving on stdio`);
}

main().catch((e: unknown) => {
  console.error(`gc-mcp: ${(e as Error).message}`);
  process.exit(2);
});

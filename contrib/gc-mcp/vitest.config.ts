import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    include: ["test/**/*.test.ts"],
    // The stdio test spawns the built entry point; keep files sequential so
    // timing-sensitive tests do not compete for the event loop.
    fileParallelism: false,
  },
});

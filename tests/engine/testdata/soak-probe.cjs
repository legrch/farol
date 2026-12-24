// What the MCP process of a long run holds, on SIGUSR2. Loaded by the test
// before the bundle, with --expose-gc.
const fs = require("node:fs");
const process = require("node:process");

const directory = process.env.FAROL_SOAK_PROBE;
process.on("SIGUSR2", () => {
  global.gc();
  global.gc();
  const used = process.memoryUsage();
  const target = `${directory}/mcp-${process.pid}.json`;
  fs.writeFileSync(
    `${target}.tmp`,
    JSON.stringify({
      heap: used.heapUsed,
      external: used.external,
      handles: process.getActiveResourcesInfo().length,
    }),
  );
  fs.renameSync(`${target}.tmp`, target);
});

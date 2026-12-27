// The MCP command a connector was configured with, for a peer that runs it as the
// tunnel client does. It has to be this artifact's own engine.
import assert from "node:assert/strict";
import fs from "node:fs/promises";

export async function configuredMcp(line, engine) {
  const words =
    /^'([^']+)' 'computer-mcp' '--launch-contract' '([^']+)'$/u.exec(line);
  assert.ok(words, "MCP_COMMAND_UNRECOGNIZED");
  const [, command, launchFile] = words;
  assert.equal(
    await fs.realpath(command),
    await fs.realpath(engine),
    "MCP_COMMAND_OF_ANOTHER_ENGINE",
  );
  return {
    command,
    args: ["computer-mcp", "--launch-contract", launchFile],
    launchFile,
  };
}

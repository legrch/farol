// The MCP command a connector was configured with, for a peer that runs it as the
// tunnel client does. It has to be this artifact's own engine.
import assert from "node:assert/strict";
import fs from "node:fs/promises";

const OPTION = "--mcp-command";

/** The whole value of the option in one call of the client, if it was given. */
export function configuredLine(argv) {
  const at = argv.indexOf(OPTION);
  if (at === -1) return undefined;
  assert.equal(at, argv.lastIndexOf(OPTION), "MCP_COMMAND_REPEATED");
  assert.ok(argv[at + 1], "MCP_COMMAND_MISSING");
  return argv[at + 1];
}

/**
 * The words of a line in the engine's own quoting: each in single quotes, with
 * an apostrophe as '\'' and one space between two words.
 */
export function mcpWords(line) {
  const word = String.raw`'(?:[^']|'\\'')*'`;
  assert.match(
    line,
    new RegExp(`^${word}(?: ${word})*$`, "u"),
    "MCP_COMMAND_UNRECOGNIZED",
  );
  return line
    .match(new RegExp(word, "gu"))
    .map((quoted) => quoted.slice(1, -1).replaceAll(String.raw`'\''`, "'"));
}

export async function configuredMcp(line, engine) {
  const words = mcpWords(line);
  assert.equal(words.length, 4, "MCP_COMMAND_UNRECOGNIZED");
  const [command, ...args] = words;
  assert.deepEqual(args.slice(0, 2), ["computer-mcp", "--launch-contract"]);
  assert.equal(
    await fs.realpath(command),
    await fs.realpath(engine),
    "MCP_COMMAND_OF_ANOTHER_ENGINE",
  );
  return { command, args, launchFile: args[2] };
}

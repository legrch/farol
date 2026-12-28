// Bundles the JavaScript Computer MCP server for the transcripts that
// mcp_test.go records: `node bundle.mjs <outfile>` from the repository root.
//
// Everything of the server's shell is the shipped source: main, entry, lines,
// member, the call gate of mcp/call/gate.ts, the SDK and the socket client. Only
// the tools are replaced, by two synthetic ones that go through the same gate,
// and what belongs to the tools beside them is left out: the words of an
// answer and the operations log.
import { readFile } from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import { build } from "esbuild";

const outfile = process.argv[2];
if (!outfile) throw new Error("usage: node bundle.mjs <outfile>");

const tools = `
  server._registeredTools = {};
  const engine = bridge.client;
  const fixture = { source: "ChatGPT", target: {} };
  server.registerTool(
    "fixture_read",
    {
      title: "Read a fixture",
      description: "Reads <one> & changes nothing.",
      inputSchema: z.strictObject({ text: z.string() }),
      annotations,
    },
    async (input, ctx) =>
      run({ ...fixture, kind: "fixture_read" }, ctx.mcpReq.signal, (call) =>
        engine.request("computer.workspace.list", input, { id: call.requestId }),
      ),
  );
  server.registerTool(
    "fixture_effect",
    {
      title: "Have an effect",
      description: "Has one effect.",
      inputSchema: z.strictObject({ operationId: IdentifierSchema, text: z.string() }),
      annotations: { ...annotations, readOnlyHint: false },
    },
    async ({ operationId, ...input }, ctx) =>
      run(
        { ...fixture, kind: "fixture_effect" },
        ctx.mcpReq.signal,
        (call) => engine.request("computer.workspace.write", input, { id: call.requestId, operationId }),
        operationId,
        undefined,
        true,
      ),
  );
  return server;
}
`;

// What the two tools name and the server's own source does not import.
const imports = `
import { z } from "zod";
import { annotations, IdentifierSchema } from "./answer/inputs.ts";
`;

/** Replaces one piece of a source, which must be there once. */
function replaced(text, from, to) {
  if (text.split(from).length !== 2) throw new Error(`not once: ${from}`);
  return text.replace(from, () => to);
}

const fixtures = {
  name: "fixtures",
  setup(bundle) {
    bundle.onLoad(
      { filter: /desktop\/mcp\/server\.ts$/ },
      async ({ path: file }) => ({
        contents:
          imports +
          replaced(
            await readFile(file, "utf8"),
            "\n  return server;\n}\n",
            tools,
          ),
        loader: "ts",
      }),
    );
    bundle.onLoad({ filter: /mcp\/answer\/partial\.ts$/ }, () => ({
      contents: `export const explainAnswer = (_tool, answer, { resent }) =>
        answer.status === "ok" ? answer : { ...answer, resent };`,
      loader: "js",
    }));
    bundle.onLoad({ filter: /operations\/store\.ts$/ }, () => ({
      contents: `export class OperationsStore {
        begin() { return () => {}; }
        record() {}
        async loadWorkspaceLabels() {}
        async shutdown() { return true; }
      }`,
      loader: "js",
    }));
  },
};

await build({
  entryPoints: [path.resolve("apps/desktop/mcp/main.ts")],
  outfile,
  bundle: true,
  platform: "node",
  format: "cjs",
  plugins: [fixtures],
  logLevel: "error",
});

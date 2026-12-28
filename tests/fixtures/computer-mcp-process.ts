// The Computer MCP process of the package, for a test to speak to as ChatGPT's
// side does: bundled, over stdio, on a connector root made as the Go backend
// makes it, with a scripted engine on its socket.
import { randomBytes } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { Client } from "@modelcontextprotocol/client";
import { StdioClientTransport } from "@modelcontextprotocol/client/stdio";
import { build } from "esbuild";
import { connectorLaunchBasename } from "../../apps/desktop/mcp/engine/connector-launch.ts";
import type { ComputerConnectorBinding } from "../../apps/desktop/bridge/wire.ts";

// Linux has no /private/tmp: its shared temporary directory stands in for the
// connector's parent, in this bundle only. The application keeps "/private/tmp".
const parent = process.platform === "linux" ? "/tmp" : "/private/tmp";

export async function bundleComputerMcp() {
  const built = fs.mkdtempSync(path.join(os.tmpdir(), "farol-computer-mcp-"));
  const bundle = path.join(built, "computer-mcp.cjs");
  await build({
    entryPoints: [path.resolve("apps/desktop/mcp/main.ts")],
    outfile: bundle,
    bundle: true,
    platform: "node",
    format: "cjs",
    target: "node24",
    logLevel: "silent",
    plugins: [
      {
        name: "connector-parent",
        setup(setup) {
          setup.onLoad(
            { filter: /[\\/]mcp[\\/]engine[\\/]parent\.ts$/ },
            () => ({
              contents: `export const connectorParent = ${JSON.stringify(parent)};`,
              loader: "ts",
            }),
          );
        },
      },
    ],
  });
  return {
    bundle,
    remove: () => fs.rmSync(built, { recursive: true, force: true }),
  };
}

type Closing = (() => unknown)[];

/** One connector root and its engine; `cleanup` takes what has to be undone. */
export async function connectorRoot<Engine extends { close(): unknown }>(
  cleanup: Closing,
  serve: (
    socketPath: string,
    binding: ComputerConnectorBinding,
    token: string,
  ) => Promise<Engine>,
) {
  const root = fs.mkdtempSync(path.join(parent, "farol-mcp-test-"));
  cleanup.push(() => fs.rmSync(root, { recursive: true, force: true }));
  const socketPath = path.join(root, "computer.sock");
  const binding = {
    buildId: "build",
    profileId: "profile",
    backendGeneration: "backend",
    runtimeId: "runtime",
    connectorGeneration: "1",
  };
  const token = randomBytes(32).toString("hex");
  const engine = await serve(socketPath, binding, token);
  cleanup.push(() => engine.close());
  const launch = path.join(root, connectorLaunchBasename);
  fs.writeFileSync(
    launch,
    JSON.stringify({
      schema: "farol-go-connector/1",
      lifecycleRoot: path.join(root, "lifecycle"),
      challengeSha256: "c".repeat(64),
      opened: {
        endpoint: { binding, socketPath, token },
        execution: {
          ownerId: "owner",
          sessionId: "session",
          taskId: "task",
          taskEpoch: "1",
          participantId: "participant",
          turnId: "turn",
          generation: "1",
        },
        admissionOperationId: "admission",
      },
    }),
    { mode: 0o600 },
  );
  return { engine, launch };
}

/** One adapter process and the MCP client on its stdio. */
export async function computerMcp(
  cleanup: Closing,
  bundle: string,
  launch: string,
) {
  const transport = new StdioClientTransport({
    command: process.execPath,
    args: [bundle, "--launch-contract", launch],
    env: { PATH: "/usr/bin:/bin" },
    stderr: "pipe",
  });
  let said = "";
  transport.stderr!.on("data", (bytes) => (said += String(bytes)));
  const client = new Client({ name: "chatgpt-test", version: "1" });
  const ended = new Promise<void>((resolve) => (client.onclose = resolve));
  cleanup.push(() => client.close());
  await client.connect(transport);
  return {
    ended,
    stderr: () => said,
    close: () => client.close(),
    tools: async () => (await client.listTools()).tools,
    /** The text of an answer, which is all a refused argument gets. */
    text: async (name: string, args: Record<string, unknown>) =>
      (await client.callTool({ name, arguments: args })).content
        .map((part) => (part.type === "text" ? part.text : ""))
        .join(""),
    call: async (name: string, args: Record<string, unknown> = {}) => {
      const out = await client.callTool({ name, arguments: args });
      return out.structuredContent as {
        status: string;
        code?: string;
        message?: string;
        operationId?: string;
        data?: Record<string, unknown>;
      };
    },
  };
}
export type ComputerMcp = Awaited<ReturnType<typeof computerMcp>>;

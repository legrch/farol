// The Computer MCP process of the engine, `farol computer-mcp` as built from this
// tree, for a test to speak to as ChatGPT's side does: over stdio, on a
// connector root made as the Go backend makes it, with a scripted engine on its
// socket.
import { execFile } from "node:child_process";
import { randomBytes } from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import { Client } from "@modelcontextprotocol/client";
import { StdioClientTransport } from "@modelcontextprotocol/client/stdio";
import type { ComputerConnectorBinding } from "../../apps/desktop/engine/bridge/wire.ts";
import { connectorParent, launchName } from "../support/launch.ts";

/** The command of the server, as the tunnel client is given it. */
export type Command = readonly [program: string, ...args: string[]];

export async function buildComputerMcp() {
  const built = fs.mkdtempSync(path.join(os.tmpdir(), "farol-computer-mcp-"));
  const binary = path.join(built, "farol");
  const remove = () => fs.rmSync(built, { recursive: true, force: true });
  try {
    await promisify(execFile)(
      "go",
      ["build", "-o", binary, "./apps/engine/cmd/farol"],
      { cwd: path.resolve(import.meta.dirname, "../..") },
    );
  } catch (error) {
    remove();
    throw error;
  }
  return { command: [binary, "computer-mcp"] satisfies Command, remove };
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
  const root = fs.mkdtempSync(path.join(connectorParent, "farol-mcp-test-"));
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
  const launch = path.join(root, launchName);
  fs.writeFileSync(
    launch,
    JSON.stringify({
      schema: "farol-go-connector/1",
      lifecycleRoot: path.join(root, "lifecycle"),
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
        commands: "workspace" as const,
      },
    }),
    { mode: 0o600 },
  );
  return { engine, launch };
}

/** One adapter process and the MCP client on its stdio. */
export async function computerMcp(
  cleanup: Closing,
  server: Command,
  launch: string,
) {
  const [command, ...args] = server;
  const transport = new StdioClientTransport({
    command,
    args: [...args, "--launch-contract", launch],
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

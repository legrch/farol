// The Go command on the launch file of the removed first route. What it refuses
// of its own launch file is in apps/engine/modules/computer/infra/connector.
import { spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterAll, beforeAll, expect, it } from "vitest";
import { buildComputerMcp } from "../fixtures/computer-mcp-process.ts";

// Bounds a Computer MCP entry that keeps serving instead of refusing its start.
const ENTRY_DEADLINE_MS = 20_000;

let adapter: Awaited<ReturnType<typeof buildComputerMcp>>;
beforeAll(async () => {
  adapter = await buildComputerMcp();
}, 300_000);
afterAll(() => adapter.remove());

// The launch file of the removed TypeScript route, in the canonical bytes that
// route accepted: it admits one read of one approved folder.
function olderLaunch(workspace: string): Buffer {
  const canonical = (value: unknown): string => {
    if (Array.isArray(value)) return `[${value.map(canonical).join(",")}]`;
    if (value === null || typeof value !== "object")
      return JSON.stringify(value);
    const record = value as Record<string, unknown>;
    return `{${Object.keys(record)
      .sort()
      .map((key) => `${JSON.stringify(key)}:${canonical(record[key])}`)
      .join(",")}}`;
  };
  const folder = fs.lstatSync(workspace, { bigint: true });
  const expiresAt = Date.now() + 3_600_000;
  const capabilities = ["workspace.list", "workspace.read", "workspace.search"];
  const owner = { ownerId: "synthetic-owner" };
  const computer = { computerId: "synthetic-computer", generation: 1 };
  const limits = { capabilities, network: "none", commands: "none", expiresAt };
  return Buffer.from(
    `${canonical({
      schema: 1,
      approval: {
        ...owner,
        ...computer,
        ...limits,
        workspaces: [
          {
            workspaceId: "fixture",
            root: workspace,
            access: "read",
            rootIdentity: {
              device: String(folder.dev),
              inode: String(folder.ino),
            },
          },
        ],
      },
      admission: {
        ...owner,
        ...limits,
        authorityId: "synthetic-authority",
        sessionId: "synthetic-session",
        taskId: "synthetic-task",
        taskEpoch: 1,
        computerId: computer.computerId,
        computerGeneration: computer.generation,
        workspaces: [
          {
            workspaceId: "fixture",
            mode: "subtree",
            root: workspace,
            access: "read",
          },
        ],
      },
      delegationChain: [
        {
          participantId: "synthetic-participant",
          role: "main",
          mutationOwnership: "none",
        },
      ],
      binding: {
        participantId: "synthetic-participant",
        turnId: "synthetic-turn",
        generation: 1,
      },
    })}\n`,
  );
}

const requests = [
  {
    id: 1,
    method: "initialize",
    params: {
      protocolVersion: "2025-06-18",
      capabilities: {},
      clientInfo: { name: "synthetic-host", version: "1" },
    },
  },
  { method: "notifications/initialized" },
  {
    id: 2,
    method: "tools/call",
    params: {
      name: "computer_workspace_read",
      arguments: { workspaceId: "fixture", relativePath: "notes.txt" },
    },
  },
]
  .map((request) => `${JSON.stringify({ jsonrpc: "2.0", ...request })}\n`)
  .join("");

it("refuses to start on a launch file an older version left, and leaves it unchanged", async () => {
  const home = fs.realpathSync(
    fs.mkdtempSync(path.join(os.tmpdir(), "farol-mcp-entry-")),
  );
  try {
    const at = (...names: string[]) => path.join(home, ...names);
    fs.mkdirSync(at("launch"), { mode: 0o700 });
    fs.mkdirSync(at("workspace"), { mode: 0o700 });
    fs.writeFileSync(at("workspace", "notes.txt"), "synthetic notes\n");
    const file = at("launch", "computer-launch.json");
    const bytes = olderLaunch(at("workspace"));
    fs.writeFileSync(file, bytes, { mode: 0o600 });

    const [command, ...args] = adapter.command;
    const child = spawn(command, [...args, "--launch-contract", file], {
      env: { PATH: "/usr/bin:/bin", HOME: home },
    });
    let answered = "";
    let failure = "";
    child.stdout.setEncoding("utf8").on("data", (chunk: string) => {
      answered += chunk;
      // A served call ends the run at once; the assertions report it.
      if (answered.includes('"id":2')) child.stdin.end();
    });
    child.stderr.setEncoding("utf8").on("data", (chunk: string) => {
      failure += chunk;
    });
    child.stdin.on("error", () => undefined);
    child.stdin.write(requests);
    const deadline = setTimeout(
      () => child.kill("SIGKILL"),
      ENTRY_DEADLINE_MS,
    );
    const code = await new Promise<number | null>((resolve, reject) => {
      child.once("error", reject);
      child.once("close", resolve);
    }).finally(() => clearTimeout(deadline));

    expect({
      answered,
      launch: fs.readdirSync(at("launch")),
      code,
      failure,
    }).toEqual({
      answered: "",
      launch: ["computer-launch.json"],
      code: 1,
      failure: "Farol Computer MCP failed to start.\n",
    });
    expect(fs.readFileSync(file)).toEqual(bytes);
  } finally {
    fs.rmSync(home, { recursive: true, force: true });
  }
}, 60_000);

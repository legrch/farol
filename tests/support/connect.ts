// A connector Go starts as the owner's Connect does, over a local Node script in
// place of tunnel-client: it listens on loopback only and reaches no account.
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import net from "node:net";
import path from "node:path";
import { isDeepStrictEqual } from "node:util";

import { configuredLine } from "../e2e/lib/configured-mcp.mjs";
import { Decoder } from "../../apps/desktop/bridge/frame.ts";
import type {
  SettingsDocumentAnswer,
  ComputerConnectorConnected,
  ComputerConnectorOpened,
  Json,
} from "../../apps/desktop/bridge/wire.ts";

// Where the stand-in notes the launch file of each connector it is given.
const contracts = "launch-contracts";

export type StandIn = Readonly<{ path: string; sha256: string }>;

/**
 * Writes the stand-in, which publishes its readiness where `behaviour` calls
 * `publish()`, and answers the file that was written.
 */
export async function standIn(
  root: string,
  behaviour: string,
): Promise<StandIn> {
  const executablePath = path.join(root, "tunnel-client.cjs");
  const body =
    `#!${process.execPath}\n` +
    'const fs = require("node:fs");\n' +
    'const http = require("node:http");\n' +
    'const { spawn } = require("node:child_process");\n' +
    // The profile's set-up and check, which run before the client does.
    'if (process.argv[2] !== "run") {\n' +
    `  fs.appendFileSync(${JSON.stringify(path.join(root, contracts))}, JSON.stringify(process.argv) + "\\n");\n` +
    "  process.exit(0);\n" +
    "}\n" +
    "const option = (name) => process.argv[process.argv.indexOf(name) + 1];\n" +
    'fs.writeFileSync(option("--pid.file"), String(process.pid));\n' +
    "const publish = () => {\n" +
    '  const server = http.createServer((request, response) => response.end("ok"));\n' +
    '  server.listen(0, "127.0.0.1", () => {\n' +
    '    const file = option("--health.url-file");\n' +
    '    fs.writeFileSync(file + ".tmp", `http://127.0.0.1:${server.address().port}\\n`, { mode: 0o600 });\n' +
    '    fs.renameSync(file + ".tmp", file);\n' +
    "  });\n" +
    "};\n" +
    behaviour;
  await fs.writeFile(executablePath, body, { mode: 0o700 });
  return {
    path: executablePath,
    sha256: createHash("sha256").update(body).digest("hex"),
  };
}

/** The MCP commands the connectors of this root were configured with, in order. */
export async function mcpCommands(root: string): Promise<string[]> {
  const given = await fs
    .readFile(path.join(root, contracts), "utf8")
    .catch(() => "");
  return given
    .split("\n")
    .filter(Boolean)
    .map((line) => configuredLine(JSON.parse(line) as string[]))
    .filter((command) => command !== undefined);
}

/** The launch files the connectors of this root were started with, in order. */
export async function launchFiles(root: string): Promise<string[]> {
  return (await mcpCommands(root)).map(
    (command) => /'([^']+)'$/u.exec(command)![1]!,
  );
}

/**
 * Puts a launch file and its private directory back where Go removed them, so
 * that an adapter gets past its loader and as far as the connector's address.
 * Nothing serves that address. It refuses where anything is left there.
 */
export async function restoreLaunch(launchFile: string, bytes: Buffer) {
  const root = path.dirname(launchFile);
  const { endpoint } = (
    JSON.parse(bytes.toString("utf8")) as { opened: ComputerConnectorOpened }
  ).opened;
  const hello = { binding: endpoint.binding, token: endpoint.token };
  await fs.mkdir(root, { mode: 0o700 });
  const made = await fs.lstat(root, { bigint: true });
  await fs.writeFile(launchFile, bytes, { mode: 0o600, flag: "wx" });
  let server: net.Server | undefined;
  const silence = async () => {
    const closing = server;
    server = undefined;
    if (closing) await new Promise((resolve) => closing.close(resolve));
  };
  return {
    /**
     * Listens at the address and hangs up on whoever comes. The answer ends it
     * and counts who came, and who showed exactly what the launch file names.
     */
    witness: async () => {
      const came = { connections: 0, hellos: 0 };
      server = net.createServer((socket) => {
        came.connections += 1;
        const decoder = new Decoder();
        socket.on("error", () => socket.destroy());
        socket.on("data", (chunk: Buffer) => {
          try {
            decoder.push(chunk, (value) => {
              if (isDeepStrictEqual(value, hello)) came.hellos += 1;
              socket.destroy();
            });
          } catch {
            socket.destroy();
          }
        });
      });
      const listening = server;
      await new Promise<void>((resolve, reject) => {
        listening.once("error", reject);
        listening.listen(endpoint.socketPath, resolve);
      });
      return async () => {
        await silence();
        return came;
      };
    },
    /** Removes the very directory made here, and only its launch file with it. */
    remove: async () => {
      await silence();
      const there = await fs.lstat(root, { bigint: true });
      if (there.dev !== made.dev || there.ino !== made.ino)
        throw new Error("RESTORED_LAUNCH_REPLACED");
      await fs.unlink(launchFile);
      await fs.rmdir(root);
    },
  };
}

/** Tells the core what the desktop knows and connects over the stand-in. */
export async function connectStandIn(
  call: (method: string, body: Json) => Promise<unknown>,
  input: Readonly<{ root: string; home: string; executable: StandIn }>,
): Promise<Readonly<{ challenge: string }>> {
  const { root, home, executable } = input;
  // Go recovers before it lets a connector start. This host opens no registry,
  // so the recovery concludes and answers no state.
  await call("task.context.recover", {}).catch(() => undefined);
  await call("computer.desktop.facts", {
    // Newer than what a test told the core before.
    counter: "2",
    quit: false,
    configuring: false,
    fresh: false,
    resources: {
      executable: process.execPath,
      directory: root,
      home,
      temp: root,
      client: executable,
    },
  });
  await call("computer.settings.document.change", {
    kind: "selectClient",
    now: new Date().toISOString(),
    input: JSON.stringify({
      executablePath: executable.path,
      executableSha256: executable.sha256,
      version: "1.0.0",
      protocol: "openai-tunnel-client/v1",
    }),
  });
  const shown = (await call(
    "computer.settings.document.publish",
    {},
  )) as SettingsDocumentAnswer;
  const settings = JSON.parse(
    Buffer.from(shown.state.document!, "base64").toString("utf8"),
  ) as {
    revision: number;
    computer: { computerId: string };
  };
  const connected = (await call("computer.connector.connect", {
    revision: String(settings.revision),
    computerId: settings.computer.computerId,
    tunnelId: `tunnel_${"a".repeat(32)}`,
    key: "fixture-runtime-key-0000000000000000",
  })) as ComputerConnectorConnected;
  if (connected.status !== "done")
    throw new Error(connected.code ?? connected.step);
  const saved = JSON.parse(
    Buffer.from(connected.state.document!, "base64").toString("utf8"),
  ) as {
    connectors: { secureMcp: { challenge: { value: string } } };
  };
  return { challenge: saved.connectors.secureMcp.challenge.value };
}

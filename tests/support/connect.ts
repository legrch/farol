// A connector Go starts as the owner's Connect does, over a local Node script in
// place of tunnel-client: it listens on loopback only and reaches no account.
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";

import type {
  ComputerConnectorConnected,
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
    `  fs.appendFileSync(${JSON.stringify(path.join(root, contracts))}, process.argv.join(" ") + "\\n");\n` +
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

/** The launch files the connectors of this root were started with, in order. */
export async function launchFiles(root: string): Promise<string[]> {
  const given = await fs
    .readFile(path.join(root, contracts), "utf8")
    .catch(() => "");
  return [
    ...given.matchAll(
      /'--launch-contract' '([^']*\/farol-mcp-[A-Za-z0-9-]+\/[^'/]+)'/gu,
    ),
  ].map((match) => match[1]!);
}

/** Tells the core what the desktop knows and connects over the stand-in. */
export async function connectStandIn(
  call: (method: string, body: Json) => Promise<unknown>,
  input: Readonly<{ root: string; home: string; executable: StandIn }>,
): Promise<Readonly<{ challenge: string }>> {
  const { root, home, executable } = input;
  await call("computer.desktop.facts", {
    // Newer than what a test told the core before.
    counter: "2",
    quit: false,
    update: false,
    agent: false,
    configuring: false,
    fresh: false,
    fence: { status: "kept", held: true },
    resources: {
      executable: process.execPath,
      directory: root,
      pinned: false,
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
  await call("computer.settings.document.publish", {});
  const connected = (await call("computer.connector.connect", {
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

// A tunnel Go owns, read by the desktop, over disposable parts: the
// real `farol serve` built from this tree, the desktop's runtime over the real
// frames, and a local Node script for tunnel-client. It listens on loopback
// only and takes no tunnel, account or key. The desktop starts and stops no
// tunnel: the fixture asks the core as its connector owner does.
import { execFileSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";

import { spawnCore, type Client } from "../../apps/desktop/bridge/client";
import { TunnelBridge } from "../../apps/desktop/bridge/tunnel";
import type {
  ComputerTunnelDone,
  ComputerTunnelJob,
  Json,
} from "../../apps/desktop/bridge/wire";
import {
  SecureMcpConnectorRuntime,
  type ConnectorRuntimeLifecycleObservation,
} from "../../apps/desktop/connector/remote";

export async function tunnelFixture(prefix: string) {
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), prefix)),
  );
  let client: Client | undefined;
  // Removes the fixture, whatever closing the core says. The core ends
  // whatever tunnel it still owns.
  const remove = async () => {
    try {
      await client?.close();
    } finally {
      await fs.rm(root, { recursive: true, force: true });
    }
  };
  try {
    return { ...(await parts(root, (spawned) => (client = spawned))), remove };
  } catch (error) {
    // The set-up's own failure is the one to tell.
    await remove().catch(() => {});
    throw error;
  }
}

async function parts(root: string, spawned: (client: Client) => void) {
  const binary = path.join(root, "farol");
  execFileSync("go", ["build", "-o", binary, "./cmd/farol"], {
    cwd: path.resolve(import.meta.dirname, "../.."),
  });
  const client = await spawnCore(
    binary,
    "tunnel-fixture",
    "development",
    15_000,
  );
  spawned(client);
  const observed: ConnectorRuntimeLifecycleObservation[] = [];
  const tunnel = new TunnelBridge(client);
  const link = {
    tunnel,
    // Go's connector owner shows nothing here: the tunnel's own reads stand.
    connection: { seen: undefined },
    get backendAvailable() {
      try {
        void client.verifiedContext;
        return true;
      } catch {
        return false;
      }
    },
  };
  const connector = path.join(root, "connector");
  const runtime = new SecureMcpConnectorRuntime(
    { root: connector, homePath: root, tempPath: root },
    {
      core: () => link,
      onLifecycleObservation: (observation) => observed.push(observation),
    },
  );
  const call = async (method: string, body: Json) => {
    const answer = await client.request(method as never, body, {
      operationId: randomUUID(),
    });
    if (answer.status !== "ok") throw new Error(answer.code ?? method);
    return answer.data as unknown as ComputerTunnelJob;
  };
  // Until the job ends: Go asks for one yes before it spawns.
  const ended = async (job: string): Promise<ComputerTunnelDone> => {
    for (;;) {
      const seen = await tunnel.observe({ next: true });
      if (seen.admit === job) await call("computer.tunnel.admit", { job });
      if (seen.done?.job === job) return seen.done;
      await new Promise((resolve) => setTimeout(resolve, 20));
    }
  };

  return {
    root,
    client,
    runtime,
    observed,
    pidFile: path.join(connector, "runtime/tunnel-client.pid"),
    /**
     * Writes the fake tunnel-client, which reports ready on its own loopback
     * port and then runs `behaviour`, and answers the file that was written.
     */
    async select(behaviour: string) {
      const executablePath = path.join(root, "tunnel-client.cjs");
      const body =
        `#!${process.execPath}\n` +
        'const fs = require("node:fs");\n' +
        'const http = require("node:http");\n' +
        'const { spawn } = require("node:child_process");\n' +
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
    },
    /** Starts the selected client and lets the runtime read what Go owns. */
    async start(
      executable: Readonly<{ path: string; sha256: string }>,
    ): Promise<ComputerTunnelDone> {
      const { job } = await call("computer.tunnel.start", {
        host: { root: connector, home: root, temp: root },
        executable,
        connectorGeneration: "1",
        computerGeneration: "1",
        buildId: "b".repeat(64),
        launchContractSha256: "c".repeat(64),
        stops: "0",
      });
      const done = await ended(job);
      if (done.runtimeGeneration !== undefined)
        await runtime.observeTransport(done.runtimeGeneration);
      return done;
    },
    /** Stops it, and returns once the core shows it ended and proven gone. */
    async stop(): Promise<void> {
      await call("computer.tunnel.stop", {});
      // Read apart from the queue, whose results the runtime takes.
      for (;;) {
        const { state } = await tunnel.observe({});
        if (state.unresolved) throw new Error("CONNECTOR_STOP_UNCONFIRMED");
        if (!state.running) break;
        await new Promise((resolve) => setTimeout(resolve, 20));
      }
      await runtime.observeTransport("");
    },
  };
}

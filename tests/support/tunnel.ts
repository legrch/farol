// A tunnel Go owns, read by the desktop, over disposable parts: the
// real `farol serve` built from this tree, the desktop's runtime over the real
// frames, and a local Node script for tunnel-client. It listens on loopback
// only and takes no tunnel or account, and its key is invented. Go alone starts
// and stops it: the fixture asks as the owner's Connect and Stop do.
import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";

import { spawnCore, type Client } from "../../apps/desktop/bridge/client";
import { qualifyProfileLaunch } from "../../apps/desktop/bridge/profile";
import { TunnelBridge } from "../../apps/desktop/bridge/tunnel";
import type { Json } from "../../apps/desktop/bridge/wire";
import {
  SecureMcpConnectorRuntime,
  type ConnectorRuntimeLifecycleObservation,
} from "../../apps/desktop/connector/remote";
import { connectStandIn, launchFiles, standIn } from "./connect";
import { profileParent } from "./settings";

// The binary's identity, which the connector takes only as a digest.
const buildId = "b".repeat(64);

export async function tunnelFixture(prefix: string) {
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(profileParent(), prefix)),
  );
  let client: Client | undefined;
  // Removes the fixture, whatever closing the core says. The core ends
  // whatever tunnel it still owns.
  const remove = async () => {
    try {
      await client?.close();
    } finally {
      // A killed core leaves its connector's private folder.
      for (const file of await launchFiles(root))
        await fs.rm(path.dirname(file), { recursive: true, force: true });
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
  execFileSync(
    "go",
    [
      "build",
      "-ldflags",
      `-X github.com/legrch/farol/apps/engine/boot.BuildID=${buildId}`,
      "-o",
      binary,
      "./apps/engine/cmd/farol",
    ],
    { cwd: path.resolve(import.meta.dirname, "../..") },
  );
  // The app's layout: the profile is in the state directory.
  const state = path.join(root, "state");
  const profileRoot = path.join(state, "go-core");
  for (const folder of ["computer/mutations", "chat", "task"])
    await fs.mkdir(path.join(profileRoot, folder), {
      recursive: true,
      mode: 0o700,
    });
  const profileId = randomUUID();
  const qualified = qualifyProfileLaunch({
    profileId,
    root: profileRoot,
    home: root,
  });
  if (qualified.state !== "qualified") throw new Error(qualified.code);
  const client = await spawnCore(binary, profileId, buildId, 15_000, {
    profile: qualified.profile,
    ownerId: "owner-desktop",
    computerId: randomUUID(),
    storeMode: "create",
    stateDirectory: state,
    settingsMutations: true,
    hostLifetimeId: randomUUID(),
    childLaunchId: randomUUID(),
  });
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
  const connector = path.join(state, "secure-mcp-connector");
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
      timeoutMs: 30_000,
    });
    if (answer.status !== "ok") throw new Error(answer.code ?? method);
    return answer.data;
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
      return standIn(root, behaviour);
    },
    /** Connects over the selected client and lets the runtime read what Go owns. */
    async start(
      executable: Readonly<{ path: string; sha256: string }>,
    ): Promise<string> {
      await connectStandIn(call, { root, home: root, executable });
      const { runtimeGeneration } = (await tunnel.observe({})).state;
      if (runtimeGeneration === undefined) throw new Error("no tunnel runs");
      await runtime.check(runtimeGeneration);
      return runtimeGeneration;
    },
    /** Stops it as the owner does, and returns once the core shows it ended and proven gone. */
    async stop(): Promise<void> {
      const stopped = await call("computer.connector.stop", { kind: "owner" });
      if ((stopped as { status: string }).status !== "done")
        throw new Error("CONNECTOR_STOP_UNCONFIRMED");
      // Read apart from the queue, whose results the runtime takes.
      for (;;) {
        const { state } = await tunnel.observe({});
        if (state.unresolved) throw new Error("CONNECTOR_STOP_UNCONFIRMED");
        if (!state.running) break;
        await new Promise((resolve) => setTimeout(resolve, 20));
      }
      // The runtime's own watch reads the same end.
      while (runtime.isRunning())
        await new Promise((resolve) => setTimeout(resolve, 20));
    },
  };
}

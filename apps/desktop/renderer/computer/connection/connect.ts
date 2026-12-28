// Connects this Mac: finds the helper, saves a typed key or starts what is
// saved, and checks the result.
import {
  recoverableKeyFence,
  STOP_INTENT,
} from "../../../../../src/ui/renderer/command-eligibility";
import { computerSetup } from "../../../../../src/ui/renderer/computer-setup";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import type { Actions } from "../../page";
import { recoveryClaim } from "./model";

export type ConnectPort = Readonly<{
  snapshot(): WindowSnapshot;
  run: Actions["run"];
}>;

export async function connectMac(
  port: ConnectPort,
  /** The key is empty where the saved one is used. It goes to one command. */
  { tunnelId, secret }: Readonly<{ tunnelId: string; secret: string }>,
): Promise<void> {
  const origin = port.snapshot();
  const stillHere = () => {
    const latest = port.snapshot();
    return (
      latest.destination === origin.destination &&
      latest.buildId === origin.buildId &&
      latest.configuration?.status === "ready" &&
      origin.configuration?.status === "ready" &&
      latest.configuration.settings.computer.computerId ===
        origin.configuration.settings.computer.computerId
    );
  };
  // A Stop the owner sends from here on ends the flow before its next step,
  // so that no start follows it.
  let stop = port.snapshot().intents[STOP_INTENT];
  const stopped = () => port.snapshot().intents[STOP_INTENT] !== stop;
  let current = port.snapshot();
  if (current.configuration?.status !== "ready") return;
  // A recovery retry settles the credential fence first. Discovery is
  // refused over that fence, and the save step does not need the client;
  // the Start step reports a missing one as an ordinary known refusal.
  const recovering = secret !== "" && recoverableKeyFence(current) !== null;
  if (
    !recovering &&
    !current.configuration.settings.connectors.secureMcp.tunnelClient
  ) {
    if (
      (await port.run({ kind: "connector.discover-client" }))?.state !==
      "applied"
    )
      return;
    current = port.snapshot();
    if (
      !stillHere() ||
      stopped() ||
      current.configuration?.status !== "ready" ||
      !current.configuration.settings.connectors.secureMcp.tunnelClient
    )
      return;
  }
  if (secret) {
    if (current.configuration.settings.connectors.secureMcp.runtime !== null) {
      const own = await port.run({ kind: "connector.stop" });
      if (own?.state !== "applied") return;
      stop = port.snapshot().intents[STOP_INTENT];
    }
    if (!stillHere()) return;
    const saved = await port.run({
      kind: "connector.save-and-connect",
      operationId: crypto.randomUUID(),
      buildId: current.buildId ?? "",
      tunnelId,
      runtimeKey: secret,
      // Only a key entered over a standing fence names one.
      ...recoveryClaim(port.snapshot()),
    });
    if (saved?.state !== "applied" || saved.cancelled) return;
  } else if (!computerSetup(current).localConnectionCurrent) {
    const kind =
      current.configuration.settings.connectors.secureMcp.runtime === null
        ? "connector.start"
        : "connector.repair";
    const started = await port.run({ kind });
    if (started?.state !== "applied" || started.cancelled) return;
  }
  if (stillHere() && !stopped())
    await port.run({ kind: "connector.check-health" });
}

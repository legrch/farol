// The window sends exactly what the owner entered over the displayed document.
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Actions } from "../../command/dispatch/actions";
import { recoveryClaim } from "./model";

type ConnectPort = Readonly<{
  snapshot: WindowSnapshot;
  run: Actions["run"];
}>;

export async function connectMac(
  port: ConnectPort,
  /** The key is empty where the saved one is used. It goes to one command. */
  { tunnelId, secret }: Readonly<{ tunnelId: string; secret: string }>,
): Promise<void> {
  const shown = port.snapshot;
  if (shown.configuration?.status !== "ready") return;
  await port.run({
    kind: "connector.save-and-connect",
    operationId: crypto.randomUUID(),
    buildId: shown.buildId ?? "",
    revision: shown.configuration.settings.revision,
    computerId: shown.configuration.settings.computer.computerId,
    tunnelId,
    runtimeKey: secret,
    ...(secret ? recoveryClaim(shown) : {}),
  });
}

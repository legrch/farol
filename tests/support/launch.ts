// The launch file of a connector, as a test reads what Go has written.
import { createHash } from "node:crypto";
import fs from "node:fs";
import type { ComputerConnectorOpened } from "../../apps/desktop/engine/bridge/wire.ts";

// Linux has no /private/tmp: the engine makes a connector's root in /tmp there.
export const connectorParent =
  process.platform === "linux" ? "/tmp" : "/private/tmp";
export const launchName = "computer-go-launch.json";

export type ConnectorLaunch = Readonly<{
  schema: "farol-go-connector/1";
  opened: ComputerConnectorOpened;
  lifecycleRoot: string;
}>;

export function readLaunch(file: string) {
  const bytes = fs.readFileSync(file);
  return {
    launch: JSON.parse(bytes.toString("utf8")) as ConnectorLaunch,
    sha256: createHash("sha256").update(bytes).digest("hex"),
  };
}

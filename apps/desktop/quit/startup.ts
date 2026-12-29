import type { QuitDrainPorts } from "./drain";
import type { Sequence } from "../host/startup/sequence";

// Wait only for owners already opening when Quit was claimed.
export function prepareAfterStartup(
  startup: Pick<Sequence, "running" | "settled">,
): NonNullable<QuitDrainPorts["prepare"]> {
  return async () => {
    if (startup.running()) await startup.settled();
    return { status: "accepted" };
  };
}

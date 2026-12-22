import type { QuitDrainPorts } from "../../../src/apps/desktop/quit-drain";
import type { Sequence } from "../host/sequence";

/**
 * Quit's preparation behind the startup step in flight, so the drain collects
 * owners only after that step settled. The wait spends the drain's own
 * preparation budget: at its deadline the drain collects what exists and
 * records the preparation as unconfirmed, and the original preparation, if it
 * is reached later, finds its effect fence closed. Without a step in flight
 * the original preparation is called at once. `begin` runs right before the
 * original preparation, so nothing claims an update step while startup is
 * still being waited for.
 */
export function prepareAfterStartup(
  startup: Pick<Sequence, "running" | "settled">,
  prepare: NonNullable<QuitDrainPorts["prepare"]>,
  begin: () => void,
): NonNullable<QuitDrainPorts["prepare"]> {
  const update: NonNullable<QuitDrainPorts["prepare"]> = (context) => {
    begin();
    return prepare(context);
  };
  return (context) =>
    startup.running()
      ? startup.settled().then(() => update(context))
      : update(context);
}

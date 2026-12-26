import {
  composeInstalledUpdates,
  type InstalledUpdateRuntimeOptions,
} from "../../apps/desktop/update/runtime";
import { InstalledUpdater } from "../../src/modules/release/app/installed";
import type { InstalledUpdaterPorts } from "../../src/modules/release/contract/updater";
import { decidedPorts } from "./decided-ports";

/** The recovery of the route that has no engine, over the same installation. */
export function recoverWithoutEngine(
  options: InstalledUpdateRuntimeOptions,
): InstalledUpdaterPorts["recover"] {
  return async () => {
    let recover: InstalledUpdaterPorts["recover"] | undefined;
    await composeInstalledUpdates(options, (ports) => {
      recover = ports.recover;
      return new InstalledUpdater(decidedPorts(ports));
    });
    if (!recover) throw new Error("no updater was composed");
    return recover();
  };
}

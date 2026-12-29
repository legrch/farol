import { BridgeError } from "../../bridge/errors";
import type { SettingsDocumentChange } from "../../bridge/wire";
import type { DesktopGoCore } from "../../core/host";
import { ProductConfigurationService } from "../product";

// Go publishes the settings and answers task-model questions. Each answer is
// bound to the core it started on; a core that is absent or replaced while it
// answers is refused as unavailable, never answered by its successor.

type TaskCore = Pick<DesktopGoCore, "resolveTaskModel">;

export type ConfigurationServicePorts = Readonly<{
  desktopGoCore: () => TaskCore | null;
  /** The owner's changes that may not be saved. */
  unanswered: () => readonly SettingsDocumentChange[];
}>;

export function createConfigurationService(ports: ConfigurationServicePorts) {
  const { desktopGoCore, unanswered } = ports;
  return new ProductConfigurationService({
    unanswered,
    taskModelPolicy: async (revision, tasks, selection) => {
      const core = desktopGoCore();
      if (!core)
        throw new BridgeError(
          "unavailable",
          "host_task_model_policy_unavailable",
        );
      const result = await core.resolveTaskModel(revision, tasks, selection);
      if (desktopGoCore() !== core)
        throw new BridgeError("unavailable", "host_task_model_policy_changed");
      return result;
    },
  });
}

import { BridgeError } from "../engine/bridge/errors";
import type { DesktopGoCore } from "../engine/host";
import { ProductConfigurationService } from "./product";

// Go publishes the settings and answers task-model questions. Each answer is
// bound to the core it started on; a core that is absent or replaced while it
// answers is refused as unavailable, never answered by its successor.

type TaskCore = Pick<DesktopGoCore, "resolveTaskModel">;

export type ConfigurationServicePorts = Readonly<{
  desktopGoCore: () => TaskCore | null;
}>;

export function createConfigurationService(ports: ConfigurationServicePorts) {
  const { desktopGoCore } = ports;
  return new ProductConfigurationService({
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

import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../../ipc/configuration/contract";
import type { ModelBridge } from "../../engine/bridge/task/model";
import type { ProductConfigurationService } from "../product";

export type ModelConfigurationCommand = Extract<
  ProductConfigurationCommand,
  { kind: "model.rollback" }
>;

// Main owns the mutable state and the helper definitions. Everything here is a
// late getter or callback, bound to its real receiver at call time; the module
// copies no state and constructs no owner of its own.
export type ConfigurationModelPorts = Readonly<{
  configuration: () => ProductConfigurationService | null;
  configurationFailure: (
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
  desktopGoCore: () => { model: Pick<ModelBridge, "rollback"> } | null;
}>;

export function createConfigurationModel(ports: ConfigurationModelPorts) {
  const { configuration, configurationFailure, desktopGoCore } = ports;
  async function configureAdmittedModel(
    _command: ModelConfigurationCommand,
  ): Promise<ProductConfigurationResult> {
    try {
      const core = desktopGoCore();
      if (!core) return configurationFailure("MODEL_CONFIG_ROLLBACK_FAILED");
      const result = await core.model.rollback();
      if (result.status !== "done")
        return configurationFailure(
          result.status === "refused" && result.code
            ? result.code
            : "MODEL_CONFIG_ROLLBACK_UNKNOWN",
        );
      return ProductConfigurationResultSchema.parse({
        ok: true,
        snapshot: configuration()!.snapshot(),
        evidence: {
          kind: "model.config-rollback",
          providerBlockRestored: result.providerBlockRestored,
          providerSelectionRestored: result.providerSelectionRestored,
        },
      });
    } catch {
      return configurationFailure("MODEL_CONFIG_ROLLBACK_UNKNOWN");
    }
  }
  return Object.freeze({ configureAdmittedModel });
}

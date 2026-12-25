import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import type {
  rollbackFarolModelConfigBlock,
  rollbackFarolModelProviderSelection,
} from "../model/block";
import type { ProductConfigurationService } from "./product";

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
  farolModelCodexConfigPath: () => string;
  rollbackFarolModelConfigBlock: typeof rollbackFarolModelConfigBlock;
  rollbackFarolModelProviderSelection: typeof rollbackFarolModelProviderSelection;
}>;

export function createConfigurationModel(ports: ConfigurationModelPorts) {
  const {
    configuration,
    configurationFailure,
    farolModelCodexConfigPath,
    rollbackFarolModelConfigBlock,
    rollbackFarolModelProviderSelection,
  } = ports;

  // Main retains parsed-command admission and its settings-availability guard,
  // so `configuration()` is present for every command that reaches here.
  async function configureAdmittedModel(
    _command: ModelConfigurationCommand,
  ): Promise<ProductConfigurationResult> {
    const configPath = farolModelCodexConfigPath();
    try {
      // Each rollback removes exactly its own managed region from the
      // file's current bytes — never a backup — so the order only decides
      // which refusal is reported first when a marker is damaged.
      const selectionRollback =
        await rollbackFarolModelProviderSelection(configPath);
      if (selectionRollback.status === "symlink") {
        return configurationFailure("MODEL_CONFIG_SYMLINK");
      }
      if (selectionRollback.status === "malformed") {
        return configurationFailure("MODEL_CONFIG_MALFORMED");
      }
      const blockRollback = await rollbackFarolModelConfigBlock(configPath);
      if (blockRollback.status === "symlink") {
        return configurationFailure("MODEL_CONFIG_SYMLINK");
      }
      if (blockRollback.status === "malformed") {
        return configurationFailure("MODEL_CONFIG_MALFORMED");
      }
      return ProductConfigurationResultSchema.parse({
        ok: true,
        snapshot: configuration()!.snapshot(),
        evidence: {
          kind: "model.config-rollback",
          providerBlockRestored: blockRollback.status === "restored",
          providerSelectionRestored: selectionRollback.status === "restored",
        },
      });
    } catch {
      return configurationFailure("MODEL_CONFIG_ROLLBACK_FAILED");
    }
  }

  return Object.freeze({ configureAdmittedModel });
}

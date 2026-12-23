import {
  ProductConfigurationCommandSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import type { DesktopAdmission } from "../host/admission";

// The way of one Settings request into its command: a desktop that quits or
// updates takes none, the count tells both that one is under way, and the reply
// is published once. What a command may change is its owner's to admit.

export type ConfigurationRequestPorts = Readonly<{
  configuration: () => object | null;
  desktopAdmission: Pick<
    DesktopAdmission,
    "closed" | "withConfigurationRequest"
  >;
  configurationFailure: (
    error: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
  configureAdmittedProduct: (
    command: ProductConfigurationCommand,
  ) => Promise<ProductConfigurationResult>;
  deliverConfigurationReply: (
    commandKind: string,
    result: ProductConfigurationResult,
  ) => ProductConfigurationResult | Promise<ProductConfigurationResult>;
}>;

export function createConfigurationRequest(ports: ConfigurationRequestPorts) {
  const { desktopAdmission, configurationFailure } = ports;

  async function configureNewProductRequest(
    value: unknown,
  ): Promise<ProductConfigurationResult> {
    if (desktopAdmission.closed())
      return configurationFailure("AUTHORITY_CHANGE_IN_PROGRESS");
    return desktopAdmission.withConfigurationRequest(async () => {
      if (!ports.configuration())
        return configurationFailure("SETTINGS_UNAVAILABLE");
      const parsed = ProductConfigurationCommandSchema.safeParse(value);
      if (!parsed.success)
        return configurationFailure("SETTINGS_INPUT_INVALID");
      const command = parsed.data;
      const result = await ports.configureAdmittedProduct(command);
      // Browser presentation neither writes nor publishes configuration
      // evidence, so its reply is no Settings publication.
      return command.kind === "chatgpt.present-browser"
        ? result
        : ports.deliverConfigurationReply(command.kind, result);
    });
  }

  return Object.freeze({ configureNewProductRequest });
}

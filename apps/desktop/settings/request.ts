import {
  ProductConfigurationCommandSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../ipc/configuration/contract";
import type { DesktopAdmission } from "../host/admission";
import { unbegun } from "../chat/preview/discard";

export type ConfigurationRequestPorts = Readonly<{
  configuration: () => object | null;
  desktopAdmission: Pick<
    DesktopAdmission,
    "closed" | "leaving" | "withConfigurationRequest"
  >;
  configurationFailure: (
    error: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
  configureAdmittedProduct: (
    command: ProductConfigurationCommand,
  ) => Promise<ProductConfigurationResult>;
}>;

export function createConfigurationRequest(ports: ConfigurationRequestPorts) {
  const { desktopAdmission, configurationFailure } = ports;

  async function configureNewProductRequest(
    value: unknown,
  ): Promise<ProductConfigurationResult> {
    const parsed = ProductConfigurationCommandSchema.safeParse(value);
    const closed = () =>
      unbegun(
        parsed.data,
        configurationFailure("AUTHORITY_CHANGE_IN_PROGRESS"),
      );
    if (desktopAdmission.leaving()) return closed();
    // A support export needs no engine, no settings and no authority, and fences
    // nothing: it is no configuration request the connection waits
    // for.
    if (parsed.success && parsed.data.kind === "support.export")
      return ports.configureAdmittedProduct(parsed.data);
    if (desktopAdmission.closed()) return closed();
    return desktopAdmission.withConfigurationRequest(async () => {
      if (!ports.configuration())
        return unbegun(
          parsed.data,
          configurationFailure("SETTINGS_UNAVAILABLE"),
        );
      if (!parsed.success)
        return configurationFailure("SETTINGS_INPUT_INVALID");
      return ports.configureAdmittedProduct(parsed.data);
    });
  }

  return Object.freeze({ configureNewProductRequest });
}

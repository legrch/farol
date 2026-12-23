import type { ProductConfigurationService } from "../configuration/product";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";

type Refusal = Extract<ProductConfigurationResult, { ok: false }>;

/** A classified configuration refusal over the settings as they are now. */
export function configurationFailures(
  configuration: () => Pick<ProductConfigurationService, "snapshot"> | null,
) {
  function configurationFailure(
    error: Refusal["error"],
    connectorAttempt?: Refusal["connectorAttempt"],
  ): ProductConfigurationResult {
    return ProductConfigurationResultSchema.parse({
      ok: false,
      error,
      ...(connectorAttempt ? { connectorAttempt } : {}),
      snapshot: configuration()?.snapshot() ?? {
        status: "error",
        error: "SETTINGS_READ_FAILED",
      },
    });
  }

  return { configurationFailure };
}

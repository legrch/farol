import type { ProductConfigurationService } from "../../../src/apps/desktop/product-configuration";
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

  // Whichever of an authority change, a connector start or an Agent admission
  // holds the reservation, the loser is told that a transition is in progress
  // and to retry: "stop the connector" or "stop the Agent task" would name an
  // action the owner cannot take while that start is still underway.
  function transitionRefusal(): ProductConfigurationResult {
    return configurationFailure("AUTHORITY_CHANGE_IN_PROGRESS");
  }

  return { configurationFailure, transitionRefusal };
}

import type { ProductConfigurationCommand, ProductSettings } from "./contract";

/** The claim named by an individual retry. */
export type RecoveryClaim = NonNullable<
  Extract<
    ProductConfigurationCommand,
    { kind: "connector.save-and-connect" }
  >["recovery"]
>;

/** An unknown start, stop or key change, or a runtime of unknown outcome. */
export function connectorRuntimeUncertain(settings: ProductSettings): boolean {
  return (
    settings.connectors.secureMcp.runtime?.state === "outcome_unknown" ||
    settings.setup.connect.outcomeUnknown
  );
}

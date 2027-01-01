import type { ProductConfigurationCommand } from "./contract";

/** The claim named by an individual retry. */
export type RecoveryClaim = NonNullable<
  Extract<
    ProductConfigurationCommand,
    { kind: "connector.save-and-connect" }
  >["recovery"]
>;

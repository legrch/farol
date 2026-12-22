import type { ProductConfigurationService } from "../../../src/apps/desktop/product-configuration";

/**
 * Records what the credential store holds when the saved settings disagree. A
 * store that cannot be read is forgotten for the rest of this run.
 */
export async function settleConnectorCredential(
  ports: Readonly<{
    store: Readonly<{
      status: () => Promise<
        Parameters<ProductConfigurationService["recordSecureMcpCredential"]>[0]
      >;
    }>;
    configuration: Pick<
      ProductConfigurationService,
      "snapshot" | "recordSecureMcpCredential"
    >;
    forgetStore: () => void;
  }>,
): Promise<void> {
  try {
    const credential = await ports.store.status();
    const snapshot = ports.configuration.snapshot();
    if (
      snapshot.status === "ready" &&
      snapshot.settings.connectors.secureMcp.credential !== credential
    ) {
      await ports.configuration.recordSecureMcpCredential(credential);
    }
  } catch {
    ports.forgetStore();
  }
}

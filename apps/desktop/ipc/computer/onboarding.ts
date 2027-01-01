import type { ProductConfigurationSnapshot } from "../configuration/contract";

type Ready = Extract<ProductConfigurationSnapshot, { status: "ready" }>;

// Compare the connection shown when the picker opened with the one shown now.
export function connectionIdentity({ settings, assessment }: Ready): string {
  const connector = settings.connectors.secureMcp;
  return JSON.stringify([
    connector.generation,
    connector.tunnelId,
    connector.credential,
    connector.tunnelClient?.executableSha256 ?? null,
    assessment?.selectedApp,
  ]);
}

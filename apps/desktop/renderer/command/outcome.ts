import type { z } from "zod";
import { ProductConfigurationReceiptSchema } from "../../ipc/configuration/result";

export function classifyConfigurationResponse(
  transport: ConfigurationTransport,
): ConfigurationOutcome {
  if (transport.settled === "rejected")
    return {
      kind: "unconfirmed",
      effect: "unknown",
      reason: "transport-rejected",
    };
  const receipt = ProductConfigurationReceiptSchema.safeParse(transport.value);
  return receipt.success
    ? receipt.data
    : { kind: "unconfirmed", effect: "unknown", reason: "malformed-response" };
}

export type ConfigurationTransport =
  { settled: "fulfilled"; value: unknown } | { settled: "rejected" };

// A valid reply can still report an uncertain write.
export type ConfigurationOutcome =
  | z.output<typeof ProductConfigurationReceiptSchema>
  | {
      kind: "unconfirmed";
      effect?: "unknown";
      reason: "malformed-response" | "transport-rejected";
    };

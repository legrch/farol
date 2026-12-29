import type { z } from "zod";
import {
  configurationEffect,
  ProductConfigurationReceiptSchema,
} from "../../ipc/configuration/result";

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

/** Typed callers may supply a result directly without decoding the wire. */
export function configurationEffectOutcome(
  outcome:
    | ConfigurationOutcome
    | Omit<Extract<ConfigurationOutcome, { result: unknown }>, "effect">,
) {
  if (outcome.kind === "unconfirmed") return "unknown";
  return "effect" in outcome
    ? outcome.effect
    : configurationEffect(outcome.result);
}

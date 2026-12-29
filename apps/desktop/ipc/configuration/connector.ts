import { z } from "zod";
import { readConnectorSetupReceipt } from "./receipt.ts";
import {
  CanonicalAbsolutePathSchema,
  CanonicalTimestampSchema,
  IdentifierSchema,
  Sha256Schema,
} from "./scalar.ts";

const SecureMcpTunnelClientSchema = z.strictObject({
  executablePath: CanonicalAbsolutePathSchema,
  executableSha256: Sha256Schema,
  version: z.string().regex(/^[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?$/u),
  protocol: z.literal("openai-tunnel-client/v1"),
  verifiedAt: CanonicalTimestampSchema,
});

const SecureMcpRuntimeSchema = z.strictObject({
  state: z.enum(["ready", "unreachable", "outcome_unknown"]),
  connectorGeneration: z.number().int().positive(),
  runtimeGeneration: Sha256Schema,
  computerGeneration: z.number().int().positive(),
  buildId: Sha256Schema,
  observedAt: CanonicalTimestampSchema,
});

export const SecureMcpAppSelectionSchema = z.strictObject({
  name: z
    .string()
    .min(1)
    .max(64)
    .regex(/^[A-Za-z0-9][A-Za-z0-9 ._-]{0,63}$/u),
  tunnelId: z
    .string()
    .min(1)
    .max(160)
    .regex(/^[0-9A-Za-z._:-]+$/u),
  connectorGeneration: z.number().int().positive(),
});

// ChatGPT called Farol over this tunnel with this key. It grants no access.
const SecureMcpConfirmationSchema = z.strictObject({
  tunnelId: z.string().min(1).max(160),
  connectorGeneration: z.number().int().positive(),
  confirmedAt: CanonicalTimestampSchema,
});

export const SecureMcpConnectorSchema = z.strictObject({
  generation: z.number().int().positive(),
  profile: z.literal("farol"),
  tunnelId: z
    .string()
    .min(1)
    .max(160)
    .regex(/^[0-9A-Za-z._:-]+$/u)
    .nullable(),
  tunnelClient: SecureMcpTunnelClientSchema.nullable(),
  credential: z.enum(["missing", "stored"]),
  // Explicit owner choice for embedded checks, never inferred from the build
  // environment or a legacy product name. Old settings have no app selection.
  chatgptApp: SecureMcpAppSelectionSchema.nullable().optional(),
  confirmed: SecureMcpConfirmationSchema.nullable().default(null),
  runtime: SecureMcpRuntimeSchema.nullable(),
});

export const DefaultSecureMcpConnector = {
  generation: 1,
  profile: "farol" as const,
  tunnelId: null,
  tunnelClient: null,
  credential: "missing" as const,
  confirmed: null,
  runtime: null,
};

export const ConnectorTunnelIdSchema = z
  .string()
  .min(1)
  .max(160)
  .regex(/^[0-9A-Za-z._:-]+$/u);
export const ConnectorRuntimeKeySchema = z
  .string()
  .min(20)
  .max(512)
  .refine((value) =>
    [...value].every((character) => {
      const code = character.codePointAt(0);
      return code !== undefined && code >= 33 && code <= 126;
    }),
  );

export const ConnectorAttemptSchema = z.strictObject({
  method: z.literal("computer.connector.open"),
  requestId: IdentifierSchema,
  operationId: IdentifierSchema,
  outcome: z.enum(["known", "unknown"]),
});

// Reuse the receipt owner's strict, content-free parser. Never copy an
// unvalidated receipt (including unknown fields or accessors) into a result.
export const ConnectorSetupReceiptSchema = z
  .unknown()
  .transform((value, context) => {
    const receipt = readConnectorSetupReceipt(value);
    if (
      receipt &&
      IdentifierSchema.safeParse(receipt.operationId).success &&
      (!receipt.connectorAttempt ||
        ConnectorAttemptSchema.safeParse(receipt.connectorAttempt).success)
    )
      return receipt;
    context.addIssue({
      code: "custom",
      message: "Connector setup receipt is invalid.",
    });
    return z.NEVER;
  });

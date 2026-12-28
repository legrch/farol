import {
  mappedOperationCodes,
  mappedOperationOutcome,
  type OperationOutcomeCode,
} from "./outcomes.ts";

/** Recording and classification share the same closed vocabulary. */
export const providerOperationCodes = [
  "server_error",
  "rate_limit_exceeded",
  "invalid_api_key",
  "insufficient_quota",
  "invalid_request_error",
  "context_length_exceeded",
  "content_policy_violation",
] as const;
export const farolOperationCodes = mappedOperationCodes.filter(
  (code) =>
    code !== "provider_error" &&
    !providerOperationCodes.includes(
      code as (typeof providerOperationCodes)[number],
    ),
);
export const recordableOperationCodes = mappedOperationCodes;
export type RecordableOperationCode = OperationOutcomeCode;
/** Return a canonical closed value, never a regex-approved external string. */
export function recordableOperationCode(
  value: unknown,
): RecordableOperationCode | null {
  if (value === null || value === undefined) return null;
  return mappedOperationOutcome(value) === undefined
    ? "provider_error"
    : (value as RecordableOperationCode);
}

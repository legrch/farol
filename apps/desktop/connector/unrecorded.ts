import { mappedOperationOutcome } from "../renderer/operation-outcomes";

/**
 * The code of a record that could not be written after an effect. Its own code
 * stays only when it already reads as unknown: a refusal would say that nothing
 * was done.
 */
export function unrecordedEffect<Code extends string, Unknown extends string>(
  refusal: Code,
  unknown: Unknown,
): Code | Unknown {
  return mappedOperationOutcome(refusal) === "unknown" ? refusal : unknown;
}

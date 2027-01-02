import { mappedOperationOutcome } from "../../../ipc/operations/outcomes";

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

/**
 * The code of a write Go refused: nothing was saved. SETTINGS_WRITE_FAILED is
 * left to say that this is not known.
 */
export function notSaved<Code extends string>(
  code: Code,
): Code | "SETTINGS_NOT_SAVED" {
  return code === "SETTINGS_WRITE_FAILED" ? "SETTINGS_NOT_SAVED" : code;
}

import type { DiscardDecision } from "../../ipc/configuration/result";
import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
} from "../../ipc/configuration/contract";

/** The refusal of a Discard, with what the preview it names allows next. */
export function refusedDiscard(
  operationId: string,
  result: ProductConfigurationResult,
  next: DiscardDecision["next"],
): ProductConfigurationResult {
  return result.ok ? result : { ...result, discard: { operationId, next } };
}

/** A command refused before it began. A Discard among them withdrew nothing. */
export function unbegun(
  command: ProductConfigurationCommand | undefined,
  result: ProductConfigurationResult,
): ProductConfigurationResult {
  return command?.kind === "chatgpt.cancel-readonly-task"
    ? refusedDiscard(command.operationId, result, "again")
    : result;
}

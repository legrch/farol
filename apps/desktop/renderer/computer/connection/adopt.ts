// What the commands of the connection prepare and what their replies prove.
import { FLOW_STOP_INTENT } from "../../command/feedback/stop";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Change } from "../../kit/change";
import { outcomeUnknown, refused } from "../../kit/intent";
import type { Answer, Begin, Command } from "../../kit/steps";
import { pendingStarts } from "./cancel";
import { recoveryRetryPatch } from "./recovery";

type Save = Command<"connector.save-and-connect">;

/** A connector setup bound to another build is refused before the bridge. */
export function connectorSetupRefusal(
  command: Save,
  buildId: string | null,
  intention: string,
): Intent | null {
  return command.buildId !== buildId
    ? refused(intention, "CONNECTOR_SETUP_BINDING_CHANGED")
    : null;
}

/** Success without the receipt of this very setup is unknown, never applied. */
export function setupUnconfirmed(
  command: Save,
  intention: string,
  { outcome, before, now }: Pick<Answer, "outcome" | "before" | "now">,
): Intent | null {
  const receipt = outcome.result.connectorSetup;
  return !receipt ||
    receipt.operationId !== command.operationId ||
    receipt.buildId !== command.buildId ||
    receipt.buildId !== before.buildId ||
    now.buildId !== before.buildId ||
    now.status === "incompatible"
    ? outcomeUnknown(intention)
    : null;
}

/**
 * A confirmed Stop of the owner answers the folder flow's before it, whose own
 * end was not known: nothing of that one is left to say.
 */
export function answeredFlowStopPatch(state: WindowSnapshot): Change | null {
  if (state.intents[FLOW_STOP_INTENT]?.state !== "unknown") return null;
  const intents = { ...state.intents };
  delete intents[FLOW_STOP_INTENT];
  return { intents };
}

export const saveAndConnect: Begin<Save> = (command, intention) => ({
  operationId: command.operationId,
  // Only once the command passed the duplicate check and is dispatched.
  prepare: (now) => ({
    change: recoveryRetryPatch(now, command, intention),
    ends: connectorSetupRefusal(command, now.buildId, intention),
  }),
  confirm: (answer) => setupUnconfirmed(command, intention, answer),
});

export const stop: Begin<Command<"connector.stop">> = (
  command,
  _intention,
  asked,
) => ({
  overtakes: pendingStarts(asked),
  ...(command.resume
    ? {}
    : {
        answered: (result, now) =>
          result.state === "applied" ? answeredFlowStopPatch(now) : null,
      }),
});

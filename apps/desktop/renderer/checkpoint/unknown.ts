// Which step owns what nobody confirmed.
import { attemptOutgrown } from "../computer/connection/recovery";
import { deliveredUnknownEdit } from "../computer/folder/delivery";
import { onlyFileMark } from "../computer/folder/mark";
import { outcomeUnconfirmed } from "../command/feedback/unconfirmed";
import type { Intent } from "../contract/intent";
import type { WindowSnapshot } from "../contract/snapshot";
import type { SetupCheckpoint } from "./model";

/**
 * The step that owns what nobody confirmed. One unconfirmed action holds every
 * step, and only its own step can say or end it.
 */
export function unknownOwner(
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
): Exclude<SetupCheckpoint, "attachment"> | null {
  const assessment =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.assessment
      : undefined;
  const unconfirmed = (action: RegExp) =>
    [...Object.values(snapshot.intents), ...local].some(
      (intent) =>
        action.test(intent.id) &&
        outcomeUnconfirmed(intent) &&
        !intent.savedValueRead &&
        !attemptOutgrown(intent, snapshot, local) &&
        !deliveredUnknownEdit(intent, snapshot),
    );
  if (
    assessment?.connectorUncertain ||
    unconfirmed(
      /^settings:connector\.(?:save-and-connect|configure|start|stop|repair|check-health|discover-client):/u,
    )
  )
    return "connection";
  if (
    (assessment?.holds.ordinary && !onlyFileMark(snapshot, local)) ||
    unconfirmed(/^(?:settings:computer\.|observe:)/u)
  )
    return "folders";
  return assessment?.holds.chat ||
    unconfirmed(/^settings:chatgpt\.(?:verify|open-sign-in):/u)
    ? "signin"
    : null;
}

/** What each of them is called on the other steps. */
export const unconfirmedElsewhere = {
  signin: "A sign-in action",
  folders: "A workspace change",
  connection: "A connection action",
};

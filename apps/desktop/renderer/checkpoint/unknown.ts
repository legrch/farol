// Which step owns what nobody confirmed.
import { connectorRuntimeUncertain } from "../../../../src/pkg/product-settings/uncertainty";
import { attemptOutgrown } from "../computer/connection/recovery";
import { deliveredUnknownEdit } from "../computer/folder/delivery";
import { onlyFileMark } from "../computer/folder/mark";
import { outcomeUnconfirmed } from "../command/unconfirmed";
import type { Intent } from "../contract/intent";
import type { WindowSnapshot } from "../contract/snapshot";
import { savedSettings, type SetupCheckpoint } from "./model";

/**
 * The step that owns what nobody confirmed. One unconfirmed action holds every
 * step, and only its own step can say or end it.
 */
export function unknownOwner(
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
): Exclude<SetupCheckpoint, "attachment"> | null {
  const settings = savedSettings(snapshot);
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
    (settings && connectorRuntimeUncertain(settings)) ||
    unconfirmed(
      /^settings:connector\.(?:save-and-connect|configure|start|stop|repair|check-health|discover-client):/u,
    )
  )
    return "connection";
  if (
    settings?.computer.pendingEdit ||
    (settings?.setup.computer.outcomeUnknown &&
      !onlyFileMark(snapshot, local)) ||
    unconfirmed(/^(?:settings:computer\.|observe:)/u)
  )
    return "folders";
  return settings?.setup.chatgpt.outcomeUnknown ||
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

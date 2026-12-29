// What nobody confirmed yet, in the order the owner reads it.
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { UnresolvedAction } from "./row";
import { engineDown } from "../../../ipc/shell/runtime";
import { fencesNothing } from "../admission/export";
import {
  earlierClientClosed,
  earlierClientSaid,
} from "../../computer/connection/earlier";
import { unconfirmedStop, STOP_UNCONFIRMED } from "../feedback/stop";
import { toMakeAgain } from "../feedback/unconfirmed";
import { savedCaveat } from "../../computer/settings/held";
import { activityRows } from "../../computer/activity/unresolved";
import { setupRows } from "../../checkpoint/unresolved";
import { runtimeRows } from "../../computer/connection/unresolved";
import { editRows } from "../../computer/folder/unresolved";
import { updateRows } from "../../release/update/unresolved";

const unresolved = (intent: Intent) =>
  intent.state === "pending" ||
  intent.state === "unknown" ||
  intent.code === "SETTINGS_WRITE_FAILED";

/** Current window receipts and saved unresolved operations; never invent a retry. */
export function unresolvedActions(
  snapshot: WindowSnapshot,
  retained: readonly Intent[] = [],
): readonly UnresolvedAction[] {
  const intents = new Map(
    Object.values(snapshot.intents).map((intent) => [intent.id, intent]),
  );
  retained.forEach((intent) => intents.set(intent.id, intent));
  // Nothing is offered to read or to press while the engine is down.
  const down = engineDown(snapshot.engine);
  const own: UnresolvedAction[] = [...intents.values()]
    .filter(
      (intent) =>
        unresolved(intent) &&
        !intent.savedValueRead &&
        !fencesNothing(intent.id) &&
        !earlierClientClosed(intent, snapshot) &&
        !(
          intent.state === "pending" &&
          intent.inFlight === true &&
          snapshot.status === "current" &&
          snapshot.runtime === "ready"
        ),
    )
    .map((intent) => ({
      id: intent.id,
      label: intent.id.startsWith("settings:")
        ? intent.id.split(":")[1]!.replaceAll(".", " ").replaceAll("-", " ")
        : intent.id.replaceAll(":", " ").replaceAll("-", " "),
      state: intent.state === "pending" ? "pending" : "unknown",
      inProgress:
        snapshot.status === "current" &&
        snapshot.runtime === "ready" &&
        intent.state === "pending" &&
        intent.inFlight === true,
      cause:
        intent.state === "pending"
          ? "This action is still waiting for its result. Wait for it to finish."
          : (earlierClientSaid([intent], snapshot) ??
            (unconfirmedStop(intent)
              ? down
                ? "This Stop was not confirmed."
                : STOP_UNCONFIRMED
              : toMakeAgain(intent)
                ? savedCaveat(intent)!
                : "Farol could not confirm the result. The action may have taken effect; do not repeat it.")),
      code: intent.code,
    }));
  return [
    ...own,
    ...activityRows(snapshot),
    ...setupRows(snapshot),
    ...runtimeRows(snapshot),
    ...editRows(snapshot),
    ...updateRows(snapshot),
  ];
}

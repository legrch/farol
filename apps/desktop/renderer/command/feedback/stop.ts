// The window's Stops, and one that nobody confirmed.
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { outcomeUnconfirmed } from "./unconfirmed";

/** The window's own Stop. Only one under way holds another. */
export const STOP_INTENT = "settings:connector.stop:";
/** The Stop of this window's folder flow, which holds none of the owner's. */
export const FLOW_STOP_INTENT = `${STOP_INTENT}folders`;
/** Either Stop of this window. */
export function isStop(id: string | undefined): boolean {
  return id === STOP_INTENT || id === FLOW_STOP_INTENT;
}
export const STOP_UNCONFIRMED =
  "Farol could not confirm that the connection stopped. You may press Disconnect again on Connect this Mac.";
export function unconfirmedStop(intent: Intent | undefined): boolean {
  return isStop(intent?.id) && outcomeUnconfirmed(intent);
}
/** Whether a Stop of this window, the owner's or its folder flow's, is that. */
export function anyStopUnconfirmed(snapshot: WindowSnapshot): boolean {
  return [STOP_INTENT, FLOW_STOP_INTENT].some((id) =>
    unconfirmedStop(snapshot.intents[id]),
  );
}

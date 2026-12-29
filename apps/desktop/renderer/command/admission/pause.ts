// Why the changes of the computer pause, as its pages say it.
import {
  anyStopUnconfirmed,
  STOP_UNCONFIRMED,
  unconfirmedStop,
} from "../feedback/stop";
import { dependencyFences } from "./fences";
import { earlierClientSaid } from "../../computer/connection/earlier";
import { folderCheck, onlyFileMark } from "../../computer/folder/mark";
import { toMakeAgain } from "../feedback/unconfirmed";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { retained, type Receipts } from "./permitted";

/** The sentence, or null where nothing pauses them. */
export function computerPauseReason(
  snapshot: WindowSnapshot,
  feedback: Receipts,
): string | null {
  const kept = retained(feedback, snapshot);
  // Once Farol's check of a saved unknown file outcome has failed, the folders
  // hold no check, like every folder that has not passed one, and nothing here
  // pauses their ordinary check.
  if (!feedback.unretained && onlyFileMark(snapshot, kept)) {
    const check = folderCheck(snapshot);
    if (check === "checking") return "Farol is checking folder access.";
    if (check === "stop-unconfirmed")
      return "The connection stop is not confirmed, so folder access is not checked.";
    return null;
  }
  const holding: Intent[] = [];
  const fences = dependencyFences(
    snapshot,
    "computer",
    kept,
    false,
    false,
    false,
    (intent) => holding.push(intent),
  );
  if (feedback.unretained || fences.unknown) {
    const earlier = earlierClientSaid(
      [...Object.values(snapshot.intents), ...kept],
      snapshot,
    );
    if (earlier !== null) return earlier;
    if (
      anyStopUnconfirmed(snapshot) ||
      Object.values(feedback.intents).some(unconfirmedStop)
    )
      return STOP_UNCONFIRMED;
    if (
      !feedback.unretained &&
      holding.length > 0 &&
      holding.every(toMakeAgain)
    )
      return "Refresh status before you give more access.";
    return "The last action could not be confirmed. Refresh its saved result before continuing; do not repeat it.";
  }
  if (fences.pending) return "Wait for the current check to finish.";
  if (
    snapshot.status !== "current" ||
    snapshot.runtime !== "ready" ||
    !snapshot.buildId ||
    snapshot.configuration?.status !== "ready"
  )
    return "Farol could not read the current status. Refresh it before continuing.";
  return null;
}

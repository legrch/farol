// What a page last said of an action, and how it is told now.
import {
  fencesNothing,
  toMakeAgain,
  unconfirmedStop,
} from "../../../../src/ui/renderer/command-eligibility";
import type { PageFeedback } from "../feedback";

/** A sentence that asks for a refresh is not said while none can help. */
export function saidText(
  said: PageFeedback | undefined,
  down: boolean,
): string | undefined {
  if (!down) return said?.text;
  if (!said?.result) return undefined;
  return unconfirmedStop(said.result) ||
    (said.result.state === "unknown" &&
      !fencesNothing(said.result.id) &&
      !toMakeAgain(said.result))
    ? "Farol could not confirm the last action; do not repeat it."
    : said.text;
}

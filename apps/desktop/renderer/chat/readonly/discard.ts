import type { RendererFacade } from "../../contract/facade";
import { submit } from "../submit";
import { fenced, type Outcome } from "../conversation/model";
import {
  boundPreview,
  discardableAgain,
  discardIntention,
  sendIntention,
} from "./model";

/** Discards exactly the bound preview; again only after a correlated refusal. */
export async function discard(
  facade: RendererFacade,
  sending: () => void,
): Promise<Outcome> {
  const current = facade.getSnapshot();
  const exact = boundPreview(current);
  if (fenced(current) || !exact) return { kind: "skipped" };
  if (
    current.intents[sendIntention(exact.value.operationId)]?.readPreview
      ?.next === "given"
  )
    return { kind: "skipped" };
  const intention = discardIntention(exact);
  const earlier = current.intents[intention];
  if (earlier && !discardableAgain(earlier, exact)) return { kind: "skipped" };
  sending();
  return submit(() =>
    facade.configure(
      {
        kind: "chatgpt.cancel-readonly-task",
        operationId: exact.value.operationId,
      },
      intention,
    ),
  );
}

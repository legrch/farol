import type { RendererFacade } from "../../contract/facade";
import { submit } from "../submit";
import { fenced, type Outcome } from "../conversation/model";
import {
  boundPreview,
  discardIntention,
  sameEngine,
  sendableAgain,
  sendIntention,
} from "./model";

/** Submits the approved preview; only a known unsent turn allows another try. */
export async function send(
  facade: RendererFacade,
  sending: () => void,
): Promise<Outcome> {
  const before = facade.getSnapshot();
  const owner = boundPreview(before);
  if (
    fenced(before) ||
    before.readConversation ||
    !owner?.value.sendAvailable ||
    !sameEngine(before, owner) ||
    before.intents[discardIntention(owner)] ||
    owner?.value.account?.state !== "approved"
  )
    return { kind: "skipped" };
  const intention = sendIntention(owner.value.operationId);
  const earlier = before.intents[intention];
  if (earlier && !sendableAgain(earlier)) return { kind: "skipped" };
  sending();
  return submit(() =>
    facade.configure(
      {
        kind: "chatgpt.submit-readonly-task",
        operationId: owner.value.operationId,
        attemptId: crypto.randomUUID(),
      },
      intention,
    ),
  );
}

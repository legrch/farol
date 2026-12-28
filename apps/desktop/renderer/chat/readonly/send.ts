import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import { fenced, type Outcome } from "../conversation/model";
import { boundPreview, sendableAgain, sendIntention } from "./model";

/** Submits the approved preview; only a busy refusal allows another try. */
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
    owner?.value.account?.state !== "approved"
  )
    return { kind: "skipped" };
  const intention = sendIntention(owner.value.operationId);
  const earlier = before.intents[intention];
  if (earlier && !sendableAgain(earlier)) return { kind: "skipped" };
  sending();
  try {
    const result = await facade.configure(
      {
        kind: "chatgpt.submit-readonly-task",
        operationId: owner.value.operationId,
        attemptId: crypto.randomUUID(),
      },
      intention,
    );
    return { kind: "answered", result };
  } catch {
    return { kind: "lost" };
  }
}

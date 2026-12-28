import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import { fenced, type Outcome } from "../conversation/model";
import { boundPreview, discardIntention } from "./model";

/** Discards exactly the bound preview, once. */
export async function discard(
  facade: RendererFacade,
  sending: () => void,
): Promise<Outcome> {
  const current = facade.getSnapshot();
  const exact = boundPreview(current);
  if (fenced(current) || !exact) return { kind: "skipped" };
  const intention = discardIntention(exact);
  if (current.intents[intention]) return { kind: "skipped" };
  sending();
  try {
    const result = await facade.configure(
      {
        kind: "chatgpt.cancel-readonly-task",
        operationId: exact.value.operationId,
      },
      intention,
    );
    return { kind: "answered", result };
  } catch {
    return { kind: "lost" };
  }
}

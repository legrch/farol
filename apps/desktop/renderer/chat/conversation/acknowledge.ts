import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import { act } from "./act";
import type { Outcome } from "./model";

/** Acknowledges the offered result, where it is not yet acknowledged. */
export const acknowledge = (
  facade: RendererFacade,
  sending: () => void,
): Promise<Outcome> =>
  act(
    facade,
    "ack",
    ({ base, view }) =>
      view.result && !view.result.acknowledged
        ? {
            ...base,
            kind: "chatgpt.ack-readonly-conversation",
            resultId: view.result.resultId,
            cursor: view.cursor,
          }
        : null,
    sending,
  );

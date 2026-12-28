import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import { act } from "./act";
import type { Outcome } from "./model";

/** Reads on from the cursor of the current turn. */
export const observe = (
  facade: RendererFacade,
  sending: () => void,
): Promise<Outcome> =>
  act(
    facade,
    "observe",
    ({ base, view }) => ({
      ...base,
      kind: "chatgpt.observe-readonly-conversation",
      cursor: view.cursor,
    }),
    sending,
  );

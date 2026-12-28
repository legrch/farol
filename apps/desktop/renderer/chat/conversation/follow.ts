import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import { act } from "./act";
import type { Outcome } from "./model";

/** Sends the next message once the current turn is ready for it. */
export const follow = (
  facade: RendererFacade,
  prompt: string,
  sending: () => void,
): Promise<Outcome> =>
  act(
    facade,
    "follow",
    ({ base, view }) =>
      view.followReady
        ? { ...base, kind: "chatgpt.follow-readonly-conversation", prompt }
        : null,
    sending,
  );

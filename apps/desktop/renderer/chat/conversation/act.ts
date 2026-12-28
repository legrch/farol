// One command about the current turn, sent once.
import type { ReadConversationView } from "../../../../../src/pkg/product-settings/conversation";
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import { fenced, sameWindow, type Outcome } from "./model";

export type Turn = Readonly<{
  base: Readonly<{ operationId: string; handleId: string }>;
  view: ReadConversationView;
}>;

type Command = Parameters<RendererFacade["configure"]>[0];

/**
 * Sends what `command` makes of the latest turn. Nothing is sent where the
 * turn may not be acted on or `command` has nothing to say of it.
 */
export async function act(
  facade: RendererFacade,
  action: "observe" | "ack" | "follow",
  command: (turn: Turn) => Command | null,
  sending: () => void,
): Promise<Outcome> {
  const before = facade.getSnapshot();
  const retained = before.readConversation;
  const view = retained?.turns.at(-1)?.view;
  if (fenced(before) || !retained || !view || !sameWindow(retained, before))
    return { kind: "skipped" };
  const asked = command({
    base: { operationId: retained.operationId, handleId: view.handleId },
    view,
  });
  if (!asked) return { kind: "skipped" };
  sending();
  try {
    const result = await facade.configure(
      asked,
      `chat-readonly:${action}:${view.handleId}`,
    );
    return { kind: "answered", result };
  } catch {
    return { kind: "lost" };
  }
}

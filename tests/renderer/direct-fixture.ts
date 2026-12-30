import { published } from "../fixtures/steps";
import { settings } from "./fixture";
import { vi } from "vitest";
import type { RendererFacade } from "../../apps/desktop/renderer/contract/facade";
import type { WindowSnapshot } from "../../apps/desktop/renderer/contract/snapshot";
import { ConversationDraftStore } from "../../apps/desktop/renderer/chat/conversation/draft";

export const account = {
  buildId: "build",
  revision: 1,
  intention: "checked",
  value: { operationId: "operation", confirmationId: "confirmation" },
};

/** A window with a checked account; it answers every command applied. */
export function directFixture(over: object = {}) {
  let snapshot = {
    status: "current",
    buildId: "build",
    intents: { checked: { id: "checked", state: "applied" } },
    configuration: published(settings()),
    readPreview: null,
    readConversation: null,
    directChatPreview: account,
    ...over,
  } as unknown as WindowSnapshot;
  const log: string[] = [];
  const drafts = new ConversationDraftStore();
  const configure = vi.fn(async (_command: unknown, _intention: string) => {
    log.push("sent");
    return { id: "i", state: "applied" as const, code: null };
  });
  const facade = {
    getSnapshot: () => snapshot,
    configure,
    conversationDraft: drafts,
  } as unknown as RendererFacade;
  return {
    facade,
    configure,
    drafts,
    log,
    sending: () => void log.push("sending"),
    become: (next: object) => {
      snapshot = { ...snapshot, ...next };
    },
  };
}

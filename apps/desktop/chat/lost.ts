import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import type {
  DirectChatStart,
  GoReadonlyConversation,
  PendingChatGptAttachmentTask,
  PendingChatGptReadonlyTask,
} from "../configuration/ports";
import type { Cell } from "../host/cell";

// What an engine that is gone held of Chat, and the desktop with it: the one
// conversation, the account check before one, and the two previews. Only that
// engine could answer about them, so their commands were refused for the rest of
// the run, and with them every other Chat task and every update.
//
// A conversation may have sent its message. Its name is therefore kept, and each
// command that uses it is answered as unknown: never as refused, which says that
// nothing left. The next engine begins its own Chat journal and knows nothing of
// it, so another conversation is a new act of the owner, as after a relaunch.

// The commands that name one of them. The delivery of a result does not: that
// is the ledger's, which outlives the engine.
const naming: ReadonlySet<ProductConfigurationCommand["kind"]> = new Set([
  "chatgpt.inspect-chat-account",
  "chatgpt.start-conversation",
  "chatgpt.observe-readonly-conversation",
  "chatgpt.ack-readonly-conversation",
  "chatgpt.follow-readonly-conversation",
  "chatgpt.inspect-readonly-account",
  "chatgpt.approve-readonly-account",
  "chatgpt.submit-readonly-task",
  "chatgpt.cancel-readonly-task",
  "chatgpt.cancel-attachment-task",
]);
// What gives a preview up, which its engine did by ending.
const giving: ReadonlySet<ProductConfigurationCommand["kind"]> = new Set([
  "chatgpt.cancel-readonly-task",
  "chatgpt.cancel-attachment-task",
]);

export type LostChatPorts = Readonly<{
  conversation: Cell<GoReadonlyConversation | null>;
  directStart: Cell<DirectChatStart | null>;
  readonlyTask: Cell<PendingChatGptReadonlyTask | null>;
  attachmentTask: Cell<PendingChatGptAttachmentTask | null>;
  configurationFailure: (
    error: "CHATGPT_CONVERSATION_UNCONFIRMED",
  ) => ProductConfigurationResult;
  snapshot: () => ProductConfigurationResult["snapshot"];
}>;

export function createLostChat(ports: LostChatPorts) {
  const { conversation, directStart, readonlyTask, attachmentTask } = ports;
  // For the whole run: a late copy of a command may come at any time.
  const sent = new Set<string>();
  const unsent = new Set<string>();

  return Object.freeze({
    /**
     * Once the engine is gone and before Chat is admitted again. The desktop
     * admits a new conversation, a new preview and an update from here on. The
     * window is not told: it keeps the old conversation, its preview and the
     * intent that holds a new one off, until it is loaded again.
     */
    engineReplaced(): void {
      const held = conversation.get()?.operationId;
      if (held !== undefined) sent.add(held);
      // An attachment preview leaves its place before anything of it is sent.
      for (const preview of [readonlyTask.get(), attachmentTask.get()])
        if (preview && !sent.has(preview.operationId))
          unsent.add(preview.operationId);
      conversation.set(null);
      directStart.set(null);
      readonlyTask.set(null);
      attachmentTask.set(null);
    },
    /** The answer to a command about what went with its engine; else null. */
    answer(
      command: ProductConfigurationCommand,
    ): ProductConfigurationResult | null {
      if (!naming.has(command.kind) || !("operationId" in command)) return null;
      if (sent.has(command.operationId))
        return ports.configurationFailure("CHATGPT_CONVERSATION_UNCONFIRMED");
      // The next engine gives an unsent preview up as it starts.
      if (giving.has(command.kind) && unsent.has(command.operationId))
        return { ok: true, snapshot: ports.snapshot() };
      return null;
    },
  });
}

export type LostChat = ReturnType<typeof createLostChat>;

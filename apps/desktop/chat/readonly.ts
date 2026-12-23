import type { ReadAccountConfirmation } from "./verification";
import type {
  PendingChatGptAttachmentTask,
  PendingChatGptReadonlyTask,
  ReadonlyDiscard,
} from "../configuration/chatgpt";
import type { DesktopGoCore } from "../core/host";

// The two pending ChatGPT tasks the owner can still send, as the preview each
// one shows, and how a read-only preview is given up.
// Main keeps the pending read-only task as a `let`: the getter reads it afresh
// and the setter clears it, so a change made while a withdrawal waits is seen
// at the next read. The confirmations and the discard attempts are main's own
// WeakMaps, lent by reference: each is keyed by the pending task's identity, so
// a copy would never find the task, and the one discard attempt per task is
// what makes a repeated request the first attempt's own answer and never a
// second try.

export type { ReadonlyDiscard };

// How much of a file Go puts in a message: modules/chat/domain/read.
const MAX_CHATGPT_CONTEXT_CHARACTERS = 24_000;

type ReadonlyCore = Readonly<{
  readonlyTask: Pick<DesktopGoCore["readonlyTask"], "discard">;
}>;

export type ReadonlyHostPorts = Readonly<{
  goChatStartupProfile: () => object | null;
  desktopGoCore: () => ReadonlyCore | null;
  readonlyAccountConfirmations: Pick<
    WeakMap<
      PendingChatGptReadonlyTask,
      Pick<ReadAccountConfirmation, "projection">
    >,
    "get"
  >;
  readonlyDiscardAttempts: Pick<
    WeakMap<PendingChatGptReadonlyTask, Promise<ReadonlyDiscard>>,
    "delete" | "get" | "set"
  >;
  pendingChatGptReadonlyTask: () => PendingChatGptReadonlyTask | null;
  setPendingChatGptReadonlyTask: (
    value: PendingChatGptReadonlyTask | null,
  ) => void;
}>;

export function createReadonlyHost(ports: ReadonlyHostPorts) {
  const {
    goChatStartupProfile,
    desktopGoCore,
    readonlyAccountConfirmations,
    readonlyDiscardAttempts,
    pendingChatGptReadonlyTask,
    setPendingChatGptReadonlyTask,
  } = ports;

  function chatGptReadonlyTaskPreview(
    pending: PendingChatGptReadonlyTask,
  ): Readonly<Record<string, unknown>> {
    const account = readonlyAccountConfirmations.get(pending)?.projection();
    return {
      kind: "chatgpt.readonly-task-preview",
      sendAvailable: Boolean(goChatStartupProfile()),
      operationId: pending.operationId,
      workspaceId: pending.workspaceId,
      workspaceLabel: pending.workspaceLabel,
      relativePath: pending.relativePath,
      bytes: pending.bytes,
      contextCharacters: pending.contextCharacters,
      contextLimit: MAX_CHATGPT_CONTEXT_CHARACTERS,
      // A file that does not fit whole has no preview.
      contextTruncated: false,
      excludedPaths: pending.excludedPaths,
      expiresAt: pending.expiresAt,
      ...(account ? { account } : {}),
    };
  }

  function chatGptAttachmentTaskPreview(
    pending: PendingChatGptAttachmentTask,
  ): Readonly<Record<string, unknown>> {
    return {
      kind: "chatgpt.attachment-task-preview",
      operationId: pending.operationId,
      attachments: pending.attachments.attachments.map(
        ({ stagedPath: _stagedPath, ...attachment }) => attachment,
      ),
      totalBytes: pending.attachments.attachments.reduce(
        (total, attachment) => total + attachment.bytes,
        0,
      ),
      expiresAt: pending.expiresAt,
    };
  }

  // Go takes its read intent back first, and only then gives the task up.
  async function withdrawGoReadonlyAdmission(
    operationId: string,
  ): Promise<ReadonlyDiscard> {
    const review = {
      status: "kept",
      code: "CHATGPT_TASK_REQUIRES_REVIEW",
    } as const;
    try {
      const answer = await desktopGoCore()?.readonlyTask.discard(operationId);
      if (!answer || answer.status === "unknown") return review;
      if (answer.status === "done") return { status: "done" };
      return answer.code === "CHATGPT_CONVERSATION_REFUSED" ||
        answer.code === "CHATGPT_TASK_IN_PROGRESS"
        ? { status: "kept", code: answer.code }
        : review;
    } catch {
      return review;
    }
  }

  function discardPreparedReadonlyTask(
    pending: PendingChatGptReadonlyTask,
  ): Promise<ReadonlyDiscard> {
    const previous = readonlyDiscardAttempts.get(pending);
    if (previous) return previous;
    // The attempt is retained, also a failed one: UI repetition is not a retry.
    // Only a preview that is known to be untouched may be discarded later.
    const result = Promise.resolve().then(
      async (): Promise<ReadonlyDiscard> => {
        const answer = await withdrawGoReadonlyAdmission(pending.operationId);
        if (answer.status === "done") {
          if (pendingChatGptReadonlyTask() === pending)
            setPendingChatGptReadonlyTask(null);
        } else if (answer.code !== "CHATGPT_TASK_REQUIRES_REVIEW")
          readonlyDiscardAttempts.delete(pending);
        return answer;
      },
    );
    readonlyDiscardAttempts.set(pending, result);
    return result;
  }

  return {
    chatGptReadonlyTaskPreview,
    chatGptAttachmentTaskPreview,
    withdrawGoReadonlyAdmission,
    discardPreparedReadonlyTask,
  };
}

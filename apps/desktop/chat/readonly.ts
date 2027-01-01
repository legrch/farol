import type { ReadAccountConfirmation } from "./account/verification";
import type {
  PendingChatGptReadonlyTask,
  ReadonlyDiscard,
} from "../configuration/chatgpt";
import type { DesktopGoCore } from "../core/host";

// The pending read-only task the owner can still send, as the preview it shows,
// and how that preview is given up.
// Main keeps the pending read-only task as a `let`: the getter reads it afresh
// and the setter clears it, so a change made while a withdrawal waits is seen
// at the next read. The confirmations and the discard attempts are main's own
// WeakMaps, lent by reference: each is keyed by the pending task's identity, so
// a copy would never find the task. A request that meets a discard under way
// shares its answer; a blocked answer stays with the preview,
// and after "again" the next request asks Go once more.

export type { ReadonlyDiscard };

// How much of a file Go puts in a message: apps/engine/modules/chat/domain/read.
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

  // Go takes its read intent back first, and only then gives the task up. It
  // does so once and answers a later question from what it knows, so after a lost
  // reply it may be asked again.
  async function withdrawGoReadonlyAdmission(
    operationId: string,
  ): Promise<ReadonlyDiscard> {
    const review = {
      status: "kept",
      next: "again",
      code: "CHATGPT_TASK_REQUIRES_REVIEW",
    } as const;
    try {
      const answer = await desktopGoCore()?.readonlyTask.discard(operationId);
      if (answer?.status !== "done" || answer.value.operationId !== operationId)
        return review;
      const { next, code } = answer.value;
      if (next === "discarded") return { status: "done" };
      if (
        code === "CHATGPT_CONVERSATION_REFUSED" ||
        code === "CHATGPT_TASK_IN_PROGRESS"
      )
        return { status: "kept", next, code };
      return review;
    } catch {
      return review;
    }
  }

  function discardPreparedReadonlyTask(
    pending: PendingChatGptReadonlyTask,
  ): Promise<ReadonlyDiscard> {
    const previous = readonlyDiscardAttempts.get(pending);
    if (previous) return previous;
    // Keep a blocked answer with its preview, including for cleanup.
    const result = Promise.resolve().then(
      async (): Promise<ReadonlyDiscard> => {
        const answer = await withdrawGoReadonlyAdmission(pending.operationId);
        if (answer.status === "kept" && answer.next === "again")
          readonlyDiscardAttempts.delete(pending);
        if (
          answer.status === "done" &&
          pendingChatGptReadonlyTask() === pending
        )
          setPendingChatGptReadonlyTask(null);
        return answer;
      },
    );
    readonlyDiscardAttempts.set(pending, result);
    return result;
  }

  return {
    chatGptReadonlyTaskPreview,
    discardPreparedReadonlyTask,
  };
}

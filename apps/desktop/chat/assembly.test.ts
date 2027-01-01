import { describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({ app: {}, dialog: {} }));

import { chatTaskCells, recoveryCells } from "../host/state";
import { assembleChatTasks, type ChatAssemblyPorts } from "./assembly";

// The two ChatGPT hosts over fake owners and the real cells.

function fixture() {
  const recovery = recoveryCells();
  const chatTask = chatTaskCells();
  const discard = vi.fn(async (operationId: string) => ({
    status: "done",
    value: { operationId, next: "discarded" },
  }));
  const readonlyDiscardAttempts = new WeakMap();
  const tasks = assembleChatTasks({
    recovery,
    chatTask,
    goChatStartupProfile: () => null,
    desktopGoCore: () => ({ readonlyTask: { discard } }),
    goReadonlyConversation: () => null,
    directChatStart: () => null,
    chatGptRoute: () => null,
    readonlyAccountConfirmations: new WeakMap(),
    readonlyDiscardAttempts,
  } as unknown as ChatAssemblyPorts);
  return { tasks, chatTask, discard };
}

describe("chat task assembly", () => {
  it("clears the pending read-only task it discarded, once", async () => {
    const { tasks, chatTask, discard } = fixture();
    const pending = { operationId: "op" } as never;
    chatTask.readonlyTask.set(pending);
    const first = tasks.discardPreparedReadonlyTask(pending);
    const second = tasks.discardPreparedReadonlyTask(pending);
    await expect(Promise.all([first, second])).resolves.toEqual([
      { status: "done" },
      { status: "done" },
    ]);
    expect(discard).toHaveBeenCalledTimes(1);
    expect(chatTask.readonlyTask.get()).toBeNull();
  });
});

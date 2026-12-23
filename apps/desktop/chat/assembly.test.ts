import { describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({ app: {}, dialog: {} }));

import { chatTaskCells, recoveryCells } from "../host/state";
import { assembleChatTasks, type ChatAssemblyPorts } from "./assembly";

// The two ChatGPT hosts over fake owners and the real cells.

function fixture() {
  const recovery = recoveryCells();
  const chatTask = chatTaskCells();
  const discardPrepared = vi.fn(async () => ({
    status: "done" as const,
    value: {} as never,
  }));
  const readonlyDiscardAttempts = new WeakMap();
  const tasks = assembleChatTasks({
    recovery,
    chatTask,
    operationLedger: { discard: discardPrepared },
    goChatStartupProfile: () => null,
    desktopGoCore: () => null,
    goReadonlyConversation: () => null,
    directChatStart: () => null,
    chatGptRoute: () => null,
    readonlyAccountConfirmations: new WeakMap(),
    readonlyDiscardAttempts,
  } as unknown as ChatAssemblyPorts);
  return { tasks, chatTask, discardPrepared };
}

describe("chat task assembly", () => {
  it("discards a prepared task through the ledger", async () => {
    const { tasks, discardPrepared } = fixture();
    await expect(tasks.discardPreparedChatGptTask("op")).resolves.toMatchObject(
      {
        status: "done",
      },
    );
    expect(discardPrepared).toHaveBeenCalledTimes(1);
  });

  it("clears the pending read-only task it discarded, once", async () => {
    const { tasks, chatTask, discardPrepared } = fixture();
    const pending = { operationId: "op", go: undefined } as never;
    chatTask.readonlyTask.set(pending);
    const first = tasks.discardPreparedReadonlyTask(pending);
    const second = tasks.discardPreparedReadonlyTask(pending);
    await expect(Promise.all([first, second])).resolves.toEqual([
      { status: "done" },
      { status: "done" },
    ]);
    expect(discardPrepared).toHaveBeenCalledTimes(1);
    expect(chatTask.readonlyTask.get()).toBeNull();
  });
});

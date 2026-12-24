import { describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({ app: {}, dialog: {} }));

import {
  createConfigurationObserved,
  type ConfigurationObservedPorts,
} from "../configuration/observed";
import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";
import { chatHostCells, chatTaskCells } from "../host/state";
import { assembleChatTasks, type ChatAssemblyPorts } from "./assembly";
import { createLostChat } from "./lost";

// The real cells, and the command entry over them. No engine is involved: what
// a replaced one says of its journal is Go's own test.

const operationId = "00000000-0000-4000-8000-000000000001";
const other = "00000000-0000-4000-8000-000000000002";
const id = "00000000-0000-4000-8000-000000000003";

const snapshot = { status: "error", error: "SETTINGS_READ_FAILED" } as const;
const failure = (error: string) =>
  ({ ok: false, error, snapshot }) as ProductConfigurationResult;

function fixture() {
  const chat = chatHostCells();
  const chatTask = chatTaskCells();
  const lostChat = createLostChat({
    conversation: chat.readonlyConversation,
    directStart: chat.directStart,
    readonlyTask: chatTask.readonlyTask,
    attachmentTask: chatTask.attachmentTask,
    configurationFailure: failure,
    snapshot: () => snapshot,
  });
  // Where a command goes that nothing before its owner answers.
  const passed = vi.fn(async () => failure("CHATGPT_CONVERSATION_REFUSED"));
  const observed = createConfigurationObserved({
    configureNewProductRequest: passed,
    configurationFailure: failure,
    directChatStart: chat.directStart.get,
    goReadonlyConversation: chat.readonlyConversation.get,
    pendingChatGptReadonlyTask: chatTask.readonlyTask.get,
    readonlyAccountCommands: {
      run: (_command: never, run: () => unknown) => run(),
    },
    lostChat,
  } as unknown as ConfigurationObservedPorts);
  const discard = vi.fn(async () => ({ status: "unknown", code: "lost" }));
  const tasks = assembleChatTasks({
    chatTask,
    desktopGoCore: () => ({ readonlyTask: { discard } }),
    goReadonlyConversation: chat.readonlyConversation.get,
    directChatStart: chat.directStart.get,
    retainedConversation: { refusal: () => null },
    configurationFailure: failure,
    readonlyAccountConfirmations: new WeakMap(),
    readonlyDiscardAttempts: new WeakMap(),
  } as unknown as ChatAssemblyPorts);
  const started = Promise.resolve(failure("CHATGPT_CONVERSATION_REFUSED"));
  return {
    chat,
    chatTask,
    lostChat,
    passed,
    tasks,
    discard,
    ask: observed.configureProductObserved,
    converse: (pending: object | null = null) =>
      chat.readonlyConversation.set({
        pending,
        operationId,
        start: started,
      } as never),
    inspect: (start?: object) =>
      chat.directStart.set({
        operationId,
        inspection: Promise.resolve(failure("CHATGPT_TASK_IN_PROGRESS")),
        ...(start ? { start } : {}),
      } as never),
    preview: () => {
      const pending = { operationId } as never;
      chatTask.readonlyTask.set(pending);
      return pending;
    },
  };
}

const start = {
  kind: "chatgpt.start-conversation",
  operationId,
  confirmationId: id,
  prompt: "hello",
} as const;
const cancel = { kind: "chatgpt.cancel-readonly-task", operationId } as const;
const submit = {
  kind: "chatgpt.submit-readonly-task",
  operationId,
  attemptId: id,
} as const;

describe("the Chat of an engine that is gone", () => {
  it("lets another Chat task begin", () => {
    const f = fixture();
    f.converse();
    f.inspect({ command: start });
    expect(f.tasks.chatGptConversationAdmissionFailure()).toMatchObject({
      error: "CHATGPT_TASK_IN_PROGRESS",
    });
    f.lostChat.engineReplaced();
    expect(f.tasks.chatGptConversationAdmissionFailure()).toBeNull();
  });

  it.each([
    { kind: "chatgpt.inspect-chat-account", operationId },
    start,
    { ...start, prompt: "hello again" },
    {
      kind: "chatgpt.observe-readonly-conversation",
      operationId,
      handleId: id,
      cursor: "0",
    },
    {
      kind: "chatgpt.ack-readonly-conversation",
      operationId,
      handleId: id,
      resultId: id,
      cursor: "0",
    },
    {
      kind: "chatgpt.follow-readonly-conversation",
      operationId,
      handleId: id,
      prompt: "and then?",
    },
    submit,
    cancel,
  ])(
    "answers $kind of a conversation as unknown, however often",
    async (command) => {
      const f = fixture();
      f.converse(f.preview());
      f.inspect({ command: start, promise: Promise.resolve(failure("x")) });
      f.lostChat.engineReplaced();
      // A second loss forgets nothing of the first.
      f.lostChat.engineReplaced();
      for (let times = 0; times < 2; times += 1)
        await expect(f.ask(command)).resolves.toMatchObject({
          ok: false,
          error: "CHATGPT_CONVERSATION_UNCONFIRMED",
        });
      expect(f.passed).not.toHaveBeenCalled();
    },
  );

  it("leaves another conversation, and the delivery of a result, to their owners", async () => {
    const f = fixture();
    f.converse();
    f.lostChat.engineReplaced();
    await f.ask({ ...start, operationId: other });
    await f.ask({ kind: "chatgpt.ack-task-result", operationId });
    expect(f.passed).toHaveBeenCalledTimes(2);
  });

  it("keeps nothing unknown of an account check that sent nothing", async () => {
    const f = fixture();
    f.inspect();
    f.lostChat.engineReplaced();
    expect(f.chat.directStart.get()).toBeNull();
    await expect(f.ask(start)).resolves.toMatchObject({
      error: "CHATGPT_CONVERSATION_REFUSED",
    });
    expect(f.passed).toHaveBeenCalledOnce();
  });

  it("gives an unsent preview up, also where its discard was never answered", async () => {
    const f = fixture();
    const pending = f.preview();
    const kept = { status: "kept", code: "CHATGPT_TASK_REQUIRES_REVIEW" };
    for (let times = 0; times < 2; times += 1)
      await expect(
        f.tasks.discardPreparedReadonlyTask(pending),
      ).resolves.toEqual(kept);
    expect(f.discard).toHaveBeenCalledOnce();
    f.lostChat.engineReplaced();
    expect(f.chatTask.readonlyTask.get()).toBeNull();
    await expect(f.ask(cancel)).resolves.toEqual({ ok: true, snapshot });
    expect(f.passed).not.toHaveBeenCalled();
    // It was not sent, and is not offered again.
    await expect(f.ask(submit)).resolves.toMatchObject({
      error: "CHATGPT_CONVERSATION_REFUSED",
    });
  });

  it("gives an unsent attachment preview up", async () => {
    const f = fixture();
    f.chatTask.attachmentTask.set({ operationId } as never);
    f.lostChat.engineReplaced();
    expect(f.chatTask.attachmentTask.get()).toBeNull();
    const attachment = { kind: "chatgpt.cancel-attachment-task" } as const;
    await expect(f.ask({ ...attachment, operationId })).resolves.toEqual({
      ok: true,
      snapshot,
    });
    expect(f.passed).not.toHaveBeenCalled();
    // One it does not know, and a Send of the lost one, are their owner's.
    await f.ask({ ...attachment, operationId: other });
    await f.ask({ kind: "chatgpt.submit-attachment-task", operationId });
    expect(f.passed).toHaveBeenCalledTimes(2);
  });
});

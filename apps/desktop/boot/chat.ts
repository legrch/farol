import { dialog } from "electron";
import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";
import type { PendingChatGptReadonlyTask } from "../configuration/chatgpt";
import { assembleChatTasks } from "../chat/assembly";
import { readonlyAccountCurrent as readonlyAccountCurrentCheck } from "../chat/current";
import { ReadAccountCommands } from "../chat/commands";
import { createLostChat } from "../chat/lost";
import type { ReadonlyDiscard } from "../chat/readonly";
import type { ReadAccountConfirmation } from "../chat/verification";
import type { DesktopBase } from "./base";
import type { ServiceStep } from "./services";

// The retained conversation and pending read-only task hosts, and what the
// read-only account lane remembers about them.

export function composeChat(
  base: DesktopBase,
  services: Pick<ServiceStep, "preparedTasks" | "retainedConversation">,
) {
  const { cells } = base;
  const { activeDesktopIdentity, buildIdentity } = base.environment;
  const readonlyAccountCommands = new ReadAccountCommands();
  const readonlyAccountConfirmations = new WeakMap<
    PendingChatGptReadonlyTask,
    ReadAccountConfirmation
  >();
  const readonlyDiscardAttempts = new WeakMap<
    PendingChatGptReadonlyTask,
    Promise<ReadonlyDiscard>
  >();
  const deepTestRequests = new Map<
    string,
    {
      taskId: string;
      test: "connection" | "deep";
      promise: Promise<ProductConfigurationResult>;
    }
  >();
  const deepTestAcknowledgements = new Map<
    string,
    Promise<ProductConfigurationResult>
  >();
  // See apps/desktop/chat/assembly.ts.
  const chatTasks = assembleChatTasks({
    chatTask: cells.chatTask,
    retainedConversation: services.retainedConversation,
    chatGptRoute: cells.chat.route.get,
    goReadonlyConversation: cells.chat.readonlyConversation.get,
    directChatStart: cells.chat.directStart.get,
    goChatStartupProfile: cells.chat.startupProfile.get,
    desktopGoCore: cells.desk.goCore.get,
    readonlyAccountConfirmations,
    readonlyDiscardAttempts,
    window: cells.view.window.get,
    activeDesktopIdentity,
    buildIdentity,
    configurationFailure: base.configurationFailure,
    showOpenDialog: (owner, options) => dialog.showOpenDialog(owner, options),
    env: process.env,
  });
  const readonlyAccountCurrent = readonlyAccountCurrentCheck({
    configuration: cells.desk.configuration.get,
    pendingTask: cells.chatTask.readonlyTask.get,
    chatGptRoute: cells.chat.route.get,
    desktopGoCore: cells.desk.goCore.get,
    preparedTasks: services.preparedTasks,
    buildId: buildIdentity.buildId,
  });

  const lostChat = createLostChat({
    conversation: cells.chat.readonlyConversation,
    directStart: cells.chat.directStart,
    readonlyTask: cells.chatTask.readonlyTask,
    attachmentTask: cells.chatTask.attachmentTask,
    configurationFailure: base.configurationFailure,
    snapshot: () => cells.desk.configuration.get()!.snapshot(),
  });

  return {
    lostChat,
    readonlyAccountCommands,
    readonlyAccountConfirmations,
    deepTestRequests,
    deepTestAcknowledgements,
    ...chatTasks,
    readonlyAccountCurrent,
  };
}

export type ChatStep = ReturnType<typeof composeChat>;

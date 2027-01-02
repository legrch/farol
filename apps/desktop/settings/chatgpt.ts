import type { ProductConfigurationResult } from "../ipc/configuration/contract";
import { createChatgptSignin } from "./signin";
import { createChatgptBrowser } from "./browser";
import { createChatgptConversation } from "../chat/account/conversation";
import { createChatgptReadonly } from "../chat/preview/commands";
import type {
  ChatgptConfigurationCommand,
  ConfigurationChatgptPorts,
} from "./conversation";

export type {
  ChatgptConfigurationCommand,
  ConfigurationChatgptPorts,
  DirectChatStart,
  GoReadonlyConversation,
  PendingChatGptReadonlyTask,
  ReadonlyDiscard,
} from "./conversation";

// The commands that write what Quit waits for. The preview's own holds a file
// picker open and writes only before the claim, in one call.
const writing: ReadonlySet<ChatgptConfigurationCommand["kind"]> = new Set([
  "chatgpt.submit-readonly-task",
  "chatgpt.cancel-readonly-task",
  "chatgpt.ack-task-result",
  "chatgpt.reset-conversation",
]);

export function createConfigurationChatgpt(ports: ConfigurationChatgptPorts) {
  const signin = createChatgptSignin(ports);

  const browser = createChatgptBrowser(ports);

  const conversation = createChatgptConversation(ports);

  const readonly = createChatgptReadonly(ports);

  // Main retains parsed-command admission and its settings-availability guard.
  function configureAdmittedChatgpt(
    command: ChatgptConfigurationCommand,
  ): Promise<ProductConfigurationResult> {
    if (!writing.has(command.kind)) return configure(command);
    return ports.operationLedger.operation(
      () => configure(command),
      () => ports.configurationFailure("CHATGPT_TASK_JOURNAL_FAILED"),
    );
  }

  async function configure(
    command: ChatgptConfigurationCommand,
  ): Promise<ProductConfigurationResult> {
    switch (command.kind) {
      case "chatgpt.inspect-chat-account":
      case "chatgpt.start-conversation":
      case "chatgpt.observe-readonly-conversation":
      case "chatgpt.ack-readonly-conversation":
      case "chatgpt.follow-readonly-conversation":
      case "chatgpt.recover-task-result":
      case "chatgpt.reset-conversation":
      case "chatgpt.ack-task-result":
        return conversation.configureConversation(command);
      case "chatgpt.open-sign-in":
      case "chatgpt.observe-sign-in":
      case "chatgpt.verify":
      case "chatgpt.sign-in-return":
      case "chatgpt.verification-return":
        return signin.configureSignin(command);
      case "chatgpt.present-browser":
      case "chatgpt.open-browser":
        return browser.configureBrowser(command);
      case "chatgpt.prepare-readonly-task":
      case "chatgpt.inspect-readonly-account":
      case "chatgpt.approve-readonly-account":
      case "chatgpt.submit-readonly-task":
      case "chatgpt.cancel-readonly-task":
        return readonly.configureReadonly(command);
    }
  }

  return Object.freeze({ configureAdmittedChatgpt });
}

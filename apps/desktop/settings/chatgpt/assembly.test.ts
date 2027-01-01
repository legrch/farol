import { expect, it, vi } from "vitest";
import { recoveryCells, signInCells } from "../../host/state";
import { assembleChatgpt } from "./assembly";

it("asks for the workspace picker only with the ChatGPT commands", () => {
  const workspaceFiles = vi.fn(() => ({}));
  const chat = assembleChatgpt(
    {} as never,
    {
      recovery: recoveryCells(),
      signIn: signInCells(),
      workspaceFiles,
    } as never,
  );
  expect(workspaceFiles).not.toHaveBeenCalled();
  expect(chat.configurationChatgpt()).toBe(chat.configurationChatgpt());
  expect(workspaceFiles).toHaveBeenCalledTimes(1);
});

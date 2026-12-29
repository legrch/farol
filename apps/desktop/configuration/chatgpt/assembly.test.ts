import { expect, it, vi } from "vitest";
import { recoveryCells, signInCells } from "../../host/state";
import { assembleChatgpt } from "./assembly";

it("keeps the deep test independent of the lazy workspace picker", () => {
  const workspaceFiles = vi.fn(() => ({}));
  const chat = assembleChatgpt(
    {} as never,
    {
      recovery: recoveryCells(),
      signIn: signInCells(),
      workspaceFiles,
    } as never,
  );
  expect(chat.configurationDeep()).toBe(chat.configurationDeep());
  expect(workspaceFiles).not.toHaveBeenCalled();
  expect(chat.configurationChatgpt()).toBe(chat.configurationChatgpt());
  expect(workspaceFiles).toHaveBeenCalledTimes(1);
});

import { act } from "react";
import { expect, it, vi } from "vitest";
import { mountChatHook } from "../../../../../tests/renderer/chat-hook";
import { useArchiveReader } from "./reader";

it("keeps the first page closed after an unknown read", async () => {
  const api = {
    list: vi.fn(async () => {
      throw Error("lost");
    }),
    read: vi.fn(),
  };
  const screen = await mountChatHook(() => useArchiveReader(api, true));
  await act(async () => {
    screen.current.load();
    screen.current.load();
  });
  expect(screen.current.failed).toBe(true);
  expect(screen.current.loaded).toBe(false);
  await act(async () => screen.current.load());
  expect(api.list.mock.calls).toHaveLength(1);
});

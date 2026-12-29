import { act } from "react";
import { expect, it, vi } from "vitest";
import { mountChatHook } from "../../../../../tests/renderer/chat-hook";
import { deferred } from "../../../../../tests/renderer/fixture";
import type { HistoryPage } from "./list";
import { useHistoryReader } from "./reader";

it("does not display a delayed page in a newer epoch", async () => {
  const page = deferred<HistoryPage>();
  const api = { list: vi.fn(() => page.promise), read: vi.fn() };
  const context = { profileId: "profile", backendGeneration: "current" };
  let epoch = 1;
  const screen = await mountChatHook(() =>
    useHistoryReader(api, context, epoch),
  );
  await act(async () => screen.current.turn(0));
  epoch++;
  await screen.render();
  await act(async () =>
    page.resolve({
      context,
      value: { kind: "page", offset: 0, total: 0, entries: [] },
    }),
  );
  expect(screen.current.pending).toBe(false);
  expect(screen.current.visiblePage).toBeNull();
  expect(api.list).toHaveBeenCalledOnce();
});

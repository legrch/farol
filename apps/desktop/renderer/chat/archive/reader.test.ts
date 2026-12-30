import { act } from "react";
import { expect, it, vi } from "vitest";
import { mountChatHook } from "../../../../../tests/renderer/chat-hook";
import {
  storedPage,
  storedReply,
  storedSummary,
} from "../../../../../tests/fixtures/recovery-archive";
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

it("loads another page and opens its reply after a successful list", async () => {
  const first = Array.from({ length: 32 }, (_, i) => storedSummary(i + 1));
  const cursor = first[31]!.key;
  const last = storedSummary(33);
  const api = {
    list: vi.fn(async (after: string) => {
      const entries = after ? [last] : first;
      return {
        kind: "archive-list" as const,
        after,
        ...storedPage(entries, after ? "" : cursor),
        entries,
      };
    }),
    read: vi.fn(async () => ({
      kind: "archive-read" as const,
      ...storedReply(last),
    })),
  };
  const screen = await mountChatHook(() => useArchiveReader(api, true));
  await act(async () => screen.current.load());
  expect(screen.current.hasMore).toBe(true);
  await act(async () => screen.current.load());
  expect(api.list.mock.calls).toEqual([[""], [cursor]]);
  expect(screen.current.rows).toEqual([...first, last]);
  expect(screen.current.hasMore).toBe(false);
  await act(async () => screen.current.open(last));
  expect(api.read).toHaveBeenCalledWith(last.key, last.digest);
  expect(screen.current.reply?.summary).toEqual(last);
  expect(screen.current.disabled).toBe(false);
});

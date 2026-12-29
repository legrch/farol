import { act } from "react";
import { expect, it, vi } from "vitest";
import { mountChatHook } from "../../../../tests/renderer/chat-hook";
import { snapshot } from "../../../../tests/renderer/adopt-fixture";
import { usePending } from "./pending";

it("holds dispatch before render and ignores a skipped action's message", async () => {
  const screen = await mountChatHook(() => usePending(snapshot(), "readonly"));
  const probe = vi.fn(async () => ({ kind: "skipped" as const }));
  await act(async () => {
    const { perform } = screen.current;
    const first = perform(
      async (sending) => {
        sending();
        return {
          kind: "answered" as const,
          result: { id: "first", state: "applied" as const, code: null },
        };
      },
      () => "Done",
    );
    await perform(probe, () => "unexpected");
    await first;
  });
  expect(probe).not.toHaveBeenCalled();
  await screen.current.perform(probe, () => "unexpected", "Skipped");
  expect(probe).toHaveBeenCalledOnce();
  expect(screen.current.pending).toBe(false);
  expect(screen.current.message).toBe("Done");
});

import { expect, it, vi } from "vitest";
import { followGuide } from "./guide.ts";

const request = {
  operationId: "one",
  workspaceId: "work",
  folderIds: ["work"],
  generation: "7",
  connectorGeneration: "4",
  buildId: "a".repeat(64),
  credential: "missing",
} as const;

it.each(["one", "foreign"])(
  "follows a running guide and checks the final operation ID %s",
  async (operationId) => {
    const reply = (state: string, id: string) => ({
      status: "done",
      answer: {
        status: "done",
        state,
        operationId: id,
        leftStopped: false,
        reconnected: false,
      },
    });
    const ask = vi
      .fn()
      .mockResolvedValueOnce(reply("running", "one"))
      .mockResolvedValueOnce(reply("done", operationId));
    const refresh = vi.fn(async () => {});
    const result = await followGuide({ ask, refresh }, request);
    if (operationId === "one")
      expect(result.answer).toMatchObject({
        operationId: "one",
        state: "done",
      });
    else expect(result).toEqual({ status: "unknown" });
    expect(ask.mock.calls.map(([method]) => method)).toEqual([
      "computer.folder.guide",
      "computer.folder.guide.observe",
    ]);
    expect(refresh).toHaveBeenCalledOnce();
  },
);

it("never resubmits a guide to a replacement engine", async () => {
  const ask = vi.fn().mockResolvedValue({ status: "unknown", gone: true });
  const refresh = vi.fn(async () => {});
  expect(await followGuide({ ask, refresh }, request)).toEqual({
    status: "unknown",
  });
  expect(ask).toHaveBeenCalledOnce();
  expect(refresh).toHaveBeenCalledOnce();
});

it.each(["running", "stalled"])(
  "bounds the whole foreground wait for a %s guide",
  async (mode) => {
    vi.useFakeTimers();
    try {
      const ask = vi.fn().mockImplementation(() =>
        mode === "running"
          ? Promise.resolve({
              status: "done",
              answer: { operationId: "one", state: "running" },
            })
          : new Promise(() => {}),
      );
      const refresh = vi.fn(async () => {});
      const result = followGuide({ ask, refresh }, request);
      await vi.advanceTimersByTimeAsync(180_000);
      expect(await result).toEqual({ status: "unknown" });
      expect(
        ask.mock.calls.filter(([method]) => method === "computer.folder.guide"),
      ).toHaveLength(1);
      const calls = ask.mock.calls.length;
      if (mode === "running") expect(calls).toBeGreaterThan(2);
      await vi.advanceTimersByTimeAsync(1000);
      expect(ask).toHaveBeenCalledTimes(calls);
    } finally {
      vi.useRealTimers();
    }
  },
);

it("leaves a lost progress read without a fabricated answer", async () => {
  const ask = vi
    .fn()
    .mockResolvedValueOnce({
      status: "done",
      answer: { operationId: "one", state: "running" },
    })
    .mockResolvedValueOnce({ status: "unknown" });
  expect(await followGuide({ ask, refresh: async () => {} }, request)).toEqual({
    status: "unknown",
  });
  expect(ask).toHaveBeenCalledTimes(2);
});

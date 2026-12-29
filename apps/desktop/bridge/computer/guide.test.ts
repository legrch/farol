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
    expect(result.answer).toMatchObject({
      operationId: "one",
      state: operationId === "one" ? "done" : "unknown",
    });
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
  expect((await followGuide({ ask, refresh }, request)).answer?.state).toBe(
    "unknown",
  );
  expect(ask).toHaveBeenCalledOnce();
  expect(refresh).toHaveBeenCalledOnce();
});

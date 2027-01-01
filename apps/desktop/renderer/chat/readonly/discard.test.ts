import { expect, it } from "vitest";
import {
  applied,
  bound,
  previewFixture,
  retained,
} from "../../../../../tests/renderer/preview-fixture";
import { discard } from "./discard";

const held = { readPreview: retained(), intents: applied };

it("sends its one command for the bound preview", async () => {
  const f = previewFixture(held);
  expect(await discard(f.facade, f.sending)).toMatchObject({
    kind: "answered",
  });
  expect(f.log).toEqual(["sending", "sent"]);
  expect(f.configure.mock.calls).toEqual([
    [
      { kind: "chatgpt.cancel-readonly-task", operationId: "operation" },
      `chat-readonly:discard:${bound}`,
    ],
  ]);
});

it("reports a lost reply without sending again", async () => {
  const f = previewFixture(held);
  f.configure.mockRejectedValueOnce(new Error("lost"));
  expect(await discard(f.facade, f.sending)).toEqual({ kind: "lost" });
  expect(f.configure).toHaveBeenCalledTimes(1);
});

it.each([
  ["no preview is bound", { readPreview: null }],
  ["the window is stale", { status: "stale" }],
  [
    "it was already asked",
    {
      intents: {
        ...applied,
        [`chat-readonly:discard:${bound}`]: { id: "i", state: "refused" },
      },
    },
  ],
])("sends nothing where %s", async (_name, over) => {
  const f = previewFixture({ ...held, ...over });
  expect(await discard(f.facade, f.sending)).toEqual({ kind: "skipped" });
  expect(f.log).toEqual([]);
});

it("requires the operation and the intention of the bound preview before another click", async () => {
  const id = `chat-readonly:discard:${bound}`;
  const attempt = {
    id,
    state: "refused",
    code: "CHATGPT_TASK_IN_PROGRESS",
    discard: { operationId: "operation", next: "again" },
  };
  for (const foreign of [
    { ...attempt, id: "other" },
    { ...attempt, discard: { ...attempt.discard, operationId: "other" } },
    { ...attempt, state: "unknown" },
    { ...attempt, state: "pending" },
    { ...attempt, discard: { ...attempt.discard, next: "blocked" } },
  ]) {
    const f = previewFixture({
      ...held,
      intents: { ...applied, [id]: foreign },
    });
    expect(await discard(f.facade, f.sending)).toEqual({ kind: "skipped" });
    expect(f.log).toEqual([]);
  }
  const f = previewFixture({ ...held, intents: { ...applied, [id]: attempt } });
  expect(await discard(f.facade, f.sending)).toMatchObject({
    kind: "answered",
  });
});

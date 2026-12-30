import { expect, it } from "vitest";
import {
  applied,
  previewFixture,
  retained,
} from "../../../../../tests/renderer/preview-fixture";
import { send } from "./send";

const held = { readPreview: retained("approved"), intents: applied };

it("sends its one command for the bound preview", async () => {
  const f = previewFixture(held);
  expect(await send(f.facade, f.sending)).toMatchObject({ kind: "answered" });
  expect(f.log).toEqual(["sending", "sent"]);
  expect(f.configure.mock.calls).toEqual([
    [
      {
        kind: "chatgpt.submit-readonly-task",
        operationId: "operation",
        attemptId: expect.any(String),
      },
      "chat-readonly:send:operation",
    ],
  ]);
});

it("reports a lost reply without sending again", async () => {
  const f = previewFixture(held);
  f.configure.mockRejectedValueOnce(new Error("lost"));
  expect(await send(f.facade, f.sending)).toEqual({ kind: "lost" });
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
        ["chat-readonly:send:operation"]: { id: "i", state: "refused" },
      },
    },
  ],
  [
    "the account is not there yet or already",
    { readPreview: retained("observed") },
  ],
])("sends nothing where %s", async (_name, over) => {
  const f = previewFixture({ ...held, ...over });
  expect(await send(f.facade, f.sending)).toEqual({ kind: "skipped" });
  expect(f.log).toEqual([]);
});

it("sends again after a settled busy refusal", async () => {
  const f = previewFixture({
    ...held,
    intents: {
      ...applied,
      "chat-readonly:send:operation": {
        id: "i",
        state: "refused",
        code: "CHATGPT_CONVERSATION_BUSY",
        readPreview: {
          operationId: "operation",
          attemptId: "click",
          prepareIntention: "prepare",
          next: "busy" as const,
        },
      },
    },
  });
  expect(await send(f.facade, f.sending)).toMatchObject({ kind: "answered" });
});

it("cannot dispatch a stale engine preview directly", async () => {
  const f = previewFixture({ ...held, engineRestarts: 1 });
  expect(await send(f.facade, f.sending)).toEqual({ kind: "skipped" });
  expect(f.log).toEqual([]);
});

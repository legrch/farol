import { expect, it } from "vitest";
import {
  applied,
  bound,
  previewFixture,
  retained,
} from "../../../../../tests/renderer/preview-fixture";
import { inspect } from "./inspect";

const held = { readPreview: retained(), intents: applied };

it("sends its one command for the bound preview", async () => {
  const f = previewFixture(held);
  expect(await inspect(f.facade, f.sending)).toMatchObject({
    kind: "answered",
  });
  expect(f.log).toEqual(["sending", "sent"]);
  expect(f.configure.mock.calls).toEqual([
    [
      { kind: "chatgpt.inspect-readonly-account", operationId: "operation" },
      `chat-readonly:inspect:${bound}`,
    ],
  ]);
});

it("reports a lost reply without sending again", async () => {
  const f = previewFixture(held);
  f.configure.mockRejectedValueOnce(new Error("lost"));
  expect(await inspect(f.facade, f.sending)).toEqual({ kind: "lost" });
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
        [`chat-readonly:inspect:${bound}`]: { id: "i", state: "refused" },
      },
    },
  ],
  [
    "the account is not there yet or already",
    { readPreview: retained("observed") },
  ],
])("sends nothing where %s", async (_name, over) => {
  const f = previewFixture({ ...held, ...over });
  expect(await inspect(f.facade, f.sending)).toEqual({ kind: "skipped" });
  expect(f.log).toEqual([]);
});

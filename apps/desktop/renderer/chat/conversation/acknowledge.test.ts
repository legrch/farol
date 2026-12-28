import { expect, it } from "vitest";
import {
  turn,
  turnBase,
  turnFixture,
} from "../../../../../tests/renderer/turn-fixture";
import { acknowledge } from "./acknowledge";

it("acknowledges the offered result", async () => {
  const f = turnFixture();
  await acknowledge(f.facade, f.sending);
  expect(f.configure.mock.calls).toEqual([
    [
      {
        ...turnBase,
        kind: "chatgpt.ack-readonly-conversation",
        resultId: "result",
        cursor: "3",
      },
      "chat-readonly:ack:handle",
    ],
  ]);
});

it("sends nothing for a result already acknowledged", async () => {
  const f = turnFixture({ ...turn, result: { acknowledged: true } });
  expect(await acknowledge(f.facade, f.sending)).toEqual({ kind: "skipped" });
  expect(f.log).toEqual([]);
});

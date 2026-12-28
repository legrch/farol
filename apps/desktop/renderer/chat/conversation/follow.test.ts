import { expect, it } from "vitest";
import {
  turn,
  turnBase,
  turnFixture,
} from "../../../../../tests/renderer/turn-fixture";
import { follow } from "./follow";

it("sends the next message to a ready turn", async () => {
  const f = turnFixture();
  await follow(f.facade, "Next.", f.sending);
  expect(f.configure.mock.calls).toEqual([
    [
      {
        ...turnBase,
        kind: "chatgpt.follow-readonly-conversation",
        prompt: "Next.",
      },
      "chat-readonly:follow:handle",
    ],
  ]);
});

it("follows no turn that is not ready", async () => {
  const f = turnFixture({ ...turn, followReady: false });
  expect(await follow(f.facade, "Next.", f.sending)).toEqual({
    kind: "skipped",
  });
  expect(f.configure).not.toHaveBeenCalled();
});

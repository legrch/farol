import { expect, it } from "vitest";
import {
  turnBase,
  turnFixture,
} from "../../../../../tests/renderer/turn-fixture";
import { observe } from "./observe";

it("reads on from the cursor of the current turn", async () => {
  const f = turnFixture();
  await observe(f.facade, f.sending);
  expect(f.configure.mock.calls).toEqual([
    [
      {
        ...turnBase,
        kind: "chatgpt.observe-readonly-conversation",
        cursor: "3",
      },
      "chat-readonly:observe:handle",
    ],
  ]);
});

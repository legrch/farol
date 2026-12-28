import { expect, it } from "vitest";
import { directFixture } from "../../../../../tests/renderer/direct-fixture";
import { inspect } from "./inspect";

const unchecked = { directChatPreview: null };

it("asks once which account is open", async () => {
  const f = directFixture(unchecked);
  expect(await inspect(f.facade, f.sending)).toMatchObject({
    kind: "answered",
  });
  expect(f.log).toEqual(["sending", "sent"]);
  const [command, intention] = f.configure.mock.calls[0]!;
  const { operationId } = command as { operationId: string };
  expect(command).toEqual({
    kind: "chatgpt.inspect-chat-account",
    operationId,
  });
  expect(intention).toBe(`chat-direct:inspect:${operationId}`);
});

it.each([
  ["a check is held", {}],
  [
    "a check was asked for",
    {
      ...unchecked,
      intents: { x: { id: "chat-direct:inspect:x", state: "refused" } },
    },
  ],
  ["the window is stale", { ...unchecked, status: "stale" }],
])("asks nothing where %s", async (_name, over) => {
  const f = directFixture(over);
  expect(await inspect(f.facade, f.sending)).toEqual({ kind: "skipped" });
  expect(f.log).toEqual([]);
});

it("reports a lost reply without asking again", async () => {
  const f = directFixture(unchecked);
  f.configure.mockRejectedValueOnce(new Error("lost"));
  expect(await inspect(f.facade, f.sending)).toEqual({ kind: "lost" });
  expect(f.configure).toHaveBeenCalledTimes(1);
});

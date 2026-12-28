import { expect, it, vi } from "vitest";
import type { Intent } from "../../../../src/ui/renderer/contract";
import { afterSettled } from "./settled";

const verify = `settings:connector.verify-app:${"a".repeat(64)}`;
it.each([
  [verify, "applied", ["refresh", "after", "confirm", "back", "complete"]],
  [verify, "unknown", ["after", "confirm", "back"]],
  [
    "settings:chatgpt.verify:",
    "applied",
    ["after", "confirm", "back", "complete"],
  ],
  ["settings:connector.start:", "applied", ["after", "confirm", "back"]],
] as const)("follows %s, %s, with %j", (key, state, expected) => {
  const done: string[] = [];
  const step = (name: string) => vi.fn(() => void done.push(name));
  afterSettled(
    {
      refresh: async () => void done.push("refresh"),
      signin: {
        afterCommand: step("after"),
        confirm: step("confirm"),
        returnAfterConfirmed: step("back"),
      },
      completeSetup: step("complete"),
    },
    key,
    { id: key, state, code: null } as Intent,
  );
  expect(done).toEqual(expected);
});

import { expect, it, vi } from "vitest";
import type { Intent } from "../contract/intent";
import { afterSettled } from "./settled";

it.each([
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

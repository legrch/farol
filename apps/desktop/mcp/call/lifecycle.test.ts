import { expect, it } from "vitest";
import { stoppingOf, unlessOverdue } from "./lifecycle.ts";

const lifecycle = (isStopping: () => Promise<boolean>) => ({
  isStopping,
  enterHandler: () => () => {},
});

it("counts an answer about a Stop that cannot be got as a Stop", async () => {
  expect(await stoppingOf(undefined)()).toBe(false);
  expect(await stoppingOf(lifecycle(async () => false))()).toBe(false);
  expect(await stoppingOf(lifecycle(async () => true))()).toBe(true);
  const failing = lifecycle(async () => {
    throw new Error("lost");
  });
  expect(await stoppingOf(failing)()).toBe(true);
});

it("gives up a call once the process waits no longer and takes the listener back", async () => {
  let late = () => {};
  let listening = 0;
  const closing = {
    ...lifecycle(async () => false),
    onOverdue: (listener: () => void) => {
      late = listener;
      listening++;
      return () => void listening--;
    },
  };
  expect(await unlessOverdue(Promise.resolve("answer"), closing)).toBe(
    "answer",
  );
  await expect.poll(() => listening).toBe(0);
  const given = unlessOverdue(new Promise<string>(() => {}), closing);
  late();
  expect(await given).toBeUndefined();
});

import { expect, it, vi } from "vitest";
import { askSelfTest } from "./ask";

it("asks an open window's host, and refuses without one", async () => {
  const selfTest = vi.fn(async () => "answer");
  const unavailable = { ok: false, code: "SELF_TEST_UNAVAILABLE" };
  const ask = (api: object, closed: boolean) =>
    askSelfTest({ api, disposed: () => closed }, "command");
  expect(await ask({ selfTest }, false)).toBe("answer");
  expect(await ask({ selfTest }, true)).toEqual(unavailable);
  expect(await ask({}, false)).toEqual(unavailable);
  expect(selfTest).toHaveBeenCalledTimes(1);
});

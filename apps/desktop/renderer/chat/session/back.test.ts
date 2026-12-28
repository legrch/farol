import { expect, it, vi } from "vitest";
import { snapshot } from "../../../../../tests/renderer/adopt-fixture";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { returnToSetup } from "./back";

it.each([
  ["with nowhere to go back to", { setupSignInReturn: null }, false, 0],
  ["once the window is closed", {}, true, 0],
  ["while an update is applied", { update: { phase: "applying" } }, false, 0],
  ["and consumes the return", {}, false, 1],
])("goes back %s", (_label, overrides, closed, times) => {
  const destination = { area: "setup", page: "general", taskId: "" } as const;
  let state = snapshot({
    setupSignInReturn: destination,
    ...overrides,
  } as Partial<WindowSnapshot>);
  const navigate = vi.fn();
  const configure = vi.fn(async () => ({}) as Intent);
  const clearReturnAttempt = vi.fn();
  const back = () =>
    returnToSetup({
      snapshot: () => state,
      patch: (change) => (state = { ...state, ...change }),
      disposed: () => closed,
      navigate,
      configure,
      signin: { clearReturnAttempt },
    });
  back();
  back();
  expect(navigate.mock.calls).toEqual(times ? [[destination]] : []);
  expect(configure).toHaveBeenCalledTimes(times);
  expect(clearReturnAttempt).toHaveBeenCalledTimes(times);
});

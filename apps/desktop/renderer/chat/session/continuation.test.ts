import { expect, it, vi } from "vitest";
import { snapshot } from "../../../../../tests/renderer/adopt-fixture";
import type { Destination } from "../../contract/destination";
import { createContinuation } from "./continuation";

it("requires the original return target and excludes an unknown opening", () => {
  const target: Destination = {
    area: "setup",
    page: "general",
    taskId: "",
    setupStep: "signin",
  };
  const intention = "settings:chatgpt.open-sign-in:";
  let state = snapshot({
    destination: { area: "chatgpt", page: "general", taskId: "" },
    setupSignInReturn: target,
  });
  const returnToSetup = vi.fn();
  const continuation = createContinuation({
    snapshot: () => state,
    navigationRevision: () => 1,
    lifecycle: { disposed: () => false, booting: () => false },
    effects: { returnToSetup, completeSetup: vi.fn() },
  });
  continuation.recordReturnAttempt(target, intention);
  expect(continuation.currentAttempt()).toBe(true);
  state = { ...state, setupSignInReturn: { ...target } };
  expect(continuation.currentAttempt()).toBe(false);
  state = {
    ...state,
    setupSignInReturn: target,
    intents: {
      [intention]: { id: intention, state: "unknown", code: null },
    },
  };
  expect(continuation.currentAttempt()).toBe(false);
  continuation.returnAfterConfirmed();
  expect(returnToSetup).not.toHaveBeenCalled();
});

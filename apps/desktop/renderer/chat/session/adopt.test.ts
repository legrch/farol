import { describe, expect, it, vi } from "vitest";
import { snapshot } from "../../../../../tests/renderer/adopt-fixture";
import type { Destination } from "../../../../../src/ui/renderer/contract";
import type { ProductConfigurationCommand } from "../../../../../src/pkg/product-settings/contract";
import {
  onSetupSignIn,
  openSurface,
  signInReturnTarget,
  startsSignInAttempt,
} from "./adopt";

const setupSignIn: Destination = {
  area: "setup",
  page: "general",
  taskId: "",
  setupStep: "signin",
};
const setupOther: Destination = {
  area: "setup",
  page: "general",
  taskId: "",
  setupStep: "connection",
};
const chatgpt: Destination = { area: "chatgpt", page: "general", taskId: "" };

describe("sign-in hooks", () => {
  it.each([
    [setupSignIn, true],
    [setupOther, false],
    [chatgpt, false],
  ])("onSetupSignIn(%j) is %s", (destination, expected) =>
    expect(onSetupSignIn(destination)).toBe(expected),
  );

  it.each([
    ["chatgpt.open-sign-in", setupSignIn, true],
    ["chatgpt.open-browser", setupSignIn, true],
    ["chatgpt.open-sign-in", setupOther, false],
    ["chatgpt.open-browser", chatgpt, false],
    ["chatgpt.verify", setupSignIn, false],
    ["connector.verify-app", setupSignIn, false],
  ] as const)(
    "%s from %j starts an attempt: %s",
    (kind, destination, expected) =>
      expect(
        startsSignInAttempt(
          { kind } as ProductConfigurationCommand,
          destination,
        ),
      ).toBe(expected),
  );

  it.each([
    ["chatgpt.open-sign-in", chatgpt, true],
    ["chatgpt.open-sign-in", setupSignIn, true],
    ["chatgpt.open-browser", setupSignIn, true],
    ["chatgpt.open-browser", chatgpt, false],
    ["connector.verify-app", setupSignIn, true],
    ["connector.verify-separate-app", setupOther, false],
  ] as const)(
    "%s from %j records a return: %s",
    (kind, destination, expected) => {
      const target = signInReturnTarget(
        { kind } as ProductConfigurationCommand,
        destination,
      );
      expect(target !== null).toBe(expected);
      if (target)
        expect(target).toMatchObject({ area: "setup", setupStep: "signin" });
    },
  );
});

describe("a command that opens the page", () => {
  function opened(destination: Destination, moves = true) {
    let state = snapshot({ destination });
    let revision = 0;
    const asked = {
      observed: null,
      check: null,
      stale: null,
      generation: 0,
    };
    const signin = {
      capture: () => asked,
      startAttempt: vi.fn(),
      recordReturnAttempt: vi.fn(),
    };
    const steps = openSurface({
      snapshot: () => state,
      patch: (change) => (state = { ...state, ...change }),
      navigate: (to) => {
        if (!moves) return;
        revision++;
        state = { ...state, destination: { ...state.destination, ...to } };
      },
      navigationRevision: () => revision,
      signin,
    })({ kind: "chatgpt.open-sign-in" }, "i", state);
    expect(signin.startAttempt).not.toHaveBeenCalled();
    expect(signin.recordReturnAttempt).not.toHaveBeenCalled();
    steps.prepare?.(state);
    return { signin, state: () => state };
  }
  it("starts the attempt and goes there as it is sent, not as it is asked for", () => {
    const { signin, state } = opened(setupSignIn);
    expect(signin.startAttempt).toHaveBeenCalledTimes(1);
    expect(state().destination.area).toBe("chatgpt");
    expect(signin.recordReturnAttempt).toHaveBeenCalledWith(
      state().setupSignInReturn,
      "i",
    );
  });
  it("awaits no return where the window did not go, or none was begun", () => {
    expect(
      opened(setupSignIn, false).signin.recordReturnAttempt,
    ).not.toHaveBeenCalled();
    const other = opened(setupOther).signin;
    expect(other.startAttempt).not.toHaveBeenCalled();
    expect(other.recordReturnAttempt).not.toHaveBeenCalled();
  });
});

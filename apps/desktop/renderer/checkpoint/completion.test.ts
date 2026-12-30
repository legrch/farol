import { describe, expect, it } from "vitest";
import { fixtureBuildId } from "../../../../tests/fixtures/guided-onboarding";
import type { SetupCompletionContext } from "../../ipc/computer/completion";
import { setupCompletionAllowed, setupCompletionChecks } from "./completion";

const steps = {
  signin: true,
  folders: true,
  connection: true,
  attachment: true,
};
const binding = { documentGeneration: 2, sequence: 5 };
const context: SetupCompletionContext = {
  buildId: fixtureBuildId,
  current: true,
  connectionRuntime: "running",
  signInObservation: {
    buildId: fixtureBuildId,
    state: "authenticated",
    pending: false,
    binding,
  },
  signInCheck: { buildId: fixtureBuildId, binding },
};

describe("the steps of Setup over the window's own state", () => {
  it("shows no step as done without settings, or over a stale window", () => {
    const none = {
      signin: false,
      folders: false,
      connection: false,
      attachment: false,
    };
    expect(setupCompletionChecks(undefined, context)).toEqual(none);
    expect(
      setupCompletionChecks(steps, {
        ...context,
        current: false,
      }),
    ).toEqual(none);
  });

  it("takes a sign-in only from the document that was checked", () => {
    const signin = (signInCheck: SetupCompletionContext["signInCheck"]) =>
      setupCompletionChecks(steps, {
        ...context,
        signInCheck,
      }).signin;
    expect(signin(context.signInCheck)).toBe(true);
    expect(signin(null)).toBe(false);
    expect(
      signin({
        buildId: fixtureBuildId,
        binding: { ...binding, documentGeneration: 1 },
      }),
    ).toBe(false);
    expect(
      signin({ buildId: fixtureBuildId, binding: { ...binding, sequence: 6 } }),
    ).toBe(false);
  });

  it("takes every saved answer from the same publication", () => {
    expect(setupCompletionAllowed(steps, context)).toBe(true);
    for (const key of Object.keys(steps)) {
      const missing = { ...steps, [key]: false };
      expect(setupCompletionChecks(missing, context)).toEqual(missing);
      expect(setupCompletionAllowed(missing, context)).toBe(false);
    }
  });

  it("needs a running connector for both live steps", () => {
    expect(
      setupCompletionChecks(steps, {
        ...context,
        connectionRuntime: undefined,
      }),
    ).toEqual({ ...steps, connection: false, attachment: false });
  });
});

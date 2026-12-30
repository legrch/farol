import { describe, expect, it } from "vitest";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../../../../tests/fixtures/guided-onboarding";
import type { SetupCompletionContext } from "../../ipc/computer/completion";
import { setupCompletionAllowed, setupCompletionChecks } from "./completion";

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
    expect(setupCompletionChecks(null, context)).toEqual(none);
    expect(
      setupCompletionChecks(guidedSettingsFixture(), {
        ...context,
        current: false,
      }),
    ).toEqual(none);
  });

  it("takes a sign-in only from the document that was checked", () => {
    const signin = (signInCheck: SetupCompletionContext["signInCheck"]) =>
      setupCompletionChecks(guidedSettingsFixture(), {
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

  it("allows a Finish only while every step holds", () => {
    const settings = guidedSettingsFixture();
    const checks = setupCompletionChecks(settings, context);
    expect(checks).toMatchObject({ folders: true, connection: true });
    expect(setupCompletionAllowed(settings, context)).toBe(
      Object.values(checks).every(Boolean),
    );
    settings.computer.workspaces[0]!.accessCheck = null;
    expect(setupCompletionChecks(settings, context).folders).toBe(false);
    expect(setupCompletionAllowed(settings, context)).toBe(false);
  });
});

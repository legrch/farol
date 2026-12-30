import { published } from "../../../../../tests/fixtures/steps";
import { expect, it } from "vitest";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../../../../../tests/fixtures/guided-onboarding";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { initial } from "../../window/snapshot";
import { signedOutPage, signInPresentation } from "./presentation";

function read(
  state: "authenticated" | "signed_out" | "unknown",
  change: Partial<WindowSnapshot> = {},
  pending = false,
): WindowSnapshot {
  return {
    ...initial,
    status: "current",
    runtime: "ready",
    buildId: fixtureBuildId,
    configuration: published(guidedSettingsFixture(), fixtureBuildId),
    signInObservation: {
      observationId: "observation",
      buildId: fixtureBuildId,
      counter: 1,
      pending,
      state,
      binding: { documentGeneration: 1, sequence: 1 },
    },
    ...change,
  };
}
const label = (snapshot: WindowSnapshot, local?: Intent[]) =>
  signInPresentation(snapshot, local).label;

it("says what the page of this build last showed", () => {
  expect(label(read("authenticated"))).toBe("Signed in");
  expect(label(read("signed_out"))).toBe("Signed out");
  expect(label(read("unknown"))).toBe("Sign-in not checked");
  expect(label(read("authenticated", {}, true))).toBe("Checking sign-in…");
  expect(label(read("authenticated", { buildId: "b".repeat(64) }))).toBe(
    "Sign-in not checked",
  );
});

it("puts an unconfirmed sign-in action before the page", () => {
  const lost: Intent = {
    id: "settings:chatgpt.open-sign-in:",
    state: "unknown",
    code: null,
  };
  const snapshot = read("signed_out", { intents: { [lost.id]: lost } });
  expect(label(snapshot)).toBe("Outcome unknown");
  // The page itself was read as signed out all the same.
  expect(signedOutPage(snapshot)).toBe(true);
  expect(signedOutPage(read("signed_out", { status: "stale" }))).toBe(false);
});

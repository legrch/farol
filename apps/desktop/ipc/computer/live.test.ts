import { expect, it } from "vitest";
import { published } from "../../../../tests/fixtures/steps";
import {
  fixtureBuildId,
  guidedSettingsFixture,
} from "../../../../tests/fixtures/guided-onboarding";
import { liveRuntime } from "./live";

it("requires a running core and a current assessment even when Setup is held", () => {
  const { assessment } = published(guidedSettingsFixture(), fixtureBuildId);
  if (!assessment) throw new Error("Missing assessment");
  expect(liveRuntime(assessment, true)).toBe(true);
  expect(liveRuntime(assessment, false)).toBe(false);
  expect(liveRuntime({ ...assessment, runtimeCurrent: false }, true)).toBe(
    false,
  );
  expect(liveRuntime(undefined, true)).toBe(false);
});
